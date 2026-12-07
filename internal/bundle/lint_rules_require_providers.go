// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"path"
	"strings"

	"go.mondoo.com/cnspec/policy"
)

const (
	// RequireMissingProviderRuleID is for a policy or query pack that reads
	// the resources of a provider which is not in its `require` list.
	RequireMissingProviderRuleID = "require-missing-provider"

	// RequireUnusedProviderRuleID is for a provider in the `require` list of
	// a policy or query pack that reads none of its resources.
	RequireUnusedProviderRuleID = "require-unused-provider"
)

// lintRequiredProviders compares the `require` list of each policy and query
// pack with the providers that its MQL reads. A scan installs the providers
// of that list, so a provider that is missing there is not installed, and a
// provider that is listed without need is downloaded for nothing.
//
// The rule looks at the compiled bundle: the compile sets, on each query,
// filter and property, the providers that its MQL reads. So the schema is the
// one that the bundle was compiled with: the providers the bundle requires and every other
// provider that is installed. MQL that reads a provider which is neither
// required nor installed does not compile, and bundle-compile-error reports
// it.
func lintRequiredProviders(filename string, parsed *Bundle, compiled *policy.Bundle) []*Entry {
	owners := requireOwners(parsed)
	var entries []*Entry
	for _, mismatch := range compiled.RequireMismatches() {
		owner := owners[path.Base(mismatch.PolicyMrn)]
		entries = append(entries, owner.missingEntries(filename, mismatch.Missing)...)
		entries = append(entries, owner.unusedEntries(filename, mismatch.Unused)...)
	}
	return entries
}

// requireOwner is a policy or a query pack of the parsed bundle, with the
// places of its `require` entries in the file. The compiled bundle has no
// places in the file, and a query pack is a policy there, so a finding takes
// its line and its name ("policy" or "query pack") from here.
type requireOwner struct {
	// subject names the owner in a message: "policy 'x'" or "query pack 'x'".
	subject  string
	location FileContext
	// requirements has the place of each `require` entry by provider name.
	requirements map[string]FileContext
}

// requireOwners returns the policies and query packs of the parsed bundle by
// UID. The compiled bundle names them by MRN, and the last part of that MRN
// is the UID.
func requireOwners(parsed *Bundle) map[string]requireOwner {
	res := map[string]requireOwner{}
	for _, pack := range parsed.Packs {
		res[lastPartOf(pack.Uid, pack.Mrn)] = requireOwner{
			subject:      fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack)),
			location:     pack.FileContext,
			requirements: requirementLocations(pack.Require),
		}
	}
	for _, p := range parsed.Policies {
		res[lastPartOf(p.Uid, p.Mrn)] = requireOwner{
			subject:      fmt.Sprintf("policy '%s'", policyDisplayID(p)),
			location:     p.FileContext,
			requirements: requirementLocations(p.Require),
		}
	}
	return res
}

// lastPartOf returns the UID, or the last part of the MRN when there is no
// UID.
func lastPartOf(uid string, mrn string) string {
	if uid != "" {
		return uid
	}
	return path.Base(mrn)
}

func requirementLocations(require []*Requirement) map[string]FileContext {
	res := map[string]FileContext{}
	for _, r := range require {
		res[lastPartOf(r.Provider, r.Id)] = r.FileContext
	}
	return res
}

func (o requireOwner) missingEntries(filename string, missing []*policy.MissingProvider) []*Entry {
	entries := make([]*Entry, 0, len(missing))
	for _, m := range missing {
		entries = append(entries, &Entry{
			RuleID:   RequireMissingProviderRuleID,
			Level:    LevelError,
			Message:  fmt.Sprintf("%s reads resources of the provider %s, which is not in its `require` list, for example in: %s", o.subject, m.Provider, shortMql(m.Mql)),
			Location: []Location{{File: filename, Line: o.location.Line, Column: o.location.Column}},
		})
	}
	return entries
}

func (o requireOwner) unusedEntries(filename string, unused []string) []*Entry {
	entries := make([]*Entry, 0, len(unused))
	for _, provider := range unused {
		at := o.requirements[provider]
		entries = append(entries, &Entry{
			RuleID:   RequireUnusedProviderRuleID,
			Level:    LevelWarning,
			Message:  fmt.Sprintf("%s requires the provider %s and reads none of its resources", o.subject, provider),
			Location: []Location{{File: filename, Line: at.Line, Column: at.Column}},
		})
	}
	return entries
}

// shortMql returns the MQL on one line, cut to a length that fits a message.
func shortMql(mql string) string {
	const maxLen = 120
	line := strings.Join(strings.Fields(mql), " ")
	if len(line) <= maxLen {
		return line
	}
	return line[:maxLen] + "..."
}
