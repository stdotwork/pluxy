import { spawnSync } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

/** On macOS Homebrew's OpenSSL 3 when there is one (the system's own is LibreSSL). */
function openssl(): string {
  if (process.platform === "darwin")
    for (const p of ["/opt/homebrew/opt/openssl@3/bin/openssl", "/usr/local/opt/openssl@3/bin/openssl"])
      if (existsSync(p)) return p;
  return "openssl";
}

export function certificates(dir: string): { ca: string; cert: string; key: string } {
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  const bin = openssl();
  const ssl = (args: string[]) => {
    const r = spawnSync(bin, args, { cwd: dir, stdio: ["ignore", "ignore", "pipe"], encoding: "utf8" });
    if (r.error) throw new Error(`openssl ${args[0]} could not run in ${dir}: ${r.error.message}`);
    if (r.status !== 0) throw new Error(`openssl ${args[0]}: exit ${r.status}: ${r.stderr}`);
  };
  const ec = ["-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes"];
  ssl([
    "req",
    "-x509",
    ...ec,
    "-keyout",
    "ca.key",
    "-out",
    "ca.pem",
    "-days",
    "1",
    "-subj",
    "/CN=pluxy native test feed CA",
    "-addext",
    "basicConstraints=critical,CA:TRUE",
    "-addext",
    "keyUsage=critical,keyCertSign",
  ]);
  ssl(["req", ...ec, "-keyout", "server.key", "-out", "server.csr", "-subj", "/CN=127.0.0.1"]);
  writeFileSync(
    join(dir, "server.ext"),
    "subjectAltName=IP:127.0.0.1\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\n",
  );
  ssl([
    "x509",
    "-req",
    "-in",
    "server.csr",
    "-CA",
    "ca.pem",
    "-CAkey",
    "ca.key",
    "-CAcreateserial",
    "-out",
    "server.pem",
    "-days",
    "1",
    "-extfile",
    "server.ext",
  ]);
  return { ca: join(dir, "ca.pem"), cert: join(dir, "server.pem"), key: join(dir, "server.key") };
}

export interface Feed {
  url: string;
  other: string;
  base: string;
  ca: string;
  requests: Map<string, number>;
  stop(): void;
}

export function startFeed(dir: string): Feed {
  mkdirSync(dir, { recursive: true, mode: 0o700 });
  const { ca, cert, key } = certificates(dir);
  const fixture = readFileSync(join(import.meta.dir, "release-feed.json"), "utf8");
  const requests = new Map<string, number>();
  let base = "";
  const server = Bun.serve({
    hostname: "127.0.0.1",
    port: 0,
    tls: { cert: readFileSync(cert, "utf8"), key: readFileSync(key, "utf8") },
    fetch(req): Response {
      const path = new URL(req.url).pathname;
      requests.set(path, (requests.get(path) ?? 0) + 1);
      if (req.method === "GET" && path === "/feed.json") {
        return new Response(fixture.replaceAll("{BASE}", base), {
          headers: { "content-type": "application/json" },
        });
      }
      return new Response("not here", { status: 404 });
    },
  });
  base = `https://127.0.0.1:${server.port}`;
  return {
    url: `${base}/feed.json`,
    other: `${base}/other.json`,
    base,
    ca,
    requests,
    stop: () => server.stop(true),
  };
}

export function standInBrowser(root: string, dirs: { config: string; data: string }): string {
  const log = join(root, "browser.log");
  const script = join(root, "browser.sh");
  writeFileSync(script, `#!/bin/sh\nprintf '%s\\n' "$1" >> ${JSON.stringify(log)}\n`);
  chmodSync(script, 0o700);
  const apps = join(dirs.data, "applications");
  mkdirSync(apps, { recursive: true });
  writeFileSync(
    join(apps, "pluxy-test-browser.desktop"),
    `[Desktop Entry]\nType=Application\nName=pluxy test browser\nExec=${script} %u\nMimeType=x-scheme-handler/https;\nNoDisplay=true\n`,
  );
  writeFileSync(
    join(dirs.config, "mimeapps.list"),
    "[Default Applications]\nx-scheme-handler/https=pluxy-test-browser.desktop\n",
  );
  return log;
}
