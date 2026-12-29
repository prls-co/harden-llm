package stateful

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/internal/runtime"
	"github.com/prls-co/harden-llm/stateful/admission"
)

type beforeDispatchKey struct{}

// WithBeforeDispatch registers a hook invoked strictly after CPA admission
// slot acquisition and before dialing upstream. Returning a non-nil error
// releases the slot as KindNeverDispatched with zero upstream POSTs.
func WithBeforeDispatch(ctx context.Context, fn func(context.Context) error) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, beforeDispatchKey{}, fn)
}

func beforeDispatchHook(ctx context.Context) func(context.Context) error {
	fn, _ := ctx.Value(beforeDispatchKey{}).(func(context.Context) error)
	return fn
}

type unconfirmedDispatchError struct{ error }

func (e unconfirmedDispatchError) Unwrap() error              { return e.error }
func (e unconfirmedDispatchError) InferenceUnconfirmed() bool { return true }

// IsInferenceUnconfirmed reports whether an error reflects an ambiguous or
// unconfirmed provider outcome that must never be automatically replayed.
func IsInferenceUnconfirmed(err error) bool {
	if err == nil {
		return false
	}
	var uncertain interface{ InferenceUnconfirmed() bool }
	var provider *hardenllm.ProviderError
	return (errors.As(err, &uncertain) && uncertain.InferenceUnconfirmed()) ||
		(errors.As(err, &provider) && provider.Code == "execution_unconfirmed")
}

// IsAdmissionTimeout reports whether a caller expired waiting for a CPA
// admission slot before any upstream dispatch occurred.
func IsAdmissionTimeout(err error) bool {
	var timeout interface{ AdmissionTimedOut() bool }
	return errors.As(err, &timeout) && timeout.AdmissionTimedOut()
}

// ClassifyDispatch is the single canonical post-dispatch outcome and
// uncertainty classifier shared by synchronous and batch execution.
func ClassifyDispatch(r hardenllm.ProviderResult, err error) (admission.Outcome, error) {
	if err == nil {
		return admission.Outcome{Kind: admission.KindCompleted}, nil
	}
	var p *hardenllm.ProviderError
	hasProvider := errors.As(err, &p)
	var retryAfter time.Duration
	if hasProvider && p.RetryAfter > 0 {
		retryAfter = p.RetryAfter
	}
	partial := r.AssistantText != "" || r.Stream.EventCount > 1 || r.Stream.OutputBytes > 0 || r.Stream.OutputCodePoints > 0

	makeUnconfirmed := func(cause error) (admission.Outcome, error) {
		var pe *hardenllm.ProviderError
		if errors.As(cause, &pe) {
			cp := *pe
			cp.Category = retry.CategoryOther
			cause = &cp
		}
		if !IsInferenceUnconfirmed(cause) {
			cause = unconfirmedDispatchError{error: cause}
		}
		return admission.Outcome{Kind: admission.KindUnconfirmed, RetryAfter: retryAfter}, cause
	}

	if IsInferenceUnconfirmed(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return makeUnconfirmed(err)
	}
	if hasProvider {
		switch {
		case isPolicyProviderError(p):
			cp := *p
			cp.Category = retry.CategoryOther
			return admission.Outcome{Kind: admission.KindPolicy}, &cp
		case isThrottleProviderError(p):
			if partial {
				return makeUnconfirmed(err)
			}
			return admission.Outcome{Kind: admission.KindRejected, RetryAfter: retryAfter}, err
		case p.Category == retry.CategoryNetwork || (p.Status == 0 && p.Category == ""):
			return makeUnconfirmed(err)
		case p.Category == retry.CategoryParse:
			return admission.Outcome{Kind: admission.KindCompleted}, err
		}
	}
	return admission.Outcome{Kind: admission.KindFailed, RetryAfter: retryAfter}, err
}

func isPolicyProviderError(p *hardenllm.ProviderError) bool {
	if p == nil {
		return false
	}
	if p.Status == 401 || p.Status == 403 {
		return true
	}
	switch p.Code {
	case "account_deactivated", "policy_violation", "insufficient_quota", "billing_hard_limit_reached", "billing_not_active":
		return true
	case "auth_unavailable":
		return p.RetryAfter <= 0
	default:
		return false
	}
}

func isThrottleProviderError(p *hardenllm.ProviderError) bool {
	if p == nil {
		return false
	}
	return p.Status == 429 || p.Code == "rate_limit_exceeded" || p.Code == "model_cooldown" || p.Code == "auth_unavailable"
}

func gateOrigin(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return ""
		}
		port = strconv.Itoa(n)
	}
	if u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host
}

type admissionExecutor struct {
	next   hardenllm.Executor
	gate   *admission.Gate
	origin string
	scope  string
	logger *slog.Logger
}

type gatePrepared struct{ operation hardenllm.PreparedOperation }

func (p gatePrepared) PermitsNativeResponse() bool {
	return runtime.PermitsNativeResponse(p.operation)
}

func (e admissionExecutor) Prepare(ctx context.Context, c hardenllm.ProviderConnection, k hardenllm.ProviderCredential, call hardenllm.ProviderCall) (hardenllm.PreparedOperation, error) {
	p, err := e.next.Prepare(ctx, c, k, call)
	if err == nil && gateOrigin(c.BaseURL) == e.origin {
		p.Opaque = gatePrepared{operation: p}
	}
	return p, err
}

func (e admissionExecutor) Execute(ctx context.Context, p hardenllm.PreparedOperation) (result hardenllm.ProviderResult, err error) {
	wrapped, managed := p.Opaque.(gatePrepared)
	if !managed {
		return e.next.Execute(ctx, p)
	}
	waitStart := time.Now()
	onWait := func(ws admission.WaitState) {
		if s := trackingSession(ctx); s != nil {
			s.AdmissionWait(ws.Reason, ws.NextAttemptAt)
		}
	}
	lease, err := e.gate.Acquire(ctx, e.scope, onWait)
	if err != nil {
		if errors.Is(err, admission.ErrDraining) {
			return result, &hardenllm.ProviderError{Status: 503, Category: retry.CategoryOther, Code: "admission_unavailable", Err: err}
		}
		if IsAdmissionTimeout(err) && e.logger != nil {
			e.logger.InfoContext(ctx, "CPA admission queue deadline exceeded", "admission_outcome", "queue_deadline_exceeded")
		}
		return result, err
	}
	queueMS := time.Since(waitStart).Milliseconds()
	outcome := admission.Outcome{Kind: admission.KindNeverDispatched}
	var started time.Time
	deadline, hasDeadline := ctx.Deadline()
	budgetMS := int64(0)
	if hasDeadline {
		budgetMS = max(0, time.Until(deadline).Milliseconds())
	}
	defer func() {
		if r := recover(); r != nil {
			outcome = admission.Outcome{Kind: admission.KindUnconfirmed}
			err = &hardenllm.ProviderError{Category: retry.CategoryOther, Code: "execution_unconfirmed", Err: errors.New("CPA invocation panicked")}
		}
		lease.Release(outcome)
		if e.logger != nil && !started.IsZero() {
			e.logDispatch(ctx, outcome, result, err, queueMS, time.Since(started).Milliseconds(), budgetMS, deadline, hasDeadline)
		}
	}()
	if hook := beforeDispatchHook(ctx); hook != nil {
		if hookErr := hook(ctx); hookErr != nil {
			return result, hookErr
		}
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	original := wrapped.operation
	original.Operation, original.StreamProgress = p.Operation, p.StreamProgress
	started = time.Now()
	dispatchedAt := started.UTC()
	result, err = e.next.Execute(ctx, original)
	if err == nil && hasDeadline && time.Now().After(deadline) {
		err = context.DeadlineExceeded
	}
	outcome, err = ClassifyDispatch(result, err)
	outcome.Dispatched = dispatchedAt
	return result, err
}

func (e admissionExecutor) logDispatch(ctx context.Context, outcome admission.Outcome, result hardenllm.ProviderResult, err error, queueMS, genMS, budgetMS int64, deadline time.Time, hasDeadline bool) {
	attrs := []any{
		"kind", outcome.Kind, "queue_ms", queueMS, "generation_ms", genMS,
		"generation_budget_ms", budgetMS, "retry_after_ms", outcome.RetryAfter.Milliseconds(),
		"headers_ms", result.Stream.HeadersMs, "first_output_ms", result.Stream.FirstOutputMs,
		"received_bytes", result.Stream.ReceivedBytes, "event_count", result.Stream.EventCount, "output_bytes", result.Stream.OutputBytes,
	}
	if hasDeadline {
		attrs = append(attrs, "generation_deadline", deadline.UTC().Format(time.RFC3339Nano))
	}
	if err != nil {
		code := "upstream_error"
		var pe *hardenllm.ProviderError
		if errors.As(err, &pe) && pe.Code != "" {
			code = pe.Code
		} else if errors.Is(err, context.DeadlineExceeded) {
			code = "provider_timeout"
		} else if errors.Is(err, context.Canceled) {
			code = "request_canceled"
		}
		attrs = append(attrs, "error_code", code)
	}
	if result.Stream.TransportErrorClass != "" {
		attrs = append(attrs, "error_class", result.Stream.TransportErrorClass, "error_phase", result.Stream.TransportErrorPhase)
	}
	if result.Stream.CorrelationID != "" {
		attrs = append(attrs, "stream_correlation_id", result.Stream.CorrelationID)
	}
	if result.Stream.LastEventAt != nil {
		attrs = append(attrs, "last_event_at", result.Stream.LastEventAt)
	}
	if result.Stream.LastOutputAt != nil {
		attrs = append(attrs, "last_output_at", result.Stream.LastOutputAt)
	}
	if result.Stream.TerminalState != "" {
		attrs = append(attrs, "terminal_state", result.Stream.TerminalState)
	}
	e.logger.InfoContext(ctx, "ordinary CPA dispatch observed", attrs...)
}
