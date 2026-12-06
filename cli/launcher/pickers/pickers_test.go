// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package pickers

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValues(t *testing.T) {
	home, err := filepath.Abs(filepath.Join("testdata", "home"))
	assert.NoError(t, err)
	vars := map[string]string{}
	e := Env{Home: home, Getenv: func(k string) string { return vars[k] }}

	assert.Equal(t, []string{"jump", "web-1", "build.example.com"}, e.Values("ssh.host"))
	assert.Equal(t, []string{"default", "prod", "staging"}, e.Values("aws.profile"))
	assert.Equal(t, []string{"prod", "dev"}, e.Values("k8s.context"))
	assert.Equal(t, []string{"colima", "default", "remote"}, e.Values("docker.context"))
	assert.Equal(t, []string{"example-staging", "example-dev"}, e.Values("gcp.project"))
	assert.Nil(t, e.Values("unknown"))

	vars["KUBECONFIG"] = filepath.Join(home, "missing")
	assert.Empty(t, e.Values("k8s.context"))
	assert.Empty(t, Env{Home: t.TempDir(), Getenv: e.Getenv}.Values("ssh.host"))
}
