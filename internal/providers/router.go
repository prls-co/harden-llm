// Package providers implements all built-in provider protocols through one
// endpoint-validated HTTP transport.
package providers

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/internal/runtime"
)

var errResponseTooLarge = errors.New("provider response exceeded the size limit")

// The trace prefix may contain credential metadata. Retain only its bounded suffix.
var cpaCorrelationSuffix = regexp.MustCompile(`(?i)-([a-f0-9]{8})$`)

const (
	defaultMaxResponseBytes   = 16 << 20
	defaultAnthropicVersion   = "2023-06-01"
	responseProjectionVersion = "v6"
)

var (
	responsesRetryDirectivePattern = regexp.MustCompile(`^An error occurred while processing your request\.\s+You can retry your request\b`)
	responsesRequestIDPattern      = regexp.MustCompile(`\brequest ID\s+([A-Za-z0-9][A-Za-z0-9_-]{7,127})\b`)
)

// Config configures a provider router.
type Config struct {
	EndpointPolicy       EndpointPolicy
	Logger               *slog.Logger
	MaxResponseBytes     int64
	WebSearcher          Searcher
	JinaAPIKey           string
	JinaTimeout          time.Duration
	JinaMaxResponseBytes int64
	Now                  func() time.Time
}

// Router prepares and executes every supported provider protocol.
type Router struct {
	client           *http.Client
	guard            *endpointGuard
	logger           *slog.Logger
	maxResponseBytes int64
	webSearcher      Searcher
	now              func() time.Time
}

type preparedRequest struct {
	url            *url.URL
	headers        http.Header
	body           []byte
	provider       string
	protocol       string
	callType       string
	timeout        time.Duration
	operation      cachekey.Operation
	webSearch      *preparedWebSearch
	searchMode     string
	nativeResponse bool
	includeResults bool
}

func (request preparedRequest) PermitsNativeResponse() bool { return request.nativeResponse }

// NewRouter creates a router with one hardened, reusable egress client.
func NewRouter(config Config) (*Router, error) {
	guard, err := newEndpointGuard(config.EndpointPolicy)
	if err != nil {
		return nil, err
	}
	client, err := newSafeHTTPClientWithGuard(config.EndpointPolicy, guard)
	if err != nil {
		return nil, err
	}
	logger := config.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	maximum := config.MaxResponseBytes
	if maximum <= 0 {
		maximum = defaultMaxResponseBytes
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	webSearcher := config.WebSearcher
	if webSearcher == nil {
		webSearcher, err = newJinaSearcher(config.EndpointPolicy, logger, config.JinaAPIKey, config.JinaTimeout, config.JinaMaxResponseBytes, now)
		if err != nil {
			return nil, err
		}
	}
	return &Router{client: client, guard: guard, logger: logger, maxResponseBytes: maximum, webSearcher: webSearcher, now: now}, nil
}

// Prepare converts a provider-neutral call into one canonical operation and an
// origin-bound request. No credential is placed in the operation descriptor.
func (router *Router) Prepare(ctx context.Context, connection runtime.Connection, credential runtime.Credential, call runtime.Call) (runtime.PreparedOperation, error) {
	if router == nil || router.client == nil || router.guard == nil {
		return runtime.PreparedOperation{}, &runtime.ConfigurationError{Err: errors.New("providers: router is not initialized")}
	}
	if err := validateConnection(connection, call); err != nil {
		return runtime.PreparedOperation{}, err
	}
	nativeSearch := nativeWebSearchEnabled(connection, call)
	normalizedInclude, badInclude, validInclude := runtime.NormalizeWebSearchInclude(call.WebSearchInclude)
	if !validInclude {
		return runtime.PreparedOperation{}, &retry.ValidationError{Field: "include", Message: "unsupported include value: " + badInclude}
	}
	call.WebSearchInclude = normalizedInclude
	includeResults := false
	for _, item := range normalizedInclude {
		if item == runtime.WebSearchIncludeResults {
			includeResults = true
		}
	}
	if !includeResults && hasIncludeValue(call.ProviderOptions["include"], runtime.WebSearchIncludeResults) {
		includeResults = true
	}
	if includeResults {
		if !(searchRequested(call) && nativeSearch && connection.APIInferenceType == "responses" && !strings.EqualFold(connection.Provider, "perplexity")) {
			return runtime.PreparedOperation{}, &retry.ValidationError{Field: "include", Message: "web_search_call.results requires an upstream with native Responses web search"}
		}
	}
	if searchRequested(call) && !(connection.APIInferenceType == "responses" && nativeSearch) && len(call.WebSearchTool) > 0 {
		var tool map[string]json.RawMessage
		if err := json.Unmarshal(call.WebSearchTool, &tool); err != nil {
			return runtime.PreparedOperation{}, &retry.ValidationError{Field: "tools", Message: "invalid web search tool"}
		}
		for key := range tool {
			if key != "type" && key != "search_context_size" && key != "user_location" {
				return runtime.PreparedOperation{}, &retry.ValidationError{Field: "tools", Message: key + " requires an upstream with native OpenAI web search"}
			}
		}
	}
	provider, protocol, path, payload, semanticHeaders, err := buildPayload(connection, call)
	if err != nil {
		return runtime.PreparedOperation{}, err
	}
	identity, requestURL, err := endpointURL(connection.BaseURL, connection.APIInferenceType, path)
	if err != nil {
		return runtime.PreparedOperation{}, &runtime.ConfigurationError{Err: err}
	}
	if _, err = router.guard.validateURL(requestURL.String()); err != nil {
		return runtime.PreparedOperation{}, &runtime.ConfigurationError{Err: err}
	}
	headers, err := providerHeaders(connection.APIInferenceType, credential)
	if err != nil {
		return runtime.PreparedOperation{}, &runtime.ConfigurationError{Err: err}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return runtime.PreparedOperation{}, fmt.Errorf("providers: encode request payload: %w", err)
	}
	timeout, err := requestTimeout(call.ProviderOptions)
	if err != nil {
		return runtime.PreparedOperation{}, err
	}
	// The same upstream payload can serve translated, batch, or reference requests.
	nativeResponse := call.OptionProtocol == connection.APIInferenceType && (path == "/responses" || path == "/chat/completions") && call.Repair == nil
	version := responseProjectionVersion
	if nativeResponse && path == "/responses" && nativeSearch {
		// Older native search records can retain an aggregate containing preliminary text.
		version = "v8-native-search"
	} else if nativeResponse {
		version = "v7-native"
	}
	operation := cachekey.Operation{
		SchemaVersion: cachekey.OperationSchemaVersion,
		Protocol:      protocol,
		Endpoint: cachekey.Endpoint{
			Identity: identity, Method: http.MethodPost, Path: path,
		},
		Model: call.ModelID, Payload: operationPayload(payload, connection, call), SemanticHeaders: semanticHeaders,
		ResponseProjection: cachekey.ResponseProjection{
			Provider: provider, Kind: responseKind(call.CallType), Version: version,
		},
	}
	request := preparedRequest{
		url: requestURL, headers: headers, body: body, provider: provider, protocol: protocol,
		callType: call.CallType, timeout: timeout, operation: operation,
		webSearch: fallbackWebSearch(connection, call), includeResults: includeResults,
	}
	if searchRequested(call) {
		request.searchMode = "jina"
		if nativeSearch {
			request.searchMode = "native"
		}
	}
	request.nativeResponse = nativeResponse && request.searchMode != "jina"
	return runtime.PreparedOperation{Operation: operation, Opaque: request}, nil
}

// Execute performs a prepared request and normalizes its result.
func (router *Router) Execute(ctx context.Context, operation runtime.PreparedOperation) (finalResult runtime.ProviderResult, finalErr error) {
	var modelStarted time.Time
	cpaID := ""
	var headerMS atomic.Int64
	headerMS.Store(-1)
	if router == nil || router.client == nil {
		return runtime.ProviderResult{}, errors.New("providers: router is not initialized")
	}
	prepared, ok := operation.Opaque.(preparedRequest)
	if !ok {
		return runtime.ProviderResult{}, errors.New("providers: invalid prepared operation")
	}
	if prepared.operation.Protocol != operation.Operation.Protocol || prepared.operation.Endpoint.Identity != operation.Operation.Endpoint.Identity {
		return runtime.ProviderResult{}, errors.New("providers: prepared operation identity mismatch")
	}
	requestContext := ctx
	cancel := func() {}
	if prepared.timeout > 0 {
		requestContext, cancel = context.WithTimeout(ctx, prepared.timeout)
	}
	defer cancel()
	var facts modelOperationFacts
	defer func() {
		finalResult.Stream.CorrelationID = cpaID
		if n := headerMS.Load(); n >= 0 {
			finalResult.Stream.HeadersMs = &n
		}
		if modelStarted.IsZero() {
			return
		}
		code, typeName, category := classifyDiagnosticError(finalErr)
		level := slog.LevelInfo
		if finalErr != nil {
			level = slog.LevelWarn
		}
		attrs := []any{
			"stage", "provider_model",
			"provider", prepared.provider, "protocol", prepared.protocol,
			"model", prepared.operation.Model, "call_type", prepared.callType,
			"dispatched", finalResult.ProviderDispatched, "headers_received", facts.headersReceived,
			"http_status", facts.httpStatus, "duration_ms", time.Since(modelStarted).Milliseconds(),
			"received_bytes", finalResult.Stream.ReceivedBytes, "event_count", finalResult.Stream.EventCount,
			"output_bytes", finalResult.Stream.OutputBytes, "output_code_points", finalResult.Stream.OutputCodePoints,
			"max_response_bytes", router.maxResponseBytes,
			"error_category", category,
			"parent_context_expired", ctx != nil && ctx.Err() != nil,
			"request_context_expired", requestContext != nil && requestContext.Err() != nil,
		}
		if prepared.searchMode != "" {
			attrs = append(attrs, "search_mode", prepared.searchMode)
		}
		if prepared.timeout > 0 {
			attrs = append(attrs, "request_timeout_ms", prepared.timeout.Milliseconds())
		}
		if rt, ok := router.client.Transport.(*safeRoundTripper); ok && rt.headerTimeout > 0 {
			attrs = append(attrs, "response_header_timeout_ms", rt.headerTimeout.Milliseconds())
		} else if transport, ok := router.client.Transport.(*http.Transport); ok && transport.ResponseHeaderTimeout > 0 {
			attrs = append(attrs, "response_header_timeout_ms", transport.ResponseHeaderTimeout.Milliseconds())
		}
		if h := headerMS.Load(); h >= 0 {
			attrs = append(attrs, "headers_ms", h)
		}
		if finalResult.Stream.TerminalState != "" {
			attrs = append(attrs, "terminal_state", finalResult.Stream.TerminalState)
		}
		if code != "" {
			attrs = append(attrs, "error_code", code)
		}
		if typeName != "" {
			attrs = append(attrs, "error_type", typeName)
		}
		if finalResult.Stream.TransportErrorClass != "" {
			attrs = append(attrs, "error_class", finalResult.Stream.TransportErrorClass, "error_phase", finalResult.Stream.TransportErrorPhase)
		}
		if facts.upstreamProvider != "" {
			attrs = append(attrs, "upstream_provider", facts.upstreamProvider)
		}
		if facts.providerRequestID != "" {
			attrs = append(attrs, "provider_request_id", facts.providerRequestID)
		}
		if facts.upstreamErrorCode != "" {
			attrs = append(attrs, "upstream_error_code", facts.upstreamErrorCode)
		}
		if facts.finishReason != "" {
			attrs = append(attrs, "finish_reason", facts.finishReason)
		}
		if facts.responseObserved {
			attrs = append(attrs,
				"final_text_present", facts.finalTextPresent,
				"final_text_bytes", facts.finalTextBytes,
				"reasoning_present", facts.reasoningPresent,
				"tool_call_count", facts.toolCallCount,
			)
		}
		emitOperationDiagnostic(ctx, router.logger, level, "provider operation observed", attrs...)
	}()
	requestFailure := func(code string, err error) (runtime.ProviderResult, error) {
		return runtime.ProviderResult{Stream: runtime.StreamDiagnostics{TransportErrorClass: "configuration", TransportErrorPhase: "request"}},
			&retry.ProviderError{Err: err, Code: code, Category: retry.CategoryOther}
	}
	body := prepared.body
	var searchResults string
	var err error
	if prepared.webSearch != nil {
		searchResults, err = prepared.webSearch.results(requestContext, router.webSearcher, router.logger)
		if err != nil {
			return runtime.ProviderResult{}, normalizeTransportError(ctx, requestContext, err)
		}
	}
	modelStarted = time.Now()
	if prepared.webSearch != nil {
		searchCall := prepared.webSearch.call
		searchCall.Messages = append(searchCall.Messages, runtime.Message{Role: "user", Content: mustJSONRaw(appendWebSearchContext("", searchResults))})
		_, protocol, path, payload, _, buildErr := buildPayload(prepared.webSearch.connection, searchCall)
		if buildErr != nil {
			return requestFailure("MODEL_REQUEST_BUILD", buildErr)
		}
		if protocol != prepared.protocol || path != prepared.operation.Endpoint.Path {
			return requestFailure("MODEL_REQUEST_ROUTE", errors.New("providers: web-search fallback changed provider routing"))
		}
		body, err = json.Marshal(payload)
		if err != nil {
			return requestFailure("MODEL_REQUEST_ENCODE", fmt.Errorf("providers: encode web-search request payload: %w", err))
		}
	}
	request, err := http.NewRequestWithContext(requestContext, http.MethodPost, prepared.url.String(), bytes.NewReader(body))
	if err != nil {
		return requestFailure("MODEL_REQUEST_BUILD", fmt.Errorf("providers: build request: %w", err))
	}
	request.Header = prepared.headers.Clone()
	var dispatched atomic.Bool
	request = request.WithContext(httptrace.WithClientTrace(request.Context(), &httptrace.ClientTrace{
		WroteHeaders:         func() { dispatched.Store(true) },
		GotFirstResponseByte: func() { headerMS.Store(time.Since(modelStarted).Milliseconds()) },
	}))
	modelStarted = time.Now()
	response, err := router.client.Do(request)
	if err != nil {
		phase := "request"
		if dispatched.Load() {
			phase = "response_headers"
		}
		var diagnostics runtime.StreamDiagnostics
		captureTransportFailure(&diagnostics, ctx, err, phase)
		return runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched.Load(), Stream: diagnostics}, normalizeTransportError(ctx, requestContext, err)
	}
	defer response.Body.Close()
	if match := cpaCorrelationSuffix.FindStringSubmatch(response.Header.Get("X-Cpa-Trace-Id")); match != nil {
		cpaID = strings.ToLower(match[1])
	}
	facts.headersReceived = true
	facts.httpStatus = response.StatusCode
	facts.providerRequestID = responseHeaderRequestID(response.Header, cpaID)
	if response.StatusCode >= 200 && response.StatusCode <= 299 && prepared.protocol == "openai.responses" && isEventStreamContentType(response.Header.Get("Content-Type")) {
		streamResponse, streamErr, streamDiagnostics := collectResponsesEventStreamReaderContextWithProgress(ctx, requestContext, response.Body, router.maxResponseBytes, operation.StreamProgress, false)
		return normalizeStreamResult(prepared, &facts, dispatched.Load(), streamResponse, streamErr, streamDiagnostics)
	}
	body, err = readBounded(response.Body, router.maxResponseBytes)
	nonStreamingDiagnostics := runtime.StreamDiagnostics{ReceivedBytes: int64(len(body)), TerminalState: "not_streaming"}
	var bodyFailure error
	if err != nil {
		if !errors.Is(err, errResponseTooLarge) {
			captureTransportFailure(&nonStreamingDiagnostics, ctx, err, "response_body")
		}
		bodyFailure = normalizeTransportError(ctx, requestContext, err)
		if errors.Is(bodyFailure, context.Canceled) || errors.Is(bodyFailure, context.DeadlineExceeded) {
			return runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched.Load(), Stream: nonStreamingDiagnostics}, bodyFailure
		}
		if errors.Is(err, errResponseTooLarge) {
			return runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched.Load(), Stream: nonStreamingDiagnostics}, &retry.ProviderError{Err: errors.New("provider response exceeded the size limit"), Code: "RESPONSE_TOO_LARGE", Category: retry.CategoryOther}
		}
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		decoded, _ := decodeJSONObject(body)
		facts.observeUpstream(decoded)
		result, failure := providerResultForFailure(prepared, decoded, dispatched.Load(), providerHTTPErrorAt(response, body, router.now()))
		result.Stream = nonStreamingDiagnostics
		return result, failure
	}
	if bodyFailure != nil {
		if prepared.protocol == "openai.responses" {
			if streamResponse, streamErr, streamDiag := collectResponsesEventStreamIfPresent(response.Header.Get("Content-Type"), body); streamResponse != nil || streamDiag.EventCount > 0 {
				if streamResponse != nil {
					partial, normalizeErr := normalizeDecodedResponse(prepared, streamResponse, &facts)
					partial.ProviderDispatched = dispatched.Load()
					partial.Stream = nonStreamingDiagnostics
					clearProviderOutput(&partial)
					if directiveErr := normalizeResponsesStreamReadError(err); directiveErr != nil {
						return partial, preferAccountingFailure(normalizeErr, directiveErr)
					}
					if streamErr != nil {
						return partial, preferAccountingFailure(normalizeErr, streamErr)
					}
					return partial, preferAccountingFailure(normalizeErr, unconfirmedStreamError{error: bodyFailure})
				}
				if directiveErr := normalizeResponsesStreamReadError(err); directiveErr != nil {
					return runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched.Load(), Stream: nonStreamingDiagnostics}, directiveErr
				}
				return runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched.Load(), Stream: nonStreamingDiagnostics}, unconfirmedStreamError{error: bodyFailure}
			}
			if streamErr := normalizeResponsesStreamReadError(err); streamErr != nil {
				return runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched.Load(), Stream: nonStreamingDiagnostics}, streamErr
			}
		}
		if decoded, _ := decodeJSONObject(body); decoded != nil {
			partial, normalizeErr := normalizeDecodedResponse(prepared, decoded, &facts)
			partial.ProviderDispatched = dispatched.Load()
			partial.Stream = nonStreamingDiagnostics
			clearProviderOutput(&partial)
			return partial, preferAccountingFailure(normalizeErr, bodyFailure)
		}
		return runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched.Load(), Stream: nonStreamingDiagnostics}, bodyFailure
	}
	if prepared.protocol == "openai.responses" && isEventStream(response.Header.Get("Content-Type"), body) {
		streamResponse, streamErr, diag := collectResponsesEventStreamReaderContextWithProgress(ctx, requestContext, bytes.NewReader(body), router.maxResponseBytes, nil, true)
		// readBounded has already consumed the whole body, including trailing SSE data.
		diag.ReceivedBytes = int64(len(body))
		if operation.StreamProgress != nil {
			operation.StreamProgress(diag)
		}
		return normalizeStreamResult(prepared, &facts, dispatched.Load(), streamResponse, streamErr, diag)
	}
	decoded, _ := decodeJSONObject(body)
	result, err := normalizeDecodedResponse(prepared, decoded, &facts)
	result.ProviderDispatched = dispatched.Load()
	nonStreamingDiagnostics.OutputBytes = outputByteCount(result.Output)
	nonStreamingDiagnostics.OutputCodePoints = outputCodePointCount(result.Output)
	result.Stream = nonStreamingDiagnostics
	if operation.StreamProgress != nil {
		operation.StreamProgress(nonStreamingDiagnostics)
	}
	if err != nil {
		clearNormalizationOutput(&result, err)
		return result, err
	}
	return result, nil
}

func normalizeStreamResult(prepared preparedRequest, facts *modelOperationFacts, dispatched bool, response map[string]any, streamErr error, diag runtime.StreamDiagnostics) (runtime.ProviderResult, error) {
	result := runtime.ProviderResult{Accounting: emptyProviderLedger()}
	var err error
	if response != nil {
		result, err = normalizeDecodedResponse(prepared, response, facts)
	}
	result.Stream, result.ProviderDispatched = diag, dispatched
	if streamErr != nil {
		clearProviderOutput(&result)
		return result, preferAccountingFailure(err, streamErr)
	}
	if err != nil {
		clearNormalizationOutput(&result, err)
	}
	return result, err
}

func providerResultForFailure(prepared preparedRequest, decoded map[string]any, dispatched bool, failure error) (runtime.ProviderResult, error) {
	result := runtime.ProviderResult{Accounting: emptyProviderLedger(), ProviderDispatched: dispatched}
	if decoded != nil {
		var err error
		result.Accounting, err = normalizeResponseAccounting(prepared, decoded)
		if err != nil {
			return result, preferAccountingFailure(accountingProviderError(err), failure)
		}
	}
	return result, failure
}

func preferAccountingFailure(accountingFailure, fallback error) error {
	if accountingFailure == nil {
		return fallback
	}
	var providerError *retry.ProviderError
	if !errors.As(accountingFailure, &providerError) || providerError.Code != "ACCOUNTING_INVALID" {
		return fallback
	}
	var fallbackProviderError *retry.ProviderError
	if !errors.As(fallback, &fallbackProviderError) {
		return accountingFailure
	}
	merged := *providerError
	if merged.Status == 0 {
		merged.Status = fallbackProviderError.Status
	}
	if merged.RetryAfter == 0 {
		merged.RetryAfter = fallbackProviderError.RetryAfter
	}
	if merged.ProviderRequestID == "" {
		merged.ProviderRequestID = fallbackProviderError.ProviderRequestID
	}
	if merged.Type == "" {
		merged.Type = fallbackProviderError.Type
	}
	return &merged
}

func providerResponseReadFailure() error {
	return &retry.ProviderError{Err: errors.New("provider response could not be read"), Code: "PROVIDER_RESPONSE_READ", Category: retry.CategoryNetwork}
}

// Completed responses can retain search evidence even when generation fails.
func clearNormalizationOutput(result *runtime.ProviderResult, failure error) {
	var providerError *retry.ProviderError
	if errors.As(failure, &providerError) && (providerError.Code == "STRUCTURED_PARSE" || providerError.Code == "empty_response") {
		result.Output = nil
		return
	}
	clearProviderOutput(result)
}

func clearProviderOutput(result *runtime.ProviderResult) {
	if result == nil {
		return
	}
	result.Output, result.Search, result.NativeResponse = nil, nil, nil
}

func collectResponsesEventStreamIfPresent(contentType string, body []byte) (map[string]any, error, runtime.StreamDiagnostics) {
	if !isEventStream(contentType, body) {
		return nil, nil, runtime.StreamDiagnostics{}
	}
	return collectResponsesEventStreamReaderContextWithProgress(context.Background(), context.Background(), bytes.NewReader(body), int64(len(body)), nil, true)
}

func hasIncludeValue(raw any, target string) bool {
	switch values := raw.(type) {
	case []string:
		for _, v := range values {
			if v == target {
				return true
			}
		}
	case []any:
		for _, v := range values {
			if s, ok := v.(string); ok && s == target {
				return true
			}
		}
	}
	return false
}

func classifyResolutionError(err error) (retry.Category, string) {
	if err == nil {
		return retry.CategoryOther, "DNS_ERROR"
	}
	var dnsError *net.DNSError
	if errors.As(err, &dnsError) {
		if dnsError.IsTemporary || dnsError.IsTimeout {
			return retry.CategoryNetwork, "DNS_TRANSIENT"
		}
		return retry.CategoryOther, "DNS_PERMANENT"
	}
	return retry.CategoryOther, "DNS_ERROR"
}

// normalizeTransportError assigns transport facts at the shared HTTP boundary.
// parent is the logical caller/attempt context; local is the narrower request
// context. A local deadline must not unwrap as context.DeadlineExceeded because
// retry.Classify treats that value as the terminal caller deadline.
func normalizeTransportError(parent, local context.Context, err error) error {
	if parent == nil {
		parent = context.Background()
	}
	if local == nil {
		local = parent
	}
	if contextErr := parent.Err(); contextErr != nil {
		return contextErr
	}
	if err == nil {
		if localErr := local.Err(); localErr != nil {
			return &retry.ProviderError{Err: errors.New("provider request timed out"), Code: "ETIMEDOUT", Category: retry.CategoryNetwork}
		}
		return nil
	}
	// Preserve typed boundary facts even when a narrower request context was
	// canceled concurrently. The original parent above still owns logical-call
	// cancellation and deadline precedence.
	var policyErr *endpointPolicyError
	if errors.As(err, &policyErr) {
		return &retry.ProviderError{Err: errors.New("provider endpoint policy rejected the request"), Code: "ENDPOINT_POLICY", Category: retry.CategoryOther}
	}
	var resolutionErr *endpointResolutionError
	if errors.As(err, &resolutionErr) {
		category, code := classifyResolutionError(resolutionErr)
		return &retry.ProviderError{Err: errors.New("provider endpoint resolution failed"), Code: code, Category: category}
	}
	if permanentTransportError(err) {
		return &retry.ProviderError{Err: errors.New("provider TLS or transport configuration failed"), Code: "TLS_OR_TRANSPORT_CONFIGURATION", Category: retry.CategoryOther}
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return &retry.ProviderError{Err: errors.New("provider network request timed out"), Code: "ETIMEDOUT", Category: retry.CategoryNetwork}
	}
	var providerErr *retry.ProviderError
	if errors.As(err, &providerErr) {
		return err
	}
	if localErr := local.Err(); localErr != nil {
		return &retry.ProviderError{Err: errors.New("provider request timed out"), Code: "ETIMEDOUT", Category: retry.CategoryNetwork}
	}
	return &retry.ProviderError{Err: errors.New("provider network request failed"), Code: "NETWORK_ERROR", Category: retry.CategoryNetwork}
}

func requestTimeout(options map[string]any) (time.Duration, error) {
	value, ok := options["timeout"]
	if !ok || value == nil {
		return 0, nil
	}
	var milliseconds float64
	switch typed := value.(type) {
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, nil
		}
		milliseconds = parsed
	default:
		parsed, numeric := numericValue(typed)
		if !numeric {
			return 0, nil
		}
		milliseconds, _ = parsed.(float64)
	}
	if math.IsNaN(milliseconds) || math.IsInf(milliseconds, 0) || milliseconds <= 0 {
		return 0, nil
	}
	if milliseconds > float64(math.MaxInt64)/float64(time.Millisecond) {
		return 0, errors.New("providers: request timeout exceeds the supported duration")
	}
	return time.Duration(milliseconds * float64(time.Millisecond)), nil
}

func isEventStream(contentType string, body []byte) bool {
	if isEventStreamContentType(contentType) {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	return bytes.HasPrefix(trimmed, []byte("data:")) || bytes.HasPrefix(trimmed, []byte("event:"))
}

// unconfirmedStreamError preserves the underlying ProviderError classification
// while marking a stream interrupted after provider events as unconfirmed so
// core retry loops cannot silently replay ambiguous inference.
type unconfirmedStreamError struct{ error }

func (e unconfirmedStreamError) Unwrap() error              { return e.error }
func (e unconfirmedStreamError) InferenceUnconfirmed() bool { return true }

func isEventStreamContentType(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "text/event-stream")
}

// collectResponsesEventStreamReader consumes an upstream stream incrementally.
// A valid terminal response is sufficient for success; the provider need not
// close its socket. Deltas are measurements only and never become output.
// collectResponsesEventStreamReader is retained as a small context-free helper
// for protocol tests. Production execution uses the contextual variant below so
// parent cancellation/deadlines keep their authoritative classification.
func collectResponsesEventStreamReader(reader io.Reader, maximum int64) (map[string]any, error, runtime.StreamDiagnostics) {
	return collectResponsesEventStreamReaderContext(context.Background(), context.Background(), reader, maximum)
}

func collectResponsesEventStreamReaderContext(parent, local context.Context, reader io.Reader, maximum int64) (map[string]any, error, runtime.StreamDiagnostics) {
	return collectResponsesEventStreamReaderContextWithProgress(parent, local, reader, maximum, nil, false)
}

func collectResponsesEventStreamReaderContextWithProgress(parent, local context.Context, reader io.Reader, maximum int64, progress func(runtime.StreamDiagnostics), bufferedBody bool) (map[string]any, error, runtime.StreamDiagnostics) {
	if parent == nil {
		parent = context.Background()
	}
	if local == nil {
		local = parent
	}
	if maximum <= 0 {
		maximum = defaultMaxResponseBytes
	}
	var terminal map[string]any
	var observed map[string]any
	diagnostics := runtime.StreamDiagnostics{TerminalState: "awaiting_terminal"}
	started := time.Now()
	buffered := bufio.NewReaderSize(reader, 32<<10)
	var block []byte
	publish := func() {
		if progress != nil {
			progress(diagnostics)
		}
	}
	process := func(raw []byte) (bool, error) {
		if len(raw) == 0 {
			return false, nil
		}
		dataLines := make([]string, 0, 1)
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			if strings.HasPrefix(line, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		data := strings.Join(dataLines, "\n")
		if data == "" || data == "[DONE]" {
			// SSE comments/heartbeats and the protocol sentinel are not parsed
			// model events. They must not make a stalled stream look active.
			return false, nil
		}
		diagnostics.EventCount++
		now := time.Now().UTC()
		// A buffered body provides counts and terminal state but no event arrival times.
		if !bufferedBody {
			if diagnostics.LastEventAt == nil {
				first := maxDurationMilliseconds(now.Sub(started), 0)
				diagnostics.FirstEventMs = &first
			}
			diagnostics.LastEventAt = &now
		}
		event, decodeErr := decodeJSONObject([]byte(data))
		if decodeErr != nil {
			return false, &retry.ProviderError{Err: errors.New("provider returned a malformed event stream"), Code: "MALFORMED_STREAM", Category: retry.CategoryOther}
		}
		switch stringValue(event["type"]) {
		case "response.output_text.delta":
			delta := stringValue(event["delta"])
			diagnostics.OutputBytes += int64(len([]byte(delta)))
			diagnostics.OutputCodePoints += int64(len([]rune(delta)))
			if !bufferedBody && delta != "" {
				if diagnostics.FirstOutputMs == nil {
					first := maxDurationMilliseconds(now.Sub(started), 0)
					diagnostics.FirstOutputMs = &first
				}
				diagnostics.LastOutputAt = &now
			}
		case "response.output_text.done":
		case "response.completed":
			responseValue, present := event["response"]
			response, ok := responseValue.(map[string]any)
			if !present || !ok || len(response) == 0 {
				return false, &retry.ProviderError{Err: errors.New("provider completed event has no response object"), Code: "COMPLETION_MALFORMED", Category: retry.CategoryOther}
			}
			terminal = cloneMap(response)
			observed = terminal
			if _, present := terminal["status"]; !present {
				terminal["status"] = "completed"
			}
			diagnostics.TerminalState = "completed"
			publish()
			return !bufferedBody, nil
		case "response.incomplete":
			if response := objectValue(event["response"]); len(response) > 0 {
				observed = cloneMap(response)
			}
			diagnostics.TerminalState = "incomplete"
			publish()
			return true, validateCompletion("openai.responses", observedOrStatus(observed, "incomplete"))
		case "response.failed", "error":
			if response := objectValue(event["response"]); len(response) > 0 {
				observed = cloneMap(response)
			}
			diagnostics.TerminalState = "failed"
			publish()
			streamErr := normalizeResponsesStreamError(event)
			if cls := retry.Classify(streamErr, retry.DefaultPolicy()); (diagnostics.EventCount > 1 || diagnostics.OutputBytes > 0) && cls.Retryable && cls.Category != retry.CategoryProvider {
				streamErr = unconfirmedStreamError{error: streamErr}
			}
			return true, streamErr
		}
		publish()
		return false, nil
	}
	for {
		if contextErr := parent.Err(); contextErr != nil {
			diagnostics.TerminalState = "missing"
			captureTransportFailure(&diagnostics, parent, contextErr, "response_stream")
			publish()
			return observed, contextErr, diagnostics
		}
		line, readErr := buffered.ReadSlice('\n')
		// ReadSlice may return ErrBufferFull for a long line. Process the
		// partial line only after checking the cumulative hard byte bound; the
		// pending event can never exceed that bound in memory.
		diagnostics.ReceivedBytes += int64(len(line))
		if diagnostics.ReceivedBytes > maximum {
			diagnostics.ReceivedBytes = maximum
			diagnostics.TerminalState = "missing"
			publish()
			return observed, &retry.ProviderError{Err: errors.New("provider response exceeded the size limit"), Code: "RESPONSE_TOO_LARGE", Category: retry.CategoryOther}, diagnostics
		}
		block = append(block, []byte(line)...)
		trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r"))
		if trimmed == "" || errors.Is(readErr, io.EOF) {
			stop, processErr := process(block)
			block = block[:0]
			if processErr != nil {
				if diagnostics.TerminalState != "incomplete" {
					diagnostics.TerminalState = "failed"
				}
				publish()
				return observed, processErr, diagnostics
			}
			if stop {
				return terminalOrObserved(terminal, observed), nil, diagnostics
			}
		}
		if readErr != nil && !errors.Is(readErr, bufio.ErrBufferFull) {
			if errors.Is(readErr, io.EOF) {
				if terminal != nil {
					return terminal, nil, diagnostics
				}
				diagnostics.TerminalState = "missing"
				captureTransportFailure(&diagnostics, parent, readErr, "response_stream")
				publish()
				var streamErr error = &retry.ProviderError{Err: errors.New("provider response stream ended before completion"), Code: "STREAM_TERMINAL_REQUIRED", Category: retry.CategoryNetwork}
				if diagnostics.EventCount > 0 {
					streamErr = unconfirmedStreamError{error: streamErr}
				}
				return observed, streamErr, diagnostics
			}
			diagnostics.TerminalState = "missing"
			captureTransportFailure(&diagnostics, parent, readErr, "response_stream")
			publish()
			if parentErr := parent.Err(); parentErr != nil {
				return observed, parentErr, diagnostics
			}
			if localErr := local.Err(); localErr != nil {
				err := normalizeTransportError(parent, local, localErr)
				if diagnostics.EventCount > 0 {
					err = unconfirmedStreamError{error: err}
				}
				return observed, err, diagnostics
			}
			if directiveErr := normalizeResponsesStreamReadError(readErr); directiveErr != nil {
				return observed, directiveErr, diagnostics
			}
			transportErr := normalizeTransportError(parent, local, readErr)
			if diagnostics.EventCount > 0 {
				transportErr = unconfirmedStreamError{error: transportErr}
			}
			return observed, transportErr, diagnostics
		}
	}
}

func terminalOrObserved(terminal, observed map[string]any) map[string]any {
	if terminal != nil {
		return terminal
	}
	return observed
}

func collectResponsesEventStream(body []byte) (map[string]any, error) {
	response, err, _ := collectResponsesEventStreamReaderContextWithProgress(context.Background(), context.Background(), bytes.NewReader(body), int64(len(body)), nil, true)
	return response, err
}

func observedOrStatus(observed map[string]any, status string) map[string]any {
	if observed == nil {
		observed = make(map[string]any)
	}
	if _, present := observed["status"]; !present {
		observed["status"] = status
	}
	return observed
}

func normalizeResponsesStreamError(event map[string]any) error {
	source := objectValue(event["error"])
	if len(source) == 0 {
		if response := objectValue(event["response"]); len(response) > 0 {
			source = objectValue(response["error"])
		}
	}
	if len(source) == 0 {
		source = event
	}
	message := strings.TrimSpace(firstString(source, event, "message"))
	if message == "" {
		message = strings.TrimSpace(stringValue(source["code"]))
	}
	if message == "" {
		message = strings.TrimSpace(stringValue(source["type"]))
	}
	if message == "" {
		message = "OpenAI Responses API stream failed."
	}
	status := firstStatus(source, event)
	code := boundedCode(stringValue(source["code"]))
	typeName := boundedCode(stringValue(source["type"]))
	requestID := ""
	requestIDMatch := responsesRequestIDPattern.FindStringSubmatch(message)
	hasStructuredEvidence := status != 0 || code != "" || typeName != ""
	if !hasStructuredEvidence && responsesRetryDirectivePattern.MatchString(message) && len(requestIDMatch) == 2 {
		code = "provider_retry"
		requestID = requestIDMatch[1]
	}
	category := retry.Category("")
	if status == 0 {
		switch strings.ToLower(code) {
		case "rate_limit_exceeded", "rate_limit":
			category = retry.CategoryRateLimit
		case "server_error", "server_is_overloaded", "service_unavailable":
			category = retry.CategoryServer
		case "provider_retry":
			category = retry.CategoryProvider
		case "refusal", "content_filter":
			category = retry.CategoryRefusal
		}
	}
	return &retry.ProviderError{
		Err: errors.New("provider Responses stream failed"), Code: code, Type: typeName, ProviderRequestID: requestID, Status: status, Category: category,
	}
}

func normalizeResponsesStreamReadError(err error) error {
	for current := err; current != nil; current = errors.Unwrap(current) {
		message := strings.TrimSpace(current.Error())
		if responsesRetryDirectivePattern.MatchString(message) && responsesRequestIDPattern.MatchString(message) {
			return normalizeResponsesStreamError(map[string]any{"message": message})
		}
	}
	return nil
}

func firstString(primary, fallback map[string]any, key string) string {
	if value := stringValue(primary[key]); value != "" {
		return value
	}
	return stringValue(fallback[key])
}

func firstStatus(primary, fallback map[string]any) int {
	for _, object := range []map[string]any{primary, fallback} {
		value := object["status"]
		switch typed := value.(type) {
		case json.Number:
			if parsed, err := strconv.Atoi(typed.String()); err == nil && parsed > 0 {
				return parsed
			}
		case float64:
			if typed > 0 && typed == math.Trunc(typed) {
				return int(typed)
			}
		case int:
			if typed > 0 {
				return typed
			}
		case string:
			if parsed, err := strconv.Atoi(strings.TrimSpace(typed)); err == nil && parsed > 0 {
				return parsed
			}
		}
	}
	return 0
}

func validateConnection(connection runtime.Connection, call runtime.Call) error {
	if strings.TrimSpace(connection.ID) == "" || strings.TrimSpace(call.ModelID) == "" {
		return errors.New("providers: connection ID and model ID are required")
	}
	if strings.TrimSpace(connection.BaseURL) == "" {
		return &runtime.ConfigurationError{Err: errors.New("providers: connection base URL is required")}
	}
	switch connection.APIInferenceType {
	case "responses", "chat-completions", "gemini-generate-content", "anthropic-messages":
	default:
		return &runtime.ConfigurationError{Err: fmt.Errorf("providers: unsupported API inference type %q", connection.APIInferenceType)}
	}
	if call.CallType != "text" && call.CallType != "structured" {
		return fmt.Errorf("providers: unsupported call type %q", call.CallType)
	}
	if call.CallType == "structured" {
		if len(call.Schema) == 0 {
			return errors.New("providers: structured call schema is required")
		}
	}
	if len(call.Messages) == 0 {
		return errors.New("providers: at least one message is required")
	}
	for index, message := range call.Messages {
		switch message.Role {
		case "system", "developer", "user", "assistant", "tool":
		default:
			return fmt.Errorf("providers: message %d has unsupported role %q", index, message.Role)
		}
		if len(message.Content) > 0 && !json.Valid(message.Content) {
			return fmt.Errorf("providers: message %d content is invalid JSON", index)
		}
		if message.Role == "tool" && strings.TrimSpace(message.ToolCallID) == "" {
			return fmt.Errorf("providers: tool message %d is missing tool_call_id", index)
		}
		if message.Role != "assistant" && len(message.ToolCalls) > 0 {
			return fmt.Errorf("providers: tool calls are only valid on assistant messages (message %d)", index)
		}
		if (connection.APIInferenceType == "gemini-generate-content" || connection.APIInferenceType == "anthropic-messages") && (message.Role == "tool" || len(message.ToolCalls) > 0) {
			return fmt.Errorf("providers: tool exchanges are unsupported by protocol %q", connection.APIInferenceType)
		}
	}
	return nil
}

func endpointURL(baseURL, inferenceType, operationPath string) (string, *url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return "", nil, fmt.Errorf("providers: parse base URL: %w", err)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return "", nil, errors.New("providers: base URL cannot contain userinfo, query, or fragment")
	}
	if strings.ToLower(parsed.Scheme) != "https" || parsed.Opaque != "" {
		return "", nil, errors.New("providers: base URL must use HTTPS")
	}
	host, err := normalizeHost(parsed.Hostname())
	if err != nil {
		return "", nil, fmt.Errorf("providers: invalid base URL host: %w", err)
	}
	port := parsed.Port()
	if port == "443" {
		port = ""
	}
	if address, addressErr := netip.ParseAddr(host); addressErr == nil && address.Is6() {
		host = "[" + host + "]"
	}
	parsed.Scheme = "https"
	parsed.Host = host
	if port != "" {
		parsed.Host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	if inferenceType == "gemini-generate-content" && strings.HasSuffix(basePath, "/v1beta") {
		basePath = strings.TrimSuffix(basePath, "/v1beta")
	}
	parsed.RawPath = ""
	parsed.Path = basePath
	identity := strings.TrimRight(parsed.String(), "/")
	parsed.Path = strings.TrimRight(basePath, "/") + operationPath
	return identity, parsed, nil
}

func providerHeaders(inferenceType string, credential runtime.Credential) (http.Header, error) {
	headers := make(http.Header, len(credential.Headers)+4)
	for name, value := range credential.Headers {
		headers.Set(name, value)
	}
	headers = sanitizeHeaders(headers)
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "application/json")
	key := strings.TrimSpace(credential.APIKey)
	if key == "" {
		return nil, errors.New("providers: API credential is empty")
	}
	switch inferenceType {
	case "gemini-generate-content":
		headers.Set("X-Goog-Api-Key", key)
	case "anthropic-messages":
		headers.Set("X-Api-Key", key)
		headers.Set("Anthropic-Version", defaultAnthropicVersion)
	default:
		headers.Set("Authorization", "Bearer "+key)
	}
	return headers, nil
}

func responseKind(callType string) string {
	if callType == "structured" {
		return "structured-output"
	}
	return "text"
}

func readBounded(reader io.Reader, maximum int64) ([]byte, error) {
	limited := io.LimitReader(reader, maximum+1)
	body, err := io.ReadAll(limited)
	if int64(len(body)) > maximum {
		return body, errResponseTooLarge
	}
	if err != nil {
		return body, providerResponseReadError{err: err}
	}
	return body, nil
}

func outputByteCount(output any) int64 {
	if output == nil {
		return 0
	}
	if text, ok := output.(string); ok {
		return int64(len([]byte(text)))
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		return 0
	}
	return int64(len(encoded))
}

func maxDurationMilliseconds(value time.Duration, floor int64) int64 {
	milliseconds := value.Milliseconds()
	if milliseconds < floor {
		return floor
	}
	return milliseconds
}

func outputCodePointCount(output any) int64 {
	if output == nil {
		return 0
	}
	if text, ok := output.(string); ok {
		return int64(len([]rune(text)))
	}
	return outputByteCount(output)
}

func permanentTransportError(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var certificate x509.CertificateInvalidError
	var recordHeader tls.RecordHeaderError
	var alert tls.AlertError
	return errors.As(err, &unknownAuthority) || errors.As(err, &hostname) || errors.As(err, &certificate) || errors.As(err, &recordHeader) || errors.As(err, &alert)
}

type providerResponseReadError struct {
	err error
}

func (err providerResponseReadError) Error() string {
	return "provider response could not be read"
}

func (err providerResponseReadError) Unwrap() error {
	return err.err
}

func providerHTTPError(response *http.Response, body []byte) error {
	return providerHTTPErrorAt(response, body, time.Now())
}

func providerHTTPErrorAt(response *http.Response, body []byte, now time.Time) error {
	code, typeName := providerErrorFields(body)
	message := fmt.Sprintf("provider returned HTTP %d", response.StatusCode)
	if code != "" {
		message += " (" + code + ")"
	} else if typeName != "" {
		message += " (" + typeName + ")"
	}
	return &retry.ProviderError{
		Err: errors.New(message), Code: code, Type: typeName, Status: response.StatusCode,
		RetryAfter: parseRetryAfter(response.Header.Get("Retry-After"), now),
	}
}

func providerErrorFields(body []byte) (string, string) {
	var payload map[string]any
	if json.Unmarshal(body, &payload) != nil {
		return "", ""
	}
	if nested, ok := payload["error"].(map[string]any); ok {
		code := boundedCode(stringValue(nested["code"]))
		typeName := boundedCode(stringValue(nested["type"]))
		if code == "" {
			code = boundedCode(stringValue(nested["status"]))
		}
		return code, typeName
	}
	code := boundedCode(stringValue(payload["code"]))
	typeName := boundedCode(stringValue(payload["type"]))
	if code == "" {
		code = boundedCode(stringValue(payload["status"]))
	}
	return code, typeName
}

func boundedCode(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 80 {
		value = value[:80]
	}
	for _, character := range value {
		if !(character == '_' || character == '-' || character == '.' || character >= '0' && character <= '9' || character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z') {
			return "provider_error"
		}
	}
	return value
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if strings.Trim(value, "0123456789") == "" {
		seconds, err := strconv.ParseUint(value, 10, 64)
		if err != nil || seconds > uint64(time.Duration(1<<63-1)/time.Second) {
			return time.Duration(1<<63 - 1)
		}
		return time.Duration(seconds) * time.Second
	}
	if timestamp, err := http.ParseTime(value); err == nil && timestamp.After(now) {
		return ceilDurationMillisecond(timestamp.Sub(now))
	}
	return 0
}

func ceilDurationMillisecond(value time.Duration) time.Duration {
	if value <= 0 {
		return 0
	}
	maximum := time.Duration(1<<63 - 1)
	milliseconds := value / time.Millisecond
	if value%time.Millisecond != 0 {
		if milliseconds == maximum/time.Millisecond {
			return maximum
		}
		milliseconds++
	}
	return milliseconds * time.Millisecond
}
