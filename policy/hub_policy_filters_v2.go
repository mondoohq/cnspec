// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"errors"

	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
)

// GetPolicyFiltersV2 retrieves the asset filters for a given policy and the
// dependencies between them.
//
// An upstream that does not have this method yet answers NotFound (an unknown
// method) or Unimplemented. The filters then come from its GetPolicyFilters,
// without dependencies, so every filter is evaluated.
func (s *LocalServices) GetPolicyFiltersV2(ctx context.Context, req *GetPolicyFiltersV2Req) (*GetPolicyFiltersV2Resp, error) {
	if len(req.GetMrn()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "GetPolicyFiltersV2> policy mrn is required")
	}
	if s.Upstream == nil {
		return s.localPolicyFiltersV2(ctx, req.Mrn)
	}

	resp, err := s.Upstream.GetPolicyFiltersV2(ctx, req)
	if err == nil {
		return resp, nil
	}
	if c := status.Code(err); c != codes.NotFound && c != codes.Unimplemented {
		return nil, err
	}

	filters, err := s.Upstream.GetPolicyFilters(ctx, &Mrn{Mrn: req.Mrn})
	if err != nil {
		return nil, err
	}
	return &GetPolicyFiltersV2Resp{Filters: filters.GetItems()}, nil
}

// localPolicyFiltersV2 gets the asset filters from the local data lake and
// computes the dependencies between them from the bundle.
func (s *LocalServices) localPolicyFiltersV2(ctx context.Context, mrn string) (*GetPolicyFiltersV2Resp, error) {
	filters, err := s.DataLake.GetPolicyFilters(ctx, mrn)
	if err != nil {
		return nil, errors.New("failed to get policy filters: " + err.Error())
	}
	bundle, err := s.DataLake.GetValidatedBundle(ctx, mrn)
	if err != nil {
		return nil, errors.New("failed to get the bundle of the policy filters: " + err.Error())
	}

	computed := &Filters{Items: make(map[string]*Mquery, len(filters))}
	for _, f := range filters {
		computed.Items[f.CodeId] = f
	}
	return &GetPolicyFiltersV2Resp{
		Filters:      filters,
		Dependencies: bundle.AssetFilterDependencies(ctx, computed),
	}, nil
}
