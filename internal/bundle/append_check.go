// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/cockroachdb/errors"
)

// Adding a check to a bundle file. The launcher (cli/launcher) saves the checks
// its agent wrote with it.

// ErrUIDExists reports a uid already present in the bundle: a check is added,
// never overwritten.
var ErrUIDExists = errors.New("uid already used in this bundle")

// GeneratedGroupTitle names the group generated checks are appended to.
const GeneratedGroupTitle = "Generated checks"

// NewCheck is a check to add to a bundle.
type NewCheck struct {
	UID, Title, Desc string
	MQL              string
	// Filter selects the assets the check runs on.
	Filter string
	// Provider, when known, is added to the policy's require list.
	Provider string
	// Impact is 1 to 100; 0 leaves it out.
	Impact int
	// Requirements are the IDs of the requirements it covers, for its
	// RequirementsTag.
	Requirements []string
}

// Plan is a bundle file with checks added to it, not written yet.
type Plan struct {
	File string
	// Policy is the uid of the policy the checks are in: that of the file's first
	// policy, which need not be the one its name gives.
	Policy string
	// Data is what Write writes, in the format of `cnspec policy format`.
	Data []byte
	// Before is what the file holds now, nil when there is none.
	Before []byte
	// Checks and Copies are the uids of the checks in the file, in the order
	// they were given.
	Checks, Copies []string
	// Added are the uids of the queries the file does not have yet: checks and
	// the variants of copied ones.
	Added []string
}

// PlanChecks adds checks to a bundle file, or to a new one if there is none. It
// keeps the file's comments. A check whose uid is taken gets the next free one.
// Nothing is written until Write.
func PlanChecks(file string, checks []NewCheck, copies []CopiedCheck) (*Plan, error) {
	p := &Plan{File: file}
	var err error
	if p.Before, err = readRegular(file); err != nil {
		return nil, err
	}
	b, err := ParseYaml(p.Before)
	if err != nil {
		return nil, errors.Wrapf(err, "could not parse %s", file)
	}
	taken, had := QueryUIDs(b), QueryUIDs(b)
	for _, c := range checks {
		c.UID = NextFreeUID(c.UID, taken)
		if err := AddCheck(b, PolicyUIDForFile(file), c); err != nil {
			return nil, err
		}
		taken[c.UID] = true
		p.Checks, p.Added = append(p.Checks, c.UID), append(p.Added, c.UID)
	}
	for _, c := range copies {
		uids, added, err := addCopy(b, PolicyUIDForFile(file), had, c)
		if err != nil {
			return nil, err
		}
		p.Copies = append(p.Copies, uids[0])
		if added {
			p.Added = append(p.Added, uids...)
		}
	}
	first := targetPolicy(b, PolicyUIDForFile(file))
	p.Policy = uidOf(first.Uid, first.Mrn)
	p.Data, err = FormatBundle(b, false)
	return p, err
}

// Write writes the plan in one step. It fails when the file changed since the
// plan was made: what is written is what was planned and shown.
func (p *Plan) Write() error {
	now, err := readRegular(p.File)
	if err != nil {
		return err
	}
	if (now == nil) != (p.Before == nil) || !bytes.Equal(now, p.Before) {
		return errors.Newf("%s changed in the meantime", filepath.Base(p.File))
	}
	return WriteFileAtomic(p.File, p.Data)
}

// readRegular reads a file, nil when there is none. A link could lead anywhere,
// and the rename of WriteFileAtomic would replace it.
func readRegular(file string) ([]byte, error) {
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.Newf("%s is not a regular file", file)
	}
	data, err := os.ReadFile(file)
	if err == nil && data == nil {
		data = []byte{}
	}
	return data, err
}

// AddCheck places a check inside a policy group. A check that is only in the
// top-level `queries:` block is not scanned, and lint reports it as
// query-unassigned.
//
// The check's provider goes into the policy's `require:` list, which lets
// `cnspec scan --policy-bundle` install it.
func AddCheck(b *Bundle, policyUID string, c NewCheck) error {
	if b == nil {
		return errors.New("no bundle to add the check to")
	}
	if strings.TrimSpace(c.UID) == "" {
		return errors.New("a check needs a uid")
	}
	if QueryUIDs(b)[c.UID] {
		return errors.Wrapf(ErrUIDExists, "check %q", c.UID)
	}

	q := &Mquery{Uid: c.UID, Title: c.Title, Mql: c.MQL}
	if strings.TrimSpace(c.Filter) != "" {
		q.Filters = &Filters{Items: map[string]*Mquery{"": {Mql: c.Filter}}}
	}
	if strings.TrimSpace(c.Desc) != "" {
		q.Docs = &MqueryDocs{Desc: c.Desc}
	}
	if len(c.Requirements) > 0 {
		q.Tags = map[string]string{RequirementsTag: strings.Join(c.Requirements, ", ")}
	}
	if c.Impact > 0 {
		q.Impact = &Impact{Value: &ImpactValue{Value: int32(c.Impact)}}
	}

	policy := targetPolicy(b, policyUID)
	group := generatedGroup(policy)
	group.Checks = append(group.Checks, q)
	CompletePolicy(policy, c.Provider, c.Filter)
	return nil
}

// RequirementsTag is the tag of a check with the IDs of the requirements it
// covers, in the terms of whoever wrote them, separated by commas.
const RequirementsTag = "mondoo.com/requirements"

// Policy tags lint requires on every policy (policy-required-tags-missing).
const (
	CategoryTag = "mondoo.com/category"
	PlatformTag = "mondoo.com/platform"
)

// defaultCategory is what most policies in content/ declare; the rest
// are best-practices. A generated check is written from a requirement someone
// wants enforced, which is the security case.
const defaultCategory = "security"

// CompletePolicy fills in the policy metadata a check implies and lint asks for:
// the check's provider in `require:` (policy-missing-require, and what lets a
// scan install the provider), and the mondoo.com/category and
// mondoo.com/platform tags (policy-required-tags-missing). A value the author
// set is never changed, so a policy covering several platforms keeps the
// platform tag it already has. It returns one line per addition, for the
// caller to report.
func CompletePolicy(p *Policy, provider, filter string) []string {
	if p == nil {
		return nil
	}
	var added []string
	provider = strings.TrimSpace(provider)
	if provider != "" && !requiresProvider(p, provider) {
		p.Require = append(p.Require, &Requirement{Provider: provider})
		added = append(added, "require provider "+provider)
	}
	if p.Tags == nil {
		p.Tags = map[string]string{}
	}
	if _, ok := p.Tags[CategoryTag]; !ok {
		p.Tags[CategoryTag] = defaultCategory
		added = append(added, "tag "+CategoryTag+": "+defaultCategory)
	}
	if _, ok := p.Tags[PlatformTag]; !ok {
		if platform := PlatformTagFor(provider, filter); platform != "" {
			p.Tags[PlatformTag] = platform
			added = append(added, "tag "+PlatformTag+": "+platform)
		}
	}
	return added
}

func requiresProvider(p *Policy, provider string) bool {
	for _, r := range p.Require {
		if r != nil && r.Provider == provider {
			return true
		}
	}
	return false
}

// platformTags maps a provider to the mondoo.com/platform value the policies
// in content/ use for it. Cloud and SaaS providers carry a class after the
// platform ("aws,cloud", "okta-org,saas"), which is how the catalog groups
// them. A provider not listed is tagged with its own name.
var platformTags = map[string]string{
	"aws": "aws,cloud", "gcp": "gcp,cloud", "azure": "azure,cloud",
	"oci": "oci,cloud", "alicloud": "alicloud,cloud", "digitalocean": "digitalocean,cloud",
	"hetzner": "hetzner,cloud", "openstack": "openstack,cloud", "stackit": "stackit,cloud",
	"k8s":              "kubernetes",
	"ms365":            "microsoft365,saas",
	"okta":             "okta-org,saas",
	"slack":            "slack-team,saas",
	"google-workspace": "google-workspace,saas",
	"cloudflare":       "cloudflare,saas", "snowflake": "snowflake,saas", "databricks": "databricks,saas",
	"mongodbatlas": "mongodbatlas,saas", "grafana": "grafana,saas", "tailscale": "tailscale,saas",
	"vercel": "vercel,saas", "shodan": "shodan,saas",
	"atlassian": "atlassian-admin,atlassian-jira,atlassian-confluence,saas",
	"vsphere":   "vmware,vmware-vsphere",
	"arista":    "arista-eos,networkdevice",
	"network":   "host",
}

// PlatformTagFor returns the mondoo.com/platform value for a check's provider.
// The os provider covers several operating systems, so its value comes from
// the check's asset filter, the same signal a scan selects assets by; an os
// check filtered to nothing in particular is tagged linux. An unknown provider
// gives "".
func PlatformTagFor(provider, filter string) string {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return ""
	}
	if provider == "os" {
		f := strings.ToLower(filter)
		var platforms []string
		for _, name := range []string{"windows", "macos", "linux"} {
			if strings.Contains(f, `"`+name+`"`) || (name == "macos" && strings.Contains(f, `"darwin"`)) {
				platforms = append(platforms, name)
			}
		}
		if len(platforms) == 0 {
			return "linux"
		}
		return strings.Join(platforms, ",")
	}
	if tag, ok := platformTags[provider]; ok {
		return tag
	}
	return provider
}

// targetPolicy returns the policy new checks join: the bundle's first policy
// when it has one, otherwise a new minimal policy (uid + name + semver version
// are what `cnspec policy lint` requires).
func targetPolicy(b *Bundle, policyUID string) *Policy {
	if len(b.Policies) > 0 && b.Policies[0] != nil {
		return b.Policies[0]
	}
	p := &Policy{
		Uid:     policyUID,
		Name:    humanize(policyUID),
		Version: "1.0.0",
	}
	b.Policies = append(b.Policies, p)
	return p
}

// generatedGroup returns the group new checks are appended to, creating it when
// needed.
//
// It is deliberately a group of its own rather than the policy's first group: a
// group-level filter gates every check inside it, so dropping a fresh check into
// an existing group can silently restrict it to assets it was never written for
// (a group filtered to hosts running kube-apiserver, say). The checks carry
// their own filters, which is what policy-missing-asset-filter asks for.
func generatedGroup(p *Policy) *PolicyGroup {
	for _, g := range p.Groups {
		if g != nil && g.Title == GeneratedGroupTitle && (g.Filters == nil || len(g.Filters.Items) == 0) {
			return g
		}
	}
	g := &PolicyGroup{Title: GeneratedGroupTitle}
	p.Groups = append(p.Groups, g)
	return g
}

// policyUidRe mirrors the uid requirement `cnspec policy lint` enforces on a
// policy (bundle-invalid-uid): 4-100 characters of lowercase letters, digits,
// dashes and underscores.
var policyUidRe = regexp.MustCompile(`^([\d\-_]|[a-z]){4,100}$`)

// PolicyUIDForFile derives the uid of a generated policy from the bundle's file
// name, falling back to a generic uid when that would not lint.
func PolicyUIDForFile(file string) string {
	base := filepath.Base(file)
	base = strings.TrimSuffix(base, ".yaml")
	base = strings.TrimSuffix(base, ".yml")
	base = strings.TrimSuffix(base, ".mql")
	uid := Slugify(base)
	if !policyUidRe.MatchString(uid) {
		return "generated-policy"
	}
	return uid
}

// maxCheckUIDLen leaves room under the 200-character limit of queryUid for the
// "-N" suffix NextFreeUID appends on a collision.
const maxCheckUIDLen = 190

// CheckUIDForTitle derives a check uid from its title that passes lint's query
// uid rule (5-200 characters). Slugify alone does not: a short title ("SSH")
// gives a uid that is too short, a long one gives one that is too long, and a
// title with no ASCII letters or digits gives an empty uid, which AppendCheck
// refuses. A short slug is padded rather than replaced, so it still says what
// the check is about; an empty one falls back to a generic uid.
func CheckUIDForTitle(title string) string {
	uid := Slugify(title)
	if len(uid) > maxCheckUIDLen {
		uid = strings.TrimRight(uid[:maxCheckUIDLen], "-")
	}
	switch {
	case uid == "":
		return "generated-check"
	case !queryUid.MatchString(uid):
		return uid + "-check"
	}
	return uid
}

// humanize turns a uid into a policy name ("aws-s3" -> "Aws S3").
func humanize(uid string) string {
	fields := strings.FieldsFunc(uid, func(r rune) bool { return r == '-' || r == '_' })
	for i, f := range fields {
		fields[i] = strings.ToUpper(f[:1]) + f[1:]
	}
	if len(fields) == 0 {
		return uid
	}
	return strings.Join(fields, " ")
}

// Slugify turns a title into a lowercase, dash-separated uid.
func Slugify(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// NextFreeUID suffixes a uid until it is free.
func NextFreeUID(uid string, taken map[string]bool) string {
	if uid == "" || !taken[uid] {
		return uid
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-%d", uid, i)
		if !taken[candidate] {
			return candidate
		}
	}
}

// WriteFileAtomic writes data to path via a temp file in the same directory
// followed by a rename, so an interrupted or failed write cannot truncate or
// corrupt the existing file. The rename is atomic on the same filesystem.
func WriteFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".gen-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	// flush to disk before the rename so a crash cannot leave a zero-length file
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// preserve the existing file's permissions rather than widening to 0644
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode().Perm()
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// QueryUIDs returns the uids of a bundle's queries: the top-level `queries:`
// block, policy groups, and query packs. Two queries with one uid in a file
// fail lint (query-uid-unique).
func QueryUIDs(b *Bundle) map[string]bool {
	out := map[string]bool{}
	for _, q := range queriesOf(b) {
		if q.Uid != "" {
			out[q.Uid] = true
		}
	}
	return out
}

// queriesOf are a bundle's queries, wherever they are.
func queriesOf(b *Bundle) []*Mquery {
	var out []*Mquery
	if b == nil {
		return out
	}
	out = append(out, b.Queries...)
	for _, p := range b.Policies {
		if p == nil {
			continue
		}
		for _, g := range p.Groups {
			if g != nil {
				out = append(append(out, g.Checks...), g.Queries...)
			}
		}
	}
	for _, pack := range b.Packs {
		if pack == nil {
			continue
		}
		out = append(out, pack.Queries...)
		for _, g := range pack.Groups {
			if g != nil {
				out = append(out, g.Queries...)
			}
		}
	}
	return slices.DeleteFunc(out, func(q *Mquery) bool { return q == nil })
}

// SanitizeText is s as FormatBundle writes it: tabs expanded, trailing
// whitespace trimmed, and every character that does not print removed, such as
// escape sequences and text direction marks. Text shown for review goes through
// it first, so that what the user reads is what the file gets.
func SanitizeText(s string) string {
	return sanitizeStringForYaml(s)
}
