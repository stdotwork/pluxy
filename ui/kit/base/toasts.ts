import { browserTimers, type Timers } from "./loading";

export const SUCCESS_STAYS_MS = 4000;
export const UNDO_STAYS_MS = 5000;
export const MAX_TOASTS = 5;

export type ToastTone = "good" | "warn" | "bad" | "info";

export type ToastInput =
  | {
      kind: "note";
      tone: ToastTone;
      title: string;
      body?: string;
      source?: string;
      select?: string;
      stays?: "until dismissed";
    }
  | {
      kind: "undo";
      title: string;
      body?: string;
      undo: () => void;
      stays?: number | "until dismissed";
      about?: string;
    };

export type Toast = ToastInput & { id: number };

interface Clock {
  timer?: number;
  left: number;
  started: number;
}

export function staysFor(input: ToastInput): number | undefined {
  if (input.kind === "undo")
    return input.stays === "until dismissed" ? undefined : (input.stays ?? UNDO_STAYS_MS);
  if (input.stays) return undefined;
  return input.tone === "bad" || input.tone === "warn" ? undefined : SUCCESS_STAYS_MS;
}

export class Toasts {
  private items: Toast[] = [];
  private clocks = new Map<number, Clock>();
  private listeners = new Set<() => void>();
  private next = 1;
  private paused = false;

  constructor(private readonly timers: Timers = browserTimers) {}

  get list(): readonly Toast[] {
    return this.items;
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  show(input: ToastInput): number {
    if (input.kind === "undo" && input.about !== undefined) this.withdraw(input.about);
    const id = this.next++;
    this.items = [...this.items, { ...input, id }];
    this.evict();
    const stays = staysFor(input);
    if (stays !== undefined) {
      const clock: Clock = { left: stays, started: this.timers.now() };
      this.clocks.set(id, clock);
      if (!this.paused) this.start(id, clock);
    }
    this.emit();
    return id;
  }

  dismiss(id: number) {
    if (this.remove(id)) this.emit();
  }

  withdraw(about: string) {
    for (const toast of this.items)
      if (toast.kind === "undo" && toast.about === about) this.dismiss(toast.id);
  }

  undo(id: number) {
    const toast = this.items.find((t) => t.id === id);
    if (toast?.kind !== "undo") return;
    this.dismiss(id);
    toast.undo();
  }

  pause() {
    if (this.paused) return;
    this.paused = true;
    const now = this.timers.now();
    for (const clock of this.clocks.values()) {
      if (clock.timer === undefined) continue;
      this.timers.clear(clock.timer);
      clock.timer = undefined;
      clock.left = Math.max(0, clock.left - (now - clock.started));
    }
  }

  resume() {
    if (!this.paused) return;
    this.paused = false;
    for (const [id, clock] of this.clocks) this.start(id, clock);
  }

  private remove(id: number): boolean {
    const clock = this.clocks.get(id);
    if (clock?.timer !== undefined) this.timers.clear(clock.timer);
    this.clocks.delete(id);
    const before = this.items.length;
    this.items = this.items.filter((t) => t.id !== id);
    return this.items.length !== before;
  }

  private evict() {
    while (this.items.length > MAX_TOASTS) {
      const oldest = this.items.slice(0, -1).find((t) => t.kind === "note");
      if (!oldest) return;
      this.remove(oldest.id);
    }
  }

  private start(id: number, clock: Clock) {
    clock.started = this.timers.now();
    clock.timer = this.timers.set(() => this.dismiss(id), clock.left);
  }

  private emit() {
    for (const listener of this.listeners) listener();
  }
}
