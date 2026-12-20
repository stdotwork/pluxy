import { expect, type Page, test } from "@playwright/test";
import { measureContrast } from "./contrast";
import { closeSettings, openPanel, openSettings, settingsModal, signIn, useCore } from "./support";

const core = useCore({ pieces: true });

test.describe.configure({ mode: "serial" });

const GUARD = "pluxy/secret-guard";
const FOLLOWS_EVENTS_MS = 15_000;

const piece = (page: Page, id: string) => page.locator(`[data-part="piece"][data-piece="${id}"]`);
const guardCard = (page: Page) => piece(page, `${GUARD}/removed-today`);
const guardSuggestion = (page: Page) =>
  page.locator(`[data-part="slot-suggestion"][data-package="${GUARD}"]`);
const homeCards = (page: Page) => page.locator('[data-part="slot"][data-slot="home.card"]');

interface Installed {
  id: string;
  enabled: boolean;
}

async function openHome(page: Page) {
  await openPanel(page, core, "/panel/#/home");
  await signIn(page, core);
  await expect(page.getByRole("heading", { level: 1, name: "Home", exact: true })).toBeVisible();
}

async function watchForReloads(page: Page) {
  await page.evaluate(() => {
    (window as unknown as { sameDocument: boolean }).sameDocument = true;
  });
  const reloads: string[] = [];
  page.on("framenavigated", (frame) => {
    if (frame === page.mainFrame()) reloads.push(frame.url());
  });
  return async () => {
    expect(await page.evaluate(() => (window as unknown as { sameDocument?: boolean }).sameDocument)).toBe(
      true,
    );
    expect(reloads).toEqual([]);
  };
}

async function guardInstalled() {
  const r = await core.mgmt<{ packages: Installed[] }>("GET", "/packages");
  return r.body.packages.find((p) => p.id === GUARD);
}

async function removeGuard() {
  expect((await core.mgmt("DELETE", `/packages/${GUARD}`)).status).toBe(204);
}

async function reinstallGuard() {
  if (await guardInstalled()) return;
  const r = await core.mgmt("POST", "/packages", { id: GUARD, registry: "bundled", enable: true });
  expect(r.status).toBe(200);
}

async function sendKey() {
  const key = `sk-${"a1B2c3D4e5".repeat(3)}`;
  expect(key).toHaveLength(33);
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({
      model: "fake-model",
      messages: [{ role: "user", content: `deploy with ${key} please` }],
    }),
  });
  expect(r.status).toBe(200);
  await r.text();
}

test("Home shows Secret guard's card and it counts a removed key without a reload", async ({ page }) => {
  await openHome(page);
  const card = guardCard(page);
  await expect(card).toHaveAttribute("data-state", "ok");
  await expect(card.getByRole("heading", { name: "Secret guard" })).toBeVisible();
  await expect(card.locator(".pc-stat-number")).toHaveText("0");
  await expect(card.locator(".pc-stat-label")).toHaveText("keys removed today");
  const unchanged = await watchForReloads(page);

  await sendKey();

  await expect(card.locator(".pc-stat-number")).toHaveText("1", { timeout: FOLLOWS_EVENTS_MS });
  await unchanged();
});

test("the test package's good piece shows its stat, the bad one says so, and the rest of Home renders", async ({
  page,
}) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await openHome(page);
  const good = piece(page, "test/pieces/good");
  await expect(good).toHaveAttribute("data-state", "ok");
  await expect(good.locator(".pc-stat-number")).toHaveText("7");
  await expect(good.locator(".pc-stat-label")).toHaveText("from the test package");

  const bad = piece(page, "test/pieces/bad");
  await expect(bad).toHaveAttribute("data-state", "bad");
  await expect(bad).toContainText("couldn't show this card.");
  await expect(bad).not.toContainText("For the extension's author");
  await expect(bad).not.toContainText("the manifest declares");
  const why = bad.getByRole("link", { name: "See why" });
  await expect(why).toHaveAttribute("href", "#/extensions/test/pieces");
  const samples = await measureContrast(why);
  expect(samples).toHaveLength(1);
  expect(
    samples[0]?.ratio,
    "The explanation link must be readable on its warning background",
  ).toBeGreaterThanOrEqual(4.5);

  await expect(page.locator('[data-part="home-status"]')).toBeVisible();
  await expect(page.locator('[data-part="home-quota"]')).toBeVisible();
  await expect(page.locator('[data-part="home-activity"]')).toBeVisible();
  await expect(guardCard(page)).toHaveAttribute("data-state", "ok");

  const source = good.getByRole("link", { name: "Good piece", exact: true });
  await expect(source).toBeVisible();
  await source.press("Enter");
  await expect(page).toHaveURL(/#\/extensions\/test\/pieces$/);
});

test("See why on the bad card opens the extension's page, which says why for its author", async ({
  page,
}) => {
  await openHome(page);
  await piece(page, "test/pieces/bad").getByRole("link", { name: "See why" }).click();
  await expect(page).toHaveURL(/#\/extensions\/test\/pieces$/);
  const bad = piece(page, "test/pieces/bad");
  await expect(bad).toHaveAttribute("data-state", "bad");
  await expect(bad.getByText("This card got data it can't show.")).toBeVisible();
  await expect(bad).toContainText(
    'For the extension\'s author: the program answered with a "list" piece, and the manifest declares "stat"',
  );
  await expect(bad.getByRole("link", { name: "See why" })).toHaveCount(0);
});

test("removing Secret guard offers it in suggestions and Install fills the card again, without a reload", async ({
  page,
}) => {
  await openHome(page);
  await expect(guardCard(page)).toBeVisible();
  await expect(guardSuggestion(page)).toHaveCount(0);
  const unchanged = await watchForReloads(page);

  await removeGuard();

  const offer = guardSuggestion(page);
  await expect(offer).toBeVisible({ timeout: FOLLOWS_EVENTS_MS });
  await expect(guardCard(page)).toHaveCount(0);
  await expect(offer).toContainText("Secret guard");
  await expect(offer).toContainText("Comes with pluxy");
  await expect(homeCards(page).getByRole("heading", { name: "From extensions" })).toBeVisible();
  expect(await guardInstalled()).toBeUndefined();

  await offer.getByRole("button", { name: "Install Secret guard" }).click();

  await expect(guardCard(page)).toHaveAttribute("data-state", "ok", { timeout: FOLLOWS_EVENTS_MS });
  await expect(guardSuggestion(page)).toHaveCount(0);
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await unchanged();
  const installed = await guardInstalled();
  expect(installed).toMatchObject({ id: GUARD, enabled: true });
});

test("Suggest extensions off hides suggestions on Home and on brings them back", async ({ page }) => {
  await openHome(page);
  await expect(guardCard(page)).toBeVisible();
  await removeGuard();
  try {
    await expect(guardSuggestion(page)).toBeVisible({ timeout: FOLLOWS_EVENTS_MS });

    await openSettings(page, "General");
    const suggest = settingsModal(page).getByRole("switch", { name: "Suggest extensions" });
    await expect(suggest).toBeChecked();
    await suggest.click();
    await expect(suggest).not.toBeChecked();
    await closeSettings(page);
    await expect(guardSuggestion(page)).toHaveCount(0);

    await openSettings(page, "General");
    await settingsModal(page).getByRole("switch", { name: "Suggest extensions" }).click();
    await closeSettings(page);
    await expect(guardSuggestion(page)).toBeVisible();
  } finally {
    await reinstallGuard();
  }
});
