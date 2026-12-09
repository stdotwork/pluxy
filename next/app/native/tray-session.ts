import { spawn, spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { createInterface } from "node:readline";
import { Launch } from "./launch";
import { BONE, expected, INK, LIVE_MS, liveProblems } from "./tray-lines";

const [bin, probe, coreFile] = process.argv.slice(2);
if (!bin || !probe || !coreFile) {
  console.error("usage: bun native/tray-session.ts <app> <session_probe> <core.json>");
  process.exit(2);
}
const core: { base: string; key: string } = JSON.parse(readFileSync(coreFile, "utf8"));

const DESKTOP = "org.freedesktop.portal.Desktop";
const UP_MS = 60_000;
const ICON_MS = 30_000;
const SAME_COLOR = 8;

const problems: string[] = [];
const say = (line: string) => console.log(`tray: ${line}`);
function check(ok: unknown, what: string) {
  if (!ok) {
    problems.push(what);
    console.log(`tray-problem: ${what.replace(/\s*\n\s*/g, " | ")}`);
  }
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

interface Row {
  label: string;
  enabled: boolean;
}
interface Seen {
  title: string;
  tooltip: string;
  mono: boolean;
  rgb: string;
  size: string;
  spread: string;
  menu: Row[];
}

function sni(pid: number): Seen {
  const out = ask("sni", String(pid));
  return {
    title: JSON.parse(out.title ?? "null"),
    tooltip: JSON.parse(out.tooltip ?? "null"),
    mono: out.icon_mono === "true",
    rgb: out.icon_rgb ?? "",
    size: out.icon_size ?? "",
    spread: out.icon_spread ?? "",
    menu: JSON.parse(out.menu ?? "[]"),
  };
}

function near(rgb: string, want: string): boolean {
  const parse = (hex: string) => [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16));
  const [a, b] = [parse(rgb), parse(want)];
  return rgb.length === 7 && a.every((v, i) => Math.abs(v - (b[i] as number)) <= SAME_COLOR);
}

async function until<T>(
  ms: number,
  attempt: () => Promise<T | undefined> | T | undefined,
): Promise<T | undefined> {
  const deadline = Date.now() + ms;
  for (;;) {
    const got = await attempt();
    if (got !== undefined || Date.now() > deadline) return got;
    await Bun.sleep(250);
  }
}

class Portal {
  readonly proc = spawn(probe as string, ["settings-portal", "light"], { stdio: ["pipe", "pipe", "pipe"] });
  private readonly lines: string[] = [];
  readonly errors: string[] = [];
  constructor() {
    if (this.proc.stdout) createInterface({ input: this.proc.stdout }).on("line", (l) => this.lines.push(l));
    if (this.proc.stderr) createInterface({ input: this.proc.stderr }).on("line", (l) => this.errors.push(l));
  }
  said(line: string, ms: number): Promise<string | undefined> {
    return until(ms, () => {
      const at = this.lines.findIndex((l) => l === line || l.startsWith(line));
      return at < 0 ? undefined : (this.lines.splice(0, at + 1).at(-1) as string);
    });
  }
  set(scheme: "dark" | "light") {
    this.proc.stdin?.write(`${scheme}\n`);
    return this.said(`scheme=${scheme === "light" ? 2 : 1}`, 10_000);
  }
}

async function icon(pid: number, panel: string, want: string, events: Launch) {
  let last: Seen | string | undefined;
  const seen = await until(ICON_MS, () => {
    try {
      const s = sni(pid);
      last = s;
      return s.mono && near(s.rgb, want) ? s : undefined;
    } catch (e) {
      last = (e as Error).message;
      return undefined;
    }
  });
  check(
    seen,
    `on a ${panel} panel the tray icon is not one colour ${want}: ${typeof last === "string" ? last : `${last?.size} icon, ${last?.mono ? "one colour" : `colours spread by ${last?.spread}`}, mean ${last?.rgb}`}`,
  );
  let logged = await events.next("tray-icon", 10_000);
  while (logged && logged.panel !== panel) logged = await events.next("tray-icon", 10_000);
  check(
    logged?.panel === panel,
    `the app logged its tray icon for ${JSON.stringify(logged)}, not a ${panel} panel`,
  );
  if (seen) say(`${panel} panel: a ${seen.size} icon in one colour, ${seen.rgb} (spread ${seen.spread})`);
}

const portal = new Portal();
let app: Launch | undefined;
try {
  const ready = await portal.said("portal_pid=", 15_000);
  if (!ready) throw new Error(`the test portal did not start: ${portal.errors.join(" | ")}`);
  const owner = Number(ask("owner", DESKTOP).pid);
  if (owner !== portal.proc.pid)
    throw new Error(`pid ${owner} owns ${DESKTOP}, not the test portal ${portal.proc.pid}`);
  say(`${DESKTOP} is the test portal, pid ${owner}, serving color-scheme 2 (light)`);
  app = new Launch(bin, "tray", { ...process.env, PLUXY_APP_TEST_INSTANCES: "1" });
  const up = await app.next("up", UP_MS);
  if (!up) throw new Error(`the app never came up: ${app.dump()}`);
  check(up.tray, "the app has no tray icon");
  const pid = app.pid;

  await icon(pid, "light", INK, app);

  let seen: Seen | undefined;
  let left: string[] = ["the tray was never read"];
  const deadline = Date.now() + LIVE_MS;
  while (Date.now() < deadline) {
    try {
      seen = sni(pid);
    } catch (e) {
      left = [(e as Error).message];
      await Bun.sleep(1000);
      continue;
    }
    const want = await expected(core.base, core.key);
    const labels = seen.menu.map((r) => r.label);
    const at = labels.indexOf(want.status);
    left = liveProblems(want, seen.tooltip, at < 0 ? [] : labels.slice(at + 1));
    if (at < 0) left.push(`no menu row ${JSON.stringify(want.status)}: ${JSON.stringify(labels)}`);
    if (seen.title !== "pluxy") left.push(`the item's Title is ${JSON.stringify(seen.title)}, not "pluxy"`);
    const needs = seen.menu[at + 1];
    if (at >= 0 && needs?.label === want.needs && !needs.enabled)
      left.push(`the row ${JSON.stringify(want.needs)} is disabled`);
    if (left.length === 0) {
      say(
        `tooltip ${JSON.stringify(seen.tooltip)}; menu ${JSON.stringify(seen.menu)}; /glance ${want.glance}`,
      );
      break;
    }
    await Bun.sleep(1000);
  }
  for (const p of left)
    check(false, `${p} (tooltip ${JSON.stringify(seen?.tooltip)}, menu ${JSON.stringify(seen?.menu)})`);

  check(await portal.set("dark"), `the test portal did not switch to dark: ${portal.errors.join(" | ")}`);
  await icon(pid, "dark", BONE, app);
  check(
    await portal.set("light"),
    `the test portal did not switch back to light: ${portal.errors.join(" | ")}`,
  );
  await icon(pid, "light", INK, app);

  app.send("quit");
  const code = await app.exitWithin(30_000);
  check(code === 0, `the app did not quit cleanly (${code}): ${app.dump()}`);
} catch (e) {
  check(false, `${(e as Error).message}${app ? ` | the app's last lines: ${app.dump()}` : ""}`);
} finally {
  app?.kill("SIGKILL");
  portal.proc.stdin?.end();
  portal.proc.kill("SIGTERM");
}
say(problems.length === 0 ? "done" : `done with ${problems.length} problems`);
process.exit(problems.length === 0 ? 0 : 1);
