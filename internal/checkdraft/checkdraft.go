// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Package checkdraft judges a policy check before it is saved: whether its
// query gives a verdict, and whether the bundle it would be saved in passes
// `cnspec policy lint`. The checks come from the agent in `cnspec agent`,
// which writes them from a plain-language request.
package checkdraft

import (
	"path"
	"slices"
	"strings"

	"github.com/cockroachdb/errors"
	"go.mondoo.com/cnspec/internal/bundle"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	"go.mondoo.com/mql/types"
)

// Draft is a check nobody saved yet.
type Draft struct {
	Title string `json:"title"`
	// Desc says what the check looks at and why it matters.
	Desc string `json:"desc"`
	MQL  string `json:"mql"`
	// Filter selects the assets the check runs on.
	Filter string `json:"filter"`
	// Impact is 1 to 100; 0 leaves it out.
	Impact int `json:"impact,omitempty"`
	// Requirements are the IDs of the requirements it covers.
	Requirements []string `json:"requirements,omitempty"`
	// Provider is the provider the query's resources come from; Prepare sets
	// it.
	Provider string `json:"-"`
}

// maxTitle is the longest title lint takes without a warning.
const maxTitle = bundle.MaxQueryTitleLength

// Prepare normalizes a draft and says what is wrong with it, for whoever wrote
// it to fix. The text it returns is the text a bundle file holds: what is
// tested and reviewed is what is saved.
func Prepare(schema resources.ResourcesSchema, d Draft) (Draft, error) {
	d.Title = strings.Join(strings.Fields(bundle.SanitizeText(d.Title)), " ")
	d.Desc = strings.TrimSpace(bundle.SanitizeText(d.Desc))
	d.MQL = strings.TrimSpace(bundle.SanitizeText(d.MQL))
	d.Filter = strings.TrimSpace(bundle.SanitizeText(d.Filter))
	var ids []string
	for _, id := range d.Requirements {
		if id = strings.Join(strings.Fields(bundle.SanitizeText(id)), " "); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	d.Requirements = ids
	switch {
	case d.Title == "":
		return d, errors.New("title is required")
	case len(d.Title) > maxTitle:
		return d, errors.Newf("the title is over %d characters", maxTitle)
	case d.MQL == "":
		return d, errors.New("mql is required")
	case d.Filter == "":
		return d, errors.New(`filter is required: the assets the check runs on, e.g. asset.family.contains("linux")`)
	case d.Impact < 0 || d.Impact > 100:
		return d, errors.New("impact is 1 to 100")
	}

	code, err := compile(schema, d.MQL)
	if err != nil {
		return d, errors.Wrap(err, "the mql does not compile")
	}
	if err := Verdict(code); err != nil {
		return d, err
	}
	d.Provider = provider(schema, code)

	filter, err := compile(schema, d.Filter)
	if err != nil {
		return d, errors.Wrap(err, "the filter does not compile")
	}
	for _, t := range resultTypes(filter) {
		if t != types.Bool {
			return d, errors.Newf("the filter returns %s, it must be true or false for an asset", t.Label())
		}
	}

	return asSaved(schema, d)
}

// asSaved runs `cnspec policy lint` on a bundle with only this check in it and
// returns the check as the bundle has it, its MQL formatted. Lint's warnings
// count: each says that the check does not do what it says, such as a filter
// for a platform that no provider has.
func asSaved(schema resources.ResourcesSchema, d Draft) (Draft, error) {
	const name = "draft.mql.yaml"
	b := &bundle.Bundle{}
	if err := bundle.AddCheck(b, bundle.PolicyUIDForFile(name), d.NewCheck()); err != nil {
		return d, err
	}
	data, err := bundle.FormatBundle(b, false)
	if err != nil {
		return d, err
	}
	var problems []string
	// The zero options install no provider: lint hands SkipProviderDownload on
	// as "install what is missing".
	for _, e := range bundle.LintPolicyBundle(schema, name, data, bundle.LintOptions{}) {
		problems = append(problems, e.Message)
	}
	if len(problems) > 0 {
		return d, errors.Newf("cnspec policy lint: %s", strings.Join(problems, "; "))
	}
	if b, err = bundle.ParseYaml(data); err != nil {
		return d, err
	}
	q := b.Policies[0].Groups[0].Checks[0]
	d.Title, d.MQL = q.Title, strings.TrimSpace(q.Mql)
	if q.Docs != nil {
		d.Desc = strings.TrimSpace(q.Docs.Desc)
	}
	for _, f := range q.Filters.Items {
		d.Filter = strings.TrimSpace(f.Mql)
	}
	return d, nil
}

// Compile compiles MQL with its properties, as a scan does.
func Compile(schema resources.ResourcesSchema, src bundle.Source) (*llx.CodeBundle, error) {
	props := mqlc.SimpleProps{}
	for name, mql := range src.Props {
		code, err := compile(schema, mql)
		if err != nil {
			return nil, errors.Wrapf(err, "the property %s", name)
		}
		if t := resultTypes(code); len(t) > 0 {
			props[name] = &llx.Primitive{Type: string(t[0])}
		}
	}
	return compileWith(schema, src.MQL, props)
}

// NewCheck is the draft as a bundle takes it, its uid derived from the title.
func (d Draft) NewCheck() bundle.NewCheck {
	return bundle.NewCheck{UID: bundle.CheckUIDForTitle(d.Title), Title: d.Title, Desc: d.Desc, MQL: d.MQL, Filter: d.Filter, Provider: d.Provider, Impact: d.Impact, Requirements: d.Requirements}
}

// compile compiles a query as the policy linter does.
func compile(schema resources.ResourcesSchema, src string) (*llx.CodeBundle, error) {
	return compileWith(schema, src, mqlc.EmptyPropsHandler)
}

func compileWith(schema resources.ResourcesSchema, src string, props mqlc.PropsHandler) (*llx.CodeBundle, error) {
	features := append(mql.Features{}, mql.DefaultFeatures...)
	features = append(features, byte(mql.FailIfNoEntryPoints))
	b, err := mqlc.Compile(src, props, mqlc.NewConfig(schema, features))
	if err != nil {
		// each layer of the compiler adds the prefix again
		return nil, errors.New(strings.ReplaceAll(err.Error(), "failed to compile: ", ""))
	}
	if b == nil || b.CodeV2 == nil || len(b.CodeV2.Blocks) == 0 {
		return nil, errors.New("it has no result")
	}
	return b, nil
}

// resultTypes are the types of a query's results, one per statement.
func resultTypes(b *llx.CodeBundle) []types.Type {
	var out []types.Type
	for _, ref := range b.CodeV2.Entrypoints() {
		out = append(out, types.Type(b.CodeV2.Chunk(ref).DereferencedTypeV2(b.CodeV2)))
	}
	return out
}

// Verdict says why a compiled query cannot be a check: each of its statements
// must be a yes or no. A scan leaves out a statement that is neither, so a
// check made only of those is reported as skipped, and the policy around it
// still passes.
func Verdict(b *llx.CodeBundle) error {
	code := b.CodeV2
	for _, ref := range code.Entrypoints() {
		chunk := code.Chunk(ref)
		t := types.Type(chunk.DereferencedTypeV2(code))
		switch {
		case t == types.Bool || t == types.Score:
		case t == types.Block || (t.IsArray() && t.Child() == types.Block):
			if !blockAsserts(code, ref) {
				return errors.New(`the query lists values, it gives no verdict: assert on them, e.g. users.all(shell != empty) or sshd.config { params["PermitRootLogin"] == "no" }; a true/false field in a block needs == true`)
			}
		default:
			return errors.Newf("the query returns %s, it gives no verdict: a check compares or uses all, none, any, one or contains", t.Label())
		}
	}
	return nil
}

// blockAsserts tells whether the block a result comes from asserts anything.
// Only the result's own block counts: a comparison inside where() selects
// items and is no verdict. A list with where() ends in a block too, since the
// compiler adds the resource's default fields to every bare resource.
func blockAsserts(code *llx.CodeV2, ref uint64) bool {
	chunk := code.Chunk(ref)
	if chunk.Function == nil {
		return false
	}
	switch chunk.Id {
	case "{}", "${}", "if", "switch":
	default: // a value, not a block
		return false
	}
	for _, arg := range chunk.Function.Args {
		if types.Type(arg.Type).Underlying() != types.FunctionLike {
			continue
		}
		fref, ok := arg.RefV2()
		if !ok {
			continue
		}
		block := code.Block(fref)
		if block == nil {
			continue
		}
		for _, ep := range block.Entrypoints {
			c := code.Chunk(ep)
			t := types.Type(c.DereferencedTypeV2(code))
			if t == types.Block || (t.IsArray() && t.Child() == types.Block) {
				if blockAsserts(code, ep) {
					return true
				}
				continue
			}
			if t == types.Score || (t == types.Bool && isAssertion(c)) {
				return true
			}
		}
	}
	return false
}

// isAssertion tells an assertion from a field read by its chunk. Operators are
// punctuation (==, &&), the list assertions start with $ ($all), and methods
// such as containsOnly take arguments; a field is a plain name.
func isAssertion(c *llx.Chunk) bool {
	if c.Function != nil && len(c.Function.Args) > 0 {
		return true
	}
	return strings.ContainsFunc(c.Id, func(r rune) bool {
		return r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
	})
}

// PassesEmpty tells whether the query is true for an empty list: all and none
// are, so a check with one of them also passes where there is nothing to look
// at.
func PassesEmpty(schema resources.ResourcesSchema, src string) bool {
	b, err := compile(schema, src)
	if err != nil {
		return false
	}
	for _, c := range b.CodeV2.Blocks[0].Chunks {
		if c.Id == "$all" || c.Id == "$none" {
			return true
		}
	}
	return false
}

// BareVersion tells whether a statement of the query compares version() of a
// value without asking first whether the value is there. version() of null is
// an error, so where a package is missing the check ends in an error, also when
// another statement of it is false. On the right of && or || it does no harm:
// what stands on the left was asked first, as in installed && version(...).
func BareVersion(schema resources.ResourcesSchema, src string) bool {
	b, err := compile(schema, src)
	if err != nil {
		return false
	}
	code := b.CodeV2
	var bare func(ref uint64) bool
	bare = func(ref uint64) bool {
		c := code.Chunk(ref)
		if c.Function == nil || c.Id == "if" {
			return false
		}
		if c.Function.Binding != 0 && bare(c.Function.Binding) {
			return true
		}
		// the compiler adds the operand's type to the name of these
		if strings.HasPrefix(c.Id, "&&") || strings.HasPrefix(c.Id, "||") {
			return false // what stands on the left was asked first
		}
		for _, arg := range c.Function.Args {
			if types.Type(arg.Type) != types.Ref {
				continue
			}
			// version("1.2") has a string here, not a reference
			if c.Id == "version" && types.Type(c.Function.Type) == types.Version {
				return true
			}
			if r, ok := arg.RefV2(); ok && bare(r) {
				return true
			}
		}
		return false
	}
	return slices.ContainsFunc(code.Entrypoints(), bare)
}

// provider is the short name of the provider a query's resources come from:
// the first one that is not core, whose resources apply to every asset.
func provider(schema resources.ResourcesSchema, b *llx.CodeBundle) string {
	for _, block := range b.CodeV2.Blocks {
		for _, c := range block.Chunks {
			if c.Call != llx.Chunk_FUNCTION {
				continue
			}
			info := schema.Lookup(c.Id)
			if info == nil || info.Provider == "" {
				continue
			}
			if name := path.Base(info.Provider); name != "core" {
				return name
			}
		}
	}
	return ""
}
