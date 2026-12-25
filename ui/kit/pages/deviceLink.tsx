import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type {
  HomeNearby,
  HomesNearby,
  KnownAddress,
  LinkAttempt,
  LinkEnded,
  LinkStatus,
  TakeOverReply,
  UnlinkReply,
} from "../api/devices";
import { Button, StateChip } from "../base";
import { homePanel } from "../homeLink";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { ConfirmButton, Facts, Notice, Time, useKit } from "../ui";
import { kindName } from "./addComputer";
import { type Computer, shownNames } from "./computers";
import { ConfigDialog } from "./configDialog";
import { Panel, Section } from "./detailPane";
import { StatusLine } from "./devicePanel";
import { codeEnd, homeName, readLinkInput } from "./devices.helpers";
import { SettingGroup } from "./settingGroup";

const t = strings("deviceLink", {
  backToMap: "Back to the map",
  linkTo: "Link to a home",
  makeHome: "Make this pluxy the home",
  recovery: "Replace a lost home",
  restore: "Restore sign-ins from a backup",
  makeHomeAbout: "Only if your old home is gone for good. Your other devices will need to link here.",
  makeHomeTitle: "Make this pluxy the home?",
  makeHomeText:
    "This pluxy unlinks from its old home and takes the sign-ins in the backup folder as its own. Other devices then unlink and link to this pluxy. The backup is a copy of the old home's account files.",
  makeHomeFolder: "Backup folder",
  makeHomePicked: "{folder}: {count} sign-ins",
  makeHomeNone: "That folder holds no account records.",
  makeHomeBad: "A file in that folder is not an account record.",
  makeHomeTooLarge:
    "The account records in that folder total more than 1 MiB, the most pluxy takes at once. Pick a folder that holds a copy of the old home's account files.",
  makeHomeNow: "Take these sign-ins",
  madeHome: "This pluxy is the home now, with {count} sign-ins.",
  madeHomeMovesCancelled:
    "Moves to the old home cancelled, as the backup has no working copy from them: {accounts}. This pluxy keeps and refreshes them.",
  codeOrAddress: "Join code or address",
  codeOrAddressFrom: "On your home, choose Add a computer to get a join code.",
  codeOrAddressPlaceholder: "pxj_… or 192.168.1.20",
  addressPlaceholder: "http://192.168.1.20:7589",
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
  needsHttps: "That address is not on your home network. Use your home's https:// address or a join code.",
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
  codeUsed: "This join code is used up. On your home, choose Add a computer for a new one.",
  codeExpired: "This join code ran out. On your home, choose Add a computer for a new one.",
  codeRevoked: "This join code was revoked. On your home, choose Add a computer for a new one.",
  codeEnded: "This join code no longer works. On your home, choose Add a computer for a new one.",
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
  reconnecting:
    "Your tools here keep working with the sign-ins this computer already has. One that runs out waits until the home is back. pluxy keeps trying to reconnect.",
  gone: "Is it gone for good? Another computer can take its place.",
  about: "About",
  address: "Address",
  version: "pluxy",
  linked: "Linked",
  moved: "Did your home move? Give its new address",
  useAddress: "Use this address",
  needsNewAddress: "Give your home's new address.",
  addresses: "Addresses of your home",
  inUse: "in use",
  given: "given by you",
  usesAccounts: "This computer uses your home's accounts and sends its requests straight to the providers.",
  openHome: "Open your home",
  unlink: "Unlink",
  unlinkQuestion: "Unlink from {home}? This pluxy stops using its accounts at once.",
  notTold:
    "{home} could not be reached, so it still lists this pluxy as a device. Remove it there in Devices.",
  endedUnlinkedByHome: "{home} unlinked this pluxy {time}.",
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

interface LinkFailure {
  text: string;
  details?: string;
}

function useLinkRun(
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

const rawError = (r: Reply<unknown>): string => r.error?.message ?? `HTTP ${r.status}`;

const HOME_SAYS = "the home says: ";

function explained(error: { code?: string; message: string }, joins: boolean): LinkFailure {
  const { code, message } = error;
  switch (code) {
    case "code_ended":
      return { text: t(CODE_ENDED[codeEnd(message)]) };
    case "link_closed":
      return { text: t("closed") };
    case "asker_left":
      return { text: t("askerLeft") };
    case "home_unreachable":
      return { text: t(joins ? "codeUnreachable" : "unreachable"), details: message };
    case "home_not_running":
      return { text: t("homeNotRunning"), details: message };
    case "home_blocked":
      return { text: t("homeBlocked"), details: message };
    case "home_off":
      return { text: t("homeOff"), details: message };
    case "home_elsewhere":
      return { text: t("homeElsewhere"), details: message };
    case "home_refused":
      if (message.startsWith(HOME_SAYS)) break;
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
    r.error ? explained(r.error, joins) : { text: rawError(r) };

function FailureDetails(props: { children: string; home?: string }) {
  const p = usePrivacy();
  return (
    <details class="devices-report">
      <summary>{t("details")}</summary>
      {p.text(props.children, [props.home])}
    </details>
  );
}

function LinkError(props: { error: LinkFailure }) {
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
  if (message.startsWith(HOME_SAYS)) return { text: message };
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
      return { home, key: "endedUnlinkedByHome" };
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
  const tone = props.ended.why === "failed" || props.ended.why === "declined" ? "warn" : "muted";
  return (
    <Notice tone={tone}>
      {rich(t(key, { home: p.id(home), message: p.text(failure?.text ?? "", [home]) }), {
        time: <Time value={props.ended.at} />,
      })}
      {failure?.details && <FailureDetails home={home}>{failure.details}</FailureDetails>}
    </Notice>
  );
}

function AttemptNotice(props: { attempt: LinkAttempt }) {
  const p = usePrivacy();
  const { started_at, ended_at, join_code = false, code, error } = props.attempt;
  const address = p.text(props.attempt.address);
  if (ended_at) {
    const { text, details } = explained({ code, message: error ?? "" }, join_code);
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

export function LinkToHome(props: {
  name: string;
  about: string;
  link: LinkStatus;
  reload: () => void;
  startOpen?: boolean;
  takeLostFocus?: boolean;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const { attempt } = props.link;
  const underWay = attempt !== undefined && !attempt.ended_at;
  const [open, setOpen] = useState(props.startOpen === true && !underWay);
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
    if (open) field.current?.focus();
    else if (cancelled.current) opener.current?.focus();
  }, [open]);
  useLayoutEffect(() => {
    if (props.takeLostFocus && document.activeElement === document.body) opener.current?.focus();
  }, []);
  const input = readLinkInput(address);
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
  const head = (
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
  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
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
            type="text"
            spellcheck={false}
            autocomplete="off"
            autocapitalize="none"
            enterkeyhint="go"
            value={address}
            readOnly={busy}
            placeholder={t("codeOrAddressPlaceholder")}
            aria-invalid={missing ? "true" : undefined}
            onInput={(e) => setAddress(e.currentTarget.value)}
          />
          <span class="devices-muted">{t("codeOrAddressFrom")}</span>
        </label>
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
          <Button variant="primary" type="submit" busy={busy} buttonRef={submitter}>
            {t(input.joins ? "join" : "ask")}
          </Button>
          <Button
            disabled={busy}
            onClick={() => {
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
            setAddress(h.address);
            setMissing(false);
            act.clear();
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

export const MAX_BACKUP_BYTES = 1 << 20;

export type BackupRead =
  | { kind: "read"; folder: string; accounts: unknown[] }
  | { kind: "none"; folder: string }
  | { kind: "refused"; problem: string };

type BackupFile = Pick<File, "name" | "size" | "webkitRelativePath" | "text">;

export async function readBackup(files: readonly BackupFile[]): Promise<BackupRead | undefined> {
  const first = files[0];
  if (!first) return undefined;
  const folder = first.webkitRelativePath.split("/")[0] ?? "";
  const list = files.filter(
    (f) => f.name.toLowerCase().endsWith(".json") && f.webkitRelativePath.split("/").length === 2,
  );
  if (list.reduce((total, f) => total + f.size, 0) > MAX_BACKUP_BYTES) {
    return { kind: "refused", problem: t("makeHomeTooLarge") };
  }
  try {
    const accounts: unknown[] = await Promise.all(
      list.map(async (f): Promise<unknown> => JSON.parse(await f.text())),
    );
    if (new TextEncoder().encode(JSON.stringify({ accounts })).length > MAX_BACKUP_BYTES) {
      return { kind: "refused", problem: t("makeHomeTooLarge") };
    }
    return accounts.length === 0 ? { kind: "none", folder } : { kind: "read", folder, accounts };
  } catch {
    return { kind: "refused", problem: t("makeHomeBad") };
  }
}

const isTakeOverReply = (body: unknown): body is TakeOverReply =>
  typeof body === "object" && body !== null && "accounts" in body && "unlinked" in body;

export function MakeHomeRow(props: { home?: string; reload: () => void; notTold: (home: string) => void }) {
  return (
    <SettingGroup title={t("recovery")}>
      <div class="setting-piece devices-choice-head">
        <span class="devices-icon devices-recovery">
          <Icon name="history" size={18} />
        </span>
        <div class="devices-choice-text">
          <span class="setting-name">{t("restore")}</span>
          <span class="setting-description">{t("makeHomeAbout")}</span>
        </div>
        <MakeHome home={props.home} reload={props.reload} notTold={props.notTold} />
      </div>
    </SettingGroup>
  );
}

function MakeHome(props: { home?: string; reload: () => void; notTold: (home: string) => void }) {
  const { api, toasts } = useKit();
  const [asking, setAsking] = useState(false);
  const [accounts, setAccounts] = useState<unknown[]>();
  const [picked, setPicked] = useState<string>();
  const [readError, setReadError] = useState<string>();
  const act = useLinkRun(props.reload);
  const readFolder = async (files: FileList | null) => {
    setReadError(undefined);
    setAccounts(undefined);
    setPicked(undefined);
    const read = await readBackup(files ? Array.from(files) : []);
    switch (read?.kind) {
      case undefined:
        return;
      case "refused":
        setReadError(read.problem);
        return;
      case "none":
        setPicked(read.folder);
        setAccounts([]);
        setReadError(t("makeHomeNone"));
        return;
      case "read":
        setPicked(read.folder);
        setAccounts(read.accounts);
        return;
      default: {
        const _exhaustive: never = read;
        return _exhaustive;
      }
    }
  };
  const confirm = async () => {
    if (!accounts || accounts.length === 0) return;
    const r = await act.run(() => api.takeOver(accounts));
    if (!r || r.status >= 300 || r.status === 0) return;
    setAsking(false);
    const body = isTakeOverReply(r.body) ? r.body : undefined;
    if (body?.unlinked && !body.home_told && props.home) props.notTold(props.home);
    const moved: unknown = body?.moves_cancelled;
    const cancelled = Array.isArray(moved) ? moved.filter((id) => typeof id === "string") : [];
    toasts?.show({
      kind: "note",
      tone: "good",
      title: t("madeHome", { count: body?.accounts.length ?? 0 }),
      ...(cancelled.length > 0
        ? { body: t("madeHomeMovesCancelled", { accounts: cancelled.join(", ") }) }
        : {}),
    });
  };
  return (
    <>
      <Button onClick={() => setAsking(true)}>{t("makeHome")}</Button>
      {asking && (
        <ConfigDialog title={t("makeHomeTitle")} close={() => setAsking(false)}>
          <p>{t("makeHomeText")}</p>
          <label class="devices-backup">
            <span>{t("makeHomeFolder")}</span>
            <input
              type="file"
              multiple
              ref={(el) => el?.setAttribute("webkitdirectory", "")}
              onChange={(e) => readFolder(e.currentTarget.files)}
            />
          </label>
          {picked && accounts && (
            <p class="devices-muted">{t("makeHomePicked", { folder: picked, count: accounts.length })}</p>
          )}
          {readError && <Notice tone="danger">{readError}</Notice>}
          {act.error && <LinkError error={act.error} />}
          <div class="actions">
            <Button variant="primary" disabled={act.busy || !accounts?.length} onClick={confirm}>
              {t("makeHomeNow")}
            </Button>
            <Button onClick={() => setAsking(false)}>{t("cancel")}</Button>
          </div>
        </ConfigDialog>
      )}
    </>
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

export function HomeTrouble(props: {
  link: LinkStatus;
  reload: () => void;
  notTold: (home: string) => void;
}) {
  const p = usePrivacy();
  const l = props.link;
  const away = useRef(false);
  if (l.connection !== "connecting") away.current = l.connection !== "online";
  if (l.connection === "online" || (!away.current && !l.last_error)) return null;
  const home = homeName(l.home);
  const title = t("away", { home: p.id(home) });
  return (
    <section class="devices-away" data-part="home-away" aria-label={title}>
      <div class="devices-away-text">
        <h2>
          <Icon name="alert" size={16} />
          {title}
        </h2>
        <p>{t("reconnecting")}</p>
        {l.last_error && <FailureDetails home={home}>{l.last_error}</FailureDetails>}
      </div>
      <HomeMoved reload={props.reload} />
      <div class="devices-gone">
        <span class="devices-muted">{t("gone")}</span>
        <MakeHome home={home} reload={props.reload} notTold={props.notTold} />
      </div>
    </section>
  );
}

export function HomePanel(props: {
  computer: Computer;
  link: LinkStatus;
  reload: () => void;
  notTold: (home: string) => void;
  close: () => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const act = useLinkRun(props.reload);
  const l = props.link;
  const home = homeName(l.home);
  const unlink = async () => {
    const r = await act.run(() => api.unlink());
    if (r && r.status < 300 && isUnlinkReply(r.body) && !r.body.home_told) props.notTold(home);
  };
  const facts: [string, ComponentChildren][] = [];
  if (l.home?.address) facts.push([t("address"), p.text(l.home.address, [l.home.name])]);
  if (l.home?.version) facts.push([t("version"), l.home.version]);
  if (l.linked_at) facts.push([t("linked"), <Time value={l.linked_at} />]);
  return (
    <Panel
      back={t("backToMap")}
      name={props.computer.shown}
      close={props.close}
      head={
        <>
          <h2>{props.computer.shown}</h2>
          <StatusLine computer={props.computer} />
        </>
      }
    >
      <p class="dpane-quiet">{t("usesAccounts")}</p>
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
          <MakeHome home={home} reload={props.reload} notTold={props.notTold} />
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

function HomeMoved(props: { reload: () => void }) {
  const { api } = useKit();
  const [address, setAddress] = useState("");
  const [missing, setMissing] = useState(false);
  const input = readLinkInput(address);
  const act = useLinkRun(props.reload, linkFailure(input.joins));
  const submit = async (e: Event) => {
    e.preventDefault();
    setMissing(!input.address);
    if (input.address) await act.run(() => api.linkToHome(input.address));
  };
  return (
    <form class="devices-moved" onSubmit={submit}>
      <label class="field" data-part="field">
        <span class="label">{t("moved")}</span>
        <input
          type="text"
          spellcheck={false}
          autocomplete="off"
          value={address}
          placeholder={t("addressPlaceholder")}
          aria-invalid={missing ? "true" : undefined}
          onInput={(e) => setAddress(e.currentTarget.value)}
        />
      </label>
      <Button type="submit" busy={act.busy}>
        {t("useAddress")}
      </Button>
      {missing && <Notice tone="danger">{t("needsNewAddress")}</Notice>}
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
