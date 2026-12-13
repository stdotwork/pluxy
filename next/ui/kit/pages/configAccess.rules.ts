import { isLoopbackHost } from "../loopback";

export interface Listen {
  host: string;
  port: number;
}

export function parseListen(text: string): Listen | undefined {
  const m = /^(?:\[([^\]]*)\]|([^:[\]]*)):(\d{1,5})$/.exec(text.trim());
  if (!m) return undefined;
  const port = Number(m[3]);
  if (port > 65535) return undefined;
  return { host: (m[1] ?? m[2] ?? "").trim(), port };
}

export function movedOrigin(address: string | undefined, listen: string | undefined): string | undefined {
  if (!address || !listen) return undefined;
  const parsed = parseListen(listen);
  if (!parsed || parsed.port === 0) return undefined;
  try {
    const u = new URL(address);
    const currentPort = u.port ? Number(u.port) : u.protocol === "https:" ? 443 : 80;
    if (currentPort === parsed.port) return undefined;
    u.port = String(parsed.port);
    return u.origin;
  } catch {
    return undefined;
  }
}

function isEverything(host: string): boolean {
  return host === "" || host === "0.0.0.0" || host === "::";
}

const isIp = (host: string) => /^\d{1,3}(\.\d{1,3}){3}$/.test(host) || host.includes(":");

const canFollow = (host: string) => isIp(host) || host === "localhost";

export interface Warning {
  title: string;
  body: string[];
  yes: string;
  no: string;
}

export interface Reach {
  fromThisComputer: boolean;
  reachedAt?: string;
  followsCore?: boolean;
}

const text = {
  offTitle: "Turn off remote management?",
  offBody:
    "You are using pluxy from another computer. Once this is off, pluxy answers only the computer it runs on: this computer is signed out and cannot sign in again.",
  offBack:
    "To turn it back on, open pluxy's panel on the computer pluxy runs on and turn on Settings › Keys & access › Let other computers manage pluxy, or set management_allow_remote to true in its config.json there (management.allow-remote in a CLIProxyAPI config.yaml).",
  offYes: "Turn off",
  offNo: "Keep it on",
  listenTitle: "Change the address pluxy listens on?",
  listenYes: "Save the address",
  listenNo: "Do not change it",
  onlyHere:
    "Once this takes effect, pluxy will answer only on the computer it runs on (127.0.0.1 and localhost are that computer's own address). You are using pluxy from another computer, so you could not reach it from here again until the address is changed back on that computer.",
  otherAddress:
    "You reached pluxy at {reached}. Once this takes effect, pluxy will answer only at {host}, so this computer may no longer reach it.",
  otherPort:
    "This page is open at {reached}. Once this takes effect, pluxy answers at port {port}, so this page stops working until you open it at that port.",
  cannotFollow:
    "pluxy, as this app runs it, needs an IP address or localhost here, such as 127.0.0.1:{port} or 0.0.0.0:{port}. With {listen} it would not start again.",
  httpsOnTitle: "Turn on HTTPS?",
  httpsOnBody:
    "This page is open at {reached}. After pluxy next starts it answers only over https://, so open this page at https://{host}:{port} then. Tools set up with an http:// address need it changed too.",
  httpsOnYes: "Turn on HTTPS",
  httpsOnNo: "Keep it off",
  httpsOffTitle: "Turn off HTTPS?",
  httpsOffBody:
    "This page is open at {reached}. After pluxy next starts it answers only over http://, so open this page at http://{host}:{port} then. Tools set up with an https:// address need it changed too.",
  httpsOffYes: "Turn off HTTPS",
  httpsOffNo: "Keep it on",
};

const fill = (s: string, values: Record<string, string | number>) =>
  s.replace(/\{(\w+)\}/g, (_, k: string) => String(values[k]));

function reached(address?: string): { protocol: "http:" | "https:"; host: string; port: number } | undefined {
  if (!address) return undefined;
  try {
    const u = new URL(address);
    if (u.protocol !== "http:" && u.protocol !== "https:") return undefined;
    const host = u.hostname.replace(/^\[|\]$/g, "").toLowerCase();
    const port = u.port ? Number(u.port) : u.protocol === "https:" ? 443 : 80;
    return { protocol: u.protocol, host, port };
  } catch {
    return undefined;
  }
}

export function remoteWarning(on: boolean, reach: Reach): Warning | undefined {
  if (on || reach.fromThisComputer) return undefined;
  return {
    title: text.offTitle,
    body: [text.offBody, text.offBack],
    yes: text.offYes,
    no: text.offNo,
  };
}

export function listenWarning(listen: string, reach: Reach): Warning | undefined {
  const next = parseListen(listen);
  if (!next) return undefined;
  const body: string[] = [];
  const now = reached(reach.reachedAt);
  if (!reach.fromThisComputer && isLoopbackHost(next.host)) {
    body.push(text.onlyHere);
  } else if (
    !reach.fromThisComputer &&
    now &&
    isIp(now.host) &&
    isIp(next.host) &&
    !isEverything(next.host) &&
    next.host.toLowerCase() !== now.host
  ) {
    body.push(fill(text.otherAddress, { reached: `${now.host}:${now.port}`, host: next.host }));
  }
  if (reach.followsCore) {
    if (!canFollow(next.host)) {
      body.push(fill(text.cannotFollow, { port: next.port, listen: listen.trim() }));
    }
  } else if (now && next.port !== 0 && next.port !== now.port) {
    body.push(fill(text.otherPort, { reached: `${now.host}:${now.port}`, port: next.port }));
  }
  if (body.length === 0) return undefined;
  return { title: text.listenTitle, body, yes: text.listenYes, no: text.listenNo };
}

export function tlsWarning(enable: boolean, reach: Reach): Warning | undefined {
  const now = reached(reach.reachedAt);
  if (!now) return undefined;
  const host = now.host.includes(":") ? `[${now.host}]` : now.host;
  const vars = { reached: `${host}:${now.port}`, host, port: now.port };
  if (enable && now.protocol === "http:") {
    return {
      title: text.httpsOnTitle,
      body: [fill(text.httpsOnBody, vars)],
      yes: text.httpsOnYes,
      no: text.httpsOnNo,
    };
  }
  if (!enable && now.protocol === "https:") {
    return {
      title: text.httpsOffTitle,
      body: [fill(text.httpsOffBody, vars)],
      yes: text.httpsOffYes,
      no: text.httpsOffNo,
    };
  }
  return undefined;
}

export function accessWarning(key: string, value: unknown, reach: Reach): Warning | undefined {
  if (key === "management_allow_remote") return remoteWarning(value === true, reach);
  if (key === "listen" && typeof value === "string") return listenWarning(value, reach);
  if (key === "tls.enable" && typeof value === "boolean") return tlsWarning(value, reach);
  return undefined;
}
