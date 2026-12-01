package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/retry"
)

type attemptObservation struct {
	attemptContext context.Context
	finishAttempt  func(error)
	finishProvider func(bool, error)
}

// The caller finishes the provider and attempt observations at their own
// admission and classification boundaries.
func (progress *progressEmitter) dispatch(ctx context.Context, executor Executor, prepared PreparedOperation, call Call, target ExecutionTarget, number int, emit func()) (ProviderResult, error, attemptObservation) {
	observation := attemptObservation{attemptContext: ctx, finishAttempt: func(error) {}, finishProvider: func(bool, error) {}}
	if call.Observer != nil {
		observation.attemptContext, observation.finishAttempt = call.Observer.StartAttempt(ctx, target, call.CallType, number)
		ctx, observation.finishProvider = call.Observer.StartProvider(observation.attemptContext, target, call.CallType)
	}
	prepared.StreamProgress = progress.streamCallback(emit)
	result, err := executor.Execute(ctx, prepared)
	progress.activeStream = nil
	return result, err, observation
}

func (record *CallRecord) accountAttempt(accumulator *accounting.ProviderAccumulator, connection Connection, result *ProviderResult, failure error) error {
	record.Diagnostics.addStream(result.Stream)
	result.Accounting = normalizedLedger(result.Accounting)
	if result.ProviderDispatched {
		cost, err := resolveAttemptCost(result.Accounting, connection)
		if err != nil {
			failure = combineAccountingFailure(failure)
		} else {
			result.Accounting.Cost = cost
		}
	}
	if err := accumulator.Observe(result.ProviderDispatched, result.Accounting); err != nil {
		failure = combineAccountingFailure(failure)
	}
	record.Accounting.Provider = accumulator.Ledger()
	return failure
}

// finalizeAttempt preserves the provider outcome on its span while the logical
// attempt follows the parent deadline after accounting and admission.
func (record *CallRecord) finalizeAttempt(ctx context.Context, config retry.Config, observation attemptObservation, result ProviderResult, failure error, number int, needsRepairInput bool) (error, retry.Classification, string) {
	var raw, repairInput string
	if failure != nil && retry.Classify(failure, config.Policy).Category == retry.CategoryParse && !inferenceUnconfirmed(failure) {
		var provider *retry.ProviderError
		if errors.As(failure, &provider) {
			raw = provider.RawResponse
		}
		if raw == "" {
			raw = result.AssistantText
		}
		repairInput = raw
		// A partial value from a custom executor can supply the repair input.
		// Its serialization cannot identify the original provider text.
		if needsRepairInput && raw == "" && result.Output != nil && executionContextError(ctx, config.Now()) == nil {
			encoded, err := json.Marshal(result.Output)
			if err != nil {
				// MarshalJSON is an injected effect. Its error must not
				// advance the provider recovery plan.
				failure = &retry.ProviderError{Err: err, Code: "REPAIR_INPUT_ENCODING", Category: retry.CategoryOther}
			} else {
				repairInput = string(encoded)
			}
		}
	}
	observation.finishProvider(result.ProviderDispatched, ObserverError(failure))
	record.AssistantText = ""
	if failure != nil {
		// Partial output from a failed provider is diagnostic evidence. A
		// successful result is published only after the logical stop check.
		record.AssistantText = result.AssistantText
	}
	if contextErr := executionContextError(ctx, config.Now()); contextErr != nil {
		failure = executionContextFailure(failure, contextErr)
	}
	classification := retry.Classify(failure, config.Policy)
	if inferenceUnconfirmed(failure) {
		classification.Retryable = false
	} else if classification.Category == retry.CategoryParse && raw != "" && record.ParseFailureEvidence.Attempt == 0 {
		record.ParseFailureEvidence = ParseFailureEvidence{Attempt: number, RawResponse: raw}
	}
	return failure, classification, repairInput
}

func admitProviderResult(ctx context.Context, connection Connection, target ExecutionTarget, call Call, result *ProviderResult, prepared PreparedOperation) error {
	err := admitObservedResult(ctx, connection, target, call, result, call.Repair != nil, PermitsNativeResponse(prepared) && call.Repair == nil)
	var providerError *retry.ProviderError
	if err != nil && call.CallType == "structured" && !errors.As(err, &providerError) {
		return &retry.ProviderError{Err: err, Code: "STRUCTURED_SCHEMA", Category: retry.CategoryParse}
	}
	return err
}

func admitObservedResult(ctx context.Context, connection Connection, target ExecutionTarget, call Call, result *ProviderResult, repair, nativeEligible bool) error {
	if err := validateLedger(result.Accounting); err != nil {
		return err
	}
	if !acceptedOutput(result.Output, call.CallType == "structured") {
		return &retry.ProviderError{Err: errors.New("provider returned no accepted output"), Code: "OUTPUT_REQUIRED", Category: retry.CategoryOther}
	}
	if err := ValidateSearchResult(result.Search); err != nil {
		return &retry.ProviderError{Err: errors.New("provider search metadata is invalid"), Code: "SEARCH_INVALID", Category: retry.CategoryOther}
	}
	structured := call.CallType == "structured"
	if result.NativeResponse != nil && (!nativeEligible || !nativeAnswerMatches(*result, target.Protocol, structured)) {
		return invalidNativeAnswer()
	}
	if structured {
		finish := func(error) {}
		if call.Observer != nil {
			_, finish = call.Observer.StartValidation(ctx, connection, repair)
		}
		err := call.ValidateStructured(result.Output)
		finish(ObserverError(err))
		if err != nil {
			return err
		}
	}
	if result.AssistantText != "" && !matchesNativeText(result.Output, result.AssistantText, structured) {
		return invalidNativeAnswer()
	}
	return projectNativeSearch(result, target.Protocol)
}

func (diagnostics *Diagnostics) addStream(stream StreamDiagnostics) {
	diagnostics.ReceivedBytes += stream.ReceivedBytes
	diagnostics.EventCount += stream.EventCount
	diagnostics.OutputBytes += stream.OutputBytes
	diagnostics.OutputCodePoints += stream.OutputCodePoints
}

func (attempt *AttemptRecord) setOutcome(result ProviderResult, classification retry.Classification, started, finished time.Time, elapsed time.Duration) {
	startedUTC := started.UTC()
	attempt.ConnectionID = attempt.Target.ConnectionID
	attempt.ProviderUsed = result.ProviderDispatched
	attempt.DispatchObserved = result.ProviderDispatched
	attempt.Category = classification.Category
	attempt.Status = classification.Status
	attempt.Retryable = classification.Retryable
	attempt.Code = classification.Code
	attempt.Type = classification.Type
	attempt.ProviderRequestID = classification.ProviderRequestID
	attempt.StartedAt = &startedUTC
	attempt.FinishedAt = &finished
	attempt.Duration = elapsed
	attempt.Stream = result.Stream.attemptSnapshot()
}

func (stream StreamDiagnostics) attemptSnapshot() *StreamDiagnostics {
	if stream.ReceivedBytes > 0 || stream.EventCount > 0 || stream.OutputBytes > 0 || stream.OutputCodePoints > 0 || stream.TerminalState != "" {
		return &stream
	}
	return nil
}

func (record *CallRecord) waitBeforeRetry(ctx context.Context, call Call, classification retry.Classification, config retry.Config) error {
	attempt := &record.Attempts[len(record.Attempts)-1]
	delay := retry.Delay(attempt.Number, classification.RetryAfter, config.Policy.Backoff, config.Random())
	if deadline, ok := ctx.Deadline(); ok && delay >= deadline.Sub(config.Now()) {
		return context.DeadlineExceeded
	}
	attempt.Delay = delay
	started := config.Now()
	err := waitForRetry(ctx, call.Observer, attempt.Target, call.CallType, classification, delay, config.Wait)
	actual := max(config.Now().Sub(started), 0)
	record.Diagnostics.TotalActualWait += actual
	attempt.WaitDiagnostics = &WaitDiagnostics{
		Reason: string(classification.Category), Planned: delay,
		Actual: actual, RetryAfter: classification.RetryAfter,
	}
	return err
}
