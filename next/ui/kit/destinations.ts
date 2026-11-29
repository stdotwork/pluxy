import type { VNode } from "preact";

export const DESTINATIONS = ["home", "accounts", "activity", "tools", "settings"] as const;
export type Destination = (typeof DESTINATIONS)[number];

export const TOPIC_SECTIONS = ["device", "core", "extensions"] as const;
export type TopicSection = (typeof TOPIC_SECTIONS)[number];

export interface PageDef {
  id: string;
  title: string;
  dest: Destination;
  kind?: "tab" | "topic";
  under?: string;
  addresses?: string[];
  label?: string;
  section?: TopicSection;
  tip?: string;
  render: () => VNode;
}

export function destinationHome(pages: PageDef[], dest: Destination): PageDef | undefined {
  return pages.find((p) => p.dest === dest && p.under === undefined);
}

export interface Placement {
  dest: Destination;
  above: PageDef[];
  tabs: PageDef[];
  topics: { section: TopicSection; pages: PageDef[] }[];
  current?: string;
}

export function place(pages: PageDef[], id: string): Placement | undefined {
  const page = pages.find((p) => p.id === id);
  if (!page) return undefined;
  const above: PageDef[] = [];
  for (let at = page; at.under !== undefined; ) {
    const parent = pages.find((p) => p.id === at.under);
    if (!parent || parent === page || above.includes(parent)) break;
    above.unshift(parent);
    at = parent;
  }
  const inDest = pages.filter((p) => p.dest === page.dest);
  const allTabs = inDest.filter((p) => p.kind === "tab");
  const tabs = page.kind === "tab" && allTabs.length > 1 ? allTabs : [];
  const listed = inDest.filter((p) => p.kind === "topic");
  const topics = TOPIC_SECTIONS.map((section) => ({
    section,
    pages: listed.filter((p) => (p.section ?? "core") === section),
  })).filter((g) => g.pages.length > 0);
  const current = [page, ...above.slice().reverse()].find((p) => p.kind !== undefined)?.id;
  return { dest: page.dest, above, tabs, topics, current };
}
