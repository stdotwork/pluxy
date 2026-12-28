import { describe, expect, test } from "bun:test";
import { type Command as ExtensionCommand, isCommandOutput } from "../kit/api";
import { arrange, extensionCommands, MAX_PER_GROUP, pageCommands, rank } from "../kit/commands";
import { buildNav } from "../kit/nav";
import { corePages } from "../kit/pages/core";

const count: ExtensionCommand = {
  name: "example-count",
  summary: "Counts to a number, one line at a time.",
  usage: "[--slow] [--json] [n]",
  package: "pluxy/example-count",
  package_title: "Example count",
  timeout_seconds: 600,
};
const pages = pageCommands(buildNav(corePages()));
const everything = [...pages, ...extensionCommands([count])];
const idsOf = (groups: ReturnType<typeof arrange>) => groups.map((g) => g.id);

describe("a command from an extension in the palette", () => {
  test("its label is the command's name; its hint, the package's title and the summary; its keywords, the package's ID and title", () => {
    const [item] = extensionCommands([count]);
    expect(item).toMatchObject({
      kind: "extension",
      label: "example-count",
      hint: "Example count · Counts to a number, one line at a time.",
      keywords: ["pluxy/example-count", "Example count"],
      extension: count,
    });
    expect(item?.suggested).toBeUndefined();
    expect(item?.href).toBeUndefined();
  });

  test("two packages' commands of one name are two items", () => {
    const items = extensionCommands([count, { ...count, package: "acme/other", package_title: "Other" }]);
    expect(new Set(items.map((c) => c.id)).size).toBe(2);
  });

  test("it is found by its name, a word of its name, its package's title or ID, or its summary", () => {
    const [item] = extensionCommands([count]);
    if (!item) throw new Error("no item");
    for (const typed of ["count", "example-count", "example", "pluxy/example", "one line", "counts to"])
      expect(rank(typed, item)).toBeDefined();
    expect(rank("nothing like it", item)).toBeUndefined();
  });

  test("it sits in a group of its own, after the others, when the typed text matches", () => {
    const groups = arrange("count", everything, []);
    expect(idsOf(groups)).toContain("extensions");
    expect(groups.find((g) => g.id === "extensions")?.items.map((c) => c.label)).toEqual(["example-count"]);
    expect(groups.find((g) => g.id === "pages")?.items.some((c) => c.kind === "extension")).toBe(false);
  });

  test("a name that is the better match puts its group first", () => {
    const groups = arrange("example-count", everything, []);
    expect(idsOf(groups)[0]).toBe("extensions");
  });

  test("it is not among the suggestions of an empty query", () => {
    for (const typed of ["", "   "]) {
      const groups = arrange(typed, everything, []);
      expect(idsOf(groups)).not.toContain("extensions");
      expect(groups.flatMap((g) => g.items).some((c) => c.kind === "extension")).toBe(false);
    }
  });

  test("a group of many says how many more there are", () => {
    const many = Array.from({ length: MAX_PER_GROUP + 3 }, (_, i) => ({ ...count, name: `tool-${i}` }));
    const group = arrange("tool", extensionCommands(many), []).find((g) => g.id === "extensions");
    expect(group?.items).toHaveLength(MAX_PER_GROUP);
    expect(group?.more).toBe(3);
  });

  test("with none, there is no group", () => {
    expect(idsOf(arrange("count", [...pages, ...extensionCommands([])], []))).not.toContain("extensions");
  });
});

describe("the lines of a streamed run", () => {
  test("each kind is read as the API sends it, and anything else is refused", () => {
    expect(isCommandOutput({ type: "start" })).toBe(true);
    expect(isCommandOutput({ type: "start", package: "p", command: "c" })).toBe(true);
    expect(isCommandOutput({ type: "out", text: "1\n" })).toBe(true);
    expect(isCommandOutput({ type: "err" })).toBe(true);
    expect(isCommandOutput({ type: "exit" })).toBe(true);
    expect(isCommandOutput({ type: "exit", code: 3 })).toBe(true);
    expect(
      isCommandOutput({ type: "error", error: { code: "extension_timeout", message: "too long" } }),
    ).toBe(true);
    for (const bad of [
      null,
      "out",
      {},
      { type: "other" },
      { type: "start", package: 3 },
      { type: "start", command: null },
      { type: "error", error: { message: "unknown" } },
      { type: "error", error: { code: 3, message: "unknown" } },
      { type: "out", text: 3 },
      { type: "exit", code: "3" },
      { type: "error" },
      { type: "error", error: {} },
      { type: "error", error: { message: 3 } },
    ])
      expect(isCommandOutput(bad)).toBe(false);
  });
});
