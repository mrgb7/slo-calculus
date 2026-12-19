# SLO Calculus

Backtest PromQL indicators, compare candidate objectives, and export a
[Sloth `prometheus/v1` definition](https://sloth.dev/specs/default/).
The result estimates historical capability. Review it against customer needs
before adopting it.

## Run

With Go 1.24.2 or newer:

```sh
gh repo clone mrgb7/slo-calculus
cd slo-calculus
go build .
cp examples/checkout.yaml service.yaml
```

Edit `service.yaml` to match your Prometheus URL, metrics and labels. Remove
the latency SLI if you don't have the example histogram bucket. Each query
must return one aggregated series and use Sloth's `{{.window}}` placeholder.
Set `PROMETHEUS_TOKEN` for bearer authentication or use `-prometheus-url`
to override the endpoint.

```sh
./slo-calculus analyze -input service.yaml -days 90 -forecast
./slo-calculus generate -input service.yaml -days 90 -output sloth.yaml
sloth generate -i sloth.yaml -o rules.yaml
```

Reports go to stderr. `generate` writes YAML to stdout unless `-output`
names a new file. Sloth is only needed to turn that YAML into rules.

## Architecture

`analyze` and `generate` share the same pipeline. The CLI runs it once per
SLI. `generate` writes a single Sloth definition after every SLI has a target.

```mermaid
flowchart TD
    YAML[Service YAML] --> Config[Validate configuration]
    Config -->|PromQL templates| Collector[Collect error and total rates]
    Collector -->|Range queries| API[(Prometheus-compatible API)]
    API -->|Five-minute samples| Collector
    Collector --> Days[Pair samples and check daily coverage]
    Days --> Backtest[Backtest rolling 30-day windows]
    Days -.->|Optional -forecast| Bootstrap[Resample whole days]
    Backtest --> Target[Select objective]
    Target --> Report[CLI report]
    Bootstrap -.->|Scenario pass rates| Report
    Config -->|Original PromQL templates| Export[Sloth exporter]
    Target -->|generate only| Export
    Export --> Spec[Sloth YAML]
    Spec -->|External Sloth CLI| Rules[Prometheus recording and alerting rules]
```

The collector substitutes `5m` for `{{.window}}` only when querying Prometheus.
The exporter keeps the original placeholder so Sloth can generate rules for
multiple windows. Forecasts feed the report only.

| Component | Responsibility |
| --- | --- |
| [`main.go`](main.go) | Parse flags, coordinate each SLI, and write reports and output. |
| [`internal/config`](internal/config) | Validate service metadata and query templates. |
| [`internal/prometheus`](internal/prometheus) | Fetch paired rates and summarize error ratios by UTC day. |
| [`internal/analysis`](internal/analysis) | Check coverage, backtest candidates, select targets, and run optional simulations without network access. |
| [`internal/sloth`](internal/sloth) | Combine selected targets with the original queries in a `prometheus/v1` definition. |

## How the recommendation works

1. Read the last 180 complete UTC days by default (`-days` accepts 60–730).
   Query `POST /api/v1/query_range` in seven-day chunks at five-minute steps.
   Missing, nonfinite and zero-traffic samples are unknown. Each day needs
   99% valid paired samples. If the error series is absent, check that your
   counters are initialized; absence alone cannot establish zero errors.
2. Average five-minute error ratios in rolling 30-day windows ending daily.
   This approximates default Sloth time weighting, not a request-weighted
   event count. Different recording intervals or plugins can change results.
3. Compare 90, 95, 99, 99.5, 99.9, 99.95, 99.99 and 99.999%. A window passes
   when its error ratio fits the budget `1 - objective/100`. Budget use is
   the error ratio divided by that budget.
4. Choose the highest candidate passing at least 95% of windows (change with
   `-attainment 90`) and consuming at most 70% of budget on average. These
   are starting heuristics. If any SLI has insufficient data or no eligible
   candidate, no specification is emitted.

`-forecast` adds a reproducible scenario check: resample 30 whole days with
replacement 10,000 times and report the fraction meeting each objective.
For example, one outage yesterday may affect only one historical window,
but appear in many simulated months. The simulation does not model trends,
new incidents or multi-day correlations. It is not a calibrated probability
and does not change the exported target. Historical windows overlap too.

## Development

```sh
go test ./...
go vet ./...
# Optional integration check with Sloth on PATH:
SLOTH_BIN=sloth go test -count=1 ./...
```

The integration test supplies a local mock Prometheus API and checks that
Sloth generates recording rules. Tested with Sloth v0.16.0.
