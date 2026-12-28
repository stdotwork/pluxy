import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Reply } from "../kit/host";
import { AlertsPage } from "../kit/pages/alerts";
import { all, restoreDom } from "./fakeDom";
import { attribute, buttonIn, flush, must, press, world } from "./setupWorld";

afterEach(restoreDom);

for (const action of ["Send test", "Save address", "Disconnect"]) {
  test(`the alert address waits for ${action} and can be retried after an error`, async () => {
    let pending = Promise.withResolvers<Reply<unknown>>();
    const initial = {
      revision: 1,
      connected: action === "Disconnect",
      failure: "",
      rules: { low: 0, back: false, login: false, outage: false, offline: [], spend: 0, requests: 0 },
    };
    const w = world({
      reply: ({ method, path }) => {
        if (path === "/alerts" && method === "GET") return { status: 200, body: initial };
        if (path === "/alerts" || path === "/alerts/test") return pending.promise;
      },
    });
    const m = await w.mount(<AlertsPage />);
    const field = must(all(m.root, "input").find((el) => attribute(el, "aria-label") === "Alert address"));
    const edit = async (url: string) => {
      field.value = url;
      await act(async () => {
        field.dispatchEvent(new Event("input"));
      });
      await flush();
    };
    const url = action === "Disconnect" ? "" : "https://notify.example/first";
    if (url) await edit(url);
    await press(buttonIn(m.root, action));
    expect(field.disabled).toBe(true);
    pending.resolve({ status: 500, error: { code: "failed", message: "Try later" } });
    await flush();
    expect(field.disabled).toBe(false);
    expect(field.value).toBe(url);
    expect(m.text()).toContain("Try later");
    pending = Promise.withResolvers<Reply<unknown>>();
    await press(buttonIn(m.root, action));
    const calls = action === "Send test" ? w.sent("POST", "/alerts/test") : w.sent("PUT", "/alerts");
    expect(calls.map((c) => c.body)).toEqual([
      expect.objectContaining({ url }),
      expect.objectContaining({ url }),
    ]);
    expect(field.disabled).toBe(true);
    pending.resolve({
      status: 200,
      body:
        action === "Send test"
          ? { sent: true }
          : { ...initial, revision: 2, connected: action === "Save address" },
    });
    await flush();
    expect(field.disabled).toBe(false);
    expect(field.value).toBe(action === "Send test" ? url : "");
    expect(m.text()).not.toContain("Try later");
    if (action === "Send test") expect(m.text()).toContain("The receiver accepted the test alert.");
    if (action === "Save address") expect(m.text()).toContain("Address saved.");
    if (action === "Disconnect") expect(buttonIn(m.root, "Save address").disabled).toBe(true);
    await edit("https://notify.example/second");
    expect(m.text()).not.toContain("The receiver accepted the test alert.");
    expect(m.text()).not.toContain("Address saved.");
    await m.unmount();
  });
}
