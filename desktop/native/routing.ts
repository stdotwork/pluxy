import { generateKeyPairSync, type KeyObject } from "node:crypto";
import { chmodSync, copyFileSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { artifact, EXE, type Fixture, PROGRAM, platform, TOOL, tarGz, writeTrustProfile } from "./admission";

const ITEMS = ["alpha", "be", "gamma-delta"];
const object = { type: "object" };

export const PAGE_SCRIPT = `let port;
addEventListener("message", (e) => {
  if (e.source !== parent) return;
  const d = e.data;
  if (d && d.pluxy === "host" && d.type === "welcome" && e.ports[0] && !port) {
    port = e.ports[0];
    port.onmessage = (r) => parent.postMessage({ routeReply: r.data }, "*");
    setInterval(() => parent.postMessage({ routeReady: true }, "*"), 200);
  } else if (d && d.routeCall && port) {
    port.postMessage({ v: 0, id: d.routeCall.id, method: d.routeCall.method, params: d.routeCall.params });
  }
});
parent.postMessage({ pluxy: "page", v: 0, type: "hello", versions: [0] }, "*");
`;

export const summary = {
  id: "summary",
  description: "Count the items and name the longest",
  effect: "read",
  input_schema: {
    type: "object",
    properties: { items: { type: "array", items: { type: "string", maxLength: 64 }, maxItems: 16 } },
    required: ["items"],
    additionalProperties: false,
  },
  output_schema: {
    type: "object",
    properties: { count: { type: "integer" }, longest: { type: "string" } },
    required: ["count", "longest"],
  },
};
const wait = {
  id: "wait",
  description: "Wait until cancelled",
  effect: "read",
  input_schema: { type: "object", additionalProperties: false },
  output_schema: object,
};
const store = {
  id: "store",
  description: "Store a value",
  effect: "write",
  input_schema: {
    type: "object",
    properties: { value: { type: "string", maxLength: 64 } },
    required: ["value"],
    additionalProperties: false,
  },
  output_schema: object,
};
const launch = {
  id: "launch",
  description: "Start a program",
  effect: "launch",
  input_schema: {
    type: "object",
    properties: {
      executable: { type: "string" },
      argv: { type: "array", items: { type: "string" } },
      cwd: { type: "string" },
    },
    required: ["executable", "argv", "cwd"],
    additionalProperties: false,
  },
  output_schema: object,
};
const relay = {
  id: "relay",
  description: "Call another package's operation through the host",
  effect: "read",
  input_schema: object,
  output_schema: object,
};

const jobsOp = {
  id: "jobs",
  description: "Ask the host's job service",
  effect: "read",
  input_schema: object,
  output_schema: object,
};
const take = {
  id: "take",
  description: "Take a delivery of a job",
  effect: "read",
  input_schema: object,
  output_schema: object,
};
const report = {
  id: "report",
  description: "Say what was delivered",
  effect: "read",
  input_schema: object,
  output_schema: object,
};
const scan = {
  id: "scan",
  description: "Send items as a job",
  effect: "read",
  input_schema: {
    type: "object",
    properties: {
      count: { type: "integer", minimum: 0, maximum: 64 },
      mode: { type: "string" },
      hold: { type: "integer", minimum: 0, maximum: 1000 },
    },
    additionalProperties: false,
  },
  output_schema: object,
};
const ITEMS_KIND = "pluxy/jobs-hub/items";

export interface Package {
  id: string;
  version: string;
  tier: "native" | "web";
  app: Record<string, unknown>;
  page?: boolean;
}

const TARGET_EXPORTS = { contract: 1, operations: ["summary", "wait", "store", "launch"] };
const targetImport = (operations: string[], contract = [1]) => ({
  package: "pluxy/target",
  contract,
  operations,
  required: true,
});

export function native(id: string, version: string, app: Record<string, unknown>, page = false): Package {
  return {
    id,
    version,
    tier: "native",
    page,
    app: {
      version: 0,
      tier: "native",
      host_versions: [0],
      programs: { [platform()]: TOOL },
      state: { version: 0, readable_versions: [0] },
      ...app,
    },
  };
}

function web(id: string, imports: object[]): Package {
  return {
    id,
    version: "1.0.0",
    tier: "web",
    page: true,
    app: { version: 0, tier: "web", host_versions: [0], imports },
  };
}

const PACKAGES: Package[] = [
  native("pluxy/jobs-hub", "1.0.0", {
    operations: [jobsOp, take, report],
    consumes: [{ kind: ITEMS_KIND, schema: [1], deliver: "take" }],
  }),
  native("pluxy/jobs-source", "1.0.0", {
    operations: [scan],
    produces: [{ kind: ITEMS_KIND, schema: 1, operation: "scan" }],
  }),
  native("pluxy/jobs-source", "1.1.0", {
    operations: [scan],
    produces: [{ kind: ITEMS_KIND, schema: 1, operation: "scan" }],
  }),
  native("pluxy/jobs-other", "1.0.0", {
    operations: [scan],
    produces: [{ kind: ITEMS_KIND, schema: 2, operation: "scan" }],
  }),
  native("pluxy/jobs-thief", "1.0.0", {
    operations: [jobsOp, take],
    consumes: [{ kind: "pluxy/jobs-thief/items", schema: [1], deliver: "take" }],
  }),
  native("pluxy/jobs-dup", "1.0.0", {
    operations: [scan],
    produces: [
      { kind: ITEMS_KIND, schema: 1, operation: "scan" },
      { kind: ITEMS_KIND, schema: 1, operation: "scan" },
    ],
  }),
  native("pluxy/jobs-outside", "1.0.0", {
    operations: [take],
    consumes: [{ kind: ITEMS_KIND, schema: [1], deliver: "take" }],
  }),
  native(
    "pluxy/target",
    "1.0.0",
    { operations: [summary, wait, store, launch], exports: TARGET_EXPORTS },
    true,
  ),
  native(
    "pluxy/target",
    "2.0.0",
    { operations: [summary, wait, store, launch], exports: TARGET_EXPORTS },
    true,
  ),
  native("pluxy/relay", "1.0.0", {
    operations: [relay],
    imports: [targetImport(["summary", "wait", "launch"])],
  }),
  native("pluxy/needs-v2", "1.0.0", { operations: [relay], imports: [targetImport(["summary"], [2])] }),
  native("pluxy/cycle-a", "1.0.0", {
    operations: [relay],
    exports: { contract: 1, operations: ["relay"] },
    imports: [{ package: "pluxy/cycle-b", contract: [1], operations: ["relay"], required: false }],
  }),
  native("pluxy/cycle-b", "1.0.0", {
    operations: [relay],
    exports: { contract: 1, operations: ["relay"] },
    imports: [{ package: "pluxy/cycle-a", contract: [1], operations: ["relay"], required: false }],
  }),
  web("pluxy/guide", [targetImport(["summary", "wait", "store", "launch"])]),
  web("example/hub-viewer", [targetImport(["summary"])]),
];

export function pack(root: string, p: Package, program: string): string {
  const file = `${p.id.replace("/", "-")}-${p.version}.tar.gz`;
  const dir = join(root, `pkg-${file}`);
  mkdirSync(dir, { recursive: true });
  const app = { ...p.app };
  if (p.page) {
    mkdirSync(join(dir, "pages"));
    app.ui = {
      version: 0,
      dir: "pages",
      pages: [{ id: "page", title: p.id, short: "Page", path: "index.html" }],
    };
    writeFileSync(
      join(dir, "pages", "index.html"),
      `<!doctype html><meta charset="utf-8"><title>${p.id}</title><script src="page.js"></script><p>${p.id}</p>`,
    );
    writeFileSync(join(dir, "pages", "page.js"), PAGE_SCRIPT);
  }
  if (p.tier === "native") {
    const named = (app.programs as Record<string, string> | undefined)?.[platform()] ?? TOOL;
    mkdirSync(dirname(join(dir, named)), { recursive: true });
    copyFileSync(program, join(dir, named));
    chmodSync(join(dir, named), 0o755);
  }
  writeFileSync(
    join(dir, "pluxy-extension.json"),
    JSON.stringify({ manifest_version: 1, id: p.id, version: p.version, app }),
  );
  tarGz(join(root, file), dir);
  rmSync(dir, { recursive: true, force: true });
  return file;
}

export function index(entries: [Package, Record<string, unknown>][]): object {
  const packages: Record<string, { releases: object[] }> = {};
  for (const [p, entry] of entries) {
    const listed = packages[p.id] ?? { releases: [] };
    packages[p.id] = listed;
    listed.releases.push({ version: p.version, artifacts: { [platform()]: entry } });
  }
  return { registry_version: 0, packages };
}

export interface Routing {
  registries: { name: string; url: string }[];
  nonce: string;
}

export function buildRoutingFixtures(root: string, home: string, program: string): Routing {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const curated: [Package, Record<string, unknown>][] = [];
  const untrusted: [Package, Record<string, unknown>][] = [];
  const sha256: Record<string, string> = {};
  for (const p of PACKAGES) {
    const file = pack(root, p, program);
    const f: Fixture = { file, id: p.id, version: p.version, tier: p.tier };
    const reserved = p.id.startsWith("pluxy/");
    const a = artifact(root, file, f, publicKey, reserved ? (privateKey as KeyObject) : undefined);
    (reserved ? curated : untrusted).push([p, a.entry]);
    sha256[`${p.id} ${p.version}`] = a.sha256;
  }
  const curatedFile = join(root, "curated.json");
  const untrustedFile = join(root, "untrusted.json");
  writeFileSync(curatedFile, JSON.stringify(index(curated)));
  writeFileSync(untrustedFile, JSON.stringify(index(untrusted)));
  const executable = join(root, `launch-me${EXE}`);
  writeFileSync(executable, PROGRAM, { mode: 0o755 });
  const longest = ITEMS.reduce((a, b) => (b.length > a.length ? b : a), "");
  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({
      sha256,
      items: ITEMS,
      count: ITEMS.length,
      longest,
      launch: { executable, argv: ["launch-me", "--routing-check"], cwd: root },
    }),
  );
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return {
    registries: [
      { name: "curated", url: curatedFile },
      { name: "untrusted", url: untrustedFile },
    ],
    nonce,
  };
}
