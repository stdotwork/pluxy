import { readFileSync } from "node:fs";
import { join } from "node:path";
import { type Journey, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step, note } = j;
  const menu = page.getByRole("dialog", { name: "Search pluxy" });
  const run = page.getByRole("dialog", { name: "example-count" });
  const lines = run.getByRole("log", { name: "Output" }).locator(".command-run-line");
  const state = run.getByRole("status");
  const args = run.getByLabel("Arguments");
  const coreLog = () => {
    try {
      return readFileSync(join(process.env.PV_RUN ?? "", "core.log"), "utf8");
    } catch {
      return "";
    }
  };

  const logStart = coreLog().length;
  await step("sign-in", () => signIn(j));

  await step("palette-count", async () => {
    await page.keyboard.press("Control+k");
    const field = menu.getByRole("combobox");
    await expect(field).toBeFocused();
    await field.fill("count");
    await expect(
      menu.getByRole("group", { name: "From extensions" }).getByRole("option", { name: /example-count/ }),
    ).toBeVisible();
  });

  await step("choose-example-count", async () => {
    await menu
      .getByRole("group", { name: "From extensions" })
      .getByRole("option", { name: /example-count/ })
      .click();
    await expect(run).toBeVisible();
    await expect(run).toContainText("Example count");
    await expect(args).toHaveAttribute("placeholder", "[--slow] [--json] [n]");
  });

  await step("run-3", async () => {
    await args.fill("3");
    await args.press("Enter");
    await expect(lines).toHaveText(["1", "2", "3"]);
    await expect(state).toHaveText("Finished");
  });

  await step("run-slow-30", async () => {
    await args.fill("--slow 30");
    await args.press("Enter");
    await expect(lines).toHaveText(["1"]);
    await expect(state).toHaveText("Running…");
  });

  await step("stop", async () => {
    await run.getByRole("button", { name: "Stop" }).click();
    await expect(state).toHaveText("Stopped", { timeout: 5000 });
    await expect(run.getByRole("button", { name: "Stop" })).toHaveCount(0);
  });

  await step("core-log-cancel", async () => {
    const fresh = () =>
      /.*example-count: cancelled after \d+ of 30.*/.exec(coreLog().slice(logStart))?.[0] ?? "";
    await expect.poll(fresh, { timeout: 5000 }).not.toBe("");
    note(`core.log (this run only): ${fresh()}`);
  });
}
