import { useId } from "preact/hooks";
import type { Account } from "../api";
import { Button, MenuButton, type MenuItem } from "../base";
import { Icon } from "../icons";
import type { useQuotaRead, Windows } from "../parts/hooks";
import { offChoices } from "../parts/turnOff";
import { strings } from "../strings";
import { fullTime, relativeTime } from "../time";
import { LastShared } from "./accountComputers";
import type { TestState } from "./accountTest";

const t = strings("accounts.row", {
  check: "Check quota",
  checkFor: "Check quota for {name}",
  checking: "Checking…",
  checkingFor: "Checking quota for {name}",
  read: "Read {when}",
  checkTip: "Ask for this account’s limits without sending a test request",
  turnOff: "Turn off {name}",
  turnOffTip: "Turn off",
  turnOn: "Turn on {name}",
  more: "More for {name}",
  open: "Open details",
  itemTest: "Test it",
  itemFirst: "Use first",
  itemRename: "Rename…",
  itemTags: "Tags…",
  itemOn: "Turn on",
  itemOff: "Turn off",
  itemOffTomorrow: "Turn off until tomorrow",
  itemOffReset: "Turn off until its limit resets",
  itemRemove: "Remove…",
  testing: "Testing…",
});

export interface RowActionSet {
  all?: readonly Account[];
  quota?: Windows;
  readQuota?: ReturnType<typeof useQuotaRead>;
  test?: (a: Account) => unknown;
  firstAction: () => (() => unknown) | undefined;
  rename?: (a: Account) => unknown;
  tags?: (a: Account) => unknown;
  turn: (a: Account, off: boolean, until?: Date) => Promise<unknown>;
  remove?: (a: Account) => unknown;
  open: (a: Account) => void;
}

const OFF_ITEMS = { tomorrow: "itemOffTomorrow", reset: "itemOffReset", mine: "itemOff" } as const;

const offItems = (a: Account, actions: RowActionSet): MenuItem[] =>
  offChoices(a).map((c) => ({
    label: t(OFF_ITEMS[c.kind]),
    icon: "circlePause",
    onSelect: () => actions.turn(a, true, c.until),
  }));

export function TurnOffButton(props: {
  all?: readonly Account[];
  account: Account;
  label: string;
  text?: string;
  title?: string;
  busy?: boolean;
  turnOff: (until?: Date) => unknown;
}) {
  return (
    <MenuButton
      label={props.label}
      note={props.account.source === "login" && <LastShared accounts={[props.account]} all={props.all} />}
      text={props.text}
      title={props.title}
      busy={props.busy}
      icon="circlePause"
      items={() =>
        offChoices(props.account).map((c) => ({
          label: c.label,
          onSelect: () => props.turnOff(c.until),
        }))
      }
    />
  );
}

const itemsOf = (a: Account, actions: RowActionSet, quick = false): MenuItem[] => {
  const off = !!a.disabled;
  const item = (label: string, icon: MenuItem["icon"], act?: (a: Account) => unknown, danger = false) =>
    act ? [{ label, icon, danger, onSelect: () => act(a) }] : [];
  return [
    ...(quick ? [] : item(t("open"), "arrow", actions.open)),
    ...(quick ? [] : item(t("itemTest"), "zap", actions.test)),
    ...(quick ? [] : item(t("itemFirst"), "chevronsUpDown", actions.firstAction())),
    ...item(t("itemRename"), "pencil", actions.rename),
    ...item(t("itemTags"), "layers", actions.tags),
    ...(quick
      ? []
      : off
        ? item(t("itemOn"), "serving", (x) => actions.turn(x, false))
        : offItems(a, actions)),
    ...item(t("itemRemove"), "trash", actions.remove, true),
  ];
};

export function QuotaButton(props: {
  account: Account;
  name: string;
  actions: Pick<RowActionSet, "quota" | "readQuota">;
}) {
  const {
    account,
    name,
    actions: { quota, readQuota },
  } = props;
  const stamp = useId();
  if (!readQuota || !quota || quota.unsupported || account.no_quota || account.disabled) return null;
  const at =
    quota.state === "read" && !quota.missed && quota.fetchedAt !== undefined
      ? new Date(quota.fetchedAt)
      : undefined;
  return (
    <span class="refresh-action">
      <Button
        variant="ghost"
        size="small"
        icon="gauge"
        busy={quota.checking}
        label={t(quota.checking ? "checkingFor" : "checkFor", { name })}
        describedBy={at ? stamp : undefined}
        title={t("checkTip")}
        onClick={() => readQuota(account.id)}
      >
        {t(quota.checking ? "checking" : "check")}
        {at && (
          <time id={stamp} class="al-read" dateTime={at.toISOString()} title={fullTime(at)}>
            {t("read", { when: relativeTime(at, Date.now()) })}
          </time>
        )}
      </Button>
    </span>
  );
}

export function PanelActions(props: { account: Account; name: string; actions: RowActionSet }) {
  const { account: a, name, actions } = props;
  const off = !!a.disabled;
  const items = itemsOf(a, actions, true);
  const first = actions.firstAction();
  return (
    <span class="ap-actions">
      {actions.test && (
        <Button size="small" icon="zap" onClick={() => actions.test?.(a)}>
          {t("itemTest")}
        </Button>
      )}
      {first && (
        <Button size="small" icon="chevronsUpDown" onClick={first}>
          {t("itemFirst")}
        </Button>
      )}
      {off ? (
        <Button
          size="small"
          icon="serving"
          label={t("turnOn", { name })}
          onClick={() => actions.turn(a, false)}
        >
          {t("itemOn")}
        </Button>
      ) : (
        <TurnOffButton
          all={actions.all}
          account={a}
          label={t("turnOff", { name })}
          text={t("itemOff")}
          turnOff={(until) => actions.turn(a, true, until)}
        />
      )}
      {items.length > 0 && <MenuButton label={t("more", { name })} items={items} />}
    </span>
  );
}

export function RowActions(props: { account: Account; name: string; actions: RowActionSet }) {
  const { account: a, name, actions } = props;
  const off = !!a.disabled;
  return (
    <span class="al-more" data-part="row-actions">
      {!off && (
        <>
          <QuotaButton {...props} />
          <span class="al-turn-off">
            <TurnOffButton
              all={actions.all}
              account={a}
              label={t("turnOff", { name })}
              title={t("turnOffTip")}
              turnOff={(until) => actions.turn(a, true, until)}
            />
          </span>
        </>
      )}
      <MenuButton
        label={t("more", { name })}
        items={() => itemsOf(a, actions)}
        note={!off && a.source === "login" && <LastShared accounts={[a]} all={actions.all} />}
      />
    </span>
  );
}

export function RowTest(props: { state?: TestState; mask: (text: string) => string | undefined }) {
  const { state } = props;
  if (!state) return null;
  if (state.phase === "running")
    return (
      <span class="al-test" data-part="account-test" data-phase="running" role="status">
        {t("testing")}
      </span>
    );
  return (
    <span class="al-test" data-part="account-test" data-phase={state.phase} role="status">
      <Icon name={state.phase === "ok" ? "check" : "xCircle"} size={12} />
      {props.mask(state.text)}
    </span>
  );
}
