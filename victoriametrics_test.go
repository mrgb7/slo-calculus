package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestVictoriaMetrics(t *testing.T) {
	bin := os.Getenv("VICTORIAMETRICS_BIN")
	if bin == "" {
		t.Skip("set VICTORIAMETRICS_BIN to the single-node VictoriaMetrics executable")
	}
	t.Setenv("PROMETHEUS_TOKEN", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	url := "http://" + addr
	cmd := exec.Command(bin, "-httpListenAddr="+addr, "-storageDataPath="+t.TempDir(),
		"-retentionPeriod=90d", "-search.disableCache", "-loggerLevel=WARN")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Signal(os.Interrupt)
		cmd.Wait()
	}()
	client := http.Client{Timeout: 10 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := client.Get(url + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("VictoriaMetrics did not become ready")
		}
		time.Sleep(100 * time.Millisecond)
	}

	// Each minute: 10,000 requests, 4 server errors, 60 slower than 500ms.
	// Include a warm-up minute for rate() at the first window boundary.
	end := time.Now().UTC().Truncate(24 * time.Hour).Unix()
	var data bytes.Buffer
	for i := int64(0); i <= 60*1440+1; i++ {
		ms := (end - (60*1440+1-i)*60) * 1000
		fmt.Fprintf(&data, `http_requests_total{service="checkout",status="200"} %d %d
http_requests_total{service="checkout",status="500"} %d %d
http_request_duration_seconds_count{service="checkout"} %d %d
http_request_duration_seconds_bucket{service="checkout",le="0.5"} %d %d
`, i*9996, ms, i*4, ms, i*10000, ms, i*9940, ms)
	}
	for _, path := range []string{"/api/v1/import/prometheus", "/internal/force_flush"} {
		resp, err := client.Post(url+path, "text/plain", &data)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Fatalf("%s: %s", path, resp.Status)
		}
	}
	var out, report bytes.Buffer
	err = run(context.Background(), []string{"generate", "--input", "examples/checkout.yaml",
		"--days", "60", "--prometheus-url", url}, &out, &report)
	t.Log(report.String())
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"99.942857", "99.142857"} {
		if !strings.Contains(out.String(), "objective: "+target+"\n") {
			t.Fatalf("expected %s in Sloth output:\n%s", target, out.String())
		}
	}
}
