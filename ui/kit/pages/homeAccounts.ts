import type { Account } from "../api/accounts";
import type { QuotaLimit } from "../api/quota";
import { leftPercent, rowWindows } from "../parts/account";
import type { Windows } from "../parts/hooks";
import { type AccountStatus, accountStatus, type StatusContext } from "../parts/status";
import { believableReset, windowLabel } from "./home.helpers";
import { servingKind } from "./routing.helpers";

export interface TileWindow {
  label: string;
  left: number;
  resetsAt?: number;
  seconds: number;
}

export interface AccountTile {
  account: Account;
  status: AccountStatus;
  windows: TileWindow[];
  tightest?: TileWindow;
  back?: number;
}

export const ROOMY_UP_TO = 9;

const DAY = 86_400;
const HOUR_MS = 3_600_000;

function windowsOf(limits: readonly QuotaLimit[], now: number): TileWindow[] {
  return rowWindows([...limits]).flatMap((l) => {
    const left = leftPercent(l);
    const seconds = l.window_seconds ?? 0;
    return left === undefined
      ? []
      : [{ label: windowLabel(seconds, l), left, seconds, resetsAt: believableReset(l, now) }];
  });
}

const PLACE: Record<AccountStatus["group"], number> = {
  needs: 0,
  waiting: 1,
  serving: 2,
  unchecked: 3,
  aside: 4,
  off: 5,
};

const NEVER = Number.MAX_SAFE_INTEGER;

export function accountTiles(input: {
  accounts: readonly Account[];
  windows: ReadonlyMap<string, Windows>;
  context: Omit<StatusContext, "servingKind">;
  name: (a: Account) => string;
}): AccountTile[] {
  const { now } = input.context;
  const byProvider = new Map<string, Account[]>();
  for (const a of input.accounts)
    byProvider.set(a.extension ?? "", [...(byProvider.get(a.extension ?? "") ?? []), a]);
  const kinds = new Map([...byProvider].map(([id, list]) => [id, servingKind(list)]));
  const tiles = input.accounts.map((account): AccountTile => {
    const read = input.windows.get(account.id);
    const limits = read?.state === "read" ? read.limits : [];
    const context = { ...input.context, servingKind: kinds.get(account.extension ?? "") };
    const status = accountStatus(account, context, limits);
    const windows = status.group === "needs" || status.group === "off" ? [] : windowsOf(limits, now);
    const tightest = windows.reduce<TileWindow | undefined>(
      (low, w) => (low === undefined || w.left < low.left ? w : low),
      undefined,
    );
    const back =
      status.group !== "serving" && status.until !== undefined && status.until > now
        ? status.until
        : undefined;
    return { account, status, windows, tightest, back };
  });
  return tiles.sort(
    (a, b) =>
      PLACE[a.status.group] - PLACE[b.status.group] ||
      (a.back ?? NEVER) - (b.back ?? NEVER) ||
      (a.tightest?.left ?? 101) - (b.tightest?.left ?? 101) ||
      input.name(a.account).localeCompare(input.name(b.account)),
  );
}

const UNUSED_LEFT = 40;
const UNUSED_WITHIN_MS = 24 * HOUR_MS;

export function unusedSoon(
  tiles: readonly AccountTile[],
  now: number,
): { tile: AccountTile; window: TileWindow; resetsAt: number } | undefined {
  return tiles
    .flatMap((tile) =>
      tile.status.group !== "serving"
        ? []
        : tile.windows.flatMap((window) =>
            window.seconds >= 7 * DAY &&
            window.left >= UNUSED_LEFT &&
            window.resetsAt !== undefined &&
            window.resetsAt > now &&
            window.resetsAt - now < UNUSED_WITHIN_MS
              ? [{ tile, window, resetsAt: window.resetsAt }]
              : [],
          ),
    )
    .sort((a, b) => a.resetsAt - b.resetsAt)[0];
}

const SHOWN = 4;
const WORTH: Record<AccountStatus["group"], number> = {
  serving: 0,
  waiting: 1,
  unchecked: 2,
  needs: 3,
  aside: 4,
  off: 5,
};

export function shownOf(
  tiles: readonly AccountTile[],
  inUse: (a: Account) => boolean,
): { shown: AccountTile[]; more: number } {
  if (tiles.length <= SHOWN + 1) return { shown: [...tiles], more: 0 };
  const first = [...tiles].sort(
    (a, b) =>
      Number(inUse(b.account)) - Number(inUse(a.account)) || WORTH[a.status.group] - WORTH[b.status.group],
  );
  const kept = new Set(first.slice(0, SHOWN));
  return { shown: tiles.filter((x) => kept.has(x)), more: tiles.length - SHOWN };
}
