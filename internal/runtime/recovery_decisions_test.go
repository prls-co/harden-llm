package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-462

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

func TestRecoveryDecisionWitnesses(t *testing.T) {
	t.Parallel()
	stages := recoveryStageOrder()
	for success := 1; success <= len(stages); success++ {
		t.Run(fmt.Sprintf("success at %s", stages[success-1]), func(t *testing.T) {
			executor := newOrderedPlanExecutor(t, success)
			waits := 0
			result, err := Execute(context.Background(), executor, decisionCall(), retry.Config{Policy: decisionPlan(), Wait: func(context.Context, time.Duration) error { waits++; return nil }}, Invocation{
				Binding: ResolvedConnection{Connection: planConnection(), Credential: Credential{APIKey: "synthetic"}},
				Cache:   CacheOptions{Mode: cachekey.ModeOff, Version: "v1"},
				CallID:  "call", TraceID: "trace",
			})
			assertRecoveryPath(t, result, executor, waits, stages[:success])
			if err != nil || result.StopReason != StopReasonSucceeded || result.ResultSource.AttemptNumber != success {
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
			executor := newOrderedPlanExecutor(t, 0)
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

func assertRecoveryPath(t *testing.T, result CallRecord, executor *scriptedExecutor, waits int, want []string) {
	t.Helper()
	got := attemptStages(result.Attempts)
	if !reflect.DeepEqual(got, want) || executor.prepares != len(want) || executor.executes != len(want) || waits != 0 {
		t.Fatalf("stages=%v want=%v preparations=%d dispatches=%d waits=%d", got, want, executor.prepares, executor.executes, waits)
	}
}

func TestRecoveryDeadlineIndependence(t *testing.T) {
	t.Parallel()
	for _, callType := range []string{CallTypeText, CallTypeStructured} {
		for _, delta := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
			t.Run(callType+"/"+delta.String(), func(t *testing.T) {
				const planned, actual = 500 * time.Millisecond, 100 * time.Millisecond
				clock := newDeadlineClock(t)
				clock.now = clock.deadline.Add(-planned + delta)
				executor := newRecoveryStubExecutor(t, &retry.ProviderError{Status: 503, RetryAfter: planned})
				var waits []time.Duration
				policy := retry.DefaultPolicy()
				policy.MaxAttempts = 2
				policy.JSONRepair = nil
				call := Call{CallType: callType, ModelID: "generation", ValidateStructured: func(any) error { return nil }}
				config := retry.Config{
					Policy: policy, Now: clock.nowFn(), Random: func() float64 { return 0 },
					Wait: func(_ context.Context, delay time.Duration) error {
						waits = append(waits, delay)
						clock.now = clock.now.Add(actual)
						return nil
					},
				}
				readProgress := captureProgress(&call)
				result, err := Execute(clock.ctx, executor, call, config, Invocation{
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
					if !errors.Is(err, context.DeadlineExceeded) || len(waits) != 0 || len(executor.dispatched) != 1 || executor.prepares != 1 || len(result.Attempts) != 1 || result.StopReason != StopReasonDeadlineExceeded {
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
	uncertain := &retry.ProviderError{Code: ErrCodeExecutionUnconfirmed}
	localTimeout := &retry.ProviderError{Code: "ETIMEDOUT", Category: retry.CategoryNetwork}
	for _, path := range []string{"ordinary", "first generation", "rerun"} {
		for _, tc := range []struct {
			name, reason        string
			cancel, expire      bool
			prepareErr, wantErr error
		}{
			{"success then cancel", StopReasonCanceled, true, false, nil, context.Canceled},
			{"error then cancel", StopReasonCanceled, true, false, errors.New("prepare failed"), context.Canceled},
			{"success at deadline", StopReasonDeadlineExceeded, false, true, nil, context.DeadlineExceeded},
			{"uncertain at deadline", StopReasonDeadlineExceeded, false, true, uncertain, context.DeadlineExceeded},
			{"effect timeout before deadline", StopReasonTerminalError, false, false, localTimeout, localTimeout},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				clock := newDeadlineClock(t)
				clock.now = clock.deadline.Add(-time.Nanosecond)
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
								clock.cancel()
							}
							if tc.expire {
								clock.now = clock.deadline
							}
							return tc.prepareErr
						}
						return nil
					},
				}
				events := captureProgress(&call)
				record, err := Execute(clock.ctx, executor, call, retry.Config{Policy: policy, Now: clock.nowFn()}, invocation)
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
					observed[len(observed)-1].Stage != StageOriginalGenerate || observed[len(observed)-1].AttemptsUsed != before {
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
	executor := newOrderedPlanExecutor(t, 0)
	record, err := Execute(t.Context(), executor, decisionCall(), retry.Config{Policy: policy}, Invocation{Binding: ResolvedConnection{Connection: planConnection()}, Cache: CacheOptions{Mode: cachekey.ModeOff}})
	var invalid *retry.ValidationError
	if err == nil || errors.As(err, &invalid) || record.StopReason != StopReasonConfigurationError || len(record.Attempts) != 1 || executor.executes != 1 {
		t.Fatalf("server binding error=%v stop=%q attempts=%d dispatches=%d", err, record.StopReason, len(record.Attempts), executor.executes)
	}
}
