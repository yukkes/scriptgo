// Test-only CLI adapter. Upstream Dual-Run invokes "build <absolute entry>"
// and expects the executable path on the last stdout line.
import { spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { isAbsolute, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../../../", import.meta.url));
const [command, entry] = process.argv.slice(2);
const scratch = process.env["SCRIPTGO_DUAL_RUN_SCRATCH"];
if (
  process.argv.length !== 4 ||
  command !== "build" ||
  !entry ||
  !isAbsolute(entry) ||
  !scratch ||
  !isAbsolute(scratch)
) {
  process.stderr.write(
    "ScriptGo Dual-Run adapter requires build <absolute entry> and a scratch directory\n",
  );
  process.exitCode = 2;
} else {
  const folder = mkdtempSync(join(scratch, "dual-run-"));
  const source = join(folder, "main.go");
  const binary = join(folder, process.platform === "win32" ? "program.exe" : "program");
  const runtime = join(root, "packages", "go-runtime");
  const tool = (bin, args, cwd, env = process.env) => {
    const result = spawnSync(bin, args, {
      cwd,
      env,
      encoding: "utf8",
      timeout: 60_000,
      maxBuffer: 8 * 1024 * 1024,
    });
    if (result.error === undefined && result.status === 0) return true;
    process.stderr.write(result.stderr ?? "");
    if (result.error !== undefined) process.stderr.write(String(result.error) + "\n");
    process.exitCode = result.status || 1;
    return false;
  };

  if (
    tool(
      process.execPath,
      ["--import", "tsx", "packages/cli/src/main.ts", "build", entry, "--emit=go", "-o", source],
      root,
    )
  ) {
    writeFileSync(
      join(folder, "go.mod"),
      `module scriptgo-dual-run\n\ngo 1.24\n\nrequire github.com/yukkes/scriptgo/packages/go-runtime v0.0.0\n\nreplace github.com/yukkes/scriptgo/packages/go-runtime => ${JSON.stringify(runtime)}\n`,
    );
    if (
      tool("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", binary, source], folder, {
        ...process.env,
        GOTOOLCHAIN: "local",
        GOWORK: "off",
        CGO_ENABLED: "0",
        GOPROXY: "off",
      })
    )
      process.stdout.write(binary + "\n");
  }
}
