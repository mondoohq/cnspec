// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/types"
	"google.golang.org/protobuf/proto"
	"gopkg.in/yaml.v3"
)

func TestPropertyKind_Parse(t *testing.T) {
	for name, want := range map[string]policy.PropertyKind{
		"":                            policy.PropertyKind_PROPERTY_KIND_UNSPECIFIED,
		"string":                      policy.PropertyKind_PROPERTY_KIND_STRING,
		"string_list":                 policy.PropertyKind_PROPERTY_KIND_STRING_LIST,
		"hostname_list":               policy.PropertyKind_PROPERTY_KIND_HOSTNAME_LIST,
		"Text":                        policy.PropertyKind_PROPERTY_KIND_TEXT,
		"enum":                        policy.PropertyKind_PROPERTY_KIND_ENUM,
		"path":                        policy.PropertyKind_PROPERTY_KIND_PATH,
		"PROPERTY_KIND_HOSTNAME_LIST": policy.PropertyKind_PROPERTY_KIND_HOSTNAME_LIST,
	} {
		got, err := policy.ParsePropertyKind(name)
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}

	_, err := policy.ParsePropertyKind("secret")
	assert.Error(t, err)
}

func TestPropertyKind_JSONAndYAML(t *testing.T) {
	type wrapper struct {
		Kind policy.PropertyKind `json:"kind" yaml:"kind"`
	}

	data, err := json.Marshal(wrapper{Kind: policy.PropertyKind_PROPERTY_KIND_HOSTNAME_LIST})
	require.NoError(t, err)
	assert.JSONEq(t, `{"kind":"hostname_list"}`, string(data))

	var w wrapper
	require.NoError(t, json.Unmarshal([]byte(`{"kind":"string_list"}`), &w))
	assert.Equal(t, policy.PropertyKind_PROPERTY_KIND_STRING_LIST, w.Kind)
	require.NoError(t, json.Unmarshal([]byte(`{"kind":4}`), &w))
	assert.Equal(t, policy.PropertyKind_PROPERTY_KIND_TEXT, w.Kind)
	assert.Error(t, json.Unmarshal([]byte(`{"kind":"nope"}`), &w))

	out, err := yaml.Marshal(wrapper{Kind: policy.PropertyKind_PROPERTY_KIND_PATH})
	require.NoError(t, err)
	assert.Equal(t, "kind: path\n", string(out))
	require.NoError(t, yaml.Unmarshal([]byte("kind: enum\n"), &w))
	assert.Equal(t, policy.PropertyKind_PROPERTY_KIND_ENUM, w.Kind)
}

func TestPropertyPrompt_ValidateValue(t *testing.T) {
	prompt := func(kind policy.PropertyKind, v *policy.PropertyValidation) *policy.PropertyPrompt {
		return &policy.PropertyPrompt{Question: "q", Kind: kind, Validation: v}
	}
	str := policy.PropertyKind_PROPERTY_KIND_STRING
	strList := policy.PropertyKind_PROPERTY_KIND_STRING_LIST
	hosts := policy.PropertyKind_PROPERTY_KIND_HOSTNAME_LIST
	text := policy.PropertyKind_PROPERTY_KIND_TEXT
	enum := policy.PropertyKind_PROPERTY_KIND_ENUM
	path := policy.PropertyKind_PROPERTY_KIND_PATH

	tooManyItems := make([]string, policy.PropertyListMaxItems+1)
	for i := range tooManyItems {
		tooManyItems[i] = "item" + strings.Repeat("x", i)
	}

	cases := []struct {
		name   string
		prompt *policy.PropertyPrompt
		value  []string
		ok     bool
	}{
		// the empty value means not decided
		{"empty list", prompt(strList, nil), []string{}, false},
		{"empty string", prompt(str, nil), []string{""}, false},

		{"string", prompt(str, nil), []string{"root"}, true},
		{"string takes one value", prompt(str, nil), []string{"a", "b"}, false},
		{"string control char", prompt(str, nil), []string{"a\tb"}, false},
		{"string newline", prompt(str, nil), []string{"a\nb"}, false},
		{"string too long", prompt(str, nil), []string{strings.Repeat("a", policy.PropertyStringMaxBytes+1)}, false},
		{"string invalid utf-8", prompt(str, nil), []string{"\xff"}, false},
		{"string pattern is anchored", prompt(str, &policy.PropertyValidation{Pattern: `[0-9]+[MG]`}), []string{"x2Gx"}, false},
		{"string pattern", prompt(str, &policy.PropertyValidation{Pattern: `[0-9]+[MG]`}), []string{"2G"}, true},
		{"string min_length", prompt(str, &policy.PropertyValidation{MinLength: 3}), []string{"ab"}, false},
		{"string max_length", prompt(str, &policy.PropertyValidation{MaxLength: 3}), []string{"abcd"}, false},

		{"string list", prompt(strList, nil), []string{"root", "admin"}, true},
		{"string list duplicate", prompt(strList, nil), []string{"root", "root"}, false},
		{"string list too many", prompt(strList, nil), tooManyItems, false},
		{"string list item_pattern", prompt(strList, &policy.PropertyValidation{ItemPattern: `[a-z]+`}), []string{"root", "Admin"}, false},
		{"string list max_items", prompt(strList, &policy.PropertyValidation{MaxItems: 1}), []string{"a", "b"}, false},
		{"string list min_items", prompt(strList, &policy.PropertyValidation{MinItems: 2}), []string{"a"}, false},
		{"string list empty item", prompt(strList, nil), []string{"a", ""}, false},

		{"hosts", prompt(hosts, nil), []string{"ntp.ubuntu.com", "10.0.0.1", "2001:db8::1"}, true},
		{"host with port", prompt(hosts, nil), []string{"ntp.ubuntu.com:123"}, false},
		{"host with option", prompt(hosts, nil), []string{"pool.ntp.org iburst"}, false},
		{"host leading dash", prompt(hosts, nil), []string{"-ntp"}, false},
		{"host label too long", prompt(hosts, nil), []string{strings.Repeat("a", 64) + ".com"}, false},
		{"host ipv6 zone", prompt(hosts, nil), []string{"fe80::1%eth0"}, false},
		{"host underscore", prompt(hosts, nil), []string{"ntp_1.example.com"}, false},

		{"text", prompt(text, nil), []string{"Authorized users only.\nAll activity may be monitored."}, true},
		{"text crlf is normalized", prompt(text, &policy.PropertyValidation{Forbid: []string{"\r"}}), []string{"a\r\nb"}, true},
		{"text lone cr", prompt(text, nil), []string{"a\rb"}, false},
		{"text tab", prompt(text, nil), []string{"a\tb"}, false},
		{"text too long", prompt(text, nil), []string{strings.Repeat("a", policy.PropertyTextMaxBytes+1)}, false},
		{"text max_lines", prompt(text, &policy.PropertyValidation{MaxLines: 2}), []string{"a\nb\nc"}, false},
		{"text trailing newline is not a line", prompt(text, &policy.PropertyValidation{MaxLines: 2}), []string{"a\nb\n"}, true},
		{"text forbid", prompt(text, &policy.PropertyValidation{Forbid: []string{`\m`}}), []string{`Welcome to \m`}, false},
		{"text pattern per line", prompt(text, &policy.PropertyValidation{Pattern: `[A-Za-z .]*`}), []string{"Good line.\nbad: line"}, false},

		{"enum", prompt(enum, &policy.PropertyValidation{Values: []string{"server", "pool"}}), []string{"pool"}, true},
		{"enum is case-sensitive", prompt(enum, &policy.PropertyValidation{Values: []string{"server", "pool"}}), []string{"Pool"}, false},

		{"path", prompt(path, nil), []string{"/etc/chrony/sources.d"}, true},
		{"windows path", prompt(path, nil), []string{`C:\Windows\Temp`}, true},
		{"relative path", prompt(path, nil), []string{"etc/chrony"}, false},
		{"path dotdot", prompt(path, nil), []string{"/etc/../root"}, false},
		{"path glob", prompt(path, nil), []string{"/etc/*.conf"}, false},
		{"path under", prompt(path, &policy.PropertyValidation{Under: []string{"/etc/ssh"}}), []string{"/etc/ssh/sshd_config.d"}, true},
		{"path under matches whole segments", prompt(path, &policy.PropertyValidation{Under: []string{"/etc/ssh"}}), []string{"/etc/sshd"}, false},

		{"no kind", prompt(policy.PropertyKind_PROPERTY_KIND_UNSPECIFIED, nil), []string{"a"}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.prompt.ValidateValue(tc.value)
			if tc.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestPropertyPrompt_ValidationErrors(t *testing.T) {
	cases := []struct {
		name  string
		kind  policy.PropertyKind
		v     *policy.PropertyValidation
		wants []string
	}{
		{"none", policy.PropertyKind_PROPERTY_KIND_STRING, nil, nil},
		{"valid string", policy.PropertyKind_PROPERTY_KIND_STRING, &policy.PropertyValidation{Pattern: `[a-z]+`, MaxLength: 32}, nil},
		{"field of another kind", policy.PropertyKind_PROPERTY_KIND_STRING, &policy.PropertyValidation{MaxItems: 3}, []string{"max_items does not apply"}},
		{"not RE2", policy.PropertyKind_PROPERTY_KIND_STRING, &policy.PropertyValidation{Pattern: `(?=a)`}, []string{"not a valid RE2"}},
		{"looser than the kind", policy.PropertyKind_PROPERTY_KIND_TEXT, &policy.PropertyValidation{MaxLength: 5000}, []string{"exceeds the limit"}},
		{"min over max", policy.PropertyKind_PROPERTY_KIND_HOSTNAME_LIST, &policy.PropertyValidation{MinItems: 4, MaxItems: 2}, []string{"greater than max_items"}},
		{"too many items", policy.PropertyKind_PROPERTY_KIND_STRING_LIST, &policy.PropertyValidation{MaxItems: 100}, []string{"exceeds the limit of 64"}},
		{"enum without values", policy.PropertyKind_PROPERTY_KIND_ENUM, nil, []string{"needs validation values"}},
		{"enum duplicate", policy.PropertyKind_PROPERTY_KIND_ENUM, &policy.PropertyValidation{Values: []string{"a", "a"}}, []string{"listed twice"}},
		{"under relative", policy.PropertyKind_PROPERTY_KIND_PATH, &policy.PropertyValidation{Under: []string{"etc"}}, []string{"not an absolute path"}},
		{"empty forbid", policy.PropertyKind_PROPERTY_KIND_TEXT, &policy.PropertyValidation{Forbid: []string{""}}, []string{"empty string"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &policy.PropertyPrompt{Question: "q", Kind: tc.kind, Validation: tc.v}
			errs := p.ValidationErrors()
			require.Len(t, errs, len(tc.wants), "%v", errs)
			for i := range tc.wants {
				assert.Contains(t, errs[i].Error(), tc.wants[i])
			}
		})
	}
}

func TestLiteralPropertyValue(t *testing.T) {
	cases := []struct {
		mql     string
		value   []string
		list    bool
		literal bool
	}{
		{`return ""`, []string{""}, false, true},
		{`""`, []string{""}, false, true},
		{`return []`, []string{}, true, true},
		{`[]`, []string{}, true, true},
		{`return "server"`, []string{"server"}, false, true},
		{`["a", "b"]`, []string{"a", "b"}, true, true},
		{`return ["a", 1]`, nil, true, false},
		{`return 1`, nil, false, false},
		{`return asset.name`, nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.mql, func(t *testing.T) {
			bundle, err := mqlc.Compile(tc.mql, nil, conf)
			require.NoError(t, err)
			value, list, ok := policy.LiteralPropertyValue(bundle)
			assert.Equal(t, tc.literal, ok)
			if tc.literal {
				assert.Equal(t, tc.value, value)
				assert.Equal(t, tc.list, list)
			}
		})
	}
}

func testPrompt() *policy.PropertyPrompt {
	return &policy.PropertyPrompt{
		Question: "Which NTP servers should this host use?",
		Kind:     policy.PropertyKind_PROPERTY_KIND_HOSTNAME_LIST,
		Required: true,
		Validation: &policy.PropertyValidation{
			MaxItems: 8,
		},
		Suggestions: []*policy.PropertySuggestion{
			{Value: []string{"ntp.ubuntu.com"}, Label: "Ubuntu NTP service", Recommended: true},
		},
	}
}

func TestProperty_MergeAndCloneKeepPrompt(t *testing.T) {
	prop := &policy.Property{Uid: "ntpServers", Mql: "return []", Prompt: testPrompt()}

	clone := prop.Clone()
	require.NotNil(t, clone.Prompt)
	assert.True(t, proto.Equal(clone.Prompt, prop.Prompt))
	clone.Prompt.Question = "changed"
	assert.NotEqual(t, "changed", prop.Prompt.Question, "a clone does not share its prompt")

	withoutPrompt := &policy.Property{Uid: "ntpServers"}
	withoutPrompt.Merge(prop)
	require.NotNil(t, withoutPrompt.Prompt)
	assert.True(t, proto.Equal(withoutPrompt.Prompt, prop.Prompt))

	own := &policy.Property{Uid: "ntpServers", Prompt: &policy.PropertyPrompt{Question: "own"}}
	own.Merge(prop)
	assert.Equal(t, "own", own.Prompt.Question, "merge keeps a prompt that is set")
}

// A policy-level property that applies to a query's property with `for`
// brings its prompt along, so the check's own copy needs no prompt.
func TestPropsCache_PolicyPropertyPromptReplacesQueryProperty(t *testing.T) {
	queryPropMrn := "//test.sth/queries/check-ntp/properties/ntpServers"
	policyPropMrn := "//test.sth/policies/p1/properties/ntpServers"

	cache := policy.NewPropsCache()
	cache.Add(&policy.Property{Mrn: queryPropMrn, Mql: "return []"})
	cache.Add(&policy.Property{
		Mrn:    policyPropMrn,
		Mql:    "return []",
		For:    []*policy.ObjectRef{{Mrn: queryPropMrn}},
		Prompt: testPrompt(),
	})

	prop, name, err := cache.Get(queryPropMrn)
	require.NoError(t, err)
	assert.Equal(t, "ntpServers", name)
	require.NotNil(t, prop.Prompt)
	assert.Equal(t, testPrompt().Question, prop.Prompt.Question)
}

func promptPolicyYaml(policyQuestion, queryQuestion, secretQuestion string) string {
	return `
policies:
  - uid: chrony
    name: Chrony
    version: "1.0.0"
    props:
      - uid: bannerText
        title: Banner text
        mql: return ""
        for:
          - uid: bannerText
        prompt:
          question: ` + policyQuestion + `
          kind: text
          required: true
    groups:
      - title: Time
        checks:
          - uid: check-ntp
          - uid: check-banner

queries:
  - uid: check-ntp
    title: NTP servers are set
    props:
      - uid: ntpServers
        title: NTP servers
        mql: return []
        prompt:
          question: ` + queryQuestion + `
          kind: hostname_list
          required: true
          suggestions:
            - value: [ntp.ubuntu.com]
              label: Ubuntu NTP service
    mql: props.ntpServers == [] || props.ntpServers.length > 0
    docs:
      remediation:
        items:
          - id: bash
            desc: Configure chrony.
        secrets:
          - name: someSecret
            format: opaque
            question: ` + secretQuestion + `
  - uid: check-banner
    title: Banner is set
    props:
      - uid: bannerText
        title: Banner text
        mql: return ""
    mql: props.bannerText == "" || props.bannerText.length > 0
`
}

// A prompt and a remediation secret are content: changing them changes the
// content checksums, never the execution checksums, since a scan runs the
// same thing either way.
func TestPolicyChecksums_PromptIsContentNotExecution(t *testing.T) {
	now := time.Now()
	before := policyChecksumsFor(t, now, promptPolicyYaml("Which banner?", "Which servers?", "Which secret?"))

	t.Run("the same content keeps it", func(t *testing.T) {
		again := policyChecksumsFor(t, now, promptPolicyYaml("Which banner?", "Which servers?", "Which secret?"))
		assert.Equal(t, getChecksums(before), getChecksums(again))
	})

	for name, yml := range map[string]string{
		"a policy property's prompt": promptPolicyYaml("Which banner text?", "Which servers?", "Which secret?"),
		"a query property's prompt":  promptPolicyYaml("Which banner?", "Which NTP servers?", "Which secret?"),
		"a remediation secret":       promptPolicyYaml("Which banner?", "Which servers?", "Which secret value?"),
	} {
		t.Run(name, func(t *testing.T) {
			after := policyChecksumsFor(t, now, yml)
			assert.NotEqual(t, before.LocalContentChecksum, after.LocalContentChecksum)
			assert.NotEqual(t, before.GraphContentChecksum, after.GraphContentChecksum)
			assert.Equal(t, before.LocalExecutionChecksum, after.LocalExecutionChecksum)
			assert.Equal(t, before.GraphExecutionChecksum, after.GraphExecutionChecksum)
		})
	}
}

func TestBundle_PromptAndSecretsSurviveCompileAndYAML(t *testing.T) {
	yml := promptPolicyYaml("Which banner?", "Which servers?", "Which secret?")
	bundle, err := policy.BundleFromYAML([]byte(yml))
	require.NoError(t, err)

	q := bundle.Queries[0]
	require.NotNil(t, q.Props[0].Prompt)
	assert.Equal(t, policy.PropertyKind_PROPERTY_KIND_HOSTNAME_LIST, q.Props[0].Prompt.Kind)
	assert.Equal(t, []string{"ntp.ubuntu.com"}, q.Props[0].Prompt.Suggestions[0].Value)
	require.Len(t, q.Docs.Remediation.Secrets, 1)
	assert.Equal(t, "someSecret", q.Docs.Remediation.Secrets[0].Name)
	assert.Equal(t, policy.PropertyKind_PROPERTY_KIND_TEXT, bundle.Policies[0].Props[0].Prompt.Kind)

	out, err := bundle.ToYAML()
	require.NoError(t, err)
	again, err := policy.BundleFromYAML(out)
	require.NoError(t, err)
	assert.True(t, proto.Equal(q.Props[0].Prompt, again.Queries[0].Props[0].Prompt))
	assert.True(t, proto.Equal(q.Docs.Remediation, again.Queries[0].Docs.Remediation))

	bundleMap, err := bundle.Compile(context.Background(), conf.Schema, nil)
	require.NoError(t, err)
	compiled := bundleMap.Queries["//local.cnspec.io/run/local-execution/queries/check-ntp"]
	require.NotNil(t, compiled)
	require.NotNil(t, compiled.Props[0].Prompt)
	assert.Equal(t, "Which servers?", compiled.Props[0].Prompt.Question)
	require.Len(t, compiled.Docs.Remediation.Secrets, 1)
}

func TestRemediation_JSONKeepsListFormWithoutSecrets(t *testing.T) {
	r := &policy.Remediation{Items: []*policy.TypedDoc{{Id: "bash", Desc: "x"}}}
	data, err := json.Marshal(r)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"id":"bash","desc":"x"}]`, string(data))

	r.Secrets = []*policy.RemediationSecret{{Name: "s", Format: "opaque", Question: "q"}}
	data, err = json.Marshal(r)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[{"id":"bash","desc":"x"}],"secrets":[{"name":"s","format":"opaque","question":"q"}]}`, string(data))

	var back policy.Remediation
	require.NoError(t, json.Unmarshal(data, &back))
	assert.True(t, proto.Equal(r, &back))
}

// `return []` has no element type. A prompted list property holds strings, so
// it is typed as a string array, and a check can work on its items.
func TestProperty_EmptyPromptedListIsAStringArray(t *testing.T) {
	prompted := &policy.Property{Uid: "ntpServers", Mql: "return []", Prompt: testPrompt()}
	_, err := prompted.RefreshChecksumAndType(conf)
	require.NoError(t, err)
	assert.Equal(t, string(types.Array(types.String)), prompted.Type)

	plain := &policy.Property{Uid: "ntpServers", Mql: "return []"}
	_, err = plain.RefreshChecksumAndType(conf)
	require.NoError(t, err)
	assert.Equal(t, string(types.Array(types.Unset)), plain.Type)
}
