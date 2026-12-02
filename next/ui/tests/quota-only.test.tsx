import { expect, test } from "bun:test";
import { renderToString } from "preact-render-to-string";
import type { Account } from "../kit/api/accounts";
import type { QuotaLimit } from "../kit/api/quota";
import { factsLine, linesOf, sectionsOf } from "../kit/pages/accounts.helpers";
import { comebacks, countsLine, groupAccounts, providersOf, verdictOf } from "../kit/pages/home.helpers";
import { defaultTestAccount } from "../kit/pages/setup.helpers";
import { AccountRow, poolOf } from "../kit/parts";
import type { Windows } from "../kit/parts/hooks";

const NOW = Date.parse("2026-12-01T03:00:00Z");
const HOUR = 3600;

const account = (id: string, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  kind: "oauth",
  ...more,
});

const fiveHour = (used: number, resetIn = 2 * HOUR): QuotaLimit => ({
  id: "five_hour",
  window_seconds: 5 * HOUR,
  used_percent: used,
  resets_at: NOW / 1000 + resetIn,
});

const read = (...limits: QuotaLimit[]): Windows => ({ state: "read", limits });

const noop = () => undefined;

test("an account row shows the Quota only chip for a quota-only account alone", () => {
  const watched = renderToString(
    <AccountRow account={account("w", { quota_only: true })} onTurnOn={noop} onClearCooldown={noop} />,
  );
  const plain = renderToString(<AccountRow account={account("p")} onTurnOn={noop} onClearCooldown={noop} />);
  expect(watched).toContain("Quota only");
  expect(watched).toContain('data-part="state-chip"');
  expect(watched).toContain("Not used for requests");
  expect(watched).not.toContain(">Serving<");
  expect(plain).not.toContain("Quota only");
});

test("the pool card leaves quota-only accounts out of its total and of the share left", () => {
  const list = [account("a"), account("w", { quota_only: true }), account("b")];
  const windows = new Map([
    ["a", read(fiveHour(20))],
    ["w", read(fiveHour(100))],
    ["b", read(fiveHour(60))],
  ]);
  const pool = poolOf("pluxy/claude", list, windows, undefined, NOW);
  expect(pool.total).toBe(2);
  expect(pool.serving).toBe(2);
  expect(pool.left).toBe(60);
  expect(pool.segments.map((s) => s.id)).toEqual(["a", "b"]);
  const watchedOnly = poolOf("pluxy/claude", [account("w", { quota_only: true })], windows, undefined, NOW);
  expect(watchedOnly.total).toBe(0);
});

test("Home keeps quota-only accounts in a pool of their own, out of the serving pool, its pooled meter and the provider's state", () => {
  const accounts = [account("a"), account("w", { quota_only: true })];
  const windows = new Map([
    ["a", read(fiveHour(20))],
    ["w", read(fiveHour(90, HOUR))],
  ]);
  const running = new Set(["pluxy/claude"]);
  const [claude] = providersOf({ accounts, windows, running, now: NOW });
  if (!claude) throw new Error("no provider");
  const main = claude.pools.filter((p) => p.serves);
  const watched = claude.pools.filter((p) => p.quotaOnly);
  expect(main.flatMap((p) => p.members.map((m) => m.account.id))).toEqual(["a"]);
  expect(main.flatMap((p) => p.windows.flatMap((w) => w.members.map((m) => m.id)))).toEqual(["a"]);
  expect(watched.flatMap((p) => p.members.map((m) => m.account.id))).toEqual(["w"]);
  expect(watched.every((p) => !p.serves)).toBe(true);
  expect(claude.out).toBe(false);

  const off = providersOf({
    accounts: [account("a", { disabled: true }), account("w", { quota_only: true })],
    windows,
    running,
    now: NOW,
  });
  expect(off[0]?.out).toBe(false);

  const back = comebacks([claude], NOW);
  const own = back.filter((c) => c.names.includes("w"));
  expect(own.length).toBeGreaterThan(0);
  expect(own.every((c) => c.gain === undefined)).toBe(true);
  expect(back.filter((c) => c.names.includes("a")).every((c) => c.names.length === 1)).toBe(true);
});

test("Home counts quota-only accounts apart from those serving, and says so when every account only shows its quota", () => {
  const running = new Set(["pluxy/claude"]);
  const mixed = groupAccounts([account("a"), account("w", { quota_only: true })], running, NOW);
  expect(mixed.counts.serving).toBe(1);
  expect(mixed.counts.quotaOnly).toBe(1);
  expect(mixed.quotaOnly.map((a) => a.id)).toEqual(["w"]);
  expect(verdictOf({ counts: mixed.counts, now: NOW }).kind).toBe("serving");
  expect(countsLine({ counts: mixed.counts })).toBe("1 serving · 1 quota only · no requests yet");

  const onlyWatched = groupAccounts(
    [account("w", { quota_only: true }), account("v", { quota_only: true })],
    running,
    NOW,
  );
  expect(onlyWatched.counts.serving).toBe(0);
  const verdict = verdictOf({ counts: onlyWatched.counts, now: NOW });
  expect(verdict.kind).toBe("quota-only");
  expect(verdict.tone).toBe("muted");
  expect(verdict.headline).toBe("Your accounts only show their quota.");
  expect(countsLine({ counts: onlyWatched.counts, verdict: verdict.kind })).toBe("no requests yet");

  const signedOut = groupAccounts(
    [account("w", { quota_only: true, state: "reauth_required" }), account("v", { quota_only: true })],
    running,
    NOW,
  );
  expect(verdictOf({ counts: signedOut.counts, now: NOW }).kind).toBe("needs-you");

  const routableOff = groupAccounts(
    [account("a", { disabled: true }), account("w", { quota_only: true })],
    running,
    NOW,
  );
  expect(verdictOf({ counts: routableOff.counts, now: NOW }).kind).toBe("nothing-serving");
});

test("the Accounts page counts quota-only accounts apart from those serving, and groups them under Quota only", () => {
  const sections = sectionsOf({
    accounts: [account("a"), account("w", { quota_only: true })],
    windows: new Map(),
    running: new Set(["pluxy/claude"]),
    statusFailed: false,
    now: NOW,
    mask: (name) => name,
  });
  expect(factsLine(linesOf(sections), 1, NOW)).toEqual([
    "2 accounts across 1 AI service",
    "1 serving",
    "1 quota only",
  ]);
  expect(sections[0]?.groups.map((g) => [g.title, g.lines.map((l) => l.account.id)])).toEqual([
    ["Subscription", ["a"]],
    ["Quota only", ["w"]],
  ]);
});

test("setup's test request never picks a quota-only account, even the one just added", () => {
  const watched = account("watched", { quota_only: true });
  const serving = account("serving");
  expect(defaultTestAccount([watched, serving], undefined, "watched")?.id).toBe("serving");
  expect(defaultTestAccount([watched])).toBeUndefined();
});
