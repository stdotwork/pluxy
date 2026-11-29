import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, readFileSync, symlinkSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { index, type Package, pack } from "./routing";

export const CLAUDE_DESKTOP = "pluxy/claude-desktop";

const ID = "00000000-0000-4000-8000-000000831700";
const OTHER = "3f9b6c2e-8d41-4a7f-9b0e-5c2d7a1e6f40";
const THIRD = "b7e2a9d4-1c6f-4e83-a5b0-9d8c7f6e5a41";

export interface ClaudeDesktop {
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

function standIn(path: string, records: string, name: string) {
  const r = (x: string) => `'${join(records, `${name}.${x}`)}'`;
  put(
    path,
    `#!/bin/sh
[ "$1" = "--version" ] && { echo "0.0.0 (stand-in)"; exit 0; }
for a in "$@"; do printf '%s\\n' "$a"; done > ${r("argv")}
pwd -P > ${r("cwd")}
env > ${r("env")}
: > ${r("done")}
`,
    0o755,
  );
}

const SETTINGS = {
  base_url: "http://127.0.0.1:41999",
  models: [
    { model: "claude-opus-5-5", alias: "", one_m: false },
    { model: "gpt-6.1-sol", alias: "claude-sonnet-5-sol", one_m: true },
    { model: "claude-haiku-5-5", alias: "", one_m: false },
  ],
};

const PROFILE =
  "{\n" +
  '  "inferenceProvider": "gateway",\n' +
  '  "inferenceGatewayBaseUrl": "http://127.0.0.1:41999",\n' +
  '  "inferenceGatewayApiKey": "@KEY@",\n' +
  '  "inferenceGatewayAuthScheme": "bearer",\n' +
  '  "inferenceCredentialKind": "static",\n' +
  '  "modelDiscoveryEnabled": false,\n' +
  '  "bootstrapEnabled": false,\n' +
  '  "disableDeploymentModeChooser": true,\n' +
  '  "inferenceModels": [\n' +
  "    {\n" +
  '      "name": "claude-opus-5-5",\n' +
  '      "anthropicFamilyTier": "opus",\n' +
  '      "isFamilyDefault": true\n' +
  "    },\n" +
  "    {\n" +
  '      "name": "claude-sonnet-5-sol",\n' +
  '      "labelOverride": "gpt-6.1-sol",\n' +
  '      "anthropicFamilyTier": "sonnet",\n' +
  '      "isFamilyDefault": true,\n' +
  '      "supports1m": true,\n' +
  '      "prefer1m": true\n' +
  "    },\n" +
  "    {\n" +
  '      "name": "claude-haiku-5-5",\n' +
  '      "anthropicFamilyTier": "haiku",\n' +
  '      "isFamilyDefault": true\n' +
  "    }\n" +
  "  ]\n" +
  "}\n";

const META_NEW = `{\n  "appliedId": "${ID}",\n  "entries": [\n    {\n      "id": "${ID}",\n      "name": "pluxy"\n    }\n  ]\n}\n`;

const DEPLOYMENT_NEW = '{\n  "deploymentMode": "3p"\n}\n';

function configs(home: string, login: string) {
  const threep = join(home, ".config", "Claude-3p");
  const library = join(threep, "configLibrary");
  const deployment = join(threep, "claude_desktop_config.json");
  const standard = join(home, ".config", "Claude", "claude_desktop_config.json");
  const loginFile = join(home, ".config", "Claude", "config.json");
  const dotfiles = join(home, "dotfiles", "claude-desktop");
  const stowTarget = join(dotfiles, "claude_desktop_config.json");
  const stowLink = join(home, ".config", "claude-desktop-stow", "claude_desktop_config.json");
  const stowText = "../../dotfiles/claude-desktop/claude_desktop_config.json";
  const chezmoi = join(home, ".local", "share", "chezmoi", "private_dot_config", "private_Claude-3p");
  const rootLink = join(home, ".claude-desktop-root");
  const unknown = join(home, "unknown", "Claude-3p");
  const broken = join(home, "broken", "Claude-3p");

  const deploymentOriginal =
    '{\n  "deploymentMode": "1p",\n  "preferences": {\n    "menuBarEnabled": false\n  }\n}\n';
  const standardBytes = '{\n  "mcpServers": {}\n}\n';
  const loginBytes = `{"oauth:tokenCache":"${login}"}\n`;
  const metaOriginal =
    `{\n  "appliedId": "${OTHER}",\n  "entries": [\n    {\n      "id": "${OTHER}",\n      "name": "Work gateway"\n    }\n  ],\n` +
    '  "hybridPointer": {\n    "bootstrapUrl": "https://config.example.invalid"\n  },\n' +
    '  "futureKey": 12345678901234567890\n}\n';
  const otherBytes =
    '{\n  "inferenceProvider": "gateway",\n  "inferenceGatewayBaseUrl": "https://gateway.example.invalid",\n' +
    '  "inferenceGatewayApiKey": "fixture-work-gateway-key"\n}\n';
  const stowOriginal = '{\n  "deploymentMode": "any"\n}\n';
  const stowProfile = '{\n  "coworkEgressAllowedHosts": [\n    "*"\n  ]\n}\n';
  const keep = '{"keep": true}\n';
  const unknownMeta = '{\n  "appliedId": "x",\n  "entries": {\n    "id": "x"\n  }\n}\n';
  const brokenBytes = '{\n  // a comment Claude Desktop would refuse\n  "deploymentMode": "1p"\n}\n';

  put(standard, standardBytes);
  put(loginFile, loginBytes, 0o600);
  put(stowTarget, stowOriginal, 0o640);
  put(join(dotfiles, "keep.json"), keep);
  put(join(dotfiles, "configLibrary", `${ID}.json`), stowProfile);
  mkdirSync(dirname(stowLink), { recursive: true });
  symlinkSync(stowText, stowLink);
  mkdirSync(chezmoi, { recursive: true });
  symlinkSync(chezmoi, rootLink);
  put(join(unknown, "configLibrary", "_meta.json"), unknownMeta);
  put(join(broken, "claude_desktop_config.json"), brokenBytes);
  mkdirSync(join(broken, "configLibrary"), { recursive: true });

  const metaApplied =
    `{\n  "appliedId": "${ID}",\n  "entries": [\n    {\n      "id": "${OTHER}",\n      "name": "Work gateway"\n    },\n` +
    `    {\n      "id": "${ID}",\n      "name": "pluxy"\n    }\n  ],\n` +
    '  "futureKey": 12345678901234567890\n}\n';
  return {
    home,
    threep,
    library,
    deployment,
    profile: join(library, `${ID}.json`),
    meta: join(library, "_meta.json"),
    other: join(library, `${OTHER}.json`),
    standard,
    login_file: loginFile,
    stow: {
      link: stowLink,
      text: stowText,
      target: stowTarget,
      folder: dotfiles,
      profile: join(dotfiles, "configLibrary", `${ID}.json`),
      meta: join(dotfiles, "configLibrary", "_meta.json"),
    },
    root: { link: rootLink, text: chezmoi, library: join(chezmoi, "configLibrary") },
    unknown,
    broken,
    settings_input: SETTINGS,
    bytes: {
      deployment: deploymentOriginal,
      standard: standardBytes,
      login: loginBytes,
      meta: metaOriginal,
      other: otherBytes,
      keep,
      stow: stowOriginal,
      stow_profile: stowProfile,
      unknown_meta: unknownMeta,
      broken: brokenBytes,
      deployment_applied:
        '{\n  "deploymentMode": "3p",\n  "preferences": {\n    "menuBarEnabled": false\n  }\n}\n',
      profile_applied: PROFILE,
      meta_applied: metaApplied,
      edited_preference: ['"menuBarEnabled": false', '"menuBarEnabled": true'],
      broken_meta: ['  "futureKey"', '  // broken\n  "futureKey"'],
      // Claude Desktop sealing the key in place at its next launch (its keystore).
      sealed: [
        '"inferenceGatewayApiKey": "@KEY@"',
        '"inferenceGatewayApiKey": "pluxy-sealed-v1:AAAAfixture"',
      ],
      added_entry: [
        `      "name": "pluxy"\n    }`,
        `      "name": "pluxy"\n    },\n    {\n      "id": "${THIRD}",\n      "name": "Personal"\n    }`,
      ],
      deployment_cleared:
        '{\n  "deploymentMode": "1p",\n  "preferences": {\n    "menuBarEnabled": true\n  }\n}\n',
      meta_cleared:
        `{\n  "appliedId": "${OTHER}",\n  "entries": [\n    {\n      "id": "${OTHER}",\n      "name": "Work gateway"\n    },\n` +
        `    {\n      "id": "${THIRD}",\n      "name": "Personal"\n    }\n  ],\n` +
        '  "futureKey": 12345678901234567890,\n' +
        '  "hybridPointer": {\n    "bootstrapUrl": "https://config.example.invalid"\n  }\n}\n',
      stow_applied: '{\n  "deploymentMode": "3p"\n}\n',
      stow_profile_applied: `{\n  "coworkEgressAllowedHosts": [\n    "*"\n  ],\n${PROFILE.slice(2)}`,
      meta_new: META_NEW,
      deployment_new: DEPLOYMENT_NEW,
    },
    backups: {
      edit: ['"menuBarEnabled": true', '"menuBarEnabled": "pluxy-backup-canary"'],
      diff: [{ path: ["preferences", "menuBarEnabled"], restore: "changes" }],
      values: ["pluxy-backup-canary", "fixture-work-gateway-key"],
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

export function buildClaudeDesktopFixtures(
  root: string,
  home: string,
  tool: string,
  toolManifest: string,
  execution: string,
  executionManifest: string,
): ClaudeDesktop {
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
  mkdirSync(records);
  standIn(join(bin, "claude-desktop"), records, "app");
  standIn(join(root, "override", "claude-desktop"), records, "override");

  const key = `pluxy-claude-desktop-key-${randomBytes(16).toString("hex")}`;
  const login = `pluxy-claude-desktop-login-${randomBytes(16).toString("hex")}`;
  const account = `pluxy-claude-desktop-account-${randomBytes(16).toString("hex")}`;
  writeFileSync(join(root, "keys.json"), JSON.stringify({ key, account }));
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: CLAUDE_DESKTOP,
      profile_id: ID,
      versions,
      login,
      records,
      app: join(bin, "claude-desktop"),
      override: join(root, "override", "claude-desktop"),
      ...configs(home, login),
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [key, login, account], bin };
}
