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
./slo-calculus analyze -input service.yaml -days 90
./slo-calculus generate -input service.yaml -days 90 -output sloth.yaml
sloth generate -i sloth.yaml -o rules.yaml
```

Reports go to stderr. `generate` writes YAML to stdout unless `-output`
names a new file. Sloth is only needed to turn that YAML into rules.

## Static dependencies

The service YAML is the source of truth for direct downstream dependencies.
You can use traces to prepare this list outside the CLI. For each journey,
identify distinct downstream services called by your service and check what
happens when each call fails. Use `unknown` when the trace shows a call but
doesn't establish whether the user journey requires it.

Add this optional top-level section alongside `slis`:

```yaml
dependencies:
  - service: payment-service
    type: hard
    journey: complete-purchase
  - service: notification-service
    type: asynchronous
    journey: complete-purchase
```

Inspect the [complete example](examples/checkout.yaml) offline:

```sh
./slo-calculus dependencies --input examples/checkout.yaml
```

`service` and `type` are required for each entry. `journey` is optional.
Use one entry per downstream service and journey. Names start with a letter
or digit and can include dots, underscores and hyphens.

| Type | Meaning for this journey |
| --- | --- |
| `hard` | Success requires the downstream operation. |
| `soft` | The journey can succeed with degraded functionality. |
| `asynchronous` | The work completes separately. |
| `redundant` | An alternative provider can handle the operation. |
| `cached` | A cached response can satisfy the request. |
| `conditional` | Only some requests require the call. |
| `unknown` | The relationship is known but its impact is unverified. |

`analyze` and `generate` show the configured relationships in the report.
They do not query traces, infer availability from dependency types, or
include these fields in Sloth YAML. Existing configs without this section work as before.

### Dependency-aware recommendations

**A user journey can be no more reliable than its least reliable hard
dependency.** Alex Hidalgo states the rule in “Hard dependencies”:

> If the reliability of your service directly depends on the reliability of another service, your service cannot be any more reliable than that one is.

— Alex Hidalgo, *Implementing Service Level Objectives*, Chapter 4,
“Choosing Good Service Level Objectives,” p. 50 (PDF p. 75).

Ask **can this journey still succeed if the dependency fails?** If checkout
requires payment authorization, payment is a hard dependency. If a second
provider can authorize the payment, the authorization step is still required,
but neither provider alone is hard. Measure the outcome from checkout's
perspective, including retries and fallback.

Opt in with `--dependency-aware`. For each direct hard dependency, add
`config` pointing to its service YAML relative to the parent file:

```yaml
dependencies:
  - {service: payment-service, type: hard, journey: complete-purchase, config: payment.yaml}
  - {service: inventory-service, type: hard, journey: complete-purchase, config: inventory.yaml}
```

```sh
slo-calculus analyze --input checkout.yaml --dependency-aware --journey complete-purchase
slo-calculus generate --input checkout.yaml --dependency-aware --journey complete-purchase --output sloth.yaml
```

The [hard dependency rule](#hard-dependency-rule) caps the standalone target
at the lowest matching hard dependency target. Use equivalent SLI definitions:
matching names alone cannot verify semantics. Only the parent's queries are exported.

The CLI uses the parent endpoint, time window and forecast settings for
all queries. Each child file must identify the expected service and have
an SLI with the same name for every parent SLI. The CLI stops on missing
measurements or unmatched SLIs. Only direct hard dependencies participate.
Unscoped hard dependencies always apply. Select `--journey` when several
hard dependency journeys exist. This filters dependency entries, not PromQL;
scope the queries themselves to the relevant traffic.

## Forecasting

Starting in v0.2.0, `--forecast` uses **Prophet**. Install it once in a
local Python environment (tested with Python 3.13):

```sh
python3 -m venv ~/.local/share/slo-calculus/prophet
~/.local/share/slo-calculus/prophet/bin/pip install prophet==1.6.0
./slo-calculus analyze --input service.yaml --days 180 --forecast
./slo-calculus generate --input service.yaml --days 180 --forecast --forecast-attainment 95 --output hybrid.yaml
```

Set `SLO_CALCULUS_PYTHON` to another Python executable to override that
environment. If the default environment is absent the CLI tries `python3`.
For the original Go-only simulation, use `--model bootstrap` instead.
### Hybrid selection (v0.3.0)

With `--forecast` or `--model`, both `analyze` and `generate` test the
selected model before letting it change the objective. Without these flags,
selection is historical. `--forecast-attainment` also enables forecasting.

1. Walk forward over the latest six non-overlapping 30-day holdouts, or
   as many as fit after at least 30 training days. Fit each forecast only
   on observations before its holdout.
2. Compare the model's mean continuous ranked probability score (CRPS)
   with predicting the previous 30-day error ratio unchanged. Lower is
   better. Require at least three holdouts (120 days total) and a strictly
   better score. Otherwise the CLI explains the historical fallback.
3. Forecast with all available history. If validation passed, choose the
   highest historically eligible objective that also passes at least
   `--forecast-attainment` percent of paths (default 95). If none qualify,
   generation fails. Model execution errors also stop generation.

For example, if 99.9% passes the historical checks but only 80% of forecast
paths, a validated model can lower the exported target to 99.5% if that
candidate passes. Review any reduction against user requirements.

## Architecture

`analyze` and `generate` share the same pipeline. With `--dependency-aware`,
the CLI runs the same analysis for the parent and each direct hard dependency,
then applies the cap before reporting or exporting the parent's objectives.

```mermaid
flowchart TD
    YAML[Service YAML] --> Config[Validate configuration]
    Config -->|Parent queries| Collector[Collect error and total rates]
    Config -.->|Dependency-aware mode| Hard[Select direct hard dependencies by journey]
    Hard -->|Matching SLI queries from child YAML| Collector
    Collector -->|Range queries| API[(Prometheus-compatible API)]
    API -->|Five-minute samples| Collector
    Collector --> Days[Pair samples and check daily coverage]
    Days --> Backtest[Backtest rolling 30-day windows]
    Days -.->|Optional forecast| Forecast[Prophet or day bootstrap]
    Backtest --> Target[Select standalone target per service and SLI]
    Target -->|Parent target| Final[Apply hard dependency cap if enabled]
    Target -.->|Hard dependency targets| Cap[Minimum target per matching SLI]
    Cap --> Final
    Final --> Report[CLI report]
    Forecast -.->|Scenario pass rates| Report
    Forecast --> Validation[Walk-forward comparison with persistence]
    Validation -->|Only if validated| Target
    Config -->|Original parent PromQL templates| Export[Sloth exporter]
    Final -->|generate only| Export
    Export --> Spec[Sloth YAML]
    Spec -->|External Sloth CLI| Rules[Prometheus recording and alerting rules]
```

The collector substitutes `5m` for `{{.window}}` only when querying Prometheus.
The exporter keeps the original placeholder so Sloth can generate rules for
multiple windows.

| Component | Responsibility |
| --- | --- |
| [`main.go`](main.go) | Parse flags, coordinate each SLI, and write reports and output. |
| [`dependencies.go`](dependencies.go) | Select direct hard dependencies, match SLIs, and compute the policy cap. |
| [`internal/config`](internal/config) | Validate service metadata and query templates. |
| [`internal/prometheus`](internal/prometheus) | Fetch paired rates and summarize error ratios by UTC day. |
| [`internal/analysis`](internal/analysis) | Check coverage, backtest candidates, select targets, and run optional simulations without network access. |
| [`internal/prophet`](internal/prophet) | Run the embedded Python model locally using daily error ratios. |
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
   `-attainment 90`) and consuming at most 70% of budget on average. When
   forecasting is enabled and validated, also require the forecast pass rate.
5. With `--dependency-aware`, cap that result at the lowest matching direct
   hard dependency target. If any required SLI has insufficient data or no
   eligible candidate, no specification is emitted.

See [Sources and policy choices](#sources-and-policy-choices) for the origin
of each calculation and the defaults chosen by this project.

## Mathematics

The CLI displays objectives as percentages, so $p=99.9$ means a 99.9% SLO.
The equations below express error ratios, attainment, and budget use as
fractions: $0.40$ means 40%.

### From PromQL samples to a rolling SLI

At five-minute timestamp $t$, let $e_t$ and $q_t$ be the error and total
rates. For each UTC day $d$, let $V_d$ contain the valid paired timestamps.
There are 288 possible samples per day. The collector stores two numbers:

$$
n_d = |V_d|, \qquad s_d = \sum_{t \in V_d} \frac{e_t}{q_t}
$$

Every day must satisfy $n_d / 288 \ge 0.99$, so at least **286 samples**
must be valid. A zero total rate contributes no sample. A negative rate or
an error rate above the total stops the analysis.

With $D$ days of history there are $N=D-29$ overlapping 30-day windows.
For a window starting on day $i$, the error ratio and SLI are:

$$
R_i = \frac{\sum_{d=i}^{i+29} s_d}{\sum_{d=i}^{i+29} n_d},
\qquad \mathrm{SLI}_i = 1-R_i
$$

Each valid five-minute interval has equal weight. For example, intervals
with 1 error in 10 requests and 0 in 990 average to a 5% error ratio.
Pooling the requests instead would give 0.1%.

### Which objective qualifies?

For candidate $p$, the error budget is $B(p)=(100-p)/100$. The report
shows **attainment** $A(p)$ and **mean budget use** $U(p)$:

$$
A(p)=\frac{1}{N}\sum_{i=1}^{N}\mathbf{1}[R_i \le B(p)],
\qquad
U(p)=\frac{1}{N}\sum_{i=1}^{N}\frac{R_i}{B(p)}
$$

The indicator is 1 when the window passes and 0 otherwise. Budget use
can exceed 100%. Given the candidate list $C$ above and minimum attainment
$a$ (default $0.95$), the recommendation is:

$$
p^* = \max \{p \in C : A(p) \ge a \text{ and } U(p) \le 0.70\}
$$

**Worked example.** Suppose all 31 windows in a 60-day history have an
error ratio of 0.04%. Both 99.9% and 99.95% pass every window, but only
one leaves enough budget under the default policy.

| Objective | Error budget | Attainment | Mean budget use | Result |
| --- | ---: | ---: | ---: | --- |
| 99.9% | 0.10% | 100% | 0.04 / 0.10 = 40% | Recommended |
| 99.95% | 0.05% | 100% | 0.04 / 0.05 = 80% | Above 70% limit |
| 99.99% | 0.01% | 0% | 0.04 / 0.01 = 400% | Fails both limits |

### Forecast validation and hybrid objective

For each 30-day holdout, the continuous ranked probability score (CRPS)
compares the error ratio predicted by each of the M forecast paths with
the observed error ratio (y). Lower scores are better.

```math
\mathrm{CRPS} = \frac{1}{M}\sum_{i=1}^{M} |X_i-y| - \frac{1}{2M^2}\sum_{i=1}^{M}\sum_{j=1}^{M} |X_i-X_j|
```

A single baseline prediction scores its absolute error. Beating the
baseline is a screening rule, not evidence that tail probabilities are
calibrated. With validation passed, the hybrid rule adds one constraint
to the historical selection, using forecast pass threshold $f$:

```math
p^* = \max \{p \in C : A(p) \ge a,\ U(p) \le 0.70,\ \mathrm{ScenarioPass}(p) \ge f\}
```

### Hard dependency rule

For the same set of eligible journey attempts, let $J$ mean the journey
succeeds and $D_i$ mean required operation $i$ succeeds. If every success
requires all operations in the nonempty set $H$, then:

```math
J \subseteq \bigcap_{i \in H} D_i \quad\Longrightarrow\quad P(J) \le P\left(\bigcap_{i \in H} D_i\right) \le \min_{i \in H} P(D_i)
```

This upper bound requires no independence assumption. If payment and
inventory each fail on different purchases, checkout can be less reliable
than either one. Counting every retry as a separate purchase would also
break the shared denominator.

**CLI policy.** SLO Calculus compares recommended objectives, not measured
joint probabilities. For each SLI, let $T_s$ be the parent's standalone
target and $T_i$ the standalone target of direct hard dependency $i$:

```math
T_{\mathrm{final}} = \min\left(T_s,\ \min_{i \in H} T_i\right)
```

| Checkout standalone | Payment | Inventory | Final checkout target |
| ---: | ---: | ---: | ---: |
| 99.90% | 99.95% | 99.95% | **99.90%** |
| 99.95% | 99.90% | 99.99% | **99.90%** |

The cap never raises a target. A published dependency SLO is not a ceiling
on its actual performance. Keep measuring the journey directly: for example,
a slow 5xx from payment need not produce a slow 5xx from checkout.

### Prophet forecast

Prophet fits the daily error ratio $y_d=s_d/n_d$ as a piecewise linear
trend plus weekly seasonality and residual noise. Daily aggregates cannot
resolve hourly patterns. Yearly seasonality is disabled.

The model draws 2,000 paths for the 30 days starting at the UTC cutoff.
Each path $b$ gives one monthly error ratio:

$$
R_b^* = \frac{1}{30}\sum_{j=1}^{30}\min(1,\max(0,\hat y_{b,j}))
$$

The CLI reports the median and 5th–95th percentiles of $1-R_b^*$ and the
fraction of paths with $R_b^* \le B(p)$ for each objective. These are
model estimates, not calibrated guarantees. Rare incidents and changes in
traffic or deployments can make the interval too narrow.

### Bootstrap alternative

With `--model bootstrap`, each scenario $b$ draws 30 day indices $d_{b,j}$ uniformly
with replacement from the observed days. The report shows the fraction of
$M=10{,}000$ simulated months that pass:

$$
R_b^* = \frac{\sum_{j=1}^{30} s_{d_{b,j}}}{\sum_{j=1}^{30} n_{d_{b,j}}},
\qquad
\mathrm{ScenarioPass}(p) = \frac{1}{M}\sum_{b=1}^{M}\mathbf{1}[R_b^* \le B(p)]
$$

Resampling whole days preserves within-day patterns but breaks multi-day
trends. The same validation and selection rules apply to both models.

## Sources and policy choices

**The references explain the methods. SLO Calculus chooses the thresholds.**
The recommended target estimates what the service can sustain. Deciding
whether that target meets user needs requires product and engineering input.

### Mathematical and engineering references

Book citations below refer to Alex Hidalgo, *Implementing Service Level
Objectives: A Practical Guide to SLIs, SLOs, and Error Budgets* (O'Reilly).
PDF pages use the file's 1-based page numbers.

| Calculation | Source and what it supports |
| --- | --- |
| [Rolling SLI](#from-promql-samples-to-a-rolling-sli) | Hidalgo, Ch. 4, PDF pp. 81–88, on historical performance and measurement resolution; Ch. 5, PDF pp. 108–111, on window choice. [Sloth's generated rules](https://sloth.dev/examples/default/getting-started/) show the 30-day average of five-minute error ratios that the CLI approximates. |
| [Error budget and budget use](#which-objective-qualifies) | Hidalgo, Ch. 5, PDF pp. 107–108, illustrates allowed versus observed bad events. The [Google SRE Workbook, “Alerting on SLOs”](https://sre.google/workbook/alerting-on-slos/) defines burn rate relative to the allowed error rate. The CLI averages this ratio across its rolling windows. |
| [Hard dependencies](#hard-dependency-rule) | Hidalgo, Ch. 4, “Service Dependencies,” PDF pp. 74–76. The inequality follows from probability monotonicity: if success of A requires success of B, then every A success is also a B success. Applying a minimum to *recommended targets* is a project policy. |
| [Walk-forward validation](#forecast-validation-and-hybrid-objective) | Hyndman and Athanasopoulos, *Forecasting: Principles and Practice*, 3rd ed., [time series cross-validation](https://otexts.com/fpp3/tscv.html) and [naïve forecasts](https://otexts.com/fpp3/simple-methods.html). Each fold trains only on earlier observations. |
| [CRPS](#forecast-validation-and-hybrid-objective) | Gneiting and Raftery (2007), [Strictly Proper Scoring Rules, Prediction, and Estimation](https://doi.org/10.1198/016214506000001437). The CLI uses the lower-is-better [ensemble CRPS formula](https://scoringrules.readthedocs.io/en/latest/generated/scoringrules.crps_ensemble.html), replacing expectations with averages over equally weighted paths. |
| [Prophet](#prophet-forecast) | Taylor and Letham (2018), [Forecasting at Scale](https://doi.org/10.1080/00031305.2017.1380080), and Prophet's [uncertainty documentation](https://facebook.github.io/prophet/docs/uncertainty_intervals.html) describe the trend, seasonality and predictive uncertainty model. |
| [Day bootstrap](#bootstrap-alternative) | Hyndman and Athanasopoulos, [bootstrapping and bagging](https://otexts.com/fpp3/bootstrap.html), describe resampling contiguous blocks. The CLI uses a simplified variant that resamples whole UTC days directly. |

### SLO Calculus defaults

These are engineering choices, not thresholds prescribed by the references.

| Rule | Default and rationale | Implementation |
| --- | --- | --- |
| Data quality | Require 99% valid samples each day so gaps cannot silently look like reliable operation. | [Rolling windows](internal/analysis/analysis.go) |
| Historical selection | Test a fixed candidate list. Require 95% window attainment (`--attainment`) and at most 70% mean budget use, leaving 30% average headroom. Choose the highest passing candidate. | [Historical policy](internal/analysis/analysis.go) |
| Forecast validation | Require 3–6 non-overlapping 30-day holdouts and lower mean CRPS than repeating the previous month's error ratio. Otherwise keep historical selection. | [Validation](internal/analysis/hybrid.go) |
| Forecast selection | Require 95% of paths to pass (`--forecast-attainment`). This is a risk preference, not a 95% confidence guarantee. | [Hybrid policy](internal/analysis/hybrid.go) |
| Simulation | Use 2,000 Prophet paths or 10,000 resampled months. Clip Prophet's daily error ratios to the valid range before averaging. | [Prophet](internal/prophet/model.py) · [Bootstrap](internal/analysis/bootstrap.go) |
| Dependency cap | With `--dependency-aware`, use the minimum of the parent and direct hard dependency targets. | [Dependency selection](dependencies.go) · [Final target](main.go) |

PDF source: `Implementing Service Level Objectives A Practical Guide to SLIs, SLOs, and Error Budgets (Alex Hidalgo) (z-library.sk, 1lib.sk, z-lib.sk).pdf`.

## Development

```sh
go test ./...
go vet ./...
# Optional integration check with Prophet installed:
TEST_PROPHET=1 go test -count=1 ./...
# Optional integration check with Sloth on PATH:
SLOTH_BIN=sloth go test -count=1 ./...
```

The integration test supplies a local mock Prometheus API and checks that
Sloth generates recording rules. Tested with Sloth v0.16.0.
