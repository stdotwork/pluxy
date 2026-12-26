import { type Journey, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await step("none-found", async () => {
    await signIn(j);
    await page.goto(`${core.base}/panel/#/tools`);
    await expect(page.getByText("No coding tools found.")).toBeVisible({ timeout: 20000 });
    await page.locator('[data-part="tools-more"] > details > summary').click();
    await expect(page.getByRole("link", { name: /Another tool/ })).toBeVisible();
  });
  const s = await core.mgmt("GET", "/setup");
  j.note(
    `installed: ${
      s.body.found.clients
        .filter((c: { installed: boolean }) => c.installed)
        .map((c: { id: string }) => c.id)
        .join(",") || "none"
    }`,
  );
}
