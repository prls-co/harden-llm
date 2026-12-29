package stateful

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-039

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestReferencePermitBudget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		requested, want int
	}{
		{"default", 0, 60000}, {"original", 60000, 60000}, {"extended", 180000, 180000}, {"excess", 180001, 0}, {"negative", -1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			service, gate, calls, _ := referenceUncertaintyService(t, nil, "completed", slog.New(slog.NewJSONHandler(&logs, nil)))
			input := uncertaintyRunInput()
			input.ModelID = "gpt-6-luna"
			input.ReasoningEffort = "highest"
			input.TimeoutMS = tc.requested
			out, _, err := service.Run(t.Context(), strings.Repeat("a", 64), input)
			if tc.want == 0 {
				if err == nil || calls.Load() != 0 || gate.Snapshot().Active != 0 {
					t.Fatal("invalid budget admitted")
				}
				return
			}
			if err != nil || out.Output != "OK" || calls.Load() != 1 || gate.Snapshot().Active != 0 {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
			var budget int64
			for _, rec := range diagnosticLogRecords(t, logs.Bytes()) {
				if rec["msg"] == "ordinary CPA dispatch observed" {
					budget = int64(rec["generation_budget_ms"].(float64))
				}
			}
			if budget > int64(tc.want) || budget < int64(tc.want-5000) {
				t.Fatalf("dispatch budget has %dms for %dms request", budget, tc.requested)
			}
		})
	}
}
