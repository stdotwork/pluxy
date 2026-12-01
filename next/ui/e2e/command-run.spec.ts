import { expect, type Page, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ commands: true });

const menu = (page: Page) => page.getByRole("dialog", { name: "Search pluxy" });
const run = (page: Page) => page.getByRole("dialog", { name: "example-count" });
const output = (page: Page) => run(page).getByRole("log", { name: "Output" });
const lines = (page: Page) => output(page).locator(".command-run-line");
const state = (page: Page) => run(page).getByRole("status");

async function openRun(page: Page) {
  await page.keyboard.press("Control+k");
  const field = menu(page).getByRole("combobox");
  await expect(field).toBeFocused();
  await field.fill("count");
  const group = menu(page).getByRole("group", { name: "From extensions" });
  await expect(group).toBeVisible();
  await group.getByRole("option", { name: /example-count/ }).click();
  await expect(menu(page)).toHaveCount(0);
  await expect(run(page)).toBeVisible();
}

async function runWith(page: Page, args: string) {
  const field = run(page).getByLabel("Arguments");
  await field.fill(args);
  await field.press("Enter");
}

test.beforeEach(async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
});

test("a command from an extension is found in the palette, runs, stops and shows its errors", async ({
  page,
}) => {
  await openRun(page);
  await expect(run(page)).toContainText("Example count");
  await expect(run(page)).toContainText("Counts to a number, one line at a time.");
  await expect(run(page).getByLabel("Arguments")).toHaveAttribute("placeholder", "[--slow] [--json] [n]");

  await runWith(page, "3");
  await expect(lines(page)).toHaveText(["1", "2", "3"]);
  await expect(state(page)).toHaveText("Finished");

  await runWith(page, "--slow 30");
  await expect(lines(page)).toHaveText(["1"]);
  await expect(state(page)).toHaveText("Running…");
  await run(page).getByRole("button", { name: "Stop" }).click();
  await expect(state(page)).toHaveText("Stopped", { timeout: 5000 });
  await expect(run(page).getByRole("button", { name: "Stop" })).toHaveCount(0);

  await runWith(page, "--nope");
  await expect(state(page)).toHaveText("Ended with exit code 2");
  await expect(
    output(page).locator('[data-stream="err"]', { hasText: "Usage: example-count" }),
  ).toBeVisible();
  await expect(output(page).locator('[data-stream="out"]')).toHaveCount(0);

  await page.keyboard.press("Escape");
  await expect(run(page)).toHaveCount(0);
  await page.keyboard.press("Control+k");
  const field = menu(page).getByRole("combobox");
  await expect(field).toBeFocused();
  await field.fill("count");
  await expect(menu(page).getByRole("group", { name: "From extensions" })).toBeVisible();
  await field.fill("");
  await expect(menu(page).getByRole("group", { name: "Pages" })).toBeVisible();
  await expect(menu(page).getByRole("group", { name: "From extensions" })).toHaveCount(0);
  await expect(menu(page).getByRole("option", { name: /example-count/ })).toHaveCount(0);
});

test("arguments with an unclosed quote are not run, and say why", async ({ page }) => {
  await openRun(page);
  await runWith(page, "'1 2");
  await expect(run(page).getByRole("alert")).toContainText("opening ' with no closing one");
  await expect(output(page)).toHaveCount(0);
  await runWith(page, "'2'");
  await expect(lines(page)).toHaveText(["1", "2"]);
  await expect(run(page).getByRole("alert")).toHaveCount(0);
});

test("quoted arguments reach the command as one argument, and Escape while it runs stops it", async ({
  page,
}) => {
  await openRun(page);
  await runWith(page, '"--slow" 30');
  await expect(lines(page)).toHaveText(["1"]);
  await page.keyboard.press("Escape");
  await expect(run(page)).toHaveCount(0);
  await expect(menu(page)).toHaveCount(0);
});
