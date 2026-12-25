import { expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Package } from "../kit/api";
import { ExtensionPage, extensionAddress } from "../kit/pages/extension";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import {
  attribute,
  buttonNamed,
  copy,
  dialogText,
  gate,
  hasButton,
  lifecycle,
  linkNamed,
  listed,
  pkg,
  place,
  press,
  registry,
  SHA,
  type Stream,
  submit,
  tick,
  type,
  withClass,
  withPart,
  world,
} from "./extensionsWorld";
import { all, type FakeNode, openInfo, settle } from "./fakeDom";
import { account } from "./setupWorld";

lifecycle();

const CLAUDE = "#/extensions/pluxy/claude";
const claude = (more: Partial<Package> = {}) =>
  pkg("pluxy/claude", { title: "Claude", kinds: ["provider"], tier: "bundled", ...more });
const sunset = (more: Partial<Package> = {}) =>
  pkg("acme/sunset-themes", {
    title: "Sunset themes",
    kinds: ["theme"],
    tier: "verified",
    signer: "acme-co",
    version: "1.0.0",
    ...more,
  });

const title = (root: FakeNode) => all(root, "h1")[0]?.textContent;
const region = (root: FakeNode, name: string) => {
  const found = all(root, "section").find((s) => {
    const label = attribute(s, "aria-labelledby");
    return (
      label !== undefined &&
      all(root, "h2").some((h) => attribute(h, "id") === label && h.textContent === name)
    );
  });
  if (!found) throw new Error(`no region ${name}`);
  return found;
};
const stateOf = (root: FakeNode) => withPart(root, "state-chip")[0]?.textContent;
const fine = (root: FakeNode) => [
  attribute(withPart(root, "ext-detail")[0] as FakeNode, "data-state"),
  stateOf(root),
];
const heroLine = (root: FakeNode) => withClass(root, "ext-hero-line")[0]?.textContent;
const callout = (root: FakeNode) => withPart(root, "ext-callout")[0];
const notices = (root: FakeNode) => withClass(root, "notice").map((n) => n.textContent);
const deletes = (w: ReturnType<typeof world>) => w.sent("DELETE", "/packages/");

test("an installed extension's page has its title and the two sections, with no trust badge when it comes with pluxy and no state chip when it is on", async () => {
  const w = world({ hash: CLAUDE, accounts: [account("acc_1", { extension: "pluxy/claude" })] });
  const m = await w.mount(<ExtensionPage />);
  expect(title(m.root)).toBe("Claude");
  expect(withPart(m.root, "ext-trust")).toHaveLength(0);
  expect(fine(m.root)).toEqual(["active", undefined]);
  expect(heroLine(m.root)).toBe("by pluxy · AI service · version 1.4.0");
  expect(attribute(withPart(m.root, "ext-detail")[0] as FakeNode, "data-package")).toBe("pluxy/claude");

  const adds = region(m.root, "What it adds");
  expect(adds.textContent).toContain("AI service");
  expect(adds.textContent).toContain("1 account uses it");
  expect(attribute(linkNamed(adds, "Open Accounts"), "href")).toBe("#/accounts");

  const can = region(m.root, "What it can see and do");
  expect(can.textContent).toContain(
    "Made by pluxy and shipped with this copy of pluxy, so it is as trusted as pluxy itself.",
  );
  expect(can.textContent).toContain("Runs as its own program on this computer, with your permissions.");
  expect(can.textContent).toContain("Connects pluxy to an AI service.");
});

test("a provider no account uses yet leads to adding an account", async () => {
  const w = world({ hash: CLAUDE });
  const m = await w.mount(<ExtensionPage />);
  const adds = region(m.root, "What it adds");
  expect(adds.textContent).toContain("No account uses it yet.");
  expect(attribute(linkNamed(adds, "Add an account"), "href")).toBe("#/add-account?provider=pluxy%2Fclaude");
});

test("an unverified extension's page says no one trusted has checked it, and lists what it asked for", async () => {
  const w = world({
    hash: "#/extensions/jo/low-quota-ping",
    packages: [
      pkg("jo/low-quota-ping", {
        title: "Low quota ping",
        kinds: ["listener"],
        tier: "unverified",
        permissions: ["accounts.read", "notify", "net.fetch"],
      }),
    ],
    registries: [],
  });
  const m = await w.mount(<ExtensionPage />);
  const can = region(m.root, "What it can see and do").textContent;
  expect(can).toContain("No one pluxy trusts has checked this extension.");
  expect(can).toContain("Runs as a program on this computer, as you.");
  expect(can).toContain("Sees your accounts' names and e-mail addresses.");
  expect(can).toContain("Can show you notifications.");
  expect(can).toContain("Asks to net.fetch.");
  expect(withPart(m.root, "ext-trust")[0]?.textContent).toBe("Unverified");
});

test("an extension that is only on offer shows Try it and Install, and Install installs it", async () => {
  const w = world({
    hash: "#/extensions/pluxy/gemini",
    registries: [
      registry("official", [
        listed("pluxy/gemini", { title: "Gemini", kinds: ["provider"], tier: "bundled" }),
      ]),
    ],
  });
  const m = await w.mount(<ExtensionPage />);
  expect(title(m.root)).toBe("Gemini");
  expect(stateOf(m.root)).toBe("Not installed");
  expect(heroLine(m.root)).toBe("by pluxy · AI service · version 2.0.0");
  expect(hasButton(m.root, "Try it")).toBe(true);
  expect(attribute(linkNamed(m.root, "Back to Extensions"), "href")).toBe("#/extensions");
  expect(withPart(m.root, "ext-more")).toHaveLength(0);
  expect(w.sent("GET", "/extensions/pluxy/gemini/config")).toHaveLength(0);

  await press(buttonNamed(m.root, "Install"));
  expect(w.sent("POST", "/packages")[0]?.body).toEqual({
    source: { kind: "registry", id: "pluxy/gemini", registry: "official" },
    enable: true,
    version: "2.0.0",
  });
  expect(fine(m.root)).toEqual(["active", undefined]);
  expect(w.toasts.list[0]).toMatchObject({ title: "Gemini is installed" });
  expect(hasButton(m.root, "Install")).toBe(false);
});

test("an unverified extension on offer asks first, and its retry carries the gate's version and checksum", async () => {
  const w = world({
    hash: "#/extensions/jo/low-quota-ping",
    registries: [registry("community", [listed("jo/low-quota-ping", { title: "Low quota ping" })])],
    gate: (a) =>
      a.kind === "install"
        ? gate("jo/low-quota-ping", { version: "2.0.1", source: a.body.source })
        : undefined,
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Install"));
  expect(dialogText(m.root)).toContain("Install Low quota ping?");
  expect(dialogText(m.root)).toContain("No one pluxy trusts has checked this extension.");
  expect(w.sent("POST", "/packages")).toHaveLength(1);
  expect(w.sent("POST", "/packages")[0]?.body).not.toHaveProperty("allow_unverified");
  expect(w.packages.some((p) => p.id === "jo/low-quota-ping")).toBe(false);

  await press(buttonNamed(m.root, "Cancel"));
  expect(w.sent("POST", "/packages")).toHaveLength(1);
  expect(w.packages.some((p) => p.id === "jo/low-quota-ping")).toBe(false);

  await press(buttonNamed(m.root, "Install"));
  await press(buttonNamed(m.root, "Install anyway"));
  const sent = w.sent("POST", "/packages");
  expect(sent).toHaveLength(3);
  expect(sent[2]?.body).toEqual({
    source: { kind: "registry", id: "jo/low-quota-ping", registry: "community" },
    enable: true,
    version: "2.0.1",
    allow_unverified: true,
    expect_sha256: SHA,
  });
  expect(fine(m.root)).toEqual(["active", undefined]);
});

test("Try it runs it once and the page shows it on trial, with Keep it and Remove it", async () => {
  const w = world({
    hash: "#/extensions/acme/sunset-themes",
    packages: [],
    registries: [
      registry("official", [listed("acme/sunset-themes", { title: "Sunset themes", kinds: ["theme"] })]),
    ],
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Try it"));
  expect(w.sent("POST", "/packages")[0]?.body).toMatchObject({ trial: true, version: "2.0.0" });
  expect(w.toasts.list).toHaveLength(0);
  expect(stateOf(m.root)).toBe("On trial");
  const note = callout(m.root) as FakeNode;
  expect(note.textContent).toContain("On trial");
  expect(note.textContent).toContain(
    "It runs until pluxy restarts, then it is gone. Keep it to make it stay.",
  );
  expect(hasButton(m.root, "Turn off")).toBe(false);
  expect(hasButton(m.root, "Keep it")).toBe(true);
  expect(hasButton(m.root, "Remove it")).toBe(true);
});

test("Keep it makes a trial stay, and Remove it removes it and goes back to the list", async () => {
  const w = world({
    hash: "#/extensions/acme/sunset-themes",
    packages: [sunset({ trial: true })],
    registries: [],
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Keep it"));
  expect(w.sent("POST", "/packages/acme/sunset-themes/keep")).toHaveLength(1);
  expect(w.packages[0]?.trial).toBeUndefined();
  expect(fine(m.root)).toEqual(["active", undefined]);
  expect(callout(m.root)).toBeUndefined();
  expect(w.changed()).toBeGreaterThan(0);

  const trial = world({
    hash: "#/extensions/acme/sunset-themes",
    packages: [sunset({ trial: true })],
    registries: [],
  });
  const t = await trial.mount(<ExtensionPage />);
  await press(buttonNamed(t.root, "Remove it"));
  expect(deletes(trial)).toEqual([
    { method: "DELETE", path: "/packages/acme/sunset-themes", body: undefined },
  ]);
  expect(place.hash).toBe("#/extensions");
});

test("an extension nobody offers and nobody installed says so, with a way back", async () => {
  const w = world({ hash: "#/extensions/acme/nope" });
  const m = await w.mount(<ExtensionPage />);
  expect(m.text()).toContain("No extension called acme/nope");
  expect(m.text()).toContain("It is not installed, and no list pluxy reads offers it.");
  expect(attribute(linkNamed(m.root, "Back to Extensions"), "href")).toBe("#/extensions");
});

test("while it reads, the page says so; when it cannot read, it offers Try again", async () => {
  let release: () => void = () => {};
  const holdReads = new Promise<void>((resolve) => {
    release = resolve;
  });
  const slow = world({ hash: CLAUDE, holdReads });
  const s = await slow.mount(<ExtensionPage />);
  expect(s.text()).toContain("Reading this extension…");
  expect(s.text()).not.toContain("No extension called");
  release();
  await settle();
  expect(title(s.root)).toBe("Claude");

  let broken = true;
  const w = world({
    hash: CLAUDE,
    fail: (c) =>
      broken && c.path === "/packages"
        ? { status: 500, error: { code: "internal", message: "disk gone" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionPage />);
  expect(m.text()).toContain("Could not read this extension");
  expect(m.text()).toContain("disk gone");
  expect(m.text()).not.toContain("No extension called");
  broken = false;
  await press(buttonNamed(m.root, "Try again"));
  expect(title(m.root)).toBe("Claude");
});

test("an extension missing from an unread list can be found by retrying that list", async () => {
  const lists = [registry("community", [], { error: "connection refused", packages: undefined })];
  const w = world({ hash: "#/extensions/acme/notes", packages: [], registries: lists });
  const m = await w.mount(<ExtensionPage />);
  expect(m.text()).toContain("community: connection refused");
  expect(m.text()).not.toContain("No extension called");

  lists[0] = registry("community", [listed("acme/notes", { title: "Notes" })]);
  await press(buttonNamed(m.root, "Try again"));
  expect(title(m.root)).toBe("Notes");
  expect(hasButton(m.root, "Install")).toBe(true);
  expect(m.text()).not.toContain("connection refused");
});

test("an installed extension remains readable when an extension list fails", async () => {
  const lists = [registry("community", [], { error: "connection refused", packages: undefined })];
  const w = world({ hash: CLAUDE, registries: lists });
  const m = await w.mount(<ExtensionPage />);
  expect(title(m.root)).toBe("Claude");
  expect(m.text()).toContain("community: connection refused");
  expect(hasButton(m.root, "Turn off")).toBe(true);

  lists[0] = registry("community", []);
  await press(buttonNamed(m.root, "Try again"));
  expect(title(m.root)).toBe("Claude");
  expect(m.text()).not.toContain("connection refused");
});

test("an extension paused in safe mode says how to run it again", async () => {
  const w = world({ hash: CLAUDE, status: { safe_mode: true }, packages: [claude({ state: "stopped" })] });
  const m = await w.mount(<ExtensionPage />);
  expect(stateOf(m.root)).toBe("Paused in safe mode");
  expect(m.text()).toContain("Start pluxy again normally to run extensions.");
});

test("the address names the extension, including when its ID is encoded", () => {
  expect(extensionAddress("#/extensions/acme/sunset-themes")).toBe("acme/sunset-themes");
  expect(extensionAddress("#/extensions/acme/sunset%2Dthemes?x=1")).toBe("acme/sunset-themes");
  expect(extensionAddress("#/extensions/")).toBeUndefined();
  expect(extensionAddress("#/extensions")).toBeUndefined();
  expect(extensionAddress("#/accounts/acc_1")).toBeUndefined();
  expect(extensionAddress("#/extensions/%E0%A4%A")).toBe("%E0%A4%A");
});

test("Turn off says what it does to the accounts, sends one call, and offers an undo", async () => {
  const w = world({ hash: CLAUDE });
  const m = await w.mount(<ExtensionPage />);
  const turnOff = buttonNamed(m.root, "Turn off");
  expect(attribute(turnOff, "data-variant")).toBe("secondary");
  await press(turnOff);
  expect(w.sent("POST", "/packages/pluxy/claude/disable")).toHaveLength(1);
  expect(w.changed()).toBeGreaterThan(0);
  expect(stateOf(m.root)).toBe("Turned off");
  const toast = w.toasts.list[0];
  expect(toast).toMatchObject({
    kind: "undo",
    title: "Claude is turned off",
    body: "Its accounts stop taking requests until you turn it back on.",
  });
  const turnOn = buttonNamed(m.root, "Turn on");
  expect(attribute(turnOn, "data-variant")).toBe("primary");

  await act(async () => {
    w.toasts.undo(toast?.id ?? 0);
  });
  await settle();
  expect(w.sent("POST", "/packages/pluxy/claude/enable")).toHaveLength(1);
  expect(fine(m.root)).toEqual(["active", undefined]);
});

test("Turn off for an extension that is not a provider says what stops and that its settings stay", async () => {
  const w = world({ hash: "#/extensions/acme/sunset-themes", packages: [sunset()], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Turn off"));
  expect(w.toasts.list[0]).toMatchObject({
    title: "Sunset themes is turned off",
    body: "What it adds stops until you turn it back on. Its settings stay.",
  });
});

test("Turn on needs no undo, and nothing else is sent", async () => {
  const w = world({ hash: "#/extensions/pluxy/codex" });
  const m = await w.mount(<ExtensionPage />);
  expect(stateOf(m.root)).toBe("Turned off");
  await press(buttonNamed(m.root, "Turn on"));
  expect(w.sent("POST", "/packages/pluxy/codex/enable")).toHaveLength(1);
  expect(w.toasts.list).toHaveLength(0);
  expect(fine(m.root)).toEqual(["active", undefined]);
});

test("Turn on shows the notice core gives, such as another extension adding the same model", async () => {
  const notice =
    "pluxy/codex adds the model auto, which acme/router also adds: requests for auto go to acme/router.";
  const w = world({
    hash: "#/extensions/pluxy/codex",
    fail: (c) =>
      c.path.endsWith("/enable")
        ? { status: 200, body: { package: { id: "pluxy/codex" }, notice } }
        : undefined,
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Turn on"));
  expect(w.toasts.list).toHaveLength(1);
  expect(w.toasts.list[0]).toMatchObject({ kind: "note", tone: "warn", title: notice });
});

test("a refused Turn off shows its reason, and can be pressed again", async () => {
  let refuse = true;
  const w = world({
    hash: CLAUDE,
    fail: (c) =>
      refuse && c.path.endsWith("/disable")
        ? { status: 500, error: { code: "internal", message: "could not stop it" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Turn off"));
  expect(notices(m.root)).toContain("could not stop it");
  expect(fine(m.root)).toEqual(["active", undefined]);
  expect(w.toasts.list).toHaveLength(0);
  refuse = false;
  await press(buttonNamed(m.root, "Turn off"));
  expect(w.sent("POST", "/packages/pluxy/claude/disable")).toHaveLength(2);
  expect(notices(m.root)).not.toContain("could not stop it");
  expect(stateOf(m.root)).toBe("Turned off");
});

test("Remove asks first, says what stays, and removes only on Yes, remove", async () => {
  const w = world({ hash: CLAUDE });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Remove"));
  expect(m.text()).toContain(
    "Removes its program. Its accounts stay, and work again if you install it again.",
  );
  expect(deletes(w)).toHaveLength(0);
  await press(buttonNamed(m.root, "Cancel"));
  expect(deletes(w)).toHaveLength(0);
  expect(hasButton(m.root, "Remove")).toBe(true);
  await press(buttonNamed(m.root, "Remove"));
  await press(buttonNamed(m.root, "Yes, remove"));
  expect(deletes(w)).toEqual([{ method: "DELETE", path: "/packages/pluxy/claude", body: undefined }]);
  expect(w.changed()).toBeGreaterThan(0);
  expect(place.hash).toBe("#/extensions");
});

test("Remove for an extension that is not a provider says it removes it from pluxy", async () => {
  const w = world({ hash: "#/extensions/acme/sunset-themes", packages: [sunset()], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Remove"));
  expect(m.text()).toContain("This removes it from pluxy.");
  expect(m.text()).not.toContain("Its accounts stay");
});

test("a refused Remove shows its reason, stays on the page and keeps the extension", async () => {
  const w = world({
    hash: CLAUDE,
    fail: (c) =>
      c.method === "DELETE"
        ? { status: 409, error: { code: "conflict", message: "still in use" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Remove"));
  await press(buttonNamed(m.root, "Yes, remove"));
  expect(notices(m.root)).toContain("still in use");
  expect(place.hash).toBe(CLAUDE);
  expect(hasButton(m.root, "Remove")).toBe(true);
});

test("an update is announced, Update to X installs it, and the page shows the new version", async () => {
  const w = world({ hash: CLAUDE, packages: [claude({ update: "1.5.0" })], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  const note = callout(m.root) as FakeNode;
  expect(note.textContent).toContain("Version 1.5.0 is out");
  expect(note.textContent).toContain("You have 1.4.0.");
  expect(heroLine(m.root)).toContain("version 1.4.0");
  await press(buttonNamed(m.root, "Update to 1.5.0"));
  expect(w.sent("POST", "/packages/pluxy/claude/update")).toEqual([
    { method: "POST", path: "/packages/pluxy/claude/update", body: undefined },
  ]);
  expect(heroLine(m.root)).toContain("version 1.5.0");
  expect(callout(m.root)).toBeUndefined();
  expect(hasButton(m.root, "Update to 1.5.0")).toBe(false);
  expect(w.toasts.list[0]).toMatchObject({
    kind: "undo",
    title: "Claude is updated to 1.5.0",
    body: "Undo goes back to 1.4.0.",
  });
  const toast = w.toasts.list[0];
  if (toast?.kind !== "undo") throw new Error("no undo toast");
  toast.undo();
  await settle();
  expect(w.sent("POST", "/packages/pluxy/claude/rollback")).toHaveLength(1);
});

test("a pinned extension is not offered its update", async () => {
  const w = world({ hash: CLAUDE, packages: [claude({ update: "1.5.0", pinned: true })], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  expect(hasButton(m.root, "Update to 1.5.0")).toBe(false);
  expect(callout(m.root)).toBeUndefined();
});

test("an update that needs consent asks first, and retries bound to the checksum", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude({ update: "1.5.0", tier: "unverified" })],
    registries: [],
    gate: (a) => (a.kind === "update" ? gate(a.id, { version: "1.5.0", title: "Claude" }) : undefined),
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Update to 1.5.0"));
  expect(dialogText(m.root)).toContain("Update Claude to 1.5.0?");
  expect(w.sent("POST", "/packages/pluxy/claude/update")).toHaveLength(1);
  expect(heroLine(m.root)).toContain("version 1.4.0");
  await press(buttonNamed(m.root, "Update anyway"));
  const sent = w.sent("POST", "/packages/pluxy/claude/update");
  expect(sent[1]?.body).toEqual({ allow_unverified: true, expect_sha256: SHA });
  expect(heroLine(m.root)).toContain("version 1.5.0");
});

test("a refused update says why on the page", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude({ update: "1.5.0" })],
    registries: [],
    fail: (c) =>
      c.path.endsWith("/update")
        ? { status: 502, error: { code: "unreachable", message: "the list did not answer" } }
        : undefined,
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Update to 1.5.0"));
  expect(notices(m.root)).toContain("the list did not answer");
});

test("Go back switches to the previous version, and the page then offers to go forward again", async () => {
  const w = world({
    hash: "#/extensions/acme/sunset-themes",
    packages: [sunset({ version: "1.1.0", previous: { version: "1.0.0" } })],
    registries: [],
  });
  const m = await w.mount(<ExtensionPage />);
  expect(m.text()).toContain("Switches to the version you had before.");
  expect(m.text()).toContain("1.0.0");
  await press(buttonNamed(m.root, "Go back to 1.0.0"));
  expect(w.sent("POST", "/packages/acme/sunset-themes/rollback")).toHaveLength(1);
  expect(heroLine(m.root)).toContain("version 1.0.0");
  expect(hasButton(m.root, "Go back to 1.1.0")).toBe(true);
});

test("Go back shows core's notice when it could not read the earlier version's index", async () => {
  const notice =
    "The index of acme/sunset-themes 1.0.0 could not be read, so it was rolled back on the revocations core already knew of.";
  const w = world({
    hash: "#/extensions/acme/sunset-themes",
    packages: [sunset({ version: "1.1.0", previous: { version: "1.0.0" } })],
    registries: [],
    fail: (c) =>
      c.path.endsWith("/rollback")
        ? { status: 200, body: { package: sunset({ version: "1.0.0" }), notice } }
        : undefined,
  });
  const m = await w.mount(<ExtensionPage />);
  await press(buttonNamed(m.root, "Go back to 1.0.0"));
  expect(w.toasts.list).toHaveLength(1);
  expect(w.toasts.list[0]).toMatchObject({ kind: "note", tone: "warn", title: notice });
});

test("an extension with no earlier version offers no Go back, and one that went back says from what and why", async () => {
  const none = world({ hash: CLAUDE, packages: [claude()], registries: [] });
  const n = await none.mount(<ExtensionPage />);
  expect(all(n.root, "button").some((b) => b.textContent.startsWith("Go back"))).toBe(false);

  const w = world({
    hash: CLAUDE,
    packages: [
      claude({ rolled_back: { from: "1.5.0", reason: "it crashed on start", at: "2026-12-01T10:00:00Z" } }),
    ],
    registries: [],
  });
  const m = await w.mount(<ExtensionPage />);
  expect(m.text()).toContain("Went back from 1.5.0: it crashed on start");
});

test("Keep this version stops updates for it, and Allow updates lets them back", async () => {
  const w = world({ hash: CLAUDE, packages: [claude()], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  expect(m.text()).toContain("pluxy won't offer updates for it until you let it.");
  await press(buttonNamed(m.root, "Keep this version"));
  expect(w.sent("POST", "/packages/pluxy/claude/pin")).toHaveLength(1);
  expect(m.text()).toContain("It is held at this version; pluxy offers no updates for it.");
  await press(buttonNamed(m.root, "Allow updates"));
  expect(w.sent("POST", "/packages/pluxy/claude/unpin")).toHaveLength(1);
  expect(hasButton(m.root, "Keep this version")).toBe(true);
});

test("a trial, or an extension from a folder or file, cannot be kept at a version", async () => {
  for (const more of [
    { trial: true },
    { source: { kind: "folder", path: "/home/you/notes" } },
    { source: { kind: "file" } },
    { source: { kind: "git", url: "https://example.invalid/x.git" } },
  ] satisfies Partial<Package>[]) {
    const w = world({ hash: CLAUDE, packages: [claude(more)], registries: [] });
    const m = await w.mount(<ExtensionPage />);
    expect(hasButton(m.root, "Keep this version"), JSON.stringify(more)).toBe(false);
  }
  for (const source of [
    { kind: "url", url: "https://example.invalid/x.zip" },
    { kind: "github", repo: "jo/x", tag: "v1" },
  ] satisfies NonNullable<Package["source"]>[]) {
    const w = world({ hash: CLAUDE, packages: [claude({ source })], registries: [] });
    const m = await w.mount(<ExtensionPage />);
    expect(hasButton(m.root, "Keep this version"), source.kind).toBe(true);
  }
});

test("a withdrawn extension says so, shows the publisher's reason and cannot be turned on or off", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude({ revoked: "it sent keys away", enabled: false, state: "disabled" })],
    registries: [],
  });
  const m = await w.mount(<ExtensionPage />);
  const note = callout(m.root) as FakeNode;
  expect(note.textContent).toContain("Withdrawn by its publisher");
  expect(note.textContent).toContain("it sent keys away");
  expect(withPart(m.root, "ext-trust")[0]?.textContent).toBe("Withdrawn");
  expect(hasButton(m.root, "Turn on")).toBe(false);
  expect(hasButton(m.root, "Turn off")).toBe(false);
  expect(hasButton(m.root, "Remove")).toBe(true);
  expect(region(m.root, "What it can see and do").textContent).toContain(
    "Its publisher withdrew it: it sent keys away",
  );
});

test("an extension that could not start, crashed or kept crashing says so and what to do", async () => {
  for (const [state, headline] of [
    ["failed", "It could not start"],
    ["crashed", "It stopped after a crash"],
    ["quarantined", "It kept crashing, so pluxy stopped it"],
  ] as const) {
    const w = world({ hash: CLAUDE, packages: [claude({ state, error: "exit status 2" })], registries: [] });
    const m = await w.mount(<ExtensionPage />);
    const note = callout(m.root) as FakeNode;
    expect(note.textContent, state).toContain(headline);
    expect(note.textContent, state).toContain("exit status 2");
    expect(note.textContent, state).toContain("Turn it off and on again to try once more, or remove it.");
    expect(attribute(note, "data-tone")).toBe("bad");
  }
});

test("a scheduled retry shows when pluxy will try again and clears on recovery", async () => {
  for (const state of ["crashed", "quarantined"]) {
    const retryAt = new Date(Date.now() + 60_000).toISOString();
    const w = world({
      hash: CLAUDE,
      stream: {},
      packages: [claude({ state })],
      copies: [copy("pluxy/claude", { state, retry_at: retryAt })],
    });
    const m = await w.mount(<ExtensionPage />);
    const note = callout(m.root) as FakeNode;
    expect(note.textContent, state).toContain("pluxy will try again at ");
    expect(attribute(all(note, "time")[0] as FakeNode, "dateTime")).toBe(retryAt);
    expect(note.textContent).not.toContain("Turn it off");

    w.packages[0] = claude();
    await w.emit({
      type: "package.changed",
      data: { id: "pluxy/claude", old_state: state, state: "active" },
    });
    expect(fine(m.root)).toEqual(["active", undefined]);
    expect(callout(m.root)).toBeUndefined();
  }
});

test("without a matching scheduled retry the extension keeps its manual recovery steps", async () => {
  const scheduled = { state: "crashed", retry_at: new Date(Date.now() + 60_000).toISOString() };
  for (const runtime of [
    copy("pluxy/claude", { state: "crashed" }),
    copy("pluxy/codex", scheduled),
    copy("pluxy/claude", { ...scheduled, current: false }),
    copy("pluxy/claude", { ...scheduled, version: "1.3.0" }),
    copy("pluxy/claude", { ...scheduled, state: "quarantined" }),
    copy("pluxy/claude", { ...scheduled, retry_at: "invalid" }),
  ]) {
    const w = world({ hash: CLAUDE, packages: [claude({ state: "crashed" })], copies: [runtime] });
    const m = await w.mount(<ExtensionPage />);
    expect(callout(m.root)?.textContent).toContain("Turn it off and on again");
    expect(m.text()).not.toContain("pluxy will try again");
  }
});

test("a failure managed on the home respects privacy and offers no local recovery steps", async () => {
  const error = "Could not start for reader@example.invalid";
  const w = world({
    hash: CLAUDE,
    packages: [claude({ home: "Desk home", state: "crashed", error })],
    copies: [copy("pluxy/claude", { state: "crashed", last_error: error })],
  });
  const m = await w.mount(
    <PrivacyContext.Provider value={privacyMasks(true)}>
      <ExtensionPage />
    </PrivacyContext.Provider>,
  );
  expect(m.text()).toContain("Managed on your home Desk home");
  expect(m.text()).toContain("It stopped after a crash");
  expect(m.text()).not.toContain("Turn it off and on again");
  expect(m.text()).not.toContain("reader@example.invalid");
});

test("Details has the version, where it came from, a short checksum and the running copy", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude({ previous: { version: "1.3.0" } })],
    registries: [],
    copies: [
      copy("pluxy/claude", { generation: 1, current: false, pid: 111 }),
      copy("pluxy/claude", { generation: 2, pid: 5151, restarts: 2, last_error: "exit status 2" }),
    ],
  });
  const m = await w.mount(<ExtensionPage />);
  const facts = new Map(
    withClass(m.root, "ext-fact").map((f) => [all(f, "dt")[0]?.textContent, all(f, "dd")[0]?.textContent]),
  );
  expect(facts.get("Version")).toBe("1.4.0");
  expect(facts.get("Installed from")).toBe("the official list");
  expect(facts.get("Checksum")).toBe("0123456789abcdef");
  expect(facts.get("ID")).toBe("pluxy/claude");
  expect(facts.get("Previous version")).toBe("1.3.0");
  expect(facts.get("Process")).toBe("5151");
  expect(facts.get("Restarts")).toBe("2");
  expect(facts.get("Last error")).toBe("exit status 2");
  expect(facts.has("Installed")).toBe(true);
});

test("where an extension came from is told in words for each kind of source", async () => {
  for (const [source, said] of [
    [{ kind: "folder", path: "/home/you/notes" }, "the folder /home/you/notes"],
    [{ kind: "file" }, "a package file"],
    [{ kind: "github", repo: "jo/notes", tag: "v1.2" }, "GitHub jo/notes@v1.2"],
    [
      { kind: "git", url: "https://example.invalid/notes.git", ref: "main" },
      "https://example.invalid/notes.git#main",
    ],
  ] satisfies [NonNullable<Package["source"]>, string][]) {
    const w = world({ hash: CLAUDE, packages: [claude({ source })], registries: [] });
    const m = await w.mount(<ExtensionPage />);
    const row = withClass(m.root, "ext-fact").find((f) => all(f, "dt")[0]?.textContent === "Installed from");
    expect(row && all(row, "dd")[0]?.textContent).toBe(said);
  }
});

const withSettings = (more: Partial<Package> = {}) => claude({ settings: true, ...more });
const formOf = (root: FakeNode) =>
  all(root, "form").find((f) => attribute(f, "aria-label") === "Settings of pluxy/claude");
const labelled = (root: FakeNode, tag: string, label: string) => {
  const found = all(root, tag).find((n) => attribute(n, "aria-label") === label);
  if (!found) throw new Error(`no ${tag} labelled ${label}`);
  return found;
};

test("settings are rows with their own Save; a secret never prefills, and Clear sends the clear", async () => {
  const w = world({ hash: CLAUDE, packages: [withSettings()], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  const form = formOf(m.root) as FakeNode;
  expect(form).toBeDefined();
  expect(withPart(form, "setting-row")).toHaveLength(3);
  expect(form.textContent).not.toContain("Said first.");
  await openInfo(form, "About Greeting");
  expect(form.textContent).toContain("Said first.");
  expect(form.textContent).toContain("A value is set.");
  expect(hasButton(form, "Save")).toBe(true);

  const token = labelled(form, "input", "Export token");
  expect(attribute(token, "type")).toBe("password");
  expect(token.value ?? "").toBe("");
  expect(labelled(form, "input", "Greeting").value).toBe("hi");

  await submit(form);
  expect(w.sent("PATCH", "/extensions/pluxy/claude/config").at(-1)?.body).toEqual({ values: {} });

  await type(token, "fresh-token");
  await submit(form);
  expect(w.sent("PATCH", "/extensions/pluxy/claude/config").at(-1)?.body).toEqual({
    values: { token: "fresh-token" },
  });

  const clear = all(form, "input").find(
    (i) => attribute(i, "type") === "checkbox" && i.parentNode?.textContent === "Clear Export token",
  );
  await tick(clear as FakeNode, true);
  await submit(form);
  expect(w.sent("PATCH", "/extensions/pluxy/claude/config").at(-1)?.body).toEqual({
    values: { token: null },
  });
});

test("a changed setting is the only thing sent", async () => {
  const w = world({ hash: CLAUDE, packages: [withSettings()], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  const form = formOf(m.root) as FakeNode;
  await type(labelled(form, "input", "Greeting"), "hello");
  await submit(form);
  expect(w.sent("PATCH", "/extensions/pluxy/claude/config").at(-1)?.body).toEqual({
    values: { greeting: "hello" },
  });
  expect(m.text()).toContain("Saved.");
});

test("a turned-off extension shows no settings, and one without settings never asks for them", async () => {
  const off = world({
    hash: CLAUDE,
    packages: [withSettings({ enabled: false, state: "disabled" })],
    registries: [],
  });
  const o = await off.mount(<ExtensionPage />);
  expect(all(o.root, "form")).toHaveLength(0);
  expect(off.sent("GET", "/extensions/pluxy/claude/config")).toHaveLength(0);

  const none = world({ hash: CLAUDE, packages: [claude()], registries: [] });
  const n = await none.mount(<ExtensionPage />);
  expect(all(n.root, "form")).toHaveLength(0);
  expect(n.text()).not.toContain("Settings");
  expect(none.calls.filter((c) => c.path.endsWith("/config"))).toEqual([]);

  const offered = world({
    hash: "#/extensions/pluxy/gemini",
    registries: [registry("official", ["pluxy/gemini"])],
  });
  await offered.mount(<ExtensionPage />);
  expect(offered.calls.filter((c) => c.path.endsWith("/config"))).toEqual([]);

  const missing = world({ hash: CLAUDE, packages: [withSettings()], registries: [], settings: "none" });
  const x = await missing.mount(<ExtensionPage />);
  expect(all(x.root, "form")).toHaveLength(0);
});

const home = (more: object = {}) => ({
  package: "pluxy/claude",
  package_title: "Claude",
  id: "broken",
  title: "Broken",
  shape: "stat" as const,
  source: "counter",
  refresh_seconds: 60,
  ...more,
});

test("a card that sent bad data says so here, with the reason for the extension's author", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude()],
    registries: [],
    pieces: (path) =>
      path.includes("slot=home.card")
        ? { slot: "home.card", pieces: [home({ bad: "the data is not a stat" })] }
        : { slot: "x", pieces: [] },
  });
  const m = await w.mount(<ExtensionPage />);
  expect(w.sent("GET", "/pieces?slot=home.card&package=pluxy%2Fclaude")).toHaveLength(1);
  expect(m.text()).toContain("This card got data it can't show.");
  expect(m.text()).toContain(
    "pluxy left the card out and kept the page working. For the extension's author: the data is not a stat.",
  );
  expect(m.text()).not.toContain("couldn't show this card");
});

test("its cards are only asked for while it is turned on", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude({ enabled: false, state: "disabled" })],
    registries: [],
  });
  await w.mount(<ExtensionPage />);
  expect(w.sent("GET", "/pieces?")).toHaveLength(0);
});

test("what it adds is told for each kind: routing choices, commands, models, cards and themes", async () => {
  const w = world({
    hash: "#/extensions/acme/everything",
    packages: [
      pkg("acme/everything", {
        title: "Everything",
        kinds: [
          "strategy",
          "command",
          "virtual_model",
          "rules",
          "hook",
          "listener",
          "piece",
          "theme",
          "client",
          "quota_reader",
        ],
        contributions: { virtual_model: 2, rules: 1, hook: 3, piece: 2, theme: 1 },
      }),
    ],
    registries: [registry("official", [listed("acme/everything", { slots: ["home.card", "usage.chart"] })])],
    strategies: {
      strategies: [
        {
          id: "cheapest",
          title: "Cheapest first",
          summary: "Uses the cheapest account.",
          package: "acme/everything",
        },
      ],
      selected: "cheapest",
      in_use: "cheapest",
    },
    commands: {
      commands: [
        {
          name: "count",
          summary: "Counts requests.",
          package: "acme/everything",
          package_title: "Everything",
          timeout_seconds: 5,
        },
      ],
    },
  });
  const m = await w.mount(<ExtensionPage />);
  await settle();
  const adds = region(m.root, "What it adds");
  const text = adds.textContent;
  for (const line of [
    "A routing choice: Cheapest first",
    "Uses the cheapest account.",
    "In use",
    "A command: count",
    "Counts requests.",
    "Adds 2 models you can ask for by name",
    "1 rule that edits requests",
    "3 checks on each request",
    "Works in the background as things happen in pluxy",
    "2 cards, shown on Home and Usage",
    "1 theme",
    "Sets up a coding tool on this computer",
    "Reads quota for its accounts",
  ]) {
    expect(text, line).toContain(line);
  }
  expect(attribute(linkNamed(adds, "Choose it in Order & fallbacks"), "href")).toBe("#/routing-rules");
  expect(attribute(linkNamed(adds, "Pick it in Appearance"), "href")).toBe("#/settings/themes");
});

test("installing from its own page then lists the routing choice and commands it added", async () => {
  const w = world({
    hash: "#/extensions/acme/cheapest",
    packages: [],
    registries: [
      registry("official", [listed("acme/cheapest", { title: "Cheapest", kinds: ["strategy", "command"] })]),
    ],
    strategies: {
      strategies: [
        {
          id: "cheapest",
          title: "Cheapest first",
          summary: "Uses the cheapest account.",
          package: "acme/cheapest",
        },
      ],
      selected: "",
      in_use: "",
    },
    commands: {
      commands: [
        {
          name: "count",
          summary: "Counts requests.",
          package: "acme/cheapest",
          package_title: "Cheapest",
          timeout_seconds: 5,
        },
      ],
    },
  });
  const m = await w.mount(<ExtensionPage />);
  const before = region(m.root, "What it adds").textContent;
  expect(before).toContain("A new way to choose which account goes first, in Accounts › Order & fallbacks");
  expect(before).not.toContain("Cheapest first");
  expect(w.sent("GET", "/routing/strategies")).toHaveLength(0);

  await press(buttonNamed(m.root, "Install"));
  await settle();
  const after = region(m.root, "What it adds").textContent;
  expect(after).toContain("A routing choice: Cheapest first");
  expect(after).toContain("A command: count");
});

test("before an extension is installed, what it adds says what kind it is without counting", async () => {
  const w = world({
    hash: "#/extensions/acme/home-clock",
    registries: [
      registry("official", [
        listed("acme/home-clock", { title: "Home clock", kinds: ["piece", "rules"], slots: ["home.card"] }),
      ]),
    ],
  });
  const m = await w.mount(<ExtensionPage />);
  const text = region(m.root, "What it adds").textContent;
  expect(text).toContain("Cards for pluxy's pages, shown on Home");
  expect(text).toContain("Rules that edit your requests before they leave this computer");
  expect(all(region(m.root, "What it adds"), "a")).toHaveLength(0);
});

test("a package change in the event stream reads the page again, and a live stream means no polling", async () => {
  jest.useFakeTimers();
  const stream: Stream = {};
  const w = world({ stream, hash: CLAUDE });
  const m = await w.mount(<ExtensionPage />);
  const reads = () => w.sent("GET", "/packages").filter((c) => c.path === "/packages").length;
  await w.emit({ type: "ready" });
  const before = reads();
  await w.advance(60_000);
  expect(reads()).toBe(before);

  (w.packages[0] as Package).enabled = false;
  (w.packages[0] as Package).state = "disabled";
  await w.emit({
    type: "package.changed",
    data: { id: "pluxy/claude", old_state: "active", state: "disabled" },
  });
  expect(reads()).toBe(before + 1);
  expect(stateOf(m.root)).toBe("Turned off");
});

test("without a live stream the page reads again on its own, and a starting extension is followed until it runs", async () => {
  jest.useFakeTimers();
  const w = world({ hash: CLAUDE, packages: [claude({ state: "starting" })], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  expect(stateOf(m.root)).toBe("Starting");
  const reads = () => w.sent("GET", "/packages").filter((c) => c.path === "/packages").length;
  const first = reads();
  (w.packages[0] as Package).state = "active";
  await w.advance(5_000);
  expect(reads()).toBeGreaterThan(first);
  expect(fine(m.root)).toEqual(["active", undefined]);

  const stream: Stream = {};
  const live = world({ stream, hash: CLAUDE, packages: [claude({ state: "starting" })], registries: [] });
  await live.mount(<ExtensionPage />);
  await live.emit({ type: "ready" });
  const liveReads = () => live.sent("GET", "/packages").filter((c) => c.path === "/packages").length;
  const startedAt = liveReads();
  (live.packages[0] as Package).state = "active";
  await live.advance(5_000);
  expect(liveReads()).toBeGreaterThan(startedAt);
  const after = liveReads();
  await live.advance(60_000);
  expect(liveReads()).toBe(after);
});

test("moving to another extension's address shows that extension", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude(), sunset()],
    registries: [],
  });
  const m = await w.mount(<ExtensionPage />);
  expect(title(m.root)).toBe("Claude");
  await act(async () => {
    location.hash = "#/extensions/acme/sunset-themes";
  });
  await settle();
  expect(title(m.root)).toBe("Sunset themes");
});

test("an extension its home has is From your home here: its page says where to change it, and offers only pin", async () => {
  const w = world({
    hash: CLAUDE,
    packages: [claude({ home: "Desk home", update: "1.5.0", previous: { version: "1.3.0" } })],
    registries: [],
  });
  const m = await w.mount(<ExtensionPage />);
  expect(fine(m.root)).toEqual(["active", undefined]);
  expect(callout(m.root)?.textContent).toBe(
    "From your homeManaged on your home Desk home. Turn it on or off, update or remove it there.",
  );
  expect(m.text()).toContain("Managed on your home Desk home. Turn it on or off, update or remove it there.");
  const buttons = all(m.root, "button").map((b) => b.textContent);
  expect(buttons).toEqual(["Keep this version"]);
  expect(hasButton(m.root, "Update to 1.5.0")).toBe(false);
  expect(hasButton(m.root, "Turn off")).toBe(false);
  expect(hasButton(m.root, "Go back to 1.3.0")).toBe(false);
  expect(m.text()).not.toContain("Remove it");
  expect(w.sent("POST", "/packages")).toHaveLength(0);
  expect(w.sent("DELETE", "/packages")).toHaveLength(0);
});

test("a device with no home over an extension keeps all its controls", async () => {
  const w = world({ hash: CLAUDE, packages: [claude({ update: "1.5.0" })], registries: [] });
  const m = await w.mount(<ExtensionPage />);
  expect(m.text()).not.toContain("From your home");
  expect(hasButton(m.root, "Update to 1.5.0")).toBe(true);
  expect(hasButton(m.root, "Turn off")).toBe(true);
});
