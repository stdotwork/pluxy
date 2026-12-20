import { expect, type Page, test } from "@playwright/test";
import { measureContrast } from "./contrast";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

test.beforeAll(async () => {
  const r = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "fake-model", messages: [{ role: "user", content: "hi" }] }),
  });
  expect(r.status).toBe(200);
  await r.arrayBuffer();
});

const THEMES = ["", "pluxy/terminal", "pluxy/paper", "pluxy/atelier", "pluxy/midnight"] as const;
const APPEARANCES = ["light", "dark"] as const;
const TONES = ["ok", "warn", "danger", "muted", "info", "update"] as const;
const SURFACES = ["bg", "surface", "surface-raised", "selected"] as const;
const AA = 4.5;

async function open(page: Page, theme: string, appearance: (typeof APPEARANCES)[number]) {
  await core.mgmt("PUT", "/theme", { id: theme });
  await page.emulateMedia({ colorScheme: appearance });
  await openPanel(page, core);
  await signIn(page, core);
}

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    const name = `${theme || "pluxy/default"} in ${appearance}`;
    test(`badge text is readable on every surface: ${name}`, async ({ page }) => {
      await open(page, theme, appearance);
      await page.evaluate(
        ({ tones, surfaces }) => {
          const host = document.createElement("div");
          host.id = "badge-samples";
          for (const surface of surfaces) {
            const box = document.createElement("div");
            box.dataset.surface = surface;
            box.style.background = `var(--px-color-${surface})`;
            box.style.padding = "8px";
            for (const tone of tones) {
              const badge = document.createElement("span");
              badge.className = "badge";
              badge.dataset.part = "badge";
              badge.dataset.tone = tone;
              badge.textContent = `${tone} sample`;
              box.append(badge, " ");
            }
            host.append(box);
          }
          document.querySelector("main")?.prepend(host);
        },
        { tones: [...TONES], surfaces: [...SURFACES] },
      );
      const badges = page.locator("#badge-samples .badge");
      const all = await measureContrast(badges);
      expect(all).toHaveLength(TONES.length * SURFACES.length);
      const low = all
        .map((m, i) => ({
          tone: TONES[i % TONES.length],
          surface: SURFACES[Math.floor(i / TONES.length)],
          ...m,
        }))
        .filter((m) => m.ratio < AA)
        .map((m) => `${m.tone} on ${m.surface}: ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
      expect(low).toEqual([]);
    });

    test(`Home's status, quota views and week are readable: ${name}`, async ({ page }) => {
      await open(page, theme, appearance);
      await goTo(page, "Home");
      await expect(page.locator('[data-part="home-status"]')).toBeVisible();
      await expect(page.locator('[data-part="home-activity"]')).toBeVisible();
      const parts = page.locator(
        [
          ".home-headline",
          ".home-facts",
          ".home-section-title",
          ".home-section-link",
          ".hq-provider-name",
          ".hq-provider-count",
          ".hm-win-label",
          ".hm-win-left",
          ".hm-win-when",
          ".ha-title",
          ".ha-link",
          ".ha-col-title",
          ".ha-kpis dt",
          ".ha-share-name",
          ".ha-share-count",
        ].join(", "),
      );
      const measured = await measureContrast(parts);
      const texts = await parts.allTextContents();
      expect(measured.length).toBeGreaterThanOrEqual(15);
      const low = measured
        .map((m, i) => ({ text: texts[i]?.trim().slice(0, 30), ...m }))
        .filter((m) => m.ratio < AA)
        .map((m) => `"${m.text}": ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
      expect(low).toEqual([]);

      const views = page.getByRole("group", { name: "Show quota" });
      await views.getByRole("radio", { name: "By account", exact: true }).check();
      await expect(page.locator('[data-part="home-quota"]')).toHaveAttribute("data-view", "account");
      const cards = page.locator(
        [
          ".hq-group-name",
          ".hq-group-sum",
          ".hq-card-name",
          ".hq-mini-label",
          ".hq-mini-left",
          ".hq-mini-reset",
        ].join(", "),
      );
      const cardMeasured = await measureContrast(cards);
      const cardTexts = await cards.allTextContents();
      expect(cardMeasured.length).toBeGreaterThanOrEqual(10);
      const cardLow = cardMeasured
        .map((m, i) => ({ text: cardTexts[i]?.trim().slice(0, 30), ...m }))
        .filter((m) => m.ratio < AA)
        .map((m) => `"${m.text}": ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
      expect(cardLow).toEqual([]);

      await views.getByRole("radio", { name: "By time", exact: true }).check();
      await expect(page.locator('[data-part="home-quota"]')).toHaveAttribute("data-view", "time");
      const agenda = page.locator(".hq-now-name, .hq-now-left, .hq-quiet, .hq-agenda-day, .hq-agenda-time");
      const agendaMeasured = await measureContrast(agenda);
      const agendaTexts = await agenda.allTextContents();
      expect(agendaMeasured.length).toBeGreaterThanOrEqual(3);
      const agendaLow = agendaMeasured
        .map((m, i) => ({ text: agendaTexts[i]?.trim().slice(0, 30), ...m }))
        .filter((m) => m.ratio < AA)
        .map((m) => `"${m.text}": ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
      expect(agendaLow).toEqual([]);
    });

    test(`segment labels, theme names and setting words are readable on the Appearance page: ${name}`, async ({
      page,
    }) => {
      expect((await core.mgmt("PUT", "/themes/me/broken", { name: "Broken Thing" })).status).toBe(200);
      try {
        await open(page, theme, appearance);
        await goTo(page, "Appearance");
        const spans = page.locator(".segment span");
        expect(await spans.count()).toBeGreaterThan(0);
        await expect(page.locator(".theme-card[data-unusable] .theme-about")).toBeVisible();
        const parts = page.locator(
          ".segment span, .segment span small, .theme-name, .theme-about, .setting-name, .setting-description",
        );
        const measured = await measureContrast(parts);
        const texts = await parts.allTextContents();
        const low = measured
          .map((m, i) => ({ text: texts[i]?.trim().slice(0, 30), ...m }))
          .filter((m) => m.ratio < AA)
          .map((m) => `"${m.text}": ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
        expect(low).toEqual([]);

        const samples = page.locator(".theme-sample:not([data-empty])");
        await expect(samples).toHaveCount(5);
        const sampleParts = page.locator(
          ".theme-sample .ts-name, .theme-sample .ts-left, .theme-sample .ts-reset",
        );
        const sampleMeasured = await measureContrast(sampleParts);
        expect(sampleMeasured).toHaveLength(15);
        const sampleTexts = await sampleParts.allTextContents();
        const sampleLow = sampleMeasured
          .map((m, i) => ({ text: sampleTexts[i]?.trim(), ...m }))
          .filter((m) => m.ratio < AA)
          .map((m) => `sample "${m.text}": ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
        expect(sampleLow).toEqual([]);
        const pages = await page
          .locator(".theme-sample .ts-page")
          .evaluateAll((elements) => elements.map((el) => getComputedStyle(el).backgroundColor));
        expect(pages[0]).toBe(appearance === "light" ? "rgb(252, 252, 252)" : "rgb(11, 11, 13)");
        expect(new Set(pages).size).toBe(5);
      } finally {
        await core.mgmt("DELETE", "/themes/me/broken");
      }
    });
  }
}
