// Package admission owns single-process concurrency, quota-window, cooldown,
// account restriction, and per-scope round-robin admission gating using only
// the Go standard library.
package admission

import (
	"fmt"
	"time"
)

// Policy configures CPA shared-account admission bounds and pacing.
type Policy struct {
	Concurrency, Burst, StartRate, MaximumRate int
	RefillEstimate                             time.Duration
	WindowRequests                             int
	WindowDuration                             time.Duration
	RecoveryJitterMS                           int `json:",omitempty"`
}

func DefaultPolicy() Policy {
	return Policy{
		Concurrency: 128, Burst: 200, StartRate: 100, MaximumRate: 200,
		RefillEstimate: 61 * time.Second, WindowRequests: 200, WindowDuration: 61 * time.Second,
	}
}

func (p Policy) Validate() error {
	if p.Concurrency < 1 || p.Concurrency > 1000 || p.Burst < 1 || p.Burst > 1000 ||
		p.StartRate < 1 || p.MaximumRate < p.StartRate || p.MaximumRate > 1000 ||
		p.RefillEstimate < time.Second || p.RefillEstimate > time.Hour ||
		p.RecoveryJitterMS < 0 || p.RecoveryJitterMS > 1000 ||
		p.WindowRequests < 0 || p.WindowRequests > 1000 ||
		(p.WindowRequests > 0 && (p.WindowDuration < time.Second || p.WindowDuration > time.Hour)) {
		return fmt.Errorf("admission: invalid policy")
	}
	return nil
}
