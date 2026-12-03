use super::*;
use crate::native_test::ui::{self, Key};
use crate::native_test::{eval, wait_for};
use std::sync::mpsc;
use tauri::{Manager, Webview};
pub(crate) static PAGE_MAPPED_DISABLED: std::sync::atomic::AtomicBool =
    std::sync::atomic::AtomicBool::new(false);
pub(crate) static PAGE_CLAIMS: std::sync::atomic::AtomicUsize =
    std::sync::atomic::AtomicUsize::new(0);

#[cfg(target_os = "linux")]
fn x(args: &[&str]) -> Result<String, String> {
    let out = std::process::Command::new("xdotool")
        .args(args)
        .output()
        .map_err(|e| e.to_string())?;
    if !out.status.success() {
        return Err(format!(
            "xdotool {args:?}: {}",
            String::from_utf8_lossy(&out.stderr)
        ));
    }
    Ok(String::from_utf8_lossy(&out.stdout).trim().into())
}
#[cfg(target_os = "linux")]
pub(crate) fn window(title: &str) -> Option<String> {
    x(&["search", "--onlyvisible", "--name", &format!("^{title}$")])
        .ok()
        .and_then(|s| s.lines().last().map(String::from))
}
#[cfg(target_os = "linux")]
pub(crate) fn key(title: &str, keys: &str) -> Result<(), String> {
    let id = wait_for(title, || window(title))?;
    x(&["windowfocus", "--sync", &id])?;
    x(&["key", "--clearmodifiers", keys])?;
    Ok(())
}
fn require(ok: bool, what: &str) -> Result<(), String> {
    if ok {
        Ok(())
    } else {
        Err(what.into())
    }
}
fn result(app: &tauri::AppHandle, id: &str) -> Result<Option<String>, String> {
    wait_for("native confirmation result", || {
        app.state::<crate::App>()
            .confirmations
            .lock()
            .unwrap()
            .results
            .remove(id)
    })?
}
fn consume(app: &tauri::AppHandle, token: &str) -> Result<(), String> {
    let st = app.state::<crate::App>();
    let mut c = st.confirmations.lock().unwrap();
    let id = c.token_action(token).ok_or("no token action")?.to_string();
    let authorized = c.consume(&id, token)?;
    require(
        authorized.executable().is_some() && authorized.cwd().is_some(),
        "authorized handles missing",
    )?;
    require(c.consume(&id, token).is_err(), "token reused")
}
fn prepare(app: &tauri::AppHandle, a: &Action) -> Result<Prepared, String> {
    app.state::<crate::App>()
        .confirmations
        .lock()
        .unwrap()
        .prepare(a.clone(), Origin::Main)
}
fn ask(app: &tauri::AppHandle, main: &Webview, a: &Action) -> Result<String, String> {
    let p = prepare(app, a)?;
    let id = app
        .state::<crate::App>()
        .confirmations
        .lock()
        .unwrap()
        .queue(p)?;
    main.eval(format!("window.__TAURI_INTERNALS__.invoke('confirmation_request', {{action: {}}}).catch(e => console.error(e))", serde_json::json!(id))).map_err(|e| e.to_string())?;
    ui::wait_shown(app, text::CONFIRM_TITLE)?;
    Ok(id)
}
fn access(label: &str) -> Key {
    Key::Access(text::access_key(label).expect("a label with an access key"))
}
fn confirm(app: &tauri::AppHandle, id: &str, remember: bool) -> Result<String, String> {
    if remember {
        ui::press(app, text::CONFIRM_TITLE, Key::Access('r'))?;
    }
    ui::press(app, text::CONFIRM_TITLE, access(text::CONFIRM))?;
    result(app, id)?.ok_or("confirmed action returned no token".into())
}
fn trusted_start(app: &tauri::AppHandle, a: &Action) -> Result<(bool, String), String> {
    let (tx, rx) = mpsc::channel();
    let action = a.clone();
    let app2 = app.clone();
    ui::fixture_button(app, "pluxy trusted Start", move || {
        let app = app2;
        let r = (|| {
            let st = app.state::<crate::App>();
            let mut c = st.confirmations.lock().unwrap();
            let p = c.prepare(action.clone(), Origin::NativeUi)?;
            match c.remembered(
                p,
                Gesture {
                    created: Instant::now(),
                    origin: Origin::NativeUi,
                },
            ) {
                Ok(token) => Ok((true, token)),
                Err(p) => {
                    let id = c.queue(*p)?;
                    drop(c);
                    request(&app, id.clone())?;
                    Ok((false, id))
                }
            }
        })();
        let _ = tx.send(r);
    })?;
    rx.recv_timeout(Duration::from_secs(10))
        .map_err(|e| e.to_string())?
}

pub(crate) fn click(
    app: &tauri::AppHandle,
    title: &str,
    f: impl FnOnce(Gesture) + Send + 'static,
) -> Result<(), String> {
    ui::fixture_button(app, title, move || {
        f(Gesture {
            created: Instant::now(),
            origin: Origin::NativeUi,
        })
    })
}

fn fixture_program(path: &Path, code: u8) -> Result<(), String> {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::write(path, format!("#!/bin/sh\nexit {code}\n")).map_err(|e| e.to_string())?;
        fs::set_permissions(path, fs::Permissions::from_mode(0o700)).map_err(|e| e.to_string())
    }
    #[cfg(windows)]
    {
        fs::write(path, format!("MZ fixture {code}\r\n")).map_err(|e| e.to_string())
    }
}

fn change_metadata(path: &Path) -> Result<(), String> {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(path, fs::Permissions::from_mode(0o500)).map_err(|e| e.to_string())
    }
    #[cfg(windows)]
    {
        let mut p = fs::metadata(path).map_err(|e| e.to_string())?.permissions();
        p.set_readonly(true);
        fs::set_permissions(path, p).map_err(|e| e.to_string())
    }
}

#[cfg(target_os = "linux")]
fn notice_fits(app: &tauri::AppHandle) -> Result<(), String> {
    use gtk::prelude::*;
    let long = format!(
        "Asked by: main window\nWhat: {}\nResult: confirmed",
        "Turn on the fixture add-on, which reads and writes its settings file. ".repeat(40)
    );
    notice(app, long);
    ui::wait_shown(app, text::NOTICE_TITLE)?;
    std::thread::sleep(Duration::from_millis(300));
    fn has_close(w: &gtk::Widget) -> bool {
        if w.downcast_ref::<gtk::Button>()
            .is_some_and(|b| b.label().as_deref() == Some(text::NOTICE_CLOSE))
        {
            return true;
        }
        w.downcast_ref::<gtk::Container>()
            .is_some_and(|c| c.children().iter().any(has_close))
    }
    let (width, height, close) = crate::native_test::on_main(app, || {
        gtk::Window::list_toplevels()
            .into_iter()
            .filter_map(|w| w.downcast::<gtk::Window>().ok())
            .find(|w| w.title().as_deref() == Some(text::NOTICE_TITLE) && w.is_visible())
            .map(|w| {
                let (width, height) = w.size();
                (width, height, has_close(w.upcast_ref()))
            })
    })
    .flatten()
    .ok_or("no notice window")?;
    require(
        height <= 600 && width <= 900 && close,
        &format!("the notice is {width}x{height}, close button {close}"),
    )?;
    ui::press(app, text::NOTICE_TITLE, Key::Access('c'))?;
    wait_for("the notice to close", || {
        (!ui::shown(app, text::NOTICE_TITLE)).then_some(())
    })
}

#[cfg(target_os = "linux")]
fn words_fit(app: &tauri::AppHandle, main: &Webview, a: &Action) -> Result<(), String> {
    use gtk::prelude::*;
    let mut p = prepare(app, a)?;
    p.set_words(Words {
        title: "Let the fixture add-on make changes on this computer?".into(),
        summary: format!(
            "The add-on says: \u{201c}{}\u{201d}",
            "Write the fixture's settings file, keeping a backup to undo it. ".repeat(60)
        ),
        effects: vec![
            "Makes changes on this computer.".into(),
            text::RUNS_AS_YOU.into(),
        ],
        ..Words::default()
    });
    let id = app
        .state::<crate::App>()
        .confirmations
        .lock()
        .unwrap()
        .queue(p)?;
    main.eval(format!("window.__TAURI_INTERNALS__.invoke('confirmation_request', {{action: {}}}).catch(e => console.error(e))", serde_json::json!(id))).map_err(|e| e.to_string())?;
    ui::wait_shown(app, text::CONFIRM_TITLE)?;
    std::thread::sleep(Duration::from_millis(300));
    fn buttons(w: &gtk::Widget, height: i32, out: &mut Vec<String>) {
        if let Some(b) = w.downcast_ref::<gtk::Button>() {
            let top = b
                .translate_coordinates(&b.toplevel().unwrap(), 0, 0)
                .map(|(_, y)| y)
                .unwrap_or(i32::MAX);
            if b.is_mapped() && top + b.allocated_height() <= height {
                out.push(b.label().unwrap_or_default().to_string());
            }
        }
        if let Some(c) = w.downcast_ref::<gtk::Container>() {
            for child in c.children() {
                buttons(&child, height, out);
            }
        }
    }
    let (width, height, shown) = crate::native_test::on_main(app, || {
        gtk::Window::list_toplevels()
            .into_iter()
            .filter_map(|w| w.downcast::<gtk::Window>().ok())
            .find(|w| w.title().as_deref() == Some(text::CONFIRM_TITLE) && w.is_visible())
            .map(|w| {
                let (width, height) = w.size();
                let mut shown = Vec::new();
                buttons(w.upcast_ref(), height, &mut shown);
                (width, height, shown)
            })
    })
    .flatten()
    .ok_or("no confirmation window")?;
    require(
        height <= 700
            && width <= 1000
            && shown.iter().any(|l| l == text::CANCEL)
            && shown.iter().any(|l| l == text::CONFIRM),
        &format!("the confirmation with long words is {width}x{height}, buttons in it {shown:?}"),
    )?;
    ui::press(app, text::CONFIRM_TITLE, access(text::CANCEL))?;
    require(
        result(app, &id)?.is_none(),
        "the cancel of the long confirmation issued a token",
    )
}

pub(crate) fn run(app: &tauri::AppHandle, main: &Webview, page: &Webview) -> Result<(), String> {
    let dir = std::env::temp_dir().join(format!(
        "pluxy-native-confirm-{}",
        crate::managed::random_key()
    ));
    fs::create_dir(&dir).map_err(|e| e.to_string())?;
    let checked = (|| {
        let name = if cfg!(windows) {
            "fixture-program.exe"
        } else {
            "fixture-script"
        };
        let executable = dir.join(name);
        fixture_program(&executable, 0)?;
        let pkg = Package {
            id: "fixture/confirm".into(),
            source: "native-fixture".into(),
            digest: "a".repeat(64),
            signer: "fixture".into(),
            contract: "1".into(),
            generation: 1,
        };
        let a = Action {
            what: "Start native fixture".into(),
            chain: vec![pkg.clone()],
            executor: pkg.clone(),
            native_tool: true,
            files: vec![],
            launch: Some(Launch {
                executable: executable.clone(),
                argv: vec![name.into(), "--exact".into()],
                cwd: dir.clone(),
                program: None,
                opens: None,
                terminal_adapter: pkg,
                adapter_program: None,
                environment_revision: "1".into(),
                environment_review: vec![],
                secret_uses: vec![],
            }),
            environment: None,
        };
        let id = ask(app, main, &a)?;
        let snapshot = || {
            let st = app.state::<crate::App>();
            let c = st.confirmations.lock().unwrap();
            (
                c.pending.len(),
                c.issued.len(),
                c.showing.len(),
                c.approvals.len(),
                c.results.len(),
            )
        };
        let before = snapshot();
        main.eval("window.__claimReplies = {}; window.__claimSeen = []; const originalPost = MessagePort.prototype.postMessage; MessagePort.prototype.postMessage = function(data, ...rest) { if (data?.id === 'spoof-confirm' || data?.id === 'confirm-control') { window.__claimReplies[data.id] = data; window.__claimSeen.push({id: data.id, reply: 'result' in data || 'error' in data}); } return originalPost.call(this, data, ...rest); }").map_err(|e| e.to_string())?;
        page.eval("window.__controlSent = null; fetch('/frame').then(r => r.json()).then(info => fetch('/send', {method: 'POST', body: JSON.stringify({generation: info.generation, type: 'call', data: {v: 0, id: 'confirm-control', method: 'config.get', params: null}})})).then(async r => window.__controlSent = {status: r.status, body: await r.text()}, e => window.__controlSent = {error: String(e)})").map_err(|e| e.to_string())?;
        let control = wait_for("positive page channel control", || {
            eval(main, "window.__claimReplies['confirm-control'] ?? null")
                .filter(|v| v.get("result").is_some() || v.get("error").is_some())
        })
        .map_err(|e| {
            let st = app.state::<crate::App>();
            let channel = st.pages.lock().unwrap().channel_state(page.label());
            format!(
                "{e}: {}",
                serde_json::json!({
                    "sent": eval(page, "window.__controlSent"),
                    "window_seen": eval(main, "window.__claimSeen"),
                    "native": channel,
                })
            )
        })?;
        require(
            control.get("result").is_some(),
            "positive page channel control failed",
        )?;
        let claims = PAGE_CLAIMS.load(std::sync::atomic::Ordering::SeqCst);
        page.eval(format!(
            "fetch('/frame').then(r => r.json()).then(info => fetch('/send', {{method: 'POST', body: JSON.stringify({{generation: info.generation, type: 'call', data: {{v: 0, id: 'spoof-confirm', method: 'confirmation_request', params: {{action: {}, approved: true, remember: true}}}}}})}})).then(async r => window.__approvalMessage = {{status: r.status, body: await r.json()}})", serde_json::json!(id)
        )).map_err(|e| e.to_string())?;
        let refused = wait_for("page approval claim refused at native ingress", || {
            eval(page, "window.__approvalMessage ?? null").filter(|v| !v.is_null())
        })?;
        require(
            refused["status"] == 400
                && refused["body"]["id"] == "spoof-confirm"
                && refused["body"]["error"]["code"] == "unknown_method",
            "channel approval claim was not refused by native ingress",
        )?;
        std::thread::sleep(std::time::Duration::from_millis(200));
        require(
            PAGE_CLAIMS.load(std::sync::atomic::Ordering::SeqCst) == claims,
            "channel approval claim reached the window",
        )?;
        require(
            eval(main, "window.__claimReplies['spoof-confirm'] ?? null")
                == Some(serde_json::Value::Null),
            "channel approval claim got a window reply",
        )?;
        for command in crate::COMMANDS
            .iter()
            .filter(|c| c.starts_with("confirmation_"))
        {
            page.eval(format!("window.__confirmSpoof = null; window.__TAURI_INTERNALS__.invoke({}, {{action: {}, approved: true}}).then(() => window.__confirmSpoof = 'accepted', e => window.__confirmSpoof = String(e))", serde_json::json!(command), serde_json::json!(id))).map_err(|e| e.to_string())?;
            let refused = wait_for("real page confirmation command refusal", || {
                eval(page, "window.__confirmSpoof ?? null").filter(|v| v.is_string())
            })?;
            require(
                refused.as_str().is_some_and(|s| s.contains("not allowed")),
                "real page confirmation command was not refused",
            )?;
        }
        require(
            snapshot() == before,
            "page approval claim changed native confirmation state",
        )?;
        ui::press(app, text::CONFIRM_TITLE, access(text::CANCEL))?;
        require(result(app, &id)?.is_none(), "cancel issued token")?;
        #[cfg(not(target_os = "linux"))]
        {
            let id = ask(app, main, &a)?;
            let asked = std::time::Instant::now();
            ui::close_box(app, text::CONFIRM_TITLE)?;
            require(
                result(app, &id)?.is_none() && asked.elapsed() < LIFETIME / 2,
                "the close box gave no cancel answer",
            )?;
        }
        let id = ask(app, main, &a)?;
        let t = confirm(app, &id, true)?;
        consume(app, &t)?;
        std::thread::sleep(Duration::from_millis(500));
        require(
            !ui::shown(app, text::NOTICE_TITLE),
            "a notice followed the answer to the window's own confirmation",
        )?;
        #[cfg(target_os = "linux")]
        notice_fits(app)?;
        #[cfg(target_os = "linux")]
        words_fit(app, main, &a)?;
        let (remembered, t) = trusted_start(app, &a)?;
        require(remembered, "exact native gesture did not remember")?;
        require(
            !ui::shown(app, text::CONFIRM_TITLE),
            "remembered launch showed dialog",
        )?;
        consume(app, &t)?;
        let mut other = a.clone();
        other.chain[0].source = "different-source".into();
        let (remembered, id) = trusted_start(app, &other)?;
        require(!remembered, "different chain reused approval")?;
        let t = confirm(app, &id, false)?;
        consume(app, &t)?;
        change_metadata(&executable)?;
        let (remembered, id) = trusted_start(app, &a)?;
        require(!remembered, "metadata change reused approval")?;
        let t = confirm(app, &id, true)?;
        consume(app, &t)?;
        fs::rename(&executable, dir.join("old")).map_err(|e| e.to_string())?;
        fixture_program(&executable, 1)?;
        let (remembered, id) = trusted_start(app, &a)?;
        require(!remembered, "same-path replacement reused approval")?;
        let t = confirm(app, &id, true)?;
        settings(app)?;
        ui::press(app, text::SETTINGS_TITLE, Key::Tab)?;
        ui::press(app, text::SETTINGS_TITLE, access(text::REVOKE))?;
        wait_for("native revocation", || {
            let st = app.state::<crate::App>();
            let c = st.confirmations.lock().unwrap();
            (!c.issued.contains_key(&t)).then_some(())
        })?;
        require(consume(app, &t).is_err(), "revoked unconsumed token worked")?;
        ui::press(app, text::SETTINGS_TITLE, Key::Escape)?;
        let id = ask(app, main, &a)?;
        let t = confirm(app, &id, true)?;
        consume(app, &t)?;
        let p = app
            .state::<crate::App>()
            .confirmations
            .lock()
            .unwrap()
            .prepare_page(a.clone())?;
        PAGE_MAPPED_DISABLED.store(false, std::sync::atomic::Ordering::SeqCst);
        let id = super::page_start(app, p)?;
        ui::wait_shown(app, text::CONFIRM_TITLE)?;
        let state = (
            PAGE_MAPPED_DISABLED.load(std::sync::atomic::Ordering::SeqCst),
            ui::cancel_focused(app, text::CONFIRM_TITLE)?,
        );
        require(
            state == (true, true),
            "page dialog did not delay Confirm and focus Cancel",
        )?;
        #[cfg(windows)]
        {
            let enabled = ui::post_click(app, text::CONFIRM_TITLE, text::CONFIRM)?;
            std::thread::sleep(Duration::from_millis(300));
            let answered = app
                .state::<crate::App>()
                .confirmations
                .lock()
                .unwrap()
                .results
                .contains_key(&id);
            require(
                !enabled && !answered && ui::shown(app, text::CONFIRM_TITLE),
                "a posted click answered the delayed Confirm",
            )?;
        }
        require(
            app.state::<crate::App>()
                .confirmations
                .lock()
                .unwrap()
                .issued
                .is_empty(),
            "page Start reused remembered approval",
        )?;
        for _ in 0..10 {
            let p = app
                .state::<crate::App>()
                .confirmations
                .lock()
                .unwrap()
                .prepare_page(a.clone())?;
            require(
                super::page_start(app, p).is_err(),
                "page flood was admitted",
            )?;
        }
        let shown = ui::texts(app, text::NOTICE_TITLE)?
            .into_iter()
            .next()
            .ok_or("host-owned launch notice not visible")?;
        require(
            shown.contains("fixture/confirm")
                && shown.contains("Start native fixture")
                && (shown.contains("per second") || shown.contains("already pending")),
            "notice did not show the refused page Start",
        )?;
        require(
            shown.contains("Asked by: fixture/confirm\nWhat: ") && !shown.contains("\\u000a"),
            &format!("notice does not hold real lines: {shown:?}"),
        )?;
        std::thread::sleep(Duration::from_millis(1100));
        let token = confirm(app, &id, false)?;
        consume(app, &token)?;
        std::thread::sleep(Duration::from_millis(1100));
        let p = app
            .state::<crate::App>()
            .confirmations
            .lock()
            .unwrap()
            .prepare_page(a.clone())?;
        PAGE_MAPPED_DISABLED.store(false, std::sync::atomic::Ordering::SeqCst);
        let id = super::page_start(app, p)?;
        ui::wait_shown(app, text::CONFIRM_TITLE)?;
        let waited = ui::waited();
        let token = confirm(app, &id, false)?;
        require(
            PAGE_MAPPED_DISABLED.load(std::sync::atomic::Ordering::SeqCst)
                && ui::waited() == waited + 1,
            "a press on the delayed Confirm did not wait for it",
        )?;
        consume(app, &token)?;
        crate::native_test::log(
            "confirmations",
            serde_json::json!({"passed": true, "close_box": cfg!(not(target_os = "linux")), "checks": ["confirm", "cancel", "page-spoof", "exact-native-gesture", "different-chain", "metadata", "replacement", "revoke", "quiet-own-answer", "notice-fits", "page-flood-notice", "press-waits-for-confirm"]}),
        );
        Ok(())
    })();
    #[cfg(windows)]
    if let Ok(m) = fs::metadata(dir.join("old")) {
        let mut p = m.permissions();
        #[allow(clippy::permissions_set_readonly_false)]
        p.set_readonly(false);
        let _ = fs::set_permissions(dir.join("old"), p);
    }
    let _ = fs::remove_dir_all(dir);
    checked
}
