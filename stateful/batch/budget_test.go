package batch

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-475

import (
	"context"
	"testing"
	"time"
)

func TestGenerationBudgetUniform300Seconds(t *testing.T) {
	t.Parallel()
	if DefaultGenerationBudget != 300*time.Second || MaximumGenerationBudget != 300*time.Second {
		t.Fatalf("unexpected budgets: default=%v max=%v, want 300s", DefaultGenerationBudget, MaximumGenerationBudget)
	}
	for _, tc := range []struct {
		ms      int64
		want    int64
		wantErr bool
	}{
		{0, 300000, false},
		{1, 1, false},
		{180000, 180000, false},
		{300000, 300000, false},
		{300001, 0, true},
		{900000, 0, true},
		{-1, 0, true},
	} {
		got, err := ResolveGenerationBudget(tc.ms)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ResolveGenerationBudget(%d) = (%d, %v), want (%d, err=%t)", tc.ms, got, err, tc.want, tc.wantErr)
		}
	}
	for _, tc := range []struct {
		ms   int64
		want time.Duration
	}{
		{0, 300 * time.Second},
		{1000, time.Second},
		{300000, 300 * time.Second},
		{300001, 0},
		{-1, 0},
	} {
		if got := generationBudget(Generation{TimeoutMS: tc.ms}); got != tc.want {
			t.Errorf("generationBudget(%d) = %v, want %v", tc.ms, got, tc.want)
		}
	}
}

func TestGenerationContextSeparatesJobAndCallDeadlines(t *testing.T) {
	t.Parallel()
	before := time.Now()
	ctx, cancel := generationContext(context.Background(), Generation{TimeoutMS: 300000}, before.Add(time.Hour))
	defer cancel()
	after := time.Now()
	deadline, _ := ctx.Deadline()
	if deadline.Before(before.Add(300*time.Second)) || deadline.After(after.Add(300*time.Second)) {
		t.Fatal("generation budget did not reach provider context")
	}
	jobDeadline := time.Now().Add(90 * time.Second)
	ctx, stop := generationContext(context.Background(), Generation{TimeoutMS: 300000}, jobDeadline)
	defer stop()
	actual, _ := ctx.Deadline()
	if !actual.Equal(jobDeadline) {
		t.Fatal("call extended the job deadline")
	}
	parent, cancelParent := context.WithDeadline(context.Background(), time.Now().Add(time.Second))
	defer cancelParent()
	ctx, done := generationContext(parent, Generation{TimeoutMS: 300000}, time.Now().Add(time.Hour))
	defer done()
	want, _ := parent.Deadline()
	actual, _ = ctx.Deadline()
	if !actual.Equal(want) {
		t.Fatal("generation replaced an earlier parent deadline")
	}
}
