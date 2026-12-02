import type { CoreStatus } from "../../ui/kit/sidebar";
import { noAnswer, WHERE } from "./connectionCopy";
import { type Connection, coreRestart } from "./host";

export type SwitcherItem =
  | { kind: "address"; value: string }
  | { kind: "action"; label: string; run(): Promise<void> }
  | { kind: "link"; label: string; href: string };

const OPEN = "#/connection";

function where(c: Connection): string {
  const address = c.target ?? c.url;
  let url: URL | undefined;
  try {
    url = address ? new URL(address) : undefined;
  } catch {
    url = undefined;
  }
  if (c.mode === "remote") return url?.host ?? "another computer";
  if (!c.mode) return "not set up";
  return url?.port ? `this computer :${url.port}` : "this computer";
}

export function coreName(c: Connection): string {
  if (c.mode !== "remote") return "This computer";
  try {
    return c.target ? new URL(c.target).host : "Another computer";
  } catch {
    return "Another computer";
  }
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

export function connectionStatus(c: Connection): CoreStatus {
  const at = where(c);
  const address = c.target ?? c.url;
  if (c.keyring_pending)
    return { state: "unknown", word: "Waiting for the keyring", where: at, address, href: OPEN };
  if (c.target && c.signed_in)
    return c.mode === "managed"
      ? { state: "running", word: "Running", where: at, address, href: OPEN }
      : { state: "unknown", word: "Connected", where: at, address, href: OPEN };
  if (c.target)
    return noAnswer(c.error)
      ? { state: "down", word: "Not answering", where: at, address, href: OPEN }
      : { state: "unknown", word: "Not signed in", where: at, address, href: OPEN };
  if (!c.mode) return { state: "unknown", word: "Not connected", where: at };
  if (c.mode === "managed") {
    const core = c.core?.state;
    if (core === "missing") return { state: "stopped", word: "Not installed", where: at, href: OPEN };
    if (core === "recovering") return { state: "down", word: "Restarting", where: at, href: OPEN };
    if (core === "running") return { state: "down", word: "Not answering", where: at, href: OPEN };
    return { state: "stopped", word: "Stopped", where: at, href: OPEN };
  }
  return { state: "down", word: "Not connected", where: at, address, href: OPEN };
}
