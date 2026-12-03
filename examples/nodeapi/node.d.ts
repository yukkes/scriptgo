declare module "node:path" {
	export const sep: string;
	export const delimiter: string;
	export interface ParsedPath {
		root: string;
		dir: string;
		base: string;
		ext: string;
		name: string;
	}
	export function join(...paths: string[]): string;
	export function resolve(...paths: string[]): string;
	export function dirname(p: string): string;
	export function basename(p: string, suffix?: string): string;
	export function extname(p: string): string;
	export function relative(from: string, to: string): string;
	export function isAbsolute(p: string): boolean;
	export function normalize(p: string): string;
	export function parse(p: string): ParsedPath;
}

declare module "node:os" {
	export function homedir(): string;
	export function tmpdir(): string;
	export function platform(): string;
	export function arch(): string;
	export function hostname(): string;
	export function cpus(): unknown[];
}

declare module "node:url" {
	export class URL {
		href: string;
		protocol: string;
		host: string;
		hostname: string;
		port: string;
		pathname: string;
		search: string;
		hash: string;
		origin: string;
		constructor(input: string, base?: string);
		toString(): string;
	}
	export function fileURLToPath(url: string | URL): string;
	export function pathToFileURL(path: string): URL;
}

declare module "node:events" {
	export class EventEmitter {
		constructor(options?: { captureRejections?: boolean });
		on(event: string, listener: (...args: any[]) => void): this;
		once(event: string, listener: (...args: any[]) => void): this;
		off(event: string, listener: (...args: any[]) => void): this;
		removeAllListeners(event?: string): this;
		listenerCount(event: string): number;
		emit(event: string, ...args: any[]): boolean;
	}
}

declare module "node:util" {
	export function stripVTControlCharacters(str: string): string;
	export function format(...args: any[]): string;
}

declare module "node:fs" {
	export interface Stats {
		size: number;
		mtimeMs: number;
		isDirectory(): boolean;
		isFile(): boolean;
		isSymbolicLink(): boolean;
	}
	export function readFileSync(path: string, encoding: string): string;
	export function readFileSync(path: string): Uint8Array;
	export function writeFileSync(path: string, data: string | Uint8Array): void;
	export function appendFileSync(path: string, data: string | Uint8Array): void;
	export function existsSync(path: string): boolean;
	export function mkdirSync(path: string, options?: { recursive?: boolean }): void;
	export function readdirSync(path: string): string[];
	export function statSync(path: string): Stats;
	export function unlinkSync(path: string): void;
	export function rmSync(path: string, options?: { recursive?: boolean; force?: boolean }): void;
	export function renameSync(oldPath: string, newPath: string): void;
	export function copyFileSync(src: string, dst: string): void;
	export function realpathSync(path: string): string;
	export const promises: typeof import("node:fs/promises");
	export function globSync(pattern: string | string[], options?: { cwd?: string }): string[];
	export function symlinkSync(target: string, path: string): void;
	export function mkdtempSync(prefix: string): string;
}

declare module "node:fs/promises" {
	import type { Stats } from "node:fs";
	export function readFile(path: string, encoding: string): Promise<string>;
	export function readFile(path: string): Promise<Uint8Array>;
	export function writeFile(path: string, data: string | Uint8Array): Promise<void>;
	export function mkdir(path: string, options?: { recursive?: boolean }): Promise<void>;
	export function readdir(path: string): Promise<string[]>;
	export function stat(path: string): Promise<Stats>;
	export function unlink(path: string): Promise<void>;
	export function rm(path: string, options?: { recursive?: boolean; force?: boolean }): Promise<void>;
	export function mkdtemp(prefix: string): Promise<string>;
}

declare module "node:crypto" {
	export interface Hash {
		update(data: string | Uint8Array): Hash;
		digest(encoding: string): string;
		digest(): import("node:buffer").Buffer;
	}
	export function createHash(algorithm: string): Hash;
	export function createHmac(algorithm: string, key: string | Uint8Array): Hash;
	export function randomBytes(size: number): Uint8Array;
	export function randomUUID(): string;
	export function timingSafeEqual(a: Uint8Array, b: Uint8Array): boolean;
}

declare module "node:zlib" {
	export function gzipSync(buf: string | Uint8Array): Uint8Array;
	export function gunzipSync(buf: Uint8Array): Uint8Array;
	export function deflateSync(buf: string | Uint8Array): Uint8Array;
	export function inflateSync(buf: Uint8Array): Uint8Array;
	export function zstdCompressSync(buf: string | Uint8Array, options?: { params?: Record<number, number> }): Uint8Array;
	export function zstdDecompressSync(buf: Uint8Array): Uint8Array;
	export const constants: { ZSTD_c_compressionLevel: number; ZSTD_c_checksumFlag: number; Z_BEST_COMPRESSION: number };
}

declare module "node:buffer" {
	export interface Buffer extends Uint8Array {
		toString(encoding?: string): string;
		subarray(start?: number, end?: number): Buffer;
		equals(other: Uint8Array): boolean;
		readBigUInt64LE(offset?: number): bigint;
		readBigUInt64BE(offset?: number): bigint;
		readBigInt64LE(offset?: number): bigint;
		readBigInt64BE(offset?: number): bigint;
		writeBigUInt64LE(value: bigint, offset?: number): number;
		writeBigInt64BE(value: bigint, offset?: number): number;
	}
	export const Buffer: {
		allocUnsafe(size: number): Buffer;
		from(data: string, encoding?: string): Uint8Array;
		from(data: number[]): Uint8Array;
		alloc(size: number): Uint8Array;
		concat(list: Uint8Array[]): Uint8Array;
		byteLength(str: string, encoding?: string): number;
		isBuffer(obj: unknown): boolean;
	};
}

declare module "node:child_process" {
	export interface SpawnSyncReturns {
		status: number;
		stdout: string;
		stderr: string;
	}
	export function execFileSync(file: string, args: string[], options?: { encoding?: string }): string;
	export function spawnSync(file: string, args: string[], options?: { encoding?: string }): SpawnSyncReturns;
	export interface ChildProcess {
		stdout: { on(event: "data", fn: (chunk: { toString(): string }) => void): void; destroy(): void };
		on(event: string, fn: (...args: any[]) => void): this;
		once(event: "exit" | "close", fn: (code: number | null) => void): void;
	}
	export function spawn(file: string, args: string[], options?: { stdio?: string[] }): ChildProcess;
}

declare module "node:stream" {
	export class Readable {
		static from(iterable: Iterable<string | Uint8Array>): Readable;
		on(event: string, fn: (...args: any[]) => void): this;
		read(): { toString(): string } | null;
		isPaused(): boolean;
		listenerCount(event: string): number;
		destroy(): this;
	}
	export class PassThrough extends Readable {
		write(chunk: string, cb?: (err?: Error | null) => void): boolean;
		end(chunk?: string): this;
	}
}

declare module "node:readline/promises" {
	export interface Interface {
		question(query: string, options?: { signal?: AbortSignal }): Promise<string>;
		on(event: string, listener: (...args: any[]) => void): this;
		close(): void;
	}
	export function createInterface(options: { input: unknown; output?: unknown }): Interface;
}

declare module "node:module" {
	export class Module {
		id: string;
		exports: any;
		constructor(id: string);
	}
	export interface NodeRequire {
		(id: string): any;
		cache: Record<string, Module | undefined>;
	}
	export function createRequire(filename: string | URL): NodeRequire;
}

declare module "node:v8" {
	export function setFlagsFromString(flags: string): void;
	export function getHeapStatistics(): { used_heap_size: number };
	export class GCProfiler {
		start(): void;
		stop(): { statistics: Array<{ beforeGC: { heapStatistics: { usedHeapSize: number } }; afterGC: { heapStatistics: { usedHeapSize: number } } }> };
	}
}

declare module "node:vm" {
	export function runInNewContext(code: string): any;
}

declare var process: {
	env: Record<string, string | undefined>;
	platform: string;
	stdin: { on(event: string, listener: (...args: any[]) => void): any };
	cwd(): string;
	exit(code?: number): never;
	versions: { node: string; v8: string; [key: string]: string | undefined };
	getBuiltinModule(id: string): any;
};
