import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type {
  Device,
  DevicesReply,
  HomeAddress,
  JoinCode,
  JoinCodeAsk,
  NetworkNote,
  NoAddressWhy,
} from "../api/devices";
import { Button, SegmentedControl } from "../base";
import { rich, strings } from "../strings";
import { ConfirmButton, Notice, Time, useKit } from "../ui";
import { ConfigDialog } from "./configDialog";
import { CopyButton } from "./copyButton";
import { AccountChoice, accessTitle } from "./deviceAccess";
import {
  approvedSince,
  codeProgress,
  joinCommand,
  type LentRow,
  type LinkAddress,
  linkAddress,
  linkCommand,
  pageAddress,
} from "./devices.helpers";

const t = strings("addComputer", {
  title: "Add a computer",
  run: "On the other computer, run this. Or paste it into its pluxy, in Devices, Link to a home.",
  copyCommand: "Copy the command",
  code: {
    one: "This join code links one computer and ends {time}.",
    other: "This join code links {count} computers and ends {time}. {joined} joined.",
  },
  once: "Treat it like a password: pluxy cannot show it again.",
  needsPluxy:
    "That computer needs pluxy first. There is no download yet, so set it up there the way you did here.",
  withoutCode: "Link without a join code",
  asksHere: "It then asks here, and you approve it.",
  making: "Making the command…",
  linked: { one: "{names} is linked.", other: "{names} are linked." },
  another: "Add another",
  ended: {
    one: "This join code has ended. No computer joined.",
    other: "This join code has ended. {joined} of {count} computers joined.",
  },
  stillWorks: {
    one: "The join code for one computer you made here still works, and ends {time}.",
    other: "The join code for {count} computers you made here still works, and ends {time}.",
  },
  revoke: "Revoke",
  revokeQuestion: "Revoke this join code? Its command stops working.",
  makeAgain: "Make another",
  done: "Done",
  close: "Close",
  tryAgain: "Try again",
  gives: { one: "It gives one account only.", other: "It gives {count} accounts only." },
  givesNone: "It gives no accounts.",
  someAccounts: "Only some accounts",
  olderHome:
    "This pluxy is too old to make a join code for chosen accounts. Update it, or let the computer ask without a code and choose its accounts then.",
  several: "Several computers",
  computers: "Computers",
  badComputers: "Give a number from 1 to 1000.",
  lasts: "Works for",
  hour: "1 hour",
  halfDay: "12 hours",
  day: "1 day",
  week: "7 days",
  month: "30 days",
  make: "Make the command",
  back: "Back",
  ownAddress: "Or an address that leads to this pluxy, such as a reverse proxy's",
  ownAddressPlaceholder: "https://pluxy.example.com",
  needsAddress: "Give the address other computers reach this pluxy at.",
  onDevice: "On the device, run:",
  addressChoice: "Address of this computer",
  tailnet: "Tailnet",
  homeNetwork: "Home network",
  otherNetwork: "Other",
  local: "This pluxy only listens on this computer. Other computers cannot link directly.",
  localHow: "Turn on {network}, or share it on your tailnet from {sharing}. Then come back here.",
  needsHttps:
    "This computer's addresses are not on a home network or a tailnet, and a device links to those only over https.",
  needsHttpsHow: "Turn on Use HTTPS in {network}, then come back here.",
  needsHttpsNoNetwork:
    "This computer's addresses are not on a home network, so a device links to them over plain http only through a network that encrypts them.",
  noteFix: "To fix: {fix}.",
  noAddress: "This computer has no network address a device could reach this pluxy at.",
  noAddressHow: "Connect it to a network, or check {network}.",
  network: "Network settings",
  openToOthers: "Open to other computers",
  remoteAccess: "Remote access",
});

const MOST_COMPUTERS = 1000;
const LASTS = [
  ["3600", "hour"],
  ["43200", "halfDay"],
  ["86400", "day"],
  ["604800", "week"],
  ["2592000", "month"],
] as const;
type Lasts = (typeof LASTS)[number][0];

const FIRST_CONTROL = {
  making: "input, .actions button",
  several: "input",
  accounts: '[data-part="accounts"] input:checked',
  command: '[data-part="copy-button"]',
  linked: ".actions button",
  ended: ".actions button",
} as const;

interface Made {
  code: JoinCode;
  command: string;
  before: Device[];
}

type Step =
  | { kind: "making" }
  | { kind: "several" | "accounts" }
  | { kind: "command"; made: Made; joined: number }
  | { kind: "linked"; devices: Device[] }
  | { kind: "ended"; computers: number; joined: number };

function stepOf(
  made: Made | undefined,
  devices: DevicesReply,
  listed: boolean,
  before: readonly Device[],
): Step {
  if (!made) {
    const approved = approvedSince(devices.devices, before);
    return approved.length > 0 ? { kind: "linked", devices: approved } : { kind: "making" };
  }
  const { live, joined, arrived } = codeProgress(made.code, devices, made.before, listed);
  const { computers } = made.code;
  if (computers === 1 && arrived.length > 0) return { kind: "linked", devices: arrived };
  return live ? { kind: "command", made, joined } : { kind: "ended", computers, joined };
}

export function AddComputer(props: {
  devices: DevicesReply;
  rows: readonly LentRow[];
  reload: () => void;
  close: () => void;
  children?: ComponentChildren;
}) {
  const { api, host, unauthorized } = useKit();
  const { devices, rows, reload, close } = props;
  const address = linkAddress(host.address, devices);
  const [made, setMade] = useState<Made>();
  const [before, setBefore] = useState(devices.devices);
  const [options, setOptions] = useState<"several" | "accounts">();
  const [own, setOwn] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const shown = useRef(true);
  const listed = useRef(false);
  const madeHere = useRef(new Set<string>());
  const box = useRef<HTMLDivElement>(null);

  const make = async (ask: JoinCodeAsk = {}) => {
    setBusy(true);
    setError(undefined);
    const reached = own.trim() || pageAddress(host.address);
    const r = await api.makeJoinCode(reached ? { ...ask, address: reached } : ask);
    if (!shown.current) {
      if (r.body) void api.revokeJoinCode(r.body.code.id);
      return;
    }
    setBusy(false);
    if (r.status === 401) return unauthorized();
    if (!r.body || r.status >= 300) return setError(r.error?.message ?? `HTTP ${r.status}`);
    if (ask.limited_to && !r.body.code.limited_to) {
      void api.revokeJoinCode(r.body.code.id);
      return setError(t("olderHome"));
    }
    listed.current = false;
    madeHere.current.add(r.body.code.id);
    setMade({ code: r.body.code, command: joinCommand(r.body.join), before: devices.devices });
    setOptions(undefined);
    if (r.body.code.computers === 1 && !devices.linking.open) await api.openLinking();
    reload();
  };

  useEffect(() => {
    if (address.kind !== "closed" && !made && !busy) void make();
  }, [address.kind]);

  useEffect(
    () => () => {
      shown.current = false;
    },
    [],
  );

  if (devices.codes?.some((c) => c.id === made?.code.id)) listed.current = true;
  const step: Step = options ? { kind: options } : stepOf(made, devices, listed.current, before);
  const spare = (devices.codes ?? []).filter(
    (c) => madeHere.current.has(c.id) && (c.id !== made?.code.id || (step.kind !== "command" && !options)),
  );
  const addAnother = () => {
    if (made && spare.some((c) => c.id === made.code.id))
      return setMade({ ...made, before: devices.devices });
    if (!made && address.kind === "closed") return setBefore(devices.devices);
    return make();
  };

  useEffect(() => {
    const at = box.current;
    if (!at || at.contains(document.activeElement)) return;
    at.querySelector<HTMLElement>(FIRST_CONTROL[step.kind])?.focus();
  }, [step.kind, made?.code.id, spare.length, devices.requests.length]);

  const body = () => {
    switch (step.kind) {
      case "making":
        return address.kind === "closed" ? (
          <OwnAddress address={own} change={setOwn} busy={busy} error={error} make={make} close={close}>
            <NoAddress why={address.why} note={address.note} />
          </OwnAddress>
        ) : (
          <Making error={error} busy={busy} make={make} close={close} />
        );
      case "several":
      case "accounts":
        return (
          <Options
            choose={step.kind}
            rows={rows}
            busy={busy}
            error={error}
            make={make}
            back={() => setOptions(undefined)}
          />
        );
      case "command":
        return (
          <Command
            made={step.made}
            joined={step.joined}
            address={devices.linking.open ? address : undefined}
            choose={setOptions}
            anyAccounts={rows.length > 0}
            close={close}
          />
        );
      case "linked":
        return (
          <>
            <p role="status">
              {t("linked", {
                count: step.devices.length,
                names: step.devices.map((d) => d.name).join(", "),
              })}
            </p>
            {error && <Notice tone="danger">{error}</Notice>}
            <div class="actions">
              <Button variant="primary" onClick={close}>
                {t("done")}
              </Button>
              <Button busy={busy} onClick={addAnother}>
                {t("another")}
              </Button>
            </div>
          </>
        );
      case "ended":
        return (
          <>
            <p role="status">{t("ended", { count: step.computers, joined: step.joined })}</p>
            {error && <Notice tone="danger">{error}</Notice>}
            <div class="actions">
              <Button variant="primary" busy={busy} onClick={() => make()}>
                {t("makeAgain")}
              </Button>
              <Button onClick={close}>{t("close")}</Button>
            </div>
          </>
        );
      default: {
        const _exhaustive: never = step;
        return _exhaustive;
      }
    }
  };

  return (
    <ConfigDialog title={t("title")} close={close}>
      <div class="devices-add" ref={box}>
        {props.children}
        {body()}
        {spare.map((code) => (
          <SpareCode key={code.id} code={code} reload={reload} />
        ))}
      </div>
    </ConfigDialog>
  );
}

function Making(props: { error?: string; busy: boolean; make: () => Promise<void>; close: () => void }) {
  return (
    <>
      {props.error ? (
        <Notice tone="danger">{props.error}</Notice>
      ) : (
        <p class="devices-muted" role="status">
          {t("making")}
        </p>
      )}
      <div class="actions">
        {props.error && (
          <Button variant="primary" busy={props.busy} onClick={() => props.make()}>
            {t("tryAgain")}
          </Button>
        )}
        <Button onClick={props.close}>{t("close")}</Button>
      </div>
    </>
  );
}

function Command(props: {
  made: Made;
  joined: number;
  address?: LinkAddress;
  choose: (options: "several" | "accounts") => void;
  anyAccounts: boolean;
  close: () => void;
}) {
  const { code, command } = props.made;
  const gives = code.limited_to?.length;
  const one = code.computers === 1;
  return (
    <>
      <p>{t("run")}</p>
      <CommandLine command={command} />
      <p class="devices-muted">
        {rich(t("code", { count: code.computers, joined: props.joined }), {
          time: <Time value={code.expires_at} />,
        })}{" "}
        {gives !== undefined && (gives === 0 ? t("givesNone") : t("gives", { count: gives }))} {t("once")}
      </p>
      <p class="devices-muted">{t("needsPluxy")}</p>
      {one && props.address && props.address.kind !== "closed" && <WithoutCode address={props.address} />}
      <div class="actions">
        <Button variant="primary" onClick={props.close}>
          {t("done")}
        </Button>
        {one && (
          <Button variant="ghost" onClick={() => props.choose("several")}>
            {t("several")}
          </Button>
        )}
        {one && props.anyAccounts && (
          <Button variant="ghost" onClick={() => props.choose("accounts")}>
            {t("someAccounts")}
          </Button>
        )}
      </div>
    </>
  );
}

function SpareCode(props: { code: JoinCode; reload: () => void }) {
  const { api, unauthorized } = useKit();
  const [error, setError] = useState<string>();
  const { code } = props;
  const revoke = async () => {
    setError(undefined);
    const r = await api.revokeJoinCode(code.id);
    if (r.status === 401) return unauthorized();
    if (r.status !== 404 && (r.status >= 300 || r.status === 0))
      setError(r.error?.message ?? `HTTP ${r.status}`);
    props.reload();
  };
  return (
    <div class="devices-spare" data-part="spare-code">
      <p class="devices-muted">
        {rich(t("stillWorks", { count: code.computers }), { time: <Time value={code.expires_at} /> })}
      </p>
      <ConfirmButton question={t("revokeQuestion")} onConfirm={revoke}>
        {t("revoke")}
      </ConfirmButton>
      {error && <Notice tone="danger">{error}</Notice>}
    </div>
  );
}

function Options(props: {
  choose: "several" | "accounts";
  rows: readonly LentRow[];
  busy: boolean;
  error?: string;
  make: (ask: JoinCodeAsk) => Promise<void>;
  back: () => void;
}) {
  const { rows } = props;
  const [computers, setComputers] = useState(props.choose === "several" ? "2" : "1");
  const [lasts, setLasts] = useState<Lasts>("3600");
  const [accounts, setAccounts] = useState<string[] | null>(
    props.choose === "accounts" ? rows.map((r) => r.id) : null,
  );
  const [bad, setBad] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    const count = Number(computers);
    const wrong = !Number.isInteger(count) || count < 1 || count > MOST_COMPUTERS;
    setBad(wrong);
    if (wrong) return;
    const known = accounts?.filter((id) => rows.some((r) => r.id === id));
    await props.make({ computers: count, seconds: Number(lasts), ...(known && { limited_to: known }) });
  };
  return (
    <form class="devices-add-form" noValidate onSubmit={submit}>
      <label class="field" data-part="field">
        <span class="label">{t("computers")}</span>
        <input
          type="number"
          inputMode="numeric"
          min={1}
          max={MOST_COMPUTERS}
          value={computers}
          aria-invalid={bad ? "true" : undefined}
          onInput={(e) => setComputers(e.currentTarget.value)}
        />
      </label>
      <div class="field">
        <span class="label" aria-hidden="true">
          {t("lasts")}
        </span>
        <SegmentedControl
          label={t("lasts")}
          choices={LASTS.map(([value, name]) => ({ value, label: t(name) }))}
          value={lasts}
          onChange={setLasts}
        />
      </div>
      {rows.length > 0 && (
        <div class="field" data-part="accounts">
          <span class="label" aria-hidden="true">
            {accessTitle()}
          </span>
          <AccountChoice rows={rows} limit={accounts ?? undefined} busy={false} onChange={setAccounts} />
        </div>
      )}
      {bad && <Notice tone="danger">{t("badComputers")}</Notice>}
      {props.error && <Notice tone="danger">{props.error}</Notice>}
      <div class="actions">
        <Button variant="primary" type="submit" busy={props.busy}>
          {t("make")}
        </Button>
        <Button disabled={props.busy} onClick={props.back}>
          {t("back")}
        </Button>
      </div>
    </form>
  );
}

function OwnAddress(props: {
  address: string;
  change: (address: string) => void;
  busy: boolean;
  error?: string;
  make: () => Promise<void>;
  close: () => void;
  children: ComponentChildren;
}) {
  const [missing, setMissing] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    setMissing(!props.address.trim());
    if (props.address.trim()) await props.make();
  };
  return (
    <form class="devices-add-form" onSubmit={submit}>
      {props.children}
      <label class="field" data-part="field">
        <span class="label">{t("ownAddress")}</span>
        <input
          type="text"
          spellcheck={false}
          autocomplete="off"
          value={props.address}
          placeholder={t("ownAddressPlaceholder")}
          aria-invalid={missing ? "true" : undefined}
          onInput={(e) => props.change(e.currentTarget.value)}
        />
      </label>
      {missing && <Notice tone="danger">{t("needsAddress")}</Notice>}
      {props.error && <Notice tone="danger">{props.error}</Notice>}
      <div class="actions">
        <Button type="submit" busy={props.busy}>
          {t("make")}
        </Button>
        <Button onClick={props.close}>{t("close")}</Button>
      </div>
    </form>
  );
}

export const kindName = (kind: HomeAddress["kind"]): string =>
  kind === "tailnet" ? t("tailnet") : kind === "home" ? t("homeNetwork") : t("otherNetwork");

export function CommandLine(props: { command: string }) {
  return (
    <div class="devices-command-line">
      <code class="mono">{props.command}</code>
      <CopyButton value={props.command} name={t("copyCommand")} />
    </div>
  );
}

function ListedCommand(props: { addresses: readonly HomeAddress[] }) {
  const [chosen, setChosen] = useState(props.addresses[0]?.url);
  const shown = props.addresses.find((a) => a.url === chosen) ?? props.addresses[0];
  if (!shown) return null;
  return (
    <div class="devices-command">
      <span class="devices-muted">{t("onDevice")}</span>
      <CommandLine command={linkCommand(shown.url)} />
      {props.addresses.length > 1 && (
        <SegmentedControl
          label={t("addressChoice")}
          choices={props.addresses.map((a) => ({
            value: a.url,
            label: `${kindName(a.kind)} ${new URL(a.url).host}`,
          }))}
          value={shown.url}
          onChange={setChosen}
        />
      )}
    </div>
  );
}

export function LinkHowTo(props: { address: LinkAddress }) {
  const a = props.address;
  switch (a.kind) {
    case "listed":
      return <ListedCommand addresses={a.addresses} />;
    case "reached":
      return (
        <div class="devices-command">
          <span class="devices-muted">{t("onDevice")}</span>
          <CommandLine command={linkCommand(a.address)} />
        </div>
      );
    case "closed":
      return <NoAddress why={a.why} note={a.note} />;
    default: {
      const _exhaustive: never = a;
      return _exhaustive;
    }
  }
}

export function WithoutCode(props: { address: LinkAddress }) {
  return (
    <details class="devices-report">
      <summary>{t("withoutCode")}</summary>
      <LinkHowTo address={props.address} />
      <p class="devices-muted devices-how">{t("asksHere")}</p>
    </details>
  );
}

function NoAddress(props: { why: NoAddressWhy; note?: NetworkNote }) {
  const network = <a href="#/settings/network">{t("network")}</a>;
  switch (props.why) {
    case "loopback":
      return (
        <Notice tone="warn">
          <p>{t("local")}</p>
          <p>
            {rich(t("localHow"), {
              network: <a href="#/settings/network">{t("openToOthers")}</a>,
              sharing: <a href="#/settings/remote">{t("remoteAccess")}</a>,
            })}
          </p>
        </Notice>
      );
    case "needs_https":
      if (props.note) {
        return (
          <Notice tone="warn">
            <p>{t("needsHttpsNoNetwork")}</p>
            <p>{props.note.message}</p>
            {props.note.fix && <p>{t("noteFix", { fix: props.note.fix })}</p>}
            <p>{rich(t("needsHttpsHow"), { network })}</p>
          </Notice>
        );
      }
      return (
        <Notice tone="warn">
          <p>{t("needsHttps")}</p>
          <p>{rich(t("needsHttpsHow"), { network })}</p>
        </Notice>
      );
    case "no_address":
      return (
        <Notice tone="warn">
          <p>{t("noAddress")}</p>
          <p>{rich(t("noAddressHow"), { network })}</p>
        </Notice>
      );
    default: {
      const _exhaustive: never = props.why;
      return _exhaustive;
    }
  }
}
