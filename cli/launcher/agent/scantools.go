// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.mondoo.com/cnspec/cli/launcher/forms"
)

// Two tools scan: search finds connectors and describes their
// forms without their secrets, and scan opens a connector's form in cnspec,
// prefilled, for the user to review and start; it never scans by itself.
// Secrets are only ever typed into the form: a scan call that passes one
// is rejected without keeping anything.

// SecretRule is what the agent is told about secrets, in the server's
// instructions and in every scan tool.
const SecretRule = "Never ask the user for passwords, tokens, keys or other secrets in chat: " +
	"open the scan form and the user types them there."

// ServerInstructions are the MCP server's instructions to the agent.
const ServerInstructions = "cnspec's tools. Answer questions about the live system with query, from its result, never from memory; guide has MQL that works. " +
	"To check another system, find its connector with search, then call scan: it opens the connector's " +
	"form in cnspec, prefilled, for the user to confirm; nothing runs by itself. Its mode picks a scan, a connection for live queries, " +
	"vulnerabilities, an SBOM, an AIBOM or asset discovery. findings reads this session's results (history lists the runs), " +
	"search with searchType check finds policy checks by words, with their MQL: call it before you say whether something is secure or a finding. " +
	"query_details and policy_details explain a check or policy, and show puts one in the chat as a finding with your reason (never tell the user to tap or click). " +
	"Prefer query to answer questions about the live system, and explain the MQL you run. " +
	"The user picks the current target in cnspec's header, and cnspec tells you when it changes: query, and scan without a connector, act on it. " +
	"Your tools never switch it; to work on another target, pass connection to query, or offer a form with scan. " + SecretRule

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// fieldKey is the property a field is in a scan tool: its flag, or its
// label in letters, digits and underscores.
func fieldKey(f forms.Field) string {
	k := f.Flag
	if k == "" {
		k = f.Label
	}
	return strings.Trim(nonWord.ReplaceAllString(strings.ToLower(k), "_"), "_")
}

// scanField is a field of the form as a tool property.
type scanField struct {
	key   string
	field forms.Field
}

// scanFields are a form's fields keyed for its tool, secrets included so a
// call can tell a secret from an unknown property.
func scanFields(fields []forms.Field) []scanField {
	var out []scanField
	seen := map[string]int{}
	for _, f := range fields {
		k := fieldKey(f)
		if k == "" || k == "reason" {
			k = "field_" + k
		}
		seen[k]++
		if n := seen[k]; n > 1 {
			k = fmt.Sprintf("%s_%d", k, n)
		}
		out = append(out, scanField{k, f})
	}
	return out
}

// compact shortens a description for a tool schema.
func compact(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimRight(string(r[:n-1]), " ,.;:") + "…"
	}
	return s
}

// targetField is a field as search describes it.
type targetField struct {
	Key         string   `json:"key"`
	Type        string   `json:"type"`
	Options     []string `json:"options,omitempty"`
	Strict      bool     `json:"strict,omitempty"` // options is the complete set
	Required    bool     `json:"required,omitempty"`
	Default     string   `json:"default,omitempty"`
	Description string   `json:"description,omitempty"`
	OnlyWhen    string   `json:"only_when,omitempty"`
}

// target is a connector as search describes it.
type target struct {
	Name        string        `json:"name"`
	Title       string        `json:"title"`
	Category    string        `json:"category"`
	Description string        `json:"description"`
	Fields      []targetField `json:"fields"`
	// SecretInForm names the secret fields; the user fills them in.
	SecretInForm []string `json:"secret_in_form,omitempty"`
}

// describeTarget is a connector's form for the agent, without its secrets.
func describeTarget(c forms.Connector) target {
	fields, _ := forms.Build(c)
	t := target{Name: c.Name, Title: c.Title(), Category: c.Category, Description: compact(c.Short, 100), Fields: []targetField{}}
	for _, sf := range scanFields(fields) {
		f := sf.field
		if f.Secret {
			t.SecretInForm = append(t.SecretInForm, sf.key)
			continue
		}
		tf := targetField{Key: sf.key, Type: "string", Required: f.Required, Description: compact(f.Desc, 80)}
		switch f.Kind {
		case forms.KindBool:
			tf.Type = "boolean"
		case forms.KindMultiChoice:
			tf.Type = "string, comma-separated"
		case forms.KindKeyValue:
			tf.Type = "string, key=value pairs, comma-separated"
		}
		if len(f.Options) > 0 {
			tf.Options, tf.Strict = f.Options, f.Strict
		}
		switch {
		case f.Kind == forms.KindBool && f.Default == "true":
			tf.Default = "true"
		case f.Strict && len(f.Options) > 0:
			tf.Default = f.Options[0]
		}
		if tf.Description == "" && f.Label != sf.key {
			tf.Description = f.Label
		}
		if len(f.ShowIf) > 0 && f.DependsOn >= 0 && f.DependsOn < len(fields) {
			tf.OnlyWhen = fieldKey(fields[f.DependsOn]) + " is " + strings.Join(f.ShowIf, " or ")
		}
		t.Fields = append(t.Fields, tf)
	}
	return t
}

// searchTargets finds connectors as the catalog's search does
// (forms.Search), best matches first; an empty query lists them all.
func searchTargets(catalog []forms.Connector, query, category string, limit int) (string, int) {
	var cs []forms.Connector
	for _, c := range catalog {
		if category == "" || strings.EqualFold(c.Category, category) {
			cs = append(cs, c)
		}
	}
	found := forms.Search(cs, query, nil, nil)
	if strings.TrimSpace(query) == "" {
		found = make([]int, len(cs))
		for i := range found {
			found[i] = i
		}
	}
	out := make([]target, 0, min(len(found), limit))
	for _, i := range found[:min(len(found), limit)] {
		out = append(out, describeTarget(cs[i]))
	}
	return jsonText(map[string]any{"matches": len(found), "targets": out}), len(found)
}

// keyIndex finds the field a scan value's key names: its tool key, label
// or flag; -1 when none does.
func keyIndex(keyed []scanField, k string) int {
	return slices.IndexFunc(keyed, func(sf scanField) bool {
		return sf.key == k || sf.field.Label == k || (sf.field.Flag != "" && sf.field.Flag == k)
	})
}

// PlainValue tells whether a scan value's key names a field of the
// connector that is not secret, as scan reads the key.
func PlainValue(c forms.Connector, k string) bool {
	fields, _ := forms.Build(c)
	keyed := scanFields(fields)
	i := keyIndex(keyed, k)
	return i >= 0 && !keyed[i].field.Secret
}

// scanCall opens a connector's form, prefilled, after checking the values
// against it: unknown fields, secrets and invalid values are rejected and
// nothing is kept. Missing required values are fine: the user completes
// the form.
func scanCall(catalog []forms.Connector, host Host, name string, values map[string]any, reason, mode string, policies []string) (string, error) {
	c, err := forms.Lookup(catalog, name)
	if err != nil {
		return "", fmt.Errorf("%w; find it with search", err)
	}
	fields, _ := forms.Build(c)
	keyed := scanFields(fields)
	if mode == "connect" && c.Name == "local" && len(values) == 0 {
		return alreadyConnected + ": run MQL on it with the query tool, no form needed.", nil
	}
	p := Proposal{Connector: c, Values: map[string]string{}, Reason: reason, Mode: mode, Policies: policies}
	for _, k := range slices.Sorted(maps.Keys(values)) {
		i := keyIndex(keyed, k)
		if i < 0 {
			return "", fmt.Errorf("%s has no field %q; search lists its fields", c.Name, k)
		}
		f := keyed[i].field
		if f.Secret {
			return "", fmt.Errorf("%q is a secret: the user enters secrets in the cnspec form, never in chat. Call scan again without it; nothing was kept", k)
		}
		s, err := fieldValue(f, k, values[k])
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(strings.TrimSpace(s), "-") {
			return "", fmt.Errorf("%q may not start with \"-\": cnspec would read it as a flag", k)
		}
		p.Values[f.Label] = s
	}
	if err := host.Propose(p); err != nil {
		return "", err
	}
	what := "start or cancel"
	if mode == "connect" {
		what = "connect or cancel"
	}
	return fmt.Sprintf("Offered the %s form (%s) to the user: they open it from cnspec's chat, review it, enter any secrets themselves and %s; "+
		"a later message tells you which. Do not ask for secrets in chat.", c.Name, mode, what), nil
}

// scanCurrent offers the user a scan of their current target, the one
// cnspec's header shows; the user starts it with a tap. It takes no values:
// those go with a connector's form.
func scanCurrent(host Host, values map[string]any, reason, mode string, policies []string) (string, error) {
	if len(values) > 0 || len(policies) > 0 || mode != "scan" {
		return "", fmt.Errorf("values, policies and modes other than scan need a connector; find it with search")
	}
	if err := host.Propose(Proposal{Reason: reason, Mode: mode, Current: true}); err != nil {
		return "", err
	}
	return "Offered the user a scan of their current target: they start it with a tap in cnspec's chat; a later message tells you when it runs.", nil
}

// fieldValue is a property's value as the form takes it.
func fieldValue(f forms.Field, k string, v any) (string, error) {
	var s string
	switch x := v.(type) {
	case nil:
		return "", nil
	case bool:
		s = fmt.Sprint(x)
	case string:
		s = x
	case float64:
		s = fmt.Sprint(x)
	case []any:
		parts := make([]string, len(x))
		for i, p := range x {
			parts[i] = fmt.Sprint(p)
		}
		s = strings.Join(parts, ",")
	default:
		return "", fmt.Errorf("%q takes a string", k)
	}
	if f.Kind == forms.KindBool && s != "" && s != "true" && s != "false" {
		return "", fmt.Errorf("%q is true or false", k)
	}
	if f.Strict && s != "" && !slices.Contains(f.Options, s) {
		return "", fmt.Errorf("%q must be one of: %s", k, strings.Join(f.Options, ", "))
	}
	return s, nil
}

// alreadyConnected starts the answer to a connect that needs no form.
const alreadyConnected = "This computer is connected already"

// scanUnattended is what the agent hears after it offers a scan and nobody is
// there to start it.
func scanUnattended(result string) string {
	if strings.HasPrefix(result, alreadyConnected) {
		return result
	}
	return "The user cancelled the offer: nothing ran. Answer from what you know."
}

// redactScan hides a scan's values, except those of fields the connector has
// that are not secret: an agent may pass a secret anyway, and the call is then
// refused.
func redactScan(catalog []forms.Connector, args map[string]any) {
	vals, _ := args["values"].(map[string]any)
	c, err := forms.Lookup(catalog, fmt.Sprint(args["connector"]))
	for k := range vals {
		if err != nil || !PlainValue(c, k) {
			vals[k] = "••••"
		}
	}
}
