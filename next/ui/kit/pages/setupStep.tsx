import type { ComponentChildren } from "preact";
import { createContext } from "preact";
import { useContext, useEffect, useRef } from "preact/hooks";
import type { Account, Package, Setup, SetupClient } from "../api";
import { strings } from "../strings";
import { Button, type Loaded } from "../ui";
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
  reloadAccounts(): void;
  packagesLoad: Loaded<{ packages: Package[] }>;
  finishing: boolean;
}

export const SetupStateContext = createContext<SetupState | null>(null);

export function useSetupState(): SetupState {
  const state = useContext(SetupStateContext);
  if (!state) throw new Error("useSetupState outside setup");
  return state;
}

export function StepScreen(props: {
  step: StepId;
  title: ComponentChildren;
  lead?: ComponentChildren;
  nav: SetupNav;
  primary?: ComponentChildren;
  skip?: boolean;
  extra?: ComponentChildren;
  children?: ComponentChildren;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (props.nav.moved) heading.current?.focus();
  }, [props.step]);
  const id = `setup-step-${props.step}`;
  return (
    <section class="setup-screen" data-part="setup-step" data-step={props.step} aria-labelledby={id}>
      <div class="setup-head">
        <h2 id={id} ref={heading} tabIndex={-1}>
          {props.title}
        </h2>
        {props.lead && <p class="setup-lead">{props.lead}</p>}
      </div>
      {props.children && <div class="setup-body">{props.children}</div>}
      <div class="setup-foot" data-part="setup-foot">
        {props.nav.back && (
          <span class="setup-foot-start">
            <Button variant="ghost" onClick={props.nav.back}>
              {t("back")}
            </Button>
          </span>
        )}
        {props.extra}
        {props.skip && <Button onClick={props.nav.skip}>{t("skip")}</Button>}
        {props.primary === undefined ? (
          <Button variant="primary" onClick={props.nav.next}>
            {t("continue")}
          </Button>
        ) : (
          props.primary
        )}
      </div>
    </section>
  );
}

export const continueWord = () => t("continue");
