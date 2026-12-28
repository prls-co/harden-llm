package runbudget

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-039

import (
	"context"
	"math"
	"testing"
	"testing/synctest"
	"time"
)

func TestReferenceDeadline(t *testing.T) {
	for _, tc := range []struct {
		ms                      int
		ceiling, finished, want int
	}{
		{60000, 180000, 142214, 60000}, {0, 180000, 142214, 60000},
		{0, 30000, 142214, 30000}, {180000, 180000, 142214, 142214},
		{180000, 180000, 180001, 180000}, {180001, 180000, 0, 0},
		{180000, 60000, 0, 0}, {math.MaxInt, 180000, 0, 0}, {-1, 180000, 0, 0},
	} {
		synctest.Test(t, func(t *testing.T) {
			duration, ok := Reference(tc.ms, time.Duration(tc.ceiling)*time.Millisecond)
			if ok != (tc.want > 0) {
				t.Fatalf("budget=%d ceiling=%d accepted=%v", tc.ms, tc.ceiling, ok)
			}
			if !ok {
				return
			}
			started := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), duration)
			defer cancel()
			select {
			case <-ctx.Done():
				if tc.want == tc.finished {
					t.Error("lost timely terminal")
				}
			case <-time.After(time.Duration(tc.finished) * time.Millisecond):
				if tc.want != tc.finished {
					t.Error("accepted late terminal")
				}
			}
			if elapsed := time.Since(started).Milliseconds(); elapsed != int64(tc.want) {
				t.Errorf("budget=%d elapsed=%d want=%d", tc.ms, elapsed, tc.want)
			}
		})
	}
}
