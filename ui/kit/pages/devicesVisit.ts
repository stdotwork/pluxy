import { useEffect, useLayoutEffect, useState } from "preact/hooks";
import type { LinkStatus } from "../api/devices";
import type { PrivacyState } from "../privacy";
import { type DevicesAddress, devicesAddress, devicesHash } from "./computers";
import { linkSession } from "./useComputers";

export const sharingFilters = ["all", "ready", "check", "excluded"] as const;

export interface SharingView {
  account?: string;
  filter: (typeof sharingFilters)[number];
  search: string;
}

interface Visit extends DevicesAddress {
  sharing: SharingView;
  accountTop?: number;
}

const empty: SharingView = { filter: "all", search: "" };
const revisions = new WeakMap<PrivacyState, string>();
const devicesPage = /^#\/?devices([/?]|$)/;
const revisionKey = "pluxy.devices.searchRevision";

function searchRevision(privacy: PrivacyState) {
  if (!revisions.has(privacy)) {
    let revision = "";
    try {
      revision = sessionStorage.getItem(revisionKey) ?? "";
    } catch {}
    revisions.set(privacy, revision);
    privacy.subscribe(() => {
      const next = String(performance.timeOrigin + performance.now());
      revisions.set(privacy, next);
      try {
        sessionStorage.setItem(revisionKey, next);
      } catch {}
    });
  }
  return revisions.get(privacy) ?? "";
}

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
      find: typeof find === "string" ? find : "",
      sharing: {
        account: typeof account === "string" ? account : undefined,
        filter: sharingFilters.find((f) => f === filter) ?? "all",
        search: typeof search === "string" ? search : "",
      },
      accountTop: typeof accountTop === "number" ? accountTop : undefined,
    },
  };
}

export function useDevicesVisit(link: LinkStatus | undefined, privacy: PrivacyState, hidden: boolean) {
  const [entry, setEntry] = useState(readVisit);
  const core = link && [link.core_id, linkSession(link)].join("/");
  const revision = searchRevision(privacy);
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
    const devices = { core, hidden, revision, find: to.find, ...to.sharing, accountTop: to.accountTop };
    const hash = devicesHash(to);
    if (how === "push") history.pushState({ devicesFrom: location.hash, devices }, "", hash);
    else history.replaceState({ ...history.state, devices }, "", hash);
    setEntry({ address: to, saved: { core, hidden, revision } });
  };

  useLayoutEffect(() => {
    if (core && ((!saved && at.find) || changed || clear)) go({ accountTop: address.accountTop }, "replace");
  }, [core, entry, clear, changed]);

  useEffect(() => {
    const read = () => {
      if (!devicesPage.test(location.hash)) return;
      if (!history.state?.devices && location.hash === devicesHash(address)) go({}, "replace");
      else setEntry(readVisit());
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, [entry, core, revision, hidden]);
  return { address, go, returning: !!core && saved?.core === core };
}
