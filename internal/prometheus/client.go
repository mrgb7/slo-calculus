// Package prometheus collects paired error and total rates from a query API.
package prometheus

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mrgb7/slo-calculus/internal/analysis"
	"github.com/mrgb7/slo-calculus/internal/config"
)

const step = 86400 / analysis.SamplesPerDay

// Collect uses seven-day chunks to stay below common query point limits.
func Collect(ctx context.Context, endpoint string, queries config.Events, end int64, days int) ([]analysis.Sample, error) {
	history := make([]analysis.Sample, days*analysis.SamplesPerDay)
	start := end - int64(days)*86400 + step
	for from := start; from <= end; from += 7 * 86400 {
		to := min(end, from+7*86400-step)
		bad, err := query(ctx, endpoint, queries.Error, from, to)
		if err != nil {
			return nil, fmt.Errorf("error_query: %w", err)
		}
		total, err := query(ctx, endpoint, queries.Total, from, to)
		if err != nil {
			return nil, fmt.Errorf("total_query: %w", err)
		}
		for t := from; t <= to; t += step {
			b, ok := bad[t]
			n, present := total[t]
			if !ok || !present {
				continue
			}
			if b < 0 || n < 0 || b > n {
				return nil, fmt.Errorf("invalid events at %d: errors %g total %g", t, b, n)
			}
			if n == 0 {
				continue
			}
			history[(t-start)/step] = analysis.Sample{Error: b / n, Total: n}
		}
	}
	return history, nil
}

func query(ctx context.Context, endpoint, expr string, from, to int64) (map[int64]float64, error) {
	form := url.Values{
		"query": {strings.ReplaceAll(expr, config.Window, "5m")},
		"start": {fmt.Sprint(from)},
		"end":   {fmt.Sprint(to)},
		"step":  {fmt.Sprint(step)},
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(endpoint, "/")+"/api/v1/query_range", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token := os.Getenv("PROMETHEUS_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	return decode(res)
}

func decode(res *http.Response) (map[int64]float64, error) {
	var reply struct {
		Status, Error string
		Warnings      []string
		Data          struct {
			ResultType string
			Result     []struct{ Values [][2]json.RawMessage }
		}
	}
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
		return nil, fmt.Errorf("%s: %w", res.Status, err)
	}
	if res.StatusCode != 200 || reply.Status != "success" || len(reply.Warnings) > 0 {
		return nil, fmt.Errorf("%s: %s %v", res.Status, reply.Error, reply.Warnings)
	}
	if reply.Data.ResultType != "matrix" || len(reply.Data.Result) > 1 {
		return nil, fmt.Errorf("expected a single aggregated range series")
	}
	values := map[int64]float64{}
	for _, series := range reply.Data.Result {
		for _, pair := range series.Values {
			var t int64
			var text string
			if json.Unmarshal(pair[0], &t) != nil || json.Unmarshal(pair[1], &text) != nil {
				return nil, fmt.Errorf("invalid Prometheus sample")
			}
			v, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, err
			}
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				values[t] = v
			}
		}
	}
	return values, nil
}
