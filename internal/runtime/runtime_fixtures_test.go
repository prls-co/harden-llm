package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-224 TEST-462 TEST-534 shared execution fixtures.

import (
	"context"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
)

type scriptedAttempt struct {
	result ProviderResult
	err    error
}

type scriptedExecutor struct {
	t                 *testing.T
	projectionVersion string
	steps             []scriptedAttempt
	beforeExecute     func()
	prepares          int
	executes          int
}

func newScriptedExecutor(t *testing.T, projectionVersion string, steps ...scriptedAttempt) *scriptedExecutor {
	return &scriptedExecutor{t: t, projectionVersion: projectionVersion, steps: steps}
}

func (executor *scriptedExecutor) Prepare(_ context.Context, connection Connection, _ Credential, call Call) (PreparedOperation, error) {
	executor.prepares++
	return PreparedOperation{Operation: fixtureOperation(connection, call.ModelID, executor.projectionVersion), Opaque: call}, nil
}

func (executor *scriptedExecutor) Execute(_ context.Context, operation PreparedOperation) (ProviderResult, error) {
	executor.t.Helper()
	index := executor.executes
	executor.executes++
	if index >= len(executor.steps) {
		executor.t.Fatalf("unexpected dispatch %d with %d scripted attempts", index+1, len(executor.steps))
	}
	if executor.beforeExecute != nil {
		executor.beforeExecute()
	}
	step := executor.steps[index]
	if operation.StreamProgress != nil {
		operation.StreamProgress(step.result.Stream)
	}
	return step.result, step.err
}

func fixtureLedger(input, output int64, cost Cost) Ledger {
	usage, err := accounting.CompleteUsage(input, 0, 0, output, 0)
	if err != nil {
		panic(err)
	}
	return Ledger{Usage: usage, Cost: cost}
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
