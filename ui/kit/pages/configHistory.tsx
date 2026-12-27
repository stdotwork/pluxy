import { useEffect, useId, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { ConfigHistoryEntry, ConfigHistoryVersion, HistorySubject } from "../api/config";
import { SkeletonRows } from "../base";
import { lineDiff } from "../diff";
import { Icon, type IconName } from "../icons";
import { Time, whenText } from "../time";
import { Badge, Button, Notice, useKit, useLoad } from "../ui";
import { ConfigDialog, ConfigDiff } from "./configDialog";
import { shownContent } from "./configSource.helpers";
import { configText as t } from "./configStrings";
import { SettingGroup } from "./settingGroup";

const who = (by: string) => {
  switch (by) {
    case "cli":
      return t("byCli");
    case "panel":
      return t("byPanel");
    case "app":
      return t("byApp");
    case "api":
      return t("byApi");
    case "file":
      return t("byFile");
    case "start":
      return t("byStart");
    default:
      return t("byCore");
  }
};

const whoIcon = (by: string): IconName => {
  switch (by) {
    case "cli":
      return "terminal";
    case "panel":
      return "globe";
    case "app":
      return "computer";
    case "api":
      return "plug";
    case "file":
      return "pencil";
    case "start":
      return "file";
    default:
      return "server";
  }
};

const subjectIcon = (subject: HistorySubject): IconName => {
  switch (subject.kind) {
    case "config":
      return "file";
    case "account":
      return "user";
    case "appearance":
      return "appearance";
    default: {
      const _exhaustive: never = subject;
      return _exhaustive;
    }
  }
};

const what = (subject: HistorySubject) => {
  switch (subject.kind) {
    case "config":
      return t("whatConfig");
    case "account":
      return t("whatAccount", { account: subject.account });
    case "appearance":
      return t("whatAppearance");
    default: {
      const _exhaustive: never = subject;
      return _exhaustive;
    }
  }
};

const restoreAbout = (subject: HistorySubject) => {
  switch (subject.kind) {
    case "config":
      return t("restoreAbout");
    case "account":
      return t("restoreAboutAccount");
    case "appearance":
      return t("restoreAboutAppearance");
    default: {
      const _exhaustive: never = subject;
      return _exhaustive;
    }
  }
};

const shown = (content: string, format: ConfigHistoryVersion["format"]) =>
  shownContent(content, format) ?? content;

function HistoryRow(props: {
  entry: ConfigHistoryEntry;
  busy: boolean;
  pending: boolean;
  review: () => void;
}) {
  const e = props.entry;
  const id = useId();
  const sections = e.kind === "config" ? (e.sections ?? []) : [];
  return (
    <li class="config-history-row" data-part="history-row" data-current={e.current ? "" : undefined}>
      <span class="config-history-node" aria-hidden="true">
        <Icon name={subjectIcon(e)} size={14} />
      </span>
      <span class="config-history-main">
        <span class="config-history-title" id={id}>
          <span class="sr-only">{t("revision", { id: e.id })} </span>
          <span class="config-history-what">{what(e)}</span>
          <span class="config-history-rev" aria-hidden="true">
            {t("revisionShort", { id: e.id })}
          </span>
        </span>
        {(e.why || sections.length > 0) && (
          <span class="config-history-why">
            {e.why && <span class="config-history-reason">{e.why}</span>}
            {sections.length > 0 && (
              <span class="config-history-sections">
                <span class="sr-only">{t("historyChangedLabel")} </span>
                {sections.map((section) => (
                  <code key={section} class="config-history-section">
                    {section}
                  </code>
                ))}
              </span>
            )}
          </span>
        )}
      </span>
      <span class="config-history-meta">
        <span class="config-history-when">
          <Time value={e.at} mode="exact" />
        </span>
        <span class="config-history-who">
          <Icon name={whoIcon(e.by)} size={12} />
          {who(e.by)}
        </span>
      </span>
      <span class="config-history-end">
        {e.current ? (
          <Badge tone="ok">{t("currentVersion")}</Badge>
        ) : (
          <Button disabled={props.busy} busy={props.pending} describedBy={id} onClick={props.review}>
            {t("reviewRevision")}
          </Button>
        )}
      </span>
    </li>
  );
}

export function ConfigHistory(props: {
  version: unknown;
  blocked: boolean;
  busy: boolean;
  setBusy: (busy: boolean) => void;
  restored: () => void;
}) {
  const { api, unauthorized, themes } = useKit();
  const history = useLoad("configHistory", () => api.configHistory());
  const [open, setOpen] = useState<ConfigHistoryVersion>();
  const [error, setError] = useState<string>();
  const [message, setMessage] = useState<string>();
  const { reload } = history;
  const mounted = useRef(false);
  useEffect(() => {
    if (mounted.current) reload();
    mounted.current = true;
  }, [props.version, reload]);

  const latest = useRef(0);
  const [pending, setPending] = useState<number>();
  const review = async (entry: ConfigHistoryEntry) => {
    const request = ++latest.current;
    setPending(entry.id);
    setError(undefined);
    setMessage(undefined);
    const r = await api.configRevision(entry.id);
    if (request !== latest.current) return;
    setPending(undefined);
    if (r.status === 401) return unauthorized();
    if (!r.body) setError(t("restoreFailed", { error: problem(r) ?? "" }));
    else if (r.body.kind === "config" && !r.body.now_hash) setError(t("restoreUnverified"));
    else setOpen(r.body);
  };

  const restore = async (version: ConfigHistoryVersion) => {
    props.setBusy(true);
    setError(undefined);
    setMessage(undefined);
    const r = await api.restoreConfig(version.id, version.now_hash);
    props.setBusy(false);
    if (r.status === 401) return unauthorized();
    setOpen(undefined);
    if (version.kind === "config" && r.status === 412) {
      setError(t("restoreStale"));
      reload();
      return;
    }
    if (r.status < 200 || r.status >= 300) {
      setError(t("restoreFailed", { error: problem(r) ?? "" }));
      return;
    }
    const notes = r.body?.notes ?? [];
    setMessage(notes.length ? t("restoredWith", { notes: notes.join("; ") }) : t("restored"));
    reload();
    if (version.kind === "appearance") void themes.refresh();
    props.restored();
  };

  const entries = history.data?.entries ?? [];
  return (
    <SettingGroup title={t("history")} about={t("historyAbout")} card>
      <div class="config-history">
        {history.phase === "failed" && (
          <Notice tone="danger">{t("historyFailed", { error: history.error })}</Notice>
        )}
        {error && <Notice tone="danger">{error}</Notice>}
        {message && <Notice tone="ok">{message}</Notice>}
        {history.phase === "loading" && <SkeletonRows rows={3} height="44px" label={t("historyLoading")} />}
        {history.phase === "ready" && entries.length === 0 && (
          <p class="config-history-empty">
            <Icon name="history" size={16} />
            {t("historyEmpty")}
          </p>
        )}
        {entries.length > 0 && (
          <ol class="config-history-list" aria-label={t("history")}>
            {entries.map((e) => (
              <HistoryRow
                key={e.id}
                entry={e}
                pending={pending === e.id}
                busy={props.busy}
                review={() => void review(e)}
              />
            ))}
          </ol>
        )}
      </div>
      {open && (
        <ConfigDialog
          title={t("restoreTitle", { id: open.id, when: whenText(open.at, "exact") ?? open.at })}
          close={() => {
            if (!props.busy) setOpen(undefined);
          }}
        >
          {open.gone ? (
            <p>{t("restoreGone")}</p>
          ) : open.content === open.now ? (
            <p>{t("restoreSame")}</p>
          ) : (
            <>
              <p>{restoreAbout(open)}</p>
              <div class="config-diff-legend">
                <span data-change="remove">− {t("removed")}</span>
                <span data-change="add">+ {t("added")}</span>
              </div>
              <ConfigDiff>
                {lineDiff(shown(open.now, open.format), shown(open.content, open.format)).map((line, i) => (
                  <span
                    key={i}
                    data-part="diff-line"
                    data-change={line.change === "same" ? undefined : line.change}
                  >
                    {line.change === "add" ? "+ " : line.change === "remove" ? "− " : "  "}
                    {line.text}
                  </span>
                ))}
              </ConfigDiff>
            </>
          )}
          <div class="actions">
            <Button
              variant="primary"
              disabled={
                props.busy ||
                (props.blocked && open.kind === "config") ||
                open.gone ||
                open.content === open.now
              }
              onClick={() => void restore(open)}
            >
              {t("restore")}
            </Button>
            <Button disabled={props.busy} onClick={() => setOpen(undefined)}>
              {t("cancel")}
            </Button>
          </div>
          {props.blocked && open.kind === "config" && <p>{t("restoreNeedsSaved")}</p>}
        </ConfigDialog>
      )}
    </SettingGroup>
  );
}
