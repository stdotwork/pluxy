import { afterEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { type Account, api, type QuotaLimit } from "../kit/api";
import { type CoreEvent, createEventHub } from "../kit/events";
import type { Host, Method, Reply } from "../kit/host";
import { AccountPage, accountAddress } from "../kit/pages/account";
import { balanceLabel, isBalanceLimit, limitTitle, resetLabel } from "../kit/pages/account.helpers";
import { usageQuery } from "../kit/pages/accountPanel.helpers";
import { forgetWindows } from "../kit/parts";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { clockText, formatTime } from "../kit/time";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const originalLocation = Object.getOwnPropertyDescriptor(globalThis, "location");

afterEach(() => {
  restoreDom();
  forgetWindows();
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
  if (originalLocation) Object.defineProperty(globalThis, "location", originalLocation);
  else Reflect.deleteProperty(globalThis, "location");
});

const account = (more: Partial<Account> = {}): Account => ({
  id: "acc-1",
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  kind: "oauth",
  ...more,
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

const hiccup: Reply<unknown> = { status: 502, error: { code: "bad_gateway", message: "core hiccup" } };

const turn = (list?: Reply<unknown>[]) => (list && list.length > 1 ? list.shift() : list?.[0]);

async function open(
  a: Account,
  hash = `#/accounts/${a.id}`,
  more: {
    status?: Reply<unknown>[];
    usage?: Reply<unknown>[];
    events?: Reply<unknown>[];
    models?: string[];
    privacy?: boolean;
    stream?: Host["events"];
    reply?: (call: Call) => Reply<unknown> | Promise<Reply<unknown>> | undefined;
  } = {},
) {
  Object.defineProperty(globalThis, "location", { configurable: true, value: { hash } });
  const calls: Call[] = [];
  const models = more.models ?? ["m1", "m2"];
  const host = {
    events: more.stream,
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      calls.push({ method, path, body });
      const given = more.reply?.({ method, path, body });
      if (given) return await given;
      if (method === "GET" && path === "/status")
        return turn(more.status) ?? { status: 200, body: { extensions: [{ id: "pluxy/claude" }] } };
      if (method === "GET" && path === `/usage?${usageQuery()}`)
        return { status: 200, body: { total_requests: 0, success_count: 0, models: [] } };
      if (method === "GET" && path.startsWith("/usage?"))
        return turn(more.usage) ?? { status: 200, body: { total_requests: 0, success_count: 0, models: [] } };
      if (method === "GET" && path.startsWith("/usage/events?"))
        return turn(more.events) ?? { status: 200, body: { events: [], more: false } };
      if (method === "GET" && path === "/accounts") return { status: 200, body: { accounts: [a] } };
      if (method === "GET" && path === `/accounts/${a.id}/models`)
        return {
          status: 200,
          body: {
            models: models.map((id) => ({ id, names: null })),
          },
        };
      if (method === "GET" && path === "/login-methods")
        return {
          status: 200,
          body: {
            extensions: [
              { extension: a.extension, methods: [{ method: "browser", kind: "browser", label: "Browser" }] },
            ],
          },
        };
      if (method === "POST" && path === `/accounts/${a.id}/test`)
        return {
          status: 200,
          body: {
            result: { ok: true, model: (body as { model?: string })?.model ?? models[0], latency_ms: 420 },
          },
        };
      return { status: 200, body: {} };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  } as unknown as Host;
  const kit = {
    host,
    events: createEventHub(host),
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={privacyMasks(more.privacy ?? false)}>
        <AccountPage />
      </PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  const changes = () => calls.filter((c) => c.method !== "GET");
  return { ...page, calls, changes };
}

async function painted() {
  await new Promise((resolve) => setTimeout(resolve, 80));
  await settle();
}

const controls = (root: FakeNode, label: string) =>
  [...all(root, "button"), ...all(root, "a")].filter((n) => n.textContent === label);

async function click(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}

const attr = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;

function combobox(root: FakeNode, label: string): FakeNode {
  const found = all(root, "button").find(
    (b) => attr(b, "role") === "combobox" && attr(b, "aria-label") === label,
  );
  if (!found) throw new Error(`no ${label}`);
  return found;
}

const options = (root: FakeNode) => all(root, "div").filter((d) => attr(d, "role") === "option");

const isQuotaRead = (path: string) => /^\/accounts\/[^/]+\/quota(\?|$)/.test(path);

const parts = (root: FakeNode, part: string): FakeNode[] => {
  const found: FakeNode[] = [];
  const walk = (node: FakeNode) => {
    if (node.attributes.find((x) => x.name === "data-part")?.value === part) found.push(node);
    for (const child of node.childNodes) walk(child);
  };
  walk(root);
  return found;
};

const classed = (root: FakeNode, name: string): FakeNode | undefined =>
  root.attributes.some((a) => a.name === "class" && a.value === name)
    ? root
    : root.childNodes.map((n) => classed(n, name)).find(Boolean);

const meters = (root: FakeNode) =>
  parts(root, "meter").map((m) => [
    classed(m, "b-meter-bar")?.attributes.find((a) => a.name === "aria-label")?.value,
    classed(m, "b-meter-value")?.textContent,
    classed(m, "b-meter-reset")?.textContent,
  ]);

test("the address names the account and the part of its page", () => {
  expect(accountAddress("#/accounts/acc_1a2b3c4d")).toEqual({ id: "acc_1a2b3c4d", part: "" });
  expect(accountAddress("#/accounts/a%2Fb/sign-in")).toEqual({ id: "a/b", part: "sign-in" });
  expect(accountAddress("#/accounts/x?y=1")).toEqual({ id: "x", part: "" });
  expect(accountAddress("#/settings/config-file?account=x")).toBeUndefined();
  expect(accountAddress("#/requests?account=x")).toBeUndefined();
});

test("an account that needs signing in again offers Sign in again once, in the callout under its name", async () => {
  const page = await open(account({ state: "reauth_required", refreshable: true }));
  const callout = parts(page.root, "account-callout")[0];
  expect(callout?.textContent).toContain("Claude ended its sign-in.");
  expect(callout?.attributes.find((a) => a.name === "aria-label")?.value).toBe("Needs sign-in");
  const signIn = controls(page.root, "Sign in again");
  expect(signIn).toHaveLength(1);
  expect(signIn[0]?.attributes.find((a) => a.name === "href")?.value).toBe("#/accounts/acc-1/sign-in");
  expect(controls(page.root, "Renew sign-in now")).toHaveLength(1);
});

const pendingSignIn = (c: { method: string; path: string }) =>
  c.method === "POST" && c.path === "/accounts/acc-1/login"
    ? {
        status: 200,
        body: {
          login: {
            id: "login-1",
            account: "acc-1",
            extension: "pluxy/claude",
            method: "browser",
            state: "pending",
            prompt: { kind: "browser", url: "https://claude.example/sign-in" },
          },
        },
      }
    : c.method === "DELETE"
      ? { status: 204 }
      : undefined;

test("on its sign-in address the page shows the sign-in in place of the opening's link", async () => {
  const page = await open(account({ state: "reauth_required" }), "#/accounts/acc-1/sign-in", {
    reply: pendingSignIn,
  });
  await painted();
  expect(controls(page.root, "Sign in again")).toHaveLength(0);
  expect(all(page.root, "h2").filter((h) => h.textContent === "Sign in again")).toHaveLength(1);
  expect(page.text()).toContain("Waiting for sign-in…");
  expect(controls(page.root, "Open sign-in page")).toHaveLength(1);
  expect(page.calls.filter((c) => c.method === "POST" && c.path === "/accounts/acc-1/login")).toHaveLength(1);
});

test("with privacy on, a sign-in again that signed in to another account hides this account's ID and name in Details", async () => {
  const core =
    'the login signed in to a different account (its email differs from account "acc-1"\'s, alice@example.com); to use the other account, add it as a new one';
  const page = await open(
    account({ state: "reauth_required", label: "alice@example.com" }),
    "#/accounts/acc-1/sign-in",
    {
      privacy: true,
      reply: (c) =>
        c.method === "POST" && c.path === "/accounts/acc-1/login"
          ? {
              status: 200,
              body: {
                login: {
                  id: "login-1",
                  account: "acc-1",
                  extension: "pluxy/claude",
                  method: "browser",
                  state: "failed",
                  error: { code: "different_account", message: core },
                },
              },
            }
          : undefined,
    },
  );
  await painted();
  expect(page.text()).toContain("That was a different Claude account");
  expect(page.text()).toContain("the login signed in to a different account");
  expect(page.text()).not.toContain("acc-1");
  expect(page.text()).not.toContain("alice");
});

test("Cancel on a sign-in with one way to sign in stops it and leaves the sign-in for the account's page", async () => {
  const page = await open(account({ state: "reauth_required" }), "#/accounts/acc-1/sign-in", {
    reply: pendingSignIn,
  });
  await painted();
  await click(button(page.root, "Cancel"));
  expect(page.changes().map((c) => `${c.method} ${c.path}`)).toContain("DELETE /logins/login-1");
  expect((globalThis as unknown as { location: { hash: string } }).location.hash).toBe("#/accounts/acc-1");
  expect(page.calls.filter((c) => c.method === "POST" && c.path === "/accounts/acc-1/login")).toHaveLength(1);
});

test("Send a test request sends the model chosen in Test with", async () => {
  const page = await open(account({ kind: "api_key" }));
  const testWith = combobox(page.root, "Test with");
  expect(page.text()).toContain("Uses one request.");
  await click(testWith);
  expect(options(page.root).map((o) => o.textContent)).toEqual(["The first model it serves", "m1", "m2"]);
  const m2 = options(page.root).find((o) => o.textContent === "m2");
  if (!m2) throw new Error("no m2 option");
  await click(m2);
  expect(testWith.textContent).toContain("m2");
  await click(button(page.root, "Send a test request"));
  const sent = page.changes().find((c) => c.path === "/accounts/acc-1/test");
  expect(sent?.body).toEqual({ model: "m2" });
  expect(page.text()).toContain("Succeeded");
  expect(page.text()).toContain("420 ms");
});

test("a Claude subscription quota check reports missing permissions without asking for sign-in", async () => {
  const page = await open(account(), undefined, {
    reply: (c) =>
      c.method === "GET" && c.path === "/accounts/acc-1/quota"
        ? { status: 502, error: { code: "permission", message: "This token cannot read usage." } }
        : undefined,
  });
  await click(button(page.root, "Check subscription quota"));
  expect(page.text()).toContain("Quota access denied. This token cannot read usage.");
  expect(page.text()).not.toContain("Sign-in refused");
  expect(page.changes()).toEqual([]);
});

test("a turned-off account's page does not ask for its models, and says to turn it on to see them", async () => {
  const page = await open(account({ disabled: true }));
  await painted();
  expect(page.calls.some((c) => c.path === "/accounts/acc-1/models")).toBe(false);
  expect(page.text()).toContain("It is turned off. Turn it on to see the models it serves.");
  expect(button(page.root, "Check subscription quota").disabled).toBe(true);
});

const savedInFile =
  "Changes here are saved into pluxy's settings file. Its ID and key can only be changed in that file.";

const settingsFileHref = (root: FakeNode) =>
  controls(root, "Open the settings file")[0]?.attributes.find((a) => a.name === "href")?.value;

async function typePrefix(root: FakeNode, value: string) {
  const form = all(root, "form")[0];
  const input = form && all(form, "input")[0];
  if (!form || !input) throw new Error("no edit form");
  input.value = value;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
  await act(async () => {
    form.dispatchEvent(new Event("submit"));
  });
  await settle();
}

test("an account set in the settings file offers Turn off and Edit settings but no Rename or Remove…, and says where changes go", async () => {
  const page = await open(account({ source: "config", kind: "api_key" }));
  for (const label of ["Rename", "Remove…"]) expect(controls(page.root, label)).toHaveLength(0);
  expect(controls(page.root, "Turn off")).toHaveLength(1);
  expect(button(page.root, "Edit settings").disabled).toBe(false);
  expect(page.text()).toContain(savedInFile);
  expect(settingsFileHref(page.root)).toBe("#/settings/config-file?account=acc-1");
});

test("Edit settings on an account set in the settings file sends its change", async () => {
  const page = await open(account({ source: "config", kind: "api_key" }));
  await click(button(page.root, "Edit settings"));
  await typePrefix(page.root, "team");
  expect(page.changes().map((c) => [c.method, c.path, c.body])).toEqual([
    ["PATCH", "/accounts/acc-1", { prefix: "team" }],
  ]);
  expect(all(page.root, "form")).toHaveLength(0);
});

test("a save the settings file cannot take shows why and keeps the form open", async () => {
  const why =
    "the config file has a change pluxy could not load, so nothing is saved until it is fixed: line 3";
  const page = await open(account({ source: "config", kind: "api_key" }), undefined, {
    reply: (c) =>
      c.method === "PATCH" ? { status: 409, error: { code: "conflict", message: why } } : undefined,
  });
  await click(button(page.root, "Edit settings"));
  await typePrefix(page.root, "team");
  expect(page.text()).toContain(why);
  expect(all(page.root, "form")).toHaveLength(1);
});

test("an account whose fields change only in the file shows why beside a disabled Edit settings", async () => {
  const why = "pluxy reads a CLIProxyAPI config.yaml, so this account is changed there.";
  const page = await open(
    account({ source: "config", kind: "api_key", prefix: "team", edit_in_file: why }),
    "#/accounts/acc-1?alias=fast",
  );
  expect(button(page.root, "Edit settings").disabled).toBe(true);
  expect(all(page.root, "form")).toHaveLength(0);
  expect(page.text()).toContain(why);
  expect(page.text()).toContain("team");
  expect(page.text()).not.toContain(savedInFile);
  expect(settingsFileHref(page.root)).toBe("#/settings/config-file?account=acc-1");
});

test("Rename refuses a name over 64 characters before sending, and sends one of 64 as the label", async () => {
  const page = await open(account({ label: "old" }));
  await click(button(page.root, "Rename"));
  const input = all(page.root, "input").find((n) => n.value === "old");
  const form = all(page.root, "form")[0];
  if (!input || !form) throw new Error("no rename form");
  const submit = async (value: string) => {
    input.value = value;
    await act(async () => {
      input.dispatchEvent(new Event("input"));
    });
    await act(async () => {
      form.dispatchEvent(new Event("submit"));
    });
    await settle();
  };
  await submit("x".repeat(65));
  expect(page.text()).toContain("Use at most 64 characters.");
  expect(page.changes()).toEqual([]);
  await submit(` ${"y".repeat(64)} `);
  expect(page.changes().map((c) => [c.method, c.path, c.body])).toEqual([
    ["PATCH", "/accounts/acc-1", { label: "y".repeat(64) }],
  ]);
});

test("an account pluxy cannot read says what to do, and offers only Remove…", async () => {
  const page = await open(account({ health: { state: "broken", why: "bad file x.json" } }));
  expect(page.text()).toContain("Remove it and add it again.");
  expect(page.text()).toContain("bad file x.json");
  expect(controls(page.root, "Remove…")).toHaveLength(1);
  expect(controls(page.root, "Rename")).toHaveLength(0);
  expect(controls(page.root, "See what to do")).toHaveLength(0);
});

test("an account not in pluxy says so and leads back to the list", async () => {
  const page = await open(account(), "#/accounts/gone");
  expect(page.text()).toContain("This account is not in pluxy.");
  expect(controls(page.root, "Back to accounts")).toHaveLength(1);
});

test("when the status cannot be read, the hero does not say Ready: it says Not checked, and the page says why", async () => {
  const page = await open(account(), undefined, { status: [hiccup] });
  expect(page.text()).not.toContain("Ready");
  const chip = parts(page.root, "state-chip")[0];
  expect(chip?.textContent).toBe("Not checked");
  expect(page.text()).toContain("pluxy couldn't check whether the Claude AI service is running.");
  expect(page.text()).toContain("Could not check which AI services are running.");
  expect(controls(page.root, "Try again")).toHaveLength(1);
});

test("an account's page says In use while its requests run, like Accounts, and folds repeated requests into one line", async () => {
  const mine = account({ id: "acc-1", label: "Main" });
  const other = account({ id: "acc-2", label: "Spare" });
  const event = (seq: number, at: number) => ({
    seq,
    id: `t${seq}`,
    timestamp: new Date(at).toISOString(),
    model: "m1",
    provider: "pluxy/claude",
    account: "acc-1",
    latency_ms: 300,
    failed: false,
  });
  const opened = (at: number) =>
    open(mine, undefined, {
      reply: ({ method, path }) =>
        method === "GET" && path === "/accounts"
          ? { status: 200, body: { accounts: [mine, other] } }
          : undefined,
      events: [{ status: 200, body: { events: [event(3, at), event(2, at), event(1, at)], more: false } }],
    });
  const heroOf = (page: { root: FakeNode }) => {
    const hero = parts(page.root, "account-opening")[0];
    return hero && parts(hero, "state-chip")[0]?.textContent;
  };
  const busy = await opened(Date.now());
  expect(heroOf(busy)).toBe("In use");
  expect(parts(busy.root, "request-row").map((n) => n.textContent)).toEqual([
    expect.stringContaining("m1 ×3"),
  ]);
  await busy.unmount();
  const idle = await opened(Date.now() - 3_600_000);
  expect(heroOf(idle)).toBe("Ready");
});

test("an account's page says Next by every account's requests, like Accounts, not by its own", async () => {
  const mine = account({ id: "acc-1", label: "Main" });
  const other = account({ id: "acc-2", label: "Spare" });
  const week = (name: string) => ({
    total_requests: 9,
    success_count: 9,
    models: [{ name, total_requests: 9, success_count: 9, failure_count: 0, success_rate: 1 }],
  });
  const plan = (model: string, ids: string[]) => ({
    model,
    strategy: "fill-first",
    affinity: false,
    order: ids.map((id, i) => ({
      id,
      account: id,
      provider: "pluxy/claude",
      model,
      priority: -i,
      pick: "fill-first",
    })),
    left_out: [],
  });
  const replies: Record<string, unknown> = {
    "/accounts": { accounts: [mine, other] },
    [`/usage?${usageQuery()}`]: week("shared"),
    [`/usage?${usageQuery()}&account=acc-1`]: week("own"),
    "/route?model=shared": plan("shared", ["acc-1", "acc-2"]),
    "/route?model=own": plan("own", ["acc-2", "acc-1"]),
  };
  const page = await open(mine, undefined, {
    reply: ({ path }) => (path in replies ? { status: 200, body: replies[path] } : undefined),
  });
  await act(painted);
  const status = parts(page.root, "account-status")[0];
  expect(status?.textContent).toBe("Next");
  expect(status?.attributes.find((x) => x.name === "title")?.value).toBe("Next for shared");
});

test("a week and latest requests never read each say so, with Try again; core's error is not the text", async () => {
  const page = await open(account(), undefined, { usage: [hiccup], events: [hiccup] });
  expect(page.text()).toContain("Could not read this week's requests.");
  expect(page.text()).toContain("Could not read the latest requests.");
  expect(page.text()).not.toContain("No requests in the last 7 days.");
  expect(page.text()).not.toContain("core hiccup");
  expect(controls(page.root, "Try again")).toHaveLength(2);
});

test("a week with no requests whose refresh fails is shown under the stale notice", async () => {
  jest.useFakeTimers();
  const none = { status: 200, body: { total_requests: 0, success_count: 0, models: [] } };
  const page = await open(account(), undefined, { usage: [none, hiccup] });
  expect(page.text()).toContain("No requests in the last 7 days.");
  expect(page.text()).not.toContain("Could not refresh");
  await act(async () => {
    jest.advanceTimersByTime(10_000);
  });
  await settle();
  expect(page.text()).toContain("No requests in the last 7 days.");
  expect(page.text()).toContain("Could not refresh. Showing what pluxy said at");
});

test("privacy mode masks the owner's address in model names: the week's bars, the latest requests, the models it serves, Test with and the result", async () => {
  const model = "ft:alice.smith@example.com:custom";
  const event = {
    seq: 1,
    id: "t1",
    timestamp: "2026-11-27T10:00:00Z",
    model,
    account: "acc-1",
    latency_ms: 300,
    failed: false,
  };
  const page = await open(account({ kind: "api_key", label: "alice.smith@example.com" }), undefined, {
    privacy: true,
    models: [model],
    usage: [
      {
        status: 200,
        body: { total_requests: 1, success_count: 1, models: [{ name: model, total_requests: 1 }] },
      },
    ],
    events: [{ status: 200, body: { events: [event], more: false } }],
  });
  await click(button(page.root, "Send a test request"));
  expect(page.text()).toContain("Succeeded");
  const titles = all(page.root, "span").flatMap((n) => n.attributes.filter((x) => x.name === "title"));
  const shown = `${page.text()}\n${titles.map((x) => x.value).join("\n")}`;
  expect(shown).not.toContain("alice.smith");
  expect(shown).toContain("ft:al***@e***.com:custom");
  await click(combobox(page.root, "Test with"));
  const shownModels = options(page.root).map((o) => o.textContent);
  expect(shownModels).toContain("ft:al***@e***.com:custom");
  expect(shownModels.join("\n")).not.toContain("alice.smith");
  const masked = options(page.root).find((o) => o.textContent === "ft:al***@e***.com:custom");
  if (!masked) throw new Error("no masked option");
  await click(masked);
  await click(button(page.root, "Send a test request"));
  expect(
    page
      .changes()
      .filter((c) => c.path === "/accounts/acc-1/test")
      .at(-1)?.body,
  ).toEqual({ model });
});

function editField(root: FakeNode, name: string) {
  const field = all(root, "label")
    .find((l) => l.textContent.startsWith(name))
    ?.childNodes.flatMap((c) => all(c, "input"))[0];
  if (!field) throw new Error(`no ${name} field in the Edit settings dialog`);
  return field;
}

async function editPriority(root: FakeNode) {
  const field = editField(root, "Priority");
  field.value = "5";
  await act(async () => {
    field.dispatchEvent(new Event("input"));
  });
}

async function submitSettings(root: FakeNode) {
  const form = all(root, "form")[0];
  if (!form) throw new Error("no Edit settings form");
  await act(async () => {
    form.dispatchEvent(new Event("submit", { cancelable: true }));
  });
  await settle();
}

test("saving the Edit settings dialog closes it and says Saved., as Rename does", async () => {
  const page = await open(account({ settings: { api_key: "pluxy-redacted-1" } }));
  await click(button(page.root, "Edit settings"));
  await editPriority(page.root);
  await submitSettings(page.root);
  expect(page.changes().map((c) => `${c.method} ${c.path}`)).toContain("PATCH /accounts/acc-1");
  expect(all(page.root, "form")).toHaveLength(0);
  expect(page.text()).toContain("Saved.");
});

async function editAcrossPoll(start: Account, latest: Account, edit?: (root: FakeNode) => Promise<void>) {
  jest.useFakeTimers();
  let shown = start;
  const page = await open(start, undefined, {
    reply: ({ method, path }) =>
      method === "GET" && path === "/accounts" ? { status: 200, body: { accounts: [shown] } } : undefined,
  });
  await click(button(page.root, "Edit settings"));
  await edit?.(page.root);
  shown = latest;
  await act(async () => {
    jest.advanceTimersByTime(10_000);
  });
  await settle();
  expect(page.calls.filter((c) => c.method === "GET" && c.path === "/accounts")).toHaveLength(2);
  return page;
}

test("saving priority after a refresh keeps revoked paid usage and other edits made elsewhere", async () => {
  const latest = account({ extension: "pluxy/codex", prefix: "work", settings: { websockets: false } });
  const page = await editAcrossPoll(
    account({ extension: latest.extension, spend_paid_usage: true }),
    latest,
    editPriority,
  );
  await submitSettings(page.root);
  expect(page.changes()).toEqual([{ method: "PATCH", path: "/accounts/acc-1", body: { priority: 5 } }]);
  expect(page.text()).toContain("Saved.");
});

test("a refresh alone keeps Save disabled and shows that paid usage was turned off", async () => {
  const page = await editAcrossPoll(account({ spend_paid_usage: true }), account());
  expect(button(page.root, "Save").disabled).toBe(true);
  expect(page.text()).toContain("Paid usage was turned off elsewhere");
  expect(page.changes()).toHaveLength(0);
});

for (const on of [true, false]) {
  test(`explicitly turning paid usage ${on ? "on" : "off"} survives a refresh`, async () => {
    const start = account(on ? {} : { spend_paid_usage: true });
    const page = await editAcrossPoll(start, { ...start, priority: 3 }, async (root) => {
      const field = editField(root, "Use paid extra usage");
      field.checked = on;
      await act(async () => {
        field.dispatchEvent(new Event("change"));
      });
    });
    await submitSettings(page.root);
    expect(page.changes()).toEqual([
      { method: "PATCH", path: "/accounts/acc-1", body: { spend_paid_usage: on } },
    ]);
  });
}

for (const latest of [account({ priority: 7 }), account({ extension: "pluxy/codex" })]) {
  test(`a refreshed ${latest.priority ? "priority" : "provider"} blocks conflicting edits and keeps the draft`, async () => {
    const page = await editAcrossPoll(account(), latest, editPriority);
    await submitSettings(page.root);
    expect(page.changes()).toHaveLength(0);
    expect(editField(page.root, "Priority").value).toBe("5");
    expect(page.text()).toContain("Close and reopen");
  });
}

test("a new settings revision on a poll needs review before carrying an edit forward", async () => {
  const page = await editAcrossPoll(
    account({ settings_revision: "first", spend_paid_usage: true }),
    account({ settings_revision: "second", prefix: "work" }),
    editPriority,
  );
  await submitSettings(page.root);
  expect(page.changes()).toHaveLength(0);
  await click(button(page.root, "Review draft"));
  expect(editField(page.root, "Prefix").value).toBe("work");
  expect(editField(page.root, "Priority").value).toBe("5");
  expect(editField(page.root, "Use paid extra usage").checked).toBe(false);
  expect(page.changes()).toHaveLength(0);
  await submitSettings(page.root);
  expect(page.changes()).toEqual([
    { method: "PATCH", path: "/accounts/acc-1", body: { priority: 5, settings_revision: "second" } },
  ]);
});

test("a config account with a replaced or missing identity cannot inherit a draft after a conflict", async () => {
  const start = account({ source: "config", settings_revision: "first", settings_identity: "one" });
  for (const identity of ["two", undefined]) {
    const current = { ...start, settings_revision: "second", settings_identity: identity };
    const page = await open(start, undefined, {
      reply: ({ method, path }) => {
        if (path !== "/accounts/acc-1") return;
        if (method === "PATCH")
          return { status: 409, error: { code: "settings_changed", message: "changed" } };
        return { status: 200, body: { account: current } };
      },
    });
    await click(button(page.root, "Edit settings"));
    await editPriority(page.root);
    await submitSettings(page.root);
    expect(controls(page.root, "Review draft")).toHaveLength(0);
    expect(button(page.root, "Save").disabled).toBe(true);
    expect(editField(page.root, "Priority").value).toBe("5");
    await click(button(page.root, "Cancel"));
    await click(button(page.root, "Discard changes"));
    expect(page.changes()).toHaveLength(1);
    expect(all(page.root, "form")).toHaveLength(0);
  }
});

test("a draft cannot follow an account to a different sign-in, provider or home", async () => {
  const start = account({ settings_revision: "first", sign_in: "original" });
  for (const replacement of [
    { sign_in: "different" },
    { extension: "pluxy/codex" },
    { moving: { home: "other", since: "2026-12-26T00:00:00Z" } },
  ]) {
    const latest = { ...start, settings_revision: "second", ...replacement };
    const page = await editAcrossPoll(start, latest, editPriority);
    await submitSettings(page.root);
    expect(page.changes()).toHaveLength(0);
    expect(editField(page.root, "Priority").value).toBe("5");
    expect(page.text()).toContain("Close and reopen");
  }
});

test("resetLabel formats weekday and clock with relative countdown, date beyond a week, and passed resets", () => {
  const now = new Date(2026, 10, 27, 12, 0, 0).getTime();
  const soon = resetLabel(
    { id: "5h", resets_at: Math.floor((now + (1 * 3600 + 52 * 60) * 1000) / 1000) },
    now,
  );
  const soonAt = now + (1 * 3600 + 52 * 60) * 1000;
  expect(soon?.text).toBe(`Resets ${clockText(soonAt, now)} · in 1h 52m`);
  expect(clockText(soonAt, now)).toBe(formatTime(soonAt, "clock"));
  expect(soon?.at).toBeInstanceOf(Date);

  const later = resetLabel({ id: "mo", resets_at: Math.floor((now + 14 * 86_400_000) / 1000) }, now);
  expect(later?.text).toBe(`Resets ${clockText(now + 14 * 86_400_000, now)} · in 14d`);
  expect(clockText(now + 14 * 86_400_000, now)).not.toBe(formatTime(now + 14 * 86_400_000, "clock"));

  const week = resetLabel({ id: "wk", resets_at: Math.floor((now + 86_400_000) / 1000) }, now);
  expect(week?.text).toBe(`Resets ${clockText(now + 86_400_000, now)} · in 1d`);
  expect(clockText(now + 86_400_000, now)).toEndWith(formatTime(now + 86_400_000, "clock"));
  expect(clockText(now + 86_400_000, now)).not.toBe(formatTime(now + 86_400_000, "clock"));

  const passed = resetLabel({ id: "5h", resets_at: Math.floor((now - 60_000) / 1000) }, now);
  expect(passed).toEqual({ text: "Reset available", passed: true });

  expect(resetLabel({ id: "5h" }, now)).toBeUndefined();
});

test("limitTitle keeps scoped labels and isBalanceLimit formats USD credits without a bar", () => {
  expect(limitTitle({ id: "5h", window_seconds: 5 * 3600 })).toBe("5-hour limit");
  expect(
    limitTitle({
      id: "sonnet",
      window_seconds: 7 * 86400,
      models: ["claude-sonnet"],
      label: "Weekly · Sonnet",
    }),
  ).toBe("Weekly · Sonnet");
  const credit: QuotaLimit = { id: "credits", label: "Monthly credits", remaining: 42.1, unit: "usd" };
  expect(isBalanceLimit(credit)).toBe(true);
  expect(balanceLabel(credit)).toEqual({ title: "Monthly credits", value: "$42.10 left" });
});

test("a balance in another unit, such as Codex credits, shows its amount and unit", () => {
  const credits: QuotaLimit = {
    id: "credits",
    label: "Credit balance",
    remaining: 12.5,
    unit: "credits",
    paid: true,
  };
  expect(isBalanceLimit(credits)).toBe(true);
  expect(balanceLabel(credits)).toEqual({ title: "Credit balance", value: "12.5 credits left" });
  expect(balanceLabel({ id: "tokens", remaining: 1200, unit: "tokens" }).value).toBe("1,200 tokens left");
  expect(isBalanceLimit({ id: "w", remaining: 3, unit: "credits", window_seconds: 3600 })).toBe(false);
  expect(isBalanceLimit({ id: "c", remaining: 3, limit: 10, unit: "credits" })).toBe(false);
});

test("the page renders the header mark, plan pill, full-width limits with resets, and balance", async () => {
  const now = Date.now();
  const fiveH = 5 * 3600;
  const quota = {
    fetched_at: new Date(now).toISOString(),
    quota: {
      plan: "Ultra",
      limits: [
        {
          id: "5h",
          window_seconds: fiveH,
          resets_at: Math.floor((now + 2 * 3600_000) / 1000),
          used_percent: 82,
        },
        {
          id: "wk",
          window_seconds: 7 * 86400,
          resets_at: Math.floor((now + 3 * 86_400_000) / 1000),
          used_percent: 20,
        },
        { id: "credits", label: "API credit", remaining: 42.1, unit: "usd" },
      ],
    },
  };
  const page = await open(account({ label: "studio-max", quota }));
  expect(
    all(page.root, "span").some((n) =>
      n.attributes.some((a) => a.name === "data-part" && a.value === "provider-mark"),
    ),
  ).toBe(true);
  const pill = all(page.root, "span").find((n) =>
    n.attributes.some((a) => a.name === "data-part" && a.value === "plan-pill"),
  );
  expect(pill?.childNodes.map((n) => n.textContent)).toEqual([
    "Ultra",
    "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage",
  ]);
  expect(pill?.childNodes[0]?.attributes.find((a) => a.name === "aria-hidden")?.value).toBe("true");
  expect(pill?.childNodes[1]?.attributes.find((a) => a.name === "class")?.value).toBe("sr-only");
  expect(pill?.attributes.find((a) => a.name === "title")?.value).toBe(
    "Claude Ultra: a subscription of about US$200 a month, with 20 times Pro's usage",
  );
  expect(pill?.attributes.find((a) => a.name === "data-tier")?.value).toBe("200");
  const hero = parts(page.root, "account-opening")[0];
  expect(hero && parts(hero, "plan-pill")).toHaveLength(1);
  expect(hero && parts(hero, "state-chip")[0]?.textContent).toBe("Ready");
  expect(parts(page.root, "account-callout")).toHaveLength(0);
  expect(all(page.root, "h2").map((h) => h.textContent)).toEqual(
    expect.arrayContaining(["How pluxy uses it", "Quota", "Last 7 days"]),
  );
  expect(meters(page.root)).toEqual([
    ["5-hour limit: 18% left", "18% left", `resets ${formatTime(now + 2 * 3600_000, "clock")}`],
    ["Weekly limit: 80% left", "80% left", `resets ${formatTime(now + 3 * 86_400_000, "weekday")}`],
  ]);
  expect(page.text()).not.toMatch(/at this pace|runs out (at|in|within) /i);
  expect(page.text()).toContain("$42.10 left");
});

test("an exhausted account keeps both limits", async () => {
  const now = Date.now();
  const hour = 3600_000;
  const reset = (hours: number) => Math.floor((now + hours * hour) / 1000);
  const page = await open(
    account({
      health: { state: "exhausted", until: new Date(now + hour).toISOString() },
      quota: {
        fetched_at: new Date(now).toISOString(),
        quota: {
          limits: [
            { id: "5h", window_seconds: 5 * 3600, resets_at: reset(1), used_percent: 100 },
            { id: "wk", window_seconds: 7 * 86400, resets_at: reset(72), used_percent: 90 },
          ],
        },
      },
    }),
  );
  expect(page.text()).toContain("Limit used up");
  expect(meters(page.root)).toEqual([
    ["5-hour limit: 0% left", "0% left", `resets ${formatTime(now + hour, "clock")}`],
    ["Weekly limit: 10% left", "10% left", `resets ${formatTime(now + 72 * hour, "weekday")}`],
  ]);
  expect(page.text()).not.toContain("Running out fast");
});

test("a window the provider names without a figure says Not read, and one without a limit says No limit", async () => {
  const reset = Math.floor(Date.now() / 1000) + 3600;
  const page = await open(
    account({
      quota: {
        fetched_at: new Date().toISOString(),
        quota: {
          limits: [
            { id: "5h", window_seconds: 5 * 3600, resets_at: reset },
            { id: "wk", window_seconds: 7 * 86400, unlimited: true },
            { id: "mo", window_seconds: 30 * 86400, used: 12, unit: "requests" },
          ],
        },
      },
    }),
  );
  expect(meters(page.root)).toEqual([
    ["5-hour limit: Not read", "Not read", `resets ${formatTime(reset * 1000, "clock")}`],
  ]);
  expect(page.text()).toContain("Weekly limitNo limit");
});

test("the week card shows one-decimal success rate matching Home and Usage", async () => {
  const page = await open(account(), undefined, {
    usage: [
      {
        status: 200,
        body: {
          enabled: true,
          total_requests: 86,
          success_count: 83,
          failure_count: 3,
          success_rate: 83 / 86,
          models: [{ name: "claude-sonnet", total_requests: 86, success_count: 83, failure_count: 3 }],
          providers: [],
          accounts: [],
          keys: [],
          series: [],
        },
      },
    ],
  });
  expect(page.text()).toContain("86 requests · 96.5% succeeded");
  expect(page.text()).not.toContain("Requests by computer");
  expect(
    all(page.root, "a").find((link) => attr(link, "href") === "#/usage?account=acc-1")?.textContent,
  ).toContain("See its usage");
});

test("when a provider reports no limits, the limits card names the provider and shows no meter", async () => {
  const page = await open(account({ extension: "pluxy/xai" }), undefined, {
    status: [{ status: 200, body: { extensions: [{ id: "pluxy/xai" }] } }],
    reply: (c) => (c.method === "GET" && isQuotaRead(c.path) ? { status: 422 } : undefined),
  });
  await painted();
  expect(page.text()).toContain("Grok (xAI) doesn't report quota for it.");
  expect(
    all(page.root, "div").filter((n) => n.attributes.some((a) => a.name === "role" && a.value === "meter")),
  ).toHaveLength(0);
});

test("a stale refresh sets data-stale on the account page while keeping the last data visible", async () => {
  jest.useFakeTimers();
  const none = { status: 200, body: { total_requests: 0, success_count: 0, models: [] } };
  const page = await open(account(), undefined, { usage: [none, hiccup] });
  const article = all(page.root, "article")[0];
  expect(article?.attributes.some((a) => a.name === "data-stale")).toBe(false);
  await act(async () => {
    jest.advanceTimersByTime(10_000);
  });
  await settle();
  const after = all(page.root, "article")[0];
  expect(after?.attributes.some((a) => a.name === "data-stale")).toBe(true);
});

test("initial load shows only the final-shape skeleton after the delay, without a second loading pane", async () => {
  jest.useFakeTimers();
  const pending = new Promise<Reply<unknown>>(() => {});
  const page = await open(account(), undefined, {
    reply: (c) => (c.method === "GET" && c.path === "/accounts" ? pending : undefined),
  });
  expect(
    all(page.root, "section").filter((n) =>
      n.attributes.some((a) => a.name === "data-part" && a.value === "state-pane"),
    ),
  ).toHaveLength(0);
  expect(
    all(page.root, "div").filter((n) =>
      n.attributes.some((a) => a.name === "class" && a.value === "account-skeleton"),
    ),
  ).toHaveLength(0);
  const status = all(page.root, "div").find((n) =>
    n.attributes.some((a) => a.name === "role" && a.value === "status"),
  );
  expect(status?.attributes.find((a) => a.name === "aria-busy")?.value).toBe("true");
  expect(status?.attributes.find((a) => a.name === "aria-label")?.value).toBe("Loading accounts…");

  await act(async () => {
    jest.advanceTimersByTime(200);
  });
  await settle();
  expect(
    all(page.root, "div").filter((n) =>
      n.attributes.some((a) => a.name === "class" && a.value === "account-skeleton"),
    ),
  ).toHaveLength(1);
  expect(
    all(page.root, "section").filter((n) =>
      n.attributes.some((a) => a.name === "data-part" && a.value === "state-pane"),
    ),
  ).toHaveLength(0);
});

test("a quota-only account's page shows the chip, and its switch sends quota_only both ways", async () => {
  const page = await open(account({ quota_only: true }));
  await painted();
  expect(page.text()).toContain("Quota only");
  const [use] = parts(page.root, "account-use");
  if (!use) throw new Error("no quota switch");
  const [requests, quota] = all(use, "input");
  if (!requests || !quota) throw new Error("the switch has no two choices");
  expect(requests.parentNode?.textContent).toBe("Use for requests");
  expect(quota.parentNode?.textContent).toBe("Only show its quota");
  expect(quota.checked).toBe(true);
  await act(async () => {
    requests.dispatchEvent(new Event("change"));
  });
  await settle();
  expect(page.changes()).toEqual([{ method: "PATCH", path: "/accounts/acc-1", body: { quota_only: false } }]);
});

test("a quota-only account offers no test; a Claude subscription checks quota and an API key sends a request", async () => {
  const watched = await open(account({ quota_only: true }));
  await painted();
  expect(controls(watched.root, "Send a test request")).toHaveLength(0);
  expect(controls(watched.root, "Check subscription quota")).toHaveLength(0);
  expect(watched.root.textContent).not.toContain("Test with");
  expect(watched.root.textContent).toContain("Models it serves");
  restoreDom();
  const working = await open(account({ kind: "api_key" }));
  await painted();
  expect(controls(working.root, "Send a test request")).toHaveLength(1);
  restoreDom();
  const subscription = await open(account());
  await painted();
  expect(controls(subscription.root, "Check subscription quota")).toHaveLength(1);
  expect(subscription.root.textContent).not.toContain("Test with");
});

test("an account that takes requests can be switched to only show its quota, and has no chip", async () => {
  const page = await open(account());
  await painted();
  expect(page.text()).not.toContain("Quota only");
  const [use] = parts(page.root, "account-use");
  const quota = use && all(use, "input")[1];
  if (!quota) throw new Error("no Only show its quota choice");
  await act(async () => {
    quota.dispatchEvent(new Event("change"));
  });
  await settle();
  expect(page.changes()).toEqual([{ method: "PATCH", path: "/accounts/acc-1", body: { quota_only: true } }]);
});

test("a quota reader's account shows the chip and no switch, and one set in the settings file has no switch", async () => {
  const reader = await open(account({ quota_only: true }), undefined, {
    reply: (c) =>
      c.method === "GET" && c.path === "/packages"
        ? { status: 200, body: { packages: [{ id: "pluxy/claude", kinds: ["quota_reader"] }] } }
        : undefined,
  });
  await painted();
  expect(reader.text()).toContain("Quota only");
  expect(reader.text()).toContain(
    "Claude only reads quota, so pluxy shows this account's quota and sends it no requests.",
  );
  expect(parts(reader.root, "account-use").flatMap((n) => all(n, "input"))).toHaveLength(0);
  restoreDom();
  const fromFile = await open(account({ source: "config", quota_only: true }));
  await painted();
  expect(fromFile.text()).toContain("Quota only");
  expect(parts(fromFile.root, "account-use")).toHaveLength(0);
});

test("Check now keeps the quota it read on the page, with no second read and no Reading quota…", async () => {
  const now = Date.now();
  const reading = (used: number) => ({
    status: 200,
    body: {
      fetched_at: new Date(now).toISOString(),
      quota: {
        limits: [
          {
            id: "5h",
            window_seconds: 5 * 3600,
            resets_at: Math.floor((now + 3600_000) / 1000),
            used_percent: used,
          },
        ],
      },
    },
  });
  const until = new Date(now + 3600_000).toISOString();
  const page = await open(account({ kind: "oauth", health: { state: "exhausted", until } }), undefined, {
    reply: (c) => (c.method === "GET" && isQuotaRead(c.path) ? reading(100) : undefined),
  });
  await painted();
  const reads = () => page.calls.filter((c) => isQuotaRead(c.path)).length;
  const before = reads();
  const check = all(page.root, "button").find((n) => n.textContent === "Check now");
  if (!check) throw new Error("no Check now");
  await click(check);
  await painted();
  expect(reads()).toBe(before + 1);
  expect(page.text()).not.toContain("Reading quota");
  expect(page.text()).toContain("5-hour");
  expect(page.text()).toContain("Checked just now");
});

test("More options names the ID tools know only when it differs from the account's own", async () => {
  const same = await open(account({ public_id: "acc-1" }));
  expect(same.text()).not.toContain("Known to tools as");
  restoreDom();
  forgetWindows();
  const other = await open(account({ public_id: "acc_1234abcd" }));
  expect(other.text()).toContain("Known to tools asacc_1234abcd");
});

test("Models it serves shows a pool as one name with its members, a rename with the model it uses, and copies a name on click", async () => {
  const written: string[] = [];
  const clipboard = Object.getOwnPropertyDescriptor(globalThis.navigator, "clipboard");
  Object.defineProperty(globalThis.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text: string) => void written.push(text) },
  });
  try {
    const page = await open(account(), undefined, {
      reply: (c) =>
        c.method === "GET" && c.path === "/accounts/acc-1/models"
          ? {
              status: 200,
              body: {
                models: [
                  { id: "glm-5", names: ["fast"] },
                  { id: "kimi-k2.5", names: ["fast"] },
                  { id: "claude-opus-4", names: ["claude-opus-4", "opus"] },
                  { id: "rate-limited", names: [], excluded: true },
                ],
              },
            }
          : undefined,
    });
    await painted();
    const [list] = parts(page.root, "account-models");
    if (!list) throw new Error("no Models it serves");
    const items = all(list, "li").map((li) => li.textContent);
    expect(items).toEqual(["fastpool: glm-5, kimi-k2.5", "claude-opus-4", "opususes claude-opus-4"]);
    expect(list.textContent).toContain(
      "A pool takes turns between its models, and moves to the next when one fails before answering.",
    );
    expect(list.textContent).toContain("Click a model name to copy it.");
    expect(list.textContent).toContain("1 model hidden by its settings.");
    const copy = all(list, "button").find(
      (b) => b.attributes.find((a) => a.name === "aria-label")?.value === "Copy fast",
    );
    if (!copy) throw new Error("no copy button for fast");
    await click(copy);
    expect(written).toEqual(["fast"]);
    expect(list.textContent).toContain("fastCopied");
  } finally {
    if (clipboard) Object.defineProperty(globalThis.navigator, "clipboard", clipboard);
    else Reflect.deleteProperty(globalThis.navigator, "clipboard");
  }
});

const signInPosts = (page: { calls: Call[] }) =>
  page.calls.filter((c) => c.method === "POST" && c.path === "/accounts/acc-1/login").map((c) => c.body);

async function giveProxy(root: FakeNode, address: string) {
  const summary = all(root, "summary").find((n) => n.textContent === "Sign in through a proxy");
  if (!summary) throw new Error("no proxy disclosure");
  await click(summary);
  const input = all(root, "label")
    .find((l) => l.textContent.startsWith("Proxy address"))
    ?.childNodes.flatMap((c) => all(c, "input"))[0];
  if (!input) throw new Error("no proxy field");
  input.value = address;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
}

const RESTART = "Start the sign-in again with this proxy";

const starting = (root: FakeNode, method: string) => {
  const found = all(root, "button").find(
    (n) => n.attributes.find((a) => a.name === "aria-label")?.value === `Start: ${method}`,
  );
  if (!found) throw new Error(`no start button for ${method}`);
  return found;
};

test("signing in again can be started over through a proxy, waiting out the sign-in it replaces", async () => {
  let asked = 0;
  const page = await open(account({ state: "reauth_required" }), "#/accounts/acc-1/sign-in", {
    reply: (c) => {
      if (c.method === "POST" && c.path === "/accounts/acc-1/login" && ++asked === 2)
        return {
          status: 409,
          error: {
            code: "login_running",
            message: 'a login for account "acc-1" is already running (login-1)',
            login: "login-1",
          },
        };
      return pendingSignIn(c);
    },
  });
  await painted();
  expect(page.text()).not.toContain("Keep using it");
  expect(controls(page.root, RESTART)).toHaveLength(0);
  await giveProxy(page.root, "127.0.0.1:1080");
  await click(button(page.root, RESTART));
  expect(page.text()).toContain("Use an http, https, socks5 or socks5h address");
  expect(signInPosts(page)).toEqual([{ method: "browser", input: {} }]);

  const input = all(page.root, "input").find((n) => n.value === "127.0.0.1:1080");
  if (!input) throw new Error("no proxy field");
  input.value = "socks5h://127.0.0.1:1080";
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
  await click(button(page.root, RESTART));
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 1200));
  });
  await painted();
  const through = { method: "browser", input: {}, login_proxy_url: "socks5h://127.0.0.1:1080" };
  expect(signInPosts(page).slice(1)).toEqual([through, through]);
  expect(page.changes().map((c) => `${c.method} ${c.path}`)).toContain("DELETE /logins/login-1");
  expect(page.text()).not.toContain("already running");
  expect(controls(page.root, "Open sign-in page")).toHaveLength(1);
  expect(controls(page.root, RESTART)).toHaveLength(0);
});

function signInHeldByAnOldOne(refusedCancels: number) {
  let running = false;
  let cancels = 0;
  return (c: Call) => {
    if (c.method === "POST" && c.path === "/accounts/acc-1/login") {
      if (running)
        return {
          status: 409,
          error: {
            code: "login_running",
            message: 'a login for account "acc-1" is already running (login-1)',
            login: "login-1",
          },
        };
      running = true;
      return pendingSignIn(c);
    }
    if (c.method === "DELETE" && c.path === "/logins/login-1") {
      if (++cancels <= refusedCancels)
        return { status: 500, error: { code: "internal", message: "core is busy" } };
      running = false;
    }
    return pendingSignIn(c);
  };
}

async function restartThroughProxy(reply: (c: Call) => Reply<unknown> | undefined) {
  const page = await open(account({ state: "reauth_required" }), "#/accounts/acc-1/sign-in", { reply });
  await painted();
  await giveProxy(page.root, "socks5h://127.0.0.1:1080");
  await click(button(page.root, RESTART));
  return page;
}

const waitOutRetry = () =>
  act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 1200));
  });

const cancels = (page: { changes(): Call[] }) =>
  page.changes().filter((c) => c.method === "DELETE" && c.path === "/logins/login-1").length;

test("starting the sign-in over through a proxy cancels the sign-in core names when the old page could not", async () => {
  const page = await restartThroughProxy(signInHeldByAnOldOne(1));
  await waitOutRetry();
  await painted();
  expect(cancels(page)).toBe(2);
  expect(page.text()).not.toContain("already running");
  expect(controls(page.root, "Open sign-in page")).toHaveLength(1);
});

test("a cancel core refuses stays on the page, with a way to cancel the running sign-in again", async () => {
  const page = await restartThroughProxy(signInHeldByAnOldOne(2));
  await waitOutRetry();
  await painted();
  expect(page.text()).toContain("Could not cancel the sign-in that is still running: core is busy");
  expect(controls(page.root, "Open sign-in page")).toHaveLength(0);
  await click(button(page.root, "Cancel the running sign-in and start again"));
  await waitOutRetry();
  await painted();
  expect(cancels(page)).toBe(3);
  expect(page.text()).not.toContain("Could not cancel");
  expect(controls(page.root, "Open sign-in page")).toHaveLength(1);
});

test("a sign-in another client starts after a restart through a proxy is not cancelled by this page", async () => {
  let posts = 0;
  const held = (id: string) => ({
    status: 409,
    error: {
      code: "login_running",
      message: `a login for account "acc-1" is already running (${id})`,
      login: id,
    },
  });
  const page = await open(account({ state: "reauth_required" }), "#/accounts/acc-1/sign-in", {
    reply: (c) => {
      if (c.method === "GET" && c.path === "/login-methods")
        return {
          status: 200,
          body: {
            extensions: [
              {
                extension: "pluxy/claude",
                methods: [
                  { method: "browser", kind: "browser", label: "Browser" },
                  { method: "device", kind: "browser", label: "Device" },
                ],
              },
            ],
          },
        };
      if (c.method === "POST" && c.path === "/accounts/acc-1/login") {
        posts++;
        if (posts === 2) return held("login-1");
        if (posts === 4) return held("login-cli");
      }
      return pendingSignIn(c);
    },
  });
  await painted();
  await click(starting(page.root, "Browser"));
  await giveProxy(page.root, "socks5h://127.0.0.1:1080");
  await click(button(page.root, RESTART));
  await waitOutRetry();
  await painted();
  expect(cancels(page)).toBe(2);
  await click(button(page.root, "Cancel"));
  await painted();
  await click(starting(page.root, "Device"));
  await waitOutRetry();
  await painted();
  expect(posts).toBe(4);
  expect(page.changes().filter((c) => c.path === "/logins/login-cli")).toEqual([]);
  expect(page.text()).toContain("A sign-in for this account is already running.");
});

test("account sharing separates each computer's selection from its report", async () => {
  const a = account({ only_for: ["codex"] });
  const fromHome = {
    id: a.id,
    name: "Team",
    extension: a.extension,
    source: "home",
    state: "ok",
    quota_only: false,
  };
  const status = { current: true, accounts: [fromHome], packages: [], reported_at: "2026-12-25T12:00:00Z" };
  const device = { online: true, status, linked_at: status.reported_at, match: "sea-star" };
  const devices = [
    { ...device, id: "a", name: "Studio", group: "Work", limited_to: [a.id] },
    { ...device, id: "b", name: "Travel", online: false, limited_to: [] },
    { ...device, id: "c", name: "Desk", limited_to: ["another"] },
    { ...device, id: "d", name: "Old", held_back: { accounts: 1 } },
    { ...device, id: "e", name: "Lab", missing_providers: ["pluxy/claude"] },
    {
      ...device,
      id: "f",
      name: "Local",
      status: { ...status, accounts: [{ ...fromHome, source: "login" }] },
    },
  ];
  const page = await open(a, undefined, {
    reply: ({ path }) =>
      path === "/devices"
        ? { status: 200, body: { devices, accounts: [{ id: a.id, lent: true }] } }
        : undefined,
  });
  await painted();
  expect(page.text()).toContain("4 of 6 set to receive it");
  await click(button(page.root, "Show all 6 computers"));
  const row = (id: string) =>
    all(page.root, "a").find((n) => attr(n, "href") === `#/devices/${id}`)?.textContent;
  expect(row("a")).toContain("Work");
  expect(row("a")).toContain("Ready");
  expect(row("b")).toContain("No accounts");
  expect(row("b")).toContain("Offline");
  expect(row("b")).not.toContain("Ready");
  expect(row("c")).toContain("Not selected");
  expect(row("d")).toContain("Update pluxy");
  expect(row("e")).toContain("Provider unavailable");
  expect(row("f")).toContain("No report for this account");
  expect(page.calls.filter((c) => c.path === "/devices")).toHaveLength(1);
});

test("an account lent by your home says so and where it is managed, offers Turn off, and no edit or remove", async () => {
  const a = account({ source: "home", kind: "api_key", label: "Team key" });
  const page = await open(a, `#/accounts/${a.id}`, {
    reply: (call) =>
      call.method === "GET" && call.path === "/link"
        ? {
            status: 200,
            body: {
              state: "linked",
              core_id: "c".repeat(32),
              name: "laptop",
              home: { core_id: "b".repeat(32), name: "server", address: "http://192.168.1.20:7589" },
            },
          }
        : undefined,
  });
  await painted();
  expect(page.text()).toContain("From your home");
  expect(page.text()).toContain("Managed on your home server.");
  expect(all(page.root, "a").find((n) => attr(n, "href") === "#/devices/home")?.textContent).toContain(
    "server",
  );
  expect(page.calls.some((c) => c.path === "/devices")).toBe(false);
  expect(controls(page.root, "Turn off")).toHaveLength(1);
  expect(controls(page.root, "Edit settings")).toHaveLength(0);
  expect(controls(page.root, "Remove…")).toHaveLength(0);
  expect(controls(page.root, "Rename")).toHaveLength(0);
});

const linkedHome = (call: Call): Reply<unknown> | undefined =>
  call.method === "GET" && call.path === "/link"
    ? {
        status: 200,
        body: {
          state: "linked",
          connection: "online",
          core_id: "c".repeat(32),
          name: "laptop",
          home: { core_id: "b".repeat(32), name: "server", address: "http://192.168.1.20:7589" },
        },
      }
    : undefined;

const moveText = (root: FakeNode) => parts(root, "account-move")[0]?.textContent ?? "";

async function askToMove(a: Account) {
  const page = await open(a, undefined, { reply: linkedHome });
  await painted();
  await click(controls(page.root, "Move to your home")[0] as FakeNode);
  return page;
}

test("the Move dialog names the refresh token for a subscription sign-in", async () => {
  const page = await askToMove(account({ kind: "oauth" }));
  expect(moveText(page.root)).toContain("server takes this sign-in, refresh token included");
  expect(moveText(page.root)).toContain("only your home refreshes it");
  expect(controls(page.root, "Move the sign-in")).toHaveLength(1);
  expect(controls(page.root, "Move the API key")).toHaveLength(0);
});

test("the Move dialog names the API key, and no refresh token, for an API-key account", async () => {
  const page = await askToMove(account({ kind: "api_key" }));
  expect(moveText(page.root)).toContain("server takes this API key and lends it back to this pluxy");
  expect(moveText(page.root)).toContain("Your home keeps this API key");
  expect(moveText(page.root)).not.toMatch(/refresh/i);
  expect(controls(page.root, "Move the API key")).toHaveLength(1);
  expect(controls(page.root, "Move the sign-in")).toHaveLength(0);
});

test("the Move dialog promises no refresh token for an account of an unknown kind", async () => {
  const page = await askToMove(account({ kind: undefined }));
  expect(moveText(page.root)).toContain("server takes this sign-in and lends it back to this pluxy");
  expect(moveText(page.root)).not.toMatch(/refresh/i);
});

test("an API-key account with a move pending does not say it is not refreshed", async () => {
  const a = account({ kind: "api_key", moving: { home: "b".repeat(32), since: "2026-12-01T10:00:00Z" } });
  const page = await open(a, undefined, { reply: linkedHome });
  await painted();
  expect(moveText(page.root)).toContain("This API key is moving to your home.");
  expect(moveText(page.root)).not.toMatch(/refresh/i);
});

test("after a move the page waits for the account to come back from your home, and shows it, with no reload", async () => {
  jest.useFakeTimers();
  const own = account({ kind: "api_key" });
  const lent = account({ kind: "api_key", source: "home" });
  let moved = false;
  let listsSinceMove = 0;
  const page = await open(own, undefined, {
    reply: (call) => {
      if (call.method === "POST" && call.path === "/accounts/acc-1/move-to-home") {
        moved = true;
        return { status: 200, body: { account: "acc-1", home: { name: "server" } } };
      }
      if (call.method === "GET" && call.path === "/accounts" && moved) {
        listsSinceMove++;
        return { status: 200, body: { accounts: listsSinceMove < 3 ? [] : [lent] } };
      }
      return linkedHome(call);
    },
  });
  await settle();
  await click(controls(page.root, "Move to your home")[0] as FakeNode);
  await click(controls(page.root, "Move the API key")[0] as FakeNode);
  await settle();
  expect(page.text()).not.toContain("This account is not in pluxy.");
  expect(page.text()).toContain("Moving to your home…");
  for (let i = 0; i < 4; i++) {
    await act(async () => {
      jest.advanceTimersByTime(500);
    });
    await settle();
  }
  expect(page.text()).not.toContain("This account is not in pluxy.");
  expect(page.text()).not.toContain("Moving to your home…");
  expect(page.text()).toContain("From your home");
});

test("an account that never comes back after a move is reported as not in pluxy once the wait is over", async () => {
  jest.useFakeTimers();
  let moved = false;
  const page = await open(account({ kind: "api_key" }), undefined, {
    reply: (call) => {
      if (call.method === "POST" && call.path === "/accounts/acc-1/move-to-home") {
        moved = true;
        return { status: 200, body: { account: "acc-1", home: { name: "server" } } };
      }
      if (call.method === "GET" && call.path === "/accounts" && moved)
        return { status: 200, body: { accounts: [] } };
      return linkedHome(call);
    },
  });
  await settle();
  await click(controls(page.root, "Move to your home")[0] as FakeNode);
  await click(controls(page.root, "Move the API key")[0] as FakeNode);
  await settle();
  expect(page.text()).toContain("Moving to your home…");
  await act(async () => {
    jest.advanceTimersByTime(21_000);
  });
  await settle();
  expect(page.text()).toContain("This account is not in pluxy.");
});

test("a Claude subscription without readable quota windows shows why no percentage is available", async () => {
  const page = await open(account(), undefined, {
    reply: (c) =>
      c.method === "GET" && c.path === "/accounts/acc-1/quota"
        ? { status: 200, body: { quota: { limits: [] }, fetched_at: new Date().toISOString() } }
        : undefined,
  });
  await click(button(page.root, "Check subscription quota"));
  expect(page.text()).toContain("No readable usage limits");
  expect(page.text()).not.toContain("Quota checked");
  expect(page.changes()).toEqual([]);
});

const usageReads = [
  "/accounts",
  "/usage/events?before=0&limit=30&since=7d&account=acc-1",
  `/usage?${usageQuery()}&account=acc-1`,
];
const wholePage = [...usageReads, "/chains", "/packages", "/status"].sort();

async function followed(reply?: (call: Call) => Reply<unknown> | undefined) {
  jest.useFakeTimers();
  let send: ((event: CoreEvent) => void) | undefined;
  let disconnect: (() => void) | undefined;
  const page = await open(account(), undefined, {
    reply,
    stream(_types, on, ended) {
      send = on;
      disconnect = ended;
      return () => {
        send = undefined;
      };
    },
  });
  const emit = async (type: string) => {
    await act(async () => send?.({ type, id: 1, at: new Date().toISOString() }));
    await settle();
  };
  const tick = async () => {
    page.calls.length = 0;
    await act(async () => {
      jest.advanceTimersByTime(10_000);
    });
    await settle();
    return page.calls
      .map((c) => c.path)
      .filter((path) => wholePage.includes(path))
      .sort();
  };
  return { ...page, emit, tick, disconnect: () => act(async () => disconnect?.()) };
}

test("while core's events arrive, the page reads its setup again only after one says it changed", async () => {
  const page = await followed();
  await page.emit("ready");
  expect(await page.tick()).toEqual(wholePage);
  expect(await page.tick()).toEqual(usageReads);
  for (const type of ["package.changed", "config.changed", "link.changed", "core.started"]) {
    await page.emit(type);
    expect(await page.tick()).toEqual(wholePage);
    expect(await page.tick()).toEqual(usageReads);
  }
});

test("a change that no event reports still shows within a minute of the setup's last read", async () => {
  const page = await followed();
  await page.emit("ready");
  const rounds = [];
  for (let i = 0; i < 8; i++) rounds.push((await page.tick()).length);
  expect(rounds).toEqual([6, 3, 3, 3, 3, 3, 6, 3]);
});

test("without core's events every round reads the whole page, and so does the first one after they return", async () => {
  const page = await followed();
  await page.emit("ready");
  await page.tick();
  expect(await page.tick()).toEqual(usageReads);
  await page.disconnect();
  expect(await page.tick()).toEqual(wholePage);
  expect(await page.tick()).toEqual(wholePage);
  await page.emit("ready");
  expect(await page.tick()).toEqual(wholePage);
  expect(await page.tick()).toEqual(usageReads);
});

test("a setup read that failed is tried again on the next round", async () => {
  let broken = false;
  const page = await followed(({ path }) => (broken && path === "/packages" ? hiccup : undefined));
  await page.emit("ready");
  await page.tick();
  broken = true;
  await page.emit("package.changed");
  expect(await page.tick()).toEqual(wholePage);
  expect(await page.tick()).toEqual([...usageReads, "/packages"].sort());
  broken = false;
  await page.tick();
  expect(await page.tick()).toEqual(usageReads);
});

test("Linked computers respects quota only while keeping local problems visible", async () => {
  const a = account({ quota_only: true });
  const reported = {
    id: a.id,
    name: "Team",
    extension: a.extension,
    source: "home",
    state: "ok",
    quota_only: true,
  };
  const status = { current: true, accounts: [reported], packages: [], reported_at: "2026-12-25T12:00:00Z" };
  const devices = [
    { id: "a", name: "Studio", online: true, status },
    { id: "c", name: "Lab", online: false, status },
    {
      id: "b",
      name: "Desk",
      online: true,
      status: { ...status, accounts: [{ ...reported, disabled: true }] },
    },
  ];
  const page = await open(a, undefined, {
    reply: ({ path }) =>
      path === "/devices"
        ? { status: 200, body: { devices, accounts: [{ id: a.id, lent: true }] } }
        : undefined,
  });
  await painted();
  expect(page.text()).toContain("Last report · Quota only");
  expect(page.text()).toContain("Before disconnect · Quota only");
  expect(page.text()).toContain("Last report · Turned off");
  expect(page.text()).not.toContain("Last report · Ready");
});
