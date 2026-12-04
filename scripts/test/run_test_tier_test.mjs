// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-049 TEST-281

import assert from "node:assert/strict";
import { after, afterEach, describe, test } from "node:test";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { promises as fs } from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

import { main, selectTasks, watchProcessSignals, resourceCleanupOptions, resolvedCommand, runCommand, runTasks, validateManifest, writeRunReport } from "../run-test-tier.mjs";

const TEST_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const fixtureSource = `
import fs from "node:fs";

const [mode, id, durationText] = process.argv.slice(2);
const duration = Number(durationText ?? 50);
const eventsPath = process.env.HARDEN_LLM_FAKE_EVENTS;
const record = (event) => fs.appendFileSync(eventsPath, JSON.stringify({ event, id, at: Number(process.hrtime.bigint()) }) + "\\n");

record("start");
const finish = (status = 0) => {
  record("end");
  process.exit(status);
};
process.on("SIGTERM", () => finish(143));
process.on("SIGINT", () => finish(130));

if (mode === "output" || mode === "output-fail") process.stdout.write("x".repeat(20_000));
if (mode === "credential") process.stdout.write(process.env.PRIVATE_MODULE_TOKEN ?? "");
if (mode === "resource-identity") process.stdout.write(JSON.stringify({
  runID: process.env.HARDEN_LLM_TEST_RUN_ID ?? null,
  resourceDirectory: process.env.HARDEN_LLM_TEST_RESOURCE_DIR ?? null,
  sourceSHA: process.env.HARDEN_LLM_TEST_SOURCE_SHA ?? null,
  supervisorPID: process.env.HARDEN_LLM_TEST_SUPERVISOR_PID ?? null,
  supervisorStart: process.env.HARDEN_LLM_TEST_SUPERVISOR_START ?? null,
}));
if (mode === "wait-for-release") {
  const releasePath = process.env.HARDEN_LLM_FAKE_RELEASE;
  const wait = () => fs.existsSync(releasePath) ? finish() : setTimeout(wait, 10);
  wait();
} else if (mode === "fail" || mode === "output-fail") setTimeout(() => finish(7), duration);
else setTimeout(() => finish(0), duration);
`;

const processCancellation = watchProcessSignals();
after(() => processCancellation.dispose());

const openFixtures = new Set();

async function fixture() {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "harden-llm-tier-test-"));
  const fixturePath = path.join(root, "fake-task.mjs");
  const eventsPath = path.join(root, "events.jsonl");
  await fs.writeFile(fixturePath, fixtureSource, { mode: 0o600 });
  await fs.writeFile(eventsPath, "", { mode: 0o600 });
  openFixtures.add(root);
  return { root, fixturePath, eventsPath };
}

async function closeFixtures() {
  for (const root of openFixtures) await fs.rm(root, { recursive: true, force: true });
  openFixtures.clear();
}

afterEach(closeFixtures);

// TEST-532 / issue #107: exercise the importing process, detached GNU time
// wrappers and native workers. The outer test owns cleanup even if its oracle fails.
for (const interrupt of ["SIGTERM", "SIGINT", "abort-resistant"]) {
  test(`TEST-532 importing runner joins owned descendants after ${interrupt}`, { timeout: 15_000 }, async () => {
    const data = await fixture();
    const parent = spawn(process.execPath, [path.join(TEST_ROOT, "scripts/test/fixtures/tier-runner-interruption.mjs"), data.root, interrupt], {
      stdio: ["ignore", "pipe", "pipe"],
    });
    let diagnostics = "";
    parent.stderr.on("data", chunk => { diagnostics += chunk.toString(); });
    parent.stdout.resume();
    const exited = new Promise(resolve => parent.once("close", (code, signal) => resolve({ code, signal })));
    let identities = [];
    const activeIdentity = async identity => {
      try {
        const stat = await fs.readFile(`/proc/${identity.pid}/stat`, "utf8");
        const fields = stat.slice(stat.lastIndexOf(")") + 2).split(" ");
        return fields[19] === identity.start && fields[0] !== "Z";
      } catch (error) {
        if (error.code === "ENOENT") return false;
        throw error;
      }
    };
    let deadlineTimer;
    try {
      const deadline = Date.now() + 8_000;
      while (Date.now() < deadline) {
        const records = await events(data);
        if (records.length === 3) { identities = records.flatMap(record => record.identities); break; }
        await new Promise(resolve => setTimeout(resolve, 10));
      }
      assert.equal(identities.length, 6, diagnostics || "three native workers and their wrappers must start before interruption");
      const before = Date.now();
      parent.kill(interrupt === "SIGINT" ? "SIGINT" : "SIGTERM");
      const result = await Promise.race([
        exited,
        new Promise((_, reject) => { deadlineTimer = setTimeout(() => reject(new Error("owned cancellation exceeded five-second budget")), 5_000); }),
      ]);
      assert.equal(result.signal, null, "owner must join tasks and exit normally, not die before cleanup");
      assert.equal(result.code, 1, diagnostics);
      assert.ok(Date.now() - before < 5_000);
      for (const identity of identities) assert.equal(await activeIdentity(identity), false, `owned PID ${identity.pid} survived cancellation`);
      assert.equal((await fs.readdir(data.root)).includes("result.json"), true, "runner returns after descendant cleanup");
      const report = JSON.parse(await fs.readFile(path.join(data.root, "result.json"), "utf8"));
      assert.equal(report.accepted, false);
      assert.deepEqual(report.cleanupErrors, []);
    } finally {
      clearTimeout(deadlineTimer);
      // The release is understood even by the TERM-resistant fixture. Never
      // signal a PID whose /proc start identity no longer matches this test.
      await fs.writeFile(path.join(data.root, "release"), "release");
      if (parent.exitCode === null && parent.signalCode === null) parent.kill("SIGTERM");
      for (const identity of identities) if (await activeIdentity(identity)) process.kill(identity.pid, "SIGKILL");
      if (parent.exitCode === null && parent.signalCode === null) parent.kill("SIGKILL");
      await exited;
    }
  });
}

test("service pool manifests require the Compose file and published service ports", () => {
  const manifest = {
    schemaVersion: 1,
    documentId: "test",
    resourceClasses: { service: { slots: 1, exclusive: false } },
    tasks: [{
      id: "postgres",
      testIds: ["TEST-049-service-pool-shape"],
      tier: "T3",
      resourceClass: "service",
      command: ["true"],
      dependsOn: [],
      timeoutMs: 1_000,
      cleanupOwner: "runner",
      network: "local-only",
      credentialKeys: [],
      requiredFor: ["test"],
      pathSelectors: [],
      servicePool: {
        composeFile: "deploy/test/compose.integration.yml",
        services: [{ name: "harden-postgres", port: 5432 }],
      },
    }],
  };

  assert.equal(validateManifest(manifest), manifest);
  assert.throws(() => validateManifest({
    ...manifest,
    tasks: [{ ...manifest.tasks[0], servicePool: { file: "compose.yml", services: [{ name: "db", port: 5432 }] } }],
  }), /servicePool requires composeFile/);
  assert.throws(() => validateManifest({
    ...manifest,
    tasks: [{ ...manifest.tasks[0], servicePool: { ...manifest.tasks[0].servicePool, services: [{ name: "db" }] } }],
  }), /require a name and positive port/);
});

function resources(overrides = {}) {
  return {
    cpu: { slots: 2, exclusive: false },
    service: { slots: 1, exclusive: false },
    release: { slots: 1, exclusive: true },
    ...overrides,
  };
}

function task(fixtureData, id, resourceClass = "cpu", mode = "ok", duration = 80, extra = {}) {
  return {
    id,
    testIds: [`TEST-049-${id}`],
    tier: "T0",
    resourceClass,
    command: [process.execPath, fixtureData.fixturePath, mode, id, String(duration)],
    workingDirectory: ".",
    dependsOn: [],
    timeoutMs: 10_000,
    cleanupOwner: "runner-test",
    network: "forbidden",
    credentialKeys: [],
    requiredFor: ["test"],
    pathSelectors: [],
    ...extra,
  };
}

async function runFixture(fixtureData, tasks, options = {}) {
  const { environment = {}, signal, ...runnerOptions } = options;
  return runTasks(tasks, {
    root: fixtureData.root,
    resourceClasses: resources(),
    environment: { HARDEN_LLM_FAKE_EVENTS: fixtureData.eventsPath, ...environment },
    runDirectory: path.join(fixtureData.root, "run"),
    signal: signal ? AbortSignal.any([processCancellation.signal, signal]) : processCancellation.signal,
    ...runnerOptions,
  });
}

async function events(fixtureData) {
  const contents = await fs.readFile(fixtureData.eventsPath, "utf8");
  return contents.trim() ? contents.trim().split("\n").map((line) => JSON.parse(line)) : [];
}

async function waitForEvent(fixtureData, event, id, timeoutMs = 2_000) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if ((await events(fixtureData)).some((record) => record.event === event && record.id === id)) return;
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  throw new Error(`timed out waiting for ${event}:${id}`);
}

test("TEST-049 refuses the real Docker lifecycle boundary without a managed lease", async () => {
  const data = await fixture();
  const environment = Object.fromEntries(Object.entries(process.env).filter(([key]) => (
    !key.startsWith("HARDEN_LLM_TEST_DAEMON_LOCK_")
    && key !== "HARDEN_LLM_TEST_RUN_ID"
    && key !== "HARDEN_LLM_TEST_RESOURCE_DIR"
  )));
  environment.PATH = data.root;
  const result = spawnSync(process.execPath, [path.join(TEST_ROOT, "scripts", "test", "test_resource_lifecycle_docker_test.mjs")], {
    cwd: TEST_ROOT,
    env: environment,
    encoding: "utf8",
    timeout: 5_000,
  });
  assert.equal(result.status, 1, result.stderr);
  assert.match(result.stderr, /requires scripts\/run-test-tier\.mjs to supply a managed run ID and inherited Docker lease/);
  assert.doesNotMatch(result.stderr, /ENOENT.*docker|spawn.*docker/i);
});

test("TEST-281 cleanup budgets are per task until an invocation-wide cancellation tail begins", () => {
  const invocationState = { cleanupDeadline: null };
  const firstTaskState = { cleanupDeadline: null };
  const firstCleanup = resourceCleanupOptions({
    cleanupTimeoutMs: 1_000,
    lifecycleState: invocationState,
    taskCleanupState: firstTaskState,
  }, 100);
  assert.equal(firstCleanup.cleanupDeadline, 1_100);
  assert.equal(invocationState.cleanupDeadline, null, "normal cleanup must not start the whole-run cancellation tail");

  const sameTaskCleanup = resourceCleanupOptions({
    cleanupTimeoutMs: 1_000,
    lifecycleState: invocationState,
    taskCleanupState: firstTaskState,
  }, 500);
  assert.equal(sameTaskCleanup.cleanupDeadline, 1_100, "setup-failure and final cleanup for one task share its deadline");

  const laterTask = resourceCleanupOptions({
    cleanupTimeoutMs: 1_000,
    lifecycleState: invocationState,
    taskCleanupState: { cleanupDeadline: null },
  }, 5_000);
  assert.equal(laterTask.cleanupDeadline, 6_000, "a long earlier test cannot consume the next task's cleanup allowance");

  invocationState.cleanupDeadline = 7_000;
  const abortedSibling = resourceCleanupOptions({
    cleanupTimeoutMs: 1_000,
    lifecycleState: invocationState,
    taskCleanupState: { cleanupDeadline: null },
  }, 6_500);
  assert.equal(abortedSibling.cleanupDeadline, 7_000, "after cancellation, all remaining task cleanup respects one invocation-wide cap");
});

function interval(records, id) {
  const matching = records.filter((record) => record.id === id);
  return { start: matching.find((record) => record.event === "start")?.at, end: matching.find((record) => record.event === "end")?.at };
}

describe("resource-aware tier runner", () => {
  test("Docker-backed host tasks inherit managed resource identity", async () => {
    const data = await fixture();
    const runDirectory = path.join(data.root, "managed-run");
    const resourceDirectory = path.join(data.root, "resource-ledger");
    const sourceSHA = "a".repeat(40);
    const managedTask = task(data, "garage-restart", "release", "resource-identity", 1, {
      requiresDocker: true,
    });
    const result = await runCommand(managedTask, {
      root: TEST_ROOT,
      runID: "managed-resource-identity-test",
      runDirectory,
      resourceDirectory,
      sourceSHA,
      seed: 104729,
      environment: { HARDEN_LLM_FAKE_EVENTS: data.eventsPath },
    });

    assert.equal(result.status, 0, JSON.stringify(result));
    const identity = JSON.parse(result.stdoutPreview);
    assert.equal(identity.runID, "managed-resource-identity-test");
    assert.equal(identity.resourceDirectory, resourceDirectory);
    assert.equal(identity.sourceSHA, sourceSHA);
    assert.equal(identity.supervisorPID, String(process.pid));
    assert.match(identity.supervisorStart, /^\d+$/);
  });

  test("container Compose fixtures inherit exact host resource ownership", () => {
    const sourceSHA = "a".repeat(40);
    const resourceDirectory = "/tmp/harden-llm-test-resources";
    const dockerSocketGID = 116;
    const taskDirectory = "/tmp/harden-llm-run/tasks/frontend-compose";
    const task = {
      id: "frontend-compose",
      command: ["mix", "test", "--only", "compose"],
      workingDirectory: "frontend",
      credentialKeys: ["PRIVATE_MODULE_TOKEN"],
      container: {
        image: "harden-llm-browser-test:local",
        network: "host",
        dockerSocket: true,
        mountAtHostPath: true,
        hostResourceIdentity: true,
      },
    };
    const command = resolvedCommand(task, {
      root: TEST_ROOT,
      runID: "host-resource-identity-test",
      resourceDirectory,
      taskDirectory,
      dockerSocketGID,
      environment: {
        PRIVATE_MODULE_TOKEN: "test-private-module-token-value",
        HARDEN_LLM_TEST_RESOURCE_DIR: resourceDirectory,
        HARDEN_LLM_TEST_SOURCE_SHA: sourceSHA,
        HARDEN_LLM_TEST_SUPERVISOR_PID: "1234",
        HARDEN_LLM_TEST_SUPERVISOR_START: "123456789",
      },
    });

    assert.ok(command.args.includes("--pid=host"));
    assert.ok(command.args.includes("--user"));
    assert.equal(
      command.args[command.args.indexOf("--user") + 1],
      `${process.getuid()}:${process.getgid()}`,
    );
    assert.ok(command.args.includes("--group-add"));
    assert.equal(command.args[command.args.indexOf("--group-add") + 1], String(dockerSocketGID));
    assert.ok(command.args.includes(`type=bind,src=${resourceDirectory},dst=${resourceDirectory}`));
    assert.ok(command.args.includes(`HARDEN_LLM_TEST_SOURCE_SHA=${sourceSHA}`));
    assert.ok(command.args.includes(`HARDEN_LLM_TEST_COMPOSE_WORK_ROOT=${taskDirectory}`));
    assert.ok(command.args.includes("PRIVATE_MODULE_TOKEN"));
    assert.ok(!command.args.some((argument) => argument.includes("test-private-module-token-value")));
    assert.ok(command.args.includes("HARDEN_LLM_TEST_SUPERVISOR_PID=1234"));
    assert.ok(command.args.includes("HARDEN_LLM_TEST_SUPERVISOR_START=123456789"));

    assert.throws(
      () => resolvedCommand(task, {
        root: TEST_ROOT,
        runID: "missing-host-resource-identity",
        resourceDirectory,
        taskDirectory,
        dockerSocketGID,
        environment: {
          HARDEN_LLM_TEST_RESOURCE_DIR: resourceDirectory,
          HARDEN_LLM_TEST_SOURCE_SHA: sourceSHA,
        },
      }),
      /managed runner supervisor identity/,
    );

    assert.throws(
      () => resolvedCommand(task, {
        root: TEST_ROOT,
        runID: "missing-host-resource-ledger",
        taskDirectory,
        dockerSocketGID,
        environment: {
          HARDEN_LLM_TEST_SUPERVISOR_PID: "1234",
          HARDEN_LLM_TEST_SUPERVISOR_START: "123456789",
        },
      }),
      /managed runner resource directory and source revision/,
    );

    assert.throws(
      () => resolvedCommand(task, {
        root: TEST_ROOT,
        runID: "missing-private-module-token",
        resourceDirectory,
        taskDirectory,
        dockerSocketGID,
        environment: {
          HARDEN_LLM_TEST_RESOURCE_DIR: resourceDirectory,
          HARDEN_LLM_TEST_SOURCE_SHA: sourceSHA,
          HARDEN_LLM_TEST_SUPERVISOR_PID: "1234",
          HARDEN_LLM_TEST_SUPERVISOR_START: "123456789",
        },
      }),
      /container task frontend-compose requires credential PRIVATE_MODULE_TOKEN/,
    );
  });

  test("host resource identity requires Docker socket and host checkout access", async () => {
    const data = await fixture();
    const composeTask = task(data, "frontend-compose", "release", "ok", 50, {
      container: { hostResourceIdentity: true },
    });
    await assert.rejects(runTasks([composeTask], {
      root: data.root,
      resourceClasses: resources(),
      runDirectory: path.join(data.root, "run"),
    }), /hostResourceIdentity requires Docker access and the host checkout mount/);
  });

  test("container Mix builds use their own writable task directory for both mount layouts", () => {
    const root = "/host/harden-llm";
    const taskDirectory = root + "/tmp/test-feedback/run/tasks/browser";
    for (const mountAtHostPath of [false, true]) {
      const command = resolvedCommand({
        id: "browser", command: ["mix", "test"], workingDirectory: "frontend",
        network: "local-only", container: { image: "browser-test", mountAtHostPath },
      }, { root, taskDirectory, runDirectory: root + "/tmp/test-feedback/run", runID: "test" });
      const mount = mountAtHostPath ? root : "/workspace";
      assert.ok(command.args.includes("MIX_BUILD_PATH=" + mount + "/tmp/test-feedback/run/tasks/browser/mix-build"));
      assert.equal(command.args[command.args.indexOf("--user") + 1], `${process.getuid()}:${process.getgid()}`);
      assert.ok(command.args.includes("HOME=/tmp/harden-llm-test-home"));
    }
  });

  test("container socket access uses the host socket group without requiring Compose identity", () => {
    const command = resolvedCommand({
      id: "browser", command: ["mix", "test"], workingDirectory: "frontend",
      container: { image: "browser-test", dockerSocket: true },
    }, {root: TEST_ROOT, taskDirectory: TEST_ROOT + "/tmp/task", runDirectory: TEST_ROOT + "/tmp", dockerSocketGID: 116});
    assert.equal(command.args[command.args.indexOf("--group-add") + 1], "116");
    assert.equal(command.args[command.args.indexOf("--user") + 1], `${process.getuid()}:${process.getgid()}`);
  });

  test("isolates parallel Mix build output in runner-owned task directories", async () => {
    const data = await fixture();
    const firstDirectory = path.join(data.root, "run", "tasks", "frontend-compile");
    const secondDirectory = path.join(data.root, "run", "tasks", "frontend-deterministic");
    const mixTask = task(data, "frontend-compile", "cpu", "ok", 20, {
      command: ["mix", "compile"],
      workingDirectory: "frontend",
    });
    const options = {
      root: data.root,
      runID: "runner-test",
      seed: 104729,
      environment: { MIX_BUILD_PATH: path.join(data.root, "shared-build") },
    };

    const first = resolvedCommand(mixTask, { ...options, taskDirectory: firstDirectory });
    const second = resolvedCommand(
      { ...mixTask, id: "frontend-deterministic", command: ["mix", "test"] },
      { ...options, taskDirectory: secondDirectory },
    );

    assert.equal(first.environment.MIX_BUILD_PATH, path.join(firstDirectory, "mix-build"));
    assert.equal(second.environment.MIX_BUILD_PATH, path.join(secondDirectory, "mix-build"));
    assert.notEqual(first.environment.MIX_BUILD_PATH, second.environment.MIX_BUILD_PATH);
  });

  // TEST-005 — exercise the actual child environment on a credential-free task.
  test("restricts the build credential to tasks that declare private source access", async () => {
    const data = await fixture();
    const result = await runFixture(data, [task(data, "public-test", "cpu", "credential", 20)], {
      environment: { PRIVATE_MODULE_TOKEN: "fixture-private-source-marker" },
    });
    assert.equal(result.accepted, true, JSON.stringify(result.results));
    assert.equal(result.results[0].stdoutPreview, "");
  });

  test("redacts explicitly declared credentials from task output and reports", async () => {
    const data = await fixture();
    const token = "private-module-token-fixture-value";
    const credentialTask = task(data, "credential-output", "cpu", "credential", 20, {
      tier: "T3",
      network: "dependency-cache",
      credentialKeys: ["PRIVATE_MODULE_TOKEN"],
    });
    const result = await runFixture(data, [credentialTask], {
      environment: { PRIVATE_MODULE_TOKEN: token },
    });

    assert.equal(result.accepted, true, JSON.stringify(result.results));
    assert.equal(result.results[0].stdoutPreview, "[redacted]");
    assert.doesNotMatch(JSON.stringify(result), /private-module-token-fixture-value/);
  });

  test("honors dependency ordering and exposes a stable result record", async () => {
    const data = await fixture();
    const first = task(data, "first", "cpu", "ok", 30);
    const second = task(data, "second", "cpu", "ok", 20, { dependsOn: ["first"] });
    const result = await runFixture(data, [first, second]);
    const records = await events(data);

    assert.equal(result.accepted, true, JSON.stringify(result.results));
    assert.deepEqual(result.results.map((item) => item.taskId), ["first", "second"]);
    assert.ok(interval(records, "first").end < interval(records, "second").start);
    assert.equal(result.results.every((item) => item.status === 0), true);
    assert.equal(result.cleanupErrors.length, 0);
  });

  test("enforces resource slots while allowing independent resources to overlap", async () => {
    const data = await fixture();
    const releasePath = path.join(data.root, "release-tasks");
    const tasks = [
      task(data, "cpu-a", "cpu", "wait-for-release", 750, { timeoutMs: 30_000 }),
      task(data, "cpu-b", "cpu", "wait-for-release", 750, { timeoutMs: 30_000 }),
      task(data, "cpu-c", "cpu", "wait-for-release", 750, { timeoutMs: 30_000 }),
      task(data, "service-a", "service", "wait-for-release", 750, { timeoutMs: 30_000 }),
    ];
    const running = runFixture(data, tasks, { environment: { HARDEN_LLM_FAKE_RELEASE: releasePath } });
    let result;
    try {
      await Promise.all([
        waitForEvent(data, "start", "cpu-a", 10_000),
        waitForEvent(data, "start", "cpu-b", 10_000),
        waitForEvent(data, "start", "service-a", 10_000),
      ]);
      const beforeRelease = await events(data);
      assert.equal(beforeRelease.some((record) => record.event === "end"), false, "barrier keeps launched tasks active until overlap is observed");
      const cpuA = interval(beforeRelease, "cpu-a");
      const cpuB = interval(beforeRelease, "cpu-b");
      const service = interval(beforeRelease, "service-a");
      assert.equal(cpuA.end, undefined);
      assert.equal(cpuB.end, undefined);
      assert.equal(service.end, undefined);
      assert.ok(Number.isFinite(cpuA.start) && Number.isFinite(cpuB.start) && Number.isFinite(service.start), "both resource classes reached the barrier");
      await fs.writeFile(releasePath, "release", { mode: 0o600 });
      result = await running;
    } finally {
      await fs.writeFile(releasePath, "release", { mode: 0o600 }).catch(() => {});
      result ??= await running;
    }
    const records = await events(data);
    const cpuIntervals = tasks.filter((item) => item.resourceClass === "cpu").map((item) => interval(records, item.id));
    const maxCpuOverlap = cpuIntervals.reduce((maximum, current, index) => Math.max(maximum, cpuIntervals.filter((other, otherIndex) => otherIndex !== index && other.start < current.end && other.end > current.start).length + 1), 0);
    assert.equal(result.accepted, true, JSON.stringify(result.results));
    assert.ok(maxCpuOverlap <= 2, `cpu overlap was ${maxCpuOverlap}`);
    assert.ok(interval(records, "cpu-a").start < interval(records, "service-a").end);
    assert.ok(interval(records, "service-a").start < interval(records, "cpu-a").end);
  });

  test("keeps exclusive resources isolated from all other work", async () => {
    const data = await fixture();
    const tasks = [
      task(data, "normal", "cpu", "ok", 750),
      task(data, "release", "release", "ok", 750),
      task(data, "release-two", "release", "ok", 300),
    ];
    const result = await runFixture(data, tasks);
    const records = await events(data);
    const normal = interval(records, "normal");
    const release = interval(records, "release");
    const releaseTwo = interval(records, "release-two");
    assert.equal(result.accepted, true);
    assert.ok(release.end <= normal.start || normal.end <= release.start);
    assert.ok(releaseTwo.end <= normal.start || normal.end <= releaseTwo.start);
    assert.ok(release.end <= releaseTwo.start || releaseTwo.end <= release.start);
  });

  test("cancels eligible siblings after the first causal failure", async () => {
    const data = await fixture();
    const failing = task(data, "failing", "cpu", "fail", 40);
    const sibling = task(data, "sibling", "cpu", "ok", 1_500);
    const dependent = task(data, "dependent", "cpu", "ok", 20, { dependsOn: ["failing"] });
    const result = await runFixture(data, [failing, sibling, dependent]);

    const byId = new Map(result.results.map((item) => [item.taskId, item]));
    assert.equal(byId.get("failing").status, 7);
    assert.notEqual(byId.get("sibling").status, 0);
    assert.equal(byId.get("dependent").status, 125);
    assert.match(byId.get("dependent").failureSummary, /cancelled|dependency/i);
    assert.equal(result.cleanupErrors.length, 0);
  });

  test("propagates an external abort through the child process group", async () => {
    const data = await fixture();
    const controller = new AbortController();
    const running = runFixture(data, [task(data, "interruptible", "cpu", "ok", 1_500)], { signal: controller.signal });
    await waitForEvent(data, "start", "interruptible", 10_000);
    controller.abort();
    const result = await running;
    assert.notEqual(result.results[0].status, 0);
    assert.equal(result.cleanupErrors.length, 0);
    await new Promise((resolve) => setTimeout(resolve, 80));
    assert.equal((await events(data)).filter((record) => record.event === "start").length, 1);
  });

  test("terminates a task that exceeds its bounded timeout", async () => {
    const data = await fixture();
    const result = await runFixture(data, [task(data, "timed-out", "cpu", "ok", 1_500, { timeoutMs: 100 })]);
    const timedOut = result.results[0];
    assert.notEqual(timedOut.status, 0);
    assert.equal(timedOut.timedOut, true);
    assert.equal(result.cleanupErrors.length, 0);
  });

  test("bounds captured output and preserves the child exit status", async () => {
    const data = await fixture();
    const result = await runFixture(data, [task(data, "noisy", "cpu", "output-fail", 20)]);
    const noisy = result.results[0];
    assert.equal(noisy.status, 7);
    assert.equal(noisy.stdoutBytes, 20_000);
    assert.ok(noisy.truncatedOutputBytes > 0);
    assert.ok(noisy.failureSummary.length <= 240);
    assert.ok(noisy.failureDetail.length <= 4096);
    assert.equal(result.firstFailure.failureDetail, noisy.failureDetail);
    assert.equal(result.cleanupErrors.length, 0);
  });
});

test("writes a unique private run report by default with task and lifecycle timings", async () => {
  const data = await fixture();
  const git = (...args) => execFileSync("git", ["-C", data.root, ...args], { encoding: "utf8" }).trim();
  git("init", "--quiet");
  const manifestPath = path.join(data.root, "report-manifest.json");
  const manifest = {
    schemaVersion: 1,
    documentId: "TEST-049",
    resourceClasses: { cpu: { slots: 1, exclusive: false } },
    tasks: [{
      id: "report-smoke",
      testIds: ["TEST-049-report-smoke"],
      tier: "T0",
      resourceClass: "cpu",
      command: [process.execPath, "-e", "process.exit(0)"],
      dependsOn: [],
      timeoutMs: 5_000,
      cleanupOwner: "runner",
      network: "forbidden",
      credentialKeys: [],
      requiredFor: ["report-smoke"],
      pathSelectors: [],
    }],
  };
  await fs.writeFile(manifestPath, JSON.stringify(manifest), { mode: 0o600 });
  const originalLog = console.log;
  const logLines = [];
  console.log = (...values) => logLines.push(values.join(" "));
  try {
    const status = await main(["--manifest", manifestPath, "--root", data.root, "--task", "report-smoke"]);
    assert.equal(status, 0, logLines.at(-1));
  } finally {
    console.log = originalLog;
  }
  const summary = JSON.parse(logLines.at(-1));
  assert.equal(typeof summary.output, "string", "the CLI must expose the durable report path when --output is omitted");
  assert.deepEqual(summary.cleanupWarnings, []);
  const reportPath = summary.output;
  const metadata = await fs.stat(reportPath);
  assert.equal(metadata.mode & 0o777, 0o600, "diagnostic report files are private");
  const report = JSON.parse(await fs.readFile(reportPath, "utf8"));
  assert.equal(report.accepted, true);
  assert.equal(report.sourceSHA, null, "a root without a commit has no checkout identity");
  assert.equal(report.sourceClean, null);
  assert.equal(report.results[0].taskId, "report-smoke");
  assert.equal(Number.isFinite(report.results[0].wallTimeMs), true);
  assert.deepEqual(report.cleanupWarnings, []);
  assert.deepEqual(report.results[0].cleanupWarnings, []);
  assert.deepEqual(report.lifecycleTimings, { dockerIdentityMs: null, daemonLockWaitMs: null, staleReceiptRecoveryMs: null });

  await fs.writeFile(path.join(data.root, ".gitignore"), "tmp/\n");
  git("add", ".");
  git("-c", "core.hooksPath=/dev/null", "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid",
    "commit", "--quiet", "--no-gpg-sign", "-m", "fixture source");
  const sourceSHA = git("rev-parse", "HEAD");
  async function runReport(root, name, manifestFile = manifestPath) {
    const output = path.join(data.root, "tmp", name + ".json");
    assert.equal(await main(["--manifest", manifestFile, "--root", root, "--task", "report-smoke", "--output", output]), 0);
    return JSON.parse(await fs.readFile(output, "utf8"));
  }
  const clean = await runReport(data.root, "clean");
  assert.equal(clean.sourceSHA, sourceSHA);
  assert.equal(clean.sourceClean, true);

  const mutationManifest = path.join(data.root, "tmp", "mutation-manifest.json");
  manifest.tasks[0].command = [process.execPath, "-e", "require('node:fs').appendFileSync(process.argv[1], 'changed')", data.eventsPath];
  await fs.writeFile(mutationManifest, JSON.stringify(manifest));
  const changed = await runReport(data.root, "changed", mutationManifest);
  assert.equal(changed.sourceSHA, sourceSHA);
  assert.equal(changed.sourceClean, false);

  const dirty = await runReport(data.root, "dirty");
  assert.equal(dirty.sourceSHA, sourceSHA);
  assert.equal(dirty.sourceClean, false);

  const nested = path.join(data.root, "tmp", "archive");
  await fs.mkdir(nested);
  const archive = await runReport(nested, "archive");
  assert.equal(archive.sourceSHA, null);
  assert.equal(archive.sourceClean, null);
});

test("refuses an oversized diagnostic report without leaving a partial artifact", async () => {
  const data = await fixture();
  const reportPath = path.join(data.root, "oversized.json");
  await assert.rejects(writeRunReport({ diagnostics: "x".repeat(2 * 1024 * 1024) }, reportPath), /exceeds the 2097152-byte limit/);
  await assert.rejects(fs.stat(reportPath), { code: "ENOENT" });
});

test("TEST-049 fast Go suites share one build and can run independently", async () => {
  const manifest = JSON.parse(await fs.readFile(path.join(TEST_ROOT, "test/test-tiers.json"), "utf8"));
  const data = await fixture();
  const suites = ["go-parity", "go-api", "go-observability"];
  const fast = selectTasks(manifest, "fast");
  for (const id of [...suites, "go-unit"]) {
    assert.deepEqual(selectTasks(manifest, id).map((entry) => entry.id), ["go-build", id], `focused ${id}`);
  }
  const tasks = [...suites, "go-unit", "go-build"].map((id) => {
    const selected = fast.find((entry) => entry.id === id);
    assert.ok(selected, `fast gate must execute ${id}`);
    return task(data, id, "cpu", "ok", 20, { dependsOn: selected.dependsOn, runAfter: selected.runAfter });
  });
  const result = await runFixture(data, tasks);
  assert.ok(result.accepted, JSON.stringify(result.firstFailure));
  const records = await events(data);
  assert.ok(interval(records, "go-build").end < interval(records, "go-unit").start, "go-build");
  for (const id of suites) {
    assert.ok(interval(records, "go-unit").end < interval(records, id).start, id);
  }
});

test("TEST-049 fast Go suites reject invalid scheduling edges", async () => {
  const manifest = JSON.parse(await fs.readFile(path.join(TEST_ROOT, "test/test-tiers.json"), "utf8"));
  const task = manifest.tasks.find((entry) => entry.id === "go-unit");
  task.runAfter = "go-api";
  assert.throws(() => validateManifest(manifest), /runAfter.*array/);
  task.runAfter = ["unknown-suite"];
  assert.throws(() => validateManifest(manifest), /unknown-suite/);
  task.runAfter = ["go-api"];
  assert.throws(() => validateManifest(manifest), /cycle/);
});

test("TEST-049 fast runner contracts follow the selected frontend builds", async (t) => {
  const manifest = JSON.parse(await fs.readFile(path.join(TEST_ROOT, "test/test-tiers.json"), "utf8"));
  const fast = selectTasks(manifest, "fast");
  const contracts = fast.find((entry) => entry.id === "runner-contracts");
  const focused = selectTasks(manifest, contracts.id);
  for (const buildID of ["frontend-ui-package", "frontend-deterministic"]) {
    await t.test(buildID, async () => {
      assert.ok(!focused.some((entry) => entry.id === buildID));
      const data = await fixture();
      const tasks = [contracts.id, "go-unit", "go-build", buildID].map((id) => {
        const selected = fast.find((entry) => entry.id === id);
        return task(data, id, "cpu", "ok", 20, { dependsOn: selected.dependsOn, runAfter: selected.runAfter });
      });
      // After go-unit releases the slot, only the selected build can hold back the first-listed contracts.
      const result = await runFixture(data, tasks, { candidateSlots: 1 });
      assert.ok(result.accepted, JSON.stringify(result.firstFailure));
      const records = await events(data);
      assert.ok(interval(records, buildID).end < interval(records, contracts.id).start, buildID);
    });
  }
});

test("browser-free frontend tasks use process-owned HTTP ports", async () => {
  const manifest = JSON.parse(await fs.readFile(path.join(TEST_ROOT, "test/test-tiers.json"), "utf8"));
  for (const id of ["frontend-deterministic", "frontend-async", "frontend-pagination-asset-check"]) {
    const task = manifest.tasks.find((entry) => entry.id === id);
    assert.ok(task, `missing ${id}`);
    assert.equal(task.environment?.PORT, "0", `${id} must not reserve a global fixed HTTP port`);
  }
});


test("endurance resource measurements isolate process-wide counters", async () => {
  const manifest = JSON.parse(await fs.readFile(path.join(TEST_ROOT, "test/test-tiers.json"), "utf8"));
  const task = manifest.tasks.find(({id}) => id === "go-temporal-endurance");
  assert.ok(task.command.includes("-parallel=1"), "process-wide heap/goroutine measurements require one profile at a time");
  assert.ok(task.testIds.includes("TEST-520"));
});
