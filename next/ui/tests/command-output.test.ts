import { describe, expect, test } from "bun:test";
import { append, emptyOutput, MAX_CHARS, MAX_LINES, type Output, stripAnsi } from "../kit/commandOutput";

const ESC = "\u001b";
const shown = (o: Output) => o.lines.map((l) => `${l.stream}:${l.text}`);

describe("stripping terminal escapes", () => {
  test("colour, erase-line and cursor sequences go", () => {
    expect(stripAnsi(`${ESC}[31mred${ESC}[0m ${ESC}[1;32mgreen${ESC}[39;49m`)).toBe("red green");
    expect(stripAnsi(`a${ESC}[2K${ESC}[1Gb${ESC}[?25l`)).toBe("ab");
  });

  test("titles and links go, with either terminator", () => {
    expect(stripAnsi(`${ESC}]0;a title\u0007text`)).toBe("text");
    expect(stripAnsi(`${ESC}]8;;https://example.com${ESC}\\link${ESC}]8;;${ESC}\\`)).toBe("link");
  });

  test("two-character escapes and stray control characters go; tabs and newlines stay", () => {
    expect(stripAnsi(`a${ESC}7b${ESC}cc\u0007d\u0000e\tf\ng`)).toBe("abcde\tf\ng");
  });

  test("carriage returns go, so CRLF is a plain newline", () => {
    expect(stripAnsi("one\r\ntwo\r")).toBe("one\ntwo");
  });

  test("text with no escapes is untouched, whatever its script", () => {
    expect(stripAnsi("naïve — 日本語 [31m not an escape")).toBe("naïve — 日本語 [31m not an escape");
  });
});

describe("collecting output", () => {
  test("lines are assembled across chunks and kept in the order they arrived", () => {
    let o = append(emptyOutput, "out", "1\n2");
    o = append(o, "out", "3\n4\n");
    expect(shown(o)).toEqual(["out:1", "out:23", "out:4"]);
    expect(o.lines.map((l) => l.ended)).toEqual([true, true, true]);
  });

  test("the two streams stay apart, each line carrying its own", () => {
    let o = append(emptyOutput, "out", "1\n");
    o = append(o, "err", "usage: x\n");
    o = append(o, "out", "2\n");
    expect(shown(o)).toEqual(["out:1", "err:usage: x", "out:2"]);
  });

  test("a blank line is a line, and text with no newline waits as an open line", () => {
    const o = append(emptyOutput, "out", "a\n\nb");
    expect(shown(o)).toEqual(["out:a", "out:", "out:b"]);
    expect(o.lines.map((l) => l.ended)).toEqual([true, true, false]);
  });

  test("an escape split across chunks is held until it is whole, then dropped", () => {
    let o = append(emptyOutput, "out", `ok ${ESC}[3`);
    expect(shown(o)).toEqual(["out:ok "]);
    o = append(o, "out", "1mred\n");
    expect(shown(o)).toEqual(["out:ok red"]);
    o = append(o, "out", `${ESC}`);
    o = append(o, "out", "[0m!\n");
    expect(shown(o)).toEqual(["out:ok red", "out:!"]);
  });

  test("a held escape on one stream does not catch the other, and is finished by its own stream", () => {
    let o = append(emptyOutput, "out", `a${ESC}[3`);
    o = append(o, "err", "e\n");
    o = append(o, "out", "1mb\n");
    expect(shown(o)).toEqual(["out:a", "err:e", "out:b"]);
  });
});

describe("keeping the output bounded", () => {
  test("past MAX_LINES the earliest lines go and the output says so", () => {
    let o = emptyOutput;
    for (let i = 1; i <= MAX_LINES + 5; i++) o = append(o, "out", `${i}\n`);
    expect(o.lines).toHaveLength(MAX_LINES);
    expect(o.lines[0]?.text).toBe("6");
    expect(o.lines.at(-1)?.text).toBe(String(MAX_LINES + 5));
    expect(o.dropped).toBe(true);
  });

  test("under the bounds nothing is dropped", () => {
    let o = emptyOutput;
    for (let i = 1; i <= MAX_LINES; i++) o = append(o, "out", `${i}\n`);
    expect(o.lines).toHaveLength(MAX_LINES);
    expect(o.dropped).toBe(false);
  });

  test("past MAX_CHARS whole lines go from the front", () => {
    const line = `${"x".repeat(1023)}\n`;
    let o = emptyOutput;
    for (let i = 0; i < 1100; i++) o = append(o, "out", line);
    const chars = o.lines.reduce((sum, l) => sum + l.text.length + 1, 0);
    expect(chars).toBeLessThanOrEqual(MAX_CHARS);
    expect(chars).toBeGreaterThan(MAX_CHARS - 1100);
    expect(o.dropped).toBe(true);
  });

  test("one line longer than MAX_CHARS keeps its end", () => {
    const o = append(emptyOutput, "out", `${"a".repeat(MAX_CHARS)}END`);
    expect(o.lines).toHaveLength(1);
    expect(o.lines[0]?.text.length).toBeLessThan(MAX_CHARS);
    expect(o.lines[0]?.text.endsWith("END")).toBe(true);
    expect(o.dropped).toBe(true);
  });

  test("the earlier output is kept in an output that was handed over, since each step makes a new one", () => {
    const before = append(emptyOutput, "out", "1\n");
    append(before, "out", "2\n");
    expect(shown(before)).toEqual(["out:1"]);
  });
});
