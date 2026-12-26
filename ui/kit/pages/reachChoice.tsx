import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import type { NetworkNote, NoAddressWhy } from "../api/devices";
import type { NetworkMethod, NetworkProblem, TailscaleDetail } from "../api/network";
import { Button, LinkButton, StateChip } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { rich, strings } from "../strings";
import { Notice, useKit } from "../ui";
import { parseListen } from "./configAccess.rules";
import { useNetwork } from "./remoteAccess";
import { RestartCoreButton } from "./settingRows";

const t = strings("reachChoice", {
  question: "Other computers cannot reach this pluxy yet. How will they connect?",
  lan: "Local network",
  lanFor: "For computers on the same Wi-Fi or cable network as this one.",
  lanMeans:
    "pluxy then answers on that network. Others on it can knock, but only a computer you link or a tool with a key gets in. What it sends is not encrypted, so choose this only on a network you trust.",
  lanUse: "Use your local network",
  lanNone: "This computer is on no network now. Connect it to one first.",
  lanHttps:
    "This computer's addresses are not on a local network, so pluxy lends sign-ins to them only over HTTPS. Turn on Use HTTPS in {network} first.",
  network: "Network settings",
  lanRestart: "Saved. pluxy listens on the network once it restarts.",
  tailnet: "Tailscale",
  tailnetFor: "For computers anywhere: at home, at work or on the way.",
  tailnetMeans:
    "Tailscale is an app that joins your own computers into one private, encrypted network. The other computer needs it too, signed in to the same account.",
  tailnetUse: "Share through Tailscale",
  tailnetReady: "Runs here",
  tailnetMissing: "Install Tailscale on this computer and sign in. This page notices when it runs.",
  tailnetGet: "Get Tailscale",
  tailnetSignIn: "Sign in to Tailscale",
  tailnetSignedOut: "Tailscale is here, but signed out.",
  tailnetOff: "Tailscale is here, but turned off. Turn it on, and this page notices.",
  tailnetWaiting: "Tailscale is starting…",
  tailnetLooking: "Looking for Tailscale…",
  tailnetUnread: "pluxy could not tell whether Tailscale runs here.",
  fix: "To fix: {fix}.",
});

const TAILSCALE_DOWNLOAD = "https://tailscale.com/download";

const failed = (r: Reply<unknown>) =>
  r.status >= 300 || r.status === 0 ? (r.error?.message ?? `HTTP ${r.status}`) : undefined;

function Choice(props: {
  icon: "wifi" | "share";
  name: string;
  about: string;
  means: string;
  ready?: string;
  children: ComponentChildren;
}) {
  return (
    <section class="reach-choice" aria-label={props.name}>
      <span class="reach-choice-mark">
        <Icon name={props.icon} size={18} />
      </span>
      <div class="reach-choice-text">
        <h3>
          {props.name}
          {props.ready && <StateChip tone="good">{props.ready}</StateChip>}
        </h3>
        <p>{props.about}</p>
        <p class="reach-choice-means">{props.means}</p>
        {props.children}
      </div>
    </section>
  );
}

function HomeNetwork(props: { why: NoAddressWhy; note?: NetworkNote; reload: () => void }) {
  const { api, unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [restart, setRestart] = useState<{ can: boolean }>();
  const open = async () => {
    setBusy(true);
    setError(undefined);
    const now = await api.coreSettings();
    const port = parseListen(now.body?.listen_after_restart ?? now.body?.listen ?? "")?.port;
    const r =
      port === undefined
        ? now
        : await api.changeCoreSettings({ listen: `0.0.0.0:${port}`, base_hash: now.body?.hash });
    setBusy(false);
    if (r.status === 401) return unauthorized();
    setError(failed(r));
    if (r.body?.listen_after_restart) setRestart({ can: r.body.can_restart === true });
    props.reload();
  };
  const action = () => {
    if (props.why === "no_address") return <p class="reach-choice-state">{t("lanNone")}</p>;
    if (props.why === "needs_https")
      return (
        <>
          {props.note && <ProblemText problem={props.note} />}
          <p class="reach-choice-state">
            {rich(t("lanHttps"), { network: <a href="#/settings/network">{t("network")}</a> })}
          </p>
        </>
      );
    if (restart)
      return (
        <>
          <p class="reach-choice-state" role="status">
            {t("lanRestart")}
          </p>
          <RestartCoreButton reload={props.reload} canRestart={restart.can} />
        </>
      );
    return (
      <Button busy={busy} onClick={open}>
        {t("lanUse")}
      </Button>
    );
  };
  return (
    <Choice icon="wifi" name={t("lan")} about={t("lanFor")} means={t("lanMeans")}>
      {action()}
      {error && <Notice tone="danger">{error}</Notice>}
    </Choice>
  );
}

function ProblemText(props: { problem: NetworkProblem }) {
  const { message, fix } = props.problem;
  return (
    <p class="reach-choice-state">
      {message.replace(/\.?$/, ".")}
      {fix && ` ${t("fix", { fix })}`}
    </p>
  );
}

const loginOf = (m: NetworkMethod) => (m.detail as Partial<TailscaleDetail> | undefined)?.login_url;

export function TailscaleChoice(props: { reload: () => void }) {
  const { api, unauthorized } = useKit();
  const load = useNetwork();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<NetworkProblem>();
  const m = load.data?.methods.find((x) => x.id === "tailscale");
  const running = m?.state === "running";
  const share = async () => {
    setBusy(true);
    setError(undefined);
    const r = await api.share("tailscale");
    setBusy(false);
    if (r.status === 401) return unauthorized();
    const message = failed(r);
    const fix = r.error && "fix" in r.error && typeof r.error.fix === "string" ? r.error.fix : undefined;
    load.reload();
    if (message) setError({ code: r.error?.code ?? "", message, fix });
    else props.reload();
  };
  const action = () => {
    if (!m)
      return (
        <p class="reach-choice-state">{t(load.phase === "failed" ? "tailnetUnread" : "tailnetLooking")}</p>
      );
    const login = loginOf(m);
    switch (m.state) {
      case "running":
        return (
          <Button busy={busy} onClick={share}>
            {t("tailnetUse")}
          </Button>
        );
      case "not_installed":
        return (
          <>
            <p class="reach-choice-state">{t("tailnetMissing")}</p>
            <LinkButton href={TAILSCALE_DOWNLOAD} target="_blank" rel="noreferrer">
              {t("tailnetGet")}
            </LinkButton>
          </>
        );
      case "logged_out":
        if (!login && m.problem) return <ProblemText problem={m.problem} />;
        return (
          <>
            <p class="reach-choice-state">{t("tailnetSignedOut")}</p>
            {login && (
              <LinkButton href={login} target="_blank" rel="noreferrer">
                {t("tailnetSignIn")}
              </LinkButton>
            )}
          </>
        );
      case "stopped":
      case "not_running":
        return <p class="reach-choice-state">{t("tailnetOff")}</p>;
      case "starting":
        return <p class="reach-choice-state">{t("tailnetWaiting")}</p>;
      default:
        return m.problem ? (
          <ProblemText problem={m.problem} />
        ) : (
          <p class="reach-choice-state">{t("tailnetUnread")}</p>
        );
    }
  };
  return (
    <Choice
      icon="share"
      name={t("tailnet")}
      about={t("tailnetFor")}
      means={t("tailnetMeans")}
      ready={running ? t("tailnetReady") : undefined}
    >
      {action()}
      {error && (
        <Notice tone="danger">
          {error.message}
          {error.fix && ` ${t("fix", { fix: error.fix })}`}
        </Notice>
      )}
    </Choice>
  );
}

export function ReachChoice(props: { why: NoAddressWhy; note?: NetworkNote; reload: () => void }) {
  return (
    <div class="reach-choices" data-part="reach-choices">
      <p>{t("question")}</p>
      <HomeNetwork why={props.why} note={props.note} reload={props.reload} />
      <TailscaleChoice reload={props.reload} />
    </div>
  );
}
