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
	if r.Windows != 31 || r.Recommended != 99.990783 {
		t.Fatalf("unexpected result %+v", r)
	}
	for _, c := range r.Candidates {
		if c.Objective == r.Recommended {
			if c.Attainment != 30.0/31 || math.Abs(c.MeanBurn-0.002/31/0.00009217) > 1e-8 {
				t.Fatal(c)
			}
			// A resampled month avoids the incident with probability (59/60)^30.
			if math.Abs(c.ScenarioPass-math.Pow(59.0/60, 30)) > 0.03 {
				t.Fatal(c)
			}
		}
	}
}

func TestContinuousTargets(t *testing.T) {
	for _, tt := range []struct{ ratio, want float64 }{
		{0, 99.999999},
		{0.0004, 99.942857},
		{0.0007, 99.9},
		{0.08, 88.571428},
		{0.7, 0},
	} {
		days := make([]Day, 60)
		for i := range days {
			days[i] = Day{Samples: SamplesPerDay, ErrorSum: tt.ratio * SamplesPerDay}
		}
		r, err := Evaluate(days, .95)
		if r.Recommended != tt.want || (err != nil) != (tt.want == 0) {
			t.Errorf("error ratio %g: got %g, %v; want %g", tt.ratio, r.Recommended, err, tt.want)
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
