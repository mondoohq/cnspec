// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/mql"
	"go.mondoo.com/mql/mqlc"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// The providers of an execution query are derived from its code. They are in
// no checksum: the same jobs with and without them have the same checksums,
// so a resolved policy that was stored before the field existed is still
// found by its checksums.
func TestExecutionQueryProviders_AreNotInTheChecksums(t *testing.T) {
	withProviders := &ExecutionJob{Queries: map[string]*ExecutionQuery{
		"code-id-a": {Checksum: "checksum-a", Providers: []string{"os"}},
		"code-id-b": {Checksum: "checksum-b", Providers: []string{"core", "network"}},
	}}
	withoutProviders := &ExecutionJob{Queries: map[string]*ExecutionQuery{
		"code-id-a": {Checksum: "checksum-a"},
		"code-id-b": {Checksum: "checksum-b"},
	}}
	collectorWith := &CollectorJob{ReportingJobs: map[string]*ReportingJob{"uuid": {Checksum: "job"}}}
	collectorWithout := &CollectorJob{ReportingJobs: map[string]*ReportingJob{"uuid": {Checksum: "job"}}}

	refreshChecksums(withProviders, collectorWith)
	refreshChecksums(withoutProviders, collectorWithout)

	assert.NotEmpty(t, withProviders.Checksum)
	assert.Equal(t, withoutProviders.Checksum, withProviders.Checksum)
	assert.Equal(t, collectorWithout.Checksum, collectorWith.Checksum)
}

// The stand-in of a query that does not compile reads no resource.
func TestUncompilableExecutionQuery_NamesNoProviders(t *testing.T) {
	query := &Mquery{Mql: "does-not-compile", CodeId: "code-id", Checksum: "checksum"}
	collectorJob := &CollectorJob{Datapoints: map[string]*DataQueryInfo{}}

	conf := mqlc.NewConfig(testutils.LinuxMock().Schema(), mql.DefaultFeatures)

	executionQuery, err := uncompilableExecutionQuery(query, query.CodeId, assert.AnError, collectorJob, conf)
	assert.NoError(t, err)
	assert.Empty(t, executionQuery.Providers)
	assert.Equal(t, assert.AnError.Error(), executionQuery.CompileError)
}
