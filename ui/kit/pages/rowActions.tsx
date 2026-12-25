import type { Account } from "../api";
import { Button, MenuButton, type MenuItem } from "../base";
import { Icon } from "../icons";
import { strings } from "../strings";
import type { TestState } from "./accountTest";

const t = strings("accounts.row", {
  refresh: "Refresh {name}",
  refreshTip: "Read its quota again now",
  turnOff: "Turn off {name}",
  turnOffTip: "Turn off",
  more: "More for {name}",
  open: "Open details",
  itemRefresh: "Refresh",
  itemTest: "Test it",
  itemFirst: "Use first",
  itemRename: "Rename…",
  itemOn: "Turn on",
  itemOff: "Turn off",
  itemRemove: "Remove…",
  testing: "Testing…",
});

export interface RowActionSet {
  refresh?: (a: Account) => Promise<unknown>;
  test?: (a: Account) => unknown;
  first?: (a: Account) => unknown;
  rename?: (a: Account) => unknown;
  turn: (a: Account, off: boolean) => Promise<unknown>;
  remove?: (a: Account) => unknown;
  open: (a: Account) => void;
}

export function RowActions(props: { account: Account; name: string; actions: RowActionSet }) {
  const { account: a, name, actions } = props;
  const off = !!a.disabled;
  const item = (label: string, icon: MenuItem["icon"], act?: (a: Account) => unknown, danger = false) =>
    act ? [{ label, icon, danger, onSelect: () => act(a) }] : [];
  const items: MenuItem[] = [
    ...item(t("open"), "arrow", actions.open),
    ...(off ? [] : item(t("itemRefresh"), "refresh", actions.refresh)),
    ...item(t("itemTest"), "zap", actions.test),
    ...item(t("itemFirst"), "chevronsUpDown", actions.first),
    ...item(t("itemRename"), "pencil", actions.rename),
    ...item(t(off ? "itemOn" : "itemOff"), off ? "serving" : "circlePause", (x) => actions.turn(x, !off)),
    ...item(t("itemRemove"), "trash", actions.remove, true),
  ];
  return (
    <span class="al-more" data-part="row-actions">
      {!off && (
        <span class="al-quick">
          {actions.refresh && (
            <Button
              variant="ghost"
              size="small"
              icon="refresh"
              label={t("refresh", { name })}
              title={t("refreshTip")}
              onClick={() => actions.refresh?.(a)}
            />
          )}
          <Button
            variant="ghost"
            size="small"
            icon="circlePause"
            label={t("turnOff", { name })}
            title={t("turnOffTip")}
            onClick={() => actions.turn(a, true)}
          />
        </span>
      )}
      <MenuButton label={t("more", { name })} items={items} />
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
