import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const READ_TAKES_MS = 1000;

for (const where of ["Usage", "Accounts", "Overview", "Order & fallbacks"]) {
  test(`leaving ${where} while it reads throws nothing`, async ({ page }) => {
    const thrown: string[] = [];
    page.on("pageerror", (error) => thrown.push(error.message));
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Extensions");
    let reading = 0;
    await page.route(/\/v0\/management\/(route|usage)\b/, async (route) => {
      reading++;
      await new Promise((done) => setTimeout(done, READ_TAKES_MS));
      await route.continue().catch(() => {});
      reading--;
    });
    for (let visit = 0; visit < 2; visit++) {
      const reads = page.waitForRequest(
        where === "Usage" || where === "Overview" ? /\/usage\?/ : /\/route\b/,
      );
      await goTo(page, where);
      await reads;
      await goTo(page, "Extensions");
      await expect.poll(() => reading).toBe(0);
    }
    await page.waitForTimeout(300);
    expect(thrown).toEqual([]);
  });
}
