import { expect, type Page, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

interface Shown {
  words: string;
  named: boolean;
  overlap: number;
}

const metersOn = (page: Page): Promise<Shown[]> =>
  page.evaluate(() =>
    [...document.querySelectorAll<HTMLElement>('[data-part="meter"]')]
      .filter((m) => m.getBoundingClientRect().width > 0)
      .map((m) => {
        const box = m.getBoundingClientRect();
        const seen = (el: Element | null) => !!el && el.getBoundingClientRect().width > 0;
        const right = m.querySelector(".b-meter-value")?.getBoundingClientRect().right ?? 0;
        const left = m.querySelector(".b-meter-reset")?.getBoundingClientRect().left ?? box.right;
        const heading = [...(m.closest(".al-section")?.querySelectorAll(".al-head-window") ?? [])].some(
          (h) => {
            const head = h.getBoundingClientRect();
            return head.width > 0 && head.left < box.right && head.right > box.left;
          },
        );
        return {
          words: [...m.querySelectorAll(".b-meter-value, .b-meter-reset")]
            .map((el) => el.textContent)
            .join(" "),
          named: heading !== seen(m.querySelector(".b-meter-label")),
          overlap: Math.max(0, right - left),
        };
      }),
  );

async function expectClear(page: Page, where: string) {
  await expect(page.locator('[data-part="meter"]').first()).toBeVisible();
  for (const m of await metersOn(page)) {
    const at = `${where}: "${m.words}"`;
    expect.soft(m.words, at).toMatch(/\b\d+% left\b.*\bresets \S/);
    expect.soft(m.named, `${at} names its limit once`).toBe(true);
    expect.soft(m.overlap, `${at} has its words apart`).toBe(0);
  }
}

test("every meter says what is left, of which limit, and when it resets", async ({ page }) => {
  await core.mgmt("PATCH", "/accounts/work-max", {
    settings: { ...(await settingsOf("work-max")), five_hour_percent: 0, weekly_percent: 81 },
  });
  await core.mgmt("GET", "/accounts/work-max/quota");
  await openPanel(page, core, "/panel/#/home");
  await signIn(page, core);
  for (const width of [1440, 1000, 390, 320]) {
    await page.setViewportSize({ width, height: 900 });
    for (const hash of ["home", "accounts", "accounts/work-max", "accounts/ag-pro", "settings/routing"]) {
      await page.goto(`${core.base}/panel/#/${hash}`);
      await expectClear(page, `${hash} at ${width}`);
    }
  }
});

async function settingsOf(id: string): Promise<Record<string, unknown>> {
  const reply = await core.mgmt<{ account: { settings: Record<string, unknown> } }>("GET", `/accounts/${id}`);
  return reply.body.account.settings;
}

test("only an account that is out has an empty bar on Home", async ({ page }) => {
  await page.route("**/v0/management/accounts", async (route) => {
    const reply = await route.fetch();
    const body: { accounts: { id: string }[] } = await reply.json();
    const until = new Date(Date.now() + 600_000).toISOString();
    const accounts = body.accounts.map((a) =>
      a.id === "home-max"
        ? {
            ...a,
            health: { state: "cooling", until },
            cooldowns: [{ scope: "account", kind: "rate_limit", until }],
          }
        : a,
    );
    await route.fulfill({ response: reply, json: { ...body, accounts } });
  });
  await openPanel(page, core, "/panel/#/home");
  await signIn(page, core);
  const track = (name: string) =>
    page
      .locator('[data-part="home-account"]')
      .filter({ hasText: name })
      .locator(".hq-word")
      .evaluate((el) => getComputedStyle(el, "::before").content);
  await expect.poll(() => track("Side project")).toBe('""');
  await expect.poll(() => track("Home")).toBe("none");
});
