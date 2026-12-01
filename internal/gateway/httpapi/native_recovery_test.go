package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-462

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/internal/testfixture/native"
	"github.com/prls-co/harden-llm/stateful"
)

func TestNativeRecoveryInteractions(t *testing.T) {
	t.Parallel()
	catalog, err := stateful.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	// Five native endpoint families, not five inference types: Agent uses Responses.
	ids := []string{"CPA gpt-6.1-sol", "OpenRouter DeepSeek V4 Pro", "Gemini 3.1 Flash Lite", "Claude Sonnet 4.6", "Perplexity GPT-6.1 Sol"}
	paths := [][]string{{"jsonRepair", "initial"}, {"jsonRepair", "escalation"}, {"rerun", "target"}, {"rerun", "jsonRepair", "initial"}, {"rerun", "jsonRepair", "escalation"}}
	var lock sync.Mutex
	var queue []nativeRequestExpectation
	var received []string
	var invalid string
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		defer lock.Unlock()
		if len(queue) == 0 {
			t.Error("unexpected native recovery dispatch")
			http.Error(w, "unexpected dispatch", 400)
			return
		}
		e := queue[0]
		queue = queue[1:]
		if err := verifyNativeRequest(r, e); err != nil {
			t.Error(err)
			http.Error(w, "native oracle rejected request", 400)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		model, _ := body["model"].(string)
		if strings.Contains(r.URL.Path, ":generateContent") {
			model = strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1beta/models/"), ":generateContent")
		}
		received = append(received, model)
		text := invalid
		if model == "fixture-rerun-repair-escalation" {
			text = presetFixtureText
		}
		native.WriteResponse(w, r, body, text)
	}))
	defer provider.Close()
	roots := x509.NewCertPool()
	roots.AddCert(provider.Certificate())
	selected := stateful.Catalog{}
	connections := []hardenllm.Connection{}
	for _, id := range ids {
		preset := catalog[id]
		var d map[string]any
		if err = json.Unmarshal(preset.Definition, &d); err != nil {
			t.Fatal(err)
		}
		base := provider.URL + "/v1"
		if d["provider"] == "google" {
			base = provider.URL
		}
		d["baseUrl"] = base
		preset.Definition, _ = json.Marshal(d)
		selected[id] = preset
		connections = append(connections, hardenllm.Connection{ID: preset.Binding.DeploymentUpstreamID, Provider: d["provider"].(string), Protocol: d["apiInferenceType"].(string), BaseURL: base, APIKey: "fixture-provider-secret"})
	}
	service, err := stateful.NewService(stateful.Config{Presets: selected, Client: stateful.ClientOptions{Connections: connections, DefaultConnection: connections[0].ID, EndpointPolicy: hardenllm.EndpointPolicy{PrivateAllowedHosts: []string{"127.0.0.1"}, TLSConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}})
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	for _, source := range ids {
		for _, target := range ids {
			for slot, path := range paths {
				for _, failure := range []string{"syntax", "schema"} {
					for _, remaining := range []int{0, 1} {
						runs++
						name := fmt.Sprintf("%s/%s/%d/%s/remaining-%d", source, target, slot, failure, remaining)
						t.Run(name, func(t *testing.T) {
							targetAttempt := slot + 2
							budget := targetAttempt - 1 + remaining
							leaf := func(id, model string) map[string]any {
								return map[string]any{"source": "profile", "profileId": id, "modelId": model}
							}
							policy := map[string]any{"maxAttempts": budget, "retryOn": []string{}, "backoff": map[string]any{"baseDelayMs": 0, "maxDelayMs": 0}, "jsonRepair": map[string]any{"initial": leaf(source, "fixture-fail-1"), "escalation": leaf(source, "fixture-fail-2")}, "rerun": map[string]any{"target": leaf(source, "fixture-fail-3"), "jsonRepair": map[string]any{"initial": leaf(source, "fixture-fail-4"), "escalation": leaf(source, "fixture-fail-5")}}}
							node := policy
							for _, key := range path[:len(path)-1] {
								node = node[key].(map[string]any)
							}
							node[path[len(path)-1]] = leaf(target, "fixture-rerun-repair-escalation")
							raw, _ := json.Marshal(policy)
							var inputValues struct {
								Schema json.RawMessage `json:"schema"`
							}
							if err := json.Unmarshal(selected[source].Inputs, &inputValues); err != nil {
								t.Fatal(err)
							}
							input := stateful.RunInput{ProfileID: source, ModelID: "fixture-fail-0", UserPrompt: "return the original object", CallType: hardenllm.CallTypeStructured, Schema: inputValues.Schema, RecoveryPolicy: raw, CacheMode: hardenllm.CacheModeOff}
							expectedModels := []string{}
							expectations := []nativeRequestExpectation{}
							for attempt := 0; attempt < budget; attempt++ {
								profile, model := source, fmt.Sprintf("fixture-fail-%d", attempt)
								if attempt == slot+1 {
									profile = target
									model = "fixture-rerun-repair-escalation"
								}
								e, err := presetNativeExpectation(selected, profile, model, "", "structured")
								if err != nil {
									t.Fatal(err)
								}
								e.prompt = input.UserPrompt
								expectations = append(expectations, e)
								expectedModels = append(expectedModels, model)
							}
							lock.Lock()
							queue = expectations
							received = nil
							invalid = "not-json"
							if failure == "schema" {
								invalid = `{"joke":17,"explanation":"wrong type"}`
							}
							lock.Unlock()
							output, _, err := service.Run(context.Background(), strings.Repeat("a", 64), input)
							lock.Lock()
							actual := append([]string{}, received...)
							left := len(queue)
							lock.Unlock()
							if fmt.Sprint(actual) != fmt.Sprint(expectedModels) || left != 0 || len(output.Attempts) != budget {
								t.Fatalf("native ordering/budget differs: calls=%v want=%v attempts=%d left=%d err=%v", actual, expectedModels, len(output.Attempts), left, err)
							}
							if remaining == 1 {
								producer := output.ResultSource.Producer
								if err != nil || output.StopReason != "succeeded" || producer == nil || producer.ModelID != "fixture-rerun-repair-escalation" || producer.ProfileID != target || output.SelectedTarget == nil || output.SelectedTarget.ModelID != "fixture-fail-0" || output.ResultSource.AttemptNumber != targetAttempt {
									t.Fatalf("target did not produce result: status=%s stop=%s producer=%+v attempt=%d err=%v", output.Status, output.StopReason, producer, output.ResultSource.AttemptNumber, err)
								}
							} else {
								if err == nil || output.StopReason != "attempts_exhausted" || output.Output != nil {
									t.Fatalf("exhausted budget dispatched target or exposed invalid output: status=%s stop=%s output=%v err=%v", output.Status, output.StopReason, output.Output, err)
								}
							}
						})
					}
				}
			}
		}
	}
	if runs != 500 {
		t.Fatalf("incomplete finite domain: %d want 500", runs)
	}
}

func TestRecoveryPreparationGatewayOutcomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reason, code                string
		status, attempts, requests, reads int
	}{
		{"large repair input", "repair_input_limit_exceeded", "REPAIR_INPUT_LIMIT", 502, 1, 1, 1},
		{"static endpoint", "configuration_error", "upstream_error", 502, 0, 0, 0},
		{"static recovery endpoint", "configuration_error", "upstream_error", 502, 1, 1, 1},
		{"dispatch TLS", "terminal_error", "TLS_OR_TRANSPORT_CONFIGURATION", 502, 1, 0, 1},
		{"public missing binding", "", "upstream_error", 502, 0, 0, 0},
		{"caller option", "", "invalid_request", 400, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			answer := "invalid-json"
			if tc.name == "large repair input" {
				answer = strings.Repeat("x", 128<<10)
			}
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"status":"completed","output_text":%q,"usage":{"input_tokens":4,"output_tokens":3,"total_tokens":7}}`, answer)
			}))
			defer upstream.Close()
			opts := contractClientOptions(upstream)
			cache := &countedContractCache{projectionCache: projectionCache{records: make(map[string]hardenllm.CacheRecord)}}
			opts.Cache = cache
			policy := hardenllm.RecoveryPolicy{MaxAttempts: 2, RetryOn: []hardenllm.RecoveryCategory{}, JSONRepair: &hardenllm.JSONRepairPlan{Initial: hardenllm.RecoveryTarget{Source: "generation"}}}
			var capture hardenllm.DiagnosticCapture
			input := hardenllm.Request{ModelID: "test", CallType: hardenllm.CallTypeStructured, Messages: []hardenllm.Message{{Role: "user", Content: json.RawMessage(`"give answer"`)}}, Schema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`), CacheMode: hardenllm.CacheModeCache, CaptureDiagnostics: func(c hardenllm.DiagnosticCapture) { capture = c }}
			switch tc.name {
			case "static endpoint", "static recovery endpoint":
				opts.EndpointPolicy.AllowedHosts = []string{"127.0.0.1"}
				if tc.name == "static endpoint" {
					opts.Connections[0].BaseURL = "https://unconfigured.invalid"
				} else {
					second := opts.Connections[0]
					second.ID, second.BaseURL = "second", "https://unconfigured.invalid"
					opts.Connections = append(opts.Connections, second)
					policy.JSONRepair.Initial = hardenllm.RecoveryTarget{Source: "model", ModelID: "repair", ConnectionID: second.ID}
				}
			case "dispatch TLS":
				opts.EndpointPolicy.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: x509.NewCertPool()}
			case "public missing binding":
				policy.JSONRepair.Initial = hardenllm.RecoveryTarget{Source: "model", ModelID: "repair", ConnectionID: "absent"}
			case "caller option":
				policy.JSONRepair.Initial = hardenllm.RecoveryTarget{Source: "unknown"}
			}
			input.RecoveryPolicy = policy
			client, err := stateful.NewClient(opts)
			if err != nil {
				t.Fatal(err)
			}
			result, err := client.Call(t.Context(), input)
			if err == nil {
				t.Fatal("expected call error")
			}
			w := httptest.NewRecorder()
			(&API{}).writeCallError(w, err, result, true)
			var problem struct {
				Error  openAIError
				Harden struct {
					Diagnostics hardenllm.Diagnostics
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil {
				t.Fatal(err)
			}
			if w.Code != tc.status || problem.Error.Code != tc.code || problem.Harden.Diagnostics.StopReason != tc.reason ||
				result.Diagnostics.StopReason != tc.reason || result.Diagnostics.AttemptsUsed != tc.attempts ||
				int(calls.Load()) != tc.requests || cache.reads != tc.reads || cache.writes != 0 {
				t.Fatalf("status=%d code=%q stops=%q/%q attempts=%d requests=%d cache=%d/%d err=%v",
					w.Code, problem.Error.Code, problem.Harden.Diagnostics.StopReason, result.Diagnostics.StopReason,
					result.Diagnostics.AttemptsUsed, calls.Load(), cache.reads, cache.writes, err)
			}
			if tc.reason != "" && (capture.Trace.StopReason != tc.reason || capture.Trace.Status != "failure" || len(capture.Trace.Attempts) != tc.attempts) {
				t.Fatalf("capture status=%q reason=%q attempts=%d capture error=%q", capture.Trace.Status, capture.Trace.StopReason, len(capture.Trace.Attempts), capture.ErrorCode)
			}
			if tc.name == "caller option" && problem.Error.Param != "recoveryPolicy.jsonRepair.initial" {
				t.Errorf("caller field=%v", problem.Error.Param)
			}
			if tc.requests == 1 && result.Accounting.Provider.Usage.PromptTokens != 4 {
				t.Errorf("missing incurred usage: %+v", result.Accounting.Provider.Usage)
			}
		})
	}
}
