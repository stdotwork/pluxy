const MAPPED_LOOPBACK = /^\[::ffff:7f[0-9a-f]{2}:[0-9a-f]{1,4}\]$/;

function isLoopbackIpv4(host: string): boolean {
  const parts = host.split(".");
  if (parts.length !== 4 || parts[0] !== "127") return false;
  return parts.every((p) => /^(?:0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255);
}

export function isLoopbackHost(host: string): boolean {
  const bare = host.startsWith("[") && host.endsWith("]") ? host.slice(1, -1) : host;
  const lower = bare.toLowerCase();
  if (lower === "localhost" || lower === "localhost.") return true;
  if (isLoopbackIpv4(bare)) return true;
  if (!bare.includes(":")) return false;
  try {
    const canonical = new URL(`http://[${bare}]/`).hostname;
    return canonical === "[::1]" || MAPPED_LOOPBACK.test(canonical);
  } catch {
    return false;
  }
}

const PRIVATE = /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|169\.254\.)|\.(local|lan|internal|home\.arpa)$/i;

export function isLocalUrl(url: string | undefined): boolean {
  if (!url || !URL.canParse(url)) return false;
  const { hostname } = new URL(url);
  return isLoopbackHost(hostname) || PRIVATE.test(hostname);
}

export function isEveryHost(host: string): boolean {
  return host === "" || host === "0.0.0.0" || host === "::" || host === "[::]";
}

export function programOrigin(origin: string | undefined): string | undefined {
  if (!origin) return undefined;
  try {
    const u = new URL(origin);
    if (!isEveryHost(u.hostname)) return origin;
    u.hostname = u.hostname === "[::]" ? "[::1]" : "127.0.0.1";
    return u.origin;
  } catch {
    return origin;
  }
}
