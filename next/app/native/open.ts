import { generateKeyPairSync, type KeyObject } from "node:crypto";
import {
  chmodSync,
  copyFileSync,
  existsSync,
  mkdirSync,
  readFileSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";
import { artifact, EXE, type Fixture, platform, TOOL, writeTrustProfile } from "./admission";
import { index, native, type Package, pack } from "./routing";

const object = { type: "object" };

const relay = {
  id: "relay",
  description: "Call another package's operation through the host",
  effect: "read",
  input_schema: object,
  output_schema: object,
};

const EXECUTION = "pluxy/execution";

export interface Open {
  registries: { name: string; url: string }[];
  nonce: string;
}

function packOpenTools(
  root: string,
  home: string,
  program: string,
  execution: string,
  manifest: string,
): Open {
  const { privateKey, publicKey } = generateKeyPairSync("ed25519");
  const packages: [Package, string][] = [];
  if (existsSync(execution) && existsSync(manifest)) {
    const m = JSON.parse(readFileSync(manifest, "utf8"));
    packages.push([
      {
        id: m.id,
        version: m.version,
        tier: "native",
        app: { ...m.app, programs: { [platform()]: TOOL } },
      },
      execution,
    ]);
    writeFileSync(join(root, "execution-version"), m.version);
  }
  packages.push([
    native("pluxy/open-relay", "1.0.0", {
      operations: [relay],
      imports: [{ package: EXECUTION, contract: [1], operations: ["prepare", "launch"], required: false }],
    }),
    program,
  ]);
  const curated: [Package, Record<string, unknown>][] = [];
  for (const [p, prog] of packages) {
    const file = pack(root, p, prog);
    const f: Fixture = { file, id: p.id, version: p.version, tier: p.tier };
    curated.push([p, artifact(root, file, f, publicKey, privateKey as KeyObject).entry]);
  }
  const curatedFile = join(root, "curated.json");
  writeFileSync(curatedFile, JSON.stringify(index(curated)));
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce };
}

export function buildOpenFixtures(
  root: string,
  home: string,
  program: string,
  execution: string,
  manifest: string,
): Open {
  const open = packOpenTools(root, home, program, execution, manifest);

  const bin = join(root, "bin");
  mkdirSync(bin);
  copyFileSync(program, join(bin, "xdg-open"));
  chmodSync(join(bin, "xdg-open"), 0o755);

  const sessions = join(root, "codex", "sessions", "2026", "11", "15");
  mkdirSync(sessions, { recursive: true, mode: 0o700 });
  writeFileSync(join(sessions, "rollout-2026-11-15T03-00-00-session.jsonl"), '{"type":"session_meta"}\n', {
    mode: 0o600,
  });
  writeFileSync(join(sessions, "run.sh"), "#!/bin/sh\nexit 0\n", { mode: 0o755 });
  writeFileSync(join(sessions, "rollout-page.jsonl"), "<html><body><script>x</script></body></html>\n", {
    mode: 0o600,
  });
  writeFileSync(join(sessions, "app.desktop"), "[Desktop Entry]\nType=Application\nExec=true\n", {
    mode: 0o600,
  });
  const outside = join(root, "outside");
  mkdirSync(outside);
  writeFileSync(join(outside, "private.txt"), "not the tool's\n", { mode: 0o600 });
  symlinkSync(join(outside, "private.txt"), join(sessions, "rollout-link.jsonl"));
  return open;
}

export function platformOpenSessions(home: string): string {
  return join(home, "open-files", "codex", "sessions", "2026", "11", "18");
}

export function buildPlatformOpenFixtures(
  root: string,
  home: string,
  program: string,
  execution: string,
  manifest: string,
): Open {
  const open = packOpenTools(root, home, program, execution, manifest);
  const files = join(home, "open-files");
  const sessions = platformOpenSessions(home);
  mkdirSync(sessions, { recursive: true, mode: 0o700 });
  for (const name of ["notes.txt", "page.html", "shared.txt"])
    writeFileSync(join(sessions, name), "pluxy's open check\n", { mode: 0o600 });
  writeFileSync(join(sessions, "rollout-2026-11-18T03-00-00-session.jsonl"), '{"type":"session_meta"}\n', {
    mode: 0o600,
  });
  const outside = join(files, "outside");
  mkdirSync(outside, { mode: 0o700 });
  writeFileSync(join(outside, "private.txt"), "not the tool's\n", { mode: 0o600 });
  if (process.platform === "win32") {
    // A junction needs no privilege, unlike a link.
    symlinkSync(outside, join(sessions, "linked"), "junction");
    mkdirSync(join(files, "bin"));
    copyFileSync(program, join(files, "bin", `handler${EXE}`));
  } else {
    symlinkSync(join(outside, "private.txt"), join(sessions, "linked.txt"));
  }
  writeFileSync(join(root, "open.json"), JSON.stringify({ files, execution }));
  return open;
}
