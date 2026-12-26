import { spawnSync } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";

const need = (name: string) => {
  const v = process.env[name];
  if (!v) throw new Error(`${name} is not set: start this through pv panel`);
  return v;
};
const ui = need("PV_UI");
const journeyPath = process.argv[2];
if (!journeyPath) throw new Error("usage: bun panel.ts <journey.ts>");

const pw = await import(join(ui, "node_modules", "@playwright", "test", "index.mjs"));
const { chromium, expect } = pw;
const journey = (await import(journeyPath)).default;

const colorScheme = process.env.PV_SCHEME === "dark" ? "dark" : "light";
const width = Number(process.env.PV_WIDTH ?? 1280);
const name = [
  basename(journeyPath).replace(/\.journey\.ts$|\.ts$/, ""),
  ...(colorScheme === "dark" ? ["dark"] : []),
  ...(width === 1280 ? [] : [String(width)]),
  ...(process.env.PV_LABEL ? [process.env.PV_LABEL] : []),
].join("-");
const out = join(need("PV_EVIDENCE"), name);
mkdirSync(out, { recursive: true });

const core = {
  base: need("PV_BASE"),
  key: need("PV_KEY"),
  clientKey: need("PV_CLIENT_KEY"),
  async mgmt(method: string, path: string, body?: unknown) {
    const r = await fetch(`${core.base}/v0/management${path}`, {
      method,
      headers: { Authorization: `Bearer ${core.key}`, "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const json = r.headers.get("content-type")?.startsWith("application/json");
    return { status: r.status, body: json ? await r.json() : await r.text() };
  },
  async addFakeAccount(id: string, settings: object, fields: object = {}) {
    const r = await core.mgmt("POST", "/accounts", {
      id, extension: "test/alpha", method: "api_key", input: { api_key: `made-up-key-${id}` }, settings, ...fields,
    });
    if (r.status >= 300) throw new Error(`POST /accounts for ${id}: ${r.status} ${JSON.stringify(r.body)}`);
    let login = r.body.login;
    for (let i = 0; i < 50 && login.state === "pending"; i++) {
      await new Promise((done) => setTimeout(done, 200));
      login = (await core.mgmt("GET", `/logins/${login.id}`)).body.login;
    }
    if (login.state !== "done") throw new Error(`account ${id} was not added: ${JSON.stringify(login)}`);
  },
  cli(...args: string[]) {
    const r = spawnSync("pluxy", args, { cwd: need("HOME"), encoding: "utf8" });
    return { exit: r.status ?? -1, out: (r.stdout + r.stderr).trim() };
  },
  async chat(model: string, text: string, stream = false) {
    const r = await fetch(`${core.base}/v1/chat/completions`, {
      method: "POST",
      headers: { Authorization: `Bearer ${core.clientKey}`, "Content-Type": "application/json" },
      body: JSON.stringify({ model, stream, messages: [{ role: "user", content: text }] }),
    });
    return { status: r.status, trace: r.headers.get("x-cpa-trace-id") ?? "", body: await r.text() };
  },
};

const log: string[] = [];
const note = (line: string) => {
  log.push(`${new Date().toISOString()} ${line}`);
  console.log(`panel ${name}: ${line}`);
};

const browser = await chromium.launch({ headless: true, executablePath: process.env.PV_CHROMIUM });
const context = await browser.newContext({ viewport: { width, height: 800 }, colorScheme });
const page = await context.newPage();
page.on("console", (m: { type(): string; text(): string }) => {
  if (m.type() === "error" || m.type() === "warning") note(`console ${m.type()}: ${m.text()}`);
});
page.on("pageerror", (e: Error) => note(`page error: ${e.message}`));
page.on("response", (r: { status(): number; url(): string; request(): { method(): string } }) => {
  if (r.status() >= 400) note(`HTTP ${r.status()} ${r.request().method()} ${r.url()}`);
});
page.on("requestfailed", (r: { url(): string; failure(): { errorText: string } | null }) => {
  const reason = r.failure()?.errorText ?? "";
  if (reason === "net::ERR_ABORTED" && new URL(r.url()).pathname.endsWith("/events")) return;
  note(`request failed: ${r.url()} ${reason}`);
});

let n = 0;
const step = async (label: string, action: () => Promise<unknown>) => {
  n++;
  const id = `${String(n).padStart(2, "0")}-${label.replace(/[^A-Za-z0-9._-]+/g, "-")}`;
  note(`step ${id}: start`);
  await action();
  await page
    .evaluate(() =>
      Promise.all(
        document
          .getAnimations()
          .filter((a) => a.effect?.getComputedTiming().iterations !== Number.POSITIVE_INFINITY)
          .map((a) => a.finished.catch(() => undefined)),
      ),
    )
    .catch(() => undefined);
  await page.screenshot({ path: join(out, `${id}.png`), fullPage: true });
  writeFileSync(join(out, `${id}.aria.txt`), await page.locator("body").ariaSnapshot());
  note(`step ${id}: ok, url ${page.url()}`);
};

const broken: string[] = [];
const softStep = (label: string, action: () => Promise<unknown>) =>
  step(label, async () => {
    try {
      await action();
    } catch (e) {
      broken.push(label);
      note(`FAILED ${label}: ${(e as Error).message.split("\n").slice(0, 4).join(" | ")}`);
    }
  });

let failed: unknown;
try {
  await journey({ page, core, expect, step, softStep, note, out });
  if (broken.length) throw new Error(`steps failed: ${broken.join(", ")}`);
} catch (e) {
  failed = e;
  note(`FAILED: ${(e as Error).message.split("\n").slice(0, 6).join(" | ")}`);
  await page.screenshot({ path: join(out, "failure.png"), fullPage: true }).catch(() => {});
  writeFileSync(join(out, "failure.aria.txt"), await page.locator("body").ariaSnapshot().catch(() => ""));
} finally {
  writeFileSync(join(out, "journey.log"), `${log.join("\n")}\n`);
  await browser.close();
}
console.log(`panel ${name}: ${failed ? "FAILED" : "passed"}; evidence in ${out}`);
process.exit(failed ? 1 : 0);
