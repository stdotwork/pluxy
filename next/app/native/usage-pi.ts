// The format Pi itself writes (docs/session-format.md of earendil-works/pi): session files each beginning
// with the session header and then entries.

import { mkdirSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Shared } from "./usage-omp";

export const PI_ID = "pluxy/usage-pi";

type T = [number, number, number, number, number, number, number];
function t(v: T) {
  const [input, output, cache_read, cache_write, reasoning, total, samples] = v;
  return { input, output, cache_read, cache_write, reasoning, total, samples };
}
const Z: T = [0, 0, 0, 0, 0, 0, 0];

const C_CWD = "CANARY-PI-CWD-3b8e";
const C_ONE = "CANARY-PI-PROMPT-ONE-a07c";
const C_REPLY = "CANARY-PI-REPLY-5d12";
const C_TWO = "CANARY-PI-PROMPT-TWO-e946";
const C_TOOL = "CANARY-PI-TOOL-OUTPUT-71bf";
const C_THREE = "CANARY-PI-PROMPT-THREE-0d3a";
const C_KEY = "CANARY-PI-KEY-c2f9";
const C_ADDED = "CANARY-PI-PROMPT-ADDED-84e1";
const C_FOLDER = "CANARY-PI-FOLDER-b53d";
export const PI_CANARIES = [C_CWD, C_ONE, C_REPLY, C_TWO, C_TOOL, C_THREE, C_KEY, C_ADDED, C_FOLDER];

const ONE = `--home-work-alpha-${C_FOLDER}--/2026-11-09T21-00-00-000Z_019c1000-0000-7000-8000-000000000001.jsonl`;
const TWO = `--home-work-beta-${C_FOLDER}--/2026-11-10T09-00-00-000Z_019c1000-0000-7000-8000-000000000002.jsonl`;
const THREE = `--home-work-gamma-${C_FOLDER}--/2026-11-04T10-00-00-000Z_019c1000-0000-7000-8000-000000000003.jsonl`;
const FORK = `--home-work-alpha-fork-${C_FOLDER}--/2026-11-10T13-00-00-000Z_019c1000-0000-7000-8000-000000000005.jsonl`;
const FOUR = `--home-work-delta-${C_FOLDER}--/2026-11-10T11-00-00-000Z_019c1000-0000-7000-8000-000000000004.jsonl`;

const header = (at: string, id: string) =>
  JSON.stringify({ type: "session", version: 3, id, timestamp: at, cwd: `/home/${C_CWD}`, apiKey: C_KEY });

let n = 0;
const entry = (at: string, type: string, body: object) =>
  JSON.stringify({ type, id: (++n).toString(16).padStart(8, "0"), parentId: null, timestamp: at, ...body });
const user = (at: string, text: string) =>
  entry(at, "message", { message: { role: "user", content: text, timestamp: Date.parse(at) } });
const cost = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0.5 };
const assistant = (at: string, model: string, usage: object, extra: object = {}, text = "done") =>
  entry(at, "message", {
    message: {
      role: "assistant",
      api: "anthropic-messages",
      provider: "anthropic",
      model,
      content: [{ type: "text", text }],
      usage: { ...usage, cost },
      stopReason: "stop",
      timestamp: Date.parse(at),
      ...extra,
    },
  });

const ONE_OLD = [
  header("2026-11-09T21:00:00.000Z", "019c1000-0000-7000-8000-000000000001"),
  user("2026-11-09T21:00:01.000Z", C_ONE),
  assistant(
    "2026-11-09T21:10:00.000Z",
    "claude-sonnet-4-5",
    {
      input: 100,
      output: 50,
      cacheRead: 30,
      cacheWrite: 20,
      cacheWrite1h: 5,
      reasoning: 0,
      totalTokens: 200,
    },
    {},
    C_REPLY,
  ),
  assistant("2026-11-09T22:20:00.000Z", "claude-sonnet-4-5", {
    input: 10,
    output: 25,
    cacheRead: 40,
    cacheWrite: 0,
    reasoning: 5,
    totalTokens: 75,
  }),
  entry("2026-11-09T22:20:05.000Z", "message", {
    message: {
      role: "toolResult",
      toolCallId: "call_1",
      toolName: "bash",
      content: [{ type: "text", text: C_TOOL }],
    },
  }),
];
const ONE_NEW = [
  ...ONE_OLD,
  assistant(
    "2026-11-10T08:05:00.000Z",
    "virtual-fast",
    { input: 40, output: 10, cacheRead: 50, cacheWrite: 0, totalTokens: 120 },
    { responseModel: "GPT-5.5" },
  ),
];
const TWO_LINES = [
  header("2026-11-10T09:00:00.000Z", "019c1000-0000-7000-8000-000000000002"),
  user("2026-11-10T09:00:01.000Z", C_TWO),
  entry("2026-11-10T09:15:00.000Z", "usage", {
    kind: "cache_warm",
    provider: "openai",
    model: "gpt-5.5-mini",
    usage: { input: 0, output: 0, cacheRead: 800, cacheWrite: 0, totalTokens: 800, cost },
  }),
];
const TWO_APPEND = [
  assistant("2026-11-10T12:20:00.000Z", "gpt-5.5-mini", {
    input: 400,
    output: 100,
    cacheRead: 100,
    cacheWrite: 0,
    reasoning: 30,
    totalTokens: 600,
  }),
];
const THREE_LINES = [
  header("2026-11-04T10:00:00.000Z", "019c1000-0000-7000-8000-000000000003"),
  user("2026-11-04T10:00:01.000Z", C_THREE),
  "not JSON",
  assistant("2026-11-04T10:00:00.000Z", "Claude-Sonnet-4-5", {
    input: 1000,
    output: 200,
    cacheRead: 0,
    cacheWrite: 0,
    totalTokens: 1200,
  }),
];
const FORK_LINES = [
  header("2026-11-10T13:00:00.000Z", "019c1000-0000-7000-8000-000000000005"),
  ...ONE_NEW.slice(1),
  assistant("2026-11-10T13:05:00.000Z", "gpt-5.5-mini", {
    input: 200,
    output: 50,
    cacheRead: 100,
    cacheWrite: 0,
    totalTokens: 350,
  }),
];
const FOUR_LINES = [
  header("2026-11-10T11:00:00.000Z", "019c1000-0000-7000-8000-000000000004"),
  user("2026-11-10T11:00:01.000Z", C_ADDED),
  assistant("2026-11-10T11:30:00.000Z", "gpt-5.5", {
    input: 5000,
    output: 5000,
    cacheRead: 0,
    cacheWrite: 0,
    totalTokens: 10000,
  }),
];

const text = (lines: string[]) => `${lines.join("\n")}\n`;

export function piHome(home: string) {
  const agent = join(home, ".pi", "agent", "sessions");
  const plain = join(home, ".pi", "sessions");
  const put = (root: string, rel: string, lines: string[]) => {
    const path = join(root, rel);
    mkdirSync(join(path, ".."), { recursive: true });
    writeFileSync(path, text(lines));
    return path;
  };
  const old = put(agent, ONE, ONE_OLD);
  const yesterday = new Date(Date.now() - 86_400_000);
  utimesSync(old, yesterday, yesterday);
  put(plain, ONE, ONE_NEW);
  put(agent, TWO, TWO_LINES);
  put(plain, THREE, THREE_LINES);
  put(agent, FORK, FORK_LINES);
  return {
    append: { path: join(agent, TWO), lines: TWO_APPEND },
    add: { path: join(plain, FOUR), lines: [...FOUR_LINES] },
  };
}

export function piExpected(s: Shared) {
  const sources = (total: number, status: string) =>
    [...s.others, { id: PI_ID, label: "Pi", status, total, active_days: 3 }].sort(
      (a, b) => b.total - a.total || a.id.localeCompare(b.id),
    );
  const report = (
    day10: T,
    totals: T,
    models: [string, number[]][],
    status: string,
    hours: Record<string, number>,
  ) => {
    const days = (a: number, b: number, c: number) => [a, 0, 0, 0, 0, b, c];
    return {
      input: { range: "7d", granularity: "day", sources: [PI_ID], offsets: s.offsets, now: s.now },
      output: {
        range: "7d",
        granularity: "day",
        buckets: s.days,
        totals: t(totals),
        previous: t(Z),
        active_days: 3,
        series: [
          t([1000, 200, 0, 0, 0, 1200, 1]),
          t(Z),
          t(Z),
          t(Z),
          t(Z),
          t([100, 50, 30, 20, 0, 200, 1]),
          t(day10),
        ],
        by_source: { keys: [PI_ID], values: days(1200, 200, day10[5]).map((v) => [v]) },
        by_model: {
          keys: models.map((m) => m[0]),
          values: [0, 1, 2, 3, 4, 5, 6].map((d) => models.map((m) => m[1][d])),
        },
        models: models.map((m) => ({ model: m[0], total: m[1].reduce((a, b) => a + b, 0) })),
        sources: sources(totals[5], status),
        calendar: {
          start: "2025-11-10",
          days: 366,
          nonzero: { "2026-11-04": 1200, "2026-11-09": 200, "2026-11-10": day10[5] },
        },
        hours,
      },
    };
  };
  const first = report(
    [250, 85, 990, 0, 5, 1345, 4],
    [1350, 335, 1020, 20, 5, 2745, 6],
    [
      ["claude-sonnet-4-5", [1200, 0, 0, 0, 0, 200, 75]],
      ["gpt-5.5-mini", [0, 0, 0, 0, 0, 0, 1150]],
      ["gpt-5.5", [0, 0, 0, 0, 0, 0, 120]],
    ],
    "active",
    { "2:12": 1200, "0:23": 200, "1:0": 75, "1:10": 120, "1:11": 800, "1:15": 350 },
  );
  const after = (status: string) =>
    report(
      [650, 185, 1090, 0, 35, 1945, 5],
      [1750, 435, 1120, 20, 35, 3345, 7],
      [
        ["gpt-5.5-mini", [0, 0, 0, 0, 0, 0, 1750]],
        ["claude-sonnet-4-5", [1200, 0, 0, 0, 0, 200, 75]],
        ["gpt-5.5", [0, 0, 0, 0, 0, 0, 120]],
      ],
      status,
      { "2:12": 1200, "0:23": 200, "1:0": 75, "1:10": 120, "1:11": 800, "1:14": 600, "1:15": 350 },
    );
  return { first: [first], after: [after("active")], disabled: [after("archived")] };
}
