import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  connectInput,
  fresh,
  fromFile,
  pickerRows,
  ready,
  settingsNote,
  WINDOW_1M,
  WINDOW_DEFAULT,
  withCoreModels,
  withRoleModel,
  withRoleOneM,
} from "../src/claudeCodeForm";

describe("form from the file", () => {
  test("a file set up with no startup model keeps it empty; a file never set up starts at opus", () => {
    expect(fromFile({ state: "configured", startup_model: null }).startup).toBe("");
    expect(fromFile({ state: "needs-update", startup_model: null }).startup).toBe("");
    expect(fromFile({ state: "not-configured", startup_model: null }).startup).toBe("opus");
    expect(fromFile({ state: "configured", startup_model: "sonnet" }).startup).toBe("sonnet");
  });

  test("a refused file gives the fresh form", () => {
    expect(fromFile({ state: "refused", reason: "not JSON" })).toEqual(fresh());
  });

  test("an empty fable clears fable_1m on read-back", () => {
    expect(fromFile({ state: "not-configured", fable: "", fable_1m: true }).oneM.fable).toBe(false);
    expect(fromFile({ state: "configured", fable: "walk-model-2", fable_1m: true }).oneM.fable).toBe(true);
  });

  test("1M switches ignore empty fable and keep custom or manually set windows", () => {
    const base = fresh();
    expect(withRoleOneM(base, "fable", true)).toBe(base);

    const withFable = withRoleOneM(withRoleModel(base, "fable", "walk-model-2"), "fable", true);
    expect(withFable.oneM.fable).toBe(true);
    expect(withFable.window).toBe(WINDOW_1M);

    const cleared = withRoleModel(withFable, "fable", "");
    expect(cleared.oneM.fable).toBe(false);
    expect(cleared.window).toBe(WINDOW_DEFAULT);

    const typed = withRoleOneM({ ...base, window: 272000 }, "opus", true);
    expect(typed.oneM.opus).toBe(true);
    expect(typed.window).toBe(272000);

    const manual1M = withRoleModel({ ...base, window: WINDOW_1M }, "opus", "walk-model-2");
    expect(manual1M.window).toBe(WINDOW_1M);
  });
});

describe("apply allowed", () => {
  test("the fresh form can be applied", () => {
    expect(ready(fresh())).toBe(true);
  });

  test("opus, sonnet and haiku each need a model, not only [1m]", () => {
    for (const role of ["opus", "sonnet", "haiku"] as const) {
      for (const m of ["", " ", "[1m]", " [1M] ", "[1m][1m]"]) {
        const f = fresh();
        f.models[role] = m;
        expect(ready(f)).toBe(false);
      }
    }
    const f = fresh();
    f.models.fable = "";
    expect(ready(f)).toBe(true);
    f.models.fable = "[1m]";
    expect(ready(f)).toBe(false);
  });

  test("the startup and subagent models may be empty, never only [1m]", () => {
    const f = fresh();
    f.startup = "";
    f.subagent = "";
    expect(ready(f)).toBe(true);
    f.startup = "[1m]";
    expect(ready(f)).toBe(false);
    f.startup = "";
    f.subagent = "[1M]";
    expect(ready(f)).toBe(false);
  });

  test("the window and percentage are whole numbers in range", () => {
    for (const [window, pct, ok] of [
      [100000, 1, true],
      [1000000, 100, true],
      [400000.5, 90, false],
      [200000, 90.5, false],
      [99999, 90, false],
      [1000001, 90, false],
      [200000, 0, false],
      [200000, 101, false],
      [Number.NaN, 90, false],
    ] as const) {
      const f = fresh();
      f.window = window;
      f.pct = pct;
      expect(ready(f)).toBe(ok);
    }
  });
});

describe("models core chose", () => {
  const core = (models: Partial<Record<"opus" | "sonnet" | "haiku" | "fable", string>>, more = {}) => ({
    models: {
      opus: "claude-opus-5-5",
      sonnet: "claude-sonnet-5-5",
      haiku: "claude-haiku-5-5",
      fable: "",
      ...models,
    },
    startup_model: "opus",
    subagent_model: "",
    ...more,
  });

  test("the form takes the models core returns", () => {
    const next = withCoreModels(
      fresh(),
      core({ opus: "fake-gpt-1", sonnet: "fake-gpt-1", haiku: "fake-gpt-1" }),
    );
    expect(next.models).toEqual({ opus: "fake-gpt-1", sonnet: "fake-gpt-1", haiku: "fake-gpt-1", fable: "" });
    expect(next.startup).toBe("opus");
  });

  test("the start and subagent models core returns replace the form's", () => {
    const next = withCoreModels(fresh(), core({}, { startup_model: "sonnet [1m]", subagent_model: "haiku" }));
    expect([next.startup, next.subagent]).toEqual(["sonnet [1m]", "haiku"]);
  });

  test("a file without a window gets the one core returns, and keeps it as the default", () => {
    const next = withCoreModels(fresh(), core({}, { max_context_tokens: 272000 }));
    expect([next.window, withRoleOneM(next, "opus", true).window]).toEqual([272000, WINDOW_1M]);
    expect(withRoleOneM(withRoleOneM(next, "opus", true), "opus", false).window).toBe(272000);
  });

  test("a window in the file stays", () => {
    const f = { ...fresh(), window: 300000 };
    expect(withCoreModels(f, core({}, { max_context_tokens: 1000000 }), true).window).toBe(300000);
  });

  test("the form is the same object when core returns what it holds, spaces apart", () => {
    const f = withRoleModel(fresh(), "opus", " claude-opus-5-5 ");
    expect(withCoreModels(f, core({}))).toBe(f);
  });
});

describe("the settings file in the selected environment", () => {
  test("Claude Code's user settings are in the home of the WSL user, or ~ on this computer", () => {
    expect(settingsNote()).toBe("~/.claude/settings.json");
    expect(settingsNote("/home/alice")).toBe("/home/alice/.claude/settings.json");
    expect(settingsNote("/root")).toBe("/root/.claude/settings.json");
  });
});

describe("the /model picker", () => {
  const pool = [
    { id: "claude-opus-5-5", upstream: "claude-opus-5-5", extension: "pluxy/claude", accounts: ["a"] },
    {
      id: "gpt-6.2-sol",
      display_name: "GPT-6.2 Sol",
      upstream: "gpt-6.2-sol",
      extension: "pluxy/codex",
      accounts: ["b"],
    },
    { id: "grok-5", upstream: "grok-5", extension: "pluxy/xai", accounts: ["c"] },
    { id: "text-embedding-4", upstream: "x", extension: "pluxy/codex", accounts: ["b"], chat: false },
    { id: "has space", upstream: "x", extension: "pluxy/fake", accounts: ["d"] },
  ];
  test("lists the pool's models that Claude Code's own discovery leaves out, named by provider", () => {
    expect(pickerRows(pool)).toEqual([
      { model: "gpt-6.2-sol", label: "GPT-6.2 Sol", provider: "ChatGPT (Codex)" },
      { model: "grok-5", label: "grok-5", provider: "Grok (xAI)" },
    ]);
  });
  test("goes into the add-on's input only when the pool was read", () => {
    expect(connectInput(fresh(), undefined, pickerRows(pool)).picker).toHaveLength(2);
    expect("picker" in connectInput(fresh())).toBe(false);
  });
  test("sends only fields the add-on's apply operation declares", () => {
    const manifest = JSON.parse(
      readFileSync(join(import.meta.dir, "../../coding-tools/claude-code/pluxy-extension.json"), "utf8"),
    );
    const schema = manifest.app.operations.find((o: { id: string }) => o.id === "apply").input_schema;
    const input = connectInput(fresh(), "/home/me/.claude", pickerRows(pool));
    expect(Object.keys(input).filter((k) => !(k in schema.properties))).toEqual([]);
    const row = schema.properties.picker.items.properties;
    expect(input.picker?.flatMap((r) => Object.keys(r)).filter((k) => !(k in row))).toEqual([]);
  });
});
