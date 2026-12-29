package admission

import "time"

// Controller holds deterministic pacing, quota-window, cooldown, probe, and restriction state.
type Controller struct {
	Policy                         Policy
	Rate, BurstLeft, Successes     int
	Epoch, NextStart, NextEligible time.Time
	Cooling, Probing, Paused       bool
	ProbeDelay                     time.Duration
	WindowStart                    time.Time
	WindowStarts                   int
}

func NewController(p Policy) Controller {
	return Controller{Policy: p, Rate: p.StartRate, BurstLeft: p.Burst, ProbeDelay: 2 * time.Second}
}

func (c *Controller) CanStart(now time.Time, active int) bool {
	if c.Paused || active >= c.Policy.Concurrency || c.Probing {
		return false
	}
	if c.Cooling {
		return !now.Before(c.NextEligible)
	}
	return c.WindowWait(now).IsZero() && (c.BurstLeft > 0 || !now.Before(c.NextStart))
}

func (c *Controller) WindowWait(now time.Time) time.Time {
	if c.Policy.WindowRequests > 0 && c.WindowStarts >= c.Policy.WindowRequests && now.Before(c.WindowStart.Add(c.Policy.WindowDuration)) {
		return c.WindowStart.Add(c.Policy.WindowDuration)
	}
	return time.Time{}
}

func (c *Controller) Start(now time.Time) {
	if c.Policy.WindowRequests > 0 {
		if c.WindowStart.IsZero() || !now.Before(c.WindowStart.Add(c.Policy.WindowDuration)) {
			if !c.WindowStart.IsZero() {
				c.BurstLeft = c.Policy.Burst
			}
			c.WindowStart, c.WindowStarts = now, 0
		}
		c.WindowStarts++
	}
	if c.Epoch.IsZero() {
		c.Epoch = now
	}
	if c.Cooling {
		c.Probing = true
		return
	}
	interval := time.Second / time.Duration(c.Rate)
	if c.BurstLeft > 0 {
		c.BurstLeft--
		c.NextStart = now.Add(interval)
		return
	}
	if oldest := now.Add(-time.Duration(c.Policy.Burst-1) * interval); c.NextStart.Before(oldest) {
		c.NextStart = oldest
	}
	c.NextStart = c.NextStart.Add(interval)
}

func (c *Controller) Success(now time.Time) {
	if c.Probing {
		c.Cooling, c.Probing, c.Epoch, c.NextEligible = false, false, now, time.Time{}
		c.BurstLeft, c.NextStart, c.ProbeDelay, c.Successes = 0, now, 2*time.Second, 0
	}
	if c.Successes++; c.Successes >= 100 {
		c.Rate, c.Successes = min(c.Policy.MaximumRate, c.Rate*2), 0
	}
}

func (c *Controller) Throttle(now time.Time, delay time.Duration) {
	if !c.Cooling {
		c.Rate, c.Successes = max(1, c.Rate/2), 0
	}
	if c.Probing {
		c.Probing, c.ProbeDelay = false, min(time.Minute, c.ProbeDelay*2)
	}
	c.Cooling = true
	next := now.Add(delay)
	if delay <= 0 {
		next = now.Add(c.ProbeDelay)
		if est := c.Epoch.Add(c.Policy.RefillEstimate); est.After(next) {
			next = est
		}
	}
	if next.After(c.NextEligible) {
		c.NextEligible = next
	}
}

func (c *Controller) Complete(now, dispatched, reserved time.Time, probe bool, kind string, delay time.Duration) {
	refundWindow := func() {
		if c.Policy.WindowRequests > 0 && !reserved.Before(c.WindowStart) && c.WindowStarts > 0 {
			c.WindowStarts--
		}
	}
	throttle := func(d time.Duration) {
		if dispatched.Before(c.Epoch) {
			return
		}
		probing := c.Probing
		if !probe {
			c.Probing = false
		}
		c.Throttle(now, d)
		if !probe {
			c.Probing = probing
		}
	}
	switch kind {
	case KindNeverDispatched:
		refundWindow()
		if probe {
			c.Probing = false
		}
		return
	case KindRejected:
		refundWindow()
		throttle(delay)
	case KindTerminalThrottle:
		throttle(delay)
	case KindFailed, KindUnconfirmed:
		if delay > 0 {
			throttle(delay)
		}
	case KindCompleted:
		if !c.Cooling || probe {
			c.Success(now)
			if probe {
				c.Epoch = dispatched
			}
		}
	case KindPolicy:
		c.Paused = true
	}
	if probe && c.Probing && kind != KindCompleted && kind != KindRejected {
		c.Throttle(now, 0)
	}
}
