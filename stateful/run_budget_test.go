package stateful

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-039

import (
	"strings"
	"testing"
)

// Use the real CPA TLS router, stream decoder and ordinary permit path.
// The ledger must see the requested budget less time already spent.
func TestReferencePermitBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		requested, want int
	}{
		{"default", 0, 60000}, {"original", 60000, 60000}, {"extended", 180000, 180000}, {"excess", 180001, 0}, {"negative", -1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, calls, _ := referenceUncertaintyService(t, nil, "completed")
			input := uncertaintyRunInput()
			input.ModelID = "gpt-6-luna"
			input.ReasoningEffort = "highest"
			input.TimeoutMS = tc.requested
			out, _, err := service.Run(t.Context(), strings.Repeat("a", 64), input)
			if tc.want == 0 {
				if err == nil || calls.Load() != 0 || len(store.queued) != 0 {
					t.Fatal("invalid budget admitted")
				}
				return
			}
			if err != nil || out.Output != "OK" || calls.Load() != 1 || len(store.observations) != 1 {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
			budget := store.observations[0].Outcome.GenerationBudgetMS
			if budget > int64(tc.want) || budget < int64(tc.want-5000) {
				t.Fatalf("permit has %dms for %dms request", budget, tc.requested)
			}
		})
	}
}
