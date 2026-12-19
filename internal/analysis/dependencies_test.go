package analysis

import (
	"math"
	"testing"
)

func TestJointAlignmentAndOverlap(t *testing.T) {
	a, b, u := make([]Sample, SamplesPerDay), make([]Sample, SamplesPerDay), make([]Sample, SamplesPerDay)
	a[0], b[0], u[0] = Sample{.2, 100}, Sample{.3, 100}, Sample{.35, 100}
	a[1], b[1], u[1] = Sample{.1, 100}, Sample{.1, 100}, Sample{.1, 100}
	a[2], b[3] = Sample{1, 100}, Sample{1, 100}
	children := [][]Sample{a, b}
	for _, tc := range []struct {
		union []Sample
		sum   float64
	}{{nil, .44 + .19}, {u, .35 + .1}} {
		days, err := JointErrors(children, tc.union, u)
		if err != nil || days[0].Samples != 2 || math.Abs(days[0].ErrorSum-tc.sum) > 1e-12 {
			t.Fatal(days, err)
		}
	}
	if _, err := JointErrors(children, u, a); err == nil {
		t.Fatal("accepted inconsistent parent outcomes")
	}
	parent := append([]Sample(nil), u...)
	parent[0].Total = 120
	if _, err := JointErrors(children, u, parent); err == nil {
		t.Fatal("accepted different parent denominator")
	}
	for _, invalid := range []Sample{{.29, 100}, {.51, 100}, {.35, 110}} {
		u[0] = invalid
		if _, err := JointErrors(children, u, u); err == nil {
			t.Fatalf("accepted impossible measurement %v", invalid)
		}
	}
}
