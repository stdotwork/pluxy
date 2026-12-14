import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { type Case, connectInputFor } from "./connectInput";

const fixture = join(import.meta.dir, "../../internal/core/testdata/client-connect/cases.json");

describe("the input Connect sends Codex's add-on, as core builds it too", () => {
  const { cases: all } = JSON.parse(readFileSync(fixture, "utf8")) as { cases: Case[] };
  const cases = all.filter((c) => c.tool === "codex");
  test("the shared cases are there", () => expect(cases.length).toBeGreaterThan(0));
  for (const c of cases) {
    test(c.name, () => {
      const got = connectInputFor(c);
      expect(got.input).toEqual(c.input);
      if (c.import_input) expect(got.import_input).toEqual(c.import_input);
    });
  }
});
