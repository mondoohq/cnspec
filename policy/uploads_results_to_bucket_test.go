// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLocalServicesUploadsResultsToBucket(t *testing.T) {
	var upstream PolicyResolver
	assert.False(t, (&LocalServices{}).UploadsResultsToBucket(), "no upstream")
	assert.False(t, (&LocalServices{Upstream: &Services{PolicyResolver: upstream}}).UploadsResultsToBucket(),
		"results are sent upstream in StoreResults requests")
	assert.True(t, (&LocalServices{Upstream: &Services{PolicyResolver: &NoStoreResults{}}}).UploadsResultsToBucket(),
		"the SQLite datalake keeps results for the bucket upload")
	assert.False(t, (&LocalServices{Upstream: &Services{PolicyResolver: &NoStoreResults{}}, Incognito: true}).UploadsResultsToBucket(),
		"incognito uploads nothing")
}
