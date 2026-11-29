import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { measureContrast } from "./contrast";
import { openPanel, signIn, useCore } from "./support";

const core = useCore();

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
const APPEARANCES = ["light", "dark"] as const;
const AA = 4.5;
const AA_LARGE = 3;
const SHOTS = process.env.PLUXY_BASE_SHOTS;

let bundle = "";

test.beforeAll(() => {
  bundle = join(test.info().project.outputDir, "specimen", "base.js");
  mkdirSync(join(bundle, ".."), { recursive: true });
  execFileSync(
    "bun",
    [
      "build",
      join(import.meta.dirname, "specimen", "base.tsx"),
      "--outfile",
      bundle,
      "--target",
      "browser",
      "--format",
      "iife",
    ],
    { stdio: "inherit" },
  );
});

async function openSpecimen(page: Page, theme: string, appearance: "light" | "dark") {
  await core.mgmt("PUT", "/theme", { id: theme });
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.emulateMedia({ colorScheme: appearance, reducedMotion: "reduce" });
  await page.route("**/panel/base-specimen.js", (route) =>
    route.fulfill({ path: bundle, contentType: "text/javascript" }),
  );
  await page.route("**/panel/base-specimen.css", (route) =>
    route.fulfill({ path: join(import.meta.dirname, "specimen", "base.css"), contentType: "text/css" }),
  );
  await openPanel(page, core);
  await signIn(page, core);
  await page.evaluate(() => {
    const main = document.querySelector('[data-part="main"]');
    if (!main) throw new Error("no pane");
    const box = document.createElement("section");
    box.id = "specimen";
    main.prepend(box);
    const hide = () => {
      for (const el of main.children)
        if (el !== box) (el as HTMLElement).style.setProperty("display", "none", "important");
    };
    hide();
    new MutationObserver(hide).observe(main, { childList: true });
  });
  await page.addStyleTag({ url: `${core.base}/panel/base-specimen.css` });
  await page.addScriptTag({ url: `${core.base}/panel/base-specimen.js` });
  await expect(page.locator('#specimen [data-part="window-meter"]').first()).toBeVisible();
}

async function lowContrast(page: Page, scope: Locator, least = 10): Promise<string[]> {
  await page.evaluate(() => {
    for (const el of document.querySelectorAll("[data-measure]")) el.removeAttribute("data-measure");
  });
  await scope.evaluate((root) => {
    const hidden = (el: Element) => {
      for (let e: Element | null = el; e; e = e.parentElement) {
        const s = getComputedStyle(e);
        if (s.display === "none" || s.visibility === "hidden" || Number.parseFloat(s.opacity) < 0.05)
          return true;
      }
      return false;
    };
    for (const el of root.querySelectorAll("*")) {
      const own = [...el.childNodes].some(
        (n) => n.nodeType === Node.TEXT_NODE && (n.textContent ?? "").trim(),
      );
      if (!own || el.closest(".b-hidden, svg, :disabled, [aria-disabled='true']") || hidden(el)) continue;
      const box = el.getBoundingClientRect();
      if (box.width === 0 || box.height === 0) continue;
      el.setAttribute("data-measure", "");
    }
  });
  const marked = page.locator("[data-measure]");
  const about = await marked.evaluateAll((els) =>
    els.map((el) => {
      const s = getComputedStyle(el);
      const size = Number.parseFloat(s.fontSize);
      const large = size >= 24 || (size >= 18.66 && Number.parseInt(s.fontWeight, 10) >= 700);
      return {
        text: (el.textContent ?? "").trim().slice(0, 40),
        cls: el.getAttribute("class") ?? el.tagName,
        large,
      };
    }),
  );
  expect(about.length).toBeGreaterThanOrEqual(least);
  const measured = await measureContrast(marked);
  return measured.flatMap((m, i) => {
    const a = about[i];
    if (!a) return [];
    const floor = a.large ? AA_LARGE : AA;
    return m.ratio + 0.005 < floor
      ? [`${a.cls} "${a.text}": ${m.ratio.toFixed(2)} (${m.fg} on ${m.bg})`]
      : [];
  });
}

async function shot(target: Page | Locator, name: string) {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  await target.screenshot({ path: join(SHOTS, `${name}.png`), animations: "disabled" });
}

for (const theme of THEMES) {
  for (const appearance of theme === "pluxy/terminal" ? (["dark"] as const) : APPEARANCES) {
    const name = `${theme || "pluxy/default"} ${appearance}`;
    const file = `${(theme || "pluxy/default").replace("/", "-")}-${appearance}`;

    test(`the base components read well: ${name}`, async ({ page }) => {
      await openSpecimen(page, theme, appearance);
      const s = page.locator("#specimen");
      await expect(page.locator("html")).toHaveAttribute("data-appearance", appearance);

      expect(await lowContrast(page, s)).toEqual([]);

      const wide = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
      expect(wide).toBe(false);
      if (SHOTS) {
        await page.setViewportSize({ width: 1280, height: 2400 });
        await page.mouse.move(0, 0);
        await shot(s.locator('[data-part="page-header"]').first(), `${file}-header`);
        const sections = s.locator(".sb-section");
        for (let i = 0; i < (await sections.count()); i++)
          await shot(sections.nth(i), `${file}-section-${i}`);
        await page.setViewportSize({ width: 1280, height: 900 });
      }

      const segment = s.getByRole("button", { name: /^Claude Max: 78% left/ });
      await segment.hover();
      const popover = page.getByRole("dialog", { name: "Claude Max", exact: true });
      await expect(popover).toBeVisible();
      await expect(popover).toHaveAttribute("data-placed", "");
      await expect(popover.getByText("work@example.com")).toHaveCount(0);
      await shot(page, `${file}-pool-popover`);
      await popover.getByRole("button", { name: "Show email" }).click();
      await expect(popover.getByText("work@example.com")).toBeVisible();
      expect(await lowContrast(page, popover, 6)).toEqual([]);
      await page.keyboard.press("Escape");
      await expect(popover).toHaveCount(0);

      await s.getByRole("button", { name: "Show toasts" }).click();
      const stack = s.locator('[data-part="toast-stack"]');
      await expect(stack.locator('[data-part="toast"]')).toHaveCount(3);
      expect(await lowContrast(page, stack, 3)).toEqual([]);
      await shot(page, `${file}-toasts`);

      await s.getByRole("button", { name: "Open dialog" }).click();
      const dialog = page.getByRole("dialog", { name: "Connect Claude Code" });
      await expect(dialog).toBeVisible();
      expect(await lowContrast(page, dialog, 4)).toEqual([]);
      await shot(page, `${file}-dialog`);
      await page.keyboard.press("Escape");
      await expect(dialog).toBeHidden();
    });
  }
}

test("the base components behave: tabs, segments, switches, row actions, toasts", async ({ page }) => {
  await openSpecimen(page, "", "light");
  const s = page.locator("#specimen");

  const tabs = s.getByRole("tablist", { name: "Usage by" });
  await tabs.getByRole("tab", { name: /By tool/ }).focus();
  await page.keyboard.press("ArrowRight");
  await expect(tabs.getByRole("tab", { name: /By account/ })).toHaveAttribute("aria-selected", "true");
  await expect(tabs.getByRole("tab", { name: /By account/ })).toBeFocused();
  await expect(s.getByText("Showing usage grouped by account.")).toBeVisible();

  const range = page.getByRole("group", { name: "Range" });
  await range.getByRole("radio", { name: "30 d" }).check();
  await expect(range.getByRole("radio", { name: "30 d" })).toBeChecked();
  await page.keyboard.press("ArrowRight");
  await expect(range.getByRole("radio", { name: "90 d" })).toBeChecked();

  const affinity = s.getByRole("switch", { name: "Keep a conversation on one account" }).first();
  await expect(affinity).toHaveAttribute("aria-checked", "true");
  await affinity.click();
  await expect(affinity).toHaveAttribute("aria-checked", "false");
  await expect(s.getByRole("switch", { name: "Fallback chains" }).first()).toBeDisabled();

  const row = s.locator('[data-part="row"]').first();
  const actions = row.locator('[data-part="row-actions"]');
  await expect(actions).toHaveCSS("opacity", "0");
  await expect(row.locator(".b-row-aside")).toHaveCSS("opacity", "1");
  await row.hover();
  await expect(actions).toHaveCSS("opacity", "1");
  await expect(row.locator(".b-row-aside")).toHaveCSS("opacity", "0");
  await actions.getByRole("button", { name: "Test" }).focus();
  await page.mouse.move(0, 0);
  await expect(actions).toHaveCSS("opacity", "1");
  await row.getByRole("button", { name: /^Claude Max/ }).click();
  await expect(row).toHaveAttribute("data-selected", "");

  const narrow = await s
    .locator(".sb-narrow .b-setting-grid")
    .first()
    .evaluate((el) => getComputedStyle(el).flexDirection);
  expect(narrow).toBe("column");
  const roomy = await s
    .locator(".b-setting-grid")
    .first()
    .evaluate((el) => getComputedStyle(el).flexDirection);
  expect(roomy).toBe("row");

  await s.getByRole("button", { name: "Show toasts" }).click();
  const stack = s.locator('[data-part="toast-stack"]');
  const box = await stack.boundingBox();
  expect(box && box.x + box.width).toBeGreaterThan(1280 - 40);
  const header = await s.locator('[data-part="page-header"]').first().boundingBox();
  expect(box?.y).toBeGreaterThanOrEqual(header?.height ?? 48);
  expect(box?.y).toBeLessThan((header?.height ?? 48) + 40);
  await expect(stack.getByRole("alert")).toHaveText(/Could not reach Claude/);
  await stack.getByRole("button", { name: "Undo" }).click();
  await expect(stack.getByText("Claude Max 2 removed")).toHaveCount(0);
  await expect(stack.locator('[data-part="toast"]')).toHaveCount(2);
});
