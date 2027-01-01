// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
)

// Synthetic: a group with filters, a property set by the policy, variants, and
// an impact of the group's own.
const shippedFixture = `
policies:
  - uid: acme-linux
    name: Acme Linux
    version: 2.1.0
    require:
      - provider: os
    props:
      - uid: maxTries
        mql: "4"
    groups:
      - title: SSH
        filters: asset.family.contains("linux")
        checks:
          - uid: acme-linux-tries
            impact: 30
          - uid: acme-linux-both
queries:
  - uid: acme-linux-tries
    title: Few tries
    impact: 80
    tags:
      compliance/x: "1"
    filters: package("openssh-server").installed
    props:
      - uid: maxTries
    mql: sshd.config.params["MaxAuthTries"] <= props.maxTries
    docs:
      desc: Why.
      remediation:
        - id: cli
          desc: Set it.
  - uid: acme-linux-both
    title: Both
    variants:
      - uid: acme-linux-both-a
      - uid: acme-linux-both-b
  - uid: acme-linux-both-a
    filters: asset.platform == "debian"
    mql: users.length > 0
  - uid: acme-linux-both-b
    filters: asset.platform != "debian"
    mql: users.length > 1
`

func TestCopyCheck(t *testing.T) {
	src, err := policy.BundleFromYAML([]byte(shippedFixture))
	require.NoError(t, err)
	tries, err := CopyCheck(src, "acme-linux", "acme-linux-tries")
	require.NoError(t, err)
	assert.Equal(t, "Few tries", tries.Title)
	assert.Zero(t, tries.Impact, "the shipped one stays")
	tries.Requirements = []string{"R-1"}
	both, err := CopyCheck(src, "acme-linux", "acme-linux-both")
	require.NoError(t, err)

	file := filepath.Join(t.TempDir(), "team-policy.mql.yaml")
	plan, err := PlanChecks(file, nil, []CopiedCheck{tries, both})
	require.NoError(t, err)
	assert.Equal(t, []string{"tries", "acme-linux-both"}, plan.Copies, "a uid of 4 characters does not lint")
	require.NoError(t, plan.Write())

	b, err := ParseYaml(plan.Data)
	require.NoError(t, err)
	p := b.Policies[0]
	assert.Equal(t, "os", p.Require[0].Provider)
	assert.Equal(t, "linux", p.Tags[PlatformTag])
	require.Len(t, p.Groups, 1)
	g := p.Groups[0]
	assert.Equal(t, "From Acme Linux: SSH", g.Title)
	assert.Equal(t, []string{`asset.family.contains("linux")`}, filterMQL(g.Filters))
	require.Len(t, g.Checks, 2)
	q := g.Checks[0]
	assert.EqualValues(t, 30, q.Impact.Value.Value)
	assert.Equal(t, []string{`package("openssh-server").installed`}, filterMQL(q.Filters))
	assert.Equal(t, "4", q.Props[0].Mql)
	assert.Equal(t, "Set it.", q.Docs.Remediation.Items[0].Desc)
	assert.Equal(t, map[string]string{"compliance/x": "1", RequirementsTag: "R-1", CopiedFromTag: "acme-linux/acme-linux-tries@2.1.0"}, q.Tags)
	require.Len(t, b.Queries, 2)
	for i, v := range g.Checks[1].Variants {
		assert.Equal(t, b.Queries[i].Uid, v.Uid)
	}

	// with a severity of the user's; a variant's own does not hide it
	both.Impact = 95
	both.data = []byte(strings.Replace(string(both.data), "mql: users.length > 0", "impact: 10\n    mql: users.length > 0", 1))
	require.Contains(t, string(both.data), "impact: 10")
	rated, err := PlanChecks(filepath.Join(t.TempDir(), "rated.mql.yaml"), nil, []CopiedCheck{both})
	require.NoError(t, err)
	rb, err := ParseYaml(rated.Data)
	require.NoError(t, err)
	assert.EqualValues(t, 95, rb.Policies[0].Groups[0].Checks[0].Impact.Value.Value)
	for _, v := range rb.Queries {
		assert.Nil(t, v.Impact)
	}

	// again: no second copy, the requirements are added
	tries.Requirements = []string{"R-1", "R-2"}
	plan, err = PlanChecks(file, nil, []CopiedCheck{tries})
	require.NoError(t, err)
	assert.Equal(t, []string{"tries"}, plan.Copies)
	assert.Empty(t, plan.Added)
	assert.Contains(t, string(plan.Data), RequirementsTag+": R-1, R-2")
	assert.Equal(t, 1, strings.Count(string(plan.Data), "Few tries"))

	// the policy it is from has it
	own := filepath.Join(t.TempDir(), "acme.mql.yaml")
	require.NoError(t, os.WriteFile(own, []byte(shippedFixture), 0o600))
	plan, err = PlanChecks(own, nil, []CopiedCheck{tries})
	require.NoError(t, err)
	assert.Empty(t, plan.Added)

	// a policy with its uid that lacks the check gets it: a new file with the
	// policy's name, also when a new check has the uid, and one with other checks
	named := filepath.Join(t.TempDir(), "acme-linux.mql.yaml")
	for _, checks := range [][]NewCheck{nil, {{UID: "acme-linux-tries", Title: "Mine", MQL: "true"}}} {
		plan, err = PlanChecks(named, checks, []CopiedCheck{tries, both})
		require.NoError(t, err)
		assert.Equal(t, "acme-linux", plan.Policy)
		assert.Len(t, plan.Added, len(checks)+4, "both checks and two variants")
		assert.Equal(t, 1, strings.Count(string(plan.Data), "title: Few tries"))
		assert.Equal(t, 1, strings.Count(string(plan.Data), "title: Both"))
	}
	require.NoError(t, os.WriteFile(named, []byte(strings.Replace(shippedFixture, "          - uid: acme-linux-both\n", "", 1)), 0o600))
	plan, err = PlanChecks(named, nil, []CopiedCheck{tries, both})
	require.NoError(t, err)
	assert.Equal(t, "acme-linux-tries", plan.Copies[0])
	assert.Contains(t, plan.Added, plan.Copies[1], "it is in queries only, which no scan runs")

	sources, err := tries.Sources()
	require.NoError(t, err)
	var mql []string
	for _, s := range sources {
		mql = append(mql, strings.TrimSpace(s.MQL))
	}
	assert.ElementsMatch(t, []string{"4", `sshd.config.params["MaxAuthTries"] <= props.maxTries`,
		`package("openssh-server").installed`, `asset.family.contains("linux")`}, mql)

	_, err = CopyCheck(src, "acme-linux", "acme-linux-none")
	assert.ErrorContains(t, err, "has no check")
}

// The checks of the policies in content/ can be copied: a copy has its text, its
// properties and its variants, and the bundle it is added to is complete.
func TestCopyCheckOfContent(t *testing.T) {
	files, err := filepath.Glob("../../content/*.mql.yaml")
	require.NoError(t, err)
	n := 0
	for _, file := range files {
		if n > 1500 && !strings.Contains(file, "linux") {
			continue // enough: the large cloud policies take seconds
		}
		src, err := policy.BundleFromYAML(must(os.ReadFile(file)))
		require.NoError(t, err)
		for _, p := range src.Policies {
			var copies []CopiedCheck
			for _, g := range p.Groups {
				for _, c := range g.Checks {
					copied, err := CopyCheck(src, p.Uid, c.Uid)
					require.NoError(t, err)
					copies = append(copies, copied)
				}
			}
			plan, err := PlanChecks(filepath.Join(t.TempDir(), "team.mql.yaml"), nil, copies)
			require.NoError(t, err)
			b, err := ParseYaml(plan.Data)
			require.NoError(t, err)
			uids := QueryUIDs(b)
			for _, q := range queriesOf(b) {
				n++
				assert.True(t, q.Mql != "" || len(q.Variants) > 0, "%s has no text", q.Uid)
				for _, v := range q.Variants {
					assert.True(t, uids[v.Uid], "%s lacks %s", q.Uid, v.Uid)
				}
				for _, prop := range q.Props {
					assert.NotEmpty(t, prop.Mql, "%s: %s", q.Uid, prop.Uid)
				}
			}
		}
	}
	t.Logf("%d queries", n)
	assert.Greater(t, n, 1000)
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
