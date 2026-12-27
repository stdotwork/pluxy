import { expect, jest, test } from "bun:test";
import type { Package, UpdatesReply } from "../kit/api";
import { ToastStack } from "../kit/base";
import { extensionHref, extensionsHash } from "../kit/extensions/links";
import type { Reply } from "../kit/host";
import { ExtensionsPage, extensionsAddress } from "../kit/pages/extensions";
import {
  attribute,
  buttonNamed,
  copy,
  dialogText,
  gate,
  groupOf,
  hasButton,
  hasRow,
  lifecycle,
  linkNamed,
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
const switchWord = (row: FakeNode) =>
  all(row, "input").some((n) => attribute(n, "aria-checked") === "true") ? "On" : "Turned off";
const stateOf = (root: FakeNode, id: string) =>
  withPart(rowOf(root, id), "state-chip")[0]?.textContent ?? switchWord(rowOf(root, id));
const trustOf = (root: FakeNode, id: string) => withPart(rowOf(root, id), "ext-trust")[0];
const FINE = ["On"];
const fine = (root: FakeNode, id: string) => [
  attribute(rowOf(root, id), "data-state"),
  FINE.includes(stateOf(root, id) ?? "") ? "fine" : stateOf(root, id),
];
const updatesBand = (root: FakeNode) => withPart(root, "ext-updates")[0];
const isOn = (n: FakeNode) => attribute(n, "aria-selected") === "true";
const posts = (w: ReturnType<typeof world>) =>
  w.sent("POST", "/packages").filter((c) => c.path === "/packages");

test("extensions are grouped by what they do, each saying what it adds, where it shows and its state", async () => {
  const w = world({
    registries: [registry("official", [gemini])],
    copies: [copy("pluxy/claude", { memory_bytes: 25 * 1024 * 1024 })],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex", "pluxy/gemini"]);
  expect(all(groupOf(m.root, "providers"), "h2")[0]?.textContent).toBe("Use a provider");
  const claude = rowOf(m.root, "pluxy/claude");
  expect(attribute(all(claude, "a")[0] as FakeNode, "href")).toBe("#/extensions/pluxy/claude");
  expect(claude.textContent).not.toContain("1.4.0");
  expect(claude.textContent).not.toContain("25 MB");
  expect(attribute(linkNamed(claude, "Add an account"), "href")).toBe(
    "#/add-account?provider=pluxy%2Fclaude",
  );
  expect(stateOf(m.root, "pluxy/claude")).toBe("On");
  expect(stateOf(m.root, "pluxy/codex")).toBe("Turned off");
  expect(trustOf(m.root, "pluxy/gemini")?.textContent).toBe("Comes with pluxy");
  expect(attribute(rowOf(m.root, "pluxy/gemini"), "data-state")).toBe("available");
  expect(m.text()).toContain("pluxy reads 1 list: official.");
});

test("the tabs count and show all, the installed or the ones not installed, and a search keeps to them", async () => {
  const w = world({
    registries: [registry("official", [gemini, listed("acme/claude-notes", { title: "Claude notes" })])],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(isOn(tabNamed(m.root, "All4"))).toBe(true);
  await press(tabNamed(m.root, "Not installed2"));
  expect(place.replaced.at(-1)).toBe("#/extensions?show=available");
  expect(rowIds(m.root)).toEqual(["pluxy/gemini", "acme/claude-notes"]);
  await press(tabNamed(m.root, "Installed2"));
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);
  await press(tabNamed(m.root, "All4"));
  await type(search(m.root), "claude");
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "acme/claude-notes"]);
  expect(place.replaced.at(-1)).toBe("#/extensions?q=claude");
});

test("the switch on a row turns an extension off at once and offers Undo", async () => {
  const w = world({ registries: [] });
  const m = await w.mount(<ExtensionsPage />);
  const power = all(rowOf(m.root, "pluxy/claude"), "input")[0] as FakeNode;
  expect(attribute(power, "aria-label")).toBe("Claude is on");
  await tick(power, false);
  expect(w.sent("POST", "/packages/pluxy/claude/disable")).toHaveLength(1);
  expect(stateOf(m.root, "pluxy/claude")).toBe("Turned off");
  expect(w.toasts.list[0]).toMatchObject({ kind: "undo", title: "Claude is turned off" });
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
  const wanted: [string, string[]][] = [
    ["acme", ["acme/sunset-themes"]],
    ["warm", ["acme/sunset-themes"]],
    ["themes", ["acme/sunset-themes"]],
    ["provider", ["pluxy/claude", "pluxy/codex", "pluxy/gemini"]],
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
    expect(extensionsAddress(place.hash).query).toBe(query);
  }
  await type(search(m.root), "cafe");
  expect(rowIds(m.root)).toEqual([]);
});

test("an address with a place or a purpose narrows the list, and one press shows every extension", async () => {
  const lists = [
    registry("official", [
      listed("acme/home-clock", { title: "Home clock", kinds: ["piece"], slots: ["home.card"] }),
      listed("acme/sunset-themes", { kinds: ["theme"] }),
    ]),
  ];
  const w = world({ hash: "#/extensions?slot=home.card", registries: lists });
  const m = await w.mount(<ExtensionsPage />);
  expect(rowIds(m.root)).toEqual(["acme/home-clock"]);
  expect(buttonNamed(m.root, "Show every extension").textContent).toBe("Shown on Overview");
  await press(buttonNamed(m.root, "Show every extension"));
  expect(rowIds(m.root)).toHaveLength(4);

  const themes = await world({ hash: "#/extensions?view=add&kind=themes", registries: lists }).mount(
    <ExtensionsPage />,
  );
  expect(rowIds(themes.root)).toEqual(["acme/sunset-themes"]);
});

test("the address of the list is read and written the same way", () => {
  const none = { show: "all", query: "", slot: undefined, purpose: undefined, pick: undefined } as const;
  expect(extensionsAddress("#/extensions")).toEqual(none);
  const full = {
    show: "available",
    query: "a b",
    slot: "home.card",
    purpose: "look",
    pick: "acme/sunset-themes",
  } as const;
  expect(extensionsHash(full)).toBe(
    "#/extensions/acme/sunset-themes?show=available&q=a+b&slot=home.card&for=look",
  );
  expect(extensionsAddress(extensionsHash(full))).toEqual(full);
  expect(extensionsAddress("#/extensions?for=nonsense").purpose).toBeUndefined();
  expect(extensionsAddress("#/extensions?show=available").show).toBe("available");
  expect(extensionsHash(none)).toBe("#/extensions");
  expect(extensionHref("acme/sunset-themes")).toBe("#/extensions/acme/sunset-themes");
});

test("trust badges say who vouches: Comes with pluxy, Verified, Verified by a key, Unverified and Withdrawn", async () => {
  const w = world({
    hash: "#/extensions?show=available",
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
  expect(badge("pluxy/own")).toEqual(["Comes with pluxy", "bundled"]);
  expect(badge("acme/official-made")).toEqual(["Verified", "verified"]);
  expect(badge("acme/partner-made")).toEqual(["Verified by acme-co", "verified"]);
  expect(badge("acme/partner-unchecked")).toEqual(["Unverified", "unverified"]);
  expect(badge("jo/loose")).toEqual(["Unverified", "unverified"]);
  await press(tabNamed(m.root, "Installed1"));
  expect(badge("acme/old")).toEqual(["Withdrawn", "revoked"]);
  expect(stateOf(m.root, "acme/old")).toBe("Withdrawn");
});

test("updates are named in one line with one button, and each row has its own", async () => {
  const w = world({
    packages: [
      pkg("pluxy/claude", { title: "Claude", kinds: ["provider"], tier: "bundled", update: "1.5.0" }),
      pkg("pluxy/codex", { title: "Codex", kinds: ["provider"], tier: "bundled", update: "1.6.0" }),
    ],
    registries: [],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(updatesBand(m.root)?.textContent).toContain("2 updates Claude 1.5.0, Codex 1.6.0");
  await press(buttonNamed(m.root, "Update Claude to 1.5.0"));
  expect(w.sent("POST", "/packages/pluxy/claude/update")).toHaveLength(1);
  expect(w.toasts.list[0]).toMatchObject({
    kind: "undo",
    title: "Claude is updated to 1.5.0",
    body: "Undo goes back to 1.4.0.",
  });
  expect(updatesBand(m.root)?.textContent).toContain("1 update Codex 1.6.0");
  await press(buttonNamed(m.root, "Update"));
  expect(w.sent("POST", "/packages/pluxy/codex/update")).toHaveLength(1);
  expect(updatesBand(m.root)).toBeUndefined();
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
  expect(updatesBand(m.root)).toBeUndefined();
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
  expect(toasts[0]?.textContent ?? "").toContain("Could not undo that for Claude");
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

test("Check for updates asks core to look for updates and says when it last did; a failed check says why", async () => {
  const w = world({
    registries: [],
    fail: (c) =>
      c.path === "/packages/updates/check" && w.sent("POST", "/packages/updates/check").length > 1
        ? { status: 502, error: { code: "unreachable", message: "the list did not answer" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(withPart(m.root, "ext-checked")).toHaveLength(0);
  await press(buttonNamed(m.root, "Check for updates"));
  expect(w.sent("POST", "/packages/updates/check")).toHaveLength(1);
  expect(withPart(m.root, "ext-checked")[0]?.textContent).toStartWith("Checked ");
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
  expect(hasButton(m.root, "Update Claude to 1.5.0")).toBe(true);
  expect(m.text()).toContain("Could not check 1 update source");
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
  expect(m.text()).toContain("Could not check 2 update sources");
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
  expect(updatesBand(m.root)).toBeUndefined();
  expect(m.text()).toContain("Could not check 2 update sources");
  await press(buttonNamed(m.root, "Check for updates"));
  expect(m.text()).not.toContain("Could not check");
  expect(withPart(m.root, "ext-checked")[0]?.textContent).toStartWith("Checked ");
});

test("Install says it is working meanwhile, then the extension is listed as installed", async () => {
  let release: () => void = () => {};
  const hold = new Promise<void>((resolve) => {
    release = resolve;
  });
  const w = world({
    hold,
    hash: "#/extensions?show=available",
    registries: [registry("official", [gemini])],
  });
  const m = await w.mount(<ExtensionsPage />);
  const install = buttonNamed(m.root, "Install Gemini");
  await press(install);
  expect(attribute(buttonNamed(m.root, "Install Gemini"), "aria-busy")).toBe("true");
  release();
  await settle();
  expect(hasRow(m.root, "pluxy/gemini")).toBe(false);
  await press(tabNamed(m.root, "Installed3"));
  expect(fine(m.root, "pluxy/gemini")).toEqual(["active", "fine"]);
});

test("a refused Install says why under its row, and can be pressed again", async () => {
  const w = world({
    hash: "#/extensions?show=available",
    registries: [registry("official", [gemini])],
    fail: (c) =>
      c.method === "POST" && c.path === "/packages"
        ? { status: 400, error: { code: "bad_request", message: "checksum does not match" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Install Gemini"));
  const alert = all(rowOf(m.root, "pluxy/gemini"), "p").find((p) => attribute(p, "role") === "alert");
  expect(alert?.textContent).toBe("That did not work: checksum does not match");
  await press(buttonNamed(m.root, "Install Gemini"));
  expect(posts(w)).toHaveLength(2);
});

test("an unverified extension asks first: nothing is sent past the gate until Install anyway, and the retry carries the gate's version and checksum", async () => {
  const w = world({
    hash: "#/extensions?show=available",
    registries: [
      registry("community", [listed("jo/low-quota-ping", { title: "Low quota ping" })]),
      registry("partners", [
        listed("jo/low-quota-ping", {
          title: "Low quota ping",
          tier: "verified",
          signer: "acme-co",
          releases: [{ version: "3.0.0", protocol: [0], platforms: ["linux/arm64"], runs_here: false }],
        }),
      ]),
    ],
    gate: (a) =>
      a.kind === "install"
        ? gate("jo/low-quota-ping", { version: "2.0.1", source: a.body.source })
        : undefined,
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(rowOf(m.root, "jo/low-quota-ping").textContent).toContain("Unverified");
  expect(posts(w)).toHaveLength(0);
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

test("Update all asks separately after Cancel and approval, and Close declines the last update", async () => {
  const w = world({
    packages: [
      pkg("jo/first", { title: "First", update: "2.0.0" }),
      pkg("jo/second", { title: "Second", update: "2.0.0" }),
      pkg("jo/third", { title: "Third", update: "2.0.0" }),
      pkg("jo/trusted", { title: "Trusted", update: "2.0.0", tier: "verified" }),
    ],
    registries: [],
    gate: (a) => {
      if (a.kind !== "update" || a.id === "jo/trusted") return;
      if (a.id === "jo/first") return gate(a.id, { title: "First" });
      if (a.id === "jo/second") return gate(a.id, { title: "Second", sha256: "cd".repeat(32) });
      return gate(a.id, { title: "Third", sha256: "ef".repeat(32) });
    },
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Update all"));
  expect(dialogText(m.root)).toContain("Update First to 2.0.0?");
  expect(w.packages[3]?.version).toBe("2.0.0");
  await press(buttonNamed(m.root, "Cancel"));
  expect(dialogText(m.root)).toContain("Update Second to 2.0.0?");
  expect(w.sent("POST", "/packages/").every((c) => !c.body)).toBe(true);
  await press(buttonNamed(m.root, "Update anyway"));
  expect(dialogText(m.root)).toContain("Update Third to 2.0.0?");
  await press(buttonNamed(m.root, "Close"));
  expect(dialogText(m.root)).toBe("");
  expect(w.sent("POST", "/packages/").filter((c) => c.body)).toEqual([
    {
      method: "POST",
      path: "/packages/jo/second/update",
      body: { allow_unverified: true, expect_sha256: "cd".repeat(32) },
    },
  ]);
  expect(updatesBand(m.root)?.textContent).toContain("2 updates First 2.0.0, Third 2.0.0");
});

test("an update that needs consent asks with Update anyway and retries with the checksum", async () => {
  const w = world({
    packages: [pkg("jo/low-quota-ping", { title: "Low quota ping", update: "1.5.0", tier: "unverified" })],
    registries: [],
    gate: (a) => (a.kind === "update" ? gate(a.id, { version: "1.5.0" }) : undefined),
  });
  const m = await w.mount(<ExtensionsPage />);
  await press(buttonNamed(m.root, "Update Low quota ping to 1.5.0"));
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
    hash: "#/extensions?show=available",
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
    hash: "#/extensions?show=available",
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

test("an extension with no version for this computer says so and offers no Install", async () => {
  const w = world({
    hash: "#/extensions?show=available",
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
  expect(hasButton(m.root, "Install Arm only")).toBe(false);
});

test("with nothing installed the page still offers what the lists have", async () => {
  const w = world({ packages: [], registries: [registry("official", [gemini])] });
  const m = await w.mount(<ExtensionsPage />);
  expect(hasButton(m.root, "Install Gemini")).toBe(true);
});

test("with no extension list it says so and points at adding one by hand", async () => {
  const m = await world({ registries: [] }).mount(<ExtensionsPage />);
  expect(m.text()).toContain("pluxy reads no extension lists.");
  expect(m.text()).toContain("You can also add one from a link, a folder or a file.");
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex"]);
});

test("a search that finds nothing says so and Show all brings the list back", async () => {
  const w = world({ registries: [registry("official", [gemini])] });
  const m = await w.mount(<ExtensionsPage />);
  await type(search(m.root), "zzz");
  expect(m.text()).toContain('No extension matches "zzz".');
  expect(rowIds(m.root)).toEqual([]);
  await press(buttonNamed(m.root, "Show all"));
  expect(search(m.root).value).toBe("");
  expect(rowIds(m.root)).toHaveLength(3);
  expect(place.hash).toBe("#/extensions");
});

test("a failed list offers retry and shows its packages once the list recovers", async () => {
  let down = true;
  const w = world({
    hash: "#/extensions?show=available",
    registries: [registry("mirror", [gemini])],
    fail: (c) =>
      down && c.path === "/registries"
        ? { status: 200, body: { registries: [registry("mirror", [], { error: "timed out" })] } }
        : undefined,
    packages: [pkg("pluxy/claude")],
  });
  const m = await w.mount(<ExtensionsPage />);
  expect(m.text()).toContain("Could not read the list mirror: timed out");
  expect(m.text()).not.toContain("pluxy reads no extension lists");
  down = false;
  await press(buttonNamed(m.root, "Try again"));
  expect(w.sent("GET", "/registries")).toHaveLength(2);
  expect(m.text()).not.toContain("timed out");
  expect(hasButton(m.root, "Install Gemini")).toBe(true);
});

test("another list can still offer extensions when one fails", async () => {
  const w = world({
    hash: "#/extensions?show=available",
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
  expect(m.text()).not.toContain("Could not read");
  release();
  await settle();
  expect(m.text()).not.toContain("Reading extensions…");
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex", "pluxy/gemini"]);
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
  expect(rowIds(m.root)).toEqual([]);
  broken = false;
  await press(buttonNamed(m.root, "Try again"));
  expect(rowIds(m.root)).toEqual(["pluxy/claude", "pluxy/codex", "pluxy/gemini"]);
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
  expect(fine(m.root, "pluxy/claude")).toEqual(["active", "fine"]);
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
  expect(fine(m.root, "acme/sunset")).toEqual(["active", "fine"]);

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
  expect(fine(m.root, "pluxy/claude")).toEqual(["active", "fine"]);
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
  expect(updatesBand(m.root)).toBeUndefined();
  expect(rowOf(m.root, "pluxy/claude").textContent).toContain("From your home");
  expect(hasButton(rowOf(m.root, "pluxy/claude"), "Update Claude to 1.5.0")).toBe(false);
  expect(rowOf(m.root, "pluxy/claude").textContent).not.toContain("Update to 1.5.0");
  expect(rowOf(m.root, "pluxy/codex").textContent).not.toContain("From your home");
});
