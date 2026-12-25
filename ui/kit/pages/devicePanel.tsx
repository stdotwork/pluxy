import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type { Device, DeviceLimited, DeviceRemoved, LentKey } from "../api/devices";
import { Button, SegmentedControl } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { accountHref, ProviderMark, providerColour, providerName } from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { clockText } from "../time";
import { ConfirmButton, Facts, Notice, Time, useKit } from "../ui";
import { CommandLine } from "./addComputer";
import { type Computer, flowsOf, isOwnRow, type Network, type ProviderNode, toolsOf } from "./computers";
import type { LentRow } from "./devices.helpers";
import { count, HereTag, Hours, providerAccounts, StateLine } from "./devicesMap";
import { runningFor, slug, useSeconds } from "./requestsRunning";
import { ToolMark } from "./tools";

const t = strings("devicePanel", {
  details: "Details: {name}",
  close: "Close details",
  back: "Back to the map",
  home: "Home",
  online: "Online",
  onlineSince: "Online, connected {time}",
  rename: "Rename",
  renameOf: "Rename {name}",
  name: "Name",
  nameTaken: "Another computer already has that name.",
  save: "Save",
  cancel: "Cancel",
  now: "Running now",
  nothing: "Nothing is running",
  someModel: "choosing a model",
  day: "Last 24 hours",
  requests: { one: "{count} request", other: "{count} requests" },
  noRequests: "No requests in the last 24 hours.",
  hours: "Requests in each hour, from {from} to now. The most in one hour was {most}.",
  hoursFrom: "{time}",
  hoursNow: "now",
  otherKey: "Another key",
  seeRequests: "See its requests",
  seeUsage: "See its usage",
  accounts: "Accounts it may use",
  all: "All accounts",
  chosen: "Only chosen",
  allAbout: "Uses every account this home lends, and each one you add later.",
  chosenAbout: "Uses only the ones you tick. An account you add later stays off here until you tick it.",
  keysLeft: "{name} had keys that keep working there until you replace them where they were made:",
  about: "About",
  system: "System",
  version: "pluxy",
  versionOld: "{version}, older than your home's {home}",
  address: "Address",
  linked: "Linked",
  joined: "Joined with",
  joinedCode: "Join code {id}",
  joinedWords: "The words {match}",
  offline:
    "Its own requests keep working while its sign-ins last. If it should be connected, turn it on, then run this on it to see why it is not:",
  missing:
    "It cannot use your {providers} accounts, because it does not have the provider. It keeps trying to add it by itself.",
  missingNow: "To add it now, run this on {name}:",
  noAccounts: "It gets no accounts from this home. Tick some below, or give it all of them.",
  old: "This computer runs an older pluxy than your home. Update pluxy on it to get the same fixes there.",
  unlink: "Unlink",
  unlinkQuestion: "Unlink {name}? It stops using this pluxy's accounts at once.",
  homeAbout:
    "This pluxy keeps the sign-ins and lends them to your other computers. They send their requests straight to the providers, so they do not wait for this one.",
  homeOff:
    "If this home is off, the others go on with the sign-ins they already have. A sign-in that runs out then waits until the home is back.",
  alone: "Your tools on this computer send their requests through this pluxy.",
  openAccounts: "Open Accounts",
  usedBy: "Used by",
  notUsed: "Not used in the last 24 hours.",
  yours: "Accounts",
  noOwn: "No account here uses it now.",
  fromHome: "from your home",
  lent: "Shared with your computers",
  notLent: "Stays here",
  notLentWhy: "Stays here: {why}",
});

export function Panel(props: {
  name: string;
  close: () => void;
  head: ComponentChildren;
  children: ComponentChildren;
}) {
  const pane = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const at = pane.current;
    const map = at?.parentElement?.querySelector<HTMLElement>(".devices-overview");
    if (at && map && map.getClientRects().length === 0) {
      at.focus({ preventScroll: true });
      at.scrollIntoView?.({ block: "start" });
    }
  }, []);
  return (
    <aside
      class="dpane"
      data-part="detail"
      aria-label={t("details", { name: props.name })}
      tabIndex={-1}
      ref={pane}
      onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented) return;
        if (e.target instanceof Element && e.target.closest("dialog")) return;
        e.preventDefault();
        props.close();
      }}
    >
      <div class="dpane-back">
        <Button variant="ghost" icon="arrowLeft" onClick={props.close}>
          {t("back")}
        </Button>
      </div>
      <header class="dpane-head">
        <div class="dpane-title">{props.head}</div>
        <Button variant="ghost" size="small" icon="close" label={t("close")} onClick={props.close} />
      </header>
      {props.children}
    </aside>
  );
}

export function Section(props: { title: string; end?: ComponentChildren; children: ComponentChildren }) {
  return (
    <section class="dpane-section" aria-label={props.title}>
      <header>
        <h3>{props.title}</h3>
        {props.end}
      </header>
      {props.children}
    </section>
  );
}

function useAct(reload: () => void) {
  const { unauthorized } = useKit();
  const [error, setError] = useState<string>();
  const [status, setStatus] = useState(0);
  const [busy, setBusy] = useState(false);
  const act = async <T,>(call: () => Promise<Reply<T>>): Promise<T | undefined> => {
    setError(undefined);
    setBusy(true);
    const r = await call();
    setBusy(false);
    if (r.status === 401) {
      unauthorized();
      return undefined;
    }
    const ok = r.status >= 200 && r.status < 300;
    setStatus(r.status);
    if (!ok) setError(r.error?.message ?? `HTTP ${r.status}`);
    reload();
    return ok ? r.body : undefined;
  };
  return { error, status, busy, act, clear: () => setError(undefined) };
}

function NameHead(props: { computer: Computer; reload: () => void }) {
  const { api } = useKit();
  const c = props.computer;
  const { error, status, busy, act, clear } = useAct(props.reload);
  const [typed, setTyped] = useState<string>();
  const field = useRef<HTMLInputElement>(null);
  const pencil = useRef<HTMLButtonElement>(null);
  const was = useRef(false);
  const editing = typed !== undefined;
  useLayoutEffect(() => {
    if (editing) field.current?.select();
    else if (was.current) pencil.current?.focus();
    was.current = editing;
  }, [editing]);
  const stop = () => {
    clear();
    setTyped(undefined);
  };
  const save = async (e: Event) => {
    e.preventDefault();
    const name = (typed ?? "").trim();
    if (!name || name === c.name) return stop();
    if (await act(() => api.renameDevice(c.id, name))) stop();
  };
  if (editing)
    return (
      <form class="dpane-rename" onSubmit={save}>
        <input
          ref={field}
          type="text"
          data-slot="input"
          aria-label={t("name")}
          maxLength={64}
          value={typed}
          onInput={(e) => setTyped(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key !== "Escape") return;
            e.preventDefault();
            stop();
          }}
        />
        <Button type="submit" size="small" variant="primary" busy={busy}>
          {t("save")}
        </Button>
        <Button size="small" onClick={stop}>
          {t("cancel")}
        </Button>
        {error && <Notice tone="danger">{status === 409 ? t("nameTaken") : error}</Notice>}
      </form>
    );
  return (
    <h2>
      <span>{c.shown}</span>
      {c.device && (
        <Button
          variant="ghost"
          size="small"
          icon="pencil"
          label={t("renameOf", { name: c.shown })}
          buttonRef={pencil}
          onClick={() => setTyped(c.name)}
        />
      )}
    </h2>
  );
}

function Running(props: { computer: Pick<Computer, "traffic"> }) {
  const now = useSeconds();
  const p = usePrivacy();
  const running = props.computer.traffic?.running ?? [];
  if (running.length === 0) return <p class="dpane-quiet">{t("nothing")}</p>;
  return (
    <ul class="dpane-list">
      {running.map((r) => (
        <li key={r.id}>
          {r.label && !p.on ? (
            <span class="dnet-tool" title={r.label}>
              <ToolMark id={slug(r.label)} name={r.label} />
            </span>
          ) : (
            <span class="dnet-tool">
              <Icon name="key" size={12} />
            </span>
          )}
          <span class="dpane-main mono">{r.model ? p.text(r.model) : t("someModel")}</span>
          {r.provider && <ProviderMark extension={r.provider} size="small" named />}
          <span class="dpane-end">{runningFor(Date.parse(r.started_at), now)}</span>
        </li>
      ))}
    </ul>
  );
}

function Day(props: { computer: Computer; since?: string; filter?: string }) {
  const p = usePrivacy();
  const traffic = props.computer.traffic;
  if (!traffic) return null;
  const tools = toolsOf(props.computer).filter((tool) => tool.requests > 0);
  const top = Math.max(1, ...traffic.hourly);
  const from = props.since ? clockText(Date.parse(props.since), Date.now()) : "";
  return (
    <Section
      title={t("day")}
      end={<span class="dpane-total">{t("requests", { count: traffic.requests })}</span>}
    >
      {traffic.requests === 0 ? (
        <p class="dpane-quiet">{t("noRequests")}</p>
      ) : (
        <>
          <div class="dpane-hours" role="img" aria-label={t("hours", { from, most: top })}>
            <Hours hourly={traffic.hourly} top={top} />
            <span class="dpane-axis" aria-hidden="true">
              <span>{from}</span>
              <span>{t("hoursNow")}</span>
            </span>
          </div>
          <ul class="dpane-list">
            {tools.map((tool) => (
              <li key={tool.label}>
                <span class="dnet-tool">
                  {tool.label && !p.on ? (
                    <ToolMark id={slug(tool.label)} name={tool.label} />
                  ) : (
                    <Icon name="key" size={12} />
                  )}
                </span>
                <span class="dpane-main">{tool.label ? p.text(tool.label) : t("otherKey")}</span>
                <span class="dpane-marks">
                  {tool.providers.map((id) => (
                    <ProviderMark key={id} extension={id} size="small" named />
                  ))}
                </span>
                <span class="dpane-end">{count(tool.requests)}</span>
              </li>
            ))}
          </ul>
        </>
      )}
      {props.filter && (
        <p class="dpane-links">
          <a href={`#/requests?device=${encodeURIComponent(props.filter)}`}>
            {t("seeRequests")}
            <Icon name="arrowUpRight" size={13} />
          </a>
          <a href={`#/usage?device=${encodeURIComponent(props.filter)}`}>
            {t("seeUsage")}
            <Icon name="arrowUpRight" size={13} />
          </a>
        </p>
      )}
    </Section>
  );
}

function KeysLeft(props: { name: string; keys: readonly LentKey[] }) {
  const p = usePrivacy();
  return (
    <div class="notice" data-tone="warn" role="status">
      <p>{t("keysLeft", { name: props.name })}</p>
      <ul class="devices-keys">
        {props.keys.map((k) => (
          <li key={k.id}>
            <a href={accountHref(k.id)}>{p.id(k.name || k.id)}</a>
          </li>
        ))}
      </ul>
    </div>
  );
}

function AccountName(props: { row: LentRow }) {
  const p = usePrivacy();
  const ids = props.row.account ? accountIdentities(props.row.account) : [];
  return <>{p.text(props.row.name, ids)}</>;
}

function Access(props: { device: Device; name: string; rows: readonly LentRow[]; reload: () => void }) {
  const { api } = useKit();
  const { device: d } = props;
  const { error, busy, act } = useAct(props.reload);
  const [keys, setKeys] = useState<LentKey[]>([]);
  const limit = d.limited_to;
  const set = async (accounts: string[] | null) => {
    const done = await act<DeviceLimited>(() => api.limitDevice(d.id, accounts));
    if (done) setKeys(done.keys ?? []);
  };
  const groups = new Map<string, LentRow[]>();
  for (const row of props.rows)
    groups.set(row.extension ?? "", [...(groups.get(row.extension ?? "") ?? []), row]);
  return (
    <Section title={t("accounts")}>
      <SegmentedControl
        label={t("accounts")}
        choices={[
          { value: "all", label: t("all") },
          { value: "chosen", label: t("chosen") },
        ]}
        value={limit ? "chosen" : "all"}
        onChange={(v) => void set(v === "all" ? null : props.rows.map((r) => r.id))}
      />
      <p class="dpane-quiet">{t(limit ? "chosenAbout" : "allAbout")}</p>
      {limit && (
        <ul class="dpane-checks">
          {[...groups.values()].flat().map((row) => (
            <li key={row.id}>
              <label>
                <input
                  type="checkbox"
                  checked={limit.includes(row.id)}
                  disabled={busy}
                  onChange={(e) =>
                    void set(
                      e.currentTarget.checked ? [...limit, row.id] : limit.filter((id) => id !== row.id),
                    )
                  }
                />
                <ProviderMark extension={row.extension} size="small" named />
                <span class="dpane-main">
                  <AccountName row={row} />
                </span>
              </label>
            </li>
          ))}
        </ul>
      )}
      {keys.length > 0 && <KeysLeft name={props.name} keys={keys} />}
      {error && <Notice tone="danger">{error}</Notice>}
    </Section>
  );
}

function Trouble(props: { computer: Computer }) {
  const c = props.computer;
  const missing = c.problem?.kind === "missing" ? c.problem.providers : [];
  return (
    <>
      {missing.length > 0 && (
        <div class="notice" data-tone="warn" role="status">
          <p>{t("missing", { providers: missing.map((id) => providerName(id)).join(", ") })}</p>
          <p>{t("missingNow", { name: c.shown })}</p>
          {missing.map((id) => (
            <CommandLine key={id} command={`pluxy ext install ${id}`} />
          ))}
        </div>
      )}
      {c.problem?.kind === "noAccounts" && <Notice tone="warn">{t("noAccounts")}</Notice>}
      {c.state !== "online" && (
        <div class="notice" data-tone="muted" role="status">
          <p>{t("offline")}</p>
          <CommandLine command="pluxy link status" />
        </div>
      )}
      {c.outdated && <Notice tone="muted">{t("old")}</Notice>}
    </>
  );
}

export function StatusLine(props: { computer: Computer }) {
  const c = props.computer;
  return (
    <p class="dpane-state" data-state={c.state}>
      <span class="dnet-state" aria-hidden="true" />
      {c.state === "online" && c.since ? (
        <span>{rich(t("onlineSince"), { time: <Time value={c.since} /> })}</span>
      ) : (
        <span>
          <StateLine computer={c} />
        </span>
      )}
      {c.isHome && <span class="dnet-tag">{t("home")}</span>}
      {c.here && <HereTag />}
    </p>
  );
}

export function ComputerPanel(props: {
  computer: Computer;
  network: Network;
  rows: readonly LentRow[];
  homeVersion?: string;
  since?: string;
  hereFilter?: string;
  reload: () => void;
  removed: (r: DeviceRemoved) => void;
  close: () => void;
  children?: ComponentChildren;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const c = props.computer;
  const d = c.device;
  const linked = props.network.computers.length > 1;
  const { error, act } = useAct(props.reload);
  const unlink = async () => {
    const gone = await act(() => api.removeDevice(c.id));
    if (gone) props.removed(gone);
  };
  const facts: [string, ComponentChildren][] = [];
  if (c.os) facts.push([t("system"), c.os]);
  if (c.version)
    facts.push([
      t("version"),
      c.outdated && props.homeVersion
        ? t("versionOld", { version: c.version, home: props.homeVersion })
        : c.version,
    ]);
  if (d?.address) facts.push([t("address"), p.text(d.address, [d.name])]);
  if (d) {
    facts.push([t("linked"), <Time value={d.linked_at} />]);
    facts.push([
      t("joined"),
      d.code ? t("joinedCode", { id: d.code }) : t("joinedWords", { match: d.match }),
    ]);
  }
  return (
    <Panel
      name={c.shown}
      close={props.close}
      head={
        <>
          <NameHead computer={c} reload={props.reload} />
          <StatusLine computer={c} />
        </>
      }
    >
      <Trouble computer={c} />
      {props.children}
      {c.here && !linked && <p class="dpane-quiet">{t("alone")}</p>}
      {c.here && c.isHome && linked && (
        <>
          <p class="dpane-quiet">{t("homeAbout")}</p>
          <p class="dpane-quiet">{t("homeOff")}</p>
        </>
      )}
      {c.traffic && (
        <Section title={t("now")}>
          <Running computer={c} />
        </Section>
      )}
      <Day computer={c} since={props.since} filter={c.here ? props.hereFilter : c.id} />
      {d && <Access device={d} name={c.shown} rows={props.rows} reload={props.reload} />}
      {facts.length > 0 && (
        <Section title={t("about")}>
          <Facts rows={facts} />
        </Section>
      )}
      {error && <Notice tone="danger">{p.text(error, [c.name])}</Notice>}
      {d && (
        <footer class="dpane-foot">
          <ConfirmButton question={t("unlinkQuestion", { name: c.shown })} onConfirm={unlink}>
            {t("unlink")}
          </ConfirmButton>
        </footer>
      )}
    </Panel>
  );
}

export function ProviderPanel(props: {
  node: ProviderNode;
  network: Network;
  pick: (id: string) => void;
  close: () => void;
}) {
  const { node, network } = props;
  const lends = network.computers.some((c) => c.here && c.isHome) && network.computers.length > 1;
  const users = network.computers
    .flatMap((c) => {
      const flow = flowsOf(c).find((f) => f.provider === node.id);
      return flow ? [{ c, flow }] : [];
    })
    .sort((a, b) => b.flow.requests - a.flow.requests);
  const most = Math.max(1, ...users.map((u) => u.flow.requests));
  return (
    <Panel
      name={providerName(node.id)}
      close={props.close}
      head={
        <>
          <h2>
            <ProviderMark extension={node.id} />
            <span>{providerName(node.id)}</span>
          </h2>
          <p class="dpane-state">{providerAccounts(node)}</p>
        </>
      }
    >
      <Section title={t("usedBy")}>
        {users.length === 0 ? (
          <p class="dpane-quiet">{t("notUsed")}</p>
        ) : (
          <ul class="dpane-list" style={{ "--dnet-provider": providerColour(node.id) }}>
            {users.map(({ c, flow }) => (
              <li key={c.id}>
                <button type="button" class="dpane-user" onClick={() => props.pick(c.id)}>
                  <span class="dpane-main">{c.shown}</span>
                  <span class="dpane-end">{count(flow.requests)}</span>
                  <span class="dpane-bar" aria-hidden="true">
                    <span style={{ width: `${(flow.requests / most) * 100}%` }} />
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </Section>
      <Section title={t("yours")}>
        {node.accounts.length === 0 ? (
          <p class="dpane-quiet">{t("noOwn")}</p>
        ) : (
          <ul class="dpane-list">
            {node.accounts.map((row) => (
              <li key={row.id} class="dpane-account">
                <a class="dpane-main" href={accountHref(row.id)}>
                  <AccountName row={row} />
                </a>
                <span class="dpane-why">
                  {!isOwnRow(row)
                    ? t("fromHome")
                    : lends &&
                      (row.lent ? t("lent") : row.why ? t("notLentWhy", { why: row.why }) : t("notLent"))}
                </span>
              </li>
            ))}
          </ul>
        )}
      </Section>
      <p class="dpane-links">
        <a href="#/accounts">
          {t("openAccounts")}
          <Icon name="arrowUpRight" size={13} />
        </a>
      </p>
    </Panel>
  );
}
