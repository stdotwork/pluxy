import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { index, type Package, pack } from "./routing";

export const CLAUDE_CODE = "pluxy/claude-code";

export interface ClaudeCode {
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
  opus: "claude-opus-5-5",
  opus_1m: false,
  sonnet: "gpt-6.1-sol",
  sonnet_1m: true,
  haiku: "claude-haiku-5-5",
  haiku_1m: false,
  fable: "",
  fable_1m: false,
  startup_model: "opus",
  subagent_model: "haiku",
  max_context_tokens: 1000000,
  auto_compact_pct: 80,
  disable_auto_compact: false,
};

const MANAGED_ENV = [
  '"ANTHROPIC_BASE_URL": "http://127.0.0.1:41999"',
  '"ANTHROPIC_AUTH_TOKEN": "@KEY@"',
  '"ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-opus-5-5"',
  '"ANTHROPIC_DEFAULT_SONNET_MODEL": "gpt-6.1-sol[1m]"',
  '"ANTHROPIC_DEFAULT_HAIKU_MODEL": "claude-haiku-5-5"',
  '"ANTHROPIC_DEFAULT_FABLE_MODEL": "gpt-6.1-sol[1m]"',
  '"ANTHROPIC_DEFAULT_OPUS_MODEL_NAME": "Opus · claude-opus-5-5"',
  '"ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION": "Auto-compact window: 1M"',
  '"ANTHROPIC_DEFAULT_SONNET_MODEL_NAME": "Sonnet · gpt-6.1-sol[1m]"',
  '"ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION": "1M enabled · Auto-compact window: 1M"',
  '"ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME": "Haiku · claude-haiku-5-5"',
  '"ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION": "Auto-compact window: 1M"',
  '"ANTHROPIC_DEFAULT_FABLE_MODEL_NAME": "Fable · gpt-6.1-sol[1m]"',
  '"ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION": "1M enabled · Auto-compact window: 1M"',
  '"ANTHROPIC_CUSTOM_MODEL_OPTION": "gpt-6.1-sol[1m]"',
  '"ANTHROPIC_CUSTOM_MODEL_OPTION_NAME": "gpt-6.1-sol[1m]"',
  '"ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION": "1M enabled · Auto-compact window: 1M"',
  '"CLAUDE_CODE_SUBAGENT_MODEL": "haiku"',
  '"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1"',
  '"CLAUDE_CODE_AUTO_MODE_SERVER": "0"',
  '"CLAUDE_CODE_MAX_CONTEXT_TOKENS": "1000000"',
  '"CLAUDE_CODE_AUTO_COMPACT_WINDOW": "1000000"',
  '"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "80"',
  '"DISABLE_AUTO_COMPACT": "0"',
];

function env(first: string[]): string {
  return `  "env": {\n${[...first, ...MANAGED_ENV].map((l) => `    ${l}`).join(",\n")}\n  }`;
}

function configs(home: string, login: string) {
  const claude = join(home, ".claude");
  const settings = join(claude, "settings.json");
  const credentials = join(claude, ".credentials.json");
  const claudeJson = join(home, ".claude.json");
  const dotfiles = join(home, "dotfiles", "claude", ".claude");
  const stowTarget = join(dotfiles, "settings.json");
  const stowLink = join(home, ".config", "claude-stow", "settings.json");
  const stowText = "../../dotfiles/claude/.claude/settings.json";
  const chezmoi = join(home, ".local", "share", "chezmoi", "dot_claude");
  const rootLink = join(home, ".claude-root");
  const unknown = join(home, "unknown", "settings.json");
  const broken = join(home, "broken", "settings.json");

  const original =
    '{\n  "$schema": "https://json.schemastore.org/claude-code-settings.json",\n' +
    '  "permissions": {\n    "allow": [\n      "Bash(npm run lint)"\n    ]\n  },\n' +
    '  "env": {\n    "API_TIMEOUT_MS": "1200000",\n    "ANTHROPIC_API_KEY": "fixture-own-api-key"\n  },\n' +
    '  "model": "sonnet",\n' +
    '  "futureSetting": {\n    "nested": [\n      1,\n      2.50,\n      12345678901234567890\n    ]\n  }\n}\n';
  const credentialsBytes = `{"claudeAiOauth":{"accessToken":"${login}"}}\n`;
  const claudeJsonBytes = `{"oauthAccount":{"accountUuid":"${login}"},"projects":{}}\n`;
  const stowOriginal = '{\n  "env": {\n    "API_TIMEOUT_MS": "1"\n  }\n}\n';
  const keep = '{"keep": true}\n';
  const unknownBytes = '{\n  "$schema": "https://example.invalid/agent-settings.json",\n  "env": {}\n}\n';
  const brokenBytes = '{\n  // a comment Claude Code would refuse\n  "env": {}\n}\n';

  put(settings, original);
  put(credentials, credentialsBytes, 0o600);
  put(claudeJson, claudeJsonBytes, 0o600);
  put(stowTarget, stowOriginal, 0o640);
  put(join(dotfiles, "keep.json"), keep);
  mkdirSync(dirname(stowLink), { recursive: true });
  symlinkSync(stowText, stowLink);
  mkdirSync(chezmoi, { recursive: true });
  symlinkSync(chezmoi, rootLink);
  put(unknown, unknownBytes);
  put(broken, brokenBytes);
  const toolsFile = join(home, "tools", "settings.json");
  const toolsBytes = '{\n  "env": {\n    "API_TIMEOUT_MS": "1"\n  }\n}\n';
  put(toolsFile, toolsBytes);

  const tail = '  "autoCompactWindow": 1000000,\n  "autoCompactEnabled": true\n}\n';
  return {
    home,
    settings,
    credentials,
    claude_json: claudeJson,
    stow: { link: stowLink, text: stowText, target: stowTarget, folder: dotfiles },
    root: { link: rootLink, text: chezmoi, file: join(chezmoi, "settings.json") },
    unknown,
    broken,
    tools: {
      settings: toolsFile,
    },
    settings_input: SETTINGS,
    bytes: {
      original,
      credentials: credentialsBytes,
      claude_json: claudeJsonBytes,
      keep,
      unknown: unknownBytes,
      broken: brokenBytes,
      tools: toolsBytes,
      stow: stowOriginal,
      applied:
        '{\n  "$schema": "https://json.schemastore.org/claude-code-settings.json",\n' +
        '  "permissions": {\n    "allow": [\n      "Bash(npm run lint)"\n    ]\n  },\n' +
        `${env(['"API_TIMEOUT_MS": "1200000"'])},\n` +
        '  "model": "opus",\n' +
        '  "futureSetting": {\n    "nested": [\n      1,\n      2.50,\n      12345678901234567890\n    ]\n  },\n' +
        tail,
      edited_timeout: ['"API_TIMEOUT_MS": "1200000"', '"API_TIMEOUT_MS": "600000"'],
      edited_model: ['"model": "opus"', '"model": "fable"'],
      cleared:
        '{\n  "$schema": "https://json.schemastore.org/claude-code-settings.json",\n' +
        '  "permissions": {\n    "allow": [\n      "Bash(npm run lint)"\n    ]\n  },\n' +
        '  "env": {\n    "API_TIMEOUT_MS": "600000",\n    "ANTHROPIC_API_KEY": "fixture-own-api-key"\n  },\n' +
        '  "model": "fable",\n' +
        '  "futureSetting": {\n    "nested": [\n      1,\n      2.50,\n      12345678901234567890\n    ]\n  }\n}\n',
      corrupt: ["{\n", "{\n  // a comment Claude Code would refuse\n"],
      stow_applied: `{\n${env(['"API_TIMEOUT_MS": "1"'])},\n  "model": "opus",\n${tail}`,
      root_applied: `{\n${env([])},\n  "model": "opus",\n${tail}`,
    },
    backups: {
      edits: [
        ['"API_TIMEOUT_MS": "600000"', '"API_TIMEOUT_MS": "900000"'],
        ['"model": "fable"', '"model": "pluxy-model-canary",\n  "outputStyle": "pluxy-style-canary"'],
      ],
      diff: [
        { path: ["env", "API_TIMEOUT_MS"], restore: "changes" },
        { path: ["model"], restore: "changes" },
        { path: ["outputStyle"], restore: "removes" },
      ],
      values: ["fixture-own-api-key", "pluxy-model-canary", "pluxy-style-canary"],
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

export function buildClaudeCodeFixtures(
  root: string,
  home: string,
  tool: string,
  toolManifest: string,
  execution: string,
  executionManifest: string,
): ClaudeCode {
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
  standIn(join(bin, "claude"), records, "claude", false);
  standIn(join(root, "override", "claude"), records, "override", false);

  const key = `pluxy-claude-code-key-${randomBytes(16).toString("hex")}`;
  const login = `pluxy-claude-login-${randomBytes(16).toString("hex")}`;
  writeFileSync(join(root, "keys.json"), JSON.stringify({ key }));
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: CLAUDE_CODE,
      versions,
      login,
      records,
      work,
      terminal: join(bin, "x-terminal-emulator"),
      claude: join(bin, "claude"),
      override: join(root, "override", "claude"),
      ...configs(home, login),
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [key, login], bin };
}
