// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Effect is what a call of a tool can do.
type Effect string

const (
	// Reads: reads what cnspec knows. Such calls may run at the same time.
	Reads Effect = "reads"
	// Runs: runs MQL on the user's target or reads the user's files, under the
	// user's permissions and approvals, which the call waits for.
	Runs Effect = "runs"
	// Asks: puts something to the user, and only their answer has an effect.
	Asks Effect = "asks"
	// Changes: changes the session at once, such as what the chat shows.
	Changes Effect = "changes"
)

// Info is what cnspec has to know about a tool besides what the agent reads.
// Code outside a tool uses it instead of the tool's name.
type Info struct {
	Effect Effect
	// Did says in the chat what a call did: "read a policy". Quiet leaves it
	// out, for a call whose effect shows in the chat anyway.
	Did   string
	Quiet bool
	// Unattended is what the agent hears after a call that worked in a run
	// without a user (--ask), given the tool's result. A tool that asks the
	// user needs it, since nobody answers.
	Unattended func(result string) string
	// Redact hides secrets in the arguments before they are recorded.
	Redact func(args map[string]any)
}

// Annotations are MCP's hints about a tool.
type Annotations struct {
	ReadOnly bool `json:"readOnlyHint,omitempty"`
}

// Registry is the set of tools of a session. Every tool the agent gets is in
// it, wherever it comes from.
type Registry struct{ tools []Tool }

// NewRegistry is a registry with these tools.
func NewRegistry(tools ...Tool) (*Registry, error) {
	r := &Registry{}
	return r, r.Add(tools...)
}

// toolName is what the agents' model APIs accept, with room for the prefix
// agents add, such as mcp__cnspec__.
var toolName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)

// Add adds tools, all or none. It refuses one whose name is taken, or that
// does not say what cnspec has to know about it.
func (r *Registry) Add(tools ...Tool) error {
	all := slices.Clone(r.tools)
	for _, t := range tools {
		if err := t.check(); err != nil {
			return fmt.Errorf("tool %q: %w", t.Name, err)
		}
		if slices.ContainsFunc(all, func(o Tool) bool { return o.Name == t.Name }) {
			return fmt.Errorf("tool %q: the name is taken", t.Name)
		}
		t.Annotations.ReadOnly = t.Effect == Reads
		all = append(all, t)
	}
	r.tools = all
	return nil
}

func (t Tool) check() error {
	switch {
	case !toolName.MatchString(t.Name):
		return errors.New("the name must be lowercase letters, digits, - and _, up to 48")
	case t.Description == "" || t.InputSchema["type"] != "object" || t.Call == nil:
		return errors.New("it needs a description, an object schema and a call")
	case !slices.Contains([]Effect{Reads, Runs, Asks, Changes}, t.Effect):
		return errors.New("it does not say what effect it has")
	case (t.Did == "") != t.Quiet:
		return errors.New("it needs either words for the chat or to be quiet")
	case t.Effect == Asks && t.Unattended == nil:
		return errors.New("it asks the user, but does not say what happens without one")
	}
	return nil
}

// Tools are the registry's tools, in the order they were added.
func (r *Registry) Tools() []Tool { return slices.Clone(r.tools) }

// Did says in the chat what a tool call did, given the title an agent gives
// the call, such as "mcp__cnspec__search"; empty for a quiet tool.
func (r *Registry) Did(title string) string {
	for _, p := range []string{"cnspec: ", "mcp__cnspec__", "cnspec/", "cnspec."} {
		if rest, ok := strings.CutPrefix(title, p); ok {
			title = rest
			break
		}
	}
	words := strings.Fields(title)
	if len(words) == 0 {
		return "used a tool"
	}
	for _, t := range r.tools {
		if t.Name == words[0] {
			return t.Did
		}
	}
	return strings.ReplaceAll(words[0], "_", " ")
}
