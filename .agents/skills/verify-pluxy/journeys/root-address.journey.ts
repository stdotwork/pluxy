import { type Journey, mainNav } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, step, expect, note } = j;
  await step("open-root", async () => {
    const reply = await page.goto(`${core.base}/`);
    note(`goto ${core.base}/ -> ${page.url()} (final status ${reply?.status()})`);
    const chain: string[] = [];
    for (let r = reply?.request().redirectedFrom(); r; r = r.redirectedFrom()) chain.push(r.url());
    note(`redirected from: ${chain.join(" <- ") || "nothing"}`);
    expect(new URL(page.url()).pathname).toBe("/panel/");
    await expect(page.getByLabel("Management key")).toBeVisible();
  });
  await step("signed-in", async () => {
    await page.getByLabel("Management key").fill(core.key);
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(mainNav(page).or(page.locator('[data-part="setup-focus"]'))).toBeVisible();
  });
}
