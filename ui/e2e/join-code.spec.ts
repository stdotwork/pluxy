import { expect, type Page, test } from "@playwright/test";
import { type Core, goTo, openPanel, settingsModal, signIn, useCore } from "./support";

const home = useCore();
const other = useCore();

async function openDevices(page: Page, core: Core) {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Devices");
  return settingsModal(page);
}

const dialogOf = (page: Page) => page.getByRole("dialog", { name: "Add a computer" });

async function shownCommand(page: Page): Promise<string> {
  const command = dialogOf(page).locator(".devices-command-line code").first();
  await expect(command).toHaveText(/^pluxy link pxj_[\w-]+$/);
  return (await command.textContent()) ?? "";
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
  await atHome.getByRole("button", { name: "Add a computer" }).click();
  const dialog = dialogOf(page);
  await expect(dialog.getByText(/only listens on this computer/)).toBeVisible();
  await dialog.getByLabel(/an address that leads to this pluxy/).fill(home.base);
  await dialog.getByRole("button", { name: "Make the command" }).click();
  const command = await shownCommand(page);
  const code = command.replace("pluxy link ", "");
  await expect(dialog.getByText(/This join code links one computer and ends in/)).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Copy the command" }).first()).toBeFocused();

  const second = await context.newPage();
  const atOther = await openDevices(second, other);
  await atOther.getByRole("button", { name: "Link to a home" }).click();
  await atOther.getByLabel("Your home's address or a join code").fill(command);
  await atOther.getByLabel("Name for this computer").fill("second");
  await atOther.getByRole("button", { name: "Link", exact: true }).click();
  await expect(atOther.getByRole("region", { name: "Your home" }).getByText("Online").first()).toBeVisible();

  await expect(dialog.getByText("second is linked.")).toBeVisible();
  await dialog.getByRole("button", { name: "Done" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.locator("body")).not.toContainText(code);
  expect(await kept(page)).not.toContain(code);
  expect(await kept(second)).not.toContain(code);
  const linked = await home.mgmt<{ devices: { name: string; code?: string }[] }>("GET", "/devices");
  expect(linked.body.devices.map((d) => [d.name, typeof d.code])).toEqual([["second", "string"]]);

  await atOther.getByRole("button", { name: "Unlink" }).click();
  await atOther.getByRole("button", { name: "Yes, unlink" }).click();
  await atOther.getByRole("button", { name: "Link to a home" }).click();
  await atOther.getByLabel("Your home's address or a join code").fill(code);
  await atOther.getByRole("button", { name: "Link", exact: true }).click();
  await expect(atOther.getByText("This join code is used up.", { exact: false })).toBeVisible();

  await atHome.getByRole("button", { name: "Add a computer" }).click();
  await dialog.getByLabel(/an address that leads to this pluxy/).fill(home.base);
  await dialog.getByRole("button", { name: "Make the command" }).click();
  const revoked = await shownCommand(page);
  expect(revoked).not.toBe(command);
  await dialog.getByRole("button", { name: "Done" }).click();
  await atHome.getByRole("button", { name: "Revoke" }).click();
  await atHome.getByRole("button", { name: "Yes, revoke" }).click();
  await expect(atHome.getByText("Join code for one computer")).toHaveCount(0);
  await atOther.getByLabel("Your home's address or a join code").fill(revoked);
  await atOther.getByRole("button", { name: "Link", exact: true }).click();
  await expect(atOther.getByText("This join code was revoked.", { exact: false })).toBeVisible();
});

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
      await modal.getByRole("button", { name: "Add a computer" }).focus();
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
      await expect(modal.getByRole("button", { name: "Add a computer" })).toBeFocused();
      await expect(modal.getByText("Join code for one computer")).toBeVisible();
      await modal.getByRole("button", { name: "Stop and end the join code" }).click();
      await expect(modal.getByText("Let your other computers link to this pluxy")).toBeVisible();
    });
  }
}
