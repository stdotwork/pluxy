use super::key_entry_test::access;
use super::ui::{self, Key};
use super::{eval, log, wait_for};
use crate::confirmation::text::NOTICE_TITLE;
use crate::conn::{Settings, View};
use crate::key_entry::text;
use crate::App;
use serde::Deserialize;
use serde_json::{json, Value};
use std::path::Path;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, Webview};

#[derive(Deserialize)]
struct Core {
    base: String,
    key: String,
}

#[derive(Deserialize)]
struct Lab {
    device: Core,
    home: Core,
}

const SWITCHER: &str = "document.querySelector('[data-part=core-switcher]')";
const HOLD: Duration = Duration::from_millis(1500);

fn check(ok: bool, what: impl Into<String>) -> Result<(), String> {
    if ok {
        Ok(())
    } else {
        Err(what.into())
    }
}

fn shown(app: &AppHandle) -> View {
    app.state::<App>().conn.read()
}

fn switcher_says(main: &Webview) -> Option<String> {
    eval(main, &format!("{SWITCHER}?.textContent ?? null"))?
        .as_str()
        .map(String::from)
}

fn settings(app: &AppHandle) -> Result<Settings, String> {
    Settings::load(&app.state::<App>().conn.grab().test_settings_path())
}

fn open_menu(main: &Webview) -> Result<(), String> {
    main.eval(format!(
        "{SWITCHER}.getAttribute('aria-expanded') === 'true' || {SWITCHER}.click()"
    ))
    .map_err(|e| e.to_string())?;
    wait_for("the switcher's views", || {
        eval(
            main,
            "document.querySelector('[data-part=view-menu]') !== null",
        )
        .filter(|v| v == true)
    })
    .map(|_| ())
}

fn pick(main: &Webview, view: &str) -> Result<(), String> {
    open_menu(main)?;
    main.eval(format!(
        "document.querySelector('[data-part=view-menu] button[data-view={view}]').click()"
    ))
    .map_err(|e| e.to_string())
}

fn shows(app: &AppHandle, main: &Webview, base: &str, label: &str) -> Result<View, String> {
    let view = wait_for(&format!("the app to show {label}"), || {
        let v = shown(app);
        (v.target.as_deref() == Some(base) && v.signed_in).then_some(v)
    })?;
    wait_for(&format!("the switcher to say {label}"), || {
        let _ = main.eval(
            "location.hash.startsWith('#/setup') && ([...document.querySelectorAll('.flow-close, [data-part=setup-step][data-step=done] button')].find(b => b.classList.contains('flow-close') || b.textContent === 'Go to Overview') ?? document.querySelector('[data-part=setup-rail] li[data-step=done] button'))?.click()",
        );
        (switcher_says(main)?.as_str() == label).then_some(())
    })?;
    Ok(view)
}

fn asks_no_key(app: &AppHandle, until: impl Fn() -> bool) -> Result<(), String> {
    let deadline = Instant::now() + Duration::from_secs(60);
    while !until() {
        check(
            !ui::shown(app, text::MANAGEMENT_TITLE),
            "the key window opened for a key the app already holds",
        )?;
        check(
            Instant::now() < deadline,
            "the switch did not finish within a minute",
        )?;
        std::thread::sleep(Duration::from_millis(100));
    }
    std::thread::sleep(Duration::from_millis(500));
    check(
        !ui::shown(app, text::MANAGEMENT_TITLE),
        "the key window opened after the switch",
    )
}

fn menu_rows(main: &Webview) -> Value {
    eval(
        main,
        "[...document.querySelectorAll('[data-part=view-menu] [data-view]')].map(r => [r.textContent, r.getAttribute('aria-current') === 'true'])",
    )
    .unwrap_or(Value::Null)
}

fn link_state(main: &Webview, core: Option<&str>) -> Result<Value, String> {
    main.eval(format!(
        "window.__homeView = null; window.__TAURI_INTERNALS__.invoke('core_call', {{method: 'GET', path: '/link', body: null, core: {}}}).then(r => window.__homeView = r, e => window.__homeView = {{error: String(e)}})",
        json!(core)
    ))
    .map_err(|e| e.to_string())?;
    wait_for("the window's call", || {
        eval(main, "window.__homeView").filter(|v| !v.is_null())
    })
}

fn hold(step: &str, v: Value) {
    std::thread::sleep(Duration::from_millis(600));
    log("home_view", json!({"step": step, "shown": v}));
    std::thread::sleep(HOLD);
}

pub(super) fn run(app: &AppHandle, main: &Webview, input: &Path) -> Result<(), String> {
    let lab: Lab = serde_json::from_slice(&std::fs::read(input).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())?;
    let device = shows(app, main, &lab.device.base, "This device")?;
    check(
        device.mode == Some(crate::conn::Mode::Local) && device.home.is_none(),
        format!("the app opened on {device:?}"),
    )?;
    let linked = link_state(main, device.connection.as_deref())?;
    check(
        linked["body"]["state"] == "linked",
        format!("the device is not linked: {linked}"),
    )?;
    let name = linked["body"]["home"]["name"]
        .as_str()
        .filter(|n| !n.is_empty())
        .or(linked["body"]["home"]["address"].as_str())
        .unwrap_or_default()
        .to_string();
    let home_label = format!("Your home, {name}");
    open_menu(main)?;
    let rows = menu_rows(main);
    check(
        rows == json!([["This device", true], [home_label, false]]),
        format!("the device's menu offers {rows}"),
    )?;
    hold("device_menu", rows);

    pick(main, "home")?;
    ui::wait_shown(app, text::MANAGEMENT_TITLE)?;
    let asked = ui::texts(app, text::MANAGEMENT_TITLE)?.join("\n");
    check(
        asked.contains(&format!("Key for {}", lab.home.base))
            && asked.contains(&format!(
                "Shows your home, {name}, in this app. This device's pluxy keeps running."
            ))
            && ui::secret_hidden(app, text::MANAGEMENT_TITLE)?,
        format!("the key window did not name your home with hidden entry: {asked}"),
    )?;
    hold("key_window", json!(asked));
    ui::type_text(app, text::MANAGEMENT_TITLE, &lab.home.key)?;
    ui::press(app, text::MANAGEMENT_TITLE, access(text::KEEP))?;
    ui::press(app, text::MANAGEMENT_TITLE, access(text::OK))?;
    ui::wait_shown(app, NOTICE_TITLE)?;
    let notice = ui::texts(app, NOTICE_TITLE)?.join("\n");
    check(
        notice.contains("The app keeps your home's management key in")
            && notice.contains("a file only you can read"),
        format!("the notice did not say where your home's key is kept: {notice}"),
    )?;
    ui::press(app, NOTICE_TITLE, Key::Access('c'))?;
    wait_for("the notice to close", || {
        (!ui::shown(app, NOTICE_TITLE)).then_some(())
    })?;
    let home = shows(app, main, &lab.home.base, "Your home")?;
    check(
        home.home.as_deref() == Some(name.as_str()),
        format!("the app shows {home:?}"),
    )?;
    let reached = link_state(main, home.connection.as_deref())?;
    check(
        reached["status"] == 200 && reached["body"]["state"] == "none",
        format!("the window's calls did not reach your home: {reached}"),
    )?;
    let refused = link_state(main, device.connection.as_deref())?;
    check(
        refused["status"] == 409 && refused["error"]["code"] == "core_changed",
        format!("a call made for the device was not refused while your home is shown: {refused}"),
    )?;
    let kept = settings(app)?;
    check(
        kept.home.as_ref().and_then(|h| h.key.as_deref()) == Some(lab.home.key.as_str())
            && kept.key.as_deref() == Some(lab.device.key.as_str()),
        "the device's and your home's keys are not both kept",
    )?;
    open_menu(main)?;
    let rows = menu_rows(main);
    check(
        rows == json!([["This device", false], [home_label, true]]),
        format!("your home's menu offers {rows}"),
    )?;
    hold("home_menu", rows);

    pick(main, "device")?;
    asks_no_key(app, || {
        shown(app).target.as_deref() == Some(lab.device.base.as_str())
    })?;
    shows(app, main, &lab.device.base, "This device")?;
    let back = link_state(main, device.connection.as_deref())?;
    check(
        back["body"]["state"] == "linked",
        format!("the window's calls did not reach the device again: {back}"),
    )?;
    hold("device_again", json!(switcher_says(main)));

    pick(main, "home")?;
    asks_no_key(app, || {
        shown(app).target.as_deref() == Some(lab.home.base.as_str())
    })?;
    shows(app, main, &lab.home.base, "Your home")?;
    hold("home_again", json!(switcher_says(main)));

    main.eval("location.hash = '#/settings/connection'")
        .map_err(|e| e.to_string())?;
    wait_for("Sign out on Where pluxy runs", || {
        eval(
            main,
            "[...document.querySelectorAll('button')].some(b => b.textContent === 'Sign out')",
        )
        .filter(|v| v == true)
    })?;
    main.eval(
        "[...document.querySelectorAll('button')].find(b => b.textContent === 'Sign out').click()",
    )
    .map_err(|e| e.to_string())?;
    shows(app, main, &lab.device.base, "This device")?;
    let left = settings(app)?;
    check(
        left.home.as_ref().is_some_and(|h| h.key.is_none())
            && left.key.as_deref() == Some(lab.device.key.as_str()),
        "signing out of your home did not remove only your home's key",
    )?;

    pick(main, "home")?;
    ui::wait_shown(app, text::MANAGEMENT_TITLE)?;
    ui::press(app, text::MANAGEMENT_TITLE, Key::Escape)?;
    wait_for("the key window to close", || {
        (!ui::shown(app, text::MANAGEMENT_TITLE)).then_some(())
    })?;
    std::thread::sleep(Duration::from_millis(500));
    let after = shown(app);
    check(
        after.target.as_deref() == Some(lab.device.base.as_str()) && after.home.is_none(),
        format!("a cancelled key entry left {after:?}"),
    )?;
    log("home_view_done", json!({"home": name}));
    Ok(())
}
