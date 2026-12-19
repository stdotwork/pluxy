import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { goTo, signIn, useCore } from "./support";

const core = useCore();

const ADDRESS = "http://127.0.0.1:39703";

async function openAt(page: Page) {
  await page.route(`${ADDRESS}/**`, async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/v0/management/events") return route.abort();
    const response = await route.fetch({ url: core.base + url.pathname + url.search });
    await route.fulfill({ response });
  });
  await page.goto(`${ADDRESS}/panel/`);
  await signIn(page, core);
}

test.afterEach(async ({ page }) => {
  await page.unrouteAll({ behavior: "wait" });
});

type Box = { x: number; y: number; width: number; height: number };

function strip(page: Page) {
  return page.locator('[data-part="page-header"]').evaluate((header) => {
    const box = (el: Element): Box => {
      const r = el.getBoundingClientRect();
      return { x: r.x, y: r.y, width: r.width, height: r.height };
    };
    const shown = (el: Element) => el.getBoundingClientRect().width > 0;
    return {
      strip: box(header),
      border: Number.parseFloat(getComputedStyle(header).borderBottomWidth),
      controls: [...header.querySelectorAll("a, button, input, select, [role=tab]")]
        .filter(shown)
        .map((el) => ({ name: el.textContent || el.getAttribute("aria-label"), ...box(el) })),
    };
  });
}

async function expectStripHolds(page: Page, where: string) {
  const s = await strip(page);
  const bottom = s.strip.y + s.strip.height - s.border;
  for (const c of s.controls) {
    const at = `${where}: ${c.name}`;
    expect.soft(c.x, at).toBeGreaterThanOrEqual(s.strip.x);
    expect.soft(c.x + c.width, at).toBeLessThanOrEqual(s.strip.x + s.strip.width + 0.5);
    expect.soft(c.y, at).toBeGreaterThanOrEqual(s.strip.y);
    expect.soft(c.y + c.height, at).toBeLessThanOrEqual(bottom + 0.5);
  }
}

for (const [theme, appearance] of [
  ["", "dark"],
  ["", "light"],
  ["pluxy/paper", "light"],
] as const) {
  for (const [width, height] of [
    [1100, 760],
    [640, 480],
  ] as const) {
    const name = `${theme.replace("pluxy/", "") || "default"}-${appearance}-${width}x${height}`;
    test(`the core's row names the whole address and the header holds its controls: ${name}`, async ({
      page,
    }) => {
      await core.mgmt("PUT", "/theme", { id: theme });
      await page.emulateMedia({ colorScheme: appearance });
      await page.setViewportSize({ width, height });
      await openAt(page);
      const dir = process.env.PANEL_SHOTS_DIR;
      if (dir) mkdirSync(dir, { recursive: true });

      const row = page.locator('[data-part="status"]').getByRole("link");
      await expect(row).toHaveAttribute("title", new RegExp(`· ${ADDRESS.replaceAll(".", "\\.")}$`));
      await expect(row).toHaveAttribute("href", "#/settings/network");
      await expect.soft(row).toBeInViewport({ ratio: 1 });
      if (dir) await page.screenshot({ path: join(dir, `status-row-${name}.png`), animations: "disabled" });

      await expectStripHolds(page, "Home");
      await goTo(page, "Accounts");
      await expect(
        page.locator('[data-part="header-actions"]').getByRole("link", { name: "Add an account" }),
      ).toBeVisible();
      await expectStripHolds(page, "Accounts");
      await goTo(page, "Usage");
      await expectStripHolds(page, "Usage");
      if (dir)
        await page.screenshot({ path: join(dir, `strip-accounts-${name}.png`), animations: "disabled" });
    });
  }
}

test("the sidebar resizes by drag and by keys, keeps its width, and resets on double-click", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await openAt(page);
  const sidebar = page.locator('[data-slot="sidebar"]');
  const handle = page.getByRole("separator", { name: "Sidebar width" });
  const width = async () => Math.round((await sidebar.boundingBox())?.width ?? 0);
  const start = await width();

  const box = await handle.boundingBox();
  if (!box) throw new Error("no resize handle");
  const y = box.y + box.height / 2;
  await page.mouse.move(box.x + box.width / 2, y);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 60, y, { steps: 4 });
  await page.mouse.up();
  await expect.poll(width).toBe(start + 60);

  await page.reload();
  await expect(sidebar).toBeVisible();
  await expect.poll(width).toBe(start + 60);

  await handle.focus();
  await page.keyboard.press("ArrowLeft");
  await expect.poll(width).toBe(start + 44);

  const moved = await handle.boundingBox();
  if (!moved) throw new Error("no resize handle");
  await page.mouse.move(moved.x + moved.width / 2, y);
  await page.mouse.down();
  await page.mouse.move(0, y, { steps: 4 });
  await page.mouse.up();
  await expect.poll(width).toBe(208);

  await handle.dblclick();
  await expect.poll(width).toBe(start);
  await expect(handle).toHaveAttribute("aria-valuenow", String(start));
});
