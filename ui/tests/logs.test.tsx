import { afterEach, beforeEach, expect, jest, test } from "bun:test";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { FailedRequestsPage } from "../kit/pages/failedRequests";
import { LogsPage } from "../kit/pages/logs";
import { bodiesOf, failedRequest, fileSize, logParts } from "../kit/pages/logs.helpers";
import { drawnFrom, LINES_DRAWN } from "../kit/pages/logWindow";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];
beforeEach(() => {
  Object.defineProperty(globalThis, "location", { configurable: true, writable: true, value: { hash: "" } });
});
afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
  Reflect.deleteProperty(globalThis, "location");
  if (jest.isFakeTimers()) {
    jest.clearAllTimers();
    jest.useRealTimers();
  }
});

const TRACE = "20261125220609-f1787f10d870f9e7";
const FAILED = `error-v1-chat-completions-2026-11-25T220609-${TRACE}.log`;
const MODIFIED = Date.UTC(2026, 10, 25, 22, 6, 9) / 1000;
const OFF: Reply<unknown> = {
  status: 409,
  error: {
    code: "logging_off",
    message: "logging to file is off: turn on logs.to_file (pluxy settings set logs.to_file=true)",
  },
};

const pad = (n: number) => String(n).padStart(2, "0");
function line(n: number, level: "info" | "warn" | "error" = "info", text = "something happened") {
  const d = new Date();
  const day = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return `[${day} 12:${pad(Math.floor(n / 60) % 60)}:${pad(n % 60)}.000] [${level.padEnd(5)}] ${text} ${n}`;
}
const logs = (lines: string[], latest = lines.length): Reply<unknown> => ({
  status: 200,
  body: { lines, "line-count": lines.length, "latest-timestamp": latest },
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(
  answer: (call: Call) => Reply<unknown> | Promise<Reply<unknown>> | undefined = () => undefined,
  privacy = false,
) {
  const calls: Call[] = [];
  const saved: { name: string; text: string }[] = [];
  const host = {
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      const call = { method, path, body };
      calls.push(call);
      const own = await answer(call);
      if (own) return own;
      if (method === "GET" && path.startsWith("/logs")) return logs([]);
      if (method === "GET" && path === "/request-error-logs") return { status: 200, body: { files: [] } };
      if (method === "GET" && path === "/accounts") return { status: 200, body: { accounts: [] } };
      return { status: 404, error: { code: "not_found", message: "no such call" } };
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    saveFile: async (name: string, text: string) => {
      saved.push({ name, text });
      return `/downloads/${name}`;
    },
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {},
    extensionsChanged: () => {},
  } as unknown as Kit;
  const mount = async (page: "log" | "failed" = "log") => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(privacy)}>
          {page === "log" ? <LogsPage /> : <FailedRequestsPage />}
        </PrivacyContext.Provider>
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return { calls, saved, mount };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const withPart = (root: FakeNode, part: string) =>
  descend(root).filter((n) => attribute(n, "data-part") === part);
const box = (root: FakeNode) => {
  const found = withPart(root, "log")[0];
  if (!found) throw new Error("no log box");
  return found;
};
const buttonIn = (root: FakeNode, label: string) => {
  const found = all(root, "button").find((b) => b.textContent === label);
  if (!found) throw new Error(`no button ${label} in ${root.textContent.slice(0, 300)}`);
  return found;
};
const hasButton = (root: FakeNode, label: string) => all(root, "button").some((b) => b.textContent === label);
const control = (root: FakeNode, label: string, tag: "input") => {
  const named = all(root, tag).find((n) => attribute(n, "aria-label") === label);
  const field = all(root, "label").find((l) => l.textContent.startsWith(label) && all(l, tag).length > 0);
  const found = named ?? (field && all(field, tag)[0]);
  if (!found) throw new Error(`no ${tag} labelled ${label}`);
  return found;
};
const press = async (node: FakeNode) => {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
};
const type = async (input: FakeNode, value: string) => {
  input.value = value;
  await act(async () => {
    input.dispatchEvent(new Event("input"));
  });
};
const radioGroup = (root: FakeNode, name: string) => {
  const found = all(root, "fieldset").find((f) => all(f, "legend")[0]?.textContent === name);
  if (!found) throw new Error(`no group ${name}`);
  return found;
};
const radios = (root: FakeNode, name: string) =>
  all(radioGroup(root, name), "label").map((l) => ({
    label: l.textContent,
    input: all(l, "input")[0] as FakeNode,
  }));
const chosen = (root: FakeNode, name: string) => radios(root, name).find((r) => r.input.checked)?.label;
const pick = async (root: FakeNode, name: string, label: string) => {
  const radio = radios(root, name).find((r) => r.label === label);
  if (!radio) throw new Error(`no choice ${label}`);
  radio.input.checked = true;
  await act(async () => {
    radio.input.dispatchEvent(new Event("change"));
  });
  await settle();
};
const submit = async (form: FakeNode) => {
  await act(async () => {
    form.dispatchEvent(new Event("submit"));
  });
  await settle();
};
const notices = (root: FakeNode) => withPartless(root, "notice");
const withPartless = (root: FakeNode, cls: string) =>
  descend(root)
    .filter((n) => attribute(n, "class")?.split(" ").includes(cls))
    .map((n) => n.textContent);
const links = (root: FakeNode, text: string) => all(root, "a").filter((a) => a.textContent === text);
const calledWith = (calls: Call[], method: string, start: string) =>
  calls.filter((c) => c.method === method && c.path.startsWith(start));
const advance = async (ms: number) => {
  await act(async () => {
    jest.advanceTimersByTime(ms);
  });
  await settle();
};
const tabs = (root: FakeNode) =>
  all(root, "button")
    .filter((b) => attribute(b, "role") === "tab")
    .map((b) => b.textContent);

test("the log page shows pluxy's log with no tabs of its own, and following and wrapping are on", async () => {
  const w = world((c) => (c.path.startsWith("/logs") ? logs([line(1)]) : undefined));
  const m = await w.mount();
  expect(tabs(m.root)).toEqual([]);
  const follow = control(m.root, "Follow new lines", "input");
  const wrap = control(m.root, "Wrap lines", "input");
  expect(follow.checked).toBe(true);
  expect(wrap.checked).toBe(true);
  const log = box(m.root);
  expect(attribute(log, "data-wrap")).toBe("");
  expect(attribute(log, "aria-label")).toBe("pluxy's log");
  expect(attribute(log, "tabIndex")).toBe("0");
  const time = descend(log).find((n) => n.localName === "time");
  expect(time?.textContent).toMatch(/^\d\d:\d\d:\d\d\.\d+$/);
  expect(attribute(time as FakeNode, "title")).toMatch(/^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d+$/);
});

test("Show offers all lines, warnings and errors, and picks one level", async () => {
  const w = world((c) =>
    c.path.startsWith("/logs")
      ? logs([
          line(1, "info", "fine"),
          line(2, "warn", "careful"),
          line(3, "error", "broken"),
          "a line with no stamp",
        ])
      : undefined,
  );
  const m = await w.mount();
  expect(radios(m.root, "Show").map((r) => r.label)).toEqual(["All", "Warnings", "Errors"]);
  expect(chosen(m.root, "Show")).toBe("All");
  expect(withPart(m.root, "log-line")).toHaveLength(4);
  await pick(m.root, "Show", "Errors");
  expect(chosen(m.root, "Show")).toBe("Errors");
  expect(withPart(m.root, "log-line").map((n) => n.textContent)).toHaveLength(1);
  expect(box(m.root).textContent).toContain("broken");
  expect(box(m.root).textContent).not.toContain("careful");
  expect(box(m.root).textContent).not.toContain("no stamp");
  await pick(m.root, "Show", "Warnings");
  expect(box(m.root).textContent).toContain("careful");
  expect(box(m.root).textContent).not.toContain("broken");
  expect(box(m.root).textContent).not.toContain("no stamp");
  await type(control(m.root, "Find in log", "input"), "nothing like this");
  expect(box(m.root).textContent).toContain("No lines match.");
  const empty = withPart(box(m.root), "empty")[0] as FakeNode;
  expect(attribute(empty, "data-variant")).toBe("filter");
  await press(buttonIn(empty, "Clear filters"));
  expect(withPart(m.root, "log-line")).toHaveLength(4);
  expect(chosen(m.root, "Show")).toBe("All");
  expect(control(m.root, "Find in log", "input").value).toBe("");
});

test("a line reads as time, a level word for warnings and errors only, and the message", async () => {
  const w = world((c) =>
    c.path.startsWith("/logs")
      ? logs([line(1, "info", "fine"), line(2, "warn", "careful"), line(3, "error", "broken")])
      : undefined,
  );
  const m = await w.mount();
  const rows = withPart(m.root, "log-line");
  expect(rows.map((r) => attribute(r, "data-level"))).toEqual(["info", "warn", "error"]);
  const chips = rows.map((r) =>
    descend(r)
      .filter((n) => attribute(n, "class") === "log-chip")
      .map((n) => n.textContent),
  );
  expect(chips).toEqual([[], ["Warn"], ["Error"]]);
  const messages = rows.map((r) => descend(r).find((n) => attribute(n, "class") === "log-msg")?.textContent);
  expect(messages).toEqual(["fine 1", "careful 2", "broken 3"]);
  for (const row of rows) {
    expect(row.textContent).not.toContain("[");
    expect(row.textContent).not.toContain("]");
  }
  expect(m.text()).toContain("3 lines");
  expect(m.text()).toContain("1 warning");
  expect(m.text()).toContain("1 error");
});

test("a line from another day shows its date as well as its time", async () => {
  const old = "[2026-01-02 03:04:05.678] [warn ] from the past";
  const w = world((c) => (c.path.startsWith("/logs") ? logs([old, line(1)]) : undefined));
  const m = await w.mount();
  const times = descend(box(m.root)).filter((n) => n.localName === "time");
  expect(attribute(times[0] as FakeNode, "dateTime")).toBe("2026-01-02T03:04:05.678");
  expect(attribute(times[0] as FakeNode, "title")).toBe("2026-01-02 03:04:05.678");
  expect(times[0]?.textContent).toMatch(/2.*03:04:05\.678$/);
  expect(times[0]?.textContent).not.toBe("03:04:05.678");
  expect(times[1]?.textContent).toMatch(/^\d\d:\d\d:\d\d\.\d+$/);
});

test("the parts of a log line", () => {
  expect(logParts("[2026-11-27 12:00:01.000] [warn ] account cooling down")).toEqual({
    kind: "stamped",
    day: "2026-11-27",
    clock: "12:00:01.000",
    level: "warn",
    message: "account cooling down",
  });
  expect(logParts("[2026-11-27 12:00:01] [debug] something")).toEqual({
    kind: "stamped",
    day: "2026-11-27",
    clock: "12:00:01",
    message: "[debug] something",
  });
  expect(logParts("  at main.go:12")).toEqual({ kind: "plain", text: "  at main.go:12" });
});

test("while the log is read, a skeleton stands in, named as loading", async () => {
  let release: (reply: Reply<unknown>) => void = () => {};
  const held = new Promise<Reply<unknown>>((resolve) => {
    release = resolve;
  });
  const w = world((c) => (c.path.startsWith("/logs") ? held : undefined));
  const m = await w.mount();
  const status = descend(m.root).find((n) => attribute(n, "role") === "status");
  expect(attribute(status as FakeNode, "aria-label")).toBe("Loading pluxy's log…");
  expect(attribute(status as FakeNode, "aria-busy")).toBe("true");
  expect(withPart(m.root, "skeleton").length).toBeGreaterThan(0);
  expect(withPart(m.root, "log")).toHaveLength(0);
  release(logs([line(1)]));
  await settle();
  expect(withPart(m.root, "skeleton")).toHaveLength(0);
  expect(withPart(m.root, "log-line")).toHaveLength(1);
});

test("a run of failed reads leaves one notice, and a read that works removes it", async () => {
  jest.useFakeTimers();
  let reads = 0;
  const w = world((c) => {
    if (!c.path.startsWith("/logs")) return undefined;
    reads++;
    if (reads === 1) return logs([line(1)], 100);
    if (reads <= 4) return { status: 500, error: { code: "internal", message: `boom ${reads}` } };
    return logs([line(2)], 200);
  });
  const m = await w.mount();
  expect(notices(m.root)).toEqual([]);
  for (const n of [2, 3, 4]) {
    await advance(2000);
    expect(notices(m.root)).toEqual([`Could not read new lines: boom ${n}. Trying again every 2 seconds.`]);
  }
  await advance(2000);
  expect(notices(m.root)).toEqual([]);
  expect(withPart(m.root, "log-line")).toHaveLength(2);
  expect(w.calls.filter((c) => c.path.startsWith("/logs")).map((c) => c.path)).toEqual([
    "/logs",
    "/logs?after=100",
    "/logs?after=100",
    "/logs?after=100",
    "/logs?after=100",
  ]);
});

test("turning following off stops the reading", async () => {
  jest.useFakeTimers();
  const w = world((c) => (c.path.startsWith("/logs") ? logs([line(1)]) : undefined));
  const m = await w.mount();
  const follow = control(m.root, "Follow new lines", "input");
  follow.checked = false;
  await act(async () => {
    follow.dispatchEvent(new Event("change"));
  });
  const before = calledWith(w.calls, "GET", "/logs").length;
  await advance(6000);
  expect(calledWith(w.calls, "GET", "/logs")).toHaveLength(before);
});

test("a log that is not written to a file says so, and one press turns that on", async () => {
  let off = true;
  const w = world((c) => {
    if (c.method === "PATCH" && c.path === "/settings") {
      off = false;
      return { status: 200, body: {} };
    }
    if (c.path.startsWith("/logs")) return off ? OFF : logs([]);
    return undefined;
  });
  const m = await w.mount();
  expect(m.text()).toContain("pluxy is not writing its log to a file");
  expect(m.text()).toContain("Turn it on to read the log here. It starts with the next thing pluxy logs.");
  expect(hasButton(m.root, "Download")).toBe(false);
  await press(buttonIn(m.root, "Turn on file logging"));
  const patches = calledWith(w.calls, "PATCH", "/settings");
  expect(patches).toHaveLength(1);
  expect(patches[0]?.body).toEqual({ logs: { to_file: true } });
  expect(m.text()).toContain("Nothing logged yet.");
  expect(m.text()).not.toContain("not writing its log");
});

test("turning file logging on shows why it failed under the button, and can be pressed again", async () => {
  let patches = 0;
  const w = world((c) => {
    if (c.method === "PATCH") {
      patches++;
      return { status: 400, error: { code: "bad_request", message: "the settings file is locked" } };
    }
    if (c.path.startsWith("/logs")) return OFF;
    return undefined;
  });
  const m = await w.mount();
  await press(buttonIn(m.root, "Turn on file logging"));
  expect(notices(m.root)).toEqual(["Could not turn on file logging: the settings file is locked"]);
  await press(buttonIn(m.root, "Turn on file logging"));
  expect(patches).toBe(2);
});

test("with Log every request on, Request logs says why its list is empty and how to open a log", async () => {
  const words = "Log every request is on. These logs are available by trace ID only.";
  const settings = (requestLog: boolean): Reply<unknown> => ({
    status: 200,
    body: { logs: { request_log: requestLog } },
  });
  const on = world((c) => (c.path === "/settings" ? settings(true) : undefined));
  const a = await on.mount("failed");
  expect(a.text()).toContain(words);
  expect(a.text()).not.toContain("No logs to list.");
  expect(links(a.root, "See all requests").map((l) => attribute(l, "href"))).toEqual(["#/requests"]);
  expect(a.text()).toContain("Request logs stay on the computer that handled the request.");
  const empty = withPart(a.root, "empty")[0] as FakeNode;
  expect(links(empty, "Logging settings").map((l) => attribute(l, "href"))).toEqual([
    "#/settings/logging?show=logs.request_log",
  ]);
  await a.unmount();
  unmounts.pop();
  restoreDom();
  const off = world((c) => (c.path === "/settings" ? settings(false) : undefined));
  const b = await off.mount("failed");
  expect(b.text()).toContain("No logs to list.");
  expect(b.text()).toContain("Request logs stay on the computer that handled the request.");
  expect(b.text()).toContain("A request pluxy turned away itself has only a line in pluxy's log.");
  expect(b.text()).not.toContain(words);
});

test("the logging settings links open Logging, and a missing request log's opens it at Log every request", async () => {
  const off = world((c) => (c.path.startsWith("/logs") ? OFF : undefined));
  const a = await off.mount();
  expect(links(a.root, "Logging settings").map((l) => attribute(l, "href"))).toEqual(["#/settings/logging"]);
  await a.unmount();
  unmounts.pop();
  restoreDom();
  (globalThis as { location: { hash: string } }).location.hash = `#/failed-requests/${TRACE}`;
  const missing = world((c) =>
    c.path.startsWith("/request-log-by-id")
      ? { status: 404, error: { code: "not_found", message: "no request log has this trace ID" } }
      : undefined,
  );
  const b = await missing.mount("failed");
  expect(links(b.root, "Logging settings").map((l) => attribute(l, "href"))).toEqual([
    "#/settings/logging?show=logs.request_log",
  ]);
});

test("more than 10,000 lines show the cap notice, and 10,000 do not", async () => {
  const many = (n: number) => Array.from({ length: n }, (_, i) => line(i));
  const at = world((c) => (c.path.startsWith("/logs") ? logs(many(10000)) : undefined));
  const a = await at.mount();
  expect(a.text()).not.toContain("Showing the latest 10,000 lines.");
  await a.unmount();
  unmounts.pop();
  restoreDom();
  const over = world((c) => (c.path.startsWith("/logs") ? logs(many(10001)) : undefined));
  const b = await over.mount();
  expect(notices(b.root)).toEqual([
    "Showing the latest 10,000 lines. Older lines are left out of Find and Download.",
  ]);
  expect(b.text()).toContain("10,000 lines");
});

test("only the latest lines are drawn, while the count, Find and Download cover them all", async () => {
  const many = Array.from({ length: 1000 }, (_, i) => line(i));
  const at = world((c) => (c.path.startsWith("/logs") ? logs(many) : undefined));
  const m = await at.mount();
  const drawn = () => withPart(m.root, "log-line").map((l) => l.textContent);
  expect(drawn()).toHaveLength(LINES_DRAWN);
  expect(drawn().at(-1)).toContain("something happened 999");
  expect(m.text()).toContain("1,000 lines");
  await press(buttonIn(m.root, "Download"));
  expect(at.saved[0]?.text).toBe(many.join("\n"));
  await type(control(m.root, "Find in log", "input"), "happened 7");
  expect(drawn()[0]).toMatch(/something happened 7$/);
});

test("the first line drawn stays put as lines arrive, and lines a filter leaves above it are drawn", () => {
  const ids = Array.from({ length: 1000 }, (_, i) => 50 + i);
  expect(drawnFrom(ids, undefined)).toBe(800);
  expect(drawnFrom(ids, 450)).toBe(400);
  expect(drawnFrom([...ids, 1050, 1051], 450)).toBe(400);
  expect(drawnFrom(ids.slice(100), 450)).toBe(300);
  expect(drawnFrom(ids, 10)).toBe(0);
  expect(drawnFrom([60, 70, 900], 450)).toBe(0);
  expect(drawnFrom([], 450)).toBe(0);
});

test("with names hidden the screen is masked and a download keeps the real text", async () => {
  const real = [line(1, "info", "signed in alice@example.com"), line(2, "info", "second line")];
  const w = world((c) => (c.path.startsWith("/logs") ? logs(real) : undefined), true);
  const m = await w.mount();
  expect(m.text()).not.toContain("alice@example.com");
  expect(m.text()).toContain("Names are hidden on screen only. A download has the log as pluxy wrote it.");
  await press(buttonIn(m.root, "Download"));
  expect(w.saved).toEqual([{ name: "pluxy-log.txt", text: real.join("\n") }]);
  await m.unmount();
  unmounts.pop();
  restoreDom();
  const open = world((c) => (c.path.startsWith("/logs") ? logs(real) : undefined));
  const n = await open.mount();
  expect(n.text()).toContain("alice@example.com");
  expect(n.text()).not.toContain("Names are hidden on screen only.");
});

test("a download is what is shown: the lines that match Find", async () => {
  const w = world((c) =>
    c.path.startsWith("/logs") ? logs([line(1, "info", "alpha"), line(2, "info", "beta")]) : undefined,
  );
  const m = await w.mount();
  await type(control(m.root, "Find in log", "input"), "BETA");
  await press(buttonIn(m.root, "Download"));
  expect(w.saved).toHaveLength(1);
  expect(w.saved[0]?.text).toBe(line(2, "info", "beta"));
});

test("Clear log asks once, and afterwards the box is empty", async () => {
  const w = world((c) => {
    if (c.method === "DELETE") return { status: 200, body: { removed: 1 } };
    if (c.path.startsWith("/logs")) return logs([line(1)]);
    return undefined;
  });
  const m = await w.mount();
  await press(buttonIn(m.root, "Clear log"));
  expect(m.text()).toContain("Deletes pluxy's log. Request logs stay.");
  expect(calledWith(w.calls, "DELETE", "/logs")).toHaveLength(0);
  await press(buttonIn(m.root, "Cancel"));
  expect(calledWith(w.calls, "DELETE", "/logs")).toHaveLength(0);
  await press(buttonIn(m.root, "Clear log"));
  await press(buttonIn(m.root, "Yes, clear"));
  expect(calledWith(w.calls, "DELETE", "/logs")).toHaveLength(1);
  expect(box(m.root).textContent).toContain("Nothing logged yet.");
  const empty = withPart(box(m.root), "empty");
  expect(empty).toHaveLength(1);
  expect(attribute(empty[0] as FakeNode, "data-variant")).toBeUndefined();
});

test("a log that cannot be cleared says why", async () => {
  const w = world((c) => {
    if (c.method === "DELETE")
      return { status: 500, error: { code: "internal", message: "disk is read-only" } };
    if (c.path.startsWith("/logs")) return logs([line(1)]);
    return undefined;
  });
  const m = await w.mount();
  await press(buttonIn(m.root, "Clear log"));
  await press(buttonIn(m.root, "Yes, clear"));
  expect(notices(m.root)).toEqual(["Could not clear the log: disk is read-only"]);
  expect(withPart(m.root, "log-line")).toHaveLength(1);
});

test("a log that cannot be read at first says why, and Try again reads it", async () => {
  let reads = 0;
  const w = world((c) => {
    if (!c.path.startsWith("/logs")) return undefined;
    return ++reads === 1
      ? { status: 500, error: { code: "internal", message: "no log today" } }
      : logs([line(1)]);
  });
  const m = await w.mount();
  expect(notices(m.root)).toEqual(["Could not read pluxy's log: no log today"]);
  await press(buttonIn(m.root, "Try again"));
  expect(notices(m.root)).toEqual([]);
  expect(withPart(m.root, "log-line")).toHaveLength(1);
});

test("a 400 that says logging to file is off is an ordinary read failure, not the turn-on pane", async () => {
  const w = world((c) =>
    c.path.startsWith("/logs")
      ? { status: 400, error: { code: "invalid_request", message: "logging to file is off" } }
      : undefined,
  );
  const m = await w.mount();
  expect(notices(m.root)).toEqual(["Could not read pluxy's log: logging to file is off"]);
  expect(hasButton(m.root, "Turn on file logging")).toBe(false);
});

const failedList = {
  status: 200,
  body: { files: [{ name: FAILED, size: 2048, modified: MODIFIED }] },
} as const;

test("a failed request shows the request its file name gives, its time and its trace", async () => {
  const w = world((c) => (c.path === "/request-error-logs" ? failedList : undefined));
  const m = await w.mount("failed");
  const row = withPart(m.root, "item")[0] as FakeNode;
  const cells = all(row, "th")
    .concat(all(row, "td"))
    .map((c) => c.textContent);
  expect(cells).toEqual(["v1-chat-completions", expect.any(String), TRACE, "2 KB"]);
  const time = descend(row).find((n) => n.localName === "time");
  expect(attribute(time as FakeNode, "dateTime")).toBe(new Date(MODIFIED * 1000).toISOString());
  expect(row.textContent).not.toContain("error-");
  expect(row.textContent).not.toContain(".log");
  expect(
    attribute(descend(row).find((n) => attribute(n, "class") === "logs-trace") as FakeNode, "title"),
  ).toBe(TRACE);
});

test("the file name's parts, and a name that does not fit", () => {
  expect(failedRequest(FAILED)).toEqual({ request: "v1-chat-completions", trace: TRACE });
  expect(failedRequest("main.log")).toEqual({ request: "main.log" });
  expect(fileSize(812)).toBe("812 B");
  expect(fileSize(3500)).toBe("3.4 KB");
  expect(fileSize(5 * 1024 * 1024)).toBe("5 MB");
});

test("a failed request opens its log, which can be downloaded and its trace copied", async () => {
  const w = world((c) => {
    if (c.path === "/request-error-logs") return failedList;
    if (c.path === `/request-error-logs/${FAILED}?format=json`)
      return { status: 200, body: { name: FAILED, size: 30, content: "=== REQUEST INFO ===\nTrace ID: x" } };
    return undefined;
  });
  const m = await w.mount("failed");
  await press(buttonIn(m.root, "v1-chat-completions"));
  const detail = withPart(m.root, "detail")[0] as FakeNode;
  expect(attribute(detail, "aria-label")).toBe(`Details: ${TRACE}`);
  expect(attribute(detail, "tabIndex")).toBe("-1");
  const text = withPart(detail, "log")[0] as FakeNode;
  expect(text.textContent).toBe("=== REQUEST INFO ===\nTrace ID: x");
  expect(attribute(text, "tabIndex")).toBe("0");
  expect(attribute(text, "aria-label")).toBe(`Log of ${TRACE}`);
  expect(hasButton(detail, "Copy trace ID")).toBe(true);
  await press(buttonIn(detail, "Download"));
  expect(w.saved).toEqual([{ name: FAILED, text: "=== REQUEST INFO ===\nTrace ID: x" }]);
});

for (const outcome of ["success", "failure", "switch"]) {
  test(`a late request log cannot reopen or replace the current detail (${outcome})`, async () => {
    const pending = Promise.withResolvers<Reply<unknown>>();
    const w = world((c) => {
      if (c.path === "/request-error-logs") return failedList;
      if (c.path === `/request-error-logs/${FAILED}?format=json`) return pending.promise;
      if (c.path.startsWith("/request-log-by-id/"))
        return { status: 200, body: { name: "second.log", size: 6, content: "second" } };
      return undefined;
    });
    const m = await w.mount("failed");
    await press(buttonIn(m.root, "v1-chat-completions"));
    expect(withPart(m.root, "detail")).toHaveLength(1);
    if (outcome === "switch") {
      await type(control(m.root, "Trace ID", "input"), "20261125220610-0123456789abcdef");
      const form = all(m.root, "form")[0];
      if (!form) throw new Error("missing trace form");
      await submit(form);
      expect(box(m.root).textContent).toBe("second");
    } else {
      const close = all(m.root, "button").find((b) => attribute(b, "aria-label") === "Close details");
      if (!close) throw new Error("missing Close details");
      await press(close);
      expect(withPart(m.root, "detail")).toHaveLength(0);
    }
    pending.resolve(
      outcome === "failure"
        ? { status: 500, error: { code: "internal", message: "disk error" } }
        : { status: 200, body: { name: FAILED, size: 5, content: "first" } },
    );
    await settle();
    if (outcome === "switch") expect(box(m.root).textContent).toBe("second");
    else expect(withPart(m.root, "detail")).toHaveLength(0);
  });
}

const FULL_LOG = [
  "=== REQUEST INFO ===",
  "URL: /v1/chat/completions",
  "Trace ID: x",
  "",
  "=== HEADERS ===",
  "Authorization: Bearer [redacted]",
  "",
  "=== REQUEST BODY ===",
  '{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}',
  "",
  "=== UPSTREAM REQUEST ===",
  "URL: https://example.test/v1",
  "",
  "=== RESPONSE ===",
  "Status: 404",
  "Content-Type: application/json",
  "",
  '{"error":{"message":"no such model"}}',
  "",
].join("\n");

test("the bodies of a request log are cut out as they are written, without their headers", () => {
  expect(bodiesOf(FULL_LOG)).toEqual({
    request: '{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}',
    response: '{"error":{"message":"no such model"}}',
  });
  expect(bodiesOf("=== REQUEST INFO ===\nTrace ID: x")).toEqual({});
  expect(bodiesOf("=== REQUEST BODY ===\n\n\n=== RESPONSE ===\nStatus: 200\n\n")).toEqual({});
});

test("a request log's request and response bodies each have a Copy button that copies what is shown", async () => {
  const written: string[] = [];
  const clipboard = Object.getOwnPropertyDescriptor(globalThis.navigator, "clipboard");
  Object.defineProperty(globalThis.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text: string) => void written.push(text) },
  });
  try {
    const w = world((c) => {
      if (c.path === "/request-error-logs") return failedList;
      if (c.path === `/request-error-logs/${FAILED}?format=json`)
        return { status: 200, body: { name: FAILED, size: 300, content: FULL_LOG } };
      return undefined;
    });
    const m = await w.mount("failed");
    await press(buttonIn(m.root, "v1-chat-completions"));
    const detail = withPart(m.root, "detail")[0] as FakeNode;
    await press(buttonIn(detail, "Copy request body"));
    await press(buttonIn(detail, "Copy response body"));
    expect(written).toEqual([
      '{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}',
      '{"error":{"message":"no such model"}}',
    ]);
  } finally {
    if (clipboard) Object.defineProperty(globalThis.navigator, "clipboard", clipboard);
    else Reflect.deleteProperty(globalThis.navigator, "clipboard");
  }
});

test("a log with no bodies has no body Copy buttons", async () => {
  const w = world((c) => {
    if (c.path === "/request-error-logs") return failedList;
    if (c.path === `/request-error-logs/${FAILED}?format=json`)
      return { status: 200, body: { name: FAILED, size: 30, content: "=== REQUEST INFO ===\nTrace ID: x" } };
    return undefined;
  });
  const m = await w.mount("failed");
  await press(buttonIn(m.root, "v1-chat-completions"));
  const detail = withPart(m.root, "detail")[0] as FakeNode;
  expect(hasButton(detail, "Copy request body")).toBe(false);
  expect(hasButton(detail, "Copy response body")).toBe(false);
});

test("the list says when no request failed, and when it could not be read", async () => {
  const none = world();
  const a = await none.mount("failed");
  expect(a.text()).toContain("No logs to list.");
  const empty = withPart(a.root, "empty")[0] as FakeNode;
  expect(links(empty, "See failed requests").map((l) => attribute(l, "href"))).toEqual([
    "#/requests?failed=1",
  ]);
  await a.unmount();
  unmounts.pop();
  restoreDom();
  let reads = 0;
  const failing = world((c) => {
    if (c.path !== "/request-error-logs") return undefined;
    return ++reads === 1 ? { status: 500, error: { code: "internal", message: "folder gone" } } : failedList;
  });
  const b = await failing.mount("failed");
  expect(b.text()).toContain("Could not read the request logs");
  expect(b.text()).not.toContain("No logs to list.");
  await press(buttonIn(b.root, "Try again"));
  expect(b.text()).toContain("v1-chat-completions");
});

test("a malformed trace is refused before any call", async () => {
  const w = world();
  const m = await w.mount("failed");
  const field = control(m.root, "Trace ID", "input");
  await type(field, "not-a-trace");
  const form = descend(m.root).find((n) => n.localName === "form") as FakeNode;
  await submit(form);
  expect(notices(m.root)).toEqual(["That is not a trace ID. It looks like 20261125220609-f1787f10d870f9e7."]);
  expect(calledWith(w.calls, "GET", "/request-log-by-id")).toHaveLength(0);
  await m.unmount();
  unmounts.pop();
  restoreDom();
  (globalThis as { location: { hash: string } }).location.hash = "#/failed-requests/%E0%A4%A";
  const n = await w.mount("failed");
  expect(notices(n.root)).toEqual(["That is not a trace ID. It looks like 20261125220609-f1787f10d870f9e7."]);
  expect(calledWith(w.calls, "GET", "/request-log-by-id")).toHaveLength(0);
});

test("the Request logs address with a trace ID opens that trace, and the old #/logs address does not", async () => {
  const log = (hash: string) => {
    (globalThis as { location: { hash: string } }).location.hash = hash;
    const w = world((c) =>
      c.path.startsWith("/request-log-by-id/")
        ? { status: 200, body: { name: FAILED, size: 9, content: "the log" } }
        : undefined,
    );
    return w;
  };
  const current = log(`#/failed-requests/${TRACE}`);
  const m = await current.mount("failed");
  expect(calledWith(current.calls, "GET", "/request-log-by-id")).toHaveLength(1);
  expect(control(m.root, "Trace ID", "input").value).toBe(TRACE);
  await m.unmount();
  unmounts.pop();
  restoreDom();
  const old = log(`#/logs/${TRACE}`);
  const n = await old.mount("failed");
  expect(calledWith(old.calls, "GET", "/request-log-by-id")).toHaveLength(0);
  expect(n.text()).not.toContain("the log");
});

test("a trace opens its log, from the address or from the field", async () => {
  const w = world((c) =>
    c.path.startsWith("/request-log-by-id/")
      ? { status: 200, body: { name: FAILED, size: 9, content: "the log" } }
      : undefined,
  );
  (globalThis as { location: { hash: string } }).location.hash = `#/failed-requests/${TRACE}`;
  const m = await w.mount("failed");
  expect(calledWith(w.calls, "GET", "/request-log-by-id")).toHaveLength(1);
  expect(calledWith(w.calls, "GET", "/request-log-by-id")[0]?.path).toBe(
    `/request-log-by-id/${TRACE}?format=json`,
  );
  expect(control(m.root, "Trace ID", "input").value).toBe(TRACE);
  expect(box(m.root).textContent).toBe("the log");
  const other = "20261125220610-0123456789abcdef";
  const field = control(m.root, "Trace ID", "input");
  await type(field, other);
  await submit(descend(m.root).find((n) => n.localName === "form") as FakeNode);
  expect(calledWith(w.calls, "GET", "/request-log-by-id").map((c) => c.path)).toEqual([
    `/request-log-by-id/${TRACE}?format=json`,
    `/request-log-by-id/${other}?format=json`,
  ]);
});

test("a trace that has no log, and one that is too big, say so", async () => {
  (globalThis as { location: { hash: string } }).location.hash = `#/failed-requests/${TRACE}`;
  const missing = world((c) =>
    c.path.startsWith("/request-log-by-id/")
      ? { status: 404, error: { code: "not_found", message: "no request log has this trace ID" } }
      : undefined,
  );
  const a = await missing.mount("failed");
  const detail = withPart(a.root, "detail")[0] as FakeNode;
  expect(notices(detail).join(" ")).toContain("No log found on this computer.");
  expect(notices(detail).join(" ")).toContain("Log every request");
  expect(links(detail, "Find request").map((l) => attribute(l, "href"))).toEqual([
    `#/requests?trace=${TRACE}`,
  ]);
  expect(hasButton(detail, "Copy trace ID")).toBe(true);
  await a.unmount();
  unmounts.pop();
  restoreDom();
  const big = world((c) =>
    c.path.startsWith("/request-log-by-id/")
      ? { status: 413, error: { code: "too_large", message: "log is too large" } }
      : undefined,
  );
  const b = await big.mount("failed");
  expect(notices(b.root)).toEqual([
    "This log is over 2 MiB, too big to show or download here. It is in pluxy's logs folder on the computer pluxy runs on.",
  ]);
  expect(hasButton(b.root, "Download")).toBe(false);
});

test("a log that cannot be opened says why", async () => {
  (globalThis as { location: { hash: string } }).location.hash = `#/failed-requests/${TRACE}`;
  const w = world((c) =>
    c.path.startsWith("/request-log-by-id/")
      ? { status: 500, error: { code: "internal", message: "disk error" } }
      : undefined,
  );
  const m = await w.mount("failed");
  expect(notices(m.root)).toEqual(["Could not open this log: disk error"]);
});
