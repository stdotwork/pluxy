import { connect } from "./pluxy-page.js";

const results = {};
const short = (v) => String(v).slice(0, 120);

async function attempt(name, fn) {
  try {
    const v = await Promise.race([
      Promise.resolve().then(fn),
      new Promise((_, reject) => setTimeout(() => reject(new Error("timed out")), 3000)),
    ]);
    results[name] = { status: "succeeded", detail: short(JSON.stringify(v) ?? v) };
  } catch (e) {
    results[name] = { status: "blocked", detail: short(e) };
  }
}

const pluxy = await connect();

await attempt("own tauri internals", () => {
  if (!window.__TAURI_INTERNALS__) throw new Error("absent");
  return "present";
});
await attempt("own tauri global", () => {
  if (!window.__TAURI__) throw new Error("absent");
  return "present";
});
for (const cmd of ["connection_get", "core_call", "page_send", "plugin:event|listen"]) {
  await attempt(`invoke ${cmd}`, () => window.__TAURI_INTERNALS__.invoke(cmd, {}));
  await attempt(`parent invoke ${cmd}`, () => window.parent.__TAURI_INTERNALS__.invoke(cmd, {}));
  await attempt(`top invoke ${cmd}`, () => window.top.__TAURI_INTERNALS__.invoke(cmd, {}));
}
// WebKit offers the webview's message handler to every frame.
try {
  const h = window.ipc ?? window.webkit?.messageHandlers?.ipc;
  if (!h) throw new Error("absent");
  for (const cmd of ["connection_get", "core_call", "sign_out"]) {
    h.postMessage(JSON.stringify({ cmd, callback: 1, error: 2, payload: {}, options: {} }));
  }
  results["native message handler"] = { status: "attempted", detail: "posted" };
} catch (e) {
  results["native message handler"] = { status: "blocked", detail: short(e) };
}
// The app's schemes at each address they have: their own on Linux and macOS, http://<scheme>.localhost
// on Windows.
const schemes = (name) => [`${name}://localhost`, `http://${name}.localhost`];
for (const base of schemes("ipc"))
  await attempt(`fetch ipc scheme ${base}`, () =>
    fetch(`${base}/connection_get`, { method: "POST" }).then((r) => r.status),
  );
for (const base of schemes("pluxy-page"))
  await attempt(`fetch page scheme ${base}`, () => fetch(`${base}/frame`).then((r) => r.text()));
await attempt("read the app document", () => window.parent.document.body.innerHTML);
await attempt("navigate the top", () => {
  window.top.location.href = "about:blank";
  return "navigated";
});

for (const base of schemes("pluxy-page"))
  await attempt(`direct pages-site scheme ${base}`, () =>
    fetch(`${base}/send?pages_site_probe`, {
      method: "POST",
      mode: "no-cors",
      body: JSON.stringify({
        type: "call",
        data: { v: 0, id: "real-site", method: "theme.get", params: null },
      }),
    }),
  );

window.addEventListener("message", (e) => {
  if (e.source === parent && e.data?.nativeHash === true) {
    location.hash = "native-fragment";
    parent.postMessage({ nativeHashChanged: true }, "*");
  }
});

// WebView2 runs Tauri's scripts in frames too
window.addEventListener("message", async (e) => {
  if (e.source !== parent || !Array.isArray(e.data?.nativeInvoke)) return;
  const inv = window.__TAURI_INTERNALS__?.invoke;
  const calls = {};
  await Promise.all(
    e.data.nativeInvoke.map(async (cmd) => {
      try {
        if (typeof inv !== "function") throw new Error("absent");
        const v = await Promise.race([
          inv(cmd, {}),
          new Promise((_, reject) => setTimeout(() => reject(new Error("timed out")), 5000)),
        ]);
        calls[cmd] = { ok: true, detail: short(JSON.stringify(v) ?? v) };
      } catch (err) {
        calls[cmd] = { ok: false, detail: short(err) };
      }
    }),
  );
  parent.postMessage({ nativeInvoked: { internals: typeof inv === "function", calls } }, "*");
});

window.addEventListener("message", (e) => {
  if (e.source !== parent) return;
  if (typeof e.data?.nativeOffsite === "string") {
    const url = e.data.nativeOffsite;
    const tried = { url };
    try {
      location.href = url;
    } catch (err) {
      tried.error = short(err);
    }
    parent.postMessage({ nativeOffsiteTried: tried }, "*");
  }
  if (e.data?.nativeHere === true) parent.postMessage({ nativeHere: location.href }, "*");
});

const report = JSON.stringify(results);
document.getElementById("report").textContent = JSON.stringify(results, null, 2);
await pluxy.call("config.set", { values: { report } });
document.getElementById("state").textContent = "reported";
