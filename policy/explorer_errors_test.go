// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package policy_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mondoo.com/cnspec/policy"
)

func TestIsNotApplicable(t *testing.T) {
	none := policy.NewAssetMatchError("//assets/x", "policies", "no-matching-policy", nil, nil)
	assert.True(t, policy.IsNotApplicable(none), "no filter of the asset matched")
	assert.True(t, policy.IsNotApplicable(fmt.Errorf("ResolveAndUpdateJobs (after 1 attempt(s)): %w", none)), "wrapped by the retry")

	// The asset has filters, but no policy supports them: a mismatch to fix,
	// not an asset nothing applies to.
	mismatch := policy.NewAssetMatchError("//assets/x", "policies", "no-matching-policy",
		[]*policy.Mquery{{Mql: "asset.platform == 'host'"}}, &policy.Filters{})
	assert.False(t, policy.IsNotApplicable(mismatch))

	assert.False(t, policy.IsNotApplicable(errors.New("connection refused")))
	assert.False(t, policy.IsNotApplicable(nil))
}

func TestIsNotApplicableMessage(t *testing.T) {
	none := policy.NewAssetMatchError("//assets/x", "policies", "no-matching-policy", nil, nil)
	assert.True(t, policy.IsNotApplicableMessage(none.Error()))
	assert.True(t, policy.IsNotApplicableMessage(fmt.Errorf("ResolveAndUpdateJobs (after 1 attempt(s)): %w", none).Error()), "wrapped by the retry")

	hint := "asset doesn't support any policies\nWe could not find a policy that matches your asset.\nEnable policies at: "
	assert.True(t, policy.IsNotApplicableMessage(hint+"https://console.example.com/x\n"), "as a report of errors explains it")
	assert.True(t, policy.IsNotApplicableMessage(strings.TrimSpace(hint)), "an asset without a link")

	assert.False(t, policy.IsNotApplicableMessage(hint+"x\nconnection refused"))
	assert.False(t, policy.IsNotApplicableMessage("could not connect: "+hint))
	assert.False(t, policy.IsNotApplicableMessage("could not connect: the host says: asset doesn't support any policies"))
	assert.False(t, policy.IsNotApplicableMessage("could not connect: "+none.Error()))
	assert.False(t, policy.IsNotApplicableMessage(none.Error()+": connection refused"))
	assert.False(t, policy.IsNotApplicableMessage(""))
}
