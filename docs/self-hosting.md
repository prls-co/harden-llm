# Self-hosting

Harden LLM runs one Go gateway and one Phoenix reference app. The Go stateful
wrapper uses an isolated HLLM database/role on shared PostgreSQL and a dedicated
Garage bucket. Phoenix has no database pool. Shared Caddy owns public routing.
The stateless Go library remains usable without any of these services.

## 1. Configure

1. Copy `.env.example` to a private environment file with mode 0600. Set the
   HLLM bearer, upstream credentials, Phoenix/Portal settings and release identity.
   Production storage secrets belong to the protected production environment.
2. Copy `config/upstreams.example.json` to an ignored local file. Its
   `api_key_envs` lists accepted incoming key environment names; each upstream
   names its provider key environment variable. The JSON contains no secrets.
   Set `HARDEN_LLM_CONFIG_FILE` to its absolute path.
3. Have the shared database owner provision the isolated `harden_llm` role and
   database on the approved existing PostgreSQL server. Set
   `HARDEN_LLM_DATABASE_URL` and `HARDEN_LLM_POSTGRES_NETWORK` to that owner's
   endpoint and external Docker network. Do not start another production database.
4. Generate `HARDEN_LLM_CREDENTIAL_KEY` once with `openssl rand -base64 32`,
   store it in the protected production environment and back it up with that file.
   Replacing it makes previously entered provider credentials unreadable.
5. Set all four Garage artifact variables. Its dedicated credential needs put,
   get, list and delete in the HLLM bucket. Attach the application to the existing
   `prls-observability` network for Garage, Caddy and observability.

Standard OpenAI clients use `https://harden-llm.prls.co/v1` with
`HARDEN_LLM_TOKEN`. The same host serves `/api/v1/*` for reference workflows and
Phoenix for other paths. The upstream `CPA_API_KEY` never authenticates incoming
clients. See [environment settings](environment.md) and
[connection configuration](shared-llm-configuration.md).

## 2. Apply the accepted release

Build the affected images using the repository release workflow. Update the
protected production descriptor from `config/production-config.example.json`
with their verified image identities and source SHA. The descriptor contains
paths and identities, never credentials. Review its allowed differences before
application; the first shared-database cutover changes the gateway's networks.

For a batch installation ([ADR-HLLM-037](adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md)),
the embedded Temporal worker runs inside `harden-llm-gateway` using
`deploy/batch/compose.yml` (`stop_grace_period: 330s`, default task queue
`harden-llm-batch-v3`); there is no separate `harden-llm-batch-worker` service
or `batch-upgrade`/`batch-policy` command. Before cutting over an existing V2
host, drain active V2 workflows, stop and remove the retired
`harden-llm-batch-worker` container, and remove `harden-llm-batch-worker` from
`/home/kirill/.config/harden-llm/production.json`. Follow the [scoped commands
and exit table](../plans/gateway-image-build-deployment-spec.md#5-deployment-contract)
and [single-gateway rollout procedure](cpa-batch-jobs.md#21-production-controller-rollout).

1. Check and, when reviewed differences require it, apply
   `--services harden-llm-gateway --expected-release "$release_sha"`. Exit 0
   means equivalent. For exit 2, inspect every difference and apply the same
   scope only after review. Exit 1 requires diagnosis.
2. When applying a changed gateway, `gateway-schema` runs once with the accepted
   gateway image before `harden-llm-gateway` starts (cutting batch tables cleanly
   to `hllm_batch_schema_version = 2` while keeping reference tables untouched),
   and Compose `--wait` verifies gateway HTTP health. Only when the approved
   production scope includes a separately certified web image (such as changed
   Phoenix sources, locked dependencies, OpenAPI schema, base images or runtime
   OS packages), set the web image override, expected image ID and both web
   release variables to its accepted identity, then check/apply web with
   `web_sha`. Verify final scoped equivalence, identities, HTTP health,
   `hllm_cpa_gate_*` Prometheus metrics, and `harden-llm-batch-v3` pollers.
3. For rollback first confirm prior schema and batch compatibility, drain active
   `HLLMBatchJobV3` workflows, and restore the matching gateway image and release
   fields in the descriptor. Revert web separately when selected. Follow the
   [rollback procedure](../plans/gateway-image-build-deployment-spec.md#6-rollback).

A changed gateway apply runs `gateway-schema` from the accepted gateway image
and protected database configuration before application startup. A frontend-only
or equivalent apply runs no schema command. The scoped commands preserve shared
dependencies.

The approved obsolete-resource list is `deploy/reference-reset.json`. Remove
that old HLLM database container and volume only during the reviewed production
cutover. It grants no permission to reset shared PostgreSQL, identities, other
products, Garage objects or credentials. Do not use `down -v` on a shared stack.

## 3. Access and stored data

Control Plane and Portal own enabled human logins. Phoenix uses its server-held
HLLM key to call Go. Same-key clients share profiles, history, cache and artifacts;
different keys are isolated. Workspace drafts additionally use the stable Portal
user ID within the host key's scope. There is no Go user registry.

Reference runs can record history in PostgreSQL. Ordinary `/v1` calls never
write product history. Laminar receives diagnostics only. A history failure
preserves the inference result and never repeats inference. Full history records
load when details are expanded; list pages contain summaries. Explicit Save
creates a complete immutable profile snapshot; selecting or editing changes the
draft. Git presets remain credential-free starting values.

Fresh reference workspaces initially select the `CPA gpt-6-luna` preset when
available. Saved workspace selections are restored; deployments without that
preset use their first available profile. This UI default does not replace the
explicit model supplied by an ordinary OpenAI API request.

See [production component identities](../plans/gateway-image-build-deployment-spec.md#2-artifact-and-production-identity)
for the active images and their verification receipt. The earlier
[main/dev reconciliation and client audit](../plans/evidence/harden-llm/web-search-parity/2026-11-11-main-client-closeout.md)
retains the downstream default-policy follow-ups.

## 4. Browser-free acceptance

```bash
curl --fail-with-body -sS https://harden-llm.prls.co/healthz
curl --fail-with-body -sS https://harden-llm.prls.co/readyz
```

These paths check the gateway without upstream inference. Verify Phoenix health
through its internal `/healthz` endpoint and Portal admission through the public
host. Authenticated `/api/v1/status` reports storage/history/artifact availability
independently. Release evidence records the exact source SHA, images, schema exit
and HTTP/auth results. Browser layout and paid-provider inference require their
separate explicit opt-ins.

## 5. Explicit browser and paid-provider acceptance

Run these checks only when the user explicitly authorizes the browser and any
provider spend. `make test-browser` is the existing local reference canary;
its process-owned backend reuses the canonical reference wire fixture and has
no paid-provider path. Run only one coordinated browser workflow per host.
The managed runner lease in `scripts/test-resource-lifecycle.mjs` can also
serialize an operator-owned production browser with local managed tests.

For deployed acceptance:

1. Read the current release receipt and verify actual component images and
   binary identities through the scoped production controller. A later
   test/docs commit does not relabel an unchanged application image.
2. Use a fresh test-owned browser with the existing dedicated Portal
   verification login. Consume protected values in memory through the existing
   environment resolver; never export cookies, copy a person's session, or
   publish credentials, screenshots or live response bodies.
3. Verify Portal return, LiveSocket, backend readiness and representative native
   desktop/mobile layout. Capture the verification workspace's draft payload
   before editing it. Check native control changes without submitting a Run.
4. For authorized inference, choose the existing CPA `gpt-6-luna` preset, search
   off, cache off, one attempt, and a small explicit output-token cap. Use a
   unique synthetic marker. Ordinary JSON/SSE acceptance uses `/v1/responses`;
   browser acceptance uses the reference Run through the normal UI. Check
   terminal output, exact attempts, usage and positive local stop; correlate
   existing stream IDs/counters with the dispatch event and authoritative permit.
   Configured profile rates produce a cost equivalent, not an invoice.
5. Inspect and delete only the marker-owned history record. Sign out, verify
   revocation of the session created by this check, restore the captured draft
   payload using its current revision, verify readback, and close the owned
   browser and runner lease even on failure. Preserve concurrent edits instead
   of overwriting them. Unknown inference outcomes permit metadata readback,
   never an automatic Run replay.
6. Record actual sources, component identities, gate results, spend bounds,
   cleanup and observed console/resource failures. Cross-owner diagnostics
   remain explicit; do not broaden CSP or change an assertion to conceal them.
