import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { index, type Package, pack } from "./routing";

export const CODEX = "pluxy/codex-setup";

export interface Codex {
  registries: { name: string; url: string }[];
  nonce: string;
  canaries: string[];
  bin: string;
}

function put(path: string, bytes: string, mode = 0o644) {
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, bytes);
  chmodSync(path, mode);
}

function standIn(path: string, records: string, name: string, terminal: boolean) {
  const r = (x: string) => `'${join(records, `${name}.${x}`)}'`;
  put(
    path,
    `#!/bin/sh
[ "$1" = "--version" ] && { echo "0.0.0 (stand-in)"; exit 0; }
for a in "$@"; do printf '%s\\n' "$a"; done > ${r("argv")}
pwd -P > ${r("cwd")}
env > ${r("env")}
: > ${r("done")}
${terminal ? '[ "$1" = "-e" ] && shift\nexec "$@"\n' : ""}`,
    0o755,
  );
}

const SERVED = [
  { slug: "gpt-6-luna", upstream: "gpt-6-luna" },
  { slug: "claude-fixture", upstream: "claude-fixture" },
];

const SETTINGS = {
  base_url: "http://127.0.0.1:41999",
  model: "gpt-6-luna",
  approval_model: "gpt-6-luna",
  remote_compaction: false,
  agents: { enabled: true, max_threads: 3, model: "", effort: "low", interrupt: true },
};
const EDITS = { display_name: "Luna via pluxy", context_window: 200000 };

const PROVIDER =
  '[model_providers.pluxy]\nname = "pluxy"\nbase_url = "http://127.0.0.1:41999/v1"\nwire_api = "responses"\nexperimental_bearer_token = "@KEY@"\n';
const AGENTS =
  '[agents]\nenabled = true\ninterrupt_message = true\nmax_concurrent_threads_per_session = 3\ndefault_subagent_reasoning_effort = "low"\n';

function catalog(next: string): string {
  const all = JSON.parse(readFileSync(join(next, "extensions", "codex", "client_models.json"), "utf8"));
  const t = all.models.find((m: { slug: string }) => m.slug === "gpt-6-luna");
  const entry = {
    slug: "gpt-6-luna",
    display_name: EDITS.display_name,
    description: t.description,
    default_reasoning_level: t.default_reasoning_level,
    supported_reasoning_levels: t.supported_reasoning_levels,
    shell_type: t.shell_type,
    visibility: "list",
    supported_in_api: t.supported_in_api,
    priority: 0,
    support_verbosity: t.support_verbosity,
    default_verbosity: t.default_verbosity,
    apply_patch_tool_type: t.apply_patch_tool_type,
    web_search_tool_type: t.web_search_tool_type,
    truncation_policy: t.truncation_policy,
    supports_image_detail_original: t.supports_image_detail_original,
    context_window: EDITS.context_window,
    max_context_window: t.max_context_window,
    experimental_supported_tools: t.experimental_supported_tools,
    input_modalities: t.input_modalities,
    supports_search_tool: t.supports_search_tool,
    tool_mode: t.tool_mode,
    default_reasoning_summary: t.default_reasoning_summary,
    model_messages: { instructions_template: t.model_messages.instructions_template },
    auto_review_model_override: "gpt-6-luna",
  };
  return `${JSON.stringify({ models: [entry] }, null, 2)}\n`;
}

function configs(home: string, next: string, login: string) {
  const codex = join(home, ".codex");
  const config = join(codex, "config.toml");
  const cat = join(codex, "pluxy-model-catalog.json");
  const auth = join(codex, "auth.json");
  const dotfiles = join(home, "dotfiles", "codex", ".codex");
  const stowTarget = join(dotfiles, "config.toml");
  const stowDir = join(home, ".config", "codex-stow");
  const stowLink = join(stowDir, "config.toml");
  const stowText = "../../dotfiles/codex/.codex/config.toml";
  const chezmoi = join(home, ".local", "share", "chezmoi", "dot_codex");
  const rootLink = join(home, ".codex-root");
  const broken = join(home, "broken", "config.toml");
  const unknown = join(home, "unknown", "config.toml");
  const badcat = join(home, "badcat");

  const original =
    "# Codex, as a person keeps it\n" +
    'model = "gpt-5.5" # their default\n' +
    'model_provider = "openai"\n' +
    'approval_policy = "on-request"\n' +
    "\n" +
    "[model_providers.own]\n" +
    'name = "Own"\n' +
    'base_url = "https://example.invalid/v1"\n' +
    "\n" +
    "[future_table]\n" +
    "ratio = 2.50\n" +
    "list = [1, 2]\n";
  const authBytes = `{"auth_mode":"chatgpt","tokens":{"access_token":"${login}"}}\n`;
  const stowOriginal = 'model = "gpt-5.5"\n\n[tui]\nnotifications = true\n';
  const keep = "keep = true\n";
  const brokenBytes = 'model = "unterminated\n';
  const unknownBytes = '[model_providers.pluxy]\nwire_api = "chat"\n';
  const badcatConfig = 'model = "gpt-5.5"\n';
  const badcatCatalog = '{\n  "model": []\n}\n';

  put(config, original);
  put(auth, authBytes, 0o600);
  put(stowTarget, stowOriginal, 0o640);
  put(join(dotfiles, "keep.toml"), keep);
  mkdirSync(stowDir, { recursive: true });
  symlinkSync(stowText, stowLink);
  mkdirSync(chezmoi, { recursive: true });
  symlinkSync(chezmoi, rootLink);
  put(broken, brokenBytes);
  put(unknown, unknownBytes);
  put(join(badcat, "config.toml"), badcatConfig);
  put(join(badcat, "pluxy-model-catalog.json"), badcatCatalog);

  const head = (model: string) =>
    `model_provider = "pluxy"\nmodel = "${model}"\nmodel_catalog_json = "pluxy-model-catalog.json"\n`;
  return {
    home,
    config,
    catalog: cat,
    auth,
    stow: {
      link: stowLink,
      text: stowText,
      target: stowTarget,
      folder: dotfiles,
      catalog: join(stowDir, "pluxy-model-catalog.json"),
    },
    root: {
      link: rootLink,
      text: chezmoi,
      config: join(chezmoi, "config.toml"),
      catalog: join(chezmoi, "pluxy-model-catalog.json"),
    },
    broken,
    unknown,
    badcat,
    served: SERVED,
    missing: ["claude-fixture"],
    edits: EDITS,
    settings_input: SETTINGS,
    bytes: {
      original,
      auth: authBytes,
      keep,
      broken: brokenBytes,
      unknown: unknownBytes,
      badcat_config: badcatConfig,
      badcat_catalog: badcatCatalog,
      corrupt: ["[future_table]\n", "[future_table\n"],
      stow: stowOriginal,
      catalog: catalog(next),
      applied:
        "# Codex, as a person keeps it\n" +
        'model = "gpt-6-luna" # their default\n' +
        'model_provider = "pluxy"\n' +
        'approval_policy = "on-request"\n' +
        'model_catalog_json = "pluxy-model-catalog.json"\n' +
        "\n" +
        "[model_providers.own]\n" +
        'name = "Own"\n' +
        'base_url = "https://example.invalid/v1"\n' +
        "\n" +
        PROVIDER +
        "\n" +
        "[future_table]\n" +
        "ratio = 2.50\n" +
        "list = [1, 2]\n" +
        "\n" +
        AGENTS,
      edited_policy: ['approval_policy = "on-request"', 'approval_policy = "never"'],
      edited_model: ['model = "gpt-6-luna"', 'model = "their-model"'],
      edited_retries: ['wire_api = "responses"\n', 'wire_api = "responses"\nstream_max_retries = 7\n'],
      cleared:
        "# Codex, as a person keeps it\n" +
        'model = "their-model" # their default\n' +
        'model_provider = "openai"\n' +
        'approval_policy = "on-request"\n' +
        "\n" +
        "[model_providers.own]\n" +
        'name = "Own"\n' +
        'base_url = "https://example.invalid/v1"\n' +
        "\n" +
        "[model_providers.pluxy]\n" +
        "stream_max_retries = 7\n" +
        "\n" +
        "[future_table]\n" +
        "ratio = 2.50\n" +
        "list = [1, 2]\n",
      stow_applied:
        'model = "gpt-6-luna"\n' +
        'model_provider = "pluxy"\n' +
        'model_catalog_json = "pluxy-model-catalog.json"\n' +
        "\n" +
        "[tui]\n" +
        "notifications = true\n" +
        "\n" +
        PROVIDER +
        "\n" +
        AGENTS,
      root_applied: `${head("gpt-6-luna")}\n${PROVIDER}\n${AGENTS}`,
    },
    backups: {
      edit: ['approval_policy = "on-request"', 'approval_policy = "pluxy-policy-canary"'],
      diff: [{ path: ["approval_policy"], restore: "changes" }],
      values: ["pluxy-policy-canary"],
    },
  };
}

function packed(manifest: string, program: string): [Package, string] | undefined {
  if (!existsSync(manifest) || !existsSync(program)) return undefined;
  const m = JSON.parse(readFileSync(manifest, "utf8"));
  return [
    {
      id: m.id,
      version: m.version,
      tier: "native",
      app: { ...m.app, programs: { [platform()]: "bin/tool" } },
    },
    program,
  ];
}

export function buildCodexFixtures(
  root: string,
  home: string,
  next: string,
  tool: string,
  toolManifest: string,
  execution: string,
  executionManifest: string,
): Codex {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const versions: Record<string, string> = {};
  const curated: [Package, Record<string, unknown>][] = [];
  for (const p of [packed(toolManifest, tool), packed(executionManifest, execution)]) {
    if (!p) continue;
    const file = pack(root, p[0], p[1]);
    const f: Fixture = { file, id: p[0].id, version: p[0].version, tier: "native" };
    curated.push([p[0], artifact(root, file, f, publicKey, privateKey as KeyObject).entry]);
    versions[p[0].id] = p[0].version;
  }
  const curatedFile = join(root, "curated.json");
  writeFileSync(curatedFile, JSON.stringify(index(curated)));

  const records = join(root, "records");
  const bin = join(root, "bin");
  const work = join(root, "work");
  mkdirSync(records);
  mkdirSync(work);
  standIn(join(bin, "x-terminal-emulator"), records, "terminal", true);
  standIn(join(bin, "codex"), records, "codex", false);
  standIn(join(root, "override", "codex"), records, "override", false);
  standIn(join(root, "app", "codex-app"), records, "app", false);

  const key = `pluxy-codex-key-${randomBytes(16).toString("hex")}`;
  const login = `pluxy-codex-login-${randomBytes(16).toString("hex")}`;
  writeFileSync(join(root, "keys.json"), JSON.stringify({ key }));
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: CODEX,
      versions,
      login,
      records,
      work,
      terminal: join(bin, "x-terminal-emulator"),
      codex: join(bin, "codex"),
      override: join(root, "override", "codex"),
      app: join(root, "app", "codex-app"),
      ...configs(home, next, login),
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [key, login], bin };
}
