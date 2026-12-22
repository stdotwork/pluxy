import { expect, type Page, test } from "@playwright/test";
import { extensionRow, extensionState, goTo, nav, openPanel, signIn, useCore } from "./support";

const core = useCore();

const HIDDEN_PAST_DELAY_MS = 6_000;

const turn = (page: Page, state: "hidden" | "visible") =>
  page.evaluate((s) => {
    Object.defineProperty(document, "visibilityState", { value: s, configurable: true });
    Object.defineProperty(document, "hidden", { value: s === "hidden", configurable: true });
    document.dispatchEvent(new Event("visibilitychange"));
  }, state);

test("a seventh tab loads once the other six are hidden, and a tab shown again shows what changed meanwhile", async ({
  context,
}) => {
  const streams = (page: Page) => {
    const seen = { open: 0 };
    page.on("request", (r) => {
      if (!new URL(r.url()).pathname.endsWith("/v0/management/events")) return;
      r.response().then(
        (reply) => {
          if (reply?.ok()) seen.open++;
        },
        () => {},
      );
    });
    return seen;
  };
  const tabs: Page[] = [];
  for (let i = 0; i < 6; i++) {
    const page = await context.newPage();
    await page.clock.install();
    const stream = streams(page);
    await openPanel(page, core);
    if (i === 0) {
      await page.getByLabel("Remember on this device").check();
      await signIn(page, core);
      await goTo(page, "Extensions");
      await expect(extensionState(extensionRow(page, "test/beta"))).toHaveText("Turned off");
    }
    if (i < 5) await expect(nav(page)).toBeVisible();
    await expect.poll(() => stream.open).toBeGreaterThan(0);
    tabs.push(page);
  }

  const seventh = await context.newPage();
  await openPanel(seventh, core, "/panel/#/extensions");
  const seventhState = extensionState(extensionRow(seventh, "test/beta"));
  await expect(nav(seventh)).toBeVisible();
  await seventh.waitForTimeout(2_000);
  await expect(seventhState).toHaveCount(0);

  for (const page of tabs) {
    await turn(page, "hidden");
    await page.clock.fastForward(HIDDEN_PAST_DELAY_MS);
  }
  await expect(seventhState).toHaveText("Turned off");

  const [first] = tabs;
  if (!first) throw new Error("no first tab");
  const state = extensionState(extensionRow(first, "test/beta"));
  expect((await core.mgmt("POST", "/packages/test/beta/enable")).status).toBe(200);
  await expect(seventhState).toHaveText("On");
  await expect(state).toHaveText("Turned off");

  await turn(first, "visible");
  await expect(state).toHaveText("On");
});
