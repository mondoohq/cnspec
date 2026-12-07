// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/mql/providers-sdk/v1/testutils"
)

// The schema of the Linux mock has the built-in resources and the resources
// of the os and the network provider.
func TestAssetFilterProviders(t *testing.T) {
	schema := testutils.LinuxMock().Schema()

	t.Run("a filter that reads only the asset resource has the provider of that resource", func(t *testing.T) {
		filters := []*Mquery{{CodeId: "is-debian", Mql: `asset.platform == "debian"`}}

		assert.Equal(t, map[string]*QueryProviders{"is-debian": {Providers: []string{"core"}}}, AssetFilterProviders(filters, schema))
	})

	t.Run("a filter that creates a resource of a provider", func(t *testing.T) {
		filters := []*Mquery{{CodeId: "has-sshd", Mql: `service("sshd").installed`}}

		assert.Equal(t, map[string]*QueryProviders{"has-sshd": {Providers: []string{"os"}}}, AssetFilterProviders(filters, schema))
	})

	t.Run("a filter that reads the asset resource and a resource of another provider", func(t *testing.T) {
		filters := []*Mquery{{CodeId: "unix-with-sshd", Mql: `asset.family.contains("unix") && service("sshd").installed`}}

		assert.Equal(t, map[string]*QueryProviders{"unix-with-sshd": {Providers: []string{"core", "os"}}}, AssetFilterProviders(filters, schema))
	})

	t.Run("a filter that reads two providers has both, sorted", func(t *testing.T) {
		filters := []*Mquery{{CodeId: "sshd-and-dns", Mql: `service("sshd").installed && dns("mondoo.com").mx != empty`}}

		assert.Equal(t, map[string]*QueryProviders{"sshd-and-dns": {Providers: []string{"network", "os"}}}, AssetFilterProviders(filters, schema))
	})

	t.Run("a filter that reads a resource only inside a block", func(t *testing.T) {
		filters := []*Mquery{{CodeId: "has-root", Mql: `users.where(name == "root") != empty`}}

		assert.Equal(t, map[string]*QueryProviders{"has-root": {Providers: []string{"os"}}}, AssetFilterProviders(filters, schema))
	})

	// The core provider has the asset resource. The os provider adds the
	// field purl.
	t.Run("a field that a provider adds to a resource of another provider", func(t *testing.T) {
		filters := []*Mquery{{CodeId: "has-purl", Mql: `asset.purl != empty`}}

		assert.Equal(t, map[string]*QueryProviders{"has-purl": {Providers: []string{"core", "os"}}}, AssetFilterProviders(filters, schema))
	})

	t.Run("a filter that does not compile has no entry", func(t *testing.T) {
		filters := []*Mquery{
			{CodeId: "unknown-resource", Mql: `thisresourcedoesnotexist.field == 1`},
			{CodeId: "is-debian", Mql: `asset.platform == "debian"`},
		}

		assert.Equal(t, map[string]*QueryProviders{"is-debian": {Providers: []string{"core"}}}, AssetFilterProviders(filters, schema))
	})

	t.Run("no filters", func(t *testing.T) {
		assert.Equal(t, map[string]*QueryProviders{}, AssetFilterProviders(nil, schema))
	})
}
