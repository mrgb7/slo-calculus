package analysis

import (
	"fmt"
	"math"
)

// Sample is one five-minute slot. Zero Total marks absent or idle slots;
// retaining these positions prevents misalignment across services.
type Sample struct {
	Error float64 // fraction of bad events
	Total float64 // total event rate
}

func Daily(samples []Sample) []Day {
	days := make([]Day, (len(samples)+SamplesPerDay-1)/SamplesPerDay)
	for i, s := range samples {
		if s.Total > 0 {
			d := &days[i/SamplesPerDay]
			d.ErrorSum += s.Error
			d.Samples++
		}
	}
	return days
}

// JointErrors uses a deduplicated failure union if supplied. Otherwise it
// estimates the union assuming conditional independence within each slot.
func JointErrors(children [][]Sample, union, parent []Sample) ([]Day, error) {
	if len(children) == 0 || len(children[0]) == 0 {
		return nil, fmt.Errorf("no dependency observations")
	}
	n := len(children[0])
	if n%SamplesPerDay != 0 {
		return nil, fmt.Errorf("incomplete day of observations")
	}
	for _, child := range children {
		if len(child) != n {
			return nil, fmt.Errorf("unaligned dependency observations")
		}
	}
	if union != nil && (len(union) != n || len(parent) != n) {
		return nil, fmt.Errorf("unaligned joint observations")
	}
	result := make([]Day, n/SamplesPerDay)
slots:
	for i := range n {
		if union != nil && (union[i].Total == 0 || parent[i].Total == 0) {
			continue
		}
		// Check completeness first so missing slots are skipped regardless of
		// the ordering of services in the configuration.
		for _, child := range children {
			if child[i].Total == 0 {
				continue slots
			}
		}
		if union != nil && math.Abs(parent[i].Total-union[i].Total) > 1e-6*parent[i].Total {
			return nil, fmt.Errorf("slot %d: different parent and joint denominators", i)
		}
		success, largest, sum := 1.0, 0.0, 0.0
		for _, child := range children {
			s := child[i]
			if union != nil && math.Abs(s.Total-parent[i].Total) > 1e-6*parent[i].Total {
				return nil, fmt.Errorf("slot %d: different journey denominators", i)
			}
			success *= 1 - s.Error
			largest = max(largest, s.Error)
			sum += s.Error
		}
		bad := 1 - success
		if union != nil {
			bad = union[i].Error
			if bad > parent[i].Error+1e-12 {
				return nil, fmt.Errorf("slot %d: more journeys failed a required operation than failed overall; check journey scope and hard dependency types", i)
			}
			if bad+1e-12 < largest || bad > sum+1e-12 {
				return nil, fmt.Errorf("slot %d: joint error ratio %g outside possible range [%g, %g]", i, bad, largest, min(1, sum))
			}
		}
		d := &result[i/SamplesPerDay]
		d.ErrorSum += bad
		d.Samples++
	}
	return result, nil
}
