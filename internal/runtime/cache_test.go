package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-224 TEST-244

import (
	"context"
	"errors"
	"reflect"
	"testing"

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
