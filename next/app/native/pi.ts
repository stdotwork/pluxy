import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import {
  chmodSync,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, relative } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { index, type Package, pack } from "./routing";

export const PI = "pluxy/pi-setup";
const ADAPTER = "pluxy-cliproxyapi-provider";

export interface Pi {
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

function files(dir: string, base = dir): Record<string, string> {
  if (!existsSync(dir)) return {};
  const out: Record<string, string> = {};
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, e.name);
    if (e.isDirectory()) Object.assign(out, files(path, base));
    else out[relative(base, path)] = readFileSync(path, "utf8");
  }
  return out;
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

const marker = (version: string) =>
  `{
  "package": "pluxy/pi-setup",
  "adapter": "@router-for-me/pi-cliproxyapi-provider",
  "version": "${version}"
}
`;

const SETTINGS_ORIGINAL = `{
  "theme": "dark",
  "defaultProvider": "anthropic",
  "defaultModel": "claude-sonnet-5-5",
  "packages": [
    "npm:pi-subagents",
    "npm:@router-for-me/pi-cliproxyapi-provider@1.4.20",
    {
      "source": "git:github.com/example/pi-tools@v1",
      "skills": []
    }
  ],
  "futureSetting": [
    1,
    2.50,
    12345678901234567890
  ]
}
`;

const SETTINGS_APPLIED = `{
  "theme": "dark",
  "defaultProvider": "cliproxyapi",
  "defaultModel": "gpt-6.1-sol",
  "packages": [
    "npm:pi-subagents",
    {
      "source": "git:github.com/example/pi-tools@v1",
      "skills": []
    },
    "./pluxy-cliproxyapi-provider"
  ],
  "futureSetting": [
    1,
    2.50,
    12345678901234567890
  ]
}
`;

const SETTINGS_UNINSTALLED = `{
  "theme": "dark",
  "defaultProvider": "cliproxyapi",
  "defaultModel": "gpt-6.1-sol",
  "packages": [
    "npm:pi-subagents",
    {
      "source": "git:github.com/example/pi-tools@v1",
      "skills": []
    }
  ],
  "futureSetting": [
    1,
    2.50,
    12345678901234567890
  ]
}
`;

const SETTINGS_CLEARED = `{
  "theme": "dark",
  "quietStartup": true,
  "defaultProvider": "anthropic",
  "defaultModel": "claude-sonnet-5-5",
  "packages": [
    "npm:pi-subagents",
    {
      "source": "git:github.com/example/pi-tools@v1",
      "skills": []
    },
    "npm:pi-mcp",
    "npm:@router-for-me/pi-cliproxyapi-provider@1.4.20"
  ],
  "futureSetting": [
    1,
    2.50,
    12345678901234567890
  ]
}
`;

const CLIPROXY_ORIGINAL = `{
  "baseUrl": "http://127.0.0.1:8317",
  "fast": true,
  "pause": false
}
`;

const CLIPROXY_APPLIED = `{
  "baseUrl": "http://127.0.0.1:41999",
  "fast": true,
  "pause": false,
  "apiKey": "@KEY@"
}
`;

const CACHE_ORIGINAL = `{"baseUrl":"http://127.0.0.1:8317","models":[],"fetchedAt":1}\n`;

const STOW_SETTINGS = `{
  "theme": "dark"
}
`;

const STOW_SETTINGS_APPLIED = `{
  "theme": "dark",
  "packages": [
    "./pluxy-cliproxyapi-provider"
  ],
  "defaultProvider": "cliproxyapi",
  "defaultModel": "gpt-6.1-sol"
}
`;

const STOW_CLIPROXY = `{
  "fast": false
}
`;

const STOW_CLIPROXY_APPLIED = `{
  "fast": false,
  "baseUrl": "http://127.0.0.1:41999",
  "apiKey": "@KEY@"
}
`;

const ROOT_SETTINGS = `{
  "packages": [
    "./pluxy-cliproxyapi-provider"
  ],
  "defaultProvider": "cliproxyapi",
  "defaultModel": "gpt-6.1-sol"
}
`;

const ROOT_CLIPROXY = `{
  "baseUrl": "http://127.0.0.1:41999",
  "apiKey": "@KEY@"
}
`;

const UNKNOWN = `{
  "packages": {
    "npm:x": true
  }
}
`;

const BROKEN = `{
  "theme": "dark",
}
`;

const KEEP = `{"keep": true}\n`;

function configs(home: string, login: string) {
  const agent = join(home, ".pi", "agent");
  const settings = join(agent, "settings.json");
  const cliproxy = join(agent, "cliproxyapi.json");
  const cache = join(agent, "cliproxyapi-models.json");
  const auth = join(agent, "auth.json");
  const dotfiles = join(home, "dotfiles", "pi", ".pi", "agent");
  const stow = join(home, ".pi-stow");
  const chezmoi = join(home, ".local", "share", "chezmoi", "dot_pi", "agent");
  const rootLink = join(home, ".pi-root");
  const foreign = join(home, "foreign");
  const authText = `{"credential": "${login}"}\n`;

  put(settings, SETTINGS_ORIGINAL);
  put(cliproxy, CLIPROXY_ORIGINAL, 0o600);
  put(cache, CACHE_ORIGINAL);
  put(auth, authText, 0o600);
  put(join(dotfiles, "settings.json"), STOW_SETTINGS, 0o640);
  put(join(dotfiles, "cliproxyapi.json"), STOW_CLIPROXY);
  put(join(dotfiles, "keep.json"), KEEP);
  mkdirSync(stow, { recursive: true });
  symlinkSync("../dotfiles/pi/.pi/agent/settings.json", join(stow, "settings.json"));
  symlinkSync("../dotfiles/pi/.pi/agent/cliproxyapi.json", join(stow, "cliproxyapi.json"));
  mkdirSync(chezmoi, { recursive: true });
  symlinkSync(chezmoi, rootLink);
  put(join(home, "unknown", "settings.json"), UNKNOWN);
  put(join(home, "broken", "settings.json"), BROKEN);
  put(join(foreign, "settings.json"), "{}\n");
  put(join(foreign, ADAPTER, "package.json"), '{"name":"someone-else"}\n');

  return {
    home,
    agent,
    settings,
    cliproxy,
    cache,
    auth,
    adapter: join(agent, ADAPTER),
    stow: {
      folder: stow,
      settings: join(stow, "settings.json"),
      cliproxy: join(stow, "cliproxyapi.json"),
      settings_text: "../dotfiles/pi/.pi/agent/settings.json",
      cliproxy_text: "../dotfiles/pi/.pi/agent/cliproxyapi.json",
      target_settings: join(dotfiles, "settings.json"),
      target_cliproxy: join(dotfiles, "cliproxyapi.json"),
      target_folder: dotfiles,
    },
    root: { link: rootLink, folder: chezmoi },
    unknown: join(home, "unknown"),
    broken: join(home, "broken"),
    foreign: {
      folder: foreign,
      settings: join(foreign, "settings.json"),
      cliproxy: join(foreign, "cliproxyapi.json"),
      package: join(foreign, ADAPTER, "package.json"),
    },
    settings_input: SETTINGS,
    edits: {
      theme: ['"theme": "dark"', '"theme": "light"'],
      quiet: ['"theme": "dark",', '"theme": "dark",\n  "quietStartup": true,'],
      mcp: ['"./pluxy-cliproxyapi-provider"\n', '"./pluxy-cliproxyapi-provider",\n    "npm:pi-mcp"\n'],
      backup: ['"theme": "dark"', '"theme": "pi-theme-canary"'],
      corrupt: ['"theme": "dark",', '"theme": "dark",,'],
      model_shape: ['"defaultModel": "gpt-6.1-sol",', '"defaultModel": 5,'],
      provider_shape: ['"fast": true,', '"fast": true,\n  "providerId": 7,'],
    },
    backups: {
      diff: [{ path: ["theme"], restore: "changes" }],
      values: ["pi-theme-canary"],
    },
    bytes: {
      settings_original: SETTINGS_ORIGINAL,
      settings_applied: SETTINGS_APPLIED,
      settings_uninstalled: SETTINGS_UNINSTALLED,
      settings_cleared: SETTINGS_CLEARED,
      cliproxy_original: CLIPROXY_ORIGINAL,
      cliproxy_applied: CLIPROXY_APPLIED,
      cache_original: CACHE_ORIGINAL,
      auth: authText,
      keep: KEEP,
      unknown: UNKNOWN,
      broken: BROKEN,
      foreign_settings: "{}\n",
      foreign_package: '{"name":"someone-else"}\n',
      stow_settings: STOW_SETTINGS,
      stow_cliproxy: STOW_CLIPROXY,
      stow_settings_applied: STOW_SETTINGS_APPLIED,
      stow_cliproxy_applied: STOW_CLIPROXY_APPLIED,
      root_settings: ROOT_SETTINGS,
      root_cliproxy: ROOT_CLIPROXY,
      marker: marker("1.4.25-pluxy.1"),
      marker_stale: marker("1.4.24-pluxy.1"),
      stale: "// stale\n",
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

export function buildPiFixtures(
  root: string,
  home: string,
  tool: string,
  toolManifest: string,
  execution: string,
  executionManifest: string,
): Pi {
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
  standIn(join(bin, "pi"), records, "pi", false);
  standIn(join(root, "installed", "pi"), records, "installed", false);

  const key = `pluxy-pi-key-${randomBytes(16).toString("hex")}`;
  const login = `pluxy-pi-login-${randomBytes(16).toString("hex")}`;
  writeFileSync(join(root, "keys.json"), JSON.stringify({ key }));
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: PI,
      versions,
      login,
      records,
      work,
      terminal: join(bin, "x-terminal-emulator"),
      pi: join(bin, "pi"),
      installed: join(root, "installed", "pi"),
      local_bin: join(home, ".local", "bin", "pi"),
      agent_bin: join(home, ".pi", "agent", "bin", "pi"),
      adapter_files: files(join(import.meta.dir, "..", "..", "app-tools", "pi-setup", "adapter")),
      ...configs(home, login),
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [key, login], bin };
}
