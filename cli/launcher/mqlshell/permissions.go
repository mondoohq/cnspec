// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package mqlshell runs MQL against a connected target for `cnspec agent`: the
// user's queries and the agent's, with resource permissions applied.
package mqlshell

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/types"
)

// ResourcePermissions limits which resources a query may use.
//
// It mirrors the permissions block of mql's ADR 052 ("Resource
// permissions"): the same shape (`permissions: {allow, deny}` in
// mondoo.yml) and rules. Names are full resource names matched exactly on
// the canonical id after schema lookup, so an alias such as
// os.base.command is covered by command; deny wins over allow; names no
// schema knows are kept and warned about; and a non-empty allow fails
// closed, because allow lists are reserved. Replace it with mql's type
// once mql ships it.
type ResourcePermissions struct {
	// Allow is reserved for an allow list. It must be empty.
	Allow []string `json:"allow,omitempty" yaml:"allow,omitempty" mapstructure:"allow"`
	// Deny names resources queries may not use.
	Deny []string `json:"deny,omitempty" yaml:"deny,omitempty" mapstructure:"deny"`
}

// Approval are the resources that run a command line or a script of the
// query's choosing on the target: an agent's query that uses one runs only
// once the user approves it. Aliases (os.base.command) resolve to these.
var Approval = []string{"command", "powershell", "vsphere.host.command", "esxi.command"}

// Network are the resources that contact an address, or look up a name, of
// the query's choosing. Resources that read the connected target, over its
// API included, are not among them.
var Network = []string{
	"http.get", "tls", "smtp", "dns", "domainName", "container.image",
	"nmap.network", "nmap.host", "shodan.host", "shodan.domain", "ipinfo",
}

// Mode is what the agent's queries wait for the user's approval for. The
// user picks it; no tool of the agent's reads or changes it.
type Mode string

const (
	// ModeAuto asks before a query that runs commands (Approval).
	ModeAuto Mode = "auto"
	// ModeApprove asks before those, and before a query that contacts the
	// network (Network).
	ModeApprove Mode = "approve"
)

// ParseMode is the mode named s; empty is ModeAuto.
func ParseMode(s string) (Mode, error) {
	switch m := Mode(strings.ToLower(strings.TrimSpace(s))); m {
	case "":
		return ModeAuto, nil
	case ModeAuto, ModeApprove:
		return m, nil
	}
	return "", fmt.Errorf("the mode is %s or %s, not %q", ModeAuto, ModeApprove, s)
}

// Needed is what a query needs the user's approval for: the resources it
// uses that run commands, and those that contact the network.
type Needed struct{ Commands, Network []string }

// None tells whether the query runs without asking.
func (n Needed) None() bool { return len(n.Commands)+len(n.Network) == 0 }

// Uses are the resources, commands first.
func (n Needed) Uses() []string { return slices.Concat(n.Commands, n.Network) }

// Uses lists which of names a compiled query uses, as canonical ids.
func Uses(bundle *llx.CodeBundle, schema resources.ResourcesSchema, names []string) []string {
	var out []string
	for _, u := range usedIn(bundle, schema) {
		for _, n := range names {
			if u.id == canonical(schema, n) && !slices.Contains(out, u.id) {
				out = append(out, u.id)
			}
		}
	}
	return out
}

// Rule is a set of permissions and where it comes from, as an error names
// it: "permissions.deny in /etc/opt/mondoo/mondoo.yml".
type Rule struct {
	Permissions ResourcePermissions
	Source      string
}

// ErrAllowUnsupported is a non-empty allow list: no query runs.
var ErrAllowUnsupported = errors.New("permissions.allow is not supported by this version; remove it or upgrade")

// DisabledError is a query that uses a denied resource.
type DisabledError struct {
	Resource string // canonical
	Used     string // as the query names it, when it is an alias
	Source   string
}

func (e *DisabledError) Error() string {
	name := fmt.Sprintf("%q", e.Resource)
	if e.Used != "" && e.Used != e.Resource {
		name = fmt.Sprintf("%q (%s)", e.Used, e.Resource)
	}
	return "resource " + name + " is disabled by permissions.deny" + where(e.Source)
}

func where(source string) string {
	if source == "" {
		return ""
	}
	return " " + source
}

// Unknown lists deny and allow entries that no resource of the schema
// has, as warnings. They are kept: their provider may not be installed yet.
func Unknown(schema resources.ResourcesSchema, rules ...Rule) []string {
	var out []string
	for _, r := range rules {
		for _, list := range []struct {
			key   string
			names []string
		}{{"permissions.deny", r.Permissions.Deny}, {"permissions.allow", r.Permissions.Allow}} {
			for _, n := range list.names {
				if schema.Lookup(n) == nil {
					out = append(out, fmt.Sprintf("%s: no resource named %q", list.key, n))
				}
			}
		}
	}
	return out
}

// canonical is a resource's id after schema lookup: aliases resolve to
// the resource they name.
func canonical(schema resources.ResourcesSchema, name string) string {
	if info := schema.Lookup(name); info != nil && info.Id != "" {
		return info.Id
	}
	return name
}

// used is a resource the query uses, as canonical id and as it names it.
type used struct{ id, name string }

func usedIn(bundle *llx.CodeBundle, schema resources.ResourcesSchema) []used {
	if bundle == nil || bundle.CodeV2 == nil {
		return nil
	}
	code := bundle.CodeV2
	var out []used
	add := func(name string) {
		if name != "" {
			out = append(out, used{canonical(schema, name), name})
		}
	}
	addType := func(t types.Type) {
		for t.IsArray() || t.IsMap() {
			t = t.Child()
		}
		if t.IsResource() {
			add(t.ResourceName())
		}
	}
	for _, block := range code.Blocks {
		for _, chunk := range block.Chunks {
			if chunk.Call == llx.Chunk_FUNCTION {
				if chunk.Function == nil || chunk.Function.Binding == 0 {
					if schema.Lookup(chunk.Id) != nil { // a resource, created by name
						add(chunk.Id)
					}
				} else if bound := code.Chunk(chunk.Function.Binding); bound != nil {
					addType(bound.DereferencedTypeV2(code)) // the resource whose field it reads
				}
			}
			addType(chunk.DereferencedTypeV2(code)) // what it returns
			if chunk.Primitive != nil {
				addType(types.Type(chunk.Primitive.Type))
			}
		}
	}
	return out
}

// Check refuses a compiled query that uses a resource the rules deny. It
// stands in for the runtime check of mql's ADR 052 until mql enforces it
// (coordinator.SetResourcePermissions); then it becomes that call.
func Check(bundle *llx.CodeBundle, schema resources.ResourcesSchema, rules ...Rule) error {
	for _, r := range rules {
		if len(r.Permissions.Allow) > 0 {
			return ErrAllowUnsupported
		}
	}
	uses := usedIn(bundle, schema)
	for _, r := range rules {
		for _, d := range r.Permissions.Deny {
			id := canonical(schema, strings.TrimSpace(d))
			for _, u := range uses {
				if u.id == id {
					return &DisabledError{Resource: id, Used: u.name, Source: r.Source}
				}
			}
		}
	}
	return nil
}
