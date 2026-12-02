package runtime

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

const (
	CallTypeText       = "text"
	CallTypeStructured = "structured"

	ProgressRunStarted  = "run.started"
	ProgressRunProgress = "run.progress"
	ProgressRunTerminal = "run.terminal"

	BranchOriginal = "original"
	BranchRerun    = "rerun"

	StageOriginalGenerate       = "original.generate"
	StageOriginalRepairInitial  = "original.repair.initial"
	StageOriginalRepairEscalate = "original.repair.escalation"
	StageRerunGenerate          = "rerun.generate"
	StageRerunRepairInitial     = "rerun.repair.initial"
	StageRerunRepairEscalate    = "rerun.repair.escalation"

	StopReasonSucceeded          = "succeeded"
	StopReasonCanceled           = "canceled"
	StopReasonDeadlineExceeded   = "deadline_exceeded"
	StopReasonAttemptsExhausted  = "attempts_exhausted"
	StopReasonRecoveryExhausted  = "recovery_exhausted"
	StopReasonRepairInputLimit   = "repair_input_limit_exceeded"
	StopReasonResponseLimit      = "response_limit_exceeded"
	StopReasonConfigurationError = "configuration_error"
	StopReasonTerminalError      = "terminal_error"

	CacheStatusSkipped     = "skipped"
	CacheStatusHit         = "hit"
	CacheStatusMiss        = "miss"
	CacheStatusRefresh     = "refresh"
	CacheStatusWriteFailed = "write_failed"

	CompletedByGeneration = "generation"
	CompletedByRepair     = "repair"

	ErrCodeExecutionUnconfirmed = "execution_unconfirmed"
)

// UnconfirmedError is implemented by transport or effect errors whose remote
// execution state is unknown after dispatch; the runtime never retries them.
type UnconfirmedError interface {
	error
	InferenceUnconfirmed() bool
}

// NativeResponseRoute is optionally implemented by PreparedOperation.Opaque
// when an executor restricts native-envelope retention to matching protocols.
type NativeResponseRoute interface {
	PermitsNativeResponse() bool
}

type Connection struct {
	ID                string
	Provider          string
	APIInferenceType  string
	BaseURL           string
	CacheDomain       string
	SupportsWebSearch bool
	Pricing           *accounting.Pricing
}

type ResolvedConnection struct {
	Connection Connection
	Credential Credential
}

type Credential struct {
	APIKey  string
	Headers map[string]string
}

type Message struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	Name       string          `json:"name,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall      `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
	ItemID   string       `json:"-"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type FunctionTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      *bool           `json:"strict,omitempty"`
}

type ToolChoice struct {
	Mode string `json:"mode,omitempty"`
	Name string `json:"name,omitempty"`
}

func IsWebSearchToolType(value string) bool {
	switch value {
	case "web_search", "web_search_2025_08_26", "web_search_preview", "web_search_preview_2025_03_11":
		return true
	default:
		return false
	}
}

type AssistantToolCall struct {
	ID       string       `json:"id"`
	ItemID   string       `json:"item_id,omitempty"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type AssistantOutput struct {
	Content   string              `json:"content,omitempty"`
	ToolCalls []AssistantToolCall `json:"tool_calls"`
}

type Call struct {
	// Deprecated: the runtime routes connections internally. Prepare receives
	// the selected connection and credential as separate arguments.
	Connections map[string]ResolvedConnection

	ModelID         string
	Messages        []Message
	CallType        string
	Schema          json.RawMessage
	Tools           []FunctionTool
	ToolChoice      ToolChoice
	ReasoningEffort string
	WebSearch       bool
	WebSearchTool   json.RawMessage
	// SearchMemo is owned by one logical call and shared by retries and repairs.
	SearchMemo *sync.Map
	// OrdinaryOptions retains the caller's wire format across all attempts.
	// ProviderOptions below always belongs to the currently selected target.
	OrdinaryOptions    map[string]any
	OptionProtocol     string
	ProviderOptions    map[string]any
	Context            ObservabilityContext
	Origin             Origin
	ValidateStructured func(any) error
	Repair             *RepairRequest
	Observer           Observer
	// Progress runs synchronously in execution order. The callback may retain snapshots.
	Progress func(ProgressSnapshot)
}

// forExecutor strips runtime-owned callbacks and unrelated connection bindings
// while keeping ProviderCall source-compatible for public Executor callers.
func (call Call) forExecutor() Call {
	call.Connections = nil
	call.Observer = nil
	call.Progress = nil
	call.ValidateStructured = nil
	return call
}

// Origin is the bounded, non-authoritative source correlation attached by a
// caller. It is kept separate from authenticated owner and generated IDs.
type Origin struct {
	Client         string `json:"client,omitempty"`
	Component      string `json:"component,omitempty"`
	OperationID    string `json:"operationId,omitempty"`
	ParentRunID    string `json:"parentRunId,omitempty"`
	JobID          string `json:"jobId,omitempty"`
	TestRunID      string `json:"testRunId,omitempty"`
	TestID         string `json:"testId,omitempty"`
	SourceRevision string `json:"sourceRevision,omitempty"`
}

type ProgressSnapshot struct {
	Sequence            uint64
	RunID               string
	CallID              string
	TraceID             string
	Type                string
	Stage               string
	Branch              string
	ConnectionID        string
	ReasoningEffort     string
	Attempt             int
	AttemptsUsed        int
	AttemptsRemaining   int
	ElapsedMs           int64
	DeadlineRemainingMs *int64
	ReceivedBytes       int64
	EventCount          int64
	OutputBytes         int64
	OutputCodePoints    int64
	LastActivity        time.Time
	StopReason          string
	Terminal            bool
	MaxAttempts         int
	EffectiveTimeout    *time.Duration
	Origin              Origin
	Attempts            []AttemptRecord
	Accounting          *Accounting
}

type RepairRequest struct {
	Attempt      int
	MaxAttempts  int
	Stage        string
	Branch       string
	TargetSchema json.RawMessage
	History      []RepairHistoryEntry
}

// RepairHistoryEntry is flat branch-local evidence supplied to a JSON repair
// model. Prior prompts are intentionally excluded to prevent recursive growth.
type RepairHistoryEntry struct {
	Stage           string `json:"stage"`
	Attempt         int    `json:"attempt"`
	Output          string `json:"output"`
	ValidationError string `json:"validationError"`
}

type PreparedOperation struct {
	Operation cachekey.Operation
	Opaque    any
	// StreamProgress reports cumulative measurements for this attempt. Executors
	// must call it serially during Execute and must not retain it after return.
	StreamProgress func(StreamDiagnostics)
}

func withCacheDomain(prepared PreparedOperation, connection Connection) PreparedOperation {
	domain := connection.CacheDomain
	if domain == "" {
		domain = connection.ID
	}
	prepared.Operation.CacheDomain = domain
	return prepared
}

type Usage = accounting.Usage
type Cost = accounting.Cost
type Ledger = accounting.Ledger
type Accounting = accounting.Accounting

type ProviderResult struct {
	// NativeResponse carries an accepted ordinary response across the operation cache.
	NativeResponse map[string]any `json:"nativeResponse,omitempty"`
	// AssistantText preserves original provider text alongside parsed output.
	AssistantText string            `json:"assistantText,omitempty"`
	Search        *SearchResult     `json:"search,omitempty"`
	Output        any               `json:"output"`
	Accounting    Ledger            `json:"accounting"`
	Stream        StreamDiagnostics `json:"stream,omitempty"`
	// ProviderDispatched records the local transport's observed request-header
	// write. It is internal and is never persisted on the wire.
	ProviderDispatched bool `json:"-"`
}

type StreamDiagnostics struct {
	// Transport cause labels are effect-local logging facts. They do not change
	// the strict public diagnostics schema or persisted/cache wire formats.
	TransportErrorClass string     `json:"-"`
	TransportErrorPhase string     `json:"-"`
	CorrelationID       string     `json:"correlationId,omitempty"`
	HeadersMs           *int64     `json:"headersMs,omitempty"`
	ReceivedBytes       int64      `json:"receivedBytes,omitempty"`
	EventCount          int64      `json:"eventCount,omitempty"`
	OutputBytes         int64      `json:"outputBytes,omitempty"`
	OutputCodePoints    int64      `json:"outputCodePoints,omitempty"`
	FirstEventMs        *int64     `json:"firstEventMs,omitempty"`
	FirstOutputMs       *int64     `json:"firstOutputMs,omitempty"`
	LastEventAt         *time.Time `json:"lastEventAt,omitempty"`
	LastOutputAt        *time.Time `json:"lastOutputAt,omitempty"`
	TerminalState       string     `json:"terminalState,omitempty"`
}

type WaitDiagnostics struct {
	Reason     string
	Planned    time.Duration
	Actual     time.Duration
	RetryAfter time.Duration
}

type waitDiagnosticsWire struct {
	Reason       string `json:"reason,omitempty"`
	PlannedMs    int64  `json:"plannedMs"`
	ActualMs     int64  `json:"actualMs"`
	RetryAfterMs int64  `json:"retryAfterMs,omitempty"`
}

func (wait WaitDiagnostics) MarshalJSON() ([]byte, error) {
	return json.Marshal(waitDiagnosticsWire{
		Reason: wait.Reason, PlannedMs: wait.Planned.Milliseconds(),
		ActualMs: wait.Actual.Milliseconds(), RetryAfterMs: wait.RetryAfter.Milliseconds(),
	})
}

func (wait *WaitDiagnostics) UnmarshalJSON(encoded []byte) error {
	var wire waitDiagnosticsWire
	if err := json.Unmarshal(encoded, &wire); err != nil {
		return err
	}
	*wait = WaitDiagnostics{
		Reason: wire.Reason, Planned: time.Duration(wire.PlannedMs) * time.Millisecond,
		Actual: time.Duration(wire.ActualMs) * time.Millisecond, RetryAfter: time.Duration(wire.RetryAfterMs) * time.Millisecond,
	}
	return nil
}

type Executor interface {
	Prepare(ctx context.Context, connection Connection, credential Credential, call Call) (PreparedOperation, error)
	Execute(ctx context.Context, operation PreparedOperation) (ProviderResult, error)
}

type ExecutionTarget struct {
	ConnectionID string `json:"connectionId"`
	Provider     string `json:"provider"`
	Protocol     string `json:"protocol"`
	Endpoint     string `json:"endpoint"`
	ModelID      string `json:"modelId"`
}

type AttemptRecord struct {
	Number            int                `json:"number"`
	ConnectionID      string             `json:"connectionId"`
	Target            ExecutionTarget    `json:"target"`
	ProviderUsed      bool               `json:"providerUsed"`
	Category          retry.Category     `json:"category,omitempty"`
	Status            int                `json:"httpStatus,omitempty"`
	Retryable         bool               `json:"retryable"`
	Delay             time.Duration      `json:"wait"`
	Duration          time.Duration      `json:"duration"`
	Repair            bool               `json:"repair"`
	Code              string             `json:"code,omitempty"`
	Type              string             `json:"type,omitempty"`
	ProviderRequestID string             `json:"providerRequestId,omitempty"`
	Stage             string             `json:"stage,omitempty"`
	Branch            string             `json:"branch,omitempty"`
	TriggerAttempt    int                `json:"triggerAttemptNumber,omitempty"`
	InputAttempts     []int              `json:"inputAttemptNumbers,omitempty"`
	TransportRetryOf  int                `json:"transportRetryOfAttempt,omitempty"`
	StartedAt         *time.Time         `json:"startedAt,omitempty"`
	FinishedAt        *time.Time         `json:"finishedAt,omitempty"`
	ReasoningEffort   string             `json:"reasoningEffort,omitempty"`
	DispatchObserved  bool               `json:"dispatchObserved"`
	Stream            *StreamDiagnostics `json:"stream,omitempty"`
	WaitDiagnostics   *WaitDiagnostics   `json:"waitDiagnostics,omitempty"`
}

type ResultSourceKind string

const (
	ResultSourceNone     ResultSourceKind = "none"
	ResultSourceProvider ResultSourceKind = "provider"
	ResultSourceCache    ResultSourceKind = "cache"
)

type ResultSource struct {
	Kind          ResultSourceKind `json:"kind"`
	AttemptNumber int              `json:"attemptNumber,omitempty"`
	Producer      *ExecutionTarget `json:"producer,omitempty"`
}

// ParseFailureEvidence identifies the attempt that supplied the original rejected answer.
type ParseFailureEvidence struct {
	Attempt     int
	RawResponse string
}

type CallRecord struct {
	NativeResponse       map[string]any `json:"-"`
	ProjectionCallID     string
	ResponseCreatedAt    int64
	AssistantText        string
	Search               *SearchResult
	CallID               string
	TraceID              string
	Output               any
	SelectedTarget       ExecutionTarget
	ResultSource         ResultSource
	Accounting           Accounting
	Attempts             []AttemptRecord
	ParseFailureEvidence ParseFailureEvidence
	GenerationTarget     ExecutionTarget
	Branch               string
	StopReason           string
	Diagnostics          Diagnostics
	Origin               Origin
	Cache                CacheFacts
}

type Diagnostics struct {
	Stage             string
	Branch            string
	StopReason        string
	AttemptsUsed      int
	AttemptsRemaining int
	Elapsed           time.Duration
	TotalActualWait   time.Duration
	ReceivedBytes     int64
	EventCount        int64
	OutputBytes       int64
	OutputCodePoints  int64
	EffectiveTimeout  *time.Duration
	DeadlineAt        *time.Time
	BranchCaches      []BranchCache
}

func (diagnostics *Diagnostics) addStream(stream StreamDiagnostics) {
	diagnostics.ReceivedBytes += stream.ReceivedBytes
	diagnostics.EventCount += stream.EventCount
	diagnostics.OutputBytes += stream.OutputBytes
	diagnostics.OutputCodePoints += stream.OutputCodePoints
}

func (diagnostics Diagnostics) copyCountersTo(snapshot *ProgressSnapshot) {
	snapshot.ReceivedBytes = diagnostics.ReceivedBytes
	snapshot.EventCount = diagnostics.EventCount
	snapshot.OutputBytes = diagnostics.OutputBytes
	snapshot.OutputCodePoints = diagnostics.OutputCodePoints
}

type diagnosticsWire struct {
	Stage              string        `json:"stage,omitempty"`
	Branch             string        `json:"branch,omitempty"`
	StopReason         string        `json:"stopReason,omitempty"`
	AttemptsUsed       int           `json:"attemptsUsed"`
	AttemptsRemaining  int           `json:"attemptsRemaining"`
	ElapsedMs          int64         `json:"elapsedMs"`
	TotalActualWaitMs  int64         `json:"totalActualWaitMs"`
	ReceivedBytes      int64         `json:"receivedBytes"`
	EventCount         int64         `json:"eventCount"`
	OutputBytes        int64         `json:"outputBytes"`
	OutputCodePoints   int64         `json:"outputCodePoints"`
	EffectiveTimeoutMs *int64        `json:"effectiveTimeoutMs,omitempty"`
	DeadlineAt         *time.Time    `json:"deadlineAt,omitempty"`
	BranchCaches       []BranchCache `json:"branchCaches,omitempty"`
}

// MarshalJSON keeps internal duration storage precise while exposing the same
// bounded millisecond diagnostics shape used by the public REST result and
// trace artifact. Runtime code should continue to use time.Duration values.
func (diagnostics Diagnostics) MarshalJSON() ([]byte, error) {
	var effectiveTimeoutMs *int64
	if diagnostics.EffectiveTimeout != nil {
		effectiveTimeoutMs = valuePointer(diagnostics.EffectiveTimeout.Milliseconds())
	}
	return json.Marshal(diagnosticsWire{
		Stage: diagnostics.Stage, Branch: diagnostics.Branch, StopReason: diagnostics.StopReason,
		AttemptsUsed: diagnostics.AttemptsUsed, AttemptsRemaining: diagnostics.AttemptsRemaining,
		ElapsedMs: diagnostics.Elapsed.Milliseconds(), TotalActualWaitMs: diagnostics.TotalActualWait.Milliseconds(),
		ReceivedBytes: diagnostics.ReceivedBytes, EventCount: diagnostics.EventCount,
		OutputBytes: diagnostics.OutputBytes, OutputCodePoints: diagnostics.OutputCodePoints,
		EffectiveTimeoutMs: effectiveTimeoutMs, DeadlineAt: diagnostics.DeadlineAt,
		BranchCaches: diagnostics.BranchCaches,
	})
}

func (diagnostics *Diagnostics) UnmarshalJSON(encoded []byte) error {
	var wire diagnosticsWire
	if err := json.Unmarshal(encoded, &wire); err != nil {
		return err
	}
	*diagnostics = Diagnostics{
		Stage: wire.Stage, Branch: wire.Branch, StopReason: wire.StopReason,
		AttemptsUsed: wire.AttemptsUsed, AttemptsRemaining: wire.AttemptsRemaining,
		Elapsed: time.Duration(wire.ElapsedMs) * time.Millisecond, TotalActualWait: time.Duration(wire.TotalActualWaitMs) * time.Millisecond,
		ReceivedBytes: wire.ReceivedBytes, EventCount: wire.EventCount,
		OutputBytes: wire.OutputBytes, OutputCodePoints: wire.OutputCodePoints,
		DeadlineAt: wire.DeadlineAt, BranchCaches: wire.BranchCaches,
	}
	if wire.EffectiveTimeoutMs != nil {
		diagnostics.EffectiveTimeout = durationPointer(time.Duration(*wire.EffectiveTimeoutMs) * time.Millisecond)
	}
	return nil
}

type BranchCache struct {
	Branch           string          `json:"branch"`
	GenerationTarget ExecutionTarget `json:"generationTarget"`
	Cache            CacheFacts      `json:"cache"`
}

func valuePointer[T any](value T) *T {
	return &value
}

func durationPointer(value time.Duration) *time.Duration {
	return valuePointer(value)
}

func clonePointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

type CacheFacts struct {
	Mode                  cachekey.Mode `json:"mode"`
	Status                string        `json:"status"`
	OperationHash         string        `json:"operationHash,omitempty"`
	OriginalOperationHash string        `json:"originalOperationHash,omitempty"`
	RerunOperationHash    string        `json:"rerunOperationHash,omitempty"`
	Version               string        `json:"version,omitempty"`
	Served                bool          `json:"served"`
	Written               bool          `json:"written"`
}
