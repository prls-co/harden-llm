# Release Certification

The latest production qualification covers [single-egress CPA admission gate, embedded Temporal HLLMBatchJobV3 and explicit 180s/300s budgets](#2026-12-29-single-egress-cpa-admission-gate-embedded-temporal-hllmbatchjobv3-and-explicit-180s300s-budgets).

Repository completion: [CPA history, consumer fixtures and checkout closeout, November 4](../plans/implementation/cpa-repository-closeout-2026-11-04.md).

This document is the durable release summary for the 2026-07-13 v1 candidate,
its 2026-08-09 utility-llm parity refresh, the 2026-08-10 production
validation refresh, the 2026-08-16 merged production handoff, the
2026-08-18 P07.S09 parity/security deployment, the 2026-08-18 P07.S10
profile-catalog backfill deployment, and the 2026-08-19 P07.S10 runtime
credential correction and final application deployment. It also records the
2026-08-22 P07.S11-P07.S13 visual-topology, browser-fold, and workspace-draft
corrections, the P07.S14 reusable no-tabs widget deployment, and the P07.S15
profile-aware reasoning correction. It also records the P07.S16 runtime-parity
release, the P07.S17 hosted-run validation correction, and the P07.S18
multi-instance embedding implementation completed on 2026-08-23.
The resource-aware parallel test-feedback hierarchy then completed P07 merge,
deployment, and certification on 2026-08-24; its application-bearing release
is recorded separately from later launcher/test and documentation commits. The
shared PRLS observability routing was then merged through PR `#40` and deployed
as release `5b830904e7d7a2e7a0a8d7d271969e10c38397a1` on 2026-08-24.

The 2026-08-25 utility-informed embeddable-widget parity work is tracked
separately by `PLAN-HLLM-WIDGET-PARITY-001`. Its release identity and deployed
canary evidence are appended only after the merged SHA and promoted image
digest are independently verified; the existing release records above are not
retroactively relabeled.
Detailed command output belongs under ignored
`plans/evidence/harden-llm/<run-id>/`; secrets and live provider output never do.

## Parallel test-feedback release contract

Effective 2026-09-11, automatic development and scheduled checks are
browser-free. `make test-release` retains backend Compose certification but
excludes browser-containing frontend Compose and deployed canaries. Those
remain explicit user-authorized opt-ins. Routine changes deploy to isolated
branch previews, not production; see [branch environments](preview-environments.md).
The earlier measured checkpoints below retain their original evidence and
must not be interpreted as authorization to repeat browser/provider checks.

### Runner diagnostics and artifact retention

As of the 2026-09-21 resource-lifecycle work, each CLI selection writes an
atomic JSON report under ignored `tmp/test-feedback/runner-*.json` unless an
explicit `--output` path is supplied. Files are mode `0600` and capped at 2 MiB.
They retain task wall time, status/timeout, bounded redacted output previews,
resource cleanup outcomes, and—when Docker is selected—separate endpoint/daemon
identification, lock-wait, and stale-receipt-recovery timings. A pure selection
records those Docker-only timings as `null` and makes no Docker call. Reports
are diagnostic evidence, not a database or customer trace store.

The existing fast, integration, and browser-free release workflow jobs upload
matching reports with `if: always()` and a 14-day retention. If a hosted runner
is forcibly terminated before the supervisor can write its report, an absent
artifact is not a passing or complete report; durable resource receipts remain
the separate cleanup-recovery evidence. Browser and live-provider checks are
not enabled by this report change.

The synthetic gateway capacity suite is a separate manual workflow choice. It
accepts only `correctness`, `exploration`, or `holdout`, runs without provider
credentials, and uploads the bounded capacity summary inside its private runner
report. Its scripted-provider measurements are not production SLO or provider
certification; test/docs-only changes do not rebuild or redeploy application
images.

### Gateway image build and deployment (current lifecycle)

The active gateway lifecycle builds locally on the existing production Docker
host from an exact, release-gated application SHA, uses a never-reused
full-SHA local tag, and promotes through a gateway-scoped
`production-config` check/apply. There is no active GHCR publisher or registry
pull dependency. See `plans/gateway-image-build-deployment-spec.md`, its
KERs, and ADR-HLLM-028 for the specification, rollback, and retirement record.
The Dockerfile's OCI identity labels remain active because local candidate
checks consume them.

#### Historical GHCR publisher (retired)

The following records the one completed publisher implementation and
deployment; it is not an active procedure.

The gateway publisher was a separate manual, `main`-only workflow at
`.github/workflows/publish-gateway-image.yml`. Its read-only certification job
checked out the exact dispatch SHA and ran the existing browser-free
`make test-release`; only the dependent image job received `packages: write`.
The image was published to `ghcr.io/prls-co/harden-llm-gateway` with a unique
full-source-SHA/run/attempt tag, OCI source/revision/version labels, and
BuildKit max-mode provenance. Authentication used the job-scoped
`GITHUB_TOKEN`; no stored registry PAT was permitted.

GHCR's [first-publish default is private](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry), but the workflow also read back
package visibility and failed unless it was `private`. The retained
`gateway-image-publication.json` report records the source SHA, unique tag,
immutable digest, `linux/amd64` platform, provenance mode, run identity, and
verified package visibility; it contains no credentials, build logs, or
application data. The production deployment promoted the exact
`ghcr.io/prls-co/harden-llm-gateway@sha256:…` reference, not a mutable tag. In
the private production descriptor, `serviceImageOverrides.harden-llm-gateway`
selected that digest reference while `services.harden-llm-gateway.expectedImage`
recorded the pulled Docker image ID; `HARDEN_LLM_RELEASE` carried the exact
source SHA. The operator captured the prior descriptor and image before the
gateway-only scoped apply. Registry publication, production deployment, and
capacity certification remained separate evidence categories.

The first execution of this workflow was recorded below only after its hosted
release gate, private package, image digest/provenance, and production identity
were independently observed. The publisher's `make test-release` gate was
browser-free; browser and real-provider checks were not implied by its green
result.

### Historical certification contract

The implementation candidate is evaluated through the same manifest-owned
hierarchy used during development. `make test-fast` is the broad T0-T2 loop;
`make test-integration` and its race target cover T3 service boundaries;
`make test-browser` covers exactly two ordinary Chromium canaries; and
`make test-release` is the complete release candidate, including the existing
backend/Compose and frontend/Compose checks. The workflow delegates to those
targets and does not copy their task lists.

The KER records accepted reference-host budgets and phase evaluations. A
successful release requires TEST-055, zero failed/leaked task resources, and
redacted evidence. A deployed check is an application-bearing identity check,
not merely a health probe: TEST-056 compares the merged application release
with the frontend image/container, then verifies public probes, authenticated
widget behavior, one bounded configured-profile prompt, exact smoke-history
cleanup, and logout. The documentation-only closure commit is never presented
as the deployed application-bearing SHA.

P06 EVAL-007 is the accepted local release-candidate checkpoint. One warm
sample selected 25 manifest tasks and passed all of them with zero failures,
zero leaked resources, and two cleaned service-pool starts. The release graph
observed `233358 ms` critical-path wall time and `1165.16796875 MiB` peak RSS;
the result was recorded without a task-specific budget and did not alter the
accepted P00 ceilings. The measured command used the reference host's pinned
Elixir `1.20.2` / OTP `28.4.3` PATH. P07 remains responsible for hosted checks,
merged identity, deployment, and TEST-056 public certification.

## Provenance checkpoint

| Input | Certified value |
| --- | --- |
| Target implementation baseline | `a9fcb88104495479e6a7e63f66a5451573ea3bcd` plus the P07 closure commit |
| Source repository | `github.com/prls-co/utility-llm` |
| Captured source SHA | `09769424ca34b9d759e273a7e9dccf4fd00a5f6c` |
| Source package | `@prls-co/utility-llm` `0.14.6` |
| Current frontend parity source | `utility-llm` `5c0309e` / `0.15.0` |
| Current profile catalog source | `examples/react-trace-studio/llm-profile-catalog.json` at `utility-llm` `5c0309e2508dc5b7a87d0880c8d794123353c5b0`; SHA-256 `864552eb5e8bf63de590704ef65c2e45ad228e7cc15d4af048609e680348b2f9` |
| Current merged release | PR `#40` / `5b830904e7d7a2e7a0a8d7d271969e10c38397a1` (shared PRLS observability routing) |
| Security dependency remediation | `github.com/getkin/kin-openapi` `v0.144.0` |
| Parity manifest SHA-256 | `973f138211910fbe58deca867d1569adf2b9660b53e1441a3607570e1f2c98a6` |
| Langfuse release / commit | `v3.212.0` / `3a572984276dd2dc2f8f77f1b2aadb799aa17fdf` |
| Upstream Compose SHA-256 | `f4502f5240857cf9189113fe6c32837ec28f46699415f7efb4b59a6f16423741` |

The source worktree was clean during capture, and the capture script verified
that its checkout HEAD matched the recorded SHA. `README.md` and `specs/` were
explicitly excluded from the fixture slices. Fixtures used no live credentials
and are self-contained in this repository. The source contract gate passed;
the full source core manifest remains blocked by the unavailable local
`typescript/bin/tsc` dev dependency.
Langfuse image digests and resolution time are in `deploy/images.lock.json`.

## Toolchain checkpoint

- Go `1.26.6`; Node `22.22.0` for the parity capture; npm `9.2.0`.
- Docker `29.1.3`; Compose `2.40.3` on the original certification host.
- Current WSL refresh: Docker client/server `29.6.2`; Compose `v5.3.1`.
- `govulncheck` `1.6.0` with the official Go vulnerability database.
- Frontend builder: Elixir `1.20.2`, Erlang/OTP `28.4.3`, Phoenix `1.8.9`.
- Reference-host frontend/release commands must expose the pinned toolchain:
  `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH`.
- Frontend browser image: Docker CLI `29.5.2`, Compose `2.40.3`, Chromium/ChromeDriver `149.0.7827.53`.
- Phoenix LiveView `1.2.9` is the current exact security pin; ADR-HLLM-009 records the original `1.2.7` patch and this subsequent advisory-driven update.

## Phase execution log

| Phase | Release commit | Result |
| --- | --- | --- |
| P00 foundation/provenance | `3a3a231` | complete |
| P01 core runtime parity | `ce98643` | complete |
| P02 providers/security/projections | `2e574ad` | complete |
| P03 persistence/local identity | `3f5b5e4` | complete |
| P04 REST/OpenAPI gateway | `7282bb4` | complete |
| P05 observability | `6437d18` | complete |
| P06 production stack | `a516ffd` | complete |
| Frontend WEB-TEST-001..012 | `a9fcb88` | complete |
| P07 release closure | `2e6b026` | complete |
| utility-llm `0.14.6` parity refresh | `25e81a8` | complete |
| production CPA/LiveView refresh | `df69d93` | complete |
| merged production handoff/static CLI auth | `738d530` | complete |
| P07.S09 utility-llm frontend parity and Tempo parser correction | `2c1a34f` | complete; PR `#4` merged |
| P07.S10 utility-llm profile catalog and all-profile test parity | `527f86c` | complete; PR `#9` merged and deployed |
| P07.S10 runtime credential handling and UI error classification | `ab461d3` | complete; PR `#11` merged and deployed |
| P07.S10 final frontend/API contract deployment | `8f69e2b` | complete; PR `#12` merged and deployed |
| P07.S11 utility-aligned visual topology | `9f3741e` | complete; PR `#15` merged and deployed |
| P07.S12 browser fold event serialization correction | `31d3106` | complete; PR `#16` merged and deployed |
| P07.S13 workspace draft preservation for select events | `7c55266` | complete; PR `#17` merged and deployed |
| P07.S14 reusable no-tabs embedded profile widget | `9a57dcd` | implementation complete; PR `#19` merged and deployed |
| P07.S15 profile-aware reasoning capability guard | `d02bee8` | complete; PR `#22` merged, deployed, and verified by authenticated hosted browser |
| P07.S16 reusable no-tabs widget runtime parity | `314e343` | complete; PR `#24` merged and deployed |
| P07.S17 hosted run validation and provider-option parity | `b3a50ce` | complete; PR `#26` merged, deployed, and verified by authenticated hosted browser |
| P07.S18 multi-instance reusable widget embedding | `34eb380` | complete; PR `#28` merged, web deployed, public embedding browser and configured-profile smoke passed |
| kin-openapi security remediation | `2c1a34f` | complete; patched release `v0.144.0` |

## Final gate record

| Gate | Disposition |
| --- | --- |
| TEST-039 timeout policy | pass |
| TEST-017 current profile catalog parity | pass: exact 28-profile catalog, profile graph rules, pricing/reasoning, credential non-disclosure, every-profile text/structured preparation, concurrent missing-row backfill/custom-row preservation, and unconfigured-runtime handling |
| TEST-035 `make test-parity` | pass: 33 source-derived parity fixtures; every fixture has an executable semantic consumer or ADR-backed intentional-difference classification |
| TEST-036 `make verify` | pass: format, vet, build, static, unit, parity, Docker integration/integration-race, API, observability, unit race, and vulnerability gates |
| TEST-034 `make test-compose` | pass: fifteen production services plus the test-only provider, full correlation, and clean teardown in 598.138s |
| TEST-037 live providers | pass: OpenAI Responses text and contracted structured calls in 4.301s; no credential or live output persisted |
| TEST-038 live gateway lifecycle | pass in 82.838s against the public production origins: login, profile/model refresh, OpenAI Responses run, signed Garage artifact integrity/redaction, bundle export, Tempo/Prometheus/Loki/Langfuse correlation, and cleanup |
| Frontend format/compile/unit/audits | pass in the exact Elixir `1.20.2` / OTP `28.4.3` container with LiveView `1.2.9`: 68 tests, 3 excluded; format, warnings-as-errors, dependency, and Hex audits clean |
| WEB-TEST-011 browser | pass: two desktop/mobile Chromium workflows in 64.0s |
| WEB-TEST-012 Compose browser | historical pre-split pass: sixteen services, browser/recovery checks, runtime-image contract, and cross-runtime diagnostics in 285.3s |
| Production gateway image | pass: Docker-reported 28,319,041-byte image at `sha256:a3045cfb779751db762a79251118e4fe5e7f8eed4920a228b58d9d7a56b8338e`; embedded/OCI release `df69d93` |
| Production frontend image | pass: Docker-reported 47,625,486-byte OTP release at `sha256:4773e3eb086dea97c1f3e1fbfce46f9e09780e477cc7099b3c744501d8c1311c`; OCI release `df69d93`, runtime UID `10001`, and no Mix/Hex/Rebar/Node/npm/Go toolchain |
| Public frontend browser acceptance | pass: Chromium reached `/login`, rendered the operator form, and produced zero console errors after the hostname-scoped Cloudflare edge rule disabled Zaraz and RUM injection |
| Current production images | pass: gateway `28,331,329` bytes at `sha256:78dd6afd26b1f5151267e82acad507cc8ed3991da316061580109941a7152218`, frontend `47,625,486` bytes at `sha256:1f0d4ed9ea629688177b7ce92126a168d6675b776885192a301ebfd398ace4ed`; both OCI release `738d530`, frontend runtime UID `10001` |
| P07.S10 production gateway image | pass: container image `sha256:0a0a3acb2a75f3ca002596da68049ffd0dca052ffe01c657d86ab3cf77dfb91c`, OCI release `527f86c`, and container health `healthy` |
| P07.S10 production profile catalog | pass: authenticated `GET /api/v1/profiles` returned 30 rows: 28 unconfigured current presets and 2 existing configured profiles; existing rows were preserved |
| P07.S10 runtime correction | pass: merged PR `#11` deployed as OCI release `ab461d3`; gateway healthy, API `/healthz` and `/readyz` returned 200, fresh History read returned 6 prior records with no `CPA GPT-5.6 Luna` run, and no retry was issued |
| P07.S10 final application images | pass: gateway `sha256:1dc2f2037176633ec338b47d99254bcdc5f15bd773d65d9683eb2b76bc5e757b` and frontend `sha256:6d7df59edd51fa27267298ac62f4452b7704b89714feaa5fab3e54ad2b628235`; both OCI release `8f69e2b`, both healthy, public API/UI probes 200, and frontend OTLP exporter initialized after startup |
| P07.S09 frontend parity gates | pass: Phoenix 77 passed/3 excluded, browser 2 passed, `make verify`, and final post-upgrade `make test-compose` 183.924s (earlier parity run: 176.997s) |
| P07.S11-P07.S13 frontend closeout | pass: focused workspace/rendering suite 20 passed; full deterministic frontend suite 83 passed/3 excluded; Wallaby desktop/mobile workflow 2 passed in 99.3s; CodeQL and Go/JavaScript analyses passed on PR `#17` |
| P07.S12/P07.S13 real browser regressions | pass: deployed Playwright opened model, advanced-input, retry, history, output, request, and response folds; changing Reasoning and Cache preserved the selected profile; CPA GPT-5.6 Luna returned output; 29 profile cards exposed refresh/edit/delete and metadata; zero page errors |
| P07.S14 embedded widget gate | pass: PR `#19` merged as `9a57dcd`; pinned Phoenix suite 85 passed/3 excluded; desktop/mobile Chromium 2 passed in 102.4s; `make verify` passed; no tabs, nested profile folds, fallback/options behavior, credential staging, CRUD, and bundle delegation are covered |
| P07.S14 production frontend image | pass: image `sha256:f40cc5bf549f4fac3cdca15946004d80b9aba1fdec46a4629592770bb9b63fb5`, OCI release `9a57dcd`, container healthy; gateway remained healthy at release `8f69e2b` / `sha256:1dc2f2037176633ec338b47d99254bcdc5f15bd773d65d9683eb2b76bc5e757b` |
| P07.S14 public probes and API smoke | pass: three consecutive samples returned HTTP 200 for frontend `/healthz` and `/login`, API `/healthz` and `/readyz`; the real static-token structured API smoke also passed |
| P07.S15 profile-capability regression | pass locally: WEB-TEST-040, focused workspace/widget 18 passed, full Phoenix 86 passed/3 excluded, pinned desktop/mobile Chromium 2 passed, and the browser failure was reproduced as an unsupported reasoning option before the outbound CPA call |
| P07.S15 authenticated hosted browser recheck | pass: existing operator credentials, `CurlStructured`/CPA `gpt-5.6-luna`, all eight nested folds, no desktop/mobile overflow, successful real output, and request JSON without unsupported `reasoningEffort` |
| P07.S16 reusable widget runtime parity | pass: PR `#24` merged as `314e343`; searchable custom values, two-state cache, retry projection, nested upload namespaces, explicit profile-save gating, no tabs, all folds, and responsive behavior are covered by the deterministic/browser suites |
| P07.S17 hosted run boundary | pass: PR `#25` merged as `80397b8` added `formnovalidate` for optional nested profile fields; PR `#26` merged as `b3a50ce` stopped rejecting utility-compatible `max_tokens` provider options; authenticated hosted CPA run returned output with gateway HTTP 200 |
| P07.S17 production images | pass: web image `sha256:e8b057640e1dcc801d2b1e38276e7be6f1371e49565e5d2440a534a5aa60c6b7`; gateway image `sha256:526c1d7605050b4d7c0521663ff17dbe180b3728f85340001ef1cdfba0afda6`; both release `b3a50ce`, healthy |
| P07.S18 embedding implementation and regression gate | pass: PR `#28` merged as `34eb380`; WEB-TEST-043 deterministic coverage passed; focused workspace/embedding suite passed 21 tests; full deterministic frontend suite passed 89 tests with 4 excluded; isolated Chromium embedding workflow passed 1 test |
| P07.S18 deployed frontend image | pass: web image `sha256:9da0680b31ad75f0d5ac226def6fc2c81833fb73ec90f1f763143de765cc75dd`, OCI release `34eb380`, web container healthy; gateway remained healthy at `b3a50ce` / `sha256:526c1d7605050b4d7c0521663ff17dbe180b3728f85340001ef1cdfba0afda6a` |
| P07.S18 public embedding verification | pass: frontend `/healthz` and `/login`, API `/healthz` and `/readyz` returned HTTP 200; authenticated public Chromium opened both `/embed/llm` widgets, independent folds/cache, unique IDs, no tabs/overflow, and logged out successfully |
| P07.S18 configured-profile live smoke | pass: authenticated bounded text calls through the two configured profiles `CurlStructured` and `ShamanLiteLLM`; smoke history records were deleted before logout; the remaining 28 catalog presets stayed unconfigured |
| Tempo trace-ID normalization | pass: 31/32-character external IDs covered by regression tests; no timeout budget changed |
| kin-openapi security alerts | code fix pass: `v0.144.0` is the first patched release for both alerts and CodeQL Go/JavaScript checks passed; GitHub alert records remained open at final readback pending Dependabot rescan |

The 2026-08-09 refresh upgraded `google.golang.org/grpc` to `v1.83.0`, Bandit to
`1.12.4`, and Mint to `1.9.3`. `govulncheck` reports zero vulnerabilities in
called symbols or imported packages; its module inventory still contains one
uncalled vulnerability. The frontend dependency and Hex audits report no known
advisories or retired packages. TEST-038 used the deployed operator plus real
provider, Grafana, and Langfuse credentials; credential values and live provider
output were not persisted in this document or committed fixtures.

The 2026-08-18 closeout upgraded `github.com/getkin/kin-openapi` from
`v0.142.0` to `v0.144.0` to remediate the critical authentication-bypass and
medium validation-panic advisories. `govulncheck` reports zero called
vulnerabilities; its only remaining module-level result is the unmaintained
`golang.org/x/crypto/openpgp` package, which is not called and has no patched
version.

The patched dependency is present in merged `main` and both deployed
application images. GitHub's Dependabot API still reported the two historical
alert records as open at the final readback; this is scanner state awaiting its
next dependency-graph refresh, not an unpatched dependency in the release.

## Production deployment

| Surface | Production value |
| --- | --- |
| Release | frontend and gateway `5b830904e7d7a2e7a0a8d7d271969e10c38397a1` |
| Frontend | `https://harden-llm.prls.co` |
| API gateway | `https://harden-llm-api.prls.co` |
| Artifact endpoint | `https://harden-llm-artifacts.prls.co` |
| Grafana | `https://harden-llm-grafana.prls.co` |
| Langfuse | `https://harden-llm-langfuse.prls.co` |
| Cloudflare Tunnel | `koldun-harden-llm` / `b9686ab5-270b-4bd6-9aa7-a271c5a02f9d` |
| CPA upstream Tunnel | `shaman-cpa-current` / `a201ae9b-9b34-4544-8ffa-1a91b4b3b2e9` |
| Tunnel image | `cloudflare/cloudflared@sha256:e39ee8da81ad5e05d77f38d2f51c60ca51bf2a8450ac3abab50c17fdb91d91bf` (`2026.7.3`) |
| Origin | `koldun`, Docker `29.6.2`, Compose `v5.3.1` |

The sixteen application services and the dedicated tunnel connector use
restart policies and were running after deployment. Caddy remains the only
application ingress owner and binds host ports only on `127.0.0.1`; the tunnel
uses four outbound QUIC connections and validates Caddy's private CA. Exact
proxied CNAMEs route the five production hostnames to this tunnel. A
hostname-scoped Cloudflare Configuration Rule disables Zaraz and RUM only for
the frontend so Cloudflare does not inject scripts that conflict with the
application's strict Content Security Policy.

On 2026-08-10, the production `CurlStructured` profile was switched from
OpenAI `gpt-4o` to the canonical CPA Responses gateway at
`https://cpa.prls.co/v1` with model `gpt-5.4-mini`. CPA v7.2.80 was restored on
the active host, its Codex OAuth state was reauthenticated, and the public CPA
model catalog exposed the required model. A real Harden structured request
then passed with HTTP 200 and a strict JSON-schema result; live output and
credential values were not persisted here.

On 2026-08-15, the production `CurlStructured` default was updated to
`gpt-5.6-luna` through the same CPA endpoint. CPA's public model catalog
advertised the model, and a new real structured request completed successfully
in one attempt.

The frontend and gateway security/provider refresh was deployed as release
`df69d93`. The resulting public frontend and API health/readiness probes all
returned HTTP 200, and a post-restart structured request through the public
gateway completed in one attempt through `CurlStructured`.

On 2026-08-17, merged release `738d530` was promoted to the shaman origin from
clean worktree commit `5624397`, with immutable release labels on both
application images. The gateway and frontend containers, their dependent
services, and the observability stack all reported healthy. Public `/healthz`
and `/readyz` returned HTTP 200, the frontend redirected to `/login`, and a
real structured request completed in one attempt through CPA using
`gpt-5.6-luna`. The static bearer-token CLI path was used for that request.
The active `shaman-cpa` and `koldun-harden-llm` tunnels each have four current
connectors on shaman; local Harden containers and the obsolete local tunnel
container were stopped without deleting the fifteen retained named volumes.

On 2026-08-18, merged release
`2c1a34f9737dd50b6af387c449f63d9299b166d1` was deployed from clean local
`main` using the full Compose stack and the existing retained volumes. The
gateway image was `sha256:cd9d44a8b4dc0a939bffc3239271fadb2bb1c5534640b2c3fb43701421ff6f76`
and the frontend image was
`sha256:965b30420dcbe8f754bbac3682f9534090f3cb2164dbf37e1d698e76eda5d5fd`;
both carry the immutable release label
`2c1a34f9737dd50b6af387c449f63d9299b166d1`. Gateway, frontend, Caddy,
Collector, storage, databases, and observability services reported healthy.
Public API `/healthz` and `/readyz`, frontend `/healthz`, and `/login` all
returned HTTP 200.

The first deployment invocation inherited the checkout's development
`*.harden.localhost` hostnames, so Cloudflared returned HTTP 502 with an
origin TLS error. No code or data was lost. The deployment was corrected by
keeping the tunnel's private-PKI `internal` TLS mode while supplying the five
production `*.prls.co` hostnames; the subsequent Compose wait and public probes
passed.

On 2026-08-18, merged release `527f86c6a0def2b01d18d9d3c9b7ecd9a17c1fad`
(PR `#9`) was deployed from clean local `main` with the retained production
token owner. The gateway image digest was
`sha256:0a0a3acb2a75f3ca002596da68049ffd0dca052ffe01c657d86ab3cf77dfb91c`
and its OCI release label was `527f86c`. The gateway container and dependent
services reported healthy; public `/healthz` and `/readyz` both returned HTTP
200. The authenticated profile-list verification triggered the intended
owner-scoped backfill and returned 30 profiles: the exact 28 current
utility-llm presets as unconfigured plus the 2 existing configured profiles.

On 2026-08-19, merged release
`ab461d3e8cf2f77e8d1e9cc1bcc0e4bd8daa1492` (PR `#11`) was deployed from the
clean local `main` checkout with the retained production environment. The
gateway image ID was
`sha256:9107662665a3b76f6e412ff3cf48f9aca25e95f724fb2db981b71ed94c6cedd1`
and its OCI release label was `ab461d3`; the gateway container was healthy.
Public API `/healthz` and `/readyz`, frontend `/healthz`, and `/login` all
returned HTTP 200. A fresh authenticated History read returned the six prior
records and no `CPA GPT-5.6 Luna` run. No retry was issued while the prior run
outcome was ambiguous. The runtime correction and frontend classification are
covered by TEST-017 plus the translated Phoenix API/workspace tests; the
unconfigured Luna profile still requires an endpoint credential before any
provider execution is attempted.

On 2026-08-19, merged release
`8f69e2b3062dad0cf48a7e75e072575946fc07b4` (PR `#12`) deployed the final
OpenAPI/Phoenix contract correction. The gateway image ID was
`sha256:1dc2f2037176633ec338b47d99254bcdc5f15bd773d65d9683eb2b76bc5e757b`
and the frontend image ID was
`sha256:6d7df59edd51fa27267298ac62f4452b7704b89714feaa5fab3e54ad2b628235`;
both carried the immutable `8f69e2b` release label and reported healthy.
Three sustained public samples returned API `/readyz`, frontend `/healthz`,
and `/login` HTTP 200. The frontend exporter logged successful initialization
after the collector startup window, with no subsequent exporter errors.

On 2026-08-22, PR `#15` (`9f3741e`) aligned the visual topology with the
utility studio: compact cards, a single vertical Workspace stack, and in-flow
folds. PR `#16` (`31d3106`) corrected LiveView fold payload serialization by
using `phx-value-open`; PR `#17` (`7c55266`) merged field-local select events
into the current workspace draft so Reasoning and Cache changes no longer erase
the selected profile. Only the frontend was rebuilt: it deployed as
`sha256:3a8eb2bdc9096210a1c768c87d69c365fbe09b2f1b07d37c6c3d80b64263528d`
with label `7c55266`; the gateway remained at its healthy `8f69e2b` image.
The Compose wait passed, all four public probes returned HTTP 200, and the
authenticated hosted Playwright acceptance passed at desktop and mobile sizes.
It verified all 29 profile cards and their actions/metadata, inline editor and
delete cancellation, every workspace disclosure fold, no tabs/overflow/fixed
overlays, zero page errors, and one real `CPA GPT-5.6 Luna` prompt whose output
and request/response details rendered successfully.

Deployment-method divergence: direct SSH authentication to `shaman.prls.co`
was denied by the host's public-key policy, so the exact production Compose
deployment was executed through the already-authorized local Docker control
path on that host. No routing, image ownership, volume, or application-stack
boundary was changed by this access-path choice.

This is a single-origin deployment, not a high-availability topology. Current
availability is tied to the shaman Docker host, its network, and the active
Cloudflare connectors. Persistent Postgres, Garage, Langfuse, and observability
data live in named Docker volumes on shaman.

On 2026-08-22, merged PR `#19` (`9a57dcdeb48373cb7d8a8c46aa4670fa5e0095c2`)
was built from clean local `main` and deployed as the frontend-only release
`9a57dcd`. The frontend image is
`sha256:f40cc5bf549f4fac3cdca15946004d80b9aba1fdec46a4629592770bb9b63fb5`;
the gateway stayed at healthy release `8f69e2b`. The new frontend container
reported healthy, three public probe samples returned HTTP 200 for both
frontend endpoints and both API endpoints, and the static-token structured API
smoke passed. The pre-fix browser run exposed a profile capability mismatch. The
retained production environment already contains the operator email/password
needed for the follow-up; no new production account was created. P07.S15 carries
the profile-aware fix and final hosted verification.

Pre-publication P07.S15 evidence:

- WEB-TEST-040 passed. The focused workspace/widget suite passed 18 tests; the
  full deterministic Phoenix suite passed 86 tests with 3 excluded.
- The pinned Chromium desktop/mobile workflow passed 2 tests. The hosted
  diagnostic logged a 502 before any CPA request because `CurlStructured` had
  no reasoning map while the browser sent `reasoningEffort: "lowest"`; direct
  CPA and gateway requests without that unsupported field returned 200.
- The fix keeps the backend's strict unsupported-reasoning validation, derives
  the compact selector from profile capability metadata, and strips stale
  unsupported values at the server-side run boundary. No KER, timeout budget,
  provider policy, or related issue was created.

Final P07.S15 deployment evidence:

- PR `#21` merged the profile-aware capability guard as `93b7362`; the hosted
  replay then exposed one additional frontend-only edge: selecting a profile
  without a reasoning map attempted to persist an empty
  `reasoningByProfile` value. The gateway correctly rejected that invalid state
  with HTTP 400. PR `#22` merged as `d02bee8` and removes unsupported entries
  before state persistence; WEB-TEST-040 now covers this exact boundary.
- The correct production Compose project was rebuilt and updated at `d02bee8`.
  The frontend image is
  `sha256:a208f39bf3f61d706fdf1ad3bd17e2598795438bce92e7f2d3ab6953d7d0671f`;
  the gateway remains healthy at `8f69e2b` / image
  `sha256:1dc2f2037176633ec338b47d99254bcdc5f15bd773d65d9683eb2b76bc5e757b`.
  The web container is healthy and `/healthz`, `/login`, API `/healthz`, and
  API `/readyz` each returned HTTP 200.
- The authenticated hosted browser check used the existing production
  environment credentials, selected `CurlStructured` at CPA
  `https://cpa.prls.co/v1` with model `gpt-5.6-luna`, opened all eight main and
  nested folds, and completed a real prompt. Desktop width 1425 and mobile
  width 375 both reported zero horizontal overflow; the rendered request
  omitted `reasoningEffort`. No secret or live output was persisted.
- Deployment-method divergence: an initial build without the explicit
  `-p harden-llm` project flag created an isolated duplicate web project. It was
  removed immediately, along with only its newly-created temporary web-log
  volume; the retained production `harden-llm_harden-llm-web-logs` volume and
  all application data were left intact. The final build and update used the
  existing `harden-llm` project.
- P07.S15 is closed. It introduced no KER, timeout-budget, provider-policy, or
  API-ownership change, so no KER or related issue was created.

## Certified invariants

- The target runs without Firebase or the source repository.
- Provider candidates share one caller deadline, and each candidate's retry and repair path has one total-attempt budget.
- The gateway has one root library execution path and one OpenAPI contract.
- Harden LLM Postgres/Garage never share Langfuse Postgres/MinIO ownership.
- The Collector is the only Langfuse exporter and excludes Phoenix traces from
  Langfuse while retaining cross-runtime traces in Tempo.
- Telemetry and artifact failures cannot change a completed provider result.
- At the time of this recorded certification, Caddy was the only public-port owner in the effective Compose projects. The separate shared-owner transition is tracked in [`shared-caddy-adoption-plan.md`](../plans/shared-caddy-adoption-plan.md); until its production handoff is accepted, the production owner remains the deployed one.
- Phoenix stores bearer tokens only in its encrypted server-side vault on the
  retained frontend-session volume and never retries runs.

Accepted deviations are ADR-HLLM-001, ADR-HLLM-002, ADR-HLLM-008,
ADR-HLLM-009, ADR-HLLM-010, ADR-HLLM-011, ADR-HLLM-012, ADR-HLLM-013, and
ADR-HLLM-014, and ADR-HLLM-017. No other implementation drift is accepted.

The visual embedding boundary is intentional: Workspace and Profiles are
single-column, stable-root visual surfaces that can sit inside a host shell
without adopting tabs, a side rail, or an overlay. `ProfileWidgetComponent` is
the current functional reusable in-flow widget with optional `id_prefix`
namespacing and explicit host messages; the route layout remains only an
adapter around the LiveView behavior. P07.S15 adds a profile-capability guard
without changing the backend contract, and its authenticated hosted prompt
verification is complete at deployed release `d02bee8`.

## P07.S16 embedded widget runtime-parity follow-up

The post-certification utility comparison found practical differences in the
embedded widget even after the no-tabs topology was in place. This follow-up
implements the searchable custom-value controls, utility two-state cache
behavior with legacy `off` migration, saved-profile-to-gateway retry/repair
projection, namespaced main/nested bundle uploads, and the explicit profile-save
boundary for endpoint, credential, fallback, and identity changes.

The implementation is tracked by ADR-HLLM-014 and WEB-TEST-038 through
WEB-TEST-042. No KER or related issue was created: timeout, retry budget,
provider policy, API ownership, authentication, and deployment topology are
unchanged. Deterministic release and hosted browser evidence is recorded here
after the follow-up commit was published and deployed.

## P07.S17 hosted-run validation and provider-option parity

The first real browser submission after P07.S16 exposed two practical
boundaries that deterministic LiveView rendering did not exercise:

- The optional nested Escalation Model editor is rendered inside the outer run
  form. Its empty profile fields are intentionally required when that editor is
  used, but native browser validation treated them as required for every run and
  prevented `phx-submit` from firing. PR `#25` (`80397b8`) added
  `formnovalidate` to the actual Run Prompt submitter; server-side prompt/profile
  validation remains in force.
- The saved CPA profile's normal utility-compatible `defaultOptions` contains
  `max_tokens`. The gateway's prior generic secret-key scan classified any key
  containing `token` as a credential and returned HTTP 422 after the request
  reached `/api/v1/run`. PR `#26` (`b3a50ce`) narrows that classifier to
  credential-shaped names while retaining rejection of API keys, authorization,
  credentials, passwords, secrets, and bearer/session/access tokens. TEST-012
  now covers both accepted request token-limit names and rejected credential
  names.

Final verification on the deployed `b3a50ce` release:

- Full Go tests passed with `go test ./...`; the new provider-option regression
  cases passed, and CodeQL Go/JavaScript checks passed on PR `#26`.
- The current isolated `make test-compose` signal gate passed in `189.956s`,
  including service readiness, fake-provider execution, persistence, and
  cross-service correlation.
- The full Compose deployment was rebuilt with the explicit `harden-llm`
  project and reported healthy. The frontend image was
  `sha256:e8b057640e1dcc801d2b1e38276e7be6f1371e49565e5d2440a534a5aa60c6b7`;
  the gateway image was
  `sha256:526c1d7605050b4d7c0521663ff17dbe180b3728f85340001ef1cdfba0afda6`.
- Public frontend `/healthz` and `/login`, plus API `/healthz` and `/readyz`,
  returned HTTP 200. The gateway log recorded a successful CPA
  `gpt-5.6-luna` run through `POST /api/v1/run` with HTTP 200.
- The authenticated Chromium workflow passed login, the compact no-tabs widget,
  cache toggle, all main and nested folds, desktop/mobile no-overflow checks,
  and a real Run Prompt using the existing operator credential. No new account,
  provider key, raw credential, or live output was committed or persisted in
  the repository.

The deployment configuration correction is also explicit: the ignored runtime
`.env` uses the public `*.prls.co` hostnames, tunnel-trusted `internal` TLS,
and includes `cpa.prls.co` in the provider allowlist. This was configuration
repair for the existing deployment, not an application ownership or routing
change. No KER, timeout-budget change, retry-budget change, or related issue
was required.

## P07.S18 multi-instance embedding implementation

The earlier `id_prefix` promise covered only selected visible controls. A
second widget still collided on Phoenix-generated `profile_*` form IDs, and a
host could not attribute child messages or bundle uploads to the correct
instance. P07.S18 closes that practical gap by namespacing all generated
form/control IDs, tagging parent messages with the widget prefix, assigning
distinct main/escalation upload channels, and adding the authenticated
`/embed/llm` two-instance host fixture.

Final release evidence:

- WEB-TEST-043 deterministic LiveView coverage passed with unique IDs,
  independent folds/cache/profile selection, and distinct upload names.
- The full deterministic frontend suite passed with 89 tests and 4 exclusions;
  the focused workspace/embedding suite passed 21 tests. The isolated Chromium
  embedding feature passed in 50.2 seconds after
  opening both widget trees, checking independent cache state, and verifying
  no tabs, duplicate IDs, or horizontal overflow.
- PR `#28` merged as `34eb380`. The existing `harden-llm` Compose project was
  rebuilt with the frontend image
  `sha256:9da0680b31ad75f0d5ac226def6fc2c81833fb73ec90f1f763143de765cc75dd`
  carrying OCI release `34eb380`; the gateway remained healthy at release
  `b3a50ce` and image
  `sha256:526c1d7605050b4d7c0521663ff17dbe180b3728f85340001ef1cdfba0afda6`.
  All 16 services reported healthy or running in the effective full Compose
  project.
- Public frontend `/healthz` and `/login`, plus API `/healthz` and `/readyz`,
  returned HTTP 200 after deployment. The authenticated public Chromium check
  reached `/embed/llm`, opened both widget trees and their nested folds,
  verified independent cache state, unique DOM IDs, no tabs, no horizontal
  overflow, and a clean logout.
- The authenticated profile catalog contained 30 rows: exactly two configured
  profiles (`CurlStructured` and `ShamanLiteLLM`) and 28 unconfigured presets.
  One bounded text smoke passed through each configured profile; the temporary
  history records were deleted before logout. No provider output or credential
  was persisted in the repository.
- No KER or related issue was created. This is a frontend component-boundary
  correction; provider policy, credentials, retry/timeout budgets, and API
  ownership are unchanged.

## Post-certification CPA GPT-5.6 Luna binding

After the P07.S18 release, the operator requested the previously unconfigured
`CPA GPT-5.6 Luna` profile to be made usable. The profile already had the CPA
origin `https://cpa.prls.co/v1` and model `gpt-5.6-luna`; it was rebound to the
existing configured CPA credential used by `CurlStructured`, with matching
user-scoped endpoint semantics. No new provider key was created, added to
`.env`, rendered, or committed.

- The backend profile save/probe succeeded and `GET /api/v1/profiles` reported
  30 rows with 3 configured profiles: `CurlStructured`, `ShamanLiteLLM`, and
  `CPA GPT-5.6 Luna`.
- A bounded direct Luna text run passed through the public API. Its smoke
  history record was deleted before logout.
- The authenticated public browser check showed Luna as configured, selected it
  through the real searchable combobox, completed Run Prompt without the
  credential error, and returned to the login page. Its smoke history record
  was deleted afterward.
- No KER or related issue was created: this was an owner-scoped credential
  binding using an existing secret, with no code, provider policy, timeout, or
  retry-budget change.

## Parallel test-feedback hierarchy P07 closure (2026-08-24)

P07 completed `PLAN-HARDEN-LLM-TEST-FEEDBACK-002` through reviewed merge,
deployment, public behavior, and cleanup certification. Implementation PRs
`#33` through `#37` are merged. PR `#37` (`40083fd980a4c88c344dfa884c90a2edbbcc7111`)
corrected two real certification defects: the pinned browser image requires a
Hex/Rebar/dependency bootstrap before the deployed canary, and persisted
LiveView fold state plus asynchronous UI saves require enabled-control waits
and open-or-verify fold assertions. The canary's output, history nonce cleanup,
logout, and redaction oracles were preserved.

The reconciled release candidate was measured once at
`plans/evidence/harden-llm/reconciled-release-eval.json` (SHA-256
`3948602734df92c6c44744bf47cf048381b10646d6d41e2ff26561340b9753ce`) under
manifest SHA
`4f20b980f0fa5527898f2cfdfc7be8a9e07730d0e7eb27bbb4fc693ed4a206ca`.
All 25 selected tasks passed with zero failures/leaks and two service-pool
starts; the graph observed `244253 ms` critical-path wall time,
`1194.3046875 MiB` peak RSS, and aggregate task CPU p50/max
`4650/142340 ms`. This is an observation, not a new timing budget.

Hosted certification for PR `#37` was the explicit workflow-dispatch run
`32716112245`: fast passed in 3m01s, integration in 2m47s, browser in 2m23s,
and release in 16m07s. CodeQL actions, Go, and JavaScript analyses passed in
run `32715724034`. The initial pull-request event ran fast and skipped the
expensive lanes because the `test:full` label was attached after event
evaluation; the explicit full dispatch on the exact PR SHA supplied the
required lane evidence.

The pre-deployment identity check correctly rejected the running image before
authenticated browser work when given the merged expected release. The
production application-bearing release is
`761f5f76d0262ca29973fda2ca3d5214dfa920c0` (PR `#35`); later merges
`23538c2ad7d59f4becd0e8e2676d205ba597f8cb` and
`40083fd980a4c88c344dfa884c90a2edbbcc7111` changed only certification
tooling/tests and documentation, so neither is misrepresented as the image
release.

| Surface | Certified value |
| --- | --- |
| Frontend release/container | `761f5f76d0262ca29973fda2ca3d5214dfa920c0`; container `1cd12739e02c`; image `sha256:982d82e91eb2a89ea7c033457eb9297168529bb998786ecf5e17e68bf7188366`; `healthy` |
| Gateway release/container | `761f5f76d0262ca29973fda2ca3d5214dfa920c0`; container `142855d29b0b`; image `sha256:110a136efd631d5f4f6af3cb92e5dd16bb7a61641b2a6812bb56d6c896d8dd83`; `healthy` |
| Compose project | `harden-llm`, production env supplied with Compose `--env-file`; named volumes retained |
| TEST-056 | pass: public identity/health, login, CPA GPT-5.6 Luna, all nested folds, nonempty output, request/response details, exact nonce history deletion, logout, and redaction |
| Sustained public probes | three samples each of frontend `/healthz`, frontend `/login`, API `/healthz`, and API `/readyz`; every response HTTP 200 |
| Cleanup | zero task-owned test containers/volumes; exact exited stale `harden-llm-otel-collector-state-init-1` orphan removed; frontend scratch directories empty |

The first deployment invocation shell-sourced JSON environment values and
left the gateway unhealthy because embedded JSON quotes were stripped. No data
or volumes were lost. The deployment was recovered with Compose's native
`--env-file` parser, and the recovered stack plus TEST-056 passed. No DNS,
provider policy, API contract, retry/timeout budget, or test threshold was
changed.

## Shared PRLS observability deployment (2026-08-24)

While the observability branch was being prepared, PR `#40` merged the exact
same repository tree into `main` as
`5b830904e7d7a2e7a0a8d7d271969e10c38397a1`. The pending PR `#41` was therefore
closed as a duplicate after verifying that its tree and `origin/main` were
identical; no duplicate merge or review gate was required. The only surfaced
working-tree correction was the explicit `masked-recall-api.prls.co` proxy
target for the shared production container. Its deployment-test oracle now
requires that target exactly.

Final local validation on the merged tree:

- The deterministic backend verification passed, including Loki schema
  validation, Go tests, parity, integration and race tiers, API and
  observability tests, and vulnerability scanning.
- `make test-compose` passed in `285.042s` on the merged observability tree.
- `make test-release` accepted all 25 selected tasks with zero failures and
  zero cleanup errors. The release graph included the final backend
  verification and both Compose browser checks.
- A first release attempt stopped before tests because the clean checkout had
  no fetched Phoenix dependencies; the lockfile dependencies were fetched
  with Hex/Rebar and the unchanged release command was rerun. One transient
  frontend recovery assertion was reproduced and passed on a targeted rerun;
  no assertion or resource threshold was weakened.

The production Compose project was rebuilt with release
`5b830904e7d7a2e7a0a8d7d271969e10c38397a1`, using Compose-native environment
files and retaining all named volumes. The application images are:

| Surface | Certified value |
| --- | --- |
| Frontend | release `5b830904e7d7a2e7a0a8d7d271969e10c38397a1`; container `98c00d5b6dc0`; image `sha256:f6879e443e85d5243f563e8398d6a0883bbebcde4924f464213cf8bb41f3b2e3`; healthy |
| Gateway | release `5b830904e7d7a2e7a0a8d7d271969e10c38397a1`; container `18a56b568e5d`; image `sha256:4706a01d669801176ec95a217331d483b4d606eadb9ab871f55e3c3dd79d0aef`; healthy |
| Public probes | three samples each: frontend `/healthz`, frontend `/login`, API `/healthz`, and API `/readyz`; every response HTTP 200 |
| TEST-056 | accepted deployed canary; release identity matched, authenticated browser workflow passed, and nonce history cleanup was asserted |
| Ingress | Caddy configuration validated; the shared masked-recall target resolved on `prls-observability` and its unauthenticated protected endpoint returned HTTP 401 |
| Cleanup | task browser containers and volumes absent; exact exited `harden-llm-otel-collector-state-init-1` one-shot container removed; generated frontend scratch removed |

The canary used the existing operator credentials from the retained host
configuration. No credential, provider output, or live diagnostic payload was
written to Git. No new ADR or KER was needed: the change preserves the
accepted single-host topology, API ownership, test hierarchy, provider policy,
and timeout/retry budgets.

## Embeddable widget parity release candidate (2026-08-25)

The utility-informed widget follow-up is tracked separately from the earlier
production certifications under `PLAN-HLLM-WIDGET-PARITY-001`. The accepted
local release candidate, merged application commit, and verified production
identity are recorded below. The application-bearing release is
`84a06fa38da24bacbb5ffc537de509e77b0cb82b`; this section records its
post-merge production verification.

- Utility source: `/home/kirill/p/utility-llm` at
  `5c0309e2508dc5b7a87d0880c8d794123353c5b0`, clean and read-only.
- Deterministic frontend: 107 passed, 4 excluded (`browser`, `compose`, and
  `deployed` tags); Node client core 8/8; traceability 18/18; tier verifier
  fast-task count 8.
- Release graph: captured `accepted=true` for 26 tasks with `failure=null` and
  `cleanupErrors=[]`.
- Final benchmark: 32 samples over seeds `104729`, `130363`, and `155921`,
  zero failures, and zero leaked resources. Redacted metrics are recorded in
  `ker/widget-parity/evaluation.json` and the KER baseline.
- Environment deviation: this host has no Mix executable, so Phoenix tests use
  the pinned `harden-llm-browser-test:local` image; the wrapper permits network
  only for Hex dependency-audit tasks and keeps deterministic tasks offline.
  This changes execution tooling, not the test purpose or application code.

The implementation commit `e175cb4` was merged through PR `#42` as
`84a06fa38da24bacbb5ffc537de509e77b0cb82b`. The exact merged images were built
once and deployed to the authorized `harden-llm` production Compose project
with `--no-build`; both containers were healthy and their labels matched the
merged SHA:

| Surface | Release label | Image ID/digest | Runtime result |
| --- | --- | --- | --- |
| Frontend | `84a06fa38da24bacbb5ffc537de509e77b0cb82b` | `sha256:76d7140345765903249eff1c1b30b0824a42501a2ea11594e6be21860950a757` | healthy |
| Gateway | `84a06fa38da24bacbb5ffc537de509e77b0cb82b` | `sha256:97eefe84b1b560f208cf99d48e78ab6999fcdb4811b33c2486ea730d98c033c5` | healthy |

The canonical deployed launcher passed with the approved environment:
frontend `/healthz` and `/login`, API `/healthz` and `/readyz`, and three
sustained probe samples all returned HTTP 200. TEST-118 passed the
authenticated CPA GPT-5.6 Luna workspace flow, nested folds, output,
request/response details, exact nonce history deletion, logout, and redaction;
no screenshots or task-owned browser artifacts remained.

P05.S04's staged-promotion policy is the one documented deviation: this host
has no separate authorized verification deployment target or immutable image
transport. The isolated release Compose/browser gate passed before merge; the
user authorized production completion, so the exact two merged images were
verified directly on production. This is recorded as direct production
verification, not mislabeled staged promotion. Named production volumes were
retained.

## Utility profile defaults and preset follow-up (2026-08-26)

This follow-up closes the utility-llm defaults, help-marker, and backend-preset
coverage gap identified after the embeddable widget release. It keeps the
server-owned LiveView boundary: no browser-test permutations were added for
defaults, catalog rendering, or profile/model synchronization.

- Utility source remained `/home/kirill/p/utility-llm` at `5c0309e`; the
  normalized utility catalog and `internal/profiles/default-profile-catalog.json`
  are equal and contain exactly 28 profiles.
- The application-bearing implementation is `4f4f655`, with the frontend
  runtime pin correction in `c43f097`. `ProfileDefaults` now supplies the
  utility-aligned option, retry, escalation, pricing, profile/model,
  reasoning, cache, and contextual `?` help-marker defaults.
- `WEB-TEST-052` through `WEB-TEST-055` cover the defaults, rendered help
  markers, all 28 backend catalog options, empty-state `CPA GPT-5.6 Luna`
  selection, and non-default preset/model synchronization through ExUnit and
  `Phoenix.LiveViewTest`.
- The pinned deterministic frontend suite passed with 114 tests and 4
  exclusions. The focused workspace LiveView suite passed 25 tests, and the
  exact catalog comparison passed with no diff. `make test-fast` and
  `git diff --check` passed on the final checkout.

The application-bearing frontend deployment was verified directly in the
authorized production Compose project. The test/documentation follow-up does
not alter the runtime image, so no rebuild was needed after `c43f097`:

| Surface | Release label | Image ID/digest | Runtime result |
| --- | --- | --- | --- |
| Frontend | `c43f097` | `sha256:ce9859beb10a631aa1400957a2807f3ff56f2960b672ca465d9ace4819b8240b` | healthy |
| Gateway | `84a06fa38da24bacbb5ffc537de509e77b0cb82b` | `sha256:97eefe84b1b560f208cf99d48e78ab699fcdb4811b33c2486ea730d98c033c5` | healthy, unchanged |
| Public probes | frontend `/healthz`, `/login`; API `/healthz`, `/readyz` | HTTP 200 | pass |
| TEST-118 | authenticated deployed canary | release identity matched; workspace folds, bounded CPA smoke, exact smoke-history cleanup, logout, and redaction passed | pass |

The new LiveView tests are the authoritative regression coverage for these
server-owned invariants. The existing deployed browser canary remains the
minimal native LiveSocket/combobox and production-boundary check.

## Output trace details hardening (2026-08-28)

Application commit `fcda74b3824fc22a517df709f0a67939b8aa0b9c` was pushed to
`origin/main`, built once, and deployed with `--no-build --no-deps` to the
authorized `harden-llm` production Compose project. The deployment replaced
only the gateway and web containers and retained the Postgres, Garage,
frontend-session, Langfuse, and observability volumes.

The output trace details now project immutable run identity and diagnostics
through `HardenLlm.LlmTraceProjection`; the LiveViews own loading and events,
while `LlmTraceComponents` remains storage- and transport-independent. Product
history, aggregate statistics, trace observations, and artifact metadata use
the application Postgres database. Artifact bodies use Garage. Aggregate
statistics are computed directly from owner-scoped `llm_runs`; the unused
`llm_stats_totals` projection was empty before migration `2` removed it.

Deletion removes Garage objects before transactionally removing run, trace,
observation, and artifact metadata. Run persistence commits the run, trace,
observations, and artifact references in one Postgres transaction and cleans
uploaded Garage objects if that transaction fails. Failed and zero-token runs
remain traceable through immutable persisted metadata.

| Gate or production check | Result |
| --- | --- |
| `make test-fast` | accepted: 8 tasks, no failure or cleanup error |
| `make verify` | passed: deterministic backend, integration, API, observability, race, and vulnerability gates |
| `make test-browser` | accepted: 2 Chromium tasks, including computed cache-icon and trace-control/cURL assertions |
| `make test-release` | accepted: 26 tasks, no failure or cleanup error |
| Database migration | versions `1` and `2` applied; `llm_stats_totals` absent |
| Public probes | three rounds of frontend `/healthz` and `/login`, plus API `/healthz` and `/readyz`, returned HTTP 200 |
| Stats API | authenticated `GET /api/v1/stats` returned HTTP 200 with all 19 required aggregate fields |
| TEST-118 | authenticated CPA GPT-5.6 Luna run, same-row trace controls, unboxed cache icon, request/response details, public-origin credential-placeholder cURL, exact smoke-history deletion, logout, and redaction passed |

| Surface | Release label | Image ID/digest | Runtime result |
| --- | --- | --- | --- |
| Gateway | `fcda74b3824fc22a517df709f0a67939b8aa0b9c` | `sha256:d04c669ba75ce7e94442d0e3fa77358ebd24df6716d01a488358518444bc90d7` | healthy |
| Frontend | `fcda74b3824fc22a517df709f0a67939b8aa0b9c` | `sha256:281bba025f97fad8129df46b179b7b6b1b027d1be1578760adf5f95148da3d53` | healthy |

The output widget does not query telemetry backends. The default application
OTLP receiver exports traces to Tempo and a filtered/tail-sampled copy to
Langfuse, metrics to Prometheus, and logs to Loki. The separate PRLS receivers
export traces to Laminar. ClickHouse is owned by Langfuse and is not an
application source of truth. At certification time the Collector target was
up, Tempo and Langfuse had accepted spans, Loki had accepted logs, Prometheus
had accepted metric points, and no span, log, or metric exporter-failure
series was present.

## LLM stats and reusable JSON viewer (2026-09-09)

The application-bearing checkpoint `21d53f3d5fd34ceb3bc9d8c992c46d17b08a118f`
was pushed to `origin/main`, built once, and promoted with
`--no-build --no-deps` to the existing production Compose project. The
test-only deployed-canary follow-up `1c26356c6024df1de48324e0f85d779763431edc`
was pushed afterward and does not change the runtime image.

This checkpoint separates aggregate stats presentation into
`LlmStatsComponents`, extracts a transport-free type-preserving `JsonViewer`,
uses it for Output and History structured data, makes Details/JSON/Request/
Response panes independent, preserves folds across unrelated patches, removes
the cache-icon decoration, and coalesces slow UI-preference saves so the stats
row remains interactive. No Go, OpenAPI, storage, or telemetry path changed.

| Gate or production check | Result |
| --- | --- |
| `make test-fast` | accepted: 8 tasks, no failure or cleanup error |
| `make test-browser` | accepted: 4 tasks, no failure or cleanup error |
| `make test-release` | accepted: 26 tasks, no failure or cleanup error |
| Workspace LiveView regression | 40 passed, including slow UI-preference-save coalescing |
| Frontend image | `sha256:247cfd6c1ba9c630851388720d6c7e75bf208a0e74721037629f08a8790ab371`, OCI release `21d53f3d5fd34ceb3bc9d8c992c46d17b08a118f`, healthy |
| Gateway | `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f`, release `729804cdfab9ff5c2e9dd75c64609cddd6773557`, healthy and unchanged |
| Public probes | frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Authenticated deployed canary | exact frontend identity, trace controls/panes, bounded CPA smoke, smoke-history cleanup, logout, and redaction passed |

The widget reads product data from the existing application sources: execution
and aggregate facts from PostgreSQL, immutable trace/artifact bodies from
Garage, and existing REST projections through `HardenAPI`. Telemetry remains a
downstream projection: OTLP sends application traces to Tempo and filtered
traces to Langfuse, metrics to Prometheus, and logs to Loki; Laminar is a
separate PRLS receiver path. Langfuse-owned ClickHouse is not queried by the
widget and is not a product source of truth.

## Output control row simplification (2026-09-10)

Application commit `03645c99877a4fa66fd3e9aa6cf47edc4e338283` was pushed to
`origin/main` and deployed to the existing production Compose project. Only
the frontend service was replaced, using its once-built image with
`--no-build --no-deps`. The output row now contains `Details`, `JSON`,
`Request`, `Response`, `Copy cURL`, in that order. The inert output
`trace · N bytes` metadata and its unused component helpers/CSS were removed.
Inline JSON and History artifact downloads remain unchanged.

| Gate or production check | Result |
| --- | --- |
| Focused trace component tests, WEB-TEST-036 | 7 passed |
| `make test-fast` | accepted: 8 tasks; no failure or cleanup error |
| `make test-release` | accepted: 26 tasks, including Chromium and Compose checks; no failure or cleanup error |
| Formatting and `git diff HEAD --check` | passed |
| Frontend image | `sha256:9f47c18058020623917a25938127a6d14076689725a592f1101391316f69af19`, OCI release `03645c99877a4fa66fd3e9aa6cf47edc4e338283`, healthy |
| Gateway | `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f`, release `729804cdfab9ff5c2e9dd75c64609cddd6773557`, healthy and unchanged |
| Public probes after deployment | frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Authenticated deployed canary, WEB-TEST-048 / TEST-118 | **Failed** at the smoke History removal assertion, after passing exact release identity, the bounded provider run, control order/labels, inline pane, and cURL payload assertions |

The failed canary expected `#workspace-history-PM6TYB-0MTwv-tgZ5x33fw` to
disappear at `frontend/test/browser/deployed_canary_test.exs:186`. A separate
authenticated, read-only History API check returned HTTP 200 and confirmed
that this new smoke record was absent. That diagnostic session logged out
successfully (HTTP 200). The browser assertion failure is retained: it does
not establish why the UI failed to observe cleanup, and the canary's later
logout assertions did not run. No repeat provider run or History behavior
change was made. Deployment is complete; full hosted canary certification
remains unaccepted.

The previous compatible frontend image was retained as
`harden-llm-web:rollback-21d53f3`, image
`sha256:247cfd6c1ba9c630851388720d6c7e75bf208a0e74721037629f08a8790ab371`.

## Overview default and output panel labels (2026-09-10)

Application commit `333f6465567cb512f71894f00000bf3f2318ff36` was pushed to
`origin/main`, built once, and deployed to the existing production project
with `--no-build --no-deps`, replacing only the frontend. The row is now
`Overview`, `Details`, `cURL`, `Request`, `Response`. This restores the
original cURL label/position while retaining removal of the inert artifact
label. Overview is the curated summary; Details is the full trace JSON.
Expanding the stats row opens Overview and preserves other pane selections.
The existing preference-save path persists both flags together, including
while a previous save is pending. No storage or API contract changed.

| Gate or production check | Result |
| --- | --- |
| Focused component and workspace tests | 47 passed; the new Overview reopening regression failed before the implementation and passed afterward |
| `make test-fast` | accepted: 8 tasks; no failure or cleanup error |
| `make test-release` | accepted: 26 tasks, including native Overview reopening and clipboard checks; no failure or cleanup error |
| Formatting and whitespace | passed |
| Frontend image | `sha256:869377cd70ef5913f19e4030bd0b6a262ad80e9fe0bb0caae7ffd47cd27847b7`, OCI release `333f6465567cb512f71894f00000bf3f2318ff36`, healthy |
| Gateway | unchanged: `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f`, release `729804cdfab9ff5c2e9dd75c64609cddd6773557`, healthy |
| Public probes | frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Hosted canary, WEB-TEST-048 / TEST-118 | exact identity, Overview default, labels/order, inline panels, provider run, and cURL payload assertions passed; **overall failed** at the pre-existing History cleanup assertion (`deployed_canary_test.exs:186`) |

The failed canary left `Augi38De8Jnyf90cYfKehQ` in owner-scoped History.
A separate API check verified its exact ID and canary nonce before deleting
only that smoke record (HTTP 200); a subsequent History read confirmed its
absence. Diagnostic and cleanup sessions logged out successfully (HTTP 200).
This cleanup does not turn the failed browser assertion into a pass, and its
later browser logout assertions did not run. No canary retry or History code
change was made. Full hosted canary certification remains unaccepted.

The previous frontend image remains available as
`harden-llm-web:rollback-03645c9`, image
`sha256:9f47c18058020623917a25938127a6d14076689725a592f1101391316f69af19`.

## Shared Result and workspace History cards (2026-09-10)

Application commit `6baefd34979661b5bb52a49345d83de61c429395` was pushed to
`origin/main`, built once in the clean production worktree, and deployed with
`--no-build --no-deps`, replacing only the frontend service. Result and workspace
History now share a transport-free card with input, output, and stats rows.
Each text row has an accessible emoji copy button; one local expansion control
reveals both full values. Stats retain inline folding JSON, with rerun immediately
after cURL. Rerun submits the server-owned recorded request through the existing
execution lifecycle, preserves its cache mode and the editor draft, and prevents
duplicate active submissions. No backend, OpenAPI, storage, or dependency change
was made. See [the implementation and ownership plan](../plans/reusable-result-widget-plan.md).

| Gate or production check | Result |
| --- | --- |
| Deterministic frontend tests | 166 passed, 4 opt-in tests excluded; WEB-TEST-066/067 cover shared cards and recorded rerun |
| `make test-fast`, application checkpoint | accepted: 8 tasks, no failure or cleanup error |
| `make test-browser` | accepted: 4 tasks; repeated successfully after the test-only History cleanup correction |
| Full release selector, application checkpoint | accepted: 26 tasks, including native browser, frontend/backend Compose, packaging, and backend verification; no failure or cleanup error; local report `tmp/result-widget-release.json` |
| Formatting and whitespace | passed |
| Frontend image | `sha256:f7b76033fbd8f5ba62e61b4d766340fba9dedfac896e00f28452d6913b98d555`, OCI release `6baefd34979661b5bb52a49345d83de61c429395`, healthy |
| Gateway | unchanged: `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f`, release `729804cdfab9ff5c2e9dd75c64609cddd6773557`, healthy |
| Public probes | frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Authenticated deployed canary, WEB-TEST-048 / TEST-118 | **accepted**: exact release/image identity, bounded provider run, trace controls and inline data, cURL payload, History DOM removal, and logout |
| GitHub application-checkpoint workflow | fast and integration passed; browser and release jobs failed during test-image provisioning, before tests ran; see [run 34501081567](https://github.com/prls-co/harden-llm/actions/runs/34501081567) |

The first hosted canary failed at its existing History cleanup assertion. The
frontend logged a successful `deleteHistory` followed by `listHistory`; an
owner-scoped API check confirmed smoke record `_FYZr9-k5CecxP7h9Mtibg` was absent
and logged out successfully. Wallaby's `refute_has` queries presence and fails
immediately if the old row is found; it does not wait for the asynchronous DOM
removal. Test-only commit `e9e22cb01332a30e511a27414672cf72b4bfd24b`, pushed to
`origin/main`, changes both canaries to await an exact DOM count of zero,
including hidden elements. The existing timeout and deletion oracle are not
weakened. All 166 deterministic frontend tests and the targeted browser gate
passed afterward; a fresh hosted canary then passed against the unchanged
application image above. Runtime sources, assets, configuration, dependencies,
and Dockerfile were verified unchanged between these two commits.

GitHub's separate provisioning failure is a pre-existing
`frontend/Dockerfile.browser` pin: Alpine now offers `curl-8.22.0-r0` instead of
the required `curl=8.20.0-r0`. Local browser/release checks ran using the existing
pinned test image, `sha256:84fb69e72902863edb423c183d0c79ba7c2e7eb39f85e56a111268e28f801fad`.
This cold-build CI limitation remains unresolved and is not reported as a pass.

Rollback remains available as `harden-llm-web:rollback-333f646`, image
`sha256:869377cd70ef5913f19e4030bd0b6a262ad80e9fe0bb0caae7ffd47cd27847b7`.

## Compact workspace stats ownership (2026-09-10)

Application commit `378b5727116db4c34457dc35bba635133c675c4a` was pushed to
`origin/main`, built once in the clean production worktree, and deployed with
`--no-build --no-deps`, replacing only the frontend. The workspace's bottom LLM
stats panel and per-card "Inspect in audit history" shortcut are removed, along
with the unused aggregate snapshot loading, polling, and refresh callbacks.
Inline Result/History stats remain unchanged. View all still opens the audit
History page, where owner-wide aggregate totals and their refresh lifecycle
remain available. No API, storage, telemetry, or dependency changes were made.

| Gate or production check | Result |
| --- | --- |
| Focused Workspace/History tests, WEB-TEST-068 | 54 passed; the new no-aggregate-request regression failed before implementation and passed afterward; aggregate retry/snapshot/polling coverage retained on the audit page |
| `make test-fast` | accepted: 8 tasks, no failure or cleanup error |
| Full release selector | accepted: 26 tasks, including native browser and frontend/backend Compose; no failure or cleanup error; local report `tmp/compact-workspace-release.json` |
| Formatting and whitespace | passed |
| Frontend image | `sha256:9b902d8c412ede4e1e13026f5f958c10cb5c03ce535e32b804755dd18204acf7`, OCI release `378b5727116db4c34457dc35bba635133c675c4a`, healthy |
| Gateway | unchanged: `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f`, release `729804cdfab9ff5c2e9dd75c64609cddd6773557`, healthy |
| Public probes | frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Hosted canary, WEB-TEST-048 / TEST-118 | accepted: exact image/release, removed controls absent from the DOM, bounded provider run, inline trace controls, History removal, and logout |

[GitHub run 34512584194](https://github.com/prls-co/harden-llm/actions/runs/34512584194)
passed fast and integration jobs. Browser/release jobs remain blocked before
tests by the existing `curl=8.20.0-r0` browser-image pin; Alpine now offers
`8.22.0-r0`. Local certification used the existing pinned browser image, as
documented above. This unrelated cold-build limitation is not reported as a pass.

Rollback remains available as `harden-llm-web:rollback-6baefd3`, image
`sha256:f7b76033fbd8f5ba62e61b4d766340fba9dedfac896e00f28452d6913b98d555`.

## Canonical workspace History (2026-09-10)

Deployed revision `37f39cfd9879fd69b97770afda892732995acc38` contains the UI
cleanup from `39316358bef562164a3f8483f50f6710f98f5090` plus a deterministic
test synchronization correction. Both checkpoints were pushed to `origin/main`;
only the final revision was promoted. It was built once in the clean production
worktree and deployed with `--no-build --no-deps`, replacing only the frontend.

Workspace History is now the only History UI. View all, the separate audit page,
its Domain trace dialog, aggregate statistics renderer/projection/polling, and
obsolete frontend helpers/tests/styles are removed. Old `/history` bookmarks
redirect to Workspace, preserving optional trace selection. Ten-card cursor
Load more preserves access to older results; explicit retries retain existing
cards, and clear-all invalidates stale in-flight pages. Inline Details retains
observations and discovers available downloads through the shared stats resource
projection. No backend/OpenAPI, storage, telemetry, or dependency change was
made. Removed UI code is recoverable from Git; existing History data was not
deleted by the cleanup.

| Gate or production check | Result |
| --- | --- |
| New workspace History regressions, WEB-TEST-008/033/036/069 | Pagination/redirect/retry regressions failed before implementation and passed afterward; cursor append/deduplication, disclosure retention, duplicate-event suppression, failure retry, clear/read races, inline JSON, artifacts, and trace authorization covered |
| Offline gate | `make test-fast`: accepted, 8 tasks; final release also passed all 160 deterministic Phoenix cases, 4 opt-in cases excluded |
| Targeted native browser gate | accepted, 4 tasks including both Chromium canaries; report `tmp/unified-history-browser-verified.json` |
| Full final release selector | accepted, 26 tasks including native browser, backend/frontend Compose, packaging, and baseline verification; no failure or cleanup error; report `tmp/unified-history-release-verified.json` |
| Formatting and whitespace | passed |
| Frontend image | `sha256:9b0205e2cc15b339a177d6a4376882904cf67a12793a1a325b54e962fe5cc394`, OCI release `37f39cfd9879fd69b97770afda892732995acc38`, healthy |
| Gateway | unchanged: `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f`, release `729804cdfab9ff5c2e9dd75c64609cddd6773557`, healthy |
| Public probes | frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Hosted canary, WEB-TEST-048 / TEST-118 | accepted: exact image/release, retired audit URL redirect, duplicate controls/dialog absent from DOM, inline trace JSON, bounded CPA run, smoke History record removal, and logout |

The first browser attempt exposed an overly broad new assertion: an expanded
JSON parent and child both contained `observations`. The assertion now targets
the unique JSON viewer container, retaining the content check. The first full
release attempt then exposed a pre-existing profile-fold test race: it clicked
Pricing before the preceding preference save completed. The test now joins
each persisted fold operation; a controlled pending-save case explicitly checks
Pricing disabled/enabled behavior. All 45 Workspace tests passed at the release
seed before the full gate was restarted. No assertion was bypassed, timeout
increased, or production interlock changed.

[GitHub run 34522860780](https://github.com/prls-co/harden-llm/actions/runs/34522860780)
passed fast and integration. Its browser/release jobs failed before tests:
the existing `frontend/Dockerfile.browser` pin requires `curl=8.20.0-r0`, while
Alpine offers `8.22.0-r0`. Local certification used the existing pinned browser
image `sha256:84fb69e72902863edb423c183d0c79ba7c2e7eb39f85e56a111268e28f801fad`.
The unrelated cold-build limitation remains open and is not reported as a pass.

Stats-row wrapping was investigated but not changed: inherited 14px/16px
typography, wrapping flex groups, and full-length identities explain the
inconsistency. The bounded next-step recommendation is recorded in
`plans/reusable-result-widget-plan.md`, section 4. Fixture screenshots were
inspected; the test image's missing emoji glyphs limit typography/line-break
claims, as documented there.

Rollback is `harden-llm-web:rollback-378b572`, image
`sha256:9b902d8c412ede4e1e13026f5f958c10cb5c03ce535e32b804755dd18204acf7`.
## Root route and compact trace stats (2026-09-10)

Application revision `1d7d7ede5b13cbb30a479dad8fd52ac1213a251a` was committed,
pushed to `origin/main`, built once in the clean production worktree, and
deployed through the documented Compose overlay with `--no-build --no-deps`.
Only the frontend container was replaced.

The authenticated application now lives at `/`; `/?trace_id=...` selects a
stored result. `/workspace` and `/history` are removed without redirects.
Login, navigation, trace patches, browser workflows, and route telemetry labels
use the current routes. The unused redirect controller and starter page/template
are deleted and remain recoverable from Git. Profile editing/export, embedding,
authentication, trace/artifact downloads, LiveView transport, and health routes
remain functional. Internal `/metrics` remains blocked by the public proxy.

The shared stats bar owns its 14px typography. Identity and metrics have explicit
layout groups; IDs/models truncate visually while retaining full DOM text and
hover titles. Metrics do not split internally. Desktop rows stay compact;
narrow cards wrap between groups or whole metrics without page overflow.
No dependencies, backend/OpenAPI, storage, or telemetry pipeline changed.

| Gate or production check | Result |
| --- | --- |
| Cheap regressions, WEB-TEST-005/036/069 | Root routing and compact identity regressions failed before implementation; final deterministic suite passed all 162 cases, with 4 opt-in cases excluded |
| Offline gate | accepted, 8 tasks; `tmp/root-stats-fast.json` |
| Targeted Chromium | accepted, 4 tasks including both canaries; `tmp/root-stats-browser.json`; native layout assertions at 900/700/320px in Result and History, with single-row desktop assertions and intact metrics |
| Rendered inspection | Result and History fixture screenshots inspected; matching compact desktop rows. The pinned test image lacks emoji glyphs, so this does not certify platform-specific glyph widths |
| Full release gate | accepted, all 26 tasks, no cleanup errors; `tmp/root-stats-release.json` |
| Frontend image | `sha256:501316e3d70025744f536b94769bedc8f2b2c2ef4b1943bf91c50b56d60f0b63`, OCI release `1d7d7ede5b13cbb30a479dad8fd52ac1213a251a`, healthy |
| Gateway | unchanged: image `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f`, release `729804cdfab9ff5c2e9dd75c64609cddd6773557`, healthy |
| Public route probes | Anonymous `/`: 302 to login; `/login` and frontend/API health/readiness: 200; `/workspace`, `/history`, and both trace-query variants: 404; public `/metrics`: 404 |
| Hosted canary, WEB-TEST-048 / TEST-118 | accepted: exact image/release, login and root application, inline trace details, bounded CPA run, deletion of its smoke History record, logout |

[GitHub run 34532899986](https://github.com/prls-co/harden-llm/actions/runs/34532899986)
passed fast and integration. Browser/release jobs failed before testing because
the existing browser Dockerfile pins `curl=8.20.0-r0` while Alpine offers
`8.22.0-r0`; this was verified in the current job log. Local certification used
the existing pinned browser image. Hosted CI is not reported as green.

Rollback: `harden-llm-web:rollback-37f39cf`, image
`sha256:9b0205e2cc15b339a177d6a4376882904cf67a12793a1a325b54e962fe5cc394`.

### Historical-data deletion boundary

No broad historical-data purge was performed in this checkpoint. Read-only
production inventory before the hosted smoke found `guest` with zero runs,
traces, or artifacts and eight cached outputs; `operator-local` had 25 runs,
25 traces, 25 artifacts, and 72 cached outputs. Twenty operator records were
pre-v2. The guest owner-deletion batch was completed. Delete all removes the
owner's executions/traces/artifacts through the existing journaled coordinator,
but not its operation cache or exported telemetry. The hosted smoke deletes its
own History entry but can add a cache entry.

The user was asked whether the purge should cover one account or all application
accounts while retaining configuration, sessions, and shared telemetry. That
choice remains unresolved. The old-data decoder remains until the retained
records' deletion scope is resolved; removing it now would break operator
History reads. No database volume, credentials, sessions, or telemetry was
deleted. This is a routing/layout clean cut, not a completed data/schema cutover.

## Approved execution-data purge and v2-only cutover (2026-09-10)

The user's subsequent approval resolved the preceding deletion boundary:
purge runs and caches for `guest` and `operator-local`, preserving profiles,
credentials, sessions, client settings, and telemetry.

The existing owner-history API and journaled artifact coordinator removed
25 operator runs, their 25 traces, and 25 Garage artifacts. Guest execution
history was already empty. A guarded, owner-scoped database transaction then
removed 81 operation-cache entries (8 guest, 73 operator). Independent database
counts confirmed zero runs, traces, artifacts, and cache entries for both
owners. `audit-artifacts` independently reported zero objects and metadata
references, no missing or unreferenced objects, and `healthy:true`.

Before/after configuration fingerprints matched, and every pre-existing API
session row was unchanged. Only the purge's temporary authenticated session
was logged out. No session-vault volume, telemetry store, backup, or unrelated
application was purged. The application cannot undo the deletion; recovery
would require a pre-existing backup. Completed deletion journals retain
operational metadata, not the deleted output bodies.

Application revision `2c0478c83c698af1524bc8c3525c0d792e6ab2be` removes retained-v1
execution decoders, projection aliases, OpenAPI schemas, and the obsolete
`reconcile-history` CLI/backend path. History and trace reads use the same
canonical v2 decoder as fresh results and reject inconsistent wrapper
identities/statuses. Current artifact audit, journal recovery, and execution
deletion remain. Historical SQL migrations are unchanged; current profile,
client-state, and semantic-operation version-1 contracts are unrelated and
remain supported. This removes 1,123 net lines without adding a new service,
adapter, dependency, or permanent purge endpoint.

Cheap regressions failed before implementation for retained-data acceptance,
the retired command, and retained OpenAPI schemas. After implementation, all
164 deterministic Phoenix tests passed (4 opt-in cases excluded), focused Go
tests passed, and the offline gate accepted all 8 tasks in
`tmp/v2-cutover-fast.json`. Relevant contracts include TEST-022/026/061 and
WEB-TEST-063 under their canonical specifications.

### Certification blocker: no application promotion

The exact application revision was pushed to `origin/main`. The full local
release selector in `tmp/v2-cutover-release.json` did **not** pass: 23 tasks
passed, `frontend-compose` failed, and the remaining packaging/baseline tasks
were not run (status 125). Cleanup completed without errors. The passing
tasks include backend Compose, integration/race/observability, native browser
canaries, deterministic frontend/client tests, and dependency checks.

The failure is at `ComposeSmokeTest.assert_telemetry!/2`: its 150-second Tempo
poll did not obtain a trace containing both `harden-llm-web` and
`harden-llm-gateway` plus the domain trace ID. The preceding browser run and
result-ID assertions passed. The final diagnostic is only `:retry`; retained
evidence cannot distinguish an absent search result from incomplete
cross-service spans. The test fixture was automatically removed. This is an
unresolved correlation failure, not a proven application regression or a
certified transient. No timeout/assertion was weakened and no unexplained
retry was used to obtain a pass. Diagnosing that boundary is the next release
entrypoint; application promotion remains blocked.

[GitHub run 34540870988](https://github.com/prls-co/harden-llm/actions/runs/34540870988)
passed fast and pooled integration. Browser/release jobs failed before tests
because `frontend/Dockerfile.browser` pins `curl=8.20.0-r0` while Alpine offers
`8.22.0-r0`, confirmed in this run's job log. Local certification used the
existing pinned browser image; that does not certify hosted cold builds.

No candidate container was deployed, and no hosted live-provider canary was
started. Production remains healthy at these unchanged identities:

| Service | Running image | Application revision |
| --- | --- | --- |
| Gateway | `sha256:924f573041275184ea12df883afd89610aa14d8163bfe1fae4badc0fdf10a20f` | `729804cdfab9ff5c2e9dd75c64609cddd6773557` |
| Frontend | `sha256:501316e3d70025744f536b94769bedc8f2b2c2ef4b1943bf91c50b56d60f0b63` | `1d7d7ede5b13cbb30a479dad8fd52ac1213a251a` |

Final independent database and Garage checks again confirmed zero runs,
traces, artifacts, cached outputs, and trace objects for the approved scope.
Public frontend health/login and API health/readiness returned 200;
`/workspace` and `/history` remained 404. The production worktree was restored
to its prior frontend revision after candidate preparation was abandoned.

Rollback preparation retained `harden-llm-web:rollback-1d7d7ed` at the running
frontend image. The running gateway's original image manifest was no longer
available locally, so `harden-llm-gateway:rollback-729804c` was rebuilt from its
exact prior source, producing
`sha256:7f0dc0671c229a546dd0023553f14d2eb9c39bb1cfa3949120e856ad8b433e25`.
Its binary version and OCI version label both matched the prior gateway SHA;
this is a rebuilt rollback image, not the original running image. The
temporary source worktree was removed, and mutable gateway/frontend image
tags were restored to the verified rollback images without restarting services.

## Paired result emoji controls and production release repair (2026-09-10)

Application candidate `effc8a27befb5a5d7cd9b394507185f77eb609bc` includes the
previously pending v2-only cutover and Clear Prompt rename. The shared Result
card now uses `📥` and `📤` buttons in place of Input/Output labels. Either
button toggles both text rows, with synchronized `aria-expanded` and scoped
`aria-controls`; the trailing expand button and unused label CSS are removed.
Current Result and History reuse the same component. Copy values, stats,
collection actions, transport ownership, and persisted data are unchanged.
The existing Phoenix JS commands own the local disclosure; no new client state,
hook, application dependency, or service is introduced for this interaction.

WEB-TEST-066's regression failed before implementation. The first targeted
Chromium gate passed all four tasks, including mouse and Enter/Space toggles,
paired state, History folding, clipboard, and existing responsive layout.
Reports: `tmp/result-emoji-fast.json`, `tmp/result-emoji-browser.json`.
Screenshot inspection exposed the test image's previously documented missing
emoji glyphs. The browser Dockerfile now pins `font-noto-emoji=2.048-r0`;
`fc-match emoji` resolves Noto Color Emoji. It also updates the unavailable
curl pin to `8.22.0-r0`, verified against the pinned image's Alpine repository.
An uncached build with the corrected curl pin succeeded, followed by the
font-inclusive image build:
`sha256:79123817638bf60b80b4997082326472d8b0b148f93c1939298e1f2d598b7f1b`.
These packages belong only to the test image, not the production frontend.

### Telemetry startup root cause and regression boundary

The instrumented diagnostic run in `tmp/result-emoji-compose-diagnostic.json`
passed, but direct inspection during startup captured
`OTLP exporter failed to initialize with exception :error::badarg` and no
frontend traces while gateway traces were present. The generated production
`start.script` conclusively started the SDK before `gproc`, `grpcbox`, and
`opentelemetry_exporter`. Correct ordering in `extra_applications` and the
compiled application's dependency list did not establish release boot order.
The SDK's batch processor disables span insertion when exporter initialization
fails and later attempts initialization again; early spans can be lost. The
diagnostic pass was therefore not treated as resolution of the earlier failure.

Mix now explicitly places the exporter before the SDK in release applications
and lists the exporter first among the telemetry dependencies. Existing
permanent application modes and the telemetry architecture are unchanged.
The new offline WEB-TEST-009 configuration regression failed before this fix
and passed afterward. The Compose boundary additionally reads the actual boot
script and rejects exporter initialization failures, while retaining its
frontend/gateway Tempo correlation, Loki, Prometheus, and Grafana checks and
their original deadlines. Failure diagnostics now distinguish absent Tempo
search results from missing services/domain correlation without logging bodies.
See the linked upstream startup-order guidance in `docs/self-hosting.md`.

Final fast gate: accepted all 8 tasks; 166 deterministic Phoenix tests passed,
4 opt-in tests excluded; `tmp/result-production-fast.json`. The candidate was
committed and pushed to `origin/main` before full release certification.

### Race-gate timeout fixture repair

The first full gate (`tmp/result-production-release.json`) rejected the
candidate in `go-integration-race`: TEST-025 returned the correct 504 but
reported `calls=0`. The test required profile/database I/O to finish within
the HTTP request's 10ms budget before its blocking caller could start. That
timing assumption is not a production contract.

The exact one-call/deadline-cancellation oracle now runs against the real
RunService and Postgres at the service boundary, where its existing caller
deadline starts after profile lookup. The real HTTP route separately retains
504, cancellation of any started caller, no retry, and rejection of a requested
timeout increase. Default-tag T1 cases cover deployment bounds, including the
unchanged 60-second maximum. No application code, timeout, assertion deadline,
or required service boundary was changed to address this test defect.

### Completed production promotion

Final source `3a721a1fcc72d524800aac27b95729be0b8ce342` was committed and pushed
to `origin/main`. The complete local release selector accepted all 26 tasks
with zero failures and cleanup errors in
`tmp/result-production-release-verified.json` (SHA-256
`88849abb17f787f7dd3a8751e8ec8d4ee4c742a76d723e184b1a9534351a7790`).
[GitHub run 34546660108](https://github.com/prls-co/harden-llm/actions/runs/34546660108)
also passed all four jobs for that exact SHA, including its cold browser-image
build and complete release gate. The earlier failed/cancelled runs are not
substituted for this evidence.

The font-inclusive Result and History screenshots were visually inspected:
both emoji controls render, copy actions remain at the right, and no trailing
expand control remains. Native browser checks passed at 900, 700, and 320px,
including click/keyboard disclosure, paired accessibility state, and patch
retention. Screenshot artifacts are disposable test fixtures, not production
data or committed screenshots.

Production deployment started at `2026-09-11T00:48:52Z` (September 10 local).
Images were built from the clean production worktree at the pushed source,
their version labels checked, then promoted with Compose
`up -d --no-build --no-deps --wait --wait-timeout 300` for only the gateway and
frontend. Both became healthy with matching source labels; the gateway binary
also reports the exact source SHA.

| Service | Live image ID | Retained release tag |
| --- | --- | --- |
| Gateway | `sha256:cd8a408899fe8dc478f799cd77e379ae11ae76a68b39ea777ab27018926c9736` | `harden-llm-gateway:release-3a721a1` |
| Frontend | `sha256:c02637b248639155e16a5664baa0dd97934bc2376939490131ef117bc6f0c7b0` | `harden-llm-web:release-3a721a1` |

Existing rollback tags documented above remain available. Database, Garage,
session-vault, and telemetry services/volumes were not replaced or purged.
The pending v2-only cleanup and Clear Prompt rename are now live as part of
this release; `reconcile-history` independently returns unknown command, while
the supported artifact audit remains healthy.

The authenticated deployed-browser canary accepted the exact live frontend
image using the existing CPA GPT-5.6 Luna profile. It checked Clear Prompt,
both emoji controls and synchronized disclosure, absence of the old expand
button, inline structured stats, History, and logout. Frontend health/login
and API health/readiness returned 200. Anonymous `/` redirects to `/login`;
`/workspace`, `/history` (also with a trace query), and public `/metrics` return
404. The application entry point is `https://harden-llm.prls.co/`.

Live release RPC confirmed boot order
`grpcbox,opentelemetry_exporter,opentelemetry`. Startup logs contained zero
exporter-initialization or observability-setup failures. Tempo trace
`9574ac2075eaf8c8e9f334f6af314eeb`, correlated to the successful canary's
frontend run log, contains both service names and `harden_llm.trace.id`.
Only correlation facts were recorded, not trace or request/response bodies.

The canary deleted its own History entry; a guarded transaction then removed
exactly its one cache entry, matching owner, version, operation hash, creation
timestamp, and smoke nonce. No broad historical purge was repeated. Before
and after this deployment, the new guest record remained at one run, trace,
artifact, and cache entry; operator-local returned to zero in each category.
Garage audit found the one referenced object, no missing/unreferenced objects,
and `healthy:true`. Profiles, credentials, sessions, telemetry, and backups
were preserved. The disposable smoke record/cache cannot be restored by the
application; no user record was removed in this promotion.

The durable, sanitized [production receipt](../plans/evidence/harden-llm/result-emoji-production-certification.json)
records each accepted local task, source/report identities, hosted workflow,
images, live probes, telemetry, and cleanup. `plans/implementation-status.json`
now points to this deployed application identity, so the default deployed
launcher no longer uses its older certification SHA. Subsequent documentation
commits do not change the certified application images.

### Existing dependency-alert qualification

The final push reported three open Dependabot alerts (#3/#4/#5) for indirect
`google.golang.org/grpc v1.83.0`: two high and one medium. The same dependency
was present in the prior deployed gateway revision; this release did not
introduce or upgrade it. The current release's `govulncheck ./...` passed with
zero detected affected calls/imported packages, while reporting four advisory
matches in required modules. That reachability result is not a claim that the
dependency version has no vulnerabilities.

The gateway uses gRPC as the OTLP client to its private Collector, not as a
public gRPC/xDS server; the production dependency graph has no xDS packages.
GitHub identifies 1.83.2 as covering all three reported alerts. Dependency
remediation remains a separate maintenance item; no alert was dismissed and
no dependency change was added to this certified UI promotion. This limitation
is included in the production receipt rather than silently treating the push
warning as resolved.

## Conversation icons for Result and History (2026-09-10)

The user selected `💬` for recorded input and `🤖` for assistant output. Only
the two glyphs in the shared result component change; text disclosure, copy
actions, accessibility labels, token-stat icons, backend, and storage do not.
WEB-TEST-066's exact-glyph regression failed before the component change and
passed afterward. Local fast and browser gates accepted all 8 and 4 tasks,
respectively (`tmp/result-conversation-icons-fast.json` and
`tmp/result-conversation-icons-browser.json`). Result and History screenshots
were inspected with both glyphs rendered and no layout regression.

The initial source `7318260dcce316c52fee2f3c63c1de715c348252` was pushed but
not deployed: [GitHub run 34549014225](https://github.com/prls-co/harden-llm/actions/runs/34549014225)
passed fast, integration, and browser jobs, but its full release gate failed
in the existing History-deletion rollback test. Its initial
`assert_receive` required hydration and the subsequent History request to
start within ExUnit's default 100ms; the failure still showed the workspace
loading screen. This is setup timing unrelated to the rollback oracle.

That test now uses the existing immediate History fixture and separately
awaits hydration and the History task it starts, each with the established
1,000ms async wait. The unused blocked initial-load fixture is removed.
Explicit trace/delete handshakes and every rollback/reload assertion remain.
No application logic, configured timeout, or assertion limit was increased.
The failed release is retained as rejected evidence, not silently retried.

### Verified conversation-icon rollout

Final source `94ada3324a2c3cbede245e2d43c6ab36377f278b` was pushed to
`origin/main`. The corrected local fast gate accepted all 8 tasks, including
166 deterministic Phoenix tests (4 opt-in cases excluded), with no cleanup
errors (`tmp/result-conversation-icons-verified-fast.json`). The focused
rollback and component tests also passed. The application and browser-test
inputs are unchanged from the visually inspected initial candidate; the
additional change is the deterministic test setup described above.

[GitHub run 34549732580](https://github.com/prls-co/harden-llm/actions/runs/34549732580)
passed all four jobs on the final SHA. Its `make test-release` accepted all
26 tasks with no failure or cleanup errors at `2026-09-11T01:32:15Z`.
The complete release gate was run in GitHub, not redundantly repeated locally.

The frontend-only deployment began at `2026-09-11T01:33:14Z`, using Compose
`up -d --no-build --no-deps --wait --wait-timeout 300 harden-llm-web` from the
clean production worktree. Live container `7573f1a00a5a` is healthy with source
label `94ada3324a2c3cbede245e2d43c6ab36377f278b` and image
`sha256:52edb3a68415f0325a439c87419599adeee5870b8fcf89bfae101206a79da025`,
also retained as `harden-llm-web:release-94ada33`. The preceding frontend image
remains available as `harden-llm-web:release-3a721a1` for rollback. The gateway
container, image, and release remain unchanged at `3a721a1`; no backend,
database, session-vault, or telemetry service was replaced.

The authenticated deployed-browser canary accepted the exact live frontend
identity and verified `💬` input / `🤖` output, paired folding, inline stats,
History cleanup, and logout. Frontend health/login and API health/readiness
all returned 200. Frontend startup logs showed no exporter-initialization or
observability-setup failures.

The canary removed its History entry; an exact owner/version/hash/timestamp/
nonce-guarded transaction removed only its one cache entry. The existing guest
run, trace, artifact, and cache counts remain one each; operator-local returned
to zero in all four categories. The artifact audit is healthy, with one
referenced object and none missing or unreferenced. No user record or telemetry
was purged. `plans/implementation-status.json` records the new frontend and
unchanged gateway identities. Subsequent documentation-only commits do not
alter these certified images. The previously documented dependency alerts
remain outside this icon-only application change.

## Cached web search and portable testing guidelines — production (2026-09-14)

Application source `9284df00a3270fd592051352da149077704dc521` was promoted
from `dev` to `origin/main` and deployed to
[production](https://harden-llm.prls.co/) on explicit user request. This brings
cached native/Jina web search, retained-cache response decoding fixes, folded
search evidence in Result and History, and the portable
[LiveView/Go testing guideline](liveview-go-testing-guidelines.md) into production.
Search and non-search both retain caching; there is no search cache bypass.

### Fresh release verification

The canonical browser-free release selector passed **24/24 tasks**, with zero
failures or cleanup errors. It covered Go formatting, lint, build, static,
unit/parity/API/observability, real isolated PostgreSQL/Garage integration and
race checks, Garage restart, backend Compose, vulnerability scanning, and the
frontend compile, deterministic tests, client core, audits, asset build and
release. Phoenix passed **176 tests**, with **4 opt-in cases excluded**.

The command was equivalent to `make test-release`, with an explicit local report:

```bash
PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH \
  node scripts/run-test-tier.mjs --task release \
  --output tmp/search-production-release-2026-09-14.json
```

Report SHA-256:
`73cced6fe5d8a6485ecac46c985dc1d6fbc00d6d909c5e5e7fd88a0a979939aa`.
[Main fast CI](https://github.com/prls-co/harden-llm/actions/runs/34876325169)
and [CodeQL](https://github.com/prls-co/harden-llm/actions/runs/34876316407)
also passed on the exact application SHA. The full release gate ran locally;
the hosted fast check is not described as a hosted full-release run.

Three pre-existing `google.golang.org/grpc` Dependabot alerts remain: #3 and
#4 high, #5 medium. This release did not change `go.mod` or `go.sum` from the
previous production application. `govulncheck` found no affected calls/imported
packages; this is not a claim that all dependency alerts are resolved.

### Deployed identities and HTTP checks

The rollout completed at `2026-09-14T17:48:07.057Z` from the clean production
worktree, replacing only gateway and web with `--no-build --no-deps --wait`.
Both runtime releases and image version labels are the application SHA above.

| Component | Immutable image identity | Container |
| --- | --- | --- |
| Gateway | `sha256:89c0843d7cc5ec9589d2b9579000c6bc7a1ff329c0788f340ab03d6cb0c35f09` | `2fe7e550b634` |
| Web | `sha256:24698d47caa2c7a4e97afc5f0d80a5a509459e39968cd108cef552841d3cf38d` | `e0725481fbc8` |

At `2026-09-14T17:49:51.159Z`, both were healthy with zero restarts. The UI's
`/healthz` and API's `/healthz` and `/readyz` returned 200. Browser-free
cookie/CSRF login, authenticated workspace, and logout passed for both guest
and operator. Anonymous API History returned 401; the existing production
static token returned 200. Guest History and its retained trace were readable,
including array-shaped `attempts`. Served production CSS includes the rules
that hide search details until the response expands.

Shared profile readback matched **31 managed profiles and 21 configured
bindings per account**. Jina was injected only into the gateway. Production
retained its own bearer token, encryption keys, session secrets and data volumes;
no development bearer token or sessions were copied. All verification login
sessions were logged out. Existing two users, one run, one trace, and 62
profiles were preserved; managed credential records increased during sync.
Infrastructure containers and the durable frontend session volume were retained.

No browser was launched and **browser layout was not checked**. No paid
inference or live-search call was made during this promotion. The served-CSS
check and deterministic tests are not presented as visual or upstream-provider
certification. Older browser/provider results elsewhere in this journal remain
historical evidence for their recorded source, not fresh evidence for this SHA.

### Backup, rollback, and documentation handoff

Before deployment, a private production environment backup and PostgreSQL
custom-format archive were retained in
`/home/kirill/.local/state/harden-llm-prod-20260914-asZFvc`. The archive was
restored into an isolated, network-disabled disposable PostgreSQL container;
the retained user/run/trace/profile counts matched. That verification container
was removed. No database migration changed in this release.

The same directory contains `images.yml` (deployed images) and
`rollback-images.yml` (previous exact images and release environment values).
Rollback tags `harden-llm-gateway:rollback-20260914` and
`harden-llm-web:rollback-20260914` retain the prior digests recorded in the
preceding rollout. Use the normal production Compose files plus the rollback
override, retaining environment injection and named volumes; recreate only
the two application services. Image rollback does not undo synchronized
profile/key changes; see [configuration rollback](shared-llm-configuration.md#3-rollback).
The tested archive is available for deliberate data recovery, not an automatic
overwrite of post-deployment user activity.

The sanitized host-local receipt is
`plans/evidence/harden-llm/web-search-production-2026-09-14.json`; this journal
and `plans/implementation-status.json` retain the committed release facts.
Follow-up documentation-only commits do not change these certified application
images or require rebuilding them. Cross-repository guideline adoption remains
tracked separately in [Ops issue #1](https://github.com/prls-co/ops/issues/1).

## Structured repair settings — production (2026-09-15 UTC)

Application source `f285ccdcbf66a597c506491126c37e07b4100bb0` was promoted from
`dev` to `main` and deployed to <https://harden-llm.prls.co/> at
`2026-09-15T01:00:20.687Z`. This changes only the frontend: the repair tooltip
explains the behavior and attempt budget, and profile loading and JSON editing
share the same default rule. Both `false` and `{"enabled": false}` disable
repair; omission remains enabled. WEB-TEST-052 and WEB-TEST-059 cover all six
supported omitted/boolean/object cases through loading, JSON edits, run requests,
and saving.

The fresh browser-free release selector passed **24/24 tasks**, with no failures
or cleanup errors; Phoenix passed **182 tests**, with **4 opt-in tests excluded**.
The report is `tmp/structured-repair-production-release.json`, SHA-256
`5563977fe845b06f4ff9049aebd9ba9c6e64b335ff56c3bf4416a524f95b0259`.
[Main fast CI](https://github.com/prls-co/harden-llm/actions/runs/34915447914) and
[CodeQL](https://github.com/prls-co/harden-llm/actions/runs/34915447689) also passed
on this exact application SHA.

The existing immutable frontend image from the same verified dev source was
reused. Compose replaced only `harden-llm-web`, using
`--no-build --no-deps --wait`. Production environment values and the durable
session volume were retained, and every other production container remained
unchanged.

| Component | Runtime release | Immutable image |
| --- | --- | --- |
| Frontend | `f285ccdcbf66a597c506491126c37e07b4100bb0` | `sha256:2eed4af24d6fcadfd15806159c9725a90ae529001b23bd7be6cb8ffa509cc0ba` |
| Gateway (retained) | `9284df00a3270fd592051352da149077704dc521` | `sha256:89c0843d7cc5ec9589d2b9579000c6bc7a1ff329c0788f340ab03d6cb0c35f09` |

At `2026-09-15T01:01:47.058Z`, both application containers were healthy with
zero restarts. UI health and API health/readiness returned 200. Guest and
operator cookie/CSRF login, authenticated workspace HTML, and logout passed.
The running frontend's release RPC verified the exact new tooltip and all six
repair defaults. HTTP checks cover the initial authenticated LiveView shell;
they do not establish browser rendering or the connected socket behavior.
All verification sessions were logged out. **Browser layout was not checked**,
and no provider call was made.

The sanitized host-local receipt is
`plans/evidence/harden-llm/structured-repair-production-f285ccd.json`.
The previous frontend image, Compose rollback override, and private environment
snapshot are retained in
`/home/kirill/.local/state/harden-llm-repair-f285ccd`. Rollback replaces only the
frontend and retains the same production session volume and settings.

## Clickable field help — production (2026-09-15 UTC)

Application source `f50375e244324718bf71a032193b3117b7861549` was promoted from `dev` to
`main` and deployed to <https://harden-llm.prls.co/> at
`2026-09-15T01:31:08.468Z`. The shared input component now renders each
`?` as a non-submit button that expands or collapses inline help. Buttons
remain outside their field labels, so opening help does not activate a checkbox
or another input. Native button semantics provide keyboard activation; the
client commands update both visibility and `aria-expanded`. WEB-TEST-052
covers all four input variants, independent field IDs, labels, and help content.

Fresh validation passed **80 focused Phoenix tests**, formatting/whitespace
checks, and all **8 browser-free fast tasks** with no cleanup errors.
[Dev fast CI](https://github.com/prls-co/harden-llm/actions/runs/34917161881),
[main fast CI](https://github.com/prls-co/harden-llm/actions/runs/34917188083),
and [CodeQL](https://github.com/prls-co/harden-llm/actions/runs/34917187735) passed
on this application SHA. This routine frontend change did not rerun the full
release suite; the preceding release entry remains retained evidence for the
unchanged backend and infrastructure.

[Dev deployment](https://github.com/prls-co/harden-llm/actions/runs/34917435535)
rebuilt only Phoenix. Production reused that immutable image with
`--no-build --no-deps --wait`. The runtime environment and named session
volume were preserved, and all other production containers remained unchanged.

| Component | Runtime release | Immutable image |
| --- | --- | --- |
| Frontend | `f50375e244324718bf71a032193b3117b7861549` | `sha256:3e66d51c9b5b0ca14db0d5e5fafd3162db69c830fd1596f495a7491a282be3fd` |
| Gateway (retained) | `9284df00a3270fd592051352da149077704dc521` | `sha256:89c0843d7cc5ec9589d2b9579000c6bc7a1ff329c0788f340ab03d6cb0c35f09` |

At `2026-09-15T01:31:45.034Z`, production UI health and API
health/readiness returned 200. Guest and operator cookie/CSRF login, authenticated
workspace HTML, and logout passed. Release RPC rendered the actual shared input
component for checkbox, select, textarea, and number fields and verified the
help buttons, initial hidden text, field associations, and visibility/ARIA
commands. The public hashed stylesheet returned 200 and contained the new help
and focus styles. These checks establish deployed code, assets, and HTTP/auth
behavior; **browser interaction and layout were not checked**. No provider call
was made, and verification sessions were logged out.

The sanitized host-local receipt is `plans/evidence/harden-llm/field-help-production-f50375e.json`,
SHA-256 `f243af10f64ef34fe21f1406bc205b85767d4b8822e354d1d24950bbbfd529a7`. The previous frontend image, rollback Compose
override, and protected environment snapshot are retained at
`/home/kirill/.local/state/harden-llm-field-help-f50375e`.

## Recovery integrity boundaries — production (2026-09-16 UTC)

PR [#47](https://github.com/prls-co/harden-llm/pull/47) merged the recovery
integrity implementation into `main`. The application-bearing feature commit
was `a34e797449d7f6d9fee27485b0855070cce80a47`. PR
[#48](https://github.com/prls-co/harden-llm/pull/48) then upgraded
`google.golang.org/grpc` from `1.83.1` to the patched `1.83.2` release for
GHSA-2v4p-qf9q-27wj. The final production source and runtime release identity
is merge commit `60b74f7224ab8633acf8bb4ea7670307a1c15e18`.

The final browser-free release selector accepted **24/24 tasks**, with no
failures or cleanup errors. It covered Go formatting, lint, build, static,
unit/parity/API/observability, PostgreSQL/Garage integration and race checks,
Garage restart, backend Compose, vulnerability scanning, Phoenix formatting,
compile, deterministic tests, client core, dependency audits, asset build and
release, and the backend verification baseline. The exact report is
`tmp/test-feedback/recovery-r04-final-a34e797.json` with SHA-256
`8a516e6a625db38465e8ef6d06aff976f02a57ac3f51fb836ee5551762469402`.
The dependency-patched tree also passed the same **24/24** release selector;
its report is `tmp/test-feedback/grpc-security-release-c52c438.json` with
SHA-256 `93a2f4ff308c56789a4e2f79753cc2fd93e133c5689f7baa22ed5aee7c26590f`.
GitHub's fast hierarchy and CodeQL checks passed on both PRs:
[recovery test hierarchy](https://github.com/prls-co/harden-llm/actions/runs/35056721663),
[recovery CodeQL](https://github.com/prls-co/harden-llm/actions/runs/35056719688),
[patched test hierarchy](https://github.com/prls-co/harden-llm/actions/runs/35058989764),
[patched CodeQL](https://github.com/prls-co/harden-llm/actions/runs/35058988734), and
[patched aggregate CodeQL status](https://github.com/prls-co/harden-llm/runs/104675221544).
`go test ./...`, `make test-vulnerability`, and the patched release report all
passed; the final Dependabot read-back has zero open alerts.

The final production deployment used the existing `harden-llm` Compose project
and recreated only `harden-llm-gateway` and `harden-llm-web` with
`--no-build --no-deps --wait` after building the patched images. Migration
`0007_cache_projection` had already applied under the normal migration lock; the
database reports migrations `1` through `7`, the cache retains only `owner_id`,
`cache_version`, `operation_hash`, `result`, `created_at`, and `updated_at`, and
the removed cache sidecar tables do not exist. All sixteen Compose services are
healthy/running; infrastructure and named volumes were retained.

| Component | Runtime release | Immutable image | Container |
| --- | --- | --- | --- |
| Gateway | `60b74f7224ab8633acf8bb4ea7670307a1c15e18` | `sha256:7d75ff7b3e923301183a44a61ae19d750db9b7ae87ea53eafe0eda91f4775844` | `6d8f00b01e82` |
| Web | `60b74f7224ab8633acf8bb4ea7670307a1c15e18` | `sha256:cbb385010d370fb70a2efaa0acaa07deccb350b8e58ec55a9b972dbf2709ddb6` | `9c51e7f589e9` |

Both application containers were healthy with zero restarts. Public frontend
`/healthz` and `/login`, API `/healthz`, and API `/readyz` returned HTTP 200.
The existing static token authenticated read-only profile and history requests
(HTTP 200), while anonymous History remained protected (HTTP 401). No provider
or search request was made.

The first recovery replacement attempt was rejected at readiness because
shell-sourcing the production `.env` altered the embedded JSON encryption-key
value. It was not counted as a deployment success. The accepted recovery and
patched deployments used Compose's native `--env-file` parser, preserved the
same data and session volumes, and introduced no schema or configuration
rollback. Pre- and post-deployment identities are retained in the host-local
receipts under `/home/kirill/.local/state/harden-llm-recovery-9b4a400` and
`/home/kirill/.local/state/harden-llm-recovery-60b74f7`.

No browser was launched and browser layout/native-event behavior was not
checked. No live provider was called. Those remain separate opt-in gates under
the repository testing policy.

The source documentation update after this deployment is a documentation-only
checkpoint; it does not change the application images or require a rebuild.

## Opt-in browser and live search canary — production (2026-09-16 UTC)

The browser-free recovery release was followed by the explicitly authorized
native-browser canary against the exact deployed application-bearing release
`60b74f7224ab8633acf8bb4ea7670307a1c15e18`. The frontend container remained
healthy at image `sha256:cbb385010d370fb70a2efaa0acaa07deccb350b8e58ec55a9b972dbf2709ddb6`;
the gateway remained healthy at image
`sha256:7d75ff7b3e923301183a44a61ae19d750db9b7ae87ea53eafe0eda91f4775844`.
Web health/login and API health/readiness probes all returned HTTP 200.

The real Chromium canary authenticated, selected `CPA GPT-5.6 Luna`, enabled
web search, completed one bounded live provider request, verified returned
search metadata and rendered search evidence, exercised result and trace
controls, inspected request/response/cURL projections, deleted only matching
canary history records, logged out, and left zero screenshots. The recovery
policy contract was also checked: the removed escalation control is absent.

The canary test was updated to match the intentional recovery topology and to
make persisted search state and cleanup idempotent. This changed only the local
certification harness; the deployed images and production configuration were
not modified. The sanitized receipt is
`plans/evidence/harden-llm/deployed-browser-search-60b74f7.json`.

This is targeted native browser/provider evidence, not full visual-layout
certification; `browserLayoutChecked` remains false. The broader browser suite
and separate live structured-call workflow were not run.

## Reusable numbered pagination — production (2026-09-17 UTC)

Application source `2be0685214b3d16bee4c71abd40ca19837b8b16b` was pushed to
`main` and deployed to <https://harden-llm.prls.co/> at
`2026-09-17T03:23:13.496003586Z`. This release adds the additive numbered
History contract (`page` plus the existing `limit`), strict wire decoding, the
owner-scoped repeatable-read count/page query, and the reusable
`PrlsUI.Pagination` controls. Legacy cursor History remains supported.

The browser-free release selector accepted **24/24 tasks**, with zero failures
and cleanup errors. Phoenix passed **210 tests**, with **4 opt-in tests
excluded**. `make test-fast` accepted all 8 tasks, `make verify` passed, and
the canonical PostgreSQL integration task passed, including the real pagination
measurement and snapshot checks. GitHub's push hierarchy passed its exact-SHA
fast gate in [run 35177508625](https://github.com/prls-co/harden-llm/actions/runs/35177508625).
The bounded measurement receipt is
`plans/evidence/harden-llm/reusable-pagination-test-232.json`; the sanitized
deployment receipt is
`plans/evidence/harden-llm/reusable-pagination-production-2be0685.json`.

Images were built from the clean production checkout at the pushed source and
only `harden-llm-gateway` and `harden-llm-web` were recreated with Compose
`--no-build --no-deps --wait`. All sixteen Compose services remained running;
the two application containers were healthy with zero restarts. The existing
database, Garage, telemetry, and frontend session volumes were retained, and
the database still reports migrations `1` through `7`; this release contains
no schema or data migration.

| Component | Runtime release | Immutable image | Container |
| --- | --- | --- | --- |
| Gateway | `2be0685214b3d16bee4c71abd40ca19837b8b16b` | `sha256:08959dbe7682cc93fb2163de043cafdadaf28f8c9c94eaa098b3308f3721c45d` | `59ac1004d0cdf6db8adbf39cbd640abc639592f6e4740af1e2eb91b78f6c5a02` |
| Web | `2be0685214b3d16bee4c71abd40ca19837b8b16b` | `sha256:43a7c3db143023fd9f0e42fc6fef217006dfd186fcf73e0f406dc2ebd7fe562f` | `0f4ec8c957abc6bebbb16b170f801742df9bdbc09e880c2ed739bd575343ab39` |

The public frontend `/healthz` and `/login`, API `/healthz` and `/readyz`,
and authenticated read-only checks passed. Anonymous History remained
protected with HTTP 401. The existing static token returned HTTP 200 for
profiles and numbered History; the numbered response contained `pagination`
and no `nextCursor`. Guest and operator cookie/CSRF login, authenticated
workspace HTML, and logout each passed. No provider or search request was
made, and all verification sessions were logged out.

Rollback safeguards retain
`harden-llm-web:rollback-pagination-2be0685` and
`harden-llm-gateway:rollback-pagination-2be0685`, with the same named data and
session volumes. The gateway rollback image is an exported filesystem snapshot
of the healthy pre-deployment `60b74f7` container because Docker no longer
exposed that container's original image as a local inspectable tag; its
pre-deployment digest remains recorded in the prior recovery receipt. Rollback
recreates only the two application services and does not rewind database
migrations or synchronized configuration.

No browser was launched and browser layout/native-event behavior was not
checked. The reusable pagination implementation is production deployed, while
the app-dev extraction and any future package split remain planned follow-up
work.

## Pagination hardening and compact toolbar — production (2026-09-17 UTC)

Application source `a4355386f6060a9594eb196ffbd9c1fb9221f2fe` was pushed to
`main` after the corrective pagination implementation and deployed to
<https://harden-llm.prls.co/>. The web container was recreated from the clean
production checkout at `2026-09-17T14:52:27.698443890Z`; the gateway was not
rebuilt or restarted.

This follow-up hardens the reusable contract: explicit older-page Refresh now
reloads the requested page while passive run completion preserves an older
view and exposes the rendered changed banner; explicit History routes open
folded state without making ordinary root navigation eager; the component is
one wrapping toolbar with the complete First/Previous/numbered/Next/Last,
jump, and page-size controls; ordered token rendering, native semantics,
effective metadata, exact numbered item cardinality, cancellation, and two
independent consumer owners are covered by deterministic regressions. The
fresh asset gate verifies the component-owned Tailwind rules.

| Gate or production check | Result |
| --- | --- |
| `make test-fast` | accepted: 8 tasks, no failure or cleanup error |
| Pinned frontend deterministic suite | 222 passed, 5 opt-in/asset/Compose/deployed exclusions |
| `make test-release` | accepted: 25 tasks, zero failures and cleanup errors; includes backend verify, Compose smoke, assets, and `WEB-TEST-082` |
| Exact-SHA GitHub fast hierarchy | passed in [run 35235585902](https://github.com/prls-co/harden-llm/actions/runs/35235585902); browser, integration, and release jobs were skipped by the push policy |
| Exact-SHA CodeQL | passed in [run 35235585303](https://github.com/prls-co/harden-llm/actions/runs/35235585303) |
| Public probes | frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Served asset | hashed login CSS returned the pagination width, spacing, jump-input, active, and focus selectors |
| Authenticated read-only API | static-token profiles, numbered History, and legacy cursor History returned HTTP 200; numbered response had `pagination`, no `nextCursor`, and exact item cardinality |
| Authenticated browser-session HTTP boundary | operator login/workspace HTML returned 200; direct CSRF logout returned 302 to `/login`; a separate login-page probe returned 200 |

The local release selector supplied the integration/backend evidence omitted
by the push workflow; no browser or provider task was started. No provider or
search request was made. Anonymous History remained protected with HTTP 401.

| Component | Runtime release | Immutable image | Container |
| --- | --- | --- | --- |
| Web | `a4355386f6060a9594eb196ffbd9c1fb9221f2fe` | `sha256:6353164955d4dfb7bf43edfd46437c572eb75236568a210ba191b828b6366ff5` | `7e4daf54fca7d4e6dc3389c792605ed46e1f410a9fbb2a3094adb4c443fe8055` |
| Gateway | `2be0685214b3d16bee4c71abd40ca19837b8b16b` (unchanged) | `sha256:08959dbe7682cc93fb2163de043cafdadaf28f8c9c94eaa098b3308f3721c45d` | `59ac1004d0cdf6db8adbf39cbd640abc639592f6e4740af1e2eb91b78f6c5a02` |

All sixteen Compose services remained running; the web and gateway were
healthy with zero restarts. The existing Postgres, Garage, telemetry, and
`harden-llm_harden-llm-web-sessions` volumes were retained. This release has
no schema or data migration. A host-local custom-format Postgres checkpoint,
its validated TOC, and a private environment checkpoint are retained under
`/home/kirill/.local/state/harden-llm-pagination-a435538.3CRhxx`; the backup
contains operational data and credentials and is not committed.

The previous web image was the healthy running image immediately before this
rollout and remains runnable as
`harden-llm-web:rollback-a435538`, resolving to
`sha256:43a7c3db143023fd9f0e42fc6fef217006dfd186fcf73e0f406dc2ebd7fe562f`.
Rollback can recreate only the web service while retaining the unchanged
gateway and named data/session volumes; it does not rewind database state or
configuration. The gateway's running image remains the exact pre-deployment
identity above and was not replaced.

No browser was launched, so one-row geometry, responsive wrapping, keyboard
delivery, native focus behavior, and LiveSocket browser behavior remain
unverified. The unrelated local edit to
`frontend/test/browser/deployed_canary_test.exs` was preserved and was not
part of this release.

### Pagination closeout and conformance audit

The application implementation follows `PLAN-HLLM-REUSABLE-PAGINATION-002`
without an application or design divergence. The verified checkpoint was
pushed directly to trusted `main`; no feature branch or pull request remained
to merge, so a separate merge operation was not applicable. This was the
authorized production route. Only the web service was recreated; retaining the
gateway, data/session volumes, and synchronized configuration was intentional.

No KER was created because the checkpoint changes no timeout, retry budget,
performance SLO, provider, persistence, or ownership contract. No dedicated
pagination issue exists, and the closed utility-llm audit issue was not
reopened because this release introduced no new utility-llm audit finding.
The private production backup recorded above is an intentional recovery
artifact. The transient local frontend build outputs used by `WEB-TEST-082`
were removed after verification; unrelated ignored historical artifacts and
the unrelated browser-test edit were preserved.

One operational deployment note remains for follow-up: the clean production
checkout did not contain every required observability environment value, so
the deployment command supplied those already-running production values in
memory without printing, changing, or committing them. This did not change
the application plan or runtime configuration, but the deployment environment
file should be reconciled separately for repeatability.

## Production configuration reproducibility tooling (2026-09-17 UTC)

`PLAN-HLLM-PRODUCTION-CONFIG-001` implemented the reusable
`scripts/production-config.mjs` boundary and its host descriptor contract. The
implementation checkpoint is `ac72817`; the documentation/status closeout is a
separate commit so the code revision remains independently identifiable. The
entrypoint parses the approved production, shared-observability, and shared
application files; passes only the existing `sharedApplicationVariables()`
allowlist as process environment; resolves the fixed Compose graph; compares
declared service configuration and retained image/release/mount identity; and
keeps `apply` explicit and scoped. It never shell-sources dotenv data, prints
resolved values, runs profile synchronization, or recovers missing values from
containers.

| Gate or operational check | Result |
| --- | --- |
| TEST-233 / TEST-234 | Passed in `make test-static`; source ownership, precedence, ambient isolation, semantic comparison, no-op, scoped apply, and redaction cases are green |
| TEST-235 | Passed in `make test-production-config`; native Compose 2.40.3 `config` preserved JSON, dollar signs, intentional empties, defaults, and ordered file precedence without starting a container |
| `make test-fast` | Accepted: 8 tasks, no failure or cleanup error |
| Initial fresh-process production check | Resolved all three approved sources; runtime inspected; only `harden-llm-gateway.image-reference` reported |
| Post-remediation production check | Equivalent after the scoped gateway image inventory repair |
| Initial no-op safety | All 16 long-running Compose container IDs and restart counts were unchanged; no `up`, recreate, pull, build, or profile-sync operation was run |
| Public browser-free probes | Frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |

At the initial closeout, the retained gateway container digest was not
addressable by the Compose tag recorded in the descriptor; the local tag
resolved to a different image. The tool correctly blocked `apply` before
`up`. The descriptor is `/home/kirill/.config/harden-llm/production.json` and
is not committed. Its repository-safe schema is
`config/production-config.example.json`.

The missing image was not recoverable byte-for-byte from local Docker state or
the retained filesystem snapshot. The exact recorded source
`2be0685214b3d16bee4c71abd40ca19837b8b16b` was rebuilt with the pinned
Dockerfile, producing the explicitly new image identity
`sha256:92dca0ca12f26d3748cb94db935bc2fe6c5d68e7abe5844faf36841f467f09a3`
under the never-reused tag `harden-llm-gateway:release-2be0685-r1`. Only the
gateway was recreated through the scoped apply; it is healthy, reports the
expected source release, and the post-apply preflight is equivalent. No
credentials, volumes, migrations, provider calls, or browser checks were
involved.

No browser, provider, backup-restore, or profile-sync operation was authorized
or run. The unrelated local browser-test edit remains preserved.

## Gateway image inventory repair (2026-09-17 UTC)

The production gateway was intentionally recreated only after the replacement
image passed focused gateway tests and matched the recorded source release.
The before/after runtime identities were:

| State | Image | Container | Health | Restarts |
| --- | --- | --- | --- | --- |
| Before | `sha256:08959dbe...` | `59ac1004...` | healthy | 0 |
| After | `sha256:92dca0ca...` | `b1d1016e...` | healthy | 0 |

The new image is a source-equivalent rebuild, not a byte-identical recovery of
the unavailable original. The production descriptor now points to
`harden-llm-gateway:release-2be0685-r1`; a fresh check returned `equivalent`.
All other long-running project services remained running, and frontend/API
health and login probes returned HTTP 200. The temporary probe tag was removed
after the release tag was verified.

## Bounded recovery diagnostics and progress — production (2026-09-18 UTC)

Application source `12b0478af9ef59c36a08011c5556d8e37ff9625c` was pushed to
`main` and deployed to <https://harden-llm.prls.co/> at
`2026-09-18T20:46:24Z`. This release adds the bounded six-stage recovery
topology, explicit JSON-repair and rerun targets, per-attempt diagnostics and
trace origin, incremental provider-stream accounting, request-bound REST SSE,
and client progress decisions. The gateway was applied at
`2026-09-18T20:45:57Z`; the web service followed at `20:46:24Z`.

| Gate or production check | Result |
| --- | --- |
| `make test-release` for the implementation checkpoint | Accepted: 27 tasks, zero failures and cleanup errors |
| `make test-fast` after the CI-race fix | Accepted: 9 tasks, zero failures and cleanup errors |
| Pinned Phoenix suite after the CI-race fix | 228 passed, 5 opt-in/asset/Compose/deployed exclusions |
| Public probes | Frontend `/healthz`, `/login`; API `/healthz`, `/readyz`: HTTP 200 |
| Authenticated read-only API | Profiles, state, and History returned HTTP 200; anonymous History remained HTTP 401 |
| Database migration | Migrations `1` through `8` present; migration `0008_recovery_stages.sql` applied once |
| Runtime health | Gateway and web healthy with zero restarts; all 16 Compose project services remained running |

| Component | Runtime release | Immutable image | Container |
| --- | --- | --- | --- |
| Gateway | `12b0478af9ef59c36a08011c5556d8e37ff9625c` | `sha256:9395f2465e32a5f3b00802e5eff24ad7d98f5d717e63acd0a0aeba84f6618673` | `948843fb24d3` |
| Web | `12b0478af9ef59c36a08011c5556d8e37ff9625c` | `sha256:8d9ad9c846cdcfe9971bd201ecc8aef9d3aec775659bd60ba34f6ae1c8067b1c` | `21a1532485ba` |

The existing Postgres, Garage, telemetry, cache, and frontend-session
volumes were retained. Before migration, a private custom-format Postgres
checkpoint and environment/configuration copies were written under
`/home/kirill/.local/state/harden-llm-recovery-12b0478`; the database dump is
`application.dump` (SHA-256
`f83a7de99d397f44967ef801555e5dc7532dcdfa620a9e604463461a78b85607`) and its
validated `pg_restore --list` contained 87 entries. No backup contents or
credentials are committed.

The approved shared profile synchronization converted the existing 31-profile
catalog to schema 3 and retained its 21 configured credential bindings. The
read-only API confirmed all profiles at schema 3 and state schema 3, with the
explicit `jsonRepair` and `rerun` branches. Existing profiles preserve their
same-generation four-attempt repair policy. The default rerun target is
`CPA GPT-6 Astra` with Astra-low then Astra-high JSON repair, but no Astra
profile was invented: the current catalog contains zero Astra profiles. Until
an approved Astra profile is provisioned, an Astra rerun fails with the
explicit missing-profile diagnostic rather than silently selecting another
model.

The profile-widget CI failure was corrected by waiting for the first
asynchronous state save before starting the queued cache update; this is a
deterministic test synchronization, not a production timeout increase. The
follow-up test/documentation commit does not change the deployed image.

No provider or paid search call was made. No browser was launched, so visual
layout, native browser events, LiveSocket proxy flushing, and browser SSE
behavior remain unverified. The unrelated local edit to
`frontend/test/browser/deployed_canary_test.exs` was preserved and was not
part of this release.

## Astra profile and live recovery closeout (2026-09-19 UTC)

The external CPA prerequisite is now provisioned and verified. CPA upstream
commits `f375487d29a06bd4cb0ad204cc19dbcf6e7dfb6d` and
`f447bf5cba7aa28f6a242284d166b338e37a4d47` are present on its remote `main`;
the running CPA image is
`sha256:99bedd436cf04530451aeff67b88d3e76dfff2f2c48691dbf68d07e0c27c7288`.
The harden-llm production gateway remains
`sha256:9395f2465e32a5f3b00802e5eff24ad7d98f5d717e63acd0a0aeba84f6618673`;
the web service is release `0f7544f`, image
`sha256:ff5503b38bbb01b4a326adaa5021e6bd53cb4e225c9fc6d69ecc7d88947b96de`.
Both services were healthy during verification.

The trusted profile synchronization read back **32 managed profiles and 22
configured bindings** for both guest and operator accounts. `CPA GPT-6 Astra`
is configured for `gpt-6-astra` over the Responses protocol, with the required
lowest/middle/highest reasoning choices and the default rerun/recovery
topology. Its Standard short-context pricing is $10/M input tokens, $1/M
cached-input tokens, $12.50/M cache-write tokens, and $50/M output tokens;
the profile stores the corresponding per-token values. These are the official
OpenAI rates, not CPA's internal accounting values; see the [OpenAI API
pricing](https://developers.openai.com/api/docs/pricing) page.

| Gate or production check | Result |
| --- | --- |
| Deployed browser canary (`--allow-browser`) | Passed. Release identity, web/API health and login probes returned 200; the deployed retry/rerun UI exposed all three Astra pickers and `lowest`, `middle`, and `highest` reasoning options. The bounded Luna web-search smoke and history cleanup also passed. |
| Bounded live Astra request | Passed with HTTP 200 through `https://harden-llm-api.prls.co/api/v1/run`; provider was invoked, the structured result succeeded on attempt 1, and the trace request/response resources were available. |
| Live Astra usage/cost | 45 input tokens, 14 output tokens, 59 total; 2,884 ms total call duration; exact profile cost `$0.00115`; no over-budget time. |
| History cleanup | Passed with HTTP 200; the smoke run was removed after trace readback. |
| `mix format --check-formatted` and `git diff --check` | Passed. |

The credential-free embedded 28-profile catalog was intentionally left
unchanged. The approved external managed JSON catalog remains the source of
production profile availability; a fresh environment must run the trusted
profile synchronization before enabling the Astra defaults. No provider
secret, response body, or bearer token is committed.

## Recursive profile widget and Mint security patch — production (2026-09-21 UTC)

The recursive LLM-profile widget release was promoted from `main` at
application-bearing source SHA
`fad2c0153583eba9a63e274038f7e736d06cfd55`. This checkpoint also upgrades
the frontend lockfile from Mint `1.10.0` to `1.10.1`, resolving the release-gate
HTTP/1 response-smuggling advisory. The prior Mint advisory was not waived:
`mix hex.audit` passed with no retired or security-advisory packages.

| Gate or production check | Result |
| --- | --- |
| `make test-fast` | Passed: 9 tasks, zero failures and cleanup errors |
| `make test-release` | Passed: 27 tasks, zero failures and cleanup errors; browser-free release gate |
| Focused recursive-widget/frontend suites | Passed: 106 tests |
| Production configuration | `production-config apply` converged the selected web service; a subsequent full check was `equivalent` |
| Web runtime | Healthy, source release `fad2c0153583eba9a63e274038f7e736d06cfd55`, image `sha256:6217ade53b3e70e421800d3d8ce28a51fe559da9c19e0349c123e993d65b5251`, container `3c7a52b238eb` |
| Public probes | Frontend `/healthz` and `/login`, API `/healthz` and `/readyz`: HTTP 200 |
| Authenticated read-only API | `/api/v1/profiles` and `/api/v1/history?limit=1`: HTTP 200 |

The gateway and infrastructure services were not recreated. Existing Postgres,
Garage, telemetry, cache, and frontend-session volumes were retained. The
previous web image `harden-llm-web:release-0f7544f` remains available for
rollback. No browser canary or paid-provider call was run in this deployment;
those remain explicitly separate checks. The production descriptor and runtime
identity are the authoritative deployment record; this documentation commit is
not a new application image.

## Inherited recovery-policy clarity and SSE lifecycle fix — production (2026-09-21 UTC)

The follow-up recovery-policy UI and SSE lifecycle fix was promoted from `main`
at application-bearing source SHA
`3201fd249f86031292be1c47acf64e0eb8a4540b`. Terminal JSON-repair targets now
identify their inherited retry policy instead of presenting an empty-looking
retry editor. The REST SSE worker also closes the stable progress channel it
passed to the run service; this prevents a fast completion from closing the
handler's nilled drain variable. TEST-252/TEST-253 now exercise repeated fast
SSE completions under the race detector.

| Gate or production check | Result |
| --- | --- |
| `make test-fast` | Accepted: 9 tasks, zero failures and cleanup errors |
| Managed integration race lane | Accepted: `go-integration-race`, zero failures and cleanup errors |
| `make test-release` | Accepted: 27 tasks, zero failures and cleanup errors; browser-free release gate |
| Production configuration | Web-only `production-config apply` completed; subsequent full check was `equivalent` |
| Web runtime | Healthy, source release `3201fd249f86031292be1c47acf64e0eb8a4540b`, image `sha256:299439921295e6037a0cc01e1b1893e5bd1c2e441b740021479ca6666c1e5276`, container `23f8699349a6` |
| Public probes | Frontend `/healthz` and `/login`, API `/healthz` and `/readyz`: HTTP 200 |
| Authenticated read-only API | `/api/v1/profiles` and `/api/v1/history?limit=1`: HTTP 200 |
| Runtime preservation | Gateway remained healthy at image `sha256:9395f2465e32a5f3b00802e5eff24ad7d98f5d717e63acd0a0aeba84f6618673`; all 16 Compose project services remained running |

The previous web image `harden-llm-web:release-fad2c01` remains available as
the rollback target. Existing Postgres, Garage, telemetry, cache, and
frontend-session volumes were retained; no gateway or infrastructure service
was recreated. No browser was launched and no paid-provider call was made, so
visual layout, native browser events, and live-provider behavior remain outside
this browser-free deployment check.

## Artifact publication grace and bounded capacity reports — production (2026-09-22)

The gateway artifact reconciler now defers publication journal rows for the
bounded 30-second publication-to-canonical-metadata window. TEST-060 reproduces
the prior deletion race and verifies that fresh publication survives while
aged uncommitted orphans still converge. TEST-278 bounds serialized artifact
detail samples without changing the 1 MiB report ceiling. The changes were
promoted from `main` at application source SHA
`d85f7dbf3be7dccf2f5c8f21fd161d4bc91631ec`.

| Gate or production check | Result |
| --- | --- |
| Exact-SHA browser-free `make test-release` | Passed all 28 tasks in 15m26s; integration 82.306 s, integration-race 205.498 s, Compose smoke 238.340 s, Go race 250.306 s; no task timeouts or cleanup errors/warnings. [Run 35718249789](https://github.com/prls-co/harden-llm/actions/runs/35718249789) |
| Main-branch `make test-fast` | Passed in 1m45s. [Run 35719965824](https://github.com/prls-co/harden-llm/actions/runs/35719965824) |
| Production gateway | Healthy, zero restarts; local immutable image ID `sha256:ac30bb305f9cd4711c15acf35eb6fb57b0c91c2e6d21d23a7c27ede403a864e9`, OCI version label matches the full source SHA. |
| Production configuration | Scoped gateway apply and subsequent gateway candidate check passed; combined gateway/web configuration is `equivalent`. Web stayed at its prior release/image; no database, infrastructure, web, session, or volume change. |
| Public probes | API `/healthz` and `/readyz`, web `/healthz` and `/login`: HTTP 200. |
| Read-only artifact inventory | Healthy, complete scan: 5 objects/metadata references, zero missing or unreferenced objects, zero active operations, not truncated. |
| Capacity disposition | `insufficient_evidence`; synthetic correctness and exploration are not production capacity/cost certification. No SLO, invoice, exact RSS, or storage-used measurements were supplied; no topology change was made. |
| Browser/provider checks | Not run. This was a browser-free release and no paid provider call was made. |

The repository has no configured remote container registry target or publishing
workflow. Source and CI evidence are on GitHub `main`; the production image is
the immutable local image on the existing Docker host, not a claimed registry
publication. The prior gateway image `harden-llm-gateway:release-12b0478`
(`sha256:9395f2465e32a5f3b00802e5eff24ad7d98f5d717e63acd0a0aeba84f6618673`)
and a private descriptor checkpoint remain available for rollback. The
checkpoint directory is mode 700 and its descriptor copy is mode 600.

Follow-up risks: observe the next failed/canceled test's owned-resource
inventory; recheck the production artifact backlog after meaningful traffic and
verify orphan convergence without manual deletion; obtain representative
traffic/SLO, invoice, process-memory, and storage-used data before capacity or
cost claims; review the shared host's swap/I/O trend and cold-cache image-build
cost. The read-only `docker system df` query did not return within 60 seconds
and was stopped, so exact Docker image/cache/volume allocation remains unknown;
repeat that inventory during a quieter maintenance window. GitHub also reports
an existing `actions/checkout@v4` Node deprecation notice and the scheduled
`ubuntu-latest` migration to Ubuntu 26 on 2026-10-19; both are nonblocking
maintenance items.

## Private GHCR publication and gateway-only production promotion — production (2026-09-22 UTC)

The publisher and OCI source metadata were promoted from `main` at
application-bearing source SHA
`6887fcd8146961dc64598dd7a236e7a9fc522c9c`. This follows the prior
`d85f7db...` gateway deployment, which preceded the registry publisher. The
image was built from the certified `main` SHA, published to the private GHCR
package, and deployed by immutable digest. This documentation closeout is not a
new application image.

| Gate or production check | Result |
| --- | --- |
| Main `make test-fast` | Passed all 10 T0-T2 tasks, `accepted=true`, no failure or cleanup issue. [Run 35726127323](https://github.com/prls-co/harden-llm/actions/runs/35726127323) |
| CodeQL | Passed on the exact source SHA. [Run 35726126610](https://github.com/prls-co/harden-llm/actions/runs/35726126610) |
| Exact-source browser-free `make test-release` | Passed all 28 tasks in 13m34s; `accepted=true`, no task failure, timeout, cleanup error, or cleanup warning. Browser, explicit lifecycle-fault, and capacity jobs were not selected. [Publisher run 35726391122](https://github.com/prls-co/harden-llm/actions/runs/35726391122) |
| GHCR artifact | Private package `ghcr.io/prls-co/harden-llm-gateway`; source/run-qualified tag `6887fcd8146961dc64598dd7a236e7a9fc522c9c-35726391122-1`; immutable digest `sha256:036d82749a1e5a29e36c848d5fca955c4b416858c9ea272f2cf1b4428210905b`; platform `linux/amd64`. Publisher report artifact: `harden-llm-gateway-6887fcd8146961dc64598dd7a236e7a9fc522c9c-35726391122-1`. |
| Supply-chain metadata | OCI source is `https://github.com/prls-co/harden-llm`; revision and version labels equal the full SHA. Pulled binary `version` matches it. Attached BuildKit `mode=max` provenance identifies the VCS source/revision and build argument. Provenance is attached but unsigned. |
| Production gateway | Healthy, zero restarts; container `7d8b8bb25e0576c20a3cb81c14d86fe90eedeffa1b8621a4b6ea2841cc03c457`; image ID/configured digest is `sha256:036d82749a1e5a29e36c848d5fca955c4b416858c9ea272f2cf1b4428210905b`; runtime OCI revision/version and `HARDEN_LLM_RELEASE` match the source SHA. |
| Production configuration and scope | Gateway-only `production-config apply` completed; subsequent gateway+web check was `equivalent`. Web remained healthy and unchanged at image `sha256:299439921295e6037a0cc01e1b1893e5bd1c2e441b740021479ca6666c1e5276`, source `3201fd249f86031292be1c47acf64e0eb8a4540b`. No database, infrastructure, telemetry, session, or volume was changed. |
| Public probes | API `/healthz` and `/readyz`, web `/healthz` and `/login`: HTTP 200. |
| Read-only artifact inventory | `healthy:true`, five scanned objects and five metadata references, zero active operations, zero missing/unreferenced objects, and `truncated:false`. |
| Rollback | Prior local gateway image `harden-llm-gateway:release-d85f7dbf3be7dccf2f5c8f21fd161d4bc91631ec` / `sha256:ac30bb305f9cd4711c15acf35eb6fb57b0c91c2e6d21d23a7c27ede403a864e9` remains available. Mode-600 pre-deploy descriptor backup is `/home/kirill/.config/harden-llm/rollout-6887fcd.ocJxGl/production.before.json` in a mode-700 directory; its SHA-256 is `16b9d8b99115eb195c40dc741d7aec095cec1706d1ebc9c387ceb3b369a6b780`. |
| Browser/provider checks | Not run. No browser or paid provider call was authorized or needed for this browser-free image promotion. |

The descriptor was updated atomically after recording its previous exact hash.
A normalized before/after comparison, excluding only gateway expected image,
image reference, identity release, and service release override, was identical.
The live descriptor is mode 600 with SHA-256
`978deb24665dfa227caf4bcda443f0a4b63ab2f0330f7db0e46f72f34fb18d4a`. The
gateway was the only recreated service; the web and persistent dependencies
remained in place.

### Remaining risks and follow-up

- Capacity and cost remain `insufficient_evidence`. The point-in-time host
  sample had 12 CPUs, 32.75 GB RAM, about 5.97 GB available, root filesystem
  70% used with about 291.5 GB free, and memory PSI at 0.00. Swap was nearly
  full (about 8 GiB used), and the brief IO-PSI sample was nonzero. Monitor swap
  and I/O under representative production traffic before any capacity claim or
  topology change.
- `docker system df` exceeded its 60-second observation bound earlier, so exact
  image/cache/volume allocation remains unknown. Repeat during a quieter window;
  do not prune production Docker data to obtain a measurement.
- BuildKit provenance is unsigned. Decide whether signing is required before
  claiming stronger supply-chain identity, and define GHCR retention/restore
  and disaster-recovery expectations with a tested recovery path.
- Obtain a production SLO/operating point, representative traffic, provider
  invoice, process RSS, and storage-used measurements before running a capacity
  holdout or making cost claims. EVAL-011 remains conditional and unrun.
- The `ssh shaman` alias did not match a trusted host key. Host-key checking was
  not bypassed; the active workspace and `default` Docker socket were on host
  `shaman`, so local probes and deployment used that daemon. Establish trust
  from a known channel before using remote SSH in the future.
- Main fast CI reported that `actions/cache@v4`, `actions/checkout@v4`,
  `actions/setup-go@v5`, `actions/setup-node@v4`, and
  `actions/upload-artifact@v4` target Node 20 and were forced to run on Node 24;
  dependency-level Node deprecations also appeared. The gate passed. The new
  publisher pins third-party actions to full commit SHAs; review the shared fast
  workflow's action upgrades separately. GitHub's announced `ubuntu-latest`
  migration to Ubuntu 26 on 2026-10-19 is another nonblocking maintenance item.

## GHCR publisher retirement and local image transition — 2026-09-22

ADR-HLLM-028 retires registry publishing from the active build/deployment
path. The private publication below remains a historical fact, but its package
was subsequently deleted with owner approval; see the cleanup follow-up at the
end of this section. Production and active source/test gates no longer depend
on GHCR. The specification and restoration details are in
`plans/gateway-image-build-deployment-spec.md`,
`plans/gateway-image-build-deployment-kers.md`, and
`docs/archive/README.md`.

| Gate or production check | Result |
| --- | --- |
| Main retirement commit | `250ea15cfe1172e0df3d3e23ab114f913e6d711c` was pushed to `main`. |
| Local `make test-fast` | Passed 10/10 T0-T2 tasks; every result status was zero, `accepted:true`, `firstFailure:null`, and no cleanup errors or warnings. Report: `tmp/test-feedback/runner-1790084860714-3346015-b8dc2dd4e1572659.json`. |
| Hosted main fast checks | Passed on the exact retirement commit. [Run 35736137087](https://github.com/prls-co/harden-llm/actions/runs/35736137087). Browser, T3 integration, lifecycle, capacity, and release suites were not selected; this change removes publisher code and changes documentation/test selection without modifying application code or the Dockerfile. |
| CodeQL | Passed on the same exact source SHA. [Run 35736136108](https://github.com/prls-co/harden-llm/actions/runs/35736136108). |
| Static/tier and archive validation | `node scripts/verify-test-tiers.mjs` accepted the manifest; TEST-283 and the publisher test/workflow are absent from active selections. The compressed source bundle lists exactly the historical workflow, contract test, and Dockerfile; SHA-256 `60b771ebdb807f306557f383208d6c2c30e6b6cb87ebfc0337f7f8001bb6c785`. `git diff --check` passed. |
| Production image reference | Local tag `harden-llm-gateway:release-6887fcd8146961dc64598dd7a236e7a9fc522c9c` resolves to the already-deployed image ID `sha256:036d82749a1e5a29e36c848d5fca955c4b416858c9ea272f2cf1b4428210905b`, platform `linux/amd64`. OCI revision/version and isolated `version` output equal the application SHA. No image rebuild or application-image change was made. |
| Descriptor transition | Original mode-`0600` descriptor SHA-256 `978deb24665dfa227caf4bcda443f0a4b63ab2f0330f7db0e46f72f34fb18d4a` was checkpointed at `/home/kirill/.config/harden-llm/rollout-image-retirement-O8EXjA/production.before.json` (directory mode `0700`, file mode `0600`). Only `serviceImageOverrides.harden-llm-gateway` changed to the local tag; current descriptor SHA-256 is `dee88bf4cae1d29c17202b949c27a492a0180beceb383f5042bd2fc198876a0f`, mode `0600`. |
| Scoped production config | Gateway-only `check` and `apply` with expected SHA `6887fcd8146961dc64598dd7a236e7a9fc522c9c` both reported `equivalent`; the two-application check also reported `equivalent`. No container recreation was needed because the local tag is the exact image already running. The existing container's stored `Config.Image` remains the historical GHCR digest string; its immutable `.Image` ID matches the local tag. This is intentional and avoids a needless restart. |
| Runtime and public probes | Gateway running/healthy, zero restarts, image ID/revision/version verified. Web remained healthy, zero restarts, and unchanged at image ID `sha256:299439921295e6037a0cc01e1b1893e5bd1c2e441b740021479ca6666c1e5276`. API `/healthz` and `/readyz`, web `/healthz` and `/login`: HTTP 200. |
| Read-only artifact inventory | `healthy:true`; five objects and five metadata references; zero active operations, missing objects, or unreferenced objects; `truncated:false`. |
| Browser/provider checks | Not run. No browser, provider call, data/config migration, volume change, or topology change was required or performed. |

### GHCR package cleanup follow-up — 2026-09-22

After the initial retirement, the owner approved deleting the dormant private
package `prls-co/harden-llm-gateway`. Before deletion it had three versions:
one release tag and two untagged versions. The production descriptor pointed
to local tag `harden-llm-gateway:release-6887fcd8146961dc64598dd7a236e7a9fc522c9c`,
and both its expected image ID and the running gateway image ID were
`sha256:036d82749a1e5a29e36c848d5fca955c4b416858c9ea272f2cf1b4428210905b`.
The gateway was healthy.

The GitHub Packages delete request succeeded; a subsequent lookup returned
HTTP 404. The package's tagged digest and two untagged versions are no longer
available from GHCR. No local image, descriptor, container, service, volume,
or data was changed, and there was no restart or deployment. The currently
running container retains its historical GHCR `Config.Image` text, but its
local image ID is intact. Future production recreation must use the local tag
from the production descriptor; the deleted registry digest cannot be pulled.

GitHub [documents restoration](https://docs.github.com/en/packages/learn-github-packages/deleting-and-restoring-a-package)
within 30 days only while the same package namespace and version remain
available and the operator has the required access. No restore was attempted
or certified, and the exact deletion timestamp was not recorded, so this entry
does not claim that the package is currently eligible. While deletion remains
in effect, the package is unavailable for pulls. The supported durable path is
the verified local image or a new build from tested source.

The live descriptor is now local-image based and the active publisher workflow
and publisher-only TEST-283 implementation have been removed. The Dockerfile's
OCI identity labels remain because production candidate checks use them. The
container itself was not recreated: Docker reports its historical creation-time
`Config.Image` as the old GHCR digest, while runtime and descriptor image IDs
match the local tag. No GHCR pull is needed to keep that existing container
running or to restart it while the local image remains present.

The hosted run reported the existing `actions/checkout@v4` Node 20 deprecation
and the announced `ubuntu-latest` migration to Ubuntu 26 as non-blocking
warnings. They do not indicate a test failure and are not part of this
publisher-retirement scope.

## Local gateway release runbook hardening — repository closeout (2026-09-22)

Primary implementation commit
`522aa778c6cc05c69aec6b2d80923cf47c496033` corrects the future local-image
runbook without building or deploying an application image. It binds a future
build to one exact merged release-run SHA and attempt, replaces the unsafe
shell example with a fail-fast recipe, documents the existing deployment
check/apply boundary, makes gateway candidate checks service-specific, and
records GitHub's conditional deleted-package restoration window. The nonsecret
descriptor example now permits the already-tested `identity` difference for a
scoped gateway release.

| Repository check | Result |
| --- | --- |
| `make test-fast` | Accepted all 10 offline T0–T2 tasks with zero nonzero statuses, timeouts, cleanup errors, or cleanup warnings. Private report: `tmp/test-feedback/runner-1790104183595-1749921-543e678fee05d739.json`. |
| Hosted `main` fast gate | Passed the mode and fast T0–T2 jobs on delivery checkpoint `eb770974c8112cdab125910d7c9e5e1d215c12c8`; the fast job completed in 2m18s. Higher-cost capacity, T3, lifecycle, release, and browser jobs were intentionally not selected. [Run 35772546786](https://github.com/prls-co/harden-llm/actions/runs/35772546786). |
| CodeQL | Passed Actions, Go, and JavaScript/TypeScript analysis on the same delivery checkpoint. [Run 35772546559](https://github.com/prls-co/harden-llm/actions/runs/35772546559). |
| Focused production-config tests | `node --test scripts/test/production_config_test.mjs`: 13/13 passed, including TEST-233, TEST-234, and TEST-260. |
| Local build recipe | The marked documentation fence passed `bash -n` and 30 isolated fake-tool executions covering RB-01 through RB-11 and cleanup failures. No real Docker, Git worktree, network, or production operation was reachable. |
| Release source selection | A disposable pure verifier passed 27/27 cases, including exact docs-after-app selection and rejection of moving-ref substitution, unmerged or fast-only evidence, absent/ambiguous dispatch URLs, API/view disagreement, and missing/failed/skipped release jobs or steps. |
| Documentation/configuration integrity | Sixteen Bash fences parsed after documented placeholder substitution; 42 local Markdown links resolved; `jq empty config/production-config.example.json` and `git diff --check` passed. |
| Historical archive | Unchanged SHA-256 `60b771ebdb807f306557f383208d6c2c30e6b6cb87ebfc0337f7f8001bb6c785`; contents remain the retired publisher workflow, its contract test, and the historical Dockerfile. |

During plan implementation, production observations in the preceding
retirement record were retained evidence; no release workflow was dispatched,
and no application build, image/package operation, descriptor write,
deployment, browser test, paid-provider call, or production runtime probe was
performed. The implementation and evidence commits were pushed non-force to
`main`; the final record-only closeout commit changes only this documentation
and the completed plan. Its exact remote identity is available in Git history.

Remaining risks are unchanged: the host-local image is not off-host disaster
recovery, a source rebuild is not certified byte-identical, package restoration
is conditional and untested, and the local tag procedure assumes one operator
per release tag. The fast gate also captured existing compiler/dependency
deprecation and type warnings; every task still exited zero, so warning cleanup
is separate maintenance rather than evidence of a failed runbook correction.

### Post-closeout production disposition — 2026-09-22

After the follow-up request to deploy this closeout, production was checked
read-only against the approved local descriptor. The change contains no
application source or build input, so it has no new runtime artifact to
promote. Both application services were already running their recorded
application releases and matched their candidate metadata; the whole selected
gateway/web configuration was equivalent. No apply, image build, restart, or
deployment was performed.

| Fresh check | Result |
| --- | --- |
| Gateway candidate | `production-config check --services harden-llm-gateway --expected-release 6887fcd8146961dc64598dd7a236e7a9fc522c9c`: `equivalent`, runtime verified. |
| Web candidate | `production-config check --services harden-llm-web --expected-release 3201fd249f86031292be1c47acf64e0eb8a4540b`: `equivalent`, runtime verified. |
| Combined gateway/web descriptor | Read-only `production-config check`: `equivalent`; no service recreation required. |
| Public HTTP probes | Web `/healthz` and `/login`, API `/healthz` and `/readyz`: HTTP 200. |

These checks confirm the already-deployed application state; they do not claim
that the documentation is rendered by the application or that a new
application revision was deployed. No browser or provider call was made.

## Legacy compatibility cleanup — production (2026-09-23)

The approved cleanup retired the `repairInvalidOutput` compatibility path,
retained bounded `jsonRepair`, made profile catalog and bundle imports v3-only,
and removed active node-data backup instructions. It preserved database
migrations, Langfuse, consumer History, stats, and profile portability.

| Gate or runtime evidence | Result |
| --- | --- |
| Merged application source | GitHub `main`, `d581942634b7197cea2d09069f73ebc89ff75bce`; cleanup PR [#50](https://github.com/prls-co/harden-llm/pull/50), test-race correction PR [#51](https://github.com/prls-co/harden-llm/pull/51). |
| Exact-main hosted release | [Workflow run 35940427921](https://github.com/prls-co/harden-llm/actions/runs/35940427921), attempt 1; browser-free `make test-release` passed. The full local browser-free selector accepted 28 tasks. |
| Local checks | `make test-fast` accepted all 10 tasks; `make verify` passed. PR #51 required checks and CodeQL passed. |
| Web image | `harden-llm-web:release-d581942634b7197cea2d09069f73ebc89ff75bce`, `sha256:f989a6fdca2b27aa008d4b70100d9911bd6a4278dda3d0e1b71f7e889fd83d38`, `linux/amd64`. |
| Gateway image | `harden-llm-gateway:release-d581942634b7197cea2d09069f73ebc89ff75bce`, `sha256:75f237ed40ec23ddc31b14ddcff78f008e2630a22fc9bd4debc8c99ff33bb01a`, `linux/amd64`. |
| Deployment scope | Applied only `harden-llm-web` and `harden-llm-gateway`; candidate-scoped and full five-service `production-config check` are `equivalent`. Both app containers are healthy with zero restarts. The previous app release `cf14628eef80312fe0b03fefd3bed2d3e301860c` and images remain available. |
| Public HTTP | Web `/healthz` and `/login`, API `/healthz` and `/readyz`: HTTP 200. |
| Read-only authenticated API | Login, state, profiles, history, stats, and logout returned HTTP 200; unauthenticated profiles returned the expected HTTP 401. State schema is v3 without `repairInvalidOutput`; 32 profiles use schema v3; History returned an item; stats schema is v2. |
| Artifact inventory | Read-only `audit-artifacts`: 5 scanned, 5 referenced, zero active-operation references, zero missing or unreferenced objects, `truncated=false`, `healthy=true`. |
| Production descriptor | SHA-256 changed from `ca4f52b2cfeac5cf1357ae006883b0a86d3db7827260121610842b5b50f17dab` to `8ca1993d56c8ae468982dc472e0f67a93e8b8718c67d560855e5f5dc78063263`; mode remains `0600`. A private descriptor-only pre-deploy copy is `/home/kirill/.config/harden-llm/rollout-d581942/production.before.json` (parent mode `0700`, file mode `0600`). |
| Data and external services | No application-data snapshot or restore rehearsal; no database migration or storage-code change. Langfuse configuration and trace retention were unchanged. |

The first exact-main hosted attempt, [run 35936283153](https://github.com/prls-co/harden-llm/actions/runs/35936283153), failed one frontend test because a coalesced save left a UI control correctly disabled after `render_async/2` returned. PR #51 changed only the test synchronization: it waits for the coalesced save chain and retains the original click and assertions. The corrected source passed the hosted release gate above.

The release intentionally breaks v2 profile catalog/bundle import; production's
32 configured profiles are already v3. History remains node-persisted and may
be lost if that store is lost; the owner accepts this. Browser layout and real
provider behavior were not exercised. `jsonRepair` remains in application
code, but deployment did not make a real provider call to exercise generated
repair behavior. Routine monitoring is the remaining operational follow-up.

## Clean Control Plane account cutover — production (2026-10-04)

Production now uses one company-account dataset, multiple Control Plane logins
and an API token scoped to that same account. The user explicitly accepted a
stop/reset/start outage and deletion of incompatible HLLM product data. Legacy
owner rehome, local login/session tables and migrations 1–10 are removed.
The current schema baseline (11) reproduces the previous final product schema
exactly, including constraints/indexes, and rejects retired migration ledgers.

| Gate or runtime evidence | Result |
| --- | --- |
| Application source | GitHub `main`, `b6dd422c88dc825e4cf39d0f9407365f6c6afa1a`. Later documentation closeout does not require application rebuilds. |
| Fast certification | Local `make test-fast`: 10/10 passed after installing pinned dependencies in the fresh worktree. [Exact-main hosted fast run 37186802612](https://github.com/prls-co/harden-llm/actions/runs/37186802612) passed. |
| Release certification | Local browser-free `make test-release`: 29/29 passed, including real Postgres/Garage integration, integration race, Compose, aggregate `make verify` and vulnerability checks; zero cleanup errors/warnings. |
| Trace correlation defect | Cheap regression first failed, then passed. The shared normalizer restores every leading zero removed by [Tempo's trace-ID serializer](https://github.com/grafana/tempo/blob/v2.10.5/pkg/util/traceid.go), preserving the same trace identity. The Compose correlation oracle passed unchanged. |
| Gateway image | `harden-llm-gateway:release-b6dd422c88dc825e4cf39d0f9407365f6c6afa1a`, `sha256:1bc0a52ebfb7b3bcadd958853503f5a3d2bc7c10d7537fa6e0e438a56fac4374`. OCI version/revision both match source. |
| Web image | `harden-llm-web:release-b6dd422c88dc825e4cf39d0f9407365f6c6afa1a`, `sha256:9ca237949b3dc5a07c848bb9efea746754c885f040bf60062559f82cb2ad8415`. OCI version/revision both match source. |
| Deployment configuration | Existing scoped `production-config.mjs apply` converged. Full eight-service check and exact-source application check both report equivalent. All HLLM configuration bind mounts now use `/home/kirill/p/harden-llm-production`; support image identities are preserved. Private environment/descriptor files remain mode 0600. |
| Authorized data reset | Dedicated `harden_llm` database recreated; database role password rotated with canonical consuming configuration. All 19 objects in `harden-llm-artifacts` deleted; retired frontend bearer-vault volume removed. Shared Garage/Control Plane/Laminar and other products' data were not cleared. |
| Account provisioning | Existing `PRLS verification` account granted HLLM; existing administrator added as member. Other product grants preserved. Trusted HLLM origin added without a Control Plane image/code upgrade. Existing administrator/member credentials work unchanged. |
| Fresh database | Migration ledger `[11]`; zero local identity tables; one account owner; 32 profiles and 22 encrypted credentials; zero runs, traces, artifacts or cache entries. Trusted profile sync used the canonical host catalog. |
| Public HTTP | [Production UI](https://harden-llm.prls.co): `/healthz` and `/login` HTTP 200. API `/healthz` and `/readyz` HTTP 200. |
| Authenticated HTTP acceptance | Both logins sign in and select the shared account through the frontend, export their account's bundle through Phoenix/gateway, and read the exact same profile set as the token. Anonymous API access is 401, unentitled-account access is 403 with no token fallback, and both logouts revoke gateway access (401). Legacy history is empty. |

[Bounded acceptance evidence](../plans/evidence/harden-llm/production-cutover-20261004.json)
contains only nonsecret identifiers, counts, gate hashes and outcomes. This
release intentionally does not preserve legacy HLLM data and cannot serve old
local-identity schemas. No browser or real-provider call ran; browser layout
and provider behavior were not checked. No GHCR publication path was added.

## Login-owned private data — production (2026-10-04)

Every enabled Control Plane login now enters HLLM directly and owns private
product data by stable `user_id`. There is no company selector or HLLM grant
requirement. The existing deployment-managed API token accesses only the
verification/test login's dataset. This supersedes the earlier same-date
shared-company decision above; its release evidence remains historical.

| Boundary | Current evidence |
| --- | --- |
| Application source | `main`, `07a7781cf735764c1cb31b02a75df7d647b78a18`; [PR 91](https://github.com/prls-co/harden-llm/pull/91) merged. Later documentation-only closeout does not change the image source. |
| Shared login library | Immutable `7e013b376811a58db2348856c1e5932ebc446e40`, [prls-web PR 11](https://github.com/prls-co/prls-web/pull/11), merged as `3281ae59fab6a415daa43e6ae3bb39a7c8392fdc`; 34 local tests and hosted verification passed. |
| Local checks | P2/P3/P4 fast gates passed; focused Go/Node/Phoenix checks, all 11 frontend identity cases, real Postgres/Garage integration with a local TLS provider, and `make test-api` passed. The final `make test-release` passed 29/29 tasks, including integration/race, restart, Compose, aggregate backend verification and vulnerability checks; no cleanup errors/warnings. |
| Hosted exact-main checks | [Fast 37220955393](https://github.com/prls-co/harden-llm/actions/runs/37220955393) and [CodeQL 37220955092](https://github.com/prls-co/harden-llm/actions/runs/37220955092) passed. Branch and PR checks also passed. |
| Gateway image | `harden-llm-gateway:release-07a7781cf735764c1cb31b02a75df7d647b78a18`, `sha256:1b6cb6a895753e856db37d669288e5e3f2a7fee73055d24b3a7d6ed1b7a56042`. OCI version/revision match the certified application source. |
| Web image | `harden-llm-web:release-07a7781cf735764c1cb31b02a75df7d647b78a18`, `sha256:1839588e651d24d5bb757c4138e80cf9c75bf17f14bc093cf0dfee4e493bf2e6`. OCI version/revision match the certified application source. |
| Scoped deployment | Gateway/web alone recreated through the approved descriptor. All six support container IDs/images retained. Full eight-service and exact-source application checks are equivalent; private inputs/descriptor remain mode 0600. |
| Authorized reset | Dedicated HLLM database reset and schema 11 initialized. `harden-llm-artifacts` is empty; zero existing objects needed deletion. Initial `psql` lacked a password and failed before SQL; the existing approved credential was then supplied through the process environment. Shared Garage, Control Plane, other products and observability data were unchanged. |
| Fresh owners and credentials | Administrator and verification login each have 32 profiles and 22 owner-bound encrypted credentials. No legacy company-owned product rows or matching cross-user ciphertext pairs remain. Trusted source readback returns two users, 32 profiles, 22 configured bindings, `changed: false`. No local identity tables; runs/traces/cache/artifacts are empty. |
| Public HTTP | [UI](https://harden-llm.prls.co/) health and actual login forms, and [API](https://harden-llm-api.prls.co/readyz) health/readiness pass. Login defaults directly to `/`; safe `/profiles` return is preserved. Profile/bundle reads pass for both enabled logins without company selection. |
| Private state and token scope | Distinct temporary markers remain private to each login. The token reads and changes only verification state; a second fresh verification session shares that dataset. Original state documents were restored with exact readback. All three probe sessions logged out; each rejected human reference returns 401 despite a valid service bearer and token owner. Anonymous/wrong-token API calls return 401; the independent direct token remains valid after human logout. |
| Preview source contract | The configured shared source names the two actual user IDs, provides the current private identity endpoint/credential, and contains no retired account-scope inputs. No preview deployment is claimed. |

[Bounded evidence](../plans/evidence/harden-llm/login-owned-production-20261004.json)
contains only nonsecret source/image identifiers, counts, ownership, gate results
and cleanup outcomes. Disabled-user and unavailable-authority behavior passed
deterministic regressions; production users and the shared authority were not
interrupted for probes. Browser layout and paid-provider behavior were not
checked. No GHCR publication path was added; production uses the recorded local
immutable image tags and IDs.

## Authorized browser and paid-provider checks — production (2026-10-04)

Native Enter on an already committed profile combobox could submit the Run
form and start an unintended provider call. The shared client decision core
now consumes every combobox Enter. A Node regression and native browser
checks prove that editing controls does not submit a run.

The deployed canary explicitly establishes its rerun and disclosure state,
brings Request into view after visiting History, and waits for the rendered
state and native CSS transitions before inspecting computed styles. The
viewport defect was reproduced with the local backend before correcting the
test's positioning. Cleanup runs inside the browser-owning feature process:
it waits for History loading/deletion, removes only its nonce-owned run and
logs out on success or failure. The visual and provider assertions remain
unchanged. No sleep, assertion relaxation, synthetic click or provider retry
was introduced.

| Boundary | Verified result |
| --- | --- |
| Source | Application `1e20dbaa1d8b259ec922665ac4799063f3a6149f`, [PR 93](https://github.com/prls-co/harden-llm/pull/93) merged to `main`. Final test-only source `f1c3ec873e9c20ff61182622bf5f46bf3e1c3f2e`; subsequent closeout is documentation only. |
| Deterministic gates | Application `make test-release`: 29/29 tasks, including Compose, real Postgres/Garage, integration/race, backend verification and vulnerability checks. Final `make test-fast`: 10/10. No cleanup errors/warnings. Live-tag TEST-037/038 now compile in the static gate without executing provider calls. |
| Hosted checks | Application [fast](https://github.com/prls-co/harden-llm/actions/runs/37235261855) and [CodeQL](https://github.com/prls-co/harden-llm/actions/runs/37235261559) passed. Final test-only [fast](https://github.com/prls-co/harden-llm/actions/runs/37237692663) and [CodeQL](https://github.com/prls-co/harden-llm/actions/runs/37237692483) passed. |
| Opt-in local browser | Browser selector 4/4 tasks and full Compose browser 1/1 task passed; zero cleanup errors/warnings. Native Request open/close and the viewport-change regression passed. |
| Production browser | WEB-TEST-048 / TEST-118 passed against [production](https://harden-llm.prls.co/): native controls, computed selected/closed styles, trace/request/response/cURL, executed CPA GPT-5.6 Luna web search, History cleanup, expansion, overflow and shared logout. Saved profiles, unrelated History and the original workspace state were preserved. No production screenshot/live response is published. |
| Frontend deployment | Web image `sha256:0671d3a2ee2647dc900559332605e66585890b9e2e6f24c1acee2b7dddba67d5`, OCI version/revision `1e20dbaa1d8b259ec922665ac4799063f3a6149f`. The approved descriptor recreated only the frontend. |
| Backend and support | Gateway remains `07a7781cf735764c1cb31b02a75df7d647b78a18`, image `sha256:1b6cb6a895753e856db37d669288e5e3f2a7fee73055d24b3a7d6ed1b7a56042`. Gateway plus six support container IDs/images were retained. Full eight-service equivalence and separate exact-source component checks pass; application containers are healthy with zero restarts. |
| Ownership/configuration | All nine fresh public HTTP acceptance groups passed, including independent login data, verification-token ownership and logout revocation. Trusted profile readback: two users, 32 profiles and 22 configured credentials each, `changed: false`. Temporary workspace state was restored. |
| Preview cleanup | Production does not require a preview. Nine obsolete/no-environment jobs were canceled; [main now skips before runner allocation](https://github.com/prls-co/harden-llm/actions/runs/37237850921). Existing `dev` workflow/state is retained. This release has no branch preview environment. |
| Earlier failed-probe cleanup | Five owned History records and six precisely identified owned sessions were removed. Final canary cleanup passed; zero verification probe sessions remain. The temporary flattened credential file was removed. |
| Authorized paid providers | TEST-037 ran all 22 credential-bound profiles with cache off, maxAttempts=1, four concurrent subtests and tiny text plus supported structured output. **7 passed, 15 failed, zero skipped.** Ten catalog profiles have no credential binding and were not configured. No failed case was removed, substituted or classified as passing. |

The paid matrix remains **unaccepted**, tracked by
[issue 92](https://github.com/prls-co/harden-llm/issues/92). Failures comprise two
CPA `model_not_found` responses, five Gemini HTTP 404s, three Perplexity
`invalid_request` responses, two LiteLLM HTTP 400s and three
`ACCOUNTING_INVALID` results. Seven passing profiles are CPA GPT-5.6 Luna,
CPA GPT-5.6 Sol, CPA GPT-6 Astra, CurlStructured, OpenRouter DeepSeek V4 Flash,
OpenRouter GPT-OSS 20B and OpenRouter GPT-OSS 120B. Endpoint/model/options and
accounting root causes need investigation; this record does not claim every
configured provider is production-ready.

[Bounded evidence](../plans/evidence/harden-llm/production-checks-20261004.json)
records each matrix result and distinguishes the passing release/browser gates
from the failing paid-provider gate. The authoritative current frontend source
in `plans/implementation-status.json` is also updated. Test/document changes
after the application release do not require an application image rebuild.

### CPA preset retirement and model-list refresh — production (2026-10-04)

An authenticated CPA `/v1/models` read at `2026-10-04T23:33:10.792Z`
confirmed that `gpt-5.4` and `gpt-5.4-mini` are unavailable. Their two CPA
presets are retired from the embedded seed and trusted host configuration.
Retained CPA profiles now carry the fresh 32-model list, including GPT-6
Astra, Luna, Sol and GPT-6.1 Sol. Other providers' profiles remain unchanged;
new inference/pricing/reasoning presets were not invented from discovery
metadata.

| Boundary | Verified result |
| --- | --- |
| Source and deployment | Branch `main`; gateway source/OCI revision `38b56fd3900175a6507e4e96a955eabddf20d01a`; gateway image `sha256:23b10e3b9ddb92c9225fb98e03de6223085e9e1a6ef20b44ee1a3eac22a2551d`. |
| Retained components | Web source `1e20dbaa1d8b259ec922665ac4799063f3a6149f`, image `sha256:0671d3a2ee2647dc900559332605e66585890b9e2e6f24c1acee2b7dddba67d5`. Its container and all six support containers retained their IDs and images. The eight-service descriptor check passed. |
| Deterministic and release gates | `make test-fast`: 10/10; `make test-release`: 29/29, including real Postgres seed/concurrency, integration/race, Garage, Compose, asset, backend aggregate and vulnerability checks. Zero cleanup errors/warnings. `TEST-017` retains exact catalog and every-profile preparation assertions; `WEB-TEST-054` checks all 26 retained presets and absence of both retired CPA profiles. |
| Hosted checks | Application [fast](https://github.com/prls-co/harden-llm/actions/runs/37245442612) and [CodeQL](https://github.com/prls-co/harden-llm/actions/runs/37245442149) passed for the exact gateway source. The [main preview workflow](https://github.com/prls-co/harden-llm/actions/runs/37245594901) skipped before runner allocation. |
| Saved profiles and credentials | Updated seed deployed before deletion. Existing DELETE operations removed two profiles per user; trusted profile sync refreshed the model lists. Both provisioned users now have 30 profiles and 20 credentials, zero retired profiles, and zero orphan credentials. Repeated profile reads did not recreate the retired seeds. Second sync returned `changed: false`. Original workspace state was retained and probe sessions logged out. |
| Public HTTP | [Web](https://harden-llm.prls.co/) health, [API](https://harden-llm-api.prls.co/) health/readiness, both actual logins, owner-scoped profile readback and verification-token reads passed. Anonymous profiles returned HTTP 401. Each retained CPA list exactly matches the discovery result. |

Browser and paid inference checks were not rerun for this catalog change.
The prior 7/22 passing matrix remains failed and preserved as original
evidence. After explicitly retiring its two unavailable CPA profiles,
[issue 92](https://github.com/prls-co/harden-llm/issues/92) has 13 unresolved
profile failures; the retained paid matrix has 20 configured profiles and
has not been rerun. Ten catalog profiles remain unconfigured.

[Bounded catalog/deployment evidence](../plans/evidence/harden-llm/cpa-preset-update-20261004.json)
records the discovery IDs, component identities, task results and readback.
Documentation-only closeout after the gateway source does not require another
application image build.

### LiteLLM preset retirement — production (2026-10-04)

The user retired `Shaman LiteLLM GPT-5.4 Mini` and `ShamanLiteLLM`. Both
provisioned users now have 28 profiles and 18 configured credentials, with zero
LiteLLM profiles and orphan credentials. The host JSON and credential references
match authenticated readback; repeated reads do not recreate retired profiles,
workspace state is unchanged, and trusted sync returned `changed: false`.

This was a configuration-only rollout from source
`a13416047a6a6613a2d23aa362a12fa588a8b6a7`, completed on `main` without
rebuilding or recreating application services. Gateway and web retain the
source/image identities recorded in the preceding CPA rollout. Both are healthy
with zero restarts, and the eight-service production configuration check reports
no differences. Public web/API health, API readiness, both actual logins and
owner-scoped readback passed; anonymous profile access returns HTTP 401.

Fresh `make test-fast` passed all ten tasks with zero cleanup errors/warnings.
Results and component identities are recorded in the
[bounded cleanup/RCA evidence](../plans/evidence/harden-llm/litellm-retirement-gemini-rca-20261004.json).
Unrelated frontend/dependency edits in the shared checkout were preserved;
verification ran in an isolated checkout of the published source with its exact
pinned dependencies. No application source or test assertion changed.

Browser and paid inference checks were not rerun. The historical paid matrix
remains failed. Retiring the two LiteLLM profiles leaves 18 configured profiles
and eleven unresolved historical failures in
[issue 92](https://github.com/prls-co/harden-llm/issues/92). The retained matrix
has not been rerun. Gemini's 404 cause is confirmed but the routing fix is not
implemented: HLLM omits the required `models/` resource segment. All five models
appear in authenticated discovery; empty-request probes return 404 for the
current path and HTTP 400 `INVALID_ARGUMENT` for the documented path. Those
probes generated no content and do not certify inference or accounting.

### Gemini provider routing correction — production (2026-10-04)

All five retained Gemini profiles now pass text and supported structured-output
calls through both the public Go library and the deployed production API.
The request builder now owns the required `models/` segment; presets/discovery
use their existing bare IDs and the captured Google resource-name fixture
remains unchanged. No stored profile, provider credential, or pricing changed.

The gateway-only application release is `f3d3142dbc7f15e36148b6c7f0b8f1790d8062eb` on `main`, with image
`sha256:6461de9bbfb4028021fa21d0c90f8ed756247f50082280ba6337c738bb184aa5` and matching OCI revision/version and isolated `version`
output. The web retains source `1e20dbaa1d8b259ec922665ac4799063f3a6149f`
and its existing image/container; every support container also retains its
identity. The production descriptor converged after a gateway-only apply,
and the gateway is healthy with zero restarts.

New cheap regressions first reproduced the missing path for bare request IDs,
all five real presets, and discovered IDs. They passed after the correction.
Fresh fast checks passed 10/10 locally and in hosted CI. The exact-source
[release workflow](https://github.com/prls-co/harden-llm/actions/runs/37250788117) passed 29/29 browser-free tasks,
including real Postgres/Garage, integration/race, Compose and backend aggregate
checks, with zero cleanup errors/warnings. Hosted CodeQL also passed.

The unchanged `TEST-037` live assertions passed all five profiles and their ten
text/structured calls, with cache disabled and one attempt. The final production
API check passed the same ten call types, exact target metadata and accounting;
its ten history records were deleted and saved workspace state is unchanged.
Both actual logins and owner-scoped profile reads passed, with 28 profiles and
18 configured bindings each. Public HTTP health/readiness and anonymous denial
passed. Read-only artifact inventory is healthy, complete and has zero missing,
unreferenced or active-operation objects.

The first operator production check completed all ten inference calls, then its
cleanup helper mistakenly collected IDs echoed by DELETE responses and attempted
to delete them again. A separate inspector also assumed support-image labels
were mandatory. These operator errors were corrected without changing the
application or weakening assertions; the final verification and cleanup passed.
[Bounded evidence](../plans/evidence/harden-llm/gemini-provider-fix-20261004.json) preserves these failures and the final results;
provider output and secrets are excluded.

Browser checks and the complete retained 18-profile paid matrix were not rerun.
At that point, [issue 92](https://github.com/prls-co/harden-llm/issues/92) tracked six
unresolved Perplexity/accounting profile failures; the original failed matrix
remains preserved. The later release below records their final disposition. This release certifies the five Gemini profiles.

### Shared Portal login — production (2026-10-04)

Harden LLM now redirects unauthenticated browser navigation directly to PRLS
Portal at `https://a.prls.co`. It consumes the existing Control Plane session
through shared-web `6ef26c2e50ae5ca3a4e21e8d2c6b57386a546758`; its local
password/account-picker routes are removed. Enabled identities still enter
without company selection or an HLLM grant, and stable user IDs own resources.
The host-only Phoenix mount cookie is distinct from the shared PRLS auth cookie.
Same-origin POST logout revokes the central session and returns to Portal.

The frontend-only application release is
`61e249c7f642ae13a02442ae416a06b2f6d3ffb6`, with matching OCI version and
image `sha256:c8f5dd73e1c792f321ed76c2aa06e010951c5508d06c4cc0c7393dc4b6c8028a`.
At that rollout, the gateway retained Gemini source `f3d3142dbc7f15e36148b6c7f0b8f1790d8062eb`
and image `sha256:6461de9bbfb4028021fa21d0c90f8ed756247f50082280ba6337c738bb184aa5`;
its container and every support service remain unchanged. The existing
production descriptor converges after scoped frontend apply. Operator profile
and history fingerprints match before/after; no saved resource was reset.

All ten fast tasks, four browser tasks and the full Compose browser fixture
pass. The unchanged final release gate passes 29/29 with zero cleanup errors
or warnings. A real logout browser failure exposed CSP blocking the Portal
redirect; the cheap policy regression and browser checks pass after the fix,
with normal CSRF/origin checks intact. Test-runner source
`45658fabc53a8fd150773366176e0aeae458d15b` also fixes the reproduced container
Mix cache-permission failure through existing per-task build isolation. Both
container mount layouts have cheap regression coverage. The subsequent native
browser rerun exposed root-owned isolated output preventing host cleanup.
Runner `5d2d33f088f50b06e056ecd10dd5415e5bf8a635` maps all test containers to
the host UID/GID and writable container home, adding the existing Docker socket
group where required. Both ownership/socket regressions reproduced failures;
all 22 focused runner cases and [hosted fast verification](https://github.com/prls-co/harden-llm/actions/runs/37257024723)
pass. Final native and Compose browser acceptance passes with clean teardown on
this correction; the final sequential release gate also passes 29/29 with
zero cleanup errors or warnings. An earlier overlapping invocation was refused
by the unchanged daemon lock before test execution; its report is retained.
No tests or timeout assertions were weakened. Later tool/docs source does not
relabel images.

All seven selected deployed public browser journeys pass. One Portal password
entry opens Model Recall, HLLM profiles and Portal; HLLM logout denies the next
protected request in all three. Model Recall logout is verified separately.
The temporary test-only identity is disabled with zero sessions/memberships,
owned sessions are revoked and private fixtures restored. Test services are
stopped with volumes retained. Existing private rollback environments/descriptor
and previous images remain under
`/home/kirill/.local/state/prls-shared-login/2026-10-04`.

No paid provider call, credential rotation or product data reset was part of
this release. The user's subsequent scope clarification accepts Laminar's
independent infrastructure login and excludes P05 from required product SSO.
Harden LLM retains this deployed Portal integration and shared-web code; the
required selected-product acceptance is complete in
[the canonical integration plan](https://github.com/prls-co/laminar-shared/blob/codex/shared-portal-login/plans/shared-login-implementation.md).

### Perplexity Agent API and model catalog — production (2026-10-04)

The six current Perplexity presets now pass text and structured calls in the
public Go library and production API. HLLM uses the canonical
`https://api.perplexity.ai/v1/agent` route through its existing Responses path.
Authenticated `/v1/models` discovery supplies the six Perplexity-owned model IDs
and their prices; the Router preview endpoint is not used.

| Preset | Model ID |
| --- | --- |
| Perplexity DeepSeek V4 Pro 0813 | `perplexity/deepseek-v4-pro-0813` |
| Perplexity GLM 5.3 | `perplexity/glm-5.3` |
| Perplexity GLM 5.3 Flash | `perplexity/glm-5.3-flash` |
| Perplexity Kimi K3 | `perplexity/kimi-k3` |
| Perplexity Nemotron 3 Ultra | `perplexity/nemotron-3-ultra-550b-a55b` |
| Perplexity Sonar | `perplexity/sonar` |

The shared chat builder omits empty optional system messages, which caused the
original three HTTP 400 errors. Nonempty prompts are preserved. Perplexity's
legacy chat route and search toggles are removed. Responses `search_results`
proves search execution even with zero results, while shared URL filtering
retains safe citations. USD `usage.cost.total_cost` objects are normalized
without accepting malformed, negative or non-USD accounting. Cheap regressions
failed before these corrections and passed afterward; captured source fixtures
and live-test assertion purposes are unchanged.

The gateway-only application release is
`5bb83fbf1e3a917649b4eef59c37a9f383a36eb4` on `main`, image
`sha256:865d3b3f134b6e3bfbbeadd545cb014a0b11ab795678506d5cde3ef96a5a46f9`.
Its OCI labels, running binary version and release environment match. The
eight-service production descriptor converged after applying only the gateway;
all seven other containers retained their IDs and images. The already deployed
Portal frontend image is
`sha256:c8f5dd73e1c792f321ed76c2aa06e010951c5508d06c4cc0c7393dc4b6c8028a`.
Its declared release environment is `61e249c7f642ae13a02442ae416a06b2f6d3ffb6`;
it has no source/revision image label, so that declaration does not establish
its build source. No frontend was built or deployed for this change. The
unrelated production checkout and shared identity/storage data were preserved.

Local and hosted fast checks passed 10/10. The exact-source
[release workflow](https://github.com/prls-co/harden-llm/actions/runs/37257531794)
passed all 29 browser-free tasks with zero cleanup errors/warnings; hosted
CodeQL passed. `TEST-037` passed all six profiles and 12 text/structured calls,
with cache off and one attempt. Its optional process-owned pacing gate respects
the provider's shared account request budget without adding a production limiter
or changing assertions. Sonar native search also passed through the library.

Production passed the same 12 text/structured calls and two additional Sonar
native-search calls, with exact selected models, one attempt, valid accounting
and no repair. All 14 probe histories were deleted; saved workspace state is
unchanged. Both Portal logins and owner-scoped reads passed, including the
verification token's owner binding. Public web/API health, readiness and
anonymous profile denial passed. Both users now have 31 profiles and 21
configured bindings; the seed has 29 entries. The two retired Sonar profiles
and unused credentials are absent, repeated reads do not recreate them, and
trusted sync returned `changed: false`. Read-only database and artifact audits
show zero probe runs, orphan credentials, missing/unreferenced objects or
active operations. Configuration files remain mode `0600`.

Initial live accounting failures and explicit rate-limit failures remain in
private evidence. A stale-tick pacing defect and operator harness assumptions
were corrected before final acceptance; no retry or weaker oracle was used.
[Bounded evidence](../plans/evidence/harden-llm/perplexity-agent-update-20261004.json)
records the source, model/pricing discovery, component identities and checks
without credentials or generated provider output.

Browser checks and the complete 21-profile configured matrix were not rerun.
The prior Gemini certification is retained as dated evidence.
At that point, [issue 92](https://github.com/prls-co/harden-llm/issues/92) retained three
Novita/OpenRouter accounting failures. The provider-accounting release below
records their resolution and issue closure. Documentation-only closeout after
the application release does not require another image build.

## Provider accounting and GPT-6.1 Sol — production (2026-10-05)

Gateway source `ca52aff8fa3342238289be322888fca43dcdd7b3` is on `main` and
deployed as `harden-llm-gateway:release-ca52aff8fa3342238289be322888fca43dcdd7b3`,
image `sha256:55c64a95bfb810304e2f1b86c23817223dd7774007b533900a617584e22ff109`.
The OCI revision/version and running binary match the source SHA. The protected production descriptor and live runtime match the exact gateway
image and release identity. The full eight-service configuration check has zero
differences; all eight production services are healthy. The gateway alone was
recreated, and all seven other service IDs/images stayed unchanged. The independent production Compose checkout and the
existing Portal image were preserved. The Portal image's declared release is
`61e249c7f642ae13a02442ae416a06b2f6d3ffb6`, but it carries no source/revision
label. No frontend image was built.

The update accepts null optional provider usage-detail containers as missing
breakdowns; actual token counts, component sums and USD accounting stay strict.
Novita V4 Flash and Pro reasoning costs use the completion rate. Pro's input,
completion and cache-read rates now match authenticated discovery. OpenRouter
DeepSeek V4 Pro uses only the tested `deepinfra/fp8` endpoint, with provider
fallbacks disabled. The six earlier Perplexity presets were removed; **Perplexity
GPT-6.1 Sol** (`openai/gpt-6.1-sol`) is now the only Perplexity model, using the
existing `/v1/agent` operation through the Responses contract.

Profile retirement exposed a Postgres lifecycle defect. Trusted sync could
leave unused endpoint credentials, and deleting a profile reconciled all
remaining credential metadata to empty inference types on those unused rows.
Strict catalog reads then returned 503. A real Postgres regression reproduced
the failure before the fix. Profile save, bundle update and deletion now use
one transaction-scoped cleanup: remove unused credentials, then reconcile
inference types for the remaining profiles. Trusted sync detects existing
unused credentials even if profile documents already match. Strict stored
metadata validation remains intact. Regression coverage proves replacement,
retirement, repeated reads, idempotent repair, last-profile deletion and
cross-owner isolation.

Local and hosted fast checks passed 10/10. The exact-source [hosted
browser-free release](https://github.com/prls-co/harden-llm/actions/runs/37278373703)
passed all 29 tasks with zero failures or cleanup errors; hosted CodeQL also
passed. The final `TEST-037` paid matrix passed all **16 configured profiles**
for text and structured output, 32 one-attempt calls, with cache off and no
repair. Production passed text and structured calls for the three accounting
profiles and Perplexity GPT-6.1 Sol, plus text and structured native-search calls
for GPT-6.1 Sol. Each search call reported 15 safe sources. The complete
unconfigured catalog was outside paid acceptance.

Both actual Portal logins and their owner-scoped profile reads passed. Each user
now has 26 profiles and 16 configured bindings; the embedded seed has 24
presets. The six retired Perplexity profiles and their unused endpoint
credentials are absent. A second trusted sync returned `changed: false`, and
repeated reads did not recreate retired entries. The deployment API token
continues to resolve to the verification user's dataset. Public web/API health,
readiness and anonymous profile denial returned the expected HTTP statuses.
All ten production probe histories were deleted and saved workspace state is
unchanged. Database audit found 52 profile rows, 32 configured bindings, exactly
two GPT-6.1 Sol profiles, zero orphan credentials and zero runs. Artifact audit
found zero objects or metadata references, no active operations, and no missing
or unreferenced objects. Protected configuration files remain mode `0600`.

The original 21-profile accounting attempt remains **19 passing, 2 failing**
at source `618c5d99a9ef3f41606165a89ba8cc022e85e092`; its failed result is
preserved. The earlier Novita Pro structured error did not reproduce, so its
exact original cause remains unproven. The intermittent CPA GPT-5.6 Sol stream
failure passed the fresh full matrix, but its earlier upstream cause remains
unknown and is recorded in closed [issue 94](https://github.com/prls-co/harden-llm/issues/94).
The Kimi K3 timeout remains historical after the user's decision to retire every
Perplexity model other than GPT-6.1 Sol. The original 7/22 matrix is retained at
[its production record](../plans/evidence/harden-llm/production-checks-20261004.json).

[Bounded evidence](../plans/evidence/harden-llm/provider-accounting-sol-20261005.json)
records the exact application/image identity, catalog discovery, deterministic
and live test results, Postgres regression, deployed checks, cleanup and
retained failure history. It contains no credentials, sessions or generated
provider answers. Browser layout was not checked.

## OpenAI-compatible proxy and shared history — production (2026-10-06)

The profile-free proxy/reference split is merged and deployed from
`main` at `9a21f8da8adcd60ddb8a8ef18e9c3f9694eb99f0`. The public contract includes
`GET /v1/models`, `POST /v1/chat/completions`, and `POST /v1/responses`, with
the documented hardening extensions. [PR #97](https://github.com/prls-co/harden-llm/pull/97)
introduced the OpenAI-compatible inference API and frontend-owned shared
history. [PR #98](https://github.com/prls-co/harden-llm/pull/98) fixed a release
migration failure when the application was already loaded and added the
TEST-411 / WEB-TEST-117 regression.

Local `make test-fast` passed 9/9 and `make test-release` passed 28/28 with no
cleanup errors or warnings. The targeted
`node scripts/run-test-tier.mjs --task frontend-reference-integration` passed
6/6. On the exact merged SHA, [main CI](https://github.com/prls-co/harden-llm/actions/runs/37541848393),
[CodeQL](https://github.com/prls-co/harden-llm/actions/runs/37541847295), and
the [browser-free release gate](https://github.com/prls-co/harden-llm/actions/runs/37541927798)
passed. The fix branch's hosted release run [37540170608](https://github.com/prls-co/harden-llm/actions/runs/37540170608)
also passed. Browser checks were not run under the repository's explicit
opt-in policy.

The production web and gateway containers both run healthy with zero restarts
from the exact release. The web image is
`sha256:a10270d12103e7934a26e5fd2c878c5517e973f203e4a0eb010bc7c1daf31589`; the
gateway image is
`sha256:ddd22c1be65cf2d46be7bcc9654164f64462ab13eed02c685cd93d0ae5c25249`.
Both were built for `linux/amd64` with release identity
`9a21f8da8adcd60ddb8a8ef18e9c3f9694eb99f0`. The new Phoenix release-cookie
fingerprint differs from the prior running image. The scoped application
configuration check and the full production configuration check are
equivalent; only the web and gateway services were applied.

The incoming API bearer is the same `HARDEN_LLM_TOKEN` value held in the local
`./.env`; its value is not recorded here. The CPA credential remains an
environment-backed upstream connection. A deliberately malformed request to
`POST /v1/chat/completions` returned `401` with an incorrect bearer and `400`
with the `.env` bearer, confirming the auth/parser boundary without dispatching
inference. The retired `POST /api/v1/run` route returned `404`. This check does
not certify a live provider call.

The authorized clean cut removed exactly 11 HLLM-owned legacy tables containing
268 rows after table ownership and unrelated-data sentinels were checked. The
new migration is `20261006000000`; `reference_drafts` and `reference_history`
both start at zero rows. The HLLM-only Garage bucket was empty; its key and
bucket were removed, while the four unrelated bucket aliases remained. The
Control Plane sentinel remained at 6 migration rows and 16 accounts.

Public API `/healthz` and `/readyz`, web `/healthz`, and the Portal login page
returned `200`. Unauthenticated web root navigation returned `302` to
`https://a.prls.co/login`. HLLM intentionally has no local `/login` route;
Portal owns human login. No interactive Portal login or browser layout was
checked. The old artifact hostname still returns `403` through shared ingress.
Its bucket and HLLM key are gone, but the shared Caddy/Cloudflare Tunnel route
is externally owned and was not removed by this release.

## Reference workflows and shared storage — production (2026-10-13)

The reference decoupling plan is deployed from application source
`bbdb5d77bc76424804427ca30a7bf9ddc453d0cf`. It restores the PR #95 workflow/UI
baseline (`754690c8d0890c664d69fbdf526b16b3e5601060`) through the reusable
`HardenLlmUI` package. The root Go core remains stateless; `stateful/` owns
API-key-scoped profiles, credentials, cache and reference history. Direct `/v1`
calls do not enter product history. PostgreSQL stores reference history;
Laminar remains diagnostic tracing.

Use <https://harden-llm.prls.co/> for the frontend and
<https://harden-llm.prls.co/v1> as the OpenAI-compatible API base URL, with the
existing `HARDEN_LLM_TOKEN` from protected `./.env`. The old separate API route
and explicit DNS record are removed. Caddy owner PR #9 is deployed at
`0afe6c6677c1666608326316d560dd6e3d17ce75`; all other remote tunnel rules and
the shared artifact hostname are preserved.

The exact-source [hosted browser-free release](https://github.com/prls-co/harden-llm/actions/runs/38377471293/attempts/1)
passed all 28 tasks, including `make verify`, database/race and Compose checks,
frontend/package gates and vulnerability scanning, with zero cleanup issues.
Both images were built from that clean certified source: gateway
`sha256:1ca34c3a1bddc6049c46ac1fa5f898d954c2eb0b325170f9480a58e5349edf86`, frontend
`sha256:c673c3fc7b5279a7f5e0a86ea67985e8bc82d4f832c44ecb5c61b031eb71294d`.
The gateway image applied schema successfully before application startup.

Production uses the approved existing Agent Platform PostgreSQL with an isolated
HLLM database/role and shared Garage with a dedicated bucket/key. Permission and
synthetic artifact lifecycle probes passed and cleaned up. The shared containers
were not recreated. Only the retired HLLM PostgreSQL container/volume was removed.
Both application identities and the complete seven-service configuration are
verified equivalent. A deployment-checker correction compares resolved physical
network names; it does not change these application images.

Public HTTP acceptance passed after cutover and cleanup: Portal entry,
health/readiness, metrics denial, bearer enforcement, model discovery and
reference feature status/scope-selector rejection. History starts at 0 rows and
24,576 bytes, with a 5 GiB retention-review trigger. Browser layout, interactive
Portal login and paid inference were not checked. The preview runner and dev
applications remain intentionally stopped. Earlier failed release/check attempts
are retained in the [complete P06 evidence](../plans/evidence/harden-llm/reference-decoupling/phase-p06.md);
later docs/deployment-tool revisions are separate from the deployed application SHA.

### Reference release conformance audit (2026-10-13)

The [conformance audit](../plans/evidence/harden-llm/reference-decoupling/plan-conformance-audit.md)
compares the pre-implementation v5.3 plan with the delivered source. It records
storage representation, lazy detail loading, actual shared-owner selection,
package sequencing, release security/resource fixes and deployment-checker
corrections. The audit updates stale specifications/ADR status, test traceability,
image KERs and clean-cut recovery limits, and removes disposable task artifacts.
It changes no application code or image identity. Browser/live-provider/restore/
consumer-pilot recommendations remain outside the completed 72-step plan.

## Reference preset/schema/recovery correction — production (2026-10-13)

The production UI failures reported after #100 are corrected by PRs #110/111,
application `739cfda1ea6a67fb7a2ee737e31d8342c58f36d0`. The actual shipped-catalog
matrix covers all 24 presets in both modes with enabled Run assertions; the
finite recovery positions use the complete shared editor and REST client.
[Exact-source release 38439024276, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/38439024276/attempts/1)
passed all 28 tasks with no cleanup errors/warnings, after main CI/CodeQL passed.
The preceding failed gate and port-allocation correction are retained in the
[RCA](rca/reference-preset-schema-and-recovery-ui.md).

Gateway image `sha256:4635359331af363b785a3d8d56921353a72bd7e1f9709f3ee26274cd40ee7039`
and frontend image `sha256:89d57142bc424e2b8f08180add98676cbe8aba688b581894ecc318129c135ac4`
are healthy at that source with zero restarts. The scoped apply ran schema before
apps, then scoped/full configuration checks and TEST-435 public HTTP passed.
All 24 live preset drafts match source. Fourteen have configured credentials;
ten need OpenAI/Anthropic keys. One known-default draft schema was corrected
with other fields preserved. Protected settings, shared owner identities and
ingress are unchanged. See the
[deployment record](../plans/evidence/harden-llm/reference-ui-regression/deployment-acceptance.json).
Browser layout, interactive Portal and real provider inference were not checked;
configured credentials and mocked submissions are not proof of paid inference.
Subsequent docs-only revisions do not rebuild or relabel these application images.

The merged documentation closeout `b3a4f52` encountered a separate unstarted
JavaScript CodeQL job, despite the identical PR tree passing all three analyses.
GitHub marked its run failed and rejected restart requests. The result remains
failed, with no source root cause claimed; [RCA section 8](rca/reference-preset-schema-and-recovery-ui.md#8-documentation-closeout-unstarted-github-scan)
and [issue #113](https://github.com/prls-co/harden-llm/issues/113) record the
pre-execution state and unchanged scan settings. This does not replace or undo
the certified application release; current merged-documentation checks are
reported separately in the issue closeout.

## Preset persistence and live CPA qualification — production (2026-10-13)

Issue #115 / PR #116 is merged and deployed at application source
`ff5c968bc3c2263956fb1f946935395506347bfc`. Main fast/CodeQL passed; exact-source
[release 38455292756, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/38455292756/attempts/1)
passed all 29 tasks with no cleanup errors/warnings. The new T3 task crosses
real LiveView/client/Go/PostgreSQL/native-provider boundaries for all 40 templates
and 80 mode executions, then checks all five configured recovery targets and
exact six-model routing. Earlier stubbed saves/Prepare-only checks did not prove
these boundaries. TEST-453 retains the credential-free draft RED/GREEN.

The explicitly authorized live matrix dispatched 80 calls, with no retries,
cache or history. Thirty candidates passed both modes, including Sol and 19 CPA
models. Nine CPA candidates and Novita Flash failed at least one mode and are
removed from active templates, with failures retained. The final catalog has
40 templates: 30 configured/live-qualified and ten needing OpenAI/Anthropic keys.
The initial text-canary input error was rejected before dispatch; only those
unexecuted cases subsequently ran. No failing or ambiguous call was replayed.

Gateway image `sha256:97c134af86b9cceb91fde36eb666280c964de8d59855ffea5a5aa33e4bfdbedb`
and frontend image `sha256:b3902de4b91baf3ea733fb9a7601bb8d874316a22d0de739ded1032b4f4f7f64`
are healthy with zero restarts. Scoped/full configuration and TEST-435 public
HTTP checks passed; all 40 live template drafts match certified source. Latest
CPA discovery advertises all 19 active CPA models. Credentials, data, shared
owners, telemetry and Caddy are unchanged; no draft repair was needed. Deployment
made no inference call. Browser layout/interactive Portal were not checked.
The [RCA](rca/preset-draft-persistence-and-live-qualification.md) records exact
scope changes, full accepted evidence and CPA-owner issue #5 for upstream causes.
Subsequent documentation commits do not rebuild/relabel these application images.

The main documentation closeout `1a6ed34` encountered a second unstarted GitHub
scan: Go/JavaScript succeeded but Actions had no runner/steps while its parent
run was completed/failure. GitHub rejected the job rerun. The exact failure is
retained in [RCA section 7](rca/preset-draft-persistence-and-live-qualification.md#7-documentation-closeout-repeated-unstarted-github-scan)
and owner issue #113. No scan setting or application image is changed to make
that run appear successful; subsequent revision checks are separate evidence.

## Mixed recovery-profile reasoning correction — production (2026-10-13)

Issue #119 / PR #120 is merged and deployed at application source
`0773784111baf5858fb799a730e169dfb052a3c1`. Main fast and all three CodeQL
analyses passed; [release 38474634696, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/38474634696/attempts/1)
passed all 29 tasks with no cleanup errors/warnings. TEST-456/457 cover reasoning
capabilities at all five targets and safe diagnostic fields. The real T3 chain
uses different profiles and executes after reload, preserving exact routing.
The earlier same-profile gap and fast autosave test failure remain in the
[RCA](rca/mixed-recovery-profile-reasoning.md) and retained reports.

Gateway image `sha256:64e3076d1ce37f052a4da9f6dfad17aa7ca268ac4a3f5c75ad2a2d494f5abf09`
and frontend image `sha256:0d918d226d54ca4ba21e65cf2341aa94715d1155f8b97f7a6df3944334a9e132`
are healthy with zero restarts. Scoped/full configuration and TEST-435 public
HTTP checks passed. All 40 live preset drafts match source, with the same 30
configured credentials. The reported failed record is unchanged in full, as are
protected settings, bearer, metadata, shared/telemetry owners and Caddy.
No SQL correction or data reset was needed. Deployment made no inference call;
browser layout and interactive Portal were not checked. Subsequent docs-only
commits do not rebuild/relabel these images. Exact redacted acceptance is in
the [deployment record](../plans/evidence/harden-llm/mixed-recovery-profile-reasoning/deployment-acceptance.json).

## Workflow coverage and schema lifecycle — production (2026-10-14)

Issue #122 / PRs #123–#125 are merged. Application source
`4ad4072425a0e67ad48b3c5170008a1a362004e6` passed main fast and all three CodeQL analyses.
[Release 38575382378, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/38575382378/attempts/1) passed all 29 browser-free tasks,
including integration/race, Compose and real gateway/LiveView workflows, with
zero cleanup errors/warnings. The plan and [RCA](rca/workflow-test-coverage-and-recording-uncertainty.md)
retain both failed releases and explain why fixture warm-up was insufficient.

The improved harness covers all 40 presets in text/structured modes after each
reload, exact six-stage recovery, 500 native recovery interactions, admission/
async ordering, real concurrent CAS and actual transport interruption. The three
production corrections concern terminal/recording error messages, flush-error
propagation and a bounded administrative schema budget. Ordinary request and
inference limits, data and UI controls/layout are unchanged.

Gateway `sha256:2ddcc9f7f2b76bc58a27129540471628844373d5612804e801e384050c66707a` and frontend
`sha256:86b15b12186922785099fcbb742d7e51d4034a5661b7094f4b549f5216ffe8e6` run the same accepted SHA, healthy with zero restarts.
Schema-before-apps application, scoped/full seven-service equivalence, TEST-435
public HTTP/auth and Portal login passed. All 40 preset definitions/starting
inputs match source; 30 are credential-configured. Protected settings, metadata,
shared owners and ingress are unchanged. Previous compatible images and private
checkpoints are retained; build worktree cleanup passed.

Exact [deployment evidence](../plans/evidence/harden-llm/workflow-test-coverage/deployment-acceptance.json)
and the [acceptance ledger](../plans/evidence/harden-llm/workflow-test-coverage/acceptance.md)
separate runtime identity from later documentation commits. No browser layout or
native events were checked, no new paid provider calls ran, and formal standards
conformance is not claimed. The next optional acceptance is a bounded explicit
browser canary for preset selection, Run and repair/escalation controls.

## October 15 Model Recall schema prerequisite — source checkpoint

The candidate based on `3b79454` adds the consumer's two closed schemas,
nullable-field handling and preservation of original assistant text. Its
focused source checks and browser-free fast gate passed; this does not certify
the production provider route.

A local release selection exposed Bandit 1.12.5 advisories
[GHSA-69m6-wcv4-rwcf](https://github.com/mtrudel/bandit/security/advisories/GHSA-69m6-wcv4-rwcf)
and [GHSA-v53v-9hvg-37jf](https://github.com/mtrudel/bandit/security/advisories/GHSA-v53v-9hvg-37jf).
A normal `mix deps.update bandit` selected Bandit 1.13.1 and its required
Thousand Island 1.6.0; the refreshed Hex audit reports no advisory packages.
No audit exclusion or dependency override was added.

The first release selection failed and cancelled siblings; the later local
selection was interrupted after checking the deployment specification's ban on
service-heavy release execution against the live production daemon. Neither
selection is release certification. Their runner reports retain failure and
cleanup details. The corrected exact candidate must pass the explicit
`test-hierarchy.yml` browser-free release job in CI, and the accepted main SHA
must pass that job before any production image build. No browser or paid
provider call was selected, and production application images remain unchanged.

## October 16 gateway image audit follow-up

The strict-schema change merged as `5f908f6`; its exact-main browser-free
release run [38864492320](https://github.com/prls-co/harden-llm/actions/runs/38864492320)
passed. Qualified source images were built with immutable tags. A separate
image scan rejected the gateway for four HIGH `kin-openapi` findings in
v0.144.0 (CVE-2026-100351 through CVE-2026-100354). Reachability-aware source
analysis and image dependency scanning have different scopes; the passing
source gate does not override this image rejection.

Normal Go module resolution selects `kin-openapi` v0.151.0, including the
published fixes and its JSON Schema dependency patch to v6.0.3. The four focused
schema/gateway/provider/runtime packages and ten-task fast gate pass. Required
new-source CI, exact-main release certification and a rebuilt/scanned gateway
remain pending. No advisory ignore, replacement module, test threshold or
provider policy change was added.

The frontend `5f908f6` image and Model Recall's clean product image separately
passed the HIGH/CRITICAL scan. The frontend source is unchanged by this Go-only
follow-up; retain its qualified immutable image rather than rebuilding an
unaffected component. Record its actual component release separately from the
new gateway release. Neither application has been promoted at this checkpoint.

## October 16 Model Recall prerequisite production qualification

This supersedes the pending-promotion checkpoint above. The prerequisite is on
`main`, deployed and qualified for the two canonical Model Recall schemas.
Consumer Model Recall deployment and report acceptance are separately recorded
in the consumer closeout below.

| Component | Certified source/run | Deployed immutable image |
| --- | --- | --- |
| Gateway | `474342a2bbf7273df9b050b386447dc0d7954ea7`, [38869145461](https://github.com/prls-co/harden-llm/actions/runs/38869145461) attempt 1 | `harden-llm-gateway:release-474342a2bbf7273df9b050b386447dc0d7954ea7`, `sha256:3920032b73966b05f0a942de2eabb2a366c1e8615c54b92bdfb737036d7f455f` |
| Frontend | `5f908f62d244b5b19d86c2ff9691c3deea24e11c`, [38864492320](https://github.com/prls-co/harden-llm/actions/runs/38864492320) attempt 1 | `harden-llm-web:release-5f908f62d244b5b19d86c2ff9691c3deea24e11c`, `sha256:406a42a19ca73a9cbb5135510689a9b470ebeef69ef2417c31e63aaa156872d7` |

Both exact-main browser-free releases passed all 29 tasks. The corrected gateway
image and retained frontend passed HIGH/CRITICAL scans with zero findings; the
earlier rejected gateway was never deployed; its build/scan evidence remains
privately archived. The unused rejected image was removed during the conformance
cleanup after zero container/descriptor-use checks. Gateway OCI
revision/version and isolated `version` output match the certified source.
Frontend source is byte-identical across the Go-only follow-up. Owned clean build
worktrees were removed; immutable images and private evidence remain retained.

The protected descriptor was checkpointed and promoted with a freshness check.
Scoped `production-config apply` promoted frontend and gateway separately; the
gateway's same-image schema command succeeded before startup. Both scoped
exact-release checks and the full seven-service check are `equivalent`. Both
applications are healthy with zero restarts. Private gateway health/readiness
and public curl `https://harden-llm.prls.co/healthz` and `/readyz` return 200;
anonymous `/profiles` redirects to Portal. Credentials, retained data, support
services and the deployed reference workflow contract were preserved.

Explicit provider qualification used the real configured CPA Responses route,
`gpt-5.6-luna`, strict canonical schemas, one attempt, no cache/tools/store/repair.
The first preparation request failed with known HTTP 400 and zero reported
tokens: the consumer sent portable effort `lowest` through `/v1/responses`.
CPA's retained native error names supported native levels including `low`.
The consumer correction sends native `low` unchanged; the reference interface
continues to own portable profile mappings. No gateway mapping or fallback was
added. The failed request was not automatically replayed.

A separately recorded qualification then passed both exact schemas:

| Schema | Result | Harden trace |
| --- | --- | --- |
| `mr_preparation_v2` | HTTP 200; required `entity_name: null`; original text parses/validates; one provider attempt, cache off | `b363ba4d-3d31-482b-b925-b09ea0a6d7d2` |
| `mr_entity_association_v5` | HTTP 200; successful `unknown`/null abstention; original text parses/validates; one provider attempt, cache off | `8970d107-ec50-41b5-b60d-14da66b92f28` |

Canonical schema hashes and effective native payloads are verified by the
consumer's existing adapter preparation evidence; the CPA request log also
confirms strict schema and nullable-field transmission. Full original requests,
responses and failed/successful qualifications remain in private consumer release
evidence. The sample is three explicit requests: two valid successes and one
known request rejection, no indeterminate outcome or automatic replay. It is
contract/routing evidence, not population-level model-quality certification.

No H browser was selected; browser layout was not checked. No application rebuild
or relabelling is required for this documentation closeout.


### Model Recall consumer acceptance — October 16

Consumer runtime M `196896805cc150b0f677f485e9342584a3d1e496` and Analytics
`e779e34c282811ec3ffa4b3ce60bcb12545a19b9` passed exact-main gates and are
now deployed. Explicit text, URL and edited-rerun journeys passed with three
valid published observations. Original responses and Tempo readback confirm
seven successful structured CPA Luna dispatches, one attempt each, no cache or
repair: four preparation and three prediction. The edited run reused preparation.
The consumer sends native `low` and 30,000 ms directly within the native API's
60,000 ms maximum; no H adapter, mapping or timeout fallback was added.

The existing [consumer release record](https://github.com/prls-co/prls-analytics/blob/main/docs/releases/2026-09-30-model-recall-public-access.md)
and [single execution plan](https://github.com/prls-co/masked-recall/blob/main/plans/model-recall-public-access.md#17-json-schema-migration--current-execution-plan)
record the drained deployment, scans, actual backup restore/data preservation,
authenticated latency, outcomes and live report URLs. The final three prediction
trials have two expected-entity and one other-entity outcomes; this is bounded
contract/workflow acceptance, not statistical model-quality equivalence. H's
qualified component images and credentials remain unchanged. No H browser ran.

### Model Recall conformance and cleanup — October 16

[ADR-HLLM-028](adr/ADR-HLLM-028-local-image-build-deployment.md#model-recall-prerequisite-scope-and-conformance--october-16-2026)
and the existing [KER acceptance](../plans/gateway-image-build-deployment-kers.md#model-recall-prerequisite-acceptance-2026-10-16)
now explicitly record the both-image security scope, reuse of the unaffected
frontend and exact release/image identities. The [consumer plan audit](https://github.com/prls-co/masked-recall/blob/main/plans/model-recall-public-access.md#175-conformance-deviations-and-cleanup--october-16)
records every original-plan deviation and failed execution/setup step. Local
full-release attempts on the production daemon were not final acceptance: the
second report records SIGTERM, `timedOut=false`, cleanup errors/warnings empty.
Only the successful browser-free exact-main releases qualify those images.

Eight temporary runner reports, the qualification helper and task build logs
were archived privately in Analytics' existing backup root, member/hash-verified,
then removed. The unused rejected gateway candidate `sha256:1c9c297c...` was
removed after verifying no container or protected-descriptor reference. Current
images, all known-good rollback images, protected configuration/checkpoints,
credentials and data remain. No H browser, provider request, rebuild or runtime
restart is part of this documentation-only closeout.


## 2026-11-04 CPA admission and status lookup production release

Production is enabled at <https://harden-llm.prls.co/v1>. The immutable
[receipt](../plans/evidence/harden-llm/cpa-admission/2026-11-04-production-cpa.json)
and [acceptance audit](../plans/implementation/cpa-acceptance-audit-2026-10-31.md#14-production-acceptance-complete)
record the exact application artifacts, corrected rollout controls, failed
attempts and bounded acceptance evidence.

| Boundary | Verified result |
| --- | --- |
| Application source | `f1ebdc41e4ea7c38b65f256b346b1f2cad3dbfb4`, merged through #140/#141 and corrections #143/#144/#145. |
| Exact-source certification | [Release 41857609943](https://github.com/prls-co/harden-llm/actions/runs/41857609943), attempt 1: all 30 selected browser-free tasks passed; cleanup errors/warnings empty. |
| Gateway and worker | Image `sha256:fc338caf13a639864240ea976b591fe3cce62ee7d11fadb3c67e3b617ba803d2`, local full-source-SHA tag and matching version/revision labels. Worker command `worker`, actual stop grace 120 seconds. |
| Web | Image `sha256:887c52cd8859d892a116fb3226c9caee2878cfddeb8f155369c48c6b1ebc5f8d`, same source/version; frontend runtime inputs changed, so it was rebuilt. |
| Scoped adoption | Additive schema, worker, generation-2 V2 authority, then gateway/web; final three-service controller comparison equivalent. Existing HLLM database/role, Garage and private networks retained. |
| Provider-free checks | Public health/readiness, bearer isolation, authenticated profiles and missing job/request-status lookups passed. |
| Separate provider acceptance | Two tracked ordinary JSON/existing-SSE calls with duplicate suppression; two 500-item jobs, exactly 1,000 distinct validated outputs and response IDs in 313.392 seconds, no failures, maximum HLLM item attempt 1. |
| Waiting and typed client | Five-second status with fresh heartbeats/admission reasons; actual Go wait/download clients verified complete results and both deadline fields. |
| Ownership and retention | All 1,002 local dispatches positively stopped/settled; zero outstanding permits/start intents. Existing reference table contents/counts unchanged; credentials, accepted jobs/results and rollback checkpoints preserved. |
| Operations follow-up | #146 / `fa2de8b` fixes Compose worker-only waiting. All ten local fast tasks, 44 controller/native tests and a real no-recreate exit-0 comparison passed. Runtime inputs/images remain the qualified `f1ebdc4` artifacts. Hosted follow-up jobs were queued at publication, not claimed as passes. |

The campaign reported 23,000 input plus 14,000 output tokens; all item usage was
known. Two pilots consumed two initial reservations, leaving the last two items
for another configured window. Elapsed time includes validation/downloads. The
128-permit and 200-start/61-second settings are caller estimates, not universal
provider limits. No real throttle occurred; deterministic tests own cooldown/
probe/refusal recovery. CPA internal attempts remain unknown. Existing completed
SSE fields stay top-level; every SDK terminal accessor is not certified.

Release certification uncovered and fixed SQL test scheduling overlap, the Go
certificate advisory and frontend dependency advisories. All failed reports are
retained. No browser ran; layout was not checked. Existing local immutable-image
publication remains active; no registry workflow or analytics dashboard was added.
Future analytics issue #142 requires evaluation before any implementation.


## 2026-11-07 Responses client production closeout

[PR #148](https://github.com/prls-co/harden-llm/pull/148) adds the typed Go
Responses client and corrects its uncertainty projection. Explicit unconfirmed
execution overrides an execution ID; `UnknownOutcomeError` retains a distinct
`ResponsesUnconfirmed` cause without matching a terminal `ResponsesFailure`.
The deterministic fixture reproduction and completion synchronization are
recorded in the [RCA](rca/responses-client-and-fixture-completion.md).
Both OpenAPI copies preserve the separate 32 MiB gateway batch-manifest bound
and 256 KiB ordinary/item bound. Shared public ingress retains its existing
8 MB limit; #149 remains separate limit-owner research.

The [completed plan](../plans/responses-client-production-closeout-plan.md) and
[redacted production receipt](../plans/evidence/harden-llm/responses-client/2026-11-07-production-closeout.json)
record the source, artifacts, failed checks, configuration and retained data.

| Boundary | Verified result |
| --- | --- |
| Application source | `main`, merged application SHA `c884eb8f7b6d0c48282ee8e9f7077abb5b0d96fd`; PR head `65637709468f418b652620af84b866020fd3fcb8`. Later documentation-only commits do not relabel these artifacts. |
| Source checks | Complete client/gateway/reference-fixture race suites pass. All ten local fast tasks pass with the supported two-slot setting. Hosted default fast and CodeQL pass on the PR head and merged source. |
| Exact-source release | [Run 42430881773](https://github.com/prls-co/harden-llm/actions/runs/42430881773), attempt 1: all 30 browser-free release tasks and both retained integration subreports pass; cleanup errors/warnings empty. |
| Gateway and worker image | `harden-llm-gateway:release-c884eb8f7b6d0c48282ee8e9f7077abb5b0d96fd`, ID `sha256:d1c2f6cf777590d090d158f52756576820c3753651c0a6b58ea1cecbf5fff41a`. OCI source/revision/version and isolated/running binary versions match the application SHA. |
| Web image | `harden-llm-web:release-c884eb8f7b6d0c48282ee8e9f7077abb5b0d96fd`, ID `sha256:2572099e2bc6b8b968ed2a989a2f90938e4bcac25ecff96385b6e74766c83307`. OCI source/revision/version match the application SHA. |
| Scoped rollout | Worker applied separately, then gateway/web, through the approved controller and additive/idempotent schema command. All three run with zero restarts; HTTP services are healthy. Candidate-scoped application and complementary support checks cover all eight managed services and report `equivalent`. |
| Durable execution | Active generation 2, no outstanding permits/start intents, and fresh workflow/control/provider queue pollers attributed to the new worker container. No initialization/reset or inference replay. |
| Public HTTP | Twelve checks pass at `https://harden-llm.prls.co/`: health/readiness, missing/invalid bearer rejection, feature status, 40 profiles, missing job/request-status lookups, invalid/oversized pre-inference Responses validation, batch-body validation above 256 KiB, and the actual root-to-Portal login route ending at `https://a.prls.co/login`. |
| Retained data | Two accepted jobs and 1,000 items/outcomes retain their exact comparison fingerprint. Total provider-attempt ledger rows remain 1,040; zero new provider attempts. Profile count/body digest and three reference-history rows are unchanged. Protected input-file digests are unchanged. |
| Retained owners | All five support container IDs/images/restart counts and shared PostgreSQL/Garage owner IDs are unchanged. |
| Protected descriptor | Mode 0600; SHA-256 `e6fa1eede018cbe91e888f72d266c5241c28c5402a78147142f5c7b8392bfe32` to `32e525d51295736cf06aea1503a577633f6888b7f846f8d4d73a2cac28385aa9`. Only the three applications' image/release identity fields changed. Private rollback checkpoint: `/home/kirill/.config/harden-llm/rollout-pr148-rjqjeryf/production.before.json`, mode 0600 in a mode-0700 directory. Prior `f1ebdc4` application images remain available. |

The original fixture failure remains recorded and was reproduced with a held
handler teardown before its synchronization fix. The first local fast run also
retains runner startup/timeouts during measured host memory/I/O pressure. The
same assertions pass with the supported two-slot selection, and hosted default
fast/full release gates pass. No assertion, timeout or required case was relaxed.
Operational commands use an owned `/var/tmp` directory because this host's
`/tmp` quota also affected artifact download and controller temporary writes.

No browser or live-provider inference ran; browser layout and new provider
throughput are not certified. Downstream products must explicitly adopt the
published Go client revision. This release preserves the existing CPA policy,
provider prompts, extraction schemas, credentials, accepted jobs and shared
infrastructure. The documentation-only closeout requires no application rebuild.


## 2026-11-09: Real-provider qualification and token-limit production closeout

PR [#152](https://github.com/prls-co/harden-llm/pull/152) is merged. Application
source `94c7f7562c84b55d681cf4d11ee676ee59dd0bd5` passed the exact-source
[browser-free release](https://github.com/prls-co/harden-llm/actions/runs/42572665015),
attempt 1: all 30 tasks passed, zero cleanup errors/warnings.
The [production receipt](../plans/evidence/harden-llm/real-provider-151/2026-11-09-production.json)
records the source/image/configuration identities and retained-data checks.

- Gateway and batch worker now use `harden-llm-gateway:release-94c7f7562c84b55d681cf4d11ee676ee59dd0bd5`,
  ID `sha256:baf387d9661d21f351439ce024f2b944003519db5b65861639e231ef98816363`.
  Source/revision/version/platform and actual executable version were verified.
- The existing image was separately inspected after the exporter reported a
  context-deadline error following completed naming/unpacking. It was reused
  after identity/version verification; its tag was not overwritten or rebuilt.
- Worker then gateway converged through the scoped controller. Both have zero
  restarts; all eight managed services are equivalent. New worker identity is
  present on workflow, control-activity and provider-activity queues.
- All 12 public HTTP checks pass. The explicit targeted production regression
  succeeds with native output limit 4096 over the preset legacy default: one
  provider attempt, then an identical SQL cache hit with zero provider attempts.
  Both acceptance-owned history records were removed via their exact IDs (204).
- The original two jobs, 1000 completed items/outcomes, 1177 original attempts,
  three reference history rows, profiles and credentials retain their fingerprints.
  Concurrent ordinary traffic legitimately advanced total attempts to 1358;
  there are no unsettled attempts or active items at final audit. Protected
  input hashes, frontend and shared-service container/image identities are unchanged.
- The previous gateway image and protected descriptor checkpoint remain for
  rollback. The owned build source worktree was removed after verification.

Query Analytics PR #13 remains blocked on [Agent CI #24](https://github.com/prls-co/agent-ci/issues/24)
(the live runner-group workflow allowlist excludes its pinned core), pending
coordinated upstream/image certification and its separate deployment gates.
It was not merged or deployed by this closeout. No browser ran; layout is not
checked. The documentation-only successor does not rebuild or relabel the
verified application image.


## 2026-11-11 Web-search parity production release

[PR #161](https://github.com/prls-co/harden-llm/pull/161) preserves observed web-search calls, URL sources and citations in standard Responses and Chat Completions fields. Structured-output repair and cache replay retain provenance; annotations are omitted when their indexed text changed. The Go client and both OpenAPI copies ship the same contract. Optional `harden` controls remain additive. Current implemented coverage and the separate OpenAI offset/stream-placement evidence limits remain documented in [API and library](api-and-library.md#web-search); this release does not establish the full OpenAI API surface.

The [production receipt](../plans/evidence/harden-llm/web-search-parity/2026-11-11-production.json) records exact identities, verification and retained failure evidence.

| Boundary | Verified result |
| --- | --- |
| Application source | `72afda4977bedf585de7b5e89eeb3619bb92401e`, `main`; #161 plus release corrections #163–#166. |
| Exact-source release | [Run 42960073190](https://github.com/prls-co/harden-llm/actions/runs/42960073190), attempt 1: all 30 browser-free tasks passed; cleanup errors/warnings empty. |
| Gateway and worker | `sha256:1047dfe811e1290b925c356cc6d500054efa5e53a17645ae4caca6de94607425`, matching full-SHA source/revision/version and actual binary version; Go 1.26.11. |
| Web | `sha256:ad5fff177e075b3d7da868eec11a0197ef49602083203e22ae141ae3b2549d83`, matching full-SHA source/revision/version. |
| Publication | Immutable local full-SHA image tags; Go module `v0.0.0-20261111043358-72afda4977be` downloaded and checksum verified. |
| Rollout | Worker/schema, existing generation-2 `v2_ready`, then gateway/web through the protected controller. All eight managed services are equivalent; HTTP services are healthy, all three applications have zero restarts, and required worker pollers are fresh. |
| Production HTTP | Ten HTTP/auth checks plus the Portal login entry passed at `https://harden-llm.prls.co/`; no inference. |
| Dev | `https://harden-llm-dev.prls.co/`, 10 HTTP checks passed. Gateway/web retain application source `045f6e39e62b0ae072947bef436a8ce2414525a8`; subsequent source changes are test-only and do not relabel those images. |
| Consumer adoption | Actual Query Analytics and Clustering binaries/images include Harden `a91c35d`; both current worker pollers verified. Query Analytics' later owner deployment also uses Go 1.26.11. NER's future search adoption remains separate. |
| Retention | All original HLLM, Query Analytics and Clustering rows are preserved. HLLM data is exactly unchanged through the application rollout, including two jobs, 1,000 items and 1,440 attempts. Protected input hashes and all eight shared/support owner identities/restart counts are unchanged. |

Release certification caught an unavailable Alpine Git package, the freshly published `GO-2026-6859` advisory, a missed test-provider compiler pin and a shared-cooldown fixture ordering defect. The Go builder consistency regression is TEST-539. TEST-519 now queues the durable job behind a held ordinary request before releasing the simulated refusal; its existing cooldown, completion, identity and exact-call assertions remain. The controlled red, focused green and complete Temporal slice are retained with clean teardown. The failed release reports remain evidence; canceled tasks are not passes, and the original failure's exact host scheduling is not established. No assertion or timeout was relaxed.

During consumer rollout, Query Analytics advanced after inventory. An initial promotion briefly replaced that newer weather backend; it was restored and its worker reverified. A later independent owner deployment is retained and its actual binary confirms both the compatible Harden client and patched Go compiler. Dirty owner source was preserved; the temporary backend replacement is not presented as a successful promotion. The receipt records this sequencing error separately from final adoption.

No browser or real-provider inference ran during deployment. Browser layout, upstream offset units and streamed Chat annotation placement remain outside this qualification. The earlier approved probe and HTTP 429 follow-up retain their documented limits. Documentation-only closure does not rebuild or relabel these artifacts.


## 2026-11-11 CPA gpt-6-luna default

[PR #168](https://github.com/prls-co/harden-llm/pull/168) makes the existing
`CPA gpt-6-luna` preset the initial selection for fresh reference workspaces.
Hydration and the reusable picker use the same choice. Saved selections are
restored; catalogs without the preset retain their first available profile.
Ordinary OpenAI API requests still specify their own model. This
default-selection change adds no preset, key, stored profile, data schema,
provider behavior or backend implementation.

The [deployment
receipt](../plans/evidence/harden-llm/cpa-luna-default/2026-11-11-production.json)
records exact component identities and checks. Web source
`c6f7e6c90573b963b4378d4163c9122e611e4c93` passed the exact-source [release
gate](https://github.com/prls-co/harden-llm/actions/runs/42966762300): all 30
tasks passed, with clean teardown. The controlled red failed on the old default;
all 15 focused unit/LiveView tests and all ten local fast tasks pass, with
hosted fast/CodeQL green. WEB-TEST-124/TEST-452 and self-hosting documentation
are updated.

Production web image
`sha256:870381f0d9463103f4eb5eb68f96c2d8f9f7af7b3cd9523c53f34af2e10562cd` is
deployed. A concurrent owner deployed gateway/worker source
`951df690540c39c68e7492883d763b6165d9dbdc` for PR #169 while the web release was
being built. The freshness guard stopped before changing that deployment; its
images and checkout were retained. Dev was aligned to that backend and retains
web source `c6f7e6c`. All eight managed services match the protected controller,
other inventoried containers and protected inputs are unchanged, and original
data is preserved. The deployed release code independently confirms the initial
CPA choice, saved-choice preservation and absent-preset behavior. Eleven
HTTP/auth checks per environment include the configured CPA preset and pass
without inference. Browser layout was not checked; no browser or paid-provider
smoke ran.

The concurrent backend was deployed before its full exact-source certification.
The first full run failed because TEST-519 still expected non-streaming native
CPA requests. A controlled T3 reproduction retained the native-contract HTTP 400
and public-result failure. Test-only PR #170 now strictly requires native
`stream: true`, removes the obsolete per-nonce exception map, and retains public
JSON/SSE, capacity, exact dispatch, retry-identity and uncertainty assertions.
The complete Temporal slice passes with clean teardown. The exact-main [run
42970531634](https://github.com/prls-co/harden-llm/actions/runs/42970531634)
passed all 30 tasks on test-only source
`75e51ceae503b46d853bdac59fb4f9f9237baab6`. Runtime input equality with deployed
backend `951df69` was independently checked. This certification completed after
the concurrent backend deployment; it is not presented as a passing pre-build
gate for that earlier rollout. No application rebuild or relabel followed the
test-only correction.

The reproduced header cutoff is fixed/deployed in #169. The original
interrupted-stream incident in
[#162](https://github.com/prls-co/harden-llm/issues/162) still has no proven
failed network hop. This release/default closeout does not claim that
investigation or all API-parity enhancements are complete.

## 2026-11-11 Reference uncertainty production release

[PR #175](https://github.com/prls-co/harden-llm/pull/175) merged into `dev` and
was explicitly promoted to `main` by fast-forward. Source
`efd0d85eb488b0dc8a78a97f6a7851218d9ed53f` is deployed at
<https://harden-llm.prls.co/>. It preserves provider uncertainty through the
runtime, reference JSON/SSE, typed clients, workspace and history. The Phoenix
client validates failure errors before delivering them to callbacks. TEST-540,
TEST-541 and WEB-TEST-131 retain success and known-failure controls alongside
the no-replay and malformed-event regressions.

The [production receipt](../plans/evidence/harden-llm/issue-162/production-release/receipt.json)
retains complete hosted reports, hashes, component identities, controller and
preservation checks. Earlier `596b955` qualification and images remain historical
evidence; the newly built web image includes the subsequent review correction.

| Boundary | Verified result |
| --- | --- |
| Exact-main release | [Run 43074134139, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/43074134139/attempts/1): all 30 browser-free tasks and both integration subreports passed; cleanup errors/warnings empty. |
| Main checks | All ten fast tasks and Go, JavaScript/TypeScript, Python and Actions CodeQL analyses passed. |
| Gateway / worker | `sha256:32eee847dcbabae4da90b17c232e745f3d4621cf7ea1128211cd30cdef22409b`; full-SHA source/revision/version labels and actual gateway/worker binary versions match the certified source. |
| Web | `sha256:303747b977a1bb160404ff9daa00870403cf776dff025a15e0a839f773a02d78`; source/revision/version labels match the certified source. |
| Rollout | Schema-before-worker and schema-before-app apply succeeded through the protected controller; existing generation 2 reported `v2_ready`, zero outstanding ownership, and fresh workflow/control/provider pollers belonging to the new worker. All eight managed services are equivalent; HTTP services are healthy and all three applications have zero restarts. |
| Acceptance | TEST-435 public health, Portal redirect, bearer/authentication, model discovery, scope-selector rejection and feature status passed. Phoenix localhost health and Portal login return HTTP 200. No inference was dispatched. |
| Preservation | History remains 331 rows / 2,908,160 bytes. Protected environment sources and connection metadata are unchanged; all 155 compared unrelated containers retain their identities. Previous images and the private mode-0600 descriptor checkpoint remain available. |

The first bridge-IP health probe used plain HTTP with a non-localhost host and
returned 301 under Phoenix's HTTPS policy. The documented container
localhost health probe returns 200 with `status: ok`; no application or assertion
was changed. The canceled dev release dispatch and transport-specific edge
probe are retained as non-acceptance evidence in the receipt.

Prompts, models, reasoning, database schema, execution statuses and retry policy
are unchanged. The failed network hop in the original #162 incident remains
unproven. Browser layout and fresh paid-provider acceptance were not checked.
Documentation-only closeout commits do not rebuild or relabel these images.

## 2026-11-11 Transport and admission diagnostics

[PR #176](https://github.com/prls-co/harden-llm/pull/176) is merged through
`dev` and promoted to `main`. The review correction forwards the existing cause
at pool lookup, enqueue and wake failures. One mandatory helper argument and
the shared `MetadataErrorClass` classifier cover every admission stage; no
additional logging or error-classification path is introduced. TEST-543 failed
at all three stages before correction, then passed with focused race checks
and all ten local fast tasks. Hosted PR/push fast checks passed on reviewed
source `8673ad4429a1ccc90cc03e8714f06fd5be3b361c`.

The [production receipt](../plans/evidence/harden-llm/issue-162/diagnostics/production-release/receipt.json)
records exact source, reports, component identities and preservation checks.

| Boundary | Verified result |
| --- | --- |
| Application source | `0f9a02c6e73695ff4e67ee5f7ddc538ecc5d9372` on `main`; its tree equals the reviewed source. |
| Exact-main release | [Run 43103474754, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/43103474754/attempts/1) passed before the production build: all 30 browser-free tasks and both integration subreports accepted, with no cleanup errors/warnings. Main fast and CodeQL also passed. |
| Gateway / worker | Shared `linux/amd64` image `sha256:975b00d85cae6d674ba16d08ae40d8d86ba828b31d2878ee6f36afd7cbc7655a`; OCI labels, isolated build probe and both running binary versions match the application source. |
| Web | Retained source `efd0d85eb488b0dc8a78a97f6a7851218d9ed53f`, image `sha256:303747b977a1bb160404ff9daa00870403cf776dff025a15e0a839f773a02d78`; frontend and OpenAPI inputs are unchanged. |
| Rollout | Existing scoped controller applied schema before worker, verified fresh workflow/control/provider pollers, then applied schema before gateway. Generation 2 remains active; zero unsettled SQL attempts. All eight services are equivalent, HTTP services healthy, applications have zero restarts. |
| Acceptance | TEST-435 health, bearer/authentication, Portal redirect, models, local validation, scope rejection and feature status passed at <https://harden-llm.prls.co/>. Phoenix localhost health and configured Portal HTML login return 200. No inference was dispatched. |
| Preservation | Ten setup/result tables retain exact complete-row hashes: 356 history rows, 278 cache rows, one draft, two jobs and 1,000 items; profile/credential/hidden-preset tables remain empty. Protected inputs and all 156 unrelated container identities/start times/restart counts match. Previous images and the protected descriptor checkpoint remain available. |

Production traffic advanced history/cache during certification; a fresh baseline
was captured immediately before rollout. A supplemental immutable whole-ledger
comparison found five missing baseline digests and ten new digests. It is
retained as failed, separate from the passing setup/result-table checks. The
unchanged ordinary metadata retention path prunes only expired, pool-observed,
settled, positively stopped attempts; that explains why whole-ledger immutability
is an unsuitable operational invariant. The five missing rows were not
individually correlated before expiration, so complete old-ledger preservation
is not claimed. No retention policy, assertion or timeout was changed.

The receipt also retains the earlier runner-allocation failure and operator
preflight/probe limitations. The final worker proof uses distinct typed Temporal
poller reads. The configured Portal is `https://a.prls.co`; its HTML check uses
`curl` and `Accept: text/html`.

HTTP/OpenAPI, client DTOs, database schema, prompts, models, reasoning, retry and
deadline policy are unchanged. External Go callers must use the existing
`errors.Is(err, batch.ErrUnavailable)` convention because unavailable errors
can carry safe wrappers; direct equality/concrete-type checks can differ.
The original #162 network hop remains unproven and the issue stays open.
No browser, layout check or fresh paid-provider acceptance ran. Subsequent
documentation-only commits do not rebuild or relabel these application images.

## 2026-11-11 Browser and paid-provider acceptance for diagnostics

The user explicitly authorized browser and paid-provider checks with a USD 1
budget after the browser-free diagnostics deployment. [PR #177](https://github.com/prls-co/harden-llm/pull/177)
repairs the existing test canary's retired proxy assumptions, uses the canonical
reference fixture, and replaces its global Agent with an explicit process owner.
Cheap regressions cover URI-encoded profile lookup, actual-client SSE decoding,
isolated drafts and the exact public history error. The canary natively validates
the fixture's structured schema, checks Enter without implicit submission,
performs exactly one Run, preserves its output through failed history recording,
and logs out. No application code, public contract, assertion strength or
timeout policy changed.

The [acceptance receipt](../plans/evidence/harden-llm/issue-162/diagnostics/browser-paid/receipt.json)
retains failed/canceled attempts, final reports, actual component identities,
permit correlations, spend bounds and cleanup. Qualified test source is
`7fe1f48cd99bfc49a3c6d5dac1a87d27158d3c69`; merge
`a6a887d7f77f9c2f7a2256d9fc624768a0c1e4d4` has the same tree and is on `main`.

| Boundary | Verified result |
| --- | --- |
| Local browser | All four canonical browser-selection tasks accepted, including one native canary; no cleanup errors or warnings. Failed proxy/encoded-profile attempts and the stopped stale-message run remain non-acceptance evidence. |
| Deterministic checks | Both exact-source hosted fast runs passed all ten tasks with clean teardown; 23 focused frontend cases and the Go traceability guard passed. The guard now requires reference profiles/Run and rejects retired proxy routes. |
| Paid production | Three CPA `gpt-6-luna` calls: strict structured JSON, public Responses SSE and one native reference browser Run. Cache/search off, lowest reasoning, one attempt, and 512 output tokens maximum per call. Every result correlates to exactly one completed, settled, positively stopped permit. |
| Spend | 205 input and 133 output tokens, zero reasoning tokens. Combined configured-profile rate equivalent is USD 0.000087, below USD 0.001 and the USD 1 budget; invoice cost was not measured. No ambiguous inference was replayed. |
| Production browser | Fresh dedicated Portal login, return to HLLM, LiveSocket and rendered output passed; native configuration/details/request/response/history controls were exercised. Representative desktop/mobile widths of 1440/390 pixels have no page overflow. HLLM page/console/resource failures are zero. |
| Cleanup and data | The exact nonce-owned history row was deleted and read back as absent. Original draft payload restored, created session revocation verified, browser/context and shared runner lease closed. Original compared result/setup rows and other draft payloads remain, including 356 history rows, 278 cache rows, two jobs, 1,000 items and 1,000 durable job-attempt rows. Owned draft revision/expiry can advance. |
| Runtime | All eight controller services are equivalent. Gateway/worker retain source `0f9a02c6e73695ff4e67ee5f7ddc538ecc5d9372`, image `sha256:975b00d85cae6d674ba16d08ae40d8d86ba828b31d2878ee6f36afd7cbc7655a`. Web retains source `efd0d85eb488b0dc8a78a97f6a7851218d9ed53f`, image `sha256:303747b977a1bb160404ff9daa00870403cf776dff025a15e0a839f773a02d78`. Actual IDs/start times are unchanged, restarts zero, both running Go versions match, and TEST-435 HTTP/auth/status passes. |

The existing component-input policy selects no runtime service to rebuild for
this tests/docs-only follow-up. The earlier 30-task application release remains
anchored to its own source; these commits do not rebuild or relabel those images.

Portal separately logs blocked Google Analytics/ads requests under its
`connect-src 'self'` policy. These messages remain recorded; no CSP exception
was added, and Portal is not claimed console-error-free. No broad provider
matrix, Compose browser suite, clipboard or reconnection fault campaign was
selected. Successful bounded calls do not prove the original #162 network hop,
and the issue remains open. Expiring ordinary metadata is qualified by exact
acceptance permits, not a claim of immutable global ledger contents.

## 2026-11-12 Manual search-cache decision (#157)

Issue [#157](https://github.com/prls-co/harden-llm/issues/157) is closed as not
planned: existing manual `cache`, `refresh`, and `off` controls are sufficient.
Source `15ec1d9f2ea235acf5fdd686e7c9a8da162a98fe` records the decision and
extends TEST-011 to verify native/Jina refresh replaces answer and evidence,
while an uncached call leaves that entry intact. The API guide, ADR-HLLM-019,
test catalog and search-parity plan are aligned; no runtime code changed.

Local root/cache-key tests and focused provider/public-projection tests pass.
Exact-source [main fast CI](https://github.com/prls-co/harden-llm/actions/runs/43234892525),
[dev fast CI](https://github.com/prls-co/harden-llm/actions/runs/43234893362)
and [CodeQL](https://github.com/prls-co/harden-llm/actions/runs/43234893394) pass.
The [production receipt](../plans/evidence/harden-llm/issue-157/production-closeout.json)
records all eight managed services as equivalent, successful scoped no-change apply,
TEST-435 HTTP/auth/status acceptance and Phoenix localhost health. Application
inputs are unchanged, so apply requires no rebuild, schema command or container
recreation. Gateway/worker retain source `0f9a02c6e73695ff4e67ee5f7ddc538ecc5d9372`;
web retains source `efd0d85eb488b0dc8a78a97f6a7851218d9ed53f`. Image identities,
container IDs/start times and protected configuration remain unchanged.
Browser layout was not checked and no provider inference was dispatched.


## 2026-11-13 Size-limit review and SSE cleanup

Issue #149 concludes with the existing 256 KiB encoded request policy and
bounded response readers retained. PR #178 removes five unreachable lines from
the provider SSE reader: its cumulative 16 MiB check already bounds every
pending event before buffering. Request inspections remain unchanged. The
approximately 64K-token target is not qualified or introduced by this release.

- Application source: `240037abb731773edf2a63dd78d5e6a8f755600d`, merged `main`.
- Exact-source [release run 43359480336, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/43359480336/attempts/1): all 30 browser-free tasks and both integration subreports pass; cleanup errors and warnings are empty. Main fast checks and all four CodeQL analyses also pass.
- Gateway and worker: `harden-llm-gateway:release-240037abb731773edf2a63dd78d5e6a8f755600d`, image `sha256:93422758aae47c468948a82bfaa542856c137c7ff9635dd1054773713b6e2fbc`; isolated and running binary versions match the source.
- Unchanged web: source `efd0d85eb488b0dc8a78a97f6a7851218d9ed53f`, image `sha256:303747b977a1bb160404ff9daa00870403cf776dff025a15e0a839f773a02d78`; its existing container is retained.
- Production: `https://harden-llm.prls.co/`. Scoped controller application promoted the worker before the gateway. Typed Temporal queue reads confirm the new worker's workflow, control and provider pollers; generation 2 is ready with zero outstanding work. All managed service checks are equivalent. TEST-435 health/readiness, Portal entry, authentication, model discovery and reference feature-status acceptance pass without inference or stored-record reads.
- TEST-248 covers completion at the byte budget, one byte over, a single oversized event, cumulative small events and the existing endless-stream case. Focused tests pass before and after the cleanup, including race checks.
- The complete ten-task local fast selection passes with the existing one-slot override. Earlier host-contention timeout and LiveView assertion failure remain recorded. PR #179 adds one existing `render_settled` wait after opening a fold, preserving the enabled-button assertion and deadline; it changes no runtime inputs.

The [receipt and retained reports](../plans/evidence/harden-llm/issue-149/production-release/receipt.json)
record exact identities, controller checks, protected-input hashes, worker
readiness and earlier non-acceptance. The long baseline includes 22 other
container replacements and 32 new history rows, all predating this HLLM
rollout; no whole-host freeze or cache-row equality is claimed. Protected
configuration, the web/shared-storage containers, stable table counts and all
1,000 completed batch items are preserved. No schema change, data reset,
browser launch or paid inference was performed; browser layout is not checked.
Later test/documentation commits do not relabel these application images.

## 2026-11-15 search citation evidence and partial-result warnings

Issue [#153](https://github.com/prls-co/harden-llm/issues/153) is implemented,
merged through PRs [#180](https://github.com/prls-co/harden-llm/pull/180) and
[#181](https://github.com/prls-co/harden-llm/pull/181), and deployed to
`https://harden-llm.prls.co/`. Native Anthropic text-block citations and Gemini
byte ranges map only to verified returned text. Invalid optional evidence
retains the answer and known sources with bounded warning codes; the optional
OpenAI extension and reference UI expose partial status. The review correction
retains candidate 0's Gemini entry-point HTML and detects actual UTF-8-safe byte
clipping. Issue #155 remains deferred.

| Evidence | Result |
| --- | --- |
| Certified application source | `main`, `2caa7dae20babbd842d62ab2afe69447fff8f037` |
| Exact-source release | [43656452327, attempt 1](https://github.com/prls-co/harden-llm/actions/runs/43656452327/attempts/1): all 30 browser-free tasks passed, including real-service integration, race, Temporal, Compose, API and frontend gates. All three reports are accepted without cleanup errors or warnings; the downloaded artifact checksum matches GitHub's digest. |
| Gateway/worker image | `harden-llm-gateway:release-2caa7dae20babbd842d62ab2afe69447fff8f037`, ID `sha256:daaac0bcd675210d5edf621c2d37fd273dbdf67804f6766ea94886db3d294688` |
| Web image | `harden-llm-web:release-2caa7dae20babbd842d62ab2afe69447fff8f037`, ID `sha256:135780270f0a67f3860ed2fa5e26c889569efdb1c03b73cd5971a1a52b4cfb9d` |
| Rollout | Scoped controller applied schema/worker first. Typed queue reads confirmed the new worker's workflow, control and provider pollers. Existing generation 2 reported `v2_ready`, zero outstanding work, before gateway/web promotion. All application and support-service checks are equivalent. Gateway/web are healthy; all three applications have zero restarts. |
| Deployed acceptance | TEST-435 public health/readiness, bearer rejection, authenticated models and reference feature-status checks passed. Portal `/login` returned HTTP 200. No inference or stored customer-record reads. |
| Preservation | Only 14 application image/release descriptor fields changed. Protected environment/upstream files and shared PostgreSQL, Garage, Temporal and support-container identities were retained. Counts remained: two batch jobs, 1,000 succeeded items, two drafts, 422 history rows and 28 cache entries; no reset or schema change. |
| Existing outage recovery | The baseline public health check returned 502 because the existing shared Caddy container was stopped. Starting that same container restored HTTP 200 and the baseline acceptance checks before application deployment. Its image/configuration was not changed. Why it had stopped was not established. |
| Provider qualification | Retained real CPA Luna/Responses and Claude/native Messages receipts qualify library source `866933bcb5a9783671533c7d3c2ad2908b7b1b5b`. They were not repeated against the deployed gateway. Later warning validation and Gemini entry-point corrections have deterministic coverage; prompts, model settings, answer extraction, cache identity and retry/recovery control flow are unchanged. |
| Explicit limits | Native Gemini has official-contract fixture coverage; native Gemini live qualification was not run. Browser layout was not checked. No new provider call was used as a deployment smoke test. Existing cached evidence is not retroactively enriched. |

The [production receipt](../plans/evidence/harden-llm/issue-153/production-release/receipt.json)
retains image identities, accepted runner reports, controller comparisons,
worker readiness, HTTP acceptance, count snapshots and the separate edge
recovery. [ADR-HLLM-036](adr/ADR-HLLM-036-search-citation-evidence.md) records the
library boundary. Later documentation-only closeout commits do not rebuild or
relabel these deployed images.

## 2026-11-21 preset search diagnostics and frontend security patches

Production runs `main` source `c86895c24b82a35ebac2e91399c2f2c7f2404fc3` with PR #185's optional-search diagnostics and preset corrections. [Production](https://harden-llm.prls.co/) · [PR #185](https://github.com/prls-co/harden-llm/pull/185)

The Hex audit blocked the original candidate at `cc6002b`. Commit `e2bcf30` patches LiveView and Plug in the host and reusable UI package, and idna in the host's test dependencies. The production web container contains LiveView 1.2.14 and Plug 1.20.4. [Hex audit failure](https://github.com/prls-co/harden-llm/actions/runs/44843422506)

After the audit passed, full Go integration found nine test fixtures calling the former artifact publication signature. Commit `c86895c` updates their calls and preserves their assertions. [Integration failure](https://github.com/prls-co/harden-llm/actions/runs/44845649949)

| Production evidence | Result |
| --- | --- |
| Certification | All 30 browser-free release tasks passed. The downloaded runner archive matched GitHub's SHA-256 digest. [Release attempt](https://github.com/prls-co/harden-llm/actions/runs/44847061643/attempts/1) · [Main fast checks](https://github.com/prls-co/harden-llm/actions/runs/44847060530) |
| Gateway and worker | `harden-llm-gateway:release-c86895c24b82a35ebac2e91399c2f2c7f2404fc3`, image `sha256:b8aef0321b99cc5ef1a61d57ce7d89bd1d73151490284332f9b3f76c4150ff0a`. Both running binaries reported the certified SHA. |
| Frontend | `harden-llm-web:release-c86895c24b82a35ebac2e91399c2f2c7f2404fc3`, image `sha256:15f1aa93efba88fec2a6f03dfca619b421019c68af5e64c940f9e1c6883d4941`. Both HTTP-serving containers were healthy. |
| Worker | Fresh workflow, control and provider queue pollers preceded the gateway and web rollout. The production pool reported generation 2 ready and zero outstanding work. |
| HTTP and presets | TEST-435 passed health, readiness, Portal redirect, bearer rejection, authenticated model discovery and reference status. Portal login returned 200. All 39 deployed preset definitions matched the release catalog. |
| Preservation | All five managed support containers retained their identities, as did the shared PostgreSQL, Garage and Temporal owners. The previous gateway and web images remain available for rollback. |
| Descriptor SHA-256 | Before `a740b5f5bf590c7b3fb98beeb7cd9f51aa7833f7136c2f2c3f8799dfacaa16c8`. After `0ec1c803fcadb70642dcea70fef72f54ece24279207c1f648e608d292d33f56c`. |
| Verification scope | The production smoke used HTTP and issued zero paid inference calls. Browser layout was not checked. The prior preset matrix passed 58 calls across 29 configured presets and observed search on 56. Twenty direct-provider cases lacked credentials. |

The public Go module is `v0.0.0-20261121005541-c86895c24b82`. Its archive and `go.mod` hashes matched the public checksum database in a fresh cache. [Production receipt](../plans/evidence/harden-llm/issue-184/2026-11-20-production/deployment.json) · [Module checksum record](https://sum.golang.org/lookup/github.com/prls-co/harden-llm@v0.0.0-20261121005541-c86895c24b82)

## 2026-11-24 ordinary options and complete response caching

The first tagged Go module release, `v0.1.0`, and the production gateway, batch worker and web application use `6fe81e8dbc6e0b842271610eb6429be34390acec`. The gateway forwards an explicit `store: false` to a matching Responses upstream, rejects an undeclared search selection before dispatch, and replays complete successful function-call responses on both ordinary endpoints. [API contract](api-and-library.md) · [Native response preservation follow-up]( https://github.com/prls-co/harden-llm/issues/188 )

| Boundary | Verified result |
| --- | --- |
| Hosted release | All 30 browser-free tasks passed on the deployed source. The downloaded artifact matched GitHub's SHA-256 digest. The release and both integration reports recorded zero cleanup errors and warnings. [Exact-source run]( https://github.com/prls-co/harden-llm/actions/runs/45429285601/attempts/1 ) |
| Security patch | The preceding release attempt stopped at `mix hex.audit` on Phoenix 1.8.9. Both manifests and lock files now select Phoenix 1.8.17 and its required PubSub 2.4.1. The running web image contains these versions. [Earlier attempt]( https://github.com/prls-co/harden-llm/actions/runs/45427256835/attempts/1 ) · [Phoenix release]( https://github.com/phoenixframework/phoenix/releases/tag/v1.8.17 ) |
| Deployment | The worker registered fresh workflow, control and provider pollers before gateway and web promotion. TEST-435, Portal login and the configuration comparisons passed. The existing PostgreSQL, Garage, Temporal and five support containers retained their identities. [Production receipt](../plans/evidence/harden-llm/issue-186/production-release/receipt.json) |
| Go publication | The public proxy resolves `@latest` to `v0.1.0` at the deployed source. The module ZIP and `go.mod` matched the checksum database. A fresh consumer compiled, validated an ordinary request, and installed the gateway executable. Its Go build information identifies the tag. The plain `go install` binary prints `dev` for the CLI version command. The production build embeds the release SHA. [Release]( https://github.com/prls-co/harden-llm/releases/tag/v0.1.0 ) · [Checksum record]( https://sum.golang.org/lookup/github.com/prls-co/harden-llm@v0.1.0 ) |
| Model Recall | Its installed product image uses a configured Harden HTTP endpoint. In the preparation workflow its request reached a recording upstream with boolean `store: false` and its client accepted the returned schema. The installed product also completed one authorized production request through CPA. It returned HTTP 200 with 473 input and 190 output tokens, estimated at USD 0.0003226. Browser layout was not checked. |

## 2026-11-24 native Responses and Chat output

Version `v0.2.0` and the production gateway, batch worker and web application use `4cdb11c3fcabf22a2d902ae55a36514d63138f63`. Matching ordinary protocols preserve accepted provider IDs, item order, reasoning summaries and extension fields across initial responses and cache hits. Diagnostics identify the current delivery. [Issue #188]( https://github.com/prls-co/harden-llm/issues/188 ) · [API contract](api-and-library.md)

| Boundary | Verification |
| --- | --- |
| Source | All ten clean-checkout fast tasks passed. The hosted release, integration and race reports passed for the application SHA. [Release run]( https://github.com/prls-co/harden-llm/actions/runs/45451917153/attempts/1 ) |
| Production | Gateway and web passed health checks. The new worker registered workflow, control and provider pollers. TEST-435 passed. A deliberately invalid effort let the same request demonstrate the change in summary admission before and after deployment without inference. The authenticated loopback tests exercised complete successful responses and replay. [Deployment and test receipt](../plans/evidence/harden-llm/issue-188/production-release/receipt.json) |
| Publication | Verified the public Go module archive, checksums, installed gateway and native gateway/client regressions from the downloaded module. [Release]( https://github.com/prls-co/harden-llm/releases/tag/v0.2.0 ) |

## 2026-12-01 runtime admission, cache replay and repair citations

Version `v0.2.1` ships PR #191 at `c43f467a1210ea4ccb4312669a41aedd9b1bbe01`. The production gateway and batch worker run that commit. The existing Phoenix container continues to serve the `v0.2.0` image because its runtime inputs and the OpenAPI schema were identical. [GitHub release]( https://github.com/prls-co/harden-llm/releases/tag/v0.2.1 ) · [Active deployment specification](../plans/gateway-image-build-deployment-spec.md#2-artifact-and-production-identity) · [Go upgrade and citation guidance](api-and-library.md#go-library)

| Boundary | Verified result |
| --- | --- |
| Certification | All 30 browser-free release tasks passed on the merge commit. The release, integration and race reports passed and the artifact matched GitHub's digest. [Release run]( https://github.com/prls-co/harden-llm/actions/runs/46601988418/attempts/1 ) |
| PR qualification | Local gates used `a49bb79`. The PR head was `082d846`. The [hosted fast job]( https://github.com/prls-co/harden-llm/actions/runs/46581564943/job/142417201739 ) checked out merge ref `10a9185`. The planned same-SHA pair was not recorded. [Phase evidence](../plans/pr-191-remediation-phase-plan.md#111-deviations-from-the-approved-plan) |
| Cache compatibility | Matrix candidate `215f704` (`215f70484240d8227ffe21fcdd6eb724947575fa`) ran 35 historical writer/reader cases across 105 direct Go, buffered HTTP and streamed HTTP observations; its results carry forward to `c43f467` because only `test/test-tiers.json` and `plans/pr-191-remediation-phase-plan.md` changed afterward, leaving all Go application, cache codec and gateway inputs identical. All 24 shared-key hits and all three integrity rejections incurred zero provider calls or writes. One native Responses search case crossed from the old key to the new key and incurred one call and one write. [Qualification matrix]( https://github.com/prls-co/harden-llm/pull/191#issuecomment-7301403136 ) |
| Production | The new worker registered workflow, control and provider pollers before gateway promotion. The production configuration matched the running services. TEST-435 passed before and after the rollout, including readiness, Portal redirect, bearer authentication, model discovery and reference status. These checks made zero inference calls. [Production receipt](../plans/evidence/harden-llm/pr-191/production-release/receipt.json) |
| Dev | The `dev` branch fast-forwarded to `04bc9747bd3fb9751f68d45a290e8556f72602ff`. Only the gateway rebuilt (`sha256:2748dd723efbd25c7a9f954acb85c296d763550b40ab7b0a9ef5a5da501faa44`). Phoenix retained its `4cdb11c` image (`sha256:f74a79684b5cfc4c45349fea4b4f525370dd38eba8a935dc512edc27d3171fc2`) and PostgreSQL retained its container. Public liveness and readiness returned 200, the root redirected to the configured Portal with a dev return URL, anonymous model discovery returned 401, and authenticated reference status returned 200. [Dev deployment]( https://github.com/prls-co/harden-llm/actions/runs/46668661619 ) · [Dev environment]( https://harden-llm-dev.prls.co/ ) |
| Go publication | The public proxy resolved `@latest` to the tagged commit. The downloaded module and `go.mod` matched the checksum database. Cache replay, sparse Chat output, repair citations and native admission tests passed from that download. A fresh gateway install reported `v0.2.1` in its Go build metadata. [Checksum record]( https://sum.golang.org/lookup/github.com/prls-co/harden-llm@v0.2.1 ) |

## 2026-12-04 runtime contracts, OpenAPI Responses validation and bounded telemetry shutdown

Version `v0.2.2` ships PR #193 and the follow-up OTLP shutdown fix at `713e8ea9d0afb46517f6e2050f412ab6f60d472e`. The production gateway and batch worker run that commit (`sha256:ca0210dd593c7323b7404096803cc0aa75fe6a60eaf2ee0141bb3b83b3fa396f`). All Phoenix application sources, `mix.exs`/`mix.lock` dependencies, base images, runtime OS packages and `api/openapi.yaml` stayed unchanged from `v0.2.0` (`4cdb11c3fcabf22a2d902ae55a36514d63138f63`); commit `bcfd4be` changed only build-stage Git credential helper wiring and `mix deps.compile` layer separation in `frontend/Dockerfile`. Preview policy treats `frontend/Dockerfile` as a web build input (rebuilding `dev` web at `9a59131`), while production used gateway/worker-scoped promotion (`KER-IBD-004`) and retained its running `v0.2.0` Phoenix image because runtime inputs and the OpenAPI contract were unchanged. [GitHub release]( https://github.com/prls-co/harden-llm/releases/tag/v0.2.2 ) · [Active deployment specification](../plans/gateway-image-build-deployment-spec.md#2-artifact-and-production-identity) · [Go library guide](api-and-library.md#go-library)

| Boundary | Verified result |
| --- | --- |
| Certification | All 30 browser-free release tasks, `go-integration` and `go-integration-race` passed at `713e8ea9d0afb46517f6e2050f412ab6f60d472e`, and the downloaded artifact matched GitHub's `sha256` digest. An earlier release run (`47277816690`) at `9a59131` surfaced an OpenTelemetry `BatchSpanProcessor` background export/teardown leak under deadline expiry in `TestTelemetryFailureIsolation`; `exportGate` cancellation, reserved teardown budget and concurrent provider shutdowns resolved it with `testing/synctest` regressions under `TEST-031`. [Release run]( https://github.com/prls-co/harden-llm/actions/runs/47283846043/attempts/1 ) |
| PR qualification | Local and hosted `fast T0-T2` gates passed all 11 tasks on the exact same clean PR head `a8f52d22566c4fcb4236eee04ab84ed57423aa0f`, alongside all 42 controller cases, fault-injection exit checks (`71`/`72`), and all nine cross-version historical cache reads with zero provider calls or writes. Published receipt verified via `refs/notes/hllm-runtime-closeout`. [PR #193]( https://github.com/prls-co/harden-llm/pull/193 ) · [Feature-head fast run]( https://github.com/prls-co/harden-llm/actions/runs/47276874800 ) |
| Production | Pre-rollout descriptor saved at `checkpoints/production-before-v0.2.2.json` (`714721e8...`, updated `51ed9313...`). `gateway-schema` exited `0` from the accepted `713e8ea` image before both `harden-llm-batch-worker` and `harden-llm-gateway` promotions. `harden-llm-batch-worker` converged first, `batch-upgrade` reported `v2_ready` on `cpa-production` generation 2, and fresh `workflow`, `control` and `provider` Temporal pollers registered before `harden-llm-gateway` promotion. All eight managed services (three applications and five retained support containers) verified equivalent and running with zero restarts. `TEST-435` and Portal `/login` HTTP 200 passed before and after rollout with zero inference calls. Browser layout was not checked. [Production receipt](../plans/evidence/harden-llm/pr-193/production-release/receipt.json) |
| Dev | `dev` deployed `713e8ea9d0afb46517f6e2050f412ab6f60d472e` with gateway `sha256:e6d77382ad20a42e6a2beed5d7aa3982287f4d2794862d3a0596c6836be75090` and web `sha256:3e751fc3208e3733f6de611ea7b61bb9c012e06da0e33168b1cd2e1928744ac0`. Public `/healthz`, `/readyz` and Portal `/login` redirect passed with zero inference calls. Browser layout was not checked. [Dev deployment]( https://github.com/prls-co/harden-llm/actions/runs/47284209737 ) · [Dev environment]( https://harden-llm-dev.prls.co/ ) |
| Go publication | `proxy.golang.org` resolved `@latest` to `v0.2.2` at `713e8ea9d0afb46517f6e2050f412ab6f60d472e`, matching `sum.golang.org` record `72832541`. A clean consumer verified `httpclient` reasoning-summary and `output_text: null` recovery from the downloaded module and installed `harden-llm-gateway` with `v0.2.2` build metadata. [Checksum record]( https://sum.golang.org/lookup/github.com/prls-co/harden-llm@v0.2.2 ) |

## 2026-12-18 CPA v8.1.27 search results, retry/stream hardening, Gemini 4 presets and security updates

Version `v0.2.3` ships PR #199 (closing issues #194 and #195) plus the Go `1.26.12` / `golang.org/x/net v0.65.0` and Phoenix/Hex dependency security updates from PR #198 at `7edd986e9fbc52bd54a8d8edd42261a0061506d1`. Production gateway, batch worker and Phoenix web all run that commit: gateway/worker `harden-llm-gateway:release-7edd986e9fbc52bd54a8d8edd42261a0061506d1` (`sha256:4893a77cae1d92c4979f944d656d7c1450f75eec82fae35486927dd9b1a187b9`) and web `harden-llm-web:release-7edd986e9fbc52bd54a8d8edd42261a0061506d1` (`sha256:20c04080f9579618390586aad64f28a6b9d23d75081bda5dd9e99ac12292dfca`). [GitHub release](https://github.com/prls-co/harden-llm/releases/tag/v0.2.3) · [Active deployment specification](../plans/gateway-image-build-deployment-spec.md#2-artifact-and-production-identity) · [Go library guide](api-and-library.md#go-library)

| Boundary | Verified result |
| --- | --- |
| Certification | All 30 browser-free release tasks, `go-integration`, `go-integration-race` and the production frontend buildcheck passed at `7edd986e9fbc52bd54a8d8edd42261a0061506d1`, and the downloaded artifact (`17252031358`) matched GitHub's `sha256` digest with zero cleanup errors or warnings. Main fast checks (`50348101796`) and CodeQL (`50348101367`) passed on the exact merge SHA. [Release run](https://github.com/prls-co/harden-llm/actions/runs/50348218869/attempts/1) |
| Local browser | Explicitly authorized `make test-browser` passed all 4 tasks (`accepted: true`, zero cleanup errors or warnings) on `7edd986e9fbc52bd54a8d8edd42261a0061506d1`. Deployed production browser layout was not separately checked. |
| PR and live CPA qualification | PR #199 (`d556d06d028bf59238427fc07e7fcb7441e93a3b`) passed 9/9 CI checks, local `make test-fast`, real PostgreSQL/Garage/Temporal integration gates, `govulncheck`, and bounded live CPA v8.1.27 checks (`TEST-547` search/stream/cancel and Gemini 4 Neon/Carbon plain + structured calls, plus live `stateful.Service.Run` for `webSearchInclude` and both Gemini 4 presets). Claude models were excluded because the Claude subscription is cancelled. [PR #199](https://github.com/prls-co/harden-llm/pull/199) |
| Production | Pre-rollout descriptor saved at `checkpoints/production-before-v0.2.3.json` (`51ed9313...`, updated `75a0c602...`). Scoped controller rolled out `harden-llm-batch-worker` first (`gateway-schema` exit `0`, `batch-upgrade` `v2_ready` on `cpa-production` generation 2, fresh `workflow`, `control` and `provider` Temporal pollers owned by `7@882ebf8158aa@`), then `harden-llm-gateway` (`gateway-schema` exit `0`, healthy), then `harden-llm-web` (healthy, internal `/healthz` HTTP 200). All eight managed services (three applications and five retained support containers) verified equivalent with zero restarts. `TEST-435` (`models=53`, `history.rows=635`, `history.tableBytes=5193728`), Portal `/login` HTTP 200, and authenticated `GET /api/v1/profiles` (41 catalog presets including `CPA Gemini 4 Neon` and `CPA Gemini 4 Carbon`) passed with zero inference calls. CPA Manager Plus usage-log alias readback stays outside Harden-LLM's inference-only boundary. [Production receipt](../plans/evidence/harden-llm/pr-199/production-release/receipt.json) |
| Dev | `dev` deployed `7edd986e9fbc52bd54a8d8edd42261a0061506d1` (deployment `8670066007`) with gateway `sha256:a77d28513ea0416e99010dc3cb6df1e40c92df3c011a86f9c85d15cf97f527b2` and web `sha256:cdaf3a6626c487fe2a9d899af54b0cf5da2ddf4c500d92f9b1cfb126d01f811c`. Public `/healthz`, `/readyz`, Portal `/login` redirect and anonymous `/v1/models` 401 passed with zero inference calls; preview runner stopped afterward. [Dev deployment](https://github.com/prls-co/harden-llm/actions/runs/50350308916) · [Dev environment](https://harden-llm-dev.prls.co/) |
| Go publication | `proxy.golang.org` resolved `@latest` to `v0.2.3` at `7edd986e9fbc52bd54a8d8edd42261a0061506d1`, matching `sum.golang.org` record `74203970`. A clean consumer validated strict OpenAPI `Response` with `web_search_call.results`, decoded via `httpclient.ResponsesOutput`, and installed `harden-llm-gateway` with `v0.2.3` build metadata. [Checksum record](https://sum.golang.org/lookup/github.com/prls-co/harden-llm@v0.2.3) |

## 2026-12-29 single-egress CPA admission gate, embedded Temporal HLLMBatchJobV3 and explicit 180s/300s budgets

Version `v0.3.0` closes issue [#201](https://github.com/prls-co/harden-llm/issues/201) ([ADR-HLLM-037](adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md)) at `6b4fc8d15a5971e7a565fb3caa974416cd19561f`, co-locating CPA admission (`stateful/admission`) and the embedded Temporal `HLLMBatchJobV3` worker inside the single `harden-llm-gateway` container (`hllm_batch_schema_version = 2`), retiring `harden-llm-batch-worker`, hardening post-event mid-stream uncertainty (`execution_unconfirmed`), unifying `180s` explicit synchronous and `300s` batch budgets, and patching Phoenix/Hex TLS and security advisories (`tailwind 0.5.3`, `esbuild 0.10.1`, `hackney 4.15.1`, `mint 1.12.2`, `plug 1.21.0`). Production gateway and Phoenix web both run that commit: gateway `harden-llm-gateway:release-6b4fc8d15a5971e7a565fb3caa974416cd19561f` (`sha256:d45d812132b3515c9f992ee36bf0dcc0276f2344358dae4c8a6fc8823451e144`) and web `harden-llm-web:release-6b4fc8d15a5971e7a565fb3caa974416cd19561f` (`sha256:a677bd4db1ec2b1c02a9902c174a2b1342313f47a56a591213f4569404357627`). [GitHub release](https://github.com/prls-co/harden-llm/releases/tag/v0.3.0) · [Active deployment specification](../plans/gateway-image-build-deployment-spec.md#2-artifact-and-production-identity) · [Go library guide](api-and-library.md#go-library)

| Boundary | Verified result |
| --- | --- |
| Certification | All 30 browser-free release tasks (`make test-release`), the production frontend Docker buildcheck and Forgejo runner report upload passed at `6b4fc8d15a5971e7a565fb3caa974416cd19561f`. Main fast checks (`52590640598`), dev fast checks (`52590640568`) and CodeQL (`52590639455`) passed on the exact SHA. [Release run](https://github.com/prls-co/harden-llm/actions/runs/52590638339/attempts/1) |
| Evaluations & consumer check | `EVAL-010` (`go-temporal-integration`: `peak_in_flight <= 128`, `unstopped_isolated_grants = 192 >= 127`, `duplicate_upstream_posts == 0`, `commit_fault_mutations == 0`, `workflow_history_events_max < 4000`), `EVAL-011` (`2,013` non-test Go LOC = `65.2%` reduction vs. `5,778`; `3,492` combined LOC = `73.7%` reduction vs. `13,261`; `0` boundary violations), `EVAL-012` (`0` pre-dispatch posts, `1` post-dispatch uncertain post, `180s` Luna pass, `0` cache replays/leaks), and local `prls-co/query-analytics` `-race` checks (`./internal/agent/capabilities`, `./internal/agent/pipeline`) passed. |
| Production | Pre-rollout descriptor saved at `checkpoints/production-before-v0.3.0.json` (`75a0c602...`, updated `332e297d...`). Retired `harden-llm-batch-worker` container and `hllm-cpa-pool-v1/cpa-production` (`HLLMCPAPoolV2`) workflow were removed before scoped cutover; `HARDEN_LLM_BATCH_TASK_QUEUE` updated to `harden-llm-batch-v3`; `gateway-schema` exited `0` (`hllm_batch_schema_version = 2`) before starting `harden-llm-gateway` (`stopTimeout=330s`, healthy) and `harden-llm-web` (healthy, internal `/healthz` HTTP 200). All seven managed services (two applications and five retained support containers) verified equivalent with zero restarts. `TEST-435` (`models=53`, `history.rows=1610`, `history.tableBytes=12107776`), Portal `/login` HTTP 200, all five `hllm_cpa_gate_*` Prometheus gauges, the three `harden-llm-cpa-gate` alert rules, and `harden-llm-batch-v3` workflow + activity pollers owned by `7@888df6893842@` passed with zero inference calls. Browser layout was not checked. [Production receipt](../plans/evidence/harden-llm/issue-201/production-release/receipt.json) |
| Dev | `dev` deployed `8cecede984046c1ff1b3832cea4b594d25a70ed8` images (gateway `sha256:5c8bc6c4cd4b1394075f1bb28b0af194c7359508602ec07d17d2e75179ee68c4`, web `sha256:64d14b1a4579eb4fa21c8b1ca4a09119707bc28de2215d6ca1e43327dc64329c`) and reconciled test-only commit `6b4fc8d15a5971e7a565fb3caa974416cd19561f` (deployment `8939463774`). Public `/healthz` 200, `/readyz` 200, Portal `/login` 302 redirect and anonymous `/v1/models` 401 passed with zero inference calls; preview runner stopped afterward; browser layout was not checked. [Dev deployment](https://github.com/prls-co/harden-llm/actions/runs/52591162858) · [Dev environment](https://harden-llm-dev.prls.co/) |
| Go publication | `proxy.golang.org` resolved `@latest` to `v0.3.0` at `6b4fc8d15a5971e7a565fb3caa974416cd19561f`, matching `sum.golang.org` record `75266775` (`zipSHA256: e1635ef1...`, `4,894,187` bytes). A clean consumer downloaded `github.com/prls-co/harden-llm@v0.3.0` and installed `harden-llm-gateway` with `go1.26.12` / `v0.3.0` build metadata. [Checksum record](https://sum.golang.org/lookup/github.com/prls-co/harden-llm@v0.3.0) |
