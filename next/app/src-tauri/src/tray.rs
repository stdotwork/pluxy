#[cfg(any(target_os = "linux", windows, target_os = "macos"))]
use crate::confirmation;
use crate::conn::{Mode, View};
#[cfg(native_stack)]
use crate::launcher;
#[cfg(feature = "native-test")]
use crate::native_test;
use crate::{long_conn, open_window, quit, App, DISPLAY_NAME, MAIN};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Emitter, EventTarget, Manager, Url, Wry};

#[derive(Default)]
pub(crate) struct Tray {
    status: Mutex<Option<MenuItem<Wry>>>,
    core_actions: Mutex<Vec<MenuItem<Wry>>>,
    quit_item: Mutex<Option<MenuItem<Wry>>>,
    shown: Mutex<Shown>,
    busy: AtomicBool,
    built: AtomicBool,
}

impl Tray {
    pub(crate) fn built(&self) -> bool {
        self.built.load(Ordering::SeqCst)
    }
}

fn status_text(v: &View) -> String {
    if v.keyring_pending {
        return "pluxy: Waiting for the keyring".into();
    }
    match (v.mode, &v.target, &v.core) {
        (Some(Mode::Managed), Some(_), Some(c)) if c.state == "running" => "pluxy: Running".into(),
        (Some(Mode::Managed), _, Some(c)) if c.state == "missing" => "pluxy: Not installed".into(),
        (Some(Mode::Managed), _, Some(c)) if c.state == "paused" => {
            "pluxy: Stopped restarting".into()
        }
        (Some(Mode::Managed), _, Some(c)) if c.state == "recovering" => "pluxy: Restarting".into(),
        (Some(Mode::Managed), _, _) => "pluxy: Stopped".into(),
        (Some(Mode::Local | Mode::Remote), Some(t), _) if v.signed_in => {
            format!("pluxy: Connected to {}", host_of(t))
        }
        _ => "pluxy: Not connected".into(),
    }
}

fn host_of(address: &str) -> String {
    Url::parse(address)
        .ok()
        .and_then(|u| {
            let host = u.host_str()?.to_string();
            Some(match u.port() {
                Some(p) => format!("{host}:{p}"),
                None => host,
            })
        })
        .unwrap_or_else(|| address.to_string())
}

fn quit_text(v: &View) -> &'static str {
    if v.mode == Some(Mode::Managed) && !v.core.as_ref().is_some_and(|c| c.background) {
        "Quit (stops pluxy)"
    } else {
        "Quit"
    }
}

#[derive(Default)]
struct Shown {
    view: Option<View>,
}

impl Shown {
    fn offer(&mut self, v: View) -> bool {
        if self
            .view
            .as_ref()
            .is_some_and(|old| old.version > v.version)
        {
            return false;
        }
        self.view = Some(v);
        true
    }
}

const CORE_ACTIONS: [&str; 3] = ["core-start", "core-stop", "core-restart"];
const CORE_ACTION_TEXT: [&str; 3] = ["Start pluxy", "Stop pluxy", "Restart pluxy"];

fn presentation(v: &View, busy: bool) -> (String, [bool; 3]) {
    let managed = v.mode == Some(Mode::Managed);
    if managed && busy {
        return ("pluxy: Working…".into(), [false; 3]);
    }
    let state = v.core.as_ref().map(|c| c.state);
    let running = state == Some("running");
    let recovering = state == Some("recovering");
    (
        status_text(v),
        [
            managed && !running,
            managed && (running || recovering),
            managed && running,
        ],
    )
}

pub(crate) fn show(app: &AppHandle, v: View) {
    let handle = app.clone();
    let _ = app.run_on_main_thread(move || {
        let st = handle.state::<App>();
        let mut shown = st.tray.shown.lock().unwrap();
        if shown.offer(v) {
            apply(&handle, &shown);
        }
    });
}

fn refresh(app: &AppHandle) {
    let handle = app.clone();
    let _ = app.run_on_main_thread(move || {
        let st = handle.state::<App>();
        let shown = st.tray.shown.lock().unwrap();
        apply(&handle, &shown);
    });
}

fn apply(app: &AppHandle, shown: &Shown) {
    let Some(v) = shown.view.as_ref() else {
        return;
    };
    let st = app.state::<App>();
    let (text, enabled) = presentation(v, st.tray.busy.load(Ordering::SeqCst));
    if let Some(item) = st.tray.status.lock().unwrap().as_ref() {
        let _ = item.set_text(text);
    }
    for item in st.tray.core_actions.lock().unwrap().iter() {
        if let Some(i) = CORE_ACTIONS.iter().position(|a| item.id().as_ref() == *a) {
            let _ = item.set_enabled(enabled[i]);
        }
    }
    let quit = st.tray.quit_item.lock().unwrap();
    if let Some(item) = quit.as_ref() {
        let _ = item.set_text(quit_text(v));
    }
}

fn core_action(app: &AppHandle, action: &str) {
    let Some(index) = CORE_ACTIONS.iter().position(|a| *a == action) else {
        return;
    };
    let st = app.state::<App>();
    if st
        .tray
        .busy
        .compare_exchange(false, true, Ordering::SeqCst, Ordering::SeqCst)
        .is_err()
    {
        refused(action, None, "busy");
        return;
    }
    refresh(app);
    let app = app.clone();
    let action = action.to_string();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(feature = "native-test")]
        native_test::tray_hold(&action);
        let st = app.state::<App>();
        let before = st.conn.grab().view();
        if st.quitting.load(Ordering::SeqCst) {
            refused(&action, before.mode, "quitting");
        } else if !presentation(&before, false).1[index] {
            refused(&action, before.mode, "disabled");
        } else {
            #[cfg(feature = "native-test")]
            native_test::log(
                "tray-action",
                serde_json::json!({"action": action, "mode": before.mode}),
            );
            let _ = long_conn(&app, |c| match index {
                0 => c.resume_core(),
                1 => c.stop_by_user(),
                _ => c.restart_core(),
            });
        }
        let v = st.conn.grab().view();
        st.tray.busy.store(false, Ordering::SeqCst);
        crate::show_status(&app, &v);
        refresh(&app);
        let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-connection", ());
    });
}

fn refused(action: &str, mode: Option<Mode>, reason: &str) {
    #[cfg(feature = "native-test")]
    native_test::log(
        "tray-refused",
        serde_json::json!({"action": action, "mode": mode, "reason": reason}),
    );
    let _ = (action, mode, reason);
}

pub(crate) fn item_acts(id: &str, quitting: bool) -> bool {
    !quitting || !(matches!(id, "open" | "quit" | "launch-settings") || id.starts_with("launch:"))
}

pub(crate) fn usable(app: &AppHandle) -> Result<(), String> {
    if !app.state::<App>().tray.built() {
        return Err("the app has no tray icon".into());
    }
    crate::window::tray_host()
}

pub(crate) fn build(app: &AppHandle) {
    match try_build(app) {
        Ok(()) => app.state::<App>().tray.built.store(true, Ordering::SeqCst),
        Err(e) => eprintln!("pluxy-app: no tray icon: {e}"),
    }
}

fn try_build(app: &AppHandle) -> tauri::Result<()> {
    let status = MenuItem::with_id(app, "status", "pluxy: Not connected", false, None::<&str>)?;
    let open = MenuItem::with_id(
        app,
        "open",
        format!("Open {DISPLAY_NAME}"),
        true,
        None::<&str>,
    )?;
    let quit_item =
        MenuItem::with_id(app, "quit", quit_text(&View::default()), true, None::<&str>)?;
    let access = MenuItem::with_id(
        app,
        "launch-settings",
        "Remembered launches…",
        cfg!(any(target_os = "linux", windows, target_os = "macos")),
        None::<&str>,
    )?;
    let sep = PredefinedMenuItem::separator(app)?;
    #[cfg(native_stack)]
    let launches = launcher::tray_menu(app)?;
    let [start, stop, restart] = [0, 1, 2].map(|i| {
        MenuItem::with_id(
            app,
            CORE_ACTIONS[i],
            CORE_ACTION_TEXT[i],
            false,
            None::<&str>,
        )
    });
    let (start, stop, restart) = (start?, stop?, restart?);
    let menu = Menu::with_items(
        app,
        &[
            &status, &start, &stop, &restart, &sep, &open, &access, &quit_item,
        ],
    )?;
    #[cfg(native_stack)]
    menu.insert(&launches, 6)?;
    let mut tray = TrayIconBuilder::with_id("pluxy")
        .tooltip(DISPLAY_NAME)
        .menu(&menu)
        .on_menu_event(|app, e| menu_event(app, e.id().as_ref()))
        .on_tray_icon_event(|tray, e| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = e
            {
                let app = tray.app_handle();
                if item_acts("open", app.state::<App>().quitting.load(Ordering::SeqCst)) {
                    let _ = open_window(app);
                }
            }
        });
    if let Some(icon) = app.default_window_icon() {
        tray = tray.icon(icon.clone());
    }
    tray.build(app)?;
    let st = app.state::<App>();
    *st.tray.status.lock().unwrap() = Some(status);
    *st.tray.core_actions.lock().unwrap() = vec![start, stop, restart];
    *st.tray.quit_item.lock().unwrap() = Some(quit_item);
    Ok(())
}

pub(crate) fn menu_event(app: &AppHandle, id: &str) {
    if item_acts(id, app.state::<App>().quitting.load(Ordering::SeqCst)) {
        menu(app, id);
    }
}

fn menu(app: &AppHandle, id: &str) {
    match id {
        "open" => {
            let _ = open_window(app);
        }
        "core-start" | "core-stop" | "core-restart" => core_action(app, id),
        "quit" => quit(app),
        #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
        "launch-settings" => {
            let _ = confirmation::settings(app);
        }
        #[cfg(native_stack)]
        id if id.starts_with("launch:") => launcher::tray_start(app, id),
        _ => {}
    }
}

#[cfg(test)]
#[path = "tray_tests.rs"]
mod tests;
