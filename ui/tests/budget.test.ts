import { afterAll, expect, test } from "bun:test";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { measured } from "../perf/budget";

const folder = mkdtempSync(join(tmpdir(), "pluxy-budget-"));
afterAll(() => rmSync(folder, { recursive: true }));

test("what the page links counts as the first load, and what comes later only in the total", () => {
  writeFileSync(
    join(folder, "index.html"),
    '<script src="/panel/a.js"></script><link href="/panel/a.css"><link data-later="/panel/b.css">',
  );
  for (const name of ["a.js", "a.css", "b.css", "c.js", "f.woff2"]) writeFileSync(join(folder, name), name);
  const { files, firstKB, totalKB } = measured(folder);
  expect(
    files
      .filter((f) => f.first)
      .map((f) => f.name)
      .sort(),
  ).toEqual(["a.css", "a.js", "index.html"]);
  expect(totalKB).toBeGreaterThan(firstKB);
});
