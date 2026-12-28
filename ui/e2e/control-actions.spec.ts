import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

function holdCopies(page: Page) {
  return page.evaluateHandle(() => {
    const pending: { finish: () => void; fail: () => void }[] = [];
    const clipboard = { pending, fallbacks: 0 };
    document.execCommand = () => {
      clipboard.fallbacks++;
      return false;
    };
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText: () => new Promise<void>((finish, fail) => pending.push({ finish, fail })) },
    });
    return clipboard;
  });
}

test("a slow copy of the OpenAI example never marks the Claude example copied", async ({ page }) => {
  await openPanel(page, core, "/panel/#/tools/other");
  await signIn(page, core);
  await page.getByRole("button", { name: "Show it in the examples" }).click();
  const writes = await holdCopies(page);
  const examples = page.getByRole("region", { name: "Examples" });
  const copy = examples.getByRole("button", { name: /^Cop/ });
  await expect(examples.getByRole("tabpanel")).toContainText("OPENAI");
  await copy.click();
  expect(await writes.evaluate(({ pending }) => pending.length)).toBe(1);
  await examples.getByRole("tab", { name: "Claude API" }).click();
  await expect(examples.getByRole("tabpanel")).toContainText("ANTHROPIC");
  await writes.evaluate(({ pending }) => pending.shift()?.finish());
  expect(await copy.textContent()).toBe("Copy");
});

test("a late rejection cannot retry or overturn a newer successful copy", async ({ page }) => {
  await openPanel(page, core, "/panel/#/failed-requests/20200101000000-0123456789abcdef");
  await signIn(page, core);
  const writes = await holdCopies(page);
  const copy = page.getByRole("complementary").getByRole("button", { name: "Copy trace ID" });
  await copy.click();
  await copy.press("Enter");
  expect(await writes.evaluate(({ pending }) => pending.length)).toBe(2);
  await writes.evaluate(({ pending }) => pending.pop()?.finish());
  const copied = page.getByRole("complementary").getByRole("button", { name: "Copied", exact: true });
  await expect(copied).toBeVisible();
  await writes.evaluate(({ pending }) => pending.shift()?.fail());
  expect.soft(await copied.isVisible()).toBe(true);
  expect(await writes.evaluate(({ fallbacks }) => fallbacks)).toBe(0);
});

for (const theme of ["", "pluxy/paper"]) {
  test(`each log selection reads one request in ${theme || "default"}`, async ({ page }) => {
    expect((await core.mgmt("PUT", "/theme", { id: theme })).status).toBe(200);
    expect((await core.mgmt("PATCH", "/accounts/local-1", { models: ["server-error"] })).status).toBe(200);
    const response = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
      body: JSON.stringify({ model: "server-error", messages: [{ role: "user", content: "read once" }] }),
    });
    await response.text();
    expect(response.status).toBe(500);
    const trace = response.headers.get("X-CPA-TRACE-ID");
    if (!trace) throw new Error("core sent no trace ID");
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Request logs");
    const row = page.locator('[data-part="item"]').filter({ hasText: trace });
    const name = row.getByRole("button", { name: "v1-chat-completions" });
    const detail = page.getByRole("complementary", { name: `Details: ${trace}` });
    let reads = 0;
    page.on("request", (r) => {
      if (r.url().includes("/management/request-error-logs/")) reads++;
    });
    for (const activate of [
      () => name.click(),
      () => name.press("Enter"),
      () => name.press("Space"),
      () => row.getByText(trace).click(),
    ]) {
      reads = 0;
      await activate();
      await expect(detail).toContainText("read once");
      expect.soft(reads).toBe(1);
      await detail.press("Escape");
      await expect(detail).toHaveCount(0);
    }
  });
}
