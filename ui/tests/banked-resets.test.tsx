import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import { type Account, api, type QuotaReply, type QuotaReset, type UseResetReply } from "../kit/api";
import type { Host, Method, Reply } from "../kit/host";
import { BankedResets, newRequestId, resultOf } from "../kit/pages/bankedResets";
import { windowsOf } from "../kit/parts/hooks";
import { PrivacyContext, privacyMasks } from "../kit/privacy";
import { type Kit, KitContext } from "../kit/ui";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

afterEach(restoreDom);

const account: Account = {
  id: "codex-1",
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/codex",
  kind: "oauth",
};

const full: QuotaReset = {
  id: "credit-1",
  label: "Full reset",
  left: 2,
  expires_at: 1924992000,
  usable: true,
};
const cooling: QuotaReset = { id: "credit-2", usable: false, reason: "being used" };

interface Call {
  method: Method;
  path: string;
  body?: unknown;
}

async function open(
  replies: Reply<unknown>[],
  resets: QuotaReset[] = [full, cooling],
  who: Account = account,
) {
  const calls: Call[] = [];
  const reads: (QuotaReply | null)[] = [];
  const host = {
    call: async (method: Method, path: string, body?: unknown): Promise<Reply<unknown>> => {
      calls.push({ method, path, body });
      return replies.length > 1 ? (replies.shift() as Reply<unknown>) : (replies[0] as Reply<unknown>);
    },
  } as unknown as Host;
  const kit = { host, api: api(host), unauthorized: () => {} } as unknown as Kit;
  const page = await mountIn(
    <KitContext.Provider value={kit}>
      <PrivacyContext.Provider value={privacyMasks(false)}>
        <BankedResets account={who} name="Main" resets={resets} done={(q) => reads.push(q)} />
      </PrivacyContext.Provider>
    </KitContext.Provider>,
  );
  return { ...page, calls, reads };
}

async function click(node: FakeNode) {
  await act(async () => {
    node.dispatchEvent(new Event("click"));
  });
  await settle();
}

const reply = (more: Partial<UseResetReply>): Reply<UseResetReply> => ({
  status: 200,
  body: { outcome: "used", request_id: "r", quota: null, ...more },
});

const bodyOf = (c: Call | undefined) => c?.body as { reset: string; request_id: string };

test("the quota reading's resets become the Windows' resets, and an empty list becomes none", () => {
  const quota = { limits: [{ id: "five_hour", used_percent: 10 }], resets: [full] };
  expect(windowsOf({ status: 200, body: { fetched_at: "", quota } }, 1).resets).toEqual([full]);
  expect(
    windowsOf({ status: 200, body: { fetched_at: "", quota: { ...quota, resets: [] } } }, 1).resets,
  ).toBe(undefined);
  const old = { limits: [{ id: "reset_credits", remaining: 2 }] };
  expect(windowsOf({ status: 200, body: { fetched_at: "", quota: old } }, 1).limits).toHaveLength(1);
});

test("each reset shows its label, uses left above one, expiry and reason, and a reset that cannot be used has a disabled Use", async () => {
  const page = await open([reply({})]);
  const text = page.text();
  expect(text).toContain("Banked resets");
  expect(text).toContain("Full reset");
  expect(text).toContain("2 uses left");
  expect(text).toContain("Expires");
  expect(text).toContain("credit-2");
  expect(text).toContain("being used");
  const uses = all(page.root, "button").filter((b) => b.textContent === "Use");
  expect(uses.map((b) => b.disabled)).toEqual([false, true]);
  expect(page.calls).toEqual([]);
});

test("Use only opens the dialog: Cancel has focus and nothing is sent until Use reset", async () => {
  const page = await open([reply({})]);
  const use = all(page.root, "button").filter((b) => b.textContent === "Use")[0];
  if (!use) throw new Error("no Use");
  await click(use);
  expect(page.text()).toContain("Use this reset?");
  expect(page.text()).toContain("Full reset will reset limits on Main. It cannot be undone.");
  expect(page.document.activeElement).toBe(button(page.root, "Cancel"));
  expect(page.calls).toEqual([]);
  await click(button(page.root, "Cancel"));
  expect(page.text()).not.toContain("Use this reset?");
  expect(page.calls).toEqual([]);
});

test("Use reset sends the reset with a request id, shows the result and hands the new reading over", async () => {
  const quota: QuotaReply = { fetched_at: "2026-12-10T00:00:00Z", quota: { limits: [] } };
  const page = await open([reply({ message: "2 limits reset", quota })]);
  const use = all(page.root, "button").filter((b) => b.textContent === "Use")[0];
  if (!use) throw new Error("no Use");
  await click(use);
  await click(button(page.root, "Use reset"));
  expect(page.calls).toHaveLength(1);
  expect(page.calls[0]?.method).toBe("POST");
  expect(page.calls[0]?.path).toBe("/accounts/codex-1/resets/use");
  expect(bodyOf(page.calls[0]).reset).toBe("credit-1");
  expect(bodyOf(page.calls[0]).request_id).toMatch(/^[0-9a-f-]{36}$/);
  expect(page.text()).not.toContain("Use this reset?");
  expect(page.text()).toContain("The reset was used: 2 limits reset");
  expect(page.reads).toEqual([quota]);
});

test("after a 502 the dialog offers Try again, which sends the same request id", async () => {
  const page = await open([
    { status: 502, error: { code: "bad_gateway", message: "upstream timed out" } },
    reply({ outcome: "already_used" }),
  ]);
  const use = all(page.root, "button").filter((b) => b.textContent === "Use")[0];
  if (!use) throw new Error("no Use");
  await click(use);
  await click(button(page.root, "Use reset"));
  expect(page.text()).toContain("upstream timed out");
  expect(page.text()).toContain("Use this reset?");
  await click(button(page.root, "Try again"));
  expect(page.calls).toHaveLength(2);
  expect(bodyOf(page.calls[1]).request_id).toBe(bodyOf(page.calls[0]).request_id);
  expect(page.text()).toContain("The reset was used.");
  expect(page.reads).toEqual([null]);
});

test("a dialog opened again creates a new request id", async () => {
  const page = await open([reply({ outcome: "not_needed" })]);
  const ids: string[] = [];
  for (let i = 0; i < 2; i++) {
    const use = all(page.root, "button").filter((b) => b.textContent === "Use")[0];
    if (!use) throw new Error("no Use");
    await click(use);
    await click(button(page.root, "Use reset"));
    ids.push(bodyOf(page.calls[i]).request_id);
  }
  expect(new Set(ids).size).toBe(2);
  expect(page.text()).toContain("Nothing to reset right now; the reset was not used.");
});

test("each outcome has its message", () => {
  const of = (outcome: UseResetReply["outcome"], message?: string) =>
    resultOf({ outcome, message, request_id: "r", quota: null }).text;
  expect(of("used")).toBe("The reset was used.");
  expect(of("already_used", "1 limit reset")).toBe("The reset was used: 1 limit reset");
  expect(of("not_needed", "ignored")).toBe("Nothing to reset right now; the reset was not used.");
  expect(of("unavailable")).toBe("This reset can't be used now");
  expect(of("unavailable", "none left")).toBe("This reset can't be used now: none left");
});

test("a request id is made without crypto.randomUUID, which plain-HTTP pages lack", () => {
  const saved = crypto.randomUUID;
  Object.defineProperty(crypto, "randomUUID", { value: undefined, configurable: true });
  try {
    const a = newRequestId();
    expect(a).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(newRequestId()).not.toBe(a);
  } finally {
    Object.defineProperty(crypto, "randomUUID", { value: saved, configurable: true });
  }
});

test("an account your home lends has no Use: its resets are used on your home", async () => {
  const page = await open([reply({})], [full], { ...account, source: "home" });
  expect(page.text()).toContain("Use it on your home pluxy");
  const uses = all(page.root, "button").filter((b) => b.textContent === "Use");
  expect(uses.map((b) => b.disabled)).toEqual([true]);
});
