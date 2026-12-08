export interface Timers {
  set(run: () => void, ms: number): number;
  clear(handle: number): void;
  now(): number;
}

export const browserTimers: Timers = {
  set: (run, ms) => window.setTimeout(run, ms),
  clear: (handle) => window.clearTimeout(handle),
  now: () => Date.now(),
};
