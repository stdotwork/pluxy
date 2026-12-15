import { describe, expect, test } from "bun:test";
import { api, type CommandOutput, type Gate, type Package, problem, type SlotSuggestion } from "../kit/api";
import type { Host, Method, Reply, StreamEnd } from "../kit/host";

interface RecordedCall {
  method: Method;
  path: string;
  body: unknown;
}

function fakeHost(
  answer: (method: Method, path: string, body?: unknown) => Reply<unknown> = () => ({ status: 200 }),
  stream?: Host["stream"],
) {
  const calls: RecordedCall[] = [];
  const host: Host = {
    call: async <T>(method: Method, path: string, body?: unknown) => {
      calls.push({ method, path, body });
      return answer(method, path, body) as Reply<T>;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    stream,
  };
  return { host, calls, client: api(host) };
}

const ID = "a/b c?d#e%f";
const ENCODED_ID = "a%2Fb%20c%3Fd%23e%25f";
const PKG = "pub 1/pkg?a#b%c";
const ENCODED_PKG = "pub%201/pkg%3Fa%23b%25c";

describe("api request mapping", () => {
  test("fixed-path calls send the documented method, path and body", async () => {
    const cases: {
      name: string;
      run: (c: ReturnType<typeof api>) => Promise<unknown>;
      method: Method;
      path: string;
      body?: unknown;
    }[] = [
      { name: "status", run: (c) => c.status(), method: "GET", path: "/status" },
      { name: "servedModels", run: (c) => c.servedModels(), method: "GET", path: "/models" },
      { name: "config", run: (c) => c.config(), method: "GET", path: "/config" },
      {
        name: "validateConfig",
        run: (c) => c.validateConfig("listen: 127.0.0.1:8317"),
        method: "POST",
        path: "/config/validate",
        body: { content: "listen: 127.0.0.1:8317" },
      },
      {
        name: "saveConfig",
        run: (c) => c.saveConfig("{}", "sha256:abc"),
        method: "PUT",
        path: "/config",
        body: { content: "{}", base_hash: "sha256:abc" },
      },
      { name: "clientKeys", run: (c) => c.clientKeys(), method: "GET", path: "/client-keys" },
      {
        name: "rotateManagementKey",
        run: (c) => c.rotateManagementKey(),
        method: "POST",
        path: "/management-key/rotate",
      },
      { name: "accounts", run: (c) => c.accounts(), method: "GET", path: "/accounts" },
      {
        name: "importAuthFile",
        run: (c) => c.importAuthFile("work.json", '{"token":"x"}'),
        method: "POST",
        path: "/accounts/import",
        body: { name: "work.json", content: '{"token":"x"}' },
      },
      { name: "chains", run: (c) => c.chains(), method: "GET", path: "/chains" },
      { name: "packages", run: (c) => c.packages(), method: "GET", path: "/packages" },
      { name: "registries", run: (c) => c.registries(), method: "GET", path: "/registries" },
      { name: "updates", run: (c) => c.updates(), method: "GET", path: "/packages/updates" },
      { name: "ui", run: (c) => c.ui(), method: "GET", path: "/ui" },
      { name: "commands", run: (c) => c.commands(), method: "GET", path: "/extensions/commands" },
      { name: "loginMethods", run: (c) => c.loginMethods(), method: "GET", path: "/login-methods" },
      {
        name: "startLogin",
        run: (c) =>
          c.startLogin({
            extension: "pluxy/claude",
            method: "browser",
            input: { region: "us" },
            quota_only: true,
            proxy_url: "http://proxy:8080",
            login_proxy_url: "direct",
          }),
        method: "POST",
        path: "/accounts",
        body: {
          extension: "pluxy/claude",
          method: "browser",
          input: { region: "us" },
          quota_only: true,
          proxy_url: "http://proxy:8080",
          login_proxy_url: "direct",
        },
      },
      {
        name: "coreSettings",
        run: (c) => c.coreSettings(),
        method: "GET",
        path: "/settings",
      },
      {
        name: "routingStrategies",
        run: (c) => c.routingStrategies(),
        method: "GET",
        path: "/routing/strategies",
      },
      {
        name: "changeCoreSettings",
        run: (c) => c.changeCoreSettings({ routing: { strategy: "fill-first" }, base_hash: "sha256:1" }),
        method: "PATCH",
        path: "/settings",
        body: { routing: { strategy: "fill-first" }, base_hash: "sha256:1" },
      },
      { name: "setup", run: (c) => c.setup(), method: "GET", path: "/setup" },
      { name: "scanSetup", run: (c) => c.scanSetup(), method: "POST", path: "/setup/scan" },
      { name: "finishSetup", run: (c) => c.finishSetup(), method: "POST", path: "/setup/done" },
      { name: "storedThemes", run: (c) => c.storedThemes(), method: "GET", path: "/themes" },
      {
        name: "selectTheme",
        run: (c) => c.selectTheme("pluxy/paper"),
        method: "PUT",
        path: "/theme",
        body: { id: "pluxy/paper" },
      },
      { name: "clearLogs", run: (c) => c.clearLogs(), method: "DELETE", path: "/logs" },
      { name: "errorLogs", run: (c) => c.errorLogs(), method: "GET", path: "/request-error-logs" },
    ];

    for (const tc of cases) {
      const f = fakeHost();
      await tc.run(f.client);
      expect(f.calls, tc.name).toEqual([{ method: tc.method, path: tc.path, body: tc.body }]);
    }
  });

  test("single-segment path arguments encode /, spaces, ?, # and %", async () => {
    const cases: {
      name: string;
      run: (c: ReturnType<typeof api>) => Promise<unknown>;
      method: Method;
      path: string;
      body?: unknown;
    }[] = [
      {
        name: "changeAccountRouting",
        run: (c) => c.changeAccountRouting(ID, { priority: 2, weight: null }),
        method: "PATCH",
        path: `/accounts/${ENCODED_ID}`,
        body: { priority: 2, weight: null },
      },
      {
        name: "setDisabled",
        run: (c) => c.setDisabled(ID, true),
        method: "PATCH",
        path: `/accounts/${ENCODED_ID}`,
        body: { disabled: true },
      },
      {
        name: "setAccount",
        run: (c) => c.setAccount(ID, { label: "work", quota_only: false }),
        method: "PATCH",
        path: `/accounts/${ENCODED_ID}`,
        body: { label: "work", quota_only: false },
      },
      {
        name: "refresh",
        run: (c) => c.refresh(ID),
        method: "POST",
        path: `/accounts/${ENCODED_ID}/refresh`,
      },
      {
        name: "accountModels",
        run: (c) => c.accountModels(ID),
        method: "GET",
        path: `/accounts/${ENCODED_ID}/models`,
      },
      {
        name: "testAccount with model",
        run: (c) => c.testAccount(ID, "claude-sonnet"),
        method: "POST",
        path: `/accounts/${ENCODED_ID}/test`,
        body: { model: "claude-sonnet" },
      },
      {
        name: "testAccount without model",
        run: (c) => c.testAccount(ID),
        method: "POST",
        path: `/accounts/${ENCODED_ID}/test`,
        body: { model: undefined },
      },
      {
        name: "resetCooldown",
        run: (c) => c.resetCooldown(ID),
        method: "POST",
        path: `/accounts/${ENCODED_ID}/cooldown/reset`,
      },
      {
        name: "removeAccount",
        run: (c) => c.removeAccount(ID),
        method: "DELETE",
        path: `/accounts/${ENCODED_ID}`,
      },
      {
        name: "quota",
        run: (c) => c.quota(ID),
        method: "GET",
        path: `/accounts/${ENCODED_ID}/quota`,
      },
      {
        name: "quota with an age",
        run: (c) => c.quota(ID, 120),
        method: "GET",
        path: `/accounts/${ENCODED_ID}/quota?max_age=120s`,
      },
      {
        name: "saveChain",
        run: (c) => c.saveChain(ID, [{ model: "gpt-5", provider: "pluxy/codex" }]),
        method: "PUT",
        path: `/chains/${ENCODED_ID}`,
        body: { steps: [{ model: "gpt-5", provider: "pluxy/codex" }] },
      },
      {
        name: "deleteChain",
        run: (c) => c.deleteChain(ID),
        method: "DELETE",
        path: `/chains/${ENCODED_ID}`,
      },
      {
        name: "deleteClientKey",
        run: (c) => c.deleteClientKey(ID),
        method: "DELETE",
        path: `/client-keys/${ENCODED_ID}`,
      },
      {
        name: "revealClientKey",
        run: (c) => c.revealClientKey(ID),
        method: "POST",
        path: `/client-keys/${ENCODED_ID}/reveal`,
      },
      {
        name: "login",
        run: (c) => c.login(ID),
        method: "GET",
        path: `/logins/${ENCODED_ID}`,
      },
      {
        name: "submitLoginInput",
        run: (c) => c.submitLoginInput(ID, { code: "1234" }),
        method: "POST",
        path: `/logins/${ENCODED_ID}/input`,
        body: { input: { code: "1234" } },
      },
      {
        name: "cancelLogin",
        run: (c) => c.cancelLogin(ID),
        method: "DELETE",
        path: `/logins/${ENCODED_ID}`,
      },
      {
        name: "errorLog",
        run: (c) => c.errorLog(ID),
        method: "GET",
        path: `/request-error-logs/${ENCODED_ID}?format=json`,
      },
      {
        name: "requestLog",
        run: (c) => c.requestLog(ID),
        method: "GET",
        path: `/request-log-by-id/${ENCODED_ID}?format=json`,
      },
      {
        name: "disconnectClient",
        run: (c) => c.disconnectClient(ID),
        method: "POST",
        path: `/setup/clients/${ENCODED_ID}/disconnect`,
      },
    ];

    for (const tc of cases) {
      const f = fakeHost();
      await tc.run(f.client);
      expect(f.calls, tc.name).toEqual([{ method: tc.method, path: tc.path, body: tc.body }]);
    }
  });

  test("multi-segment path arguments keep / and encode each segment", async () => {
    const cases: {
      name: string;
      run: (c: ReturnType<typeof api>) => Promise<unknown>;
      method: Method;
      path: string;
      body?: unknown;
    }[] = [
      {
        name: "settings",
        run: (c) => c.settings(PKG),
        method: "GET",
        path: `/extensions/${ENCODED_PKG}/config`,
      },
      {
        name: "changeSettings",
        run: (c) => c.changeSettings(PKG, { limit: 10 }),
        method: "PATCH",
        path: `/extensions/${ENCODED_PKG}/config`,
        body: { values: { limit: 10 } },
      },
      {
        name: "themeFile stored",
        run: (c) => c.themeFile(PKG),
        method: "GET",
        path: `/themes/${ENCODED_PKG}`,
      },
      {
        name: "themeFile package theme",
        run: (c) => c.themeFile("pub 1/pkg?a/dusk#1%2"),
        method: "GET",
        path: "/themes/pub%201/pkg%3Fa/dusk%231%252",
      },
      {
        name: "storeTheme",
        run: (c) => c.storeTheme(PKG, { name: "Dusk" }),
        method: "PUT",
        path: `/themes/${ENCODED_PKG}`,
        body: { name: "Dusk" },
      },
      {
        name: "removeStoredTheme",
        run: (c) => c.removeStoredTheme(PKG),
        method: "DELETE",
        path: `/themes/${ENCODED_PKG}`,
      },
    ];

    for (const tc of cases) {
      const f = fakeHost();
      await tc.run(f.client);
      expect(f.calls, tc.name).toEqual([{ method: tc.method, path: tc.path, body: tc.body }]);
    }
  });

  test("query builders encode parameters and omit empty ones", async () => {
    const cases: {
      name: string;
      run: (c: ReturnType<typeof api>) => Promise<unknown>;
      path: string;
    }[] = [
      { name: "logs without after", run: (c) => c.logs(), path: "/logs" },
      { name: "logs with after 0", run: (c) => c.logs(0), path: "/logs?after=0" },
      { name: "logs with timestamp", run: (c) => c.logs(1700000000.5), path: "/logs?after=1700000000.5" },
      {
        name: "usage",
        run: (c) => c.usage("since=24h&by=model"),
        path: "/usage?since=24h&by=model",
      },
      {
        name: "route model only",
        run: (c) => c.route("claude-opus 4/5?x#y%z"),
        path: "/route?model=claude-opus+4%2F5%3Fx%23y%25z",
      },
      {
        name: "route with account",
        run: (c) => c.route("claude-opus", "acc/1?a#b"),
        path: "/route?model=claude-opus&account=acc%2F1%3Fa%23b",
      },
      {
        name: "route with empty account",
        run: (c) => c.route("claude-opus", ""),
        path: "/route?model=claude-opus",
      },
      {
        name: "slot without context",
        run: (c) => c.slot("home.card"),
        path: "/pieces?slot=home.card",
      },
      {
        name: "slot with full context",
        run: (c) => c.slot("account.detail", { account: "a/b c", request: "r#1", package: "p/q?x" }),
        path: "/pieces?slot=account.detail&account=a%2Fb+c&request=r%231&package=p%2Fq%3Fx",
      },
      {
        name: "piece without context",
        run: (c) => c.piece(PKG, "card/1?x#y%z"),
        path: `/extensions/${ENCODED_PKG}/pieces/card%2F1%3Fx%23y%25z`,
      },
      {
        name: "piece with context",
        run: (c) => c.piece(PKG, "card", { account: "a/b", request: "req 1" }),
        path: `/extensions/${ENCODED_PKG}/pieces/card?account=a%2Fb&request=req+1`,
      },
      {
        name: "clientPaste bare",
        run: (c) => c.clientPaste(ID),
        path: `/setup/clients/${ENCODED_ID}/paste`,
      },
      {
        name: "clientPaste key_id only",
        run: (c) => c.clientPaste(ID, "k/1?a"),
        path: `/setup/clients/${ENCODED_ID}/paste?key_id=k%2F1%3Fa`,
      },
      {
        name: "clientPaste model only",
        run: (c) => c.clientPaste(ID, undefined, "m/1#b"),
        path: `/setup/clients/${ENCODED_ID}/paste?model=m%2F1%23b`,
      },
      {
        name: "clientPaste both",
        run: (c) => c.clientPaste(ID, "k/1", "m 2%3"),
        path: `/setup/clients/${ENCODED_ID}/paste?key_id=k%2F1&model=m%202%253`,
      },
      {
        name: "usageEventsBefore empty filters",
        run: (c) => c.usageEventsBefore({}, 100, 50),
        path: "/usage/events?before=100&limit=50",
      },
      {
        name: "usageEventsBefore trims and drops blank filters",
        run: (c) =>
          c.usageEventsBefore(
            {
              since: " 24h ",
              model: "   ",
              provider: "pluxy/claude",
              account: "",
              key_id: "k/1",
              failed: "true",
              error_code: "rate_limit,quota",
            },
            42,
            25,
          ),
        path: "/usage/events?before=42&limit=25&since=24h&provider=pluxy%2Fclaude&key_id=k%2F1&failed=true&error_code=rate_limit%2Cquota",
      },
    ];

    for (const tc of cases) {
      const f = fakeHost();
      await tc.run(f.client);
      expect(f.calls, tc.name).toEqual([{ method: "GET", path: tc.path, body: undefined }]);
    }
  });
});

describe("api body and reply shaping", () => {
  test("addClientKey and renameClientKey shape labels and empty values", async () => {
    const f = fakeHost();
    await f.client.addClientKey();
    await f.client.addClientKey("");
    await f.client.addClientKey("Claude Code");
    await f.client.renameClientKey(ID, "  work  ");
    await f.client.renameClientKey(ID, "   ");
    await f.client.renameClientKey(ID, "");
    expect(f.calls).toEqual([
      { method: "POST", path: "/client-keys", body: undefined },
      { method: "POST", path: "/client-keys", body: undefined },
      { method: "POST", path: "/client-keys", body: { label: "Claude Code" } },
      { method: "PATCH", path: `/client-keys/${ENCODED_ID}`, body: { label: "work" } },
      { method: "PATCH", path: `/client-keys/${ENCODED_ID}`, body: { label: null } },
      { method: "PATCH", path: `/client-keys/${ENCODED_ID}`, body: { label: null } },
    ]);
  });

  test("signInAgain includes login_proxy_url only when non-empty", async () => {
    const f = fakeHost();
    await f.client.signInAgain(ID, "browser");
    await f.client.signInAgain(ID, "browser", undefined, "");
    await f.client.signInAgain(ID, "api_key", { key: "sk-1" }, "http://proxy:8080");
    expect(f.calls).toEqual([
      {
        method: "POST",
        path: `/accounts/${ENCODED_ID}/login`,
        body: { method: "browser", input: undefined },
      },
      {
        method: "POST",
        path: `/accounts/${ENCODED_ID}/login`,
        body: { method: "browser", input: undefined },
      },
      {
        method: "POST",
        path: `/accounts/${ENCODED_ID}/login`,
        body: { method: "api_key", input: { key: "sk-1" }, login_proxy_url: "http://proxy:8080" },
      },
    ]);
    expect(f.calls[0]?.body).not.toHaveProperty("login_proxy_url");
    expect(f.calls[1]?.body).not.toHaveProperty("login_proxy_url");
  });

  test("setup actions map camelCase arguments and omit empty optional bodies", async () => {
    const f = fakeHost();
    await f.client.applySetup(["pluxy/claude"]);
    await f.client.applySetup(["pluxy/claude"], { consents: [] });
    await f.client.applySetup(["acme/x"], {
      consents: [{ id: "acme/x", version: "1.0.0", expect_sha256: "a".repeat(64) }],
    });
    await f.client.setUpdateCheck(true);
    await f.client.skipSetupStep("install");
    await f.client.importSetup("/cpa/config.yaml", "/cpa/auth", true);
    await f.client.switchSetup("/cpa/config.yaml", undefined, false);
    await f.client.switchBack(true);
    await f.client.connectClient(ID);
    await f.client.connectClient(ID, { label: "", model: "claude-opus" });
    await f.client.connectClient(ID, { label: "Work", model: "claude-opus" });
    await f.client.connectClient(ID, { label: "Work", agentTools: false });
    await f.client.connectClient(ID, { agentTools: true });
    await f.client.setAgentTools(ID, false);
    await f.client.setAgentTools(ID, true);
    await f.client.testClient(ID);
    await f.client.testClient(ID, {});
    await f.client.testClient(ID, { key_id: "k1" });
    await f.client.testClient(ID, { key_id: "k1", model: "gpt-5" });
    expect(f.calls).toEqual([
      { method: "POST", path: "/setup/apply", body: { picks: ["pluxy/claude"] } },
      { method: "POST", path: "/setup/apply", body: { picks: ["pluxy/claude"] } },
      {
        method: "POST",
        path: "/setup/apply",
        body: {
          picks: ["acme/x"],
          consents: [{ id: "acme/x", version: "1.0.0", expect_sha256: "a".repeat(64) }],
        },
      },
      { method: "POST", path: "/setup/apply", body: { update_check: true } },
      { method: "POST", path: "/setup/skip", body: { step: "install" } },
      {
        method: "POST",
        path: "/setup/import",
        body: { config: "/cpa/config.yaml", auth_dir: "/cpa/auth", dry_run: true },
      },
      {
        method: "POST",
        path: "/setup/switch",
        body: { config: "/cpa/config.yaml", auth_dir: undefined, dry_run: false },
      },
      { method: "POST", path: "/setup/switch/back", body: { dry_run: true } },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/connect`, body: undefined },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/connect`, body: { model: "claude-opus" } },
      {
        method: "POST",
        path: `/setup/clients/${ENCODED_ID}/connect`,
        body: { label: "Work", model: "claude-opus" },
      },
      {
        method: "POST",
        path: `/setup/clients/${ENCODED_ID}/connect`,
        body: { label: "Work", agent_tools: false },
      },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/connect`, body: { agent_tools: true } },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/agent-tools`, body: { on: false } },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/agent-tools`, body: { on: true } },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/test`, body: undefined },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/test`, body: undefined },
      { method: "POST", path: `/setup/clients/${ENCODED_ID}/test`, body: { key_id: "k1" } },
      {
        method: "POST",
        path: `/setup/clients/${ENCODED_ID}/test`,
        body: { key_id: "k1", model: "gpt-5" },
      },
    ]);
  });

  test("runCommand sets stream false and streamCommand is absent without host.stream", async () => {
    const f = fakeHost();
    expect(f.client.streamCommand).toBeUndefined();
    await f.client.runCommand({ package: "acme/tool", command: "diag", args: ["--json"], tty: true });
    expect(f.calls).toEqual([
      {
        method: "POST",
        path: "/extensions/commands/run",
        body: { package: "acme/tool", command: "diag", args: ["--json"], tty: true, stream: false },
      },
    ]);
  });

  test("streamCommand sends stream true and forwards only valid command output lines", async () => {
    const streamed: { path: string; body: unknown; signal: AbortSignal }[] = [];
    const linesToEmit: unknown[] = [
      { type: "start", package: "acme/tool", command: "diag" },
      { type: "out", text: "ok\n" },
      { type: "err", text: "warn\n" },
      { type: "exit", code: 0 },
      { type: "error", error: { code: "extension_timeout", message: "timed out" } },
      null,
      "plain text",
      { type: "unknown" },
      { type: "out", text: 42 },
      { type: "exit", code: "0" },
      { type: "error", error: { code: "bad" } },
    ];
    const f = fakeHost(undefined, async (path, body, on, signal): Promise<StreamEnd> => {
      streamed.push({ path, body, signal });
      for (const line of linesToEmit) on(line);
      return { status: 200 };
    });
    const received: CommandOutput[] = [];
    const controller = new AbortController();
    const end = await f.client.streamCommand?.(
      { package: "acme/tool", command: "diag", args: ["-v"] },
      (line) => received.push(line),
      controller.signal,
    );
    expect(end).toEqual({ status: 200 });
    expect(streamed).toEqual([
      {
        path: "/extensions/commands/run",
        body: { package: "acme/tool", command: "diag", args: ["-v"], stream: true },
        signal: controller.signal,
      },
    ]);
    expect(received).toEqual([
      { type: "start", package: "acme/tool", command: "diag" },
      { type: "out", text: "ok\n" },
      { type: "err", text: "warn\n" },
      { type: "exit", code: 0 },
      { type: "error", error: { code: "extension_timeout", message: "timed out" } },
    ]);
  });

  test("installSuggested posts suggestion fields, applies consent and settles the reply", async () => {
    const suggestion: SlotSuggestion = {
      id: "acme/widget",
      title: "Widget",
      summary: "Shows a stat",
      registry: "official",
      version: "1.0.0",
      tier: "unverified",
    };
    const installedPkg: Package = {
      id: "acme/widget",
      version: "1.0.0",
      registry: "official",
      url: "https://example.invalid/widget.tgz",
      sha256: "b".repeat(64),
      enabled: true,
      installed_at: "2026-12-01T00:00:00Z",
      state: "active",
    };
    const gate: Gate = {
      id: "acme/widget",
      version: "1.0.0",
      source: { kind: "registry", id: "acme/widget", registry: "official" },
      tier: "unverified",
      notice: "Runs as you.",
    };
    const f = fakeHost((_m, _p, body) => {
      const b = body as { allow_unverified?: boolean; expect_sha256?: string };
      if (!b.allow_unverified) {
        return { status: 409, error: { code: "unverified", message: "ask first" }, details: { gate } };
      }
      if (b.expect_sha256 === "bad") {
        return { status: 409, error: { code: "conflict", message: "digest changed" } };
      }
      return { status: 201, body: { package: installedPkg } };
    });

    expect(await f.client.installSuggested(suggestion)).toEqual({ kind: "gate", gate });
    expect(await f.client.installSuggested(suggestion, { version: "1.0.1", sha256: "b".repeat(64) })).toEqual(
      {
        kind: "done",
        package: installedPkg,
      },
    );
    expect(await f.client.installSuggested(suggestion, {})).toEqual({
      kind: "done",
      package: installedPkg,
    });
    expect(await f.client.installSuggested(suggestion, { sha256: "bad" })).toEqual({
      kind: "failed",
      reply: { status: 409, error: { code: "conflict", message: "digest changed" } },
    });

    expect(f.calls).toEqual([
      {
        method: "POST",
        path: "/packages",
        body: { id: "acme/widget", registry: "official", version: "1.0.0", enable: true },
      },
      {
        method: "POST",
        path: "/packages",
        body: {
          id: "acme/widget",
          registry: "official",
          version: "1.0.1",
          enable: true,
          allow_unverified: true,
          expect_sha256: "b".repeat(64),
        },
      },
      {
        method: "POST",
        path: "/packages",
        body: {
          id: "acme/widget",
          registry: "official",
          version: "1.0.0",
          enable: true,
          allow_unverified: true,
        },
      },
      {
        method: "POST",
        path: "/packages",
        body: {
          id: "acme/widget",
          registry: "official",
          version: "1.0.0",
          enable: true,
          allow_unverified: true,
          expect_sha256: "bad",
        },
      },
    ]);
    expect(f.calls[2]?.body).not.toHaveProperty("expect_sha256");
  });
});

describe("problem", () => {
  test("is undefined for 200-299 replies", () => {
    expect(problem({ status: 200 })).toBeUndefined();
    expect(problem({ status: 204 })).toBeUndefined();
    expect(problem({ status: 299 })).toBeUndefined();
  });

  test("returns the timeout message for status 0 with code timeout", () => {
    expect(
      problem({
        status: 0,
        error: {
          code: "timeout",
          message:
            "pluxy did not send its settings within 30 seconds; check that it is running, then try again",
        },
      }),
    ).toBe("pluxy did not send its settings within 30 seconds; check that it is running, then try again");
  });

  test("returns the unreachable text for status 0 without a timeout code", () => {
    const expected = "cannot reach pluxy; check that it is running and the address is right, then try again";
    expect(problem({ status: 0 })).toBe(expected);
    expect(problem({ status: 0, error: { code: "network", message: "connection refused" } })).toBe(expected);
  });

  test("returns core's error message when present on a non-2xx reply", () => {
    expect(problem({ status: 400, error: { code: "invalid_request", message: "bad model name" } })).toBe(
      "bad model name",
    );
    expect(problem({ status: 503, error: { code: "unavailable", message: "core is busy" } })).toBe(
      "core is busy",
    );
  });

  test("falls back to the HTTP status text when a non-2xx reply has no error message", () => {
    expect(problem({ status: 503 })).toBe("pluxy returned HTTP 503; check Logs and try again");
    expect(problem({ status: 502 })).toBe("pluxy returned HTTP 502; check Logs and try again");
  });
});
