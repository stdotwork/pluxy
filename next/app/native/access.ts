import { spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, randomUUID, sign } from "node:crypto";
import { mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { platform } from "./admission";

const PAGE_SCRIPT = `let port;
const queue = [];
addEventListener("message", (e) => {
  if (e.source !== parent) return;
  const d = e.data;
  if (d && d.pluxy === "host" && d.type === "welcome" && e.ports[0] && !port) {
    port = e.ports[0];
    port.onmessage = (r) => {
      const m = r.data;
      if (m && typeof m.id === "string") parent.postMessage({ accessReply: m }, "*");
    };
    port.postMessage({ v: 0, id: "ready", method: "theme.get", params: null });
    for (const c of queue.splice(0)) port.postMessage(c);
  } else if (d && d.accessCall) {
    const c = { v: 0, id: d.accessCall.id, method: d.accessCall.method, params: d.accessCall.params };
    if (port) port.postMessage(c);
    else queue.push(c);
  }
});
parent.postMessage({ pluxy: "page", v: 0, type: "hello", versions: [0] }, "*");
`;

interface Resource {
  id: string;
  kind: "file" | "subtree";
  operations: string[];
}

interface Fixture {
  file: string;
  id: string;
  version: string;
  page: string;
  resources: Resource[];
  signed: boolean;
}

function pack(root: string, f: Fixture): string {
  const dir = join(root, `pkg-${f.file}`);
  mkdirSync(join(dir, "pages"), { recursive: true });
  const marker = `${f.id.split("/")[1]}-${f.version}`;
  const manifest = {
    manifest_version: 1,
    id: f.id,
    version: f.version,
    app: {
      version: 0,
      tier: "web",
      host_versions: [0],
      ui: {
        version: 0,
        dir: "pages",
        pages: [
          { id: f.page, title: `${f.page} ${f.version}`, short: f.page.slice(0, 8), path: "index.html" },
        ],
      },
      resources: f.resources,
    },
  };
  writeFileSync(join(dir, "pluxy-extension.json"), JSON.stringify(manifest));
  writeFileSync(
    join(dir, "pages", "index.html"),
    `<!doctype html><meta charset="utf-8"><title>${marker}</title><script src="page.js"></script><p>${marker}</p>`,
  );
  writeFileSync(join(dir, "pages", "page.js"), PAGE_SCRIPT);
  const archive = join(root, f.file);
  const r = spawnSync("tar", ["-czf", archive, "-C", dir, "."], { stdio: "inherit" });
  if (r.status !== 0) throw new Error(`tar exited with ${r.status}`);
  rmSync(dir, { recursive: true, force: true });
  return archive;
}

export function buildAccessFixtures(root: string): object {
  const { publicKey, privateKey } = generateKeyPairSync("ed25519");
  const jwk = publicKey.export({ format: "jwk" });
  const publicHex = Buffer.from(jwk.x as string, "base64url").toString("hex");
  const keyId = `run-${randomUUID().slice(0, 8)}`;

  const files: Resource[] = [
    { id: "config", kind: "file", operations: ["read"] },
    { id: "tree", kind: "subtree", operations: ["list", "read"] },
  ];
  const fixtures: Record<string, Fixture> = {
    files1: {
      file: "files-1.0.0.tar.gz",
      id: "example/files",
      version: "1.0.0",
      page: "files",
      resources: files,
      signed: true,
    },
    files2: {
      file: "files-2.0.0.tar.gz",
      id: "example/files",
      version: "2.0.0",
      page: "files",
      resources: files,
      signed: true,
    },
    other: {
      file: "other-1.0.0.tar.gz",
      id: "example/other",
      version: "1.0.0",
      page: "other",
      resources: [
        { id: "config", kind: "file", operations: ["read"] },
        { id: "doc", kind: "file", operations: ["read"] },
      ],
      signed: true,
    },
    plain: {
      file: "plain-1.0.0.tar.gz",
      id: "example/plain",
      version: "1.0.0",
      page: "plain",
      resources: [{ id: "config", kind: "file", operations: ["read"] }],
      signed: false,
    },
  };
  const digests: Record<string, string> = {};
  const artifacts: Record<string, object> = {};
  for (const [key, f] of Object.entries(fixtures)) {
    const bytes = readFileSync(pack(root, f));
    const sha256 = createHash("sha256").update(bytes).digest("hex");
    digests[key] = sha256;
    const artifact: Record<string, unknown> = { url: f.file, sha256, size: bytes.length };
    if (f.signed) {
      const descriptor = JSON.stringify({
        id: f.id,
        version: f.version,
        tier: "web",
        platform: platform(),
        size: bytes.length,
        sha256,
      });
      artifact.key_id = keyId;
      artifact.public_key = publicHex;
      artifact.descriptor = descriptor;
      artifact.signature = sign(null, Buffer.from(descriptor), privateKey).toString("hex");
    }
    artifacts[key] = artifact;
  }
  const index = (keys: string[]) => {
    const packages: Record<string, { releases: object[] }> = {};
    for (const key of keys) {
      const f = fixtures[key] as Fixture;
      packages[f.id] ??= { releases: [] };
      packages[f.id]?.releases.unshift({ version: f.version, artifacts: { [platform()]: artifacts[key] } });
    }
    return JSON.stringify({ registry_version: 0, packages });
  };
  writeFileSync(join(root, "signed.json"), index(["files1", "files2", "other", "plain"]));
  writeFileSync(join(root, "mirror.json"), index(["files1"]));

  const data = join(root, "data");
  const text = (name: string) => `${name}-${randomUUID()}\n`;
  const contents = {
    config: text("config"),
    sibling: text("sibling"),
    other: text("other"),
    outside: text("outside"),
    top: text("top"),
    inner: text("inner"),
    portal: text("portal"),
    replaced: text("replaced"),
  };
  mkdirSync(join(data, "stow"), { recursive: true });
  mkdirSync(join(data, "tree", "inner"), { recursive: true });
  mkdirSync(join(data, "tree", "notes"));
  writeFileSync(join(data, "stow", "config"), contents.config);
  symlinkSync(join("stow", "config"), join(data, "config"));
  writeFileSync(join(data, "stow", "sibling"), contents.sibling);
  writeFileSync(join(data, "other.txt"), contents.other);
  writeFileSync(join(data, "outside.txt"), contents.outside);
  writeFileSync(join(data, "tree", "top.txt"), contents.top);
  writeFileSync(join(data, "tree", "inner", "ok.txt"), contents.inner);
  symlinkSync(join("inner", "ok.txt"), join(data, "tree", "inside"));
  symlinkSync(join("..", "outside.txt"), join(data, "tree", "escape"));
  writeFileSync(join(data, "portal.txt"), contents.portal);

  writeFileSync(
    join(root, "expect.json"),
    JSON.stringify({ digests, key_id: keyId, public_key: publicHex, data, contents }),
  );
  return {
    version: 0,
    registries: [
      { name: "signed", url: join(root, "signed.json") },
      { name: "mirror", url: join(root, "mirror.json") },
    ],
  };
}
