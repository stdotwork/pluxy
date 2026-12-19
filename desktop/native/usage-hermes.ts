import { Database } from "bun:sqlite";
import { copyFileSync, existsSync, mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import type { Shared } from "./usage-omp";

export const HERMES_ID = "pluxy/usage-hermes";

const S1 = "ses_hermes_canary_one_7f3a";
const S2 = "ses_hermes_canary_two_b81c";
const S3 = "ses_hermes_canary_three_04e6";
const DECOY = "ses_hermes_canary_decoy_55d0";
const TITLE = "hermes-canary-title-9c2e";
const FOLDER = "hermes-canary-folder-1ab4";
export const HERMES_CANARIES = [S1, S2, S3, DECOY, TITLE, FOLDER];

const unix = (iso: string) => Date.parse(iso) / 1000;
const T_CLAUDE = unix("2026-11-09T21:40:00.000Z");
const T_GPT = unix("2026-11-10T08:15:00.000Z");
const T_MINI = unix("2026-11-10T09:05:00.000Z");
const T_REST = unix("2026-11-10T12:10:00.000Z");
const T_ADDED = unix("2026-11-10T11:20:00.000Z");

type Counts = [number, number, number, number, number, number];
type Session = { id: string; model: string; at: number; last: number; counts: Counts };
type ModelRow = { id: string; model: string; task: string; last: number; counts: Counts };

const SESSIONS = `CREATE TABLE sessions (
  id TEXT PRIMARY KEY, source TEXT NOT NULL, model TEXT, title TEXT, cwd TEXT,
  started_at REAL NOT NULL, ended_at REAL, last_activity_at REAL,
  input_tokens INTEGER DEFAULT 0, output_tokens INTEGER DEFAULT 0,
  cache_read_tokens INTEGER DEFAULT 0, cache_write_tokens INTEGER DEFAULT 0,
  reasoning_tokens INTEGER DEFAULT 0, api_call_count INTEGER DEFAULT 0)`;
const BY_MODEL = `CREATE TABLE session_model_usage (
  session_id TEXT NOT NULL, model TEXT NOT NULL,
  billing_provider TEXT NOT NULL DEFAULT '', billing_base_url TEXT NOT NULL DEFAULT '',
  billing_mode TEXT NOT NULL DEFAULT '', task TEXT NOT NULL DEFAULT '',
  api_call_count INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0, reasoning_tokens INTEGER NOT NULL DEFAULT 0,
  first_seen REAL, last_seen REAL,
  PRIMARY KEY (session_id, model, billing_provider, billing_base_url, billing_mode, task))`;

function hermesDb(path: string, sessions: Session[], rows: ModelRow[]) {
  mkdirSync(join(path, ".."), { recursive: true });
  const db = new Database(path, { create: true });
  db.run("PRAGMA journal_mode = WAL");
  db.run(SESSIONS);
  db.run(BY_MODEL);
  const session = db.prepare(
    `INSERT INTO sessions (id, source, model, title, cwd, started_at, last_activity_at,
      input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, api_call_count)
     VALUES (?, 'cli', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
  );
  for (const s of sessions) {
    const [input, output, cacheRead, cacheWrite, reasoning, calls] = s.counts;
    session.run(
      s.id,
      s.model,
      TITLE,
      FOLDER,
      s.at,
      s.last,
      input,
      output,
      cacheRead,
      cacheWrite,
      reasoning,
      calls,
    );
  }
  const row = db.prepare(
    `INSERT INTO session_model_usage (session_id, model, task, input_tokens, output_tokens,
      cache_read_tokens, cache_write_tokens, reasoning_tokens, api_call_count, first_seen, last_seen)
     VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
  );
  for (const r of rows) {
    const [input, output, cacheRead, cacheWrite, reasoning, calls] = r.counts;
    row.run(r.id, r.model, r.task, input, output, cacheRead, cacheWrite, reasoning, calls, r.last, r.last);
  }
  session.finalize();
  row.finalize();
  db.close(true);
  for (const side of ["-wal", "-shm"]) {
    if (existsSync(path + side)) throw new Error(`${path}${side} is left after closing the fixture database`);
  }
}

const ONE: Session = {
  id: S1,
  model: "claude-sonnet-4-5",
  at: T_CLAUDE,
  last: T_REST,
  counts: [150, 80, 1000, 50, 99, 4],
};
const TWO: Session = {
  id: S2,
  model: "gemini-3-flash",
  at: T_CLAUDE,
  last: T_CLAUDE,
  counts: [8, 2, 0, 0, 0, 1],
};
const THREE: Session = {
  id: S3,
  model: "gpt-5.5",
  at: T_ADDED,
  last: T_ADDED,
  counts: [7, 3, 0, 0, 0, 1],
};
const ROWS: ModelRow[] = [
  { id: S1, model: "claude-sonnet-4-5", task: "", last: T_CLAUDE, counts: [100, 40, 500, 50, 10, 2] },
  { id: S1, model: "gpt-5.5", task: "", last: T_GPT, counts: [40, 20, 400, 0, 10, 1] },
  { id: S1, model: "gpt-5.5-mini", task: "title_generation", last: T_MINI, counts: [5, 5, 0, 0, 0, 1] },
];

function decoy(path: string) {
  hermesDb(
    path,
    [
      {
        id: DECOY,
        model: "decoy-model",
        at: T_CLAUDE,
        last: T_CLAUDE,
        counts: [9_000_000, 9_000_000, 0, 0, 0, 1],
      },
    ],
    [],
  );
}

export function hermesHome(root: string, home: string) {
  const hermes = join(home, ".hermes");
  const work = join(hermes, "profiles", "work", "state.db");
  const before = join(root, "hermes-work-before.db");
  const after = join(root, "hermes-work-after.db");
  hermesDb(join(hermes, "state.db"), [ONE], ROWS);
  hermesDb(before, [TWO], []);
  hermesDb(after, [TWO, THREE], []);
  mkdirSync(join(work, ".."), { recursive: true });
  copyFileSync(before, work);
  decoy(join(hermes, "hermes-agent", "state.db"));
  decoy(join(hermes, "profiles", ".deleted", "gone", "state.db"));
  decoy(join(hermes, "profiles", "default", "state.db"));
  decoy(join(hermes, "profiles", "Not_A_Name", "state.db"));
  writeFileSync(join(hermes, "config.yaml"), "model: unused\n");
  return {
    db: work,
    folder: hermes,
    entries: ["config.yaml", "hermes-agent", "profiles", "state.db"],
    before,
    after,
  };
}

type T = [number, number, number, number, number, number, number];
function t(v: T) {
  const [input, output, cache_read, cache_write, reasoning, total, samples] = v;
  return { input, output, cache_read, cache_write, reasoning, total, samples };
}
const Z: T = [0, 0, 0, 0, 0, 0, 0];

export function hermesExpected(s: Shared) {
  const hermes = (total: number) => ({
    id: HERMES_ID,
    label: "Hermes Agent",
    status: "active",
    total,
    active_days: 2,
  });
  const sources = (total: number) =>
    [...s.others, hermes(total)].sort((a, b) => b.total - a.total || a.id.localeCompare(b.id));
  const zero = [0, 1, 2, 3, 4].map(() => t(Z));
  const input = { range: "7d", granularity: "day", sources: [HERMES_ID], offsets: s.offsets, now: s.now };
  const keys = ["claude-sonnet-4-5", "gpt-5.5", "gemini-3-flash", "gpt-5.5-mini"];
  const report = (totals: T, day10: T, byModel: number[], gpt: number, hours: Record<string, number>) => ({
    range: "7d",
    granularity: "day",
    buckets: s.days,
    totals: t(totals),
    previous: t(Z),
    active_days: 2,
    series: [...zero, t([108, 42, 500, 50, 10, 700, 3]), t(day10)],
    by_source: { keys: [HERMES_ID], values: [0, 0, 0, 0, 0, 700, day10[5]].map((v) => [v]) },
    by_model: { keys, values: [...[0, 1, 2, 3, 4].map(() => [0, 0, 0, 0]), [690, 0, 10, 0], byModel] },
    models: [
      { model: "claude-sonnet-4-5", total: 810 },
      { model: "gpt-5.5", total: gpt },
      { model: "gemini-3-flash", total: 10 },
      { model: "gpt-5.5-mini", total: 10 },
    ],
    sources: sources(totals[5]),
    calendar: { start: "2025-11-10", days: 366, nonzero: { "2026-11-09": 700, "2026-11-10": day10[5] } },
    hours,
  });
  return {
    first: [
      {
        name: "Hermes Agent alone",
        input,
        output: report(
          [158, 82, 1000, 50, 20, 1290, 5],
          [50, 40, 500, 0, 10, 590, 2],
          [120, 460, 0, 10],
          460,
          {
            "0:23": 700,
            "1:10": 460,
            "1:11": 10,
            "1:14": 120,
          },
        ),
      },
    ],
    after: [
      {
        name: "Hermes Agent, the profile session added",
        input,
        output: report(
          [165, 85, 1000, 50, 20, 1300, 6],
          [57, 43, 500, 0, 10, 600, 3],
          [120, 470, 0, 10],
          470,
          {
            "0:23": 700,
            "1:10": 460,
            "1:11": 10,
            "1:13": 10,
            "1:14": 120,
          },
        ),
      },
    ],
  };
}
