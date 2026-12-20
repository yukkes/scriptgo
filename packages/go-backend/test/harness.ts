import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { afterAll, expect } from "vitest";

const root = fileURLToPath(new URL("../../../", import.meta.url));
const runtime = join(root, "packages", "go-runtime");

export function makeHarness() {
  const dir = mkdtempSync(join(tmpdir(), "scriptgo-fib-"));
  const cli = (...args: string[]) =>
    spawnSync(process.execPath, ["--import", "tsx", "packages/cli/src/main.ts", ...args], {
      cwd: root,
      encoding: "utf8",
      timeout: 60_000,
    });

  afterAll(() => rmSync(dir, { recursive: true, force: true }));

  function put(name: string, content: string): string {
    const path = join(dir, name);
    writeFileSync(path, content);
    return path;
  }

  function runGo(source: string, entry: string, stem: string, expectedExit = 0): string {
    put(
      "go.mod",
      `module scriptgo-fib-test\n\ngo 1.24\n\nrequire github.com/yukkes/scriptgo/packages/go-runtime v0.0.0\n\nreplace github.com/yukkes/scriptgo/packages/go-runtime => ${JSON.stringify(runtime)}\n`,
    );
    const binary = join(dir, stem + (process.platform === "win32" ? ".exe" : ""));
    const result = spawnSync("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", binary, source], {
      cwd: dir,
      encoding: "utf8",
      timeout: 90_000,
      env: {
        ...process.env,
        CGO_ENABLED: "0",
        GOWORK: "off",
        GOTOOLCHAIN: "local",
        GOPROXY: "off",
      },
    });
    expect([result.error, result.status, result.stderr]).toEqual([undefined, 0, ""]);
    const native = spawnSync(binary, [], { cwd: dir, encoding: "utf8", timeout: 15_000 });
    const oracle = spawnSync(process.execPath, [entry], {
      cwd: dir,
      encoding: "utf8",
      timeout: 15_000,
    });
    expect([native.error, native.status]).toEqual([undefined, expectedExit]);
    expect([oracle.error, oracle.status]).toEqual([undefined, expectedExit]);
    expect(native.stdout).toBe(oracle.stdout);
    // The upstream ordinary differential harness does not compare the
    // launcher-specific uncaught stack decoration for nonzero exits.
    if (expectedExit === 0) {
      expect(native.stderr).toBe("");
      expect(native.stderr).toBe(oracle.stderr);
    }
    return native.stdout;
  }

  return { root, dir, cli, put, runGo };
}
