/// <reference path="./node.d.ts" />
import { PassThrough, Readable } from "node:stream";
import { createInterface } from "node:readline/promises";
import * as path from "node:path";
import * as os from "node:os";
import * as url from "node:url";
import { EventEmitter } from "node:events";
import * as util from "node:util";
import * as fs from "node:fs";
import * as fsp from "node:fs/promises";
import * as crypto from "node:crypto";
import * as zlib from "node:zlib";
import { Buffer } from "node:buffer";
import * as cp from "node:child_process";
import { createRequire, Module } from "node:module";
import { GCProfiler, getHeapStatistics, setFlagsFromString } from "node:v8";
import { runInNewContext } from "node:vm";

// ---- node:path ----
console.log("path.join:", path.join("a", "b", "../c/file.ts"));
console.log("path.dirname:", path.dirname("/a/b/c.ts"));
console.log("path.basename:", path.basename("/a/b/c.ts"), path.basename("/a/b/c.ts", ".ts"));
console.log("path.extname:", path.extname("/a/b/c.ts"), path.extname(".env"));
console.log("path.relative:", path.relative("/a/b/c", "/a/d/e"));
console.log("path.isAbsolute:", path.isAbsolute("/a"), path.isAbsolute("a/b"));
const parsed = path.parse("/usr/local/bin/app.ts");
console.log("path.parse:", parsed.root, parsed.dir, parsed.base, parsed.ext, parsed.name);

// ---- node:os ----
console.log("os.platform/arch:", os.platform(), os.arch(), os.homedir().length > 0, os.tmpdir().length > 0, os.cpus().length > 0);

// ---- node:url ----
const u = new url.URL("/v1/chat?model=claude#top", "https://api.example.com:8443");
console.log("url:", u.protocol, u.hostname, u.port, u.pathname, u.search, u.hash, u.origin);
const fileUrl = url.pathToFileURL("/tmp/demo/file.txt");
console.log("fileURL:", fileUrl.href, url.fileURLToPath(fileUrl));

// ---- node:events ----
const ee = new EventEmitter();
const log: string[] = [];
ee.on("msg", (a: string, b: number) => {
	log.push(`${a}:${b}`);
});
ee.once("msg", (a: string) => {
	log.push(`once:${a}`);
});
console.log("listeners before:", ee.listenerCount("msg"));
ee.emit("msg", "hi", 1);
ee.emit("msg", "yo", 2);
console.log("events:", log.join(","), "after:", ee.listenerCount("msg"));

// ---- node:util ----
console.log("stripVT:", util.stripVTControlCharacters("\x1b[31mhello\x1b[0m world"));
console.log("format:", util.format("count=%d name=%s", 42, "pi"));

// ---- node:crypto ----
const sha = crypto.createHash("sha256").update("scriptgo").digest("hex");
console.log("sha256:", sha);
const hmac = crypto.createHmac("sha256", "secret").update("payload").digest("hex");
console.log("hmac:", hmac);
const uuid = crypto.randomUUID();
console.log("uuid len/dashes:", uuid.length, uuid.split("-").length);
const rb = crypto.randomBytes(8);
console.log("randomBytes len:", rb.length);
console.log("timingSafeEqual:", crypto.timingSafeEqual(Buffer.from("abcd"), Buffer.from("abcd")), crypto.timingSafeEqual(Buffer.from("abcd"), Buffer.from("abce")));

// ---- node:zlib & node:buffer ----
const src = "hello scriptgo ".repeat(10);
const gz = zlib.gzipSync(src);
const ungz = zlib.gunzipSync(gz);
console.log("gzip roundtrip:", new TextDecoder().decode(ungz) === src, gz.length < src.length);
const def = zlib.deflateSync(src);
const inf = zlib.inflateSync(def);
console.log("deflate roundtrip:", new TextDecoder().decode(inf) === src);
console.log("buffer:", Buffer.byteLength("日本語"), Buffer.isBuffer(Buffer.from("x")));
const zst = zlib.zstdCompressSync(src, { params: { [zlib.constants.ZSTD_c_compressionLevel]: 3 } });
console.log("zstd roundtrip:", new TextDecoder().decode(zlib.zstdDecompressSync(zst)) === src);
console.log("zstd empty:", zlib.zstdDecompressSync(zlib.zstdCompressSync("")).length);
const json = JSON.stringify(Array.from({ length: 500 }, (_, i) => ({ role: "user", content: `message ${i % 7}`, id: i })));
const zj = zlib.zstdCompressSync(json);
console.log("zstd shrinks:", zj.length < json.length / 4, new TextDecoder().decode(zlib.zstdDecompressSync(zj)) === json);
const zc = zlib.zstdCompressSync(json, { params: { [zlib.constants.ZSTD_c_checksumFlag]: 1, [zlib.constants.ZSTD_c_compressionLevel]: 19 } });
console.log("zstd level 19 + checksum:", zc.length < json.length / 4, new TextDecoder().decode(zlib.zstdDecompressSync(zc)) === json);
// process.getBuiltinModule finds a linked built-in, and no other.
const builtinZlib = process.getBuiltinModule("node:zlib") as typeof zlib | undefined;
console.log("getBuiltinModule:", typeof builtinZlib?.zstdCompressSync, builtinZlib?.constants.ZSTD_c_compressionLevel, process.getBuiltinModule("node:no-such-module"), typeof process.versions.node);

// ---- ReadableStream: reader.cancel(reason) reaches the source's cancel ----
async function testStreamCancel(): Promise<void> {
	let cancelReason: unknown = "not cancelled";
	const stream = new ReadableStream<Uint8Array>({
		start(controller) {
			controller.enqueue(new TextEncoder().encode("first"));
		},
		cancel(reason) {
			cancelReason = reason;
		},
	});
	const reader = stream.getReader();
	console.log("stream first:", new TextDecoder().decode((await reader.read()).value));
	const pending = reader.read();
	await reader.cancel("stop");
	console.log("stream cancel:", cancelReason, (await pending).done);
}

// ---- node:child_process ----
const out = cp.execFileSync("echo", ["hello", "child"], { encoding: "utf8" });
console.log("execFileSync:", out.trim());
const sr = cp.spawnSync("printf", ["%s-%s", "pi", "go"], { encoding: "utf8" });
console.log("spawnSync:", sr.status, sr.stdout, sr.stderr);

// ---- node:fs & node:fs/promises ----
async function testFS(): Promise<void> {
	const dir = path.join(os.tmpdir(), "scriptgo-nodeapi-" + crypto.randomUUID());
	fs.mkdirSync(path.join(dir, "sub"), { recursive: true });
	try {
		const f1 = path.join(dir, "hello.txt");
		fs.writeFileSync(f1, "alpha");
		fs.appendFileSync(f1, "-beta");
		console.log("fs.exists:", fs.existsSync(f1));
		console.log("fs.read:", fs.readFileSync(f1, "utf8"));
		const st = fs.statSync(f1);
		console.log("fs.stat:", st.isFile(), st.isDirectory(), st.size);

		const f2 = path.join(dir, "async.txt");
		await fsp.writeFile(f2, "gamma");
		const content = await fsp.readFile(f2, "utf8");
		const st2 = await fsp.stat(f2);
		const entries = await fsp.readdir(dir);
		console.log("fsp:", content, st2.size, entries.join(","));
	} finally {
		fs.rmSync(dir, { recursive: true, force: true });
	}
	console.log("cleaned:", !fs.existsSync(dir));
}

await testFS();
await testStreamCancel();

// readline/promises over a stream: an answer, an answer just before EOF,
// and a question cancelled through its signal.
async function testReadline() {
	const input = new PassThrough();
	const rl = createInterface({ input });
	rl.on("close", () => console.log("rl: close"));
	const answer = rl.question("", { signal: new AbortController().signal });
	input.write("example.com\n");
	console.log("rl: answer", await answer);
	rl.close();

	const input2 = new PassThrough();
	const rl2 = createInterface({ input: input2 });
	rl2.on("close", () => console.log("rl2: close"));
	const last = rl2.question("");
	input2.end("last\n");
	console.log("rl2: answer", await last);

	const rl3 = createInterface({ input: new PassThrough() });
	const ctl = new AbortController();
	const cancelled = rl3.question("", { signal: ctl.signal });
	ctl.abort();
	try {
		await cancelled;
	} catch (error) {
		console.log("rl3:", (error as Error).name, (error as Error).message);
	}
	rl3.close();
}

await testReadline();


// 64-bit integers as bigints.
const wide64 = Buffer.allocUnsafe(16);
console.log(wide64.writeBigUInt64LE(0xfedcba9876543210n, 0), wide64.writeBigInt64BE(-2n, 8));
console.log(wide64.toString("hex"), wide64.readBigUInt64LE(0), wide64.readBigInt64BE(8), wide64.readBigUInt64BE(8), wide64.readBigInt64LE(0));

// A subclass of EventEmitter without a constructor of its own.
class FakeProcess extends EventEmitter {
	code = 0;
	kill(): boolean {
		this.emit("close", null, "SIGTERM");
		return true;
	}
}
const fake = new FakeProcess();
fake.on("close", (code: unknown, signal: unknown) => console.log("close", code, signal));
console.log(fake.kill(), fake.code);

// fs.promises is node:fs/promises.
{
	const dir = await fs.promises.mkdtemp(path.join(os.tmpdir(), "nodeapi-"));
	await fs.promises.writeFile(path.join(dir, "a.txt"), "via fs.promises");
	console.log(await fs.promises.readFile(path.join(dir, "a.txt"), "utf8"), path.basename(dir).startsWith("nodeapi-"));
	await fs.promises.rm(dir, { recursive: true, force: true });
}

// A digest as a Buffer, sliced and encoded.
const digestId = crypto.createHash("sha256").update("scriptgo").digest().subarray(0, 9).toString("base64url");
console.log(digestId, crypto.createHash("sha256").update("a").digest().equals(crypto.createHash("sha256").update("a").digest()));

// fs.globSync: ./ dropped, trailing / for directories, no dot entries
// for * and **, ** through directories but not symbolic links.
{
	const root = fs.mkdtempSync(path.join(os.tmpdir(), "glob-"));
	for (const d of ["ef/nested", "eg/group", "pl/local/skills", "src/deep"]) fs.mkdirSync(path.join(root, d), { recursive: true });
	for (const f of ["ef/z.ts", "ef/a.ts", "ef/.ignored.ts", "ef/nested/.hidden.ts", "ef/nested/b.ts", "eg/group/index.ts", "src/deep/x.ts"]) fs.writeFileSync(path.join(root, f), "");
	fs.symlinkSync("../src", path.join(root, "pl/linked"));
	const patterns = ["./ef/*.ts", "ef/*.ts", "./ef/**/.ignored.ts", "./eg/*/", "./pl/*/skills", "ef/**", "./ef/nested/.hidden.ts", "pl/*", "pl/**/*.ts", "ef/{a,z}.ts", "ef/?.ts", "nothing/*", "ef/**/*.ts"];
	for (const p of patterns) console.log(p, JSON.stringify(fs.globSync(p, { cwd: root }).sort()));
	console.log(JSON.stringify(fs.globSync(path.join(root, "ef/*.ts")).map((p) => path.relative(root, p)).sort()));
	fs.rmSync(root, { recursive: true, force: true });
}

// os.homedir() and os.tmpdir() follow process.env as it is now.
{
	const savedHome = process.env.HOME;
	const savedTmp = process.env.TMPDIR;
	process.env.HOME = "/tmp/fake-home";
	process.env.TMPDIR = "/tmp/fake-tmp/";
	console.log(os.homedir(), os.tmpdir());
	if (savedHome === undefined) delete process.env.HOME;
	else process.env.HOME = savedHome;
	if (savedTmp === undefined) delete process.env.TMPDIR;
	else process.env.TMPDIR = savedTmp;
	console.log(os.homedir() === savedHome || savedHome === undefined, os.tmpdir() === (savedTmp ?? "/tmp").replace(/\/$/, ""));
}

// "exit" comes when the child ends, "close" once its pipes end: a
// background process holding stdout delays only "close".
await new Promise<void>((resolve) => {
	const started = Date.now();
	const child = cp.spawn("sh", ["-c", "sleep 2 & echo started"], { stdio: ["ignore", "pipe", "ignore"] });
	let out = "";
	child.stdout.on("data", (chunk) => (out += chunk.toString()));
	child.once("exit", (code) => {
		console.log("exit", code, out.trim(), Date.now() - started < 1500);
		child.stdout.destroy();
		resolve();
	});
});

// I/O completes while a chain of setTimeout(0) keeps the timers busy.
await (async () => {
	const dir = fs.mkdtempSync(path.join(os.tmpdir(), "io-"));
	const file = path.join(dir, "f.txt");
	fs.writeFileSync(file, "data");
	let read = "";
	fs.promises.readFile(file, "utf8").then((s) => (read = s));
	let spins = 0;
	while (read === "" && spins < 100000) {
		await new Promise((r) => setTimeout(r, 0));
		spins++;
	}
	console.log("read", read, spins < 100000);
	fs.rmSync(dir, { recursive: true, force: true });
})();

// Readable.from emits chunks as a Readable stream; PassThrough.read pops buffered output;
// readline.close detaches its input listeners and pauses the stream.
await (async () => {
	const chunks: string[] = [];
	const r = Readable.from(["line1\n", "line2\n"]);
	await new Promise<void>((resolve) => {
		r.on("data", (c: any) => chunks.push(String(c)));
		r.on("end", resolve);
	});
	const out = new PassThrough();
	out.write("prompt> ");
	const got = out.read()?.toString();
	const inp = new PassThrough();
	const rl = createInterface({ input: inp, output: out });
	rl.close();
	console.log("stream-rl", chunks.join(""), got, inp.listenerCount("data"), inp.isPaused());
})();

// node:module require.cache + Module, process.stdin.on replacement, and node:v8 + node:vm gc.
{
	const req = createRequire(import.meta.url);
	const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "modcache-"));
	const fakePath = path.join(tmpDir, "fake.cjs");
	fs.writeFileSync(fakePath, "module.exports = { answer: 0 };");
	const mod = new Module(fakePath);
	mod.exports = { answer: 42 };
	req.cache[fakePath] = mod;
	const loaded = req(fakePath) as { answer: number };
	delete req.cache[fakePath];
	fs.rmSync(tmpDir, { recursive: true, force: true });
	console.log("module-cache", loaded.answer, req.cache[fakePath] === undefined);

	const prevOn = process.stdin.on;
	let intercepted = "";
	process.stdin.on = ((ev: string) => {
		intercepted = ev;
		return process.stdin;
	}) as typeof process.stdin.on;
	process.stdin.on("data", () => {});
	process.stdin.on = prevOn;
	console.log("stdin-on", intercepted);

	setFlagsFromString("--expose-gc");
	const gc = runInNewContext("gc") as () => void;
	gc();
	const profiler = new GCProfiler();
	profiler.start();
	const used = getHeapStatistics().used_heap_size;
	const profile = profiler.stop();
	console.log("v8-gc", used > 0, Array.isArray(profile.statistics));
}

// readline delivers all lines from child.stdout before child "close" fires;
// child_process.spawn emits "spawn"; PassThrough.write invokes its callback.
await (async () => {
	const spawned: boolean[] = [];
	const lineCount = await new Promise<number>((resolve, reject) => {
		const child = cp.spawn("sh", ["-c", 'i=0; while [ $i -lt 300 ]; do printf "%03d%0197d\\n" $i 0; i=$((i+1)); done'], {
			stdio: ["ignore", "pipe", "pipe"],
		});
		child.on("spawn", () => spawned.push(true));
		const rl = createInterface({ input: child.stdout });
		let count = 0;
		let bytes = 0;
		rl.on("line", (line) => {
			count++;
			bytes += line.length;
		});
		child.on("error", reject);
		child.on("close", () => {
			rl.close();
			resolve(count * 1000000 + bytes);
		});
	});
	const pt = new PassThrough();
	const cbDone = await new Promise<boolean>((resolve) => {
		pt.write("hello", (err) => resolve(!err));
	});
	console.log("rl-child-close", spawned.length, lineCount, cbDone);
})();
