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
    await guest.getByText("Only chosen", { exact: true }).click();
    const { body } = await core.mgmt<{ accounts: { id: string; source: string; disabled?: boolean }[] }>(
      "GET",
      "/accounts",
    );
    const own = body.accounts.filter((a) => a.source === "login" && !a.disabled);
    const boxes = guest.getByRole("checkbox");
    await expect(boxes).toHaveCount(own.length);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    for (let i = 1; i < own.length; i++) await boxes.nth(i).uncheck();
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
