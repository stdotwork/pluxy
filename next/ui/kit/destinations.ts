import type { VNode } from "preact";
import type { Place } from "./nav";

export interface PageDef {
  id: string;
  title: string;
  under?: Place;
  addresses?: string[];
  label?: string;
  group?: string;
  render: () => VNode;
}
