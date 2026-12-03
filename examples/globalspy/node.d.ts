declare module "node:test" {
	interface Mock<F> {}
	interface MockTimers {
		enable(options?: { apis?: string[]; now?: number }): void;
		tick(milliseconds?: number): void;
		reset(): void;
	}
	interface MockTracker {
		timers: MockTimers;
		method<T extends object, K extends keyof T>(object: T, name: K, implementation?: Function): Mock<T[K]>;
		fn<F extends (...args: never[]) => unknown>(implementation?: F): F & { mock: { callCount(): number } };
		restoreAll(): void;
	}
	export const mock: MockTracker;
}

declare module "node:fs" {
	export function existsSync(path: string): boolean;
	const fs: { existsSync(path: string): boolean };
	export default fs;
}

declare var process: {
	exit(code?: number): void;
	once(event: string, listener: () => void): unknown;
};
