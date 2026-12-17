package runtime

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"unicode/utf8"
)

// SearchResult describes the evidence used to produce an answer. On a cache hit
// this is retained producer metadata, not a new search invocation.
type SearchResult struct {
	Mode               string           `json:"mode"`
	Executed           bool             `json:"executed"`
	Sources            []SearchSource   `json:"sources"`
	Citations          []SearchCitation `json:"citations,omitempty"`
	Calls              []SearchCall     `json:"calls,omitempty"`
	CitationTextSHA256 string           `json:"citationTextSha256,omitempty"`
	Incomplete         bool             `json:"incomplete,omitempty"`
	// Warnings are unique, finite omission reasons. Nonempty warnings imply
	// Incomplete; they never contain provider-controlled text.
	Warnings       []string `json:"warnings,omitempty"`
	EntryPointHTML string   `json:"entryPointHtml,omitempty"`
	CostStatus     string   `json:"costStatus"`
}

const (
	SearchModeNative      = "native"
	SearchModeJina        = "jina"
	SearchCostUnavailable = "unavailable"

	WebSearchIncludeActionSources = "web_search_call.action.sources"
	WebSearchIncludeResults       = "web_search_call.results"

	SearchResultTypeText  = "text_result"
	SearchResultTypeImage = "image_result"

	MaxSearchSources              = 50
	MaxSearchCalls                = 32
	MaxSearchSourceRefs           = 200
	MaxSearchCallResults          = 64
	MaxSearchResultRefs           = 200
	MaxSearchTextBytes            = 4096
	MaxSearchTitleBytes           = 1024
	MaxSearchSnippetBytes         = 16384
	MaxSearchCaptionBytes         = 4096
	MaxSearchCitations            = MaxSearchSourceRefs
	MaxSearchWarnings             = 16
	MaxSearchEntryPointCodePoints = 32768
)

const (
	SearchWarningInvalidSource           = "invalid_source"
	SearchWarningSourceLimit             = "source_limit"
	SearchWarningInvalidCall             = "invalid_call"
	SearchWarningCallLimit               = "call_limit"
	SearchWarningSourceReferenceLimit    = "source_reference_limit"
	SearchWarningUnsupportedSourceType   = "unsupported_source_type"
	SearchWarningInvalidCitation         = "invalid_citation"
	SearchWarningUnsupportedCitationType = "unsupported_citation_type"
	SearchWarningCitationTextUnavailable = "citation_text_unavailable"
	SearchWarningCitationLimit           = "citation_limit"
	SearchWarningMalformedMetadata       = "malformed_metadata"
	SearchWarningEntryPointTruncated     = "entry_point_truncated"
	SearchWarningUnsupportedResultType   = "unsupported_result_type"
	SearchWarningInvalidResult           = "invalid_result"
	SearchWarningResultLimit             = "result_limit"
	SearchWarningResultTruncated         = "result_truncated"
)

// NormalizeWebSearchInclude validates, deduplicates, and canonically orders
// Responses web-search include values so cache keys and request mapping are
// independent of caller ordering or duplicate entries.
func NormalizeWebSearchInclude(values []string) ([]string, string, bool) {
	if len(values) == 0 {
		return nil, "", true
	}
	var sources, results bool
	for _, item := range values {
		switch item {
		case WebSearchIncludeActionSources:
			sources = true
		case WebSearchIncludeResults:
			results = true
		default:
			return nil, item, false
		}
	}
	out := make([]string, 0, 2)
	if sources {
		out = append(out, WebSearchIncludeActionSources)
	}
	if results {
		out = append(out, WebSearchIncludeResults)
	}
	return out, "", true
}

// NewSearchResult constructs a canonical SearchResult with non-nil Sources and
// unavailable search cost status so empty results pass admission.
func NewSearchResult(mode string, sources ...SearchSource) *SearchResult {
	owned := make([]SearchSource, len(sources))
	copy(owned, sources)
	return &SearchResult{
		Mode:       mode,
		Sources:    owned,
		CostStatus: SearchCostUnavailable,
	}
}

type SearchCall struct {
	ID         string             `json:"id,omitempty"`
	Status     string             `json:"status"`
	Action     *SearchAction      `json:"action,omitempty"`
	Sources    []SearchSource     `json:"sources,omitempty"`
	Results    []SearchCallResult `json:"results,omitempty"`
	HasResults bool               `json:"hasResults,omitempty"`
}

// SearchCallResult retains one bounded raw result entry returned under
// web_search_call.results, kept distinct from action.sources and citations.
type SearchCallResult struct {
	Type             string `json:"type"`
	URL              string `json:"url,omitempty"`
	Title            string `json:"title,omitempty"`
	Snippet          string `json:"snippet,omitempty"`
	ImageURL         string `json:"imageUrl,omitempty"`
	ThumbnailURL     string `json:"thumbnailUrl,omitempty"`
	SourceWebsiteURL string `json:"sourceWebsiteUrl,omitempty"`
	Caption          string `json:"caption,omitempty"`
	ImageWidth       *int   `json:"imageWidth,omitempty"`
	ImageHeight      *int   `json:"imageHeight,omitempty"`
}

type SearchAction struct {
	Type    string `json:"type"`
	Query   string `json:"query,omitempty"`
	URL     string `json:"url,omitempty"`
	Pattern string `json:"pattern,omitempty"`
}

var searchToken = regexp.MustCompile(`^[a-z_]{1,32}$`)

// IsValidSearchCall defines which upstream call metadata can be retained.
func IsValidSearchCall(call SearchCall) bool {
	if !searchToken.MatchString(call.Status) {
		return false
	}
	if call.Action == nil {
		return true
	}
	a := call.Action
	return searchToken.MatchString(a.Type) &&
		len(a.Query) <= MaxSearchTextBytes &&
		len(a.Pattern) <= MaxSearchTextBytes &&
		(a.URL == "" || IsValidSearchURL(a.URL))
}

// ValidSearchCall preserves source compatibility for callers using the legacy predicate name.
func ValidSearchCall(call SearchCall) bool {
	return IsValidSearchCall(call)
}

type SearchCitation struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	// Indices are Unicode code points into the exact text named by
	// SearchResult.CitationTextSHA256, with an exclusive EndIndex.
	StartIndex int `json:"startIndex"`
	EndIndex   int `json:"endIndex"`
}

type SearchSource struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// IsValidSearchURL is the shared URL policy for normalized and persisted search
// evidence. It deliberately validates only the contract's transport facts;
// source uniqueness and citation membership are producer concerns.
func IsValidSearchURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Hostname() != "" && parsed.User == nil
}

// ValidSearchURL preserves source compatibility for callers using the legacy predicate name.
func ValidSearchURL(raw string) bool {
	return IsValidSearchURL(raw)
}

// ValidateSearchResult validates the canonical search projection used by both
// fresh provider results and cache replay.
func ValidateSearchResult(result *SearchResult) error {
	if result == nil {
		return nil
	}
	if result.Mode != SearchModeNative && result.Mode != SearchModeJina {
		return errors.New("runtime: search mode is invalid")
	}
	if result.CostStatus != SearchCostUnavailable {
		return errors.New("runtime: search cost status is invalid")
	}
	if err := validateSearchWarnings(result.Warnings, result.Incomplete); err != nil {
		return err
	}
	if len(result.Citations) > MaxSearchCitations {
		return errors.New("runtime: too many search citations")
	}
	sources, err := validateSearchSources(result.Sources)
	if err != nil {
		return err
	}
	hasCitations := len(result.Citations) != 0
	hasCitationText := result.CitationTextSHA256 != ""
	if hasCitations != hasCitationText {
		return errors.New("runtime: search provenance is invalid")
	}
	if err := validateSearchCalls(result.Calls, sources); err != nil {
		return err
	}
	if err := validateSearchCitations(result.Citations); err != nil {
		return err
	}
	if utf8.RuneCountInString(result.EntryPointHTML) > MaxSearchEntryPointCodePoints {
		return fmt.Errorf("runtime: search entry point exceeds %d code points", MaxSearchEntryPointCodePoints)
	}
	return nil
}

func validateSearchWarnings(warnings []string, incomplete bool) error {
	if len(warnings) > MaxSearchWarnings {
		return errors.New("runtime: too many search warnings")
	}
	seenWarnings := make(map[string]bool, len(warnings))
	for _, code := range warnings {
		if !validSearchWarning(code) || seenWarnings[code] || !incomplete {
			return errors.New("runtime: search warning is invalid")
		}
		seenWarnings[code] = true
	}
	return nil
}

func validateSearchSources(entries []SearchSource) (map[string]bool, error) {
	if entries == nil || len(entries) > MaxSearchSources {
		return nil, errors.New("runtime: search source list is invalid")
	}
	sources := make(map[string]bool, len(entries))
	for _, source := range entries {
		if !IsValidSearchURL(source.URL) {
			return nil, errors.New("runtime: search source URL is invalid")
		}
		sources[source.URL] = true
	}
	return sources, nil
}

func validateSearchCalls(calls []SearchCall, sources map[string]bool) error {
	if len(calls) > MaxSearchCalls {
		return errors.New("runtime: search provenance is invalid")
	}
	refs := 0
	resultRefs := 0
	for _, call := range calls {
		if !IsValidSearchCall(call) {
			return errors.New("runtime: search call is invalid")
		}
		refs += len(call.Sources)
		for _, source := range call.Sources {
			if !sources[source.URL] {
				return errors.New("runtime: search call source is invalid")
			}
		}
		if len(call.Results) > 0 && !call.HasResults {
			return errors.New("runtime: search call results presence flag is invalid")
		}
		if len(call.Results) > MaxSearchCallResults {
			return errors.New("runtime: too many search call results")
		}
		resultRefs += len(call.Results)
		for _, entry := range call.Results {
			if !IsValidSearchCallResult(entry) {
				return errors.New("runtime: search call result is invalid")
			}
		}
	}
	if refs > MaxSearchSourceRefs {
		return errors.New("runtime: too many search call sources")
	}
	if resultRefs > MaxSearchResultRefs {
		return errors.New("runtime: too many search call results")
	}
	return nil
}

// IsValidSearchCallResult validates one canonical raw web_search_call.results entry.
func IsValidSearchCallResult(entry SearchCallResult) bool {
	switch entry.Type {
	case SearchResultTypeText:
		if entry.ImageURL != "" || entry.ThumbnailURL != "" || entry.SourceWebsiteURL != "" || entry.Caption != "" || entry.ImageWidth != nil || entry.ImageHeight != nil {
			return false
		}
		if entry.URL != "" && !IsValidSearchURL(entry.URL) {
			return false
		}
		if len(entry.Title) > MaxSearchTitleBytes || len(entry.Snippet) > MaxSearchSnippetBytes {
			return false
		}
		if !utf8.ValidString(entry.Title) || !utf8.ValidString(entry.Snippet) {
			return false
		}
		return entry.URL != "" || entry.Title != "" || entry.Snippet != ""
	case SearchResultTypeImage:
		if entry.URL != "" || entry.Title != "" || entry.Snippet != "" {
			return false
		}
		if !IsValidSearchURL(entry.ImageURL) {
			return false
		}
		if entry.ThumbnailURL != "" && !IsValidSearchURL(entry.ThumbnailURL) {
			return false
		}
		if entry.SourceWebsiteURL != "" && !IsValidSearchURL(entry.SourceWebsiteURL) {
			return false
		}
		if len(entry.Caption) > MaxSearchCaptionBytes || !utf8.ValidString(entry.Caption) {
			return false
		}
		if entry.ImageWidth != nil && *entry.ImageWidth < 0 {
			return false
		}
		if entry.ImageHeight != nil && *entry.ImageHeight < 0 {
			return false
		}
		return true
	default:
		return false
	}
}

func validateSearchCitations(citations []SearchCitation) error {
	for _, citation := range citations {
		if !IsValidSearchURL(citation.URL) || citation.StartIndex < 0 || citation.EndIndex <= citation.StartIndex {
			return errors.New("runtime: search citation is invalid")
		}
	}
	return nil
}

func validSearchWarning(code string) bool {
	switch code {
	case SearchWarningInvalidSource, SearchWarningSourceLimit, SearchWarningInvalidCall, SearchWarningCallLimit,
		SearchWarningSourceReferenceLimit, SearchWarningUnsupportedSourceType, SearchWarningInvalidCitation,
		SearchWarningUnsupportedCitationType, SearchWarningCitationTextUnavailable, SearchWarningCitationLimit,
		SearchWarningMalformedMetadata, SearchWarningEntryPointTruncated, SearchWarningUnsupportedResultType,
		SearchWarningInvalidResult, SearchWarningResultLimit, SearchWarningResultTruncated:
		return true
	default:
		return false
	}
}
