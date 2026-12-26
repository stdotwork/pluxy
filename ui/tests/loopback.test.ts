import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { isEveryHost, isLoopbackHost, programOrigin } from "../kit/loopback";

interface HostsTable {
  loopback: string[];
  other: string[];
}

const hosts: HostsTable = JSON.parse(
  readFileSync(
    join(import.meta.dir, "..", "..", "internal", "thismachine", "testdata", "hosts.json"),
    "utf8",
  ),
);

test("isLoopbackHost answers the shared table as given and as a URL hostname", () => {
  expect(hosts.loopback.length).toBeGreaterThan(0);
  expect(hosts.other.length).toBeGreaterThan(0);
  for (const h of hosts.loopback) {
    expect(isLoopbackHost(h), h).toBe(true);
    const fromUrl = new URL(`http://${h}:8317/`).hostname;
    expect(isLoopbackHost(fromUrl), `${h} -> ${fromUrl}`).toBe(true);
  }
  for (const h of hosts.other) {
    expect(isLoopbackHost(h), h).toBe(false);
    const fromUrl = new URL(`http://${h}:8317/`).hostname;
    expect(isLoopbackHost(fromUrl), `${h} -> ${fromUrl}`).toBe(false);
  }
});

test("isLoopbackHost handles unbracketed IPv6 and rejects invalid or partial hosts", () => {
  for (const h of ["::1", "0:0:0:0:0:0:0:1", "::ffff:127.0.0.1", "::ffff:7f00:1", "::ffff:127.9.9.9"]) {
    expect(isLoopbackHost(h), h).toBe(true);
  }
  for (const h of ["", "::", "::2", "::ffff:10.0.0.1", "127.1", "127.256.0.1", "127.00.0.1", "[::1"]) {
    expect(isLoopbackHost(h), h).toBe(false);
  }
});

test("the hosts that stand for every address are told apart from ones a program can call", () => {
  for (const h of ["", "0.0.0.0", "::", "[::]"]) expect(isEveryHost(h), h).toBe(true);
  for (const h of ["127.0.0.1", "::1", "[::1]", "192.168.1.20", "10.0.0.0", "localhost"])
    expect(isEveryHost(h), h).toBe(false);
});

test("a page opened at every address gives programs the loopback one, and any other origin as it is", () => {
  expect(programOrigin("http://0.0.0.0:8317")).toBe("http://127.0.0.1:8317");
  expect(programOrigin("http://[::]:8317")).toBe("http://[::1]:8317");
  expect(programOrigin("http://192.168.1.20:8317")).toBe("http://192.168.1.20:8317");
  expect(programOrigin("https://pluxy.example.com")).toBe("https://pluxy.example.com");
  expect(programOrigin(undefined)).toBeUndefined();
});
