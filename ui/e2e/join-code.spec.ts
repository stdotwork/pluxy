import { chmod, stat } from "node:fs/promises";
import { connect, createServer, type Socket } from "node:net";
import { dirname, join } from "node:path";
import { expect, type Locator, type Page, test } from "@playwright/test";
import { type Core, freePort, goTo, openPanel, signIn, useCore } from "./support";

const home = useCore();
const other = useCore();

async function openDevices(page: Page, core: Core) {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  return page.locator("body");
}

const addInHeader = (page: Page) =>
  page.locator('[data-part="header-actions"]').getByRole("button", { name: "Add a computer", exact: true });

const addIn = (page: Page) =>
  (page.viewportSize()?.width ?? 1280) < 700
    ? page.locator('[data-node="add"]')
    : page.getByRole("button", { name: "Add a computer" });

const dialogOf = (page: Page) => page.getByRole("complementary", { name: "Add a computer" });

async function shownCommand(page: Page): Promise<string> {
  const command = dialogOf(page).locator(".devices-command-line code").first();
  await expect(command).toHaveText(/^pluxy link pxj_[\w-]+$/);
  return (await command.textContent()) ?? "";
}

async function commandAt(dialog: Locator, address: string) {
  await dialog.getByText("Another way, such as a reverse proxy").click();
  await dialog.getByLabel(/an address that leads to this pluxy/i).fill(address);
  await dialog.getByRole("button", { name: "Make the command" }).click();
}

const kept = (page: Page) =>
  page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }, location.href]));

test.afterEach(async () => {
  await other.mgmt("DELETE", "/link");
  await home.mgmt("DELETE", "/devices/linking");
  const { body } = await home.mgmt<{ devices: { id: string }[] }>("GET", "/devices");
  for (const d of body.devices) await home.mgmt("DELETE", `/devices/${d.id}`);
});

test("a join code made in one panel links another pluxy from its own panel, once", async ({
  page,
  context,
}) => {
  const atHome = await openDevices(page, home);
  await addIn(page).click();
  const dialog = dialogOf(page);
  await expect(dialog.getByRole("button", { name: "Use your local network" })).toBeVisible();
  await commandAt(dialog, home.base);
  const command = await shownCommand(page);
  const code = command.replace("pluxy link ", "");
  await expect(dialog.getByText(/This join code links one computer and ends in/)).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Copy the command" }).first()).toBeFocused();

  const second = await context.newPage();
  const atOther = await openDevices(second, other);
  await atOther.getByRole("button", { name: "Link to your home" }).click();
  await atOther.getByLabel("Join code or address").fill(command);
  await atOther.getByLabel("Name for this computer").fill("second");
  await atOther.getByRole("button", { name: "Link", exact: true }).click();
  await expect(atOther.locator('[data-node="home"]')).toBeVisible();

  await expect(dialog.getByText("second is linked.")).toBeVisible();
  await dialog.getByRole("button", { name: "Done" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText(code);
  expect(await kept(page)).not.toContain(code);
  expect(await kept(second)).not.toContain(code);
  const linked = await home.mgmt<{ devices: { name: string; code?: string }[] }>("GET", "/devices");
  expect(linked.body.devices.map((d) => [d.name, typeof d.code])).toEqual([["second", "string"]]);

  await atOther.locator('[data-node="home"]').click();
  await atOther.getByRole("button", { name: "Unlink" }).click();
  await atOther.getByRole("button", { name: "Yes, unlink" }).click();
  await atOther.getByRole("button", { name: "Link to your home" }).click();
  await atOther.getByLabel("Join code or address").fill(code);
  await atOther.getByRole("button", { name: "Link", exact: true }).click();
  await expect(atOther.getByText("This join code no longer works.", { exact: false })).toBeVisible();

  await addIn(page).click();
  await commandAt(dialog, home.base);
  const revoked = await shownCommand(page);
  expect(revoked).not.toBe(command);
  await dialog.getByRole("button", { name: "Close", exact: true }).click();
  await atHome.getByRole("button", { name: "Revoke" }).click();
  await atHome.getByRole("button", { name: "Yes, revoke" }).click();
  await expect(atHome.getByText("Join code for one computer")).toHaveCount(0);
  await atOther.getByLabel("Join code or address").fill(revoked);
  await atOther.getByRole("button", { name: "Link", exact: true }).click();
  await expect(atOther.getByText("This join code was revoked.", { exact: false })).toBeVisible();
});

const joinCode = async (computers: number, address = home.base) => {
  const made = await home.mgmt<{ join: string }>("POST", "/devices/codes", { computers, address });
  return made.body.join;
};

const codesOut = async () => {
  const { body } = await home.mgmt<{ codes: { computers: number; joined: number }[] }>("GET", "/devices");
  return body.codes.map((c) => [c.computers, c.joined]);
};

const linkState = async () => (await other.mgmt<{ state: string }>("GET", "/link")).body.state;

async function makeCommand(page: Page) {
  const modal = await openDevices(page, home);
  await addIn(page).click();
  const dialog = dialogOf(page);
  await commandAt(dialog, home.base);
  return { modal, dialog, command: await shownCommand(page) };
}

async function slowWay(target: string) {
  const { hostname, port } = new URL(target);
  const held: (() => void)[] = [];
  const open = new Set<Socket>();
  let slow = true;
  const server = createServer((from) => {
    from.pause();
    const pass = () => {
      const to = connect(Number(port), hostname);
      for (const [a, b] of [
        [from, to],
        [to, from],
      ] as const) {
        open.add(a);
        a.on("error", () => b.destroy());
        a.on("close", () => {
          open.delete(a);
          b.destroy();
        });
        a.pipe(b);
      }
    };
    if (slow) held.push(pass);
    else pass();
  });
  await new Promise<void>((ready) => server.listen(0, "127.0.0.1", ready));
  const at = server.address();
  if (!at || typeof at === "string") throw new Error("the slow way has no port");
  return {
    address: `http://127.0.0.1:${at.port}`,
    asked: () => held.length,
    answer() {
      slow = false;
      for (const pass of held.splice(0)) pass();
    },
    close() {
      server.close();
      for (const s of open) s.destroy();
    },
  };
}

async function tabToAdd(page: Page, key: "Tab" | "Shift+Tab" = "Tab") {
  const add = addIn(page);
  if ((await add.getAttribute("tabindex")) !== "-1") return tabTo(page, add, key);
  await tabTo(page, page.locator('[data-part="devices-map"] [tabindex="0"]'), key);
  await page.keyboard.press("End");
  await expect(add).toBeFocused();
}

async function tabTo(page: Page, target: ReturnType<typeof dialogOf>, key: "Tab" | "Shift+Tab" = "Tab") {
  const reached = () => target.evaluate((el) => el === document.activeElement);
  for (let i = 0; i < 80 && !(await reached()); i++) await page.keyboard.press(key);
  await expect(target).toBeFocused();
}

const SIZES = [
  { width: 390, height: 844 },
  { width: 1280, height: 900 },
];

for (const size of SIZES) {
  test.describe(`at ${size.width}px wide`, () => {
    test.use({ viewport: size });

    test("by keyboard, a request answered before any code is made is confirmed and keeps the focus", async ({
      page,
    }) => {
      const modal = await openDevices(page, home);
      const askAs = async (name: string) => {
        await home.mgmt("POST", "/devices/linking", {});
        expect((await other.mgmt("POST", "/link", { address: home.base, name })).status).toBe(202);
      };
      const dialog = dialogOf(page);
      const address = dialog.getByRole("button", { name: "Use your local network" });
      await askAs("desk");
      await expect(modal.getByRole("article", { name: "Link request from desk" })).toBeVisible();
      await tabToAdd(page);
      await page.keyboard.press("Enter");
      await expect(dialog.getByRole("button", { name: "Approve" })).toBeFocused();
      await tabTo(page, dialog.getByRole("button", { name: "Decline" }));
      await page.keyboard.press("Enter");
      await expect(dialog.getByRole("article")).toHaveCount(0);
      await expect(address).toBeFocused();

      await askAs("laptop");
      await expect(dialog.getByRole("article", { name: "Link request from laptop" })).toBeVisible();
      await tabTo(page, dialog.getByRole("button", { name: "Approve" }), "Shift+Tab");
      await page.keyboard.press("Enter");
      await expect(dialog.getByRole("status").getByText("laptop is linked.")).toBeVisible();
      await expect(dialog.getByRole("button", { name: "Done" })).toBeFocused();
      expect(await codesOut()).toEqual([]);

      await page.keyboard.press("Tab");
      await expect(dialog.getByRole("button", { name: "Add another" })).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(address).toBeFocused();
      await expect(dialog.getByText("laptop is linked.")).toHaveCount(0);
      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
      await expect(addInHeader(page)).toBeFocused();
    });

    test("by keyboard, a control on the page that goes away with its row hands the focus to Add a computer", async ({
      page,
    }) => {
      const modal = await openDevices(page, home);
      const add = addInHeader(page);
      const answer = async (name: string, press: "Approve" | "Decline") => {
        await home.mgmt("POST", "/devices/linking", {});
        expect((await other.mgmt("POST", "/link", { address: home.base, name })).status).toBe(202);
        const row = modal.getByRole("article", { name: `Link request from ${name}` });
        await expect(row).toBeVisible();
        await tabTo(page, row.getByRole("button", { name: press }), "Shift+Tab");
        await page.keyboard.press("Enter");
        await expect(row).toHaveCount(0);
        await expect(add).toBeFocused();
      };
      await tabToAdd(page);
      await answer("desk", "Decline");
      expect(await linkState()).toBe("none");
      const stop = async () => {
        await tabTo(page, modal.getByRole("button", { name: "Stop", exact: true }), "Shift+Tab");
        await page.keyboard.press("Enter");
        await expect(modal.getByText("Taking link requests")).toHaveCount(0);
        await expect(add).toBeFocused();
      };
      await stop();
      await answer("laptop", "Approve");
      await expect(modal.getByRole("button", { name: /^laptop/ })).toBeVisible();
      expect(await linkState()).toBe("linked");

      await joinCode(2);
      await tabTo(page, modal.getByRole("button", { name: "Revoke" }), "Shift+Tab");
      await page.keyboard.press("Enter");
      await tabTo(page, modal.getByRole("button", { name: "Yes, revoke" }), "Shift+Tab");
      await page.keyboard.press("Enter");
      await expect(modal.getByText("Join code for 2 computers")).toHaveCount(0);
      await expect(add).toBeFocused();

      await stop();
    });

    test("by keyboard, linking shows its whole progress message and then a whole focus ring", async ({
      page,
    }) => {
      const way = await slowWay(home.base);
      try {
        const modal = await openDevices(page, other);
        const code = await joinCode(1, way.address);
        await tabTo(page, modal.getByRole("button", { name: "Link to your home" }));
        await page.keyboard.press("Enter");
        await tabTo(page, modal.getByLabel("Join code or address"));
        await page.keyboard.type(code);
        await page.keyboard.press("Enter");
        await expect.poll(way.asked).toBeGreaterThan(0);
        await expect(modal.getByText(/^Linking…/)).toBeInViewport({ ratio: 1 });

        way.answer();
        const pair = modal.locator('[data-node="home"]');
        await expect(pair).toBeFocused();
        const ring = await pair.evaluate((el) => {
          const style = getComputedStyle(el);
          const card = el.closest("main")?.getBoundingClientRect();
          if (!card) throw new Error("no page");
          const box = el.getBoundingClientRect();
          const reach = Number.parseFloat(style.outlineWidth) + Number.parseFloat(style.outlineOffset);
          return {
            shown: el.matches(":focus-visible") && style.outlineStyle !== "none",
            inside:
              box.left - reach >= card.left && box.right + reach <= card.right && box.top - reach >= card.top,
          };
        });
        expect(ring).toEqual({ shown: true, inside: true });
      } finally {
        way.close();
      }
    });

    test("opening the form has the field focused before the next key arrives", async ({ page }) => {
      const modal = await openDevices(page, other);
      const opener = modal.getByRole("button", { name: "Link to your home" });
      await expect(opener).toBeVisible();
      const focusedBeforePaint = await opener.evaluate(async (el: HTMLElement) => {
        el.click();
        await new Promise((painted) => requestAnimationFrame(painted));
        return document.activeElement?.closest("label")?.textContent ?? "";
      });
      expect(focusedBeforePaint).toContain("Join code or address");
    });

    test("with no way to look for homes, the code comes first and the reason waits in Details", async ({
      page,
    }) => {
      const modal = await openDevices(page, other);
      await tabTo(page, modal.getByRole("button", { name: "Link to your home" }));
      await page.keyboard.press("Enter");
      const field = modal.getByLabel("Join code or address");
      await expect(field).toBeFocused();
      await expect(modal.getByText(/^pluxy cannot look for homes from this computer/)).toBeVisible();
      await expect(field).toBeInViewport({ ratio: 1 });
      await expect(modal.getByRole("button", { name: "Ask to link" })).toBeInViewport({ ratio: 1 });
      const reason = modal.locator("details", { hasText: "PLUXY_TAILSCALE" });
      await expect(reason).toHaveJSProperty("open", false);

      const again = modal.getByRole("button", { name: "Look again" });
      await tabTo(page, again);
      await page.keyboard.press("Enter");
      await expect(modal.getByText(/^pluxy cannot look for homes from this computer/)).toBeVisible();
      await expect(again).toBeFocused();
      await tabTo(page, modal.getByText("Details", { exact: true }), "Shift+Tab");
      await page.keyboard.press("Enter");
      await expect(reason).toHaveJSProperty("open", true);

      await tabTo(page, modal.getByRole("button", { name: "Ask to link" }), "Shift+Tab");
      await page.keyboard.press("Enter");
      await expect(modal.getByRole("alert")).toHaveText("Paste a join code or address.");
      await expect(field).toBeFocused();
      await page.keyboard.type("http://203.0.113.5:7589");
      await page.keyboard.press("Enter");
      await expect(modal.getByText(/^That address is not on your local network/)).toBeVisible();
      await field.press("ControlOrMeta+a");
      await page.keyboard.type(`pluxy link ${await joinCode(1)}`);
      await page.keyboard.press("Enter");
      await expect(modal.locator('[data-node="home"]')).toBeFocused();
      expect(await linkState()).toBe("linked");
    });

    test("by keyboard, a nearby home is picked, asked, declined, asked again and approved", async ({
      page,
    }) => {
      await page.route("**/v0/management/link/homes", (route) =>
        route.fulfill({
          json: {
            homes: [
              {
                core_id: "a1".repeat(16),
                name: "attic",
                machine: "attic",
                address: home.base,
                link: "open",
                method: "tailscale",
                method_label: "Tailscale",
                duplicate_id: false,
              },
            ],
            online: 1,
            checked: 1,
            unanswered: 0,
            complete: true,
          },
        }),
      );
      await home.mgmt("POST", "/devices/linking", {});
      const modal = await openDevices(page, other);
      const opener = modal.getByRole("button", { name: "Link to your home" });
      const waiting = modal.getByText(/^Waiting for .* to approve$/);
      const ask = async () => {
        await page.keyboard.press("Enter");
        await tabTo(page, modal.getByRole("button", { name: /^attic/ }));
        await page.keyboard.press("Enter");
        await expect(modal.getByLabel("Join code or address")).toHaveValue(home.base);
        await expect(modal.getByRole("button", { name: "Ask to link" })).toBeFocused();
        await expect(modal.getByRole("button", { name: "Ask to link" })).toBeInViewport({ ratio: 1 });
        await page.keyboard.press("Enter");
        await expect(waiting).toBeFocused();
        const lines = await modal.locator(".devices-match").evaluate((el) => {
          const text = el.firstChild;
          if (!text) throw new Error("missing match words");
          return Array.from((text.textContent ?? "").matchAll(/[^-]+/g), (word) => {
            const range = document.createRange();
            range.setStart(text, word.index);
            range.setEnd(text, word.index + word[0].length);
            return range.getClientRects().length;
          });
        });
        expect(lines).toEqual([1, 1, 1]);
        const { body } = await home.mgmt<{ requests: { id: string }[] }>("GET", "/devices");
        return body.requests[0]?.id;
      };
      await tabTo(page, opener);
      await home.mgmt("POST", `/devices/requests/${await ask()}/decline`);
      await expect(modal.getByText(/declined the link request/)).toBeVisible();
      await expect(opener).toBeFocused();

      await home.mgmt("POST", `/devices/requests/${await ask()}/approve`);
      await expect(modal.locator('[data-node="home"]')).toBeFocused();
      expect(await linkState()).toBe("linked");
    });

    test("a computer that joins with another code leaves the command on screen, and it still links", async ({
      page,
    }) => {
      const { dialog, command } = await makeCommand(page);
      const rollout = await joinCode(30);
      expect((await other.mgmt("POST", "/link", { address: rollout, name: "rollout-7" })).status).toBe(200);
      await expect(page.locator(".devices")).toContainText("rollout-7");
      expect(await shownCommand(page)).toBe(command);
      await expect(dialog.getByText("rollout-7 is linked.")).toHaveCount(0);

      await other.mgmt("DELETE", "/link");
      const join = command.replace("pluxy link ", "");
      expect((await other.mgmt("POST", "/link", { address: join, name: "laptop" })).status).toBe(200);
      await expect(dialog.getByText("laptop is linked.")).toBeVisible();
      await expect(dialog.getByRole("button", { name: "Done" })).toBeFocused();
    });

    test("approving a request keeps the unused command, and Add another shows it again", async ({ page }) => {
      const { dialog, command } = await makeCommand(page);
      await other.mgmt("POST", "/link", { address: home.base, name: "desk" });
      await dialog.getByRole("button", { name: "Approve" }).click();
      await expect(dialog.getByText("desk is linked.")).toBeVisible();
      await expect(dialog.getByText(/one computer you made here still works/)).toBeVisible();

      await dialog.getByRole("button", { name: "Add another" }).click();
      expect(await shownCommand(page)).toBe(command);
      await expect(dialog.getByRole("button", { name: "Copy the command" }).first()).toBeFocused();
      expect(await codesOut()).toEqual([[1, 0]]);
    });

    test("changing to several computers says the first command still works, and revokes it only when asked", async ({
      page,
    }) => {
      const { dialog, command } = await makeCommand(page);
      await dialog.getByRole("button", { name: "Several computers" }).click();
      await dialog.getByRole("button", { name: "Make the command" }).click();
      await expect(dialog.getByText(/links 2 computers/)).toBeVisible();
      const several = await shownCommand(page);
      expect(several).not.toBe(command);
      expect(await codesOut()).toEqual([
        [1, 0],
        [2, 0],
      ]);
      await expect(dialog.getByText(/one computer you made here still works/)).toBeVisible();
      await dialog.getByRole("button", { name: "Revoke" }).click();
      await dialog.getByRole("button", { name: "Yes, revoke" }).click();
      await expect(dialog.getByText(/one computer you made here still works/)).toHaveCount(0);
      expect(await codesOut()).toEqual([[2, 0]]);
      expect(await shownCommand(page)).toBe(several);
      await expect(dialog.getByRole("button", { name: "Copy the command" }).first()).toBeFocused();
    });

    test("while a slow home is asked, linking says so and offers no Cancel it cannot keep", async ({
      page,
    }) => {
      const way = await slowWay(home.base);
      try {
        const modal = await openDevices(page, other);
        await modal.getByRole("button", { name: "Link to your home" }).click();
        const field = modal.getByLabel("Join code or address");
        await field.fill(await joinCode(1, way.address));
        await modal.getByRole("button", { name: "Link", exact: true }).click();
        await expect.poll(way.asked).toBeGreaterThan(0);
        const cancel = modal.getByRole("button", { name: "Cancel" });
        await expect(cancel).toBeDisabled();
        await expect(modal.getByText(/^Linking…/)).toBeVisible();
        await expect(modal.getByText(/^Linking…/)).toBeInViewport({ ratio: 1, timeout: 2000 });
        await expect(field).not.toBeEditable();
        expect(await linkState()).toBe("none");

        let readAgain = () => {};
        const held = new Promise<void>((resolve) => {
          readAgain = resolve;
        });
        await page.route("**/v0/management/devices", async (route) => {
          await held;
          await route.continue();
        });
        const answered = page.waitForResponse(
          (r) => r.request().method() === "POST" && r.url().endsWith("/v0/management/link"),
        );
        way.answer();
        expect((await answered).status()).toBe(200);
        await page.evaluate(() => new Promise((painted) => setTimeout(painted, 200)));
        await expect(cancel).toBeDisabled();
        readAgain();
        await expect(modal.locator('[data-node="home"]')).toBeVisible();
        await expect(modal.locator('[data-node="home"]')).toBeFocused();
        expect(await linkState()).toBe("linked");
      } finally {
        way.close();
      }
    });

    test("a slow request to link can be cancelled once your home has it, and a failed one tried again", async ({
      page,
    }) => {
      const way = await slowWay(home.base);
      try {
        const modal = await openDevices(page, other);
        await modal.getByRole("button", { name: "Link to your home" }).click();
        const field = modal.getByLabel("Join code or address");
        await field.fill(way.address);
        await field.press("Enter");
        await expect.poll(way.asked).toBeGreaterThan(0);
        const cancel = modal.getByRole("button", { name: "Cancel" });
        await expect(cancel).toBeDisabled();
        await expect(modal.getByText(/^Asking your home…/)).toBeVisible();
        way.answer();
        await expect(modal.getByRole("alert")).toContainText("not taking link requests now");
        await expect(field).toBeFocused();
        await expect(field).toBeEditable();
        await expect(cancel).toBeEnabled();

        await home.mgmt("POST", "/devices/linking", {});
        await field.press("Enter");
        await expect(modal.getByText(/^Waiting for .* to approve$/)).toBeFocused();
        await modal.getByRole("button", { name: "Cancel request" }).click();
        await expect(modal.getByRole("button", { name: "Link to your home" })).toBeVisible();
        expect(await linkState()).toBe("none");

        await modal.getByRole("button", { name: "Link to your home" }).click();
        await modal.getByRole("button", { name: "Cancel" }).click();
        await expect(modal.getByRole("button", { name: "Link to your home" })).toBeFocused();
      } finally {
        way.close();
      }
    });

    test("Devices left and opened again while a slow home is asked says it is linking, then that it linked", async ({
      page,
    }) => {
      const way = await slowWay(home.base);
      try {
        const modal = await openDevices(page, other);
        const code = await joinCode(1, way.address);
        await modal.getByRole("button", { name: "Link to your home" }).click();
        await modal.getByLabel("Join code or address").fill(code);
        await modal.getByRole("button", { name: "Link", exact: true }).click();
        await expect.poll(way.asked).toBeGreaterThan(0);
        await goTo(page, "Overview");
        await goTo(page, "Devices");

        const underWay = modal.getByText(/^Linking with a join code, started .* has not answered yet\.$/);
        await expect(underWay).toBeVisible();
        await expect(modal.getByRole("button", { name: "Link to your home" })).toHaveCount(0);
        await expect(page.locator("body")).not.toContainText(code);
        expect((await other.mgmt("DELETE", "/link")).status).toBe(409);
        await expect(addIn(page)).toHaveCount(0);
        await expect(underWay).toBeVisible();

        way.answer();
        await expect(modal.locator('[data-node="home"]')).toBeVisible();
        expect(await linkState()).toBe("linked");
      } finally {
        way.close();
      }
    });

    test("by keyboard, a try that failed says so plainly later, with core's own words in Details, and a retry links", async ({
      page,
    }) => {
      const nobody = `http://127.0.0.1:${freePort()}`;
      expect((await other.mgmt("POST", "/link", { address: nobody })).status).toBe(502);
      const modal = await openDevices(page, other);
      const notice = modal.getByText(/^Linking to .* failed .*pluxy on it does not\./);
      await expect(notice).toBeInViewport({ ratio: 1 });
      const details = notice.locator("details");
      await expect(details).toHaveJSProperty("open", false);
      await expect(details).toContainText("a connection was refused");
      await tabTo(page, notice.getByText("Details", { exact: true }));
      await page.keyboard.press("Enter");
      await expect(details).toHaveJSProperty("open", true);
      const wide = await notice.evaluate((el) => el.scrollWidth > el.clientWidth);
      expect(wide).toBe(false);

      await tabTo(page, modal.getByRole("button", { name: "Link to your home" }), "Shift+Tab");
      await page.keyboard.press("Enter");
      await expect(modal.getByLabel("Join code or address")).toBeFocused();
      await expect(notice).toHaveCount(0);
      await page.keyboard.type(await joinCode(1));
      await page.keyboard.press("Enter");
      await expect(modal.locator('[data-node="home"]')).toBeFocused();
      expect(await linkState()).toBe("linked");
    });

    test("by keyboard, a link that fails once your home approved it says so plainly, and asking again links", async ({
      page,
    }) => {
      const modal = await openDevices(page, other);
      const opener = modal.getByRole("button", { name: "Link to your home" });
      const waiting = modal.getByText(/^Waiting for .* to approve$/);
      const approve = async () => {
        await expect(waiting).toBeFocused();
        const { body } = await home.mgmt<{ requests: { id: string }[] }>("GET", "/devices");
        const id = body.requests[0]?.id;
        expect((await home.mgmt("POST", `/devices/requests/${id}/approve`)).status).toBe(200);
      };
      const ask = async () => {
        await page.keyboard.press("Enter");
        await page.keyboard.type(home.base);
        await page.keyboard.press("Enter");
      };
      await home.mgmt("POST", "/devices/linking", {});
      await tabTo(page, opener);
      const state = join(dirname(other.config), "state");
      const { mode } = await stat(state);
      const notice = modal.getByText(
        /^Linking to .* failed .*Your home approved it, but this pluxy could not save the link\./,
      );
      try {
        await ask();
        await expect(waiting).toBeFocused();
        await chmod(state, 0o500);
        await approve();
        await expect(notice).toBeInViewport({ ratio: 1 });
      } finally {
        await chmod(state, mode);
      }
      await expect(opener).toBeFocused();
      const details = notice.locator("details");
      await expect(details).toHaveJSProperty("open", false);
      await expect(details).toContainText("permission denied");
      await tabTo(page, notice.getByText("Details", { exact: true }), "Shift+Tab");
      await page.keyboard.press("Enter");
      await expect(details).toHaveJSProperty("open", true);
      expect(await notice.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(false);

      await tabTo(page, opener);
      await ask();
      await approve();
      await expect(modal.locator('[data-node="home"]')).toBeFocused();
      expect(await linkState()).toBe("linked");
    });

    test("Add a computer opened before this pluxy began to link says why it makes no code", async ({
      page,
    }) => {
      const way = await slowWay(home.base);
      try {
        await openDevices(page, other);
        await addIn(page).click();
        const dialog = dialogOf(page);
        await dialog.getByText("Another way, such as a reverse proxy").click();
        await dialog.getByLabel(/an address that leads to this pluxy/i).fill(other.base);
        const linking = other.mgmt("POST", "/link", { address: await joinCode(1, way.address) });
        await expect.poll(way.asked).toBeGreaterThan(0);
        await dialog.getByRole("button", { name: "Make the command" }).click();
        await expect(dialog.getByRole("alert")).toContainText("asking a home to link right now");
        await expect(dialog.getByRole("alert")).not.toContainText("pluxy unlink");
        way.answer();
        expect((await linking).status).toBe(200);
      } finally {
        way.close();
      }
    });

    test("a part of a join code is nowhere after a try and a reload", async ({ page }) => {
      const bare = (await joinCode(1)).replace("pxj_", "");
      const middle = bare.slice(24, 40);
      const modal = await openDevices(page, other);
      const field = modal.getByLabel("Join code or address");
      const showsPiece = async () => {
        const status = JSON.stringify((await other.mgmt("GET", "/link")).body);
        const seen = (await page.locator("body").textContent()) + status + (await kept(page));
        return seen.toLowerCase().includes(middle.toLowerCase());
      };
      for (const [typed, says] of [
        [bare.slice(0, 60), /part of a join code/],
        [bare.slice(20), /part of a join code/],
        [`xj_${bare.slice(0, 44)}`, /part of a join code/],
        [bare.slice(0, 44), /type the name in small letters/],
        [`${middle}.invalid`, /Nothing answered at that address/],
      ] as const) {
        await modal.getByRole("button", { name: "Link to your home" }).click();
        await field.fill(typed);
        await field.press("Enter");
        await expect(modal.getByRole("alert")).toContainText(says);
        expect(await showsPiece()).toBe(false);
        await page.reload();
        await expect(modal.getByRole("button", { name: "Link to your home" })).toBeVisible();
        expect(await showsPiece()).toBe(false);
      }
    });

    test("a slow home given by name is not said to be a join code or an address", async ({ page }) => {
      const way = await slowWay(home.base);
      try {
        const modal = await openDevices(page, other);
        await modal.getByRole("button", { name: "Link to your home" }).click();
        await modal.getByLabel("Join code or address").fill(way.address.replace("127.0.0.1", "localhost"));
        await modal.getByRole("button", { name: "Ask to link" }).click();
        await expect.poll(way.asked).toBeGreaterThan(0);
        await goTo(page, "Overview");
        await goTo(page, "Devices");
        await expect(
          modal.getByText(/^Linking to the address you gave, started .* has not answered yet/),
        ).toBeVisible();
        await expect(modal.getByText("localhost")).toHaveCount(0);
        way.answer();
        await expect(modal.getByText(/is not taking link requests/)).toBeVisible();
        await expect(modal.getByText("localhost")).toHaveCount(0);
      } finally {
        way.close();
      }
    });

    test("a page reloaded while a slow home is asked says why linking stopped, and the same code links", async ({
      page,
    }) => {
      const way = await slowWay(home.base);
      try {
        const modal = await openDevices(page, other);
        const code = await joinCode(1, way.address);
        const field = modal.getByLabel("Join code or address");
        await modal.getByRole("button", { name: "Link to your home" }).click();
        await field.fill(code);
        await modal.getByRole("button", { name: "Link", exact: true }).click();
        await expect.poll(way.asked).toBeGreaterThan(0);
        await page.reload();
        const stopped = modal.getByText(/^Linking failed .* closed before your home answered\. Link again/);
        await expect(stopped).toBeInViewport({ ratio: 1 });
        await expect(stopped.getByText("Details")).toHaveCount(0);

        way.answer();
        await modal.getByRole("button", { name: "Link to your home" }).click();
        await field.fill(code);
        await modal.getByRole("button", { name: "Link", exact: true }).click();
        await expect(modal.locator('[data-node="home"]')).toBeVisible();
      } finally {
        way.close();
      }
    });
  });
}

for (const scheme of ["light", "dark"] as const) {
  for (const width of [390, 1280]) {
    test(`Add a computer shows the command first, fits and closes by keyboard at ${width}px wide, ${scheme}`, async ({
      page,
    }) => {
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width, height: 900 });
      await page.route("**/v0/management/devices", async (route) => {
        const reply = await route.fetch();
        const addresses = [{ url: home.base, kind: "home" }];
        await route.fulfill({
          response: reply,
          json: { ...(await reply.json()), addresses, reachable: true, why: undefined },
        });
      });
      await page.route("**/v0/management/devices/codes", (route) =>
        route.continue({ postData: { ...route.request().postDataJSON(), address: home.base } }),
      );
      const modal = await openDevices(page, home);
      await addIn(page).focus();
      await page.keyboard.press("Enter");
      const dialog = dialogOf(page);
      await shownCommand(page);
      await expect(dialog.getByRole("button", { name: "Copy the command" }).first()).toBeFocused();
      await expect(dialog.getByRole("spinbutton")).toHaveCount(0);

      const fits = () =>
        dialog.evaluate((el) => {
          const box = el.getBoundingClientRect();
          return {
            inside: box.left >= 0 && box.right <= innerWidth,
            wide: [...el.querySelectorAll("*")]
              .filter((n) => {
                const r = n.getBoundingClientRect();
                return r.width > 0 && r.right > box.right + 0.5;
              })
              .map((n) => `${n.tagName}.${n.className}`),
          };
        });
      expect(await fits()).toEqual({ inside: true, wide: [] });
      await dialog.getByRole("button", { name: "Several computers" }).click();
      await expect(dialog.getByRole("spinbutton", { name: "Computers" })).toBeFocused();
      expect(await fits()).toEqual({ inside: true, wide: [] });

      await page.keyboard.press("Escape");
      await expect(dialog).toHaveCount(0);
      await expect(modal).toBeVisible();
      await expect(addInHeader(page)).toBeFocused();
      await expect(modal.getByText("Join code for one computer")).toBeVisible();
      await page.unrouteAll({ behavior: "wait" });
      await modal.getByRole("button", { name: "Stop and end the join code" }).click();
      await expect(addIn(page)).toBeVisible();
    });
  }
}

test("a failed link and its retry button are in view after unlinking on a small phone", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 740 });
  expect((await other.mgmt("POST", "/link", { address: await joinCode(1) })).status).toBe(200);
  await other.mgmt("DELETE", "/link");
  const address = `http://127.0.0.1:${freePort()}`;
  expect((await other.mgmt("POST", "/link", { address })).status).toBe(502);
  const devices = await openDevices(page, other);
  await expect(devices.getByText(/^This pluxy was unlinked from/)).toBeVisible();
  await expect(devices.getByText(/^Linking to .* failed .*pluxy on it does not\./)).toBeInViewport({
    ratio: 1,
  });
  await expect(devices.getByRole("button", { name: "Link to your home" })).toBeInViewport({ ratio: 1 });
});
