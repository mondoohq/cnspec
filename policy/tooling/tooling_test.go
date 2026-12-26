// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package tooling

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

func TestBundleFormattedYaml(t *testing.T) {
	bundleStr := `
  owner_mrn: //test.sth
  policies:
  - uid: policy1
    groups:
    - filters: "true"
      checks:
      - uid: check-1
        mql: 1 == 2
      - uid: check-2
        mql: failme.name != ""
      queries:
      - uid: query-1
        mql: 1 == 1
      - mql: failme.name
        uid: query-2
`

	bundle, err := policy.BundleFromYAML([]byte(bundleStr))
	require.NoError(t, err)
	require.NotNil(t, bundle)

	data, err := bundle.ToYAML()
	require.NoError(t, err)

	formatted, err := Format(data)
	require.NoError(t, err)

	expectedStr := `owner_mrn: //test.sth
policies:
  - uid: policy1
    groups:
      - filters: "true"
        checks:
          - uid: check-1
            mql: 1 == 2
          - uid: check-2
            mql: failme.name != ""
        queries:
          - uid: query-1
            mql: 1 == 1
          - uid: query-2
            mql: failme.name
`
	require.Equal(t, expectedStr, string(formatted))
}

func TestParseCodeBlocks(t *testing.T) {
	md := "Disable the module.\n\n```bash\nmodprobe -r cramfs\n```\n\nThen confirm:\n\n~~~\nlsmod | grep cramfs\n~~~\n"
	require.Equal(t, []CodeBlock{
		{Lang: "bash", Code: "modprobe -r cramfs\n"},
		{Code: "lsmod | grep cramfs\n"},
	}, ParseCodeBlocks(md))

	require.Empty(t, ParseCodeBlocks("modprobe -r cramfs\n"), "a text without a fence has no code blocks")
}

// SkipProviderDownload installs nothing, so a provider that is missing is not an
// entry of the result.
func TestLint_SkipProviderDownload(t *testing.T) {
	bundle := []byte(`
policies:
  - uid: requires-a-provider
    name: Requires a provider
    require:
      - provider: not-installed
`)
	for _, opts := range []LintOptions{{}, {SkipProviderDownload: true}, {SkipProviderDownload: true, AutoUpdateProviders: true}} {
		for _, entry := range Lint(testutils.LinuxMock().Schema(), "a.mql.yaml", bundle, opts) {
			assert.NotContains(t, entry.Message, "requirements not met")
		}
	}
}
