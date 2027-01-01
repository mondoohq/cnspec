// Copyright Mondoo, Inc. 2024, 2027
// SPDX-License-Identifier: BUSL-1.1

package mqlshell

import (
	"fmt"

	"go.mondoo.com/mql/llx"
)

// Verdict is a query's result read as a policy check.
type Verdict string

const (
	Pass Verdict = "pass"
	Fail Verdict = "fail"
	// Skip is a query with no yes or no in its result: a scan does not count
	// it.
	Skip Verdict = "skip"
	// Errored is a query of which a part could not be read.
	Errored Verdict = "error"
)

// verdictOf reads the results of a query as a scan scores a check
// (policy/executor/internal, the reporting query's score): an error in any
// statement is an error; a score() counts as it is; else every statement that
// is a yes or no must be a yes, and without one the check is skipped.
func verdictOf(bundle *llx.CodeBundle, raw map[string]*llx.RawResult) Verdict {
	v, score := Skip, -1
	for _, sum := range bundle.EntrypointChecksums() {
		r := raw[sum]
		if r == nil || r.Data == nil {
			continue
		}
		if r.Data.Error != nil {
			return Errored
		}
		if r.Data.Value == nil {
			continue
		}
		if s, ok := r.Data.Score(); ok {
			score = s
			continue
		}
		if ok, valid := r.Data.IsSuccess(); valid && !ok {
			v = Fail
		} else if valid && v == Skip {
			v = Pass
		}
	}
	switch {
	case score < 0:
		return v
	case score == 100:
		return Pass
	case score == 0:
		return Fail
	}
	return Verdict(fmt.Sprintf("score %d of 100", score))
}
