import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { SettingRow, useSetting } from "../../ui/kit/parts";
import { Card, Choices, Notice, Switch } from "../../ui/kit/ui";
import { quitStops } from "./connectionCopy";
import {
  type CloseBehavior,
  type ClosePromptKind,
  type Connection,
  connectionGet,
  notificationsSet,
  type WindowPreferences,
  windowClose,
  windowGet,
  windowSet,
} from "./host";
import { AppStartRows, Unread } from "./startup";

export const CLOSING = {
  setting: "When you close the window",
  keep: "Keep in the tray",
  quit: "Quit",
  quitStops: "Quit (stops pluxy)",
  ask: "Ask",
  cancel: "Cancel",
  aboutManaged: "Keep in the tray keeps your coding tools working. Quit stops pluxy.",
  aboutOther: "pluxy keeps running either way; this only decides whether the app stays in the tray.",
  noTray: "This desktop has no tray, so closing the window quits the app.",
  noTrayManaged: " It asks first, because that stops pluxy.",
  notRead: "The app could not read this setting. {error}",
  askTitle: "Keep pluxy in the tray?",
  askAboutOther: "pluxy keeps running either way.",
  remember: "Remember this choice",
  stopTitle: "Close and stop pluxy?",
  stopAbout:
    "This desktop has no tray, so closing the window stops pluxy, and your coding tools stop getting answers.",
  dontAsk: "Don't ask again",
  keepOpen: "Keep open",
  closeAndStop: "Close and stop pluxy",
};

export const NOTIFICATIONS = {
  setting: "Notifications",
  about:
    "When a limit is nearly used up, an account is signed out, a computer asks to link, or a provider stops answering.",
};

const choicesFor = (quitStops: boolean) => [
  { value: "minimize-to-tray" as const, label: CLOSING.keep },
  { value: "exit" as const, label: quitStops ? CLOSING.quitStops : CLOSING.quit },
  { value: "ask" as const, label: CLOSING.ask },
];

export function useWindowPrefs() {
  const [prefs, setPrefs] = useState<WindowPreferences>();
  const [error, setError] = useState<string>();
  const live = useRef(true);
  const load = () => {
    setError(undefined);
    windowGet().then(
      (p) => live.current && setPrefs(p),
      (e) => live.current && setError(String(e)),
    );
  };
  useEffect(() => {
    live.current = true;
    load();
    return () => {
      live.current = false;
    };
  }, []);
  return { prefs, setPrefs, error, load };
}

export function CloseRow(props: { quitStops: boolean; window: ReturnType<typeof useWindowPrefs> }) {
  const { prefs, setPrefs, error, load } = props.window;
  const setting = useSetting<CloseBehavior | undefined>(prefs?.close_behavior, async (choice) => {
    if (!choice) return undefined;
    const reply = await windowSet(choice);
    setPrefs(reply);
    return undefined;
  });
  const reason =
    prefs && !prefs.tray
      ? CLOSING.noTray + (props.quitStops && prefs.ask_without_tray ? CLOSING.noTrayManaged : "")
      : undefined;
  const row = (
    <SettingRow
      name={CLOSING.setting}
      description={props.quitStops ? CLOSING.aboutManaged : CLOSING.aboutOther}
      saving={setting.saving}
      error={error !== undefined ? CLOSING.notRead.replace("{error}", error) : setting.error}
      disabled={reason}
    >
      {prefs ? (
        <Choices
          label={CLOSING.setting}
          value={setting.saving ? setting.value : prefs.close_behavior}
          choices={choicesFor(props.quitStops)}
          onChange={(v) => void setting.set(v)}
        />
      ) : (
        <Unread error={error} retry={load} />
      )}
    </SettingRow>
  );
  return prefs ? <div data-part="window-preferences">{row}</div> : row;
}

export function NotificationsRow(props: { window: ReturnType<typeof useWindowPrefs> }) {
  const { prefs, setPrefs } = props.window;
  const setting = useSetting(prefs?.notifications, async (on) => {
    if (on === undefined) return undefined;
    setPrefs(await notificationsSet(on));
    return undefined;
  });
  if (prefs?.notifications === undefined) return null;
  return (
    <SettingRow
      name={NOTIFICATIONS.setting}
      description={NOTIFICATIONS.about}
      saving={setting.saving}
      error={setting.error}
    >
      <Switch
        label={NOTIFICATIONS.setting}
        checked={setting.saving ? setting.value === true : prefs.notifications}
        onChange={(on) => void setting.set(on)}
      />
    </SettingRow>
  );
}

export function AppRows(props: { connection: Connection }) {
  const window = useWindowPrefs();
  return (
    <>
      <AppStartRows managed={props.connection.mode === "managed"} tray={window.prefs?.tray} />
      <CloseRow quitStops={quitStops(props.connection)} window={window} />
      <NotificationsRow window={window} />
    </>
  );
}

declare global {
  interface Window {
    __pluxyClosePrompt?: (kind?: "no-tray") => boolean;
  }
}

export function ClosePrompt() {
  const dialog = useRef<HTMLDialogElement>(null);
  const [open, setOpen] = useState(false);
  const [kind, setKind] = useState<ClosePromptKind>("ask");
  const [remember, setRemember] = useState(false);
  const [busy, setBusy] = useState<CloseBehavior>();
  const [error, setError] = useState<string>();
  const [stops, setStops] = useState<boolean>();
  const readMode = () =>
    connectionGet().then(
      (c: Connection | null) => setStops(c ? quitStops(c) : false),
      () => {},
    );
  useEffect(() => {
    void readMode();
  }, []);
  useLayoutEffect(() => {
    window.__pluxyClosePrompt = (asked) => {
      setKind(asked === "no-tray" ? "no-tray" : "ask");
      setOpen(true);
      void readMode();
      return true;
    };
    return () => {
      delete window.__pluxyClosePrompt;
    };
  }, []);
  useEffect(() => {
    const d = dialog.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    if (!open && d.open) d.close();
  }, [open]);
  function dismiss() {
    setOpen(false);
    setRemember(false);
    setError(undefined);
  }
  async function choose(action: Exclude<CloseBehavior, "ask">) {
    setBusy(action);
    setError(undefined);
    try {
      await windowClose(action, remember, kind);
      dismiss();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(undefined);
    }
  }
  const choice = (action: Exclude<CloseBehavior, "ask">, variant: string, label: string) => (
    <button
      type="button"
      class="btn"
      data-part="button"
      data-variant={variant}
      data-choice={action}
      disabled={busy !== undefined}
      onClick={() => void choose(action)}
    >
      {label}
    </button>
  );
  const cancel = (label: string) => (
    <button
      type="button"
      class="btn"
      data-part="button"
      data-variant={kind === "no-tray" ? "primary" : "quiet"}
      data-choice="cancel"
      disabled={busy !== undefined}
      onClick={dismiss}
    >
      {label}
    </button>
  );
  const title = kind === "no-tray" ? CLOSING.stopTitle : CLOSING.askTitle;
  return (
    <dialog
      ref={dialog}
      data-part="close-prompt"
      data-kind={kind}
      aria-label={title}
      onCancel={(e) => {
        e.preventDefault();
        if (busy === undefined) dismiss();
      }}
    >
      {kind === "no-tray" ? (
        <Card title={title}>
          <p>{CLOSING.stopAbout}</p>
          {error && <Notice tone="danger">{error}</Notice>}
          <Switch label={CLOSING.dontAsk} checked={remember} onChange={setRemember} />
          <p class="actions">
            {cancel(CLOSING.keepOpen)} {choice("exit", "danger", CLOSING.closeAndStop)}
          </p>
        </Card>
      ) : (
        <Card title={title}>
          {stops !== undefined && <p>{stops ? CLOSING.aboutManaged : CLOSING.askAboutOther}</p>}
          {error && <Notice tone="danger">{error}</Notice>}
          <Switch label={CLOSING.remember} checked={remember} onChange={setRemember} />
          <p class="actions">
            {choice("minimize-to-tray", "primary", CLOSING.keep)}{" "}
            {choice("exit", "danger", stops ? CLOSING.quitStops : CLOSING.quit)} {cancel(CLOSING.cancel)}
          </p>
        </Card>
      )}
    </dialog>
  );
}
