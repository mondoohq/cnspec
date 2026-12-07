// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package executor

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// levelEvent is one thing that a run of the filter levels did: it asked for
// the schemas of filters, or it executed filters.
type levelEvent struct {
	step    string
	filters []*policy.Mquery
}

// recordedLevels stands in for the schema installs and for the execution of
// filters. It records both in the order they happen. It reports the filters
// in matches as matched, and it fails the schemas of a level that has a
// filter in schemaErrs.
type recordedLevels struct {
	matches    map[*policy.Mquery]bool
	schemaErrs map[*policy.Mquery]error
	events     []levelEvent
}

func (r *recordedLevels) EnsureSchemasOfFilters(filters []*policy.Mquery) error {
	r.events = append(r.events, levelEvent{step: "schemas", filters: filters})
	for _, m := range filters {
		if r.schemaErrs[m] != nil {
			return r.schemaErrs[m]
		}
	}
	return nil
}

func (r *recordedLevels) execute(filters []*policy.Mquery) ([]*policy.Mquery, []error) {
	r.events = append(r.events, levelEvent{step: "run", filters: filters})
	var matched []*policy.Mquery
	for _, m := range filters {
		if r.matches[m] {
			matched = append(matched, m)
		}
	}
	return matched, nil
}

// The filters are those of filters_v2_hierarchy_test.go: a unix group and a
// windows group, and checks with a filter of their own in them.
func TestFilterLevel_SchemasBeforeEachLevel(t *testing.T) {
	hierarchy := newFilterHierarchy(unixAndWindowsFilters)
	roots := []*policy.Mquery{isUnix, isWindows, checkWithNoGroupRoot}

	t.Run("each level asks for its schemas before it runs", func(t *testing.T) {
		// checkInWindowsGroup would match, but its root does not.
		rec := &recordedLevels{matches: map[*policy.Mquery]bool{
			isUnix: true, checkInUnixGroup: true, checkInBothGroups: true, checkInWindowsGroup: true,
		}}
		level := filterLevel{schemas: rec, execute: rec.execute}

		matched, errs := runRootsThenChildren(hierarchy, level.run)

		assert.Empty(t, errs)
		assert.Equal(t, []levelEvent{
			{step: "schemas", filters: roots},
			{step: "run", filters: roots},
			{step: "schemas", filters: []*policy.Mquery{checkInUnixGroup, checkInBothGroups}},
			{step: "run", filters: []*policy.Mquery{checkInUnixGroup, checkInBothGroups}},
		}, rec.events)
		assert.Equal(t, []*policy.Mquery{isUnix, checkInUnixGroup, checkInBothGroups}, matched)
	})

	t.Run("a child under a root that did not match asks for no schemas", func(t *testing.T) {
		rec := &recordedLevels{matches: map[*policy.Mquery]bool{
			checkInUnixGroup: true, checkInWindowsGroup: true, checkInBothGroups: true,
		}}
		level := filterLevel{schemas: rec, execute: rec.execute}

		matched, errs := runRootsThenChildren(hierarchy, level.run)

		assert.Empty(t, errs)
		assert.Equal(t, []levelEvent{
			{step: "schemas", filters: roots},
			{step: "run", filters: roots},
		}, rec.events)
		assert.Empty(t, matched)
	})

	t.Run("an error of the schemas of the roots stops the run", func(t *testing.T) {
		installErr := errors.New("failed to install the schema of provider 'os'")
		rec := &recordedLevels{
			matches:    map[*policy.Mquery]bool{isUnix: true, checkInUnixGroup: true},
			schemaErrs: map[*policy.Mquery]error{isUnix: installErr},
		}
		level := filterLevel{schemas: rec, execute: rec.execute}

		matched, errs := runRootsThenChildren(hierarchy, level.run)

		assert.Equal(t, []error{installErr}, errs)
		assert.Equal(t, []levelEvent{{step: "schemas", filters: roots}}, rec.events)
		assert.Empty(t, matched)
	})

	t.Run("an error of the schemas of the children stops the children", func(t *testing.T) {
		installErr := errors.New("failed to install the schema of provider 'azure'")
		rec := &recordedLevels{
			matches:    map[*policy.Mquery]bool{isUnix: true, checkInUnixGroup: true},
			schemaErrs: map[*policy.Mquery]error{checkInUnixGroup: installErr},
		}
		level := filterLevel{schemas: rec, execute: rec.execute}

		matched, errs := runRootsThenChildren(hierarchy, level.run)

		assert.Equal(t, []error{installErr}, errs)
		assert.Equal(t, []levelEvent{
			{step: "schemas", filters: roots},
			{step: "run", filters: roots},
			{step: "schemas", filters: []*policy.Mquery{checkInUnixGroup, checkInBothGroups}},
		}, rec.events)
		assert.Equal(t, []*policy.Mquery{isUnix}, matched)
	})
}

// The schema of the Linux mock has the built-in resources and those of the
// os and the network provider. It has no azure resources.
func TestKnownFiltersThatDoNotCompile(t *testing.T) {
	schema := testutils.LinuxMock().Schema()

	compiles := &policy.Mquery{CodeId: "compiles", Mql: `service("sshd").installed`}
	osFieldMissing := &policy.Mquery{CodeId: "os-field-missing", Mql: `service("sshd").thisfielddoesnotexist`}
	builtinFieldMissing := &policy.Mquery{CodeId: "builtin-field-missing", Mql: `asset.thisfielddoesnotexist == 1`}
	azureNotInstalled := &policy.Mquery{CodeId: "azure-not-installed", Mql: `azure.subscription.id != ""`}
	notKnown := &policy.Mquery{CodeId: "not-known", Mql: `thisresourcedoesnotexist.field == 1`}

	filters := []*policy.Mquery{compiles, osFieldMissing, builtinFieldMissing, azureNotInstalled, notKnown}
	providers := map[string]*policy.QueryProviders{
		"compiles":              {Providers: []string{"os"}},
		"os-field-missing":      {Providers: []string{"os"}},
		"builtin-field-missing": {},
		"azure-not-installed":   {Providers: []string{"azure"}},
	}

	// Left out: the filter that compiles, the filter whose provider is not
	// installed, and the filter whose providers are not known.
	assert.Equal(t, []*policy.Mquery{osFieldMissing, builtinFieldMissing},
		knownFiltersThatDoNotCompile(filters, providers, schema))
}
