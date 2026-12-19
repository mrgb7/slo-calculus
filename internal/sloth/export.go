// Package sloth exports event-based prometheus/v1 specifications.
package sloth

import (
	"fmt"
	"strings"

	"github.com/mrgb7/slo-calculus/internal/config"
	"go.yaml.in/yaml/v3"
)

type objective struct {
	Name        string
	Objective   float64
	Description string                         `yaml:"description,omitempty"`
	SLI         struct{ Events config.Events } `yaml:"sli"`
	Alerting    struct{ Name string }
}

type spec struct {
	Version string
	Service string
	Labels  map[string]string `yaml:"labels,omitempty"`
	SLOs    []objective       `yaml:"slos"`
}

func Marshal(c config.Service, targets map[string]float64) ([]byte, error) {
	result := spec{Version: "prometheus/v1", Service: c.Service, Labels: c.Labels}
	for _, s := range c.SLIs {
		target := targets[s.Name]
		if !(target > 0 && target < 100) {
			return nil, fmt.Errorf("%s: missing or invalid objective", s.Name)
		}
		item := objective{Name: s.Name, Description: s.Description, Objective: target}
		item.SLI.Events = s.Events
		item.Alerting.Name = strings.ReplaceAll("SLO_"+c.Service+"_"+s.Name, "-", "_")
		result.SLOs = append(result.SLOs, item)
	}
	return yaml.Marshal(result)
}
