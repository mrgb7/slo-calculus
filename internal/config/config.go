// Package config defines the input shared by the collector and exporter.
package config

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

const Window = "{{.window}}"

type Events struct {
	Error string `yaml:"error_query"`
	Total string `yaml:"total_query"`
}

type SLI struct {
	Name        string
	Description string `yaml:"description,omitempty"`
	Events      Events
	JointError  string `yaml:"joint_error_query,omitempty"`
}

type Service struct {
	Service      string
	Labels       map[string]string `yaml:"labels,omitempty"`
	Prometheus   struct{ URL string }
	SLIs         []SLI        `yaml:"slis"`
	Dependencies []Dependency `yaml:"dependencies,omitempty"`
}

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*$`)

func Read(r io.Reader) (Service, error) {
	var c Service
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	if !validName.MatchString(c.Service) || len(c.SLIs) == 0 {
		return c, fmt.Errorf("require service name and at least one SLI")
	}
	seen := map[string]bool{}
	for _, s := range c.SLIs {
		if !validName.MatchString(s.Name) || seen[s.Name] {
			return c, fmt.Errorf("SLI %q: require distinct alphanumeric names with optional hyphens", s.Name)
		}
		seen[s.Name] = true
		if s.JointError != "" && !strings.Contains(s.JointError, Window) {
			return c, fmt.Errorf("%s: joint_error_query must contain %s", s.Name, Window)
		}
		if !strings.Contains(s.Events.Error, Window) || !strings.Contains(s.Events.Total, Window) {
			return c, fmt.Errorf("%s: both queries must contain %s", s.Name, Window)
		}
	}
	return c, validateDependencies(c)
}
