import { finishSetupLater, type Journey, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core, note } = j;
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);

  const api = await core.mgmt("GET", "/settings");
  note(
    `GET /settings: routing.max_wait_ms=${api.body?.routing?.max_wait_ms} routing.quota_refresh_ms=${api.body?.routing?.quota_refresh_ms} routing.explain=${api.body?.routing?.explain} usage.max_events=${api.body?.usage?.max_events}`,
  );

  await step("rules", async () => {
    await page.goto(`${core.base}/panel/#/routing-rules`);
    const wait = page.getByRole("spinbutton", { name: "Longest wait for a free account (seconds)" });
    await expect(wait).toHaveValue("45");
    await expect(
      page.getByRole("spinbutton", { name: "Read each account's limits again after (minutes)" }),
    ).toHaveValue("10");
    await expect(
      page.getByRole("switch", { name: "Say in replies how pluxy routed them" }),
    ).not.toBeChecked();
  });

  await step("logs-and-history", async () => {
    await page.goto(`${core.base}/panel/#/settings/logging`);
    await page.getByRole("region", { name: "History", exact: true }).locator("summary").click();
    await expect(page.getByRole("spinbutton", { name: "Recent requests kept in memory" })).toHaveValue("500");
  });
}
