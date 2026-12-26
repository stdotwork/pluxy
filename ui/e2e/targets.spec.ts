import { expect, type Page, test } from "@playwright/test";
import {
  accountPanel,
  accountRow,
  callsInFlight,
  goTo,
  openPanel,
  pageTitle,
  settled,
  signIn,
  useCore,
} from "./support";

const core = useCore();
const MIN = 24;

test.beforeAll(async () => {
  for (const id of ["target-a", "target-b"]) {
    const r = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
      id,
      extension: "test/alpha",
      method: "api_key",
      input: { api_key: "ak-targets-test", label: id },
    });
    expect(r.status).toBe(202);
    await expect
      .poll(
        async () =>
          (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${r.body.login.id}`)).body.login
            .state,
      )
      .toBe("done");
  }
  expect((await core.mgmt("PATCH", "/settings", { logs: { to_file: true } })).status).toBe(200);
  for (const model of ["fake-model", "server-error"]) {
    const r = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
      body: JSON.stringify({ model, messages: [{ role: "user", content: "hi" }] }),
    });
    await r.arrayBuffer();
  }
});

async function measure(page: Page): Promise<{ controls: number; small: string[] }> {
  return page.evaluate((min) => {
    const found: string[] = [];
    let controls = 0;
    const selector = 'a[href], button, input:not([type="hidden"]), select, textarea, [role="tab"], summary';
    for (const el of document.querySelectorAll<HTMLElement>(selector)) {
      if (el.closest(".skip-link, [inert]") || (el as HTMLButtonElement).disabled) continue;
      const style = getComputedStyle(el);
      if (style.visibility === "hidden" || style.display === "none") continue;
      if (el.tagName !== "SUMMARY" && el.closest("details:not([open])")) continue;
      let rect = el.getBoundingClientRect();
      if (rect.width === 0 || rect.height === 0) continue;
      if (
        el.tagName === "A" &&
        [...(el.parentElement?.childNodes ?? [])].some(
          (n) => n.nodeType === Node.TEXT_NODE && (n.textContent ?? "").trim() !== "",
        )
      )
        continue;
      controls++;
      el.scrollIntoView({ block: "center", inline: "center" });
      rect = el.getBoundingClientRect();
      const owns = (x: number, y: number) => {
        const hit = document.elementFromPoint(x, y);
        if (!hit) return false;
        if (el === hit || el.contains(hit)) return true;
        return [...((el as HTMLInputElement).labels ?? [])].some((l) => l === hit || l.contains(hit));
      };
      const cx = rect.left + rect.width / 2;
      const cy = rect.top + rect.height / 2;
      const reach = (dx: number, dy: number) => {
        let n = 0;
        while (n < 60 && owns(cx + dx * (n + 1), cy + dy * (n + 1))) n++;
        return n;
      };
      const width = reach(-1, 0) + reach(1, 0) + 1;
      const height = reach(0, -1) + reach(0, 1) + 1;
      if (width < min || height < min) {
        const name = el.getAttribute("aria-label") ?? el.textContent?.trim().slice(0, 30) ?? "";
        const cls = typeof el.className === "string" ? el.className.split(" ")[0] : "";
        found.push(
          `${el.tagName.toLowerCase()}${el.getAttribute("type") ? `[${el.getAttribute("type")}]` : ""}.${cls} "${name}" ${width}x${height}`,
        );
      }
    }
    return { controls, small: [...new Set(found)] };
  }, MIN);
}

async function expectLargeEnough(page: Page) {
  const { controls, small } = await measure(page);
  expect(small).toEqual([]);
  expect(controls).toBeGreaterThan(0);
}

const PAGES = [
  "Overview",
  "Accounts",
  "Add an account",
  "Order & fallbacks",
  "Logs",
  "Requests",
  "Usage",
  "Setup",
  "Config",
  "System",
  "Extensions",
  "Appearance",
];

for (const name of PAGES) {
  test(`the controls on ${name} are at least ${MIN}x${MIN} to hit`, async ({ page }) => {
    const inFlight = callsInFlight(page);
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, name);
    await expect(pageTitle(page)).toBeVisible();
    await settled(inFlight);
    if (name === "Accounts") {
      await expect(accountRow(page, "target-a")).toBeVisible();
      await expectLargeEnough(page);
      await accountRow(page, "target-a").locator("a.al-name").click();
      await expect(accountPanel(page)).toBeVisible();
      await expectLargeEnough(page);
      await accountPanel(page).getByRole("link", { name: "All settings", exact: true }).click();
      await page.locator('[data-part="account-more"] summary').click();
      await expect(page.getByRole("button", { name: "Send a test request", exact: true })).toBeVisible();
    }
    await expectLargeEnough(page);
    const tabs = page.getByRole("main").getByRole("tab");
    for (let i = 1; i < (await tabs.count()); i++) {
      await tabs.nth(i).click();
      await expect(tabs.nth(i)).toHaveAttribute("aria-selected", "true");
      await settled(inFlight);
      await expectLargeEnough(page);
    }
  });
}
