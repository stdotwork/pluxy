import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { artifact, type Fixture, writeTrustProfile } from "./admission";
import { index, native, type Package, pack } from "./routing";

const object = { type: "object" };
const str = { type: "string" };
const key = { key: str };

const apply = {
  id: "apply",
  description: "Write a client key into a config file",
  effect: "write",
  secrets: { key: "value" },
  input_schema: {
    type: "object",
    properties: {
      ...key,
      file: str,
      crash: { type: "boolean" },
      crash_before: { type: "boolean" },
      leave_open: { type: "boolean" },
      leak: str,
      forward: object,
    },
    required: ["key", "file"],
    additionalProperties: false,
  },
  output_schema: object,
};
const report = {
  id: "report",
  description: "Say what the last start reconciled",
  effect: "read",
  input_schema: { type: "object", additionalProperties: false },
  output_schema: object,
};
const runInput = {
  type: "object",
  properties: { ...key, record: str, steal: str, out: str, consumer: object },
  required: ["key"],
  additionalProperties: false,
};
const run = {
  id: "run",
  description: "Prepare a launch that needs a key",
  effect: "read",
  secrets: { key: "reference" },
  input_schema: runInput,
  output_schema: object,
};
const peek = { ...run, id: "peek", description: "Look at a key reference" };
const deliver = {
  id: "deliver",
  description: "Hand a key to its final consumer",
  effect: "write",
  secrets: { key: "value" },
  input_schema: {
    type: "object",
    properties: { ...key, out: str },
    required: ["key", "out"],
    additionalProperties: false,
  },
  output_schema: object,
};

const serve = {
  id: "serve",
  description: "Ask core with a client key",
  effect: "read",
  secrets: { key: "value" },
  input_schema: {
    type: "object",
    properties: { ...key, base: str, out: str },
    required: ["key", "base", "out"],
    additionalProperties: false,
  },
  output_schema: object,
};

const writer = (version: string) =>
  native(
    "pluxy/writer",
    version,
    {
      operations: [apply, report],
      imports: [
        {
          package: "pluxy/exec",
          contract: [1],
          operations: ["run", "peek"],
          secrets: ["run"],
          required: true,
        },
      ],
    },
    true,
  );

const PACKAGES: Package[] = [
  writer("1.0.0"),
  writer("1.1.0"),
  native("pluxy/exec", "1.0.0", {
    operations: [run, peek],
    exports: { contract: 1, operations: ["run", "peek"] },
    imports: [
      {
        package: "pluxy/consumer",
        contract: [1],
        operations: ["deliver"],
        secrets: ["deliver"],
        required: true,
      },
    ],
  }),
  native("pluxy/consumer", "1.0.0", {
    operations: [deliver],
    exports: { contract: 1, operations: ["deliver"] },
  }),
  native("pluxy/agent", "1.0.0", { operations: [serve] }),
];

export interface Vault {
  registries: { name: string; url: string }[];
  nonce: string;
  canaries: string[];
}

export function buildVaultFixtures(root: string, home: string, program: string): Vault {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const curated: [Package, Record<string, unknown>][] = [];
  for (const p of PACKAGES) {
    const file = pack(root, p, program);
    const f: Fixture = { file, id: p.id, version: p.version, tier: p.tier };
    curated.push([p, artifact(root, file, f, publicKey, privateKey as KeyObject).entry]);
  }
  const curatedFile = join(root, "curated.json");
  writeFileSync(curatedFile, JSON.stringify(index(curated)));
  const keys = {
    key: `pluxy-vault-key-${randomBytes(16).toString("hex")}`,
    backup: `pluxy-vault-backup-${randomBytes(16).toString("hex")}`,
  };
  writeFileSync(join(root, "keys.json"), JSON.stringify(keys));
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [keys.key, keys.backup] };
}
