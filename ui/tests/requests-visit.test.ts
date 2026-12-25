import { afterEach, beforeEach, expect, test } from "bun:test";
import type { Host } from "../kit/host";
import { KEPT_VIEWS, keptView, recordVisit, visitHere } from "../kit/pages/requestsVisit";

const had = { location: globalThis.location, history: globalThis.history };
const entry: { state: unknown; address: string; pushes: number } = { state: null, address: "", pushes: 0 };
const at = (address: string, state: unknown = null) => Object.assign(entry, { address, state });

beforeEach(() => {
  entry.pushes = 0;
  const write = (state: unknown, _title: string, address = entry.address) => at(address, state);
  Object.assign(globalThis, {
    location: {
      get hash() {
        return entry.address;
      },
    },
    history: {
      get state() {
        return entry.state;
      },
      replaceState: write,
      pushState: (state: unknown, title: string, address: string) => {
        entry.pushes++;
        write(state, title, address);
      },
    },
  });
});
afterEach(() => void Object.assign(globalThis, had));

function visit(last?: ReturnType<typeof visitHere>) {
  const found = visitHere(last);
  if (!found) throw new Error("not at Requests");
  return found;
}

test("an entry is marked once, so coming back to it finds the same view", () => {
  at("#/requests?failed=1");
  const first = visit();
  expect(first).toMatchObject({ pushed: false });
  expect(first.query.get("failed")).toBe("1");
  const mark = entry.state;
  at("#/requests");
  expect(visit(first).view).not.toBe(first.view);
  at("#/requests?failed=1", mark);
  expect(visit().view).toBe(first.view);
});

test("a new entry at the address already shown keeps its view, as when Settings closes", () => {
  at("#/requests?failed=1&seq=3");
  const first = visit();
  at("#/requests?failed=1&seq=3");
  expect(visit(first).view).toBe(first.view);
});

test("another page's address, and another page's mark, are not a visit to Requests", () => {
  for (const address of ["#/settings/logging/failed/t1", "#/accounts/a?failed=1", "#/requests-old", ""]) {
    at(address);
    expect(visitHere()).toBeUndefined();
    expect(entry.state).toBeNull();
  }
  at("#/requests", { accounts: 1 });
  expect(visit().pushed).toBe(false);
});

test("an opened request is a new entry that says it can be gone back from", () => {
  at("#/requests?failed=1");
  const first = visit();
  recordVisit({ ...first, query: new URLSearchParams("failed=1&seq=3"), pushed: true }, "push");
  expect(entry).toMatchObject({ address: "#/requests?failed=1&seq=3", pushes: 1 });
  expect(visit()).toMatchObject({ view: first.view, pushed: true });
  recordVisit({ ...first, query: new URLSearchParams() }, "replace");
  expect(entry).toMatchObject({ address: "#/requests", pushes: 1 });
});

test("only the views used last are kept, and each core keeps its own", () => {
  const one = {} as Host;
  const other = {} as Host;
  keptView(one, "v0").listTop = -5;
  for (let n = 1; n < KEPT_VIEWS; n++) keptView(one, `v${n}`);
  expect(keptView(one, "v0").listTop).toBe(-5);
  keptView(one, "more").listTop = -9;
  expect(keptView(one, "v0").listTop).toBe(-5);
  expect(keptView(other, "v0").listTop).toBeUndefined();
  for (let n = 0; n < KEPT_VIEWS; n++) keptView(one, `w${n}`);
  expect(keptView(one, "v0").listTop).toBeUndefined();
});
