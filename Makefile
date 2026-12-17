GO ?= go
GOFMT ?= gofmt
NODE ?= node
export GOPRIVATE ?= github.com/prls-co/prls-control-plane
# The canonical runner owns the integration service pool and selects the
# measured package caps; these variables remain available to downstream local
# wrappers but are not an independent scheduler.
INTEGRATION_PACKAGE_PARALLELISM ?= 1
RACE_PACKAGE_PARALLELISM ?= 1

.PHONY: format lint build validate-loki-schema test-static test-production-config test-unit test-parity test-integration test-integration-race test-api test-observability test-compose test-race test-vulnerability live-structured-call test-fast test-browser test-browser-compose test-release test-live benchmark-test-feedback verify

format:
	@unformatted="$$($(GOFMT) -l $$(find . -type f -name '*.go' -not -path './.git/*' -not -path './.codex/*'))"; \
	test -z "$$unformatted" || { echo "Unformatted Go files:"; echo "$$unformatted"; exit 1; }

lint:
	$(GO) vet ./...

build:
	$(GO) build ./...

validate-loki-schema:
	$(GO) run ./cmd/loki-schema-guard

test-static: validate-loki-schema
	$(GO) test -tags=live ./internal/providers/... ./internal/smoke/... ./internal/gateway/... -run '^$$'
	$(GO) test ./internal/testkit/... -count=1
	$(GO) test ./internal/integrationtest -run '^TestResourceReceipt' -count=1
	$(NODE) scripts/verify-parity-fixtures.mjs
	$(NODE) --test scripts/test/preview_policy_test.mjs scripts/test/production_config_test.mjs scripts/test/deployment_configuration_test.mjs scripts/test/proxy_reference_contract_test.mjs scripts/test/proxy_reference_cutover_test.mjs

test-production-config:
	$(NODE) --test scripts/test/production_config_compose_test.mjs

test-unit:
	$(GO) test ./... -count=1

test-parity:
	$(NODE) scripts/verify-parity-fixtures.mjs
	$(GO) test ./... -run 'Parity|Contract|Identity|Replay' -count=1

test-integration:
	$(NODE) scripts/run-test-tier.mjs --task go-integration

test-integration-race:
	$(NODE) scripts/run-test-tier.mjs --task go-integration-race

test-api:
	$(GO) test ./internal/gateway/... -count=1

test-observability:
	$(GO) test ./internal/runtime/... ./internal/gateway/... ./internal/deploytest/... ./internal/eval/... -count=1

test-compose:
	$(NODE) scripts/run-test-tier.mjs --task go-compose

test-race:
	$(GO) test -race -p=$(RACE_PACKAGE_PARALLELISM) ./... -count=1

test-vulnerability:
	$(GO) tool govulncheck ./...

live-structured-call:
	./scripts/harden-structured-call.sh

test-fast:
	$(NODE) scripts/run-test-tier.mjs --task fast

test-browser:
	$(NODE) scripts/run-test-tier.mjs --task browser --allow-browser

test-browser-compose:
	$(NODE) scripts/run-test-tier.mjs --task frontend-compose --allow-browser

test-release:
	$(NODE) scripts/run-test-tier.mjs --task release

test-live:
	$(NODE) scripts/run-test-tier.mjs --task live

benchmark-test-feedback:
	$(NODE) scripts/benchmark-test-feedback.mjs --mode baseline --warm-samples 5 --cold-samples 3 --seeds 104729,130363,155921 --output plans/evidence/harden-llm/test-feedback-latest.json

verify: format lint build test-static test-unit test-parity test-integration test-integration-race test-api test-observability test-race test-vulnerability
