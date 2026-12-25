import type { ClientKey, Setup, SetupClient, UsageGroup } from "../api";
import { programOrigin } from "../loopback";
import { keyName, seriesOf } from "../parts";

const PASTE_TOOLS: ReadonlySet<string> = new Set(["claude-code", "codex", "opencode", "pi", "omp"]);

export const hasPasteText = (client: Pick<SetupClient, "id">) => PASTE_TOOLS.has(client.id);

export const settingsLeft = (client: Pick<SetupClient, "settings_left" | "state">): boolean =>
  client.settings_left === true && client.state !== "configured";

export type ToolMarkKind =
  | { kind: "provider"; extension: string }
  | { kind: "opencode" }
  | { kind: "pi" }
  | { kind: "monogram"; letter: string; series: number };

const TOOL_PROVIDERS: Readonly<Record<string, string>> = {
  "claude-code": "pluxy/claude",
  "claude-desktop": "pluxy/claude",
  codex: "pluxy/codex",
  "grok-build": "pluxy/xai",
};

export function toolMarkKind(id: string, name?: string): ToolMarkKind {
  if (Object.hasOwn(TOOL_PROVIDERS, id)) {
    return { kind: "provider", extension: TOOL_PROVIDERS[id] as string };
  }
  if (id === "opencode") return { kind: "opencode" };
  if (id === "pi" || id === "omp") return { kind: "pi" };
  const letter = (name ?? id).trim().charAt(0).toUpperCase() || "?";
  return { kind: "monogram", letter, series: seriesOf(id || letter) };
}

export const APP_TOOL_IDS = ["claude-desktop", "grok-build", "hermes"] as const;

export const isUnchecked = (client: Pick<SetupClient, "state">) => client.state === "unchecked";

export interface ToolGroups {
  connected: SetupClient[];
  installed: SetupClient[];
  other: SetupClient[];
}

export function groupTools(scanned: SetupClient[], extra: SetupClient[] = []): ToolGroups {
  const own = new Set(extra.map((c) => c.id));
  const all = [...scanned.filter((c) => !own.has(c.id)), ...extra];
  const found = (c: SetupClient) => c.installed;
  return {
    connected: all.filter((c) => found(c) && c.state === "configured"),
    installed: all.filter((c) => found(c) && c.state !== "configured"),
    other: all.filter((c) => !found(c)),
  };
}

export const listsAppTools = (groups: ToolGroups) => {
  const ids = new Set([...groups.connected, ...groups.installed, ...groups.other].map((c) => c.id));
  return APP_TOOL_IDS.every((id) => ids.has(id));
};

export const toolsAddress = (hostAddress: string | undefined, setup?: Setup) =>
  programOrigin(hostAddress) ?? setup?.found.core.listen;

export function toolKeyName(
  key: ClientKey,
  owners: ReadonlyMap<string, string> | undefined,
  mask: (name: string) => string = (n) => n,
): { text: string; named: boolean } {
  const label = key.label?.trim();
  if (label) return { text: mask(label), named: true };
  const owner = (owners?.get(key.id) ?? owners?.get(key.masked))?.trim();
  if (owner) return { text: mask(owner), named: true };
  return { text: keyName(key.id, [key]) ?? key.masked, named: false };
}

export function requestsByKey(groups: UsageGroup[] | undefined): Map<string, number> {
  return new Map((groups ?? []).map((g) => [g.name, g.total_requests]));
}

export function withKey(content: string, placeholder: string, value?: string): string {
  return value ? content.replaceAll(placeholder, () => value) : content;
}

export const MODEL_PLACEHOLDER = "<model-id>";

export type AgentTools = { kind: "none" } | { kind: "choice" } | { kind: "set"; on: boolean };

export function agentToolsOf(
  client: Pick<SetupClient, "agent_tools" | "connected_by_pluxy">,
  connected = false,
): AgentTools {
  if (client.agent_tools !== "on" && client.agent_tools !== "off") return { kind: "none" };
  if (connected || client.connected_by_pluxy === true || client.agent_tools === "on")
    return { kind: "set", on: client.agent_tools === "on" };
  return { kind: "choice" };
}
