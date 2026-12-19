package prophet

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/mrgb7/slo-calculus/internal/analysis"
)

func TestForecastExtrapolatesRisingErrors(t *testing.T) {
	if os.Getenv("TEST_PROPHET") == "" {
		t.Skip("set TEST_PROPHET=1 to run the Python model")
	}
	days := make([]analysis.Day, 60)
	for i := range days {
		ratio := 0.001 + float64(i)*0.0001
		days[i] = analysis.Day{Samples: analysis.SamplesPerDay, ErrorSum: ratio * analysis.SamplesPerDay}
	}
	paths, err := Forecast(context.Background(), days, time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	var sum float64
	for _, ratio := range paths {
		sum += ratio
	}
	// Days 60–89 average 0.00845, above every observed error ratio.
	if mean := sum / float64(len(paths)); mean < 0.008 || mean > 0.009 {
		t.Fatalf("unexpected projected trend: %g", mean)
	}
}
