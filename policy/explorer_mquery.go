// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/mql/checksums"
	"go.mondoo.com/mql/llx"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/types"
	"go.mondoo.com/mql/utils/multierr"
	"go.mondoo.com/mql/utils/sortx"
)

// Compile a given query and return the bundle. Both v1 and v2 versions are compiled.
// Both versions will be given the same code id.
func (m *Mquery) Compile(props mqlc.PropsHandler, conf mqlc.CompilerConfig) (*llx.CodeBundle, error) {
	if m.Mql == "" {
		if m.Query == "" {
			return nil, errors.New("query is not implemented '" + m.Mrn + "'")
		}
		log.Warn().Str("mql", m.Query).Msg("deprecated: old use of `query` keyword, please rename the field to `mql`. This keyword will be removed in the next major version.")
		m.Mql = m.Query
		m.Query = ""
	}

	// A query that has already been compiled under a policy's strict mode keeps
	// compiling under it. Later recompiles (the resolver building executable
	// code, the datalake refreshing checksums) are handed a config that knows
	// nothing about the owning policy, and disagreeing with the published code
	// id leaves the check unscored rather than merely mis-scored.
	if m.Strict != nil {
		conf.Strict = *m.Strict
	}

	v2Code, err := mqlc.Compile(m.Mql, props, conf)
	if err != nil {
		return nil, err
	}

	return v2Code, nil
}

// RefreshMRN computes a MRN from the UID or validates the existing MRN.
// Both of these need to fit the ownerMRN. It also removes the UID.
func (m *Mquery) RefreshMRN(ownerMRN string) error {
	nu, err := RefreshMRN(ownerMRN, m.Mrn, MRN_RESOURCE_QUERY, m.Uid)
	if err != nil {
		log.Error().Err(err).Str("owner", ownerMRN).Str("uid", m.Uid).Msg("failed to refresh mrn")
		return multierr.Wrap(err, "failed to refresh mrn for query "+m.Title)
	}

	m.Mrn = nu
	m.Uid = ""

	return nil
}

// RefreshMRN computes a MRN from the UID or validates the existing MRN.
// Both of these need to fit the ownerMRN. It also removes the UID.
func (m *ObjectRef) RefreshMRN(ownerMRN string) error {
	nu, err := RefreshMRN(ownerMRN, m.Mrn, MRN_RESOURCE_QUERY, m.Uid)
	if err != nil {
		log.Error().Err(err).Str("owner", ownerMRN).Str("uid", m.Uid).Msg("failed to refresh mrn")
		return multierr.Wrap(err, "failed to refresh mrn for query reference "+m.Uid)
	}

	m.Mrn = nu
	m.Uid = ""
	return nil
}

// RefreshChecksum of a query without re-compiling anything.
// Note: this will use whatever type and codeID we have in the query and
// just compute a checksum from the rest.
//
// The properties of the query are compiled. This runs on stored content, which
// compiled when it was stored but may not compile anymore (the compiler or a
// provider schema changed since). A property that fails to compile does not
// fail the checksum: it keeps what it was stored with, and its checksum marks
// it as uncompilable. The query that uses it is reported as an error when the
// policy is resolved.
func (m *Mquery) RefreshChecksum(
	ctx context.Context,
	conf mqlc.CompilerConfig,
	getQuery func(ctx context.Context, mrn string) (*Mquery, error),
) error {
	return m.refreshChecksum(ctx, conf, getQuery, false)
}

// refreshChecksum computes the checksum of the query. With strictProps a
// property that fails to compile is an error. That is what compiling new
// content needs, so that it is refused.
func (m *Mquery) refreshChecksum(
	ctx context.Context,
	conf mqlc.CompilerConfig,
	getQuery func(ctx context.Context, mrn string) (*Mquery, error),
	strictProps bool,
) error {
	c := checksums.New.
		Add(m.Mql).
		Add(m.CodeId).
		Add(m.Mrn).
		Add(m.Context).
		Add(m.Type).
		Add(m.Title).Add("v2").
		AddUint(m.Impact.Checksum())

	// The strict mode this query was compiled under. CodeId already differs
	// between the two compilations, so this is belt-and-braces - but a variant
	// query has no CodeId of its own, and nothing should have to know that the
	// mode reaches the checksum only by way of another field. Mixed in only when
	// strict, so non-strict content keeps the checksums it has today.
	if m.GetStrict() {
		c = c.Add("strict")
	}

	for i := range m.Props {
		prop := m.Props[i]
		if _, err := prop.RefreshChecksumAndType(conf); err != nil {
			if strictProps || !isPropertyCompileError(err) {
				return err
			}
			log.Warn().Err(err).
				Str("query", m.Mrn).
				Str("property", prop.Mrn).
				Msg("property failed to compile, the query that uses it will be reported as an error")
			prop.refreshUncompilableChecksum()
		}
		if prop.Checksum == "" {
			return errors.New("referenced property '" + prop.Mrn + "' checksum is empty")
		}
		c = c.Add(prop.Checksum)
		c = prop.Prompt.addChecksum(c)
	}

	for i := range m.Variants {
		ref := m.Variants[i]
		if q, err := getQuery(context.Background(), ref.Mrn); err == nil {
			if err := q.refreshChecksum(ctx, conf, getQuery, strictProps); err != nil {
				return err
			}
			if q.Checksum == "" {
				return errors.New("referenced query '" + ref.Mrn + "'checksum is empty")
			}
			c = c.Add(q.Checksum)
		} else {
			return errors.New("cannot find dependent composed query '" + ref.Mrn + "'")
		}
		c = c.Add("tag").AddUint(uint64(len(ref.Tags)))
		sortedKeys := sortx.Keys(ref.Tags)
		for _, k := range sortedKeys {
			c = c.Add(k).Add(ref.Tags[k])
		}
	}

	var err error
	c, err = m.Filters.ComputeChecksum(c, m.Mrn, conf)
	if err != nil {
		return err
	}

	if m.Docs != nil {
		c = c.
			Add(m.Docs.Desc).
			Add(m.Docs.Audit)

		if m.Docs.Remediation != nil {
			for i := range m.Docs.Remediation.Items {
				doc := m.Docs.Remediation.Items[i]
				c = c.Add(doc.Id).Add(doc.Desc)
			}
			c = m.Docs.Remediation.addSecretsChecksum(c)
		}

		for i := range m.Docs.Refs {
			c = c.
				Add(m.Docs.Refs[i].Title).
				Add(m.Docs.Refs[i].Url)
		}
	}

	keys := sortx.Keys(m.Tags)
	for _, k := range keys {
		c = c.
			Add(k).
			Add(m.Tags[k])
	}

	m.Checksum = c.String()
	return nil
}

// RefreshChecksumAndType by compiling the query and updating the Checksum field
func (m *Mquery) RefreshChecksumAndType(queries map[string]*Mquery, props mqlc.PropsHandler, conf mqlc.CompilerConfig) (*llx.CodeBundle, error) {
	return m.refreshChecksumAndType(queries, props, conf)
}

type QueryMap map[string]*Mquery

func (m QueryMap) GetQuery(ctx context.Context, mrn string) (*Mquery, error) {
	if m == nil {
		return nil, errors.New("query not found: " + mrn)
	}

	res, ok := m[mrn]
	if !ok {
		return nil, errors.New("query not found: " + mrn)
	}
	return res, nil
}

func (m *Mquery) refreshChecksumAndType(queries map[string]*Mquery, props mqlc.PropsHandler, conf mqlc.CompilerConfig) (*llx.CodeBundle, error) {
	// If this is a variant, we won't compile anything, since there is no MQL snippets
	if len(m.Variants) != 0 {
		if m.Mql != "" {
			log.Warn().Str("msn", m.Mrn).Msg("a composed query is trying to define an mql snippet, which will be ignored")
		}
		return nil, m.refreshChecksum(context.Background(), conf, QueryMap(queries).GetQuery, true)
	}

	bundle, err := m.Compile(props, conf)
	if err != nil {
		return bundle, multierr.Wrap(err, "failed to compile query '"+m.Mql+"'")
	}

	if bundle.GetCodeV2().GetId() == "" {
		return bundle, errors.New("failed to compile query: received empty result values")
	}

	// We think its ok to always use the new code id
	m.CodeId = bundle.CodeV2.Id
	m.Providers = providersOfCompiledMql(bundle.ProviderSchemas, bundle.MinProviderVersions)

	// the compile step also dedents the code
	m.Mql = bundle.Source

	// TODO: record multiple entrypoints and types
	if entrypoints := bundle.CodeV2.Entrypoints(); len(entrypoints) == 1 {
		ep := entrypoints[0]
		chunk := bundle.CodeV2.Chunk(ep)
		typ := chunk.Type()
		m.Type = string(typ)
	} else {
		m.Type = string(types.Any)
	}

	return bundle, m.refreshChecksum(context.Background(), conf, QueryMap(queries).GetQuery, true)
}

// RefreshAsFilter treats this query as an asset filter and sets its Mrn, Title, and Checksum
func (m *Mquery) RefreshAsFilter(mrn string, conf mqlc.CompilerConfig) (*llx.CodeBundle, error) {
	bundle, err := m.refreshChecksumAndType(nil, nil, conf)
	if err != nil {
		return bundle, err
	}
	if bundle == nil {
		return nil, errors.New("filters require MQL snippets (no compiled code generated)")
	}

	checksumInvalidated := false
	if mrn != "" {
		m.Mrn = mrn + "/filter/" + m.CodeId
		checksumInvalidated = true
	}

	if checksumInvalidated {
		if err := m.RefreshChecksum(context.Background(), conf, nil); err != nil {
			return nil, err
		}
	}

	return bundle, nil
}

// Sanitize ensures the content is in good shape and removes leading and trailing whitespace
func (m *Mquery) Sanitize() {
	if m == nil {
		return
	}

	if m.Docs != nil {
		m.Docs.Desc = strings.TrimSpace(m.Docs.Desc)
		m.Docs.Audit = strings.TrimSpace(m.Docs.Audit)

		if m.Docs.Remediation != nil {
			for i := range m.Docs.Remediation.Items {
				doc := m.Docs.Remediation.Items[i]
				doc.Desc = strings.TrimSpace(doc.Desc)
			}
		}

		for i := range m.Docs.Refs {
			r := m.Docs.Refs[i]
			r.Title = strings.TrimSpace(r.Title)
			r.Url = strings.TrimSpace(r.Url)
		}
	}

	if m.Tags != nil {
		sanitizedTags := map[string]string{}
		for k, v := range m.Tags {
			sk := strings.TrimSpace(k)
			sv := strings.TrimSpace(v)
			sanitizedTags[sk] = sv
		}
		m.Tags = sanitizedTags
	}
}

// Merge a given query with a base query and create a new query object as a
// result of it. Anything that is not set in the query, is pulled from the base.
func (m *Mquery) Merge(base *Mquery) *Mquery {
	res := m.CloneVT()
	res.AddBase(base)
	return res
}

// AddBase adds a base query into the query object. Anything that is not set
// in the query, is pulled from the base.
func (m *Mquery) AddBase(base *Mquery) {
	if m.Mql == "" {
		m.Mql = base.Mql
		m.CodeId = base.CodeId
		m.Type = base.Type
		m.Providers = base.Providers
	}
	if m.Type == "" {
		m.Type = base.Type
	}
	if m.Context == "" {
		m.Context = base.Context
	}
	if m.Title == "" {
		m.Title = base.Title
	}
	if m.Docs == nil {
		m.Docs = base.Docs
	} else if base.Docs != nil {
		if m.Docs.Desc == "" {
			m.Docs.Desc = base.Docs.Desc
		}
		if m.Docs.Audit == "" {
			m.Docs.Audit = base.Docs.Audit
		}
		if m.Docs.Remediation == nil {
			m.Docs.Remediation = base.Docs.Remediation
		}
		if m.Docs.Refs == nil {
			m.Docs.Refs = base.Docs.Refs
		}
	}
	if m.Desc == "" {
		m.Desc = base.Desc
	}
	if m.Impact == nil {
		m.Impact = base.Impact
	} else {
		m.Impact.AddBase(base.Impact)
	}
	if m.Tags == nil {
		m.Tags = base.Tags
	}
	if m.Filters == nil {
		m.Filters = base.Filters
	}
	if m.Props == nil {
		m.Props = base.Props
	}
	if m.Variants == nil {
		m.Variants = base.Variants
	}
}

// FilterQueryMRNs removes all queries from the given list, whose MRN matches
// the given list of filters.
func FilterQueryMRNs(filterMrns map[string]struct{}, queries []*Mquery) []*Mquery {
	if len(filterMrns) == 0 {
		return queries
	}

	var res []*Mquery
	for i := range queries {
		cur := queries[i]
		if _, ok := filterMrns[cur.Mrn]; ok {
			continue
		}

		if len(cur.Variants) != 0 {
			var variants []*ObjectRef
			for j := range cur.Variants {
				cvar := cur.Variants[j]
				if _, ok := filterMrns[cvar.Mrn]; ok {
					continue
				}
				variants = append(variants, cvar)
			}

			if len(variants) == 0 {
				filterMrns[cur.Mrn] = struct{}{}
				continue
			}

			cur.Variants = variants
		}

		res = append(res, cur)
	}

	return res
}

func (r *Remediation) UnmarshalJSON(data []byte) error {
	var res string
	if err := json.Unmarshal(data, &res); err == nil {
		r.Items = []*TypedDoc{{Id: "default", Desc: res}}
		return nil
	}

	if err := json.Unmarshal(data, &r.Items); err == nil {
		return nil
	}

	type tmp Remediation
	return json.Unmarshal(data, (*tmp)(r))
}

func (r *Remediation) MarshalJSON() ([]byte, error) {
	if r == nil {
		return []byte{}, nil
	}
	// The list form keeps every remediation without secrets as it is. Only
	// secrets need the object form.
	if len(r.Secrets) != 0 {
		type tmp Remediation
		return json.Marshal((*tmp)(r))
	}
	return json.Marshal(r.Items)
}

func (a *Action) UnmarshalJSON(data []byte) error {
	var res string
	if err := json.Unmarshal(data, &res); err == nil {
		capitalized := strings.ToUpper(res)
		if capitalized == "PREVIEW" {
			capitalized = "IGNORE"
		}
		av, ok := Action_value[capitalized]
		if !ok {
			return errors.New("invalid action")
		}
		*a = Action(av)
		return nil
	}

	type tmp Action
	return json.Unmarshal(data, (*tmp)(a))
}

func ChecksumFilters(queries []*Mquery, conf mqlc.CompilerConfig) (string, error) {
	for i := range queries {
		if _, err := queries[i].refreshChecksumAndType(nil, nil, conf); err != nil {
			return "", multierr.Wrap(err, "failed to compile query")
		}
	}

	sort.Slice(queries, func(i, j int) bool {
		return queries[i].CodeId < queries[j].CodeId
	})

	afc := checksums.New
	for i := range queries {
		afc = afc.Add(queries[i].CodeId)
	}

	return afc.String(), nil
}
