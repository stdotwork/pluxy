import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import type { Piece, PieceContext, SlotReply, SlotSuggestion } from "../api/pieces";
import { Button } from "../base";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { rich, strings } from "../strings";
import { useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { useInstaller } from "./consent";
import { PieceCard } from "./pieces";
import { offlineSuggestions, type Slot as SlotId, SUGGESTIONS_SHOWN, type Suggestion } from "./slots";

const t = strings("extensions.slot", {
  install: "Install",
  installing: "Installing…",
  installName: "Install {name}",
  find: "Find in Extensions",
  more: "More in Extensions",
  moreCount: { one: "1 more in Extensions", other: "{count} more in Extensions" },
  hide: "Hide suggestions",
  hidden: "Suggestions hidden",
  hiddenWhere: "Turn them back on in Settings › General.",
  hiddenNote: "Suggestions hidden. Show them again in {link}.",
  generalLink: "Settings › General",
  undo: "Undo",
  extension: "Extension",
  bundled: "Comes with pluxy",
  verified: "Verified",
  verifiedBy: "Verified by {signer}",
  unverified: "Unverified",
  offline: "pluxy could not read its extension lists, so these are only ideas to look for in Extensions.",
  failed: "Could not install {name}: {reason}",
});

export const SUGGESTIONS_PREF = "extension-suggestions";

const PIECES_POLL_FLOOR_MS = 5_000;
const IDLE_POLL_MS = 60_000;

const suggestionWatchers = new Set<() => void>();

export function useSuggestionsShown(): [boolean, (shown: boolean) => void] {
  const { host } = useKit();
  const [shown, setShown] = useState(() => host.prefs.get(SUGGESTIONS_PREF) !== "hidden");
  useEffect(() => {
    const sync = () => setShown(host.prefs.get(SUGGESTIONS_PREF) !== "hidden");
    suggestionWatchers.add(sync);
    return () => {
      suggestionWatchers.delete(sync);
    };
  }, [host]);
  const set = (next: boolean) => {
    host.prefs.set(SUGGESTIONS_PREF, next ? null : "hidden");
    setShown(next);
    for (const sync of suggestionWatchers) sync();
  };
  return [shown, set];
}

const POLLED_SOURCES: readonly string[] = ["program", "quota.history"];

const polled = (p: Piece) => POLLED_SOURCES.includes(p.source);

function pollMs(pieces: readonly Piece[], followed: boolean): number {
  const fromPolled = pieces.filter(polled).map((p) => p.refresh_seconds * 1000);
  const idle = followed ? [] : [IDLE_POLL_MS];
  if (fromPolled.length === 0) return IDLE_POLL_MS;
  return Math.max(PIECES_POLL_FLOOR_MS, Math.min(...fromPolled, ...idle));
}

function tierText(s: SlotSuggestion): string {
  switch (s.tier) {
    case "bundled":
      return t("bundled");
    case "verified":
    case "pick":
      return s.signer ? t("verifiedBy", { signer: s.signer }) : t("verified");
    default:
      return t("unverified");
  }
}

export type Offer =
  | { kind: "registry"; suggestion: SlotSuggestion }
  | { kind: "offline"; suggestion: Suggestion };

export interface Offers {
  offers: Offer[];
  more: number;
  offline: boolean;
}

const NO_OFFERS: Offers = { offers: [], more: 0, offline: false };

export function offersOf(slot: SlotId, reply: SlotReply | undefined): Offers {
  if (reply === undefined) return NO_OFFERS;
  const fromRegistry = reply.suggestions ?? [];
  if (fromRegistry.length === 0 && reply.registries_read === 0) {
    return {
      offers: offlineSuggestions(slot)
        .slice(0, SUGGESTIONS_SHOWN)
        .map((suggestion) => ({ kind: "offline", suggestion })),
      more: 0,
      offline: true,
    };
  }
  return {
    offers: fromRegistry.slice(0, SUGGESTIONS_SHOWN).map((suggestion) => ({ kind: "registry", suggestion })),
    more: (reply.more ?? 0) + Math.max(0, fromRegistry.length - SUGGESTIONS_SHOWN),
    offline: false,
  };
}

function RegistryOffer(props: { suggestion: SlotSuggestion; onInstalled: () => void }) {
  const { api } = useKit();
  const s = props.suggestion;
  const installer = useInstaller(() => props.onInstalled());
  const busy = installer.busy;
  const error =
    installer.error === undefined ? undefined : t("failed", { name: s.title, reason: installer.error });
  const start = () =>
    installer.start({ mode: "install", name: s.title, run: (consent) => api.installSuggested(s, consent) });
  return (
    <li class="slot-offer" data-part="slot-suggestion" data-package={s.id} data-busy={busy ? "" : undefined}>
      <span class="slot-offer-kind">
        {t("extension")} · {tierText(s)}
      </span>
      <span class="slot-offer-title">{s.title}</span>
      <span class="slot-offer-line">{s.summary}</span>
      <Button
        variant="secondary"
        size="small"
        busy={busy}
        disabled={busy}
        label={t("installName", { name: s.title })}
        onClick={start}
      >
        {busy ? t("installing") : t("install")}
      </Button>
      {error && (
        <p class="slot-offer-error" role="alert">
          {error}
        </p>
      )}
      {installer.dialog}
    </li>
  );
}

function OfflineOffer(props: { suggestion: Suggestion }) {
  const s = props.suggestion;
  return (
    <li class="slot-offer" data-part="slot-suggestion" data-shape={s.shape}>
      <span class="slot-offer-kind">{t("extension")}</span>
      <span class="slot-offer-title">{s.title}</span>
      <span class="slot-offer-line">{s.line}</span>
      <a class="slot-offer-link" href="#/extensions">
        {t("find")}
      </a>
    </li>
  );
}

interface KeyedReply {
  key: string;
  reply: SlotReply;
}

export function useSlot(slot: SlotId, context: PieceContext = {}) {
  const { api } = useKit();
  const key = `${slot}|${context.account ?? ""}|${context.request ?? ""}|${context.package ?? ""}`;
  const keyed = useLoad(async (): Promise<Reply<KeyedReply>> => {
    const r = await api.slot(slot, context);
    return { ...r, body: r.body && { key, reply: r.body } };
  });
  const data = keyed.data?.key === key ? keyed.data.reply : undefined;
  const loaded = { ...keyed, data };
  const loadedKey = useRef(key);
  const { reload } = loaded;
  useEffect(() => {
    if (loadedKey.current === key) return;
    loadedKey.current = key;
    reload();
  }, [key, reload]);
  const followed = useCoreEvents(["pieces.changed"], (signal) => {
    if (signal.kind === "resync") return loaded.reload();
    const data: unknown = signal.event.data;
    const slots = typeof data === "object" && data !== null && "slots" in data ? data.slots : undefined;
    if (Array.isArray(slots) && slots.includes(slot)) loaded.reload();
  });
  const pieces = loaded.data?.pieces ?? [];
  usePoll(loaded.reload, pollMs(pieces, followed), !followed || pieces.some(polled));
  return loaded;
}

export type SlotLayout = "cards" | "stack" | "rows";

export function Slot(props: {
  slot: SlotId;
  context?: PieceContext;
  title?: string;
  offerTitle?: string;
  layout?: SlotLayout;
  suggest?: boolean;
  fits?: (packageId: string) => boolean;
  head?: ComponentChildren;
}) {
  const loaded = useSlot(props.slot, props.context);
  const { toasts } = useKit();
  const [shown, setShown] = useSuggestionsShown();
  const [justHidden, setJustHidden] = useState(false);
  const undo = () => {
    setJustHidden(false);
    setShown(true);
  };
  const hide = () => {
    setJustHidden(true);
    setShown(false);
    toasts?.show({ kind: "undo", title: t("hidden"), body: t("hiddenWhere"), undo });
  };
  const [now, setNow] = useState(() => Date.now());
  usePoll(() => setNow(Date.now()), 30_000);
  const reply = loaded.data;
  const pieces = reply?.pieces ?? [];
  const all = shown && props.suggest !== false ? offersOf(props.slot, reply) : NO_OFFERS;
  const { more, offline } = all;
  const offers = props.fits ? all.offers.filter((o) => props.fits?.(o.suggestion.id)) : all.offers;
  const hiddenNote = justHidden && !shown;
  if (pieces.length === 0 && offers.length === 0 && !hiddenNote) return null;
  const hasCards = pieces.length > 0 || offers.length > 0;
  const title = pieces.length > 0 ? props.title : (props.offerTitle ?? props.title);
  return (
    <section
      class="slot"
      data-part="slot"
      data-slot={props.slot}
      data-layout={props.layout ?? "cards"}
      aria-label={title ?? props.slot}
    >
      {hasCards && (title || offers.length > 0) && (
        <header class="slot-head">
          {title && <h2 class="slot-title">{title}</h2>}
          {props.head}
          {offers.length > 0 && (
            <button type="button" class="slot-hide" onClick={hide}>
              {t("hide")}
            </button>
          )}
        </header>
      )}
      {offline && offers.length > 0 && <p class="slot-offline">{t("offline")}</p>}
      {hasCards && (
        <ul class="slot-grid">
          {pieces.map((p) => (
            <li key={`${p.package}/${p.id}`} class="slot-piece">
              <PieceCard
                piece={p}
                now={now}
                showPackage={props.context?.package === undefined}
                detail={props.context?.package !== undefined}
              />
            </li>
          ))}
          {offers.map((o) =>
            o.kind === "registry" ? (
              <RegistryOffer key={o.suggestion.id} suggestion={o.suggestion} onInstalled={loaded.reload} />
            ) : (
              <OfflineOffer key={o.suggestion.id} suggestion={o.suggestion} />
            ),
          )}
        </ul>
      )}
      {offers.length > 0 && (
        <a class="slot-more" href={`#/extensions?slot=${encodeURIComponent(props.slot)}`}>
          {more > 0 ? t("moreCount", { count: more }) : t("more")}
          <Icon name="chevron" size={12} />
        </a>
      )}
      {hiddenNote && (
        <p class="slot-hidden" data-part="slot-hidden" role="status">
          <span>
            {rich(t("hiddenNote"), {
              link: <a href="#/settings/general">{t("generalLink")}</a>,
            })}
          </span>
          <button type="button" class="slot-undo" onClick={undo}>
            {t("undo")}
          </button>
        </p>
      )}
    </section>
  );
}
