import { afterEach, beforeEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api, type ClientKey, type ServedModel, type Setup } from "../kit/api";
import type { Feature, Host, Method, Reply } from "../kit/host";
import { buildNav, routeOf } from "../kit/nav";
import { AnotherToolPage } from "../kit/pages/anotherTool";
import { corePages } from "../kit/pages/core";
import { PrivacyContext, prefsPrivacy, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
});
beforeEach(() => {
  unmounts.length = 0;
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

const model = (id: string): ServedModel => ({
  id,
  upstream: id,
  extension: "pluxy/openai",
  accounts: ["acc-1"],
});

function world(
  init: {
    address?: string;
    listen?: string;
    reachableFromNetwork?: boolean;
    os?: string;
    keys?: ClientKey[];
    revealed?: Record<string, string>;
    added?: { id: string; value: string; label?: string };
    models?: ServedModel[];
    privacy?: boolean;
    failing?: Set<string>;
  } = {},
) {
  const calls: Call[] = [];
  let keys: ClientKey[] = init.keys ? [...init.keys] : [];
  const revealed: Record<string, string> = { ...(init.revealed ?? {}) };
  const setup: Setup = {
    first_run: false,
    scanning: false,
    scanned_at: "2026-11-20T10:00:00Z",
    found: {
      clients: [],
      sign_ins: [],
      imports: [],
      core: {
        listen: init.listen ?? "127.0.0.1:8317",
        reachable_from_network: init.reachableFromNetwork ?? false,
        os: init.os,
      },
    },
    picks: [],
    pools: [],
    skipped: [],
  };
  const answer = (call: Call): Reply<unknown> => {
    calls.push(call);
    const { method, path, body } = call;
    if (method === "GET" && init.failing?.has(path)) {
      return { status: 500, error: { code: "internal", message: `${path} could not be read` } };
    }
    if (method === "GET" && path === "/setup") return { status: 200, body: setup };
    if (method === "GET" && path === "/client-keys") return { status: 200, body: { keys } };
    if (method === "POST" && path === "/client-keys") {
      const label = (body as { label?: string } | undefined)?.label;
      const made = init.added ?? { id: "key-new", value: "sk-pluxy-fresh-9999", label };
      const key: ClientKey = {
        id: made.id,
        masked: `${made.value.slice(0, 3)}***${made.value.slice(-2)}`,
        label: made.label ?? label,
      };
      keys = [...keys, key];
      revealed[made.id] = made.value;
      return { status: 201, body: { key, value: made.value } };
    }
    if (method === "POST" && path.startsWith("/client-keys/") && path.endsWith("/reveal")) {
      const id = decodeURIComponent(path.slice("/client-keys/".length, -"/reveal".length));
      const found = keys.find((k) => k.id === id);
      const value = revealed[id];
      if (!found || !value) return { status: 404, error: { code: "not_found", message: "not found" } };
      return { status: 200, body: { key: found, value } };
    }
    if (method === "GET" && path === "/models") {
      return { status: 200, body: { models: init.models ?? [model("gpt-4.1"), model("claude-sonnet-4")] } };
    }
    return { status: 404, error: { code: "not_found", message: "not mocked" } };
  };
  const host: Host = {
    address: "address" in init ? init.address : "http://127.0.0.1:8317/",
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set<Feature>(),
    call: async <T,>(method: Method, path: string, body?: unknown) =>
      answer({ method, path, body }) as Reply<T>,
  };
  const kit = {
    host,
    api: api(host),
    privacy: prefsPrivacy(host),
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as Kit;
  return { calls, kit, privacyOn: init.privacy ?? false };
}

async function open(w: ReturnType<typeof world>) {
  const mounted = await mountIn(
    <KitContext.Provider value={w.kit}>
      <PrivacyContext.Provider value={privacyMasks(w.privacyOn)}>
        <AnotherToolPage />
      </PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  unmounts.push(mounted.unmount);
  await settle();
  return mounted;
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const byPart = (root: FakeNode, part: string) =>
  descend(root).filter((n) => attribute(n, "data-part") === part);

const button = (root: FakeNode, label: string) => {
  const buttons = all(root, "button");
  const found = buttons.find((b) => b.textContent.trim() === label);
  if (!found) {
    throw new Error(`no button "${label}"; have: ${buttons.map((b) => b.textContent.trim()).join(", ")}`);
  }
  return found;
};

const radio = (root: FakeNode, value: string) => {
  const found = all(root, "input").find(
    (n) => attribute(n, "type") === "radio" && (n.value === value || attribute(n, "value") === value),
  );
  if (!found) throw new Error(`no radio "${value}"`);
  return found;
};

const click = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};

const pickRadio = async (root: FakeNode, value: string) => {
  const input = radio(root, value);
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await settle();
};

const snippet = (root: FakeNode) => all(root, "pre")[0]?.textContent ?? "";

const exampleTabs = (root: FakeNode) => {
  const found = descend(root).find(
    (n) => attribute(n, "role") === "tablist" && attribute(n, "aria-label") === "Examples",
  );
  if (!found) throw new Error("no Examples tablist");
  return found;
};

const pickTab = async (root: FakeNode, value: string) => {
  const tab = descend(exampleTabs(root)).find(
    (n) => attribute(n, "role") === "tab" && attribute(n, "data-value") === value,
  );
  if (!tab) throw new Error(`no tab "${value}"`);
  await click(tab);
  expect(attribute(tab, "aria-selected")).toBe("true");
  const panel = all(root, "pre")[0] as FakeNode;
  expect(attribute(panel, "role")).toBe("tabpanel");
  expect(attribute(tab, "aria-controls")).toBe(attribute(panel, "id"));
};

const shellGroup = (root: FakeNode) =>
  all(root, "fieldset").find((f) => all(f, "legend")[0]?.textContent === "Shell");

const keyPickers = (root: FakeNode) =>
  all(root, "button").filter(
    (b) => attribute(b, "role") === "combobox" && attribute(b, "aria-label") === "A key you have",
  );

const pickKey = async (root: FakeNode, name: string) => {
  const combo = keyPickers(root)[0];
  if (!combo) throw new Error("no key picker");
  await click(combo);
  const option = all(root, "div").find(
    (d) => attribute(d, "role") === "option" && d.textContent.startsWith(name),
  );
  if (!option) throw new Error(`no key option "${name}"`);
  await click(option);
  expect(combo.textContent).toContain(name);
};

test("#/tools/other routes to another-tool under Tools, and #/tools/claude-code routes to tool", () => {
  const nav = buildNav(corePages());
  const other = routeOf(nav, "#/tools/other");
  expect(other?.kind).toBe("under");
  if (other?.kind === "under") {
    expect(other.place.place).toBe("tools");
    expect(other.page.id).toBe("another-tool");
  }
  const claude = routeOf(nav, "#/tools/claude-code");
  expect(claude?.kind).toBe("under");
  if (claude?.kind === "under") {
    expect(claude.place.place).toBe("tools");
    expect(claude.page.id).toBe("tool");
  }
});

test("shows address per API, local vs network reach line", async () => {
  const local = await open(world({ address: "http://127.0.0.1:8317/", reachableFromNetwork: false }));
  const card = byPart(local.root, "connection-card")[0] as FakeNode;
  expect(all(card, "code")[0]?.textContent).toBe("http://127.0.0.1:8317/v1");
  expect(local.root.textContent).toContain("Only programs on this computer can reach it.");
  expect(local.root.textContent).not.toContain("firewall");

  await pickRadio(card, "claude");
  expect(all(card, "code")[0]?.textContent).toBe("http://127.0.0.1:8317");

  await pickRadio(card, "gemini");
  expect(all(card, "code")[0]?.textContent).toBe("http://127.0.0.1:8317");

  const toolsLink = all(local.root, "a").find((a) => a.textContent.trim() === "Back to Tools");
  expect(toolsLink && attribute(toolsLink, "href")).toBe("#/tools");

  const net = await open(
    world({ listen: "0.0.0.0:7589", address: "http://127.0.0.1:7589", reachableFromNetwork: true }),
  );
  expect(net.root.textContent).not.toContain("Other computers on your network can reach it too.");
  expect(net.root.textContent).toContain("Check Access for an address to try from another computer.");
  const remoteLink = all(net.root, "a").find((a) => a.textContent === "Access");
  expect(remoteLink && attribute(remoteLink, "href")).toBe("#/settings/access");
  expect(net.root.textContent).toContain("A firewall or your network settings may block the connection.");

  const remote = await open(
    world({ listen: "0.0.0.0:7589", address: "https://pluxy.example.com", reachableFromNetwork: true }),
  );
  expect(remote.root.textContent).not.toContain("Only programs on this computer can reach it.");
  expect(remote.root.textContent).not.toContain("Other computers on your network can reach it too.");
  expect(remote.root.textContent).not.toContain("Check Access");
  expect(remote.root.textContent).not.toContain("firewall");
});

test("opened at every address, it gives this computer's own in the base URL and the examples", async () => {
  for (const [address, own] of [
    ["http://0.0.0.0:7589", "http://127.0.0.1:7589"],
    ["http://[::]:7589", "http://[::1]:7589"],
  ]) {
    const m = await open(world({ listen: "0.0.0.0:7589", address }));
    expect(all(m.root, "code")[0]?.textContent).toBe(`${own}/v1`);
    expect(snippet(m.root)).toContain(`export OPENAI_BASE_URL=${own}/v1`);
  }
});

test("shows placeholder before a key is chosen, and Make a key fills every example", async () => {
  const w = world({
    address: "http://127.0.0.1:8317/",
    models: [model("gpt-4.1"), model("claude-sonnet-4")],
    added: { id: "key-1", value: "sk-pluxy-secret-4242", label: "Gemini CLI on my laptop" },
  });
  const m = await open(w);

  expect(snippet(m.root)).toBe(
    "export OPENAI_BASE_URL=http://127.0.0.1:8317/v1\nexport OPENAI_API_KEY=<your pluxy key>",
  );

  const example = () => byPart(m.root, "another-tool-example")[0] as FakeNode;
  expect(example().textContent).not.toContain("Copy");
  const nameInput = all(m.root, "input").find((n) => attribute(n, "type") === "text") as FakeNode;
  await act(async () => {
    nameInput.value = "Gemini CLI on my laptop";
    nameInput.dispatchEvent(new Event("input"));
  });
  const form = all(m.root, "form")[0] as FakeNode;
  await act(async () => {
    form.dispatchEvent(new Event("submit"));
  });
  await settle();

  expect(w.calls.some((c) => c.method === "POST" && c.path === "/client-keys")).toBe(true);
  const post = w.calls.find((c) => c.method === "POST" && c.path === "/client-keys");
  expect(post?.body).toEqual({ label: "Gemini CLI on my laptop" });

  expect(byPart(m.root, "key-value")[0]?.textContent).toBe("sk-pluxy-secret-4242");
  expect(snippet(m.root)).toBe(
    "export OPENAI_BASE_URL=http://127.0.0.1:8317/v1\nexport OPENAI_API_KEY=sk-pluxy-secret-4242",
  );

  expect(button(example(), "Copy")).toBeDefined();
  await pickTab(m.root, "gemini");
  expect(snippet(m.root)).toBe(
    "export GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8317\nexport GEMINI_API_KEY=sk-pluxy-secret-4242",
  );

  await pickTab(m.root, "claude");
  expect(snippet(m.root)).toBe(
    "export ANTHROPIC_BASE_URL=http://127.0.0.1:8317\nexport ANTHROPIC_AUTH_TOKEN=sk-pluxy-secret-4242",
  );

  await pickTab(m.root, "curl");
  expect(snippet(m.root)).toContain("curl http://127.0.0.1:8317/v1/chat/completions");
  expect(snippet(m.root)).toContain('Authorization: Bearer sk-pluxy-secret-4242"');
  expect(snippet(m.root)).toContain('"model": "claude-sonnet-4"');
});

test("choosing an existing key reveals only after pressing Show it in the examples", async () => {
  const w = world({
    keys: [
      { id: "key-a", masked: "sk-***11", label: "First" },
      { id: "key-b", masked: "sk-***22", label: "Second" },
    ],
    revealed: {
      "key-a": "sk-existing-1111",
      "key-b": "sk-existing-2222",
    },
  });
  const m = await open(w);

  expect(keyPickers(m.root)[0]?.textContent).toContain("First");
  await pickKey(m.root, "Second");

  expect(w.calls.filter((c) => c.path.endsWith("/reveal"))).toHaveLength(0);
  expect(snippet(m.root)).toContain("<your pluxy key>");
  expect(snippet(m.root)).not.toContain("sk-existing-2222");

  await click(button(m.root, "Show it in the examples"));

  expect(w.calls.filter((c) => c.path === "/client-keys/key-b/reveal")).toHaveLength(1);
  expect(snippet(m.root)).toContain("export OPENAI_API_KEY=sk-existing-2222");
});

test("the examples follow the API chosen for the address", async () => {
  const m = await open(world({ address: "http://127.0.0.1:8317" }));
  const card = byPart(m.root, "connection-card")[0] as FakeNode;
  expect(attribute(byPart(m.root, "another-tool-example")[0] as FakeNode, "data-example")).toBe("openai");
  await pickRadio(card, "claude");
  expect(attribute(byPart(m.root, "another-tool-example")[0] as FakeNode, "data-example")).toBe("claude");
  expect(snippet(m.root)).toContain("export ANTHROPIC_BASE_URL=http://127.0.0.1:8317");
  await pickRadio(card, "gemini");
  expect(snippet(m.root)).toContain("export GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8317");
});

test("curl uses the first served model by name, and <model-id> with note when none", async () => {
  const withModels = await open(
    world({ models: [model("o3-mini"), model("claude-opus-4"), model("gpt-4.1")] }),
  );
  expect(all(withModels.root, "code").map((c) => c.textContent)).toContain("claude-opus-4");
  await pickTab(withModels.root, "curl");
  expect(snippet(withModels.root)).toContain('"model": "claude-opus-4"');
  expect(withModels.root.textContent).not.toContain("pluxy serves no models yet.");

  const empty = await open(world({ models: [] }));
  expect(empty.root.textContent).toContain("Add an account");
  await pickTab(empty.root, "curl");
  expect(snippet(empty.root)).toContain('"model": "<model-id>"');
  expect(empty.root.textContent).toContain("pluxy serves no models yet.");
});

test("privacy mode masks keys in examples and fresh-key box while leaving placeholder intact", async () => {
  const w = world({
    privacy: true,
    keys: [{ id: "key-a", masked: "sk-***11", label: "Laptop" }],
    revealed: { "key-a": "sk-secret-value-9876" },
    added: { id: "key-new", value: "sk-fresh-secret-5432", label: "Work" },
  });
  const m = await open(w);

  expect(snippet(m.root)).toContain("<your pluxy key>");

  await click(button(m.root, "Show it in the examples"));
  expect(snippet(m.root)).not.toContain("sk-secret-value-9876");
  expect(snippet(m.root)).toContain("sk***76");

  const form = all(m.root, "form")[0] as FakeNode;
  await act(async () => {
    form.dispatchEvent(new Event("submit"));
  });
  await settle();

  expect(m.root.textContent).not.toContain("sk-fresh-secret-5432");
  expect(byPart(m.root, "key-value")[0]?.textContent).toBe("sk***32");
  expect(snippet(m.root)).toContain("sk***32");
});

const alerts = (root: FakeNode) =>
  descend(root)
    .filter((n) => attribute(n, "role") === "alert")
    .map((n) => n.textContent);

test("a models list pluxy could not read says so instead of saying pluxy serves no models, and Try again reads it", async () => {
  const failing = new Set(["/models"]);
  const w = world({ failing });
  const { root } = await open(w);
  await pickTab(root, "curl");
  expect(root.textContent).not.toContain("pluxy serves no models yet.");
  expect(alerts(root)).toEqual([
    "Could not read the models pluxy serves, so the example has no model name. /models could not be read Try again",
  ]);
  expect(snippet(root)).toContain('"model": "<model-id>"');

  failing.delete("/models");
  await click(button(root, "Try again"));
  expect(alerts(root)).toEqual([]);
  expect(snippet(root)).toContain('"model": "claude-sonnet-4"');
});

test("a key list pluxy could not read says so beside the key controls, and Try again reads it", async () => {
  const failing = new Set(["/client-keys"]);
  const w = world({ failing, keys: [{ id: "k1", masked: "sk-***01", label: "Laptop" }] });
  const { root } = await open(w);
  expect(alerts(root)).toEqual(["Could not read your keys. /client-keys could not be read Try again"]);
  expect(keyPickers(root)).toHaveLength(0);

  failing.delete("/client-keys");
  await click(button(root, "Try again"));
  expect(alerts(root)).toEqual([]);
  expect(keyPickers(root)).toHaveLength(1);
});

test("a models list that reads as empty still says pluxy serves no models yet", async () => {
  const { root } = await open(world({ models: [] }));
  await pickTab(root, "curl");
  expect(root.textContent).toContain("pluxy serves no models yet.");
  expect(alerts(root)).toEqual([]);
});

test("on a core that runs on Windows the examples are for PowerShell, with Command Prompt a choice away", async () => {
  const w = world({
    os: "windows",
    added: { id: "key-1", value: "sk-pluxy-secret-4242", label: "Windows tool" },
  });
  const m = await open(w);
  expect(snippet(m.root)).toBe(
    '$env:OPENAI_BASE_URL = "http://127.0.0.1:8317/v1"\n$env:OPENAI_API_KEY = "<your pluxy key>"',
  );
  expect(snippet(m.root)).not.toContain("export");

  const shells = shellGroup(m.root) as FakeNode;
  expect(shells).toBeDefined();
  await pickRadio(shells, "cmd");
  expect(snippet(m.root)).toBe(
    'set "OPENAI_BASE_URL=http://127.0.0.1:8317/v1"\nset "OPENAI_API_KEY=<your pluxy key>"',
  );

  await pickTab(m.root, "curl");
  expect(snippet(m.root)).toContain("curl.exe http://127.0.0.1:8317/v1/chat/completions ^");
  expect(snippet(m.root)).toContain('-d "{\\"model\\": \\"claude-sonnet-4\\"');
  await pickRadio(shells, "powershell");
  expect(snippet(m.root)).toContain(
    'Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:8317/v1/chat/completions"',
  );
});

test("a core that does not run on Windows has no shell choice", async () => {
  const m = await open(world({ os: "linux" }));
  expect(shellGroup(m.root)).toBeUndefined();
  expect(snippet(m.root)).toContain("export OPENAI_BASE_URL=");
});

test("the blanks a person must fill are marked, and the key chip names the key the examples hold", async () => {
  const w = world({
    keys: [{ id: "key-a", masked: "sk-***11", label: "Laptop" }],
    revealed: { "key-a": "sk-existing-1111" },
  });
  const m = await open(w);
  const blanks = () => all(m.root, "mark").map((n) => n.textContent);
  const chip = () =>
    descend(m.root).find((n) => attribute(n, "title") === "The key in the examples") as FakeNode;

  expect(blanks()).toEqual(["<your pluxy key>"]);
  expect(chip().textContent).toBe("The key in the examples: Make or choose a key above");
  expect(attribute(chip(), "data-state")).toBe("none");

  await pickTab(m.root, "curl");
  expect(blanks()).toEqual(["<your pluxy key>"]);

  await click(button(m.root, "Show it in the examples"));
  expect(blanks()).toEqual([]);
  expect(chip().textContent).toBe("The key in the examples: Laptop");
  expect(attribute(chip(), "data-state")).toBe("set");
  expect(snippet(m.root)).toContain("Bearer sk-existing-1111");
});

test("arrow keys move between the example tabs and keep one tab in the tab order", async () => {
  const m = await open(world());
  const tabs = () => descend(exampleTabs(m.root)).filter((n) => attribute(n, "role") === "tab");
  const press = async (key: string) => {
    const event = new Event("keydown");
    Object.defineProperty(event, "key", { value: key });
    await act(async () => {
      exampleTabs(m.root).dispatchEvent(event);
    });
    await settle();
  };
  expect(tabs().map((n) => attribute(n, "data-value"))).toEqual(["openai", "claude", "gemini", "curl"]);
  await press("ArrowRight");
  expect(tabs().map((n) => attribute(n, "aria-selected"))).toEqual(["false", "true", "false", "false"]);
  expect(tabs().map((n) => attribute(n, "tabIndex"))).toEqual(["-1", "0", "-1", "-1"]);
  expect(snippet(m.root)).toContain("export ANTHROPIC_BASE_URL=");
  await press("End");
  expect(attribute(byPart(m.root, "another-tool-example")[0] as FakeNode, "data-example")).toBe("curl");
  await press("ArrowRight");
  expect(attribute(byPart(m.root, "another-tool-example")[0] as FakeNode, "data-example")).toBe("openai");
});

test("the existing key picker shows each named key's masked value beside its name", async () => {
  const m = await open(
    world({
      keys: [
        { id: "key-a", masked: "sk-***11", label: "Laptop" },
        { id: "key-b", masked: "sk-***22" },
      ],
    }),
  );
  await click(keyPickers(m.root)[0] as FakeNode);
  const options = all(m.root, "div").filter((d) => attribute(d, "role") === "option");
  expect(options.map((o) => o.textContent)).toEqual(["Laptopsk-***11", expect.stringContaining("sk")]);
  expect(options[1]?.textContent).not.toContain("Laptop");
});
