import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { goTo, nav, openPanel, signIn, useCore } from "./support";

const core = useCore();

const BRAND = {
  light: { ink: "rgb(17, 16, 16)", gold: "rgb(184, 132, 34)" },
  dark: { ink: "rgb(242, 234, 216)", gold: "rgb(226, 168, 59)" },
} as const;

const BOWL = "M44.5 18 H57 C72.2 18 81.5 27.2 81.5 41.5";

async function shot(target: Locator, name: string) {
  const shots = process.env.BRAND_SHOTS;
  if (!shots) return;
  mkdirSync(shots, { recursive: true });
  await target.screenshot({ path: join(shots, `${name}.png`), animations: "disabled" });
}

async function expectMark(mark: Locator, appearance: keyof typeof BRAND, minSize: number) {
  await expect(mark).toBeVisible();
  const drawn = await mark.evaluate((svg) => {
    const box = svg.getBoundingClientRect();
    const bowl = svg.querySelector("path[fill-rule='evenodd']");
    const needle = svg.querySelector(".brand-gold");
    return {
      width: box.width,
      height: box.height,
      bowl: bowl?.getAttribute("d") ?? "",
      ink: bowl ? getComputedStyle(bowl).fill : "",
      gold: needle ? getComputedStyle(needle).fill : "",
    };
  });
  expect(drawn.bowl.startsWith(BOWL)).toBe(true);
  expect(drawn.ink).toBe(BRAND[appearance].ink);
  expect(drawn.gold).toBe(BRAND[appearance].gold);
  expect(drawn.width).toBeGreaterThanOrEqual(minSize);
  expect(drawn.height).toBeGreaterThanOrEqual(minSize);
}

async function expectLockup(parent: Locator, appearance: keyof typeof BRAND) {
  const lockup = parent.locator('[data-part="brand-lockup"]');
  await expectMark(lockup, appearance, 30);
  await expect(lockup).toHaveAccessibleName("pluxy");
}

async function open(page: Page, appearance: keyof typeof BRAND) {
  await page.emulateMedia({ colorScheme: appearance });
  await openPanel(page, core);
}

for (const appearance of ["light", "dark"] as const) {
  test(`the sign-in, sidebar, setup and About frames draw the brand mark in ${appearance}`, async ({
    page,
  }) => {
    await open(page, appearance);
    const focusBrand = page.locator('[data-part="focus-brand"]');
    await expectLockup(focusBrand, appearance);
    await shot(page.locator(".focus-bar"), `signin-${appearance}`);

    await signIn(page, core);
    await expect(nav(page)).toBeVisible();
    const sidebarTop = page.locator(".sb-top");
    await expectLockup(sidebarTop, appearance);
    await expect(sidebarTop.getByRole("link", { name: "pluxy" })).toBeVisible();
    await shot(sidebarTop, `sidebar-${appearance}`);

    await page.setViewportSize({ width: 700, height: 800 });
    await expectMark(sidebarTop.locator('[data-part="brand-mark"]'), appearance, 18);
    await expect(sidebarTop.getByRole("link", { name: "pluxy" })).toBeVisible();
    await page.setViewportSize({ width: 1280, height: 800 });

    await page.goto(`${core.base}/panel/#/setup`);
    const flowBar = page.locator('[data-part="flow-frame"] .flow-bar');
    await expectLockup(flowBar, appearance);
    await shot(flowBar, `flow-bar-${appearance}`);

    await page.goto(`${core.base}/panel/#/`);
    await goTo(page, "About");
    const lockup = page.locator('[data-part="settings"] [data-part="brand-lockup"]');
    await expectMark(lockup, appearance, 40);
    await expect(lockup).toHaveAccessibleName("pluxy");
    await shot(page.locator('[data-part="settings"]'), `about-${appearance}`);
  });
}
