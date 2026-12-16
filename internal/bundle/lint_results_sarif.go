// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package bundle

import (
	"bytes"
	"path/filepath"
	"strings"

	"github.com/owenrumney/go-sarif/v2/sarif"
)

const (
	sarifError   = "error"
	sarifWarning = "warning"
	sarifNote    = "note"
	sarifNone    = "none"
)

// Rule is used for SARIF output and listing available rules.
// This structure matches the original LinterRules.
type Rule struct {
	ID          string
	Name        string
	Description string
}

// AllLinterRules dynamically generates the list of all linter rules
// from registered checks and adds bundle-specific static rules.
func sarifLinterRules() []Rule {
	var rules []Rule

	// Add rules from registered checks
	rules = appendLintRules(rules, GetPolicyLintRules())
	rules = appendLintRules(rules, []LintRule{StrictDeclarationLintRule()})
	rules = appendLintRules(rules, GetQueryPackLintRules())
	rules = appendLintRules(rules, GetQueryLintRules())
	rules = appendLintRules(rules, GetBundleMigrationsLintRules())

	// Add bundle-level static rules (those not tied to a specific policy/query item)
	// These were previously in LinterRules and are typically checked outside the item-loop.
	rules = append(rules, Rule{
		ID:          BundleCompileErrorRuleID, // Define these constants
		Name:        "MQL compile error",
		Description: "Could not compile the MQL bundle",
	})
	rules = append(rules, Rule{
		ID:          BundleInvalidRuleID,
		Name:        "Invalid bundle",
		Description: "The bundle is not properly YAML formatted",
	})
	rules = append(rules, Rule{
		ID:          BundleUnknownFieldRuleID,
		Name:        "Bundle unknown field",
		Description: "The bundle YAML contains fields not defined in the schema",
	})
	rules = append(rules, Rule{
		ID:          BundleGlobalPropsDeprecatedRuleID,
		Name:        "Bundle global props deprecated",
		Description: "Global properties in policy bundles are deprecated",
	})
	// Add sub-rules that are used by policy/query checks but not registered as separate LintChecks
	rules = append(rules, Rule{
		ID:          BundleInvalidUidRuleID,
		Name:        "Invalid UID format",
		Description: "UID does not meet naming requirements",
	})
	rules = append(rules, Rule{
		ID:          PolicyUidUniqueRuleID,
		Name:        "Policy UID uniqueness",
		Description: "Policy UID must be unique within the file",
	})
	rules = append(rules, Rule{
		ID:          QueryUidUniqueRuleID,
		Name:        "Query UID uniqueness",
		Description: "Query UID must be unique within the file",
	})
	rules = append(rules, Rule{
		ID:          QueryDeprecatedSymbolRuleID,
		Name:        "Query uses deprecated MQL symbol",
		Description: "A query's MQL references a resource or field annotated with @maturity('deprecated')",
	})
	rules = append(rules, Rule{
		ID:          FilterDeprecatedSymbolRuleID,
		Name:        "Filter uses deprecated MQL symbol",
		Description: "A filter on a query, policy group, query pack or pack group references a resource or field annotated with @maturity('deprecated')",
	})
	rules = append(rules, Rule{
		ID:          QueryStandaloneWhereRuleID,
		Name:        "Query filters a list by a condition that ignores its element",
		Description: "A query's MQL filters a resource list with a condition that never references the list element, so the filter keeps or drops the whole list",
	})
	rules = append(rules, Rule{
		ID:          FilterStandaloneWhereRuleID,
		Name:        "Filter filters a list by a condition that ignores its element",
		Description: "A filter on a query, policy group, query pack or pack group filters a resource list with a condition that never references the list element",
	})
	rules = append(rules, Rule{
		ID:          RequireMissingProviderRuleID,
		Name:        "Policy or query pack reads a provider it does not require",
		Description: "The MQL of a policy or query pack reads resources of a provider that is not in its `require` list",
	})
	rules = append(rules, Rule{
		ID:          RequireUnusedProviderRuleID,
		Name:        "Policy or query pack requires a provider it does not read",
		Description: "The `require` list of a policy or query pack has a provider whose resources its MQL does not read",
	})
	rules = append(rules, Rule{
		ID:          FilterMatchesNoPlatformRuleID,
		Name:        "Filter selects no platform of the required providers",
		Description: "A filter selects none of the platforms that the providers of the bundle can set on an asset, so it never applies",
	})
	rules = append(rules, Rule{
		ID:          GroupFilterNonCoreResourceRuleID,
		Name:        "Group filter reads a resource outside the core provider",
		Description: "A filter on a policy group, query pack or pack group reads a resource other than asset and the resources of the core provider, so each client must install a provider to run it",
	})
	rules = append(rules, propertyPromptRules...)
	rules = append(rules, lintIgnoreRules...)

	return rules
}

// appendLintRules adds the registered checks to the rules.
func appendLintRules(rules []Rule, checks []LintRule) []Rule {
	for _, check := range checks {
		rules = append(rules, Rule{
			ID:          check.ID,
			Name:        check.Name,
			Description: check.Description,
		})
	}
	return rules
}

func (r *Results) SarifReport(rootDir string) (*sarif.Report, error) {
	linterRules := sarifLinterRules()
	absRootPath, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}

	// create a new report object
	report, err := sarif.New(sarif.Version210)
	if err != nil {
		return nil, err
	}

	// create a run for cnspec
	run := sarif.NewRunWithInformationURI("cnspec", "https://cnspec.io")

	// create a new rule for each rule id
	ruleIndex := map[string]int{}
	for i := range linterRules {
		r := linterRules[i]
		run.AddRule(r.ID).
			WithName(r.Name).
			WithDescription(r.Description)
		ruleIndex[r.ID] = i
	}

	// add the location as a unique artifact
	for i := range r.BundleLocations {
		artifact := run.AddArtifact()
		artifact.WithLocation(artifactLocation(absRootPath, r.BundleLocations[i]))
	}

	// add results for each entry
	for i := range r.Entries {
		e := r.Entries[i]
		result := sarif.NewRuleResult(e.RuleID).
			WithRuleIndex(ruleIndex[e.RuleID]).
			WithMessage(sarif.NewTextMessage(e.Message)).
			WithLevel(toSarifLevel(e.Level)).
			WithLocations(toSarifLocations(absRootPath, e.Location))
		run.AddResult(result)
	}

	// add the run to the report
	report.AddRun(run)

	return report, nil
}

func (r *Results) ToSarif(rootDir string) ([]byte, error) {
	report, err := r.SarifReport(rootDir)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	_ = report.Write(&buf)
	return buf.Bytes(), nil
}

func toSarifLevel(level string) string {
	switch strings.ToUpper(level) {
	case "ERROR":
		return sarifError
	case "WARNING":
		return sarifWarning
	case "NOTE":
		return sarifNote
	default:
		return sarifNone
	}
}

func artifactLocation(rootDir string, filename string) *sarif.ArtifactLocation {
	if rootDir != "" {
		// if we have a root dir, we need to strip it from the filename
		relativePath, err := filepath.Rel(rootDir, filename)
		if err == nil {
			return sarif.NewArtifactLocation().WithUri(relativePath).WithUriBaseId("%SRCROOT%")
		}
		// if we can't get a relative path, just use the full path
	}

	if !strings.Contains(filename, "://") {
		filename = "file://" + filename
	}

	return sarif.NewSimpleArtifactLocation(filename)
}

func toSarifLocations(rootDir string, locations []Location) []*sarif.Location {
	sarifLocs := []*sarif.Location{}

	for i := range locations {
		l := locations[i]
		region := sarif.NewRegion().WithStartLine(l.Line).WithStartColumn(l.Column)
		loc := sarif.NewPhysicalLocation().WithArtifactLocation(artifactLocation(rootDir, l.File)).WithRegion(region)
		sarifLocs = append(sarifLocs, sarif.NewLocation().WithPhysicalLocation(loc))
	}

	return sarifLocs
}
