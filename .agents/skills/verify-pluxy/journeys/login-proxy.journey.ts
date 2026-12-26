import { type Journey, signIn, signInFakeClaude } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const proxy = process.env.PV_LOGIN_PROXY ?? "";
  await signInFakeClaude(core);
  await step("sign-in", () => signIn(j));
  await step("add account page, proxy folded", async () => {
    await page.goto(`${core.base}/panel/#/accounts`);
    await page
      .getByRole("link", { name: "Add an account" })
      .or(page.getByRole("button", { name: "Add an account" }))
      .first()
      .click();
    await page.locator('[data-part="provider-tile"][data-extension="pluxy/codex"]').click();
    await expect(page.getByText("Sign in through a proxy")).toBeVisible();
  });
  await step("add account page, proxy unfolded", async () => {
    await page.getByText("Sign in through a proxy").click();
    await page.getByLabel("Proxy address").fill("socks5://bad host");
    await expect(page.getByLabel("Keep using it for this account's requests")).toBeVisible();
  });
  await step("account sign-in again page", async () => {
    await page.goto(`${core.base}/panel/#/accounts/claude-fake/sign-in`);
    await expect(page.getByRole("region", { name: "Sign in again", exact: true })).toBeVisible();
  });
  let started: Promise<any>;
  await step("proxy given, sign-in started", async () => {
    await page.getByText("Sign in through a proxy").click();
    await page.getByLabel("Proxy address").fill(proxy);
    started = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/accounts/claude-fake/login"),
    );
    await page.getByRole("button", { name: "Start: Claude subscription", exact: true }).click();
    await expect(page.getByRole("button", { name: "Open sign-in page" })).toBeVisible();
  });
  const res = await started!;
  note(
    `sent: ${JSON.stringify({ ...res.request().postDataJSON(), login_proxy_url: res.request().postDataJSON().login_proxy_url ? "<the proxy>" : undefined })}`,
  );
  const login = (await res.json()).login;
  const back = await fetch(login.prompt.url, { redirect: "manual" });
  const address = back.headers.get("location") ?? "";
  await step("paste and finish", async () => {
    await page.getByRole("textbox", { name: /Address of the page/ }).fill(address);
    await page.getByRole("button", { name: "Finish sign-in", exact: true }).click();
    await expect(page.getByText("Signed in again.")).toBeVisible({ timeout: 20000 });
  });
}
