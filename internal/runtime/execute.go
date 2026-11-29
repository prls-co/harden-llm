package runtime

import (
	"context"
	"encoding/json"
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
	if call.CallType == "structured" && call.ValidateStructured == nil {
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
	if call.CallType == "structured" && config.Policy.UsesExplicitPlan() {
		return executeRecoveryPlan(ctx, executor, call, config, invocation)
	}
	return executeOrdinary(ctx, executor, call, config, invocation)
}

func executeOrdinary(ctx context.Context, executor Executor, call Call, config retry.Config, invocation Invocation) (record CallRecord, err error) {
	connection := invocation.Binding.Connection
	selected := targetFromConnection(connection, call.ModelID)
	ctx, finishRuntime := startRuntime(ctx, call.Observer, selected, call.CallType)
	defer func() { finishRuntime(ObserverError(err)) }()
	record = newCallRecord(invocation, selected, call.Origin)
	startedAt := config.Now()
	record.startTiming(ctx, startedAt)
	progress := newProgressEmitter(ctx, call, config, &record, startedAt)
	emitProgress := func(eventType string, attempt int, terminal bool) {
		progress.emit(ProgressSnapshot{
			Type: eventType, Stage: stageOriginalGenerate, Branch: "original", ConnectionID: connection.ID,
			ReasoningEffort: call.ReasoningEffort, Attempt: attempt, Terminal: terminal,
		})
	}
	defer func() {
		record.finishDiagnostics(config, startedAt, err)
		emitProgress("run.terminal", len(record.Attempts), true)
	}()
	emitProgress("run.started", 0, false)
	if err := executionContextError(ctx, config.Now()); err != nil {
		return record, err
	}
	prepared, err := prepareOperation(ctx, executor, invocation.Binding, call)
	if err != nil {
		return record, err
	}
	target := targetFromPrepared(connection, prepared)
	if invocation.Cache.Mode != cachekey.ModeOff {
		if invocation.Cache.Store == nil {
			return record, errors.New("runtime cache is required when cache mode is active")
		}
		record.Cache.OperationHash, err = cachekey.Hash(prepared.Operation, invocation.Cache.Version)
		if err != nil {
			return record, err
		}
		if served, err := record.lookupCache(ctx, invocation.Cache.Store, connection, target, call, config.Now); served || err != nil {
			return record, err
		}
	}

	providerAccumulator := accounting.NewProviderAccumulator()
	for number := 1; ; number++ {
		if err := executionContextError(ctx, config.Now()); err != nil {
			return record, err
		}
		started := config.Now()
		result, failure, observation := progress.dispatch(ctx, executor, prepared, call, target, number, func() {
			emitProgress("run.progress", number, false)
		})
		finished := config.Now().UTC()
		failure = record.accountAttempt(&providerAccumulator, connection, &result, failure)
		if failure == nil {
			var schemaRejected bool
			failure, schemaRejected = admitProviderResult(observation.attemptContext, connection, target, call, result)
			if schemaRejected {
				encoded, marshalErr := json.Marshal(result.Output)
				if marshalErr != nil {
					failure = marshalErr
				} else {
					record.captureParseFailureResponse(string(encoded))
				}
			}
		}
		record.captureParseFailureResponse(providerParseOutput(failure))
		failure, classification := record.finalizeAttempt(ctx, config, observation, result, failure)

		attemptRecord := AttemptRecord{
			Number: number, Target: target, Repair: call.Repair != nil, Stage: stageOriginalGenerate,
			Branch: "original", ReasoningEffort: call.ReasoningEffort,
		}
		attemptRecord.setOutcome(result, classification, started, finished, max(0, config.Now().Sub(started)))
		record.Attempts = append(record.Attempts, attemptRecord)
		record.Diagnostics.Stage = attemptRecord.Stage
		emitProgress("run.progress", number, false)
		observation.finishAttempt(ObserverError(failure))
		if failure == nil {
			record.acceptProviderResult(result, number, target)
			record.writeCachedResult(ctx, invocation.Cache.Store, call.Observer, result, target, "generation")
			return record, nil
		}
		if number == config.Policy.MaxAttempts || !classification.Retryable {
			return record, failure
		}
		if err := record.waitBeforeRetry(ctx, call, classification, config); err != nil {
			return record, err
		}
		if err := executionContextError(ctx, config.Now()); err != nil {
			return record, err
		}
	}
}

func newCallRecord(invocation Invocation, target ExecutionTarget, origin Origin) CallRecord {
	return CallRecord{
		CallID: invocation.CallID, TraceID: invocation.TraceID, SelectedTarget: target, GenerationTarget: target, Branch: "original",
		Origin:       origin,
		ResultSource: ResultSource{Kind: ResultSourceNone},
		Accounting:   Accounting{Result: accounting.EmptyLedger(), Provider: accounting.EmptyLedger()},
		Attempts:     []AttemptRecord{},
		Cache:        CacheFacts{Mode: invocation.Cache.Mode, Status: "skipped", Version: invocation.Cache.Version},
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

// Preserve effect-owned uncertainty while the logical context still determines
// cancellation/deadline classification. A local stop is not a remote outcome.
func executionContextFailure(failure, contextErr error) error {
	if inferenceUnconfirmed(failure) {
		if errors.Is(failure, contextErr) {
			return failure
		}
		return errors.Join(contextErr, failure)
	}
	return contextErr
}

func inferenceUnconfirmed(failure error) bool {
	var uncertain interface{ InferenceUnconfirmed() bool }
	var provider *retry.ProviderError
	return (errors.As(failure, &uncertain) && uncertain.InferenceUnconfirmed()) ||
		(errors.As(failure, &provider) && provider.Code == "execution_unconfirmed")
}

func prepareOperation(ctx context.Context, executor Executor, binding ResolvedConnection, call Call) (PreparedOperation, error) {
	// ProviderCall is a public alias. Keep its fields source-compatible while
	// keeping credentials for other targets and runtime callbacks out of the effect.
	call.Connections = nil
	call.Observer = nil
	call.Progress = nil
	call.ValidateStructured = nil
	prepared, err := executor.Prepare(ctx, binding.Connection, binding.Credential, call)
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

func acceptedOutput(output any) bool {
	if output == nil {
		return false
	}
	if text, ok := output.(string); ok {
		return strings.TrimSpace(text) != ""
	}
	return true
}

func accountingProviderError() *retry.ProviderError {
	return &retry.ProviderError{Err: errors.New("provider accounting is invalid"), Code: "ACCOUNTING_INVALID", Category: retry.CategoryOther}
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

func providerParseOutput(err error) string {
	var providerError *retry.ProviderError
	if errors.As(err, &providerError) && providerError.Category == retry.CategoryParse {
		return providerError.RawResponse
	}
	return ""
}

func (record *CallRecord) captureParseFailureResponse(raw string) {
	if len(record.ParseFailureResponse) > 0 || raw == "" {
		return
	}
	record.ParseFailureResponse, _ = json.Marshal(map[string]string{
		"schemaVersion": "harden-llm.parse-failure.v1",
		"rawResponse":   raw,
	})
}

func resolveAttemptCost(ledger Ledger, connection Connection) (accounting.Cost, error) {
	if connection.Pricing == nil || ledger.Cost.Source == "reported" {
		return ledger.Cost, nil
	}
	return accounting.ResolveCost(ledger.Usage, *connection.Pricing, nil)
}
