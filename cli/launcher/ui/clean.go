// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import "go.mondoo.com/cnspec/internal/termtext"

// clean is for text cnspec did not write, before it is styled.
func clean(s string) string { return termtext.Clean(s) }

// visible is for text the user must see exactly, such as a query they approve.
func visible(s string) string { return termtext.Visible(s) }

// safeFrame is the last guard on every frame.
func safeFrame(s string) string { return termtext.Frame(s) }
