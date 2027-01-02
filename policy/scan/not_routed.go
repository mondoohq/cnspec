// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"errors"
	"sync"

	"go.mondoo.com/cnspec/policy"
)

// Error codes of an asset that Mondoo Platform placed in no space. They are
// written to the JSON report (errorCodes), for programs that run cnspec: a
// code never changes, its message may.
const (
	ErrorCodeNoRoutingRule       = "no_routing_rule"
	ErrorCodeRoutingSpaceMissing = "routing_space_missing"
)

// codedError is an asset's scan error that programs can tell by its code.
type codedError struct {
	code string
	msg  string
}

func (e *codedError) Error() string { return e.msg }

// errorCodeOf returns the code of err or of an error it wraps, or "" when it
// has none.
func errorCodeOf(err error) string {
	var coded *codedError
	if errors.As(err, &coded) {
		return coded.code
	}
	return ""
}

// missingMrnError says why an asset came back from the sync without an MRN. A
// server that gives no reason, as one that predates it, leaves the old message.
func missingMrnError(reason policy.AssetNotRoutedReason) error {
	switch reason {
	case policy.AssetNotRoutedReason_ASSET_NOT_ROUTED_REASON_NO_RULE:
		return &codedError{
			code: ErrorCodeNoRoutingRule,
			msg: "no asset routing rule matched this asset, so Mondoo Platform placed it in no space and it was not scanned. " +
				"Add a rule that matches it, or a default rule, in the organization's asset routing settings",
		}
	case policy.AssetNotRoutedReason_ASSET_NOT_ROUTED_REASON_SPACE_MISSING:
		return &codedError{
			code: ErrorCodeRoutingSpaceMissing,
			msg: "the asset routing rule that matched this asset sends it to a space that no longer exists, so it was not scanned. " +
				"Change the rule in the organization's asset routing settings",
		}
	default:
		return errors.New("asset MRN is required to run the scan")
	}
}

// notRoutedReasons keeps, per platform ID, why SynchronizeAssets gave an asset
// no MRN. An asset without an MRN has nothing else to be found by. It lives as
// long as one scan job; a nil *notRoutedReasons records nothing.
type notRoutedReasons struct {
	reasons sync.Map // platform ID -> policy.AssetNotRoutedReason
}

func (n *notRoutedReasons) record(platformID string, reason policy.AssetNotRoutedReason) {
	if n == nil || reason == policy.AssetNotRoutedReason_ASSET_NOT_ROUTED_REASON_UNSPECIFIED {
		return
	}
	n.reasons.Store(platformID, reason)
}

// of returns the reason recorded for any of an asset's platform IDs.
func (n *notRoutedReasons) of(platformIDs []string) policy.AssetNotRoutedReason {
	if n != nil {
		for _, id := range platformIDs {
			if v, ok := n.reasons.Load(id); ok {
				return v.(policy.AssetNotRoutedReason)
			}
		}
	}
	return policy.AssetNotRoutedReason_ASSET_NOT_ROUTED_REASON_UNSPECIFIED
}
