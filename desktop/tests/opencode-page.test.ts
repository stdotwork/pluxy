import { describe, expect, test } from "bun:test";
import {
  attachmentDefault,
  heldOf,
  MODELS_MAX,
  metadataOf,
  modelInput,
  withModels,
} from "../src/opencodeForm";

describe("models", () => {
  const m = (id: string, name = "") => ({ id, name, attachment: false });

  test("imported models add only IDs not listed yet, once each", () => {
    expect(withModels([m("a")], [m("a"), m("b"), m("b")]).map((x) => x.id)).toEqual(["a", "b"]);
  });

  test("attachments start on for model names the old app knew take images", () => {
    expect(attachmentDefault("Claude-Sonnet-5-5")).toBe(true);
    expect(attachmentDefault("deepseek-v4")).toBe(false);
  });

  test("Connect needs a listed default and IDs the tool takes, and says every reason", () => {
    expect(heldOf([m("a"), m("b")], "b")).toEqual([]);
    expect(heldOf([], "")).toEqual(["none"]);
    expect(heldOf([m("a")], "b")).toEqual(["model"]);
    expect(heldOf([m("a#high")], "a#high")).toEqual(["text"]);
    expect(heldOf([m("x".repeat(241))], "x".repeat(241))).toEqual(["text"]);
    const many = Array.from({ length: MODELS_MAX + 1 }, (_, i) => m(`m${i}#`));
    expect(heldOf(many, "elsewhere")).toEqual(["too-many", "text", "model"]);
  });

  test("Connect is held for what the add-on refuses: control characters in an ID or a name, an ID listed twice once trimmed", () => {
    expect(heldOf([m(" a "), m("b")], "a")).toEqual([]);
    expect(heldOf([m("a\u0085b")], "a\u0085b")).toEqual(["text"]);
    expect(heldOf([m("a", "A\u0007")], "a")).toEqual(["text"]);
    expect(heldOf([m("a", "A\u009f")], "a")).toEqual(["text"]);
    expect(heldOf([m("a", "x".repeat(241))], "a")).toEqual(["text"]);
    expect(heldOf([m("a"), m("a ")], "a")).toEqual(["twice"]);
  });
});

describe("model metadata", () => {
  const served = (extra: object) => ({
    id: "big",
    upstream: "big",
    extension: "pluxy/codex",
    accounts: ["a"],
    ...extra,
  });

  test("an imported model carries its limits, reasoning and effort levels as core sends them", () => {
    expect(
      metadataOf(
        served({
          context_length: 400000,
          max_output_tokens: 128000,
          capabilities: { reasoning: true, reasoning_levels: ["none", "low", "high", "xhigh", "auto"] },
        }),
      ),
    ).toEqual({
      limit: { context: 400000, output: 128000 },
      reasoning: true,
      efforts: ["low", "high", "xhigh"],
    });
    expect(metadataOf(served({ context_length: 32000, capabilities: { reasoning: false } }))).toEqual({
      reasoning: false,
    });
    expect(metadataOf(served({}))).toEqual({});
  });

  test("importing again fills a listed model's metadata and keeps its name and attachments", () => {
    const have = [{ id: "big", name: "Mine", attachment: false }];
    const found = [{ id: "big", name: "Big", attachment: true, reasoning: true, efforts: ["high"] }];
    const rows = withModels(have, found);
    expect(rows).toEqual([
      { id: "big", name: "Mine", attachment: false, reasoning: true, efforts: ["high"] },
    ]);
    expect(rows.map(modelInput)).toEqual([
      { id: "big", name: "Mine", attachment: false, reasoning: true, efforts: ["high"] },
    ]);
  });
});
