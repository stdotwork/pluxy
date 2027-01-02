import { useEffect, useMemo, useRef } from "preact/hooks";
import type { Account } from "../api/accounts";
import type { DevicesReply } from "../api/devices";
import { Button, Search, SegmentedControl, Select } from "../base";
import { Info } from "../base/info";
import { Icon } from "../icons";
import { accountHref, accountName, providerName } from "../parts";
import { isQuotaOnly, quotaOnlyWord } from "../parts/quotaOnly";
import { type Privacy, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Time } from "../time";
import { sharingFor, sharingNote } from "./accountSharing";
import type { Computer } from "./computers";
import { groupNames } from "./deviceAccess";
import { recipientSummary } from "./devices.helpers";
import { StateLine } from "./devicesMap";
import { type SharingView, sharingFilters } from "./devicesVisit";

const t = strings("deviceSharingView", {
  account: "Account",
  open: "Open account",
  compare: "Compare accounts",
  back: "Back to account",
  more: "{names} +{count} more",
  off: "Turned off",
  unavailable: "Not shared",
  unknown: "Sharing unknown",
  previousPage: "Previous accounts",
  nextPage: "Next accounts",
  range: "{start}–{end} of {total} accounts",
  gone: "The selected account is no longer available.",
  choose: "Choose another account",
  title: "Account sharing",
  find: "Find a computer or group",
  show: "Show computers",
  all: "All",
  ready: "Reported ready",
  check: "To check",
  excluded: "Not selected",
  computer: "Computer",
  selection: "Selection",
  home: "From home",
  report: "Last report",
  previous: "Previously · {state}",
  about: "How sharing is counted",
  counts:
    "Reported ready requires a shared account that can take requests and a complete report from this connection. Health OK means the computer didn’t say whether the account only shows quota. Check Accounts on that computer. Each computer’s routing decides when to use the account. To check lists the other selected computers. Offline computers can keep access until they reconnect or the sign-in expires.",
  group: "{name} group",
  noMatch: "No computer matches.",
  reset: "Show all",
  loading: "Reading accounts…",
  failed: "Could not read accounts.",
  stale: "Showing the last known choices and reports.",
  empty: "Add an account on your home to share it.",
  accounts: "Open Accounts",
});

function accountOptions(accounts: Account[], p: Privacy) {
  const counts = new Map<string, number>();
  const options = accounts.map((a) => {
    const label = `${p.id(accountName(a))} · ${providerName(a.extension)}`;
    counts.set(label, (counts.get(label) ?? 0) + 1);
    return { account: a, value: a.id, label };
  });
  return options.map(({ account, value, label }, i) => ({
    account,
    value,
    label: counts.get(label) === 1 ? label : `${label} · ${p.on ? i + 1 : value}`,
  }));
}

const pageSize = 10;
const nameLimit = 5;
type SharingResult = Exclude<SharingView["filter"], "all">;

function ComparisonRow(props: {
  label: string;
  reason?: string;
  matches: { kind: SharingResult; c: Computer }[];
  open: () => void;
}) {
  return (
    <li>
      <button type="button" class="dlist-row dshare-columns dcompare" onClick={props.open}>
        <span class="dlist-identity">
          <strong>{props.label}</strong>
          {props.reason && <span class="dlist-access">{props.reason}</span>}
        </span>
        {(["ready", "check", "excluded"] as const).map((kind) => {
          const list = props.matches.filter((r) => r.kind === kind);
          const names = list
            .slice(0, nameLimit)
            .map((r) => r.c.shown)
            .join(", ");
          return (
            <span key={kind} class="dlist-identity">
              <span class="dshare-label">{t(kind)} </span>
              <span class="dcompare-computers">
                <b class="dcompare-count" data-result={list.length ? kind : "excluded"}>
                  {list.length}
                </b>
                {kind !== "excluded" && list.length > 0 && (
                  <span>
                    {" "}
                    {list.length > nameLimit ? t("more", { names, count: list.length - nameLimit }) : names}
                  </span>
                )}
              </span>
            </span>
          );
        })}
        <Icon name="chevron" size={14} />
      </button>
    </li>
  );
}

export function DeviceSharing(props: {
  accounts?: Account[];
  devices: DevicesReply;
  computers: Computer[];
  stale: boolean;
  view: SharingView;
  show: (view: SharingView, accountTop?: number) => void;
  pick?: string;
  onPick: (id: string | undefined) => void;
}) {
  const p = usePrivacy();
  const heading = useRef<HTMLHeadingElement>(null);
  const { filter, search, account: selected } = props.view;
  const accounts = useMemo(() => props.accounts?.filter((a) => a.source === "login") ?? [], [props.accounts]);
  const options = useMemo(() => accountOptions(accounts, p), [accounts, p]);
  const account = selected === undefined ? accounts[0] : accounts.find((a) => a.id === selected);
  useEffect(() => {
    if (account && !selected) props.show({ ...props.view, account: account.id });
  }, [account?.id, selected]);
  if (!accounts.length)
    return (
      <p class="dnet-caption">
        {!props.accounts ? t(props.stale ? "failed" : "loading") : t("empty")}{" "}
        <a href="#/accounts">{t("accounts")}</a>
      </p>
    );

  const comparing = props.view.comparePage !== undefined;
  const currentPage = account ? Math.floor(accounts.indexOf(account) / pageSize) : 0;
  const page = Math.min(props.view.comparePage ?? 0, Math.floor((accounts.length - 1) / pageSize));
  const start = page * pageSize;
  const compare = (comparePage?: number) => props.show({ ...props.view, comparePage });
  const header = (
    <header class="dlist-head">
      <h2 ref={heading} tabIndex={-1}>
        {t("title")}
      </h2>
      {(comparing || accounts.length > 1) && (
        <Button size="small" onClick={() => compare(comparing ? undefined : currentPage)}>
          {t(comparing ? "back" : "compare")}
        </Button>
      )}
      {!comparing && (
        <>
          <Select
            label={t("account")}
            value={account?.id ?? ""}
            options={account ? options : [{ value: "", label: t("choose"), disabled: true }, ...options]}
            onChange={(account) => props.show({ account, filter: "all", search: "" })}
          />
          {account && (
            <a
              href={accountHref(account.id)}
              onClick={(event) => props.show(props.view, event.currentTarget.getBoundingClientRect().top)}
            >
              {t("open")} <Icon name="arrowUpRight" size={13} />
            </a>
          )}
        </>
      )}
    </header>
  );
  const { devices } = props;
  const group = groupNames(
    devices.devices.flatMap((d) => d.group ?? []),
    p,
  );
  const query = search.trim().toLowerCase();
  const computers = props.computers.flatMap((c) => {
    const d = c.device;
    if (!d) return [];
    const name = d.group && group(d.group);
    if (query && !c.shown.toLowerCase().includes(query) && !name?.toLowerCase().includes(query)) return [];
    return [{ c, d, name }];
  });
  function results(account: Account) {
    const loan = devices.accounts.find((a) => a.id === account.id);
    const matches = computers.map(({ c, d, name }) => {
      const sharing = sharingFor(d, account, loan);
      const ready = !props.stale && sharing.shared && !isQuotaOnly(account) && sharing.report.ready;
      const kind: SharingResult = !sharing.selected ? "excluded" : ready ? "ready" : "check";
      return { c, name, ...sharing, kind };
    });
    return { loan, matches };
  }
  const find = (
    <Search label={t("find")} value={search} onInput={(search) => props.show({ ...props.view, search })} />
  );
  const info = <Info label={t("about")}>{t("counts")}</Info>;
  if (comparing)
    return (
      <section class="dlist dshare" aria-label={t("title")}>
        {header}
        <div class="dlist-head dcompare-tools">
          {find}
          {info}
          {accounts.length > pageSize && (
            <>
              <Button
                size="small"
                icon="chevronLeft"
                label={t("previousPage")}
                disabled={!page}
                onClick={() => compare(page - 1)}
              />
              <span class="dlist-access" role="status">
                {t("range", {
                  start: start + 1,
                  end: Math.min(start + pageSize, accounts.length),
                  total: accounts.length,
                })}
              </span>
              <Button
                size="small"
                disabled={start + pageSize >= accounts.length}
                onClick={() => compare(page + 1)}
                icon="chevron"
                label={t("nextPage")}
              />
            </>
          )}
        </div>
        {props.stale && (
          <p class="dnet-caption" role="status">
            {t("stale")}
          </p>
        )}
        {!computers.length ? (
          <p class="dlist-none">{t("noMatch")}</p>
        ) : (
          <>
            <div class="dshare-columns dcompare dlist-access" aria-hidden="true">
              <span>{t("account")}</span>
              <span>{t("ready")}</span>
              <span>{t("check")}</span>
              <span>{t("excluded")}</span>
            </div>
            <ul class="dlist-rows">
              {options.slice(start, start + pageSize).map(({ account: a, label }) => {
                const { loan, matches } = results(a);
                const blocked = a.disabled
                  ? t("off")
                  : !loan
                    ? t("unknown")
                    : !loan.lent
                      ? t("unavailable")
                      : isQuotaOnly(a)
                        ? quotaOnlyWord()
                        : undefined;
                return (
                  <ComparisonRow
                    key={a.id}
                    label={label}
                    reason={blocked}
                    matches={matches}
                    open={() => {
                      heading.current?.focus();
                      props.show({ account: a.id, filter: "all", search });
                    }}
                  />
                );
              })}
            </ul>
          </>
        )}
      </section>
    );
  if (!account)
    return (
      <section class="dlist dshare" aria-label={t("title")}>
        {header}
        <p class="dnet-caption" role="status">
          {t("gone")}
        </p>
      </section>
    );

  const { matches, loan } = results(account);
  const note = sharingNote(account, loan, p.on);
  const rows = matches.filter((r) => filter === "all" || r.kind === filter);
  return (
    <section class="dlist dshare" aria-label={t("title")}>
      {header}
      <p class="dnet-caption" role="status">
        {recipientSummary(devices.devices, account.id)} {info}
        {note && ` · ${note}`} {props.stale && t("stale")}
      </p>
      <div class="dlist-head">
        {find}
        <SegmentedControl
          label={t("show")}
          value={filter}
          choices={sharingFilters.map((value) => ({
            value,
            label: `${t(value)} ${value === "all" ? matches.length : matches.filter((r) => r.kind === value).length}`,
          }))}
          onChange={(filter) => props.show({ ...props.view, filter })}
        />
      </div>
      {rows.length ? (
        <>
          <div class="dshare-columns dlist-access" aria-hidden="true">
            <span>{t("computer")}</span>
            <span>{t("selection")}</span>
            <span>{t("home")}</span>
            <span>{t("report")}</span>
          </div>
          <ul class="dlist-rows">
            {rows.map(({ c, name, choice, home, report, kind }) => (
              <li key={c.id}>
                <button
                  type="button"
                  class="dlist-row dshare-columns"
                  aria-pressed={c.id === props.pick}
                  data-computer={c.id}
                  onClick={() => props.onPick(c.id === props.pick ? undefined : c.id)}
                >
                  <span class="dlist-identity">
                    <strong>{c.shown}</strong>
                    <span class="dlist-access dnet-is" data-state={c.state}>
                      <i class="dnet-state" aria-hidden="true" />
                      <StateLine computer={c} />
                    </span>
                  </span>
                  <span class="dlist-identity">
                    <span class="dshare-label">{t("selection")}</span>
                    {choice}
                    {name && <span class="dlist-access">{t("group", { name })}</span>}
                  </span>
                  <span class="dlist-identity">
                    <span class="dshare-label">{t("home")}</span>
                    {home}
                  </span>
                  <span class="dlist-identity">
                    <span class="dshare-label">{t("report")}</span>
                    <span data-result={kind}>
                      {report.when ||
                        (kind !== "ready" && report.ready
                          ? t("previous", { state: report.text })
                          : report.text)}
                    </span>
                    {(report.when || report.at) && (
                      <span class="dlist-access">
                        {report.when && report.text}
                        {report.when && report.at && " · "}
                        {report.at && <Time value={report.at} />}
                      </span>
                    )}
                  </span>
                  <Icon name="chevron" size={14} />
                </button>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p class="dlist-none">
          {t("noMatch")}{" "}
          <button
            class="link"
            type="button"
            onClick={() => props.show({ ...props.view, filter: "all", search: "" })}
          >
            {t("reset")}
          </button>
        </p>
      )}
    </section>
  );
}
