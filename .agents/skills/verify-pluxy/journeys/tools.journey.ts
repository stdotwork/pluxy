import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await setHeight(page, 900);
  const row = (name: string) => page.locator('[data-part="tool-row"]').filter({ hasText: name });
  const clientState = async (id: string) => {
    const s = await core.mgmt("GET", "/setup");
    const c = s.body.found.clients.find((x: { id: string }) => x.id === id);
    return `${c?.state} by_pluxy=${c?.connected_by_pluxy === true}`;
  };

  await step("list", async () => {
    await signIn(j);
    await page.goto(`${core.base}/panel/#/tools`);
    await expect(row("Claude Code")).toBeVisible({ timeout: 20000 });
    await expect(row("Codex")).toBeVisible();
    await expect(row("Claude Code").getByRole("button", { name: "Connect" })).toBeVisible();
    await page.locator('[data-part="tools-more"] > details > summary').click();
    await expect(page.getByRole("link", { name: /Another tool/ })).toBeVisible();
  });
  j.note(`before: claude-code ${await clientState("claude-code")}`);

  await step("connected-from-row", async () => {
    await row("Claude Code").getByRole("button", { name: "Connect" }).click();
    await expect(page.getByText(/Connected\. Start Claude Code again/)).toBeVisible();
    await expect(row("Claude Code").getByRole("button", { name: "Disconnect" })).toBeVisible();
  });
  j.note(`after connect: claude-code ${await clientState("claude-code")}`);

  await step("tool-page", async () => {
    await row("Claude Code").getByRole("link", { name: "Claude Code", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Claude Code", level: 2 })).toBeVisible();
    await expect(page.getByRole("heading", { name: "What pluxy changed" })).toBeVisible();
  });

  await step("tested", async () => {
    await page.getByRole("button", { name: "Send a test request" }).click();
    await expect(page.getByText("Test request answered")).toBeVisible({ timeout: 30000 });
  });
  const events = await core.mgmt("GET", "/usage/events?limit=3");
  j.note(`usage after test: ${JSON.stringify(events.body).slice(0, 400)}`);

  await step("disconnected", async () => {
    await page.getByRole("button", { name: "Disconnect" }).click();
    await expect(page.getByText(/Disconnected\./)).toBeVisible();
  });
  j.note(`after disconnect: claude-code ${await clientState("claude-code")}`);

  await step("not-found-tool", async () => {
    await page.goto(`${core.base}/panel/#/tools/opencode`);
    await expect(page.getByRole("heading", { name: "OpenCode", level: 2 })).toBeVisible();
    await expect(page.getByText("Set it up by hand instead")).toBeVisible();
  });

  await step("another-tool", async () => {
    await page.goto(`${core.base}/panel/#/tools/other`);
    await expect(page.getByRole("heading", { name: "Another tool", level: 1 })).toBeVisible();
    const setup = await core.mgmt("GET", "/setup");
    if (setup.body.found.core.reachable_from_network) {
      await expect(page.getByRole("link", { name: "Access", exact: true })).toHaveAttribute(
        "href",
        "#/settings/access",
      );
    } else {
      await expect(page.getByText("Only programs on this computer can reach it.")).toBeVisible();
    }
    await page.getByRole("button", { name: "Make a key" }).click();
    await expect(page.getByText(/OPENAI_API_KEY=/)).toBeVisible();
  });
  const keys = await core.mgmt("GET", "/client-keys");
  j.note(
    `keys: ${keys.body.keys.map((k: { label?: string; masked: string }) => k.label ?? k.masked).join(", ")}`,
  );
}
