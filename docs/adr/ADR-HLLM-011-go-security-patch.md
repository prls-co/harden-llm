# ADR-HLLM-011: Patch the Go Toolchain

- Status: Accepted
- Date: 2026-07-13
- Requirements: REQ-005, REQ-019 and WEB-TEST-012
- Verification: TEST-014, TEST-034, TEST-036, `go tool govulncheck ./...`

## Context

The implementation specifications selected Go 1.26.0. During P07,
`govulncheck` found reachable standard-library vulnerabilities in TLS, X.509,
HTTP, URL, and MIME-header paths. The newest finding, GO-2026-5856, required Go
1.26.5. The certified build subsequently advanced to the 1.26.6 patch release
with the same language and application contracts. These paths are relevant to
the public gateway and provider egress
boundary; suppressing the findings would not be a production-safe option.

## Decision

Require Go 1.26.9 in local certification, the gateway and fake-provider
builders, and the frontend browser-test image. Pin the official
`golang:1.26.9-alpine3.23` image by manifest digest. Keep the language/runtime
minor version and every application contract unchanged.

## Consequences

Builders may use Go's authenticated toolchain download when the host has an
older 1.26 patch. Release certification must report the selected toolchain and
must fail on any reachable vulnerability. All deterministic, race, integration,
and browser-free Compose gates are rerun after the patch. Browser checks remain
explicit user opt-ins under ADR-HLLM-015.

Rolling back to Go 1.26.0 is prohibited while the advisories apply. A future
patch upgrade follows the same image-digest, vulnerability, and full-test flow.

## 2026-10-13 security refresh

P06 release run 38373119904 found 11 reachable advisories in the Go 1.26.6
standard library, including GO-2026-6617 in `net/http` and `x/net/http2`.
[Go 1.26.9](https://go.dev/doc/devel/release#go1.26.9) and
[`golang.org/x/net` v0.60.0](https://pkg.go.dev/vuln/GO-2026-6617) provide the
corresponding security fixes. Update module/CI/image pins together, retain the
1.26 language/runtime series, and require a fresh full release certification.
Historical evidence remains bound to its original toolchain and SHA.

## 2026-12-16 security refresh

Scheduled release runs `49691002689` and `49840031479` (issue #197) failed
`go-vulnerability` (`TEST-013`) on five reachable advisories in Go `1.26.11`
and `golang.org/x/net` `v0.60.0` (`GO-2026-7052`, `GO-2026-7051`,
`GO-2026-7049`, `GO-2026-7039`, `GO-2026-7037`), plus two uncalled module
advisories in `golang.org/x/net` (`GO-2026-6866`, `GO-2026-6860`).
[Go 1.26.12](https://go.dev/doc/devel/release#go1.26.12) and
`golang.org/x/net` `v0.65.0` resolve all seven advisories while keeping the
1.26 language/runtime series unchanged. Because official `1.26.12` images no
longer publish `alpine3.23`, all three Go builder Dockerfiles pin
`golang:1.26.12-alpine3.25` by multi-arch manifest digest and refresh the
gateway builder's Alpine `git` pin accordingly. `TEST-539` now enforces
version parity across `go.mod`, CI `GO_VERSION`, and all three builder
Dockerfiles.
