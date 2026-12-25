import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { index, type Package, pack } from "./routing";

export const OPENCODE = "pluxy/opencode";

export interface OpenCode {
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
    { id: "gpt-6.1-sol", name: "GPT-6.1 Sol", attachment: true },
    { id: "deepseek-v4", name: "", attachment: false },
  ],
};

function pluxy(trailing: boolean): string {
  const lines = [
    '    "pluxy": {',
    '      "npm": "@ai-sdk/openai-compatible",',
    '      "name": "pluxy",',
    '      "options": {',
    '        "baseURL": "http://127.0.0.1:41999/v1",',
    '        "apiKey": "@KEY@",',
    "      },",
    '      "models": {',
    '        "gpt-6.1-sol": {',
    '          "name": "GPT-6.1 Sol",',
    '          "attachment": true,',
    '          "modalities": {',
    '            "input": ["text", "image", "pdf"],',
    '            "output": ["text"],',
    "          },",
    '          "provider": {',
    '            "npm": "@ai-sdk/openai",',
    "          },",
    "        },",
    '        "deepseek-v4": {',
    '          "name": "deepseek-v4",',
    '          "modalities": {',
    '            "input": ["text"],',
    '            "output": ["text"],',
    "          },",
    "        },",
    "      },",
    "    },",
  ].join("\n");
  return trailing ? lines : `${lines.replace(/,(\n\s*[}\]])/g, "$1").replace(/,$/, "")}`;
}

function configs(home: string, xdgConfig: string, login: string) {
  const folder = join(xdgConfig, "opencode");
  const jsonc = join(folder, "opencode.jsonc");
  const json = join(folder, "opencode.json");
  const auth = join(home, ".local", "share", "opencode", "auth.json");
  const dotfiles = join(home, "dotfiles", "opencode", ".config", "opencode");
  const stowTarget = join(dotfiles, "opencode.json");
  const stowLink = join(home, ".config", "opencode-stow", "opencode.json");
  const stowText = "../../dotfiles/opencode/.config/opencode/opencode.json";
  const chezmoi = join(home, ".local", "share", "chezmoi", "dot_config", "opencode");
  const rootLink = join(home, ".opencode-root");
  const unknown = join(home, "unknown", "opencode.json");
  const broken = join(home, "broken", "opencode.json");

  const head =
    '{\n  // The person\'s own OpenCode config.\n  "$schema": "https://opencode.ai/config.json",\n';
  const anthropic = '  "provider": {\n    "anthropic": {\n      "options": { "timeout": 600000 },\n    },\n';
  const tail = '  "futureSetting": [1, 2.50, 12345678901234567890],\n}\n';
  const original = `${head}  "theme": "tokyonight", /* their theme */\n${anthropic}  },\n  "model": "anthropic/claude-sonnet-5-5",\n${tail}`;
  const olderJson = '{\n  "theme": "from-the-json-file"\n}\n';
  const authBytes = `{"anthropic":{"type":"oauth","access":"${login}"}}\n`;
  const stowOriginal = '{\n  "theme": "stow"\n}\n';
  const keep = '{"keep": true}\n';
  const unknownBytes = '{\n  "$schema": "https://example.invalid/agent-config.json",\n  "theme": "x"\n}\n';
  const brokenBytes = "{\n  'theme': 'single quotes OpenCode refuses'\n}\n";

  put(jsonc, original);
  put(json, olderJson);
  put(auth, authBytes, 0o600);
  put(stowTarget, stowOriginal, 0o640);
  put(join(dotfiles, "keep.json"), keep);
  mkdirSync(dirname(stowLink), { recursive: true });
  symlinkSync(stowText, stowLink);
  mkdirSync(chezmoi, { recursive: true });
  symlinkSync(chezmoi, rootLink);
  put(unknown, unknownBytes);
  put(broken, brokenBytes);

  const applied = (theme: string, model: string) =>
    `${head}  "theme": "${theme}", /* their theme */\n${anthropic}${pluxy(true)}\n  },\n  "model": "${model}",\n${tail}`;
  return {
    home,
    folder,
    jsonc,
    json,
    auth,
    stow: { link: stowLink, text: stowText, target: stowTarget, folder: dotfiles },
    root: { link: rootLink, text: chezmoi, file: join(chezmoi, "opencode.jsonc") },
    unknown,
    broken,
    settings_input: SETTINGS,
    bytes: {
      original,
      json: olderJson,
      auth: authBytes,
      keep,
      unknown: unknownBytes,
      broken: brokenBytes,
      stow: stowOriginal,
      applied: applied("tokyonight", "pluxy/gpt-6.1-sol"),
      edited_theme: ['"theme": "tokyonight"', '"theme": "nord"'],
      edited_model: ['"model": "pluxy/gpt-6.1-sol"', '"model": "anthropic/claude-opus-5-5"'],
      cleared: `${head}  "theme": "nord", /* their theme */\n${anthropic}  },\n  "model": "anthropic/claude-opus-5-5",\n${tail}`,
      applied_nord: applied("nord", "pluxy/gpt-6.1-sol"),
      corrupt: ['"theme": "nord", /* their theme */', "'theme': 'nord', /* their theme */"],
      stow_applied: `{\n  "$schema": "https://opencode.ai/config.json",\n  "theme": "stow",\n  "provider": {\n${pluxy(false)}\n  },\n  "model": "pluxy/gpt-6.1-sol"\n}\n`,
      root_applied: `{\n  "$schema": "https://opencode.ai/config.json",\n  "provider": {\n${pluxy(false)}\n  },\n  "model": "pluxy/gpt-6.1-sol"\n}\n`,
    },
    backups: {
      edit: ['"theme": "nord"', '"theme": "pluxy-theme-canary"'],
      diff: [{ path: ["theme"], restore: "changes" }],
      values: ["nord", "pluxy-theme-canary", "anthropic/claude-opus-5-5"],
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

export function buildOpenCodeFixtures(
  root: string,
  home: string,
  xdgConfig: string,
  tool: string,
  toolManifest: string,
  execution: string,
  executionManifest: string,
): OpenCode {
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
  standIn(join(bin, "opencode"), records, "opencode", false);
  standIn(join(root, "installed", "opencode"), records, "installed", false);
  standIn(join(root, "override", "ai.opencode"), records, "desktop", false);

  const key = `pluxy-opencode-key-${randomBytes(16).toString("hex")}`;
  const login = `pluxy-opencode-login-${randomBytes(16).toString("hex")}`;
  writeFileSync(join(root, "keys.json"), JSON.stringify({ key }));
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: OPENCODE,
      versions,
      login,
      records,
      work,
      terminal: join(bin, "x-terminal-emulator"),
      opencode: join(bin, "opencode"),
      installed: join(root, "installed", "opencode"),
      installed_at: join(home, ".opencode", "bin", "opencode"),
      desktop: "/opt/OpenCode/ai.opencode",
      override: join(root, "override", "ai.opencode"),
      ...configs(home, xdgConfig, login),
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [key, login], bin };
}
