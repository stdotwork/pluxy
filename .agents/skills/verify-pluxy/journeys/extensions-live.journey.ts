import { type Journey, mainNav, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const pluxy = (...args: string[]) => {
    const { exit, out } = core.cli(...args);
    note(`pluxy ${args.join(" ")} -> exit ${exit}: ${out}`);
    if (exit !== 0) throw new Error(`pluxy ${args.join(" ")} exited ${exit}`);
  };

  await step("sign-in", () => signIn(j));
  await mainNav(page).getByRole("link", { name: "Extensions", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Extensions" })).toBeVisible();
  const tab = (name: string) => page.getByRole("tab", { name: new RegExp(`^${name}`) });
  const installed = page.getByRole("region", { name: /^Installed/ });
  const row = (title: string) =>
    installed.getByRole("listitem").filter({ has: page.getByRole("link", { name: new RegExp(`^${title} test`) }) });
  const beta = row("Beta");
  const alpha = row("Alpha");
  const sidebarPages = mainNav(page).getByRole("group", { name: "From extensions" });
  await expect(beta).toContainText("Turned off");

  await page.evaluate(() => {
    (window as unknown as { sameDocument: boolean }).sameDocument = true;
  });
  const start = page.url().split("#")[0];
  const navigations: string[] = [];
  page.on("framenavigated", (f) => {
    if (f === page.mainFrame() && f.url().split("#")[0] !== start) navigations.push(f.url());
  });
  const registry = (await core.mgmt("GET", "/registries")).body.registries.find((r: any) =>
    r.packages?.some((p: any) => p.id === "test/beta"),
  )?.name;
  expect(registry).toBeDefined();

  await step("start", async () => {
    note(`sidebar group before: ${(await sidebarPages.innerText().catch(() => "(none)")).replace(/\n/g, " | ")}`);
  });

  await step("cli-enable-beta", async () => {
    pluxy("ext", "enable", "test/beta");
    await expect(beta).not.toContainText("Turned off");
    await expect(beta).toBeVisible();
  });
  await step("cli-disable-beta", async () => {
    pluxy("ext", "disable", "test/beta");
    await expect(beta).toContainText("Turned off");
  });
  await step("cli-remove-beta", async () => {
    pluxy("ext", "remove", "test/beta");
    await expect(beta).toHaveCount(0);
    await tab("Add more").click();
    await expect(page.getByRole("button", { name: "Install Beta" })).toBeVisible();
  });
  await step("api-install-beta", async () => {
    const r = await core.mgmt("POST", "/packages", { id: "test/beta", registry, enable: true });
    expect(r.status).toBe(200);
    await expect(page.getByRole("button", { name: "Install Beta" })).toHaveCount(0);
    await tab("Installed").click();
    await expect(beta).toBeVisible();
    await expect(beta).not.toContainText("Turned off");
  });

  await step("sidebar-pages-present", async () => {
    await expect(sidebarPages.getByRole("link").first()).toBeVisible();
    note(`sidebar group with alpha active: ${(await sidebarPages.innerText()).replace(/\n/g, " | ")}`);
  });
  await step("cli-disable-alpha", async () => {
    const before = await sidebarPages.getByRole("link").count();
    pluxy("ext", "disable", "test/alpha");
    await expect(alpha).toContainText("Turned off");
    await expect(sidebarPages.getByRole("link")).toHaveCount(before - 1);
    note(`sidebar group with alpha off: ${(await sidebarPages.innerText().catch(() => "(none)")).replace(/\n/g, " | ")}`);
  });
  await step("cli-enable-alpha", async () => {
    pluxy("ext", "enable", "test/alpha");
    await expect(alpha).not.toContainText("Turned off");
    await expect(sidebarPages.getByRole("link").first()).toBeVisible();
    note(`sidebar group with alpha back: ${(await sidebarPages.innerText()).replace(/\n/g, " | ")}`);
  });

  expect(await page.evaluate(() => (window as unknown as { sameDocument?: boolean }).sameDocument)).toBe(true);
  expect(navigations).toEqual([]);
  note("no reload: the window marker survived and the page never left the panel (tab clicks only change the hash)");
}
