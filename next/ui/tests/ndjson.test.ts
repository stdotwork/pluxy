import { expect, test } from "bun:test";
import { ndjsonParser } from "../panel/ndjson";

function parse(chunks: string[], maxLine?: number) {
  const got: unknown[] = [];
  const parser = ndjsonParser((v) => got.push(v), maxLine);
  const fits = chunks.map((c) => parser.push(c));
  parser.end();
  return { got, fits };
}

test("each line is one value, across chunks cut anywhere", () => {
  const whole = '{"type":"start"}\n{"type":"out","text":"1\\n"}\n{"type":"exit"}\n';
  for (const at of [1, 7, 20, whole.length - 2]) {
    expect(parse([whole.slice(0, at), whole.slice(at)]).got).toEqual([
      { type: "start" },
      { type: "out", text: "1\n" },
      { type: "exit" },
    ]);
  }
});

test("blank lines and lines that are not JSON are skipped", () => {
  expect(parse(['\n{"a":1}\nnot json\n  \n{"b":2}\n']).got).toEqual([{ a: 1 }, { b: 2 }]);
});

test("a last line with no newline is read when the stream ends", () => {
  expect(parse(['{"a":1}\n{"b":2}']).got).toEqual([{ a: 1 }, { b: 2 }]);
});

test("a line longer than the bound says so while it is still unfinished", () => {
  expect(parse(["12345", "67890"], 8).fits).toEqual([true, false]);
  expect(parse(['{"a":1}\n12345678'], 8).fits).toEqual([true]);
});
