import { afterAll, expect, test } from "bun:test";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { measured } from "../perf/budget";

const folder = mkdtempSync(join(tmpdir(), "pluxy-budget-"));
afterAll(() => rmSync(folder, { recursive: true }));

test("the budget counts packed files once at their delivered size under the linked name", () => {
  const html =
    '<script src="/panel/a.js"></script><link href="/panel/a.css"><link data-later="/panel/b.css">';
  const script = Bun.gzipSync(Buffer.from("alert(1);".repeat(200)), { level: 0 });
  const later = Bun.gzipSync(Buffer.from("body { color: red; }".repeat(200)));
  writeFileSync(join(folder, "index.html"), html);
  writeFileSync(join(folder, "a.js.gz"), script);
  writeFileSync(join(folder, "a.css"), "body{}");
  writeFileSync(join(folder, "b.css.gz"), later);
  writeFileSync(join(folder, "c.js"), "log()");
  writeFileSync(join(folder, "f.woff2"), "font");
  const { files, firstKB, totalKB } = measured(folder);
  expect(
    files
      .filter((f) => f.first)
      .map((f) => f.name)
      .sort(),
  ).toEqual(["a.css", "a.js", "index.html"]);
  const first = html.length + script.length + "body{}".length;
  expect(firstKB * 1024).toBe(first);
  expect(totalKB * 1024).toBe(first + later.length + "log()".length + "font".length);
});
