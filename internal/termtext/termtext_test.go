// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package termtext

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	osc52    = "\x1b]52;c;cHduZWQ=\x07"
	csiClear = "\x1b[2J"
	c1CSI    = "\u009b2J"
)

func TestClean(t *testing.T) {
	assert.Equal(t, "a]52;c;cHduZWQ= b\n\tc", Clean("a"+osc52+" b\n\tc"))
	assert.Equal(t, "2J[31m", Clean(c1CSI+"\x1b[31m\x9b\x7f\r"))
	assert.Equal(t, "Größe 網", Clean("Größe 網"))
}

func TestLine(t *testing.T) {
	assert.Equal(t, "web [2J passed", Line("web\n"+csiClear+"\tpassed"))
}

func TestFrame(t *testing.T) {
	styled := "\x1b[1;38;5;6mok\x1b[0m\r\nnext\n\tx"
	assert.Equal(t, styled, Frame(styled), "styles and line breaks stay")
	assert.Equal(t, styled+"]52;c;cHduZWQ=[2J2Jab", Frame(styled+osc52+csiClear+c1CSI+"a\r\x9bb"))
}

func TestVisible(t *testing.T) {
	assert.Equal(t, `run \x1b[2J`, Visible("run "+csiClear))
}
