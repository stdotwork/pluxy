import { type Journey, finishSetupLater, setHeight, signIn } from "./lib.ts";

const PKG = "pluxy/cache-keeper";

export default async function (j: Journey) {
  const { page, expect, step, note } = j;
  const model = process.env.PV_MODEL ?? "fake-model";
  await setHeight(page, 1100);
  const card = page.locator(`[data-part="piece"][data-piece="${PKG}/kept-chats"]`);

  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await step("home", async () => {
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await expect(card).toBeVisible({ timeout: 20000 });
  });
  await step("card", async () => {
    await expect(card.getByText(model).first()).toBeVisible({ timeout: 30000 });
    await card.scrollIntoViewIfNeeded();
  });
  const text = (await card.innerText()).replace(/\s+/g, " ");
  note(`card: ${text}`);
  for (const prompt of ["Look at my diff", "You review code", "Quick one"]) {
    if (text.includes(prompt)) throw new Error(`the card shows prompt text: ${prompt}`);
  }
}
