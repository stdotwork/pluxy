import { afterAll, afterEach, beforeAll, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import { TIER_STEPS } from "../kit/base/tiers";
import { ThemesPage } from "../kit/pages/themes";
import { PrivacyState } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, openInfo, restoreDom, settle } from "./fakeDom";
import { setup, stubStyleSheets } from "./themeHarness";

let restoreSheets = () => {};
beforeAll(() => {
  restoreSheets = stubStyleSheets();
});
afterAll(() => restoreSheets());
afterEach(restoreDom);

const fixture = (name: string) => Bun.file(new URL(`fixtures/${name}`, import.meta.url)).text();
const nightfallText = await fixture("t3-docs-nightfall.json");
const dawnText = await fixture("t3-short-variants-css.json");

function world() {
  const s = setup();
  const themes = s.state();
  const kit = {
    host: s.host,
    api: api(s.host),
    themes,
    privacy: new PrivacyState(false, () => {}),
    unauthorized() {},
    extensionsChanged() {},
  } as Kit;
  const mount = (tree: ComponentChildren) =>
    mountIn(<KitContext.Provider value={kit}>{tree}</KitContext.Provider>);
  return { ...s, themes, mount };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const withClass = (root: FakeNode, name: string) =>
  descend(root).filter((n) => attribute(n, "class")?.split(" ").includes(name));
const buttons = (root: FakeNode) => all(root, "button").map((b) => b.textContent);
const buttonIn = (root: FakeNode, label: string) => {
  const found = all(root, "button").find((b) => b.textContent === label);
  if (!found) throw new Error(`no button ${label} among ${buttons(root).join(", ")}`);
  return found;
};
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const fire = async (node: FakeNode, type: string) => {
  await act(async () => {
    node.dispatchEvent(new Event(type));
  });
  await settle();
};
const notices = (root: FakeNode) => withClass(root, "notice").map((n) => n.textContent);
const input = (root: FakeNode, type: string) => {
  const found = all(root, "input").find((i) => attribute(i, "type") === type);
  if (!found) throw new Error(`no input of type ${type}`);
  return found;
};
async function until(check: () => boolean) {
  for (let i = 0; i < 500 && !check(); i++) await new Promise((r) => setTimeout(r, 1));
  expect(check()).toBe(true);
}
const refuse = (method: string, path: string) => (m: string, p: string) =>
  m === method && p === path
    ? { status: 500, error: { code: "internal", message: "core is down" } }
    : undefined;

test("a themes load that failed says so with its own Try again, which reads once and is then gone", async () => {
  const w = world();
  w.core.instead = refuse("GET", "/themes");
  w.themes.connect();
  await until(() => w.themes.problem !== undefined);
  const m = await w.mount(<ThemesPage />);
  expect(notices(m.root)).toEqual(["Could not load pluxy's themes: core is down. Try again"]);
  expect(buttons(m.root)).not.toContain("Refresh");

  const before = w.core.count("GET /themes");
  w.core.instead = () => undefined;
  const again = buttonIn(m.root, "Try again");
  await act(async () => {
    again.dispatchEvent(new Event("click"));
    again.dispatchEvent(new Event("click"));
  });
  await settle();
  await until(() => w.themes.problem === undefined);
  await settle();
  expect(w.core.count("GET /themes")).toBe(before + 1);
  expect(notices(m.root)).toEqual([]);
});

test("the page says one thing at a time, the newest first", async () => {
  const w = world();
  w.core.files.set("t3/nightfall", JSON.parse(nightfallText));
  w.themes.connect();
  await until(() => w.themes.listed.some((l) => l.id === "t3/nightfall"));
  const m = await w.mount(<ThemesPage />);
  expect(notices(m.root)).toEqual([]);

  w.core.instead = refuse("GET", "/themes");
  await act(async () => void w.themes.refresh());
  await until(() => w.themes.problem !== undefined);
  await settle();
  expect(notices(m.root)).toHaveLength(1);
  expect(notices(m.root)[0]).toContain("Could not load pluxy's themes");

  w.core.instead = (method, path) =>
    method === "PUT" && path === "/theme" ? refuse("PUT", "/theme")(method, path) : undefined;
  const radio = all(cardNamed(m.root, "Nightfall"), "input").find((i) => attribute(i, "type") === "radio");
  if (!radio) throw new Error("no Nightfall in the picker");
  radio.checked = true;
  await fire(radio, "change");
  expect(notices(m.root)).toEqual(["Could not turn on Nightfall: core is down."]);
});

test("a file over 256 KiB is refused before it is read; one at the limit is read", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const picker = input(m.root, "file") as FakeNode & { files?: unknown[] };
  let read = 0;
  const file = (size: number) => ({
    size,
    text: async () => {
      read++;
      return "not json";
    },
  });

  picker.files = [file(257 * 1024)];
  await fire(picker, "change");
  expect(read).toBe(0);
  expect(notices(m.root)).toEqual(["The file is over 256 KiB."]);
  expect(w.core.calls.filter((c) => c.startsWith("PUT"))).toEqual([]);

  picker.files = [file(256 * 1024)];
  await fire(picker, "change");
  expect(read).toBe(1);
  expect(notices(m.root)[0]).toStartWith("Not added: ");
});

test("Custom CSS off turns every custom CSS off and keeps what the person wrote", async () => {
  const w = world();
  expect(await w.themes.addTheme(dawnText)).toEqual({ replaced: false });
  const m = await w.mount(<ThemesPage />);
  const css = all(m.root, "textarea").find((t) => attribute(t, "placeholder")?.startsWith("[data-part"));
  if (!css) throw new Error("no Your CSS box");
  css.value = "h1 { color: red; }";
  await fire(css, "input");
  expect(w.themes.choices.css).toBe("h1 { color: red; }");
  expect(m.text()).toContain("Dawn and Dusk adds its own CSS.");
  expect(m.text()).not.toContain("turned off with custom CSS");

  const on = input(m.root, "checkbox");
  expect(on.checked).toBe(true);
  on.checked = false;
  await fire(on, "change");
  expect(w.themes.choices.safe).toBe(true);
  expect(w.themes.choices.css).toBe("h1 { color: red; }");
  expect(css.value).toBe("h1 { color: red; }");
  expect(m.text()).toContain("Dawn and Dusk adds its own CSS, turned off with custom CSS.");

  on.checked = true;
  await fire(on, "change");
  expect(w.themes.choices.safe).toBe(false);
  expect(w.themes.choices.css).toBe("h1 { color: red; }");
});

test("Layout has a row and a sentence for each choice, and Reset layout puts the theme's back", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const rows = withClass(m.root, "setting-name").map((n) => n.textContent);
  expect(rows).toEqual([
    "Appearance",
    "Look",
    "Frame",
    "Navigation",
    "Width",
    "Density",
    "Tabs",
    "Details",
    "Lists",
    "Custom CSS",
  ]);
  for (const sentence of [
    "The page on a panel inset from the window, or flush with it.",
    "Where the main pages are listed.",
    "How wide pages may grow.",
    "How much space is between things.",
    "Where a page's tabs sit.",
    "Where an opened item shows.",
    "Tables or cards, for the lists that use them.",
  ]) {
    expect(m.text()).toContain(sentence);
  }
  w.themes.setLayout("nav", "top");
  await settle();
  expect(w.themes.choices.layout).toEqual({ nav: "top" });
  await press(buttonIn(m.root, "Reset layout"));
  expect(w.themes.choices.layout).toEqual({});
});

test("the words of the page are the plain ones", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const text = m.text();
  for (const word of ["Export", "Safe mode", "Privacy", "data-part hooks'", "Refresh"]) {
    expect(text).not.toContain(word);
  }
  expect(text).not.toContain("pluxy keeps the theme");
  await openInfo(m.root);
  const opened = m.text();
  expect(opened).toContain(
    "pluxy keeps the theme, light or dark, plan badges, density and layout, so every panel and app window connected to it looks the same.",
  );
  expect(opened).toContain("A pluxy, T3 Code or VS Code theme file (.json).");
  expect(text).toContain("Or paste a theme file");
  expect(buttons(m.root)).toContain("Save theme file");
});

test("Remove asks first, names the theme, and a built-in theme has none", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  expect(buttons(m.root)).not.toContain("Remove");
  expect(await w.themes.addTheme(nightfallText)).toEqual({ replaced: false });
  await settle();
  const remove = buttonIn(m.root, "Remove");
  expect(attribute(remove, "aria-label")).toBe("Remove Nightfall");
  await press(remove);
  expect(w.core.calls.some((c) => c.startsWith("DELETE"))).toBe(false);
  expect(buttons(m.root)).toContain("Yes, remove Nightfall");
  await press(buttonIn(m.root, "Cancel"));
  expect(w.core.calls.some((c) => c.startsWith("DELETE"))).toBe(false);
  await press(buttonIn(m.root, "Remove"));
  await press(buttonIn(m.root, "Yes, remove Nightfall"));
  await until(() => w.core.calls.includes("DELETE /themes/t3/nightfall"));
  expect(w.themes.current.theme.id).toBe("pluxy/default");
});

const cssOf = (node: FakeNode) => (node.style as unknown as { cssText?: string }).cssText ?? "";

test("each theme in the gallery shows the same sample in its own tokens, as it would look on screen", async () => {
  const w = world();
  const topFlat = { theme_version: 0, id: "me/topflat", name: "Top Flat", appearance: "both" };
  expect(
    await w.themes.addTheme(JSON.stringify({ ...topFlat, layout: { nav: "top", frame: "flat" } })),
  ).toEqual({ replaced: false });
  const m = await w.mount(<ThemesPage />);
  await settle();
  const samples = () => withClass(m.root, "theme-sample");
  const [def, terminal, flat] = samples() as [FakeNode, FakeNode, FakeNode];
  expect(samples()).toHaveLength(3);
  for (const sample of samples()) {
    expect(attribute(sample, "aria-hidden")).toBe("true");
    expect(sample.textContent).toBe(def.textContent);
    expect(withClass(sample, "provider-mark")).toHaveLength(1);
    expect(withClass(sample, "b-plan").map((p) => attribute(p, "data-tier"))).toEqual(["200"]);
    expect(withClass(sample, "ts-meter")).toHaveLength(1);
    expect(descend(sample).filter((n) => attribute(n, "data-focus") !== undefined)).toHaveLength(1);
  }
  expect(def.textContent).toContain("62%");
  expect(samples().map((p) => attribute(p, "data-appearance"))).toEqual(["light", "dark", "light"]);
  expect(cssOf(def)).toContain("--px-color-bg:#fbfaf7;");
  expect(cssOf(def)).toContain("--px-tier-look:accent;");
  expect(cssOf(def)).toContain("--px-font-body:");
  expect(cssOf(terminal)).toContain("--px-tier-look:ink;");
  expect([attribute(flat, "data-nav"), attribute(flat, "data-frame")]).toEqual(["top", "flat"]);
  expect(attribute(terminal, "data-nav")).toBe("rail");

  w.themes.set({ appearance: "dark" });
  await settle();
  expect(samples().map((p) => attribute(p, "data-appearance"))).toEqual(["dark", "dark", "dark"]);
  expect(cssOf(samples()[0] as FakeNode)).toContain("--px-color-bg:#181716;");

  w.themes.set({ plans: "metal" });
  await settle();
  for (const sample of samples()) expect(cssOf(sample)).toContain("--px-tier-look:metal;");

  const cards = withClass(m.root, "theme-card").map((c) => withClass(c, "theme-modes")[0]?.textContent);
  expect(cards).toEqual(["Light and dark", "Dark only", "Light and dark"]);
});

test("a theme file dropped on the drop zone is added like a chosen one, and an oversize one is refused unread", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const zone = withClass(m.root, "theme-drop")[0] as FakeNode;
  const drop = async (file: unknown) => {
    const event = new Event("drop") as Event & { dataTransfer?: unknown };
    event.dataTransfer = { files: [file] };
    await act(async () => {
      zone.dispatchEvent(event);
    });
    await settle();
  };
  await drop({ size: 257 * 1024, text: async () => "never read" });
  expect(notices(m.root)).toEqual(["The file is over 256 KiB."]);
  expect(w.core.calls.filter((c) => c.startsWith("PUT"))).toEqual([]);

  await drop({ size: nightfallText.length, text: async () => nightfallText });
  await until(() => w.themes.current.theme.id === "t3/nightfall");
  expect(notices(m.root)).toEqual(["Added and turned on Nightfall."]);
});

const section = (root: FakeNode, title: string) => {
  const found = all(root, "section").find((s) => attribute(s, "aria-label") === title);
  if (!found) throw new Error(`no group ${title}`);
  return found;
};
const radios = (root: FakeNode) => all(root, "input").filter((i) => attribute(i, "type") === "radio");
const radioWords = (root: FakeNode) => radios(root).map((r) => r.parentNode?.textContent);
const checkedWords = (root: FakeNode) =>
  radios(root)
    .filter((r) => r.checked)
    .map((r) => r.parentNode?.textContent);
const choose = async (root: FakeNode, words: string) => {
  const found = radios(root).find((r) => r.parentNode?.textContent === words);
  if (!found) throw new Error(`no choice ${words} among ${radioWords(root).join(", ")}`);
  found.checked = true;
  await fire(found, "change");
};
const links = (root: FakeNode) => all(root, "a").map((a) => [a.textContent, attribute(a, "href")]);

test("Appearance has its groups in order, with a way to more themes in Extensions", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  expect(all(m.root, "h2").map((h) => h.textContent)).toEqual([
    "Light and dark",
    "Theme",
    "Plan badges",
    "Layout",
    "Add a theme",
    "Custom CSS",
  ]);
  expect(links(section(m.root, "Theme"))).toContainEqual([
    "More themes in Extensions",
    "#/extensions?for=look",
  ]);
});

test("Light and dark offers three choices and says Saved, and a theme with one appearance says so instead", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const group = () => section(m.root, "Light and dark");
  expect(radioWords(group())).toEqual(["Light", "Dark", "Follow the system"]);
  expect(group().textContent).not.toContain("only");
  expect(group().textContent).not.toContain("Saved");
  await choose(group(), "Dark");
  expect(w.themes.choices.appearance).toBe("dark");
  expect(group().textContent).toContain("Saved");

  expect(await w.themes.addTheme(nightfallText)).toEqual({ replaced: false });
  await settle();
  expect(radios(group())).toHaveLength(0);
  expect(group().textContent).toContain(
    "Nightfall is dark only. Pick a theme for light and dark below to switch.",
  );
});

test("Plan badges marks the theme's look, keeps another pick, and choosing the theme's own clears it", async () => {
  const w = world();
  const sets: unknown[] = [];
  const set = w.themes.set.bind(w.themes);
  w.themes.set = (change) => {
    sets.push(change);
    set(change);
  };
  const m = await w.mount(<ThemesPage />);
  const group = () => section(m.root, "Plan badges");
  expect(radioWords(group())).toEqual(["Accent · theme", "Metal", "Ink"]);
  expect(checkedWords(group())).toEqual(["Accent · theme"]);

  await choose(group(), "Metal");
  expect(sets).toEqual([{ plans: "metal" }]);
  expect(w.themes.choices.plans).toBe("metal");
  expect(w.themes.resolved.tokens["tier.look"]).toBe("metal");
  expect(checkedWords(group())).toEqual(["Metal"]);
  expect(group().textContent).toContain("Saved");

  await choose(group(), "Accent · theme");
  expect(sets).toEqual([{ plans: "metal" }, { plans: undefined }]);
  expect("plans" in w.themes.choices).toBe(false);

  await act(async () => void (await w.themes.select("pluxy/terminal")));
  await settle();
  expect(radioWords(group())).toEqual(["Accent", "Metal", "Ink · theme"]);
  expect(checkedWords(group())).toEqual(["Ink · theme"]);
});

test("Plan badges marks the look the theme draws in the appearance on screen", async () => {
  const w = world();
  const split = {
    theme_version: 0,
    id: "me/split",
    name: "Split",
    appearance: "both",
    tokens: { "tier.look": "metal" },
    dark: { "tier.look": "ink" },
  };
  expect(await w.themes.addTheme(JSON.stringify(split))).toEqual({ replaced: false });
  const m = await w.mount(<ThemesPage />);
  const group = () => section(m.root, "Plan badges");
  expect(checkedWords(group())).toEqual(["Metal · theme"]);

  await choose(section(m.root, "Light and dark"), "Dark");
  expect(w.themes.resolved.tokens["tier.look"]).toBe("ink");
  expect(radioWords(group())).toEqual(["Accent", "Metal", "Ink · theme"]);
  expect(checkedWords(group())).toEqual(["Ink · theme"]);

  await choose(group(), "Metal");
  expect(w.themes.choices.plans).toBe("metal");
  await choose(group(), "Ink · theme");
  expect("plans" in w.themes.choices).toBe(false);
  expect(w.themes.resolved.tokens["tier.look"]).toBe("ink");

  await choose(section(m.root, "Light and dark"), "Light");
  await choose(group(), "Accent");
  await choose(section(m.root, "Light and dark"), "Dark");
  expect(w.themes.choices.plans).toBe("accent");
  expect(w.themes.resolved.tokens["tier.look"]).toBe("accent");
  expect(checkedWords(group())).toEqual(["Accent"]);
});

test("Plan badges shows every badge from the top plans down to free, each explained", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const ladder = withClass(m.root, "plan-ladder")[0] as FakeNode;
  expect(attribute(ladder, "aria-label")).toBe("Every plan badge, from the top plans down to free");
  const pills = withClass(ladder, "b-plan");
  expect(pills).toHaveLength(11);
  expect(pills.map((p) => attribute(p, "data-tier"))).toEqual([...TIER_STEPS]);
  expect(all(ladder, "small").map((s) => s.textContent)).toEqual([
    "about US$500 a month",
    "about US$200 a month",
    "paid per use",
    "about US$100 a month",
    "about US$80 a month",
    "about US$50 a month",
    "about US$30 a month",
    "about US$20 a month",
    "about US$10 a month",
    "about US$3 a month",
    "no charge",
  ]);
  expect(pills.map((p) => attribute(p, "title"))).toEqual([
    "Pro: a subscription of about US$500 a month",
    "Ultra: a subscription of about US$200 a month",
    "API: paid per use, with an API key",
    "Max: a subscription of about US$100 a month",
    "Business: a subscription of about US$80 a month",
    "Premium: a subscription of about US$50 a month",
    "Team: a subscription of about US$30 a month",
    "Plus: a subscription of about US$20 a month",
    "Lite: a subscription of about US$10 a month",
    "Starter: a subscription of about US$3 a month",
    "Free: a free plan",
  ]);
});

const packaged = (id: string, name: string, more: Record<string, unknown> = {}) => ({
  theme_version: 0,
  id,
  name,
  appearance: "both",
  ...more,
});
const cardNamed = (root: FakeNode, name: string) => {
  const found = withClass(root, "theme-card").find(
    (c) => withClass(c, "theme-name")[0]?.textContent === name,
  );
  if (!found) throw new Error(`no card ${name}`);
  return found;
};
const words = (card: FakeNode, name: string) => withClass(card, name).map((n) => n.textContent);
const aurora = { id: "demo/aurora", title: "Aurora themes" };

async function listed(w: ReturnType<typeof world>, ids: string[]) {
  w.themes.connect();
  await until(() => ids.every((id) => w.themes.listed.some((l) => l.id === id)));
}

test("a package theme's card says which package it comes from", async () => {
  const w = world();
  w.core.packages = [aurora];
  w.core.files.set("demo/plain", packaged("demo/plain", "Plain"));
  w.core.files.set("demo/told", packaged("demo/told", "Told", { description: "Cool blues." }));
  w.core.fromPackage.set("demo/plain", aurora.id);
  w.core.fromPackage.set("demo/told", aurora.id);
  await listed(w, ["demo/plain", "demo/told"]);
  const m = await w.mount(<ThemesPage />);
  await until(() => words(cardNamed(m.root, "Told"), "theme-modes").length === 1);
  await settle();

  const plain = cardNamed(m.root, "Plain");
  expect(words(plain, "theme-about")).toEqual(["From Aurora themes"]);
  expect(words(plain, "theme-modes")).toEqual(["Light and dark"]);
  const told = cardNamed(m.root, "Told");
  expect(words(told, "theme-about")).toEqual(["Cool blues."]);
  expect(words(told, "theme-modes")).toEqual(["Light and dark · From Aurora themes"]);
  expect(words(cardNamed(m.root, "Terminal"), "theme-modes")).toEqual(["Dark only"]);
});

test("the current package theme offers its package's page instead of Remove", async () => {
  const w = world();
  w.core.packages = [aurora];
  w.core.files.set("demo/plain", packaged("demo/plain", "Plain"));
  w.core.fromPackage.set("demo/plain", aurora.id);
  w.core.current = "demo/plain";
  await listed(w, ["demo/plain"]);
  await until(() => w.themes.current.theme.id === "demo/plain");
  const m = await w.mount(<ThemesPage />);
  await settle();

  const actions = withClass(section(m.root, "Theme"), "actions")[0] as FakeNode;
  expect(links(actions)).toEqual([["Open Aurora themes", "#/extensions/demo/aurora"]]);
  expect(buttons(actions)).toEqual(["Save theme file"]);
  expect(buttons(m.root)).not.toContain("Remove");
});

test("a package theme that cannot be used links to its package's page instead of Remove", async () => {
  const w = world();
  w.core.packages = [aurora];
  w.core.files.set("demo/broken", { name: "Broken" });
  w.core.fromPackage.set("demo/broken", aurora.id);
  await listed(w, ["demo/broken"]);
  const m = await w.mount(<ThemesPage />);
  await until(() => words(cardNamed(m.root, "Broken"), "theme-about")[0] !== "demo/broken");
  await settle();

  const card = cardNamed(m.root, "Broken");
  expect(links(card)).toEqual([["Open Aurora themes", "#/extensions/demo/aurora"]]);
  expect(buttons(card)).toEqual([]);
  expect(buttons(m.root)).not.toContain("Remove");
});

test("a package that arrives after the page opened is read again for its title", async () => {
  const w = world();
  w.themes.connect();
  await until(() => w.core.count("GET /themes") === 1);
  const m = await w.mount(<ThemesPage />);
  const before = w.core.count("GET /packages");

  w.core.packages = [aurora];
  w.core.files.set("demo/plain", packaged("demo/plain", "Plain"));
  w.core.fromPackage.set("demo/plain", aurora.id);
  await act(async () => void (await w.themes.refresh()));
  await until(() => words(cardNamed(m.root, "Plain"), "theme-about")[0] === "From Aurora themes");
  expect(w.core.count("GET /packages")).toBe(before + 1);
});

test("VS Code light and dark files chosen together become one theme with both, and a bad file is named", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const picker = input(m.root, "file") as FakeNode & { files?: unknown[] };
  const vsCode = (name: string, type: string, background: string) => {
    const text = `{ "name": "${name}", "type": "${type}", "colors": { "editor.background": "${background}", }, } // c`;
    return { name: `${name}.json`, size: text.length, text: async () => text };
  };
  picker.files = [
    vsCode("Night Owl", "dark", "#011627"),
    vsCode("Night Owl Light", "light", "#fbfbfb"),
    { name: "notes.json", size: 8, text: async () => "not json" },
  ];
  await fire(picker, "change");
  await until(() => w.themes.current.theme.id === "vscode/night-owl");
  expect(w.themes.current.theme.appearance).toBe("both");
  expect(w.core.calls.filter((c) => c.startsWith("PUT /themes/"))).toEqual(["PUT /themes/vscode/night-owl"]);
  expect(notices(m.root)).toEqual([
    "Added and turned on Night Owl.",
    "notes.json was not added: the file is not JSON",
  ]);
});

test("a file that cannot be read leaves Add a theme usable and says so", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const picker = input(m.root, "file") as FakeNode & { files?: unknown[]; disabled?: boolean };
  picker.files = [
    { name: "gone.json", size: 10, text: async () => Promise.reject(new Error("gone")) },
    { name: "other.json", size: 10, text: async () => "{}" },
  ];
  await fire(picker, "change");
  await settle();
  expect(notices(m.root)).toEqual(["Not added: the file could not be read"]);
  expect((input(m.root, "file") as FakeNode & { disabled?: boolean }).disabled).toBeFalsy();
});

test("a theme stored but not turned on is said so, not called not added", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  w.core.instead = (method, path) =>
    method === "PUT" && path === "/theme" ? refuse("PUT", "/theme")(method, path) : undefined;
  const picker = input(m.root, "file") as FakeNode & { files?: unknown[] };
  const reef = `{ "name": "Reef", "type": "dark", "colors": { "editor.background": "#101820" } }`;
  picker.files = [
    { name: "reef.json", size: reef.length, text: async () => reef },
    { name: "notes.json", size: 8, text: async () => "not json" },
  ];
  await fire(picker, "change");
  await until(() => notices(m.root).length > 0);
  expect(w.core.files.has("vscode/reef")).toBe(true);
  expect(notices(m.root)).toEqual([
    "notes.json was not added: the file is not JSONreef.json was added, but could not be turned on: core is down",
  ]);
});

test("Appearance only confirms accepted changes and retries a rejected choice without reloading", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const group = section(m.root, "Light and dark");
  w.core.instead = refuse("PATCH", "/appearance");
  await choose(group, "Dark");
  expect(group.textContent).not.toContain("Saved");
  expect(group.textContent).toContain("core is down");
  expect(w.core.appearance.mode).toBe("");
  w.core.instead = () => undefined;
  await press(buttonIn(group, "Try again"));
  expect(w.core.count("PATCH /appearance")).toBe(2);
  expect(w.core.appearance.mode).toBe("dark");
  expect(group.textContent).toContain("Saved");
  expect(notices(m.root)).toEqual([]);

  w.core.instead = refuse("PATCH", "/appearance");
  await choose(group, "Light");
  expect(group.textContent).not.toContain("Saved");
  expect(group.textContent).toContain("core is down");
  w.core.instead = () => undefined;
  await choose(section(m.root, "Plan badges"), "Ink");
  expect(w.core.appearance.mode).toBe("light");
  expect(section(m.root, "Plan badges").textContent).toContain("Saved");
  expect(notices(m.root)).toEqual([]);
});

for (const firstFails of [true, false]) {
  test(`an older ${firstFails ? "failure" : "success"} cannot acknowledge a newer appearance choice`, async () => {
    const w = world();
    const first = Promise.withResolvers<void>();
    const second = Promise.withResolvers<void>();
    const call = w.host.call;
    let patch = 0;
    w.host.call = async (method, path, body) => {
      if (method === "PATCH" && path === "/appearance") {
        const previous = ++patch === 1;
        await (previous ? first : second).promise;
        if (previous === firstFails) return { status: 422, error: { code: "invalid", message: "refused" } };
      }
      return call(method, path, body);
    };
    const m = await w.mount(<ThemesPage />);
    const group = section(m.root, "Light and dark");
    await choose(group, "Dark");
    await choose(group, "Light");
    expect(group.textContent).toContain("Saving…");
    expect(group.textContent).not.toContain("Saved");
    first.resolve();
    await until(() => patch === 2);
    await settle();
    expect(notices(m.root)).toEqual([]);
    expect(group.textContent).toContain("Saving…");
    expect(group.textContent).not.toContain("Saved");
    second.resolve();
    await settle();
    expect(group.textContent.includes("Saved")).toBe(firstFails);
    expect(group.textContent.includes("refused")).toBe(!firstFails);
    expect(w.themes.choices.appearance).toBe("light");
  });
}

test("layout and badge rejections stay next to their controls while local CSS still saves", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  w.core.instead = refuse("PATCH", "/appearance");
  for (const [title, choice] of [
    ["Layout", "Flat"],
    ["Layout", "Compact"],
    ["Plan badges", "Metal"],
  ] as const) {
    const group = section(m.root, title);
    await choose(group, choice);
    expect(group.textContent).not.toContain("Saved");
    expect(group.textContent).toContain("core is down");
    expect(notices(m.root)).toHaveLength(1);
  }
  const css = section(m.root, "Custom CSS");
  const on = input(css, "checkbox");
  on.checked = false;
  await fire(on, "change");
  expect(css.textContent).toContain("Saved");
  expect(w.core.count("PATCH /appearance")).toBe(3);
  expect(section(m.root, "Plan badges").textContent).toContain("core is down");
});

test("Reset layout clears a previous receipt and can retry without bringing back the old layout", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const layout = section(m.root, "Layout");
  await choose(layout, "Flat");
  expect(layout.textContent).toContain("Saved");
  w.core.instead = refuse("PATCH", "/appearance");
  await press(buttonIn(layout, "Reset layout"));
  expect(layout.textContent).not.toContain("Saved");
  expect(layout.textContent).toContain("core is down");
  expect(w.core.appearance.layout).toEqual({ frame: "flat" });
  w.core.instead = () => undefined;
  await press(buttonIn(layout, "Try again"));
  expect(notices(m.root)).toEqual([]);
  expect(w.core.appearance.layout).toEqual({});
});

test("a confirmed appearance clears a lost reply before a slower theme file finishes loading", async () => {
  const w = world();
  const loading = Promise.withResolvers<void>();
  const finish = Promise.withResolvers<void>();
  const call = w.host.call;
  w.host.call = async (method, path, body) => {
    if (path === "/themes/t3/nightfall") {
      loading.resolve();
      await finish.promise;
    }
    if (method === "PATCH" && path === "/appearance") {
      await call(method, path, body);
      return { status: 0 };
    }
    return call(method, path, body);
  };
  const m = await w.mount(<ThemesPage />);
  const group = section(m.root, "Light and dark");
  await choose(group, "Dark");
  expect(group.textContent).toContain("cannot reach pluxy");
  expect(w.core.appearance.mode).toBe("dark");
  expect(w.state().choices.appearance).toBe("system");

  w.core.current = "t3/nightfall";
  w.core.files.set(w.core.current, JSON.parse(nightfallText));
  const refresh = w.themes.refresh();
  try {
    await loading.promise;
    await settle();
    expect(checkedWords(group)).toEqual(["Dark"]);
    expect(w.state().choices.appearance).toBe("dark");
    expect(notices(m.root)).toEqual([]);
    expect(buttons(group)).not.toContain("Try again");
    expect(w.core.count("PATCH /appearance")).toBe(1);
  } finally {
    finish.resolve();
    await refresh;
    await settle();
  }
});

test("a failed appearance read keeps the retry until pluxy confirms different choices", async () => {
  const w = world();
  Object.assign(w.core.appearance, { saved: true, mode: "light" });
  const m = await w.mount(<ThemesPage />);
  const group = section(m.root, "Light and dark");
  w.core.instead = refuse("PATCH", "/appearance");
  await choose(group, "Dark");
  w.core.instead = refuse("GET", "/appearance");
  await act(async () => w.themes.refresh());
  await settle();
  expect(checkedWords(group)).toEqual(["Dark"]);
  expect(buttons(group)).toContain("Try again");

  w.core.instead = () => undefined;
  await act(async () => w.themes.refresh());
  await settle();
  expect(checkedWords(group)).toEqual(["Light"]);
  expect(buttons(group)).not.toContain("Try again");
  expect(group.textContent).not.toContain("Saved");
  expect(notices(m.root)).toEqual([]);
  expect(w.core.count("PATCH /appearance")).toBe(1);
});

test("Reset layout shows one pending save and cannot submit twice", async () => {
  const w = world();
  const m = await w.mount(<ThemesPage />);
  const layout = section(m.root, "Layout");
  await choose(layout, "Flat");
  const release = Promise.withResolvers<void>();
  const call = w.host.call;
  w.host.call = async (method, path, body) => {
    if (method === "PATCH" && path === "/appearance") await release.promise;
    return call(method, path, body);
  };
  const reset = buttonIn(layout, "Reset layout");
  await press(reset);
  expect(reset.disabled).toBe(true);
  expect(layout.textContent).toContain("Saving…");
  await press(reset);
  release.resolve();
  await settle();
  expect(w.core.count("PATCH /appearance")).toBe(2);
  expect(reset.disabled).toBe(false);
  expect(layout.textContent).not.toContain("Saving…");
  expect(w.core.appearance.layout).toEqual({});
});
