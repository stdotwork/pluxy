import { execFile } from "node:child_process";
import { mkdirSync, renameSync, rmSync } from "node:fs";
import { join } from "node:path";
import { promisify } from "node:util";

const run = promisify(execFile);

export const SHOT_FILE = "PLUXY_APP_TEST_SHOT";

const used = new Set<string>();

export function shotEnv(name: string): Record<string, string> {
  const dir = process.env.PLUXY_APP_TEST_SHOTS;
  if (!dir) return {};
  const base = name.replace(/[^A-Za-z0-9._-]+/g, "-").replace(/^-+|-+$/g, "") || "session";
  let file = base;
  for (let i = 2; used.has(file); i++) file = `${base}-${i}`;
  used.add(file);
  mkdirSync(dir, { recursive: true });
  return { [SHOT_FILE]: join(dir, `${file}.png`) };
}

export function watchScreen(file: string, say: (line: string) => void, everyMs = 8000): () => Promise<void> {
  const part = `${file}.part`;
  let stopped = false;
  let failed = false;
  const capture = async () => {
    try {
      await run("import", ["-window", "root", `png:${part}`], { timeout: 20_000 });
      const { stdout } = await run("identify", ["-format", "%[fx:standard_deviation]", `png:${part}`], {
        timeout: 20_000,
      });
      if (Number(stdout) > 0) renameSync(part, file);
      else rmSync(part, { force: true });
    } catch (e) {
      rmSync(part, { force: true });
      if (!failed) {
        failed = true;
        say(`screenshot: ${(e as Error).message.split("\n")[0]} (the session goes on without one)`);
      }
    }
  };
  let current = Promise.resolve();
  const tick = () => {
    if (stopped) return;
    current = capture().then(() => {
      if (!stopped) timer = setTimeout(tick, everyMs);
    });
  };
  let timer: ReturnType<typeof setTimeout> | undefined = setTimeout(tick, 1000);
  return async () => {
    stopped = true;
    if (timer) clearTimeout(timer);
    await current;
  };
}
