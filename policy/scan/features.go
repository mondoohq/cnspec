// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package scan

import (
	"context"
	"fmt"
	"strings"

	"github.com/rs/zerolog/log"
	"go.mondoo.com/mql"
)

// ParseFeatureFlags parses feature names using the same syntax as
// mql.InitFeatures: a feature name enables it, and the "no" prefix disables it.
// Default features are enabled unless explicitly disabled. The returned enabled
// set is the effective active set; the returned disabled set contains only
// features explicitly switched off, so server-activated features can be
// checked against a local opt-out.
func ParseFeatureFlags(names []string) (enabled mql.Features, disabled mql.Features) {
	state := map[mql.Feature]bool{}
	explicit := map[mql.Feature]bool{}

	for _, b := range mql.DefaultFeatures {
		state[mql.Feature(b)] = true
	}

	for _, name := range names {
		f, ok := mql.FeaturesValue[name]
		if ok {
			state[f] = true
			explicit[f] = true
			continue
		}

		rest, found := strings.CutPrefix(name, "no")
		if found {
			f, ok = mql.FeaturesValue[rest]
			if ok {
				state[f] = false
				explicit[f] = true
				continue
			}
		}

		log.Warn().Str("feature", name).Msg("could not get a feature")
	}

	for i := 1; i < int(mql.MAX_FEATURES); i++ {
		f := mql.Feature(i)
		if state[f] {
			enabled = append(enabled, byte(f))
			continue
		}
		if explicit[f] {
			disabled = append(disabled, byte(f))
		}
	}

	return enabled, disabled
}

type disabledFeaturesKey struct{}

// WithDisabledFeature marks one feature as explicitly disabled locally.
func WithDisabledFeature(ctx context.Context, feature mql.Feature) context.Context {
	return WithDisabledFeatures(ctx, feature)
}

// WithDisabledFeatures marks features as explicitly disabled locally. They are
// also removed from the active feature set on ctx so mql.GetFeatures and the
// server-feature merge agree on what is active.
func WithDisabledFeatures(ctx context.Context, features ...mql.Feature) context.Context {
	disabled := make(mql.Features, 0, len(features))
	for _, f := range features {
		disabled = append(disabled, byte(f))
	}
	return WithDisabledFeatureSet(ctx, disabled)
}

// WithDisabledFeatureSet is WithDisabledFeatures for an existing feature set.
func WithDisabledFeatureSet(ctx context.Context, features mql.Features) context.Context {
	if len(features) == 0 {
		return ctx
	}

	merged := append(mql.Features(nil), DisabledFeatures(ctx)...)
	for _, b := range features {
		if !merged.IsActive(mql.Feature(b)) {
			merged = append(merged, b)
		}
	}

	active := mql.GetFeatures(ctx)
	if len(active) > 0 {
		filtered := make(mql.Features, 0, len(active))
		for _, b := range active {
			if !merged.IsActive(mql.Feature(b)) {
				filtered = append(filtered, b)
			}
		}
		ctx = mql.SetFeatures(ctx, filtered)
	}

	return context.WithValue(ctx, disabledFeaturesKey{}, merged)
}

// DisabledFeatures returns the features explicitly disabled locally on ctx.
func DisabledFeatures(ctx context.Context) mql.Features {
	if f, ok := ctx.Value(disabledFeaturesKey{}).(mql.Features); ok {
		return f
	}
	return nil
}

// IsFeatureDisabled reports whether a feature was explicitly disabled locally.
func IsFeatureDisabled(ctx context.Context, feature mql.Feature) bool {
	return DisabledFeatures(ctx).IsActive(feature)
}

// featureDependencies maps features to other features they require to work.
var featureDependencies = map[mql.Feature][]mql.Feature{
	mql.UploadResourcesData: {mql.UploadResultsV2},
}

// ValidateFeatureSet returns an error at the start of a scan when the effective
// feature set contains a feature whose required dependency is missing, such as
// a server-activated feature that needs another feature disabled locally.
func ValidateFeatureSet(ctx context.Context) error {
	active := mql.GetFeatures(ctx)
	disabled := DisabledFeatures(ctx)

	for i := 1; i < int(mql.MAX_FEATURES); i++ {
		f := mql.Feature(i)
		if !active.IsActive(f) {
			continue
		}
		for _, dep := range featureDependencies[f] {
			if active.IsActive(dep) {
				continue
			}
			if disabled.IsActive(dep) {
				return fmt.Errorf("feature %s cannot be disabled: it is required by %s", dep.String(), f.String())
			}
			return fmt.Errorf("feature %s requires %s", f.String(), dep.String())
		}
	}

	return nil
}
