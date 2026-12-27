import { useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { ConfigDocument } from "../api/config";
import { useHosted } from "../hosted";
import { splitHash } from "../nav";
import { StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { usePageRefresh, useRefreshSource } from "../refresh";
import { guardLeave } from "../shell";
import { Button, Notice, PageHead, useKit } from "../ui";
import { ConfigDialog } from "./configDialog";
import { ConfigHistory } from "./configHistory";
import { ConfigSource } from "./configSource";
import { shownContent } from "./configSource.helpers";
import { fileError, configText as t } from "./configStrings";
import { SettingsColumn } from "./settingGroup";
import { pageTitle } from "./titles";

function PaneCard(props: Parameters<typeof StatePane>[0]) {
  return (
    <div class="setting-group-card" data-part="setting-card">
      <StatePane {...props} />
    </div>
  );
}

type FileLoad =
  | { phase: "loading" }
  | { phase: "ready"; doc: ConfigDocument; reformatted: boolean; blocked?: string }
  | { phase: "broken"; error: string }
  | { phase: "failed"; error: string };

function readyFile(doc: ConfigDocument): Extract<FileLoad, { phase: "ready" }> {
  const shown = shownContent(doc.content, doc.format);
  return shown === undefined
    ? { phase: "ready", doc, reformatted: false }
    : { phase: "ready", doc: { ...doc, content: shown }, reformatted: true };
}

export function configAccount(query: string): string | undefined {
  const raw = query.replace(/^\?/, "");
  for (const part of raw.split("&")) {
    if (!part.startsWith("account=")) continue;
    const value = part.slice("account=".length);
    if (!value) return undefined;
    try {
      return decodeURIComponent(value);
    } catch {
      return value;
    }
  }
  return undefined;
}

export function ConfigPage() {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const hosted = useHosted();
  const account = configAccount(hosted.query || splitHash(location.hash).query);
  const [file, setFile] = useState<FileLoad>({ phase: "loading" });
  const [text, setText] = useState("");
  const [notInUse, setNotInUse] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [leave, setLeave] = useState<{ run: () => void }>();
  const [saves, setSaves] = useState(0);
  const [refreshAsk, setRefreshAsk] = useState<{ run: () => void }>();
  const [refreshes, setRefreshes] = useState(0);
  const [uncovered, setUncovered] = useState(false);
  useEffect(() => setUncovered(false), [p.on]);
  const covered = p.on && !uncovered;
  const doc = file.phase === "ready" ? file.doc : undefined;
  const blocked = file.phase === "ready" ? file.blocked : undefined;
  const dirty = !!doc && doc.content !== text;
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;
  const textRef = useRef(text);
  textRef.current = text;
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );

  const latestRead = useRef(0);
  const loadFile = async (how: "open" | "keepEdits" | "refresh" = "open"): Promise<boolean> => {
    if (how === "open") setFile({ phase: "loading" });
    const request = ++latestRead.current;
    const asked = textRef.current;
    const r = await api.config();
    if (!live.current || request !== latestRead.current) return false;
    if (r.status === 401) {
      unauthorized();
      return false;
    }
    if (r.status === 422 || r.error?.code === "invalid_config") {
      const error = fileError(r.error?.message ?? "");
      // The loaded document anchors both the leave guard and the version checked on save.
      if (file.phase === "ready" && dirtyRef.current)
        setFile({ ...file, blocked: t("draftBroken", { error }) });
      else setFile({ phase: "broken", error });
      return true;
    }
    if (how === "refresh" && doc && textRef.current !== asked) return r.body?.hash === doc.hash;
    if (r.status >= 200 && r.status < 300 && r.body) {
      if (how === "keepEdits" && file.phase === "ready" && dirtyRef.current) {
        // Retrying must never rebase a draft onto a file changed during repair.
        if (file.blocked)
          setFile({ ...file, blocked: r.body.hash === file.doc.hash ? undefined : t("conflict") });
        return true;
      }
      const ready = readyFile(r.body);
      setFile(ready);
      setText(ready.doc.content);
      if (how === "refresh") setRefreshes((n) => n + 1);
      return true;
    }
    if (file.phase === "ready" && file.blocked) setFile({ ...file, blocked: problem(r) || t("fileFailed") });
    else if (how === "open" || !doc) setFile({ phase: "failed", error: problem(r) ?? "" });
    return false;
  };
  const loadStatus = async (): Promise<boolean> => {
    const r = await api.status();
    if (!live.current || !r.body) return false;
    const { desired, active } = r.body;
    setNotInUse(desired.revision !== active.revision && desired.error ? desired.error : undefined);
    return true;
  };
  const loadAll = (how: "open" | "keepEdits" = "open") => Promise.all([loadFile(how), loadStatus()]);
  usePageRefresh({
    disabled: busy,
    asks: (go) => {
      if (!dirtyRef.current) return false;
      setRefreshAsk({ run: go });
      return true;
    },
  });
  useRefreshSource("settingsFile", () => loadFile("refresh"));
  useRefreshSource("status", loadStatus);
  const reread = () => loadAll("keepEdits");

  useEffect(() => {
    void loadAll();
  }, []);

  useEffect(() => {
    const beforeUnload = (e: BeforeUnloadEvent) => {
      if (!dirtyRef.current) return;
      e.preventDefault();
      e.returnValue = "";
    };
    const click = (e: MouseEvent) => {
      if (
        !dirtyRef.current ||
        e.defaultPrevented ||
        e.button !== 0 ||
        e.ctrlKey ||
        e.metaKey ||
        e.shiftKey ||
        e.altKey
      )
        return;
      const anchor = (e.target as Element).closest<HTMLAnchorElement>("a[href]");
      if (!anchor || anchor.target === "_blank") return;
      const url = new URL(anchor.href, location.href);
      if (url.href === location.href) return;
      e.preventDefault();
      e.stopPropagation();
      setLeave({ run: () => location.assign(url.href) });
    };
    window.addEventListener("beforeunload", beforeUnload);
    document.addEventListener("click", click, true);
    const unguard = guardLeave((go) => {
      if (!dirtyRef.current) return false;
      setLeave({ run: go });
      return true;
    });
    return () => {
      window.removeEventListener("beforeunload", beforeUnload);
      document.removeEventListener("click", click, true);
      unguard();
    };
  }, []);

  const recovery = blocked ? (
    <Notice tone="danger">
      {p.text(blocked)} <Button onClick={reread}>{t("tryAgain")}</Button>
    </Notice>
  ) : undefined;
  return (
    <>
      <PageHead title={pageTitle("config")} />
      <SettingsColumn class="config-page">
        {file.phase === "broken" && (
          <Notice tone="danger">
            {t("fileBroken", { error: p.text(file.error) })}{" "}
            <Button onClick={() => loadAll()}>{t("tryAgain")}</Button>
          </Notice>
        )}
        {notInUse && (
          <Notice tone="warn">{t("notInUse", { error: p.text(notInUse.replace(/\.$/, "")) })}</Notice>
        )}
        {file.phase === "loading" ? (
          <PaneCard kind="loading" title={t("loadingFile")} />
        ) : file.phase === "failed" ? (
          <PaneCard
            kind="failed"
            title={t("fileFailed")}
            details={file.error}
            primary={{ label: t("tryAgain"), onClick: () => void loadFile() }}
          />
        ) : covered ? (
          <Notice tone="muted">
            {t("covered")} <Button onClick={() => setUncovered(true)}>{t("uncover")}</Button>
          </Notice>
        ) : file.phase === "ready" && (!blocked || dirty) ? (
          <ConfigSource
            key={refreshes}
            recovery={recovery}
            busy={busy}
            setBusy={setBusy}
            base={file.doc}
            reformatted={file.reformatted}
            account={account}
            text={text}
            setText={setText}
            refused={reread}
            saved={(current) => {
              latestRead.current++;
              const ready = readyFile(current);
              setFile(ready);
              setText(ready.doc.content);
              setSaves((n) => n + 1);
              void loadStatus();
            }}
          />
        ) : null}
        {(!dirty || covered) && recovery}
        {file.phase === "ready" && !covered && !blocked && (
          <ConfigHistory version={saves} blocked={dirty} busy={busy} setBusy={setBusy} restored={reread} />
        )}
        {refreshAsk && (
          <ConfigDialog title={t("refreshQuestion")} close={() => setRefreshAsk(undefined)}>
            <div class="actions">
              <Button
                variant="danger"
                onClick={() => {
                  setRefreshAsk(undefined);
                  refreshAsk.run();
                }}
              >
                {t("refresh")}
              </Button>
              <Button onClick={() => setRefreshAsk(undefined)}>{t("cancel")}</Button>
            </div>
          </ConfigDialog>
        )}
        {leave && (
          <ConfigDialog title={t("leaveQuestion")} close={() => setLeave(undefined)}>
            <div class="actions">
              <Button
                variant="danger"
                onClick={() => {
                  setText(doc?.content ?? "");
                  dirtyRef.current = false;
                  const run = leave.run;
                  setLeave(undefined);
                  run();
                }}
              >
                {t("leave")}
              </Button>
              <Button onClick={() => setLeave(undefined)}>{t("stay")}</Button>
            </div>
          </ConfigDialog>
        )}
      </SettingsColumn>
    </>
  );
}
