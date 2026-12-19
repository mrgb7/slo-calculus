package config

import (
	"strings"
	"testing"
)

func TestDependencyScope(t *testing.T) {
	const service = `service: checkout
slis:
  - name: availability
    events:
      error_query: 'sum(rate(errors[{{.window}}]))'
      total_query: 'sum(rate(requests[{{.window}}]))'
dependencies:
  - {service: stock, type: hard, journey: purchase}
`
	for _, tc := range []struct {
		entry string
		valid bool
	}{
		{"service: stock, type: soft, journey: preview", true},
		{"service: stock, type: soft, journey: purchase", false},
		{"service: checkout, type: hard", false},
		{"service: notification, type: async-typo", false},
		{"service: notification, type: unknown", true},
	} {
		_, err := Read(strings.NewReader(service + "  - {" + tc.entry + "}\n"))
		if (err == nil) != tc.valid {
			t.Errorf("%s: unexpected validation result %v", tc.entry, err)
		}
	}
}
