import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { api } from "./api";
import { LINK_CHANGED, type LinkStatus } from "./api/devices";
import type { EventHub } from "./events";
import type { Host } from "./host";
import { homeName, linkingNow } from "./pages/devices.helpers";
import { type Privacy, privacyMasks } from "./privacy";
import type { CoreState, CoreStatus } from "./sidebar";
import { strings } from "./strings";
import { usePoll } from "./ui";

const t = strings("homeLink", {
  deviceOf: "Device of {home}",
  linking: "Linking to a home",
  noAnswerYet: "Waiting",
  waitingFor: "Asked {home} to link",
  approveThere: "Approve it there",
  online: "Online",
  connecting: "Connecting…",
  offline: "Offline",
  unknown: "Unknown",
  away: "Home offline. Existing sign-ins may still work.",
  retrying: "Reconnecting to home. Existing sign-ins may still work.",
});

export const DEVICES_ADDRESS = "#/devices";
export const LINK_FORM_QUERY = "link";
export const LINK_FORM_ADDRESS = `${DEVICES_ADDRESS}?${LINK_FORM_QUERY}`;

export const linkFormAsked = (hash: string): boolean =>
  new URLSearchParams(hash.split("?")[1] ?? "").has(LINK_FORM_QUERY);

export function forgetLinkForm() {
  const at = location.hash.indexOf("?");
  if (at < 0) return;
  const query = new URLSearchParams(location.hash.slice(at + 1));
  query.delete(LINK_FORM_QUERY);
  const rest = query.toString();
  history.replaceState(null, "", `${location.hash.slice(0, at)}${rest ? `?${rest}` : ""}`);
}

export function homePanel(address: string): string {
  const base = /^https?:\/\//i.test(address) ? address : `http://${address}`;
  return `${base.replace(/\/+$/, "")}/panel/`;
}

export function homeLinkStatus(
  link: LinkStatus | undefined,
  p: Privacy = privacyMasks(false),
): CoreStatus | undefined {
  if (link && linkingNow(link))
    return { state: "unknown", word: t("linking"), where: t("noAnswerYet"), href: DEVICES_ADDRESS };
  if (!link || link.state === "none") return undefined;
  const home = homeName(link.home);
  if (link.state === "waiting")
    return {
      state: "unknown",
      word: t("waitingFor", { home: p.id(home) }),
      where: t("approveThere"),
      href: DEVICES_ADDRESS,
    };
  const connection = link.connection ?? "unknown";
  const state: CoreState =
    connection === "online" ? "running" : connection === "offline" ? "down" : "unknown";
  return {
    state,
    word: t("deviceOf", { home: p.id(home) }),
    where: t(connection),
    trouble:
      connection === "offline"
        ? t("away")
        : connection === "connecting" && link.last_error
          ? t("retrying")
          : undefined,
    address: link.home?.address,
    href: DEVICES_ADDRESS,
    home: link.home?.address
      ? { id: link.home.core_id, name: home, panel: homePanel(link.home.address) }
      : undefined,
  };
}

const POLL_MS = 15_000;

export function useHomeLink(host: Host, events: EventHub, signedIn: boolean): LinkStatus | undefined {
  const [link, setLink] = useState<LinkStatus>();
  const [following, setFollowing] = useState(false);
  const asked = useRef(0);
  const read = useCallback(async () => {
    const n = ++asked.current;
    const r = await api(host).linkStatus();
    if (n === asked.current) setLink(r.status === 200 ? r.body : undefined);
  }, [host]);
  useEffect(() => {
    if (!signedIn) {
      asked.current++;
      setLink(undefined);
      return;
    }
    void read();
    return events.subscribe([LINK_CHANGED], () => void read(), setFollowing);
  }, [signedIn, events, read]);
  usePoll(read, POLL_MS, signedIn && !following);
  return link;
}
