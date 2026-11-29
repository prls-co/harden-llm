// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-460
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { test } from "node:test";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { focusedGoCases, runFocusedGoCase, verifyGoPasses, verifyInteractions, verifyCaseCoverage } from "../test-coverage.mjs";

test("the fast gate validates the canonical catalog and executes its focused Go cases", t => {
  const validator = fileURLToPath(new URL("../verify-test-tiers.mjs", import.meta.url));
  t.diagnostic(execFileSync(process.execPath, [validator], { encoding: "utf8" }).trim());
});

test("retry fixture retains every declared pair and required triple", () => {
  const model = JSON.parse(readFileSync(new URL("../../fixtures/parity/source/combinatorial/retry-decision-matrix.json", import.meta.url)));
  assert.equal(verifyInteractions(model).admissibleAssignments, 36);
  assert.throws(() => verifyInteractions({ ...model, rows: model.rows.slice(1) }), /missing interaction/);
});

test("coverage uses feasible domain tuples and permanent regression IDs", () => {
  const model = { modelId: "small", strength: 2, parameters: { source: ["explicit", "inherited"], effort: ["none", "high"] }, constraints: [{ source: "inherited", effort: "high" }], requiredRows: ["incident"], rows: [{ id: "incident", source: "explicit", effort: "high" }, { id: "b", source: "explicit", effort: "none" }, { id: "c", source: "inherited", effort: "none" }] };
  assert.equal(verifyInteractions(model).admissibleAssignments, 3);
  assert.throws(() => verifyInteractions({ ...model, rows: model.rows.filter(r => r.id !== "incident") }), /missing regression/);
  assert.throws(() => verifyInteractions({ ...model, rows: [...model.rows, model.rows[0]] }), /duplicate/);
  assert.throws(() => verifyInteractions({ ...model, constraints: [{ missing: true }] }), /invalid constraint/);
  assert.throws(() => verifyInteractions({ ...model, rows: [...model.rows, { id: "bad", source: "inherited", effort: "high" }] }), /invalid row/);
});

function registration() {
  return { schemaVersion: 1, documentId: "fixture", resourceClasses: { cpu: { slots: 1 } }, tasks: [{ id: "cases", testIds: ["TEST-460", "WEB-TEST-128"], tier: "T1", resourceClass: "cpu", command: ["mix", "test"], workingDirectory: "frontend", dependsOn: [], timeoutMs: 1000, cleanupOwner: "runner", network: "forbidden", credentialKeys: [], requiredFor: ["fast"], pathSelectors: [] }] };
}
const spec = "### TEST-460: fixture\n- Coverage gate: `fast`.\n- Frontend cases: WEB-TEST-128.\n- Location: `frontend/test/case_test.exs`.\n";
const files = new Map([["frontend/test/case_test.exs", '# TEST-460 WEB-TEST-128\ntest "actual" do\nassert result\nend']]);
test("case closure rejects lost registration, gate and executable consumer", () => {
  assert.equal(verifyCaseCoverage(registration(), spec, "WEB-TEST-128", files), 2);
  const missing = registration(); missing.tasks[0].testIds = ["WEB-TEST-128"];
  assert.throws(() => verifyCaseCoverage(missing, spec, "WEB-TEST-128", files), /registration/);
  const excluded = registration(); excluded.tasks.push({ ...excluded.tasks[0], id: "control", testIds: ["TEST-050"] }); excluded.tasks[0].requiredFor = [];
  assert.throws(() => verifyCaseCoverage(excluded, spec, "WEB-TEST-128", files), /excluded/);
  assert.throws(() => verifyCaseCoverage(registration(), spec, "WEB-TEST-128", new Map()), /consumer/);
  assert.throws(() => verifyCaseCoverage(registration(), spec, "WEB-TEST-128", new Map([["frontend/test/case_test.exs", "# TEST-460 WEB-TEST-128\n"]])), /consumer/);
  const excludedModule = new Map(files);
  excludedModule.set("frontend/test/test_helper.exs", "ExUnit.start(exclude: [:database])");
  excludedModule.set("frontend/test/case_test.exs", '@moduletag :database\n' + files.get("frontend/test/case_test.exs"));
  assert.throws(() => verifyCaseCoverage(registration(), spec, "WEB-TEST-128", excludedModule), /consumer/);
  assert.throws(() => verifyCaseCoverage(registration(), spec.replace("`fast`", "`manual`"), "WEB-TEST-128", files), /automatically registered/);
});

test("named Go evidence requires a passing event for each exact test in its package", () => {
  const witness = { id: "TEST-244", names: ["TestRepair", "TestRepair/stored_generation_model"] };
  const pkg = "example.org/runtime";
  const event = (Action, Test, Package = pkg) => JSON.stringify({ Action, Package, Test });
  const parent = event("pass", "TestRepair");
  const leaf = event("pass", witness.names[1]);
  const check = (...events) => verifyGoPasses(witness, pkg, events.join("\n"));
  assert.doesNotThrow(() => check(parent, leaf, event("pass")));
  assert.throws(() => check(event("pass")), /TEST-244.*TestRepair/);
  assert.throws(() => check(parent, event("pass", "TestRepair/unrelated")), /stored_generation_model/);
  assert.throws(() => check(parent, event("skip", witness.names[1])), /stored_generation_model/);
  assert.throws(() => check(parent, event("pass", witness.names[1], "example.org/sibling")), /stored_generation_model/);
});

test("focused commands and required names come from the catalog", () => {
  const spec = "#### Focused Go cases\n\n| TEST-244 | `go test ./internal/runtime -run '^TestRepair$' -count=1` | `TestRepair`, `TestRepair/exact` |\n";
  assert.deepEqual(focusedGoCases(spec, ["TEST-244"]), [{
    id: "TEST-244", directory: "./internal/runtime", pattern: "^TestRepair$", names: ["TestRepair", "TestRepair/exact"],
  }]);
  assert.throws(() => focusedGoCases(spec, ["TEST-403"]), /TEST-403/);
  assert.throws(() => focusedGoCases(spec.replace("-count=1", "-short"), ["TEST-244"]), /TEST-244/);
  assert.throws(() => focusedGoCases(spec.replace("`TestRepair/exact`", "anything"), ["TEST-244"]), /TEST-244/);
});

test("successful Go commands with zero, unrelated or skipped tests cannot satisfy a focused case", t => {
  const root = mkdtempSync(path.join(tmpdir(), "hllm-focused-case-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  mkdirSync(path.join(root, "cases"));
  writeFileSync(path.join(root, "go.mod"), "module example.org/contract\n\ngo 1.21\n");
  writeFileSync(path.join(root, "cases", "fixture_test.go"), `package cases
import "testing"
func TestGroup(t *testing.T) {
    t.Run("sibling", func(t *testing.T) {})
    t.Run("required", func(t *testing.T) { t.Skip("unavailable") })
}
`);
  const run = (pattern, names) => runFocusedGoCase(root, "example.org/contract", { id: "TEST-403", directory: "./cases", pattern, names });
  assert.throws(() => run("^TestAbsent$", ["TestAbsent"]), /missing Go pass.*TestAbsent/);
  assert.throws(() => run("^TestGroup$/^sibling$", ["TestGroup/required"]), /missing Go pass.*TestGroup\/required/);
  assert.throws(() => run("^TestGroup$/^required$", ["TestGroup/required"]), /missing Go pass.*TestGroup\/required/);
});

test("parity registration only owns default-tag tests selected by the Make recipe", () => {
  const manifest = registration();
  manifest.tasks[0].command = ["make", "test-parity"];
  manifest.tasks[0].testIds = ["TEST-600"];
  const spec = "### TEST-600: fixture\n- Coverage gate: `fast`.\n- Location: `api/contract_test.go`.\n";
  const source = "// TEST-600\nfunc TestOrdinaryOptionContract(t *testing.T) {}";
  const check = (text, pattern) => verifyCaseCoverage(manifest, spec, "", new Map([["api/contract_test.go", text]]), pattern);
  assert.equal(check(source, /Contract/), 1);
  assert.throws(() => check(source, /Unrelated/), /consumer/);
  assert.throws(() => check("//go:build integration\n" + source, /Contract/), /consumer/);
});
