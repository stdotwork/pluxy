import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { type ClientConnection, type ClientUpdate, problem, type SetupClient } from "../api";
import { Button } from "../base";
import type { Reply } from "../host";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Time } from "../time";
import { useKit } from "../ui";

const t = strings("toolUpdate", {
  offered: "This pluxy has newer settings for {tool}.",
  offeredEdited: "This pluxy has newer settings for {tool}. It asks first, because you changed some of them.",
  applied: "pluxy updated {tool}'s settings {time}. Start {tool} again so it reads them.",
  appliedEarlier: "pluxy updated {tool}'s settings {time}.",
  youChanged: "you changed this",
  update: "Update",
  keep: "Keep mine",
  undo: "Undo",
  updateNamed: "Update {tool}'s settings",
  keepNamed: "Keep mine for {tool}",
  undoNamed: "Undo the update of {tool}'s settings",
  changes: "What changed",
  every: { one: "Show the {count} setting", other: "Show all {count} settings" },
  notShown: { one: "and {count} more", other: "and {count} more" },
  hidden: "not shown",
  none: "none",
  kept: "{tool} keeps your settings. pluxy asks again when a later version has newer ones.",
  undone: "{tool} has the settings it had before the update.",
  updateFailed: "Could not update {tool}. {reason}",
  keepFailed: "Could not keep {tool}'s settings. {reason}",
  undoFailed: "Could not undo the update of {tool}. {reason}",
});

type Verb = "update" | "keep" | "undo";

export interface ToolUpdateNote {
  tone: "ok" | "danger";
  text: string;
}

function UpdateChanges(props: { update: ClientUpdate }) {
  const p = usePrivacy();
  const { changes, more = 0, summary = [] } = props.update;
  const value = (v?: string) => (v ? p.text(v) : undefined);
  return (
    <>
      {summary.length > 0 && (
        <ul class="tool-update-lines">
          {summary.map((line) => (
            <li key={line.text}>
              {p.text(line.text)}
              {line.edited && <span class="tool-update-edited"> · {t("youChanged")}</span>}
            </li>
          ))}
        </ul>
      )}
      <details class="tool-update-every" open={summary.length === 0}>
        <summary>{t("every", { count: changes.length + more })}</summary>
        <ul>
          {changes.map((c) => (
            <li key={`${c.file} ${c.setting}`}>
              <span class="mono">{c.setting || p.text(c.file)}</span>
              <span class="muted">
                {c.change === "added"
                  ? (value(c.to) ?? t("hidden"))
                  : `${value(c.from) ?? t("hidden")} → ${c.change === "removed" ? t("none") : (value(c.to) ?? t("hidden"))}`}
              </span>
            </li>
          ))}
          {more > 0 && <li class="muted">{t("notShown", { count: more })}</li>}
        </ul>
      </details>
    </>
  );
}

export function useToolUpdate(props: {
  client: SetupClient;
  place: "row" | "page";
  onNote: (note?: ToolUpdateNote) => void;
  onChanged: () => void;
}): ComponentChildren {
  const { client, place } = props;
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [busy, setBusy] = useState<Verb>();
  const [shownAt, setShownAt] = useState<string>();
  const marked = useRef<string>(undefined);
  const { update, name: tool } = client;
  const appliedAt = update?.state === "applied" ? update.at : undefined;
  const isNew = update?.state === "applied" && update.seen !== true;
  useEffect(() => {
    if (!appliedAt || !isNew || marked.current === appliedAt) return;
    const show = () => {
      if (document.visibilityState !== "visible" || marked.current === appliedAt) return;
      marked.current = appliedAt;
      setShownAt(appliedAt);
      void api.seenClientUpdate(client.id);
    };
    show();
    document.addEventListener("visibilitychange", show);
    return () => document.removeEventListener("visibilitychange", show);
  }, [appliedAt, isNew, client.id]);

  if (!update) return null;
  const fresh = isNew || shownAt === appliedAt;
  if (update.state === "applied" && !fresh && place === "row") return null;

  const act = async (verb: Verb, call: () => Promise<Reply<ClientConnection>>) => {
    if (busy) return;
    setBusy(verb);
    props.onNote(undefined);
    const reply = await call();
    setBusy(undefined);
    if (reply.status === 401) return unauthorized();
    const why = problem(reply);
    if (why !== undefined) {
      const failed = { update: "updateFailed", keep: "keepFailed", undo: "undoFailed" } as const;
      props.onNote({ tone: "danger", text: t(failed[verb], { tool, reason: p.text(why) }) });
    } else if (verb === "update") {
      const now = reply.body?.client.update;
      if (now?.state === "applied") setShownAt(now.at);
    } else {
      props.onNote({ tone: "ok", text: t(verb === "keep" ? "kept" : "undone", { tool }) });
    }
    props.onChanged();
  };

  const frame = (says: ComponentChildren, body: ComponentChildren, actions: ComponentChildren) => (
    <section class="tool-update" data-part="tool-update" data-state={update.state} data-place={place}>
      <div class="tool-update-text">
        <p class="tool-update-says">{says}</p>
        {body}
      </div>
      <div class="tool-update-actions">{actions}</div>
    </section>
  );

  if (update.state === "offered") {
    const { plan } = update;
    const edited = update.changes.some((c) => c.edited);
    return frame(
      t(edited ? "offeredEdited" : "offered", { tool }),
      <UpdateChanges update={update} />,
      <>
        <Button
          size="small"
          variant={place === "page" ? "primary" : undefined}
          busy={busy === "update"}
          disabled={busy !== undefined && busy !== "update"}
          label={t("updateNamed", { tool })}
          onClick={() => void act("update", () => api.updateClient(client.id, plan))}
        >
          {t("update")}
        </Button>
        <Button
          size="small"
          busy={busy === "keep"}
          disabled={busy !== undefined && busy !== "keep"}
          label={t("keepNamed", { tool })}
          onClick={() => void act("keep", () => api.keepClientSettings(client.id))}
        >
          {t("keep")}
        </Button>
      </>,
    );
  }
  return frame(
    rich(t(fresh ? "applied" : "appliedEarlier", { tool }), { time: <Time value={update.at} /> }),
    fresh ? (
      <UpdateChanges update={update} />
    ) : (
      <details class="tool-update-changes">
        <summary>{t("changes")}</summary>
        <UpdateChanges update={update} />
      </details>
    ),
    <Button
      size="small"
      busy={busy === "undo"}
      label={t("undoNamed", { tool })}
      onClick={() => void act("undo", () => api.undoClientUpdate(client.id))}
    >
      {t("undo")}
    </Button>,
  );
}

export function ToolUpdateCard(props: {
  client: SetupClient;
  onNote: (note?: ToolUpdateNote) => void;
  onChanged: () => void;
}) {
  return <>{useToolUpdate({ ...props, place: "page" })}</>;
}
