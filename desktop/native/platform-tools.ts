import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import {
  chmodSync,
  closeSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  readdirSync,
  readFileSync,
  readSync,
  realpathSync,
  rmdirSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join, resolve as resolvePath } from "node:path";
import { createInterface } from "node:readline";
import { buildAdmissionFixtures, EXE, PROFILE_FILE } from "./admission";
import { macTrusts, type Served, serveHttps, trustOnMac } from "./browser";
import { stepOf } from "./evidence";
import { buildLauncherFixtures } from "./launcher";
import { buildPlatformOpenFixtures, platformOpenSessions } from "./open";
import { buildProgramFixtures } from "./program";
import { buildRoutingFixtures } from "./routing";
import { buildVaultFixtures } from "./vault";

export const TOOL_SESSIONS = ["admission", "program", "routing", "launcher", "vault", "open"] as const;
export type ToolSession = (typeof TOOL_SESSIONS)[number];

export interface Context {
  bin: string;
  targetDir: string;
  identifier: string;
  check: (ok: unknown, what: string) => void;
  say: (line: string) => void;
  privateFolder: () => string;
  removeWhenFree: (path: string, webview: string) => void;
  powershell: (script: string) => { status: number | null; out: string };
}

const windows = process.platform === "win32";
const repoDir = resolvePath(import.meta.dir, "..", "..");
const PAGE = "ext/test/probe/probe";
const UPDATER_KEY = "no-test-package";
const TIMEOUT = 600_000;
const CORE_START = 180_000;
const STOP_MS = 30_000;

function within(proc: ChildProcess, event: "exit" | "close", ms: number): Promise<boolean> {
  return new Promise((resolve) => {
    const done = () => {
      clearTimeout(t);
      resolve(true);
    };
    const t = setTimeout(() => {
      proc.off(event, done);
      resolve(false);
    }, ms);
    proc.once(event, done);
  });
}

async function stopCore(proc: ChildProcess): Promise<boolean> {
  const ended = () => proc.exitCode !== null || proc.signalCode !== null;
  proc.stdin?.end();
  if (ended() || (await within(proc, "exit", STOP_MS))) return true;
  proc.kill();
  return ended() || within(proc, "exit", STOP_MS);
}

function knownFolders(ctx: Context): { roaming: string; local: string } {
  const r = ctx.powershell(
    "[Environment]::GetFolderPath('ApplicationData'); [Environment]::GetFolderPath('LocalApplicationData')",
  );
  const out = r.out
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean);
  if (r.status !== 0 || out.length !== 2)
    throw new Error(`PowerShell gave the known folders as ${JSON.stringify(r.out)}`);
  return { roaming: out[0] as string, local: out[1] as string };
}

let testCoreBuilt = false;

function buildTestCoreOnce(say: (line: string) => void) {
  if (testCoreBuilt) return;
  say("building the test core and its add-ons, once for every session");
  const out = mkdtempSync(join(tmpdir(), "pluxy-tools-core-"));
  try {
    const r = spawnSync("go", ["run", "./tests/e2e/panelcore", "-probe", "-prepare", out], {
      cwd: repoDir,
      stdio: ["ignore", "ignore", "inherit"],
    });
    if (r.status !== 0)
      throw new Error(`building the test core failed: ${r.error?.message ?? `exit ${r.status}`}`);
  } finally {
    rmSync(out, { recursive: true, force: true });
  }
  testCoreBuilt = true;
}

async function startCore(): Promise<{ proc: ChildProcess; base: string; key: string; config: string }> {
  const proc = spawn("go", ["run", "./tests/e2e/panelcore", "-probe"], {
    cwd: repoDir,
    stdio: ["pipe", "pipe", "inherit"],
  });
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const line = await new Promise<string>((resolve, reject) => {
      proc.once("error", reject);
      proc.once("exit", (code) => reject(new Error(`panelcore exited with ${code}`)));
      if (proc.stdout) createInterface({ input: proc.stdout }).once("line", resolve);
      timer = setTimeout(
        () => reject(new Error(`the test core did not start within ${CORE_START / 1000} s`)),
        CORE_START,
      );
    });
    return { proc, ...JSON.parse(line) };
  } catch (e) {
    if (!(await stopCore(proc))) throw new Error(`${(e as Error).message}; and it did not exit once stopped`);
    throw e;
  } finally {
    clearTimeout(timer);
  }
}

interface AppRun {
  lines(f: (line: string) => void): void;
  closed: Promise<number | null>;
  stop(): void;
}

function childRun(bin: string, cwd: string, env: Record<string, string | undefined>): AppRun {
  const child = spawn(bin, [], { cwd, env, stdio: ["ignore", "pipe", "pipe"] });
  const closed = new Promise<number | null>((resolve) => child.once("close", (c) => resolve(c)));
  return {
    lines(f) {
      for (const s of [child.stdout, child.stderr]) if (s) createInterface({ input: s }).on("line", f);
    },
    closed,
    stop() {
      if (child.exitCode === null && child.signalCode === null) child.kill();
    },
  };
}

async function outsideJobRun(
  ctx: Context,
  fixture: string,
  cwd: string,
  env: Record<string, string | undefined>,
  folder: string,
): Promise<AppRun> {
  const at = (n: string) => join(folder, n);
  const files = {
    stdout: at("out.txt"),
    stderr: at("err.txt"),
    pid: at("pid"),
    exit: at("exit"),
    kill: at("kill"),
  };
  const whole = Object.fromEntries(
    Object.entries(env).filter(([k, v]) => v !== undefined && k !== "" && !k.startsWith("=")),
  );
  writeFileSync(at("spec.json"), JSON.stringify({ program: ctx.bin, args: [], cwd, env: whole, ...files }));
  const q = (s: string) => `'${s.replaceAll("'", "''")}'`;
  writeFileSync(
    at("start.ps1"),
    [
      `$r = Invoke-CimMethod -ClassName Win32_Process -MethodName Create -Arguments @{ CommandLine = ${q(`"${fixture}" pluxy-fixture-run "${at("spec.json")}"`)}; CurrentDirectory = ${q(cwd)} }`,
      "Write-Output $r.ReturnValue",
    ].join("\r\n"),
  );
  const started = ctx.powershell(`& ${q(at("start.ps1"))}`);
  if (started.status !== 0 || started.out.trim() !== "0")
    throw new Error(`WMI did not start the app outside the runner's job: ${started.out}`);
  const deadline = Date.now() + 30_000;
  while (!existsSync(files.pid) && !existsSync(files.exit) && Date.now() < deadline) await Bun.sleep(200);
  if (!existsSync(files.pid)) {
    writeFileSync(files.kill, "");
    throw new Error(
      `the starter did not start the app within 30 s: ${existsSync(files.exit) ? readFileSync(files.exit, "utf8") : "no word from it"}`,
    );
  }
  const pid = Number(readFileSync(files.pid, "utf8"));
  const sessions = ctx.powershell(
    `(Get-Process -Id ${pid}).SessionId; [System.Diagnostics.Process]::GetCurrentProcess().SessionId`,
  );
  const [theirs, ours] = sessions.out.split(/\r?\n/).map((l) => l.trim());
  const listeners: ((line: string) => void)[] = [];
  const tails = [files.stdout, files.stderr].map((path) => ({ path, offset: 0, pending: Buffer.alloc(0) }));
  const pump = () => {
    if (listeners.length === 0) return;
    for (const t of tails) {
      if (!existsSync(t.path)) continue;
      const fd = openSync(t.path, "r");
      try {
        const chunk = Buffer.alloc(1 << 16);
        for (;;) {
          const n = readSync(fd, chunk, 0, chunk.length, t.offset);
          if (n <= 0) break;
          t.offset += n;
          t.pending = Buffer.concat([t.pending, chunk.subarray(0, n)]);
        }
      } finally {
        closeSync(fd);
      }
      for (let i = t.pending.indexOf(10); i >= 0; i = t.pending.indexOf(10)) {
        const line = t.pending.subarray(0, i).toString("utf8").replace(/\r$/, "");
        t.pending = t.pending.subarray(i + 1);
        for (const f of listeners) f(line);
      }
    }
  };
  let asked: number | undefined;
  const closed = (async () => {
    while (!existsSync(files.exit)) {
      pump();
      if (asked !== undefined && Date.now() - asked > 60_000)
        throw new Error(
          `the app started outside the runner's job (process ${pid}) did not stop within 60 s of being asked; it is left running (this test signals no process by its ID)`,
        );
      await Bun.sleep(250);
    }
    pump();
    for (const t of tails) if (t.pending.length > 0) for (const f of listeners) f(t.pending.toString("utf8"));
    const exit = readFileSync(files.exit, "utf8").trim();
    return /^-?\d+$/.test(exit) ? Number(exit) : null;
  })();
  const run: AppRun = {
    lines: (f) => listeners.push(f),
    closed,
    stop: () => {
      asked ??= Date.now();
      try {
        writeFileSync(files.kill, "");
      } catch {}
    },
  };
  if (!theirs || theirs !== ours) {
    run.stop();
    await closed.catch(() => null);
    throw new Error(
      `the app started outside the runner's job is in Windows session ${theirs}, not this session's ${ours}: ${sessions.out}`,
    );
  }
  return run;
}

function beats(work: string): Map<string, string> {
  const out = new Map<string, string>();
  const walk = (dir: string) => {
    for (const e of readdirSync(dir, { withFileTypes: true })) {
      const p = join(dir, e.name);
      if (e.isDirectory()) walk(p);
      else if (e.name.endsWith(".beat")) {
        try {
          out.set(p, readFileSync(p, "utf8"));
        } catch {
          out.set(p, "");
        }
      }
    }
  };
  walk(work);
  return out;
}

function terminalRuns(): boolean {
  const r = spawnSync("osascript", ["-e", 'application "Terminal" is running'], { encoding: "utf8" });
  return r.status === 0 && r.stdout.trim() === "true";
}

function withPath(
  env: Record<string, string | undefined>,
  first: string,
): Record<string, string | undefined> {
  const name = Object.keys(env).find((k) => k.toUpperCase() === "PATH") ?? "PATH";
  return { ...env, [name]: `${first}${delimiter}${env[name] ?? ""}` };
}

function programOf(ctx: Context, pid: number): string | undefined {
  if (!Number.isInteger(pid) || pid <= 0) return undefined;
  if (windows) {
    const r = ctx.powershell(
      `$p = Get-Process -Id ${pid} -ErrorAction SilentlyContinue; if ($p) { $p.Path }`,
    );
    const path = r.out.trim();
    return r.status === 0 && path ? path : undefined;
  }
  const r = spawnSync("ps", ["-p", String(pid), "-o", "comm="], { encoding: "utf8" });
  const path = (r.stdout ?? "").trim();
  return r.status === 0 && path ? path : undefined;
}

function samePath(a: string, b: string): boolean {
  const norm = (p: string) => {
    let s = windows
      ? p
          .replace(/^\\\\\?\\/, "")
          .replaceAll("/", "\\")
          .toLowerCase()
      : p;
    if (!windows && existsSync(s)) s = realpathSync.native(s);
    return s;
  };
  return a === b || norm(a) === norm(b);
}

function makeRemovable(data: string) {
  const store = join(data, "device-packages");
  if (!existsSync(store)) return;
  if (windows) {
    const icacls = join(process.env.SystemRoot ?? "C:\\Windows", "System32", "icacls.exe");
    const r = spawnSync(icacls, [store, "/reset", "/T", "/C", "/Q"], { encoding: "utf8" });
    if (r.status !== 0)
      throw new Error(`icacls ${store} /reset exited with ${r.status}: ${r.stdout ?? ""}${r.stderr ?? ""}`);
    return;
  }
  const walk = (dir: string) => {
    const st = lstatSync(dir);
    if (!st.isDirectory()) return;
    if ((st.mode & 0o700) !== 0o700) chmodSync(dir, 0o700);
    for (const e of readdirSync(dir)) walk(join(dir, e));
  };
  walk(store);
}

export async function toolSession(name: ToolSession, ctx: Context) {
  const { check, say } = ctx;
  const base = windows ? realpathSync.native(tmpdir()) : (process.env.RUNNER_TEMP ?? tmpdir());
  const root = mkdtempSync(join(base, "pluxy-tools-"));
  const fixtures = join(root, name);
  let home = join(root, "home");
  let configDir: string;
  let localDir: string;
  const made: string[] = [];
  let data: string | undefined;
  let core: Awaited<ReturnType<typeof startCore>> | undefined;
  let app: AppRun | undefined;
  let runFolder: string | undefined;
  let terminalBefore: boolean | undefined;
  let served: Served | undefined;
  let untrust: (() => void) | undefined;
  try {
    if (windows) {
      home = ctx.privateFolder();
      const k = knownFolders(ctx);
      configDir = join(k.roaming, ctx.identifier);
      localDir = join(k.local, ctx.identifier);
      for (const d of [configDir, localDir])
        if (existsSync(d))
          throw new Error(`the app's folder ${d} exists already; this test removes only folders it made`);
      made.push(configDir, localDir);
    } else {
      mkdirSync(home, { mode: 0o700 });
      configDir = join(home, "Library", "Application Support", ctx.identifier);
      localDir = configDir;
    }
    mkdirSync(configDir, { recursive: true });
    mkdirSync(localDir, { recursive: true });
    data = configDir;
    mkdirSync(fixtures);

    const programFixture = join(ctx.targetDir, "debug", "examples", `program_fixture${EXE}`);
    const appToolsTarget = join(ctx.targetDir, "app-tools");
    let registries: { name: string; url: string }[];
    let nonce: string;
    let canaries: string[] = [];
    let launcherBin: string | undefined;
    if (name === "admission") {
      ({ registries, nonce } = buildAdmissionFixtures(fixtures, home));
    } else if (name === "program") {
      ({ registries, nonce } = buildProgramFixtures(fixtures, home, programFixture));
    } else if (name === "routing") {
      ({ registries, nonce } = buildRoutingFixtures(fixtures, home, programFixture));
    } else if (name === "vault") {
      ({ registries, nonce, canaries } = buildVaultFixtures(fixtures, home, programFixture));
    } else if (name === "open") {
      const execution = join(appToolsTarget, "debug", `execution${EXE}`);
      check(existsSync(execution), `the execution program ${execution} is not built`);
      ({ registries, nonce } = buildPlatformOpenFixtures(
        fixtures,
        home,
        programFixture,
        execution,
        join(repoDir, "coding-tools", "execution", "pluxy-extension.json"),
      ));
      served = serveHttps(fixtures);
      if (!windows) {
        try {
          untrust = trustOnMac(served.certs, fixtures);
          const t = macTrusts(served.certs, fixtures);
          check(
            t.ok,
            `macOS does not trust the session's server after trusting its test authority: ${t.out}`,
          );
        } catch (e) {
          check(false, `could not trust the session's test authority: ${(e as Error).message}`);
        }
      }
    } else {
      const execution = join(appToolsTarget, "debug", `execution${EXE}`);
      check(existsSync(execution), `the execution program ${execution} is not built`);
      const f = buildLauncherFixtures(
        fixtures,
        home,
        programFixture,
        execution,
        join(repoDir, "coding-tools", "execution", "pluxy-extension.json"),
      );
      ({ registries, nonce, canaries } = f);
      launcherBin = f.bin;
    }
    const roots = JSON.parse(readFileSync(join(home, PROFILE_FILE), "utf8")).roots;
    writeFileSync(
      join(home, PROFILE_FILE),
      JSON.stringify({ roots, updater: { kind: "test", public_key: UPDATER_KEY } }),
      { mode: 0o600 },
    );
    writeFileSync(join(configDir, "device-registries.json"), JSON.stringify({ version: 0, registries }));

    buildTestCoreOnce(say);
    say("starting the test core");
    core = await startCore();
    if (name === "vault") {
      writeFileSync(join(fixtures, "core.json"), JSON.stringify({ config: core.config }));
      canaries = [...canaries, core.key];
    }
    writeFileSync(
      join(localDir, "connection.json"),
      JSON.stringify({ mode: "local", url: core.base, key: core.key }),
      { mode: 0o600 },
    );
    writeFileSync(join(configDir, "window.json"), JSON.stringify({ close_behavior: "minimize-to-tray" }), {
      mode: 0o600,
    });

    const quit = join(root, "quit");
    let env: Record<string, string | undefined> = {
      ...process.env,
      HOME: home,
      PLUXY_TEST_TRUST_NONCE: nonce,
      PLUXY_APP_TEST_PAGE: PAGE,
      PLUXY_APP_TEST_QUIT: quit,
    };
    if (name === "admission") env.PLUXY_APP_TEST_ADMISSION = fixtures;
    if (name === "program") {
      env.PLUXY_APP_TEST_PROGRAM = fixtures;
      env.PLUXY_TEST_PROGRAM_CANARY = randomUUID();
    }
    if (name === "routing") env.PLUXY_APP_TEST_ROUTING = fixtures;
    if (name === "vault") env.PLUXY_APP_TEST_VAULT = fixtures;
    if (name === "open") env.PLUXY_APP_TEST_OPEN = fixtures;
    if (launcherBin) {
      env.PLUXY_APP_TEST_LAUNCHER = fixtures;
      const canary = randomUUID();
      env.PLUXY_TEST_LAUNCHER_CANARY = canary;
      canaries = [...canaries, canary];
      env = withPath(env, launcherBin);
    }

    say(`running ${ctx.bin}`);
    if (launcherBin && !windows) terminalBefore = terminalRuns();
    let run: AppRun;
    if ((launcherBin || name === "open") && windows) {
      say("starting it outside the runner's job");
      runFolder = ctx.privateFolder();
      run = await outsideJobRun(ctx, programFixture, root, env, runFolder);
    } else {
      run = childRun(ctx.bin, root, env);
    }
    app = run;
    const steps = new Map<string, unknown>();
    const order: string[] = [];
    const log: string[] = [];
    const output: string[] = [];
    const onLine = (line: string) => {
      if (canaries.some((c) => line.includes(c))) {
        check(false, `the ${name} check's key or canary appeared on the app's stdout/stderr`);
        return;
      }
      output.push(line);
      log.push(line);
      if (log.length > 60) log.shift();
      const m = /^native-test: (\S+) (.*)$/.exec(line);
      if (!m) return;
      const [, step, json] = m as unknown as [string, string, string];
      if (step === "reached" || step === "asset") return;
      let value: unknown;
      try {
        value = JSON.parse(json);
      } catch {
        value = json;
      }
      steps.set(step, value);
      order.push(step);
      if (step === "closed") writeFileSync(quit, "");
      if (step === "stalled") {
        check(false, `the app stalled: ${json}`);
        run.stop();
      }
    };
    run.lines(onLine);
    let timedOut = false;
    const timer = setTimeout(() => {
      timedOut = true;
      run.stop();
    }, TIMEOUT);
    let late: ReturnType<typeof setTimeout> | undefined;
    const code = await Promise.race([
      run.closed,
      new Promise<"open">((resolve) => {
        late = setTimeout(() => resolve("open"), TIMEOUT + STOP_MS);
      }),
    ]);
    clearTimeout(timer);
    clearTimeout(late);
    check(code !== "open", `the app's output did not close within ${STOP_MS / 1000} s after it was stopped`);
    if (code !== "open") app = undefined;

    const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
    check(!timedOut, `the app did not finish within ${TIMEOUT / 1000} s; stopped it`);
    check(!steps.has("failed"), `the app's test steps failed: ${JSON.stringify(steps.get("failed"))}`);
    if (code !== "open") check(code === 0, `the app exited with ${code}`);
    check(steps.has("quit"), "the app did not reach its quit step");

    if (name === "admission") {
      const gate = steps.get("updater_gate") as
        | { passed?: boolean; marker?: boolean; identifier?: string; error?: string }
        | undefined;
      say(`updater_gate ${JSON.stringify(gate)}`);
      check(order[0] === "updater_gate", `the app's first report is ${order[0]}, not its updater gate`);
      check(
        gate?.marker === true,
        `the updater gate did not find the compiled test marker: ${JSON.stringify(gate)}`,
      );
      check(
        gate?.passed === false && gate.identifier === ctx.identifier && /identifier/.test(gate.error ?? ""),
        `the ${ctx.identifier} app's updater gate was not refused for its identifier: ${JSON.stringify(gate)}`,
      );
      const a = stepOf(steps, "admission");
      check(a?.passed === true, `the native admission check did not complete: ${failure}`);
      say(`admission ${JSON.stringify(a ?? {})}`);
    }

    if (name === "program") {
      const p = steps.get("program") as
        | { passed?: boolean; program?: string; quit_pids?: number[] }
        | undefined;
      check(p?.passed === true, `the program host check did not complete: ${failure}`);
      const w = steps.get("swap") as typeof p;
      check(w?.passed === true, `the swap check did not complete: ${failure}`);
      await Bun.sleep(1000);
      for (const [what, r] of [
        ["program", p],
        ["swap", w],
      ] as const) {
        check(
          r?.quit_pids?.length === 2,
          `the ${what} check named no processes to watch: ${JSON.stringify(r)}`,
        );
        const left = (r?.quit_pids ?? []).filter((pid) => {
          const running = programOf(ctx, pid);
          return running !== undefined && r?.program !== undefined && samePath(running, r.program);
        });
        check(
          left.length === 0,
          `the ${what} check's tool processes ${left.join(", ")} (${r?.program}) still run after the app quit`,
        );
      }
      say(`program ${JSON.stringify(p ?? {})}`);
      say(`swap ${JSON.stringify(w ?? {})}`);
    }

    if (name === "routing") {
      const r = stepOf(steps, "routing");
      check(r?.passed === true, `the routing check did not complete: ${failure}`);
      const j = stepOf(steps, "jobs");
      check(j?.passed === true, `the jobs check did not complete: ${failure}`);
      say(`routing ${JSON.stringify(r ?? {})}`);
      say(`jobs ${JSON.stringify(j ?? {})}`);
    }

    if (name === "launcher") {
      const r = stepOf(steps, "launcher");
      check(r?.passed === true, `the launcher check did not complete: ${failure}`);
      say(`launcher ${JSON.stringify(r ?? {})}`);
    }

    if (name === "vault") {
      const v = stepOf(steps, "vault");
      check(v?.passed === true, `the vault check did not complete: ${failure}`);
      const c = stepOf(steps, "client_keys");
      check(c?.passed === true, `the client-key check did not complete: ${failure}`);
      const file = join(fixtures, "client-keys");
      const clientKeys = existsSync(file)
        ? readFileSync(file, "utf8")
            .split("\n")
            .filter((k) => k.length > 0)
        : [];
      check(clientKeys.length === 2, `the client-key check noted ${clientKeys.length} keys, not 2`);
      check(
        !output.some((line) => clientKeys.some((k) => line.includes(k))),
        "a client key from the client-key check appeared on the app's stdout/stderr",
      );
      const a = stepOf(steps, "core_alias");
      check(a?.passed === true, `the core alias check did not complete: ${failure}`);
      say(`vault ${JSON.stringify(v ?? {})}`);
      say(`client keys ${JSON.stringify(c ?? {})}`);
      say(`core alias ${JSON.stringify(a ?? {})}`);
    }

    if (name === "open") {
      const o = stepOf(steps, "open");
      check(o?.passed === true, `the open check did not complete: ${failure}`);
      say(`open ${JSON.stringify(o ?? {})}`);
    }

    if (timedOut || code !== 0 || steps.has("failed")) say(`the app's last lines:\n  ${log.join("\n  ")}`);
  } finally {
    if (app) {
      const a = app;
      a.stop();
      try {
        const closed = await Promise.race([a.closed.then(() => true), Bun.sleep(STOP_MS).then(() => false)]);
        if (!closed)
          check(false, `the app's output did not close within ${STOP_MS / 1000} s after it was stopped`);
      } catch (e) {
        check(false, (e as Error).message);
      }
    }
    const work = join(fixtures, "work");
    if (name === "launcher" && existsSync(work)) {
      for (const d of [
        work,
        ...readdirSync(work, { withFileTypes: true })
          .filter((e) => e.isDirectory())
          .map((e) => join(work, e.name)),
      ])
        writeFileSync(join(d, "stop"), "");
      let last = beats(work);
      let still = [...last.keys()];
      for (const deadline = Date.now() + 15_000; still.length > 0 && Date.now() < deadline; ) {
        await Bun.sleep(1000);
        const now = beats(work);
        still = [...now].filter(([p, v]) => last.get(p) !== v).map(([p]) => p);
        last = now;
      }
      check(
        still.length === 0,
        `the launcher's agents still run after their stop files: ${still.join(", ")}`,
      );
    }
    if (terminalBefore === false && terminalRuns()) {
      const r = spawnSync("osascript", ["-e", 'tell application "Terminal" to quit'], {
        encoding: "utf8",
        timeout: 30_000,
      });
      for (const deadline = Date.now() + 10_000; terminalRuns() && Date.now() < deadline; )
        await Bun.sleep(250);
      check(
        r.status === 0 && !terminalRuns(),
        `Terminal, which this session's launches started, did not quit: ${r.status} ${r.stdout ?? ""}${r.stderr ?? ""}`,
      );
    }
    if (terminalBefore === true) say("Terminal ran before this session: its windows from this session stay");
    if (name === "open") {
      served?.stop();
      if (untrust && served) {
        try {
          untrust();
          const t = macTrusts(served.certs, fixtures);
          check(!t.ok, "macOS still trusts the session's server after its test authority was deleted");
        } catch (e) {
          check(false, `could not delete the session's test authority: ${(e as Error).message}`);
        }
      }
      if (windows) {
        const left = ctx.powershell(
          [
            "$c = 'HKCU:\\Software\\Classes'",
            "$left = @()",
            'if (Test-Path -LiteralPath "$c\\PluxyTest.jsonl") { Remove-Item -LiteralPath "$c\\PluxyTest.jsonl" -Recurse; $left += \'PluxyTest.jsonl\' }',
            '$k = Get-Item -LiteralPath "$c\\.jsonl" -ErrorAction SilentlyContinue',
            "if ($k -and $k.GetValue('') -eq 'PluxyTest.jsonl') { $k.Dispose(); Remove-Item -LiteralPath \"$c\\.jsonl\" -Recurse; $left += '.jsonl' }",
            "$left -join ','",
          ].join("; "),
        );
        check(
          left.status === 0 && left.out === "",
          `the open check left its .jsonl file type registered, removed now: ${left.status} ${left.out}`,
        );
        const junction = join(platformOpenSessions(home), "linked");
        try {
          rmdirSync(junction);
        } catch (e) {
          if ((e as NodeJS.ErrnoException).code !== "ENOENT")
            check(false, `could not remove the junction ${junction}: ${(e as Error).message}`);
        }
      }
    }
    if (core && !(await stopCore(core.proc)))
      check(false, `the test core did not exit within ${(2 * STOP_MS) / 1000} s of being stopped`);
    if (data) {
      try {
        makeRemovable(data);
      } catch (e) {
        check(false, `could not make the app's package store removable: ${(e as Error).message}`);
      }
    }
    const webview = made[1];
    for (const d of windows ? [...made, root, home, ...(runFolder ? [runFolder] : [])] : [root]) {
      try {
        if (webview) ctx.removeWhenFree(d, webview);
        else rmSync(d, { recursive: true, force: true });
      } catch (e) {
        check(false, `could not remove ${d}: ${(e as Error).message}`);
      }
    }
  }
}
