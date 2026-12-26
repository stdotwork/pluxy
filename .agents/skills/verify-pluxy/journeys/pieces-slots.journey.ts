import { finishSetupLater, type Journey, mainNav, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  await setHeight(page, 1000);
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await core.chat("fake-model", "hello");
  const slots = async (where: string) => {
    await page.waitForTimeout(1500);
    note(
      `${where}: ${await page.locator('[data-part="slot"]').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.slot + " => " + (e as HTMLElement).innerText.replace(/\s+/g, " ").slice(0, 300)).join(" || ") || "(no slot drawn)")}`,
    );
  };
  await step("home", async () => {
    await mainNav(page).getByRole("link", { name: "Overview", exact: true }).click();
    await page.mouse.move(2, 2);
    await slots("home");
  });
  await step("usage", async () => {
    await mainNav(page).getByRole("link", { name: "Usage", exact: true }).click();
    await slots("usage");
  });
  await step("account", async () => {
    await mainNav(page).getByRole("link", { name: "Accounts", exact: true }).click();
    await page.locator('[data-part="account-row"] a.al-name').first().click();
    await page.getByRole("link", { name: "All settings", exact: true }).click();
    await expect(page.locator('[data-part="account-page"]')).toBeVisible();
    await slots("account");
  });
  await step("request", async () => {
    await mainNav(page).getByRole("link", { name: "Requests", exact: true }).click();
    await page.locator('[data-part="request-row"]').first().click();
    await slots("request");
  });
  await step("tools", async () => {
    await mainNav(page).getByRole("link", { name: "Tools", exact: true }).click();
    await slots("tools");
  });
  await step("routing", async () => {
    await mainNav(page).getByRole("link", { name: "Accounts", exact: true }).click();
    await page.getByRole("tab", { name: "Order & fallbacks", exact: true }).click();
    await expect(page.locator('[data-part="route-picture"]')).toBeVisible();
    await page.getByText("More ways", { exact: true }).click();
    await slots("routing");
  });
}
