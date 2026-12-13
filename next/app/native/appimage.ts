import { spawnSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import {
  closeSync,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  readSync,
  renameSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";

export interface Pin {
  cache: string;
  url: string;
  sha256: string;
}

const TAG = "20251108";
const ASSET = "runtime-x86_64";
export const RUNTIME: Pin = {
  cache: `type2-runtime-${TAG}-${ASSET}`,
  url: `https://github.com/AppImage/type2-runtime/releases/download/${TAG}/${ASSET}`,
  sha256: "2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d",
};

const APP_RUN = `#!/bin/sh
echo "pluxy-appimage-smoke arg=$1 appimage=\${APPIMAGE:+set} appdir=$APPDIR"
`;

export const RUNTIME_AARCH64: Pin = {
  cache: `type2-runtime-${TAG}-runtime-aarch64`,
  url: `https://github.com/AppImage/type2-runtime/releases/download/${TAG}/runtime-aarch64`,
  sha256: "00cbdfcf917cc6c0ff6d3347d59e0ca1f7f45a6df1a428a0d6d8a78664d87444",
};

const sha256 = (data: Uint8Array) => createHash("sha256").update(data).digest("hex");

/** GitHub's release downloads now and then refuse a request that a second try passes (403 and 429 from rate
 * limiting, 5xx from the CDN). */
export interface Retry {
  backoffMs: readonly number[];
  budgetMs: number;
  attemptMs: number;
}

const RETRY: Retry = { backoffMs: [1_000, 2_000, 4_000, 8_000], budgetMs: 60_000, attemptMs: 20_000 };

const retryable = (status: number) => status === 403 || status === 429 || status >= 500;

export async function downloadPinned(pin: Pin, retry: Retry = RETRY): Promise<Uint8Array> {
  const started = Date.now();
  const tries: string[] = [];
  for (let attempt = 0; ; attempt++) {
    const signal = AbortSignal.timeout(
      Math.max(1, Math.min(retry.attemptMs, retry.budgetMs - (Date.now() - started))),
    );
    let bytes: Uint8Array | undefined;
    let failure = "";
    let again = true;
    try {
      const response = await fetch(pin.url, { signal });
      if (response.ok) bytes = new Uint8Array(await response.arrayBuffer());
      else {
        failure = `HTTP ${response.status}`;
        again = retryable(response.status);
      }
    } catch (e) {
      failure = e instanceof Error ? e.message : String(e);
    }
    if (bytes) {
      const got = sha256(bytes);
      if (got !== pin.sha256) throw new Error(`${pin.url} has SHA-256 ${got}, not the pinned ${pin.sha256}`);
      return bytes;
    }
    tries.push(`attempt ${attempt + 1}: ${failure}`);
    const wait = retry.backoffMs[attempt];
    if (!again || wait === undefined || Date.now() - started + wait >= retry.budgetMs) {
      throw new Error(`downloading ${pin.url} failed (${tries.join("; ")})`);
    }
    await Bun.sleep(wait);
  }
}

export async function pinnedBytes(pin: Pin, retry?: Retry): Promise<Uint8Array> {
  const dir = join(process.env.XDG_CACHE_HOME ?? join(homedir(), ".cache"), "pluxy-app-native");
  mkdirSync(dir, { recursive: true });
  const file = join(dir, pin.cache);
  if (existsSync(file)) {
    const cached = new Uint8Array(readFileSync(file));
    if (sha256(cached) === pin.sha256) return cached;
  }
  rmSync(file, { force: true });

  const bytes = await downloadPinned(pin, retry);
  const part = `${file}.${randomUUID()}`;
  writeFileSync(part, bytes, { flag: "wx", mode: 0o600 });
  renameSync(part, file);
  return bytes;
}

export async function runtimeBytes(): Promise<Uint8Array> {
  if (process.platform !== "linux" || process.arch !== "x64") {
    throw new Error(`the AppImage smoke test needs Linux on x86_64, not ${process.platform} ${process.arch}`);
  }
  return pinnedBytes(RUNTIME);
}

export async function buildSmokeAppImage(dir: string): Promise<string> {
  return packAppImage(dir, "smoke.AppImage", { AppRun: Buffer.from(APP_RUN) });
}

export async function packAppImage(
  dir: string,
  name: string,
  files: Record<string, string | Uint8Array>,
): Promise<string> {
  const runtime = await runtimeBytes();
  const appDir = join(dir, "AppDir");
  mkdirSync(appDir, { recursive: true });
  for (const [path, from] of Object.entries(files)) {
    mkdirSync(dirname(join(appDir, path)), { recursive: true });
    writeFileSync(join(appDir, path), typeof from === "string" ? readFileSync(from) : from, { mode: 0o755 });
  }
  const image = join(dir, `${name.replace(/\.AppImage$/, "")}.squashfs`);
  const made = spawnSync(
    "mksquashfs",
    [appDir, image, "-root-owned", "-noappend", "-no-progress", "-quiet", "-comp", "gzip"],
    { encoding: "utf8" },
  );
  if (made.status !== 0) {
    throw new Error(`mksquashfs (package squashfs-tools) exited with ${made.status}: ${made.stderr}`);
  }
  const appImage = join(dir, name);
  writeFileSync(appImage, Buffer.concat([runtime, readFileSync(image)]), { mode: 0o755 });
  return appImage;
}

/** An ELF file is an AppImage of type 2 when `AI\x02` follows at offset 8 (the AppImage specification's
 * magic; type 1 has `AI\x01`). */
export function appImageHeader(path: string): { hex: string; elf: boolean; type?: number } {
  const bytes = Buffer.alloc(16);
  const fd = openSync(path, "r");
  try {
    readSync(fd, bytes, 0, 16, 0);
  } finally {
    closeSync(fd);
  }
  const elf = bytes.subarray(0, 4).equals(Buffer.from([0x7f, 0x45, 0x4c, 0x46]));
  const ai = bytes[8] === 0x41 && bytes[9] === 0x49;
  return { hex: bytes.toString("hex"), elf, ...(elf && ai ? { type: bytes[10] } : {}) };
}

/** A FUSE mount is `.mount_…`. */
export function smokeProblem(output: string, nonce: string): string | undefined {
  const m = /^pluxy-appimage-smoke arg=(\S*) appimage=(\S*) appdir=(\S*)$/m.exec(output);
  if (!m) return `its output has no marker line: ${JSON.stringify(output)}`;
  if (m[1] !== nonce) return `its marker carries ${JSON.stringify(m[1])}, not the nonce ${nonce}`;
  if (m[2] !== "set") return "the runtime did not set APPIMAGE";
  if (!m[3]?.includes("/appimage_extracted_")) return `it ran from ${m[3]}, not from a folder it extracted`;
  return undefined;
}
