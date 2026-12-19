package analysis

import (
	"math"
	"testing"
)

func TestIncidentLeavesRollingWindow(t *testing.T) {
	days := make([]Day, 60)
	for i := range days {
		days[i].Samples = SamplesPerDay
	}
	// A 6% error day affects exactly the first window (0.2% error).
	days[0].ErrorSum = 0.06 * SamplesPerDay
	r, err := Evaluate(days, 0.95)
	if err != nil {
		t.Fatal(err)
	}
	r.AddScenarios(Bootstrap(days))
	if r.Windows != 31 || r.Recommended != 99.99 {
		t.Fatalf("unexpected result %+v", r)
	}
	for _, c := range r.Candidates {
		if c.Objective == r.Recommended {
			if c.Attainment != 30.0/31 || math.Abs(c.MeanBurn-20.0/31) > 1e-8 {
				t.Fatal(c)
			}
			// A resampled month avoids the incident with probability (59/60)^30.
			if math.Abs(c.ScenarioPass-math.Pow(59.0/60, 30)) > 0.03 {
				t.Fatal(c)
			}
		}
	}
}

func TestIncompleteDayStopsRecommendation(t *testing.T) {
	days := make([]Day, 60)
	for i := range days {
		days[i].Samples = SamplesPerDay
	}
	days[20].Samples = 0
	if _, err := Evaluate(days, 0.95); err == nil {
		t.Fatal("missing data treated as success")
	}
}
