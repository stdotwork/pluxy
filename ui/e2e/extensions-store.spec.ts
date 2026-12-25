import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { expect, type Page, type Request, test } from "@playwright/test";
import { extensionRow, openDetails, openPanel, packageById, signIn, useCore } from "./support";

const core = useCore({ store: true });

test.describe.configure({ mode: "serial" });

interface Pkg {
  id: string;
  version: string;
  enabled: boolean;
  trial?: boolean;
  tier?: string;
  update?: string;
  previous?: { version: string } | null;
  source?: { kind: string; path?: string; url?: string; registry?: string };
}

const installed = (id: string) => packageById<Pkg>(core, id);
const installedIds = async () =>
  (await core.mgmt<{ packages: Pkg[] }>("GET", "/packages")).body.packages.map((p) => p.id).sort();

async function start(page: Page, address: string) {
  await openPanel(page, core, `/panel/#/${address}`);
  await signIn(page, core);
}

const state = (page: Page) => page.locator('[data-part="state-chip"]').first();
const idInUrl = (page: Page) => decodeURIComponent(new URL(page.url()).hash.replace(/^#\/extensions\//, ""));

function installRequests(page: Page, path: string) {
  const seen: { url: URL; body: Record<string, unknown> }[] = [];
  page.on("request", (r: Request) => {
    const url = new URL(r.url());
    if (r.method() !== "POST" || url.pathname !== `/v0/management${path}`) return;
    const body = r.postData() ?? "";
    seen.push({ url, body: path === "/packages" ? JSON.parse(body) : {} });
  });
  return seen;
}

test("a search finds a package on offer from either tab, and its page says what it adds and can do", async ({
  page,
}) => {
  await start(page, "extensions");
  await expect(page.getByRole("tab", { name: /^Installed/ })).toHaveAttribute("aria-selected", "true");
  await page.getByRole("searchbox", { name: "Find an extension" }).fill("pacing");
  const offers = page.getByRole("region", { name: /^Add more/ });
  await expect(offers.getByRole("listitem")).toHaveCount(1);
  await expect(page.getByRole("region", { name: /^Installed/ })).toHaveCount(0);
  const row = extensionRow(page, "acme/quota-pacing");
  await expect(row).toContainText("Quota pacing");
  await expect(row).toContainText("Verified by test");
  await expect(row.getByRole("button", { name: "Try Quota pacing", exact: true })).toBeVisible();
  await expect(row.getByRole("button", { name: "Install Quota pacing", exact: true })).toBeVisible();
  expect(await installed("acme/quota-pacing")).toBeUndefined();

  await row.getByRole("link").click();
  await expect(page).toHaveURL(/#\/extensions\/acme\/quota-pacing$/);
  await expect(page.getByRole("heading", { level: 1, name: "Quota pacing" })).toBeVisible();
  const adds = page.getByRole("region", { name: "What it adds" });
  await expect(adds).toContainText("A new way to choose which account goes first");
  const can = page.getByRole("region", { name: "What it can see and do" });
  await expect(can).toContainText("The key test, which this pluxy trusts, vouches for it.");
  await expect(state(page)).toHaveText("Not installed");
});

test("Try runs a package for one run, and Keep it makes it stay", async ({ page }) => {
  await start(page, "extensions/acme/quota-pacing");
  await expect(state(page)).toHaveText("Not installed");
  await page.getByRole("button", { name: "Try it", exact: true }).click();
  await expect(state(page)).toHaveText("On trial");
  await expect(
    page.getByText("It runs until pluxy restarts, then it is gone. Keep it to make it stay."),
  ).toBeVisible();
  expect(await installed("acme/quota-pacing")).toMatchObject({ enabled: true, trial: true });

  await page.getByRole("button", { name: "Keep it", exact: true }).click();
  await expect(state(page)).toHaveCount(0);
  await expect(page.getByText("On trial")).toHaveCount(0);
  expect((await installed("acme/quota-pacing"))?.trial).toBeFalsy();
  expect(await installed("acme/quota-pacing")).toMatchObject({ enabled: true });
});

test("an unverified package asks first: nothing is installed until Install anyway, and then it is bound to the checksum it showed", async ({
  page,
}) => {
  const sent = installRequests(page, "/packages");
  await start(page, "extensions/jo/low-quota-ping");
  await page.getByRole("button", { name: "Install", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Install Low quota ping?" });
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText("by jo · version 1.0.0 · from the community list");
  await expect(dialog).toContainText("No one pluxy trusts has checked this extension.");
  await expect(dialog).toContainText("Runs as a program on this computer, as you.");
  await expect(dialog).toContainText("Sees your accounts' names and e-mail addresses.");
  await expect(dialog).toContainText("Can show you notifications.");
  await expect(dialog).toContainText("Sees how much quota each account has left.");
  expect(await installed("jo/low-quota-ping")).toBeUndefined();
  expect(sent).toHaveLength(1);
  expect(sent[0]?.body).not.toHaveProperty("allow_unverified");

  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  expect(await installed("jo/low-quota-ping")).toBeUndefined();
  expect(sent).toHaveLength(1);

  await page.getByRole("button", { name: "Install", exact: true }).click();
  await expect(dialog).toBeVisible();
  expect(await installed("jo/low-quota-ping")).toBeUndefined();
  await dialog.getByRole("button", { name: "Install anyway" }).click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => installed("jo/low-quota-ping")).toMatchObject({ enabled: true });
  await expect(state(page)).toHaveCount(0);
  expect(await installed("jo/low-quota-ping")).toMatchObject({
    enabled: true,
    tier: "unverified",
    source: { kind: "registry", registry: "community" },
  });
  const retry = sent.at(-1)?.body;
  expect(retry).toMatchObject({ allow_unverified: true, version: "1.0.0" });
  expect(String(retry?.expect_sha256)).toMatch(/^[0-9a-f]{64}$/);
});

test("changing a package's setting saves it in core", async ({ page }) => {
  await start(page, "extensions/acme/auto-model");
  expect(await installed("acme/auto-model")).toBeUndefined();
  await page.getByRole("button", { name: "Install", exact: true }).click();
  const form = page.getByRole("form", { name: "Settings of acme/auto-model" });
  await expect(form).toBeVisible();
  const field = form.getByRole("textbox", { name: "The model for everything else" });
  await field.fill("claude-haiku-5-5");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(form.getByText("Saved.")).toBeVisible();

  const config = await core.mgmt<{
    schema: { properties: Record<string, { title?: string }> };
    values: Record<string, unknown>;
  }>("GET", "/extensions/acme/auto-model/config");
  expect(config.status).toBe(200);
  const key = Object.entries(config.body.schema.properties).find(
    ([, f]) => f.title === "The model for everything else",
  )?.[0];
  expect(key).toBeDefined();
  expect(config.body.values[key ?? ""]).toBe("claude-haiku-5-5");
});

test("an update installs the newer version, and Go back returns to the one before", async ({ page }) => {
  await start(page, "extensions/acme/sunset-themes");
  expect(await installed("acme/sunset-themes")).toMatchObject({ version: "1.0.0", update: "1.1.0" });
  await expect(page.getByText("Version 1.1.0 is out")).toBeVisible();
  await expect(page.getByText("by acme · Themes · version 1.0.0")).toBeVisible();

  await page.getByRole("button", { name: "Update to 1.1.0", exact: true }).click();
  await expect(page.getByText("by acme · Themes · version 1.1.0")).toBeVisible();
  await expect(page.getByText("Version 1.1.0 is out")).toHaveCount(0);
  expect(await installed("acme/sunset-themes")).toMatchObject({
    version: "1.1.0",
    previous: { version: "1.0.0" },
  });

  await openDetails(page);
  await page.getByRole("button", { name: "Go back to 1.0.0", exact: true }).click();
  await expect(page.getByText("by acme · Themes · version 1.0.0")).toBeVisible();
  expect((await installed("acme/sunset-themes"))?.version).toBe("1.0.0");
});

test("Remove asks first, and removing leaves the list without the package", async ({ page }) => {
  await start(page, "extensions/jo/count");
  expect(await installed("jo/count")).toBeDefined();
  await openDetails(page);
  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await page.getByRole("button", { name: "Cancel", exact: true }).click();
  expect(await installed("jo/count")).toBeDefined();

  await page.getByRole("button", { name: "Remove", exact: true }).click();
  await page.getByRole("button", { name: "Yes, remove", exact: true }).click();
  await expect(page).toHaveURL(/#\/extensions$/);
  await expect(extensionRow(page, "jo/count")).toHaveCount(0);
  expect(await installed("jo/count")).toBeUndefined();
  await page.getByRole("tab", { name: /^Add more/ }).click();
  await expect(
    extensionRow(page, "jo/count").getByRole("button", { name: "Install Count", exact: true }),
  ).toBeVisible();
});

const FROM = [
  { name: "folder", choice: "Folder", field: "Folder path", saidAs: (p: string) => `from the folder ${p}` },
  { name: "git link", choice: "Link", field: "Link to the extension", saidAs: (p: string) => `from ${p}` },
  { name: "file", choice: "File", field: "", saidAs: () => "from a package file" },
] as const;

for (const from of FROM) {
  test(`a package added from a ${from.name} is unverified: it asks first, and installs from there`, async ({
    page,
  }) => {
    const sent = installRequests(page, "/packages");
    const uploads = installRequests(page, "/packages/upload");
    await start(page, "extensions");
    const before = await installedIds();
    await page.getByRole("button", { name: "Add from a link, folder or file", exact: true }).click();
    const add = page.getByRole("dialog", { name: "Add an extension" });
    await add.getByText(from.choice, { exact: true }).click();
    const where = { Folder: core.store.folder, Link: core.store.git, File: core.store.file }[from.choice];
    if (from.choice === "File") await add.locator('input[type="file"]').setInputFiles(where);
    else await add.getByRole("textbox", { name: from.field }).fill(where);
    const gateReply = page.waitForResponse(
      (r) => r.status() === 409 && new URL(r.url()).pathname.startsWith("/v0/management/packages"),
    );
    await add.getByRole("button", { name: "Install", exact: true }).click();
    const shown =
      from.choice === "File"
        ? createHash("sha256").update(readFileSync(core.store.file)).digest("hex")
        : ((await (await gateReply).json()) as { gate: { sha256?: string } }).gate.sha256;

    const ask = page
      .getByRole("dialog")
      .filter({ has: page.getByRole("button", { name: "Install anyway" }) });
    await expect(ask).toBeVisible();
    await expect(ask).toContainText("No one pluxy trusts has checked this extension.");
    await expect(ask).toContainText(from.saidAs(where));
    expect(await installedIds()).toEqual(before);
    expect(sent.concat(uploads).some((r) => r.url.searchParams.has("allow_unverified"))).toBe(false);
    expect(sent.every((r) => r.body.allow_unverified === undefined)).toBe(true);

    await ask.getByRole("button", { name: "Install anyway" }).click();
    await expect(page).toHaveURL(/#\/extensions\/.+/);
    const id = idInUrl(page);
    expect(await installedIds()).toEqual([...before, id].sort());
    const added = await installed(id);
    expect(added).toMatchObject({ enabled: true, tier: "unverified" });
    expect(added?.source?.kind).toBe(from.choice === "Link" ? "git" : from.choice.toLowerCase());
    if (from.choice === "Folder") expect(added?.source?.path).toBe(core.store.folder);
    if (from.choice === "Link") expect(added?.source?.url).toBe(core.store.git);
    if (from.choice !== "Link") expect(shown).toMatch(/^[0-9a-f]{64}$/);
    if (from.choice === "File") {
      expect(uploads.at(-1)?.url.searchParams.get("allow_unverified")).toBe("true");
      expect(uploads.at(-1)?.url.searchParams.get("expect_sha256")).toBe(shown ?? null);
    } else {
      expect(sent.at(-1)?.body.allow_unverified).toBe(true);
      expect(sent.at(-1)?.body.expect_sha256).toBe(shown);
    }
    await expect(page.getByRole("heading", { level: 1 })).not.toHaveText("Extensions");
  });
}
