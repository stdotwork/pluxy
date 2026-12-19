import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { PieceShape } from "../kit/api/pieces";
import { pieceData } from "../kit/extensions/pieces";

interface Case {
  name: string;
  shape: string;
  data: unknown;
  ok: boolean;
}

const SHAPES: readonly PieceShape[] = ["stat", "meters", "list", "chart", "annotations"];

function isShape(s: string): s is PieceShape {
  return SHAPES.some((shape) => shape === s);
}

function isCase(v: unknown): v is Case {
  return (
    typeof v === "object" &&
    v !== null &&
    "name" in v &&
    typeof v.name === "string" &&
    "shape" in v &&
    typeof v.shape === "string" &&
    "data" in v &&
    "ok" in v &&
    typeof v.ok === "boolean"
  );
}

const read: unknown = JSON.parse(
  readFileSync(join(import.meta.dir, "../../sdk/protocol/testdata/pieces.json"), "utf8"),
);
const cases = Array.isArray(read) ? read.filter(isCase) : [];

test("the shared cases are read", () => {
  expect(Array.isArray(read) && cases.length === read.length && cases.length > 0).toBe(true);
});

test("every piece core accepts, the panel draws", () => {
  const refused = cases.filter(
    (c) => c.ok && !(isShape(c.shape) && pieceData({ shape: c.shape, data: c.data })),
  );
  expect(refused.map((c) => c.name)).toEqual([]);
});
