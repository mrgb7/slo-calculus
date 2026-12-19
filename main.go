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
	"github.com/mrgb7/slo-calculus/internal/prophet"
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
		fmt.Fprintln(out, "SLO Calculus\nUsage: slo-calculus analyze|generate -input service.yaml [-days 180] [-forecast] [-output sloth.yaml]")
		return nil
	}
	if args[0] == "--version" {
		fmt.Fprintln(out, "SLO Calculus v0.2.0")
		return nil
	}
	if args[0] != "analyze" && args[0] != "generate" {
		return fmt.Errorf("expected analyze or generate")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(report)
	input := f.String("input", "", "service YAML (required)")
	output := f.String("output", "", "new Sloth YAML file (default stdout)")
	endpoint := f.String("prometheus-url", "", "override Prometheus URL")
	days := f.Int("days", 180, "history in days (60–730)")
	forecast := f.Bool("forecast", false, "forecast the next 30 days using Prophet")
	model := f.String("model", "", "enable forecasting with prophet or bootstrap")
	minimum := f.Float64("attainment", 95, "minimum historical attainment percent")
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
	if *forecast && *model == "" {
		*model = "prophet"
	}
	if *model != "" && *model != "prophet" && *model != "bootstrap" {
		return fmt.Errorf("model must be prophet or bootstrap")
	}
	targets, err := analyze(ctx, c, *days, *minimum/100, *model, report)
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

func analyze(ctx context.Context, c config.Service, days int, minimum float64, model string, report io.Writer) (map[string]float64, error) {
	end := time.Now().UTC().Truncate(24 * time.Hour)
	fmt.Fprintf(report, "%s: %d days ending %s UTC\n", c.Service, days, end.Format(time.DateOnly))
	targets := map[string]float64{}
	for _, s := range c.SLIs {
		history, err := prometheus.Collect(ctx, c.Prometheus.URL, s.Events, end.Unix(), days)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		result, err := analysis.Evaluate(history, minimum)
		if result.Windows > 0 {
			if model != "" {
				ratios, forecastErr := simulate(ctx, model, history, end)
				if forecastErr != nil {
					return nil, fmt.Errorf("%s: %w", s.Name, forecastErr)
				}
				result.AddScenarios(ratios)
				sort.Float64s(ratios)
				n := len(ratios)
				fmt.Fprintf(report, "%s / %s: %d paths, next 30-day SLI median %.5f%% (P05–P95 %.5f%%–%.5f%%)\n", s.Name, model, n, 100*(1-ratios[n/2]), 100*(1-ratios[95*n/100]), 100*(1-ratios[5*n/100]))
			}
			printReport(report, s.Name, result, minimum, model != "")
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		targets[s.Name] = result.Recommended
	}
	return targets, nil
}

func simulate(ctx context.Context, model string, days []analysis.Day, end time.Time) ([]float64, error) {
	if model == "bootstrap" {
		return analysis.Bootstrap(days), nil
	}
	return prophet.Forecast(ctx, days, end)
}

func printReport(w io.Writer, name string, r analysis.Result, minimum float64, forecast bool) {
	fmt.Fprintf(w, "\n%s: %d rolling 30-day windows; require >= %g%% attainment and <= 70%% mean budget use\n", name, r.Windows, minimum*100)
	fmt.Fprint(w, "  Objective  Attainment  Mean budget")
	if forecast {
		fmt.Fprint(w, "  Scenario pass (advisory)")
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
