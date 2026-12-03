import { Fragment, h } from "preact";
import type { SetupClient } from "../../ui/kit/api";
import type { ToolNotes } from "../../ui/kit/pages/tools";
import { strings } from "../../ui/kit/strings";
import { Notice } from "../../ui/kit/ui";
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
  setUp: "Set up",
  open: "Open",
  noAddOn: "The app can set these up for you once their add-ons are installed.",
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

export interface AddonView {
  catalog?: DeviceCatalog;
  unread?: boolean;
  offers?: Pick<DeviceRegistry, "name" | "packages">[];
}

export type RowAction =
  | { kind: "link"; page: string; label: "Open" | "Set up" }
  | { kind: "turn-on"; pkg: string; page: string; trust?: DeviceTrust }
  | { kind: "install"; pkg: string; page: string; registry: string; version?: string; trust?: DeviceTrust }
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
  client: Pick<SetupClient, "id" | "state" | "installed">,
  agents: Pick<AgentPage, "id" | "package">[],
  view: AddonView,
): RowAction {
  const page = toolPage(client, agents);
  const agent = agents.find((a) => a.id === page);
  if (!page || !agent) return { kind: "none" };
  const link: RowAction = {
    kind: "link",
    page,
    label: client.state === "configured" && client.installed ? "Open" : "Set up",
  };
  if (view.unread || view.catalog?.safe_mode) return link;
  if (!view.catalog) return { kind: "checking" };
  const [item] = items([agent.package], view.catalog, view.offers);
  if (item?.state === "enabled") return link;
  if (item?.state === "installed")
    return { kind: "turn-on", pkg: agent.package, page, ...(item.trust ? { trust: item.trust } : {}) };
  if (item?.state === "offered")
    return {
      kind: "install",
      pkg: agent.package,
      page,
      registry: item.registry ?? "",
      version: item.version,
      ...(item.trust ? { trust: item.trust } : {}),
    };
  return view.offers ? { kind: "none" } : { kind: "checking" };
}

export function toolAction(
  agents: Pick<AgentPage, "id" | "package">[],
  view: AddonView,
  changed: () => void,
  fromSetup = false,
) {
  return (client: SetupClient) => {
    const action = rowAction(client, agents, view);
    const opens = (page: string) => () => {
      if (fromSetup) openedFromSetup();
      location.hash = `#/${page}`;
    };
    switch (action.kind) {
      case "link":
        return h(
          "a",
          {
            class: "btn",
            "data-part": "button",
            "data-variant": "quiet",
            "data-row": client.id,
            href: `#/${action.page}`,
            onClick: fromSetup ? openedFromSetup : undefined,
          },
          t(action.label === "Open" ? "open" : "setUp"),
        );
      case "turn-on":
        return h(AddonAction, {
          tool: client.id,
          pkg: action.pkg,
          step: "enable",
          trust: action.trust,
          changed,
          opens: opens(action.page),
        });
      case "install":
        return h(AddonAction, {
          tool: client.id,
          pkg: action.pkg,
          step: "install",
          registry: action.registry,
          version: action.version,
          trust: action.trust,
          changed,
          opens: opens(action.page),
        });
      case "checking":
        return h(Checking, null);
      default:
        return undefined;
    }
  };
}

export function toolNotes(agents: Pick<AgentPage, "id" | "package">[], view: AddonView): ToolNotes {
  return (clients) => {
    const addons = h("a", { href: "#/device" }, t("openAddons"));
    if (view.unread || !view.catalog) return {};
    if (view.catalog.safe_mode)
      return {
        above: h(Notice, { tone: "warn", children: [t("safe1"), addons, t("safe2")] }),
      };
    if (!view.offers) return {};
    const lines = [];
    if (clients.some((c) => rowAction(c, agents, view).kind === "none" && toolPage(c, agents)))
      lines.push(
        h("p", { class: "muted tools-more", "data-part": "addon-line" }, [t("noAddOn"), " ", addons]),
      );
    if (items([LAUNCHER], view.catalog, view.offers)[0]?.state !== "enabled")
      lines.push(
        h("p", { class: "muted tools-more", "data-part": "addon-line" }, [t("noLauncher"), " ", addons]),
      );
    return lines.length > 0 ? { below: h("div", null, lines) } : {};
  };
}

export function setupOffersNeeded(conn: Pick<Connection, "mode" | "target" | "signed_in">): boolean {
  return Boolean(conn.target) && conn.signed_in && conn.mode !== "remote";
}

export function movedTo(hash: string): string | undefined {
  const path = hash.replace(/^#\/?/, "");
  if (path === "easy-mode") return "#/setup";
  if (path === "clients") return "#/tools";
  return undefined;
}
