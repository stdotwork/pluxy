import { Fragment, h } from "preact";
import type { SetupClient } from "../../ui/kit/api";
import type { ToolNotes } from "../../ui/kit/pages/tools";
import { strings } from "../../ui/kit/strings";
import { Button, Notice } from "../../ui/kit/ui";
import { type AgentPage, items, LAUNCHER } from "./addonItems";
import { claudeCodePage } from "./claudeCode";
import { claudeDesktopPage } from "./claudeDesktop";
import { codexPage } from "./codex";
import type { DeviceCatalog, DeviceRegistry, DeviceTrust } from "./device";
import { grokPage } from "./grok";
import { hermesPage } from "./hermes";
import type { Connection } from "./host";
import { ompPage } from "./omp";
import { opencodePage } from "./opencode";
import { piPage } from "./pi";
import { AddonAction, Checking, openedFromSetup, SetupReturn } from "./toolRows";

const t = strings("toolActions", {
  connect: "Connect",
  disconnect: "Disconnect",
  noLauncher: "Starting tools from the app needs the Launcher add-on.",
  openAddons: "Open Add-ons",
  safe1: "Safe mode is on, so tool add-ons are paused. ",
  safe2: " to review them, or start the app again without safe mode.",
});

export const agentPages = (): AgentPage[] =>
  [
    claudeCodePage(),
    codexPage(),
    claudeDesktopPage(),
    opencodePage(),
    ompPage(),
    grokPage(),
    hermesPage(),
    piPage(),
  ].map((page) => ({
    ...page,
    render: () => h(Fragment, null, h(SetupReturn, null), page.render()),
  }));

export const SETUP_CLIENT_PAGES: Readonly<Record<string, string>> = {
  "claude-code": "claude-code",
  codex: "codex",
  opencode: "opencode",
  pi: "pi",
  omp: "omp",
  "claude-desktop": "claude-desktop",
  "grok-build": "grok-build",
  hermes: "hermes",
};

const MOVED_PAGES: Readonly<Record<string, string>> = Object.fromEntries(
  Object.entries(SETUP_CLIENT_PAGES).map(([client, page]) => [page, `tools/${client}`]),
);

export function localToolPage(id: string, agents: AgentPage[]) {
  const pageId = Object.hasOwn(SETUP_CLIENT_PAGES, id) ? SETUP_CLIENT_PAGES[id] : undefined;
  return pageId ? agents.find((a) => a.id === pageId)?.render() : undefined;
}

export interface AddonView {
  catalog?: DeviceCatalog;
  unread?: boolean;
  offers?: Pick<DeviceRegistry, "name" | "packages">[];
}

export type RowAction =
  | { kind: "disconnect"; page: string }
  | {
      kind: "connect";
      page: string;
      pkg?: string;
      step?: "enable" | "install";
      registry?: string;
      version?: string;
      trust?: DeviceTrust;
    }
  | { kind: "checking" }
  | { kind: "none" };

export function toolPage(
  client: Pick<SetupClient, "id">,
  agents: Pick<AgentPage, "id" | "package">[],
): AgentPage["id"] | undefined {
  const id = Object.hasOwn(SETUP_CLIENT_PAGES, client.id) ? SETUP_CLIENT_PAGES[client.id] : undefined;
  return agents.find((a) => a.id === id)?.id;
}

export function rowAction(
  client: Pick<SetupClient, "id" | "state" | "installed" | "connected_by_pluxy">,
  agents: Pick<AgentPage, "id" | "package">[],
  view: AddonView,
): RowAction {
  const page = toolPage(client, agents);
  const agent = agents.find((a) => a.id === page);
  if (!page || !agent || !client.installed) return { kind: "none" };
  if (view.unread || view.catalog?.safe_mode) return { kind: "none" };
  if (!view.catalog) return { kind: "checking" };
  const [item] = items([agent.package], view.catalog, view.offers);
  if (!item) return view.offers ? { kind: "none" } : { kind: "checking" };
  if (client.connected_by_pluxy) return { kind: "none" };
  if (client.state === "configured") return { kind: "disconnect", page };
  if (client.state === "refused") return { kind: "none" };
  if (item.state === "enabled") return { kind: "connect", page };
  if (item.state === "installed")
    return {
      kind: "connect",
      page,
      pkg: agent.package,
      step: "enable",
      ...(item.trust ? { trust: item.trust } : {}),
    };
  return {
    kind: "connect",
    page,
    pkg: agent.package,
    step: "install",
    registry: item.registry ?? "",
    version: item.version,
    ...(item.trust ? { trust: item.trust } : {}),
  };
}

export function toolAction(
  agents: Pick<AgentPage, "id" | "package" | "title">[],
  view: AddonView,
  changed: () => void,
  fromSetup = false,
) {
  return (client: SetupClient, primary?: boolean) => {
    const action = rowAction(client, agents, view);
    const go = (page: string, intent: "connect" | "disconnect") => () => {
      if (fromSetup) openedFromSetup();
      location.hash = `#/tools/${page}?do=${intent}`;
    };
    switch (action.kind) {
      case "disconnect":
        return h(Button, {
          variant: "quiet",
          onClick: go(action.page, "disconnect"),
          children: t("disconnect"),
        });
      case "connect": {
        if (!action.pkg || !action.step) {
          return h(Button, {
            variant: primary ? "primary" : "quiet",
            onClick: go(action.page, "connect"),
            children: t("connect"),
          });
        }
        const name = agents.find((a) => a.id === action.page)?.title ?? client.name;
        return h(AddonAction, {
          tool: client.id,
          name,
          pkg: action.pkg,
          step: action.step,
          registry: action.registry,
          version: action.version,
          trust: action.trust,
          primary,
          changed,
          opens: go(action.page, "connect"),
        });
      }
      case "checking":
        return h(Checking, null);
      default:
        return undefined;
    }
  };
}

export function toolNotes(view: AddonView): ToolNotes {
  return () => {
    const addons = h("a", { href: "#/device" }, t("openAddons"));
    if (view.unread || !view.catalog) return {};
    if (view.catalog.safe_mode)
      return {
        above: h(Notice, { tone: "warn", children: [t("safe1"), addons, t("safe2")] }),
      };
    if (!view.offers) return {};
    if (items([LAUNCHER], view.catalog, view.offers)[0]?.state !== "enabled") {
      return {
        below: h("div", null, [
          h("p", { class: "muted tools-more", "data-part": "addon-line" }, [t("noLauncher"), " ", addons]),
        ]),
      };
    }
    return {};
  };
}

export function setupOffersNeeded(conn: Pick<Connection, "mode" | "target" | "signed_in">): boolean {
  return Boolean(conn.target) && conn.signed_in && conn.mode !== "remote";
}

export function listsTools(hash: string): boolean {
  const path = (hash.replace(/^#\/?/, "").split("?")[0] ?? "").replace(/\/$/, "");
  return path === "tools" || path.split("/")[0] === "setup";
}

export function movedTo(hash: string, remote = false): string | undefined {
  const raw = hash.replace(/^#\/?/, "");
  const q = raw.indexOf("?");
  const path = q === -1 ? raw : raw.slice(0, q);
  const query = q === -1 ? "" : raw.slice(q);
  if (path === "easy-mode") return `#/setup${query}`;
  if (path === "clients") return `#/tools${query}`;
  if (!remote && Object.hasOwn(MOVED_PAGES, path)) return `#/${MOVED_PAGES[path]}${query}`;
  return undefined;
}
