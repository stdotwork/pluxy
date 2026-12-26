import type { ComponentChildren } from "preact";
import { useEffect, useRef } from "preact/hooks";
import type {
  Account,
  CommandsReply,
  ExtensionStatus,
  Package,
  RoutingStrategies,
  Status,
  UIExtension,
} from "../api";
import { Button, GroupRow, StateChip } from "../base";
import { type ExtensionActions, useExtensionActions } from "../extensions/actions";
import {
  type Entry,
  entryCan,
  kindLabel,
  shownOn,
  slotLabel,
  sourceText,
  trustAbout,
} from "../extensions/catalog";
import { ExtMark, memoryText, notInstalledWord, runOf, TrustBadge, troubled } from "../extensions/look";
import { SettingsForm } from "../extensions/settings";
import { Slot } from "../extensions/slot";
import { Icon, type IconName } from "../icons";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { ConfirmButton, Notice, useKit, useLoad, when } from "../ui";
import { Panel, Section } from "./detailPane";

const t = strings("extension", {
  back: "All extensions",
  actions: "Actions",
  usesNow: "{state}, {memory} of memory",
  by: "by {publisher}",
  version: "version {version}",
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
  adds: "What it adds",
  can: "What it can see and do",
  settings: "Settings",
  onHome: "On Overview",
  onUsage: "On Usage",
  onPage: "On this page",
  more: "Details",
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
  addProviderAccounts: { one: "1 account uses it", other: "{count} accounts use it" },
  addProvider: "Accounts from {name}",
  addProviderNone: "No account uses it yet.",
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
  openPlace: "Open {place}",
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

function useAdded(e: Entry, accounts: readonly Account[], views?: UIExtension): Added[] {
  const { api } = useKit();
  const p = e.installed;
  const live = p?.enabled === true;
  const has = (k: string) => e.kinds.includes(k);
  const strategies = useLoad<RoutingStrategies>("strategies", () =>
    has("strategy") && live ? api.routingStrategies() : Promise.resolve({ status: 204 }),
  );
  const commands = useLoad<CommandsReply>("commands", () =>
    has("command") && live ? api.commands() : Promise.resolve({ status: 204 }),
  );
  useReloadWhen(has("strategy") && live, strategies.reload);
  useReloadWhen(has("command") && live, commands.reload);
  const count = (k: string) => p?.contributions?.[k] ?? 0;
  const mine = accounts.filter((a) => a.extension === e.id);
  const out: Added[] = [];
  if (has("provider")) {
    out.push(
      mine.length > 0
        ? {
            icon: "accounts",
            line: t("addProvider", { name: e.title }),
            detail: t("addProviderAccounts", { count: mine.length }),
            link: { label: t("openAccounts"), href: "#/accounts" },
          }
        : {
            icon: "accounts",
            line: t("addProvider", { name: e.title }),
            detail: t("addProviderNone"),
            link: p
              ? { label: t("addAccount"), href: `#/add-account?provider=${encodeURIComponent(e.id)}` }
              : undefined,
          },
    );
  }
  if (has("quota_reader"))
    out.push({ icon: "usage", line: t("addQuota"), link: { label: t("openAccounts"), href: "#/accounts" } });
  for (const page of live ? (views?.pages ?? []) : [])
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
          link: { label: t("useIt"), href: "#/routing" },
        });
      }
    } else
      out.push({
        icon: "routing",
        line: t("kindStrategy"),
        link: p ? { label: t("useIt"), href: "#/routing" } : undefined,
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
    const where = [...new Set(e.slots.map(slotLabel))];
    const place = shownOn(e).find((s) => s.how === "on" && s.href);
    out.push({
      icon: e.slots.includes("home.card") ? "home" : "layers",
      line: where.length > 0 ? t("addPiecesOn", { cards, where: listWords(where) }) : cards,
      link:
        live && place?.href ? { label: t("openPlace", { place: place.label }), href: place.href } : undefined,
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

function Adds(props: { entry: Entry; accounts: readonly Account[]; views?: UIExtension }) {
  const added = useAdded(props.entry, props.accounts, props.views);
  if (added.length === 0) return null;
  return (
    <Section title={t("adds")}>
      <ul class="ext-inventory" data-part="ext-adds">
        {added.map((a) => (
          <GroupRow
            key={a.link ? `${a.line}:${a.link.href}` : a.line}
            lead={
              <span class="ext-added-icon" aria-hidden="true">
                <Icon name={a.icon} size={16} />
              </span>
            }
            title={a.line}
            sub={[a.detail, a.tag].filter(Boolean).join(" · ") || undefined}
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
      </ul>
    </Section>
  );
}

function Can(props: { entry: Entry }) {
  const e = props.entry;
  return (
    <Section title={t("can")}>
      <div data-part="ext-can">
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
    </Section>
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

function More(props: { pkg: Package; copy?: ExtensionStatus; actions: ExtensionActions }) {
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
  const c = props.actions;
  const canPin =
    !p.trial && (p.source?.kind === "registry" || p.source?.kind === "url" || p.source?.kind === "github");
  const canRollBack = !!p.previous && !p.home;
  return (
    <details class="ext-more" data-part="ext-more">
      <summary>
        <span class="ext-more-chevron" aria-hidden="true">
          <Icon name="chevron" size={12} />
        </span>
        <span class="ext-more-title">{t("more")}</span>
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
                  busy={c.doing === "pin"}
                  disabled={c.busy}
                  onClick={() => c.pin(!p.pinned)}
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
                  busy={c.doing === "rollback"}
                  disabled={c.busy}
                  onClick={() => c.rollback()}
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

function Actions(props: { entry: Entry; actions: ExtensionActions; close: () => void }) {
  const p = props.entry.installed;
  const a = props.actions;
  const small = { size: "small", disabled: a.busy } as const;
  if (p?.home) return null;
  if (!p) {
    if (!props.entry.offer?.newest) return null;
    return (
      <div class="ext-panel-actions" data-part="ext-actions">
        <Button
          {...small}
          variant="primary"
          icon="download"
          busy={a.doing === "install"}
          onClick={() => a.install("install")}
        >
          {t("install")}
        </Button>
        <Button {...small} busy={a.doing === "try"} onClick={() => a.install("try")}>
          {t("tryIt")}
        </Button>
      </div>
    );
  }
  if (p.trial)
    return (
      <div class="ext-panel-actions" data-part="ext-actions">
        <Button {...small} variant="primary" busy={a.doing === "keep"} onClick={() => a.keep()}>
          {t("keep")}
        </Button>
        <Button {...small} variant="ghost" busy={a.doing === "remove"} onClick={() => a.remove(props.close)}>
          {t("removeTrial")}
        </Button>
      </div>
    );
  return (
    <div class="ext-panel-actions" data-part="ext-actions">
      {p.update && !p.pinned && (
        <Button
          {...small}
          variant="primary"
          icon="refresh"
          busy={a.doing === "update"}
          onClick={() => a.install("update")}
        >
          {t("updateTo", { version: p.update })}
        </Button>
      )}
      {!p.revoked && (
        <Button
          {...small}
          variant={p.enabled ? "secondary" : "primary"}
          busy={a.doing === "power"}
          onClick={() => a.power(!p.enabled)}
        >
          {p.enabled ? t("turnOff") : t("turnOn")}
        </Button>
      )}
      <span class="ext-head-remove" data-part="ext-head-remove">
        <ConfirmButton
          variant="ghost"
          disabled={a.busy}
          question={props.entry.kinds.includes("provider") ? t("removeProvider") : t("removeOther")}
          onConfirm={() => a.remove(props.close)}
        >
          {t("remove")}
        </ConfirmButton>
      </span>
    </div>
  );
}

function Trouble(props: { entry: Entry; copy?: ExtensionStatus; safeMode: boolean }) {
  const priv = usePrivacy();
  const e = props.entry;
  const p = e.installed;
  if (!p) {
    if (e.offer?.newest) return null;
    const why = e.offer?.releases.find((r) => !r.runsHere)?.whyNot;
    return <Callout tone="warn" title={why ? t("noRelease", { why }) : t("noReleaseUnknown")} />;
  }
  if (p.revoked) return <Callout tone="bad" title={t("revokedTitle")} line={p.revoked} />;
  const title =
    p.state === "failed"
      ? t("failedTitle")
      : p.state === "crashed"
        ? t("crashedTitle")
        : p.state === "quarantined"
          ? t("quarantinedTitle")
          : undefined;
  if (troubled(p) && title) {
    const retry =
      p.state !== "failed" && props.copy?.state === p.state ? when(props.copy.retry_at, "exact") : undefined;
    return (
      <Callout
        tone="bad"
        title={title}
        line={
          retry ? (
            rich(t("retryAt"), { when: retry })
          ) : (
            <>
              {p.error ? `${priv.text(p.error)} ` : ""}
              {p.home ? t("managedOnHome", { home: priv.id(p.home) }) : t("troubleFix")}
            </>
          )
        }
      />
    );
  }
  if (props.safeMode || p.state === "stopped")
    return <Callout tone="warn" title={t("safeMode")} line={t("safeModeLine")} />;
  if (p.home)
    return <Callout tone="info" title={t("fromHome")} line={t("managedOnHome", { home: priv.id(p.home) })} />;
  if (p.trial) return <Callout tone="info" title={t("trialTitle")} line={t("trialLine")} />;
  if (p.update && !p.pinned)
    return (
      <Callout
        tone="info"
        title={t("updateTitle", { version: p.update })}
        line={t("updateLine", { installed: p.version })}
      />
    );
  return null;
}

export function ExtensionPanel(props: {
  entry: Entry;
  status?: Status;
  accounts: readonly Account[];
  views?: UIExtension;
  reload: () => void;
  close: () => void;
}) {
  const e = props.entry;
  const p = e.installed;
  const copy = copyOf(e, props.status);
  const actions = useExtensionActions(e, props.reload);
  const priv = usePrivacy();
  const run = runOf(e, copy);
  const version = p?.version ?? e.offer?.newest?.version;
  return (
    <Panel
      name={e.title}
      back={t("back")}
      close={props.close}
      head={
        <div
          class="ext-panel-head"
          data-part="ext-detail"
          data-package={e.id}
          data-state={p?.state ?? "available"}
        >
          <ExtMark entry={e} size="large" />
          <div>
            <h2>
              <span>{e.title}</span>
            </h2>
            <p class="dpane-state">
              {[t("by", { publisher: e.publisher }), version ? t("version", { version }) : ""]
                .filter(Boolean)
                .join(" · ")}
            </p>
          </div>
        </div>
      }
    >
      <div class="ext-panel-lead">
        {e.summary && <p>{e.summary}</p>}
        <p class="ext-panel-badges">
          {run ? (
            <StateChip tone={run.tone}>
              {run.memory === undefined
                ? run.word
                : t("usesNow", { state: run.word, memory: memoryText(run.memory) })}
            </StateChip>
          ) : (
            <StateChip tone="muted">{notInstalledWord()}</StateChip>
          )}
          <TrustBadge trust={e.trust} />
        </p>
        <Actions entry={e} actions={actions} close={props.close} />
        {actions.error && <Notice tone="danger">{priv.text(actions.error)}</Notice>}
      </div>
      <Trouble entry={e} copy={copy} safeMode={p !== undefined && props.status?.safe_mode === true} />
      <Adds entry={e} accounts={props.accounts} views={props.views} />
      {p?.enabled && <Cards id={e.id} />}
      {p?.enabled && p.settings && (
        <Section title={t("settings")}>
          <SettingsForm key={p.version} id={e.id} />
        </Section>
      )}
      <Can entry={e} />
      {p && <More pkg={p} copy={copy} actions={actions} />}
      {actions.dialog}
    </Panel>
  );
}

export const copyOf = (e: Entry, status?: Status): ExtensionStatus | undefined =>
  status?.extensions.find((x) => x.current && x.id === e.installed?.id && x.version === e.installed?.version);
