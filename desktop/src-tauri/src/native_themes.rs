use super::{eval, log};
use crate::MAIN;
use serde_json::{json, Value};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager};

const THEME: &str = include_str!("../../../ui/tests/fixtures/t3-docs-nightfall.json");
const ID: &str = "t3/nightfall";
const NAME: &str = "Nightfall";
const CANVAS: [i64; 3] = [0x1a, 0x1b, 0x26];
const PASTE: &str = "Or paste a theme file";

#[derive(Default)]
struct Checks {
    failed: usize,
}

impl Checks {
    fn check(&mut self, ok: bool, what: impl Into<String>) -> bool {
        let what = what.into();
        log("themes_check", json!({"ok": ok, "what": what}));
        if !ok {
            self.failed += 1;
        }
        ok
    }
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
        std::thread::sleep(Duration::from_millis(100));
    }
}

fn main_eval(app: &AppHandle, expr: &str) -> Option<Value> {
    eval(&app.get_webview(MAIN)?, expr)
}

fn until(app: &AppHandle, secs: u64, expr: &str) -> bool {
    within(secs, || {
        (main_eval(app, expr) == Some(json!(true))).then_some(())
    })
    .is_some()
}

const PAINT: &str = r#"(() => {
  const style = getComputedStyle(document.documentElement);
  const ctx = document.createElement('canvas').getContext('2d');
  const paint = (name) => {
    const value = style.getPropertyValue(name).trim();
    ctx.clearRect(0, 0, 1, 1);
    ctx.fillStyle = '#000000';
    ctx.fillStyle = value;
    ctx.fillRect(0, 0, 1, 1);
    return { value, rgb: [...ctx.getImageData(0, 0, 1, 1).data.slice(0, 3)] };
  };
  return { bg: paint('--px-color-bg'), canvas: paint('--app-theme-canvas'), dark: document.documentElement.classList.contains('dark') };
})()"#;

fn is_canvas(v: &Value) -> bool {
    let Some(rgb) = v["rgb"].as_array() else {
        return false;
    };
    rgb.len() == 3
        && rgb
            .iter()
            .zip(CANVAS)
            .all(|(got, want)| got.as_i64().is_some_and(|g| (g - want).abs() <= 1))
}

fn painted(c: &mut Checks, app: &AppHandle, when: &str) {
    let seen = within(30, || {
        let v = main_eval(app, PAINT)?;
        (is_canvas(&v["bg"]) && is_canvas(&v["canvas"]) && v["dark"] == true).then_some(v)
    });
    let v = seen
        .clone()
        .or_else(|| main_eval(app, PAINT))
        .unwrap_or(Value::Null);
    c.check(
        is_canvas(&v["bg"]),
        format!(
            "{when}: --px-color-bg is the file's canvas #1a1b26 ({})",
            v["bg"]
        ),
    );
    c.check(
        is_canvas(&v["canvas"]),
        format!(
            "{when}: --app-theme-canvas is the file's canvas #1a1b26 ({})",
            v["canvas"]
        ),
    );
    c.check(
        v["dark"] == true,
        format!("{when}: the root has class dark"),
    );
}

fn themes_page(c: &mut Checks, app: &AppHandle) -> bool {
    let _ = main_eval(app, "(location.hash = '#/settings/themes', true)");
    c.check(
        until(
            app,
            30,
            "document.querySelector('[role=radiogroup] [data-part=card]') !== null",
        ),
        "the Themes page opens with its picker",
    )
}

fn chosen(c: &mut Checks, app: &AppHandle, when: &str) {
    let expr = format!(
        "[...document.querySelectorAll('[role=radiogroup] [data-part=card]')].some((e) => e.querySelector('.theme-name')?.textContent === {} && e.querySelector('input[type=radio]')?.checked === true)",
        json!(NAME)
    );
    c.check(
        until(app, 15, &expr),
        format!("{when}: the picker lists {NAME}, chosen"),
    );
}

fn shell(c: &mut Checks, app: &AppHandle) -> bool {
    c.check(
        until(
            app,
            60,
            "document.querySelector('[data-part=nav], [data-part=setup-focus]') !== null",
        ),
        "the window shows the app's shell",
    )
}

fn paste(c: &mut Checks, app: &AppHandle) -> bool {
    let fill = format!(
        r#"(() => {{
  const label = [...document.querySelectorAll('label')].find((l) => l.textContent.trim() === {paste});
  const box = label && document.getElementById(label.htmlFor);
  if (!box) return false;
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(box, {theme});
  box.dispatchEvent(new Event('input', {{ bubbles: true }}));
  return true;
}})()"#,
        paste = json!(PASTE),
        theme = json!(THEME),
    );
    if !c.check(
        main_eval(app, &fill) == Some(json!(true)),
        format!("the Themes page has \"{PASTE}\""),
    ) {
        return false;
    }
    let press = format!(
        r#"(() => {{
  const label = [...document.querySelectorAll('label')].find((l) => l.textContent.trim() === {paste});
  const add = label?.closest('form')?.querySelector('button[type=submit]');
  if (!add || add.disabled || add.textContent.trim() !== 'Add') return false;
  add.click();
  return true;
}})()"#,
        paste = json!(PASTE),
    );
    c.check(
        until(app, 10, &press),
        "Add is enabled with the file pasted, and pressed",
    )
}

fn stored(app: &AppHandle) -> Option<Value> {
    let _ = main_eval(
        app,
        "(window.__pluxyThemes = null, window.__TAURI_INTERNALS__.invoke('connection_get').then((c) => window.__TAURI_INTERNALS__.invoke('core_call', { method: 'GET', path: '/themes', body: null, core: c.connection })).then((r) => { window.__pluxyThemes = r; }, (e) => { window.__pluxyThemes = { error: String(e) }; }), true)",
    );
    within(10, || {
        main_eval(app, "window.__pluxyThemes").filter(|v| !v.is_null())
    })
}

fn add(c: &mut Checks, app: &AppHandle) {
    if !shell(c, app) || !themes_page(c, app) || !paste(c, app) {
        return;
    }
    let added = until(
        app,
        15,
        &format!(
            "document.body.innerText.includes({})",
            json!(format!("Added and turned on {NAME}."))
        ),
    );
    let notices = main_eval(
        app,
        "[...document.querySelectorAll('[role=alert], [role=status]')].map((e) => e.textContent).join(' | ')",
    )
    .unwrap_or(Value::Null);
    c.check(
        added,
        format!("the page says {NAME} was added and turned on (notices: {notices})"),
    );
    painted(c, app, "added");
    chosen(c, app, "added");
    let r = stored(app).unwrap_or(Value::Null);
    let has = r["body"]["themes"]
        .as_array()
        .is_some_and(|t| t.iter().any(|t| t["id"] == ID && t["name"] == NAME));
    c.check(
        r["status"] == 200 && r["body"]["current"] == ID && has,
        format!("GET /themes through the app's host has {ID} stored and current ({r})"),
    );
    export(c, app);
}

fn export(c: &mut Checks, app: &AppHandle) {
    let press = "(() => { const b = [...document.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Save theme file'); if (!b) return false; b.click(); return true; })()";
    if !c.check(
        main_eval(app, press) == Some(json!(true)),
        format!("the Themes page has Save theme file for {NAME}, pressed"),
    ) {
        return;
    }
    const SAVED: &str = "Saved to ";
    let said = within(15, || {
        main_eval(
            app,
            "[...document.querySelectorAll('[role=status]')].map((e) => e.textContent).find((t) => t.startsWith('Saved to ')) ?? null",
        )
        .and_then(|v| v.as_str().map(str::to_string))
    });
    let notices = main_eval(
        app,
        "[...document.querySelectorAll('[role=alert], [role=status]')].map((e) => e.textContent).join(' | ')",
    )
    .unwrap_or(Value::Null);
    if !c.check(
        said.is_some(),
        format!("the page says where {NAME} was saved (notices: {notices})"),
    ) {
        return;
    }
    let shown = said.unwrap_or_default()[SAVED.len()..].to_string();
    let downloads = app
        .path()
        .download_dir()
        .or_else(|_| app.path().home_dir().map(|home| home.join("Downloads")))
        .ok();
    let expected = downloads.as_ref().map(|d| d.join("nightfall.json"));
    let path = match shown.strip_prefix('…') {
        Some(short) => {
            let folder = downloads
                .as_ref()
                .and_then(|d| d.file_name())
                .and_then(|n| n.to_str())
                .unwrap_or_default();
            c.check(
                short.trim_start_matches(['/', '\\']).replace('\\', "/")
                    == format!("{folder}/nightfall.json"),
                format!(
                    "in privacy mode the page names only the folder and the file ({shown}, Downloads {downloads:?})"
                ),
            );
            expected.clone().unwrap_or_default()
        }
        None => std::path::PathBuf::from(&shown),
    };
    c.check(
        Some(&path) == expected.as_ref(),
        format!(
            "the saved file is nightfall.json in the Downloads folder ({}, Downloads {downloads:?})",
            path.display()
        ),
    );
    let held = std::fs::read(&path)
        .ok()
        .and_then(|bytes| serde_json::from_slice::<Value>(&bytes).ok());
    c.check(
        held.is_some() && held == serde_json::from_str::<Value>(THEME).ok(),
        format!("the file at {} holds the theme file's JSON", path.display()),
    );
}

fn restart(c: &mut Checks, app: &AppHandle) {
    if !shell(c, app) {
        return;
    }
    painted(c, app, "after a restart");
    if !themes_page(c, app) {
        return;
    }
    chosen(c, app, "after a restart");
    painted(c, app, "after a restart, on the Themes page");
    std::thread::sleep(Duration::from_secs(10));
}

pub fn run(app: &AppHandle, stage: &str) -> Result<(), String> {
    let mut c = Checks::default();
    match stage {
        "add" => add(&mut c, app),
        "restart" => restart(&mut c, app),
        _ => return Err(format!("no themes stage {stage}")),
    }
    log("themes_report", json!({"stage": stage, "failed": c.failed}));
    crate::quit(app);
    Ok(())
}
