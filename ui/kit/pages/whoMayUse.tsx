import { useState } from "preact/hooks";
import type { Account } from "../api";
import { MenuButton, type MenuItem, SegmentedControl } from "../base";
import { Icon } from "../icons";
import { accountHref } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button, Notice, useKit, useLoad } from "../ui";
import { useAccountSave } from "./accountSave";
import { slug } from "./requestsRunning";
import { ToolMark } from "./toolMark";
import {
  type Caller,
  callersOf,
  canRule,
  changeOf,
  isGone,
  isOnly,
  keepOut,
  letIn,
  livingRule,
  mayUse,
  ruleOf,
  type UseRule,
} from "./whoMayUse.helpers";

const t = strings("whoMayUse", {
  title: "Who may use it",
  every: "Every tool",
  only: "Only some",
  not: "All but some",
  everyAbout: "Any tool that sends its requests to pluxy can use this account.",
  onlyAbout: "Only the ones you tick use it. For everything else it is as if this account were turned off.",
  notAbout: "The ones you tick never use it, even when it is the only account with room left.",
  pick: "Tick at least one: nothing changes until then.",
  gone: "A removed key",
  keptFromGone: "This account is kept from a key that no longer exists here. Check who may use it.",
  chooseAgain: "Choose again",
  key: "key",
  failed: "Could not change who may use it. {reason}",
  changed: "This account changed elsewhere. Your rule was not saved. The saved rule is “{rule}”.",
  useSaved: "Use saved rule",
  confirm: "Save my rule",
  retry: "Try again",
  onlyThese: "Only {names}",
  notThese: "Not {names}",
  and: "{names} and {last}",
  menu: "Only for…",
  menuOf: "Who may use {name}",
  menuOfRuled: "Who may use {name}: {rule}",
  onlyFor: "Only for {tool}",
  keepOut: "Keep {tool} out",
  letIn: "Let {tool} use it",
  everyAgain: "Every tool may use it",
  choose: "Choose tools…",
});

export const whoTitle = (): string => t("title");

function listed(names: readonly string[]): string {
  const last = names.at(-1) ?? "";
  return names.length < 2 ? last : t("and", { names: names.slice(0, -1).join(", "), last });
}

const labelOf = (callers: readonly Caller[], name: string, mask: (name: string) => string): string => {
  const c = callers.find((x) => x.name === name || x.keys.includes(name));
  return c ? mask(c.label) : t("gone");
};

export function ruleSentence(
  rule: UseRule,
  callers: readonly Caller[],
  mask: (name: string) => string,
): string | undefined {
  if (rule.kind === "every") return undefined;
  const names = listed(rule.names.map((n) => labelOf(callers, n, mask)));
  return t(rule.kind === "only" ? "onlyThese" : "notThese", { names });
}

export function RuleMenu(props: {
  account: Account;
  name: string;
  caller: Caller;
  callers: readonly Caller[];
  change: (rule: UseRule) => void;
}) {
  const { account: a, caller, change } = props;
  const p = usePrivacy();
  const rule = livingRule(a);
  const tool = p.id(caller.label);
  const item = (label: string, next: UseRule): MenuItem => ({ label, onSelect: () => change(next) });
  const items: MenuItem[] = [
    ...(isOnly(rule, caller) ? [] : [item(t("onlyFor", { tool }), { kind: "only", names: [caller.name] })]),
    ...(isOnly(rule, caller)
      ? []
      : mayUse(rule, caller)
        ? [item(t("keepOut", { tool }), keepOut(rule, caller))]
        : [item(t("letIn", { tool }), letIn(rule, caller))]),
    ...(ruleOf(a).kind === "every" ? [] : [item(t("everyAgain"), { kind: "every" })]),
    {
      label: t("choose"),
      onSelect: () => {
        location.hash = accountHref(a.id);
      },
    },
  ];
  const said = ruleSentence(ruleOf(a), props.callers, p.id);
  return (
    <span class="rp-rule">
      <MenuButton
        key={a.settings_revision}
        text={said ?? t("menu")}
        label={t(said ? "menuOfRuled" : "menuOf", { name: props.name, rule: said ?? "" })}
        items={items}
      />
    </span>
  );
}

export function WhoMayUse(props: { account: Account; onChanged: () => void }) {
  const { api } = useKit();
  const edit = useAccountSave();
  const p = usePrivacy();
  const [draft, setDraft] = useState<{ base: Account; rule: UseRule }>();
  const [saved, setSaved] = useState<{ previous: Account; current: Account }>();
  const a = saved?.previous === props.account ? saved.current : props.account;
  const base = draft?.base ?? a;
  const rule = draft?.rule ?? ruleOf(a);
  const keys = useLoad("keys", api.clientKeys);
  const setup = useLoad("setup", api.setup);
  const callers = callersOf(keys.data?.keys ?? [], setup.data?.found?.clients, rule);
  const names = rule.kind === "every" ? [] : rule.names;
  const known = new Set(callers.flatMap((c) => [c.name, ...c.keys]));
  const rows = [
    ...callers.map((c) => ({ ...c, label: p.id(c.label) })),
    ...names
      .filter((n) => !known.has(n))
      .map((n) => ({ name: n, label: t("gone"), keys: [n], isTool: false })),
  ];
  const accept = (current: Account) => {
    setSaved({ previous: props.account, current });
    setDraft(undefined);
    edit.reset();
    props.onChanged();
  };
  const send = (chosen: UseRule) => {
    const next: UseRule =
      chosen.kind === "every"
        ? chosen
        : { ...chosen, names: chosen.names.filter((n) => !base.gone_keys?.includes(n)) };
    setDraft({ base, rule: next });
    if (edit.conflict || (next.kind !== "every" && next.names.length === 0)) return;
    void edit.save(base, changeOf(next), accept);
  };
  if (!canRule(a)) {
    const said = ruleSentence(rule, callers, p.id);
    return said ? (
      <>
        {isGone(a) && <Notice tone="warn">{t("keptFromGone")}</Notice>}
        <p class="dpane-quiet">{said}</p>
      </>
    ) : null;
  }
  const kind = rule.kind;
  const empty = kind !== "every" && names.length === 0;
  return (
    <div class="who-may-use" data-part="who-may-use" data-rule={kind}>
      {isGone(a) && draft === undefined && (
        <Notice tone="warn">
          {t("keptFromGone")} <Button onClick={() => void send(ruleOf(a))}>{t("chooseAgain")}</Button>
        </Notice>
      )}
      <SegmentedControl
        label={t("title")}
        choices={(["every", "only", "not"] as const).map((value) => ({ value, label: t(value) }))}
        value={kind}
        disabled={edit.busy}
        onChange={(next) => {
          if (next === kind || edit.busy) return;
          void send(next === "every" ? { kind: next } : { kind: next, names: [] });
        }}
      />
      <p class="dpane-quiet">
        {t(`${kind}About`)} {empty && <strong>{t("pick")}</strong>}
      </p>
      {kind !== "every" && (
        <ul class="dpane-checks">
          {rows.map((c) => {
            const on = names.some((n) => n === c.name || c.keys.includes(n));
            return (
              <li key={c.name}>
                <label>
                  <input
                    type="checkbox"
                    checked={on}
                    disabled={edit.busy}
                    onChange={() =>
                      void send({
                        kind,
                        names: on
                          ? names.filter((n) => n !== c.name && !c.keys.includes(n))
                          : [...names, c.name],
                      })
                    }
                  />
                  <span class="dnet-tool">
                    {c.isTool && !p.on ? (
                      <ToolMark id={slug(c.name)} name={c.label} />
                    ) : (
                      <Icon name="key" size={12} />
                    )}
                  </span>
                  <span class="dpane-main">{c.label}</span>
                  {!c.isTool && <span class="dpane-why">{t("key")}</span>}
                </label>
              </li>
            );
          })}
        </ul>
      )}
      {edit.conflict && (
        <>
          <Notice tone="warn">
            {t("changed", { rule: ruleSentence(ruleOf(edit.conflict), callers, p.id) ?? t("every") })}
          </Notice>
          <div class="actions">
            <Button disabled={edit.busy} onClick={() => edit.conflict && accept(edit.conflict)}>
              {t("useSaved")}
            </Button>
            <Button
              disabled={edit.busy || !canRule(edit.conflict) || empty}
              onClick={() => edit.conflict && void edit.save(edit.conflict, changeOf(rule), accept)}
            >
              {t("confirm")}
            </Button>
          </div>
        </>
      )}
      {edit.error && (
        <Notice tone="danger">
          {t("failed", { reason: edit.error })}{" "}
          {!edit.conflict && !empty && (
            <Button disabled={edit.busy} onClick={() => send(rule)}>
              {t("retry")}
            </Button>
          )}
        </Notice>
      )}
    </div>
  );
}
