import { afterAll, beforeAll, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import defaultTheme from "../themes/default.json";
import terminal from "../themes/terminal.json";
import { setup, stubStyleSheets } from "./themeHarness";

const fixture = (name: string) => readFileSync(join(import.meta.dir, "fixtures", name), "utf8");
const nightfallText = fixture("t3-docs-nightfall.json");
const nightfall = JSON.parse(nightfallText) as Record<string, unknown>;
const dawn = JSON.parse(fixture("t3-short-variants-css.json")) as Record<string, unknown>;
const CANVAS = "--app-theme-canvas";

let restoreSheets = () => {};
beforeAll(() => {
  restoreSheets = stubStyleSheets();
});
afterAll(() => restoreSheets());

async function until(check: () => boolean) {
  for (let i = 0; i < 500 && !check(); i++) await new Promise((r) => setTimeout(r, 1));
  expect(check()).toBe(true);
}

const applied = (kept: Map<string, string>) =>
  JSON.parse(kept.get("applied-theme") ?? "{}") as { id?: string };

test("starts in the theme last applied, then follows core's", async () => {
  const s = setup({ "applied-theme": JSON.stringify({ id: "t3/nightfall", file: nightfall }) });
  s.core.current = "pluxy/terminal";
  const themes = s.state();
  expect(themes.current.theme.id).toBe("t3/nightfall");
  expect(themes.resolved.variables[CANVAS]).toBeString();
  expect(s.core.calls).toEqual([]);

  themes.connect();
  await until(() => themes.current.theme.id === "pluxy/terminal");
  expect(themes.resolved.variables[CANVAS]).toBeUndefined();
  expect(applied(s.kept).id).toBe("pluxy/terminal");
  expect(s.core.count("PUT /theme")).toBe(0);
});

test("follows core to a stored theme by reading its file, and to the default when core holds none", async () => {
  const s = setup();
  s.core.files.set("t3/dawn-and-dusk", dawn);
  s.core.current = "t3/dawn-and-dusk";
  const themes = s.state();
  expect(themes.current.theme.id).toBe("pluxy/default");
  themes.connect();
  await until(() => themes.current.theme.id === "t3/dawn-and-dusk");
  expect(s.core.count("GET /themes/t3/dawn-and-dusk")).toBe(1);
  expect(themes.listed.map((l) => l.id)).toEqual(["pluxy/default", "pluxy/terminal", "t3/dawn-and-dusk"]);

  s.core.current = "t3/gone";
  await themes.refresh();
  expect(themes.current.theme.id).toBe("pluxy/default");
  expect(s.core.current).toBe("t3/gone");
});

test("a file the reader refuses never reaches core", async () => {
  const s = setup();
  const themes = s.state();
  themes.connect();
  await until(() => s.core.count("GET /themes") === 1);
  expect(await themes.addTheme("{ not json")).toEqual({ error: "the file is not JSON" });
  expect(await themes.addTheme(JSON.stringify({ name: "No colours", appearance: "dark" }))).toEqual({
    error: expect.any(String),
  });
  expect(await themes.addTheme(JSON.stringify({ ...defaultTheme }))).toEqual({
    error:
      '"id" is pluxy/default, a built-in theme\'s ID. Change "id" in the file to your own, such as my/default, and add it again',
  });
  expect(s.core.calls.filter((c) => c.startsWith("PUT"))).toEqual([]);
  expect(themes.current.theme.id).toBe("pluxy/default");
});

test("adds a theme as it was given, turns it on, exports it and removes it", async () => {
  const s = setup();
  const themes = s.state();
  themes.connect();
  expect(await themes.addTheme(nightfallText)).toEqual({ replaced: false });
  expect(s.core.files.get("t3/nightfall")).toEqual(nightfall);
  expect(s.core.current).toBe("t3/nightfall");
  expect(themes.current.theme.id).toBe("t3/nightfall");
  expect(themes.resolved.variables[CANVAS]).toBeString();
  expect(applied(s.kept).id).toBe("t3/nightfall");

  const file = themes.exportFile();
  expect(file.name).toBe("nightfall.json");
  expect(JSON.parse(file.text)).toEqual(nightfall);

  expect(await themes.select("pluxy/terminal")).toBeUndefined();
  expect(s.core.current).toBe("pluxy/terminal");
  expect(JSON.parse(themes.exportFile().text)).toMatchObject({
    version: 1,
    id: "terminal",
    name: terminal.name,
    appearance: "dark",
    css: terminal.css,
    pluxy: { id: "pluxy/terminal", tokens: terminal.tokens, layout: terminal.layout },
  });

  expect(await themes.select("t3/nightfall")).toBeUndefined();
  expect(await themes.removeTheme("t3/nightfall")).toBeUndefined();
  expect(s.core.files.size).toBe(0);
  expect(themes.current.theme.id).toBe("pluxy/default");
  expect(themes.listed.map((l) => l.id)).toEqual(["pluxy/default", "pluxy/terminal"]);
});

test("adding a different file under a stored theme's ID says it replaced that theme", async () => {
  const s = setup();
  const themes = s.state();
  themes.connect();
  expect(await themes.addTheme(nightfallText)).toEqual({ replaced: false });
  const other = { ...nightfall, description: "a different file" };
  expect(await themes.addTheme(JSON.stringify(other))).toEqual({ replaced: true });
  expect(s.core.files.get("t3/nightfall")).toEqual(other);
  expect(await themes.addTheme(JSON.stringify(other))).toEqual({ replaced: false });
  expect(themes.listed.map((l) => l.id)).toEqual(["pluxy/default", "pluxy/terminal", "t3/nightfall"]);
});

test("a theme core refuses is not added, and the theme that was on stays", async () => {
  const s = setup();
  const themes = s.state();
  themes.connect();
  expect(await themes.select("pluxy/terminal")).toBeUndefined();
  s.core.instead = (method, path) =>
    method === "PUT" && path.startsWith("/themes/")
      ? { status: 422, error: { code: "refused", message: "at most 64 themes can be stored" } }
      : undefined;
  expect(await themes.addTheme(nightfallText)).toEqual({ error: "at most 64 themes can be stored" });
  expect(themes.current.theme.id).toBe("pluxy/terminal");
  expect(themes.listed.map((l) => l.id)).toEqual(["pluxy/default", "pluxy/terminal"]);
  expect(applied(s.kept).id).toBe("pluxy/terminal");
});

test("a theme core cannot turn on goes back to the one before, and so does a failed removal", async () => {
  const s = setup();
  s.core.files.set("t3/nightfall", nightfall);
  const themes = s.state();
  themes.connect();
  await until(() => themes.listed.length === 3);
  s.core.instead = (method, path) => (method === "PUT" && path === "/theme" ? { status: 0 } : undefined);
  expect(await themes.select("t3/nightfall")).toBe(
    "cannot reach pluxy; check that it is running and the address is right, then try again",
  );
  expect(themes.current.theme.id).toBe("pluxy/default");
  expect(applied(s.kept).id).toBe("pluxy/default");

  s.core.instead = () => undefined;
  expect(await themes.select("t3/nightfall")).toBeUndefined();
  s.core.instead = (method) => (method === "DELETE" ? { status: 500 } : undefined);
  expect(await themes.removeTheme("t3/nightfall")).toBe("pluxy returned HTTP 500; check Logs and try again");
  expect(themes.current.theme.id).toBe("t3/nightfall");
});

test("themes kept in prefs by an earlier version go to core once", async () => {
  const s = setup({
    theme: "t3/nightfall",
    themes: JSON.stringify([nightfallText, "{ not a theme"]),
    choices: JSON.stringify({ appearance: "dark" }),
  });
  const themes = s.state();
  expect(themes.current.theme.id).toBe("t3/nightfall");

  themes.connect();
  await until(() => !s.kept.has("themes"));
  await themes.refresh();
  expect([...s.core.files.keys()]).toEqual(["t3/nightfall"]);
  expect(s.core.current).toBe("t3/nightfall");
  expect(s.kept.has("theme")).toBe(false);
  expect(themes.current.theme.id).toBe("t3/nightfall");
  expect(themes.problem).toBeUndefined();
  expect(themes.choices.appearance).toBe("dark");
  expect(s.kept.has("choices")).toBe(true);

  const puts = s.core.calls.filter((c) => c.startsWith("PUT")).length;
  s.state().connect();
  await until(() => s.core.count("GET /themes") >= 3);
  expect(s.core.calls.filter((c) => c.startsWith("PUT")).length).toBe(puts);
});

test("old themes core refuses stay in prefs, and the next start stores them", async () => {
  const refused = { ...dawn, name: "Refused By Core" };
  const imported = JSON.stringify([nightfallText, JSON.stringify(refused)]);
  const s = setup({ theme: "t3/refused-by-core", themes: imported });
  s.core.instead = (method, path) =>
    method === "PUT" && path === "/themes/t3/refused-by-core"
      ? { status: 422, error: { code: "refused", message: "at most 64 themes can be stored" } }
      : undefined;
  const themes = s.state();
  themes.connect();
  await until(() => s.core.count("GET /themes") === 2);

  expect([...s.core.files.keys()]).toEqual(["t3/nightfall"]);
  expect(s.core.count("PUT /themes/t3/refused-by-core")).toBe(1);
  expect(s.kept.get("themes")).toBe(imported);
  expect(s.kept.get("theme")).toBe("t3/refused-by-core");
  expect(themes.problem).toBeUndefined();

  s.core.instead = () => undefined;
  s.state().connect();
  await until(() => !s.kept.has("themes"));
  expect([...s.core.files.keys()].sort()).toEqual(["t3/nightfall", "t3/refused-by-core"]);
  expect(s.core.count("PUT /themes/t3/nightfall")).toBe(1);
  expect(s.kept.has("theme")).toBe(false);
  expect(s.core.current).toBe("t3/refused-by-core");
});

test("old prefs stay when core cannot be reached, for the next time", async () => {
  const s = setup({ theme: "pluxy/terminal", themes: JSON.stringify([nightfallText]) });
  s.core.instead = () => ({ status: 0 });
  const themes = s.state();
  themes.connect();
  await until(() => themes.problem !== undefined);
  expect(themes.problem).toBe(
    "cannot reach pluxy; check that it is running and the address is right, then try again",
  );
  expect(s.kept.has("themes")).toBe(true);
  expect(themes.current.theme.id).toBe("pluxy/terminal");
});

test("re-reads core's themes when the window gets focus or shows again, and stops when told", async () => {
  const s = setup();
  const themes = s.state();
  const stop = themes.connect();
  await until(() => s.core.count("GET /themes") === 1);
  expect(themes.current.theme.id).toBe("pluxy/default");

  s.core.files.set("t3/nightfall", nightfall);
  s.core.current = "t3/nightfall";
  s.win.dispatchEvent(new Event("focus"));
  await until(() => themes.current.theme.id === "t3/nightfall");
  expect(themes.listed.map((l) => l.id)).toContain("t3/nightfall");

  s.core.files.set("t3/dawn-and-dusk", dawn);
  s.doc.dispatchEvent(new Event("visibilitychange"));
  await until(() => themes.listed.length === 4);
  expect(themes.current.theme.id).toBe("t3/nightfall");
  await themes.loadFiles();
  expect(themes.listed.find((l) => l.id === "t3/dawn-and-dusk")?.offered?.theme.appearance).toBe("both");

  const reads = s.core.count("GET /themes");
  s.doc.visibilityState = "hidden";
  s.doc.dispatchEvent(new Event("visibilitychange"));
  await new Promise((r) => setTimeout(r, 5));
  expect(s.core.count("GET /themes")).toBe(reads);

  s.doc.visibilityState = "visible";
  stop();
  s.win.dispatchEvent(new Event("focus"));
  await new Promise((r) => setTimeout(r, 5));
  expect(s.core.count("GET /themes")).toBe(reads);
});

test("follows the theme that is on when its file is replaced by one of the same length", async () => {
  const s = setup();
  s.core.files.set("t3/nightfall", nightfall);
  s.core.current = "t3/nightfall";
  const themes = s.state();
  themes.connect();
  await until(() => themes.current.theme.id === "t3/nightfall");
  const before = themes.resolved.variables[CANVAS];
  expect(before).toBeString();

  const swapped = { ...nightfall, canvas: "#1a1b27" };
  expect(JSON.stringify(swapped).length).toBe(JSON.stringify(nightfall).length);
  s.core.files.set("t3/nightfall", swapped);
  s.win.dispatchEvent(new Event("focus"));
  await themes.refresh();
  expect(themes.resolved.variables[CANVAS]).not.toBe(before);
  expect((JSON.parse(s.kept.get("applied-theme") ?? "{}") as { file: { canvas: string } }).file.canvas).toBe(
    "#1a1b27",
  );
});

test("reads the file of the theme that is on when the window gets focus, and repaints nothing when it is the same", async () => {
  const s = setup();
  s.core.files.set("t3/nightfall", nightfall);
  s.core.current = "t3/nightfall";
  const themes = s.state();
  themes.connect();
  await until(() => themes.current.theme.id === "t3/nightfall");
  const painted = themes.resolved;
  const reads = s.core.count("GET /themes/t3/nightfall");

  s.win.dispatchEvent(new Event("focus"));
  await themes.refresh();
  expect(s.core.count("GET /themes/t3/nightfall")).toBe(reads + 1);
  expect(themes.resolved).toBe(painted);
});

test("a stored file the reader refuses is listed with the reason and cannot be turned on", async () => {
  const s = setup();
  s.core.files.set("me/broken", { name: "Broken" });
  const themes = s.state();
  themes.connect();
  await until(() => themes.listed.length === 3);
  await themes.loadFiles();
  const broken = themes.listed.find((l) => l.id === "me/broken");
  expect(broken?.problem).toBeString();
  expect(await themes.select("me/broken")).toBe(broken?.problem);
  expect(themes.current.theme.id).toBe("pluxy/default");
  expect(s.core.count("PUT /theme")).toBe(0);
});

test("a stored file the reader refuses that core has on is named apart from a failed read, and can be removed", async () => {
  const s = setup();
  s.core.files.set("pluxy/terminal-copy", terminal);
  s.core.files.set("me/broken", { name: "Broken" });
  s.core.current = "me/broken";
  const themes = s.state();
  themes.connect();
  await until(() => themes.unusable !== undefined);
  expect(themes.problem).toBeUndefined();
  expect(themes.unusable).toEqual({
    id: "me/broken",
    problem: themes.listed.find((l) => l.id === "me/broken")?.problem ?? "",
  });
  expect(themes.unusable?.problem).toStartWith("the file is not a theme file.");
  expect(themes.current.theme.id).toBe("pluxy/default");

  await themes.refresh();
  expect(themes.unusable?.id).toBe("me/broken");
  expect(await themes.removeTheme("me/broken")).toBeUndefined();
  expect(themes.unusable).toBeUndefined();
  expect(s.core.files.has("me/broken")).toBe(false);
  expect(s.core.current).toBe("");
  expect(themes.listed.map((l) => l.id)).not.toContain("me/broken");

  s.core.current = "pluxy/terminal-copy";
  s.core.instead = (method, path) =>
    method === "GET" && path === "/themes/pluxy/terminal-copy" ? { status: 0 } : undefined;
  await themes.refresh();
  expect(themes.unusable).toBeUndefined();
  expect(themes.problem).toBeString();
});

test("a theme core no longer stores says so when picked, leaves the list, and counts as removed", async () => {
  const s = setup();
  s.core.files.set("t3/nightfall", nightfall);
  s.core.files.set("t3/dawn", dawn);
  const themes = s.state();
  themes.connect();
  await until(() => themes.listed.length === 4);

  s.core.files.clear();
  expect(await themes.select("t3/nightfall")).toBe("core does not store this theme any more");
  expect(themes.listed.map((l) => l.id)).toEqual(["pluxy/default", "pluxy/terminal", "t3/dawn"]);
  expect(themes.current.theme.id).toBe("pluxy/default");
  expect(s.core.count("PUT /theme")).toBe(0);

  expect(await themes.removeTheme("t3/dawn")).toBeUndefined();
  expect(themes.listed.map((l) => l.id)).toEqual(["pluxy/default", "pluxy/terminal"]);
});

test("a key core refuses signs the person out when they act, not when the state reads by itself", async () => {
  const s = setup();
  s.core.files.set("t3/nightfall", nightfall);
  const themes = s.state();
  let signedOut = 0;
  themes.connect(() => signedOut++);
  await until(() => themes.listed.length === 3);

  s.core.instead = () => ({ status: 401 });
  s.win.dispatchEvent(new Event("focus"));
  await until(() => themes.problem !== undefined);
  await themes.loadFiles();
  expect(signedOut).toBe(0);
  expect(themes.current.theme.id).toBe("pluxy/default");

  expect(await themes.select("pluxy/terminal")).toBeDefined();
  expect(signedOut).toBe(1);
});

test("the plan badge pick is kept on this device and read back", () => {
  const s = setup();
  s.state().set({ plans: "ink" });
  expect(JSON.parse(s.kept.get("choices") ?? "{}")).toMatchObject({ plans: "ink" });
  const again = s.state();
  expect(again.choices.plans).toBe("ink");
  expect(again.resolved.tokens["tier.look"]).toBe("ink");
});

test("clearing the plan badge pick removes it, here and for the next ThemeState", () => {
  const s = setup();
  s.state().set({ plans: "metal" });
  const themes = s.state();
  expect(themes.choices.plans).toBe("metal");
  themes.set({ plans: undefined });
  expect("plans" in themes.choices).toBe(false);
  expect(themes.resolved.tokens["tier.look"]).toBe("accent");
  expect(JSON.parse(s.kept.get("choices") ?? "{}")).not.toHaveProperty("plans");
  expect(s.state().choices.plans).toBeUndefined();
});

test("a VS Code theme is added as the T3 Code file it turns into", async () => {
  const s = setup();
  const themes = s.state();
  themes.connect();
  const text = '{ "name": "Reef", "type": "dark", "colors": { "editor.background": "#101820", }, } // mine';
  expect(await themes.addTheme(text)).toEqual({ replaced: false });
  expect(s.core.current).toBe("vscode/reef");
  expect(s.core.files.get("vscode/reef")).toMatchObject({
    version: 1,
    name: "Reef",
    appearance: "dark",
    colors: { canvas: "#101820" },
  });
  expect(themes.resolved.variables[CANVAS]).toBeString();
  expect(JSON.parse(themes.exportFile().text)).toEqual(s.core.files.get("vscode/reef"));
  expect(await themes.addTheme(text)).toEqual({ replaced: false });
});

test("light or dark, plan badges, density and layout follow core, so a second window shows the same", async () => {
  const s = setup();
  s.core.appearance = {
    theme: "",
    mode: "dark",
    plans: "metal",
    density: "0.8",
    layout: { list: "cards", nav: "rail" },
    saved: true,
  };
  const themes = s.state();
  expect(themes.choices.appearance).toBe("system");
  themes.connect();
  await until(() => themes.choices.appearance === "dark");
  expect(themes.choices.plans).toBe("metal");
  expect(themes.choices.density).toBe("0.8");
  expect(themes.choices.layout).toEqual({ list: "cards", nav: "rail" });
  expect(s.core.patches).toEqual([]);

  const other = setup();
  other.core.appearance = s.core.appearance;
  const second = other.state();
  second.connect();
  await until(() => second.choices.appearance === "dark");
  expect(second.choices).toEqual(themes.choices);
});

test("choices made while reading appearance survive in this window and on core", async () => {
  const s = setup();
  Object.assign(s.core.appearance, { saved: true, mode: "dark", layout: { list: "table" } });
  const started = Promise.withResolvers<void>();
  const read = Promise.withResolvers<void>();
  const call = s.host.call;
  s.host.call = async (method, path, body) => {
    if (method === "GET" && path === "/appearance") {
      started.resolve();
      await read.promise;
    }
    return call(method, path, body);
  };
  const themes = s.state();
  themes.connect();
  await started.promise;
  themes.set({ appearance: "light" });
  themes.setLayout("list", "cards");
  read.resolve();
  await until(() => s.core.patches.length === 2);
  expect(s.core.appearance.mode).toBe("light");
  expect(s.core.appearance.layout).toEqual({ list: "cards" });
  expect(themes.choices.appearance).toBe("light");
  expect(themes.choices.layout).toEqual({ list: "cards" });
});

test("a change is sent to core, and CSS stays in this window", async () => {
  const s = setup();
  const themes = s.state();
  themes.connect();
  await until(() => s.core.count("GET /appearance") === 1);

  themes.set({ appearance: "light", plans: "ink" });
  themes.setLayout("list", "cards");
  themes.set({ css: "body { margin: 0 }" });
  await until(() => s.core.patches.length === 2);
  expect(s.core.appearance.mode).toBe("light");
  expect(s.core.appearance.plans).toBe("ink");
  expect(s.core.appearance.layout).toEqual({ list: "cards" });
  expect(JSON.stringify(s.core.patches)).not.toContain("margin");

  themes.resetLayout();
  await until(() => s.core.patches.length === 3);
  expect(s.core.appearance.layout).toEqual({});
  expect(themes.choices.css).toBe("body { margin: 0 }");
});

test("what this window chose before core kept it moves to core once", async () => {
  const s = setup({ choices: JSON.stringify({ appearance: "dark", layout: { frame: "flat" } }) });
  const themes = s.state();
  themes.connect();
  await until(() => s.core.appearance.saved);
  expect(s.core.appearance.mode).toBe("dark");
  expect(s.core.appearance.layout).toEqual({ frame: "flat" });
  expect(themes.choices.appearance).toBe("dark");
});

test("a change core refuses is said, not hidden", async () => {
  const s = setup();
  const themes = s.state();
  themes.connect();
  await until(() => s.core.count("GET /appearance") === 1);
  s.core.instead = (method, path) =>
    method === "PATCH" && path === "/appearance"
      ? { status: 400, error: { code: "invalid_request", message: "mode is not valid" } }
      : undefined;
  themes.set({ appearance: "light" });
  await until(() => themes.appearanceSave?.error !== undefined);
  expect(themes.appearanceSave?.error).toContain("mode is not valid");
  expect(themes.problem).toBeUndefined();
});

test("a failed appearance write can recover when core first stores this window's choices", async () => {
  const s = setup();
  const themes = s.state();
  const call = s.host.call;
  s.host.call = async (method, path, body) => {
    if (method === "PATCH" && path === "/appearance") throw new Error("connection lost");
    return call(method, path, body);
  };
  themes.set({ appearance: "dark" });
  await until(() => themes.appearanceSave?.error !== undefined);
  expect(themes.appearanceSave?.error).toContain("cannot reach pluxy");
  s.host.call = call;
  await themes.refresh();
  expect(s.core.appearance.mode).toBe("dark");
  expect(themes.appearanceSave?.error).toBeUndefined();
});
