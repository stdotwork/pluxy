import { expect, type Page, test } from "@playwright/test";
import { closeSettings, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });
const DEMO = "Codex";
const KEY = "Tobias laptop key";
const MASKED = "To***ey";

async function nameKey(page: Page) {
  await page.route(/\/v0\/management\/(usage\?|client-keys|devices\/traffic)/, async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replaceAll(`"label":"${DEMO}"`, `"label":"${KEY}"`);
    await route.fulfill({ response, body });
  });
}

test.afterEach(({ page }) => page.unrouteAll({ behavior: "wait" }));

const shown = (page: Page) =>
  page.evaluate(() =>
    [
      document.body.textContent,
      ...[...document.querySelectorAll("[title], [aria-label]")].flatMap((el) => [
        el.getAttribute("title"),
        el.getAttribute("aria-label"),
      ]),
    ].join("\n"),
  );

const looks = (page: Page) =>
  page.evaluate(() => ({
    marks: [...document.querySelectorAll('[data-part="usage-breakdown"] [data-tool-mark]')].map(
      (el) => `${el.getAttribute("data-tool-mark")} ${el.getAttribute("data-series")}`,
    ),
    colours: [
      ...document.querySelectorAll<HTMLElement>('[data-part="usage-breakdown"] [style*="--ch-colour"]'),
    ].map((el) => el.style.getPropertyValue("--ch-colour")),
  }));

test("Usage hides the names of keys while names are hidden, and keeps their marks and colours", async ({
  page,
}) => {
  await nameKey(page);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
  const table = page.locator('[data-part="usage-breakdown"]');
  await expect(table).toContainText(KEY);
  const before = await looks(page);
  expect(before.marks.length).toBeGreaterThan(1);
  expect(before.colours.length).toBeGreaterThan(1);

  await goTo(page, "General");
  await page.getByRole("switch", { name: "Hide names" }).check();
  await closeSettings(page);
  await goTo(page, "Usage");
  await expect(table).toContainText(MASKED);
  expect(await looks(page)).toEqual(before);
  expect(await shown(page)).not.toContain(KEY);

  await table.getByRole("button", { name: MASKED, exact: true }).click();
  await expect(page.locator('[data-part="usage-chip"]')).toContainText(MASKED);
  expect(await shown(page)).not.toContain(KEY);

  await page.goto(`${core.base}/panel/#/usage?range=day`);
  await expect(page.locator('[data-part="usage-movers"]')).toContainText(MASKED);
  expect(await shown(page)).not.toContain(KEY);
});

test("the panels of an account and of a computer hide the names of keys while names are hidden", async ({
  page,
}) => {
  await nameKey(page);
  await openPanel(page, core);
  await signIn(page, core);
  const pane = page.locator('[data-part="detail"]');
  const panels = [
    { place: "Accounts", open: () => page.locator('a.al-name[href*="codex-pro"]').click() },
    { place: "Devices", open: () => page.locator('[data-node="here"]').click() },
  ];
  for (const { place, open } of panels) {
    await goTo(page, place);
    await open();
    await expect(pane).toContainText(KEY);
  }
  await goTo(page, "General");
  await page.getByRole("switch", { name: "Hide names" }).check();
  await closeSettings(page);
  for (const { place, open } of panels) {
    await goTo(page, place);
    if ((await pane.count()) === 0) await open();
    await expect(pane).toContainText(MASKED);
    expect(await shown(page)).not.toContain(KEY);
  }
});
