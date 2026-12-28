import { afterEach, describe, expect, test } from "bun:test";
import { spawn, spawnSync } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import {
  appendFileSync,
  chmodSync,
  cpSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  readlinkSync,
  renameSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { basename, join, sep } from "node:path";
import {
  buildStage,
  checkBundledCore,
  checkOutDir,
  copyAppTools,
  LOCAL_RECORD,
  type LocalTarget,
  localTarget,
  localVersion,
  psProcesses,
  swapIn,
} from "../package";

const windows = process.platform === "win32";
const coreProgram = windows ? "pluxy.exe" : "pluxy";
const bundleTool = windows ? "bundle-core.exe" : "bundle-core";
const onLinux = test.skipIf(process.platform !== "linux");
const onWindows = test.skipIf(process.platform !== "win32");
const asUser = test.skipIf(process.platform !== "linux" || process.getuid?.() === 0);

const app = join(import.meta.dir, "..");
const made: string[] = [];
afterEach(() => {
  for (const dir of made.splice(0)) rmSync(dir, { recursive: true, force: true });
});

function tempDir(): string {
  const dir = mkdtempSync(join(tmpdir(), "pluxy-local-build-test-"));
  made.push(dir);
  return dir;
}

function tree(dir: string): Record<string, string> {
  const out: Record<string, string> = {};
  const walk = (rel: string) => {
    for (const name of readdirSync(join(dir, rel)).sort()) {
      const path = join(rel, name);
      const st = lstatSync(join(dir, path));
      if (st.isSymbolicLink()) out[path] = `link ${readlinkSync(join(dir, path))}`;
      else if (st.isDirectory()) {
        out[path] = "folder";
        walk(path);
      } else out[path] = `file ${readFileSync(join(dir, path)).toString("base64")}`;
    }
  };
  walk("");
  return out;
}

function localBuildAt(outDir: string, record: Record<string, unknown> = {}) {
  if (windows) {
    mkdirSync(join(outDir, "app", "bundled"), { recursive: true });
    mkdirSync(join(outDir, "app", "app-tools"), { recursive: true });
    mkdirSync(join(outDir, "home"), { recursive: true });
    const setup = join(outDir, "pluxy_0.1.0+local.0123456789ab_x64-setup.exe");
    writeFileSync(join(outDir, "app", "pluxy-app.exe"), "old app");
    writeFileSync(join(outDir, "app", "pluxy.exe"), "old core");
    writeFileSync(join(outDir, "app", "bundled", "index.json"), '{"packages":{}}');
    writeFileSync(join(outDir, "app", "app-tools", "index.json"), '{"packages":{}}');
    writeFileSync(setup, "old setup");
    writeFileSync(join(outDir, "home", "account.json"), '{"account":1}');
    writeFileSync(
      join(outDir, LOCAL_RECORD),
      JSON.stringify({
        program: join(outDir, "app", "pluxy-app.exe"),
        setup,
        identifier: "dev.pluxy.desktop",
        product_name: "pluxy",
        signed: false,
        bundled_core: { version: "0.1.0+local.0123456789ab", packages: ["pluxy/claude"] },
        ...record,
      }),
    );
    return;
  }
  mkdirSync(join(outDir, "bin"), { recursive: true });
  mkdirSync(join(outDir, "lib", "pluxy Local", "core", "bundled"), { recursive: true });
  mkdirSync(join(outDir, "home", ".local", "share"), { recursive: true });
  writeFileSync(join(outDir, "bin", "pluxy-app-local"), "old app");
  writeFileSync(join(outDir, "bin", "pluxy"), "old core");
  writeFileSync(join(outDir, "lib", "pluxy Local", "core", "bundled", "index.json"), '{"packages":{}}');
  writeFileSync(join(outDir, "home", ".local", "share", "account.json"), '{"account":1}');
  writeFileSync(
    join(outDir, LOCAL_RECORD),
    JSON.stringify({
      program: join(outDir, "bin", "pluxy-app-local"),
      identifier: "dev.pluxy.desktop.local",
      product_name: "pluxy Local",
      bundled_core: { version: "0.1.0+local.0123456789ab", packages: ["pluxy/claude"] },
      ...record,
    }),
  );
}

const mac: LocalTarget = { os: "macos", arch: "arm64" };
const macProgram = (outDir: string, name = "pluxy-app") =>
  join(outDir, "pluxy.app", "Contents", "MacOS", name);

function macBuildAt(outDir: string, record: Record<string, unknown> = {}) {
  const contents = join(outDir, "pluxy.app", "Contents");
  mkdirSync(join(contents, "MacOS"), { recursive: true });
  mkdirSync(join(contents, "Resources", "core", "bundled"), { recursive: true });
  mkdirSync(join(contents, "Resources", "app-tools"), { recursive: true });
  writeFileSync(join(contents, "MacOS", "pluxy-app"), "old app");
  writeFileSync(join(contents, "MacOS", "pluxy"), "old core");
  writeFileSync(join(contents, "Resources", "core", "bundled", "index.json"), '{"packages":{}}');
  writeFileSync(join(contents, "Resources", "app-tools", "index.json"), '{"packages":{}}');
  const dmg = join(outDir, "pluxy_0.1.0+local.0123456789ab_aarch64.dmg");
  writeFileSync(dmg, "old disk image");
  writeFileSync(
    join(outDir, LOCAL_RECORD),
    JSON.stringify({
      program: macProgram(outDir),
      bundle: join(outDir, "pluxy.app"),
      dmg,
      identifier: "dev.pluxy.desktop",
      product_name: "pluxy",
      signed: "ad-hoc",
      bundled_core: { version: "0.1.0+local.0123456789ab", packages: ["pluxy/claude"] },
      ...record,
    }),
  );
}

describe("localTarget", () => {
  test("builds on x86_64 and arm64 Linux, x64 Windows and macOS on Apple silicon or Intel", () => {
    expect(localTarget("linux", "x64")).toEqual({ os: "linux", arch: "x64" });
    expect(localTarget("linux", "arm64")).toEqual({ os: "linux", arch: "arm64" });
    expect(localTarget("win32", "x64")).toEqual({ os: "windows" });
    expect(localTarget("darwin", "arm64")).toEqual({ os: "macos", arch: "arm64" });
    expect(localTarget("darwin", "x64")).toEqual({ os: "macos", arch: "x64" });
  });

  test("refuses anything else, naming what it is", () => {
    for (const [platform, cpu] of [
      ["linux", "arm"],
      ["win32", "arm64"],
      ["freebsd", "x64"],
    ] as const) {
      expect(() => localTarget(platform, cpu)).toThrow(
        `the local build is made on x86_64 or arm64 Linux, x64 Windows or macOS (Apple silicon or Intel); this is ${platform} ${cpu}`,
      );
    }
  });
});

describe("psProcesses", () => {
  test("reads each process's id and program, spaces in its path and all", () => {
    expect(
      psProcesses(
        "    1 /sbin/launchd\n  812 /Users/me/local build/pluxy.app/Contents/MacOS/pluxy-app\n\n 9001 -zsh\n",
      ),
    ).toEqual([
      { pid: "1", exe: "/sbin/launchd" },
      { pid: "812", exe: "/Users/me/local build/pluxy.app/Contents/MacOS/pluxy-app" },
      { pid: "9001", exe: "-zsh" },
    ]);
  });
});

function noProcesses(): string | (() => { pid: string; exe: string }[]) {
  if (windows) return () => [];
  const proc = join(tempDir(), "proc");
  mkdirSync(proc);
  return proc;
}

describe("checkOutDir", () => {
  test("lets a missing folder, an empty folder and a local build through", () => {
    const root = tempDir();
    const proc = noProcesses();
    expect(() => checkOutDir(join(root, "new"), proc)).not.toThrow();
    mkdirSync(join(root, "empty"));
    expect(() => checkOutDir(join(root, "empty"), proc)).not.toThrow();
    localBuildAt(join(root, "built"), { added_later: true });
    expect(() => checkOutDir(join(root, "built"), proc)).not.toThrow();
  });

  const elsewhere = windows ? "bun run package:local <folder>" : "make app-local LOCAL=<folder>";
  const notLocal = `holds files that are not a local build. Choose an empty or new folder: ${elsewhere}`;
  const refusals: [string, (outDir: string) => void, string][] = [
    ["a folder with files and no record", (d) => writeFileSync(join(d, "notes"), "mine"), notLocal],
    [
      "a folder whose record is someone else's",
      (d) => {
        writeFileSync(join(d, "notes"), "mine");
        writeFileSync(join(d, LOCAL_RECORD), '{"name":"my own project"}');
      },
      notLocal,
    ],
    ["a record that is not JSON", (d) => writeFileSync(join(d, LOCAL_RECORD), "{program:"), notLocal],
    [
      "a record of another identity",
      (d) => localBuildAt(d, { identifier: windows ? "dev.pluxy.desktop.test" : "dev.pluxy.desktop" }),
      notLocal,
    ],
    ["a record with no core version", (d) => localBuildAt(d, { bundled_core: { packages: [] } }), notLocal],
    [
      "a record whose program is outside the folder",
      (d) => localBuildAt(d, { program: "/usr/bin/true" }),
      notLocal,
    ],
    [
      "a record whose program is the folder's neighbour",
      (d) => localBuildAt(d, { program: `${d}-x/bin/app` }),
      notLocal,
    ],
    [
      "a record whose program is relative",
      (d) => localBuildAt(d, { program: windows ? "app/pluxy-app.exe" : "bin/pluxy-app-local" }),
      notLocal,
    ],
    [
      "a record whose program is another file in the folder",
      (d) => {
        writeFileSync(join(d, "notes"), "mine");
        localBuildAt(d, { program: join(d, "notes") });
      },
      notLocal,
    ],
    [
      "a build whose app is gone",
      (d) => {
        localBuildAt(d);
        rmSync(windows ? join(d, "app", "pluxy-app.exe") : join(d, "bin", "pluxy-app-local"));
      },
      notLocal,
    ],
    [
      "a build whose core is gone",
      (d) => {
        localBuildAt(d);
        rmSync(windows ? join(d, "app", "pluxy.exe") : join(d, "bin", "pluxy"));
      },
      notLocal,
    ],
    [
      "a build whose providers are gone",
      (d) => {
        localBuildAt(d);
        rmSync(windows ? join(d, "app", "bundled") : join(d, "lib"), { recursive: true });
      },
      notLocal,
    ],
  ];
  if (!windows) {
    refusals.push(
      [
        "a build whose app is a link",
        (d) => {
          localBuildAt(d);
          rmSync(join(d, "bin", "pluxy-app-local"));
          symlinkSync("/usr/bin/true", join(d, "bin", "pluxy-app-local"));
        },
        notLocal,
      ],
      [
        "a build whose bin folder is a link",
        (d) => {
          localBuildAt(d);
          renameSync(join(d, "bin"), `${d}-bin`);
          symlinkSync(`${d}-bin`, join(d, "bin"));
        },
        notLocal,
      ],
    );
  }
  for (const [name, fill, said] of refusals) {
    test(`refuses ${name}, leaving every file`, () => {
      const outDir = join(tempDir(), "out");
      mkdirSync(outDir);
      fill(outDir);
      const before = tree(outDir);
      expect(() => checkOutDir(outDir, noProcesses())).toThrow(`not building into ${outDir}: it ${said}`);
      expect(tree(outDir)).toEqual(before);
    });
  }

  onLinux("refuses a link, even to a local build", () => {
    const root = tempDir();
    localBuildAt(join(root, "real"));
    symlinkSync(join(root, "real"), join(root, "out"));
    expect(() => checkOutDir(join(root, "out"), noProcesses())).toThrow(
      `not building into ${join(root, "out")}: it is a link. Name the folder itself: make app-local LOCAL=<folder>`,
    );
    expect(existsSync(join(root, "real", "home", ".local", "share", "account.json"))).toBe(true);
  });

  onLinux("refuses a folder under a link, naming its own path", () => {
    const root = tempDir();
    mkdirSync(join(root, "real"));
    localBuildAt(join(root, "real", "out"));
    symlinkSync(join(root, "real"), join(root, "via"));
    const before = tree(join(root, "real"));
    for (const outDir of [join(root, "via", "out"), join(root, "via", "new", "out")]) {
      expect(() => checkOutDir(outDir, noProcesses())).toThrow(
        `not building into ${outDir}: ${join(root, "via")} is a link or inside one. Name the folder by its own path: make app-local LOCAL=${outDir.replace(join(root, "via"), join(root, "real"))}`,
      );
    }
    expect(tree(join(root, "real"))).toEqual(before);
  });

  test("refuses a file", () => {
    const outDir = join(tempDir(), "out");
    writeFileSync(outDir, "mine");
    expect(() => checkOutDir(outDir, noProcesses())).toThrow(
      `not building into ${outDir}: it is not a folder`,
    );
    expect(readFileSync(outDir, "utf8")).toBe("mine");
  });

  test("refuses while a .old folder is left from an earlier build, whatever the folder holds", () => {
    const root = tempDir();
    const outDir = join(root, "out");
    localBuildAt(`${outDir}.old`);
    const before = tree(`${outDir}.old`);
    const said = `${outDir}.old is left from an earlier build and may hold its home folder: move out what you need, delete it, then build again`;
    expect(() => checkOutDir(outDir, noProcesses())).toThrow(said);
    localBuildAt(outDir);
    expect(() => checkOutDir(outDir, noProcesses())).toThrow(said);
    expect(tree(`${outDir}.old`)).toEqual(before);
  });

  onLinux("refuses while a program runs from the folder: the app, or a core in its home folder", () => {
    const root = tempDir();
    const outDir = join(root, "out");
    localBuildAt(outDir);
    const proc = noProcesses() as string;
    mkdirSync(join(proc, "4242"));
    mkdirSync(join(proc, "self"));
    symlinkSync("/usr/bin/sleep", join(proc, "4242", "exe"));
    mkdirSync(join(proc, "4343"));
    expect(() => checkOutDir(outDir, proc)).not.toThrow();
    const said = `pluxy (local build) is running from ${outDir}: quit it from its tray menu, then build again`;
    for (const exe of [
      join(outDir, "bin", "pluxy-app-local"),
      `${join(outDir, "home", ".local", "share", "cores", "pluxy")} (deleted)`,
    ]) {
      mkdirSync(join(proc, "4444"));
      symlinkSync(exe, join(proc, "4444", "exe"));
      expect(() => checkOutDir(outDir, proc)).toThrow(said);
      rmSync(join(proc, "4444"), { recursive: true });
    }
  });

  onWindows("refuses while a program runs from the folder on Windows", () => {
    const root = tempDir();
    const outDir = join(root, "out");
    localBuildAt(outDir);
    expect(() =>
      checkOutDir(outDir, () => [{ pid: "4242", exe: "C:\\Windows\\System32\\notepad.exe" }]),
    ).not.toThrow();
    expect(() =>
      checkOutDir(outDir, () => [{ pid: "4444", exe: join(outDir, "app", "pluxy-app.exe") }]),
    ).toThrow(`pluxy is running from ${outDir}: quit it from its tray menu, then build again`);
  });

  onLinux("refuses when it cannot list the processes", () => {
    const outDir = join(tempDir(), "out");
    localBuildAt(outDir);
    const before = tree(outDir);
    const proc = join(tempDir(), "no-proc");
    expect(() => checkOutDir(outDir, proc)).toThrow(
      `cannot tell whether pluxy (local build) is running: ${proc} cannot be listed (ENOENT)`,
    );
    expect(tree(outDir)).toEqual(before);
  });

  onLinux("refuses when it cannot read the program of a process of this user's with no capability", () => {
    const outDir = join(tempDir(), "out");
    localBuildAt(outDir);
    const proc = noProcesses() as string;
    const entry = (pid: string, caps: string) => {
      mkdirSync(join(proc, pid));
      writeFileSync(join(proc, pid, "exe"), "");
      writeFileSync(join(proc, pid, "status"), `Name:\tx\nCapInh:\t0000000000000000\nCapPrm:\t${caps}\n`);
    };
    entry("4646", "0000000800000000");
    expect(() => checkOutDir(outDir, proc)).not.toThrow();
    entry("4545", "0000000000000000");
    expect(() => checkOutDir(outDir, proc)).toThrow(
      `cannot tell whether pluxy (local build) is running: ${join(proc, "4545", "exe")} cannot be read (EINVAL)`,
    );
  });

  onLinux(
    "lets a build through on the real /proc, whose processes it may not read are not the build's",
    () => {
      const outDir = join(tempDir(), "out");
      localBuildAt(outDir);
      expect(() => checkOutDir(outDir)).not.toThrow();
    },
  );
});

describe("checkOutDir on macOS", () => {
  const none = () => [];
  const notLocal =
    "holds files that are not a local build. Choose an empty or new folder: make app-local LOCAL=<folder>";

  test("lets a missing folder, an empty folder and a macOS local build through", () => {
    const root = tempDir();
    expect(() => checkOutDir(join(root, "new"), none, mac)).not.toThrow();
    mkdirSync(join(root, "empty"));
    expect(() => checkOutDir(join(root, "empty"), none, mac)).not.toThrow();
    macBuildAt(join(root, "built"));
    expect(() => checkOutDir(join(root, "built"), none, mac)).not.toThrow();
  });

  const refusals: [string, (outDir: string) => void][] = [
    ["a Linux local build", (d) => localBuildAt(d)],
    ["a record of another identity", (d) => macBuildAt(d, { identifier: "dev.pluxy.desktop.local" })],
    ["a record with no disk image", (d) => macBuildAt(d, { dmg: undefined })],
    ["a record whose disk image is outside the folder", (d) => macBuildAt(d, { dmg: "/tmp/pluxy.dmg" })],
    ["a record whose program is outside the bundle", (d) => macBuildAt(d, { program: join(d, "pluxy-app") })],
    [
      "a build whose core is gone",
      (d) => {
        macBuildAt(d);
        rmSync(join(d, "pluxy.app", "Contents", "MacOS", "pluxy"));
      },
    ],
    [
      "a build whose add-ons are gone",
      (d) => {
        macBuildAt(d);
        rmSync(join(d, "pluxy.app", "Contents", "Resources", "app-tools"), { recursive: true });
      },
    ],
    [
      "a build whose providers are gone",
      (d) => {
        macBuildAt(d);
        rmSync(join(d, "pluxy.app", "Contents", "Resources", "core"), { recursive: true });
      },
    ],
  ];
  for (const [name, fill] of refusals) {
    test(`refuses ${name}, leaving every file`, () => {
      const outDir = join(tempDir(), "out");
      mkdirSync(outDir);
      fill(outDir);
      const before = tree(outDir);
      expect(() => checkOutDir(outDir, none, mac)).toThrow(`not building into ${outDir}: it ${notLocal}`);
      expect(tree(outDir)).toEqual(before);
    });
  }

  test("refuses while a program runs from the folder, and only then", () => {
    const outDir = join(tempDir(), "out");
    macBuildAt(outDir);
    expect(() =>
      checkOutDir(outDir, () => [{ pid: "1", exe: "/Applications/pluxy.app/Contents/MacOS/pluxy-app" }], mac),
    ).not.toThrow();
    expect(() => checkOutDir(outDir, () => [{ pid: "812", exe: macProgram(outDir) }], mac)).toThrow(
      `pluxy is running from ${outDir}: quit it from its menu bar icon, then build again`,
    );
  });
});

describe("swapIn", () => {
  const newProgramPath = (dir: string) =>
    windows ? join(dir, "app", "pluxy-app.exe") : join(dir, "bin", "pluxy-app-local");

  function staged() {
    const root = tempDir();
    const outDir = join(root, "out");
    localBuildAt(outDir);
    writeFileSync(join(outDir, "left-by-old"), "old");
    const stage = mkdtempSync(`${outDir}.stage-`);
    mkdirSync(join(stage, windows ? "app" : "bin"));
    writeFileSync(newProgramPath(stage), "new app");
    writeFileSync(join(stage, LOCAL_RECORD), "{}");
    return { root, outDir, stage };
  }

  test("renames the stage in when there is no folder yet, or an empty one", () => {
    for (const empty of [false, true]) {
      const root = tempDir();
      const stage = join(root, "out.stage-1");
      mkdirSync(stage);
      writeFileSync(join(stage, "x"), "new");
      if (empty) mkdirSync(join(root, "out"));
      swapIn(stage, join(root, "out"));
      expect(readdirSync(root)).toEqual(["out"]);
      expect(readFileSync(join(root, "out", "x"), "utf8")).toBe("new");
    }
  });

  test("puts the new build in place and keeps the home folder; nothing else of the old build stays", () => {
    const { root, outDir, stage } = staged();
    const home = tree(join(outDir, "home"));
    swapIn(stage, outDir);
    expect(readdirSync(root)).toEqual(["out"]);
    expect(readFileSync(newProgramPath(outDir), "utf8")).toBe("new app");
    expect(tree(join(outDir, "home"))).toEqual(home);
    expect(existsSync(join(outDir, "left-by-old"))).toBe(false);
  });

  test("a failed rename of the stage puts the old build back as it was", () => {
    const { outDir, stage } = staged();
    const before = tree(outDir);
    const move = (from: string, to: string) => {
      if (from === stage) throw new Error("EXDEV: cross-device link not permitted");
      renameSync(from, to);
    };
    expect(() => swapIn(stage, outDir, move)).toThrow(
      `could not put the new build in place (EXDEV: cross-device link not permitted); the previous build is back in ${outDir}`,
    );
    expect(tree(outDir)).toEqual(before);
    expect(existsSync(`${outDir}.old`)).toBe(false);
  });

  test("when putting the old build back fails too, it stays whole in .old and the message says so", () => {
    const { outDir, stage } = staged();
    const before = tree(outDir);
    const move = (from: string, to: string) => {
      if (from === stage || from === `${outDir}.old`) throw new Error("EIO");
      renameSync(from, to);
    };
    expect(() => swapIn(stage, outDir, move)).toThrow(
      `could not put the new build in place (EIO); the previous build and its home folder are in ${outDir}.old: move it back to ${outDir}`,
    );
    expect(tree(`${outDir}.old`)).toEqual(before);
  });

  test("a failed move of the home folder keeps .old, home folder and all", () => {
    const { outDir, stage } = staged();
    const home = tree(join(outDir, "home"));
    const move = (from: string, to: string) => {
      if (from.endsWith(`.old${sep}home`)) throw new Error("EACCES");
      renameSync(from, to);
    };
    expect(() => swapIn(stage, outDir, move)).toThrow(
      `the new build is in ${outDir}, but its home folder could not be moved there (EACCES): it is in ${join(`${outDir}.old`, "home")}`,
    );
    expect(tree(join(`${outDir}.old`, "home"))).toEqual(home);
    expect(readFileSync(newProgramPath(outDir), "utf8")).toBe("new app");
  });

  asUser("an old build that cannot be removed is named, with the new build and home folder in place", () => {
    const { outDir, stage } = staged();
    const home = tree(join(outDir, "home"));
    mkdirSync(join(outDir, "locked"));
    writeFileSync(join(outDir, "locked", "file"), "x");
    chmodSync(join(outDir, "locked"), 0o555);
    let said = "";
    try {
      swapIn(stage, outDir);
    } catch (e) {
      said = (e as Error).message;
    } finally {
      chmodSync(join(`${outDir}.old`, "locked"), 0o755);
    }
    expect(said).toStartWith(
      `the new build is in ${outDir} with its home folder, but the previous build could not be removed (EACCES`,
    );
    expect(said).toEndWith(`: delete ${outDir}.old, then build again`);
    expect(readFileSync(newProgramPath(outDir), "utf8")).toBe("new app");
    expect(tree(join(outDir, "home"))).toEqual(home);
  });

  test("a failed first rename leaves everything as it was", () => {
    const { outDir, stage } = staged();
    const before = tree(outDir);
    const move = (from: string, to: string) => {
      if (from === outDir) throw new Error("EBUSY");
      renameSync(from, to);
    };
    expect(() => swapIn(stage, outDir, move)).toThrow(
      `could not put the new build in place (EBUSY); ${outDir} is as it was`,
    );
    expect(tree(outDir)).toEqual(before);
  });
});

describe("the command", () => {
  function standIns(cargo: string): string {
    const bin = join(tempDir(), "bin");
    mkdirSync(bin);
    writeFileSync(join(bin, "cargo"), `#!/bin/sh\n${cargo}\n`);
    chmodSync(join(bin, "cargo"), 0o755);
    return bin;
  }

  onLinux("a build that fails leaves the old build as it was and no stage", () => {
    const root = tempDir();
    const outDir = join(root, "out");
    localBuildAt(outDir);
    const before = tree(outDir);
    const r = spawnSync(process.execPath, ["package.ts", "local", outDir], {
      cwd: app,
      env: { ...process.env, PATH: standIns("echo cargo is broken here >&2; exit 3") },
      encoding: "utf8",
    });
    expect(r.status).toBe(1);
    expect(r.stderr).toContain("package local: cargo build --release --locked");
    expect(r.stderr).toContain(`package local: the build failed; ${outDir} is as it was`);
    expect(tree(outDir)).toEqual(before);
    expect(readdirSync(root)).toEqual(["out"]);
  });

  test("a folder that is not a local build is refused before anything runs", () => {
    const root = tempDir();
    const outDir = join(root, "out");
    mkdirSync(outDir);
    writeFileSync(join(outDir, LOCAL_RECORD), "{}");
    writeFileSync(join(outDir, "notes"), "mine");
    const before = tree(outDir);
    const r = spawnSync(process.execPath, ["package.ts", "local", outDir], {
      cwd: app,
      env: windows ? process.env : { ...process.env, PATH: standIns(`: > ${join(root, "cargo-ran")}`) },
      encoding: "utf8",
    });
    expect(r.status).toBe(1);
    expect(r.stderr).toContain(
      `package local: not building into ${outDir}: it holds files that are not a local build`,
    );
    expect(tree(outDir)).toEqual(before);
    expect(readdirSync(root)).toEqual(["out"]);
  });

  onLinux(
    "SIGINT stops the build: the command ends with 130, the stage is gone, the old build stays",
    async () => {
      const root = tempDir();
      const outDir = join(root, "out");
      localBuildAt(outDir);
      const before = tree(outDir);
      const started = join(root, "cargo-started");
      const child = spawn(process.execPath, ["package.ts", "local", outDir], {
        cwd: app,
        env: { ...process.env, PATH: standIns(`: > ${started}; exec /bin/sleep 30`) },
        stdio: ["ignore", "ignore", "pipe"],
      });
      let stderr = "";
      child.stderr.on("data", (b) => {
        stderr += b;
      });
      const ended = new Promise<number | null>((done) => child.on("close", (code) => done(code)));
      for (let i = 0; i < 400 && !existsSync(started); i++) await Bun.sleep(50);
      expect(existsSync(started)).toBe(true);
      expect(readdirSync(root).some((n) => n.startsWith("out.stage-"))).toBe(true);
      const t0 = Date.now();
      child.kill("SIGINT");
      expect(await ended).toBe(130);
      expect(Date.now() - t0).toBeLessThan(10_000);
      expect(stderr).toContain(`package local: the build failed; ${outDir} is as it was`);
      expect(readdirSync(root).sort()).toEqual(["cargo-started", "out"]);
      expect(tree(outDir)).toEqual(before);
    },
    30_000,
  );
});

describe("the final phase", () => {
  function finalPhase(outDir: string, when: "build" | "swap" | "replace") {
    const script = join(tempDir(), "final-phase.ts");
    writeFileSync(
      script,
      `import { mkdirSync, renameSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { interrupted, localBuild } from ${JSON.stringify(join(app, "package.ts"))};
const [outDir, when, proc] = process.argv.slice(2) as [string, string, string];
try {
  await localBuild(outDir, {
    proc,
    build: async (stage, version, program) => {
      mkdirSync(join(stage, "bin"));
      mkdirSync(join(stage, "lib", "pluxy Local", "core", "bundled"), { recursive: true });
      writeFileSync(join(stage, "bin", "pluxy-app-local"), "new app");
      writeFileSync(join(stage, "bin", "pluxy"), "new core");
      writeFileSync(join(stage, "lib", "pluxy Local", "core", "bundled", "index.json"), "{}");
      writeFileSync(
        join(stage, "local-build.json"),
        JSON.stringify({ program, identifier: "dev.pluxy.desktop.local", product_name: "pluxy Local", bundled_core: { version, packages: [] } }),
      );
      if (when === "build") process.kill(process.pid, "SIGTERM");
      return { version, manifest: "", dir: "", packages: [], addOns: [] };
    },
    move: (from, to) => {
      if (when === "replace" && from === outDir) {
        renameSync(outDir, \`\${outDir}-aside\`);
        mkdirSync(outDir);
        writeFileSync(join(outDir, "notes"), "mine");
      }
      renameSync(from, to);
      if (when === "swap" && to === \`\${outDir}.old\`) process.kill(process.pid, "SIGTERM");
    },
  });
} catch (e) {
  console.error(\`package local: \${(e as Error).message}\`);
  process.exitCode = interrupted ? 130 : 1;
}
`,
    );
    return spawnSync(process.execPath, [script, outDir, when, noProcesses() as string], { encoding: "utf8" });
  }

  onLinux("SIGTERM as the build ends, before the swap: exit 130, the old build stays, no stage", () => {
    const root = tempDir();
    const outDir = join(root, "out");
    localBuildAt(outDir);
    const before = tree(outDir);
    const r = finalPhase(outDir, "build");
    expect(r.stderr).toContain("package local: stopped by SIGTERM");
    expect(r.stderr).toContain(`package local: the build failed; ${outDir} is as it was`);
    expect(r.status).toBe(130);
    expect(tree(outDir)).toEqual(before);
    expect(readdirSync(root)).toEqual(["out"]);
  });

  onLinux(
    "SIGTERM during the swap waits for it: exit 130, saying the new build is in place, home folder kept",
    () => {
      const root = tempDir();
      const outDir = join(root, "out");
      localBuildAt(outDir);
      const home = tree(join(outDir, "home"));
      const r = finalPhase(outDir, "swap");
      expect(r.stderr).toMatch(
        new RegExp(
          `package local: stopped by SIGTERM once the new build was in place: ${outDir} holds the new build, pluxy \\S+\\+local\\.[0-9a-f]{12}\\n`,
        ),
      );
      expect(r.status).toBe(130);
      expect(readdirSync(root)).toEqual(["out"]);
      expect(readFileSync(join(outDir, "bin", "pluxy-app-local"), "utf8")).toBe("new app");
      expect(tree(join(outDir, "home"))).toEqual(home);
    },
  );

  onLinux(
    "a folder put in the build's place after its last check is not deleted: it and the build stay",
    () => {
      const root = tempDir();
      const outDir = join(root, "out");
      localBuildAt(outDir);
      const build = tree(outDir);
      const r = finalPhase(outDir, "replace");
      expect(r.stderr).toContain(
        `package local: not putting the new build in place: ${outDir} is no longer a local build (it changed while the build ran); it is as it was`,
      );
      expect(r.status).toBe(1);
      expect(tree(outDir)).toEqual({ notes: `file ${Buffer.from("mine").toString("base64")}` });
      expect(tree(`${outDir}-aside`)).toEqual(build);
      expect(readdirSync(root).sort()).toEqual(["out", "out-aside"]);
    },
  );
});

function manifestOf(core: string) {
  const files = [coreProgram, "bundled/index.json"].map((path) => {
    const bytes = readFileSync(join(core, ...path.split("/")));
    return {
      path,
      size: bytes.length,
      sha256: createHash("sha256").update(bytes).digest("hex"),
      executable: path === coreProgram,
    };
  });
  return { format: 1, version: "0.1.0+local.0123456789ab", descriptor_sha256: "0".repeat(64), files };
}

describe("checkBundledCore", () => {
  function recorded(): { manifest: string; place: { core: string; bundled: string } } {
    const root = tempDir();
    const manifest = join(root, "bundled-core.json");
    writeFileSync(
      manifest,
      JSON.stringify({
        format: 1,
        version: "0.1.0+local.0123456789ab",
        descriptor_sha256: "0".repeat(64),
        files: [
          {
            path: coreProgram,
            size: 12,
            sha256: "ed053a9bdfd570e9448070c137aeb3e4bc94d0b8ba9e90820252a1342812e9d9",
            executable: true,
          },
          {
            path: "bundled/index.json",
            size: 32,
            sha256: "1a984b8c4bbd25437c0f5691706c5265dad1efc2892a6d41b4ca71455d97d8e5",
            executable: false,
          },
        ],
      }),
    );
    const contents = join(root, "pluxy.app", "Contents");
    const place = {
      core: join(contents, "MacOS", "pluxy"),
      bundled: join(contents, "Resources", "core", "bundled"),
    };
    mkdirSync(join(contents, "MacOS"), { recursive: true });
    mkdirSync(place.bundled, { recursive: true });
    writeFileSync(place.core, "core program");
    writeFileSync(join(place.bundled, "index.json"), '{"packages":{"pluxy/openai":{}}}');
    return { manifest, place };
  }

  test("passes a bundle whose core and bundled files are the ones recorded, byte for byte", () => {
    const { manifest, place } = recorded();
    expect(() => checkBundledCore(manifest, place, "the app bundle")).not.toThrow();
  });

  test("refuses a core of another size, naming both sizes as the app would", () => {
    const { manifest, place } = recorded();
    appendFileSync(place.core, " signed again");
    expect(() => checkBundledCore(manifest, place, "the app bundle")).toThrow(
      `the app bundle holds a core other than the one recorded in the app (${coreProgram} is 25 bytes, not 12)`,
    );
  });

  test("refuses a core of the recorded size with other bytes", () => {
    const { manifest, place } = recorded();
    writeFileSync(place.core, "core PROGRAM");
    expect(() => checkBundledCore(manifest, place, "the disk image")).toThrow(
      `the disk image holds a core other than the one recorded in the app (${coreProgram} differs from what the app lists)`,
    );
  });

  test("refuses a missing bundled file and a link in place of the core", () => {
    const missing = recorded();
    rmSync(join(missing.place.bundled, "index.json"));
    expect(() => checkBundledCore(missing.manifest, missing.place, "the app bundle")).toThrow(
      "(bundled/index.json is missing)",
    );
    const linked = recorded();
    const real = `${linked.place.core}-real`;
    renameSync(linked.place.core, real);
    symlinkSync(real, linked.place.core, windows ? "junction" : "file");
    expect(readlinkSync(linked.place.core)).toBe(real);
    expect(() => checkBundledCore(linked.manifest, linked.place, "the app bundle")).toThrow(
      `(${coreProgram} is not a regular file)`,
    );
  });
});

describe("buildStage", () => {
  const hostPlatform = windows ? "windows/amd64" : process.arch === "arm64" ? "linux/arm64" : "linux/amd64";

  function toolPrograms(platform = hostPlatform): string[] {
    const tools = join(app, "..", "coding-tools");
    const names: string[] = [];
    for (const folder of readdirSync(tools)) {
      const manifest = join(tools, folder, "pluxy-extension.json");
      if (folder === "usage-fixture" || !existsSync(manifest)) continue;
      const program = JSON.parse(readFileSync(manifest, "utf8")).app?.programs?.[platform];
      if (typeof program === "string") names.push(basename(program));
    }
    return names.sort();
  }

  type Call = { cmd: string; args: string[]; env?: Record<string, string>; config?: unknown };
  type Altered = "bundle" | "disk image" | "Intel core" | "Intel app on disk image";

  async function planned(on?: LocalTarget, targetDir?: string, altered?: Altered, calls: Call[] = []) {
    const macos = on?.os === "macos";
    const intel = macos && on.arch === "x64";
    const macTriple = intel ? "x86_64-apple-darwin" : "aarch64-apple-darwin";
    const root = tempDir();
    const target = targetDir ?? join(root, "target");
    const stage = join(root, "stage");
    mkdirSync(stage);
    const outDir = join(root, "local-build");
    const images = new Map<string, string>();
    const copyImage = (source: string, dest: string) => {
      cpSync(source, dest, {
        recursive: true,
        verbatimSymlinks: true,
        filter: (from, to) => {
          if (!windows || !lstatSync(from).isSymbolicLink()) return true;
          symlinkSync(readlinkSync(from), to, "junction");
          return false;
        },
      });
    };
    const after = (args: string[], flag: string) => args[args.indexOf(flag) + 1] as string;
    const version = "0.1.0+local.0123456789ab";
    const run = async (cmd: string, args: string[], _cwd: string, env?: Record<string, string>) => {
      const config = args.includes("--config")
        ? JSON.parse(readFileSync(after(args, "--config"), "utf8"))
        : undefined;
      const platform = args.includes("-platforms") ? after(args, "-platforms") : hostPlatform;
      const platformDir = platform.replace("/", "-");
      calls.push({ cmd, args, env, config });
      if (cmd === "go" && args[0] === "run" && args.includes("-app-tools")) {
        const programs = join(after(args, "-app-tools"), platformDir);
        const dest = join(after(args, "-out"), "app-tools");
        mkdirSync(dest, { recursive: true });
        const packages: Record<string, unknown> = {};
        for (const name of readdirSync(programs)) {
          const idName = name.replace(/\.exe$/i, "");
          const bytes = Buffer.from(`archive of ${readFileSync(join(programs, name), "utf8")}`);
          const url = `pluxy-${idName}-0.1.0-${platformDir}.tar.gz`;
          writeFileSync(join(dest, url), bytes);
          const sha256 = createHash("sha256").update(bytes).digest("hex");
          packages[`pluxy/${idName}`] = {
            releases: [{ version: "0.1.0", artifacts: { [platform]: { url, size: bytes.length, sha256 } } }],
          };
        }
        writeFileSync(join(dest, "index.json"), JSON.stringify({ registry_version: 0, packages }));
      } else if (cmd === "go" && args[0] === "run") {
        const clients = args.includes("-clients") ? join(after(args, "-clients"), platformDir) : "";
        if (!clients || !existsSync(clients) || readdirSync(clients).length === 0) {
          throw new Error(`core pluxy-pack ran without built client programs: ${args.join(" ")}`);
        }
        mkdirSync(join(after(args, "-out"), "bundled"), { recursive: true });
        writeFileSync(join(after(args, "-out"), "bundled", "index.json"), '{"packages":{"pluxy/openai":{}}}');
      } else if (cmd === "go" && args[0] === "build") {
        writeFileSync(after(args, "-o"), altered === "Intel core" ? "Intel core program" : "core program");
      } else if (cmd === "cargo" && args.includes("--release")) {
        mkdirSync(join(target, "release"), { recursive: true });
        for (const name of args.filter((_, i) => args[i - 1] === "--bin")) {
          writeFileSync(join(target, "release", windows && !macos ? `${name}.exe` : name), `program ${name}`);
        }
      } else if (cmd === "cargo" && args.includes("bundle-core")) {
      } else if (basename(cmd) === bundleTool) {
        const out = args[4] as string;
        mkdirSync(join(out, "core", "bundled"), { recursive: true });
        cpSync(join(args[0] as string, "..", `core-${args[1]}`, coreProgram), join(out, "core", coreProgram));
        writeFileSync(join(out, "core", "bundled", "index.json"), '{"packages":{"pluxy/openai":{}}}');
        writeFileSync(join(out, "bundled-core.json"), JSON.stringify(manifestOf(join(out, "core"))));
      } else if (basename(cmd) === "tauri" || args.some((a) => a.endsWith("tauri.js"))) {
        mkdirSync(join(target, "release"), { recursive: true });
        if (macos) {
          const contents = join(target, "release", "bundle", "macos", "pluxy.app", "Contents");
          mkdirSync(join(contents, "MacOS"), { recursive: true });
          writeFileSync(join(contents, "MacOS", "pluxy-app"), "app program");
          const bundle = (config as { bundle: { externalBin: string[]; resources: Record<string, string> } })
            .bundle;
          cpSync(`${bundle.externalBin[0]}-${macTriple}`, join(contents, "MacOS", "pluxy"));
          for (const [from, to] of Object.entries(bundle.resources)) {
            cpSync(from, join(contents, "Resources", to), { recursive: true });
          }
          const signingIdentity = (config as { bundle: { macOS?: { signingIdentity?: string } } }).bundle
            .macOS?.signingIdentity;
          if (signingIdentity !== undefined && !args.includes("--no-sign")) {
            appendFileSync(join(contents, "MacOS", "pluxy"), " signed again");
          }
          if (altered === "bundle") appendFileSync(join(contents, "MacOS", "pluxy"), " changed");
          writeFileSync(join(target, "release", "pluxy"), "sidecar copy");
        } else if (windows) {
          writeFileSync(join(target, "release", "pluxy-app.exe"), "app program");
          mkdirSync(join(target, "release", "bundle", "nsis"), { recursive: true });
          writeFileSync(
            join(target, "release", "bundle", "nsis", `pluxy_${version}_x64-setup.exe`),
            "nsis setup",
          );
        } else {
          writeFileSync(join(target, "release", "pluxy-app-local"), "app program");
        }
      } else if (cmd === "ditto") {
        cpSync(args[3] as string, args[4] as string, { recursive: true });
      } else if (cmd === "codesign" && basename(args.at(-1) as string) === coreProgram) {
        appendFileSync(args.at(-1) as string, " signed");
      } else if (cmd === "codesign") {
        const contents = join(args.at(-1) as string, "Contents");
        if (args.includes("--deep")) appendFileSync(join(contents, "MacOS", "pluxy"), " signed again");
        appendFileSync(join(contents, "MacOS", "pluxy-app"), " sealed");
        mkdirSync(join(contents, "_CodeSignature"), { recursive: true });
        writeFileSync(join(contents, "_CodeSignature", "CodeResources"), "resources sealed");
      } else if (cmd === "lipo") {
        const binary = readFileSync(args[0] as string, "utf8");
        const cpu = intel || binary.startsWith("Intel ") ? "x86_64" : "arm64";
        if (args[1] !== "-verify_arch" || args[2] !== cpu) throw new Error("lipo exited with 1");
      } else if (cmd === "hdiutil" && args[0] === "create") {
        const dmg = args.at(-1) as string;
        const image = join(root, "images", basename(dmg));
        copyImage(after(args, "-srcfolder"), image);
        images.set(dmg, image);
        writeFileSync(dmg, "disk image");
      } else if (cmd === "hdiutil" && args[0] === "attach") {
        const mount = after(args, "-mountpoint");
        copyImage(images.get(args.at(-1) as string) as string, mount);
        if (altered === "disk image") {
          appendFileSync(join(mount, "pluxy.app", "Contents", "MacOS", "pluxy"), " changed");
        }
        if (altered === "Intel app on disk image") writeFileSync(macProgram(mount), "Intel app program");
      } else throw new Error(`a command the plan does not have: ${cmd} ${args.join(" ")}`);
    };
    const cleanup = (cmd: string, args: string[]) => {
      expect([cmd, args[0]]).toEqual(["hdiutil", "detach"]);
      calls.push({ cmd, args });
      for (const name of readdirSync(args[1] as string)) {
        rmSync(join(args[1] as string, name), { recursive: true, force: true });
      }
    };
    const before = process.env.CARGO_TARGET_DIR;
    process.env.CARGO_TARGET_DIR = target;
    try {
      const program = macos
        ? macProgram(outDir)
        : windows
          ? join(outDir, "app", "pluxy-app.exe")
          : join(outDir, "bin", "pluxy-app-local");
      const built = await buildStage(
        stage,
        version,
        program,
        { run, cleanup },
        {
          prepareNsis: async () => {},
          triple: () => (macos ? macTriple : "x86_64-pc-windows-msvc"),
          symlink: (to, path) => {
            if (!windows) return symlinkSync(to, path);
            expect(to).toBe("/Applications");
            symlinkSync(join(root, "Applications"), path, "junction");
          },
          ...(on ? { target: on } : {}),
        },
      );
      return { stage, outDir, built, calls, images };
    } finally {
      if (before === undefined) delete process.env.CARGO_TARGET_DIR;
      else process.env.CARGO_TARGET_DIR = before;
    }
  }

  for (const [cpu, platform] of [
    ["x64", "linux/amd64"],
    ["arm64", "linux/arm64"],
  ] as const) {
    onLinux(`packs app tools and core clients for ${platform}`, async () => {
      const { stage, calls } = await planned(localTarget("linux", cpu));
      for (const flag of ["-app-tools", "-clients"]) {
        const args = calls.find((c) => c.cmd === "go" && c.args.includes(flag))?.args ?? [];
        expect(args[args.indexOf("-platforms") + 1]).toBe(platform);
      }
      const tools = join(stage, "lib", "pluxy Local", "app-tools");
      const index = JSON.parse(readFileSync(join(tools, "index.json"), "utf8"));
      expect(Object.keys(index.packages["pluxy/codex-setup"].releases[0].artifacts)).toEqual([platform]);
    });
  }

  test("builds every coding-tool add-on into the stage, listed as pluxy-pack lists them", async () => {
    const { stage, built, calls } = await planned();
    const programs = toolPrograms();
    expect(programs.length).toBeGreaterThan(0);
    const bins = programs.map((p) => p.replace(/\.exe$/i, "")).sort();
    const cargo = calls.find((c) => c.cmd === "cargo" && c.args.includes("--release"));
    expect(cargo?.args.filter((_, i, a) => a[i - 1] === "--bin").sort()).toEqual(bins);
    const appPackIndex = calls.findIndex(
      (c) => c.cmd === "go" && c.args[0] === "run" && c.args.includes("-app-tools"),
    );
    const corePackIndex = calls.findIndex(
      (c) => c.cmd === "go" && c.args[0] === "run" && !c.args.includes("-app-tools"),
    );
    expect(appPackIndex).toBeGreaterThan(-1);
    expect(corePackIndex).toBeGreaterThan(appPackIndex);
    const appPackArgs = calls[appPackIndex]?.args ?? [];
    const corePackArgs = calls[corePackIndex]?.args ?? [];
    expect(corePackArgs[corePackArgs.indexOf("-clients") + 1]).toBe(
      appPackArgs[appPackArgs.indexOf("-app-tools") + 1],
    );
    const tools = windows ? join(stage, "app", "app-tools") : join(stage, "lib", "pluxy Local", "app-tools");
    expect(existsSync(join(tools, "publisher.json"))).toBe(false);
    const index = JSON.parse(readFileSync(join(tools, "index.json"), "utf8"));
    const ids = bins.map((p) => `pluxy/${p}`).sort();
    expect(Object.keys(index.packages).sort()).toEqual(ids);
    for (const id of ids) {
      const a = index.packages[id].releases[0].artifacts[hostPlatform];
      expect(a.key_id).toBeUndefined();
      expect(existsSync(join(tools, a.url))).toBe(true);
    }
    expect(built.addOns).toEqual(ids);
  });

  onLinux(
    "builds the app with the local-build feature alone, its core, and its add-on list stamped in",
    async () => {
      const { stage, built, calls } = await planned();
      const tauri = calls.filter((c) => basename(c.cmd) === "tauri");
      expect(tauri).toHaveLength(1);
      const args = tauri[0]?.args ?? [];
      expect(args[args.indexOf("--features") + 1]).toBe("local-build");
      expect(tauri[0]?.env?.PLUXY_BUNDLED_CORE).toBe(built.manifest);
      expect(tauri[0]?.env?.PLUXY_BUNDLED_APP_TOOLS).toBe(
        join(stage, "lib", "pluxy Local", "app-tools", "index.json"),
      );
      expect(readFileSync(join(stage, "bin", "pluxy-app-local"), "utf8")).toBe("app program");
      expect(readFileSync(join(stage, "bin", "pluxy"), "utf8")).toBe("core program");
      expect(existsSync(join(stage, "lib", "pluxy Local", "core", "bundled", "index.json"))).toBe(true);
      expect(existsSync(join(stage, "work"))).toBe(false);
    },
  );

  onLinux(
    "puts start in the stage, runnable, and a record naming it and the add-ons where they will be",
    async () => {
      const { stage, outDir, built } = await planned();
      expect(readFileSync(join(stage, "start"), "utf8")).toBe(
        readFileSync(join(app, "local-start.sh"), "utf8"),
      );
      expect(lstatSync(join(stage, "start")).mode & 0o777).toBe(0o755);
      expect(JSON.parse(readFileSync(join(stage, LOCAL_RECORD), "utf8"))).toEqual({
        program: join(outDir, "bin", "pluxy-app-local"),
        identifier: "dev.pluxy.desktop.local",
        product_name: "pluxy Local",
        bundled_core: { version: "0.1.0+local.0123456789ab", packages: ["pluxy/openai"] },
        start: join(outDir, "start"),
        app_tools: {
          index: join(outDir, "lib", "pluxy Local", "app-tools", "index.json"),
          packages: built.addOns,
        },
      });
    },
  );

  onWindows(
    "builds the Windows NSIS installer and runnable folder under the normal product name",
    async () => {
      const { stage, outDir, built, calls } = await planned();
      const tauri = calls.filter((c) => c.args.some((a) => a.endsWith("tauri.js")));
      expect(tauri).toHaveLength(1);
      const args = tauri[0]?.args ?? [];
      expect(args).not.toContain("--no-bundle");
      expect(args).not.toContain("--features");
      expect(tauri[0]?.env?.PLUXY_BUNDLED_CORE).toBe(built.manifest);
      expect(tauri[0]?.env?.PLUXY_BUNDLED_APP_TOOLS).toBe(join(stage, "app", "app-tools", "index.json"));
      const setupName = "pluxy_0.1.0+local.0123456789ab_x64-setup.exe";
      expect(readFileSync(join(stage, setupName), "utf8")).toBe("nsis setup");
      expect(readFileSync(join(stage, "app", "pluxy-app.exe"), "utf8")).toBe("app program");
      expect(readFileSync(join(stage, "app", "pluxy.exe"), "utf8")).toBe("core program");
      expect(existsSync(join(stage, "app", "bundled", "index.json"))).toBe(true);
      expect(existsSync(join(stage, "work"))).toBe(false);
      expect(JSON.parse(readFileSync(join(stage, LOCAL_RECORD), "utf8"))).toEqual({
        program: join(outDir, "app", "pluxy-app.exe"),
        setup: join(outDir, setupName),
        identifier: "dev.pluxy.desktop",
        product_name: "pluxy",
        signed: false,
        bundled_core: { version: "0.1.0+local.0123456789ab", packages: ["pluxy/openai"] },
        app_tools: {
          index: join(outDir, "app", "app-tools", "index.json"),
          packages: built.addOns,
        },
      });
    },
  );

  const plannedOnMac = (targetDir?: string, altered?: Altered, calls?: Call[]) =>
    planned(mac, targetDir, altered, calls);

  describe("on macOS", () => {
    for (const [arch, platform, cpu, suffix] of [
      ["arm64", "darwin/arm64", "arm64", "aarch64"],
      ["x64", "darwin/amd64", "x86_64", "x64"],
    ] as const) {
      test(`packs add-ons and checks the app and core for ${cpu} in both the bundle and disk image`, async () => {
        const { stage, built, calls } = await planned({ os: "macos", arch });
        const appPack = calls.find((c) => c.cmd === "go" && c.args.includes("-app-tools"));
        const corePack = calls.find((c) => c.cmd === "go" && c.args.includes("-clients"));
        expect(appPack?.args[appPack.args.indexOf("-platforms") + 1]).toBe(platform);
        expect(corePack?.args[corePack.args.indexOf("-platforms") + 1]).toBe(platform);
        expect(built.addOns.length).toBeGreaterThan(0);
        expect(built.addOns).not.toContain("pluxy/wsl");
        expect(built.dmg).toEndWith(`_${suffix}.dmg`);
        const mount = join(stage, "work", "disk-image");
        expect(calls.filter((c) => c.cmd === "lipo").map((c) => c.args)).toEqual(
          [stage, mount].flatMap((dir) => [
            [macProgram(dir), "-verify_arch", cpu],
            [macProgram(dir, "pluxy"), "-verify_arch", cpu],
          ]),
        );
      });
    }

    test("rejects an Intel core in an arm64 bundle even when the manifest matches", async () => {
      const calls: Call[] = [];
      await expect(plannedOnMac(undefined, "Intel core", calls)).rejects.toThrow(
        "could not verify pluxy for arm64 in the app bundle",
      );
      expect(calls.some((c) => c.cmd === "hdiutil")).toBe(false);
    });

    test("detaches and rejects an arm64 disk image containing an Intel-only app", async () => {
      const calls: Call[] = [];
      await expect(plannedOnMac(undefined, "Intel app on disk image", calls)).rejects.toThrow(
        "could not verify pluxy-app for arm64 in the disk image",
      );
      expect(calls.filter((c) => c.cmd === "hdiutil").map((c) => c.args[0])).toEqual([
        "create",
        "attach",
        "detach",
      ]);
    });

    test("signs the core ad hoc before recording it, has Tauri build the app unsigned, then seals the app without touching the core", async () => {
      const { stage, built, calls } = await plannedOnMac();
      const tauri = calls.filter(
        (c) => basename(c.cmd) === "tauri" || c.args.some((a) => a.endsWith("tauri.js")),
      );
      expect(tauri).toHaveLength(1);
      const args = tauri[0]?.args ?? [];
      expect(args).not.toContain("--no-bundle");
      expect(args).not.toContain("--features");
      expect(args).not.toContain("--debug");
      expect(args).toContain("--no-sign");
      const config = tauri[0]?.config as {
        identifier?: string;
        productName?: string;
        bundle: {
          targets: string[];
          macOS?: unknown;
          externalBin: string[];
          resources: Record<string, string>;
        };
      };
      expect(config.identifier).toBeUndefined();
      expect(config.productName).toBeUndefined();
      expect(config.bundle.targets).toEqual(["app"]);
      expect(config.bundle.macOS).toBeUndefined();
      expect(config.bundle.externalBin.map((p) => basename(p))).toEqual(["pluxy"]);
      expect(Object.values(config.bundle.resources).sort()).toEqual(["app-tools", "core/bundled"]);
      const appTools = Object.entries(config.bundle.resources).find(
        ([, to]) => to === "app-tools",
      )?.[0] as string;
      expect(tauri[0]?.env?.PLUXY_BUNDLED_APP_TOOLS).toBe(join(appTools, "index.json"));
      expect(tauri[0]?.env?.PLUXY_BUNDLED_CORE).toBe(built.manifest);
      const signing = calls.filter((c) => c.cmd === "codesign");
      const goBuild = calls.find((c) => c.cmd === "go" && c.args[0] === "build") as Call;
      const recording = calls.find((c) => basename(c.cmd) === bundleTool) as Call;
      expect(signing.map((c) => c.args)).toEqual([
        ["--force", "--sign", "-", goBuild.args[goBuild.args.indexOf("-o") + 1]],
        ["--force", "--sign", "-", join(stage, "pluxy.app")],
      ]);
      expect(calls.indexOf(signing[0] as Call)).toBeGreaterThan(calls.indexOf(goBuild));
      expect(calls.indexOf(signing[0] as Call)).toBeLessThan(calls.indexOf(recording));
      expect(calls.indexOf(signing[1] as Call)).toBeGreaterThan(calls.indexOf(tauri[0] as Call));
      expect(readFileSync(macProgram(stage), "utf8")).toBe("app program sealed");
      expect(readFileSync(join(stage, "pluxy.app", "Contents", "MacOS", "pluxy"), "utf8")).toBe(
        "core program signed",
      );
      expect(existsSync(join(stage, "pluxy.app", "Contents", "_CodeSignature", "CodeResources"))).toBe(true);
      expect(existsSync(join(stage, "work"))).toBe(false);
    });

    test("makes the disk image from the sealed bundle, beside a link to Applications", async () => {
      const { stage, calls, images } = await plannedOnMac();
      const dmg = join(stage, "pluxy_0.1.0+local.0123456789ab_aarch64.dmg");
      expect(readFileSync(dmg, "utf8")).toBe("disk image");
      const create = calls.find((c) => c.cmd === "hdiutil" && c.args[0] === "create");
      expect(create?.args.slice(1)).toEqual([
        "-volname",
        "pluxy",
        "-srcfolder",
        expect.any(String),
        "-fs",
        "HFS+",
        "-format",
        "UDZO",
        dmg,
      ]);
      expect(calls.indexOf(create as Call)).toBeGreaterThan(calls.findLastIndex((c) => c.cmd === "codesign"));
      const image = images.get(dmg) as string;
      expect(readdirSync(image).sort()).toEqual(["Applications", "pluxy.app"]);
      expect(readlinkSync(join(image, "Applications"))).toBe(
        windows ? join(stage, "..", "Applications") : "/Applications",
      );
      expect(readFileSync(join(image, "pluxy.app", "Contents", "MacOS", "pluxy-app"), "utf8")).toBe(
        "app program sealed",
      );
      expect(
        readFileSync(join(image, "pluxy.app", "Contents", "_CodeSignature", "CodeResources"), "utf8"),
      ).toBe("resources sealed");
    });

    test("checks the disk image's core on a read-only mount, then detaches it", async () => {
      const { calls } = await plannedOnMac();
      const attach = calls.findIndex((c) => c.cmd === "hdiutil" && c.args[0] === "attach");
      const detach = calls.findIndex((c) => c.cmd === "hdiutil" && c.args[0] === "detach");
      const args = calls[attach]?.args ?? [];
      expect(args).toContain("-readonly");
      expect(args).toContain("-nobrowse");
      expect(args.at(-1)).toMatch(/pluxy_0\.1\.0\+local\.0123456789ab_aarch64\.dmg$/);
      expect(detach).toBeGreaterThan(attach);
      expect(calls[detach]?.args[1]).toBe(args[args.indexOf("-mountpoint") + 1]);
    });

    for (const altered of ["bundle", "disk image"] as const) {
      test(`refuses to finish when the core in the ${altered} is not the one the app records`, async () => {
        const calls: Call[] = [];
        await expect(plannedOnMac(undefined, altered, calls)).rejects.toThrow(
          `the ${altered === "bundle" ? "app bundle" : "disk image"} holds a core other than the one recorded in the app (${coreProgram} is 27 bytes, not 19)`,
        );
        const hdiutil = calls.filter((c) => c.cmd === "hdiutil").map((c) => c.args[0]);
        expect(hdiutil).toEqual(altered === "bundle" ? [] : ["create", "attach", "detach"]);
      });
    }

    test("clears the copies the build leaves beside the app, and the bundles of an earlier build", async () => {
      const root = tempDir();
      const stale = join(root, "target", "release", "bundle", "dmg");
      mkdirSync(stale, { recursive: true });
      writeFileSync(join(stale, "pluxy_0.1.0+local.ffffffffffff_aarch64.dmg"), "an earlier build");
      const { stage } = await plannedOnMac(join(root, "target"));
      expect(existsSync(join(root, "target", "release", "pluxy"))).toBe(false);
      expect(readdirSync(stage).filter((n) => n.endsWith(".dmg"))).toEqual([
        "pluxy_0.1.0+local.0123456789ab_aarch64.dmg",
      ]);
    });

    test("writes a record naming the bundle, its disk image and its add-ons where they will be", async () => {
      const { stage, outDir, built } = await plannedOnMac();
      expect(JSON.parse(readFileSync(join(stage, LOCAL_RECORD), "utf8"))).toEqual({
        program: macProgram(outDir),
        bundle: join(outDir, "pluxy.app"),
        dmg: join(outDir, "pluxy_0.1.0+local.0123456789ab_aarch64.dmg"),
        identifier: "dev.pluxy.desktop",
        product_name: "pluxy",
        signed: "ad-hoc",
        bundled_core: { version: "0.1.0+local.0123456789ab", packages: ["pluxy/openai"] },
        app_tools: {
          index: join(outDir, "pluxy.app", "Contents", "Resources", "app-tools", "index.json"),
          packages: built.addOns,
        },
      });
    });
  });
});

describe("localVersion", () => {
  test("is the core version the app names with 12 random hex digits as build metadata, new on each call", () => {
    const core: string = JSON.parse(readFileSync(join(app, "core-release.json"), "utf8")).version;
    const form = new RegExp(`^${core.replaceAll(".", "\\.")}\\+local\\.[0-9a-f]{12}$`);
    const a = localVersion();
    const b = localVersion();
    expect(a).toMatch(form);
    expect(b).toMatch(form);
    expect(a).not.toBe(b);
  });
});

describe("copyAppTools", () => {
  function packed(): { dir: string; archives: Record<string, Buffer> } {
    const dir = tempDir();
    mkdirSync(join(dir, "app-tools"));
    const archives: Record<string, Buffer> = {};
    const packages: Record<string, unknown> = {};
    for (const [id, extra] of [
      ["pluxy/claude-code", { title: "Claude Code", kind: "client", tier: "pick" }],
      ["pluxy/agent-usage", { tier: "verified" }],
    ] as const) {
      const url = `${id.replace("/", "-")}-0.1.0-linux-amd64.tar.gz`;
      const bytes = randomBytes(4096);
      archives[url] = bytes;
      writeFileSync(join(dir, "app-tools", url), bytes);
      const sha256 = createHash("sha256").update(bytes).digest("hex");
      packages[id] = {
        ...extra,
        releases: [{ version: "0.1.0", artifacts: { "linux/amd64": { url, sha256, size: bytes.length } } }],
      };
    }
    writeFileSync(join(dir, "app-tools", "index.json"), JSON.stringify({ registry_version: 0, packages }));
    return { dir, archives };
  }

  test("copies each archive and the index byte for byte, adding nothing", () => {
    const { dir, archives } = packed();
    const dest = join(tempDir(), "app-tools");
    const r = copyAppTools(dir, dest);
    expect(r.packages).toEqual(["pluxy/agent-usage", "pluxy/claude-code"]);
    expect(
      readFileSync(join(dest, "index.json")).equals(readFileSync(join(dir, "app-tools", "index.json"))),
    ).toBe(true);
    for (const [url, bytes] of Object.entries(archives)) {
      expect(readFileSync(join(dest, url)).equals(bytes)).toBe(true);
    }
    expect(readdirSync(dest).sort()).toEqual([...Object.keys(archives), "index.json"].sort());
  });

  test("refuses an archive whose bytes are not the ones the index lists", () => {
    const { dir, archives } = packed();
    const url = Object.keys(archives)[0] as string;
    const bytes = Buffer.from(archives[url] as Buffer);
    bytes[100] = (bytes[100] as number) ^ 1;
    writeFileSync(join(dir, "app-tools", url), bytes);
    expect(() => copyAppTools(dir, join(tempDir(), "app-tools"))).toThrow(
      `${url}: its size or SHA-256 differs from the index pluxy-pack wrote`,
    );
  });

  test("refuses an archive named outside the index's folder", () => {
    const { dir } = packed();
    const path = join(dir, "app-tools", "index.json");
    const index = JSON.parse(readFileSync(path, "utf8"));
    index.packages["pluxy/agent-usage"].releases[0].artifacts["linux/amd64"].url = "../elsewhere.tar.gz";
    writeFileSync(path, JSON.stringify(index));
    expect(() => copyAppTools(dir, join(tempDir(), "app-tools"))).toThrow(
      "pluxy/agent-usage 0.1.0: its archive is not named as a file beside the index",
    );
  });
});
