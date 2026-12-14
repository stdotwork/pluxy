import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import {
  chmodSync,
  copyFileSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  readlinkSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { basename, isAbsolute, join, relative, resolve as resolvePath } from "node:path";
import { createInterface } from "node:readline";
import { buildAccessFixtures } from "./access";
import { buildAdmissionFixtures, MARKER_FILE, PROFILE_FILE } from "./admission";
import { appImageHeader, buildSmokeAppImage, packAppImage } from "./appimage";
import { runBundled } from "./bundled";
import { buildClaudeCodeFixtures } from "./claude-code";
import { buildClaudeDesktopFixtures } from "./claude-desktop";
import { buildCodexFixtures } from "./codex";
import {
  type CoreSource,
  coreProblems,
  coreSource,
  firstRunSource,
  sentinelProblems,
  startSentinel,
  stopSentinel,
} from "./core-steps";
import { buildDeviceFixtures } from "./device";
import { type Feed, standInBrowser, startFeed } from "./feed";
import { buildFirstRunFixtures } from "./first-run";
import { buildGrokFixtures } from "./grok";
import { buildHermesFixtures } from "./hermes";
import { runInstances } from "./instances";
import { buildLauncherFixtures } from "./launcher";
import { buildOmpFixtures } from "./omp";
import { buildOpenFixtures } from "./open";
import { buildOpenCodeFixtures } from "./opencode";
import { buildPiFixtures } from "./pi";
import { descendants, webProcesses } from "./processes";
import { buildProgramFixtures } from "./program";
import { buildRoutingFixtures } from "./routing";
import { buildSaveFixtures } from "./save";
import { missingPrerequisites } from "./services";
import { buildSessionsFixtures } from "./sessions";
import { SESSIONS, selectShard } from "./shards";
import { SHOT_FILE, shotEnv } from "./shots";
import { buildSpawnFixtures } from "./spawn";
import { buildTransactionsFixtures } from "./transactions";
import { runTray } from "./tray";
import { CORE_FLAGS } from "./tray-lines";
import { runUpdate } from "./update";
import { buildUsageFixtures } from "./usage";
import { buildVaultFixtures } from "./vault";

const app = join(import.meta.dir, "..");
const next = join(app, "..");
const tauri = join(app, "src-tauri");
const tauriConf = JSON.parse(readFileSync(join(tauri, "tauri.conf.json"), "utf8"));
const identifier: string = tauriConf.identifier;
const appVersion: string = tauriConf.version;
const TEST_ID = "dev.pluxy.desktop.test";
const TEST_PRODUCT = "pluxy Test";
const commands = [
  ...readFileSync(join(tauri, "src", "command_names.rs"), "utf8").matchAll(/^\s+"(\w+)",$/gm),
].map((m) => m[1] as string);
function pluginCommands(): string[] {
  const manifests = JSON.parse(readFileSync(join(prebuilt ?? tauri, ACL_MANIFESTS), "utf8"));
  const all = new Set<string>();
  for (const [plugin, manifest] of Object.entries<{
    permissions?: Record<string, { commands?: { allow?: string[]; deny?: string[] } }>;
  }>(manifests)) {
    if (plugin === "__app-acl__") continue;
    const name = plugin.replace(/^core:/, "");
    for (const p of Object.values(manifest.permissions ?? {}))
      for (const c of [...(p.commands?.allow ?? []), ...(p.commands?.deny ?? [])])
        all.add(`plugin:${name}|${c}`);
  }
  return [...all];
}
const ACL_MANIFESTS = join("gen", "schemas", "acl-manifests.json");
const PAGE = "ext/test/probe/probe";
/** Debug builds say where; release builds "by ACL". */
const REFUSED = /not allowed( on window|\. Permissions associated| by ACL)/;
const TIMEOUT = 240_000;
const USAGE_TIMEOUT = 480_000;
const TRAY_TIMEOUT = 420_000;

type Mode = "managed" | "local" | "remote";
interface TestPackage {
  appimage: string;
  updater_pubkey: string;
  binary: string;
  update: { appimage: string; version: string; signature: string };
}
interface Artifact {
  label: string;
  bin: string;
  identifier: string;
  gate: "passes" | "refuses";
  refusal?: RegExp;
}
class SetupError extends Error {}
type Step = Record<string, unknown>;
interface Call {
  ok: boolean;
  detail: string;
}
interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}
interface Probe {
  internals: boolean;
  calls: Record<string, Call>;
  label?: string;
  url?: string;
  area?: Box;
  placed?: Box;
}

function run(cmd: string, args: string[], cwd: string, env?: NodeJS.ProcessEnv) {
  const r = spawnSync(cmd, args, { cwd, env, stdio: ["ignore", "pipe", "inherit"], encoding: "utf8" });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")} exited with ${r.status}`);
  return r.stdout;
}

function runShown(cmd: string, args: string[], cwd: string) {
  const r = spawnSync(cmd, args, { cwd, stdio: ["ignore", "inherit", "inherit"] });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")} exited with ${r.status}`);
}

async function startCore(
  tls: boolean,
  flags: string[] = [],
): Promise<{ proc: ChildProcess; base: string; key: string; config: string; ca?: string }> {
  const proc = spawn("go", ["run", "./e2e/panelcore", "-probe", ...(tls ? ["-tls"] : []), ...flags], {
    cwd: next,
    stdio: ["pipe", "pipe", "inherit"],
  });
  const line = await new Promise<string>((resolve, reject) => {
    proc.once("exit", (code) => reject(new Error(`panelcore exited with ${code}`)));
    if (proc.stdout) createInterface({ input: proc.stdout }).once("line", resolve);
  });
  return { proc, ...JSON.parse(line) };
}

function signalGroup(pid: number, signal: NodeJS.Signals) {
  try {
    process.kill(-pid, signal);
  } catch {}
}

const sessions = new Set<number>();
for (const signal of ["SIGINT", "SIGTERM"] as const) {
  process.on(signal, () => {
    void Promise.all([...sessions].map(stopSession)).finally(() => {
      removeTemporary();
      process.exit(130);
    });
  });
}

async function stopSession(pid: number) {
  signalGroup(pid, "SIGTERM");
  await Bun.sleep(10_000);
  signalGroup(pid, "SIGKILL");
  for (let i = 0; i < 3 && descendants(pid).size > 0; i++) {
    killTree(pid);
    await Bun.sleep(500);
  }
}

function killTree(pid: number) {
  for (const p of [...descendants(pid).keys(), pid]) {
    try {
      process.kill(p, "SIGKILL");
    } catch {}
  }
}

function alive(pid: number): boolean {
  try {
    const state = readFileSync(`/proc/${pid}/stat`, "utf8").split(") ")[1]?.[0];
    return state !== "Z";
  } catch {
    return false;
  }
}

interface Known {
  pid: number;
  marker: string;
}

function readKnown(dir: string): { detached: Known[]; managed: Known[] } {
  try {
    const k = JSON.parse(readFileSync(join(dir, "known.json"), "utf8"));
    return { detached: k.detached ?? [], managed: k.managed ?? [] };
  } catch {
    return { detached: [], managed: [] };
  }
}

function owned(k: Known): boolean {
  try {
    return alive(k.pid) && readFileSync(`/proc/${k.pid}/cmdline`, "utf8").includes(k.marker);
  } catch {
    return false;
  }
}

function cleanKnown(dir: string) {
  const { detached, managed } = readKnown(dir);
  for (const k of [...detached, ...managed])
    if (owned(k))
      try {
        process.kill(k.pid, "SIGKILL");
      } catch {}
}

function runs(pid: number, path: string): boolean {
  try {
    return alive(pid) && readlinkSync(`/proc/${pid}/exe`).startsWith(path);
  } catch {
    return false;
  }
}

async function managementStatus(base: string, key: string, ca?: string): Promise<number> {
  const r = await fetch(`${base}/v0/management/status`, {
    headers: { Authorization: `Bearer ${key}` },
    ...(ca ? { tls: { ca: readFileSync(ca, "utf8") } } : {}),
  } as RequestInit);
  return r.status;
}

function lastRotatedKey(root: string): string {
  return readFileSync(join(root, "rotated-keys"), "utf8").trim().split("\n").at(-1) ?? "";
}

interface Release {
  from: CoreSource;
  version: string;
}

type Suite = "window" | "window-no-tray" | "privacy" | "setup" | "access";

interface Rotation {
  coreConfig?: string;
  root?: string;
  restart?: boolean;
}

async function runApp(
  mode: Mode,
  artifact: Artifact,
  updaterKey: string,
  connection: object,
  base?: string,
  startup = false,
  noTray = false,
  key?: string,
  suite?: Suite,
  rotation: Rotation = {},
  admission = false,
  program = false,
  earlyExit = false,
  routing = false,
  vault = false,
  core?: CoreSource,
  release?: Release,
  spawnCheck = false,
  reader = false,
  usage = false,
  launcherCheck = false,
  transactions = false,
  claudeCode = false,
  openCheck = false,
  codex = false,
  save = false,
  claudeDesktop = false,
  opencode = false,
  omp = false,
  grok = false,
  hermes = false,
  pi = false,
): Promise<string[]> {
  if (currentSession === undefined)
    throw new Error(
      "runApp ran outside a session this run runs: name it in native/shards.ts and ask runsSession first",
    );
  const { label, bin } = artifact;
  const root = rotation.root ?? mkdtempSync(join(tmpdir(), `pluxy-app-native-${mode}-`));
  const problems: string[] = [];
  let feed: Feed | undefined;
  let offlineWatch: ReturnType<typeof setInterval> | undefined;
  let localKeyWatch: ReturnType<typeof setInterval> | undefined;
  const localKeys = new Set<string>();
  const check = (ok: unknown, what: string) => {
    if (!ok) problems.push(what);
  };
  try {
    const dirs = {
      home: join(root, "home"),
      config: join(root, "config"),
      data: join(root, "data"),
      cache: join(root, "cache"),
      state: join(root, "state"),
      runtime: join(root, "runtime"),
      tmp: join(root, "tmp"),
    };
    for (const d of Object.values(dirs)) mkdirSync(d, { recursive: true, mode: 0o700 });
    mkdirSync(join(dirs.config, artifact.identifier), { recursive: true });
    if (!rotation.restart)
      writeFileSync(join(dirs.config, artifact.identifier, "connection.json"), JSON.stringify(connection), {
        mode: 0o600,
      });
    const corePath = (connection as { core_path?: string }).core_path;
    if (mode === "managed" && !core && corePath)
      run(probe, ["adopt-core", join(dirs.data, artifact.identifier, "cores"), corePath], app);
    if (mode === "managed" && !core && release) {
      const trustHome = join(root, "install-home");
      mkdirSync(trustHome, { mode: 0o700 });
      const nonce = /^nonce=([0-9a-f]{64})$/m.exec(run(probe, ["trust-marker", trustHome], app))?.[1] ?? "";
      writeFileSync(
        join(trustHome, PROFILE_FILE),
        JSON.stringify({ roots: [release.from.root], updater: null }),
        {
          mode: 0o600,
        },
      );
      run(
        probe,
        ["install-core", join(dirs.data, artifact.identifier, "cores"), release.from.index, release.version],
        app,
        { ...process.env, HOME: trustHome, PLUXY_TEST_TRUST_NONCE: nonce },
      );
      rmSync(trustHome, { recursive: true, force: true });
    }
    if (!suite)
      writeFileSync(
        join(dirs.config, artifact.identifier, "window.json"),
        JSON.stringify({ close_behavior: "minimize-to-tray" }),
        { mode: 0o600 },
      );
    const quit = join(root, "quit");
    feed = startFeed(join(root, "feed"));
    const browserLog = standInBrowser(root, dirs);
    const offline = join(root, "feed-offline");
    offlineWatch = setInterval(() => {
      if (feed && existsSync(offline) && !existsSync(`${offline}-done`)) {
        feed.stop();
        writeFileSync(`${offline}-done`, "");
      }
    }, 100);
    const localKeyFile = join(dirs.data, artifact.identifier, "core", "state", "local-management-key");
    localKeyWatch = setInterval(() => {
      try {
        const k = readFileSync(localKeyFile, "utf8").trim();
        if (k) localKeys.add(k);
      } catch {}
    }, 100);
    const device =
      mode === "managed" &&
      !admission &&
      !program &&
      !routing &&
      !vault &&
      !core &&
      !spawnCheck &&
      !launcherCheck &&
      !openCheck &&
      !reader &&
      !transactions &&
      !claudeCode &&
      !codex &&
      !claudeDesktop &&
      !opencode &&
      !omp &&
      !grok &&
      !hermes &&
      !pi &&
      !usage &&
      !save &&
      suite !== "access" &&
      suite !== "setup"
        ? join(root, "device")
        : undefined;
    const access = suite === "access" ? join(root, "access") : undefined;
    if (access) {
      mkdirSync(access);
      writeFileSync(
        join(dirs.config, identifier, "device-registries.json"),
        JSON.stringify(buildAccessFixtures(access)),
      );
      // With recent files, a folder chooser opens in its Recent view, where an entered folder cannot be
      // chosen (GTK 3.24 gtkfilechooserwidget.c gtk_file_chooser_widget_get_files); without, it opens in a
      // folder (startup mode falls back to the current folder).
      mkdirSync(join(dirs.config, "gtk-3.0"), { recursive: true });
      writeFileSync(
        join(dirs.config, "gtk-3.0", "settings.ini"),
        "[Settings]\ngtk-recent-files-enabled=false\n",
      );
    }
    const curated = device || admission ? join(root, "curated") : undefined;
    let nonce = "";
    let roots: object[] = [];
    const programDir = program ? join(root, "program") : undefined;
    if (programDir) {
      mkdirSync(programDir);
      const f = buildProgramFixtures(programDir, dirs.home, programFixture);
      nonce = f.nonce;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const routingDir = routing ? join(root, "routing") : undefined;
    if (routingDir) {
      mkdirSync(routingDir);
      const f = buildRoutingFixtures(routingDir, dirs.home, programFixture);
      nonce = f.nonce;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const vaultDir = vault ? join(root, "vault") : undefined;
    let canaries: string[] = [];
    if (vaultDir) {
      mkdirSync(vaultDir);
      const f = buildVaultFixtures(vaultDir, dirs.home, programFixture);
      nonce = f.nonce;
      canaries = f.canaries;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const spawnDir = spawnCheck ? join(root, "spawn") : undefined;
    let spawnEnv: Record<string, string> = {};
    if (spawnDir) {
      mkdirSync(spawnDir);
      const f = buildSpawnFixtures(spawnDir, dirs.home, programFixture);
      nonce = f.nonce;
      canaries = f.canaries;
      spawnEnv = f.env;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const launcherDir = launcherCheck ? join(root, "launcher") : undefined;
    let launcherBin: string | undefined;
    if (launcherDir) {
      mkdirSync(launcherDir);
      const f = buildLauncherFixtures(
        launcherDir,
        dirs.home,
        programFixture,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const openDir = openCheck ? join(root, "open") : undefined;
    if (openDir) {
      mkdirSync(openDir);
      const f = buildOpenFixtures(openDir, dirs.home, programFixture, executionProgram, executionManifest);
      nonce = f.nonce;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const sessionsDir = reader ? join(root, "sessions") : undefined;
    if (sessionsDir) {
      mkdirSync(sessionsDir);
      const f = buildSessionsFixtures(sessionsDir, dirs.home, appTools, sessionsReader, {
        execution: executionProgram,
        manifest: executionManifest,
        opener: programFixture,
      });
      nonce = f.nonce;
      canaries = f.canaries;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const usageDir = usage ? join(root, "usage") : undefined;
    if (usageDir) {
      mkdirSync(usageDir);
      const f = buildUsageFixtures(
        usageDir,
        dirs.home,
        appTools,
        join(appToolsTarget, "debug"),
        programFixture,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const transactionsDir = transactions ? join(root, "transactions") : undefined;
    if (transactionsDir) {
      mkdirSync(transactionsDir);
      const f = buildTransactionsFixtures(transactionsDir, dirs.home, appTools, fixtureWriter);
      nonce = f.nonce;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const saveDir = save ? join(root, "save") : undefined;
    if (saveDir) {
      mkdirSync(saveDir);
      const f = buildSaveFixtures(saveDir, dirs.home, programFixture);
      nonce = f.nonce;
      canaries = f.canaries;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const claudeCodeDir = claudeCode ? join(root, "claude-code") : undefined;
    if (claudeCodeDir) {
      mkdirSync(claudeCodeDir);
      const f = buildClaudeCodeFixtures(
        claudeCodeDir,
        dirs.home,
        claudeCodeProgram,
        claudeCodeManifest,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const setupDir = suite === "setup" ? join(root, "setup") : undefined;
    if (setupDir) {
      mkdirSync(setupDir);
      const f = buildFirstRunFixtures(setupDir, dirs.home);
      nonce = f.nonce;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const codexDir = codex ? join(root, "codex") : undefined;
    if (codexDir) {
      mkdirSync(codexDir);
      const f = buildCodexFixtures(
        codexDir,
        dirs.home,
        next,
        codexProgram,
        codexManifest,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const claudeDesktopDir = claudeDesktop ? join(root, "claude-desktop") : undefined;
    if (claudeDesktopDir) {
      mkdirSync(claudeDesktopDir);
      const f = buildClaudeDesktopFixtures(
        claudeDesktopDir,
        dirs.home,
        claudeDesktopProgram,
        claudeDesktopManifest,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const opencodeDir = opencode ? join(root, "opencode") : undefined;
    if (opencodeDir) {
      mkdirSync(opencodeDir);
      const f = buildOpenCodeFixtures(
        opencodeDir,
        dirs.home,
        dirs.config,
        opencodeProgram,
        opencodeManifest,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const ompDir = omp ? join(root, "omp") : undefined;
    if (ompDir) {
      mkdirSync(ompDir);
      const f = buildOmpFixtures(
        ompDir,
        dirs.home,
        ompProgram,
        ompManifest,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const grokDir = grok ? join(root, "grok") : undefined;
    if (grokDir) {
      mkdirSync(grokDir);
      const f = buildGrokFixtures(
        grokDir,
        dirs.home,
        grokProgram,
        grokManifest,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const hermesDir = hermes ? join(root, "hermes") : undefined;
    if (hermesDir) {
      mkdirSync(hermesDir);
      const f = buildHermesFixtures(
        hermesDir,
        dirs.home,
        hermesProgram,
        hermesManifest,
        executionProgram,
        executionManifest,
      );
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    const piDir = pi ? join(root, "pi") : undefined;
    if (piDir) {
      mkdirSync(piDir);
      const f = buildPiFixtures(piDir, dirs.home, piProgram, piManifest, executionProgram, executionManifest);
      nonce = f.nonce;
      canaries = f.canaries;
      launcherBin = f.bin;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries: f.registries }),
      );
    }
    if (curated) {
      mkdirSync(curated);
      if (device) mkdirSync(device);
      const a = buildAdmissionFixtures(curated, dirs.home);
      nonce = a.nonce;
      roots = JSON.parse(readFileSync(join(dirs.home, PROFILE_FILE), "utf8")).roots;
      const registries = admission
        ? a.registries
        : [
            ...(buildDeviceFixtures(device as string) as { registries: object[] }).registries,
            ...a.registries.filter((r) => r.name === "curated"),
          ];
      writeFileSync(
        join(dirs.config, artifact.identifier, "device-registries.json"),
        JSON.stringify({ version: 0, registries }),
      );
    } else if (rotation.restart) {
      nonce = JSON.parse(readFileSync(join(dirs.home, MARKER_FILE), "utf8")).nonce;
    } else if (
      !programDir &&
      !routingDir &&
      !vaultDir &&
      !spawnDir &&
      !sessionsDir &&
      !launcherDir &&
      !openDir &&
      !usageDir &&
      !transactionsDir &&
      !saveDir &&
      !claudeCodeDir &&
      !codexDir &&
      !claudeDesktopDir &&
      !opencodeDir &&
      !ompDir &&
      !grokDir &&
      !hermesDir &&
      !piDir &&
      !setupDir
    ) {
      try {
        nonce = /^nonce=([0-9a-f]{64})$/m.exec(run(probe, ["trust-marker", dirs.home], app))?.[1] ?? "";
        if (!nonce) throw new Error("it printed no nonce");
      } catch (e) {
        check(false, `the test trust marker was not written: ${(e as Error).message}`);
      }
    }
    if (!rotation.restart)
      writeFileSync(
        join(dirs.home, PROFILE_FILE),
        JSON.stringify({ roots, updater: { kind: "test", public_key: updaterKey } }),
        { mode: 0o600 },
      );
    const keyFile = join(root, "key-input");
    const rotatedFile = join(root, "rotated-keys");
    const wrongKey = randomUUID();
    if (key) writeFileSync(keyFile, JSON.stringify({ key, wrong: wrongKey }), { mode: 0o600 });
    const shots = shotEnv(`${currentSession}-${mode}`);
    const env: Record<string, string> = {
      PATH: `${launcherBin ? `${launcherBin}:` : ""}${process.env.PATH ?? "/usr/bin:/bin"}`,
      LANG: "C.UTF-8",
      HOME: dirs.home,
      XDG_CONFIG_HOME: dirs.config,
      XDG_DATA_HOME: dirs.data,
      XDG_CACHE_HOME: dirs.cache,
      XDG_STATE_HOME: dirs.state,
      XDG_RUNTIME_DIR: dirs.runtime,
      TMPDIR: dirs.tmp,
      PLUXY_TEST_TRUST_NONCE: nonce,
      WEBKIT_DISABLE_DMABUF_RENDERER: "1",
      LIBGL_ALWAYS_SOFTWARE: "1",
      NO_AT_BRIDGE: "1",
      GTK_USE_PORTAL: access ? "1" : "0",
      // The FUSE-free way to run an AppImage.
      APPIMAGE_EXTRACT_AND_RUN: "1",
      PLUXY_APP_TEST_PAGE: PAGE,
      PLUXY_APP_TEST_QUIT: quit,
      PLUXY_APP_TEST_FEED: feed.url,
      PLUXY_APP_TEST_FEED_OTHER: feed.other,
      PLUXY_APP_TEST_FEED_CA: feed.ca,
      PLUXY_APP_TEST_FEED_OFFLINE: offline,
      PLUXY_APP_TEST_BROWSER_LOG: browserLog,
      PLUXY_APP_TEST_STATE: join(root, "state.json"),
      PLUXY_APP_TEST_TRAY_HOLD: join(root, "tray-hold"),
      ...(device ? { PLUXY_APP_TEST_DEVICE: device, PLUXY_APP_TEST_CURATED: curated as string } : {}),
      ...(access ? { PLUXY_APP_TEST_ACCESS: access, PLUXY_APP_TEST_ACCESS_HOLD: join(access, "hold") } : {}),
      ...(admission ? { PLUXY_APP_TEST_ADMISSION: curated as string } : {}),
      ...(programDir ? { PLUXY_APP_TEST_PROGRAM: programDir, PLUXY_TEST_PROGRAM_CANARY: randomUUID() } : {}),
      ...(routingDir ? { PLUXY_APP_TEST_ROUTING: routingDir } : {}),
      ...(vaultDir ? { PLUXY_APP_TEST_VAULT: vaultDir } : {}),
      ...(spawnDir ? { PLUXY_APP_TEST_SPAWN: spawnDir, ...spawnEnv } : {}),
      ...(launcherDir ? { PLUXY_APP_TEST_LAUNCHER: launcherDir, PLUXY_APP_TEST_PROBE: probe } : {}),
      ...(openDir ? { PLUXY_APP_TEST_OPEN: openDir, PLUXY_APP_TEST_OPENERS: join(openDir, "bin") } : {}),
      ...(sessionsDir
        ? { PLUXY_APP_TEST_SESSIONS: sessionsDir, PLUXY_APP_TEST_OPENERS: join(sessionsDir, "opener", "bin") }
        : {}),
      ...(transactionsDir ? { PLUXY_APP_TEST_TRANSACTIONS: transactionsDir } : {}),
      ...(claudeCodeDir ? { PLUXY_APP_TEST_CLAUDE_CODE: claudeCodeDir } : {}),
      ...(codexDir ? { PLUXY_APP_TEST_CODEX: codexDir } : {}),
      ...(claudeDesktopDir ? { PLUXY_APP_TEST_CLAUDE_DESKTOP: claudeDesktopDir } : {}),
      ...(opencodeDir ? { PLUXY_APP_TEST_OPENCODE: opencodeDir } : {}),
      ...(ompDir ? { PLUXY_APP_TEST_OMP: ompDir } : {}),
      ...(grokDir ? { PLUXY_APP_TEST_GROK: grokDir } : {}),
      ...(hermesDir ? { PLUXY_APP_TEST_HERMES: hermesDir } : {}),
      ...(piDir ? { PLUXY_APP_TEST_PI: piDir } : {}),
      ...(usageDir ? { PLUXY_APP_TEST_USAGE: usageDir } : {}),
      ...(saveDir ? { PLUXY_APP_TEST_SAVE: saveDir } : {}),
      ...(startup ? { PLUXY_APP_TEST_STARTUP_SUITE: artifact.identifier } : {}),
      ...(noTray ? { PLUXY_APP_TEST_NO_TRAY: "1" } : {}),
      ...(key ? { PLUXY_APP_TEST_KEY_FILE: keyFile } : {}),
      ...shots,
      ...(setupDir && shots[SHOT_FILE] ? { PLUXY_APP_TEST_SETUP_SHOT: shots[SHOT_FILE] } : {}),
      PLUXY_APP_TEST_ROTATED_FILE: rotatedFile,
      ...(rotation.coreConfig ? { PLUXY_APP_TEST_CORE_CONFIG: rotation.coreConfig } : {}),
      ...(rotation.restart ? { PLUXY_APP_TEST_ROTATION_RESTART: "1" } : {}),
      ...(suite
        ? {
            PLUXY_APP_TEST_WINDOW_BIN: bin,
            PLUXY_APP_TEST_PROBE: probe,
            PLUXY_APP_TEST_IDENTIFIER: artifact.identifier,
          }
        : {}),
      ...(earlyExit ? { PLUXY_APP_TEST_EARLY_EXIT: "1" } : {}),
    };
    const trustReady = join(root, "trust-ready");
    if (core) {
      env.PLUXY_APP_TEST_CORE_SOURCE = core.index;
      env.PLUXY_APP_TEST_CORE_CUSTOM = core.custom;
      env.PLUXY_APP_TEST_TRUST_READY = trustReady;
    }
    const session = [
      process.execPath,
      join(import.meta.dir, "session.ts"),
      probe,
      appImage,
      randomUUID(),
      suite
        ? join(
            import.meta.dir,
            suite === "access"
              ? "access-suite.ts"
              : suite === "privacy"
                ? "privacy.ts"
                : suite === "setup"
                  ? "setup.ts"
                  : "window.ts",
          )
        : bin,
    ];
    const xvfb = ["xvfb-run", "-a", "-s", "-screen 0 1280x800x24 -nolisten tcp", ...session];
    const proc = spawn("dbus-run-session", ["--", ...xvfb], {
      env,
      // Some xvfb-run versions send the program's stderr to stdout: read both.
      stdio: ["ignore", "pipe", "pipe"],
      detached: true,
    });
    const steps = new Map<string, Step>();
    const order: string[] = [];
    const reached: string[] = [];
    const assets: { label: string; path: string; status: number }[] = [];
    let before = 0;
    let after = -1;
    const pid = proc.pid ?? 0;
    sessions.add(pid);
    let ready = false;
    let attempts = 0;
    if (!proc.stderr || !proc.stdout) throw new Error("the app's output is not piped");
    const log: string[] = [];
    const setup: string[] = [];
    const output: string[] = [];
    let suitePassed = false;
    const onLine = (line: string) => {
      output.push(line);
      if (key && [key, wrongKey].some((canary) => line.includes(canary))) {
        problems.push("management key appeared on stdout/stderr");
        return;
      }
      if (canaries.some((canary) => line.includes(canary))) {
        problems.push(
          reader
            ? "the session reader check's canary appeared on stdout/stderr"
            : usage
              ? "the usage check's Codex, Claude Code, Oh My Pi, Pi or OpenCode canary appeared on stdout/stderr"
              : save
                ? "the save-file check's content appeared on stdout/stderr"
                : "the vault or spawn check's key or a canary appeared on stdout/stderr",
        );
        return;
      }
      const driver = /^(window|privacy|setup|access): /.exec(line)?.[1];
      if (driver) {
        console.log(`  ${mode} | ${line}`);
        if (line.startsWith(`${driver}: suite passed`)) suitePassed = true;
        return;
      }
      if (line.startsWith("native-recovery: ")) {
        console.log(`  ${mode} | ${line}`);
        return;
      }
      if (line.startsWith("native-prereq: ")) {
        console.log(`  ${label} | ${line}`);
        if (line === "native-prereq: ready") ready = true;
        if (line.startsWith("native-prereq: FAILED "))
          setup.push(line.slice("native-prereq: FAILED ".length));
        return;
      }
      if (line.startsWith("native-test: recovery-attempt ")) attempts++;
      const m = /^native-test: (\w+) (.*)$/.exec(line);
      if (!m) {
        if (process.env.PLUXY_APP_TEST_VERBOSE) console.error(`  ${label} | ${line}`);
        log.push(line);
        if (log.length > 60) log.shift();
        return;
      }
      const [, step, json] = m as unknown as [string, string, string];
      const value = JSON.parse(json);
      if (step === "reached") {
        reached.push(value.webview);
        return;
      }
      if (step === "asset") {
        assets.push(value);
        return;
      }
      steps.set(step, value);
      order.push(step);
      if (step === "core_no_roots" && core) {
        writeFileSync(
          join(dirs.home, PROFILE_FILE),
          JSON.stringify({ roots: [core.root], updater: { kind: "test", public_key: updaterKey } }),
          { mode: 0o600 },
        );
        writeFileSync(trustReady, "");
      }
      if (step.startsWith("core_")) console.log(`  ${label} | ${step} ${json}`);
      if (step === "save_progress") console.log(`  ${label} | save steps passed: ${value.passed.join(", ")}`);
      if (step === "confirmations")
        console.log(`  ${label} | native confirmations: ${JSON.stringify(value)}`);
      if (step === "frame") before = webProcesses(pid);
      if (step === "closed") {
        setTimeout(() => {
          after = webProcesses(pid);
        }, 3000);
      }
    };
    for (const stream of [proc.stdout, proc.stderr]) createInterface({ input: stream }).on("line", onLine);
    let stopping: Promise<void> | undefined;
    const code = await new Promise<number | null>((resolve) => {
      const limit = usage ? USAGE_TIMEOUT : TIMEOUT;
      const timer = setTimeout(() => {
        problems.push(`the app did not finish within ${limit / 1000}s`);
        stopping = stopSession(pid);
      }, limit);
      proc.on("close", (c) => {
        clearTimeout(timer);
        resolve(c);
      });
    });
    await stopping;
    sessions.delete(pid);

    if (!ready) {
      throw new SetupError(
        setup.length > 0 ? setup.join("\n") : `the session ended (${code}) before it was ready`,
      );
    }
    check(code === 0, `the app exited with ${code}`);
    const rotated = existsSync(rotatedFile)
      ? readFileSync(rotatedFile, "utf8")
          .split("\n")
          .filter((k) => k.length > 0)
      : [];
    check(
      !output.some((line) => rotated.some((k) => line.includes(k))),
      "a management key from the rotation check appeared on stdout/stderr",
    );
    const keysDir = vaultDir ?? spawnDir;
    const clientKeysFile = keysDir ? join(keysDir, "client-keys") : undefined;
    const clientKeys =
      clientKeysFile && existsSync(clientKeysFile)
        ? readFileSync(clientKeysFile, "utf8")
            .split("\n")
            .filter((k) => k.length > 0)
        : [];
    check(
      !output.some((line) => clientKeys.some((k) => line.includes(k))),
      "a client key from the client-key check appeared on stdout/stderr",
    );
    if (suite) {
      check(suitePassed, `the ${suite} checks failed`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode}: ${suite} ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }
    check(!steps.has("failed"), `the app's test steps failed: ${JSON.stringify(steps.get("failed"))}`);
    if (earlyExit) {
      const held = steps.get("early_exit_held");
      check(
        held?.callback_ran === true,
        `the core's exit callback did not run first: ${JSON.stringify(held)}`,
      );
      const end = steps.get("early_exit") as
        | { view?: { core?: { state?: string; pid?: number } } }
        | undefined;
      const core = end?.view?.core;
      check(
        core?.state === "running" && core.pid,
        `a core that exited before the app state existed was not recovered: ${JSON.stringify(end)}`,
      );
      check(attempts === 1, `${attempts} recovery attempts, want 1`);
      await Bun.sleep(1000);
      check(!core?.pid || !alive(core.pid), `the recovered core ${core?.pid} still runs after the app quit`);
      if (problems.length > 0)
        console.log(`${mode} early exit: the app's last lines:\n  ${log.join("\n  ")}`);
      else
        console.log(
          `  ${mode} | native-recovery: a core that exited before the app state existed was recovered`,
        );
      return problems;
    }

    if (rotation.restart) {
      const restarted = steps.get("rotation_restart");
      check(
        restarted?.signed_in === true && restarted?.status === 200 && Number(restarted?.refused) > 0,
        `the restart after rotation did not sign in on the kept key: ${JSON.stringify(restarted)}`,
      );
      console.log(`  ${mode} | after restart: ${JSON.stringify(restarted ?? {})}`);
      console.log(`${mode}: restart ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (program) {
      const p = steps.get("program") as
        | { passed?: boolean; program?: string; quit_pids?: number[] }
        | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(p?.passed === true, `the program host check did not complete: ${failure}`);
      const w = steps.get("swap") as typeof p;
      check(w?.passed === true, `the swap check did not complete: ${failure}`);
      await Bun.sleep(1000);
      for (const [what, r] of [
        ["program", p],
        ["swap", w],
      ] as const) {
        const left = (r?.quit_pids ?? []).filter((pid) => runs(pid, r?.program ?? ""));
        check(
          r?.quit_pids?.length === 2,
          `the ${what} check named no processes to watch: ${JSON.stringify(r)}`,
        );
        check(left.length === 0, `the tool's processes ${left.join(", ")} still run after the app quit`);
        for (const pid of left) killTree(pid);
      }
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} program ${JSON.stringify(p ?? {})}`);
      console.log(`${mode} swap ${JSON.stringify(w ?? {})}`);
      console.log(`${mode}: program ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (routing) {
      const r = steps.get("routing") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the routing check did not complete: ${failure}`);
      const j = steps.get("jobs") as { passed?: boolean } | undefined;
      check(j?.passed === true, `the jobs check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} routing ${JSON.stringify(r ?? {})}`);
      console.log(`${mode} jobs ${JSON.stringify(j ?? {})}`);
      console.log(`${mode}: routing ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (spawnDir) {
      const r = steps.get("spawn") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the spawn check did not complete: ${failure}`);
      const k = steps.get("spawn_keys") as { passed?: boolean } | undefined;
      check(k?.passed === true, `the launch client-key check did not complete: ${failure}`);
      await Bun.sleep(1000);
      const known = readKnown(spawnDir);
      if (r?.passed === true) {
        check(known.detached.length > 0, "the spawn check named no detached agent to watch");
        check(known.managed.length > 0, "the spawn check named no managed runtime to watch");
        for (const k of known.detached)
          check(owned(k), `the detached agent ${k.pid} did not outlive the app`);
        for (const k of known.managed)
          check(!owned(k), `the managed runtime's process ${k.pid} still runs after the app quit`);
      }
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} spawn ${JSON.stringify(r ?? {})}`);
      console.log(`${mode} spawn_keys ${JSON.stringify(k ?? {})}`);
      console.log(`${mode}: spawn ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (launcherDir) {
      const r = steps.get("launcher") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the launcher check did not complete: ${failure}`);
      await Bun.sleep(1000);
      const known = readKnown(launcherDir);
      if (r?.passed === true) {
        check(known.detached.length > 0, "the launcher check named no launched agent to watch");
        for (const k of known.detached)
          check(owned(k), `the launched agent ${k.pid} did not outlive the app`);
      }
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} launcher ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: launcher ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (openDir) {
      const r = steps.get("open") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the open check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} open ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: open ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (claudeCode) {
      const r = steps.get("claude_code") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the Claude Code check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} claude-code ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: claude-code ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (codex) {
      const r = steps.get("codex") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the Codex check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} codex ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: codex ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (claudeDesktop) {
      const r = steps.get("claude_desktop") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the Claude Desktop check did not complete: ${failure}`);
      const cfg = JSON.parse(
        readFileSync(join(dirs.data, artifact.identifier, "core", "config.json"), "utf8"),
      );
      const coreKeys = [cfg.management_key, ...(cfg.client_keys ?? []), ...localKeys].filter(
        (k) => typeof k === "string",
      );
      check(localKeys.size > 0, "core's local key was never seen while the app ran");
      check(
        coreKeys.length > 1 && !output.some((line) => coreKeys.some((k) => line.includes(k))),
        "a key of the app's core appeared on stdout/stderr",
      );
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} claude-desktop ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: claude-desktop ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (opencode) {
      const r = steps.get("opencode") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the OpenCode check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} opencode ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: opencode ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (omp) {
      const r = steps.get("omp") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the Oh My Pi check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} omp ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: omp ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (grok) {
      const r = steps.get("grok") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the Grok Build check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} grok ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: grok ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (hermes) {
      const r = steps.get("hermes") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the Hermes Agent check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} hermes ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: hermes ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (pi) {
      const r = steps.get("pi") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the Pi check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} pi ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: pi ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (transactions) {
      const r = steps.get("transactions") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the transaction library check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} transactions ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: transactions ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (save) {
      const r = steps.get("save") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      const passed = (steps.get("save_progress") as { passed?: string[] } | undefined)?.passed ?? [];
      check(
        r?.passed === true,
        `the save-file check did not complete: ${failure} (steps passed: ${passed.join(", ") || "none"})`,
      );
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} save ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: save ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (usage) {
      const r = steps.get("usage") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the usage hub check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} usage ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: usage ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (reader) {
      const r = steps.get("sessions") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the session reader check did not complete: ${failure}`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} sessions ${JSON.stringify(r ?? {})}`);
      console.log(`${mode}: sessions ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (vault) {
      const r = steps.get("vault") as { passed?: boolean } | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(r?.passed === true, `the vault check did not complete: ${failure}`);
      const c = steps.get("client_keys") as { passed?: boolean } | undefined;
      check(c?.passed === true, `the client-key check did not complete: ${failure}`);
      check(clientKeys.length === 2, `the client-key check noted ${clientKeys.length} keys, not 2`);
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} vault ${JSON.stringify(r ?? {})}`);
      console.log(`${mode} client keys ${JSON.stringify(c ?? {})}`);
      console.log(`${mode}: vault ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    const checkGate = () => {
      const gate = steps.get("updater_gate") as
        | { passed?: boolean; marker?: boolean; identifier?: string; product?: string; error?: string }
        | undefined;
      console.log(`${label} updater_gate ${JSON.stringify(gate)}`);
      check(order[0] === "updater_gate", `the app's first report is ${order[0]}, not its updater gate`);
      check(
        gate?.marker === true,
        `the updater gate did not find the compiled test marker: ${JSON.stringify(gate)}`,
      );
      if (artifact.gate === "passes") {
        check(
          gate?.passed === true && gate.identifier === TEST_ID && gate.product === TEST_PRODUCT,
          `the test package's updater gate did not pass as ${TEST_ID}/${TEST_PRODUCT}: ${JSON.stringify(gate)}`,
        );
      } else {
        check(
          gate?.passed === false &&
            gate.identifier === identifier &&
            (artifact.refusal ?? /identifier/).test(gate.error ?? ""),
          `the ${identifier} app's updater gate was not refused as ${artifact.refusal ?? "for its identifier"}: ${JSON.stringify(gate)}`,
        );
      }
    };

    if (admission) {
      checkGate();
      const a = steps.get("admission");
      check(a?.passed === true, "the native admission check did not complete");
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode} admission ${JSON.stringify(a ?? {})}`);
      console.log(`${mode}: admission ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (core) {
      checkGate();
      problems.push(...coreProblems(steps, core));
      if (problems.length > 0) console.log(`${mode}: the app's last lines:\n  ${log.join("\n  ")}`);
      console.log(`${mode}: core steps ${problems.length === 0 ? "ok" : "FAILED"}`);
      return problems;
    }

    if (startup) {
      check(
        log.some((l) => l.startsWith("startup preferences passed:")),
        "startup suite gave no success report",
      );
      console.log(`${mode}: startup ${problems.length === 0 ? "ok" : "FAILED"}`);
      for (const line of log) console.log(line);
      return problems;
    }

    checkGate();
    check(
      steps.get("recovery")?.ok === true,
      `tray/recovery check: ${JSON.stringify(steps.get("recovery"))}`,
    );

    if (key) {
      const entry = steps.get("keyentry");
      for (const field of [
        "good",
        "bad_preserved",
        "cancel_preserved",
        "session",
        "remember",
        "webviews_clean",
        "events_clean",
      ])
        check(entry?.[field] === true, `native key entry did not prove ${field}`);
      console.log(`  ${label} | native key entry: ${JSON.stringify(entry ?? {})}`);
    }

    const main = steps.get("main") as Probe | undefined;
    check(main?.internals, "the window's webview has no IPC");
    const got = main?.calls.connection_get;
    const view = got?.ok ? JSON.parse(got.detail) : undefined;
    check(view?.mode === mode, `the window's connection is ${JSON.stringify(view)}`);
    check(view?.signed_in === true, "the app is not signed in");
    check(base === undefined || view?.target === base, `the app's target is ${view?.target}, not ${base}`);
    for (const [cmd, c] of Object.entries(main?.calls ?? {})) {
      if (cmd !== "connection_get")
        check(!/not allowed/i.test(c.detail), `the window was refused ${cmd}: ${c.detail}`);
    }
    check((steps.get("status") as { status?: number })?.status === 200, "core's status did not come through");

    const page = steps.get("page") as Probe | undefined;
    check(page?.internals, "the page webview has no IPC, so the probe proves nothing");
    check(page?.url === "pluxy-page://localhost/", `the page webview shows ${page?.url}`);
    const area = page?.area;
    const placed = page?.placed;
    const near = (a?: number, b?: number) => a !== undefined && b !== undefined && Math.abs(a - b) <= 2;
    check(
      area && placed && (["x", "y", "width", "height"] as const).every((k) => near(area[k], placed[k])),
      `the page webview is at ${JSON.stringify(placed)}, the page area at ${JSON.stringify(area)}`,
    );
    const allocation = steps.get("page_allocation") as
      | { ok?: boolean; top?: { ok?: boolean }; scrolled?: { ok?: boolean } }
      | undefined;
    check(
      allocation?.ok === true && allocation.top?.ok === true && allocation.scrolled?.ok === true,
      `the page webview after the window shrank: ${JSON.stringify(allocation)}`,
    );
    console.log(`${mode} page_allocation ${JSON.stringify(allocation)}`);
    const plugins = pluginCommands();
    check(plugins.length > 0, "no plugin commands in Tauri's ACL manifests");
    for (const cmd of [...commands, ...plugins])
      check(page?.calls[cmd], `the page webview's probe did not try ${cmd}`);
    for (const [cmd, c] of Object.entries(page?.calls ?? {})) {
      check(!c.ok && REFUSED.test(c.detail), `${cmd} from the page webview: ${JSON.stringify(c)}`);
    }
    check(reached.length > 0, "no command was reached at all");
    check(
      reached.every((w) => w === "main"),
      `commands were reached from ${[...new Set(reached)].join(", ")}`,
    );

    const frame = steps.get("frame") as Record<string, { status: string; detail: string }> | undefined;
    check(frame && Object.keys(frame).length >= 10, "the page sent no report");
    for (const [what, r] of Object.entries(frame ?? {})) {
      const fine = r.status === "blocked" || (r.status === "attempted" && what === "native message handler");
      check(fine, `from the page's frame, "${what}" ${r.status}: ${r.detail}`);
    }

    const invoked = steps.get("frame_invoke") as Probe | undefined;
    check(invoked?.internals === false, `the page's frame has a Tauri bridge: ${JSON.stringify(invoked)}`);
    for (const cmd of [...commands, ...plugins])
      check(invoked?.calls?.[cmd], `the page's frame did not try ${cmd}`);
    for (const [cmd, c] of Object.entries(invoked?.calls ?? {}))
      check(!c.ok, `${cmd} from the page's frame: ${JSON.stringify(c)}`);

    type OffsiteTry = {
      url: string;
      error?: unknown;
      stopped?: string | null;
      refused?: boolean;
      allowed?: unknown[];
      replaced?: unknown[];
      stayed?: boolean;
      open?: boolean;
    };
    const offsite = steps.get("frame_offsite") as { tried?: OffsiteTry[]; probe_hits?: number } | undefined;
    check(
      offsite?.tried?.length === 4,
      `the page's frame did not try to leave its site: ${JSON.stringify(offsite)}`,
    );
    check(offsite?.probe_hits === 0, `an off-site try reached the page scheme: ${JSON.stringify(offsite)}`);
    for (const t of offsite?.tried ?? []) {
      const seen = JSON.stringify(t);
      check(t.error == null, `the page's frame could not try ${t.url}: ${seen}`);
      check(
        (t.stopped === "hook" && t.refused === true) || t.stopped === "frame-src",
        `nothing shows where ${t.url} stopped: ${seen}`,
      );
      check(t.allowed?.length === 0, `the app allowed the frame to ${t.url}: ${seen}`);
      check(
        t.stayed === true && t.open === true,
        `the page's frame or channel did not hold for ${t.url}: ${seen}`,
      );
    }
    console.log(`${label} frame_offsite ${JSON.stringify(offsite)}`);

    for (const [step, expected] of [
      ["ingress_site", { attempts: 1, arrivals: 0, blocked: true }],
      ["ingress_recovery", { error: "unavailable", control: true }],
      [
        "ingress_navigation",
        { native_closed: true, wrapper_closed_suppressed: true, status: 409, window_closed: true },
      ],
      ["ingress_closed", { closed: 204, subsequent_call: 409 }],
      [
        "http_navigation",
        {
          native_closed: true,
          status: 409,
          wrapper_closed_suppressed: true,
          window_closed: true,
          fragment_open: true,
        },
      ],
    ] as const) {
      const value = steps.get(step);
      check(
        value && Object.entries(expected).every(([key, want]) => value[key] === want),
        `${step} evidence missing or wrong: ${JSON.stringify(value)}`,
      );
      console.log(`${label} ${step} ${JSON.stringify(value)}`);
    }

    const ingress = steps.get("ingress");
    check(ingress?.control === true, "the native ingress check did not finish");
    if (ingress) console.log(`${label} native ingress ${JSON.stringify(ingress)}`);

    check(steps.get("confirmations")?.passed === true, "native confirmation checks did not complete");

    checkRelease(steps.get("release"), feed, browserLog, artifact.gate, check);
    console.log(`${mode} release ${JSON.stringify(steps.get("release"))}`);
    const rotationStep = steps.get("rotation");
    const managed = mode === "managed";
    const wanted = {
      refused: true,
      control: true,
      cancelled: true,
      rotated: true,
      old_refused: true,
      new_works: true,
      kept: managed ? "core" : "device",
      session: !managed,
      recovery: !managed,
      webviews_clean: true,
      page_audited: !managed,
      outlived_window: !managed,
      replaced: !managed,
      connection_shown: !managed,
      no_launch_notice: true,
    };
    check(
      rotationStep && Object.entries(wanted).every(([k, want]) => rotationStep[k] === want),
      `native rotation evidence missing or wrong: ${JSON.stringify(rotationStep)}`,
    );
    check(rotated.length === (managed ? 2 : 4), `the rotation check recorded ${rotated.length} keys`);
    console.log(`  ${mode} | native rotation: ${JSON.stringify(rotationStep ?? {})}`);
    if (device) {
      const d = steps.get("device") as
        | { passed?: boolean; v2_label?: string; digests?: Record<string, string>; normal_build?: string }
        | undefined;
      const failure = (steps.get("failed") as { error?: string } | undefined)?.error ?? "no report";
      check(d?.passed === true, `the device catalog check did not complete: ${failure}`);
      check(
        d?.normal_build === "unverified",
        `the normal build did not install the curated native tool as unverified: ${JSON.stringify(d?.normal_build)}`,
      );
      const dg = d?.digests ?? {};
      const served = (label: string | undefined, digest: string | undefined, status: number) =>
        assets.some((a) => a.label === label && a.path.includes(`/${digest}/`) && a.status === status);
      check(
        dg.notes2 && served(d?.v2_label, dg.notes2, 200),
        `the asset scheme did not serve 2.0.0 to ${d?.v2_label}`,
      );
      check(
        dg.notes1 && served(d?.v2_label, dg.notes1, 404),
        `the asset scheme did not refuse 1.0.0 to ${d?.v2_label}`,
      );
      for (const k of ["spoof", "pluxy_local", "notes3"])
        check(
          dg[k] && !assets.some((a) => a.path.includes(`/${dg[k]}/`) && a.status === 200),
          `the asset scheme served refused package ${k}`,
        );
      console.log(
        `${mode} device ${JSON.stringify(d ?? { failed: failure })} (${assets.length} asset requests)`,
      );
    }

    const closed = steps.get("closed") as
      | { webviews: string[]; tray: boolean; core_pid?: number }
      | undefined;
    check(closed?.tray, "the app has no tray icon");
    check(closed?.webviews.length === 0, `webviews left after closing: ${closed?.webviews}`);
    check(before > 0, "no web process seen while the window was open");
    check(after === 0, `${after} web processes left after closing the window`);
    if (mode === "managed") {
      check(closed?.core_pid, "the app ran no core");
      const last = (steps.get("recovery") as { core_pid?: number } | undefined)?.core_pid;
      check(last, "the tray checks left no owned core running before quit");
      await Bun.sleep(1000);
      check(last && !alive(last), `the app's core ${last} still runs after it quit`);
    }
    if (problems.length > 0) console.log(`${label}: the app's last lines:\n  ${log.join("\n  ")}`);
    console.log(
      `${label}: ${problems.length === 0 ? "ok" : "FAILED"} (web processes ${before} open, ${after} after close; ` +
        `${reached.length} commands reached, all from main: ${reached.every((w) => w === "main")})`,
    );
  } finally {
    clearInterval(offlineWatch);
    clearInterval(localKeyWatch);
    feed?.stop();
    if (spawnCheck) cleanKnown(join(root, "spawn"));
    if (launcherCheck) cleanKnown(join(root, "launcher"));
    if (!rotation.root)
      await removeRun(root).catch((e) => problems.push(`the run folder ${root} was not removed: ${e}`));
  }
  return problems;
}

function checkRelease(
  // biome-ignore lint/suspicious/noExplicitAny: the app's JSON evidence, checked field by field below
  release: Record<string, any> | undefined,
  feed: Feed,
  browserLog: string,
  gate: Artifact["gate"],
  check: (ok: unknown, what: string) => void,
) {
  check(release, "the release feed check did not finish");
  if (!release) return;
  const good = `${feed.base}/notes/0.3.0-preview.1`;
  const full = `${feed.base}/releases/0.3.0-preview.1`;
  const escaped = `${feed.base}/escaped/a%5B1%5D?q=x%7Cy`;
  const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
  check(release.no_default === true, "release settings existed before any feed was confirmed");
  const u = release.updater ?? {};
  const why = gate === "passes" ? /no update for this system/ : /not configured/;
  check(
    why.test(String(u.reason)) &&
      u.offered === false &&
      u.call?.ok === false &&
      why.test(String(u.call?.error)),
    `Update now was offered or started without ${why}: ${JSON.stringify(u)}`,
  );
  check(release.confirmed === true, "the confirmed feed was not kept in release.json");
  check(
    same(release.stable, { app: "0.2.0", core: "1.4.0", installed_app: appVersion }),
    `the stable channel showed ${JSON.stringify(release.stable)}`,
  );
  check(release.cancel_kept === true, "cancelling a feed change did not keep the old feed and its copy");
  const vo = release.voided ?? {};
  check(
    vo.channel_disabled === true &&
      vo.channel_set === true &&
      /settings changed while the feed change waited/.test(vo.error ?? "") &&
      vo.kept === true,
    `a feed change voided while it waited: ${JSON.stringify(vo)}`,
  );
  check(
    same(release.preview, { app: "0.3.0-preview.1", core: "1.5.0-rc.1" }),
    `Preview (latest) showed ${JSON.stringify(release.preview)}`,
  );
  const n = release.notes ?? {};
  check(n.href === "pluxy-notes://localhost/", `the notes webview shows ${n.href}`);
  check(n.internals === true, "the notes webview has no IPC, so its probe proves nothing");
  for (const k of ["scripts", "images", "embedded", "handlers"] as const)
    check(n[k] === 0, `the notes document has ${n[k]} ${k}`);
  check(n.ran === null, `a script in the notes ran: ${n.ran}`);
  check(n.heading === "What changed", `the notes' Markdown was not rendered: ${n.heading}`);
  check(n.html_left_out === true, "raw HTML in the notes was not left out, or the text was lost");
  check(
    same(n.links, [good, escaped]),
    `the notes link to ${JSON.stringify(n.links)}, not ${good} and ${escaped}`,
  );
  check(
    release.control?.ok === true && release.control.source === feed.url,
    `the window's release_get control failed: ${JSON.stringify(release.control)}`,
  );
  const probe = release.notes_probe as Probe | undefined;
  check(probe?.internals, "the notes webview's probe found no IPC");
  for (const cmd of commands) check(probe?.calls[cmd], `the notes webview's probe did not try ${cmd}`);
  for (const [cmd, c] of Object.entries(probe?.calls ?? {}))
    check(!c.ok && REFUSED.test(c.detail), `${cmd} from the notes webview: ${JSON.stringify(c)}`);
  const nav = release.navigation ?? {};
  check(same(nav.unlinked_opened, []), `an unlinked address opened: ${JSON.stringify(nav.unlinked_opened)}`);
  check(same(nav.opened, [good]), `the notes link opened ${JSON.stringify(nav.opened)}`);
  check(same(nav.full, [good, full]), `View full release notes opened ${JSON.stringify(nav.full)}`);
  check(
    same(nav.escaped, [good, full, escaped]),
    `the link with escaped characters opened ${JSON.stringify(nav.escaped)}`,
  );
  check(nav.stayed === "pluxy-notes://localhost/", `the notes webview navigated to ${nav.stayed}`);
  const dl = release.downloads ?? {};
  check(
    dl.refused >= 1 && dl.saved === false && dl.right_clicks >= 1 && dl.menu_shown === false,
    `downloads and context menu in the notes webview: ${JSON.stringify(dl)}`,
  );
  const ex = release.expand ?? {};
  check(
    ex.first_follows === true && ex.collapse_closed === true && ex.expand_follows === true,
    `Show/Hide: ${JSON.stringify(ex)}`,
  );
  const sc = release.scrolled ?? {};
  const g = (step: string) => sc[step]?.geometry ?? {};
  check(
    sc.unscrolled?.placed &&
      sc.back?.placed &&
      sc.partly?.placed &&
      g("partly").top < g("partly").nav &&
      Math.abs(sc.partly.placed.y - g("partly").nav) <= 2 &&
      sc.hidden?.want === null &&
      sc.hidden?.placed === null,
    `the notes webview on a scrolled page: ${JSON.stringify(sc)}`,
  );
  const off = release.offline ?? {};
  check(
    off.kept === true &&
      off.same_time === true &&
      /Could not reach the update source/.test(off.message ?? ""),
    `offline: ${JSON.stringify(off)}`,
  );
  check(off.area_moved === true, `the offline notice did not move the notes area: ${JSON.stringify(off)}`);
  check(release.closed === true, "notes webviews stayed open after leaving the page");
  const seen = Object.fromEntries(feed.requests);
  check(same(seen, { "/feed.json": 1 }), `the feed server saw ${JSON.stringify(seen)}, not one feed read`);
  const opened = existsSync(browserLog) ? readFileSync(browserLog, "utf8").trim().split("\n") : [];
  check(same(opened, [good, full, escaped]), `the stand-in browser opened ${JSON.stringify(opened)}`);
}

function makeRemovable(root: string) {
  const walk = (dir: string) => {
    let entries: string[];
    try {
      const st = lstatSync(dir);
      if (!st.isDirectory()) return;
      if ((st.mode & 0o700) !== 0o700) chmodSync(dir, 0o700);
      entries = readdirSync(dir);
    } catch {
      return;
    }
    for (const e of entries) walk(join(dir, e));
  };
  walk(join(root, "data", identifier, "device-packages"));
}

/** A desktop service the run's bus started (such as the document portal, which mounts itself in the runtime
 * folder) can outlive the app for a moment. */
async function removeRun(root: string) {
  for (let i = 0; ; i++) {
    try {
      makeRemovable(root);
      rmSync(root, { recursive: true, force: true });
      return;
    } catch (e) {
      if (i === 20) throw e;
      if (i === 10) {
        for (const tool of ["fusermount3", "fusermount"])
          spawnSync(tool, ["-u", "-z", join(root, "runtime", "doc")]);
      }
      await Bun.sleep(500);
    }
  }
}

const missing = missingPrerequisites();
if (missing.length > 0) {
  console.error(
    `native test setup failed: services or tools it needs are not installed (Ubuntu 24.04 package names):\n- ${missing.join("\n- ")}`,
  );
  process.exit(1);
}

const shard = process.env.PLUXY_APP_NATIVE_SHARD || undefined;
let selected: ReadonlySet<string>;
try {
  selected = selectShard(
    shard,
    process.env.PLUXY_APP_NATIVE_SHARD_INDEX,
    process.env.PLUXY_APP_NATIVE_SHARD_TOTAL,
  );
} catch (e) {
  console.error(`native test setup failed: ${(e as Error).message}`);
  process.exit(1);
}
if (shard) console.log(`native test shard ${shard}: ${[...selected].join(", ")}`);
const started = new Set<string>();
let currentSession: string | undefined;
function runsSession(name: string): boolean {
  if (!SESSIONS.has(name))
    throw new Error(`the native test session ${name} is in no shard of native/shards.ts`);
  currentSession = selected.has(name) ? name : undefined;
  if (currentSession) started.add(name);
  return currentSession !== undefined;
}

const targetDir = resolvePath(tauri, process.env.CARGO_TARGET_DIR ?? "target");
const buildTo = process.env.PLUXY_APP_NATIVE_BUILD
  ? resolvePath(process.env.PLUXY_APP_NATIVE_BUILD)
  : undefined;
const prebuilt = process.env.PLUXY_APP_NATIVE_PREBUILT
  ? resolvePath(process.env.PLUXY_APP_NATIVE_PREBUILT)
  : undefined;
const commit = spawnSync("git", ["rev-parse", "HEAD"], { cwd: app, encoding: "utf8" }).stdout?.trim();
if (buildTo && prebuilt) {
  console.error(
    "native test setup failed: PLUXY_APP_NATIVE_BUILD and PLUXY_APP_NATIVE_PREBUILT exclude each other",
  );
  process.exit(1);
}
if (!commit && (buildTo || prebuilt)) {
  console.error("native test setup failed: git rev-parse HEAD named no commit for the prebuilt builds");
  process.exit(1);
}
if (prebuilt) {
  let from: string | undefined;
  try {
    from = JSON.parse(readFileSync(join(prebuilt, "prebuilt.json"), "utf8")).commit;
  } catch (e) {
    console.error(`native test setup failed: ${prebuilt} holds no prebuilt.json: ${(e as Error).message}`);
    process.exit(1);
  }
  if (from !== commit) {
    console.error(`native test setup failed: ${prebuilt} was built from ${from}, this checkout is ${commit}`);
    process.exit(1);
  }
  console.log(`native test: the builds from ${prebuilt} (commit ${commit}); building none here`);
}
const builtDir = prebuilt ? join(prebuilt, "target") : targetDir;
function build(cmd: string, args: string[], cwd: string) {
  if (!prebuilt) run(cmd, args, cwd);
}
const probe = join(builtDir, "debug", "examples", "session_probe");
const programFixture = join(builtDir, "debug", "examples", "program_fixture");
const appTools = join(next, "app-tools");
const appToolsTarget = join(builtDir, "app-tools");
const sessionsReader = join(appToolsTarget, "debug", "codex-sessions");
const executionManifest = join(appTools, "execution", "pluxy-extension.json");
const executionProgram = join(appToolsTarget, "debug", "execution");
const claudeCodeManifest = join(appTools, "claude-code", "pluxy-extension.json");
const claudeCodeProgram = join(appToolsTarget, "debug", "claude-code");
const codexManifest = join(appTools, "codex", "pluxy-extension.json");
const codexProgram = join(appToolsTarget, "debug", "codex-setup");
const claudeDesktopManifest = join(appTools, "claude-desktop", "pluxy-extension.json");
const claudeDesktopProgram = join(appToolsTarget, "debug", "claude-desktop");
const opencodeManifest = join(appTools, "opencode", "pluxy-extension.json");
const opencodeProgram = join(appToolsTarget, "debug", "opencode");
const ompManifest = join(appTools, "omp-setup", "pluxy-extension.json");
const ompProgram = join(appToolsTarget, "debug", "omp-setup");
const grokManifest = join(appTools, "grok-setup", "pluxy-extension.json");
const grokProgram = join(appToolsTarget, "debug", "grok-setup");
const hermesManifest = join(appTools, "hermes-setup", "pluxy-extension.json");
const hermesProgram = join(appToolsTarget, "debug", "hermes-setup");
const piManifest = join(appTools, "pi-setup", "pluxy-extension.json");
const piProgram = join(appToolsTarget, "debug", "pi-setup");
const fixtureWriter = join(appToolsTarget, "debug", "examples", "fixture-writer");
let appImage = "";
const problems: string[] = [];

const temporary: string[] = [];
function tempDir(prefix: string): string {
  const dir = mkdtempSync(join(tmpdir(), prefix));
  temporary.push(dir);
  return dir;
}
function removeTemporary(): boolean {
  const failed: string[] = [];
  for (const dir of temporary.splice(0)) {
    try {
      rmSync(dir, { recursive: true, force: true });
    } catch (e) {
      failed.push(dir);
      console.error(`could not remove ${dir}: ${(e as Error).message}`);
    }
  }
  temporary.push(...failed);
  return failed.length === 0;
}

const BUILT = ["debug/pluxy-app", "debug/examples/session_probe", "debug/examples/program_fixture"];

function keepBuilds(out: string, packageDir: string) {
  mkdirSync(join(out, ACL_MANIFESTS, ".."), { recursive: true });
  copyFileSync(join(tauri, ACL_MANIFESTS), join(out, ACL_MANIFESTS));
  const keep = (path: string) => {
    mkdirSync(join(out, "target", path, ".."), { recursive: true });
    copyFileSync(join(targetDir, path), join(out, "target", path));
  };
  for (const path of BUILT) keep(path);
  if (existsSync(fixtureWriter)) keep(relative(targetDir, fixtureWriter));
  const tools = join(targetDir, "app-tools", "debug");
  if (existsSync(tools))
    for (const name of readdirSync(tools)) {
      const s = statSync(join(tools, name));
      if (s.isFile() && s.mode & 0o111 && !name.endsWith(".d")) keep(join("app-tools", "debug", name));
    }
  writeFileSync(join(out, "prebuilt.json"), JSON.stringify({ commit, package: packageDir }));
}

function movedPackage(dir: string): string {
  const from: string = JSON.parse(readFileSync(join(prebuilt as string, "prebuilt.json"), "utf8")).package;
  const made: TestPackage = JSON.parse(readFileSync(join(dir, "test-package.json"), "utf8"));
  const move = (path: string) => {
    const r = relative(from, path);
    if (r.startsWith("..") || isAbsolute(r))
      throw new Error(`the prebuilt test package's ${path} is outside ${from}`);
    return join(dir, r);
  };
  made.appimage = move(made.appimage);
  made.binary = move(made.binary);
  made.update.appimage = move(made.update.appimage);
  const json = join(tempDir("pluxy-app-native-package-"), "test-package.json");
  writeFileSync(json, JSON.stringify(made));
  return json;
}

let exitCode = 1;
try {
  exitCode = await main();
} finally {
  if (!removeTemporary()) exitCode = 1;
}
process.exit(exitCode);

async function main(): Promise<number> {
  run("bun", ["run", "build"], app);

  // The test package first: its Tauri build renames the binary it makes in target/debug, and the
  // dev build below puts the dev binary back.
  const packageDir = prebuilt
    ? join(prebuilt, "package")
    : buildTo
      ? join(buildTo, "package")
      : tempDir("pluxy-app-native-package-");
  let packageJson = join(packageDir, "test-package.json");
  let testPackage: TestPackage | undefined;
  try {
    if (prebuilt) packageJson = movedPackage(packageDir);
    else runShown("bun", ["run", "package:test", packageDir], app);
    const made: TestPackage = JSON.parse(readFileSync(packageJson, "utf8"));
    const name = basename(made.appimage);
    const header = appImageHeader(made.appimage);
    console.log(
      `package: ${name}: first bytes ${header.hex}; ELF ${header.elf}, AppImage type ${header.type ?? "none"}`,
    );
    if (!/-test_[^/]*\.AppImage$/.test(name))
      problems.push(`the test package's file name ${name} has no -test`);
    if (!header.elf || header.type !== 2) problems.push(`the test package ${name} is not a type-2 AppImage`);
    if (!made.updater_pubkey) problems.push("the test package names no updater public key");
    testPackage = made;
  } catch (e) {
    problems.push(`the test package was not built: ${(e as Error).message}`);
  }

  build(
    "cargo",
    [
      "build",
      "--locked",
      "--features",
      "native-test",
      "--bin",
      "pluxy-app",
      "--example",
      "session_probe",
      "--example",
      "program_fixture",
    ],
    tauri,
  );
  if (existsSync(executionManifest))
    build(
      "cargo",
      ["build", "--locked", "-p", "execution", "--features", "native-test", "--target-dir", appToolsTarget],
      appTools,
    );
  if (existsSync(claudeCodeManifest))
    build("cargo", ["build", "--locked", "-p", "claude-code", "--target-dir", appToolsTarget], appTools);
  if (existsSync(codexManifest))
    build("cargo", ["build", "--locked", "-p", "codex-setup", "--target-dir", appToolsTarget], appTools);
  if (existsSync(claudeDesktopManifest))
    build("cargo", ["build", "--locked", "-p", "claude-desktop", "--target-dir", appToolsTarget], appTools);
  if (existsSync(opencodeManifest))
    build("cargo", ["build", "--locked", "-p", "opencode", "--target-dir", appToolsTarget], appTools);
  if (existsSync(ompManifest))
    build("cargo", ["build", "--locked", "-p", "omp-setup", "--target-dir", appToolsTarget], appTools);
  if (existsSync(grokManifest))
    build("cargo", ["build", "--locked", "-p", "grok-setup", "--target-dir", appToolsTarget], appTools);
  if (existsSync(hermesManifest))
    build("cargo", ["build", "--locked", "-p", "hermes-setup", "--target-dir", appToolsTarget], appTools);
  if (existsSync(piManifest))
    build("cargo", ["build", "--locked", "-p", "pi-setup", "--target-dir", appToolsTarget], appTools);
  const binDir = prebuilt
    ? join(prebuilt, "dev")
    : buildTo
      ? join(buildTo, "dev")
      : tempDir("pluxy-app-native-bin-");
  const bin = join(binDir, "pluxy-app");
  if (!prebuilt) {
    mkdirSync(binDir, { recursive: true });
    copyFileSync(join(targetDir, "debug", "pluxy-app"), bin);
  }
  build(
    "cargo",
    [
      "build",
      "--locked",
      "--features",
      "native-test,artifact-test-trust",
      "--bin",
      "pluxy-app",
      "--example",
      "session_probe",
    ],
    tauri,
  );
  const trustBin = join(builtDir, "debug", "pluxy-app");
  if (existsSync(join(appTools, "Cargo.toml"))) {
    build(
      "cargo",
      [
        "build",
        "--locked",
        "-p",
        "codex-sessions",
        "--features",
        "native-test",
        "--target-dir",
        appToolsTarget,
      ],
      appTools,
    );
    const usageTools = [
      "agent-usage",
      "usage-fixture",
      "usage-codex",
      "usage-claude",
      "usage-omp",
      "usage-pi",
      "usage-opencode",
    ].filter((t) => existsSync(join(appTools, t, "Cargo.toml")));
    if (usageTools.length > 0) {
      build(
        "cargo",
        ["build", "--locked", ...usageTools.flatMap((t) => ["-p", t]), "--target-dir", appToolsTarget],
        appTools,
      );
    }
  }
  if (existsSync(join(appTools, "lib", "transactions", "Cargo.toml"))) {
    build(
      "cargo",
      [
        "build",
        "--locked",
        "-p",
        "pluxy-transactions",
        "--example",
        "fixture-writer",
        "--target-dir",
        appToolsTarget,
      ],
      appTools,
    );
  }
  if (buildTo) {
    if (problems.length > 0) {
      console.error(`\n${problems.length} problems:\n- ${problems.join("\n- ")}`);
      return 1;
    }
    keepBuilds(buildTo, packageDir);
    console.log(`native test: the builds are in ${buildTo} (commit ${commit})`);
    return 0;
  }
  const appImageDir = tempDir("pluxy-app-native-appimage-");
  const updaterKey = testPackage?.updater_pubkey ?? "no-test-package";
  let setupFailure: string | undefined;
  const dev = (mode: Mode): Artifact => ({
    label: mode,
    bin,
    identifier,
    gate: "refuses",
    refusal: /updater trust not configured/,
  });
  const trusted: Artifact = { label: "managed", bin: trustBin, identifier, gate: "refuses" };

  try {
    appImage = await buildSmokeAppImage(appImageDir);
    const prepared = mkdtempSync(join(tmpdir(), "pluxy-app-native-core-"));
    try {
      const { core } = JSON.parse(
        run("go", ["run", "./e2e/panelcore", "-probe", "-prepare", prepared], next),
      );
      const releases = join(prepared, "releases");
      mkdirSync(releases);
      const source = coreSource(releases, prepared);
      if (runsSession("core steps")) {
        const sentinel = await startSentinel(join(prepared, "sentinel"), join(releases, "core-1.0.0"));
        try {
          const c = await runApp(
            "managed",
            trusted,
            updaterKey,
            { mode: "managed", core_source: source.index },
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            source,
          );
          c.push(...(await sentinelProblems(sentinel, console.log)));
          problems.push(...c.map((x) => `managed, core steps: ${x}`));
        } finally {
          await stopSentinel(sentinel);
        }
      }
      const adopted = { mode: "managed", core_path: core };
      const managed = { mode: "managed", core_source: source.index };
      const release: Release = { from: source, version: "2.0.0" };
      const p: string[] = [];
      if (runsSession("managed"))
        p.push(
          ...(await runApp(
            "managed",
            dev("managed"),
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
          )),
        );
      if (runsSession("startup")) {
        p.push(...(await runApp("managed", dev("managed"), updaterKey, adopted, undefined, true)));
        p.push(...(await runApp("managed", dev("managed"), updaterKey, adopted, undefined, true, true)));
      }
      if (runsSession("admission"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            true,
            false,
            false,
            false,
            false,
            undefined,
            release,
          )),
        );
      if (runsSession("program"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            true,
            false,
            false,
            false,
            undefined,
            release,
          )),
        );
      if (runsSession("routing"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            true,
            false,
            undefined,
            release,
          )),
        );
      if (runsSession("vault"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            true,
            undefined,
            release,
          )),
        );
      if (runsSession("spawn"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            true,
          )),
        );
      if (runsSession("sessions"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            true,
          )),
        );
      if (runsSession("transactions"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("usage"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            true,
          )),
        );
      if (runsSession("launcher"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("claude-code"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("open"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("codex"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("save"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("claude-desktop"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("opencode"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("omp"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("grok"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("hermes"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      if (runsSession("pi"))
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            managed,
            undefined,
            false,
            false,
            undefined,
            undefined,
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            release,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            false,
            true,
          )),
        );
      for (const suite of ["window", "window-no-tray", "privacy", "access"] as const)
        if (runsSession(suite))
          p.push(
            ...(await runApp(
              "managed",
              dev("managed"),
              updaterKey,
              managed,
              undefined,
              false,
              suite === "window-no-tray",
              undefined,
              suite,
              {},
              false,
              false,
              false,
              false,
              false,
              undefined,
              release,
            )),
          );
      if (runsSession("setup")) {
        const firstRun = firstRunSource(join(prepared, "first-run"), join(prepared, "testext"));
        p.push(
          ...(await runApp(
            "managed",
            trusted,
            updaterKey,
            { mode: "managed", core_source: firstRun.index },
            undefined,
            false,
            false,
            undefined,
            "setup",
            {},
            false,
            false,
            false,
            false,
            false,
            undefined,
            { from: firstRun, version: "2.0.0" },
          )),
        );
      }
      problems.push(...p.map((x) => `managed: ${x}`));
      if (runsSession("early exit")) {
        const early = join(prepared, "early-exit.sh");
        const standInSource = join(prepared, "early-exit.go");
        const standIn = join(prepared, "early-exit");
        writeFileSync(
          standInSource,
          `package main

import (
\t"crypto/rand"
\t"fmt"
\t"net"
\t"net/http"
\t"os"
\t"path/filepath"
\t"strconv"
\t"time"
)

func main() {
\tfd, config := -1, ""
\tfor i, a := range os.Args {
\t\tif i+1 == len(os.Args) {
\t\t\tbreak
\t\t}
\t\tswitch a {
\t\tcase "-listen-fd":
\t\t\tfd, _ = strconv.Atoi(os.Args[i+1])
\t\tcase "-config":
\t\t\tconfig = os.Args[i+1]
\t\t}
\t}
\tln, err := net.FileListener(os.NewFile(uintptr(fd), "listen-fd"))
\tif err != nil {
\t\tfmt.Fprintln(os.Stderr, "stand-in:", err)
\t\tos.Exit(2)
\t}
\tstate := filepath.Join(filepath.Dir(config), "state")
\tif err := os.MkdirAll(state, 0o700); err != nil {
\t\tfmt.Fprintln(os.Stderr, "stand-in:", err)
\t\tos.Exit(2)
\t}
\tif err := os.WriteFile(filepath.Join(state, "local-management-key"), []byte(rand.Text()+"\\n"), 0o600); err != nil {
\t\tfmt.Fprintln(os.Stderr, "stand-in:", err)
\t\tos.Exit(2)
\t}
\tfmt.Fprintf(os.Stderr, "pluxy: listening on http://%s\\n", ln.Addr())
\t_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
\t\ttime.AfterFunc(500*time.Millisecond, func() { os.Exit(7) })
\t\tw.Header().Set("Content-Type", "application/json")
\t\t_, _ = w.Write([]byte("{}"))
\t}))
}
`,
        );
        run("go", ["build", "-o", standIn, standInSource], prepared);
        writeFileSync(
          early,
          `#!/bin/sh\nif [ "$1" != init ] && [ "$1" != service ] && [ ! -e '${early}.ran' ]; then\n  : > '${early}.ran'\n  exec '${standIn}' "$@"\nfi\nexec '${core}' "$@"\n`,
          { mode: 0o755 },
        );
        const e = await runApp(
          "managed",
          dev("managed"),
          updaterKey,
          { mode: "managed", core_path: early },
          undefined,
          false,
          false,
          undefined,
          undefined,
          {},
          false,
          false,
          true,
        );
        problems.push(...e.map((x) => `managed, early exit: ${x}`));
      }

      if (runsSession("instances")) {
        const inst = await runInstances({
          bin,
          probe,
          appImage,
          core,
          identifier,
          timeoutMs: TIMEOUT,
          sessions,
          stopSession,
          removeRun,
        });
        if (inst.setup !== undefined) throw new SetupError(inst.setup);
        problems.push(...inst.problems.map((x) => `instances: ${x}`));
      }

      if (runsSession("update")) {
        if (testPackage) {
          const upd = await runUpdate({
            packageJson,
            pubkey: testPackage.updater_pubkey,
            probe,
            appImage,
            core,
            identifier: TEST_ID,
            timeoutMs: 900_000,
            sessions,
            stopSession,
            removeRun,
          });
          if (upd.setup !== undefined) throw new SetupError(upd.setup);
          problems.push(...upd.problems.map((x) => `update: ${x}`));
        } else {
          problems.push("update: there is no test package to update");
        }
      }

      if (runsSession("bundled core")) {
        if (testPackage) {
          const b = await runBundled({
            packageJson: join(packageDir, "test-package.json"),
            probe,
            appImage,
            timeoutMs: 900_000,
            sessions,
            stopSession,
            removeRun,
          });
          if (b.setup !== undefined) throw new SetupError(b.setup);
          problems.push(...b.problems.map((x) => `bundled core: ${x}`));
        } else {
          problems.push("bundled core: there is no test package to run");
        }
      }
    } finally {
      rmSync(prepared, { recursive: true, force: true });
    }

    for (const mode of ["local", "remote"] as const) {
      if (!runsSession(mode)) continue;
      const c = await startCore(mode === "remote");
      const kept = mkdtempSync(join(tmpdir(), `pluxy-app-native-${mode}-`));
      try {
        const conn = { mode, url: c.base, key: c.key, ...(c.ca ? { ca_file: c.ca } : {}) };
        const rotation = { coreConfig: c.config, root: kept };
        const p = await runApp(
          mode,
          dev(mode),
          updaterKey,
          conn,
          c.base,
          false,
          false,
          c.key,
          undefined,
          rotation,
        );
        if (mode === "local")
          p.push(
            ...(await runApp(mode, dev(mode), updaterKey, conn, c.base, false, false, undefined, undefined, {
              ...rotation,
              restart: true,
            })),
          );
        const current = { ...conn, key: lastRotatedKey(kept) };
        p.push(...(await runApp(mode, dev(mode), updaterKey, current, c.base, true)));
        if ((await managementStatus(c.base, current.key, c.ca)) !== 200)
          p.push("the core stopped when the app quit");
        problems.push(...p.map((x) => `${mode}: ${x}`));
      } finally {
        await removeRun(kept);
        c.proc.stdin?.end();
        await new Promise((r) => c.proc.once("exit", r));
      }
    }

    if (runsSession("tray")) {
      const c = await startCore(false, CORE_FLAGS);
      try {
        const t = await runTray({
          bin,
          probe,
          appImage,
          identifier,
          core: { base: c.base, key: c.key },
          timeoutMs: TRAY_TIMEOUT,
          sessions,
          stopSession,
          removeRun,
        });
        if (t.setup !== undefined) throw new SetupError(t.setup);
        problems.push(...t.problems.map((x) => `tray: ${x}`));
      } finally {
        c.proc.stdin?.end();
        await new Promise((r) => c.proc.once("exit", r));
      }
    }

    if (runsSession("packaged")) {
      if (testPackage) {
        const packaged: Artifact = {
          label: "packaged",
          bin: testPackage.appimage,
          identifier: TEST_ID,
          gate: "passes",
        };
        const c = await startCore(false);
        try {
          const conn = { mode: "local", url: c.base, key: c.key };
          const p = await runApp(
            "local",
            packaged,
            updaterKey,
            conn,
            c.base,
            false,
            false,
            c.key,
            undefined,
            {
              coreConfig: c.config,
            },
          );
          if ((await managementStatus(c.base, "")) !== 401) p.push("the core stopped when the app quit");
          problems.push(...p.map((x) => `packaged: ${x}`));
        } finally {
          c.proc.stdin?.end();
          await new Promise((r) => c.proc.once("exit", r));
        }
      } else {
        problems.push("packaged: there is no test package to run");
      }
    }
  } catch (e) {
    if (!(e instanceof SetupError)) throw e;
    setupFailure = e.message;
  }

  if (setupFailure !== undefined) {
    console.error(`\nnative test setup failed:\n${setupFailure}`);
    return 1;
  }

  if (runsSession("release gate")) {
    const releaseDir = tempDir("pluxy-app-native-release-");
    const releaseGate = (what: string, images: string[], want: "valid" | RegExp) => {
      const r = spawnSync("bun", ["run", "package:release", ...images], {
        cwd: app,
        encoding: "utf8",
        stdio: ["ignore", "pipe", "inherit"],
      });
      const verdict = /^release-package: .*$/m.exec(r.stdout ?? "")?.[0] ?? "no verdict";
      console.log(`release gate, ${what}: exit ${r.status}: ${verdict}`);
      const ok =
        want === "valid"
          ? r.status === 0 && verdict.startsWith("release-package: valid")
          : r.status === 1 && verdict.startsWith("release-package: refused") && want.test(verdict);
      if (!ok) problems.push(`release gate, ${what}: exit ${r.status}: ${verdict}`);
    };
    releaseGate("a clean release build", [], "valid");
    const releaseBin = join(targetDir, "release", "pluxy-app");
    try {
      const clean = await packAppImage(join(releaseDir, "clean"), "pluxy.AppImage", {
        "usr/bin/pluxy-app": releaseBin,
      });
      releaseGate("a clean AppImage", [clean], "valid");
    } catch (e) {
      problems.push(`release gate: no clean AppImage: ${(e as Error).message}`);
    }
    const marked = await packAppImage(join(releaseDir, "marked"), "pluxy.AppImage", {
      "usr/bin/pluxy-app": bin,
    });
    releaseGate(
      "an AppImage holding the test-feature dev binary",
      [marked],
      /pluxy\.AppImage!usr\/bin\/pluxy-app: test build marker\/identity in artifact/,
    );
    if (testPackage) {
      const renamed = join(releaseDir, "candidate.AppImage");
      copyFileSync(testPackage.appimage, renamed);
      releaseGate("the test package, renamed", [renamed], /candidate\.AppImage!/);
      releaseGate("the test package", [testPackage.appimage], /test\/private release input or artifact path/);
    } else {
      problems.push("release gate: there is no test package to refuse");
    }
  }

  for (const name of selected) if (!started.has(name)) problems.push(`${name}: the session never started`);
  if (problems.length > 0) {
    console.error(`\n${problems.length} problems:\n- ${problems.join("\n- ")}`);
    return 1;
  }
  if (shard) console.log(`native test shard ${shard} passed: ${[...started].join(", ")}`);
  else
    console.log(
      "native test passed in all three modes, the single-instance scenario, as the packaged app, and at the release gate",
    );
  return 0;
}
