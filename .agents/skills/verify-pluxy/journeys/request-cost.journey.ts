import { type Journey, openDestination, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step, core } = j;
  const priced = core.cli(
    "settings",
    "set",
    'models.prices={"priced-a":{"input":2,"output":8},"priced-b":{"input":2,"output":8}}',
  );
  expect(priced.exit, priced.out).toBe(0);
  await core.addFakeAccount(
    "cost-check",
    { report_usage: true },
    { models: ["priced-a", "priced-b", "unpriced"] },
  );
  for (const [model, stream] of [
    ["priced-a", true],
    ["priced-b", false],
    ["unpriced", false],
  ] as const) {
    expect((await core.chat(model, "hi", stream)).status).toBe(200);
  }
  const ev = await core.mgmt("GET", "/usage/events");
  const rows: any[] = ev.body.events.filter((e: any) => e.id);
  const withCost = rows.filter((e) => e.cost_usd !== undefined);
  const streamed = withCost.find((e) => e.stream);
  const plain = withCost.find((e) => !e.stream);
  const unpriced = rows.find((e) => e.cost_missing === "no_price");
  j.note(`priced stream ${streamed?.id} plain ${plain?.id} unpriced ${unpriced?.id}`);
  await step("sign-in", () => signIn(j));
  await step("requests", async () => {
    await openDestination(j, "Requests");
  });
  for (const [label, e] of [
    ["streamed", streamed],
    ["plain", plain],
    ["unpriced", unpriced],
  ] as const) {
    await step(`detail-${label}`, async () => {
      const row = page.locator(`[data-trace="${e.id}"] [data-part="request-row"]`);
      await expect(row).toBeVisible();
      await row.click();
      const detail = page.locator('[data-part="detail"]');
      await expect(detail).toBeVisible();
      j.note(`${label} detail text: ${(await detail.innerText()).replace(/\s+/g, " ")}`);
      await expect(detail.getByText(label === "unpriced" ? "Cost" : "Estimated cost", { exact: true })).toBeVisible();
      if (label !== "unpriced") await expect(detail.getByText(/^first\stoken /)).toBeVisible();
      else await expect(detail.getByText("price unknown", { exact: true })).toBeVisible();
    });
  }
}
