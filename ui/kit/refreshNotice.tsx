import type { ComponentChildren, Ref } from "preact";
import { useLayoutEffect, useRef, useState } from "preact/hooks";
import { Button } from "./base";
import { Icon } from "./icons";
import { accountHref } from "./parts/account";
import { type Privacy, usePrivacy } from "./privacy";
import { type ReadName, readWord } from "./reads";
import { type RefreshHub, type Unread, useHubState } from "./refresh";
import { rich, strings } from "./strings";

const t = strings("refreshNotice", {
  failed: "Could not refresh {reads}.",
  kept: "What was read before stays on the page.",
  of: "{read} for {accounts}",
  more: "and {n} more",
  fewer: "Show fewer",
  tryAgain: "Try again",
});

export const READS_NAMED = 3;

interface Named {
  key: string;
  name: string;
  href?: string;
}

interface Group {
  what?: ReadName;
  items: Named[];
}

function groupsOf(unread: readonly Unread[], p: Privacy): Group[] {
  const pages: Named[] = [];
  const by = new Map<ReadName, Named[]>();
  for (const { what, account } of unread) {
    if (!account) pages.push({ key: what, name: readWord(what) });
    else {
      const named = { key: account.id, name: p.id(account.name), href: accountHref(account.id) };
      by.set(what, [...(by.get(what) ?? []), named]);
    }
  }
  const groups: Group[] = [...by].map(([what, items]) => ({ what, items }));
  return pages.length > 0 ? [{ items: pages }, ...groups] : groups;
}

const joined = (parts: ComponentChildren[]) => parts.flatMap((part, i) => (i === 0 ? [part] : [", ", part]));

function readsLine(
  groups: Group[],
  named: (item: Named, place: number, group: string) => ComponentChildren,
  more: (n: number, group: string) => ComponentChildren,
  most: number,
): ComponentChildren[] {
  return joined(
    groups.map(({ what, items }) => {
      const group = what ?? "pages";
      const shown = items.slice(0, most).map((item, place) => named(item, place, group));
      const left = items.length - shown.length;
      const line = [...joined(shown), ...(left > 0 ? [" ", more(left, group)] : [])];
      return what ? rich(t("of"), { read: readWord(what), accounts: line }) : line;
    }),
  );
}

export function failedWords(unread: readonly Unread[], p: Privacy): string {
  const line = readsLine(
    groupsOf(unread, p),
    (item) => item.name,
    (n) => t("more", { n }),
    READS_NAMED,
  );
  return t("failed", { reads: line.flat(4).join("") });
}

const PAGE = '[data-part="settings"], [data-part="shell"]';
const PAGE_REFRESH = '[data-part="page-refresh"] button';

export function RefreshNotice(props: { hub: RefreshHub }) {
  const { hub } = props;
  const p = usePrivacy();
  const state = useHubState(hub);
  const [all, setAll] = useState(false);
  const toggled = useRef("");
  const box = useRef<HTMLDivElement>(null);
  const landing = useRef<HTMLElement>(null);
  const running = state.offered && state.phase === "running";
  const shown = state.offered && state.unread.length > 0;
  const page = box.current?.parentElement?.closest(PAGE);
  const held = !!box.current?.contains(document.activeElement);
  useLayoutEffect(() => {
    if (running) setAll(false);
  }, [running]);
  useLayoutEffect(() => {
    if (!held || !state.offered || document.activeElement !== document.body) return;
    const next = shown
      ? (landing.current ?? box.current?.querySelector<HTMLElement>(":scope > .b-button"))
      : page?.querySelector<HTMLElement>(PAGE_REFRESH);
    next?.focus();
  });
  if (!shown) return null;
  const groups = groupsOf(state.unread, p);
  const long = groups.some((g) => g.items.length > READS_NAMED);
  const line = readsLine(
    groups,
    (item, place, group) => {
      const lands = all && group === toggled.current && place === READS_NAMED;
      if (item.href)
        return (
          <a key={item.key} href={item.href} ref={lands ? (landing as Ref<HTMLAnchorElement>) : undefined}>
            {item.name}
          </a>
        );
      return lands ? (
        <span key={item.key} tabIndex={-1} ref={landing}>
          {item.name}
        </span>
      ) : (
        item.name
      );
    },
    (n, group) => (
      <button
        type="button"
        class="refresh-notice-more"
        aria-expanded="false"
        ref={group === toggled.current ? (landing as Ref<HTMLButtonElement>) : undefined}
        onClick={() => {
          toggled.current = group;
          setAll(true);
        }}
      >
        {t("more", { n })}
      </button>
    ),
    all ? Number.POSITIVE_INFINITY : READS_NAMED,
  );
  return (
    <div class="refresh-notice" data-part="refresh-notice" ref={box}>
      <Icon name="alert" size={16} />
      <p class="refresh-notice-text">
        {rich(t("failed"), { reads: line })} <span class="refresh-notice-kept">{t("kept")}</span>
        {all && long && (
          <>
            {" "}
            <button
              type="button"
              class="refresh-notice-more"
              aria-expanded="true"
              onClick={() => setAll(false)}
            >
              {t("fewer")}
            </button>
          </>
        )}
      </p>
      <Button size="small" busy={running} disabled={state.disabled} onClick={() => hub.refresh()}>
        {t("tryAgain")}
      </Button>
    </div>
  );
}
