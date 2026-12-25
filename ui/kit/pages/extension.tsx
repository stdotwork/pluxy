import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import type {
  Account,
  CommandsReply,
  ExtensionStatus,
  Package,
  Registry,
  RoutingStrategies,
  Status,
  UI,
} from "../api";
import { problem } from "../api";
import { Button, Group, GroupRow, LinkButton, StateChip } from "../base";
import {
  catalog,
  type Entry,
  entryCan,
  kindLabel,
  primaryKinds,
  slotLabel,
  sourceText,
  trustAbout,
} from "../extensions/catalog";
import { type Mode, useInstaller } from "../extensions/consent";
import { ExtMark, notInstalledWord, stateOf, TrustBadge, troubled } from "../extensions/look";
import { SettingsForm } from "../extensions/settings";
import { Slot } from "../extensions/slot";
import { Icon, type IconName } from "../icons";
import { StatePane, seriesOf } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh } from "../refresh";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { ConfirmButton, Notice, PageHead, useCoreEvents, useKit, useLoad, usePoll, when } from "../ui";
import { RoundNotice, useRound } from "./accounts";
import { entryHref } from "./extensions";

const t = strings("extension", {
  title: "Extension",
  loading: "Reading this extension…",
  failed: "Could not read this extension",
  tryAgain: "Try again",
  notFound: "No extension called {id}",
  notFoundLine: "It is not installed, and no list pluxy reads offers it.",
  back: "Back to Extensions",
  by: "by {publisher}",
  version: "version {version}",
  source: "Source",
  installsOn: "Installs on",
  installedOn: "Installed on",
  coreComputer: "The computer running pluxy",
  tryIt: "Try it",
  install: "Install",
  keep: "Keep it",
  removeTrial: "Remove it",
  turnOn: "Turn on",
  turnOff: "Turn off",
  updateTo: "Update to {version}",
  trialTitle: "On trial",
  trialLine: "It runs until pluxy restarts, then it is gone. Keep it to make it stay.",
  updateTitle: "Version {version} is out",
  updateLine: "You have {installed}.",
  revokedTitle: "Withdrawn by its publisher",
  failedTitle: "It could not start",
  crashedTitle: "It stopped after a crash",
  quarantinedTitle: "It kept crashing, so pluxy stopped it",
  retryAt: "pluxy will try again at {when}.",
  troubleFix: "Turn it off and on again to try once more, or remove it.",
  noRelease: "There is no version of it for this computer: {why}",
  noReleaseUnknown: "There is no version of it for this computer.",
  safeMode: "Safe mode",
  safeModeLine: "Start pluxy again normally to run extensions.",
  listFailed: "Could not read extension lists",
  listError: "{name}: {error}",
  adds: "What it adds",
  can: "What it can see and do",
  settings: "Settings",
  onHome: "On Home",
  onUsage: "On Usage",
  onPage: "On this page",
  more: "Details",
  moreHint: "Version, where it came from, and how it runs",
  moreHintBack: "Version, going back to {version}, and where it came from",
  updated: "{name} is updated to {version}",
  updatedUndo: "Undo goes back to {version}.",
  versionRow: "Version",
  sourceRow: "Installed from",
  installedRow: "Installed",
  previousRow: "Previous version",
  checksumRow: "Checksum",
  idRow: "ID",
  processRow: "Process",
  restartsRow: "Restarts",
  lastErrorRow: "Last error",
  rolledBack: "Went back from {from}: {reason}",
  pin: "Keep this version",
  pinLine: "pluxy won't offer updates for it until you let it.",
  unpin: "Allow updates",
  unpinLine: "It is held at this version; pluxy offers no updates for it.",
  rollback: "Go back to {version}",
  rollbackLine: "Switches to the version you had before.",
  remove: "Remove",
  removeProvider: "Removes its program. Its accounts stay, and work again if you install it again.",
  removeOther: "This removes it from pluxy.",
  offProvider: "Its accounts stop taking requests until you turn it back on.",
  offOther: "What it adds stops until you turn it back on. Its settings stay.",
  added: "{name} is installed",
  turnedOff: "{name} is turned off",
  addProviderAccounts: { one: "1 account uses it", other: "{count} accounts use it" },
  addProviderNone: "Connects pluxy to an AI service. No account uses it yet.",
  addAccount: "Add an account",
  openAccounts: "Open Accounts",
  addStrategy: "A routing choice: {title}",
  inUse: "In use",
  useIt: "Choose it in Order & fallbacks",
  addModels: {
    one: "Adds 1 model you can ask for by name",
    other: "Adds {count} models you can ask for by name",
  },
  addRules: { one: "1 rule that edits requests", other: "{count} rules that edit requests" },
  addHooks: { one: "1 check on each request", other: "{count} checks on each request" },
  addListener: "Works in the background as things happen in pluxy",
  addCommand: "A command: {name}",
  runIt: "Run it from the command palette (Ctrl K)",
  addCommands: "Commands you can run from the command palette",
  addPage: "Extension page",
  openPage: "Open page",
  openNamedPage: "Open {title}",
  addPieces: { one: "1 card", other: "{count} cards" },
  addPiecesOn: "{cards}, shown on {where}",
  addThemes: { one: "1 theme", other: "{count} themes" },
  pickTheme: "Pick it in Appearance",
  addQuota: "Reads quota for its accounts",
  addClient: "Sets up a coding tool on this computer",
  addKind: "{kind}",
  kindStrategy: "A new way to choose which account goes first, in Accounts › Order & fallbacks",
  kindModels: "Models you can ask for by name",
  kindRules: "Rules that edit your requests before they leave this computer",
  kindHooks: "Checks on each request",
  kindCards: "Cards for pluxy's pages",
  kindThemes: "Themes for pluxy's look",
  fromHome: "From your home",
  managedOnHome: "Managed on your home {home}. Turn it on or off, update or remove it there.",
  list: "{list} and {last}",
});

function listWords(names: string[]): string {
  if (names.length <= 1) return names[0] ?? "";
  return t("list", { list: names.slice(0, -1).join(", "), last: names[names.length - 1] ?? "" });
}

export function extensionAddress(hash: string): string | undefined {
  const path = hash.replace(/^#\/?/, "").split("?")[0] ?? "";
  if (!path.startsWith("extensions/")) return undefined;
  const rest = path.slice("extensions/".length);
  if (!rest) return undefined;
  try {
    return rest
      .split("/")
      .map((s) => decodeURIComponent(s))
      .join("/");
  } catch {
    return rest;
  }
}

function useAddress(): string {
  const [id, setId] = useState(() => extensionAddress(location.hash) ?? "");
  useEffect(() => {
    const read = () => {
      const next = extensionAddress(location.hash);
      if (next !== undefined) setId(next);
    };
    window.addEventListener("hashchange", read);
    return () => window.removeEventListener("hashchange", read);
  }, []);
  return id;
}

export function ExtensionPage() {
  const id = useAddress();
  return <ExtensionView key={id} id={id} />;
}

type Round = {
  packages: { packages: Package[] };
  status: Status;
};

const POLL_MS = 5_000;

function ExtensionView(props: { id: string }) {
  usePageRefresh();
  const { api } = useKit();
  const { reads, run, again } = useRound<Round>(
    { packages: api.packages, status: api.status },
    POLL_MS,
    false,
  );
  const registries = useLoad("registries", api.registries);
  const installed = reads.packages.data?.packages;
  const lists: Registry[] = registries.data?.registries ?? [];
  const listErrors = lists.flatMap((r) =>
    r.error ? [t("listError", { name: r.name, error: r.error })] : [],
  );
  const listError = registries.error || listErrors.join(" ");
  const entry = useMemo(
    () => catalog(lists, installed ?? []).find((e) => e.id === props.id),
    [lists, installed, props.id],
  );
  const starting = installed?.some((p) => p.id === props.id && p.state === "starting") ?? false;
  const followed = useCoreEvents(["package.changed"], () => void again());
  usePoll(run, POLL_MS, starting || !followed);
  const reload = () => {
    void again();
    registries.reload();
  };

  if (!entry) {
    const waiting = reads.packages.phase === "loading" || registries.loading;
    if (waiting) return <StatePane kind="loading" title={t("loading")} rows={4} />;
    if (!installed || registries.phase === "failed" || listError)
      return (
        <StatePane
          kind="failed"
          title={t("failed")}
          details={installed ? listError : reads.packages.error}
          primary={{ label: t("tryAgain"), onClick: reload }}
        />
      );
    return (
      <>
        <PageHead title={t("title")} />
        <StatePane
          kind="empty"
          title={t("notFound", { id: props.id })}
          primary={{ label: t("back"), href: "#/extensions" }}
        >
          <p>{t("notFoundLine")}</p>
        </StatePane>
      </>
    );
  }
  const status =
    reads.status.phase === "ready" && reads.packages.phase === "ready" ? reads.status.data : undefined;
  return (
    <>
      <RoundNotice reads={reads} unread={[]} ids={[]} onRetry={run} />
      <Loaded
        entry={entry}
        status={status}
        reload={reload}
        listError={listError}
        retryLists={registries.reload}
        readingLists={registries.loading}
      />
    </>
  );
}

const noticeOf = (body: unknown): string | undefined =>
  typeof body === "object" && body !== null && "notice" in body && typeof body.notice === "string"
    ? body.notice
    : undefined;

function useCall(reload: () => void) {
  const { unauthorized, extensionsChanged, toasts } = useKit();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<string>();
  const run = async (
    what: string,
    call: () => Promise<{ status: number; body?: unknown }>,
    then?: () => void,
  ) => {
    setBusy(what);
    setError(undefined);
    const r = await call();
    setBusy(undefined);
    if (r.status === 401) return unauthorized();
    const why = problem(r);
    if (why !== undefined) return setError(why);
    extensionsChanged();
    reload();
    then?.();
    const notice = noticeOf(r.body);
    if (notice) toasts?.show({ kind: "note", tone: "warn", title: notice });
  };
  return { busy, error, run };
}

function Callout(props: {
  tone: "info" | "warn" | "bad";
  title: string;
  line?: ComponentChildren;
  actions?: ComponentChildren;
}) {
  return (
    <section class="ext-callout" data-part="ext-callout" data-tone={props.tone}>
      <Icon
        name={props.tone === "bad" ? "alertCircle" : props.tone === "warn" ? "alert" : "info"}
        size={18}
      />
      <div class="ext-callout-text">
        <p class="ext-callout-title">{props.title}</p>
        {props.line && <p class="ext-callout-line">{props.line}</p>}
      </div>
      {props.actions && <div class="ext-callout-actions">{props.actions}</div>}
    </section>
  );
}

interface Added {
  icon: IconName;
  line: string;
  detail?: string;
  link?: { label: string; href: string; name?: string };
  tag?: string;
}

function useReloadWhen(wanted: boolean, reload: () => void) {
  const was = useRef(wanted);
  useEffect(() => {
    if (wanted && !was.current) reload();
    was.current = wanted;
  }, [wanted, reload]);
}

function useAdded(e: Entry): Added[] {
  const { api } = useKit();
  const p = e.installed;
  const live = p?.enabled === true;
  const has = (k: string) => e.kinds.includes(k);
  const accounts = useLoad<{ accounts: Account[] }>("accounts", () =>
    has("provider") || has("quota_reader") ? api.accounts() : Promise.resolve({ status: 204 }),
  );
  const strategies = useLoad<RoutingStrategies>("strategies", () =>
    has("strategy") && live ? api.routingStrategies() : Promise.resolve({ status: 204 }),
  );
  const commands = useLoad<CommandsReply>("commands", () =>
    has("command") && live ? api.commands() : Promise.resolve({ status: 204 }),
  );
  const ui = useLoad<UI>("extensionViews", () => (live ? api.ui() : Promise.resolve({ status: 204 })));
  useReloadWhen(has("provider") || has("quota_reader"), accounts.reload);
  useReloadWhen(has("strategy") && live, strategies.reload);
  useReloadWhen(has("command") && live, commands.reload);
  const version = live ? p?.version : undefined;
  const knownVersion = useRef(version);
  useEffect(() => {
    if (version && knownVersion.current !== version) ui.reload();
    knownVersion.current = version;
  }, [version, ui.reload]);
  const count = (k: string) => p?.contributions?.[k] ?? 0;
  const mine = accounts.data?.accounts.filter((a) => a.extension === e.id) ?? [];
  const out: Added[] = [];
  if (has("provider")) {
    out.push(
      mine.length > 0
        ? {
            icon: "accounts",
            line: kindLabel("provider"),
            detail: t("addProviderAccounts", { count: mine.length }),
            link: { label: t("openAccounts"), href: "#/accounts" },
          }
        : {
            icon: "accounts",
            line: kindLabel("provider"),
            detail: t("addProviderNone"),
            link: p
              ? { label: t("addAccount"), href: `#/add-account?provider=${encodeURIComponent(e.id)}` }
              : undefined,
          },
    );
  }
  if (has("quota_reader"))
    out.push({ icon: "usage", line: t("addQuota"), link: { label: t("openAccounts"), href: "#/accounts" } });
  if (version) {
    const pages = ui.data?.extensions.find((ext) => ext.id === e.id && ext.version === version)?.pages;
    for (const page of pages ?? [])
      out.push({
        icon: "file",
        line: page.title,
        detail: t("addPage"),
        link: {
          label: t("openPage"),
          name: t("openNamedPage", { title: page.title }),
          href: `#/ext/${e.id}/${page.id}`,
        },
      });
  }
  if (has("strategy")) {
    const reply = strategies.data;
    const own = reply?.strategies.filter((s) => s.package === e.id) ?? [];
    if (own.length > 0) {
      for (const s of own) {
        out.push({
          icon: "routing",
          line: t("addStrategy", { title: s.title }),
          detail: s.summary,
          tag: reply?.in_use === s.id ? t("inUse") : undefined,
          link: { label: t("useIt"), href: "#/routing-rules" },
        });
      }
    } else
      out.push({
        icon: "routing",
        line: t("kindStrategy"),
        link: p ? { label: t("useIt"), href: "#/routing-rules" } : undefined,
      });
  }
  if (has("virtual_model"))
    out.push({
      icon: "routing",
      line: count("virtual_model") > 0 ? t("addModels", { count: count("virtual_model") }) : t("kindModels"),
    });
  if (has("rules"))
    out.push({
      icon: "key",
      line: count("rules") > 0 ? t("addRules", { count: count("rules") }) : t("kindRules"),
    });
  if (has("hook"))
    out.push({
      icon: "pulse",
      line: count("hook") > 0 ? t("addHooks", { count: count("hook") }) : t("kindHooks"),
    });
  if (has("listener")) out.push({ icon: "info", line: t("addListener") });
  if (has("command")) {
    const own = (commands.data?.commands ?? []).filter((c) => c.package === e.id);
    if (own.length > 0)
      for (const c of own)
        out.push({
          icon: "command",
          line: t("addCommand", { name: c.name }),
          detail: c.summary,
          tag: t("runIt"),
        });
    else out.push({ icon: "command", line: t("addCommands") });
  }
  if (has("piece")) {
    const cards = count("piece") > 0 ? t("addPieces", { count: count("piece") }) : t("kindCards");
    const where = e.slots.map(slotLabel);
    out.push({
      icon: e.slots.includes("home.card") ? "home" : "layers",
      line: where.length > 0 ? t("addPiecesOn", { cards, where: listWords(where) }) : cards,
    });
  }
  if (has("theme"))
    out.push({
      icon: "appearance",
      line: count("theme") > 0 ? t("addThemes", { count: count("theme") }) : t("kindThemes"),
      link: p ? { label: t("pickTheme"), href: "#/settings/themes" } : undefined,
    });
  if (has("client")) out.push({ icon: "tools", line: t("addClient") });
  for (const k of e.kinds.filter(
    (k) =>
      ![
        "provider",
        "quota_reader",
        "strategy",
        "virtual_model",
        "rules",
        "hook",
        "listener",
        "command",
        "piece",
        "theme",
        "client",
      ].includes(k),
  ))
    out.push({ icon: "extensions", line: t("addKind", { kind: kindLabel(k) }) });
  return out;
}

function Adds(props: { entry: Entry }) {
  const added = useAdded(props.entry);
  if (added.length === 0) return null;
  return (
    <section class="ext-section ext-inventory" aria-labelledby="ext-adds" data-part="ext-adds">
      <h2 id="ext-adds">{t("adds")}</h2>
      <Group>
        {added.map((a) => (
          <GroupRow
            key={a.link ? `${a.line}:${a.link.href}` : a.line}
            lead={
              <span class="ext-added-icon" aria-hidden="true">
                <Icon name={a.icon} size={16} />
              </span>
            }
            title={a.line}
            sub={
              a.tag ? (
                <>
                  {a.detail}
                  {a.detail && " · "}
                  {a.tag}
                </>
              ) : (
                a.detail
              )
            }
            end={
              a.link && (
                <a class="ext-onward" href={a.link.href} aria-label={a.link.name}>
                  {a.link.label}
                  <Icon name="chevron" size={12} />
                </a>
              )
            }
          />
        ))}
      </Group>
    </section>
  );
}

function Can(props: { entry: Entry }) {
  const e = props.entry;
  return (
    <section class="ext-section" aria-labelledby="ext-can" data-part="ext-can">
      <h2 id="ext-can">{t("can")}</h2>
      <div class="ext-access">
        <p class="ext-tier-line" data-tier={e.trust.tier}>
          <Icon name="shield" size={16} />
          {trustAbout(e.trust)}
        </p>
        <ul class="ext-can">
          {entryCan(e).map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      </div>
    </section>
  );
}

function Cards(props: { id: string }) {
  return (
    <div class="ext-cards" data-part="ext-cards">
      <Slot
        slot="extension.detail"
        context={{ package: props.id }}
        title={t("onPage")}
        layout="stack"
        suggest={false}
      />
      <Slot slot="home.card" context={{ package: props.id }} title={t("onHome")} suggest={false} />
      <Slot slot="usage.chart" context={{ package: props.id }} title={t("onUsage")} suggest={false} />
    </div>
  );
}

function More(props: { pkg: Package; copy?: ExtensionStatus; call: ReturnType<typeof useCall> }) {
  const { api } = useKit();
  const p = props.pkg;
  const priv = usePrivacy();
  const copy = props.copy;
  const rows: [string, ComponentChildren][] = [
    [t("versionRow"), p.version],
    [t("sourceRow"), priv.text(sourceText(p.source) || p.registry)],
    [t("installedRow"), when(p.installed_at)],
  ];
  if (p.previous) rows.push([t("previousRow"), p.previous.version]);
  if (p.rolled_back)
    rows.push([
      t("previousRow"),
      t("rolledBack", { from: p.rolled_back.from, reason: p.rolled_back.reason }),
    ]);
  rows.push(
    [t("checksumRow"), <span class="mono">{p.sha256.slice(0, 16)}</span>],
    [t("idRow"), <span class="mono">{p.id}</span>],
  );
  if (copy?.pid) rows.push([t("processRow"), copy.pid]);
  if (copy && copy.restarts > 0) rows.push([t("restartsRow"), copy.restarts]);
  if (copy?.last_error) rows.push([t("lastErrorRow"), priv.text(copy.last_error)]);
  const c = props.call;
  const canPin =
    !p.trial && (p.source?.kind === "registry" || p.source?.kind === "url" || p.source?.kind === "github");
  const canRollBack = !!p.previous && !p.home;
  return (
    <details class="ext-more card" data-part="ext-more">
      <summary>
        <span class="ext-more-chevron" aria-hidden="true">
          <Icon name="chevron" size={12} />
        </span>
        <span class="ext-more-title">{t("more")}</span>
        <span class="ext-more-hint muted">
          {p.previous ? t("moreHintBack", { version: p.previous.version }) : t("moreHint")}
        </span>
      </summary>
      <div class="ext-more-body">
        <dl class="ext-facts-list">
          {rows.map(([k, v]) => (
            <div key={k} class="ext-fact">
              <dt>{k}</dt>
              <dd>{v}</dd>
            </div>
          ))}
        </dl>
        {(canPin || canRollBack) && (
          <div class="ext-more-actions">
            {canPin && (
              <div class="ext-action">
                <Button
                  size="small"
                  busy={c.busy === "pin"}
                  disabled={c.busy !== undefined}
                  onClick={() =>
                    c.run("pin", () => (p.pinned ? api.unpinPackage(p.id) : api.pinPackage(p.id)))
                  }
                >
                  {p.pinned ? t("unpin") : t("pin")}
                </Button>
                <span class="muted">{p.pinned ? t("unpinLine") : t("pinLine")}</span>
              </div>
            )}
            {canRollBack && p.previous && (
              <div class="ext-action">
                <Button
                  size="small"
                  busy={c.busy === "rollback"}
                  disabled={c.busy !== undefined}
                  onClick={() => c.run("rollback", () => api.rollbackPackage(p.id))}
                >
                  {t("rollback", { version: p.previous.version })}
                </Button>
                <span class="muted">{t("rollbackLine")}</span>
              </div>
            )}
          </div>
        )}
      </div>
    </details>
  );
}

function Loaded(props: {
  entry: Entry;
  status?: Status;
  reload: () => void;
  listError?: string;
  retryLists: () => void;
  readingLists: boolean;
}) {
  const { api, toasts } = useKit();
  const priv = usePrivacy();
  const e = props.entry;
  const p = e.installed;
  const copy = props.status?.extensions.find((x) => x.current && x.id === p?.id && x.version === p.version);
  const call = useCall(props.reload);
  const done = (pkg: Package, mode: Mode) => {
    props.reload();
    if (mode === "update" && p) {
      toasts?.show({
        kind: "undo",
        title: t("updated", { name: e.title, version: pkg.version }),
        body: t("updatedUndo", { version: p.version }),
        undo: () => void call.run("rollback", () => api.rollbackPackage(pkg.id)),
      });
      return;
    }
    if (mode !== "try") toasts?.show({ kind: "note", tone: "good", title: t("added", { name: e.title }) });
  };
  const installer = useInstaller(done);
  const newest = e.offer?.newest;
  const registry = e.offer?.registry;
  const source = p
    ? sourceText(p.source) || (p.registry ? sourceText({ kind: "registry", registry: p.registry }) : "")
    : registry
      ? sourceText({ kind: "registry", registry })
      : "";
  const isProvider = e.kinds.includes("provider");
  const install = (mode: Mode) => {
    if (mode === "update")
      return installer.start({ mode, name: e.title, run: (consent) => api.updatePackage(e.id, consent) });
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
  const busy = installer.busy || call.busy !== undefined;
  const state = p ? stateOf(p) : undefined;
  const version = p?.version ?? newest?.version;
  const kinds = primaryKinds(e.kinds, 3).map(kindLabel);
  const line = [
    t("by", { publisher: e.publisher }),
    ...kinds,
    version ? t("version", { version }) : "",
  ].filter(Boolean);

  const actions = p?.home ? undefined : p ? (
    p.trial ? (
      <>
        <Button
          size="small"
          variant="ghost"
          disabled={busy}
          busy={call.busy === "remove"}
          onClick={() =>
            call.run(
              "remove",
              () => api.removePackage(p.id),
              () => (location.hash = "#/extensions"),
            )
          }
        >
          {t("removeTrial")}
        </Button>
        <Button
          size="small"
          variant="primary"
          disabled={busy}
          busy={call.busy === "keep"}
          onClick={() => call.run("keep", () => api.keepPackage(p.id))}
        >
          {t("keep")}
        </Button>
      </>
    ) : (
      <>
        {p.update && !p.pinned && (
          <Button
            size="small"
            variant="primary"
            icon="refresh"
            disabled={busy}
            busy={installer.busyMode === "update"}
            onClick={() => install("update")}
          >
            {t("updateTo", { version: p.update })}
          </Button>
        )}
        {!p.revoked && (
          <Button
            size="small"
            variant={p.enabled ? "secondary" : "primary"}
            disabled={busy}
            busy={call.busy === "power"}
            onClick={() =>
              call.run(
                "power",
                () => api.setEnabled(p.id, !p.enabled),
                p.enabled
                  ? () =>
                      toasts?.show({
                        kind: "undo",
                        title: t("turnedOff", { name: e.title }),
                        body: isProvider ? t("offProvider") : t("offOther"),
                        undo: () => void call.run("power", () => api.setEnabled(p.id, true)),
                      })
                  : undefined,
              )
            }
          >
            {p.enabled ? t("turnOff") : t("turnOn")}
          </Button>
        )}
        <span class="ext-head-remove" data-part="ext-head-remove">
          <ConfirmButton
            variant="ghost"
            disabled={busy}
            question={isProvider ? t("removeProvider") : t("removeOther")}
            onConfirm={() =>
              call.run(
                "remove",
                () => api.removePackage(p.id),
                () => (location.hash = "#/extensions"),
              )
            }
          >
            {t("remove")}
          </ConfirmButton>
        </span>
      </>
    )
  ) : newest ? (
    <>
      <Button
        size="small"
        variant="secondary"
        disabled={busy}
        busy={installer.busyMode === "try"}
        onClick={() => install("try")}
      >
        {t("tryIt")}
      </Button>
      <Button
        size="small"
        variant="primary"
        icon="download"
        disabled={busy}
        busy={installer.busyMode === "install"}
        onClick={() => install("install")}
      >
        {t("install")}
      </Button>
    </>
  ) : undefined;

  const problemTitle =
    p?.state === "failed"
      ? t("failedTitle")
      : p?.state === "crashed"
        ? t("crashedTitle")
        : p?.state === "quarantined"
          ? t("quarantinedTitle")
          : undefined;
  const retry =
    (p?.state === "crashed" || p?.state === "quarantined") && copy?.state === p.state
      ? when(copy.retry_at, "exact")
      : undefined;
  const why = e.offer?.releases.find((r) => !r.runsHere)?.whyNot;

  return (
    <article
      class="ext-detail"
      data-part="ext-detail"
      data-package={e.id}
      data-state={p ? p.state : "available"}
    >
      <PageHead title={e.title} />
      <header class="ext-hero" data-part="ext-hero" data-series={seriesOf(e.id)}>
        <div class="ext-hero-main">
          <ExtMark entry={e} size="large" />
          <div class="ext-hero-text">
            <h2 class="ext-hero-name">{e.title}</h2>
            <p class="ext-hero-line">{line.join(" · ")}</p>
          </div>
        </div>
        {e.summary && <p class="ext-hero-summary">{e.summary}</p>}
        <div class="ext-hero-meta">
          <dl class="ext-hero-facts">
            {source && (
              <div>
                <dt>{t("source")}</dt>
                <dd>{priv.text(source)}</dd>
              </div>
            )}
            <div>
              <dt>{p ? t("installedOn") : t("installsOn")}</dt>
              <dd>{t("coreComputer")}</dd>
            </div>
          </dl>
          <div class="ext-hero-badges">
            {e.trust.tier !== "bundled" && <TrustBadge trust={e.trust} />}
            {state ? (
              state.tone !== "good" && <StateChip tone={state.tone}>{state.word}</StateChip>
            ) : (
              <StateChip tone="muted">{notInstalledWord()}</StateChip>
            )}
          </div>
        </div>
        {actions && <div class="ext-hero-actions">{actions}</div>}
      </header>
      {call.error && <Notice tone="danger">{priv.text(call.error)}</Notice>}
      {installer.error && <Notice tone="danger">{priv.text(installer.error)}</Notice>}
      {props.listError && (
        <Callout
          tone="warn"
          title={t("listFailed")}
          line={props.listError}
          actions={
            <Button size="small" icon="refresh" disabled={props.readingLists} onClick={props.retryLists}>
              {t("tryAgain")}
            </Button>
          }
        />
      )}
      {(props.status?.safe_mode || p?.state === "stopped") && (
        <Callout tone="warn" title={t("safeMode")} line={t("safeModeLine")} />
      )}
      {p?.home && (
        <Callout tone="info" title={t("fromHome")} line={t("managedOnHome", { home: priv.id(p.home) })} />
      )}
      {p?.revoked ? (
        <Callout tone="bad" title={t("revokedTitle")} line={p.revoked} />
      ) : p && troubled(p) && problemTitle ? (
        <Callout
          tone="bad"
          title={problemTitle}
          line={
            retry ? (
              rich(t("retryAt"), { when: retry })
            ) : (
              <>
                {p.error ? `${priv.text(p.error)} ` : ""}
                {p.home ? null : t("troubleFix")}
              </>
            )
          }
        />
      ) : p?.trial && !p.home ? (
        <Callout tone="info" title={t("trialTitle")} line={t("trialLine")} />
      ) : p?.update && !p.pinned && !p.home ? (
        <Callout
          tone="info"
          title={t("updateTitle", { version: p.update })}
          line={t("updateLine", { installed: p.version })}
        />
      ) : !p && !newest ? (
        <Callout tone="warn" title={why ? t("noRelease", { why }) : t("noReleaseUnknown")} />
      ) : null}
      <div class="ext-columns">
        <Adds entry={e} />
        <Can entry={e} />
      </div>
      {p?.enabled && <Cards id={e.id} />}
      {p?.enabled && p.settings && (
        <section class="ext-section" aria-labelledby="ext-settings-heading">
          <h2 id="ext-settings-heading">{t("settings")}</h2>
          <SettingsForm key={p.version} id={e.id} />
        </section>
      )}
      {p && <More pkg={p} copy={copy} call={call} />}
      {!p && (
        <LinkButton href="#/extensions" variant="ghost" icon="arrowLeft">
          {t("back")}
        </LinkButton>
      )}
      {installer.dialog}
    </article>
  );
}

export const extensionPage = (): PageDef => ({
  id: "extension",
  under: "extensions",
  title: t("title"),
  addresses: ["extensions/"],
  render: () => <ExtensionPage />,
});

export { entryHref };
