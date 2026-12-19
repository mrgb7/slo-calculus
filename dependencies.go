package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/mrgb7/slo-calculus/internal/analysis"
	"github.com/mrgb7/slo-calculus/internal/config"
	"github.com/mrgb7/slo-calculus/internal/prometheus"
)

// dependencyCaps compares same-named SLIs on one hop of hard dependencies.
// All queries use the parent's endpoint, evaluation cutoff and forecast policy.
func (a analysisSettings) dependencyCaps(ctx context.Context, parent config.Service, input, journey, mode string, report io.Writer) (map[string]float64, error) {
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
	observations := make(map[string][][]analysis.Sample)
	seen := map[string]bool{}
	for _, d := range parent.Dependencies {
		if d.Type != "hard" || (d.Journey != "" && d.Journey != selected) {
			continue
		}
		if seen[d.Service] {
			return nil, fmt.Errorf("duplicate hard dependency in selected scope: %s", d.Service)
		}
		seen[d.Service] = true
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
		for _, s := range matched {
			samples, err := prometheus.Collect(ctx, parent.Prometheus.URL, s.Events, a.end.Unix(), a.days)
			if err != nil {
				return nil, fmt.Errorf("%s/%s: %w", d.Service, s.Name, err)
			}
			result, err := a.evaluateDependency(analysis.Daily(samples), report)
			if err != nil {
				return nil, fmt.Errorf("%s/%s: %w", d.Service, s.Name, err)
			}
			if mode != "cap" {
				observations[s.Name] = append(observations[s.Name], samples)
			}
			target := result.Recommended
			fmt.Fprintf(report, "Hard dependency %s / %s: %g%% (journey: %s)\n", d.Service, s.Name, target, d.Journey)
			if old, ok := caps[s.Name]; !ok || target < old {
				caps[s.Name] = target
			}
		}
	}
	if len(caps) == 0 {
		return nil, fmt.Errorf("no hard dependencies for the selected scope")
	}
	if mode == "cap" {
		return caps, nil
	}
	for _, s := range parent.SLIs {
		var union, parentSamples []analysis.Sample
		if mode == "measured" {
			if s.JointError == "" {
				return nil, fmt.Errorf("%s: measured mode requires joint_error_query", s.Name)
			}
			events := config.Events{Error: s.JointError, Total: s.Events.Total}
			var err error
			union, err = prometheus.Collect(ctx, parent.Prometheus.URL, events, a.end.Unix(), a.days)
			if err != nil {
				return nil, fmt.Errorf("%s joint query: %w", s.Name, err)
			}
			parentSamples, err = prometheus.Collect(ctx, parent.Prometheus.URL, s.Events, a.end.Unix(), a.days)
			if err != nil {
				return nil, fmt.Errorf("%s parent query: %w", s.Name, err)
			}
		}
		history, err := analysis.JointErrors(observations[s.Name], union, parentSamples)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		joint, err := a.evaluateDependency(history, report)
		if err != nil {
			return nil, fmt.Errorf("%s joint dependencies: %w", s.Name, err)
		}
		var total analysis.Day
		for _, day := range history {
			total.ErrorSum += day.ErrorSum
			total.Samples += day.Samples
		}
		fmt.Fprintf(report, "%s: joint hard dependency success (%s, time-weighted) %.5f%% | joint target %g%% | individual cap %g%%\n", s.Name, mode, 100*(1-total.ErrorSum/float64(total.Samples)), joint.Recommended, caps[s.Name])
		printReport(report, "Joint dependencies / "+s.Name, joint, a.minimum, a.policy.enabled)
		fmt.Fprintln(report)
		caps[s.Name] = min(caps[s.Name], joint.Recommended)
	}
	return caps, nil
}

func (a analysisSettings) evaluateDependency(history []analysis.Day, report io.Writer) (analysis.Result, error) {
	r, err := analysis.Evaluate(history, a.minimum)
	if err == nil && a.policy.enabled {
		err = a.policy.apply(history, &r, report)
	}
	return r, err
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
