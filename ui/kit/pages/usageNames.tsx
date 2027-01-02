import type { ComponentChildren } from "preact";
import type { ClientKey } from "../api";
import { type EntityKind, OTHER_COLOUR, slotColour, toolSlug, useColourBook } from "../charts";
import { Icon } from "../icons";
import { keyName, ProviderMark, providerName, requestKeyName } from "../parts";
import { exactMoney, money } from "../parts/cost";
import { type Picked, shortCount } from "./activity";
import { ToolMark } from "./toolMark";
import { usageText as t } from "./usageLabels";
import { type Measure, type Moved, movedBy } from "./usageView";

export const KIND_ORDER: readonly Picked[] = ["key", "account", "model", "provider", "device"];

export const kindName = (by: Picked): string => t(by);
export const measureName = (measure: Measure): string => t(measure);

type Mask = (name: string) => string;

export function usageKeyName(
  id: string,
  keys?: ClientKey[],
  label?: string,
  mask?: Mask,
  computer?: string,
): string {
  const name =
    requestKeyName(id, keys, label, mask) ??
    t(keys && !computer ? "keyElsewhere" : "keyUnread", { id: id.slice(0, 6) });
  return computer ? t("onComputer", { name, computer }) : name;
}

type Naming = (by: Picked, id: string, label?: string) => string;

export interface NameOf extends Naming {
  unmasked: Naming;
}

export function namesOf(input: {
  keys?: ClientKey[];
  account: (id: string, stored?: string) => string;
  device: (id: string, stored?: string) => string;
  mask: Mask;
  computerOf?: (key: string) => string | undefined;
}): NameOf {
  const naming =
    (mask?: Mask): Naming =>
    (by, id, label) => {
      if (by === "provider") return providerName(id);
      if (by === "account") return input.account(id, label);
      if (by === "key") {
        if (!mask) return keyName(id, input.keys, label) ?? usageKeyName(id, input.keys);
        return usageKeyName(id, input.keys, label, mask, input.computerOf?.(id));
      }
      return by === "device" ? input.device(id, label) : id;
    };
  return Object.assign(naming(input.mask), { unmasked: naming() });
}

const isMoney = (measure: Measure) => measure === "perUse" || measure === "inPlan";

export function figure(value: number, measure: Measure): string {
  if (isMoney(measure)) return value > 0 ? t("about", { amount: money(value) }) : money(0);
  return measure === "tokens" ? shortCount(value) : value.toLocaleString();
}

export const exactFigure = (value: number, measure: Measure): string =>
  isMoney(measure) ? exactMoney(value) : value.toLocaleString();

export const axisFigure = (value: number, measure: Measure): string =>
  isMoney(measure) ? money(value) : shortCount(value);

const movedWord = (moved: Moved): string => {
  switch (moved.kind) {
    case "same":
      return t("same");
    case "new":
      return t("new");
    case "times":
      return t("times", { times: moved.times });
    case "percent":
      return t(moved.up ? "up" : "down", { percent: moved.percent });
    default: {
      const never: never = moved;
      return never;
    }
  }
};

export const changeWord = (now: number, before: number): string => movedWord(movedBy(now, before));

const ENTITY: Record<Picked, EntityKind> = {
  key: "tool",
  account: "account",
  model: "model",
  provider: "provider",
  device: "computer",
};

export function useSeriesColours(by: Picked, rows: readonly { id: string; name: string }[]) {
  const book = useColourBook();
  const named = new Map<string, string>();
  for (const row of rows) {
    const slug = by === "key" && toolSlug(row.name);
    named.set(row.id, slug && ![...named.values()].includes(slug) ? slug : row.id);
  }
  const slots = book.distinct(ENTITY[by], [...named.values()]);
  const colours = new Map(rows.map((row) => [row.id, slots.get(named.get(row.id) ?? row.id)]));
  return (id: string) => {
    const slot = colours.get(id);
    return slot === undefined ? OTHER_COLOUR : slotColour(slot);
  };
}

export function KindMark(props: {
  by: Picked;
  id: string;
  name: string;
  provider?: string;
}): ComponentChildren {
  const { by, id, name, provider } = props;
  if (!id) return <Icon name={by === "key" ? "extensions" : by === "device" ? "computer" : "user"} />;
  if (by === "key") return <ToolMark id={toolSlug(name)} name={name} />;
  if (by === "provider" || provider) return <ProviderMark extension={by === "provider" ? id : provider} />;
  return <Icon name={by === "model" ? "cpu" : by === "device" ? "computer" : "user"} />;
}
