import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { makeProfile } from "./profile";
import { shotEnv } from "./shots";

export interface TrayRun {
  bin: string;
  probe: string;
  appImage: string;
  identifier: string;
  core: { base: string; key: string };
  timeoutMs: number;
  sessions: Set<number>;
  stopSession: (pid: number) => Promise<void>;
  removeRun: (root: string) => Promise<void>;
}

export async function runTray(o: TrayRun): Promise<{ problems: string[]; setup?: string }> {
  const root = mkdtempSync(join(tmpdir(), "pluxy-tray-"));
  try {
    const { dirs, env } = makeProfile(root);
    mkdirSync(join(dirs.config, o.identifier), { recursive: true });
    writeFileSync(
      join(dirs.config, o.identifier, "connection.json"),
      JSON.stringify({ mode: "local", url: o.core.base, key: o.core.key }),
      { mode: 0o600 },
    );
    writeFileSync(
      join(dirs.config, o.identifier, "window.json"),
      JSON.stringify({ close_behavior: "minimize-to-tray" }),
      { mode: 0o600 },
    );
    const coreFile = join(root, "core.json");
    writeFileSync(coreFile, JSON.stringify(o.core), { mode: 0o600 });
    Object.assign(env, shotEnv("tray"), { PLUXY_APP_TEST_OWN_PORTAL: "1" });
    const session = [
      process.execPath,
      join(import.meta.dir, "session.ts"),
      o.probe,
      o.appImage,
      randomUUID(),
      process.execPath,
      join(import.meta.dir, "tray-session.ts"),
      o.bin,
      o.probe,
      coreFile,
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
    const problems: string[] = [];
    const setup: string[] = [];
    let ready = false;
    let done = false;
    const log: string[] = [];
    const onLine = (line: string) => {
      if (line.includes(o.core.key)) {
        problems.push("the management key appeared on stdout/stderr");
        return;
      }
      if (line.startsWith("native-prereq: ")) {
        console.log(`  tray | ${line}`);
        if (line === "native-prereq: ready") ready = true;
        if (line.startsWith("native-prereq: FAILED "))
          setup.push(line.slice("native-prereq: FAILED ".length));
        return;
      }
      if (line.startsWith("tray: ")) {
        console.log(`  ${line}`);
        if (line.startsWith("tray: done")) done = true;
        return;
      }
      if (line.startsWith("tray-problem: ")) {
        problems.push(line.slice("tray-problem: ".length));
        return;
      }
      log.push(line);
      if (log.length > 60) log.shift();
    };
    for (const stream of [proc.stdout, proc.stderr]) createInterface({ input: stream }).on("line", onLine);
    let stopping: Promise<void> | undefined;
    const end = await new Promise<string>((resolve) => {
      const timer = setTimeout(() => {
        problems.push(`the tray session did not finish within ${o.timeoutMs / 1000}s`);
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
    if (!done) problems.push(`the tray session ended (${end}) before it was done`);
    else if (end !== "0" && problems.length === 0) problems.push(`the tray session ended with ${end}`);
    if (problems.length > 0) console.log(`tray: the session's last lines:\n  ${log.join("\n  ")}`);
    console.log(`tray: ${problems.length === 0 ? "ok" : "FAILED"}`);
    return { problems };
  } finally {
    await o.removeRun(root);
  }
}
