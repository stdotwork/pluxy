import { expect, test } from "@playwright/test";
import type { Device } from "../kit/api/devices";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });
const DESK_ID = "ab".repeat(16);

test.beforeEach(async ({ page }) => {
  const seen = new Date().toISOString();
  const desk: Device = {
    id: DESK_ID,
    name: "Desk",
    match: "one-two-three",
    linked_at: seen,
    last_seen: seen,
    online: false,
  };
  const devices = [
    desk,
    { ...desk, id: "bc".repeat(16), name: "Server", online: true },
    { ...desk, id: "cd".repeat(16), name: "New", last_seen: undefined },
  ];
  await page.route("**/v0/management/devices", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), devices } });
  });
  await page.setViewportSize({ width: 375, height: 812 });
  await openPanel(page, core);
  await signIn(page, core);
});

test("Refresh restores This computer after Usage could not read the local ID", async ({ page }) => {
  let unavailable = true;
  await page.route("**/v0/management/link", (route) =>
    unavailable ? route.fulfill({ status: 502 }) : route.continue(),
  );
  await page.setViewportSize({ width: 320, height: 800 });
  await goTo(page, "Usage");
  const filter = page.getByRole("button", { name: "Filter by computer" });
  const menu = page.getByRole("dialog", { name: "Filter by computer" });
  const here = menu.getByRole("option", { name: "This computer" });
  await filter.press("Enter");
  await expect(menu.getByRole("option", { name: /Desk/ })).toBeVisible();
  await expect(here).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(filter).toBeFocused();
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  const notice = page.locator('[data-part="refresh-notice"]');
  await expect(notice).toContainText("Could not refresh devices");
  unavailable = false;
  await notice.getByRole("button", { name: "Try again" }).click();
  await expect(notice).toHaveCount(0);
  await filter.click();
  await expect(here).toBeInViewport({ ratio: 1 });
  await here.click();
  await expect(page.getByRole("button", { name: /Computer is This computer/ })).toBeFocused();
});

test("Usage explains a possible delay even before the first report and opens the right computer", async ({
  page,
}) => {
  await goTo(page, "Usage");
  const warning = page.getByRole("status").filter({ hasText: "Usage may be delayed" });
  await expect(warning).toContainText("Desk");
  await expect(warning).not.toContainText(/Server|New/);
  await expect(warning.getByRole("link", { name: "Desk" })).toHaveAttribute("href", `#/devices/${DESK_ID}`);
  await page.getByRole("radio", { name: "Computer", exact: true }).check();
  await page
    .locator(".ch-legend")
    .getByRole("button", { name: /This computer/ })
    .click();
  const here = page.getByRole("button", { name: /Computer is This computer/ });
  await expect(here).toBeInViewport();
  await expect(warning).toHaveCount(0);
  await expect(page.getByRole("link", { name: "View computer" })).toHaveAttribute("href", "#/devices/here");
  await here.click();
  await expect(warning).toBeVisible();
  await page.getByRole("radio", { name: "Day", exact: true }).check();
  await page.getByRole("button", { name: "The day before" }).click();
  await expect(page.getByRole("heading", { name: "Requests by tool" })).toBeVisible();
  await expect(page.locator(".usage-body[data-old]")).toHaveCount(0);
  await expect(warning).toHaveCount(0);
  await page.getByRole("button", { name: "The day after" }).click();
  await expect(warning).toBeVisible();
  const filter = page.getByRole("button", { name: "Filter by computer" });
  await filter.click();
  await page.getByRole("option", { name: /Server/ }).click();
  await expect(page.getByText(/No request .* fits these filters/)).toBeVisible();
  await expect(warning).toHaveCount(0);
  await page.getByRole("button", { name: /Computer is Server/ }).click();
  await filter.click();
  await page.keyboard.type("Des");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("button", { name: /Computer is Desk/ })).toBeInViewport();
  await expect(warning).toBeVisible();
  await expect(page.getByText("No requests reported today.")).toBeVisible();
  await warning.getByRole("link", { name: "Desk" }).click();
  await expect(page.getByLabel("Details: Desk")).toBeVisible();
});

test("Requests keeps the delay and computer link from Usage, even with no rows", async ({ page }) => {
  await page.goto(`${core.base}/panel/#/usage?range=day&device=${DESK_ID}`);
  const warning = page.getByRole("status").filter({ hasText: "Usage may be delayed" });
  await expect(warning).toBeVisible();
  await page.getByRole("link", { name: "See these requests" }).click();
  await expect(page.getByRole("heading", { name: "Requests", exact: true })).toBeVisible();
  await expect(warning.getByRole("link", { name: "Desk" })).toHaveAttribute("href", `#/devices/${DESK_ID}`);
  await page.getByRole("button", { name: /Computer is Desk/ }).click();
  await page.goto(`${core.base}/panel/#/requests?device=${"bc".repeat(16)}`);
  await expect(page.getByRole("button", { name: /Computer is Server/ })).toBeVisible();
  await expect(warning).toHaveCount(0);
});

test("an offline computer with no matching model shows no delay on Usage or Requests", async ({ page }) => {
  await page.goto(`${core.base}/panel/#/usage?range=day&device=${DESK_ID}&model=gpt-demo-mini`);
  const warning = page.getByRole("status").filter({ hasText: "Usage may be delayed" });
  await expect(page.getByRole("link", { name: "View computer" })).toBeVisible();
  await expect(page.getByText(/No request .* fits these filters/)).toBeVisible();
  await expect(warning).toHaveCount(0);
  await page.getByRole("link", { name: "See these requests" }).click();
  await expect(page.getByRole("heading", { name: "Requests", exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: /Computer is Desk/ })).toBeVisible();
  await expect(page.getByRole("button", { name: /Model is gpt-demo-mini/ })).toBeVisible();
  await expect(page.getByText("No requests match.")).toBeVisible();
  await expect(warning).toHaveCount(0);
});

test("Back finds the same computer below the top ten, even after its rank changes", async ({ page }) => {
  const events = Array.from({ length: 12 }, (_, i) => ({
    id: `render-${i}`,
    timestamp: new Date().toISOString(),
    model: "render",
    account: "studio",
    device: i.toString(16).repeat(32),
    device_name: `Render ${i}`,
    status: 200,
  }));
  const added = await core.mgmt("POST", "/usage/import", { events });
  expect(added.body).toMatchObject({ imported: events.length });
  const url = `${core.base}/panel/#/usage?range=30d&by=device&account=studio`;
  await page.goto(url);
  const table = page.locator('[data-part="usage-breakdown"]');
  const links = table.getByRole("link", { name: /^Requests of / });
  await expect(links).toHaveCount(10);
  await page.getByRole("button", { name: "Show all 12" }).press("Enter");
  await expect(table.getByRole("button").nth(10)).toBeFocused();
  await page.keyboard.press("Tab");
  const selected = links.nth(10);
  await expect(selected).toBeFocused();
  const href = await selected.getAttribute("href");
  const device = new URLSearchParams(href?.split("?")[1]).get("device");
  const event = events.find((e) => e.device === device);
  expect(event).toBeDefined();
  const link = table.locator(`a[href="${href}"]`);
  const top = () => link.evaluate((el) => el.getBoundingClientRect().top);
  const before = await top();
  for (const moved of [false, true]) {
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { level: 1, name: "Requests" })).toBeVisible();
    expect(new URL(page.url()).hash).toBe(href);
    if (moved) {
      const more = await core.mgmt("POST", "/usage/import", { events: [{ ...event, id: "more" }] });
      expect(more.body).toMatchObject({ imported: 1 });
    }
    await page.goBack();
    await expect(page).toHaveURL(url);
    await expect(links).toHaveCount(12);
    await expect(link).toBeFocused();
    await expect(link).toBeInViewport({ ratio: 1 });
    if (moved) await expect(links.first()).toBeFocused();
    else await expect.poll(async () => Math.abs((await top()) - before)).toBeLessThan(2);
  }
});
