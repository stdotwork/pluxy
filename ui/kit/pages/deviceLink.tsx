import type { ComponentChildren, RefObject } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type {
  HomeNearby,
  HomesNearby,
  KnownAddress,
  LinkAttempt,
  LinkEnded,
  LinkStatus,
  UnlinkReply,
} from "../api/devices";
import { Button, StateChip } from "../base";
import { homePanel } from "../homeLink";
import { answerWithin, type Reply } from "../host";
import { Icon } from "../icons";
import { isEveryHost, isLoopbackHost } from "../loopback";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { ConfirmButton, Facts, Notice, Time, useKit, when } from "../ui";
import { kindName } from "./addComputer";
import { type Computer, shownNames } from "./computers";
import { Panel, Section } from "./detailPane";
import { StatusLine } from "./devicePanel";
import { codeEnd, homeName, type LinkInput, readLinkInput, withPort } from "./devices.helpers";
import { useHere } from "./devicesMap";
import { READ_MS } from "./home.helpers";
import { SettingGroup } from "./settingGroup";
import { pageTitle } from "./titles";
import { viewCache } from "./visits";

const t = strings("deviceLink", {
  linkTo: "Link to your home",
  makeHome: "Make this pluxy your home",
  recovery: "Move or replace your home",
  makeHomeAbout: "For a new computer that is always on, or when your old home is gone.",
  codeOrAddress: "Join code or address",
  codeOrAddressFrom: "On your home, choose Add a computer to get a join code.",
  codeOrAddressPlaceholder: "pxj_… or 192.168.1.20",
  panelLink: "You pasted a panel link. Check that your home is at {address}.",
  localPanel:
    "{address} points to the computer running this pluxy. If your home is on another computer, get a join code there.",
  fixPanel: "Use this address",
  invalidAddress: "Paste a join code or enter just your home's address, such as 192.168.1.20:7589.",
  name: "Name for this computer",
  ask: "Ask to link",
  join: "Link",
  cancel: "Cancel",
  nearby: "Nearby homes",
  looking: "Looking for nearby homes…",
  lookAgain: "Look again",
  found: { one: "Found 1 home.", other: "Found {count} homes." },
  noneNearby: "No home found. On your home, choose Add a computer, then look again.",
  noneOnline: "No other computer is online. Turn on the one your home runs on, then look again.",
  cannotLook: "pluxy cannot look for homes from this computer. A join code or address still works.",
  mayMiss: "No home found, but this search can miss one. A join code or address still works.",
  stoppedEarly:
    "pluxy looked at {checked} of {online} computers. If your home is not here, use its join code or address.",
  unanswered: {
    one: "1 of {online} computers did not answer. If it is your home, look again.",
    other: "{count} of {online} computers did not answer. If one is your home, look again.",
  },
  noneAnswered: {
    one: "The one computer online did not answer. Look again, or use a join code or address.",
    other: "None of the {count} computers online answered. Look again, or use a join code or address.",
  },
  lookFailed: "pluxy could not look for homes. A join code or address still works.",
  noteFix: "To fix: {fix}.",
  onMachine: "on {machine}",
  foundThrough: "found through {method}",
  takes: "Taking link requests",
  notTaking: "Not taking link requests now",
  duplicate: "Another machine claims to be this same home: check which one is yours.",
  pickedClosed:
    "{name} is not taking link requests now. On it, open Devices and choose Add a computer, then ask here.",
  needsCodeOrAddress: "Paste a join code or address.",
  closed:
    "That pluxy is not taking link requests now. On it, open Devices, choose Add a computer, then ask again.",
  unreachable:
    "Nothing answered at that address. Check it, and that your home runs and this computer can reach it.",
  needsHttps: "That address is not on your local network. Use your home's https:// address or a join code.",
  notAHome: "What answered at that address is not a pluxy home. Check the address.",
  wentWrong: "A problem in this pluxy stopped the link.",
  homeNotRunning:
    "Your home's computer answers, but pluxy on it does not. Check that pluxy runs there, then try again.",
  homeBlocked:
    "Your home does not answer, though this computer is on its network. Most likely a firewall there blocks pluxy, or it is asleep. On your home, choose Add a computer, then It does not work, to see how to let pluxy through.",
  homeOff:
    "Your home's computer is not on this network now. Check that it is on. If it is, this network keeps its computers apart, as guest networks do: use Tailscale on both.",
  homeElsewhere:
    "This computer is not on your home's network. Connect both to the same one, or use Tailscale on both and make another join code.",
  codeUnreachable:
    "Your home did not answer at any address in this join code. Check that it runs and that this computer can reach it.",
  details: "Details",
  codeUsed: "This join code is used up.",
  codeExpired: "This join code ran out.",
  codeRevoked: "This join code was revoked.",
  codeEnded: "This join code no longer works.",
  codeRetry: "{reason} On your home, choose Add a computer for a new one.",
  joining:
    "Linking… This cannot be cancelled until your home answers or pluxy stops waiting for it. Once linked, you can unlink it.",
  asking:
    "Asking your home… This cannot be cancelled until your home answers or pluxy stops waiting for it. Once your home has the request, you can cancel it.",
  underWay: "Linking to {address}, started {time}. Your home has not answered yet.",
  underWayName: "Linking to the address you gave, started {time}. Your home has not answered yet.",
  underWayCode: "Linking with a join code, started {time}. Your home has not answered yet.",
  underWayResult:
    "The result shows here. This cannot be cancelled until your home answers or pluxy stops waiting for it.",
  tryFailed: "Linking failed {time}: {message}",
  tryFailedAt: "Linking to {address} failed {time}: {message}",
  askerLeft:
    "The page or command that started it closed before your home answered. Link again, with the same join code if you used one.",
  waitingTitle: "Waiting for your home",
  waitingFor: "Waiting for {home} to approve",
  waitingHow:
    "On {home}, open Devices and check that it shows the same three words, then approve it. Or run {command} there.",
  expires: "Expires {time}",
  cancelRequest: "Cancel request",
  away: "Cannot reach {home}",
  reconnecting: "Existing sign-ins may work until they expire. pluxy keeps trying to reconnect.",
  reconnectNow: "Reconnect now",
  requesting: "Requesting a retry…",
  requested: "Retry requested. Still offline.",
  connecting: "Connecting…",
  changed: "The connection changed. Check the current home before trying again.",
  retryFailed: "Couldn’t request a retry. pluxy will keep trying automatically.",
  checkHome: "Check that pluxy is running at home and both computers can reach each other.",
  checkSince: "Trying to connect since",
  gone: "Is it gone for good? This computer can take its place.",
  about: "About",
  address: "Address",
  version: "pluxy",
  linked: "Linked",
  moved: "New home or new address? Paste its join code or address",
  switchHome: "This computer stays linked to {home} until the new home accepts the code.",
  switchAccess:
    "If you switch, this computer stops using accounts and tool keys from your old home. Keys made here still work.",
  switchPending: {
    one: "1 usage report will stay on this computer. Your new home won’t receive it.",
    other: "{count} usage reports will stay on this computer. Your new home won’t receive them.",
  },
  switchUsage: "Any usage reports waiting for your old home will stay on this computer.",
  switchCode:
    "An address only works for your current home. To switch, choose Add a computer on your new home and paste its join code here.",
  switchUpdate:
    "This version can’t check a new code before unlinking. Update pluxy on this computer, then paste the new home’s join code here.",
  switchEnded:
    "{reason} You’re still linked to your old home. On your new home, choose Add a computer for a fresh code.",
  switchUnreachable:
    "You’re still linked to your old home. Check that pluxy is running on your new home and this computer can reach it, then try the code again.",
  switchUnknown: "Couldn’t confirm the switch. Check your current home before trying again.",
  switchNow: "Switch to your new home",
  useAddress: "Connect",
  needsNewAddress: "Paste the join code or the address first.",
  addresses: "Addresses of your home",
  inUse: "in use",
  given: "given by you",
  machine: "{role} · {name}",
  atHome: "At home",
  direct: "Requests go straight to providers. Your home manages shared sign-ins.",
  accounts: "Accounts",
  ready: "{count} ready",
  usage: "Usage",
  pending: { one: "1 record awaiting confirmation", other: "{count} records awaiting confirmation" },
  noneQueued: "None queued",
  routing: "Home routing",
  lastApplied: "Last applied this session",
  confirmed: "Confirmed this session",
  missing: "Not reported",
  unknown: "Unknown",
  applying: "Applying new routing…",
  incompatible: "Incompatible routing. Check pluxy versions on both computers.",
  failed: "Couldn’t apply new routing.",
  config: "Open Config file",
  openHome: "Open your home",
  unlink: "Unlink",
  unlinkQuestion: "Unlink from {home}? This pluxy stops using its accounts at once.",
  notTold:
    "{home} could not be reached, so it still lists this pluxy as a device. Remove it there in Devices.",
  endedUnlinkedByHome:
    "{home} unlinked this pluxy {time}. Local keys and request history stay here. In {tools}, replace any keys from that home. Use local accounts or add one in {accounts}. For a new join code on the home you want, choose Devices, then Add a computer. Paste it here under Link to your home.",
  endedMoved:
    "Your home moved from {home} to {to} {time}. On {to}, choose Devices, then Add a computer. Paste the code here. In {tools}, replace any keys from your old home. Keys made here still work.",
  endedUnlinked: "This pluxy was unlinked from {home} {time}.",
  endedWithdrawn: "The link request to {home} was withdrawn {time}.",
  endedDeclined: "{home} declined the link request {time}.",
  endedExpired: "The link request to {home} expired {time}, before anyone approved it.",
  endedFailed: "Linking to {home} failed {time}: {message}",
  stoppedAnswering:
    "Its address no longer answers as a pluxy home. Check that pluxy runs there, then ask again.",
  notSaved:
    "Your home approved it, but this pluxy could not save the link. Check that its disk has space and that pluxy may write to its folder, then ask again.",
  notFinished: "This pluxy could not finish the link.",
});

type Run = (call: () => Promise<Reply<unknown>>) => Promise<Reply<unknown> | undefined>;

export interface LinkFailure {
  text: string;
  details?: string;
}

export function useLinkRun(
  reload: () => void,
  failure: (r: Reply<unknown>) => LinkFailure = (r) => ({ text: rawError(r) }),
): { error?: LinkFailure; busy: boolean; run: Run; clear(): void } {
  const { unauthorized } = useKit();
  const [error, setError] = useState<LinkFailure>();
  const [busy, setBusy] = useState(false);
  const run: Run = async (call) => {
    setError(undefined);
    setBusy(true);
    const r = await call();
    setBusy(false);
    if (r.status === 401) {
      unauthorized();
      return undefined;
    }
    if (r.status >= 300 || r.status === 0) setError(failure(r));
    reload();
    return r;
  };
  return { error, busy, run, clear: () => setError(undefined) };
}

const isUnlinkReply = (body: unknown): body is UnlinkReply =>
  typeof body === "object" && body !== null && "home_told" in body && typeof body.home_told === "boolean";

const CODE_ENDED = {
  used: "codeUsed",
  expired: "codeExpired",
  revoked: "codeRevoked",
  other: "codeEnded",
} as const;

export const rawError = (r: Reply<unknown>): string => problem(r) ?? `HTTP ${r.status}`;

const fromTheHome = (message: string) => /^(your|the) home says: /.test(message);

function explained(
  error: { code?: string; message: string },
  method: "address" | "code" | "switch",
): LinkFailure {
  const { code, message } = error;
  if (
    method === "switch" &&
    code &&
    ["home_unreachable", "home_not_running", "home_blocked", "home_off", "home_elsewhere"].includes(code)
  )
    return { text: t("switchUnreachable"), details: message };
  switch (code) {
    case "code_ended":
      return {
        text: t(method === "switch" ? "switchEnded" : "codeRetry", {
          reason: t(CODE_ENDED[codeEnd(message)]),
        }),
      };
    case "link_closed":
      return { text: t("closed") };
    case "asker_left":
      return { text: t("askerLeft") };
    case "home_unreachable":
      return { text: t(method === "address" ? "unreachable" : "codeUnreachable"), details: message };
    case "home_not_running":
      return { text: t("homeNotRunning"), details: message };
    case "home_blocked":
      return { text: t("homeBlocked"), details: message };
    case "home_off":
      return { text: t("homeOff"), details: message };
    case "home_elsewhere":
      return { text: t("homeElsewhere"), details: message };
    case "home_refused":
      if (fromTheHome(message)) break;
      return { text: t("notAHome"), details: message };
    case "invalid_request":
      if (!message.startsWith("plain http ")) break;
      return { text: t("needsHttps"), details: message };
    case "internal":
    case "unavailable":
      return { text: t("wentWrong"), details: message };
  }
  return { text: message };
}

const linkFailure =
  (joins: boolean) =>
  (r: Reply<unknown>): LinkFailure =>
    r.error ? explained(r.error, joins ? "code" : "address") : { text: rawError(r) };

function FailureDetails(props: { children: string; home?: string }) {
  const p = usePrivacy();
  return (
    <details class="devices-report">
      <summary>{t("details")}</summary>
      {p.text(props.children, [props.home])}
    </details>
  );
}

export function LinkError(props: { error: LinkFailure }) {
  const p = usePrivacy();
  const { text, details } = props.error;
  return (
    <Notice tone="danger">
      {p.text(text)}
      {details && <FailureDetails>{details}</FailureDetails>}
    </Notice>
  );
}

function explainedEnd(message = ""): LinkFailure {
  if (fromTheHome(message)) return { text: message };
  const details = message || undefined;
  if (message.startsWith("link: saving ")) return { text: t("notSaved"), details };
  if (/ did not answer as a pluxy home: | answered with more than \d+ bytes/.test(message))
    return { text: t("stoppedAnswering"), details };
  return { text: t("notFinished"), details };
}

export function endedText(e: LinkEnded): {
  home: string;
  key: Parameters<typeof t>[0];
  failure?: LinkFailure;
} {
  const home = homeName(e.home);
  switch (e.why) {
    case "unlinked_by_home":
      return { home, key: e.moved_to ? "endedMoved" : "endedUnlinkedByHome" };
    case "unlinked":
      return { home, key: e.message?.includes("withdrawn") ? "endedWithdrawn" : "endedUnlinked" };
    case "declined":
      return { home, key: "endedDeclined" };
    case "expired":
      return { home, key: "endedExpired" };
    case "failed":
      return { home, key: "endedFailed", failure: explainedEnd(e.message) };
    default: {
      const _exhaustive: never = e.why;
      return _exhaustive;
    }
  }
}

export function EndedNotice(props: { ended: LinkEnded }) {
  const p = usePrivacy();
  const { home, key, failure } = endedText(props.ended);
  const tone = key === "endedMoved" || key === "endedFailed" || key === "endedDeclined" ? "warn" : "muted";
  return (
    <Notice tone={tone}>
      {rich(
        t(key, {
          home: p.id(home),
          to: p.id(props.ended.moved_to ?? ""),
          message: p.text(failure?.text ?? "", [home]),
        }),
        {
          time: <Time value={props.ended.at} />,
          accounts: <a href="#/accounts">{pageTitle("accounts")}</a>,
          tools: <a href="#/tools">{pageTitle("tools")}</a>,
        },
      )}
      {failure?.details && <FailureDetails home={home}>{failure.details}</FailureDetails>}
    </Notice>
  );
}

function AttemptNotice(props: { attempt: LinkAttempt }) {
  const p = usePrivacy();
  const { started_at, ended_at, join_code = false, code, error } = props.attempt;
  const address = p.text(props.attempt.address);
  if (ended_at) {
    const { text, details } = explained({ code, message: error ?? "" }, join_code ? "code" : "address");
    const message = p.text(text);
    const says = address ? t("tryFailedAt", { address, message }) : t("tryFailed", { message });
    return (
      <Notice tone="warn">
        {rich(says, { time: <Time value={ended_at} /> })}
        {details && <FailureDetails>{details}</FailureDetails>}
      </Notice>
    );
  }
  const text = join_code ? t("underWayCode") : address ? t("underWay", { address }) : t("underWayName");
  return (
    <div role="status" data-part="link-under-way">
      <p>{rich(text, { time: <Time value={started_at} /> })}</p>
      <p class="devices-muted">{t("underWayResult")}</p>
    </div>
  );
}

type Look = { phase: "looking" } | { phase: "done"; found: HomesNearby } | { phase: "failed"; error: string };

function lookOutcome(found: HomesNearby): string[] {
  const { homes, online, checked, unanswered, note } = found;
  switch (note?.code) {
    case "no_network":
      return [t("cannotLook")];
    case "no_machines":
      return [t("noneOnline")];
  }
  const says: string[] = [];
  if (checked < online) says.push(t("stoppedEarly", { checked, online }));
  if (unanswered > 0) {
    says.push(
      unanswered === online
        ? t("noneAnswered", { count: online })
        : t("unanswered", { count: unanswered, online }),
    );
  }
  if (note) says.push(t("mayMiss"));
  else if (homes.length === 0 && says.length === 0) says.push(t("noneNearby"));
  return says;
}

function lookDetails(look: Look): string | undefined {
  if (look.phase === "failed") return look.error;
  const note = look.phase === "done" ? look.found.note : undefined;
  if (!note) return undefined;
  return note.fix ? `${note.message} ${t("noteFix", { fix: note.fix })}` : note.message;
}

const nearbyKey = (h: HomeNearby) => `${h.core_id} ${h.machine} ${h.address}`;

function NearbyHomeList(props: {
  address: string;
  disabled: boolean;
  pick: (home: HomeNearby) => void;
  found: (homes: HomeNearby[]) => void;
}) {
  const { api, unauthorized } = useKit();
  const [look, setLook] = useState<Look>({ phase: "looking" });
  const asked = useRef(0);
  const report = props.found;
  const run = async () => {
    const n = ++asked.current;
    setLook({ phase: "looking" });
    const r = await api.homesNearby();
    if (n !== asked.current) return;
    if (r.status === 401) return unauthorized();
    if (r.status >= 300 || r.status === 0 || !r.body) {
      setLook({ phase: "failed", error: rawError(r) });
      report([]);
      return;
    }
    setLook({ phase: "done", found: r.body });
    report(r.body.homes);
  };
  useEffect(() => {
    void run();
    return () => {
      asked.current++;
    };
  }, []);
  const p = usePrivacy();
  const homes = look.phase === "done" ? look.found.homes : [];
  const names = shownNames(
    homes.map((h) => ({ id: nearbyKey(h), name: h.name })),
    p,
  );
  const details = lookDetails(look);
  return (
    <fieldset
      class="devices-nearby"
      disabled={props.disabled}
      aria-busy={look.phase === "looking" ? "true" : undefined}
    >
      <legend class="label">{t("nearby")}</legend>
      {homes.length > 0 && (
        <div class="devices-nearby-list">
          {homes.map((h) => (
            <button
              key={nearbyKey(h)}
              type="button"
              class="devices-home"
              data-part="nearby-home"
              aria-pressed={props.address === h.address ? "true" : "false"}
              onClick={() => props.pick(h)}
            >
              <span class="devices-home-name">
                <b>{names.get(nearbyKey(h))}</b>
                {h.machine && h.machine !== h.name && (
                  <span class="devices-muted">{t("onMachine", { machine: p.id(h.machine) })}</span>
                )}
                <span class="devices-muted">{t("foundThrough", { method: h.method_label })}</span>
                {h.duplicate_id && <span class="devices-warn">{t("duplicate")}</span>}
              </span>
              <StateChip tone={h.link === "open" ? "good" : "muted"}>
                {t(h.link === "open" ? "takes" : "notTaking")}
              </StateChip>
            </button>
          ))}
        </div>
      )}
      <div class="devices-nearby-status" role="status" aria-live="polite" data-part="nearby-status">
        {look.phase === "looking" && <span class="devices-muted">{t("looking")}</span>}
        {homes.length > 0 && <span class="sr-only">{t("found", { count: homes.length })}</span>}
        {look.phase === "done" &&
          lookOutcome(look.found).map((says) => (
            <span key={says} class="devices-muted">
              {says}
            </span>
          ))}
        {look.phase === "failed" && <span class="devices-muted">{t("lookFailed")}</span>}
      </div>
      {details && <FailureDetails>{details}</FailureDetails>}
      <div class="devices-actions">
        <Button variant="ghost" size="small" icon="refresh" busy={look.phase === "looking"} onClick={run}>
          {t("lookAgain")}
        </Button>
      </div>
    </fieldset>
  );
}

type AddressIssue = { kind: "invalid" } | { kind: "panel"; url: URL };

const linkInputType = (value: string, hidden: boolean) =>
  hidden && /pxj_/i.test(value) ? ({ type: "password" } as const) : ({ type: "text" } as const);

function addressIssue({ address, joins }: LinkInput): AddressIssue | undefined {
  if (!address || (joins && /^[\w\s-]+$/.test(address))) return;
  const host = address.replace(/^https?:\/\//i, "");
  if (/^(?:[^:/@?#\\\s]+|\[[^/@?#\\\s]+\])(?::\d+)?\/?$/.test(host)) return;

  const at = address.indexOf("/panel/");
  if (at < 0) return { kind: "invalid" };
  const route = address.slice(at + "/panel/".length);
  if (route && !/^#\/(?:[\w-]+\/)*[\w-]*$/.test(route)) return { kind: "invalid" };

  const base = address.slice(0, at);
  const name = /^https?:\/\/([\w.-]+|\[[\da-f:.]+\])(?::[1-9]\d{0,4})?$/i.exec(base)?.[1];
  if (!name || !URL.canParse(base)) return { kind: "invalid" };
  const url = new URL(base);
  if (isEveryHost(url.hostname)) return { kind: "invalid" };
  if (!name.startsWith("[")) {
    const labels = name.replace(/\.$/, "").split(".");
    if (name.toLowerCase() !== url.hostname || labels.some((label) => !label || label.length > 63))
      return { kind: "invalid" };
  }
  return { kind: "panel", url };
}

function AddressHelp({
  issue,
  field,
  edit,
}: {
  issue: AddressIssue;
  field: RefObject<HTMLInputElement | null>;
  edit: (address: string) => void;
}) {
  const p = usePrivacy();
  if (issue.kind === "invalid") return <Notice tone="warn">{t("invalidAddress")}</Notice>;
  const address = withPort(issue.url.origin);
  const local = isLoopbackHost(issue.url.hostname);
  const useAddress = () => {
    edit(address);
    field.current?.focus();
  };
  return (
    <div class="notice devices-actions" data-tone={local ? "warn" : "info"} role="status">
      <span>
        {rich(t(local ? "localPanel" : "panelLink"), { address: <strong>{p.id(address)}</strong> })}
      </span>
      <Button size="small" onClick={useAddress}>
        {t("fixPanel")}
      </Button>
    </div>
  );
}

export function LinkToHome(
  props: {
    link: LinkStatus;
    reload: () => void;
    startOpen?: boolean;
    takeLostFocus?: boolean;
  } & ({ name: string; about: string } | { cancel: () => void }),
) {
  const { api } = useKit();
  const p = usePrivacy();
  const { attempt } = props.link;
  const underWay = attempt !== undefined && !attempt.ended_at;
  const [expanded, setOpen] = useState(props.startOpen === true && !underWay);
  const open = expanded || ("cancel" in props && !underWay);
  const [seen, setSeen] = useState<string>();
  const [address, setAddress] = useState("");
  const [found, setFound] = useState<HomeNearby[]>([]);
  const [name, setName] = useState("");
  const [missing, setMissing] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const submitter = useRef<HTMLButtonElement>(null);
  const cancelled = useRef(false);
  useLayoutEffect(() => {
    if (open) {
      if (!props.link.ended?.moved_to) field.current?.form?.scrollIntoView?.({ block: "nearest" });
      field.current?.focus();
    } else if (cancelled.current) opener.current?.focus();
  }, [open]);
  useLayoutEffect(() => {
    if (props.takeLostFocus && document.activeElement === document.body) opener.current?.focus();
  }, []);
  const input = readLinkInput(address);
  const issue = addressIssue(input);
  const act = useLinkRun(props.reload, linkFailure(input.joins));
  const [accepted, setAccepted] = useState(false);
  useEffect(() => {
    if (!underWay) setAccepted(false);
  }, [props.link]);
  const busy = act.busy || accepted;
  const progress = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (busy) progress.current?.scrollIntoView?.({ block: "nearest" });
  }, [busy]);
  const head = "name" in props && (
    <div class="devices-choice-head">
      <span class="devices-icon">
        <Icon name="devices" size={18} />
      </span>
      <div class="devices-choice-text">
        <span class="setting-name">{props.name}</span>
        <span class="setting-description">{props.about}</span>
      </div>
      {!open && !underWay && (
        <Button icon="link" buttonRef={opener} onClick={() => setOpen(true)}>
          {t("linkTo")}
        </Button>
      )}
    </div>
  );
  if (!open) {
    return (
      <div class="setting-piece devices-choice">
        {head}
        {attempt && (underWay || attempt.started_at !== seen) && <AttemptNotice attempt={attempt} />}
      </div>
    );
  }
  const picked = found.find((h) => h.address === input.address);
  const edit = (value: string) => {
    setAddress(value);
    setMissing(false);
    act.clear();
  };
  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy || issue) return;
    if (!input.address) {
      setMissing(true);
      field.current?.focus();
      return;
    }
    setMissing(false);
    const r = await act.run(() => api.linkToHome(input.address, name.trim() || undefined));
    setAccepted(r !== undefined && r.status > 0 && r.status < 300);
  };
  return (
    <div class="setting-piece devices-choice">
      {head}
      <form class="devices-link-form" onSubmit={submit}>
        <label class="field" data-part="field">
          <span class="label">{t("codeOrAddress")}</span>
          <input
            ref={field}
            {...linkInputType(address, p.on)}
            spellcheck={false}
            autocomplete="off"
            autocapitalize="none"
            enterkeyhint="go"
            value={address}
            readOnly={busy}
            placeholder={t("codeOrAddressPlaceholder")}
            aria-invalid={missing || issue?.kind === "invalid" ? "true" : undefined}
            onInput={(e) => edit(e.currentTarget.value)}
          />
          {!issue && <span class="devices-muted">{t("codeOrAddressFrom")}</span>}
        </label>
        {issue && <AddressHelp issue={issue} field={field} edit={edit} />}
        <label class="field" data-part="field">
          <span class="label">{t("name")}</span>
          <input
            type="text"
            maxLength={64}
            value={name}
            readOnly={busy}
            placeholder={p.id(props.link.name)}
            onInput={(e) => setName(e.currentTarget.value)}
          />
        </label>
        {picked?.link === "closed" && !act.error && (
          <Notice tone="warn">{t("pickedClosed", { name: p.id(picked.name) })}</Notice>
        )}
        {missing && <Notice tone="danger">{t("needsCodeOrAddress")}</Notice>}
        {act.error && <LinkError error={act.error} />}
        <div class="devices-actions">
          <Button variant="primary" type="submit" disabled={!!issue} busy={busy} buttonRef={submitter}>
            {t(input.joins ? "join" : "ask")}
          </Button>
          <Button
            disabled={busy}
            onClick={() => {
              if ("cancel" in props) return props.cancel();
              cancelled.current = true;
              if (!underWay) setSeen(attempt?.started_at);
              setOpen(false);
              setAddress("");
              act.clear();
              setMissing(false);
            }}
          >
            {t("cancel")}
          </Button>
          <p ref={progress} class="devices-muted devices-link-state" role="status">
            {busy && t(input.joins ? "joining" : "asking")}
          </p>
        </div>
        <NearbyHomeList
          address={address}
          disabled={busy}
          found={setFound}
          pick={(h) => {
            edit(h.address);
            submitter.current?.focus();
          }}
        />
      </form>
    </div>
  );
}

export function NotToldNotice(props: { home: string; dismiss: () => void; dismissLabel: string }) {
  const p = usePrivacy();
  return (
    <div class="notice devices-removed" data-tone="warn" role="alert">
      <span class="devices-removed-text">{t("notTold", { home: p.id(props.home) })}</span>
      <Button variant="ghost" onClick={props.dismiss}>
        {props.dismissLabel}
      </Button>
    </div>
  );
}

function useTakeLostFocus<T extends HTMLElement>() {
  const at = useRef<T>(null);
  useLayoutEffect(() => {
    if (document.activeElement === document.body) at.current?.focus();
  }, []);
  return at;
}

export function Waiting(props: { link: LinkStatus; reload: () => void }) {
  const { api } = useKit();
  const act = useLinkRun(props.reload);
  const title = useTakeLostFocus<HTMLSpanElement>();
  const l = props.link;
  const home = usePrivacy().id(homeName(l.home));
  return (
    <SettingGroup title={t("waitingTitle")}>
      <div class="setting-piece devices-waiting">
        <span class="devices-match">{l.match}</span>
        <span class="devices-name" ref={title} tabIndex={-1}>
          {t("waitingFor", { home })}
        </span>
        <p class="devices-muted devices-how">
          {rich(t("waitingHow", { home }), {
            command: <code class="mono">{`pluxy device approve ${l.match ?? ""}`}</code>,
          })}
        </p>
        {l.expires_at && (
          <span class="devices-muted">{rich(t("expires"), { time: <Time value={l.expires_at} /> })}</span>
        )}
        {act.error && <LinkError error={act.error} />}
        <div class="devices-actions">
          <Button busy={act.busy} onClick={() => act.run(() => api.unlink())}>
            {t("cancelRequest")}
          </Button>
        </div>
      </div>
    </SettingGroup>
  );
}

const linkKey = (l: LinkStatus) =>
  `${l.home?.core_id}:${l.linked_at}:${l.switch_revision}:${l.switch_with_code}`;

type RetryState = "idle" | "requesting" | "requested" | "changed" | "retryFailed";

const retries = viewCache(() => {
  let state: RetryState = "idle";
  const listeners = new Set<(state: RetryState) => void>();
  return {
    listeners,
    current: () => state,
    set(next: RetryState) {
      state = next;
      for (const notify of listeners) notify(next);
    },
  };
});

function ReconnectHome(props: {
  session: string;
  revision: string;
  connecting: boolean;
  reload: () => void;
}) {
  const { host, api, unauthorized } = useKit();
  const attempt = retries(host, props.session);
  const state = attempt.current();
  const [, redraw] = useState(0);
  useLayoutEffect(() => {
    const update = (next: RetryState) => {
      redraw((n) => n + 1);
      if (next !== "requesting" && next !== "idle") props.reload();
    };
    attempt.listeners.add(update);
    return () => attempt.listeners.delete(update);
  }, [attempt, props.reload]);
  const busy = state === "requesting";
  const disabled = busy || state === "requested" || props.connecting;
  const retry = async () => {
    if (disabled || attempt.current() !== state) return;
    attempt.set("requesting");
    const controller = new AbortController();
    const r = await answerWithin(
      api.reconnectHome(props.revision, controller.signal),
      READ_MS,
      t("retryFailed"),
    ).catch(() => ({ status: 0 }));
    if (!r.status) controller.abort();
    if (r.status === 401) {
      attempt.set("idle");
      return unauthorized();
    }
    if (r.status !== 202) return attempt.set(r.status === 409 ? "changed" : "retryFailed");
    attempt.set("requested");
    setTimeout(() => attempt.set("idle"), 5000);
  };
  return (
    <div class="devices-actions">
      <Button variant="primary" icon="refresh" disabled={disabled} busy={busy} onClick={retry}>
        {t("reconnectNow")}
      </Button>
      <p class="devices-muted devices-link-state" role="status">
        {props.connecting ? t("connecting") : (busy || state === "requested") && t(state)}
      </p>
      {(state === "changed" || state === "retryFailed") && <LinkError error={{ text: t(state) }} />}
    </div>
  );
}

export function HomeTrouble(props: { link: LinkStatus; reload: () => void; makeHome: () => void }) {
  const p = usePrivacy();
  const l = props.link;
  const away = useRef(false);
  if (l.connection !== "connecting") away.current = l.connection === "offline";
  if (!l.connection || l.connection === "online" || (!away.current && !l.last_error)) return null;
  const home = homeName(l.home);
  const title = t("away", { home: p.id(home) });
  const session = `${l.core_id}:${l.home?.core_id}:${l.reconnect_revision}`;
  return (
    <section class="devices-away" data-part="home-away" aria-label={title}>
      <div class="devices-away-text">
        <h2>
          <Icon name="alert" size={16} />
          {title}
        </h2>
        <p>{t("reconnecting")}</p>
      </div>
      {l.reconnect_revision && (
        <ReconnectHome
          key={session}
          session={session}
          revision={l.reconnect_revision}
          connecting={l.connection === "connecting"}
          reload={props.reload}
        />
      )}
      <HomeMoved key={linkKey(l)} link={l} reload={props.reload} />
      <div class="devices-gone">
        <span class="devices-muted">{t("gone")}</span>
        <Button onClick={props.makeHome}>{t("makeHome")}</Button>
      </div>
    </section>
  );
}

function usageQueue(count?: number) {
  if (count === 0) return t("noneQueued");
  return count && count > 0 && Number.isSafeInteger(count) ? t("pending", { count }) : t("unknown");
}

function routingStatus(sync: LinkStatus["routing_sync"]) {
  if (!sync) return t("missing");
  const last = when(sync.last_applied_at, "exact");
  const applying = sync.state === "applying" && t("applying");
  if (!last) return applying || t(sync.state === "applied" ? "confirmed" : "unknown");
  return (
    <>
      {applying && <div>{applying}</div>}
      {t("lastApplied")}
      <br />
      {last}
    </>
  );
}

export function HomePanel(props: {
  ready?: number;
  back: string;
  computer: Computer;
  link: LinkStatus;
  reload: () => void;
  notTold: (home: string) => void;
  makeHome: () => void;
  close: () => void;
  children?: ComponentChildren;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const act = useLinkRun(props.reload);
  const l = props.link;
  const home = homeName(l.home);
  const here = useHere();
  const routing = l.routing_sync?.state;
  const unlink = async () => {
    const r = await act.run(() => api.unlink());
    if (r && r.status < 300 && isUnlinkReply(r.body) && !r.body.home_told) props.notTold(home);
  };
  const facts: [string, ComponentChildren][] = [];
  if (l.home?.address) facts.push([t("address"), p.text(l.home.address, [l.home.name])]);
  if (l.home?.version) facts.push([t("version"), l.home.version]);
  if (l.linked_at) facts.push([t("linked"), <Time value={l.linked_at} />]);
  if (l.connection !== "online" && l.since)
    facts.push([t("checkSince"), <Time value={l.since} mode="exact" />]);
  return (
    <Panel
      back={props.back}
      name={props.computer.shown}
      close={props.close}
      head={
        <>
          <h2>
            <span>{props.computer.shown}</span>
          </h2>
          <StatusLine computer={props.computer} />
        </>
      }
    >
      <Section title={t("machine", { role: here, name: p.id(l.name) })}>
        <p class="dpane-quiet">{t("direct")}</p>
        <Facts
          rows={[
            [t("accounts"), props.ready === undefined ? t("unknown") : t("ready", { count: props.ready })],
            [t("usage"), usageQueue(l.usage_pending)],
            [t("routing"), routingStatus(l.routing_sync)],
          ]}
        />
        {routing === "incompatible" && <Notice tone="warn">{t("incompatible")}</Notice>}
        {(routing === "failed" || routing === "rejected") && (
          <Notice tone="warn">
            {t("failed")} <a href="#/settings/config-file">{t("config")}</a>
          </Notice>
        )}
        {l.connection === "offline" && <p class="dpane-quiet">{t("checkHome")}</p>}
      </Section>
      {props.children && <Section title={t("atHome")}>{props.children}</Section>}
      {l.connection === "online" && l.home?.address && (
        <p class="dpane-links">
          <a href={homePanel(l.home.address)}>
            {t("openHome")}
            <Icon name="arrowUpRight" size={13} />
          </a>
        </p>
      )}
      <Section title={t("about")}>
        <Facts rows={facts} />
        {(l.addresses?.length ?? 0) > 1 && <HomeAddresses addresses={l.addresses ?? []} home={home} />}
      </Section>
      <Section title={t("recovery")}>
        <p class="dpane-quiet">{t("makeHomeAbout")}</p>
        <p>
          <Button onClick={props.makeHome}>{t("makeHome")}</Button>
        </p>
      </Section>
      {act.error && <LinkError error={act.error} />}
      <footer class="dpane-foot">
        <ConfirmButton question={t("unlinkQuestion", { home: props.computer.shown })} onConfirm={unlink}>
          {t("unlink")}
        </ConfirmButton>
      </footer>
    </Panel>
  );
}

function HomeMoved(props: { link: LinkStatus; reload: () => void }) {
  const p = usePrivacy();
  const home = p.id(homeName(props.link.home));
  const revisionToLeave = props.link.switch_with_code === true && props.link.switch_revision;
  const pending = props.link.usage_pending;
  const { api } = useKit();
  const [address, setAddress] = useState("");
  const [missing, setMissing] = useState(false);
  const [conflictingCode, setConflictingCode] = useState<string>();
  const revision = useRef(0);
  const form = useRef<HTMLFormElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const input = readLinkInput(address);
  const issue = addressIssue(input);
  const act = useLinkRun(props.reload, (r) => {
    if (r.status === 409 && r.error?.code === "conflict") {
      if (!revisionToLeave) return { text: t("switchUpdate") };
      if (!input.joins) return { text: t("switchCode") };
      if (conflictingCode) return { text: t("changed") };
    }
    if (!conflictingCode) return linkFailure(input.joins)(r);
    if (!r.status || !r.error) return { text: t("switchUnknown") };
    return explained(r.error, "switch");
  });
  const edit = (value: string) => {
    revision.current++;
    setConflictingCode(undefined);
    setMissing(false);
    act.clear();
    setAddress(value);
  };
  const submit = async (e: Event) => {
    e.preventDefault();
    if (act.busy || issue || conflictingCode) return;
    setMissing(!input.address);
    if (!input.address) return act.clear();
    const submitted = revision.current;
    const r = await act.run(() => api.linkToHome(input.address));
    const d = r?.details;
    if (
      input.joins &&
      revisionToLeave &&
      r?.status === 409 &&
      r.error?.code === "conflict" &&
      typeof d === "object" &&
      d !== null &&
      "reason" in d &&
      d.reason === "already_linked"
    ) {
      act.clear();
      if (submitted === revision.current) setConflictingCode(input.address);
    }
  };
  const switchHome = () => {
    if (!conflictingCode || !revisionToLeave || act.busy) return;
    const submitted = revision.current;
    return act.run(async () => {
      const r = await api.linkStatus();
      if (
        !form.current ||
        submitted !== revision.current ||
        r.status !== 200 ||
        r.body?.state !== "linked" ||
        (r.body.connection !== "offline" && r.body.connection !== "connecting") ||
        !r.body.switch_revision ||
        r.body.switch_with_code !== true ||
        linkKey(r.body) !== linkKey(props.link)
      ) {
        setConflictingCode(undefined);
        return r;
      }
      const result = await api.switchHome(revisionToLeave, conflictingCode);
      if (result.error?.code === "code_ended") {
        setAddress("");
        field.current?.focus();
      }
      setConflictingCode(undefined);
      return result;
    });
  };
  return (
    <form ref={form} class="devices-moved" onSubmit={submit}>
      <label class="field" data-part="field">
        <span class="label">{t("moved")}</span>
        <input
          {...linkInputType(address, p.on)}
          readOnly={act.busy}
          autocapitalize="none"
          spellcheck={false}
          autocomplete="off"
          value={address}
          placeholder={t("codeOrAddressPlaceholder")}
          aria-invalid={missing || issue?.kind === "invalid" ? "true" : undefined}
          ref={field}
          onInput={(e) => edit(e.currentTarget.value)}
        />
      </label>
      <Button type="submit" busy={act.busy && !conflictingCode} disabled={!!issue || !!conflictingCode}>
        {t("useAddress")}
      </Button>
      {issue && <AddressHelp issue={issue} field={field} edit={edit} />}
      {missing && <Notice tone="danger">{t("needsNewAddress")}</Notice>}
      {conflictingCode && (
        <div class="notice devices-actions" data-tone="warn" role="alert">
          <span>{t("switchHome", { home })}</span>
          <span>{t("switchAccess")}</span>
          {pending !== 0 && (
            <span>
              {pending && pending > 0 && Number.isSafeInteger(pending)
                ? t("switchPending", { count: pending })
                : t("switchUsage")}
            </span>
          )}
          <Button variant="primary" busy={act.busy} onClick={switchHome}>
            {t("switchNow")}
          </Button>
          <Button
            disabled={act.busy}
            onClick={() => {
              edit("");
              field.current?.focus();
            }}
          >
            {t("cancel")}
          </Button>
        </div>
      )}
      {act.error && <LinkError error={act.error} />}
    </form>
  );
}

function HomeAddresses(props: { addresses: KnownAddress[]; home: string }) {
  const p = usePrivacy();
  return (
    <details class="devices-report">
      <summary>{t("addresses")}</summary>
      <ul class="devices-report-list">
        {props.addresses.map((a) => (
          <li key={a.url}>
            <code class="mono">{p.text(a.url, [props.home])}</code>
            <span class="devices-muted">
              {[
                a.in_use && t("inUse"),
                a.kind && kindName(a.kind),
                a.given && t("given"),
                a.error && p.text(a.error, [props.home]),
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          </li>
        ))}
      </ul>
    </details>
  );
}
