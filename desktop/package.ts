import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, randomBytes, randomUUID } from "node:crypto";
import {
  chmodSync,
  copyFileSync,
  cpSync,
  existsSync,
  lstatSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  readlinkSync,
  realpathSync,
  renameSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { arch, homedir } from "node:os";
import { basename, dirname, isAbsolute, join, relative, resolve, sep } from "node:path";
import {
  appImageHeader,
  type Pin,
  pinnedBytes,
  RUNTIME,
  RUNTIME_AARCH64,
  runtimeBytes,
} from "./native/appimage";
import { release as coreRelease } from "./native/core-steps";
import { signUpdate, updaterKey } from "./native/minisign";
import { uninstallerCopyHooks } from "./native/nsis-hooks";
import { setArchive } from "./native/set-archive";

const app = import.meta.dir;
const tauriDir = join(app, "src-tauri");
const targetDir = resolve(tauriDir, process.env.CARGO_TARGET_DIR || "target");
const tauri = join(app, "node_modules", ".bin", "tauri");
const tauriCommand: string[] =
  process.platform === "linux"
    ? [tauri]
    : [process.execPath, join(app, "node_modules", "@tauri-apps", "cli", "tauri.js")];
const baseConfig = JSON.parse(readFileSync(join(tauriDir, "tauri.conf.json"), "utf8")) as {
  version: string;
  identifier: string;
  productName: string;
};
const version = baseConfig.version;
const APP_IDENTITY = {
  identifier: baseConfig.identifier,
  productName: baseConfig.productName,
  mainBinaryName: "pluxy-app",
};

function run(cmd: string, args: string[], cwd: string, env?: Record<string, string>) {
  const r = spawnSync(cmd, args, { cwd, env: env ?? process.env, stdio: ["ignore", "inherit", "inherit"] });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")} exited with ${r.status}`);
}

type Runner = (
  cmd: string,
  args: string[],
  cwd: string,
  env?: Record<string, string>,
) => void | Promise<void>;

const UPDATE_VERSION = "0.2.0";
const CORE_VERSION: string = JSON.parse(readFileSync(join(app, "core-release.json"), "utf8")).version;
const UPDATE_CORE_VERSION = "0.2.0";
const repoDir = resolve(app, "..");
const coreProgram = process.platform === "win32" ? "pluxy.exe" : "pluxy";

interface BundledCore {
  version: string;
  manifest: string;
  dir: string;
  packages: string[];
}

async function bundledCores(work: string): Promise<Record<string, BundledCore>> {
  const prepared = join(work, "core-prepared");
  run("go", ["run", "./tests/e2e/panelcore", "-probe", "-prepare", prepared], repoDir);
  return await signedCores(work, [CORE_VERSION, UPDATE_CORE_VERSION], "test-package", (bundled, v) => {
    cpSync(join(prepared, "bundled"), bundled, { recursive: true });
    writeFileSync(join(bundled, "test-core-version.txt"), `${v}\n`);
  });
}

async function signedCores(
  work: string,
  versions: string[],
  label: string,
  fill: (bundled: string, version: string) => void,
  exec: Runner = run,
  built: (program: string) => void | Promise<void> = () => {},
): Promise<Record<string, BundledCore>> {
  const releases = join(work, "core-releases");
  mkdirSync(releases);
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const keyId = `${label}-${randomUUID()}`;
  const entries = [];
  for (const v of versions) {
    const folder = join(releases, `core-${v}`);
    mkdirSync(folder);
    fill(join(folder, "bundled"), v);
    const bundledIndex = createHash("sha256")
      .update(readFileSync(join(folder, "bundled", "index.json")))
      .digest("hex");
    await exec(
      "go",
      [
        "build",
        "-trimpath",
        "-buildvcs=false",
        "-ldflags",
        `-X github.com/stdotwork/pluxy/internal/buildinfo.Version=${v} -X github.com/stdotwork/pluxy/internal/buildinfo.BundledIndex=${bundledIndex}`,
        "-o",
        join(folder, coreProgram),
        "./cmd/pluxy",
      ],
      repoDir,
      { ...(process.env as Record<string, string>), CGO_ENABLED: "0" },
    );
    await built(join(folder, coreProgram));
    entries.push(coreRelease(releases, v, folder, privateKey, keyId));
  }
  const index = join(releases, "index.json");
  writeFileSync(index, JSON.stringify({ format: 1, releases: entries }, null, 2));
  const jwk = publicKey.export({ format: "jwk" });
  const pub = Buffer.from(jwk.x ?? "", "base64url").toString("hex");
  await exec("cargo", ["build", "--locked", "--example", "bundle-core"], tauriDir);
  const exe = process.platform === "win32" ? ".exe" : "";
  const tool = join(targetDir, "debug", "examples", `bundle-core${exe}`);
  const cores: Record<string, BundledCore> = {};
  for (const v of versions) {
    const out = join(work, `bundled-${v}`);
    mkdirSync(out);
    await exec(tool, [index, v, keyId, pub, out], app);
    const dir = join(out, "core");
    const listed = JSON.parse(readFileSync(join(dir, "bundled", "index.json"), "utf8")).packages ?? {};
    cores[v] = {
      version: v,
      manifest: join(out, "bundled-core.json"),
      dir,
      packages: Object.keys(listed).sort(),
    };
  }
  return cores;
}

function hostTriple(): string {
  const r = spawnSync("rustc", ["-vV"], { encoding: "utf8" });
  const triple = /^host: (\S+)$/m.exec(r.stdout ?? "")?.[1];
  if (r.status !== 0 || !triple) throw new Error(`rustc -vV says no host triple: ${r.stdout}${r.stderr}`);
  return triple;
}

function bundledConfig(
  core: BundledCore,
  work: string,
  triple: string,
  appToolsDir?: string,
  platform = process.platform,
) {
  const windows = platform === "win32";
  const bin = join(work, `sidecar-${core.version}`);
  mkdirSync(bin, { recursive: true });
  copyFileSync(join(core.dir, coreProgram), join(bin, `pluxy-${triple}${windows ? ".exe" : ""}`));
  return {
    externalBin: [join(bin, "pluxy")],
    resources: {
      [join(core.dir, "bundled")]: windows ? "bundled" : "core/bundled",
      ...(appToolsDir ? { [appToolsDir]: "app-tools" } : {}),
    },
  };
}

function testAppTools(
  work: string,
  v: string,
  platform: string,
): { dir: string; index: string; packages: string[] } {
  const dir = join(work, `app-tools-${v}`);
  mkdirSync(dir, { recursive: true });
  const platformDir = platform.replace("/", "-");
  const url = `pluxy-test-tool-${v}-${platformDir}.tar.gz`;
  const bytes = Buffer.from(`test-app-tool-${v}-${platform}\n`);
  writeFileSync(join(dir, url), bytes);
  const sha256 = createHash("sha256").update(bytes).digest("hex");
  const index = join(dir, "index.json");
  writeFileSync(
    index,
    JSON.stringify(
      {
        registry_version: 0,
        packages: {
          "pluxy/test-tool": {
            releases: [{ version: v, artifacts: { [platform]: { url, sha256, size: bytes.length } } }],
          },
        },
      },
      null,
      2,
    ),
  );
  return { dir, index, packages: ["pluxy/test-tool"] };
}

function removeSidecarCopy() {
  rmSync(join(targetDir, "debug", coreProgram), { force: true });
}

const BUNDLER_TOOLS: (Pin & { file: string })[] = [
  {
    file: "AppRun-x86_64",
    cache: "tauri-apprun-old-AppRun-x86_64",
    url: "https://github.com/tauri-apps/binary-releases/releases/download/apprun-old/AppRun-x86_64",
    sha256: "f30140a43a0a59e46db21bdefdf749b9e9f2c6946e92afabbacf98b8ae73fb4f",
  },
  {
    file: "linuxdeploy-07333c6-x86_64.AppImage",
    cache: "tauri-linuxdeploy-07333c6-x86_64.AppImage",
    url: "https://github.com/tauri-apps/binary-releases/releases/download/linuxdeploy-07333c6/linuxdeploy-x86_64.AppImage",
    sha256: "36a2d7e274d12e1050d0e9ecfe11d339ed54720b2bec464c286d53f8b07f5c62",
  },
  {
    file: "linuxdeploy-plugin-appimage.AppImage",
    cache: "linuxdeploy-plugin-appimage-1-alpha-20250213-1-x86_64.AppImage",
    url: "https://github.com/linuxdeploy/linuxdeploy-plugin-appimage/releases/download/1-alpha-20250213-1/linuxdeploy-plugin-appimage-x86_64.AppImage",
    sha256: "992d502a248e14ab185448ddf6f6e7d25558cb84d4623c354c3af350c25fccb3",
  },
];
const BUNDLER_TOOLS_AARCH64: (Pin & { file: string })[] = [
  {
    file: "AppRun-aarch64",
    cache: "tauri-apprun-old-AppRun-aarch64",
    url: "https://github.com/tauri-apps/binary-releases/releases/download/apprun-old/AppRun-aarch64",
    sha256: "072f17c0895a85c490282fe5395c5007e5fc75da727e553b3b8fb680feb11578",
  },
  {
    file: "linuxdeploy-07333c6-aarch64.AppImage",
    cache: "tauri-linuxdeploy-07333c6-aarch64.AppImage",
    url: "https://github.com/tauri-apps/binary-releases/releases/download/linuxdeploy-07333c6/linuxdeploy-aarch64.AppImage",
    sha256: "556ab80baa98e600aa80f0dcedfb70bca0e1ce7e9f147fb345be3fcc3e91b2b1",
  },
  {
    file: "linuxdeploy-plugin-appimage.AppImage",
    cache: "linuxdeploy-plugin-appimage-1-alpha-20250213-1-aarch64.AppImage",
    url: "https://github.com/linuxdeploy/linuxdeploy-plugin-appimage/releases/download/1-alpha-20250213-1/linuxdeploy-plugin-appimage-aarch64.AppImage",
    sha256: "83c292149274965a865dcd44c135cfca8ba28c6b7de3eb628d4b8b5f248af17c",
  },
];
const BUNDLER_SCRIPTS = ["linuxdeploy-plugin-gtk.sh", "linuxdeploy-plugin-gstreamer.sh"];

const NSIS_TOOLS: { zip: Pin; plugin: Pin } = {
  zip: {
    cache: "tauri-nsis-3.13.zip",
    url: "https://github.com/tauri-apps/binary-releases/releases/download/nsis-3.13/nsis-3.13.zip",
    sha256: "ba63dffc4410ee89193e1cb5a41989991bd77c61068da17e3156d136b7b0b3d8",
  },
  plugin: {
    cache: "nsis_tauri_utils-v0.5.3.dll",
    url: "https://github.com/tauri-apps/nsis-tauri-utils/releases/download/nsis_tauri_utils-v0.5.3/nsis_tauri_utils.dll",
    sha256: "5ba143b5db4a87d32d6e7802e033330aae56cbceabe0d1e3ba41948385ad4709",
  },
};

const windowsTar = () => join(process.env.SystemRoot ?? "C:\\Windows", "System32", "tar.exe");

async function placeNsisTools(work: string) {
  const tools = join(resolve(tauriDir, process.env.CARGO_TARGET_DIR || "target"), ".tauri");
  const nsis = join(tools, "NSIS");
  rmSync(nsis, { recursive: true, force: true });
  rmSync(join(tools, "nsis-3.13"), { recursive: true, force: true });
  mkdirSync(tools, { recursive: true });
  const zip = join(work, "nsis-3.13.zip");
  writeFileSync(zip, await pinnedBytes(NSIS_TOOLS.zip));
  run(windowsTar(), ["-xf", zip, "-C", tools], app);
  renameSync(join(tools, "nsis-3.13"), nsis);
  const plugins = join(nsis, "Plugins", "x86-unicode", "additional");
  mkdirSync(plugins, { recursive: true });
  writeFileSync(join(plugins, "nsis_tauri_utils.dll"), await pinnedBytes(NSIS_TOOLS.plugin));
}

function isolatedEnv(work: string, runtime: string, callerCargo: string): Record<string, string> {
  const closed = "http://127.0.0.1:9";
  const env: Record<string, string> = {
    PATH: process.env.PATH ?? "/usr/bin:/bin",
    LANG: "C.UTF-8",
    HOME: join(work, "home"),
    XDG_CACHE_HOME: join(work, "cache"),
    XDG_CONFIG_HOME: join(work, "config"),
    XDG_DATA_HOME: join(work, "data"),
    TMPDIR: join(work, "tmp"),
    CARGO_HOME: join(work, "cargo"),
    RUSTUP_HOME: process.env.RUSTUP_HOME || join(homedir(), ".rustup"),
    CARGO_TARGET_DIR: targetDir,
    CARGO_NET_OFFLINE: "true",
    LDAI_RUNTIME_FILE: runtime,
    NO_PROXY: "",
    no_proxy: "",
  };
  for (const name of ["http_proxy", "https_proxy", "all_proxy"]) {
    env[name] = closed;
    env[name.toUpperCase()] = closed;
  }
  for (const name of ["CARGO_BUILD_JOBS", "RUSTUP_TOOLCHAIN", "PKG_CONFIG_PATH"]) {
    const value = process.env[name];
    if (value) env[name] = value;
  }
  for (const dir of ["home", "cache", "config", "data", "tmp", "cargo"]) {
    mkdirSync(join(work, dir), { recursive: true, mode: 0o700 });
  }
  for (const cache of ["registry", "git"]) {
    if (existsSync(join(callerCargo, cache)))
      symlinkSync(join(callerCargo, cache), join(work, "cargo", cache));
  }
  return env;
}

async function testPackage(outDir: string) {
  if (process.platform === "win32" || process.platform === "darwin") return bundleTestPackage(outDir);
  if (process.platform !== "linux" || process.arch !== "x64") {
    throw new Error(
      `the test package is an x86_64 Linux AppImage, a Windows folder bundle and setup program or a macOS app bundle; this is ${process.platform} ${process.arch}`,
    );
  }
  mkdirSync(outDir, { recursive: true });
  const work = mkdtempSync(join(outDir, "config-"));
  try {
    const runtime = join(work, "runtime-x86_64");
    writeFileSync(runtime, await runtimeBytes(), { mode: 0o600 });
    const callerCargo = resolve(tauriDir, process.env.CARGO_HOME || join(homedir(), ".cargo"));
    run("cargo", ["fetch", "--locked"], tauriDir, { ...process.env, CARGO_HOME: callerCargo } as Record<
      string,
      string
    >);
    const env = isolatedEnv(work, runtime, callerCargo);
    const tools = join(env.XDG_CACHE_HOME as string, "tauri");
    mkdirSync(tools, { mode: 0o700 });
    for (const tool of BUNDLER_TOOLS) {
      writeFileSync(join(tools, tool.file), await pinnedBytes(tool), { mode: 0o700 });
    }
    const key = updaterKey();
    const cores = await bundledCores(work);
    const triple = hostTriple();
    const build = (v: string, core: BundledCore, bundle = true): string => {
      const toolsDir = testAppTools(work, v, "linux/amd64");
      const overlay = join(work, `tauri.test.${v}.conf.json`);
      writeFileSync(
        overlay,
        JSON.stringify({
          version: v,
          identifier: "dev.pluxy.desktop.test",
          productName: "pluxy Test",
          mainBinaryName: "pluxy-app-test",
          bundle: { active: true, targets: ["appimage"], ...bundledConfig(core, work, triple, toolsDir.dir) },
          plugins: { updater: { pubkey: key.pubkey } },
        }),
      );
      run(
        tauri,
        [
          "build",
          "--ci",
          "--debug",
          "--features",
          "native-test,artifact-test-trust",
          "--config",
          overlay,
          ...(bundle ? [] : ["--no-bundle"]),
        ],
        app,
        { ...env, PLUXY_BUNDLED_CORE: core.manifest, PLUXY_BUNDLED_APP_TOOLS: toolsDir.index },
      );
      removeSidecarCopy();
      if (!bundle) return join(targetDir, "debug", "pluxy-app-test");
      const expected = [...BUNDLER_TOOLS.map((t) => t.file), ...BUNDLER_SCRIPTS].sort();
      const found = readdirSync(tools).sort();
      if (JSON.stringify(found) !== JSON.stringify(expected)) {
        throw new Error(
          `the bundler's tools folder holds ${found.join(", ")}, not only ${expected.join(", ")}`,
        );
      }
      const built = join(targetDir, "debug", "bundle", "appimage", `pluxy Test_${v}_amd64.AppImage`);
      const header = appImageHeader(built);
      if (!header.elf || header.type !== 2) {
        throw new Error(`${built} is not a type-2 AppImage (first bytes ${header.hex})`);
      }
      const appimage = join(outDir, `pluxy-test_${v}_amd64.AppImage`);
      copyFileSync(built, appimage);
      console.log(`test package: ${appimage} (type-2 AppImage, first bytes ${header.hex})`);
      return appimage;
    };
    const core = cores[CORE_VERSION] as BundledCore;
    const updateCore = cores[UPDATE_CORE_VERSION] as BundledCore;
    const binary = join(outDir, "pluxy-app-test");
    copyFileSync(build(version, core, false), binary);
    const appimage = build(version, core);
    const update = build(UPDATE_VERSION, updateCore);
    const signature = signUpdate(key, readFileSync(update), basename(update), UPDATE_VERSION);
    writeFileSync(
      join(outDir, "test-package.json"),
      JSON.stringify({
        appimage,
        updater_pubkey: key.pubkey,
        binary,
        bundled_core: { version: core.version, packages: core.packages },
        update: {
          appimage: update,
          version: UPDATE_VERSION,
          signature,
          bundled_core: { version: updateCore.version, packages: updateCore.packages },
        },
      }),
    );
    console.log(
      `test package: bundler tools pinned: ${BUNDLER_TOOLS.map((t) => `${t.file} ${t.sha256.slice(0, 12)}`).join(", ")}; runtime from LDAI_RUNTIME_FILE; downloads blocked`,
    );
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}

function bundleTarget(): string {
  if (process.platform === "win32" && arch() === "x64") return "windows-x86_64-set";
  if (process.platform === "darwin" && arch() === "arm64") return "darwin-aarch64-app";
  if (process.platform === "darwin" && arch() === "x64") return "darwin-x86_64-app";
  throw new Error(`no test package for ${process.platform} ${arch()}`);
}

async function bundleTestPackage(outDir: string) {
  const windows = process.platform === "win32";
  const target = bundleTarget();
  mkdirSync(outDir, { recursive: true });
  const work = mkdtempSync(join(outDir, "config-"));
  try {
    const callerCargo = resolve(tauriDir, process.env.CARGO_HOME || join(homedir(), ".cargo"));
    run("cargo", ["fetch", "--locked"], tauriDir, { ...process.env, CARGO_HOME: callerCargo } as Record<
      string,
      string
    >);
    const closed = "http://127.0.0.1:9";
    const env: Record<string, string> = {
      ...(process.env as Record<string, string>),
      CARGO_HOME: callerCargo,
      CARGO_TARGET_DIR: targetDir,
      CARGO_NET_OFFLINE: "true",
      NO_PROXY: "",
      no_proxy: "",
    };
    for (const name of ["http_proxy", "https_proxy", "all_proxy"]) {
      env[name] = closed;
      env[name.toUpperCase()] = closed;
    }
    const key = updaterKey();
    const name = "pluxy Test";
    const exe = windows ? "pluxy-app-test.exe" : "pluxy-app-test";
    const cores = await bundledCores(work);
    const triple = hostTriple();
    if (windows) await placeNsisTools(work);
    const platform = windows ? "windows/amd64" : arch() === "arm64" ? "darwin/arm64" : "darwin/amd64";
    const build = (
      v: string,
      core: BundledCore,
      folder: string,
      installer = false,
      exportUninstaller?: string,
    ): string => {
      const toolsDir = testAppTools(work, v, platform);
      const overlay = join(work, `tauri.test.${v}.conf.json`);
      let installerHooks: string | undefined;
      if (exportUninstaller) {
        installerHooks = join(work, `hooks.${v}.nsh`);
        writeFileSync(
          installerHooks,
          uninstallerCopyHooks(join(tauriDir, "nsis", "hooks.nsh"), exportUninstaller),
        );
      }
      writeFileSync(
        overlay,
        JSON.stringify({
          version: v,
          identifier: "dev.pluxy.desktop.test",
          productName: name,
          mainBinaryName: "pluxy-app-test",
          bundle: windows
            ? installer
              ? {
                  active: true,
                  useLocalToolsDir: true,
                  ...(installerHooks ? { windows: { nsis: { installerHooks } } } : {}),
                  ...bundledConfig(core, work, triple, toolsDir.dir),
                }
              : { active: false }
            : {
                active: true,
                targets: installer ? ["app", "dmg"] : ["app"],
                ...bundledConfig(core, work, triple, toolsDir.dir),
              },
          plugins: { updater: { pubkey: key.pubkey } },
        }),
      );
      run(
        tauriCommand[0] as string,
        [
          ...tauriCommand.slice(1),
          "build",
          "--ci",
          "--debug",
          "--features",
          "native-test,artifact-test-trust",
          "--config",
          overlay,
          ...(windows && !installer ? ["--no-bundle"] : []),
        ],
        app,
        {
          ...env,
          PLUXY_BUNDLED_CORE: core.manifest,
          PLUXY_BUNDLED_APP_TOOLS: toolsDir.index,
        },
      );
      removeSidecarCopy();
      mkdirSync(folder, { recursive: true });
      if (windows) {
        if (installer) {
          rmSync(join(targetDir, "debug", "bundled"), { recursive: true, force: true });
          rmSync(join(targetDir, "debug", "app-tools"), { recursive: true, force: true });
        }
        const bundle = join(folder, name);
        mkdirSync(bundle);
        copyFileSync(join(targetDir, "debug", exe), join(bundle, exe));
        copyFileSync(join(core.dir, coreProgram), join(bundle, coreProgram));
        cpSync(join(core.dir, "bundled"), join(bundle, "bundled"), { recursive: true });
        cpSync(toolsDir.dir, join(bundle, "app-tools"), { recursive: true });
        if (exportUninstaller) {
          if (!existsSync(exportUninstaller)) {
            throw new Error(`NSIS build did not export uninstall.exe to ${exportUninstaller}`);
          }
          copyFileSync(exportUninstaller, join(bundle, "uninstall.exe"));
        }
        return bundle;
      }
      const bundle = join(folder, `${name}.app`);
      run(
        "ditto",
        [
          "--norsrc",
          "--noextattr",
          "--noqtn",
          join(targetDir, "debug", "bundle", "macos", `${name}.app`),
          bundle,
        ],
        app,
      );
      return bundle;
    };
    const core = cores[CORE_VERSION] as BundledCore;
    const updateCore = cores[UPDATE_CORE_VERSION] as BundledCore;
    const bundle = build(version, core, outDir, true);
    let dmg: string | undefined;
    if (!windows) {
      const built = join(
        targetDir,
        "debug",
        "bundle",
        "dmg",
        `${name}_${version}_${arch() === "arm64" ? "aarch64" : "x64"}.dmg`,
      );
      dmg = join(outDir, `pluxy-test_${version}_${arch()}.dmg`);
      copyFileSync(built, dmg);
    }
    let setup: string | undefined;
    if (windows) {
      const built = join(targetDir, "debug", "bundle", "nsis", `${name}_${version}_x64-setup.exe`);
      setup = join(outDir, `pluxy-test_${version}_x64-setup.exe`);
      copyFileSync(built, setup);
    }
    const updateUninstaller = windows ? join(work, `uninstall-${UPDATE_VERSION}.exe`) : undefined;
    const updateBundle = build(
      UPDATE_VERSION,
      updateCore,
      join(outDir, "update"),
      windows,
      updateUninstaller,
    );
    const program = windows ? join(bundle, exe) : join(bundle, "Contents", "MacOS", exe);
    const binary = windows ? program : join(outDir, exe);
    if (!windows) copyFileSync(program, binary);
    let payload: string;
    if (windows) {
      payload = join(outDir, `pluxy-test_${UPDATE_VERSION}_x64.set.tar.gz`);
      writeFileSync(payload, setArchive(updateBundle, exe));
    } else {
      payload = join(outDir, `pluxy-test_${UPDATE_VERSION}_${arch()}.app.tar.gz`);
      run("tar", ["--no-mac-metadata", "-czf", payload, "-C", join(outDir, "update"), `${name}.app`], app, {
        ...(process.env as Record<string, string>),
        COPYFILE_DISABLE: "1",
      });
    }
    const signature = signUpdate(key, readFileSync(payload), basename(payload), UPDATE_VERSION);
    writeFileSync(
      join(outDir, "test-package.json"),
      JSON.stringify({
        bundle,
        program,
        binary,
        updater_pubkey: key.pubkey,
        bundled_core: { version: core.version, packages: core.packages },
        update: {
          bundle: updateBundle,
          payload,
          target,
          version: UPDATE_VERSION,
          signature,
          bundled_core: { version: updateCore.version, packages: updateCore.packages },
        },
        ...(dmg ? { dmg } : {}),
        ...(setup ? { setup } : {}),
      }),
    );
    const pinned = Object.values(NSIS_TOOLS).map((t) => `${t.cache} ${t.sha256.slice(0, 12)}`);
    console.log(
      `test package: ${bundle} (${windows ? "folder bundle" : "app bundle"}); update ${payload} for ${target}`,
    );
    if (dmg) console.log(`test package: disk image ${dmg}`);
    if (setup) console.log(`test package: setup ${setup}; NSIS tools pinned: ${pinned.join(", ")}`);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}

const LOCAL = {
  identifier: "dev.pluxy.desktop.local",
  productName: "pluxy Local",
  mainBinaryName: "pluxy-app-local",
};
const LOCAL_NAME = "pluxy (local build)";
export const LOCAL_RECORD = "local-build.json";

export type LocalTarget =
  { os: "linux"; arch: "arm64" | "x64" } | { os: "windows" } | { os: "macos"; arch: "arm64" | "x64" };

export function localTarget(platform: string = process.platform, cpu: string = process.arch): LocalTarget {
  if (platform === "linux" && (cpu === "arm64" || cpu === "x64")) return { os: "linux", arch: cpu };
  if (platform === "win32" && cpu === "x64") return { os: "windows" };
  if (platform === "darwin" && (cpu === "arm64" || cpu === "x64")) return { os: "macos", arch: cpu };
  throw new Error(
    `the local build is made on x86_64 or arm64 Linux, x64 Windows or macOS (Apple silicon or Intel); this is ${platform} ${cpu}`,
  );
}

const MAC_BUNDLE = `${APP_IDENTITY.productName}.app`;

function macLayout(dir: string) {
  const contents = join(dir, MAC_BUNDLE, "Contents");
  return {
    bundle: join(dir, MAC_BUNDLE),
    program: join(contents, "MacOS", APP_IDENTITY.mainBinaryName),
    core: join(contents, "MacOS", "pluxy"),
    bundled: join(contents, "Resources", "core", "bundled"),
    appTools: join(contents, "Resources", "app-tools"),
  };
}

type RecordedFile = { path: string; size: number; sha256: string };

function recordedFiles(manifest: string): RecordedFile[] {
  const raw: unknown = JSON.parse(readFileSync(manifest, "utf8"));
  const files = typeof raw === "object" && raw !== null && "files" in raw ? raw.files : undefined;
  if (!Array.isArray(files) || files.length === 0) throw new Error(`${manifest} lists no files`);
  return files.map((f: unknown) => {
    if (
      typeof f !== "object" ||
      f === null ||
      !("path" in f && typeof f.path === "string") ||
      !("size" in f && typeof f.size === "number") ||
      !("sha256" in f && typeof f.sha256 === "string") ||
      !(f.path === coreProgram || f.path.startsWith("bundled/")) ||
      f.path.split("/").some((p) => p === "" || p === "." || p === "..")
    ) {
      throw new Error(`${manifest} lists a file that is not a core file: ${JSON.stringify(f)}`);
    }
    return { path: f.path, size: f.size, sha256: f.sha256 };
  });
}

export function checkBundledCore(manifest: string, place: { core: string; bundled: string }, what: string) {
  for (const f of recordedFiles(manifest)) {
    const path =
      f.path === coreProgram
        ? place.core
        : join(place.bundled, ...f.path.slice("bundled/".length).split("/"));
    const st = lstatSync(path, { throwIfNoEntry: false });
    const wrong = !st
      ? `${f.path} is missing`
      : !st.isFile()
        ? `${f.path} is not a regular file`
        : st.size !== f.size
          ? `${f.path} is ${st.size} bytes, not ${f.size}`
          : createHash("sha256").update(readFileSync(path)).digest("hex") !== f.sha256
            ? `${f.path} differs from what the app lists`
            : undefined;
    if (wrong) throw new Error(`${what} holds a core other than the one recorded in the app (${wrong})`);
  }
}

export function copyAppTools(packed: string, dest: string): { packages: string[] } {
  const from = join(packed, "app-tools");
  const raw = readFileSync(join(from, "index.json"));
  const index = JSON.parse(raw.toString("utf8")) as {
    packages: Record<
      string,
      { releases: { version: string; artifacts: Record<string, Record<string, unknown>> }[] }
    >;
  };
  mkdirSync(dest, { recursive: true });
  for (const [id, p] of Object.entries(index.packages)) {
    for (const r of p.releases) {
      for (const a of Object.values(r.artifacts)) {
        const url = a.url as string;
        if (typeof url !== "string" || basename(url) !== url) {
          throw new Error(`${id} ${r.version}: its archive is not named as a file beside the index`);
        }
        const bytes = readFileSync(join(from, url));
        const sha256 = createHash("sha256").update(bytes).digest("hex");
        if (sha256 !== a.sha256 || bytes.length !== a.size) {
          throw new Error(`${url}: its size or SHA-256 differs from the index pluxy-pack wrote`);
        }
        writeFileSync(join(dest, url), bytes);
      }
    }
  }
  writeFileSync(join(dest, "index.json"), raw);
  return { packages: Object.keys(index.packages).sort() };
}

async function localTools(
  work: string,
  dest: string,
  run: Runner,
  platform: "linux/amd64" | "linux/arm64" | "windows/amd64" | "darwin/arm64" | "darwin/amd64",
): Promise<{ packages: string[]; programs: string }> {
  const tools = join(repoDir, "coding-tools");
  const files: string[] = [];
  const bins: string[] = [];
  for (const folder of readdirSync(tools).sort()) {
    const manifest = join(tools, folder, "pluxy-extension.json");
    if (folder === "usage-fixture" || !existsSync(manifest)) continue;
    const program = JSON.parse(readFileSync(manifest, "utf8")).app?.programs?.[platform];
    if (typeof program === "string") {
      const file = basename(program);
      files.push(file);
      bins.push(file.replace(/\.exe$/i, ""));
    }
  }
  await run("cargo", ["build", "--release", "--locked", ...bins.flatMap((n) => ["--bin", n])], tools);
  const built = join(resolve(tools, process.env.CARGO_TARGET_DIR || "target"), "release");
  const programs = join(work, "programs");
  const platformDir = platform.replace("/", "-");
  mkdirSync(join(programs, platformDir), { recursive: true });
  for (const file of files) copyFileSync(join(built, file), join(programs, platformDir, file));
  const packed = join(work, "tools");
  await run(
    "go",
    ["run", "./cmd/pluxy-pack", "-out", packed, "-app-tools", programs, "-platforms", platform],
    repoDir,
  );
  return { ...copyAppTools(packed, dest), programs };
}

export function localVersion(): string {
  return `${CORE_VERSION}+local.${randomBytes(6).toString("hex")}`;
}

function samePath(a: string, b: string): boolean {
  return process.platform === "win32" ? a.toLowerCase() === b.toLowerCase() : a === b;
}

function inside(dir: string, path: string): boolean {
  const r = relative(
    process.platform === "win32" ? dir.toLowerCase() : dir,
    process.platform === "win32" ? path.toLowerCase() : path,
  );
  return r !== "" && r !== ".." && !r.startsWith(`..${sep}`) && !isAbsolute(r);
}

function present(path: string): boolean {
  return lstatSync(path, { throwIfNoEntry: false }) !== undefined;
}

function localProgram(outDir: string, target: LocalTarget): string {
  switch (target.os) {
    case "windows":
      return join(outDir, "app", `${APP_IDENTITY.mainBinaryName}.exe`);
    case "macos":
      return macLayout(outDir).program;
    case "linux":
      return join(outDir, "bin", LOCAL.mainBinaryName);
    default: {
      const _exhaustive: never = target;
      return _exhaustive;
    }
  }
}

function isLocalBuild(dir: string, target: LocalTarget, named = dir): boolean {
  try {
    if (!lstatSync(dir).isDirectory()) return false;
    const path = join(dir, LOCAL_RECORD);
    if (!lstatSync(path, { throwIfNoEntry: false })?.isFile()) return false;
    const r = JSON.parse(readFileSync(path, "utf8")) as Record<string, unknown> | null;
    const core = r?.bundled_core as Record<string, unknown> | null | undefined;
    const identity = target.os === "linux" ? LOCAL : APP_IDENTITY;
    if (
      r?.identifier !== identity.identifier ||
      r.product_name !== identity.productName ||
      typeof r.program !== "string" ||
      !samePath(r.program, localProgram(named, target)) ||
      typeof core?.version !== "string"
    ) {
      return false;
    }
    if (target.os === "windows" && (typeof r.setup !== "string" || !inside(named, r.setup))) {
      return false;
    }
    if (target.os === "macos" && (typeof r.dmg !== "string" || !inside(named, r.dmg))) {
      return false;
    }
    const real = realpathSync(dir);
    const mac = macLayout("");
    const parts =
      target.os === "windows"
        ? [
            ["app", `${APP_IDENTITY.mainBinaryName}.exe`],
            ["app", coreProgram],
            ["app", "bundled", "index.json"],
            ["app", "app-tools", "index.json"],
          ]
        : target.os === "macos"
          ? [[mac.program], [mac.core], [mac.bundled, "index.json"], [mac.appTools, "index.json"]]
          : [
              ["bin", LOCAL.mainBinaryName],
              ["bin", coreProgram],
              ["lib", LOCAL.productName, "core", "bundled", "index.json"],
            ];
    return parts.every(
      (p) =>
        lstatSync(join(dir, ...p), { throwIfNoEntry: false })?.isFile() === true &&
        samePath(realpathSync(join(dir, ...p)), join(real, ...p)),
    );
  } catch {
    return false;
  }
}

export type ProcessEntry = { pid: string; exe: string };

function windowsProcesses(): ProcessEntry[] {
  const r = spawnSync(
    "powershell.exe",
    [
      "-NoProfile",
      "-NonInteractive",
      "-Command",
      'Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath } | ForEach-Object { "$($_.ProcessId)`t$($_.ExecutablePath)" }',
    ],
    { encoding: "utf8" },
  );
  if (r.status !== 0) {
    throw new Error(
      `cannot tell whether ${APP_IDENTITY.productName} is running: listing processes exited with ${r.status}`,
    );
  }
  const out: ProcessEntry[] = [];
  for (const line of (r.stdout ?? "").split(/\r?\n/)) {
    const tab = line.indexOf("\t");
    if (tab > 0) out.push({ pid: line.slice(0, tab), exe: line.slice(tab + 1) });
  }
  return out;
}

export function psProcesses(listing: string): ProcessEntry[] {
  const out: ProcessEntry[] = [];
  for (const line of listing.split("\n")) {
    const m = /^\s*(\d+)\s+(\S.*)$/.exec(line);
    if (m) out.push({ pid: m[1] as string, exe: m[2] as string });
  }
  return out;
}

function macProcesses(): ProcessEntry[] {
  const r = spawnSync("ps", ["-axww", "-o", "pid=,comm="], { encoding: "utf8" });
  if (r.status !== 0) {
    throw new Error(
      `cannot tell whether ${APP_IDENTITY.productName} is running: listing processes exited with ${r.status}`,
    );
  }
  return psProcesses(r.stdout ?? "");
}

function runningFrom(
  outDir: string,
  proc: string | (() => ProcessEntry[]),
  target: LocalTarget,
): string | undefined {
  const real = realpathSync(outDir);
  if (typeof proc === "string" && target.os === "linux") return fromProc(real, outDir, proc);
  const listed =
    typeof proc === "function" ? proc() : target.os === "windows" ? windowsProcesses() : macProcesses();
  for (const p of listed) {
    if (inside(real, p.exe) || inside(outDir, p.exe)) return p.pid;
  }
  return undefined;
}

function fromProc(real: string, outDir: string, proc: string): string | undefined {
  const unsure = (what: string, e: unknown) =>
    new Error(
      `cannot tell whether ${LOCAL_NAME} is running: ${what} (${(e as NodeJS.ErrnoException).code ?? (e as Error).message})`,
    );
  let pids: string[];
  try {
    pids = readdirSync(proc).filter((name) => /^\d+$/.test(name));
  } catch (e) {
    throw unsure(`${proc} cannot be listed`, e);
  }
  for (const pid of pids) {
    let exe: string;
    try {
      exe = readlinkSync(join(proc, pid, "exe")).replace(/ \(deleted\)$/, "");
    } catch (e) {
      if ((e as NodeJS.ErrnoException).code === "ENOENT" || !plain(join(proc, pid))) continue;
      throw unsure(`${join(proc, pid, "exe")} cannot be read`, e);
    }
    if (inside(real, exe) || inside(outDir, exe)) return pid;
  }
  return undefined;
}

function plain(entry: string): boolean {
  try {
    if (lstatSync(join(entry, "exe")).uid !== process.getuid?.()) return false;
    const caps = /^CapPrm:\s*([0-9a-f]+)$/m.exec(readFileSync(join(entry, "status"), "utf8"))?.[1];
    return caps === undefined || BigInt(`0x${caps}`) === 0n;
  } catch {
    return false;
  }
}

export function checkOutDir(
  outDir: string,
  proc: string | (() => ProcessEntry[]) = "/proc",
  target: LocalTarget = localTarget(),
) {
  const windows = target.os === "windows";
  const elsewhere = windows ? "bun run package:local <folder>" : "make app-local LOCAL=<folder>";
  let above = dirname(outDir);
  while (!present(above) && dirname(above) !== above) above = dirname(above);
  let real = "";
  try {
    real = realpathSync(above);
  } catch {}
  if (!samePath(real, above)) {
    const suggested = real ? join(real, relative(above, outDir)) : "<folder>";
    const cmd = windows ? `bun run package:local ${suggested}` : `make app-local LOCAL=${suggested}`;
    throw new Error(
      `not building into ${outDir}: ${above} is a link or inside one. Name the folder by its own path: ${cmd}`,
    );
  }
  if (present(`${outDir}.old`)) {
    throw new Error(
      `${outDir}.old is left from an earlier build and may hold its home folder: move out what you need, delete it, then build again`,
    );
  }
  const st = lstatSync(outDir, { throwIfNoEntry: false });
  if (!st) return;
  if (st.isSymbolicLink()) {
    throw new Error(`not building into ${outDir}: it is a link. Name the folder itself: ${elsewhere}`);
  }
  if (!st.isDirectory()) {
    throw new Error(
      `not building into ${outDir}: it is not a folder. Choose an empty or new folder: ${elsewhere}`,
    );
  }
  if (readdirSync(outDir).length === 0) return;
  if (!isLocalBuild(outDir, target)) {
    throw new Error(
      `not building into ${outDir}: it holds files that are not a local build. Choose an empty or new folder: ${elsewhere}`,
    );
  }
  if (runningFrom(outDir, proc, target) !== undefined) {
    const label = target.os === "linux" ? LOCAL_NAME : APP_IDENTITY.productName;
    const menu = target.os === "macos" ? "its menu bar icon" : "its tray menu";
    throw new Error(`${label} is running from ${outDir}: quit it from ${menu}, then build again`);
  }
}

export function swapIn(
  stage: string,
  outDir: string,
  move: (from: string, to: string) => void = renameSync,
  target: LocalTarget = localTarget(),
) {
  if (!present(outDir)) {
    move(stage, outDir);
    return;
  }
  const old = `${outDir}.old`;
  try {
    move(outDir, old);
  } catch (e) {
    throw new Error(`could not put the new build in place (${(e as Error).message}); ${outDir} is as it was`);
  }
  if (!emptyFolder(old) && !isLocalBuild(old, target, outDir)) {
    const why = `not putting the new build in place: ${outDir} is no longer a local build (it changed while the build ran)`;
    try {
      move(old, outDir);
    } catch (e) {
      throw new Error(
        `${why}, and it could not be put back (${(e as Error).message}): it is in ${old}; move it back to ${outDir}`,
      );
    }
    throw new Error(`${why}; it is as it was`);
  }
  try {
    move(stage, outDir);
  } catch (e) {
    const why = (e as Error).message;
    try {
      move(old, outDir);
    } catch {
      throw new Error(
        `could not put the new build in place (${why}); the previous build and its home folder are in ${old}: move it back to ${outDir}`,
      );
    }
    throw new Error(`could not put the new build in place (${why}); the previous build is back in ${outDir}`);
  }
  const home = join(old, "home");
  let kept = false;
  try {
    if (present(home)) {
      move(home, join(outDir, "home"));
      kept = true;
    }
  } catch (e) {
    throw new Error(
      `the new build is in ${outDir}, but its home folder could not be moved there (${(e as Error).message}): it is in ${home}; move it to ${join(outDir, "home")}, then delete ${old}`,
    );
  }
  try {
    rmSync(old, { recursive: true, force: true });
  } catch (e) {
    throw new Error(
      `the new build is in ${outDir}${kept ? " with its home folder" : ""}, but the previous build could not be removed (${(e as Error).message}): delete ${old}, then build again`,
    );
  }
}

function emptyFolder(path: string): boolean {
  try {
    return lstatSync(path).isDirectory() && readdirSync(path).length === 0;
  } catch {
    return false;
  }
}

class Stoppable {
  readonly cleanup = run;
  stopped: NodeJS.Signals | undefined;
  private child: ChildProcess | undefined;
  private readonly onSignal = (signal: NodeJS.Signals) => {
    const again = this.stopped !== undefined;
    this.stopped = signal;
    const pid = this.child?.pid;
    if (pid === undefined) return;
    try {
      if (process.platform === "win32") {
        spawnSync("taskkill", ["/PID", String(pid), "/T", "/F"], { stdio: "ignore" });
      } else {
        process.kill(-pid, again ? "SIGKILL" : signal);
      }
    } catch {}
  };
  constructor() {
    process.on("SIGINT", this.onSignal);
    process.on("SIGTERM", this.onSignal);
  }
  end() {
    process.off("SIGINT", this.onSignal);
    process.off("SIGTERM", this.onSignal);
  }
  check() {
    if (this.stopped) throw new Error(`stopped by ${this.stopped}`);
  }
  run: Runner = (cmd, args, cwd, env) => {
    this.check();
    return new Promise((done, fail) => {
      const child = spawn(cmd, args, {
        cwd,
        env: env ?? process.env,
        stdio: ["ignore", "inherit", "inherit"],
        detached: process.platform !== "win32",
      });
      this.child = child;
      child.on("error", (e) => {
        this.child = undefined;
        fail(e);
      });
      child.on("close", (code, signal) => {
        this.child = undefined;
        if (this.stopped) fail(new Error(`stopped by ${this.stopped}`));
        else if (code === 0) done();
        else fail(new Error(`${cmd} ${args.join(" ")} exited with ${code ?? signal}`));
      });
    });
  };
}

export let interrupted = false;

const settle = () => new Promise<void>((done) => setImmediate(done));

export async function localBuild(
  outDir: string,
  stand: {
    build?: typeof buildStage;
    move?: (from: string, to: string) => void;
    proc?: string | (() => ProcessEntry[]);
  } = {},
) {
  const { build = buildStage, move = renameSync, proc = "/proc" } = stand;
  const target = localTarget();
  checkOutDir(outDir, proc, target);
  mkdirSync(dirname(outDir), { recursive: true });
  const stage = mkdtempSync(`${outDir}.stage-`);
  const stop = new Stoppable();
  try {
    const version = localVersion();
    const program = localProgram(outDir, target);
    let core: BuiltStage;
    try {
      core = await build(stage, version, program, stop, { target });
      stop.check();
      checkOutDir(outDir, proc, target);
      await settle();
      stop.check();
    } catch (e) {
      interrupted = stop.stopped !== undefined;
      console.error(`package local: ${(e as Error).message}`);
      throw new Error(`the build failed; ${outDir} is as it was`);
    }
    try {
      swapIn(stage, outDir, move, target);
    } finally {
      await settle();
      interrupted = stop.stopped !== undefined;
    }
    if (stop.stopped) {
      throw new Error(
        `stopped by ${stop.stopped} once the new build was in place: ${outDir} holds the new build, pluxy ${version}`,
      );
    }
    console.log(
      `local build: pluxy ${version} with ${core.packages.length} providers: ${core.packages.join(", ")}`,
    );
    console.log(`local build: ${core.addOns.length} coding-tool add-ons: ${core.addOns.join(", ")}`);
    if (target.os === "windows") {
      console.log(`local build: unsigned per-user installer: ${core.setup}`);
      console.log(`local build: runnable folder: ${program}`);
    } else if (target.os === "macos") {
      console.log(`local build: app bundle ${macLayout(outDir).bundle}, disk image ${core.dmg}`);
      console.log(
        "local build: signed ad hoc, not with a Developer ID: built on this Mac it opens as it is; a downloaded copy opens once Open Anyway is chosen in System Settings > Privacy & Security, or once its download mark is removed: xattr -dr com.apple.quarantine <the copied pluxy.app>",
      );
    } else {
      console.log(
        `local build: start it with ${join(outDir, "start")}; its accounts and settings stay in ${join(outDir, "home")} when you build again`,
      );
      console.log(
        `local build: ${join(outDir, "start")} --real-home runs it on your own home folder and coding tools instead`,
      );
    }
  } finally {
    stop.end();
    rmSync(stage, { recursive: true, force: true });
  }
}

export type BuiltStage = BundledCore & { addOns: string[]; setup?: string; dmg?: string };

export async function buildStage(
  stage: string,
  version: string,
  program: string,
  stop: { run: Runner; cleanup: Runner },
  hooks: {
    prepareNsis?: (work: string) => Promise<void>;
    triple?: () => string;
    symlink?: (target: string, path: string) => void;
    target?: LocalTarget;
  } = {},
): Promise<BuiltStage> {
  const target = hooks.target ?? localTarget();
  const work = join(stage, "work");
  mkdirSync(work);
  const appTarget = resolve(tauriDir, process.env.CARGO_TARGET_DIR || "target");
  if (target.os === "macos") {
    const platform = target.arch === "arm64" ? "darwin/arm64" : "darwin/amd64";
    const toolsDir = join(work, "app-tools");
    const tools = await localTools(work, toolsDir, stop.run, platform);
    const packs = join(work, "packs");
    await stop.run(
      "go",
      ["run", "./cmd/pluxy-pack", "-out", packs, "-clients", tools.programs, "-platforms", platform],
      repoDir,
    );
    const cores = await signedCores(
      work,
      [version],
      "local-build",
      (bundled) => {
        cpSync(join(packs, "bundled"), bundled, { recursive: true });
      },
      stop.run,
      (program) => stop.run("codesign", ["--force", "--sign", "-", program], app),
    );
    const core = cores[version] as BundledCore;
    const triple = (hooks.triple ?? hostTriple)();
    const overlay = join(work, "tauri.local.conf.json");
    writeFileSync(
      overlay,
      JSON.stringify({
        version,
        bundle: {
          active: true,
          targets: ["app"],
          ...bundledConfig(core, work, triple, toolsDir, "darwin"),
        },
      }),
    );
    const bundles = join(appTarget, "release", "bundle");
    rmSync(join(bundles, "macos"), { recursive: true, force: true });
    await stop.run(
      tauriCommand[0] as string,
      [...tauriCommand.slice(1), "build", "--ci", "--no-sign", "--config", overlay, "--", "--locked"],
      app,
      {
        ...(process.env as Record<string, string>),
        PLUXY_BUNDLED_CORE: core.manifest,
        PLUXY_BUNDLED_APP_TOOLS: join(toolsDir, "index.json"),
      },
    );
    rmSync(join(appTarget, "release", "pluxy"), { force: true });
    rmSync(join(appTarget, "release", "core", "bundled"), { recursive: true, force: true });
    rmSync(join(appTarget, "release", "app-tools"), { recursive: true, force: true });
    await stop.run(
      "ditto",
      ["--norsrc", "--noextattr", "--noqtn", join(bundles, "macos", MAC_BUNDLE), join(stage, MAC_BUNDLE)],
      app,
    );
    await stop.run("codesign", ["--force", "--sign", "-", join(stage, MAC_BUNDLE)], app);
    const cpu = target.arch === "arm64" ? "arm64" : "x86_64";
    const checkBundle = async (dir: string, what: string) => {
      const layout = macLayout(dir);
      checkBundledCore(core.manifest, layout, what);
      for (const file of [layout.program, layout.core]) {
        try {
          await stop.run("lipo", [file, "-verify_arch", cpu], app);
        } catch (e) {
          throw new Error(
            `could not verify ${basename(file)} for ${cpu} in ${what}: ${(e as Error).message}`,
          );
        }
      }
    };
    await checkBundle(stage, "the app bundle");
    const dmgName = `${APP_IDENTITY.productName}_${version}_${target.arch === "arm64" ? "aarch64" : "x64"}.dmg`;
    const dmgSource = join(work, "disk-image-source");
    mkdirSync(dmgSource);
    await stop.run(
      "ditto",
      ["--norsrc", "--noextattr", "--noqtn", join(stage, MAC_BUNDLE), join(dmgSource, MAC_BUNDLE)],
      app,
    );
    (hooks.symlink ?? symlinkSync)("/Applications", join(dmgSource, "Applications"));
    await stop.run(
      "hdiutil",
      [
        "create",
        "-volname",
        APP_IDENTITY.productName,
        "-srcfolder",
        dmgSource,
        "-fs",
        "HFS+",
        "-format",
        "UDZO",
        join(stage, dmgName),
      ],
      app,
    );
    const mount = join(work, "disk-image");
    mkdirSync(mount);
    await stop.run(
      "hdiutil",
      ["attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount, join(stage, dmgName)],
      app,
    );
    try {
      await checkBundle(mount, "the disk image");
    } finally {
      await stop.cleanup("hdiutil", ["detach", mount], app);
    }
    const kept = { version: core.version, packages: core.packages };
    rmSync(work, { recursive: true, force: true });
    const outDir = dirname(dirname(dirname(dirname(program))));
    const dmg = join(outDir, dmgName);
    writeFileSync(
      join(stage, LOCAL_RECORD),
      `${JSON.stringify(
        {
          program,
          bundle: macLayout(outDir).bundle,
          dmg,
          identifier: APP_IDENTITY.identifier,
          product_name: APP_IDENTITY.productName,
          signed: "ad-hoc",
          bundled_core: kept,
          app_tools: {
            index: join(macLayout(outDir).appTools, "index.json"),
            packages: tools.packages,
          },
        },
        null,
        2,
      )}\n`,
    );
    return { ...core, addOns: tools.packages, dmg };
  }
  if (target.os === "windows") {
    const appDir = join(stage, "app");
    const toolsDir = join(appDir, "app-tools");
    const tools = await localTools(work, toolsDir, stop.run, "windows/amd64");
    const packs = join(work, "packs");
    await stop.run(
      "go",
      ["run", "./cmd/pluxy-pack", "-out", packs, "-clients", tools.programs, "-platforms", "windows/amd64"],
      repoDir,
    );
    const cores = await signedCores(
      work,
      [version],
      "local-build",
      (bundled) => {
        cpSync(join(packs, "bundled"), bundled, { recursive: true });
      },
      stop.run,
    );
    const core = cores[version] as BundledCore;
    await (hooks.prepareNsis ?? placeNsisTools)(work);
    const triple = (hooks.triple ?? hostTriple)();
    const sidecarAndBundled = bundledConfig(core, work, triple);
    const overlay = join(work, "tauri.local.conf.json");
    writeFileSync(
      overlay,
      JSON.stringify({
        version,
        bundle: {
          active: true,
          useLocalToolsDir: true,
          externalBin: sidecarAndBundled.externalBin,
          resources: {
            ...sidecarAndBundled.resources,
            [toolsDir]: "app-tools",
          },
        },
      }),
    );
    await stop.run(
      tauriCommand[0] as string,
      [...tauriCommand.slice(1), "build", "--ci", "--config", overlay, "--", "--locked"],
      app,
      {
        ...(process.env as Record<string, string>),
        PLUXY_BUNDLED_CORE: core.manifest,
        PLUXY_BUNDLED_APP_TOOLS: join(toolsDir, "index.json"),
      },
    );
    rmSync(join(appTarget, "release", coreProgram), { force: true });
    rmSync(join(appTarget, "release", "bundled"), { recursive: true, force: true });
    rmSync(join(appTarget, "release", "app-tools"), { recursive: true, force: true });
    const exe = `${APP_IDENTITY.mainBinaryName}.exe`;
    copyFileSync(join(appTarget, "release", exe), join(appDir, exe));
    copyFileSync(join(core.dir, coreProgram), join(appDir, coreProgram));
    cpSync(join(core.dir, "bundled"), join(appDir, "bundled"), { recursive: true });
    const setupName = `${APP_IDENTITY.productName}_${version}_x64-setup.exe`;
    const builtSetup = join(appTarget, "release", "bundle", "nsis", setupName);
    copyFileSync(builtSetup, join(stage, setupName));
    const kept = { version: core.version, packages: core.packages };
    rmSync(work, { recursive: true, force: true });
    const outDir = dirname(dirname(program));
    const setup = join(outDir, setupName);
    writeFileSync(
      join(stage, LOCAL_RECORD),
      `${JSON.stringify(
        {
          program,
          setup,
          identifier: APP_IDENTITY.identifier,
          product_name: APP_IDENTITY.productName,
          signed: false,
          bundled_core: kept,
          app_tools: {
            index: join(outDir, "app", "app-tools", "index.json"),
            packages: tools.packages,
          },
        },
        null,
        2,
      )}\n`,
    );
    return { ...core, addOns: tools.packages, setup };
  }
  const lib = join(stage, "lib", LOCAL.productName);
  const platform = target.arch === "arm64" ? "linux/arm64" : "linux/amd64";
  const tools = await localTools(work, join(lib, "app-tools"), stop.run, platform);
  const packs = join(work, "packs");
  await stop.run(
    "go",
    ["run", "./cmd/pluxy-pack", "-out", packs, "-clients", tools.programs, "-platforms", platform],
    repoDir,
  );
  const cores = await signedCores(
    work,
    [version],
    "local-build",
    (bundled) => {
      cpSync(join(packs, "bundled"), bundled, { recursive: true });
    },
    stop.run,
  );
  const core = cores[version] as BundledCore;
  const overlay = join(work, "tauri.local.conf.json");
  writeFileSync(overlay, JSON.stringify({ ...LOCAL, version }));
  await stop.run(
    tauri,
    ["build", "--ci", "--no-bundle", "--features", "local-build", "--config", overlay, "--", "--locked"],
    app,
    {
      ...(process.env as Record<string, string>),
      PLUXY_BUNDLED_CORE: core.manifest,
      PLUXY_BUNDLED_APP_TOOLS: join(lib, "app-tools", "index.json"),
    },
  );
  const bin = join(stage, "bin");
  mkdirSync(bin);
  mkdirSync(join(lib, "core"), { recursive: true });
  copyFileSync(join(appTarget, "release", LOCAL.mainBinaryName), join(bin, LOCAL.mainBinaryName));
  copyFileSync(join(core.dir, coreProgram), join(bin, coreProgram));
  cpSync(join(core.dir, "bundled"), join(lib, "core", "bundled"), { recursive: true });
  copyFileSync(join(app, "local-start.sh"), join(stage, "start"));
  chmodSync(join(stage, "start"), 0o755);
  const kept = { version: core.version, packages: core.packages };
  rmSync(work, { recursive: true, force: true });
  const outDir = dirname(dirname(program));
  writeFileSync(
    join(stage, LOCAL_RECORD),
    `${JSON.stringify(
      {
        program,
        identifier: LOCAL.identifier,
        product_name: LOCAL.productName,
        bundled_core: kept,
        start: join(outDir, "start"),
        app_tools: {
          index: join(outDir, "lib", LOCAL.productName, "app-tools", "index.json"),
          packages: tools.packages,
        },
      },
      null,
      2,
    )}\n`,
  );
  return { ...core, addOns: tools.packages };
}

function buildOutputs(build: string): string[] {
  const outs: string[] = [];
  for (const name of readdirSync(build)) {
    if (name === "pluxy-app") {
      for (const hash of readdirSync(join(build, name))) outs.push(join(build, name, hash, "out"));
    } else if (name.startsWith("pluxy-app-")) {
      outs.push(join(build, name, "out"));
    }
  }
  return outs;
}

function snapshots(binary: string): string {
  const bytes = readFileSync(binary);
  const build = join(targetDir, "release", "build");
  for (const out of buildOutputs(build)) {
    if (!existsSync(join(out, "build_receipt.rs"))) continue;
    const receipt = /PLUXY_BUILD_RECEIPT_V1:[0-9a-f]{64}/.exec(
      readFileSync(join(out, "build_receipt.rs"), "utf8"),
    );
    if (receipt && bytes.includes(receipt[0])) return out;
  }
  throw new Error(`no build snapshot in ${build} matches ${binary}'s build receipt`);
}

interface CarriedCore {
  overlay: string;
  config: string;
  env: Record<string, string>;
}

export async function carriedCore(
  work: string,
  platform: "linux/amd64" | "linux/arm64",
  exec: Runner = run,
): Promise<CarriedCore> {
  const toolsDir = join(work, "app-tools");
  const tools = await localTools(work, toolsDir, exec, platform);
  const packs = join(work, "packs");
  await exec(
    "go",
    ["run", "./cmd/pluxy-pack", "-out", packs, "-clients", tools.programs, "-platforms", platform],
    repoDir,
  );
  const cores = await signedCores(
    work,
    [version],
    "app-package",
    (bundled) => cpSync(join(packs, "bundled"), bundled, { recursive: true }),
    exec,
  );
  const core = cores[version] as BundledCore;
  const overlay = join(work, "tauri.carried-core.conf.json");
  const config = JSON.stringify({ bundle: bundledConfig(core, work, hostTriple(), toolsDir) });
  writeFileSync(overlay, config);
  return {
    overlay,
    config,
    env: { PLUXY_BUNDLED_CORE: core.manifest, PLUXY_BUNDLED_APP_TOOLS: join(toolsDir, "index.json") },
  };
}

function releasePackage(appImages: string[], carried?: CarriedCore): boolean {
  const configured = {
    ...(process.env as Record<string, string>),
    ...(carried ? { TAURI_CONFIG: carried.config } : {}),
  };
  run("cargo", ["build", "--locked", "--example", "validate-release-config"], tauriDir, configured);
  run(
    tauriCommand[0] as string,
    [
      ...tauriCommand.slice(1),
      "build",
      "--ci",
      "--no-bundle",
      ...(carried ? ["--config", carried.overlay] : []),
    ],
    app,
    { ...(process.env as Record<string, string>), ...carried?.env },
  );
  const exe = process.platform === "win32" ? ".exe" : "";
  const binary = join(targetDir, "release", `pluxy-app${exe}`);
  const out = snapshots(binary);
  const validator = spawnSync(
    join(targetDir, "debug", "examples", `validate-release-config${exe}`),
    [
      join(out, "app-tauri-config.json"),
      join(out, "app-package-trust.json"),
      join(tauriDir, "trust", "production.json"),
      join(out, "app-cargo-features.json"),
      join(tauriDir, "trust"),
      binary,
      ...appImages.map((p) => resolve(p)),
    ],
    { encoding: "utf8", env: configured, stdio: ["ignore", "pipe", "pipe"] },
  );
  const said = `${validator.stdout}${validator.stderr}`.trim();
  const refused = /^release configuration refused: (.*)$/m.exec(said);
  if (validator.status === 0 && /^release configuration valid/m.test(said)) {
    console.log(`release-package: valid: ${binary}${appImages.length ? ` and ${appImages.join(", ")}` : ""}`);
    return true;
  }
  if (refused) console.log(`release-package: refused: ${refused[1]}`);
  else console.log(`release-package: failed: the validator exited with ${validator.status}: ${said}`);
  return false;
}

const LINUX_RELEASE_TARGETS: Record<
  string,
  { goarch: "amd64" | "arm64"; tools: (Pin & { file: string })[]; runtime: Pin }
> = {
  x64: { goarch: "amd64", tools: BUNDLER_TOOLS, runtime: RUNTIME },
  arm64: { goarch: "arm64", tools: BUNDLER_TOOLS_AARCH64, runtime: RUNTIME_AARCH64 },
};

function onlyBundle(folder: string, extension: string): string {
  const found = readdirSync(folder).filter((name) => name.endsWith(extension));
  if (found.length !== 1) {
    throw new Error(`${folder} holds ${found.length} ${extension} files, not one: ${found.join(", ")}`);
  }
  return join(folder, found[0] as string);
}

const BUILD_RECEIPT = /PLUXY_BUILD_RECEIPT_V1:[0-9a-f]{64}/;

function buildReceipt(bytes: Uint8Array): string | undefined {
  return BUILD_RECEIPT.exec(Buffer.from(bytes).toString("latin1"))?.[0];
}

function debCarriesBuild(deb: string, program: string): boolean {
  const unpacked = spawnSync("sh", ["-c", 'ar p "$1" data.tar.gz | tar -xzO usr/bin/pluxy-app', "sh", deb], {
    maxBuffer: 1 << 30,
  });
  if (unpacked.status !== 0) {
    throw new Error(`could not read usr/bin/pluxy-app from ${deb}: ${unpacked.stderr}`);
  }
  const receipt = buildReceipt(readFileSync(program));
  return receipt !== undefined && buildReceipt(unpacked.stdout) === receipt;
}

export async function linuxPackage(outDir: string): Promise<boolean> {
  const target = process.platform === "linux" ? LINUX_RELEASE_TARGETS[process.arch] : undefined;
  if (!target)
    throw new Error(
      `the Linux bundles are made on x86_64 or arm64 Linux; this is ${process.platform} ${process.arch}`,
    );
  mkdirSync(outDir, { recursive: true });
  const work = mkdtempSync(join(outDir, "config-"));
  const bundles = join(targetDir, "release", "bundle");
  let valid = false;
  try {
    const carried = await carriedCore(work, `linux/${target.goarch}`);
    const runtime = join(work, "runtime");
    writeFileSync(runtime, await pinnedBytes(target.runtime), { mode: 0o600 });
    const callerCargo = resolve(tauriDir, process.env.CARGO_HOME || join(homedir(), ".cargo"));
    run("cargo", ["fetch", "--locked"], tauriDir, { ...process.env, CARGO_HOME: callerCargo } as Record<
      string,
      string
    >);
    const env = { ...isolatedEnv(work, runtime, callerCargo), ...carried.env };
    const tools = join(env.XDG_CACHE_HOME as string, "tauri");
    mkdirSync(tools, { mode: 0o700 });
    for (const tool of target.tools) {
      writeFileSync(join(tools, tool.file), await pinnedBytes(tool), { mode: 0o700 });
    }
    rmSync(bundles, { recursive: true, force: true });
    run(
      tauri,
      ["build", "--ci", "--bundles", "appimage,deb,rpm", "--config", carried.overlay, "--", "--locked"],
      app,
      env,
    );
    const expected = [...target.tools.map((t) => t.file), ...BUNDLER_SCRIPTS].sort();
    const found = readdirSync(tools).sort();
    if (JSON.stringify(found) !== JSON.stringify(expected)) {
      throw new Error(
        `the bundler's tools folder holds ${found.join(", ")}, not only ${expected.join(", ")}`,
      );
    }
    const built = {
      appimage: onlyBundle(join(bundles, "appimage"), ".AppImage"),
      deb: onlyBundle(join(bundles, "deb"), ".deb"),
      rpm: onlyBundle(join(bundles, "rpm"), ".rpm"),
    };
    const header = appImageHeader(built.appimage);
    if (!header.elf || header.type !== 2) {
      throw new Error(`${built.appimage} is not a type-2 AppImage (first bytes ${header.hex})`);
    }
    if (!debCarriesBuild(built.deb, join(targetDir, "release", "pluxy-app"))) {
      throw new Error(
        `${built.deb} holds a usr/bin/pluxy-app of another build than the one the release gate checks`,
      );
    }
    mkdirSync(outDir, { recursive: true });
    const named = (extension: string) =>
      join(outDir, `pluxy-app-${version}-linux-${target.goarch}${extension}`);
    copyFileSync(built.appimage, named(".AppImage"));
    copyFileSync(built.deb, named(".deb"));
    copyFileSync(built.rpm, named(".rpm"));
    chmodSync(named(".AppImage"), 0o755);
    valid = releasePackage([named(".AppImage")], carried);
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
  if (valid) {
    for (const extension of [".AppImage", ".deb", ".rpm"]) {
      console.log(
        `linux package: ${join(outDir, `pluxy-app-${version}-linux-${target.goarch}${extension}`)}`,
      );
    }
  }
  return valid;
}

if (import.meta.main) {
  const [command, ...args] = process.argv.slice(2);
  try {
    if (command === "test" && args.length === 1) {
      await testPackage(resolve(args[0] as string));
    } else if (command === "local" && args.length <= 1) {
      await localBuild(resolve(args[0] ?? join(app, "local-build")));
    } else if (command === "release") {
      process.exitCode = releasePackage(args) ? 0 : 1;
    } else if (command === "linux" && args.length === 1) {
      process.exitCode = (await linuxPackage(resolve(args[0] as string))) ? 0 : 1;
    } else {
      console.error(
        "usage: bun package.ts test <out-dir> | bun package.ts local [out-dir] | bun package.ts linux <out-dir> | bun package.ts release [artifact...]",
      );
      process.exitCode = 2;
    }
  } catch (e) {
    if (command === "release" || command === "linux") {
      console.log(`release-package: failed: ${(e as Error).message}`);
    }
    console.error(`package ${command}: ${(e as Error).message}`);
    process.exitCode = interrupted ? 130 : 1;
  }
}
