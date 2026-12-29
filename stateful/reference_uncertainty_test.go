package stateful

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-540.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/stateful/admission"
)

func referenceUncertaintyService(t *testing.T, pool *pgxpool.Pool, mode string, logger ...*slog.Logger) (*Service, *admission.Gate, *atomic.Int32, <-chan struct{}) {
	t.Helper()
	calls := &atomic.Int32{}
	entered := make(chan struct{})
	release := make(chan struct{})
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var input struct {
			Stream bool `json:"stream"`
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || !input.Stream {
			t.Error("CPA native request must stream")
			w.WriteHeader(400)
			return
		}
		if mode == "no_headers" {
			<-r.Context().Done()
			<-release
			return
		}
		w.Header().Set("X-Cpa-Trace-Id", "synthetic-private-prefix-0123abcd")
		if mode == "rejected" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"code":"invalid_request","message":"private rejection"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.created\",\"response\":{\"status\":\"in_progress\"}}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"private partial\"}\n\n")
		w.(http.Flusher).Flush()
		close(entered)
		switch mode {
		case "canceled", "deadline":
			<-r.Context().Done()
			<-release
		case "partial":
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			connection.Close()
		case "completed":
			fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"fixture\",\"status\":\"completed\",\"output_text\":\"OK\",\"usage\":{\"input_tokens\":4,\"output_tokens\":3,\"total_tokens\":7}}}\n\n")
		}
	}))
	t.Cleanup(func() { close(release); provider.Close() })
	roots := x509.NewCertPool()
	roots.AddCert(provider.Certificate())
	catalog := fixtureCatalog(t)
	preset := catalog["CPA Responses"]
	var definition Profile
	if json.Unmarshal(preset.Definition, &definition) != nil {
		t.Fatal("invalid preset")
	}
	definition.BaseURL = provider.URL + "/v1"
	preset.Definition, _ = json.Marshal(definition)
	preset.Binding = ProfileCredentialBinding{Source: "deployment", DeploymentUpstreamID: "cpa"}
	gate, err := admission.NewGate(admission.DefaultPolicy(), admission.Options{PoolID: "pool"})
	if err != nil {
		t.Fatal(err)
	}
	headerTimeout := time.Duration(0)
	if mode == "no_headers" {
		headerTimeout = 100 * time.Millisecond
	}
	var log *slog.Logger
	if len(logger) > 0 {
		log = logger[0]
	}
	service, err := NewService(Config{Pool: pool, History: HistoryConfig{Enabled: pool != nil},
		Presets:      Catalog{"CPA Responses": preset},
		Gate:         gate,
		GateEndpoint: definition.BaseURL,
		Client: ClientOptions{
			Connections: []hardenllm.Connection{{ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: definition.BaseURL, APIKey: "synthetic-provider-key"}}, DefaultConnection: "cpa",
			Logger:         log,
			EndpointPolicy: hardenllm.EndpointPolicy{PrivateAllowedHosts: []string{"127.0.0.1"}, TLSConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: headerTimeout},
		}})
	if err != nil {
		t.Fatal(err)
	}
	return service, gate, calls, entered
}

func uncertaintyRunInput() RunInput {
	return RunInput{ProfileID: "CPA Responses", UserPrompt: "private prompt", CallType: hardenllm.CallTypeText, CacheMode: hardenllm.CacheModeOff, TimeoutMS: 1000,
		RecoveryPolicy: json.RawMessage(`{"maxAttempts":3,"retryOn":["network","server_error"],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}`)}
}

func TestReferenceProviderUncertainty(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"partial", "canceled", "rejected", "completed"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			service, gate, calls, entered := referenceUncertaintyService(t, nil, mode)
			input := uncertaintyRunInput()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if mode == "canceled" {
				go func() {
					select {
					case <-entered:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			out, _, err := service.Run(ctx, strings.Repeat("a", 64), input)
			if calls.Load() != 1 || gate.Snapshot().Active != 0 || len(out.Attempts) != 1 || !out.ProviderInvoked {
				t.Fatalf("dispatch/gate changed: calls=%d active=%d attempts=%d error=%v problem=%+v", calls.Load(), gate.Snapshot().Active, len(out.Attempts), err, ProjectRunError(err))
			}
			if out.Cache.Written {
				t.Fatal("cached an unconfirmed/failed result")
			}
			problem := ProjectRunError(err)
			switch mode {
			case "partial", "canceled":
				if err == nil || problem.Code != "execution_unconfirmed" || out.Output != nil || out.Attempts[0].Retryable {
					t.Fatalf("unknown provider outcome became definitive: error=%v problem=%+v status=%s", err, problem, out.Status)
				}
				if out.Accounting.Provider.Usage.Status == "complete" {
					t.Fatal("unknown provider usage became complete")
				}
				if mode == "partial" {
					stream := out.Attempts[0].Stream
					if stream == nil || stream.OutputBytes != int64(len("private partial")) || stream.FirstOutputMs == nil || stream.TerminalState != "missing" {
						t.Fatal("fixture did not reproduce output followed by a missing terminal", stream)
					}
				}
			case "rejected":
				if err == nil || problem.Code == "execution_unconfirmed" {
					t.Fatal("known rejection became unknown", err, problem)
				}
			case "completed":
				if err != nil || problem != nil || out.Output != "OK" || out.Accounting.Provider.Usage.TotalTokens != 7 {
					t.Fatal("known completion changed", err, problem, out.Accounting)
				}
			}
		})
	}
}

type markedRunFailure struct {
	error
	unconfirmed bool
}

func (e markedRunFailure) InferenceUnconfirmed() bool { return e.unconfirmed }

func TestReferenceUncertaintyProjection(t *testing.T) {
	t.Parallel()
	cause := errors.New("private provider detail")
	for _, stop := range []struct {
		err  error
		code string
	}{
		{context.Canceled, "canceled"}, {context.DeadlineExceeded, "deadline_exceeded"},
	} {
		for _, tc := range []struct {
			name    string
			failure error
			want    string
		}{
			{"marker true", markedRunFailure{cause, true}, "execution_unconfirmed"},
			{"marker false", markedRunFailure{cause, false}, stop.code},
			{"uncertain provider code", &hardenllm.ProviderError{Err: cause, Code: "execution_unconfirmed"}, "execution_unconfirmed"},
			{"known provider code", &hardenllm.ProviderError{Err: cause, Code: "ECONNRESET"}, stop.code},
		} {
			t.Run(stop.code+"/"+tc.name, func(t *testing.T) {
				problem := ProjectRunError(errors.Join(stop.err, tc.failure))
				if problem == nil || problem.Code != tc.want || strings.Contains(problem.Message, cause.Error()) {
					t.Fatalf("projected problem=%+v, want %s without provider detail", problem, tc.want)
				}
			})
		}
	}
}
