// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"path"
	"slices"
	"strings"

	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/policy"
)

// A bundle cannot name a single check of another policy: a query without MQL
// does not compile. To have such a check in a policy file, it is copied, with
// all that decides its result.

// CopiedFromTag is the tag of a copied check with where it is from: the
// policy's uid, the check's uid in it, and the version of the policy.
const CopiedFromTag = "mondoo.com/copied-from"

// CopiedCheck is a check of another policy, to add to a bundle.
type CopiedCheck struct {
	// UID is the check's uid in the policy it is from; Policy, Name and Version
	// are the policy's.
	UID, Policy, Name, Version string
	// Requirements are the IDs of the requirements it covers.
	Requirements []string
	// Impact is 1 to 100 and replaces the check's own; 0 keeps that.
	Impact int

	// Title is the check's title.
	Title string

	// data is a bundle with the check and its variants, in this order, and a
	// policy with the group it is from.
	data []byte
}

func (c CopiedCheck) origin() string { return c.Policy + "/" + c.UID }

// Source is MQL, with that of the properties it uses.
type Source struct {
	MQL   string
	Props map[string]string
}

// Sources are all that a scan runs for the check: its MQL, that of its
// variants, their properties, and the filters.
func (c CopiedCheck) Sources() ([]Source, error) {
	b, err := ParseYaml(c.data)
	if err != nil {
		return nil, err
	}
	var out []Source
	add := func(mql string, props map[string]string) {
		if strings.TrimSpace(mql) != "" {
			out = append(out, Source{MQL: mql, Props: props})
		}
	}
	for _, q := range b.Queries {
		props := map[string]string{}
		for _, p := range q.Props {
			props[p.Uid] = p.Mql
			add(p.Mql, nil)
		}
		add(q.Mql, props)
		for _, f := range filterMQL(q.Filters) {
			add(f, nil)
		}
	}
	for _, p := range b.Policies {
		for _, g := range p.Groups {
			for _, f := range filterMQL(g.Filters) {
				add(f, nil)
			}
		}
	}
	return out, nil
}

// uidOf is a uid, or the last part of an MRN for a bundle that was compiled.
func uidOf(uid, mrn string) string {
	if uid != "" || mrn == "" {
		return uid
	}
	return path.Base(mrn)
}

// CopyCheck takes a check with its variants, properties and filters out of a
// policy in b.
func CopyCheck(b *policy.Bundle, policyUID, checkUID string) (CopiedCheck, error) {
	c := CopiedCheck{UID: checkUID, Policy: policyUID}
	find := func(uid, mrn string) *policy.Mquery {
		for _, q := range b.Queries {
			if uidOf(q.Uid, q.Mrn) == uidOf(uid, mrn) {
				return q
			}
		}
		return nil
	}
	for _, p := range b.Policies {
		if uidOf(p.Uid, p.Mrn) != policyUID {
			continue
		}
		for _, g := range p.Groups {
			for _, ref := range g.Checks {
				if uidOf(ref.Uid, ref.Mrn) != checkUID {
					continue
				}
				q := ref
				if ref.Mql == "" && len(ref.Variants) == 0 {
					if q = find(ref.Uid, ref.Mrn); q == nil {
						return c, errors.Newf("the check %s has no text in %s", checkUID, policyUID)
					}
				}
				// only what is copied, converted by way of the file format
				part := &policy.Bundle{Queries: []*policy.Mquery{q}, Policies: []*policy.Policy{{
					Uid: policyUID, Name: p.Name, Version: p.Version, Strict: p.Strict, Require: p.Require, Props: p.Props,
					Groups: []*policy.PolicyGroup{{Title: g.Title, Filters: g.Filters}},
				}}}
				for _, v := range q.Variants {
					vq := find(v.Uid, v.Mrn)
					if vq == nil {
						return c, errors.Newf("the variant %s of the check %s has no text", uidOf(v.Uid, v.Mrn), checkUID)
					}
					part.Queries = append(part.Queries, vq)
				}
				data, err := part.ToYAML()
				if err != nil {
					return c, err
				}
				own, err := ParseYaml(data)
				if err != nil {
					return c, err
				}
				from := own.Policies[0]
				if ref.Impact != nil && ref.Impact.Value != nil { // the group's own
					own.Queries[0].Impact = &Impact{Value: &ImpactValue{Value: ref.Impact.Value.Value}}
				}
				for _, q := range own.Queries {
					plainQuery(q, from.Props)
				}
				plainFilters(from.Groups[0].Filters)
				c.Name, c.Version, c.Title = from.Name, from.Version, own.Queries[0].Title
				c.data, err = FormatBundle(own, false)
				return c, err
			}
		}
	}
	return c, errors.Newf("the policy %s has no check %s", policyUID, checkUID)
}

// plainQuery takes off what compiling a bundle adds, and completes the query's
// properties from its policy's.
func plainQuery(q *Mquery, props []*Property) {
	q.Uid = uidOf(q.Uid, q.Mrn)
	q.Mrn, q.CodeId, q.Checksum, q.Type = "", "", "", ""
	for _, v := range q.Variants {
		v.Uid, v.Mrn = uidOf(v.Uid, v.Mrn), ""
	}
	for _, p := range q.Props {
		p.Uid = uidOf(p.Uid, p.Mrn)
		if p.Mql == "" {
			for _, o := range props {
				if uidOf(o.Uid, o.Mrn) == p.Uid {
					p.Mql, p.Title, p.Desc = o.Mql, o.Title, o.Desc
				}
			}
		}
		p.Mrn, p.CodeId, p.Checksum, p.Type, p.For = "", "", "", "", nil
	}
	plainFilters(q.Filters)
}

func plainFilters(f *Filters) {
	if f == nil {
		return
	}
	for _, q := range f.Items {
		q.Uid, q.Mrn, q.CodeId, q.Checksum, q.Type = "", "", "", "", ""
	}
}

// addCopy adds a copied check to the bundle's first policy, in a group with the
// title and the filters of the one it is from, and returns its uid there, and
// those of its variants. A check that was copied before gets the requirements
// only: the file's owner may have changed it since. There is nothing to do where
// the policy it is from has it. had are the uids the file had before anything
// was added: a policy with that uid may lack the check, such as a new one in a
// file named like the shipped policy, and a new check may have taken its uid.
func addCopy(b *Bundle, policyUID string, had map[string]bool, c CopiedCheck) (uids []string, added bool, err error) {
	src, err := ParseYaml(c.data)
	if err != nil {
		return nil, false, err
	}
	if len(src.Queries) == 0 || len(src.Policies) == 0 {
		return nil, false, errors.New("no check to copy")
	}
	from := src.Policies[0]
	for _, p := range b.Policies {
		if p == nil || p.Uid != c.Policy || !had[c.UID] {
			continue
		}
		for _, g := range p.Groups {
			if g != nil && slices.ContainsFunc(g.Checks, func(q *Mquery) bool { return q.Uid == c.UID }) {
				return []string{c.UID}, false, nil
			}
		}
	}
	for _, q := range queriesOf(b) {
		if from, _, _ := strings.Cut(q.Tags[CopiedFromTag], "@"); from == c.origin() {
			tagRequirements(q, c.Requirements)
			return []string{q.Uid}, false, nil
		}
	}

	taken := QueryUIDs(b)
	name := func(uid string) string {
		// without the name of the policy it is no longer in
		if short := strings.TrimPrefix(uid, c.Policy+"-"); queryUid.MatchString(short) {
			uid = short
		}
		uid = NextFreeUID(uid, taken)
		taken[uid] = true
		return uid
	}
	p := targetPolicy(b, policyUID)
	strict := from.Strict
	if strict == nil && p.Strict != nil {
		strict = new(bool)
	}
	renamed := map[string]string{}
	for _, q := range src.Queries {
		old := q.Uid
		q.Uid = name(old)
		renamed[old] = q.Uid
		if q.Strict == nil {
			q.Strict = strict
		}
		uids = append(uids, q.Uid)
	}
	q := src.Queries[0]
	if q.Tags == nil {
		q.Tags = map[string]string{}
	}
	q.Tags[CopiedFromTag] = c.origin() + "@" + c.Version
	tagRequirements(q, c.Requirements)
	if c.Impact > 0 {
		if q.Impact == nil {
			q.Impact = &Impact{}
		}
		q.Impact.Value = &ImpactValue{Value: int32(c.Impact)}
		for _, v := range src.Queries[1:] {
			v.Impact = nil // a variant without one has the check's
		}
	}
	for _, v := range q.Variants {
		v.Uid = renamed[v.Uid]
	}
	b.Queries = append(b.Queries, src.Queries[1:]...)

	group := copiedGroup(p, c, from.Groups[0])
	group.Checks = append(group.Checks, q)
	filter := ""
	if group.Filters != nil {
		for _, f := range group.Filters.Items {
			filter += f.Mql + "\n"
		}
	}
	for _, r := range from.Require {
		provider := r.Provider
		if provider == "" {
			provider = r.Id
		}
		CompletePolicy(p, path.Base(provider), filter)
	}
	CompletePolicy(p, "", "")
	return uids, true, nil
}

// copiedGroup is the group for a copied check: a group's filters gate each
// check in it, so a copy needs those of its own group.
func copiedGroup(p *Policy, c CopiedCheck, from *PolicyGroup) *PolicyGroup {
	title := "From " + c.Name
	if c.Name == "" {
		title = "From " + c.Policy
	}
	if from.Title != "" {
		title += ": " + from.Title
	}
	for _, g := range p.Groups {
		if g != nil && g.Title == title && slices.Equal(filterMQL(g.Filters), filterMQL(from.Filters)) {
			return g
		}
	}
	g := &PolicyGroup{Title: title, Filters: from.Filters}
	p.Groups = append(p.Groups, g)
	return g
}

// tagRequirements adds IDs to a check's RequirementsTag.
func tagRequirements(q *Mquery, ids []string) {
	if len(ids) == 0 {
		return
	}
	var all []string
	if have := q.Tags[RequirementsTag]; have != "" {
		all = strings.Split(have, ", ")
	}
	for _, id := range ids {
		if !slices.Contains(all, id) {
			all = append(all, id)
		}
	}
	if q.Tags == nil {
		q.Tags = map[string]string{}
	}
	q.Tags[RequirementsTag] = strings.Join(all, ", ")
}
