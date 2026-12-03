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

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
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
          ".b-meter-label",
          ".b-meter-left",
          ".ha-title",
          ".ha-link",
          ".ha-col-title",
          ".ha-kpis dt",
          ".ha-share-name",
          ".ha-share-count",
          ".home-suggest-title",
          ".home-suggest-line",
          ".home-hide",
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

        const dots = await page.locator(".theme-dots i").evaluateAll((elements) => {
          type Rgba = [number, number, number, number];
          const ctx = document.createElement("canvas").getContext("2d");
          const rgb = (c: string): Rgba => {
            if (!ctx) return [0, 0, 0, 255];
            ctx.clearRect(0, 0, 1, 1);
            ctx.fillStyle = "#000";
            ctx.fillStyle = c;
            ctx.fillRect(0, 0, 1, 1);
            const d = ctx.getImageData(0, 0, 1, 1).data;
            return [d[0] ?? 0, d[1] ?? 0, d[2] ?? 0, d[3] ?? 255];
          };
          const over = (top: Rgba, below: Rgba): Rgba => {
            const a = top[3] / 255;
            return [
              top[0] * a + below[0] * (1 - a),
              top[1] * a + below[1] * (1 - a),
              top[2] * a + below[2] * (1 - a),
              255,
            ];
          };
          const lum = ([r, g, b]: Rgba) => {
            const l = (v: number) => {
              const s = v / 255;
              return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
            };
            return 0.2126 * l(r) + 0.7152 * l(g) + 0.0722 * l(b);
          };
          const ratio = (a: Rgba, b: Rgba) => {
            const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x) as [number, number];
            return (hi + 0.05) / (lo + 0.05);
          };
          const bgOf = (el: Element | null) => {
            const layers: Rgba[] = [];
            for (let cur = el; cur; cur = cur.parentElement) {
              const c = rgb(getComputedStyle(cur).backgroundColor);
              if (c[3] > 0) layers.push(c);
            }
            let b: Rgba = [255, 255, 255, 255];
            for (const l of layers.reverse()) b = over(l, b);
            return b;
          };
          return elements.map((dot) => {
            const style = getComputedStyle(dot);
            const card = dot.closest(".theme-card");
            const ground = bgOf(card);
            const ring = over(rgb(style.borderTopColor), ground);
            const cardName = card?.querySelector(".theme-name")?.textContent ?? "";
            return {
              cardName,
              borderWidth: Number.parseFloat(style.borderTopWidth),
              ringRatio: ratio(ring, ground),
              fill: style.backgroundColor,
            };
          });
        });
        expect(dots.length).toBe(15);
        expect(dots.filter((d) => d.borderWidth < 1 || d.ringRatio < 3)).toEqual([]);
        expect(dots.filter((d) => d.cardName === "Default")[1]?.fill).toBe("rgb(252, 252, 252)");
      } finally {
        await core.mgmt("DELETE", "/themes/me/broken");
      }
    });
  }
}
