import { afterEach, expect, test } from "bun:test";
import type { ComponentChildren } from "preact";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { ConfigDocument } from "../kit/api/config";
import type { CoreSettings } from "../kit/api/settings";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { AlertsPage } from "../kit/pages/alerts";
import { accessWarning } from "../kit/pages/configAccess.rules";
import { GeneralPage } from "../kit/pages/general";
import { LoggingPage } from "../kit/pages/logging";
import { ModelsPage } from "../kit/pages/models";
import { NetworkPage } from "../kit/pages/network";
import { ThemesPage } from "../kit/pages/themes";
import { UpdatesPage } from "../kit/pages/updates";
import { PrivacyContext, PrivacyState, privacyMasks } from "../kit/privacy";
import { overlays, Shell } from "../kit/shell";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, fakeWindow, mountIn, restoreDom, settle } from "./fakeDom";
import { settingsFixture } from "./settingsFixture";
import { SETTINGS_SCHEMA } from "./settingsSchema";
import { setup, stubStyleSheets } from "./themeHarness";

const unmounts: (() => Promise<void>)[] = [];
const hadLocation = Object.getOwnPropertyDescriptor(globalThis, "location");

afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  if (hadLocation) Object.defineProperty(globalThis, "location", hadLocation);
  else Reflect.deleteProperty(globalThis, "location");
  restoreDom();
});

const SETTINGS: CoreSettings = settingsFixture();

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(
  opts: {
    settings?: Partial<CoreSettings>;
    format?: ConfigDocument["format"];
    features?: Feature[];
    address?: string;
    restartCore?: () => Promise<void>;
    answer?: (call: Call) => Reply<unknown> | Promise<Reply<unknown>> | undefined;
  } = {},
) {
  const calls: Call[] = [];
  const base = (): CoreSettings => structuredClone({ ...SETTINGS, ...opts.settings });
  const format = opts.format ?? "json";
  const host = {
    address: opts.address ?? "http://127.0.0.1:8317",
    restartCore: opts.restartCore,
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      const call = { method, path, body };
      calls.push(call);
      const own = await opts.answer?.(call);
      if (own) return own;
      if (method === "GET" && path === "/settings/schema") return { status: 200, body: SETTINGS_SCHEMA };
      if (method === "GET" && path === "/settings") return { status: 200, body: base() };
      if (method === "PATCH" && path === "/settings") return { status: 200, body: base() };
      if (method === "GET" && path === "/config")
        return { status: 200, body: { format, hash: "h1", content: "{}\n" } };
      if (method === "GET" && path === "/status")
        return {
          status: 200,
          body: {
            safe_mode: false,
            desired: { revision: 1, at: "2026-12-01T00:00:00Z" },
            active: { revision: 1, at: "2026-12-01T00:00:00Z" },
            extensions: [],
            version: "dev",
            commit: "unknown",
            built: "unknown",
          },
        };
      if (method === "GET" && path === "/models") return { status: 200, body: { models: [] } };
      if (method === "GET" && path === "/accounts") return { status: 200, body: { accounts: [] } };
      return { status: 404, error: { code: "not_found", message: "no such call" } };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set<Feature>(opts.features ?? []),
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const mount = async (ui: ComponentChildren) => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(false)}>{ui}</PrivacyContext.Provider>
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return {
    host,
    calls,
    patches: () => calls.filter((c) => c.method === "PATCH" && c.path === "/settings").map((c) => c.body),
    logging: () => {
      Object.defineProperty(globalThis, "location", {
        configurable: true,
        writable: true,
        value: { hash: "#/settings/logging" },
      });
      return mount(<LoggingPage />);
    },
    updates: () => mount(<UpdatesPage />),
    network: () => mount(<NetworkPage />),
    models: () => mount(<ModelsPage />),
  };
}

const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;
const descend = (n: FakeNode): FakeNode[] => [n, ...n.childNodes.flatMap(descend)];
const row = (root: FakeNode, name: string) => {
  const found = descend(root).find(
    (n) =>
      attr(n, "data-part") === "setting-row" &&
      descend(n).some((c) => attr(c, "class") === "setting-name" && c.textContent === name),
  );
  if (!found) throw new Error(`no row ${name}`);
  return found;
};
const inputOf = (root: FakeNode, label: string) => {
  const found = all(row(root, label), "input")[0];
  if (!found) throw new Error(`no input ${label}`);
  return found;
};
const textareaOf = (root: FakeNode, label: string) => {
  const found = all(row(root, label), "textarea")[0];
  if (!found) throw new Error(`no textarea ${label}`);
  return found;
};
const fieldsetOf = (r: FakeNode) => all(r, "fieldset")[0] as FakeNode;
const isDisabled = (n: FakeNode) => Boolean((n as unknown as { disabled?: boolean }).disabled);
const buttonIn = (r: FakeNode, text: string) => all(r, "button").find((b) => b.textContent === text);

const flip = async (input: FakeNode, checked: boolean) => {
  await act(async () => {
    input.checked = checked;
    input.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await settle();
};
const typeIn = async (input: FakeNode, value: string) => {
  await act(async () => {
    input.value = value;
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const blur = async (input: FakeNode) => {
  await act(async () => {
    input.dispatchEvent(new Event("blur"));
  });
  await settle();
};
const press = async (btn: FakeNode) => {
  await act(async () => {
    btn.dispatchEvent(new Event("click", { bubbles: true }));
  });
  await settle();
};

const YAML_REASON =
  "Your settings file is a CLIProxyAPI config.yaml, which has no place for this. pluxy keeps it in its own config.json.";

test("Logging: Keep history for (days) reads, saves, disables when usage is off, and disables on yaml", async () => {
  const w = world();
  const { root } = await w.logging();
  const days = inputOf(root, "Keep history for (days)");
  expect(days.value).toBe("90");
  await typeIn(days, "30");
  await blur(days);
  expect(w.patches()).toEqual([{ usage: { keep_days: 30 } }]);

  const off = world({
    settings: {
      usage: { ...SETTINGS.usage, enabled: false },
    },
  });
  const { root: offRoot } = await off.logging();
  const offRow = row(offRoot, "Keep history for (days)");
  expect(isDisabled(fieldsetOf(offRow))).toBe(true);
  expect(offRow.textContent).toContain("Turn on Keep a record of requests first.");

  const yaml = world({ format: "yaml" });
  const { root: yamlRoot } = await yaml.logging();
  const yamlRow = row(yamlRoot, "Keep history for (days)");
  expect(isDisabled(fieldsetOf(yamlRow))).toBe(true);
  expect(yamlRow.textContent).toContain(YAML_REASON);
});

test("Logging: Keep history for (days) keeps the typed text on refusal and updates after a later save", async () => {
  let refuse = true;
  let savedDays = 90;
  const w = world({
    answer: (c) => {
      if (c.method === "GET" && c.path === "/settings") {
        return {
          status: 200,
          body: {
            ...structuredClone(SETTINGS),
            usage: { ...SETTINGS.usage, keep_days: savedDays },
          },
        };
      }
      if (c.method === "PATCH" && c.path === "/settings") {
        if (refuse) {
          return {
            status: 400,
            error: { code: "invalid_request", message: "keep_days must be at most 365" },
          };
        }
        const next = (c.body as { usage?: { keep_days?: number } }).usage?.keep_days;
        if (typeof next === "number") savedDays = next;
        return {
          status: 200,
          body: {
            ...structuredClone(SETTINGS),
            usage: { ...SETTINGS.usage, keep_days: savedDays },
          },
        };
      }
      return undefined;
    },
  });
  const { root } = await w.logging();
  const days = inputOf(root, "Keep history for (days)");
  expect(days.value).toBe("90");
  await typeIn(days, "999");
  await blur(days);
  expect(days.value).toBe("999");
  expect(row(root, "Keep history for (days)").textContent).toContain("keep_days must be at most 365");

  refuse = false;
  await typeIn(days, "30");
  await blur(days);
  expect(days.value).toBe("30");
  expect(row(root, "Keep history for (days)").textContent).not.toContain("keep_days must be at most 365");
});

test("Updates: extension switches and model catalogue switch read, save, disable until check is on, and handle yaml / 409", async () => {
  const w = world();
  const { root } = await w.updates();
  const autoRow = row(root, "Install verified extension updates by themselves");
  expect(isDisabled(fieldsetOf(autoRow))).toBe(true);
  expect(autoRow.textContent).toContain("Turn on Check for extension updates every day first.");

  const checkBox = inputOf(root, "Check for extension updates every day");
  expect(checkBox.checked).toBe(false);
  await flip(checkBox, true);
  expect(w.patches()).toEqual([{ packages: { update_check: true } }]);

  const catBox = inputOf(root, "Keep model prices and limits up to date");
  expect(catBox.checked).toBe(true);
  await flip(catBox, false);
  expect(w.patches()[1]).toEqual({ models: { catalogue_refresh: false } });

  const wOn = world({ settings: { packages: { update_check: true, auto_update: false } } });
  const { root: onRoot } = await wOn.updates();
  const autoBox = inputOf(onRoot, "Install verified extension updates by themselves");
  expect(isDisabled(fieldsetOf(row(onRoot, "Install verified extension updates by themselves")))).toBe(false);
  await flip(autoBox, true);
  expect(wOn.patches()).toEqual([{ packages: { auto_update: true } }]);

  const yaml = world({ format: "yaml" });
  const { root: yamlRoot } = await yaml.updates();
  const yamlCat = row(yamlRoot, "Keep model prices and limits up to date");
  expect(isDisabled(fieldsetOf(yamlCat))).toBe(true);
  expect(yamlCat.textContent).toContain(YAML_REASON);

  const conflict = world({
    answer: (c) =>
      c.method === "PATCH"
        ? { status: 409, error: { code: "conflict", message: "config.yaml cannot store this" } }
        : undefined,
  });
  const { root: cRoot } = await conflict.updates();
  await flip(inputOf(cRoot, "Keep model prices and limits up to date"), false);
  expect(row(cRoot, "Keep model prices and limits up to date").textContent).toContain(
    "config.yaml cannot store this",
  );
});

test("Network HTTPS: reads and saves tls fields, shows tls_after_restart values and pending note, handles refusal and httpOnly", async () => {
  const noFiles = world({ settings: { tls: { enable: false, cert: "/a.pem", key: "" } } });
  const { root: nfRoot } = await noFiles.network();
  const noFilesRow = row(nfRoot, "Use HTTPS");
  expect(isDisabled(fieldsetOf(noFilesRow))).toBe(true);
  expect(noFilesRow.textContent).toContain("Set the certificate file and the key file first.");

  const w = world({
    settings: { tls: { enable: false, cert: "/a.pem", key: "/b.pem" } },
    answer: (c) => {
      if (c.method === "PATCH" && c.path === "/settings") {
        return {
          status: 400,
          error: { code: "invalid_request", message: "the certificate and key do not load" },
        };
      }
      return undefined;
    },
  });
  const { root } = await w.network();
  await flip(inputOf(root, "Use HTTPS"), true);
  expect(w.patches()).toHaveLength(0);
  const confirm = buttonIn(all(root, "dialog")[0] as FakeNode, "Turn on HTTPS") as FakeNode;
  await press(confirm);
  expect(w.patches()).toEqual([{ tls: { enable: true } }]);
  expect(row(root, "Use HTTPS").textContent).toContain("the certificate and key do not load");

  const wCert = world();
  const { root: certRoot } = await wCert.network();
  await typeIn(inputOf(certRoot, "Certificate file"), "/etc/pluxy/cert.pem");
  await blur(inputOf(certRoot, "Certificate file"));
  await typeIn(inputOf(certRoot, "Key file"), "/etc/pluxy/key.pem");
  await blur(inputOf(certRoot, "Key file"));
  expect(wCert.patches()).toEqual([
    { tls: { cert: "/etc/pluxy/cert.pem" } },
    { tls: { key: "/etc/pluxy/key.pem" } },
  ]);

  const pending = world({
    settings: {
      tls: { enable: false, cert: "", key: "" },
      tls_after_restart: { enable: true, cert: "/a.pem", key: "/b.pem" },
    },
  });
  const { root: pRoot } = await pending.network();
  expect(inputOf(pRoot, "Use HTTPS").checked).toBe(true);
  expect(inputOf(pRoot, "Certificate file").value).toBe("/a.pem");
  expect(inputOf(pRoot, "Key file").value).toBe("/b.pem");
  expect(row(pRoot, "Use HTTPS").textContent).toContain("Saved. Until pluxy restarts, it answers over http.");

  const pendingHttps = world({
    settings: {
      tls: { enable: true, cert: "/a.pem", key: "/b.pem" },
      tls_after_restart: { enable: false, cert: "", key: "" },
    },
  });
  const { root: phRoot } = await pendingHttps.network();
  expect(row(phRoot, "Use HTTPS").textContent).toContain(
    "Saved. Until pluxy restarts, it answers over https.",
  );

  const httpOnly = world({ features: ["httpOnly"] });
  const { root: hRoot } = await httpOnly.network();
  const httpsRow = row(hRoot, "Use HTTPS");
  expect(isDisabled(fieldsetOf(httpsRow))).toBe(true);
  expect(httpsRow.textContent).toContain(
    "This app reaches the pluxy it runs over http://, so HTTPS can be turned on only for a pluxy you connect to.",
  );
});

test("Network HTTPS: warns on scheme change, skips warning when scheme matches, disables cert/key while on, and lets httpOnly turn HTTPS off", async () => {
  expect(
    accessWarning("tls.enable", true, { fromThisComputer: true, reachedAt: "http://127.0.0.1:8317" }),
  ).toEqual({
    title: "Turn on HTTPS?",
    body: [
      "This page is open at 127.0.0.1:8317. After pluxy next starts it answers only over https://, so open this page at https://127.0.0.1:8317 then. Tools set up with an http:// address need it changed too.",
    ],
    yes: "Turn on HTTPS",
    no: "Keep it off",
  });
  expect(
    accessWarning("tls.enable", false, { fromThisComputer: true, reachedAt: "https://127.0.0.1:8317" }),
  ).toEqual({
    title: "Turn off HTTPS?",
    body: [
      "This page is open at 127.0.0.1:8317. After pluxy next starts it answers only over http://, so open this page at http://127.0.0.1:8317 then. Tools set up with an https:// address need it changed too.",
    ],
    yes: "Turn off HTTPS",
    no: "Keep it on",
  });
  expect(
    accessWarning("tls.enable", true, { fromThisComputer: true, reachedAt: "https://127.0.0.1:8317" }),
  ).toBeUndefined();
  expect(
    accessWarning("tls.enable", false, { fromThisComputer: true, reachedAt: "http://127.0.0.1:8317" }),
  ).toBeUndefined();
  expect(accessWarning("tls.enable", true, { fromThisComputer: true })).toBeUndefined();

  const on = world({
    address: "https://127.0.0.1:8317",
    settings: { tls: { enable: true, cert: "/a.pem", key: "/b.pem" } },
  });
  const { root: onRoot } = await on.network();
  for (const name of ["Certificate file", "Key file"]) {
    const r = row(onRoot, name);
    expect(isDisabled(fieldsetOf(r))).toBe(true);
    expect(r.textContent).toContain(
      "Turn off Use HTTPS to change these files. pluxy checks the certificate and key together.",
    );
  }

  await flip(inputOf(onRoot, "Use HTTPS"), false);
  expect(on.patches()).toHaveLength(0);
  const dialog = all(onRoot, "dialog")[0] as FakeNode;
  expect(dialog.textContent).toContain("Turn off HTTPS?");
  await press(buttonIn(dialog, "Keep it on") as FakeNode);
  expect(on.patches()).toHaveLength(0);

  await flip(inputOf(onRoot, "Use HTTPS"), false);
  await press(buttonIn(all(onRoot, "dialog")[0] as FakeNode, "Turn off HTTPS") as FakeNode);
  expect(on.patches()).toEqual([{ tls: { enable: false } }]);

  const httpOnlyOn = world({
    features: ["httpOnly"],
    address: "http://127.0.0.1:8317",
    settings: { tls: { enable: true, cert: "/a.pem", key: "/b.pem" } },
  });
  const { root: hoRoot } = await httpOnlyOn.network();
  expect(isDisabled(fieldsetOf(row(hoRoot, "Use HTTPS")))).toBe(false);
  await flip(inputOf(hoRoot, "Use HTTPS"), false);
  expect(httpOnlyOn.patches()).toEqual([{ tls: { enable: false } }]);
});

test("Network Trusted proxies: textarea drops empty lines, Save button tracks dirty state, and refusal keeps text", async () => {
  const w = world({
    settings: { trusted_proxies: ["10.0.0.0/8"] },
    answer: (c) =>
      c.method === "PATCH"
        ? {
            status: 200,
            body: { ...SETTINGS, trusted_proxies: (c.body as Record<string, string[]>).trusted_proxies },
          }
        : undefined,
  });
  const { root } = await w.network();
  const r = row(root, "Trusted proxies");
  const area = textareaOf(root, "Trusted proxies");
  expect(area.value).toBe("10.0.0.0/8");
  const save = buttonIn(r, "Save") as FakeNode;
  expect(isDisabled(save)).toBe(true);

  await typeIn(area, "10.0.0.0/8\n\n  192.168.0.0/16  \n");
  expect(isDisabled(save)).toBe(false);
  await press(save);
  expect(w.patches()).toEqual([{ trusted_proxies: ["10.0.0.0/8", "192.168.0.0/16"] }]);
  expect(area.value).toBe("10.0.0.0/8\n192.168.0.0/16");
  expect(isDisabled(save)).toBe(true);

  const refused = world({
    answer: (c) =>
      c.method === "PATCH"
        ? { status: 400, error: { code: "invalid_request", message: "not a valid IP or CIDR" } }
        : undefined,
  });
  const { root: refRoot } = await refused.network();
  const refArea = textareaOf(refRoot, "Trusted proxies");
  await typeIn(refArea, "not-an-ip");
  await blur(refArea);
  expect(refused.patches()).toEqual([{ trusted_proxies: ["not-an-ip"] }]);
  expect(row(refRoot, "Trusted proxies").textContent).toContain("not a valid IP or CIDR");
  expect(refArea.value).toBe("not-an-ip");

  const lost = world({
    answer: (c) => (c.method === "PATCH" ? { status: 0 } : undefined),
  });
  const { root: lostRoot } = await lost.network();
  const lostArea = textareaOf(lostRoot, "Trusted proxies");
  await typeIn(lostArea, "10.0.0.0/8");
  await press(buttonIn(row(lostRoot, "Trusted proxies"), "Save") as FakeNode);
  expect(row(lostRoot, "Trusted proxies").textContent).toContain(
    "pluxy did not answer, so this may or may not be saved. Press Save to send it again.",
  );
});

test("Restart button appears only when host.restartCore is set, shows Restarting… and reloads settings", async () => {
  const noRestart = world({
    settings: {
      listen_after_restart: "0.0.0.0:8317",
      tls_after_restart: { enable: true, cert: "/a.pem", key: "/b.pem" },
    },
  });
  const { root: noRoot } = await noRestart.network();
  expect(row(noRoot, "Address and port").textContent).toContain(
    "Saved. Until pluxy restarts, it answers at 127.0.0.1:8317.",
  );
  expect(buttonIn(noRoot, "Restart pluxy now")).toBeUndefined();

  let finish: (() => void) | undefined;
  let restarted = 0;
  const withRestart = world({
    settings: { listen_after_restart: "0.0.0.0:8317" },
    restartCore: () => {
      restarted++;
      return new Promise<void>((resolve) => {
        finish = resolve;
      });
    },
  });
  const { root } = await withRestart.network();
  const getsBefore = withRestart.calls.filter((c) => c.method === "GET" && c.path === "/settings").length;
  const btn = buttonIn(row(root, "Address and port"), "Restart pluxy now") as FakeNode;
  expect(btn).toBeDefined();
  await act(async () => {
    btn.dispatchEvent(new Event("click", { bubbles: true }));
  });
  expect(restarted).toBe(1);
  expect(row(root, "Address and port").textContent).toContain("Restarting…");
  await act(async () => {
    finish?.();
  });
  await settle();
  const getsAfter = withRestart.calls.filter((c) => c.method === "GET" && c.path === "/settings").length;
  expect(getsAfter).toBeGreaterThan(getsBefore);
});

test("Restart button also appears when core advertises can_restart and calls POST /restart", async () => {
  const apiRestart = world({
    settings: { listen_after_restart: "0.0.0.0:8317", can_restart: true },
    answer: (c) =>
      c.method === "POST" && c.path === "/restart"
        ? { status: 202, body: { restarting: true, listen: "0.0.0.0:8317" } }
        : undefined,
  });
  const { root } = await apiRestart.network();
  const btn = buttonIn(row(root, "Address and port"), "Restart pluxy now") as FakeNode;
  expect(btn).toBeDefined();
  await act(async () => {
    btn.dispatchEvent(new Event("click", { bubbles: true }));
  });
  await settle();
  expect(apiRestart.calls.some((c) => c.method === "POST" && c.path === "/restart")).toBe(true);
});

test("once pluxy has moved, the page says where it answers now", async () => {
  const w = world({ address: "http://127.0.0.1:22275", settings: { listen: "127.0.0.1:39139" } });
  const { root } = await w.network();
  expect(root.textContent).toContain("pluxy now answers at http://127.0.0.1:39139.");
  const link = all(root, "a").find((a) => a.textContent.includes("http://127.0.0.1:39139"));
  expect(link?.attributes.find((a) => a.name === "href")?.value).toBe(
    "http://127.0.0.1:39139/panel/#/settings/network",
  );
});

test("Network page warns about stale coding tools and updates connectable ones on click", async () => {
  let stale = [
    { id: "claude-code", name: "Claude Code", can_connect: true, connected_by_pluxy: true },
    { id: "opencode", name: "OpenCode", can_connect: false, connected_by_pluxy: false },
  ];
  const w = world({
    answer: (c) => {
      if (c.method === "GET" && c.path === "/settings") {
        return { status: 200, body: { ...SETTINGS, stale_clients: stale } };
      }
      if (c.method === "POST" && c.path === "/setup/clients/claude-code/connect") {
        stale = stale.filter((s) => s.id !== "claude-code");
        return { status: 200, body: { files: [], client: { id: "claude-code", name: "Claude Code" } } };
      }
      return undefined;
    },
  });
  const { root } = await w.network();
  expect(root.textContent).toContain("These tools are not set up for 127.0.0.1:8317: Claude Code, OpenCode.");
  expect(root.textContent).toContain("Update these by hand in Tools: OpenCode.");
  const btn = buttonIn(root, "Update tools") as FakeNode;
  expect(btn).toBeDefined();
  await act(async () => {
    btn.dispatchEvent(new Event("click", { bubbles: true }));
  });
  await settle();
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/setup/clients/claude-code/connect")).toBe(
    true,
  );
  expect(root.textContent).toContain("Updated Claude Code.");
});

test("Models: How tools name models group reads and saves force-model-prefix and token_count_estimate", async () => {
  const w = world();
  const { root } = await w.models();
  expect(
    all(root, "h2")
      .map((h) => h.textContent)
      .filter((title) => title !== "No models yet")
      .slice(0, 4),
  ).toEqual(["Models your tools can ask for", "Model names", "Changes to requests", "How tools name models"]);
  const prefix = inputOf(root, "Prefixed accounts answer only prefixed names");
  const tokens = inputOf(root, "Estimate token counts");
  expect(prefix.checked).toBe(false);
  expect(tokens.checked).toBe(true);
  await flip(prefix, true);
  await flip(tokens, false);
  expect(w.patches()).toEqual([{ routing: { force_model_prefix: true } }, { token_count_estimate: false }]);
});

test("Updates: the pluxy section shows the version, installs the newer one, offers the rollback and says why an install does not update itself", async () => {
  const view = {
    version: "1.0.0",
    install: { updatable: true, kind: "installer", dir: "/home/me/.local/share/pluxy-core" },
    check: true,
    latest: "1.1.0",
    newer: true,
    checked_at: "2026-12-01T00:00:00Z",
    previous: "0.9.0",
    restart: "in_place",
  };
  const w = world({
    answer: (c) => {
      if (c.method === "GET" && c.path === "/update") return { status: 200, body: view };
      if (c.method === "POST" && c.path === "/update")
        return {
          status: 202,
          body: {
            ...view,
            task: {
              action: "update",
              from: "1.0.0",
              to: "1.1.0",
              state: "installing",
              started_at: "2026-12-01T00:00:01Z",
            },
          },
        };
      return undefined;
    },
  });
  const { root } = await w.updates();
  expect(row(root, "This pluxy").textContent).toContain("1.0.0");
  expect(root.textContent).toContain("1.1.0 is out");
  expect(buttonIn(root, "Go back to 0.9.0")).toBeDefined();
  const update = buttonIn(root, "Update to 1.1.0");
  if (!update) throw new Error("no Update to 1.1.0 button");
  await press(update);
  expect(w.calls.some((c) => c.method === "POST" && c.path === "/update")).toBe(true);
  expect(root.textContent).toContain("Downloading and checking pluxy 1.1.0");
  expect(buttonIn(root, "Update to 1.1.0")).toBeUndefined();

  const check = inputOf(root, "Check for new pluxy versions every day");
  expect(check.checked).toBe(true);
  await flip(check, false);
  expect(w.patches()).toEqual([{ update: { check: false } }]);

  const why =
    "/opt/homebrew/bin/pluxy was installed by Homebrew, which keeps it up to date: brew upgrade pluxy";
  const brewed = world({
    answer: (c) =>
      c.method === "GET" && c.path === "/update"
        ? {
            status: 200,
            body: {
              ...view,
              previous: undefined,
              install: { updatable: false, reason: "package_manager", why },
            },
          }
        : undefined,
  });
  const { root: brewRoot } = await brewed.updates();
  expect(brewRoot.textContent).toContain(why);
  expect(buttonIn(brewRoot, "Update to 1.1.0")).toBeUndefined();
  expect(buttonIn(brewRoot, "Check now")).toBeDefined();
});

test("Updates: after an update that has not run yet, the pluxy section says which version is installed and how to run it", async () => {
  const view = {
    version: "1.0.0",
    installed: "1.1.0",
    install: { updatable: true, kind: "folder", dir: "C:/pluxy" },
    check: true,
    latest: "1.1.0",
    newer: false,
    checked_at: "2026-12-01T00:00:00Z",
    previous: "1.0.0",
    restart: "manual",
  };
  const w = world({
    answer: (c) => (c.method === "GET" && c.path === "/update" ? { status: 200, body: view } : undefined),
  });
  const { root } = await w.updates();
  expect(row(root, "This pluxy").textContent).toContain("1.1.0 is installed");
  expect(row(root, "This pluxy").textContent).not.toContain("Up to date");
  expect(root.textContent).toContain(
    "pluxy 1.1.0 is installed, but pluxy 1.0.0 still runs. Stop pluxy and start it again to run 1.1.0 (a restart keeps 1.0.0 running).",
  );
  expect(buttonIn(root, "Update to 1.1.0")).toBeUndefined();

  const serviced = world({
    answer: (c) =>
      c.method === "GET" && c.path === "/update"
        ? { status: 200, body: { ...view, restart: "service" } }
        : undefined,
  });
  const { root: serviceRoot } = await serviced.updates();
  expect(serviceRoot.textContent).toContain(
    "still runs. Restart pluxy's background service to run 1.1.0: pluxy service restart.",
  );
});

test("Updates: a second press while the first update request is on its way sends nothing", async () => {
  const view = {
    version: "1.0.0",
    install: { updatable: true, kind: "installer" },
    check: true,
    latest: "1.1.0",
    newer: true,
    restart: "in_place",
  };
  let reply: (r: Reply<unknown>) => void = () => {};
  const w = world({
    answer: (c) => {
      if (c.method === "GET" && c.path === "/update") return { status: 200, body: view };
      if (c.method === "POST" && c.path === "/update")
        return new Promise<Reply<unknown>>((done) => (reply = done));
      return undefined;
    },
  });
  const { root } = await w.updates();
  const update = buttonIn(root, "Update to 1.1.0");
  if (!update) throw new Error("no Update to 1.1.0 button");
  await press(update);
  await press(update);
  expect(w.calls.filter((c) => c.method === "POST" && c.path === "/update")).toHaveLength(1);
  reply({
    status: 202,
    body: {
      ...view,
      task: {
        action: "update",
        from: "1.0.0",
        to: "1.1.0",
        state: "installing",
        started_at: "2026-12-01T00:00:01Z",
      },
    },
  });
});

test("Updates: an update pluxy undid by itself says so, and why", async () => {
  const view = {
    version: "1.0.0",
    install: { updatable: true, kind: "installer" },
    check: true,
    latest: "1.1.0",
    newer: true,
    previous: "1.1.0",
    restart: "in_place",
    last: {
      action: "rollback",
      from: "1.1.0",
      to: "1.0.0",
      at: "2026-12-01T00:00:00Z",
      reason: "pluxy 1.1.0 stopped before it had run for 1 minute after the update",
    },
  };
  const w = world({
    answer: (c) => (c.method === "GET" && c.path === "/update" ? { status: 200, body: view } : undefined),
  });
  const { root } = await w.updates();
  expect(root.textContent).toContain("pluxy went back from 1.1.0 to 1.0.0 by itself");
  expect(root.textContent).toContain(
    ": pluxy 1.1.0 stopped before it had run for 1 minute after the update.",
  );
  expect(root.textContent).not.toContain("Went back from 1.1.0 to 1.0.0");
});

test("the app identifies the pluxy that accepts a settings change, separate from this app's preferences", async () => {
  const address = "studio.test:33791";
  const w = world({
    address: `http://${address}`,
    answer: ({ path, method }) => {
      if (path === "/devices") return { status: 200, body: { devices: [{ name: "Laptop" }], requests: [] } };
      if (path === "/status")
        return {
          status: 200,
          body: { extensions: [], starts_with_computer: false, can_start_with_computer: true },
        };
      if (path === "/alerts")
        return {
          status: 200,
          body: { revision: 1, connected: false, rules: { low: 0, requests: 0, spend: 0 } },
        };
      if (path === "/settings" && method === "PATCH")
        return { status: 200, body: { ...SETTINGS, logs: { ...SETTINGS.logs, to_file: true } } };
    },
  });
  const restore = stubStyleSheets();
  try {
    Object.defineProperty(globalThis, "location", {
      configurable: true,
      value: { hash: "#/settings/logging" },
    });
    await overlays.load();
    const { root, unmount } = await mountIn(
      <Shell
        host={w.host}
        themes={setup().state()}
        privacy={new PrivacyState(false, () => {})}
        surface="app"
        settingsHost={address}
        pages={[
          { id: "home", title: "Home", render: () => <p>Home</p> },
          { id: "logging", title: "History & logs", render: () => <LoggingPage /> },
          { id: "themes", title: "Appearance", render: () => <ThemesPage /> },
          { id: "alerts", title: "Alerts", render: () => <AlertsPage /> },
          {
            id: "settings",
            title: "General",
            render: () => <GeneralPage options={{ appRows: () => null }} />,
          },
        ]}
      />,
    );
    unmounts.push(unmount);
    const dialog = () => descend(root).find((n) => attr(n, "role") === "dialog");
    expect(dialog()?.textContent).toContain("Your home · studio.test:33791");
    const label = "Write pluxy's log to a file";
    await flip(inputOf(root, label), true);
    expect(w.patches()).toEqual([{ logs: { to_file: true } }]);
    expect(row(root, label).textContent).toContain("Saved on studio.test:33791");
    const visit = async (page: string) => {
      await act(async () => {
        location.hash = `#/settings/${page}`;
        fakeWindow().dispatch("hashchange");
      });
      await settle();
      const title = descend(root).find((n) => attr(n, "class") === "sm-head");
      expect(title?.textContent).not.toContain(address);
    };
    await visit("general");
    expect(dialog()?.textContent).toContain(`This pluxy · ${address}`);
    await flip(inputOf(root, "Hide names"), true);
    expect(row(root, "Hide names").textContent).toContain("Saved");
    expect(row(root, "Hide names").textContent).not.toContain(address);
    await visit("alerts");
    expect(dialog()?.textContent).toContain(`Phone or webhook · ${address}`);
    expect(dialog()?.textContent).toContain(`When to tell me · ${address}`);
    await visit("themes");
    expect(dialog()?.textContent).toContain(address);
    expect(row(root, "Custom CSS").textContent).not.toContain(address);
  } finally {
    restore();
  }
});
