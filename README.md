# SLO Calculus

Backtest PromQL indicators, calculate SLO targets, and export a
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

## Makefile quick start

Run `make help` for targets and `make check` for tests and vet. With a
single-node `victoria-metrics-prod` executable on PATH, run `make vm` in a
separate terminal. Skip this step if VictoriaMetrics is already running on
port 8428 with `-opentelemetry.usePrometheusNaming`.

```sh
# On an empty instance, seed 61 days ending today (requires opentelemetry-proto).
make seed
make analyze                 # Checkout availability and latency
make cap                     # Apply payment and inventory caps
make independent measured    # Compare purchase journey models
make generate FLAGS=--dependency-aware OUTPUT=dist/checkout.yaml
```

`make import` instead loads both archived datasets with their original
October–December 2026 timestamps. The CLI analyzes the most recent complete
UTC days, so use `make seed` for current analysis. Override `INPUT`, `DAYS`
(default 60), or `VM_URL` to analyze other services or endpoints.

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

Select the calculation with `--dependency-mode`. Any mode enables dependency
analysis. Without a mode or `--dependency-aware`, selection is standalone.

| Mode | Additional evidence used to cap the parent target |
| --- | --- |
| `cap` (same as `--dependency-aware`) | The lowest matching hard dependency target. |
| `independent` | Also backtest the product of aligned five-minute success ratios. This is an estimate assuming independent failures within each interval. |
| `measured` | Also backtest the observed fraction of journeys where all required operations succeeded, counting overlapping failures once. |

Only the parent's original queries are exported. The [hard dependency rule](#hard-dependency-rule)
explains the calculation and its assumptions.

The CLI uses the parent endpoint, time window and forecast settings for
all queries. Each child file must identify the expected service and have
an SLI with the same name for every parent SLI. The CLI stops on missing
measurements or unmatched SLIs. Only direct hard dependencies participate.
Unscoped hard dependencies always apply. Select `--journey` when several
hard dependency journeys exist. This filters dependency entries, not PromQL;
scope the queries themselves to the relevant traffic. Names alone cannot
verify that the SLIs describe equivalent outcomes.

### Measuring overlapping failures

The [journey example](examples/journey/checkout.yaml) expects a counter
`checkout_journeys_total` incremented **once per completed attempt** after
retries and fallback. Its mutually exclusive `outcome` values are `ok`,
`payment`, `inventory`, `both` and `internal` (parent-only failure).
Each child's denominator is all attempts, not the number of downstream calls.
The parent SLI includes this field alongside `events`:

```yaml
joint_error_query: sum(rate(checkout_journeys_total{outcome=~"payment|inventory|both"}[{{.window}}]))
```

```sh
./slo-calculus analyze --input examples/journey/checkout.yaml --dependency-mode measured
./slo-calculus analyze --input examples/journey/checkout.yaml --dependency-mode independent
```

Supply a `joint_error_query` per parent SLI covering exactly the selected
hard dependencies. The CLI divides by the parent's `total_query`. Aggregate
service counters alone cannot reveal which journeys failed together.
If you only have independent service measurements, use `cap` or explicitly
evaluate the independence assumption.

## Forecasting

`--forecast` runs a reproducible day-block bootstrap in Go. `--model bootstrap`
is an alias. No external runtime is required.

```sh
./slo-calculus analyze --input service.yaml --days 180 --forecast
./slo-calculus generate --input service.yaml --days 180 --forecast --forecast-attainment 95 --output hybrid.yaml
```

### Hybrid selection

With `--forecast` or `--model`, both `analyze` and `generate` test the
selected model before letting it change the objective. Without these flags,
selection is historical. `--forecast-attainment` also enables forecasting.

1. Walk forward over the latest six non-overlapping 30-day holdouts, or
   as many as fit after at least 30 training days. Resample only observations
   before each holdout.
2. Compare the model's mean continuous ranked probability score (CRPS)
   with predicting the previous 30-day error ratio unchanged. Lower is
   better. Require at least three holdouts (120 days total) and a strictly
   better score. Otherwise the CLI explains the historical fallback.
3. Forecast with all available history. If validation passed, choose the
   highest historically eligible objective that also passes at least
   `--forecast-attainment` percent of paths (default 95). If none qualify,
   generation fails. Model execution errors also stop generation.

For example, if 99.9% passes the historical checks but only 80% of forecast
paths, a validated model can lower the exported target to 99.89% if the
95th percentile of forecast error is 0.11%.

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
    Collector -.->|Independent or measured| Joint[Combine aligned hard dependency outcomes]
    Joint --> Days
    Days -.->|Optional forecast| Forecast[Day bootstrap]
    Backtest --> Target[Select parent, child and optional joint targets]
    Target -->|Parent target| Final[Apply hard dependency cap if enabled]
    Target -.->|Child and optional joint targets| Cap[Minimum target per matching SLI]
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
| [`internal/analysis/dependencies.go`](internal/analysis/dependencies.go) | Align valid slots, estimate independent success or validate measured failure unions. |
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
3. Calculate the required error budget directly from the data. A window passes
   when its error ratio fits the budget `1 - objective/100`. Budget use is
   the error ratio divided by that budget.
4. Choose the highest objective passing at least 95% of windows (change with
   `-attainment 90`) and consuming at most 70% of budget on average. When
   forecasting is enabled and validated, also require the forecast pass rate.
5. In dependency modes, cap that result at the lowest matching direct
   hard dependency target and, when computed, the joint target.
   If any required SLI has insufficient data or no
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
can exceed 100%. Sort the window error ratios in ascending order. For minimum
attainment $a$ (default $0.95$), the required budget is the larger of the
error ratio at one-based rank $\lceil aN\rceil$ and the mean divided by 0.70:

$$
B_* = \max \left(R_{(\lceil aN\rceil)}, \frac{\bar R}{0.70}\right)
$$

The target is $100(1-B_*)$ rounded down to six decimal places. Sloth
requires a positive target below 100%, so perfect history yields 99.999999%.

**Worked example.** If all 31 windows have 0.04% errors, the required
budget is 0.04% / 0.70, giving a target of **99.942857%**.

| Objective | Error budget | Attainment | Mean budget use | Result |
| --- | ---: | ---: | ---: | --- |
| 99.9% | 0.10% | 100% | 0.04 / 0.10 = 40% | Eligible |
| 99.942857% | 0.057143% | 100% | ≈70% | Recommended |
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
to the historical selection. For forecast pass threshold $f$, sort the
$M$ forecast error ratios and increase the budget if needed before rounding:

```math
B_{\mathrm{hybrid}} = \max(B_*, X_{(\lceil fM\rceil)})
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

**Target cap.** For each SLI, let $T_s$ be the parent's standalone
target and $T_i$ the standalone target of direct hard dependency $i$.
In `cap` mode the policy is:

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

### Joint dependency calculation

Let $r_{i,t}$ be dependency $i$'s error ratio in five-minute slot $t$.
`independent` multiplies success ratios **within each slot**, never SLO targets:

```math
r_{H,t}=1-\prod_{i\in H}(1-r_{i,t})
```

`measured` instead uses the rate $u_t$ of journeys with at least one hard
failure and the total eligible journey rate $q_t$. The union must contain
each individual failure set and cannot exceed their sum or the parent
failure rate $r_{s,t}$:

```math
r_{H,t} = u_t/q_t,\qquad \max_i r_{i,t} \le r_{H,t} \le \min(1,r_{s,t},\sum_i r_{i,t})
```

The CLI rejects inconsistent ratios and child totals differing from the parent
by more than one part per million. These checks cannot prove shared identity.
Both joint modes skip incomplete slots, enforce 99% daily coverage on the
aligned data, and report one minus the mean joint error across valid slots.
The usual rolling-window selection and optional bootstrap produce a joint
target $T_H$. The final rule is:

```math
T_{\mathrm{final}}=\min(T_s,T_H,\min_{i\in H}T_i)
```

For example, if each of two operations fails on 4 of 10,000 attempts and
2 failures overlap, measured joint success is 99.94% (6 unique failures).
Independence estimates 99.920016%. The parent is not multiplied in again:
its own SLI already includes propagated failures.

### Reproduce the overlap example

The [reference tests](internal/analysis/reference_test.go) count individual
outcomes for 10,000 attempts, varying overlap from zero to four while
keeping each operation's failure count at four. The [CLI test](main_test.go)
repeats the two-overlap case in every slot and verifies the exported target.
Run both without a metrics backend:

```sh
go test -v -count=1 -run 'TestPurchaseOverlap|TestJointExport' ./...
```

| Two failures overlap | Joint success | Mean budget used at 99.9% | Joint target |
| --- | ---: | ---: | ---: |
| Measured: 6 unique failures | 99.940000% | 60.000% | 99.914285% |
| Independent: 7.9984 expected failures | 99.920016% | 79.984% | 99.885737% |

Both pass 99.9% in every window. The **70% mean budget policy** rules out
99.9% only under independence. The lower target is a policy decision, not a
mathematical consequence of the product rule. When the measured outcomes
show overlapping failures inconsistent with independence, use measured mode.

The CLI shows joint and parent tables separately. The headline success
percentage averages all valid five-minute slots once. Mean budget use
averages **rolling windows**, which give middle days more weight than days
near the ends. For varying traffic and error rates, use the budget column
rather than deriving it from the headline percentage.

### Day bootstrap

With `--model bootstrap`, each scenario $b$ draws 30 day indices $d_{b,j}$ uniformly
with replacement from the observed days. The report shows the fraction of
$M=10{,}000$ simulated months that pass:

$$
R_b^* = \frac{\sum_{j=1}^{30} s_{d_{b,j}}}{\sum_{j=1}^{30} n_{d_{b,j}}},
\qquad
\mathrm{ScenarioPass}(p) = \frac{1}{M}\sum_{b=1}^{M}\mathbf{1}[R_b^* \le B(p)]
$$

Resampling whole days preserves within-day patterns but breaks multi-day
trends. The report linearly interpolates the sorted samples at zero-based
index $(M-1)p$ for the median and 5th–95th percentiles of simulated success.
Pass rates describe scenarios, not calibrated probabilities.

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
| [Joint calculation](#joint-dependency-calculation) | The [NIST series model](https://www.itl.nist.gov/div898/handbook/apr/section1/apr182.htm) gives the product rule under independence. The measured check uses set inclusion and the union bound. |
| [Day bootstrap](#day-bootstrap) | Hyndman and Athanasopoulos, [bootstrapping and bagging](https://otexts.com/fpp3/bootstrap.html), describe resampling contiguous blocks. The CLI uses a simplified variant that resamples whole UTC days directly. |

### SLO Calculus defaults

These are engineering choices, not thresholds prescribed by the references.

| Rule | Default and rationale | Implementation |
| --- | --- | --- |
| Data quality | Require 99% valid samples each day so gaps cannot silently look like reliable operation. | [Rolling windows](internal/analysis/analysis.go) |
| Historical selection | Calculate the highest target with 95% window attainment (`--attainment`) and at most 70% mean budget use, leaving 30% average headroom. | [Historical policy](internal/analysis/analysis.go) |
| Forecast validation | Require 3–6 non-overlapping 30-day holdouts and lower mean CRPS than repeating the previous month's error ratio. Otherwise keep historical selection. | [Validation](internal/analysis/hybrid.go) |
| Forecast selection | Require 95% of paths to pass (`--forecast-attainment`). This is a risk preference, not a 95% confidence guarantee. | [Hybrid policy](internal/analysis/hybrid.go) |
| Simulation | Use 10,000 resampled months with a fixed seed. | [Bootstrap](internal/analysis/bootstrap.go) |
| Dependency cap | Minimum of parent, direct hard dependencies and optional joint target. | [Dependency selection](dependencies.go) · [Final target](main.go) |


## Development

The reference tests also compare the optimized CRPS calculation to its
literal double sum and recompute each rolling window from individual slots.

```sh
go test ./...
go vet ./...
# Optional integration check with Sloth on PATH:
SLOTH_BIN=sloth go test -count=1 ./...
# Optional integration check with a local single-node VictoriaMetrics binary:
VICTORIAMETRICS_BIN=/path/to/victoria-metrics-prod go test -v -count=1 -run '^TestVictoriaMetrics$' .
```

The Sloth test supplies a local mock Prometheus API and checks that
Sloth generates recording rules. Tested with Sloth v0.16.0.

The VictoriaMetrics test starts a temporary loopback server, imports 60 days
of synthetic counters, runs the checkout example's PromQL queries, and checks
the exported availability and latency objectives. It stops the server and
removes the test data on exit. Tested with VictoriaMetrics v1.158.0.
