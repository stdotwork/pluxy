import { expect, test } from "bun:test";
import type { ServedModel } from "../../ui/kit/api";
import { KitContext, useKit } from "../../ui/kit/ui";
import { OpenCodePage } from "../src/opencode";
import { channel, mount, settle } from "./pageHarness";

for (const [condition, capabilities] of [
  ["unknown", undefined],
  ["vision only", { vision: true }],
  ["disabled", { reasoning: false }],
] as const) {
  test(`OpenCode imports a model again with reasoning ${condition}`, async () => {
    const id = "gpt-6.1-sol";
    const served: ServedModel = {
      id,
      upstream: id,
      extension: "pluxy/codex",
      accounts: ["a"],
      capabilities: { reasoning: true, reasoning_levels: ["high"] },
    };
    function Page() {
      const kit = useKit();
      const api = { ...kit.api, servedModels: async () => ({ status: 200, body: { models: [served] } }) };
      return (
        <KitContext.Provider value={{ ...kit, api }}>
          <OpenCodePage />
        </KitContext.Provider>
      );
    }
    const ch = channel();
    const page = await mount(() => <Page />, ch.invoke);
    const target = "/home/me/.config/opencode/opencode.jsonc";
    ch.pending()?.answer({
      targets: [{ target, selected: target, link: null }],
      applied: false,
      config: { state: "not-configured", model: null, key_set: false, models: [] },
    });
    await settle();
    await page.click("Import models from pluxy");
    await page.type("Display name", "Sol");
    await page.select("Default model", id);
    served.capabilities = capabilities;
    await page.click("Import models from pluxy");
    await page.click("Connect OpenCode");
    const apply = ch.writes.find((w) => w.op === "apply");
    expect(apply?.input.models).toEqual([
      {
        id,
        name: "Sol",
        attachment: false,
        ...(condition === "disabled" ? { reasoning: false } : { reasoning: true, efforts: ["high"] }),
      },
    ]);
  });
}
