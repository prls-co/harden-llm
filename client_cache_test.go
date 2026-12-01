package hardenllm

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-008 TEST-011

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/prls-co/harden-llm/internal/providers"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/retry"
	coreruntime "github.com/prls-co/harden-llm/internal/runtime"
)

type memoryCache struct {
	mu      sync.Mutex
	records map[string]CacheRecord
	gets    int
	sets    int
}

// Regression for a deployed cache replay dropping search evidence in the
// public persistence projection, despite the runtime cache retaining it.
func TestSearchCachePersistenceProjection(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"native", "jina"} {
		t.Run(mode, func(t *testing.T) {
			cache := &memoryCache{records: make(map[string]CacheRecord)}
			fixture := fixtureProviderResult()
			fixture.AssistantText = "Apples, bananas"
			fixture.Search = &SearchResult{CitationTextSHA256: "933a3697a2a4ca5d99041b1b0168760cd8950b41879b7f49bc3ed4dec5b776f7", Mode: mode, Executed: true, CostStatus: "unavailable", Sources: []SearchSource{{URL: "https://example.test/source", Title: "Source"}}, Citations: []coreruntime.SearchCitation{{URL: "https://example.test/source", Title: "Source", StartIndex: 0, EndIndex: 2}}}
			executor := &fixedExecutor{result: fixture}
			client, err := New(testOptionsWith(cache))
			if err != nil {
				t.Fatal(err)
			}
			client.executor = executor
			request := Request{ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages("search fixture"), WebSearch: true, CallType: CallTypeText, CacheMode: CacheModeCache, CacheVersion: "operation-v2", RecoveryPolicy: RecoveryPolicy{MaxAttempts: 1, RetryOn: []RecoveryCategory{"network", "rate_limit", "server_error", "empty_response", "provider_retry"}, Backoff: RecoveryBackoff{}}}
			fresh, err := client.Call(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			replayed, err := client.Call(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if fresh.Search == nil || !reflect.DeepEqual(fresh.Search, replayed.Search) || !replayed.Cache.Served || executor.executed != 1 {
				t.Fatalf("search evidence lost during persisted replay: fresh=%#v cached=%#v calls=%d", fresh.Search, replayed.Search, executor.executed)
			}
			for _, record := range cache.records {
				var projection map[string]any
				if err := json.Unmarshal(record.ProviderResult, &projection); err != nil {
					t.Fatal(err)
				}
				if projection["search"] == nil {
					t.Fatal("serialized cache projection has no search")
				}
			}

			executor.result.Output = "Refreshed search answer"
			executor.result.AssistantText = "Refreshed search answer"
			executor.result.Search = &SearchResult{Mode: mode, Executed: true, CostStatus: "unavailable", Sources: []SearchSource{{URL: "https://example.test/refreshed", Title: "Refreshed source"}}}
			request.CacheMode = CacheModeRefresh
			refreshed, err := client.Call(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if refreshed.Output != executor.result.Output || !reflect.DeepEqual(refreshed.Search, executor.result.Search) || refreshed.Cache.Served || !refreshed.Cache.Written || executor.executed != 2 || cache.gets != 2 || cache.sets != 2 {
				t.Fatalf("manual refresh did not replace the cached search answer: result=%#v calls/gets/sets=%d/%d/%d", refreshed, executor.executed, cache.gets, cache.sets)
			}

			executor.result.Output = "Uncached search answer"
			executor.result.AssistantText = "Uncached search answer"
			executor.result.Search = &SearchResult{Mode: mode, Executed: true, CostStatus: "unavailable", Sources: []SearchSource{{URL: "https://example.test/uncached", Title: "Uncached source"}}}
			request.CacheMode = CacheModeOff
			uncached, err := client.Call(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if uncached.Output != executor.result.Output || !reflect.DeepEqual(uncached.Search, executor.result.Search) || uncached.Cache.Served || uncached.Cache.Written || executor.executed != 3 || cache.gets != 2 || cache.sets != 2 {
				t.Fatalf("cache off did not bypass search-answer reads and writes: result=%#v calls/gets/sets=%d/%d/%d", uncached, executor.executed, cache.gets, cache.sets)
			}

			request.CacheMode = CacheModeCache
			replayed, err = client.Call(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if replayed.Output != refreshed.Output || !reflect.DeepEqual(replayed.Search, refreshed.Search) || !replayed.Cache.Served || executor.executed != 3 || cache.gets != 3 || cache.sets != 2 {
				t.Fatalf("cache off changed the manually refreshed answer: result=%#v calls/gets/sets=%d/%d/%d", replayed, executor.executed, cache.gets, cache.sets)
			}
		})
	}
}

func (cache *memoryCache) Get(_ context.Context, key string) (CacheRecord, bool, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.gets++
	record, ok := cache.records[key]
	return record, ok, nil
}

func (cache *memoryCache) Set(_ context.Context, key string, record CacheRecord) error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.sets++
	cache.records[key] = record
	return nil
}

func (cache *memoryCache) Delete(_ context.Context, key string) error {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	delete(cache.records, key)
	return nil
}

func TestCacheReplay(t *testing.T) {
	cache := &memoryCache{records: make(map[string]CacheRecord)}
	executor := &fixedExecutor{result: fixtureProviderResult()}
	client, _ := New(testOptionsWith(cache))
	client.executor = executor
	client.newID = sequenceIDs()
	request := Request{
		ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages("deterministic fixture"),
		CallType: CallTypeText, CacheMode: CacheModeCache, CacheVersion: "operation-v2",
		RecoveryPolicy: RecoveryPolicy{MaxAttempts: 1, RetryOn: []RecoveryCategory{"network", "rate_limit", "server_error", "empty_response", "provider_retry"}, Backoff: RecoveryBackoff{}},
	}

	first, err := client.Call(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.Call(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if executor.prepared != 2 {
		t.Fatalf("provider preparation count = %d, want 2 before both lookups", executor.prepared)
	}
	if executor.executed != 1 {
		t.Fatalf("provider execution count = %d, want 1", executor.executed)
	}
	if cache.gets != 2 || cache.sets != 1 {
		t.Fatalf("cache gets/sets = %d/%d, want 2/1", cache.gets, cache.sets)
	}
	if first.Cache.Status != "miss" || !first.Cache.Written || second.Cache.Status != "hit" || !second.Cache.Served {
		t.Fatalf("cache facts first=%#v second=%#v", first.Cache, second.Cache)
	}
	if second.Output != first.Output || second.Accounting.Result != first.Accounting.Result || len(second.Attempts) != 0 {
		t.Fatalf("cache replay diverged: first=%#v second=%#v", first, second)
	}
	if first.ResultSource.Kind != ResultSourceProvider || second.ResultSource.Kind != ResultSourceCache ||
		first.ResultSource.Producer == nil || second.ResultSource.Producer == nil ||
		*second.ResultSource.Producer != *first.ResultSource.Producer || second.Accounting.Provider.Usage.Status != "unavailable" ||
		second.Accounting.Provider.Cost.Status != "unavailable" {
		t.Fatalf("cache provenance/accounting = first=%#v second=%#v", first, second)
	}
	if second.CallID == first.CallID || second.TraceID == first.TraceID {
		t.Fatal("cache replay reused call or trace identity")
	}

	t.Run("semantic request mutations use prepared provider identity", func(t *testing.T) {
		var requestMu sync.Mutex
		var providerRequests []map[string]any
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			var payload map[string]any
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Errorf("decode local Responses request: %v", err)
				http.Error(writer, "invalid request", http.StatusBadRequest)
				return
			}
			requestMu.Lock()
			providerRequests = append(providerRequests, payload)
			requestMu.Unlock()
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"status":"completed","output_text":"deterministic cache fixture","usage":{"input_tokens":1,"output_tokens":1}}`))
		}))
		defer server.Close()
		endpoint, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		mutationCache := &memoryCache{records: make(map[string]CacheRecord)}
		options := testOptionsWith(mutationCache)
		connection := options.Connections["primary"]
		connection.BaseURL = server.URL
		options.Connections["primary"] = connection
		options = testProviderEffects(t, options, EndpointPolicy{
			AllowedHosts: []string{endpoint.Hostname()}, PrivateAllowedHosts: []string{endpoint.Hostname()},
			TLSConfig: server.Client().Transport.(*http.Transport).TLSClientConfig.Clone(),
		})
		mutationClient, err := New(options)
		if err != nil {
			t.Fatal(err)
		}
		mutationClient.newID = sequenceIDs()
		const seedPrompt = "Compose the CMO overview for the deterministic cache fixture."
		seedRequest := Request{
			ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages(seedPrompt),
			ReasoningEffort: "low", CallType: CallTypeText,
			CacheMode: CacheModeCache, CacheVersion: "operation-v2",
			RecoveryPolicy: RecoveryPolicy{MaxAttempts: 1, RetryOn: []RecoveryCategory{}, Backoff: RecoveryBackoff{}},
		}
		seeded, err := mutationClient.Call(context.Background(), seedRequest)
		if err != nil {
			t.Fatalf("seed cache operation through the production provider router: %v", err)
		}
		replayed, err := mutationClient.Call(context.Background(), seedRequest)
		if err != nil {
			t.Fatalf("replay unchanged cache operation: %v", err)
		}
		if seeded.Cache.Status != "miss" || !seeded.Cache.Written || replayed.Cache.Status != "hit" ||
			!replayed.Cache.Served || replayed.ResultSource.Kind != ResultSourceCache || replayed.Output != seeded.Output {
			t.Fatalf("unchanged operation did not replay its seeded result: first=%#v second=%#v", seeded, replayed)
		}

		mutations := []struct {
			name       string
			wantModel  string
			wantReason string
			wantPrompt string
			change     func(*Request)
		}{
			{
				name: "model", wantModel: "gpt-test-alternate", wantReason: "low",
				wantPrompt: seedPrompt,
				change: func(request *Request) {
					request.ModelID = "gpt-test-alternate"
				},
			},
			{
				name: "reasoning effort", wantModel: "gpt-test", wantReason: "high",
				wantPrompt: seedPrompt,
				change:     func(request *Request) { request.ReasoningEffort = "high" },
			},
			{
				name: "CMO overview prompt", wantModel: "gpt-test", wantReason: "low",
				wantPrompt: seedPrompt + " Include the changed CMO rank prompt.",
				change: func(request *Request) {
					request.Messages = testMessages(seedPrompt + " Include the changed CMO rank prompt.")
				},
			},
		}
		for index, mutation := range mutations {
			t.Run(mutation.name, func(t *testing.T) {
				changedRequest := seedRequest
				mutation.change(&changedRequest)
				changed, err := mutationClient.Call(context.Background(), changedRequest)
				if err != nil {
					t.Fatalf("call changed cache operation: %v", err)
				}
				if changed.Cache.Status != "miss" || !changed.Cache.Written || changed.Cache.Served ||
					changed.ResultSource.Kind != ResultSourceProvider || changed.Cache.OperationHash == seeded.Cache.OperationHash {
					t.Fatalf("%s mutation reused a cached operation: seed=%#v changed=%#v", mutation.name, seeded.Cache, changed.Cache)
				}
				requestMu.Lock()
				defer requestMu.Unlock()
				if len(providerRequests) != index+2 {
					t.Fatalf("%s provider dispatch count = %d, want %d", mutation.name, len(providerRequests), index+2)
				}
				payload := providerRequests[index+1]
				if payload["model"] != mutation.wantModel {
					t.Errorf("%s prepared model = %#v, want %q", mutation.name, payload["model"], mutation.wantModel)
				}
				reasoning, ok := payload["reasoning"].(map[string]any)
				if !ok || reasoning["effort"] != mutation.wantReason {
					t.Errorf("%s prepared reasoning = %#v, want effort %q", mutation.name, payload["reasoning"], mutation.wantReason)
				}
				encoded, err := json.Marshal(payload)
				if err != nil || !strings.Contains(string(encoded), mutation.wantPrompt) {
					t.Errorf("%s prepared prompt missing from provider payload: %s / %v", mutation.name, encoded, err)
				}
			})
		}

		mutationCache.mu.Lock()
		cacheEntryCount := len(mutationCache.records)
		mutationCache.mu.Unlock()
		if cacheEntryCount != len(mutations)+1 {
			t.Fatalf("seeded plus changed operation cache entries = %d, want %d", cacheEntryCount, len(mutations)+1)
		}

		if err := mutationCache.Delete(context.Background(), seeded.Cache.OperationHash); err != nil {
			t.Fatalf("remove the seeded cache entry: %v", err)
		}
		missingEntryResult, err := mutationClient.Call(context.Background(), seedRequest)
		if err != nil {
			t.Fatalf("execute provider operation after cache entry removal: %v", err)
		}
		if missingEntryResult.Cache.Status != "miss" || !missingEntryResult.Cache.Written ||
			missingEntryResult.Cache.Served || missingEntryResult.ResultSource.Kind != ResultSourceProvider ||
			missingEntryResult.Cache.OperationHash != seeded.Cache.OperationHash {
			t.Fatalf("missing cache entry did not execute and rewrite the same provider operation: %#v", missingEntryResult)
		}
		requestMu.Lock()
		requestsAfterMiss := append([]map[string]any(nil), providerRequests...)
		requestMu.Unlock()
		if len(requestsAfterMiss) != len(mutations)+2 {
			t.Fatalf("provider dispatches after missing cache entry = %d, want %d", len(requestsAfterMiss), len(mutations)+2)
		}
		payload := requestsAfterMiss[len(requestsAfterMiss)-1]
		if payload["model"] != "gpt-test" {
			t.Errorf("missing-entry provider model = %#v, want gpt-test", payload["model"])
		}
		reasoning, ok := payload["reasoning"].(map[string]any)
		if !ok || reasoning["effort"] != "low" {
			t.Errorf("missing-entry provider reasoning = %#v, want low", payload["reasoning"])
		}
		encoded, err := json.Marshal(payload)
		if err != nil || !strings.Contains(string(encoded), seedPrompt) {
			t.Errorf("missing-entry provider request omitted the seeded prompt: %s / %v", encoded, err)
		}

		rewritten, err := mutationClient.Call(context.Background(), seedRequest)
		if err != nil || rewritten.Cache.Status != "hit" || !rewritten.Cache.Served ||
			rewritten.ResultSource.Kind != ResultSourceCache || rewritten.Output != seeded.Output ||
			rewritten.Cache.OperationHash != seeded.Cache.OperationHash {
			t.Fatalf("rewritten entry did not replay: result=%#v error=%v", rewritten, err)
		}
		requestMu.Lock()
		defer requestMu.Unlock()
		if len(providerRequests) != len(mutations)+2 {
			t.Fatalf("rewritten entry replay dispatched provider: %d calls", len(providerRequests))
		}
		mutationCache.mu.Lock()
		defer mutationCache.mu.Unlock()
		if len(mutationCache.records) != len(mutations)+1 || mutationCache.sets != len(mutations)+2 {
			t.Fatalf("rewritten cache records/sets = %d/%d", len(mutationCache.records), mutationCache.sets)
		}
	})

	request.CacheMode = CacheModeRefresh
	if _, err := client.Call(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if executor.executed != 2 || cache.gets != 2 || cache.sets != 2 {
		t.Fatalf("refresh behavior executed/gets/sets = %d/%d/%d", executor.executed, cache.gets, cache.sets)
	}

	request.CacheMode = CacheModeOff
	if _, err := client.Call(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if executor.executed != 3 || cache.gets != 2 || cache.sets != 2 {
		t.Fatalf("off behavior executed/gets/sets = %d/%d/%d", executor.executed, cache.gets, cache.sets)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-402
func TestCacheSeparatesConfiguredCredentialDomains(t *testing.T) {
	t.Parallel()
	cache := &memoryCache{records: make(map[string]CacheRecord)}
	primary := testConnection()
	primary.CacheDomain = "provider-account-a"
	secondary := primary
	secondary.ID = "secondary"
	secondary.CacheDomain = "provider-account-b"
	secondary.APIKey = "another-fixture-only-key"
	options := Options{Connections: ConnectionCatalog{primary.ID: primary, secondary.ID: secondary}, DefaultConnection: primary.ID, Cache: cache, Executor: &fixedExecutor{result: fixtureProviderResult()}}
	client, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	executor := &fixedExecutor{result: fixtureProviderResult()}
	client.executor, client.newID = executor, sequenceIDs()
	request := Request{
		ModelID: "gpt-test", Messages: testMessages("credential domain fixture"), CallType: CallTypeText,
		CacheMode: CacheModeCache, CacheVersion: "operation-v2",
		RecoveryPolicy: RecoveryPolicy{MaxAttempts: 1, RetryOn: []RecoveryCategory{}, Backoff: RecoveryBackoff{}},
	}
	first, err := client.Call(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.ConnectionID = secondary.ID
	second, err := client.Call(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if executor.executed != 2 || !first.Cache.Written || !second.Cache.Written || len(cache.records) != 2 {
		t.Fatalf("credential domains shared cache identity: executions=%d first=%#v second=%#v records=%d", executor.executed, first.Cache, second.Cache, len(cache.records))
	}
}

func TestCacheV2RejectsV1Envelope(t *testing.T) {
	// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-058
	t.Parallel()

	cache := &memoryCache{records: make(map[string]CacheRecord)}
	client, err := New(testOptionsWith(cache))
	if err != nil {
		t.Fatal(err)
	}
	client.executor = &fixedExecutor{result: fixtureProviderResult()}
	client.newID = sequenceIDs()
	request := Request{
		ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages("v2-only"),
		CallType: CallTypeText, CacheMode: CacheModeCache, CacheVersion: "operation-v2",
		RecoveryPolicy: RecoveryPolicy{MaxAttempts: 1, RetryOn: []RecoveryCategory{"network", "rate_limit", "server_error", "empty_response", "provider_retry"}, Backoff: RecoveryBackoff{}},
	}
	if _, err := client.Call(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	cache.mu.Lock()
	for key, record := range cache.records {
		record.SchemaVersion = 1
		cache.records[key] = record
	}
	cache.mu.Unlock()
	if _, err := client.Call(context.Background(), request); err == nil {
		t.Fatal("cache v1 envelope was accepted after the v2 cut")
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-224
func TestRecoveryIntegrityCacheAdmission(t *testing.T) {
	t.Parallel()
	baseRequest := func() Request {
		return Request{
			ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages("cache admission"),
			CallType: CallTypeText, CacheMode: CacheModeCache, CacheVersion: "operation-v2",
			RecoveryPolicy: generationRepairPolicy(2, []RecoveryCategory{"network", "rate_limit", "server_error", "empty_response", "provider_retry"}, RecoveryBackoff{}),
		}
	}
	newClient := func(t *testing.T, cache CacheStore, result coreruntime.ProviderResult) (*Client, *fixedExecutor) {
		t.Helper()
		executor := &fixedExecutor{result: result}
		client, err := New(testOptionsWith(cache))
		if err != nil {
			t.Fatal(err)
		}
		client.executor = executor
		client.newID = sequenceIDs()
		return client, executor
	}
	mutate := func(t *testing.T, cache *memoryCache, mutation func(*cachedProviderProjection)) {
		t.Helper()
		cache.mu.Lock()
		defer cache.mu.Unlock()
		for key, record := range cache.records {
			var projection cachedProviderProjection
			decoder := json.NewDecoder(strings.NewReader(string(record.ProviderResult)))
			decoder.UseNumber()
			if err := decoder.Decode(&projection); err != nil {
				t.Fatalf("decode projection: %v", err)
			}
			mutation(&projection)
			encoded, err := json.Marshal(projection)
			if err != nil {
				t.Fatalf("encode projection: %v", err)
			}
			record.ProviderResult = encoded
			cache.records[key] = record
			return
		}
		t.Fatal("cache record was not written")
	}
	assertRejected := func(t *testing.T, client *Client, request Request, executor *fixedExecutor) {
		t.Helper()
		before := executor.executed
		result, err := client.Call(context.Background(), request)
		if !errors.Is(err, ErrCacheIntegrity) || result.Output != nil || result.ResultSource.Kind != ResultSourceNone || result.Cache.Served || result.Cache.Written || executor.executed != before {
			t.Fatalf("cache admission result=%#v error=%v executions=%d want=%d", result, err, executor.executed, before)
		}
	}

	t.Run("precision survives fresh and cached replay", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		fixture := fixtureProviderResult()
		fixture.Output = map[string]any{"id": json.Number("9007199254740993"), "fraction": json.Number("0.12345678901234567890123456789")}
		client, executor := newClient(t, cache, fixture)
		request := baseRequest()
		request.CallType = CallTypeStructured
		request.Schema = json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"},"fraction":{"type":"number"}},"required":["id","fraction"],"additionalProperties":false}`)
		fresh, err := client.Call(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		replayed, err := client.Call(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		value, ok := replayed.Output.(map[string]any)
		if !ok || value["id"] != json.Number("9007199254740993") || value["fraction"] != json.Number("0.12345678901234567890123456789") || !reflect.DeepEqual(fresh.Output, replayed.Output) || executor.executed != 1 {
			t.Fatalf("precision replay fresh=%#v cached=%#v calls=%d", fresh.Output, replayed.Output, executor.executed)
		}
	})

	t.Run("legacy padded cache version shares the canonical identity", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		client, executor := newClient(t, cache, fixtureProviderResult())
		request := baseRequest()
		request.CacheVersion = "  operation-v2  "
		fresh, err := client.Call(t.Context(), request)
		if err != nil || fresh.Cache.Version != "operation-v2" {
			t.Fatalf("fresh cache=%#v err=%v", fresh.Cache, err)
		}
		record := cache.records[fresh.Cache.OperationHash]
		if record.CacheVersion != "operation-v2" {
			t.Fatalf("stored version=%q", record.CacheVersion)
		}
		record.CacheVersion = " operation-v2 "
		cache.records[fresh.Cache.OperationHash] = record
		request.CacheVersion = "operation-v2"
		replay, err := client.Call(t.Context(), request)
		if err != nil || !replay.Cache.Served || replay.Cache.OperationHash != fresh.Cache.OperationHash || executor.executed != 1 {
			t.Fatalf("legacy replay cache=%#v dispatches=%d err=%v", replay.Cache, executor.executed, err)
		}
		for _, schema := range []int{3, cacheRecordSchemaVersion} {
			for _, version := range []string{"", "   ", "operation-other"} {
				record.SchemaVersion, record.CacheVersion = schema, version
				cache.records[fresh.Cache.OperationHash] = record
				assertRejected(t, client, request, executor)
			}
		}
	})

	t.Run("text zero and structured scalar values remain present", func(t *testing.T) {
		for _, test := range []struct {
			name   string
			output any
			kind   CallType
			schema json.RawMessage
		}{
			{name: "text string with leading zero", output: "0012", kind: CallTypeText},
			{name: "structured zero", output: map[string]any{"value": json.Number("0")}, kind: CallTypeStructured, schema: json.RawMessage(`{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"],"additionalProperties":false}`)},
			{name: "structured false", output: map[string]any{"value": false}, kind: CallTypeStructured, schema: json.RawMessage(`{"type":"object","properties":{"value":{"type":"boolean"}},"required":["value"],"additionalProperties":false}`)},
		} {
			test := test
			t.Run(test.name, func(t *testing.T) {
				cache := &memoryCache{records: make(map[string]CacheRecord)}
				fixture := fixtureProviderResult()
				fixture.Output = test.output
				client, executor := newClient(t, cache, fixture)
				request := baseRequest()
				request.CallType, request.Schema = test.kind, test.schema
				fresh, err := client.Call(context.Background(), request)
				if err != nil {
					t.Fatal(err)
				}
				replayed, err := client.Call(context.Background(), request)
				if err != nil || !reflect.DeepEqual(fresh.Output, replayed.Output) || executor.executed != 1 {
					t.Fatalf("scalar replay fresh=%#v cached=%#v calls=%d error=%v", fresh.Output, replayed.Output, executor.executed, err)
				}
			})
		}
	})

	t.Run("native replay needs a proven generation", func(t *testing.T) {
		for _, stage := range []string{"", "repair"} {
			cache := &memoryCache{records: make(map[string]CacheRecord)}
			client, executor := newClient(t, cache, fixtureProviderResult())
			request := baseRequest()
			if _, err := client.Call(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			mutate(t, cache, func(p *cachedProviderProjection) {
				p.NativeResponse = map[string]any{"output_text": p.Output}
				p.CompletedBy = stage
				if stage == "" {
					p.GenerationTarget = coreruntime.ExecutionTarget{}
				}
			})
			assertRejected(t, client, request, executor)
		}
	})

	t.Run("text output contract on fresh and replay", func(t *testing.T) {
		call := AssistantToolCall{ID: "c", Type: "function", Function: FunctionCall{Name: "f", Arguments: "{}"}}
		calls := make([]AssistantToolCall, 129)
		for i := range calls {
			calls[i] = call
		}
		for _, tc := range []struct {
			name  string
			value any
			valid bool
		}{
			{"boolean", false, false}, {"number", json.Number("0"), false}, {"object", map[string]any{"id": false}, false},
			{"empty assistant", AssistantOutput{}, false}, {"content only", AssistantOutput{Content: "yes"}, true},
			{"128 calls", AssistantOutput{ToolCalls: calls[:128]}, true}, {"129 calls", AssistantOutput{ToolCalls: calls}, false},
			{"invalid function", AssistantOutput{ToolCalls: []AssistantToolCall{{ID: "c", Type: "function", Function: FunctionCall{Name: "f", Arguments: "!"}}}}, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cache := &memoryCache{records: make(map[string]CacheRecord)}
				fixture := fixtureProviderResult()
				fixture.Output = tc.value
				client, executor := newClient(t, cache, fixture)
				request := baseRequest()
				result, err := client.Call(t.Context(), request)
				if tc.valid {
					if err != nil {
						t.Fatal(err)
					}
					hit, err := client.Call(t.Context(), request)
					if err != nil || !hit.Cache.Served || !reflect.DeepEqual(hit.Output, result.Output) || executor.executed != 1 {
						t.Fatalf("hit=%v error=%v calls=%d", hit.Output, err, executor.executed)
					}
					return
				}
				if err == nil || result.Output != nil || len(cache.records) != 0 {
					t.Fatal("invalid fresh output was admitted")
				}
				executor.result = fixtureProviderResult()
				if _, err := client.Call(t.Context(), request); err != nil {
					t.Fatal(err)
				}
				mutate(t, cache, func(p *cachedProviderProjection) {
					if a, ok := tc.value.(AssistantOutput); ok {
						p.Assistant = &a
						p.Output = nil
					} else {
						p.Output = tc.value
					}
				})
				assertRejected(t, client, request, executor)
			})
		}
	})

	t.Run("whitespace output is rejected before provider work", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		client, executor := newClient(t, cache, fixtureProviderResult())
		request := baseRequest()
		if _, err := client.Call(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		mutate(t, cache, func(projection *cachedProviderProjection) { projection.Output = " \n\t" })
		assertRejected(t, client, request, executor)
	})

	t.Run("invalid accounting is rejected without defaulting", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		client, executor := newClient(t, cache, fixtureProviderResult())
		request := baseRequest()
		if _, err := client.Call(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		mutate(t, cache, func(projection *cachedProviderProjection) {
			projection.Accounting.Usage = accounting.Usage{InputTokens: -1, Status: accounting.UsagePartial}
		})
		assertRejected(t, client, request, executor)
	})

	t.Run("invalid search metadata is rejected without trimming", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		fixture := fixtureProviderResult()
		fixture.Search = &SearchResult{Mode: "native", CostStatus: "unavailable", Sources: []SearchSource{{URL: "https://example.test/source", Title: "source"}}}
		client, executor := newClient(t, cache, fixture)
		request := baseRequest()
		if _, err := client.Call(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		mutate(t, cache, func(projection *cachedProviderProjection) {
			projection.Search.EntryPointHTML = strings.Repeat("x", 32769)
		})
		assertRejected(t, client, request, executor)
	})

	t.Run("structured cache output is revalidated against the original schema", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		fixture := fixtureProviderResult()
		fixture.Output = map[string]any{"id": float64(7)}
		client, executor := newClient(t, cache, fixture)
		request := baseRequest()
		request.CallType = CallTypeStructured
		request.Schema = json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}`)
		if _, err := client.Call(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		mutate(t, cache, func(projection *cachedProviderProjection) { projection.Output = map[string]any{"id": "wrong"} })
		assertRejected(t, client, request, executor)
	})

	t.Run("producer connection identity is checked", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		client, executor := newClient(t, cache, fixtureProviderResult())
		request := baseRequest()
		if _, err := client.Call(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		mutate(t, cache, func(projection *cachedProviderProjection) { projection.Producer.ConnectionID = "retired-connection" })
		if _, err := client.Call(context.Background(), request); err != nil {
			t.Fatalf("same target alias rejected: %v", err)
		}
		mutate(t, cache, func(projection *cachedProviderProjection) { projection.Producer.Provider = "different-provider" })
		assertRejected(t, client, request, executor)
	})

	t.Run("trailing projection JSON is rejected", func(t *testing.T) {
		cache := &memoryCache{records: make(map[string]CacheRecord)}
		client, executor := newClient(t, cache, fixtureProviderResult())
		request := baseRequest()
		if _, err := client.Call(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		cache.mu.Lock()
		for key, record := range cache.records {
			record.ProviderResult = append(record.ProviderResult, []byte(` {"trailing":true}`)...)
			cache.records[key] = record
		}
		cache.mu.Unlock()
		assertRejected(t, client, request, executor)
	})

	t.Run("cache lookup errors do not become misses", func(t *testing.T) {
		sentinel := errors.New("cache read failed")
		cache := &failingCache{err: sentinel}
		client, executor := newClient(t, cache, fixtureProviderResult())
		result, err := client.Call(context.Background(), baseRequest())
		if !errors.Is(err, sentinel) || result.Output != nil || result.ResultSource.Kind != ResultSourceNone || executor.executed != 0 {
			t.Fatalf("cache read failure result=%#v error=%v executions=%d", result, err, executor.executed)
		}
	})
}

type failingCache struct{ err error }

func (cache *failingCache) Get(context.Context, string) (CacheRecord, bool, error) {
	return CacheRecord{}, false, cache.err
}

func (*failingCache) Set(context.Context, string, CacheRecord) error { return nil }

func (*failingCache) Delete(context.Context, string) error { return nil }

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-228
func TestRecoveryIntegrityCacheWrite(t *testing.T) {
	t.Parallel()
	for _, mode := range []CacheMode{CacheModeCache, CacheModeRefresh} {
		mode := mode
		t.Run(string(mode), func(t *testing.T) {
			cache := &failingWriteCache{memoryCache: memoryCache{records: make(map[string]CacheRecord)}, err: errors.New("cache write unavailable")}
			executor := &fixedExecutor{result: fixtureProviderResult()}
			client, err := New(testOptionsWith(cache))
			if err != nil {
				t.Fatal(err)
			}
			client.executor, client.newID = executor, sequenceIDs()
			request := Request{
				ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages("cache write failure"), CallType: CallTypeText,
				CacheMode: mode, CacheVersion: "operation-v2", RecoveryPolicy: RecoveryPolicy{MaxAttempts: 1, RetryOn: []RecoveryCategory{}, Backoff: RecoveryBackoff{}},
			}
			result, err := client.Call(context.Background(), request)
			if err != nil || result.Output != "Apples, bananas" || result.Accounting.Result.Usage.TotalTokens != 15 || result.Cache.Status != "write_failed" || result.Cache.Written || result.Cache.Served || executor.executed != 1 || cache.sets != 1 {
				t.Fatalf("cache write failure result=%#v error=%v executions=%d sets=%d", result, err, executor.executed, cache.sets)
			}
		})
	}
	t.Run("accepted result survives cache write deadline", func(t *testing.T) {
		cache := &failingWriteCache{memoryCache: memoryCache{records: make(map[string]CacheRecord)}, err: context.DeadlineExceeded}
		executor := &fixedExecutor{result: fixtureProviderResult()}
		client, err := New(testOptionsWith(cache))
		if err != nil {
			t.Fatal(err)
		}
		client.executor, client.newID = executor, sequenceIDs()
		result, callErr := client.Call(context.Background(), Request{
			ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages("cache deadline"), CallType: CallTypeText,
			CacheMode: CacheModeCache, CacheVersion: "operation-v2",
			RecoveryPolicy: RecoveryPolicy{MaxAttempts: 1, RetryOn: []RecoveryCategory{}, Backoff: RecoveryBackoff{}},
		})
		if callErr != nil || result.Output == nil || result.Cache.Status != "write_failed" || result.Cache.Written || executor.executed != 1 || cache.sets != 1 {
			t.Fatalf("cache write deadline result=%#v error=%v executions=%d sets=%d", result, callErr, executor.executed, cache.sets)
		}
	})
}

type failingWriteCache struct {
	memoryCache
	err error
}

func (cache *failingWriteCache) Set(context.Context, string, CacheRecord) error {
	cache.mu.Lock()
	cache.sets++
	cache.mu.Unlock()
	return cache.err
}

func TestEmptyProviderResponseRetriesSameOperationBeforeCaching(t *testing.T) {
	cache := &memoryCache{records: make(map[string]CacheRecord)}
	executor := &fixedExecutor{
		result: fixtureProviderResult(),
		sequence: []error{
			&retry.ProviderError{Code: "empty_response", Category: retry.CategoryEmpty, RawResponse: `{"output_text":""}`},
			nil,
		},
	}
	client, err := New(testOptionsWith(cache))
	if err != nil {
		t.Fatal(err)
	}
	client.executor = executor
	client.newID = sequenceIDs()
	result, err := client.Call(context.Background(), Request{
		ConnectionID: "primary", ModelID: "gpt-test", Messages: testMessages("retry empty output"),
		CallType: CallTypeText, CacheMode: CacheModeCache, RecoveryPolicy: RecoveryPolicy{MaxAttempts: 2, RetryOn: []RecoveryCategory{"network", "rate_limit", "server_error", "empty_response", "provider_retry"}, Backoff: RecoveryBackoff{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "Apples, bananas" || executor.executed != 2 || cache.gets != 1 || cache.sets != 1 || len(result.Attempts) != 2 {
		t.Fatalf("empty response retry = result=%#v executed=%d gets=%d sets=%d", result, executor.executed, cache.gets, cache.sets)
	}
	if result.Attempts[0].Category != "empty_response" || !result.Attempts[0].Retryable || result.Attempts[0].Code != "empty_response" {
		t.Fatalf("first attempt metadata = %#v", result.Attempts[0])
	}
}

func fixtureProviderResult() coreruntime.ProviderResult {
	return coreruntime.ProviderResult{
		Output:     "Apples, bananas",
		Accounting: testLedger(12, 0, 0, 3, 0, accounting.ExactCost(0.0000225, "calculated")),
	}
}

func sequenceIDs() func() (string, error) {
	next := 0
	return func() (string, error) {
		next++
		return string(rune('a' + next)), nil
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-534
func TestSearchProvenanceCacheProjection(t *testing.T) {
	store := &memoryCache{records: make(map[string]CacheRecord)}
	adapter := &cacheAdapter{store: store}
	search := &SearchResult{Mode: "native", Executed: true, CostStatus: "unavailable", Sources: []SearchSource{{URL: "https://example.test/a", Title: "A"}}, Calls: []SearchCall{{ID: "ws_1", Status: "completed", Action: &SearchAction{Type: "search", Query: "q"}, Sources: []SearchSource{{URL: "https://example.test/a", Title: "A"}}}}, CitationTextSHA256: "2b82c37965faf7db40dae134cc94675e0f6dac048a0173a1861b6ed1b8db7d5b", Citations: []coreruntime.SearchCitation{{URL: "https://example.test/a", Title: "A", StartIndex: 0, EndIndex: 1}}, Incomplete: true}
	want := coreruntime.CachedResult{ProjectionCallID: "producer", ProviderResult: coreruntime.ProviderResult{Search: search, Output: map[string]any{"answer": "ok"}, AssistantText: `{"answer":"ok"}`}}
	search.Warnings = []string{"invalid_citation"}
	if err := adapter.Set(context.Background(), "hash", "v", want); err != nil {
		t.Fatal(err)
	}
	got, found, err := adapter.Get(context.Background(), "hash", "v")
	if err != nil || !found {
		t.Fatalf("cache get: found=%v err=%v", found, err)
	}
	if got.ProjectionCallID != want.ProjectionCallID || got.ProviderResult.AssistantText != want.ProviderResult.AssistantText || !reflect.DeepEqual(got.ProviderResult.Search, search) {
		t.Fatalf("search or original text lost: %#v", got.ProviderResult)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-011
func TestCachePriorRecordIsColdForInjectedExecutor(t *testing.T) {
	store := &memoryCache{records: make(map[string]CacheRecord)}
	executor := &fixedExecutor{result: fixtureProviderResult()}
	client, err := New(testOptionsWith(store))
	if err != nil {
		t.Fatal(err)
	}
	client.executor = executor
	request := Request{ModelID: "gpt-test", Messages: testMessages("old entry"), CallType: CallTypeText, CacheMode: CacheModeCache, RecoveryPolicy: DefaultRecoveryPolicy()}
	seed, err := client.Call(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	old := store.records[seed.Cache.OperationHash]
	old.SchemaVersion = 3
	old.ProviderResult = json.RawMessage(`{"output":{"tool_calls":[]}}`)
	store.records[seed.Cache.OperationHash] = old
	fresh, err := client.Call(context.Background(), request)
	if err != nil || fresh.Cache.Served || !fresh.Cache.Written || fresh.Output != executor.result.Output {
		t.Fatalf("old record did not become a clean miss: %+v %v", fresh.Cache, err)
	}
	hit, err := client.Call(context.Background(), request)
	if err != nil || !hit.Cache.Served || executor.executed != 2 {
		t.Fatalf("replacement record did not replay: %+v %v calls=%d", hit.Cache, err, executor.executed)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-011
func TestCacheCompleteProviderResult(t *testing.T) {
	assistant := AssistantOutput{Content: "Looking up results", ToolCalls: []AssistantToolCall{
		{ID: "call_1", ItemID: "fc_1", Type: "function", Function: FunctionCall{Name: "first", Arguments: `{"n":9007199254740993}`}},
		{ID: "call_2", ItemID: "fc_2", Type: "function", Function: FunctionCall{Name: "second", Arguments: "{}"}},
	}}
	object := map[string]any{"tool_calls": []any{}, "content": "user-defined JSON", "n": json.Number("9007199254740993")}
	for _, tc := range []struct {
		name         string
		output, want any
	}{
		{"assistant", assistant, assistant}, {"assistant pointer", &assistant, assistant},
		{"assistant message without tools", AssistantOutput{Content: "done"}, AssistantOutput{Content: "done"}},
		{"structured object resembling a tool call", object, object},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter := cacheAdapter{store: &memoryCache{records: make(map[string]CacheRecord)}}
			result := fixtureProviderResult()
			result.AssistantText = "original"
			result.Output = tc.output
			result.Stream = coreruntime.StreamDiagnostics{TerminalState: "completed", EventCount: 9}
			saved := coreruntime.CachedResult{ProjectionCallID: "producer", ResponseCreatedAt: 123456789, ProviderResult: result, CompletedBy: "generation"}
			if err := adapter.Set(context.Background(), "hash", "v", saved); err != nil {
				t.Fatal(err)
			}
			got, found, err := adapter.Get(context.Background(), "hash", "v")
			saved.Output = tc.want
			if err != nil || !found || !reflect.DeepEqual(got, saved) {
				t.Fatalf("whole result replay: got %#v, want %#v, error %v", got, saved, err)
			}
		})
	}
}

type optionCacheSearcher struct{ calls int }

func (s *optionCacheSearcher) Search(context.Context, string) (string, error) {
	s.calls++
	return "https://source.test Evidence", nil
}

func TestCacheReplayOrdinaryOptionIdentity(t *testing.T) {
	for _, native := range []bool{true, false} {
		t.Run(map[bool]string{true: "native", false: "jina"}[native], func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"status":"completed","output":[{"type":"web_search_call","status":"completed"},{"type":"message","content":[{"type":"output_text","text":"Answer"}]}]}`))
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			searcher := &optionCacheSearcher{}
			router, err := providers.NewRouter(providers.Config{EndpointPolicy: providers.EndpointPolicy{PrivateAllowedHosts: []string{"127.0.0.1"}, PrivateAllowlist: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, TLSConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}, WebSearcher: searcher})
			if err != nil {
				t.Fatal(err)
			}
			cache := &memoryCache{records: map[string]CacheRecord{}}
			connection := testConnection()
			connection.BaseURL = server.URL
			connection.SupportsWebSearch = native
			client, err := New(Options{Connections: ConnectionCatalog{connection.ID: connection}, DefaultConnection: connection.ID, Cache: cache, Executor: router})
			if err != nil {
				t.Fatal(err)
			}
			for _, tc := range []struct {
				options string
				hit     bool
			}{
				{`{"fixture_option":{"a":9007199254740992,"b":false}}`, false},
				{`{"fixture_option":{"b":false,"a":9007199254740992}}`, true},
				{`{"fixture_option":{"a":9007199254740993,"b":false}}`, false},
				{`{"fixture_option":{"a":9007199254740993,"b":false},"store":false}`, false},
				{`{"store":false,"fixture_option":{"b":false,"a":9007199254740993}}`, true},
			} {
				var opts map[string]any
				d := json.NewDecoder(strings.NewReader(tc.options))
				d.UseNumber()
				if err := d.Decode(&opts); err != nil {
					t.Fatal(err)
				}
				models, searches := calls.Load(), searcher.calls
				result, err := client.Call(context.Background(), Request{ModelID: "fixture", Messages: testMessages("query"), CallType: CallTypeText, WebSearch: true, OptionProtocol: "responses", ProviderOptions: opts, CacheMode: CacheModeCache, RecoveryPolicy: DefaultRecoveryPolicy()})
				if err != nil || result.Cache.Served != tc.hit {
					t.Fatalf("%s: cache=%+v err=%v", tc.options, result.Cache, err)
				}
				wantModels, wantSearches := int32(1), 0
				if tc.hit {
					wantModels = 0
				} else if !native {
					wantSearches = 1
				}
				if calls.Load()-models != wantModels || searcher.calls-searches != wantSearches {
					t.Fatalf("model/search %d/%d", calls.Load()-models, searcher.calls-searches)
				}
			}
		})
	}
}
