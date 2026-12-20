import type { ComponentChildren } from "preact";
import { createContext } from "preact";
import { useContext, useEffect, useRef } from "preact/hooks";
import type { Account, Package, Setup, SetupClient } from "../api";
import { Button } from "../base";
import { Icon, type IconName } from "../icons";
import { strings } from "../strings";
import type { Choices, Results, StepId } from "./setup.helpers";
import type { ToolsState } from "./tools";

const t = strings("setupStep", {
  back: "Back",
  skip: "Skip for now",
  continue: "Continue",
});

export interface SetupNav {
  moved: boolean;
  next(): void;
  back?: () => void;
  skip(): Promise<void>;
  go(step: StepId): void;
  finish(): Promise<void>;
}

export interface SetupState {
  setup: Setup;
  accounts: Account[];
  packages?: Package[];
  running?: ReadonlySet<string>;
  remote: boolean;
  tools: ToolsState;
  connected: SetupClient[];
  choices: Choices;
  setChoices: (update: (c: Choices) => Choices) => void;
  results: Results;
  setResults: (r: Results) => void;
  added?: string;
  setAdded: (id?: string) => void;
  reload(): void;
  finishing: boolean;
  switchBusy: boolean;
  setSwitchBusy: (busy: boolean) => void;
  later?: ComponentChildren;
}

export const SetupStateContext = createContext<SetupState | null>(null);

export function useSetupState(): SetupState {
  const state = useContext(SetupStateContext);
  if (!state) throw new Error("useSetupState outside setup");
  return state;
}

export const STEP_ICONS: Record<StepId, IconName> = {
  found: "search",
  switch: "routing",
  install: "download",
  accounts: "key",
  tools: "plug",
  done: "check",
};

export function StepHero(props: { icon: IconName; tone?: "ok" | "warn"; busy?: boolean }) {
  return (
    <span
      class="setup-hero"
      data-tone={props.tone}
      data-busy={props.busy ? "" : undefined}
      aria-hidden="true"
    >
      <Icon name={props.icon} size={20} />
    </span>
  );
}

export function StepScreen(props: {
  step: StepId;
  title: ComponentChildren;
  lead?: ComponentChildren;
  nav: SetupNav;
  primary?: ComponentChildren;
  skip?: boolean;
  extra?: ComponentChildren;
  hero?: { icon?: IconName; tone?: "ok" | "warn"; busy?: boolean };
  children?: ComponentChildren;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const state = useContext(SetupStateContext);
  useEffect(() => {
    if (props.nav.moved) heading.current?.focus();
  }, [props.step]);
  const id = `setup-step-${props.step}`;
  return (
    <section class="setup-screen" data-part="setup-step" data-step={props.step} aria-labelledby={id}>
      <div class="setup-head">
        <StepHero
          icon={props.hero?.icon ?? STEP_ICONS[props.step]}
          tone={props.hero?.tone}
          busy={props.hero?.busy}
        />
        <h2 id={id} ref={heading} tabIndex={-1}>
          {props.title}
        </h2>
        {props.lead && <p class="setup-lead">{props.lead}</p>}
      </div>
      {props.children && <div class="setup-body">{props.children}</div>}
      <div class="setup-dock">
        <div class="setup-foot" data-part="setup-foot">
          {props.nav.back && (
            <span class="setup-foot-start">
              <Button size="small" variant="ghost" onClick={props.nav.back} icon="chevronLeft">
                {t("back")}
              </Button>
            </span>
          )}
          <span class="setup-foot-end">
            {props.extra}
            {props.skip && (
              <Button size="small" onClick={props.nav.skip}>
                {t("skip")}
              </Button>
            )}
            {props.primary === undefined ? (
              <Button size="small" variant="primary" onClick={props.nav.next}>
                {t("continue")}
              </Button>
            ) : (
              props.primary
            )}
          </span>
        </div>
        {state?.later && <div class="setup-dock-later">{state.later}</div>}
      </div>
    </section>
  );
}
