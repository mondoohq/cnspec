// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBundleFormatter(t *testing.T) {
	data := `
# This is a comment
policies:
  - uid: sshd-server-policy
    authors:
      - name: Jane Doe
        email: jane@example.com
    tags:
      key: value
      another-key: another-value
    name: SSH Server Policy
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: query1
    version: "1.0.0"
    scoring_system: highest impact
    summary: Secure the SSH server
queries:
  - uid: query1
    docs:
      desc: |
        Secure Boot is required in order to ensure that the booting kernel hasn't been modified. It needs to be enabled in your computer's firmware and be supported by your Linux distribution.
      audit: |
        Run the "mokutil --sb-state" command and check whether it prints "SecureBoot enabled"
      remediation: |
        Enable Secure Boot in your computer's firmware and use a Linux distribution supporting Secure Boot
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
    impact: 100
    title: Ensure Secure Boot is enabled
`

	b, err := ParseYaml([]byte(data))
	require.NoError(t, err)
	formatted, err := FormatBundle(b, false)
	require.NoError(t, err)

	expected := `# This is a comment
policies:
  - uid: sshd-server-policy
    name: SSH Server Policy
    summary: Secure the SSH server
    version: 1.0.0
    tags:
      another-key: another-value
      key: value
    authors:
      - name: Jane Doe
        email: jane@example.com
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: query1
    scoring_system: highest impact
queries:
  - uid: query1
    title: Ensure Secure Boot is enabled
    impact: 100
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
    docs:
      desc: |
        Secure Boot is required in order to ensure that the booting kernel hasn't been modified. It needs to be enabled in your computer's firmware and be supported by your Linux distribution.
      audit: |
        Run the "mokutil --sb-state" command and check whether it prints "SecureBoot enabled"
      remediation: |
        Enable Secure Boot in your computer's firmware and use a Linux distribution supporting Secure Boot
`
	assert.Equal(t, expected, string(formatted))
}

func TestBundleSortAndFormat(t *testing.T) {
	data := `
policies:
  - uid: sshd-server-policy
    authors:
      - name: Jane Doe
        email: jane@example.com
    tags:
      key: value
      another-key: another-value
    name: SSH Server Policy
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: query1
            variants:
              - uid: variant2
              - uid: variant1
    version: "1.0.0"
    scoring_system: highest impact
queries:
  - uid: query2
    variants:
      - uid: variant1
      - uid: variant2
    docs:
      desc: |
        Secure Boot is required in order to ensure that the booting kernel hasn't been modified. It needs to be enabled in your computer's firmware and be supported by your Linux distribution.
      audit: |
        Run the "mokutil --sb-state" command and check whether it prints "SecureBoot enabled"
      remediation: |
        Enable Secure Boot in your computer's firmware and use a Linux distribution supporting Secure Boot
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
    impact: 100
    title: Ensure Secure Boot is enabled 2
  - uid: query1
    docs:
      desc: |
        Secure Boot is required in order to ensure that the booting kernel hasn't been modified. It needs to be enabled in your computer's firmware and be supported by your Linux distribution.
      audit: |
        Run the "mokutil --sb-state" command and check whether it prints "SecureBoot enabled"
      remediation: |
        Enable Secure Boot in your computer's firmware and use a Linux distribution supporting Secure Boot
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
    impact: 100
    title: Ensure Secure Boot is enabled
`

	b, err := ParseYaml([]byte(data))
	require.NoError(t, err)
	formatted, err := FormatBundle(b, true)
	require.NoError(t, err)
	expected := `policies:
  - uid: sshd-server-policy
    name: SSH Server Policy
    version: 1.0.0
    tags:
      another-key: another-value
      key: value
    authors:
      - name: Jane Doe
        email: jane@example.com
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: query1
            variants:
              - uid: variant1
              - uid: variant2
    scoring_system: highest impact
queries:
  - uid: query1
    title: Ensure Secure Boot is enabled
    impact: 100
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
    docs:
      desc: |
        Secure Boot is required in order to ensure that the booting kernel hasn't been modified. It needs to be enabled in your computer's firmware and be supported by your Linux distribution.
      audit: |
        Run the "mokutil --sb-state" command and check whether it prints "SecureBoot enabled"
      remediation: |
        Enable Secure Boot in your computer's firmware and use a Linux distribution supporting Secure Boot
  - uid: query2
    title: Ensure Secure Boot is enabled 2
    impact: 100
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
    variants:
      - uid: variant1
      - uid: variant2
    docs:
      desc: |
        Secure Boot is required in order to ensure that the booting kernel hasn't been modified. It needs to be enabled in your computer's firmware and be supported by your Linux distribution.
      audit: |
        Run the "mokutil --sb-state" command and check whether it prints "SecureBoot enabled"
      remediation: |
        Enable Secure Boot in your computer's firmware and use a Linux distribution supporting Secure Boot
`
	assert.Equal(t, expected, string(formatted))
}

func TestBundleSanitize(t *testing.T) {
	data := `
# This is a comment
policies:
  - uid: sshd-server-policy
    authors:
      - name: Jane Doe
        email: jane@example.com
    tags:
      key: value
      another-key: another-value
    name:      SSH Server Policy    
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: query1
    version: "1.0.0"
    scoring_system: highest impact
queries:
  - uid: query1
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
    impact: 100
    title: Ensure Secure Boot is enabled
  - uid: home-info
    mql: file(props.home) { path basename user group }
    title: Gather info about the user's home
    props:
    - uid: home
      title:     Home Directory
      mql: |
        "/home"
`

	b, err := ParseYaml([]byte(data))
	require.NoError(t, err)
	formatted, err := FormatBundle(b, false)
	require.NoError(t, err)

	expected := `# This is a comment
policies:
  - uid: sshd-server-policy
    name: SSH Server Policy
    version: 1.0.0
    tags:
      another-key: another-value
      key: value
    authors:
      - name: Jane Doe
        email: jane@example.com
    groups:
      - filters: asset.family.contains('unix')
        checks:
          - uid: query1
    scoring_system: highest impact
queries:
  - uid: query1
    title: Ensure Secure Boot is enabled
    impact: 100
    mql: |
      command('mokutil --sb-state').stdout.downcase.contains('secureboot enabled')
  - uid: home-info
    title: Gather info about the user's home
    props:
      - uid: home
        title: Home Directory
        mql: |
          "/home"
    mql: file(props.home) { path basename user group }
`
	assert.Equal(t, expected, string(formatted))
}

func TestBundleFormatter_Mql(t *testing.T) {
	data := `
props:
  - uid: bundleProp
    mql: "1+1"
policies:
  - uid: p1
    props:
      - uid: policyProp
        mql: "[1,2]"
    groups:
      - checks:
          - uid: inline
            mql: users.where(name=='root'){uid==0}
    risk_factors:
      - uid: rf
        checks:
          - uid: rfCheck
            mql: asset.name!=''
packs:
  - uid: pack
    queries:
      - uid: packQuery
        mql: packages.length>0
    groups:
      - queries:
          - uid: packGroupQuery
            mql: os.name!=empty
queries:
  - uid: q1
    props:
      - uid: queryProp
        mql: "'a'+'b'"
    mql: |
      sshd.config.params['Ciphers'].split(',').all(_!='3des-cbc'&&_!='aes128-cbc'&&_!='aes192-cbc'&&_!='aes256-cbc')
  - uid: unparseable
    mql: |
      a.b ==
  - uid: variantParent
    variants:
      - uid: q1
`

	b, err := ParseYaml([]byte(data))
	require.NoError(t, err)
	_, err = FormatBundle(b, false)
	require.NoError(t, err)

	assert.Equal(t, "1 + 1", b.Props[0].Mql)
	assert.Equal(t, "[1, 2]", b.Policies[0].Props[0].Mql)
	assert.Equal(t, "users.where(name == 'root') { uid == 0 }", b.Policies[0].Groups[0].Checks[0].Mql)
	assert.Equal(t, "asset.name != ''", b.Policies[0].RiskFactors[0].Checks[0].Mql)
	assert.Equal(t, "packages.length > 0", b.Packs[0].Queries[0].Mql)
	assert.Equal(t, "os.name != empty", b.Packs[0].Groups[0].Queries[0].Mql)
	assert.Equal(t, "'a' + 'b'", b.Queries[0].Props[0].Mql)

	// Long lines are broken, and the trailing newline of a block scalar is kept.
	assert.Equal(t, `sshd.config.params['Ciphers']
  .split(',')
  .all(_ != '3des-cbc' && _ != 'aes128-cbc' && _ != 'aes192-cbc' && _ != 'aes256-cbc')
`, b.Queries[0].Mql)

	// A query that does not parse is left as written.
	assert.Equal(t, "a.b ==\n", b.Queries[1].Mql)
	// A variant parent has no MQL and stays empty.
	assert.Equal(t, "", b.Queries[2].Mql)
}

// A filter with a uid keeps the list form, also when it is the only filter.
// depends_on comes after mql. A filter with MQL only is still written as its
// MQL.
func TestBundleFormatter_FilterDependsOn(t *testing.T) {
	data := `
queries:
  - uid: query1
    filters:
      - uid: unix
        mql: asset.family.contains("unix")
      - mql: users.length > 0
        depends_on: unix
    mql: users.length > 0
  - uid: query2
    filters:
      - uid: unix
        mql: asset.family.contains("unix")
    mql: users.length > 0
  - uid: query3
    filters:
      - mql: asset.family.contains("unix")
    mql: users.length > 0
`

	b, err := ParseYaml([]byte(data))
	require.NoError(t, err)
	formatted, err := FormatBundle(b, false)
	require.NoError(t, err)

	expected := `queries:
  - uid: query1
    filters:
      - uid: unix
        mql: asset.family.contains("unix")
      - mql: users.length > 0
        depends_on: unix
    mql: users.length > 0
  - uid: query2
    filters:
      - uid: unix
        mql: asset.family.contains("unix")
    mql: users.length > 0
  - uid: query3
    filters: asset.family.contains("unix")
    mql: users.length > 0
`
	assert.Equal(t, expected, string(formatted))
}
