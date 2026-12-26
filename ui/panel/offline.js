const offline = `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>pluxy is offline</title>
<style>
body {display:grid;min-height:100svh;margin:0;place-items:center;font:1rem/1.5 system-ui,sans-serif}
main {padding:2rem;max-width:25rem}
h1 {font-size:1.5rem}
a {display:inline-block;border-radius:.6rem;padding:.8rem 1.5rem;background:#3252d8;color:white;text-decoration:none;font-weight:600}
</style>
<main><h1>pluxy is offline</h1>
<p>Check your connection and wake the computer running pluxy. If you use Tailscale, check that it’s on.</p>
<a href="/panel/">Try again</a></main>
</html>`;

self.addEventListener("fetch", (event) => {
  const { request } = event;
  if (request.mode !== "navigate" || request.method !== "GET") return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin || !["/panel/", "/panel/index.html"].includes(url.pathname)) return;
  event.respondWith(
    fetch(request).catch(
      () =>
        new Response(offline, {
          status: 503,
          headers: {
            "Content-Type": "text/html; charset=utf-8",
            "Content-Security-Policy":
              "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'",
            "Referrer-Policy": "no-referrer",
            "Cache-Control": "no-store",
          },
        }),
    ),
  );
});
