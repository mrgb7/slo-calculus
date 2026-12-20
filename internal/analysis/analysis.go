// Package analysis evaluates historical SLOs without network or file access.
package analysis

import (
	"fmt"
	"math"
	"slices"
	"sort"
)

const (
	SamplesPerDay = 24 * 12 // five-minute observations
	windowDays    = 30
	minCoverage   = 0.99
	maxMeanBurn   = 0.70
)

// Day preserves the sample weights when combining days with different coverage.
type Day struct {
	ErrorSum float64 // sum of five-minute error ratios, not error counts
	Samples  int
}

// A Candidate uses percentage points for Objective and fractions for metrics.
type Candidate struct {
	Objective, Attainment, MeanBurn, ScenarioPass float64
}

type Result struct {
	Windows            int
	Candidates         []Candidate
	Recommended        float64
	history, scenarios []float64
	meanError          float64
}

// Evaluate solves for the smallest budget meeting both policy limits.
// ApplyForecast optionally narrows this historical selection after validation.
func Evaluate(days []Day, minimum float64) (Result, error) {
	history, err := rollingErrors(days)
	if err != nil {
		return Result{}, err
	}
	result := Result{Windows: len(history), history: history}
	for _, ratio := range history {
		result.meanError += ratio
	}
	result.meanError /= float64(len(history))
	budget := max(attainmentBudget(history, minimum), result.meanError/maxMeanBurn)
	result.Recommended = objectiveForBudget(budget)
	if result.Recommended == 0 {
		return result, fmt.Errorf("no positive objective meets the attainment and budget requirements")
	}
	result.scoreTarget()
	return result, nil
}

// Use the first passing empirical rank; interpolation could leave too few passes.
func attainmentBudget(ratios []float64, minimum float64) float64 {
	sorted := slices.Clone(ratios)
	sort.Float64s(sorted)
	i := sort.Search(len(sorted), func(i int) bool {
		return float64(i+1)/float64(len(sorted)) >= minimum
	})
	if i == len(sorted) {
		return 1
	}
	return sorted[i]
}

func objectiveForBudget(budget float64) float64 {
	// Round the budget up to millionths of a percentage point, allowing
	// for floating-point noise at exact boundaries. Sloth requires p < 100.
	const scale = 1e6
	units := max(1, math.Ceil(budget*100*scale-1e-7))
	return max(0, 100*scale-units) / scale
}

// Cap records the actual target and its metrics when a policy lowers it.
func (r *Result) Cap(limit float64) {
	if limit < r.Recommended {
		r.Recommended = limit
		if limit > 0 {
			r.scoreTarget()
		}
	}
}

func (r *Result) scoreTarget() {
	budget := (100 - r.Recommended) / 100
	c := Candidate{Objective: r.Recommended, Attainment: passRate(r.history, budget), MeanBurn: r.meanError / budget}
	if len(r.scenarios) > 0 {
		c.ScenarioPass = passRate(r.scenarios, budget)
	}
	r.Candidates = append(r.Candidates, c)
}

// AddScenarios scores future 30-day error ratios without changing the target.
func (r *Result) AddScenarios(ratios []float64) {
	r.scenarios = ratios
	for i := range r.Candidates {
		c := &r.Candidates[i]
		c.ScenarioPass = passRate(ratios, (100-c.Objective)/100)
	}
}

func passRate(ratios []float64, budget float64) float64 {
	passed := 0
	for _, ratio := range ratios {
		if ratio <= budget+1e-12 {
			passed++
		}
	}
	return float64(passed) / float64(len(ratios))
}

// rollingErrors advances one day at a time, retaining only full 30-day windows.
func rollingErrors(days []Day) ([]float64, error) {
	if len(days) < 2*windowDays {
		return nil, fmt.Errorf("at least 60 days required")
	}
	var ratios []float64
	var window Day
	for i, d := range days {
		coverage := float64(d.Samples) / SamplesPerDay
		if coverage < minCoverage {
			return nil, fmt.Errorf("day %d: %.2f%% valid paired samples; need 99%% (check missing series or zero traffic)", i+1, 100*coverage)
		}
		window.ErrorSum += d.ErrorSum
		window.Samples += d.Samples
		if i >= windowDays {
			old := days[i-windowDays]
			window.ErrorSum -= old.ErrorSum
			window.Samples -= old.Samples
		}
		if i+1 >= windowDays {
			ratios = append(ratios, window.ErrorSum/float64(window.Samples))
		}
	}
	return ratios, nil
}
