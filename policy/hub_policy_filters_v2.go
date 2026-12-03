// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"context"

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

	if s.Upstream != nil {
		resp, err := s.Upstream.GetPolicyFiltersV2(ctx, req)
		if err == nil {
			return resp, nil
		}
		if c := status.Code(err); c != codes.NotFound && c != codes.Unimplemented {
			return nil, err
		}
	}

	// Local services do not compute dependencies: every filter is evaluated.
	filters, err := s.GetPolicyFilters(ctx, &Mrn{Mrn: req.Mrn})
	if err != nil {
		return nil, err
	}
	return &GetPolicyFiltersV2Resp{Filters: filters.Items}, nil
}
