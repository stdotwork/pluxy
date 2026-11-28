// The Claude Code page's form logic (src/claudeCodeForm.ts): the form it fills from
// the tool's read-back, and when Apply is allowed.
import { describe, expect, test } from "bun:test";
import {
  bestServed,
  fresh,
  fromFile,
  ready,
  settingsNote,
  WINDOW_1M,
  WINDOW_DEFAULT,
  withRoleModel,
  withRoleOneM,
  withServedModels,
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

describe("the settings file in the selected environment", () => {
  test("Claude Code's user settings are in the home of the WSL user, or ~ on this computer", () => {
    expect(settingsNote()).toBe("~/.claude/settings.json");
    expect(settingsNote("/home/alice")).toBe("/home/alice/.claude/settings.json");
    expect(settingsNote("/root")).toBe("/root/.claude/settings.json");
  });
});

describe("models pluxy serves", () => {
  test("the best served model is a Claude one when there is one (Opus first), else the first chat model", () => {
    expect(bestServed([])).toBeUndefined();
    expect(bestServed(["fake-gpt-1", "fake-gpt-mini"])).toBe("fake-gpt-1");
    expect(bestServed(["text-embedding-3", "gpt-image-2", "fake-gpt-1"])).toBe("fake-gpt-1");
    expect(bestServed(["text-embedding-3"])).toBeUndefined();
    expect(bestServed(["gpt-6.1-sol", "claude-sonnet-5-5", "claude-opus-5-5"])).toBe("claude-opus-5-5");
    expect(bestServed(["gpt-6.1-sol", "claude-haiku-5-5", "claude-sonnet-5-5"])).toBe("claude-sonnet-5-5");
  });

  test("Claude Code's own names that no account serves are replaced by the best served model", () => {
    const next = withServedModels(fresh(), ["fake-gpt-1", "fake-gpt-mini"]);
    expect(next.models).toEqual({ opus: "fake-gpt-1", sonnet: "fake-gpt-1", haiku: "fake-gpt-1", fable: "" });
    expect(next.startup).toBe("opus");
  });

  test("the form is left as it is when an account serves one of its models, or nothing is served", () => {
    const f = fresh();
    expect(withServedModels(f, ["claude-sonnet-5-5", "fake-gpt-1"])).toBe(f);
    expect(withServedModels(f, [])).toBe(f);
    expect(withServedModels(f, ["text-embedding-3"])).toBe(f);
  });
});
