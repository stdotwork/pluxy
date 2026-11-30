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
  group?: string;
  render: () => VNode;
}
