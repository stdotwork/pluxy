use crate::native_test::ui::{self, Key};
use crate::native_test::{eval, log, wait_for};
use crate::release_native::{attr, click, dialog_text, set_source, wait_attr};
use crate::updater::{digest, installed_here, kept_path, updates_dir, Pinned};
use serde_json::{json, Value};
use std::fs;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, Webview};

const DIALOG: &str = crate::confirmation::text::CONFIRM_TITLE;
const APP_CARD: &str = "[data-part=release-product][data-product=app]";
const UPDATE: &str = "[data-part=app-update]";

fn installed(app: &AppHandle) -> Option<PathBuf> {
    installed_here(app)
}

fn installed_sha(app: &AppHandle) -> String {
    installed(app)
        .and_then(|p| digest(&p).ok())
        .unwrap_or_default()
}

fn leftovers_folder(app: &AppHandle) -> Option<PathBuf> {
    let installed = installed(app)?;
    if cfg!(windows) {
        return Some(installed);
    }
    installed.parent().map(Path::to_path_buf)
}

fn beside(app: &AppHandle) -> Vec<String> {
    let Some(parent) = leftovers_folder(app) else {
        return vec![];
    };
    let mut names: Vec<String> = fs::read_dir(parent)
        .map(|d| {
            d.flatten()
                .map(|e| e.file_name().to_string_lossy().into_owned())
                .collect()
        })
        .unwrap_or_default();
    names.sort();
    names
}

fn invoke(main: &Webview, command: &str, args: Value) -> Result<Value, String> {
    main.eval(format!(
        "window.__updateCall = null; window.__TAURI_INTERNALS__.invoke({}, {}).then(v => window.__updateCall = {{ok: true, value: v ?? null}}, e => window.__updateCall = {{ok: false, error: String(e)}})",
        json!(command),
        args
    ))
    .map_err(|e| e.to_string())?;
    wait_for(&format!("{command} to answer"), || {
        eval(main, "window.__updateCall").filter(|v| !v.is_null())
    })
}

fn soon<T>(what: &str, secs: u64, mut f: impl FnMut() -> Option<T>) -> Result<T, String> {
    let deadline = Instant::now() + Duration::from_secs(secs);
    loop {
        if let Some(v) = f() {
            return Ok(v);
        }
        if Instant::now() > deadline {
            return Err(format!("timed out waiting for {what}"));
        }
        std::thread::sleep(Duration::from_millis(100));
    }
}

fn update_attr(main: &Webview, name: &str) -> Value {
    attr(main, UPDATE, name)
}

fn check(main: &Webview, dir: &Path, variant: &str, latest: &str) -> Result<(), String> {
    fs::write(dir.join("feed-variant"), variant).map_err(|e| e.to_string())?;
    main.eval("location.hash = '#/settings/updates/app'")
        .map_err(|e| e.to_string())?;
    wait_attr(
        main,
        "the feed",
        "[data-part=release-source]",
        "source",
        &feed()?,
    )?;
    let before = update_attr(main, "check");
    click(main, "[data-part=release-check]")?;
    wait_attr(
        main,
        &format!("the {variant} feed's app release"),
        APP_CARD,
        "latest",
        latest,
    )?;
    soon("the app's update controls", 15, || {
        eval(
            main,
            &format!("document.querySelector({}) !== null", json!(UPDATE)),
        )
        .filter(|v| v == true)
    })?;
    wait_for("the updater's view of this check", || {
        (update_attr(main, "check") != before).then_some(())
    })?;
    Ok(())
}

fn feed() -> Result<String, String> {
    std::env::var("PLUXY_APP_TEST_FEED").map_err(|_| "PLUXY_APP_TEST_FEED is not set".into())
}

fn phase(main: &Webview, what: &str, want: &[&str]) -> Result<String, String> {
    let first = update_attr(main, "phase");
    let mut moved = false;
    let shown = || {
        eval(
            main,
            &format!("document.querySelector({})?.dataset ?? null", json!(UPDATE)),
        )
    };
    let r = wait_for(what, || {
        let now = update_attr(main, "phase");
        moved |= now != first;
        match now.as_str() {
            Some(p) if want.contains(&p) => Some(Ok(p.to_string())),
            Some("failed") if moved => Some(Err(())),
            _ => None,
        }
    })
    .map_err(|e| format!("{e}: the update shows {:?}", shown()))?;
    r.map_err(|()| format!("{what} failed: the update shows {:?}", shown()))
}

fn outcome_now(main: &Webview) -> Value {
    eval(
        main,
        &format!(
            "(d => d ? {{phase: d.phase, error: d.error}} : null)(document.querySelector({})?.dataset)",
            json!(UPDATE)
        ),
    )
    .unwrap_or(Value::Null)
}

fn update_outcome(main: &Webview, what: &str, want: &[&str]) -> Result<Value, String> {
    let before = outcome_now(main);
    click(main, "[data-part=app-update-now]")?;
    wait_for(what, || {
        let now = outcome_now(main);
        let phase = now["phase"].as_str()?;
        let done = want.contains(&phase)
            && now != before
            && (phase != "failed" || now["error"].as_str().is_some_and(|e| !e.is_empty()));
        done.then_some(now)
    })
    .map_err(|e| {
        format!(
            "{e}: the update shows {}, before the click {before}",
            outcome_now(main)
        )
    })
}

fn refused(app: &AppHandle, main: &Webview, dir: &Path, case: &str) -> Result<(), String> {
    check(main, dir, "good", "0.2.0")?;
    let reason = wait_for("the reason there is no update", || {
        (update_attr(main, "available") == "false")
            .then(|| update_attr(main, "reason"))
            .filter(|r| r.as_str().is_some_and(|s| !s.is_empty()))
    })?;
    let offered = eval(
        main,
        "(b => !!b && !b.disabled)(document.querySelector('[data-part=app-update-now] button'))",
    );
    let call = invoke(main, "app_update_start", json!({}))?;
    let rollback = invoke(
        main,
        "app_update_rollback",
        json!({"version": "0.0.1", "sha256": "0".repeat(64)}),
    )?;
    log(
        &format!("update_{}", case.replace('-', "_")),
        json!({"reason": reason, "offered": offered, "call": call, "rollback": rollback,
               "installed_sha": installed_sha(app)}),
    );
    Ok(())
}

fn stage(dir: &Path) -> String {
    fs::read_to_string(dir.join("stage")).unwrap_or_default()
}

fn set_stage(dir: &Path, s: &str) -> Result<(), String> {
    fs::write(dir.join("stage"), s).map_err(|e| e.to_string())
}

pub(crate) fn run_id() -> &'static str {
    static RUN: std::sync::OnceLock<String> = std::sync::OnceLock::new();
    RUN.get_or_init(crate::managed::random_key)
}

fn report(app: &AppHandle, main: &Webview, dir: &Path, stage: &str) -> Result<Value, String> {
    check(main, dir, "good", "0.2.0")?;
    let core = if app.state::<crate::App>().conn.grab().mode() == Some(crate::conn::Mode::Managed) {
        json!(wait_for("the app's own core", || {
            app.state::<crate::App>().conn.grab().core_pid()
        })?)
    } else {
        Value::Null
    };
    let shared = installed(app).is_some_and(|p| p.parent() == Some(Path::new("/Applications")));
    if !shared {
        let _ = soon("only the installed copy next to it", 30, || {
            (beside(app) == own(app)).then_some(())
        });
    }
    let r = json!({
        "stage": stage,
        "version": app.package_info().version.to_string(),
        "pid": std::process::id(),
        "run": run_id(),
        "shown": attr(main, APP_CARD, "installed"),
        "installed": installed(app),
        "installed_sha": installed_sha(app),
        "bundle_type": tauri::utils::platform::bundle_type().map(|t| format!("{t:?}")),
        "beside": if shared { Value::Null } else { json!(beside(app)) },
        "core_pid": core,
        "last": eval(main, "(e => e ? {result: e.dataset.result, detail: e.dataset.detail} : null)(document.querySelector('[data-part=app-update-last]'))"),
        "rollback": eval(main, "[...document.querySelectorAll('[data-part=app-rollback]')].map(e => ({version: e.dataset.version, sha256: e.dataset.sha256}))"),
    });
    log("update_stage", r.clone());
    Ok(r)
}

fn own(app: &AppHandle) -> Vec<String> {
    if cfg!(windows) {
        let exe = std::env::current_exe()
            .ok()
            .and_then(|e| e.file_name().map(|n| n.to_string_lossy().into_owned()))
            .unwrap_or_default();
        let mut v = vec![
            "app-tools".into(),
            "bundled".to_string(),
            "pluxy.exe".into(),
            exe,
        ];
        if leftovers_folder(app).is_some_and(|f| f.join("uninstall.exe").is_file()) {
            v.push("uninstall.exe".into());
        }
        v.sort();
        return v;
    }
    installed(app)
        .and_then(|p| p.file_name().map(|n| n.to_string_lossy().into_owned()))
        .into_iter()
        .collect()
}

fn download_leftovers(app: &AppHandle) -> Result<Vec<String>, String> {
    let dir = updates_dir(app)?;
    let entries = match fs::read_dir(&dir) {
        Ok(e) => e,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(vec![]),
        Err(e) => return Err(format!("{}: {e}", dir.display())),
    };
    let mut found: Vec<String> = entries
        .flatten()
        .filter_map(|e| e.file_name().into_string().ok())
        .filter(|n| n.starts_with("download-") && n.ends_with(".tmp"))
        .collect();
    found.sort();
    Ok(found)
}

fn update_now(main: &Webview) -> Result<(), String> {
    click(main, "[data-part=app-update-now]")?;
    phase(main, "the update to install", &["restarting"])?;
    std::thread::sleep(Duration::from_secs(120));
    Err("the app did not restart after installing the update".into())
}

fn first(app: &AppHandle, main: &Webview, dir: &Path) -> Result<(), String> {
    report(app, main, dir, "first")?;
    let before = installed_sha(app);

    check(main, dir, "lower", "0.1.0")?;
    let lower = json!({
        "available": update_attr(main, "available"),
        "offered": eval(main, "document.querySelector('[data-part=app-update-now]') !== null"),
        "call": invoke(main, "app_update_start", json!({}))?,
    });

    check(main, dir, "badsig", "0.2.0")?;
    let o = update_outcome(main, "the bad signature refused", &["failed"])?;
    let badsig = json!({
        "error": o["error"],
        "installed_sha": installed_sha(app),
        "download_leftovers": download_leftovers(app)?,
    });

    check(main, dir, "mismatch", "0.3.0")?;
    let o = update_outcome(main, "the signed version refused", &["failed"])?;
    let mismatch = json!({
        "error": o["error"],
        "installed_sha": installed_sha(app),
        "download_leftovers": download_leftovers(app)?,
    });

    check(main, dir, "slow", "0.2.0")?;
    click(main, "[data-part=app-update-now]")?;
    wait_for("some of the download", || {
        (update_attr(main, "phase") == "downloading"
            && update_attr(main, "downloaded")
                .as_str()
                .and_then(|d| d.parse::<u64>().ok())
                .is_some_and(|d| d > 0))
        .then_some(())
    })?;
    click(main, "[data-part=app-update-cancel]")?;
    phase(main, "the cancelled download", &["cancelled"])?;
    let cancelled = json!({
        "installed_sha": installed_sha(app),
        "downloaded": update_attr(main, "downloaded"),
        "download_leftovers": download_leftovers(app)?,
    });

    log(
        "update_refusals",
        json!({"before_sha": before, "lower": lower, "badsig": badsig, "mismatch": mismatch,
               "cancelled": cancelled}),
    );

    fs::write(dir.join("refuse-accept"), "").map_err(|e| e.to_string())?;
    check(main, dir, "good", "0.2.0")?;
    set_stage(dir, "refused")?;
    update_now(main)
}

fn after_refused(app: &AppHandle, main: &Webview, dir: &Path) -> Result<(), String> {
    report(app, main, dir, "refused")?;
    log(
        "update_refused",
        json!({"hook_left": dir.join("refuse-accept").exists()}),
    );
    fs::write(dir.join("hold-gap"), "").map_err(|e| e.to_string())?;
    set_stage(dir, "updated")?;
    update_now(main)
}

fn gap(app: &AppHandle, dir: &Path) -> Result<(), String> {
    if !dir.join("hold-gap").exists() {
        return Ok(());
    }
    let me = std::process::id().to_string();
    soon("this version to hold its acceptance", 30, || {
        fs::read_to_string(dir.join("gap"))
            .ok()
            .filter(|p| p.trim() == me)
    })?;
    let w = app.get_window(crate::WINDOW).ok_or("no window")?;
    w.hide().map_err(|e| e.to_string())?;
    soon("the window to hide", 15, || {
        (w.is_visible().ok() == Some(false)).then_some(())
    })?;
    log("update_gap_hidden", json!({"pid": std::process::id()}));
    let raised = soon("a later launch to show the window", 60, || {
        (w.is_visible().ok() == Some(true)).then_some(())
    })
    .is_ok();
    log(
        "update_gap_raised",
        json!({"pid": std::process::id(), "visible": raised}),
    );
    soon("the session to end the gap", 90, || {
        (!dir.join("hold-gap").exists()).then_some(())
    })?;
    let pending = updates_dir(app)?.join("pending.json");
    let _ = soon("this version to accept itself", 30, || {
        (!pending.exists()).then_some(())
    });
    Ok(())
}

fn tamper(path: &Path) -> Result<impl FnOnce() -> Result<(), String>, String> {
    let inside = if cfg!(windows) { "bundled" } else { "Contents" };
    let (file, original) = if path.is_dir() {
        (path.join(inside).join("pluxy-tampered"), None)
    } else {
        let b = fs::read(path).map_err(|e| format!("{}: {e}", path.display()))?;
        (path.to_path_buf(), Some(b))
    };
    let mut changed = original.clone().unwrap_or_default();
    changed.push(0);
    fs::write(&file, &changed).map_err(|e| format!("{}: {e}", file.display()))?;
    Ok(move || {
        match original {
            Some(b) => fs::write(&file, b),
            None => fs::remove_file(&file),
        }
        .map_err(|e| format!("{}: {e}", file.display()))
    })
}

fn updated(app: &AppHandle, main: &Webview, dir: &Path) -> Result<(), String> {
    gap(app, dir)?;
    let r = report(app, main, dir, "updated")?;
    let v1 = fs::read_to_string(dir.join("v1.sha256")).map_err(|e| e.to_string())?;
    let v1 = v1.trim();
    let unknown = invoke(
        main,
        "app_update_rollback",
        json!({"version": "0.0.1", "sha256": "0".repeat(64)}),
    )?;
    let no_dialog = !ui::shown(app, DIALOG);
    let kept = kept_path(
        &updates_dir(app)?,
        &Pinned {
            version: "0.1.0".into(),
            sha256: v1.into(),
        },
    );
    let kept_found = kept.exists();
    let undo = tamper(&kept)?;
    let tampered = invoke(
        main,
        "app_update_rollback",
        json!({"version": "0.1.0", "sha256": v1}),
    );
    let no_dialog_tampered = !ui::shown(app, DIALOG);
    undo()?;
    let tampered = tampered?;
    let button = "[data-part=app-rollback][data-version=\"0.1.0\"]";
    click(main, button)?;
    ui::wait_shown(app, DIALOG)?;
    let text = dialog_text(app)?;
    ui::press(app, DIALOG, Key::Access('c'))?;
    wait_for("the cancelled rollback to settle", || {
        (!ui::shown(app, DIALOG) && update_attr(main, "phase") != "restarting").then_some(())
    })?;
    std::thread::sleep(Duration::from_secs(1));
    let cancelled =
        json!({"installed_sha": installed_sha(app), "phase": update_attr(main, "phase")});
    log(
        "update_rollback_refusals",
        json!({"unknown": unknown, "no_dialog": no_dialog, "kept_found": kept_found,
               "tampered": tampered, "no_dialog_tampered": no_dialog_tampered, "dialog": text,
               "cancelled": cancelled, "v2_sha": r["installed_sha"]}),
    );
    set_stage(dir, "rolled-back")?;
    click(main, button)?;
    ui::wait_shown(app, DIALOG)?;
    ui::press(app, DIALOG, Key::Access('o'))?;
    phase(main, "the rollback to install", &["restarting"])?;
    std::thread::sleep(Duration::from_secs(120));
    Err("the app did not restart after the rollback".into())
}

fn applications(app: &AppHandle, main: &Webview, dir: &Path) -> Result<(), String> {
    match stage(dir).as_str() {
        "" => {
            main.eval("location.hash = '#/settings/updates/app'")
                .map_err(|e| e.to_string())?;
            set_source(app, main, &feed()?)?;
            report(app, main, dir, "first")?;
            set_stage(dir, "updated")?;
            update_now(main)
        }
        "updated" => {
            report(app, main, dir, "updated")?;
            set_stage(dir, "rolled-back")?;
            click(main, "[data-part=app-rollback][data-version=\"0.1.0\"]")?;
            ui::wait_shown(app, DIALOG)?;
            ui::press(app, DIALOG, Key::Access('o'))?;
            phase(main, "the rollback to install", &["restarting"])?;
            std::thread::sleep(Duration::from_secs(120));
            Err("the app did not restart after the rollback".into())
        }
        "rolled-back" => {
            report(app, main, dir, "rolled-back")?;
            log("update_applications_done", json!({}));
            Ok(())
        }
        s => Err(format!("unknown update stage {s:?}")),
    }
}

pub(crate) fn run(app: &AppHandle, main: &Webview, dir: PathBuf) -> Result<(), String> {
    let case = std::env::var("PLUXY_APP_TEST_UPDATE_CASE").unwrap_or_default();
    match case.as_str() {
        "no-roots" => {
            main.eval("location.hash = '#/settings/updates/app'")
                .map_err(|e| e.to_string())?;
            set_source(app, main, &feed()?)?;
            refused(app, main, &dir, &case)?
        }
        "deb" | "rpm" | "unknown" | "msi" | "shared" | "bare" | "group-writable" | "linked"
        | "staff-entry" | "wheel-entry" | "inherited-entry" | "bundle-entry" | "not-yours"
        | "not-admin" | "dmg" => refused(app, main, &dir, &case)?,
        "open" | "admitted" => {
            check(main, &dir, "good", "0.2.0")?;
            let available = wait_for("the updater's view", || {
                Some(update_attr(main, "available")).filter(|a| !a.is_null())
            })?;
            log(
                &format!("update_{case}"),
                json!({"available": available, "reason": update_attr(main, "reason"),
                       "installed": installed(app), "installed_sha": installed_sha(app),
                       "pid": std::process::id()}),
            );
        }
        "applications" => applications(app, main, &dir)?,
        "parts" => {
            check(main, &dir, "good", "0.2.0")?;
            fs::write(dir.join("hold-parts"), "").map_err(|e| e.to_string())?;
            click(main, "[data-part=app-update-now]")?;
            phase(main, "the update to install", &["installing"])?;
            std::thread::sleep(Duration::from_secs(150));
            return Err("the update was not ended between two parts".into());
        }
        "parts-undone" => {
            let updates = updates_dir(app)?;
            let v1 = fs::read_to_string(dir.join("v1.sha256")).map_err(|e| e.to_string())?;
            let kept = kept_path(
                &updates,
                &Pinned {
                    version: "0.1.0".into(),
                    sha256: v1.trim().into(),
                },
            );
            let r = report(app, main, &dir, "parts-undone")?;
            log(
                "update_parts_undone",
                json!({"pending": updates.join("pending.json").exists(),
                       "kept": kept, "kept_sha": digest(&kept).unwrap_or_default(),
                       "installed_sha": r["installed_sha"], "beside": r["beside"],
                       "version": r["version"],
                       "launched_as": std::env::current_exe().ok()
                           .and_then(|e| e.file_name().map(|n| n.to_string_lossy().into_owned()))}),
            );
        }
        "update" => match stage(&dir).as_str() {
            "" => return first(app, main, &dir),
            "refused" => return after_refused(app, main, &dir),
            "updated" => return updated(app, main, &dir),
            "rolled-back" => {
                report(app, main, &dir, "rolled-back")?;
                log("update_done", json!({}));
            }
            s => return Err(format!("unknown update stage {s:?}")),
        },
        c => return Err(format!("unknown update case {c:?}")),
    }
    log("quit", json!({}));
    crate::quit(app);
    Ok(())
}
