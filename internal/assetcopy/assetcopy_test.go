// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package assetcopy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/mql/providers-sdk/v1/inventory"
	"go.mondoo.com/mql/providers-sdk/v1/vault"
	"google.golang.org/protobuf/proto"
)

func connected(name string) *inventory.Asset {
	return &inventory.Asset{
		Name: name,
		Connections: []*inventory.Config{{
			Type: "ssh", Host: name,
			Credentials: []*vault.Credential{{Type: vault.CredentialType_password, User: "me", Secret: []byte("s3cret")}},
		}},
	}
}

func TestWithoutCredentials(t *testing.T) {
	asset := connected("a")
	asset.RelatedAssets = []*inventory.Asset{connected("b")}
	asset.RelatedAssets[0].RelatedAssets = []*inventory.Asset{connected("c")}
	asset.Relationships = []*inventory.AssetRelationship{{Asset: connected("d")}}
	before := proto.Clone(asset)

	got := WithoutCredentials(asset)
	assert.True(t, proto.Equal(before, asset), "the asset that is given stays as it was")

	assert.Equal(t, "a", got.Connections[0].Host)
	for _, a := range []*inventory.Asset{got, got.RelatedAssets[0], got.RelatedAssets[0].RelatedAssets[0], got.Relationships[0].Asset} {
		assert.Len(t, a.Connections, 1, a.Name)
		assert.Empty(t, a.Connections[0].Credentials, a.Name)
	}
}

func TestWithoutCredentials_RelatedAssetOnly(t *testing.T) {
	got := WithoutCredentials(&inventory.Asset{RelatedAssets: []*inventory.Asset{connected("b")}})
	assert.Empty(t, got.RelatedAssets[0].Connections[0].Credentials)
	assert.Nil(t, WithoutCredentials(nil))
}
