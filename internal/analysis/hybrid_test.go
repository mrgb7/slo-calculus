package analysis

import (
	"math"
	"testing"
)

func TestWalkForwardAndHybridSelection(t *testing.T) {
	days := make([]Day, 120)
	for i := range days {
		days[i] = Day{Samples: SamplesPerDay, ErrorSum: float64(i/30+1) * 0.0002 * SamplesPerDay}
	}
	calls := 0
	v, err := Validate(days, func(train []Day, ago int) ([]float64, error) {
		calls++
		if len(train) != 30*calls || cap(train) != len(train) || len(train)+ago != 120 {
			t.Fatalf("invalid split %d, %d", len(train), ago)
		}
		last := train[len(train)-1].ErrorSum / SamplesPerDay
		return []float64{last + 0.0001, last + 0.0003}, nil
	})
	if err != nil || calls != 3 || math.Abs(v.ModelCRPS-0.00005) > 1e-12 || math.Abs(v.BaselineCRPS-0.0002) > 1e-12 {
		t.Fatalf("%+v %v", v, err)
	}
	for _, tt := range []struct {
		name       string
		validation Validation
		want       float64
	}{
		{"validated", v, 99.89},
		{"insufficient", Validation{Folds: 2, BaselineCRPS: 1}, 99.922666},
		{"tie", Validation{Folds: 3}, 99.922666},
		{"worse", Validation{Folds: 3, ModelCRPS: 1}, 99.922666},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Evaluate(days, 0.95)
			if err != nil || r.Recommended != 99.922666 {
				t.Fatal(r, err)
			}
			err = r.ApplyForecast([]float64{0.0009, 0.0011}, tt.validation, 0.95)
			if err != nil || r.Recommended != tt.want {
				t.Fatal(r, err)
			}
		})
	}
	r, _ := Evaluate(days, 0.95)
	if err := r.ApplyForecast([]float64{1}, v, 0.95); err == nil || r.Recommended != 0 {
		t.Fatal("must not export a failing objective")
	}
}
