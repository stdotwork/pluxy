use crate::conn::{Caller, Mode, View};
#[cfg(native_stack)]
use crate::launcher;
#[cfg(feature = "native-test")]
use crate::native_test;
use crate::panel::{self, Panel};
use crate::tray_lines::{self, Live};
use crate::{long_conn, open_window, open_window_at, quit, App, DISPLAY_NAME, MAIN};
use crate::{privacy, privacy_file, Destination};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{self, RecvTimeoutError, Sender};
use std::sync::Mutex;
use std::time::Duration;
use tauri::image::Image;
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Emitter, EventTarget, Manager, Url, Wry};

const TRAY_ID: &str = "pluxy";
const LIVE_EVERY: Duration = Duration::from_secs(30);
const LIVE_WITHIN: Duration = Duration::from_secs(10);

#[derive(Default)]
pub(crate) struct Tray {
    status: Mutex<Option<MenuItem<Wry>>>,
    reload: Mutex<Option<MenuItem<Wry>>>,
    core_actions: Mutex<Vec<MenuItem<Wry>>>,
    core_group: Mutex<CoreGroup>,
    quit_item: Mutex<Option<MenuItem<Wry>>>,
    menu: Mutex<Option<Menu<Wry>>>,
    live_items: Mutex<Vec<MenuItem<Wry>>>,
    tooltip: Mutex<String>,
    wake: Mutex<Option<Sender<()>>>,
    panel: Mutex<Panel>,
    shown: Mutex<Shown>,
    busy: AtomicBool,
    built: AtomicBool,
}

#[derive(Default)]
struct CoreGroup {
    line: Option<PredefinedMenuItem<Wry>>,
    shown: bool,
}

fn icon(panel: Panel) -> Image<'static> {
    match panel {
        Panel::Dark => tauri::include_image!("icons/tray-light.png"),
        Panel::Light => tauri::include_image!("icons/tray-dark.png"),
    }
}

impl Tray {
    pub(crate) fn built(&self) -> bool {
        self.built.load(Ordering::SeqCst)
    }
}

fn status_text(v: &View, hidden: bool) -> String {
    if v.keyring_pending {
        return "pluxy: Waiting for the keyring".into();
    }
    if v.starting {
        return "pluxy: Starting…".into();
    }
    match (v.mode, &v.target, &v.core) {
        (Some(Mode::Managed), Some(t), Some(c)) if c.state == "running" => {
            format!("pluxy: Running ({})", host_of(t, hidden))
        }
        (Some(Mode::Managed), _, Some(c)) if c.state == "missing" => "pluxy: Not installed".into(),
        (Some(Mode::Managed), _, Some(c)) if c.state == "paused" => {
            "pluxy: Stopped restarting".into()
        }
        (Some(Mode::Managed), _, Some(c)) if c.state == "recovering" => "pluxy: Restarting".into(),
        (Some(Mode::Managed), _, _) => "pluxy: Stopped".into(),
        (Some(Mode::Local | Mode::Remote), Some(t), _) if v.signed_in => {
            format!("pluxy: Signed in to {}", host_of(t, hidden))
        }
        _ => "pluxy: Not connected".into(),
    }
}

fn host_of(address: &str, hidden: bool) -> String {
    Url::parse(address)
        .ok()
        .and_then(|u| {
            let host = name(u.host_str()?, hidden);
            Some(match u.port() {
                Some(p) => format!("{host}:{p}"),
                None => host,
            })
        })
        .unwrap_or_else(|| name(address, hidden))
}

fn quit_text(v: &View) -> &'static str {
    if v.quit_stops {
        "Quit (stops pluxy)"
    } else {
        "Quit"
    }
}

fn name(value: &str, hidden: bool) -> String {
    if hidden {
        privacy::mask(value)
    } else {
        value.to_owned()
    }
}

fn names_hidden(app: &AppHandle) -> bool {
    privacy_file(app).map_or(true, |file| privacy::load(&file))
}

// A connection can be selected again while a previous poll is still running.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct Source {
    connection: String,
    revision: u64,
    pub hidden: bool,
    pub computer: String,
}

impl Source {
    fn from_view(view: &View, hidden: bool) -> Option<Self> {
        if !view.signed_in || view.other_core {
            return None;
        }
        let computer = if let Some(home) = &view.home {
            let home = name(home, hidden);
            #[cfg(native_stack)]
            let home = crate::confirmation::escape_format_characters(&home);
            format!("Your home, {home}")
        } else if view.mode == Some(Mode::Managed) {
            "This device".to_owned()
        } else {
            host_of(view.target.as_deref()?, hidden)
        };
        Some(Self {
            connection: view.connection.clone()?,
            revision: view.revision,
            hidden,
            computer,
        })
    }

    pub fn start(app: &AppHandle) -> (Option<Self>, Caller) {
        let hidden = names_hidden(app);
        let st = app.state::<App>();
        let mut conn = st.conn.grab();
        (Self::from_view(&conn.view(), hidden), conn.caller())
    }

    pub fn current(&self, app: &AppHandle) -> bool {
        let st = app.state::<App>();
        !st.quitting.load(Ordering::SeqCst)
            && Self::from_view(&st.conn.read(), names_hidden(app)).as_ref() == Some(self)
    }

    fn menu_destination(&self, id: &str) -> Option<Destination> {
        let (item, revision) = id.split_once(':')?;
        if revision.parse::<u64>().ok()? != self.revision {
            return None;
        }
        match item {
            "needs" => Some(self.destination("#/accounts?show=needs")),
            "asking" => Some(self.destination("#/devices")),
            _ => None,
        }
    }

    pub fn destination(&self, page: &'static str) -> Destination {
        Destination {
            connection: self.connection.clone(),
            page,
        }
    }
}

#[derive(Default)]
struct Shown {
    view: Option<View>,
    source: Option<Source>,
    hidden: bool,
    live: Live,
    #[cfg(any(target_os = "linux", windows))]
    seen: crate::alerts::Seen,
}

impl Shown {
    fn offer(&mut self, v: View, hidden: bool) -> bool {
        if self
            .view
            .as_ref()
            .is_some_and(|old| old.version > v.version)
        {
            return false;
        }
        let source = Source::from_view(&v, hidden);
        if self.source != source {
            self.live = Live::default();
            self.source = source;
        }
        self.hidden = hidden;
        self.view = Some(v);
        true
    }

    fn accept(&mut self, source: &Source, live: Live) -> Option<bool> {
        if self.source.as_ref() != Some(source) {
            return None;
        }
        let changed = self.live != live;
        self.live = live;
        Some(changed)
    }
}

const CORE_ACTIONS: [&str; 3] = ["core-start", "core-stop", "core-restart"];
const CORE_ACTION_TEXT: [&str; 3] = ["Start pluxy", "Stop pluxy", "Restart pluxy"];

fn presentation(v: &View, busy: bool, hidden: bool) -> (String, [bool; 3]) {
    let managed = v.mode == Some(Mode::Managed);
    if managed && busy {
        return ("pluxy: Working…".into(), [false; 3]);
    }
    let state = v.core.as_ref().map(|c| c.state);
    let running = state == Some("running");
    let recovering = state == Some("recovering");
    (
        status_text(v, hidden),
        [
            managed && !running,
            managed && (running || recovering),
            managed && running,
        ],
    )
}

pub(crate) fn refresh_live(app: &AppHandle) {
    if let Some(wake) = app.state::<App>().tray.wake.lock().unwrap().as_ref() {
        let _ = wake.send(());
    }
}

pub(crate) fn show(app: &AppHandle, v: View) {
    let handle = app.clone();
    let _ = app.run_on_main_thread(move || {
        let st = handle.state::<App>();
        let mut shown = st.tray.shown.lock().unwrap();
        if shown.offer(v, names_hidden(&handle)) {
            apply(&handle, &shown);
            #[cfg(target_os = "linux")]
            crate::quick::changed(shown.source.as_ref());
            refresh_live(&handle);
        }
    });
}

struct Poll {
    live: Live,
    #[cfg(any(target_os = "linux", windows))]
    glance: Option<serde_json::Value>,
    #[cfg(any(target_os = "linux", windows))]
    accounts: Option<serde_json::Value>,
    #[cfg(any(target_os = "linux", windows))]
    outages: Option<serde_json::Value>,
}

fn read_live(caller: &Caller, hidden: bool) -> Poll {
    let body = |path: &str| {
        let r = caller.call_within("GET", path, LIVE_WITHIN);
        (r.status == 200).then_some(r.body).flatten()
    };
    let glance = body("/glance");
    #[cfg(any(target_os = "linux", windows))]
    let accounts = glance.as_ref().and_then(|g| {
        if g["needs_you"] == 0 {
            Some(serde_json::json!({ "accounts": [] }))
        } else {
            body("/accounts")
        }
    });
    Poll {
        live: Live::read(glance.as_ref(), body("/pieces?slot=tray").as_ref(), hidden),
        #[cfg(any(target_os = "linux", windows))]
        accounts,
        #[cfg(any(target_os = "linux", windows))]
        outages: glance.as_ref().and_then(|_| body("/outages")),
        #[cfg(any(target_os = "linux", windows))]
        glance,
    }
}

fn publish(app: &AppHandle, source: Source, poll: Poll) {
    if !source.current(app) {
        return;
    }
    let st = app.state::<App>();
    let mut shown = st.tray.shown.lock().unwrap();
    let Some(changed) = shown.accept(&source, poll.live) else {
        return;
    };
    #[cfg(any(target_os = "linux", windows))]
    if let Some(glance) = poll.glance.as_ref() {
        let mut alerts = shown.seen.read(
            &crate::alerts::Reading {
                core: &source.connection,
                hidden: source.hidden,
                glance,
                accounts: poll.accounts.as_ref(),
                outages: poll.outages.as_ref(),
            },
            crate::notify::clock,
        );
        if !alerts.is_empty() && st.window.lock().unwrap().prefs.notifications {
            for alert in &mut alerts {
                alert.title = format!("{} · {}", source.computer, alert.title);
            }
            crate::notify::tell(app, &source, alerts);
        }
    }
    if changed {
        apply(app, &shown);
    }
}

fn follow_live(app: AppHandle, wake: mpsc::Receiver<()>) {
    loop {
        if app.state::<App>().quitting.load(Ordering::SeqCst) {
            return;
        }
        let (source, caller) = Source::start(&app);
        if let Some(source) = source {
            let poll = read_live(&caller, source.hidden);
            crate::follow_other_core(&app);
            let handle = app.clone();
            let _ = app.run_on_main_thread(move || publish(&handle, source, poll));
        } else if caller.signed_in() {
            // Keep checking the identity when a different pluxy answers at this address.
            caller.call_within("GET", "/glance", LIVE_WITHIN);
            crate::follow_other_core(&app);
        }
        // A caller can hold the managed core's listener. Release it before sleeping.
        drop(caller);
        match wake.recv_timeout(LIVE_EVERY) {
            Err(RecvTimeoutError::Disconnected) => return,
            _ => while wake.try_recv().is_ok() {},
        }
    }
}

fn set_panel(app: &AppHandle, panel: Panel) {
    *app.state::<App>().tray.panel.lock().unwrap() = panel;
    if let Some(tray) = app.tray_by_id(TRAY_ID) {
        let _ = tray.set_icon(Some(icon(panel)));
    }
    #[cfg(feature = "native-test")]
    native_test::log("tray-icon", serde_json::json!({ "panel": panel }));
}

fn menu_text(line: &str) -> String {
    line.replace('&', "&&")
}

fn place_live(app: &AppHandle, live: &Live, revision: u64) -> bool {
    let st = app.state::<App>();
    let lines: Vec<String> = live.lines().iter().map(|l| menu_text(l)).collect();
    let mut items = st.tray.live_items.lock().unwrap();
    if items
        .iter()
        .map(|i| i.text().unwrap_or_default())
        .eq(lines.iter().cloned())
    {
        return false;
    }
    let menu = st.tray.menu.lock().unwrap();
    let Some(menu) = menu.as_ref() else {
        return false;
    };
    for item in items.drain(..) {
        let _ = menu.remove(&item);
    }
    let needs = live.needs_line().as_deref().map(menu_text);
    let asking = live.asking.as_deref().map(menu_text);
    for (at, line) in lines.iter().enumerate() {
        let (id, acts) = if at == 0 && needs.as_ref() == Some(line) {
            (format!("needs:{revision}"), live.needs_you.unwrap_or(0) > 0)
        } else if asking.as_ref() == Some(line) {
            (format!("asking:{revision}"), true)
        } else {
            (format!("live:{at}"), false)
        };
        if let Ok(item) = MenuItem::with_id(app, id, line, acts, None::<&str>) {
            if menu.insert(&item, at + 1).is_ok() {
                items.push(item);
            }
        }
    }
    true
}

fn place_core_group(app: &AppHandle, wanted: bool) {
    let st = app.state::<App>();
    let mut group = st.tray.core_group.lock().unwrap();
    if group.shown == wanted {
        return;
    }
    let menu = st.tray.menu.lock().unwrap();
    let (Some(menu), Some(line)) = (menu.as_ref(), group.line.as_ref()) else {
        return;
    };
    let actions = st.tray.core_actions.lock().unwrap();
    if wanted {
        let before_quit = menu.items().map_or(0, |i| i.len().saturating_sub(2));
        let _ = menu.insert(line, before_quit);
        for (at, item) in actions.iter().enumerate() {
            let _ = menu.insert(item, before_quit + 1 + at);
        }
    } else {
        for item in actions.iter() {
            let _ = menu.remove(item);
        }
        let _ = menu.remove(line);
    }
    group.shown = wanted;
}

fn place_tooltip(app: &AppHandle, text: String) -> bool {
    let st = app.state::<App>();
    let mut shown = st.tray.tooltip.lock().unwrap();
    if *shown == text {
        return false;
    }
    if let Some(tray) = app.tray_by_id(TRAY_ID) {
        let _ = tray.set_tooltip(Some(&text));
    }
    *shown = text;
    true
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
    let (text, enabled) = presentation(v, st.tray.busy.load(Ordering::SeqCst), shown.hidden);
    let live = &shown.live;
    let tooltip = tray_lines::tooltip(&text, live);
    let placed = place_live(app, live, v.revision);
    if place_tooltip(app, tooltip.clone()) || placed {
        #[cfg(feature = "native-test")]
        native_test::log(
            "tray-live",
            serde_json::json!({ "tooltip": tooltip, "lines": live.lines() }),
        );
    }
    place_core_group(app, v.mode == Some(Mode::Managed));
    if let Some(item) = st.tray.status.lock().unwrap().as_ref() {
        let _ = item.set_text(text);
    }
    for item in st.tray.core_actions.lock().unwrap().iter() {
        if let Some(i) = CORE_ACTIONS.iter().position(|a| item.id().as_ref() == *a) {
            let _ = item.set_enabled(enabled[i]);
        }
    }
    if let Some(reload) = st.tray.reload.lock().unwrap().as_ref() {
        let _ = reload.set_enabled(v.signed_in);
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
        } else if !presentation(&before, false, false).1[index] {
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
    !quitting
        || !(matches!(
            id,
            "open" | "quick" | "refresh" | "needs" | "asking" | "quit"
        ) || id.starts_with("launch:")
            || id.starts_with("needs:")
            || id.starts_with("asking:"))
}

pub(crate) fn usable(app: &AppHandle) -> Result<(), String> {
    if !app.state::<App>().tray.built() {
        return Err("the app has no tray icon".into());
    }
    crate::window::tray_host()
}

pub(crate) fn build(app: &AppHandle) {
    let handle = app.clone();
    let panel = panel::watch(move |panel| {
        let app = handle.clone();
        let _ = handle.run_on_main_thread(move || set_panel(&app, panel));
    });
    *app.state::<App>().tray.panel.lock().unwrap() = panel;
    if !place(app) {
        #[cfg(target_os = "linux")]
        when_a_tray_host_comes(app);
    }
}

fn place(app: &AppHandle) -> bool {
    let st = app.state::<App>();
    if st.tray.built() {
        return true;
    }
    let panel = *st.tray.panel.lock().unwrap();
    if let Err(e) = try_build(app, panel) {
        eprintln!("pluxy-app: no tray icon: {e}");
        return false;
    }
    st.tray.built.store(true, Ordering::SeqCst);
    #[cfg(feature = "native-test")]
    native_test::log("tray-icon", serde_json::json!({ "panel": panel }));
    let (wake, woken) = mpsc::channel();
    *st.tray.wake.lock().unwrap() = Some(wake);
    let follow = app.clone();
    let _ = std::thread::Builder::new()
        .name("tray-live".into())
        .spawn(move || follow_live(follow, woken));
    refresh(app);
    true
}

#[cfg(target_os = "linux")]
fn when_a_tray_host_comes(app: &AppHandle) {
    use gtk::gio::{self, DBusSignalFlags};
    let Ok(bus) = gio::bus_get_sync(gio::BusType::Session, gio::Cancellable::NONE) else {
        return;
    };
    for (sender, interface, member, path, arg0) in [
        (
            "org.freedesktop.DBus",
            "org.freedesktop.DBus",
            "NameOwnerChanged",
            "/org/freedesktop/DBus",
            Some("org.kde.StatusNotifierWatcher"),
        ),
        (
            "org.kde.StatusNotifierWatcher",
            "org.kde.StatusNotifierWatcher",
            "StatusNotifierHostRegistered",
            "/StatusNotifierWatcher",
            None,
        ),
    ] {
        let app = app.clone();
        bus.signal_subscribe(
            Some(sender),
            Some(interface),
            Some(member),
            Some(path),
            arg0,
            DBusSignalFlags::NONE,
            move |_, _, _, _, _, _| {
                if crate::window::tray_host().is_ok() {
                    place(&app);
                }
            },
        );
    }
}

fn try_build(app: &AppHandle, panel: Panel) -> tauri::Result<()> {
    let status = MenuItem::with_id(app, "status", "pluxy: Not connected", false, None::<&str>)?;
    let open = MenuItem::with_id(
        app,
        "open",
        format!("Open {DISPLAY_NAME}"),
        true,
        None::<&str>,
    )?;
    let reload = MenuItem::with_id(app, "refresh", "Refresh now", false, None::<&str>)?;
    let quit_item =
        MenuItem::with_id(app, "quit", quit_text(&View::default()), true, None::<&str>)?;
    let [above_open, above_core, above_quit] = [
        PredefinedMenuItem::separator(app)?,
        PredefinedMenuItem::separator(app)?,
        PredefinedMenuItem::separator(app)?,
    ];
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
            &status,
            &reload,
            &above_open,
            &open,
            &above_quit,
            &quit_item,
        ],
    )?;
    #[cfg(native_stack)]
    menu.insert(&launches, 4)?;
    #[cfg(target_os = "linux")]
    menu.insert(
        &MenuItem::with_id(app, "quick", "Quick view", true, None::<&str>)?,
        1,
    )?;
    let tray = TrayIconBuilder::with_id(TRAY_ID).tooltip(DISPLAY_NAME);
    #[cfg(target_os = "linux")]
    let tray = tray.title(DISPLAY_NAME);
    #[cfg(not(target_os = "macos"))]
    let tray = tray.icon(icon(panel));
    #[cfg(target_os = "macos")]
    let tray = {
        let _ = panel;
        tray.icon(icon(Panel::Light)).icon_as_template(true)
    };
    let tray = tray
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
    tray.build(app)?;
    let st = app.state::<App>();
    *st.tray.menu.lock().unwrap() = Some(menu);
    *st.tray.core_group.lock().unwrap() = CoreGroup {
        line: Some(above_core),
        shown: false,
    };
    *st.tray.reload.lock().unwrap() = Some(reload);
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
        #[cfg(target_os = "linux")]
        "quick" => crate::quick::open(app),
        "refresh" => refresh_live(app),
        id if id.starts_with("needs:") || id.starts_with("asking:") => {
            let st = app.state::<App>();
            let destination = st
                .tray
                .shown
                .lock()
                .unwrap()
                .source
                .as_ref()
                .and_then(|s| s.menu_destination(id));
            if let Some(destination) = destination {
                let _ = open_window_at(app, destination);
            }
        }
        "core-start" | "core-stop" | "core-restart" => core_action(app, id),
        "quit" => quit(app),
        #[cfg(native_stack)]
        id if id.starts_with("launch:") => launcher::tray_start(app, id),
        _ => {}
    }
}

#[cfg(test)]
#[path = "tray_tests.rs"]
mod tests;
