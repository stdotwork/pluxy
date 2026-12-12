import { describe, expect, test } from "bun:test";
import { byUrl, connectInput, connectInputByUrl, fresh, fromFile } from "../src/codexForm";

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
      remote_compaction: true,
      agents,
      models: [],
      approval_model: "a",
      catalog_by: "file",
    });
    expect(f).toEqual({ model: "", approval: "a", compaction: true, agents, models: [] });
  });

  test("connectInput includes create_folder only when a folder is to be made", () => {
    const f = fresh();
    expect("create_folder" in connectInput(f)).toBe(false);
    expect(connectInput(f, "/home/me/.codex").create_folder).toBe("/home/me/.codex");
    expect("create_folder" in connectInputByUrl(f)).toBe(false);
    expect(connectInputByUrl(f, "/home/me/.codex").create_folder).toBe("/home/me/.codex");
  });

  test("the catalog is by URL only when the add-on says so for a file it could read", () => {
    expect(byUrl(undefined)).toBe(false);
    expect(byUrl({ state: "refused", reason: "x" })).toBe(false);
    const read = (catalog_by: "url" | "file") => ({
      state: "not-configured" as const,
      key_set: false,
      provider: null,
      model: null,
      profile: null,
      remote_compaction: false,
      agents: fresh().agents,
      models: [],
      approval_model: "",
      catalog_by,
    });
    expect(byUrl(read("url"))).toBe(true);
    expect(byUrl(read("file"))).toBe(false);
  });
});
