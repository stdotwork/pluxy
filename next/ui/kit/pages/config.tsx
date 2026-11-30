import { useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { ConfigDocument } from "../api/config";
import type { CoreSettings } from "../api/settings";
import { type Hosted, useHosted } from "../hosted";
import { StaleNotice, StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { guardLeave, type PageDef } from "../shell";
import { Tabs } from "../tabs";
import { Button, Notice, PageHead, useKit } from "../ui";
import { ConfigDialog } from "./configDialog";
import { useReplaceKey } from "./configKeys";
import { type ChangeSetting, ConfigSettings } from "./configSettings";
import { ConfigSource } from "./configSource";
import {
  type ConfigAddress,
  type ConfigSection,
  type ConfigTab,
  configAddress,
  configTabIds,
  parseConfigAddress,
} from "./configSource.helpers";
import { fileError, configText as t } from "./configStrings";
import { nest, settingAt } from "./routing.rules";
import { SettingsColumn, SettingsSearchScope } from "./settingGroup";

function PaneCard(props: Parameters<typeof StatePane>[0]) {
  return (
    <div class="setting-group-card" data-part="setting-card">
      <StatePane {...props} />
    </div>
  );
}

type SettingsLoad =
  | { phase: "loading" }
  | { phase: "ready"; data: CoreSettings; at: number }
  | { phase: "failed"; error: string; data?: CoreSettings; at?: number };

type FileLoad =
  | { phase: "loading" }
  | { phase: "ready"; doc: ConfigDocument }
  | { phase: "broken"; error: string }
  | { phase: "failed"; error: string };

function withSetting(settings: CoreSettings, key: string, value: unknown): CoreSettings {
  const [first, ...rest] = key.split(".");
  const at = settings as unknown as Record<string, unknown>;
  const inner = rest.length
    ? withSetting((at[first as string] ?? {}) as CoreSettings, rest.join("."), value)
    : value;
  return { ...at, [first as string]: inner } as unknown as CoreSettings;
}

export function hostedAddress(hosted: Hosted): ConfigAddress | undefined {
  if (hosted.focus === undefined) return undefined;
  const account = new URLSearchParams(hosted.query.replace(/^\?/, "")).get("account") ?? undefined;
  if (hosted.focus === "source") return { tab: "source", ...(account ? { account } : {}) };
  const section = hosted.focus === "logging" || hosted.focus === "keys" ? hosted.focus : "network";
  return { tab: "settings", section };
}

export function ConfigPage() {
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const hosted = useHosted();
  const [opened] = useState(() => hostedAddress(hosted) ?? parseConfigAddress(location.hash));
  const [tab, setTab] = useState<ConfigTab>(opened?.tab ?? "settings");
  const [account, setAccount] = useState(opened?.account);
  const [scrollTo, setScrollTo] = useState<{ section?: ConfigSection; n: number }>({
    section: opened?.section,
    n: 0,
  });
  const [settings, setSettings] = useState<SettingsLoad>({ phase: "loading" });
  const [file, setFile] = useState<FileLoad>({ phase: "loading" });
  const [text, setText] = useState("");
  const [notInUse, setNotInUse] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [leave, setLeave] = useState<{ run: () => void }>();
  const doc = file.phase === "ready" ? file.doc : undefined;
  const dirty = !!doc && doc.content !== text;
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );

  const sent = useRef({ requests: 0, lastSave: 0 });
  const loadSettings = async () => {
    setSettings((s) => (s.phase === "failed" && !s.data ? { phase: "loading" } : s));
    const n = ++sent.current.requests;
    const r = await api.coreSettings();
    if (!live.current) return;
    if (r.status === 401) return unauthorized();
    if (sent.current.lastSave > n) return;
    const why = problem(r);
    if (why === undefined && r.body) return setSettings({ phase: "ready", data: r.body, at: Date.now() });
    setSettings((s) => ({
      phase: "failed",
      error: why ?? "",
      data: s.phase === "loading" ? undefined : s.data,
      at: s.phase === "loading" ? undefined : s.at,
    }));
  };
  const loadFile = async (keepEdits = false) => {
    if (!keepEdits) setFile({ phase: "loading" });
    const r = await api.config();
    if (!live.current) return;
    if (r.status === 401) return unauthorized();
    if (r.status === 422 || r.error?.code === "invalid_config") {
      setFile({ phase: "broken", error: fileError(r.error?.message ?? "") });
    } else if (keepEdits && dirtyRef.current) {
      return;
    } else if (r.status >= 200 && r.status < 300 && r.body) {
      setFile({ phase: "ready", doc: r.body });
      setText(r.body.content);
    } else {
      setFile({ phase: "failed", error: problem(r) ?? "" });
    }
  };
  const loadStatus = async () => {
    const r = await api.status();
    if (!live.current || !r.body) return;
    const { desired, active } = r.body;
    setNotInUse(desired.revision !== active.revision && desired.error ? desired.error : undefined);
  };
  const loadAll = () => Promise.all([loadSettings(), loadFile(), loadStatus()]);
  const refused = () => {
    void loadFile(true);
    void loadStatus();
  };
  const change: ChangeSetting = async (key, value) => {
    sent.current.lastSave = ++sent.current.requests;
    const reply = await api.changeCoreSettings(nest(key, value));
    if (!live.current) return reply;
    if (reply.status >= 200 && reply.status < 300 && reply.body) {
      const held = settingAt(reply.body, key);
      const waiting = reply.body.listen_after_restart;
      setSettings((s) =>
        s.phase === "loading" || !s.data
          ? s
          : {
              phase: "ready",
              data: {
                ...withSetting(s.data, key, held),
                ...(key === "listen" ? { listen_after_restart: waiting } : {}),
              },
              at: Date.now(),
            },
      );
      void loadFile(true);
      void loadStatus();
    } else if (reply.status === 422) refused();
    return reply;
  };
  useEffect(() => {
    void loadAll();
  }, []);

  const settingsShown = settings.phase !== "loading" && (settings.phase === "ready" || !!settings.data);
  useEffect(() => {
    if (tab !== "settings" || !scrollTo.section || !settingsShown) return;
    document.getElementById?.(scrollTo.section)?.scrollIntoView?.({ block: "start" });
  }, [scrollTo, tab, settingsShown]);

  const keys = useReplaceKey({ replaced: () => void loadFile(true), refused });
  const left = useRef(keys.left);
  left.current = keys.left;
  useEffect(() => () => left.current(), []);

  const switchRef = useRef<(tab: ConfigTab, account?: string, section?: ConfigSection) => boolean>(
    () => false,
  );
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
      const to = parseConfigAddress(location.hash);
      if (to) return !switchRef.current(to.tab, to.account, to.section);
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

  const switchTab = (next: ConfigTab, nextAccount?: string, section?: ConfigSection): boolean => {
    if (busy) return false;
    const change = () => {
      if (next !== "settings") keys.left();
      setTab(next);
      setAccount(nextAccount);
      setScrollTo((s) => ({ section, n: s.n + 1 }));
      history.replaceState(null, "", configAddress(next, nextAccount));
    };
    if (next !== tab && dirty) {
      setLeave({
        run: () => {
          setText(doc?.content ?? "");
          change();
        },
      });
      return false;
    }
    change();
    return true;
  };
  switchRef.current = switchTab;

  const tryAgain = () => void loadAll();
  const disabled = file.phase === "broken" ? t("fixFileFirst") : undefined;
  return (
    <>
      <PageHead title={t("title")} />
      <SettingsColumn class="config-page">
        {file.phase === "broken" && (
          <Notice tone="danger">
            {t("fileBroken", { error: p.text(file.error) })}{" "}
            <Button onClick={tryAgain}>{t("tryAgain")}</Button>
          </Notice>
        )}
        {notInUse && (
          <Notice tone="warn">{t("notInUse", { error: p.text(notInUse.replace(/\.$/, "")) })}</Notice>
        )}
        <Tabs
          label={t("title")}
          tabs={configTabIds.map((id) => ({ id, label: t(id) }))}
          active={tab}
          onChange={(next) => {
            if (next !== tab) switchTab(next as ConfigTab);
          }}
        >
          {tab === "settings" ? (
            settings.phase === "loading" ? (
              <PaneCard kind="loading" title={t("loadingSettings")} />
            ) : !settings.data ? (
              <PaneCard
                kind="failed"
                title={t("settingsFailed")}
                details={settings.phase === "failed" ? settings.error : undefined}
                primary={{ label: t("tryAgain"), onClick: tryAgain }}
              />
            ) : (
              <>
                {settings.phase === "failed" && (
                  <StaleNotice at={settings.at} error={settings.error} onRetry={tryAgain} />
                )}
                <SettingsSearchScope>
                  <ConfigSettings
                    settings={settings.data}
                    format={doc?.format}
                    disabled={disabled}
                    keys={keys}
                    change={change}
                  />
                </SettingsSearchScope>
              </>
            )
          ) : file.phase === "loading" ? (
            <PaneCard kind="loading" title={t("loadingFile")} />
          ) : file.phase === "failed" ? (
            <PaneCard
              kind="failed"
              title={t("fileFailed")}
              details={file.error}
              primary={{ label: t("tryAgain"), onClick: () => void loadFile() }}
            />
          ) : file.phase === "ready" ? (
            <ConfigSource
              busy={busy}
              setBusy={setBusy}
              base={file.doc}
              account={account}
              text={text}
              setText={setText}
              reload={() => {
                void loadFile();
                void loadStatus();
              }}
              refused={refused}
              saved={(current) => {
                setFile({ phase: "ready", doc: current });
                setText(current.content);
                void loadSettings();
                void loadStatus();
              }}
            />
          ) : null}
        </Tabs>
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
export const configPage = (): PageDef => ({
  id: "config",
  dest: "settings",
  kind: "topic",
  title: t("title"),
  tip: t("tip"),
  render: () => <ConfigPage />,
});
