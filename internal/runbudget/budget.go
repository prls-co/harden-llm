// Package runbudget defines synchronous request budgets shared by the gateway,
// reference service and HTTP client. Admission and generation share one clock.
package runbudget

import "time"

const (
	Default            = 60 * time.Second
	MaximumRunDuration = 180 * time.Second
	// TransportMargin leaves time for the terminal event and recording tail.
	// It never adds to the provider's budget.
	TransportMargin = 15 * time.Second
)

// Reference returns the requested budget, subject to the deployment ceiling.
// Validate milliseconds before conversion to avoid duration overflow.
func Reference(ms int, ceiling time.Duration) (time.Duration, bool) {
	if ms < 0 || int64(ms) > ceiling.Milliseconds() {
		return 0, false
	}
	if ms == 0 {
		return min(Default, ceiling), true
	}
	return time.Duration(ms) * time.Millisecond, true
}
