import { createContext } from "preact";
import { useContext, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { SettingRow } from "../../ui/kit/parts";
import { Button, Notice, Switch } from "../../ui/kit/ui";
import {
  type Background,
  backgroundGet,
  backgroundRemoveTaken,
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
  keepRunningTaken:
    "Another pluxy already runs in the background on this computer, with the config {config}. Only one can, so it has to go before this one can.",
  keepRunningTakenAsked:
    "The setup asked to keep pluxy running in the background, but another pluxy already runs there, with the config {config}. Only one can: remove it, and this pluxy takes its place.",
  keepRunningUnknown:
    "The app could not identify the other service's config. It will leave the service alone.",
  keepRunningRemoveTaken: "Remove it",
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

export interface KeepRunningSnapshot {
  view?: Background;
  readError?: string;
  saving?: boolean;
  saveError?: string;
  touchedAt: number;
  endedAt: number;
}

export interface KeepRunningStore {
  snapshot(): KeepRunningSnapshot;
  subscribe(listener: () => void): () => void;
  load(): void;
  save(on: boolean): void;
  removeTaken(config: string): void;
  now(): number;
}

const RETURN_WITHIN_MS = 10_000;

export function createKeepRunningStore(clock: () => number = Date.now): KeepRunningStore {
  let state: KeepRunningSnapshot = { touchedAt: 0, endedAt: 0 };
  let version = 0;
  let waiting: boolean | undefined;
  const listeners = new Set<() => void>();
  const set = (next: Partial<KeepRunningSnapshot>) => {
    state = { ...state, ...next };
    for (const fn of listeners) fn();
  };
  const load = () => {
    if (state.saving !== undefined) return;
    const v = ++version;
    set({ readError: undefined });
    backgroundGet().then(
      (view) => v === version && set({ view, readError: undefined }),
      (e) => v === version && set({ readError: String(e) }),
    );
  };
  const send = async () => {
    for (let next = waiting; next !== undefined; next = waiting) {
      waiting = undefined;
      try {
        const view = await backgroundSet(next);
        if (waiting === undefined) set({ view, saving: undefined, touchedAt: clock(), endedAt: clock() });
      } catch (e) {
        if (waiting !== undefined) continue;
        set({
          saving: undefined,
          saveError: e instanceof Error ? e.message : String(e),
          touchedAt: clock(),
          endedAt: clock(),
        });
        load();
      }
    }
  };
  return {
    snapshot: () => state,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    load,
    save(on) {
      const idle = waiting === undefined && state.saving === undefined;
      waiting = on;
      ++version;
      set({ saving: on, saveError: undefined, touchedAt: clock() });
      if (idle) void send();
    },
    removeTaken(config) {
      if (state.saving !== undefined) return;
      ++version;
      set({ saving: false, saveError: undefined, touchedAt: clock() });
      backgroundRemoveTaken(config).then(
        (view) => set({ view, saving: undefined, touchedAt: clock(), endedAt: clock() }),
        (e) => {
          set({
            saving: undefined,
            saveError: e instanceof Error ? e.message : String(e),
            touchedAt: clock(),
            endedAt: clock(),
          });
          load();
        },
      );
    },
    now: clock,
  };
}

export const KeepRunningStoreContext = createContext<KeepRunningStore | undefined>(undefined);

export function KeepRunningRow() {
  const shared = useContext(KeepRunningStoreContext);
  const local = useMemo(() => createKeepRunningStore(), []);
  const store = shared ?? local;
  const [snap, setSnap] = useState(() => store.snapshot());
  const [since] = useState(() => {
    const s = store.snapshot();
    const returning = s.saving !== undefined || store.now() - s.touchedAt < RETURN_WITHIN_MS;
    return returning ? 0 : store.now();
  });
  const control = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const update = () => setSnap(store.snapshot());
    const off = store.subscribe(update);
    update();
    store.load();
    return off;
  }, [store]);
  const { view, readError } = snap;
  const loaded = view !== undefined;
  useEffect(() => {
    if (since !== 0 || !loaded) return;
    const at = control.current;
    const row = at?.closest?.('[data-part="setting-row"]') ?? at;
    row?.scrollIntoView?.({ block: "nearest" });
  }, [since, loaded]);
  if (view?.state === "hidden") return null;
  const on = view?.state === "on";
  const other = view?.state === "taken" && view.config?.trim() ? view.config : undefined;
  return (
    <SettingRow
      name={STARTUP.keepRunning}
      description={STARTUP.keepRunningAbout}
      note={
        view?.state === "taken"
          ? other
            ? (view.asked ? STARTUP.keepRunningTakenAsked : STARTUP.keepRunningTaken).replace(
                "{config}",
                () => other,
              )
            : STARTUP.keepRunningUnknown
          : on
            ? STARTUP.keepRunningLogs.replace("{logs}", view.logs)
            : undefined
      }
      saving={snap.saving !== undefined}
      error={
        readError !== undefined
          ? STARTUP.notRead.replace("{error}", readError)
          : snap.endedAt >= since
            ? snap.saveError
            : undefined
      }
      disabled={view?.state === "unavailable" ? view.reason : undefined}
    >
      <span ref={control}>
        {view?.state === "taken" ? (
          other ? (
            <Button disabled={snap.saving !== undefined} onClick={() => store.removeTaken(other)}>
              {STARTUP.keepRunningRemoveTaken}
            </Button>
          ) : (
            <Button onClick={store.load}>{STARTUP.tryAgain}</Button>
          )
        ) : view ? (
          <Switch label={STARTUP.keepRunning} checked={snap.saving ?? on} onChange={(v) => store.save(v)} />
        ) : (
          <Unread error={readError} retry={store.load} />
        )}
      </span>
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

export function AppStartRows(props: { tray?: boolean }) {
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
        <SettingRow name={STARTUP.signIn} note={STARTUP.localBuild}>
          {null}
        </SettingRow>
      )}
      {shown?.registration_conflict && <Notice tone="warn">{STARTUP.conflict}</Notice>}
      {signIn && startupRow(s, "silent_start_enabled", STARTUP.tray, STARTUP.trayAbout, trayReason)}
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
