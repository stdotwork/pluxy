import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { markCurrentHost } from "../kit/host";
import {
  batchReason,
  exportPath,
  exportWindows,
  historyFileName,
  historyRecords,
  resetHistoryImport,
  UsageHistory,
} from "../kit/pages/usageHistory";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];

afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  resetHistoryImport();
  restoreDom();
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(answer: (call: Call) => Promise<Reply<unknown>> | Reply<unknown>, address?: string) {
  const calls: Call[] = [];
  const saved: { name: string; text: string }[] = [];
  let unauthorizedCalls = 0;
  let importedCalls = 0;
  const host = {
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      const call = { method, path, body };
      calls.push(call);
      return await answer(call);
    },
    signedIn: () => true,
    prefs: { get: () => null, set: () => {} },
    features: new Set(),
    saveFile: async (name: string, text: string) => {
      saved.push({ name, text });
      return `/downloads/${name}`;
    },
    address,
  } as unknown as Host;
  const kit = {
    host,
    api: api(host),
    themes: { resolved: { layout: { tabs: "top" } }, subscribe: () => () => {} },
    unauthorized: () => {
      unauthorizedCalls++;
    },
    extensionsChanged: () => {},
  } as unknown as Kit;
  const mount = async (privacy = false) => {
    const release = markCurrentHost(host);
    unmounts.push(async () => release());
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(privacy)}>
          <UsageHistory
            onImported={() => {
              importedCalls++;
            }}
          />
        </PrivacyContext.Provider>
      </KitContext.Provider>,
    );
    unmounts.push(m.unmount);
    return m;
  };
  return {
    host,
    calls,
    saved,
    mount,
    unauthorizedCalls: () => unauthorizedCalls,
    importedCalls: () => importedCalls,
  };
}

const attribute = (node: FakeNode, name: string) => node.attributes.find((a) => a.name === name)?.value;
const descend = (node: FakeNode): FakeNode[] => [node, ...node.childNodes.flatMap(descend)];
const noticeNodes = (root: FakeNode) =>
  descend(root).filter((n) => attribute(n, "class")?.split(" ").includes("notice"));
const notices = (root: FakeNode) =>
  noticeNodes(root).map((n) => ({ tone: attribute(n, "data-tone"), text: n.textContent }));

async function press(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}

async function pickFile(root: FakeNode, file: File) {
  const input = all(root, "input").find((n) => attribute(n, "type") === "file");
  if (!input) throw new Error("no file input");
  input.value = `C:\\fakepath\\${file.name}`;
  Object.defineProperty(input, "files", { configurable: true, value: [file] });
  await act(async () => {
    input.dispatchEvent(new Event("change"));
  });
  await settle();
  return input;
}

test("historyRecords parses JSON lines, events objects, and blank lines, and rejects bad shapes", () => {
  expect(historyRecords('{"model":"a"}\n{"model":"b"}\n')).toEqual({
    records: [{ model: "a" }, { model: "b" }],
  });
  expect(historyRecords('{"events":[{"model":"a"},{"model":"b"}]}')).toEqual({
    records: [{ model: "a" }, { model: "b" }],
  });
  expect(historyRecords('\n  \n{"model":"a"}\r\n\r\n{"model":"b"}\n  \n')).toEqual({
    records: [{ model: "a" }, { model: "b" }],
  });
  expect(historyRecords("  \n\n  ")).toEqual({ error: "not_history" });
  expect(historyRecords('{"model":"a"}\n42\n')).toEqual({ error: "not_history" });
  expect(historyRecords('{"model":"a"}\n[]\n')).toEqual({ error: "not_history" });
  expect(historyRecords('{"model":"a"}\nnull\n')).toEqual({ error: "not_history" });
  expect(historyRecords('{"events":[1,2]}')).toEqual({ error: "not_history" });
  expect(historyRecords('{"events":"nope"}')).toEqual({ error: "not_history" });
  expect(historyRecords("not json at all")).toEqual({ error: "not_history" });
  expect(historyRecords('[{"model":"a"}]')).toEqual({ error: "not_history" });
  expect(historyRecords('{\n  "model": "a"\n}')).toEqual({ error: "not_history" });
});

test("save writes JSON lines with the local date file name and shows the saved notice", async () => {
  const events = [
    { timestamp: "2026-11-05T01:00:00Z", model: "claude" },
    { timestamp: "2026-11-05T02:00:00Z", model: "gpt" },
  ];
  const w = world((call) =>
    call.path === "/usage" ? { status: 200, body: {} } : { status: 200, body: { events } },
  );
  const m = await w.mount();
  await press(button(m.root, "Save history"));
  expect(w.calls).toEqual([
    { method: "GET", path: "/usage", body: undefined },
    { method: "GET", path: "/usage/export?format=json", body: undefined },
  ]);
  const expectedName = historyFileName();
  expect(expectedName).toMatch(/^pluxy-history-\d{4}-\d{2}-\d{2}\.jsonl$/);
  expect(historyFileName(new Date(2026, 10, 5))).toBe("pluxy-history-2026-11-05.jsonl");
  expect(w.saved).toEqual([
    {
      name: expectedName,
      text: `${JSON.stringify(events[0])}\n${JSON.stringify(events[1])}\n`,
    },
  ]);
  expect(notices(m.root)).toEqual([{ tone: "ok", text: `Saved to /downloads/${expectedName}` }]);
});

test("history clears prior save feedback while writing, on failure and on cancellation", async () => {
  const w = world((call) =>
    call.path === "/usage" ? { status: 200, body: {} } : { status: 200, body: { events: [{ model: "m" }] } },
  );
  const m = await w.mount(true);
  const save = () => press(button(m.root, "Save history"));
  const write = w.host.saveFile;
  await save();
  const success = notices(m.root);
  expect(success[0]?.text).toContain("Saved to /downloads/");
  expect(success[1]?.text).toContain("Names are hidden on screen only.");
  const pending = Promise.withResolvers<string>();
  w.host.saveFile = () => pending.promise;
  await save();
  expect(notices(m.root)).toEqual([]);
  expect(button(m.root, "Save history").disabled).toBe(true);
  pending.reject("disk full");
  await settle();
  expect(notices(m.root)).toEqual([{ tone: "danger", text: "Not saved: disk full" }]);
  w.host.saveFile = () => Promise.reject(new DOMException("Stopped", "AbortError"));
  await save();
  expect(notices(m.root)).toEqual([{ tone: "muted", text: "Save cancelled." }]);
  w.host.saveFile = write;
  await save();
  expect(notices(m.root)).toEqual(success);
});

test("exportWindows covers every UTC day from the oldest record with open ends and no overlap", () => {
  const now = Date.parse("2026-12-03T05:00:00Z");
  expect(exportWindows(Date.parse("2026-12-01T22:30:00Z"), now)).toEqual([
    { until: "2026-12-02T00:00:00.000Z" },
    { since: "2026-12-02T00:00:00.000Z", until: "2026-12-03T00:00:00.000Z" },
    { since: "2026-12-03T00:00:00.000Z", until: undefined },
  ]);
  expect(exportWindows(Date.parse("2026-12-03T01:00:00Z"), now)).toEqual([{ until: undefined }]);
  expect(exportPath({})).toBe("/usage/export?format=json");
  expect(exportPath({ since: "2026-12-02T00:00:00.000Z", until: "2026-12-03T00:00:00.000Z" })).toBe(
    "/usage/export?format=json&since=2026-12-02T00%3A00%3A00.000Z&until=2026-12-03T00%3A00%3A00.000Z",
  );
});

test("save reads one day at a time and joins the days in order", async () => {
  const oldest = new Date(Date.now() - 2 * 86_400_000).toISOString();
  let day = 0;
  const w = world((call) => {
    if (call.path === "/usage") return { status: 200, body: { oldest } };
    day++;
    return { status: 200, body: { events: [{ model: `day-${day}` }] } };
  });
  const m = await w.mount();
  await press(button(m.root, "Save history"));
  const exports = w.calls.filter((c) => c.path.startsWith("/usage/export"));
  expect(exports.length).toBeGreaterThanOrEqual(3);
  expect(exports[0]?.path).not.toContain("since=");
  expect(exports[exports.length - 1]?.path).not.toContain("until=");
  expect(w.saved[0]?.text).toBe(
    `${exports.map((_, i) => JSON.stringify({ model: `day-${i + 1}` })).join("\n")}\n`,
  );
});

test("save shows a muted notice and writes nothing when history is empty", async () => {
  const w = world(() => ({ status: 200, body: { events: [] } }));
  const m = await w.mount();
  await press(button(m.root, "Save history"));
  expect(w.saved).toEqual([]);
  expect(notices(m.root)).toEqual([{ tone: "muted", text: "There is no history to save yet." }]);
});

test("save handles 401 and read failures", async () => {
  const unauth = world(() => ({ status: 401 }));
  const a = await unauth.mount();
  await press(button(a.root, "Save history"));
  expect(unauth.unauthorizedCalls()).toBe(1);
  expect(unauth.saved).toEqual([]);

  await a.unmount();
  unmounts.pop();
  restoreDom();

  const failing = world(() => ({
    status: 500,
    error: { code: "internal", message: "disk unreadable" },
  }));
  const b = await failing.mount();
  await press(button(b.root, "Save history"));
  expect(notices(b.root)).toEqual([{ tone: "danger", text: "Could not read the history: disk unreadable" }]);
});

test("import batches 1,200 records as 500/500/200, sums the counts, and calls onImported", async () => {
  const batchSizes: number[] = [];
  const replies = [
    { imported: 490, duplicates: 8, too_old: 2 },
    { imported: 499, duplicates: 1, too_old: 0 },
    { imported: 200, duplicates: 0, too_old: 0 },
  ];
  const w = world((call) => {
    if (call.method !== "POST" || call.path !== "/usage/import") {
      return { status: 404, error: { code: "not_found", message: "unexpected" } };
    }
    const body = call.body as { events: unknown[] };
    batchSizes.push(body.events.length);
    const next = replies[batchSizes.length - 1];
    return { status: 200, body: next };
  });
  const m = await w.mount();
  const lines = Array.from({ length: 1200 }, (_, i) =>
    JSON.stringify({ timestamp: "2026-11-05T01:00:00Z", model: `m-${i}` }),
  ).join("\n");
  const input = await pickFile(m.root, new File([lines], "history.jsonl", { type: "application/x-ndjson" }));
  expect(batchSizes).toEqual([500, 500, 200]);
  expect(input.value).toBe("");
  expect(w.importedCalls()).toBe(1);
  expect(notices(m.root)).toEqual([
    {
      tone: "ok",
      text: "Added 1189 requests. 9 were already here. 2 were older than pluxy keeps. They count in Usage. Requests lists only the requests served on this computer.",
    },
  ]);
});

test("import uses singular forms and omits zero duplicate or too-old counts", async () => {
  const w = world(() => ({ status: 200, body: { imported: 1, duplicates: 0, too_old: 1 } }));
  const m = await w.mount();
  const file = new File(['{"events":[{"model":"a"},{"model":"b"}]}'], "history.json", {
    type: "application/json",
  });
  await pickFile(m.root, file);
  expect(w.importedCalls()).toBe(1);
  expect(notices(m.root)).toEqual([
    {
      tone: "ok",
      text: "Added 1 request. 1 was older than pluxy keeps. They count in Usage. Requests lists only the requests served on this computer.",
    },
  ]);
});

test("import shows progress while sending batches", async () => {
  let resolveBatch: ((reply: Reply<unknown>) => void) | undefined;
  const w = world(
    () =>
      new Promise<Reply<unknown>>((resolve) => {
        resolveBatch = resolve;
      }),
  );
  const m = await w.mount();
  const lines = Array.from({ length: 600 }, (_, i) => JSON.stringify({ model: `m-${i}` })).join("\n");
  const input = all(m.root, "input").find((n) => attribute(n, "type") === "file");
  if (!input) throw new Error("no file input");
  Object.defineProperty(input, "files", {
    configurable: true,
    value: [new File([lines], "history.jsonl")],
  });
  await act(async () => {
    input.dispatchEvent(new Event("change"));
    for (let i = 0; i < 10; i++) await Promise.resolve();
  });
  expect(m.text()).toContain("Adding 0 of 600…");
  await act(async () => {
    resolveBatch?.({ status: 200, body: { imported: 500, duplicates: 0, too_old: 0 } });
    for (let i = 0; i < 10; i++) await Promise.resolve();
  });
  expect(m.text()).toContain("Adding 500 of 600…");
  await act(async () => {
    resolveBatch?.({ status: 200, body: { imported: 100, duplicates: 0, too_old: 0 } });
  });
  await settle();
  expect(m.text()).not.toContain("Adding ");
  expect(w.importedCalls()).toBe(1);
});

test("a failing second batch names its records and the file's record number, and keeps the totals so far", async () => {
  let batch = 0;
  const w = world(() => {
    batch++;
    if (batch === 1) return { status: 200, body: { imported: 120, duplicates: 380, too_old: 0 } };
    return {
      status: 400,
      error: { code: "invalid_request", message: "not a usage record: record 200 has no timestamp" },
    };
  });
  const m = await w.mount();
  const lines = Array.from({ length: 1200 }, (_, i) => JSON.stringify({ model: `m-${i}` })).join("\n");
  await pickFile(m.root, new File([lines], "history.jsonl"));
  expect(w.calls).toHaveLength(2);
  expect(w.importedCalls()).toBe(1);
  expect(notices(m.root)).toEqual([
    {
      tone: "danger",
      text: "Stopped at records 501 to 1000: not a usage record: record 700 has no timestamp. Nothing from record 501 on was added; fix that record and add the file again. Added 120 requests. 380 were already here.",
    },
  ]);
  expect(batchReason("record 3 has no model and no endpoint", 1000)).toBe(
    "record 1003 has no model and no endpoint",
  );
  expect(batchReason("too large", 500)).toBe("too large");
});

async function startImport(root: FakeNode, lines: string) {
  const input = all(root, "input").find((n) => attribute(n, "type") === "file");
  if (!input) throw new Error("no file input");
  Object.defineProperty(input, "files", { configurable: true, value: [new File([lines], "history.jsonl")] });
  await act(async () => {
    input.dispatchEvent(new Event("change"));
    for (let i = 0; i < 10; i++) await Promise.resolve();
  });
}

const flush = async () => {
  for (let j = 0; j < 10; j++) await Promise.resolve();
};

const pendingWorld = (address?: string) => {
  const pending: ((reply: Reply<unknown>) => void)[] = [];
  const w = world(
    () =>
      new Promise<Reply<unknown>>((resolve) => {
        pending.push(resolve);
      }),
    address,
  );
  return { w, pending };
};

const ok = (imported: number): Reply<unknown> => ({
  status: 200,
  body: { imported, duplicates: 0, too_old: 0 },
});

const fileOf = (count: number) =>
  Array.from({ length: count }, (_, i) => JSON.stringify({ model: `m-${i}` })).join("\n");

test("leaving Usage does not stop an import, and coming back shows how it ended", async () => {
  const { w, pending } = pendingWorld();
  const first = await w.mount();
  await startImport(first.root, fileOf(1200));
  await first.unmount();
  unmounts.pop();
  restoreDom();
  for (const count of [500, 500, 200]) {
    pending[pending.length - 1]?.(ok(count));
    await flush();
  }
  expect(w.calls).toHaveLength(3);
  const back = await w.mount();
  expect(notices(back.root)).toEqual([
    {
      tone: "ok",
      text: "Added 1200 requests. They count in Usage. Requests lists only the requests served on this computer.",
    },
  ]);
});

test("a new connection stops an import before its next batch and says why", async () => {
  const { w, pending } = pendingWorld("http://a");
  const m = await w.mount();
  await startImport(m.root, fileOf(1200));
  const other = world(() => ({ status: 200, body: {} }), "http://b");
  const restore = markCurrentHost(other.host);
  pending[0]?.(ok(500));
  await flush();
  restore();
  markCurrentHost(w.host);
  await settle();
  expect(w.calls).toHaveLength(1);
  expect(notices(m.root)).toEqual([
    {
      tone: "danger",
      text: "Stopped at record 501 because pluxy's connection changed while it was adding. Adding the file again skips the records already here. Added 500 requests.",
    },
  ]);
});

test("an import on one core shows nothing on another core's Usage", async () => {
  const { w } = pendingWorld("http://a");
  const first = await w.mount();
  await startImport(first.root, fileOf(1));
  expect(first.text()).toContain("Adding 0 of 1…");
  await first.unmount();
  unmounts.pop();
  restoreDom();
  const b = world(() => ({ status: 200, body: {} }), "http://b");
  const other = await b.mount();
  expect(other.text()).not.toContain("Adding");
  expect(button(other.root, "Add history from a file").disabled).toBe(false);
  expect(notices(other.root)).toEqual([]);
});

test("import handles invalid files, 409 memory-only, and 401", async () => {
  const invalid = world(() => ({ status: 200, body: { imported: 0, duplicates: 0, too_old: 0 } }));
  const a = await invalid.mount();
  await pickFile(a.root, new File(["not history"], "bad.txt"));
  expect(invalid.calls).toEqual([]);
  expect(notices(a.root)).toEqual([{ tone: "danger", text: "This file is not a pluxy history file." }]);

  await a.unmount();
  unmounts.pop();
  restoreDom();

  const memOnly = world(() => ({
    status: 409,
    error: { code: "unsupported", message: "usage is in memory only" },
  }));
  const b = await memOnly.mount();
  await pickFile(b.root, new File(['{"model":"a"}\n'], "history.jsonl"));
  expect(notices(b.root)).toEqual([
    {
      tone: "danger",
      text: "pluxy keeps usage in memory only, so it cannot add history. Turn on saving usage to disk in Settings.",
    },
  ]);

  await b.unmount();
  unmounts.pop();
  restoreDom();

  const unauth = world(() => ({ status: 401 }));
  const c = await unauth.mount();
  await pickFile(c.root, new File(['{"model":"a"}\n'], "history.jsonl"));
  expect(unauth.unauthorizedCalls()).toBe(1);
});

test("a batch whose outcome core did not confirm says some records may have been added", async () => {
  let batch = 0;
  const w = world(() => {
    batch++;
    if (batch === 1) return { status: 200, body: { imported: 500, duplicates: 0, too_old: 0 } };
    return { status: 500, error: { code: "internal", message: "disk full" } };
  });
  const m = await w.mount();
  const lines = Array.from({ length: 1200 }, (_, i) => JSON.stringify({ model: `m-${i}` })).join("\n");
  await pickFile(m.root, new File([lines], "history.jsonl"));
  expect(notices(m.root)).toEqual([
    {
      tone: "danger",
      text: "Stopped at records 501 to 1000: disk full. Some of these may have been added; adding the file again skips the ones already here. Added 500 requests.",
    },
  ]);
});

test("an import reply with no body says it could not be read", async () => {
  const w = world(() => ({ status: 200 }));
  const m = await w.mount();
  await pickFile(m.root, new File(['{"model":"a"}\n'], "history.jsonl"));
  expect(notices(m.root)).toEqual([
    {
      tone: "danger",
      text: "Stopped at records 1 to 1: pluxy's reply could not be read. Some of these may have been added; adding the file again skips the ones already here.",
    },
  ]);
});

test("coming back to Usage shows an import still running, then how it ended", async () => {
  const pending: ((reply: Reply<unknown>) => void)[] = [];
  const w = world(
    () =>
      new Promise<Reply<unknown>>((resolve) => {
        pending.push(resolve);
      }),
  );
  const first = await w.mount();
  const lines = Array.from({ length: 1200 }, (_, i) => JSON.stringify({ model: `m-${i}` })).join("\n");
  const input = all(first.root, "input").find((n) => attribute(n, "type") === "file");
  if (!input) throw new Error("no file input");
  Object.defineProperty(input, "files", { configurable: true, value: [new File([lines], "history.jsonl")] });
  await act(async () => {
    input.dispatchEvent(new Event("change"));
    for (let i = 0; i < 10; i++) await Promise.resolve();
  });
  await first.unmount();
  unmounts.pop();
  restoreDom();
  const back = await w.mount();
  expect(back.text()).toContain("Adding 0 of 1200…");
  expect(button(back.root, "Add history from a file").disabled).toBe(true);
  await act(async () => {
    pending[0]?.({ status: 200, body: { imported: 500, duplicates: 0, too_old: 0 } });
    for (let i = 0; i < 10; i++) await Promise.resolve();
  });
  await act(async () => {
    pending[1]?.({
      status: 400,
      error: { code: "invalid_request", message: "not a usage record: record 3 has no timestamp" },
    });
    for (let i = 0; i < 10; i++) await Promise.resolve();
  });
  await settle();
  expect(notices(back.root)).toEqual([
    {
      tone: "danger",
      text: "Stopped at records 501 to 1000: not a usage record: record 503 has no timestamp. Nothing from record 501 on was added; fix that record and add the file again. Added 500 requests.",
    },
  ]);
  expect(button(back.root, "Add history from a file").disabled).toBe(false);
  expect(w.importedCalls()).toBe(1);
});
