const frame = document.createElement("iframe");
let hello = false;
let loads = 0;
let port;
const queue = [];
let pumping = false;
let generation;

function send(type, data) {
  if (type === "call" && queue.filter((m) => m.type === "call").length >= 8) {
    if (typeof data?.id === "string")
      port?.postMessage({ v: 0, id: data.id, error: { code: "rate_limited", message: "too many calls" } });
    return;
  }
  queue.push({ generation, type, data: data ?? null });
  void pump();
}
async function pump() {
  if (pumping) return;
  pumping = true;
  while (queue.length) {
    const message = queue[0];
    try {
      const r = await fetch("/send", { method: "POST", body: JSON.stringify(message) });
      if (!r.ok) {
        const refusal = await r.json();
        if (message.type === "call") {
          const id = typeof refusal.id === "string" ? refusal.id : message.data?.id;
          if (typeof id === "string")
            port?.postMessage({
              ...refusal,
              v: 0,
              id,
              error: {
                code: r.status === 413 ? "too_large" : (refusal.error?.code ?? "bad_request"),
                message: refusal.error?.message ?? "native page transport refused the call",
              },
            });
        }
        if (message.type === "hello")
          frame.contentWindow?.postMessage(
            refusal.type === "refused"
              ? refusal
              : { pluxy: "host", type: "refused", reason: "native page transport refused the hello" },
            "*",
          );
      }
    } catch {
      if (message.type === "call" && typeof message.data?.id === "string")
        port?.postMessage({
          v: 0,
          id: message.data.id,
          error: { code: "unavailable", message: "page transport failed" },
        });
      if (message.type === "hello")
        frame.contentWindow?.postMessage(
          { pluxy: "host", type: "refused", reason: "page transport failed" },
          "*",
        );
    } finally {
      queue.shift();
    }
  }
  pumping = false;
}

Object.defineProperty(window, "__pluxyDeliver", {
  value: (m, documentGeneration) => {
    if (documentGeneration !== generation) return false;
    const win = frame.contentWindow;
    if (!win || typeof m !== "object" || m === null) return false;
    if (m.type === "welcome" && !port) {
      const ch = new MessageChannel();
      port = ch.port1;
      port.onmessage = (e) => send("call", e.data);
      // The page's origin is opaque, so the target is "*".
      win.postMessage(m.data, "*", [ch.port2]);
    } else if (m.type === "refused") {
      win.postMessage(m.data, "*");
    } else if (m.type === "message") {
      if (!port) return false;
      port.postMessage(m.data);
    }
    return true;
  },
});

window.addEventListener("message", (e) => {
  if (e.source !== frame.contentWindow || e.origin !== "null") return;
  if (hello || loads > 1) return;
  const d = e.data;
  if (typeof d !== "object" || d === null || d.pluxy !== "page" || d.type !== "hello") return;
  hello = true;
  send("hello", d);
});

frame.addEventListener("load", () => {
  loads++;
});

let r = await fetch("/frame");
for (let i = 0; r.status === 503 && i < 50; i++) {
  await new Promise((resolve) => setTimeout(resolve, 100));
  r = await fetch("/frame");
}
if (!r.ok) throw new Error(`the page's frame is unavailable (${r.status})`);
const { url, title, generation: documentGeneration } = await r.json();
generation = documentGeneration;
frame.title = title;
frame.sandbox = "allow-scripts";
frame.referrerPolicy = "no-referrer";
frame.allow = "";
frame.src = url;
document.body.append(frame);
