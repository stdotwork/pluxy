import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { measureContrast } from "./contrast";
import { openPanel, signIn, useCore } from "./support";

const core = useCore();

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
const APPEARANCES = ["light", "dark"] as const;
const SIZES = [
  { width: 1100, height: 760 },
  { width: 640, height: 480 },
] as const;
const AA = 4.5;
const SHOTS = process.env.PLUXY_PARTS_SHOTS;

let bundle = "";

test.beforeAll(() => {
  bundle = join(test.info().project.outputDir, "specimen", "specimen.js");
  mkdirSync(join(bundle, ".."), { recursive: true });
  execFileSync(
    "bun",
    [
      "build",
      join(import.meta.dirname, "specimen", "specimen.tsx"),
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

async function openSpecimen(
  page: Page,
  theme: string,
  appearance: string,
  size: { width: number; height: number },
) {
  await core.mgmt("PUT", "/theme", { id: theme });
  await page.setViewportSize(size);
  await page.emulateMedia({ colorScheme: appearance as "light" | "dark", reducedMotion: "reduce" });
  await page.route("**/panel/specimen.js", (route) =>
    route.fulfill({ path: bundle, contentType: "text/javascript" }),
  );
  await openPanel(page, core);
  await signIn(page, core);
  await page.evaluate(() => {
    const main = document.querySelector('[data-part="main"]');
    if (!main) throw new Error("no pane");
    const box = document.createElement("section");
    box.id = "specimen";
    box.className = "content";
    main.prepend(box);
    const hide = () => {
      for (const el of main.children)
        if (el !== box) (el as HTMLElement).style.setProperty("display", "none", "important");
    };
    hide();
    new MutationObserver(hide).observe(main, { childList: true });
  });
  await page.addScriptTag({ url: `${core.base}/panel/specimen.js` });
  await expect(page.locator('#specimen [data-part="account-row"]').first()).toBeVisible();
}

const specimen = (page: Page) => page.locator("#specimen");

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    for (const size of SIZES) {
      const name = `${theme || "pluxy/default"} ${appearance} ${size.width}x${size.height}`;
      test(`the shared parts fit and read well: ${name}`, async ({ page }) => {
        await openSpecimen(page, theme, appearance, size);
        const s = specimen(page);

        await s
          .getByRole("button", { name: /^Turn back on: old/ })
          .first()
          .click();
        await expect(s.locator(".al-fix-error").first()).toBeVisible();
        await s.getByRole("button", { name: "Replace key", exact: true }).click();
        await expect(s.getByText("Replace the key? Every other window signs out.")).toBeVisible();

        const wide = await page.evaluate(() => {
          const over = (el: Element) => el.scrollWidth > el.clientWidth + 1;
          const out: string[] = [];
          if (document.documentElement.scrollWidth > window.innerWidth + 1) out.push("the window");
          const main = document.querySelector('[data-part="main"]');
          if (main && over(main)) out.push("the pane");
          for (const el of document.querySelectorAll(
            '#specimen [data-part="account-row"], #specimen [data-part="request-row"], #specimen [data-part="setting-row"], #specimen [data-part="state-pane"], #specimen [data-part="connection-card"]',
          )) {
            if (over(el)) out.push(`${el.getAttribute("data-part")}: ${(el.textContent ?? "").slice(0, 40)}`);
          }
          return out;
        });
        expect(wide).toEqual([]);

        const shown = await page.evaluate(() =>
          [...(document.querySelector('[data-part="main"]')?.children ?? [])]
            .filter((el) => getComputedStyle(el).display !== "none")
            .map((el) => `${el.tagName.toLowerCase()}#${el.id}.${el.className}`),
        );
        expect(shown).toEqual(["section#specimen.content"]);
        expect(await s.locator(":scope > *").count()).toBe(1);

        const squeezed = await page.evaluate(() =>
          [...document.querySelectorAll("#specimen .al-name, #specimen .setting-about, #specimen .hr-model")]
            .filter((el) => {
              const em = Number.parseFloat(getComputedStyle(el).fontSize);
              return el.getBoundingClientRect().width + 1 < Math.min(4 * em, el.scrollWidth);
            })
            .map(
              (el) =>
                `${el.className}: ${(el.textContent ?? "").slice(0, 30)} ${el.getBoundingClientRect().width}px`,
            ),
        );
        expect(squeezed).toEqual([]);

        const small = await page.evaluate(() => {
          const probe = document.createElement("div");
          probe.style.height = "var(--px-size-control)";
          document.body.append(probe);
          const least = Math.max(24, probe.getBoundingClientRect().height);
          probe.remove();
          return [
            ...document.querySelectorAll(
              '#specimen button, #specimen a[data-part="button"], #specimen a.hr-row',
            ),
          ]
            .map((el) => ({ el, box: el.getBoundingClientRect() }))
            .filter(({ box }) => box.width > 0 && box.height < least - 0.5)
            .map(
              ({ el, box }) =>
                `${(el.textContent || el.getAttribute("aria-label") || "").slice(0, 30)}: ${box.height}px < ${least}px`,
            );
        });
        expect(small).toEqual([]);

        const texts = s.locator(
          [
            ".al-name",
            ".al-section-name",
            ".serving-words",
            ".al-head",
            '[data-part="state-chip"]',
            ".al-sentence",
            ".al-plain",
            '[data-part="plan-pill"]',
            ".b-meter-value",
            ".b-meter-reset",
            ".al-fix-error",
            ".hr-name",
            ".hr-model",
            ".hr-account",
            ".hr-time",
            '[data-part="badge"]',
            ".setting-name",
            ".setting-description",
            ".setting-note",
            ".setting-saving",
            ".setting-why",
            ".confirm-question",
            ".connection-label",
            ".connection-note",
            ".connection-value code",
            ".tool-chip",
            ".state-pane-title",
            ".b-empty-question",
            ".b-empty-sentence",
            ".state-pane-text p",
            ".state-pane-details summary",
            ".notice",
          ].join(", "),
        );
        const measured = await measureContrast(texts);
        const labels = await texts.evaluateAll((els) =>
          els.map((el) => `${el.className || el.tagName}: ${(el.textContent ?? "").trim().slice(0, 30)}`),
        );
        expect(measured.length).toBeGreaterThan(50);
        const low = measured
          .map((m, i) => ({ label: labels[i], ...m }))
          .filter((m) => m.ratio < AA)
          .map((m) => `${m.label} ${m.ratio.toFixed(2)}:1 (${m.fg} on ${m.bg})`);
        expect(low).toEqual([]);

        if (SHOTS) {
          await page.mouse.move(0, size.height - 1);
          const slug = name.replaceAll("/", "-").replaceAll(" ", "_");
          const pane = page.locator('[data-part="main"]');
          const { scrollHeight, clientHeight } = await pane.evaluate((el) => ({
            scrollHeight: el.scrollHeight,
            clientHeight: el.clientHeight,
          }));
          for (let top = 0, n = 1; top < scrollHeight; top += clientHeight, n++) {
            await pane.evaluate((el, y) => el.scrollTo(0, y), top);
            await page.screenshot({ path: join(SHOTS, `${slug}_${String(n).padStart(2, "0")}.png`) });
          }
        }
      });
    }
  }
}
