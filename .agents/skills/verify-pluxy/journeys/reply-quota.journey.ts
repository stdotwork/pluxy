import { type Journey, openDestination, signIn } from "./lib.ts";

const ID = "quota-check";
const MODEL = "quota-model";

export default async function (j: Journey) {
  const { page, expect, step, core } = j;
  const quotaCalls: string[] = [];
  page.on("request", (r) => {
    if (new URL(r.url()).pathname.endsWith(`/accounts/${ID}/quota`)) quotaCalls.push(r.url());
  });
  const used = async () => {
    const r = await core.mgmt("GET", "/accounts");
    const a = r.body.accounts.find((x: { id: string }) => x.id === ID);
    return a.quota.quota.limits.find((l: { id: string }) => l.id === "five_hour").used_percent as number;
  };
  const inTwoHours = Math.floor(Date.now() / 1000) + 7200;
  await core.addFakeAccount(
    ID,
    { reply_quota: true, five_hour_percent: 40, five_hour_resets_at: inTwoHours },
    { models: [MODEL] },
  );
  await core.mgmt("GET", `/accounts/${ID}/quota`);
  await step("sign-in", () => signIn(j));
  const before = await used();
  j.note(`five_hour before: ${before}% (GET /accounts)`);
  await step("accounts-before", async () => {
    await openDestination(j, "Accounts");
    await expect(page.getByText(`${100 - before}%`).first()).toBeVisible();
  });
  for (let i = 0; i < 2; i++) await core.chat(MODEL, "hi");
  const after = await used();
  j.note(`five_hour after two replies: ${after}% (GET /accounts)`);
  await step("accounts-after-replies", async () => {
    await expect(page.getByText(`${100 - after}%`).first()).toBeVisible({ timeout: 20_000 });
  });
  await step("account-page", async () => {
    await page.locator(`a[href$="pick=${ID}"]`).first().click();
    await page.getByRole("link", { name: "All settings", exact: true }).click();
    await expect(page.getByText(`${100 - after}%`).first()).toBeVisible();
  });
  j.note(`panel quota reads (GET /accounts/{id}/quota): ${quotaCalls.length}`);
  expect(quotaCalls).toEqual([]);
}
