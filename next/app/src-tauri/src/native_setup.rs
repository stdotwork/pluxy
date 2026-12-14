use super::{eval, log};
use crate::MAIN;
use serde_json::{json, Value};
use std::path::Path;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager};

const PICK: &str = "pluxy/claude";
const HOLD: Duration = Duration::from_secs(12);

#[derive(Default)]
struct Checks {
    failed: usize,
}

impl Checks {
    fn check(&mut self, ok: bool, what: impl Into<String>) -> bool {
        let what = what.into();
        log("setup_check", json!({"ok": ok, "what": what}));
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

fn shot(name: &str) {
    std::thread::sleep(HOLD);
    log("setup_shot", json!({ "name": name }));
}

fn core(app: &AppHandle, method: &str, path: &str) -> Value {
    let _ = main_eval(
        app,
        &format!(
            "(window.__pluxySetup = null, window.__TAURI_INTERNALS__.invoke('core_call', {{ method: {}, path: {}, body: null }}).then((r) => {{ window.__pluxySetup = r; }}, (e) => {{ window.__pluxySetup = {{ error: String(e) }}; }}), true)",
            json!(method),
            json!(path)
        ),
    );
    within(15, || {
        main_eval(app, "window.__pluxySetup").filter(|v| !v.is_null())
    })
    .unwrap_or(Value::Null)
}

fn page(app: &AppHandle) -> Value {
    main_eval(
        app,
        "({ hash: location.hash, title: document.querySelector('[data-part=page-title]')?.textContent ?? null })",
    )
    .unwrap_or(Value::Null)
}

const TOOL_ROW: &str = "[...document.querySelectorAll('[data-part=tool-row]')].find((e) => e.textContent.includes('Claude Code'))";
const PICK_ROW: &str =
    "document.querySelector('[data-part=setup-pick][data-pick=\"pluxy/claude\"]')";
const CURRENT_STEP: &str =
    "document.querySelector('[data-part=setup-step]')?.getAttribute('data-step') ?? null";

fn tool_row(app: &AppHandle) -> Value {
    main_eval(
        app,
        &format!("(() => {{ const row = {TOOL_ROW}; return row ? {{ links: [...row.querySelectorAll('a')].map((a) => [a.textContent.trim(), a.getAttribute('href')]), buttons: [...row.querySelectorAll('button')].map((b) => b.textContent.trim()) }} : null; }})()"),
    )
    .unwrap_or(Value::Null)
}

fn on_step(app: &AppHandle, secs: u64, step: &str) -> bool {
    until(app, secs, &format!("({CURRENT_STEP}) === {}", json!(step)))
}

fn press(app: &AppHandle, step: &str, label: &str) -> bool {
    until(
        app,
        10,
        &format!(
            "(() => {{ const s = document.querySelector('[data-part=setup-step][data-step=' + {step} + ']'); const b = s && [...s.querySelectorAll('button')].find((b) => b.textContent.trim() === {label}); if (!b || b.disabled) return false; b.click(); return true; }})()",
            step = json!(step),
            label = json!(label),
        ),
    )
}

fn go_step(app: &AppHandle, step: &str) -> bool {
    until(
        app,
        10,
        &format!(
            "(() => {{ const b = document.querySelector('[data-part=setup-rail] li[data-step=' + {step} + '] button'); if (!b) return false; b.click(); return true; }})()",
            step = json!(step),
        ),
    )
}

const REFUSED: &str = "Could not connect Claude Code. pluxy serves no model yet, and Claude Code needs one to start with: add an account first";
const FOCUSED: &str = "location.hash === '#/setup' && document.querySelector('[data-part=setup-focus] [data-part=page-title]')?.textContent === 'Set up pluxy' && document.querySelector('[data-part=nav]') === null";

fn press_any(app: &AppHandle, label: &str) -> bool {
    until(
        app,
        10,
        &format!(
            "(() => {{ const b = [...document.querySelectorAll('main button')].find((b) => b.textContent.trim() === {label}); if (!b || b.disabled) return false; b.click(); return true; }})()",
            label = json!(label),
        ),
    )
}

fn shell(c: &mut Checks, app: &AppHandle) -> bool {
    c.check(
        until(
            app,
            60,
            "document.querySelector('[data-part=nav]') !== null",
        ),
        "the window shows the app's shell",
    )
}

const LATER_CARD: &str = "(() => { const card = document.querySelector('[data-part=setup-later]'); return card?.textContent.includes('Finish setting up pluxy') === true && card.querySelector('a[href=\"#/setup\"]')?.textContent === 'Continue setup'; })()";

const LATER_STEPS: &str = "[...document.querySelectorAll('[data-part=setup-later] li')].map((li) => [li.childNodes[1]?.textContent, li.getAttribute('data-state')])";

fn first(c: &mut Checks, app: &AppHandle) {
    let opened = until(app, 60, FOCUSED);
    c.check(
        opened,
        format!(
            "the window opens on Setup by itself in the focused window: #/setup, \"Set up pluxy\", no navigation ({})",
            page(app)
        ),
    );
    if !opened {
        return;
    }
    let r = core(app, "GET", "/packages");
    c.check(
        r["status"] == 200
            && r["body"]["packages"]
                .as_array()
                .is_some_and(|p| p.is_empty()),
        format!("GET /packages through the app's host lists nothing installed at first ({r})"),
    );
    c.check(
        on_step(app, 15, "found"),
        format!(
            "the first screen is Found ({})",
            main_eval(app, CURRENT_STEP).unwrap_or(Value::Null)
        ),
    );
    c.check(
        until(
            app,
            5,
            "(() => { const li = document.querySelector('[data-part=setup-rail] li'); return li?.getAttribute('data-state') === 'done' && li.textContent.includes('Where it runs'); })()",
        ),
        "the rail starts with the app's own step, Where it runs, marked done",
    );
    c.check(
        until(
            app,
            30,
            "document.querySelector('[data-part=setup-step][data-step=found]')?.textContent.includes('Claude Code') === true",
        ),
        "Found lists Claude Code",
    );
    shot("found");

    if !c.check(
        press(app, "found", "Continue"),
        "\"Continue\" on Found is there, enabled, and pressed",
    ) {
        return;
    }
    c.check(
        on_step(app, 10, "install"),
        format!(
            "Install is next ({})",
            main_eval(app, CURRENT_STEP).unwrap_or(Value::Null)
        ),
    );
    let ticked = until(
        app,
        30,
        &format!("{PICK_ROW}?.querySelector('input[type=checkbox]')?.checked === true"),
    );
    c.check(ticked, "the Claude kind is ticked");
    c.check(
        until(
            app,
            5,
            &format!("{PICK_ROW}?.textContent.includes('Claude Code is installed on this computer') === true"),
        ),
        "the Claude kind says Claude Code is installed on this computer",
    );
    shot("install");

    if !c.check(
        press(app, "install", "Install Claude"),
        "\"Install Claude\" is there, enabled, and pressed",
    ) {
        return;
    }
    let added = on_step(app, 90, "accounts");
    let notices = main_eval(
        app,
        "[...document.querySelectorAll('[role=alert], [role=status]')].map((e) => e.textContent).join(' | ')",
    )
    .unwrap_or(Value::Null);
    c.check(
        added,
        format!("after Install, Accounts opens (notices: {notices})"),
    );
    let r = core(app, "GET", "/packages");
    let listed = r["body"]["packages"]
        .as_array()
        .is_some_and(|p| p.iter().any(|p| p["id"] == PICK && p["enabled"] == true));
    c.check(
        r["status"] == 200 && listed,
        format!("GET /packages through the app's host lists {PICK}, enabled ({r})"),
    );
    c.check(
        until(
            app,
            15,
            "document.querySelector('[data-part=setup-provider][data-provider=claude]') !== null",
        ),
        "Accounts has a block for Claude, the kind just installed",
    );
    shot("accounts");

    if !c.check(
        press(app, "accounts", "Skip for now") && on_step(app, 15, "tools"),
        "\"Skip for now\" on Accounts is pressed and Tools opens",
    ) {
        return;
    }
    let r = core(app, "GET", "/setup");
    c.check(
        r["status"] == 200
            && r["body"]["skipped"]
                .as_array()
                .is_some_and(|s| s.contains(&json!("accounts"))),
        format!(
            "GET /setup through the app's host records Accounts as skipped ({})",
            r["body"]["skipped"]
        ),
    );
    let (ok, row) = {
        let want = json!({ "links": [], "buttons": ["Connect"] });
        let row = within(20, || {
            let r = tool_row(app);
            (r == want).then_some(r)
        })
        .unwrap_or_else(|| tool_row(app));
        (row == want, row)
    };
    c.check(
        ok,
        format!("Claude Code's row on Tools offers Connect and nothing else ({row})"),
    );
    shot("tool");
    let ((pressed, refused), asked) = super::transactions::unasked(|| {
        let pressed = until(
            app,
            10,
            &format!("(() => {{ const b = [...({TOOL_ROW}?.querySelectorAll('button') ?? [])].find((b) => b.textContent.trim() === 'Connect'); if (!b || b.disabled) return false; b.click(); return true; }})()"),
        );
        let refused = pressed
            && until(
                app,
                30,
                &format!("(() => {{ const row = {TOOL_ROW}; return row?.querySelector('[data-part=tool-note]')?.textContent.trim() === '{REFUSED}' && [...row.querySelectorAll('button')].map((b) => b.textContent.trim()).join() === 'Connect'; }})()"),
            );
        (pressed, refused)
    });
    c.check(pressed, "Connect is pressed");
    let note = main_eval(
        app,
        &format!("{TOOL_ROW}?.querySelector('[data-part=tool-note]')?.textContent ?? null"),
    )
    .unwrap_or(Value::Null);
    c.check(
        refused && !asked,
        format!("with Accounts skipped, Connect is refused in place, with no native confirmation: the row says \"{REFUSED}\" and still offers Connect (note: {note}, row: {}, a native confirmation shown: {asked})", tool_row(app)),
    );
    let r = core(app, "GET", "/setup");
    let claude = r["body"]["found"]["clients"]
        .as_array()
        .and_then(|c| c.iter().find(|c| c["id"] == "claude-code"))
        .cloned()
        .unwrap_or(Value::Null);
    c.check(
        r["status"] == 200
            && claude["state"] == "not-configured"
            && claude["connected_by_pluxy"] != true,
        format!(
            "GET /setup through the app's host has Claude Code still not configured ({claude})"
        ),
    );
    shot("refused");

    let _ = main_eval(app, "(location.hash = '#/tools/claude-code', true)");
    c.check(
        until(
            app,
            30,
            "location.hash === '#/tools/claude-code' && document.querySelector('[data-tool=claude-code]') !== null && document.querySelector('[data-part=nav]') !== null",
        ),
        format!("the Claude Code page opens in the frame, with the navigation ({})", page(app)),
    );
    c.check(
        until(
            app,
            10,
            "(() => { const s = document.querySelector('[data-part=back-to-setup]'); const a = s?.querySelector('a'); return s?.textContent.startsWith('You are in the middle of setting up pluxy.') === true && a?.textContent === 'Back to setup' && a.getAttribute('href') === '#/setup'; })()",
        ),
        "while setup is unfinished, the Claude Code page says \"You are in the middle of setting up pluxy.\" with a \"Back to setup\" link to #/setup",
    );
    shot("back");
    let _ = main_eval(
        app,
        "(document.querySelector('[data-part=back-to-setup] a')?.click(), true)",
    );
    c.check(
        until(app, 30, FOCUSED),
        format!(
            "Back to setup opens Setup again in the focused window ({})",
            page(app)
        ),
    );

    if !c.check(
        press_any(app, "Finish later"),
        "\"Finish later\" is there, enabled, and pressed",
    ) {
        return;
    }
    c.check(
        until(
            app,
            30,
            "location.hash !== '#/setup' && document.querySelector('[data-part=page-title]')?.textContent === 'Home' && document.querySelector('[data-part=nav]') !== null",
        ),
        format!("Finish later lands on Home, in the frame ({})", page(app)),
    );
    c.check(
        until(app, 15, LATER_CARD),
        "Home has the \"Finish setting up pluxy\" card, with Continue setup",
    );
    c.check(
        main_eval(app, LATER_STEPS)
            == Some(json!([
                ["Install", "done"],
                ["Accounts", "todo"],
                ["Coding tools", "todo"]
            ])),
        "the card lists Install done, and Accounts and Coding tools still to do",
    );
    shot("later");
    let r = core(app, "GET", "/setup");
    c.check(
        r["status"] == 200 && r["body"]["first_run"] == false,
        format!(
            "GET /setup through the app's host has first_run false ({})",
            r["body"]["first_run"]
        ),
    );
}

fn second(c: &mut Checks, app: &AppHandle) {
    if !shell(c, app) {
        return;
    }
    let r = core(app, "GET", "/setup");
    c.check(
        r["status"] == 200 && r["body"]["first_run"] == false,
        format!(
            "GET /setup through the app's host still has first_run false ({})",
            r["body"]["first_run"]
        ),
    );
    let dashboard = until(
        app,
        30,
        "document.querySelector('[data-part=page-title]')?.textContent === 'Home'",
    );
    std::thread::sleep(Duration::from_secs(3));
    let stayed = main_eval(
        app,
        "location.hash !== '#/setup' && document.querySelector('[data-part=page-title]')?.textContent === 'Home'",
    ) == Some(json!(true));
    c.check(
        dashboard && stayed,
        format!("the next launch opens on Home, not Setup ({})", page(app)),
    );
    c.check(
        until(app, 15, LATER_CARD),
        "the next launch's Home still has the \"Finish setting up pluxy\" card",
    );

    let _ = main_eval(app, "(location.hash = '#/setup', true)");
    c.check(
        until(
            app,
            30,
            "document.querySelector('[data-part=page-title]')?.textContent === 'Setup' && document.querySelector('[data-part=setup-step]') !== null",
        ),
        format!("Setup, opened, is titled \"Setup\" and shows a step ({})", page(app)),
    );
    c.check(
        on_step(app, 15, "accounts"),
        format!(
            "Setup, finished earlier, opens on the first step not done, Accounts, skipped on the first run ({})",
            main_eval(app, CURRENT_STEP).unwrap_or(Value::Null)
        ),
    );
    let rail = main_eval(
        app,
        "[...document.querySelectorAll('[data-part=setup-rail] li')].map((li) => li.getAttribute('data-step') ?? 'before')",
    )
    .unwrap_or(Value::Null);
    c.check(
        rail == json!(["before", "found", "install", "accounts", "tools", "done"]),
        format!("the rail has the app's own step, then Found, Install, Accounts, Tools and Done ({rail})"),
    );
    let frame = main_eval(
        app,
        "({ later: [...document.querySelectorAll('button')].some((b) => b.textContent.trim() === 'Finish later'), \
         close: document.querySelector('[data-part=flow-frame] a[aria-label=\"Close setup\"]') !== null, \
         nav: document.querySelector('[data-part=nav]') !== null })",
    );
    c.check(
        frame == Some(json!({"later": false, "close": true, "nav": false})),
        format!("Setup, opened again, fills the window with \"Close setup\" and no \"Finish later\" button ({frame:?})"),
    );
    shot("finished");
    c.check(
        go_step(app, "install")
            && until(
                app,
                15,
                &format!("{PICK_ROW}?.getAttribute('data-state') === 'added'"),
            ),
        "Install, opened from the rail, shows Claude as installed",
    );

    // The same page in GTK's dark variant, which WebKitGTK reports as prefers-color-scheme: dark.
    let _ = app.run_on_main_thread(|| {
        use gtk::prelude::GtkSettingsExt;
        if let Some(s) = gtk::Settings::default() {
            s.set_gtk_application_prefer_dark_theme(true);
        }
    });
    let dark = until(
        app,
        15,
        "matchMedia('(prefers-color-scheme: dark)').matches && document.documentElement.classList.contains('dark')",
    );
    c.check(
        dark,
        "with GTK's dark variant the window paints dark (prefers-color-scheme and the root's dark class)",
    );
    shot("finished-dark");
}

const FOLDER_ID: &str = "local/paper";
const ASKED: &str = "Install Paper?";
const SHOWN: &str = "A plain off-white theme for reading.";
const NOW: &str = "A warmer paper, changed after it was shown.";
const CHANGED: &str = "It changed after you were shown it, so nothing was installed. This is what it is now: look at it again before you go ahead.";
const ADD_DIALOG: &str =
    "document.querySelector('dialog[open] [data-part=ext-add]')?.closest('dialog')";
const CONSENT: &str =
    "document.querySelector('dialog[open] [data-part=consent]')?.closest('dialog')";

fn write_paper(dir: &Path, summary: &str) -> std::io::Result<()> {
    std::fs::create_dir_all(dir.join("themes"))?;
    let manifest = json!({
        "manifest_version": 2,
        "id": FOLDER_ID,
        "version": "1.0.0",
        "title": "Paper",
        "summary": summary,
        "contributes": { "themes": ["themes/*.json"] },
    });
    let theme = json!({
        "theme_version": 0,
        "id": FOLDER_ID,
        "name": "Paper",
        "appearance": "light",
        "tokens": { "color.bg": "#f7f3ea", "color.surface": "#fffdf7", "color.text": "#2b2a26", "color.accent": "#8a5a2b" },
    });
    std::fs::write(dir.join("pluxy-extension.json"), manifest.to_string())?;
    std::fs::write(dir.join("themes").join("paper.json"), theme.to_string())
}

fn press_in(app: &AppHandle, dialog: &str, label: &str) -> bool {
    until(
        app,
        10,
        &format!(
            "(() => {{ const d = {dialog}; const b = d && [...d.querySelectorAll('button')].find((b) => b.textContent.trim() === {label}); if (!b || b.disabled) return false; b.click(); return true; }})()",
            label = json!(label),
        ),
    )
}

fn asking(summary: &str, notice: Option<&str>) -> String {
    let notice = match notice {
        Some(text) => format!(
            "[...c.querySelectorAll('[role=alert]')].some((e) => e.textContent === {})",
            json!(text)
        ),
        None => "c.querySelector('[role=alert]') === null".to_string(),
    };
    format!(
        "(() => {{ const d = {CONSENT}; const c = d?.querySelector('[data-part=consent]'); if (!c) return false; return document.getElementById(d.getAttribute('aria-labelledby'))?.textContent === {asked} && c.textContent.includes({summary}) && {notice} && [...d.querySelectorAll('button')].some((b) => b.textContent.trim() === 'Install anyway' && !b.disabled); }})()",
        asked = json!(ASKED),
        summary = json!(summary),
    )
}

fn shown_now(app: &AppHandle) -> Value {
    main_eval(
        app,
        &format!("(() => {{ const d = {CONSENT}; return d ? d.textContent : [...document.querySelectorAll('[role=alert]')].map((e) => e.textContent).join(' | '); }})()"),
    )
    .unwrap_or(Value::Null)
}

fn listed(app: &AppHandle) -> (Value, Option<Value>) {
    let r = core(app, "GET", "/packages");
    let found = r["body"]["packages"]
        .as_array()
        .and_then(|p| p.iter().find(|p| p["id"] == FOLDER_ID).cloned());
    (r, found)
}

fn consent(c: &mut Checks, app: &AppHandle) {
    if !shell(c, app) {
        return;
    }
    let folder = std::env::temp_dir().join("consent-paper");
    let path = folder.to_string_lossy().into_owned();
    if !c.check(
        write_paper(&folder, SHOWN).is_ok(),
        format!("the package folder {path} is written"),
    ) {
        return;
    }
    let _ = main_eval(app, "(location.hash = '#/extensions', true)");
    if !c.check(
        until(
            app,
            30,
            "(() => { const b = [...document.querySelectorAll('button')].find((b) => b.textContent.trim() === 'Add from a link, folder or file'); if (!b || b.disabled) return false; b.click(); return true; })()",
        ),
        format!("Extensions has \"Add from a link, folder or file\", pressed ({})", page(app)),
    ) {
        return;
    }
    let folder_tab = until(
        app,
        10,
        &format!("(() => {{ const d = {ADD_DIALOG}; const r = d && [...d.querySelectorAll('[data-part=segment]')].find((s) => s.textContent.trim() === 'Folder')?.querySelector('input[type=radio]'); if (!r) return false; if (!r.checked) r.click(); return r.checked; }})()"),
    );
    let typed = folder_tab
        && until(
            app,
            10,
            &format!(
                "(() => {{ const d = {ADD_DIALOG}; const l = d && [...d.querySelectorAll('label')].find((l) => l.textContent.trim() === 'Folder path'); const box = l && document.getElementById(l.htmlFor); if (!box) return false; Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(box, {path}); box.dispatchEvent(new Event('input', {{ bubbles: true }})); return box.value === {path}; }})()",
                path = json!(path),
            ),
        );
    if !c.check(
        typed && press_in(app, ADD_DIALOG, "Install"),
        format!("the add dialog takes the folder {path} under Folder, and Install is pressed"),
    ) {
        return;
    }
    let asked = until(app, 30, &asking(SHOWN, None));
    c.check(
        asked,
        format!(
            "an unverified folder opens the consent dialog \"{ASKED}\" with Install anyway, and its summary ({})",
            shown_now(app)
        ),
    );
    let (r, found) = listed(app);
    c.check(
        r["status"] == 200 && found.is_none(),
        format!(
            "GET /packages through the app's host does not list {FOLDER_ID} while it asks ({r})"
        ),
    );
    if !asked {
        return;
    }

    if !c.check(
        write_paper(&folder, NOW).is_ok(),
        format!("the package's summary in {path} is changed"),
    ) || !c.check(
        press_in(app, CONSENT, "Install anyway"),
        "\"Install anyway\" is pressed after the package changed",
    ) {
        return;
    }
    let again = until(app, 30, &asking(NOW, Some(CHANGED)));
    c.check(
        again,
        format!(
            "the dialog stays, says it changed and nothing was installed, and shows the summary it has now ({})",
            shown_now(app)
        ),
    );
    c.check(
        main_eval(
            app,
            &format!(
                "{CONSENT}?.textContent.includes({}) === false",
                json!(SHOWN)
            ),
        ) == Some(json!(true)),
        "the dialog no longer shows the summary it had when first asked",
    );
    let (r, found) = listed(app);
    c.check(
        r["status"] == 200 && found.is_none(),
        format!("GET /packages through the app's host still does not list {FOLDER_ID} ({r})"),
    );
    if !again {
        return;
    }
    shot("consent-changed");

    if !c.check(
        press_in(app, CONSENT, "Install anyway"),
        "\"Install anyway\" is pressed again",
    ) {
        return;
    }
    let entry = format!("#/extensions/{FOLDER_ID}");
    c.check(
        until(
            app,
            30,
            &format!("location.hash === {} && !({CONSENT})", json!(entry)),
        ),
        format!(
            "the second Install anyway closes the dialog and opens {entry} ({}; {})",
            page(app),
            shown_now(app)
        ),
    );
    let (r, found) = listed(app);
    c.check(
        r["status"] == 200
            && found
                .as_ref()
                .is_some_and(|p| p["summary"] == NOW && p["tier"] == "unverified"),
        format!("GET /packages through the app's host lists {FOLDER_ID}, unverified, as it is now ({r})"),
    );
}

pub fn run(app: &AppHandle, stage: &str) -> Result<(), String> {
    let mut c = Checks::default();
    match stage {
        "first" => first(&mut c, app),
        "second" => second(&mut c, app),
        "consent" => consent(&mut c, app),
        _ => return Err(format!("no setup stage {stage}")),
    }
    log("setup_report", json!({"stage": stage, "failed": c.failed}));
    crate::quit(app);
    Ok(())
}
