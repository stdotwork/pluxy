import type { ComponentChildren } from "preact";
import { createContext, type Ref } from "preact";
import { useContext, useEffect, useRef } from "preact/hooks";
import type { Account, Package, ServedModel, Setup, SetupClient } from "../api";
import type { LinkStatus } from "../api/devices";
import { Button } from "../base";
import { Icon, type IconName } from "../icons";
import { keptAside, providerPools } from "../parts";
import { strings } from "../strings";
import type { Loaded } from "../ui";
import { type StepId, servingKindNow } from "./setup.helpers";
import type { AccountProof } from "./setupDone";
import type { Proof, Proofs } from "./setupProof";
import type { ToolsState } from "./tools";

const t = strings("setupStep", {
  back: "Back",
  testCost: "A test message can use your account’s allowance or cost money.",
  skip: "Skip for now",
  "next.switch": "Continue",
  "next.accounts": "Choose tools",
  "next.tools": "Check connection",
  "next.done": "Continue",
  accounts: { one: "{count} account", other: "{count} accounts" },
  pooled: { one: "{count} account", other: "{count} accounts, pooled" },
  aside: "{count} kept aside",
});

export const testCost = () => t("testCost");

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
  link: Loaded<LinkStatus>;
  packages?: Package[];
  running?: ReadonlySet<string>;
  used?: ReadonlySet<string>;
  remote: boolean;
  tools: ToolsState;
  connected: SetupClient[];
  added?: string;
  setAdded: (id?: string) => void;
  reload(): void;
  finishing: boolean;
  switchBusy: boolean;
  setSwitchBusy: (busy: boolean) => void;
  models?: ServedModel[];
  accountRead: "loading" | "failed" | "ready";
  proofs: Proofs;
  takeToolCheck(): readonly SetupClient[];
  setProof: (tool: string, next: (now?: Proof) => Proof | undefined) => void;
  accountProofs: ReadonlyMap<string, AccountProof>;
  setAccountProof: (id: string, proof: AccountProof) => void;
}

export const SetupStateContext = createContext<SetupState | null>(null);

export function useSetupState(): SetupState {
  const state = useContext(SetupStateContext);
  if (!state) throw new Error("useSetupState outside setup");
  return state;
}

export function accountsWord(
  extension: string,
  accounts: Account[],
  { running, used }: Pick<SetupState, "running" | "used">,
): string {
  const mine = accounts.filter((a) => a.extension === extension);
  const serving = servingKindNow(mine, running, used);
  const on = mine.filter((a) => !a.disabled && !a.quota_only);
  const aside = on.filter((a) => keptAside(a, serving)).length;
  const live = on.length - aside;
  return [
    live > 0 ? t(providerPools(extension) ? "pooled" : "accounts", { count: live }) : "",
    aside > 0 ? t("aside", { count: aside }) : "",
  ]
    .filter(Boolean)
    .join(" · ");
}

export const STEP_ICONS: Record<StepId, IconName> = {
  switch: "routing",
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
  primaryRef?: Ref<HTMLButtonElement>;
  primaryNote?: string;
  skip?: boolean;
  extra?: ComponentChildren;
  hero?: { icon?: IconName; tone?: "ok" | "warn"; busy?: boolean };
  children?: ComponentChildren;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (props.nav.moved) heading.current?.focus();
  }, [props.step]);
  const id = `setup-step-${props.step}`;
  const noteId = props.primaryNote ? `${id}-note` : undefined;
  const ways = !!props.nav.back || !!props.extra || !!props.skip || props.primary !== null;
  return (
    <section class="setup-screen" data-part="setup-step" data-step={props.step} aria-labelledby={id}>
      <div class="setup-head">
        {props.hero?.tone && (
          <StepHero icon={props.hero.icon ?? STEP_ICONS[props.step]} tone={props.hero.tone} />
        )}
        <h2 id={id} ref={heading} tabIndex={-1}>
          {props.title}
        </h2>
        {props.lead && <p class="setup-lead">{props.lead}</p>}
      </div>
      {props.children && <div class="setup-body">{props.children}</div>}
      {ways && (
        <div class="setup-dock">
          {props.primaryNote && (
            <p class="setup-quiet" id={noteId}>
              {props.primaryNote}
            </p>
          )}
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
                <Button
                  size="small"
                  variant="primary"
                  buttonRef={props.primaryRef}
                  describedBy={noteId}
                  onClick={props.nav.next}
                >
                  {t(`next.${props.step}`)}
                </Button>
              ) : (
                props.primary
              )}
            </span>
          </div>
        </div>
      )}
    </section>
  );
}
