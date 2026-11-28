import { expect, test } from "@playwright/test";
import { useCore } from "./support";

const core = useCore();

test.use({ extraHTTPHeaders: { "X-Forwarded-For": "203.0.113.9" } });

test("sign-in from another address says that remote management is off and what to change", async ({
  page,
}) => {
  await page.goto(`${core.base}/panel/`);
  await page.getByLabel("Management key").fill(core.key);
  await page.getByRole("button", { name: "Sign in" }).click();

  const message = page.getByRole("alert");
  await expect(message).toContainText("This pluxy answers only the computer it runs on");
  await expect(message).toContainText('set "management_allow_remote": true in pluxy\'s config.json');
  await expect(message).not.toContainText("The reply from pluxy was 403");
  await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
});
