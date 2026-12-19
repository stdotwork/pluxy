import { Database } from "bun:sqlite";
import { spawnSync } from "node:child_process";
import { generateKeyPairSync, type KeyObject } from "node:crypto";
import {
  chmodSync,
  copyFileSync,
  cpSync,
  existsSync,
  mkdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { native, PAGE_SCRIPT, pack as packPackage, summary } from "./routing";
import { HERMES_CANARIES, HERMES_ID, hermesExpected, hermesHome } from "./usage-hermes";
import { OMP_CANARIES, OMP_ID, ompExpected, ompHome } from "./usage-omp";
import { PI_CANARIES, PI_ID, piExpected, piHome } from "./usage-pi";

export const HUB_ID = "pluxy/agent-usage";
export const PARSER_ID = "pluxy/usage-fixture";
export const PEER_ID = "pluxy/usage-peer";
export const CODEX_ID = "pluxy/usage-codex";
const PEER_ITEMS = ["usage", "positive", "control"];

export interface Usage {
  registries: { name: string; url: string }[];
  nonce: string;
  canaries: string[];
}

function rec(
  ts: number,
  model: string,
  input: number,
  output: number,
  more: Record<string, number | string> = {},
): string {
  return JSON.stringify({ ts, model, input, output, ...more });
}

const A = [
  rec(1794258600, "Model-X", 100, 50, { id: "m1", cache_read: 30, cache_write: 20 }),
  rec(1794262800, "model-x", 10, 5, { id: "m2", reasoning: 3 }),
  rec(1794258600, "Model-X", 9999, 9999, { id: "m1" }),
  rec(1794297900, "vendor/Model-Y", 40, 10, { id: "m3", cache_read: 50, total: 120 }),
];
const B = [rec(1793786400, "model-y", 1000, 200), "not JSON", rec(1790848800, "model-x", 7, 3)];
const APPEND = [
  rec(1794315540, "model-x", 1, 1, { id: "m4" }),
  rec(1794262800, "model-x", 50, 50, { id: "m2" }),
];
const ADD = [rec(1794114000, "Model-Z", 3, 2, { cache_write: 5 })];
const PAUSE = [
  rec(1794042000, "model-x", 500, 500),
  JSON.stringify({ pause: 120000 }),
  rec(1794045600, "model-x", 1, 1),
];

const NOW = 1794317400;
const OFFSETS = [[0, 120]];

type T = [number, number, number, number, number, number, number];
function t(v: T) {
  const [input, output, cache_read, cache_write, reasoning, total, samples] = v;
  return { input, output, cache_read, cache_write, reasoning, total, samples };
}
const Z: T = [0, 0, 0, 0, 0, 0, 0];
const DAYS = [
  "2026-11-04",
  "2026-11-05",
  "2026-11-06",
  "2026-11-07",
  "2026-11-08",
  "2026-11-09",
  "2026-11-10",
];
const HOURS = Array.from({ length: 16 }, (_, h) => `2026-11-10T${String(h).padStart(2, "0")}`);

function expected() {
  const source = (total: number, days: number, status: string) => [
    { id: PARSER_ID, label: "Fixture", status, total, active_days: days },
  ];
  const calendar = (extra: Record<string, number>) => ({
    start: "2025-11-10",
    days: 366,
    nonzero: { "2026-10-01": 10, "2026-11-04": 1200, "2026-11-09": 200, ...extra },
  });
  const sevenDays = (input: object) => ({
    range: "7d",
    granularity: "day",
    sources: [],
    offsets: OFFSETS,
    now: NOW,
    ...input,
  });
  const first = {
    input: sevenDays({}),
    output: {
      range: "7d",
      granularity: "day",
      buckets: DAYS,
      totals: t([1150, 265, 80, 20, 3, 1535, 4]),
      previous: t(Z),
      active_days: 3,
      series: [
        t([1000, 200, 0, 0, 0, 1200, 1]),
        t(Z),
        t(Z),
        t(Z),
        t(Z),
        t([100, 50, 30, 20, 0, 200, 1]),
        t([50, 15, 50, 0, 3, 135, 2]),
      ],
      by_source: { keys: [PARSER_ID], values: [[1200], [0], [0], [0], [0], [200], [135]] },
      by_model: {
        keys: ["model-y", "model-x"],
        values: [
          [1200, 0],
          [0, 0],
          [0, 0],
          [0, 0],
          [0, 0],
          [0, 200],
          [120, 15],
        ],
      },
      models: [
        { model: "model-y", total: 1320 },
        { model: "model-x", total: 215 },
      ],
      sources: source(1535, 3, "active"),
      calendar: calendar({ "2026-11-10": 135 }),
      hours: { "2:12": 1200, "0:23": 200, "1:0": 15, "1:10": 120 },
    },
  };
  const sevenAfter = (status: string) => ({
    input: sevenDays({}),
    output: {
      range: "7d",
      granularity: "day",
      buckets: DAYS,
      totals: t([1154, 268, 80, 25, 3, 1547, 6]),
      previous: t(Z),
      active_days: 4,
      series: [
        t([1000, 200, 0, 0, 0, 1200, 1]),
        t(Z),
        t(Z),
        t(Z),
        t([3, 2, 0, 5, 0, 10, 1]),
        t([100, 50, 30, 20, 0, 200, 1]),
        t([51, 16, 50, 0, 3, 137, 3]),
      ],
      by_source: { keys: [PARSER_ID], values: [[1200], [0], [0], [0], [10], [200], [137]] },
      by_model: {
        keys: ["model-y", "model-x", "model-z"],
        values: [
          [1200, 0, 0],
          [0, 0, 0],
          [0, 0, 0],
          [0, 0, 0],
          [0, 0, 10],
          [0, 200, 0],
          [120, 17, 0],
        ],
      },
      models: [
        { model: "model-y", total: 1320 },
        { model: "model-x", total: 217 },
        { model: "model-z", total: 10 },
      ],
      sources: source(1547, 4, status),
      calendar: calendar({ "2026-11-08": 10, "2026-11-10": 137 }),
      hours: { "2:12": 1200, "0:23": 200, "1:0": 15, "1:10": 120, "1:14": 2, "6:7": 10 },
    },
  });
  const today = (status: string) => {
    const series = HOURS.map(() => t(Z));
    series[0] = t([10, 5, 0, 0, 3, 15, 1]);
    series[10] = t([40, 10, 50, 0, 0, 120, 1]);
    series[14] = t([1, 1, 0, 0, 0, 2, 1]);
    const byModel = HOURS.map(() => [0, 0]);
    byModel[0] = [0, 15];
    byModel[10] = [120, 0];
    byModel[14] = [0, 2];
    return {
      input: { range: "today", sources: [PARSER_ID], offsets: OFFSETS, now: NOW },
      output: {
        range: "today",
        granularity: "hour",
        buckets: HOURS,
        totals: t([51, 16, 50, 0, 3, 137, 3]),
        previous: t(Z),
        active_days: 1,
        series,
        by_source: { keys: [PARSER_ID], values: series.map((s) => [s.total]) },
        by_model: { keys: ["model-y", "model-x"], values: byModel },
        models: [
          { model: "model-y", total: 120 },
          { model: "model-x", total: 17 },
        ],
        sources: source(137, 1, status),
        calendar: calendar({ "2026-11-08": 10, "2026-11-10": 137 }),
        hours: { "2:12": 1200, "0:23": 200, "1:0": 15, "1:10": 120, "1:14": 2, "6:7": 10 },
      },
    };
  };
  return {
    first: [first],
    second: [sevenAfter("active"), today("active")],
    cancelled: [sevenAfter("archived"), today("archived")],
  };
}

const C_ONE = "CANARY-PROMPT-ONE-7f3a";
const C_REPLY = "CANARY-REPLY-ONE-2b91";
const C_TWO = "CANARY-PROMPT-TWO-c04d";
const C_THREE = "CANARY-PROMPT-THREE-58e6";
const C_FOUR = "CANARY-PROMPT-FOUR-a1d7";
const C_FIVE = "CANARY-PROMPT-FIVE-93bc";
const C_CWD = "CANARY-CWD-d2e8";
const C_KEY = "CANARY-KEY-6f10";
const CODEX_CANARIES = [C_ONE, C_REPLY, C_TWO, C_THREE, C_FOUR, C_FIVE, C_CWD, C_KEY];
const S1 = "rollout-2026-11-09T21-00-00-0198a000-0000-7000-8000-000000000001.jsonl";
const S2 = "rollout-2026-11-10T08-00-00-0198a000-0000-7000-8000-000000000002.jsonl";
const S3 = "rollout-2026-11-10T10-00-00-0198a000-0000-7000-8000-000000000003.jsonl";

function line(timestamp: string, type: string, payload: object): string {
  return JSON.stringify({ timestamp, type, payload });
}
const meta = (at: string, id: string) =>
  line(at, "session_meta", {
    id,
    cwd: `/home/${C_CWD}`,
    originator: "codex_cli_rs",
    cli_version: "0.99.0",
    instructions: `${C_KEY}`,
  });
const context = (at: string, model: string) =>
  line(at, "turn_context", { cwd: `/home/${C_CWD}`, model, effort: "high", summary: "auto" });
const message = (at: string, role: string, text: string) =>
  line(at, "response_item", {
    type: "message",
    role,
    content: [{ type: role === "user" ? "input_text" : "output_text", text }],
  });
const count = (at: string, input: number, cached: number, output: number, reasoning: number) => {
  const usage = {
    input_tokens: input,
    cached_input_tokens: cached,
    output_tokens: output,
    reasoning_output_tokens: reasoning,
    total_tokens: input + output,
  };
  return line(at, "event_msg", {
    type: "token_count",
    info: { total_token_usage: usage, last_token_usage: usage, model_context_window: 272000 },
    rate_limits: { primary: null, secondary: null },
  });
};
const FIRST_COUNT = line("2026-11-09T21:00:03.000Z", "event_msg", {
  type: "token_count",
  info: null,
  rate_limits: { primary: null, secondary: null },
});

const CODEX_S1 = [
  meta("2026-11-09T21:00:00.000Z", "0198a000-0000-7000-8000-000000000001"),
  context("2026-11-09T21:00:01.000Z", "gpt-5.5-codex"),
  message("2026-11-09T21:00:02.000Z", "user", C_ONE),
  FIRST_COUNT,
  message("2026-11-09T21:09:58.000Z", "assistant", C_REPLY),
  count("2026-11-09T21:10:00.000Z", 1000, 200, 300, 50),
  count("2026-11-09T21:10:05.000Z", 1000, 200, 300, 50),
  context("2026-11-09T22:20:00.000Z", "gpt-5.5-codex"),
  message("2026-11-09T22:20:01.000Z", "user", C_TWO),
  count("2026-11-09T22:30:00.000Z", 2500, 700, 600, 150),
];
const CODEX_S2 = [
  meta("2026-11-10T08:00:00.000Z", "0198a000-0000-7000-8000-000000000002"),
  context("2026-11-10T08:00:01.000Z", "GPT-5.5"),
  message("2026-11-10T08:00:02.000Z", "user", C_THREE),
  count("2026-11-10T08:05:00.000Z", 400, 100, 50, 0),
  context("2026-11-10T09:00:00.000Z", "gpt-5.5-mini"),
  count("2026-11-10T09:15:00.000Z", 1400, 400, 150, 20),
];
const CODEX_S2_APPEND = [
  message("2026-11-10T12:19:00.000Z", "user", C_FOUR),
  count("2026-11-10T12:20:00.000Z", 1900, 500, 250, 50),
];
const CODEX_S3 = [
  meta("2026-11-10T10:00:00.000Z", "0198a000-0000-7000-8000-000000000003"),
  context("2026-11-10T10:00:01.000Z", "gpt-5.5-codex"),
  message("2026-11-10T10:00:02.000Z", "user", C_FIVE),
  count("2026-11-10T10:30:00.000Z", 600, 100, 80, 10),
  count("2026-11-10T11:10:00.000Z", 900, 150, 120, 20),
];
const CODEX_S3_KEPT = 4;

function codexHome(home: string) {
  const sessions = join(home, ".codex", "sessions");
  const archived = join(home, ".codex", "archived_sessions");
  mkdirSync(join(sessions, "2026", "11", "09"), { recursive: true });
  mkdirSync(join(sessions, "2026", "11", "10"), { recursive: true });
  mkdirSync(archived, { recursive: true });
  const s1 = join(sessions, "2026", "11", "09", S1);
  writeFileSync(s1, `${CODEX_S1.join("\n")}\n`);
  writeFileSync(join(sessions, "2026", "11", "10", S2), `${CODEX_S2.join("\n")}\n`);
  writeFileSync(join(sessions, "2026", "11", "10", S3), `${CODEX_S3.join("\n")}\n`);
  copyFileSync(s1, join(archived, S1));
  return {
    append: { path: join(sessions, "2026", "11", "10", S2), lines: CODEX_S2_APPEND },
    rewind: { path: join(sessions, "2026", "11", "10", S3), keep: CODEX_S3_KEPT },
  };
}

function codexExpected() {
  const sources = (total: number) => [
    { id: CODEX_ID, label: "Codex", status: "active", total, active_days: 2 },
    { id: PARSER_ID, label: "Fixture", status: "archived", total: 1547, active_days: 4 },
  ];
  const report = (
    day10: T,
    totals: T,
    models: [string, number, number][],
    total: number,
    hours: Record<string, number>,
  ) => ({
    input: {
      range: "7d",
      granularity: "day",
      sources: [CODEX_ID],
      offsets: OFFSETS,
      now: NOW,
    },
    output: {
      range: "7d",
      granularity: "day",
      buckets: DAYS,
      totals: t(totals),
      previous: t(Z),
      active_days: 2,
      series: [t(Z), t(Z), t(Z), t(Z), t(Z), t([800, 300, 200, 0, 50, 1300, 2]), t(day10)],
      by_source: {
        keys: [CODEX_ID],
        values: [[0], [0], [0], [0], [0], [1300], [day10[5]]],
      },
      by_model: {
        keys: models.map((m) => m[0]),
        values: [
          ...[0, 0, 0, 0, 0].map(() => models.map(() => 0)),
          models.map((m) => (m[0] === "gpt-5.5-codex" ? 1300 : 0)),
          models.map((m) => m[2]),
        ],
      },
      models: models.map((m) => ({ model: m[0], total: m[1] })),
      sources: sources(total),
      calendar: {
        start: "2025-11-10",
        days: 366,
        nonzero: { "2026-11-09": 1300, "2026-11-10": day10[5] },
      },
      hours,
    },
  });
  return {
    first: [
      report(
        [2750, 570, 1050, 0, 140, 4370, 5],
        [3550, 870, 1250, 0, 190, 5670, 7],
        [
          ["gpt-5.5-codex", 4120, 2820],
          ["gpt-5.5-mini", 1100, 1100],
          ["gpt-5.5", 450, 450],
        ],
        5670,
        { "0:23": 1300, "1:0": 1800, "1:10": 450, "1:11": 1100, "1:12": 680, "1:13": 340 },
      ),
    ],
    after: [
      report(
        [2900, 630, 1100, 0, 160, 4630, 5],
        [3700, 930, 1300, 0, 210, 5930, 7],
        [
          ["gpt-5.5-codex", 3780, 2480],
          ["gpt-5.5-mini", 1700, 1700],
          ["gpt-5.5", 450, 450],
        ],
        5930,
        { "0:23": 1300, "1:0": 1800, "1:10": 450, "1:11": 1100, "1:12": 680, "1:14": 600 },
      ),
    ],
  };
}

const L_ONE = "CANARY-CLAUDE-PROMPT-ONE-4b2e";
const L_TWO = "CANARY-CLAUDE-PROMPT-TWO-e5b8";
const L_THREE = "CANARY-CLAUDE-PROMPT-THREE-1f94";
const L_FOUR = "CANARY-CLAUDE-PROMPT-FOUR-58c1";
const L_REPLY = "CANARY-CLAUDE-REPLY-9a61";
const L_THINK = "CANARY-CLAUDE-THINKING-0c3f";
const L_TOOL = "CANARY-CLAUDE-TOOL-RESULT-77d0";
const L_SUMMARY = "CANARY-CLAUDE-SUMMARY-a3c2";
const L_CWD = "CANARY-CLAUDE-CWD-6d1b";
const M_A1 = "msg_01CANARYa1Hq7Vb2Lk";
const M_A2 = "msg_01CANARYa2Rt5Wm9Pz";
const M_B1 = "msg_01CANARYb1Xc3Nd8Qs";
const M_B2 = "msg_01CANARYb2Ju6Fe4Ty";
const M_C1 = "msg_01CANARYc1Gw2Kp7Mr";
const R_A1 = "req_011CANARYa1Zx8Bn3Vq";
const R_A2 = "req_011CANARYa2Lm4Cs9Wd";
const R_B1 = "req_011CANARYb1Pq6Dt2Xe";
const R_B2 = "req_011CANARYb2Hy5Fu7Rg";
const R_C1 = "req_011CANARYc1Kj3Gv8Sh";
const CLAUDE_CANARIES = [
  L_ONE,
  L_TWO,
  L_THREE,
  L_FOUR,
  L_REPLY,
  L_THINK,
  L_TOOL,
  L_SUMMARY,
  L_CWD,
  M_A1,
  M_A2,
  M_B1,
  M_B2,
  M_C1,
  R_A1,
  R_A2,
  R_B1,
  R_B2,
  R_C1,
];
const CLAUDE_ID = "pluxy/usage-claude";
const SA = "5a1f0c3e-2b4d-4e6f-8a9b-0c1d2e3f4a01";
const SB = "5a1f0c3e-2b4d-4e6f-8a9b-0c1d2e3f4a02";
const SC = "5a1f0c3e-2b4d-4e6f-8a9b-0c1d2e3f4a03";
const CWD_ONE = `/home/${L_CWD}/proj`;
const CWD_TWO = "/home/user/notes";
const project = (cwd: string) => cwd.replace(/[^A-Za-z0-9]/g, "-");

const claudeUser = (session: string, cwd: string, at: string, content: unknown) =>
  JSON.stringify({
    parentUuid: null,
    isSidechain: false,
    userType: "external",
    cwd,
    sessionId: session,
    version: "2.1.30",
    gitBranch: "main",
    type: "user",
    message: { role: "user", content },
    uuid: `u-${session.slice(-2)}-${at}`,
    timestamp: at,
  });
const claudeBlock = (
  session: string,
  cwd: string,
  at: string,
  id: string,
  request: string | null,
  model: string,
  block: object,
  u: [number, number, number, number],
) =>
  JSON.stringify({
    parentUuid: null,
    isSidechain: false,
    userType: "external",
    cwd,
    sessionId: session,
    version: "2.1.30",
    gitBranch: "main",
    message: {
      id,
      type: "message",
      role: "assistant",
      model,
      content: [block],
      stop_reason: null,
      stop_sequence: null,
      usage: {
        input_tokens: u[0],
        cache_creation_input_tokens: u[1],
        cache_read_input_tokens: u[2],
        output_tokens: u[3],
        cache_creation: { ephemeral_5m_input_tokens: u[1], ephemeral_1h_input_tokens: 0 },
        service_tier: "standard",
      },
    },
    ...(request ? { requestId: request } : {}),
    type: "assistant",
    uuid: `a-${session.slice(-2)}-${at}`,
    timestamp: at,
  });
const TEXT = { type: "text", text: L_REPLY };
const TOOL_USE = { type: "tool_use", id: "toolu_01", name: "Read", input: { file_path: `${CWD_ONE}/a.txt` } };

const history = (s: string) => [
  claudeUser(s, CWD_ONE, "2026-11-09T21:50:00.000Z", L_ONE),
  claudeBlock(
    s,
    CWD_ONE,
    "2026-11-09T21:55:00.000Z",
    M_A1,
    R_A1,
    "claude-sonnet-4-5",
    { type: "thinking", thinking: L_THINK, signature: "c2ln" },
    [10, 200, 1000, 50],
  ),
  claudeBlock(
    s,
    CWD_ONE,
    "2026-11-09T21:55:01.000Z",
    M_A1,
    R_A1,
    "claude-sonnet-4-5",
    TEXT,
    [10, 200, 1000, 50],
  ),
  claudeBlock(
    s,
    CWD_ONE,
    "2026-11-09T21:55:02.000Z",
    M_A1,
    R_A1,
    "claude-sonnet-4-5",
    TOOL_USE,
    [10, 200, 1000, 60],
  ),
  claudeUser(s, CWD_ONE, "2026-11-09T22:10:00.000Z", [
    { type: "tool_result", tool_use_id: "toolu_01", content: L_TOOL },
  ]),
  claudeBlock(
    s,
    CWD_ONE,
    "2026-11-09T22:20:00.000Z",
    M_A2,
    R_A2,
    "claude-sonnet-4-5",
    TEXT,
    [5, 0, 1500, 40],
  ),
];
const CLAUDE_A = [
  ...history(SA),
  claudeBlock(
    SA,
    CWD_ONE,
    "2026-11-09T22:25:00.000Z",
    "6c0e5f2a-1b3d-4c5e-8f70-a1b2c3d4e5f6",
    null,
    "<synthetic>",
    { type: "text", text: "No response requested." },
    [0, 0, 0, 0],
  ),
  JSON.stringify({ type: "summary", summary: L_SUMMARY, leafUuid: `a-01-2026-11-09T22:20:00.000Z` }),
];
const CLAUDE_B = [
  ...history(SB),
  claudeUser(SB, CWD_ONE, "2026-11-10T09:00:00.000Z", L_THREE),
  claudeBlock(
    SB,
    CWD_ONE,
    "2026-11-10T09:01:00.000Z",
    M_B1,
    R_B1,
    "claude-opus-4-5",
    TEXT,
    [20, 300, 2000, 100],
  ),
  claudeBlock(
    SB,
    CWD_ONE,
    "2026-11-10T09:01:01.000Z",
    M_B1,
    R_B1,
    "claude-opus-4-5",
    TOOL_USE,
    [20, 300, 2000, 100],
  ),
];
const CLAUDE_B_APPEND = [
  claudeUser(SB, CWD_ONE, "2026-11-10T11:59:00.000Z", L_FOUR),
  claudeBlock(SB, CWD_ONE, "2026-11-10T12:00:00.000Z", M_B2, R_B2, "claude-opus-4-5", TEXT, [1, 10, 3000, 9]),
];
const CLAUDE_C = [
  claudeUser(SC, CWD_TWO, "2026-11-10T11:29:00.000Z", L_TWO),
  claudeBlock(
    SC,
    CWD_TWO,
    "2026-11-10T11:30:00.000Z",
    M_C1,
    R_C1,
    "claude-haiku-4-5",
    TEXT,
    [100, 0, 0, 200],
  ),
];

function claudeHome(home: string) {
  const one = join(home, ".claude", "projects", project(CWD_ONE));
  const two = join(home, ".claude", "projects", project(CWD_TWO));
  mkdirSync(one, { recursive: true });
  mkdirSync(two, { recursive: true });
  writeFileSync(join(one, `${SA}.jsonl`), `${CLAUDE_A.join("\n")}\n`);
  writeFileSync(join(one, `${SB}.jsonl`), `${CLAUDE_B.join("\n")}\n`);
  writeFileSync(join(two, `${SC}.jsonl`), `${CLAUDE_C.join("\n")}\n`);
  return { append: { path: join(one, `${SB}.jsonl`), lines: CLAUDE_B_APPEND } };
}

function claudeExpected() {
  const fixture = { id: PARSER_ID, label: "Fixture", status: "archived", total: 1547, active_days: 4 };
  const codex = { id: CODEX_ID, label: "Codex", status: "active", total: 5930, active_days: 2 };
  const claude = (total: number) => ({
    id: CLAUDE_ID,
    label: "Claude Code",
    status: "active",
    total,
    active_days: 2,
  });
  const zero = [0, 1, 2, 3, 4].map(() => t(Z));
  const calendar = (nonzero: Record<string, number>) => ({ start: "2025-11-10", days: 366, nonzero });
  const input = (sources: string[], offsets: number[][]) => ({
    range: "7d",
    granularity: "day",
    sources,
    offsets,
    now: NOW,
  });
  const out = (o: object) => ({
    range: "7d",
    granularity: "day",
    buckets: DAYS,
    previous: t(Z),
    active_days: 2,
    ...o,
  });
  return {
    first: [
      {
        name: "Claude Code alone",
        input: input([CLAUDE_ID], OFFSETS),
        output: out({
          totals: t([135, 400, 4500, 500, 0, 5535, 5]),
          series: [...zero, t([10, 60, 1000, 200, 0, 1270, 1]), t([125, 340, 3500, 300, 0, 4265, 4])],
          by_source: { keys: [CLAUDE_ID], values: [[0], [0], [0], [0], [0], [1270], [4265]] },
          by_model: {
            keys: ["claude-sonnet-4-5", "claude-opus-4-5", "claude-haiku-4-5"],
            values: [...[0, 1, 2, 3, 4].map(() => [0, 0, 0]), [1270, 0, 0], [1545, 2420, 300]],
          },
          models: [
            { model: "claude-sonnet-4-5", total: 2815 },
            { model: "claude-opus-4-5", total: 2420 },
            { model: "claude-haiku-4-5", total: 300 },
          ],
          sources: [codex, claude(5535), fixture],
          calendar: calendar({ "2026-11-09": 1270, "2026-11-10": 4265 }),
          hours: { "0:23": 1270, "1:0": 1545, "1:11": 2420, "1:13": 300 },
        }),
      },
      {
        name: "Claude Code and Codex",
        input: input([CLAUDE_ID, CODEX_ID], OFFSETS),
        output: out({
          totals: t([3835, 1330, 5800, 500, 210, 11465, 12]),
          series: [...zero, t([810, 360, 1200, 200, 50, 2570, 3]), t([3025, 970, 4600, 300, 160, 8895, 9])],
          by_source: {
            keys: [CODEX_ID, CLAUDE_ID],
            values: [
              [0, 0],
              [0, 0],
              [0, 0],
              [0, 0],
              [0, 0],
              [1300, 1270],
              [4630, 4265],
            ],
          },
          by_model: {
            keys: [
              "gpt-5.5-codex",
              "claude-sonnet-4-5",
              "claude-opus-4-5",
              "gpt-5.5-mini",
              "gpt-5.5",
              "claude-haiku-4-5",
            ],
            values: [
              ...[0, 1, 2, 3, 4].map(() => [0, 0, 0, 0, 0, 0]),
              [1300, 1270, 0, 0, 0, 0],
              [2480, 1545, 2420, 1700, 450, 300],
            ],
          },
          models: [
            { model: "gpt-5.5-codex", total: 3780 },
            { model: "claude-sonnet-4-5", total: 2815 },
            { model: "claude-opus-4-5", total: 2420 },
            { model: "gpt-5.5-mini", total: 1700 },
            { model: "gpt-5.5", total: 450 },
            { model: "claude-haiku-4-5", total: 300 },
          ],
          sources: [codex, claude(5535), fixture],
          calendar: calendar({ "2026-11-09": 2570, "2026-11-10": 8895 }),
          hours: {
            "0:23": 2570,
            "1:0": 3345,
            "1:10": 450,
            "1:11": 3520,
            "1:12": 680,
            "1:13": 300,
            "1:14": 600,
          },
        }),
      },
      {
        name: "Claude Code at -05:00",
        input: input([CLAUDE_ID], [[0, -300]]),
        output: out({
          totals: t([135, 400, 4500, 500, 0, 5535, 5]),
          series: [...zero, t([15, 100, 2500, 200, 0, 2815, 3]), t([120, 300, 2000, 300, 0, 2720, 2])],
          by_source: { keys: [CLAUDE_ID], values: [[0], [0], [0], [0], [0], [2815], [2720]] },
          by_model: {
            keys: ["claude-sonnet-4-5", "claude-opus-4-5", "claude-haiku-4-5"],
            values: [...[0, 1, 2, 3, 4].map(() => [0, 0, 0]), [2815, 0, 0], [0, 2420, 300]],
          },
          models: [
            { model: "claude-sonnet-4-5", total: 2815 },
            { model: "claude-opus-4-5", total: 2420 },
            { model: "claude-haiku-4-5", total: 300 },
          ],
          sources: [codex, claude(5535), fixture],
          calendar: calendar({ "2026-11-09": 2815, "2026-11-10": 2720 }),
          hours: { "0:16": 1270, "0:17": 1545, "1:4": 2420, "1:6": 300 },
        }),
      },
    ],
    after: [
      {
        name: "Claude Code alone, the branch grown",
        input: input([CLAUDE_ID], OFFSETS),
        output: out({
          totals: t([136, 409, 7500, 510, 0, 8555, 6]),
          series: [...zero, t([10, 60, 1000, 200, 0, 1270, 1]), t([126, 349, 6500, 310, 0, 7285, 5])],
          by_source: { keys: [CLAUDE_ID], values: [[0], [0], [0], [0], [0], [1270], [7285]] },
          by_model: {
            keys: ["claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5"],
            values: [...[0, 1, 2, 3, 4].map(() => [0, 0, 0]), [0, 1270, 0], [5440, 1545, 300]],
          },
          models: [
            { model: "claude-opus-4-5", total: 5440 },
            { model: "claude-sonnet-4-5", total: 2815 },
            { model: "claude-haiku-4-5", total: 300 },
          ],
          sources: [claude(8555), codex, fixture],
          calendar: calendar({ "2026-11-09": 1270, "2026-11-10": 7285 }),
          hours: { "0:23": 1270, "1:0": 1545, "1:11": 2420, "1:13": 300, "1:14": 3020 },
        }),
      },
    ],
  };
}

const OPENCODE_ID = "pluxy/usage-opencode";
const OS1 = "ses_7c1e0a2b4d6fOpenCodeOneA1";
const OS2 = "ses_7c1e0a2b4d6fOpenCodeTwoB2";
const OS3 = "ses_7c1e0a2b4d6fOpenCodeForkC3";
const OJ1 = "msg_7c1e0a2b5e01JsonAndDbJ1";
const OU1 = "msg_7c1e0a2b5e00UserOneU1";
const OU2 = "msg_7c1e0a2b5e10UserTwoU2";
const OA1 = "msg_7c1e0a2b5e11AssistantA1";
const OC1 = "msg_7c1e0a2b5e12CompactionC1";
const OF1 = "msg_7c1e0a2b5e20ForkOwnF1";
const OA2 = "msg_7c1e0a2b5e13AppendedA2";
const fork = (seq: number) => `msg_7c1e0a2b5e1fForkEvent_${seq}`;
const O_P1 = "opencode-canary-prompt-one-2b81";
const O_P2 = "opencode-canary-prompt-two-91c4";
const O_TITLE = "opencode-canary-title-5e0d";
const O_SUMMARY = "opencode-canary-summary-a7f3";
const O_CWD = "opencode-canary-folder-c06b";
const O_REPLY = "opencode-canary-reply-text-3d2e";
const OPENCODE_CANARIES = [
  O_P1,
  O_P2,
  O_TITLE,
  O_SUMMARY,
  O_CWD,
  O_REPLY,
  OS1,
  OS2,
  OS3,
  OJ1,
  OA1,
  OC1,
  OF1,
  OA2,
];
const ms = (iso: string) => Date.parse(iso);
const otokens = (input: number, output: number, reasoning: number, read: number, write: number) => ({
  input,
  output,
  reasoning,
  cache: { read, write },
});

const J1_AT = ms("2026-11-09T21:40:00.000Z");
const J1_TOKENS = otokens(100, 40, 10, 500, 50);
const j1v1 = {
  role: "assistant",
  parentID: OU1,
  modelID: "claude-sonnet-4-5",
  providerID: "anthropic",
  mode: "build",
  path: { cwd: O_CWD, root: O_CWD },
  cost: 0.01,
  tokens: { ...J1_TOKENS, total: 650 },
  time: { created: J1_AT, completed: J1_AT + 4000 },
};
const u1v1 = {
  role: "user",
  time: { created: J1_AT - 60000 },
  summary: { title: O_SUMMARY },
  agent: "build",
  model: { providerID: "anthropic", modelID: "claude-sonnet-4-5" },
};
const p1v1 = {
  type: "step-finish",
  reason: "stop",
  cost: 0.01,
  tokens: otokens(9000, 9000, 0, 9000, 9000),
};
const v2assistant = (model: string, provider: string, at: number, tokens: object) => ({
  agent: "build",
  model: { id: model, providerID: provider, variant: "default" },
  content: [],
  finish: "stop",
  cost: 0.02,
  tokens,
  time: { created: at, completed: at + 3000 },
});
const v2user = (at: number, text: string) => ({ text, agent: "build", time: { created: at } });
const A1_AT = ms("2026-11-10T08:15:00.000Z");
const A1_DATA = v2assistant("gpt-5.5", "openai", A1_AT, otokens(200, 30, 20, 1000, 0));
const C1_AT = ms("2026-11-10T09:05:00.000Z");
const F1_AT = ms("2026-11-10T11:20:00.000Z");
const A2_AT = ms("2026-11-10T12:10:00.000Z");

type Row = [string, string, string, number, number, object];
const S2_ROWS: Row[] = [
  [OU2, OS2, "user", 1, A1_AT - 60000, v2user(A1_AT - 60000, O_P2)],
  [OA1, OS2, "assistant", 2, A1_AT, A1_DATA],
  [
    OC1,
    OS2,
    "compaction",
    3,
    C1_AT,
    {
      status: "completed",
      reason: "auto",
      model: { id: "gpt-5.5", providerID: "openai" },
      summary: O_REPLY,
      cost: 0.01,
      tokens: otokens(300, 60, 0, 0, 0),
      time: { created: C1_AT },
    },
  ],
];
const V2_ROWS: Row[] = [
  [OU1, OS1, "user", 1, J1_AT - 60000, v2user(J1_AT - 60000, O_P1)],
  [OJ1, OS1, "assistant", 2, J1_AT, v2assistant("claude-sonnet-4-5", "anthropic", J1_AT, J1_TOKENS)],
  ...S2_ROWS,
  [fork(1), OS3, "user", 1, A1_AT - 60000, v2user(A1_AT - 60000, O_P2)],
  [fork(2), OS3, "assistant", 2, A1_AT, A1_DATA],
  [OF1, OS3, "assistant", 3, F1_AT, v2assistant("gpt-5.5-mini", "openai", F1_AT, otokens(10, 5, 0, 0, 0))],
];
const A2_ROW: Row = [
  OA2,
  OS2,
  "assistant",
  4,
  A2_AT,
  v2assistant("gpt-5.5", "openai", A2_AT, otokens(7, 3, 0, 0, 0)),
];

function opencodeDb(path: string, rows: Row[]) {
  const db = new Database(path, { create: true });
  db.run("PRAGMA journal_mode = WAL");
  db.run(`CREATE TABLE session_v2 (id text PRIMARY KEY, project_id text NOT NULL, parent_id text,
    fork_session_id text, slug text NOT NULL, directory text NOT NULL, title text,
    time_created integer NOT NULL, time_updated integer NOT NULL)`);
  db.run(`CREATE TABLE message (id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL,
    time_updated integer NOT NULL, data text NOT NULL)`);
  db.run(`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL,
    seq integer NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL)`);
  db.run("CREATE UNIQUE INDEX session_message_session_seq_idx ON session_message (session_id, seq)");
  const session = db.prepare("INSERT INTO session_v2 VALUES (?, 'global', NULL, ?, ?, ?, ?, ?, ?)");
  session.run(OS1, null, "brave-otter", O_CWD, O_TITLE, J1_AT - 60000, J1_AT + 4000);
  session.run(OS2, null, "quiet-heron", O_CWD, O_TITLE, A1_AT - 60000, C1_AT);
  session.run(OS3, OS2, "swift-lynx", O_CWD, `${O_TITLE} (fork #1)`, F1_AT - 60000, F1_AT);
  const v1 = db.prepare("INSERT INTO message VALUES (?, ?, ?, ?, ?)");
  v1.run(OU1, OS1, J1_AT - 60000, J1_AT - 60000, JSON.stringify(u1v1));
  v1.run(OJ1, OS1, J1_AT, J1_AT + 4000, JSON.stringify(j1v1));
  const v2 = db.prepare("INSERT INTO session_message VALUES (?, ?, ?, ?, ?, ?, ?)");
  for (const [id, s, type, seq, at, data] of rows)
    v2.run(id, s, type, seq, at, at + 3000, JSON.stringify(data));
  for (const st of [session, v1, v2]) st.finalize();
  db.close(true);
  for (const side of ["-wal", "-shm"]) {
    if (existsSync(path + side)) throw new Error(`${path}${side} is left after closing the fixture database`);
  }
}

function opencodeHome(root: string, home: string) {
  const data = join(home, ".local", "share", "opencode");
  const messages = join(data, "storage", "message", OS1);
  const parts = join(data, "storage", "part", OJ1);
  mkdirSync(messages, { recursive: true });
  mkdirSync(parts, { recursive: true });
  writeFileSync(join(messages, `${OJ1}.json`), JSON.stringify({ id: OJ1, sessionID: OS1, ...j1v1 }, null, 2));
  writeFileSync(join(messages, `${OU1}.json`), JSON.stringify({ id: OU1, sessionID: OS1, ...u1v1 }, null, 2));
  writeFileSync(
    join(parts, "prt_7c1e0a2b5e02StepFinish.json"),
    JSON.stringify({ id: "prt_7c1e0a2b5e02StepFinish", sessionID: OS1, messageID: OJ1, ...p1v1 }),
  );
  const before = join(root, "opencode-before.db");
  const after = join(root, "opencode-after.db");
  opencodeDb(before, V2_ROWS);
  opencodeDb(after, [...V2_ROWS, A2_ROW]);
  const db = join(data, "opencode.db");
  copyFileSync(before, db);
  return {
    db,
    folder: data,
    entries: ["opencode.db", "storage"],
    before,
    after,
  };
}

function opencodeExpected() {
  const fixture = { id: PARSER_ID, label: "Fixture", status: "archived", total: 1547, active_days: 4 };
  const codex = { id: CODEX_ID, label: "Codex", status: "active", total: 5930, active_days: 2 };
  const claude = { id: CLAUDE_ID, label: "Claude Code", status: "active", total: 8555, active_days: 2 };
  const omp = { id: OMP_ID, label: "Oh My Pi", status: "archived", total: 3645, active_days: 3 };
  const pi = { id: PI_ID, label: "Pi", status: "archived", total: 3345, active_days: 3 };
  const opencode = (total: number) => ({
    id: OPENCODE_ID,
    label: "OpenCode",
    status: "active",
    total,
    active_days: 2,
  });
  const zero = [0, 1, 2, 3, 4].map(() => t(Z));
  const input = { range: "7d", granularity: "day", sources: [OPENCODE_ID], offsets: OFFSETS, now: NOW };
  const out = (o: object) => ({
    range: "7d",
    granularity: "day",
    buckets: DAYS,
    previous: t(Z),
    active_days: 2,
    ...o,
  });
  return {
    first: [
      {
        name: "OpenCode alone",
        input,
        output: out({
          totals: t([610, 165, 1500, 50, 30, 2325, 4]),
          series: [...zero, t([100, 50, 500, 50, 10, 700, 1]), t([510, 115, 1000, 0, 20, 1625, 3])],
          by_source: { keys: [OPENCODE_ID], values: [[0], [0], [0], [0], [0], [700], [1625]] },
          by_model: {
            keys: ["gpt-5.5", "claude-sonnet-4-5", "gpt-5.5-mini"],
            values: [...[0, 1, 2, 3, 4].map(() => [0, 0, 0]), [0, 700, 0], [1610, 0, 15]],
          },
          models: [
            { model: "gpt-5.5", total: 1610 },
            { model: "claude-sonnet-4-5", total: 700 },
            { model: "gpt-5.5-mini", total: 15 },
          ],
          sources: [claude, codex, omp, pi, opencode(2325), fixture],
          calendar: { start: "2025-11-10", days: 366, nonzero: { "2026-11-09": 700, "2026-11-10": 1625 } },
          hours: { "0:23": 700, "1:10": 1250, "1:11": 360, "1:13": 15 },
        }),
      },
    ],
    after: [
      {
        name: "OpenCode alone, A2 added",
        input,
        output: out({
          totals: t([617, 168, 1500, 50, 30, 2335, 5]),
          series: [...zero, t([100, 50, 500, 50, 10, 700, 1]), t([517, 118, 1000, 0, 20, 1635, 4])],
          by_source: { keys: [OPENCODE_ID], values: [[0], [0], [0], [0], [0], [700], [1635]] },
          by_model: {
            keys: ["gpt-5.5", "claude-sonnet-4-5", "gpt-5.5-mini"],
            values: [...[0, 1, 2, 3, 4].map(() => [0, 0, 0]), [0, 700, 0], [1620, 0, 15]],
          },
          models: [
            { model: "gpt-5.5", total: 1620 },
            { model: "claude-sonnet-4-5", total: 700 },
            { model: "gpt-5.5-mini", total: 15 },
          ],
          sources: [claude, codex, omp, pi, opencode(2335), fixture],
          calendar: { start: "2025-11-10", days: 366, nonzero: { "2026-11-09": 700, "2026-11-10": 1635 } },
          hours: { "0:23": 700, "1:10": 1250, "1:11": 360, "1:13": 15, "1:14": 10 },
        }),
      },
    ],
  };
}

function pack(
  root: string,
  tools: string,
  name: string,
  program: string,
  publicKey: KeyObject,
  privateKey: KeyObject,
  imports?: object[],
) {
  const source = join(tools, name);
  const manifestPath = join(source, "pluxy-extension.json");
  if (!existsSync(program) || !existsSync(manifestPath)) return undefined;
  const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
  const dir = join(root, `pkg-${name}`);
  mkdirSync(join(dir, "bin"), { recursive: true });
  const ui = manifest.app.ui ?? { version: 0, dir: "pages", pages: [] };
  if (manifest.app.ui) cpSync(join(source, ui.dir), join(dir, ui.dir), { recursive: true });
  else mkdirSync(join(dir, ui.dir));
  ui.pages = [...ui.pages, { id: "page", title: "Probe", short: "Probe", path: "probe.html" }];
  manifest.app.ui = ui;
  if (imports) manifest.app.imports = imports;
  writeFileSync(
    join(dir, ui.dir, "probe.html"),
    '<!doctype html><meta charset="utf-8"><title>Probe</title><script src="probe.js"></script><p>Probe</p>',
  );
  writeFileSync(join(dir, ui.dir, "probe.js"), PAGE_SCRIPT);
  const bin = `bin/${name}`;
  manifest.app.programs = { [platform()]: bin };
  copyFileSync(program, join(dir, bin));
  chmodSync(join(dir, bin), 0o755);
  writeFileSync(join(dir, "pluxy-extension.json"), JSON.stringify(manifest));
  const f: Fixture = {
    file: `${name}-${manifest.version}.tar.gz`,
    id: manifest.id,
    version: manifest.version,
    tier: "native",
  };
  const r = spawnSync("tar", ["-czf", join(root, f.file), "-C", dir, "."], { stdio: "inherit" });
  if (r.status !== 0) throw new Error(`tar exited with ${r.status}`);
  rmSync(dir, { recursive: true, force: true });
  return { id: f.id, version: f.version, bin, ...artifact(root, f.file, f, publicKey, privateKey) };
}

function packPeer(root: string, program: string, publicKey: KeyObject, privateKey: KeyObject) {
  if (!existsSync(program)) return undefined;
  const p = native(PEER_ID, "1.0.0", {
    operations: [summary],
    exports: { contract: 1, operations: ["summary"] },
  });
  const file = packPackage(root, p, program);
  const f: Fixture = { file, id: p.id, version: p.version, tier: "native" };
  return { id: p.id, version: p.version, bin: "bin/tool", ...artifact(root, file, f, publicKey, privateKey) };
}

export function buildUsageFixtures(
  root: string,
  home: string,
  tools: string,
  target: string,
  peerProgram: string,
): Usage {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const hub = pack(root, tools, "agent-usage", join(target, "agent-usage"), publicKey, privateKey);
  const parser = pack(root, tools, "usage-fixture", join(target, "usage-fixture"), publicKey, privateKey, [
    { package: PEER_ID, contract: [1], operations: ["summary"], required: true },
  ]);
  const peer = packPeer(root, peerProgram, publicKey, privateKey);
  const codex = pack(root, tools, "usage-codex", join(target, "usage-codex"), publicKey, privateKey);
  const claude = pack(root, tools, "usage-claude", join(target, "usage-claude"), publicKey, privateKey);
  const opencode = pack(root, tools, "usage-opencode", join(target, "usage-opencode"), publicKey, privateKey);
  const curated = join(root, "curated.json");
  const packages: Record<string, object> = {};
  const omp = pack(root, tools, "usage-omp", join(target, "usage-omp"), publicKey, privateKey);
  const pi = pack(root, tools, "usage-pi", join(target, "usage-pi"), publicKey, privateKey);
  const hermes = pack(root, tools, "usage-hermes", join(target, "usage-hermes"), publicKey, privateKey);
  for (const p of [hub, parser, peer, codex, claude, omp, pi, opencode, hermes]) {
    if (p) packages[p.id] = { releases: [{ version: p.version, artifacts: { [platform()]: p.entry } }] };
  }
  writeFileSync(curated, JSON.stringify({ registry_version: 0, packages }));
  const usageRoot = join(root, "usage-root");
  mkdirSync(join(usageRoot, "a"), { recursive: true });
  writeFileSync(join(usageRoot, "a", "2026-11.jsonl"), `${A.join("\n")}\n`);
  writeFileSync(join(usageRoot, "b.jsonl"), `${B.join("\n")}\n`);
  const codexWrites = codexHome(home);
  const claudeWrites = claudeHome(home);
  const ompWrites = ompHome(home);
  const piWrites = piHome(home);
  const opencodeFiles = opencodeHome(root, home);
  const hermesFiles = hermesHome(root, home);
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      hub: HUB_ID,
      parser: PARSER_ID,
      peer: PEER_ID,
      peer_call: { items: PEER_ITEMS, count: 3, longest: "positive" },
      kind: "pluxy/agent-usage/usage",
      versions: {
        [HUB_ID]: hub?.version ?? "0.1.0",
        [PARSER_ID]: parser?.version ?? "0.1.0",
        [PEER_ID]: peer?.version ?? "1.0.0",
        [CODEX_ID]: codex?.version ?? "0.1.0",
        [CLAUDE_ID]: claude?.version ?? "0.1.0",
        [OMP_ID]: omp?.version ?? "0.1.0",
        [PI_ID]: pi?.version ?? "0.1.0",
        [OPENCODE_ID]: opencode?.version ?? "0.1.0",
        [HERMES_ID]: hermes?.version ?? "0.1.0",
      },
      sha256: {
        [HUB_ID]: hub?.sha256 ?? null,
        [PARSER_ID]: parser?.sha256 ?? null,
        [PEER_ID]: peer?.sha256 ?? null,
        [CODEX_ID]: codex?.sha256 ?? null,
        [CLAUDE_ID]: claude?.sha256 ?? null,
        [OMP_ID]: omp?.sha256 ?? null,
        [PI_ID]: pi?.sha256 ?? null,
        [OPENCODE_ID]: opencode?.sha256 ?? null,
        [HERMES_ID]: hermes?.sha256 ?? null,
      },
      bin: {
        [HUB_ID]: hub?.bin ?? "bin/agent-usage",
        [PARSER_ID]: parser?.bin ?? "bin/usage-fixture",
        [PEER_ID]: peer?.bin ?? "bin/tool",
        [CODEX_ID]: codex?.bin ?? "bin/usage-codex",
        [CLAUDE_ID]: claude?.bin ?? "bin/usage-claude",
        [OMP_ID]: omp?.bin ?? "bin/usage-omp",
        [PI_ID]: pi?.bin ?? "bin/usage-pi",
        [OPENCODE_ID]: opencode?.bin ?? "bin/usage-opencode",
        [HERMES_ID]: hermes?.bin ?? "bin/usage-hermes",
      },
      root: usageRoot,
      writes: {
        append: { path: join(usageRoot, "a", "2026-11.jsonl"), lines: APPEND },
        add: { path: join(usageRoot, "c", "new.jsonl"), lines: ADD },
        pause: { path: join(usageRoot, "d", "pause.jsonl"), lines: PAUSE },
      },
      syncs: {
        first: { listed: 2, changed: 2, read: 2, failed: 0 },
        repeat: { listed: 2, changed: 0, read: 0, failed: 0 },
        append: { listed: 3, changed: 2, read: 2, failed: 0 },
      },
      reports: expected(),
      codex: {
        id: CODEX_ID,
        writes: codexWrites,
        canaries: CODEX_CANARIES,
        syncs: {
          first: { listed: 4, changed: 3, read: 3, failed: 0 },
          repeat: { listed: 4, changed: 0, read: 0, failed: 0 },
          after: { listed: 4, changed: 2, read: 2, failed: 0 },
        },
        reports: codexExpected(),
      },
      claude: {
        id: CLAUDE_ID,
        writes: claudeWrites,
        canaries: CLAUDE_CANARIES,
        syncs: {
          first: { listed: 3, changed: 3, read: 3, failed: 0 },
          repeat: { listed: 3, changed: 0, read: 0, failed: 0 },
          after: { listed: 3, changed: 1, read: 1, failed: 0 },
          codex: { listed: 4, changed: 0, read: 0, failed: 0 },
        },
        reports: claudeExpected(),
      },
      omp: {
        id: OMP_ID,
        writes: ompWrites,
        canaries: OMP_CANARIES,
        model: "gpt-5.5-mini",
        syncs: {
          first: { listed: 5, changed: 4, read: 4, failed: 0 },
          repeat: { listed: 5, changed: 0, read: 0, failed: 0 },
          after: { listed: 5, changed: 1, read: 1, failed: 0 },
        },
        reports: ompExpected({
          now: NOW,
          offsets: OFFSETS,
          days: DAYS,
          others: [
            { id: CLAUDE_ID, label: "Claude Code", status: "active", total: 8555, active_days: 2 },
            { id: CODEX_ID, label: "Codex", status: "active", total: 5930, active_days: 2 },
            { id: PARSER_ID, label: "Fixture", status: "archived", total: 1547, active_days: 4 },
          ],
        }),
      },
      pi: {
        id: PI_ID,
        writes: piWrites,
        canaries: PI_CANARIES,
        model: "gpt-5.5-mini",
        syncs: {
          first: { listed: 5, changed: 4, read: 4, failed: 0 },
          repeat: { listed: 5, changed: 0, read: 0, failed: 0 },
          after: { listed: 5, changed: 1, read: 1, failed: 0 },
        },
        reports: piExpected({
          now: NOW,
          offsets: OFFSETS,
          days: DAYS,
          others: [
            { id: CLAUDE_ID, label: "Claude Code", status: "active", total: 8555, active_days: 2 },
            { id: CODEX_ID, label: "Codex", status: "active", total: 5930, active_days: 2 },
            { id: OMP_ID, label: "Oh My Pi", status: "archived", total: 3645, active_days: 3 },
            { id: PARSER_ID, label: "Fixture", status: "archived", total: 1547, active_days: 4 },
          ],
        }),
      },
      opencode: {
        id: OPENCODE_ID,
        files: opencodeFiles,
        canaries: OPENCODE_CANARIES,
        syncs: {
          first: { listed: 5, changed: 5, read: 5, failed: 0 },
          repeat: { listed: 5, changed: 0, read: 0, failed: 0 },
          after: { listed: 5, changed: 1, read: 1, failed: 0 },
          codex: { listed: 4, changed: 0, read: 0, failed: 0 },
          claude: { listed: 3, changed: 0, read: 0, failed: 0 },
        },
        reports: opencodeExpected(),
      },
      hermes: {
        id: HERMES_ID,
        files: hermesFiles,
        canaries: HERMES_CANARIES,
        syncs: {
          first: { listed: 2, changed: 2, read: 2, failed: 0 },
          repeat: { listed: 2, changed: 0, read: 0, failed: 0 },
          after: { listed: 3, changed: 1, read: 1, failed: 0 },
        },
        reports: hermesExpected({
          now: NOW,
          offsets: OFFSETS,
          days: DAYS,
          others: [
            { id: CLAUDE_ID, label: "Claude Code", status: "active", total: 8555, active_days: 2 },
            { id: CODEX_ID, label: "Codex", status: "active", total: 5930, active_days: 2 },
            { id: OMP_ID, label: "Oh My Pi", status: "archived", total: 3645, active_days: 3 },
            { id: PI_ID, label: "Pi", status: "archived", total: 3345, active_days: 3 },
            { id: OPENCODE_ID, label: "OpenCode", status: "archived", total: 2335, active_days: 2 },
            { id: PARSER_ID, label: "Fixture", status: "archived", total: 1547, active_days: 4 },
          ],
        }),
      },
    }),
  );
  const nonce = writeTrustProfile(home, [curated], publicKey);
  return {
    registries: [{ name: "curated", url: curated }],
    nonce,
    canaries: [
      ...CODEX_CANARIES,
      ...CLAUDE_CANARIES,
      ...OMP_CANARIES,
      ...PI_CANARIES,
      ...OPENCODE_CANARIES,
      ...HERMES_CANARIES,
    ],
  };
}
