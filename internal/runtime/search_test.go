package runtime

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

func nativeSearchFixture(sources ...SearchSource) *SearchResult {
	return NewSearchResult(SearchModeNative, sources...)
}

func assertSearchValidity(t *testing.T, result *SearchResult, wantValid bool) {
	t.Helper()
	if err := ValidateSearchResult(result); (err == nil) != wantValid {
		t.Fatalf("valid=%t, error=%v", wantValid, err)
	}
}

type searchMutationCase struct {
	name   string
	mutate func(*SearchResult)
}

func assertRejectedSearchMutations(t *testing.T, valid func() *SearchResult, cases []searchMutationCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := valid()
			tc.mutate(result)
			assertSearchValidity(t, result, false)
		})
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-224
func TestRecoveryIntegritySearchAdmission(t *testing.T) {
	t.Parallel()
	valid := func() *SearchResult {
		result := nativeSearchFixture(SearchSource{URL: "https://example.test/source", Title: "Source"})
		result.CitationTextSHA256 = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
		result.Citations = []SearchCitation{{URL: "https://example.test/source", Title: "Source", StartIndex: 0, EndIndex: 4}}
		return result
	}
	assertSearchValidity(t, nil, true)
	assertSearchValidity(t, valid(), true)
	assertRejectedSearchMutations(t, valid, []searchMutationCase{
		{name: "mode", mutate: func(result *SearchResult) { result.Mode = "other" }},
		{name: "cost status", mutate: func(result *SearchResult) { result.CostStatus = "exact" }},
		{name: "nil sources", mutate: func(result *SearchResult) { result.Sources = nil }},
		{name: "source limit", mutate: func(result *SearchResult) { result.Sources = make([]SearchSource, MaxSearchSources+1) }},
		{name: "source URL", mutate: func(result *SearchResult) { result.Sources[0].URL = "javascript:alert(1)" }},
		{name: "citation URL", mutate: func(result *SearchResult) { result.Citations[0].URL = "https://user:pass@example.test/source" }},
		{name: "citation range", mutate: func(result *SearchResult) { result.Citations[0].EndIndex = result.Citations[0].StartIndex }},
		{name: "entry point code points", mutate: func(result *SearchResult) {
			result.EntryPointHTML = strings.Repeat("é", MaxSearchEntryPointCodePoints+1)
		}},
	})
	if !ValidSearchURL("https://example.test/path?q=1") || !ValidSearchURL("http://example.test/path") {
		t.Fatal("valid search URLs rejected")
	}
	for _, value := range []string{"", "javascript:alert(1)", "https://user:pass@example.test", "https:///missing-host"} {
		if ValidSearchURL(value) {
			t.Fatalf("invalid search URL accepted: %q", value)
		}
	}
	assertSearchValidity(t, NewSearchResult(SearchModeNative), true)
	if _, ok := ParseNativeSearchCall(map[string]any{"id": 123}); ok {
		t.Fatal("ParseNativeSearchCall accepted non-string id")
	}
	if call, ok := ParseNativeSearchCall(map[string]any{"id": "ws_1", "status": "completed", "action": map[string]any{"type": "search", "query": "go"}}); !ok || call.ID != "ws_1" || call.Action == nil || call.Action.Query != "go" {
		t.Fatalf("ParseNativeSearchCall valid item = %+v, %v", call, ok)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-534
func TestSearchProvenanceValidation(t *testing.T) {
	valid := func() *SearchResult {
		source := SearchSource{URL: "https://example.test/a", Title: "A"}
		result := nativeSearchFixture(source)
		result.Calls = []SearchCall{{Status: "completed", Action: &SearchAction{Type: "search", Query: "q"}, Sources: []SearchSource{source}}}
		return result
	}
	assertSearchValidity(t, valid(), true)
	assertRejectedSearchMutations(t, valid, []searchMutationCase{
		{"bad status", func(s *SearchResult) { s.Calls[0].Status = "INVALID" }},
		{"bad action", func(s *SearchResult) { s.Calls[0].Action.Type = "bad-type" }},
		{"bad URL", func(s *SearchResult) { s.Calls[0].Action.URL = "file:///etc/passwd" }},
		{"long query", func(s *SearchResult) { s.Calls[0].Action.Query = strings.Repeat("a", MaxSearchTextBytes+1) }},
		{"unknown source", func(s *SearchResult) { s.Calls[0].Sources[0].URL = "https://example.test/other" }},
		{"call limit", func(s *SearchResult) { s.Calls = make([]SearchCall, MaxSearchCalls+1) }},
		{"reference limit", func(s *SearchResult) {
			s.Calls[0].Sources = make([]SearchSource, MaxSearchSourceRefs+1)
			for i := range s.Calls[0].Sources {
				s.Calls[0].Sources[i] = s.Sources[0]
			}
		}},
		{"hash without citations", func(s *SearchResult) { s.CitationTextSHA256 = "abc" }},
		{"citations without hash", func(s *SearchResult) {
			s.Citations = []SearchCitation{{URL: "https://example.test/a", StartIndex: 0, EndIndex: 1}}
		}},
	})
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-244 TEST-534
func TestRecoverySearchEvidenceStaysOnItsGenerationBranch(t *testing.T) {
	t.Parallel()
	evidence := func(name string) *SearchResult {
		s := nativeSearchFixture(SearchSource{URL: "https://example.test/" + name, Title: name})
		s.Executed = true
		return s
	}
	a, b, c := evidence("discarded"), evidence("trigger"), evidence("repair")
	const rejected = `{"ok":false}`
	b.CitationTextSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(rejected)))
	b.Citations = []SearchCitation{{URL: b.Sources[0].URL, StartIndex: 2, EndIndex: 4}}
	invalid := nativeSearchFixture()
	invalid.Sources = nil
	parseFailure := &retry.ProviderError{Category: retry.CategoryParse, RawResponse: rejected}
	for _, tc := range []struct {
		name                                       string
		trigger, final, want                       *SearchResult
		retryEmpty, schemaFailure, escalate, rerun bool
	}{
		{name: "original generation evidence", trigger: b, want: b},
		{name: "schema rejection preserves generation evidence", trigger: b, want: b, schemaFailure: true},
		{name: "discarded empty then absent", retryEmpty: true},
		{name: "discarded empty then invalid", trigger: invalid, final: c, retryEmpty: true},
		{name: "discarded empty then valid", trigger: b, final: c, want: b, retryEmpty: true},
		{name: "repair escalation retains the triggering generation", trigger: b, final: c, want: b, retryEmpty: true, escalate: true},
		{name: "fresh rerun owns its result", trigger: b, final: c, want: c, rerun: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, policy := decisionCall(), decisionPlan()
			call.WebSearch = true
			if tc.rerun {
				policy.JSONRepair = nil
			}
			step := func(search *SearchResult, output any, err error) scriptedAttempt {
				return scriptedAttempt{result: ProviderResult{ProviderDispatched: true, Accounting: planLedger(), Output: output, Search: search}, err: err}
			}
			var steps []scriptedAttempt
			if tc.retryEmpty {
				policy.RetryOn = []retry.Category{retry.CategoryEmpty}
				steps = append(steps, step(a, nil, &retry.ProviderError{Category: retry.CategoryEmpty}))
			}
			triggerAttempt := len(steps) + 1
			trigger := step(tc.trigger, nil, parseFailure)
			if tc.schemaFailure {
				trigger = step(tc.trigger, map[string]any{"ok": false}, nil)
				trigger.result.AssistantText = rejected
			}
			steps = append(steps, trigger)
			if tc.escalate {
				steps = append(steps, step(c, nil, parseFailure))
			}
			steps = append(steps, step(tc.final, map[string]any{"ok": true}, nil))
			cache := &singleEntryCache{}
			executor := newScriptedExecutor(t, "v1", steps...)
			config := retry.Config{Policy: policy, Wait: func(context.Context, time.Duration) error { return nil }}
			invocation := Invocation{Binding: ResolvedConnection{Connection: planConnection()}, Cache: CacheOptions{Store: cache, Mode: cachekey.ModeCache}}
			fresh, err := Execute(t.Context(), executor, call, config, invocation)
			if err != nil || executor.executes != len(steps) || cache.writes != 1 ||
				fresh.Accounting.Provider.Usage.TotalTokens() != int64(2*len(steps)) ||
				!reflect.DeepEqual(fresh.Search, tc.want) || !reflect.DeepEqual(cache.record.Search, tc.want) {
				t.Fatalf("search=%+v cached=%+v dispatches=%d writes=%d tokens=%d error=%v", fresh.Search, cache.record.Search, executor.executes, cache.writes, fresh.Accounting.Provider.Usage.TotalTokens(), err)
			}
			for _, attempt := range fresh.Attempts {
				if attempt.Repair && (len(attempt.InputAttempts) == 0 || attempt.InputAttempts[0] != triggerAttempt || attempt.TriggerAttempt != triggerAttempt) {
					t.Fatalf("repair %d inputs=%v trigger=%d, want generation attempt %d", attempt.Number, attempt.InputAttempts, attempt.TriggerAttempt, triggerAttempt)
				}
			}

			cache.enableReplay()
			var replaySteps []scriptedAttempt
			if tc.rerun {
				// The original branch misses. The independently keyed rerun hits.
				replaySteps = steps[:1]
			}
			replayer := newScriptedExecutor(t, "v1", replaySteps...)
			replay, err := Execute(t.Context(), replayer, call, config, invocation)
			if err != nil || !replay.Cache.Served || !reflect.DeepEqual(replay.Search, tc.want) || replayer.executes != len(replaySteps) || cache.writes != 1 {
				t.Fatalf("replay search=%+v cache=%+v dispatches=%d err=%v", replay.Search, replay.Cache, replayer.executes, err)
			}
		})
	}
}
