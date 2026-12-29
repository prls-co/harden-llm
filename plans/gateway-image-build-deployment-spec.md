# Gateway Image Build and Deployment Specification

- Specification: `SPEC-HLLM-IMAGE-DEPLOYMENT-001`.
- Status: Active; local-build/local-deployment lifecycle.
- Decision record: [ADR-HLLM-028](../docs/adr/ADR-HLLM-028-local-image-build-deployment.md).
- Requirements: [Gateway image deployment KERs](gateway-image-build-deployment-kers.md).
- Historical publisher source: [compressed reference bundle](../docs/archive/README.md).

## 1. Purpose and scope

Define how Harden LLM's gateway image is built, identified, deployed, verified,
and rolled back on the existing single production Docker host. The build source
is the exact merged commit checked out by a recorded successful release run. The
runtime image is retained locally on that host and addressed by a never-reused
full-source-SHA tag.

The active lifecycle does not publish or pull this image from a registry. It
does not introduce a second build system, deployment scheduler, image service,
database, or CI release path. The existing Dockerfile, Make gates, Compose
configuration, production-config command, and host remain the owners.

This specification does not claim high availability, off-host disaster
recovery, bit-for-bit reproducible image layers, a production capacity result,
or a supported multi-host rollout. Those require separate evidence and a new
decision.

## 2. Artifact and production identity

The production single-container gateway (`harden-llm-gateway`, hosting the embedded `harden-llm-batch-v3` Temporal worker per [ADR-HLLM-037](../docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md)) and Phoenix web application (`harden-llm-web`) run `v0.3.0` at `6b4fc8d15a5971e7a565fb3caa974416cd19561f`: gateway image `sha256:d45d812132b3515c9f992ee36bf0dcc0276f2344358dae4c8a6fc8823451e144` (`harden-llm-gateway:release-6b4fc8d15a5971e7a565fb3caa974416cd19561f`) and web image `sha256:a677bd4db1ec2b1c02a9902c174a2b1342313f47a56a591213f4569404357627` (`harden-llm-web:release-6b4fc8d15a5971e7a565fb3caa974416cd19561f`). Both application components were rebuilt and promoted in scoped order (retiring the separate `harden-llm-batch-worker` container and `HLLMCPAPoolV2` workflow, and cutting batch persistence cleanly to `hllm_batch_schema_version = 2`) because issue `#201` changed Go execution/admission/batch packages, `api/openapi.yaml`, `deploy/batch/compose.yml`, `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`, `HardenLlmUI`, and locked Hex dependencies (`tailwind 0.5.3`, `esbuild 0.10.1`, `hackney 4.15.1`, `mint 1.12.2`, `plug 1.21.0`). The [issue #201 production receipt](evidence/harden-llm/issue-201/production-release/receipt.json) identifies each component, its image and its browser-free acceptance checks. The private pre-rollout descriptor is retained as `checkpoints/production-before-v0.3.0.json` alongside the production descriptor.

The preceding `v0.2.3` gateway, batch worker and Phoenix web release ran `7edd986e9fbc52bd54a8d8edd42261a0061506d1`: gateway/worker image `sha256:4893a77cae1d92c4979f944d656d7c1450f75eec82fae35486927dd9b1a187b9` (`harden-llm-gateway:release-7edd986e9fbc52bd54a8d8edd42261a0061506d1`) and web image `sha256:20c04080f9579618390586aad64f28a6b9d23d75081bda5dd9e99ac12292dfca` (`harden-llm-web:release-7edd986e9fbc52bd54a8d8edd42261a0061506d1`) ([PR #199 production receipt](evidence/harden-llm/pr-199/production-release/receipt.json)).

The preceding `v0.2.2` gateway and batch worker release ran `713e8ea9d0afb46517f6e2050f412ab6f60d472e` (`sha256:ca0210dd593c7323b7404096803cc0aa75fe6a60eaf2ee0141bb3b83b3fa396f`) while Phoenix retained its `v0.2.0` image from `4cdb11c3fcabf22a2d902ae55a36514d63138f63` ([PR #193 production receipt](evidence/harden-llm/pr-193/production-release/receipt.json)).

The preceding `v0.2.1` gateway and batch worker release ran `c43f467a1210ea4ccb4312669a41aedd9b1bbe01` ([PR #191 production receipt](evidence/harden-llm/pr-191/production-release/receipt.json)).

The [issue #188 receipt](evidence/harden-llm/issue-188/production-release/receipt.json) records the previous rollout of all three components.

The preceding production release used `6fe81e8dbc6e0b842271610eb6429be34390acec`. The [issue #186 production receipt](evidence/harden-llm/issue-186/production-release/receipt.json) records the immutable images and exact-source qualification.

The preceding application release used `c86895c24b82a35ebac2e91399c2f2c7f2404fc3`. The
[issue #184 production receipt](evidence/harden-llm/issue-184/2026-11-20-production/deployment.json)
and [release certification](../docs/release-certification.md#2026-11-21-preset-search-diagnostics-and-frontend-security-patches)
record both images, the worker-first rollout and the authenticated HTTP checks.

The prior production identity is recorded in the
[issue #153 citation evidence receipt](evidence/harden-llm/issue-153/production-release/receipt.json)
and [release certification](../docs/release-certification.md#2026-11-15-search-citation-evidence-and-partial-result-warnings).
Gateway, worker and web use certified source
`2caa7dae20babbd842d62ab2afe69447fff8f037`, from exact-main release run
`43656452327`, attempt 1. Gateway/worker image ID is
`sha256:daaac0bcd675210d5edf621c2d37fd273dbdf67804f6766ea94886db3d294688`;
web image ID is
`sha256:135780270f0a67f3860ed2fa5e26c889569efdb1c03b73cd5971a1a52b4cfb9d`.
Worker pollers and generation-2 pool readiness were confirmed before applying
gateway/web. TEST-435 HTTP/auth/reference checks and Portal login pass without
inference. Retained CPA qualification and native Gemini fixture coverage are
separate from these deployment checks; no browser ran.

The prior [issue #149 SSE cleanup receipt](evidence/harden-llm/issue-149/production-release/receipt.json)
records gateway/worker source
`240037abb731773edf2a63dd78d5e6a8f755600d`; unchanged web inputs retain
source `efd0d85eb488b0dc8a78a97f6a7851218d9ed53f` and its image at that checkpoint.
The cumulative provider-stream byte limit and request inspections remain intact;
only the redundant equal-sized event check was removed. PR #179's subsequent
one-line test wait changes no application image inputs.

The previous gateway/worker source
`0f9a02c6e73695ff4e67ee5f7ddc538ecc5d9372` remains recorded in the
[November 11 transport/admission diagnostics receipt](evidence/harden-llm/issue-162/diagnostics/production-release/receipt.json).
The subsequent [explicit browser/paid acceptance](evidence/harden-llm/issue-162/diagnostics/browser-paid/receipt.json)
qualified those same deployed components. Its canary corrections are tests/docs
only; the existing component-input policy selects no application image build.
The identities below are retained historical checkpoints.

The November 4 production application identity was source
`f1ebdc41e4ea7c38b65f256b346b1f2cad3dbfb4`, exact release run `41857609943`
attempt 1, recorded in the [November 4 CPA production receipt](evidence/harden-llm/cpa-admission/2026-11-04-production-cpa.json).
Gateway and worker share the gateway image; frontend runtime changes require
the separately built web image from that same qualified source. Worker/tooling
adoption uses the existing protected controller, self-hosted Temporal and scoped
HLLM storage. Operations follow-up `fa2de8b` does not rebuild or relabel those
unchanged runtime artifacts. Publication retains the existing local-image policy.

The previous production identity is recorded in the
[October 16 Model Recall prerequisite release](../docs/release-certification.md#october-16-model-recall-prerequisite-production-qualification):
gateway source `474342a2bbf7273df9b050b386447dc0d7954ea7`, exact release run
38869145461 attempt 1, and retained frontend source
`5f908f62d244b5b19d86c2ff9691c3deea24e11c`, exact release run 38864492320
attempt 1. The components have separate immutable image identities; the Go-only
dependency correction does not rebuild the unchanged frontend.
The preceding `4ad4072` [workflow-coverage release](evidence/harden-llm/workflow-test-coverage/acceptance.md)
and earlier reference-decoupling/UI releases remain historical evidence.
Subsequent documentation commits are not application image identities.

The historical 2026-09-22 retirement transition kept the already-running application
image and changes only its local Docker reference in the protected descriptor.
The image itself is not rebuilt or changed by this documentation and publisher
cleanup.

| Field | Value |
| --- | --- |
| Application-bearing source SHA | `6887fcd8146961dc64598dd7a236e7a9fc522c9c` |
| Runtime platform | `linux/amd64` |
| Existing Docker image ID | `sha256:036d82749a1e5a29e36c848d5fca955c4b416858c9ea272f2cf1b4428210905b` |
| Local immutable-by-policy tag | `harden-llm-gateway:release-6887fcd8146961dc64598dd7a236e7a9fc522c9c` |
| Production Docker context | `default` on the existing host |
| Compose service/container | `harden-llm-gateway` / `harden-llm-harden-llm-gateway-1` |
| Source, revision, and version labels | `https://github.com/prls-co/harden-llm`, full source SHA, full source SHA |

Docker image IDs are recorded for exact local identity. Rebuilding the same
source is required to preserve source/version/platform identity, but this
specification does not assert that separate builds produce identical image
IDs or OCI digests; that has not been certified.

## 3. Active ownership and boundaries

1. Git `main` owns source and versioned build inputs.
2. The root `Dockerfile` owns the pinned Go builder and image construction.
3. The existing release gates own source acceptance. A specific successful
   release workflow run and attempt own the candidate SHA; a moving branch name
   or a different workflow run cannot substitute for that evidence. No
   registry-only test gate is active.
4. The target Docker daemon owns the local image and rollback image.
5. `/home/kirill/.config/harden-llm/production.json` owns non-secret host
   deployment identity. It remains outside Git, mode `0600`, and contains no
   provider or production credential values.
6. `scripts/production-config.mjs` owns scoped Compose resolution, image-ID
   checks, runtime comparison, and application. It remains read-only by
   default; `apply` requires an explicit service scope and release SHA.
7. This specification, its KERs, ADR-HLLM-028, the release record, and the
   checksummed reference archive own the durable lifecycle decision and
   restoration information.

The frontend image, Postgres, Garage, telemetry services, configuration
sources, secrets, profiles, sessions, and persistent volumes are outside this
gateway-only lifecycle change. The separately approved reference-decoupling
P05/P06 expansion is recorded in ADR-HLLM-028 and the KER acceptance table;
`docs/reference-production-cutover.md` owns its schema/shared-service operations.

## 4. Build contract for a future application release

1. Select a specific completed attempt of `test-hierarchy.yml` whose
   `browser-free release` job and `make test-release` step both succeeded. Read
   that attempt's full 40-character `headSha`; this exact tested commit is the
   candidate source SHA. Record the run ID, attempt, URL, and SHA. Fetch
   `origin/main` and require the SHA to be an ancestor of it. Do not replace the
   recorded SHA with the current value of a moving branch.
2. Require the recorded release attempt to pass before building on the
   production host. Record any other exact-SHA checks selected by repository
   policy; a path-filtered or otherwise unselected check is `not applicable`,
   not evidence to borrow from another SHA. A successful
   fast-only run with the release job skipped is not release certification. A
   later documentation-only commit can be a valid candidate when it is the
   exact source tested by the accepted release run; documentation changes alone
   do not require a new image or permit relabelling an existing image. Do not
   run the service-heavy release suite against the live production daemon. Do
   not raise test or provider timeouts to compensate for failures; inspect the
   runner reports and resolve the actual failing task.

   Fetch the trusted branch, record the SHA that the dispatch should select,
   then dispatch a future release run only when a release is intended. Require
   the run-specific URL returned by `gh`; do not discover the candidate as the
   latest run:

   ```bash
   if ! git fetch --no-tags origin \
     '+refs/heads/main:refs/remotes/origin/main'; then
     printf 'Could not fetch the trusted main branch; stop.\n' >&2
     exit 1
   fi
   if ! HLLM_DISPATCH_SHA="$(git rev-parse origin/main)"; then
     printf 'Could not resolve the fetched main branch; stop.\n' >&2
     exit 1
   fi
   if [[ ! "$HLLM_DISPATCH_SHA" =~ ^[0-9a-f]{40}$ ]]; then
     printf 'The fetched main SHA is not a full lowercase commit ID; stop.\n' >&2
     exit 1
   fi
   if ! HLLM_DISPATCH_OUTPUT="$(gh workflow run test-hierarchy.yml \
     --repo prls-co/harden-llm --ref main --field suite=release)"; then
     printf 'The release workflow dispatch failed; stop.\n' >&2
     exit 1
   fi
   printf '%s\n' "$HLLM_DISPATCH_OUTPUT"
   if [[ "$HLLM_DISPATCH_OUTPUT" =~ ^[[:space:]]*https://github\.com/prls-co/harden-llm/actions/runs/([0-9]+)[[:space:]]*$ ]]; then
     HLLM_RELEASE_RUN_ID="${BASH_REMATCH[1]}"
   else
     printf 'The dispatch did not return an unambiguous run URL; stop.\n' >&2
     exit 1
   fi
   ```

   After it completes, inspect that exact workflow file and attempt:

   ```bash
   (
     set -euo pipefail
     : "${HLLM_RELEASE_RUN_ID:?Set the recorded release run ID}"
     : "${HLLM_DISPATCH_SHA:?Set the full pre-dispatch main SHA}"
     HLLM_RELEASE_API_JSON="$(gh api \
       "repos/prls-co/harden-llm/actions/runs/$HLLM_RELEASE_RUN_ID")"
     jq -e --arg expected_sha "$HLLM_DISPATCH_SHA" '
       .path == ".github/workflows/test-hierarchy.yml" and
       .event == "workflow_dispatch" and
       .head_branch == "main" and
       (.head_sha | test("^[0-9a-f]{40}$")) and
       .status == "completed" and
       .conclusion == "success" and
       (.run_attempt | type == "number" and . >= 1) and
       .head_sha == $expected_sha
     ' <<<"$HLLM_RELEASE_API_JSON" >/dev/null
     HLLM_RELEASE_RUN_ATTEMPT="$(jq -r .run_attempt \
       <<<"$HLLM_RELEASE_API_JSON")"
     HLLM_RELEASE_API_SHA="$(jq -r .head_sha \
       <<<"$HLLM_RELEASE_API_JSON")"
     HLLM_RELEASE_API_URL="$(jq -r .html_url \
       <<<"$HLLM_RELEASE_API_JSON")"
     if [[ "$HLLM_RELEASE_API_URL" != \
           "https://github.com/prls-co/harden-llm/actions/runs/$HLLM_RELEASE_RUN_ID" ]]; then
       printf 'The API response URL does not match the recorded run ID.\n' >&2
       exit 1
     fi
     HLLM_RELEASE_RUN_JSON="$(gh run view "$HLLM_RELEASE_RUN_ID" \
       --attempt "$HLLM_RELEASE_RUN_ATTEMPT" \
       --json attempt,workflowName,event,headBranch,headSha,status,conclusion,url,jobs)"
     jq -e --argjson attempt "$HLLM_RELEASE_RUN_ATTEMPT" \
       --arg expected_sha "$HLLM_RELEASE_API_SHA" \
       --arg expected_url "$HLLM_RELEASE_API_URL/attempts/$HLLM_RELEASE_RUN_ATTEMPT" '
       .attempt == $attempt and
       .workflowName == "Harden-LLM test hierarchy" and
       .event == "workflow_dispatch" and
       .headBranch == "main" and
       .status == "completed" and
       .conclusion == "success" and
       .headSha == $expected_sha and
       .url == $expected_url and
       ([.jobs[] |
         select(.name == "browser-free release" and .conclusion == "success") |
         .steps[] |
         select(.name == "Run make test-release" and .conclusion == "success")]
        | length) == 1
     ' <<<"$HLLM_RELEASE_RUN_JSON" >/dev/null
     HLLM_RELEASE_SHA="$(jq -r .headSha <<<"$HLLM_RELEASE_RUN_JSON")"
     HLLM_RELEASE_URL="$(jq -r .url <<<"$HLLM_RELEASE_RUN_JSON")"
     printf 'Accepted release run %s attempt %s at %s for %s\n' \
       "$HLLM_RELEASE_RUN_ID" "$HLLM_RELEASE_RUN_ATTEMPT" \
       "$HLLM_RELEASE_URL" "$HLLM_RELEASE_SHA"
   )
   ```

   Preserve the recorded values outside the subshell for the later build step,
   or set them again from the accepted evidence. Never select an arbitrary
   latest successful run.
3. Set `HLLM_RELEASE_SHA` from the accepted release-run evidence, then use the
   following fail-fast Bash subshell. Run the subshell directly; do not place it
   in an `if`, `&&`, or `||` condition that changes Bash's `errexit` behavior.
   Do not run two builds for the same release tag concurrently.

   <!-- gateway-local-build:start -->
   ```bash
   (
     set -euo pipefail

     : "${HLLM_RELEASE_SHA:?Set the accepted release-run head SHA}"
     : "${PRIVATE_MODULE_TOKEN:?Set the private dependency read credential; never print it}"
     HLLM_DOCKER_CONTEXT="${HLLM_DOCKER_CONTEXT:-default}"
     case "$HLLM_RELEASE_SHA" in
       (????????????????????????????????????????)
         if [[ ! "$HLLM_RELEASE_SHA" =~ ^[0-9a-f]{40}$ ]]; then
           printf 'Release SHA must be 40 lowercase hexadecimal characters.\n' >&2
           exit 1
         fi
         ;;
       (*)
         printf 'Release SHA must be 40 lowercase hexadecimal characters.\n' >&2
         exit 1
         ;;
     esac

     HLLM_IMAGE_TAG="harden-llm-gateway:release-$HLLM_RELEASE_SHA"
     git fetch --no-tags origin \
       '+refs/heads/main:refs/remotes/origin/main'
     git merge-base --is-ancestor "$HLLM_RELEASE_SHA" origin/main
     docker --context "$HLLM_DOCKER_CONTEXT" info --format '{{.ServerVersion}}' \
       >/dev/null

     HLLM_EXISTING_IMAGE_IDS="$(docker --context "$HLLM_DOCKER_CONTEXT" \
       image ls --quiet --no-trunc --filter "reference=$HLLM_IMAGE_TAG")"
     if [[ -n "$HLLM_EXISTING_IMAGE_IDS" ]]; then
       printf 'Release tag already exists; verify and reuse it separately.\n' >&2
       exit 1
     fi

     HLLM_BUILD_PARENT="$(mktemp -d /var/tmp/harden-llm-build.XXXXXX)"
     printf 'Owned diagnostic build directory: %s\n' "$HLLM_BUILD_PARENT" >&2
     HLLM_BUILD_ROOT="$HLLM_BUILD_PARENT/source"
     git worktree add --detach "$HLLM_BUILD_ROOT" "$HLLM_RELEASE_SHA"

     HLLM_WORKTREE_HEAD="$(git -C "$HLLM_BUILD_ROOT" rev-parse HEAD)"
     if [[ "$HLLM_WORKTREE_HEAD" != "$HLLM_RELEASE_SHA" ]]; then
       printf 'Detached worktree does not match the accepted release SHA.\n' >&2
       exit 1
     fi
     HLLM_WORKTREE_STATUS="$(git -C "$HLLM_BUILD_ROOT" \
       status --porcelain --untracked-files=all)"
     if [[ -n "$HLLM_WORKTREE_STATUS" ]]; then
       printf 'Detached release worktree is not clean.\n' >&2
       exit 1
     fi

     docker --context "$HLLM_DOCKER_CONTEXT" build \
       --file "$HLLM_BUILD_ROOT/Dockerfile" \
       --platform linux/amd64 \
       --build-arg "VERSION=$HLLM_RELEASE_SHA" \
       --build-arg "REVISION=$HLLM_RELEASE_SHA" \
       --secret id=private_module_token,env=PRIVATE_MODULE_TOKEN \
       --tag "$HLLM_IMAGE_TAG" "$HLLM_BUILD_ROOT"

     HLLM_IMAGE_METADATA="$(docker --context "$HLLM_DOCKER_CONTEXT" \
       image inspect \
       --format '{{.Id}}|{{.Os}}|{{.Architecture}}|{{index .Config.Labels "org.opencontainers.image.source"}}|{{index .Config.Labels "org.opencontainers.image.revision"}}|{{index .Config.Labels "org.opencontainers.image.version"}}' \
       "$HLLM_IMAGE_TAG")"
     HLLM_METADATA_SEPARATORS="${HLLM_IMAGE_METADATA//[^|]/}"
     if [[ "$HLLM_IMAGE_METADATA" == *$'\n'* ||
           "${#HLLM_METADATA_SEPARATORS}" -ne 5 ]]; then
       printf 'Built image metadata is malformed.\n' >&2
       exit 1
     fi
     IFS='|' read -r HLLM_IMAGE_ID HLLM_IMAGE_OS HLLM_IMAGE_ARCH \
       HLLM_IMAGE_SOURCE \
       HLLM_IMAGE_REVISION HLLM_IMAGE_VERSION <<<"$HLLM_IMAGE_METADATA"
     if [[ ! "$HLLM_IMAGE_ID" =~ ^sha256:[0-9a-f]{64}$ ]]; then
       printf 'Built image ID is not a sha256 identity.\n' >&2
       exit 1
     fi
     if [[ "$HLLM_IMAGE_OS" != "linux" || "$HLLM_IMAGE_ARCH" != "amd64" ]]; then
       printf 'Built image platform is not linux/amd64.\n' >&2
       exit 1
     fi
     if [[ "$HLLM_IMAGE_SOURCE" != "https://github.com/prls-co/harden-llm" ]]; then
       printf 'Built image source label is incorrect.\n' >&2
       exit 1
     fi
     if [[ "$HLLM_IMAGE_REVISION" != "$HLLM_RELEASE_SHA" ||
           "$HLLM_IMAGE_VERSION" != "$HLLM_RELEASE_SHA" ]]; then
       printf 'Built image revision/version does not match the release SHA.\n' >&2
       exit 1
     fi

     HLLM_VERSION_OUTPUT="$(docker --context "$HLLM_DOCKER_CONTEXT" run \
       --pull never --network none --rm "$HLLM_IMAGE_TAG" version)"
     if [[ "$HLLM_VERSION_OUTPUT" != "$HLLM_RELEASE_SHA" ]]; then
       printf 'Gateway version output does not match the release SHA.\n' >&2
       exit 1
     fi

     HLLM_FINAL_WORKTREE_STATUS="$(git -C "$HLLM_BUILD_ROOT" \
       status --porcelain --untracked-files=all)"
     if [[ -n "$HLLM_FINAL_WORKTREE_STATUS" ]]; then
       printf 'Release worktree changed during the build.\n' >&2
       exit 1
     fi
     git worktree remove "$HLLM_BUILD_ROOT"
     rmdir "$HLLM_BUILD_PARENT"
     printf 'Accepted local image: %s %s %s\n' \
       "$HLLM_RELEASE_SHA" "$HLLM_IMAGE_TAG" "$HLLM_IMAGE_ID"
   )
   ```
   <!-- gateway-local-build:end -->

   If any command fails after allocation, keep the printed owned worktree and
   local image for diagnosis. Do not force-remove the worktree or automatically
   delete the image. If the release tag already exists, do not build over it;
   validate and reuse it only through a separate operator review of its exact
   image ID, platform, source/revision/version labels, and isolated `version`
   output. The version probe uses `--pull never`; the source build can still
   require network access for build dependencies.
4. Before deployment, inspect the image ID, OS/architecture, and OCI
   source/revision/version labels; run the isolated gateway `version` command.
   Require the full SHA in the version output and labels, and require the image
   ID to be the one recorded in the descriptor candidate.
5. Keep at least the current and prior known-good gateway images until the
   rollback window is deliberately closed. Do not prune images or volumes as
   part of this workflow.

The release identity inputs are intentionally the exact merged SHA from the
accepted release run. A release that changes the Dockerfile, Go dependencies,
build flags, or gateway code must complete the release gate before promotion.
A documentation-only commit does not retroactively change the identity of an
already-built or already-deployed image.

## 5. Deployment contract

1. Confirm target Docker context and exact image availability on that same
   daemon. A local image on another machine is not a production artifact.
2. Capture a mode-restricted copy and checksum of the current host descriptor
   before changing it. Preserve its owner and mode.
3. For the batch-enabled descriptor, set the gateway and worker entries in
   `serviceImageOverrides` to the same certified tag, and both services'
   `expectedImage` fields to its exact local image ID. Set their release
   fields in `identityEnvironment` and applicable `serviceEnvironmentOverrides`
   to the same full source SHA before checking either service. Preserve the
   remaining settings. A deployment without the batch overlay updates the
   gateway entry and proceeds directly to the gateway stage.
4. Use the protected descriptor and Docker context that own these services.
   Set `release_sha` to the certified 40-character source for this operation.
   Define the scoped controller command in Bash:

   ```bash
   descriptor=/home/kirill/.config/harden-llm/production.json
   controller() {
     node scripts/production-config.mjs "$1" --descriptor "$descriptor" \
       --services "$2" --expected-release "$3"
   }
   ```

   For each service run `check` first. Review its result before running
   `apply`. Use these exit codes for both promotion and rollback.

   | Operation | Exit | Meaning and required action |
   | --- | ---: | --- |
   | `check` | `0` | Runtime was verified and the selected candidate is already equivalent; do not apply. |
   | `check` | `2` | Differences were found. Review every reported field. This can represent an expected old running release or a blocking desired-candidate/configuration problem. |
   | `check` | `1` | Input, descriptor, Compose/runtime inspection, or command execution failed; stop and resolve the error. |
   | `apply` | `0` | The selected service was already equivalent or converged successfully. |
   | `apply` | `1` | Application was blocked or failed; `apply` never returns `2`. Inspect current runtime state before rollback or another attempt. |

   Exit `2` from `check` does not authorize application by itself. Wrong or
   unavailable desired images, wrong desired release metadata, unapproved
   fields, and unexplained configuration changes are blockers. Expected
   running-image/release differences can proceed only after every field is
   reviewed for the selected service. Keep the review and apply as separate operations.
5. With the batch overlay, follow the [staged batch procedure](../docs/cpa-batch-jobs.md#21-production-controller-rollout).

   - Run `controller check harden-llm-batch-worker "$release_sha"`. After
     reviewing allowed differences, apply with
     `controller apply harden-llm-batch-worker "$release_sha"`. Require the
     follow-up scoped check to exit 0. The worker has process health. Its
     HTTP health check is intentionally disabled.
   - Run the matching binary against the exact container returned by a fresh
     worker check. From the repository root, reuse the controller's Docker
     context and transport environment, including any descriptor-supplied
     `DOCKER_CONFIG`, TLS and socket settings:

     ```bash
     node --input-type=module - "$descriptor" "$release_sha" <<'JS'
     import { spawnSync } from "node:child_process";
     import { buildComposeEnvironment, loadDescriptor, runCheck } from "./scripts/production-config.mjs";
     const [path, expectedRelease] = process.argv.slice(2);
     const descriptor = loadDescriptor(path);
     const checked = runCheck(descriptor, { services: ["harden-llm-batch-worker"], expectedRelease });
     const id = checked.runtime[0]?.container?.Id;
     if (!checked.runtimeVerified || checked.differences.length || !/^[0-9a-f]{64}$/.test(id ?? "")) {
       throw new Error("worker equivalence and container identity are required");
     }
     const child = spawnSync("docker", ["--context", descriptor.dockerContext, "exec", id,
       "/harden-llm-gateway", "batch-upgrade"], { env: buildComposeEnvironment(checked.resolved), stdio: "inherit" });
     process.exitCode = child.status ?? 1;
     JS
     ```

     Require successful exit, `v2_ready` and the configured pool ID. The
     command confirms that the workflow generation matches the active
     database marker. The reported `outstanding` counts current V2 permits
     and can be positive after a successful handoff. A step requiring an idle
     pool must quiesce submissions and establish its own drain condition.
     From the approved Temporal endpoint and namespace,
     verify a poller owned by this worker after its container start for each
     queue/type. Supply the worker's configured queue in `queue`. Use the
     deployment's Temporal CLI connection settings for these read-only calls:

     ```bash
     temporal task-queue describe --legacy-mode --task-queue "$queue" --task-queue-type-legacy workflow
     temporal task-queue describe --legacy-mode --task-queue "$queue" --task-queue-type-legacy activity
     temporal task-queue describe --legacy-mode --task-queue "$queue/provider" --task-queue-type-legacy activity
     ```

   - Run `controller check harden-llm-gateway "$release_sha"`. After reviewing
     allowed differences run `controller apply harden-llm-gateway "$release_sha"`.
     When web runtime inputs change, first set the web `serviceImageOverrides`
     entry, `expectedImage`, and both `HARDEN_LLM_RELEASE` and
     `HARDEN_LLM_WEB_RELEASE` in the web identity and service environment
     overrides for its certified `web_sha`. Then run
     `controller check harden-llm-web "$web_sha"` and, after review,
     `controller apply harden-llm-web "$web_sha"`, using the web image's own
     certified full SHA. If an apply fails, inspect actual convergence before
     another action. Compose may already have run.
6. Re-run `check`; require `equivalent`. Verify the gateway is running and
   healthy with zero unexpected restarts, its container image ID and release
   environment match the selected build, API `/healthz` and `/readyz` return
   HTTP 200, and the Control Plane Portal `/login` remains HTTP 200. The HLLM web root redirects to the Portal login.
7. For the current reference wrapper, run TEST-435 for authenticated artifact/
   history feature status and compare the shared Garage/PostgreSQL owner identities.
   This proves configuration/readiness, not exhaustive stored-object integrity.
   The historical `audit-artifacts` CLI is retired; never restore it as a fallback.
   Artifact-storage changes require their separately selected integrity tests.
   Do not invoke browser or paid-provider checks automatically.
8. Record branch, source SHA, image tag and ID per selected service, descriptor
   before/after checksums, worker poller/readiness and health/HTTP results, and checks not performed
   in `docs/release-certification.md`.

If a descriptor change selects the already-running exact image and every
runtime field remains equivalent, no container recreation is required. That
is a successful reference transition, not a claim that a new application
image was deployed.

## 6. Rollback

This procedure requires compatibility with the current schema and retained data.
The reference-decoupling clean cut discarded the pre-cutover HLLM database; the
old PR #97 image is not an image-only rollback target. Follow ADR-HLLM-028 and
the reference cutover runbook for this boundary.

1. Stop if the intended prior image is not present on the target daemon or its
   image ID/version cannot be verified.
2. Verify the previous release supports the current schema, Temporal workflow
   generation and batch policy. For a batch-enabled descriptor, copy only the
   gateway **and worker** image tags, expected image IDs and release environment
   identities from the checkpoint into the current descriptor. Preserve web,
   shared services and any later unrelated settings. Use the matching prior
   gateway fields alone for a deployment without the batch overlay.
3. Set `release_sha` to the previous full source SHA. With the batch overlay,
   repeat section 5's worker check/apply, `batch-upgrade` and three poller
   checks before gateway check/apply. With the base descriptor, proceed
   directly to gateway check/apply. For a selected web rollback restore
   its prior image override, expected image ID and both web release values
   before its separate check/apply with the prior `web_sha`. The section 5
   exit table applies at each stage.
4. Require scoped `check` exit 0 and the expected image and release identity
   for each selected service. Confirm worker pollers when the batch overlay
   is present. Verify gateway health, API/web and reference probes and
   shared storage owner identities.
5. Retain the failed release image and diagnostics until the cause is
   understood. Do not delete volumes, databases, sessions, or unrelated
   containers during rollback.

## 7. Verification and completion evidence

The minimum evidence for a repository-only lifecycle cleanup is:

- the fast browser-free gate, manifest/tier policy verifier, and whitespace
  checks pass;
- no active workflow, task, or code path requires GHCR publication;
- the compressed historic publisher reference matches the recorded SHA-256;
- the production descriptor resolves the gateway's local tag to its recorded
  image ID and is equivalent to the running service;
- the public health/readiness and current reference feature-status checks pass;
- `main` contains the documentation and retirement changes.

Application source changes still use the application's release gates. A
docs-only or test-selection cleanup does not require rebuilding an unchanged
gateway image.

## 8. Risks and reconsideration triggers

- The current Docker host is the only verified, immediately usable location
  for these local image layers recorded by the project. Losing the host or its
  Docker data can require a source rebuild; this is not off-host disaster
  recovery.
- The prior private GHCR package was deleted on 2026-09-22 after owner approval
  and verification that production used the matching local image. It is no
  longer available for pulls while deletion remains in effect. GitHub
  [documents conditional restoration](https://docs.github.com/en/packages/learn-github-packages/deleting-and-restoring-a-package)
  within 30 days only while the same package namespace and version remain
  available and the operator has the required access. No restore was attempted
  or certified here, so that limited administrative option is not a backup or
  the supported release path. Keep the host-local immutable image and use the
  protected production descriptor for recreations; rebuild from tested source
  if that image is lost.
- A single-host local image lifecycle is not a multi-host promotion system.
- Registry publishing may be proposed again only with a concrete need such as
  multiple deploy targets, host/build separation, tested off-host image
  recovery, or reproducible promotion between environments. Reopening it
  requires a new ADR amendment, ownership/cost review, access controls,
  retention/restore policy, and scoped tests.
