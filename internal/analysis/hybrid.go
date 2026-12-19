package analysis

import (
	"fmt"
	"math"
	"sort"
)

// Predict receives only the training prefix and the number of days between
// its exclusive end and the full history's exclusive end.
type Predict func(training []Day, daysAgo int) ([]float64, error)

type Validation struct {
	Folds                   int
	ModelCRPS, BaselineCRPS float64
}

func (v Validation) FallbackReason() string {
	if v.Folds < 3 {
		return "need 3 holdouts (120 days of history)"
	}
	if v.ModelCRPS+1e-12 >= v.BaselineCRPS {
		return "model did not outperform the previous 30-day error ratio"
	}
	return ""
}

// Validate walks forward through up to six recent non-overlapping months.
// The persistence baseline predicts the previous month's observed ratio.
func Validate(days []Day, predict Predict) (Validation, error) {
	v := Validation{Folds: min(6, len(days)/windowDays-1)}
	if v.Folds < 1 {
		return Validation{}, fmt.Errorf("validation requires at least 60 days")
	}
	for fold := v.Folds; fold > 0; fold-- {
		offset := fold * windowDays
		cut := len(days) - offset
		paths, err := predict(days[:cut:cut], offset)
		if err != nil {
			return Validation{}, fmt.Errorf("validation at %d days ago: %w", offset, err)
		}
		if len(paths) == 0 {
			return Validation{}, fmt.Errorf("empty validation forecast")
		}
		actual := observedRatio(days[cut : cut+windowDays])
		v.ModelCRPS += crps(paths, actual)
		v.BaselineCRPS += math.Abs(observedRatio(days[cut-windowDays:cut]) - actual)
	}
	v.ModelCRPS /= float64(v.Folds)
	v.BaselineCRPS /= float64(v.Folds)
	return v, nil
}

func observedRatio(days []Day) float64 {
	var total Day
	for _, d := range days {
		total.ErrorSum += d.ErrorSum
		total.Samples += d.Samples
	}
	return total.ErrorSum / float64(total.Samples)
}

// Empirical continuous ranked probability score: E|X-y| - E|X-X'|/2.
// Sorting lets us sum pairwise distances without a quadratic loop.
func crps(paths []float64, actual float64) float64 {
	sort.Float64s(paths)
	n := float64(len(paths))
	var score float64
	for i, x := range paths {
		score += math.Abs(x-actual) - (2*float64(i)+1-n)*x/n
	}
	return score / n
}

// ApplyForecast can only tighten eligibility. Candidates are ordered by
// objective and the historical constraints become stricter as objectives rise.
func (r *Result) ApplyForecast(paths []float64, validation Validation, threshold float64) error {
	if len(paths) == 0 {
		return fmt.Errorf("empty forecast")
	}
	r.AddScenarios(paths)
	if validation.FallbackReason() != "" {
		return nil
	}
	historical := r.Recommended
	r.Recommended = 0
	for _, c := range r.Candidates {
		if c.Objective <= historical && c.ScenarioPass >= threshold {
			r.Recommended = c.Objective
		}
	}
	if r.Recommended == 0 {
		return fmt.Errorf("no historically eligible objective meets the %g%% forecast requirement", threshold*100)
	}
	return nil
}
