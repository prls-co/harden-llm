package batch

import (
	"context"
	"errors"
	"time"
)

const DefaultGenerationBudget = 300 * time.Second
const MaximumGenerationBudget = 300 * time.Second

func ResolveGenerationBudget(ms int64) (int64, error) {
	if ms < 0 || ms > MaximumGenerationBudget.Milliseconds() {
		return 0, errors.New("batch: invalid generation timeout")
	}
	if ms == 0 {
		return DefaultGenerationBudget.Milliseconds(), nil
	}
	return ms, nil
}

func generationBudget(g Generation) time.Duration {
	ms, err := ResolveGenerationBudget(g.TimeoutMS)
	if err != nil {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

func generationContext(parent context.Context, g Generation, jobDeadline time.Time) (context.Context, context.CancelFunc) {
	deadline := time.Now().Add(generationBudget(g))
	if jobDeadline.Before(deadline) {
		deadline = jobDeadline
	}
	return context.WithDeadline(parent, deadline)
}
