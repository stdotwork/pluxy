import { afterEach, expect, test } from "bun:test";
import { type DevicePackage, type DeviceRegistry, newest } from "../src/device";
import { DevicePage } from "../src/devicePage";
import { openInfo, restoreDom, settle } from "./fakeDom";
import { mount } from "./pageMount";
import { RefreshFrame } from "./refreshFrame";

afterEach(() => {
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
});

test("a catalog load that answers after a newer one is dropped", async () => {
  const applied: string[] = [];
  const load = newest<string>((v) => applied.push(v));
  let first: (v: string) => void = () => {};
  let second: (v: string) => void = () => {};
  load(new Promise((r) => (first = r)));
  load(new Promise((r) => (second = r)));
  second("newer");
  await Bun.sleep(0);
  first("older");
  await Bun.sleep(0);
  expect(applied).toEqual(["newer"]);
  load(Promise.resolve("latest"));
  await Bun.sleep(0);
  expect(applied).toEqual(["newer", "latest"]);
});

const hex = (c: string) => c.repeat(64);
const release = (over: Record<string, unknown> = {}) => ({
  version: "1.0.0",
  sha256: hex("c"),
  size: 1000,
  installed_at: 1_780_000_000,
  manifest_version: 1,
  app_version: 1,
  host_versions: [1],
  ui_version: 1,
  pages: [],
  resources: [],
  declared: [],
  signer: null,
  settings: false,
  tier: "web",
  operations: [],
  imports: [],
  exports: null,
  ...over,
});
const pkg = (over: Record<string, unknown> = {}): DevicePackage =>
  ({
    id: "example/notes",
    enabled: true,
    trust: "unverified",
    tier: "web",
    authorized: false,
    imports_allowed: false,
    source: { kind: "local", name: "notes.zip" },
    active: release(),
    ...over,
  }) as unknown as DevicePackage;
const signer = (approved: boolean) => ({
  publisher: "example",
  key_id: "k1",
  public_key: hex("a"),
  source: "https://example.com/index.json",
  approved,
  access: true,
});
const files = (approved: boolean) =>
  pkg({
    active: release({
      resources: ["notes-file"],
      declared: [{ id: "notes-file", kind: "file", operations: ["read"] }],
      signer: signer(approved),
    }),
  });
const tool = pkg({
  id: "pluxy/claude-code",
  enabled: false,
  trust: "verified",
  tier: "native",
  active: release({ tier: "native" }),
});
const catalog = (packages: DevicePackage[], over: Record<string, unknown> = {}) => ({
  safe_mode: false,
  packages,
  ...over,
});
const offered = (over: Partial<DeviceRegistry> = {}): DeviceRegistry => ({
  name: "pluxy",
  url: "https://example.com/index.json",
  packages: [{ id: "pluxy/codex-setup", versions: ["1.0.0"], trust: "verified" }],
  ...over,
});
const page = (handlers: Record<string, unknown> = {}) =>
  mount(
    <RefreshFrame>
      <DevicePage onChanged={() => {}} />
    </RefreshFrame>,
    {
      device_list: catalog([]),
      device_registries: [],
      access_list: { signers: [], grants: [] },
      ...handlers,
    },
  );
const open = async (m: Awaited<ReturnType<typeof page>>, id: string) => {
  await m.click(id);
};

test("there is one Refresh, and it reads the add-ons and the sources again", async () => {
  const m = await page();
  expect(m.labels().filter((l) => l === "Refresh").length).toBe(1);
  expect(m.commands("device_list").length).toBe(1);
  expect(m.commands("device_registries").length).toBe(1);
  await m.click("Refresh");
  expect(m.commands("device_list").length).toBe(2);
  expect(m.commands("device_registries").length).toBe(2);
});

test("until the first reply, the page says it is reading and shows no empty list", async () => {
  const m = await page({ device_list: () => new Promise(() => {}) });
  expect(m.text()).toContain("Reading add-ons…");
  expect(m.text()).not.toContain("No add-ons installed on this computer.");
  expect(m.text()).not.toContain("Available to install");
});

test("with no sources set up, the page says so without naming a file to edit", async () => {
  const m = await page();
  const text = m.text();
  expect(text).toContain("No add-on sources are set up.");
  expect(text).toContain("Install from file…");
  expect(text).not.toMatch(/json|registries|config folder/i);
  expect(text).toContain("No add-ons installed on this computer.");
});

test("safe mode is said in plain words, with no command-line flag, and the page still works", async () => {
  const m = await page({ device_list: catalog([tool], { safe_mode: true }) });
  expect(m.text()).toContain("Safe mode is on: add-on pages and coding-tool add-ons are paused.");
  expect(m.text()).not.toContain("--safe-mode");
  await open(m, "pluxy/claude-code");
  expect(m.has("Turn on")).toBe(true);
});

test("a reply to an older read does not replace a newer one", async () => {
  const answers: ((v: unknown) => void)[] = [];
  const m = await page({
    device_list: () => new Promise((resolve) => answers.push(resolve)),
  });
  await m.click("Refresh");
  expect(answers.length).toBe(2);
  const newer = answers[1] as (v: unknown) => void;
  const older = answers[0] as (v: unknown) => void;
  newer(catalog([pkg({ id: "example/new" })]));
  await Bun.sleep(0);
  older(catalog([pkg({ id: "example/old" })]));
  await Bun.sleep(0);
  await m.show(
    <RefreshFrame>
      <DevicePage onChanged={() => {}} />
    </RefreshFrame>,
  );
  expect(m.text()).toContain("example/new");
  expect(m.text()).not.toContain("example/old");
});

test("a publisher the person did not approve hides Choose a file…, and one they did shows it", async () => {
  const before = await page({ device_list: catalog([files(false)]) });
  await open(before, "example/notes");
  expect(before.text()).toContain("Publisher not approved");
  expect(before.has("Approve publisher…")).toBe(true);
  expect(before.has("Choose a file…")).toBe(false);
  restoreDom();
  const after = await page({ device_list: catalog([files(true)]) });
  await open(after, "example/notes");
  expect(after.text()).toContain("Publisher approved");
  expect(after.has("Choose a file…")).toBe(true);
  expect(after.has("Approve publisher…")).toBe(false);
  expect(after.text()).toContain("An add-on's pages can send what they read anywhere they can reach.");
});

test("Everything these sources offer is installed. is said only when no source failed", async () => {
  const done = pkg({
    id: "pluxy/codex-setup",
    source: { kind: "registry", name: "pluxy", index: "https://example.com/index.json" },
  });
  const clean = await page({
    device_list: catalog([done]),
    device_registries: [
      offered({ packages: [{ id: "pluxy/codex-setup", versions: ["1.0.0"], trust: "verified" }] }),
    ],
  });
  expect(clean.text()).toContain("Everything these sources offer is installed.");
  restoreDom();
  const broken = await page({
    device_list: catalog([done]),
    device_registries: [
      offered({ packages: [{ id: "pluxy/codex-setup", versions: ["1.0.0"], trust: "verified" }] }),
      offered({ name: "mirror", error: "connection refused", packages: [] }),
    ],
  });
  expect(broken.text()).not.toContain("Everything these sources offer is installed.");
  expect(broken.text()).toContain("Could not read mirror: connection refused");
});

test("an offer says Install, Update to {v}, or Blocked with its reason in view", async () => {
  const m = await page({
    device_list: catalog([
      pkg({
        id: "pluxy/older",
        source: { kind: "registry", name: "pluxy", index: "https://example.com/index.json" },
        active: release({ version: "1.0.0" }),
      }),
    ]),
    device_registries: [
      offered({
        packages: [
          { id: "pluxy/codex-setup", versions: ["1.0.0"], trust: "bundled" },
          { id: "pluxy/older", versions: ["1.1.0"], trust: "verified" },
          {
            id: "pluxy/reserved",
            versions: ["2.0.0"],
            trust: "unverified",
            refused: "Its publisher is reserved.",
          },
        ],
      }),
    ],
  });
  expect(m.has("Install")).toBe(true);
  expect(m.has("Update to 1.1.0")).toBe(true);
  expect(m.text()).toContain("Verified");
  expect(m.text()).not.toContain("Comes with pluxy");
  expect(m.text()).toContain("Blocked");
  expect(m.text()).toContain("Its publisher is reserved.");
});

test("Turn on for a coding-tool add-on shows nothing when the person cancels in the confirmation window", async () => {
  const m = await page({
    device_list: catalog([tool]),
    device_enable: () => Promise.reject("native enable cancelled; pluxy/claude-code stays disabled"),
  });
  await open(m, "pluxy/claude-code");
  expect(m.text()).toContain("Coding-tool add-on");
  await openInfo(m.root, "Coding-tool add-on");
  expect(m.text()).toContain("Runs as its own program on this computer, as you.");
  expect(m.text()).toContain(
    "Turning it on opens a confirmation window that says who made it and what it can do.",
  );
  await m.click("Turn on");
  expect(m.commands("device_enable")).toEqual([{ id: "pluxy/claude-code", enabled: true }]);
  expect(m.text()).not.toContain("cancelled");
  restoreDom();
  const refused = await page({
    device_list: catalog([tool]),
    device_enable: () =>
      Promise.reject("pluxy/claude-code changed while it was being confirmed; enable it again"),
  });
  await open(refused, "pluxy/claude-code");
  await refused.click("Turn on");
  expect(refused.text()).toContain("changed while it was being confirmed");
});

test("bundled and unverified coding-tool add-ons show the right trust badge and program lines", async () => {
  const bundled = pkg({
    id: "pluxy/bundled-tool",
    enabled: false,
    trust: "bundled",
    tier: "native",
    active: release({ tier: "native" }),
  });
  const unverified = pkg({
    id: "other/unverified-tool",
    enabled: false,
    trust: "unverified",
    tier: "native",
    active: release({ tier: "native" }),
  });
  const m = await page({ device_list: catalog([bundled, unverified]) });
  expect(m.text()).toContain("Unverified");
  expect(m.text()).not.toContain("Comes with pluxy");
  await open(m, "pluxy/bundled-tool");
  expect(m.text()).toContain("Comes with pluxy");
  expect(m.text()).toContain("Runs as its own program on this computer, as you.");
  expect(m.text()).not.toContain("Turning it on opens a confirmation window");
  expect(m.text()).not.toContain("It could read your files");
  await open(m, "other/unverified-tool");
  expect(m.text()).toContain(
    "Runs as a program on this computer, as you. It could read your files, including pluxy's keys and every account's sign-in.",
  );
  expect(m.text()).toContain("No one pluxy trusts has checked this add-on.");
  await openInfo(m.root, "Coding-tool add-on");
  expect(m.text()).toContain(
    "Turning it on opens a confirmation window that says who made it and what it can do.",
  );
  expect(m.text()).not.toContain("checked this extension");
});

test("a coding-tool add-on whose consent no longer fits reads Off and offers Turn on", async () => {
  const stale = pkg({
    id: "pluxy/claude-code",
    enabled: true,
    authorized: false,
    trust: "unverified",
    tier: "native",
    active: release({ tier: "native" }),
  });
  const m = await page({ device_list: catalog([stale]), device_enable: catalog([]) });
  await open(m, "pluxy/claude-code");
  expect(m.has("Turn off")).toBe(false);
  await openInfo(m.root, "Coding-tool add-on");
  expect(m.text()).toContain("Turning it on opens a confirmation window");
  await m.click("Turn on");
  expect(m.commands("device_enable")).toEqual([{ id: "pluxy/claude-code", enabled: true }]);
});

test("Remove asks first, in the page, and removes only after Yes, remove", async () => {
  const m = await page({ device_list: catalog([pkg()]), device_remove: catalog([]) });
  await open(m, "example/notes");
  await m.click("Remove");
  expect(m.commands("device_remove").length).toBe(0);
  expect(m.has("Yes, remove")).toBe(true);
  await m.click("Yes, remove");
  expect(m.commands("device_remove")).toEqual([{ id: "example/notes" }]);
});

test("Turn off and Go back run on one click", async () => {
  const m = await page({
    device_list: catalog([pkg({ last_good: release({ version: "0.9.0" }) })]),
    device_enable: catalog([]),
    device_rollback: catalog([]),
  });
  await open(m, "example/notes");
  await m.click("Turn off");
  expect(m.commands("device_enable")).toEqual([{ id: "example/notes", enabled: false }]);
  await m.click("Go back to 0.9.0");
  expect(m.commands("device_rollback")).toEqual([{ id: "example/notes" }]);
});

const bundledUrl = "/app-tools/index.json";
const sessions = "pluxy/codex-sessions";
const sessionsTool = (sha256: string, index = bundledUrl) =>
  pkg({
    id: sessions,
    tier: "native",
    enabled: false,
    source: { kind: "registry", name: "pluxy", index },
    active: release({ tier: "native", sha256 }),
  });
const sessionsList = (sha256?: string, trust: DevicePackage["trust"] = "bundled") => [
  offered({
    url: bundledUrl,
    packages: [{ id: sessions, versions: ["1.0.0"], trust, bundled_sha256: sha256 }],
  }),
];

test("a rebuilt bundled add-on can be updated without changing its version or turning it on", async () => {
  let installed = sessionsTool(hex("a"));
  const m = await page({
    device_list: () => catalog([installed]),
    device_registries: sessionsList(hex("b")),
    device_install: () => {
      installed = { ...sessionsTool(hex("b")), trust: "bundled" };
      return catalog([installed]);
    },
  });
  expect(m.labels()).toContain("Update bundled files");
  expect(m.commands("device_install")).toHaveLength(0);
  await m.click("Update bundled files");
  await settle();
  expect(m.commands("device_install")).toEqual([{ registry: "pluxy", id: sessions, version: "1.0.0" }]);
  expect(m.has("Update bundled files")).toBe(false);
  expect(m.text()).toContain("Everything these sources offer is installed.");
  await open(m, sessions);
  expect(m.has("Turn on")).toBe(true);
  expect(m.commands("device_enable")).toHaveLength(0);
});

test("same-version updates need different known digests from the installed bundled source", async () => {
  const installed = sessionsTool(hex("a"));
  for (const [entry, lists] of [
    [installed, sessionsList()],
    [installed, sessionsList("")],
    [installed, sessionsList(hex("a"))],
    [installed, sessionsList(hex("b"), "unverified")],
    [installed, sessionsList(hex("b"), "verified")],
    [sessionsTool(""), sessionsList(hex("b"))],
    [{ ...installed, source: { kind: "local", name: "tool.tar.gz" } }, sessionsList(hex("b"))],
    [sessionsTool(hex("a"), "/other/index.json"), sessionsList(hex("b"))],
  ] as const) {
    const m = await page({ device_list: catalog([entry]), device_registries: lists });
    expect(m.has("Update bundled files")).toBe(false);
    restoreDom();
  }
});

test("a failed refresh cannot offer the cached bundled files", async () => {
  let stale = false;
  const m = await page({
    device_list: catalog([sessionsTool(hex("a"))]),
    device_registries: () => (stale ? Promise.reject("index unavailable") : sessionsList(hex("b"))),
  });
  expect(m.labels()).toContain("Update bundled files");
  stale = true;
  await m.click("Refresh");
  expect(m.text()).toContain("index unavailable");
  expect(m.has("Update bundled files")).toBe(false);
  expect(m.text()).not.toContain("Everything these sources offer is installed.");
});
