package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGenerate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.FormValue("query")
		if r.URL.Path != "/api/v1/query_range" || !strings.Contains(query, "[5m]") || strings.Contains(query, "{{") || r.FormValue("step") != "300" {
			t.Errorf("unexpected request %s %s", r.URL, query)
		}
		start, _ := strconv.Atoi(r.FormValue("start"))
		end, _ := strconv.Atoi(r.FormValue("end"))
		value := "10000"
		if strings.Contains(query, "5..") {
			value = "4"
		}
		if strings.Contains(query, "_bucket") {
			value = "60"
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[{"values":[`)
		for i := start; i <= end; i += 300 {
			if i > start {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `[%d,"%s"]`, i, value)
		}
		fmt.Fprint(w, `]}]}}`)
	}))
	defer server.Close()
	var out, report bytes.Buffer
	err := run(context.Background(), []string{"generate", "-input", "examples/checkout.yaml", "-days", "60", "-prometheus-url", server.URL, "-forecast", "-model", "bootstrap"}, &out, &report)
	if err != nil {
		t.Fatalf("%v: %s", err, report.String())
	}
	if !strings.Contains(report.String(), "payment-service") || strings.Contains(out.String(), "payment-service") {
		t.Fatal("dependencies should appear only in the report")
	}
	for _, want := range []string{"objective: 99.9\n", "objective: 99\n", "[{{.window}}]", "version: prometheus/v1"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %s in %s", want, out.String())
		}
	}
	if binary := os.Getenv("SLOTH_BIN"); binary != "" {
		path := filepath.Join(t.TempDir(), "sloth.yaml")
		if err := os.WriteFile(path, out.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		rules, err := exec.Command(binary, "generate", "-i", path).CombinedOutput()
		if err != nil || !bytes.Contains(rules, []byte("slo:sli_error:ratio_rate5m")) {
			t.Fatalf("Sloth: %v %s", err, rules)
		}
	}
	t.Run("dependency policy caps export", func(t *testing.T) {
		dir := t.TempDir()
		write := func(name, content string) string {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			return path
		}
		const indicator = `
slis:
  - name: availability
    events:
      error_query: 'sum(rate(errors{code=~"5.."}[{{.window}}]))'
      total_query: 'sum(rate(total[{{.window}}]))'
`
		input := write("service.yaml", `service: checkout
dependencies:
  - {service: payment, type: hard, config: payment.yaml, journey: purchase}
  - {service: other, type: hard, journey: preview}
  - {service: notification, type: soft}
`+indicator)
		write("payment.yaml", "service: payment\n"+strings.Replace(indicator, "errors", "errors_bucket", 1))
		var output, log bytes.Buffer
		err := run(context.Background(), []string{"generate", "--input", input, "--prometheus-url", server.URL, "--days", "60", "--dependency-aware", "--journey", "purchase"}, &output, &log)
		if err != nil || !strings.Contains(log.String(), "standalone 99.9%") || !strings.Contains(output.String(), "objective: 99\n") || strings.Contains(output.String(), "errors_bucket") {
			t.Fatalf("%v\n%s\n%s", err, log.String(), output.String())
		}
	})
}

func TestHybridProphetExport(t *testing.T) {
	if os.Getenv("TEST_PROPHET") == "" {
		t.Skip("requires Prophet")
	}
	// A rising error ratio stays below 0.1% historically but crosses it next month.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.FormValue("start"))
		end, _ := strconv.Atoi(r.FormValue("end"))
		query := r.FormValue("query")
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[{"values":[`)
		for i := start; i <= end; i += 300 {
			if i > start {
				fmt.Fprint(w, ",")
			}
			value := 1000000
			if strings.Contains(query, "5..") {
				day := (i-1)/86400 - int(time.Now().Unix()/86400) + 120
				value = 100 + 7*day
			}
			fmt.Fprintf(w, `[%d,"%d"]`, i, value)
		}
		fmt.Fprint(w, `]}]}}`)
	}))
	defer server.Close()
	var out, report bytes.Buffer
	input := filepath.Join(t.TempDir(), "trend.yaml")
	if err := os.WriteFile(input, []byte(`service: checkout
slis:
  - name: availability
    events:
      error_query: 'sum(rate(requests{code=~"5.."}[{{.window}}]))'
      total_query: 'sum(rate(requests[{{.window}}]))'
`), 0600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), []string{"generate", "--input", input, "--days", "120", "--prometheus-url", server.URL, "--forecast"}, &out, &report)
	if err != nil || !strings.Contains(report.String(), "Hybrid: historical target 99.9%") || !strings.Contains(out.String(), "objective: 99.5\n") {
		t.Fatalf("%v\n%s\n%s", err, report.String(), out.String())
	}
}
