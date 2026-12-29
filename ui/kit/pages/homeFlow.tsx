import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import type {
  AccountHere,
  DevicesReply,
  JoinCodeAsk,
  LinkStatus,
  MoveHomeReply,
  TakeOverReply,
} from "../api/devices";
import { Button, LinkButton } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { ProviderMark } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, useKit, usePoll } from "../ui";
import { ConfigDialog } from "./configDialog";
import { CopyButton } from "./copyButton";
import { LinkError, type LinkFailure, rawError, useLinkRun } from "./deviceLink";
import { homeName, type LentRow, type LinkAddress, linkAddress, readLinkInput } from "./devices.helpers";
import { Fold } from "./fold";
import { ReachChoice } from "./reachChoice";
import { SettingGroup } from "./settingGroup";

const t = strings("homeFlow", {
  care: "Move, back up or restore",
  move: "Move your home to another computer",
  moveAbout: "The other computer takes the sign-ins, and this one keeps working as one of its computers.",
  moveButton: "Move your home",
  copy: "Keep a copy of the sign-ins",
  copyAbout:
    "If this computer breaks, a copy of this folder saves signing in again. Whoever has the copy can use your accounts, so keep it somewhere safe.",
  copyFolder: "Copy the folder's address",
  restore: "Replace your lost home",
  restoreAbout: "Bring back the sign-ins from a copy of your old home's folder.",
  restoreButton: "Restore the sign-ins",
  codeStepOpen: "On the computer that is to be your home, open pluxy and choose Devices.",
  codeStepLinked:
    "If it is linked to this one, choose this computer on its map, then Make this pluxy your home. If not, choose Add a computer.",
  codeStepSeveral:
    "For one code with full access, choose Several computers after Add a computer. Enter {count} including this computer.",
  codeStepPaste: "Paste the join code it shows here.",
  code: "Join code from your new home",
  codeMissing: "Paste the join code first.",
  check: "Continue",
  cancel: "Cancel",
  back: "Back",
  close: "Close",
  done: "Done",
  cannotReach:
    "The new computer does not answer. Check that pluxy runs there and that both computers are on the same network, or run Tailscale on both.",
  codeOver: "That join code no longer works. Make another on the new computer.",
  found: "Moving to {home} counts as one use of the join code.",
  willHand: {
    one: "{home} takes the sign-in here. This computer goes on using it.",
    other: "{home} takes the {count} sign-ins here. This computer goes on using them.",
  },
  willNotHand: "The sign-ins stay on this computer, and the others cannot use them.",
  willUnlink: {
    one: "{names} will lose its link and need a code from the new home.",
    other: "{count} computers will lose their links and need a code from the new home ({names}).",
  },
  willKeys:
    "Tool keys still work where you made them. On other computers running pluxy, replace keys from this home in Tools.",
  willAccess:
    "Settings, usage and access rules stay here. Reconnecting computers get all accounts by default.",
  notSafe:
    "The two computers reach each other without encryption, so pluxy will not send the sign-ins. Run Tailscale on both, make a new join code on {home} and paste that one. Or go on, and sign in again on {home}.",
  moveNow: "Move your home to {home}",
  moveAnyway: "Move without the sign-ins",
  moved: "{home} is your home now, and this computer is linked to it.",
  handing: { one: "Handing over the sign-in…", other: "Handing over {count} sign-ins…" },
  handed: "{home} has all the sign-ins.",
  stays: "Still on this computer:",
  nextCode:
    "On {home}, check Accounts. For a fresh code, open Devices and choose Add a computer. Choose Only some accounts to limit access.",
  nextLink: "On {names}, paste a code in Devices. Get one per computer or use a shared code with uses left.",
  become: "Make this pluxy your home",
  becomeAsk: "What about {home}, your home until now?",
  works: "It still works",
  worksAbout: "It hands its sign-ins to this computer. You do not sign in again.",
  goneCopy: "It is gone, and I have a copy of its sign-ins",
  goneCopyAbout: "A copy of the folder it keeps them in, such as on a USB drive or in a backup.",
  goneNone: "It is gone, and I have no copy",
  goneNoneAbout: "You sign in again on this computer, once for each account.",
  worksAway: "{home} does not answer now. Turn it on first: it has to hand over its sign-ins.",
  worksLets: "This computer lets go of {home}. Your tools here wait until the last step.",
  worksCode: "You get a join code that shares all accounts.",
  worksPaste: "Move your home from {home}, then reconnect your other computers.",
  worksNow: "Let go of {home} and make the code",
  copyHow:
    "Choose your copy of the folder your old home kept its sign-ins in. This pluxy then holds those sign-ins itself. One your old home renewed after the copy was made asks you to sign in again.",
  folder: "Choose backup folder",
  picked: { one: "{folder}: 1 JSON file", other: "{folder}: {count} JSON files" },
  unreadable: "pluxy could not read {file}. Check that the copy is accessible and choose the folder again.",
  malformed: "{file} contains invalid JSON. Get a complete copy and choose the folder again.",
  rejected:
    "pluxy could not restore a sign-in from {file}. Choose a folder with only your old home's sign-in files.",
  folderTooLarge:
    "The account records in that folder total more than 1 MiB, the most pluxy takes at once. Pick a folder that holds a copy of your old home's account files.",
  folderNone: "No JSON files found. Choose the folder containing your old home's sign-in files.",
  folderRejected: "pluxy could not use this backup. Check the sign-in files and choose the folder again.",
  restoreAccess:
    "Your old home's groups and account sharing rules aren't in this backup. New links share all accounts by default. Review access before reconnecting each computer.",
  onlyIfGone:
    "Restore this copy on one computer only. Keep your old home off until it has a version of pluxy that can pause renewals. Two homes renewing the same sign-in can sign each other out.",
  noneHow: "This pluxy lets go of {home} and its accounts. Sign in again here to:",
  noneNothing: "This pluxy lets go of {home}. Then add your accounts here.",
  becomeNow: "Make this pluxy your home",
  madeHome: {
    one: "This pluxy is your home now, with 1 sign-in.",
    other: "This pluxy is your home now, with {count} sign-ins.",
  },
  madeHomeEmpty: "This pluxy is your home now.",
  movesCancelled:
    "Moves to your old home cancelled, as the copy has no working sign-in from them: {accounts}. This pluxy keeps them.",
  joinOld:
    "On {home}, open Devices, then Move, back up or restore. Choose Move your home and paste this code.",
  connect: "Connect your computers",
  joinOthers:
    "On each other computer, open pluxy and choose Devices. Paste this code where it says it cannot reach your old home, or in Link to your home.",
  joinOthersToo: "On each other computer, open Devices and paste this code while it has uses left.",
  worksPlain:
    "Your computers reach this one only without encryption, and pluxy does not send sign-ins that way. Run Tailscale on both computers first, or you sign in again here.",
  again: "Sign in again to finish",
  againAbout: "Your old home had these accounts. Your tools can use them again once you sign in here.",
  addAccount: "Add an account",
  dismiss: "Dismiss",
});

export interface NextCode {
  start: JoinCodeAsk;
  how: ComponentChildren;
  title: string;
}

const HALF_DAY = 43_200;
const MANY = 10;

const sharedCode = (computers: number | undefined): JoinCodeAsk => ({
  computers: computers ?? MANY,
  seconds: HALF_DAY,
});

let signInAgain: LentRow[] = [];

export function forgetSignInAgain() {
  signInAgain = [];
}

export function SignInAgain() {
  const p = usePrivacy();
  const [, redraw] = useState(0);
  if (signInAgain.length === 0) return null;
  return (
    <section class="devices-away" data-part="sign-in-again" aria-label={t("again")}>
      <div class="devices-away-text">
        <h2>{t("again")}</h2>
        <p>{t("againAbout")}</p>
      </div>
      <AccountList rows={signInAgain} name={(row) => p.id(row.name)} />
      <div class="devices-actions">
        <LinkButton href="#/add-account" icon="plus" variant="primary">
          {t("addAccount")}
        </LinkButton>
        <Button
          variant="ghost"
          onClick={() => {
            forgetSignInAgain();
            redraw((n) => n + 1);
          }}
        >
          {t("dismiss")}
        </Button>
      </div>
    </section>
  );
}

function AccountList(props: { rows: readonly LentRow[]; name: (row: LentRow) => string }) {
  return (
    <ul class="home-flow-accounts">
      {props.rows.map((row) => (
        <li key={row.id}>
          {row.extension && <ProviderMark extension={row.extension} size="small" named />}
          <span>{props.name(row)}</span>
        </li>
      ))}
    </ul>
  );
}

function CareRow(props: {
  icon: "home" | "copy" | "history";
  name: string;
  about: string;
  children: ComponentChildren;
}) {
  return (
    <div class="setting-piece devices-choice-head">
      <span class="devices-icon devices-recovery">
        <Icon name={props.icon} size={18} />
      </span>
      <div class="devices-choice-text">
        <span class="setting-name">{props.name}</span>
        <span class="setting-description">{props.about}</span>
      </div>
      {props.children}
    </div>
  );
}

export function HomeCare(props: {
  signIns: number;
  folder?: string;
  alone: boolean;
  open: (flow: "move" | "restore") => void;
}) {
  const p = usePrivacy();
  if (props.signIns === 0 && !props.alone) return null;
  return (
    <Fold part="home-care" title={t("care")}>
      <SettingGroup>
        {props.signIns > 0 && (
          <CareRow icon="home" name={t("move")} about={t("moveAbout")}>
            <Button onClick={() => props.open("move")}>{t("moveButton")}</Button>
          </CareRow>
        )}
        {props.signIns > 0 && props.folder && (
          <CareRow icon="copy" name={t("copy")} about={t("copyAbout")}>
            <span class="home-flow-folder">
              <code class="mono">{p.text(props.folder)}</code>
              <CopyButton value={props.folder} name={t("copyFolder")} />
            </span>
          </CareRow>
        )}
        {props.alone && (
          <CareRow icon="history" name={t("restore")} about={t("restoreAbout")}>
            <Button onClick={() => props.open("restore")}>{t("restoreButton")}</Button>
          </CareRow>
        )}
      </SettingGroup>
    </Fold>
  );
}

const UNREACHED = new Set([
  "home_unreachable",
  "home_not_running",
  "home_blocked",
  "home_off",
  "home_elsewhere",
]);

function moveFailure(r: Reply<unknown>): LinkFailure {
  const code = r.error?.code ?? "";
  if (UNREACHED.has(code)) return { text: t("cannotReach"), details: r.error?.message };
  if (code === "code_ended") return { text: t("codeOver"), details: r.error?.message };
  return { text: rawError(r) };
}

const isMoveReply = (body: unknown): body is MoveHomeReply =>
  typeof body === "object" && body !== null && "home" in body && "sign_ins_travel" in body;

export function MoveHome(props: {
  link: LinkStatus;
  devices: DevicesReply;
  signIns: number;
  reload: () => void;
  close: () => void;
}) {
  const { api } = useKit();
  const p = usePrivacy();
  const [typed, setTyped] = useState("");
  const [missing, setMissing] = useState(false);
  const [checked, setChecked] = useState<MoveHomeReply>();
  const [moved, setMoved] = useState<MoveHomeReply>();
  const others = props.devices.devices;
  const field = useRef<HTMLInputElement>(null);
  const act = useLinkRun(props.reload, moveFailure);
  const join = readLinkInput(typed).address;
  const listed = (names: readonly string[]) => names.map((name) => p.id(name)).join(", ");

  const check = async (e: Event) => {
    e.preventDefault();
    setMissing(!join);
    if (!join) return field.current?.focus();
    const r = await act.run(() => api.moveHome(join, true));
    if (r && r.status === 200 && isMoveReply(r.body)) setChecked(r.body);
  };
  const move = async () => {
    const r = await act.run(() => api.moveHome(join, false));
    if (r && r.status === 200 && isMoveReply(r.body)) {
      const { home, unlinked } = r.body;
      const destination = others.find((d) => d.id === home.core_id);
      setMoved({ ...r.body, unlinked: unlinked.filter((name) => name !== destination?.name) });
    }
  };

  if (moved) {
    const home = p.id(moved.home.name);
    return (
      <ConfigDialog title={t("move")} close={props.close}>
        <p role="status">{t("moved", { home })}</p>
        <HandingOver
          link={props.link}
          count={moved.sign_ins.length}
          safe={moved.sign_ins_travel}
          home={home}
          reload={props.reload}
        />
        {moved.unlinked.length > 0 && (
          <ol class="login-steps">
            <li>{t("nextCode", { home })}</li>
            <li>{t("nextLink", { names: listed(moved.unlinked) })}</li>
            <li>{t("willKeys")}</li>
          </ol>
        )}
        <div class="actions">
          <Button variant="primary" onClick={props.close}>
            {t("done")}
          </Button>
        </div>
      </ConfigDialog>
    );
  }
  if (checked) {
    const home = p.id(checked.home.name);
    const loses = others.filter((d) => d.id !== checked.home.core_id);
    return (
      <ConfigDialog title={t("move")} close={props.close}>
        <p>{t("found", { home })}</p>
        <ul class="home-flow-list">
          <li>
            {checked.sign_ins_travel ? t("willHand", { home, count: props.signIns }) : t("willNotHand")}
          </li>
          {loses.length > 0 && (
            <li>{t("willUnlink", { count: loses.length, names: listed(loses.map((d) => d.name)) })}</li>
          )}
          <li>{t("willAccess")}</li>
          <li>{t("willKeys")}</li>
        </ul>
        {!checked.sign_ins_travel && <Notice tone="warn">{t("notSafe", { home })}</Notice>}
        {act.error && <LinkError error={act.error} />}
        <div class="actions">
          <Button variant={checked.sign_ins_travel ? "primary" : undefined} busy={act.busy} onClick={move}>
            {checked.sign_ins_travel ? t("moveNow", { home }) : t("moveAnyway")}
          </Button>
          <Button
            disabled={act.busy}
            onClick={() => {
              act.clear();
              setChecked(undefined);
            }}
          >
            {t("back")}
          </Button>
        </div>
      </ConfigDialog>
    );
  }
  return (
    <ConfigDialog title={t("move")} close={props.close}>
      <form class="home-flow-form" onSubmit={check}>
        <ol class="login-steps">
          <li>{t("codeStepOpen")}</li>
          <li>{t("codeStepLinked")}</li>
          {others.length > 0 && others.length < 1000 && (
            <li>{t("codeStepSeveral", { count: others.length + 1 })}</li>
          )}
          <li>{t("codeStepPaste")}</li>
        </ol>
        <label class="field" data-part="field">
          <span class="label">{t("code")}</span>
          <input
            ref={field}
            {...(p.on ? { type: "password" } : { type: "text" })}
            spellcheck={false}
            autocomplete="off"
            autocapitalize="none"
            value={typed}
            readOnly={act.busy}
            placeholder="pxj_…"
            aria-invalid={missing ? "true" : undefined}
            onInput={(e) => setTyped(e.currentTarget.value)}
          />
        </label>
        {missing && <Notice tone="danger">{t("codeMissing")}</Notice>}
        {act.error && <LinkError error={act.error} />}
        <div class="actions">
          <Button variant="primary" type="submit" busy={act.busy}>
            {t("check")}
          </Button>
          <Button onClick={props.close}>{t("cancel")}</Button>
        </div>
      </form>
    </ConfigDialog>
  );
}

const staying = (link: LinkStatus): AccountHere[] => (link.accounts_here ?? []).filter((a) => !a.only_here);

function HandingOver(props: {
  link: LinkStatus;
  count: number;
  safe: boolean;
  home: string;
  reload: () => void;
}) {
  const left = staying(props.link);
  const stuck = left.filter((a) => !a.going && a.not_moved);
  const connected = props.link.state === "linked" && props.link.connection === "online";
  const working = !connected || left.length > stuck.length;
  usePoll(props.reload, 2_000, props.safe && (working || stuck.length > 0));
  if (props.count === 0) return null;
  if (!props.safe) return <Notice tone="warn">{t("notSafe", { home: props.home })}</Notice>;
  if (working) return <p role="status">{t("handing", { count: Math.max(1, left.length) })}</p>;
  if (stuck.length > 0) return <Staying accounts={stuck} />;
  return <p role="status">{t("handed", { home: props.home })}</p>;
}

function Staying(props: { accounts: readonly AccountHere[] }) {
  const p = usePrivacy();
  return (
    <div class="notice" data-tone="warn" role="status">
      <p>{t("stays")}</p>
      <ul class="devices-keys">
        {props.accounts.map((a) => (
          <li key={a.id}>
            <a href={`#/accounts/${encodeURIComponent(a.id)}`}>{p.id(a.name)}</a>
            {a.not_moved && <span class="devices-muted"> · {p.text(a.not_moved, [a.name, a.id])}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

export function StillHere(props: { link: LinkStatus }) {
  const stuck = staying(props.link).filter((a) => !a.going && a.not_moved);
  if (props.link.connection !== "online" || stuck.length === 0) return null;
  return <Staying accounts={stuck} />;
}

export const MAX_BACKUP_BYTES = 1 << 20;

export type BackupRead =
  | { kind: "read"; folder: string; accounts: unknown[]; names: string[] }
  | { kind: "file"; problem: "unreadable" | "malformed" | "rejected"; name: string }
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
  if (list.reduce((total, f) => total + f.size, 0) > MAX_BACKUP_BYTES)
    return { kind: "refused", problem: t("folderTooLarge") };
  if (list.length === 0) return { kind: "none", folder };
  const accounts: unknown[] = [];
  for (const file of list) {
    try {
      accounts.push(JSON.parse(await file.text()));
    } catch (e) {
      return {
        kind: "file",
        problem: e instanceof SyntaxError ? "malformed" : "unreadable",
        name: file.name,
      };
    }
  }
  try {
    if (new TextEncoder().encode(JSON.stringify({ accounts })).length > MAX_BACKUP_BYTES)
      return { kind: "refused", problem: t("folderTooLarge") };
  } catch {
    return { kind: "refused", problem: t("folderRejected") };
  }
  return { kind: "read", folder, accounts, names: list.map((file) => file.name) };
}

const isTakeOverReply = (body: unknown): body is TakeOverReply =>
  typeof body === "object" && body !== null && "accounts" in body && "unlinked" in body;

const onlyPlain = (address: LinkAddress) =>
  address.kind === "listed" &&
  !address.addresses.some((a) => a.kind === "tailnet" || a.url.startsWith("https://"));

type Step = "ask" | "works" | "copy" | "none";

export function BecomeHome(props: {
  link: LinkStatus;
  devices: DevicesReply;
  fromHome: readonly LentRow[];
  others?: number;
  reload: () => void;
  close: () => void;
  next: (code: NextCode) => void;
}) {
  const { api, host, toasts } = useKit();
  const p = usePrivacy();
  const linked = useRef(props.link.state === "linked").current;
  const home = useRef(p.id(homeName(props.link.home))).current;
  const [step, setStep] = useState<Step>(linked ? "ask" : "copy");
  const act = useLinkRun(props.reload);
  const address = linkAddress(host.address, props.devices);

  const dismissed = useRef(false);
  useLayoutEffect(
    () => () => {
      dismissed.current = true;
    },
    [],
  );
  const finish = (withHome: boolean) => {
    if (dismissed.current) return;
    props.close();
    const computers = props.others === undefined ? undefined : props.others + (withHome ? 1 : 0);
    if (computers === 0) return;
    if (!withHome && !linked) return;
    props.next({
      title: t("connect"),
      start: sharedCode(computers),
      how: (
        <ol class="login-steps">
          {withHome && <li>{t("joinOld", { home })}</li>}
          {props.others !== 0 && <li>{t(withHome ? "joinOthersToo" : "joinOthers")}</li>}
        </ol>
      ),
    });
  };
  const letGo = async (withHome: boolean) => {
    const rows = [...props.fromHome];
    const r = await act.run(() => api.unlink());
    if (!r || r.status >= 300 || r.status === 0) return;
    if (!withHome) {
      signInAgain = rows;
      toasts?.show({ kind: "note", tone: "good", title: t("madeHomeEmpty") });
    }
    finish(withHome);
  };
  const back = linked ? (
    <Button
      disabled={act.busy}
      onClick={() => {
        act.clear();
        setStep("ask");
      }}
    >
      {t("back")}
    </Button>
  ) : (
    <Button onClick={props.close}>{t("cancel")}</Button>
  );

  const body = () => {
    switch (step) {
      case "ask":
        return (
          <>
            <p>{t("becomeAsk", { home })}</p>
            <div class="home-flow-choices">
              <Choice name={t("works")} about={t("worksAbout")} pick={() => setStep("works")} />
              <Choice name={t("goneCopy")} about={t("goneCopyAbout")} pick={() => setStep("copy")} />
              <Choice name={t("goneNone")} about={t("goneNoneAbout")} pick={() => setStep("none")} />
            </div>
            <div class="actions">
              <Button onClick={props.close}>{t("cancel")}</Button>
            </div>
          </>
        );
      case "works":
        if (address.kind === "closed")
          return (
            <>
              <ReachChoice why={address.why} note={address.note} reload={props.reload} />
              <div class="actions">{back}</div>
            </>
          );
        return (
          <>
            <ol class="login-steps">
              <li>{t("worksLets", { home })}</li>
              <li>{t("worksCode")}</li>
              <li>{t("worksPaste", { home })}</li>
            </ol>
            {onlyPlain(address) && <Notice tone="warn">{t("worksPlain")}</Notice>}
            {props.link.connection !== "online" && <Notice tone="warn">{t("worksAway", { home })}</Notice>}
            {act.error && <LinkError error={act.error} />}
            <div class="actions">
              <Button
                variant="primary"
                busy={act.busy}
                disabled={props.link.connection !== "online"}
                onClick={() => letGo(true)}
              >
                {t("worksNow", { home })}
              </Button>
              {back}
            </div>
          </>
        );
      case "copy":
        return <FromCopy reload={props.reload} back={back} done={() => finish(false)} />;
      case "none":
        return (
          <>
            {props.fromHome.length > 0 ? (
              <>
                <p>{t("noneHow", { home })}</p>
                <AccountList rows={props.fromHome} name={(row) => p.id(row.name)} />
              </>
            ) : (
              <p>{t("noneNothing", { home })}</p>
            )}
            {act.error && <LinkError error={act.error} />}
            <div class="actions">
              <Button variant="primary" busy={act.busy} onClick={() => letGo(false)}>
                {t("becomeNow")}
              </Button>
              {back}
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
    <ConfigDialog title={t(linked ? "become" : "restore")} close={props.close}>
      {body()}
    </ConfigDialog>
  );
}

function Choice(props: { name: string; about: string; pick: () => void }) {
  return (
    <button type="button" class="devices-home" onClick={props.pick}>
      <span class="devices-home-name">
        <b>{props.name}</b>
        <span class="devices-muted">{props.about}</span>
      </span>
      <Icon name="chevron" size={16} />
    </button>
  );
}

function FromCopy(props: { reload: () => void; back: ComponentChildren; done: () => void }) {
  const { api, toasts } = useKit();
  const p = usePrivacy();
  const [read, setRead] = useState<BackupRead>();
  const picker = useRef<HTMLInputElement>(null);
  const act = useLinkRun(props.reload);
  const confirm = async () => {
    if (read?.kind !== "read") return;
    const r = await act.run(() => api.takeOver(read.accounts));
    if (r?.status === 400 && r.error?.code === "invalid_request") {
      const d = r.details;
      const index = d && typeof d === "object" && "backup_index" in d ? d.backup_index : undefined;
      const name = typeof index === "number" && read.names[index];
      if (name) {
        act.clear();
        setRead({ kind: "file", problem: "rejected", name });
      } else {
        setRead({ kind: "refused", problem: t("folderRejected") });
      }
      return;
    }
    if (!r || r.status >= 300 || r.status === 0) return;
    const body = isTakeOverReply(r.body) ? r.body : undefined;
    const cancelled = body?.moves_cancelled ?? [];
    toasts?.show({
      kind: "note",
      tone: "good",
      title: t("madeHome", { count: body?.accounts.length ?? 0 }),
      ...(cancelled.length > 0
        ? { body: t("movesCancelled", { accounts: cancelled.map(p.id).join(", ") }) }
        : {}),
    });
    if (picker.current) props.done();
  };
  return (
    <>
      <p>{t("copyHow")}</p>
      <div class="devices-backup">
        <Button disabled={act.busy} onClick={() => picker.current?.click()}>
          {t("folder")}
        </Button>
        <input
          type="file"
          hidden
          multiple
          disabled={act.busy}
          ref={(el) => {
            picker.current = el;
            el?.setAttribute("webkitdirectory", "");
          }}
          onChange={async (e) => {
            setRead(undefined);
            act.clear();
            const { files } = e.currentTarget;
            const result = await readBackup(Array.from(files ?? []));
            if (picker.current && picker.current.files === files) {
              picker.current.value = "";
              setRead(result);
            }
          }}
        />
        {read?.kind === "read" && (
          <span class="devices-muted">
            {t("picked", { folder: p.id(read.folder), count: read.accounts.length })}
          </span>
        )}
      </div>
      {read?.kind === "file" && <Notice tone="danger">{t(read.problem, { file: p.id(read.name) })}</Notice>}
      {read?.kind === "none" && <Notice tone="danger">{t("folderNone")}</Notice>}
      {read?.kind === "refused" && <Notice tone="danger">{read.problem}</Notice>}
      <p>{t("restoreAccess")}</p>
      <p class="devices-muted">{t("onlyIfGone")}</p>
      {act.error && !(p.on && read?.kind === "refused") && <LinkError error={act.error} />}
      <div class="actions">
        <Button variant="primary" busy={act.busy} disabled={read?.kind !== "read"} onClick={confirm}>
          {t("becomeNow")}
        </Button>
        {props.back}
      </div>
    </>
  );
}
