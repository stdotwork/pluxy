import { createContext } from "preact";
import { useContext, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { SettingRow, useSetting } from "../../ui/kit/parts";
import { Button, Notice, Switch } from "../../ui/kit/ui";
import {
  type Background,
  backgroundGet,
  backgroundSet,
  type StartupPreferences,
  type StartupView,
  startupGet,
  startupSet,
} from "./host";

export const STARTUP = {
  signIn: "Open at sign-in",
  signInAbout: "Opens this app when you sign in to the computer.",
  conflict: "Another program owns the sign-in entry, so the app leaves it alone.",
  localBuild: "This local build opens only with its start command, not at sign-in.",
  tray: "Start in the tray",
  trayAbout: "At sign-in, starts in the tray instead of opening this window.",
  trayNeedsSignIn: "Turn on Open at sign-in first.",
  noTray: "This desktop has no tray.",
  withApp: "Start pluxy with the app",
  withAppAbout: "Starts pluxy when the app opens. Takes effect the next time it opens.",
  keepRunning: "Keep pluxy running when the app is closed",
  keepRunningAbout:
    "Runs pluxy as a background service of your user, so your coding tools keep working with the app closed. It starts when the computer starts and comes back if it stops.",
  keepRunningLogs: "Its log: {logs}",
  reading: "Reading…",
  notRead: "The app could not read this setting. {error}",
  tryAgain: "Try again",
};

const preferencesOf = (v: StartupView): StartupPreferences => ({
  autostart_enabled: v.autostart_enabled,
  silent_start_enabled: v.silent_start_enabled,
  start_core_on_launch: v.start_core_on_launch,
});

export function Unread(props: { error?: string; retry: () => void }) {
  return props.error === undefined ? (
    <span class="setting-pending">{STARTUP.reading}</span>
  ) : (
    <Button onClick={props.retry}>{STARTUP.tryAgain}</Button>
  );
}

function KeepRunningRow() {
  const [view, setView] = useState<Background>();
  const [readError, setReadError] = useState<string>();
  const live = useRef(true);
  const load = () => {
    setReadError(undefined);
    backgroundGet().then(
      (v) => live.current && setView(v),
      (e) => live.current && setReadError(String(e)),
    );
  };
  useEffect(() => {
    live.current = true;
    load();
    return () => {
      live.current = false;
    };
  }, []);
  const on = view?.state === "on";
  const saving = useSetting<boolean>(on, async (next) => {
    try {
      const reply = await backgroundSet(next);
      if (live.current) setView(reply);
    } catch (e) {
      load();
      throw e;
    }
    return undefined;
  });
  if (view?.state === "hidden") return null;
  return (
    <SettingRow
      name={STARTUP.keepRunning}
      description={STARTUP.keepRunningAbout}
      note={view?.state === "on" ? STARTUP.keepRunningLogs.replace("{logs}", view.logs) : undefined}
      saving={saving.saving}
      error={readError !== undefined ? STARTUP.notRead.replace("{error}", readError) : saving.error}
      disabled={view?.state === "unavailable" ? view.reason : undefined}
    >
      {view ? (
        <Switch
          label={STARTUP.keepRunning}
          checked={saving.saving ? saving.value : on}
          onChange={(v) => void saving.set(v)}
        />
      ) : (
        <Unread error={readError} retry={load} />
      )}
    </SettingRow>
  );
}

export interface StartupSnapshot {
  view?: StartupView;
  readError?: string;
  saving?: keyof StartupPreferences;
  pending?: StartupView;
  saveError?: string;
  touched?: keyof StartupPreferences;
}

export interface StartupStore {
  snapshot(): StartupSnapshot;
  subscribe(listener: () => void): () => void;
  load(): void;
  save(key: keyof StartupPreferences, value: boolean): void;
}

export function createStartupStore(): StartupStore {
  let state: StartupSnapshot = {};
  let version = 0;
  const listeners = new Set<() => void>();
  const notify = () => {
    for (const fn of listeners) fn();
  };
  return {
    snapshot: () => state,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    load() {
      if (state.saving !== undefined) return;
      const v = ++version;
      state = { ...state, readError: undefined };
      notify();
      startupGet().then(
        (view) => {
          if (v !== version) return;
          state = { ...state, view, readError: undefined };
          notify();
        },
        (e) => {
          if (v !== version) return;
          state = { ...state, readError: String(e) };
          notify();
        },
      );
    },
    save(key, value) {
      const base = state.pending ?? state.view;
      if (!base) return;
      const next: StartupView = { ...base, [key]: value };
      if (key === "autostart_enabled" && !value) next.silent_start_enabled = false;
      const v = ++version;
      state = { ...state, saving: key, pending: next, touched: key, saveError: undefined };
      notify();
      startupSet(preferencesOf(next)).then(
        (reply) => {
          state =
            v === version
              ? { ...state, view: reply, saving: undefined, pending: undefined, saveError: undefined }
              : { ...state, view: reply };
          notify();
        },
        (e) => {
          if (v !== version) return;
          state = { ...state, saving: undefined, pending: undefined, saveError: String(e) };
          notify();
        },
      );
    },
  };
}

export const StartupStoreContext = createContext<StartupStore | undefined>(undefined);

function useStartup() {
  const shared = useContext(StartupStoreContext);
  const local = useMemo(() => createStartupStore(), []);
  const store = shared ?? local;
  const [snap, setSnap] = useState(() => store.snapshot());
  useEffect(() => {
    const update = () => setSnap(store.snapshot());
    const off = store.subscribe(update);
    update();
    store.load();
    return off;
  }, [store]);
  return {
    snap,
    load: () => store.load(),
    save: (key: keyof StartupPreferences, value: boolean) => store.save(key, value),
  };
}

function startupRow(
  s: ReturnType<typeof useStartup>,
  key: keyof StartupPreferences,
  name: string,
  description: string,
  disabled?: string,
) {
  const { snap } = s;
  const shown = snap.saving !== undefined ? snap.pending : snap.view;
  return (
    <SettingRow
      name={name}
      description={description}
      saving={snap.saving === key}
      error={
        snap.readError !== undefined
          ? STARTUP.notRead.replace("{error}", snap.readError)
          : snap.touched === key
            ? snap.saveError
            : undefined
      }
      disabled={disabled}
    >
      {shown ? (
        <Switch label={name} checked={shown[key]} onChange={(v) => s.save(key, v)} />
      ) : (
        <Unread error={snap.readError} retry={s.load} />
      )}
    </SettingRow>
  );
}

export function AppStartRows(props: { managed: boolean; tray?: boolean }) {
  const s = useStartup();
  const shown = s.snap.saving !== undefined ? s.snap.pending : s.snap.view;
  const trayReason =
    props.tray === false
      ? STARTUP.noTray
      : shown?.autostart_enabled === false
        ? STARTUP.trayNeedsSignIn
        : undefined;
  const signIn = shown?.sign_in !== false;
  return (
    <>
      {signIn ? (
        startupRow(s, "autostart_enabled", STARTUP.signIn, STARTUP.signInAbout)
      ) : (
        <SettingRow name={STARTUP.signIn} description={STARTUP.localBuild}>
          {null}
        </SettingRow>
      )}
      {shown?.registration_conflict && <Notice tone="warn">{STARTUP.conflict}</Notice>}
      {props.managed &&
        signIn &&
        startupRow(s, "silent_start_enabled", STARTUP.tray, STARTUP.trayAbout, trayReason)}
    </>
  );
}

export function CoreStartRows() {
  const s = useStartup();
  return (
    <>
      {startupRow(s, "start_core_on_launch", STARTUP.withApp, STARTUP.withAppAbout)}
      <KeepRunningRow />
    </>
  );
}
