// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"fmt"
	"path"
	"slices"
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
//
// namedInFilters are the providers that a filter of the bundle names a
// platform or a family of. Such a provider is not unused, also when no MQL
// reads its resources: filter-matches-no-platform needs it in `require`.
func lintRequiredProviders(filename string, parsed *Bundle, compiled *policy.Bundle, namedInFilters []string) []*Entry {
	owners := requireOwners(parsed)
	var entries []*Entry
	for _, mismatch := range compiled.RequireMismatches() {
		owner := owners[path.Base(mismatch.PolicyMrn)]
		entries = append(entries, owner.missingEntry(filename, mismatch.Missing)...)
		entries = append(entries, owner.unusedEntry(filename, notIn(mismatch.Unused, namedInFilters))...)
	}
	return entries
}

// notIn returns the values that are not in the other list.
func notIn(values []string, other []string) []string {
	var res []string
	for _, value := range values {
		if !slices.Contains(other, value) {
			res = append(res, value)
		}
	}
	return res
}

// requireOwner is a policy or a query pack of the parsed bundle, with its
// place in the file. The compiled bundle has no places in the file, and a
// query pack is a policy there, so a finding takes its line and its name
// ("policy" or "query pack") from here.
type requireOwner struct {
	// subject names the owner in a message: "policy 'x'" or "query pack 'x'".
	subject  string
	location FileContext
}

// requireOwners returns the policies and query packs of the parsed bundle by
// UID. The compiled bundle names them by MRN, and the last part of that MRN
// is the UID.
func requireOwners(parsed *Bundle) map[string]requireOwner {
	res := map[string]requireOwner{}
	for _, pack := range parsed.Packs {
		res[lastPartOf(pack.Uid, pack.Mrn)] = requireOwner{
			subject:  fmt.Sprintf("query pack '%s'", queryPackDisplayID(pack)),
			location: pack.FileContext,
		}
	}
	for _, p := range parsed.Policies {
		res[lastPartOf(p.Uid, p.Mrn)] = requireOwner{
			subject:  fmt.Sprintf("policy '%s'", policyDisplayID(p)),
			location: p.FileContext,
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

// missingEntry returns one finding for all the providers that the policy
// reads and does not require, or none. Each provider has a sample of the MQL
// that reads it.
func (o requireOwner) missingEntry(filename string, missing []*policy.MissingProvider) []*Entry {
	if len(missing) == 0 {
		return nil
	}
	samples := make([]string, len(missing))
	for i, m := range missing {
		samples[i] = fmt.Sprintf("%s (in: %s)", m.Provider, sampleMql(m.Mql))
	}
	return []*Entry{{
		RuleID:   RequireMissingProviderRuleID,
		Level:    LevelError,
		Message:  fmt.Sprintf("%s reads resources of providers that are not in its `require` list: %s", o.subject, strings.Join(samples, ", ")),
		Location: []Location{{File: filename, Line: o.location.Line, Column: o.location.Column}},
	}}
}

// unusedEntry returns one finding for all the providers that the policy
// requires and does not read, or none.
func (o requireOwner) unusedEntry(filename string, unused []string) []*Entry {
	if len(unused) == 0 {
		return nil
	}
	return []*Entry{{
		RuleID:   RequireUnusedProviderRuleID,
		Level:    LevelWarning,
		Message:  fmt.Sprintf("%s requires providers whose resources it does not read: %s", o.subject, strings.Join(unused, ", ")),
		Location: []Location{{File: filename, Line: o.location.Line, Column: o.location.Column}},
	}}
}

// sampleMql returns the MQL on one line, without its comment lines, cut to a
// length that fits a message.
func sampleMql(mql string) string {
	const maxLen = 80
	var code []string
	for _, line := range strings.Split(mql, "\n") {
		if !isCommentLine(line) {
			code = append(code, line)
		}
	}
	sample := strings.Join(strings.Fields(strings.Join(code, " ")), " ")
	if len(sample) <= maxLen {
		return sample
	}
	return sample[:maxLen] + "..."
}

// isCommentLine reports if a line of MQL has only a comment.
func isCommentLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//")
}
