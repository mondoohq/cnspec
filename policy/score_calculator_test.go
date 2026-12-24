// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package policy

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scoreTest struct {
	in      []*Score
	impacts []*Impact
	out     *Score
}

func testScoring(t *testing.T, init func() ScoreCalculator, tests []scoreTest) {
	for i := range tests {
		test := tests[i]
		t.Run("idx"+strconv.Itoa(i), func(t *testing.T) {
			calc := init()
			for j := range test.in {
				if test.impacts != nil {
					calc.Add(test.in[j], test.impacts[j])
				} else {
					calc.Add(test.in[j], nil)
				}
			}
			res := calc.Calculate()

			assert.Equal(t, int(test.out.DataCompletion), int(res.DataCompletion), "data completion")
			assert.Equal(t, int(test.out.ScoreCompletion), int(res.ScoreCompletion), "score completion")
			assert.Equal(t, int(test.out.Value), int(res.Value), "value")
			assert.Equal(t, int(test.out.Weight), int(res.Weight), "weight")
			assert.Equal(t, test.out.Type, res.Type)
		})
	}
}

func TestEmptyScore(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := averageScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in:  []*Score{},
			out: &Score{ScoreCompletion: 100, DataCompletion: 100, Type: ScoreType_Unscored},
		},
	})
}

func TestAverageScores(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := averageScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in:  []*Score{},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, Type: ScoreType_Unscored},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 0, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 20, ScoreCompletion: 20, DataCompletion: 50, DataTotal: 2, Weight: 2, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Disabled},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_OutOfScope},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				nil, nil, nil, nil, nil, {Action: Action_IGNORE},
			},
			out: &Score{Value: 60, ScoreCompletion: 40, DataCompletion: 59, DataTotal: 10, Weight: 6, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
			},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 0, Type: ScoreType_Unscored},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
			},
			out: &Score{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
				{ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Error},
			},
			out: &Score{ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Type: ScoreType_Error},
		},
	})
}

func TestWeightedScores(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := weightedScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in:  []*Score{},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, Type: ScoreType_Unscored},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 0, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 20, ScoreCompletion: 20, DataCompletion: 50, DataTotal: 2, Weight: 2, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Disabled},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_OutOfScope},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				nil, nil, nil, nil, nil, {Action: Action_IGNORE},
			},
			out: &Score{Value: 68, ScoreCompletion: 40, DataCompletion: 59, Weight: 6, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
			},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 0, Type: ScoreType_Unscored},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
			},
			out: &Score{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
				{ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Error},
			},
			out: &Score{ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Type: ScoreType_Error},
		},
		{
			// zero-weight result must not divide by zero
			in: []*Score{
				{Value: 50, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 0, Type: ScoreType_Result},
			},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 0, Type: ScoreType_Result},
		},
	})
}

func TestWorstScores(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := worstScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in:  []*Score{},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, Type: ScoreType_Unscored},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 0, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 20, ScoreCompletion: 20, DataCompletion: 50, DataTotal: 2, Weight: 2, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Disabled},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_OutOfScope},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				nil, nil, nil, nil, nil, {Action: Action_IGNORE},
			},
			out: &Score{Value: 20, ScoreCompletion: 40, DataCompletion: 59, Weight: 6, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
			},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 0, Type: ScoreType_Unscored},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
			},
			out: &Score{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Unscored},
				{ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Error},
			},
			out: &Score{ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Type: ScoreType_Error},
		},
	})
}

func TestBandedScores(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := bandedScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in: []*Score{
				// 2 critical checks (1ok, 1not)
				{Value: 0, ScoreCompletion: 100, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
				// 8 low checks (ok)
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 8, Type: ScoreType_Result},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Disabled},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_OutOfScope},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				// 2 critical checks
				{Value: &ImpactValue{Value: 100}},
				{Value: &ImpactValue{Value: 100}},
				// 8 low checks
				{Value: &ImpactValue{Value: 20}},
				{Value: &ImpactValue{Value: 100}},
				{Value: &ImpactValue{Value: 100}},
				{Action: Action_IGNORE},
			},
			out: &Score{Value: 25, ScoreCompletion: 100, DataCompletion: 66, Weight: 10, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				// 10 critical checks (9ok, 1not)
				{Value: 0, ScoreCompletion: 100, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 9, Type: ScoreType_Result},
				// 10 high checks (ok)
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 10, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				// 10 critical checks
				{Value: &ImpactValue{Value: 100}},
				{Value: &ImpactValue{Value: 100}},
				// 10 high checks
				{Value: &ImpactValue{Value: 80}},
			},
			out: &Score{Value: 45, ScoreCompletion: 100, DataCompletion: 66, Weight: 20, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				// 10 critical checks (9ok, 1not)
				{Value: 100, ScoreCompletion: 100, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 9, Type: ScoreType_Result},
				// 10 high checks (ok)
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 10, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				// 10 critical checks
				{Value: &ImpactValue{Value: 100}},
				{Value: &ImpactValue{Value: 100}},
				// 10 high checks
				{Value: &ImpactValue{Value: 80}},
			},
			out: &Score{Value: 100, ScoreCompletion: 100, DataCompletion: 66, Weight: 20, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				// 10 critical checks (9ok, 1not)
				{Value: 0, ScoreCompletion: 100, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 9, Type: ScoreType_Result},
				// 10 high checks (nok)
				{Value: 0, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 10, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				// 10 critical checks
				{Value: &ImpactValue{Value: 100}},
				{Value: &ImpactValue{Value: 100}},
				// 10 high checks
				{Value: &ImpactValue{Value: 80}},
			},
			out: &Score{Value: 9, ScoreCompletion: 100, DataCompletion: 66, Weight: 20, Type: ScoreType_Result},
		},
		{
			in: []*Score{
				// 10 critical checks (9ok, 1not)
				{Value: 0, ScoreCompletion: 100, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 9, Type: ScoreType_Result},
				// 10 high checks (ok)
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 10, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				// 10 critical checks
				{Value: &ImpactValue{Value: 100}},
				{Value: nil},
				// 10 high checks
				{Value: &ImpactValue{Value: 80}},
			},
			out: &Score{Value: 45, ScoreCompletion: 100, DataCompletion: 66, Weight: 20, Type: ScoreType_Result},
		},
	})
}

func TestDecayedScores(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := decayedScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in: []*Score{
				// 2 critical checks (1ok, 1not)
				{Value: 0, ScoreCompletion: 100, DataCompletion: 80, DataTotal: 5, Weight: 1, Type: ScoreType_Result},
				{Value: 100, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
				// 8 low checks (ok)
				{Value: 100, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 8, Type: ScoreType_Result},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Disabled},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_OutOfScope},
				{Value: 30, ScoreCompletion: 100, DataCompletion: 33, DataTotal: 3, Weight: 3, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				// 2 critical checks
				{Value: &ImpactValue{Value: 100}},
				{Value: &ImpactValue{Value: 100}},
				// 8 low checks
				{Value: &ImpactValue{Value: 20}},
				{Value: &ImpactValue{Value: 100}},
				{Value: &ImpactValue{Value: 100}},
				{Action: Action_IGNORE},
			},
			out: &Score{Value: 61, ScoreCompletion: 100, DataCompletion: 66, Weight: 10, Type: ScoreType_Result},
		},
		{
			// zero-weight result must not divide by zero
			in: []*Score{
				{Value: 50, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 0, Type: ScoreType_Result},
			},
			impacts: []*Impact{
				{Value: &ImpactValue{Value: 100}},
			},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 0, Type: ScoreType_Result},
		},
		{
			// an edge without an impact must not panic; it counts as full weight,
			// the same as an impact that carries no value
			in: []*Score{
				{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
			},
			out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
		},
	})
}

// TestBandedScores_UsesImpactValueForBand pins the property the banded
// calculator exists for: a single failing check has to land in the band its
// impact declares. Passing no impact at all leaves it critical.
func TestBandedScores_UsesImpactValueForBand(t *testing.T) {
	failingCheck := func(impact int32) scoreTest {
		return scoreTest{
			in: []*Score{
				{Value: uint32(100 - impact), ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result},
			},
			impacts: []*Impact{{Value: &ImpactValue{Value: impact}}},
		}
	}

	crit := failingCheck(100)
	crit.out = &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Result}

	high := failingCheck(80)
	high.out = &Score{Value: 10, ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Result}

	mid := failingCheck(60)
	mid.out = &Score{Value: 30, ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Result}

	low := failingCheck(20)
	low.out = &Score{Value: 60, ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Result}

	// No impact on the edge: nothing to band with, so it stays critical.
	noImpact := scoreTest{
		in:  []*Score{{Value: 40, ScoreCompletion: 100, DataCompletion: 100, DataTotal: 1, Weight: 1, Type: ScoreType_Result}},
		out: &Score{Value: 0, ScoreCompletion: 100, DataCompletion: 100, Weight: 1, Type: ScoreType_Result},
	}

	testScoring(t, func() ScoreCalculator {
		res := bandedScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{crit, high, mid, low, noImpact})
}

func TestDataOnly(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := averageScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in: []*Score{
				{DataCompletion: 80, DataTotal: 5, Type: ScoreType_Unscored},
				{DataCompletion: 40, DataTotal: 5, Type: ScoreType_Unscored},
			},
			out: &Score{ScoreCompletion: 100, DataCompletion: 60, DataTotal: 10, Type: ScoreType_Unscored},
		},
	})
}

func TestDataScoreMix(t *testing.T) {
	testScoring(t, func() ScoreCalculator {
		res := weightedScoreCalculator{}
		res.Init()
		return &res
	}, []scoreTest{
		{
			in: []*Score{
				{DataCompletion: 80, DataTotal: 5, Type: ScoreType_Unscored},
				{Value: 20, ScoreCompletion: 40, Weight: 2, Type: ScoreType_Result},
				{Value: 60, ScoreCompletion: 80, Weight: 2, Type: ScoreType_Result},
			},
			out: &Score{Value: 40, ScoreCompletion: 60, Weight: 4, DataCompletion: 80, DataTotal: 10, Type: ScoreType_Result},
		},
	})
}

func TestImpact(t *testing.T) {
	t.Run("with impact 0", func(t *testing.T) {
		calc := &worstScoreCalculator{}
		calc.Init()

		AddSpecdScore(calc, &Score{
			Type:            ScoreType_Result,
			Value:           90,
			ScoreCompletion: 100,
			Weight:          1,
		}, true, nil)

		AddSpecdScore(calc, &Score{
			Type:            ScoreType_Result,
			Value:           0,
			ScoreCompletion: 100,
			Weight:          1,
		}, true, &Impact{
			Value: &ImpactValue{},
		})

		s := calc.Calculate()
		require.EqualValues(t, 90, int(s.Value))
	})

	t.Run("does not modify success", func(t *testing.T) {
		calc := &worstScoreCalculator{}
		calc.Init()

		AddSpecdScore(calc, &Score{
			Type:            ScoreType_Result,
			Value:           100,
			ScoreCompletion: 100,
			Weight:          1,
		}, true, &Impact{
			Value:  &ImpactValue{Value: 20},
			Weight: 1,
		})

		s := calc.Calculate()
		require.EqualValues(t, 100, int(s.Value))
	})

	t.Run("severity is treated as a floor", func(t *testing.T) {
		calc := &worstScoreCalculator{}
		calc.Init()

		AddSpecdScore(calc, &Score{
			Type:            ScoreType_Result,
			Value:           60,
			ScoreCompletion: 100,
			Weight:          1,
		}, true, &Impact{
			Value:  &ImpactValue{Value: 20},
			Weight: 1,
		})

		s := calc.Calculate()
		require.EqualValues(t, 80, int(s.Value))
	})
}

func addMultipleScores(impact uint32, failed int, passed int, calculator ScoreCalculator) {
	for range failed {
		calculator.Add(&Score{
			Value:           100 - impact,
			ScoreCompletion: 100,
			DataCompletion:  100,
			DataTotal:       1,
			Weight:          1,
			Type:            ScoreType_Result,
		}, &Impact{
			Value: &ImpactValue{
				Value: int32(impact),
			},
		})
	}
	for range passed {
		calculator.Add(&Score{
			Value:           100,
			ScoreCompletion: 100,
			DataCompletion:  100,
			DataTotal:       1,
			Weight:          1,
			Type:            ScoreType_Result,
		}, &Impact{
			Value: &ImpactValue{
				Value: int32(impact),
			},
		})
	}
}

func addTestResults(critFail, critPass, highFail, highPass, midFail, midPass, lowFail, lowPass int, calculator ScoreCalculator) {
	addMultipleScores(100, critFail, critPass, calculator)
	addMultipleScores(80, highFail, highPass, calculator)
	addMultipleScores(55, midFail, midPass, calculator)
	addMultipleScores(20, lowFail, lowPass, calculator)
}

func testEachScoreCalculator(critFail, critCnt, highFail, highCnt, midFail, midCnt, lowFail, lowCnt int, t *testing.T) []*Score {
	require.LessOrEqual(t, critFail, critCnt)
	require.LessOrEqual(t, highFail, highCnt)
	require.LessOrEqual(t, midFail, midCnt)
	require.LessOrEqual(t, lowFail, lowCnt)

	fmt.Printf("Results: %d/%d CRIT   %d/%d HIGH   %d/%d MID   %d/%d LOW   %d/%d Total\n",
		critFail, critCnt,
		highFail, highCnt,
		midFail, midCnt,
		lowFail, lowCnt,
		critFail+highFail+midFail+lowFail, critCnt+highCnt+midCnt+lowCnt,
	)
	calculators := []ScoreCalculator{
		&averageScoreCalculator{},
		&bandedScoreCalculator{},
		&decayedScoreCalculator{},
		&worstScoreCalculator{},
	}

	var results []*Score
	for i := range calculators {
		calculator := calculators[i]
		calculator.Init()

		addTestResults(critFail, critCnt-critFail, highFail, highCnt-highFail, midFail, midCnt-midFail, lowFail, lowCnt-lowFail, calculator)

		score := calculator.Calculate()
		results = append(results, score)
		require.NotNil(t, score)
		fmt.Printf("    %20s: %3d  (%s)\n", calculator.String(), score.Value, score.Rating().Text())
	}
	fmt.Println("")

	return results
}

func TestCalculatorBehavior_Banded(t *testing.T) {
	var res []*Score
	t.Run("critical band", func(t *testing.T) {
		res = testEachScoreCalculator(1, 10, 0, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 45, int(res[1].Value))
		res = testEachScoreCalculator(5, 10, 0, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 25, int(res[1].Value))
		res = testEachScoreCalculator(10, 10, 0, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 0, int(res[1].Value))
	})
	t.Run("critical band with high band variation", func(t *testing.T) {
		res = testEachScoreCalculator(1, 10, 1, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 41, int(res[1].Value))
		res = testEachScoreCalculator(1, 10, 5, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 27, int(res[1].Value))
		res = testEachScoreCalculator(1, 10, 10, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 9, int(res[1].Value))
	})
	t.Run("high band", func(t *testing.T) {
		res = testEachScoreCalculator(0, 10, 1, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 55, int(res[1].Value))
		res = testEachScoreCalculator(0, 10, 5, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 35, int(res[1].Value))
		res = testEachScoreCalculator(0, 10, 10, 10, 0, 10, 0, 10, t)
		assert.Equal(t, 10, int(res[1].Value))
	})
}

// This is a toolchain that can be used to see what the scoring mechanism would produce under different scenarios
func TestScoreMechanisms(t *testing.T) {
	testEachScoreCalculator(1, 2, 1, 2, 2, 3, 1, 3, t)

	testEachScoreCalculator(5, 10, 10, 15, 2, 30, 1, 45, t)

	testEachScoreCalculator(5, 10, 5, 15, 2, 30, 1, 45, t)

	testEachScoreCalculator(2, 10, 4, 15, 2, 30, 1, 45, t)

	testEachScoreCalculator(1, 10, 4, 15, 2, 30, 1, 45, t)

	testEachScoreCalculator(10, 10, 4, 15, 2, 30, 1, 45, t)

	testEachScoreCalculator(0, 1, 1, 9, 0, 23, 0, 0, t)

	testEachScoreCalculator(0, 1, 3, 9, 0, 23, 0, 0, t)

	testEachScoreCalculator(0, 2, 1, 2, 2, 3, 1, 3, t)

	// t.FailNow()
}

// With the option that counts errors as failures, an errored check lowers the
// score like a failed check of the same impact.
func TestErrorsAsFailuresCountLikeFailedChecks(t *testing.T) {
	impact := &Impact{Value: &ImpactValue{Value: 100}}
	for _, system := range []ScoringSystem{ScoringSystem_AVERAGE, ScoringSystem_WEIGHTED, ScoringSystem_WORST, ScoringSystem_BANDED, ScoringSystem_DECAYED} {
		score := func(scoreType uint32, errImpact *Impact) *Score {
			calc, err := NewScoreCalculator(system, WithScoreCalculatorFeatureFlagFailErrors())
			require.NoError(t, err)
			calc.Add(&Score{Type: scoreType, Value: 0, ScoreCompletion: 100, Weight: 1}, errImpact)
			calc.Add(&Score{Type: ScoreType_Result, Value: 100, ScoreCompletion: 100, Weight: 1}, impact)
			return calc.Calculate()
		}
		failed := score(ScoreType_Result, impact)
		require.Less(t, failed.Value, uint32(100))
		assert.Equal(t, failed, score(ScoreType_Error, impact), system)
		assert.EqualValues(t, 100, score(ScoreType_Error, &Impact{Action: Action_IGNORE}).Value, "%s: an ignored check does not count", system)
	}
}
