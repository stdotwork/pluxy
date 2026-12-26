import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";

interface Snapshot {
  app_pid: number;
  window: boolean;
  webviews: number;
  view: { mode: string; core?: { state: string; pid?: number; detail?: string; stop_reason?: string } };
}

export interface RecoveryResult {
  core_pid?: number;
}

const LABELS = ["Start pluxy", "Stop pluxy", "Restart pluxy"] as const;
const IDS: Record<(typeof LABELS)[number], string> = {
  "Start pluxy": "core-start",
  "Stop pluxy": "core-stop",
  "Restart pluxy": "core-restart",
};
const RUNNING = [false, true, true];
const STOPPED = [true, false, false];
const RECOVERING = [true, true, false];
const PAUSED = [true, false, false];
const OFF = [false, false, false];

export async function checkRecovery(
  probe: string,
  stateFile: string,
  lines: string[],
  hold: string,
  problems: string[],
): Promise<RecoveryResult> {
  const read = (): Snapshot => JSON.parse(readFileSync(stateFile, "utf8"));
  const assert = (ok: unknown, why: string) => {
    if (!ok) throw new Error(why);
  };
  const soft = (ok: unknown, why: string) => {
    if (!ok) problems.push(why);
  };
  const wait = async (what: string, predicate: (s: Snapshot) => boolean) => {
    const deadline = Date.now() + 40_000;
    for (;;) {
      const s = read();
      assert(!s.window && s.webviews === 0, "tray action recreated a window/webview");
      if (predicate(s)) return s;
      if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}: ${JSON.stringify(s)}`);
      await Bun.sleep(50);
    }
  };
  const events = (step: string, from: number): Record<string, unknown>[] => {
    const prefix = `native-test: ${step} `;
    return lines
      .slice(from)
      .flatMap((l) => (l.startsWith(prefix) ? [JSON.parse(l.slice(prefix.length))] : []));
  };
  const until = async <T>(f: () => T | undefined, ms = 5_000): Promise<T | undefined> => {
    const deadline = Date.now() + ms;
    for (;;) {
      const v = f();
      if (v !== undefined || Date.now() > deadline) return v;
      await Bun.sleep(50);
    }
  };
  const first = await wait("closed app snapshot", () => true);
  const pid = first.app_pid;
  const stat = (p: number) => {
    try {
      const s = readFileSync(`/proc/${p}/stat`, "utf8");
      const end = s.lastIndexOf(")");
      const [state, ppid] = s.slice(end + 2).split(" ");
      return { name: s.slice(s.indexOf("(") + 1, end), state, ppid: Number(ppid) };
    } catch {
      return undefined;
    }
  };
  const renderers = () => {
    const procs = new Map<number, { name: string; ppid: number }>();
    for (const p of readdirSync("/proc")) {
      if (!/^[0-9]+$/.test(p)) continue;
      const s = stat(Number(p));
      if (s) procs.set(Number(p), s);
    }
    let count = 0;
    for (const [p, { name }] of procs) {
      if (!name.startsWith("WebKitWebProces")) continue;
      for (let q = procs.get(p)?.ppid; q && q > 1; q = procs.get(q)?.ppid) {
        if (q === pid) {
          count++;
          break;
        }
      }
    }
    return count;
  };
  const tray = (action: string) => {
    assert(renderers() === 0, "renderer process exists during tray-only operation");
    const r = spawnSync(probe, ["tray", String(pid), action], { encoding: "utf8", timeout: 15_000 });
    assert(r.status === 0, `tray ${action}: ${r.stderr}`);
    return r.stdout;
  };
  const menu = () => {
    const m = new Map<string, boolean>();
    for (const line of tray("inspect").split("\n")) {
      const at = line.lastIndexOf("=");
      if (at > 0) m.set(line.slice(0, at), line.slice(at + 1) === "true");
    }
    return m;
  };
  const flags = async (what: string, want: boolean[]) => {
    let got: (boolean | undefined)[] = [];
    await until(() => {
      const m = menu();
      got = LABELS.map((l) => m.get(l));
      return got.every((g, i) => g === want[i]) || undefined;
    }, 5_000);
    soft(
      got.every((g, i) => g === want[i]),
      `tray while ${what}: Start/Stop/Restart enabled ${JSON.stringify(got)}, want ${JSON.stringify(want)}`,
    );
  };
  const click = async (label: (typeof LABELS)[number]) => {
    const from = lines.length;
    tray(label);
    const id = IDS[label];
    type Handled = Record<string, unknown> | undefined;
    let acted: Handled;
    let refused: Handled;
    await until(() => {
      acted = events("tray-action", from).find((e) => e.action === id);
      refused = events("tray-refused", from).find((e) => e.action === id);
      return acted ?? refused;
    });
    return { acted, refused };
  };
  const refused = async (label: (typeof LABELS)[number], mode: string | null, reason: string) => {
    const r = await click(label);
    soft(
      r.refused?.mode === mode && r.refused?.reason === reason && !r.acted,
      `a click on ${label} (${mode}) was not refused for "${reason}": ` +
        `${JSON.stringify(r.refused ?? r.acted ?? "the click never reached the app's handler")}`,
    );
    return r;
  };
  const alive = (p: number) => {
    const s = stat(p);
    return s !== undefined && s.state !== "Z";
  };
  const crash = (s: Snapshot) => {
    const core = s.view.core?.pid;
    assert(core, "no owned core to crash");
    const now = stat(core as number);
    assert(
      now && now.ppid === pid && now.state !== "Z",
      `core pid ${core} is not a live child of the app: ${JSON.stringify(now)}`,
    );
    process.kill(core as number, "SIGKILL");
    return core;
  };
  const running = (s: Snapshot) => s.view.core?.state === "running" && !!s.view.core.pid;

  const words = async (what: string, status: (label: string) => boolean, quit: string) => {
    let labels: string[] = [];
    await until(() => {
      labels = [...menu().keys()];
      return (labels.some(status) && labels.includes(quit)) || undefined;
    }, 5_000);
    soft(
      labels.some(status) && labels.includes(quit) && !labels.some((l) => /core/i.test(l)),
      `tray words while ${what}: ${JSON.stringify(labels)}`,
    );
  };

  if (first.view.mode !== "managed") {
    const mode = first.view.mode;
    await words(mode, (l) => l.startsWith("pluxy: Connected to "), "Quit");
    const labels = [...menu().keys()];
    soft(
      !LABELS.some((l) => labels.includes(l)),
      `the tray offers to start or stop a pluxy it does not run: ${JSON.stringify(labels)}`,
    );
    await Bun.sleep(500);
    assert(!read().view.core, "foreign mode gained an owned core");
    console.log(`native-recovery: ${mode}: the tray offers no lifecycle actions, zero renderers`);
    return {};
  }

  const initial = first.view.core?.pid;
  await words("running", (l) => /^pluxy: Running \(127\.0\.0\.1:\d+\)$/.test(l), "Quit (stops pluxy)");
  await flags("running", RUNNING);
  await refused("Start pluxy", "managed", "disabled");
  soft(read().view.core?.pid === initial, "a click on the disabled Start pluxy changed the core");
  await click("Stop pluxy");
  await wait("tray Stop", (s) => s.view.core?.state === "stopped");
  assert(initial && !alive(initial), "tray Stop left the owned core alive");
  soft(
    read().view.core?.stop_reason === "stopped_by_user",
    `after the tray's Stop the core does not say the person stopped it: ${JSON.stringify(read().view.core)}`,
  );
  await words("stopped", (l) => l === "pluxy: Stopped", "Quit (stops pluxy)");
  await flags("stopped", STOPPED);
  await refused("Restart pluxy", "managed", "disabled");
  soft(read().view.core?.state === "stopped", "a click on the disabled Restart pluxy started a core");

  writeFileSync(hold, "");
  let from = lines.length;
  tray("Start pluxy");
  const held = await until(() => events("tray-held", from)[0]);
  soft(held, "the tray Start never reached the busy hold");
  if (held) {
    await flags("busy", OFF);
    soft(menu().has("pluxy: Working…"), "the tray does not say pluxy is working");
    await refused("Stop pluxy", null, "busy");
  }
  rmSync(hold, { force: true });
  let s = await wait("tray Start", running);
  await flags("running", RUNNING);
  const started = s.view.core?.pid;
  await click("Restart pluxy");
  s = await wait("tray Restart", (v) => running(v) && v.view.core?.pid !== started);
  assert(started && !alive(started), "Restart left the old owned core alive");

  from = lines.length;
  let old = crash(s);
  await wait("scheduled recovery", (v) => v.view.core?.state === "recovering");
  await flags("recovering", RECOVERING);
  await click("Stop pluxy");
  await wait("manual Stop cancels scheduled recovery", (v) => v.view.core?.state === "stopped");
  await Bun.sleep(2500);
  assert(read().view.core?.state === "stopped", "scheduled recovery undid manual Stop");
  const early = events("recovery-attempt", from);
  assert(early.length === 0, `recovery ran between the crash and the manual Stop: ${JSON.stringify(early)}`);
  console.log("native-recovery: pending recovery cannot undo manual tray Stop; no attempt ran before it");

  await click("Start pluxy");
  s = await wait("tray Start after cancellation", running);
  from = lines.length;
  old = crash(s);
  s = await wait("crash fixture recovery", (v) => running(v) && v.view.core?.pid !== old);
  soft(events("recovery-attempt", from).length === 1, "a recovery ran without its native-test log");
  console.log("native-recovery: crashed real core recovered; tray Start/Stop/Restart with zero renderers");
  for (let retry = 1; retry < 3; retry++) {
    old = crash(s);
    s = await wait("crash-loop retry", (v) => running(v) && v.view.core?.pid !== old);
  }
  crash(s);
  s = await wait("crash-loop cutoff", (v) => v.view.core?.state === "paused");
  assert(s.view.core?.detail, "paused state has no reason");
  assert(tray("inspect").includes("pluxy: Stopped restarting"), "tray hides paused state");
  await flags("paused", PAUSED);
  await Bun.sleep(16_000);
  assert(read().view.core?.state === "paused", "crash loop resumed after its retry cutoff");
  console.log(
    "native-recovery: crash loop paused after three retries; reason visible in tray and connection",
  );

  await click("Start pluxy");
  s = await wait("resume paused core", running);
  old = crash(s);
  s = await wait("recovery after manual Start", (v) => running(v) && v.view.core?.pid !== old);
  await flags("running", RUNNING);
  console.log("native-recovery: manual Start cleared the recovery budget; the next crash was recovered");
  assert(renderers() === 0, "renderer process appeared during recovery");
  return { core_pid: s.view.core?.pid };
}
