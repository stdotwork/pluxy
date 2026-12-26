import { type Journey, setHeight, signIn } from "./lib.ts";

const PKG = "pluxy/quota-history";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const account = process.env.PV_ACCOUNT ?? "work-max";
  await setHeight(page, 1100);
  const card = page.locator(`[data-part="piece"][data-piece="${PKG}/history"]`);
  const chart = card.locator('[data-part="time-chart"]');

  await step("sign-in", () => signIn(j));
  await step("account", async () => {
    await page.goto(`${core.base}/panel/#/accounts/${encodeURIComponent(account)}`);
    await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  });
  const installed = await card.count();
  if (installed === 0) {
    await step("suggested", async () => {
      const offer = page.locator(`[data-part="slot-suggestion"][data-package="${PKG}"]`);
      await expect(offer).toBeVisible({ timeout: 20000 });
      await offer.scrollIntoViewIfNeeded();
      note(`offer: ${(await offer.innerText()).replace(/\s+/g, " ")}`);
    });
    await step("install", async () => {
      await page.getByRole("button", { name: "Install Quota history" }).click();
      const dialog = page.getByRole("dialog");
      if (await dialog.isVisible().catch(() => false)) {
        note(`dialog: ${(await dialog.innerText()).replace(/\s+/g, " ")}`);
        await dialog.getByRole("button", { name: /^Install/ }).click();
      }
      await expect(card).toBeVisible({ timeout: 30000 });
    });
  }
  await step("week", async () => {
    await card.scrollIntoViewIfNeeded();
    await expect(chart).toHaveAttribute("data-range", "7d");
    note(`readout: ${await card.locator(".pc-time-readout").innerText()}`);
  });
  await step("hover", async () => {
    const box = await card.locator("svg").boundingBox();
    if (!box) throw new Error("no chart");
    await page.mouse.move(box.x + box.width * 0.55, box.y + box.height * 0.5);
    note(`hover: ${await card.locator(".pc-time-readout").innerText()}`);
  });
  await step("day", async () => {
    await card.getByRole("radio", { name: "24 hours" }).check();
    await expect(chart).toHaveAttribute("data-range", "24h");
    await page.mouse.move(0, 0);
  });
  await step("month", async () => {
    await card.getByRole("radio", { name: "30 days" }).check();
    await expect(chart).toHaveAttribute("data-range", "30d");
  });
  await step("keyboard", async () => {
    await card.locator("svg").focus();
    await page.keyboard.press("End");
    await page.keyboard.press("ArrowLeft");
    note(`keys: ${await card.locator(".pc-time-readout").innerText()}`);
  });
  await step("numbers", async () => {
    await card.getByRole("button", { name: "Show the numbers" }).click();
    const rows = card.locator('[data-part="time-chart-numbers"] tbody tr');
    note(`table rows: ${await rows.count()}`);
    note(`first row: ${(await rows.first().innerText()).replace(/\s+/g, " ")}`);
  });
  const hist = (await core.mgmt(
    "GET",
    `/accounts/${encodeURIComponent(account)}/quota/history?since=30d`,
  )) as {
    body: { readings: unknown[] };
  };
  note(`stored readings (API, capped at 5000): ${hist.body.readings.length}`);
}
