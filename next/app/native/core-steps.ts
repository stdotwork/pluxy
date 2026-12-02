import { type ChildProcess, spawn, spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, type KeyObject, randomBytes, randomUUID, sign } from "node:crypto";
import { cpSync, mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join, resolve as resolvePath } from "node:path";
import { createInterface } from "node:readline";

const next = resolvePath(import.meta.dir, "..", "..");

export interface CoreSource {
  index: string;
  custom: string;
  root: object;
}

const CORE_ID = "pluxy/core";
const PLATFORM = `${process.platform === "win32" ? "windows" : process.platform}/${process.arch === "x64" ? "amd64" : process.arch}`;
const VERSION_FLAG = "-X github.com/stdotwork/pluxy/next/internal/buildinfo.Version=";
const BUNDLED_FLAG = "-X github.com/stdotwork/pluxy/next/internal/buildinfo.BundledIndex=";

function bundledDigest(index: string): string {
  return createHash("sha256").update(readFileSync(index)).digest("hex");
}

function buildCore(out: string, version: string, bundledIndex: string) {
  run(
    "go",
    [
      "build",
      "-buildvcs=false",
      "-ldflags",
      `${VERSION_FLAG}${version} ${BUNDLED_FLAG}${bundledDigest(bundledIndex)}`,
      "-o",
      out,
      "./cmd/pluxy",
    ],
    next,
  );
}
export const PROGRAM = process.platform === "win32" ? "pluxy.exe" : "pluxy";

function run(cmd: string, args: string[], cwd: string, env: NodeJS.ProcessEnv = process.env) {
  const r = spawnSync(cmd, args, { cwd, env, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"] });
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")} exited with ${r.status ?? r.signal}`);
  return r.stdout;
}

function hex(b: Buffer | Uint8Array): string {
  return Buffer.from(b).toString("hex");
}

/** On Windows bsdtar in System32 (another tar on PATH, such as Git's GNU tar, reads `C:` in a path as a
 * remote host); on macOS without AppleDouble `._` entries. */
function tar(args: string[], cwd: string) {
  if (process.platform === "win32")
    return run(join(process.env.SystemRoot ?? "C:\\Windows", "System32", "tar.exe"), args, cwd);
  return run("tar", args, cwd, { ...process.env, COPYFILE_DISABLE: "1" });
}

export function release(
  dir: string,
  version: string,
  folder: string,
  key: KeyObject,
  keyId: string,
  bad = false,
) {
  const name = `pluxy-core-${version}-${PLATFORM.replace("/", "-")}.tar.gz`;
  tar(["-czf", join(dir, name), "-C", folder, "."], dir);
  const bytes = readFileSync(join(dir, name));
  const descriptor = JSON.stringify({
    id: CORE_ID,
    version,
    tier: "native",
    platform: PLATFORM,
    size: bytes.length,
    sha256: createHash("sha256").update(bytes).digest("hex"),
  });
  const signature = sign(null, Buffer.from(descriptor), key);
  if (bad) signature[0] = (signature[0] ?? 0) ^ 0xff;
  return {
    product: "core",
    version,
    channel: "stable",
    published: "2026-11-01T00:00:00Z",
    artifacts: [{ platform: PLATFORM, url: name, descriptor, signature: hex(signature), key_id: keyId }],
  };
}

const BROKEN = `package main

import (
	"fmt"
	"os"
)

func main() {
	for i, a := range os.Args {
		if a == "-config" && i+1 < len(os.Args) {
			_ = os.WriteFile(os.Args[i+1], []byte("not json"), 0o600)
		}
	}
	fmt.Fprintln(os.Stderr, "pluxy: bad candidate broke its config")
	os.Exit(3)
}
`;

export function coreSource(dir: string, prepared: string): CoreSource {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const keyId = `native-test-${randomUUID()}`;
  const releases = [];
  for (const version of ["1.0.0", "2.0.0"]) {
    const folder = join(dir, `core-${version}`);
    mkdirSync(folder);
    cpSync(join(prepared, "bundled"), join(folder, "bundled"), { recursive: true });
    buildCore(join(folder, PROGRAM), version, join(folder, "bundled", "index.json"));
    releases.push(release(dir, version, folder, privateKey, keyId));
  }
  const broken = join(dir, "core-3.0.0");
  const src = join(dir, "broken-src");
  mkdirSync(broken);
  mkdirSync(src);
  writeFileSync(join(src, "main.go"), BROKEN);
  run("go", ["build", "-o", join(broken, PROGRAM), "main.go"], src, {
    ...process.env,
    GOFLAGS: "",
    GOWORK: "off",
  });
  releases.push(release(dir, "3.0.0", broken, privateKey, keyId));
  releases.push(release(dir, "2.1.0", join(dir, "core-2.0.0"), privateKey, keyId, true));
  const index = join(dir, "index.json");
  writeFileSync(index, JSON.stringify({ format: 1, releases }, null, 2));
  const jwk = publicKey.export({ format: "jwk" });
  return {
    index,
    custom: join(prepared, PROGRAM),
    root: {
      kind: "test",
      publisher: "pluxy",
      source: index,
      key_id: keyId,
      public_key: hex(Buffer.from(jwk.x ?? "", "base64url")),
    },
  };
}

export function firstRunSource(dir: string, testext: string): CoreSource {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const keyId = `native-test-${randomUUID()}`;
  const folder = join(dir, "core-2.0.0");
  const bundled = join(folder, "bundled");
  const pkg = join(dir, "pluxy-claude");
  mkdirSync(bundled, { recursive: true });
  mkdirSync(join(pkg, "bin"), { recursive: true });
  cpSync(testext, join(pkg, "bin", "testext"));
  const manifest = {
    manifest_version: 0,
    id: "pluxy/claude",
    version: "0.1.0",
    protocol: [0],
    programs: { [PLATFORM]: "bin/testext" },
  };
  writeFileSync(join(pkg, "pluxy-extension.json"), JSON.stringify(manifest));
  tar(["-czf", join(bundled, "claude.tar.gz"), "-C", pkg, "pluxy-extension.json", "bin"], dir);
  const archive = readFileSync(join(bundled, "claude.tar.gz"));
  const offer = {
    releases: [
      {
        version: manifest.version,
        protocol: [0],
        artifacts: {
          [PLATFORM]: {
            url: "claude.tar.gz",
            sha256: createHash("sha256").update(archive).digest("hex"),
            size: archive.length,
          },
        },
      },
    ],
    title: "Claude",
    summary: "Claude subscriptions and API keys",
    kind: "provider",
    tier: "pick",
  };
  writeFileSync(
    join(bundled, "index.json"),
    JSON.stringify({ registry_version: 0, packages: { [manifest.id]: offer } }),
  );
  const program = join(folder, PROGRAM);
  buildCore(program, "2.0.0", join(bundled, "index.json"));
  const index = join(dir, "index.json");
  writeFileSync(
    index,
    JSON.stringify({ format: 1, releases: [release(dir, "2.0.0", folder, privateKey, keyId)] }),
  );
  const jwk = publicKey.export({ format: "jwk" });
  return {
    index,
    custom: program,
    root: {
      kind: "test",
      publisher: "pluxy",
      source: index,
      key_id: keyId,
      public_key: hex(Buffer.from(jwk.x ?? "", "base64url")),
    },
  };
}

export const CORE_STEPS: [string, Record<string, unknown>][] = [
  ["core_missing", { state: "missing", connected: false }],
  ["core_no_roots", { refused: true, dialog: false }],
  [
    "core_install",
    {
      outcome: "done",
      version: "1.0.0",
      connected: true,
      signed_in: true,
      status: 200,
      reported: "1.0.0",
      exe_in_app: true,
      pid_runs_program: true,
    },
  ],
  ["core_bad_signature", { refused: true, running: "1.0.0" }],
  [
    "core_update",
    {
      outcome: "done",
      version: "2.0.0",
      status: 200,
      reported: "2.0.0",
      old_alive: false,
      new_pid: true,
      config_kept: true,
    },
  ],
  [
    "core_bad_start",
    {
      outcome: "failed",
      version: "2.0.0",
      status: 200,
      reported: "2.0.0",
      old_alive: false,
      running: true,
      config_restored: true,
      failed: "3.0.0",
    },
  ],
  [
    "core_rollback",
    {
      unknown_refused: true,
      cancel: "cancelled",
      cancel_kept: true,
      outcome: "done",
      version: "1.0.0",
      status: 200,
      reported: "1.0.0",
      config_kept: true,
    },
  ],
  [
    "core_adopt",
    {
      custom_not_run: true,
      running_before: "1.0.0",
      outcome: "done",
      status: 200,
      exe_in_app: true,
      custom_running: false,
      back: "1.0.0",
      back_outcome: "done",
    },
  ],
  [
    "core_changed",
    {
      reinstalled: "done",
      refused: true,
      repaired: "done",
      version: "1.0.0",
      status: 200,
      reported: "1.0.0",
    },
  ],
  [
    "core_repair_running",
    {
      outcome: "done",
      version: "1.0.0",
      new_process: true,
      old_gone: true,
      status: 200,
      reported: "1.0.0",
    },
  ],
];

// biome-ignore lint/suspicious/noExplicitAny: the app's JSON evidence, checked field by field below
export function coreProblems(steps: Map<string, any>, core: CoreSource): string[] {
  const problems: string[] = [];
  const check = (ok: unknown, why: string) => {
    if (!ok) problems.push(why);
  };
  for (const [step, expected] of CORE_STEPS) {
    const value = steps.get(step);
    check(
      value && Object.entries(expected).every(([key, want]) => value[key] === want),
      `${step} evidence missing or wrong: ${JSON.stringify(value)} (want ${JSON.stringify(expected)})`,
    );
  }
  const installed = (step: string) => JSON.stringify(steps.get(step)?.installed);
  check(
    installed("core_no_roots") === "[]",
    `installed after the refused install: ${installed("core_no_roots")}`,
  );
  check(
    installed("core_bad_signature") === '["1.0.0"]',
    `installed after the bad signature: ${installed("core_bad_signature")}`,
  );
  check(
    installed("core_bad_start") === '["1.0.0","2.0.0"]',
    `installed after the bad start: ${installed("core_bad_start")}`,
  );
  check(
    installed("core_changed") === '["1.0.0","2.0.0"]',
    `installed after the repair: ${installed("core_changed")}`,
  );
  check(
    installed("core_repair_running") === '["1.0.0","2.0.0"]',
    `installed after the running version was installed again: ${installed("core_repair_running")}`,
  );
  check(
    /trust not configured/.test(String(steps.get("core_no_roots")?.detail)),
    "the no-roots refusal does not say why",
  );
  check(
    /signature/.test(String(steps.get("core_bad_signature")?.detail)),
    "the bad-signature refusal does not say why",
  );
  check(
    /not installed/.test(String(steps.get("core_rollback")?.unknown_detail)),
    "the unknown rollback refusal does not say why",
  );
  check(
    /bad candidate broke its config/.test(String(steps.get("core_bad_start")?.detail)),
    "the bad start's reason is missing",
  );
  check(
    steps.get("core_adopt")?.pending === core.custom,
    `the custom program is not pending adoption: ${JSON.stringify(steps.get("core_adopt"))}`,
  );
  check(
    /^custom-[0-9a-f]{64}$/.test(String(steps.get("core_adopt")?.version)),
    "the adopted core has no app-owned version",
  );
  check(
    /changed since it was installed/.test(String(steps.get("core_changed")?.detail)),
    "the changed version's refusal does not say why",
  );
  return problems;
}

export interface Sentinel {
  proc: ChildProcess;
  base: string;
  key: string;
  config: string;
  before: Buffer;
  program: string;
  digest: string;
  ino?: number;
}

const digestOf = (file: string) => createHash("sha256").update(readFileSync(file)).digest("hex");

export async function startSentinel(dir: string, from: string): Promise<Sentinel> {
  cpSync(from, dir, { recursive: true });
  const key = randomBytes(32).toString("hex");
  const config = join(dir, "config.json");
  writeFileSync(
    config,
    JSON.stringify({
      listen: "127.0.0.1:0",
      client_keys: [randomBytes(32).toString("hex")],
      management_key: key,
      credentials_dir: join(dir, "credentials"),
      packages: { dir: join(dir, "packages") },
    }),
    { mode: 0o600 },
  );
  const program = join(dir, PROGRAM);
  const proc = spawn(program, ["-config", config], { cwd: dir, stdio: ["ignore", "ignore", "pipe"] });
  const base = await new Promise<string>((resolve, reject) => {
    proc.once("exit", (code) => reject(new Error(`the sentinel core exited with ${code}`)));
    if (proc.stderr)
      createInterface({ input: proc.stderr }).on("line", (line) => {
        const m = /^pluxy: listening on (\S+)$/.exec(line);
        if (m?.[1]) resolve(m[1]);
      });
  });
  const before = readFileSync(config);
  return {
    proc,
    base,
    key,
    config,
    before,
    program,
    digest: digestOf(program),
    ino: process.platform === "win32" ? undefined : statSync(program).ino,
  };
}

export async function sentinelProblems(s: Sentinel, say: (line: string) => void): Promise<string[]> {
  const running = s.proc.exitCode === null && s.proc.signalCode === null;
  let status = 0;
  try {
    const r = await fetch(`${s.base}/v0/management/status`, {
      headers: { Authorization: `Bearer ${s.key}` },
    });
    status = r.status;
  } catch {}
  const kept = readFileSync(s.config).equals(s.before);
  const same = digestOf(s.program) === s.digest && (s.ino === undefined || statSync(s.program).ino === s.ino);
  say(
    `managed sentinel ${JSON.stringify({ alive: running, status, config_kept: kept, program_kept: same })}`,
  );
  const problems: string[] = [];
  if (!running || status !== 200) problems.push("the sentinel core did not survive the app");
  if (!kept) problems.push("the sentinel core's config changed");
  if (!same) problems.push("the sentinel core's program changed");
  return problems;
}

export async function stopSentinel(s: Sentinel) {
  if (s.proc.exitCode !== null || s.proc.signalCode !== null) return;
  const exited = new Promise((r) => s.proc.once("exit", r));
  s.proc.kill("SIGTERM");
  await exited;
}
