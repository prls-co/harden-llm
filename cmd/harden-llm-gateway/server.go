package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/internal/gateway"
	"github.com/prls-co/harden-llm/internal/gateway/httpapi"
	"github.com/prls-co/harden-llm/internal/redaction"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/prls-co/harden-llm/stateful/admission"
	"github.com/prls-co/harden-llm/stateful/batch"
)

const (
	startupTimeout        = 30 * time.Second
	httpReadHeaderTimeout = 5 * time.Second
	httpReadTimeout       = 15 * time.Second
	httpIdleTimeout       = 60 * time.Second
	httpShutdownMargin    = 5 * time.Second
	httpMaxHeaderBytes    = 32 << 10
	telemetryShutdownTime = 2 * time.Second
)

func runGatewayServer(ctx context.Context, stdout, stderr io.Writer, getenv func(string) string) (returnErr error) {
	return runGatewayRuntime(ctx, stdout, stderr, getenv, false)
}
func runGatewayRuntime(ctx context.Context, stdout, stderr io.Writer, getenv func(string) string, workerOnly bool) (returnErr error) {
	config, err := loadServerConfig(getenv)
	if err != nil {
		return err
	}
	if workerOnly && !config.batch.enabled {
		return errors.New("batch: worker requires HARDEN_LLM_BATCH_ENABLED=true")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	redactor := configurationRedactor(config)
	startupContext, cancelStartup := context.WithTimeout(ctx, startupTimeout)
	defer cancelStartup()
	release := config.release
	if release == "" {
		release = version
	}
	telemetryRuntime, err := gateway.NewTelemetryRuntime(startupContext, gateway.TelemetryRuntimeConfig{
		Endpoint: config.otelEndpoint, ServiceName: config.serviceName, Environment: config.environment,
		Release: release, Stdout: stdout, Stderr: stderr, Redactor: redactor,
	})
	if err != nil {
		return safeStartupError(redactor, "configure telemetry", err)
	}
	defer func() {
		shutdownContext, cancel := context.WithTimeout(context.Background(), telemetryShutdownTime)
		defer cancel()
		if shutdownErr := telemetryRuntime.Shutdown(shutdownContext); shutdownErr != nil && returnErr == nil {
			returnErr = safeStartupError(redactor, "shut down telemetry", shutdownErr)
		}
	}()
	pool, err := openReferencePool(startupContext, config.reference)
	if err != nil {
		telemetryRuntime.Logger().ErrorContext(startupContext, "reference storage configuration error", "code", "reference_configuration_error")
		pool = nil
	}
	if pool != nil {
		defer pool.Close()
	}
	presets, err := stateful.DefaultCatalog()
	if err != nil {
		return safeStartupError(redactor, "configure reference presets", err)
	}
	artifacts, artifactDiagnostic := referenceArtifacts(config.reference)
	jobs, activities, temporalClient, err := configureBatch(startupContext, config, pool, artifacts, telemetryRuntime)
	if err != nil {
		return safeStartupError(redactor, "configure durable batches", err)
	}
	if temporalClient != nil {
		defer temporalClient.Close()
	}
	var gate *admission.Gate
	var gateEndpoint string
	if config.batch.enabled {
		for _, connection := range config.connections {
			if connection.ID == config.batch.upstream {
				bp := config.batch.policy
				gate, err = admission.NewGate(admission.Policy{
					Concurrency: bp.Concurrency, Burst: bp.Burst, StartRate: bp.StartRate, MaximumRate: bp.MaximumRate,
					RefillEstimate: bp.RefillEstimate, WindowRequests: bp.WindowRequests, WindowDuration: bp.WindowDuration, RecoveryJitterMS: bp.RecoveryJitterMS,
				}, admission.Options{PoolID: config.batch.poolID})
				if err != nil {
					return safeStartupError(redactor, "configure CPA admission gate", err)
				}
				gateEndpoint = connection.BaseURL
			}
		}
	}
	service, err := stateful.NewService(stateful.Config{Gate: gate, GateEndpoint: gateEndpoint, Client: stateful.ClientOptions{
		Connections: config.connections, DefaultConnection: config.defaultConnection,
		EndpointPolicy: hardenllm.EndpointPolicy{
			AllowedHosts: config.allowedHosts, PrivateAllowedHosts: config.privateAllowedHosts,
			PrivateAllowlist: config.privateAllowlist,
		},
		WebSearch: stateful.WebSearchOptions{JinaAPIKey: config.jinaAPIKey},
		Logger:    telemetryRuntime.Logger(), TracerProvider: telemetryRuntime.TracerProvider(), MeterProvider: telemetryRuntime.MeterProvider(),
	}, Pool: pool, Presets: presets, Vault: config.reference.vault, History: stateful.HistoryConfig{Enabled: config.reference.historyEnabled}, CacheTTL: config.reference.cacheTTL, Artifacts: artifacts, ArtifactConfigurationError: artifactDiagnostic})
	if err != nil {
		return safeStartupError(redactor, "configure shared proxy client", err)
	}
	if workerOnly {
		worker, err := batch.NewWorker(temporalClient, config.batch.taskQueue, activities)
		if err != nil {
			return safeStartupError(redactor, "configure batch worker", err)
		}
		if err = worker.Start(); err != nil {
			return safeStartupError(redactor, "start batch worker", err)
		}
		defer worker.Stop()
		telemetryRuntime.Logger().InfoContext(ctx, "batch worker started", "namespace", config.batch.namespace, "task_queue", config.batch.taskQueue, "pool_id", config.batch.poolID)
		var failures <-chan error
		if owned, ok := worker.(interface{ Errors() <-chan error }); ok {
			failures = owned.Errors()
		}
		select {
		case <-ctx.Done():
			return nil
		case err := <-failures:
			return safeStartupError(redactor, "batch worker failed", err)
		}
	}
	telemetry, err := gateway.NewTelemetry(telemetryRuntime.TracerProvider(), telemetryRuntime.MeterProvider())
	if err != nil {
		return safeStartupError(redactor, "configure HTTP telemetry", err)
	}
	var accepting atomic.Bool
	var jobAPI httpapi.BatchService
	if jobs != nil {
		jobAPI = jobs
	}
	accepting.Store(true)
	api, err := httpapi.New(httpapi.Config{
		APIKeys: config.apiKeys, Service: service, Jobs: jobAPI, MaxRunDuration: config.maxRunDuration,
		Telemetry: telemetry, Logger: telemetryRuntime.Logger(),
		Readiness: []httpapi.ReadinessCheck{func(context.Context) error {
			if !accepting.Load() {
				return errors.New("gateway is draining")
			}
			return nil
		}},
	})
	if err != nil {
		return safeStartupError(redactor, "configure OpenAI HTTP API", err)
	}
	listener, err := (&net.ListenConfig{}).Listen(startupContext, "tcp", config.listenAddress)
	if err != nil {
		return safeStartupError(redactor, "listen", err)
	}
	defer listener.Close()
	serverContext, cancelServer := context.WithCancel(context.Background())
	defer cancelServer()
	server := &http.Server{
		Handler: api.Handler(), ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout: httpReadTimeout, WriteTimeout: 75 * time.Second,
		IdleTimeout: httpIdleTimeout, MaxHeaderBytes: httpMaxHeaderBytes,
		ErrorLog: log.New(io.Discard, "", 0), BaseContext: func(net.Listener) context.Context { return serverContext },
	}
	serveErrors := make(chan error, 1)
	go func() { serveErrors <- server.Serve(listener) }()
	telemetryRuntime.Logger().InfoContext(ctx, "gateway listening", "address", listener.Addr().String(), "environment", config.environment, "release", release)
	select {
	case serveErr := <-serveErrors:
		if errors.Is(serveErr, http.ErrServerClosed) {
			return nil
		}
		return safeStartupError(redactor, "serve HTTP", serveErr)
	case <-ctx.Done():
		accepting.Store(false)
		shutdownContext, cancelShutdown := context.WithTimeout(context.WithoutCancel(ctx), config.maxRunDuration+httpShutdownMargin)
		defer cancelShutdown()
		if err := server.Shutdown(shutdownContext); err != nil {
			cancelServer()
			_ = server.Close()
			return safeStartupError(redactor, "shut down HTTP", err)
		}
		cancelServer()
		serveErr := <-serveErrors
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return safeStartupError(redactor, "serve HTTP", serveErr)
		}
		return nil
	}
}

func configurationRedactor(config serverConfig) *redaction.Redactor {
	secrets := append([]string{config.jinaAPIKey, config.reference.credentialKey, config.reference.databaseURL, config.reference.artifactAccessKey, config.reference.artifactSecretKey}, config.apiKeys...)
	for _, connection := range config.connections {
		secrets = append(secrets, connection.APIKey)
		secrets = append(secrets, redaction.HeaderSecrets(connection.Headers, connection.Provider)...)
		for name := range connection.Headers {
			secrets = append(secrets, name)
		}
	}
	return redaction.New(secrets...)
}

func safeStartupError(redactor *redaction.Redactor, operation string, err error) error {
	if err == nil {
		return nil
	}
	message := err.Error()
	if redactor != nil {
		message = redactor.Text(message)
	}
	return fmt.Errorf("gateway: %s: %s", operation, message)
}
