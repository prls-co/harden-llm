package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/prls-co/harden-llm/internal/retry"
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

type recoveryStepAction uint8

const (
	actionFail recoveryStepAction = iota
	actionTransportRetry
	actionAdvanceStage
)

func executeRecoveryPlan(ctx context.Context, executor Executor, call Call, config retry.Config, invocation Invocation) (record CallRecord, err error) {
	selected := targetFromConnection(invocation.Binding.Connection, call.ModelID)
	ctx, finishRuntime := startRuntime(ctx, call.Observer, selected, call.CallType)
	defer func() { finishRuntime(err) }()
	record = newCallRecord(invocation, selected, call.Origin)
	if err := executionContextError(ctx, config.Now()); err != nil {
		record.StopReason = stopReasonFor(err)
		return record, err
	}
	if err := invocation.Cache.validateStore(); err != nil {
		return record, err
	}
	startedAt := config.Now()
	record.startTiming(ctx, startedAt)
	plan := recoveryPlan{now: config.Now, executor: executor, baseCall: call, invocation: invocation, policy: config.Policy}
	stages := recoveryStages(config.Policy)
	var work plannedWork
	run := newExecutionRun(ctx, executor, call, config, invocation, &record, startedAt)
	emit := func(eventType string, attempt int, terminal bool) {
		run.progress.emit(ProgressSnapshot{
			Type: eventType, Stage: work.stage.name, Branch: work.stage.branch, ConnectionID: work.binding.Connection.ID,
			ReasoningEffort: work.call.ReasoningEffort, Attempt: attempt, Terminal: terminal,
		})
	}
	defer func() {
		record.finishDiagnostics(config, startedAt, err)
		if work.stage.name != "" {
			record.Diagnostics.Stage = work.stage.name
			emit(ProgressRunTerminal, work.lastAttempt, true)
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
	emit(ProgressRunStarted, 0, false)
	if served, err := run.lookupCache(branch.binding.Connection, branch.target, work.call, work.prepared); served || err != nil {
		return record, err
	}
	// A generation cache hit is authoritative even if its historical producer
	// is retired. Validate enabled leaves before the first dispatch on a miss.
	if err := validateRecoveryTargets(config.Policy); err != nil {
		return record, &ConfigurationError{Err: err}
	}

	stageIndex := 0
	for attempt := 1; ; attempt++ {
		emit(ProgressRunProgress, attempt-1, false)
		if err := executionContextError(ctx, config.Now()); err != nil {
			return record, err
		}
		hasNext := stageIndex+1 < len(stages)
		needsRepairInput := hasNext && stages[stageIndex+1].repair && attempt < config.Policy.MaxAttempts
		outcome := run.runAttempt(attemptSpec{
			number:           attempt,
			connection:       work.binding.Connection,
			target:           work.target,
			call:             work.call,
			prepared:         work.prepared,
			recordTemplate:   work.attemptRecord(attempt, branch.history),
			inheritedSearch:  branch.search,
			inheritSearch:    work.stage.repair,
			needsRepairInput: needsRepairInput,
			allowParseNext:   hasNext,
			onStreamProgress: func() { emit(ProgressRunProgress, attempt, false) },
			onAttemptRecorded: func() {
				work.lastAttempt = attempt
				emit(ProgressRunProgress, attempt, false)
			},
		})
		if outcome.failure == nil {
			completedBy := CompletedByGeneration
			if work.stage.repair {
				completedBy = CompletedByRepair
			}
			run.completeWithResult(outcome.result, attempt, work.target, branch.target, completedBy)
			return record, nil
		}

		action, stopReason := decideRecoveryStep(attempt, config.Policy.MaxAttempts, hasNext, outcome.semanticParse, outcome.classification)
		switch action {
		case actionFail:
			if stopReason != "" {
				record.StopReason = stopReason
			}
			return record, outcome.failure
		case actionTransportRetry:
			if err := run.waitBeforeRetry(work.call, outcome.classification); err != nil {
				return record, err
			}
		case actionAdvanceStage:
			served, err := run.advanceStage(&plan, stages[stageIndex+1], attempt, outcome, &work, &branch)
			if served || err != nil {
				return record, err
			}
			stageIndex++
		}
	}
}

func decideRecoveryStep(attempt, maxAttempts int, hasNext, semanticParse bool, classification retry.Classification) (recoveryStepAction, string) {
	if !semanticParse && !classification.Retryable {
		return actionFail, ""
	}
	if attempt == maxAttempts {
		return actionFail, StopReasonAttemptsExhausted
	}
	if !semanticParse {
		return actionTransportRetry, ""
	}
	if !hasNext {
		return actionFail, StopReasonRecoveryExhausted
	}
	return actionAdvanceStage, ""
}

func (run *executionRun) advanceStage(plan *recoveryPlan, nextStage recoveryStage, attempt int, outcome attemptOutcome, work *plannedWork, branch *generationBranch) (bool, error) {
	if err := executionContextError(run.ctx, run.config.Now()); err != nil {
		return false, executionContextFailure(outcome.failure, err)
	}
	if !work.stage.repair {
		branch.search = outcome.result.Search
		if ValidateSearchResult(branch.search) != nil {
			branch.search = nil
		}
	}
	branch.history = append(branch.history, RepairHistoryEntry{
		Stage: work.stage.name, Attempt: attempt, Output: outcome.repairInput, ValidationError: boundedError(outcome.failure),
	})
	next, err := plan.prepare(run.ctx, nextStage, *branch, attempt+1)
	if err != nil {
		return false, err
	}
	*work = next
	if !work.stage.repair {
		*branch = work.generation()
		if err := run.record.beginBranch(*work); err != nil {
			return false, err
		}
		return run.lookupCache(branch.binding.Connection, branch.target, work.call, work.prepared)
	}
	return false, nil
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
		call.WebSearchInclude = nil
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
		call.ProviderOptions = maps.Clone(target.ProviderOptions)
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
	stages := []recoveryStage{{name: StageOriginalGenerate, branch: BranchOriginal}}
	stages = appendRepairStages(stages, BranchOriginal, StageOriginalRepairInitial, StageOriginalRepairEscalate, policy.JSONRepair)
	if policy.Rerun != nil {
		stages = append(stages, recoveryStage{name: StageRerunGenerate, branch: BranchRerun, target: &policy.Rerun.Target})
		stages = appendRepairStages(stages, BranchRerun, StageRerunRepairInitial, StageRerunRepairEscalate, policy.Rerun.JSONRepair)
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

func (e *ConfigurationError) Error() string {
	if e == nil || e.Err == nil {
		return "runtime configuration error"
	}
	return e.Err.Error()
}

func (e *ConfigurationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func stopReasonFor(err error) string {
	switch {
	case err == nil:
		return StopReasonSucceeded
	case errors.Is(err, context.Canceled):
		return StopReasonCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return StopReasonDeadlineExceeded
	default:
		var providerError *retry.ProviderError
		if errors.As(err, &providerError) {
			switch providerError.Code {
			case "REPAIR_INPUT_LIMIT":
				return StopReasonRepairInputLimit
			case "RESPONSE_TOO_LARGE":
				return StopReasonResponseLimit
			}
		}
		var config *ConfigurationError
		if errors.As(err, &config) {
			return StopReasonConfigurationError
		}
		return StopReasonTerminalError
	}
}

func (record *CallRecord) beginBranch(work plannedWork) error {
	record.Branch, record.GenerationTarget = work.stage.branch, work.target
	return record.setGenerationHash(work.prepared.Operation, true)
}
