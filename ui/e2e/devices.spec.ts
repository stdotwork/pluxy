import { expect, test } from "@playwright/test";
import { closeSettings, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

test("Add a computer on a core that listens only on loopback says no other computer can reach it, and makes no code", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const main = page.locator("body");
  await expect(main.getByText("Use its accounts here")).toBeVisible();

  const recovery = main.getByRole("region", { name: "Move, back up or restore" });
  await recovery.locator("summary").click();
  await expect(recovery.getByRole("button", { name: "Restore the sign-ins" })).toBeVisible();
  await expect(main.getByRole("button", { name: "Link to your home" })).toBeVisible();
  await main.getByRole("button", { name: "Add a computer", exact: true }).click();
  const dialog = page.getByRole("complementary", { name: "Add a computer" });
  await expect(dialog.getByRole("button", { name: "Use your local network" })).toBeVisible();
  await expect(dialog.getByText(/pluxy link/)).toHaveCount(0);
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);
  const asked = await core.mgmt("GET", "/devices");
  expect(asked.body).toMatchObject({ linking: { open: false }, codes: [] });

  await core.mgmt("POST", "/devices/linking", {});
  await expect(main.getByText("Taking link requests")).toBeVisible();
  await expect(main.getByRole("button", { name: "Use your local network" })).toBeVisible();
  await expect(main.getByText(/pluxy link http/)).toHaveCount(0);
  await main.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(main.getByRole("button", { name: "Add another computer" })).toBeVisible();
  const closed = await core.mgmt("GET", "/devices");
  expect((closed.body as { linking: { open: boolean } }).linking.open).toBe(false);
});

test("Link to your home says in plain words when nothing answers at the address", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const main = page.locator("body");
  await main.getByRole("button", { name: "Link to your home" }).click();
  await main.getByLabel("Join code or address").fill("http://127.0.0.1:1");
  await main.getByRole("button", { name: "Ask to link" }).click();
  await expect(
    main.getByText("pluxy on it does not. Check that pluxy runs there", { exact: false }),
  ).toBeVisible();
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

async function linkStudio(name = "studio", coreId = "a1".repeat(16)) {
  await core.mgmt("POST", "/devices/linking", {});
  const asked = await askToLink(core, name, coreId);
  const approved = await core.mgmt<{ device: { id: string } }>(
    "POST",
    `/devices/requests/${asked.id}/approve`,
  );
  expect(approved.status).toBe(200);
  await core.mgmt("DELETE", "/devices/linking");
  return approved.body.device.id;
}

test("Overview shows the distinguishing ends of similar computer names", async ({ page }) => {
  const linked = new Map<string, string>();
  try {
    for (const suffix of ["01", "02"]) {
      const name = `melbourne-studio-render-node-${suffix}`;
      linked.set(name, await linkStudio(name, suffix.repeat(16)));
    }
    await openPanel(page, core);
    await signIn(page, core);
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 800 });
      for (const [name, id] of linked) {
        const link = page.getByRole("link", { name: new RegExp(`^${name}`) });
        await expect(link).toHaveAttribute("href", `#/devices/${id}`);
        const title = link.getByText(name, { exact: true });
        await expect(title).toBeVisible();
        expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
      }
    }
  } finally {
    for (const id of linked.values()) await core.mgmt("DELETE", `/devices/${id}`);
  }
});

test("the map is worked by keyboard, and the open computer is in the address", async ({ page }) => {
  const id = await linkStudio();
  await openPanel(page, core);
  await signIn(page, core);
  await page.keyboard.press("g");
  await page.keyboard.press("d");
  await expect(page.getByRole("heading", { level: 1, name: "Devices" })).toBeVisible();
  const map = page.locator('[data-part="devices-map"]');
  const studio = map.getByRole("button", { name: /^studio/ });
  await expect(studio).toContainText("Not connected yet");
  await map.locator('[data-node="here"]').focus();
  await page.keyboard.press("ArrowDown");
  await expect(studio).toBeFocused();
  await page.keyboard.press("Enter");
  const details = page.getByLabel("Details: studio");
  await expect(details).toBeVisible();
  expect(new URL(page.url()).hash).toBe(`#/devices/${id}`);
  await page.keyboard.press("Escape");
  await expect(details).toHaveCount(0);
  await expect(studio).toBeFocused();

  await studio.click();
  await page.reload();
  await expect(details).toBeVisible();
  await details.getByRole("button", { name: "Rename studio" }).click();
  await page.keyboard.type("desk");
  await page.keyboard.press("Enter");
  await expect(map.getByRole("button", { name: /^desk/ })).toBeVisible();
  await page.getByLabel("Details: desk").getByRole("button", { name: "Unlink" }).click();
  await page.getByRole("button", { name: "Yes, unlink" }).click();
  await expect(map.getByRole("button", { name: /^desk/ })).toHaveCount(0);
  const after = await core.mgmt<{ devices: unknown[] }>("GET", "/devices");
  expect(after.body.devices).toEqual([]);
});

test("the old Settings address opens the page", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/settings/devices`);
  await expect(page.getByRole("heading", { level: 1, name: "Devices" })).toBeVisible();
  await expect.poll(() => new URL(page.url()).hash).toBe("#/devices");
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
      const main = page.locator("body");
      const run = main.getByText("On the device, run:");
      await expect(run).toBeVisible();
      const tabs = main.getByRole("group", { name: "Address of this computer" });
      await expect(tabs.locator("label")).toHaveText([
        "Tailnet homebox.tail.lab",
        "Tailnet homebox.tail.lab:37369",
        "Tailnet 100.64.0.1:37369",
      ]);
      const copy = main.getByRole("button", { name: "Copy the command" });
      await expect(copy).toBeVisible();

      const command = main.locator(".devices-command");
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

test("with many computers the map stays short, the list has them all, and the filter is kept in the address", async ({
  page,
}) => {
  const devices = Array.from({ length: 20 }, (_, i) => ({
    id: `${i}`.padStart(32, "0"),
    name: `machine-${`${i}`.padStart(2, "0")}`,
    linked_at: new Date().toISOString(),
    online: i !== 7,
    last_seen: i === 7 ? new Date().toISOString() : undefined,
    since: new Date().toISOString(),
    match: "one-two-three",
    missing_providers: i === 1 ? ["pluxy/codex"] : undefined,
    version: "1.4.0",
    update: i === 16 ? { state: "ready", allowed: true, latest: "1.5.0" } : undefined,
  }));
  await page.route("**/v0/management/devices", async (route) => {
    const reply = await route.fetch();
    await route.fulfill({
      response: reply,
      json: { ...(await reply.json()), devices, linking: { open: true } },
    });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const map = page.locator('[data-part="devices-map"]');
  const node = map.getByRole("button", { name: /^machine-01/ });
  await expect(node).toContainText("Cannot use ChatGPT (Codex)");
  await expect(map.getByRole("button", { name: /^14 more computers/ })).toBeVisible();
  await page.getByRole("button", { name: /1 offline.*machine-07/ }).press("Enter");
  const offline = page.getByLabel("Details: machine-07");
  await expect(offline).toBeFocused();
  await expect(offline).toContainText("pluxy link status");
  await page.goBack();
  await expect(map.getByRole("button", { name: /^machine-07/ })).toBeFocused();
  await page.getByRole("button", { name: "2 need attention" }).click();
  await expect(page.getByRole("radio", { name: "Needs attention 2" })).toBeChecked();
  await expect(page.locator(".dlist-row")).toHaveCount(2);
  const old = page.locator(".dlist-row").filter({ hasText: "machine-16" });
  await expect(old).toContainText("Older pluxy");
  await old.press("Enter");
  const update = page.getByLabel("Details: machine-16");
  await expect(update).toContainText("1.4.0 → 1.5.0");
  await expect(update.getByRole("button", { name: "Update pluxy" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(old).toBeFocused();
  await page.goBack();
  await node.click();
  await expect(page.getByLabel("Details: machine-01")).toContainText("pluxy ext install pluxy/codex");
  await map.getByRole("button", { name: /^14 more computers/ }).click();
  await expect(page.getByRole("heading", { name: "All computers" })).toBeFocused();
  const rows = page.locator(".dlist-row");
  await expect(rows).toHaveCount(21);
  const deepRow = rows.filter({ hasText: "machine-19" });
  await deepRow.evaluate((row) => row.scrollIntoView({ block: "center" }));
  await deepRow.click();
  const details = page.getByLabel("Details: machine-19");
  const heading = details.getByRole("heading", { name: /^machine-19/ });
  await expect(heading).toBeInViewport({ ratio: 1 });
  await expect(deepRow).toBeInViewport();
  await expect(details).toBeFocused();
  await page.goBack();
  await expect(deepRow).toBeFocused();
  await page.goForward();
  await expect(details).toBeFocused();
  await expect(heading).toBeInViewport({ ratio: 1 });
  await page.keyboard.press("Escape");
  await expect(deepRow).toBeFocused();

  await deepRow.evaluate((row) => row.scrollIntoView({ block: "center" }));
  await page.keyboard.press("Enter");
  await expect(details).toBeFocused();
  await expect(heading).toBeInViewport({ ratio: 1 });
  await page.keyboard.press("Escape");
  await expect(deepRow).toBeFocused();
  await page.getByRole("radio", { name: /^Offline/ }).check();
  await expect(rows).toHaveCount(1);
  await page.reload();
  await expect(rows).toHaveCount(1);
  await expect(rows).toContainText("machine-07");
  await page.getByRole("radio", { name: "All 21" }).check();
  await page.getByRole("searchbox", { name: "Computer, group or version" }).fill("machine-19");
  await rows.press("Enter");
  await expect(details).toBeVisible();
  await page.getByRole("radio", { name: "Map", exact: true }).check();
  await expect(map.getByRole("button", { name: /^machine-19/ })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 800 });
  await details.getByRole("button", { name: "Back to the map" }).click();
  await expect(map.getByRole("button", { name: /^14 more computers/ })).toBeFocused();
});

test("a phone reviews only the updates in the filtered list and sends exactly those requests", async ({
  page,
}) => {
  const linked = new Date().toISOString();
  const devices = Array.from({ length: 24 }, (_, i) => {
    const n = i + 1;
    const old = [5, 9, 17, 23].includes(n);
    return {
      id: String(n).padEnd(32, "a"),
      name: `workstation-${n}`,
      group: n % 3 ? "Production" : "Animation",
      linked_at: linked,
      since: linked,
      online: true,
      match: "one-two-three",
      version: old ? "1.4.0" : "1.5.0",
      update: old ? { allowed: true, state: "ready", latest: "1.5.0" } : undefined,
    };
  });
  const sent: string[] = [];
  await page.route("**/v0/management/devices/*/update", async (route) => {
    expect(route.request().method()).toBe("POST");
    const path = new URL(route.request().url()).pathname;
    sent.push(path);
    await route.fulfill({ status: sent.length <= 3 && !path.includes("/23") ? 409 : 202, json: {} });
  });
  await page.route("**/v0/management/devices", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), devices } });
  });
  await page.setViewportSize({ width: 320, height: 740 });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const review = page.getByRole("button", { name: /^Review updates/ });
  const dialog = page.getByRole("dialog");
  await expect(review).toHaveText("Review updates (4)");
  await page.getByRole("radio", { name: "List", exact: true }).check();
  const search = page.getByRole("searchbox", { name: "Computer, group or version" });
  await search.fill("1.4.0");
  const rows = page.locator(".dlist-row");
  await expect(rows).toHaveCount(4);
  await page.getByRole("radio", { name: "Older pluxy 4" }).check();
  await search.fill("absent");
  await expect(rows).toHaveCount(0);
  await expect(review).toHaveCount(0);
  await search.fill("Animation");
  await expect(page.getByRole("button", { name: "Update workstation-9" })).toBeVisible();
  await search.fill("Production");
  await expect(rows).toHaveCount(3);
  await review.click();
  await expect(dialog.getByRole("listitem")).toHaveCount(3);
  await expect(dialog).toContainText("Production");
  await expect(dialog).not.toContainText("Animation");
  await expect(dialog).toContainText("1.4.0 → 1.5.0");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(review).toBeFocused();
  expect(sent).toEqual([]);
  await review.press("Enter");
  const confirm = dialog.getByRole("button", { name: "Update 3 computers" });
  await expect(confirm).toBeInViewport({ ratio: 1 });
  await confirm.click();
  await expect(page.getByText("Requested · workstation-23")).toBeVisible();
  const path = (n: number) => `/v0/management/devices/${String(n).padEnd(32, "a")}/update`;
  expect(sent.slice().sort()).toEqual([5, 17, 23].map(path).sort());
  await page.getByRole("button", { name: "Review retries (2)" }).click();
  await expect(dialog.getByRole("listitem")).toHaveCount(2);
  await expect(dialog).not.toContainText("workstation-23");
  expect(sent).toHaveLength(3);
  await dialog.getByRole("button", { name: "Retry 2 updates" }).click();
  await expect(page.getByText("Requested · workstation-17")).toBeVisible();
  expect(sent.slice(3).sort()).toEqual([5, 17].map(path).sort());
  await page.getByRole("button", { name: "Dismiss" }).click();
  await goTo(page, "General");
  await page.getByRole("switch", { name: "Hide names" }).check();
  await closeSettings(page);
  await review.click();
  await expect(dialog.getByRole("listitem")).toHaveCount(4);
  await expect(dialog).not.toContainText(/Production|Animation|workstation-/);
  await page.keyboard.press("Escape");
  await expect(review).toBeFocused();
});

test("holding Space through a refresh cannot switch from reviewing to sending or switch the recipient", async ({
  page,
}) => {
  const linked = new Date().toISOString();
  const devices = ["Desk", "Studio"].map((name, i) => ({
    id: String(i + 1).repeat(32),
    name,
    online: true,
    since: linked,
    linked_at: linked,
    match: "one-two-three",
    version: "1.4.0",
    update: { allowed: true, state: "ready", latest: "1.5.0" },
  }));
  const sent: string[] = [];
  await page.route("**/v0/management/devices/*/update", async (route) => {
    sent.push(new URL(route.request().url()).pathname);
    await route.fulfill({ status: 202, json: {} });
  });
  await page.route("**/v0/management/devices", async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), devices } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  const action = (name: string) => page.getByRole("button", { name, exact: true });
  for (const [state, review, verb] of [
    ["ready", "Review updates (2)", "Update"],
    ["failed", "Review retries (2)", "Retry"],
  ] as const) {
    for (const d of devices) {
      d.online = true;
      d.update.state = state;
    }
    await page.getByRole("button", { name: /^Refresh/ }).click();
    await action(review).focus();
    for (const next of ["Desk", "Studio"]) {
      await page.keyboard.down("Space");
      try {
        for (const d of devices) d.online = d.name === next;
        await core.mgmt(next === "Desk" ? "POST" : "DELETE", "/devices/linking", {});
        await expect(action(`${verb} ${next}`)).toBeVisible();
      } finally {
        await page.keyboard.up("Space");
      }
      await expect(action(`${verb} ${next}`)).not.toBeFocused();
      await action(`${verb} ${next}`).focus();
    }
  }
  expect(sent).toEqual([]);
});

test("a computer's details lead to its usage, by name also with no requests", async ({ page }) => {
  const id = await linkStudio();
  try {
    await openPanel(page, core);
    await signIn(page, core);
    await page.goto(`${core.base}/panel/#/devices/${id}`);
    const details = page.getByLabel("Details: studio");
    await details.getByRole("link", { name: /usage/i }).click();
    await expect(page).toHaveURL(`${core.base}/panel/#/usage?device=${id}`);
    await expect(page.locator('[data-part="usage-chip"]')).toContainText("Computer is studio");
  } finally {
    await core.mgmt("DELETE", `/devices/${id}`);
  }
});

test("a small home can find a device, switch views and return to the same filtered list on a phone", async ({
  page,
}) => {
  const id = await linkStudio();
  try {
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Devices");
    const list = page.getByRole("radio", { name: "List", exact: true });
    await list.check();
    const search = page.getByRole("searchbox", { name: "Computer, group or version" });
    await search.fill("stud");
    expect(new URL(page.url()).hash).toBe("#/devices?view=list");
    const row = page.locator(".dlist-row");
    await expect(row).toHaveCount(1);
    await expect(row).toContainText("studio");
    await row.press("Enter");
    const details = page.getByLabel("Details: studio");
    await expect(details).toBeVisible();
    await search.fill("studio");
    await page.getByRole("radio", { name: "Not connected yet 1" }).check();
    await details.press("Escape");
    await expect(details).toBeHidden();
    await expect(row).toBeFocused();
    await expect(search).toHaveValue("studio");
    await page.goForward();
    await expect(details).toBeVisible();
    await search.fill("studi");
    await page.goBack();
    await expect(search).toHaveValue("studi");
    const all = page.getByRole("radio", { name: "All 1", exact: true });
    await all.check();
    await search.fill("studio");
    await page.goForward();
    await expect(details).toBeFocused();
    await details.press("Escape");
    await expect(row).toBeFocused();
    await expect(search).toHaveValue("studio");
    await expect(all).toBeChecked();
    await row.press("Enter");
    await search.fill("none");
    await expect(details).toBeHidden();
    await page.goBack();
    await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
    await page.goForward();
    await expect(search).toHaveValue("none");
    await search.fill("stud");
    await row.press("Enter");
    await expect(details).toBeVisible();
    await page.getByRole("radio", { name: "Map", exact: true }).check();
    await expect(page.locator(`[data-node="${id}"]`)).toHaveAttribute("aria-pressed", "true");
    await expect(details).toBeVisible();
    const rename = details.getByRole("button", { name: "Rename studio" });
    await rename.focus();
    await page.setViewportSize({ width: 360, height: 740 });
    await expect(rename).toBeFocused();
    await page.setViewportSize({ width: 1280, height: 800 });
    await list.check();
    await row.focus();
    await page.setViewportSize({ width: 360, height: 740 });
    await expect(details).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(row).toBeFocused();
    await row.press("Enter");
    await expect(details).toBeVisible();
    await page.reload();
    await details.getByRole("button", { name: "Back to the list" }).click();
    await expect(row).toBeFocused();
    await expect(search).toHaveValue("stud");
    await expect(row).toHaveCount(1);
    await row.press("Enter");
    await expect(details).toBeVisible();
    await page.goBack();
    await expect(row).toBeFocused();
    await expect(page.getByRole("radio", { name: /Needs attention/ })).toBeInViewport();
    await search.clear();
    await expect(row).toHaveCount(2);
    await page.reload();
    await expect(list).toBeChecked();
    const group = "International development and support workstations";
    await page.getByRole("button", { name: "New group" }).click();
    await page.getByLabel("Group name").fill(group);
    await page.getByRole("checkbox", { name: "studio" }).check();
    await page.getByRole("button", { name: "Save group" }).click();
    const edit = page.getByRole("button", { name: `${group} · 1` });
    await expect(edit).toBeVisible();
    expect(await edit.evaluate((b) => b.getBoundingClientRect().right)).toBeLessThanOrEqual(360);
    await search.fill("support");
    await expect(row).toHaveCount(1);
    await expect(row).toContainText(group);
    await expect(row).toContainText("Gets no accounts");
    await expect(page.getByRole("radio", { name: "All 1", exact: true })).toBeChecked();
    await page.setViewportSize({ width: 320, height: 740 });
    await page.getByRole("radio", { name: "Map", exact: true }).check();
    const home = page.locator('[data-node="here"]');
    await expect(home).toContainText("Your home");
    await expect(home).toContainText("This computer");
    await expect
      .poll(() =>
        home.evaluate((node) => {
          const left = node.getBoundingClientRect().left;
          return Array.from(node.querySelectorAll(".dnet-tag")).every(
            (tag) => tag.getBoundingClientRect().left >= left,
          );
        }),
      )
      .toBe(true);
  } finally {
    await core.mgmt("DELETE", `/devices/${id}`);
  }
});

test("a phone follows a computer to its provider and back to filtered history", async ({ page }) => {
  const id = await linkStudio();
  const since = new Date(Date.now() - 3600000).toISOString();
  try {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.route("**/v0/management/devices/traffic", async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({
        response,
        json: {
          ...body,
          since,
          computers: body.computers.map((c: { computer: string }) =>
            c.computer === id
              ? {
                  ...c,
                  requests: 4,
                  hourly: [4],
                  uses: [{ provider: "test/local", requests: 4, failed: 2 }],
                }
              : c,
          ),
        },
      });
    });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Devices");
    await page.getByRole("button", { name: /1 computer with failures.*studio/ }).click();
    const details = page.getByLabel("Details: studio");
    const providers = details.getByRole("region", { name: "Providers" });
    const failed = providers.getByRole("link", { name: /2 failed requests from studio/ });
    await expect(failed).toBeInViewport();
    await providers.getByRole("button").press("Enter");
    const provider = page.getByRole("complementary", { name: /^Details:/ });
    await provider.getByRole("button", { name: "studio" }).press("Enter");
    await expect(details).toBeFocused();
    await failed.click();
    await expect(page.getByRole("heading", { level: 1, name: "Requests" })).toBeVisible();
    await expect(page).toHaveURL(
      `${core.base}/panel/#/requests?failed=1&provider=test%2Flocal&device=${id}&since=${encodeURIComponent(since)}`,
    );
    await page.goBack();
    await expect(details).toBeFocused();
    await page.goBack();
    await expect(page.locator(`[data-node="${id}"]`)).toBeFocused();

    await page.getByRole("radio", { name: "List", exact: true }).check();
    await page.getByRole("radio", { name: "Computers with failures 1" }).check();
    const row = page.getByRole("button", { name: /^studio/ });
    await row.press("Enter");
    await details.getByRole("link", { name: "See its usage" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Usage" })).toBeVisible();
    const traffic = Promise.withResolvers<void>();
    await page.route("**/v0/management/devices/traffic", async (route) => {
      await traffic.promise;
      await route.fallback();
    });
    try {
      await page.goBack();
      await expect(details).toBeFocused();
      await page.goBack();
      await expect(page.getByRole("radio", { name: /Computers with failures/ })).toBeChecked();
      await expect(row).toHaveCount(0);
    } finally {
      traffic.resolve();
    }
    await expect(row).toBeFocused();
  } finally {
    await core.mgmt("DELETE", `/devices/${id}`);
  }
});

test("Sharing compares a chosen account, keeps filters and focus on a phone, and hides names", async ({
  page,
}) => {
  const ids = ["sharing-a", "sharing-b"];
  const name = "Account for the regional development and support group";
  for (const id of ids) {
    const added = await core.mgmt<{ login: { id: string } }>("POST", "/accounts", {
      id,
      extension: "test/alpha",
      method: "api_key",
      input: { api_key: `ak-${crypto.randomUUID()}`, label: `${name} ${id}` },
    });
    expect(added.status).toBe(202);
    await expect
      .poll(
        async () =>
          (await core.mgmt<{ login: { state: string } }>("GET", `/logins/${added.body.login.id}`)).body.login
            .state,
      )
      .toBe("done");
  }
  try {
    const time = new Date().toISOString();
    const devices = Array.from({ length: 100 }, (_, i) => ({
      id: String(i + 1).padStart(32, "0"),
      name: `studio-${i + 1}`,
      linked_at: time,
      match: "one-two-three",
      online: true,
      since: time,
      group: i === 99 ? "Workstations" : undefined,
      limited_to: i === 99 ? ["sharing-b"] : ["sharing-a"],
    }));
    await page.route("**/v0/management/devices", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), devices } });
    });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Devices");
    await page.getByRole("radio", { name: "List", exact: true }).check();
    const online = page.getByRole("radio", { name: /^Online / });
    await online.check();
    await page.getByRole("radio", { name: "Sharing", exact: true }).check();
    const section = page.getByRole("region", { name: "Account sharing" });
    const picker = section.getByRole("combobox", { name: "Account" });
    await expect(section.getByRole("listitem")).toHaveCount(100);
    await page.setViewportSize({ width: 320, height: 740 });
    await section.getByRole("button", { name: "Compare accounts" }).click();
    const comparison = section.getByRole("button", { name: /sharing-b/ });
    await expect(comparison).toContainText("studio-100");
    await expect(section.getByRole("button", { name: /sharing-a/ })).toContainText("+94 more");
    expect(await comparison.evaluate((el) => el.getBoundingClientRect().right)).toBeLessThanOrEqual(320);
    await comparison.press("Enter");
    await expect(picker).toContainText("sharing-b");
    await picker.press("End");
    await picker.press("Enter");
    await expect(picker).toContainText("sharing-b");
    await expect(section).toContainText("1 of 100 set to receive it");
    const row = section.getByRole("button", { name: /^studio-100/ });
    expect(await picker.evaluate((el) => el.getBoundingClientRect().right)).toBeLessThanOrEqual(320);
    expect(await row.evaluate((el) => el.getBoundingClientRect().right)).toBeLessThanOrEqual(320);
    await section.getByRole("radio", { name: "To check 1", exact: true }).check();
    const search = section.getByRole("searchbox");
    await search.fill("Workstation");
    expect(new URL(page.url()).hash).toBe("#/devices?view=sharing");
    expect(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]))).not.toMatch(
      /Workstation|sharing-b/,
    );
    const origin = section.getByRole("link", { name: "Open account" });
    await origin.press("Enter");
    await expect(page.getByRole("region", { name: "Linked computers" })).toBeVisible();
    await page.goBack();
    await expect(picker).toContainText("sharing-b");
    await expect(search).toHaveValue("Workstation");
    await expect(section.getByRole("radio", { name: "To check 1", exact: true })).toBeChecked();
    await expect(origin).toBeFocused();
    await expect(origin).toBeInViewport();
    await page.keyboard.press("Tab");
    await expect(section.getByRole("button", { name: "How sharing is counted" })).toBeFocused();
    await goTo(page, "Usage");
    await page.goBack();
    await expect(search).toBeFocused();
    await page.getByRole("radio", { name: "List", exact: true }).check();
    await expect(online).toBeChecked();
    await expect(page.getByRole("searchbox")).toHaveValue("");
    await page.getByRole("radio", { name: "Sharing", exact: true }).check();
    await expect(search).toHaveValue("Workstation");
    await expect(section.getByRole("radio", { name: "To check 1", exact: true })).toBeChecked();
    await row.press("Enter");
    const detail = page.getByRole("complementary", { name: /studio-100/ });
    await expect(detail).toBeFocused();
    await goTo(page, "Usage");
    const accounts = Promise.withResolvers<void>();
    await page.route("**/v0/management/accounts", async (route) => {
      await accounts.promise;
      await route.continue();
    });
    try {
      await page.goBack();
      await expect(detail).toBeFocused();
      await page.goBack();
      await expect(page.getByText("Reading accounts…", { exact: false })).toBeVisible();
    } finally {
      accounts.resolve();
    }
    await expect(row).toBeFocused();
    await expect(row).toBeInViewport();
    await row.press("Enter");
    await page.getByRole("button", { name: "Back to sharing" }).click();
    await expect(row).toBeFocused();
    await expect(search).toHaveValue("Workstation");
    await expect(picker).toContainText("sharing-b");
    await expect(section.getByRole("radio", { name: "To check 1", exact: true })).toBeChecked();
    expect(new URL(page.url()).hash).toBe("#/devices?view=sharing");
    await page.setViewportSize({ width: 1280, height: 800 });
    await row.press("Enter");
    await expect(detail).toBeFocused();
    await picker.press("Home");
    await picker.press("Enter");
    await expect(picker).toContainText("sharing-a");
    await detail.getByRole("button", { name: "Close details" }).click();
    await expect(detail).toHaveCount(0);
    await expect(picker).toContainText("sharing-a");
    await expect(search).toHaveValue("");
    await picker.press("End");
    await picker.press("Enter");
    await search.fill("Workstation");
    await section.getByRole("radio", { name: "To check 1", exact: true }).check();
    await page.goForward();
    await expect(detail).toBeFocused();
    await expect(picker).toContainText("sharing-b");
    await page.goBack();
    await expect(row).toBeFocused();
    await expect(picker).toContainText("sharing-b");
    await expect(search).toHaveValue("Workstation");
    await expect(section.getByRole("radio", { name: "To check 1", exact: true })).toBeChecked();
    await goTo(page, "General");
    await page.getByRole("switch", { name: "Hide names" }).check();
    await closeSettings(page);
    await expect(search).toHaveValue("");
    await picker.click();
    await expect(section.getByRole("option")).toHaveCount(2);
    await expect(section).not.toContainText(/regional development|sharing-[ab]|studio-|Workstations/);
    await picker.press("Escape");
    expect((await core.mgmt("DELETE", "/accounts/sharing-b")).status).toBe(204);
    ids.pop();
    await expect(section.getByRole("status")).toContainText("The selected account is no longer available.");
    const openAccount = section.getByRole("link", { name: "Open account" });
    await expect(openAccount).toHaveCount(0);
    await goTo(page, "Usage");
    await page.goBack();
    await expect(section.getByRole("status")).toContainText("The selected account is no longer available.");
    await expect(openAccount).toHaveCount(0);
    await picker.press("End");
    await picker.press("Enter");
    await expect(openAccount).toHaveAttribute("href", "#/accounts/sharing-a");
    await expect(section).toContainText("99 of 100 set to receive it");
  } finally {
    await page.unrouteAll({ behavior: "wait" });
    for (const id of ids) await core.mgmt("DELETE", `/accounts/${id}`);
  }
});

test("computer searches stay with this core and privacy mode, including on Back", async ({ page }) => {
  const id = await linkStudio();
  try {
    await openPanel(page, core);
    await signIn(page, core);
    await page.goto(`${core.base}/panel/#/devices?find=studio`);
    const search = page.getByRole("searchbox", { name: "Computer, group or version" });
    await expect(search).toHaveValue("studio");
    await expect(page).toHaveURL(`${core.base}/panel/#/devices?view=list`);
    await goTo(page, "Usage");
    await page.goBack();
    await expect(search).toHaveValue("studio");
    await expect(search).toBeFocused();
    await goTo(page, "Usage");
    await page.reload();
    await expect(page.getByRole("heading", { name: "Usage", level: 1 })).toBeVisible();
    for (const name of ["Hide names", "Show names"]) {
      await page.keyboard.press("Control+k");
      await page.getByRole("combobox", { name: "Search pluxy" }).fill(name);
      await page.getByRole("option", { name, exact: true }).first().click();
    }
    await page.goBack();
    await expect(search).toHaveValue("");

    await search.fill("studio");
    await goTo(page, "Usage");
    await page.route("**/v0/management/link", async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), core_id: "e3".repeat(16) } });
    });
    await page.goBack();
    await expect(search).toHaveValue("");

    await search.fill("studio");
    await goTo(page, "General");
    await page.getByRole("switch", { name: "Hide names" }).check();
    await closeSettings(page);
    await expect(search).toHaveValue("");
    await page.goto(`${core.base}/panel/#/devices?find=studio`);
    await expect(page).toHaveURL(`${core.base}/panel/#/devices?view=list`);
    await expect(search).toHaveValue("");
    await search.fill("s***o");
    await expect(page.locator(".dlist-row")).toHaveCount(1);
    await expect(page.locator(".dlist-row")).toContainText("s***o");
  } finally {
    await page.unrouteAll({ behavior: "wait" });
    await core.mgmt("DELETE", `/devices/${id}`);
  }
});
