package runtime

import (
	"context"
	"slices"
	"time"

	"github.com/prls-co/harden-llm/internal/retry"
)

type progressEmitter struct {
	ctx          context.Context
	now          func() time.Time
	startedAt    time.Time
	record       *CallRecord
	report       func(ProgressSnapshot)
	runID        string
	maxAttempts  int
	sequence     uint64
	activeStream *StreamDiagnostics
}

func newProgressEmitter(ctx context.Context, call Call, config retry.Config, record *CallRecord, startedAt time.Time) progressEmitter {
	return progressEmitter{
		ctx: ctx, now: config.Now, startedAt: startedAt, record: record,
		report: call.Progress, runID: call.Context.RunID, maxAttempts: config.Policy.MaxAttempts,
	}
}

func (progress *progressEmitter) streamCallback(emit func()) func(StreamDiagnostics) {
	return func(snapshot StreamDiagnostics) {
		progress.activeStream = &snapshot
		emit()
	}
}

func (progress *progressEmitter) emit(event ProgressSnapshot) {
	if progress.report == nil {
		return
	}
	progress.sequence++
	record, now := progress.record, progress.now
	event.Sequence = progress.sequence
	event.RunID = progress.runID
	event.CallID = record.CallID
	event.TraceID = record.TraceID
	event.MaxAttempts = progress.maxAttempts

	var accountingSnapshot *Accounting
	if len(record.Attempts) > 0 {
		value := record.Accounting
		accountingSnapshot = &value
	}
	var effectiveTimeout *time.Duration
	if record.Diagnostics.EffectiveTimeout != nil {
		value := *record.Diagnostics.EffectiveTimeout
		effectiveTimeout = &value
	}

	totals := record.Diagnostics
	if activeStream := progress.activeStream; activeStream != nil {
		totals.addStream(*activeStream)
	}

	event.AttemptsUsed = len(record.Attempts)
	event.AttemptsRemaining = remainingAttempts(event.MaxAttempts, event.AttemptsUsed)
	event.ElapsedMs = max(now().Sub(progress.startedAt).Milliseconds(), 0)
	event.StopReason = record.StopReason
	event.ReceivedBytes = totals.ReceivedBytes
	event.EventCount = totals.EventCount
	event.OutputBytes = totals.OutputBytes
	event.OutputCodePoints = totals.OutputCodePoints
	event.LastActivity = now()
	event.EffectiveTimeout = effectiveTimeout
	event.Origin = record.Origin
	event.Attempts = cloneAttempts(record.Attempts)
	event.Accounting = accountingSnapshot

	if deadline, ok := progress.ctx.Deadline(); ok {
		remaining := max(deadline.Sub(now()).Milliseconds(), 0)
		event.DeadlineRemainingMs = &remaining
	}
	progress.report(event)
}

// cloneAttempts detaches every pointer and slice a progress callback can retain.
func cloneAttempts(attempts []AttemptRecord) []AttemptRecord {
	if len(attempts) == 0 {
		return nil
	}
	result := slices.Clone(attempts)
	for index := range result {
		attempt := &result[index]
		attempt.InputAttempts = slices.Clone(attempt.InputAttempts)
		attempt.StartedAt = clonePointer(attempt.StartedAt)
		attempt.FinishedAt = clonePointer(attempt.FinishedAt)
		attempt.WaitDiagnostics = clonePointer(attempt.WaitDiagnostics)
		if stream := clonePointer(attempt.Stream); stream != nil {
			stream.HeadersMs = clonePointer(stream.HeadersMs)
			stream.FirstEventMs = clonePointer(stream.FirstEventMs)
			stream.FirstOutputMs = clonePointer(stream.FirstOutputMs)
			stream.LastEventAt = clonePointer(stream.LastEventAt)
			stream.LastOutputAt = clonePointer(stream.LastOutputAt)
			attempt.Stream = stream
		}
	}
	return result
}

func clonePointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
