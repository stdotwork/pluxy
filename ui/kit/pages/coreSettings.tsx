import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { problem } from "../api";
import type { ConfigDocument } from "../api/config";
import type { CoreSettings } from "../api/settings";
import { Button } from "../base";
import type { Reply } from "../host";
import { StaleNotice, StatePane } from "../parts";
import { usePrivacy } from "../privacy";
import { useRefreshSource } from "../refresh";
import { Notice, useKit, useLoad } from "../ui";
import { fileError, configText as t } from "./configStrings";
import { settingAt } from "./routing.rules";
import { SettingsColumn, SettingsSearchScope } from "./settingGroup";
import { SettingsSchemaContext } from "./settingsSchema";
import { changeSettingGuarded, settingsAfterSave, withSetting } from "./settingsWrite.rules";

export type ChangeSetting = (key: string, value: unknown) => Promise<Reply<CoreSettings>>;

export type SettingsLoad =
  | { phase: "loading" }
  | { phase: "ready"; data: CoreSettings; at: number }
  | { phase: "failed"; error: string; data?: CoreSettings; at?: number };

export interface CoreSettingsState {
  settings: SettingsLoad;
  format?: ConfigDocument["format"];
  fileBroken?: string;
  disabled?: string;
  notInUse?: string;
  change: ChangeSetting;
  applied: (body: CoreSettings, key: keyof CoreSettings) => void;
  reload: () => void;
  refreshFile: () => void;
  refused: () => void;
}

function PaneCard(props: Parameters<typeof StatePane>[0]) {
  return (
    <div class="setting-group-card" data-part="setting-card">
      <StatePane {...props} />
    </div>
  );
}

export function useCoreSettings(options: { after?: () => Promise<void> } = {}): CoreSettingsState {
  const { api, unauthorized } = useKit();
  const [settings, setSettings] = useState<SettingsLoad>({ phase: "loading" });
  const [format, setFormat] = useState<ConfigDocument["format"]>();
  const [fileBroken, setFileBroken] = useState<string>();
  const [notInUse, setNotInUse] = useState<string>();
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  const shown = useRef<CoreSettings | undefined>(undefined);
  shown.current = settings.phase === "loading" ? undefined : settings.data;

  const sent = useRef({ requests: 0, lastSave: 0, latestLoad: 0, settled: 0 });
  const saving = useRef(new Set<Promise<unknown>>());
  const after = options.after;
  const loadSettings = async (): Promise<boolean> => {
    setSettings((s) => (s.phase === "failed" && !s.data ? { phase: "loading" } : s));
    if (after) {
      await after();
      if (!live.current) return false;
    }
    const n = ++sent.current.requests;
    sent.current.latestLoad = n;
    const r = await api.coreSettings();
    if (!live.current) return false;
    if (r.status === 401) {
      unauthorized();
      return false;
    }
    if (n < sent.current.settled) return true;
    sent.current.settled = n;
    if (sent.current.lastSave > n) {
      if (sent.current.latestLoad !== n) return true;
      await Promise.allSettled([...saving.current]);
      if (!live.current) return false;
      return loadSettings();
    }
    const why = problem(r);
    if (why === undefined && r.body) {
      setSettings({ phase: "ready", data: r.body, at: Date.now() });
      return true;
    }
    setSettings((s) => ({
      phase: "failed",
      error: why ?? "",
      data: s.phase === "loading" ? undefined : s.data,
      at: s.phase === "loading" ? undefined : s.at,
    }));
    return false;
  };

  const loadFile = async (): Promise<boolean> => {
    const r = await api.config();
    if (!live.current) return false;
    if (r.status === 401) {
      unauthorized();
      return false;
    }
    if (r.status === 422 || r.error?.code === "invalid_config") {
      setFormat(undefined);
      setFileBroken(fileError(r.error?.message ?? ""));
    } else if (r.status >= 200 && r.status < 300 && r.body) {
      setFormat(r.body.format);
      setFileBroken(undefined);
    } else return false;
    return true;
  };

  const loadStatus = async (): Promise<boolean> => {
    const r = await api.status();
    if (!live.current) return false;
    if (r.status === 401) {
      unauthorized();
      return false;
    }
    if (!r.body?.desired || !r.body?.active) return problem(r) === undefined;
    const { desired, active } = r.body;
    setNotInUse(desired.revision !== active.revision && desired.error ? desired.error : undefined);
    return true;
  };

  const readAll = async () => {
    await Promise.all([
      loadSettings().then(settingsRead),
      loadFile().then(fileRead),
      loadStatus().then(statusRead),
    ]);
  };
  const settingsRead = useRefreshSource("settings", loadSettings);
  const fileRead = useRefreshSource("settingsFile", loadFile);
  const statusRead = useRefreshSource("status", loadStatus);

  const reload = () => void readAll();

  const refreshFile = () => {
    void loadFile();
  };

  const refused = () => {
    void loadFile();
    void loadStatus();
  };

  const applied = (body: CoreSettings, key: keyof CoreSettings) => {
    if (!live.current) return;
    sent.current.lastSave = ++sent.current.requests;
    setSettings((s) =>
      s.phase === "loading" || !s.data
        ? { phase: "ready", data: body, at: Date.now() }
        : { phase: "ready", data: { ...s.data, [key]: body[key], hash: body.hash }, at: Date.now() },
    );
    void loadFile();
    void loadStatus();
  };

  const change: ChangeSetting = async (key, value) => {
    sent.current.lastSave = ++sent.current.requests;
    const sending = changeSettingGuarded(api, shown.current, key, value, {
      changedElsewhere: t("changedElsewhere"),
    });
    saving.current.add(sending);
    const { reply, fresh } = await sending.finally(() => saving.current.delete(sending));
    if (!live.current) return reply;
    if (reply.status >= 200 && reply.status < 300 && reply.body) {
      if (shown.current) shown.current = settingsAfterSave(shown.current, key, reply.body, fresh);
      const held = settingAt(reply.body, key);
      const waiting = reply.body.listen_after_restart;
      const tlsWaiting = reply.body.tls_after_restart;
      const canRestart = reply.body.can_restart;
      const staleClients = reply.body.stale_clients;
      const hash = reply.body.hash;
      setSettings((s) =>
        s.phase === "loading" || !s.data
          ? s
          : {
              phase: "ready",
              data: {
                ...withSetting(fresh ?? s.data, key, held),
                hash,
                ...(canRestart !== undefined ? { can_restart: canRestart } : {}),
                ...(key === "listen" ? { listen_after_restart: waiting, stale_clients: staleClients } : {}),
                ...(key === "tls" || key.startsWith("tls.") ? { tls_after_restart: tlsWaiting } : {}),
              },
              at: Date.now(),
            },
      );
      void loadFile();
      void loadStatus();
    } else if (fresh) {
      shown.current = fresh;
      setSettings({ phase: "ready", data: fresh, at: Date.now() });
      void loadFile();
    } else if (reply.status === 422) refused();
    return reply;
  };

  useEffect(() => {
    reload();
  }, []);

  const disabled = fileBroken !== undefined ? t("fixFileFirst") : undefined;
  return {
    settings,
    format,
    fileBroken,
    disabled,
    notInUse,
    change,
    applied,
    reload,
    refreshFile,
    refused,
  };
}

export function CoreSettingsFrame(props: {
  state: CoreSettingsState;
  search?: boolean;
  class?: string;
  loadingTitle?: string;
  failedTitle?: string;
  children: (settings: CoreSettings) => ComponentChildren;
}) {
  const p = usePrivacy();
  const { api } = useKit();
  const schema = useLoad("settings", api.settingsSchema);
  const { settings, fileBroken, notInUse, reload } = props.state;
  return (
    <SettingsSchemaContext.Provider value={schema.data?.settings}>
      <SettingsColumn class={props.class}>
        {fileBroken !== undefined && (
          <Notice tone="danger">
            {t("fileBroken", { error: p.text(fileBroken) })}{" "}
            <Button size="small" onClick={reload}>
              {t("tryAgain")}
            </Button>
          </Notice>
        )}
        {notInUse && (
          <Notice tone="warn">{t("notInUse", { error: p.text(notInUse.replace(/\.$/, "")) })}</Notice>
        )}
        {settings.phase === "loading" ? (
          <PaneCard kind="loading" title={props.loadingTitle ?? t("loadingSettings")} />
        ) : !settings.data ? (
          <PaneCard
            kind="failed"
            title={props.failedTitle ?? t("settingsFailed")}
            details={settings.phase === "failed" ? settings.error : undefined}
            primary={{ label: t("tryAgain"), onClick: reload }}
          />
        ) : (
          <>
            {settings.phase === "failed" && (
              <StaleNotice
                of={[{ what: "settings" }]}
                at={settings.at}
                error={settings.error}
                onRetry={reload}
              />
            )}
            {props.search ? (
              <SettingsSearchScope>{props.children(settings.data)}</SettingsSearchScope>
            ) : (
              props.children(settings.data)
            )}
          </>
        )}
      </SettingsColumn>
    </SettingsSchemaContext.Provider>
  );
}
