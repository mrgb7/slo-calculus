package config

import (
	"fmt"
	"regexp"
)

// Dependency describes a direct downstream call. A journey can use the same
// service differently from another journey, so both fields identify an edge.
type Dependency struct {
	Service string
	Type    string
	Journey string `yaml:"journey,omitempty"`
	Config  string `yaml:"config,omitempty"`
}

var dependencyName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func validateDependencies(c Service) error {
	type edge struct{ service, journey string }
	seen := make(map[edge]bool)
	for i, d := range c.Dependencies {
		if !dependencyName.MatchString(d.Service) || d.Service == c.Service {
			return fmt.Errorf("dependencies[%d]: invalid downstream service %q", i, d.Service)
		}
		if d.Journey != "" && !dependencyName.MatchString(d.Journey) {
			return fmt.Errorf("dependencies[%d]: invalid journey %q", i, d.Journey)
		}
		switch d.Type {
		case "hard", "soft", "asynchronous", "redundant", "cached", "conditional", "unknown":
		default:
			return fmt.Errorf("dependencies[%d]: invalid type %q; use hard, soft, asynchronous, redundant, cached, conditional or unknown", i, d.Type)
		}
		key := edge{d.Service, d.Journey}
		if seen[key] {
			return fmt.Errorf("dependencies[%d]: duplicate service %q for journey %q", i, d.Service, d.Journey)
		}
		seen[key] = true
	}
	return nil
}
