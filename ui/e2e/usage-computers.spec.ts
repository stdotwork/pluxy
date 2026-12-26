import { expect, test } from "@playwright/test";
import type { Device } from "../kit/api/devices";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

test("Usage explains a possible delay even before the first report and opens the right computer", async ({
  page,
}) => {
  const seen = new Date().toISOString();
  const desk: Device = {
    id: "ab".repeat(16),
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
  await goTo(page, "Usage");
  const warning = page.getByRole("status").filter({ hasText: "Usage may be delayed" });
  await expect(warning).toContainText("Desk");
  await expect(warning).not.toContainText(/Server|New/);
  await expect(warning.getByRole("link", { name: "Desk" })).toHaveAttribute("href", `#/devices/${desk.id}`);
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
