package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-462

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

type orderedPlanExecutor struct {
	planExecutor
	succeedAt  int
	dispatches []PreparedOperation
}

func (e *orderedPlanExecutor) Execute(_ context.Context, op PreparedOperation) (ProviderResult, error) {
	e.dispatches = append(e.dispatches, op)
	output := map[string]any{"ok": false}
	if len(e.dispatches) == e.succeedAt {
		output["ok"] = true
	}
	return ProviderResult{Output: output, ProviderDispatched: true, Accounting: planLedger()}, nil
}
func decisionPlan() retry.Policy {
	leaf := func(model string) retry.RecoveryTarget { return retry.RecoveryTarget{Source: "model", ModelID: model} }
	a, b, c, d, e := leaf("initial"), leaf("escalation"), leaf("rerun"), leaf("rerun-initial"), leaf("rerun-escalation")
	return retry.Policy{MaxAttempts: 6, RetryOn: []retry.Category{}, JSONRepair: &retry.RepairPlan{Initial: a, Escalation: &b}, Rerun: &retry.RerunPlan{Target: c, JSONRepair: &retry.RepairPlan{Initial: d, Escalation: &e}}}
}
func decisionCall() Call {
	return Call{CallType: "structured", ModelID: "generation", Messages: []Message{{Role: "user", Content: json.RawMessage(`"return JSON"`)}}, Schema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`), ValidateStructured: validateOKTrue}
}

func validateOKTrue(value any) error {
	if object, ok := value.(map[string]any); !ok || object["ok"] != true {
		return errors.New("ok must be true")
	}
	return nil
}

func TestRecoveryDecisionWitnesses(t *testing.T) {
	t.Parallel()
	stages := recoveryStageOrder()
	for success := 1; success <= len(stages); success++ {
		t.Run(fmt.Sprintf("success at %s", stages[success-1]), func(t *testing.T) {
			executor := &orderedPlanExecutor{succeedAt: success}
			waits := 0
			result, err := Execute(context.Background(), executor, decisionCall(), retry.Config{Policy: decisionPlan(), Wait: func(context.Context, time.Duration) error { waits++; return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: planConnection(), Credential: Credential{APIKey: "synthetic"}},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
				CallID:  "call", TraceID: "trace",
			})
			assertRecoveryPath(t, result, executor, waits, stages[:success])
			if err != nil || result.StopReason != "succeeded" || result.ResultSource.AttemptNumber != success {
				t.Fatalf("unexpected early exit: result=%#v err=%v", result, err)
			}
		})
	}
	for _, tc := range []struct {
		name                                                    string
		repair, escalation, rerun, rerunRepair, rerunEscalation bool
		want                                                    []string
	}{
		{"all disabled", false, false, false, false, false, stages[:1]},
		{"repair only", true, false, false, false, false, stages[:2]},
		{"escalation only branch", true, true, false, false, false, stages[:3]},
		{"direct fresh rerun", false, false, true, false, false, []string{stages[0], stages[3]}},
		{"rerun repair", false, false, true, true, false, []string{stages[0], stages[3], stages[4]}},
		{"rerun escalation", false, false, true, true, true, []string{stages[0], stages[3], stages[4], stages[5]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			policy := decisionPlan()
			if !tc.repair {
				policy.JSONRepair = nil
			} else if !tc.escalation {
				policy.JSONRepair.Escalation = nil
			}
			if !tc.rerun {
				policy.Rerun = nil
			} else if !tc.rerunRepair {
				policy.Rerun.JSONRepair = nil
			} else if !tc.rerunEscalation {
				policy.Rerun.JSONRepair.Escalation = nil
			}
			executor := &orderedPlanExecutor{}
			waits := 0
			result, err := Execute(context.Background(), executor, decisionCall(), retry.Config{Policy: policy, Wait: func(context.Context, time.Duration) error { waits++; return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: planConnection()},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
				CallID:  "call", TraceID: "trace",
			})
			assertRecoveryPath(t, result, executor, waits, tc.want)
			if err == nil || result.Output != nil {
				t.Fatalf("disabled branch unexpectedly succeeded: result=%#v err=%v", result, err)
			}
		})
	}
}

func assertRecoveryPath(t *testing.T, result CallRecord, executor *orderedPlanExecutor, waits int, want []string) {
	t.Helper()
	got := attemptStages(result.Attempts)
	if !reflect.DeepEqual(got, want) || len(executor.prepared) != len(want) || len(executor.dispatches) != len(want) || waits != 0 {
		t.Fatalf("stages=%v want=%v preparations=%d dispatches=%d waits=%d", got, want, len(executor.prepared), len(executor.dispatches), waits)
	}
}

func TestRecoveryDeadlineIndependence(t *testing.T) {
	t.Parallel()
	for _, callType := range []string{"text", "structured"} {
		for _, delta := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
			t.Run(callType+"/"+delta.String(), func(t *testing.T) {
				const planned, actual = 500 * time.Millisecond, 100 * time.Millisecond
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				deadline, _ := ctx.Deadline()
				now := deadline.Add(-planned + delta)
				executor := &recoveryExecutor{failures: []error{&retry.ProviderError{Status: 503, RetryAfter: planned}}}
				var waits []time.Duration
				policy := retry.DefaultPolicy()
				policy.MaxAttempts = 2
				policy.JSONRepair = nil
				call := Call{CallType: callType, ModelID: "generation", ValidateStructured: func(any) error { return nil }}
				config := retry.Config{
					Policy: policy, Now: func() time.Time { return now }, Random: func() float64 { return 0 },
					Wait: func(_ context.Context, delay time.Duration) error {
						waits = append(waits, delay)
						now = now.Add(actual)
						return nil
					},
				}
				readProgress := captureProgress(&call)
				result, err := Execute(ctx, executor, call, config, Invocation{
					Binding: ResolvedConnection{Connection: planConnection()},
					Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
					CallID:  "call", TraceID: "trace",
				})
				if delta < 0 {
					if err != nil || !reflect.DeepEqual(waits, []time.Duration{planned}) || len(executor.dispatched) != 2 || executor.prepares != 1 || len(result.Attempts) != 2 {
						t.Fatalf("fitting retry changed: waits=%v prepares=%d calls=%d attempts=%d err=%v", waits, executor.prepares, len(executor.dispatched), len(result.Attempts), err)
					}
					want := WaitDiagnostics{Reason: string(retry.CategoryServer), Planned: planned, Actual: actual, RetryAfter: planned}
					first := result.Attempts[0]
					if first.Delay != planned || first.WaitDiagnostics == nil || *first.WaitDiagnostics != want || result.Diagnostics.TotalActualWait != actual {
						t.Fatalf("wait diagnostics=%#v delay=%v total=%v", first.WaitDiagnostics, first.Delay, result.Diagnostics.TotalActualWait)
					}
					snapshots := readProgress()
					var afterWait []AttemptRecord
					for _, event := range snapshots {
						if len(event.Attempts) > 0 && event.Attempts[0].WaitDiagnostics != nil {
							afterWait = append(afterWait, event.Attempts[0])
						}
					}
					if len(afterWait) < 2 {
						t.Fatal("expected multiple progress snapshots after retry wait")
					}
					afterWait[0].WaitDiagnostics.Planned = 0
					if *afterWait[1].WaitDiagnostics != want || *result.Attempts[0].WaitDiagnostics != want {
						t.Fatal("retained progress wait diagnostics share mutable state")
					}
				} else {
					if !errors.Is(err, context.DeadlineExceeded) || len(waits) != 0 || len(executor.dispatched) != 1 || executor.prepares != 1 || len(result.Attempts) != 1 || result.StopReason != "deadline_exceeded" {
						t.Fatalf("unfitting wait admitted: result=%#v waits=%v err=%v", result, waits, err)
					}
					first := result.Attempts[0]
					if first.Delay != 0 || first.WaitDiagnostics != nil || result.Diagnostics.TotalActualWait != 0 {
						t.Fatalf("unattempted wait diagnostics=%#v delay=%v total=%v", first.WaitDiagnostics, first.Delay, result.Diagnostics.TotalActualWait)
					}
				}
			})
		}
	}
}

type prepareOutcomeExecutor struct {
	*scriptedExecutor
	onReturn func(int) error
}

func (e *prepareOutcomeExecutor) Prepare(ctx context.Context, connection Connection, credential Credential, call Call) (PreparedOperation, error) {
	op, err := e.scriptedExecutor.Prepare(ctx, connection, credential, call)
	if err != nil {
		return op, err
	}
	return op, e.onReturn(e.prepares)
}

func TestRecoveryPreparationOutcomes(t *testing.T) {
	t.Parallel()
	uncertain := &retry.ProviderError{Code: "execution_unconfirmed"}
	localTimeout := &retry.ProviderError{Code: "ETIMEDOUT", Category: retry.CategoryNetwork}
	for _, path := range []string{"ordinary", "first generation", "rerun"} {
		for _, tc := range []struct {
			name, reason        string
			cancel, expire      bool
			prepareErr, wantErr error
		}{
			{"success then cancel", "canceled", true, false, nil, context.Canceled},
			{"error then cancel", "canceled", true, false, errors.New("prepare failed"), context.Canceled},
			{"success at deadline", "deadline_exceeded", false, true, nil, context.DeadlineExceeded},
			{"uncertain at deadline", "deadline_exceeded", false, true, uncertain, context.DeadlineExceeded},
			{"effect timeout before deadline", "terminal_error", false, false, localTimeout, localTimeout},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
				defer cancel()
				deadline, _ := ctx.Deadline()
				now := deadline.Add(-time.Nanosecond)
				call, policy := decisionCall(), decisionPlan()
				policy.JSONRepair = nil
				if path == "ordinary" {
					policy.Rerun = nil
				}
				before := 0
				if path == "rerun" {
					before = 1
				}
				store := &singleEntryCache{}
				invocation := Invocation{Binding: ResolvedConnection{Connection: planConnection()}, Cache: CacheOptions{Mode: cachekey.ModeCache, Store: store}}
				executor := &prepareOutcomeExecutor{
					scriptedExecutor: newScriptedExecutor(t, "fixture", scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Output: map[string]any{"ok": false}, Accounting: planLedger()}}),
					onReturn: func(number int) error {
						if number == before+1 {
							if tc.cancel {
								cancel()
							}
							if tc.expire {
								now = deadline
							}
							return tc.prepareErr
						}
						return nil
					},
				}
				events := captureProgress(&call)
				record, err := Execute(ctx, executor, call, retry.Config{Policy: policy, Now: func() time.Time { return now }}, invocation)
				if !errors.Is(err, tc.wantErr) || (tc.prepareErr == uncertain && !errors.Is(err, uncertain)) ||
					record.StopReason != tc.reason || record.Diagnostics.StopReason != tc.reason {
					t.Fatalf("error=%v stop=%q diagnostics=%q", err, record.StopReason, record.Diagnostics.StopReason)
				}
				if executor.prepares != before+1 || executor.executes != before || len(record.Attempts) != before || store.reads != before || store.writes != 0 ||
					record.Accounting.Provider.Usage.PromptTokens() != int64(before) {
					t.Fatalf("prepares=%d dispatches=%d attempts=%d reads=%d writes=%d usage=%+v", executor.prepares, executor.executes, len(record.Attempts), store.reads, store.writes, record.Accounting.Provider.Usage)
				}
				observed := events()
				if path == "first generation" {
					if len(observed) != 0 {
						t.Fatalf("unexpected progress before first preparation completed: %+v", observed)
					}
				} else if len(observed) == 0 || !observed[len(observed)-1].Terminal || observed[len(observed)-1].StopReason != tc.reason ||
					observed[len(observed)-1].Stage != stageOriginalGenerate || observed[len(observed)-1].AttemptsUsed != before {
					t.Fatalf("terminal event disagrees with preparation outcome: %+v", observed)
				}
			})
		}
	}
}

func TestRecoveryMissingConfiguredBinding(t *testing.T) {
	t.Parallel()
	policy := decisionPlan()
	policy.JSONRepair.Initial.ConnectionID = "unconfigured"
	executor := &orderedPlanExecutor{}
	record, err := Execute(t.Context(), executor, decisionCall(), retry.Config{Policy: policy}, Invocation{Binding: ResolvedConnection{Connection: planConnection()}, Cache: CacheOptions{Mode: cachekey.ModeOff}})
	var invalid *retry.ValidationError
	if err == nil || errors.As(err, &invalid) || record.StopReason != "configuration_error" || len(record.Attempts) != 1 || len(executor.dispatches) != 1 {
		t.Fatalf("server binding error=%v stop=%q attempts=%d dispatches=%d", err, record.StopReason, len(record.Attempts), len(executor.dispatches))
	}
}
