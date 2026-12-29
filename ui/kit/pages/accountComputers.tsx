import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Account, DevicesReply, LinkStatus } from "../api";
import { DEVICES_CHANGED, LINK_CHANGED } from "../api/devices";
import { Button } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { forgetOnInteraction } from "../scroll";
import { strings } from "../strings";
import { useCoreEvents, useKit, useLoad } from "../ui";
import { sharingFor, sharingNote } from "./accountSharing";
import { devicesHash, HOME, shownNames } from "./computers";
import { homeName, recipientSummary, selectsAccount } from "./devices.helpers";
import { ruleOf } from "./whoMayUse.helpers";

const t = strings("accountComputers", {
  title: "Linked computers",
  last: {
    one: "1 computer has no other account from home.",
    other: "{count} computers have no other account from home.",
  },
  delay: "Offline computers may keep access until they reconnect or it expires.",
  group: "{name} group",
  online: "Online",
  offline: "Offline",
  connecting: "Connecting…",
  report: "Last report · {state}",
  old: "Update pluxy to share this account",
  config: "Accounts in the settings file stay on this computer.",
  failed: "Could not check account sharing.",
  retry: "Try again",
  more: "Show all {count} computers",
  moreUsed: "Show all {count} computers with requests",
  managed: "Managed on your home {home}.",
  connected: "Managed on your home {home} · {state}",
  home: "Managed on your home.",
  there: "Sign in again, edit or remove it there. You can turn it off or on here.",
});

export function LastShared({ accounts, all }: { accounts: readonly Account[]; all?: readonly Account[] }) {
  const { api } = useKit();
  const read = useLoad("devices", api.devices);
  useCoreEvents([DEVICES_CHANGED, "account.changed"], read.reload);
  const data = read.phase === "ready" ? read.data : undefined;
  if (!data?.accounts || !data.devices) return null;
  const ids = new Set(accounts.map((a) => a.id));
  const rules = new Map(all?.map((a) => [a.id, ruleOf(a).kind]));
  const affected = data.devices.filter((d) => {
    let shared = data.accounts.filter((a) => a.lent && selectsAccount(d, a.id));
    if (d.held_back?.accounts) {
      if (shared.some((a) => !rules.has(a.id))) return false;
      shared = shared.filter((a) => rules.get(a.id) === "every");
    }
    return shared.length && shared.every((a) => ids.has(a.id));
  });
  return affected.length ? (
    <div role="status" class="last-shared">
      {t("last", { count: affected.length })} {affected.some((d) => d.online === false) && t("delay")}
    </div>
  ) : null;
}

export function useAccountNetwork(account: Account) {
  const { api } = useKit();
  const home = account.source === "home";
  const read = useLoad<DevicesReply | LinkStatus>(
    home ? "link" : "devices",
    home ? api.linkStatus : api.devices,
  );
  useCoreEvents([home ? LINK_CHANGED : DEVICES_CHANGED], read.reload);
  const data = read.phase === "ready" ? read.data : undefined;
  return {
    link: data && "state" in data && data.state === "linked" ? data : undefined,
    sharing: data && "devices" in data ? data : undefined,
    failed: read.phase === "failed",
    reload: read.reload,
  };
}

export function ManagedOnHome({ data, compact = false }: { data?: LinkStatus; compact?: boolean }) {
  const home = usePrivacy().id(homeName(data?.home));
  return (
    <p class="muted account-managed" data-part="account-managed">
      <a href={devicesHash({ pick: HOME })}>
        {home && data?.connection
          ? t("connected", { home, state: t(data.connection) })
          : home
            ? t("managed", { home })
            : t("home")}
        <Icon name="chevron" size={13} />
      </a>
      {!compact && <span>{t("there")}</span>}
    </p>
  );
}

const PREVIEW = 4;

export const isComputerId = (id: string) => /^[0-9a-f]{32}$/.test(id);

export function useComputerList(kind: "linked" | "used", ids: string[]) {
  const saved = history.state?.accountComputers;
  const [all, setAll] = useState(saved?.[kind] === true);
  const ref = useRef<HTMLElement>(null);
  const focus = useRef<string | undefined>(
    saved?.kind === kind && typeof saved.id === "string" ? saved.id : undefined,
  );
  useLayoutEffect(() => {
    if (focus.current === undefined || !ref.current) return;
    const index = ids.indexOf(focus.current);
    if (index >= PREVIEW && !all) {
      setAll(true);
      return;
    }
    focus.current = undefined;
    if (!document.activeElement?.matches("body,h1,.dpane")) return;
    const row = ref.current.querySelectorAll<HTMLAnchorElement>("li > a")[index];
    (row ?? ref.current).focus();
  });
  const remember = (expanded: boolean, id?: string) => {
    const state = history.state;
    const accountComputers = { ...state?.accountComputers, kind, id, [kind]: expanded };
    history.replaceState({ ...state, accountComputers }, "");
  };
  useLayoutEffect(() => {
    if (saved?.kind !== kind || saved.id === undefined) return;
    return forgetOnInteraction(() => {
      const current = history.state?.accountComputers;
      if (current?.kind === kind && current.id === saved.id) remember(all);
    });
  }, [kind, all, saved?.id]);
  const expand = () => {
    remember(true);
    focus.current = ids[PREVIEW];
    setAll(true);
  };
  return {
    ref,
    leave: (id: string) => remember(all, id && !isComputerId(id) ? undefined : id),
    limit: all ? ids.length : PREVIEW,
    more: !all && ids.length > PREVIEW && (
      <Button
        variant="ghost"
        size="small"
        icon="chevronDown"
        onClick={expand}
        label={kind === "used" ? t("moreUsed", { count: ids.length }) : undefined}
      >
        {t("more", { count: ids.length })}
      </Button>
    ),
  };
}

export function AccountComputers({
  account: a,
  read,
  compact = false,
}: {
  account: Account;
  read: ReturnType<typeof useAccountNetwork>;
  compact?: boolean;
}) {
  const p = usePrivacy();
  const devices = read.sharing?.devices;
  const list = useComputerList("linked", devices?.map((d) => d.id) ?? []);
  if (read.failed)
    return (
      <p class="dpane-quiet" role="status">
        {t("failed")}{" "}
        <Button variant="ghost" size="small" onClick={read.reload}>
          {t("retry")}
        </Button>
      </p>
    );
  if (!devices?.length) return null;
  if (a.source === "config") return <p class="dpane-quiet">{t("config")}</p>;
  const loan = read.sharing?.accounts?.find((r) => r.id === a.id);
  const note = sharingNote(a, loan, p.on);
  const names = shownNames(devices, p);
  const rows = devices.slice(0, list.limit);
  const Heading = compact ? "h3" : "h2";
  return (
    <section
      ref={list.ref}
      tabIndex={-1}
      class={compact ? "dpane-section" : "account-section"}
      aria-label={t("title")}
    >
      <header class="account-section-head">
        <Heading>{t("title")}</Heading>
        <span class="dpane-total">{recipientSummary(devices, a.id)}</span>
      </header>
      {note && <p class="dpane-quiet">{note}</p>}
      <ul class={compact ? "account-computers" : "account-computers account-card"}>
        {rows.map((d) => {
          const { selected, choice, shared, held, report } = sharingFor(d, a, loan);
          return (
            <li key={d.id}>
              <a href={devicesHash({ pick: d.id })} onClick={() => list.leave(d.id)}>
                <Icon name="computer" size={16} />
                <span>
                  {names.get(d.id)}
                  <span class="dpane-quiet dnet-is" data-state={d.online ? "online" : "offline"}>
                    <i class="dnet-state" aria-hidden="true" />
                    {t(d.online ? "online" : "offline")}
                    {d.group && ` · ${t("group", { name: p.id(d.group) })}`}
                  </span>
                </span>
                <span class="account-selection" data-selected={selected || undefined}>
                  {choice}
                  {held && <span class="device-failed">{t("old")}</span>}
                  {shared && (
                    <span class={report.warn ? "device-failed" : "dpane-quiet"}>
                      {report.when
                        ? `${report.when} · ${report.text}`
                        : report.at
                          ? t("report", { state: report.text })
                          : report.text}
                    </span>
                  )}
                </span>
                <Icon name="chevron" size={14} />
              </a>
            </li>
          );
        })}
      </ul>
      {list.more}
    </section>
  );
}
