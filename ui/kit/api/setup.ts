import type { Host } from "../host";
import type { Gate, Package } from "./packages";
import { one } from "./path";

export type SetupClientState = "not-configured" | "configured" | "needs-update" | "refused" | "unchecked";

export type AgentToolsState = "on" | "off" | "unsupported";

export interface SetupClient {
  id: string;
  name: string;
  installed: boolean;
  version?: string;
  config: string;
  state: SetupClientState;
  can_connect?: boolean;
  connected_by_pluxy?: boolean;
  settings_left?: boolean;
  key_id?: string;
  model?: string;
  agent_tools?: AgentToolsState;
  update?: ClientUpdate;
}

export interface ClientUpdateLine {
  text: string;
  edited?: boolean;
}

export interface ClientUpdateChange {
  file: string;
  setting: string;
  change: "added" | "changed" | "removed";
  from?: string;
  to?: string;
  edited?: boolean;
}

interface ClientUpdateContent {
  summary?: ClientUpdateLine[];
  changes: ClientUpdateChange[];
  more?: number;
}

export type ClientUpdate =
  | (ClientUpdateContent & { state: "offered"; plan: string })
  | (ClientUpdateContent & { state: "applied"; at: string; seen?: boolean });

export interface ClientConnectionFile {
  path: string;
  change: "created" | "changed" | "unchanged" | "restored" | "merged" | "removed";
}

export interface ClientConnection {
  client: SetupClient;
  files: ClientConnectionFile[];
  key?: { id: string; masked: string; label?: string };
  key_made?: boolean;
  key_removed?: boolean;
  model?: string;
  replaced?: ClientModelChange[];
  agent_tools_problem?: string;
}

export interface ClientModelChange {
  what: string;
  from: string;
  to: string;
}

export interface ClaudeCodeModels {
  models: Record<"opus" | "sonnet" | "haiku" | "fable", string>;
  startup_model: string;
  subagent_model: string;
  replaced?: ClientModelChange[];
  preselected?: string;
  max_context_tokens?: number;
}

export interface CodexModel {
  slug: string;
  non_codex: boolean;
  entry?: Record<string, unknown>;
  [k: string]: unknown;
}

export interface SetupSignIn {
  provider: string;
  from: string;
  label: string;
  movable?: boolean;
}

export interface SignInMoved {
  account: string;
  connected?: ClientConnection;
  problem?: string;
}

export interface SetupImport {
  kind: string;
  config: string;
  auth_dir: string;
  accounts: number;
  address?: string;
  running?: SetupRunning;
  last_import?: SetupLastImport;
  switched?: SetupSwitched;
}

export interface SetupRunning {
  pid: number;
  unit?: string;
  system?: boolean;
  app?: string;
}

export interface SetupSwitched {
  at: string;
  address: string;
  before: string;
}

export interface SetupLastImport {
  at: string;
  brought: number;
  changed: number;
  not_brought: number;
}

export interface SetupFound {
  clients: SetupClient[];
  sign_ins: SetupSignIn[];
  imports: SetupImport[];
  core: { listen: string; reachable_from_network: boolean; os?: string };
}

export interface SetupPick {
  id: string;
  kind: string;
  title: string;
  summary: string;
  installed: boolean;
  suggested: boolean;
  because?: string;
  declined?: boolean;
}

export interface SetupPool {
  provider: string;
  kind: string;
  accounts: string[];
}

export type SetupStep = "switch" | "install" | "accounts" | "tools";

export interface Setup {
  first_run: boolean;
  scanning: boolean;
  scanned_at?: string;
  found: SetupFound;
  picks: SetupPick[];
  pools: SetupPool[];
  registries?: number;
  update_check?: boolean;
  update_check_asked?: boolean;
  skipped: string[];
}

export interface SetupApplyResult {
  id: string;
  status: "done" | "error" | "unverified";
  package?: Package;
  error?: string;
  gate?: Gate;
}

export interface SetupConsent {
  id: string;
  version?: string;
  expect_sha256: string;
}

export interface ClientPaste {
  tool: string;
  name: string;
  base_url: string;
  key: string;
  files: { path: string; content: string }[];
  note?: string;
  model?: string;
  models?: string[] | null;
  model_groups?: { extension: string; models: string[] }[] | null;
}

export interface ClientTest {
  ok: boolean;
  tool: string;
  api: "messages" | "responses" | "chat";
  model: string;
  served_model?: string;
  provider?: string;
  account?: string;
  account_name?: string;
  request_id?: string;
  key_id?: string;
  key?: string;
  status: number;
  latency_ms: number;
  reply?: string;
  error?: string;
}

export interface ImportRow {
  what: string;
  name?: string;
  as?: string;
  from?: string;
  to?: string;
  why?: string;
  keep_with?: string;
}

export interface ImportReport {
  dry_run: boolean;
  brought: ImportRow[];
  changed: ImportRow[];
  not_brought: ImportRow[];
  needs: { pick: string; why: string }[];
}

export type SwitchStepStatus = "done" | "would" | "skipped" | "failed" | "undone";

export interface SwitchStep {
  what: string;
  status: SwitchStepStatus;
  detail?: string;
}

export interface SwitchReport {
  dry_run: boolean;
  done: boolean;
  address: string;
  import?: ImportReport;
  steps: SwitchStep[];
  advice: string[];
}

export const setupApi = (host: Host) => ({
  setup: () => host.call<Setup>("GET", "/setup"),
  scanSetup: () => host.call<Setup>("POST", "/setup/scan"),
  applySetup: (picks: string[], o: { consents?: SetupConsent[] } = {}) =>
    host.call<{ results: SetupApplyResult[] }>(
      "POST",
      "/setup/apply",
      o.consents && o.consents.length > 0 ? { picks, consents: o.consents } : { picks },
    ),
  setUpdateCheck: (on: boolean) =>
    host.call<{ results: SetupApplyResult[]; update_check?: boolean }>("POST", "/setup/apply", {
      update_check: on,
    }),
  skipSetupStep: (step: SetupStep) => host.call<Setup>("POST", "/setup/skip", { step }),
  configVersion: async () => (await host.call<unknown>("GET", "/settings")).etag,
  importSetup: (config: string, authDir: string | undefined, dryRun: boolean, ifMatch?: string) =>
    host.call<ImportReport>(
      "POST",
      "/setup/import",
      { config, auth_dir: authDir, dry_run: dryRun },
      { ifMatch },
    ),
  switchSetup: (config: string, authDir: string | undefined, dryRun: boolean, ifMatch?: string) =>
    host.call<SwitchReport>(
      "POST",
      "/setup/switch",
      { config, auth_dir: authDir, dry_run: dryRun },
      { ifMatch },
    ),
  switchBack: (dryRun: boolean) => host.call<SwitchReport>("POST", "/setup/switch/back", { dry_run: dryRun }),
  finishSetup: () => host.call<{ first_run: boolean }>("POST", "/setup/done"),
  clientPaste: (id: string, keyId?: string, model?: string) => {
    const query = [keyId && `key_id=${one(keyId)}`, model && `model=${one(model)}`].filter(Boolean).join("&");
    return host.call<ClientPaste>("GET", `/setup/clients/${one(id)}/paste${query ? `?${query}` : ""}`);
  },
  connectClient: (id: string, o: { label?: string; model?: string; agentTools?: boolean } = {}) => {
    const body: { label?: string; model?: string; agent_tools?: boolean } = {};
    if (o.label) body.label = o.label;
    if (o.model) body.model = o.model;
    if (o.agentTools !== undefined) body.agent_tools = o.agentTools;
    return host.call<ClientConnection>(
      "POST",
      `/setup/clients/${one(id)}/connect`,
      Object.keys(body).length > 0 ? body : undefined,
    );
  },
  claudeCodeModels: (settings: unknown) =>
    host.call<ClaudeCodeModels>("POST", "/setup/clients/claude-code/models", { settings }),
  codexModels: () => host.call<{ models: CodexModel[] }>("GET", "/setup/clients/codex/models"),
  setAgentTools: (id: string, on: boolean) =>
    host.call<ClientConnection>("POST", `/setup/clients/${one(id)}/agent-tools`, { on }),
  useSignIn: (from: string) => host.call<SignInMoved>("POST", `/setup/sign-ins/${one(from)}/use`),
  disconnectClient: (id: string) =>
    host.call<ClientConnection>("POST", `/setup/clients/${one(id)}/disconnect`),
  updateClient: (id: string, plan: string) =>
    host.call<ClientConnection>("POST", `/setup/clients/${one(id)}/update`, { plan }),
  keepClientSettings: (id: string) =>
    host.call<ClientConnection>("POST", `/setup/clients/${one(id)}/update/keep`),
  undoClientUpdate: (id: string) =>
    host.call<ClientConnection>("POST", `/setup/clients/${one(id)}/update/undo`),
  seenClientUpdate: (id: string) =>
    host.call<ClientConnection>("POST", `/setup/clients/${one(id)}/update/seen`),
  testClient: (id: string, body?: { key_id?: string; model?: string }) => {
    const payload: { key_id?: string; model?: string } = {};
    if (body?.key_id) payload.key_id = body.key_id;
    if (body?.model) payload.model = body.model;
    return host.call<{ result: ClientTest }>(
      "POST",
      `/setup/clients/${one(id)}/test`,
      Object.keys(payload).length > 0 ? payload : undefined,
    );
  },
});
