import { useRef, useState } from "preact/hooks";
import { type Package, problem, type SetupPick } from "../api";
import { Button } from "../base";
import { useInstaller } from "../extensions/consent";
import { Icon } from "../icons";
import { ProviderMark } from "../parts";
import { strings } from "../strings";
import { Notice, useKit } from "../ui";
import {
  installAttempt,
  installOrder,
  isInstalled,
  isTicked,
  joinNames,
  kindPhrase,
  kindTitle,
  onComputer,
  pickStatus,
  start,
  withResults,
} from "./setup.helpers";
import { type SetupNav, StepScreen, useSetupState } from "./setupStep";

const t = strings("setupInstall", {
  title: "What should pluxy install?",
  lead: "Tick the AI accounts you pay for. pluxy installs only what you tick, and you can add or remove any of them later.",
  accounts: "AI accounts",
  extras: "Extras",
  more: "More ({count})",
  hideMore: "Fewer",
  installed: "Installed",
  notRunning: "Installed, not running",
  install: "Install {names}",
  installCount: { one: "Install {count}", other: "Install {count}" },
  installNothing: "Install",
  installing: "Installing…",
  tickOne: "Tick at least one, or skip this step.",
  failedShort: "Could not install: {error}.",
  noReason: "no reason given",
  unverified: "pluxy cannot check who made {title}. Install it only if you trust where it came from.",
  installAnyway: "Install anyway",
  none: "This copy of pluxy has nothing to install. The Extensions page lists where pluxy looks for extensions.",
  openExtensions: "Open Extensions",
  promise: "Nothing else is added, and no coding tool is changed in this step.",
  needed: {
    one: "An account pluxy already has uses it.",
    other: "{count} accounts pluxy already has use it.",
  },
});

function Pick(props: {
  pick: SetupPick;
  ticked: boolean;
  busy: boolean;
  onTick: (on: boolean) => void;
  onAnyway: () => void;
}) {
  const s = useSetupState();
  const { pick } = props;
  const status = pickStatus(
    pick,
    s.results,
    s.packages?.find((p) => p.id === pick.id),
  );
  const installed = isInstalled(pick, s.results);
  const result = s.results[pick.id];
  const id = `setup-pick-${pick.id.replace(/[^a-z0-9]/gi, "-")}`;
  const waiting = s.accounts.filter((account) => account.extension === pick.id).length;
  const because = pick.because
    ? onComputer(pick.because, s.remote)
    : waiting > 0
      ? t("needed", { count: waiting })
      : undefined;
  return (
    <li
      class="setup-pick"
      data-part="setup-pick"
      data-pick={pick.id}
      data-state={
        installed ? (status.state === "running" ? "added" : "stopped") : props.ticked ? "ticked" : "offered"
      }
    >
      <label for={id}>
        <input
          id={id}
          type="checkbox"
          checked={installed || props.ticked}
          disabled={installed || props.busy}
          onChange={(e) => props.onTick((e.currentTarget as HTMLInputElement).checked)}
        />
        <span class="setup-pick-mark setup-mark-tile" aria-hidden="true">
          {pick.kind === "provider" ? (
            <ProviderMark extension={pick.id} size="medium" />
          ) : (
            <Icon name="extensions" size={18} />
          )}
        </span>
        <span class="setup-pick-text">
          <span class="setup-pick-title">
            {kindTitle(pick)}
            {installed && (
              <span class="setup-chip" data-tone={status.state === "running" ? "ok" : "warn"}>
                {status.state === "running" ? t("installed") : t("notRunning")}
              </span>
            )}
          </span>
          <span class="setup-pick-summary">{pick.summary}</span>
          {because && !installed && (
            <span class="setup-pick-because">
              <Icon name="sparkles" size={12} />
              {because}
            </span>
          )}
        </span>
      </label>
      {result?.status === "unverified" && !installed && (
        <div class="setup-pick-error" role="alert">
          <p>{t("unverified", { title: kindTitle(pick) })}</p>
          {result.gate ? (
            <Button size="small" busy={props.busy} onClick={props.onAnyway}>
              {t("installAnyway")}
            </Button>
          ) : (
            <a href="#/extensions">{t("openExtensions")}</a>
          )}
        </div>
      )}
      {result?.status === "error" && !installed && (
        <p class="setup-pick-error" role="alert">
          {t("failedShort", { error: result.error?.replace(/\.$/, "") || t("noReason") })}
        </p>
      )}
    </li>
  );
}

export function InstallStep(props: { nav: SetupNav }) {
  const s = useSetupState();
  const { api, unauthorized } = useKit();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string>();
  const [more, setMore] = useState(false);
  const { main, more: rest, extras } = installOrder(s.setup);
  const all = [...main, ...rest, ...extras];
  const ticked = all.filter((p) => isTicked(p, s.choices, s.results));
  const installedAny = all.some((p) => isInstalled(p, s.results));
  const providerInstalled = [...main, ...rest].some((p) => isInstalled(p, s.results));
  const othersLeft = useRef(false);
  const installer = useInstaller<Package | undefined>(() => {
    if (!othersLeft.current) props.nav.next();
  });
  const install = async (ids = ticked.map((p) => p.id)) => {
    if (busy || installer.busy || ids.length === 0) return;
    setBusy(true);
    setFailure(undefined);
    const out = await start(api, ids, s.results);
    setBusy(false);
    if (out.reply.status === 401) return unauthorized();
    if (!out.reply.body) setFailure(problem(out.reply));
    s.setResults(out.results);
    const failed = out.reply.body?.results.some((r) => r.status !== "done");
    if (out.reply.body && !failed) props.nav.next();
  };
  const anyway = (pick: SetupPick) => {
    const gate = s.results[pick.id]?.gate;
    if (!gate) return;
    installer.ask(
      installAttempt(api, pick.id, gate, (reply) => {
        if (!reply.body) return;
        const next = withResults(s.results, reply.body.results);
        s.setResults(next);
        othersLeft.current = all.some(
          (p) => p.id !== pick.id && isTicked(p, s.choices, next) && next[p.id] !== undefined,
        );
      }),
      gate,
    );
  };
  const tick = (id: string, on: boolean) => s.setChoices((c) => ({ ...c, [id]: on }));
  const names = ticked.map(kindPhrase);
  const label =
    names.length === 0
      ? t("installNothing")
      : names.length <= 2
        ? t("install", { names: joinNames(names) })
        : t("installCount", { count: names.length });
  const done = installedAny && ticked.length === 0;
  if (all.length === 0) {
    return (
      <StepScreen step="install" title={t("title")} nav={props.nav} skip>
        <p>{t("none")}</p>
        <p>
          <a href="#/extensions">{t("openExtensions")}</a>
        </p>
      </StepScreen>
    );
  }
  const restInUse = rest.some((p) => isTicked(p, s.choices, s.results) || isInstalled(p, s.results));
  const shownMore = more || restInUse;
  return (
    <StepScreen
      step="install"
      title={t("title")}
      lead={t("lead")}
      nav={props.nav}
      skip={!providerInstalled}
      primary={
        done ? undefined : (
          <Button
            size="small"
            variant="primary"
            busy={busy}
            disabled={ticked.length === 0}
            onClick={() => install()}
          >
            {busy ? t("installing") : label}
          </Button>
        )
      }
    >
      <section class="setup-picks-group" aria-label={t("accounts")}>
        <ul class="setup-picks">
          {main.map((pick) => (
            <Pick
              key={pick.id}
              pick={pick}
              busy={busy || installer.busy}
              ticked={isTicked(pick, s.choices, s.results)}
              onTick={(on) => tick(pick.id, on)}
              onAnyway={() => anyway(pick)}
            />
          ))}
          {shownMore &&
            rest.map((pick) => (
              <Pick
                key={pick.id}
                pick={pick}
                busy={busy || installer.busy}
                ticked={isTicked(pick, s.choices, s.results)}
                onTick={(on) => tick(pick.id, on)}
                onAnyway={() => anyway(pick)}
              />
            ))}
        </ul>
        {rest.length > 0 && !restInUse && (
          <button type="button" class="setup-more" aria-expanded={more} onClick={() => setMore(!more)}>
            <Icon name={more ? "chevronDown" : "plus"} size={14} />
            {more ? t("hideMore") : t("more", { count: rest.length })}
          </button>
        )}
      </section>
      {extras.length > 0 && (
        <section class="setup-picks-group">
          <h3>{t("extras")}</h3>
          <ul class="setup-picks">
            {extras.map((pick) => (
              <Pick
                key={pick.id}
                pick={pick}
                busy={busy || installer.busy}
                ticked={isTicked(pick, s.choices, s.results)}
                onTick={(on) => tick(pick.id, on)}
                onAnyway={() => anyway(pick)}
              />
            ))}
          </ul>
        </section>
      )}
      {installer.dialog}
      {failure && <Notice tone="danger">{t("failedShort", { error: failure.replace(/\.$/, "") })}</Notice>}
      <p class="setup-quiet setup-promise">
        <Icon name={ticked.length === 0 && !installedAny ? "info" : "shield"} size={14} />
        {ticked.length === 0 && !installedAny ? t("tickOne") : t("promise")}
      </p>
    </StepScreen>
  );
}
