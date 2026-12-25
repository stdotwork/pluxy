import { useState } from "preact/hooks";
import { runningExtensions } from "../api";
import { Button, LinkButton } from "../base";
import type { Host, Reply } from "../host";
import { Icon } from "../icons";
import { tryAgainWord, useShownAfter } from "../parts";
import { strings } from "../strings";
import { BUSY_SHOWS_AFTER_MS, useKit, useLoad } from "../ui";
import { connectedTools, type SetupFacts, type StepId, stepDone, stepsFor } from "./setup.helpers";

const t = strings("setupLater", {
  title: "Finish setting up pluxy",
  checking: "Checking setup progress…",
  failed: "Could not check setup progress.",
  left: { one: "{count} step left.", other: "{count} steps left." },
  "step.switch": "Switch from CLIProxyAPI",
  "step.install": "Install",
  "step.accounts": "Accounts",
  "step.tools": "Coding tools",
  done: "done",
  todo: "to do",
  resume: "Continue setup",
  hide: "Hide",
});

const PREF = "setup-later";
const OLD_TESTED = " tested";

const about = (host: Host) => host.address ?? "this";

export function rememberLater(host: Host) {
  host.prefs.set(PREF, about(host));
}

export function forgetLater(host: Host) {
  host.prefs.set(PREF, null);
}

export function laterPending(host: Host): boolean {
  const raw = host.prefs.get(PREF);
  return raw === about(host) || raw === `${about(host)}${OLD_TESTED}`;
}

type LaterStep = Exclude<StepId, "found" | "done">;

export function stepsLeft(facts: SetupFacts): { step: LaterStep; done: boolean }[] {
  return stepsFor(facts.setup)
    .filter((step): step is LaterStep => step !== "found" && step !== "done")
    .map((step) => ({ step, done: stepDone(step, facts) }));
}

const unreachable = (): Reply<never> => ({ status: 0 });

export function SetupLaterCard() {
  const { host } = useKit();
  const [pending, setPending] = useState(() => laterPending(host));
  if (!pending) return null;
  const hide = () => {
    forgetLater(host);
    setPending(false);
  };
  return <SetupProgress onHide={hide} />;
}

function SetupProgress(props: { onHide: () => void }) {
  const { api } = useKit();
  const showLoading = useShownAfter(BUSY_SHOWS_AFTER_MS);
  const progress = useLoad("setup", async () => {
    const [setup, accounts, status, packages] = await Promise.all([
      api.setup().catch(unreachable),
      api.accounts().catch(unreachable),
      api.status().catch(unreachable),
      api.packages().catch(unreachable),
    ]);
    const replies = [setup, accounts, status, packages];
    if (replies.some((r) => r.status === 401)) return { status: 401 };
    if (setup.status === 404) return { status: 200, body: [] };
    if (!setup.body) return { ...setup, body: undefined };
    if (!accounts.body) return { ...accounts, body: undefined };
    if (!status.body) return { ...status, body: undefined };
    if (!packages.body) return { ...packages, body: undefined };
    return {
      status: 200,
      body: stepsLeft({
        setup: setup.body,
        accounts: accounts.body.accounts,
        running: runningExtensions(status.body),
        results: {},
        packages: packages.body.packages,
        tools: connectedTools(setup.body),
      }),
    };
  });
  if (progress.phase === "loading" && !showLoading) return null;
  const steps = progress.data;
  const left = steps?.filter((s) => !s.done).length;
  if (left === 0) return null;
  const message = progress.loading ? t("checking") : t("failed");
  return (
    <section class="card setup-later-card" data-part="setup-later" aria-labelledby="setup-later-title">
      <div class="setup-later-text">
        <h2 id="setup-later-title">{t("title")}</h2>
        <p class="muted" role="status">
          {left === undefined ? message : t("left", { count: left })}
        </p>
      </div>
      {steps && (
        <ol class="setup-later-steps">
          {steps.map((s, i) => (
            <li key={s.step} data-state={s.done ? "done" : "todo"}>
              <span class="setup-later-mark" aria-hidden="true">
                {s.done ? <Icon name="check" size={12} /> : i + 1}
              </span>
              {t(`step.${s.step}`)}
              <span class="sr-only"> ({s.done ? t("done") : t("todo")})</span>
            </li>
          ))}
        </ol>
      )}
      <div class="actions setup-later-actions">
        {!steps && progress.phase !== "loading" && (
          <Button size="small" busy={progress.loading} onClick={progress.reload}>
            {tryAgainWord()}
          </Button>
        )}
        <LinkButton size="small" href="#/setup">
          {t("resume")}
        </LinkButton>
        <Button size="small" variant="ghost" onClick={props.onHide}>
          {t("hide")}
        </Button>
      </div>
    </section>
  );
}
