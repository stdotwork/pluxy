import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, openSomethingElse, pageTitle, signIn, useCore } from "./support";

test.setTimeout(300_000);
const core = useCore();

const THEMES = ["", "pluxy/terminal", "pluxy/paper"] as const;
const APPEARANCES = ["light", "dark"] as const;
const SIZES = [
  { width: 1100, height: 760 },
  { width: 640, height: 480 },
] as const;
const SHOTS = process.env.PANEL_SHOTS_DIR;

const address = (page: Page) => page.getByRole("region", { name: "Address", exact: true });
const examples = (page: Page) => page.getByRole("region", { name: "Examples", exact: true });
const showExample = (page: Page, name: string) => examples(page).getByText(name, { exact: true }).click();

async function openAnotherTool(page: Page) {
  await goTo(page, "Tools");
  await openSomethingElse(page);
  await page.locator('a[href="#/tools/other"]').first().click();
  await expect(page.getByRole("heading", { level: 1, name: "Another tool" })).toBeVisible();
}

test("About shows the build, Models the served models, and Another tool the address of each API", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "About");
  await expect(pageTitle(page)).toHaveText("About");

  const status = await core.mgmt<{ version: string; commit: string }>("GET", "/status");
  const about = page.locator(".about-facts");
  await expect(page.locator("h2", { hasText: "About" })).toHaveCount(0);
  await expect(about).toContainText("Version");
  await expect(about).toContainText(status.body.version);
  await expect(about).toContainText("Built");
  await expect(about).toContainText("Settings file");
  await expect(about).toContainText("pluxy has read it as it is saved now.");
  await expect(about).toContainText(core.base);

  await goTo(page, "Models");
  await expect(pageTitle(page)).toHaveText("Tools");
  const models = page.getByRole("region", { name: "Models your tools can ask for" });
  const alpha = models.locator('[data-part="model-group"]').filter({ hasText: "test/alpha" });
  await expect(alpha.getByText("alpha-model", { exact: true })).toBeVisible();
  await expect(alpha.locator('[data-part="model-accounts"] li')).toHaveText(["alpha-1", "alpha-2"]);
  await expect(alpha).toContainText("1 model");
  const local = models.locator('[data-part="model-group"]').filter({ hasText: "test/local" });
  await expect(local.getByText("fake-model", { exact: true })).toBeVisible();
  await expect(local).toContainText("local-1");

  const again = page.waitForRequest((r) => r.url().endsWith("/v0/management/models"));
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await again;
  await expect(alpha.getByText("alpha-model", { exact: true })).toBeVisible();

  await openAnotherTool(page);
  await expect(address(page)).toContainText(core.base);
  await showExample(page, "OpenAI API");
  await expect(examples(page)).toContainText(`${core.base}/v1`);
  await showExample(page, "Claude API");
  await expect(examples(page)).toContainText(core.base);
  await page.locator(".another-tool-back-link").click();
  await expect(pageTitle(page)).toHaveText("Tools");
});

test("switching APIs during a copy never marks a different address as Copied", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await openAnotherTool(page);
  const pending = await page.evaluateHandle(() => {
    const writes: { text: string; finish: () => void; fail: () => void }[] = [];
    document.execCommand = () => false;
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: (text: string) => new Promise<void>((finish, fail) => writes.push({ text, finish, fail })),
      },
    });
    return writes;
  });
  const card = address(page);
  const copy = card.getByRole("button");
  await copy.click();
  expect(await pending.evaluate((writes) => writes.map((w) => w.text))).toEqual([`${core.base}/v1`]);
  await card.getByRole("radio", { name: /Claude/ }).check();
  await expect(card.locator("code")).toHaveText(core.base);
  await pending.evaluate((writes) => writes.shift()?.finish());
  expect(await copy.textContent()).toBe("Copy");

  await copy.click();
  await pending.evaluate((writes) => writes.shift()?.fail());
  await expect(copy).toHaveText("Not copied");
  await copy.click();
  expect(await pending.evaluate((writes) => writes.map((w) => w.text))).toEqual([core.base]);
  await pending.evaluate((writes) => writes.shift()?.finish());
  await expect(copy).toHaveText("Copied");
});

test("Copy puts an address and a model's name on the clipboard", async ({ page, context }) => {
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openPanel(page, core);
  await signIn(page, core);
  await openAnotherTool(page);
  await address(page).getByRole("button", { name: "Copy", exact: true }).click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toContain(core.base);
  await page
    .getByRole("region", { name: "Model", exact: true })
    .getByRole("button", { name: "Copy" })
    .click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe("alpha-model");
  await goTo(page, "Models");
  await page.getByRole("button", { name: "Copy alpha-model", exact: true }).click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe("alpha-model");
});

test("a model list core cannot give says so and offers Try again", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.route("**/v0/management/models", (route) =>
    route.fulfill({
      status: 500,
      contentType: "application/json",
      body: JSON.stringify({ error: { code: "internal", message: "no model list today" } }),
    }),
  );
  await goTo(page, "Models");
  const models = page.getByRole("region", { name: "Models your tools can ask for" });
  await expect(models).toContainText("Could not read the models");
  await expect(models).not.toContainText("No models yet");
  await expect(models.getByRole("button", { name: "Try again", exact: true })).toBeVisible();
});

for (const theme of THEMES) {
  for (const appearance of APPEARANCES) {
    for (const size of SIZES) {
      const where = `${theme || "pluxy/default"}, ${appearance}, ${size.width}x${size.height}`.replace(
        "pluxy/",
        "",
      );
      const open = async (page: Page) => {
        await core.mgmt("PUT", "/theme", { id: theme });
        await page.setViewportSize(size);
        await page.emulateMedia({ colorScheme: appearance });
        await openPanel(page, core);
        await signIn(page, core);
      };
      const shot = async (page: Page, file: string) => {
        if (!SHOTS) return;
        mkdirSync(SHOTS, { recursive: true });
        await page.screenshot({
          path: join(
            SHOTS,
            `${file}-${(theme || "default").replace("pluxy/", "")}-${appearance}-${size.width}.png`,
          ),
          animations: "disabled",
        });
      };
      const fits = async (page: Page) => {
        expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);
        const wrong = await page.evaluate(() => {
          const control = Number.parseFloat(
            getComputedStyle(document.documentElement).getPropertyValue("--px-size-control"),
          );
          const main =
            document.querySelector('[data-part="settings"] .sm-body') ?? document.querySelector("main");
          const small = [
            ...document.querySelectorAll<HTMLElement>(
              ".sm-body .btn, main .btn, header .btn, .sm-body .b-button, main .b-button",
            ),
          ]
            .filter((b) => b.getBoundingClientRect().height > 0)
            .filter((b) => b.getBoundingClientRect().height < control - 0.5)
            .map((b) => `${b.textContent}: ${b.getBoundingClientRect().height} < ${control}`);
          const broken = [...document.querySelectorAll<HTMLElement>(".network-url")]
            .filter(
              (u) =>
                u.getBoundingClientRect().height >
                Number.parseFloat(getComputedStyle(u).lineHeight || "0") * 1.6 + 4,
            )
            .map((u) => `${u.textContent} is broken inside`);
          return small
            .concat(broken)
            .concat(main && main.scrollWidth > main.clientWidth ? ["the page area scrolls sideways"] : []);
        });
        expect(wrong).toEqual([]);
      };

      test(`Models and Another tool fit: ${where}`, async ({ page, context }) => {
        await context.grantPermissions(["clipboard-read", "clipboard-write"]);
        await open(page);
        await goTo(page, "Models");
        await expect(page.getByText("alpha-model", { exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "models");
        await page.getByRole("button", { name: "Copy alpha-model", exact: true }).click();
        await shot(page, "models-copied");
        await openAnotherTool(page);
        await expect(address(page)).toContainText(core.base);
        await fits(page);
        await shot(page, "another-tool");
      });

      test(`About and Models other states fit: ${where}`, async ({ page }) => {
        const status = await core.mgmt<{ desired: object }>("GET", "/status");
        await page.route("**/v0/management/status", (route) =>
          route.fulfill({
            json: {
              ...status.body,
              safe_mode: true,
              desired: { revision: 9, at: "2026-11-25T22:00:00Z", error: "line 3: unknown key" },
            },
          }),
        );
        await page.route("**/v0/management/models", (route) => route.fulfill({ json: { models: [] } }));
        await open(page);
        await goTo(page, "About");
        await expect(page.getByText("pluxy was started in safe mode", { exact: false })).toBeVisible();
        await fits(page);
        await shot(page, "about-safe-mode");
        await goTo(page, "Models");
        await expect(page.getByText("No models yet", { exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "models-empty");
        await page.unroute("**/v0/management/models");
        await page.route("**/v0/management/models", (route) =>
          route.fulfill({
            status: 500,
            contentType: "application/json",
            body: JSON.stringify({ error: { code: "internal", message: "no model list today" } }),
          }),
        );
        await page.getByRole("button", { name: "Refresh", exact: true }).click();
        await expect(page.getByText("Could not read the models", { exact: true })).toBeVisible();
        await fits(page);
        await shot(page, "models-failed");
      });
    }
  }
}

test("General turns starting with the computer on and off", async ({ page }) => {
  let starts = false;
  await page.route("**/v0/management/status", async (route) => {
    const reply = await route.fetch();
    await route.fulfill({
      response: reply,
      json: { ...(await reply.json()), starts_with_computer: starts, can_start_with_computer: true },
    });
  });
  await page.route("**/v0/management/start-with-computer", async (route) => {
    const asked = route.request().postDataJSON() as { on: boolean };
    starts = asked.on;
    await route.fulfill({ json: asked });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "General");
  const start = page.getByRole("switch", { name: "Start with the computer" });
  await expect(start).not.toBeChecked();
  await start.click({ force: true });
  await expect(start).toBeChecked();
  await page.reload();
  await expect(start).toBeChecked();
});
