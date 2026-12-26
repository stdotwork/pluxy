import { type Journey, mainNav, openDestination, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step, core } = j;
  await step("sign-in", () => signIn(j));
  await step("main-nav", async () => {
    for (const name of ["Overview", "Accounts", "Usage", "Requests", "Tools", "Extensions", "Settings"])
      await expect(mainNav(page).getByRole("link", { name, exact: true })).toBeVisible();
  });
  await step("accounts", async () => {
    await openDestination(j, "Accounts");
    await expect(page.getByRole("heading", { level: 1, name: "Accounts" })).toBeVisible();
    for (const id of ["local-1", "alpha-1", "alpha-2"])
      await expect(page.locator(`a[href$="pick=${id}"]`).first()).toBeVisible();
  });
  const listed = await core.mgmt("GET", "/accounts");
  j.note(
    `GET /accounts: ${listed.status}, ids ${listed.body.accounts.map((a: { id: string }) => a.id).join(",")}`,
  );
}
