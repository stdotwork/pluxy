import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { problem } from "./api";
import type { Command as ExtensionCommand } from "./api/extensions";
import {
  accountCommands,
  accountSwitches,
  aliasOf,
  arrange,
  type Command,
  extensionCommands,
  type Group,
  type GroupId,
  marks,
  opensMenu,
  pushRecent,
  RECENTS_PREF,
  REFRESH_KEY,
  readRecents,
  refreshLabel,
  SHORTCUTS_KEY,
  shortcutsLabel,
  step,
} from "./commands";
import { Icon } from "./icons";
import type { Nav } from "./nav";
import { useNaming } from "./parts/hooks";
import { ADD_ACCOUNT_WORDS } from "./searchWords";
import { strings } from "./strings";
import { copyText, useKit, useLoad } from "./ui";

const t = strings("command", {
  title: "Search pluxy",
  placeholder: "Search places, accounts, settings and actions",
  results: "Results",
  "group.recent": "Recent",
  "group.actions": "Actions",
  "group.pages": "Pages",
  "group.accounts": "Accounts",
  "group.settings": "Settings",
  "group.extensions": "From extensions",
  none: "Nothing matches “{typed}”.",
  noneHint: "Try a page, an account's name or a setting.",
  loading: "Loading accounts…",
  accountsFailed: "Couldn't read accounts.",
  tryAgain: "Try again",
  more: {
    one: "{count} more. Keep typing to narrow it.",
    other: "{count} more. Keep typing to narrow it.",
  },
  count: { one: "{count} result", other: "{count} results" },
  toMove: "to move",
  toOpen: "to open",
  copyAddress: "Copy address for tools",
  copied: "Copied",
  copyFailed: "Couldn't copy: this window may not reach the clipboard.",
  addAccount: "Add an account",
  hideNames: "Hide names",
  showNames: "Show names",
  toDark: "Switch to dark appearance",
  toLight: "Switch to light appearance",
});

const NOTE_MS = 700;
const RETRY = "action:accounts-again";
const LOADING_SHOWS_AFTER_MS = 150;

export interface CommandMenuProps {
  by: "keyboard" | "pointer";
  nav: Nav;
  commands: Command[];
  page: string;
  address?: string;
  onRefresh?: () => void;
  onGo: (command: Command) => void;
  onRunCommand: (command: ExtensionCommand) => void;
  onShortcuts: () => void;
  onClose: () => void;
}

export function CommandMenu(props: CommandMenuProps) {
  const { host, themes, api, privacy } = useKit();
  const id = useId();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [note, setNote] = useState<{ id: string; text: string }>();
  const [failed, setFailed] = useState<string>();
  const [recents, setRecents] = useState(() => readRecents(host.prefs.get(RECENTS_PREF)));
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const busy = useRef(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const live = useRef(true);
  const from = useRef<Element | null>(document.activeElement);
  const byKeyboard = useRef(false);

  const accounts = useLoad("accounts", () => api.accounts());
  const fromExtensions = useLoad("commands", () => api.commands());
  const naming = useNaming(accounts.data?.accounts);
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (accounts.phase !== "loading") return setLate(false);
    const wait = setTimeout(() => setLate(true), LOADING_SHOWS_AFTER_MS);
    return () => clearTimeout(wait);
  }, [accounts.phase]);

  useLayoutEffect(() => {
    input.current?.focus();
  }, []);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      clearTimeout(timer.current);
    };
  }, []);

  const close = () => {
    const back = from.current;
    if (back instanceof HTMLElement && back.isConnected && back !== document.body) back.focus();
    else {
      // On phones the sheet containing Search has already closed.
      document
        .querySelector<HTMLButtonElement>('button[data-part="search"], [data-part="tabbar-more"]')
        ?.focus();
    }
    props.onClose();
  };

  const commands = (() => {
    const out = props.commands;
    const actions: Command[] = [];
    const address = props.address;
    if (address)
      actions.push({
        id: "action:copy-address",
        suggested: true,
        kind: "action",
        label: t("copyAddress"),
        hint: address,
        keywords: ["url", "base", "endpoint"],
        icon: "copy",
        async run() {
          return (await copyText(address)) === "copied" ? { done: t("copied") } : { failed: t("copyFailed") };
        },
      });
    if (props.nav.pages.some((p) => p.id === "add-account"))
      actions.push({
        id: "action:add-account",
        suggested: true,
        kind: "action",
        label: t("addAccount"),
        keywords: ["new", ...ADD_ACCOUNT_WORDS],
        icon: "plus",
        href: "#/add-account",
      });
    if (props.onRefresh) {
      const refresh = props.onRefresh;
      actions.push({
        id: "action:refresh",
        suggested: true,
        kind: "action",
        label: refreshLabel(),
        keywords: ["reload", "update"],
        icon: "refresh",
        shortcut: [REFRESH_KEY],
        run: () => {
          refresh();
          return undefined;
        },
      });
    }
    actions.push({
      id: "action:shortcuts",
      suggested: true,
      kind: "action",
      label: shortcutsLabel(),
      keywords: ["keys", "keyboard", "hotkeys", "help"],
      icon: "info",
      shortcut: [SHORTCUTS_KEY],
      run: () => {
        props.onShortcuts();
        return undefined;
      },
    });
    actions.push({
      id: "action:names",
      kind: "action",
      label: privacy.on ? t("showNames") : t("hideNames"),
      keywords: ["privacy", "screen share", "mask", "names"],
      icon: "eye",
      run: () => {
        privacy.set(!privacy.on);
        return undefined;
      },
    });
    const theme = themes.current.theme;
    if (theme.appearance === "both") {
      const dark = themes.resolved.appearance === "dark";
      actions.push({
        id: "action:appearance",
        suggested: true,
        kind: "action",
        label: dark ? t("toLight") : t("toDark"),
        keywords: ["theme", "appearance", "mode", dark ? "light" : "dark"],
        icon: "appearance",
        run: () => {
          themes.set({ appearance: dark ? "light" : "dark" });
          return undefined;
        },
      });
    }
    const named = accounts.data ? accountCommands(accounts.data.accounts, naming.of) : [];
    const switches = accounts.data
      ? accountSwitches(accounts.data.accounts, naming.of, async (a, off, until) =>
          problem(await api.setDisabled(a.id, off, until)),
        )
      : [];
    const extended = fromExtensions.data ? extensionCommands(fromExtensions.data.commands) : [];
    return [...out, ...actions, ...switches, ...named, ...extended];
  })();

  const groups = arrange(query, commands, recents);
  const retry: Command | undefined =
    accounts.phase === "failed" && query.trim() !== ""
      ? {
          id: RETRY,
          kind: "action",
          label: t("tryAgain"),
          icon: "refresh",
          run: () => {
            accounts.reload();
            return { stay: true };
          },
        }
      : undefined;
  const flat = [...groups.flatMap((g) => g.items), ...(retry ? [retry] : [])];
  const at = Math.min(active, Math.max(0, flat.length - 1));

  const [more, setMore] = useState(false);
  const readMore = () => {
    const el = list.current;
    if (el) setMore(el.scrollTop + el.clientHeight < el.scrollHeight - 1);
  };
  useLayoutEffect(readMore);
  useEffect(() => {
    const el = list.current;
    if (!el) return;
    el.addEventListener("scroll", readMore, { passive: true });
    const sized = typeof ResizeObserver === "function" ? new ResizeObserver(readMore) : undefined;
    sized?.observe(el);
    return () => {
      el.removeEventListener("scroll", readMore);
      sized?.disconnect();
    };
  }, []);

  useEffect(() => {
    if (!byKeyboard.current) return;
    byKeyboard.current = false;
    list.current?.querySelector(`[id="${id}-${at}"]`)?.scrollIntoView?.({ block: "nearest" });
  }, [at, id]);

  const choose = async (c: Command) => {
    if (busy.current) return;
    let outcome: Awaited<ReturnType<NonNullable<Command["run"]>>>;
    if (c.run) {
      busy.current = true;
      try {
        outcome = await c.run();
      } catch (e) {
        outcome = { failed: e instanceof Error ? e.message : String(e) };
      }
      busy.current = false;
      if (!live.current) return;
    }
    if (outcome && "failed" in outcome) return setFailed(outcome.failed);
    if (outcome && "stay" in outcome) return;
    if (c.id !== RETRY && !c.extension) {
      const next = pushRecent(recents, c.id);
      setRecents(next);
      host.prefs.set(RECENTS_PREF, JSON.stringify(next));
    }
    if (outcome && "done" in outcome) {
      setFailed(undefined);
      setNote({ id: c.id, text: outcome.done });
      timer.current = setTimeout(close, NOTE_MS);
      return;
    }
    close();
    if (c.extension) props.onRunCommand(c.extension);
    props.onGo(c);
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.repeat && opensMenu(e)) {
      e.preventDefault();
    } else if (e.key === "Escape" || opensMenu(e)) {
      e.preventDefault();
      e.stopPropagation();
      close();
    } else if (e.key === "Tab") {
      if (!e.ctrlKey && !e.metaKey && !e.altKey) e.preventDefault();
    } else if (e.isComposing) {
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      byKeyboard.current = true;
      setActive(step(at, e.key === "ArrowDown" ? 1 : -1, flat.length));
    } else if (e.key === "Enter") {
      e.preventDefault();
      const c = flat[at];
      if (c) void choose(c);
    }
  };

  const first = new Map<GroupId, number>();
  let rows = 0;
  for (const g of groups) {
    first.set(g.id, rows);
    rows += g.items.length;
  }
  const shown = (g: Group) => (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups form controls; this groups options
    <div
      key={g.id}
      role="group"
      aria-labelledby={`${id}-${g.id}`}
      class="command-group"
      data-part="command-group"
      data-group={g.id}
    >
      <div class="command-heading" id={`${id}-${g.id}`}>
        {t(`group.${g.id as GroupId}`)}
      </div>
      {g.items.map((c, i) => (
        <Row
          key={c.id}
          command={c}
          query={query}
          rowId={`${id}-${(first.get(g.id) ?? 0) + i}`}
          index={(first.get(g.id) ?? 0) + i}
          selected={(first.get(g.id) ?? 0) + i === at}
          hint={c.kind !== "setting" || g.id === "recent" || c.hint?.includes("›") === true}
          alias={aliasOf(query, c)}
          note={note?.id === c.id ? note.text : undefined}
          onPoint={(i) => setActive(i)}
          onChoose={choose}
        />
      ))}
      {g.more > 0 && <div class="command-more">{t("more", { count: g.more })}</div>}
    </div>
  );
  const waiting = accounts.phase === "loading" && query.trim() !== "";
  const nothing = flat.length === 0 && !waiting;

  return (
    // biome-ignore lint/a11y/noStaticElementInteractions lint/a11y/useKeyWithClickEvents: the backdrop handles outside clicks only. Escape closes Search from the field.
    <div
      class="command-backdrop"
      data-part="command-backdrop"
      onClick={(e) => {
        // Removing the backdrop on pointerdown lets the tap click through to the page.
        if (e.target === e.currentTarget) close();
      }}
    >
      <div
        class="command"
        data-part="command"
        data-by={props.by}
        data-slot="dialog-popup"
        role="dialog"
        aria-modal="true"
        aria-label={t("title")}
        onKeyDown={onKeyDown}
        onMouseDown={(e) => {
          if (e.target !== input.current) e.preventDefault();
        }}
      >
        <div class="command-field">
          <Icon name="search" />
          <input
            ref={input}
            data-part="command-input"
            data-slot="input"
            type="text"
            role="combobox"
            aria-expanded="true"
            aria-controls={`${id}-list`}
            aria-activedescendant={flat.length > 0 ? `${id}-${at}` : undefined}
            aria-autocomplete="list"
            aria-label={t("title")}
            placeholder={t("placeholder")}
            autocomplete="off"
            autocapitalize="off"
            spellcheck={false}
            value={query}
            onInput={(e) => {
              setQuery(e.currentTarget.value);
              setActive(0);
              setFailed(undefined);
            }}
          />
          <kbd class="command-key">esc</kbd>
        </div>
        <div
          class="command-list"
          data-part="command-list"
          id={`${id}-list`}
          role="listbox"
          aria-label={t("results")}
          data-more={more ? "" : undefined}
          ref={list}
        >
          {groups.map(shown)}
          {retry && (
            <div class="command-group" role="presentation">
              <div class="command-note">{t("accountsFailed")}</div>
              <Row
                command={retry}
                query=""
                rowId={`${id}-${rows}`}
                index={rows}
                selected={rows === at}
                onPoint={(i) => setActive(i)}
                onChoose={choose}
              />
            </div>
          )}
          {waiting && late && (
            <div class="command-skeleton" data-part="command-loading" aria-hidden="true">
              <i />
              <i />
            </div>
          )}
          {nothing && (
            <div class="command-empty" data-part="command-empty">
              <b>{t("none", { typed: query.trim() })}</b>
              <span>{t("noneHint")}</span>
            </div>
          )}
        </div>
        {failed !== undefined && (
          <div class="command-error" role="alert">
            {failed}
          </div>
        )}
        <div class="command-foot" aria-hidden="true">
          <span>
            <kbd>↑</kbd>
            <kbd>↓</kbd> {t("toMove")}
          </span>
          <span>
            <kbd>↵</kbd> {t("toOpen")}
          </span>
        </div>
        <div class="sr-only" role="status" aria-live="polite">
          {waiting
            ? t("loading")
            : query.trim() === ""
              ? ""
              : nothing
                ? t("none", { typed: query.trim() })
                : t("count", { count: flat.length })}
        </div>
      </div>
    </div>
  );
}

function Marked(props: { text: string; query: string }) {
  const found = marks(props.text, props.query);
  if (found.length === 0) return <>{props.text}</>;
  const out: ComponentChildren[] = [];
  let at = 0;
  for (const [start, end] of found) {
    if (start > at) out.push(props.text.slice(at, start));
    out.push(<mark key={start}>{props.text.slice(start, end)}</mark>);
    at = end;
  }
  if (at < props.text.length) out.push(props.text.slice(at));
  return <>{out}</>;
}

function Row(props: {
  command: Command;
  query: string;
  rowId: string;
  index: number;
  selected: boolean;
  hint?: boolean;
  alias?: string;
  note?: string;
  onPoint: (index: number) => void;
  onChoose: (c: Command) => void;
}) {
  const c = props.command;
  return (
    // biome-ignore lint/a11y/useFocusableInteractive: the field holds focus and names the active option
    // biome-ignore lint/a11y/useKeyWithClickEvents: the keys are the field's: arrows move, Enter does
    <div
      role="option"
      id={props.rowId}
      class="command-item"
      data-part="command-item"
      data-kind={c.kind}
      aria-selected={props.selected}
      onPointerMove={() => !props.selected && props.onPoint(props.index)}
      onClick={() => props.onChoose(c)}
    >
      <Icon name={c.icon} />
      <span class="command-label">
        <Marked text={c.label} query={props.query} />
      </span>
      {props.alias !== undefined ? (
        <span class="command-hint" data-part="command-alias">
          {props.alias}
        </span>
      ) : (
        c.hint !== undefined && props.hint !== false && <span class="command-hint">{c.hint}</span>
      )}
      {props.note !== undefined ? (
        <span class="command-done" role="status">
          <Icon name="check" size={14} />
          {props.note}
        </span>
      ) : (
        c.shortcut && (
          <span class="command-shortcut" data-part="command-shortcut">
            {c.shortcut.map((k) => (
              <kbd key={k}>{k}</kbd>
            ))}
          </span>
        )
      )}
    </div>
  );
}
