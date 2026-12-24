// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package report_conversion

import (
	"go.mondoo.com/cnspec/internal/weburl"
	"go.mondoo.com/mql/providers-sdk/v1/upstream/fex"
)

// NewReference builds a reference from what a report holds where a link is
// expected. Url is set only for an http or https URL; any other value, such as
// free text or a list of links, is kept as the name.
func NewReference(name, link string) *fex.Reference {
	if !weburl.Is(link) {
		return &fex.Reference{Name: link}
	}
	return &fex.Reference{Name: name, Url: link}
}
