import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { CopyButton } from "../../ui/kit/pages/copyButton";
import { SettingGroup, SettingsColumn } from "../../ui/kit/pages/settingGroup";
import { LinkRow } from "../../ui/kit/pages/settingRows";
import { SettingRow } from "../../ui/kit/parts";
import type { PageDef } from "../../ui/kit/shell";
import { strings } from "../../ui/kit/strings";
import { Button, Notice, PageHead, Switch, useKit, useLoad, usePoll } from "../../ui/kit/ui";
import {
  onShareChanged,
  type ShareTailnet,
  type ShareView,
  shareGet,
  shareSet,
  type TailscaleAction,
  type TailscaleNext,
  type TailscaleProblem,
  type TailscaleStatus,
  tailscaleActionPreview,
  tailscaleActionRun,
  tailscaleProblemOf,
} from "./host";
import { Intro } from "./pageBits";

const t = strings("sharing", {
  title: "Sharing",
  tip: "Use this pluxy from your other devices over Tailscale",
  intro: "Other devices on your tailnet can use this pluxy while this app is open.",
  reading: "Reading…",
  readFailed: "The app could not read whether pluxy is shared. {error}",
  tryAgain: "Try again",
  tailscale: "Tailscale",
  onTailnet: "On tailnet {name} as {machine}",
  noMagicDns:
    "MagicDNS is off on tailnet {name}. Other devices find this pluxy by its MagicDNS name, so sharing needs it on.",
  share: "Share on your tailnet",
  shareAbout: "Quitting the app stops sharing.",
  shareAt: "Your other devices will reach it at {url} while this app is open.",
  starting: "Starting…",
  elsewhere: "pluxy runs on another computer. Share it from the app there.",
  elsewhereWanted:
    "pluxy runs on another computer. Sharing starts by itself once this app uses pluxy on this computer again.",
  noCore: "pluxy is not running on this computer. Start it in Where pluxy runs, then share it.",
  noCoreWanted: "pluxy is not running on this computer. Sharing starts by itself once it runs.",
  unshareable:
    "Sharing needs this app to reach pluxy at a loopback http:// address, such as http://127.0.0.1:8317.",
  needsTailscale: "Sharing needs Tailscale running on this computer.",
  needsMagicDns: "Sharing needs MagicDNS on your tailnet.",
  startsByItself: "Sharing starts by itself once that is fixed.",
  triesAgain: "pluxy tries again by itself.",
  address: "Address",
  copyAddress: "Copy address",
  http: "The address uses http:// because your tailnet has HTTPS certificates turned off. Tailscale encrypts traffic between devices either way.",
  keys: "Keys",
  keysAbout: "Coding tools on another device use this address with a key, the way they do on this computer.",
  manageKeys: "Manage keys",
  reach: "Who can reach it",
  reachNone: "No other devices are on tailnet {name} yet.",
  reachOf: {
    one: "{count} device of {people} on tailnet {name} can reach this address; your tailnet's access rules may narrow that. It needs a key to use pluxy.",
    other:
      "{count} devices of {people} on tailnet {name} can reach this address; your tailnet's access rules may narrow that. Each needs a key to use pluxy.",
  },
  reachAny: {
    one: "{count} device on tailnet {name} can reach this address; your tailnet's access rules may narrow that. It needs a key to use pluxy.",
    other:
      "{count} devices on tailnet {name} can reach this address; your tailnet's access rules may narrow that. Each needs a key to use pluxy.",
  },
  managing: "Managing pluxy",
  managingOff: "Other devices can use pluxy, not change it: managing pluxy stays on this computer.",
  managingOn:
    "Remote management is on, so a device with the management key can also manage pluxy at this address.",
  managingUnread: "The app could not read whether remote management is on. {error}",
  copyCommand: "Copy the command",
  before: "What pluxy will do:",
  runs: "It runs:",
  cancel: "Cancel",
  signIn: "Sign in",
});

const people = (names: string[]) => new Intl.ListFormat("en", { type: "conjunction" }).format(names);

function reachText(tailnet: ShareTailnet): string {
  const count = tailnet.devices;
  if (count === 0) return t("reachNone", { name: tailnet.name });
  return tailnet.people.length > 0
    ? t("reachOf", { count, name: tailnet.name, people: people(tailnet.people) })
    : t("reachAny", { count, name: tailnet.name });
}

const RECHECK_MS = 5000;

function useShare() {
  const [view, setView] = useState<ShareView>();
  const [readError, setReadError] = useState<string>();
  const [saving, setSaving] = useState<boolean>();
  const [saveError, setSaveError] = useState<string>();
  const sent = useRef({ asked: 0, shown: 0, saves: 0 });
  const live = useRef(true);
  const show = (n: number, next: ShareView) => {
    if (!live.current || n < sent.current.shown) return;
    sent.current.shown = n;
    setView(next);
    setReadError(undefined);
  };
  const load = useCallback(() => {
    const n = ++sent.current.asked;
    return shareGet().then(
      (next) => show(n, next),
      (e) => live.current && n >= sent.current.shown && setReadError(String(e)),
    );
  }, []);
  usePoll(load, RECHECK_MS, saving === undefined);
  useEffect(() => {
    live.current = true;
    load();
    const off = onShareChanged(load);
    return () => {
      live.current = false;
      off();
    };
  }, [load]);
  const save = (on: boolean) => {
    const n = ++sent.current.asked;
    const latest = ++sent.current.saves;
    setSaving(on);
    setSaveError(undefined);
    shareSet(on).then(
      (next) => {
        show(n, next);
        if (live.current && latest === sent.current.saves) setSaving(undefined);
      },
      (e) => {
        if (!live.current || latest !== sent.current.saves) return;
        setSaving(undefined);
        setSaveError(String(e));
        load();
      },
    );
  };
  return { view, readError, saving, saveError, load, save };
}

interface Plan {
  action: TailscaleAction;
  label: string;
  id: string;
  steps: string[];
  commands: string[];
}

function useTailscaleAction(done: () => void) {
  const [plan, setPlan] = useState<Plan>();
  const [problem, setProblem] = useState<TailscaleProblem>();
  const [ran, setRan] = useState<TailscaleStatus>();
  const [busy, setBusy] = useState(false);
  const run = async (action: TailscaleAction, id: string) => {
    setPlan(undefined);
    setBusy(true);
    try {
      const status = await tailscaleActionRun(action, id);
      setRan(status);
    } catch (e) {
      setProblem(tailscaleProblemOf(e));
    } finally {
      setBusy(false);
      done();
    }
  };
  const start = async (next: Extract<TailscaleNext, { kind: "action" }>) => {
    setProblem(undefined);
    setPlan(undefined);
    setBusy(true);
    let preview: Awaited<ReturnType<typeof tailscaleActionPreview>>;
    try {
      preview = await tailscaleActionPreview(next.action);
    } catch (e) {
      setBusy(false);
      setProblem(tailscaleProblemOf(e));
      return;
    }
    setBusy(false);
    if (preview.problem) return setProblem(preview.problem);
    if (!preview.plan) return done();
    if (!next.consent) return run(next.action, preview.plan);
    setPlan({
      action: next.action,
      label: next.label,
      id: preview.plan,
      steps: preview.steps,
      commands: preview.commands,
    });
  };
  return {
    plan,
    problem,
    ran,
    busy,
    start,
    confirm: () => plan && run(plan.action, plan.id),
    cancel: () => setPlan(undefined),
  };
}

type Actions = ReturnType<typeof useTailscaleAction>;

const nextOf = (status: TailscaleStatus): TailscaleNext | undefined =>
  status.login_url ? { kind: "link", label: t("signIn"), url: status.login_url } : status.next;

function NextControl(props: { next: TailscaleNext; actions: Actions; refresh: () => void }) {
  const { next } = props;
  switch (next.kind) {
    case "link":
      return (
        <a
          class="btn"
          data-part="button"
          data-variant="quiet"
          href={next.url}
          target="_blank"
          rel="noreferrer"
        >
          {next.label}
        </a>
      );
    case "command":
      return <CopyButton value={next.command} name={next.label} />;
    case "refresh":
      return <Button onClick={props.refresh}>{next.label}</Button>;
    case "action":
      return props.actions.plan ? null : (
        <Button busy={props.actions.busy} onClick={() => props.actions.start(next)}>
          {next.label}
        </Button>
      );
    default: {
      const _exhaustive: never = next;
      return _exhaustive;
    }
  }
}

function Command(props: { next?: TailscaleNext }) {
  return props.next?.kind === "command" ? <code class="mono share-command">{props.next.command}</code> : null;
}

function ProblemNotice(props: {
  problem: TailscaleProblem;
  tone: "warn" | "danger";
  after?: string;
  actions: Actions;
  refresh: () => void;
  retry?: () => void;
}) {
  const { problem } = props;
  return (
    <Notice tone={props.tone}>
      <span class="share-problem">
        <span>{problem.message}</span>
        {props.after && <span>{props.after}</span>}
        <Command next={problem.next} />
        {problem.next && <NextControl next={problem.next} actions={props.actions} refresh={props.refresh} />}
        {props.retry && <Button onClick={props.retry}>{t("tryAgain")}</Button>}
      </span>
    </Notice>
  );
}

function PlanConfirm(props: { plan: Plan; actions: Actions }) {
  const { plan } = props;
  return (
    <section class="setting-piece share-plan" aria-label={plan.label}>
      <p>{t("before")}</p>
      <ol>
        {plan.steps.map((s) => (
          <li key={s}>{s}</li>
        ))}
      </ol>
      {plan.commands.length > 0 && (
        <>
          <p class="share-quiet">{t("runs")}</p>
          {plan.commands.map((c) => (
            <code key={c} class="mono share-command">
              {c}
            </code>
          ))}
        </>
      )}
      <div class="actions">
        <Button variant="primary" onClick={props.actions.confirm}>
          {plan.label}
        </Button>
        <Button onClick={props.actions.cancel}>{t("cancel")}</Button>
      </div>
    </section>
  );
}

function TailscaleRow(props: { view: ShareView; actions: Actions; refresh: () => void }) {
  const { view, actions } = props;
  let message: string;
  let next: TailscaleNext | undefined;
  switch (view.state) {
    case "elsewhere":
    case "no_core":
    case "unshareable":
      return null;
    case "tailscale": {
      const status = actions.ran?.login_url && !view.tailscale.login_url ? actions.ran : view.tailscale;
      message = status.message;
      next = nextOf(status);
      break;
    }
    case "no_magic_dns":
      message = t("noMagicDns", { name: view.tailnet.name });
      next = view.next;
      break;
    case "off":
    case "starting":
    case "on":
    case "trouble":
      message = t("onTailnet", { name: view.tailnet.name, machine: view.tailnet.machine });
      break;
    default: {
      const _exhaustive: never = view;
      return _exhaustive;
    }
  }
  return (
    <>
      <SettingRow name={t("tailscale")} description={message}>
        {next ? <NextControl next={next} actions={actions} refresh={props.refresh} /> : null}
      </SettingRow>
      {next?.kind === "command" && (
        <div class="setting-piece">
          <Command next={next} />
        </div>
      )}
    </>
  );
}

function blocked(view: ShareView): string | undefined {
  switch (view.state) {
    case "elsewhere":
      return view.wanted ? t("elsewhereWanted") : t("elsewhere");
    case "no_core":
      return view.wanted ? t("noCoreWanted") : t("noCore");
    case "unshareable":
      return view.wanted ? `${t("unshareable")} ${t("startsByItself")}` : t("unshareable");
    case "tailscale":
      return view.wanted ? `${t("needsTailscale")} ${t("startsByItself")}` : t("needsTailscale");
    case "no_magic_dns":
      return view.wanted ? `${t("needsMagicDns")} ${t("startsByItself")}` : t("needsMagicDns");
    default:
      return undefined;
  }
}

function shared(view: ShareView): boolean {
  switch (view.state) {
    case "elsewhere":
    case "no_core":
    case "unshareable":
    case "tailscale":
    case "no_magic_dns":
      return view.wanted;
    case "starting":
    case "on":
    case "trouble":
      return true;
    default:
      return false;
  }
}

function ShareRow(props: { share: ReturnType<typeof useShare>; view: ShareView }) {
  const { share, view } = props;
  const starting = view.state === "starting";
  const on = shared(view);
  const why = blocked(view);
  return (
    <SettingRow
      name={t("share")}
      description={view.state === "off" ? t("shareAt", { url: view.url }) : t("shareAbout")}
      note={starting ? t("starting") : on ? why : undefined}
      saving={share.saving !== undefined}
      disabled={on ? undefined : why}
      error={share.saveError}
    >
      <span class="share-switch" aria-busy={starting ? "true" : undefined}>
        <Switch label={t("share")} checked={share.saving ?? on} onChange={share.save} />
      </span>
    </SettingRow>
  );
}

function ManagingRow() {
  const { api } = useKit();
  const settings = useLoad(api.coreSettings);
  const description =
    settings.phase === "failed"
      ? t("managingUnread", { error: settings.error })
      : settings.data === undefined
        ? t("reading")
        : settings.data.management_allow_remote
          ? t("managingOn")
          : t("managingOff");
  return (
    <SettingRow name={t("managing")} description={description}>
      {null}
    </SettingRow>
  );
}

function Shared(props: { url: string; https: boolean; tailnet: ShareTailnet }) {
  return (
    <SettingGroup title={t("address")}>
      <div class="setting-piece share-address">
        <div class="share-address-line">
          <code class="mono share-url">{props.url}</code>
          <CopyButton value={props.url} name={t("copyAddress")} />
        </div>
        {!props.https && <p class="share-quiet">{t("http")}</p>}
      </div>
      <LinkRow name={t("keys")} about={t("keysAbout")} label={t("manageKeys")} href="#/tools" />
      <SettingRow name={t("reach")} description={reachText(props.tailnet)}>
        {null}
      </SettingRow>
      <ManagingRow />
    </SettingGroup>
  );
}

export function SharingPage() {
  const share = useShare();
  const actions = useTailscaleAction(share.load);
  const { view } = share;
  return (
    <>
      <PageHead title={t("title")} />
      <SettingsColumn class="share">
        <Intro>{t("intro")}</Intro>
        {!view ? (
          share.readError === undefined ? (
            <p class="setting-pending">{t("reading")}</p>
          ) : (
            <Notice tone="danger">
              <span class="share-problem">
                <span>{t("readFailed", { error: share.readError })}</span>
                <Button onClick={share.load}>{t("tryAgain")}</Button>
              </span>
            </Notice>
          )
        ) : (
          <>
            <SettingGroup>
              <TailscaleRow view={view} actions={actions} refresh={share.load} />
              {actions.plan && <PlanConfirm plan={actions.plan} actions={actions} />}
              {actions.problem && (
                <ProblemNotice
                  problem={actions.problem}
                  tone="danger"
                  actions={actions}
                  refresh={share.load}
                />
              )}
              <ShareRow share={share} view={view} />
              {view.state === "trouble" && (
                <ProblemNotice
                  problem={view.problem}
                  tone={view.retrying ? "warn" : "danger"}
                  after={view.retrying ? t("triesAgain") : undefined}
                  actions={actions}
                  refresh={share.load}
                  retry={view.retrying ? undefined : () => share.save(true)}
                />
              )}
            </SettingGroup>
            {view.state === "on" && <Shared url={view.url} https={view.https} tailnet={view.tailnet} />}
          </>
        )}
      </SettingsColumn>
    </>
  );
}

export const sharingPage = (): PageDef => ({
  id: "sharing",
  dest: "settings",
  kind: "topic",
  section: "device",
  title: t("title"),
  tip: t("tip"),
  render: () => <SharingPage />,
});
