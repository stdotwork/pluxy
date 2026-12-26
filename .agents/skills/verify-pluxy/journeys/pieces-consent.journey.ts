import { finishSetupLater, type Journey, setHeight, signIn } from "./lib.ts";

const GUARD = "pluxy/secret-guard";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  await setHeight(page, 1000);
  const offer = page.locator(`[data-part="slot-suggestion"][data-package="${GUARD}"]`);
  const card = page.locator(`[data-part="piece"][data-piece="${GUARD}/removed-today"]`);
  const installed = async () =>
    (await core.mgmt("GET", "/packages")).body.packages.find((p: { id: string }) => p.id === GUARD);

  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await page.mouse.move(2, 2);
  await step("home", async () => {
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await page.waitForTimeout(1500);
  });
  note(
    `home text: ${(
      await page
        .locator("main")
        .innerText()
        .catch(() => "")
    )
      .replace(/\s+/g, " ")
      .slice(0, 600)}`,
  );
  note(`offers on Overview: ${await offer.count()}`);
  await step("greyed-unverified", async () => {
    await expect(offer).toBeVisible();
    await expect(offer).toContainText("Unverified");
    note(`greyed card: ${(await offer.innerText()).replace(/\s+/g, " ")}`);
  });
  await step("consent-dialog", async () => {
    await offer.getByRole("button", { name: "Install Secret guard" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    note(`dialog: ${(await dialog.innerText()).replace(/\s+/g, " ")}`);
    expect(await installed()).toBeUndefined();
  });
  await step("cancel", async () => {
    await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(offer).toBeVisible();
    expect(await installed()).toBeUndefined();
    note("Cancel: dialog closed, nothing installed (GET /packages has no secret-guard)");
  });
  await step("install-anyway", async () => {
    await offer.getByRole("button", { name: "Install Secret guard" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Install anyway" }).click();
    await expect(card).toBeVisible({ timeout: 20000 });
    await expect(offer).toHaveCount(0);
    const p = await installed();
    note(
      `installed: ${JSON.stringify({ id: p?.id, enabled: p?.enabled, state: p?.state, tier: p?.tier })}; card: ${(await card.innerText()).replace(/\s+/g, " ")}`,
    );
    expect(p?.enabled).toBe(true);
  });
}
