import { generateKeyPairSync, type KeyObject } from "node:crypto";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { artifact, type Fixture, platform, writeTrustProfile } from "./admission";
import { CLAUDE_CODE } from "./claude-code";
import { index, type Package, pack } from "./routing";

export interface FirstRun {
  registries: { name: string; url: string }[];
  nonce: string;
  bin: string;
}

export function buildFirstRunFixtures(root: string, home: string): FirstRun {
  const bin = join(root, "bin");
  mkdirSync(bin, { recursive: true });
  writeFileSync(join(bin, "claude"), "#!/bin/sh\necho '2.4.1 (Claude Code)'\n", { mode: 0o755 });

  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const placeholder = join(root, "placeholder");
  writeFileSync(placeholder, "#!/bin/sh\nexit 1\n", { mode: 0o755 });
  const p: Package = {
    id: CLAUDE_CODE,
    version: "0.1.0",
    tier: "native",
    app: {
      version: 0,
      tier: "native",
      host_versions: [0],
      programs: { [platform()]: "bin/tool" },
      operations: [
        {
          id: "inspect",
          description: "Report the fixture's state",
          input_schema: { type: "object" },
          output_schema: { type: "object" },
        },
      ],
      state: { version: 0, readable_versions: [0] },
    },
  };
  const file = pack(root, p, placeholder);
  const f: Fixture = { file, id: p.id, version: p.version, tier: "native" };
  const curatedFile = join(root, "curated.json");
  writeFileSync(
    curatedFile,
    JSON.stringify(index([[p, artifact(root, file, f, publicKey, privateKey as KeyObject).entry]])),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, bin };
}
