import { useState } from "preact/hooks";
import { Button, clockText, LinkButton } from "../base";
import { DEVICES_ADDRESS } from "../homeLink";
import { accountIdentities, usePrivacy } from "../privacy";
import { strings } from "../strings";
import { providerName } from "./account";
import type { RunFix } from "./accountLine";
import type { Problem } from "./problems";
import { ProviderMark } from "./providerMark";
import { type FixRun, statusTone } from "./status";

const t = strings("parts.problems", {
  heading: "Problems several accounts share",
  accounts: { one: "{count} account", other: "{count} accounts" },
  list: "{list} and {last}",
  safe_mode: "Paused in safe mode",
  safe_modeText: "To use these {accounts}, stop pluxy and start it again without -safe-mode.",
  missing: "This computer does not have {providers}",
  missingText: "{accounts} can't be used here until pluxy installs what they need.",
  off: "{providers} turned off",
  offText: "{accounts} can't be used while it is off.",
  off_at_home: "{providers} turned off on your home",
  off_at_homeText: "{accounts} can't be used here until it is turned on there.",
  installing: "Installing {providers}",
  installingText: "pluxy is doing this by itself. {accounts} serve when it is done.",
  stopped: "{providers} did not start",
  stoppedText: "{accounts} can't be used until it runs.",
  paused: "{providers} keeps failing",
  pausedText: "pluxy stopped sending to its {accounts} for now.",
  pausedUntil: "pluxy stopped sending to its {accounts} and tries again {when}.",
  home_away: "Waiting for your home",
  home_awayText: "{accounts} need a new sign-in from it. They come back when your home is online.",
  install: "Install {provider}",
  installAll: "Install all {count}",
  turnOn: "Turn on {provider}",
  turnOnAll: "Turn on all {count}",
  tryNow: "Try again now",
  seeWhy: "See why",
  openExtensions: "Open Extensions",
  openDevices: "Open Devices",
  whyNot: "Why pluxy could not do it by itself",
});

const listWords = (names: readonly string[]): string =>
  names.length <= 1
    ? (names[0] ?? "")
    : t("list", { list: names.slice(0, -1).join(", "), last: names[names.length - 1] ?? "" });

const RUNS: Partial<Record<Problem["cause"], FixRun>> = {
  missing: "installService",
  off: "enableService",
  paused: "clearCooldown",
};

function fixWords(problem: Problem): string {
  const { extensions } = problem;
  if (problem.cause === "paused") return t("tryNow");
  const install = problem.cause === "missing";
  return extensions.length === 1
    ? t(install ? "install" : "turnOn", { provider: providerName(extensions[0]) })
    : t(install ? "installAll" : "turnOnAll", { count: extensions.length });
}

function textOf(problem: Problem, now: number): string {
  const accounts = t("accounts", { count: problem.lines.length });
  if (problem.cause !== "paused") return t(`${problem.cause}Text`, { accounts });
  const until = Math.max(0, ...problem.lines.map((l) => l.status.until ?? 0));
  return until > now
    ? t("pausedUntil", { accounts, when: clockText(until, now) })
    : t("pausedText", { accounts });
}

function ProblemRow(props: { problem: Problem; now: number; run: RunFix }) {
  const p = usePrivacy();
  const { problem } = props;
  const [errors, setErrors] = useState<string[]>([]);
  const first = problem.lines[0];
  if (!first) return null;
  const ids = problem.lines.flatMap((l) => [...accountIdentities(l.account), l.account.id]);
  const run = RUNS[problem.cause];
  const reasons = [
    ...new Set(
      problem.cause === "missing"
        ? problem.lines.flatMap((l) =>
            l.account.source === "home" && l.account.health?.why ? [l.account.health.why] : [],
          )
        : [],
    ),
  ];
  const fixAll = async () => {
    if (!run) return;
    setErrors([]);
    const targets =
      problem.cause === "paused"
        ? problem.lines
        : problem.extensions.flatMap((ext) => problem.lines.find((l) => l.account.extension === ext) ?? []);
    const failed: string[] = [];
    for (const line of targets) {
      const why = await props
        .run(line.account, run)
        .catch((err: unknown) => (err instanceof Error ? err.message : String(err)));
      if (why !== undefined) failed.push(`${providerName(line.account.extension)}: ${why}`);
    }
    setErrors([...new Set(failed)]);
  };
  const link = first.status.fix?.kind === "link" ? first.status.fix.href : "#/extensions";
  return (
    <li
      class="shared-problem"
      data-part="shared-problem"
      data-cause={problem.cause}
      data-tone={statusTone(first.status.group)}
    >
      <span class="shared-problem-marks" aria-hidden="true">
        {problem.extensions.map((ext) => (
          <ProviderMark key={ext} extension={ext} />
        ))}
      </span>
      <div class="shared-problem-text">
        <p class="shared-problem-title">
          {t(problem.cause, { providers: listWords(problem.extensions.map(providerName)) })}
        </p>
        <p class="shared-problem-about">{textOf(problem, props.now)}</p>
        {reasons.length > 0 && (
          <details class="shared-problem-why">
            <summary>{t("whyNot")}</summary>
            <ul>
              {reasons.map((why) => (
                <li key={why}>{p.text(why, ids)}</li>
              ))}
            </ul>
          </details>
        )}
        {errors.length > 0 && (
          <div class="shared-problem-errors" role="alert">
            {errors.map((error) => (
              <p key={error}>{p.text(error, ids)}</p>
            ))}
            {first.account.source === "home" ? (
              <a href={DEVICES_ADDRESS}>{t("openDevices")}</a>
            ) : (
              <a href="#/extensions">{t("openExtensions")}</a>
            )}
          </div>
        )}
      </div>
      <span class="shared-problem-fix">
        {run ? (
          <Button
            size="small"
            variant={first.status.group === "needs" ? "primary" : "secondary"}
            onClick={fixAll}
          >
            {fixWords(problem)}
          </Button>
        ) : problem.cause === "stopped" ? (
          <LinkButton size="small" href={link}>
            {t("seeWhy")}
          </LinkButton>
        ) : problem.cause === "installing" || problem.cause === "safe_mode" ? null : (
          <LinkButton size="small" href={DEVICES_ADDRESS}>
            {t("openDevices")}
          </LinkButton>
        )}
      </span>
    </li>
  );
}

export function ProblemList(props: { problems: readonly Problem[]; now: number; run: RunFix }) {
  if (props.problems.length === 0) return null;
  return (
    <section class="shared-problems" data-part="shared-problems" aria-label={t("heading")}>
      <ul>
        {props.problems.map((problem) => (
          <ProblemRow key={problem.key} problem={problem} now={props.now} run={props.run} />
        ))}
      </ul>
    </section>
  );
}
