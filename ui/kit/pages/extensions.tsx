import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import type { Account, Package, Registry, Status, UI, UIExtension, UpdatesReply } from "../api";
import { problem } from "../api";
import { usePageFrame } from "../appFrame";
import { Button, clockText, Empty, Search, StateChip, Tabs } from "../base";
import { Info } from "../base/info";
import { useExtensionActions } from "../extensions/actions";
import { AddFromDialog } from "../extensions/addFrom";
import {
  catalog,
  type Entry,
  matches,
  PURPOSES,
  type Purpose,
  type PurposeGroup,
  purposeGroups,
  purposeLabel,
  shownOn,
  slotLabel,
  updatesOf,
} from "../extensions/catalog";
import { useInstaller } from "../extensions/consent";
import { ExtMark, memoryText, PurposeHead, runOf, TrustBadge } from "../extensions/look";
import { Icon } from "../icons";
import { StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { Notice, PageHead, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { RoundNotice, useRound } from "./accounts";
import { Panel } from "./detailPane";
import { copyOf, ExtensionPanel } from "./extension";

const t = strings("extensions", {
  title: "Extensions",
  add: "Add from a link, folder or file",
  safeMode: "pluxy was started in safe mode, so no extension runs. Start pluxy again normally to leave it.",
  loading: "Reading extensions…",
  couldNotLoad: "Could not read the installed extensions",
  tryAgain: "Try again",
  find: "Find an extension",
  views: "Which extensions",
  all: "All",
  installed: "Installed",
  available: "Not installed",
  installedCount: "{count} installed",
  runningCount: "{count} running",
  memory: "{memory} of memory",
  memoryWhy:
    "An extension starts by itself when it is needed. The memory is what the running ones use now, on top of the {own} pluxy uses.",
  memoryWhyShort:
    "An extension starts by itself when it is needed. The memory is what the running ones use now.",
  memoryAbout: "About running extensions",
  updates: { one: "1 update", other: "{count} updates" },
  updateAll: "Update all",
  updateOne: "Update",
  updatedMany: { one: "1 extension is updated", other: "{count} extensions are updated" },
  updatedUndo: "Undo goes back to the versions you had.",
  undoSaid: "Going back to the earlier {id}",
  updateFailed: "Could not update {name}: {reason}",
  updateItem: "{name} {version}",
  checked: "Checked {time}",
  checkNow: "Check for updates",
  checking: "Checking…",
  checkFailed: "Could not check for updates: {reason}",
  checkIncomplete: {
    one: "Could not check {count} update source",
    other: "Could not check {count} update sources",
  },
  updateTo: "Update to {version}",
  updateName: "Update {name} to {version}",
  install: "Install",
  installName: "Install {name}",
  failed: "That did not work: {reason}",
  noneRunsHere: "Not for this computer",
  power: "{name} is on",
  "how.on": "Shows on",
  "how.pick": "Pick it in",
  accounts: { one: "1 account", other: "{count} accounts" },
  addAccount: "Add an account",
  version: "Version",
  fromHome: "From your home",
  slotFilter: "Shown on {place}",
  dropFilter: "Show every extension",
  noMatch: 'No extension matches "{search}".',
  noMatchFilter: "No extension here.",
  reset: "Show all",
  showMore: { one: "Show 1 more", other: "Show {count} more" },
  openTools: "Open Tools",
  more: "More extensions",
  listsRead: { one: "pluxy reads 1 list: {names}.", other: "pluxy reads {count} lists: {names}." },
  noLists: "pluxy reads no extension lists.",
  moreLine: "You can also add one from a link, a folder or a file.",
  listFailed: "Could not read the list {name}: {error}",
  listsFailed: "Could not read the extension lists: {error}",
  gone: "No extension called {id}",
  goneLine: "It is not installed, and no list pluxy reads offers it.",
  goneUnread: "It is not installed, and a list that may offer it could not be read.",
  readAgain: "Read the lists again",
  back: "All extensions",
});

const POLL_MS = 5_000;
const MEMORY_MS = 10_000;
const MOST_OFFERED = 8;
const OFFERED_FIRST = 6;

type Show = "all" | "installed" | "available";

export interface ExtensionsAddress {
  show: Show;
  query: string;
  slot?: string;
  purpose?: Purpose;
  pick?: string;
}

const OLD_KINDS: Readonly<Record<string, Purpose>> = {
  services: "providers",
  themes: "look",
  tools: "tools",
};

const isShow = (s: string | null): s is Show => s === "installed" || s === "available";

function pickedIn(path: string): string | undefined {
  if (!path.startsWith("extensions/")) return undefined;
  const rest = path.slice("extensions/".length);
  try {
    return rest.split("/").map(decodeURIComponent).join("/") || undefined;
  } catch {
    return rest;
  }
}

export function extensionsAddress(hash: string): ExtensionsAddress {
  const [path = "", query = ""] = hash.replace(/^#\/?/, "").split("?");
  const q = new URLSearchParams(query);
  const show = q.get("show");
  return {
    show: isShow(show) ? show : q.get("view") === "add" ? "available" : "all",
    query: q.get("q") ?? "",
    slot: q.get("slot") || undefined,
    purpose: PURPOSES.find((p) => p === (q.get("for") ?? OLD_KINDS[q.get("kind") ?? ""])),
    pick: pickedIn(path),
  };
}

export const entryHref = (id: string) => `#/extensions/${id.split("/").map(encodeURIComponent).join("/")}`;

export function extensionsHash(a: ExtensionsAddress): string {
  const q = new URLSearchParams();
  if (a.show !== "all") q.set("show", a.show);
  if (a.query) q.set("q", a.query);
  if (a.slot) q.set("slot", a.slot);
  if (a.purpose) q.set("for", a.purpose);
  const s = q.toString();
  return `${a.pick ? entryHref(a.pick) : "#/extensions"}${s ? `?${s}` : ""}`;
}

function useAddress(): [ExtensionsAddress, (a: ExtensionsAddress) => void] {
  const [address, setAddress] = useState(() => extensionsAddress(location.hash));
  useEffect(() => {
    const read = () => {
      if (/^#\/?extensions([/?]|$)/.test(location.hash)) setAddress(extensionsAddress(location.hash));
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  const change = (a: ExtensionsAddress) => {
    setAddress(a);
    history.replaceState(history.state, "", extensionsHash(a));
  };
  return [address, change];
}

interface RowProps {
  entry: Entry;
  address: ExtensionsAddress;
  reload: () => void;
}

function RowMain(props: { entry: Entry; address: ExtensionsAddress; children?: ComponentChildren }) {
  const e = props.entry;
  return (
    <a
      class="ext-row-main"
      href={extensionsHash({ ...props.address, pick: e.id })}
      aria-current={props.address.pick === e.id ? "true" : undefined}
      title={e.summary || e.title}
    >
      <ExtMark entry={e} />
      <span class="ext-row-text">
        <span class="ext-row-title">
          <span class="ext-row-name">{e.title}</span>
          {props.children}
        </span>
        {e.summary && <span class="ext-row-summary">{e.summary}</span>}
      </span>
    </a>
  );
}

function Places(props: { entry: Entry; accounts?: number; pages: UIExtension["pages"] }) {
  const e = props.entry;
  const places = shownOn(e);
  const asksAccount = e.kinds.includes("provider") && props.accounts === 0 && e.installed?.enabled;
  return (
    <span class="ext-row-places">
      {(props.accounts ?? 0) > 0 && <a href="#/accounts">{t("accounts", { count: props.accounts ?? 0 })}</a>}
      {asksAccount && (
        <a class="ext-row-next" href={`#/add-account?provider=${encodeURIComponent(e.id)}`}>
          {t("addAccount")}
        </a>
      )}
      {props.pages.map((page) => (
        <a key={page.id} href={`#/ext/${e.id}/${page.id}`}>
          {page.title}
        </a>
      ))}
      {(["pick", "on", "works"] as const).map((how) => {
        const own = places.filter((place) => place.how === how);
        if (own.length === 0) return null;
        return (
          <span key={how}>
            {how !== "works" && t(`how.${how}`)}
            {own.map((place) =>
              place.href ? (
                <a key={place.label} href={place.href}>
                  {place.label}
                </a>
              ) : (
                <span key={place.label}>{place.label}</span>
              ),
            )}
          </span>
        );
      })}
    </span>
  );
}

function InstalledRow(props: RowProps & { accounts?: number; status?: Status; views?: UIExtension }) {
  const e = props.entry;
  const p = e.installed;
  const priv = usePrivacy();
  const actions = useExtensionActions(e, props.reload);
  if (!p) return null;
  const run = runOf(e, copyOf(e, props.status));
  const on = actions.doing === "power" ? !p.enabled : p.enabled;
  return (
    <li
      class="ext-row"
      data-part="ext-row"
      data-package={e.id}
      data-tier={e.trust.tier}
      data-state={p.state}
      data-picked={props.address.pick === e.id ? "" : undefined}
    >
      <RowMain entry={e} address={props.address}>
        {e.trust.tier !== "bundled" && <TrustBadge trust={e.trust} />}
      </RowMain>
      <Places entry={e} accounts={props.accounts} pages={p.enabled ? (props.views?.pages ?? []) : []} />
      <span class="ext-row-run" data-part="ext-run" title={run?.why}>
        {run && <StateChip tone={run.tone}>{run.word}</StateChip>}
        {run?.memory !== undefined && <span class="ext-memory-figure">{memoryText(run.memory)}</span>}
      </span>
      <span class="ext-row-version">
        {p.update && !p.pinned && !p.home ? (
          <Button
            size="small"
            variant="primary"
            busy={actions.doing === "update"}
            disabled={actions.busy}
            label={t("updateName", { name: e.title, version: p.update })}
            onClick={() => actions.install("update")}
          >
            {t("updateTo", { version: p.update })}
          </Button>
        ) : (
          <span title={t("version")}>{p.version}</span>
        )}
      </span>
      <span class="ext-row-end">
        {p.home ? (
          <span class="ext-row-note">{t("fromHome")}</span>
        ) : (
          !p.revoked && (
            <label class="switch b-switch">
              <input
                type="checkbox"
                role="switch"
                checked={on}
                aria-checked={on}
                aria-label={t("power", { name: e.title })}
                aria-busy={actions.doing === "power" ? "true" : undefined}
                disabled={actions.busy}
                onChange={(ev) => void actions.power(ev.currentTarget.checked)}
              />
              <span class="track" data-slot="switch" aria-hidden="true" />
            </label>
          )
        )}
      </span>
      {actions.error && (
        <p class="ext-row-error" role="alert">
          {t("failed", { reason: priv.text(actions.error) })}
        </p>
      )}
      {actions.dialog}
    </li>
  );
}

function OfferedRow(props: RowProps) {
  const e = props.entry;
  const priv = usePrivacy();
  const actions = useExtensionActions(e, props.reload);
  return (
    <li
      class="ext-offer"
      data-part="ext-row"
      data-package={e.id}
      data-tier={e.trust.tier}
      data-state="available"
      data-picked={props.address.pick === e.id ? "" : undefined}
    >
      <RowMain entry={e} address={props.address}>
        {e.trust.tier !== "bundled" && <span class="ext-row-by">{e.publisher}</span>}
      </RowMain>
      <span class="ext-offer-foot">
        <TrustBadge trust={e.trust} />
        {e.offer?.newest ? (
          <Button
            size="small"
            icon="download"
            busy={actions.doing === "install"}
            disabled={actions.busy}
            label={t("installName", { name: e.title })}
            onClick={() => actions.install("install")}
          >
            {t("install")}
          </Button>
        ) : (
          <span class="ext-row-note">{t("noneRunsHere")}</span>
        )}
      </span>
      {actions.error && (
        <p class="ext-row-error" role="alert">
          {t("failed", { reason: priv.text(actions.error) })}
        </p>
      )}
      {actions.dialog}
    </li>
  );
}

function PurposeSection(props: {
  group: PurposeGroup;
  whole: boolean;
  address: ExtensionsAddress;
  accounts?: readonly Account[];
  status?: Status;
  views?: readonly UIExtension[];
  reload: () => void;
}) {
  const { purpose, installed, available } = props.group;
  const [open, setOpen] = useState(false);
  const first = purpose === "tools" ? 0 : available.length > MOST_OFFERED ? OFFERED_FIRST : available.length;
  const offered = open || props.whole ? available : available.slice(0, first);
  const left = available.length - offered.length;
  const id = `ext-purpose-${purpose}`;
  const counts = (e: Entry) =>
    e.kinds.includes("provider") && props.accounts
      ? props.accounts.filter((a) => a.extension === e.id).length
      : undefined;
  return (
    <section class="ext-purpose" aria-labelledby={id} data-part="ext-purpose" data-purpose={purpose}>
      <PurposeHead purpose={purpose} headingId={id} />
      {installed.length > 0 && (
        <ul class="ext-rows">
          {installed.map((e) => (
            <InstalledRow
              key={e.id}
              entry={e}
              address={props.address}
              reload={props.reload}
              accounts={counts(e)}
              status={props.status}
              views={props.views?.find((v) => v.id === e.id && v.version === e.installed?.version)}
            />
          ))}
        </ul>
      )}
      {offered.length > 0 && (
        <ul class="ext-offers">
          {offered.map((e) => (
            <OfferedRow key={e.id} entry={e} address={props.address} reload={props.reload} />
          ))}
        </ul>
      )}
      {left > 0 && (
        <p class="ext-left">
          <Button size="small" variant="ghost" onClick={() => setOpen(true)}>
            {t("showMore", { count: left })}
          </Button>
          {purpose === "tools" && <a href="#/tools">{t("openTools")}</a>}
        </p>
      )}
    </section>
  );
}

function UpdatesBand(props: { entries: Entry[]; reload: () => void }) {
  const { api, toasts, unauthorized, extensionsChanged } = useKit();
  const { entries, reload } = props;
  const [busy, setBusy] = useState(false);
  const [errors, setErrors] = useState<string[]>([]);
  const settled = () => {
    extensionsChanged();
    reload();
  };
  const undo = async (ids: string[]) => {
    for (const id of ids) {
      const r = await api.rollbackPackage(id);
      if (r.status === 401) return unauthorized();
      const why = problem(r);
      const notice = why ?? r.body?.notice;
      if (notice)
        toasts?.show({
          kind: "note",
          tone: why ? "bad" : "warn",
          title: t("undoSaid", { id }),
          body: notice,
        });
    }
    settled();
  };
  const tell = (ids: string[]) => {
    if (ids.length > 0)
      toasts?.show({
        kind: "undo",
        title: t("updatedMany", { count: ids.length }),
        body: t("updatedUndo"),
        undo: () => void undo(ids),
      });
  };
  const installer = useInstaller((pkg) => {
    tell([pkg.id]);
    settled();
  });
  if (entries.length === 0) return null;
  const updateAll = async () => {
    setBusy(true);
    setErrors([]);
    const updated: string[] = [];
    const failed: string[] = [];
    let asked = false;
    for (const e of entries) {
      const r = await api.updatePackage(e.id);
      if (r.kind === "done") updated.push(e.id);
      else if (r.kind === "gate") {
        if (asked) continue;
        asked = true;
        installer.ask(
          { mode: "update", name: e.title, run: (consent) => api.updatePackage(e.id, consent) },
          r.gate,
        );
      } else if (r.reply.status === 401) return unauthorized();
      else failed.push(t("updateFailed", { name: e.title, reason: problem(r.reply) ?? "" }));
    }
    setBusy(false);
    setErrors(failed);
    tell(updated);
    settled();
  };
  return (
    <section class="ext-updates" aria-label={t("updates", { count: entries.length })} data-part="ext-updates">
      <Icon name="download" size={16} />
      <p>
        <strong>{t("updates", { count: entries.length })}</strong>{" "}
        <span>
          {entries
            .map((e) => t("updateItem", { name: e.title, version: e.installed?.update ?? "" }))
            .join(", ")}
        </span>
      </p>
      <Button
        size="small"
        variant="primary"
        busy={busy}
        disabled={busy || installer.busy}
        onClick={updateAll}
      >
        {entries.length === 1 ? t("updateOne") : t("updateAll")}
      </Button>
      {[...errors, ...(installer.error ? [installer.error] : [])].map((error) => (
        <p key={error} class="ext-row-error" role="alert">
          {error}
        </p>
      ))}
      {installer.dialog}
    </section>
  );
}

function CheckUpdates(props: { saved?: UpdatesReply; onChecked: () => void }) {
  const { api } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [manual, setManual] = useState<UpdatesReply>();
  const { saved } = props;
  const newer =
    manual?.checked_at &&
    (!saved?.checked_at || Date.parse(manual.checked_at) > Date.parse(saved.checked_at));
  const updates = newer ? manual : saved;
  const at = updates?.checked_at;
  const check = async () => {
    setBusy(true);
    setError(undefined);
    const r = await api.checkUpdates();
    setBusy(false);
    if (r.status === 200) setManual(r.body);
    else setError(r.error?.message ?? String(r.status));
    props.onChecked();
  };
  const failed = updates?.errors.length ?? 0;
  return (
    <span class="ext-check">
      {error ? (
        <span class="ext-row-error" role="alert">
          {t("checkFailed", { reason: error })}
        </span>
      ) : failed > 0 ? (
        <span role="status" title={updates?.errors.join("\n")}>
          <StateChip tone="warn">{t("checkIncomplete", { count: failed })}</StateChip>
        </span>
      ) : (
        at && (
          <span class="ext-checked" data-part="ext-checked">
            {t("checked", { time: clockText(Date.parse(at), Date.now()) })}
          </span>
        )
      )}
      <Button size="small" variant="ghost" icon="refresh" busy={busy} disabled={busy} onClick={check}>
        {busy ? t("checking") : t("checkNow")}
      </Button>
    </span>
  );
}

function Figures(props: { installed: readonly Package[]; status?: Status; children: ComponentChildren }) {
  const running = props.status?.extensions.filter((x) => x.pid) ?? [];
  const memory = running.reduce((sum, x) => sum + (x.memory_bytes ?? 0), 0);
  const own = props.status?.memory_bytes;
  return (
    <div class="ext-figures" data-part="ext-figures">
      <span>
        {rich(t("installedCount"), { count: <strong class="ext-count">{props.installed.length}</strong> })}
      </span>
      {props.status && (
        <span>{rich(t("runningCount"), { count: <strong class="ext-count">{running.length}</strong> })}</span>
      )}
      {memory > 0 && (
        <span>
          {rich(t("memory"), { memory: <strong class="ext-count">{memoryText(memory)}</strong> })}{" "}
          <Info label={t("memoryAbout")}>
            {own ? t("memoryWhy", { own: memoryText(own) }) : t("memoryWhyShort")}
          </Info>
        </span>
      )}
      {props.children}
    </div>
  );
}

function Gone(props: {
  id: string;
  reading: boolean;
  unread: boolean;
  retry: () => void;
  close: () => void;
}) {
  return (
    <Panel
      name={props.id}
      back={t("back")}
      close={props.close}
      head={
        <h2>
          <span>{props.reading ? t("loading") : props.unread ? props.id : t("gone", { id: props.id })}</span>
        </h2>
      }
    >
      {!props.reading && <p class="muted">{props.unread ? t("goneUnread") : t("goneLine")}</p>}
      {!props.reading && props.unread && (
        <Button size="small" icon="refresh" onClick={props.retry}>
          {t("readAgain")}
        </Button>
      )}
    </Panel>
  );
}

type Round = {
  packages: { packages: Package[] };
  updates: UpdatesReply;
};

const NO_PACKAGES: readonly Package[] = [];
const NO_LISTS: readonly Registry[] = [];

export function ExtensionsPage() {
  usePageRefresh();
  usePageFrame({ width: "full" });
  const { api } = useKit();
  const { reads, run, again } = useRound<Round>(
    { packages: api.packages, updates: api.updates },
    POLL_MS,
    false,
  );
  const running = useRound<{ status: Status }>({ status: api.status }, MEMORY_MS);
  const registries = useLoad("registries", api.registries);
  const accounts = useLoad<{ accounts: Account[] }>("accounts", () => api.accounts());
  const views = useLoad<UI>("extensionViews", api.ui);
  const [address, setAddress] = useAddress();
  const [adding, setAdding] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  const installed = reads.packages.data?.packages;
  const starting = installed?.some((p) => p.state === "starting") ?? false;
  const refresh = () => {
    void again();
    void running.again();
    views.reload();
  };
  const followed = useCoreEvents(["package.changed"], refresh);
  usePoll(run, POLL_MS, starting && !followed);
  const changed = () => {
    refresh();
    registries.reload();
    accounts.reload();
  };
  const lists = registries.data?.registries ?? NO_LISTS;
  const entries = useMemo(() => catalog(lists, installed ?? NO_PACKAGES), [lists, installed]);
  const status = running.reads.status.data;

  const ready = installed !== undefined && registries.phase !== "loading";
  const { pick } = address;
  useEffect(() => {
    if (ready && pick !== undefined)
      list.current?.querySelector("[data-picked]")?.scrollIntoView?.({ block: "nearest" });
  }, [ready, pick]);

  const pane = () => {
    if (reads.packages.phase === "failed" && !installed)
      return (
        <StatePane
          kind="failed"
          title={t("couldNotLoad")}
          details={reads.packages.error}
          primary={{ label: t("tryAgain"), onClick: run }}
        />
      );
    if (!installed) return <StatePane kind="loading" title={t("loading")} rows={6} />;

    const broken = lists.filter((r) => r.error);
    const unreadLists = registries.phase === "failed" || broken.length > 0;
    const query = address.query.trim();
    const found = entries.filter((e) => matches(e, address));
    const mine = found.filter((e) => e.installed);
    const offered = found.filter((e) => !e.installed);
    const shown = address.show === "installed" ? mine : address.show === "available" ? offered : found;
    const narrowed = query !== "" || address.slot !== undefined || address.purpose !== undefined;
    const picked = entries.find((e) => e.id === address.pick);
    const close = () => {
      const was = address.pick;
      location.hash = extensionsHash({ ...address, pick: undefined });
      requestAnimationFrame(() => {
        for (const row of list.current?.querySelectorAll<HTMLElement>("[data-package]") ?? [])
          if (row.dataset.package === was) row.querySelector("a")?.focus();
      });
    };
    return (
      <div class="ext-split" data-open={address.pick !== undefined ? "" : undefined}>
        <div class="ext-main" ref={list}>
          {status?.safe_mode && <Notice tone="warn">{t("safeMode")}</Notice>}
          <Figures installed={installed} status={status}>
            <CheckUpdates saved={reads.updates.data} onChecked={again} />
          </Figures>
          <UpdatesBand entries={updatesOf(entries)} reload={changed} />
          <div class="ext-tools">
            <Tabs
              label={t("views")}
              choices={[
                { value: "all", label: t("all"), count: found.length },
                { value: "installed", label: t("installed"), count: mine.length },
                { value: "available", label: t("available"), count: offered.length },
              ]}
              value={address.show}
              onChange={(show) => setAddress({ ...address, show })}
            />
            {(address.slot || address.purpose) && (
              <Button
                size="small"
                variant="secondary"
                icon="close"
                label={t("dropFilter")}
                onClick={() => setAddress({ ...address, slot: undefined, purpose: undefined })}
              >
                {address.purpose
                  ? purposeLabel(address.purpose)
                  : t("slotFilter", { place: slotLabel(address.slot ?? "") })}
              </Button>
            )}
            <Search
              label={t("find")}
              value={address.query}
              onInput={(q) => setAddress({ ...address, query: q })}
            />
          </div>
          {unreadLists && (
            <Notice tone="warn">
              {registries.phase === "failed"
                ? t("listsFailed", { error: registries.error ?? "" })
                : broken.map((r) => t("listFailed", { name: r.name, error: r.error ?? "" })).join(" ")}{" "}
              <Button size="small" icon="refresh" busy={registries.loading} onClick={registries.reload}>
                {t("tryAgain")}
              </Button>
            </Notice>
          )}
          {shown.length === 0 && registries.phase !== "loading" && (
            <Empty
              icon="search"
              question={query ? t("noMatch", { search: query }) : t("noMatchFilter")}
              sentence=""
              actions={
                <Button onClick={() => setAddress({ show: "all", query: "", pick: address.pick })}>
                  {t("reset")}
                </Button>
              }
            />
          )}
          {purposeGroups(shown).map((group) => (
            <PurposeSection
              key={group.purpose}
              group={group}
              whole={narrowed || address.show === "available"}
              address={address}
              accounts={accounts.data?.accounts}
              status={status}
              views={views.data?.extensions}
              reload={changed}
            />
          ))}
          {!narrowed && registries.phase === "ready" && (
            <section class="ext-elsewhere" aria-label={t("more")} data-part="ext-lists">
              <p>
                {lists.length > 0
                  ? t("listsRead", { count: lists.length, names: lists.map((r) => r.name).join(", ") })
                  : t("noLists")}{" "}
                {t("moreLine")}
              </p>
              <Button size="small" icon="plus" onClick={() => setAdding(true)}>
                {t("add")}
              </Button>
            </section>
          )}
        </div>
        {picked ? (
          <ExtensionPanel
            key={picked.id}
            entry={picked}
            status={status}
            accounts={accounts.data?.accounts ?? []}
            views={views.data?.extensions.find(
              (v) => v.id === picked.id && v.version === picked.installed?.version,
            )}
            reload={changed}
            close={close}
          />
        ) : (
          address.pick !== undefined && (
            <Gone
              id={address.pick}
              reading={registries.loading}
              unread={unreadLists}
              retry={registries.reload}
              close={close}
            />
          )
        )}
      </div>
    );
  };
  return (
    <>
      <PageHead
        title={t("title")}
        actions={
          <Button size="small" icon="plus" onClick={() => setAdding(true)}>
            {t("add")}
          </Button>
        }
      />
      <RoundNotice reads={reads} unread={[]} ids={[]} onRetry={run} />
      <div class="ext-page" data-part="ext-page">
        {pane()}
      </div>
      {adding && (
        <AddFromDialog
          onClose={() => setAdding(false)}
          onAdded={(id) => {
            setAdding(false);
            changed();
            location.hash = entryHref(id);
          }}
        />
      )}
    </>
  );
}

export const extensionsPage = (): PageDef => ({
  id: "extensions",
  title: t("title"),
  addresses: ["extensions/"],
  render: () => <ExtensionsPage />,
});
