import { expect, test } from "@playwright/test";
import { nav, openPanel, signIn, useCore } from "./support";

const core = useCore();
test.use({ viewport: { width: 390, height: 800 }, hasTouch: true });

test("a phone can install the panel and recover from an offline launch without cached account data", async ({
  page,
  context,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  const manifest = await page.locator('link[rel="manifest"]').evaluate(async (link) => {
    const data = await (await fetch((link as HTMLLinkElement).href)).json();
    for (const icon of data.icons) {
      const response = await fetch(icon.src, { method: "HEAD" });
      if (response.headers.get("content-type") !== icon.type) throw new Error("Wrong icon type");
      const img = new Image();
      img.src = icon.src;
      await img.decode();
      if (icon.sizes !== `${img.width}x${img.height}`) throw new Error("Wrong icon size");
    }
    await navigator.serviceWorker.ready;
    return data;
  });
  expect(manifest).toMatchObject({ display: "standalone", start_url: "/panel/", scope: "/panel/" });
  const touch = await page.locator('link[rel="apple-touch-icon"]').getAttribute("href");
  expect(manifest.icons).toHaveLength(2);
  expect(manifest.icons).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ sizes: "256x256", src: touch, type: "image/png" }),
      expect.objectContaining({ sizes: "512x512" }),
    ]),
  );
  await page.reload();
  await expect(nav(page)).toBeVisible();
  await context.setOffline(true);
  try {
    await expect(page.getByText("Offline", { exact: true }).first()).toBeVisible();
    await page.reload();
    await expect(page.getByRole("heading", { name: "pluxy is offline" })).toBeVisible();
    expect(await page.evaluate(() => caches.keys())).toEqual([]);
  } finally {
    await context.setOffline(false);
  }
  await page.getByRole("link", { name: "Try again" }).tap();
  await expect(nav(page)).toBeVisible();
});
