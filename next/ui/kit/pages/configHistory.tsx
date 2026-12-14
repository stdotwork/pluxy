import { useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { ConfigHistoryEntry, ConfigHistoryVersion } from "../api/config";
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

export function ConfigHistory(props: {
  version: unknown;
  blocked: boolean;
  busy: boolean;
  setBusy: (busy: boolean) => void;
  restored: () => void;
}) {
  const { api, unauthorized } = useKit();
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
    const r = await api.configRevision(entry.id);
    if (r.status === 401) return unauthorized();
    if (r.body) setOpen(r.body);
    else setError(t("restoreFailed", { error: problem(r) ?? "" }));
  };

  const restore = async (id: number) => {
    props.setBusy(true);
    setError(undefined);
    const r = await api.restoreConfig(id);
    props.setBusy(false);
    if (r.status === 401) return unauthorized();
    if (r.status < 200 || r.status >= 300) {
      setOpen(undefined);
      setError(t("restoreFailed", { error: problem(r) ?? "" }));
      return;
    }
    setOpen(undefined);
    setMessage(t("restored"));
    reload();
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
          name={`${t("revision", { id: e.id })} · ${whenText(e.at, "exact") ?? e.at} · ${who(e.by)}`}
          description={[
            e.why,
            e.sections?.length ? t("historyChanged", { sections: e.sections.join(", ") }) : "",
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
          {open.content === open.now ? (
            <p>{t("restoreSame")}</p>
          ) : (
            <>
              <p>{t("restoreAbout")}</p>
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
              disabled={props.busy || props.blocked || open.content === open.now}
              onClick={() => void restore(open.id)}
            >
              {t("restore")}
            </Button>
            <Button disabled={props.busy} onClick={() => setOpen(undefined)}>
              {t("cancel")}
            </Button>
          </div>
          {props.blocked && <p>{t("restoreNeedsSaved")}</p>}
        </ConfigDialog>
      )}
    </SettingGroup>
  );
}
