// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
)

func TestDefaultsRequest(t *testing.T) {
	domain := &policy.DefaultPoliciesReq{Kind: "network", Platform: "domain", Family: []string{"network"}}
	got := defaultsRequest(domain)
	assert.Equal(t, "host", got.Platform, "a domain asks for the policies of its hosts")
	assert.Equal(t, "network", got.Kind)
	assert.Equal(t, []string{"network"}, got.Family)
	assert.Equal(t, "domain", domain.Platform, "the request it was given is left alone")

	linux := &policy.DefaultPoliciesReq{Kind: "baremetal", Platform: "ubuntu", Version: "24.04"}
	assert.Same(t, linux, defaultsRequest(linux))
}

func TestRegistryError(t *testing.T) {
	none := registryError("vyos 1.4", errors.New("rpc error: code = Unknown desc = cannot find any policy for this search"))
	assert.EqualError(t, none, "the policy registry has no default policies for vyos 1.4")

	down := registryError("ubuntu 24.04", errors.New("dial tcp: lookup registry.api.mondoo.com: no such host"))
	assert.ErrorContains(t, down, "could not reach the policy registry")
}
