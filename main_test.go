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
}
