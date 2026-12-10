// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sort"
	"strconv"
	"strings"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/mql/checksums"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/utils/multierr"
	"go.mondoo.com/mql/utils/sortx"
)

// NewFilters creates a Filters object from a simple list of MQL snippets
func NewFilters(queries ...string) *Filters {
	res := &Filters{
		Items: map[string]*Mquery{},
	}

	for i := range queries {
		res.Items[strconv.Itoa(i)] = &Mquery{Mql: queries[i]}
	}

	return res
}

// Checksum computes the checksum for the filters
func (filters *Filters) Checksum() (checksums.Fast, checksums.Fast) {
	content := checksums.New
	execution := checksums.New

	if filters == nil {
		return content, execution
	}

	keys := make([]string, len(filters.Items))
	i := 0
	for k := range filters.Items {
		if len(k) < 2 {
			panic("internal error processing filter checksums: queries are not compiled")
		}

		keys[i] = k
		i++
	}
	sort.Strings(keys)

	for i := range keys {
		filter := filters.Items[keys[i]]
		content = content.Add(filter.Title).Add(filter.Desc)

		if filter.Checksum == "" || filter.CodeId == "" {
			panic("internal error processing filter checksums: query is compiled")
		}

		content = content.Add(filter.Checksum)
		execution = execution.Add(filter.CodeId)
	}

	content = content.AddUint(uint64(execution))

	return content, execution
}

func (s *Filters) UnmarshalJSON(data []byte) error {
	var str string
	err := json.Unmarshal(data, &str)
	if err == nil {
		s.Items = map[string]*Mquery{}
		s.Items[""] = &Mquery{
			Mql: str,
		}
		return nil
	}

	var list []*Mquery
	err = json.Unmarshal(data, &list)
	if err == nil {
		s.Items = map[string]*Mquery{}
		for i := range list {
			s.Items[strconv.Itoa(i)] = list[i]
		}
		return nil
	}

	type tmp Filters
	return json.Unmarshal(data, (*tmp)(s))
}

func (s *Filters) Compile(ownerMRN string, conf mqlc.CompilerConfig) error {
	if s == nil || len(s.Items) == 0 {
		return nil
	}

	res := make(map[string]*Mquery, len(s.Items))
	for _, query := range s.Items {
		_, err := query.RefreshAsFilter(ownerMRN, conf)
		if err != nil {
			return err
		}

		if _, ok := res[query.CodeId]; ok {
			continue
		}

		res[query.CodeId] = query
	}

	s.Items = res
	return nil
}

func (s *Filters) ComputeChecksum(checksum checksums.Fast, queryMrn string, conf mqlc.CompilerConfig) (checksums.Fast, error) {
	if s == nil {
		return checksum, nil
	}

	keys := sortx.Keys(s.Items)
	for _, k := range keys {
		query := s.Items[k]
		if query.Checksum == "" {
			log.Warn().
				Str("filter", query.Mql).
				Msg("refresh checksum on filters, which should have been pre-compiled")
			_, err := query.RefreshAsFilter(queryMrn, conf)
			if err != nil {
				return checksum, multierr.Wrap(err, "cannot refresh checksum for query, failed to compile")
			}
			if query.Checksum == "" {
				return checksum, errors.New("cannot refresh checksum for query, its filters were not compiled")
			}
		}
		checksum = checksum.Add(query.Checksum)

		// The links between the filters of the block. Mixed in only when set,
		// so blocks without them keep the checksums they have today.
		if query.Uid != "" {
			checksum = checksum.Add("uid").Add(query.Uid)
		}
		if query.DependsOn != "" {
			checksum = checksum.Add("depends_on").Add(query.DependsOn)
		}
	}
	return checksum, nil
}

// AddFilters takes all given filters (or nil) and adds them to the parent.
func (s *Filters) AddFilters(child *Filters) {
	if child == nil {
		return
	}

	maps.Copy(s.Items, child.Items)
}

var ErrQueryNotFound = errors.New("query not found")

// AddQueryFilters attempts to take a query (or nil) and register all its filters.
func (s *Filters) AddQueryFilters(query *Mquery, lookupQueries map[string]*Mquery) error {
	if query == nil {
		return nil
	}

	return s.AddQueryFiltersFn(context.Background(), query, func(_ context.Context, mrn string) (*Mquery, error) {
		q, ok := lookupQueries[mrn]
		if !ok {
			return nil, ErrQueryNotFound
		}
		return q, nil
	})
}

// AddQueryFiltersFn attempts to take a query (or nil) and register all its filters.
func (s *Filters) AddQueryFiltersFn(ctx context.Context, query *Mquery, lookupQuery func(ctx context.Context, mrn string) (*Mquery, error)) error {
	if query == nil {
		return nil
	}

	s.AddFilters(query.Filters)

	for i := range query.Variants {
		mrn := query.Variants[i].Mrn
		variant, err := lookupQuery(ctx, mrn)
		if err != nil {
			return multierr.Wrap(err, "cannot find query variant "+mrn)
		}
		if err := s.AddQueryFiltersFn(ctx, variant, lookupQuery); err != nil {
			return err
		}
	}
	return nil
}

// Supports checks if the given queries (via CodeIDs) are supported by this set of
// asset filters.
func (s *Filters) Supports(supported map[string]struct{}) bool {
	if s == nil || len(s.Items) == 0 {
		return true
	}

	for _, filter := range s.Items {
		if !s.isDependency(filter) && s.matched(filter, supported) {
			return true
		}
	}

	return false
}

// anyMatched reports if any filter matched, without the links between
// filters. It is Supports for a list that merges several blocks.
func (s *Filters) anyMatched(supported map[string]struct{}) bool {
	if s == nil || len(s.Items) == 0 {
		return true
	}
	for k := range s.Items {
		if _, ok := supported[k]; ok {
			return true
		}
	}
	return false
}

// A filter can depend on another filter of the same block, which it names by
// uid in depends_on:
//
//	filters:
//	  - uid: is-terraform-hcl
//	    mql: asset.platform == "terraform-hcl"
//	  - mql: terraform.resources.contains(nameLabel == "google_kms_crypto_key")
//	    depends_on: is-terraform-hcl
//
// The two filters then mean: the named filter and this one. A client runs the
// named filter first, and this one only when the named filter matched, so it
// does not need the provider of this one when the named filter is false. The
// named filter does not match the block by itself. A depends_on that names no
// filter of the block has no effect.

// dependency returns the filter of the block that the filter depends on, or
// nil.
func (s *Filters) dependency(filter *Mquery) *Mquery {
	if filter.DependsOn == "" {
		return nil
	}
	for _, other := range s.Items {
		if other.Uid == filter.DependsOn {
			return other
		}
	}
	return nil
}

// isDependency reports if another filter of the block depends on the filter.
func (s *Filters) isDependency(filter *Mquery) bool {
	if filter.Uid == "" {
		return false
	}
	for _, other := range s.Items {
		if other.DependsOn == filter.Uid {
			return true
		}
	}
	return false
}

// matched reports if the filter and each filter that it depends on, directly
// or through others, matched.
func (s *Filters) matched(filter *Mquery, supported map[string]struct{}) bool {
	// A chain is never longer than the block: this stops a cycle.
	for range len(s.Items) {
		if _, ok := supported[filter.CodeId]; !ok {
			return false
		}
		filter = s.dependency(filter)
		if filter == nil {
			return true
		}
	}
	return false
}

func (s *Filters) Summarize() string {
	if s == nil || len(s.Items) == 0 {
		return ""
	}

	filters := make([]string, len(s.Items))
	i := 0
	for _, filter := range s.Items {
		if filter.Title != "" {
			filters[i] = filter.Title
		} else {
			filters[i] = filter.Mql
		}
		i++
	}

	sort.Strings(filters)
	return strings.Join(filters, ", ")
}
