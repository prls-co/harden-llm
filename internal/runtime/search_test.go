package runtime

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

func nativeSearchFixture(sources ...SearchSource) *SearchResult {
	return &SearchResult{Mode: "native", CostStatus: "unavailable", Sources: append([]SearchSource{}, sources...)}
}

func assertSearchValidity(t *testing.T, result *SearchResult, wantValid bool) {
	t.Helper()
	if err := ValidateSearchResult(result); (err == nil) != wantValid {
		t.Fatalf("valid=%t, error=%v", wantValid, err)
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
	for _, test := range []struct {
		name   string
		mutate func(*SearchResult)
	}{
		{name: "mode", mutate: func(result *SearchResult) { result.Mode = "other" }},
		{name: "cost status", mutate: func(result *SearchResult) { result.CostStatus = "exact" }},
		{name: "nil sources", mutate: func(result *SearchResult) { result.Sources = nil }},
		{name: "source limit", mutate: func(result *SearchResult) { result.Sources = make([]SearchSource, 51) }},
		{name: "source URL", mutate: func(result *SearchResult) { result.Sources[0].URL = "javascript:alert(1)" }},
		{name: "citation URL", mutate: func(result *SearchResult) { result.Citations[0].URL = "https://user:pass@example.test/source" }},
		{name: "citation range", mutate: func(result *SearchResult) { result.Citations[0].EndIndex = result.Citations[0].StartIndex }},
		{name: "entry point code points", mutate: func(result *SearchResult) { result.EntryPointHTML = strings.Repeat("é", 32769) }},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			result := valid()
			test.mutate(result)
			assertSearchValidity(t, result, false)
		})
	}
	if !ValidSearchURL("https://example.test/path?q=1") || !ValidSearchURL("http://example.test/path") {
		t.Fatal("valid search URLs rejected")
	}
	for _, value := range []string{"", "javascript:alert(1)", "https://user:pass@example.test", "https:///missing-host"} {
		if ValidSearchURL(value) {
			t.Fatalf("invalid search URL accepted: %q", value)
		}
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
	cases := []struct {
		name string
		edit func(*SearchResult)
	}{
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
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := valid()
			tc.edit(s)
			assertSearchValidity(t, s, false)
		})
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-244 TEST-534
func TestRecoverySearchEvidenceStaysOnItsGenerationBranch(t *testing.T) {
	t.Parallel()
	parseFailure := &retry.ProviderError{Category: retry.CategoryParse, RawResponse: "invalid JSON"}
	for _, tc := range []struct {
		name                                      string
		rerun, invalid, schemaFailure, emptyFirst bool
	}{
		{name: "original evidence follows its repair"},
		{name: "schema rejection keeps valid search evidence", schemaFailure: true},
		{name: "completed empty generation keeps evidence for its later repair", emptyFirst: true},
		{name: "fresh rerun does not inherit original evidence", rerun: true},
		{name: "repair drops rejected search evidence", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call, policy := decisionCall(), decisionPlan()
			call.WebSearch = true
			if tc.rerun {
				policy.JSONRepair = nil
			}
			search := nativeSearchFixture(SearchSource{URL: "https://example.test/original", Title: "Original"})
			search.Executed = true
			first := scriptedAttempt{result: ProviderResult{Search: search, ProviderDispatched: true}, err: parseFailure}
			if tc.invalid {
				search.Sources = nil
			}
			if tc.schemaFailure {
				first.err = nil
				first.result.Output = map[string]any{"ok": false}
			}
			steps := []scriptedAttempt{first, {result: ProviderResult{
				ProviderDispatched: true, Output: map[string]any{"ok": true},
			}}}
			if tc.emptyFirst {
				policy.RetryOn = []retry.Category{retry.CategoryEmpty}
				steps = append([]scriptedAttempt{{
					result: ProviderResult{Search: search, ProviderDispatched: true},
					err:    &retry.ProviderError{Category: retry.CategoryEmpty},
				}}, steps...)
				steps[1].result.Search = nil
			}
			cache := &singleEntryCache{}
			executor := newScriptedExecutor(t, "v1", steps...)
			config := retry.Config{Policy: policy, Wait: func(context.Context, time.Duration) error { return nil }}
			invocation := Invocation{
				Binding: ResolvedConnection{Connection: planConnection()},
				Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache},
			}
			fresh, err := Execute(t.Context(), executor, call, config, invocation)
			want := search
			if tc.invalid || tc.rerun {
				want = nil
			}
			if err != nil || executor.executes != len(steps) || cache.writes != 1 ||
				!reflect.DeepEqual(fresh.Search, want) || !reflect.DeepEqual(cache.record.Search, want) {
				t.Fatalf("search=%+v cached=%+v dispatches=%d writes=%d error=%v", fresh.Search, cache.record.Search, executor.executes, cache.writes, err)
			}

			cache.found = true
			var replaySteps []scriptedAttempt
			if tc.rerun {
				replaySteps = steps[:1]
			}
			replayer := newScriptedExecutor(t, "v1", replaySteps...)
			replay, err := Execute(t.Context(), replayer, call, config, invocation)
			if err != nil || !replay.Cache.Served || !reflect.DeepEqual(replay.Search, want) || replayer.executes != len(replaySteps) {
				t.Fatalf("replay search=%+v cache=%+v dispatches=%d err=%v", replay.Search, replay.Cache, replayer.executes, err)
			}
		})
	}
}
