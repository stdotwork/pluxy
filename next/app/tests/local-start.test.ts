import { afterEach, describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  statSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const asUser = test.skipIf(process.getuid?.() === 0);

const script = join(import.meta.dir, "..", "local-start.sh");
const made: string[] = [];
afterEach(() => {
  for (const dir of made.splice(0)) {
    chmodSync(dir, 0o700);
    rmSync(dir, { recursive: true, force: true });
  }
});

function tempDir(): string {
  const dir = realpathSync(mkdtempSync(join(tmpdir(), "pluxy-local-start-test-")));
  made.push(dir);
  return dir;
}

function buildAt(name = "build"): string {
  const build = join(tempDir(), name);
  const tools = join(build, "lib", "pluxy Local", "app-tools");
  mkdirSync(join(build, "bin"), { recursive: true });
  mkdirSync(tools, { recursive: true });
  copyFileSync(script, join(build, "start"));
  chmodSync(join(build, "start"), 0o755);
  writeFileSync(
    join(build, "bin", "pluxy-app-local"),
    `#!/bin/sh\nenv > "$0.ran"\nprintf '%s\\n' "$@" > "$0.args"\n`,
  );
  chmodSync(join(build, "bin", "pluxy-app-local"), 0o755);
  writeFileSync(join(tools, "index.json"), '{"registry_version":0,"packages":{}}\n');
  return build;
}

function start(build: string, home: string, args: string[] = [], more: Record<string, string> = {}) {
  const env: Record<string, string> = { PATH: process.env.PATH ?? "/usr/bin:/bin", HOME: home, ...more };
  const r = spawnSync(join(build, "start"), args, { env, encoding: "utf8" });
  return { status: r.status, stderr: r.stderr, stdout: r.stdout };
}

function ran(build: string): Record<string, string> | undefined {
  const file = join(build, "bin", "pluxy-app-local.ran");
  if (!existsSync(file)) return undefined;
  const env: Record<string, string> = {};
  for (const line of readFileSync(file, "utf8").split("\n")) {
    const at = line.indexOf("=");
    if (at > 0) env[line.slice(0, at)] = line.slice(at + 1);
  }
  return env;
}

function homeAt(mode = 0o700): string {
  const home = join(tempDir(), "home");
  mkdirSync(home);
  chmodSync(home, mode);
  return home;
}

const instead = ", or run start without --real-home to use the build's own home folder.";

describe("start", () => {
  test("runs the app in the build's own home folder, private, and writes nothing there itself", () => {
    const build = buildAt();
    const elsewhere = homeAt();
    const r = start(build, elsewhere, ["--some-flag"]);
    expect(r.stderr).toBe("");
    expect(r.status).toBe(0);
    const home = join(build, "home");
    const env = ran(build);
    expect(env?.HOME).toBe(home);
    expect(env?.XDG_CONFIG_HOME).toBe(join(home, ".config"));
    expect(env?.XDG_DATA_HOME).toBe(join(home, ".local", "share"));
    expect(env?.XDG_CACHE_HOME).toBe(join(home, ".cache"));
    expect(env?.XDG_STATE_HOME).toBe(join(home, ".local", "state"));
    expect(env?.PLUXY_TEST_TRUST_NONCE).toBeUndefined();
    expect(readFileSync(join(build, "bin", "pluxy-app-local.args"), "utf8")).toBe("--some-flag\n");
    expect(statSync(home).mode & 0o777).toBe(0o700);
    expect(readdirSync(home)).toEqual([]);
    expect(readdirSync(elsewhere)).toEqual([]);
  });

  asUser("--real-home runs the app on your own home folder, and says first what it writes", () => {
    const build = buildAt();
    const home = homeAt(0o755);
    const r = start(build, home, ["--real-home"]);
    expect(r.status).toBe(0);
    const config = join(home, ".config", "dev.pluxy.desktop.local");
    const data = join(home, ".local", "share", "dev.pluxy.desktop.local");
    expect(r.stderr).toBe(
      [
        `start: starting pluxy (local build) on your own home folder, ${home}.`,
        "It writes:",
        `  ${config}/`,
        "      the app's settings",
        `  ${data}/`,
        "      the app's data: its pluxy, providers, installed add-ons, and the backups the tool pages keep",
        "and, only when you confirm Connect, Disconnect or Restore backup on a tool's page, that tool's own",
        "settings, such as ~/.claude/settings.json or ~/.codex/config.toml. Connect points that tool at",
        "this build's pluxy, away from any other pluxy it used.",
        "To remove it: press Disconnect on each tool page you connected (its backups are in the app's data),",
        "quit the app, then:",
        `  rm -rf '${config}' '${data}'`,
        "",
      ].join("\n"),
    );
    const env = ran(build);
    expect(env?.HOME).toBe(home);
    expect(env?.XDG_CONFIG_HOME).toBeUndefined();
    expect(readdirSync(home)).toEqual([]);
    expect(existsSync(join(build, "home"))).toBe(false);
  });

  function refused(
    build: string,
    home: string,
    args: string[],
    said: string,
    more: Record<string, string> = {},
  ) {
    const folder = existsSync(home) && statSync(home).isDirectory();
    const before = folder ? readdirSync(home) : [];
    const r = start(build, home, args, more);
    expect(r.stderr).toBe(`start: ${said}\n`);
    expect(r.status).toBe(1);
    expect(ran(build)).toBeUndefined();
    if (folder) expect(readdirSync(home)).toEqual(before);
  }

  asUser("--real-home refuses a home folder that is a link, even to a private folder", () => {
    const build = buildAt();
    const home = homeAt(0o700);
    const link = join(tempDir(), "link");
    symlinkSync(home, link);
    refused(
      build,
      link,
      ["--real-home"],
      `not starting: your home folder ${link} is a link or not a folder${instead}`,
    );
    expect(readdirSync(home)).toEqual([]);
  });

  asUser("--real-home refuses a home folder that is not a folder", () => {
    const build = buildAt();
    const home = join(tempDir(), "file");
    writeFileSync(home, "");
    refused(
      build,
      home,
      ["--real-home"],
      `not starting: your home folder ${home} is a link or not a folder${instead}`,
    );
  });

  asUser("--real-home refuses a home folder that belongs to another user", () => {
    const home = ["/usr", "/etc", "/"].find((p) => statSync(p).uid !== process.getuid?.());
    expect(home).toBeDefined();
    const build = buildAt();
    refused(
      build,
      home as string,
      ["--real-home"],
      `not starting: your home folder ${home} belongs to another user${instead}`,
    );
  });

  test("--real-home refuses a HOME that is not an absolute path", () => {
    const build = buildAt();
    refused(
      build,
      "relative/home",
      ["--real-home"],
      `not starting: your home folder (relative/home) is not an absolute path${instead}`,
    );
  });

  test("refuses a build folder whose path holds a quote, a backslash or a control character", () => {
    for (const name of ['with"quote', "with\\backslash", "with\ttab", "with\nnewline"]) {
      const build = buildAt(name);
      refused(
        build,
        homeAt(),
        [],
        `not starting: the build's path (${build}) holds a quote, backslash or control character: build it into another folder with make app-local LOCAL=<folder>`,
      );
      expect(existsSync(join(build, "home"))).toBe(false);
    }
  });

  asUser(
    "--real-home refuses a home folder whose path holds a quote, a backslash or a control character",
    () => {
      for (const name of ['with"quote', "with\\backslash", "with\u0001control"]) {
        const build = buildAt();
        const home = join(tempDir(), name);
        mkdirSync(home, { mode: 0o700 });
        refused(
          build,
          home,
          ["--real-home"],
          `not starting: the path of your home folder (${home}) holds a quote, backslash or control character${instead}`,
        );
      }
    },
  );

  test("refuses a build whose add-ons are missing, before writing anything", () => {
    const build = buildAt();
    rmSync(join(build, "lib", "pluxy Local", "app-tools", "index.json"));
    refused(
      build,
      homeAt(),
      [],
      `${join(build, "lib", "pluxy Local", "app-tools")} is incomplete: build again with make app-local`,
    );
    expect(existsSync(join(build, "home"))).toBe(false);
  });
  const hostile = "it's a $(touch dollar) `touch tick` $HOME end";

  function runPrinted(commands: string[]) {
    const cwd = tempDir();
    const decoy = tempDir();
    mkdirSync(join(decoy, ".config", "dev.pluxy.desktop.local"), { recursive: true });
    writeFileSync(join(decoy, ".pluxy-test-trust-roots.json"), "decoy");
    for (const c of commands) {
      const r = spawnSync("sh", ["-c", c], {
        cwd,
        env: { PATH: process.env.PATH ?? "/usr/bin:/bin", HOME: decoy },
        encoding: "utf8",
      });
      expect(r.stderr).toBe("");
      expect(r.status).toBe(0);
    }
    return { cwd, decoy };
  }

  function inert(ran: { cwd: string; decoy: string }) {
    expect(readdirSync(ran.cwd)).toEqual([]);
    expect(readdirSync(ran.decoy).sort()).toEqual([".config", ".pluxy-test-trust-roots.json"]);
    expect(existsSync(join(ran.decoy, ".config", "dev.pluxy.desktop.local"))).toBe(true);
  }

  asUser(
    "--real-home prints removal commands that, run, remove exactly what it wrote, whatever the paths hold",
    () => {
      for (const xdg of [false, true]) {
        const build = buildAt();
        const home = join(tempDir(), hostile);
        mkdirSync(home, { mode: 0o700 });
        writeFileSync(join(home, "keep"), "mine");
        const more: Record<string, string> = {};
        if (xdg) {
          more.XDG_CONFIG_HOME = join(tempDir(), `config ${hostile}`);
          more.XDG_DATA_HOME = join(tempDir(), `data ${hostile}`);
        }
        const r = start(build, home, ["--real-home"], more);
        expect(r.status).toBe(0);
        const config = join(more.XDG_CONFIG_HOME ?? join(home, ".config"), "dev.pluxy.desktop.local");
        const data = join(more.XDG_DATA_HOME ?? join(home, ".local", "share"), "dev.pluxy.desktop.local");
        mkdirSync(data, { recursive: true });
        writeFileSync(join(data, "cores"), "");
        mkdirSync(config, { recursive: true });
        writeFileSync(join(config, "window.json"), "");
        const commands = r.stderr.split("\n").filter((l) => l.startsWith("  rm "));
        expect(commands).toHaveLength(1);
        inert(runPrinted(commands));
        for (const gone of [config, data]) {
          expect(existsSync(gone)).toBe(false);
        }
        expect(readFileSync(join(home, "keep"), "utf8")).toBe("mine");
      }
    },
  );

  asUser(
    "--real-home refuses an XDG settings or data folder whose path holds a quote, a backslash or a control character, before printing anything",
    () => {
      for (const name of ["XDG_CONFIG_HOME", "XDG_DATA_HOME"]) {
        for (const bad of ['with"quote', "with\\backslash", "with\ttab"]) {
          const build = buildAt();
          const home = homeAt();
          const path = join(tempDir(), bad);
          refused(
            build,
            home,
            ["--real-home"],
            `not starting: the path in ${name} (${path}) holds a quote, backslash or control character${instead}`,
            { [name]: path },
          );
          expect(existsSync(path)).toBe(false);
        }
      }
    },
  );

  asUser(
    "--real-home takes a relative XDG folder as the app does: not at all, the folder under HOME instead",
    () => {
      const build = buildAt();
      const home = homeAt();
      const r = start(build, home, ["--real-home"], {
        XDG_CONFIG_HOME: "relative/config",
        XDG_DATA_HOME: "relative/data",
      });
      expect(r.status).toBe(0);
      const config = join(home, ".config", "dev.pluxy.desktop.local");
      const data = join(home, ".local", "share", "dev.pluxy.desktop.local");
      expect(r.stderr).toContain(`  ${config}/\n`);
      expect(r.stderr).toContain(`  rm -rf '${config}' '${data}'\n`);
    },
  );
});
