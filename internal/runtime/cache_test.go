package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-224 TEST-244

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

type cacheLookupObserver struct {
	NoopObserver
	outcomes []string
	failures []error
}

func (o *cacheLookupObserver) StartCache(ctx context.Context, action string) (context.Context, func(string, error)) {
	return ctx, func(outcome string, err error) {
		if action == "lookup" {
			o.outcomes = append(o.outcomes, outcome)
			o.failures = append(o.failures, err)
		}
	}
}

func TestCacheLookupObservationAndRepairedReplayAcrossPolicies(t *testing.T) {
	t.Parallel()
	call, policy := decisionCall(), decisionPlan()
	cache := &singleEntryCache{}
	observer := &cacheLookupObserver{}
	call.Observer = observer
	invocation := Invocation{
		Binding: ResolvedConnection{Connection: planConnection()},
		Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: " v1 "},
	}
	executor := newScriptedExecutor(t, "v1",
		scriptedAttempt{result: progressResult(map[string]any{"ok": false}, StreamDiagnostics{}, 1)},
		scriptedAttempt{result: progressResult(map[string]any{"ok": true}, StreamDiagnostics{}, 1)},
	)
	fresh, err := Execute(t.Context(), executor, call, retry.Config{Policy: policy}, invocation)
	if err != nil || !fresh.Cache.Written || fresh.Cache.Version != "v1" || cache.version != "v1" ||
		cache.record.CompletedBy != "repair" || cache.record.Producer.ModelID == cache.record.GenerationTarget.ModelID ||
		!reflect.DeepEqual(observer.outcomes, []string{"miss"}) || observer.failures[0] != nil {
		t.Fatalf("fresh=%#v cache=%#v observations=%v err=%v", fresh, cache, observer.outcomes, err)
	}

	readError := errors.New("private cache read error")
	for _, tc := range []struct {
		name, outcome string
		planned       bool
		completion    string
		readErr, want error
	}{
		{name: "planned hit", planned: true, outcome: "hit"},
		{name: "ordinary hit", outcome: "hit"},
		{name: "planned integrity failure", planned: true, outcome: "unknown", completion: "invalid", want: ErrCacheIntegrity},
		{name: "ordinary integrity failure", outcome: "unknown", completion: "invalid", want: ErrCacheIntegrity},
		{name: "planned store failure", planned: true, outcome: "unknown", readErr: readError, want: readError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := *cache
			fixture.found = true
			fixture.readErr = tc.readErr
			if tc.completion != "" {
				fixture.record.CompletedBy = tc.completion
			}
			selectedPolicy := policy
			if !tc.planned {
				selectedPolicy.JSONRepair, selectedPolicy.Rerun = nil, nil
			}
			observer.outcomes, observer.failures = nil, nil
			invocation.Cache.Store = &fixture
			replayer := newScriptedExecutor(t, "v1")
			record, err := Execute(t.Context(), replayer, call, retry.Config{Policy: selectedPolicy}, invocation)
			if !errors.Is(err, tc.want) || !reflect.DeepEqual(observer.outcomes, []string{tc.outcome}) ||
				fixture.reads != cache.reads+1 || fixture.writes != cache.writes {
				t.Fatalf("replay cache=%#v observations=%v err=%v", record.Cache, observer.outcomes, err)
			}
			if tc.want == nil {
				if observer.failures[0] != nil || !record.Cache.Served || !reflect.DeepEqual(record.Output, fresh.Output) ||
					!reflect.DeepEqual(record.ResultSource.Producer, fresh.ResultSource.Producer) {
					t.Fatalf("hit lost result or producer: %#v", record)
				}
			} else if observer.failures[0] == nil || errors.Is(observer.failures[0], readError) ||
				errors.Is(observer.failures[0], ErrCacheIntegrity) != errors.Is(tc.want, ErrCacheIntegrity) ||
				record.Cache.Served || record.Output != nil {
				t.Fatalf("unsafe failed lookup: observation=%v record=%#v", observer.failures, record)
			}
		})
	}
}

func TestRecoveryIntegrityCacheAdmissionPublicationDeadline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, callType   string
		cancelDuringRead bool
		readErr          error
		validationOffset time.Duration
		invalid          bool
		wantErr          error
	}{
		{name: "text read canceled", callType: "text", cancelDuringRead: true, wantErr: context.Canceled},
		{name: "read error with cancellation", callType: "text", cancelDuringRead: true, readErr: errors.New("cache unavailable"), wantErr: context.Canceled},
		{name: "structured read canceled", callType: "structured", cancelDuringRead: true, wantErr: context.Canceled},
		{name: "valid before deadline", callType: "structured", validationOffset: -time.Nanosecond},
		{name: "valid at deadline", callType: "structured", wantErr: context.DeadlineExceeded},
		{name: "valid after deadline", callType: "structured", validationOffset: time.Nanosecond, wantErr: context.DeadlineExceeded},
		{name: "invalid after deadline", callType: "structured", validationOffset: time.Nanosecond, invalid: true, wantErr: context.DeadlineExceeded},
		{name: "invalid before deadline", callType: "structured", validationOffset: -time.Nanosecond, invalid: true, wantErr: ErrCacheIntegrity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			deadline := now.Add(time.Hour)
			ctx, cancel := context.WithDeadline(t.Context(), deadline)
			defer cancel()
			config := retry.Config{Policy: retry.DefaultPolicy(), Now: func() time.Time { return now }}
			call := Call{ModelID: "fixture", CallType: tc.callType}
			var output any = "answer"
			if tc.callType == "structured" {
				call = decisionCall()
				output = map[string]any{"ok": true}
			}
			cache := &singleEntryCache{}
			invocation := Invocation{Binding: ResolvedConnection{Connection: planConnection()}, Cache: CacheOptions{Store: cache, Mode: cachekey.ModeCache}}
			producer := newScriptedExecutor(t, "v1", scriptedAttempt{result: progressResult(output, StreamDiagnostics{}, 1)})
			if _, err := Execute(ctx, producer, call, config, invocation); err != nil {
				t.Fatal(err)
			}
			cache.found = true
			cache.readErr = tc.readErr
			if tc.cancelDuringRead {
				cache.onHit = cancel
			}
			call.ValidateStructured = func(value any) error {
				if tc.cancelDuringRead {
					t.Fatal("validated after the cache read was canceled")
				}
				now = deadline.Add(tc.validationOffset)
				if tc.invalid {
					return errors.New("invalid fixture")
				}
				return validateOKTrue(value)
			}
			observer := &cacheLookupObserver{}
			call.Observer = observer
			result, err := Execute(ctx, newScriptedExecutor(t, "v1"), call, config, invocation)
			if !errors.Is(err, tc.wantErr) || cache.writes != 1 || len(result.Attempts) != 0 {
				t.Fatalf("error=%v writes=%d attempts=%v", err, cache.writes, result.Attempts)
			}
			if tc.wantErr == nil {
				if !reflect.DeepEqual(result.Output, output) || !result.Cache.Served || !reflect.DeepEqual(observer.outcomes, []string{"hit"}) {
					t.Fatalf("lost valid hit: %+v", result)
				}
			} else if result.Output != nil || result.Cache.Served || !reflect.DeepEqual(observer.outcomes, []string{"unknown"}) || !errors.Is(observer.failures[0], tc.wantErr) {
				t.Fatalf("failed replay published a result or reported the wrong outcome: cache=%+v observer=%v/%v", result.Cache, observer.outcomes, observer.failures)
			}
		})
	}
}
