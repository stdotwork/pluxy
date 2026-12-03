import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { api } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { historyFileName, historyRecords, UsageHistory } from "../kit/pages/usageHistory";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const unmounts: (() => Promise<void>)[] = [];

afterEach(async () => {
  for (const unmount of unmounts.splice(0)) await unmount();
  restoreDom();
});

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

function world(answer: (call: Call) => Promise<Reply<unknown>> | Reply<unknown>) {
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
  const mount = async () => {
    const m = await mountIn(
      <KitContext.Provider value={kit}>
        <PrivacyContext.Provider value={privacyMasks(false)}>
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
  const w = world(() => ({ status: 200, body: { events } }));
  const m = await w.mount();
  await press(button(m.root, "Save history"));
  expect(w.calls).toEqual([{ method: "GET", path: "/usage/export?format=json", body: undefined }]);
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

test("a failing second batch stops and names record 501", async () => {
  let batch = 0;
  const w = world(() => {
    batch++;
    if (batch === 1) return { status: 200, body: { imported: 500, duplicates: 0, too_old: 0 } };
    return { status: 400, error: { code: "invalid_request", message: "missing timestamp" } };
  });
  const m = await w.mount();
  const lines = Array.from({ length: 1200 }, (_, i) => JSON.stringify({ model: `m-${i}` })).join("\n");
  await pickFile(m.root, new File([lines], "history.jsonl"));
  expect(w.calls).toHaveLength(2);
  expect(w.importedCalls()).toBe(0);
  expect(notices(m.root)).toEqual([
    {
      tone: "danger",
      text: "Stopped at record 501: missing timestamp. The records before it were added.",
    },
  ]);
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
