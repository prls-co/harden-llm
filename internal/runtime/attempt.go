package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/retry"
)

type executionRun struct {
	ctx         context.Context
	executor    Executor
	config      retry.Config
	invocation  Invocation
	baseCall    Call
	record      *CallRecord
	progress    progressEmitter
	accumulator accounting.ProviderAccumulator
}

func newExecutionRun(ctx context.Context, executor Executor, baseCall Call, config retry.Config, invocation Invocation, record *CallRecord, startedAt time.Time) executionRun {
	return executionRun{
		ctx:         ctx,
		executor:    executor,
		config:      config,
		invocation:  invocation,
		baseCall:    baseCall,
		record:      record,
		progress:    newProgressEmitter(ctx, baseCall, config, record, startedAt),
		accumulator: accounting.NewProviderAccumulator(),
	}
}

type attemptSpec struct {
	number            int
	connection        Connection
	target            ExecutionTarget
	call              Call
	prepared          PreparedOperation
	recordTemplate    AttemptRecord
	inheritedSearch   *SearchResult
	inheritSearch     bool
	needsRepairInput  bool
	allowParseNext    bool
	setStageOnRecord  bool
	onStreamProgress  func()
	onAttemptRecorded func()
}

type attemptOutcome struct {
	result         ProviderResult
	failure        error
	classification retry.Classification
	repairInput    string
	semanticParse  bool
}

func (run *executionRun) runAttempt(spec attemptSpec) attemptOutcome {
	started := run.config.Now()
	result, failure, observation := run.dispatchAttempt(spec.prepared, spec.call, spec.target, spec.number, spec.onStreamProgress)
	finished := run.config.Now().UTC()
	failure = run.record.accountAttempt(&run.accumulator, spec.connection, &result, failure)
	if failure == nil {
		if spec.inheritSearch {
			result.Search = spec.inheritedSearch
		}
		failure = admitProviderResult(observation.attemptContext, spec.connection, spec.target, spec.call, &result, spec.prepared)
	}
	failure, classification, repairInput := run.finalizeAttempt(observation, result, failure, spec.number, spec.needsRepairInput)
	semanticParse := classification.Category == retry.CategoryParse && !inferenceUnconfirmed(failure)
	if semanticParse && spec.allowParseNext {
		classification.Retryable = true
	}
	attemptRecord := spec.recordTemplate
	attemptRecord.setOutcome(result, classification, started, finished, max(0, run.config.Now().Sub(started)))
	run.record.Attempts = append(run.record.Attempts, attemptRecord)
	if spec.setStageOnRecord {
		run.record.Diagnostics.Stage = attemptRecord.Stage
	}
	spec.onAttemptRecorded()
	observation.finishAttempt(failure)
	return attemptOutcome{
		result:         result,
		failure:        failure,
		classification: classification,
		repairInput:    repairInput,
		semanticParse:  semanticParse,
	}
}

func (run *executionRun) completeWithResult(result ProviderResult, number int, producer, generationTarget ExecutionTarget, completedBy string) {
	run.record.acceptProviderResult(result, number, producer)
	run.writeCachedResult(result, generationTarget, completedBy)
}

// The caller finishes the provider and attempt observations at their own
// admission and classification boundaries.
func (run *executionRun) dispatchAttempt(prepared PreparedOperation, call Call, target ExecutionTarget, number int, emit func()) (ProviderResult, error, attemptObservation) {
	providerCtx, observation := startAttemptObservation(run.ctx, call.Observer, target, call.CallType, number)
	prepared.StreamProgress = run.progress.streamCallback(emit)
	result, err := run.executor.Execute(providerCtx, prepared)
	run.progress.activeStream = nil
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
func (run *executionRun) finalizeAttempt(observation attemptObservation, result ProviderResult, failure error, number int, needsRepairInput bool) (error, retry.Classification, string) {
	var raw, repairInput string
	classification := retry.Classify(failure, run.config.Policy)
	if failure != nil && classification.Category == retry.CategoryParse && !inferenceUnconfirmed(failure) {
		var replacementErr error
		raw, repairInput, replacementErr = extractParseEvidence(run.ctx, run.config.Now, result, failure, needsRepairInput)
		if replacementErr != nil {
			failure = replacementErr
		}
		// Encoding repair input may call user code. Capture its outcome
		// before notifying observers, which cannot initiate a new attempt.
		classification = retry.Classify(failure, run.config.Policy)
	}
	observation.finishProvider(result.ProviderDispatched, failure)
	run.record.AssistantText = ""
	if failure != nil {
		// Partial output from a failed provider is diagnostic evidence. A
		// successful result is published only after the logical stop check.
		run.record.AssistantText = result.AssistantText
	}
	if contextErr := executionContextError(run.ctx, run.config.Now()); contextErr != nil {
		failure = executionContextFailure(failure, contextErr)
		classification = retry.Classify(failure, run.config.Policy)
	}
	if inferenceUnconfirmed(failure) {
		classification.Retryable = false
	} else if classification.Category == retry.CategoryParse && raw != "" && run.record.ParseFailureEvidence.Attempt == 0 {
		run.record.ParseFailureEvidence = ParseFailureEvidence{Attempt: number, RawResponse: raw}
	}
	return failure, classification, repairInput
}

func extractParseEvidence(ctx context.Context, now func() time.Time, result ProviderResult, failure error, needsRepairInput bool) (raw, repairInput string, replacementErr error) {
	var provider *retry.ProviderError
	if errors.As(failure, &provider) {
		raw = provider.RawResponse
	}
	if raw == "" {
		raw = result.AssistantText
	}
	// A partial value from a custom executor can supply the repair input.
	// Its serialization cannot identify the original provider text.
	if raw != "" || !needsRepairInput || result.Output == nil || executionContextError(ctx, now()) != nil {
		return raw, raw, nil
	}
	encoded, err := json.Marshal(result.Output)
	if err != nil {
		// MarshalJSON is an injected effect. Its error must not
		// advance the provider recovery plan.
		return "", "", &retry.ProviderError{Err: err, Code: "REPAIR_INPUT_ENCODING", Category: retry.CategoryOther}
	}
	return "", string(encoded), nil
}

type admissionPolicy struct {
	repair         bool
	nativeEligible bool
}

func admitProviderResult(ctx context.Context, connection Connection, target ExecutionTarget, call Call, result *ProviderResult, prepared PreparedOperation) error {
	policy := admissionPolicy{
		repair:         call.Repair != nil,
		nativeEligible: PermitsNativeResponse(prepared) && call.Repair == nil,
	}
	err := admitObservedResult(ctx, connection, target, call, result, policy)
	var providerError *retry.ProviderError
	if err != nil && call.CallType == CallTypeStructured && !errors.As(err, &providerError) {
		return &retry.ProviderError{Err: err, Code: "STRUCTURED_SCHEMA", Category: retry.CategoryParse}
	}
	return err
}

func admitObservedResult(ctx context.Context, connection Connection, target ExecutionTarget, call Call, result *ProviderResult, policy admissionPolicy) error {
	if err := validateLedger(result.Accounting); err != nil {
		return err
	}
	structured := call.CallType == CallTypeStructured
	if !acceptedOutput(result.Output, structured) {
		return providerContractError("OUTPUT_REQUIRED", "provider returned no accepted output")
	}
	if err := ValidateSearchResult(result.Search); err != nil {
		return providerContractError("SEARCH_INVALID", "provider search metadata is invalid")
	}
	if result.NativeResponse != nil && (!policy.nativeEligible || !nativeAnswerMatches(*result, target.Protocol, structured)) {
		return invalidNativeAnswer()
	}
	if structured {
		finish := startValidation(ctx, call.Observer, connection, policy.repair)
		err := call.ValidateStructured(result.Output)
		finish(err)
		if err != nil {
			return err
		}
	}
	if result.AssistantText != "" && !matchesNativeText(result.Output, result.AssistantText, structured) {
		return invalidNativeAnswer()
	}
	if err := validateNativeSearchCalls(result.NativeResponse, target.Protocol, result.Search); err != nil {
		return err
	}
	result.NativeResponse = stripNativeURLCitations(result.NativeResponse, target.Protocol)
	return nil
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

func (run *executionRun) waitBeforeRetry(call Call, classification retry.Classification) error {
	record, config := run.record, run.config
	attempt := &record.Attempts[len(record.Attempts)-1]
	delay := retry.Delay(attempt.Number, classification.RetryAfter, config.Policy.Backoff, config.Random())
	if deadline, ok := run.ctx.Deadline(); ok && delay >= deadline.Sub(config.Now()) {
		return context.DeadlineExceeded
	}
	attempt.Delay = delay
	started := config.Now()
	err := waitForRetry(run.ctx, call.Observer, attempt.Target, call.CallType, classification, delay, config.Wait)
	actual := max(config.Now().Sub(started), 0)
	record.Diagnostics.TotalActualWait += actual
	attempt.WaitDiagnostics = &WaitDiagnostics{
		Reason: string(classification.Category), Planned: delay,
		Actual: actual, RetryAfter: classification.RetryAfter,
	}
	return err
}
