import { type Privacy, privacyMasks } from "../../ui/kit/privacy";
import type { CoreStatus } from "../../ui/kit/sidebar";
import { displayAddress, hostOf, noAnswer, shownAddress, WHERE } from "./connectionCopy";
import { type Connection, coreRestart, viewDevice, viewHome } from "./host";

export type SwitcherItem =
  | { kind: "address"; value: string }
  | { kind: "action"; label: string; run(): Promise<void> }
  | { kind: "link"; label: string; href: string };

const OPEN = "#/settings/connection";

function addressOf(c: Connection): URL | undefined {
  const address = c.target ?? c.url;
  try {
    return address ? new URL(address) : undefined;
  } catch {
    return undefined;
  }
}

function where(c: Connection, p: Privacy): string {
  if (c.mode === "remote") return displayAddress(c.target ?? c.url, p, c.home)?.host ?? "another computer";
  const url = addressOf(c);
  if (!c.mode) return "not set up";
  return url?.port ? `this computer :${url.port}` : "this computer";
}

export function coreName(c: Connection, p?: Privacy): string {
  if (c.mode === "remote") return hostOf(c.target ?? c.url, p) ?? "Another computer";
  return "This computer";
}

export function coreTitle(c: Connection, p?: Privacy): string {
  const port = addressOf(c)?.port;
  return c.mode === "local" && port ? `This computer :${port}` : coreName(c, p);
}

export function connectionMenu(c: Connection, onChange: (c: Connection) => void = () => {}): SwitcherItem[] {
  const menu: SwitcherItem[] = [];
  if (c.target) menu.push({ kind: "address", value: c.target });
  if (c.target && c.signed_in && c.mode === "managed")
    menu.push({
      kind: "action",
      label: "Restart pluxy",
      async run() {
        onChange(await coreRestart());
      },
    });
  menu.push({ kind: "link", label: WHERE.title, href: OPEN });
  return menu;
}

export interface Views {
  current: "device" | "home";
  home: string;
  homeHost?: string;
  show(view: Views["current"]): Promise<void>;
}

export function viewsOf(
  c: Connection,
  link: CoreStatus | undefined,
  onChange: (c: Connection) => void,
): Views | undefined {
  const toDevice = async () => onChange(await viewDevice());
  if (c.home !== undefined)
    return {
      current: "home",
      home: c.home,
      show: (view) => (view === "device" ? toDevice() : Promise.resolve()),
    };
  const address = link?.address;
  if (!link?.home || !address) return undefined;
  const home = { address, id: link.home.id, name: link.home.name };
  return {
    current: "device",
    home: home.name,
    homeHost: hostOf(address),
    async show(view) {
      if (view === "device") return;
      const result = await viewHome(home);
      if (result.status === "signed_in") onChange(result.connection);
      else if (result.status !== "cancelled")
        throw new Error(result.connection.error ?? "Your home could not be shown.");
    },
  };
}

export function connectionStatus(c: Connection, p: Privacy = privacyMasks(false)): CoreStatus {
  const target = c.target ?? c.url;
  const address = target && shownAddress(target, p, c.home);
  const at = where(c, p);
  if (c.keyring_pending)
    return { state: "unknown", word: "Waiting for the keyring", where: at, address, href: OPEN };
  if (c.starting) return { state: "unknown", word: "Starting", where: at, address, href: OPEN };
  if (c.other_core) return { state: "down", word: "Different pluxy", where: at, address, href: OPEN };
  if (c.unreachable) return { state: "down", word: "Not answering", where: at, address, href: OPEN };
  if (c.target && c.signed_in)
    return c.mode === "managed"
      ? { state: "running", word: "Running", where: at, address, href: OPEN }
      : { state: "unknown", word: "Signed in", where: at, address, href: OPEN };
  if (c.target)
    return noAnswer(c.error)
      ? { state: "down", word: "Not answering", where: at, address, href: OPEN }
      : { state: "unknown", word: "Not signed in", where: at, address, href: OPEN };
  if (!c.mode) return { state: "unknown", word: "Not connected", where: at };
  if (c.mode === "managed") {
    const core = c.core?.state;
    if (c.core?.repair) return { state: "down", word: "Needs repair", where: at, href: OPEN };
    if (core === "missing") return { state: "stopped", word: "Not installed", where: at, href: OPEN };
    if (core === "recovering") return { state: "down", word: "Restarting", where: at, href: OPEN };
    if (core === "running") return { state: "down", word: "Not answering", where: at, href: OPEN };
    return { state: "stopped", word: "Stopped", where: at, href: OPEN };
  }
  return { state: "down", word: "Not connected", where: at, address, href: OPEN };
}
