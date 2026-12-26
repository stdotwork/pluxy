import { type Journey, mainNav, setHeight, signIn } from "./lib.ts";

const GUARD = "pluxy/secret-guard";

export default async function (j: Journey) {
  const { page, core, expect, step, softStep, note } = j;
  await setHeight(page, 1100);
  const pluxy = (...args: string[]) => {
    const { exit, out } = core.cli(...args);
    note(`pluxy ${args.join(" ")} -> exit ${exit}: ${out}`);
    return exit;
  };

  const piece = (id: string) => page.locator(`[data-part="piece"][data-piece="${id}"]`);
  const guardCard = piece(`${GUARD}/removed-today`);
  const offer = page.locator(`[data-part="slot-suggestion"][data-package="${GUARD}"]`);
  const homeSlot = page.locator('[data-part="slot"][data-slot="home.card"]');

  await step("sign-in", () => signIn(j));
  await page.mouse.move(2, 2);
  await page.evaluate(() => {
    (window as unknown as { sameDocument: boolean }).sameDocument = true;
  });
  const loads: string[] = [];
  page.on("load", () => loads.push(page.url()));

  await step("home-cards", async () => {
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await expect(guardCard).toHaveAttribute("data-state", "ok");
    await expect(guardCard.locator(".pc-stat-number")).toHaveText("0");
    await expect(guardCard.locator(".pc-stat-label")).toHaveText("keys removed today");
    await expect(piece("test/pieces/good").locator(".pc-stat-number")).toHaveText("7");
    await expect(piece("test/pieces/bad")).toHaveAttribute("data-state", "bad");
  });
  note(`good: ${(await piece("test/pieces/good").innerText()).replace(/\s+/g, " ")}`);
  note(`bad: ${(await piece("test/pieces/bad").innerText()).replace(/\s+/g, " ")}`);
  note(`guard: ${(await guardCard.innerText()).replace(/\s+/g, " ")}`);
  const boxes = {
    quota: await page.locator('[data-part="home-quota"]').boundingBox(),
    slot: await homeSlot.first().boundingBox(),
    activity: await page.locator('[data-part="home-requests"]').boundingBox(),
  };
  note(
    `layout: quota ${JSON.stringify(boxes.quota)} | slot ${JSON.stringify(boxes.slot)} | week ${JSON.stringify(boxes.activity)}`,
  );
  note(
    `home slot heading: ${await homeSlot
      .first()
      .locator("h2, h3")
      .first()
      .innerText()
      .catch(() => "(none)")}`,
  );
  const status = page.locator('[data-part="home-status"]');
  note(`status: ${(await status.count()) ? (await status.innerText()).replace(/\s+/g, " ") : "(none)"}`);

  const KEY = `sk-${"a1B2c3D4e5".repeat(3)}`;
  await step("key-sent", async () => {
    const r = await core.chat("fake-model", `deploy with ${KEY} please`);
    note(`chat -> ${r.status} ${r.body.slice(0, 120)}`);
    await expect(guardCard.locator(".pc-stat-number")).toHaveText("1", { timeout: 20000 });
  });

  await softStep("extension-detail", async () => {
    await mainNav(page).getByRole("link", { name: "Extensions", exact: true }).click();
    await page.locator('[data-package="pluxy/secret-guard"] .ext-row-main').first().click();
    await expect(page.getByRole("heading", { level: 2, name: "Secret guard" })).toBeVisible();
    note(
      `extension detail pieces: ${(await page.locator('[data-part="slot"][data-slot="extension.detail"]').innerText()).replace(/\s+/g, " ")}`,
    );
  });
  await softStep("extension-detail-testpieces", async () => {
    await page.goto(`${core.base}/panel/#/extensions/test/pieces`);
    await expect(page.getByText("For the extension's author:")).toBeVisible();
  });
  await softStep("usage", async () => {
    await mainNav(page).getByRole("link", { name: "Usage", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Usage" })).toBeVisible();
    await page.waitForTimeout(1200);
    note(
      `usage slots: ${await page.locator('[data-part="slot"]').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.slot + ": " + (e as HTMLElement).innerText.replace(/\s+/g, " ").slice(0, 160)).join(" | "))}`,
    );
  });
  await softStep("account", async () => {
    await mainNav(page).getByRole("link", { name: "Accounts", exact: true }).click();
    await page.locator('[data-part="account-row"] a.al-name').first().click();
    await page.getByRole("link", { name: "All settings", exact: true }).click();
    await expect(page.locator('[data-part="account-page"]')).toBeVisible();
    await page.waitForTimeout(1200);
    note(
      `account url ${page.url()}; slots: ${await page.locator('[data-part="slot"]').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.slot + ": " + (e as HTMLElement).innerText.replace(/\s+/g, " ").slice(0, 160)).join(" | "))}`,
    );
  });
  await softStep("request-detail", async () => {
    await mainNav(page).getByRole("link", { name: "Requests", exact: true }).click();
    await expect(page.locator('[data-part="request-row"]').first()).toBeVisible();
    await page.locator('[data-part="request-row"]').first().click();
    await page.waitForTimeout(1500);
    note(
      `request slots: ${await page.locator('[data-part="slot"]').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.slot + ": " + (e as HTMLElement).innerText.replace(/\s+/g, " ").slice(0, 200)).join(" | "))}`,
    );
  });
  await softStep("tools", async () => {
    await mainNav(page).getByRole("link", { name: "Tools", exact: true }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Tools" })).toBeVisible();
    await page.waitForTimeout(1200);
    note(
      `tools slots: ${await page.locator('[data-part="slot"]').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.slot + ": " + (e as HTMLElement).innerText.replace(/\s+/g, " ").slice(0, 200)).join(" | "))}`,
    );
  });
  await softStep("routing", async () => {
    await mainNav(page).getByRole("link", { name: "Accounts", exact: true }).click();
    await page.getByRole("tab", { name: "Order & fallbacks", exact: true }).click();
    await expect(page.locator('[data-part="route-picture"]')).toBeVisible();
    await page.getByText("More ways", { exact: true }).click();
    await page.waitForTimeout(1200);
    note(
      `routing slots: ${await page.locator('[data-part="slot"]').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.slot + ": " + (e as HTMLElement).innerText.replace(/\s+/g, " ").slice(0, 200)).join(" | "))}`,
    );
  });
  await softStep("back-home", async () => {
    await mainNav(page).getByRole("link", { name: "Overview", exact: true }).click();
    await expect(guardCard).toBeVisible();
  });

  await step("remove-guard-cli", async () => {
    expect(pluxy("ext", "remove", GUARD)).toBe(0);
    await expect(offer).toBeVisible({ timeout: 20000 });
    await expect(guardCard).toHaveCount(0);
    note(`greyed: ${(await offer.innerText()).replace(/\s+/g, " ")}`);
    note(`home slot after removal: ${(await homeSlot.first().innerText()).replace(/\s+/g, " ")}`);
    note(
      `other offers: ${await page.locator('[data-part="slot-suggestion"]').evaluateAll((els) => els.map((e) => (e as HTMLElement).dataset.package + " / " + (e as HTMLElement).innerText.replace(/\s+/g, " ")).join(" || "))}`,
    );
  });

  await step("install-click", async () => {
    await offer.getByRole("button", { name: "Install Secret guard" }).click();
    await expect(guardCard).toHaveAttribute("data-state", "ok", { timeout: 20000 });
    await expect(offer).toHaveCount(0);
    await expect(page.getByRole("dialog")).toHaveCount(0);
    note(`guard after install: ${(await guardCard.innerText()).replace(/\s+/g, " ")}`);
  });
  const installed = (await core.mgmt("GET", "/packages")).body.packages.find(
    (p: { id: string }) => p.id === GUARD,
  );
  note(
    `packages read-back: ${JSON.stringify({ id: installed?.id, enabled: installed?.enabled, state: installed?.state })}`,
  );
  expect(installed?.enabled).toBe(true);
  expect(await page.evaluate(() => (window as unknown as { sameDocument?: boolean }).sameDocument)).toBe(
    true,
  );
  expect(loads).toEqual([]);
  note(
    "remove and Install happened in one document: the window marker survived and the page never loaded again (hash-route changes are not loads)",
  );
  await step("remove-guard-again", async () => {
    expect(pluxy("ext", "remove", GUARD)).toBe(0);
    await expect(offer).toBeVisible({ timeout: 20000 });
  });
  await softStep("settings-general-suggest-on", async () => {
    await mainNav(page).getByRole("link", { name: "Settings", exact: true }).click();
    const modal = page.locator('[data-part="settings"]');
    await modal
      .locator('[data-part="settings-link"]')
      .filter({ hasText: /^General$/ })
      .click();
    await expect(modal.getByRole("switch", { name: "Suggest extensions" })).toBeChecked();
    await page.mouse.move(2, 2);
  });
  await softStep("suggest-off", async () => {
    const modal = page.locator('[data-part="settings"]');
    const sw = modal.getByRole("switch", { name: "Suggest extensions" });
    await expect(sw).toBeChecked();
    await sw.click();
    await expect(sw).not.toBeChecked();
    await page.mouse.move(2, 2);
  });
  await softStep("suggest-off-home", async () => {
    await page
      .locator('[data-part="settings"]')
      .getByRole("button", { name: "Close settings", exact: true })
      .click();
    await expect(offer).toHaveCount(0);
    note(`home slot with suggestions off: ${(await homeSlot.first().innerText()).replace(/\s+/g, " ")}`);
  });
  await softStep("suggest-off-after-reload", async () => {
    await page.reload();
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await page.waitForTimeout(1500);
    await expect(offer).toHaveCount(0);
    note("after reload with Suggest extensions off: no greyed card");
    await page.evaluate(() => {
      (window as unknown as { sameDocument: boolean }).sameDocument = true;
    });
  });
  await softStep("suggest-on", async () => {
    await mainNav(page).getByRole("link", { name: "Settings", exact: true }).click();
    const modal = page.locator('[data-part="settings"]');
    await modal
      .locator('[data-part="settings-link"]')
      .filter({ hasText: /^General$/ })
      .click();
    const sw = modal.getByRole("switch", { name: "Suggest extensions" });
    await expect(sw).not.toBeChecked();
    await sw.click();
    await expect(sw).toBeChecked();
    await modal.getByRole("button", { name: "Close settings", exact: true }).click();
    await expect(offer).toBeVisible();
  });
  await softStep("suggest-on-after-reload", async () => {
    await page.reload();
    await expect(offer).toBeVisible({ timeout: 20000 });
    await page.evaluate(() => {
      (window as unknown as { sameDocument: boolean }).sameDocument = true;
    });
  });

  await softStep("hide-suggestions-button", async () => {
    await page
      .getByRole("button", { name: "Hide suggestions" })
      .or(page.getByRole("link", { name: "Hide suggestions" }))
      .first()
      .click();
    await expect(offer).toHaveCount(0);
    note("Hide suggestions on Overview hid the greyed card");
    await page.reload();
    await expect(page.getByRole("heading", { level: 1, name: "Overview", exact: true })).toBeVisible();
    await page.waitForTimeout(1500);
    await expect(offer).toHaveCount(0);
    note("after reload: still hidden");
    await mainNav(page).getByRole("link", { name: "Settings", exact: true }).click();
    const modal = page.locator('[data-part="settings"]');
    await modal
      .locator('[data-part="settings-link"]')
      .filter({ hasText: /^General$/ })
      .click();
    note(
      `Suggest extensions switch after Hide suggestions: checked=${await modal.getByRole("switch", { name: "Suggest extensions" }).isChecked()}`,
    );
    await page.mouse.move(2, 2);
  });
  const final = (await core.mgmt("GET", "/packages")).body.packages.find(
    (p: { id: string }) => p.id === GUARD,
  );
  note(
    `packages at the end: ${JSON.stringify(final ? { id: final.id, enabled: final.enabled } : "not installed")}`,
  );
}
