import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

for (const width of [390, 1280]) {
  test(`a computer that wants to link is answered from Home at ${width}px wide`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Overview");
    await core.mgmt("POST", "/devices/linking", {});
    const ask = async (name: string, id: string) => {
      const r = await fetch(`${core.base}/v0/link/requests`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ core_id: id.repeat(16), name, os: "darwin", version: "1.4.0" }),
      });
      return ((await r.json()) as { match: string }).match;
    };
    const words = await ask("stranger", "c3");
    const stranger = page.getByRole("article", { name: "Link request from stranger" });
    await expect(stranger).toContainText(words);
    await stranger.getByRole("button", { name: "Decline" }).click();
    await expect(stranger).toHaveCount(0);

    await ask("laptop", "d4");
    const laptop = page.getByRole("article", { name: "Link request from laptop" });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await laptop.getByRole("button", { name: "Approve" }).click();
    await expect(page.getByText("laptop is linked.")).toBeVisible();
    await expect(laptop).toHaveCount(0);
    await page
      .getByRole("region", { name: "laptop" })
      .locator("..")
      .getByRole("button", { name: "Done" })
      .click();
    await expect(page.getByText("laptop is linked.")).toHaveCount(0);
    const { body } = await core.mgmt<{ devices: { id: string; name: string }[] }>("GET", "/devices");
    expect(body.devices.map((d) => d.name)).toEqual(["laptop"]);
    for (const d of body.devices) await core.mgmt("DELETE", `/devices/${d.id}`);
    await core.mgmt("DELETE", "/devices/linking");
  });
}
