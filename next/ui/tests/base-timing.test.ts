import { describe, expect, test } from "bun:test";
import { LoadingGate, SHOW_AFTER_MS, SHOW_AT_LEAST_MS, type Timers } from "../kit/base/loading";
import { MAX_TOASTS, SUCCESS_STAYS_MS, Toasts, UNDO_STAYS_MS } from "../kit/base/toasts";

class FakeTimers implements Timers {
  private at = 0;
  private next = 1;
  private queue = new Map<number, { due: number; run: () => void }>();

  set(run: () => void, ms: number): number {
    const id = this.next++;
    this.queue.set(id, { due: this.at + ms, run });
    return id;
  }

  clear(handle: number) {
    this.queue.delete(handle);
  }

  now() {
    return this.at;
  }

  advance(ms: number) {
    const end = this.at + ms;
    for (;;) {
      const due = [...this.queue].filter(([, t]) => t.due <= end).sort((a, b) => a[1].due - b[1].due)[0];
      if (!due) break;
      this.queue.delete(due[0]);
      this.at = due[1].due;
      due[1].run();
    }
    this.at = end;
  }
}

describe("a loader that does not flicker", () => {
  const gate = () => {
    const timers = new FakeTimers();
    const seen: boolean[] = [];
    return { timers, seen, gate: new LoadingGate((v) => seen.push(v), timers) };
  };

  test("the wait bounds are 150 to 300 ms before showing and at least 300 ms shown", () => {
    expect(SHOW_AFTER_MS).toBeGreaterThanOrEqual(150);
    expect(SHOW_AFTER_MS).toBeLessThanOrEqual(300);
    expect(SHOW_AT_LEAST_MS).toBeGreaterThanOrEqual(300);
  });

  test("a load that ends before the wait never shows", () => {
    const g = gate();
    g.gate.set(true);
    g.timers.advance(SHOW_AFTER_MS - 1);
    g.gate.set(false);
    g.timers.advance(1000);
    expect(g.seen).toEqual([]);
  });

  test("a load that runs past the wait shows, and stays the minimum time even when it ends at once", () => {
    const g = gate();
    g.gate.set(true);
    g.timers.advance(SHOW_AFTER_MS);
    expect(g.seen).toEqual([true]);
    g.timers.advance(10);
    g.gate.set(false);
    expect(g.gate.visible).toBe(true);
    g.timers.advance(SHOW_AT_LEAST_MS - 11);
    expect(g.seen).toEqual([true]);
    g.timers.advance(1);
    expect(g.seen).toEqual([true, false]);
  });

  test("a load that ends after the minimum hides at once", () => {
    const g = gate();
    g.gate.set(true);
    g.timers.advance(SHOW_AFTER_MS + SHOW_AT_LEAST_MS + 50);
    g.gate.set(false);
    expect(g.seen).toEqual([true, false]);
  });

  test("loading again while it waits to hide keeps it shown", () => {
    const g = gate();
    g.gate.set(true);
    g.timers.advance(SHOW_AFTER_MS);
    g.gate.set(false);
    g.gate.set(true);
    g.timers.advance(2000);
    expect(g.seen).toEqual([true]);
  });
});

describe("toasts", () => {
  const store = () => {
    const timers = new FakeTimers();
    return { timers, toasts: new Toasts(timers) };
  };

  test("success leaves on its own; failure stays until dismissed", () => {
    const s = store();
    s.toasts.show({ kind: "note", tone: "good", title: "Saved" });
    const bad = s.toasts.show({ kind: "note", tone: "bad", title: "Could not save" });
    s.timers.advance(SUCCESS_STAYS_MS);
    expect(s.toasts.list.map((t) => t.title)).toEqual(["Could not save"]);
    s.timers.advance(60_000);
    expect(s.toasts.list).toHaveLength(1);
    s.toasts.dismiss(bad);
    expect(s.toasts.list).toEqual([]);
  });

  test("undo runs the undo once and closes; left alone it leaves after its time", () => {
    const s = store();
    let undone = 0;
    const id = s.toasts.show({ kind: "undo", title: "Account removed", undo: () => undone++ });
    s.toasts.undo(id);
    s.toasts.undo(id);
    expect(undone).toBe(1);
    expect(s.toasts.list).toEqual([]);

    s.toasts.show({ kind: "undo", title: "Account paused", undo: () => undone++ });
    s.timers.advance(UNDO_STAYS_MS);
    expect(s.toasts.list).toEqual([]);
    expect(undone).toBe(1);
  });

  test("hovering the stack holds the clocks, and leaving it gives back only the time left", () => {
    const s = store();
    s.toasts.show({ kind: "note", tone: "good", title: "Saved" });
    s.timers.advance(1000);
    s.toasts.pause();
    s.timers.advance(60_000);
    expect(s.toasts.list).toHaveLength(1);
    s.toasts.resume();
    s.timers.advance(SUCCESS_STAYS_MS - 1001);
    expect(s.toasts.list).toHaveLength(1);
    s.timers.advance(1);
    expect(s.toasts.list).toEqual([]);
  });

  test("past the cap the oldest notes go first, and an undo that is still counting down stays", () => {
    const s = store();
    let undone = 0;
    s.toasts.show({ kind: "note", tone: "warn", title: "Note 1" });
    s.toasts.show({ kind: "undo", title: "Account removed", undo: () => undone++ });
    for (let n = 2; n <= MAX_TOASTS + 3; n++)
      s.toasts.show({ kind: "note", tone: "bad", title: `Note ${n}` });
    expect(s.toasts.list).toHaveLength(MAX_TOASTS);
    expect(s.toasts.list.map((t) => t.title)).toEqual([
      "Account removed",
      ...[5, 6, 7, 8].map((n) => `Note ${n}`),
    ]);
    const undo = s.toasts.list[0];
    if (undo) s.toasts.undo(undo.id);
    expect(undone).toBe(1);
  });

  test("a full stack of undos is not cut for a new note", () => {
    const s = store();
    for (let n = 1; n <= MAX_TOASTS; n++) s.toasts.show({ kind: "undo", title: `Undo ${n}`, undo: () => {} });
    s.toasts.show({ kind: "note", tone: "warn", title: "Running low" });
    expect(s.toasts.list).toHaveLength(MAX_TOASTS + 1);
    s.timers.advance(UNDO_STAYS_MS);
    expect(s.toasts.list.map((t) => t.title)).toEqual(["Running low"]);
  });

  test("listeners hear every change", () => {
    const s = store();
    let heard = 0;
    const stop = s.toasts.subscribe(() => heard++);
    const id = s.toasts.show({ kind: "note", tone: "info", title: "Copied" });
    s.toasts.dismiss(id);
    stop();
    s.toasts.show({ kind: "note", tone: "info", title: "Copied" });
    expect(heard).toBe(2);
  });
});
