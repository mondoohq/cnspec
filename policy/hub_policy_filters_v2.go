// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"
	"errors"

	"go.mondoo.com/ranger-rpc/codes"
	"go.mondoo.com/ranger-rpc/status"
)

// GetPolicyFiltersV2 retrieves the asset filter queries for a given policy
// and the dependencies between them.
func (s *LocalServices) GetPolicyFiltersV2(ctx context.Context, req *GetPolicyFiltersV2Req) (*GetPolicyFiltersV2Resp, error) {
	if len(req.GetMrn()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "GetPolicyFiltersV2> policy mrn is required")
	}

	// If there is an upstream set, we should prefer using that always.
	if s.Upstream != nil {
		return s.Upstream.GetPolicyFiltersV2(ctx, req)
	}

	filters, err := s.DataLake.GetPolicyFilters(ctx, req.Mrn)
	if err != nil {
		return nil, errors.New("failed to get policy filters: " + err.Error())
	}
	bundle, err := s.DataLake.GetValidatedBundle(ctx, req.Mrn)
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
