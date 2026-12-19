import { expect, test } from "bun:test";
import { type SseFrame, sseParser } from "../panel/sse";

function parse(chunks: string[]): SseFrame[] {
  const frames: SseFrame[] = [];
  const parser = sseParser((f) => frames.push(f));
  for (const chunk of chunks) parser.push(chunk);
  return frames;
}

const STREAM =
  'id: 0\nevent: ready\ndata: {"id":0,"type":"ready"}\n\n: keep-alive\n\nid: 7\nevent: package.changed\ndata: {"id":7}\n\n';

test("frames come out with their event, id and data", () => {
  expect(parse([STREAM])).toEqual([
    { event: "ready", data: '{"id":0,"type":"ready"}', id: "0" },
    { event: "package.changed", data: '{"id":7}', id: "7" },
  ]);
});

test("a frame split at any byte gives the same frames", () => {
  const whole = parse([STREAM]);
  for (let cut = 1; cut < STREAM.length; cut++) {
    expect(parse([STREAM.slice(0, cut), STREAM.slice(cut)])).toEqual(whole);
  }
  expect(parse([...STREAM])).toEqual(whole);
});

test("CRLF and bare CR line ends read like LF, also when the pair is split between chunks", () => {
  const whole = parse([STREAM]);
  for (const end of ["\r\n", "\r"]) {
    const text = STREAM.replaceAll("\n", end);
    expect(parse([text])).toEqual(whole);
    for (let cut = 1; cut < text.length; cut++) {
      expect(parse([text.slice(0, cut), text.slice(cut)])).toEqual(whole);
    }
  }
});

test("comments and keep-alives make no frame, and a frame with no data is dropped", () => {
  expect(parse([": keep-alive\n\n: again\n\nevent: x\n\nid: 3\n\n"])).toEqual([]);
});

test("several data lines join with a newline, one leading space is dropped, and a missing event is message", () => {
  expect(parse(["data:  two\ndata: lines\n\n"])).toEqual([
    { event: "message", data: " two\nlines", id: undefined },
  ]);
});

test("a frame not yet ended by a blank line is held back", () => {
  const frames: SseFrame[] = [];
  const parser = sseParser((f) => frames.push(f));
  parser.push("event: a\ndata: 1\n");
  expect(frames).toEqual([]);
  parser.push("\n");
  expect(frames).toEqual([{ event: "a", data: "1", id: undefined }]);
});
