import { expect, type Locator, type Page, test } from "@playwright/test";
import { accountPanel, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

test.beforeAll(async () => {
  const r = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
    id: "controls-a",
    extension: "test/alpha",
    method: "api_key",
    input: { api_key: "ak-controls-test", label: "controls-a" },
  });
  expect(r.status).toBe(202);
  await expect
    .poll(
      async () =>
        (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${r.body.login.id}`)).body.login.state,
    )
    .toBe("done");
});

async function openAccounts(page: Page) {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(page.getByRole("link", { name: "controls-a", exact: true })).toBeVisible();
}

function heights(scope: Locator) {
  return scope.evaluate((root) =>
    [
      ...root.querySelectorAll<HTMLElement>(
        '.btn:not([data-size]), .b-button[data-size="small"], .b-button[data-variant="primary"], .b-select[data-size="small"], input[type="search"], input[type="text"], select',
      ),
    ]
      .filter((el) => el.getBoundingClientRect().height > 0)
      .map((el) => ({
        header: !!el.closest('[data-part="header-actions"], [data-part="page-refresh"]'),
        primary: el.dataset.variant === "primary",
        timedQuota: !!el.querySelector("time.al-read"),
        height: Math.round(el.getBoundingClientRect().height),
      })),
  );
}

for (const [theme, control, main] of [
  ["", 32, 32],
  ["pluxy/terminal", 24, 28],
] as const) {
  test(`account controls, header actions and quota checks use their theme heights: ${theme || "pluxy/default"}`, async ({
    page,
  }) => {
    await core.mgmt("PUT", "/theme", { id: theme });
    await openAccounts(page);
    const list = await heights(page.locator("body"));
    await page.getByRole("link", { name: "controls-a", exact: true }).click();
    const settings = accountPanel(page).getByRole("link", { name: "All settings", exact: true });
    await expect(settings).toBeVisible();
    const beside = await heights(accountPanel(page));
    expect(beside.length).toBeGreaterThan(2);
    await settings.click();
    await page.locator('[data-part="account-more"] summary').click();
    await expect(page.getByRole("button", { name: "Send a test request", exact: true })).toBeVisible();
    const all = [...list, ...beside, ...(await heights(page.locator("body")))];
    const ordinary = all.filter((c) => !c.header && !c.timedQuota);
    const header = all.filter((c) => c.header);
    const quota = all.filter((c) => c.timedQuota);
    expect(ordinary.length).toBeGreaterThan(5);
    expect(new Set(ordinary.map((c) => c.height))).toEqual(new Set([control]));
    expect(header.filter((c) => c.primary)).toHaveLength(1);
    expect(new Set(header.map((c) => c.height))).toEqual(new Set([main]));
    expect(new Set(quota.map((c) => c.height))).toEqual(new Set([44]));
  });
}

test("a table wider than its pane fades out on the side with more columns", async ({ page }) => {
  await page.setViewportSize({ width: 380, height: 480 });
  expect((await core.mgmt("PATCH", "/settings", { logs: { to_file: true } })).status).toBe(200);
  const failed = await fetch(`${core.base}/v1/chat/completions`, {
    method: "POST",
    headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
    body: JSON.stringify({ model: "server-error", messages: [{ role: "user", content: "hi" }] }),
  });
  await failed.arrayBuffer();
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/logs`);
  await page.getByRole("tab", { name: "Request logs", exact: true }).click();
  const frame = page.locator('[data-part="list-frame"]').first();
  const cue = (side: "::before" | "::after") =>
    frame.evaluate((el, s) => getComputedStyle(el, s).opacity, side);
  await expect(frame).toHaveAttribute("data-more", "end");
  await expect.poll(() => cue("::after")).toBe("1");
  expect(await cue("::before")).toBe("0");
  await frame.locator(".table-wrap").evaluate((w) => w.scrollTo({ left: w.scrollWidth }));
  await expect(frame).toHaveAttribute("data-more", "start");
  await expect.poll(() => cue("::before")).toBe("1");
  expect(await cue("::after")).toBe("0");
  const heading = frame.locator("thead th").first();
  expect(await heading.evaluate((th) => getComputedStyle(th).textTransform)).toBe("none");
  expect(await heading.evaluate((th) => getComputedStyle(th).letterSpacing)).toBe("normal");
});
