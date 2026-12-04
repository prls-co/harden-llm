package gateway

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-031

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// This is a test-only watchdog for a bounded queue flood. It is deliberately
// generous because the release selector runs this process beside integration
// and frontend tasks; it detects synchronous exporter backpressure without
// turning shared-host scheduling into a throughput contract.
const telemetryFailureRecordingBudget = 10 * time.Second

func TestTelemetryFailureIsolation(t *testing.T) {
	const exporterSecret = "collector-export-secret"
	traceState := newBlockingExportState(exporterSecret)
	metricState := newBlockingExportState(exporterSecret)
	logState := newBlockingExportState(exporterSecret)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	telemetryRuntime, err := NewTelemetryRuntime(context.Background(), TelemetryRuntimeConfig{
		ServiceName: "harden-llm-gateway", Environment: "test", Release: "test",
		Stdout: &stdout, Stderr: &stderr,
		TraceExporter:  &blockingTraceExporter{state: traceState},
		MetricExporter: &blockingMetricExporter{state: metricState},
		LogExporter:    &blockingLogExporter{state: logState},
		ExportInterval: 10 * time.Millisecond,
		BatchInterval:  10 * time.Millisecond,
		ExportTimeout:  75 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	providerResult, callErr := failureIsolationProvider(ctx)
	if callErr != nil || providerResult != "stable-provider-result" {
		t.Fatalf("provider result changed by unavailable telemetry: %#v, %v", providerResult, callErr)
	}
	telemetryRuntime.Logger().InfoContext(ctx, "call completed", "call_id", "call-1", "outcome", "success")
	_, span := telemetryRuntime.TracerProvider().Tracer("failure-isolation-setup").Start(ctx, "setup")
	span.End()
	setupCounter, err := telemetryRuntime.MeterProvider().Meter("failure-isolation-setup").Int64Counter("failure_isolation.setup")
	if err != nil {
		t.Fatal(err)
	}
	setupCounter.Add(ctx, 1)

	for name, state := range map[string]*blockingExportState{
		"traces": traceState, "metrics": metricState, "logs": logState,
	} {
		select {
		case <-state.started:
		case <-time.After(time.Second):
			t.Fatalf("%s exporter did not start", name)
		}
	}

	// Hold all exporters in a timed-out delivery while filling more than twice
	// the configured queue. Recording must remain non-blocking and each export
	// batch must stay within the explicit process bounds.
	floodStarted := time.Now()
	tracer := telemetryRuntime.TracerProvider().Tracer("failure-isolation")
	logger := telemetryRuntime.Logger()
	counter, err := telemetryRuntime.MeterProvider().Meter("failure-isolation").Int64Counter("failure_isolation.events")
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < TelemetryQueueSize*2+1; index++ {
		_, span := tracer.Start(context.Background(), "queued-span")
		span.End()
		logger.Info("queued-log", "sequence_bucket", index%4)
		counter.Add(context.Background(), 1, metric.WithAttributes())
	}
	if elapsed := time.Since(floodStarted); elapsed > telemetryFailureRecordingBudget {
		t.Fatalf("telemetry recording blocked application work for %v", elapsed)
	} else {
		t.Logf("telemetry failure-isolation flood completed in %v", elapsed)
	}

	shutdownStarted := time.Now()
	shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), 2*time.Second)
	shutdownErr := telemetryRuntime.Shutdown(shutdownContext)
	cancelShutdown()
	if shutdownErr == nil {
		t.Fatal("shutdown succeeded despite unavailable exporters")
	}
	if elapsed := time.Since(shutdownStarted); elapsed > 2250*time.Millisecond {
		t.Fatalf("telemetry shutdown exceeded fixed budget: %v", elapsed)
	}
	for name, state := range map[string]*blockingExportState{
		"traces": traceState, "metrics": metricState, "logs": logState,
	} {
		if active := state.active.Load(); active != 0 {
			t.Errorf("%s exporter retained %d blocked calls after shutdown", name, active)
		}
		if batch := state.maxBatch.Load(); batch > TelemetryBatchSize {
			t.Errorf("%s batch size = %d, want <= %d", name, batch, TelemetryBatchSize)
		}
	}
	if !bytes.Contains(stderr.Bytes(), []byte("telemetry delivery failed")) {
		t.Fatalf("safe fallback was not reported: %s", stderr.String())
	}
	if bytes.Contains(stderr.Bytes(), []byte(exporterSecret)) || bytes.Contains(stdout.Bytes(), []byte(exporterSecret)) {
		t.Fatalf("telemetry failure leaked exporter details: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}

	secondStarted := time.Now()
	if secondErr := telemetryRuntime.Shutdown(context.Background()); !errors.Is(secondErr, shutdownErr) && secondErr.Error() != shutdownErr.Error() {
		t.Fatalf("idempotent shutdown error = %v, want %v", secondErr, shutdownErr)
	}
	if elapsed := time.Since(secondStarted); elapsed > 50*time.Millisecond {
		t.Fatalf("idempotent shutdown took %v", elapsed)
	}
}

func TestTelemetryShutdownCancelsBlockedExportsWhenDeadlineExpires(t *testing.T) {
	t.Run("cancels blocked and queued exports after caller deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			traceState := newBlockingExportState("trace-secret")
			metricState := newBlockingExportState("metric-secret")
			logState := newBlockingExportState("log-secret")
			var stdout, stderr bytes.Buffer
			telemetryRuntime, err := NewTelemetryRuntime(t.Context(), TelemetryRuntimeConfig{
				ServiceName: "harden-llm-gateway", Environment: "test", Release: "test",
				Stdout: &stdout, Stderr: &stderr,
				TraceExporter:  &blockingTraceExporter{state: traceState},
				MetricExporter: &blockingMetricExporter{state: metricState},
				LogExporter:    &blockingLogExporter{state: logState},
				ExportInterval: 10 * time.Millisecond,
				BatchInterval:  10 * time.Millisecond,
				ExportTimeout:  5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			cleanupTelemetryRuntime(t, telemetryRuntime)
			ctx := t.Context()
			telemetryRuntime.Logger().InfoContext(ctx, "blocked-log")
			_, span := telemetryRuntime.TracerProvider().Tracer("deadline-expiry").Start(ctx, "blocked-span")
			span.End()
			counter, err := telemetryRuntime.MeterProvider().Meter("deadline-expiry").Int64Counter("deadline_expiry.events")
			if err != nil {
				t.Fatal(err)
			}
			counter.Add(ctx, 1)

			states := map[string]*blockingExportState{
				"traces": traceState, "metrics": metricState, "logs": logState,
			}
			for name, state := range states {
				select {
				case <-state.started:
				case <-time.After(time.Second):
					t.Fatalf("%s exporter did not start", name)
				}
			}

			tracer := telemetryRuntime.TracerProvider().Tracer("deadline-expiry")
			for range TelemetryBatchSize * 2 {
				_, queued := tracer.Start(ctx, "queued-span")
				queued.End()
				telemetryRuntime.Logger().Info("queued-log")
			}

			traceState.blockShutdown = true
			metricState.blockShutdown = true
			logState.blockShutdown = true

			shutdownCtx, cancel := context.WithTimeout(ctx, 160*time.Millisecond)
			defer cancel()
			started := time.Now()
			shutdownErr := telemetryRuntime.Shutdown(shutdownCtx)
			elapsed := time.Since(started)
			if !errors.Is(shutdownErr, context.DeadlineExceeded) {
				t.Fatalf("expected caller deadline expiry, got err=%v", shutdownErr)
			}
			if elapsed != 160*time.Millisecond {
				t.Fatalf("virtual shutdown elapsed = %v, want 160ms", elapsed)
			}
			callsAtReturn := make(map[string]int64, len(states))
			for name, state := range states {
				if active := state.active.Load(); active != 0 {
					t.Fatalf("%s exporter retained %d blocked calls after shutdown deadline", name, active)
				}
				callsAtReturn[name] = state.calls.Load()
			}
			for name, state := range states {
				select {
				case <-state.shutdownDone:
				case <-time.After(time.Second):
					t.Fatalf("%s processor did not finish draining and shutting down", name)
				}
				if got := state.calls.Load(); got != callsAtReturn[name] {
					t.Fatalf("%s exporter received %d calls after shutdown cancellation, want %d", name, got, callsAtReturn[name])
				}
				if active := state.active.Load(); active != 0 {
					t.Fatalf("%s exporter retained %d active calls after worker shutdown", name, active)
				}
			}
		})
	})

	t.Run("completes queued exports when caller budget suffices", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			traceState := newBlockingExportState("trace-secret")
			traceState.release = release
			logState := newBlockingExportState("log-secret")
			logState.release = release
			metricState := newBlockingExportState("metric-secret")
			metricState.release = release
			telemetryRuntime, err := NewTelemetryRuntime(t.Context(), TelemetryRuntimeConfig{
				ServiceName: "harden-llm-gateway", Environment: "test", Release: "test",
				TraceExporter:  &blockingTraceExporter{state: traceState},
				MetricExporter: &blockingMetricExporter{state: metricState},
				LogExporter:    &blockingLogExporter{state: logState},
				ExportInterval: 10 * time.Millisecond,
				BatchInterval:  10 * time.Millisecond,
				ExportTimeout:  5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			cleanupTelemetryRuntime(t, telemetryRuntime)
			ctx := t.Context()
			telemetryRuntime.Logger().InfoContext(ctx, "queued-log")
			_, span := telemetryRuntime.TracerProvider().Tracer("budget-ok").Start(ctx, "queued-span")
			span.End()
			for name, state := range map[string]*blockingExportState{
				"traces": traceState, "logs": logState,
			} {
				select {
				case <-state.started:
				case <-time.After(time.Second):
					t.Fatalf("%s exporter did not start", name)
				}
			}
			time.AfterFunc(20*time.Millisecond, func() { close(release) })

			shutdownCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if err := telemetryRuntime.Shutdown(shutdownCtx); err != nil {
				t.Fatalf("expected clean shutdown within budget, got %v", err)
			}
			if traceState.succeeded.Load() == 0 || logState.succeeded.Load() == 0 {
				t.Fatalf("expected queued exports to succeed within budget: traces=%d logs=%d", traceState.succeeded.Load(), logState.succeeded.Load())
			}
		})
	})

	t.Run("starts all provider shutdowns concurrently when log shutdown blocks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			close(release)
			traceState := newBlockingExportState("trace-secret")
			traceState.release = release
			metricState := newBlockingExportState("metric-secret")
			metricState.release = release
			logState := newBlockingExportState("log-secret")
			logState.release = release
			logState.blockShutdown = true

			var stderr bytes.Buffer
			telemetryRuntime, err := NewTelemetryRuntime(t.Context(), TelemetryRuntimeConfig{
				ServiceName: "harden-llm-gateway", Environment: "test", Release: "test",
				Stderr:         &stderr,
				TraceExporter:  &blockingTraceExporter{state: traceState},
				MetricExporter: &blockingMetricExporter{state: metricState},
				LogExporter:    &blockingLogExporter{state: logState},
				ExportInterval: 10 * time.Millisecond,
				BatchInterval:  10 * time.Millisecond,
				ExportTimeout:  5 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			cleanupTelemetryRuntime(t, telemetryRuntime)
			ctx := t.Context()
			telemetryRuntime.Logger().InfoContext(ctx, "flushed-log")
			_, span := telemetryRuntime.TracerProvider().Tracer("concurrent-stop").Start(ctx, "flushed-span")
			span.End()

			started := time.Now()
			shutdownCtx, cancel := context.WithTimeout(ctx, 120*time.Millisecond)
			defer cancel()
			shutdownErr := telemetryRuntime.Shutdown(shutdownCtx)
			if !errors.Is(shutdownErr, context.DeadlineExceeded) {
				t.Fatalf("expected log shutdown deadline error, got %v", shutdownErr)
			}
			if elapsed := time.Since(started); elapsed != 120*time.Millisecond {
				t.Fatalf("virtual shutdown elapsed = %v, want 120ms", elapsed)
			}
			for name, state := range map[string]*blockingExportState{
				"metrics": metricState, "traces": traceState,
			} {
				select {
				case <-state.shutdownDone:
				default:
					t.Fatalf("%s shutdown did not complete", name)
				}
				if !state.shutdownCtxLive.Load() {
					t.Fatalf("%s shutdown received an already-expired context", name)
				}
			}
		})
	})
}

func cleanupTelemetryRuntime(t *testing.T, runtime *TelemetryRuntime) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_ = runtime.Shutdown(ctx)
	})
}

func failureIsolationProvider(context.Context) (string, error) {
	return "stable-provider-result", nil
}

type blockingExportState struct {
	secret          string
	started         chan struct{}
	start           sync.Once
	release         <-chan struct{}
	blockShutdown   bool
	shutdownCtxLive atomic.Bool
	shutdownDone    chan struct{}
	shutdownOnce    sync.Once
	calls           atomic.Int64
	active          atomic.Int64
	succeeded       atomic.Int64
	maxBatch        atomic.Int64
}

func newBlockingExportState(secret string) *blockingExportState {
	return &blockingExportState{
		secret:       secret,
		started:      make(chan struct{}),
		shutdownDone: make(chan struct{}),
	}
}

func (state *blockingExportState) shutdown(ctx context.Context) error {
	state.shutdownCtxLive.Store(ctx.Err() == nil)
	state.active.Add(1)
	defer func() {
		state.active.Add(-1)
		state.shutdownOnce.Do(func() { close(state.shutdownDone) })
	}()
	if !state.blockShutdown {
		return nil
	}
	<-ctx.Done()
	return fmt.Errorf("%s: %w", state.secret, ctx.Err())
}

func (state *blockingExportState) block(ctx context.Context, batchSize int) error {
	state.calls.Add(1)
	state.start.Do(func() { close(state.started) })
	state.active.Add(1)
	defer state.active.Add(-1)
	for current := state.maxBatch.Load(); int64(batchSize) > current; current = state.maxBatch.Load() {
		if state.maxBatch.CompareAndSwap(current, int64(batchSize)) {
			break
		}
	}
	if state.release != nil {
		select {
		case <-state.release:
			state.succeeded.Add(1)
			return nil
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", state.secret, ctx.Err())
		}
	}
	<-ctx.Done()
	return fmt.Errorf("%s: %w", state.secret, ctx.Err())
}

type blockingTraceExporter struct{ state *blockingExportState }

func (exporter *blockingTraceExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	return exporter.state.block(ctx, len(spans))
}
func (exporter *blockingTraceExporter) Shutdown(ctx context.Context) error {
	return exporter.state.shutdown(ctx)
}

type blockingMetricExporter struct{ state *blockingExportState }

func (*blockingMetricExporter) Temporality(kind sdkmetric.InstrumentKind) metricdata.Temporality {
	return sdkmetric.DefaultTemporalitySelector(kind)
}
func (*blockingMetricExporter) Aggregation(kind sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(kind)
}
func (exporter *blockingMetricExporter) Export(ctx context.Context, _ *metricdata.ResourceMetrics) error {
	return exporter.state.block(ctx, 1)
}
func (*blockingMetricExporter) ForceFlush(context.Context) error { return nil }
func (exporter *blockingMetricExporter) Shutdown(ctx context.Context) error {
	return exporter.state.shutdown(ctx)
}

type blockingLogExporter struct{ state *blockingExportState }

func (exporter *blockingLogExporter) Export(ctx context.Context, records []sdklog.Record) error {
	return exporter.state.block(ctx, len(records))
}
func (*blockingLogExporter) ForceFlush(context.Context) error { return nil }
func (exporter *blockingLogExporter) Shutdown(ctx context.Context) error {
	return exporter.state.shutdown(ctx)
}
