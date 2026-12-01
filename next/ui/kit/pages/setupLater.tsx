import { useEffect, useState } from "preact/hooks";
import { runningExtensions } from "../api";
import type { Host } from "../host";
import { Icon } from "../icons";
import { strings } from "../strings";
import { Button, useKit } from "../ui";
import { connectedTools, type SetupFacts, type StepId, stepDone, stepsFor } from "./setup.helpers";

const t = strings("setupLater", {
  title: "Finish setting up pluxy",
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

export function SetupLaterCard() {
  const { host, api } = useKit();
  const [pending, setPending] = useState(() => laterPending(host));
  const [steps, setSteps] = useState<{ step: LaterStep; done: boolean }[]>();
  useEffect(() => {
    if (!pending) return;
    let live = true;
    Promise.all([api.setup(), api.accounts(), api.status(), api.packages()]).then(
      ([setup, accounts, status, packages]) => {
        if (!live) return;
        if (!setup.body || !accounts.body) return;
        setSteps(
          stepsLeft({
            setup: setup.body,
            accounts: accounts.body.accounts,
            running: runningExtensions(status.body),
            results: {},
            packages: packages.body?.packages,
            tools: connectedTools(setup.body),
          }),
        );
      },
    );
    return () => {
      live = false;
    };
  }, [pending, api, host]);
  if (!pending || !steps) return null;
  const left = steps.filter((s) => !s.done).length;
  if (left === 0) return null;
  return (
    <section class="card setup-later-card" data-part="setup-later" aria-labelledby="setup-later-title">
      <div class="setup-later-text">
        <h2 id="setup-later-title">{t("title")}</h2>
        <p class="muted">{t("left", { count: left })}</p>
      </div>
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
      <div class="actions setup-later-actions">
        <a class="btn" data-part="button" data-variant="quiet" href="#/setup">
          {t("resume")}
        </a>
        <Button
          variant="ghost"
          onClick={() => {
            forgetLater(host);
            setPending(false);
          }}
        >
          {t("hide")}
        </Button>
      </div>
    </section>
  );
}
