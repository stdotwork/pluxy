import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, expect, onTestFinished, test, vi } from "vitest";
import { adaptContextForModule } from "../extensions/codex-stream.ts";
import { MODELS_CACHE_FILE_NAME, resolveMappedModels } from "../extensions/lib.ts";

vi.mock("@earendil-works/pi-coding-agent", () => ({}));
afterEach(() => {
	vi.unstubAllGlobals();
});

test("a legacy stream respects removal of its last tool and a later replacement", () => {
	const tool = { name: "lookup", description: "Look up an item", parameters: { type: "object", properties: {} } };
	const remove = { role: "system", content: "", toolsRemoved: [{ name: tool.name }], timestamp: 1 };
	const user = { role: "user", content: "Hello", timestamp: 2 };
	const context = { tools: [tool], messages: [remove, user] };
	const legacy = adaptContextForModule(context, false);
	expect(legacy.tools).toBeUndefined();
	expect(legacy.messages).toEqual([user]);
	expect(adaptContextForModule(context, true).messages).toEqual([remove, user]);

	const replacement = { ...tool, description: "Find an item" };
	const add = { role: "system", content: "", toolsAdded: [replacement], timestamp: 3 };
	expect(adaptContextForModule({ ...context, messages: [remove, user, add] }, false).tools).toEqual([replacement]);
});

const base = "https://models.invalid";
const key = randomUUID();

async function seed() {
	const dir = mkdtempSync(join(tmpdir(), "pi-models-"));
	onTestFinished(() => rmSync(dir, { force: true, recursive: true }));
	const path = join(dir, MODELS_CACHE_FILE_NAME);
	const refresh = () => resolveMappedModels(dir, base, key, { forceRefresh: true, replaceCache: true });
	vi.stubGlobal("fetch", async () => Response.json({ models: [{ slug: "gpt-example", display_name: "Example" }] }));
	const initial = await refresh();
	expect(initial.loaded.models.map((model) => model.id)).toEqual(["gpt-example"]);
	return { dir, path, refresh };
}

test.each([
	"{",
	"{}",
	"null",
	'{"models":{}}',
	'{"data":[{}]}',
	'[{"id":"ok"},null]',
])("invalid catalog %s fails refresh and leaves the previous cache usable", async (body) => {
	const { dir, path, refresh } = await seed();
	const before = readFileSync(path, "utf8");
	vi.stubGlobal(
		"fetch",
		async () => new Response(body, { status: 200, headers: { "Content-Type": "application/json" } }),
	);
	await expect(refresh()).rejects.toThrow(/catalog/);
	expect(readFileSync(path, "utf8")).toBe(before);
	const cached = await resolveMappedModels(dir, base, key);
	expect(cached.fromCache).toBe(true);
	expect(cached.loaded.models.map((model) => model.id)).toEqual(["gpt-example"]);
});

test.each([
	"[]",
	'{"models":[]}',
	'{"data":[]}',
])("an explicit empty catalog %s replaces the previous cache", async (body) => {
	const { dir, refresh } = await seed();
	vi.stubGlobal("fetch", async () => new Response(body, { status: 200 }));
	expect(await refresh()).toMatchObject({ fromCache: false, loaded: { models: [] } });
	expect(await resolveMappedModels(dir, base, key)).toMatchObject({ fromCache: true, loaded: { models: [] } });
});
