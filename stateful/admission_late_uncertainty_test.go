package stateful

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-540.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/stateful/admission"
)

type scriptExecutor struct {
	calls   atomic.Int32
	execute func(context.Context, hardenllm.PreparedOperation) (hardenllm.ProviderResult, error)
}

func (s *scriptExecutor) Prepare(_ context.Context, _ hardenllm.ProviderConnection, _ hardenllm.ProviderCredential, _ hardenllm.ProviderCall) (hardenllm.PreparedOperation, error) {
	return hardenllm.PreparedOperation{}, nil
}

func (s *scriptExecutor) Execute(ctx context.Context, p hardenllm.PreparedOperation) (hardenllm.ProviderResult, error) {
	s.calls.Add(1)
	return s.execute(ctx, p)
}

func TestCPAAdmissionLateCompletionPreservesUncertainty(t *testing.T) {
	t.Parallel()
	gate, err := admission.NewGate(admission.DefaultPolicy(), admission.Options{PoolID: "late-pool"})
	if err != nil {
		t.Fatal(err)
	}
	native := &scriptExecutor{execute: func(ctx context.Context, _ hardenllm.PreparedOperation) (hardenllm.ProviderResult, error) {
		<-ctx.Done()
		return hardenllm.ProviderResult{Output: "late", AssistantText: "late", ProviderDispatched: true}, nil
	}}
	s, err := NewService(Config{
		Gate:         gate,
		GateEndpoint: "https://fixture.invalid/v1",
		Client: ClientOptions{
			Connections:       []hardenllm.Connection{{ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: "https://fixture.invalid/v1", APIKey: "fixture-private-key"}},
			DefaultConnection: "cpa",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.effects.Executor = native
	client, err := s.ClientForKey(strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	result, err := client.Call(ctx, hardenllm.Request{
		ModelID:        "gpt-6-luna",
		Messages:       []hardenllm.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
		CallType:       hardenllm.CallTypeText,
		RecoveryPolicy: hardenllm.DefaultRecoveryPolicy(),
	})
	if !errors.Is(err, context.DeadlineExceeded) || !IsInferenceUnconfirmed(err) || native.calls.Load() != 1 || gate.Snapshot().Active != 0 || result.Output != nil {
		t.Fatalf("late success lost uncertainty or leaked slot: calls=%d active=%d error=%v", native.calls.Load(), gate.Snapshot().Active, err)
	}
}
