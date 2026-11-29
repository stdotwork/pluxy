// The format Oh My Pi itself writes (docs/session.md of can1357/oh-my-pi): session files each beginning with
// the 256-byte `title` line, then the header and the entries.

import { mkdirSync, utimesSync, writeFileSync } from "node:fs";
import { join } from "node:path";

export const OMP_ID = "pluxy/usage-omp";

export interface Shared {
  now: number;
  offsets: number[][];
  days: string[];
  others: { id: string; label: string; status: string; total: number; active_days: number }[];
}

type T = [number, number, number, number, number, number, number];
function t(v: T) {
  const [input, output, cache_read, cache_write, reasoning, total, samples] = v;
  return { input, output, cache_read, cache_write, reasoning, total, samples };
}
const Z: T = [0, 0, 0, 0, 0, 0, 0];

const C_TITLE = "CANARY-OMP-TITLE-4c1e";
const C_CWD = "CANARY-OMP-CWD-9a07";
const C_ONE = "CANARY-OMP-PROMPT-ONE-e3b5";
const C_REPLY = "CANARY-OMP-REPLY-1d68";
const C_TWO = "CANARY-OMP-PROMPT-TWO-72fa";
const C_TOOL = "CANARY-OMP-TOOL-OUTPUT-b904";
const C_THREE = "CANARY-OMP-PROMPT-THREE-0c5d";
const C_KEY = "CANARY-OMP-KEY-58ae";
const C_ADDED = "CANARY-OMP-PROMPT-ADDED-d4f3";
const C_FOLDER = "CANARY-OMP-FOLDER-7e2a";
export const OMP_CANARIES = [
  C_TITLE,
  C_CWD,
  C_ONE,
  C_REPLY,
  C_TWO,
  C_TOOL,
  C_THREE,
  C_KEY,
  C_ADDED,
  C_FOLDER,
];

const ONE = `-work-alpha-${C_FOLDER}/2026-11-09T21-00-00-000Z_019c0000-0000-7000-8000-000000000001.jsonl`;
const TWO = `-work-beta-${C_FOLDER}/2026-11-10T09-00-00-000Z_019c0000-0000-7000-8000-000000000002.jsonl`;
const THREE = `-work-gamma-${C_FOLDER}/2026-11-04T10-00-00-000Z_019c0000-0000-7000-8000-000000000003.jsonl`;
const FORK = `-work-alpha-fork-${C_FOLDER}/2026-11-10T13-00-00-000Z_019c0000-0000-7000-8000-000000000005.jsonl`;
const FOUR = `-work-delta-${C_FOLDER}/2026-11-10T11-00-00-000Z_019c0000-0000-7000-8000-000000000004.jsonl`;

const titleSlot = JSON.stringify({ type: "title", title: C_TITLE, titleSource: "user" }).padEnd(255, " ");
const header = (at: string, id: string) =>
  JSON.stringify({
    type: "session",
    version: 3,
    id,
    timestamp: at,
    cwd: `/home/${C_CWD}`,
    title: C_TITLE,
    providerPromptCacheKey: C_KEY,
  });

let n = 0;
const entry = (at: string, type: string, body: object) =>
  JSON.stringify({ type, id: (++n).toString(16).padStart(8, "0"), parentId: null, timestamp: at, ...body });
const user = (at: string, text: string) =>
  entry(at, "message", { message: { role: "user", content: text, timestamp: Date.parse(at) } });
const cost = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0.5 };
const assistant = (at: string, model: string, usage: object, text = "done") =>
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
    },
  });
const modelUsage = (at: string, model: string, usage: object) =>
  entry(at, "model_usage", {
    purpose: "title",
    role: "smol",
    api: "openai-responses",
    provider: "openai",
    model,
    usage: { ...usage, cost },
    stopReason: "stop",
  });

const ONE_OLD = [
  titleSlot,
  header("2026-11-09T21:00:00.000Z", "019c0000-0000-7000-8000-000000000001"),
  user("2026-11-09T21:00:01.000Z", C_ONE),
  assistant(
    "2026-11-09T21:10:00.000Z",
    "claude-sonnet-4-5",
    { input: 100, output: 50, cacheRead: 30, cacheWrite: 20, totalTokens: 200 },
    C_REPLY,
  ),
  assistant("2026-11-09T22:20:00.000Z", "claude-sonnet-4-5", {
    input: 10,
    output: 25,
    cacheRead: 40,
    cacheWrite: 0,
    reasoningTokens: 5,
    totalTokens: 75,
  }),
  entry("2026-11-09T22:20:05.000Z", "message", {
    message: { role: "toolResult", toolName: "bash", content: [{ type: "text", text: C_TOOL }] },
  }),
];
const ONE_NEW = [
  ...ONE_OLD,
  assistant("2026-11-10T08:05:00.000Z", "gpt-5.5", {
    input: 40,
    output: 10,
    cacheRead: 50,
    cacheWrite: 0,
    totalTokens: 120,
    orchestration: { input: 20 },
  }),
];
const TWO_LINES = [
  titleSlot,
  header("2026-11-10T09:00:00.000Z", "019c0000-0000-7000-8000-000000000002"),
  user("2026-11-10T09:00:01.000Z", C_TWO),
  modelUsage("2026-11-10T09:15:00.000Z", "gpt-5.5-mini", {
    input: 700,
    output: 100,
    cacheRead: 300,
    cacheWrite: 0,
    reasoningTokens: 20,
    totalTokens: 1100,
  }),
  entry("2026-11-10T09:40:00.000Z", "message", {
    message: {
      role: "toolResult",
      toolName: "task",
      content: [{ type: "text", text: C_TOOL }],
      details: {
        usage: { input: 9999, output: 9999, cacheRead: 9999, cacheWrite: 9999, totalTokens: 39996 },
      },
    },
  }),
];
const TWO_APPEND = [
  assistant("2026-11-10T12:20:00.000Z", "gpt-5.5-mini", {
    input: 400,
    output: 100,
    cacheRead: 100,
    cacheWrite: 0,
    reasoningTokens: 30,
    totalTokens: 600,
  }),
];
const THREE_LINES = [
  titleSlot,
  header("2026-11-04T10:00:00.000Z", "019c0000-0000-7000-8000-000000000003"),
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
  titleSlot,
  header("2026-11-10T13:00:00.000Z", "019c0000-0000-7000-8000-000000000005"),
  ...ONE_NEW.slice(2),
  assistant("2026-11-10T13:05:00.000Z", "gpt-5.5-mini", {
    input: 200,
    output: 50,
    cacheRead: 100,
    cacheWrite: 0,
    totalTokens: 350,
  }),
];
const FOUR_LINES = [
  titleSlot,
  header("2026-11-10T11:00:00.000Z", "019c0000-0000-7000-8000-000000000004"),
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

export function ompHome(home: string) {
  const agent = join(home, ".omp", "agent", "sessions");
  const plain = join(home, ".omp", "sessions");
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

export function ompExpected(s: Shared) {
  const sources = (total: number, status: string) =>
    [...s.others, { id: OMP_ID, label: "Oh My Pi", status, total, active_days: 3 }].sort(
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
      input: { range: "7d", granularity: "day", sources: [OMP_ID], offsets: s.offsets, now: s.now },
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
        by_source: { keys: [OMP_ID], values: days(1200, 200, day10[5]).map((v) => [v]) },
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
    [950, 185, 490, 0, 25, 1645, 4],
    [2050, 435, 520, 20, 25, 3045, 6],
    [
      ["claude-sonnet-4-5", [1200, 0, 0, 0, 0, 200, 75]],
      ["gpt-5.5-mini", [0, 0, 0, 0, 0, 0, 1450]],
      ["gpt-5.5", [0, 0, 0, 0, 0, 0, 120]],
    ],
    "active",
    { "2:12": 1200, "0:23": 200, "1:0": 75, "1:10": 120, "1:11": 1100, "1:15": 350 },
  );
  const after = (status: string) =>
    report(
      [1350, 285, 590, 0, 55, 2245, 5],
      [2450, 535, 620, 20, 55, 3645, 7],
      [
        ["gpt-5.5-mini", [0, 0, 0, 0, 0, 0, 2050]],
        ["claude-sonnet-4-5", [1200, 0, 0, 0, 0, 200, 75]],
        ["gpt-5.5", [0, 0, 0, 0, 0, 0, 120]],
      ],
      status,
      { "2:12": 1200, "0:23": 200, "1:0": 75, "1:10": 120, "1:11": 1100, "1:14": 600, "1:15": 350 },
    );
  return { first: [first], after: [after("active")], disabled: [after("archived")] };
}
