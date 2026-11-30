// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cmd

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/upload"
)

func TestPlatformOnlyFormats(t *testing.T) {
	// A format both sides convert is converted locally, so it is listed once,
	// under cnspec.
	got := platformOnlyFormats([]string{"sarif", "zap"}, []string{"nessus", "sarif", "zap", "gitleaks"})
	assert.Equal(t, []string{"nessus", "gitleaks"}, got)
	assert.Empty(t, platformOnlyFormats([]string{"sarif"}, nil))
}

func TestSetUploadTarget(t *testing.T) {
	newCmd := func(args ...string) *cobra.Command {
		c := &cobra.Command{}
		c.Flags().String("repo", "", "")
		c.Flags().String("asset-mrn", "", "")
		_ = c.Flags().Parse(args)
		return c
	}

	var opts upload.Opts
	assert.NoError(t, setUploadTarget(newCmd("--repo", "git@github.com:acme/app.git"), &opts))
	assert.Equal(t, "app", opts.Target.GetIdentifiers()["repository"])
	assert.Empty(t, opts.TargetAssetMrn)

	opts = upload.Opts{}
	assert.NoError(t, setUploadTarget(newCmd("--asset-mrn", "//assets.api.mondoo.app/spaces/s1/assets/a1"), &opts))
	assert.Equal(t, "//assets.api.mondoo.app/spaces/s1/assets/a1", opts.TargetAssetMrn)
	assert.Nil(t, opts.Target)

	assert.Error(t, setUploadTarget(newCmd("--repo", "not-a-remote"), &upload.Opts{}))
	assert.Error(t, setUploadTarget(newCmd("--asset-mrn", "acme/app"), &upload.Opts{}))

	opts = upload.Opts{}
	assert.NoError(t, setUploadTarget(newCmd(), &opts), "no target is fine")
	assert.Nil(t, opts.Target)
}
