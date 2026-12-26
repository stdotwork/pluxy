import { type Journey, signIn, signInFakeClaude } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  await signInFakeClaude(core);
  await step("sign-in", () => signIn(j));
  await step("account sign-in again page", async () => {
    await page.goto(`${core.base}/panel/#/accounts/claude-fake/sign-in`);
    await expect(page.getByRole("region", { name: "Sign in again", exact: true })).toBeVisible();
  });
  let started: Promise<any>;
  await step("start Claude subscription (viewer on core's computer)", async () => {
    started = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/accounts/claude-fake/login"),
    );
    await page.getByRole("button", { name: "Start: Claude subscription", exact: true }).click();
    await expect(page.getByText("Waiting for sign-in…")).toBeVisible();
  });
  const login = (await (await started!).json()).login;
  note(
    `login ${login.id} from_this_computer=${login.from_this_computer} input optional=${login.prompt.inputs[0].optional}`,
  );
  await step("paste fold opened", async () => {
    await page.getByText("Page could not be reached?").click();
    await expect(page.getByRole("textbox", { name: /Address of the page/ })).toBeVisible();
  });
  await step("browser returns to pluxy's listener", async () => {
    const r = await fetch(login.prompt.url);
    note(`browser landed on ${r.url.split("?")[0]}: ${r.status} ${(await r.text()).trim()}`);
    await expect(page.getByText("Signed in again.")).toBeVisible({ timeout: 20000 });
  });
}
