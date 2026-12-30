// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/cli/launcher/forms"
	"go.mondoo.com/cnspec/internal/checkdraft"
	"go.mondoo.com/cnspec/policy"
)

// These are the tools an agent gets in a `cnspec agent` session, named after
// the Mondoo Platform's MCP tools where they do the same. They are the
// only way it acts, and what each may do is in its Info (registry.go):
//
//   - search finds targets, policies, their checks, frameworks and
//     providers; a question about security is answered from a check;
//   - scan opens a connector's form prefilled for the user to confirm, to
//     scan, connect, or look for vulnerabilities, an SBOM, an AIBOM or
//     assets (scantools.go); nothing runs without the user;
//   - findings, query_details and policy_details read the session's
//     results, and show puts one in the chat as a finding (results.go);
//   - query runs MQL live, and the mql-* tools read the MQL schema;
//   - draft_check offers the user a policy check the agent wrote, to review
//     and save (draft.go);
//   - save_policy asks the user to save those checks to a policy file; no
//     tool writes a file by itself;
//   - read_file reads a file the user allows, such as their requirements
//     (readfile.go);
//   - version tells cnspec's version, providers and sign-in;
//   - close_cnspec closes cnspec.
//
// Signing in or out, installing providers, vaults and the config are the
// user's, in the UI: no tool does them.

// Modes are what scan can run on a target.
var Modes = []string{"scan", "connect", "vuln", "sbom", "aibom", "discover"}

// Proposal is a run the agent proposes: a connector, form values and what
// to run.
type Proposal struct {
	Connector forms.Connector
	// Values are keyed by field label or flag.
	Values map[string]string
	Reason string
	// Mode is one of Modes; scan when empty.
	Mode string
	// Policies are policy UIDs to run, for mode scan; all when empty.
	Policies []string
	// Current offers a scan of the user's current target, the one cnspec's
	// header shows, instead of a connector's form; Connector is unset.
	Current bool
}

// Connect tells whether the user is asked to connect only, for MQL.
func (p Proposal) Connect() bool { return p.Mode == "connect" }

// Host is the launcher, as the tools see it.
type Host interface {
	Catalog
	// Propose opens the connector's form, prefilled, for the user; it
	// fails when the connector cannot run the mode.
	Propose(p Proposal) error
	// Report returns the results of the last scan, or nil.
	Report() *policy.ReportCollection
	// Scans are the runs finished in this session, oldest first.
	Scans() []Scan
	// Scanning tells whether a scan is running.
	Scanning() bool
	// Show points the user's results at an asset or check, or says
	// why it cannot.
	Show(v View) error
	// Close quits cnspec once the agent's turn ends, or says why it cannot.
	Close(reason string) error
	// Query runs MQL on a connected target, as the agent's query: the
	// user sees it and its result. conn picks a connection by id or name,
	// the active one when empty; asset, when set, must be its asset.
	Query(ctx context.Context, mql, asset, conn string) (string, error)
	// Draft tries a check on the active target, as the agent's query, and
	// offers it to the user to review and save.
	Draft(ctx context.Context, d checkdraft.Draft) (DraftRun, error)
	// SavePolicy asks the user to save the drafts with these titles, all
	// when empty, to a policy file, the default one when empty. It returns
	// once the user is asked, or says why it cannot ask.
	SavePolicy(ctx context.Context, file string, titles []string) error
	// AllowRead asks the user whether the agent may read a file, and returns
	// their answer: nil, or why not.
	AllowRead(ctx context.Context, f FileRef) error
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func enum(desc string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "enum": vals, "description": desc}
}

// args decodes a tool's arguments into a.
func args[T any](raw json.RawMessage) (T, error) {
	var a T
	err := json.Unmarshal(raw, &a)
	return a, err
}

// noArgs is a tool's input when it takes none.
type noArgs struct{}

// tool is a tool whose call gets its arguments decoded into T.
func tool[T any](name string, info Info, desc string, schema map[string]any, call func(ctx context.Context, a T) (string, error)) Tool {
	return Tool{Name: name, Info: info, Description: desc, InputSchema: schema, Call: func(ctx context.Context, raw json.RawMessage) (string, error) {
		a, err := args[T](raw)
		if err != nil {
			return "", err
		}
		return call(ctx, a)
	}}
}

// jsonText is v as JSON, for a tool's result.
func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Tools returns cnspec's own tools over the given connector catalog, for a
// Registry.
func Tools(catalog []forms.Connector, host Host) []Tool {
	return []Tool{
		tool("search",
			Info{Effect: Reads, Did: "looked up what cnspec can scan"},
			"Search what cnspec knows. searchType target (default) finds connectors and their scan form's fields; "+
				"policy lists the policies a scan of the active target runs and those this session's scans ran; "+
				"check finds their checks by words, with impact and MQL: call it before you judge a setting; "+
				"framework lists compliance frameworks (from scans, or the signed-in space); provider lists installed providers.",
			obj(map[string]any{
				"searchType": enum("what to search", "target", "policy", "check", "framework", "provider"),
				"query":      str("words to match, e.g. kubernetes, ssh or linux; empty lists all"),
				"category":   str("target: only this category, e.g. Databases; check: only this policy"),
			}),
			func(ctx context.Context, a struct{ SearchType, Query, Category string }) (string, error) {
				return searchCall(ctx, catalog, host, a.SearchType, a.Query, a.Category)
			}),
		tool("scan",
			Info{Effect: Asks, Did: "opened a form", Unattended: scanUnattended,
				Redact: func(args map[string]any) { redactScan(catalog, args) }},
			"Offer the user a connector's form in cnspec, prefilled with values, to open, review and start; nothing runs by itself. "+
				"mode: scan (default) runs policies, all that fit or only policies; connect connects only, so you can query the target live; "+
				"vuln looks for vulnerabilities; sbom lists the software (an SBOM); aibom lists AI models and services (an AIBOM); discover lists the assets a target has. "+
				"This computer needs no form to query: call query directly. "+
				"Leave out connector to offer a scan of the user's current target, the one cnspec's header shows. "+
				"Values are keyed by the field keys search lists for the target; leave out what you do not know. "+SecretRule,
			obj(map[string]any{
				"connector": str("the connector name from search, e.g. ssh or local; leave it out to scan the current target"),
				"values": map[string]any{
					"type":        "object",
					"description": "field key to value; strings, or true/false for booleans",
				},
				"reason":   str("one sentence for the user on why"),
				"mode":     enum("what to run; scan by default", Modes...),
				"policies": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "mode scan: policy uids from search (searchType policy) to run instead of all"},
			}),
			func(_ context.Context, a struct {
				Connector string
				Values    map[string]any
				Reason    string
				Mode      string
				Policies  []string
			}) (string, error) {
				if a.Mode == "" {
					a.Mode = "scan"
				}
				if !slices.Contains(Modes, a.Mode) {
					return "", fmt.Errorf("mode must be one of %s", strings.Join(Modes, ", "))
				}
				if len(a.Policies) > 0 && a.Mode != "scan" {
					return "", fmt.Errorf("policies only go with mode scan")
				}
				if strings.TrimSpace(a.Connector) == "" {
					return scanCurrent(host, a.Values, a.Reason, a.Mode, a.Policies)
				}
				return scanCall(catalog, host, a.Connector, a.Values, a.Reason, a.Mode, a.Policies)
			}),
		findingsTool(host),
		queryDetailsTool(host),
		tool("policy_details",
			Info{Effect: Reads, Did: "read a policy"},
			"A policy in brief: title, version, summary, its groups and number of checks, and its scores when this session scanned with it.",
			obj(map[string]any{"policy": str("a policy uid or MRN from search, or words of its title")}, "policy"),
			func(ctx context.Context, a struct{ Policy string }) (string, error) {
				if strings.TrimSpace(a.Policy) == "" {
					return "", fmt.Errorf("policy is required")
				}
				return policyDetails(ctx, host, a.Policy)
			}),
		showTool(host),
		tool("query",
			Info{Effect: Runs, Quiet: true}, // its "ran" line says it
			"Run MQL live and get a one-line summary (\"Summary: 3 users · name, shell\") and then the result as JSON: on this computer, where cnspec runs, unless the user connected another target (the active one: the last the user scanned or connected). "+
				"Answer questions about the live system from its result; the user sees every query. "+
				"A query that runs commands (command, powershell) always needs the user's approval and may be denied; use typed resources instead (users, packages, services, file). "+
				"In approve mode, so does one that contacts the network (http.get). "+
				"Big results are cut: ask for the fields you need. mql-compiler checks a query first.",
			obj(map[string]any{
				"mql":        str("the MQL query, e.g. users.where(shell != /nologin|false/) { name shell }"),
				"asset":      str("optional: the asset name, to make sure the query runs where you expect"),
				"connection": str("optional: another open connection, by id or name; findings history names them"),
			}, "mql"),
			func(ctx context.Context, a struct{ MQL, Asset, Connection string }) (string, error) {
				if strings.TrimSpace(a.MQL) == "" {
					return "", fmt.Errorf("mql is required")
				}
				return host.Query(ctx, a.MQL, a.Asset, a.Connection)
			}),
		draftCheckTool(host),
		savePolicyTool(host),
		readFileTool(host),
		tool("guide",
			Info{Effect: Reads, Did: "read the guide"},
			"How-to by topic: mql (syntax, filters, assertions), checks (writing policy checks), hosts (MQL for macOS, Linux and Windows questions), targets (which connector and policies fit a request).",
			obj(map[string]any{"topic": str("mql, checks, hosts or targets")}, "topic"),
			func(_ context.Context, a struct{ Topic string }) (string, error) {
				return Guide(a.Topic)
			}),
		tool("mql-compiler",
			Info{Effect: Reads, Did: "checked the MQL"},
			"Compile MQL against the installed providers' schema without running it: whether it compiles, what it returns and whether it could be a check, or the error and suggestions.",
			obj(map[string]any{"mql": str("the MQL query")}, "mql"),
			func(_ context.Context, a struct{ MQL string }) (string, error) {
				return mqlCompile(host.Schema(), a.MQL)
			}),
		tool("mql-schema-providers",
			Info{Effect: Reads, Did: "checked the MQL"},
			"The providers in the MQL schema, with their versions and number of resources.",
			obj(map[string]any{}),
			func(context.Context, noArgs) (string, error) {
				return schemaProviders(host.Schema()), nil
			}),
		tool("mql-schema-overview",
			Info{Effect: Reads, Did: "checked the MQL"},
			"The resources of a provider, by name and title; filter narrows them by words.",
			obj(map[string]any{
				"provider": str("a provider from mql-schema-providers, e.g. os; all when empty"),
				"filter":   str("optional: words in the name or title"),
			}),
			func(_ context.Context, a struct{ Provider, Filter string }) (string, error) {
				return schemaOverview(host.Schema(), a.Provider, a.Filter)
			}),
		tool("mql-schema-resource",
			Info{Effect: Reads, Did: "checked the MQL"},
			"One resource in full: its fields and their types, init arguments, list type and default fields.",
			obj(map[string]any{"resource": str("the resource name, e.g. sshd.config")}, "resource"),
			func(_ context.Context, a struct{ Resource string }) (string, error) {
				return schemaResource(host.Schema(), a.Resource)
			}),
		tool("mql-schema-suggestion",
			Info{Effect: Reads, Did: "checked the MQL"},
			"Find resources and fields by words, e.g. \"ssh ciphers\" or \"open ports\"; or complete partial MQL, e.g. \"users.where(sh\", with what the interactive shell would suggest.",
			obj(map[string]any{"query": str("words to look for, or partial MQL")}, "query"),
			func(_ context.Context, a struct{ Query string }) (string, error) {
				return schemaSuggestion(host.Schema(), a.Query)
			}),
		tool("version",
			Info{Effect: Reads, Did: "checked cnspec's version"},
			"cnspec's version, its installed providers and whether the user is signed in to Mondoo Platform.",
			obj(map[string]any{}),
			func(context.Context, noArgs) (string, error) {
				return jsonText(host.About()), nil
			}),
		tool("close_cnspec",
			Info{Effect: Changes, Did: "asked to close cnspec"},
			"Close cnspec when the user asks to quit or is done. It closes after your reply; a running scan is stopped.",
			obj(map[string]any{"reason": str("optional: shown to the user")}),
			func(_ context.Context, a struct{ Reason string }) (string, error) {
				if err := host.Close(a.Reason); err != nil {
					return "", err
				}
				return "cnspec closes after this reply.", nil
			}),
	}
}
