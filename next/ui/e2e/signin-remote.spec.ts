import { expect, test } from "@playwright/test";
import { useCore } from "./support";

const core = useCore();

test.describe("from another address", () => {
  test.use({ extraHTTPHeaders: { "X-Forwarded-For": "203.0.113.9" } });

  test("the sign-in screen leads with how to use this pluxy from here", async ({ page, context }) => {
    await context.grantPermissions(["clipboard-read", "clipboard-write"]);
    const keyed: string[] = [];
    page.on("request", (r) => {
      if (r.url().includes("/v0/management") && r.headers().authorization) keyed.push(r.url());
    });
    await page.goto(`${core.base}/panel/`);

    await expect(page.getByRole("heading", { name: "This pluxy runs on another computer" })).toBeVisible();
    await expect(page.getByText("From this device you can use it in your coding tools.")).toBeVisible();
    await expect(page.locator('[data-part="signin-address"] .mono')).toHaveText(core.base);
    await expect(page.getByText("Your tools also need a client key.")).toBeVisible();
    await expect(page.getByText("Managing pluxy is done on the computer it runs on.")).toBeVisible();
    await expect(page.getByLabel("Management key")).toBeHidden();
    expect(keyed).toEqual([]);

    await page.getByRole("button", { name: `Copy ${core.base}` }).click();
    await expect(page.getByRole("button", { name: `Copy ${core.base}` })).toHaveText("Copied");
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(core.base);
  });

  test("the key form and how to turn on remote management are behind the disclosure", async ({ page }) => {
    await page.goto(`${core.base}/panel/`);
    await page.getByText("I run pluxy on that computer").click();

    const owner = page.locator('[data-part="signin-owner"]');
    await expect(owner).toContainText("This pluxy answers only the computer it runs on");
    await expect(owner).toContainText('set "management_allow_remote": true in pluxy\'s config.json');

    await page.getByLabel("Management key").fill(core.key);
    await page.getByRole("button", { name: "Sign in" }).click();

    const message = page.getByRole("alert");
    await expect(message).toContainText("This pluxy answers only the computer it runs on");
    await expect(message).not.toContainText("The reply from pluxy was 403");
    await expect(owner.getByText("This pluxy answers only the computer it runs on")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
  });
});

test("from the computer it runs on, the sign-in is the plain key form", async ({ page }) => {
  await page.goto(`${core.base}/panel/`);

  await expect(page.getByRole("heading", { name: "Sign in to pluxy" })).toBeVisible();
  await expect(page.getByLabel("Management key")).toBeVisible();
  await expect(page.getByText("This pluxy runs on another computer")).toHaveCount(0);
});
