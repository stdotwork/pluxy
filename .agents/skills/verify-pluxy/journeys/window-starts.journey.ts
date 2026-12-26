import { type Journey, setHeight, signIn } from "./lib.ts";

const PIECE = "pluxy/cache-keeper/window-starts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const id = process.env.PV_ACCOUNT ?? "local-1";
  const label = process.env.PV_LABEL ?? "piece";
  await setHeight(page, 1100);
  const piece = page.locator(`[data-part="piece"][data-piece="${PIECE}"]`);

  await step("sign-in", () => signIn(j));
  await step(label, async () => {
    await page.goto(`${core.base}/panel/#/accounts/${encodeURIComponent(id)}`);
    await expect(piece).toBeVisible({ timeout: 30000 });
    await piece.scrollIntoViewIfNeeded();
  });
  note(`${label}: ${(await piece.innerText()).replace(/\s+/g, " ")}`);
}
