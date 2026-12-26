// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/resources"
	k8sYaml "sigs.k8s.io/yaml"
)

// Constants for Rule IDs that are checked at the bundle level, not per-item.
const (
	BundleCompileErrorRuleID = "bundle-compile-error"
	BundleInvalidRuleID      = "bundle-invalid"
	BundleUnknownFieldRuleID = "bundle-unknown-field"
	BundleInvalidUidRuleID   = "bundle-invalid-uid" // Shared by policy/query checks
)

const (
	LevelError   = "error"
	LevelWarning = "warning"
)

type LintOptions struct {
	// AutoUpdateProviders installs and updates the providers that the bundle
	// requires. Without it, a missing provider is a warning in the log.
	AutoUpdateProviders bool
	// RequireStrictDeclaration turns on the check that every policy states its
	// MQL strict mode (mql ADR 043). Opt-in while first-party content is being
	// migrated - it fires on every policy written before the field existed - and
	// becomes the default in v14.
	RequireStrictDeclaration bool
}

// Lint loads a file and lints its content
func Lint(schema resources.ResourcesSchema, opts LintOptions, files ...string) (*Results, error) {
	aggregatedResults := &Results{
		BundleLocations: []string{},
		Entries:         []*Entry{},
	}

	// First pass: Parse all files and collect initial metadata for context
	for _, file := range files {
		absPath, err := filepath.Abs(file)
		if err != nil {
			return nil, fmt.Errorf("failed to get absolute path for %s: %w", file, err)
		}
		aggregatedResults.BundleLocations = append(aggregatedResults.BundleLocations, absPath)

		data, err := os.ReadFile(absPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read file %s: %w", absPath, err)
		}

		aggregatedResults.Entries = append(aggregatedResults.Entries, LintPolicyBundle(schema, absPath, data, opts)...)
	}

	return aggregatedResults, nil
}

// LintPolicyBundle lints a yaml formatted bundle
func LintPolicyBundle(schema resources.ResourcesSchema, filename string, data []byte, opts LintOptions) []*Entry {
	aggregatedEntries := []*Entry{}

	policyBundle, err := ParseYaml(data)
	if err != nil {
		// if it is not parsable, we log it
		aggregatedEntries = append(aggregatedEntries, &Entry{
			RuleID:  BundleInvalidRuleID,
			Message: fmt.Sprintf("Cannot parse YAML file %s: %s", filepath.Base(filename), err.Error()),
			Level:   LevelError,
			Location: []Location{{
				File:   filename,
				Line:   1,
				Column: 1,
			}},
		})
		return aggregatedEntries
	}

	policyBundleForCompilation, err := policy.BundleFromYAML(data)
	if err != nil {
		var locs []Location
		locs = append(locs, Location{File: filename, Line: 1, Column: 1})
		aggregatedEntries = append(aggregatedEntries, &Entry{
			RuleID:   BundleInvalidRuleID,
			Message:  "Could not load policy bundle for compilation: " + err.Error(),
			Level:    LevelError,
			Location: locs,
		})
	}

	// We have to check for required dependencies before we do anything else
	if policyBundleForCompilation != nil {
		err := policyBundleForCompilation.EnsureRequirements(opts.AutoUpdateProviders)
		if err != nil {
			aggregatedEntries = append(aggregatedEntries, &Entry{
				RuleID:  BundleUnknownFieldRuleID,
				Message: fmt.Sprintf("Bundle file %s requirements not met: %s", filepath.Base(filename), err.Error()),
				Level:   LevelError,
				Location: []Location{{
					File:   filename,
					Line:   1,
					Column: 1,
				}},
			})
		}
	}

	// Check for unknown fields (UnmarshalStrict)
	strictCheckBundle := &policy.Bundle{}
	if err := k8sYaml.UnmarshalStrict(data, strictCheckBundle); err != nil {
		aggregatedEntries = append(aggregatedEntries, &Entry{
			RuleID:  BundleUnknownFieldRuleID,
			Message: fmt.Sprintf("Bundle file %s contains unknown fields: %s", filepath.Base(filename), err.Error()),
			Level:   LevelWarning,
			Location: []Location{{
				File:   filename,
				Line:   1,
				Column: 1,
			}},
		})
	}

	// check if the file is compilable
	if policyBundleForCompilation != nil {
		// Mirror the scan path: convert querypacks to policies and generate
		// evidence so that pack/evidence MQL is compiled here. Without this,
		// invalid MQL in querypacks slips past the linter and only fails on
		// the server.
		policyBundleForCompilation.Prepare()

		ctx := context.Background()
		features := mql.DefaultFeatures
		features = append(features, byte(mql.FailIfNoEntryPoints))
		compilerConfig := mqlc.NewConfig(schema, features)
		cfg := policy.BundleCompileConf{
			CompilerConfig: compilerConfig,
		}
		_, compileErr := policyBundleForCompilation.CompileExt(ctx, cfg)
		if compileErr != nil {
			var locs []Location
			locs = append(locs, Location{
				File:   filename,
				Line:   1,
				Column: 1,
			})
			aggregatedEntries = append(aggregatedEntries, &Entry{
				RuleID:   BundleCompileErrorRuleID,
				Message:  "Could not compile policy bundle: " + compileErr.Error(),
				Level:    LevelError,
				Location: locs,
			})
		}

		aggregatedEntries = append(aggregatedEntries, lintDeprecatedSymbols(schema, compilerConfig, filename, policyBundle)...)
		aggregatedEntries = append(aggregatedEntries, lintStandaloneWhere(compilerConfig, filename, policyBundle)...)
		aggregatedEntries = append(aggregatedEntries, lintPropertyPrompts(compilerConfig, filename, policyBundle)...)
		aggregatedEntries = append(aggregatedEntries, lintFilterPlatforms(compilerConfig, filename, policyBundle, installedProviderPlatforms(), compiledQueryProviders(policyBundleForCompilation))...)
		aggregatedEntries = append(aggregatedEntries, lintGroupFilterResources(compilerConfig, filename, policyBundle)...)
		if compileErr == nil {
			aggregatedEntries = append(aggregatedEntries, lintRequiredProviders(filename, policyBundle, policyBundleForCompilation)...)
		}
	}

	aggregatedEntries = append(aggregatedEntries, lintParsedBundle(schema, filename, policyBundle, opts)...)

	return applyLintIgnores(filename, data, aggregatedEntries)
}

// lintParsedBundle lints parsed bundle with the default set of rules
func lintParsedBundle(schema resources.ResourcesSchema, filename string, policyBundle *Bundle, opts LintOptions) []*Entry {
	aggregatedEntries := []*Entry{}

	bundleRules := GetBundleLintRules()
	policyRules := GetPolicyLintRules()
	if opts.RequireStrictDeclaration {
		policyRules = append(policyRules, StrictDeclarationLintRule())
	}
	querypackRules := GetQueryPackLintRules()
	queryRules := GetQueryLintRules()
	migrationRules := GetBundleMigrationsLintRules()

	// Initialize LintContext with data from ALL parsed bundles for cross-file context
	// This context will be shared for checks that need to know about the whole bundle.
	// However, some checks are file-specific (like UID uniqueness within a file).
	// For simplicity, we'll build a context per file, but some parts of the context
	// (like GlobalQueriesByUid) could be built from all files if needed for more complex checks.
	// The original code's `globalQueriesUids` was effectively bundle-wide for uniqueness.

	// For now, let's process file by file, building context as we go.
	// More complex global context can be added if specific checks require it.
	// The current structure of checks (e.g. UID uniqueness) is per-file.

	lintCtx := &LintContext{
		FilePath:              filename,
		PolicyBundle:          policyBundle,
		GlobalQueriesUids:     make(map[string]int),
		GlobalQueriesByUid:    make(map[string]*Mquery),
		PolicyUidsInFile:      make(map[string]struct{}),
		GlobalQueryUidsInFile: make(map[string]struct{}),
		AssignedQueryUIDs:     make(map[string]struct{}),
		QueryUsageAsCheck:     make(map[string]struct{}),
		QueryUsageAsData:      make(map[string]struct{}),
		VariantMapping:        make(map[string]string),
	}

	// Populate context: global queries and variants from the current file
	for _, q := range policyBundle.Queries {
		lintCtx.GlobalQueriesUids[q.Uid]++
		lintCtx.GlobalQueriesByUid[q.Uid] = q
		for _, variantRef := range q.Variants {
			lintCtx.VariantMapping[variantRef.Uid] = q.Uid
		}
	}
	// Populate context: variants defined in embedded queries within policies
	for _, p := range policyBundle.Policies {
		for _, pg := range p.Groups {
			for _, checkQuery := range pg.Checks {
				for _, variantRef := range checkQuery.Variants {
					lintCtx.VariantMapping[variantRef.Uid] = checkQuery.Uid
				}
			}
			for _, dataQuery := range pg.Queries {
				for _, variantRef := range dataQuery.Variants {
					lintCtx.VariantMapping[variantRef.Uid] = dataQuery.Uid
				}
			}
		}
	}

	// Populate context: AssignedQueryUIDs, QueryUsageAsCheck, QueryUsageAsData
	// This needs to iterate through policies.
	for _, p := range policyBundle.Policies {
		for _, group := range p.Groups {
			for _, checkRef := range group.Checks {
				lintCtx.AssignedQueryUIDs[checkRef.Uid] = struct{}{}
				lintCtx.QueryUsageAsCheck[checkRef.Uid] = struct{}{}
				for _, v := range checkRef.Variants { // Also mark variants as assigned
					lintCtx.AssignedQueryUIDs[v.Uid] = struct{}{}
					// Variants inherit usage type from parent
					lintCtx.QueryUsageAsCheck[v.Uid] = struct{}{}
				}
			}
			for _, queryRef := range group.Queries {
				lintCtx.AssignedQueryUIDs[queryRef.Uid] = struct{}{}
				lintCtx.QueryUsageAsData[queryRef.Uid] = struct{}{}
				for _, v := range queryRef.Variants {
					lintCtx.AssignedQueryUIDs[v.Uid] = struct{}{}
					lintCtx.QueryUsageAsData[v.Uid] = struct{}{}
				}
			}
		}
	}

	// Also track query assignments from querypacks
	for _, pack := range policyBundle.Packs {
		for _, queryRef := range pack.Queries {
			lintCtx.AssignedQueryUIDs[queryRef.Uid] = struct{}{}
			lintCtx.QueryUsageAsData[queryRef.Uid] = struct{}{}
			for _, v := range queryRef.Variants {
				lintCtx.AssignedQueryUIDs[v.Uid] = struct{}{}
				lintCtx.QueryUsageAsData[v.Uid] = struct{}{}
			}
		}
		for _, group := range pack.Groups {
			for _, queryRef := range group.Queries {
				lintCtx.AssignedQueryUIDs[queryRef.Uid] = struct{}{}
				lintCtx.QueryUsageAsData[queryRef.Uid] = struct{}{}
				for _, v := range queryRef.Variants {
					lintCtx.AssignedQueryUIDs[v.Uid] = struct{}{}
					lintCtx.QueryUsageAsData[v.Uid] = struct{}{}
				}
			}
		}
	}

	// Run bundle rules
	for _, check := range bundleRules {
		entries := check.Run(lintCtx, policyBundle)
		aggregatedEntries = append(aggregatedEntries, entries...)
	}

	// Run policy rules
	for _, p := range policyBundle.Policies {
		for _, check := range policyRules {
			entries := check.Run(lintCtx, p)
			aggregatedEntries = append(aggregatedEntries, entries...)
		}
	}

	// Run querypack rules
	for _, pack := range policyBundle.Packs {
		for _, check := range querypackRules {
			entries := check.Run(lintCtx, pack)
			aggregatedEntries = append(aggregatedEntries, entries...)
		}
	}

	// Run query rules for global queries
	for _, q := range policyBundle.Queries {
		for _, check := range queryRules {
			entries := check.Run(lintCtx, QueryLintInput{Query: q, IsGlobal: true})
			aggregatedEntries = append(aggregatedEntries, entries...)
		}
	}

	// Run query rules for embedded queries in policies
	for _, p := range policyBundle.Policies {
		for _, group := range p.Groups {
			for _, checkQuery := range group.Checks {
				// An override is a reference plus adjustments, not a query
				// definition. The query rules would judge it as one and demand
				// a title and MQL it has no business carrying.
				if isOverrideEntry(group.Type, checkQuery.Action) {
					continue
				}
				if isQueryDefinitionComplete(checkQuery) {
					for _, check := range queryRules {
						entries := check.Run(lintCtx, QueryLintInput{Query: checkQuery, IsGlobal: false})
						aggregatedEntries = append(aggregatedEntries, entries...)
					}
				}
			}
			for _, dataQuery := range group.Queries {
				if isOverrideEntry(group.Type, dataQuery.Action) {
					continue
				}
				if isQueryDefinitionComplete(dataQuery) {
					for _, check := range queryRules {
						entries := check.Run(lintCtx, QueryLintInput{Query: dataQuery, IsGlobal: false})
						aggregatedEntries = append(aggregatedEntries, entries...)
					}
				}
			}
		}
	}

	// Run migration rules
	for _, check := range migrationRules {
		entries := check.Run(lintCtx, policyBundle)
		aggregatedEntries = append(aggregatedEntries, entries...)
	}

	return aggregatedEntries
}
