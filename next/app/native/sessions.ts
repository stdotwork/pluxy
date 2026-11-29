import { Database } from "bun:sqlite";
import { spawnSync } from "node:child_process";
import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import {
  chmodSync,
  copyFileSync,
  cpSync,
  existsSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  statSync,
  symlinkSync,
  utimesSync,
  writeFileSync,
} from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { PAGE_SCRIPT, pack } from "./routing";

export const SESSIONS_ID = "pluxy/codex-sessions";
export const EXECUTION_ID = "pluxy/execution";

const T1 = "019a0000-0000-7000-8000-000000000001";
const T2 = "019a0000-0000-7000-8000-000000000002";
const R1 = "019a0000-0000-7000-8000-0000000000a1";
const R2 = "019a0000-0000-7000-8000-0000000000a2";
const R3 = "019a0000-0000-7000-8000-0000000000a3";

export interface Sessions {
  registries: { name: string; url: string }[];
  nonce: string;
  canaries: string[];
}

function database(path: string, sql: string, wal = false) {
  const db = new Database(path, { create: true });
  if (wal) db.run("PRAGMA journal_mode = WAL");
  db.run(sql);
  db.close();
  for (const side of ["-wal", "-shm", "-journal"]) {
    if (existsSync(path + side)) throw new Error(`${path}${side} was left behind`);
  }
}

function liveDatabase(source: string, dest: string) {
  mkdirSync(source, { recursive: true });
  const path = join(source, "live.db");
  const db = new Database(path, { create: true });
  db.run("PRAGMA journal_mode = WAL");
  db.run("CREATE TABLE threads (id TEXT PRIMARY KEY, title TEXT, updated_at_ms INTEGER)");
  db.run("INSERT INTO threads VALUES ('wal-base', 'Checkpointed', 1753000000000)");
  db.run("PRAGMA wal_checkpoint(TRUNCATE)");
  db.run("PRAGMA wal_autocheckpoint = 0");
  db.run("INSERT INTO threads VALUES ('wal-only', 'Only in the WAL', 1753500000000)");
  copyFileSync(path, dest);
  copyFileSync(`${path}-wal`, `${dest}-wal`);
  db.close();
  if (statSync(`${dest}-wal`).size === 0) throw new Error(`${dest}-wal holds no row`);
  if (existsSync(`${dest}-shm`)) throw new Error(`${dest}-shm should not exist`);
}

function rolloutLines(canary: string): string[] {
  const record = (type: string, payload: object, timestamp?: string) =>
    JSON.stringify(timestamp ? { timestamp, type, payload } : { type, payload });
  return [
    record(
      "session_meta",
      { id: T1, cwd: "/work/parser", model_provider: "openai" },
      "2025-08-04T10:00:00.000Z",
    ),
    record("turn_context", { model: "gpt-5-codex", cwd: "/work/parser" }),
    record(
      "response_item",
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text: "Please fix <b>the</b> parser" }],
      },
      "2025-08-04T10:00:01.000Z",
    ),
    record("response_item", {
      type: "reasoning",
      summary: [{ type: "summary_text", text: "Looking at the parser" }],
    }),
    record("response_item", { type: "reasoning", encrypted_content: "gAAAAB-opaque" }),
    record("response_item", {
      type: "function_call",
      name: "shell",
      arguments: '{"cmd":"ls"}',
      call_id: "call_1",
    }),
    record("response_item", { type: "function_call_output", call_id: "call_1", output: "parser.rs" }),
    record("event_msg", { type: "agent_message", message: `not a response item ${canary}` }),
    "not JSON",
    record(
      "response_item",
      { type: "message", role: "assistant", content: [{ type: "output_text", text: "Done." }] },
      "2025-08-04T10:00:09.000Z",
    ),
    record("turn_context", { model: "gpt-5.1-codex" }),
    record("response_item", {
      type: "message",
      role: "assistant",
      content: [{ type: "output_text", text: "x".repeat(10000) }],
    }),
  ];
}

function codexHome(home: string, outside: string) {
  const codex = join(home, ".codex");
  for (const d of ["sqlite", "sessions/2026/08/04", "sessions/2026/08/05", "archived_sessions"]) {
    mkdirSync(join(codex, d), { recursive: true });
  }
  const t1Rollout = join(codex, "sessions/2026/08/04", `rollout-2026-08-04T10-00-00-${T1}.jsonl`);
  const exported = `canary-export-${randomBytes(12).toString("hex")}`;
  const t1Bytes = `${rolloutLines(exported).join("\n")}\n`;
  writeFileSync(t1Rollout, t1Bytes);
  chmodSync(t1Rollout, 0o600);
  chmodSync(join(codex, "sessions"), 0o700);
  writeFileSync(
    join(codex, "sessions/2026/08/05", `rollout-2026-08-05T09-00-00-${R1}.jsonl`),
    "not parsed\n",
  );
  const r2 = join(codex, "archived_sessions", `rollout-2026-07-01T08-00-00-${R2}.jsonl`);
  writeFileSync(r2, "not parsed\n");
  utimesSync(r2, 1751356800, 1751356800);
  writeFileSync(join(codex, "archived_sessions", `rollout-2026-08-02T00-00-00-${T2}.jsonl`), "not parsed\n");
  mkdirSync(outside, { recursive: true });
  const linked = join(outside, `rollout-2026-08-06T00-00-00-${R3}.jsonl`);
  writeFileSync(linked, "not parsed\n");
  symlinkSync(linked, join(codex, "sessions", `rollout-2026-08-06T00-00-00-${R3}.jsonl`));
  writeFileSync(join(codex, "sessions", "notes.txt"), "not a rollout\n");
  writeFileSync(
    join(codex, "session_index.jsonl"),
    [
      JSON.stringify({ id: R1, thread_name: "Indexed rollout", updated_at: "2025-08-05T09:00:00Z" }),
      "{broken",
      JSON.stringify({ id: "019a0000-0000-7000-8000-0000000000ff", thread_name: "No rollout" }),
      "",
    ].join("\n"),
  );

  liveDatabase(join(outside, "live-source"), join(codex, "sqlite", "live.db"));
  database(
    join(codex, "sqlite", "codex-dev.db"),
    `CREATE TABLE automation_runs (thread_id TEXT PRIMARY KEY, status TEXT, thread_title TEXT, source_cwd TEXT, updated_at INTEGER);
     INSERT INTO automation_runs VALUES ('${T1}', 'running', 'Fix the parser again', '/work/parser-new', 1754305200);
     INSERT INTO automation_runs VALUES ('auto-only', 'archived', 'Automation only', '/work/auto', 1754100000);`,
  );
  database(
    join(codex, "sqlite", "threads.db"),
    `CREATE TABLE threads (id TEXT PRIMARY KEY, rollout_path TEXT, title TEXT, name TEXT, cwd TEXT, model_provider TEXT, model TEXT, archived INTEGER, updated_at_ms INTEGER);
     INSERT INTO threads VALUES ('${T1}', '${t1Rollout}', 'Fix the parser', '', '/work/parser', 'openai', 'gpt-5', 0, 1754301600000);
     INSERT INTO threads VALUES ('local:${T2}', NULL, '', 'Named thread', '/work/two', 'openai', '', 1, 1754200000000);
     INSERT INTO threads VALUES ('thread-db-only', NULL, 'Database only', NULL, '/work/three', 'azure', NULL, 0, NULL);`,
    true,
  );
  database(
    join(codex, "state_5.sqlite"),
    `CREATE TABLE threads (id TEXT PRIMARY KEY, name TEXT, updated_at INTEGER);
     INSERT INTO threads VALUES ('legacy-1', 'Legacy thread', 1754000000);`,
  );
  writeFileSync(join(codex, "sqlite", "broken.db"), "not a sqlite database\n");

  const config = `canary-config-${randomBytes(12).toString("hex")}`;
  const auth = `canary-auth-${randomBytes(12).toString("hex")}`;
  writeFileSync(join(codex, "config.toml"), `model_provider = "${config}"\n`);
  writeFileSync(join(codex, "auth.json"), JSON.stringify({ OPENAI_API_KEY: auth }), { mode: 0o600 });
  return {
    codex,
    t1Rollout,
    t1Bytes,
    t1Size: Buffer.byteLength(t1Bytes),
    canaries: [config, auth, exported],
  };
}

function expected(codex: string, t1Rollout: string, t1Size: number) {
  const db = (name: string) => join(codex, name);
  const devDb = db("sqlite/codex-dev.db");
  const liveDb = db("sqlite/live.db");
  const threadsDb = db("sqlite/threads.db");
  const legacyDb = db("state_5.sqlite");
  const s = (
    id: string,
    title: string,
    cwd: string,
    provider: string,
    archived: boolean,
    updated_ms: number | null,
    database: string,
  ) => ({ id, title, cwd, provider, archived, updated_ms, database });
  const all = [
    s(R1, "Indexed rollout", "", "", false, 1754384400000, ""),
    s(T1, "Fix the parser again", "/work/parser-new", "openai", false, 1754305200000, devDb),
    s(`local:${T2}`, "Named thread", "/work/two", "openai", true, 1754200000000, threadsDb),
    s("auto-only", "Automation only", "/work/auto", "", true, 1754100000000, devDb),
    s("legacy-1", "Legacy thread", "", "", false, 1754000000000, legacyDb),
    s("wal-only", "Only in the WAL", "", "", false, 1753500000000, liveDb),
    s("wal-base", "Checkpointed", "", "", false, 1753000000000, liveDb),
    s(R2, "", "", "", true, 1751356800000, ""),
    s("thread-db-only", "Database only", "/work/three", "azure", false, null, threadsDb),
  ];
  const page = (offset: number, limit: number, has_more: boolean, active: number, archived: number) => ({
    input: offset === 0 && limit === 50 ? {} : { offset, limit },
    output: {
      codex_home: codex,
      databases: [devDb, liveDb, threadsDb, legacyDb],
      sessions: all.slice(offset, offset + limit),
      total: 9,
      offset,
      limit,
      has_more,
      active,
      archived,
    },
  });
  const m = (line: number, role: string, content: string, extra: object = {}) => ({
    line,
    role,
    timestamp: null,
    content,
    truncated: false,
    call_id: null,
    ...extra,
  });
  const messages = [
    m(2, "user", "Please fix <b>the</b> parser", { timestamp: "2025-08-04T10:00:01.000Z" }),
    m(3, "reasoning", "Looking at the parser"),
    m(4, "reasoning", "[Encrypted reasoning block]"),
    m(5, "tool", 'shell({"cmd":"ls"})', { call_id: "call_1" }),
    m(6, "tool", "parser.rs", { call_id: "call_1" }),
    m(9, "assistant", "Done.", { timestamp: "2025-08-04T10:00:09.000Z" }),
    m(11, "assistant", "x".repeat(8192), { truncated: true }),
  ];
  const detail = (input: object, offset: number, limit: number, next_offset: number | null) => ({
    input,
    output: {
      id: T1,
      title: "Fix the parser",
      cwd: "/work/parser",
      provider: "openai",
      model: "gpt-5",
      archived: false,
      updated_ms: 1754301600000,
      rollout: realpathSync(t1Rollout),
      database: threadsDb,
      stats: { lines: 12, messages: 5, user: 1, assistant: 2, tool: 2, reasoning: 2, size: t1Size },
      messages: messages.slice(offset, offset + limit),
      offset,
      total: 7,
      next_offset,
    },
  });
  return {
    list: [
      page(0, 50, false, 6, 3),
      page(0, 2, true, 2, 0),
      page(2, 2, true, 0, 2),
      page(6, 2, true, 1, 1),
      page(8, 2, false, 1, 0),
    ],
    warning_names: db("sqlite/broken.db"),
    detail: [detail({ id: T1 }, 0, 50, null), detail({ id: T1, offset: 3, limit: 2 }, 3, 2, 5)],
  };
}

function packReader(
  root: string,
  tools: string,
  program: string,
  publicKey: KeyObject,
  privateKey: KeyObject,
) {
  const source = join(tools, "codex-sessions");
  const manifestPath = join(source, "pluxy-extension.json");
  if (!existsSync(program) || !existsSync(manifestPath)) return undefined;
  const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
  const dir = join(root, "pkg-codex-sessions");
  mkdirSync(join(dir, "bin"), { recursive: true });
  const ui = manifest.app.ui;
  cpSync(join(source, ui.dir), join(dir, ui.dir), { recursive: true });
  ui.pages = [...ui.pages, { id: "page", title: "Probe", short: "Probe", path: "probe.html" }];
  writeFileSync(
    join(dir, ui.dir, "probe.html"),
    '<!doctype html><meta charset="utf-8"><title>Probe</title><script src="probe.js"></script><p>Probe</p>',
  );
  writeFileSync(join(dir, ui.dir, "probe.js"), PAGE_SCRIPT);
  const bin = "bin/codex-sessions";
  manifest.app.programs = { [platform()]: bin };
  copyFileSync(program, join(dir, bin));
  chmodSync(join(dir, bin), 0o755);
  writeFileSync(join(dir, "pluxy-extension.json"), JSON.stringify(manifest));
  const f: Fixture = {
    file: `codex-sessions-${manifest.version}.tar.gz`,
    id: SESSIONS_ID,
    version: manifest.version,
    tier: "native",
  };
  const r = spawnSync("tar", ["-czf", join(root, f.file), "-C", dir, "."], { stdio: "inherit" });
  if (r.status !== 0) throw new Error(`tar exited with ${r.status}`);
  rmSync(dir, { recursive: true, force: true });
  return { version: manifest.version as string, bin, ...artifact(root, f.file, f, publicKey, privateKey) };
}

export interface Opening {
  execution: string;
  manifest: string;
  opener: string;
}

function packExecution(root: string, o: Opening, publicKey: KeyObject, privateKey: KeyObject) {
  if (!existsSync(o.execution) || !existsSync(o.manifest)) return undefined;
  const m = JSON.parse(readFileSync(o.manifest, "utf8"));
  const file = pack(
    root,
    {
      id: m.id,
      version: m.version,
      tier: "native",
      app: { ...m.app, programs: { [platform()]: "bin/tool" } },
    },
    o.execution,
  );
  const f: Fixture = { file, id: m.id, version: m.version, tier: "native" };
  return { version: m.version as string, bin: "bin/tool", ...artifact(root, file, f, publicKey, privateKey) };
}

export function buildSessionsFixtures(
  root: string,
  home: string,
  tools: string,
  program: string,
  opening: Opening,
): Sessions {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const reader = packReader(root, tools, program, publicKey, privateKey);
  const execution = packExecution(root, opening, publicKey, privateKey);
  const curated = join(root, "curated.json");
  const releases = (r: { version: string; entry: Record<string, unknown> }) => ({
    releases: [{ version: r.version, artifacts: { [platform()]: r.entry } }],
  });
  writeFileSync(
    curated,
    JSON.stringify({
      registry_version: 0,
      packages: {
        ...(reader ? { [SESSIONS_ID]: releases(reader) } : {}),
        ...(execution ? { [EXECUTION_ID]: releases(execution) } : {}),
      },
    }),
  );
  const { codex, t1Rollout, t1Bytes, t1Size, canaries } = codexHome(home, join(root, "outside"));
  const exportFolder = join(root, "export-out");
  mkdirSync(exportFolder, { mode: 0o700 });
  const openers = join(root, "opener", "bin");
  mkdirSync(openers, { recursive: true });
  copyFileSync(opening.opener, join(openers, "xdg-open"));
  chmodSync(join(openers, "xdg-open"), 0o755);
  const rollout = realpathSync(t1Rollout);
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: SESSIONS_ID,
      version: reader?.version ?? "0.1.0",
      sha256: reader?.sha256 ?? null,
      bin: reader?.bin ?? "bin/codex-sessions",
      codex,
      canaries,
      export: { id: T1, text: t1Bytes, folder: exportFolder },
      execution: {
        id: EXECUTION_ID,
        version: execution?.version ?? "0.1.0",
        sha256: execution?.sha256 ?? null,
        bin: execution?.bin ?? "bin/tool",
      },
      open: {
        id: T1,
        file: rollout,
        folder: dirname(rollout),
        within: realpathSync(join(codex, "sessions")),
        opener: realpathSync(join(openers, "xdg-open")),
        record: join(realpathSync(openers), "opened.jsonl"),
        refused: [
          { id: "thread-db-only", code: "unavailable" },
          { id: "legacy-1", code: "unavailable" },
          { id: "../etc/passwd", code: "bad_request" },
        ],
      },
      ...expected(codex, t1Rollout, t1Size),
    }),
  );
  const nonce = writeTrustProfile(home, [curated], publicKey);
  return { registries: [{ name: "curated", url: curated }], nonce, canaries };
}
