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
    await expect(phone.getByLabel("Management key")).toBeVisible({ timeout: 25000 });
    expect(await phone.evaluate(() => localStorage.getItem("pluxy.session"))).toBeNull();
    await phone.reload();
    await expect(phone.getByLabel("Management key")).toBeVisible();
    await expect(browsers.getByText("This browser")).toBeVisible();
  } finally {
    await phone.close();
  }
});

test("a phone confirms the scanned address after sign-in and on a return visit", async ({ page }) => {
  await page.setExtraHTTPHeaders({ "X-Forwarded-For": "192.0.2.22" });
  await core.mgmt("PATCH", "/settings", { management_allow_remote: true });
  const visit = (check: string) => openPanel(page, core, `/panel/#/settings/access?check=${check}`);
  const checks = async () => {
    const result = await core.mgmt<{ sessions: { check?: string }[] }>("GET", "/panel/sessions");
    return result.body.sessions.flatMap((s) => (s.check ? [s.check] : []));
  };
  try {
    await visit("abcdef0123456789");
    await expect(page.getByLabel("Management key")).toBeVisible();
    expect(await checks()).toEqual([]);
    await signIn(page, core);
    await expect(page.getByText("Remote sign-in confirmed")).toBeVisible();
    await expect.poll(checks).toEqual(["abcdef0123456789"]);
    await visit("0000000000000001");
    await page.reload();
    await expect.poll(checks).toEqual(["0000000000000001"]);
  } finally {
    await core.mgmt("PATCH", "/settings", { management_allow_remote: false });
  }
});
