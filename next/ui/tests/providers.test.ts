import { expect, test } from "bun:test";
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { suggestionFits } from "../kit/extensions/applies";
import { MAIN_KINDS } from "../kit/pages/setup.helpers";
import { hasMark, providerAccount, providerName, providerPhrase, providerPools } from "../kit/parts";

const EXTENSIONS = join(import.meta.dir, "../../extensions");

test("each provider extension that ships with pluxy is titled as the panel names it", () => {
  const ids = [
    "claude",
    "codex",
    "gemini",
    "openai-compatible",
    "xai",
    "antigravity",
    "devin",
    "kimi",
    "meta",
  ];
  for (const id of ids) {
    const file = join(EXTENSIONS, id, "pluxy-extension.json");
    expect(existsSync(file)).toBe(true);
    const manifest: { title: string } = JSON.parse(readFileSync(file, "utf8"));
    expect([id, manifest.title]).toEqual([id, providerName(`pluxy/${id}`)]);
  }
});

test("a provider has one name wherever it is shown: kinds, accounts and phrases come from the same table", () => {
  const other = MAIN_KINDS.find((kind) => kind.id === "pluxy/openai-compatible");
  expect(other).toEqual({
    id: "pluxy/openai-compatible",
    title: "Other service",
    phrase: "another service",
    account: "account for another service",
  });
  expect(providerName("pluxy/openai-compatible")).toBe("Other service");
  expect(providerPhrase("acme/openai-compatible")).toBe("another service");
  expect(providerAccount("pluxy/claude")).toBe("Claude account");
  expect(providerName("pluxy/codex")).toBe("ChatGPT (Codex)");
  expect(providerName("acme/some-new-thing")).toBe("Some new thing");
  expect(providerPools("pluxy/openai-compatible")).toBe(false);
  expect(providerPools("pluxy/claude")).toBe(true);
  expect(hasMark("pluxy/openai-compatible")).toBe(true);
  expect(hasMark("pluxy/claude")).toBe(true);
  expect(hasMark("acme/some-new-thing")).toBe(false);
});

test("an extension is suggested for an account only when it applies to it", () => {
  const key = suggestionFits({ provider: "openai-compatible", hasQuota: false });
  expect(key("pluxy/quota-history")).toBe(false);
  expect(key("pluxy/cache-keeper")).toBe(false);
  expect(key("quota-history")).toBe(false);
  expect(key("acme/anything-else")).toBe(true);
  const claude = suggestionFits({ provider: "claude", hasQuota: true });
  expect(claude("pluxy/quota-history")).toBe(true);
  expect(claude("pluxy/cache-keeper")).toBe(true);
  const codex = suggestionFits({ provider: "codex", hasQuota: true });
  expect(codex("pluxy/cache-keeper")).toBe(false);
  expect(codex("pluxy/quota-history")).toBe(true);
});
