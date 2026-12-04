package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-284

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestDiagnosticsMillisecondRoundTrip(t *testing.T) {
	t.Parallel()
	deadline := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	for _, effective := range []*time.Duration{nil, durationPointer(0), durationPointer(2 * time.Second)} {
		before := Diagnostics{
			Stage: "original.generate", Branch: "original", AttemptsUsed: 1, AttemptsRemaining: 2,
			Elapsed: 501 * time.Millisecond, TotalActualWait: 500 * time.Millisecond, DeadlineAt: &deadline,
			EffectiveTimeout: effective, BranchCaches: []BranchCache{{Branch: "original", Cache: CacheFacts{Status: "miss"}}},
		}
		encoded, err := json.Marshal(before)
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(encoded, &wire); err != nil {
			t.Fatal(err)
		}
		caches, _ := wire["branchCaches"].([]any)
		if len(caches) != 1 {
			t.Fatalf("expected one branch cache: %s", encoded)
		}
		firstCache, _ := caches[0].(map[string]any)
		if firstCache["Branch"] != "original" || firstCache["GenerationTarget"] == nil || firstCache["Cache"] == nil {
			t.Fatalf("branchCaches must preserve v3 trace keys: %s", encoded)
		}
		var after Diagnostics
		if err := json.Unmarshal(encoded, &after); err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("round-trip diagnostics=%#v want=%#v error=%v", after, before, err)
		}
	}

	var nilConfig *ConfigurationError
	if nilConfig.Error() == "" || nilConfig.Unwrap() != nil || (&ConfigurationError{}).Error() == "" {
		t.Fatal("nil or empty ConfigurationError must remain safe to format")
	}
}
