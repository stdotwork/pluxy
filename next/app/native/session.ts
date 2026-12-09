import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { randomBytes } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { smokeProblem } from "./appimage";
import { checkRecovery } from "./recovery";
import { busNames, documentPortal, gtkBackend, portalFrontend, type Service, trayWatcher } from "./services";
import { SHOT_FILE, watchScreen } from "./shots";

const [probe, appImage, nonce, app, ...appArgs] = process.argv.slice(2);
if (!probe || !appImage || !nonce || !app) {
  console.error("usage: bun native/session.ts <session_probe> <AppImage> <nonce> <app> [args...]");
  process.exit(2);
}

const shotFile = process.env[SHOT_FILE];
delete process.env[SHOT_FILE];

const SETUP_FAILED = 78;
const READY_MS = 30_000;

class SetupError extends Error {}

const say = (line: string) => console.log(`native-prereq: ${line}`);

interface Running {
  service: Service;
  proc: ChildProcess;
  log: string[];
  ended?: string;
}
const running: Running[] = [];
let appProc: ChildProcess | undefined;

function setting(name: string): string {
  const value = process.env[name];
  if (!value) throw new SetupError(`${name} is not set in the session`);
  return value;
}

function start(service: Service): Running {
  const proc = spawn(service.file, [], { stdio: ["ignore", "pipe", "pipe"] });
  const r: Running = { service, proc, log: [] };
  proc.once("error", (e) => {
    r.ended = `could not be started from ${service.file}: ${e.message}`;
  });
  proc.once("exit", (code, signal) => {
    r.ended = `exited with ${code ?? signal}`;
  });
  for (const stream of [proc.stdout, proc.stderr]) {
    if (!stream) continue;
    createInterface({ input: stream }).on("line", (line) => {
      r.log.push(line);
      if (r.log.length > 40) r.log.shift();
    });
  }
  running.push(r);
  return r;
}

function ask(...args: string[]): Record<string, string> {
  const r = spawnSync(probe as string, args, { encoding: "utf8", timeout: 40_000 });
  if (r.status !== 0) throw new Error((r.stderr || r.error?.message || `exited with ${r.status}`).trim());
  const out: Record<string, string> = {};
  for (const line of (r.stdout ?? "").split("\n")) {
    const i = line.indexOf("=");
    if (i > 0) out[line.slice(0, i)] = line.slice(i + 1);
  }
  return out;
}

function field(out: Record<string, string>, key: string): string {
  const value = out[key];
  if (value === undefined) throw new Error(`session_probe printed no ${key}`);
  return value;
}

async function until<T>(what: string, attempt: () => T, watching: Running[]): Promise<T> {
  const deadline = Date.now() + READY_MS;
  for (;;) {
    for (const r of watching) {
      if (r.ended) throw new SetupError(`${r.service.what} (package ${r.service.package}) ${r.ended}`);
    }
    try {
      return attempt();
    } catch (e) {
      if (Date.now() > deadline) throw new SetupError(`${what}: ${(e as Error).message}`);
    }
    await Bun.sleep(250);
  }
}

function owns(name: string, r: Running) {
  return until(`${r.service.what} (package ${r.service.package}) does not own ${name}`, () => {
    const pid = Number(field(ask("owner", name), "pid"));
    if (pid !== r.proc.pid) throw new Error(`pid ${pid} owns it, not the one started here (${r.proc.pid})`);
  }, [r]);
}

async function portals(gtk: Running, config: string, cache: string, runtime: string) {
  mkdirSync(join(config, "xdg-desktop-portal"), { recursive: true });
  writeFileSync(join(config, "xdg-desktop-portal", "portals.conf"), "[preferred]\ndefault=gtk\n");

  await owns(busNames.gtkBackend, gtk);
  const frontend = start(portalFrontend);
  await owns(busNames.desktop, frontend);

  const portal =
    await until(`${portalFrontend.what} (package ${portalFrontend.package}) does not work with the gtk backend`, () => {
      const out = ask("portal");
      const served = [Number(field(out, "frontend_pid")), Number(field(out, "gtk_backend_pid"))];
      if (served[0] !== frontend.proc.pid || served[1] !== gtk.proc.pid) {
        throw new Error(
          `it is served by pids ${served}, not those started here (${frontend.proc.pid}, ${gtk.proc.pid})`,
        );
      }
      return out;
    }, [frontend, gtk]);
  say(
    `portal ok: frontend pid ${field(portal, "frontend_pid")} with the gtk backend pid ${field(portal, "gtk_backend_pid")}` +
      " (portals.conf default=gtk)",
  );

  const dir = mkdtempSync(join(cache, "portal-"));
  const file = join(dir, "document.bin");
  const bytes = randomBytes(64 * 1024);
  writeFileSync(file, bytes);
  const docs =
    await until(`${documentPortal.what} (package ${documentPortal.package}; it needs /dev/fuse and fusermount3 from the fuse3 package) gave no readable copy of a file`, () => {
      const out = ask("documents", file);
      const mount = field(out, "mount");
      if (mount !== join(runtime, "doc"))
        throw new Error(`its mount point is ${mount}, not ${join(runtime, "doc")}`);
      const back = readFileSync(join(mount, field(out, "doc"), field(out, "name")));
      if (!back.equals(bytes))
        throw new Error("the bytes read back through the mount differ from the file's");
      return { mount, doc: field(out, "doc"), size: back.length };
    }, [frontend]);
  say(
    `documents ok: ${docs.size} bytes added over D-Bus with a file descriptor, read back through ${docs.mount}/${docs.doc}/`,
  );
}

async function setup() {
  const config = setting("XDG_CONFIG_HOME");
  const cache = setting("XDG_CACHE_HOME");
  const runtime = setting("XDG_RUNTIME_DIR");
  if (process.env.APPIMAGE_EXTRACT_AND_RUN !== "1") {
    throw new SetupError("APPIMAGE_EXTRACT_AND_RUN=1 is not in the session's environment");
  }

  // The backend first and ready: the frontend looks for its backends when it starts.
  const gtk = process.env.PLUXY_APP_TEST_OWN_PORTAL === "1" ? undefined : start(gtkBackend);
  const tray = process.env.PLUXY_APP_TEST_NO_TRAY ? undefined : start(trayWatcher);
  if (gtk) await portals(gtk, config, cache, runtime);
  else say("no portal started: the session's driver serves org.freedesktop.portal.Settings itself");

  if (tray) {
    const watcher =
      await until(`${trayWatcher.what} (package ${trayWatcher.package}) does not serve ${busNames.watcher}`, () => {
        const out = ask("watcher");
        const pid = Number(field(out, "watcher_pid"));
        if (pid !== tray.proc.pid)
          throw new Error(`pid ${pid} owns the name, not the service started here (${tray.proc.pid})`);
        return out;
      }, [tray]);
    say(
      `watcher ok: ${busNames.watcher} owned by pid ${field(watcher, "watcher_pid")}; registered ${field(watcher, "item")}` +
        ` and found it in RegisteredStatusNotifierItems (${field(watcher, "property_reads")} property reads)`,
    );
  } else {
    try {
      ask("owner", busNames.watcher);
      throw new SetupError("no-tray case unexpectedly has a watcher");
    } catch (e) {
      if (e instanceof SetupError) throw e;
    }
    say("no watcher running: silent startup must show a window");
  }

  const out = spawnSync(appImage as string, [nonce as string], {
    encoding: "utf8",
    env: { ...process.env, TMPDIR: mkdtempSync(join(cache, "appimage-")) },
    timeout: 60_000,
  });
  const problem =
    out.status === 0 ? smokeProblem(out.stdout, nonce as string) : `exited with ${out.status}: ${out.stderr}`;
  if (problem)
    throw new SetupError(`the smoke AppImage did not run with APPIMAGE_EXTRACT_AND_RUN=1: ${problem}`);
  say(`appimage ok: ${out.stdout.trim()}`);
  say("ready");
}

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

async function stopServices() {
  appProc?.kill("SIGKILL");
  const pids = new Set<number>();
  for (const name of [busNames.documents, busNames.permissionStore]) {
    try {
      pids.add(Number(field(ask("owner", name), "pid")));
    } catch {}
  }
  for (const r of running) if (r.proc.pid && !r.ended) pids.add(r.proc.pid);
  for (const pid of pids) {
    try {
      process.kill(pid, "SIGTERM");
    } catch {}
  }
  const deadline = Date.now() + 5000;
  while (Date.now() < deadline && [...pids].some(alive)) await Bun.sleep(100);
  for (const pid of pids) if (alive(pid)) process.kill(pid, "SIGKILL");
  if (pids.size > 0) say(`stopped ${pids.size} services`);
}

for (const signal of ["SIGTERM", "SIGINT", "SIGHUP"] as const) {
  process.on(
    signal,
    () => void (stopShots?.() ?? Promise.resolve()).then(stopServices).then(() => process.exit(128)),
  );
}

let code = SETUP_FAILED;
let stopShots: (() => Promise<void>) | undefined;
try {
  await setup();
  if (shotFile) stopShots = watchScreen(shotFile, say);
  code = await new Promise<number>((resolve, reject) => {
    appProc = process.env.PLUXY_APP_TEST_STARTUP_SUITE
      ? spawn(
          process.execPath,
          [join(import.meta.dir, "startup.ts"), app, process.env.PLUXY_APP_TEST_STARTUP_SUITE, probe],
          { stdio: "inherit" },
        )
      : process.env.PLUXY_APP_TEST_WINDOW_BIN
        ? spawn(app, appArgs, { stdio: "inherit" })
        : spawn(app, appArgs, { stdio: ["ignore", "pipe", "pipe"] });
    const lines: string[] = [];
    for (const stream of [appProc.stdout, appProc.stderr]) {
      if (!stream) continue;
      createInterface({ input: stream }).on("line", (line) => {
        console.log(line);
        lines.push(line);
        if (line.startsWith("native-test: closed ")) {
          void (async () => {
            await Bun.sleep(3000);
            const problems: string[] = [];
            let result: Record<string, unknown>;
            try {
              const r = await checkRecovery(
                probe,
                setting("PLUXY_APP_TEST_STATE"),
                lines,
                setting("PLUXY_APP_TEST_TRAY_HOLD"),
                problems,
              );
              result = { ok: problems.length === 0, problems, ...r };
            } catch (e) {
              result = { ok: false, error: String(e), problems };
            }
            console.log(`native-test: recovery ${JSON.stringify(result)}`);
            writeFileSync(setting("PLUXY_APP_TEST_QUIT"), "");
          })();
        }
      });
    }
    appProc.once("error", reject);
    appProc.once("exit", (c) => resolve(c ?? 1));
  });
} catch (e) {
  say(`FAILED ${e instanceof SetupError ? e.message : String(e)}`);
  for (const r of running)
    for (const line of r.log) console.log(`native-prereq: ${r.service.package} | ${line}`);
} finally {
  await stopShots?.();
  await stopServices();
}
process.exit(code);
