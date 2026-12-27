use crate::{App, COMMANDS, MAIN, WINDOW};
use serde_json::{json, Value};
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{mpsc, Mutex};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, Url, Webview};

#[cfg(target_os = "linux")]
#[path = "access_native.rs"]
mod access;
#[cfg(native_stack)]
#[path = "admission_native.rs"]
mod admission;
#[cfg(target_os = "linux")]
#[path = "backups_native.rs"]
mod backups;
#[path = "bundled_native.rs"]
mod bundled;
#[cfg(target_os = "linux")]
#[path = "chooser_native.rs"]
mod chooser;
#[cfg(target_os = "linux")]
#[path = "claude_code_native.rs"]
mod claude_code;
#[cfg(target_os = "linux")]
#[path = "claude_desktop_native.rs"]
mod claude_desktop;
#[cfg(native_stack)]
#[path = "client_key_native.rs"]
mod client_key;
#[cfg(target_os = "linux")]
#[path = "codex_native.rs"]
mod codex;
#[cfg(native_stack)]
#[cfg_attr(target_os = "linux", allow(dead_code))]
#[path = "core_alias_native.rs"]
mod core_alias;
#[path = "native_core.rs"]
mod core_updates;
#[path = "device_native.rs"]
mod device;
#[cfg(target_os = "linux")]
#[path = "grok_native.rs"]
mod grok;
#[cfg(target_os = "linux")]
#[path = "hermes_native.rs"]
mod hermes;
#[path = "native_ingress.rs"]
mod ingress;
#[cfg(native_stack)]
#[path = "jobs_native.rs"]
mod jobs;
#[cfg(target_os = "linux")]
#[path = "launcher_native.rs"]
mod launcher;
#[cfg(all(native_stack, not(target_os = "linux")))]
#[path = "launcher_platform_native.rs"]
mod launcher;
#[cfg(target_os = "linux")]
#[path = "omp_native.rs"]
mod omp;
#[cfg(target_os = "linux")]
#[path = "open_native.rs"]
mod open;
#[cfg(all(native_stack, not(target_os = "linux")))]
#[path = "open_platform_native.rs"]
mod open;
#[cfg(target_os = "linux")]
#[path = "opencode_native.rs"]
mod opencode;
#[cfg(target_os = "linux")]
#[path = "pi_native.rs"]
mod pi;
#[cfg(native_stack)]
#[path = "program_native.rs"]
mod program;
#[cfg(native_stack)]
#[path = "routing_native.rs"]
mod routing;

#[cfg(target_os = "linux")]
#[path = "home_view_native.rs"]
mod home_view;
#[cfg(native_stack)]
#[path = "proc_native.rs"]
mod procs;
#[cfg(target_os = "linux")]
#[path = "save_native.rs"]
mod save;
#[cfg(target_os = "linux")]
#[path = "sessions_native.rs"]
mod sessions;
#[cfg(target_os = "linux")]
#[path = "spawn_native.rs"]
mod spawn;
#[cfg(target_os = "linux")]
#[path = "spawn_keys_native.rs"]
mod spawn_keys;
#[cfg(native_stack)]
#[path = "swap_native.rs"]
mod swap;
#[cfg(target_os = "linux")]
#[path = "tool_driver_native.rs"]
mod tool_driver;
#[cfg(target_os = "linux")]
#[path = "tools_native.rs"]
mod tools;
#[cfg(target_os = "linux")]
#[path = "transactions_native.rs"]
mod transactions;
#[cfg(target_os = "linux")]
#[path = "usage_native.rs"]
mod usage;
#[cfg(native_stack)]
#[path = "vault_native.rs"]
mod vault;
pub use ingress::{
    count as ingress_count, forwarded as ingress_forwarded, operation as ingress_operation,
};
#[path = "native_privacy.rs"]
pub mod privacy;
#[cfg(target_os = "linux")]
#[path = "native_setup.rs"]
mod setup;
#[path = "native_themes.rs"]
mod themes;
#[cfg(target_os = "linux")]
#[path = "native_window.rs"]
pub mod window;

pub fn window_prompted() {
    #[cfg(target_os = "linux")]
    window::prompted();
}

pub fn window_call(method: &str, path: &str) {
    #[cfg(target_os = "linux")]
    window::core_call(method, path);
    #[cfg(not(target_os = "linux"))]
    let _ = (method, path);
}

const WAIT: Duration = Duration::from_secs(120);

const OFFSITE: &[&str] = &[
    "https://example.com/",
    "about:blank",
    "data:text/html,pluxy-offsite",
];

static NAVIGATIONS: Mutex<Vec<Value>> = Mutex::new(Vec::new());

static WELCOMED: Mutex<Vec<String>> = Mutex::new(Vec::new());

pub fn page_delivered(label: &str, msg: &Value) {
    if msg["type"] == "welcome" {
        WELCOMED.lock().unwrap().push(label.to_string());
    }
}

pub(crate) fn channel_open(app: &AppHandle, main: &Webview, label: &str) -> Result<(), String> {
    let state = || {
        app.state::<App>()
            .pages
            .lock()
            .unwrap()
            .channel_state(label)
    };
    let welcomed = || WELCOMED.lock().unwrap().iter().any(|l| l == label);
    wait_for("the page's channel", || {
        let s = state();
        (s["hello"] == true && s["welcome"] == true && s["closed"] == false && welcomed())
            .then_some(())
    })
    .map_err(|e| {
        let phase = eval(
            main,
            "document.querySelector('[data-part=extension-frame]')?.dataset.phase ?? null",
        );
        format!(
            "{e}: {}",
            json!({"label": label, "native": state(), "welcome_taken": welcomed(), "window_phase": phase})
        )
    })
}

pub fn navigated(label: &str, url: &Url, allowed: bool) {
    NAVIGATIONS
        .lock()
        .unwrap()
        .push(json!({"label": label, "url": url.as_str(), "allowed": allowed}));
}

fn navigations_of(label: &str, from: usize) -> Vec<Value> {
    NAVIGATIONS.lock().unwrap()[from..]
        .iter()
        .filter(|d| d["label"] == label)
        .cloned()
        .collect()
}

#[cfg(windows)]
pub fn frame_ended(label: &str, end: crate::page_frames::FrameEnd) {
    use crate::page_frames::FrameEnd;
    NAVIGATIONS.lock().unwrap().push(match end {
        FrameEnd::Loaded => json!({"label": label, "ended": "loaded"}),
        FrameEnd::Cancelled => json!({"label": label, "ended": "cancelled"}),
        FrameEnd::Replaced(status) => {
            json!({"label": label, "ended": "replaced", "replaced": status})
        }
    });
}

fn frame_here(wv: &Webview, secs: u64) -> Option<Value> {
    let mut asked = Instant::now() - Duration::from_secs(1);
    within(secs, || {
        if asked.elapsed() >= Duration::from_millis(500) {
            asked = Instant::now();
            let _ = wv.eval("document.querySelector('iframe')?.contentWindow?.postMessage({nativeHere: true}, '*')");
        }
        eval(wv, "window.__offsite?.here ?? null").filter(|v| v.is_string())
    })
}

fn frame_offsite(app: &AppHandle, main: &Webview, page: &str) -> Result<Value, String> {
    let mut addresses: Vec<String> = OFFSITE.iter().map(|a| a.to_string()).collect();
    addresses.push(
        crate::pages::app_url()
            .join("offsite-probe")
            .map_err(|e| e.to_string())?
            .to_string(),
    );
    let hits = ingress::offsite_hits();
    let mut tries = Vec::new();
    for url in &addresses {
        main.eval("location.hash = '#/extensions'")
            .map_err(|e| e.to_string())?;
        wait_for("the last page to close", || {
            let pages = app.state::<App>().pages.lock().unwrap().labels();
            pages.is_empty().then_some(())
        })?;
        main.eval(format!("location.hash = {}", json!(format!("#/{page}"))))
            .map_err(|e| e.to_string())?;
        let label = wait_for("a page for the off-site try", || {
            app.state::<App>()
                .pages
                .lock()
                .unwrap()
                .labels()
                .first()
                .cloned()
        })?;
        let wv = wait_for("its webview", || app.get_webview(&label))?;
        wait_for("its frame", || {
            eval(&wv, "document.querySelector('iframe')?.src ?? null").filter(|v| v.is_string())
        })?;
        wv.eval("window.__cspBlocked = []; document.addEventListener('securitypolicyviolation', e => window.__cspBlocked.push({uri: e.blockedURI, directive: e.effectiveDirective})); window.__offsite = {}; window.addEventListener('message', e => { if (e.data?.nativeOffsiteTried) window.__offsite.tried = e.data.nativeOffsiteTried; if (typeof e.data?.nativeHere === 'string') window.__offsite.here = e.data.nativeHere; });")
            .map_err(|e| e.to_string())?;
        let before = frame_here(&wv, WAIT.as_secs()).ok_or("the page's frame never answered")?;
        let from = NAVIGATIONS.lock().unwrap().len();
        wv.eval(format!(
            "window.__offsite = {{}}; document.querySelector('iframe').contentWindow.postMessage({{nativeOffsite: {}}}, '*')",
            json!(url)
        ))
        .map_err(|e| e.to_string())?;
        let tried = within(10, || {
            eval(&wv, "window.__offsite.tried ?? null").filter(|v| v.is_object())
        });
        let stopped = within(10, || {
            if navigations_of(&label, from)
                .iter()
                .any(|d| d["url"] == url.as_str() && d["allowed"] == false)
            {
                return Some("hook");
            }
            let csp = eval(
                &wv,
                &format!("window.__cspBlocked.some(v => v.directive === 'frame-src' && v.uri !== '' && {}.startsWith(v.uri))", json!(url)),
            );
            (csp == Some(json!(true))).then_some("frame-src")
        });
        #[cfg(windows)]
        let ended = within(10, || {
            navigations_of(&label, from)
                .into_iter()
                .find_map(|d| d.get("ended").cloned())
        });
        #[cfg(not(windows))]
        let ended: Option<Value> = None;
        let after = frame_here(&wv, 10);
        let decided = navigations_of(&label, from);
        tries.push(json!({
            "url": url,
            "error": match &tried { Some(t) => t.get("error").cloned().unwrap_or(Value::Null), None => json!("the frame did not try") },
            "stopped": stopped,
            "refused": decided.iter().any(|d| d["url"] == url.as_str() && d["allowed"] == false),
            "allowed": decided.iter().filter(|d| d["allowed"] == true).cloned().collect::<Vec<_>>(),
            "replaced": decided.iter().filter_map(|d| d.get("replaced").cloned()).collect::<Vec<_>>(),
            "ended": ended,
            "stayed": after.as_ref() == Some(&before),
            "open": !app.state::<App>().pages.lock().unwrap().document_closed(&label),
            "csp": eval(&wv, "window.__cspBlocked"),
        }));
    }
    Ok(json!({"tried": tries, "probe_hits": ingress::offsite_hits() - hits}))
}

fn every_command() -> Vec<String> {
    let mut all: Vec<String> = COMMANDS.iter().map(|c| c.to_string()).collect();
    all.extend(crate::plugin_commands());
    all
}

const ACTING: &[&str] = &[
    "sign_out",
    "core_start",
    "core_stop",
    "core_restart",
    "core_adopt",
    "key_entry",
    "view_home",
    "view_device",
    "certificate_choose",
    "confirmation_settings",
    "management_key_rotate",
    "device_install_file",
    "app_update_start",
    "app_update_cancel",
    "tailscale_action_run",
    "tailscale_pluxy_machines",
    "removal_run",
    "removal_finish",
];

fn window_calls() -> Vec<&'static str> {
    COMMANDS
        .iter()
        .copied()
        .filter(|c| !ACTING.contains(c))
        .collect()
}

#[cfg(test)]
mod tests {
    #[test]
    fn the_window_probe_stays_off_the_tailnet_and_changes_no_tailscale_setting() {
        let calls = super::window_calls();
        for reaching in ["tailscale_pluxy_machines", "tailscale_action_run"] {
            assert!(!calls.contains(&reaching), "{reaching}");
        }
        assert!(calls.contains(&"tailscale_status"));
        assert!(calls.contains(&"tailscale_action_preview"));
    }
}

#[path = "key_entry_test.rs"]
mod key_entry_test;
#[path = "rotation_test.rs"]
mod rotation_test;
#[path = "ui_driver.rs"]
pub(crate) mod ui;

pub fn updater_gate(app: &AppHandle) {
    let config = app.config();
    let home = std::env::var_os("HOME").unwrap_or_default();
    let result = crate::trust::updater_gate(config, std::path::Path::new(&home));
    log(
        "updater_gate",
        json!({
            "passed": result.is_ok(),
            "marker": cfg!(any(feature = "native-test", feature = "artifact-test-trust")),
            "identifier": config.identifier,
            "product": config.product_name,
            "error": result.err(),
        }),
    );
}

pub(crate) fn log(step: &str, v: Value) {
    beat(&format!("after {step}"));
    eprintln!("native-test: {step} {v}");
}

static BEAT: Mutex<Option<(Instant, String)>> = Mutex::new(None);

fn beat(what: &str) {
    if let Ok(mut b) = BEAT.lock() {
        *b = Some((Instant::now(), what.to_string()));
    }
}

#[cfg(not(target_os = "linux"))]
const STALL: Duration = Duration::from_secs(90);

#[cfg(not(target_os = "linux"))]
fn watch_stalls(app: AppHandle) {
    use std::sync::TryLockError;
    fn lock<T>(m: &Mutex<T>) -> &'static str {
        match m.try_lock() {
            Ok(_) => "free",
            Err(TryLockError::WouldBlock) => "held",
            Err(TryLockError::Poisoned(_)) => "poisoned",
        }
    }
    std::thread::spawn(move || {
        let mut reported: Option<Instant> = None;
        loop {
            std::thread::sleep(Duration::from_secs(5));
            let Some((at, what)) = BEAT.lock().ok().and_then(|b| b.clone()) else {
                continue;
            };
            if at.elapsed() < STALL || reported == Some(at) {
                continue;
            }
            reported = Some(at);
            let (tx, rx) = mpsc::channel();
            let main_answers = app
                .run_on_main_thread(move || {
                    let _ = tx.send(());
                })
                .is_ok()
                && rx.recv_timeout(Duration::from_secs(5)).is_ok();
            let st = app.state::<App>();
            eprintln!(
                "native-test: stalled {}",
                json!({
                    "idle_s": at.elapsed().as_secs(), "last": what, "main_thread_answers": main_answers,
                    "locks": {
                        "conn": lock(&st.conn.0), "pages": lock(&st.pages),
                        "confirmations": lock(&st.confirmations), "closing": lock(&st.closing),
                        "device": lock(&st.device), "core_change": lock(&st.core_change),
                    },
                })
            );
        }
    });
}

fn probe_js(calls: &[&str]) -> String {
    let calls = json!(calls);
    format!(
        r#"(async () => {{
  const inv = window.__TAURI_INTERNALS__?.invoke;
  const out = {{ internals: typeof inv === "function", calls: {{}} }};
  for (const cmd of {calls}) {{
    try {{
      const v = await Promise.race([
        inv(cmd, {{}}),
        new Promise((_, r) => setTimeout(() => r(new Error("timed out")), 3000)),
      ]);
      out.calls[cmd] = {{ ok: true, detail: String(JSON.stringify(v)).slice(0, 4000) }};
    }} catch (e) {{
      out.calls[cmd] = {{ ok: false, detail: String(e).slice(0, 300) }};
    }}
  }}
  window.__pluxyProbe = out;
}})()"#
    )
}

pub(crate) fn wait_for<T>(what: &str, mut f: impl FnMut() -> Option<T>) -> Result<T, String> {
    let deadline = Instant::now() + WAIT;
    loop {
        beat(what);
        if let Some(v) = f() {
            return Ok(v);
        }
        if Instant::now() > deadline {
            return Err(format!("timed out waiting for {what}"));
        }
        std::thread::sleep(Duration::from_millis(200));
    }
}

pub(crate) fn eval(w: &Webview, expr: &str) -> Option<Value> {
    let (tx, rx) = mpsc::channel();
    w.eval_with_callback(format!("JSON.stringify({expr})"), move |raw| {
        let _ = tx.send(raw);
    })
    .ok()?;
    let raw = rx.recv_timeout(Duration::from_secs(5)).ok()?;
    let text: String = serde_json::from_str(&raw).ok()?;
    serde_json::from_str(&text).ok()
}

fn probe(w: &Webview, calls: &[&str]) -> Result<Value, String> {
    w.eval(probe_js(calls)).map_err(|e| e.to_string())?;
    wait_for("the probe", || {
        eval(w, "window.__pluxyProbe ?? null").filter(|v| !v.is_null())
    })
}

const AREA: &str = "(() => { const r = document.querySelector('[data-part=extension-frame]').getBoundingClientRect(); \
     return {x: r.left, y: r.top, width: r.width, height: r.height}; })()";

pub(crate) fn on_main<T: Send + 'static>(
    app: &AppHandle,
    f: impl FnOnce() -> T + Send + 'static,
) -> Option<T> {
    let (tx, rx) = mpsc::channel();
    app.run_on_main_thread(move || {
        let _ = tx.send(f());
    })
    .ok()?;
    rx.recv_timeout(Duration::from_secs(5)).ok()
}

#[cfg(not(target_os = "linux"))]
fn webview_bounds(w: &Webview) -> Option<crate::place::Bounds> {
    let r = w.bounds().ok()?;
    let scale = w.window().scale_factor().ok()?;
    let p = r.position.to_logical::<f64>(scale);
    let s = r.size.to_logical::<f64>(scale);
    Some(crate::place::Bounds {
        x: p.x,
        y: p.y,
        width: s.width,
        height: s.height,
    })
}

#[cfg(target_os = "linux")]
fn same_place(a: &Value, b: &Value) -> bool {
    ["x", "y", "width", "height"].iter().all(
        |k| matches!((a[k].as_f64(), b[k].as_f64()), (Some(a), Some(b)) if (a - b).abs() <= 2.0),
    )
}

fn within<T>(secs: u64, mut f: impl FnMut() -> Option<T>) -> Option<T> {
    let deadline = Instant::now() + Duration::from_secs(secs);
    loop {
        if let Some(v) = f() {
            return Some(v);
        }
        if Instant::now() > deadline {
            return None;
        }
        std::thread::sleep(Duration::from_millis(200));
    }
}

#[cfg(target_os = "linux")]
fn shrunk_page(app: &AppHandle, main: &Webview, label: &str) -> Value {
    let mut r = json!({});
    let size = app.get_window(WINDOW).and_then(|w| {
        let s = w.inner_size().ok()?;
        Some(s.to_logical::<f64>(w.scale_factor().ok()?))
    });
    let res = match size {
        Some(size) => shrunk_page_steps(app, main, label, size, &mut r),
        None => Err("no window size".into()),
    };
    let _ = main.eval(
        "{ document.getElementById('pluxy-test-spacer')?.remove(); \
         document.querySelector('[data-part=main]').scrollTop = 0; }",
    );
    if let (Some(size), Some(w)) = (size, app.get_window(WINDOW)) {
        let _ = w.set_size(size);
        let back = r["area_before"]["height"].as_f64();
        r["restored"] = json!(within(10, || {
            let h = eval(main, AREA)?["height"].as_f64()?;
            back.filter(|b| (b - h).abs() <= 2.0)
        })
        .is_some());
    }
    r["ok"] = json!(res.is_ok());
    if let Err(e) = res {
        r["error"] = json!(e);
    }
    r
}

#[cfg(target_os = "linux")]
fn shrunk_page_steps(
    app: &AppHandle,
    main: &Webview,
    label: &str,
    size: tauri::LogicalSize<f64>,
    r: &mut Value,
) -> Result<(), String> {
    let natural = |app: &AppHandle| {
        let l = label.to_string();
        on_main(app, move || crate::place::natural_height(&l)).flatten()
    };
    let placed = |app: &AppHandle| {
        let l = label.to_string();
        json!(on_main(app, move || crate::place::allocation(&l)).flatten())
    };
    let settled = |r: &mut Value, key: &str| -> bool {
        let mut last = (Value::Null, Value::Null);
        let ok = within(10, || {
            let area = eval(main, AREA)?;
            last = (area.clone(), placed(app));
            same_place(&last.0, &last.1).then_some(())
        })
        .is_some();
        r[key] = json!({"area": last.0, "placed": last.1, "ok": ok});
        ok
    };

    let before = eval(main, AREA).ok_or("no page area")?;
    let height = before["height"].as_f64().ok_or("no page area height")?;
    r["area_before"] = before.clone();
    r["natural_before"] = json!(natural(app));
    r["window"] = json!([size.width, size.height]);

    const SHRINK: f64 = 60.0;
    let w = app.get_window(WINDOW).ok_or("no window")?;
    w.set_size(tauri::LogicalSize::new(size.width, size.height - SHRINK))
        .map_err(|e| e.to_string())?;
    let shrunk = within(10, || {
        let a = eval(main, AREA)?;
        let h = a["height"].as_f64()?;
        ((height - SHRINK - h).abs() <= 2.0).then_some(a)
    })
    .ok_or("the page area did not shrink with the window")?;
    let new_height = shrunk["height"].as_f64().unwrap_or(0.0);
    if !r["natural_before"]
        .as_f64()
        .is_some_and(|n| n > new_height + 2.0)
    {
        return Err(format!(
            "the natural height {} is not taller than the shrunk area {new_height}",
            r["natural_before"]
        ));
    }
    let top = settled(&mut *r, "top");
    r["natural_after"] = json!(natural(app));

    let y = shrunk["y"].as_f64().unwrap_or(0.0);
    let scroll = (y / 2.0).floor();
    main.eval(format!(
        "{{ const s = document.createElement('div'); s.id = 'pluxy-test-spacer'; \
         s.style.height = (2 * innerHeight) + 'px'; \
         document.querySelector('[data-part=extension-frame]').after(s); \
         document.querySelector('[data-part=main]').scrollTop = {scroll}; }}"
    ))
    .map_err(|e| e.to_string())?;
    within(10, || {
        eval(main, AREA)?["y"]
            .as_f64()
            .filter(|now| (now - (y - scroll)).abs() <= 1.0)
    })
    .ok_or("the pane did not scroll")?;
    r["scroll"] = json!(scroll);
    let scrolled = settled(&mut *r, "scrolled");
    if top && scrolled {
        Ok(())
    } else {
        Err("the page webview is not allocated its page area".into())
    }
}

fn run(app: &AppHandle) -> Result<(), String> {
    #[cfg(native_stack)]
    admission::set_app(app);
    if std::env::var_os("PLUXY_APP_TEST_STARTUP").is_none()
        && std::env::var_os("PLUXY_APP_TEST_CORE_SOURCE").is_none()
        && std::env::var_os("PLUXY_APP_TEST_SETUP").is_none()
    {
        install_bundled(app)?;
    }
    #[cfg(target_os = "linux")]
    if let Ok(stage) = std::env::var("PLUXY_APP_TEST_ACCESS_STAGE") {
        return access::run(app, &stage);
    }
    #[cfg(target_os = "linux")]
    if let Ok(stage) = std::env::var("PLUXY_APP_TEST_WINDOW") {
        return window::run(app, &stage);
    }
    if let Ok(stage) = std::env::var("PLUXY_APP_TEST_PRIVACY") {
        return privacy::run(app, &stage);
    }
    if let Ok(stage) = std::env::var("PLUXY_APP_TEST_THEMES") {
        return themes::run(app, &stage);
    }
    #[cfg(target_os = "linux")]
    if let Ok(stage) = std::env::var("PLUXY_APP_TEST_SETUP") {
        return setup::run(app, &stage);
    }
    if let Ok(stage) = std::env::var("PLUXY_APP_TEST_STARTUP") {
        return startup(app, &stage);
    }
    if std::env::var("PLUXY_APP_TEST_ROTATION_RESTART").is_ok() {
        return rotation_test::after_restart(app);
    }
    let main = wait_for("the window", || app.get_webview(MAIN))?;
    if std::env::var_os("PLUXY_APP_TEST_CORE_SOURCE").is_some() {
        wait_for("the window's IPC", || {
            eval(
                &main,
                "typeof window.__TAURI_INTERNALS__?.invoke === 'function'",
            )
            .filter(|v| v == true)
        })?;
        core_updates::run(app, &main)?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    wait_for("the window's shell", || {
        eval(
            &main,
            "document.querySelector('[data-part=nav], [data-part=setup-focus]') !== null",
        )
        .filter(|v| v == true)
    })?;
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_UPDATE") {
        return crate::update_native::run(app, &main, dir.into());
    }
    #[cfg(native_stack)]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_ADMISSION") {
        admission::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(native_stack)]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_ROUTING") {
        routing::run(app, &main, dir.clone().into())?;
        jobs::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(native_stack)]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_VAULT") {
        vault::run(app, &main, dir.clone().into())?;
        client_key::run(app, &main, dir.into())?;
        #[cfg(not(target_os = "linux"))]
        core_alias::run(app, &main)?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_SPAWN") {
        spawn::run(app, &main, dir.clone().into())?;
        spawn_keys::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(native_stack)]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_LAUNCHER") {
        launcher::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(native_stack)]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_OPEN") {
        open::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_CLAUDE_CODE") {
        claude_code::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_CODEX") {
        codex::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_CLAUDE_DESKTOP") {
        claude_desktop::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_OPENCODE") {
        opencode::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_OMP") {
        omp::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_GROK") {
        grok::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_HERMES") {
        hermes::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_PI") {
        pi::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_SESSIONS") {
        sessions::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_TRANSACTIONS") {
        transactions::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_USAGE") {
        usage::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(file) = std::env::var("PLUXY_APP_TEST_HOME_VIEW") {
        home_view::run(app, &main, std::path::Path::new(&file))?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(target_os = "linux")]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_SAVE") {
        save::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    #[cfg(native_stack)]
    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_PROGRAM") {
        program::run(app, &main, std::path::PathBuf::from(&dir))?;
        swap::run(app, &main, dir.into())?;
        log("quit", json!({}));
        crate::quit(app);
        return Ok(());
    }
    log("main", probe(&main, &window_calls())?);
    main.eval(
        "window.__TAURI_INTERNALS__.invoke('connection_get').then((c) => window.__TAURI_INTERNALS__.invoke('core_call', {method: 'GET', path: '/status', body: null, core: c.connection}))\
         .then((r) => { window.__pluxyStatus = {status: r.status}; }, (e) => { window.__pluxyStatus = {error: String(e)}; })",
    )
    .map_err(|e| e.to_string())?;
    log(
        "status",
        wait_for("the status call", || {
            eval(&main, "window.__pluxyStatus ?? null").filter(|v| !v.is_null())
        })?,
    );

    if let Ok(page) = std::env::var("PLUXY_APP_TEST_PAGE") {
        main.eval(format!("location.hash = {}", json!(format!("#/{page}"))))
            .map_err(|e| e.to_string())?;
        let label = wait_for("a page webview", || {
            app.state::<App>()
                .pages
                .lock()
                .unwrap()
                .labels()
                .first()
                .cloned()
        })?;
        let wv = wait_for("the page webview", || app.get_webview(&label))?;
        wait_for("the page's frame", || {
            eval(&wv, "document.querySelector('iframe')?.src ?? null").filter(|v| v.is_string())
        })?;
        let every = every_command();
        let all: Vec<&str> = every.iter().map(String::as_str).collect();
        let mut r = probe(&wv, &all)?;
        r["label"] = json!(label);
        r["url"] = eval(&wv, "location.href").unwrap_or(Value::Null);
        r["area"] = eval(&main, AREA).unwrap_or(Value::Null);
        #[cfg(target_os = "linux")]
        let placed = {
            let l = label.clone();
            on_main(app, move || crate::place::allocation(&l)).flatten()
        };
        #[cfg(not(target_os = "linux"))]
        let placed = webview_bounds(&wv);
        r["placed"] = json!(placed);
        log("page", r);
        #[cfg(target_os = "linux")]
        log("page_allocation", shrunk_page(app, &main, &label));
        channel_open(app, &main, &label)?;
        crate::confirmation::native::run(app, &main, &wv)?;

        let ext = page
            .trim_start_matches("ext/")
            .rsplit_once('/')
            .map_or("", |(ext, _)| ext)
            .to_string();
        let caller = app.state::<App>().conn.grab().caller();
        let report = wait_for("the page's report", || {
            let r = caller.call("GET", &format!("/extensions/{ext}/config"), None);
            r.body?["values"]["report"]
                .as_str()
                .filter(|s| !s.is_empty())
                .map(String::from)
        })?;
        log(
            "frame",
            serde_json::from_str(&report).unwrap_or(json!(report)),
        );
        wv.eval("window.addEventListener('message',e=>{if(e.data?.nativeHashChanged)window.__nativeHashChanged=true;});document.querySelector('iframe').contentWindow.postMessage({nativeHash:true},'*')")
            .map_err(|e| e.to_string())?;
        wait_for("frame location hash change", || {
            eval(&wv, "window.__nativeHashChanged === true").filter(|v| v == true)
        })?;
        std::thread::sleep(Duration::from_millis(200));
        if app
            .state::<App>()
            .pages
            .lock()
            .unwrap()
            .document_closed(&label)
        {
            return Err("fragment navigation closed admission".into());
        }
        // https://github.com/tauri-apps/wry/pull/1874
        wv.eval(format!(
            "window.__frameInvoked = null; window.addEventListener('message', e => {{ if (e.data?.nativeInvoked) window.__frameInvoked = e.data.nativeInvoked; }}); document.querySelector('iframe').contentWindow.postMessage({{nativeInvoke: {}}}, '*')",
            json!(all)
        ))
        .map_err(|e| e.to_string())?;
        log(
            "frame_invoke",
            wait_for("the frame's calls", || {
                eval(&wv, "window.__frameInvoked ?? null").filter(|v| !v.is_null())
            })?,
        );
        wv.eval("{ const original=window.fetch; window.fetch=(u,o)=>o?.body && JSON.parse(o.body).type==='closed' ? Promise.resolve(new Response('',{status:204})) : original(u,o); const frame=document.querySelector('iframe');const next=new URL(frame.src);next.hash='';next.search='?native-second';frame.src=next.href; }").map_err(|e|e.to_string())?;
        wait_for("native HTTP frame navigation closure", || {
            app.state::<App>()
                .pages
                .lock()
                .unwrap()
                .document_closed(&label)
                .then_some(())
        })?;
        wv.eval("fetch('/frame').then(r=>r.json()).then(info=>fetch('/send',{method:'POST',body:JSON.stringify({generation:info.generation,type:'call',data:{v:0,id:'after-http-navigation',method:'theme.get',params:null}})})).then(r=>window.__navStatus=r.status)").map_err(|e|e.to_string())?;
        let status = wait_for("HTTP navigation refusal", || {
            eval(&wv, "window.__navStatus ?? null").filter(|v| v.is_number())
        })?;
        if status != 409 {
            return Err("HTTP frame navigation left native calls open".into());
        }
        wait_for("window closed state", || {
            eval(&main,"document.querySelector('[data-part=extension-frame]')?.dataset.phase === 'closed' && document.body.innerText.includes('Reload')").filter(|v|v==true)
        })?;
        log(
            "http_navigation",
            json!({"native_closed":true,"status":status,"wrapper_closed_suppressed":true,"window_closed":true,"fragment_open":true}),
        );
        log("frame_offsite", frame_offsite(app, &main, &page)?);
    }

    key_entry_test::check(app, &main)?;
    let main = rotation_test::check(app, &main)?;
    #[cfg(not(target_os = "linux"))]
    let main = key_entry_test::owner_gone(app, &main)?;
    log("input", ui::input_counts());
    ingress::run(app, &main)?;
    #[cfg(target_os = "linux")]
    {
        let every = every_command();
        let all: Vec<&str> = every.iter().map(String::as_str).collect();
        crate::release_native::run(app, &main, |w| probe(w, &all))?;
    }

    if let Ok(dir) = std::env::var("PLUXY_APP_TEST_DEVICE") {
        device::run(app, &main, dir.into())?;
    }

    if let Ok(f) = std::env::var("PLUXY_APP_TEST_HOLD") {
        wait_for("the hold file", || {
            std::path::Path::new(&f).exists().then_some(())
        })?;
    }
    let window = app.get_window(WINDOW).ok_or("no window")?;
    window.close().map_err(|e| e.to_string())?;
    wait_for("the window to close", || {
        app.get_window(WINDOW).is_none().then_some(())
    })?;
    let left: Vec<String> = app.webviews().keys().cloned().collect();
    log(
        "closed",
        json!({
            "webviews": left,
            "tray": app.state::<App>().tray.built(),
            "core_pid": app.state::<App>().conn.grab().core_pid(),
        }),
    );

    if let Ok(f) = std::env::var("PLUXY_APP_TEST_QUIT") {
        let deadline = Instant::now() + Duration::from_secs(300);
        loop {
            write_state(app);
            if std::path::Path::new(&f).exists() {
                break;
            }
            if Instant::now() > deadline {
                return Err("timed out waiting for the quit file".into());
            }
            std::thread::sleep(Duration::from_millis(200));
        }
    }
    log("quit", json!({}));
    crate::quit(app);
    Ok(())
}

fn install_bundled(app: &AppHandle) -> Result<(), String> {
    let state = app.state::<App>();
    let (managed, caller) = {
        let mut conn = state.conn.grab();
        let managed =
            conn.view().mode == Some(crate::conn::Mode::Managed) && conn.core_pid().is_some();
        (managed, conn.caller())
    };
    if !managed {
        return Ok(());
    }
    let registries = wait_for("the core's registries", || {
        let r = caller.call("GET", "/registries", None);
        (r.status == 200).then_some(r.body).flatten()
    })?;
    let installed = caller
        .call("GET", "/packages", None)
        .body
        .unwrap_or_default();
    let have = |id: &str| {
        installed["packages"]
            .as_array()
            .is_some_and(|ps| ps.iter().any(|p| p["id"] == id))
    };
    let mut done = vec![];
    for reg in registries["registries"].as_array().into_iter().flatten() {
        if reg["name"] != "bundled" {
            continue;
        }
        for p in reg["packages"].as_array().into_iter().flatten() {
            let id = p["id"].as_str().unwrap_or_default();
            if id.is_empty() || have(id) {
                continue;
            }
            let body = json!({"id": id, "registry": "bundled", "enable": true});
            let r = caller.call("POST", "/packages", Some(&body));
            if r.status != 200 {
                return Err(format!("installing {id} from the bundled registry: {r:?}"));
            }
            done.push(id.to_string());
        }
    }
    if !done.is_empty() {
        let main = wait_for("the window", || app.get_webview(MAIN))?;
        main.eval(
            "window.__beforeReload = true; window.__reloadAsked = Date.now(); location.reload()",
        )
        .map_err(|e| e.to_string())?;
        wait_for("the window to load again", || {
            let _ = main.eval(
                "if (window.__beforeReload && Date.now() - (window.__reloadAsked ?? 0) > 3000) \
                 { window.__reloadAsked = Date.now(); location.reload(); }",
            );
            (eval(
                &main,
                "window.__beforeReload === undefined && document.readyState === 'complete' \
                 && typeof window.__TAURI_INTERNALS__?.invoke === 'function'",
            ) == Some(json!(true)))
            .then_some(())
        })?;
    }
    log("bundled_installed", json!({ "ids": done }));
    Ok(())
}

fn window_state(app: &AppHandle) -> Value {
    match app.get_window(WINDOW) {
        Some(w) => json!({
            "exists": true,
            "visible": w.is_visible().unwrap_or(false),
            "minimized": w.is_minimized().unwrap_or(false),
            "focused": w.is_focused().unwrap_or(false),
            "size": w.scale_factor().ok().zip(w.inner_size().ok()).map(|(f, s)| {
                let s = s.to_logical::<f64>(f);
                json!([s.width.round(), s.height.round()])
            }),
            "position": w.outer_position().ok().map(|p| json!([p.x, p.y])),
        }),
        None => json!({"exists": false}),
    }
}

fn instances(app: &AppHandle) -> Result<(), String> {
    wait_for("the window", || app.get_webview(MAIN))?;
    log(
        "up",
        json!({
            "window": window_state(app),
            "tray": app.state::<App>().tray.built(),
            "core_pid": app.state::<App>().conn.grab().core_pid(),
        }),
    );
    for line in std::io::stdin().lines() {
        let line = line.map_err(|e| e.to_string())?;
        match line.trim() {
            "state" => {}
            "hide" => app
                .get_window(WINDOW)
                .ok_or("no window")?
                .hide()
                .map_err(|e| e.to_string())?,
            "close" => {
                app.get_window(WINDOW)
                    .ok_or("no window")?
                    .close()
                    .map_err(|e| e.to_string())?;
                wait_for("the window to close", || {
                    app.get_window(WINDOW).is_none().then_some(())
                })?;
            }
            "quit" => {
                crate::quit(app);
                return Ok(());
            }
            other if other.starts_with("resize ") || other.starts_with("move ") => {
                let (name, rest) = other.split_once(' ').expect("checked above");
                let n: Vec<f64> = rest.split(' ').filter_map(|v| v.parse().ok()).collect();
                let [a, b] = n[..] else {
                    return Err(format!("{name} takes two numbers: {other:?}"));
                };
                let w = app.get_window(WINDOW).ok_or("no window")?;
                if name == "resize" {
                    w.set_size(tauri::LogicalSize::new(a, b))
                } else {
                    w.set_position(tauri::PhysicalPosition::new(a as i32, b as i32))
                }
                .map_err(|e| e.to_string())?;
                std::thread::sleep(Duration::from_millis(500));
            }
            other => return Err(format!("unknown command {other:?}")),
        }
        log("state", window_state(app));
    }
    crate::quit(app);
    Ok(())
}

fn startup(app: &AppHandle, stage: &str) -> Result<(), String> {
    if stage == "enable" || stage == "disable" {
        let main = wait_for("the startup settings window", || app.get_webview(MAIN))?;
        let enabled = stage == "enable";
        main.eval(format!(
            "window.__TAURI_INTERNALS__.invoke('startup_set', {{ preferences: {{ autostart_enabled: {enabled}, silent_start_enabled: false, start_core_on_launch: true }} }}).then((v) => {{ window.__startupResult = {{ ok: true, value: v }}; }}, (e) => {{ window.__startupResult = {{ error: String(e) }}; }})"
        )).map_err(|e| e.to_string())?;
        let result = wait_for("saving startup settings", || {
            eval(&main, "window.__startupResult ?? null").filter(|v| !v.is_null())
        })?;
        if result["ok"] != true {
            return Err(format!("startup settings command failed: {result}"));
        }
    }
    if let Some(main) = app.get_webview(MAIN) {
        let ready = if cfg!(target_os = "linux") {
            "document.querySelector('[data-part=nav]') !== null || document.querySelector('[data-part=setup-focus]') !== null"
        } else {
            "document.querySelector('[data-part=nav]') !== null || document.querySelector('[data-part=setup-focus]') !== null || document.querySelector('[data-part=state-pane]') !== null || document.querySelector('[data-part=first-launch]') !== null"
        };
        wait_for("startup window shell", || {
            eval(&main, ready).filter(|v| v == true)
        })?;
    }
    let connection = app.state::<App>().conn.grab().view();
    log(
        "startup",
        json!({
            "app_pid": std::process::id(),
            "autostart": std::env::args_os().any(|a| a == "--autostart"),
            "windows": app.windows().len(),
            "webviews": app.webviews().len(),
            "tray": app.state::<App>().tray.built(),
            "core_pid": connection.core.and_then(|c| c.pid),
        }),
    );
    if let Ok(file) = std::env::var("PLUXY_APP_TEST_STARTUP_CONTINUE") {
        wait_for("startup process and tray inspection", || {
            write_state(app);
            std::path::Path::new(&file).exists().then_some(())
        })?;
    }
    crate::quit(app);
    Ok(())
}

fn write_state(app: &AppHandle) {
    let Ok(path) = std::env::var("PLUXY_APP_TEST_STATE") else {
        return;
    };
    let view = app.state::<App>().conn.grab().view();
    let snapshot = json!({"app_pid": std::process::id(), "view": view,
        "webviews": app.webviews().len(), "window": app.get_window(WINDOW).is_some()});
    crate::managed::write_private(
        std::path::Path::new(&path),
        &serde_json::to_vec(&snapshot).unwrap(),
    )
    .expect("write test state");
}

pub(crate) fn tray_hold(action: &str) {
    let Ok(f) = std::env::var("PLUXY_APP_TEST_TRAY_HOLD") else {
        return;
    };
    let f = std::path::Path::new(&f);
    if !f.exists() {
        return;
    }
    log("tray-held", json!({"action": action}));
    let deadline = Instant::now() + WAIT;
    while f.exists() && Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(50));
    }
}

static CORE_EXITS: AtomicUsize = AtomicUsize::new(0);
static EARLY_EXIT_HELD: AtomicBool = AtomicBool::new(false);

pub(crate) fn core_exit_seen() {
    CORE_EXITS.fetch_add(1, Ordering::SeqCst);
}

pub(crate) fn hold_for_early_exit() {
    if std::env::var_os("PLUXY_APP_TEST_EARLY_EXIT").is_none() {
        return;
    }
    let seen = wait_for("the core's exit callback", || {
        (CORE_EXITS.load(Ordering::SeqCst) > 0).then_some(())
    });
    log("early_exit_held", json!({"callback_ran": seen.is_ok()}));
    EARLY_EXIT_HELD.store(true, Ordering::SeqCst);
}

fn early_exit(app: &AppHandle) -> Result<(), String> {
    let deadline = Instant::now() + Duration::from_secs(20);
    let view = loop {
        let v = app.state::<App>().conn.grab().view();
        let running = v
            .core
            .as_ref()
            .is_some_and(|c| c.state == "running" && c.pid.is_some());
        let held = EARLY_EXIT_HELD.load(Ordering::SeqCst);
        if (held && running) || Instant::now() > deadline {
            break v;
        }
        std::thread::sleep(Duration::from_millis(200));
    };
    log("early_exit", json!({"view": view}));
    crate::quit(app);
    Ok(())
}

fn started(app: &AppHandle) -> Result<(), String> {
    wait_for("the app to have started pluxy", || {
        let v = app.state::<App>().conn.read();
        let busy = v.core.is_some_and(|c| c.state == "recovering");
        (!v.starting && !busy).then_some(())
    })
}

pub fn start(app: AppHandle) {
    beat("start");
    #[cfg(not(target_os = "linux"))]
    watch_stalls(app.clone());
    std::thread::spawn(move || {
        let result = if std::env::var_os("PLUXY_APP_TEST_EARLY_EXIT").is_some() {
            early_exit(&app)
        } else if let Err(e) = started(&app) {
            Err(e)
        } else if let Ok(what) = std::env::var("PLUXY_APP_TEST_BUNDLED") {
            bundled::run(&app, &what)
        } else if std::env::var_os("PLUXY_APP_TEST_INSTANCES").is_some() {
            instances(&app)
        } else {
            run(&app)
        };
        if let Err(e) = result {
            let shown = app.get_webview(MAIN).and_then(|m| {
                eval(
                    &m,
                    "({href: location.href, text: document.body.innerText.slice(0, 2000)})",
                )
            });
            let pages: Vec<Value> = app
                .webviews()
                .into_iter()
                .filter(|(l, _)| l != MAIN)
                .map(|(l, w)| {
                    json!({"label": l, "shown": eval(&w, "({href: location.href, html: document.documentElement.outerHTML.slice(0, 1000)})")})
                })
                .collect();
            let shown = shown.unwrap_or_else(
                || json!({"no_answer": "the window's webview answered no script within 5 s"}),
            );
            log(
                "failed",
                json!({"error": e, "window": shown, "pages": pages}),
            );
            crate::quit(&app);
        }
    });
}
