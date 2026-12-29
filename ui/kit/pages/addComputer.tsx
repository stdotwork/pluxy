import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { Device, DevicesReply, HomeAddress, JoinCode, JoinCodeAsk } from "../api/devices";
import { Button, SegmentedControl } from "../base";
import { rich, strings } from "../strings";
import { ConfirmButton, Notice, Time, useKit } from "../ui";
import { CommandLine } from "./commandLine";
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
import { DevicesSide } from "./devicesSide";
import { LinkedComputer } from "./linkedComputer";
import { ReachChoice, TailscaleChoice } from "./reachChoice";

const t = strings("addComputer", {
  title: "Add a computer",
  run: "On the other computer, open its pluxy, choose Devices, then Link to your home, and paste this. Or run it in a terminal there.",
  onNetwork: "That computer has to be on the same network as this one.",
  onTailnet: "That computer has to run Tailscale, signed in to the same account as here.",
  onEither:
    "That computer has to be on the same network as this one, or run Tailscale signed in to the same account.",
  waiting: "Waiting for it to join…",
  closeKeeps: "You can close this: the code keeps working.",
  code: {
    one: "This join code links one computer and ends {time}.",
    other: "This join code links {count} computers and ends {time}. {joined} joined.",
  },
  once: "Treat it like a password: pluxy cannot show it again.",
  noPluxy: "It has no pluxy yet",
  noPluxyHow:
    "Set pluxy up there first, the way you did here: there is no download yet. You can skip adding accounts there, because this pluxy lends it yours.",
  trouble: "It does not work",
  noAnswer: "It says your home does not answer",
  noAnswerHow: "A firewall on this computer may block pluxy. Let port {port} through:",
  firewallUfw: "Ubuntu, Debian and others with ufw",
  firewallCmd: "Fedora and others with firewalld",
  firewallMac: "Open System Settings, Network, Firewall, and allow pluxy to take incoming connections.",
  firewallWindows:
    "Open Windows Security, Firewall & network protection, Allow an app through firewall, and allow pluxy on private networks.",
  apart: "The computers are on different networks",
  otherNetworkHow: "Connect both computers to the same Wi-Fi or router, and not to its guest network.",
  otherNetworkTailnet: "Or connect them through Tailscale, which works from anywhere:",
  codeOver: "It says the code ran out or is used up",
  codeOverHow: {
    one: "This code expires {time} or when one computer joins, whichever comes first.",
    other: "This code expires {time} or when {count} computers have joined, whichever comes first.",
  },
  newCode: "Make another code",
  withoutCode: "Link without a join code",
  asksHere: "It then asks here, and you approve it.",
  making: "Making the command…",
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
  tryAgain: "Try again",
  gives: { one: "It gives one account only.", other: "It gives {count} accounts only." },
  givesNone: "It gives no accounts.",
  someAccounts: "Only some accounts",
  olderHome:
    "This pluxy is too old to make a join code for chosen accounts. Update it before linking this computer.",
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
  ownAddress: "An address that leads to this pluxy",
  ownAddressPlaceholder: "https://pluxy.example.com",
  needsAddress: "Give the address other computers reach this pluxy at.",
  otherWay: "Another way, such as a reverse proxy",
  onDevice: "On the device, run:",
  addressChoice: "Address of this computer",
  tailnet: "Tailnet",
  homeNetwork: "Local network",
  otherNetwork: "Other",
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
  making: ".reach-choice button, .reach-choice a, .actions button",
  several: "input",
  accounts: '[data-part="accounts"] input:checked',
  command: '[data-part="copy-button"]',
  linked: ".actions button",
  ended: ".actions button",
} as const;

interface Made {
  ask: JoinCodeAsk;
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
  os?: string;
  reload: () => void;
  close: () => void;
  start?: JoinCodeAsk;
  how?: ComponentChildren;
  title?: string;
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
  const opened = useRef(false);
  const madeHere = useRef(new Set<string>());
  const box = useRef<HTMLDivElement>(null);

  const make = async (ask: JoinCodeAsk = props.start ?? {}) => {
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
    if (ask.limited_to && made && !made.ask.limited_to && made.code.computers === 1)
      void api.revokeJoinCode(made.code.id);
    listed.current = false;
    madeHere.current.add(r.body.code.id);
    setMade({ ask, code: r.body.code, command: joinCommand(r.body.join), before: devices.devices });
    setOptions(undefined);
    if (r.body.code.computers === 1 && !devices.linking.open) {
      opened.current = true;
      await api.openLinking();
    }
    reload();
  };

  const renew = async () => {
    if (made) await api.revokeJoinCode(made.code.id);
    await make(made?.ask);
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

  const inUse = devices.requests.length + (devices.codes?.length ?? 0) > 0;
  useEffect(() => {
    if (step.kind !== "linked" || !opened.current || inUse) return;
    opened.current = false;
    void api.closeLinking().then(reload);
  }, [step.kind, inUse]);

  useEffect(() => {
    const at = box.current;
    if (!at || at.contains(document.activeElement)) return;
    const asking = at.querySelector<HTMLElement>("article button");
    (asking ?? at.querySelector<HTMLElement>(FIRST_CONTROL[step.kind]))?.focus();
  }, [step.kind, made?.code.id, spare.length, devices.requests.length]);

  const body = () => {
    switch (step.kind) {
      case "making":
        return address.kind === "closed" ? (
          <>
            <ReachChoice why={address.why} note={address.note} reload={reload} />
            <details class="devices-report">
              <summary>{t("otherWay")}</summary>
              <OwnAddress address={own} change={setOwn} busy={busy} error={error} make={make} />
            </details>
          </>
        ) : (
          <Making error={error} busy={busy} make={make} />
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
            how={props.how}
            joined={step.joined}
            address={address}
            asking={devices.linking.open}
            os={props.os}
            choose={setOptions}
            renew={renew}
            busy={busy}
            error={error}
            reload={reload}
          />
        );
      case "linked":
        return (
          <>
            {step.devices.map((d) => (
              <LinkedComputer key={d.id} device={d} rows={props.rows} reload={reload} />
            ))}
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
    <DevicesSide title={props.title ?? t("title")} close={close}>
      <div class="devices-add" ref={box}>
        {props.children}
        {body()}
        {spare.map((code) => (
          <SpareCode key={code.id} code={code} reload={reload} />
        ))}
      </div>
    </DevicesSide>
  );
}

function Making(props: { error?: string; busy: boolean; make: () => Promise<void> }) {
  return (
    <>
      {props.error ? (
        <Notice tone="danger">{props.error}</Notice>
      ) : (
        <p class="devices-muted" role="status">
          {t("making")}
        </p>
      )}
      {props.error && (
        <div class="actions">
          <Button variant="primary" busy={props.busy} onClick={() => props.make()}>
            {t("tryAgain")}
          </Button>
        </div>
      )}
    </>
  );
}

const whereToBe = (address: LinkAddress) => {
  const kinds = address.kind === "listed" ? address.addresses.map((a) => a.kind) : [];
  const [lan, tailnet] = [kinds.includes("home"), kinds.includes("tailnet")];
  if (kinds.includes("other")) return undefined;
  return lan && tailnet ? "onEither" : lan ? "onNetwork" : tailnet ? "onTailnet" : undefined;
};

function Command(props: {
  made: Made;
  how?: ComponentChildren;
  joined: number;
  address: LinkAddress;
  asking: boolean;
  os?: string;
  choose: (options: "several" | "accounts") => void;
  renew: () => Promise<void>;
  busy: boolean;
  error?: string;
  reload: () => void;
}) {
  const { code, command } = props.made;
  const { address } = props;
  const gives = code.limited_to?.length;
  const one = code.computers === 1;
  const where = whereToBe(address);
  return (
    <>
      {props.how ?? <p>{t("run")}</p>}
      <CommandLine command={command} />
      {where && <p>{t(where)}</p>}
      <p class="devices-muted">
        {rich(t("code", { count: code.computers, joined: props.joined }), {
          time: <Time value={code.expires_at} />,
        })}{" "}
        {gives !== undefined && (gives === 0 ? t("givesNone") : t("gives", { count: gives }))} {t("once")}
      </p>
      <p class="devices-waiting" role="status">
        <span class="joined-wait" aria-hidden="true" />
        {t("waiting")}
      </p>
      <div class="devices-helps">
        <details class="devices-report">
          <summary>{t("noPluxy")}</summary>
          <p>{t("noPluxyHow")}</p>
        </details>
        <Trouble code={code} address={address} os={props.os} renew={props.renew} busy={props.busy} />
        {one && props.asking && address.kind !== "closed" && (
          <WithoutCode address={address} reload={props.reload} />
        )}
      </div>
      {props.error && <Notice tone="danger">{props.error}</Notice>}
      <div class="actions">
        {one && (
          <Button variant="ghost" onClick={() => props.choose("several")}>
            {t("several")}
          </Button>
        )}
        {one && (
          <Button variant="ghost" onClick={() => props.choose("accounts")}>
            {t("someAccounts")}
          </Button>
        )}
        <span class="devices-muted">{t("closeKeeps")}</span>
      </div>
    </>
  );
}

function Firewall(props: { os?: string; port: number }) {
  if (props.os === "darwin") return <p>{t("firewallMac")}</p>;
  if (props.os === "windows") return <p>{t("firewallWindows")}</p>;
  return (
    <>
      <p class="devices-muted">{t("firewallUfw")}</p>
      <CommandLine command={`sudo ufw allow ${props.port}/tcp`} />
      <p class="devices-muted">{t("firewallCmd")}</p>
      <CommandLine
        command={`sudo firewall-cmd --permanent --add-port=${props.port}/tcp && sudo firewall-cmd --reload`}
      />
    </>
  );
}

function Trouble(props: {
  code: JoinCode;
  address: LinkAddress;
  os?: string;
  renew: () => Promise<void>;
  busy: boolean;
}) {
  const listed = props.address.kind === "listed" ? props.address.addresses : [];
  const local = listed.find((a) => a.kind === "home");
  const port = Number(local && new URL(local.url).port) || 7589;
  return (
    <details class="devices-report devices-trouble">
      <summary>{t("trouble")}</summary>
      {local && (
        <section>
          <h3>{t("noAnswer")}</h3>
          <p>{t("noAnswerHow", { port })}</p>
          <Firewall os={props.os} port={port} />
        </section>
      )}
      {listed.length > 0 && (
        <section>
          <h3>{t("apart")}</h3>
          {local && <p>{t("otherNetworkHow")}</p>}
          {listed.some((a) => a.kind === "tailnet") ? (
            <p>{t("onTailnet")}</p>
          ) : (
            <>
              <p>{t("otherNetworkTailnet")}</p>
              <TailscaleChoice reload={() => void props.renew()} />
            </>
          )}
        </section>
      )}
      <section>
        <h3>{t("codeOver")}</h3>
        <p>
          {rich(t("codeOverHow", { count: props.code.computers }), {
            time: <Time value={props.code.expires_at} />,
          })}
        </p>
        <Button size="small" busy={props.busy} onClick={() => props.renew()}>
          {t("newCode")}
        </Button>
      </section>
    </details>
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
  const [limited, setLimited] = useState(props.choose === "accounts");
  const [accounts, setAccounts] = useState<string[]>([]);
  const available = accounts.filter((id) => rows.some((r) => r.id === id));
  if (available.length !== accounts.length) setAccounts(available);
  const known = limited ? available : undefined;
  const [bad, setBad] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    const count = Number(computers);
    const wrong = !Number.isInteger(count) || count < 1 || count > MOST_COMPUTERS;
    setBad(wrong);
    if (wrong) return;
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
      <div class="field" data-part="accounts">
        <span class="label" aria-hidden="true">
          {accessTitle()}
        </span>
        <AccountChoice
          rows={rows}
          limit={known}
          start={accounts}
          busy={props.busy}
          onChange={(next) => {
            setLimited(next !== null);
            if (next) setAccounts(next);
          }}
        />
        {known?.length === 0 && <strong>{t("givesNone")}</strong>}
      </div>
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
}) {
  const [missing, setMissing] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    setMissing(!props.address.trim());
    if (props.address.trim()) await props.make();
  };
  return (
    <form class="devices-add-form" onSubmit={submit}>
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
      </div>
    </form>
  );
}

export const kindName = (kind: HomeAddress["kind"]): string =>
  kind === "tailnet" ? t("tailnet") : kind === "home" ? t("homeNetwork") : t("otherNetwork");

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

export function LinkHowTo(props: { address: LinkAddress; reload: () => void }) {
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
      return <ReachChoice why={a.why} note={a.note} reload={props.reload} />;
    default: {
      const _exhaustive: never = a;
      return _exhaustive;
    }
  }
}

export function WithoutCode(props: { address: LinkAddress; reload: () => void }) {
  return (
    <details class="devices-report">
      <summary>{t("withoutCode")}</summary>
      <LinkHowTo address={props.address} reload={props.reload} />
      <p class="devices-muted devices-how">{t("asksHere")}</p>
    </details>
  );
}
