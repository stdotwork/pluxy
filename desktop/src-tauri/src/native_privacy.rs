use super::{eval, log};
use crate::{App, MAIN};
use serde_json::{json, Value};
use std::sync::Mutex;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager};

pub const AMP: &str = "$&abcdefghijk-project-77";
pub const AT: &str = "@x";
pub const EMAIL: &str = "alice.smith@example.com";
pub const EMAIL_ID: &str = "alice_smith_example_com";
const AMP_MASKED: &str = "$&***77";
const EMAIL_MASKED: &str = "al***@e***.com";
const RAW: &[&str] = &[
    "abcdefghijk",
    "alice.smith",
    "alice_smith",
    "example.com",
    AT,
];
const TOGGLE: &str = "[data-part=privacy-toggle]";
const SWITCH: &str = "[...document.querySelectorAll('[data-part=setting-row]')].find((r) => r.querySelector('.setting-name')?.textContent === 'Hide names')?.querySelector('input[role=switch]')";
const PAGE: &str = "ext/test/probe/probe";

static DELIVERED: Mutex<Vec<Option<bool>>> = Mutex::new(Vec::new());

pub fn delivered(msg: &Value) {
    let privacy = if msg["type"] == "welcome" {
        &msg["data"]["theme"]["privacy"]
    } else if msg["type"] == "message" && msg["data"]["event"] == "theme" {
        &msg["data"]["data"]["privacy"]
    } else {
        return;
    };
    DELIVERED.lock().unwrap().push(privacy.as_bool());
}

#[derive(Default)]
struct Checks {
    failed: usize,
}

impl Checks {
    fn check(&mut self, ok: bool, what: impl Into<String>) -> bool {
        let what = what.into();
        log("privacy_check", json!({"ok": ok, "what": what}));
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

fn shown(app: &AppHandle) -> String {
    main_eval(
        app,
        "document.body.innerText + '\\n' + [...document.querySelectorAll('[title], [aria-label]')].map((e) => (e.getAttribute('title') ?? '') + '\\n' + (e.getAttribute('aria-label') ?? '')).join('\\n')",
    )
    .and_then(|v| v.as_str().map(String::from))
    .unwrap_or_default()
}

fn hidden(app: &AppHandle) -> bool {
    main_eval(
        app,
        &format!(
            "(() => {{ const e = document.querySelector({}); return !!e && e.getAttribute('aria-pressed') === 'true' && e.textContent.includes('Names hidden'); }})()",
            json!(TOGGLE)
        ),
    ) == Some(json!(true))
}

fn turn_on(c: &mut Checks, app: &AppHandle) {
    let _ = main_eval(app, "(location.hash = '#/settings/general', true)");
    c.check(
        until(app, 30, &format!("!!({SWITCH})")),
        "General has the Hide names switch",
    );
    let clicked = main_eval(
        app,
        &format!("(() => {{ ({SWITCH}).click(); return true; }})()"),
    ) == Some(json!(true));
    c.check(clicked, "the Hide names switch was pressed");
    c.check(
        within(10, || hidden(app).then_some(())).is_some(),
        "the header strip shows the Names hidden button",
    );
    saved(c, app, true);
}

fn saved(c: &mut Checks, app: &AppHandle, on: bool) {
    let file = crate::privacy_file(app);
    c.check(
        within(10, || {
            file.as_ref()
                .is_ok_and(|f| crate::privacy::load(f) == on)
                .then_some(())
        })
        .is_some(),
        format!("privacy-mode.json saves the choice ({on})"),
    );
}

fn turn_off(c: &mut Checks, app: &AppHandle) {
    let clicked = main_eval(
        app,
        &format!(
            "(() => {{ const e = document.querySelector({}); if (!e) return false; e.click(); return true; }})()",
            json!(TOGGLE)
        ),
    ) == Some(json!(true));
    c.check(clicked, "the header strip has the Names hidden button");
    c.check(
        within(10, || (!hidden(app)).then_some(())).is_some(),
        "the Names hidden button goes when names show again",
    );
    saved(c, app, false);
}

const HOSTILE: [(&str, &str); 3] = [("privacy-amp", AMP), ("privacy-at", AT), (EMAIL_ID, EMAIL)];

fn row(app: &AppHandle, id: &str) -> Option<String> {
    main_eval(
        app,
        &format!(
            "document.querySelector('a.al-name[href=\"#/accounts?pick=' + encodeURIComponent({}) + '\"]')?.closest('[data-part=account-row]')?.textContent ?? null",
            json!(id)
        ),
    )
    .and_then(|v| v.as_str().map(String::from))
}

fn accounts(c: &mut Checks, app: &AppHandle) {
    let _ = main_eval(app, "(location.hash = '#/accounts', true)");
    c.check(
        within(30, || {
            HOSTILE
                .iter()
                .all(|(id, _)| row(app, id).is_some())
                .then_some(())
        })
        .is_some(),
        "the Accounts page lists the hostile accounts",
    );
}

fn labels_shown(c: &mut Checks, app: &AppHandle, when: &str) {
    for (id, label) in HOSTILE {
        c.check(
            row(app, id).is_some_and(|t| t.contains(label)),
            format!("{when}: the row of {id} shows its label {label}"),
        );
    }
}

fn raw_shown(c: &mut Checks, app: &AppHandle, key: &str) {
    let all = shown(app);
    for raw in [AMP, AT, EMAIL] {
        c.check(all.contains(raw), format!("privacy mode off shows {raw}"));
    }
    labels_shown(c, app, "privacy mode off");
    c.check(!all.contains(key), "the account's key is not in the window");
}

fn masked(c: &mut Checks, app: &AppHandle, key: Option<&str>, when: &str) {
    c.check(
        within(10, || shown(app).contains(AMP_MASKED).then_some(())).is_some(),
        format!("{when}: the $& label shows as {AMP_MASKED}"),
    );
    let all = shown(app);
    c.check(
        all.contains(EMAIL_MASKED),
        format!("{when}: the e-mail label and ID show as {EMAIL_MASKED}"),
    );
    for raw in RAW {
        c.check(
            !all.contains(raw),
            format!("{when}: {raw} is not shown, nor in a tooltip or name"),
        );
    }
    if let Some(key) = key {
        c.check(
            !all.contains(key),
            format!("{when}: the account's key is not in the window"),
        );
    }
}

fn add(c: &mut Checks, app: &AppHandle, id: &str, label: &str, key: &str) {
    let caller = app.state::<App>().conn.grab().caller();
    let body = json!({"id": id, "extension": "test/probe", "method": "api_key", "input": {"api_key": key, "label": label}});
    let r = caller.call("POST", "/accounts", Some(&body));
    c.check(
        r.status == 202,
        format!("core takes account {id} ({})", r.status),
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

fn deliveries(n: usize) -> Vec<Option<bool>> {
    within(20, || {
        let d = DELIVERED.lock().unwrap();
        (d.len() >= n).then(|| d.clone())
    })
    .unwrap_or_else(|| DELIVERED.lock().unwrap().clone())
}

fn first(c: &mut Checks, app: &AppHandle) {
    if !shell(c, app) {
        return;
    }
    let key = crate::managed::random_key();
    add(c, app, "privacy-amp", AMP, &key);
    add(c, app, "privacy-at", AT, &key);
    add(c, app, EMAIL_ID, EMAIL, &key);
    let caller = app.state::<App>().conn.grab().caller();
    let labelled = within(30, || {
        let r = caller.call("GET", "/accounts", None);
        let accounts = r.body?["accounts"].as_array()?.clone();
        let label = |id: &str| {
            accounts
                .iter()
                .find(|a| a["id"] == id)
                .and_then(|a| a["label"].as_str().map(String::from))
        };
        (label("privacy-amp")? == AMP && label("privacy-at")? == AT && label(EMAIL_ID)? == EMAIL)
            .then_some(())
    });
    c.check(
        labelled.is_some(),
        "core lists the accounts with their labels",
    );
    accounts(c, app);
    c.check(!hidden(app), "names start shown");
    raw_shown(c, app, &key);
    turn_on(c, app);
    accounts(c, app);
    masked(c, app, Some(&key), "privacy mode on");

    let _ = main_eval(
        app,
        &format!("(location.hash = {}, true)", json!(format!("#/{PAGE}"))),
    );
    let open = within(30, || {
        app.state::<App>()
            .pages
            .lock()
            .unwrap()
            .labels()
            .first()
            .cloned()
    });
    c.check(
        open.is_some(),
        "the extension page opens in a webview of its own",
    );
    let d = deliveries(1);
    c.check(
        d.first() == Some(&Some(true)),
        format!("the page's welcome says privacy is on ({d:?})"),
    );
    turn_off(c, app);
    let d = deliveries(2);
    c.check(
        d.last() == Some(&Some(false)),
        format!("a theme event tells the page it is off ({d:?})"),
    );
    turn_on(c, app);
    let _ = main_eval(
        app,
        &format!("(location.hash = {}, true)", json!(format!("#/{PAGE}"))),
    );
    let d = deliveries(3);
    c.check(
        d.last() == Some(&Some(true)),
        format!("a theme event tells the page it is on ({d:?})"),
    );
}

fn second(c: &mut Checks, app: &AppHandle) {
    if !shell(c, app) {
        return;
    }
    c.check(
        hidden(app),
        "after a restart names are hidden before anything is clicked",
    );
    accounts(c, app);
    masked(c, app, None, "after a restart");
    turn_off(c, app);
    c.check(
        within(10, || shown(app).contains(AMP).then_some(())).is_some(),
        "turned off, the $& label shows as it is",
    );
    let all = shown(app);
    for raw in [AT, EMAIL] {
        c.check(all.contains(raw), format!("turned off, {raw} shows again"));
    }
    labels_shown(c, app, "turned off");
}

fn damaged(c: &mut Checks, app: &AppHandle) {
    if !shell(c, app) {
        return;
    }
    c.check(
        hidden(app),
        "a damaged saved preference starts with names hidden",
    );
    accounts(c, app);
    masked(c, app, None, "with a damaged preference");
}

pub fn run(app: &AppHandle, stage: &str) -> Result<(), String> {
    let mut c = Checks::default();
    match stage {
        "first" => first(&mut c, app),
        "second" => second(&mut c, app),
        "damaged" => damaged(&mut c, app),
        _ => return Err(format!("no privacy stage {stage}")),
    }
    log(
        "privacy_report",
        json!({"stage": stage, "failed": c.failed}),
    );
    crate::quit(app);
    Ok(())
}
