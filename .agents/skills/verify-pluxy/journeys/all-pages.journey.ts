import type { Locator, Page } from "@playwright/test";
import { type Journey, mainNav, setHeight, signIn } from "./lib.ts";

const BROKEN =
  /something went wrong|unexpected error|application error|uncaught|typeerror|referenceerror|is not a function|cannot read prop|undefined is not|render(ing)? (error|failed)/i;
const SETTLE_MS = 900;

interface Result {
  n: number;
  label: string;
  hash: string;
  ok: boolean;
  why: string;
}

const NAVIGATING_KINDS = new Set(["page", "account", "setting"]);

export default async function (j: Journey) {
  const { page, step, expect, note } = j;
  await setHeight(page, 800);
  await page
    .context()
    .grantPermissions(["clipboard-read", "clipboard-write"])
    .catch(() => undefined);
  const results: Result[] = [];
  const consoleErrors: string[] = [];
  page.on("console", (m) => {
    if (m.type() === "error") consoleErrors.push(`${m.text()} @ ${m.location().url}`);
  });
  page.on("pageerror", (e) => consoleErrors.push(`pageerror: ${e.message}`));

  const hashNow = () => page.evaluate(() => location.hash);
  const settle = () => page.waitForTimeout(SETTLE_MS);

  async function working(): Promise<string[]> {
    const why: string[] = [];
    const body = await page.evaluate(() => {
      const dialog = document.querySelector('[data-part="settings"] .sm-main');
      const main = dialog ?? document.querySelector('[data-part="main"]');
      return {
        text: (document.body.innerText ?? "").slice(0, 200000),
        region: main ? (main as HTMLElement).innerText.trim() : null,
        kids: main ? main.querySelectorAll("*").length : 0,
        heading: document.querySelector("h1")?.textContent?.trim() ?? "",
      };
    });
    const frame = body.region === "" ? page.locator('[data-part="main"] iframe').first() : undefined;
    if (frame && (await frame.count()) > 0) {
      const inner = await (await frame.elementHandle())?.contentFrame();
      const text = inner
        ? await inner.evaluate(() => document.body?.innerText.trim() ?? "").catch(() => "")
        : "";
      if (text) body.region = text;
      else if (inner) why.push("extension page iframe is empty");
    }
    const hit = body.text.match(BROKEN);
    if (hit) why.push(`error text "${hit[0]}"`);
    if (body.region === null) why.push("no main region");
    else if (body.region.length === 0 && !why.length) why.push("main region empty");
    return why;
  }

  async function visit(label: string, action: () => Promise<unknown>, expectHash?: RegExp) {
    await step(label, async () => {
      const seen = consoleErrors.length;
      const why: string[] = [];
      try {
        for (const dismiss of await page
          .locator('[data-part="toast"]')
          .getByRole("button", { name: "Dismiss" })
          .all())
          await dismiss.click().catch(() => undefined);
        await action();
        await settle();
      } catch (e) {
        why.push(`action failed: ${String((e as Error).message).split("\n")[0]}`);
      }
      const hash = await hashNow().catch(() => "?");
      if (expectHash && !expectHash.test(hash)) why.push(`landed on ${hash}, expected ${expectHash}`);
      why.push(...(await working().catch((e) => [`check failed: ${e.message}`])));
      const fresh = consoleErrors.slice(seen);
      if (fresh.length)
        why.push(
          `console errors: ${fresh.slice(0, 3).join(" | ")}${fresh.length > 3 ? ` (+${fresh.length - 3})` : ""}`,
        );
      const r = { n: results.length + 1, label, hash, ok: why.length === 0, why: why.join("; ") };
      results.push(r);
      if (!r.ok) note(`FAIL ${label} (${hash}): ${r.why}`);
    });
  }

  const gotoHash = async (h: string) => {
    await page.evaluate((x) => {
      location.hash = x;
    }, h);
    await page.waitForTimeout(500);
  };
  const closeSettings = async () => {
    if ((await page.locator('[data-part="settings"]').count()) > 0) {
      await page.keyboard.press("Escape");
      await page.waitForTimeout(400);
    }
  };
  const tabNames = async (scope: Locator) =>
    (await scope.getByRole("tab").allInnerTexts()).map((s) => s.split("\n")[0].trim()).filter(Boolean);
  const mainRegion = () => page.locator('[data-part="main"]');

  await step("sign-in", async () => {
    await signIn(j);
    await settle();
    results.push({ n: 0, label: "sign-in", hash: await hashNow(), ok: true, why: "" });
  });

  const places = ["Overview", "Accounts", "Usage", "Requests", "Tools", "Extensions"];
  for (const name of places) {
    await visit(`place-${name}`, () => mainNav(page).getByRole("link", { name, exact: true }).click());
    const tabs = await tabNames(mainRegion());
    note(`place ${name}: tabs [${tabs.join(", ")}]`);
    for (const tab of tabs) {
      await visit(`place-${name}-tab-${tab}`, () =>
        mainRegion().getByRole("tab").nth(tabs.indexOf(tab)).click(),
      );
    }
  }

  await visit("detail-accounts-list", () =>
    mainNav(page).getByRole("link", { name: "Accounts", exact: true }).click(),
  );
  const accountHrefs = await page
    .locator('[data-part="main"] a.al-name')
    .evaluateAll((as) => [...new Set(as.map((a) => a.getAttribute("href") ?? ""))]);
  note(`account links on Accounts: ${accountHrefs.join(", ")}`);
  const accountHref = accountHrefs[0];
  if (accountHref) {
    await visit(
      "detail-account-panel",
      () => page.locator(`[data-part="main"] a[href="${accountHref}"]`).first().click(),
      /pick=/,
    );
    await visit(
      "detail-account-page",
      () => page.getByRole("link", { name: "All settings", exact: true }).click(),
      /#\/accounts\//,
    );
  } else {
    results.push({
      n: results.length + 1,
      label: "detail-account-page",
      hash: await hashNow(),
      ok: false,
      why: "no account link found",
    });
    note("FAIL detail-account-page: no account link found");
  }
  await visit(
    "detail-add-account",
    async () => {
      await mainNav(page).getByRole("link", { name: "Accounts", exact: true }).click();
      await page.waitForTimeout(600);
      await page
        .locator('[data-part="header-actions"]')
        .getByRole("link", { name: "Add an account" })
        .click();
    },
    /add-account/,
  );

  await visit("detail-tools-list", () =>
    mainNav(page).getByRole("link", { name: "Tools", exact: true }).click(),
  );
  const toolLink = page.locator('[data-part="tool-row"] a[href^="#/tools/"]').first();
  if ((await toolLink.count()) > 0) {
    await visit("detail-tool-page", () => toolLink.click(), /#\/tools\//);
  } else {
    results.push({
      n: results.length + 1,
      label: "detail-tool-page",
      hash: await hashNow(),
      ok: false,
      why: "no tool row link found",
    });
    note("FAIL detail-tool-page: no tool row link found");
  }
  await visit("detail-tools-list-again", () =>
    mainNav(page).getByRole("link", { name: "Tools", exact: true }).click(),
  );
  const another = page.getByRole("link", { name: /another tool/i });
  if ((await another.count()) > 0) {
    await visit("detail-another-tool", () => another.first().click());
  } else {
    note("no 'another tool' link offered on Tools");
  }

  await visit("detail-extensions-list", () =>
    mainNav(page).getByRole("link", { name: "Extensions", exact: true }).click(),
  );
  const extLinks = await page
    .locator('[data-part="main"] a[href^="#/extensions/"]')
    .evaluateAll((as) => [...new Set(as.map((a) => a.getAttribute("href") ?? ""))]);
  note(`extension links on Extensions: ${extLinks.join(", ")}`);
  if (extLinks[0]) {
    await visit(
      "detail-extension-page",
      () => page.locator(`[data-part="main"] a[href="${extLinks[0]}"]`).first().click(),
      /#\/extensions\//,
    );
  } else {
    results.push({
      n: results.length + 1,
      label: "detail-extension-page",
      hash: await hashNow(),
      ok: false,
      why: "no extension link found",
    });
    note("FAIL detail-extension-page: no extension link found");
  }

  const sidebarExt = await page
    .locator('[data-part="nav-group"] a')
    .evaluateAll((as) =>
      as.map((a) => ({ href: a.getAttribute("href") ?? "", text: (a.textContent ?? "").trim() })),
    );
  note(`sidebar extension pages: ${sidebarExt.map((e) => `${e.text} ${e.href}`).join("; ") || "none"}`);
  for (const e of sidebarExt) {
    await visit(`sidebar-ext-${e.text}`, () =>
      page.locator(`[data-part="nav-group"] a[href="${e.href}"]`).first().click(),
    );
  }

  await visit(
    "settings-open",
    () => mainNav(page).getByRole("link", { name: "Settings", exact: true }).click(),
    /#\/settings\//,
  );
  const sections = await page
    .locator('[data-part="settings-link"]')
    .evaluateAll((as) =>
      as.map((a) => ({ href: a.getAttribute("href") ?? "", text: (a.textContent ?? "").trim() })),
    );
  note(`settings sections: ${sections.map((s) => `${s.text} ${s.href}`).join("; ")}`);
  for (const s of sections) {
    await visit(
      `settings-${s.text}`,
      () => page.locator(`[data-part="settings-link"][href="${s.href}"]`).click(),
      /#\/settings\//,
    );
    const views = await tabNames(page.locator('[data-part="settings"]'));
    if (views.length) note(`settings ${s.text}: view tabs [${views.join(", ")}]`);
    for (const v of views) {
      await visit(
        `settings-${s.text}-view-${v}`,
        () => page.locator('[data-part="settings"]').getByRole("tab").nth(views.indexOf(v)).click(),
        /#\/settings\//,
      );
    }
  }
  await closeSettings();

  type Entry = { kind: string; label: string; hint: string };
  const keyOf = (e: Entry) => `${e.kind}|${e.label}|${e.hint}`;
  await gotoHash("#/home");
  await page.keyboard.press("Control+k");
  await expect(page.locator('[data-part="command"]')).toBeVisible();
  const harvested = new Map<string, Entry>();
  const queried = new Set<string>();
  const harvest = (qs: string[]) =>
    page.evaluate(async (queries) => {
      const input = document.querySelector<HTMLInputElement>('[data-part="command-input"]');
      if (!input) throw new Error("no palette input");
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
      const out: { kind: string; label: string; hint: string }[] = [];
      for (const q of queries) {
        set?.call(input, q);
        input.dispatchEvent(new Event("input", { bubbles: true }));
        await new Promise((r) => setTimeout(r, 25));
        for (const o of document.querySelectorAll('[data-part="command-list"] [role="option"]')) {
          out.push({
            kind: o.getAttribute("data-kind") ?? "",
            label: o.querySelector(".command-label")?.textContent?.trim() ?? "",
            hint:
              o.querySelector('.command-hint:not([data-part="command-alias"])')?.textContent?.trim() ?? "",
          });
        }
      }
      return out;
    }, qs);
  const absorb = (found: Entry[]) => {
    let added = 0;
    for (const e of found)
      if (!harvested.has(keyOf(e))) {
        harvested.set(keyOf(e), e);
        added++;
      }
    return added;
  };
  const letters = "abcdefghijklmnopqrstuvwxyz0123456789".split("");
  let queries = [...letters];
  for (const a of letters.slice(0, 26)) for (const b of letters.slice(0, 26)) queries.push(a + b);
  absorb(await harvest(queries));
  queries.forEach((q) => queried.add(q));
  for (let round = 0; round < 6; round++) {
    const words = new Set<string>();
    for (const e of harvested.values()) {
      words.add(e.label.toLowerCase());
      for (const w of `${e.label} ${e.hint}`.toLowerCase().split(/[^a-z0-9]+/))
        if (w.length > 2) words.add(w);
    }
    queries = [...words].filter((w) => !queried.has(w));
    if (!queries.length) break;
    queries.forEach((q) => queried.add(q));
    if (absorb(await harvest(queries)) === 0) break;
  }
  await page.keyboard.press("Escape");
  const entries = [...harvested.values()];
  const byKind = new Map<string, number>();
  for (const e of entries) byKind.set(e.kind, (byKind.get(e.kind) ?? 0) + 1);
  note(
    `palette harvest: ${entries.length} entries from ${queried.size} queries; by kind ${[...byKind].map(([k, n]) => `${k}=${n}`).join(", ")}`,
  );
  note(
    `palette entries:\n${entries.map((e) => `  [${e.kind}] ${e.label}${e.hint ? ` (${e.hint})` : ""}`).join("\n")}`,
  );

  const labels = new Set(entries.map((e) => e.label));
  const expected = [...places, "Settings", ...sections.map((s) => s.text), ...sidebarExt.map((e) => e.text)];
  const missing = expected.filter((l) => !labels.has(l));
  note(
    missing.length
      ? `PALETTE MISSING nav destinations: ${missing.join(", ")}`
      : "palette covers every place, settings section and sidebar extension page seen in the DOM",
  );

  const option = (e: Entry): Locator => {
    let o = page.locator(`[data-part="command-list"] [role="option"][data-kind="${e.kind}"]`).filter({
      has: page
        .locator(".command-label")
        .filter({ hasText: new RegExp(`^${e.label.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`) }),
    });
    if (e.hint)
      o = o.filter({
        has: page.locator('.command-hint:not([data-part="command-alias"])').filter({ hasText: e.hint }),
      });
    return o.first();
  };

  let index = 0;
  for (const e of entries) {
    index++;
    const tag = `${String(index).padStart(3, "0")}-${e.kind}-${e.label}`
      .replace(/[^A-Za-z0-9_-]+/g, "-")
      .slice(0, 70);
    if (e.kind === "extension") {
      note(`SKIPPED palette entry [extension command] ${e.label}: runs a package's command, not navigation`);
      continue;
    }
    if (!NAVIGATING_KINDS.has(e.kind)) {
      const harmless =
        /add an account|refresh this page|switch to (dark|light) appearance|copy address/i.test(e.label);
      if (!harmless) {
        note(`SKIPPED palette entry [${e.kind}] ${e.label}: action, not run (could be destructive)`);
        continue;
      }
    }
    await closeSettings();
    await gotoHash(e.label === "Refresh this page" || e.label === "Overview" ? "#/accounts" : "#/home");
    await page.waitForTimeout(300);
    const start = await hashNow();
    await visit(`palette-${tag}`, async () => {
      if (await page.locator('[data-part="command"]').count()) await page.keyboard.press("Escape");
      await page.keyboard.press("Control+k");
      await expect(page.locator('[data-part="command"]')).toBeVisible();
      await page.locator('[data-part="command-input"]').fill(e.label);
      const o = option(e);
      await expect(o).toBeVisible({ timeout: 5000 });
      await o.click();
      await expect(page.locator('[data-part="command"]')).toHaveCount(0, { timeout: 4000 });
    });
    const r = results[results.length - 1];
    if (r && (NAVIGATING_KINDS.has(e.kind) || e.label === "Add an account") && r.hash === start && r.ok) {
      r.ok = false;
      r.why = `hash did not change from ${start}`;
      note(`FAIL palette ${e.label}: hash did not change from ${start}`);
    }
  }
  await closeSettings();

  const goKeys = await page
    .locator('[title^="G then "]')
    .evaluateAll((els) =>
      els.map((el) => ({
        key: (el.getAttribute("title") ?? "").replace("G then ", "").split(" ")[0],
        text: (el.textContent ?? "").trim(),
      })),
    );
  const seenKeys = new Map(goKeys.map((g) => [g.key.toLowerCase(), g.text]));
  note(`go keys from the DOM: ${[...seenKeys].map(([k, t]) => `G ${k.toUpperCase()}=${t}`).join(", ")}`);
  for (const [key] of seenKeys) {
    await gotoHash(key === "u" ? "#/accounts" : "#/usage");
    await page
      .locator('[data-part="main"]')
      .click({ position: { x: 5, y: 5 } })
      .catch(() => undefined);
    await visit(`gokey-G-${key.toUpperCase()}`, async () => {
      await page.keyboard.press("g");
      await page.keyboard.press(key);
    });
    await closeSettings();
  }

  const legacy = [
    "status",
    "quota",
    "activity",
    "activity/usage",
    "settings",
    "settings/client-keys",
    "settings/remote-access",
    "settings/diagnostics/log",
    "settings/diagnostics",
    "themes",
    "routing",
    "config/source",
    "config/logging",
    "config/connectivity",
    "config/advanced",
    "config/keys",
    "config",
    "logs",
    "system",
    "connection",
    "versions",
  ];
  for (const addr of legacy) {
    await closeSettings();
    await gotoHash("#/tools");
    await settle();
    await visit(`legacy-${addr.replace(/\//g, "-")}`, () => gotoHash(`#/${addr}`));
    const r = results[results.length - 1];
    if (r) note(`legacy #/${addr} -> ${r.hash}`);
  }

  const failed = results.filter((r) => !r.ok);
  note(
    `SUMMARY: ${results.length} steps, ${results.length - failed.length} pass, ${failed.length} fail; ${consoleErrors.length} console errors in the run\n` +
      results
        .map(
          (r) =>
            `${r.ok ? "PASS" : "FAIL"} ${String(r.n).padStart(3, "0")} ${r.label} -> ${r.hash}${r.ok ? "" : `  [${r.why}]`}`,
        )
        .join("\n"),
  );
  if (consoleErrors.length) note(`all console errors:\n${consoleErrors.join("\n")}`);
  if (failed.length)
    throw new Error(`${failed.length} pages failed: ${failed.map((r) => r.label).join(", ")}`);
}
