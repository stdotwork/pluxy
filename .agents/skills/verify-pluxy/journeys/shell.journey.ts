import { type Journey, mainNav, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect } = j;
  await step("sign-in", () => signIn(j));
  for (const name of ["Overview", "Accounts", "Usage", "Requests", "Tools", "Extensions"]) {
    await step(`place-${name}`, async () => {
      await mainNav(page).getByRole("link", { name, exact: true }).click();
      await page.waitForTimeout(800);
    });
  }
  const exts = await page.locator('[data-part="nav-group"] a').all();
  if (exts[0])
    await step("ext-page", async () => {
      await exts[0].click();
      await page.waitForTimeout(800);
    });
  await step("settings", async () => {
    await mainNav(page).getByRole("link", { name: "Settings", exact: true }).click();
    await page.waitForTimeout(800);
  });
  for (const s of ["themes", "routing", "access", "logging", "config-file", "network", "about"]) {
    await step(`settings-${s}`, async () => {
      await page.evaluate((h) => {
        location.hash = h;
      }, `#/settings/${s}`);
      await page.waitForTimeout(800);
    });
  }
  const sections = page.getByRole("navigation", { name: "Settings" });
  const picker = sections.getByRole("button", { name: /Settings section/ });
  await step("phone-sections", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await picker.press("Enter");
    await expect(sections.getByRole("link", { name: "Appearance", exact: true })).toBeVisible();
  });
  await step("phone-appearance", async () => {
    await page.keyboard.press("Escape");
    await expect(picker).toBeFocused();
    await expect(picker).toHaveAttribute("aria-expanded", "false");
    await picker.press("Enter");
    await sections.getByRole("link", { name: "Appearance", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Appearance", level: 1 })).toBeFocused();
    await expect(picker).toHaveAttribute("aria-expanded", "false");
  });
  await page.setViewportSize({ width: 1280, height: 800 });
  await step("close-settings", async () => {
    await page.keyboard.press("Escape");
    await page.waitForTimeout(400);
  });
  await step("palette", async () => {
    await page.keyboard.press("Control+k");
    await page.waitForTimeout(500);
  });
  await step("palette-typed", async () => {
    await page.keyboard.type("auth");
    await page.waitForTimeout(500);
  });
  await page.keyboard.press("Escape");
  await step("resized", async () => {
    const h = page.getByRole("separator", { name: "Sidebar width" });
    const b = await h.boundingBox();
    if (!b) throw new Error("no splitter");
    await page.mouse.move(b.x + 8, 400);
    await page.mouse.down();
    await page.mouse.move(b.x + 68, 400, { steps: 4 });
    await page.mouse.up();
    await page.waitForTimeout(300);
  });
  await step("narrow", async () => {
    await page.setViewportSize({ width: 760, height: 800 });
    await page.waitForTimeout(600);
  });
}
