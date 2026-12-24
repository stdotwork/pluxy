import { expect, jest, test } from "bun:test";
import type { Package, UpdatesReply } from "../kit/api";
import { ToastStack } from "../kit/base";
import type { Reply } from "../kit/host";
import { ExtensionsPage, entryHref, listAddress, listHash } from "../kit/pages/extensions";
import {
  attribute,
  buttonNamed,
  dialogText,
  gate,
  groupOf,
  hasButton,
  hasGroup,
  hasRow,
  lifecycle,
  listed,
  pkg,
  place,
  press,
  registry,
  rowIds,
  rowOf,
  SHA,
  type Stream,
  segment,
  tabNamed,
  tick,
  type,
  withPart,
  world,
} from "./extensionsWorld";
import { all, type FakeNode, settle } from "./fakeDom";

lifecycle();

const gemini = listed("pluxy/gemini", {
  title: "Gemini",
  summary: "Gemini models with a Google account.",
  kinds: ["provider"],
  tier: "bundled",
});

const search = (root: FakeNode) => {
  const found = all(root, "input").find((i) => attribute(i, "type") === "search");
  if (!found) throw new Error("no search box");
  return found;
};
const stateOf = (root: FakeNode, id: string) => withPart(rowOf(root, id), "state-chip")[0]?.textContent;
const trustOf = (root: FakeNode, id: string) => withPart(rowOf(root, id), "ext-trust")[0];
const fine = (root: FakeNode, id: string) => [attribute(rowOf(root, id), "data-state"), stateOf(root, id)];
const lastChecked = (root: FakeNode) => attribute(withPart(root, "ext-checked")[0] as FakeNode, "title");
const heading = (root: FakeNode, id: string) => all(groupOf(root, id), "h2")[0]?.textContent;
const isOn = (n: FakeNode) => attribute(n, "aria-selected") === "true";
const posts = (w: ReturnType<typeof world>) =>
  w.sent("POST", "/packages").filter((c) => c.path === "/packages");

test("the installed list shows each extension's title, publisher and kind, trust only when not bundled and state only when not fine, and links to its page", async () => {
  const w = world({ registries: [registry("official", [gemini])] });
  const m = await w.mount(<ExtensionsPage />);
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);
  expect(heading(m.root, "ext-installed")).toBeUndefined();
  expect(attribute(groupOf(m.root, "ext-installed"), "aria-label")).toBe("Installed");
  expect(isOn(tabNamed(m.root, "Installed2"))).toBe(true);
  const claude = rowOf(m.root, "pluxy/claude");
  const link = all(claude, "a")[0] as FakeNode;
  expect(attribute(link, "href")).toBe("#/extensions/pluxy/claude");
  expect(link.textContent).toContain("Claude");
  expect(link.textContent).toContain("pluxy");
  expect(link.textContent.indexOf("Claude")).toBeLessThan(link.textContent.indexOf("pluxy"));
  expect(withPart(claude, "ext-kind").map((k) => k.textContent)).toEqual(["AI service"]);
  expect(trustOf(m.root, "pluxy/claude")).toBeUndefined();
  expect(stateOf(m.root, "pluxy/claude")).toBeUndefined();
  expect(stateOf(m.root, "pluxy/codex")).toBe("Turned off");
  expect(attribute(claude, "data-state")).toBe("active");
  expect(attribute(rowOf(m.root, "pluxy/codex"), "data-state")).toBe("disabled");
  expect(hasRow(m.root, "pluxy/gemini")).toBe(false);
});

test("the tabs are Installed and Add more with their counts, and Add more lists what is on offer", async () => {
  const w = world({ registries: [registry("official", [gemini, "acme/sunset-themes"])] });
  const m = await w.mount(<ExtensionsPage />);
  const installed = tabNamed(m.root, "Installed2");
  const add = tabNamed(m.root, "Add more2");
  expect(isOn(installed)).toBe(true);
  expect(isOn(add)).toBe(false);
  expect(hasGroup(m.root, "ext-available")).toBe(false);

  await press(add);
  expect(isOn(tabNamed(m.root, "Add more2"))).toBe(true);
  expect(place.replaced.at(-1)).toBe("#/extensions?view=add");
  expect(rowIds(m.root)).toEqual(["pluxy/gemini", "acme/sunset-themes"]);
  expect(hasGroup(m.root, "ext-installed")).toBe(false);
  expect(heading(m.root, "ext-available")).toBeUndefined();
  expect(attribute(groupOf(m.root, "ext-available"), "aria-label")).toBe("Add more");
  expect(attribute(rowOf(m.root, "pluxy/gemini"), "data-state")).toBe("available");
  expect(m.text()).toContain("Lists: official");

  await press(tabNamed(m.root, "Installed2"));
  expect(place.replaced.at(-1)).toBe("#/extensions");
  expect(hasRow(m.root, "pluxy/claude")).toBe(true);
  expect(hasRow(m.root, "pluxy/gemini")).toBe(false);
});

test("a search shows installed extensions and ones to add together, whichever tab is open", async () => {
  const w = world({
    registries: [registry("official", [gemini, listed("acme/claude-notes", { title: "Claude notes" })])],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);
  await type(search(m.root), "claude");
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "acme/claude-notes"]);
  expect(heading(m.root, "ext-installed")).toBe("Installed1");
  expect(heading(m.root, "ext-available")).toBe("Add more1");
  expect(place.replaced.at(-1)).toBe("#/extensions?q=claude");
  expect(isOn(tabNamed(m.root, "Installed2"))).toBe(true);

  await type(search(m.root), "");
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);

  await press(tabNamed(m.root, "Add more2"));
  await type(search(m.root), "gemini google");
  expect(rowIds(m.root)).toEqual(["pluxy/gemini"]);
});

test("the search matches an extension's ID, publisher, summary and kind", async () => {
  const w = world({
    registries: [
      registry("official", [
        gemini,
        listed("acme/sunset-themes", { kinds: ["theme"], summary: "Warm colours." }),
      ]),
    ],
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(tabNamed(m.root, "Add more2"));
  const wanted: [string, string[]][] = [
    ["acme", ["acme/sunset-themes"]],
    ["warm", ["acme/sunset-themes"]],
    ["themes", ["acme/sunset-themes"]],
    ["ai service", ["pluxy/claude", "pluxy/codex", "pluxy/gemini"]],
    ["pluxy/gem", ["pluxy/gemini"]],
  ];
  for (const [query, ids] of wanted) {
    await type(search(m.root), query);
    expect(rowIds(m.root), query).toEqual(ids);
  }
});

test("Find an extension matches composed and decomposed accents in titles and summaries", async () => {
  const theme = listed("acme/dark", { title: "Café noir", summary: "The\u0300me sombre." });
  const w = world({ registries: [registry("official", [theme])] });
  const m = await w.mount(<ExtensionsPage />);
  for (const query of ["NOIR", "CAFE\u0301", "thème noir"]) {
    await type(search(m.root), query);
    expect(rowIds(m.root), query).toEqual([theme.id]);
    expect(listAddress(place.hash).query).toBe(query);
  }
  await type(search(m.root), "cafe");
  expect(rowIds(m.root)).toEqual([]);
});

test("kind and placement menus filter by the kinds on offer and where an extension appears", async () => {
  const w = world({
    registries: [
      registry("official", [
        gemini,
        listed("acme/sunset-themes", { title: "Sunset themes", kinds: ["theme"], slots: [] }),
        listed("acme/home-clock", { title: "Home clock", kinds: ["piece"], slots: ["home.card"] }),
        listed("acme/usage-bars", { title: "Usage bars", kinds: ["piece"], slots: ["usage.chart"] }),
      ]),
    ],
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(tabNamed(m.root, "Add more4"));
  const options = async (label: string) => {
    await press(buttonNamed(m.root, label));
    return withPart(m.root, "select-option");
  };
  const kinds = await options("Kind");
  expect(kinds.map((c) => c.textContent)).toEqual(["All kinds", "AI services", "Cards", "Themes"]);
  await press(kinds[3] as FakeNode);
  expect(rowIds(m.root)).toEqual(["acme/sunset-themes"]);
  expect(place.replaced.at(-1)).toBe("#/extensions?view=add&kind=themes");
  await press((await options("Kind"))[0] as FakeNode);
  expect(rowIds(m.root)).toHaveLength(4);

  const slots = await options("Shows on");
  expect(slots.map((o) => o.textContent)).toEqual(["Anywhere", "Home", "Usage"]);
  await press(slots[1] as FakeNode);
  expect(rowIds(m.root)).toEqual(["acme/home-clock"]);
  expect(place.replaced.at(-1)).toBe("#/extensions?view=add&slot=home.card");
  await press((await options("Shows on"))[0] as FakeNode);
  expect(rowIds(m.root)).toHaveLength(4);
});

test("an address with a place on it opens Add more filtered to that place", async () => {
  const w = world({
    hash: "#/extensions?slot=home.card",
    registries: [
      registry("official", [
        listed("acme/home-clock", { title: "Home clock", kinds: ["piece"], slots: ["home.card"] }),
        listed("acme/usage-bars", { title: "Usage bars", kinds: ["piece"], slots: ["usage.chart"] }),
      ]),
    ],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(isOn(tabNamed(m.root, "Add more2"))).toBe(true);
  expect(rowIds(m.root)).toEqual(["acme/home-clock"]);
  expect(buttonNamed(m.root, "Shows on").textContent).toContain("Home");
});

test("the address of the list is read and written the same way", () => {
  expect(listAddress("#/extensions")).toEqual({
    view: "installed",
    query: "",
    group: undefined,
    slot: undefined,
  });
  expect(listAddress("#/extensions?view=add&q=a%20b&kind=themes&slot=home.card")).toEqual({
    view: "add",
    query: "a b",
    group: "themes",
    slot: "home.card",
  });
  expect(listAddress("#/extensions?kind=nonsense").group).toBeUndefined();
  expect(listAddress("#/extensions?slot=home.card").view).toBe("add");
  expect(listAddress("#/extensions?slot=home.card&view=installed").view).toBe("installed");
  const installedOnHome = { view: "installed", query: "", group: undefined, slot: "home.card" } as const;
  expect(listAddress(listHash(installedOnHome))).toEqual(installedOnHome);
  expect(listHash({ view: "installed", query: "" })).toBe("#/extensions");
  expect(listHash({ view: "add", query: "a b", group: "themes", slot: "home.card" })).toBe(
    "#/extensions?view=add&q=a+b&kind=themes&slot=home.card",
  );
  expect(entryHref("acme/sunset-themes")).toBe("#/extensions/acme/sunset-themes");
});

test("trust badges say who vouches: Comes with pluxy, Verified, Verified by a key, Unverified and Withdrawn", async () => {
  const w = world({
    hash: "#/extensions?view=add",
    packages: [
      pkg("acme/old", { title: "Old", revoked: "it leaked keys", enabled: false, state: "disabled" }),
    ],
    registries: [
      registry("bundled", [listed("pluxy/own", { tier: "bundled" })], { bundled: true }),
      registry("official", [listed("acme/official-made", { tier: "verified", signer: "pluxy" })], {
        official: true,
        signer: "pluxy",
      }),
      registry(
        "partners",
        [
          listed("acme/partner-made", { tier: "verified", signer: "acme-co" }),
          listed("acme/partner-unchecked"),
        ],
        { signer: "acme-co" },
      ),
      registry("loose", [listed("jo/loose")]),
    ],
  });
  const m = await w.mount(<ExtensionsPage />);
  const badge = (id: string) => [
    trustOf(m.root, id)?.textContent,
    attribute(trustOf(m.root, id) as FakeNode, "data-tier"),
  ];
  expect(trustOf(m.root, "pluxy/own")).toBeUndefined();
  expect(badge("acme/official-made")).toEqual(["Verified", "verified"]);
  expect(badge("acme/partner-made")).toEqual(["Verified by acme-co", "verified"]);
  expect(badge("acme/partner-unchecked")).toEqual(["Unverified", "unverified"]);
  expect(badge("jo/loose")).toEqual(["Unverified", "unverified"]);
  await press(tabNamed(m.root, "Installed1"));
  expect(badge("acme/old")).toEqual(["Withdrawn", "revoked"]);
  expect(stateOf(m.root, "acme/old")).toBe("Withdrawn");
});

test("an extension with an update is in Updates with Update to X, and also still in Installed", async () => {
  const w = world({
    packages: [
      pkg("pluxy/claude", { title: "Claude", kinds: ["provider"], tier: "bundled", update: "1.5.0" }),
      pkg("pluxy/codex", { title: "Codex", kinds: ["provider"], tier: "bundled" }),
    ],
    registries: [],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(heading(m.root, "ext-updates")).toBe("Updates1");
  const updates = groupOf(m.root, "ext-updates");
  expect(rowIds(updates)).toEqual(["pluxy/claude"]);
  const update = buttonNamed(updates, "Update Claude to 1.5.0");
  expect(update.textContent).toBe("Update to 1.5.0");
  expect(rowIds(groupOf(m.root, "ext-installed"))).toEqual(["pluxy/claude", "pluxy/codex"]);
  expect(hasButton(groupOf(m.root, "ext-installed"), "Update Claude to 1.5.0")).toBe(false);
  expect(fine(groupOf(m.root, "ext-installed") as FakeNode, "pluxy/claude")).toEqual(["active", undefined]);

  await press(update);
  expect(w.sent("POST", "/packages/pluxy/claude/update")).toEqual([
    { method: "POST", path: "/packages/pluxy/claude/update", body: undefined },
  ]);
  expect(hasGroup(m.root, "ext-updates")).toBe(false);
  expect(w.toasts.list[0]).toMatchObject({
    kind: "undo",
    title: "Claude is updated to 1.5.0",
    body: "Undo goes back to 1.4.0.",
  });
  expect(w.changed()).toBeGreaterThan(0);
});

async function undoUpdate(reply?: Reply<unknown>) {
  const path = "/packages/pluxy/claude/rollback";
  const w = world({
    packages: [pkg("pluxy/claude", { title: "Claude", update: "1.5.0" })],
    registries: [],
    fail: (c) => (c.path === path ? reply : undefined),
  });
  const m = await w.mount(
    <>
      <ExtensionsPage />
      <ToastStack store={w.toasts} />
    </>,
  );
  await press(buttonNamed(m.root, "Update Claude to 1.5.0"));
  expect(hasGroup(m.root, "ext-updates")).toBe(false);
  const changes = w.changed();
  await press(buttonNamed(m.root, "Undo"));
  expect(w.sent("POST", path)).toHaveLength(1);
  return { w, changes, toasts: withPart(m.root, "toast") };
}

test("list Undo shows why the update could not be undone after the Updates row disappears", async () => {
  const { w, toasts } = await undoUpdate({
    status: 409,
    error: { code: "conflict", message: "The previous version is no longer available." },
  });
  expect(toasts[0]?.textContent ?? "").toContain("The previous version is no longer available.");
  expect(toasts[0]?.textContent ?? "").toContain("Could not undo the update to Claude");
  expect(attribute(toasts[0] as FakeNode, "role")).toBe("alert");
  expect(w.packages[0]?.version).toBe("1.5.0");
});

test("list Undo shows a warning when going back succeeds with a notice", async () => {
  const notice = "The earlier version's index could not be read.";
  const { w, changes, toasts } = await undoUpdate({
    status: 200,
    body: { package: pkg("pluxy/claude"), notice },
  });
  expect(toasts[0]?.textContent ?? "").toContain(notice);
  expect(attribute(toasts[0] as FakeNode, "data-tone")).toBe("warn");
  expect(w.changed()).toBe(changes + 1);
});

test("list Undo quietly refreshes after going back without a notice", async () => {
  const { w, changes, toasts } = await undoUpdate();
  expect(w.packages[0]?.version).toBe("1.4.0");
  expect(w.changed()).toBe(changes + 1);
  expect(toasts).toHaveLength(0);
});

test("list Undo asks for sign-in again on a 401", async () => {
  const { w, toasts } = await undoUpdate({ status: 401 });
  expect(w.signedOut()).toBe(1);
  expect(toasts).toHaveLength(0);
});

test("Check for updates asks core to look for updates and its tooltip says when it last did; a failed check says why", async () => {
  const w = world({
    registries: [],
    fail: (c) =>
      c.path === "/packages/updates/check" && w.sent("POST", "/packages/updates/check").length > 1
        ? { status: 502, error: { code: "unreachable", message: "the list did not answer" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(lastChecked(m.root)).toBe("Not checked for updates yet");
  expect(m.text()).not.toContain("Not checked for updates yet");
  await press(buttonNamed(m.root, "Check for updates"));
  expect(w.sent("POST", "/packages/updates/check")).toHaveLength(1);
  expect(lastChecked(m.root)).toStartWith("Checked for updates");
  expect(m.text()).not.toContain("Checked for updates");
  await press(buttonNamed(m.root, "Check for updates"));
  expect(m.text()).toContain("Could not check for updates: the list did not answer");
});

test("Check for updates warns about a failed update source and keeps the offer from the working source", async () => {
  const claude = pkg("pluxy/claude", { title: "Claude" });
  const check: UpdatesReply = {
    checked_at: "2026-12-02T09:00:00Z",
    updates: [{ id: claude.id, installed: claude.version, version: "1.5.0", tier: "verified" }],
    errors: ["mirror: timed out"],
  };
  const w = world({
    packages: [claude],
    registries: [registry("official", [claude.id]), registry("mirror", [])],
    fail: ({ path }) => {
      if (path === "/packages/updates/check") {
        claude.update = "1.5.0";
        return { status: 200, body: check };
      }
      if (path === "/packages/updates" && claude.update) return { status: 200, body: check };
    },
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Check for updates"));
  const updates = groupOf(m.root, "ext-updates");
  expect(hasButton(updates, "Update Claude to 1.5.0")).toBe(true);
  expect(updates.textContent).toContain("Could not check 1 update source");
  expect(m.text()).not.toContain("Could not check for updates:");
});

test("Check for updates reports unavailable sources even if the follow-up read fails", async () => {
  const check: UpdatesReply = {
    checked_at: "2026-12-02T09:00:00Z",
    updates: [],
    errors: ["official: timed out", "mirror: unavailable"],
  };
  const w = world({
    registries: [registry("official", []), registry("mirror", [])],
    fail: ({ path }) => {
      if (path === "/packages/updates/check") return { status: 200, body: check };
      if (path === "/packages/updates" && w.sent("POST", "/packages/updates/check").length)
        return { status: 503, error: { code: "unreachable", message: "try later" } };
    },
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Check for updates"));
  expect(groupOf(m.root, "ext-installed").textContent).toContain("Could not check 2 update sources");
  expect(lastChecked(m.root)).not.toBe("Not checked for updates yet");
  expect(m.text()).not.toContain("Could not check for updates:");
});

test("Check for updates clears the saved warning when all update sources are available again", async () => {
  const check: UpdatesReply = {
    checked_at: "2026-12-01T09:00:00Z",
    updates: [],
    errors: ["official: timed out", "mirror: unavailable"],
  };
  const w = world({
    registries: [registry("official", []), registry("mirror", [])],
    fail: ({ path }) => {
      if (path === "/packages/updates" && !w.sent("POST", "/packages/updates/check").length)
        return { status: 200, body: check };
    },
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(hasGroup(m.root, "ext-updates")).toBe(false);
  expect(groupOf(m.root, "ext-installed").textContent).toContain("Could not check 2 update sources");
  await press(buttonNamed(m.root, "Check for updates"));
  expect(m.text()).not.toContain("Could not check");
  expect(lastChecked(m.root)).toStartWith("Checked for updates");
});

test("Try installs for one run and opens the extension's page; Install installs and says so", async () => {
  const w = world({
    registries: [registry("official", [gemini, listed("acme/sunset-themes", { title: "Sunset themes" })])],
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(tabNamed(m.root, "Add more2"));
  await press(buttonNamed(m.root, "Try Sunset themes"));
  expect(posts(w)[0]?.body).toEqual({
    source: { kind: "registry", id: "acme/sunset-themes", registry: "official" },
    enable: true,
    version: "2.0.0",
    trial: true,
  });
  expect(place.hash).toBe("#/extensions/acme/sunset-themes");
  expect(w.toasts.list).toHaveLength(0);

  await press(buttonNamed(m.root, "Install Gemini"));
  expect(posts(w)[1]?.body).toEqual({
    source: { kind: "registry", id: "pluxy/gemini", registry: "official" },
    enable: true,
    version: "2.0.0",
  });
  expect(place.hash).toBe("#/extensions/acme/sunset-themes");
  expect(w.toasts.list[0]).toMatchObject({ title: "Gemini is installed" });
});

test("Install says it is working meanwhile, then the extension is listed as installed", async () => {
  let release: () => void = () => {};
  const hold = new Promise<void>((resolve) => {
    release = resolve;
  });
  const w = world({ hold, hash: "#/extensions?view=add", registries: [registry("official", [gemini])] });
  const m = await w.mount(<ExtensionsPage />);
  const install = buttonNamed(m.root, "Install Gemini");
  await press(install);
  expect(attribute(buttonNamed(m.root, "Install Gemini"), "aria-busy")).toBe("true");
  expect(buttonNamed(m.root, "Try Gemini").disabled).toBe(true);
  release();
  await settle();
  expect(hasRow(m.root, "pluxy/gemini")).toBe(false);
  expect(m.text()).toContain("Every extension on offer is installed.");
  await press(tabNamed(m.root, "Installed3"));
  expect(fine(m.root, "pluxy/gemini")).toEqual(["active", undefined]);
});

test("a refused Install says why under its row, and can be pressed again", async () => {
  const w = world({
    hash: "#/extensions?view=add",
    registries: [registry("official", [gemini])],
    fail: (c) =>
      c.method === "POST" && c.path === "/packages"
        ? { status: 400, error: { code: "bad_request", message: "checksum does not match" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Install Gemini"));
  const alert = all(rowOf(m.root, "pluxy/gemini"), "p").find((p) => attribute(p, "role") === "alert");
  expect(alert?.textContent).toBe("Could not install Gemini: checksum does not match");
  await press(buttonNamed(m.root, "Install Gemini"));
  expect(posts(w)).toHaveLength(2);
});

test("an unverified extension asks first: nothing is sent past the gate until Install anyway, and the retry carries the gate's version and checksum", async () => {
  const w = world({
    hash: "#/extensions?view=add",
    registries: [registry("community", [listed("jo/low-quota-ping", { title: "Low quota ping" })])],
    gate: (a) =>
      a.kind === "install"
        ? gate("jo/low-quota-ping", { version: "2.0.1", source: a.body.source })
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Install Low quota ping"));
  const asked = dialogText(m.root);
  expect(asked).toContain("Install Low quota ping?");
  expect(asked).toContain("by jo · version 2.0.1 · from the community list");
  expect(asked).toContain("Tells you when an account is running low.");
  expect(asked).toContain("No one pluxy trusts has checked this extension.");
  expect(asked).toContain("Runs as a program on this computer, as you.");
  expect(asked).toContain("Hears what happens in pluxy");
  expect(asked).toContain("Sees your accounts' names and e-mail addresses.");
  expect(asked).toContain("Can show you notifications.");
  expect(posts(w)).toHaveLength(1);
  expect(posts(w)[0]?.body).not.toHaveProperty("allow_unverified");
  expect(posts(w)[0]?.body).not.toHaveProperty("expect_sha256");
  expect(w.packages.some((p) => p.id === "jo/low-quota-ping")).toBe(false);

  await press(buttonNamed(m.root, "Cancel"));
  expect(dialogText(m.root)).toBe("");
  expect(posts(w)).toHaveLength(1);
  expect(w.packages.some((p) => p.id === "jo/low-quota-ping")).toBe(false);

  await press(buttonNamed(m.root, "Install Low quota ping"));
  expect(posts(w)).toHaveLength(2);
  await press(buttonNamed(m.root, "Install anyway"));
  expect(posts(w)).toHaveLength(3);
  expect(posts(w)[2]?.body).toEqual({
    source: { kind: "registry", id: "jo/low-quota-ping", registry: "community" },
    enable: true,
    version: "2.0.1",
    allow_unverified: true,
    expect_sha256: SHA,
  });
  expect(w.packages.find((p) => p.id === "jo/low-quota-ping")?.version).toBe("2.0.1");
  expect(dialogText(m.root)).toBe("");
  expect(w.toasts.list[0]).toMatchObject({ title: "Low quota ping is installed" });
});

test("Try on an unverified extension asks with Try anyway, and then opens its page", async () => {
  const w = world({
    hash: "#/extensions?view=add",
    registries: [registry("community", [listed("jo/low-quota-ping", { title: "Low quota ping" })])],
    gate: (a) => (a.kind === "install" ? gate("jo/low-quota-ping", { source: a.body.source }) : undefined),
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Try Low quota ping"));
  expect(dialogText(m.root)).toContain("Try Low quota ping?");
  expect(dialogText(m.root)).toContain("It runs until pluxy restarts, then it is gone unless you keep it.");
  expect(place.hash).not.toBe("#/extensions/jo/low-quota-ping");
  await press(buttonNamed(m.root, "Try anyway"));
  expect(posts(w)[1]?.body).toMatchObject({ trial: true, allow_unverified: true, expect_sha256: SHA });
  expect(place.hash).toBe("#/extensions/jo/low-quota-ping");
});

test("an update that needs consent asks with Update anyway and retries with the checksum", async () => {
  const w = world({
    packages: [pkg("jo/low-quota-ping", { title: "Low quota ping", update: "1.5.0", tier: "unverified" })],
    registries: [],
    gate: (a) => (a.kind === "update" ? gate(a.id, { version: "1.5.0" }) : undefined),
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(groupOf(m.root, "ext-updates"), "Update Low quota ping to 1.5.0"));
  expect(dialogText(m.root)).toContain("Update Low quota ping to 1.5.0?");
  expect(w.sent("POST", "/packages/jo/low-quota-ping/update")).toHaveLength(1);
  expect(w.sent("POST", "/packages/jo/low-quota-ping/update")[0]?.body).toBeUndefined();
  await press(buttonNamed(m.root, "Update anyway"));
  const sent = w.sent("POST", "/packages/jo/low-quota-ping/update");
  expect(sent).toHaveLength(2);
  expect(sent[1]?.body).toEqual({ allow_unverified: true, expect_sha256: SHA });
  expect(w.packages[0]?.version).toBe("1.5.0");
});

test("lists that cannot be read say so with Try again, and are not taken for no lists", async () => {
  let refuse = true;
  const w = world({
    hash: "#/extensions?view=add",
    registries: [registry("community", [listed("jo/low-quota-ping", { title: "Low quota ping" })])],
    fail: (c) =>
      refuse && c.method === "GET" && c.path === "/registries"
        ? { status: 500, error: { code: "internal", message: "core failed" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("Could not read the extension lists: core failed");
  expect(m.text()).not.toContain("pluxy reads no extension lists");
  refuse = false;
  await press(buttonNamed(m.root, "Try again"));
  expect(m.text()).not.toContain("Could not read the extension lists");
  expect(hasButton(m.root, "Install Low quota ping")).toBe(true);
});

test("a retry core refuses keeps the question open and says why inside it", async () => {
  const w = world({
    hash: "#/extensions?view=add",
    registries: [registry("community", [listed("jo/low-quota-ping", { title: "Low quota ping" })])],
    gate: (a) => (a.kind === "install" ? gate("jo/low-quota-ping", { source: a.body.source }) : undefined),
    fail: (c) =>
      c.method === "POST" && (c.body as { allow_unverified?: boolean })?.allow_unverified
        ? { status: 400, error: { code: "bad_request", message: "the file changed since you were asked" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Install Low quota ping"));
  await press(buttonNamed(m.root, "Install anyway"));
  expect(dialogText(m.root)).toContain("Install Low quota ping?");
  expect(dialogText(m.root)).toContain("Could not finish: the file changed since you were asked");
  expect(w.packages.some((p) => p.id === "jo/low-quota-ping")).toBe(false);
});

test("an extension with no version for this computer says so and offers no Try or Install", async () => {
  const w = world({
    hash: "#/extensions?view=add",
    registries: [
      registry("official", [
        listed("acme/arm-only", {
          title: "Arm only",
          releases: [
            {
              version: "1.0.0",
              protocol: [0],
              platforms: ["linux/arm64"],
              runs_here: false,
              why_not: "built for arm64",
            },
          ],
        }),
      ]),
    ],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(rowOf(m.root, "acme/arm-only").textContent).toContain("Not for this computer");
  expect(hasButton(m.root, "Try Arm only")).toBe(false);
  expect(hasButton(m.root, "Install Arm only")).toBe(false);
});

test("with nothing installed it says so, and the tab for more still has what is on offer", async () => {
  const w = world({ packages: [], registries: [registry("official", [gemini])] });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("Nothing installed yet");
  expect(m.text()).toContain("Pick one below, or add one from a link or a file.");
  expect(m.text()).not.toContain("Reading extensions…");
  expect(tabNamed(m.root, "Installed0")).toBeDefined();
  await press(tabNamed(m.root, "Add more1"));
  expect(hasRow(m.root, "pluxy/gemini")).toBe(true);
});

test("with no extension list it says so and points at adding one by hand", async () => {
  const w = world({ hash: "#/extensions?view=add", registries: [] });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("pluxy reads no extension lists");
  expect(m.text()).toContain("You can still add an extension from a link, a folder or a file.");
  expect(m.text()).not.toContain("Every extension on offer is installed.");
  expect(m.text()).not.toContain("Lists:");
  const installed = await world({ registries: [] }).mount(<ExtensionsPage />);
  expect(installed.text()).not.toContain("pluxy reads no extension lists");
});

test("a search that finds nothing says so and Clear search brings the list back", async () => {
  const w = world({ registries: [registry("official", [gemini])] });
  const m = await w.mount(<ExtensionsPage />);
  await type(search(m.root), "zzz");
  expect(m.text()).toContain('No extension matches "zzz".');
  expect(rowIds(m.root)).toEqual([]);
  await press(buttonNamed(m.root, "Clear search"));
  expect(search(m.root).value).toBe("");
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);
  expect(place.hash).toBe("#/extensions");
});

test("a kind with nothing in it says so and Show all brings the rest back", async () => {
  const w = world({
    hash: "#/extensions?view=add&kind=themes",
    registries: [registry("official", [gemini, listed("acme/home-clock", { kinds: ["piece"] })])],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("No extension of this kind yet.");
  await press(buttonNamed(m.root, "Show all"));
  expect(rowIds(m.root)).toHaveLength(2);
});

test("a failed list offers retry and shows its packages once the list recovers", async () => {
  let down = true;
  const w = world({
    hash: "#/extensions?view=add",
    registries: [registry("mirror", [gemini])],
    fail: (c) =>
      down && c.path === "/registries"
        ? { status: 200, body: { registries: [registry("mirror", [], { error: "timed out" })] } }
        : undefined,
    packages: [pkg("pluxy/claude")],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("Could not read the list mirror: timed out");
  expect(m.text()).not.toContain("Every extension on offer is installed.");
  expect(m.text()).not.toContain("pluxy reads no extension lists");
  down = false;
  await press(buttonNamed(m.root, "Try again"));
  expect(w.sent("GET", "/registries")).toHaveLength(2);
  expect(m.text()).not.toContain("timed out");
  expect(hasButton(m.root, "Install Gemini")).toBe(true);
});

test("another list can still offer extensions when one fails", async () => {
  const w = world({
    hash: "#/extensions?view=add",
    registries: [registry("mirror", [], { error: "timed out" }), registry("official", [gemini])],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("Could not read the list mirror: timed out");
  expect(hasButton(m.root, "Install Gemini")).toBe(true);
});

test("while the lists load, the page says so and shows no empty text", async () => {
  let release: () => void = () => {};
  const holdReads = new Promise<void>((resolve) => {
    release = resolve;
  });
  const w = world({ holdReads });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("Reading extensions…");
  expect(m.text()).not.toContain("Nothing installed yet");
  expect(m.text()).not.toContain("Could not read");
  release();
  await settle();
  expect(m.text()).not.toContain("Reading extensions…");
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);
});

test("a list that cannot be read says so and offers Try again, instead of looking empty", async () => {
  let broken = true;
  const w = world({
    fail: (c) =>
      broken && c.path === "/packages"
        ? { status: 500, error: { code: "internal", message: "disk gone" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("Could not read the installed extensions");
  expect(m.text()).toContain("disk gone");
  expect(m.text()).not.toContain("Nothing installed yet");
  expect(rowIds(m.root)).toEqual([]);
  broken = false;
  await press(buttonNamed(m.root, "Try again"));
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);
});

test("safe mode is said once, as a warning", async () => {
  const w = world({ status: { safe_mode: true } });
  const m = await w.mount(<ExtensionsPage />);
  const text =
    "pluxy was started in safe mode, so no extension runs. Start pluxy again normally to leave it.";
  expect(m.text().split(text)).toHaveLength(2);
  const notice = all(m.root, "p").find((n) => n.textContent === text);
  expect(notice && attribute(notice, "data-tone")).toBe("warn");

  const normal = await world().mount(<ExtensionsPage />);
  expect(normal.text()).not.toContain("safe mode");
});

test("an extension that is starting is read again until it runs, and nothing is polled otherwise", async () => {
  jest.useFakeTimers();
  const reads = (w: ReturnType<typeof world>) =>
    w.sent("GET", "/packages").filter((c) => c.path === "/packages").length;
  const w = world({
    packages: [pkg("pluxy/claude", { title: "Claude", state: "starting" })],
    registries: [],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(stateOf(m.root, "pluxy/claude")).toBe("Starting");
  const first = reads(w);
  (w.packages[0] as Package).state = "active";
  await w.advance(5_000);
  expect(reads(w)).toBeGreaterThan(first);
  expect(fine(m.root, "pluxy/claude")).toEqual(["active", undefined]);
  const settled = reads(w);
  await w.advance(60_000);
  expect(reads(w)).toBe(settled);
});

test("with an event stream, a package change reads the list again, and a starting extension is not polled", async () => {
  jest.useFakeTimers();
  const stream: Stream = {};
  const w = world({
    stream,
    packages: [pkg("pluxy/claude", { title: "Claude", state: "starting" })],
    registries: [],
  });
  const m = await w.mount(<ExtensionsPage />);
  await w.emit({ type: "ready" });
  const reads = () => w.sent("GET", "/packages").filter((c) => c.path === "/packages").length;
  const checks = () => w.sent("GET", "/packages/updates").length;
  const before = { packages: reads(), updates: checks() };
  await w.advance(60_000);
  expect(reads()).toBe(before.packages);

  w.packages.push(pkg("acme/sunset", { title: "Sunset", state: "active" }));
  await w.emit({
    type: "package.changed",
    data: { id: "acme/sunset", old_state: "not_installed", state: "active" },
  });
  expect(reads()).toBe(before.packages + 1);
  expect(checks()).toBe(before.updates + 1);
  expect(fine(m.root, "acme/sunset")).toEqual(["active", undefined]);

  const p = w.packages[1] as Package;
  p.enabled = false;
  p.state = "disabled";
  await w.emit({
    type: "package.changed",
    data: { id: "acme/sunset", old_state: "active", state: "disabled" },
  });
  expect(stateOf(m.root, "acme/sunset")).toBe("Turned off");

  w.packages.splice(1, 1);
  await w.emit({
    type: "package.changed",
    data: { id: "acme/sunset", old_state: "disabled", state: "not_installed" },
  });
  expect(hasRow(m.root, "acme/sunset")).toBe(false);

  const afterRemoval = reads();
  await w.emit({ type: "ready" });
  expect(reads()).toBe(afterRemoval + 1);
  await w.emit({ type: "package.changed", lost: 3, data: { id: "x", old_state: "a", state: "b" } });
  expect(reads()).toBe(afterRemoval + 2);
});

async function startingWithStream() {
  jest.useFakeTimers();
  const stream: Stream = {};
  const w = world({
    stream,
    packages: [pkg("pluxy/claude", { title: "Claude", state: "starting" })],
    registries: [],
  });
  const m = await w.mount(<ExtensionsPage />);
  const reads = () => w.sent("GET", "/packages").filter((c) => c.path === "/packages").length;
  return { w, m, reads };
}

test("a host with events whose stream is refused as unsupported still reads a starting extension again", async () => {
  const { w, m, reads } = await startingWithStream();
  await w.end("unsupported");
  (w.packages[0] as Package).state = "active";
  const before = reads();
  await w.advance(5_000);
  expect(reads()).toBeGreaterThan(before);
  expect(fine(m.root, "pluxy/claude")).toEqual(["active", undefined]);
});

test("a stream that ends and is not live again is polled meanwhile, and polling stops at the next ready", async () => {
  const { w, reads } = await startingWithStream();
  await w.emit({ type: "ready" });
  const live = reads();
  await w.advance(30_000);
  expect(reads()).toBe(live);

  await w.end("status 502");
  const ended = reads();
  await w.advance(4_000);
  expect(reads()).toBe(ended);
  await w.advance(1_500);
  expect(reads()).toBeGreaterThan(ended);

  await w.emit({ type: "ready" });
  const again = reads();
  await w.advance(30_000);
  expect(reads()).toBe(again);
});

test("Add from a link, folder or file opens the dialog, and what it adds opens that extension's page", async () => {
  const w = world({ registries: [] });
  const m = await w.mount(<ExtensionsPage />);
  expect(dialogText(m.root)).toBe("");
  await press(buttonNamed(m.root, "Add from a link, folder or file"));
  expect(dialogText(m.root)).toContain("Add an extension");
  await tick(segment(m.root, "Folder"), true);
  const path = all(m.root, "input").find((i) => attribute(i, "placeholder") === "/home/you/my-extension");
  await type(path as FakeNode, "/home/you/notes");
  await press(buttonNamed(withPart(m.root, "dialog")[0] as FakeNode, "Install"));
  expect(posts(w)[0]?.body).toEqual({ source: { kind: "folder", path: "/home/you/notes" }, enable: true });
  expect(place.hash).toBe("#/extensions/acme/folder-added");
  expect(dialogText(m.root)).toBe("");
});

test("an extension its home has is From your home in the list, is not offered its update, and the device's own are not marked", async () => {
  const w = world({
    packages: [
      pkg("pluxy/claude", {
        title: "Claude",
        kinds: ["provider"],
        tier: "bundled",
        update: "1.5.0",
        home: "Desk home",
      }),
      pkg("pluxy/codex", { title: "Codex", kinds: ["provider"], tier: "bundled" }),
    ],
    registries: [],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(hasGroup(m.root, "ext-updates")).toBe(false);
  expect(withPart(rowOf(m.root, "pluxy/claude"), "state-chip").map((c) => c.textContent)).toEqual([
    "From your home",
  ]);
  expect(hasButton(rowOf(m.root, "pluxy/claude"), "Update Claude to 1.5.0")).toBe(false);
  expect(rowOf(m.root, "pluxy/claude").textContent).not.toContain("Update to 1.5.0");
  expect(withPart(rowOf(m.root, "pluxy/codex"), "state-chip")).toEqual([]);
});
