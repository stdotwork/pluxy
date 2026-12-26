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
  await step("start Claude subscription (remote viewer)", async () => {
    started = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/accounts/claude-fake/login"),
    );
    await page.getByRole("button", { name: "Start: Claude subscription", exact: true }).click();
    await expect(page.getByText("Copy that page's whole address", { exact: false })).toBeVisible();
  });
  const login = (await (await started!).json()).login;
  note(
    `login ${login.id} from_this_computer=${login.from_this_computer} input optional=${login.prompt.inputs[0].optional}`,
  );
  const back = await fetch(login.prompt.url, { redirect: "manual" });
  const address = back.headers.get("location") ?? "";
  note(`the browser would end on ${address.split("?")[0]} (unreachable from the viewer's computer)`);
  await step("paste another sign-in's address", async () => {
    await page
      .getByRole("textbox", { name: /Address of the page/ })
      .fill("http://localhost:54545/callback?code=old&state=not-this-one");
    await page.getByRole("button", { name: "Finish sign-in", exact: true }).click();
    await expect(page.getByText("That address is from another sign-in", { exact: false })).toBeVisible();
  });
  await step("paste the address the browser ended on", async () => {
    await page.getByRole("textbox", { name: /Address of the page/ }).fill(address);
    await page.getByRole("button", { name: "Finish sign-in", exact: true }).click();
    await expect(page.getByText("Signed in again.")).toBeVisible({ timeout: 20000 });
  });
  const after = await core.mgmt("GET", `/logins/${login.id}`);
  note(`core: ${login.id} state=${after.body.login.state}`);
  expect(after.body.login.state).toBe("done");
}
