import { useEffect, useState } from "preact/hooks";
import type { LinkStatus, MissingProvider } from "../api/devices";
import { Button } from "../base";
import { ConsentDialog } from "../extensions/consent";
import type { Reply } from "../host";
import { ProviderMark, providerName } from "../parts";
import { rich, strings } from "../strings";
import { Notice, Time, useKit } from "../ui";
import { CommandLine } from "./commandLine";
import type { ComputerProblem } from "./computers";

const t = strings("deviceProviders", {
  adding: {
    one: "{name} is adding the provider its accounts need.",
    other: "{name} is adding the {count} providers its accounts need.",
  },
  lacks: {
    one: "{name} cannot use these accounts yet, because it does not have their provider.",
    other: "{name} cannot use the accounts of {count} providers yet, because it does not have them.",
  },
  queued: "Waiting its turn",
  installing: "Installing…",
  failed: "Failed. Tries again {time}",
  failedNow: "Failed. Trying again",
  needsOk: "Needs an OK on that computer",
  needsOkHere: "Needs your OK",
  needsUpdate: "Needs a newer pluxy there",
  needsUpdateHere: "Needs a newer pluxy here",
  unavailable: "Nowhere to get it from",
  nowhere:
    "No extension list {name} reads has {providers}. Give it the same extension lists as your home, in its settings file.",
  off: "Turned off there",
  offHere: "Turned off here",
  notRunning: "Installed, but it does not run",
  missing: "Missing",
  okThere:
    "pluxy cannot tell who made {providers}, so someone at {name} has to look first: in Devices there, or with:",
  tryNow: "Try again now",
  asked: "{name} is trying again.",
  review: "Look at them and install",
  reading: "Reading what they ask for…",
  update: "Update pluxy",
  extensions: "Open Extensions",
  away: "It adds them by itself when it is online again.",
  old: "It keeps trying to add them by itself. To add them now, run this on {name}:",
});

function stateWord(p: MissingProvider, here: boolean) {
  switch (p.state) {
    case "queued":
      return t("queued");
    case "installing":
      return t("installing");
    case "failed":
      return p.retry_at && Date.parse(p.retry_at) > Date.now()
        ? rich(t("failed"), { time: <Time value={p.retry_at} /> })
        : t("failedNow");
    case "needs_ok":
      return t(here ? "needsOkHere" : "needsOk");
    case "needs_update":
      return t(here ? "needsUpdateHere" : "needsUpdate");
    case "unavailable":
      return t("unavailable");
    case "off":
      return t(here ? "offHere" : "off");
    case "not_running":
      return t("notRunning");
    default:
      return t("missing");
  }
}

const EXPLAINED = new Set(["failed", "not_running"]);
const RETRY = new Set(["failed", "unavailable"]);

const titleOf = (p: MissingProvider) => p.title || providerName(p.id);
const namesOf = (providers: readonly MissingProvider[], state: string) =>
  providers
    .filter((p) => p.state === state)
    .map(titleOf)
    .join(", ");

export function MissingProviders(props: {
  name: string;
  problem: ComputerProblem | undefined;
  online: boolean;
  device?: string;
  reload: () => void;
}) {
  const { problem, name } = props;
  if (problem?.kind !== "missing" && problem?.kind !== "adding") return null;
  const providers: MissingProvider[] = problem.details ?? problem.providers.map((id) => ({ id, state: "" }));
  const count = providers.length;
  const here = props.device === undefined;
  return (
    <div class="notice dprov" data-tone={problem.kind === "adding" ? "muted" : "warn"} role="status">
      <p>{t(problem.kind === "adding" ? "adding" : "lacks", { name, count })}</p>
      <ul class="dprov-list">
        {providers.map((p) => (
          <li key={p.id}>
            <ProviderMark extension={p.id} size="small" />
            <span class="dprov-name">{titleOf(p)}</span>
            {problem.details && <span class="dprov-state">{stateWord(p, here)}</span>}
            {p.why && EXPLAINED.has(p.state) && <span class="dprov-why">{p.why}</span>}
          </li>
        ))}
      </ul>
      {props.online && problem.details?.some((p) => p.state === "unavailable") && (
        <p>{t("nowhere", { name, providers: namesOf(problem.details, "unavailable") })}</p>
      )}
      {!props.online ? (
        <p>{t("away")}</p>
      ) : !problem.details ? (
        <>
          <p>{t("old", { name })}</p>
          <CommandLine command={problem.providers.map((id) => `pluxy ext install ${id}`).join(" && ")} />
        </>
      ) : here ? (
        <InstallHere providers={problem.details} reload={props.reload} />
      ) : (
        <AskThere name={name} device={props.device ?? ""} providers={problem.details} reload={props.reload} />
      )}
    </div>
  );
}

function AskThere(props: {
  name: string;
  device: string;
  providers: readonly MissingProvider[];
  reload: () => void;
}) {
  const { api, unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [asked, setAsked] = useState(false);
  const ask = async () => {
    setBusy(true);
    setError(undefined);
    setAsked(false);
    const r = await api.installOnDevice(props.device);
    setBusy(false);
    if (r.status === 401) return unauthorized();
    if (r.status >= 300 || r.status === 0) return setError(r.error?.message ?? `HTTP ${r.status}`);
    setAsked(true);
    props.reload();
  };
  return (
    <>
      {props.providers.some((p) => p.state === "needs_ok") && (
        <>
          <p>{t("okThere", { name: props.name, providers: namesOf(props.providers, "needs_ok") })}</p>
          <CommandLine command="pluxy link providers" />
        </>
      )}
      {props.providers.some((p) => RETRY.has(p.state)) && (
        <div class="dprov-actions">
          <Button size="small" variant="primary" busy={busy} onClick={ask}>
            {t("tryNow")}
          </Button>
          {asked && <span>{t("asked", { name: props.name })}</span>}
        </div>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
    </>
  );
}

const failure = (r: Reply<LinkStatus>) =>
  r.status >= 300 || r.status === 0 ? (r.error?.message ?? `HTTP ${r.status}`) : undefined;

function InstallHere(props: { providers: readonly MissingProvider[]; reload: () => void }) {
  const { api, unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [reviewing, setReviewing] = useState(false);
  const [passed, setPassed] = useState<readonly string[]>([]);
  const [answer, setAnswer] = useState<{ before: readonly MissingProvider[]; now: MissingProvider[] }>();
  const providers = answer?.before === props.providers ? answer.now : props.providers;
  const unread = providers.filter((p) => p.state === "needs_ok");
  const settling = providers.some((p) => p.state === "queued" || p.state === "installing");
  const next = reviewing
    ? unread.find((p) => p.gate?.sha256 && !passed.includes(`${p.id} ${p.gate.sha256}`))
    : undefined;
  const done = reviewing && !next && !settling && !busy;
  useEffect(() => {
    if (done) setReviewing(false);
  }, [done]);
  const send = async (allow?: { id: string; sha256: string }) => {
    setBusy(true);
    setError(undefined);
    const r = await api.installHere(allow && [allow]);
    setBusy(false);
    if (r.status === 401) {
      unauthorized();
      return;
    }
    setError(failure(r));
    if (r.body && !failure(r)) setAnswer({ before: props.providers, now: r.body.providers ?? [] });
    props.reload();
  };
  const start = async () => {
    setPassed([]);
    await send();
    setReviewing(true);
  };
  const past = (p: MissingProvider) => setPassed((all) => [...all, `${p.id} ${p.gate?.sha256}`]);
  const retry = providers.some((p) => RETRY.has(p.state));
  return (
    <>
      {(retry || unread.length > 0) && (
        <div class="dprov-actions">
          <Button size="small" variant="primary" busy={busy || (reviewing && settling)} onClick={start}>
            {retry && unread.length === 0 ? t("tryNow") : t("review")}
          </Button>
          {reviewing && settling && <span>{t("reading")}</span>}
        </div>
      )}
      {providers.some((p) => p.state === "needs_update") && <a href="#/settings/updates">{t("update")}</a>}
      {providers.some((p) => p.state === "off" || p.state === "not_running") && (
        <a href="#/extensions">{t("extensions")}</a>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {next?.gate && (
        <ConsentDialog
          gate={next.gate}
          mode="install"
          busy={busy}
          error={error}
          onCancel={() => past(next)}
          onConfirm={async () => {
            await send({ id: next.id, sha256: next.gate?.sha256 ?? "" });
            past(next);
          }}
        />
      )}
    </>
  );
}
