import { afterEach, describe, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { gunzipSync } from "node:zlib";
import { setArchive } from "../native/set-archive";
import { setDigest } from "../native/update-cases";

const dirs: string[] = [];
afterEach(() => {
  for (const d of dirs.splice(0)) rmSync(d, { recursive: true, force: true });
});

function tempDir(): string {
  const d = mkdtempSync(join(tmpdir(), "pluxy-set-archive-"));
  dirs.push(d);
  return d;
}

function tarEntries(gz: Buffer): string[] {
  const tar = gunzipSync(gz);
  const names: string[] = [];
  let off = 0;
  while (off + 512 <= tar.length) {
    const block = tar.subarray(off, off + 512);
    if (block.every((b) => b === 0)) break;
    const name = block.subarray(0, 100).toString("utf8").replace(/\0.*$/, "");
    const prefix = block.subarray(345, 500).toString("utf8").replace(/\0.*$/, "");
    const size = parseInt(block.subarray(124, 136).toString("latin1").replace(/\0.*$/, "").trim(), 8) || 0;
    names.push(prefix ? `${prefix}/${name}` : name);
    off += 512 + Math.ceil(size / 512) * 512;
  }
  return names;
}

function writeFolder(dir: string, withUninstaller: boolean) {
  mkdirSync(join(dir, "bundled"), { recursive: true });
  mkdirSync(join(dir, "app-tools"), { recursive: true });
  writeFileSync(join(dir, "bundled", "index.json"), '{"packages":{}}');
  writeFileSync(join(dir, "app-tools", "index.json"), '{"registry_version":0,"packages":{}}');
  writeFileSync(join(dir, "pluxy.exe"), "core");
  writeFileSync(join(dir, "pluxy-app-test.exe"), "app");
  if (withUninstaller) writeFileSync(join(dir, "uninstall.exe"), "uninst");
}

describe("setArchive and setDigest", () => {
  test("packs bundled, app-tools, pluxy.exe, the app binary, and uninstall.exe when present", () => {
    const portable = tempDir();
    writeFolder(portable, false);
    const portableEntries = tarEntries(setArchive(portable, "pluxy-app-test.exe"));
    expect(portableEntries).toEqual([
      "bundled/",
      "bundled/index.json",
      "app-tools/",
      "app-tools/index.json",
      "pluxy.exe",
      "pluxy-app-test.exe",
    ]);

    const nsis = tempDir();
    writeFolder(nsis, true);
    const nsisEntries = tarEntries(setArchive(nsis, "pluxy-app-test.exe"));
    expect(nsisEntries).toEqual([
      "bundled/",
      "bundled/index.json",
      "app-tools/",
      "app-tools/index.json",
      "pluxy.exe",
      "pluxy-app-test.exe",
      "uninstall.exe",
    ]);
  });

  test("hashes app-tools and changes digest when app-tools or uninstall.exe changes", () => {
    const dir = tempDir();
    writeFolder(dir, true);
    const withUninst = setDigest(dir, "pluxy-app-test.exe", true);
    const withoutUninst = setDigest(dir, "pluxy-app-test.exe", false);
    expect(withUninst).not.toBe(withoutUninst);
    expect(setDigest(dir, "pluxy-app-test.exe")).toBe(withUninst);

    writeFileSync(join(dir, "app-tools", "index.json"), '{"registry_version":0,"packages":{"a":{}}}');
    expect(setDigest(dir, "pluxy-app-test.exe", true)).not.toBe(withUninst);
    expect(setDigest(dir, "pluxy-app-test.exe", false)).not.toBe(withoutUninst);
  });
});
