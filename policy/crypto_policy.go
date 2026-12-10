// Copyright Mondoo, Inc. 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"errors"
	"fmt"
	"time"

	"go.mondoo.com/mql/checksums"
	"go.mondoo.com/mql/utils/sortx"
)

// Crypto classifications, from least to most strict. They are the scale of
// xgrep's CBOM policies, so a code scan and a host scan use one language.
const (
	CryptoApproved          = "approved"
	CryptoUnknown           = "unknown"
	CryptoQuantumVulnerable = "quantum-vulnerable"
	CryptoDeprecated        = "deprecated"
	CryptoDisallowed        = "disallowed"
)

// Certificate states that carry a risk value in CryptoPolicy.Risk next to
// the classifications.
const (
	CryptoCertExpired  = "expired"
	CryptoCertExpiring = "expiring"
)

// CryptoDateLayout is the layout of CryptoRule dates.
const CryptoDateLayout = time.DateOnly

var cryptoStrictness = map[string]int{
	CryptoApproved:          0,
	CryptoUnknown:           1,
	CryptoQuantumVulnerable: 2,
	CryptoDeprecated:        3,
	CryptoDisallowed:        4,
}

// CryptoStrictness orders classifications: a higher value is stricter. It
// returns -1 for a value that is not a classification.
func CryptoStrictness(classification string) int {
	if s, ok := cryptoStrictness[classification]; ok {
		return s
	}
	return -1
}

// IsCryptoClassification reports whether s is one of the classifications.
func IsCryptoClassification(s string) bool {
	_, ok := cryptoStrictness[s]
	return ok
}

// Validate reports every problem in the crypto policy. A nil policy is valid.
func (c *CryptoPolicy) Validate() error {
	if c == nil {
		return nil
	}
	var errs []error
	for i, r := range c.Rules {
		at := fmt.Sprintf("crypto rule %d", i+1)
		if r == nil {
			errs = append(errs, errors.New(at+" is empty"))
			continue
		}
		if !IsCryptoClassification(r.Classification) {
			errs = append(errs, fmt.Errorf("%s: classification %q is not one of approved, deprecated, quantum-vulnerable, disallowed, unknown", at, r.Classification))
		}
		m := r.Match
		if m == nil || (len(m.Name) == 0 && len(m.Primitive) == 0 && len(m.Family) == 0 &&
			m.QuantumSafe == nil && m.Broken == nil && m.ClassicalSecurityLevelAtMost == 0 && len(m.Scope) == 0) {
			errs = append(errs, errors.New(at+": match is empty; it would match every algorithm"))
		}
		if m != nil && len(m.Scope) > 0 {
			errs = append(errs, errors.New(at+": match.scope is not supported yet"))
		}
		if m != nil && m.ClassicalSecurityLevelAtMost < 0 {
			errs = append(errs, errors.New(at+": match.classical_security_level_at_most must not be negative"))
		}
		dep, depErr := parseCryptoDate(r.DeprecatedAfter)
		if depErr != nil {
			errs = append(errs, fmt.Errorf("%s: deprecated_after: %w", at, depErr))
		}
		dis, disErr := parseCryptoDate(r.DisallowedAfter)
		if disErr != nil {
			errs = append(errs, fmt.Errorf("%s: disallowed_after: %w", at, disErr))
		}
		if depErr == nil && disErr == nil && !dep.IsZero() && !dis.IsZero() && dep.After(dis) {
			errs = append(errs, fmt.Errorf("%s: deprecated_after %s is later than disallowed_after %s", at, r.DeprecatedAfter, r.DisallowedAfter))
		}
	}
	for _, v := range sortx.Keys(c.Protocols) {
		if !IsCryptoClassification(c.Protocols[v]) {
			errs = append(errs, fmt.Errorf("crypto protocol %s: classification %q is not one of approved, deprecated, quantum-vulnerable, disallowed, unknown", v, c.Protocols[v]))
		}
	}
	for _, k := range sortx.Keys(c.Risk) {
		if !IsCryptoClassification(k) && k != CryptoCertExpired && k != CryptoCertExpiring {
			errs = append(errs, fmt.Errorf("crypto risk: %q is not a classification, %q or %q", k, CryptoCertExpired, CryptoCertExpiring))
		}
		if v := c.Risk[k]; v < 0 || v > 100 {
			errs = append(errs, fmt.Errorf("crypto risk %s: %d is outside 0-100", k, v))
		}
	}
	if c.AfterDeadline != "" && !IsCryptoClassification(c.AfterDeadline) {
		errs = append(errs, fmt.Errorf("crypto after_deadline: %q is not a classification", c.AfterDeadline))
	}
	if c.Certificates != nil && c.Certificates.ExpiringWithinDays < 0 {
		errs = append(errs, errors.New("crypto certificates.expiring_within_days must not be negative"))
	}
	return errors.Join(errs...)
}

// AfterDeadlineClassification is the classification a passed
// disallowed_after date yields.
func (c *CryptoPolicy) AfterDeadlineClassification() string {
	if c == nil || c.AfterDeadline == "" {
		return CryptoDisallowed
	}
	return c.AfterDeadline
}

// Checksum covers everything the crypto policy decides. It belongs in a
// policy's content checksum only: no query depends on it.
func (c *CryptoPolicy) Checksum() checksums.Fast {
	sum := checksums.New
	if c == nil {
		return sum
	}
	sum = sum.Add("crypto").Add(c.Standard).Add(c.Extends).Add(c.AfterDeadline)
	for _, r := range c.Rules {
		if r == nil {
			continue
		}
		sum = sum.Add("rule").Add(r.Classification).Add(r.DeprecatedAfter).Add(r.DisallowedAfter).Add(r.Clause)
		if m := r.Match; m != nil {
			sum = addStrings(sum.Add("name"), m.Name)
			sum = addStrings(sum.Add("primitive"), m.Primitive)
			sum = addStrings(sum.Add("family"), m.Family)
			sum = sum.Add("quantum_safe").Add(optBool(m.QuantumSafe))
			sum = sum.Add("broken").Add(optBool(m.Broken))
			sum = sum.AddUint(uint64(m.ClassicalSecurityLevelAtMost))
			for _, k := range sortx.Keys(m.Scope) {
				sum = sum.Add(k).Add(m.Scope[k])
			}
		}
	}
	for _, k := range sortx.Keys(c.Protocols) {
		sum = sum.Add("protocol").Add(k).Add(c.Protocols[k])
	}
	for _, k := range sortx.Keys(c.Risk) {
		sum = sum.Add("risk").Add(k).AddUint(uint64(c.Risk[k]))
	}
	if c.Certificates != nil {
		sum = sum.Add("expiring").AddUint(uint64(c.Certificates.ExpiringWithinDays))
	}
	return sum
}

func parseCryptoDate(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(CryptoDateLayout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a YYYY-MM-DD date", s)
	}
	return t, nil
}

// ParseCryptoDate parses a CryptoRule date. An empty string is the zero time.
func ParseCryptoDate(s string) (time.Time, error) { return parseCryptoDate(s) }

func optBool(b *bool) string {
	switch {
	case b == nil:
		return ""
	case *b:
		return "true"
	default:
		return "false"
	}
}

func addStrings(sum checksums.Fast, xs []string) checksums.Fast {
	sum = sum.AddUint(uint64(len(xs)))
	for _, x := range xs {
		sum = sum.Add(x)
	}
	return sum
}
