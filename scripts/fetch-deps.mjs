// Installs the generator's npm dependencies without npm: each pinned tarball
// in gen/deps.lock.json is downloaded, checked against its integrity, and
// unpacked into gen/node_modules/<name>.
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

const root = join(dirname(new URL(import.meta.url).pathname), "..");
const lock = JSON.parse(readFileSync(join(root, "gen/deps.lock.json"), "utf8"));

for (const [name, { version, tarball, integrity }] of Object.entries(lock)) {
  const target = join(root, "gen/node_modules", name);
  const stamp = join(target, ".scriptgo-integrity");
  if (existsSync(stamp) && readFileSync(stamp, "utf8") === integrity) continue;
  const response = await fetch(tarball);
  if (!response.ok) throw new Error(`${name}@${version}: HTTP ${response.status}`);
  const bytes = Buffer.from(await response.arrayBuffer());
  const [algorithm, expected] = integrity.split("-", 2);
  const actual = createHash(algorithm).update(bytes).digest("base64");
  if (actual !== expected) throw new Error(`${name}@${version}: integrity mismatch`);
  const scratch = mkdtempSync(join(tmpdir(), "scriptgo-deps-"));
  try {
    const archive = join(scratch, "package.tgz");
    writeFileSync(archive, bytes);
    rmSync(target, { recursive: true, force: true });
    mkdirSync(target, { recursive: true });
    execFileSync("tar", ["-xzf", archive, "-C", target, "--strip-components=1"]);
    writeFileSync(stamp, integrity);
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
  console.log(`installed ${name}@${version}`);
}
