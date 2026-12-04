package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-239 TEST-240 TEST-241 TEST-246

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

type planExecutor struct {
	prepared []planPrepared
	sequence map[string]any
}

type planPrepared struct {
	connection      string
	model           string
	stage           string
	history         []RepairHistoryEntry
	reasoning       string
	webSearch       bool
	webSearchTool   json.RawMessage
	toolChoice      ToolChoice
	providerOption  map[string]any
	ordinaryOptions map[string]any
	messages        []Message
}

func (executor *planExecutor) Prepare(_ context.Context, connection Connection, _ Credential, call Call) (PreparedOperation, error) {
	stage := StageOriginalGenerate
	var history []RepairHistoryEntry
	if call.Repair != nil {
		stage = call.Repair.Stage
		history = append(history, call.Repair.History...)
	}
	executor.prepared = append(executor.prepared, planPrepared{
		connection: connection.ID, model: call.ModelID, stage: stage, history: history, reasoning: call.ReasoningEffort,
		webSearch: call.WebSearch, webSearchTool: append(json.RawMessage(nil), call.WebSearchTool...), toolChoice: call.ToolChoice,
		providerOption: maps.Clone(call.ProviderOptions), ordinaryOptions: maps.Clone(call.OrdinaryOptions),
		messages: append([]Message(nil), call.Messages...),
	})
	op := fixtureOperation(connection, call.ModelID, "v1")
	op.Protocol = "fixture"
	op.Payload = map[string]any{"stage": stage, "connection": connection.ID}
	op.ResponseProjection.Kind = "structured-output"
	return PreparedOperation{
		Operation: op,
		Opaque:    planPrepared{connection: connection.ID, stage: stage, history: history},
	}, nil
}

func (executor *planExecutor) Execute(_ context.Context, operation PreparedOperation) (ProviderResult, error) {
	prepared := operation.Opaque.(planPrepared)
	value, ok := executor.sequence[prepared.stage]
	if !ok {
		return ProviderResult{}, errors.New("missing scripted stage " + prepared.stage)
	}
	return ProviderResult{Output: value, ProviderDispatched: true, Accounting: planLedger()}, nil
}

func attemptStages(attempts []AttemptRecord) []string {
	stages := make([]string, 0, len(attempts))
	for _, attempt := range attempts {
		stages = append(stages, attempt.Stage)
	}
	return stages
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-535
func TestExplicitRecoveryPlanRunsBothBranchesWithFlatHistory(t *testing.T) {
	executor := &planExecutor{sequence: map[string]any{
		StageOriginalGenerate:       map[string]any{"ok": "bad"},
		StageOriginalRepairInitial:  map[string]any{"ok": "bad"},
		StageOriginalRepairEscalate: map[string]any{"ok": "bad"},
		StageRerunGenerate:          map[string]any{"ok": "bad"},
		StageRerunRepairInitial:     map[string]any{"ok": "bad"},
		StageRerunRepairEscalate:    map[string]any{"ok": true},
	}}
	policy := retry.Policy{
		MaxAttempts: 6, RetryOn: []retry.Category{}, Backoff: retry.Backoff{},
		JSONRepair: &retry.RepairPlan{
			Initial:    retry.RecoveryTarget{Source: "model", ModelID: "repair-low", ReasoningEffort: "low"},
			Escalation: &retry.RecoveryTarget{Source: "model", ModelID: "repair-high", ReasoningEffort: "high"},
		},
		Rerun: &retry.RerunPlan{
			Target: retry.RecoveryTarget{Source: "model", ModelID: "rerun", ReasoningEffort: "low"},
			JSONRepair: &retry.RepairPlan{
				Initial:    retry.RecoveryTarget{Source: "model", ModelID: "rerun-low", ReasoningEffort: "low"},
				Escalation: &retry.RecoveryTarget{Source: "model", ModelID: "rerun-high", ReasoningEffort: "high"},
			},
		},
	}
	call := Call{CallType: CallTypeStructured, ModelID: "original-model", Messages: []Message{{Role: "user", Content: json.RawMessage(`"return JSON"`)}}, Schema: json.RawMessage(`{"type":"object"}`), ValidateStructured: validateOKTrue, ReasoningEffort: "high", WebSearch: true, ProviderOptions: map[string]any{"callerOption": "original"}}
	call.WebSearchTool = json.RawMessage(`{"type":"web_search","search_context_size":"low"}`)
	call.ToolChoice = ToolChoice{Mode: "required"}
	policy.JSONRepair.Initial.ProviderOptions = map[string]any{"callerOption": "repair-l"}
	policy.JSONRepair.Escalation.ProviderOptions = map[string]any{"callerOption": "repair-h"}
	policy.Rerun.Target.ProviderOptions = map[string]any{"callerOption": "rerun"}
	policy.Rerun.JSONRepair.Initial.ProviderOptions = map[string]any{"callerOption": "rerun-l"}
	policy.Rerun.JSONRepair.Escalation.ProviderOptions = map[string]any{"callerOption": "rerun-h"}
	record, err := Execute(context.Background(), executor, call, retry.Config{Policy: policy}, Invocation{
		Binding: ResolvedConnection{Connection: planConnection(), Credential: Credential{APIKey: "fixture"}},
		Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
		CallID:  "call", TraceID: "trace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if record.Output.(map[string]any)["ok"] != true || record.ResultSource.Producer == nil || record.ResultSource.Producer.ConnectionID != "primary" || record.ResultSource.Producer.ModelID != "rerun-high" {
		t.Fatalf("result=%#v source=%#v", record.Output, record.ResultSource)
	}
	wantStages := recoveryStageOrder()
	gotStages := attemptStages(record.Attempts)
	if !reflect.DeepEqual(gotStages, wantStages) {
		t.Fatalf("stages=%v want=%v", gotStages, wantStages)
	}
	if len(executor.prepared) != len(wantStages) || len(executor.prepared[2].history) != 2 || len(executor.prepared[5].history) != 2 {
		t.Fatalf("prepared=%#v", executor.prepared)
	}
	if executor.prepared[3].history != nil {
		t.Fatalf("rerun generation leaked history: %#v", executor.prepared[3].history)
	}
	wantSettings := []struct {
		model, reasoning, option string
		search                   bool
	}{
		{"original-model", "high", "original", true},
		{"repair-low", "low", "repair-l", false},
		{"repair-high", "high", "repair-h", false},
		{"rerun", "low", "rerun", true},
		{"rerun-low", "low", "rerun-l", false},
		{"rerun-high", "high", "rerun-h", false},
	}
	for index, prepared := range executor.prepared {
		want := wantSettings[index]
		if want.search {
			if !reflect.DeepEqual(prepared.webSearchTool, call.WebSearchTool) || prepared.toolChoice != call.ToolChoice {
				t.Fatalf("generation search settings lost: %#v", prepared)
			}
		} else if len(prepared.webSearchTool) != 0 || prepared.toolChoice.Mode != "" {
			t.Fatalf("repair retained search settings: %#v", prepared)
		}
		if prepared.connection != "primary" || prepared.model != want.model || prepared.reasoning != want.reasoning || prepared.webSearch != want.search || prepared.providerOption["callerOption"] != want.option {
			t.Fatalf("target settings at %d = %#v", index, prepared)
		}
	}
	if len(executor.prepared[2].history) != 2 || executor.prepared[2].history[0].Stage != StageOriginalGenerate || executor.prepared[2].history[1].Stage != StageOriginalRepairInitial {
		t.Fatalf("escalated repair history did not retain flat complete history: %#v", executor.prepared[2].history)
	}
	if !reflect.DeepEqual(executor.prepared[3].messages, call.Messages) {
		t.Fatalf("rerun generation inherited repair context: %#v", executor.prepared[3].messages)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-217 TEST-244 TEST-246
func TestRecoveryBoundaryAccountingCacheReplaysRerunRepair(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	call := decisionCall()
	rerunConnection := planConnection()
	rerunConnection.ID = "secondary"
	connections := map[string]ResolvedConnection{rerunConnection.ID: {Connection: rerunConnection}}
	policy := decisionPlan()
	policy.JSONRepair = nil
	policy.MaxAttempts = 3
	policy.Rerun.Target.ConnectionID = rerunConnection.ID
	policy.Rerun.Target.ReasoningEffort = "high"
	config := retry.Config{Policy: policy}
	cache := &singleEntryCache{}
	producer := newOrderedPlanExecutor(t, 3)
	fresh, err := Execute(ctx, producer, call, config, Invocation{
		Binding:     ResolvedConnection{Connection: planConnection()},
		Cache:       CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "v1"},
		Connections: connections,
		CallID:      "fresh", TraceID: "trace",
	})
	if err != nil || !fresh.Cache.Written || producer.executes != 3 {
		t.Fatalf("rerun repair did not write: cache=%+v dispatches=%d err=%v", fresh.Cache, producer.executes, err)
	}
	if fresh.Cache.OriginalOperationHash == "" || fresh.Cache.OriginalOperationHash == cache.hash ||
		fresh.Cache.RerunOperationHash != cache.hash || cache.record.CompletedBy != CompletedByRepair ||
		cache.record.GenerationTarget.ModelID != "rerun" || cache.record.Producer.ModelID != "rerun-initial" {
		t.Fatalf("rerun cache identity: cache=%+v stored=%+v", fresh.Cache, cache.record)
	}

	cache.enableReplay()
	replayExecutor := newOrderedPlanExecutor(t, 0)
	var last ProgressSnapshot
	call.Progress = func(snapshot ProgressSnapshot) { last = snapshot }
	replay, err := Execute(ctx, replayExecutor, call, config, Invocation{
		Binding:     ResolvedConnection{Connection: planConnection()},
		Cache:       CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "v1"},
		Connections: connections,
		CallID:      "replay", TraceID: "trace",
	})
	if err != nil || !replay.Cache.Served || replay.Cache.Written || replayExecutor.executes != 1 ||
		!reflect.DeepEqual(attemptStages(replay.Attempts), []string{StageOriginalGenerate}) {
		t.Fatalf("rerun cache hit: cache=%+v stages=%v dispatches=%d err=%v", replay.Cache, attemptStages(replay.Attempts), replayExecutor.executes, err)
	}
	branches := replay.Diagnostics.BranchCaches
	if replay.Branch != BranchRerun || replay.ProjectionCallID != "fresh" || replay.GenerationTarget != cache.record.GenerationTarget ||
		replay.ResultSource.Kind != ResultSourceCache || !reflect.DeepEqual(replay.ResultSource.Producer, fresh.ResultSource.Producer) ||
		replay.Accounting.Result != fresh.Accounting.Result || !reflect.DeepEqual(replay.Output, fresh.Output) ||
		len(branches) != 2 || branches[0].Branch != BranchOriginal || branches[0].Cache.Status != CacheStatusMiss ||
		branches[1].Branch != BranchRerun || branches[1].Cache.Status != CacheStatusHit {
		t.Fatalf("rerun replay lost result or branch identity: %+v", replay)
	}
	if fresh.Accounting.Provider.Usage.InputTokens != 3 || replay.Accounting.Provider.Usage.InputTokens != 1 {
		t.Fatalf("provider input tokens: fresh=%d replay=%d", fresh.Accounting.Provider.Usage.InputTokens, replay.Accounting.Provider.Usage.InputTokens)
	}
	assertRerunTerminal := func(t *testing.T, record CallRecord, reason string) {
		t.Helper()
		if record.Diagnostics.Branch != BranchRerun || record.Diagnostics.Stage != StageRerunGenerate ||
			last.Type != ProgressRunTerminal || !last.Terminal || last.Branch != BranchRerun || last.Stage != StageRerunGenerate ||
			last.ConnectionID != rerunConnection.ID || last.ReasoningEffort != "high" ||
			last.Attempt != 0 || last.AttemptsUsed != 1 || last.StopReason != reason {
			t.Errorf("terminal diagnostics=%s/%s progress=%+v", record.Diagnostics.Branch, record.Diagnostics.Stage, last)
		}
	}
	assertRerunTerminal(t, replay, StopReasonSucceeded)

	t.Run("canceled rerun cache hit", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		fixture := *cache
		fixture.onHit = cancel
		executor := newOrderedPlanExecutor(t, 0)
		got, err := Execute(ctx, executor, call, config, Invocation{
			Binding: ResolvedConnection{Connection: planConnection()}, Connections: connections,
			Cache: CacheOptions{Store: &fixture, Mode: cachekey.ModeCache, Version: "v1"},
		})
		if !errors.Is(err, context.Canceled) || got.Output != nil || got.Cache.Served || fixture.writes != cache.writes ||
			executor.executes != 1 || got.Accounting.Provider != replay.Accounting.Provider {
			t.Fatalf("canceled hit: error=%v cache=%+v dispatches=%d accounting=%+v", err, got.Cache, executor.executes, got.Accounting)
		}
		assertRerunTerminal(t, got, StopReasonCanceled)
	})

	for _, tc := range []struct {
		name   string
		edit   func(*CachedResult)
		accept bool
	}{
		{"connection aliases", func(c *CachedResult) {
			c.GenerationTarget.ConnectionID = "former-generation-name"
			c.Producer.ConnectionID = "retired-repair-name"
		}, true},
		{"legacy matching producer", func(c *CachedResult) {
			c.Producer = c.GenerationTarget
			c.GenerationTarget = ExecutionTarget{}
			c.CompletedBy = ""
		}, true},
		{"legacy different producer", func(c *CachedResult) {
			c.GenerationTarget = ExecutionTarget{}
			c.CompletedBy = ""
		}, false},
		{"partial generation identity", func(c *CachedResult) {
			c.Producer = c.GenerationTarget
			c.GenerationTarget.ConnectionID = ""
			c.GenerationTarget.ModelID = "other-model"
		}, false},
		{"repair missing generation identity", func(c *CachedResult) {
			c.Producer = c.GenerationTarget
			c.GenerationTarget = ExecutionTarget{}
		}, false},
		{"stored generation model", func(c *CachedResult) { c.GenerationTarget.ModelID = "other-model" }, false},
		{"stored generation provider", func(c *CachedResult) { c.GenerationTarget.Provider = "other-provider" }, false},
		{"stored generation protocol", func(c *CachedResult) { c.GenerationTarget.Protocol = "other-protocol" }, false},
		{"stored generation endpoint", func(c *CachedResult) { c.GenerationTarget.Endpoint = "https://other.example" }, false},
		{"invalid completion kind", func(c *CachedResult) { c.CompletedBy = "invalid" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := *cache
			tc.edit(&fixture.record)
			last = ProgressSnapshot{}
			executor := newOrderedPlanExecutor(t, 0)
			got, err := Execute(ctx, executor, call, config, Invocation{
				Binding:     ResolvedConnection{Connection: planConnection()},
				Cache:       CacheOptions{Store: &fixture, Mode: cachekey.ModeCache, Version: "v1"},
				Connections: connections,
				CallID:      "replay", TraceID: "trace",
			})
			if executor.executes != 1 || fixture.writes != cache.writes || got.Cache.Written {
				t.Fatalf("replay dispatches=%d cache writes=%d", executor.executes, fixture.writes-cache.writes)
			}
			if tc.accept {
				if err != nil || !got.Cache.Served || !reflect.DeepEqual(got.Output, fresh.Output) ||
					!reflect.DeepEqual(got.ResultSource.Producer, &fixture.record.Producer) {
					t.Fatalf("accepted replay: served=%v producer=%+v error=%v", got.Cache.Served, got.ResultSource.Producer, err)
				}
				assertRerunTerminal(t, got, StopReasonSucceeded)
				return
			}
			if !errors.Is(err, ErrCacheIntegrity) || err.Error() != ErrCacheIntegrity.Error() ||
				got.Cache.Served || got.Output != nil || got.ResultSource.Producer != nil {
				t.Fatalf("invalid entry: served=%v output=%v producer=%+v error=%v", got.Cache.Served, got.Output, got.ResultSource.Producer, err)
			}
			assertRerunTerminal(t, got, StopReasonTerminalError)
		})
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-242 TEST-243
func TestExplicitRecoveryPlanDoesNotPreparePastGlobalAttemptBudget(t *testing.T) {
	executor := &planExecutor{sequence: map[string]any{
		StageOriginalGenerate:      map[string]any{"ok": false},
		StageOriginalRepairInitial: map[string]any{"ok": true},
	}}
	policy := retry.Policy{
		MaxAttempts: 1, RetryOn: []retry.Category{}, Backoff: retry.Backoff{},
		JSONRepair: &retry.RepairPlan{
			Initial:    retry.RecoveryTarget{Source: "model", ModelID: "repair-low"},
			Escalation: nil,
		},
		Rerun: nil,
	}
	call := Call{
		CallType: CallTypeStructured, ModelID: "original-model", Messages: []Message{{Role: "user", Content: json.RawMessage(`"return JSON"`)}}, Schema: json.RawMessage(`{"type":"object"}`),
		ValidateStructured: validateOKTrue,
	}
	record, err := Execute(context.Background(), executor, call, retry.Config{Policy: policy}, Invocation{
		Binding: ResolvedConnection{Connection: planConnection()},
		Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
		CallID:  "call", TraceID: "trace",
	})
	if err == nil || len(record.Attempts) != 1 || len(executor.prepared) != 1 {
		t.Fatalf("budget allowed another stage: err=%v attempts=%d prepared=%d", err, len(record.Attempts), len(executor.prepared))
	}
	if record.StopReason != StopReasonAttemptsExhausted || record.Attempts[0].Stage != StageOriginalGenerate {
		t.Fatalf("budget diagnostics = %#v attempts=%#v", record.Diagnostics, record.Attempts)
	}

	t.Run("transport retry cannot wait or dispatch past the same budget", func(t *testing.T) {
		failure := &retry.ProviderError{Status: 503}
		executor := newScriptedExecutor(t, "v1", scriptedAttempt{
			result: ProviderResult{ProviderDispatched: true}, err: failure,
		})
		policy.RetryOn = []retry.Category{retry.CategoryServer}
		waits := 0
		config := retry.Config{Policy: policy, Wait: func(context.Context, time.Duration) error { waits++; return nil }}
		result, err := Execute(t.Context(), executor, call, config, Invocation{
			Binding: ResolvedConnection{Connection: planConnection()},
		})
		if !errors.Is(err, failure) || result.StopReason != StopReasonAttemptsExhausted || result.Cache.Mode != cachekey.ModeOff ||
			executor.prepares != 1 || executor.executes != 1 || len(result.Attempts) != 1 || waits != 0 {
			t.Fatalf("transport budget result=%#v prepares=%d dispatches=%d waits=%d error=%v", result, executor.prepares, executor.executes, waits, err)
		}
	})
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-008
func TestOrdinaryOptionsSurviveModelRecovery(t *testing.T) {
	caller := map[string]any{"max_output_tokens": 128, "temperature": 0}
	call := Call{ModelID: "first", CallType: CallTypeStructured, OptionProtocol: "responses", OrdinaryOptions: caller, Messages: []Message{{Role: "user", Content: json.RawMessage(`"hello"`)}}, ValidateStructured: func(v any) error {
		if v == "ok" {
			return nil
		}
		return errors.New("invalid")
	}}
	policy := retry.Policy{MaxAttempts: 3, RetryOn: []retry.Category{}, JSONRepair: &retry.RepairPlan{Initial: retry.RecoveryTarget{Source: "model", ModelID: "second", ProviderOptions: map[string]any{"max_output_tokens": 512}}, Escalation: &retry.RecoveryTarget{Source: "model", ModelID: "third"}}}
	executor := &planExecutor{sequence: map[string]any{StageOriginalGenerate: "bad", StageOriginalRepairInitial: "bad", StageOriginalRepairEscalate: "ok"}}
	record, err := Execute(context.Background(), executor, call, retry.Config{Policy: policy}, Invocation{
		Binding: ResolvedConnection{Connection: planConnection(), Credential: Credential{APIKey: "fixture"}},
		Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
		CallID:  "id", TraceID: "trace",
	})
	if err != nil || len(record.Attempts) != 3 || len(executor.prepared) != 3 {
		t.Fatalf("attempts %v error %v", record.Attempts, err)
	}
	for _, stage := range executor.prepared {
		if !reflect.DeepEqual(stage.ordinaryOptions, caller) {
			t.Errorf("%s lost original caller options: %v", stage.model, stage.ordinaryOptions)
		}
	}
	if caller["max_output_tokens"] != 128 || record.Accounting.Provider.Usage.InputTokens != 3 {
		t.Fatalf("original or accounting changed: %v %v", caller, record.Accounting)
	}
}
