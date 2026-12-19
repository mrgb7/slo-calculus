// SLO Calculus backtests PromQL indicators and generates Sloth definitions.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"time"

	"github.com/mrgb7/slo-calculus/internal/analysis"
	"github.com/mrgb7/slo-calculus/internal/config"
	"github.com/mrgb7/slo-calculus/internal/prometheus"
	"github.com/mrgb7/slo-calculus/internal/sloth"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && err != flag.ErrHelp {
		fmt.Fprintln(os.Stderr, "slo-calculus:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, report io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(out, "SLO Calculus\nUsage: slo-calculus analyze|generate -input service.yaml [-days 180] [-forecast] [-dependency-aware] [-output sloth.yaml]")
		fmt.Fprintln(out, "       slo-calculus dependencies -input service.yaml")
		return nil
	}
	if args[0] == "--version" {
		fmt.Fprintln(out, "SLO Calculus v0.6.1")
		return nil
	}
	if args[0] == "dependencies" {
		return dependencies(args[1:], out, report)
	}
	if args[0] != "analyze" && args[0] != "generate" {
		return fmt.Errorf("expected analyze, generate or dependencies")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(report)
	input := f.String("input", "", "service YAML (required)")
	output := f.String("output", "", "new Sloth YAML file (default stdout)")
	endpoint := f.String("prometheus-url", "", "override Prometheus URL")
	days := f.Int("days", 180, "history in days (60–730)")
	forecast := f.Bool("forecast", false, "validate and apply 30-day bootstrap scenarios")
	forecastMin := f.Float64("forecast-attainment", 95, "minimum validated forecast pass percentage")
	model := f.String("model", "", "bootstrap (alias for --forecast)")
	minimum := f.Float64("attainment", 95, "minimum historical attainment percent")
	aware := f.Bool("dependency-aware", false, "apply the hard dependency target cap")
	mode := f.String("dependency-mode", "", "enable dependency analysis: cap, independent or measured")
	journey := f.String("journey", "", "select a journey for --dependency-aware")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if *input == "" || f.NArg() != 0 || *days < 60 || *days > 730 || !(*minimum > 0 && *minimum <= 100) || (*output != "" && args[0] != "generate") {
		f.Usage()
		return fmt.Errorf("invalid options")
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
	if *endpoint != "" {
		c.Prometheus.URL = *endpoint
	}
	if c.Prometheus.URL == "" {
		return fmt.Errorf("set prometheus.url or -prometheus-url")
	}
	if *model != "" && *model != "bootstrap" {
		return fmt.Errorf("only --model bootstrap is supported")
	}
	if !(*forecastMin > 0 && *forecastMin <= 100) {
		return fmt.Errorf("forecast-attainment must be in (0,100]")
	}
	f.Visit(func(option *flag.Flag) {
		if option.Name == "forecast-attainment" || option.Name == "model" {
			*forecast = true
		}
	})
	if *aware && *mode == "" {
		*mode = "cap"
	}
	switch *mode {
	case "":
		if *journey != "" {
			return fmt.Errorf("--journey requires --dependency-aware or --dependency-mode")
		}
	case "cap", "independent", "measured":
	default:
		return fmt.Errorf("dependency-mode must be cap, independent or measured")
	}
	settings := analysisSettings{days: *days, minimum: *minimum / 100, policy: forecastPolicy{*forecast, *forecastMin / 100}, end: time.Now().UTC().Truncate(24 * time.Hour)}
	var caps map[string]float64
	if *mode != "" {
		caps, err = settings.dependencyCaps(ctx, c, *input, *journey, *mode, report)
		if err != nil {
			return err
		}
	}
	targets, err := settings.analyze(ctx, c, caps, report)
	if err != nil || args[0] == "analyze" {
		return err
	}
	data, err := sloth.Marshal(c, targets)
	if err != nil {
		return err
	}
	if *output == "" {
		_, err = out.Write(data)
		return err
	}
	dest, err := os.OpenFile(*output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if _, err := dest.Write(data); err != nil {
		dest.Close()
		return err
	}
	return dest.Close()
}

type forecastPolicy struct {
	enabled bool
	minimum float64
}

type analysisSettings struct {
	days    int
	minimum float64
	policy  forecastPolicy
	end     time.Time
}

func (a analysisSettings) analyze(ctx context.Context, c config.Service, caps map[string]float64, report io.Writer) (map[string]float64, error) {
	days, minimum, policy, end := a.days, a.minimum, a.policy, a.end
	fmt.Fprintf(report, "%s: %d days ending %s UTC\n", c.Service, days, end.Format(time.DateOnly))
	if len(c.Dependencies) > 0 && caps == nil {
		printDependencies(report, c)
	}
	targets := map[string]float64{}
	for _, s := range c.SLIs {
		samples, err := prometheus.Collect(ctx, c.Prometheus.URL, s.Events, end.Unix(), days)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		history := analysis.Daily(samples)
		result, err := analysis.Evaluate(history, minimum)
		if err != nil {
			if result.Windows > 0 {
				printReport(report, s.Name, result, minimum, false)
			}
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		if policy.enabled {
			err = policy.apply(history, &result, report)
		}
		if limit, ok := caps[s.Name]; ok && err == nil {
			base := result.Recommended
			result.Recommended = min(base, limit)
			fmt.Fprintf(report, "%s: standalone %g%% | hard dependency policy cap %g%% | final %g%%\n", s.Name, base, limit, result.Recommended)
		}
		if err == nil || result.Recommended == 0 {
			printReport(report, c.Service+" / "+s.Name, result, minimum, policy.enabled)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		targets[s.Name] = result.Recommended
	}
	return targets, nil
}

func (p forecastPolicy) apply(history []analysis.Day, result *analysis.Result, report io.Writer) error {
	predict := func(days []analysis.Day, _ int) ([]float64, error) {
		return analysis.Bootstrap(days), nil
	}
	validation, err := analysis.Validate(history, predict)
	if err != nil {
		return err
	}
	ratios := analysis.Bootstrap(history)
	sort.Float64s(ratios)
	n := len(ratios)
	fmt.Fprintf(report, "bootstrap: holdouts=%d, mean CRPS %.8g vs baseline %.8g (lower is better)\n", validation.Folds, validation.ModelCRPS, validation.BaselineCRPS)
	fmt.Fprintf(report, "%d paths, next 30-day SLI median %.5f%% (P05–P95 %.5f%%–%.5f%%)\n", n, 100*(1-quantile(ratios, .5)), 100*(1-quantile(ratios, .95)), 100*(1-quantile(ratios, .05)))
	if reason := validation.FallbackReason(); reason != "" {
		fmt.Fprintf(report, "Historical fallback: %s. Forecast is advisory.\n", reason)
	} else {
		fmt.Fprintf(report, "Hybrid: historical target %g%%; require >= %g%% scenario pass.\n", result.Recommended, p.minimum*100)
	}
	return result.ApplyForecast(ratios, validation, p.minimum)
}

// quantile linearly interpolates between adjacent sorted observations (type 7).
func quantile(sorted []float64, p float64) float64 {
	position := p * float64(len(sorted)-1)
	i := int(position)
	if i == len(sorted)-1 {
		return sorted[i]
	}
	return sorted[i] + (position-float64(i))*(sorted[i+1]-sorted[i])
}

func printReport(w io.Writer, name string, r analysis.Result, minimum float64, forecast bool) {
	fmt.Fprintf(w, "\n%s: %d rolling 30-day windows; require >= %g%% attainment and <= 70%% mean budget use\n", name, r.Windows, minimum*100)
	fmt.Fprint(w, "  Objective  Attainment  Mean budget")
	if forecast {
		fmt.Fprint(w, "  Scenario pass")
	}
	fmt.Fprintln(w)
	for _, c := range r.Candidates {
		fmt.Fprintf(w, "%10g%% %10.2f%% %11.2f%%", c.Objective, c.Attainment*100, c.MeanBurn*100)
		if forecast {
			fmt.Fprintf(w, " %13.2f%%", c.ScenarioPass*100)
		}
		if c.Objective == r.Recommended {
			fmt.Fprint(w, "  recommended")
		}
		fmt.Fprintln(w)
	}
}
