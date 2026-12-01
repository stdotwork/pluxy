import { describe, expect, test } from "bun:test";
import { splitArgs } from "../kit/commandArgs";

const args = (text: string) => {
  const split = splitArgs(text);
  if (!("args" in split)) throw new Error(`not split: ${text}`);
  return split.args;
};

describe("splitting arguments as a shell splits words", () => {
  test("nothing, or only spaces, is no arguments", () => {
    expect(args("")).toEqual([]);
    expect(args("  \t ")).toEqual([]);
  });

  test("words split on any run of spaces and tabs", () => {
    expect(args("--slow 30")).toEqual(["--slow", "30"]);
    expect(args("  a \t b   c ")).toEqual(["a", "b", "c"]);
  });

  test("single quotes keep everything inside, backslashes too", () => {
    expect(args("'a b' c")).toEqual(["a b", "c"]);
    expect(args("'a\\b \"c\"'")).toEqual(['a\\b "c"']);
  });

  test("double quotes keep spaces, and a backslash escapes only a quote, a backslash, a dollar sign or a backtick", () => {
    expect(args('"a b" c')).toEqual(["a b", "c"]);
    expect(args('"say \\"hi\\""')).toEqual(['say "hi"']);
    expect(args('"a\\\\b"')).toEqual(["a\\b"]);
    expect(args('"\\$HOME \\`x\\`"')).toEqual(["$HOME `x`"]);
    expect(args('"a\\nb"')).toEqual(["a\\nb"]);
    expect(args("'$HOME' \"$HOME\"")).toEqual(["$HOME", "$HOME"]);
  });

  test("a backslash outside quotes escapes the next character", () => {
    expect(args("a\\ b c")).toEqual(["a b", "c"]);
    expect(args("\\'quoted\\'")).toEqual(["'quoted'"]);
    expect(args("a\\\\b")).toEqual(["a\\b"]);
  });

  test("quoted pieces join the word they touch", () => {
    expect(args("--name='Ada Lovelace'")).toEqual(["--name=Ada Lovelace"]);
    expect(args("a'b c'\"d e\"f")).toEqual(["ab cd ef"]);
  });

  test("empty quotes make an empty argument", () => {
    expect(args("\"\" a ''")).toEqual(["", "a", ""]);
    expect(args('a"" b')).toEqual(["a", "b"]);
  });

  test("an unclosed quote names the quote and gives no arguments", () => {
    expect(splitArgs("a 'b c")).toEqual({ unfinished: "'" });
    expect(splitArgs('a "b c')).toEqual({ unfinished: '"' });
    expect(splitArgs('"b \\')).toEqual({ unfinished: '"' });
    expect(splitArgs("it's")).toEqual({ unfinished: "'" });
  });

  test("a backslash with nothing after it is unfinished", () => {
    expect(splitArgs("a\\")).toEqual({ unfinished: "\\" });
  });

  test("a quote closed late still counts as closed", () => {
    expect(args("'a' 'b'")).toEqual(["a", "b"]);
  });
});
