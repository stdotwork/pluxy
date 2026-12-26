import { type Journey, setHeight, signIn } from "./lib.ts";

const PKG = "pluxy/quota-alerts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  await setHeight(page, 1100);
  const card = page.locator(`[data-part="piece"][data-piece="${PKG}/running-low"]`);

  await step("sign-in", () => signIn(j));
  await step("home", async () => {
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await expect(card).toBeVisible({ timeout: 20000 });
  });
  await step("readings", async () => {
    const accounts = (await core.mgmt("GET", "/accounts")) as { body: { accounts: { id: string }[] } };
    for (const a of accounts.body.accounts) {
      const r = await core.mgmt("GET", `/accounts/${encodeURIComponent(a.id)}/quota`);
      note(`quota ${a.id} -> ${(r as { status: number }).status}`);
    }
    await expect(card.getByText("Used up").first()).toBeVisible({ timeout: 70000 });
  });
  note(`card: ${(await card.innerText()).replace(/\s+/g, " ")}`);
  await step("toasts", async () => {
    const toast = page.locator('[data-part="toast"]').filter({ hasText: "Limit used up" });
    await expect(toast.first()).toBeVisible({ timeout: 20000 });
    note(`toast: ${(await toast.first().innerText()).replace(/\s+/g, " ")}`);
  });
  await step("card", async () => {
    await card.scrollIntoViewIfNeeded();
  });
  const notes = (await core.mgmt("GET", "/notifications")) as {
    body: { notifications: { package: string; title: string; body: string }[] };
  };
  for (const n of notes.body.notifications.filter((n) => n.package === PKG))
    note(`notification: ${n.title}: ${n.body}`);
}
