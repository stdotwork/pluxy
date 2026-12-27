import { expect, test } from "bun:test";
import { KitContext, useKit } from "../../ui/kit/ui";
import { CodexPage } from "../src/codex";
import { channel, later, mount, settle } from "./pageHarness";

const model = {
  slug: "gpt-6.1-sol",
  display_name: "Sol",
  description: "",
  context_window: 272000,
  max_context_window: 272000,
  effective_context_window_percent: null,
  auto_compact_token_limit: null,
  reasoning: ["low", "high"],
  default_reasoning: "low",
  input_modalities: ["text"],
  visible: true,
  tool_search: false,
};
const read = {
  targets: ["config.toml", "pluxy-model-catalog.json", "auth.json"].map((file) => {
    const target = `/home/me/.codex/${file}`;
    return { selected: target, target, link: null };
  }),
  applied: false,
  settings: {
    state: "not-configured",
    key_set: false,
    provider: null,
    model: model.slug,
    profile: null,
    agents: { enabled: true, max_threads: null, model: "", effort: "", interrupt: true },
    models: [{ ...model, edited: [] }],
    approval_model: "",
  },
};

const refresh = (description: string) => ({
  models: [
    {
      ...model,
      upstream: model.slug,
      non_codex: false,
      display_name: "New",
      description,
      context_window: 300000,
      max_context_window: 400000,
      reasoning: ["low"],
    },
  ],
  missing: [],
});

function Page(props: { pending?: Promise<void> }) {
  const kit = useKit();
  const api = {
    ...kit.api,
    codexModels: async () => {
      await props.pending;
      return { status: 200, body: { models: [{ slug: model.slug, non_codex: false }] } };
    },
  };
  return (
    <KitContext.Provider value={{ ...kit, api }}>
      <CodexPage />
    </KitContext.Provider>
  );
}

test("Codex keeps edits before and during repeated imports while refreshing untouched fields", async () => {
  const delayed = later();
  let next: unknown = delayed.promise;
  const ch = channel({ ops: { import: () => next } });
  const page = await mount(() => <Page />, ch.invoke);
  ch.pending()?.answer(read);
  await settle();
  await page.open("Sol gpt-6.1-sol");
  await page.type("Display name", "Custom");
  await page.click("Import models from pluxy");
  await page.type("Context window", "150000");
  await page.select("Default reasoning level", "high");
  delayed.give(refresh("first"));
  await settle();
  expect(
    ["Display name", "Context window", "Most context", "Default reasoning level", "Description"].map(
      page.shown,
    ),
  ).toEqual(["Custom", "150000", "272000", "high", "first"]);
  next = refresh("second");
  await page.click("Import models from pluxy");
  await page.click("Connect Codex");
  const apply = ch.writes.find((w) => w.op === "apply");
  expect(apply?.input.models).toEqual([
    {
      ...model,
      upstream: model.slug,
      non_codex: false,
      display_name: "Custom",
      context_window: 150000,
      default_reasoning: "high",
      description: "second",
    },
  ]);
});

test("a failed Codex import releases file actions and keeps the form for retry", async () => {
  const delayed = later();
  const ch = channel({ ops: { import: () => delayed.promise } });
  const page = await mount(() => <Page />, ch.invoke);
  ch.pending()?.answer(read);
  await settle();
  await page.open("Sol gpt-6.1-sol");
  await page.type("Display name", "Custom");
  await page.click("Import models from pluxy");
  expect(page.canPress("Read this file")).toBe(false);
  expect(page.canPress("Connect Codex")).toBe(false);
  expect(page.text()).not.toContain("Answer the confirmation window");
  delayed.give(new Error("Import failed"));
  await settle();
  expect(page.text()).toContain("Import failed");
  expect(page.shown("Display name")).toBe("Custom");
  expect(page.canPress("Read this file")).toBe(true);
  expect(page.canPress("Connect Codex")).toBe(true);
  expect(page.canPress("Import models from pluxy")).toBe(true);
});

test("leaving Codex during an account read does not start a native import", async () => {
  const wait = later<void>();
  const ch = channel({ ops: { import: () => refresh("late") } });
  const page = await mount(() => <Page pending={wait.promise} />, ch.invoke);
  ch.pending()?.answer(read);
  await settle();
  await page.click("Import models from pluxy");
  await page.leave();
  wait.give();
  await settle();
  expect(ch.writes.some((w) => w.op === "import")).toBe(false);
});
