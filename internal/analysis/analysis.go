// Package analysis evaluates historical SLOs without network or file access.
package analysis

import "fmt"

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
	Windows     int
	Candidates  []Candidate
	Recommended float64
}

// Evaluate chooses the highest standard objective meeting both policy limits.
// ApplyForecast optionally narrows this historical selection after validation.
func Evaluate(days []Day, minimum float64) (Result, error) {
	history, err := rollingErrors(days)
	if err != nil {
		return Result{}, err
	}
	result := Result{Windows: len(history)}
	for _, objective := range []float64{90, 95, 99, 99.5, 99.9, 99.95, 99.99, 99.999} {
		budget := (100 - objective) / 100
		candidate := Candidate{Objective: objective, Attainment: passRate(history, budget)}
		for _, ratio := range history {
			candidate.MeanBurn += ratio / budget
		}
		candidate.MeanBurn /= float64(len(history))
		result.Candidates = append(result.Candidates, candidate)
		if candidate.Attainment >= minimum && candidate.MeanBurn <= maxMeanBurn+1e-12 {
			result.Recommended = objective
		}
	}
	if result.Recommended == 0 {
		return result, fmt.Errorf("no candidate meets the attainment and budget requirements")
	}
	return result, nil
}

// AddScenarios scores future 30-day error ratios without changing the target.
func (r *Result) AddScenarios(ratios []float64) {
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
