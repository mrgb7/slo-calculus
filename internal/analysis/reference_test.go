package analysis

import (
	"math"
	"math/rand"
	"testing"
)

// Build the README example from individual purchase outcomes, then vary
// the overlap without changing either service's marginal failure count.
func TestPurchaseOverlap(t *testing.T) {
	const attempts = 10000
	for overlap := 0; overlap <= 4; overlap++ {
		a, b, any, parent := 0, 0, 0, 0
		for id := 0; id < attempts; id++ {
			payment := id < 4
			stock := id >= 4-overlap && id < 8-overlap
			if payment {
				a++
			}
			if stock {
				b++
			}
			if payment || stock {
				any++
			}
			if payment || stock || id == 9 {
				parent++
			}
		}
		slot := func(n int) []Sample {
			s := make([]Sample, SamplesPerDay)
			s[0] = Sample{Error: float64(n) / attempts, Total: attempts}
			return s
		}
		children := [][]Sample{slot(a), slot(b)}
		// Independent: 9,996 successes per operation, all pairs equally likely.
		for _, test := range []struct {
			union   []Sample
			success float64
		}{
			{nil, 9996 * 9996 / 1e8},
			{slot(any), float64(attempts-8+overlap) / attempts},
		} {
			d, err := JointErrors(children, test.union, slot(parent))
			if err != nil || d[0].Samples != 1 || math.Abs(1-d[0].ErrorSum-test.success) > 1e-14 {
				t.Fatalf("overlap=%d expected success %g: %v %v", overlap, test.success, d, err)
			}
		}
	}
}

// Compare the sorted CRPS optimization with the literal double sum.
func TestCRPSReference(t *testing.T) {
	rng := rand.New(rand.NewSource(47))
	for _, n := range []int{1, 2, 7, 30, 127} {
		paths := make([]float64, n)
		for i := range paths {
			paths[i] = float64(rng.Intn(10)) / 10
		}
		for _, actual := range []float64{0, .37, 1} {
			var absolute, pairwise float64
			for _, x := range paths {
				absolute += math.Abs(x - actual)
				for _, y := range paths {
					pairwise += math.Abs(x - y)
				}
			}
			want := absolute/float64(n) - pairwise/float64(2*n*n)
			if got := crps(paths, actual); math.Abs(got-want) > 1e-12 {
				t.Fatalf("%d paths: got %g want %g", n, got, want)
			}
		}
	}
}

// Recompute every window from raw slots, including variable traffic and
// missing data, instead of using the rolling implementation's day totals.
func TestRollingPolicyReference(t *testing.T) {
	const days = 90
	raw := make([]Sample, days*288)
	for i := range raw {
		if i%288 < 2 {
			continue
		} // exactly 286 valid samples per day
		raw[i] = Sample{Error: .0004, Total: 10000}
		if i/288 == 32 {
			raw[i] = Sample{Error: .02, Total: 10}
		}
	}
	r, err := Evaluate(Daily(raw), .95)
	// All 30 incident windows must fit the budget to reach 95% attainment.
	if err != nil || r.Windows != 61 || r.Recommended != 99.894666 {
		t.Fatal(r, err)
	}
	for _, c := range r.Candidates {
		var passed int
		var consumption float64
		for start := 0; start <= days-30; start++ {
			var sum, count float64
			for _, s := range raw[start*288 : (start+30)*288] {
				if s.Total > 0 {
					sum += s.Error
					count++
				}
			}
			if 100*(1-sum/count) >= c.Objective {
				passed++
			}
			consumption += sum / (count * (1 - c.Objective/100))
		}
		if c.Attainment != float64(passed)/61 || math.Abs(c.MeanBurn-consumption/61) > 1e-8 {
			t.Fatalf("candidate %+v disagrees with direct calculation", c)
		}
	}
	raw[2] = Sample{}
	if _, err := Evaluate(Daily(raw), .95); err == nil {
		t.Fatal("285 valid samples must fail coverage")
	}
}
