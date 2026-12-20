import { createHash, generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { index, type Package, pack } from "./routing";

export const GROK = "pluxy/grok-setup";

export interface Grok {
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

const SETTINGS = {
  base_url: "http://127.0.0.1:41999",
  model: "gpt-6.1-sol",
  models: [
    { model: "gpt-6.1-sol", name: "GPT-6.1 Sol", context_window: 400000, reasoning_efforts: ["low", "high"] },
    { model: "claude-opus-5-5", name: "", context_window: 200000 },
  ],
};

const ENTRIES =
  '[model."pluxy/gpt-6.1-sol"]\nmodel = "gpt-6.1-sol"\nbase_url = "http://127.0.0.1:41999/v1"\n' +
  'name = "GPT-6.1 Sol"\napi_key = "@KEY@"\napi_backend = "responses"\ncontext_window = 400000\nreasoning_efforts = ["low", "high"]\n\n' +
  '[model."pluxy/claude-opus-5-5"]\nmodel = "claude-opus-5-5"\nbase_url = "http://127.0.0.1:41999/v1"\n' +
  'name = "claude-opus-5-5"\napi_key = "@KEY@"\napi_backend = "responses"\ncontext_window = 200000\n';

function configs(home: string, login: string, keyDigest: string) {
  const grok = join(home, ".grok");
  const config = join(grok, "config.toml");
  const auth = join(grok, "auth.json");
  const dotfiles = join(home, "dotfiles", "grok", ".grok");
  const stowTarget = join(dotfiles, "config.toml");
  const stowLink = join(home, ".config", "grok-stow", "config.toml");
  const stowText = "../../dotfiles/grok/.grok/config.toml";
  const chezmoi = join(home, ".local", "share", "chezmoi", "dot_grok");
  const rootLink = join(home, ".grok-root");
  const broken = join(home, "broken", "config.toml");
  const unknown = join(home, "unknown", "config.toml");

  const original =
    "# Grok Build config, kept by hand\n" +
    '[models]\ndefault = "grok-4.6" # my default\n\n' +
    '[model.my-local]\nmodel = "qwen-coder"\nbase_url = "http://127.0.0.1:8080/v1"\napi_backend = "responses"\n\n' +
    "[ui]\nfuture_flag = true\n";
  const authBytes = `{"access_token":"${login}"}\n`;
  const stowOriginal = '[ui]\ntheme = "dark"\n';
  const keep = "keep = true\n";
  const brokenBytes = '[models\ndefault = "grok-4.6"\n';
  const unknownBytes = 'models = "grok-4.6"\n';

  put(config, original, 0o644);
  put(auth, authBytes, 0o600);
  put(stowTarget, stowOriginal, 0o640);
  put(join(dotfiles, "keep.toml"), keep);
  mkdirSync(dirname(stowLink), { recursive: true });
  symlinkSync(stowText, stowLink);
  mkdirSync(chezmoi, { recursive: true });
  symlinkSync(chezmoi, rootLink);
  put(broken, brokenBytes);
  put(unknown, unknownBytes);

  const models = [
    { model: "gpt-6.1-sol", name: "GPT-6.1 Sol", context_window: 400000, reasoning_efforts: ["low", "high"] },
    { model: "claude-opus-5-5", name: "claude-opus-5-5", context_window: 200000, reasoning_efforts: [] },
  ];
  return {
    home,
    config,
    auth,
    stow: { link: stowLink, text: stowText, target: stowTarget, folder: dotfiles },
    root: { link: rootLink, text: chezmoi, file: join(chezmoi, "config.toml") },
    refused: [
      { file: broken, bytes: "broken", says: "not TOML" },
      { file: unknown, bytes: "unknown", says: "models is not a table" },
    ],
    settings_input: SETTINGS,
    read_original: {
      state: "not-configured",
      base_url: null,
      key_set: false,
      key_sha256: null,
      default: "grok-4.6",
      model: null,
      models: [],
      legacy: 0,
    },
    read_applied: {
      state: "configured",
      base_url: "http://127.0.0.1:41999/v1",
      key_set: true,
      key_sha256: keyDigest,
      default: "pluxy/gpt-6.1-sol",
      model: "gpt-6.1-sol",
      models,
      legacy: 0,
    },
    bytes: {
      original,
      auth: authBytes,
      keep,
      broken: brokenBytes,
      unknown: unknownBytes,
      stow: stowOriginal,
      applied:
        "# Grok Build config, kept by hand\n" +
        '[models]\ndefault = "pluxy/gpt-6.1-sol" # my default\n\n' +
        '[model.my-local]\nmodel = "qwen-coder"\nbase_url = "http://127.0.0.1:8080/v1"\napi_backend = "responses"\n\n' +
        `${ENTRIES}\n` +
        "[ui]\nfuture_flag = true\n",
      edited_own: ['model = "qwen-coder"', 'model = "qwen-coder-2"'],
      corrupt: ["[ui]", "[ui"],
      edited_written: ["context_window = 400000", "context_window = 300000"],
      cleared:
        "# Grok Build config, kept by hand\n" +
        '[models]\ndefault = "grok-4.6" # my default\n\n' +
        '[model.my-local]\nmodel = "qwen-coder-2"\nbase_url = "http://127.0.0.1:8080/v1"\napi_backend = "responses"\n\n' +
        '[model."pluxy/gpt-6.1-sol"]\ncontext_window = 300000\n\n' +
        "[ui]\nfuture_flag = true\n",
      stow_applied: `[ui]\ntheme = "dark"\n\n[models]\ndefault = "pluxy/gpt-6.1-sol"\n\n${ENTRIES}`,
      root_applied: `[models]\ndefault = "pluxy/gpt-6.1-sol"\n\n${ENTRIES}`,
    },
    backups: {
      edits: [
        ['default = "grok-4.6"', 'default = "pluxy-model-canary"'],
        ["future_flag = true", 'future_flag = true\nstyle = "pluxy-style-canary"'],
      ],
      diff: [
        { path: ["models", "default"], restore: "changes" },
        { path: ["ui", "style"], restore: "removes" },
      ],
      values: ["grok-4.6", "pluxy-model-canary", "pluxy-style-canary", "qwen-coder-2"],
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

export function buildGrokFixtures(
  root: string,
  home: string,
  tool: string,
  toolManifest: string,
  execution: string,
  executionManifest: string,
): Grok {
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
  standIn(join(bin, "grok"), records, "grok", false);
  standIn(join(root, "override", "grok"), records, "override", false);
  standIn(join(root, "installed", "grok"), records, "installed", false);

  const key = `pluxy-grok-key-${randomBytes(16).toString("hex")}`;
  const login = `pluxy-grok-login-${randomBytes(16).toString("hex")}`;
  writeFileSync(join(root, "keys.json"), JSON.stringify({ key }));
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: GROK,
      versions,
      login,
      records,
      work,
      terminal: join(bin, "x-terminal-emulator"),
      grok: join(bin, "grok"),
      override: join(root, "override", "grok"),
      installed: { from: join(root, "installed", "grok"), to: join(home, ".grok", "bin", "grok") },
      ...configs(home, login, createHash("sha256").update(key).digest("hex")),
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [key, login], bin };
}
