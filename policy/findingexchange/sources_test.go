// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package findingexchange

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestObserved(t *testing.T) {
	// Synthetic: the observed/complete rule, one case per clause.
	yara := QuerySources{Sources: map[string]bool{"yara": true}}
	trivy := QuerySources{Sources: map[string]bool{"trivy": true}}
	unreadable := QuerySources{Sources: map[string]bool{"clamav": false}}
	nonLiteral := QuerySources{Sources: map[string]bool{}, NonLiteral: true}

	o := NewObserved()
	o.Query(yara, true, false)                                                      // ran clean: observed
	o.Query(yara, true, false)                                                      // another clean query
	o.Query(trivy, true, false)                                                     // observed...
	o.Query(trivy, true, true)                                                      // ...but another trivy query errored
	o.Query(unreadable, true, false)                                                // ran clean but its findings cannot be read
	o.Query(nonLiteral, true, false)                                                // observes nothing
	o.Query(QuerySources{Sources: map[string]bool{"gitleaks": true}}, false, false) // did not run
	o.Query(QuerySources{Sources: map[string]bool{"semgrep": true}}, true, true)    // only errored
	o.Query(QuerySources{Sources: map[string]bool{"osv": true}}, true, false)
	o.MarkIncomplete("osv") // a finding failed to read

	assert.Equal(t, []SourceState{
		{Source: "clamav", Complete: false},
		{Source: "osv", Complete: false},
		{Source: "trivy", Complete: false},
		{Source: "yara", Complete: true},
	}, o.Sources())
}

func TestObserved_ZeroFindingsIsComplete(t *testing.T) {
	// Synthetic: a query that ran clean and found nothing still records its
	// source, complete: that is how an importer learns the findings are gone.
	o := NewObserved()
	o.Query(QuerySources{Sources: map[string]bool{"yara": true}}, true, false)
	assert.Equal(t, []SourceState{{Source: "yara", Complete: true}}, o.Sources())

	assert.Empty(t, NewObserved().Sources(), "no such query, nothing observed")
}
