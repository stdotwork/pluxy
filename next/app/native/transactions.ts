import { spawnSync } from "node:child_process";
import { generateKeyPairSync, type KeyObject } from "node:crypto";
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { dirname, join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";

export const WRITER_ID = "pluxy/fixture-writer";

export interface Transactions {
  registries: { name: string; url: string }[];
  nonce: string;
}

function put(path: string, bytes: string, mode = 0o644) {
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, bytes);
  chmodSync(path, mode);
}

function configs(home: string) {
  const dotfiles = join(home, "dotfiles", "fixture", ".config", "fixture");
  const stowTarget = join(dotfiles, "settings.json");
  const stowLink = join(home, ".config", "fixture", "settings.json");
  const stowText = "../../dotfiles/fixture/.config/fixture/settings.json";
  const alt = join(home, "dotfiles", "alt", "settings.json");
  const chezmoi = join(home, ".local", "share", "chezmoi", "fixture-root");
  const rootLink = join(home, ".fixture-root");
  const outside = join(home, "outside.json");

  const settings = '{\n  "theme": "light",\n  "keep": {"a": 1}\n}\n';
  const a = '{ "name": "a" }\n';
  put(stowTarget, settings, 0o640);
  put(join(dotfiles, "other.json"), '{"other": true}\n');
  put(alt, '{"alt": true}\n');
  mkdirSync(dirname(stowLink), { recursive: true });
  symlinkSync(stowText, stowLink);
  put(join(chezmoi, "a.json"), a);
  put(outside, '{"outside": true}\n');
  symlinkSync(outside, join(chezmoi, "inner-link.json"));
  symlinkSync(chezmoi, rootLink);

  return {
    home,
    stow: { link: stowLink, text: stowText, target: stowTarget, alt, folder: dotfiles },
    root: {
      link: rootLink,
      text: chezmoi,
      folder: chezmoi,
      a: join(chezmoi, "a.json"),
      b: join(chezmoi, "b.json"),
    },
    outside,
    bytes: {
      settings,
      a,
      outside: '{"outside": true}\n',
      other: '{"other": true}\n',
      alt: '{"alt": true}\n',
      settingsApplied:
        '{\n  "theme": "light",\n  "keep": {\n    "a": 1\n  },\n  "model": "fixture-model",\n  "proxy": "http://127.0.0.1:9"\n}\n',
      aApplied: '{\n  "name": "a",\n  "managed": true\n}\n',
      bApplied: '{\n  "managed": true\n}\n',
      settingsEdited:
        '{\n  "theme": "light",\n  "keep": {\n    "a": 1\n  },\n  "model": "fixture-model",\n  "proxy": "http://127.0.0.1:9",\n  "editor": "vim"\n}\n',
      settingsEditedAgain:
        '{\n  "theme": "light",\n  "keep": {\n    "a": 1\n  },\n  "model": "user-model",\n  "proxy": "http://127.0.0.1:9",\n  "editor": "vim"\n}\n',
      settingsCleared:
        '{\n  "theme": "light",\n  "keep": {\n    "a": 1\n  },\n  "model": "user-model",\n  "editor": "vim"\n}\n',
      aEdited: '{\n  "name": "a",\n  "managed": true,\n  "user": 1\n}\n',
      competing: '{"competing": true}\n',
      bCrash: '{\n  "crash": 3\n}\n',
    },
  };
}

function packWriter(
  root: string,
  tools: string,
  program: string,
  publicKey: KeyObject,
  privateKey: KeyObject,
) {
  const manifestPath = join(
    tools,
    "lib",
    "transactions",
    "examples",
    "fixture-writer",
    "pluxy-extension.json",
  );
  if (!existsSync(program) || !existsSync(manifestPath)) return undefined;
  const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
  const dir = join(root, "pkg-fixture-writer");
  mkdirSync(join(dir, "bin"), { recursive: true });
  const bin = "bin/fixture-writer";
  manifest.app.programs = { [platform()]: bin };
  copyFileSync(program, join(dir, bin));
  chmodSync(join(dir, bin), 0o755);
  writeFileSync(join(dir, "pluxy-extension.json"), JSON.stringify(manifest));
  const f: Fixture = {
    file: `fixture-writer-${manifest.version}.tar.gz`,
    id: WRITER_ID,
    version: manifest.version,
    tier: "native",
  };
  const r = spawnSync("tar", ["-czf", join(root, f.file), "-C", dir, "."], { stdio: "inherit" });
  if (r.status !== 0) throw new Error(`tar exited with ${r.status}`);
  rmSync(dir, { recursive: true, force: true });
  return { version: manifest.version as string, bin, ...artifact(root, f.file, f, publicKey, privateKey) };
}

export function buildTransactionsFixtures(
  root: string,
  home: string,
  tools: string,
  program: string,
): Transactions {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const writer = packWriter(root, tools, program, publicKey, privateKey);
  const curated = join(root, "curated.json");
  writeFileSync(
    curated,
    JSON.stringify({
      registry_version: 0,
      packages: writer
        ? {
            [WRITER_ID]: {
              releases: [{ version: writer.version, artifacts: { [platform()]: writer.entry } }],
            },
          }
        : {},
    }),
  );
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      id: WRITER_ID,
      version: writer?.version ?? "0.1.0",
      sha256: writer?.sha256 ?? null,
      bin: writer?.bin ?? "bin/fixture-writer",
      ...configs(home),
    }),
  );
  const nonce = writeTrustProfile(home, [curated], publicKey);
  return { registries: [{ name: "curated", url: curated }], nonce };
}
