import { expect, test } from "bun:test";
import { PluxyPage } from "../extension-pages/pluxy-page.js";

test("a call that cannot be sent leaves no reply pending and the page can still call again", async () => {
  const { port1, port2 } = new MessageChannel();
  const page = new PluxyPage(port1, {}, false);
  port2.onmessage = ({ data }) => port2.postMessage({ v: data.v, id: data.id, result: "received" });
  try {
    await expect(page.call("config.set", { value: () => {} })).rejects.toMatchObject({
      name: "DataCloneError",
    });
    expect(await page.call("config.get")).toBe("received");
    expect(page._pending.size).toBe(0);
  } finally {
    port1.close();
    port2.close();
  }
});
