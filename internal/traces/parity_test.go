package traces

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-217 TEST-249

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/internal/runtime"
)

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-016

func TestParityTraceProjectionAndObservations(t *testing.T) {
	t.Parallel()
	record := runtime.CallRecord{
		CallID: "call-1", TraceID: "trace-1", Output: map[string]any{"ok": true},
		Accounting: runtime.Accounting{
			Result:   traceLedger(10, 2, 0, 4, 1, accounting.ExactCost(0.125, "profile")),
			Provider: traceLedger(10, 2, 0, 4, 1, accounting.ExactCost(0.125, "profile")),
		},
		Attempts: []runtime.AttemptRecord{
			{Number: 1, ConnectionID: "primary", ProviderUsed: true, Category: retry.CategoryParse, Retryable: true, Delay: 500 * time.Millisecond, Duration: 10 * time.Millisecond},
			{Number: 2, ConnectionID: "primary", ProviderUsed: true, Category: retry.CategorySuccess, Repair: true, Duration: 20 * time.Millisecond},
		},
		Cache: runtime.CacheFacts{Mode: cachekey.ModeCache, Status: "miss", OperationHash: "sha256:operation", Version: "v1", Written: true},
		Diagnostics: runtime.Diagnostics{BranchCaches: []runtime.BranchCache{{
			Branch: "original", GenerationTarget: runtime.ExecutionTarget{ConnectionID: "primary"}, Cache: runtime.CacheFacts{Status: "miss"},
		}}},
	}
	context := runtime.ObservabilityContext{OrganizationID: "org/unsafe", TaskID: "task 1", TaskSlug: "generate_questions", RunID: "run-1"}
	started := time.Date(2026, 7, 13, 1, 0, 0, 0, time.UTC)
	trace := Project(record, context, started, started.Add(time.Second), nil)
	if trace.Status != StatusSuccess || trace.CallID != "call-1" || trace.Accounting.Result.Usage.TotalTokens() != 17 || trace.Accounting.Result.Cost.Status != accounting.CostExact || !trace.UsedRepair {
		t.Fatalf("unexpected trace projection: %#v", trace)
	}
	wantKinds := []string{"cache.lookup", "provider.attempt", "retry.wait", "provider.attempt", "repair", "cache.write"}
	gotKinds := make([]string, 0, len(trace.Observations))
	for _, observation := range trace.Observations {
		gotKinds = append(gotKinds, observation.Kind)
	}
	if !reflect.DeepEqual(gotKinds, wantKinds) {
		t.Fatalf("observation sequence = %#v, want %#v", gotKinds, wantKinds)
	}
	artifacts, err := ArtifactProjections(trace, runtime.ParseFailureEvidence{Attempt: 1, RawResponse: `{"apiKey":"fake-secret","answer":"ok"}`})
	if err != nil {
		t.Fatalf("ArtifactProjections: %v", err)
	}
	if len(artifacts) != 2 || artifacts[0].Kind != ArtifactKindTrace || artifacts[1].Kind != ArtifactKindParseFailureResponse {
		t.Fatalf("unexpected artifact kinds: %#v", artifacts)
	}
	var wire struct {
		SchemaVersion string
		Diagnostics   struct{ BranchCaches []map[string]json.RawMessage }
	}
	if err := json.Unmarshal(artifacts[0].Content, &wire); err != nil || wire.SchemaVersion != "harden-llm.trace.v3" || len(wire.Diagnostics.BranchCaches) != 1 {
		t.Fatalf("invalid trace artifact: %s, err=%v", artifacts[0].Content, err)
	}
	entry := wire.Diagnostics.BranchCaches[0]
	var target runtime.ExecutionTarget
	var cache runtime.CacheFacts
	if len(entry) != 3 || string(entry["Branch"]) != `"original"` || json.Unmarshal(entry["GenerationTarget"], &target) != nil || target.ConnectionID != "primary" ||
		json.Unmarshal(entry["Cache"], &cache) != nil || cache.Status != "miss" {
		t.Fatalf("v3 branch-cache fields: %s", entry)
	}
	for _, artifact := range artifacts {
		if artifact.Key == "" || containsUnsafeObjectKey(artifact.Key) || string(artifact.Content) == "" {
			t.Fatalf("unsafe artifact projection: %#v", artifact)
		}
	}
	if artifacts[1].ArtifactID != "call-1-attempt-1-raw" || !strings.Contains(string(artifacts[1].Content), `"rawResponse":"[REDACTED]"`) {
		t.Fatalf("parse artifact is misattributed or unredacted: %s", artifacts[1].ArtifactID)
	}
}

func TestParityTraceFailureAndCacheHit(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 7, 13, 2, 0, 0, 0, time.UTC)
	failure := Project(runtime.CallRecord{CallID: "failed", TraceID: "trace-failed", Attempts: []runtime.AttemptRecord{{Number: 1, Category: retry.CategoryTimeout}}}, runtime.ObservabilityContext{}, started, started.Add(time.Second), contextDeadlineError{})
	if failure.Status != StatusTimeout || failure.LastErrorCategory != string(retry.CategoryTimeout) {
		t.Fatalf("unexpected failure trace: %#v", failure)
	}
	providerTimeout := Project(runtime.CallRecord{CallID: "failed-provider", TraceID: "trace-provider", Attempts: []runtime.AttemptRecord{{Number: 1, Category: retry.CategoryTimeout}}}, runtime.ObservabilityContext{}, started, started.Add(time.Second), &retry.ProviderError{Category: retry.CategoryTimeout})
	if providerTimeout.Status != StatusTimeout || providerTimeout.LastErrorCategory != string(retry.CategoryTimeout) {
		t.Fatalf("provider timeout trace mismatch: %#v", providerTimeout)
	}
	providerRetry := Project(runtime.CallRecord{
		CallID: "failed-provider-retry", TraceID: "trace-provider-retry",
		Attempts: []runtime.AttemptRecord{{Number: 1, Category: retry.CategoryProvider, Code: "provider_retry", ProviderRequestID: "req_fixture_0001"}},
	}, runtime.ObservabilityContext{}, started, started.Add(time.Second), &retry.ProviderError{Code: "provider_retry", ProviderRequestID: "req_fixture_0001"})
	if providerRetry.LastErrorCategory != string(retry.CategoryProvider) || providerRetry.LastErrorStatus != nil ||
		providerRetry.Attempts[0].ProviderRequestID != "req_fixture_0001" {
		t.Fatalf("provider retry trace mismatch: %#v", providerRetry)
	}
	serverFailure := Project(runtime.CallRecord{
		CallID: "failed-server", TraceID: "trace-server",
		Attempts: []runtime.AttemptRecord{{Number: 1, Category: retry.CategoryServer, Status: 503}},
	}, runtime.ObservabilityContext{}, started, started.Add(time.Second), &retry.ProviderError{Status: 503})
	if serverFailure.LastErrorStatus == nil || *serverFailure.LastErrorStatus != 503 {
		t.Fatalf("server status trace mismatch: %#v", serverFailure)
	}
	cacheHit := Project(runtime.CallRecord{CallID: "cached", TraceID: "trace-cached", Cache: runtime.CacheFacts{Mode: cachekey.ModeCache, Status: "hit", Served: true}}, runtime.ObservabilityContext{}, started, started, nil)
	if cacheHit.Status != StatusSuccess || !cacheHit.Cache.Served || cacheHit.ProviderInvoked {
		t.Fatalf("unexpected cache-hit trace: %#v", cacheHit)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-217
func TestRecoveryBoundaryAccountingCache(t *testing.T) {
	t.Parallel()
	trace := Project(runtime.CallRecord{
		CallID: "failed", TraceID: "trace-failed",
		Accounting: runtime.Accounting{Provider: runtime.Ledger{
			Usage: runtime.Usage{InputTokens: 11, OutputTokens: 3, Status: accounting.UsagePartial},
			Cost:  accounting.UnknownCost("partial_usage"),
		}},
		Attempts: []runtime.AttemptRecord{{Number: 1, ProviderUsed: true, Category: retry.CategoryNetwork}},
	}, runtime.ObservabilityContext{}, time.Unix(0, 0), time.Unix(1, 0), &retry.ProviderError{Category: retry.CategoryNetwork})
	if trace.Accounting.Provider.Usage.Status != accounting.UsagePartial || trace.Accounting.Provider.Usage.InputTokens != 11 || trace.Accounting.Provider.Cost.Status != accounting.CostUnknown || !trace.ProviderInvoked {
		t.Fatalf("partial failed-attempt accounting was not projected: %#v", trace.Accounting)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-228
func TestRecoveryIntegrityCacheWriteProjection(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		mode, lookup string
	}{
		{mode: string(cachekey.ModeCache), lookup: "miss"},
		{mode: string(cachekey.ModeRefresh), lookup: "refresh"},
	} {
		trace := Project(runtime.CallRecord{
			CallID: "call-write-failed", TraceID: "trace-write-failed", Output: "accepted",
			Cache: runtime.CacheFacts{Mode: cachekey.Mode(test.mode), Status: "write_failed", Written: false},
		}, runtime.ObservabilityContext{}, time.Unix(0, 0), time.Unix(1, 0), nil)
		if trace.Status != StatusSuccess || trace.Cache.Status != "write_failed" || len(trace.Observations) != 2 || trace.Observations[0].Kind != "cache.lookup" || trace.Observations[0].Outcome != test.lookup || trace.Observations[1].Kind != "cache.write" || trace.Observations[1].Outcome != "failure" {
			t.Fatalf("cache-write failure projection mode=%s = %#v", test.mode, trace)
		}
	}
}

func traceLedger(input, cacheRead, cacheCreation, output, reasoning int64, cost accounting.Cost) runtime.Ledger {
	usage, err := accounting.CompleteUsage(input, cacheRead, cacheCreation, output, reasoning)
	if err != nil {
		panic(err)
	}
	return runtime.Ledger{Usage: usage, Cost: cost}
}

type contextDeadlineError struct{}

func (contextDeadlineError) Error() string   { return "context deadline exceeded" }
func (contextDeadlineError) Timeout() bool   { return true }
func (contextDeadlineError) Temporary() bool { return false }
