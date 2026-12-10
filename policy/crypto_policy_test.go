// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/cnspec/policy"
	"google.golang.org/protobuf/proto"
)

const cryptoBundleYAML = `
policies:
  - uid: crypto-example
    name: Crypto example
    version: 1.0.0
    scoring_system: data only
    crypto:
      standard: nist-ir-8547
      extends: crypto-base
      rules:
        - match:
            primitive: [signature, pke, key-agree]
            quantum_safe: false
            classical_security_level_at_most: 112
          classification: deprecated
          disallowed_after: "2030-12-31"
          clause: "NIST IR 8547 §4.1.1"
        - match:
            name: [ML-KEM-768]
            broken: false
          classification: approved
      protocols:
        TLSv1.0: disallowed
      certificates:
        expiring_within_days: 30
      risk:
        disallowed: 90
        expired: 100
      after_deadline: disallowed
`

func TestCryptoPolicyFromYAML(t *testing.T) {
	b, err := policy.BundleFromYAML([]byte(cryptoBundleYAML))
	require.NoError(t, err)
	require.Len(t, b.Policies, 1)
	c := b.Policies[0].Crypto
	require.NotNil(t, c)

	assert.Equal(t, "nist-ir-8547", c.Standard)
	assert.Equal(t, "crypto-base", c.Extends)
	require.Len(t, c.Rules, 2)
	r := c.Rules[0]
	assert.Equal(t, []string{"signature", "pke", "key-agree"}, r.Match.Primitive)
	require.NotNil(t, r.Match.QuantumSafe)
	assert.False(t, *r.Match.QuantumSafe)
	assert.Nil(t, r.Match.Broken)
	assert.EqualValues(t, 112, r.Match.ClassicalSecurityLevelAtMost)
	assert.Equal(t, "deprecated", r.Classification)
	assert.Equal(t, "2030-12-31", r.DisallowedAfter)
	assert.Equal(t, "NIST IR 8547 §4.1.1", r.Clause)
	require.NotNil(t, c.Rules[1].Match.Broken)
	assert.False(t, *c.Rules[1].Match.Broken)
	assert.Equal(t, map[string]string{"TLSv1.0": "disallowed"}, c.Protocols)
	assert.EqualValues(t, 30, c.Certificates.ExpiringWithinDays)
	assert.Equal(t, map[string]int32{"disallowed": 90, "expired": 100}, c.Risk)
	assert.Equal(t, "disallowed", c.AfterDeadlineClassification())
	require.NoError(t, c.Validate())

	// round trip through YAML keeps every field
	out, err := b.ToYAML()
	require.NoError(t, err)
	b2, err := policy.BundleFromYAML(out)
	require.NoError(t, err)
	assert.True(t, proto.Equal(b2.Policies[0].Crypto, c))

	// a crypto-only policy compiles
	_, err = b.Compile(context.Background(), conf.Schema, nil)
	require.NoError(t, err)
}

func TestCryptoPolicyCompileRejectsInvalid(t *testing.T) {
	b, err := policy.BundleFromYAML([]byte(cryptoBundleYAML))
	require.NoError(t, err)
	b.Policies[0].Crypto.Rules[0].Match.Scope = map[string]string{"priority": "critical"}
	_, err = b.Compile(context.Background(), conf.Schema, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid crypto policy")
	assert.Contains(t, err.Error(), "crypto rule 1: match.scope is not supported yet")
}

func TestCryptoPolicyValidate(t *testing.T) {
	f := false
	tests := []struct {
		name string
		c    *policy.CryptoPolicy
		want []string
	}{
		{"nil", nil, nil},
		{"empty", &policy.CryptoPolicy{}, nil},
		{"valid", &policy.CryptoPolicy{Rules: []*policy.CryptoRule{{
			Match: &policy.CryptoMatch{QuantumSafe: &f}, Classification: "quantum-vulnerable",
			DeprecatedAfter: "2030-12-31", DisallowedAfter: "2035-12-31",
		}}}, nil},
		{"classification", &policy.CryptoPolicy{Rules: []*policy.CryptoRule{{
			Match: &policy.CryptoMatch{Name: []string{"RSA-2048"}}, Classification: "weak",
		}}}, []string{`crypto rule 1: classification "weak"`}},
		{"dates", &policy.CryptoPolicy{Rules: []*policy.CryptoRule{{
			Match: &policy.CryptoMatch{Name: []string{"RSA-2048"}}, Classification: "approved",
			DeprecatedAfter: "31.12.2030",
		}}}, []string{`deprecated_after: "31.12.2030" is not a YYYY-MM-DD date`}},
		{"negative level", &policy.CryptoPolicy{Rules: []*policy.CryptoRule{{
			Match: &policy.CryptoMatch{ClassicalSecurityLevelAtMost: -1}, Classification: "approved",
		}}}, []string{"must not be negative"}},
		{"nil rule", &policy.CryptoPolicy{Rules: []*policy.CryptoRule{nil}}, []string{"crypto rule 1 is empty"}},
		{"risk key", &policy.CryptoPolicy{Risk: map[string]int32{"bad": 1}}, []string{`crypto risk: "bad"`}},
		{"after deadline", &policy.CryptoPolicy{AfterDeadline: "gone"}, []string{`after_deadline: "gone"`}},
		{"expiry window", &policy.CryptoPolicy{Certificates: &policy.CryptoCertificates{ExpiringWithinDays: -3}}, []string{"expiring_within_days"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.c.Validate()
			if len(tt.want) == 0 {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			for _, w := range tt.want {
				assert.Contains(t, err.Error(), w)
			}
		})
	}
}

func TestCryptoStrictness(t *testing.T) {
	order := []string{"approved", "unknown", "quantum-vulnerable", "deprecated", "disallowed"}
	for i := 1; i < len(order); i++ {
		assert.Greater(t, policy.CryptoStrictness(order[i]), policy.CryptoStrictness(order[i-1]))
	}
	assert.Equal(t, -1, policy.CryptoStrictness("expired"))
}

// The crypto policy classifies what the queries collect and changes no
// query: changing it must change the content checksum, so the stored policy
// updates, and must leave the execution checksum alone, so nothing rescans.
func TestCryptoPolicyChecksumIsContentOnly(t *testing.T) {
	ctx := context.Background()
	b, err := policy.BundleFromYAML([]byte(cryptoBundleYAML))
	require.NoError(t, err)
	_, err = b.Compile(ctx, conf.Schema, nil)
	require.NoError(t, err)
	p := b.Policies[0]
	now := time.Now()
	_, err = p.UpdateChecksums(ctx, now, nil, nil, b.ToMap(), conf)
	require.NoError(t, err)
	before := getChecksums(p)

	p.Crypto.Protocols["TLSv1.1"] = "disallowed"
	p.InvalidateAllChecksums()
	_, err = p.UpdateChecksums(ctx, now, nil, nil, b.ToMap(), conf)
	require.NoError(t, err)
	after := getChecksums(p)

	assert.NotEqual(t, before["local content"], after["local content"])
	assert.NotEqual(t, before["graph content"], after["graph content"])
	assert.Equal(t, before["local execution"], after["local execution"])
	assert.Equal(t, before["graph execution"], after["graph execution"])

	// each kind of change moves the content checksum
	sum := p.Crypto.Checksum()
	for _, mutate := range []func(c *policy.CryptoPolicy){
		func(c *policy.CryptoPolicy) { c.Rules[0].Classification = "disallowed" },
		func(c *policy.CryptoPolicy) { c.Rules[0].DisallowedAfter = "2029-12-31" },
		func(c *policy.CryptoPolicy) { c.Rules[1].Match.Broken = nil },
		func(c *policy.CryptoPolicy) { c.Risk["expired"] = 99 },
		func(c *policy.CryptoPolicy) { c.Certificates.ExpiringWithinDays = 14 },
		func(c *policy.CryptoPolicy) { c.AfterDeadline = "deprecated" },
	} {
		c := p.Crypto.CloneVT()
		mutate(c)
		assert.NotEqual(t, sum, c.Checksum())
	}
}
