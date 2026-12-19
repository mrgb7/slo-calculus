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

func TestJointExport(t *testing.T) {
	// Each child fails 4/10000 requests. Two failures overlap, so the
	// measured union is 6/10000, versus ~8/10000 under independence.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.FormValue("start"))
		end, _ := strconv.Atoi(r.FormValue("end"))
		query := r.FormValue("query")
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[{"values":[`)
		for i := start; i <= end; i += 300 {
			if i > start {
				fmt.Fprint(w, ",")
			}
			value := 10000
			switch {
			case strings.Contains(query, "union"):
				value = 6
			case strings.Contains(query, "failed"):
				value = 4
			case strings.Contains(query, "parent_errors"):
				value = 6
			}
			fmt.Fprintf(w, `[%d,"%d"]`, i, value)
		}
		fmt.Fprint(w, `]}]}}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	const template = `service: %s
slis:
  - name: availability
    events:
      error_query: 'sum(rate(%s[{{.window}}]))'
      total_query: 'sum(rate(total[{{.window}}]))'
`
	for _, name := range []string{"checkout", "payment", "inventory"} {
		content := fmt.Sprintf(template, name, name+"_failed")
		if name == "checkout" {
			content = fmt.Sprintf(template, name, "parent_errors") + `    joint_error_query: 'sum(rate(union[{{.window}}]))'
dependencies:
  - {service: payment, type: hard, config: payment.yaml}
  - {service: inventory, type: hard, config: inventory.yaml}
`
		}
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for mode, want := range map[string]string{"independent": "99.5", "measured": "99.9"} {
		var out, report bytes.Buffer
		err := run(context.Background(), []string{"generate", "--input", filepath.Join(dir, "checkout.yaml"), "--days", "60", "--prometheus-url", server.URL, "--dependency-mode", mode}, &out, &report)
		if err != nil || !strings.Contains(out.String(), "objective: "+want+"\n") || strings.Contains(out.String(), "union") || !strings.Contains(out.String(), "parent_errors") {
			t.Fatalf("%s: %v\n%s\n%s", mode, err, report.String(), out.String())
		}
		budget := map[string]string{"independent": "79.98%", "measured": "60.00%"}[mode]
		joint, _, ok := strings.Cut(report.String(), "checkout / availability:")
		if !ok || !strings.Contains(joint, budget) {
			t.Fatalf("missing joint budget %s: %s", budget, report.String())
		}
	}
}

func TestQuantile(t *testing.T) {
	values := []float64{0, 1, 4, 10}
	for p, want := range map[float64]float64{0: 0, .5: 2.5, 1: 10} {
		if got := quantile(values, p); got != want {
			t.Fatalf("quantile %g: %g != %g", p, got, want)
		}
	}
}
