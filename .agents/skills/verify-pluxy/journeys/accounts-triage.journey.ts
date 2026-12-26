import { type Journey, openDestination, signIn } from "./lib.ts";

type Account = { id: string; state?: string; disabled?: boolean; health?: { state?: string } };

export default async function (j: Journey) {
  const { page, expect, step, core, note } = j;
  const rows = page.locator('[data-part="account-row"]');
  const facts = page.locator('[data-part="account-facts"]');
  await step("sign-in", () => signIn(j));
  await step("accounts-all", async () => {
    await openDestination(j, "Accounts");
    await expect(rows.first()).toBeVisible();
    note(`facts: ${(await facts.innerText()).replace(/\s+/g, " ")}`);
    note(`rows: ${await rows.count()}`);
  });
  const needs = facts.locator('[data-part="account-fact"][data-show="needs"]');
  await step("needs-only", async () => {
    await expect(needs).toHaveAttribute("aria-pressed", "false");
    await needs.click();
    await expect(needs).toHaveAttribute("aria-pressed", "true");
    await expect(page).toHaveURL(/#\/accounts\?show=needs$/);
    const groups = await rows.evaluateAll((els) => els.map((e) => e.getAttribute("data-group")));
    note(`needs-only rows: ${groups.length}, groups ${[...new Set(groups)].join(",")}`);
    expect(new Set(groups)).toEqual(new Set(["needs"]));
    const words = await rows.evaluateAll((els) => els.map((e) => e.getAttribute("data-status")));
    note(`needs-only statuses: ${words.join(",")}`);
    const n = Number((await needs.innerText()).match(/\d+/)?.[0]);
    expect(groups.length).toBe(n);
  });
  await step("show-all-again", async () => {
    await needs.click();
    await expect(page).toHaveURL(/#\/accounts$/);
    note(`rows after second click: ${await rows.count()}`);
  });
  await step("sort-needs-first", async () => {
    await page.getByRole("combobox", { name: "Sort", exact: true }).click();
    await page.getByRole("option", { name: "Needs you first" }).click();
    await expect(page).toHaveURL(/#\/accounts\?sort=needs$/);
    const heads = await page.locator("h2.accounts-section-name").allInnerTexts();
    note(`sections, needs first: ${heads.join(" | ")}`);
  });
  await step("sort-name", async () => {
    await page.getByRole("combobox", { name: "Sort", exact: true }).click();
    await page.getByRole("option", { name: "Name", exact: true }).click();
    await expect(page).toHaveURL(/#\/accounts\?sort=name$/);
  });
  let picked: string[] = [];
  await step("select", async () => {
    const ids = await page
      .locator('[data-part="account-row"] a.al-name')
      .evaluateAll((els) =>
        els.map((e) => decodeURIComponent((e.getAttribute("href") ?? "").split("pick=").pop() ?? "")),
      );
    picked = ids.slice(0, 2);
    expect(picked).toHaveLength(2);
    await page.getByRole("button", { name: "Select", exact: true }).click();
    const boxes = page.locator('[data-part="account-row"] input[data-part="select"]');
    note(
      `row boxes: ${await boxes.count()} of ${await page.locator('[data-part="account-row"]').count()} rows`,
    );
    await boxes.nth(0).check();
    await boxes.nth(1).check();
    const bar = page.getByRole("toolbar", { name: "Actions for the selected accounts" });
    await expect(bar).toContainText("2 selected");
  });
  await step("turn-off", async () => {
    const before = (await core.mgmt("GET", "/accounts")).body.accounts as Account[];
    note(
      `already off: ${before
        .filter((a) => a.disabled)
        .map((a) => a.id)
        .join(",")}`,
    );
    const bar = page.getByRole("toolbar", { name: "Actions for the selected accounts" });
    await bar.getByRole("button", { name: "Turn off", exact: true }).click();
    await expect
      .poll(async () => {
        const list = (await core.mgmt("GET", "/accounts")).body.accounts as Account[];
        return picked.every((id) => list.find((a) => a.id === id)?.disabled === true);
      })
      .toBe(true);
    note(`turned off: ${picked.join(",")} (read back with GET /accounts)`);
  });
  await step("home-more-link", async () => {
    await openDestination(j, "Overview");
    const more = page.locator('[data-part="needs-band"] a.home-more');
    if ((await more.count()) === 0) {
      note("Overview lists 3 or fewer accounts that need you: no more-link on this core");
      return;
    }
    await more.click();
    await expect(page).toHaveURL(/#\/accounts\?show=needs$/);
    note(`Overview more-link landed on ${page.url().split("#")[1]} with ${await rows.count()} rows`);
  });
}
