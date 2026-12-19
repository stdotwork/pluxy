import { describe, expect, test } from "bun:test";
import {
  type Gate,
  gateOf,
  type Installed,
  installBody,
  packagesApi,
  settle,
  uploadQuery,
} from "../kit/api/packages";
import type { Host, Method, Reply } from "../kit/host";
import { gate, pkg, SHA } from "./extensionsWorld";

const asked = (g: unknown, more: Partial<Reply<unknown>> = {}): Reply<unknown> => ({
  status: 409,
  error: { code: "unverified", message: "ask first" },
  details: { gate: g },
  ...more,
});

describe("gateOf", () => {
  test("is the gate in a 409 that says unverified", () => {
    const g = gate("jo/low-quota-ping");
    expect(gateOf(asked(g))).toEqual(g);
  });

  test("is nothing for any other status or code", () => {
    const g = gate("jo/low-quota-ping");
    expect(gateOf(asked(g, { status: 400 }))).toBeUndefined();
    expect(gateOf(asked(g, { status: 200 }))).toBeUndefined();
    expect(gateOf(asked(g, { error: { code: "conflict", message: "x" } }))).toBeUndefined();
    expect(gateOf(asked(g, { error: undefined }))).toBeUndefined();
  });

  test("is nothing when the details are not a gate: no details, no gate, no source or no tier", () => {
    expect(gateOf({ status: 409, error: { code: "unverified", message: "x" } })).toBeUndefined();
    expect(gateOf(asked(undefined, { details: "text" }))).toBeUndefined();
    expect(gateOf(asked(undefined, { details: null }))).toBeUndefined();
    expect(gateOf(asked(undefined))).toBeUndefined();
    expect(gateOf(asked({ tier: "unverified" }))).toBeUndefined();
    expect(gateOf(asked({ tier: "unverified", source: null }))).toBeUndefined();
    expect(gateOf(asked({ source: { kind: "file" } }))).toBeUndefined();
    expect(gateOf(asked({ tier: 3, source: { kind: "file" } }))).toBeUndefined();
  });
});

describe("settle", () => {
  test("an installed package is done, with whatever 2xx core answered", () => {
    const p = pkg("a/b");
    expect(settle({ status: 201, body: { package: p } })).toEqual({ kind: "done", package: p });
    expect(settle({ status: 200, body: { package: p } })).toEqual({ kind: "done", package: p });
    expect(settle({ status: 200, body: { package: p, notice: "Two add auto." } })).toEqual({
      kind: "done",
      package: p,
      notice: "Two add auto.",
    });
  });

  test("a gate is a gate, and anything else is a failure that keeps the whole reply", () => {
    const g = gate("a/b");
    expect(settle(asked(g) as never)).toEqual({ kind: "gate", gate: g });
    const refused: Reply<{ package: ReturnType<typeof pkg> }> = {
      status: 500,
      error: { code: "internal", message: "disk" },
    };
    expect(settle(refused)).toEqual({ kind: "failed", reply: refused });
    const empty: Reply<{ package: ReturnType<typeof pkg> }> = { status: 200 };
    expect(settle(empty)).toEqual({ kind: "failed", reply: empty });
  });
});

describe("installBody", () => {
  const source = { kind: "registry", id: "a/b", registry: "official" };

  test("is the source, turned on, and nothing else by default", () => {
    expect(installBody(source)).toEqual({ source, enable: true });
    expect(installBody(source, {})).toEqual({ source, enable: true });
  });

  test("adds a version, a trial and a replace only when asked", () => {
    expect(installBody(source, { version: "1.2.0", trial: true, replace: true })).toEqual({
      source,
      enable: true,
      version: "1.2.0",
      trial: true,
      replace: true,
    });
    expect(installBody(source, { trial: false, replace: false, version: "" })).toEqual({
      source,
      enable: true,
    });
  });

  test("consent allows unverified, and binds it to the checksum it was shown when it has one", () => {
    expect(installBody(source, { consent: { sha256: SHA } })).toEqual({
      source,
      enable: true,
      allow_unverified: true,
      expect_sha256: SHA,
    });
    const without = installBody(source, { consent: {} });
    expect(without).toEqual({ source, enable: true, allow_unverified: true });
    expect(without).not.toHaveProperty("expect_sha256");
  });
});

describe("uploadQuery", () => {
  test("is only enable by default", () => {
    expect(uploadQuery()).toBe("?enable=true");
  });

  test("carries each option by its name, in a fixed order, encoded", () => {
    expect(
      uploadQuery({ id: "acme/x y", version: "1.2.0", trial: true, replace: true, consent: { sha256: SHA } }),
    ).toBe(
      `?enable=true&id=acme%2Fx+y&version=1.2.0&trial=true&replace=true&allow_unverified=true&expect_sha256=${SHA}`,
    );
  });

  test("consent without a checksum allows unverified and binds to nothing", () => {
    expect(uploadQuery({ consent: {} })).toBe("?enable=true&allow_unverified=true");
    expect(uploadQuery({ trial: false, replace: false })).toBe("?enable=true");
  });
});

function fakeHost(
  answer: (method: Method, path: string, body?: unknown) => Reply<unknown>,
  upload?: Host["upload"],
) {
  const calls: { method: Method; path: string; body?: unknown }[] = [];
  const host: Host = {
    call: async <T>(method: Method, path: string, body?: unknown) => {
      calls.push({ method, path, body });
      return answer(method, path, body) as Reply<T>;
    },
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    upload,
  };
  return { host, calls, api: packagesApi(host) };
}

describe("packagesApi", () => {
  const made = pkg("a/b");

  test("installFrom posts the install body to /packages and settles the reply", async () => {
    const g = gate("a/b");
    const f = fakeHost((_m, _p, body) =>
      (body as { allow_unverified?: boolean }).allow_unverified
        ? { status: 201, body: { package: made } }
        : asked(g),
    );
    const source = { kind: "git", url: "https://example.invalid/b.git" };
    expect(await f.api.installFrom(source, { trial: true })).toEqual({
      kind: "gate",
      gate: g,
    } satisfies Installed);
    expect(await f.api.installFrom(source, { trial: true, consent: { sha256: SHA } })).toEqual({
      kind: "done",
      package: made,
    });
    expect(f.calls).toEqual([
      { method: "POST", path: "/packages", body: { source, enable: true, trial: true } },
      {
        method: "POST",
        path: "/packages",
        body: { source, enable: true, trial: true, allow_unverified: true, expect_sha256: SHA },
      },
    ]);
  });

  test("a host that cannot upload says so, and uploadPackage then fails without sending anything", async () => {
    const f = fakeHost(() => ({ status: 200 }));
    expect(f.api.canUpload()).toBe(false);
    expect(await f.api.uploadPackage(new Blob(["x"]))).toEqual({ kind: "failed", reply: { status: 0 } });
    expect(f.calls).toEqual([]);
  });

  test("uploadPackage sends the file to /packages/upload with the options in the query", async () => {
    const sent: { path: string; data: Blob }[] = [];
    const f = fakeHost(
      () => ({ status: 200 }),
      async <T>(path: string, data: Blob) => {
        sent.push({ path, data });
        return { status: 201, body: { package: made } } as Reply<T>;
      },
    );
    expect(f.api.canUpload()).toBe(true);
    const file = new Blob(["package bytes"]);
    expect(await f.api.uploadPackage(file, { trial: true, consent: { sha256: SHA } })).toEqual({
      kind: "done",
      package: made,
    });
    expect(sent).toEqual([
      {
        path: `/packages/upload?enable=true&trial=true&allow_unverified=true&expect_sha256=${SHA}`,
        data: file,
      },
    ]);
    expect(f.calls).toEqual([]);
  });

  test("a gate on an upload comes back as a gate", async () => {
    const g: Gate = gate("a/b");
    const f = fakeHost(
      () => ({ status: 200 }),
      async <T>() => asked(g) as Reply<T>,
    );
    expect(await f.api.uploadPackage(new Blob(["x"]))).toEqual({ kind: "gate", gate: g });
  });

  test("an update sends nothing without consent, and the checksum with it", async () => {
    const f = fakeHost(() => ({ status: 200, body: { package: made } }));
    await f.api.updatePackage("acme/sunset-themes");
    await f.api.updatePackage("acme/sunset-themes", { sha256: SHA });
    await f.api.updatePackage("acme/sunset-themes", {});
    expect(f.calls.map((c) => [c.method, c.path, c.body])).toEqual([
      ["POST", "/packages/acme/sunset-themes/update", undefined],
      ["POST", "/packages/acme/sunset-themes/update", { allow_unverified: true, expect_sha256: SHA }],
      ["POST", "/packages/acme/sunset-themes/update", { allow_unverified: true }],
    ]);
  });

  test("the other calls go to the extension's own path", async () => {
    const f = fakeHost(() => ({ status: 200, body: { package: made } }));
    await f.api.keepPackage("a/b");
    await f.api.rollbackPackage("a/b");
    await f.api.pinPackage("a/b");
    await f.api.unpinPackage("a/b");
    await f.api.setEnabled("a/b", true);
    await f.api.setEnabled("a/b", false);
    await f.api.removePackage("a/b");
    await f.api.checkUpdates();
    expect(f.calls.map((c) => `${c.method} ${c.path}`)).toEqual([
      "POST /packages/a/b/keep",
      "POST /packages/a/b/rollback",
      "POST /packages/a/b/pin",
      "POST /packages/a/b/unpin",
      "POST /packages/a/b/enable",
      "POST /packages/a/b/disable",
      "DELETE /packages/a/b",
      "POST /packages/updates/check",
    ]);
  });
});
