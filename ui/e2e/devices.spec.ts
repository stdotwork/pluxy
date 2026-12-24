import { expect, test } from "@playwright/test";
import { goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const core = useCore();

test("Add a computer on a core that listens only on loopback says no other computer can reach it, and makes no code", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  await expect(modal.getByText("Link this pluxy to your home")).toBeVisible();

  const linking = modal.getByRole("region", { name: "Link computers" });
  const recovery = modal.getByRole("region", { name: "Replace a lost home" });
  await expect(recovery.getByRole("button", { name: "Make this pluxy the home" })).toBeVisible();
  await expect(linking.getByRole("button", { name: "Link to a home" })).toBeVisible();
  await linking.getByRole("button", { name: "Add a computer" }).click();
  const dialog = page.getByRole("dialog", { name: "Add a computer" });
  await expect(dialog.getByText(/only listens on this computer/)).toBeVisible();
  await expect(dialog.getByRole("link", { name: "Open to other computers" })).toBeVisible();
  await expect(dialog.getByText(/pluxy link/)).toHaveCount(0);
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);
  const asked = await core.mgmt("GET", "/devices");
  expect(asked.body).toMatchObject({ linking: { open: false }, codes: [] });

  await core.mgmt("POST", "/devices/linking", {});
  await expect(modal.getByText("Taking link requests")).toBeVisible();
  await expect(modal.getByText(/only listens on this computer/)).toBeVisible();
  await expect(modal.getByText(/pluxy link http/)).toHaveCount(0);
  await modal.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(modal.getByText("Let your other computers link to this pluxy")).toBeVisible();
  const closed = await core.mgmt("GET", "/devices");
  expect((closed.body as { linking: { open: boolean } }).linking.open).toBe(false);
});

test("Link to a home says in plain words when nothing answers at the address", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  await modal.getByRole("button", { name: "Link to a home" }).click();
  await modal.getByLabel("Your home's address or a join code").fill("http://127.0.0.1:1");
  await modal.getByRole("button", { name: "Ask to link" }).click();
  await expect(modal.getByText("Nothing answered at that address.", { exact: false })).toBeVisible();
  const link = await core.mgmt("GET", "/link");
  expect((link.body as { state: string }).state).toBe("none");
});

async function askToLink(core: { base: string }, name: string, coreId: string) {
  const r = await fetch(`${core.base}/v0/link/requests`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ core_id: coreId, name, os: "linux", version: "1.4.0" }),
  });
  expect(r.status).toBe(202);
  return (await r.json()) as { id: string; match: string };
}

test("Devices shows the home and its devices as a map, a timeline or cards, and keeps the choice", async ({
  page,
}) => {
  const opened = await core.mgmt("POST", "/devices/linking", {});
  expect(opened.status).toBe(200);
  const linked = await askToLink(core, "studio", "a1".repeat(16));
  const approved = await core.mgmt<{ device: { id: string } }>(
    "POST",
    `/devices/requests/${linked.id}/approve`,
  );
  expect(approved.status).toBe(200);
  const waiting = await askToLink(core, "desk", "b2".repeat(16));

  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  const devices = modal.getByRole("region", { name: "Devices", exact: true });
  const map = devices.getByRole("group", { name: "Your home and its devices" });
  await expect(devices.getByRole("radio", { name: "Map" })).toBeChecked();

  await map.locator('[data-node="home"]').focus();
  await page.keyboard.press("ArrowDown");
  await expect(map.getByRole("button", { name: /^studio/ })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(map.getByRole("region", { name: "Details: studio" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(map.getByRole("region", { name: "Details: studio" })).toHaveCount(0);
  await expect(map.getByRole("button", { name: /^studio/ })).toBeFocused();

  for (const view of ["Map", "Timeline", "Cards"]) {
    await devices.getByRole("radio", { name: view }).check();
    await expect(map).toHaveAttribute("data-view", view === "Map" ? "graph" : view.toLowerCase());
    const studio = map.getByRole("button", { name: /^studio/ });
    await expect(studio).toContainText("Not connected yet");
    await expect(map.getByRole("button", { name: /^desk/ })).toContainText(waiting.match);
    await studio.click();
    const details = map.getByRole("region", { name: "Details: studio" });
    await expect(details.getByRole("button", { name: "Remove" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(details).toHaveCount(0);
    await expect(modal).toBeVisible();
  }

  await page.reload();
  await expect(settingsModal(page).getByRole("group", { name: "Your home and its devices" })).toHaveAttribute(
    "data-view",
    "cards",
  );

  const reopened = settingsModal(page).getByRole("group", { name: "Your home and its devices" });
  await reopened.getByRole("button", { name: /^studio/ }).click();
  await reopened.getByRole("button", { name: "Remove" }).click();
  await reopened.getByRole("button", { name: "Yes, remove" }).click();
  await expect(reopened.getByRole("button", { name: /^studio/ })).toHaveCount(0);
  const after = await core.mgmt<{ devices: unknown[] }>("GET", "/devices");
  expect(after.body.devices).toEqual([]);

  await core.mgmt("POST", `/devices/requests/${waiting.id}/decline`);
  await core.mgmt("DELETE", "/devices/linking");
});

const portAddresses = [
  { url: "http://homebox.tail.lab:80", kind: "tailnet" },
  { url: "http://homebox.tail.lab:37369", kind: "tailnet" },
  { url: "http://100.64.0.1:37369", kind: "tailnet" },
];

for (const scheme of ["light", "dark"] as const) {
  for (const width of [390, 1280]) {
    test(`the link command and its address tabs fit the card at ${width}px wide, ${scheme}`, async ({
      page,
    }) => {
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width, height: 900 });
      await page.route("**/v0/management/devices", async (route) => {
        const reply = await route.fetch();
        const body = await reply.json();
        await route.fulfill({
          response: reply,
          json: { ...body, addresses: portAddresses, reachable: true, why: undefined },
        });
      });
      const opened = await core.mgmt("POST", "/devices/linking", {});
      expect(opened.status).toBe(200);
      const waiting = await askToLink(core, "phone-fit", "c3".repeat(16));

      await openPanel(page, core);
      await signIn(page, core);
      await goTo(page, "Devices");
      const modal = settingsModal(page);
      const run = modal.getByText("On the device, run:");
      await expect(run).toBeVisible();
      const tabs = modal.getByRole("group", { name: "Address of this computer" });
      await expect(tabs.locator("label")).toHaveText([
        "Tailnet homebox.tail.lab",
        "Tailnet homebox.tail.lab:37369",
        "Tailnet 100.64.0.1:37369",
      ]);
      const copy = modal.getByRole("button", { name: "Copy the command" });
      await expect(copy).toBeVisible();

      const command = modal.locator(".devices-command");
      const overflow = await command.evaluate((el) => {
        const card = el.parentElement?.getBoundingClientRect();
        if (!card) throw new Error("no card");
        const wide = [...el.querySelectorAll("*"), el].filter((n) => {
          const r = n.getBoundingClientRect();
          return r.width > 0 && (r.right > card.right + 0.5 || r.left < card.left - 0.5);
        });
        return {
          wide: wide.map((n) => `${n.tagName}.${n.className}`),
          card: { left: card.left, right: card.right },
        };
      });
      expect(overflow.wide).toEqual([]);
      const box = await copy.boundingBox();
      expect(box).not.toBeNull();
      expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(width);
      expect(box?.x ?? -1).toBeGreaterThanOrEqual(0);

      await copy.click();
      await page.unrouteAll({ behavior: "wait" });
      await core.mgmt("POST", `/devices/requests/${waiting.id}/decline`);
      await core.mgmt("DELETE", "/devices/linking");
    });
  }
}

test("idle request counts expire while Devices is open without a new device event", async ({ page }) => {
  let requests = { last_hour: 1, today: 3 };
  await page.clock.install();
  await page.route(`**/v0/management/usage?device=${"e1".repeat(16)}&since=24h&bucket=1h`, async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    const series = body.series.map((bucket: { start: string }, i: number) => ({
      ...bucket,
      requests: i === 1 ? 2 : i === 2 ? 1 : 0,
    }));
    await route.fulfill({ response, json: { ...body, series } });
  });
  await page.route("**/v0/management/devices", async (route) => {
    const reply = await route.fetch();
    const body = await reply.json();
    const device = {
      id: "e1".repeat(16),
      name: "studio",
      linked_at: new Date().toISOString(),
      online: false,
      match: "one-two-three",
      requests,
    };
    await route.fulfill({ response: reply, json: { ...body, devices: [device] } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const modal = settingsModal(page);
  await modal.getByRole("radio", { name: "List", exact: true }).check();
  await expect(modal.getByText("1 request in the last hour")).toBeVisible();
  await expect(modal.getByText("3 requests today")).toBeVisible();
  const chart = modal.getByRole("img", { name: /Requests per hour.*Peak of 2 requests/ });
  await expect(chart).toBeVisible();
  requests = { last_hour: 0, today: 3 };
  await page.clock.runFor(61_000);
  await expect(modal.getByText("0 requests in the last hour")).toBeVisible();
  requests = { last_hour: 0, today: 0 };
  await page.clock.runFor(61_000);
  await expect(modal.getByText("0 requests today")).toBeVisible();
  await expect(chart).toHaveCount(0);
});

test("on a home with many devices, choosing one brings its details into view, and Escape goes back to it", async ({
  page,
}) => {
  const devices = Array.from({ length: 20 }, (_, i) => ({
    id: `${i}`.padStart(32, "0"),
    name: `machine-${`${i}`.padStart(2, "0")}`,
    linked_at: new Date().toISOString(),
    online: true,
    since: new Date().toISOString(),
    match: "one-two-three",
    missing_providers: i === 1 ? ["pluxy/codex"] : undefined,
    requests: { last_hour: 0, today: 0 },
  }));
  await page.route("**/v0/management/devices", async (route) => {
    const reply = await route.fetch();
    await route.fulfill({ response: reply, json: { ...(await reply.json()), devices } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const map = settingsModal(page).getByRole("group", { name: "Your home and its devices" });
  await expect(map.getByRole("button", { name: /Home · This computer/ })).toBeVisible();
  const node = map.getByRole("button", { name: /^machine-01/ });
  await expect(node).toContainText("Cannot use ChatGPT (Codex)");
  await node.click();
  const details = map.getByRole("region", { name: "Details: machine-01" });
  await expect(details.getByText("pluxy ext install pluxy/codex")).toBeInViewport();
  await expect(node).not.toBeInViewport();

  await details.getByRole("button", { name: "How requests are counted" }).click();
  const note = page.getByText("Today starts at midnight on your home computer.", { exact: false });
  await expect(note).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(note).toHaveCount(0);
  await expect(details).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(details).toHaveCount(0);
  await expect(node).toBeFocused();
  await expect(node).toBeInViewport();
});

test("View usage keeps the device name when it has no requests", async ({ page }) => {
  await core.mgmt("POST", "/devices/linking", {});
  const request = await askToLink(core, "laptop", "c4".repeat(16));
  const linked = await core.mgmt<{ device: { id: string } }>(
    "POST",
    `/devices/requests/${request.id}/approve`,
  );
  expect(linked.status).toBe(200);
  const id = linked.body.device.id;
  try {
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Devices");
    const modal = settingsModal(page);
    await modal.getByRole("radio", { name: "List", exact: true }).check();
    await modal.getByRole("link", { name: "View usage for laptop" }).click();
    await expect(page).toHaveURL(`${core.base}/panel/#/usage?device=${id}`);
    await expect(page.locator('[data-part="usage-chip"]')).toContainText("Device is laptop");
  } finally {
    await core.mgmt("DELETE", `/devices/${id}`);
    await core.mgmt("DELETE", "/devices/linking");
  }
});
