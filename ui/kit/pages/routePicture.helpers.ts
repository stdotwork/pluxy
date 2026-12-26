import type { Account, ChainStep, RouteLeftOut, RoutePlan, RouteStep } from "../api";
import { type DropTarget, dropOf, moveOf } from "./routing.helpers";
import { blocksOf, isOutReason } from "./routingPreview.helpers";

export type PictureRow =
  | { kind: "in"; id: string; entry: RouteStep; position: number; beyond: boolean; stopBefore: boolean }
  | { kind: "out"; id: string; left: RouteLeftOut };

export interface PictureGroup {
  priority: number;
  rows: PictureRow[];
}

export interface PictureBlock {
  step?: number;
  chain?: ChainStep;
  groups: PictureGroup[];
}

export interface Picture {
  blocks: PictureBlock[];
  aside: RouteLeftOut[];
  kept: RouteLeftOut[];
  ruled: RouteLeftOut[];
  notOffered: RouteLeftOut[];
  pool: Account[];
  movable: boolean;
}

const untilOf = (left: RouteLeftOut) => {
  const at = left.until ? Date.parse(left.until) : Number.NaN;
  return Number.isFinite(at) ? at : Number.MAX_SAFE_INTEGER;
};

const outRank = (left: RouteLeftOut) => (left.reason === "disabled" ? 1 : 0);

const falling = (order: readonly RouteStep[]) =>
  order.every((e, i) => i === 0 || (order[i - 1]?.priority ?? 0) >= e.priority);

const poolKey = (a: Pick<Account, "extension" | "kind"> | undefined) => `${a?.extension} ${a?.kind}`;

export function pictureOf(plan: RoutePlan, accounts: readonly Account[]): Picture {
  const byId = new Map(accounts.map((a) => [a.id, a]));
  const priorityOf = (id: string) => byId.get(id)?.priority ?? 0;
  const aside: RouteLeftOut[] = [];
  const kept: RouteLeftOut[] = [];
  const ruled: RouteLeftOut[] = [];
  const notOffered: RouteLeftOut[] = [];
  const resting: RouteLeftOut[] = [];
  for (const left of plan.left_out) {
    if (left.reason === "not_offered") notOffered.push(left);
    else if (left.reason === "other_pool") aside.push(left);
    else if (left.reason === "kept_for_others") {
      if (!kept.some((k) => k.id === left.id)) kept.push(left);
    } else if (isOutReason(left.reason) && left.reason !== "quota_only") resting.push(left);
    else ruled.push(left);
  }
  const ordered = !plan.account && !plan.session && falling(plan.order.filter((e) => (e.step ?? 1) === 1));
  const blocks = blocksOf(plan).map((block): PictureBlock => {
    const first = block.rows[0]?.entry;
    const own = poolKey(byId.get(first?.id ?? ""));
    const outs = resting.filter((left) => {
      if ((left.step ?? 1) !== (block.step ?? 1)) return false;
      if (first === undefined || poolKey(byId.get(left.id)) === own) return true;
      aside.push(left);
      return false;
    });
    const groups = new Map<number, PictureRow[]>();
    const rowsOf = (priority: number) => {
      const rows = groups.get(priority) ?? [];
      groups.set(priority, rows);
      return rows;
    };
    for (const p of block.rows)
      rowsOf(ordered ? p.entry.priority : 0).push({
        kind: "in",
        id: p.entry.id,
        entry: p.entry,
        position: p.position,
        beyond: p.beyond,
        stopBefore: p.stopBefore,
      });
    outs.sort((a, b) => outRank(a) - outRank(b) || untilOf(a) - untilOf(b));
    for (const left of outs)
      rowsOf(ordered ? priorityOf(left.id) : 0).push({ kind: "out", id: left.id, left });
    return {
      ...(block.step !== undefined && { step: block.step }),
      ...(block.chain && { chain: block.chain }),
      groups: [...groups].sort(([a], [b]) => b - a).map(([priority, rows]) => ({ priority, rows })),
    };
  });
  const pool = (blocks[0]?.groups ?? []).flatMap((g) => g.rows.flatMap((r) => byId.get(r.id) ?? []));
  return {
    blocks,
    aside,
    kept,
    ruled,
    notOffered,
    pool,
    movable: ordered && pool.length > 1 && new Set(pool.map(poolKey)).size === 1,
  };
}

export interface Placing {
  id: string;
  priority: number;
}

const priority = (a: Account | undefined) => a?.priority ?? 0;

function upFrom(order: readonly Account[], id: string): number[] | undefined {
  const out: number[] = [];
  for (let i = order.length - 1; i >= 0; i--) {
    const a = order[i] as Account;
    const below = out[0];
    const floor = below === undefined ? undefined : below + 1;
    if (a.id === id) out.unshift(floor ?? priority(order[i - 1]) - 1);
    else if (floor === undefined || priority(a) >= floor) out.unshift(priority(a));
    else if (a.source === "config") return undefined;
    else out.unshift(floor);
  }
  return out;
}

function downFrom(order: readonly Account[], id: string): number[] | undefined {
  const out: number[] = [];
  for (const [i, a] of order.entries()) {
    const above = out.at(-1);
    const ceiling = above === undefined ? undefined : above - 1;
    if (a.id === id) out.push(ceiling ?? priority(order[i + 1]) + 1);
    else if (ceiling === undefined || priority(a) <= ceiling) out.push(priority(a));
    else if (a.source === "config") return undefined;
    else out.push(ceiling);
  }
  return out;
}

function settled(
  before: readonly Account[],
  after: ReadonlyMap<string, number>,
  rivals: readonly Account[],
): Placing[] | undefined {
  const next = (a: Account) => after.get(a.id) ?? priority(a);
  const lift =
    rivals.length === 0
      ? 0
      : Math.max(
          0,
          Math.min(Math.max(...before.map(priority)), Math.max(...rivals.map(priority)) + 1) -
            Math.max(...before.map(next)),
        );
  if (lift > 0 && before.some((a) => a.source === "config")) return undefined;
  const changes = before
    .map((a) => ({ id: a.id, priority: next(a) + lift, was: a.priority ?? 0 }))
    .filter((p) => p.priority !== p.was)
    .map(({ id, priority }) => ({ id, priority }));
  return changes.length > 0 ? changes : undefined;
}

export function handOrder(
  pool: readonly Account[],
  id: string,
  to: number,
  rivals: readonly Account[] = [],
): Placing[] | undefined {
  const moved = pool.find((a) => a.id === id);
  if (!moved || moved.source === "config" || pool.indexOf(moved) === to || to < 0 || to >= pool.length)
    return undefined;
  const order = pool.filter((a) => a !== moved);
  order.splice(to, 0, moved);
  const numbers = upFrom(order, id) ?? downFrom(order, id);
  if (!numbers) return undefined;
  return settled(pool, new Map(order.map((a, i) => [a.id, numbers[i] as number])), rivals);
}

export function groupDrop(
  pool: readonly Account[],
  id: string,
  target: DropTarget,
  rivals: readonly Account[] = [],
): Placing[] | undefined {
  const to = dropOf([...pool], id, target);
  return to === undefined ? undefined : settled(pool, new Map([[id, to]]), rivals);
}

export function groupStep(
  pool: readonly Account[],
  id: string,
  direction: "up" | "down",
  rivals: readonly Account[] = [],
): Placing[] | undefined {
  const to = moveOf([...pool], id, direction);
  return to === undefined ? undefined : settled(pool, new Map([[id, to]]), rivals);
}

export const putFirst = (a: Account, pool: readonly Account[]): Placing => ({
  id: a.id,
  priority: Math.max(...pool.map(priority), priority(a)) + 1,
});

export const paidStep = (model: string, provider: string): ChainStep[] => [
  { model },
  { model, provider, kind: "api_key" },
];
