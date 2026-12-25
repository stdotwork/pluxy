import { expect, test } from "@playwright/test";
import { extensionRow, extensionState, goTo, openPanel, packageById, signIn, useCore } from "./support";

const core = useCore();

test("the Extensions list follows a package being removed, installed, turned off and removed, without a reload", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Extensions");
  const installedTab = page.getByRole("tab", { name: /^Installed/ });
  const addTab = page.getByRole("tab", { name: /^Not installed/ });
  const count = async (tab: typeof installedTab) =>
    Number(((await tab.textContent()) ?? "").replace(/\D/g, ""));
  const row = extensionRow(page, "test/beta");
  await expect(extensionState(row)).toHaveText("Turned off");
  const title = (await packageById<{ id: string; title?: string }>(core, "test/beta"))?.title ?? "Beta";
  const installed = await count(installedTab);
  const offered = await count(addTab);
  await page.evaluate(() => {
    (window as unknown as { sameDocument: boolean }).sameDocument = true;
  });
  const reloads: string[] = [];
  page.on("load", (loaded) => {
    reloads.push(loaded.url());
  });

  const registries = await core.mgmt<{ registries: { name: string; packages?: { id: string }[] }[] }>(
    "GET",
    "/registries",
  );
  const registry = registries.body.registries.find((r) =>
    r.packages?.some((p) => p.id === "test/beta"),
  )?.name;
  expect(registry).toBeDefined();

  expect((await core.mgmt("DELETE", "/packages/test/beta")).status).toBe(204);
  await expect(row).toHaveAttribute("data-state", "available");
  await expect.poll(() => count(installedTab)).toBe(installed - 1);
  await expect.poll(() => count(addTab)).toBe(offered + 1);
  await addTab.click();
  await expect(page.getByRole("button", { name: `Install ${title}`, exact: true })).toBeVisible();

  const install = await core.mgmt("POST", "/packages", { id: "test/beta", registry, enable: true });
  expect(install.status).toBe(200);
  await expect(page.getByRole("button", { name: `Install ${title}`, exact: true })).toHaveCount(0);
  await expect.poll(() => count(installedTab)).toBe(installed);
  await installedTab.click();
  await expect(extensionState(row)).toHaveText(/^(On|Running)$/);

  expect((await core.mgmt("POST", "/packages/test/beta/disable")).status).toBe(200);
  await expect(extensionState(row)).toHaveText("Turned off");

  expect((await core.mgmt("DELETE", "/packages/test/beta")).status).toBe(204);
  await expect(row).toHaveCount(0);
  expect(await packageById(core, "test/beta")).toBeUndefined();

  expect(await page.evaluate(() => (window as unknown as { sameDocument?: boolean }).sameDocument)).toBe(
    true,
  );
  expect(reloads).toEqual([]);
});
