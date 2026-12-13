import { describe, expect, test } from "bun:test";
import { connectInput, fresh, fromFile } from "../src/codexForm";

describe("form from the files", () => {
  test("files Codex would not take give the fresh form", () => {
    expect(fromFile({ state: "refused", reason: "the file is not TOML" })).toEqual(fresh());
  });

  test("files read back fill the form", () => {
    const agents = { enabled: false, max_threads: 6, model: "m", effort: "low", interrupt: false };
    const f = fromFile({
      state: "configured",
      key_set: true,
      provider: "pluxy",
      model: null,
      profile: null,
      agents,
      models: [],
      approval_model: "a",
    });
    expect(f).toEqual({ model: "", approval: "a", agents, models: [] });
  });

  test("connectInput includes create_folder only when a folder is to be made", () => {
    const f = fresh();
    expect("create_folder" in connectInput(f)).toBe(false);
    expect(connectInput(f, "/home/me/.codex").create_folder).toBe("/home/me/.codex");
  });

  test("connectInput sends no remote compaction, catalog kind or provider", () => {
    const sent = connectInput(fresh());
    for (const k of ["remote_compaction", "catalog", "provider"]) expect(k in sent).toBe(false);
  });
});
