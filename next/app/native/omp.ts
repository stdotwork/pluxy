import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { index, type Package, pack } from "./routing";

export const OMP = "pluxy/omp-setup";

export interface Omp {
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

const SETTINGS = { base_url: "http://127.0.0.1:41999", model: "gpt-6.1-sol" };

const OWN = [
  "    baseUrl: http://127.0.0.1:41999/v1",
  "    apiKey: @KEY@",
  "    api: openai-responses",
  "    discovery:",
  "      type: openai-models-list",
].join("\n");

function configs(home: string, login: string) {
  const agent = join(home, ".omp", "agent");
  const models = join(agent, "models.yml");
  const config = join(agent, "config.yml");
  const db = join(agent, "agent.db");
  const dotfiles = join(home, "dotfiles", "omp", ".omp", "agent");
  const stowFolder = join(home, ".omp-stow");
  const chezmoi = join(home, ".local", "share", "chezmoi", "dot_omp", "agent");
  const rootLink = join(home, ".omp-root");

  const ollama = [
    "providers:",
    "  # A local model server.",
    "  ollama:",
    "    baseUrl: http://127.0.0.1:11434/v1 # local",
    "    api: openai-completions",
    "    auth: none",
    "    models:",
    "      - id: llama3.3",
    "        contextWindow: 131072",
    "  easy-cliproxyapi:",
    "    baseUrl: http://127.0.0.1:8317/v1",
    "    api: openai-responses",
  ].join("\n");
  const modelsHead = "# The person's Oh My Pi models.\n";
  const modelsTail = "futureSetting: [1, 2.50, 12345678901234567890]\n";
  const original = `${modelsHead}${ollama}\n${modelsTail}`;
  const configOriginal = [
    "# The person's Oh My Pi settings.",
    "theme:",
    "  dark: tokyo-night",
    "modelRoles:",
    "  default: anthropic/claude-sonnet-5-5:high # their default",
    "  smol: anthropic/claude-haiku-5-5",
    "defaultThinkingLevel: high",
    "",
  ].join("\n");
  const configApplied = configOriginal.replace(
    "default: anthropic/claude-sonnet-5-5:high",
    "default: pluxy/gpt-6.1-sol",
  );
  const dbBytes = `pluxy-fixture-credentials ${login}\n`;

  const stowModels = "providers:\n  pluxy:\n    models:\n      - id: my-own-model\n";
  const stowConfig = "theme:\n  dark: nord\n";
  const keep = "keep: true\n";
  const unknownBytes = "providers:\n  - ollama\n  - pluxy\n";
  const brokenBytes = "providers:\n  pluxy:\n    api: openai-responses\n    api: openai-completions\n";
  const legacyBytes = '{"providers": {"ollama": {"api": "openai-completions"}}}\n';

  put(models, original);
  put(config, configOriginal);
  put(db, dbBytes, 0o600);
  put(join(dotfiles, "models.yml"), stowModels, 0o640);
  put(join(dotfiles, "config.yml"), stowConfig);
  put(join(dotfiles, "keep.yml"), keep);
  mkdirSync(stowFolder, { recursive: true });
  symlinkSync("../dotfiles/omp/.omp/agent/models.yml", join(stowFolder, "models.yml"));
  symlinkSync("../dotfiles/omp/.omp/agent/config.yml", join(stowFolder, "config.yml"));
  mkdirSync(chezmoi, { recursive: true });
  symlinkSync(chezmoi, rootLink);
  put(join(home, "unknown", "models.yml"), unknownBytes);
  put(join(home, "broken", "models.yml"), brokenBytes);
  put(join(home, "legacy", "models.json"), legacyBytes);

  const applied = `${modelsHead}${ollama}\n  pluxy:\n${OWN}\n${modelsTail}`;
  const ownEntry = "    models:\n      - id: their-model\n        contextWindow: 65536\n";
  const appliedWithEntry = `${modelsHead}${ollama}\n  pluxy:\n${OWN}\n${ownEntry}${modelsTail}`;
  return {
    home,
    models,
    config,
    db,
    stow: {
      folder: stowFolder,
      models: join(stowFolder, "models.yml"),
      config: join(stowFolder, "config.yml"),
      models_text: "../dotfiles/omp/.omp/agent/models.yml",
      config_text: "../dotfiles/omp/.omp/agent/config.yml",
      target_models: join(dotfiles, "models.yml"),
      target_config: join(dotfiles, "config.yml"),
      target_folder: dotfiles,
    },
    root: {
      link: rootLink,
      text: chezmoi,
      models: join(chezmoi, "models.yml"),
      config: join(chezmoi, "config.yml"),
    },
    unknown: join(home, "unknown"),
    broken: join(home, "broken"),
    legacy: join(home, "legacy"),
    settings_input: SETTINGS,
    reapply_model: "deepseek-v4",
    bytes: {
      original,
      config_original: configOriginal,
      db: dbBytes,
      keep,
      unknown: unknownBytes,
      broken: brokenBytes,
      legacy: legacyBytes,
      stow_models: stowModels,
      stow_config: stowConfig,
      applied,
      config_applied: configApplied,
      edit_entry: [`${OWN}\n${modelsTail}`, `${OWN}\n${ownEntry}${modelsTail}`],
      edit_theme: ["dark: tokyo-night", "dark: dracula"],
      edit_smol: ["smol: anthropic/claude-haiku-5-5", "smol: anthropic/claude-opus-5-5"],
      corrupt: ["futureSetting:", "futureSetting: 1\nfutureSetting:"],
      applied_with_entry: appliedWithEntry,
      config_reapplied: configOriginal
        .replace("dark: tokyo-night", "dark: dracula")
        .replace("default: anthropic/claude-sonnet-5-5:high", "default: pluxy/deepseek-v4")
        .replace("smol: anthropic/claude-haiku-5-5", "smol: anthropic/claude-opus-5-5"),
      cleared: `${modelsHead}${ollama}\n  pluxy:\n${ownEntry}${modelsTail}`,
      config_cleared: configOriginal
        .replace("dark: tokyo-night", "dark: dracula")
        .replace("smol: anthropic/claude-haiku-5-5", "smol: anthropic/claude-opus-5-5"),
      stow_models_applied: `providers:\n  pluxy:\n    models:\n      - id: my-own-model\n${OWN}\n`,
      stow_config_applied: "theme:\n  dark: nord\nmodelRoles:\n  default: pluxy/gpt-6.1-sol\n",
      root_models: `providers:\n  pluxy:\n${OWN}\n`,
      root_config: "modelRoles:\n  default: pluxy/gpt-6.1-sol\n",
    },
    backups: {
      edit: ["dark: dracula", "dark: pluxy-theme-canary"],
      diff: [{ path: ["theme", "dark"], restore: "changes" }],
      values: ["dracula", "pluxy-theme-canary", "anthropic/claude-opus-5-5", "their-model"],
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

export function buildOmpFixtures(
  root: string,
  home: string,
  tool: string,
  toolManifest: string,
  execution: string,
  executionManifest: string,
): Omp {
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
  standIn(join(bin, "omp"), records, "omp", false);
  standIn(join(root, "installed", "omp"), records, "installed", false);

  const key = `pluxy-omp-key-${randomBytes(16).toString("hex")}`;
  const login = `pluxy-omp-login-${randomBytes(16).toString("hex")}`;
  writeFileSync(join(root, "keys.json"), JSON.stringify({ key }));
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: OMP,
      versions,
      login,
      records,
      work,
      terminal: join(bin, "x-terminal-emulator"),
      omp: join(bin, "omp"),
      installed: join(root, "installed", "omp"),
      local_bin: join(home, ".local", "bin", "omp"),
      bun_bin: join(home, ".bun", "bin", "omp"),
      ...configs(home, login),
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [key, login], bin };
}
