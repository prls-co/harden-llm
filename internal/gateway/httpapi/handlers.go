package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/stateful"
)

func (api *API) models(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	for key := range query {
		if key != "upstream" || len(query[key]) != 1 {
			writeError(writer, http.StatusBadRequest, "invalid_request_error", "unsupported_query", "Only one upstream query parameter is supported.", key)
			return
		}
	}
	ctx, cancel := context.WithTimeout(request.Context(), api.executionTimeout(0))
	defer cancel()
	models, err := scopeFromContext(ctx).client.Models(ctx, query.Get("upstream"))
	if err != nil {
		api.writeCallError(writer, err, hardenllm.Result{}, false)
		return
	}
	data := make([]map[string]any, 0, len(models))
	for _, model := range models {
		entry := map[string]any{"id": model.ID, "object": "model", "created": int64(0), "owned_by": model.OwnedBy}
		if model.Label != "" {
			entry["name"] = model.Label
		}
		data = append(data, entry)
	}
	writeJSON(writer, http.StatusOK, map[string]any{"object": "list", "data": data}, maximumResponseBytes)
}

func (api *API) chatCompletions(writer http.ResponseWriter, request *http.Request) {
	var input chatRequest
	if !api.decodeRequest(writer, request, &input) {
		return
	}
	if input.N != nil && *input.N != 1 {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "unsupported_value", "Only n=1 is supported.", "n")
		return
	}
	if strings.TrimSpace(input.Model) == "" {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "invalid_request", "model is required.", "model")
		return
	}
	if input.MaxTokens != nil && input.MaxCompletionTokens != nil {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "conflicting_fields", "max_tokens and max_completion_tokens cannot both be set.", "max_tokens")
		return
	}
	if !validatePositiveInt(writer, "max_tokens", input.MaxTokens) ||
		!validatePositiveInt(writer, "max_completion_tokens", input.MaxCompletionTokens) ||
		!validateNumberRange(writer, "temperature", input.Temperature, 0, 2) ||
		!validateNumberRange(writer, "top_p", input.TopP, 0, 1) ||
		!validateNumberRange(writer, "frequency_penalty", input.FrequencyPenalty, -2, 2) ||
		!validateNumberRange(writer, "presence_penalty", input.PresencePenalty, -2, 2) {
		return
	}
	messages, err := validateTextMessages(input.Messages)
	if err != nil {
		writeRequestError(writer, err, "messages")
		return
	}
	tools, _, err := decodeTools(input.Tools, false)
	if err != nil {
		writeRequestError(writer, err, "tools")
		return
	}
	if input.WebSearchOptions != nil && len(tools) > 0 {
		writeRequestError(writer, errors.New("web search cannot be combined with function tools"), "web_search_options")
		return
	}
	choice, err := decodeToolChoice(input.ToolChoice, false, false)
	if err != nil {
		writeRequestError(writer, err, "tool_choice")
		return
	}
	var webSearchTool json.RawMessage
	if search := input.WebSearchOptions; search != nil {
		tool := map[string]any{"type": "web_search"}
		if search.SearchContextSize != "" {
			tool["search_context_size"] = search.SearchContextSize
		}
		if search.UserLocation != nil {
			location := map[string]any{"type": search.UserLocation.Type}
			if a := search.UserLocation.Approximate; a != nil {
				if a.Country != "" {
					location["country"] = a.Country
				}
				if a.Region != "" {
					location["region"] = a.Region
				}
				if a.City != "" {
					location["city"] = a.City
				}
				if a.Timezone != "" {
					location["timezone"] = a.Timezone
				}
			}
			tool["user_location"] = location
		}
		webSearchTool, _ = json.Marshal(tool)
		choice = hardenllm.ToolChoice{Mode: "required"}
	}
	callType, schema, err := chatOutputContract(input.ResponseFormat)
	if err != nil {
		writeRequestError(writer, err, "response_format")
		return
	}
	connection, cache, timeout, recovery, diagnostics, err := parseHarden(input.Harden, api.maxTimeout())
	if err != nil {
		writeRequestError(writer, err, "harden")
		return
	}
	if input.Logprobs != nil && *input.Logprobs {
		writeRequestError(writer, errors.New("token probabilities cannot be returned"), "logprobs")
		return
	}
	if len(input.TopLogprobs) > 0 {
		writeRequestError(writer, errors.New("token probabilities cannot be returned"), "top_logprobs")
		return
	}
	if len(input.Stop) > 0 {
		if _, err := decodeStopSequences(input.Stop); err != nil {
			writeRequestError(writer, err, "stop")
			return
		}
	}
	if !validateFunctionTools(writer, tools, callType) {
		return
	}
	if err := extendWriteDeadline(writer, api.executionTimeout(timeout)); err != nil {
		writeError(writer, http.StatusServiceUnavailable, "server_error", "unavailable", "Unable to set the response deadline.", nil)
		return
	}
	ctx, tracked, cancel, ok := api.beginTrackedCall(writer, request, timeout)
	if !ok {
		return
	}
	defer cancel()
	defer tracked.close()
	result, callErr := api.execute(ctx, connection, cache, timeout, recovery, hardenllm.Request{
		ModelID: input.Model, Messages: messages, CallType: callType, Schema: schema, Tools: tools,
		ToolChoice: choice, ReasoningEffort: hardenllm.ReasoningEffort(input.ReasoningEffort), WebSearch: input.WebSearchOptions != nil, WebSearchTool: webSearchTool,
		ProviderOptions: input.options, OptionProtocol: "chat-completions",
	})
	tracked.observeResult(result)
	if callErr != nil {
		tracked.fail(callErr, result)
		api.writeCallError(writer, callErr, result, diagnostics)
		return
	}
	includeUsage := !input.Stream || input.StreamOptions != nil && input.StreamOptions.IncludeUsage
	response, err := chatResponse(input.Model, result, result.ResponseCreatedAt, includeUsage, diagnostics)
	if err != nil {
		if tracked != nil {
			tracked.session.Finish("failed", "response_projection_error", true)
		}
		writeRequestError(writer, err, "response")
		return
	}
	var body any = response
	if response.native != nil {
		body = response.native
	}
	writeCacheStatus(writer, result)
	if input.Stream {
		if err := validateResponseSize(body); err != nil {
			if tracked != nil {
				tracked.session.Finish("failed", "response_projection_error", true)
			}
			writeRequestError(writer, err, "response")
			return
		}
		tracked.project(body)
		api.streamChat(writer, request, response, includeUsage)
		return
	}
	tracked.project(body)
	writeJSON(writer, http.StatusOK, body, maximumResponseBytes)
}

func (api *API) responses(writer http.ResponseWriter, request *http.Request) {
	var input responsesRequest
	if !api.decodeRequest(writer, request, &input) {
		return
	}
	prepared, ok := prepareResponses(writer, input, api.maxTimeout())
	if !ok {
		return
	}
	if err := extendWriteDeadline(writer, api.executionTimeout(prepared.Timeout)); err != nil {
		writeError(writer, http.StatusServiceUnavailable, "server_error", "unavailable", "Unable to set the response deadline.", nil)
		return
	}
	diagnostics := prepared.Diagnostics
	ctx, tracked, cancel, ok := api.beginTrackedCall(writer, request, prepared.Timeout)
	if !ok {
		return
	}
	defer cancel()
	defer tracked.close()
	result, callErr := api.execute(ctx, prepared.Connection, prepared.Cache, prepared.Timeout, prepared.Recovery, prepared.Request)
	tracked.observeResult(result)
	if callErr != nil {
		tracked.fail(callErr, result)
		api.writeCallError(writer, callErr, result, diagnostics)
		return
	}
	parallelToolCalls := true
	if input.ParallelToolCalls != nil {
		parallelToolCalls = *input.ParallelToolCalls
	}
	response, err := responsesResponse(input.Model, result, result.ResponseCreatedAt, diagnostics, parallelToolCalls, prepared.IncludeSearchSources, prepared.IncludeSearchResults)
	if err != nil {
		if tracked != nil {
			tracked.session.Finish("failed", "response_projection_error", true)
		}
		writeRequestError(writer, err, "response")
		return
	}
	writeCacheStatus(writer, result)
	if input.Stream {
		if err := validateResponseSize(response); err != nil {
			if tracked != nil {
				tracked.session.Finish("failed", "response_projection_error", true)
			}
			writeRequestError(writer, err, "response")
			return
		}
		tracked.project(response)
		api.streamResponses(writer, request, response)
		return
	}
	tracked.project(response)
	writeJSON(writer, http.StatusOK, response, maximumResponseBytes)
}

func writeCacheStatus(writer http.ResponseWriter, result hardenllm.Result) {
	if result.Cache.Served {
		writer.Header().Set("Cache-Status", "harden-llm; hit")
	}
}

type preparedResponses struct {
	Request              hardenllm.Request
	Connection           string
	Cache                hardenllm.CacheMode
	Timeout              int64
	Recovery             hardenllm.RecoveryPolicy
	Diagnostics          bool
	IncludeSearchSources bool
	IncludeSearchResults bool
}

func prepareResponses(writer http.ResponseWriter, input responsesRequest, maxDuration ...time.Duration) (preparedResponses, bool) {
	limit := MaximumRunDuration
	if len(maxDuration) > 0 && maxDuration[0] > 0 {
		limit = maxDuration[0]
	}
	if input.PreviousResponseID != "" || input.Background != nil && *input.Background {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "unsupported_field", "Server-side response state is not supported by this stateless API.", "previous_response_id")
		return preparedResponses{}, false
	}
	normalizedInclude, badInclude, validInclude := hardenllm.NormalizeWebSearchInclude(input.Include)
	if !validInclude {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "unsupported_value", "Unsupported include value: "+badInclude, "include")
		return preparedResponses{}, false
	}
	var includeSources, includeResults bool
	for _, item := range normalizedInclude {
		if item == hardenllm.WebSearchIncludeActionSources {
			includeSources = true
		} else if item == hardenllm.WebSearchIncludeResults {
			includeResults = true
		}
	}

	if strings.TrimSpace(input.Model) == "" {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "invalid_request", "model is required.", "model")
		return preparedResponses{}, false
	}
	if input.N != nil && *input.N != 1 {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "unsupported_value", "Only n=1 is supported.", "n")
		return preparedResponses{}, false
	}
	if !validatePositiveInt(writer, "max_output_tokens", input.MaxOutputTokens) ||
		!validateNumberRange(writer, "temperature", input.Temperature, 0, 2) ||
		!validateNumberRange(writer, "top_p", input.TopP, 0, 1) {
		return preparedResponses{}, false
	}
	if input.Truncation != "" && input.Truncation != "auto" && input.Truncation != "disabled" {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "unsupported_value", "truncation must be auto or disabled.", "truncation")
		return preparedResponses{}, false
	}
	messages, err := decodeResponsesInput(input.Input, input.Instructions)
	if err != nil {
		writeRequestError(writer, err, "input")
		return preparedResponses{}, false
	}
	tools, webSearchTool, err := decodeTools(input.Tools, true)
	webSearch := len(webSearchTool) > 0
	if err != nil {
		writeRequestError(writer, err, "tools")
		return preparedResponses{}, false
	}
	choice, err := decodeToolChoice(input.ToolChoice, true, webSearch)
	if err != nil {
		writeRequestError(writer, err, "tool_choice")
		return preparedResponses{}, false
	}
	protocol := ""
	if input.ordinary {
		protocol = "responses"
	}
	format, ok := input.consumeMember(writer, "text", "format", input.Text)
	if !ok {
		return preparedResponses{}, false
	}
	callType, schema, err := responsesOutputContract(format)
	if err != nil {
		writeRequestError(writer, err, "text")
		return preparedResponses{}, false
	}
	connection, cache, timeout, recovery, diagnostics, err := parseHarden(input.Harden, limit)
	if err != nil {
		writeRequestError(writer, err, "harden")
		return preparedResponses{}, false
	}
	if webSearch && len(tools) > 0 {
		writeRequestError(writer, errors.New("web search cannot be combined with function tools"), "tools")
		return preparedResponses{}, false
	}
	if !validateFunctionTools(writer, tools, callType) {
		return preparedResponses{}, false
	}
	if input.ServiceTier != "" && input.ServiceTier != "default" {
		writeError(writer, http.StatusBadRequest, "invalid_request_error", "unsupported_value", "Only service_tier=default is supported.", "service_tier")
		return preparedResponses{}, false
	}
	effort, ok := input.consumeMember(writer, "reasoning", "effort", input.Reasoning)
	if !ok {
		return preparedResponses{}, false
	}
	var reasoningEffort string
	if len(effort) > 0 && (json.Unmarshal(effort, &reasoningEffort) != nil || reasoningEffort == "") {
		writeRequestError(writer, errors.New("reasoning requires a supported effort"), "reasoning")
		return preparedResponses{}, false
	}
	return preparedResponses{Request: hardenllm.Request{
		ModelID: input.Model, Messages: messages, CallType: callType, Schema: schema, Tools: tools,
		ToolChoice: choice, ReasoningEffort: hardenllm.ReasoningEffort(reasoningEffort), WebSearch: webSearch, WebSearchTool: webSearchTool,
		WebSearchInclude: normalizedInclude, ProviderOptions: input.options, OptionProtocol: protocol,
	}, Connection: connection, Cache: cache, Timeout: timeout, Recovery: recovery, Diagnostics: diagnostics, IncludeSearchSources: includeSources, IncludeSearchResults: includeResults}, true
}

func validateFunctionTools(w http.ResponseWriter, tools []hardenllm.FunctionTool, callType hardenllm.CallType) bool {
	if len(tools) > 0 && callType == hardenllm.CallTypeStructured {
		writeRequestError(w, errors.New("structured output and function tools cannot be combined"), "tools")
		return false
	}
	return true
}

func validatePositiveInt(writer http.ResponseWriter, field string, value *int) bool {
	if value == nil || *value > 0 {
		return true
	}
	writeError(writer, http.StatusBadRequest, "invalid_request_error", "invalid_value", field+" must be a positive integer.", field)
	return false
}

func validateNumberRange(writer http.ResponseWriter, field string, value *float64, minimum, maximum float64) bool {
	if value == nil || *value >= minimum && *value <= maximum {
		return true
	}
	writeError(writer, http.StatusBadRequest, "invalid_request_error", "invalid_value", fmt.Sprintf("%s must be between %g and %g.", field, minimum, maximum), field)
	return false
}

func (api *API) execute(parent context.Context, connection string, cache hardenllm.CacheMode, timeoutMS int64, recovery hardenllm.RecoveryPolicy, input hardenllm.Request) (hardenllm.Result, error) {
	ctx, cancel := context.WithTimeout(parent, api.executionTimeout(timeoutMS))
	defer cancel()
	input.ConnectionID, input.CacheMode, input.RecoveryPolicy = connection, cache, recovery
	if progress, ok := ctx.Value(trackingProgressKey{}).(chan<- hardenllm.ProgressEvent); ok {
		input.Progress = progress
	}
	return scopeFromContext(ctx).client.Call(ctx, input)
}

func (api *API) writeCallError(writer http.ResponseWriter, err error, result hardenllm.Result, diagnostics bool) {
	unconfirmed := stateful.IsInferenceUnconfirmed(err)
	if unconfirmed {
		writer.Header().Set("x-should-retry", "false")
	}
	status := http.StatusBadGateway
	typeName, code, message := "server_error", "upstream_error", "The upstream request could not be completed."
	var parameter any
	var providerError *hardenllm.ProviderError
	var validation *hardenllm.ValidationError
	var invalidContract *hardenllm.SchemaContractError
	switch {
	case unconfirmed:
		code, message = "execution_unconfirmed", "The provider outcome is unknown; do not automatically repeat this request."
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		} else if errors.As(err, &providerError) && providerError.Status == http.StatusTooManyRequests {
			status, typeName = http.StatusTooManyRequests, "rate_limit_error"
			if providerError.RetryAfter > 0 {
				seconds := int64(providerError.RetryAfter / time.Second)
				if providerError.RetryAfter%time.Second != 0 {
					seconds++
				}
				writer.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
			}
		}
	case stateful.IsAdmissionTimeout(err):
		status, code, message = http.StatusGatewayTimeout, "admission_timeout", "The request expired while waiting for admission."
	case errors.Is(err, context.Canceled):
		status, code, message = http.StatusRequestTimeout, "request_canceled", "The request was canceled."
	case errors.Is(err, context.DeadlineExceeded):
		status, code, message = http.StatusGatewayTimeout, "request_timeout", "The request exceeded the configured time limit."
	case errors.As(err, &validation):
		status, typeName, code, message = http.StatusBadRequest, "invalid_request_error", "invalid_request", "The request failed validation."
		if validation.Field != "" {
			parameter = validation.Field
		}
	case errors.As(err, &invalidContract):
		status, code, message = http.StatusInternalServerError, "internal_contract_error", "The gateway generated an invalid output contract."
	case errors.As(err, &providerError):
		// Preserve the provider's minimum wait even when no retry remains in
		// this request. Round upward: downstream admission must not retry early.
		if providerError.RetryAfter > 0 {
			seconds := int64(providerError.RetryAfter / time.Second)
			if providerError.RetryAfter%time.Second != 0 {
				seconds++
			}
			writer.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
		}
		code = safeCode(providerError.Code, "upstream_error")
		if providerError.Status == http.StatusTooManyRequests {
			status, typeName, code = http.StatusTooManyRequests, "rate_limit_error", safeCode(providerError.Code, "rate_limit_exceeded")
		} else if providerError.Status >= 400 && providerError.Status < 500 {
			status, typeName, code = http.StatusBadRequest, "invalid_request_error", safeCode(providerError.Code, "upstream_rejected_request")
		}
		if providerError.Category == "timeout" {
			status, typeName, code = http.StatusGatewayTimeout, "server_error", "upstream_timeout"
		}
	}
	response := errorResponse{Error: openAIError{Message: message, Type: typeName, Code: code, Param: parameter}}
	if diagnostics {
		response.Harden = hardenExtension(result)
		response.OutputText = result.AssistantText
	}
	writeJSON(writer, status, response, maximumResponseBytes)
}

func writeRequestError(writer http.ResponseWriter, err error, parameter string) {
	var invalid *hardenllm.ValidationError
	if errors.As(err, &invalid) && strings.HasPrefix(invalid.Field, "harden.") {
		parameter = invalid.Field
	}
	writeError(writer, http.StatusBadRequest, "invalid_request_error", "invalid_request", err.Error(), parameter)
}

func safeCode(value, fallback string) string {
	if value == "" || len(value) > 128 {
		return fallback
	}
	for _, char := range value {
		if (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9') && char != '_' && char != '-' {
			return fallback
		}
	}
	return value
}

func decodeJSONValue(encoded []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("multiple JSON values")
	}
	return nil
}

func decodeStopSequences(encoded []byte) (any, error) {
	var value any
	if err := decodeJSONValue(encoded, &value); err != nil {
		return nil, err
	}
	switch typed := value.(type) {
	case string:
		return typed, nil
	case []any:
		if len(typed) > 4 {
			return nil, errors.New("stop accepts at most four sequences")
		}
		sequences := make([]string, len(typed))
		for index, item := range typed {
			sequence, ok := item.(string)
			if !ok {
				return nil, errors.New("stop sequences must all be strings")
			}
			sequences[index] = sequence
		}
		return sequences, nil
	default:
		return nil, errors.New("stop must be a string or an array of strings")
	}
}

func chatOutputContract(encoded json.RawMessage) (hardenllm.CallType, json.RawMessage, error) {
	if len(encoded) == 0 {
		return hardenllm.CallTypeText, nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var format chatResponseFormat
	if err := decoder.Decode(&format); err != nil {
		return "", nil, errors.New("response_format has an unsupported shape")
	}
	switch format.Type {
	case "json_object":
		return hardenllm.CallTypeStructured, json.RawMessage(`{"type":"object"}`), nil
	case "json_schema":
		var schema chatJSONSchemaFormat
		strictDecoder := json.NewDecoder(bytes.NewReader(format.JSONSchema))
		strictDecoder.DisallowUnknownFields()
		if err := strictDecoder.Decode(&schema); err != nil || schema.Name == "" || len(schema.Schema) == 0 {
			return "", nil, errors.New("json_schema requires name and schema")
		}
		return explicitOutputContract(schema.Name, schema.Schema)
	default:
		return "", nil, errors.New("response_format type must be json_schema or json_object")
	}
}

// Caller-provided schemas are validated at the HTTP boundary. Contract errors
// arising later from internally generated schemas remain server errors.
func explicitOutputContract(name string, raw json.RawMessage) (hardenllm.CallType, json.RawMessage, error) {
	if name == "" || len(raw) == 0 {
		return "", nil, errors.New("json_schema requires name and schema")
	}
	normalized, err := hardenllm.NormalizeSchema(raw)
	if err != nil {
		return "", nil, err
	}
	return hardenllm.CallTypeStructured, normalized, nil
}

func responsesOutputContract(encoded json.RawMessage) (hardenllm.CallType, json.RawMessage, error) {
	if len(encoded) == 0 {
		return hardenllm.CallTypeText, nil, nil
	}
	var format responsesSchemaFormat
	strictDecoder := json.NewDecoder(bytes.NewReader(encoded))
	strictDecoder.DisallowUnknownFields()
	if err := strictDecoder.Decode(&format); err != nil {
		return "", nil, errors.New("text.format has an unsupported shape")
	}
	switch format.Type {
	case "json_object":
		return hardenllm.CallTypeStructured, json.RawMessage(`{"type":"object"}`), nil
	case "json_schema":
		return explicitOutputContract(format.Name, format.Schema)
	default:
		return "", nil, errors.New("text.format type must be json_schema or json_object")
	}
}
