GO ?= go
PYTHON ?= python3
VICTORIAMETRICS_BIN ?= victoria-metrics-prod
VM_URL ?= http://127.0.0.1:8428
INPUT ?= examples/checkout-otel.yaml
JOURNEY_INPUT ?= examples/journey/checkout.yaml
DAYS ?= 60
OUTPUT ?= dist/sloth.yaml
FLAGS ?=

cli = ./slo-calculus
options = --days "$(DAYS)" --prometheus-url "$(VM_URL)" $(FLAGS)

.PHONY: build help test vet check integration clean vm seed import dependencies analyze cap independent measured generate

build: ## Build the CLI
	$(GO) build -o $(cli) .

help: ## List available targets
	@awk -F ':.*## ' '/^[a-z -]+:.*## / {printf "  %-22s %s\n", $$1, $$2}' Makefile

test: ## Run Go tests
	$(GO) test ./...

vet: ## Run Go vet
	$(GO) vet ./...

check: test vet ## Run tests and vet

integration: ## Run the isolated VictoriaMetrics integration test
	VICTORIAMETRICS_BIN="$(VICTORIAMETRICS_BIN)" $(GO) test -count=1 -v -run '^TestVictoriaMetrics$$' .

vm: ## Start single-node VictoriaMetrics in the foreground
	"$(VICTORIAMETRICS_BIN)" -httpListenAddr=127.0.0.1:8428 -storageDataPath=dist/vm-data \
		-retentionPeriod=180d -opentelemetry.usePrometheusNaming

seed: ## Push fresh checkout and dependency OTLP data to localhost:8428
	$(PYTHON) examples/push_http_otlp.py

import: ## Import both archived datasets with their original timestamps
	@for file in examples/checkout-otel.jsonl.gz examples/dependencies-otel.jsonl.gz; do \
		echo "Importing $$file"; \
		curl -fsS -H 'Content-Encoding: gzip' --data-binary "@$$file" "$(VM_URL)/api/v1/import" || exit 1; \
	done

dependencies: build ## List configured downstream services
	$(cli) dependencies --input "$(INPUT)"

analyze: build ## Analyze standalone targets
	$(cli) analyze --input "$(INPUT)" $(options)

cap: build ## Apply hard dependency caps
	$(cli) analyze --input "$(INPUT)" --dependency-aware $(options)

independent measured: build ## Analyze purchase journeys using the selected dependency model
	$(cli) analyze --input "$(JOURNEY_INPUT)" --dependency-mode $@ $(options)

generate: build ## Export Sloth YAML to a new file
	mkdir -p "$(dir $(OUTPUT))"
	$(cli) generate --input "$(INPUT)" --output "$(OUTPUT)" $(options)

clean: ## Remove the compiled CLI
	rm -f $(cli)
