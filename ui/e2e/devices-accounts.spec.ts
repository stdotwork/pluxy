import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

for (const width of [390, 1280]) {
  test(`the first computer is approved with only the chosen accounts at ${width}px wide`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 });
    await core.mgmt("POST", "/devices/linking", {});
    const asked = await fetch(`${core.base}/v0/link/requests`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ core_id: "b2".repeat(16), name: "guest", os: "linux", version: "1.4.0" }),
    });
    expect(asked.status).toBe(202);
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Devices");

    const guest = page.getByRole("article", { name: "Link request from guest" });
    await expect(guest.getByRole("radio", { name: "All accounts" })).toBeChecked();
    await expect(guest.getByRole("checkbox")).toHaveCount(0);
    await guest.getByRole("radio", { name: "All accounts" }).press("ArrowRight");
    await expect(guest.getByRole("radio", { name: "Only chosen" })).toBeFocused();
    await expect(guest).toContainText("Gets no accounts");
    const { body } = await core.mgmt<{ accounts: { id: string; source: string; disabled?: boolean }[] }>(
      "GET",
      "/accounts",
    );
    const own = body.accounts.filter((a) => a.source === "login" && !a.disabled);
    const boxes = guest.getByRole("checkbox");
    await expect(boxes).toHaveCount(own.length);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await expect(guest.getByRole("checkbox", { checked: true })).toHaveCount(0);
    await page.keyboard.press("Tab");
    await expect(boxes.first()).toBeFocused();
    await page.keyboard.press("Space");
    await guest.getByRole("button", { name: "Approve" }).click();
    await expect(guest).toHaveCount(0);

    const after = await core.mgmt<{ devices: { id: string; name: string; limited_to?: string[] }[] }>(
      "GET",
      "/devices",
    );
    const [device] = after.body.devices;
    expect(device?.name).toBe("guest");
    expect(device?.limited_to?.length).toBe(1);
    await core.mgmt("DELETE", `/devices/${device?.id}`);
    await core.mgmt("DELETE", "/devices/linking");
  });
}

for (const [width, count] of [
  [320, 0],
  [390, 1],
  [1280, 1],
] as const) {
  test(`a join code grants ${count} chosen accounts at ${width}px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Devices");
    await page.locator('[data-node="add"]').click();
    const dialog = page.getByRole("complementary", { name: "Add a computer" });
    await dialog.getByText("Another way, such as a reverse proxy").click();
    await dialog.getByLabel(/address that leads to this pluxy/i).fill(core.base);
    await dialog.getByRole("button", { name: "Make the command" }).click();
    await expect(dialog.getByText(/^This join code links one computer/)).toBeVisible();
    await dialog.getByRole("button", { name: "Only some accounts" }).click();
    await expect(dialog.getByRole("radio", { name: "Only chosen" })).toBeFocused();
    const boxes = dialog.getByRole("checkbox");
    await expect(dialog.getByRole("checkbox", { checked: true })).toHaveCount(0);
    await expect(dialog.getByText("It gives no accounts.")).toBeVisible();
    if (count) await boxes.first().check();
    expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await dialog.getByRole("button", { name: "Make the command" }).click();
    await expect(dialog.getByText(/^This join code links one computer/)).toBeVisible();
    await expect(
      dialog.getByText(count ? "It gives one account only." : "It gives no accounts."),
    ).toBeVisible();
    const { body } = await core.mgmt<{ codes: { limited_to?: string[] }[] }>("GET", "/devices");
    expect(body.codes.map((c) => c.limited_to?.length)).toEqual([count]);
    await dialog.getByRole("button", { name: "Close", exact: true }).click();
    await expect(page.getByText(count ? "Only one account" : "No accounts", { exact: true })).toBeVisible();
    await core.mgmt("DELETE", "/devices/linking");
  });
}
