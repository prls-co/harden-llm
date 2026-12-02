package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-224 TEST-462 TEST-534 shared execution fixtures.

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

type scriptedAttempt struct {
	result ProviderResult
	err    error
}

type recordedPrepare struct {
	connection Connection
	credential Credential
	call       Call
}

type scriptedExecutor struct {
	t                 *testing.T
	projectionVersion string
	steps             []scriptedAttempt
	onExecute         func(index int, call Call) (ProviderResult, error)
	beforeExecute     func()
	prepares          int
	executes          int
	prepared          []recordedPrepare
	dispatched        []Call
}

func newScriptedExecutor(t *testing.T, projectionVersion string, steps ...scriptedAttempt) *scriptedExecutor {
	return &scriptedExecutor{t: t, projectionVersion: projectionVersion, steps: steps}
}

func newDynamicExecutor(t *testing.T, projectionVersion string, onExecute func(index int, call Call) (ProviderResult, error)) *scriptedExecutor {
	return &scriptedExecutor{t: t, projectionVersion: projectionVersion, onExecute: onExecute}
}

func newOrderedPlanExecutor(t *testing.T, succeedAt int) *scriptedExecutor {
	return newDynamicExecutor(t, "v1", func(index int, _ Call) (ProviderResult, error) {
		output := map[string]any{"ok": index+1 == succeedAt}
		return ProviderResult{Output: output, ProviderDispatched: true, Accounting: planLedger()}, nil
	})
}

func newRecoveryStubExecutor(t *testing.T, failures ...error) *scriptedExecutor {
	return newDynamicExecutor(t, "v1", func(index int, call Call) (ProviderResult, error) {
		if index < len(failures) && failures[index] != nil {
			return ProviderResult{ProviderDispatched: true}, failures[index]
		}
		if call.CallType == CallTypeText {
			return ProviderResult{ProviderDispatched: true, Output: "ok"}, nil
		}
		if call.Repair == nil {
			return ProviderResult{ProviderDispatched: true, Output: map[string]any{"answer": 42}}, nil
		}
		return ProviderResult{ProviderDispatched: true, Output: map[string]any{"answer": "ok"}}, nil
	})
}

func (executor *scriptedExecutor) Prepare(_ context.Context, connection Connection, credential Credential, call Call) (PreparedOperation, error) {
	executor.prepares++
	executor.prepared = append(executor.prepared, recordedPrepare{connection: connection, credential: credential, call: call})
	op := fixtureOperation(connection, call.ModelID, executor.projectionVersion)
	op.Payload = map[string]any{"repair": call.Repair != nil, "connection": connection.ID}
	return PreparedOperation{Operation: op, Opaque: call}, nil
}

func (executor *scriptedExecutor) Execute(_ context.Context, operation PreparedOperation) (ProviderResult, error) {
	executor.t.Helper()
	index := executor.executes
	executor.executes++
	call, _ := operation.Opaque.(Call)
	executor.dispatched = append(executor.dispatched, call)
	if executor.beforeExecute != nil {
		executor.beforeExecute()
	}
	if executor.onExecute != nil {
		return executor.onExecute(index, call)
	}
	if index >= len(executor.steps) {
		executor.t.Fatalf("unexpected dispatch %d with %d scripted attempts", index+1, len(executor.steps))
	}
	step := executor.steps[index]
	if operation.StreamProgress != nil {
		operation.StreamProgress(step.result.Stream)
	}
	return step.result, step.err
}

func (executor *scriptedExecutor) preparedConnectionIDs() []string {
	ids := make([]string, 0, len(executor.prepared))
	for _, entry := range executor.prepared {
		ids = append(ids, entry.connection.ID)
	}
	return ids
}

func (executor *scriptedExecutor) preparedAPIKeys() []string {
	keys := make([]string, 0, len(executor.prepared))
	for _, entry := range executor.prepared {
		keys = append(keys, entry.credential.APIKey)
	}
	return keys
}

func fixtureOperation(connection Connection, modelID, version string) cachekey.Operation {
	return cachekey.Operation{
		SchemaVersion: cachekey.OperationSchemaVersion, Protocol: connection.APIInferenceType,
		Endpoint: cachekey.Endpoint{Identity: connection.BaseURL, Method: "POST", Path: "/run"},
		Model:    modelID, Payload: map[string]any{}, SemanticHeaders: map[string]any{},
		ResponseProjection: cachekey.ResponseProjection{Provider: connection.Provider, Kind: "fixture", Version: version},
	}
}

func fixtureConnection(id, protocol string) Connection {
	return Connection{
		ID: id, Provider: "fixture", APIInferenceType: protocol, BaseURL: "https://fixture.example",
	}
}

func progressConnection(id string) Connection {
	return fixtureConnection(id, "responses")
}

func planConnection() Connection {
	return fixtureConnection("primary", "chat-completions")
}

var progressCredential = Credential{APIKey: "synthetic-progress-key"}

func fixtureLedger(input, output int64, cost Cost) Ledger {
	usage, err := accounting.CompleteUsage(input, 0, 0, output, 0)
	if err != nil {
		panic(err)
	}
	return Ledger{Usage: usage, Cost: cost}
}

func planLedger() Ledger {
	return fixtureLedger(1, 1, accounting.UnavailableCost())
}

func progressResult(output any, stream StreamDiagnostics, inputTokens int64) ProviderResult {
	return ProviderResult{
		ProviderDispatched: true,
		Output:             output,
		Stream:             stream,
		Accounting:         fixtureLedger(inputTokens, 1, accounting.UnavailableCost()),
	}
}

func decisionPlan() retry.Policy {
	leaf := func(model string) retry.RecoveryTarget { return retry.RecoveryTarget{Source: "model", ModelID: model} }
	a, b, c, d, e := leaf("initial"), leaf("escalation"), leaf("rerun"), leaf("rerun-initial"), leaf("rerun-escalation")
	return retry.Policy{
		MaxAttempts: 6, RetryOn: []retry.Category{},
		JSONRepair: &retry.RepairPlan{Initial: a, Escalation: &b},
		Rerun:      &retry.RerunPlan{Target: c, JSONRepair: &retry.RepairPlan{Initial: d, Escalation: &e}},
	}
}

func decisionCall() Call {
	return Call{
		CallType:           CallTypeStructured,
		ModelID:            "generation",
		Messages:           []Message{{Role: "user", Content: json.RawMessage(`"return JSON"`)}},
		Schema:             json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`),
		ValidateStructured: validateOKTrue,
	}
}

func validateOKTrue(value any) error {
	if object, ok := value.(map[string]any); !ok || object["ok"] != true {
		return errors.New("ok must be true")
	}
	return nil
}

func recoveryStageOrder() []string {
	return []string{
		StageOriginalGenerate, StageOriginalRepairInitial, StageOriginalRepairEscalate,
		StageRerunGenerate, StageRerunRepairInitial, StageRerunRepairEscalate,
	}
}

type singleEntryCache struct {
	reads   int
	readErr error
	onHit   func()
	onWrite func() error
	writes  int
	record  CachedResult
	found   bool
	hash    string
	version string
}

func (cache *singleEntryCache) Get(_ context.Context, hash, version string) (CachedResult, bool, error) {
	cache.reads++
	found := cache.found && hash == cache.hash && version == cache.version
	if found && cache.onHit != nil {
		cache.onHit()
	}
	return cache.record, found, cache.readErr
}

func (cache *singleEntryCache) Set(_ context.Context, hash, version string, result CachedResult) error {
	cache.writes++
	if cache.onWrite != nil {
		if err := cache.onWrite(); err != nil {
			return err
		}
	}
	cache.record, cache.hash, cache.version = result, hash, version
	return nil
}

func (cache *singleEntryCache) enableReplay() {
	cache.found = true
}

type deadlineClock struct {
	ctx      context.Context
	cancel   context.CancelFunc
	now      time.Time
	deadline time.Time
}

func newDeadlineClock(t *testing.T) *deadlineClock {
	t.Helper()
	now := time.Now()
	deadline := now.Add(time.Hour)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	t.Cleanup(cancel)
	return &deadlineClock{ctx: ctx, cancel: cancel, now: now, deadline: deadline}
}

func (clock *deadlineClock) nowFn() func() time.Time {
	return func() time.Time { return clock.now }
}

func typedCallFixture(callType string, textOutput string) (Call, any) {
	if callType == CallTypeStructured {
		return decisionCall(), map[string]any{"ok": true}
	}
	return Call{CallType: callType, ModelID: "original-model"}, textOutput
}

func progressClock(base time.Time) func() time.Time {
	calls := 0
	return func() time.Time {
		calls++
		return base.Add(time.Duration(calls) * time.Millisecond)
	}
}

func progressDeadline(t *testing.T) (context.Context, time.Time, func() time.Time) {
	t.Helper()
	base := time.Now().Truncate(time.Millisecond)
	deadline := base.Add(time.Hour)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	t.Cleanup(cancel)
	return ctx, deadline, progressClock(base)
}

func captureProgress(call *Call) func() []ProgressSnapshot {
	var snapshots []ProgressSnapshot
	call.Progress = func(snapshot ProgressSnapshot) { snapshots = append(snapshots, snapshot) }
	return func() []ProgressSnapshot { return snapshots }
}
