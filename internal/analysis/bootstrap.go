package analysis

import "math/rand"

// bootstrap resamples complete UTC days with replacement. A fixed seed keeps
// reports reproducible. It preserves within-day patterns but not long trends.
func bootstrap(days []Day) []float64 {
	rng := rand.New(rand.NewSource(1))
	ratios := make([]float64, 10000)
	for i := range ratios {
		var scenario Day
		for range windowDays {
			d := days[rng.Intn(len(days))]
			scenario.ErrorSum += d.ErrorSum
			scenario.Samples += d.Samples
		}
		ratios[i] = scenario.ErrorSum / float64(scenario.Samples)
	}
	return ratios
}
