import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

const refresh = (page: Page) => page.getByRole("button", { name: "Refresh", exact: true });
const said = (page: Page) => page.locator('[data-part="page-refresh"]:not([inert] *) [role="status"]');
const newest = (page: Page) => page.locator("[data-seq]").first();
const requestRows = (page: Page) => page.locator(".req-row");

async function chat() {
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(r.status).toBe(200);
  await r.arrayBuffer();
}

const VIEWS = [
  { name: "a wide window", size: { width: 1280, height: 800 }, least: 28 },
  { name: "a phone", size: { width: 390, height: 844 }, least: 44 },
];

for (const { name, size, least } of VIEWS) {
  test(`Refresh is in one place on every page of ${name}`, async ({ page }) => {
    await page.setViewportSize(size);
    await openPanel(page, core);
    await signIn(page, core);
    const places = new Set<string>();
    for (const where of ["Home", "Accounts", "Usage", "Requests", "Tools", "Extensions"]) {
      await goTo(page, where);
      await expect(refresh(page)).toHaveCount(1);
      await expect(refresh(page)).toBeInViewport({ ratio: 1 });
      const box = await refresh(page).boundingBox();
      expect(Math.min(box?.width ?? 0, box?.height ?? 0)).toBeGreaterThanOrEqual(least);
      places.add(`${box?.x},${box?.y}`);
    }
    expect([...places]).toHaveLength(1);
    for (const where of ["Order & fallbacks", "Models", "Log", "Devices", "About", "Config file"]) {
      await goTo(page, where);
      await expect(refresh(page)).toHaveCount(1);
      await expect(refresh(page)).toBeInViewport({ ratio: 1 });
    }
    await goTo(page, "Appearance");
    await expect(settingsModal(page)).toBeVisible();
    await expect(refresh(page)).toHaveCount(0);
  });
}

test("Refresh on Requests shows the new request and keeps the open one open", async ({ page }) => {
  await chat();
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  const before = await newest(page).getAttribute("data-seq");
  await newest(page).locator(".req-open").click();
  await expect(page.locator('[data-part="detail"]')).toBeVisible();
  await chat();
  await expect(async () => {
    await refresh(page).click();
    await expect(newest(page)).not.toHaveAttribute("data-seq", before ?? "", { timeout: 1000 });
  }).toPass();
  await expect(page.locator('[data-part="detail"]')).toBeVisible();
  await expect(refresh(page)).toBeFocused();
  await expect(said(page)).toHaveText("Up to date");
});

test("R refreshes the page shown, not while typing, and not as part of G then R", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await expect(requestRows(page).or(page.locator('[data-part="state-pane"]')).first()).toBeVisible();
  let reads = 0;
  await page.route(/\/v0\/management\/usage\/events/, (route) => {
    reads++;
    return route.continue();
  });
  const find = page.getByLabel("Search requests");
  await find.fill("");
  await find.press("r");
  await expect(find).toHaveValue("r");
  expect(reads).toBe(0);
  await find.blur();
  await page.keyboard.press("r");
  await expect(said(page)).toHaveText("Up to date");
  expect(reads).toBe(1);
  await expect(find).toHaveValue("r");
  await goTo(page, "Home");
  await page.keyboard.press("g");
  await page.keyboard.press("r");
  await expect(page).toHaveURL(/#\/requests/);
  await goTo(page, "About");
  const status = page.waitForRequest((r) => new URL(r.url()).pathname === "/v0/management/status");
  await page.keyboard.press("r");
  await status;
});

test("a Refresh that fails says so in the header and leaves the page as it was", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  const rows = page.locator('[data-part="account-row"]');
  await expect(rows.first()).toBeVisible();
  const shown = await rows.count();
  const refuse = /\/v0\/management\/(?!events)/;
  await page.route(refuse, (route) =>
    route.fulfill({ status: 500, json: { error: { code: "internal", message: "down" } } }),
  );
  await refresh(page).click();
  await expect(said(page)).toHaveText("Refresh failed");
  await expect(rows).toHaveCount(shown);
  await page.unroute(refuse);
  await expect(refresh(page)).toBeEnabled();
  await refresh(page).click();
  await expect(said(page)).toHaveText("Up to date");
  await expect(page.getByText("Could not refresh.")).toHaveCount(0);
});

test("the age of the requests shows once it is over two minutes, and Refresh clears it", async ({ page }) => {
  await chat();
  await page.clock.install();
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await expect(requestRows(page).first()).toBeVisible();
  const age = page.locator('[data-part="refreshed-at"]');
  await expect(age).toHaveCount(0);
  await page.clock.runFor(5 * 60_000);
  await expect(age).toHaveText(/^Updated [45]m ago$/);
  await refresh(page).click();
  await expect(age).toHaveCount(0);
});
