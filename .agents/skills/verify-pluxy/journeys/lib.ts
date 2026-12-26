import { readFileSync } from "node:fs";
import type { Page } from "@playwright/test";

export interface Core {
  base: string;
  key: string;
  clientKey: string;
  mgmt(method: string, path: string, body?: unknown): Promise<{ status: number; body: any }>;
  cli(...args: string[]): { exit: number; out: string };
  addFakeAccount(id: string, settings: object, fields?: object): Promise<void>;
  chat(
    model: string,
    text: string,
    stream?: boolean,
  ): Promise<{ status: number; trace: string; body: string }>;
}

export interface Journey {
  page: Page;
  core: Core;
  expect: typeof import("@playwright/test").expect;
  step(label: string, action: () => Promise<unknown>): Promise<void>;
  softStep(label: string, action: () => Promise<unknown>): Promise<void>;
  note(line: string): void;
  out: string;
}

export const mainNav = (page: Page) => page.getByRole("navigation", { name: "Main" });

export async function signIn({ page, core, expect }: Journey) {
  await page.goto(`${core.base}/panel/`);
  await page.getByLabel("Management key").fill(core.key);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(mainNav(page).or(page.locator('[data-part="setup-focus"]'))).toBeVisible();
}

export async function openDestination({ page, expect }: Journey, name: string) {
  await mainNav(page).getByRole("link", { name, exact: true }).click();
  await expect(page.getByRole("heading", { level: 1 }).first()).toBeVisible();
}

export async function setHeight(page: Page, height: number) {
  await page.setViewportSize({ width: page.viewportSize()?.width ?? 1280, height });
}

export async function finishSetupLater(page: Page) {
  const done = page.locator('[data-part="setup-rail"] li[data-step="done"] button');
  if (!(await done.count())) return;
  await done.click();
  await page.getByRole("button", { name: "Go to Overview", exact: true }).click();
  await mainNav(page).waitFor();
}

export async function signInFakeClaude(core: Core) {
  const lab = process.env.PV_LOGIN_LAB;
  if (!lab) throw new Error("run this journey through scripts/login-lab");
  await core.mgmt("DELETE", "/accounts/claude-fake");
  const fakes = JSON.parse(readFileSync(lab, "utf8"));
  const added = await core.mgmt("POST", "/accounts", {
    id: "claude-fake",
    extension: "pluxy/claude",
    method: "subscription",
    settings: { ...fakes.claude_settings, callback_listen: true },
  });
  if (added.status !== 202) throw new Error(`POST /accounts: ${added.status} ${JSON.stringify(added.body)}`);
  const login = added.body.login;
  const back = await fetch(login.prompt.url, { redirect: "manual" });
  const input = { [login.prompt.inputs[0].name]: back.headers.get("location") };
  await core.mgmt("POST", `/logins/${login.id}/input`, { input });
  for (let i = 0; i < 50; i++) {
    const now = (await core.mgmt("GET", `/logins/${login.id}`)).body.login;
    if (now.state === "done") return;
    if (now.state !== "pending") throw new Error(`claude-fake was not added: ${JSON.stringify(now)}`);
    await new Promise((done) => setTimeout(done, 200));
  }
  throw new Error("claude-fake was not added within 10s");
}
