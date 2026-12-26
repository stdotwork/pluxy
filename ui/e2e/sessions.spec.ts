import { expect, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore();

test("Access shows a refused sign-in and can end one remembered browser session", async ({
  browser,
  page,
}) => {
  const phone = await browser.newPage({
    viewport: { width: 390, height: 800 },
    userAgent: "Mozilla/5.0 (iPhone)",
  });
  try {
    await openPanel(phone, core);
    await phone.getByLabel("Management key").fill("intentionally-wrong");
    await phone.getByRole("button", { name: "Sign in" }).click();
    await expect(phone.getByText("This management key was not accepted.")).toBeVisible();
    await phone.getByLabel("Remember on this device").check();
    await signIn(phone, core);
    expect(await phone.evaluate(() => localStorage.getItem("pluxy.session")?.startsWith("pxs_"))).toBe(true);
    await openPanel(page, core, "/panel/#/settings/access");
    await signIn(page, core);
    const browsers = page.getByRole("region", { name: "Signed-in browsers" });
    await expect(browsers.getByText("This browser")).toBeVisible();
    await browsers.getByText("Failed sign-ins").click();
    await expect(browsers.getByText(/Wrong key/)).toBeVisible();
    const buttons = browsers.getByRole("button", { name: "Sign out", exact: true });
    await expect(buttons).toHaveCount(2);
    await buttons.last().click();
    await expect(buttons).toHaveCount(1);
    await phone.reload();
    await expect(phone.getByLabel("Management key")).toBeVisible();
    await expect(browsers.getByText("This browser")).toBeVisible();
  } finally {
    await phone.close();
  }
});
