import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { LinkStatus } from "../api/devices";
import { COMPUTER_FILTERS, type DevicesAddress, devicesAddress, devicesHash } from "./computers";
import { searchRevision } from "./deviceSearch";
import { linkSession } from "./useComputers";

export const sharingFilters = ["all", "ready", "check", "excluded"] as const;

export interface SharingView {
  account?: string;
  comparePage?: number;
  filter: (typeof sharingFilters)[number];
  search: string;
}

interface Visit extends DevicesAddress {
  sharing: SharingView;
  accountTop?: number;
  guest?: string;
}

const empty: SharingView = { filter: "all", search: "" };
const devicesPage = /^#\/?devices([/?]|$)/;
const record = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;

interface Entry {
  address: Visit;
  saved?: { core: string; hidden: boolean; revision: string };
}

function readVisit(): Entry {
  const address = devicesAddress(location.hash);
  const saved: unknown = history.state?.devices;
  if (
    !record(saved) ||
    typeof saved.core !== "string" ||
    typeof saved.hidden !== "boolean" ||
    typeof saved.revision !== "string"
  )
    return { address: { ...address, sharing: empty } };
  const { core, hidden, revision, find, account, filter, search, accountTop } = saved;
  return {
    saved: { core, hidden, revision },
    address: {
      ...address,
      filter:
        address.view === "sharing"
          ? (COMPUTER_FILTERS.find((f) => f === saved.listFilter) ?? "all")
          : address.filter,
      find: typeof find === "string" ? find : "",
      sharing: {
        comparePage:
          typeof saved.comparePage === "number" &&
          Number.isSafeInteger(saved.comparePage) &&
          saved.comparePage >= 0
            ? saved.comparePage
            : undefined,
        account: typeof account === "string" ? account : undefined,
        filter: sharingFilters.find((f) => f === filter) ?? "all",
        search: typeof search === "string" ? search : "",
      },
      guest: typeof saved.guest === "string" ? saved.guest : undefined,
      accountTop: typeof accountTop === "number" ? accountTop : undefined,
    },
  };
}

export function useDevicesVisit(link: LinkStatus | undefined, hidden: boolean) {
  const [entry, setEntry] = useState(readVisit);
  const closing = useRef<Partial<DevicesAddress> | undefined>(undefined);
  const core = link && [link.core_id, linkSession(link)].join("/");
  const revision = searchRevision();
  const { saved, address: at } = entry;
  const changed = !!saved && saved.core !== core;
  const clear = saved ? saved.hidden !== hidden || saved.revision !== revision : hidden && !!at.find;
  const address: Visit = changed
    ? { view: at.view, filter: "all", find: "", sharing: empty }
    : clear
      ? { ...at, find: "", sharing: { ...at.sharing, search: "" } }
      : at;

  const go = (next: Partial<Visit>, how: "push" | "replace") => {
    if (!core || (location.hash && !devicesPage.test(location.hash))) return;
    const to = { ...address, accountTop: undefined, ...next };
    const devices = {
      core,
      hidden,
      revision,
      listFilter: to.filter,
      find: to.find,
      ...to.sharing,
      accountTop: to.accountTop,
      guest: to.guest,
    };
    const hash = devicesHash(to);
    if (how === "push") {
      const origin = to.pick ? performance.timeOrigin + performance.now() : undefined;
      if (origin) history.replaceState({ ...history.state, devicesOrigin: origin }, "");
      history.pushState({ devicesFrom: origin, devices }, "", hash);
    } else history.replaceState({ ...history.state, devices }, "", hash);
    setEntry({ address: to, saved: { core, hidden, revision } });
  };

  useLayoutEffect(() => {
    if (core && ((!saved && at.find) || changed || clear)) go({ accountTop: address.accountTop }, "replace");
  }, [core, entry, clear, changed]);

  const close = (change?: Partial<DevicesAddress>) => {
    if (!address.pick || !history.state?.devicesFrom) return go({ ...change, pick: undefined }, "replace");
    const pending = closing.current;
    closing.current = { ...pending, ...change };
    if (!pending) history.back();
  };

  useLayoutEffect(() => {
    const from = history.state?.devicesFrom;
    const origin = history.state?.devicesOrigin;
    const read = () => {
      const change = closing.current;
      closing.current = undefined;
      if (!devicesPage.test(location.hash)) return;
      const next = readVisit();
      if (core && address.pick && from && (history.state?.devicesOrigin === from || location.hash === from))
        go({ ...change, pick: undefined }, "replace");
      else if (
        core &&
        origin &&
        history.state?.devicesFrom === origin &&
        next.saved?.core === core &&
        next.address.pick
      )
        go({ pick: next.address.pick }, "replace");
      else if (!history.state?.devices && location.hash === devicesHash(address)) go({}, "replace");
      else setEntry(next);
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, [entry, core, revision, hidden]);
  return { address, go, close, returning: !!core && saved?.core === core };
}
