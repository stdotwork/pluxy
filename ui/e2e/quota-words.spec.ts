import { expect, type Locator, test } from "@playwright/test";
import { openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

interface Shown {
  words: string;
  named: boolean;
  overlap: number;
  cut: string[];
  lines: number;
}

const HOUR = 3_600_000;
const PHONE = [320, 390];
const TABLET = [644, 680, 716, 768, 788, 824, 884, 920, 924, 992];
const DESKTOP = [1024, 1280, 1440];

const PLACES = [
  { hash: "home", list: '[data-part="home-quota"]', shows: "Studio" },
  { hash: "accounts", list: ".accounts-page.al-list", shows: "Studio" },
  { hash: "accounts/work-max", list: '.account-page [data-part="limits"]', shows: "Weekly limit" },
  { hash: "accounts/ag-pro", list: '.account-page [data-part="limits"]', shows: "Claude and GPT models" },
  { hash: "routing?model=claude-demo-sonnet", list: '[data-part="route-picture"]', shows: "Side project" },
  { hash: "routing?model=gpt-demo-large", list: '[data-part="route-picture"]', shows: "Main" },
  { hash: "routing?model=antigravity-demo-gemini", list: '[data-part="route-picture"]', shows: "Studio" },
  { hash: "routing?model=antigravity-demo-claude", list: '[data-part="route-picture"]', shows: "Studio" },
];

const MEASURED = ["work-max", "home-max", "codex-pro", "ag-ultra"];

const metersOn = (list: Locator): Promise<Shown[]> =>
  list.locator('[data-part="meter"]').evaluateAll((found) =>
    found
      .filter((m) => m.getBoundingClientRect().width > 0)
      .map((m) => {
        const box = m.getBoundingClientRect();
        const seen = (el: Element | null) => !!el && el.getBoundingClientRect().width > 0;
        const value = m.querySelector(".b-meter-value")?.getBoundingClientRect();
        const reset = m.querySelector(".b-meter-reset")?.getBoundingClientRect();
        if (!value?.width || !reset?.width) throw new Error(`Missing visible quota text: ${m.textContent}`);
        const heading = [...(m.closest(".al-section")?.querySelectorAll(".al-head-window") ?? [])].some(
          (h) => {
            const head = h.getBoundingClientRect();
            return head.width > 0 && head.left < box.right && head.right > box.left;
          },
        );
        const cut = [...m.querySelectorAll(".b-meter-label, .b-meter-value, .b-meter-reset")]
          .filter((el) => el.getClientRects().length > 0)
          .flatMap((el) => {
            const range = document.createRange();
            range.selectNodeContents(el);
            const text = [...range.getClientRects()].filter((r) => r.width > 0);
            const clips: string[] = [];
            for (let box: Element | null = el; box; box = box.parentElement) {
              const look = getComputedStyle(box);
              if (box !== m && (look.display === "inline" || look.overflowX === "visible")) continue;
              const edge = box.getBoundingClientRect();
              if (text.some((r) => r.left < edge.left - 0.5 || r.right > edge.right + 0.5))
                clips.push(`"${el.textContent}" by .${box.className}`);
            }
            return clips;
          });
        const tops = [...m.querySelectorAll(".b-meter-value, .b-meter-reset")].map((el) =>
          Math.round(el.getBoundingClientRect().top),
        );
        return {
          cut,
          lines: new Set(tops).size,
          words: [...m.querySelectorAll(".b-meter-value, .b-meter-reset")]
            .map((el) => el.textContent)
            .join(" "),
          named: heading !== seen(m.querySelector(".b-meter-label")),
          overlap: Math.max(0, Math.min(value.right, reset.right) - Math.max(value.left, reset.left)),
        };
      }),
  );

async function expectClear(list: Locator, where: string) {
  const shown = await metersOn(list);
  expect(shown.length, where).toBeGreaterThan(1);
  for (const m of shown) {
    const at = `${where}: "${m.words}"`;
    expect.soft(m.words, at).toMatch(/\b\d+% left\b.*\bresets \S/);
    expect.soft(m.named, `${at} names its limit once`).toBe(true);
    expect.soft(m.overlap, `${at} has its words apart`).toBe(0);
    expect.soft(m.cut, `${at} is whole`).toEqual([]);
    expect.soft(m.lines, `${at} keeps its words on one line`).toBe(1);
  }
}

const lateEvening = () => {
  const reset = new Date(Date.now() + 2 * HOUR).getUTCHours();
  const ahead = ((22 - reset + 36) % 24) - 12;
  return ahead === 0 ? "UTC" : `Etc/GMT${ahead > 0 ? "-" : "+"}${Math.abs(ahead)}`;
};

test.describe("at every size", () => {
  test.use({ timezoneId: lateEvening(), locale: "en-US" });

  for (const theme of ["pluxy/default", "pluxy/terminal"]) {
    test(`every meter says in full what is left, of which limit, and when it resets, in ${theme}`, async ({
      page,
    }) => {
      await core.mgmt("PUT", "/theme", { id: theme });
      await core.mgmt("PATCH", "/accounts/work-max", {
        settings: { ...(await settingsOf("work-max")), five_hour_percent: 0, weekly_percent: 0 },
      });
      await core.mgmt("GET", "/accounts/work-max/quota");
      await page.route("**/v0/management/accounts", async (route) => {
        const reply = await route.fetch();
        const body: { accounts: { id: string }[] } = await reply.json();
        const { pathname, hash } = new URL(page.url());
        const few = pathname.startsWith("/panel") && hash === "#/home";
        const accounts = few ? body.accounts.filter((a) => MEASURED.includes(a.id)) : body.accounts;
        await route.fulfill({ response: reply, json: { ...body, accounts } });
      });
      await openPanel(page, core, "/panel/#/home");
      await signIn(page, core);
      for (const { hash, list, shows } of PLACES) {
        await page.goto("about:blank");
        await page.goto(`${core.base}/panel/#/${hash}`);
        const place = page.locator(list);
        await expect(place).toContainText(shows);
        await expect(place.locator('[data-part="meter"]').nth(1)).toBeVisible();
        await expect(place.locator('[data-part="meter"]', { hasText: "Not read" })).toHaveCount(0);
        for (const width of [...PHONE, ...TABLET, ...DESKTOP]) {
          await page.setViewportSize({ width, height: 900 });
          await expectClear(place, `${hash} at ${width}`);
        }
      }
    });
  }
});

async function settingsOf(id: string): Promise<Record<string, unknown>> {
  const reply = await core.mgmt<{ account: { settings: Record<string, unknown> } }>("GET", `/accounts/${id}`);
  return reply.body.account.settings;
}

test("an account that is out says when it is back on Overview, and the others what is left", async ({
  page,
}) => {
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
  const tile = (name: string) =>
    page.locator('[data-part="home-account"]').filter({ has: page.locator(`[title="${name}"]`) });
  await expect(tile("Home")).toContainText(/back \S/);
  await expect(tile("Home").getByRole("meter")).toHaveCount(0);
  await expect(tile("Main")).toContainText(/\d+% *\S/);
});
