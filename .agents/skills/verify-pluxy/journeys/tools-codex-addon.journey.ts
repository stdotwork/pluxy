import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await setHeight(page, 900);
  const row = (name: string) => page.locator('[data-part="tool-row"]').filter({ hasText: name });
  const codex = async () => {
    const s = await core.mgmt("GET", "/setup");
    const c = s.body.found.clients.find((x: { id: string }) => x.id === "codex");
    return `${c?.state} by_pluxy=${c?.connected_by_pluxy === true}`;
  };
  const addOn = async () => {
    const p = await core.mgmt("GET", "/packages");
    const c = p.body.packages.find((x: { id: string }) => x.id === "pluxy/codex-setup");
    return c ? `${c.id} ${c.version} tier=${c.tier} enabled=${c.enabled}` : "not installed";
  };

  j.note(`before: codex ${await codex()}; add-on ${await addOn()}`);
  await step("list", async () => {
    await signIn(j);
    await page.goto(`${core.base}/panel/#/tools`);
    await expect(row("Codex")).toBeVisible({ timeout: 20000 });
    await expect(row("Codex").getByRole("button", { name: "Connect" })).toBeVisible();
  });

  await step("connected-from-row", async () => {
    await row("Codex").getByRole("button", { name: "Connect" }).click();
    await expect(page.getByText(/Connected\. Start Codex/)).toBeVisible({ timeout: 30000 });
    await expect(row("Codex").getByRole("button", { name: "Disconnect" })).toBeVisible();
  });
  j.note(`after connect: codex ${await codex()}; add-on ${await addOn()}`);

  await step("tool-page", async () => {
    await row("Codex").getByRole("link", { name: /Codex/ }).click();
    await expect(page.getByRole("heading", { name: /Codex/, level: 2 })).toBeVisible();
    await expect(page.getByRole("heading", { name: "What pluxy changed" })).toBeVisible();
  });

  await step("tested", async () => {
    await page.getByRole("button", { name: "Send a test request" }).click();
    await expect(page.getByText("Test request answered")).toBeVisible({ timeout: 30000 });
  });

  await step("disconnected", async () => {
    await page.getByRole("button", { name: "Disconnect" }).click();
    await expect(page.getByText(/Disconnected\./)).toBeVisible();
  });
  j.note(`after disconnect: codex ${await codex()}`);
}
