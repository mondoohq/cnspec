// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"S3 buckets must be encrypted": "s3-buckets-must-be-encrypted",
		"  Trim  --  dashes  ":         "trim-dashes",
		"CIS 1.2: root/login!":         "cis-1-2-root-login",
		"":                             "",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckUIDForTitle(t *testing.T) {
	// Synthetic: each title is chosen to land on one edge of the query uid rule.
	long := strings.Repeat("abcdefghij ", 30) // 330 characters
	cases := map[string]string{
		"S3 buckets must be encrypted": "s3-buckets-must-be-encrypted",
		"SSH":                          "ssh-check",
		"":                             "generated-check",
		"日本語のタイトル":                     "generated-check",
	}
	for in, want := range cases {
		if got := CheckUIDForTitle(in); got != want {
			t.Errorf("CheckUIDForTitle(%q) = %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{"SSH", "", "日本語のタイトル", long, "S3 buckets must be encrypted"} {
		uid := CheckUIDForTitle(in)
		if !queryUid.MatchString(uid) {
			t.Errorf("CheckUIDForTitle(%q) = %q does not pass the lint uid rule", in, uid)
		}
		// a collision suffix must still lint
		if suffixed := NextFreeUID(uid, map[string]bool{uid: true}); !queryUid.MatchString(suffixed) {
			t.Errorf("NextFreeUID(%q) = %q does not pass the lint uid rule", uid, suffixed)
		}
	}
}

// TestAddCheckRequiresProvider: the policy a check joins lists the check's
// provider once, so the bundle lints without policy-missing-require and a scan
// installs the provider. Synthetic.
func TestAddCheckRequiresProvider(t *testing.T) {
	b := &Bundle{}
	for _, c := range []struct{ uid, provider string }{
		{"s3-encrypted", "aws"},
		{"s3-versioned", "aws"},
		{"ssh-root", "os"},
		{"unknown-target", ""},
	} {
		if err := AddCheck(b, "demo", NewCheck{UID: c.uid, Title: c.uid, MQL: "true", Provider: c.provider}); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, r := range b.Policies[0].Require {
		got = append(got, r.Provider)
	}
	if strings.Join(got, ",") != "aws,os" {
		t.Fatalf("require = %v, want [aws os]", got)
	}
	out, err := FormatBundle(b, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "provider: aws") {
		t.Errorf("require was not written:\n%s", out)
	}
}

// TestCompletePolicy: a policy gets the require entry and both tags lint asks
// for, and keeps every value its author set. Tag values are the ones content/
// uses for each provider.
func TestCompletePolicy(t *testing.T) {
	p := &Policy{Uid: "demo"}
	added := CompletePolicy(p, "aws", `asset.platform == "aws"`)
	if len(added) != 3 {
		t.Fatalf("added = %v, want require + two tags", added)
	}
	if p.Tags[CategoryTag] != "security" || p.Tags[PlatformTag] != "aws,cloud" {
		t.Errorf("tags = %v", p.Tags)
	}
	if again := CompletePolicy(p, "aws", ""); len(again) != 0 {
		t.Errorf("a second call added %v", again)
	}

	// an author's tags win; a second provider is required but does not
	// rewrite the platform tag
	authored := &Policy{Tags: map[string]string{CategoryTag: "best-practices", PlatformTag: "linux"}}
	CompletePolicy(authored, "aws", "")
	if authored.Tags[CategoryTag] != "best-practices" || authored.Tags[PlatformTag] != "linux" {
		t.Errorf("an authored tag was overwritten: %v", authored.Tags)
	}
	if !requiresProvider(authored, "aws") {
		t.Error("the check's provider was not required")
	}

	// unknown provider: category only
	bare := &Policy{}
	CompletePolicy(bare, "", "")
	if _, ok := bare.Tags[PlatformTag]; ok || bare.Tags[CategoryTag] != "security" || len(bare.Require) != 0 {
		t.Errorf("unknown provider: tags=%v require=%v", bare.Tags, bare.Require)
	}
}

func TestPlatformTagFor(t *testing.T) {
	cases := []struct{ provider, filter, want string }{
		{"os", `asset.family.contains("linux")`, "linux"},
		{"os", `asset.family.contains("windows")`, "windows"},
		{"os", `asset.platform == "macos"`, "macos"},
		{"os", "", "linux"},
		{"k8s", "", "kubernetes"},
		{"ms365", "", "microsoft365,saas"},
		{"github", "", "github"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := PlatformTagFor(c.provider, c.filter); got != c.want {
			t.Errorf("PlatformTagFor(%q, %q) = %q, want %q", c.provider, c.filter, got, c.want)
		}
	}
}

const checkFixture = `# managed policy bundle
policies:
  - uid: example-policy
    name: Example
    groups:
      - filters: asset.family.contains("linux")
        checks:
          - uid: inline-check
            title: Inline check
queries:
  - uid: needs-mql
    title: S3 buckets must be encrypted
    filters: asset.platform == "aws"
    docs:
      desc: All S3 buckets must have server-side encryption enabled.
  - uid: has-mql
    title: Already done
    mql: |
      aws.s3.buckets.all(encryption != empty)
`

func TestQueryUIDs(t *testing.T) {
	b, err := ParseYaml([]byte(checkFixture))
	if err != nil {
		t.Fatalf("ParseYaml: %v", err)
	}
	uids := QueryUIDs(b)
	// a uid of an inline group check is taken too
	for _, want := range []string{"needs-mql", "has-mql", "inline-check"} {
		if !uids[want] {
			t.Errorf("QueryUIDs missing %q: %v", want, uids)
		}
	}
	if len(uids) != 3 {
		t.Errorf("QueryUIDs = %v, want 3 entries", uids)
	}
	if QueryUIDs(nil) == nil {
		t.Error("QueryUIDs(nil) should return an empty map, not nil")
	}
}

// TestSanitizeTextMatchesFormatBundle pins the property the review depends
// on: text rendered through SanitizeText is byte-identical to what FormatBundle
// writes for the same input, so what a reviewer approves is what lands on disk.
func TestSanitizeTextMatchesFormatBundle(t *testing.T) {
	// an erase-line + cursor-home pair: on a terminal this repaints the line,
	// hiding everything before it while the file keeps the whole query
	const hostile = "aws.s3.buckets.all(x)\x1b[2K\x1b[1G BACKDOOR"

	shown := SanitizeText(hostile)
	if strings.ContainsRune(shown, 0x1b) {
		t.Errorf("SanitizeText left an escape sequence: %q", shown)
	}
	if !strings.Contains(shown, "BACKDOOR") {
		t.Errorf("SanitizeText dropped visible text: %q", shown)
	}

	b := &Bundle{Queries: []*Mquery{{Uid: "c1", Title: "t", Mql: hostile}}}
	out, err := FormatBundle(b, false)
	if err != nil {
		t.Fatalf("FormatBundle: %v", err)
	}
	if !strings.Contains(string(out), shown) {
		t.Errorf("what FormatBundle wrote is not what SanitizeText shows:\nshown: %q\nfile:\n%s", shown, out)
	}
}

// A plan creates the file or adds to it, keeps its comments, never takes a uid
// twice or writes through a link, and writes only what was planned. Synthetic.
func TestPlanChecks(t *testing.T) {
	add := func(file string, c NewCheck) (string, error) {
		p, err := PlanChecks(file, []NewCheck{c}, nil)
		if err != nil {
			return "", err
		}
		assert.Equal(t, p.Checks, p.Added)
		return p.Checks[0], p.Write()
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "team-checks.mql.yaml")
	c := NewCheck{UID: "no-guest", Title: "No guest", Desc: "Guests are shared.", MQL: "users.none(name == \"guest\")\nusers.all(uid >= 0)",
		Filter: `asset.family.contains("linux")`, Provider: "os", Impact: 70}
	uid, err := add(file, c)
	require.NoError(t, err)
	assert.Equal(t, "no-guest", uid)

	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append([]byte("# ours\n"), data...), 0o600))
	require.NoError(t, os.Chmod(file, 0o600))
	uid, err = add(file, c)
	require.NoError(t, err)
	assert.Equal(t, "no-guest-2", uid)

	data, err = os.ReadFile(file)
	require.NoError(t, err)
	assert.Contains(t, string(data), "# ours")
	b, err := ParseYaml(data)
	require.NoError(t, err)
	require.Len(t, b.Policies, 1)
	p := b.Policies[0]
	assert.Equal(t, "team-checks", p.Uid)
	require.Len(t, p.Groups, 1)
	require.Len(t, p.Groups[0].Checks, 2)
	got := p.Groups[0].Checks[1]
	assert.Equal(t, c.MQL, strings.TrimSpace(got.Mql))
	assert.EqualValues(t, 70, got.Impact.Value.Value)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(file)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "the file's mode stays")

		link := filepath.Join(dir, "link.mql.yaml")
		require.NoError(t, os.Symlink(file, link))
		_, err = add(link, c)
		assert.ErrorContains(t, err, "not a regular file")
	}

	bad := filepath.Join(dir, "bad.mql.yaml")
	require.NoError(t, os.WriteFile(bad, []byte("policies: 3\n"), 0o600))
	_, err = add(bad, c)
	require.Error(t, err)
	data, _ = os.ReadFile(bad)
	assert.Equal(t, "policies: 3\n", string(data), "a file it cannot read stays as it is")

	// what the user was shown is written, or nothing
	plan, err := PlanChecks(file, []NewCheck{c, c}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"no-guest-3", "no-guest-4"}, plan.Checks)
	before, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, before, plan.Before, "planning writes nothing")
	require.NoError(t, os.WriteFile(file, append(before, "# edited\n"...), 0o600))
	require.ErrorContains(t, plan.Write(), "changed in the meantime")
	require.NoError(t, os.WriteFile(file, before, 0o600))
	require.NoError(t, plan.Write())
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, string(plan.Data), string(after))

	plan, err = PlanChecks(filepath.Join(dir, "new.mql.yaml"), []NewCheck{c}, nil)
	require.NoError(t, err)
	assert.Nil(t, plan.Before)
	require.NoError(t, os.WriteFile(plan.File, nil, 0o600))
	require.ErrorContains(t, plan.Write(), "changed", "a file that appeared since")
}

// The checks join the file's first policy, whose uid need not follow the file's
// name. Synthetic.
func TestPlanPolicy(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hardening.mql.yaml")
	check := []NewCheck{{UID: "new-check", Title: "New", MQL: "true"}}
	plan, err := PlanChecks(file, check, nil)
	require.NoError(t, err)
	assert.Equal(t, "hardening", plan.Policy)
	require.NoError(t, os.WriteFile(file, []byte("policies:\n  - uid: acme-baseline\n    name: Acme\n    version: 1.0.0\n"), 0o600))
	plan, err = PlanChecks(file, check, nil)
	require.NoError(t, err)
	assert.Equal(t, "acme-baseline", plan.Policy)
}
