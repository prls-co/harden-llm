package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/prls-co/harden-llm/api"
	"github.com/prls-co/harden-llm/internal/schema"

	hardenllm "github.com/prls-co/harden-llm"
)

// ResponseMessage is an ordered Responses API message.
type ResponseMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type ResponseFormat struct {
	Type   string          `json:"type"`
	Name   string          `json:"name"`
	Schema json.RawMessage `json:"schema"`
	Strict bool            `json:"strict"`
}
type ResponseText struct {
	Format ResponseFormat `json:"format"`
}
type ResponseReasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}
type ResponseControls struct {
	Upstream    string                    `json:"upstream,omitempty"`
	Cache       hardenllm.CacheMode       `json:"cache,omitempty"`
	TimeoutMS   int                       `json:"timeout_ms,omitempty"`
	Recovery    *hardenllm.RecoveryPolicy `json:"recovery,omitempty"`
	Diagnostics bool                      `json:"diagnostics,omitempty"`
}
type ResponsesInput struct {
	Model      string             `json:"model"`
	Input      []ResponseMessage  `json:"input"`
	Text       ResponseText       `json:"text"`
	Reasoning  *ResponseReasoning `json:"reasoning,omitempty"`
	Harden     ResponseControls   `json:"harden"`
	Tools      []json.RawMessage  `json:"tools,omitempty"`
	ToolChoice json.RawMessage    `json:"tool_choice,omitempty"`
	Include    []string           `json:"include,omitempty"`
}
type ResponsesOutput struct {
	Model      string               `json:"model"`
	OutputText string               `json:"output_text"`
	Harden     json.RawMessage      `json:"harden"`
	Output     []ResponseOutputItem `json:"output"`
}

type ResponseSummaryPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type ResponseOutputItem struct {
	Summary []ResponseSummaryPart   `json:"summary,omitempty"`
	ID      string                  `json:"id"`
	Type    string                  `json:"type"`
	Status  string                  `json:"status"`
	Action  *ResponseSearchAction   `json:"action,omitempty"`
	Results []ResponseSearchResult  `json:"results,omitempty"`
	Content []ResponseOutputContent `json:"content,omitempty"`
}
type ResponseSearchResult struct {
	Type             string `json:"type"`
	URL              string `json:"url,omitempty"`
	Title            string `json:"title,omitempty"`
	Snippet          string `json:"snippet,omitempty"`
	ImageURL         string `json:"image_url,omitempty"`
	ThumbnailURL     string `json:"thumbnail_url,omitempty"`
	SourceWebsiteURL string `json:"source_website_url,omitempty"`
	Caption          string `json:"caption,omitempty"`
	ImageWidth       *int   `json:"image_width,omitempty"`
	ImageHeight      *int   `json:"image_height,omitempty"`
}
type ResponseSearchAction struct {
	Type    string                 `json:"type"`
	Query   string                 `json:"query,omitempty"`
	URL     string                 `json:"url,omitempty"`
	Pattern string                 `json:"pattern,omitempty"`
	Sources []ResponseSearchSource `json:"sources,omitempty"`
}
type ResponseSearchSource struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}
type ResponseOutputContent struct {
	Type        string               `json:"type"`
	Text        string               `json:"text"`
	Annotations []ResponseAnnotation `json:"annotations"`
}
type ResponseAnnotation struct {
	Type       string `json:"type"`
	StartIndex int    `json:"start_index"`
	EndIndex   int    `json:"end_index"`
	URL        string `json:"url"`
	Title      string `json:"title"`
}

// OpenAPI fields are case-sensitive. A case variant can be an opaque extension
// of an unrelated type. Decode only exact keys into their typed destinations.
type responseFields map[string]json.RawMessage

func (fields responseFields) decode(destinations map[string]any) error {
	for key, dst := range destinations {
		if raw, ok := fields[key]; ok {
			if err := json.Unmarshal(raw, dst); err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeResponseObject(data []byte, destinations map[string]any) error {
	var fields responseFields
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	return fields.decode(destinations)
}

func (out *ResponsesOutput) UnmarshalJSON(data []byte) error {
	return decodeResponseObject(data, map[string]any{
		"model": &out.Model, "output_text": &out.OutputText, "harden": &out.Harden, "output": &out.Output,
	})
}

func (item *ResponseOutputItem) UnmarshalJSON(data []byte) error {
	var fields responseFields
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var decoded ResponseOutputItem
	if err := fields.decode(map[string]any{"type": &decoded.Type, "id": &decoded.ID, "status": &decoded.Status}); err != nil {
		return err
	}
	var err error
	kind := decoded.Type
	if _, typed := fields["type"]; !typed {
		var role string
		if err := fields.decode(map[string]any{"role": &role}); err != nil {
			return err
		}
		if role == "" || role == "assistant" {
			kind = "message"
		}
	}
	switch kind {
	case "reasoning":
		err = fields.decode(map[string]any{"summary": &decoded.Summary})
	case "message":
		err = fields.decode(map[string]any{"content": &decoded.Content})
	case "web_search_call":
		err = fields.decode(map[string]any{"action": &decoded.Action, "results": &decoded.Results})
	}
	if err == nil {
		*item = decoded
	}
	return err
}

func (part *ResponseSummaryPart) UnmarshalJSON(data []byte) error {
	return decodeResponseObject(data, map[string]any{"type": &part.Type, "text": &part.Text})
}

func (content *ResponseOutputContent) UnmarshalJSON(data []byte) error {
	var decoded ResponseOutputContent
	if err := decodeResponseVariant(data, &decoded.Type, "output_text", map[string]any{
		"text": &decoded.Text, "annotations": &decoded.Annotations,
	}); err != nil {
		return err
	}
	*content = decoded
	return nil
}

func (action *ResponseSearchAction) UnmarshalJSON(data []byte) error {
	return decodeResponseObject(data, map[string]any{
		"type": &action.Type, "query": &action.Query, "url": &action.URL, "pattern": &action.Pattern, "sources": &action.Sources,
	})
}

func (source *ResponseSearchSource) UnmarshalJSON(data []byte) error {
	return decodeResponseObject(data, map[string]any{"type": &source.Type, "url": &source.URL})
}

func (result *ResponseSearchResult) UnmarshalJSON(data []byte) error {
	return decodeResponseObject(data, map[string]any{
		"type": &result.Type, "url": &result.URL, "title": &result.Title, "snippet": &result.Snippet,
		"image_url": &result.ImageURL, "thumbnail_url": &result.ThumbnailURL, "source_website_url": &result.SourceWebsiteURL,
		"caption": &result.Caption, "image_width": &result.ImageWidth, "image_height": &result.ImageHeight,
	})
}

func (annotation *ResponseAnnotation) UnmarshalJSON(data []byte) error {
	var decoded ResponseAnnotation
	if err := decodeResponseVariant(data, &decoded.Type, "url_citation", map[string]any{
		"start_index": &decoded.StartIndex, "end_index": &decoded.EndIndex,
		"url": &decoded.URL, "title": &decoded.Title,
	}); err != nil {
		return err
	}
	*annotation = decoded
	return nil
}

// A sparse known form may omit its discriminator. An explicit extension
// keeps its kind and does not project its private fields onto the known form.
func decodeResponseVariant(data []byte, kind *string, known string, destinations map[string]any) error {
	var fields responseFields
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if _, present := fields["type"]; present {
		if err := fields.decode(map[string]any{"type": kind}); err != nil {
			return err
		}
		if *kind != known {
			return nil
		}
	}
	return fields.decode(destinations)
}

// ResponsesFailure preserves the authoritative terminal error and optional
// execution metadata. Its Error string never includes remote output or input.
type ResponsesFailure struct {
	StatusCode int
	Code       string
	OutputText string
	Harden     json.RawMessage
}

func (*ResponsesFailure) Error() string { return "harden Responses request failed" }

// ResponsesUnconfirmed preserves received error facts without classifying the
// inference as terminal. It is the typed cause of an UnknownOutcomeError.
// OutputText and Harden may contain sensitive remote content; Error omits them.
type ResponsesUnconfirmed struct {
	StatusCode int
	Code       string
	OutputText string
	Harden     json.RawMessage
}

func (*ResponsesUnconfirmed) Error() string {
	return "harden Responses execution outcome is unconfirmed"
}

// ResponsesInvalidOutput is a received terminal response that does not satisfy
// the requested schema. It retains only its model and optional diagnostics.
type ResponsesInvalidOutput struct {
	Model  string
	Harden json.RawMessage
}

func (*ResponsesInvalidOutput) Error() string {
	return "harden Responses output violates the requested schema"
}

// Responses performs one POST and never replays an unknown outcome.
func (client *Client) Responses(ctx context.Context, input ResponsesInput) (ResponsesOutput, error) {
	var out ResponsesOutput
	if client == nil || client.http == nil || ctx == nil {
		return out, errors.New("harden client and context are required")
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if !utf8.ValidString(input.Model) || !utf8.ValidString(input.Text.Format.Type) || !utf8.ValidString(input.Text.Format.Name) || !utf8.ValidString(input.Harden.Upstream) || (input.Reasoning != nil && !utf8.ValidString(input.Reasoning.Effort)) {
		return out, &ProtocolError{}
	}
	for _, message := range input.Input {
		if !utf8.ValidString(message.Role) || !utf8.ValidString(message.Content) {
			return out, &ProtocolError{}
		}
	}
	for _, item := range input.Include {
		if !utf8.ValidString(item) {
			return out, &ProtocolError{}
		}
	}
	body, err := json.Marshal(input)
	if err != nil || !utf8.Valid(body) || len(body) > maximumRequestBytes || api.Validate("ResponseRequest", body) != nil {
		return out, &ProtocolError{}
	}
	normalizedSchema, err := schema.Normalize(input.Text.Format.Schema)
	if err != nil {
		return out, &ProtocolError{}
	}
	execution, cancel := context.WithTimeout(ctx, maximumClientDuration)
	defer cancel()
	response, err := client.request(execution, http.MethodPost, "/v1/responses", "application/json", body)
	if err != nil {
		return out, &UnknownOutcomeError{Cause: err}
	}
	defer response.Body.Close()
	if mediaType(response) != "application/json" {
		return out, &UnknownOutcomeError{Cause: &ProtocolError{}}
	}
	raw, err := readBounded(response.Body, maximumResponseBytes)
	if err != nil {
		return out, &UnknownOutcomeError{Cause: err}
	}
	if response.StatusCode != http.StatusOK {
		if api.Validate("Error", raw) != nil {
			return out, &UnknownOutcomeError{Cause: &ProtocolError{}}
		}
		var envelope struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
			OutputText string          `json:"output_text"`
			Harden     json.RawMessage `json:"harden"`
		}
		if json.Unmarshal(raw, &envelope) != nil {
			return out, &UnknownOutcomeError{Cause: &ProtocolError{}}
		}
		unconfirmed := func() error {
			return &UnknownOutcomeError{Cause: &ResponsesUnconfirmed{StatusCode: response.StatusCode, Code: envelope.Error.Code, OutputText: envelope.OutputText, Harden: envelope.Harden}}
		}
		// The tracking conflict is a documented pre-execution rejection. Other
		// no-retry responses can describe entered, uncertain provider work.
		trackingConflict := response.StatusCode == http.StatusConflict && envelope.Error.Code == "tracking_id_conflict"
		if envelope.Error.Code == "execution_unconfirmed" || (!trackingConflict && strings.EqualFold(strings.TrimSpace(response.Header.Get("x-should-retry")), "false")) {
			return out, unconfirmed()
		}
		if response.StatusCode >= 500 {
			var evidence struct {
				ExecutionID string `json:"execution_id"`
			}
			if json.Unmarshal(envelope.Harden, &evidence) != nil || evidence.ExecutionID == "" {
				return out, unconfirmed()
			}
		}
		return out, &ResponsesFailure{StatusCode: response.StatusCode, Code: envelope.Error.Code, OutputText: envelope.OutputText, Harden: envelope.Harden}
	}
	if err := decodeWire("Response", raw, &out); err != nil {
		return ResponsesOutput{}, &UnknownOutcomeError{Cause: err}
	}
	if out.OutputText == "" {
		var text strings.Builder
		// The wire decoder projects text only from recognized message parts,
		// including sparse parts with an omitted discriminator.
		for _, item := range out.Output {
			for _, part := range item.Content {
				text.WriteString(part.Text)
			}
		}
		out.OutputText = text.String()
	}
	if _, _, err := schema.ParseAndValidate(out.OutputText, normalizedSchema); err != nil {
		return ResponsesOutput{}, &ResponsesInvalidOutput{Model: out.Model, Harden: out.Harden}
	}
	return out, nil
}
