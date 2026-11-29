import { generateKeyPairSync, type KeyObject, randomBytes } from "node:crypto";
import { chmodSync, copyFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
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
const launchImport = { package: EXECUTION, contract: [1], operations: ["launch"], required: true };

/** npm 9's command shim of a Node script at rel in the shim's folder, as cmd-shim 9.0.2 writes it. */
function npmShim(rel: string): string {
  return [
    "@ECHO off",
    "GOTO start",
    ":find_dp0",
    "SET dp0=%~dp0",
    "EXIT /b",
    ":start",
    "SETLOCAL",
    "CALL :find_dp0",
    "",
    'IF EXIST "%dp0%\\node.exe" (',
    '  SET "_prog=%dp0%\\node.exe"',
    ") ELSE (",
    '  SET "_prog=node"',
    ")",
    "",
    `endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & set PATHEXT=%PATHEXT:;.JS;=;% & "%_prog%"  "%dp0%\\${rel}" %*`,
    "",
  ].join("\r\n");
}

const NODE_AGENT = `"use strict";
const fs = require("node:fs");
const record = process.argv[2];
const seen = {
  pid: process.pid,
  argv: process.argv,
  cwd: process.cwd(),
  exec_path: process.execPath,
  bun: process.versions.bun ?? null,
  tty: process.stdout.isTTY === true,
};
fs.writeFileSync(record + ".tmp", JSON.stringify(seen));
fs.renameSync(record + ".tmp", record);
`;

export interface Launcher {
  registries: { name: string; url: string }[];
  nonce: string;
  canaries: string[];
  bin: string;
}

export function buildLauncherFixtures(
  root: string,
  home: string,
  program: string,
  execution: string,
  manifest: string,
): Launcher {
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
    native("pluxy/launch-relay", "1.0.0", { operations: [relay], imports: [launchImport] }),
    program,
  ]);
  packages.push([
    {
      id: "pluxy/launch-page",
      version: "1.0.0",
      tier: "web",
      page: true,
      app: { version: 0, tier: "web", host_versions: [0], imports: [launchImport] },
    },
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
  const bin = join(root, "bin");
  const override = join(root, "override");
  mkdirSync(bin);
  mkdirSync(override);
  for (const to of [
    join(bin, "x-terminal-emulator"),
    join(bin, `pluxy-agent${EXE}`),
    join(override, "agent"),
  ]) {
    copyFileSync(program, to);
    chmodSync(to, 0o755);
  }
  if (process.platform === "win32") {
    writeFileSync(join(bin, "pluxy-node-agent.cmd"), npmShim("pluxy-node-agent.js"));
    writeFileSync(join(bin, "pluxy-node-agent.js"), NODE_AGENT);
    writeFileSync(join(bin, "pluxy-batch.cmd"), '@echo off\r\nnode "%~dp0\\pluxy-node-agent.js" %*\r\n');
    writeFileSync(join(bin, "pluxy-not-a-program.exe"), "not a program\r\n");
  }
  if (process.platform !== "linux") mkdirSync(join(root, "work"));
  const keys = { key: `pluxy-launcher-key-${randomBytes(16).toString("hex")}` };
  writeFileSync(join(root, "keys.json"), JSON.stringify(keys));
  const nonce = writeTrustProfile(home, [curatedFile], publicKey);
  return { registries: [{ name: "curated", url: curatedFile }], nonce, canaries: [keys.key], bin };
}
