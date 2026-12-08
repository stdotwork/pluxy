include!(concat!(env!("OUT_DIR"), "/build_receipt.rs"));
#[cfg(any(
    feature = "native-test",
    feature = "artifact-test-trust",
    feature = "local-build"
))]
#[used]
#[no_mangle]
pub static PLUXY_TEST_BUILD: [u8; 31] = *b"PLUXY_TEST_BUILD_DO_NOT_RELEASE";

pub mod access;
mod archive;
pub mod artifact;
pub mod background;
pub mod bundled_core;
pub mod bundled_manifest;
pub mod client;
#[cfg(native_stack)]
mod client_keys;
mod command_names;
#[cfg(any(target_os = "linux", windows, target_os = "macos"))]
pub mod confirmation;
pub mod conn;
#[cfg(native_stack)]
mod core_aliases;
mod core_events;
mod core_updates;
pub mod cores;
pub mod device;
#[cfg(any(windows, target_os = "macos"))]
mod dialog;
#[cfg(target_os = "macos")]
mod dialog_macos;
#[cfg(windows)]
mod dialog_windows;
pub mod environments;
pub mod export;
pub(crate) mod format_chars;
pub mod instance;
pub mod kept_key;
mod key_entry;
#[cfg(native_stack)]
pub mod launcher;
mod log_lines;
pub mod managed;
#[cfg(feature = "native-test")]
mod native_test;
pub mod notes;
#[cfg_attr(not(native_stack), allow(dead_code))]
mod owned;
#[cfg(windows)]
mod page_frames;
pub mod pages;
mod place;
mod privacy;
#[cfg(target_os = "macos")]
mod private_macos;
#[cfg(windows)]
mod private_windows;
#[cfg_attr(not(native_stack), allow(dead_code))]
pub mod program;
pub mod recovery;
pub mod release;
#[cfg(debug_assertions)]
pub mod release_config;
#[cfg(feature = "native-test")]
mod release_native;
#[cfg(native_stack)]
pub mod route;
#[cfg(target_os = "linux")]
pub mod savefile;
pub mod share;
#[cfg_attr(not(native_stack), allow(dead_code))]
pub mod spawn;
mod startup;
mod tailnet;
pub mod tailscale;
#[cfg(test)]
mod test_dir;
mod timed;
pub mod trust;
#[cfg(feature = "native-test")]
mod update_native;
mod updater;
mod updates;
pub mod vault;
#[cfg(windows)]
mod wide;
#[cfg(windows)]
mod win_acl;
pub mod window;

pub use command_names::COMMANDS;

use conn::{Change, Connection, Dirs, Mode, Shared, View};
use core_updates::{core_adopt, core_install, core_rollback, core_versions};
use pages::{Binding, Pages};
use serde::Deserialize;
use serde_json::Value;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{sync_channel, SyncSender, TrySendError};
use std::sync::{Mutex, OnceLock};
use tauri::http::{header, Response};
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::webview::{NewWindowResponse, PageLoadEvent};
use tauri::window::WindowBuilder;
use tauri::{
    AppHandle, Emitter, EventTarget, LogicalPosition, LogicalSize, Manager, RunEvent, Url, Webview,
    WebviewBuilder, WebviewUrl, Window, WindowEvent, Wry,
};

pub const WINDOW: &str = "main-window";
pub const MAIN: &str = "main";

struct App {
    startup: Mutex<(startup::Store, startup::Preferences)>,
    conn: Shared,
    core_change: Mutex<Option<core_updates::Pending>>,
    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
    confirmations: Mutex<confirmation::Confirmations>,
    pages_dir: std::path::PathBuf,
    pages: Mutex<Pages>,
    releases: Mutex<release::Releases>,
    notes: Mutex<notes::Notes>,
    notes_dir: std::path::PathBuf,
    closing: Mutex<Vec<String>>,
    device: Mutex<device::Catalog>,
    device_dirs: device::Dirs,
    #[cfg(unix)]
    access: Mutex<access::Store>,
    #[cfg(unix)]
    access_done: std::sync::Condvar,
    #[cfg(native_stack)]
    programs: program::Host,
    #[cfg(native_stack)]
    routes: route::Routes,
    #[cfg(native_stack)]
    vault: std::sync::Arc<vault::Vault>,
    #[cfg(native_stack)]
    runtimes: spawn::Runtimes,
    #[cfg(native_stack)]
    launcher: Mutex<launcher::Launcher>,
    #[cfg(native_stack)]
    environments: Mutex<environments::Environments>,
    status: Mutex<Option<MenuItem<Wry>>>,
    core_actions: Mutex<Vec<MenuItem<Wry>>>,
    quit_item: Mutex<Option<MenuItem<Wry>>>,
    shown: Mutex<Shown>,
    busy: AtomicBool,
    window: Mutex<window::Store>,
    appearance: Mutex<Option<Appearance>>,
    has_tray: AtomicBool,
    quitting: AtomicBool,
    key_entry_open: AtomicBool,
    key_entry_after: Mutex<Option<std::time::Instant>>,
    held_key: conn::Held,
    rotation_open: AtomicBool,
    updater: updater::State,
    share: share::Share,
}

#[cfg(any(test, feature = "native-test"))]
pub(crate) fn plugin_commands() -> Vec<String> {
    let manifests: Value = serde_json::from_str(include_str!(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/gen/schemas/acl-manifests.json"
    )))
    .expect("Tauri's ACL manifests");
    let mut all = std::collections::BTreeSet::new();
    for (plugin, manifest) in manifests.as_object().expect("a map of plugins") {
        if plugin == "__app-acl__" {
            continue;
        }
        let name = plugin.strip_prefix("core:").unwrap_or(plugin);
        for permission in manifest["permissions"].as_object().into_iter().flatten() {
            for list in ["allow", "deny"] {
                for command in permission.1["commands"][list]
                    .as_array()
                    .into_iter()
                    .flatten()
                {
                    let command = command.as_str().expect("a command name");
                    all.insert(format!("plugin:{name}|{command}"));
                }
            }
        }
    }
    all.into_iter().collect()
}

fn trusted(w: &Webview) -> Result<(), String> {
    #[cfg(feature = "native-test")]
    eprintln!(
        "native-test: reached {}",
        serde_json::json!({"webview": w.label()})
    );
    if w.label() == MAIN {
        Ok(())
    } else {
        Err("only the app's window may call this".into())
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

fn tray_presentation(v: &View, busy: bool) -> (String, [bool; 3]) {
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

fn show_status(app: &AppHandle, v: &View) {
    if let Some(st) = app.try_state::<App>() {
        st.share.follow(v);
    }
    let handle = app.clone();
    let v = v.clone();
    let _ = app.run_on_main_thread(move || {
        let st = handle.state::<App>();
        let mut shown = st.shown.lock().unwrap();
        if shown.offer(v) {
            apply_tray(&handle, &shown);
        }
    });
}

fn settle_kept_key_after_window(app: &AppHandle) {
    if !app.state::<App>().conn.grab().keyring_pending() {
        return;
    }
    let app = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        let st = app.state::<App>();
        let (v, plan) = loop {
            match st.conn.long_viewed_waiting(
                std::time::Duration::from_secs(60),
                Connection::settle_keyring_at_start,
            ) {
                Ok(((), v, plan)) => break (v, plan),
                Err(_) if st.conn.stopping() => return,
                Err(e) => eprintln!("pluxy-app: the kept management key waits: {e}"),
            }
        };
        recovery::schedule(app.clone(), plan);
        show_status(&app, &v);
        show_keyring_notices(&app);
        let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-connection", ());
    });
}

fn show_keyring_notices(app: &AppHandle) {
    let notices = app.state::<App>().conn.grab().take_keyring_notices();
    if notices.is_empty() {
        return;
    }
    let text = notices.join("\n\n");
    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
    confirmation::ui_notice(app, confirmation::escape_format_characters(&text));
    #[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
    eprintln!("pluxy-app: {text}");
}

fn refresh_tray(app: &AppHandle) {
    let handle = app.clone();
    let _ = app.run_on_main_thread(move || {
        let st = handle.state::<App>();
        let shown = st.shown.lock().unwrap();
        apply_tray(&handle, &shown);
    });
}

fn apply_tray(app: &AppHandle, shown: &Shown) {
    let Some(v) = shown.view.as_ref() else {
        return;
    };
    let st = app.state::<App>();
    let (text, enabled) = tray_presentation(v, st.busy.load(Ordering::SeqCst));
    if let Some(item) = st.status.lock().unwrap().as_ref() {
        let _ = item.set_text(text);
    }
    for item in st.core_actions.lock().unwrap().iter() {
        if let Some(i) = CORE_ACTIONS.iter().position(|a| item.id().as_ref() == *a) {
            let _ = item.set_enabled(enabled[i]);
        }
    }
    let quit = st.quit_item.lock().unwrap();
    if let Some(item) = quit.as_ref() {
        let _ = item.set_text(quit_text(v));
    }
}

fn tray_action(app: &AppHandle, action: &str) {
    let Some(index) = CORE_ACTIONS.iter().position(|a| *a == action) else {
        return;
    };
    let st = app.state::<App>();
    if st
        .busy
        .compare_exchange(false, true, Ordering::SeqCst, Ordering::SeqCst)
        .is_err()
    {
        tray_refused(action, None, "busy");
        return;
    }
    refresh_tray(app);
    let app = app.clone();
    let action = action.to_string();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(feature = "native-test")]
        native_test::tray_hold(&action);
        let st = app.state::<App>();
        let before = st.conn.grab().view();
        if st.quitting.load(Ordering::SeqCst) {
            tray_refused(&action, before.mode, "quitting");
        } else if !tray_presentation(&before, false).1[index] {
            tray_refused(&action, before.mode, "disabled");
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
        st.busy.store(false, Ordering::SeqCst);
        show_status(&app, &v);
        refresh_tray(&app);
        let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-connection", ());
    });
}

fn tray_refused(action: &str, mode: Option<Mode>, reason: &str) {
    #[cfg(feature = "native-test")]
    native_test::log(
        "tray-refused",
        serde_json::json!({"action": action, "mode": mode, "reason": reason}),
    );
    let _ = (action, mode, reason);
}

fn is_app_url(u: &Url) -> bool {
    (u.scheme() == "tauri" && u.host_str() == Some("localhost"))
        || (matches!(u.scheme(), "http" | "https") && u.host_str() == Some("tauri.localhost"))
}

fn show_in_dock(app: &AppHandle, shown: bool) {
    #[cfg(target_os = "macos")]
    if let Err(e) = app.set_dock_visibility(shown) {
        eprintln!("pluxy-app: dock icon: {e}");
    }
    #[cfg(not(target_os = "macos"))]
    let _ = (app, shown);
}

pub(crate) const DISPLAY_NAME: &str = display_name(cfg!(feature = "local-build"));

pub(crate) const fn display_name(local_build: bool) -> &'static str {
    if local_build {
        "pluxy (local build)"
    } else {
        "pluxy"
    }
}

fn open_window(app: &AppHandle) -> tauri::Result<()> {
    show_in_dock(app, true);
    if let Some(w) = app.get_window(WINDOW) {
        let _ = w.unminimize();
        w.show()?;
        return w.set_focus();
    }
    let saved = app.state::<App>().window.lock().unwrap().prefs.geometry;
    let (width, height, place) = window::opening(app, saved);
    let mut builder = WindowBuilder::new(app, WINDOW)
        .title(DISPLAY_NAME)
        .inner_size(width, height)
        .min_inner_size(window::MIN_SIZE.0, window::MIN_SIZE.1);
    if let Some((x, y)) = place {
        builder = builder.position(x, y);
    }
    let w = builder.build()?;
    let size = w.inner_size()?.to_logical::<f64>(w.scale_factor()?);
    let handle = app.clone();
    let main = WebviewBuilder::new(MAIN, WebviewUrl::App("index.html".into()))
        .auto_resize()
        .on_navigation(is_app_url)
        .on_new_window(move |url, _| {
            updates::open_external(&handle, url.to_string());
            NewWindowResponse::Deny
        })
        .on_page_load(|wv, p| {
            if p.event() == PageLoadEvent::Started {
                close_pages(wv.app_handle());
            }
        });
    w.add_child(main, LogicalPosition::new(0.0, 0.0), size)?;
    Ok(())
}

fn close_pages(app: &AppHandle) {
    let labels = {
        let st = app.state::<App>();
        let mut pages = st.pages.lock().unwrap();
        let mut l = pages.labels();
        pages.clear();
        let mut notes = st.notes.lock().unwrap();
        l.extend(notes.labels());
        notes.clear();
        l
    };
    #[cfg(target_os = "linux")]
    let _ = close_webviews(app, labels);
    #[cfg(not(target_os = "linux"))]
    {
        let app = app.clone();
        std::thread::spawn(move || close_webviews(&app, labels));
    }
}

/// The closes run on the main thread: there, tauri-runtime-wry 2.12.3 handles a webview's close
/// inline (`send_user_message`), removing the webview's last reference, whose drop destroys the
/// WebKit widget (wry 0.57.1, `InnerWebView::drop`), before `close` returns. From another thread
/// `close` only posts the message.
///
/// Off Linux, never call this on the main thread: a page webview being made there holds
/// tauri-runtime-wry's store of web contexts (`create_webview`) while WebView2 delivers the
/// window's calls, and a webview dropped meanwhile on that thread waits for the same store
/// (`WebviewWrapper::drop`) for good.
fn close_webviews(app: &AppHandle, labels: Vec<String>) -> Vec<String> {
    #[cfg(native_stack)]
    for l in &labels {
        app.state::<App>().routes.page_closed(l);
    }
    let todo: Vec<String> = {
        let st = app.state::<App>();
        let mut closing = st.closing.lock().unwrap();
        for l in labels {
            if !closing.contains(&l) {
                closing.push(l);
            }
        }
        closing.clone()
    };
    let (tx, rx) = std::sync::mpsc::channel();
    let a = app.clone();
    let sent = app.run_on_main_thread(move || {
        let mut left = Vec::new();
        for l in todo {
            place::forget(&l);
            let closed = match a.get_webview(&l) {
                None => Ok(()),
                Some(w) => w.close(),
            };
            match closed {
                Ok(()) => a.state::<App>().closing.lock().unwrap().retain(|x| *x != l),
                Err(e) => left.push(format!("page webview {l} could not be closed: {e}")),
            }
        }
        let _ = tx.send(left);
    });
    match sent {
        Ok(()) => rx.recv().unwrap_or_else(|_| {
            vec!["page webviews could not be closed: the main thread stopped".into()]
        }),
        Err(e) => vec![format!("page webviews could not be closed: {e}")],
    }
}

fn raise_window(app: &AppHandle) -> bool {
    let (tx, rx) = std::sync::mpsc::channel();
    let a = app.clone();
    let queued = app.run_on_main_thread(move || {
        let _ = tx.send(open_window(&a).is_ok());
    });
    queued.is_ok() && rx.recv_timeout(std::time::Duration::from_secs(15)) == Ok(true)
}

fn begin_quit(quitting: &AtomicBool) -> bool {
    !quitting.swap(true, Ordering::SeqCst)
}

fn tray_item_acts(id: &str, quitting: bool) -> bool {
    !quitting || !(matches!(id, "open" | "quit" | "launch-settings") || id.starts_with("launch:"))
}

fn quit(app: &AppHandle) {
    let st = app.state::<App>();
    if !begin_quit(&st.quitting) {
        return;
    }
    remember_window(app);
    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
    st.confirmations.lock().unwrap().invalidate();
    let app = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        stop_owned(&app.state::<App>());
        app.exit(0);
    });
}

fn stop_owned(st: &App) {
    st.share.stop();
    #[cfg(native_stack)]
    st.programs.stop_all();
    #[cfg(native_stack)]
    st.runtimes.stop_all();
    st.conn.stop_when_idle();
}

fn remember_window(app: &AppHandle) {
    let now = app.get_window(WINDOW).and_then(|w| window::current(&w));
    let st = app.state::<App>();
    let mut store = st.window.lock().unwrap();
    if now.is_some() {
        store.prefs.geometry = now;
    }
    if let Err(e) = store.save() {
        eprintln!("pluxy-app: {e}");
    }
}

fn usable_tray(app: &AppHandle) -> Result<(), String> {
    if !app.state::<App>().has_tray.load(Ordering::SeqCst) {
        return Err("the app has no tray icon".into());
    }
    window::tray_host()
}

fn close_to_tray(app: &AppHandle) {
    app.state::<App>().held_key.drop_key();
    remember_window(app);
    if let Some(w) = app.get_window(WINDOW) {
        let _ = w.destroy();
    }
    show_in_dock(app, false);
}

fn close_requested(app: &AppHandle) {
    let app = app.clone();
    std::thread::spawn(move || {
        let tray = usable_tray(&app);
        if let Err(e) = &tray {
            eprintln!(
                "pluxy-app: no usable tray ({e}): closing the window quits (in managed mode it asks first)"
            );
        }
        let managed = tray.is_err() && app.state::<App>().conn.grab().quit_stops_core();
        let prefs = app.state::<App>().window.lock().unwrap().prefs;
        let step = match window::closing(&prefs, tray.is_ok(), managed) {
            ask @ (window::Closing::Ask | window::Closing::AskWithoutTray) => {
                if ask_on_close(&app, ask) {
                    return;
                }
                let instead = window::unanswered(ask);
                eprintln!("pluxy-app: the window did not answer the close request: {instead:?}");
                instead
            }
            step => step,
        };
        match step {
            window::Closing::Quit => quit(&app),
            window::Closing::ToTray => close_to_tray(&app),
            _ => {}
        }
    });
}

fn ask_on_close(app: &AppHandle, ask: window::Closing) -> bool {
    #[cfg(feature = "native-test")]
    native_test::window_prompted();
    let call = if ask == window::Closing::AskWithoutTray {
        r#"window.__pluxyClosePrompt?.("no-tray") === true"#
    } else {
        "window.__pluxyClosePrompt?.() === true"
    };
    let (tx, rx) = std::sync::mpsc::channel();
    app.get_webview(MAIN).is_some_and(|main| {
        main.eval_with_callback(call, move |r| {
            let _ = tx.send(r == "true");
        })
        .is_ok()
    }) && rx.recv_timeout(std::time::Duration::from_secs(3)) == Ok(true)
}

fn build_tray(app: &AppHandle) -> tauri::Result<()> {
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
        .on_menu_event(|app, e| tray_menu_event(app, e.id().as_ref()))
        .on_tray_icon_event(|tray, e| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = e
            {
                let app = tray.app_handle();
                if tray_item_acts("open", app.state::<App>().quitting.load(Ordering::SeqCst)) {
                    let _ = open_window(app);
                }
            }
        });
    if let Some(icon) = app.default_window_icon() {
        tray = tray.icon(icon.clone());
    }
    tray.build(app)?;
    *app.state::<App>().status.lock().unwrap() = Some(status);
    *app.state::<App>().core_actions.lock().unwrap() = vec![start, stop, restart];
    *app.state::<App>().quit_item.lock().unwrap() = Some(quit_item);
    Ok(())
}

pub(crate) fn tray_menu_event(app: &AppHandle, id: &str) {
    if tray_item_acts(id, app.state::<App>().quitting.load(Ordering::SeqCst)) {
        tray_menu(app, id);
    }
}

fn tray_menu(app: &AppHandle, id: &str) {
    match id {
        "open" => {
            let _ = open_window(app);
        }
        "core-start" | "core-stop" | "core-restart" => tray_action(app, id),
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

fn window_view(app: &AppHandle) -> window::View {
    let prefs = app.state::<App>().window.lock().unwrap().prefs;
    window::View {
        close_behavior: prefs.close_behavior,
        tray: usable_tray(app).is_ok(),
        ask_without_tray: prefs.ask_without_tray,
    }
}

fn privacy_file(app: &AppHandle) -> Result<std::path::PathBuf, String> {
    Ok(app
        .path()
        .app_config_dir()
        .map_err(|e| e.to_string())?
        .join(privacy::FILE))
}

#[tauri::command]
async fn privacy_get(webview: Webview) -> Result<bool, String> {
    trusted(&webview)?;
    Ok(privacy::load(&privacy_file(webview.app_handle())?))
}

#[tauri::command]
async fn privacy_set(webview: Webview, on: bool) -> Result<bool, String> {
    trusted(&webview)?;
    static SAVING: Mutex<()> = Mutex::new(());
    let _saving = SAVING.lock().unwrap();
    privacy::save(&privacy_file(webview.app_handle())?, on)?;
    Ok(on)
}

#[tauri::command]
async fn file_save(webview: Webview, name: String, text: String) -> Result<String, String> {
    trusted(&webview)?;
    let paths = webview.app_handle().path();
    let folder = paths
        .download_dir()
        .or_else(|_| paths.home_dir().map(|home| home.join("Downloads")))
        .map_err(|e| format!("no Downloads folder: {e}"))?;
    export::save(&folder, &name, text.as_bytes()).map(|path| path.display().to_string())
}

#[tauri::command]
async fn tailscale_status(webview: Webview) -> Result<tailscale::Status, String> {
    trusted(&webview)?;
    tauri::async_runtime::spawn_blocking(|| tailscale::status(tailscale::Cli::find().as_ref()))
        .await
        .map_err(|e| e.to_string())
}

#[tauri::command]
async fn tailscale_pluxy_machines(webview: Webview) -> Result<tailscale::Discovery, String> {
    trusted(&webview)?;
    tauri::async_runtime::spawn_blocking(|| {
        let status = tailscale::status(tailscale::Cli::find().as_ref());
        tailscale::discover(&status, &tailscale::Probing::standard())
    })
    .await
    .map_err(|e| e.to_string())
}

#[tauri::command]
async fn tailscale_action_preview(
    webview: Webview,
    action: tailscale::Action,
) -> Result<tailscale::ActionPlan, String> {
    trusted(&webview)?;
    tauri::async_runtime::spawn_blocking(move || {
        tailscale::action_preview(
            tailscale::Cli::find().as_ref(),
            &tailscale::Here::this(),
            action,
        )
    })
    .await
    .map_err(|e| e.to_string())
}

#[tauri::command]
async fn tailscale_action_run(
    webview: Webview,
    action: tailscale::Action,
    plan: String,
) -> Result<tailscale::Status, tailscale::Problem> {
    trusted(&webview).map_err(tailscale::Problem::refused)?;
    tauri::async_runtime::spawn_blocking(move || {
        tailscale::action_run(
            tailscale::Cli::find().as_ref(),
            &tailscale::Here::this(),
            action,
            &plan,
        )
    })
    .await
    .map_err(|e| tailscale::Problem::refused(e.to_string()))?
}

#[tauri::command]
async fn window_get(webview: Webview) -> Result<window::View, String> {
    trusted(&webview)?;
    Ok(window_view(webview.app_handle()))
}

#[tauri::command]
async fn window_set(
    webview: Webview,
    close_behavior: window::Close,
) -> Result<window::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle();
    {
        let st = app.state::<App>();
        let mut store = st.window.lock().unwrap();
        let before = store.prefs.close_behavior;
        store.prefs.close_behavior = close_behavior;
        if let Err(e) = store.save() {
            store.prefs.close_behavior = before;
            return Err(e);
        }
    }
    Ok(window_view(app))
}

#[tauri::command]
async fn window_close(
    webview: Webview,
    action: window::Close,
    remember: bool,
    kind: window::Prompt,
) -> Result<(), String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    window::check(kind, action, || usable_tray(&app))?;
    if remember {
        let st = app.state::<App>();
        let mut store = st.window.lock().unwrap();
        let before = store.prefs;
        window::remember(&mut store.prefs, kind, action);
        if let Err(e) = store.save() {
            store.prefs = before;
            return Err(e);
        }
    }
    if action == window::Close::Exit {
        std::thread::spawn(move || quit(&app));
    } else {
        close_to_tray(&app);
    }
    Ok(())
}

#[tauri::command]
async fn connection_get(webview: Webview, state: tauri::State<'_, App>) -> Result<View, String> {
    trusted(&webview)?;
    Ok(state.conn.read())
}

fn long_conn<R>(app: &AppHandle, f: impl FnOnce(&mut Connection) -> R) -> Result<R, String> {
    let (value, plan) = app.state::<App>().conn.long(f)?;
    recovery::schedule(app.clone(), plan);
    Ok(value)
}

fn long_conn_viewed<R>(
    app: &AppHandle,
    f: impl FnOnce(&mut Connection) -> R,
) -> Result<(R, View), String> {
    let (value, view, plan) = app.state::<App>().conn.long_viewed(f)?;
    recovery::schedule(app.clone(), plan);
    Ok((value, view))
}

#[tauri::command]
fn startup_get(webview: Webview, state: tauri::State<App>) -> Result<startup::View, String> {
    trusted(&webview)?;
    let startup = state.startup.lock().unwrap();
    startup.0.view(startup.1)
}

#[tauri::command]
fn startup_set(
    webview: Webview,
    state: tauri::State<App>,
    preferences: startup::Input,
) -> Result<startup::View, String> {
    trusted(&webview)?;
    let mut startup = state.startup.lock().unwrap();
    let preferences = preferences.into();
    let view = startup.0.save(preferences, || {
        #[cfg(target_os = "linux")]
        let appimage = webview.app_handle().env().appimage;
        #[cfg(not(target_os = "linux"))]
        let appimage = None;
        startup::executable(appimage, std::env::current_exe)
    })?;
    startup.1 = view.preferences;
    Ok(view)
}

async fn with_conn(
    webview: &Webview,
    f: impl FnOnce(&mut Connection) -> Result<(), String> + Send + 'static,
) -> Result<View, String> {
    trusted(webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        let st = app.state::<App>();
        let (r, mut v) = if st.quitting.load(Ordering::SeqCst) {
            (Err("the app is quitting".to_string()), st.conn.read())
        } else {
            long_conn_viewed(&app, f).unwrap_or_else(|busy| (Err(busy), st.conn.read()))
        };
        if let Err(e) = r {
            v.error = Some(e);
        }
        show_status(&app, &v);
        show_keyring_notices(&app);
        v
    })
    .await
    .map_err(|e| e.to_string())
}

#[tauri::command]
async fn connection_set(webview: Webview, change: Change) -> Result<View, String> {
    trusted(&webview)?;
    let app = webview.app_handle();
    if app.state::<App>().key_entry_open.load(Ordering::SeqCst) {
        return Err("finish native key entry first".into());
    }
    app.state::<App>().held_key.drop_key();
    with_conn(&webview, move |c| c.change(change)).await
}

#[tauri::command]
async fn background_get(
    webview: Webview,
    state: tauri::State<'_, App>,
) -> Result<background::View, String> {
    trusted(&webview)?;
    let query = state.conn.grab().background_query();
    tauri::async_runtime::spawn_blocking(move || query.background_row())
        .await
        .map_err(|e| e.to_string())
}

#[tauri::command]
async fn background_set(webview: Webview, on: bool) -> Result<background::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        let st = app.state::<App>();
        if st.quitting.load(Ordering::SeqCst) {
            return Err("the app is quitting".to_string());
        }
        let (r, v) = long_conn_viewed(&app, |c| c.set_background(on))?;
        show_status(&app, &v);
        let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-connection", ());
        r?;
        let query = st.conn.grab().background_query();
        Ok(query.background_row())
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn share_get(webview: Webview) -> Result<share::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || app.state::<App>().share.view())
        .await
        .map_err(|e| e.to_string())
}

#[tauri::command]
async fn share_set(webview: Webview, on: bool) -> Result<share::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        let st = app.state::<App>();
        if st.quitting.load(Ordering::SeqCst) {
            return Err("the app is quitting".to_string());
        }
        {
            let mut store = st.window.lock().unwrap();
            let before = store.prefs.share;
            store.prefs.share = on;
            if let Err(e) = store.save() {
                store.prefs.share = before;
                return Err(e);
            }
        }
        Ok(st.share.set(on))
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn core_start(webview: Webview) -> Result<View, String> {
    with_conn(&webview, |c| c.resume_core()).await
}

#[tauri::command]
async fn core_restart(webview: Webview) -> Result<View, String> {
    with_conn(&webview, |c| c.restart_core()).await
}

#[tauri::command]
async fn core_stop(webview: Webview) -> Result<View, String> {
    with_conn(&webview, |c| c.stop_by_user()).await
}

#[derive(serde::Serialize)]
struct KeyEntryResult {
    status: &'static str,
    connection: View,
}

#[tauri::command]
async fn key_entry(webview: Webview, change: Option<Change>) -> Result<KeyEntryResult, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    if app
        .state::<App>()
        .key_entry_open
        .swap(true, Ordering::SeqCst)
    {
        return Err("native key entry is already open".into());
    }
    tauri::async_runtime::spawn_blocking(move || {
        struct Pending(AppHandle);
        impl Drop for Pending {
            fn drop(&mut self) {
                self.0
                    .state::<App>()
                    .key_entry_open
                    .store(false, Ordering::SeqCst);
            }
        }
        let _pending = Pending(app.clone());
        let st = app.state::<App>();
        let route = conn::KeyTarget::route;
        let (entry, mut connection, plan) =
            conn::enter_key_planned(&st.conn, &st.held_key, change, route, |summary, trust| {
                if let Some(after) = *st.key_entry_after.lock().unwrap() {
                    std::thread::sleep(after.saturating_duration_since(std::time::Instant::now()));
                }
                let input = key_entry::request(&app, summary, trust).map_err(String::from)?;
                if input.is_none() {
                    *st.key_entry_after.lock().unwrap() =
                        Some(std::time::Instant::now() + std::time::Duration::from_secs(1));
                }
                Ok(input.map(|i| (i.key.as_str().to_owned(), i.remember)))
            });
        recovery::schedule(app.clone(), plan);
        let status = match entry {
            conn::Entry::SignedIn => "signed_in",
            conn::Entry::Cancelled => "cancelled",
            conn::Entry::WrongKey(why) => {
                connection.error = Some(why);
                "wrong_key"
            }
            conn::Entry::Failed(why) => {
                connection.error = Some(why);
                "error"
            }
        };
        show_status(&app, &connection);
        show_keyring_notices(&app);
        KeyEntryResult { status, connection }
    })
    .await
    .map_err(|_| "native key entry failed".into())
}

const CERTIFICATE_CHOOSER: &str =
    "Choose the certificate authority file of the pluxy to connect to";

#[tauri::command]
async fn certificate_choose(webview: Webview) -> Result<Option<String>, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(target_os = "linux")]
        {
            access_choose(&app, CERTIFICATE_CHOOSER.into(), false)?
                .map(|p| {
                    p.into_os_string()
                        .into_string()
                        .map_err(|_| "the app cannot use a file whose path is not text".to_string())
                })
                .transpose()
        }
        #[cfg(not(target_os = "linux"))]
        {
            let _ = (app, CERTIFICATE_CHOOSER);
            Err("choosing a file is supported on Linux only".to_string())
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn sign_out(webview: Webview) -> Result<View, String> {
    trusted(&webview)?;
    webview.app_handle().state::<App>().held_key.drop_key();
    with_conn(&webview, |c| c.sign_out()).await
}

#[tauri::command]
async fn core_call(
    webview: Webview,
    state: tauri::State<'_, App>,
    method: String,
    path: String,
    body: Option<Value>,
    core: Option<String>,
    if_match: Option<String>,
) -> Result<client::Reply, String> {
    trusted(&webview)?;
    #[cfg(feature = "native-test")]
    native_test::ingress_operation(&method, &path);
    #[cfg(feature = "native-test")]
    native_test::window_call(&method, &path);
    if client::native_only(&path) {
        return Ok(client::Reply::failed(
            403,
            "native_only",
            "the management key is rotated only by the app itself: use Replace key in Settings › Keys & access",
        ));
    }
    let caller = match state.conn.grab().caller().for_core(core.as_deref()) {
        Ok(caller) => caller,
        Err(refused) => return Ok(refused),
    };
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        caller.call_if_or_retry(&method, &path, body.as_ref(), if_match.as_deref(), || {
            app.state::<App>().conn.grab().caller()
        })
    })
    .await
    .map_err(|e| e.to_string())
}

#[tauri::command]
async fn core_upload(
    webview: Webview,
    state: tauri::State<'_, App>,
    request: tauri::ipc::Request<'_>,
) -> Result<client::Reply, String> {
    trusted(&webview)?;
    let path = request
        .headers()
        .get("x-pluxy-path")
        .and_then(|v| v.to_str().ok())
        .ok_or("no management path was given")?
        .to_string();
    let tauri::ipc::InvokeBody::Raw(data) = request.body() else {
        return Err("the file must be sent as raw bytes".into());
    };
    if let Some(problem) = client::path_problem(&path) {
        return Ok(client::Reply::failed(400, "invalid_request", problem));
    }
    if client::native_only(&path) {
        return Ok(client::Reply::failed(
            403,
            "native_only",
            "the management key is rotated only by the app itself: use Replace key in Settings › Keys & access",
        ));
    }
    let core = request
        .headers()
        .get("x-pluxy-core")
        .map(|v| v.to_str().map_err(|_| "the core's address is not text"))
        .transpose()?;
    let data = data.clone();
    let caller = match state.conn.grab().caller().for_core(core) {
        Ok(caller) => caller,
        Err(refused) => return Ok(refused),
    };
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        caller.upload_or_retry(&path, &data, || app.state::<App>().conn.grab().caller())
    })
    .await
    .map_err(|e| e.to_string())
}

#[tauri::command]
fn core_events_open(
    webview: Webview,
    state: tauri::State<'_, App>,
    types: Vec<String>,
    on: tauri::ipc::Channel<core_events::EventMessage>,
) -> Result<u64, String> {
    trusted(&webview)?;
    let path = core_events::event_path(&types)?;
    let caller = state.conn.grab().caller();
    let (id, stop) = core_events::register_event_stream();
    let app = webview.app_handle().clone();
    let spawned = std::thread::Builder::new()
        .name("pluxy-core-events".into())
        .spawn(move || {
            let mut source = caller.event_identity();
            let opened = caller.open_event_stream_or_retry(&path, || {
                let now = app.state::<App>().conn.grab().caller();
                source = now.event_identity();
                now
            });
            let (body, source) = match (opened, source) {
                (Ok(body), Some(source)) => (body, source),
                (Ok(_), None) => {
                    let _ = on.send(core_events::EventMessage::Ended { why: None });
                    core_events::forget_event_stream(id);
                    return;
                }
                (Err(reply), _) => {
                    let why = Some(core_events::ended_by_status(reply.status));
                    if !stop.load(Ordering::SeqCst) {
                        let _ = on.send(core_events::EventMessage::Ended { why });
                    }
                    core_events::forget_event_stream(id);
                    return;
                }
            };
            let moved = || {
                app.state::<App>()
                    .conn
                    .try_lock()
                    .is_ok_and(|c| !c.serves_events_of(&source))
            };
            let why = core_events::pump_event_stream(
                body.into_reader(),
                || stop.load(Ordering::SeqCst) || moved(),
                |m| on.send(m).is_ok(),
            );
            if !stop.load(Ordering::SeqCst) {
                let why = why.filter(|w| w != "stopped");
                let _ = on.send(core_events::EventMessage::Ended { why });
            }
            core_events::forget_event_stream(id);
        });
    match spawned {
        Ok(_) => Ok(id),
        Err(e) => {
            core_events::forget_event_stream(id);
            Err(e.to_string())
        }
    }
}

#[tauri::command]
fn core_events_close(webview: Webview, id: u64) -> Result<(), String> {
    trusted(&webview)?;
    core_events::stop_event_stream(id);
    Ok(())
}

#[tauri::command]
async fn management_key_rotate(webview: Webview) -> Result<client::Reply, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    let st = app.state::<App>();
    if st.key_entry_open.load(Ordering::SeqCst) {
        return Err("finish native key entry first".into());
    }
    if st.rotation_open.swap(true, Ordering::SeqCst) {
        return Err("a rotation is already in progress".into());
    }
    let handle = app.clone();
    tauri::async_runtime::spawn_blocking(move || {
        struct Pending(AppHandle);
        impl Drop for Pending {
            fn drop(&mut self) {
                self.0
                    .state::<App>()
                    .rotation_open
                    .store(false, Ordering::SeqCst);
            }
        }
        let _pending = Pending(handle.clone());
        rotate(&handle)
    })
    .await
    .map_err(|_| "native rotation failed".into())
}

#[cfg(any(target_os = "linux", windows, target_os = "macos"))]
fn rotate(app: &AppHandle) -> client::Reply {
    let st = app.state::<App>();
    let prepared = st.conn.grab().prepare_rotation();
    let target = match prepared {
        Ok(target) => target,
        Err(reply) => return reply,
    };
    match confirmation::confirm_app_as(
        app,
        target.summary.clone(),
        target.revision(),
        confirmation::text::REPLACE_KEY,
    ) {
        Ok(true) => {}
        Ok(false) => {
            return client::Reply {
                status: 204,
                body: None,
                error: None,
                details: None,
                etag: None,
            }
        }
        Err(e) => return client::Reply::failed(409, "not_confirmed", e),
    }
    let (result, view) =
        long_conn_viewed(app, |c| c.finish_rotation(target)).unwrap_or_else(|busy| {
            (
                Err(client::Reply::failed(409, "busy", busy)),
                st.conn.read(),
            )
        });
    show_status(app, &view);
    show_keyring_notices(app);
    match result {
        Err(reply) => reply,
        Ok(rotation) => {
            let error = match &rotation.kept {
                conn::Kept::NotSaved(why) => Some(client::ApiError {
                    code: "not_saved".into(),
                    message: why.clone(),
                }),
                _ => None,
            };
            let body = serde_json::json!({"kept": rotation.kept.name()});
            key_entry::reveal(app, rotation.key, rotation.kept.notice());
            client::Reply {
                status: 200,
                body: Some(body),
                error,
                details: None,
                etag: None,
            }
        }
    }
}

#[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
fn rotate(_: &AppHandle) -> client::Reply {
    client::Reply::failed(
        501,
        "unsupported",
        "native key rotation is supported on Linux, Windows and macOS only",
    )
}

#[derive(Clone, Copy, Debug, Deserialize)]
struct Rect {
    x: f64,
    y: f64,
    width: f64,
    height: f64,
}

impl Rect {
    fn bounds(self) -> place::Bounds {
        place::Bounds {
            x: self.x,
            y: self.y,
            width: self.width,
            height: self.height,
        }
    }
}

/// A command on the main thread that makes a WebView2 never returns on Windows.
#[cfg_attr(target_os = "linux", tauri::command)]
#[cfg_attr(not(target_os = "linux"), tauri::command(async))]
#[allow(clippy::too_many_arguments)]
fn page_open(
    webview: Webview,
    extension: String,
    page: String,
    title: String,
    url: String,
    pages_origin: String,
    rect: Rect,
) -> Result<String, String> {
    trusted(&webview)?;
    let url = pages::page_url(&url, &pages_origin)?;
    open_page(
        &webview,
        Binding {
            extension,
            page,
            title,
            url,
            pages_origin,
            device: None,
        },
        rect,
    )
}

#[cfg_attr(target_os = "linux", tauri::command)]
#[cfg_attr(not(target_os = "linux"), tauri::command(async))]
fn device_page_open(
    webview: Webview,
    state: tauri::State<App>,
    id: String,
    page: String,
    rect: Rect,
) -> Result<String, String> {
    trusted(&webview)?;
    let (label, site) = {
        let catalog = state.device.lock().unwrap();
        let (url, folder, title) = catalog.page(&id, &page)?;
        let url = Url::parse(&url).map_err(|e| e.to_string())?;
        let binding = Binding {
            extension: format!("device:{id}"),
            page,
            title,
            url,
            pages_origin: device::asset_base(),
            device: Some(folder),
        };
        let site = binding.clone();
        (state.pages.lock().unwrap().bind(binding)?, site)
    };
    add_page(&webview, label, site, rect)
}

fn open_page(webview: &Webview, binding: Binding, rect: Rect) -> Result<String, String> {
    let site = binding.clone();
    let label = webview.state::<App>().pages.lock().unwrap().bind(binding)?;
    add_page(webview, label, site, rect)
}

/// WebKitGTK and WKWebView do not say whether the top or the frame navigates, on Windows the
/// frame's come apart.
fn page_navigation(
    app: &AppHandle,
    label: &str,
    site: &Binding,
    u: &Url,
    app_document: bool,
) -> bool {
    app.state::<App>()
        .pages
        .lock()
        .unwrap()
        .frame_navigation(label, u);
    notify_page_closed(app, label);
    #[cfg(feature = "native-test")]
    let allowed = pages::is_ingress(u);
    #[cfg(not(feature = "native-test"))]
    let allowed = false;
    let allowed = allowed || (app_document && *u == pages::app_url()) || site.on_site(u);
    #[cfg(feature = "native-test")]
    native_test::navigated(label, u, allowed);
    allowed
}

fn add_page(webview: &Webview, label: String, site: Binding, rect: Rect) -> Result<String, String> {
    let state = webview.state::<App>();
    let navigation_app = webview.app_handle().clone();
    let navigation_label = label.clone();
    #[cfg(windows)]
    let frame_site = site.clone();
    let builder = WebviewBuilder::new(&label, WebviewUrl::CustomProtocol(pages::app_url()))
        // Not `incognito`: on Linux, Tauri then gives the webview no custom schemes at all.
        .data_directory(state.pages_dir.clone())
        .devtools(false)
        .on_navigation(move |u| page_navigation(&navigation_app, &navigation_label, &site, u, true))
        .on_new_window(|_, _| NewWindowResponse::Deny)
        .on_page_load(|wv, p| {
            if p.event() == PageLoadEvent::Started {
                wv.app_handle()
                    .state::<App>()
                    .pages
                    .lock()
                    .unwrap()
                    .begin_document(wv.label());
                notify_page_closed(wv.app_handle(), wv.label());
            }
        });
    let window: Window = webview.window();
    let b = rect.bounds();
    let placed = window
        .add_child(
            builder,
            LogicalPosition::new(b.x.max(0.0), b.y.max(0.0)),
            LogicalSize::new(b.width.max(1.0), b.height.max(1.0)),
        )
        .map_err(|e| e.to_string())
        .and_then(|_page| {
            // WebView2 tells wry's navigation handler of the top document only.
            #[cfg(windows)]
            {
                let app = _page.app_handle().clone();
                let frame_label = label.clone();
                let ended_app = app.clone();
                let ended_label = label.clone();
                page_frames::watch(
                    &_page,
                    move |u| page_navigation(&app, &frame_label, &frame_site, u, false),
                    move |end| {
                        if let page_frames::FrameEnd::Replaced(_) = end {
                            ended_app
                                .state::<App>()
                                .pages
                                .lock()
                                .unwrap()
                                .frame_replaced(&ended_label);
                            notify_page_closed(&ended_app, &ended_label);
                        }
                        #[cfg(feature = "native-test")]
                        native_test::frame_ended(&ended_label, end);
                    },
                )?;
                state.pages.lock().unwrap().watch_frames(&label);
            }
            place::adopt(&window, &label, Some(b))
        });
    let placed = placed.and_then(|_| {
        if state.pages.lock().unwrap().get(&label).is_some() {
            Ok(())
        } else {
            Err("the page was closed while it opened".to_string())
        }
    });
    if let Err(e) = placed {
        state.pages.lock().unwrap().unbind(&label);
        let left = close_webviews(webview.app_handle(), vec![label]);
        return Err(std::iter::once(e)
            .chain(left)
            .collect::<Vec<_>>()
            .join("; "));
    }
    Ok(label)
}

fn page_webview(app: &AppHandle, label: &str) -> Result<Webview, String> {
    if app
        .state::<App>()
        .pages
        .lock()
        .unwrap()
        .get(label)
        .is_none()
    {
        return Err(format!("no page webview {label}"));
    }
    app.get_webview(label)
        .ok_or_else(|| format!("no page webview {label}"))
}

#[tauri::command]
fn page_place(webview: Webview, label: String, rect: Rect) -> Result<(), String> {
    trusted(&webview)?;
    place::place(
        &page_webview(webview.app_handle(), &label)?,
        Some(rect.bounds()),
    )
}

#[cfg_attr(target_os = "linux", tauri::command)]
#[cfg_attr(not(target_os = "linux"), tauri::command(async))]
fn page_close(webview: Webview, state: tauri::State<App>, label: String) -> Result<(), String> {
    trusted(&webview)?;
    page_webview(webview.app_handle(), &label)?;
    state.pages.lock().unwrap().unbind(&label);
    let left = close_webviews(webview.app_handle(), vec![label]);
    if left.is_empty() {
        Ok(())
    } else {
        Err(left.join("; "))
    }
}

#[tauri::command]
fn page_send(
    webview: Webview,
    label: String,
    generation: String,
    msg: Value,
) -> Result<(), String> {
    trusted(&webview)?;
    deliver_page(webview.app_handle(), &label, &generation, msg)
}

fn deliver_page(app: &AppHandle, label: &str, generation: &str, msg: Value) -> Result<(), String> {
    let target = page_webview(app, label)?;
    let prepared = app
        .state::<App>()
        .pages
        .lock()
        .unwrap()
        .prepare_delivery(label, generation, &msg)?;
    let Some((js, ticket)) = prepared else {
        return Ok(());
    };
    let callback_app = app.clone();
    let callback_label = label.to_string();
    let callback_generation = generation.to_string();
    let callback_msg = serde_json::json!({"type":msg["type"],"data":{"id":msg["data"]["id"],"event":msg["data"]["event"],"error":{"code":msg["data"]["error"]["code"]}}});
    #[cfg(feature = "native-test")]
    let sent = msg.clone();
    let result = target
        .eval_with_callback(js, move |result| {
            #[cfg(feature = "native-test")]
            if result == "true" {
                native_test::privacy::delivered(&sent);
                native_test::page_delivered(&callback_label, &sent);
            }
            finish_page_delivery(
                &callback_app,
                &callback_label,
                &callback_generation,
                &callback_msg,
                ticket,
                result == "true",
            );
        })
        .map_err(|e| e.to_string());
    if result.is_err() {
        finish_page_delivery(app, label, generation, &msg, ticket, false);
    }
    result
}

fn finish_page_delivery(
    app: &AppHandle,
    label: &str,
    generation: &str,
    msg: &Value,
    ticket: u64,
    delivered: bool,
) {
    let next = app
        .state::<App>()
        .pages
        .lock()
        .unwrap()
        .finish_delivery(label, generation, msg, ticket, delivered);
    notify_page_closed(app, label);
    if let Some(next) = next {
        let _ = deliver_page(app, label, generation, next);
    }
}

fn notify_page_closed(app: &AppHandle, label: &str) {
    let closed = app.state::<App>().pages.lock().unwrap().take_closed(label);
    if let Some(closed) = closed {
        let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-page", closed);
    }
}

#[derive(Clone, Copy, Debug, PartialEq)]
struct Appearance {
    dark: bool,
    follows_system: bool,
}

fn appearance_after_window_closed(reported: Option<Appearance>) -> Option<Appearance> {
    reported.filter(|a| !a.follows_system)
}

#[tauri::command]
fn appearance_set(
    webview: Webview,
    state: tauri::State<App>,
    dark: bool,
    follows_system: bool,
) -> Result<(), String> {
    trusted(&webview)?;
    *state.appearance.lock().unwrap() = Some(Appearance {
        dark,
        follows_system,
    });
    Ok(())
}

#[tauri::command]
fn confirmation_request(webview: Webview, action: String) -> Result<(), String> {
    trusted(&webview)?;
    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
    {
        confirmation::request(webview.app_handle(), action)
    }
    #[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
    {
        let _ = action;
        Err("native confirmations are supported on Linux, Windows and macOS only".into())
    }
}
#[tauri::command]
fn confirmation_settings(webview: Webview) -> Result<(), String> {
    trusted(&webview)?;
    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
    {
        confirmation::settings(webview.app_handle())
    }
    #[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
    {
        Err("native confirmations are supported on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
fn device_list(webview: Webview, state: tauri::State<App>) -> Result<device::View, String> {
    trusted(&webview)?;
    Ok(device_view(&state, &state.device.lock().unwrap()))
}

fn device_view(st: &App, catalog: &device::Catalog) -> device::View {
    let roots = trust::TrustStore::current();
    #[cfg(unix)]
    {
        let access = st.access.lock().unwrap();
        catalog.view_with(&roots, &|s| access.approved(s))
    }
    #[cfg(not(unix))]
    {
        let _ = st;
        catalog.view(&roots)
    }
}

#[tauri::command]
async fn device_registries(webview: Webview) -> Result<Vec<device::RegistryView>, String> {
    trusted(&webview)?;
    let dirs = webview.state::<App>().device_dirs.clone();
    tauri::async_runtime::spawn_blocking(move || {
        device::offers(&dirs, &trust::TrustStore::current())
    })
    .await
    .map_err(|e| e.to_string())?
}

fn device_changed(
    app: &AppHandle,
    id: &str,
    f: impl FnOnce(&mut device::Catalog) -> Result<(), String>,
) -> Result<device::View, String> {
    device_changed_as(app, id, f, true)
}

fn device_changed_as(
    app: &AppHandle,
    id: &str,
    f: impl FnOnce(&mut device::Catalog) -> Result<(), String>,
    stop_tool: bool,
) -> Result<device::View, String> {
    let st = app.state::<App>();
    let (labels, view, mut left) = {
        let mut catalog = st.device.lock().unwrap();
        f(&mut catalog)?;
        #[cfg(native_stack)]
        match catalog.get(id) {
            None => st.runtimes.close(id, true),
            Some(p) if !p.enabled => st.runtimes.close(id, false),
            Some(_) => st.runtimes.reopen(id),
        }
        let mut pages = st.pages.lock().unwrap();
        let labels = pages.device_labels(id);
        for l in &labels {
            pages.unbind(l);
        }
        let left: Vec<String> = catalog.take_cleanup().into_iter().collect();
        (labels, device_view(&st, &catalog), left)
    };
    left.extend(close_webviews(app, labels));
    #[cfg(native_stack)]
    st.routes.jobs.revoke(id);
    #[cfg(native_stack)]
    if stop_tool {
        st.programs.stop(id);
    }
    #[cfg(not(native_stack))]
    let _ = stop_tool;
    let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-device", ());
    if left.is_empty() {
        Ok(view)
    } else {
        Err(format!("{id} was changed, but {}", left.join("; ")))
    }
}

fn device_commit(app: &AppHandle, c: device::Candidate) -> Result<device::View, String> {
    let id = c.id.clone();
    #[cfg(native_stack)]
    if app.state::<App>().device.lock().unwrap().swaps(
        &id,
        &c.release,
        &trust::TrustStore::current(),
    ) {
        return native_swap(app, &id, |catalog, roots| catalog.swap_update(c, roots));
    }
    device_changed(app, &id, |catalog| catalog.commit(c))
}

#[cfg(native_stack)]
fn native_swap(
    app: &AppHandle,
    id: &str,
    stage: impl FnOnce(&mut device::Catalog, &trust::TrustStore) -> Result<device::Swap, String>,
) -> Result<device::View, String> {
    let st = app.state::<App>();
    let roots = trust::TrustStore::current();
    let (swap, stops) = {
        let mut catalog = st.device.lock().unwrap();
        let swap = stage(&mut catalog, &roots)?;
        (swap, st.programs.stops(id))
    };
    let (from, to) = (
        swap.from_version().to_string(),
        swap.admitted().version().to_string(),
    );
    let stays = |e: String| format!("{e}; {id} {from} stays");
    let prepared = (|| {
        swap.verify()?;
        let mut action = swap.admitted().confirmation();
        action.what = format!(
            "Update native tool {id} from {from} to {to}; {from} serves until {to} is ready. {}",
            action.what
        );
        let headline = swap.admitted().update_headline(&from);
        if swap.admitted().trust() != device::Trust::Bundled
            && !ask_native(app, action, Some(headline), id)?
        {
            return Err("the update was cancelled".to_string());
        }
        swap.verify()?;
        st.device.lock().unwrap().swap_current(&swap, &roots)?;
        std::thread::scope(|s| {
            std::thread::Builder::new()
                .name("pluxy-prog-swap".into())
                .spawn_scoped(s, || st.programs.prepare(swap.admitted(), stops))
                .map_err(|e| e.to_string())?
                .join()
                .map_err(|_| "the swap's thread failed".to_string())?
                .map_err(|e| e.user_message())
        })
    })();
    let prepared = match prepared {
        Ok(p) => p,
        Err(e) => {
            st.device.lock().unwrap().end_swap(swap);
            return Err(stays(e));
        }
    };
    device_changed_as(
        app,
        id,
        |catalog| {
            catalog.commit_swap(swap, &roots).map_err(stays)?;
            if st.programs.switch(prepared).is_err() {
                st.programs.stop(id);
            }
            Ok(())
        },
        false,
    )
}

#[cfg(native_stack)]
fn ask_native(
    app: &AppHandle,
    what: confirmation::Action,
    headline: Option<confirmation::Words>,
    id: &str,
) -> Result<bool, String> {
    let st = app.state::<App>();
    let action = {
        let mut c = st.confirmations.lock().unwrap();
        let mut prepared = c.prepare_main(what)?;
        if let Some(h) = headline {
            prepared.set_words(h);
        }
        c.queue(prepared)?
    };
    confirmation::request(app, action.clone())?;
    let deadline = std::time::Instant::now() + confirmation::WAIT;
    let outcome = loop {
        if let Some(r) = st.confirmations.lock().unwrap().take_result(&action) {
            break r;
        }
        if std::time::Instant::now() > deadline {
            return Err(format!("the native confirmation for {id} expired"));
        }
        std::thread::sleep(std::time::Duration::from_millis(100));
    };
    let Some(token) = outcome? else {
        return Ok(false);
    };
    st.confirmations.lock().unwrap().consume(&action, &token)?;
    Ok(true)
}

#[tauri::command]
async fn device_install(
    webview: Webview,
    registry: String,
    id: String,
    version: Option<String>,
) -> Result<device::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        let dirs = app.state::<App>().device_dirs.clone();
        let c = device::stage_from_registry(
            &dirs,
            &trust::TrustStore::current(),
            &registry,
            &id,
            version.as_deref(),
        )?;
        device_commit(&app, c)
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn device_install_wsl(
    webview: Webview,
    package: String,
    platform: String,
) -> Result<device::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || install_wsl(&app, &package, &platform))
        .await
        .map_err(|e| e.to_string())?
}

#[cfg(native_stack)]
fn install_wsl(app: &AppHandle, id: &str, platform: &str) -> Result<device::View, String> {
    let st = app.state::<App>();
    let roots = trust::TrustStore::current();
    let target = st
        .device
        .lock()
        .unwrap()
        .linux_target(id, platform, &roots)?;
    let c = device::stage_linux(&st.device_dirs, &roots, &target)?;
    let nothing = format!("nothing of {id}'s Linux build for {platform} was installed");
    match ask_native(app, c.confirmation(), Some(c.words()), id) {
        Ok(true) => {}
        Ok(false) => return Err(format!("the install was cancelled; {nothing}")),
        Err(e) => return Err(format!("{e}; {nothing}")),
    }
    let (view, left) = {
        let mut catalog = st.device.lock().unwrap();
        catalog.commit_linux(c, &roots)?;
        (device_view(&st, &catalog), catalog.take_cleanup())
    };
    st.programs.stop_wsl(id);
    let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-device", ());
    match left {
        None => Ok(view),
        Some(left) => Err(format!(
            "{id}'s Linux build for {platform} was installed, but {left}"
        )),
    }
}

#[cfg(not(native_stack))]
fn install_wsl(_app: &AppHandle, id: &str, _platform: &str) -> Result<device::View, String> {
    Err(format!(
        "{id} is a native tool; native tools run on Linux, Windows and macOS only"
    ))
}

pub const CHOOSER: &str = "Install an add-on on this computer";

#[cfg(target_os = "linux")]
fn choose_archive(app: &AppHandle) -> Result<Option<std::path::PathBuf>, String> {
    let (tx, rx) = std::sync::mpsc::channel();
    app.run_on_main_thread(move || {
        use gtk::prelude::*;
        let d = gtk::FileChooserDialog::with_buttons(
            Some(CHOOSER),
            None::<&gtk::Window>,
            gtk::FileChooserAction::Open,
            &[
                ("_Cancel", gtk::ResponseType::Cancel),
                ("_Open", gtk::ResponseType::Accept),
            ],
        );
        d.set_default_response(gtk::ResponseType::Accept);
        d.set_local_only(true);
        d.set_modal(true);
        let f = gtk::FileFilter::new();
        f.set_name(Some("Add-on packages (.tar.gz)"));
        f.add_pattern("*.tar.gz");
        f.add_pattern("*.tgz");
        d.add_filter(f);
        let done = std::cell::Cell::new(false);
        d.connect_response(move |d, r| {
            if done.replace(true) {
                return;
            }
            let chosen = (r == gtk::ResponseType::Accept)
                .then(|| d.filename())
                .flatten();
            let _ = tx.send(chosen);
            d.hide();
            unsafe {
                d.destroy();
            }
        });
        d.show_all();
    })
    .map_err(|e| e.to_string())?;
    rx.recv().map_err(|_| "the file chooser closed".to_string())
}

#[tauri::command]
#[cfg_attr(
    not(target_os = "linux"),
    allow(
        unreachable_code,
        unused_variables,
        unused_assignments,
        clippy::diverging_sub_expression
    )
)]
async fn device_install_file(webview: Webview) -> Result<device::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(target_os = "linux")]
        let path = choose_archive(&app)?.ok_or("no file chosen")?;
        #[cfg(not(target_os = "linux"))]
        let path: std::path::PathBuf =
            return Err("installing from a file is supported on Linux only".into());
        let name = path
            .file_name()
            .map(|n| n.to_string_lossy().into_owned())
            .unwrap_or_default();
        let bytes = device::read_archive(&path)?;
        let dirs = app.state::<App>().device_dirs.clone();
        let c = device::stage(
            &dirs,
            &bytes,
            device::Source {
                kind: "local".into(),
                name,
                index: None,
            },
            None,
            &trust::TrustStore::current(),
        )?;
        device_commit(&app, c)
    })
    .await
    .map_err(|e| e.to_string())?
}

fn device_change(
    webview: &Webview,
    id: &str,
    f: impl FnOnce(&mut device::Catalog) -> Result<(), String>,
) -> Result<device::View, String> {
    trusted(webview)?;
    device_changed(webview.app_handle(), id, f)
}

#[tauri::command]
async fn device_enable(
    webview: Webview,
    id: String,
    enabled: bool,
) -> Result<device::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        let native = enabled
            && app
                .state::<App>()
                .device
                .lock()
                .unwrap()
                .get(&id)
                .is_some_and(|p| p.active.tier == "native");
        if native {
            return native_enable(&app, &id);
        }
        #[cfg(native_stack)]
        if !enabled {
            launcher::confirm_runtimes(&app, &id, "Disable")?;
        }
        device_changed(&app, &id, |c| {
            c.set_enabled(&id, enabled, &trust::TrustStore::current())
        })
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg(native_stack)]
fn native_enable(app: &AppHandle, id: &str) -> Result<device::View, String> {
    let st = app.state::<App>();
    let candidate =
        device::native_candidate_unlocked(&st.device, id, &trust::TrustStore::current())?;
    if candidate.trust() != device::Trust::Bundled {
        match ask_native(
            app,
            candidate.confirmation(),
            Some(candidate.enable_headline()),
            id,
        ) {
            Ok(true) => {}
            Ok(false) => return Err(format!("native enable cancelled; {id} stays disabled")),
            Err(e) => return Err(format!("{e}; {id} stays disabled")),
        }
    }
    let now = device::native_candidate_unlocked(&st.device, id, &trust::TrustStore::current())?;
    if now != candidate {
        return Err(format!(
            "{id} changed while it was being confirmed; enable it again"
        ));
    }
    device_changed(app, id, |c| {
        c.admit_checked(&candidate, &trust::TrustStore::current())
    })
}

#[cfg(not(native_stack))]
fn native_enable(_app: &AppHandle, id: &str) -> Result<device::View, String> {
    Err(format!(
        "{id} is a native tool; native tools run on Linux, Windows and macOS only"
    ))
}

#[tauri::command]
async fn device_imports(
    webview: Webview,
    id: String,
    allowed: bool,
) -> Result<device::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(native_stack)]
        {
            let st = app.state::<App>();
            let roots = trust::TrustStore::current();
            if allowed {
                let (consent, action, words) = {
                    let c = st.device.lock().unwrap();
                    let consent = c.consent_candidate(&id, &roots)?;
                    let action = c.consent_confirmation(&id, &consent, &roots)?;
                    let words = c.consent_words(&id, &consent, &roots)?;
                    (consent, action, words)
                };
                let action = {
                    let mut c = st.confirmations.lock().unwrap();
                    let mut prepared = c.prepare_main(action)?;
                    prepared.set_words(words);
                    c.queue(prepared)?
                };
                confirmation::request(&app, action.clone())?;
                route::confirmed(&app, &action, &program::Cancel::default())
                    .map_err(|e| format!("{e}; {id}'s native imports stay as they were"))?;
                st.device
                    .lock()
                    .unwrap()
                    .allow_imports(&id, &consent, &roots)?;
            } else {
                st.device.lock().unwrap().revoke_imports(&id)?;
                st.routes.revoked(&id);
            }
            let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-device", ());
            let view = st.device.lock().unwrap().view(&roots);
            Ok(view)
        }
        #[cfg(not(native_stack))]
        {
            let _ = (app, allowed);
            Err(format!(
                "{id}: native imports are supported on Linux, Windows and macOS only"
            ))
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn device_remove(webview: Webview, id: String) -> Result<device::View, String> {
    trusted(&webview)?;
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(native_stack)]
        launcher::confirm_runtimes(webview.app_handle(), &id, "Remove")?;
        let view = device_change(&webview, &id, |c| c.remove(&id));
        #[cfg(unix)]
        if webview
            .state::<App>()
            .device
            .lock()
            .unwrap()
            .get(&id)
            .is_none()
        {
            let st = webview.state::<App>();
            let removed = st.access.lock().unwrap().remove_package(&id);
            st.access_done.notify_all();
            removed.map_err(|e| format!("{id} was removed, but its grants could not be: {e}"))?;
        }
        view
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg(target_os = "linux")]
fn access_confirm(
    app: &AppHandle,
    action: confirmation::Action,
) -> Result<Option<confirmation::Authorized>, String> {
    let st = app.state::<App>();
    let id = {
        let mut c = st.confirmations.lock().unwrap();
        let p = c.prepare_main(action)?;
        c.queue(p)?
    };
    confirmation::request(app, id.clone())?;
    let deadline = std::time::Instant::now() + confirmation::WAIT;
    loop {
        let result = st.confirmations.lock().unwrap().take_result(&id);
        match result {
            Some(Ok(Some(token))) => {
                return st
                    .confirmations
                    .lock()
                    .unwrap()
                    .consume(&id, &token)
                    .map(Some)
            }
            Some(Ok(None)) => return Ok(None),
            Some(Err(e)) => return Err(e),
            None if std::time::Instant::now() > deadline => {
                return Err("the native confirmation did not answer".into())
            }
            None => std::thread::sleep(std::time::Duration::from_millis(100)),
        }
    }
}

#[cfg(target_os = "linux")]
fn access_choose(
    app: &AppHandle,
    title: String,
    folder: bool,
) -> Result<Option<std::path::PathBuf>, String> {
    let (tx, rx) = std::sync::mpsc::channel();
    app.run_on_main_thread(move || {
        use gtk::prelude::*;
        let d = gtk::FileChooserNative::new(
            Some(&title),
            None::<&gtk::Window>,
            if folder {
                gtk::FileChooserAction::SelectFolder
            } else {
                gtk::FileChooserAction::Open
            },
            Some("_Choose"),
            Some("_Cancel"),
        );
        d.set_modal(true);
        d.set_local_only(true);
        let keep = std::rc::Rc::new(std::cell::RefCell::new(Some(d.clone())));
        d.connect_response(move |d, r| {
            let Some(_kept) = keep.borrow_mut().take() else {
                return;
            };
            let chosen = (r == gtk::ResponseType::Accept)
                .then(|| d.filename())
                .flatten();
            let _ = tx.send(chosen);
        });
        d.show();
    })
    .map_err(|e| e.to_string())?;
    rx.recv().map_err(|_| "the file chooser closed".to_string())
}

#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
fn access_facts(app: &AppHandle, id: &str) -> Result<access::Facts, String> {
    app.state::<App>()
        .device
        .lock()
        .unwrap()
        .facts(id, &trust::TrustStore::current())
        .ok_or_else(|| format!("{id} is not installed on this device"))
}

#[cfg(unix)]
fn grant_view(g: &access::Grant) -> Value {
    serde_json::json!({
        "id": g.id,
        "package": g.package,
        "resource": g.resource,
        "kind": g.kind,
        "operations": g.operations,
        "selected": g.selected,
        "target": g.target,
        "sha256": g.sha256,
        "session_only": g.session_only,
        "changed": g.changed,
        "granted_at": g.granted_at,
    })
}

#[tauri::command]
fn access_list(webview: Webview) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(unix)]
    {
        let a = webview.state::<App>();
        let a = a.access.lock().unwrap();
        Ok(serde_json::json!({
            "signers": a.signers(),
            "grants": a.grants().map(grant_view).collect::<Vec<_>>(),
            "warning": a.warning,
        }))
    }
    #[cfg(not(unix))]
    {
        Err("Access is supported on Linux only".into())
    }
}

#[tauri::command]
async fn access_signer(webview: Webview, id: String) -> Result<Value, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(target_os = "linux")]
        {
            let f = access_facts(&app, &id)?;
            let s = f
                .signed
                .clone()
                .ok_or_else(|| format!("{id} is not signed: there is no signer to approve"))?;
            if f.source.as_deref() != Some(s.source.as_str()) {
                return Err(format!("{id}: its signature names another source"));
            }
            if app.state::<App>().access.lock().unwrap().approved(&s) {
                return Ok(serde_json::json!({"outcome": "approved"}));
            }
            let action = access::confirmation(
                &f,
                format!(
                    "Approve signer {} key {} for packages from {}.\nPublic key (Ed25519): {}\nPackages this key signs from this source may then ask you for files and folders; each grant still asks you. A signature says who signed a package, not that it is safe.",
                    s.publisher, s.key_id, s.source, s.public_key
                ),
                vec![],
            );
            if access_confirm(&app, action)?.is_none() {
                return Ok(serde_json::json!({"outcome": "cancelled"}));
            }
            if access_facts(&app, &id)?.signed.as_ref() != Some(&s) {
                return Err(format!("{id} changed during review; approve its signer again"));
            }
            app.state::<App>().access.lock().unwrap().approve(&s)?;
            let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-device", ());
            Ok(serde_json::json!({"outcome": "approved"}))
        }
        #[cfg(not(target_os = "linux"))]
        {
            let _ = (app, id);
            Err("Access is supported on Linux only".into())
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn access_grant(webview: Webview, id: String, resource: String) -> Result<Value, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(target_os = "linux")]
        {
            let f = access_facts(&app, &id)?;
            let d = app.state::<App>().access.lock().unwrap().may_grant(&f, &resource)?;
            let folder = d.kind == "subtree";
            let title = format!(
                "Choose a {} for {id}: {resource}",
                if folder { "folder" } else { "file" }
            );
            let Some(path) = access_choose(&app, title, folder)? else {
                return Ok(serde_json::json!({"outcome": "cancelled"}));
            };
            let own = app.state::<App>().access.lock().unwrap().own();
            let r = access::resolve(&path, &d.kind, &own)?;
            let ops: Vec<&str> = d
                .operations
                .iter()
                .map(String::as_str)
                .filter(|o| access::supported(&d.kind, o))
                .collect();
            let what = format!(
                "Grant {id} {} its resource {resource} ({}).\nChosen: {}\nRead from: {}{}\nIts pages can read {} and send what they read anywhere they can reach. You can revoke this on the Device extensions page.",
                ops.join(" and "),
                d.kind,
                r.selected.display(),
                r.target.display(),
                if r.portal {
                    "\nThe document portal offers this file: the grant lasts until the app quits."
                } else {
                    ""
                },
                if folder { "everything in this folder" } else { "this file" },
            );
            let action = access::confirmation(&f, what, vec![path.clone()]);
            if access_confirm(&app, action)?.is_none() {
                return Ok(serde_json::json!({"outcome": "cancelled"}));
            }
            let st = app.state::<App>();
            let catalog = st.device.lock().unwrap();
            let now = catalog
                .facts(&id, &trust::TrustStore::current())
                .ok_or_else(|| format!("{id} is not installed on this device"))?;
            if now.sha256 != f.sha256 || now.signed != f.signed || now.source != f.source {
                return Err(format!("{id} changed during review; grant it again"));
            }
            if access::resolve(&path, &d.kind, &own)? != r {
                return Err("the chosen file changed during review; grant it again".into());
            }
            let g = st.access.lock().unwrap().add(&now, &d, &r)?;
            drop(catalog);
            let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-device", ());
            Ok(serde_json::json!({"outcome": "granted", "grant": grant_view(&g)}))
        }
        #[cfg(not(target_os = "linux"))]
        {
            let _ = (app, id, resource);
            Err("Access is supported on Linux only".into())
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[tauri::command]
async fn access_revoke(webview: Webview, grant: String) -> Result<Value, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(unix)]
        {
            let st = app.state::<App>();
            let mut a = st.access.lock().unwrap();
            let finished = a.revoke(&grant)?;
            let deadline = std::time::Instant::now() + std::time::Duration::from_secs(30);
            while a.in_flight(&grant) > 0 {
                let left = deadline.saturating_duration_since(std::time::Instant::now());
                if left.is_zero() {
                    return Err(format!(
                        "revoked; {} reads under it have not finished yet",
                        a.in_flight(&grant)
                    ));
                }
                a = st.access_done.wait_timeout(a, left).unwrap().0;
            }
            drop(a);
            let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-device", ());
            Ok(serde_json::json!({"finished": finished}))
        }
        #[cfg(not(unix))]
        {
            let _ = (app, grant);
            Err("Access is supported on Linux only".into())
        }
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg(all(unix, feature = "native-test"))]
fn access_hold() {
    let Ok(hold) = std::env::var("PLUXY_APP_TEST_ACCESS_HOLD") else {
        return;
    };
    let hold = std::path::PathBuf::from(hold);
    if !hold.exists() {
        return;
    }
    let _ = std::fs::write(hold.with_extension("held"), "");
    let until = std::time::Instant::now() + std::time::Duration::from_secs(30);
    while hold.exists() && std::time::Instant::now() < until {
        std::thread::sleep(std::time::Duration::from_millis(50));
    }
}

#[cfg(unix)]
fn access_call(app: AppHandle, label: String, generation: String, data: Value) {
    std::thread::spawn(move || {
        let id = data["id"].as_str().unwrap_or_default().to_string();
        let method = data["method"].as_str().unwrap_or_default().to_string();
        let st = app.state::<App>();
        let binding = st.pages.lock().unwrap().get(&label).cloned();
        let mut begun = None;
        let result = (|| -> Result<Value, access::Denial> {
            let (package, digest) = binding
                .and_then(|b| b.device_release())
                .ok_or(access::Denial::NotGranted)?;
            let facts = st
                .device
                .lock()
                .unwrap()
                .facts(&package, &trust::TrustStore::current())
                .ok_or(access::Denial::NotGranted)?;
            if method == "resources.status" {
                return Ok(st.access.lock().unwrap().status(&facts, &digest));
            }
            let b = begun.insert(st.access.lock().unwrap().begin(
                &facts,
                &digest,
                &method,
                &data["params"],
            )?);
            let (r, opened) = access::run(b);
            #[cfg(feature = "native-test")]
            access_hold();
            st.access.lock().unwrap().finish(b, r, opened)
        })();
        let data = match result {
            Ok(v) => serde_json::json!({"v": 0, "id": id, "result": v}),
            Err(d) => {
                serde_json::json!({"v": 0, "id": id, "error": {"code": d.code(), "message": d.message()}})
            }
        };
        let _ = deliver_page(
            &app,
            &label,
            &generation,
            serde_json::json!({"type": "message", "data": data}),
        );
        if let Some(b) = begun {
            st.access.lock().unwrap().delivered(&b);
            st.access_done.notify_all();
        }
    });
}

#[tauri::command]
async fn device_rollback(webview: Webview, id: String) -> Result<device::View, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    tauri::async_runtime::spawn_blocking(move || {
        #[cfg(native_stack)]
        {
            let swaps = {
                let st = app.state::<App>();
                let c = st.device.lock().unwrap();
                c.get(&id)
                    .and_then(|p| p.last_good.as_ref())
                    .is_some_and(|r| c.swaps(&id, r, &trust::TrustStore::current()))
            };
            if swaps {
                return native_swap(&app, &id, |c, roots| c.swap_rollback(&id, roots));
            }
        }
        device_changed(&app, &id, |c| c.rollback(&id))
    })
    .await
    .map_err(|e| e.to_string())?
}

#[cfg(native_stack)]
fn program_resolver(app: AppHandle) -> program::Resolve {
    Box::new(move |instance| {
        let st = app.state::<App>();
        let roots = trust::TrustStore::current();
        match &instance.environment {
            environments::Environment::Local => {
                device::admitted_unlocked(&st.device, &instance.package, &roots)
                    .map(|a| program::Spec::from(&a))
            }
            env => {
                let record = st
                    .environments
                    .lock()
                    .unwrap()
                    .get(env)
                    .cloned()
                    .ok_or_else(|| {
                        format!("{} is not an environment this app knows", instance.name())
                    })?;
                let a = device::admitted_linux_unlocked(
                    &st.device,
                    &instance.package,
                    &record.platform(),
                    &roots,
                )?;
                Ok(program::Spec::in_wsl(&a, record))
            }
        }
    })
}

#[tauri::command]
async fn program_call(
    webview: Webview,
    package: String,
    op: String,
    input: Value,
    ticket: Option<String>,
    environment: Option<Value>,
) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let instance = environments::Instance {
            package,
            environment: environments::Environment::from_window(environment.as_ref())?,
        };
        let app = webview.app_handle().clone();
        let call = app
            .state::<App>()
            .programs
            .begin_call(ticket.as_deref())
            .map_err(|e| e.user_message())?;
        tauri::async_runtime::spawn_blocking(move || {
            std::thread::Builder::new()
                .name("pluxy-prog-call".into())
                .spawn(move || {
                    route::call_main_in(&app, call, &instance, &op, input, None, None)
                        .map(|(v, _)| v)
                        .map_err(|e| e.user_message())
                })
                .map_err(|e| e.to_string())?
                .join()
                .map_err(|_| "the call's thread failed".to_string())?
        })
        .await
        .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = (package, op, input, ticket, environment);
        Err("native tools run on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
fn program_cancel(webview: Webview, ticket: String) -> Result<(), String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        webview.state::<App>().programs.cancel(&ticket)
    }
    #[cfg(not(native_stack))]
    {
        let _ = ticket;
        Err("native tools run on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
fn program_status(
    webview: Webview,
    package: String,
    environment: Option<Value>,
) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let st = webview.state::<App>();
        let instance = environments::Instance {
            package: package.clone(),
            environment: environments::Environment::from_window(environment.as_ref())?,
        };
        let mut status =
            serde_json::to_value(st.programs.status_in(&instance)).map_err(|e| e.to_string())?;
        match st.vault.journals_in(&instance) {
            Ok(j) => status["journals"] = serde_json::to_value(j).map_err(|e| e.to_string())?,
            Err(e) => status["journals_error"] = Value::from(e),
        }
        status["runtimes"] = if instance.environment.is_local() {
            Value::from(st.runtimes.list(&package))
        } else {
            Value::Array(Vec::new())
        };
        #[cfg(feature = "native-test")]
        {
            status["test_frames"] = program::test_frames(&package);
        }
        Ok(status)
    }
    #[cfg(not(native_stack))]
    {
        let _ = (package, environment);
        Err("native tools run on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
fn environments_get(webview: Webview) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let st = webview.state::<App>();
        let e = st.environments.lock().unwrap();
        Ok(serde_json::json!({"available": cfg!(windows), "environments": e.all()}))
    }
    #[cfg(not(native_stack))]
    {
        Ok(serde_json::json!({"available": false, "environments": []}))
    }
}

#[tauri::command]
async fn environment_add(webview: Webview, distro: String, user: String) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        environments::Environment::wsl(&distro, &user)?;
        let app = webview.app_handle().clone();
        let call = app
            .state::<App>()
            .programs
            .begin_call(None)
            .map_err(|e| e.user_message())?;
        tauri::async_runtime::spawn_blocking(move || {
            std::thread::Builder::new()
                .name("pluxy-prog-call".into())
                .spawn(move || {
                    let input = serde_json::json!({"distro": distro, "user": user});
                    let out = route::call_main(
                        &app,
                        call,
                        environments::WSL_PACKAGE,
                        "check",
                        input,
                        None,
                    )
                    .map_err(|e| e.user_message())?;
                    let r = environments::Record::from_check(
                        &distro,
                        &user,
                        &out,
                        environments::now(),
                    )?;
                    app.state::<App>()
                        .environments
                        .lock()
                        .unwrap()
                        .put(r.clone())?;
                    serde_json::to_value(r).map_err(|e| e.to_string())
                })
                .map_err(|e| e.to_string())?
                .join()
                .map_err(|_| "the call's thread failed".to_string())?
        })
        .await
        .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = (distro, user);
        Err("WSL runs on Windows only".into())
    }
}

#[tauri::command]
fn environment_remove(webview: Webview, distro: String, user: String) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let env = environments::Environment::wsl(&distro, &user)?;
        let st = webview.state::<App>();
        let removed = st.environments.lock().unwrap().remove(&env)?;
        st.programs.stop_in(&env);
        launcher::forget_environment(webview.app_handle(), &env)?;
        Ok(serde_json::json!({"removed": removed}))
    }
    #[cfg(not(native_stack))]
    {
        let _ = (distro, user);
        Err("WSL runs on Windows only".into())
    }
}

#[tauri::command]
async fn launcher_state(webview: Webview) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        tauri::async_runtime::spawn_blocking(move || Ok(launcher::state(&app)))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        Err("the launcher runs on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn launcher_terminals(webview: Webview) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        tauri::async_runtime::spawn_blocking(move || launcher::terminals(&app))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        Err("the launcher runs on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn launcher_launch(
    webview: Webview,
    launch: Value,
    environment: Option<Value>,
) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        let env = environments::Environment::from_window(environment.as_ref())?;
        tauri::async_runtime::spawn_blocking(move || launcher::launch(&app, &launch, &env))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = (launch, environment);
        Err("the launcher runs on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn launcher_start(webview: Webview, id: String) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        let gesture = confirmation::Gesture::main_window();
        tauri::async_runtime::spawn_blocking(move || launcher::start(&app, &id, gesture))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = id;
        Err("the launcher runs on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn launcher_forget(webview: Webview, id: String) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        tauri::async_runtime::spawn_blocking(move || launcher::forget(&app, &id))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = id;
        Err("the launcher runs on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn launcher_settings(webview: Webview, notice: bool) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        tauri::async_runtime::spawn_blocking(move || launcher::settings(&app, notice))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = notice;
        Err("the launcher runs on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn vault_secret_add(webview: Webview, label: String) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        if app
            .state::<App>()
            .key_entry_open
            .swap(true, Ordering::SeqCst)
        {
            return Err("native key entry is already open".into());
        }
        tauri::async_runtime::spawn_blocking(move || {
            let st = app.state::<App>();
            struct Open<'a>(&'a std::sync::atomic::AtomicBool);
            impl Drop for Open<'_> {
                fn drop(&mut self) {
                    self.0.store(false, Ordering::SeqCst);
                }
            }
            let open = Open(&st.key_entry_open);
            let input = key_entry::request_as(
                &app,
                "pluxy secret",
                format!(
                    "The secret to keep in this device's vault as \"{label}\". Native tools get it only after you confirm each use."
                ),
                false,
                false,
            );
            drop(open);
            match input {
                Ok(Some(input)) => st
                    .vault
                    .add_secret(&label, input.key.as_str())
                    .map(|id| serde_json::json!({"id": id})),
                Ok(None) => Err("cancelled".into()),
                Err(e) => Err(e.into()),
            }
        })
        .await
        .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = label;
        Err("the vault's secrets are on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
fn vault_secrets(webview: Webview) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        Ok(serde_json::json!({"secrets": webview.state::<App>().vault.secrets()}))
    }
    #[cfg(not(native_stack))]
    {
        Err("the vault's secrets are on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
fn vault_secret_remove(webview: Webview, id: String) -> Result<(), String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        webview.state::<App>().vault.remove_secret(&id)
    }
    #[cfg(not(native_stack))]
    {
        let _ = id;
        Err("the vault's secrets are on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn client_key_capture(
    webview: Webview,
    label: String,
    client: String,
) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        tauri::async_runtime::spawn_blocking(move || client_keys::capture(&app, &label, &client))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = (label, client);
        Err("the vault's secrets are on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn client_key_enter(
    webview: Webview,
    label: String,
    client: String,
) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        tauri::async_runtime::spawn_blocking(move || client_keys::enter(&app, &label, &client))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = (label, client);
        Err("the vault's secrets are on Linux, Windows and macOS only".into())
    }
}

#[tauri::command]
async fn core_alias_create(
    webview: Webview,
    model: String,
    alias: String,
) -> Result<Value, String> {
    trusted(&webview)?;
    #[cfg(native_stack)]
    {
        let app = webview.app_handle().clone();
        tauri::async_runtime::spawn_blocking(move || core_aliases::create(&app, &model, &alias))
            .await
            .map_err(|e| e.to_string())?
    }
    #[cfg(not(native_stack))]
    {
        let _ = (model, alias);
        Err("native confirmations are supported on Linux, Windows and macOS only".into())
    }
}

fn asset_scheme(
    ctx: tauri::UriSchemeContext<'_, Wry>,
    request: tauri::http::Request<Vec<u8>>,
    responder: tauri::UriSchemeResponder,
) {
    let app = ctx.app_handle().clone();
    let label = ctx.webview_label().to_string();
    let path = request.uri().path().to_string();
    let asset = (request.method() == "GET")
        .then(|| {
            let folder = app
                .state::<App>()
                .pages
                .lock()
                .unwrap()
                .get(&label)
                .and_then(|b| b.device.clone())?;
            let (id, digest, file) = device::asset_request(&folder, &path)?;
            app.state::<App>()
                .device
                .lock()
                .unwrap()
                .asset_file(&id, &digest, &file)
        })
        .flatten();
    let job = AssetJob {
        asset,
        label,
        path,
        responder,
    };
    if let Err(TrySendError::Full(job) | TrySendError::Disconnected(job)) =
        asset_queue().try_send(job)
    {
        respond_asset(job, 503, None);
    }
}

const ASSET_QUEUE: usize = 1024;
const ASSET_READERS: usize = 2;

struct AssetJob {
    asset: Option<device::Asset>,
    label: String,
    path: String,
    responder: tauri::UriSchemeResponder,
}

fn asset_queue() -> &'static SyncSender<AssetJob> {
    static QUEUE: OnceLock<SyncSender<AssetJob>> = OnceLock::new();
    QUEUE.get_or_init(|| {
        let (tx, rx) = sync_channel::<AssetJob>(ASSET_QUEUE);
        let rx = std::sync::Arc::new(Mutex::new(rx));
        for _ in 0..ASSET_READERS {
            let rx = rx.clone();
            std::thread::spawn(move || loop {
                let job = rx.lock().unwrap_or_else(|e| e.into_inner()).recv();
                let Ok(mut job) = job else { return };
                let found = job.asset.take().and_then(|a| Some((a.read()?, a.kind)));
                let status = if found.is_some() { 200 } else { 404 };
                respond_asset(job, status, found);
            });
        }
        tx
    })
}

fn asset_csp(s: &str) -> String {
    format!("sandbox allow-scripts; default-src 'none'; script-src {s}; style-src {s}; img-src {s} data: blob:; font-src {s} data:; media-src {s} data: blob:; connect-src 'none'; frame-src 'none'; worker-src 'none'; manifest-src 'none'; form-action 'none'; base-uri 'none'")
}

fn respond_asset(job: AssetJob, status: u16, found: Option<(Vec<u8>, &'static str)>) {
    #[cfg(feature = "native-test")]
    native_test::log(
        "asset",
        serde_json::json!({"label": job.label, "path": job.path, "status": status}),
    );
    #[cfg(not(feature = "native-test"))]
    let _ = (&job.label, &job.path);
    job.responder.respond(asset_response(status, found));
}

fn asset_response(status: u16, found: Option<(Vec<u8>, &'static str)>) -> Response<Vec<u8>> {
    let (body, kind) = found.unwrap_or((Vec::new(), "text/plain"));
    let csp = if status == 200 {
        asset_csp(&pages::asset_source(&device::asset_base()))
    } else {
        "sandbox; default-src 'none'".to_string()
    };
    Response::builder()
        .status(status)
        .header(header::CONTENT_TYPE, kind)
        .header("Content-Security-Policy", csp)
        .header("Access-Control-Allow-Origin", "*")
        .header(header::CACHE_CONTROL, "no-store")
        .header("X-Content-Type-Options", "nosniff")
        .header("Referrer-Policy", "no-referrer")
        .body(body)
        .expect("a response")
}

fn page_scheme(
    ctx: tauri::UriSchemeContext<'_, Wry>,
    request: tauri::http::Request<Vec<u8>>,
    responder: tauri::UriSchemeResponder,
) {
    let app = ctx.app_handle().clone();
    let label = ctx.webview_label().to_string();
    let (served, msg) = {
        let st = app.state::<App>();
        let mut pages = st.pages.lock().unwrap();
        pages::serve(
            &mut pages,
            &label,
            request.method().as_str(),
            request.uri().path(),
            request.body(),
        )
    };
    #[cfg(feature = "native-test")]
    native_test::ingress_count(
        request.method().as_str(),
        request.uri().path(),
        served.status,
        request.uri().query(),
    );
    let msg = msg.and_then(|m| {
        if m.kind != "call" || m.data["method"] != "native.call" {
            return Some(m);
        }
        let id = m.data["id"].as_str().unwrap_or_default().to_string();
        let app = app.clone();
        let spawned = std::thread::Builder::new()
            .name("pluxy-page-call".into())
            .spawn(move || {
                #[cfg(native_stack)]
                route::call_page(&app, &m.label, &m.generation, &id, &m.data["params"]);
                #[cfg(not(native_stack))]
                let _ = deliver_page(
                    &app,
                    &m.label,
                    &m.generation,
                    serde_json::json!({"type": "message", "data": {"v": 0, "id": id,
                        "error": {"code": "unavailable", "message": "native tools run on Linux, Windows and macOS only"}}}),
                );
            });
        if let Err(e) = spawned {
            eprintln!("pluxy-app: a page's native call: {e}");
        }
        None
    });
    if let Some(m) = msg {
        #[cfg(all(
            any(target_os = "linux", windows, target_os = "macos"),
            feature = "native-test"
        ))]
        if m.kind == "call" && m.data.get("id").and_then(Value::as_str) == Some("spoof-confirm") {
            confirmation::native::PAGE_CLAIMS.fetch_add(1, Ordering::SeqCst);
        }
        let access = m.kind == "call"
            && m.data["method"]
                .as_str()
                .is_some_and(|x| x.starts_with("resources."));
        if access {
            #[cfg(unix)]
            access_call(app.clone(), m.label, m.generation, m.data);
            #[cfg(not(unix))]
            {
                let d = serde_json::json!({"v": 0, "id": m.data["id"], "error": {"code": "unavailable", "message": "Access is supported on Linux only"}});
                let _ = deliver_page(
                    &app,
                    &m.label,
                    &m.generation,
                    serde_json::json!({"type": "message", "data": d}),
                );
            }
        } else {
            let result = app.emit_to(EventTarget::webview(MAIN), "pluxy-page", m);
            #[cfg(feature = "native-test")]
            if result.is_ok() {
                native_test::ingress_forwarded();
            }
            let _ = result;
        }
    }
    let resp = Response::builder()
        .status(served.status)
        .header(header::CONTENT_TYPE, served.kind)
        .header("Content-Security-Policy", served.csp)
        .header(header::CACHE_CONTROL, "no-store")
        .header("X-Content-Type-Options", "nosniff")
        .header("Referrer-Policy", "no-referrer")
        .body(served.body)
        .expect("a response");
    #[cfg(feature = "native-test")]
    let resp = {
        let mut resp = resp;
        resp.headers_mut().insert(
            "Access-Control-Allow-Origin",
            tauri::http::HeaderValue::from_static("*"),
        );
        resp
    };
    responder.respond(resp);
}

pub fn run() {
    #[cfg(native_stack)]
    spawn::capture();
    std::hint::black_box(&PLUXY_BUILD_RECEIPT);
    #[cfg(any(
        feature = "native-test",
        feature = "artifact-test-trust",
        feature = "local-build"
    ))]
    std::hint::black_box(&PLUXY_TEST_BUILD);
    if startup::refused_launch(!cfg!(feature = "local-build"), std::env::args_os()) {
        eprintln!("pluxy-app: {}: not opening at sign-in", startup::NO_SIGN_IN);
        return;
    }
    let context = tauri::generate_context!();
    let gate = trust::updater_gate(
        context.config(),
        std::path::Path::new(&std::env::var_os("HOME").unwrap_or_default()),
    );
    let builder = tauri::Builder::default();
    let builder = match &gate {
        Ok(key) => builder.plugin(tauri_plugin_updater::Builder::new().pubkey(key).build()),
        Err(_) => builder,
    };
    let updater_plugin = gate.map(|_| ());
    let app = builder
        .invoke_handler(tauri::generate_handler![
            startup_get,
            startup_set,
            background_get,
            background_set,
            connection_get,
            connection_set,
            core_start,
            core_stop,
            core_restart,
            core_call,
            core_upload,
            core_events_open,
            core_events_close,
            core_versions,
            core_install,
            core_rollback,
            core_adopt,
            key_entry,
            certificate_choose,
            management_key_rotate,
            sign_out,
            page_open,
            page_place,
            page_close,
            page_send,
            confirmation_request,
            confirmation_settings,
            appearance_set,
            updates::release_get,
            updates::release_check,
            updates::release_channel_set,
            updates::release_source_set,
            updates::release_notes_open,
            updates::release_notes_place,
            updates::release_notes_close,
            updates::release_notes_full,
            device_list,
            device_registries,
            device_install,
            device_install_file,
            device_install_wsl,
            device_enable,
            device_remove,
            device_rollback,
            device_page_open,
            access_list,
            access_signer,
            access_grant,
            access_revoke,
            device_imports,
            program_call,
            program_cancel,
            program_status,
            environments_get,
            environment_add,
            environment_remove,
            launcher_state,
            launcher_terminals,
            launcher_launch,
            launcher_start,
            launcher_forget,
            launcher_settings,
            vault_secret_add,
            vault_secrets,
            vault_secret_remove,
            client_key_capture,
            client_key_enter,
            core_alias_create,
            window_get,
            window_set,
            window_close,
            privacy_get,
            privacy_set,
            file_save,
            tailscale_status,
            tailscale_pluxy_machines,
            tailscale_action_preview,
            tailscale_action_run,
            share_get,
            share_set,
            updater::app_update_get,
            updater::app_update_start,
            updater::app_update_cancel,
            updater::app_update_rollback,
        ])
        .register_asynchronous_uri_scheme_protocol(pages::SCHEME, page_scheme)
        .register_uri_scheme_protocol(notes::SCHEME, updates::notes_scheme)
        .register_asynchronous_uri_scheme_protocol(device::ASSET_SCHEME, asset_scheme)
        .setup(move |app| {
            let instance =
                match instance::start(&app.path().app_data_dir()?.join("instance"), instance::WAIT)
                {
                    Ok(instance::Start::First(i)) => i,
                    Ok(instance::Start::Raised) => {
                        eprintln!("pluxy-app: already running; its window is shown");
                        std::process::exit(0);
                    }
                    Err(e) => {
                        eprintln!("pluxy-app: {e}");
                        std::process::exit(1);
                    }
                };
            let raise = app.handle().clone();
            if let Err(e) = instance.listen(&instance::socket_dirs(), move || raise_window(&raise))
            {
                eprintln!("pluxy-app: no way to raise this window from a later launch: {e}");
            }
            app.manage(instance);
            #[cfg(feature = "native-test")]
            native_test::updater_gate(app.handle());
            let config = app.path().app_config_dir()?;
            #[cfg(target_os = "macos")]
            let autostart_base = app.path().home_dir()?.join("Library");
            #[cfg(not(target_os = "macos"))]
            let autostart_base = app.path().config_dir()?;
            let startup_store = startup::Store::new(
                config.clone(),
                autostart_base,
                app.config().identifier.clone(),
            );
            let startup_store = if cfg!(feature = "local-build") {
                startup_store.without_sign_in()
            } else {
                startup_store
            };
            let preferences = startup_store.load();
            #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
            let confirmations =
                confirmation::Confirmations::open(config.join("remembered-launches.json"))?;
            #[cfg(native_stack)]
            let launcher_file = launcher::file(&config);
            #[cfg(native_stack)]
            let environments_file = config.join(environments::FILE);
            let release_settings = release::settings_path(&config);
            let device_dirs = device::Dirs {
                root: app.path().app_data_dir()?.join("device-packages"),
                registries: config.join("device-registries.json"),
                bundled: std::env::current_exe()
                    .ok()
                    .and_then(|exe| device::Bundled::place(&exe, &app.package_info().name))
                    .map(device::Bundled::stamped),
            };
            let safe_mode = std::env::args().skip(1).any(|a| a == "--safe-mode");
            let catalog = device::Catalog::open(
                device_dirs.clone(),
                safe_mode,
                &trust::TrustStore::current(),
            );
            if let Some(w) = &catalog.warning {
                eprintln!("pluxy-app: {w}");
            }
            #[cfg(unix)]
            let access_store = access::Store::open(
                &config,
                vec![
                    config.clone(),
                    app.path().app_data_dir()?,
                    vault::folder(app)?,
                    app.path().app_local_data_dir()?,
                    app.path().app_cache_dir()?,
                ],
            );
            #[cfg(unix)]
            if let Some(w) = &access_store.warning {
                eprintln!("pluxy-app: {w}");
            }
            #[cfg(not(windows))]
            let data = app.path().app_data_dir()?;
            #[cfg(windows)]
            let secrets = app.path().app_local_data_dir()?;
            #[cfg(not(windows))]
            let secrets = config.clone();
            #[cfg(windows)]
            let core = secrets.join("core");
            #[cfg(not(windows))]
            let core = data.join("core");
            #[cfg(windows)]
            let cores = secrets.join("cores");
            #[cfg(not(windows))]
            let cores = data.join("cores");
            let handle = app.handle().clone();
            let on_exit: managed::OnExit = std::sync::Arc::new(move || {
                let app = handle.clone();
                std::thread::spawn(move || {
                    if let Some(st) = app.try_state::<App>() {
                        let mut c = st.conn.grab();
                        let plan = c.core_exited();
                        let v = c.view();
                        drop(c);
                        show_status(&app, &v);
                        recovery::schedule(app.clone(), plan);
                    }
                    #[cfg(feature = "native-test")]
                    native_test::core_exit_seen();
                    let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-connection", ());
                });
            });
            let window_prefs = window::Store::open(config.join("window.json"));
            let emitter = app.handle().clone();
            let asker = app.handle().clone();
            let share = share::Share::new(
                window_prefs.prefs.share,
                share::Hooks {
                    find: Box::new(tailscale::Cli::find),
                    here: tailscale::Here::this(),
                    emit: Box::new(move || {
                        let _ = emitter.emit_to(EventTarget::webview(MAIN), "pluxy-share", ());
                    }),
                    answers: Box::new(move |target| {
                        let caller = asker.try_state::<App>().map(|st| st.conn.grab().caller());
                        share::answers_as_itself(caller.as_ref(), target)
                    }),
                },
                share::Timing::standard(),
            );
            let accepting = updater::accept(app.handle());
            let bundled = bundled_core::compiled().and_then(|m| {
                let exe = std::env::current_exe().ok()?;
                Some(bundled_core::Bundled {
                    manifest: m.clone(),
                    place: bundled_core::place(&exe, &app.package_info().name)?,
                    app_version: app.package_info().version.to_string(),
                })
            });
            let conn = Connection::open_waiting_for_keyring(
                Dirs {
                    config: secrets,
                    core,
                    cores,
                },
                Some(on_exit),
                preferences.start_core_on_launch,
                bundled,
                background::runner(),
                kept_key::system_keyring(&app.config().identifier),
            );
            #[cfg(feature = "native-test")]
            native_test::hold_for_early_exit();
            #[cfg(native_stack)]
            let vault = std::sync::Arc::new(vault::Vault::open(vault::folder(app)?));
            #[cfg(native_stack)]
            if let Some(w) = vault.broken() {
                eprintln!("pluxy-app: the vault is not used: {w}");
            }
            let pages_dir = app.path().app_cache_dir()?.join("pages");
            let _ = std::fs::remove_dir_all(&pages_dir);
            let notes_dir = app.path().app_cache_dir()?.join("notes");
            let _ = std::fs::remove_dir_all(&notes_dir);
            let releases = release::Releases::open(
                release_settings,
                app.path().app_cache_dir()?.join("release-feed.json"),
            );
            app.manage(App {
                startup: Mutex::new((startup_store, preferences)),
                conn: Shared::new(conn),
                core_change: Mutex::new(None),
                #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
                confirmations: Mutex::new(confirmations),
                pages_dir,
                pages: Mutex::new(Pages::default()),
                releases: Mutex::new(releases),
                notes: Mutex::new(notes::Notes::default()),
                notes_dir,
                closing: Mutex::new(Vec::new()),
                device: Mutex::new(catalog),
                device_dirs,
                #[cfg(unix)]
                access: Mutex::new(access_store),
                #[cfg(unix)]
                access_done: std::sync::Condvar::new(),
                #[cfg(native_stack)]
                programs: program::Host::new(
                    program_resolver(app.handle().clone()),
                    Default::default(),
                ),
                #[cfg(native_stack)]
                routes: route::Routes::default(),
                #[cfg(native_stack)]
                vault: std::sync::Arc::clone(&vault),
                #[cfg(native_stack)]
                runtimes: spawn::Runtimes::open(
                    Some(app.path().app_data_dir()?.join("runtimes.json")),
                    Box::new(client_keys::Launches(app.handle().clone())),
                ),
                #[cfg(native_stack)]
                launcher: Mutex::new(launcher::Launcher::open(launcher_file)),
                #[cfg(native_stack)]
                environments: Mutex::new(environments::Environments::open(environments_file)),
                status: Mutex::new(None),
                core_actions: Mutex::new(Vec::new()),
                quit_item: Mutex::new(None),
                shown: Mutex::new(Shown::default()),
                busy: AtomicBool::new(false),
                window: Mutex::new(window_prefs),
                appearance: Mutex::new(None),
                has_tray: AtomicBool::new(false),
                quitting: AtomicBool::new(false),
                key_entry_open: AtomicBool::new(false),
                key_entry_after: Mutex::new(None),
                held_key: conn::Held::default(),
                rotation_open: AtomicBool::new(false),
                updater: updater::State::new(updater_plugin.clone()),
                share,
            });
            let handle = app.handle().clone();
            #[cfg(native_stack)]
            handle
                .state::<App>()
                .programs
                .set_route(route::route(handle.clone()));
            #[cfg(native_stack)]
            handle
                .state::<App>()
                .programs
                .set_private(vault as std::sync::Arc<dyn program::Private>);
            #[cfg(native_stack)]
            handle
                .state::<App>()
                .programs
                .set_spawner(route::spawner(handle.clone()));
            #[cfg(target_os = "linux")]
            handle
                .state::<App>()
                .programs
                .set_saver(route::saver(handle.clone()));
            #[cfg(native_stack)]
            handle
                .state::<App>()
                .programs
                .set_tool_env(program::ToolEnv {
                    #[cfg(windows)]
                    home: std::env::home_dir().ok_or("the app has no home folder")?,
                    #[cfg(not(windows))]
                    home: app.path().home_dir()?,
                    #[cfg(windows)]
                    tools: app.path().app_local_data_dir()?.join("tools"),
                    #[cfg(not(windows))]
                    tools: app.path().app_data_dir()?.join("tools"),
                    system: program::ToolEnv::system(),
                });
            #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
            if let Some(message) = handle
                .state::<App>()
                .confirmations
                .lock()
                .unwrap()
                .startup_warning
                .take()
            {
                confirmation::ui_notice(&handle, message);
            }
            match build_tray(&handle) {
                Ok(()) => handle.state::<App>().has_tray.store(true, Ordering::SeqCst),
                Err(e) => eprintln!("pluxy-app: no tray icon: {e}"),
            }
            let (plan, v) = {
                let st = handle.state::<App>();
                let mut c = st.conn.grab();
                (c.core_exited(), c.view())
            };
            show_status(&handle, &v);
            recovery::schedule(handle.clone(), plan);
            if let Some(pid) = handle.state::<App>().conn.grab().core_pid() {
                eprintln!("pluxy-app: core started, pid {pid}");
            }
            let managed = handle.state::<App>().conn.grab().mode() == Some(Mode::Managed);
            let silent = startup::wants_silent(
                preferences,
                std::env::args_os().any(|a| a == "--autostart"),
                managed,
            );
            let usable_tray = silent
                && handle.state::<App>().has_tray.load(Ordering::SeqCst)
                && match startup::tray_host() {
                    Ok(()) => true,
                    Err(e) => {
                        eprintln!("pluxy-app: opening startup window: {e}");
                        false
                    }
                };
            if !silent || !usable_tray {
                open_window(&handle)?;
            } else {
                show_in_dock(&handle, false);
            }
            settle_kept_key_after_window(&handle);
            updater::accepted(&handle, accepting);
            updater::record_started_from(&handle);
            #[cfg(feature = "native-test")]
            native_test::start(handle);
            Ok(())
        })
        .on_window_event(|window, event| {
            if window.label() != WINDOW {
                return;
            }
            let app = window.app_handle();
            match event {
                WindowEvent::CloseRequested { api, .. }
                    if !app.state::<App>().quitting.load(Ordering::SeqCst) =>
                {
                    api.prevent_close();
                    close_requested(app);
                }
                WindowEvent::Moved(_) | WindowEvent::Resized(_) => {
                    if let Some(g) = window::current(window) {
                        app.state::<App>().window.lock().unwrap().prefs.geometry = Some(g);
                    }
                }
                WindowEvent::Destroyed => {
                    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
                    app.state::<App>()
                        .confirmations
                        .lock()
                        .unwrap()
                        .invalidate();
                    #[cfg(native_stack)]
                    app.state::<App>().programs.cancel_all();
                    app.state::<App>().pages.lock().unwrap().clear();
                    app.state::<App>().notes.lock().unwrap().clear();
                    {
                        let state = app.state::<App>();
                        let mut appearance = state.appearance.lock().unwrap();
                        *appearance = appearance_after_window_closed(*appearance);
                    }
                    place::forget_all();
                    eprintln!("pluxy-app: window closed");
                }
                _ => {}
            }
        })
        .build(context)
        .expect("building the app");
    app.run(|app, event| match event {
        RunEvent::ExitRequested {
            code: None, api, ..
        } => {
            let st = app.state::<App>();
            if st.has_tray.load(Ordering::SeqCst) && !st.quitting.load(Ordering::SeqCst) {
                api.prevent_exit();
            }
        }
        #[cfg(target_os = "macos")]
        RunEvent::Reopen { .. } => {
            if tray_item_acts("open", app.state::<App>().quitting.load(Ordering::SeqCst)) {
                let _ = open_window(app);
            }
        }
        RunEvent::Exit => {
            if let Some(st) = app.try_state::<App>() {
                stop_owned(&st);
            }
            if let Some(i) = app.try_state::<instance::Instance>() {
                i.release();
            }
        }
        _ => {}
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_closed_window_keeps_a_chosen_appearance_and_drops_one_that_followed_the_system() {
        let chosen = Appearance {
            dark: true,
            follows_system: false,
        };
        let system = Appearance {
            dark: true,
            follows_system: true,
        };
        assert_eq!(appearance_after_window_closed(Some(chosen)), Some(chosen));
        assert_eq!(appearance_after_window_closed(Some(system)), None);
        assert_eq!(appearance_after_window_closed(None), None);
    }

    #[test]
    fn a_local_build_says_so_wherever_its_name_shows() {
        assert_eq!(display_name(true), "pluxy (local build)");
        assert_eq!(display_name(false), "pluxy");
    }

    #[test]
    fn a_device_page_loads_its_files_from_the_asset_scheme_as_served() {
        let here = if cfg!(any(windows, target_os = "android")) {
            "http://pluxy-app.localhost/"
        } else {
            "pluxy-app://localhost/"
        };
        assert_eq!(device::asset_base(), here);
        let served = asset_response(200, Some((b"<p>".to_vec(), "text/html")));
        let served = served.headers()["Content-Security-Policy"]
            .to_str()
            .unwrap();
        for (base, source) in [
            ("pluxy-app://localhost/", "pluxy-app:"),
            ("http://pluxy-app.localhost/", "http://pluxy-app.localhost"),
        ] {
            let csp = if base == here {
                served.to_string()
            } else {
                asset_csp(&pages::asset_source(base))
            };
            for directive in [
                "script-src",
                "style-src",
                "img-src",
                "font-src",
                "media-src",
            ] {
                let listed = csp
                    .split(';')
                    .map(str::trim)
                    .find_map(|d| d.strip_prefix(directive))
                    .unwrap_or_default();
                assert!(
                    listed.split_whitespace().any(|s| s == source),
                    "{directive} does not list {source}: {csp}"
                );
            }
        }
    }

    fn managed(state: &'static str, version: u64) -> View {
        View {
            mode: Some(Mode::Managed),
            core: Some(conn::CoreView {
                state,
                pid: None,
                version: None,
                adopt: None,
                detail: None,
                stop_reason: None,
                background: false,
            }),
            version,
            ..View::default()
        }
    }

    fn in_background(state: &'static str) -> View {
        let mut v = managed(state, 1);
        v.target = Some("http://127.0.0.1:8317".into());
        if let Some(c) = v.core.as_mut() {
            c.background = true;
        }
        v
    }

    #[test]
    fn tray_actions_follow_the_core_state() {
        for (state, want) in [
            ("running", [false, true, true]),
            ("stopped", [true, false, false]),
            ("recovering", [true, true, false]),
            ("paused", [true, false, false]),
        ] {
            assert_eq!(
                tray_presentation(&managed(state, 1), false).1,
                want,
                "{state}"
            );
            assert_eq!(
                tray_presentation(&managed(state, 1), true),
                ("pluxy: Working…".to_string(), [false; 3]),
                "{state} while busy"
            );
        }
        for mode in [Mode::Local, Mode::Remote] {
            let v = View {
                mode: Some(mode),
                ..View::default()
            };
            assert_eq!(tray_presentation(&v, false).1, [false; 3]);
            assert_eq!(tray_presentation(&v, true).1, [false; 3]);
        }
    }

    #[test]
    fn the_tray_says_pluxy_in_each_mode() {
        let at = |mode, target: Option<&str>, signed_in| View {
            mode,
            target: target.map(String::from),
            signed_in,
            ..View::default()
        };
        let mut running = managed("running", 1);
        running.target = Some("http://127.0.0.1:8317".into());
        let managed_quit = "Quit (stops pluxy)";
        let mut words = vec![];
        for (v, status, quit) in [
            (running, "pluxy: Running", managed_quit),
            (managed("stopped", 1), "pluxy: Stopped", managed_quit),
            (managed("recovering", 1), "pluxy: Restarting", managed_quit),
            (
                managed("paused", 1),
                "pluxy: Stopped restarting",
                managed_quit,
            ),
            (managed("missing", 1), "pluxy: Not installed", managed_quit),
            (in_background("running"), "pluxy: Running", "Quit"),
            (in_background("stopped"), "pluxy: Stopped", "Quit"),
            (
                at(Some(Mode::Local), Some("http://127.0.0.1:8317"), true),
                "pluxy: Connected to 127.0.0.1:8317",
                "Quit",
            ),
            (
                at(Some(Mode::Remote), Some("https://pluxy.example"), true),
                "pluxy: Connected to pluxy.example",
                "Quit",
            ),
            (
                at(Some(Mode::Remote), Some("https://[::1]:9443"), true),
                "pluxy: Connected to [::1]:9443",
                "Quit",
            ),
            (
                at(Some(Mode::Local), Some("http://127.0.0.1:8317"), false),
                "pluxy: Not connected",
                "Quit",
            ),
            (
                at(Some(Mode::Remote), Some("https://pluxy.example"), false),
                "pluxy: Not connected",
                "Quit",
            ),
            (
                at(Some(Mode::Remote), None, false),
                "pluxy: Not connected",
                "Quit",
            ),
            (at(None, None, false), "pluxy: Not connected", "Quit"),
            (
                View {
                    keyring_pending: true,
                    ..at(Some(Mode::Remote), None, false)
                },
                "pluxy: Waiting for the keyring",
                "Quit",
            ),
        ] {
            assert_eq!(tray_presentation(&v, false).0, status, "{v:?}");
            assert_eq!(quit_text(&v), quit, "{v:?}");
            words.extend([status.to_string(), quit.to_string()]);
        }
        assert_eq!(
            tray_presentation(&managed("running", 1), true).0,
            "pluxy: Working…"
        );
        assert_eq!(
            CORE_ACTION_TEXT,
            ["Start pluxy", "Stop pluxy", "Restart pluxy"]
        );
        assert_eq!(format!("Open {}", display_name(false)), "Open pluxy");
        words.extend(CORE_ACTION_TEXT.map(String::from));
        for w in words {
            assert!(!w.to_lowercase().contains("core"), "{w}");
        }
    }

    #[test]
    fn a_quitting_app_ignores_tray_open_quit_and_launches() {
        for id in ["open", "quit", "launch-settings"] {
            assert!(tray_item_acts(id, false), "{id}");
            assert!(!tray_item_acts(id, true), "{id} while quitting");
        }
        assert!(tray_item_acts("core-start", true));
        assert!(!tray_item_acts("launch:x", true));
        assert!(tray_item_acts("launch:x", false));
        let quitting = AtomicBool::new(false);
        assert!(begin_quit(&quitting));
        assert!(!begin_quit(&quitting), "a second quit must not run");
    }

    #[test]
    fn the_tray_drops_a_view_older_than_the_one_it_shows() {
        let mut shown = Shown::default();
        assert!(shown.offer(managed("running", 2)));
        assert!(!shown.offer(managed("stopped", 1)));
        assert_eq!(
            shown.view.as_ref().unwrap().core.as_ref().unwrap().state,
            "running"
        );
        assert!(shown.offer(managed("stopped", 3)));
        assert_eq!(
            shown.view.as_ref().unwrap().core.as_ref().unwrap().state,
            "stopped"
        );
    }

    #[test]
    fn every_command_is_granted_to_the_window_only() {
        let cap: Value = serde_json::from_str(include_str!("../capabilities/main.json")).unwrap();
        assert_eq!(cap["webviews"], serde_json::json!([MAIN]));
        assert!(
            cap.get("windows").is_none(),
            "a window-wide grant covers page webviews"
        );
        assert!(cap.get("remote").is_none(), "remote content gets nothing");
        assert_eq!(cap["local"], true);
        let perms: Vec<&str> = cap["permissions"]
            .as_array()
            .unwrap()
            .iter()
            .map(|p| p.as_str().unwrap())
            .collect();
        let mut want: Vec<String> = COMMANDS
            .iter()
            .map(|c| format!("allow-{}", c.replace('_', "-")))
            .collect();
        want.extend([
            "core:event:allow-listen".into(),
            "core:event:allow-unlisten".into(),
        ]);
        let mut got: Vec<String> = perms.iter().map(|p| p.to_string()).collect();
        want.sort();
        got.sort();
        assert_eq!(got, want);

        let conf: Value = serde_json::from_str(include_str!("../tauri.conf.json")).unwrap();
        assert_eq!(
            conf["app"]["security"]["capabilities"],
            serde_json::json!(["main"])
        );
        assert_eq!(conf["app"]["withGlobalTauri"], false);
        let dir = std::fs::read_dir(concat!(env!("CARGO_MANIFEST_DIR"), "/capabilities")).unwrap();
        assert_eq!(dir.count(), 1, "one capability file, for the window");
    }

    #[test]
    fn plugin_commands_cover_every_registered_plugin() {
        let all = plugin_commands();
        for c in [
            "plugin:event|listen",
            "plugin:event|emit",
            "plugin:window|close",
            "plugin:webview|create_webview",
            "plugin:app|version",
            "plugin:path|resolve_directory",
            "plugin:menu|new",
            "plugin:tray|new",
            "plugin:image|new",
            "plugin:resources|close",
        ] {
            assert!(all.iter().any(|a| a == c), "{c} missing from {all:?}");
        }
        assert!(all.iter().any(|a| a == "plugin:updater|check"));
        assert!(all.iter().all(|c| !c.contains("__app-acl__")));
        assert!(all.len() > 100, "{} plugin commands", all.len());
    }

    #[test]
    fn the_command_list_matches_the_handler() {
        let src = include_str!("lib.rs");
        let start = src.find("generate_handler![").unwrap();
        let end = start + src[start..].find("])").unwrap();
        let mut handled: Vec<&str> = src[start + "generate_handler![".len()..end]
            .split(',')
            .map(|s| {
                let s = s.trim();
                let s = s.strip_prefix("#[cfg(unix)]").unwrap_or(s).trim();
                s.trim_start_matches("updates::")
                    .trim_start_matches("updater::")
            })
            .filter(|s| !s.is_empty())
            .collect();
        let mut listed = COMMANDS.to_vec();
        handled.sort();
        listed.sort();
        assert_eq!(handled, listed);
    }

    #[test]
    fn the_window_stays_on_the_app() {
        assert!(is_app_url(
            &Url::parse("tauri://localhost/index.html").unwrap()
        ));
        assert!(is_app_url(&Url::parse("http://tauri.localhost/").unwrap()));
        assert!(!is_app_url(
            &Url::parse("http://127.0.0.1:8400/panel/").unwrap()
        ));
        assert!(!is_app_url(&Url::parse("pluxy-page://localhost/").unwrap()));
    }
}
