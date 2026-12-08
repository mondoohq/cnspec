// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package upload

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

// Synthetic: remote forms git and the three hosting services use.
func TestRepositoryTarget(t *testing.T) {
	cases := map[string][3]string{ // remote -> host, owner, repository
		"https://github.com/acme/app":                {"github.com", "acme", "app"},
		"https://github.com/acme/app.git":            {"github.com", "acme", "app"},
		"git@github.com:acme/app.git":                {"github.com", "acme", "app"},
		"ssh://git@GitLab.com/group/sub/project.git": {"gitlab.com", "group/sub", "project"},
		"https://dev.azure.com/org/proj/_git/repo":   {"dev.azure.com", "org/proj", "repo"},
		"https://git.example.com/team/service/":      {"git.example.com", "team", "service"},
	}
	for remote, want := range cases {
		t.Run(remote, func(t *testing.T) {
			c, err := RepositoryTarget(remote)
			require.NoError(t, err)
			assert.Equal(t, want[0], c.GetIdentifiers()["host"])
			assert.Equal(t, want[1], c.GetIdentifiers()["owner"])
			assert.Equal(t, want[2], c.GetIdentifiers()["repository"])
		})
	}

	for _, bad := range []string{
		"", "acme/app", "https://github.com/app", "https://github.com/a/b/c",
		"https://dev.azure.com/org/repo", "git@github.com:", "https:///acme/app",
	} {
		t.Run("rejects "+bad, func(t *testing.T) {
			_, err := RepositoryTarget(bad)
			assert.Error(t, err)
		})
	}
}

func TestFindingsUploadRequestCarriesTheTarget(t *testing.T) {
	target := &fex.Component{Id: "acme/app"}
	req := findingsUploadRequest(Opts{Target: target}, nil, "semgrep", testSpace)
	assert.Same(t, target, req.GetTarget())

	req = findingsUploadRequest(Opts{TargetAssetMrn: "//assets.api.mondoo.app/spaces/test/assets/a1"}, nil, "semgrep", testSpace)
	assert.Equal(t, "//assets.api.mondoo.app/spaces/test/assets/a1", req.GetTargetAssetMrn())

	req = reportUploadRequest(Opts{Target: target}, "nessus", []byte("x"), "", testSpace)
	assert.Same(t, target, req.GetTarget(), "a report upload carries the target too")
}
