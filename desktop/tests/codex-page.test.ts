import { describe, expect, test } from "bun:test";
import { connectInput, fresh, fromFile, type Model, withAccountModels } from "../src/codexForm";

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

  const model = (slug: string, more: Partial<Model> = {}): Model => ({
    slug,
    display_name: slug,
    description: "",
    context_window: 272000,
    max_context_window: 272000,
    effective_context_window_percent: null,
    auto_compact_token_limit: null,
    reasoning: ["low"],
    default_reasoning: "low",
    input_modalities: ["text"],
    visible: true,
    tool_search: false,
    ...more,
  });

  test("a second import updates a new model and preserves a legacy model without edit markers", () => {
    const form = { ...fresh(), models: [model("legacy", { display_name: "Mine" })] };
    const first = withAccountModels(form, [model("new"), model("legacy")], []);
    const second = withAccountModels(
      first,
      [model("new", { display_name: "Latest" }), model("legacy", { display_name: "Changed" })],
      [],
    );
    expect(second.models.map((m) => m.display_name)).toEqual(["Latest", "Mine"]);
  });

  test("the account's models come first, with their entries, and the person's edits stay", () => {
    const form = {
      ...fresh(),
      models: [
        model("mine"),
        model("gpt-6.1-sol", {
          context_window: 100,
          visible: false,
          edited: ["visible"],
          system_prompt: "Be brief.",
        }),
      ],
    };
    const entry = { slug: "gpt-6.1-sol", multi_agent_version: "v2" };
    const next = withAccountModels(
      form,
      [model("gpt-new"), model("gpt-6.1-sol", { reasoning: ["low", "high"] })],
      [
        { slug: "gpt-6.1-sol", non_codex: false, entry },
        { slug: "gpt-new", non_codex: true, entry },
      ],
    );
    expect(next.models.map((m) => m.slug)).toEqual(["gpt-new", "gpt-6.1-sol", "mine"]);
    expect(next.models[0]?.entry).toBeUndefined();
    expect(next.models[1]).toMatchObject({
      context_window: 272000,
      visible: false,
      reasoning: ["low", "high"],
      system_prompt: "Be brief.",
      entry,
    });
    expect(connectInput(next).models[1]).toMatchObject({ entry });
  });
});
