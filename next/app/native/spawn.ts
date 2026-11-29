import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, copyFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { artifact, type Fixture, writeTrustProfile } from "./admission";
import { index, native, type Package, pack } from "./routing";

const object = { type: "object" };
const str = { type: "string" };

const start = {
  id: "start",
  description: "Start an agent, or a managed runtime",
  effect: "launch",
  secrets: { key: "reference" },
  input_schema: {
    type: "object",
    properties: {
      executable: str,
      argv: { type: "array", items: str },
      cwd: str,
      lifetime: { type: "string", enum: ["detached", "managed"] },
      environment: object,
      key: str,
      record: str,
      again: { type: "boolean" },
      hold: str,
      stdin: str,
    },
    required: ["executable", "argv", "cwd"],
    additionalProperties: false,
  },
  output_schema: object,
};
const runtime = {
  id: "runtime",
  description: "Look at, stop or restart a managed runtime",
  effect: "read",
  input_schema: {
    type: "object",
    properties: {
      op: { type: "string", enum: ["status", "stop", "restart", "list", "spawn"] },
      runtime: str,
    },
    required: ["op"],
    additionalProperties: false,
  },
  output_schema: object,
};
const crash = {
  id: "crash",
  description: "Exit at once",
  effect: "read",
  input_schema: { type: "object", additionalProperties: false },
  output_schema: object,
};

const relay = {
  id: "relay",
  description: "Pass a launch on to another package, with this call's key reference",
  effect: "read",
  secrets: { key: "reference" },
  input_schema: {
    type: "object",
    properties: { package: str, op: str, input: object, key: str, key_as: str },
    required: ["package", "op", "input", "key", "key_as"],
    additionalProperties: false,
  },
  output_schema: object,
};

const PACKAGES: Package[] = [
  native("pluxy/launcher", "1.0.0", {
    operations: [start, runtime, crash],
    exports: { contract: 1, operations: ["start"] },
  }),
  native("pluxy/other", "1.0.0", {
    operations: [runtime, relay],
    imports: [
      { package: "pluxy/launcher", contract: [1], operations: ["start"], secrets: ["start"], required: true },
    ],
  }),
];

export interface Spawn {
  registries: { name: string; url: string }[];
  nonce: string;
  canaries: string[];
  env: Record<string, string>;
}

export function buildSpawnFixtures(root: string, home: string, program: string): Spawn {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const curated: [Package, Record<string, unknown>][] = [];
  for (const p of PACKAGES) {
    const file = pack(root, p, program);
    const f: Fixture = { file, id: p.id, version: p.version, tier: p.tier };
    curated.push([p, artifact(root, file, f, publicKey, privateKey as KeyObject).entry]);
  }
  const curatedFile = join(root, "curated.json");
  writeFileSync(curatedFile, JSON.stringify(index(curated)));
  const agent = join(root, "agent");
  copyFileSync(program, agent);
  chmodSync(agent, 0o755);
  const keys = {
    key: `pluxy-spawn-key-${randomBytes(16).toString("hex")}`,
    provider: `pluxy-spawn-provider-${randomBytes(16).toString("hex")}`,
    test: `pluxy-spawn-test-${randomBytes(16).toString("hex")}`,
    inherit: `pluxy-spawn-inherit-${randomBytes(8).toString("hex")}`,
  };
  writeFileSync(join(root, "keys.json"), JSON.stringify(keys));
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return {
    registries: [{ name: "curated", url: curatedFile }],
    nonce,
    canaries: [keys.key, keys.provider, keys.test],
    env: {
      OPENAI_API_KEY: keys.provider,
      PLUXY_TEST_SPAWN_CANARY: keys.test,
      FIXTURE_INHERIT: keys.inherit,
    },
  };
}
