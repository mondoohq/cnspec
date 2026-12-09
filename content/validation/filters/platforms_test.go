// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package filters

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/platforms"
	"sigs.k8s.io/yaml"
)

// TestFilterPlatformsExist rejects a filter that compares asset.platform, by
// == or by !=, with a name that no provider sets. It also rejects a filter
// that looks for a family that no provider sets, with
// asset.family.contains("x").
//
// Such a condition is never true, so the filter does not select the assets
// that its author expected. A family is a frequent cause: the tailscale
// provider sets "tailscale-org", "tailscale-device" and "tailscale-user", and
// "tailscale" is only their family, so `asset.platform == "tailscale"` matched
// no asset. Select a family with `asset.family.contains("linux")`.
//
// The names and the families are the generated platform lists of the
// providers, in the mql version of go.mod. A platform that a provider added
// after that version fails here until go.mod has a version with it. A bundle
// for a provider that is not in the mql repository has its platforms in
// otherProviderPlatforms and its families in otherProviderFamilies.
func TestFilterPlatformsExist(t *testing.T) {
	lists, err := platforms.All()
	require.NoError(t, err)
	knownNames := platforms.Names(lists)
	knownFamilies := platforms.Families(lists)

	var files []string
	for _, g := range contentGlobs {
		m, err := filepath.Glob(g)
		require.NoError(t, err)
		files = append(files, m...)
	}
	sort.Strings(files)
	// A glob that matched nothing would make this test pass while it checks
	// nothing. There are well over a hundred bundles.
	require.Greater(t, len(files), 100, "content globs matched too few files; is the path still right?")

	var unknown, unchecked []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		require.NoError(t, err)

		var doc any
		require.NoError(t, yaml.Unmarshal(raw, &doc), f)

		name := filepath.Base(f)
		found := filterPlatforms{
			knownNames:    slices.Concat(knownNames, otherProviderPlatforms[name]),
			knownFamilies: slices.Concat(knownFamilies, otherProviderFamilies[name]),
		}
		found.add(doc, "")
		for _, line := range found.unknown {
			unknown = append(unknown, name+": "+line)
		}
		for _, line := range found.unchecked {
			unchecked = append(unchecked, name+": "+line)
		}
	}

	// The test cannot judge these filters. It lists them, so that a reader
	// knows that they are not covered.
	t.Logf("%d filters read the platform or the family in a form that this test does not check:\n  %s",
		len(unchecked), strings.Join(unchecked, "\n  "))

	if len(unknown) > 0 {
		t.Errorf("filters name a platform or a family that no provider sets; "+
			"use a platform or a family of the provider, and asset.family.contains(...) for a family:\n  %s",
			strings.Join(unknown, "\n  "))
	}
}

// TestFilterPlatformsRejectsUnknownNames runs the rule of
// TestFilterPlatformsExist on a synthetic bundle, so that the rule fails this
// suite when it stops to match, also when no shipped filter breaks it.
func TestFilterPlatformsRejectsUnknownNames(t *testing.T) {
	const bundle = `
policies:
  - uid: example-policy
    groups:
      - filters: asset.platform == "tailscale" || asset.platform == "tailscale-org"
        checks:
          - uid: example-check
            filters:
              - mql: asset.platform == "linux"
          - uid: example-check-regex
            filters: asset.platform == /^tailscale/
          - uid: example-check-family
            filters: asset.family.contains("tailscale-org")
          - uid: example-check-family-regex
            filters: asset.family.contains(/tail|scale/)
          - uid: example-check-known
            filters: |
              asset.platform == "tailscale-device"
              asset.family.contains("tailscale")
`
	var doc any
	require.NoError(t, yaml.Unmarshal([]byte(bundle), &doc))

	found := filterPlatforms{
		knownNames:    []string{"tailscale-org", "tailscale-device"},
		knownFamilies: []string{"tailscale"},
	}
	found.add(doc, "")

	assert.ElementsMatch(t, []string{
		`example-policy: no provider sets the platform "tailscale"`,
		`example-check: no provider sets the platform "linux"`,
		`example-check-family: no provider sets the family "tailscale-org"`,
	}, found.unknown)
	assert.ElementsMatch(t, []string{
		`example-check-regex: asset.platform == /^tailscale/`,
		`example-check-family-regex: asset.family.contains(/tail|scale/)`,
	}, found.unchecked)
}

// otherProviderPlatforms are the platforms of providers that are not in the
// mql repository, for each bundle that is written for such a provider. The
// platform lists of mql do not have them, so this test accepts each name only
// in its own bundle.
var otherProviderPlatforms = map[string][]string{
	"mondoo-aoscx-security.mql.yaml":       {"aoscx"},
	"mondoo-bigip-security.mql.yaml":       {"bigip"},
	"mondoo-checkpoint-security.mql.yaml":  {"checkpoint-smartconsole"},
	"mondoo-cisco-apic-security.mql.yaml":  {"cisco-apic"},
	"mondoo-cisco-iosxe-security.mql.yaml": {"cisco-ios-xe"},
	"mondoo-cisco-iosxr-security.mql.yaml": {"cisco-ios-xr"},
	"mondoo-cisco-nxos-security.mql.yaml":  {"cisco-nx-os"},
	"mondoo-fortios-security.mql.yaml":     {"fortios"},
	"mondoo-junos-security.mql.yaml":       {"junos"},
	"mondoo-mcp-security.mql.yaml":         {"mcp"},
	"mondoo-panos-security.mql.yaml":       {"pan-os"},
	"mondoo-unifi-security.mql.yaml":       {"unifi"},
}

// otherProviderFamilies are the families of providers that are not in the mql
// repository, for each bundle that looks for such a family.
var otherProviderFamilies = map[string][]string{
	"mondoo-netscaler-security.mql.yaml": {"netscaler"},
}

// filterPlatforms collects the findings of the platform rule in the filters
// of one bundle.
type filterPlatforms struct {
	// knownNames are the platform names that a provider sets.
	knownNames []string
	// knownFamilies are the families that a provider sets.
	knownFamilies []string
	// unknown has one line for each filter and each name or family that is
	// not known.
	unknown []string
	// unchecked has one line for each filter that reads the platform or the
	// family in a form that the rule cannot judge, for example a regular
	// expression.
	unchecked []string
}

// add walks the YAML tree and adds the findings of each filter. A filter is
// the value of a `filters` key: a string, or a list of strings or of `mql:`
// items. uid is the uid of the nearest map that has one.
func (f *filterPlatforms) add(node any, uid string) {
	switch n := node.(type) {
	case map[string]any:
		if own, ok := n["uid"].(string); ok {
			uid = own
		}
		for key, value := range n {
			if key == "filters" {
				f.addFilters(value, uid)
				continue
			}
			f.add(value, uid)
		}
	case []any:
		for _, value := range n {
			f.add(value, uid)
		}
	}
}

func (f *filterPlatforms) addFilters(filters any, uid string) {
	switch n := filters.(type) {
	case string:
		f.addMQL(n, uid)
	case map[string]any:
		if mql, ok := n["mql"].(string); ok {
			f.addMQL(mql, uid)
		}
	case []any:
		for _, item := range n {
			f.addFilters(item, uid)
		}
	}
}

// The rule matches the text of a filter with these expressions. It does not
// parse the MQL.
var (
	// comparedPlatformName matches asset.platform == "x" and != "x".
	comparedPlatformName = regexp.MustCompile(`asset\.platform\s*[=!]=\s*["']([^"']*)["']`)
	// containedFamily matches asset.family.contains("x").
	containedFamily = regexp.MustCompile(`asset\.family\.contains\(\s*["']([^"']*)["']\s*\)`)
	// platformOrFamilyRead matches each read of asset.platform or asset.family.
	platformOrFamilyRead = regexp.MustCompile(`asset\.(platform|family)\b`)
)

// quotedValues returns the quoted string of each match of the expression in
// the filter.
func quotedValues(expression *regexp.Regexp, filter string) []string {
	var values []string
	for _, match := range expression.FindAllStringSubmatch(filter, -1) {
		values = append(values, match[1])
	}
	return values
}

func (f *filterPlatforms) addMQL(mql string, uid string) {
	names := quotedValues(comparedPlatformName, mql)
	families := quotedValues(containedFamily, mql)
	for _, name := range names {
		if !slices.Contains(f.knownNames, name) {
			f.unknown = append(f.unknown, fmt.Sprintf("%s: no provider sets the platform %q", uid, name))
		}
	}
	for _, family := range families {
		if !slices.Contains(f.knownFamilies, family) {
			f.unknown = append(f.unknown, fmt.Sprintf("%s: no provider sets the family %q", uid, family))
		}
	}
	if len(platformOrFamilyRead.FindAllString(mql, -1)) > len(names)+len(families) {
		f.unchecked = append(f.unchecked, uid+": "+strings.Join(strings.Fields(mql), " "))
	}
}
