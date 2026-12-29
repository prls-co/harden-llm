package runtime

import (
	"context"
	"errors"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

type Invocation struct {
	Binding     ResolvedConnection
	Connections map[string]ResolvedConnection
	Cache       CacheOptions
	CallID      string
	TraceID     string
}

func Execute(ctx context.Context, executor Executor, call Call, config retry.Config, invocation Invocation) (record CallRecord, err error) {
	if ctx == nil {
		return record, errors.New("runtime context is required")
	}
	if executor == nil {
		return record, errors.New("runtime executor is required")
	}
	if err := config.Policy.Validate(); err != nil {
		return record, err
	}
	if invocation.Binding.Connection.ID == "" {
		return record, errors.New("runtime connection ID is required")
	}
	if call.CallType == CallTypeStructured && call.ValidateStructured == nil {
		return record, errors.New("structured call validator is required")
	}
	if config.Random == nil {
		config.Random = rand.Float64
	}
	if config.Wait == nil {
		config.Wait = retry.Wait
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	invocation.Cache.Mode, err = cachekey.ResolveMode(string(invocation.Cache.Mode))
	if err != nil {
		return record, err
	}
	invocation.Cache.Version = cachekey.NormalizeVersion(invocation.Cache.Version)
	if call.WebSearch && call.SearchMemo == nil {
		// Retries and fresh generation branches share one fallback-search memo.
		call.SearchMemo = &sync.Map{}
	}
	if call.CallType == CallTypeStructured && config.Policy.UsesExplicitPlan() {
		return executeRecoveryPlan(ctx, executor, call, config, invocation)
	}
	return executeOrdinary(ctx, executor, call, config, invocation)
}

func executeOrdinary(ctx context.Context, executor Executor, call Call, config retry.Config, invocation Invocation) (record CallRecord, err error) {
	connection := invocation.Binding.Connection
	selected := targetFromConnection(connection, call.ModelID)
	ctx, finishRuntime := startRuntime(ctx, call.Observer, selected, call.CallType)
	defer func() { finishRuntime(err) }()
	record = newCallRecord(invocation, selected, call.Origin)
	startedAt := config.Now()
	record.startTiming(ctx, startedAt)
	run := newExecutionRun(ctx, executor, call, config, invocation, &record, startedAt)
	emitProgress := func(eventType string, attempt int, terminal bool) {
		run.progress.emit(ProgressSnapshot{
			Type: eventType, Stage: StageOriginalGenerate, Branch: BranchOriginal, ConnectionID: connection.ID,
			ReasoningEffort: call.ReasoningEffort, Attempt: attempt, Terminal: terminal,
		})
	}
	defer func() {
		record.finishDiagnostics(config, startedAt, err)
		emitProgress(ProgressRunTerminal, len(record.Attempts), true)
	}()
	emitProgress(ProgressRunStarted, 0, false)
	if err := executionContextError(ctx, config.Now()); err != nil {
		return record, err
	}
	prepared, err := prepareOperation(ctx, executor, invocation.Binding, call, config.Now)
	if err != nil {
		return record, err
	}
	target := targetFromPrepared(connection, prepared)
	if err := invocation.Cache.validateStore(); err != nil {
		return record, err
	}
	if err := record.setGenerationHash(prepared.Operation, false); err != nil {
		return record, err
	}
	if served, err := run.lookupCache(connection, target, call, prepared); served || err != nil {
		return record, err
	}

	for number := 1; ; number++ {
		if err := executionContextError(ctx, config.Now()); err != nil {
			return record, err
		}
		emitAttemptProgress := func() { emitProgress(ProgressRunProgress, number, false) }
		outcome := run.runAttempt(attemptSpec{
			number:     number,
			connection: connection,
			target:     target,
			call:       call,
			prepared:   prepared,
			recordTemplate: AttemptRecord{
				Number: number, Target: target, Repair: call.Repair != nil,
				Stage: StageOriginalGenerate, Branch: BranchOriginal, ReasoningEffort: call.ReasoningEffort,
			},
			setStageOnRecord:  true,
			onStreamProgress:  emitAttemptProgress,
			onAttemptRecorded: emitAttemptProgress,
		})
		if outcome.failure == nil {
			run.completeWithResult(outcome.result, number, target, target, CompletedByGeneration)
			return record, nil
		}
		if number == config.Policy.MaxAttempts || !outcome.classification.Retryable {
			return record, outcome.failure
		}
		if err := run.waitBeforeRetry(call, outcome.classification); err != nil {
			return record, err
		}
		if err := executionContextError(ctx, config.Now()); err != nil {
			return record, err
		}
	}
}

func newCallRecord(invocation Invocation, target ExecutionTarget, origin Origin) CallRecord {
	return CallRecord{
		CallID: invocation.CallID, TraceID: invocation.TraceID, SelectedTarget: target, GenerationTarget: target, Branch: BranchOriginal,
		Origin:       origin,
		ResultSource: ResultSource{Kind: ResultSourceNone},
		Accounting:   Accounting{Result: accounting.EmptyLedger(), Provider: accounting.EmptyLedger()},
		Attempts:     []AttemptRecord{},
		Cache:        CacheFacts{Mode: invocation.Cache.Mode, Status: CacheStatusSkipped, Version: invocation.Cache.Version},
	}
}

func (record *CallRecord) startTiming(ctx context.Context, startedAt time.Time) {
	record.ResponseCreatedAt = startedAt.Unix()
	if deadline, ok := ctx.Deadline(); ok {
		deadlineUTC := deadline.UTC()
		record.Diagnostics.DeadlineAt = &deadlineUTC
		effective := max(deadline.Sub(startedAt).Milliseconds(), 0)
		record.Diagnostics.EffectiveTimeout = durationPointer(time.Duration(effective) * time.Millisecond)
	}
}

func (record *CallRecord) finishDiagnostics(config retry.Config, startedAt time.Time, err error) {
	if record.StopReason == "" {
		record.StopReason = stopReasonFor(err)
	}
	used := len(record.Attempts)
	record.Diagnostics.AttemptsUsed = used
	record.Diagnostics.AttemptsRemaining = remainingAttempts(config.Policy.MaxAttempts, used)
	record.Diagnostics.Elapsed = max(config.Now().Sub(startedAt), 0)
	record.Diagnostics.Branch = record.Branch
	record.Diagnostics.StopReason = record.StopReason
}

func (record *CallRecord) setResultPayload(result ProviderResult) {
	record.Output, record.Search = result.Output, result.Search
	record.NativeResponse = result.NativeResponse
	record.AssistantText = result.AssistantText
	record.Accounting.Result = result.Accounting
}

func (record *CallRecord) acceptProviderResult(result ProviderResult, number int, producer ExecutionTarget) {
	record.setResultPayload(result)
	record.ResultSource = ResultSource{Kind: ResultSourceProvider, AttemptNumber: number, Producer: &producer}
}

// Preserve effect-owned uncertainty and pre-dispatch admission timeout markers
// while the logical context still determines cancellation/deadline classification.
func executionContextFailure(failure, contextErr error) error {
	if inferenceUnconfirmed(failure) || admissionTimedOut(failure) {
		if errors.Is(failure, contextErr) {
			return failure
		}
		return errors.Join(contextErr, failure)
	}
	return contextErr
}

func admissionTimedOut(failure error) bool {
	var timeout interface{ AdmissionTimedOut() bool }
	return errors.As(failure, &timeout) && timeout.AdmissionTimedOut()
}

func inferenceUnconfirmed(failure error) bool {
	var uncertain UnconfirmedError
	var provider *retry.ProviderError
	return (errors.As(failure, &uncertain) && uncertain.InferenceUnconfirmed()) ||
		(errors.As(failure, &provider) && provider.Code == ErrCodeExecutionUnconfirmed)
}

func prepareOperation(ctx context.Context, executor Executor, binding ResolvedConnection, call Call, now func() time.Time) (PreparedOperation, error) {
	prepared, err := executor.Prepare(ctx, binding.Connection, binding.Credential, call.forExecutor())
	if stopped := executionContextError(ctx, now()); stopped != nil {
		return PreparedOperation{}, executionContextFailure(err, stopped)
	}
	if err != nil {
		return PreparedOperation{}, err
	}
	return withCacheDomain(prepared, binding.Connection), nil
}

func remainingAttempts(maxAttempts, used int) int {
	return max(maxAttempts-used, 0)
}

func executionContextError(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !now.Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func normalizedLedger(ledger Ledger) Ledger {
	if ledger.Usage.Status == "" {
		ledger.Usage = accounting.UnavailableUsage()
	}
	if ledger.Cost.Status == "" {
		ledger.Cost = accounting.UnavailableCost()
	}
	return ledger
}

func validateLedger(ledger Ledger) error {
	if err := ledger.Usage.Validate(); err != nil {
		return accountingProviderError()
	}
	if err := ledger.Cost.Validate(); err != nil {
		return accountingProviderError()
	}
	return nil
}

func acceptedOutput(output any, structured bool) bool {
	switch typed := output.(type) {
	case AssistantOutput, *AssistantOutput:
		if structured {
			return false
		}
		assistant, ok := asAssistantOutput(output)
		hasCalls := len(assistant.ToolCalls) > 0
		hasContent := strings.TrimSpace(assistant.Content) != ""
		if !ok || len(assistant.ToolCalls) > MaxAssistantCalls || (!hasCalls && !hasContent) {
			return false
		}
		for _, call := range assistant.ToolCalls {
			if !validAssistantCall(call) {
				return false
			}
		}
		return true
	case string:
		return strings.TrimSpace(typed) != ""
	default:
		return structured && output != nil
	}
}

func accountingProviderError() *retry.ProviderError {
	return providerContractError("ACCOUNTING_INVALID", "provider accounting is invalid")
}

func combineAccountingFailure(existing error) error {
	accountingFailure := accountingProviderError()
	if existing == nil {
		return accountingFailure
	}
	if errors.Is(existing, context.Canceled) || errors.Is(existing, context.DeadlineExceeded) || inferenceUnconfirmed(existing) {
		return existing
	}
	var providerError *retry.ProviderError
	if !errors.As(existing, &providerError) {
		return accountingFailure
	}
	switch providerError.Code {
	case "ENDPOINT_POLICY", "TLS_OR_TRANSPORT_CONFIGURATION", "RESPONSE_TOO_LARGE":
		return existing
	}
	accountingFailure.Status = providerError.Status
	accountingFailure.RetryAfter = providerError.RetryAfter
	accountingFailure.ProviderRequestID = providerError.ProviderRequestID
	accountingFailure.Type = providerError.Type
	return accountingFailure
}

func targetFromConnection(connection Connection, modelID string) ExecutionTarget {
	return ExecutionTarget{
		ConnectionID: connection.ID, Provider: connection.Provider, Protocol: connection.APIInferenceType,
		Endpoint: connection.BaseURL, ModelID: modelID,
	}
}

func targetFromPrepared(connection Connection, prepared PreparedOperation) ExecutionTarget {
	target := targetFromConnection(connection, prepared.Operation.Model)
	target.Protocol = prepared.Operation.Protocol
	target.Endpoint = prepared.Operation.Endpoint.Identity
	if prepared.Operation.ResponseProjection.Provider != "" {
		target.Provider = prepared.Operation.ResponseProjection.Provider
	}
	return target
}

func resolveAttemptCost(ledger Ledger, connection Connection) (accounting.Cost, error) {
	if connection.Pricing == nil || ledger.Cost.Source == "reported" {
		return ledger.Cost, nil
	}
	return accounting.ResolveCost(ledger.Usage, *connection.Pricing, nil)
}
