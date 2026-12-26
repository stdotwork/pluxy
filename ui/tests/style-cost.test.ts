import { expect, test } from "bun:test";
import { Glob } from "bun";

const WIDE =
  /(^|[\s,>~+(])(:root|html|body|main|\.shell|\.frame|\.frame-body|\.main|\.content)([.[#][^\s,>~+(:]*)*:has\(/;

test("no rule searches the whole page with :has(), which would restyle all of it whenever a row is added", async () => {
  const wide: string[] = [];
  for (const root of ["kit", "panel", "../desktop/src"]) {
    const dir = new URL(`../${root}/`, import.meta.url).pathname;
    for await (const file of new Glob("**/*.css").scan(dir)) {
      const lines = (await Bun.file(dir + file).text()).split("\n");
      for (const [i, line] of lines.entries()) if (WIDE.test(line)) wide.push(`${root}/${file}:${i + 1}`);
    }
  }
  expect(wide).toEqual([]);
  for (const rule of [
    ':root:has(.shell[data-frame="phone"]) {',
    "  .content:has(> .x) {",
    ".a .main:has(b),",
  ])
    expect(WIDE.test(rule)).toBe(true);
  for (const rule of [".frame-body > .b-header:has(.x) {", ".content-x:has(a) {", ".b-dialog:has(.x) {"])
    expect(WIDE.test(rule)).toBe(false);
});
