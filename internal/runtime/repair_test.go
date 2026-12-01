package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-008 TEST-009 TEST-214 TEST-215 TEST-244 TEST-245

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

func answerOKCall(model string) Call {
	return Call{
		CallType: "structured", ModelID: model,
		Schema: json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`),
		ValidateStructured: func(value any) error {
			if object, ok := value.(map[string]any); !ok || object["answer"] != "ok" {
				return errors.New("answer must be ok string")
			}
			return nil
		},
	}
}

func TestStructuredRepair(t *testing.T) {
	t.Run("execute loop consumes shared attempt budget", func(t *testing.T) {
		executor := &repairSequenceExecutor{}
		record, err := Execute(
			context.Background(), executor, answerOKCall("fixture-model"), retry.Config{Policy: retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{"network", "rate_limit", "server_error", "empty_response"}, JSONRepair: retry.DefaultPolicy().JSONRepair, Backoff: retry.Backoff{BaseDelayMS: 500, MaxDelayMS: 8000}}, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: Connection{ID: "primary"}},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "operation-v2"},
				CallID:  "call", TraceID: "trace",
			})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(record.Output, map[string]any{"answer": "ok"}) {
			t.Fatalf("repair output = %#v", record.Output)
		}
		if executor.prepares != 2 || executor.executes != 2 || len(record.Attempts) != 2 || !record.Attempts[1].Repair {
			t.Fatalf("repair counts/attempts = %d/%d/%#v", executor.prepares, executor.executes, record.Attempts)
		}
		providerUsage := record.Accounting.Provider.Usage
		if providerUsage.InputTokens != 18 || providerUsage.OutputTokens != 5 || providerUsage.TotalTokens() != 23 {
			t.Fatalf("repair provider usage was not accumulated: %#v", providerUsage)
		}
		if record.Accounting.Result.Usage.TotalTokens() != 13 || record.ResultSource.Kind != ResultSourceProvider || record.ResultSource.AttemptNumber != 2 {
			t.Fatalf("result accounting/source = %#v / %#v", record.Accounting.Result, record.ResultSource)
		}
	})

	t.Run("repair preserves selected connection and credential", func(t *testing.T) {
		executor := &repairSequenceExecutor{}
		_, err := Execute(
			context.Background(), executor, answerOKCall("primary-model"), retry.Config{Policy: retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{}, JSONRepair: retry.DefaultPolicy().JSONRepair, Backoff: retry.Backoff{BaseDelayMS: 500, MaxDelayMS: 8000}}, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: Connection{ID: "primary"}, Credential: Credential{APIKey: "primary-credential"}},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "operation-v2"},
				CallID:  "call", TraceID: "trace",
			})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(executor.connections, []string{"primary", "primary"}) {
			t.Fatalf("prepared connections = %#v", executor.connections)
		}
		if !reflect.DeepEqual(executor.credentials, []string{"primary-credential", "primary-credential"}) {
			t.Fatalf("prepared credentials = %#v", executor.credentials)
		}
	})

	t.Run("terminal parse failure preserves billable accounting", func(t *testing.T) {
		executor := partialFailureExecutor{}
		record, err := Execute(
			context.Background(), executor, Call{CallType: "structured", ModelID: "fixture-model", Schema: json.RawMessage(`{"type":"object"}`), ValidateStructured: func(any) error { return nil }}, retry.Config{Policy: retry.Policy{MaxAttempts: 1, RetryOn: []retry.Category{}, JSONRepair: retry.DefaultPolicy().JSONRepair, Backoff: retry.Backoff{BaseDelayMS: 500, MaxDelayMS: 8000}}}, Invocation{
				Binding: ResolvedConnection{Connection: Connection{ID: "primary"}},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "operation-v2"},
				CallID:  "call", TraceID: "trace",
			})
		if err == nil {
			t.Fatal("terminal provider parse failure was accepted")
		}
		if record.Accounting.Provider.Usage != fixtureLedger(7, 3, accounting.ExactCost(0.25, "reported")).Usage {
			t.Fatalf("partial usage was lost: %#v", record.Accounting.Provider.Usage)
		}
		if record.Accounting.Provider.Cost != accounting.ExactCost(0.25, "reported") {
			t.Fatalf("partial cost was lost: %#v", record.Accounting.Provider.Cost)
		}
		if record.ParseFailureEvidence.Attempt != 1 || record.ParseFailureEvidence.RawResponse != "not-json" {
			t.Fatalf("parse failure evidence was lost: %+v", record.ParseFailureEvidence)
		}
	})
}

func TestExecutionIdentityAndGlobalAttemptBudget(t *testing.T) {
	// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-057
	t.Parallel()

	executor := newScriptedExecutor(t, "v1",
		scriptedAttempt{
			result: ProviderResult{ProviderDispatched: true},
			err:    &retry.ProviderError{Code: "ECONNRESET", Err: errors.New("connection reset"), Category: retry.CategoryNetwork},
		},
		scriptedAttempt{result: ProviderResult{
			ProviderDispatched: true, Output: "selected-result",
			Accounting: fixtureLedger(2, 1, accounting.ExactCost(0.01, "reported")),
		}},
	)
	record, err := Execute(
		context.Background(), executor, Call{CallType: "text", ModelID: "selected-model"}, retry.Config{Policy: retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{"network"}, JSONRepair: retry.DefaultPolicy().JSONRepair, Backoff: retry.Backoff{BaseDelayMS: 500, MaxDelayMS: 8000}}}, Invocation{
			Binding: ResolvedConnection{Connection: Connection{ID: "primary", Provider: "selected-provider", APIInferenceType: "selected-protocol", BaseURL: "https://selected.example/v1"}},
			Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "operation-v2"},
			CallID:  "call", TraceID: "trace",
		})
	if err != nil {
		t.Fatal(err)
	}
	if record.SelectedTarget.ConnectionID != "primary" || record.SelectedTarget.ModelID != "selected-model" {
		t.Fatalf("selected target = %#v", record.SelectedTarget)
	}
	if len(record.Attempts) != 2 || record.Attempts[0].Number != 1 || record.Attempts[1].Number != 2 {
		t.Fatalf("global attempts = %#v", record.Attempts)
	}
	if !record.Attempts[0].ProviderUsed || !record.Attempts[1].ProviderUsed ||
		record.Attempts[0].Target.ModelID != "selected-model" || record.Attempts[1].Target.ModelID != "selected-model" {
		t.Fatalf("attempt targets/lifecycle = %#v", record.Attempts)
	}
	if record.ResultSource.Kind != ResultSourceProvider || record.ResultSource.AttemptNumber != 2 ||
		record.ResultSource.Producer == nil || record.ResultSource.Producer.ConnectionID != "primary" || record.ResultSource.Producer.ModelID != "selected-model" {
		t.Fatalf("result source = %#v", record.ResultSource)
	}
	if executor.executes != 2 || record.Accounting.Result.Usage.TotalTokens() != 3 || record.Accounting.Provider.Usage.TotalTokens() != 3 {
		t.Fatalf("execution/accounting = %d %#v", executor.executes, record.Accounting)
	}
}

func fixtureOperation(connection Connection, modelID, version string) cachekey.Operation {
	return cachekey.Operation{
		SchemaVersion: cachekey.OperationSchemaVersion, Protocol: connection.APIInferenceType,
		Endpoint: cachekey.Endpoint{Identity: connection.BaseURL, Method: "POST", Path: "/run"},
		Model:    modelID, Payload: map[string]any{}, SemanticHeaders: map[string]any{},
		ResponseProjection: cachekey.ResponseProjection{Provider: connection.Provider, Kind: "fixture", Version: version},
	}
}

type repairSequenceExecutor struct {
	prepares    int
	executes    int
	connections []string
	credentials []string
}

func (executor *repairSequenceExecutor) Prepare(_ context.Context, connection Connection, credential Credential, call Call) (PreparedOperation, error) {
	executor.prepares++
	executor.connections = append(executor.connections, connection.ID)
	executor.credentials = append(executor.credentials, credential.APIKey)
	return PreparedOperation{
		Operation: cachekey.Operation{
			SchemaVersion: cachekey.OperationSchemaVersion,
			Protocol:      "fixture", Endpoint: cachekey.Endpoint{Identity: "https://example.com:443", Method: "POST", Path: "/run"},
			Model: "fixture", Payload: map[string]any{"repair": call.Repair != nil},
			SemanticHeaders: map[string]any{}, ResponseProjection: cachekey.ResponseProjection{Provider: "fixture", Kind: "fixture", Version: "v1"},
		},
		Opaque: call.Repair != nil,
	}, nil
}

func (executor *repairSequenceExecutor) Execute(_ context.Context, operation PreparedOperation) (ProviderResult, error) {
	executor.executes++
	if operation.Opaque == true {
		return ProviderResult{ProviderDispatched: true,
			Output:     map[string]any{"answer": "ok"},
			Accounting: fixtureLedger(10, 3, accounting.UnavailableCost()),
		}, nil
	}
	return ProviderResult{ProviderDispatched: true,
		Output:     map[string]any{"answer": float64(42)},
		Accounting: fixtureLedger(8, 2, accounting.UnavailableCost()),
	}, nil
}

type partialFailureExecutor struct{}

func (partialFailureExecutor) Prepare(context.Context, Connection, Credential, Call) (PreparedOperation, error) {
	return PreparedOperation{Operation: cachekey.Operation{
		SchemaVersion:      cachekey.OperationSchemaVersion,
		Protocol:           "fixture",
		Endpoint:           cachekey.Endpoint{Identity: "https://example.com:443", Method: "POST", Path: "/run"},
		Model:              "fixture",
		Payload:            map[string]any{},
		SemanticHeaders:    map[string]any{},
		ResponseProjection: cachekey.ResponseProjection{Provider: "fixture", Kind: "fixture", Version: "v1"},
	}}, nil
}

func (partialFailureExecutor) Execute(context.Context, PreparedOperation) (ProviderResult, error) {
	return ProviderResult{ProviderDispatched: true,
		Accounting: fixtureLedger(7, 3, accounting.ExactCost(0.25, "reported")),
	}, &retry.ProviderError{Err: errors.New("invalid structured output"), Category: retry.CategoryParse, RawResponse: "not-json"}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-205
func TestRecoveryExecution(t *testing.T) {
	t.Run("repair identity survives transient failure", func(t *testing.T) {
		executor := &recoveryExecutor{failures: []error{nil, &retry.ProviderError{Status: 503}, nil}}
		connection := Connection{ID: "primary", Provider: "fixture", APIInferenceType: "responses", BaseURL: "https://example.test"}
		record, err := Execute(
			context.Background(), executor, answerOKCall("selected-model"), retry.Config{Policy: retry.Policy{MaxAttempts: 3, RetryOn: []retry.Category{"server_error"}, JSONRepair: retry.DefaultPolicy().JSONRepair, Backoff: retry.Backoff{BaseDelayMS: 500, MaxDelayMS: 8000}}, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: connection},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
				CallID:  "call", TraceID: "trace",
			})
		if err != nil || len(record.Attempts) != 3 || executor.prepares != 2 {
			t.Fatalf("recovery=%#v prepares=%d error=%v", record, executor.prepares, err)
		}
		if !record.Attempts[1].Repair || !record.Attempts[2].Repair || !reflect.DeepEqual(executor.dispatched[1].Repair, executor.dispatched[2].Repair) {
			t.Fatalf("repair context/identity reset: attempts=%#v dispatched=%#v", record.Attempts, executor.dispatched)
		}
		wantTransportRetryOf := []int{0, 0, 2}
		for index, attempt := range record.Attempts {
			if attempt.Number != index+1 || attempt.Target.ModelID != "selected-model" || !attempt.ProviderUsed ||
				attempt.TransportRetryOf != wantTransportRetryOf[index] {
				t.Errorf("incorrect dispatched facts: %#v", attempt)
			}
		}
		if record.ResultSource.AttemptNumber != 3 || record.ResultSource.Producer == nil || record.ResultSource.Producer.ModelID != "selected-model" {
			t.Errorf("incorrect producer: %#v", record.ResultSource)
		}
	})
	t.Run("disabled network failure does not choose another target", func(t *testing.T) {
		executor := &recoveryExecutor{failures: []error{&retry.ProviderError{Code: "ECONNRESET"}, nil}}
		record, err := Execute(
			context.Background(), executor, Call{CallType: "text", ModelID: "selected-model"}, retry.Config{Policy: retry.Policy{MaxAttempts: 3, RetryOn: []retry.Category{}, JSONRepair: retry.DefaultPolicy().JSONRepair, Backoff: retry.Backoff{BaseDelayMS: 500, MaxDelayMS: 8000}}, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: Connection{ID: "primary"}},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
				CallID:  "call", TraceID: "trace",
			})
		if err == nil || len(executor.dispatched) != 1 || len(record.Attempts) != 1 {
			t.Fatalf("disabled recovery routed elsewhere: record=%#v dispatched=%d error=%v", record, len(executor.dispatched), err)
		}
	})
	t.Run("server minimum cannot fit deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		executor := &recoveryExecutor{failures: []error{&retry.ProviderError{Status: 503, RetryAfter: time.Hour}, nil}}
		waits := 0
		record, err := Execute(
			ctx, executor, Call{CallType: "text", ModelID: "fixture-model"}, retry.Config{Policy: retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{"server_error"}, Backoff: retry.Backoff{BaseDelayMS: 1, MaxDelayMS: 1}}, Wait: func(context.Context, time.Duration) error { waits++; return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: Connection{ID: "primary"}},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
				CallID:  "call", TraceID: "trace",
			})
		if !errors.Is(err, context.DeadlineExceeded) || len(record.Attempts) != 1 || waits != 0 {
			t.Fatalf("server deadline exceeded: record=%#v waits=%d error=%v", record, waits, err)
		}
	})
}

type recoveryExecutor struct {
	prepares   int
	dispatched []Call
	failures   []error
}

func (executor *recoveryExecutor) Prepare(_ context.Context, connection Connection, _ Credential, call Call) (PreparedOperation, error) {
	executor.prepares++
	return PreparedOperation{Operation: fixtureOperation(connection, call.ModelID, "v1"), Opaque: call}, nil
}
func (executor *recoveryExecutor) Execute(_ context.Context, operation PreparedOperation) (ProviderResult, error) {
	call := operation.Opaque.(Call)
	executor.dispatched = append(executor.dispatched, call)
	index := len(executor.dispatched) - 1
	if index < len(executor.failures) && executor.failures[index] != nil {
		return ProviderResult{ProviderDispatched: true}, executor.failures[index]
	}
	if call.CallType == "text" {
		return ProviderResult{ProviderDispatched: true, Output: "ok"}, nil
	}
	if call.Repair == nil {
		return ProviderResult{ProviderDispatched: true, Output: map[string]any{"answer": 42}}, nil
	}
	return ProviderResult{ProviderDispatched: true, Output: map[string]any{"answer": "ok"}}, nil
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-205
func TestRecoveryExecutionBounds(t *testing.T) {
	connection := Connection{ID: "selected", Provider: "fixture", APIInferenceType: "responses", BaseURL: "https://example.test"}
	credential := Credential{}
	for _, test := range []struct{ budget, wantAttempts int }{{1, 1}, {2, 2}, {10, 3}} {
		t.Run(fmt.Sprintf("configured repair stages under budget %d", test.budget), func(t *testing.T) {
			executor := &recoveryExecutor{}
			policy := retry.DefaultPolicy()
			policy.MaxAttempts = test.budget
			policy.Backoff = retry.Backoff{}
			record, err := Execute(context.Background(), executor, Call{CallType: "structured", ModelID: "selected-model", Schema: []byte(`{"type":"object"}`), ValidateStructured: func(any) error { return errors.New("still invalid") }}, retry.Config{Policy: policy, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: connection, Credential: credential},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
				CallID:  "call", TraceID: "trace",
			})
			if err == nil || len(record.Attempts) != test.wantAttempts || len(executor.dispatched) != test.wantAttempts || executor.prepares != test.wantAttempts {
				t.Fatalf("budget=%d attempts=%d record=%#v prepares=%d calls=%d error=%v", test.budget, test.wantAttempts, record, executor.prepares, len(executor.dispatched), err)
			}
			if record.Output != nil || record.ResultSource.Kind != ResultSourceNone {
				t.Fatalf("invalid output exposed: %#v", record)
			}
			wantStages := []string{stageOriginalGenerate, stageOriginalRepairInitial, stageOriginalRepairEscalate}
			for i, a := range record.Attempts {
				if a.Number != i+1 || a.Repair != (i > 0) || a.Target.ModelID != "selected-model" || a.Stage != wantStages[i] || a.Number > test.budget {
					t.Fatalf("wrong attempt facts: %#v", a)
				}
			}
		})
	}
	t.Run("success and cache hit", func(t *testing.T) {
		executor := &recoveryExecutor{}
		cache := &singleEntryCache{}
		call := Call{CallType: "text", ModelID: "selected-model", WebSearch: true}
		config := retry.Config{Policy: retry.DefaultPolicy()}
		fresh, err := Execute(context.Background(), executor, call, config, Invocation{
			Binding: ResolvedConnection{Connection: connection, Credential: credential},
			Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "v1"},
			CallID:  "fresh", TraceID: "trace",
		})
		if err != nil || len(fresh.Attempts) != 1 || !fresh.Cache.Written {
			t.Fatalf("fresh record=%#v error=%v", fresh, err)
		}
		cache.found = true
		cached, err := Execute(context.Background(), executor, call, config, Invocation{
			Binding: ResolvedConnection{Connection: connection, Credential: credential},
			Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "v1"},
			CallID:  "cached", TraceID: "trace",
		})
		if err != nil || len(cached.Attempts) != 0 || len(executor.dispatched) != 1 || !cached.Cache.Served || cached.ResultSource.Kind != ResultSourceCache || !reflect.DeepEqual(cached.ResultSource.Producer, fresh.ResultSource.Producer) {
			t.Fatalf("cache record=%#v calls=%d error=%v", cached, len(executor.dispatched), err)
		}
		if !reflect.DeepEqual(cached.Accounting.Provider, accounting.EmptyLedger()) {
			t.Fatalf("cache hit billed provider: %#v", cached.Accounting)
		}
	})
	t.Run("canceled before preparation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		executor := &recoveryExecutor{}
		record, err := Execute(ctx, executor, Call{CallType: "text", ModelID: "selected-model"}, retry.Config{Policy: retry.DefaultPolicy()}, Invocation{
			Binding: ResolvedConnection{Connection: connection, Credential: credential},
			Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
			CallID:  "call", TraceID: "trace",
		})
		if !errors.Is(err, context.Canceled) || executor.prepares != 0 || len(executor.dispatched) != 0 || len(record.Attempts) != 0 {
			t.Fatalf("canceled call=%#v prepares=%d error=%v", record, executor.prepares, err)
		}
	})
	t.Run("cancellation during wait prevents next call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		executor := &recoveryExecutor{failures: []error{&retry.ProviderError{Status: 503}}}
		record, err := Execute(ctx, executor, Call{CallType: "text", ModelID: "selected-model"}, retry.Config{Policy: retry.DefaultPolicy(), Wait: func(context.Context, time.Duration) error { cancel(); return nil }}, Invocation{
			Binding: ResolvedConnection{Connection: connection, Credential: credential},
			Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
			CallID:  "call", TraceID: "trace",
		})
		if !errors.Is(err, context.Canceled) || len(executor.dispatched) != 1 || len(record.Attempts) != 1 {
			t.Fatalf("post-wait cancellation=%#v error=%v", record, err)
		}
	})
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-217
func TestRecoveryBoundaryAccountingCache(t *testing.T) {
	t.Parallel()
	connection := Connection{ID: "selected", Provider: "fixture", APIInferenceType: "responses", BaseURL: "https://example.test"}
	credential := Credential{}
	policy := retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{retry.CategoryNetwork}, Backoff: retry.Backoff{}}
	cache := &singleEntryCache{}
	executor := newScriptedExecutor(t, "v3",
		scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: fixtureLedger(11, 3, accounting.ExactCost(0.1, "reported"))}, err: &retry.ProviderError{Category: retry.CategoryNetwork, Code: "ECONNRESET"}},
		scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Output: "accepted", Accounting: fixtureLedger(17, 5, accounting.ExactCost(0.2, "reported"))}},
	)
	record, err := Execute(context.Background(), executor, Call{CallType: "text", ModelID: "selected-model"}, retry.Config{Policy: policy, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
		Binding: ResolvedConnection{Connection: connection, Credential: credential},
		Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "operation-v2"},
		CallID:  "call", TraceID: "trace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if record.Accounting.Provider.Usage.InputTokens != 28 || record.Accounting.Provider.Usage.OutputTokens != 8 || record.Accounting.Provider.Cost.Status != accounting.CostExact || record.Accounting.Provider.Cost.KnownSubtotalUSD != 0.3 {
		t.Fatalf("provider ledger totals = %#v", record.Accounting.Provider)
	}
	if record.Accounting.Result.Usage.InputTokens != 17 || record.Accounting.Result.Usage.OutputTokens != 5 || record.Accounting.Result.Cost != accounting.ExactCost(0.2, "reported") || !record.Cache.Written {
		t.Fatalf("result ledger/cache = %#v / %#v", record.Accounting.Result, record.Cache)
	}

	cache.found = true
	hitExecutor := newScriptedExecutor(t, "v3")
	hit, err := Execute(context.Background(), hitExecutor, Call{CallType: "text", ModelID: "selected-model"}, retry.Config{Policy: policy}, Invocation{
		Binding: ResolvedConnection{Connection: connection, Credential: credential},
		Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "operation-v2"},
		CallID:  "hit", TraceID: "trace",
	})
	if err != nil || !hit.Cache.Served || hitExecutor.executes != 0 || hit.Accounting.Provider.Usage.Status != accounting.UsageUnavailable {
		t.Fatalf("cache replay = %#v executes=%d error=%v", hit, hitExecutor.executes, err)
	}

	invalid := newScriptedExecutor(t, "v3",
		scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: fixtureLedger(11, 3, accounting.ExactCost(0.1, "reported"))}, err: &retry.ProviderError{Category: retry.CategoryNetwork}},
		scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Output: "must not publish", Accounting: Ledger{Usage: Usage{InputTokens: -1, Status: accounting.UsagePartial}, Cost: accounting.UnavailableCost()}}},
	)
	failed, err := Execute(context.Background(), invalid, Call{CallType: "text", ModelID: "selected-model"}, retry.Config{Policy: policy, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
		Binding: ResolvedConnection{Connection: connection, Credential: credential},
		Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "operation-v2"},
		CallID:  "invalid", TraceID: "trace",
	})
	var providerErr *retry.ProviderError
	if err == nil || !errors.As(err, &providerErr) || providerErr.Code != "ACCOUNTING_INVALID" || failed.Accounting.Provider.Usage.InputTokens != 11 || failed.Output != nil {
		t.Fatalf("invalid accounting transition = %#v / %v", failed, err)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-226
func TestRecoveryIntegrityAccounting(t *testing.T) {
	t.Parallel()
	connection := Connection{ID: "selected", Provider: "fixture", APIInferenceType: "responses", BaseURL: "https://example.test"}
	credential := Credential{}
	measuredUsage, err := accounting.CompleteUsage(2, 0, 0, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	measured := Ledger{Usage: measuredUsage, Cost: accounting.ExactCost(0.01, "reported")}
	empty := accounting.EmptyLedger()
	policy := retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{retry.CategoryNetwork}, Backoff: retry.Backoff{}}
	run := func(t *testing.T, executor *scriptedExecutor, call Call, selectedPolicy retry.Policy) (CallRecord, error) {
		t.Helper()
		call.ModelID = "selected-model"
		return Execute(context.Background(), executor, call, retry.Config{Policy: selectedPolicy, Wait: func(context.Context, time.Duration) error { return nil }}, Invocation{
			Binding: ResolvedConnection{Connection: connection, Credential: credential},
			Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "operation-v2"},
			CallID:  "call", TraceID: "trace",
		})
	}

	for _, tc := range []struct {
		name          string
		first, second Ledger
		wantResult    Ledger
	}{
		{"unknown dispatched work remains partial after measured success", empty, measured, measured},
		{"measured then unknown has the same aggregate coverage", measured, empty, empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := newScriptedExecutor(t, "v3",
				scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: tc.first}, err: &retry.ProviderError{Category: retry.CategoryNetwork}},
				scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Output: "accepted", Accounting: tc.second}},
			)
			record, err := run(t, executor, Call{CallType: "text"}, policy)
			if err != nil {
				t.Fatal(err)
			}
			provider := record.Accounting.Provider
			if provider.Usage.Status != accounting.UsagePartial || provider.Usage.TotalTokens() != 3 || provider.Cost.Status != accounting.CostPartial || provider.Cost.KnownSubtotalUSD != 0.01 || provider.Cost.KnownObservations != 1 || provider.Cost.UnknownObservations != 1 {
				t.Fatalf("provider ledger = %#v", provider)
			}
			if record.Accounting.Result != tc.wantResult {
				t.Fatalf("accepted result ledger = %#v, want %#v", record.Accounting.Result, tc.wantResult)
			}
		})
	}

	t.Run("all unknown dispatched work is represented without known amounts", func(t *testing.T) {
		executor := newScriptedExecutor(t, "v3",
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: empty}, err: &retry.ProviderError{Category: retry.CategoryNetwork}},
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: empty}, err: &retry.ProviderError{Category: retry.CategoryNetwork}},
		)
		record, err := run(t, executor, Call{CallType: "text"}, policy)
		if err == nil || record.Accounting.Provider.Usage.Status != accounting.UsageUnavailable || record.Accounting.Provider.Cost.Status != accounting.CostUnknown || record.Accounting.Provider.Cost.KnownSubtotalUSD != 0 || record.Accounting.Provider.Cost.KnownObservations != 0 || record.Accounting.Provider.Cost.UnknownObservations != 2 {
			t.Fatalf("all unknown provider ledger=%#v error=%v", record.Accounting.Provider, err)
		}
	})

	t.Run("pre-dispatch failure adds no unknown observation", func(t *testing.T) {
		executor := newScriptedExecutor(t, "v3",
			scriptedAttempt{result: ProviderResult{Accounting: empty}, err: &retry.ProviderError{Category: retry.CategoryNetwork}},
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Output: "accepted", Accounting: measured}},
		)
		record, err := run(t, executor, Call{CallType: "text"}, policy)
		if err != nil || record.Accounting.Provider != measured {
			t.Fatalf("pre-dispatch provider ledger=%#v error=%v", record.Accounting.Provider, err)
		}
	})

	t.Run("measured zero plus unknown preserves known zero", func(t *testing.T) {
		zeroUsage, usageErr := accounting.CompleteUsage(0, 0, 0, 0, 0)
		if usageErr != nil {
			t.Fatal(usageErr)
		}
		zero := Ledger{Usage: zeroUsage, Cost: accounting.ExactCost(0, "reported")}
		executor := newScriptedExecutor(t, "v3",
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: zero}, err: &retry.ProviderError{Category: retry.CategoryNetwork}},
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Output: "accepted", Accounting: empty}},
		)
		record, err := run(t, executor, Call{CallType: "text"}, policy)
		if err != nil || record.Accounting.Provider.Usage.Status != accounting.UsagePartial || record.Accounting.Provider.Usage.TotalTokens() != 0 || record.Accounting.Provider.Cost.KnownSubtotalUSD != 0 || record.Accounting.Provider.Cost.KnownObservations != 1 || record.Accounting.Provider.Cost.UnknownObservations != 1 {
			t.Fatalf("zero plus unknown provider ledger=%#v error=%v", record.Accounting.Provider, err)
		}
	})

	t.Run("usage and cost coverage are independent", func(t *testing.T) {
		usageOnly := Ledger{Usage: measuredUsage, Cost: accounting.UnavailableCost()}
		costOnly := Ledger{Usage: accounting.UnavailableUsage(), Cost: accounting.ExactCost(0.02, "reported")}
		executor := newScriptedExecutor(t, "v3",
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: usageOnly}, err: &retry.ProviderError{Category: retry.CategoryNetwork}},
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Output: "accepted", Accounting: costOnly}},
		)
		record, err := run(t, executor, Call{CallType: "text"}, policy)
		provider := record.Accounting.Provider
		if err != nil || provider.Usage.Status != accounting.UsagePartial || provider.Usage.TotalTokens() != 3 || provider.Cost.Status != accounting.CostPartial || provider.Cost.KnownSubtotalUSD != 0.02 || provider.Cost.KnownObservations != 1 || provider.Cost.UnknownObservations != 1 {
			t.Fatalf("independent coverage provider ledger=%#v error=%v", provider, err)
		}
	})

	t.Run("invalid dimension remains terminal while valid dimension is retained", func(t *testing.T) {
		invalidUsage := Ledger{Usage: Usage{InputTokens: -1, Status: accounting.UsagePartial}, Cost: accounting.ExactCost(0.02, "reported")}
		executor := newScriptedExecutor(t, "v3",
			scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: invalidUsage}},
		)
		record, err := run(t, executor, Call{CallType: "text"}, retry.Policy{MaxAttempts: 1, RetryOn: []retry.Category{}, Backoff: retry.Backoff{}})
		var providerErr *retry.ProviderError
		if err == nil || !errors.As(err, &providerErr) || providerErr.Code != "ACCOUNTING_INVALID" || record.Accounting.Provider.Cost != accounting.ExactCost(0.02, "reported") || record.Output != nil {
			t.Fatalf("invalid dimension record=%#v error=%v", record, err)
		}
	})
}

type countedRepairOutput struct {
	count int
	err   error
}

func (probe *countedRepairOutput) MarshalJSON() ([]byte, error) {
	probe.count++
	return []byte("false"), probe.err
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-016 TEST-462
func TestRepairEncodingFollowsTheAttemptOutcome(t *testing.T) {
	t.Parallel()
	encodingErr := errors.New("fixture encoding failure")
	for _, tc := range []struct {
		name                                string
		planned, schemaFailure, failMarshal bool
		providerError                       error
		cancel                              bool
		wantMarshals, wantDispatches        int
	}{
		{name: "ordinary success", wantDispatches: 1},
		{name: "planned success", planned: true, wantDispatches: 1},
		{name: "non parse failure", planned: true, providerError: errors.New("fixture failure"), wantDispatches: 1},
		{name: "schema rejected object", planned: true, schemaFailure: true, wantMarshals: 1, wantDispatches: 2},
		{name: "partial object for provider parse", planned: true, providerError: &retry.ProviderError{Category: retry.CategoryParse}, wantMarshals: 1, wantDispatches: 2},
		{name: "required encoder fails", planned: true, schemaFailure: true, failMarshal: true, wantMarshals: 1, wantDispatches: 1},
		{name: "canceled provider parse", planned: true, providerError: &retry.ProviderError{Category: retry.CategoryParse, RawResponse: "broken"}, cancel: true, wantDispatches: 1},
		{name: "uncertain provider parse", planned: true, providerError: uncertainEffectError{&retry.ProviderError{Category: retry.CategoryParse, RawResponse: "broken"}, true}, wantDispatches: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			probe := &countedRepairOutput{}
			if tc.failMarshal {
				probe.err = errors.Join(encodingErr, &retry.ProviderError{Category: retry.CategoryParse})
			}
			ledger := fixtureLedger(7, 3, accounting.ExactCost(0.25, "reported"))
			steps := []scriptedAttempt{
				{result: ProviderResult{ProviderDispatched: true, Accounting: ledger, Output: map[string]any{"ok": !tc.schemaFailure, "probe": probe}}, err: tc.providerError},
				{result: ProviderResult{ProviderDispatched: true, Accounting: ledger, Output: map[string]any{"ok": true}}},
			}
			executor := newScriptedExecutor(t, "v1", steps...)
			if tc.cancel {
				executor.beforeExecute = cancel
			}
			call := decisionCall()
			observer := &attemptOutcomeObserver{}
			call.Observer = observer
			policy := retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{}}
			if tc.planned {
				policy.JSONRepair = &retry.RepairPlan{Initial: retry.RecoveryTarget{Source: "generation"}}
			}
			cache := &singleEntryCache{}
			record, err := Execute(ctx, executor, call, retry.Config{Policy: policy}, Invocation{Binding: ResolvedConnection{Connection: planConnection()}, Cache: CacheOptions{Mode: cachekey.ModeCache, Store: cache}})
			if probe.count != tc.wantMarshals || executor.executes != tc.wantDispatches || len(record.Attempts) != tc.wantDispatches ||
				record.ParseFailureEvidence.Attempt != 0 || record.Accounting.Provider.Usage.TotalTokens() != int64(10*tc.wantDispatches) {
				t.Fatalf("marshals=%d dispatches=%d attempts=%d raw=%t tokens=%d err=%v", probe.count, executor.executes, len(record.Attempts), record.ParseFailureEvidence.Attempt != 0, record.Accounting.Provider.Usage.TotalTokens(), err)
			}
			if tc.failMarshal {
				var providerSpan, attemptSpan *retry.ProviderError
				if !errors.Is(err, encodingErr) || record.StopReason != "terminal_error" || record.Attempts[0].Category != retry.CategoryOther || record.Attempts[0].Retryable ||
					!errors.As(observer.provider, &providerSpan) || !errors.As(observer.attempt, &attemptSpan) || attemptSpan.Category != retry.CategoryOther || providerSpan.Category != retry.CategoryOther ||
					record.Accounting.Provider.Cost != ledger.Cost || cache.writes != 0 {
					t.Fatalf("err=%v attempt=%+v provider span=%v attempt span=%v cost=%+v writes=%d", err, record.Attempts[0], observer.provider, observer.attempt, record.Accounting.Provider.Cost, cache.writes)
				}
			}
		})
	}
}
