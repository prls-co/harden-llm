package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

const (
	stageOriginalGenerate       = "original.generate"
	stageOriginalRepairInitial  = "original.repair.initial"
	stageOriginalRepairEscalate = "original.repair.escalation"
	stageRerunGenerate          = "rerun.generate"
	stageRerunRepairInitial     = "rerun.repair.initial"
	stageRerunRepairEscalate    = "rerun.repair.escalation"
)

type recoveryStage struct {
	name   string
	branch string
	target *retry.RecoveryTarget
	repair bool
}

type generationBranch struct {
	binding ResolvedConnection
	call    Call
	target  ExecutionTarget
	history []RepairHistoryEntry
	search  *SearchResult
}

type plannedWork struct {
	stage       recoveryStage
	binding     ResolvedConnection
	call        Call
	target      ExecutionTarget
	prepared    PreparedOperation
	lastAttempt int
}

type recoveryPlan struct {
	now        func() time.Time
	executor   Executor
	baseCall   Call
	invocation Invocation
	policy     retry.Policy
}

func executeRecoveryPlan(ctx context.Context, executor Executor, call Call, config retry.Config, invocation Invocation) (record CallRecord, err error) {
	selected := targetFromConnection(invocation.Binding.Connection, call.ModelID)
	ctx, finishRuntime := startRuntime(ctx, call.Observer, selected, call.CallType)
	defer func() { finishRuntime(ObserverError(err)) }()
	record = newCallRecord(invocation, selected, call.Origin)
	if err := executionContextError(ctx, config.Now()); err != nil {
		record.StopReason = stopReasonFor(err)
		return record, err
	}
	if invocation.Cache.Mode != cachekey.ModeOff && invocation.Cache.Store == nil {
		return record, errors.New("runtime cache is required when cache mode is active")
	}
	startedAt := config.Now()
	record.startTiming(ctx, startedAt)
	plan := recoveryPlan{now: config.Now, executor: executor, baseCall: call, invocation: invocation, policy: config.Policy}
	stages := recoveryStages(config.Policy)
	var work plannedWork
	progress := newProgressEmitter(ctx, call, config, &record, startedAt)
	emit := func(eventType string, attempt int, terminal bool) {
		progress.emit(ProgressSnapshot{
			Type: eventType, Stage: work.stage.name, Branch: work.stage.branch, ConnectionID: work.binding.Connection.ID,
			ReasoningEffort: work.call.ReasoningEffort, Attempt: attempt, Terminal: terminal,
		})
	}
	defer func() {
		record.finishDiagnostics(config, startedAt, err)
		if work.stage.name != "" {
			record.Diagnostics.Stage = work.stage.name
			emit("run.terminal", work.lastAttempt, true)
		}
	}()

	work, err = plan.prepare(ctx, stages[0], generationBranch{}, 1)
	if err != nil {
		return record, err
	}
	branch := work.generation()
	if err := record.beginBranch(work); err != nil {
		return record, err
	}
	// A cache hit has the same start event and correlation IDs as a provider run.
	emit("run.started", 0, false)
	if served, err := record.lookupCache(ctx, invocation.Cache.Store, branch.binding.Connection, branch.target, work.call, work.prepared, config.Now); served || err != nil {
		return record, err
	}
	// A generation cache hit is authoritative even if its historical producer
	// is retired. Validate enabled leaves before the first dispatch on a miss.
	if err := validateRecoveryTargets(config.Policy); err != nil {
		return record, &ConfigurationError{Err: err}
	}

	providerAccumulator := accounting.NewProviderAccumulator()
	stageIndex := 0
	for attempt := 1; ; attempt++ {
		emit("run.progress", attempt-1, false)
		if err := executionContextError(ctx, config.Now()); err != nil {
			return record, err
		}
		started := config.Now().UTC()
		result, failure, observation := progress.dispatch(ctx, executor, work.prepared, work.call, work.target, attempt, func() {
			emit("run.progress", attempt, false)
		})
		finished := config.Now().UTC()
		failure = record.accountAttempt(&providerAccumulator, work.binding.Connection, &result, failure)
		if failure == nil {
			if work.stage.repair {
				result.Search = branch.search
			}
			failure = admitProviderResult(observation.attemptContext, work.binding.Connection, work.target, work.call, &result, work.prepared)
		}
		hasNext := stageIndex+1 < len(stages)
		needsRepairInput := hasNext && stages[stageIndex+1].repair && attempt < config.Policy.MaxAttempts
		failure, classification, previousOutput := record.finalizeAttempt(ctx, config, observation, result, failure, attempt, needsRepairInput)
		semanticParse := classification.Category == retry.CategoryParse && !inferenceUnconfirmed(failure)
		if semanticParse && hasNext {
			classification.Retryable = true
		}
		attemptRecord := work.attemptRecord(attempt, branch.history)
		attemptRecord.setOutcome(result, classification, started, finished, max(0, config.Now().Sub(started)))
		record.Attempts = append(record.Attempts, attemptRecord)
		work.lastAttempt = attempt
		emit("run.progress", attempt, false)
		observation.finishAttempt(ObserverError(failure))

		if failure == nil {
			record.acceptProviderResult(result, attempt, work.target)
			completedBy := "generation"
			if work.stage.repair {
				completedBy = "repair"
			}
			record.writeCachedResult(ctx, invocation.Cache.Store, call.Observer, result, branch.target, completedBy)
			return record, nil
		}
		if !semanticParse && !classification.Retryable {
			return record, failure
		}
		if attempt == config.Policy.MaxAttempts {
			record.StopReason = "attempts_exhausted"
			return record, failure
		}
		if !semanticParse {
			if err := record.waitBeforeRetry(ctx, work.call, classification, config); err != nil {
				return record, err
			}
			continue
		}
		if !hasNext {
			record.StopReason = "recovery_exhausted"
			return record, failure
		}
		if err := executionContextError(ctx, config.Now()); err != nil {
			return record, executionContextFailure(failure, err)
		}
		if !work.stage.repair {
			branch.search = result.Search
			if ValidateSearchResult(branch.search) != nil {
				branch.search = nil
			}
		}
		branch.history = append(branch.history, RepairHistoryEntry{
			Stage: work.stage.name, Attempt: attempt, Output: previousOutput, ValidationError: boundedError(failure),
		})
		next, err := plan.prepare(ctx, stages[stageIndex+1], branch, attempt+1)
		if err != nil {
			return record, err
		}
		stageIndex++
		work = next
		if !work.stage.repair {
			branch = work.generation()
			if err := record.beginBranch(work); err != nil {
				return record, err
			}
			if served, err := record.lookupCache(ctx, invocation.Cache.Store, branch.binding.Connection, branch.target, work.call, work.prepared, config.Now); served || err != nil {
				return record, err
			}
		}
	}
}

func (work plannedWork) generation() generationBranch {
	return generationBranch{binding: work.binding, call: work.call, target: work.target}
}

func (work plannedWork) attemptRecord(number int, history []RepairHistoryEntry) AttemptRecord {
	inputAttempts := make([]int, 0, len(history))
	for _, entry := range history {
		inputAttempts = append(inputAttempts, entry.Attempt)
	}
	return AttemptRecord{
		Number: number, Target: work.target, Repair: work.stage.repair, Stage: work.stage.name, Branch: work.stage.branch,
		TriggerAttempt: triggerAttempt(history), InputAttempts: inputAttempts, TransportRetryOf: work.lastAttempt,
		ReasoningEffort: work.call.ReasoningEffort,
	}
}

func (plan recoveryPlan) prepare(ctx context.Context, stage recoveryStage, branch generationBranch, attempt int) (plannedWork, error) {
	call, binding := plan.baseCall, plan.invocation.Binding
	call.Repair = nil
	if stage.repair {
		if stage.target.Source == "generation" {
			call, binding = branch.call, branch.binding
		}
		call.WebSearch = false
		if plan.baseCall.WebSearch {
			call.WebSearchTool = nil
			if len(call.Tools) == 0 && call.ToolChoice.Mode == "required" {
				call.ToolChoice = ToolChoice{}
			}
		}
		call.Repair = &RepairRequest{
			Attempt: attempt, MaxAttempts: plan.policy.MaxAttempts, Stage: stage.name, Branch: stage.branch,
			TargetSchema: append(json.RawMessage(nil), plan.baseCall.Schema...),
			History:      append([]RepairHistoryEntry(nil), branch.history...),
		}
	}
	if target := stage.target; target != nil && target.Source == "model" {
		if target.ConnectionID != "" {
			var ok bool
			binding, ok = plan.invocation.Connections[target.ConnectionID]
			if !ok {
				return plannedWork{}, &ConfigurationError{Err: errors.New("runtime recovery upstream is not configured")}
			}
		}
		call.ProviderOptions = cloneMap(target.ProviderOptions)
		if call.OptionProtocol == "" || target.ReasoningEffort != "" {
			call.ReasoningEffort = target.ReasoningEffort
		}
		if target.ModelID != "" {
			call.ModelID = target.ModelID
		}
	}
	prepared, err := prepareOperation(ctx, plan.executor, binding, call, plan.now)
	if err != nil {
		return plannedWork{}, err
	}
	return plannedWork{stage: stage, call: call, binding: binding, prepared: prepared, target: targetFromPrepared(binding.Connection, prepared)}, nil
}

func recoveryStages(policy retry.Policy) []recoveryStage {
	stages := []recoveryStage{{name: stageOriginalGenerate, branch: "original"}}
	stages = appendRepairStages(stages, "original", stageOriginalRepairInitial, stageOriginalRepairEscalate, policy.JSONRepair)
	if policy.Rerun != nil {
		stages = append(stages, recoveryStage{name: stageRerunGenerate, branch: "rerun", target: &policy.Rerun.Target})
		stages = appendRepairStages(stages, "rerun", stageRerunRepairInitial, stageRerunRepairEscalate, policy.Rerun.JSONRepair)
	}
	return stages
}

func appendRepairStages(stages []recoveryStage, branch, initial, escalation string, repair *retry.RepairPlan) []recoveryStage {
	if repair != nil {
		stages = append(stages, recoveryStage{name: initial, branch: branch, target: &repair.Initial, repair: true})
		if repair.Escalation != nil {
			stages = append(stages, recoveryStage{name: escalation, branch: branch, target: repair.Escalation, repair: true})
		}
	}
	return stages
}

// validateRecoveryTargets admits model overrides before the first dispatch.
// A target can select another configured connection as well as model options.
func validateRecoveryTargets(policy retry.Policy) error {
	for path, target := range policy.Targets {
		if err := target.Validate("recoveryPolicy."+path, path != "rerun.target"); err != nil {
			return err
		}
	}
	return nil
}

func triggerAttempt(history []RepairHistoryEntry) int {
	if len(history) == 0 {
		return 0
	}
	return history[0].Attempt
}

func boundedError(err error) string {
	value := strings.ToValidUTF8(err.Error(), "")
	if len(value) > 8<<10 {
		value = value[:8<<10]
	}
	return value
}

// ConfigurationError marks a failure in the configured connection or recovery target.
// Keep the underlying type and message available to existing API error mappers.
type ConfigurationError struct{ Err error }

func (e *ConfigurationError) Error() string { return e.Err.Error() }
func (e *ConfigurationError) Unwrap() error { return e.Err }

func stopReasonFor(err error) string {
	switch {
	case err == nil:
		return "succeeded"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	default:
		var providerError *retry.ProviderError
		if errors.As(err, &providerError) {
			switch providerError.Code {
			case "REPAIR_INPUT_LIMIT":
				return "repair_input_limit_exceeded"
			case "RESPONSE_TOO_LARGE":
				return "response_limit_exceeded"
			}
		}
		var config *ConfigurationError
		if errors.As(err, &config) {
			return "configuration_error"
		}
		return "terminal_error"
	}
}

func (record *CallRecord) beginBranch(work plannedWork) error {
	record.Branch, record.GenerationTarget = work.stage.branch, work.target
	if record.Cache.Mode == cachekey.ModeOff {
		return nil
	}
	hash, err := cachekey.Hash(work.prepared.Operation, record.Cache.Version)
	if err != nil {
		return err
	}
	record.Cache.OperationHash = hash
	if record.Branch == "original" {
		record.Cache.OriginalOperationHash = hash
	} else {
		record.Cache.RerunOperationHash = hash
	}
	return nil
}

func cloneMap(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	output := make(map[string]any, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}
