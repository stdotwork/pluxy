import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

test("the Extensions list follows a package being removed, installed, turned off and removed, without a reload", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Extensions");
  const installed = page.getByRole("region", { name: "Installed", exact: true });
  const offers = page.getByRole("region", { name: "Available to install", exact: true });
  const row = installed.getByRole("button", { name: /test\/beta/ });
  await expect(row).toContainText("Turned off");
  await page.evaluate(() => {
    (window as unknown as { sameDocument: boolean }).sameDocument = true;
  });
  const reloads: string[] = [];
  page.on("framenavigated", (frame) => {
    if (frame === page.mainFrame()) reloads.push(frame.url());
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
  await expect(row).toHaveCount(0);
  await expect(offers.getByRole("button", { name: "Install test/beta" })).toBeVisible();

  const install = await core.mgmt("POST", "/packages", { id: "test/beta", registry, enable: true });
  expect(install.status).toBe(200);
  await expect(row).toContainText("Running");
  await expect(offers.getByRole("button", { name: "Install test/beta" })).toHaveCount(0);

  expect((await core.mgmt("POST", "/packages/test/beta/disable")).status).toBe(200);
  await expect(row).toContainText("Turned off");

  expect((await core.mgmt("DELETE", "/packages/test/beta")).status).toBe(204);
  await expect(row).toHaveCount(0);

  expect(await page.evaluate(() => (window as unknown as { sameDocument?: boolean }).sameDocument)).toBe(
    true,
  );
  expect(reloads).toEqual([]);
});
