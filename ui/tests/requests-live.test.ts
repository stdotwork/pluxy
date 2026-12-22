import { describe, expect, test } from "bun:test";
import type { UsageEvent } from "../kit/api";
import type { CoreEvent } from "../kit/events";
import {
  caughtUp,
  finishedEvent,
  LIVE_ROWS,
  matchesFilters,
  startedRequest,
  trimmed,
  withNewer,
} from "../kit/pages/requestsLive";

const event = (seq: number, more: Partial<UsageEvent> = {}): UsageEvent => ({
  seq,
  timestamp: "2026-12-01T12:00:00Z",
  model: "claude-opus",
  failed: false,
  latency_ms: 10,
  tokens: {},
  ...more,
});
const sent = (type: string, data: unknown): CoreEvent => ({ id: 1, at: "2026-12-01T12:00:00Z", type, data });
const seqs = (rows: UsageEvent[]) => rows.map((e) => e.seq);

describe("what core sends about a request", () => {
  test("a finished request is a usage record, and one that was not stored is left out", () => {
    expect(finishedEvent(sent("request.finished", event(7)))?.seq).toBe(7);
    expect(finishedEvent(sent("request.finished", event(0)))).toBeUndefined();
    expect(finishedEvent(sent("request.started", event(7)))).toBeUndefined();
    expect(finishedEvent(sent("request.finished", { seq: 7 }))).toBeUndefined();
    expect(finishedEvent(sent("request.finished", null))).toBeUndefined();
  });

  test("a started request needs its trace ID and its time", () => {
    const data = { id: "t1", started_at: "2026-12-01T12:00:00Z", model: "m" };
    expect(startedRequest(sent("request.started", data))?.id).toBe("t1");
    expect(startedRequest(sent("request.started", { ...data, id: "" }))).toBeUndefined();
    expect(startedRequest(sent("request.started", { id: "t1" }))).toBeUndefined();
  });
});

describe("an arriving request is held against the filters core uses", () => {
  const e = event(1, {
    provider: "p",
    account: "a",
    key_id: "k",
    device: "d1",
    device_name: "Laptop",
    failed: true,
    error_code: "rate_limited",
  });

  test("each filter must match, and an empty one matches all", () => {
    expect(matchesFilters(e, { model: "", since: "" })).toBe(true);
    expect(matchesFilters(e, { model: "claude-opus", provider: "p", account: "a", key_id: "k" })).toBe(true);
    expect(matchesFilters(e, { model: "other" })).toBe(false);
    expect(matchesFilters(e, { provider: "q" })).toBe(false);
    expect(matchesFilters(e, { account: "b" })).toBe(false);
    expect(matchesFilters(e, { key_id: "j" })).toBe(false);
  });

  test("a device matches by ID or name, and a failure by its code", () => {
    expect(matchesFilters(e, { device: "d1" })).toBe(true);
    expect(matchesFilters(e, { device: "Laptop" })).toBe(true);
    expect(matchesFilters(event(2), { device: "d1" })).toBe(false);
    expect(matchesFilters(e, { failed: "true", error_code: "timeout,rate_limited" })).toBe(true);
    expect(matchesFilters(e, { error_code: "timeout" })).toBe(false);
    expect(matchesFilters(event(2), { failed: "true" })).toBe(false);
    expect(matchesFilters(event(2), { error_code: "timeout" })).toBe(false);
  });
});

describe("rows as requests arrive", () => {
  test("newer requests go on top, newest first, each once", () => {
    const rows = [event(5), event(4)];
    expect(seqs(withNewer(rows, [event(6), event(8), event(6), event(5)]))).toEqual([8, 6, 5, 4]);
    expect(withNewer(rows, [event(3)])).toBe(rows);
    expect(seqs(withNewer([], [event(1), event(2)]))).toEqual([2, 1]);
  });

  test("a list left open keeps the newest rows, and says there are more", () => {
    const rows = Array.from({ length: LIVE_ROWS + 1 }, (_, i) => event(LIVE_ROWS + 1 - i));
    const next = trimmed<{ rows: UsageEvent[]; more: boolean }>({ rows, more: false });
    expect(next.rows).toHaveLength(LIVE_ROWS / 2);
    expect(next.rows[0]?.seq).toBe(LIVE_ROWS + 1);
    expect(next.more).toBe(true);
    const short = { rows: rows.slice(1), more: false };
    expect(trimmed(short)).toBe(short);
  });

  test("catching up keeps older rows already shown", () => {
    const have = { rows: [event(5), event(4), event(3)], more: false };
    const next = caughtUp(have, { events: [event(7), event(6), event(5)], more: true });
    expect(seqs(next.rows)).toEqual([7, 6, 5, 4, 3]);
    expect(next.more).toBe(false);
  });

  test("when more arrived than one page holds, the newest page replaces the rows, so none is skipped", () => {
    const have = { rows: [event(5), event(4)], more: false };
    const next = caughtUp(have, { events: [event(99), event(98)], more: true });
    expect(seqs(next.rows)).toEqual([99, 98]);
    expect(next.more).toBe(true);
  });
});
