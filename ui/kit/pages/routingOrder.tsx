import { useEffect, useRef, useState } from "preact/hooks";
import type { Account } from "../api";
import { Icon } from "../icons";
import { LineCells, lineLook, type RunFix, StatePane } from "../parts";
import { scrollParent } from "../scroll";
import { strings } from "../strings";
import { Button, Empty } from "../ui";
import { type Line, linesOf, type Section } from "./accounts.helpers";
import { headsOf, SectionHead } from "./accountsSection";
import {
  type DropTarget,
  dropOf,
  moveOf,
  orderOf,
  priorityWord,
  standsInWord,
  tierNames,
} from "./routing.helpers";

const t = strings("routing.order", {
  heading: "Account order",
  single: "One account each, so nothing to order: {providers}.",
  nothing:
    "Every provider has one account, so there is nothing to order yet. With a second account at a provider, you choose here which goes first.",
  add: "+ Add an account",
  noAccounts: "No accounts yet.",
  noAccountsText: "Add an account first, then choose here which one pluxy uses first.",
  upFor: "Move {name} up a group",
  downFor: "Move {name} down a group",
  alreadyFirst: "Already first",
  alreadyLast: "Already last",
  weight: "Weight {n}",
  changeWeight: "Change {name}'s weight",
  weightLabel: "Weight",
  weightAbout: "This account takes {n} shares of its group's requests. 0 takes none; empty is 1.",
  inFile: "In the settings file",
  drag: "Drag to change the order",
  newFirst: "Drop here to make a new first group",
  newLast: "Drop here to make a new last group",
});

const ADD = "#/add-account";
const MOVE_PX = 4;
const EDGE_PX = 48;
const SCROLL_STEP = 12;

interface Grip {
  account: Account;
  pointer: number;
  y: number;
  row: HTMLElement;
  moved: boolean;
  stop: () => void;
}

function dropAt(g: Grip, x: number, y: number): { key: string; target: DropTarget } | undefined {
  const zone = document
    .elementsFromPoint(x, y)
    .find((el) => el instanceof HTMLElement && !g.row.contains(el) && el.dataset.drop !== undefined);
  if (!(zone instanceof HTMLElement)) return undefined;
  const section = zone.closest<HTMLElement>(".order-provider");
  if (section?.dataset.extension !== g.account.extension) return undefined;
  const key = zone.dataset.drop ?? "";
  const edge = zone.dataset.edge;
  if (edge === "first" || edge === "last") return { key, target: { edge } };
  const group = Number(zone.dataset.priority);
  return Number.isFinite(group) ? { key, target: { group } } : undefined;
}

function useRestoreFocus(root: { current: HTMLElement | null }, busy: boolean) {
  const [wanted, setWanted] = useState("");
  useEffect(() => {
    if (!wanted || busy) return;
    setWanted("");
    const all = [...(root.current?.querySelectorAll<HTMLElement>("[data-focus-key]") ?? [])];
    const found = all.find((e) => e.dataset.focusKey === wanted);
    if (document.activeElement === found) return;
    const target =
      found && !(found as HTMLButtonElement).disabled
        ? found
        : (found?.closest(".order-arrows")?.querySelector<HTMLElement>("button:not(:disabled)") ?? null);
    target?.focus();
  }, [wanted, busy]);
  return setWanted;
}

export interface OrderProps {
  accounts: Account[];
  sections: readonly Section[];
  now: number;
  weighted: boolean;
  busy: boolean;
  quietAllFixes?: boolean;
  change: (id: string, change: { priority?: number; weight?: number | null }) => Promise<unknown>;
  run: RunFix;
}

function Row(props: {
  line: Line;
  model?: string;
  standsIn: string;
  now: number;
  allConfig: boolean;
  quietFix: boolean;
  moved: boolean;
  accounts: Account[];
  weighted: boolean;
  editing?: string;
  onEdit: (text: string | undefined, save?: boolean) => void;
  onEditText: (text: string) => void;
  move: (direction: "up" | "down") => void;
  setFocus: (key: string) => void;
  dragging: boolean;
  onGrip: (e: PointerEvent) => void;
  run: RunFix;
}) {
  const { line } = props;
  const { account: a, name, status } = line;
  const config = a.source === "config";
  const input = useRef<HTMLInputElement>(null);
  const editing = props.editing !== undefined;
  useEffect(() => {
    if (editing) input.current?.focus();
  }, [editing]);
  const shares = props.editing?.trim() === "" ? 1 : Number(props.editing);
  return (
    <li
      class="al-row order-row"
      data-part="order-row"
      data-account={a.id}
      data-moved={props.moved ? "" : undefined}
      data-dragging={props.dragging ? "" : undefined}
      {...lineLook(line)}
    >
      {!config && (
        <span class="order-handle" title={t("drag")} aria-hidden="true" onPointerDown={props.onGrip}>
          <Icon name="grip" size={14} />
        </span>
      )}
      <LineCells
        {...line}
        model={props.model}
        now={props.now}
        quietFix={props.quietFix}
        run={props.run}
        note={status.kind !== "kept_aside" ? undefined : status.chain ? status.sentence : props.standsIn}
      />
      {!props.allConfig && (
        <div class="order-controls">
          {config ? (
            <a class="order-file" href={`#/settings/config-file?account=${encodeURIComponent(a.id)}`}>
              {t("inFile")}
            </a>
          ) : (
            <>
              {props.weighted && (
                <Button
                  label={t("changeWeight", { name })}
                  focusKey={`weight ${a.id}`}
                  onClick={() => props.onEdit(a.weight === undefined ? "" : String(a.weight))}
                >
                  <span class="num">{t("weight", { n: a.weight ?? 1 })}</span>
                </Button>
              )}
              <span class="order-arrows">
                {(["up", "down"] as const).map((direction) => {
                  const why =
                    moveOf(props.accounts, a.id, direction) === undefined
                      ? t(direction === "up" ? "alreadyFirst" : "alreadyLast")
                      : undefined;
                  const whyId = `order-${direction}-${a.id}-why`;
                  return (
                    <span key={direction} class="order-arrow" data-direction={direction} title={why}>
                      <Button
                        variant="ghost"
                        disabled={!!why}
                        focusKey={`${direction} ${a.id}`}
                        describedBy={why ? whyId : undefined}
                        label={t(direction === "up" ? "upFor" : "downFor", { name })}
                        onClick={() => {
                          props.setFocus(`${direction} ${a.id}`);
                          props.move(direction);
                        }}
                      >
                        <Icon name="chevron" size={14} />
                      </Button>
                      {why && (
                        <span id={whyId} hidden>
                          {why}
                        </span>
                      )}
                    </span>
                  );
                })}
              </span>
            </>
          )}
        </div>
      )}
      {editing && (
        <label class="order-weight field" data-part="field">
          <span class="label">{t("weightLabel")}</span>
          <input
            ref={input}
            data-slot="input"
            type="number"
            min="0"
            step="1"
            aria-label={t("changeWeight", { name })}
            data-focus-key={`weight ${a.id}`}
            value={props.editing}
            onInput={(e) => props.onEditText(e.currentTarget.value)}
            onBlur={() => props.onEdit(undefined, true)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                props.setFocus(`weight ${a.id}`);
                props.onEdit(undefined, true);
              }
              if (e.key === "Escape") {
                e.preventDefault();
                props.setFocus(`weight ${a.id}`);
                props.onEdit(undefined, false);
              }
            }}
          />
          <small class="hint">{t("weightAbout", { n: Number.isFinite(shares) ? shares : 1 })}</small>
        </label>
      )}
    </li>
  );
}

export function AccountOrder(props: OrderProps) {
  const root = useRef<HTMLElement>(null);
  const setFocus = useRestoreFocus(root, props.busy);
  const [weight, setWeightState] = useState<{ id: string; text: string }>();
  const typing = useRef<{ id: string; text: string } | undefined>(undefined);
  const setWeight = (next?: { id: string; text: string }) => {
    typing.current = next;
    setWeightState(next);
  };
  const [dragging, setDraggingState] = useState<Account>();
  const draggingRef = useRef<Account | undefined>(undefined);
  const setDragging = (next?: Account) => {
    draggingRef.current = next;
    setDraggingState(next);
  };
  const [dragOver, setDragOver] = useState<string>();
  const grip = useRef<Grip | undefined>(undefined);
  const [movedId, setMovedId] = useState<string>();
  const movedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(movedTimer.current), []);

  const markMoved = (id: string) => {
    clearTimeout(movedTimer.current);
    setMovedId(id);
    movedTimer.current = setTimeout(() => setMovedId(undefined), 320);
  };

  const { sections, single } = orderOf(props.accounts, props.weighted);
  const lines = new Map(linesOf(props.sections).map((l) => [l.account.id, l]));

  const firstRepairId = props.quietAllFixes
    ? undefined
    : sections
        .flatMap((s) => s.tiers.flatMap((tier) => tier.accounts))
        .find((a) => lines.get(a.id)?.status.fix?.primary)?.id;

  const edit = (a: Account, text: string | undefined, save?: boolean) => {
    if (text !== undefined) return setWeight({ id: a.id, text });
    const typed = typing.current?.id === a.id ? typing.current.text.trim() : undefined;
    setWeight(undefined);
    if (!save || typed === undefined) return;
    const next = typed === "" ? null : Number(typed);
    if (next !== null && !(Number.isInteger(next) && next >= 0)) return;
    if (next !== (a.weight ?? null)) void props.change(a.id, { weight: next });
  };
  const dropOn = (target: DropTarget) => {
    const moved = draggingRef.current;
    setDragging(undefined);
    setDragOver(undefined);
    if (!moved) return;
    const priority = dropOf(props.accounts, moved.id, target);
    if (priority !== undefined) {
      markMoved(moved.id);
      void props.change(moved.id, { priority });
    }
  };
  const release = (drop: boolean, at?: { x: number; y: number }) => {
    const g = grip.current;
    if (!g) return;
    grip.current = undefined;
    g.stop();
    g.row.style.transform = "";
    const found = drop && g.moved && at ? dropAt(g, at.x, at.y) : undefined;
    if (found) {
      draggingRef.current = g.account;
      dropOn(found.target);
      return;
    }
    setDragging(undefined);
    setDragOver(undefined);
  };
  const startGrip = (a: Account) => (e: PointerEvent) => {
    if (e.button !== 0 || grip.current) return;
    const row =
      e.currentTarget instanceof HTMLElement ? e.currentTarget.closest<HTMLElement>(".order-row") : null;
    if (!row) return;
    e.preventDefault();
    const scroller = scrollParent(row);
    const startScroll = scroller?.scrollTop ?? 0;
    const move = (ev: PointerEvent) => {
      const g = grip.current;
      if (!g || ev.pointerId !== g.pointer) return;
      if (scroller) {
        const box = scroller.getBoundingClientRect();
        if (ev.clientY < box.top + EDGE_PX) scroller.scrollTop -= SCROLL_STEP;
        else if (ev.clientY > box.bottom - EDGE_PX) scroller.scrollTop += SCROLL_STEP;
      }
      const dy = ev.clientY - g.y + ((scroller?.scrollTop ?? 0) - startScroll);
      if (!g.moved && Math.abs(dy) < MOVE_PX) return;
      g.moved = true;
      g.row.style.transform = `translateY(${dy}px)`;
      const key = dropAt(g, ev.clientX, ev.clientY)?.key;
      setDragOver((now) => (now === key ? now : key));
    };
    const up = (ev: PointerEvent) => {
      if (ev.pointerId === grip.current?.pointer) release(true, { x: ev.clientX, y: ev.clientY });
    };
    const cancel = (ev: PointerEvent) => {
      if (ev.pointerId === grip.current?.pointer) release(false);
    };
    const key = (ev: KeyboardEvent) => {
      if (ev.key !== "Escape") return;
      ev.preventDefault();
      ev.stopPropagation();
      release(false);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("keydown", key, true);
    grip.current = {
      account: a,
      pointer: e.pointerId,
      y: e.clientY,
      row,
      moved: false,
      stop: () => {
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", cancel);
        window.removeEventListener("keydown", key, true);
      },
    };
    setDragging(a);
  };
  useEffect(() => () => grip.current?.stop(), []);

  if (props.accounts.length === 0) {
    return (
      <div class="order-empty card">
        <StatePane kind="empty" title={t("noAccounts")} primary={{ label: t("add"), href: ADD }}>
          {t("noAccountsText")}
        </StatePane>
      </div>
    );
  }
  return (
    <div
      ref={root as { current: HTMLDivElement | null }}
      class="order"
      data-weighted={props.weighted ? "" : undefined}
      aria-busy={props.busy ? "true" : undefined}
    >
      {sections.length === 0 ? (
        <div class="order-empty card">
          <Empty
            action={
              <a class="btn" data-part="button" data-variant="quiet" href={ADD}>
                {t("add")}
              </a>
            }
          >
            {t("nothing")}
          </Empty>
        </div>
      ) : (
        <div class="order-providers al-list">
          {sections.map((section) => {
            const shown = props.sections.find((s) => s.extension === section.extension);
            if (!shown) return null;
            const heads = headsOf(linesOf([shown]));
            const allConfig = section.tiers.every((tier) =>
              tier.accounts.every((a) => a.source === "config"),
            );
            const firstEdge = `${section.extension}:first`;
            const lastEdge = `${section.extension}:last`;
            return (
              <section
                key={section.extension}
                class="al-section order-provider"
                data-extension={section.extension}
                data-all-config={allConfig ? "" : undefined}
                data-dragging={dragging?.extension === section.extension ? "" : undefined}
                aria-label={section.name}
              >
                <SectionHead section={shown} heads={heads} now={props.now} level={3}>
                  {allConfig && (
                    <a class="order-file" href="#/settings/config-file">
                      {t("inFile")}
                    </a>
                  )}
                  <div
                    class="order-edge"
                    aria-hidden="true"
                    data-edge="first"
                    data-drop={firstEdge}
                    data-over={dragOver === firstEdge ? "" : undefined}
                  >
                    {t("newFirst")}
                  </div>
                </SectionHead>
                {section.tiers.map((tier, index, tiers) => {
                  const tierKey = `${section.extension}:${tier.priority}`;
                  const tierName = tierNames(tiers, section.kind, props.weighted)[index];
                  return (
                    <div
                      key={tier.priority}
                      class="order-tier"
                      data-part="tier"
                      data-priority={tier.priority}
                      data-drop={tierKey}
                      data-first={index === 0 ? "" : undefined}
                      data-over={dragOver === tierKey ? "" : undefined}
                    >
                      {tiers.length > 1 && (
                        <div class="order-tier-head">
                          <h4>{tierName}</h4>
                          <span class="order-tier-priority num">{priorityWord(tier.priority)}</span>
                        </div>
                      )}
                      <ul
                        class="al-rows"
                        aria-label={tierName}
                        data-headed={heads.length > 0 ? "" : undefined}
                      >
                        {tier.accounts.map((a) => {
                          const line = lines.get(a.id);
                          if (!line) return null;
                          return (
                            <Row
                              key={a.id}
                              line={line}
                              model={shown.model}
                              standsIn={standsInWord(section.kind ?? undefined)}
                              now={props.now}
                              allConfig={allConfig}
                              quietFix={a.id !== firstRepairId}
                              moved={movedId === a.id}
                              accounts={props.accounts}
                              weighted={props.weighted}
                              editing={weight?.id === a.id ? weight.text : undefined}
                              onEdit={(text, save) => edit(a, text, save)}
                              onEditText={(text) => setWeight({ id: a.id, text })}
                              move={(direction) => {
                                const priority = moveOf(props.accounts, a.id, direction);
                                if (priority !== undefined) {
                                  markMoved(a.id);
                                  void props.change(a.id, { priority });
                                }
                              }}
                              setFocus={setFocus}
                              dragging={dragging?.id === a.id}
                              onGrip={startGrip(a)}
                              run={props.run}
                            />
                          );
                        })}
                      </ul>
                    </div>
                  );
                })}
                <div
                  class="order-edge"
                  aria-hidden="true"
                  data-edge="last"
                  data-drop={lastEdge}
                  data-over={dragOver === lastEdge ? "" : undefined}
                >
                  {t("newLast")}
                </div>
              </section>
            );
          })}
        </div>
      )}
      {sections.length > 0 && single.length > 0 && (
        <p class="order-single muted">{t("single", { providers: single.join(", ") })}</p>
      )}
    </div>
  );
}
