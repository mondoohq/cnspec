// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"context"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/cnspec/internal/checkdraft"
)

// draft_check is how a check gets from plain language into a policy file: the
// agent writes it, cnspec judges and tries it, and the user reviews and saves
// it. save_policy asks the user to save the drafts to a file, one the agent may
// name. Neither tool writes a file: only the user's Save does.

// DraftRun is a draft tried on the user's current target.
type DraftRun struct {
	Target string `json:"target"`
	// Result is how a scan of the target would score the check: pass, fail,
	// skip, error or a score; empty when the check's filter leaves the target
	// out, so that a scan would not run it.
	Result string `json:"result"`
	// Out is the query's result as query returns it.
	Out string `json:"-"`
}

// noReview is what the agent hears about its checks in a run without a user.
const noReview = "This run has no user to review it and saves nothing: put the check, its filter and its impact in your answer."

func draftCheckTool(host Host) Tool {
	return tool("draft_check",
		Info{Effect: Runs, Did: "tried a check", Unattended: func(result string) string { return result + "\n" + noReview }},
		"Add a check you wrote to the draft policy: cnspec lints it and tries it on the current target. "+
			"One call per check. Read guide checks first.",
		obj(map[string]any{
			"title":        str("what must hold, up to 75 characters"),
			"desc":         str("what it tests and why"),
			"mql":          str("MQL that is true or false"),
			"filter":       str(`the assets it applies to, e.g. asset.family.contains("linux")`),
			"requirements": strList("IDs of the requirements it covers"),
			"impact":       map[string]any{"type": "integer", "description": "1 to 100; 90 and up is critical"},
		}, "title", "desc", "mql", "filter"),
		func(ctx context.Context, d checkdraft.Draft) (string, error) {
			d, err := checkdraft.Prepare(host.Schema(), d)
			if err != nil {
				return "", err
			}
			if err := host.Requirements().Known(d.Requirements); err != nil {
				return "", err
			}
			run, err := host.Draft(ctx, d)
			if err != nil {
				return "", err
			}
			return draftReply(host, d, run), nil
		})
}

// SaveRequest is what the agent asks the user to save.
type SaveRequest struct {
	File string // the default one when empty
	// Titles are the drafts to save. With none, and no Copies, it is all of
	// them and the shipped checks that cover a requirement.
	Titles []string
	// Copies are the shipped checks to save, by themselves or with Titles.
	Copies []bundle.CopiedCheck
}

func savePolicyTool(host Host) Tool {
	type in struct {
		File   string   `json:"file"`
		Checks []string `json:"checks"`
		Drop   []string `json:"drop"`
	}
	return tool("save_policy",
		Info{Effect: Asks, Did: "asked to save the policy", Unattended: func(string) string { return noReview }},
		"Ask the user to save the draft policy to a file. Only when they want to save.",
		obj(map[string]any{
			"file":   str("path the user named, .mql.yaml"),
			"checks": strList("only these: draft titles or shipped uids"),
			"drop":   strList("draft titles to remove instead"),
		}),
		func(ctx context.Context, a in) (string, error) {
			if len(a.Drop) > 0 {
				if err := host.DropDrafts(ctx, a.Drop); err != nil {
					return "", err
				}
				return "Removed from the draft. Nothing was saved.", nil
			}
			req := SaveRequest{File: a.File}
			var known []CheckRef
			if len(a.Checks) > 0 {
				known = knownChecks(ctx, host, "").checks
			}
			for _, name := range a.Checks {
				i := slices.IndexFunc(known, func(c CheckRef) bool { return c.UID == name })
				if i < 0 {
					req.Titles = append(req.Titles, name) // the UI knows the drafts
					continue
				}
				c, err := bundle.CopyCheck(known[i].from, known[i].Policy, name)
				if err != nil {
					return "", err
				}
				req.Copies = append(req.Copies, c)
			}
			if err := host.SavePolicy(ctx, req); err != nil {
				return "", err
			}
			return "cnspec asks the user now. Nothing is saved yet: a later message tells you what they answered.", nil
		})
}

// draftReply tells the agent what its draft did, and what it does not prove.
func draftReply(host Host, d checkdraft.Draft, run DraftRun) string {
	var b strings.Builder
	switch run.Result {
	case "":
		b.WriteString("Not tried: its filter leaves out the current target, " + run.Target + ". Tell the user it is untested, or have them connect a target it fits.")
	case "pass":
		b.WriteString("It passes on " + run.Target + ".")
		if checkdraft.PassesEmpty(host.Schema(), d.MQL) {
			b.WriteString(" all() and none() also pass on an empty list: make sure that the list has what you mean to check.")
		}
	case "fail":
		b.WriteString("It fails on " + run.Target + ". Make sure that it fails for the right reason, not for a value that is null.")
	case "skip":
		b.WriteString("A scan would skip it on " + run.Target + ": its result there is null, neither true nor false. Compare against a value, e.g. == true.")
	case "error":
		b.WriteString("On " + run.Target + " its result is: error. If the target lacks the data, keep the check: tell the user that it is untested and which target would show its result. Else fix it.")
	default:
		b.WriteString("On " + run.Target + " its result is: " + run.Result + ".")
	}
	if checkdraft.BareVersion(host.Schema(), d.MQL) {
		b.WriteString(` version() of a value that is missing is an error, no failure. Unless the filter makes sure that it is there, ask that first in the same statement, on the left: package("x").installed && version(package("x").version) >= version("1.2").`)
	}
	b.WriteString(" The user sees it in the draft policy next to the chat: do not repeat its MQL. Nothing is saved: when they want to save, call save_policy.")
	if c := host.Requirements().Counts(); c.Total > 0 {
		b.WriteString(" " + c.String() + ".")
	}
	if run.Out != "" {
		b.WriteString("\n" + run.Out)
	}
	return b.String()
}
