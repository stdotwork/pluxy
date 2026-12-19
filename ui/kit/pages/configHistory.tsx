import { useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { ConfigHistoryEntry, ConfigHistoryVersion, HistorySubject } from "../api/config";
import { lineDiff } from "../diff";
import { SettingRow } from "../parts";
import { whenText } from "../time";
import { Badge, Button, Notice, useKit, useLoad } from "../ui";
import { ConfigDialog } from "./configDialog";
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

export function ConfigHistory(props: {
  version: unknown;
  blocked: boolean;
  busy: boolean;
  setBusy: (busy: boolean) => void;
  restored: () => void;
}) {
  const { api, unauthorized, themes } = useKit();
  const history = useLoad(() => api.configHistory());
  const [open, setOpen] = useState<ConfigHistoryVersion>();
  const [error, setError] = useState<string>();
  const [message, setMessage] = useState<string>();
  const { reload } = history;
  const mounted = useRef(false);
  useEffect(() => {
    if (mounted.current) reload();
    mounted.current = true;
  }, [props.version, reload]);

  const review = async (entry: ConfigHistoryEntry) => {
    setError(undefined);
    setMessage(undefined);
    const r = await api.configRevision(entry.id);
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
      {history.phase === "failed" && (
        <Notice tone="danger">{t("historyFailed", { error: history.error })}</Notice>
      )}
      {error && <Notice tone="danger">{error}</Notice>}
      {message && <Notice tone="ok">{message}</Notice>}
      {history.phase === "ready" && entries.length === 0 && <p>{t("historyEmpty")}</p>}
      {entries.map((e) => (
        <SettingRow
          key={e.id}
          name={`${t("revision", { id: e.id })} · ${what(e)} · ${whenText(e.at, "exact") ?? e.at} · ${who(e.by)}`}
          description={[
            e.why,
            e.kind === "config" && e.sections?.length
              ? t("historyChanged", { sections: e.sections.join(", ") })
              : "",
          ]
            .filter(Boolean)
            .join(" · ")}
        >
          {e.current ? (
            <Badge tone="ok">{t("currentVersion")}</Badge>
          ) : (
            <Button disabled={props.busy} onClick={() => void review(e)}>
              {t("reviewRevision")}
            </Button>
          )}
        </SettingRow>
      ))}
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
              <pre data-part="diff" class="config-diff">
                {lineDiff(open.now, open.content).map((line, i) => (
                  <span
                    key={i}
                    data-part="diff-line"
                    data-change={line.change === "same" ? undefined : line.change}
                  >
                    {line.change === "add" ? "+ " : line.change === "remove" ? "− " : "  "}
                    {line.text}
                  </span>
                ))}
              </pre>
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
