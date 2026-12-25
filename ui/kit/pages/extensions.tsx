import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useState } from "preact/hooks";
import type { Package, Registry, UpdatesReply } from "../api";
import { problem } from "../api";
import { Button, clockText, Empty, Group, Search, Select, SkeletonRows, StateChip, Tabs } from "../base";
import { AddFromDialog } from "../extensions/addFrom";
import {
  catalog,
  type Entry,
  type Filter,
  groupLabel,
  isKindGroup,
  type KindGroup,
  matches,
  presentGroups,
  presentSlots,
  sections,
  shelves,
  slotLabel,
  sourceText,
} from "../extensions/catalog";
import { type Mode, useInstaller } from "../extensions/consent";
import { ExtMark, KindChips, PackageState, ShelfHead, stateOf, TrustBadge } from "../extensions/look";
import { Icon } from "../icons";
import { StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { Notice, PageHead, useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { RoundNotice, useRound } from "./accounts";

const t = strings("extensions", {
  title: "Extensions",
  add: "Add from a link, folder or file",
  safeMode: "pluxy was started in safe mode, so no extension runs. Start pluxy again normally to leave it.",
  loading: "Reading extensions…",
  couldNotLoad: "Could not read the installed extensions",
  tryAgain: "Try again",
  find: "Find an extension",
  views: "Which extensions",
  kind: "Kind",
  all: "All kinds",
  showsOn: "Shows on",
  anywhere: "Anywhere",
  updates: "Updates",
  installed: "Installed",
  available: "Add more",
  checked: "Checked for updates {time}",
  neverChecked: "Not checked for updates yet",
  checkNow: "Check for updates",
  checking: "Checking…",
  checkFailed: "Could not check for updates: {reason}",
  checkIncomplete: {
    one: "Could not check {count} update source",
    other: "Could not check {count} update sources",
  },
  updateTo: "Update to {version}",
  tryIt: "Try",
  install: "Install",
  tryName: "Try {name}",
  installName: "Install {name}",
  updateName: "Update {name} to {version}",
  installedToast: "{name} is installed",
  updatedToast: "{name} is updated to {version}",
  updatedUndo: "Undo goes back to {version}.",
  undoFailed: "Could not undo the update to {name}",
  undone: "Undid the update to {name}",
  failed: "Could not install {name}: {reason}",
  noneRunsHere: "Not for this computer",
  noMatch: 'No extension matches "{search}".',
  noMatchFilter: "No extension of this kind yet.",
  reset: "Reset filters",
  showAll: "Show all",
  noneInstalled: "Nothing installed yet",
  noneInstalledLine: "Pick one below, or add one from a link or a file.",
  nothingMore: "Every extension on offer is installed.",
  noLists: "pluxy reads no extension lists",
  noListsLine: "You can still add an extension from a link, a folder or a file.",
  listsRead: "Lists: {names}",
  listFailed: "Could not read the list {name}: {error}",
  listsFailed: "Could not read the extension lists: {error}",
  fromHome: "From your home",
});

const POLL_MS = 5_000;

type View = "installed" | "add";

interface Address {
  view: View;
  query: string;
  group?: KindGroup;
  slot?: string;
}

export function listAddress(hash: string): Address {
  const at = hash.indexOf("?");
  const q = new URLSearchParams(at < 0 ? "" : hash.slice(at + 1));
  const kind = q.get("kind") ?? "";
  const slot = q.get("slot") || undefined;
  const asked = q.get("view");
  const view: View = asked === "add" || (slot !== undefined && asked !== "installed") ? "add" : "installed";
  return { view, query: q.get("q") ?? "", group: isKindGroup(kind) ? kind : undefined, slot };
}

export function listHash(a: Address): string {
  const q = new URLSearchParams();
  if (a.view === "add") q.set("view", "add");
  else if (a.slot) q.set("view", "installed");
  if (a.query) q.set("q", a.query);
  if (a.group) q.set("kind", a.group);
  if (a.slot) q.set("slot", a.slot);
  const s = q.toString();
  return s ? `#/extensions?${s}` : "#/extensions";
}

export const entryHref = (id: string) => `#/extensions/${id.split("/").map(encodeURIComponent).join("/")}`;

function Row(props: { entry: Entry; onChanged: () => void; update?: boolean; chips?: boolean }) {
  const { api, toasts, unauthorized } = useKit();
  const priv = usePrivacy();
  const e = props.entry;
  const p = e.installed;
  const undoUpdate = async (id: string) => {
    const r = await api.rollbackPackage(id);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) {
      toasts?.show({ kind: "note", tone: "bad", title: t("undoFailed", { name: e.title }), body: why });
      return;
    }
    props.onChanged();
    const notice = r.body?.notice;
    if (typeof notice === "string" && notice) {
      toasts?.show({ kind: "note", tone: "warn", title: t("undone", { name: e.title }), body: notice });
    }
  };
  const done = (pkg: Package, mode: Mode) => {
    props.onChanged();
    if (mode === "try") {
      location.hash = entryHref(pkg.id);
      return;
    }
    if (mode === "update" && p) {
      toasts?.show({
        kind: "undo",
        title: t("updatedToast", { name: e.title, version: pkg.version }),
        body: t("updatedUndo", { version: p.version }),
        undo: () => void undoUpdate(pkg.id),
      });
      return;
    }
    toasts?.show({ kind: "note", tone: "good", title: t("installedToast", { name: e.title }) });
  };
  const installer = useInstaller(done);
  const newest = e.offer?.newest;
  const registry = e.offer?.registry;
  const source = p ? (p.source?.registry ?? p.registry) || sourceText(p.source) : registry;
  const start = (mode: Mode) => {
    if (mode === "update") {
      return installer.start({ mode, name: e.title, run: (consent) => api.updatePackage(e.id, consent) });
    }
    if (!registry) return;
    return installer.start({
      mode,
      name: e.title,
      run: (consent) =>
        api.installFrom(
          { kind: "registry", id: e.id, registry },
          {
            trial: mode === "try",
            version: consent?.version ?? newest?.version,
            ...(consent ? { consent } : {}),
          },
        ),
    });
  };
  return (
    <li
      class="ext-row"
      data-part="ext-row"
      data-package={e.id}
      data-tier={e.trust.tier}
      data-state={p ? p.state : "available"}
    >
      <a class="ext-row-main" href={entryHref(e.id)} title={e.summary || e.title}>
        <ExtMark entry={e} />
        <span class="ext-row-text">
          <span class="ext-row-title">
            <span class="ext-row-name">{e.title}</span>
            <span class="ext-row-by">{e.publisher}</span>
            {!p && e.summary && props.chips !== false && <KindChips kinds={e.kinds} />}
          </span>
          {e.summary ? <span class="ext-row-summary">{e.summary}</span> : <KindChips kinds={e.kinds} />}
        </span>
      </a>
      {e.trust.tier !== "bundled" && (
        <span class="ext-row-meta">
          {source && <span class="ext-source">{priv.text(source)}</span>}
          <TrustBadge trust={e.trust} />
        </span>
      )}
      <span class="ext-row-end">
        {props.update && p?.update ? (
          <Button
            size="small"
            variant="primary"
            busy={installer.busy}
            disabled={installer.busy}
            label={t("updateName", { name: e.title, version: p.update })}
            onClick={() => start("update")}
          >
            {t("updateTo", { version: p.update })}
          </Button>
        ) : p ? (
          <>
            {p.home && <StateChip tone="info">{t("fromHome")}</StateChip>}
            {stateOf(p).tone !== "good" && <PackageState pkg={p} />}
            <Icon name="chevron" size={14} />
          </>
        ) : newest ? (
          <>
            <Button
              size="small"
              variant="ghost"
              busy={installer.busyMode === "try"}
              disabled={installer.busy}
              label={t("tryName", { name: e.title })}
              onClick={() => start("try")}
            >
              {t("tryIt")}
            </Button>
            <Button
              size="small"
              icon="download"
              busy={installer.busyMode === "install"}
              disabled={installer.busy}
              label={t("installName", { name: e.title })}
              onClick={() => start("install")}
            >
              {t("install")}
            </Button>
          </>
        ) : (
          <span class="ext-row-note muted">{t("noneRunsHere")}</span>
        )}
      </span>
      {installer.error && (
        <p class="ext-row-error" role="alert">
          {t("failed", { name: e.title, reason: priv.text(installer.error) })}
        </p>
      )}
      {installer.dialog}
    </li>
  );
}

function PackageGroup(props: {
  id: string;
  title: string;
  entries: Entry[];
  onChanged: () => void;
  update?: boolean;
  head?: ComponentChildren;
  searching?: boolean;
  shelved?: boolean;
}) {
  const titled = props.update || props.searching;
  const rows = (entries: Entry[], chips = true) =>
    entries.map((e) => (
      <Row key={e.id} entry={e} onChanged={props.onChanged} update={props.update} chips={chips} />
    ));
  const store = props.id === "ext-available";
  const split = store && props.shelved ? shelves(props.entries) : [];
  return (
    <section class="ext-group" aria-label={props.title} data-part="ext-group" data-group={props.id}>
      {(titled || props.head) && (
        <header class="ext-group-head">
          {titled && (
            <h2 class="ext-group-title">
              {props.title}
              <span class="ext-group-count">{props.entries.length}</span>
            </h2>
          )}
          {props.head}
        </header>
      )}
      {split.length > 1 ? (
        <div class="ext-shelves">
          {split.map((shelf) => (
            <section
              key={shelf.id}
              class="ext-shelf"
              aria-labelledby={`ext-shelf-${shelf.id}`}
              data-part="ext-shelf"
              data-shelf={shelf.id}
            >
              <ShelfHead id={shelf.id} count={shelf.entries.length} headingId={`ext-shelf-${shelf.id}`} />
              <ul class="ext-store">{rows(shelf.entries, false)}</ul>
            </section>
          ))}
        </div>
      ) : store ? (
        <ul class="ext-store">{rows(props.entries)}</ul>
      ) : (
        <Group>{rows(props.entries)}</Group>
      )}
    </section>
  );
}

function useUpdatesHead(saved: UpdatesReply | undefined, onChecked: () => void) {
  const { api } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [manual, setManual] = useState<UpdatesReply>();
  const updates =
    manual?.checked_at && (!saved?.checked_at || Date.parse(manual.checked_at) > Date.parse(saved.checked_at))
      ? manual
      : saved;
  const at = updates?.checked_at;
  const failedSources = updates?.errors.length ?? 0;
  const check = async () => {
    setBusy(true);
    setError(undefined);
    const r = await api.checkUpdates();
    setBusy(false);
    if (r.status === 200) setManual(r.body);
    else setError(r.error?.message ?? String(r.status));
    onChecked();
  };
  return (
    <span class="ext-group-tools">
      {failedSources > 0 && (
        <span role="status">
          <StateChip tone="warn">{t("checkIncomplete", { count: failedSources })}</StateChip>
        </span>
      )}
      <span
        data-part="ext-checked"
        title={at ? t("checked", { time: clockText(new Date(at).getTime(), Date.now()) }) : t("neverChecked")}
      >
        <Button size="small" variant="ghost" icon="refresh" busy={busy} disabled={busy} onClick={check}>
          {busy ? t("checking") : t("checkNow")}
        </Button>
      </span>
      {error && (
        <span class="ext-row-error" role="alert">
          {t("checkFailed", { reason: error })}
        </span>
      )}
    </span>
  );
}

function Filters(props: { entries: Entry[]; filter: Address; onChange: (a: Address) => void }) {
  const f = props.filter;
  const groups = presentGroups(props.entries);
  if (f.group && !groups.includes(f.group)) groups.push(f.group);
  const slots = presentSlots(props.entries);
  if (f.slot && !slots.includes(f.slot)) slots.push(f.slot);
  return (
    <div class="ext-filters" data-part="ext-filters">
      <Search label={t("find")} value={f.query} onInput={(query) => props.onChange({ ...f, query })} />
      {(groups.length > 1 || f.group) && (
        <Select
          label={t("kind")}
          value={f.group ?? ""}
          options={[
            { value: "", label: t("all") },
            ...groups.map((g) => ({ value: g, label: groupLabel(g) })),
          ]}
          onChange={(g) => props.onChange({ ...f, group: isKindGroup(g) ? g : undefined })}
        />
      )}
      {slots.length > 0 && (
        <Select
          label={t("showsOn")}
          prefix={t("showsOn")}
          value={f.slot ?? ""}
          options={[
            { value: "", label: t("anywhere") },
            ...slots.map((slot) => ({ value: slot, label: slotLabel(slot) })),
          ]}
          onChange={(slot) => props.onChange({ ...f, slot: slot || undefined })}
        />
      )}
    </div>
  );
}

type Round = {
  packages: { packages: Package[] };
  updates: UpdatesReply;
};

function useAddress(): [Address, (a: Address) => void] {
  const [address, setAddress] = useState<Address>(() => listAddress(location.hash));
  useEffect(() => {
    const read = () => {
      if (/^#\/?extensions(\?|$)/.test(location.hash)) setAddress(listAddress(location.hash));
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  const change = (a: Address) => {
    setAddress(a);
    history.replaceState(history.state, "", listHash(a));
  };
  return [address, change];
}

export function ExtensionsPage() {
  usePageRefresh();
  const { api, extensionsChanged } = useKit();
  const { reads, run, again } = useRound<Round>(
    { packages: api.packages, updates: api.updates },
    POLL_MS,
    false,
  );
  const updatesHead = useUpdatesHead(reads.updates.data, again);
  const registries = useLoad("registries", api.registries);
  const status = useLoad("status", api.status);
  const [address, setAddress] = useAddress();
  const [adding, setAdding] = useState(false);
  const starting = (reads.packages.data?.packages ?? []).some((p) => p.state === "starting");
  const followed = useCoreEvents(["package.changed"], () => {
    void again();
  });
  usePoll(run, POLL_MS, starting && !followed);
  const changed = () => {
    void again();
    registries.reload();
    status.reload();
    extensionsChanged();
  };
  const installed = reads.packages.data?.packages;
  const lists: Registry[] = registries.data?.registries ?? [];
  const entries = useMemo(() => catalog(lists, installed ?? []), [lists, installed]);
  const filter: Filter = address;
  const shown = entries.filter((e) => matches(e, filter));
  const s = sections(shown);
  const all = sections(entries);
  const head = (
    <PageHead
      title={t("title")}
      actions={
        <Button size="small" icon="plus" onClick={() => setAdding(true)}>
          {t("add")}
        </Button>
      }
    />
  );
  const addDialog = adding && (
    <AddFromDialog
      onClose={() => setAdding(false)}
      onAdded={(id) => {
        setAdding(false);
        changed();
        location.hash = entryHref(id);
      }}
    />
  );

  if (!installed) {
    return (
      <>
        {head}
        <div class="ext-page">
          {reads.packages.phase === "failed" ? (
            <StatePane
              kind="failed"
              title={t("couldNotLoad")}
              details={reads.packages.error}
              primary={{ label: t("tryAgain"), onClick: run }}
            />
          ) : (
            <StatePane kind="loading" title={t("loading")} rows={4} />
          )}
        </div>
        {addDialog}
      </>
    );
  }

  const broken = lists.filter((r) => r.error);
  const listFailed = registries.phase === "failed" || broken.length > 0;
  const searching = address.query.trim() !== "";
  const filtered = searching || address.group !== undefined || address.slot !== undefined;
  const mine = searching || address.view === "installed";
  const more = searching || address.view === "add";
  const nothing = (!mine || s.installed.length === 0) && (!more || s.available.length === 0);
  return (
    <>
      {head}
      <RoundNotice reads={reads} unread={[]} ids={[]} onRetry={run} />
      <div class="ext-page" data-part="ext-page">
        {status.data?.safe_mode && <Notice tone="warn">{t("safeMode")}</Notice>}
        <div class="ext-top">
          <Tabs
            label={t("views")}
            choices={[
              { value: "installed", label: t("installed"), count: all.installed.length },
              { value: "add", label: t("available"), count: all.available.length },
            ]}
            value={address.view}
            onChange={(view) => setAddress({ ...address, view })}
          />
          <Filters
            entries={searching ? entries : address.view === "installed" ? all.installed : all.available}
            filter={address}
            onChange={setAddress}
          />
        </div>
        {listFailed && (
          <Notice tone="warn">
            <span class="ext-list-failures">
              {registries.phase === "failed"
                ? t("listsFailed", { error: registries.error ?? "" })
                : broken.map((r) => (
                    <span class="ext-list-failure" key={r.name}>
                      {t("listFailed", { name: r.name, error: r.error ?? "" })}
                    </span>
                  ))}
            </span>{" "}
            <Button size="small" icon="refresh" busy={registries.loading} onClick={registries.reload}>
              {t("tryAgain")}
            </Button>
          </Notice>
        )}
        {nothing && more && registries.phase === "loading" ? (
          <SkeletonRows label={t("loading")} rows={4} height="64px" />
        ) : nothing && filtered && !(more && listFailed) ? (
          <Empty
            icon="search"
            question={searching ? t("noMatch", { search: address.query }) : t("noMatchFilter")}
            sentence=""
            actions={
              <Button onClick={() => setAddress({ view: address.view, query: "" })}>
                {searching ? t("reset") : t("showAll")}
              </Button>
            }
          />
        ) : (
          <div class="ext-groups">
            {mine && s.updates.length > 0 && (
              <PackageGroup
                id="ext-updates"
                title={t("updates")}
                entries={s.updates}
                onChanged={changed}
                update
                head={updatesHead}
              />
            )}
            {!mine ? null : s.installed.length > 0 ? (
              <PackageGroup
                id="ext-installed"
                searching={searching}
                title={t("installed")}
                entries={s.installed}
                onChanged={changed}
                head={s.updates.length === 0 ? updatesHead : undefined}
              />
            ) : (
              !filtered && (
                <Empty
                  icon="extensions"
                  question={t("noneInstalled")}
                  sentence={t("noneInstalledLine")}
                  actions={
                    <Button icon="plus" onClick={() => setAddress({ view: "add", query: "" })}>
                      {t("available")}
                    </Button>
                  }
                />
              )
            )}
            {more && s.available.length > 0 && (
              <PackageGroup
                searching={searching}
                shelved={!filtered}
                id="ext-available"
                title={t("available")}
                entries={s.available}
                onChanged={changed}
              />
            )}
            {more &&
              !filtered &&
              s.available.length === 0 &&
              lists.length > 0 &&
              registries.phase === "ready" &&
              broken.length === 0 && <p class="muted ext-note">{t("nothingMore")}</p>}
            {more && lists.length === 0 && registries.phase === "ready" && (
              <Empty
                icon="extensions"
                question={t("noLists")}
                sentence={t("noListsLine")}
                actions={
                  <Button icon="plus" onClick={() => setAdding(true)}>
                    {t("add")}
                  </Button>
                }
              />
            )}
          </div>
        )}
        {more && lists.length > 0 && (
          <p class="ext-lists muted" data-part="ext-lists">
            {t("listsRead", { names: lists.map((r) => r.name).join(", ") })}
          </p>
        )}
      </div>
      {addDialog}
    </>
  );
}

export const extensionsPage = (): PageDef => ({
  id: "extensions",
  title: t("title"),
  render: () => <ExtensionsPage />,
});
