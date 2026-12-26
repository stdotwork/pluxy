import { expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createWindowsProfile } from "../native/profile";

for (const existing of ["Local", "Roaming"]) {
  test(`Windows setup refuses an existing ${existing} profile before creating either folder`, () => {
    const root = mkdtempSync(join(tmpdir(), "pluxy-profile-"));
    try {
      const dir = join(root, "Roaming", "app");
      const webview = join(root, "Local", "app");
      const prior = join(root, existing, "app");
      mkdirSync(prior, { recursive: true });
      const marker = join(prior, "marker");
      writeFileSync(marker, "keep");
      expect(() => createWindowsProfile(dir, webview)).toThrow(`${prior} exists`);
      expect(readFileSync(marker, "utf8")).toBe("keep");
      expect(existsSync(prior === dir ? webview : dir)).toBe(false);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });
}
