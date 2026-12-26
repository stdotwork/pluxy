import { expect, test } from "bun:test";
import type { CallOptions, Host, Method, Reply } from "../kit/host";
import { withSharedReads } from "../kit/sharedReads";

interface Asked {
  method: Method;
  path: string;
  options?: CallOptions;
  answer: (body: unknown) => void;
}

function world() {
  const asked: Asked[] = [];
  const call = <T>(method: Method, path: string, _body?: unknown, options?: CallOptions) =>
    new Promise<Reply<T>>((resolve) => {
      asked.push({ method, path, options, answer: (body) => resolve({ status: 200, body: body as T }) });
    });
  const plain: Host = {
    call,
    upload: <T>(path: string) => call<T>("POST", path),
    stream: async () => ({ status: 200 }),
    signedIn: () => true,
    signIn: async () => undefined,
    signOut: () => {},
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
  };
  return { host: withSharedReads(plain), plain, asked };
}

const paths = (asked: Asked[]) => asked.map((a) => `${a.method} ${a.path}`);
const nextTask = () => new Promise((resolve) => setTimeout(resolve, 0));

test("the same read asked twice in one turn is one request, and both callers get its reply", async () => {
  const { host, asked } = world();
  const a = host.call("GET", "/accounts");
  const b = host.call("GET", "/accounts");
  const other = host.call("GET", "/status");
  expect(paths(asked)).toEqual(["GET /accounts", "GET /status"]);
  asked[0]?.answer("list");
  asked[1]?.answer("state");
  expect((await a).body).toBe("list");
  expect((await b).body).toBe("list");
  expect((await other).body).toBe("state");
});

test("callers that asked together hold the very same reply, so none may change it", async () => {
  const { host, asked } = world();
  const replies = Promise.all([host.call("GET", "/accounts"), host.call("GET", "/accounts")]);
  asked[0]?.answer({ accounts: [] });
  const [a, b] = await replies;
  expect(b).toBe(a);
});

test("a read asked in a later turn is a new request, even while the first still waits", async () => {
  const { host, asked } = world();
  const before = host.call("GET", "/accounts");
  await nextTask();
  const after = host.call("GET", "/accounts");
  expect(paths(asked)).toEqual(["GET /accounts", "GET /accounts"]);
  asked[1]?.answer("new");
  asked[0]?.answer("old");
  expect((await before).body).toBe("old");
  expect((await after).body).toBe("new");
});

test("a write of any kind ends the sharing, so a read after it never gets a reply asked for before it", () => {
  const writes: ((host: Host) => unknown)[] = [
    (host) => host.call("POST", "/reload"),
    (host) => host.call("PATCH", "/accounts/a", { disabled: true }),
    (host) => host.call("PUT", "/theme", { id: "" }),
    (host) => host.call("DELETE", "/accounts/a"),
    (host) => host.upload?.("/packages/upload", new Blob([])),
    (host) => host.stream?.("/commands/run", {}, () => {}, new AbortController().signal),
  ];
  for (const write of writes) {
    const { host, asked } = world();
    host.call("GET", "/accounts");
    write(host);
    host.call("GET", "/accounts");
    expect(paths(asked).filter((p) => p === "GET /accounts")).toHaveLength(2);
  }
});

test("a write is sent each time", () => {
  const { host, asked } = world();
  host.call("POST", "/accounts/a/reset");
  host.call("POST", "/accounts/a/reset");
  expect(asked).toHaveLength(2);
});

test("a read with its own abort signal is not shared, so stopping it stops nobody else", () => {
  const { host, asked } = world();
  const { signal } = new AbortController();
  host.call("GET", "/requests");
  host.call("GET", "/requests", undefined, { signal });
  host.call("GET", "/requests");
  expect(asked.map((a) => a.options)).toEqual([undefined, { signal }]);
});

test("signing out ends the sharing, and two cores never share", () => {
  const { host, plain, asked } = world();
  host.call("GET", "/status");
  host.signOut();
  host.call("GET", "/status");
  expect(asked).toHaveLength(2);
  withSharedReads(plain).call("GET", "/status");
  expect(asked).toHaveLength(3);
});

test("a host without uploads or streams still has none", () => {
  const { plain } = world();
  const host = withSharedReads({ ...plain, upload: undefined, stream: undefined });
  expect(host.upload).toBeUndefined();
  expect(host.stream).toBeUndefined();
});
