// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package usage holds static checks on usage checks: the checks whose verdict
// depends on a last-used or last-sign-in timestamp, identified by
// `-security-usage-` in their uid. Like ../filters it only reads the bundle
// files, so it needs no providers and runs in the default `go test ./...`.
//
// The rule it enforces is that a usage check never passes when its usage source
// is off or refused. See "Usage checks: unknown is never a pass" in
// content/AGENTS.md.
package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

// contentGlobs cover the policies, relative to this package. Query packs do
// not score, so they hold no usage checks.
var contentGlobs = []string{
	"../../*.mql.yaml",
}

// usageMarker identifies a usage check by its uid.
const usageMarker = "-security-usage-"

// windowProp is the shape of the usage window prop.
var windowProp = regexp.MustCompile(`^mondoo[A-Za-z0-9]+SecurityUsageWindowDays$`)

// silentSources are the usage readers that answer "source off or refused" with
// an empty list or a null rather than an error. A check reading one of them has
// to start with the gate statement, so the check fails when the source is off
// instead of passing on an empty list.
//
// When the provider makes a reader return a classified error instead, remove
// its entry here and its gate from the checks in the same change.
var silentSources = []silentSource{
	{
		name: "AWS IAM Access Analyzer findings",
		// findings() holds no unused-access findings when no unused-access
		// analyzer is active, which is the same value as an account with
		// nothing unused.
		reads: []*regexp.Regexp{regexp.MustCompile(`\baccessAnalyzer\b`), regexp.MustCompile(`\bfindings\b`)},
		gate:  `aws.iam.accessAnalyzer.analyzers.where(status == "ACTIVE" && type == /UNUSED_ACCESS$/) != empty`,
	},
	{
		name: "GCP Recommender recommendations",
		// recommendations() logs and drops every ListRecommendations error,
		// so a disabled Recommender API yields an empty list.
		reads: []*regexp.Regexp{regexp.MustCompile(`\brecommendations\b`)},
		gate:  `gcp.project.enabledServices.contains(name == "recommender.googleapis.com")`,
	},
	{
		name: "GitHub fine-grained personal access tokens",
		// personalAccessTokens() returns null on a 403 or 404, which an
		// organization outside GitHub Enterprise Cloud gets.
		reads: []*regexp.Regexp{regexp.MustCompile(`\bpersonalAccessTokens\b`)},
		gate:  `github.organization.personalAccessTokens != null`,
	},
	{
		name: "GitHub SAML credential authorizations",
		// oauthApps() returns null on a 403 or 404, like personalAccessTokens().
		reads: []*regexp.Regexp{regexp.MustCompile(`\boauthApps\b`)},
		gate:  `github.organization.oauthApps != null`,
	},
}

type silentSource struct {
	name  string
	reads []*regexp.Regexp // every pattern must match for the check to read the source
	gate  string
}

// unknownAsPass matches a missing last-use timestamp exempted by a guard:
// `lastUsedAt == empty ||`, `lastLogin == null ||`, a camelCase field such as
// `accessKey1LastUsedDate == empty ||`, also through an index
// (`signInActivity["lastSignInDateTime"] == empty ||`) or a call
// (`parse.date(lastUsed) == empty ||`). Such a guard passes every principal
// whose source reported nothing.
var unknownAsPass = regexp.MustCompile(`\b\w*[lL]ast\w*(?:["']\])?\)?\s*==\s*(?:empty|null)\s*\|\|`)

// filterString and filterRegex strip literals from a filter before its
// identifiers are read.
var (
	filterString = regexp.MustCompile(`"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'`)
	filterRegex  = regexp.MustCompile(`(==|!=)\s*/(?:\\.|[^/\\])*/`)
	filterIdent  = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*`)
)

// filterKeywords are the bare words a platform filter may contain besides
// asset.platform and asset.runtime.
var filterKeywords = map[string]bool{"true": true, "false": true, "null": true, "empty": true}

// TestUsageChecksNeverPassWhenSourceIsOff applies the usage-check rules to every
// shipped policy.
func TestUsageChecksNeverPassWhenSourceIsOff(t *testing.T) {
	var files []string
	for _, g := range contentGlobs {
		m, err := filepath.Glob(g)
		require.NoError(t, err)
		files = append(files, m...)
	}
	sort.Strings(files)
	// A glob that silently matched nothing would make this test pass while
	// checking nothing. There are close to a hundred policies.
	require.Greater(t, len(files), 50, "content globs matched too few files; is the path still right?")

	var offenders []string
	checked := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		require.NoError(t, err)
		n, problems, err := checkBundle(raw)
		require.NoError(t, err, f)
		checked += n
		for _, p := range problems {
			offenders = append(offenders, filepath.Base(f)+": "+p)
		}
	}
	t.Logf("checked %d usage checks", checked)

	if len(offenders) > 0 {
		t.Errorf("usage checks must never pass when their source is off "+
			"(content/AGENTS.md, \"Usage checks: unknown is never a pass\"):\n  %s",
			strings.Join(offenders, "\n  "))
	}
}

// query is what this suite reads from one check or variant.
type query struct {
	uid      string
	mql      string
	filters  []string
	props    []string
	variants []string
}

// checkBundle applies the rules to one bundle. It returns the number of usage
// checks with an `mql:` it checked and one message per violation.
func checkBundle(raw []byte) (int, []string, error) {
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return 0, nil, err
	}

	queries := map[string]*query{}
	collect(doc, queries)

	parent := map[string]string{}
	for uid, q := range queries {
		for _, v := range q.variants {
			parent[v] = uid
		}
	}

	uids := make([]string, 0, len(queries))
	for uid := range queries {
		if strings.Contains(uid, usageMarker) {
			uids = append(uids, uid)
		}
	}
	sort.Strings(uids)

	gates := map[string]bool{}
	for _, s := range silentSources {
		gates[s.gate] = true
	}

	var problems []string
	checked := 0
	for _, uid := range uids {
		q := queries[uid]

		// (b) filters select assets by platform or runtime only.
		for _, f := range q.filters {
			if bad := nonPlatformIdents(f); len(bad) > 0 {
				problems = append(problems, fmt.Sprintf("%s: filters read %s; a usage check filters on asset.platform or asset.runtime only, and its source gate goes in mql",
					uid, strings.Join(bad, ", ")))
			}
		}

		if strings.TrimSpace(q.mql) == "" {
			continue
		}
		checked++

		// (a) the window is a declared prop, and the query reads it.
		props := append([]string{}, q.props...)
		if p, ok := parent[uid]; ok && queries[p] != nil {
			props = append(props, queries[p].props...)
		}
		var windows []string
		for _, p := range props {
			if windowProp.MatchString(p) {
				windows = append(windows, p)
			}
		}
		if len(windows) == 0 {
			problems = append(problems, fmt.Sprintf("%s: declares no mondoo<Provider>SecurityUsageWindowDays prop, on the check or on its parent", uid))
		} else {
			read := false
			for _, w := range windows {
				if strings.Contains(q.mql, "props."+w) {
					read = true
				}
			}
			if !read {
				problems = append(problems, fmt.Sprintf("%s: mql does not read props.%s", uid, windows[0]))
			}
		}

		// (c) a missing last-use timestamp is never exempted.
		if m := unknownAsPass.FindString(q.mql); m != "" {
			problems = append(problems, fmt.Sprintf("%s: `%s` passes a principal whose source reported nothing; compare with `!= empty && ... > cutoff`",
				uid, strings.Join(strings.Fields(m), " ")))
		}

		// (d) a reader that is silent when its source is off needs the gate
		// as the first statement.
		for _, s := range silentSources {
			if !readsSource(q.mql, s) {
				continue
			}
			if !gateIsFirstStatement(q.mql, s.gate, gates) {
				problems = append(problems, fmt.Sprintf("%s: reads %s, which is empty or null when the source is off; its first mql statement, on a line of its own, must be `%s`",
					uid, s.name, s.gate))
			}
		}
	}
	return checked, problems, nil
}

// collect merges every map that carries a uid into queries. A check is defined
// once under `queries:` and referenced by uid from policy groups and from its
// parent's `variants:`, so merging keeps the definition and drops nothing.
func collect(node any, queries map[string]*query) {
	switch n := node.(type) {
	case map[string]any:
		if uid, ok := n["uid"].(string); ok && uid != "" {
			q := queries[uid]
			if q == nil {
				q = &query{uid: uid}
				queries[uid] = q
			}
			if s, ok := n["mql"].(string); ok {
				q.mql += s
			}
			q.filters = append(q.filters, filterTexts(n["filters"])...)
			if props, ok := n["props"].([]any); ok {
				for _, p := range props {
					if pm, ok := p.(map[string]any); ok {
						if pu, ok := pm["uid"].(string); ok {
							q.props = append(q.props, pu)
						}
					}
				}
			}
			if vs, ok := n["variants"].([]any); ok {
				for _, v := range vs {
					if vm, ok := v.(map[string]any); ok {
						if vu, ok := vm["uid"].(string); ok {
							q.variants = append(q.variants, vu)
						}
					}
				}
			}
		}
		for k, v := range n {
			// A group's filters belong to the group, which has no uid of the
			// usage shape; descend everywhere else.
			if k == "filters" {
				continue
			}
			collect(v, queries)
		}
	case []any:
		for _, v := range n {
			collect(v, queries)
		}
	}
}

// filterTexts returns the MQL of a `filters:` value in any of its forms: a
// string, a map with `mql`, or a list of either.
func filterTexts(v any) []string {
	switch f := v.(type) {
	case string:
		return []string{f}
	case map[string]any:
		if s, ok := f["mql"].(string); ok {
			return []string{s}
		}
	case []any:
		var res []string
		for _, item := range f {
			res = append(res, filterTexts(item)...)
		}
		return res
	}
	return nil
}

// nonPlatformIdents returns the identifiers in a filter other than
// asset.platform, asset.runtime and their method calls.
func nonPlatformIdents(filter string) []string {
	stripped := filterString.ReplaceAllString(filter, `""`)
	stripped = filterRegex.ReplaceAllString(stripped, `$1 ""`)
	var bad []string
	seen := map[string]bool{}
	for _, id := range filterIdent.FindAllString(stripped, -1) {
		if filterKeywords[id] || id == "asset.platform" || id == "asset.runtime" ||
			strings.HasPrefix(id, "asset.platform.") || strings.HasPrefix(id, "asset.runtime.") {
			continue
		}
		if !seen[id] {
			seen[id] = true
			bad = append(bad, id)
		}
	}
	return bad
}

func readsSource(mql string, s silentSource) bool {
	for _, r := range s.reads {
		if !r.MatchString(mql) {
			return false
		}
	}
	return true
}

// gateIsFirstStatement reports whether gate is one of the leading statements
// of mql, each on a line of its own, and the block of leading gates is not
// continued by an operator on the next line. A check that reads two silent
// sources starts with both gates, in either order; allGates says which lines
// count as gates. A gate joined with `||` would let the assertion pass on its
// own when the source is off.
func gateIsFirstStatement(mql, gate string, allGates map[string]bool) bool {
	var lines []string
	for _, l := range strings.Split(mql, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "//") || strings.HasPrefix(l, "#") {
			continue
		}
		lines = append(lines, l)
	}
	lead := 0
	found := false
	for lead < len(lines) && allGates[lines[lead]] {
		if lines[lead] == gate {
			found = true
		}
		lead++
	}
	if !found {
		return false
	}
	if lead < len(lines) {
		next := lines[lead]
		for _, op := range []string{"||", "&&", ".", "{", "==", "!="} {
			if strings.HasPrefix(next, op) {
				return false
			}
		}
	}
	return true
}

// TestRulesRejectEachViolation runs checkBundle over synthetic bundles, one per
// rule, so each rule is shown to fail on the shape it exists to reject. The
// shipped policies alone cannot show that: a rule that matches nothing would
// pass over them too.
//
// Synthetic: every bundle below is written for the rule it covers; no shipped
// check showed these shapes.
func TestRulesRejectEachViolation(t *testing.T) {
	const prop = `
    props:
      - uid: mondooAWSSecurityUsageWindowDays
        title: Days without use after which a principal is reported as unused
        mql: "90"`

	cases := []struct {
		name string
		yaml string
		want string // substring of the single expected problem; empty for none
	}{
		{
			name: "compliant check with variant",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-iam-role-admin-recently-used` + prop + `
    variants:
      - uid: mondoo-aws-security-usage-iam-role-admin-recently-used-aws
  - uid: mondoo-aws-security-usage-iam-role-admin-recently-used-aws
    filters: asset.platform == "aws"
    mql: |
      aws.iam.roles.where(createdAt < time.now - props.mondooAWSSecurityUsageWindowDays * time.day).all(
        lastUsedAt != empty && lastUsedAt > time.now - props.mondooAWSSecurityUsageWindowDays * time.day
      )
`,
		},
		{
			name: "compliant gated check",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-access-analyzer-unused-access-findings-resolved` + prop + `
    filters: asset.platform == "aws" || asset.runtime == /^aws/
    mql: |
      aws.iam.accessAnalyzer.analyzers.where(status == "ACTIVE" && type == /UNUSED_ACCESS$/) != empty
      aws.iam.accessAnalyzer.findings.none(type == /^Unused/ && props.mondooAWSSecurityUsageWindowDays > 0)
`,
		},
		{
			name: "no window prop",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-iam-role-admin-recently-used
    filters: asset.platform == "aws"
    mql: aws.iam.roles.all(lastUsedAt != empty && lastUsedAt > time.now - 90 * time.day)
`,
			want: "declares no mondoo<Provider>SecurityUsageWindowDays prop",
		},
		{
			name: "window prop declared but not read",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-iam-role-admin-recently-used` + prop + `
    filters: asset.platform == "aws"
    mql: aws.iam.roles.all(lastUsedAt != empty && lastUsedAt > time.now - 90 * time.day)
`,
			want: "mql does not read props.mondooAWSSecurityUsageWindowDays",
		},
		{
			name: "source predicate in filters",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-access-analyzer-unused-access-findings-resolved` + prop + `
    filters: |
      asset.platform == "aws" &&
      aws.iam.accessAnalyzer.analyzers.where(status == "ACTIVE") != empty
    mql: |
      aws.iam.accessAnalyzer.analyzers.where(status == "ACTIVE" && type == /UNUSED_ACCESS$/) != empty
      aws.iam.accessAnalyzer.findings.none(lastAccessedAt > time.now - props.mondooAWSSecurityUsageWindowDays * time.day)
`,
			want: "filters read aws.iam.accessAnalyzer.analyzers.where",
		},
		{
			name: "missing timestamp exempted",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-iam-role-admin-recently-used` + prop + `
    filters: asset.platform == "aws"
    mql: |
      aws.iam.roles.all(lastUsedAt == empty ||
        lastUsedAt > time.now - props.mondooAWSSecurityUsageWindowDays * time.day)
`,
			want: "`lastUsedAt == empty ||` passes a principal",
		},
		{
			name: "missing timestamp exempted through an index",
			yaml: `
queries:
  - uid: mondoo-m365-security-usage-privileged-users-recently-active
    props:
      - uid: mondooM365SecurityUsageWindowDays
        mql: "90"
    filters: asset.platform == "microsoft365"
    mql: |
      microsoft.users.all(signInActivity["lastSignInDateTime"] == null || parse.date(signInActivity["lastSignInDateTime"]) > time.now - props.mondooM365SecurityUsageWindowDays * time.day)
`,
			want: "passes a principal whose source reported nothing",
		},
		{
			name: "missing camelCase timestamp exempted",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-iam-access-keys-recently-used` + prop + `
    filters: asset.platform == "aws"
    mql: |
      aws.iam.credentialReport.all(accessKey1LastUsedDate == empty ||
        accessKey1LastUsedDate > time.now - props.mondooAWSSecurityUsageWindowDays * time.day)
`,
			want: "`accessKey1LastUsedDate == empty ||` passes a principal",
		},
		{
			name: "compliant check reading two silent sources",
			yaml: `
queries:
  - uid: mondoo-github-organization-security-usage-credentials-recently-used
    props:
      - uid: mondooGitHubOrganizationSecurityUsageWindowDays
        mql: "90"
    filters: asset.platform == "github-org"
    mql: |
      github.organization.oauthApps != null
      github.organization.personalAccessTokens != null
      github.organization.personalAccessTokens.all(lastUsedAt != empty && lastUsedAt > time.now - props.mondooGitHubOrganizationSecurityUsageWindowDays * time.day)
      github.organization.oauthApps.all(lastAccessedAt != empty && lastAccessedAt > time.now - props.mondooGitHubOrganizationSecurityUsageWindowDays * time.day)
`,
		},
		{
			name: "two silent sources, one gate missing",
			yaml: `
queries:
  - uid: mondoo-github-organization-security-usage-credentials-recently-used
    props:
      - uid: mondooGitHubOrganizationSecurityUsageWindowDays
        mql: "90"
    filters: asset.platform == "github-org"
    mql: |
      github.organization.personalAccessTokens != null
      github.organization.personalAccessTokens.all(lastUsedAt != empty && lastUsedAt > time.now - props.mondooGitHubOrganizationSecurityUsageWindowDays * time.day)
      github.organization.oauthApps.all(lastAccessedAt != empty && lastAccessedAt > time.now - props.mondooGitHubOrganizationSecurityUsageWindowDays * time.day)
`,
			want: "reads GitHub SAML credential authorizations",
		},
		{
			name: "silent source without gate",
			yaml: `
queries:
  - uid: mondoo-aws-security-usage-access-analyzer-unused-access-findings-resolved` + prop + `
    filters: asset.platform == "aws"
    mql: aws.iam.accessAnalyzer.findings.none(lastAccessedAt > time.now - props.mondooAWSSecurityUsageWindowDays * time.day)
`,
			want: "reads AWS IAM Access Analyzer findings",
		},
		{
			name: "gate joined with or",
			yaml: `
queries:
  - uid: mondoo-github-organization-security-usage-fine-grained-pats-recently-used
    props:
      - uid: mondooGitHubOrganizationSecurityUsageWindowDays
        mql: "90"
    filters: asset.platform == "github-org"
    mql: |
      github.organization.personalAccessTokens != null
      || github.organization.personalAccessTokens.all(lastUsedAt != empty && lastUsedAt > time.now - props.mondooGitHubOrganizationSecurityUsageWindowDays * time.day)
`,
			want: "reads GitHub fine-grained personal access tokens",
		},
		{
			name: "gate not the first statement",
			yaml: `
queries:
  - uid: mondoo-gcp-security-usage-iam-recommender-role-recommendations-applied
    props:
      - uid: mondooGCPSecurityUsageWindowDays
        mql: "90"
    filters: asset.platform == "gcp-project"
    mql: |
      gcp.project.recommendations.where(recommender == "google.iam.policy.Recommender").none(props.mondooGCPSecurityUsageWindowDays > 0)
      gcp.project.enabledServices.contains(name == "recommender.googleapis.com")
`,
			want: "reads GCP Recommender recommendations",
		},
		{
			name: "check without the usage marker is not checked",
			yaml: `
queries:
  - uid: mondoo-aws-security-iam-unused-credentials-disabled
    filters: asset.platform == "aws" && aws.iam.credentialReport != empty
    mql: aws.iam.credentialReport.all(accessKey1LastUsedDate == empty || accessKey1LastUsedDate > time.now - 90 * time.day)
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems, err := checkBundle([]byte(tc.yaml))
			require.NoError(t, err)
			if tc.want == "" {
				require.Empty(t, problems)
				return
			}
			require.Len(t, problems, 1, "problems: %v", problems)
			require.Contains(t, problems[0], tc.want)
		})
	}
}
