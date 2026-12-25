import { type Journey, finishSetupLater, signIn } from "./lib.ts";

const SEARCHES = [
  ["dark", "Appearance"],
  ["port", "Address and port"],
  ["password", "Management key"],
  ["start with computer", "Start with the computer"],
] as const;

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  const modal = page.locator('[data-part="settings"]');
  const saved = async () => (await core.mgmt("GET", "/settings")).body?.usage?.max_events;
  await core.mgmt("PATCH", "/settings", { usage: { max_events: 500 } });
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);

  for (const [words, first] of SEARCHES)
    await step(`search-${words.replaceAll(" ", "-")}`, async () => {
      await page.goto(`${core.base}/panel/#/settings/general`);
      const search = modal.getByRole("combobox", { name: "Search settings" });
      await search.fill(words);
      await expect(modal.getByRole("option").first()).toContainText(first);
      await search.press("Escape");
    });

  await step("advanced-says-what-changed", async () => {
    await page.goto(`${core.base}/panel/#/settings/logging`);
    const more = modal.getByRole("region", { name: "History", exact: true }).locator("summary");
    await expect(more).toContainText("1 changed");
    await more.click();
    await expect(page.getByRole("spinbutton", { name: "Recent requests kept in memory" })).toHaveValue("500");
  });

  await step("reset", async () => {
    await page.goto(`${core.base}/panel/#/settings/changed`);
    await modal.getByRole("button", { name: "Reset Recent requests kept in memory to 10000" }).click();
    await expect(modal.getByText("Back to 10000")).toBeVisible();
    expect(await saved()).toBe(10000);
  });

  await step("undo", async () => {
    await modal.getByRole("button", { name: /^Undo: Recent requests kept in memory/ }).click();
    await expect(modal.getByText("Now 500, usually 10000")).toBeVisible();
    expect(await saved()).toBe(500);
  });
}
