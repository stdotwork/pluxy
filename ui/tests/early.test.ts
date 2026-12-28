import { afterEach, expect, test } from "bun:test";
import { homeReads, readEarly } from "../panel/early";
import { EARLY, EARLY_LASTS_MS, EARLY_SHARED_MS, forgetEarly, takeEarly } from "../panel/places";

const NOW = Date.UTC(2026, 11, 26, 10);
const asked: string[] = [];
const ask = (url: string) => {
  asked.push(url.replace("/v0/management", ""));
  return Promise.resolve(new Response(`{"of":"${url}"}`));
};

const hold = (hash: string, key: string | null) =>
  Object.assign(globalThis, { [EARLY]: readEarly(hash, key, NOW, ask) });

afterEach(() => {
  asked.length = 0;
  Object.assign(globalThis, { [EARLY]: undefined });
});

test("Home's reads are asked for early; another page asks only for what every page shows", () => {
  hold("", "k");
  expect(asked).toEqual(homeReads(NOW));
  asked.length = 0;
  hold("#/tools", "k");
  expect(asked).toContain("/accounts");
  expect(asked.some((path) => path.startsWith("/usage"))).toBe(false);
});

test("nothing is asked for without a key", () => {
  hold("", null);
  expect(asked).toEqual([]);
  expect(takeEarly("/accounts", undefined, NOW)).toBeUndefined();
});

test("an early reply serves every first read of it, each with a body of its own, and no later one", async () => {
  hold("", "k");
  const one = await takeEarly("/accounts", "k", NOW);
  const two = await takeEarly("/accounts", "k", NOW + EARLY_SHARED_MS);
  expect(await one?.text()).toContain("/accounts");
  expect(await two?.text()).toContain("/accounts");
  expect(takeEarly("/accounts", "k", NOW + EARLY_SHARED_MS + 1)).toBeUndefined();
});

test("an early reply is not used with another key, when it is old, or after a write or an event", () => {
  hold("", "k");
  expect(takeEarly("/accounts", "other", NOW)).toBeUndefined();
  expect(takeEarly("/accounts", "k", NOW + EARLY_LASTS_MS + 1)).toBeUndefined();
  forgetEarly();
  expect(takeEarly("/accounts", "k", NOW)).toBeUndefined();
});

test("a read that failed early is asked again", async () => {
  const answers = [Promise.reject(new Error("refused")), Promise.resolve(new Response("", { status: 503 }))];
  const fails = () => answers.shift() ?? Promise.resolve(new Response("{}"));
  Object.assign(globalThis, { [EARLY]: readEarly("", "k", NOW, fails) });
  await new Promise((done) => setTimeout(done, 0));
  const [first = "", second = "", third = ""] = homeReads(NOW);
  expect(takeEarly(first, "k", NOW)).toBeUndefined();
  expect(takeEarly(second, "k", NOW)).toBeUndefined();
  expect(takeEarly(third, "k", NOW)).toBeDefined();
});

test("a body interrupted during the early read is dropped before the page asks for it", async () => {
  const broken = new Response(new ReadableStream({ start: (stream) => stream.error(new Error("lost")) }));
  const read = async (url: string) => (url.endsWith("/accounts") ? broken : new Response("{}"));
  Object.assign(globalThis, { [EARLY]: readEarly("", "k", NOW, read) });
  await new Promise((done) => setTimeout(done, 0));
  expect(takeEarly("/accounts", "k", NOW)).toBeUndefined();
  expect(await (await takeEarly("/status", "k", NOW))?.text()).toBe("{}");
});

test("concurrent readers keep the same status, ETag and text even when the reply is refused", async () => {
  const read = async () => new Response("busy", { status: 503, headers: { ETag: '"v1"' } });
  Object.assign(globalThis, { [EARLY]: readEarly("", "k", NOW, read) });
  const replies = await Promise.all([takeEarly("/setup", "k", NOW), takeEarly("/setup", "k", NOW)]);
  for (const reply of replies) {
    expect(reply?.status).toBe(503);
    expect(reply?.headers.get("ETag")).toBe('"v1"');
    expect(await reply?.text()).toBe("busy");
  }
  expect(takeEarly("/setup", "k", NOW)).toBeUndefined();
});
