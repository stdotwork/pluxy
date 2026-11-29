import { useEffect, useRef, useState } from "preact/hooks";

export const SHOW_AFTER_MS = 200;
export const SHOW_AT_LEAST_MS = 300;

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

type GateState =
  | { kind: "idle" }
  | { kind: "waiting"; timer: number }
  | { kind: "shown"; since: number }
  | { kind: "leaving"; since: number; timer: number };

export class LoadingGate {
  private state: GateState = { kind: "idle" };

  constructor(
    private readonly changed: (visible: boolean) => void,
    private readonly timers: Timers = browserTimers,
    private readonly after = SHOW_AFTER_MS,
    private readonly atLeast = SHOW_AT_LEAST_MS,
  ) {}

  get visible(): boolean {
    return this.state.kind === "shown" || this.state.kind === "leaving";
  }

  set(loading: boolean) {
    const s = this.state;
    if (loading) {
      if (s.kind === "leaving") {
        this.timers.clear(s.timer);
        this.state = { kind: "shown", since: s.since };
      } else if (s.kind === "idle") {
        const timer = this.timers.set(() => {
          this.state = { kind: "shown", since: this.timers.now() };
          this.changed(true);
        }, this.after);
        this.state = { kind: "waiting", timer };
      }
      return;
    }
    if (s.kind === "waiting") {
      this.timers.clear(s.timer);
      this.state = { kind: "idle" };
    } else if (s.kind === "shown") {
      const rest = this.atLeast - (this.timers.now() - s.since);
      if (rest <= 0) this.hide();
      else this.state = { kind: "leaving", since: s.since, timer: this.timers.set(() => this.hide(), rest) };
    }
  }

  stop() {
    const s = this.state;
    if (s.kind === "waiting" || s.kind === "leaving") this.timers.clear(s.timer);
    this.state = { kind: "idle" };
  }

  private hide() {
    this.state = { kind: "idle" };
    this.changed(false);
  }
}

export function useDelayedLoading(loading: boolean, timers: Timers = browserTimers): boolean {
  const [visible, setVisible] = useState(false);
  const gate = useRef<LoadingGate | null>(null);
  if (gate.current === null) gate.current = new LoadingGate(setVisible, timers);
  useEffect(() => () => gate.current?.stop(), []);
  useEffect(() => gate.current?.set(loading), [loading]);
  return visible;
}
