import { describe, expect, test } from "bun:test";
import { stripJsonc } from "../kit/theme/jsonc";

const read = (text: string): unknown => JSON.parse(stripJsonc(text));

describe("stripJsonc", () => {
  test("drops line and block comments, a byte order mark and trailing commas", () => {
    const text = [
      "\uFEFF// a theme",
      "{",
      "  /* block, over",
      "     two lines */",
      '  "a": [1, 2, /* last */ ], // after',
      '  "b": { "c": true, // trailing',
      "  },",
      "}",
    ].join("\r\n");
    expect(read(text)).toEqual({ a: [1, 2], b: { c: true } });
  });

  test("leaves strings alone, escapes included", () => {
    const value = {
      url: "https://example.com/a",
      block: "/* not a comment */",
      commas: ",] ,}",
      quoted: 'say "// hi" \\',
      "key,}": "[",
    };
    expect(read(JSON.stringify(value))).toEqual(value);
    expect(read(`{ "a": "x\\\\", // c\n "b": "[", }`)).toEqual({ a: "x\\", b: "[" });
  });

  test("does not join the text on either side of a comment", () => {
    expect(() => read("[1/**/2]")).toThrow();
  });

  test("keeps what JSON with comments does not allow", () => {
    for (const text of ["[,]", "{,}", "[1,,]", '{ "a":, }', "{ /* open", '{ "a": "open }', "{ a: 1 }"]) {
      expect(() => read(text)).toThrow();
    }
  });
});
