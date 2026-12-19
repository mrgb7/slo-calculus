package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/mrgb7/slo-calculus/internal/config"
)

// dependencyCaps compares same-named SLIs on one hop of hard dependencies.
// All queries use the parent's endpoint, evaluation cutoff and forecast policy.
func (a analysisSettings) dependencyCaps(ctx context.Context, parent config.Service, input, journey string, report io.Writer) (map[string]float64, error) {
	selected := journey
	if selected == "" {
		for _, d := range parent.Dependencies {
			if d.Type != "hard" || d.Journey == "" {
				continue
			}
			if selected != "" && selected != d.Journey {
				return nil, fmt.Errorf("multiple hard dependency journeys: select --journey")
			}
			selected = d.Journey
		}
	}
	caps := make(map[string]float64)
	for _, d := range parent.Dependencies {
		if d.Type != "hard" || (d.Journey != "" && d.Journey != selected) {
			continue
		}
		if !filepath.IsLocal(d.Config) {
			return nil, fmt.Errorf("%s: set config to a relative service YAML path", d.Service)
		}
		file, err := os.Open(filepath.Join(filepath.Dir(input), d.Config))
		if err != nil {
			return nil, err
		}
		child, err := config.Read(file)
		file.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Service, err)
		}
		if child.Service != d.Service {
			return nil, fmt.Errorf("%s: expected service %s, found %s", d.Config, d.Service, child.Service)
		}
		child.Prometheus.URL = parent.Prometheus.URL
		var matched []config.SLI
		for _, s := range parent.SLIs {
			for _, other := range child.SLIs {
				if other.Name == s.Name {
					matched = append(matched, other)
				}
			}
		}
		if len(matched) != len(parent.SLIs) {
			return nil, fmt.Errorf("%s: supply a matching SLI for every parent SLI", d.Service)
		}
		child.SLIs = matched
		targets, err := a.analyze(ctx, child, nil, io.Discard)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Service, err)
		}
		for _, s := range matched {
			target := targets[s.Name]
			fmt.Fprintf(report, "Hard dependency %s / %s: %g%% (journey: %s)\n", d.Service, s.Name, target, d.Journey)
			if old, ok := caps[s.Name]; !ok || target < old {
				caps[s.Name] = target
			}
		}
	}
	if len(caps) == 0 {
		return nil, fmt.Errorf("no hard dependencies for the selected scope")
	}
	return caps, nil
}

func dependencies(args []string, out, report io.Writer) error {
	f := flag.NewFlagSet("dependencies", flag.ContinueOnError)
	f.SetOutput(report)
	input := f.String("input", "", "service YAML (required)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *input == "" || f.NArg() != 0 {
		return fmt.Errorf("usage: slo-calculus dependencies --input service.yaml")
	}
	file, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer file.Close()
	c, err := config.Read(file)
	if err != nil {
		return err
	}
	return printDependencies(out, c)
}

func printDependencies(out io.Writer, c config.Service) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "%s: %d configured dependencies (static, informational)\n", c.Service, len(c.Dependencies))
	if len(c.Dependencies) > 0 {
		fmt.Fprintln(w, "DOWNSTREAM\tTYPE\tJOURNEY")
	}
	for _, d := range c.Dependencies {
		journey := d.Journey
		if journey == "" {
			journey = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", d.Service, d.Type, journey)
	}
	return w.Flush()
}
