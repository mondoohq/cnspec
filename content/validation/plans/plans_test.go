// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

// Package plans holds static checks on Terraform plan variants. Like ../filters
// it only reads the bundle files, so it needs no providers and runs in the
// default `go test ./...`.
//
// The rule it enforces is that a plan variant does not judge a resource that the
// plan destroys. See "Terraform plan variants (`plans/`)" in ../README.md.
package plans

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

// guardedPolicies are the policies the rule is enforced for, relative to this
// package, with the number of plan variants each has to exceed. The floor
// catches a changed uid suffix, which would leave nothing to test.
var guardedPolicies = map[string]int{
	"../../mondoo-aws-resilience.mql.yaml":   30,
	"../../mondoo-aws-security.mql.yaml":     30,
	"../../mondoo-azure-resilience.mql.yaml": 5,
}

const (
	planVariant = "-terraform-plan"
	changes     = "terraform.plan.resourceChanges"
	guard       = "change.actions.any(_ != /delete|forget/)"
)

// TestPlanVariantsSkipDestroyedResources requires the guard in the first
// selection of every read of resourceChanges.
func TestPlanVariantsSkipDestroyedResources(t *testing.T) {
	for f, floor := range guardedPolicies {
		t.Run(filepath.Base(f), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			require.NoError(t, err)
			var bundle struct {
				Queries []struct {
					UID string `json:"uid"`
					MQL string `json:"mql"`
				} `json:"queries"`
			}
			require.NoError(t, yaml.Unmarshal(raw, &bundle))

			checked := 0
			for _, q := range bundle.Queries {
				if !strings.HasSuffix(q.UID, planVariant) || !strings.Contains(q.MQL, changes) {
					continue
				}
				checked++
				for _, sel := range unguarded(q.MQL) {
					t.Errorf("%s: selection without `%s`: %s", q.UID, guard, sel)
				}
			}
			// A suffix that silently matched nothing would make this test pass
			// while checking nothing.
			require.Greater(t, checked, floor, "too few plan variants; is the uid suffix still right?")
		})
	}
}

// TestUnguardedRejectsEachViolation keeps the rule honest while no shipped check
// would trip it.
func TestUnguardedRejectsEachViolation(t *testing.T) {
	for name, tc := range map[string]struct {
		mql  string
		want int
	}{
		"guarded":                     {changes + `.where(type == "a" && change.actions.any(_ != /delete|forget/)).all(change.after.x == true)`, 0},
		"guarded over lines":          {changes + "\n  .where(\n    type == \"a\" && change.actions.any(_ != /delete|forget/)\n  )\n  .all(change.after.x == true)", 0},
		"guarded without where":       {changes + `.none(type == "a" && change.actions.any(_ != /delete|forget/))`, 0},
		"no guard":                    {changes + `.where(type == "a").all(change.after.x == true)`, 1},
		"guard on the planned values": {changes + `.where(type == "a" && change.after != empty).all(change.after.y == true)`, 1},
		"guard on a field only":       {changes + `.where(type == "a" && change.after.x != empty).all(change.after.y == true)`, 1},
		"guard in the assertion": {
			changes + `.where(type == "a").all(change.actions.any(_ != /delete|forget/) && change.after.x == true)`, 1,
		},
		"second branch of an or": {changes + `.where(type == "a" && change.actions.any(_ != /delete|forget/) || type == "b").all(change.after.x == true)`, 1},
		"second statement": {
			changes + `.where(type == "a" && change.actions.any(_ != /delete|forget/)).all(change.after.x == true)` + "\n" +
				changes + `.where(type == "b").length > 0`, 1,
		},
		"no selection": {changes + ` != empty`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			require.Len(t, unguarded(tc.mql), tc.want)
		})
	}
}

// unguarded returns the first selection of each read of resourceChanges that has
// a branch without the guard.
func unguarded(mql string) []string {
	var bad []string
	for _, rest := range strings.Split(mql, changes)[1:] {
		sel := firstCall(rest)
		for _, branch := range strings.Split(sel, "||") {
			if !strings.Contains(branch, guard) {
				bad = append(bad, strings.Join(strings.Fields(changes+sel), " "))
				break
			}
		}
	}
	return bad
}

// firstCall returns the first method call in s, for example
// `.where(type == "a")`, or nothing when s does not start with one.
func firstCall(s string) string {
	s = strings.TrimSpace(s)
	open := strings.Index(s, "(")
	if !strings.HasPrefix(s, ".") || open < 0 || strings.ContainsAny(s[:open], " \n") {
		return ""
	}
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return s[:i+1]
			}
		}
	}
	return s
}
