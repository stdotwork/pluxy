import { type ChildProcess, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { makeProfile } from "./profile";
import { shotEnv } from "./shots";

interface LabCore {
  base: string;
  management_key: string;
}

interface Lab {
  home: LabCore;
  devices: LabCore[];
}

export interface HomeViewRun {
  bin: string;
  probe: string;
  appImage: string;
  identifier: string;
  repoDir: string;
  timeoutMs: number;
  sessions: Set<number>;
  stopSession: (pid: number) => Promise<void>;
  removeRun: (root: string) => Promise<void>;
}

async function startLab(repoDir: string): Promise<{ proc: ChildProcess; lab: Lab }> {
  const proc = spawn("go", ["run", "./tests/e2e/linklab", "-devices", "1"], {
    cwd: repoDir,
    stdio: ["pipe", "pipe", "inherit"],
  });
  const line = await new Promise<string>((resolve, reject) => {
    proc.once("exit", (code) => reject(new Error(`linklab exited with ${code}`)));
    if (proc.stdout) createInterface({ input: proc.stdout }).once("line", resolve);
  });
  return { proc, lab: JSON.parse(line) };
}

export async function runHomeView(o: HomeViewRun): Promise<{ problems: string[]; setup?: string }> {
  const root = mkdtempSync(join(tmpdir(), "pluxy-home-view-"));
  let labProc: ChildProcess | undefined;
  try {
    const started = await startLab(o.repoDir);
    labProc = started.proc;
    const device = started.lab.devices[0];
    if (!device) return { problems: [], setup: "linklab started no device" };
    const home = started.lab.home;
    const { dirs, env } = makeProfile(root);
    mkdirSync(join(dirs.config, o.identifier), { recursive: true });
    writeFileSync(
      join(dirs.config, o.identifier, "connection.json"),
      JSON.stringify({ mode: "local", url: device.base, key: device.management_key }),
      { mode: 0o600 },
    );
    writeFileSync(
      join(dirs.config, o.identifier, "window.json"),
      JSON.stringify({ close_behavior: "minimize-to-tray" }),
      { mode: 0o600 },
    );
    const input = join(root, "home-view.json");
    writeFileSync(
      input,
      JSON.stringify({
        device: { base: device.base, key: device.management_key },
        home: { base: home.base, key: home.management_key },
      }),
      { mode: 0o600 },
    );
    Object.assign(env, shotEnv("home view"), {
      PLUXY_APP_TEST_HOME_VIEW: input,
      PLUXY_TAILSCALE: join(root, "no-tailscale"),
    });
    const session = [
      process.execPath,
      join(import.meta.dir, "session.ts"),
      o.probe,
      o.appImage,
      randomUUID(),
      o.bin,
    ];
    const xvfb = ["xvfb-run", "-a", "-s", "-screen 0 1280x800x24 -nolisten tcp", ...session];
    const proc = spawn("dbus-run-session", ["--", ...xvfb], {
      env,
      stdio: ["ignore", "pipe", "pipe"],
      detached: true,
    });
    const pid = proc.pid ?? 0;
    o.sessions.add(pid);
    if (!proc.stderr || !proc.stdout) throw new Error("the session's output is not piped");
    const keys = [device.management_key, home.management_key];
    const problems: string[] = [];
    const setup: string[] = [];
    let ready = false;
    let done = false;
    const log: string[] = [];
    const onLine = (line: string) => {
      if (keys.some((key) => line.includes(key))) {
        problems.push("a management key appeared on stdout/stderr");
        return;
      }
      if (line.startsWith("native-prereq: ")) {
        console.log(`  home view | ${line}`);
        if (line === "native-prereq: ready") ready = true;
        if (line.startsWith("native-prereq: FAILED "))
          setup.push(line.slice("native-prereq: FAILED ".length));
        return;
      }
      if (line.startsWith("native-test: home_view")) {
        console.log(`  ${line}`);
        if (line.startsWith("native-test: home_view_done ")) done = true;
        return;
      }
      if (line.startsWith("native-test: failed ")) {
        problems.push(line.slice("native-test: failed ".length));
        return;
      }
      log.push(line);
      if (log.length > 60) log.shift();
    };
    for (const stream of [proc.stdout, proc.stderr]) createInterface({ input: stream }).on("line", onLine);
    let stopping: Promise<void> | undefined;
    const end = await new Promise<string>((resolve) => {
      const timer = setTimeout(() => {
        problems.push(`the home view session did not finish within ${o.timeoutMs / 1000}s`);
        stopping = o.stopSession(pid);
      }, o.timeoutMs);
      proc.on("close", (c, signal) => {
        clearTimeout(timer);
        resolve(signal ?? String(c));
      });
    });
    await stopping;
    o.sessions.delete(pid);
    if (!ready) {
      return {
        problems,
        setup: setup.length > 0 ? setup.join("\n") : `the session ended (${end}) before it was ready`,
      };
    }
    if (!done && problems.length === 0)
      problems.push(`the home view session ended (${end}) before it was done`);
    if (problems.length > 0) console.log(`home view: the session's last lines:\n  ${log.join("\n  ")}`);
    console.log(`home view: ${problems.length === 0 ? "ok" : "FAILED"}`);
    return { problems };
  } finally {
    labProc?.stdin?.end();
    if (labProc && labProc.exitCode === null) await new Promise((r) => labProc?.once("exit", r));
    await o.removeRun(root);
  }
}
