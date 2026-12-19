// Package prophet runs the embedded model using an optional Python environment.
package prophet

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mrgb7/slo-calculus/internal/analysis"
)

//go:embed model.py
var script string

func interpreter() string {
	if path := os.Getenv("SLO_CALCULUS_PYTHON"); path != "" {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil {
		path := filepath.Join(home, ".local/share/slo-calculus/prophet/bin/python")
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return "python3"
}

// Forecast accepts validated daily aggregates ending at the exclusive UTC cutoff.
func Forecast(ctx context.Context, days []analysis.Day, end time.Time) ([]float64, error) {
	errors := make([]float64, len(days))
	for i, day := range days {
		errors[i] = day.ErrorSum / float64(day.Samples)
	}
	data, err := json.Marshal(map[string]any{
		"start":  end.AddDate(0, 0, -len(days)).Format(time.DateOnly),
		"errors": errors,
	})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, interpreter(), "-c", script)
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("Prophet failed (check SLO_CALCULUS_PYTHON and prophet installation): %w\n%s", err, stderr.String())
	}
	var ratios []float64
	if err := json.Unmarshal(out, &ratios); err != nil {
		return nil, fmt.Errorf("Prophet output: %w", err)
	}
	if len(ratios) != 2000 {
		return nil, fmt.Errorf("expected 2000 Prophet paths, got %d", len(ratios))
	}
	return ratios, nil
}
