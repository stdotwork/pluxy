import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { goTo, nav, openPanel, settingsModal, signIn, useCore, viewTabs } from "./support";

const core = useCore();

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
const APPEARANCES = ["light", "dark"] as const;
const SIZES = [
  { width: 1100, height: 760 },
  { width: 640, height: 480 },
] as const;
const SHOTS = process.env.PANEL_SHOTS_DIR;
const fixtures = join(import.meta.dirname, "..", "tests", "fixtures");

async function open(page: Page, theme: string, appearance: string, size: { width: number; height: number }) {
  await core.mgmt("PUT", "/theme", { id: theme });
  await page.setViewportSize(size);
  await page.emulateMedia({ colorScheme: appearance as "light" | "dark" });
  await openPanel(page, core);
  await signIn(page, core);
}

const scrollToHeading = (page: Page, heading: string) =>
  page.getByRole("region", { name: heading, exact: true }).evaluate((e) => {
    let pane = e.parentElement;
    while (pane && !/(auto|scroll)/.test(getComputedStyle(pane).overflowY)) pane = pane.parentElement;
    if (pane) pane.scrollTop += e.getBoundingClientRect().top - pane.getBoundingClientRect().top;
  });

const name = (theme: string) => (theme || "pluxy/default").replace("pluxy/", "");

test("Settings opens as a modal on General, with its sections in three groups, and closes back where it was", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
  await nav(page).getByRole("link", { name: "Settings", exact: true }).click();
  const modal = settingsModal(page);
  await expect(page.getByRole("dialog", { name: "General" })).toBeVisible();
  await expect(page).toHaveURL(/#\/settings\/general$/);

  const groups = await modal.locator(".sm-group").evaluateAll((gs) =>
    gs.map((g) => ({
      label: g.querySelector(".sm-group-label")?.textContent ?? "",
      links: [...g.querySelectorAll("a")].map((a) => a.textContent),
    })),
  );
  expect(groups).toEqual([
    { label: "Basics", links: ["General", "Alerts", "Appearance", "Updates", "About"] },
    { label: "This pluxy", links: ["Access", "History & logs", "What you changed"] },
    { label: "Advanced", links: ["Network", "Config file"] },
  ]);
  for (const group of ["Basics", "This pluxy", "Advanced"])
    await expect(modal.getByRole("list", { name: group, exact: true })).toBeVisible();
  await expect(modal.getByRole("link", { name: "General", exact: true })).toHaveAttribute(
    "aria-current",
    "page",
  );
  await expect(page.getByRole("switch", { name: "Hide names" })).toBeVisible();
  await expect(page.getByRole("radiogroup", { name: "Appearance" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Sign out", exact: true })).toBeVisible();
  await expect(modal.getByRole("button", { name: "Run setup", exact: true })).toBeVisible();
  await expect(modal.getByRole("searchbox")).toHaveCount(0);

  await page.keyboard.press("Escape");
  await expect(modal).toHaveCount(0);
  await expect(page).toHaveURL(/#\/usage$/);
  await expect(page.getByRole("heading", { level: 1, name: "Usage" })).toBeVisible();
});

test("Side tabs stack on wide screens and stay in a row on phones", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Requests");
  await goTo(page, "Appearance");
  const side = settingsModal(page).getByRole("radio", { name: "Side", exact: true });
  try {
    await side.press("Space");
    await expect(side).toBeChecked();
    await page.keyboard.press("Escape");

    const views = viewTabs(page);
    const first = views.getByRole("tab", { name: "All requests" });
    const second = views.getByRole("tab", { name: "Request logs" });
    await expect(views).toHaveAttribute("aria-orientation", "vertical");
    const top = (tab: typeof first) => tab.evaluate((el) => el.getBoundingClientRect().top);
    expect(await top(second)).toBeGreaterThan(await top(first));
    await first.press("ArrowDown");
    await expect(second).toHaveAttribute("aria-selected", "true");
    await expect(second).toBeFocused();

    await page.setViewportSize({ width: 390, height: 844 });
    await expect(views).toHaveAttribute("aria-orientation", "horizontal");
    expect(await top(second)).toBe(await top(first));
    await expect(second).toBeFocused();

    await page.setViewportSize({ width: 1100, height: 800 });
    await expect(views).toHaveAttribute("aria-orientation", "vertical");
    await expect(second).toBeFocused();

    const usage = nav(page).getByRole("link", { name: "Usage", exact: true });
    await usage.focus();
    await page.setViewportSize({ width: 1099, height: 800 });
    await expect(views).toHaveAttribute("aria-orientation", "horizontal");
    await expect(usage).toBeFocused();
  } finally {
    await core.mgmt("PATCH", "/appearance", { layout: { tabs: null } });
  }
});

test("Tab and Shift+Tab go round inside Settings and never reach the page behind it", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "About");
  const modal = settingsModal(page);
  const stops = await modal.evaluate((box) => box.querySelectorAll("a[href], button:not(:disabled)").length);
  for (const key of ["Tab", "Shift+Tab"]) {
    const seen: string[] = [];
    for (let i = 0; i < stops + 4; i++) {
      await page.keyboard.press(key);
      seen.push(
        await page.evaluate(() => {
          const el = document.activeElement;
          const box = document.querySelector('[data-part="settings"]');
          return el && box?.contains(el) ? "inside" : (el?.tagName ?? "none");
        }),
      );
    }
    expect(seen.filter((where) => where !== "inside")).toEqual([]);
  }
});

test("Settings search finds a row by a word a CLIProxyAPI user knows, opens its section and points at it", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "General");
  const search = settingsModal(page).getByRole("combobox", { name: "Search settings" });
  await search.fill("session affinity");
  const results = settingsModal(page).getByRole("listbox", { name: "Settings found" });
  await expect(results.getByRole("option").first()).toContainText("Keep a conversation on one account");
  await search.press("Enter");
  await expect(page).toHaveURL(/#\/routing$/);
  await expect(settingsModal(page)).toHaveCount(0);
  await expect(page.locator("[data-pulse]")).toContainText("Keep a conversation on one account");

  await goTo(page, "General");
  await search.fill("nothing like this");
  await expect(settingsModal(page).getByText("No setting matches that.")).toBeVisible();
  await search.press("Escape");
  await expect(search).toHaveValue("");
  await expect(settingsModal(page)).toBeVisible();
});

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    for (const size of SIZES) {
      const where = `${name(theme)}, ${appearance}, ${size.width}x${size.height}`;
      const shot = async (page: Page, file: string) => {
        if (!SHOTS) return;
        mkdirSync(SHOTS, { recursive: true });
        await page.screenshot({
          path: join(SHOTS, `${file}-${name(theme)}-${appearance}-${size.width}.png`),
          animations: "disabled",
        });
      };
      const fits = async (page: Page) => {
        expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
        const wide = await page.evaluate(() => {
          const control = Number.parseFloat(
            getComputedStyle(document.documentElement).getPropertyValue("--px-size-control"),
          );
          const main = document.querySelector("main");
          return [...document.querySelectorAll<HTMLElement>("main .btn, header .btn")]
            .filter((b) => b.getBoundingClientRect().height > 0)
            .filter((b) => b.getBoundingClientRect().height < control - 0.5)
            .map((b) => `${b.textContent}: ${b.getBoundingClientRect().height} < ${control}`)
            .concat(main && main.scrollWidth > main.clientWidth ? ["the page area scrolls sideways"] : []);
        });
        expect(wide).toEqual([]);
      };

      test(`General fits: ${where}`, async ({ page }) => {
        await open(page, theme, appearance, size);
        await goTo(page, "General");
        await fits(page);
        await shot(page, "general");
        await page.getByRole("switch", { name: "Hide names" }).check();
        await expect(page.getByRole("button", { name: "Names hidden", exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "general-hidden");
      });

      test(`Appearance fits, and its cards are one size with one gap: ${where}`, async ({ page }) => {
        await open(page, theme, appearance, size);
        await goTo(page, "Appearance");
        await expect(page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio")).toHaveCount(5);
        await fits(page);
        const boxes = await page.locator(".theme-grid .theme-card").evaluateAll((cards) =>
          cards.map((c) => {
            const r = c.getBoundingClientRect();
            return { x: r.x, y: r.y, w: r.width, h: r.height };
          }),
        );
        expect(boxes).toHaveLength(5);
        for (const b of boxes) {
          expect(Math.abs(b.w - (boxes[0]?.w ?? 0))).toBeLessThan(1);
          expect(Math.abs(b.h - (boxes[0]?.h ?? 0))).toBeLessThan(1);
        }
        const gaps = new Set<number>();
        for (const [i, b] of boxes.entries()) {
          const next = boxes[i + 1];
          if (!next) continue;
          gaps.add(Math.round(next.y === b.y ? next.x - (b.x + b.w) : next.y - (b.y + b.h)));
        }
        expect(gaps.size).toBe(1);
        await shot(page, "themes");
        if (SHOTS) {
          for (const [heading, file] of [
            ["Layout", "themes-layout"],
            ["Add a theme", "themes-add"],
          ] as const) {
            await scrollToHeading(page, heading);
            await shot(page, file);
          }
        }

        await page
          .getByLabel("Choose files", { exact: true })
          .setInputFiles(join(fixtures, "t3-docs-nightfall.json"));
        await expect(page.getByText("Added and turned on Nightfall.")).toBeVisible();
        await expect(page.getByRole("button", { name: "Save theme file", exact: true })).toBeVisible();
        await expect(page.getByRole("button", { name: "Remove Nightfall", exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "themes-added");
        await page.getByRole("button", { name: "Remove Nightfall", exact: true }).click();
        await expect(page.getByRole("button", { name: "Yes, remove Nightfall", exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "themes-removing");
        await page.getByRole("button", { name: "Yes, remove Nightfall", exact: true }).click();
        await expect(page.getByRole("radiogroup", { name: "Theme" }).getByRole("radio")).toHaveCount(5);
      });
    }
  }
}

test("Appearance: a stored file it cannot use, a load that failed, and a refused add show their notices", async ({
  page,
}) => {
  const size = SIZES[0];
  await open(page, "", "light", size);
  const shot = async (file: string) => {
    if (!SHOTS) return;
    mkdirSync(SHOTS, { recursive: true });
    await page.screenshot({ path: join(SHOTS, `${file}.png`), animations: "disabled" });
  };
  await goTo(page, "Appearance");

  const paste = page.getByLabel("Or paste a theme file");
  await paste.fill('{"foo": 1}');
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await expect(page.getByRole("alert")).toContainText("Not added:");
  await shot("themes-not-added");

  expect((await core.mgmt("PUT", "/themes/me/broken", { name: "Broken Thing" })).status).toBe(200);
  await core.mgmt("PUT", "/theme", { id: "me/broken" });
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("status").filter({ hasText: "cannot be used" })).toBeVisible();
  await scrollToHeading(page, "Theme");
  await shot("themes-unusable");
  await core.mgmt("DELETE", "/themes/me/broken");

  let down = true;
  await page.route("**/v0/management/themes", (route) =>
    down
      ? route.fulfill({
          status: 500,
          contentType: "application/json",
          body: '{"error":{"code":"internal","message":"core is down"}}',
        })
      : route.continue(),
  );
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  const lost = page.getByRole("alert").filter({ hasText: "Could not load pluxy's themes" });
  await expect(lost).toBeVisible();
  await scrollToHeading(page, "Theme");
  await shot("themes-load-failed");
  down = false;
  await lost.getByRole("button", { name: "Try again", exact: true }).click();
  await expect(lost).toHaveCount(0);
});

test("in a small window Settings keeps the section, search and close together above the page", async ({
  page,
}) => {
  await open(page, "", "light", SIZES[1]);
  await nav(page).getByRole("link", { name: "Settings", exact: true }).press("Enter");
  const modal = settingsModal(page);
  const title = modal.getByRole("heading", { level: 1 });
  const close = modal.getByRole("button", { name: "Close settings" });
  const search = modal.getByRole("combobox", { name: "Search settings" });
  await expect(title).toBeFocused();
  for (const size of [SIZES[1], { width: 390, height: 844 }, { width: 320, height: 568 }]) {
    await page.setViewportSize(size);
    await expect(modal).toHaveCSS("width", `${size.width}px`);
    await expect(modal).toHaveCSS("height", `${size.height}px`);
    for (const control of [close, title, search]) {
      await expect(control).toBeInViewport({ ratio: 1 });
      expect((await control.boundingBox())?.y).toBeLessThan(64);
    }
  }
  const sections = modal.getByRole("navigation", { name: "Settings" });
  const picker = sections.getByRole("button", { name: /Settings section/ });
  await expect(sections.getByRole("link")).toHaveCount(0);
  await page.keyboard.press("Tab");
  await expect(picker).toBeFocused();
  await picker.press("Enter");
  await expect(sections.getByRole("link", { name: "General" })).toHaveAttribute("aria-current", "page");
  await page.keyboard.press("Tab");
  await expect(sections.getByRole("link", { name: "General" })).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(picker).toBeFocused();
  await expect(picker).toHaveAttribute("aria-expanded", "false");
  await picker.click();
  await sections.getByRole("link", { name: "Appearance", exact: true }).click();
  await expect(title).toHaveText("Appearance");
  await expect(picker).toHaveText("Appearance");
  await expect(picker).toHaveAttribute("aria-expanded", "false");
  await search.fill("e");
  await search.press("ArrowUp");
  const last = sections.getByRole("option").last();
  await expect(last).toHaveAttribute("aria-selected", "true");
  await expect(last).toBeInViewport({ ratio: 0.98 });
  await expect(search).toBeInViewport({ ratio: 1 });
  await search.press("Escape");
  await expect(search).toBeFocused();
  await search.fill("session affinity");
  await search.press("Enter");
  await expect(page).toHaveURL(/#\/routing$/);
  await expect(modal).toHaveCount(0);
  await expect(viewTabs(page).getByRole("tab", { name: "Order & fallbacks" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
});

test("Settings keeps the current section visible and keyboard focus inside when changing width", async ({
  page,
}) => {
  const phone = { width: 320, height: 480 };
  await open(page, "pluxy/paper", "light", phone);
  await goTo(page, "Access");
  const modal = settingsModal(page);
  const picker = modal.getByRole("button", { name: "Settings section, Access" });
  const link = modal.getByRole("navigation", { name: "Settings" }).getByRole("link", { name: "Access" });
  await expect(modal.getByRole("heading", { level: 1 })).toBeFocused();
  await picker.press("Enter");
  await expect(link).toBeInViewport({ ratio: 1 });
  await expect(link).toHaveAttribute("aria-current", "page");
  await page.setViewportSize(SIZES[0]);
  await expect(picker).toHaveCount(0);
  await expect(modal.getByRole("heading", { level: 1 })).toBeFocused();
  await link.focus();
  await page.setViewportSize(phone);
  await expect(picker).toHaveAttribute("aria-expanded", "false");
  await expect(modal.getByRole("heading", { level: 1 })).toBeFocused();
  const search = modal.getByRole("combobox", { name: "Search settings" });
  await search.press("Control+k");
  const palette = page.getByRole("dialog", { name: "Search pluxy" }).getByRole("combobox");
  await expect(palette).toBeFocused();
  await page.setViewportSize(SIZES[0]);
  await expect(picker).toHaveCount(0);
  await expect(palette).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(search).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(modal).toHaveCount(0);
});

test("Settings search jumps to an Appearance row and the page keeps the gallery, Save/Remove and file controls", async ({
  page,
}) => {
  await open(page, "", "light", SIZES[0]);
  await goTo(page, "General");
  const search = settingsModal(page).getByRole("combobox", { name: "Search settings" });
  await search.fill("width");
  await expect(settingsModal(page).getByRole("option").first()).toContainText("Layout");
  await search.press("Enter");
  await expect(settingsModal(page).getByRole("heading", { level: 1 })).toHaveText("Appearance");
  await expect(page.getByRole("region", { name: "Layout", exact: true })).toBeVisible();
  await expect(page.getByRole("radiogroup", { name: "Appearance" }).getByRole("radio")).toHaveCount(3);
  await expect(page.getByText("Light, dark, or whatever your system uses.")).toBeVisible();
  await expect(page.locator(".setting-name", { hasText: /^Width$/ })).toBeVisible();
  await expect(page.getByRole("radiogroup", { name: "Theme" })).toBeVisible();
  await expect(page.getByLabel("Choose files", { exact: true })).toBeVisible();
  await expect(page.getByLabel("Or paste a theme file")).toBeVisible();
  await expect(page.getByLabel("Your CSS")).toBeVisible();
  await expect(page.getByRole("searchbox", { name: "Search settings", exact: true })).toBeHidden();
});

test("a long theme description expands in full on keyboard focus", async ({ page }) => {
  const longText =
    "A deliberately long theme description that wraps past three lines on a gallery card so a keyboard user tabbing to the card can read the fourth and fifth lines without hovering.";
  expect(
    (
      await core.mgmt("PUT", "/themes/me/wordy", {
        theme_version: 0,
        id: "me/wordy",
        name: "Wordy",
        description: longText,
        appearance: "both",
      })
    ).status,
  ).toBe(200);
  try {
    await open(page, "me/wordy", "light", SIZES[0]);
    await goTo(page, "Appearance");
    const card = page.locator(".theme-card", { hasText: "Wordy" });
    const about = card.locator(".theme-about");
    await expect(about).toBeVisible();
    const before = await about.evaluate((el) => ({
      scrollHeight: el.scrollHeight,
      clientHeight: el.clientHeight,
    }));
    expect(before.scrollHeight).toBeGreaterThan(before.clientHeight);

    await page.getByRole("button", { name: "Remove Wordy", exact: true }).focus();
    await page.keyboard.press("Tab");
    const radio = card.locator('input[type="radio"]');
    await expect(radio).toBeFocused();
    expect(await radio.evaluate((el) => el.matches(":focus-visible"))).toBe(true);
    const after = await about.evaluate((el) => ({
      scrollHeight: el.scrollHeight,
      clientHeight: el.clientHeight,
      overflow: getComputedStyle(el).overflow,
    }));
    expect(after.overflow).toBe("visible");
    expect(after.scrollHeight).toBeLessThanOrEqual(after.clientHeight + 1);
  } finally {
    await core.mgmt("PUT", "/theme", { id: "" });
    await core.mgmt("DELETE", "/themes/me/wordy");
  }
});
