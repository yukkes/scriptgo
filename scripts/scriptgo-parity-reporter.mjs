// Optional Vitest reporter: record original test identities and outcomes
// even when a shard is interrupted before Vitest's end-of-run JSON report.
// A run-end record and the shell's exit status are necessary to close a
// slice; this file never turns a partial process into a pass.
import { appendFileSync, writeFileSync } from "node:fs";
import { isAbsolute, relative } from "node:path";

const message = (error) => String(error?.message ?? error);
export default class ScriptGoParityReporter {
  #path;
  #root;
  #started = false;
  #observed = new Set();
  constructor({ output = process.env.SCRIPTGO_PARITY_RAW, root = process.cwd() } = {}) {
    if (!output || !isAbsolute(output))
      throw new Error("SCRIPTGO_PARITY_RAW must be a new absolute output path");
    this.#path = output;
    this.#root = root;
  }
  #write(value) {
    appendFileSync(this.#path, JSON.stringify(value) + "\n");
  }
  #module(testModule) {
    const result = relative(this.#root, testModule.moduleId).replaceAll("\\", "/");
    if (result.startsWith("../") || isAbsolute(result))
      throw new Error("test module is not in the recorded worktree: " + result);
    return result;
  }
  #case(testCase) {
    return {
      project: testCase.project.name,
      file: this.#module(testCase.module),
      name: testCase.name,
      fullName: testCase.fullName,
    };
  }
  onTestRunStart() {
    if (this.#started) throw new Error("run the parity reporter without Vitest watch mode");
    writeFileSync(
      this.#path,
      JSON.stringify({
        event: "run-start",
        schema: "scriptgo-parity-raw/v1",
        node: process.version,
        platform: process.platform,
        arch: process.arch,
        selector: {
          backend: process.env.SCRIPTGO_DIFFERENTIAL_BACKEND ?? "llvm",
          sanitize: process.env.SCRIPTC_SAN ?? null,
          shard: process.env.SCRIPTC_TEST_SHARD ?? null,
          target: process.env.SCRIPTC_TARGET ?? null,
          optimization: process.env.SCRIPTC_TEST_OPTIMIZATION ?? null,
        },
      }) + "\n",
      { mode: 0o600, flag: "wx" },
    );
    this.#started = true;
  }
  onTestModuleCollected(testModule) {
    for (const testCase of testModule.children.allTests()) {
      this.#write({ event: "collected", ...this.#case(testCase), state: testCase.result().state });
    }
  }
  onTestCaseReady(testCase) {
    this.#observed.add(testCase.id);
  }
  onTestCaseResult(testCase) {
    const result = testCase.result();
    this.#write({
      event: "result",
      ...this.#case(testCase),
      state: result.state,
      readyObserved: this.#observed.has(testCase.id),
      note: result.note,
      errors: result.errors?.map(message),
    });
  }
  onTestRunEnd(testModules, unhandledErrors, reason) {
    const moduleErrors = [];
    for (const mod of testModules) {
      const file = this.#module(mod);
      for (const error of mod.errors()) moduleErrors.push({ file, message: message(error) });
      for (const suite of mod.children.allSuites()) {
        for (const error of suite.errors()) {
          moduleErrors.push({ file, suite: suite.fullName, message: message(error) });
        }
      }
    }
    this.#write({
      event: "run-end",
      reason,
      moduleErrors,
      unhandledErrors: unhandledErrors.map(message),
    });
  }
}
