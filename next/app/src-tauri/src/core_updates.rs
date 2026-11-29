use crate::conn::{CoreChange, RecoveryPlan, Shared, Versions, View};
use crate::MAIN;
use crate::{trusted, App};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Emitter, EventTarget, Manager, Webview};

pub(crate) struct Pending {
    action: String,
    change: CoreChange,
}

enum Ask {
    Install(String),
    Rollback(String),
    Adopt,
}

impl Ask {
    fn name(&self) -> &'static str {
        match self {
            Ask::Install(_) => "install",
            Ask::Rollback(_) => "rollback",
            Ask::Adopt => "adopt",
        }
    }
}

async fn blocking<T: Send + 'static>(f: impl FnOnce() -> T + Send + 'static) -> Result<T, String> {
    tauri::async_runtime::spawn_blocking(f)
        .await
        .map_err(|e| e.to_string())
}

#[tauri::command]
pub async fn core_versions(webview: Webview) -> Result<Versions, String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    blocking(move || app.state::<App>().conn.grab().versions()).await
}

#[tauri::command]
pub async fn core_install(webview: Webview, version: String) -> Result<(), String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    blocking(move || ask(&app, Ask::Install(version))).await?
}

#[tauri::command]
pub async fn core_rollback(webview: Webview, version: String) -> Result<(), String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    blocking(move || ask(&app, Ask::Rollback(version))).await?
}

#[tauri::command]
pub async fn core_adopt(webview: Webview) -> Result<(), String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    blocking(move || ask(&app, Ask::Adopt)).await?
}

fn ask(app: &AppHandle, ask: Ask) -> Result<(), String> {
    use crate::confirmation::{self, Action, Package};
    let st = app.state::<App>();
    let name = ask.name();
    {
        let mut slot = st.core_change.lock().unwrap();
        if slot.is_some() {
            return Err("another core change is waiting for confirmation".into());
        }
        *slot = Some(Pending {
            action: String::new(),
            change: CoreChange::Rollback(String::new()),
        });
    }
    let release = |e: String| {
        *st.core_change.lock().unwrap() = None;
        e
    };
    let home = std::env::var_os("HOME")
        .map(std::path::PathBuf::from)
        .unwrap_or_default();
    let checked = (|| -> Result<(String, Package, Vec<std::path::PathBuf>, CoreChange), String> {
        match ask {
            Ask::Install(version) => {
                let trust = crate::trust::TrustStore::load(&home)?;
                let conn = st.conn.grab();
                let source = conn.core_source()?;
                let store = conn.store()?;
                drop(conn);
                let again = store.installed(&version);
                let staged = store.stage(&trust, &source, &version)?;

                let what = format!(
                    "{} core {} ({}) from {} and run it as the app's core. Signed by key {}; archive SHA-256 {}.",
                    if again { "Install again (repair)" } else { "Install" },
                    staged.version(),
                    crate::cores::platform(),
                    staged.source(),
                    staged.key_id(),
                    staged.sha256()
                );
                let executor = Package {
                    id: crate::cores::CORE_ID.into(),
                    source: staged.source().into(),
                    digest: staged.sha256().into(),
                    signer: staged.key_id().into(),
                    contract: format!("core {}", staged.version()),
                    generation: 0,
                };
                let files = vec![staged.path().to_path_buf()];
                Ok((what, executor, files, CoreChange::Install(staged)))
            }
            Ask::Rollback(version) => {
                let mut conn = st.conn.grab();
                conn.prepare_rollback(&version)?;
                let folder = conn.store()?.folder(&version);
                let from = conn.view().core.and_then(|c| c.version);
                drop(conn);
                let what = format!(
                    "Roll the app's core back from {} to the installed core {version}, and run it.",
                    from.as_deref().unwrap_or("no core")
                );
                let executor = Package {
                    id: crate::cores::CORE_ID.into(),
                    source: "installed".into(),
                    digest: String::new(),
                    signer: String::new(),
                    contract: format!("core {version}"),
                    generation: 0,
                };
                let files = vec![folder.join(crate::cores::PROGRAM)];
                Ok((what, executor, files, CoreChange::Rollback(version)))
            }
            Ask::Adopt => {
                let (path, sha256, size) = st.conn.grab().prepare_adopt()?;
                let what = adopt_what(&path, size, &sha256);
                let executor = Package {
                    id: "custom core".into(),
                    source: path.display().to_string(),
                    digest: sha256.clone(),
                    signer: String::new(),
                    contract: "core program".into(),
                    generation: 0,
                };
                let files = vec![path.clone()];
                Ok((
                    what,
                    executor,
                    files,
                    CoreChange::Adopt { path, sha256, size },
                ))
            }
        }
    })();
    let (what, executor, files, change) = checked.map_err(release)?;
    let plain = matches!(change, CoreChange::Adopt { .. });
    let app_package = Package {
        id: "pluxy app".into(),
        source: "the app's window".into(),
        digest: String::new(),
        signer: String::new(),
        contract: "the app's own core".into(),
        generation: 0,
    };
    let action = Action {
        what,
        chain: vec![app_package],
        executor,
        native_tool: true,
        files,
        launch: None,
        environment: None,
    };
    let id = {
        let mut c = st.confirmations.lock().unwrap();
        if plain {
            c.prepare_plain(action)
        } else {
            c.prepare_main(action)
        }
        .and_then(|p| c.queue(p))
    }
    .map_err(release)?;
    *st.core_change.lock().unwrap() = Some(Pending {
        action: id.clone(),
        change,
    });
    if let Err(e) = confirmation::request(app, id.clone()) {
        return Err(release(e));
    }
    let app = app.clone();
    std::thread::spawn(move || settle(&app, &id, name));
    Ok(())
}

pub(crate) fn adopt_what(path: &std::path::Path, size: u64, sha256: &str) -> String {
    format!(
        "Run this program as pluxy?\n\nThe app copies {} ({}, SHA-256 {}) into its own folder and runs the copy. It is not signed: use only a program you trust.",
        crate::confirmation::escape_format_characters(&path.display().to_string()),
        size_text(size),
        sha256.get(..12).unwrap_or(sha256)
    )
}

fn size_text(bytes: u64) -> String {
    match bytes {
        b if b < 1_000 => format!("{b} bytes"),
        b if b < 1_000_000 => format!("{:.1} KB", b as f64 / 1e3),
        b => format!("{:.1} MB", b as f64 / 1e6),
    }
}

fn apply_settled(
    conn: &Shared,
    wait: Duration,
    pending: &mut Option<CoreChange>,
    authorized: bool,
    name: &'static str,
    version: &str,
) -> Option<(View, RecoveryPlan)> {
    loop {
        let attempt = conn.long_viewed_waiting(wait, |conn| match pending.take() {
            Some(change) if authorized => match conn.apply(change) {
                Ok(()) => {
                    let running = conn
                        .view()
                        .core
                        .and_then(|c| c.version)
                        .unwrap_or_else(|| version.to_string());
                    conn.record_outcome(name, &running, "done", None);
                }
                Err(e) => conn.record_outcome(name, version, "failed", Some(e)),
            },
            _ => conn.record_outcome(name, version, "cancelled", None),
        });
        match attempt {
            Ok(((), view, plan)) => return Some((view, plan)),
            Err(_) if conn.stopping() => return None,
            Err(_) => {}
        }
    }
}

fn settle(app: &AppHandle, id: &str, name: &'static str) {
    let st = app.state::<App>();
    let deadline = Instant::now() + crate::confirmation::WAIT;
    let result = loop {
        if let Some(r) = st.confirmations.lock().unwrap().take_result(id) {
            break Some(r);
        }
        if Instant::now() > deadline {
            break None;
        }
        std::thread::sleep(Duration::from_millis(100));
    };
    let authorized = match result {
        Some(Ok(Some(token))) => st.confirmations.lock().unwrap().consume(id, &token).is_ok(),
        _ => false,
    };
    let mut pending = st
        .core_change
        .lock()
        .unwrap()
        .take_if(|p| p.action == id)
        .map(|p| p.change);
    let version = match &pending {
        Some(CoreChange::Install(s)) => s.version().to_string(),
        Some(CoreChange::Rollback(v)) => v.clone(),
        Some(CoreChange::Adopt { sha256, .. }) => crate::cores::Store::adopted_id(sha256),
        None => String::new(),
    };
    let settled = apply_settled(
        &st.conn,
        Duration::from_secs(60),
        &mut pending,
        authorized,
        name,
        &version,
    );
    let v = match settled {
        Some((v, plan)) => {
            crate::recovery::schedule(app.clone(), plan);
            v
        }
        None => st.conn.read(),
    };
    crate::show_status(app, &v);
    let _ = app.emit_to(EventTarget::webview(MAIN), "pluxy-connection", ());
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::conn::{Connection, Dirs};

    #[test]
    fn a_confirmed_change_waits_for_a_busy_connection_instead_of_being_dropped() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-settle-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        let conn = Shared::new(Connection::open(dirs, None));
        let conn = &conn;
        let (entered_tx, entered) = std::sync::mpsc::channel();
        let (release_tx, release) = std::sync::mpsc::channel::<()>();
        let mut pending = Some(CoreChange::Rollback("1.0.0".into()));
        std::thread::scope(|s| {
            s.spawn(move || {
                let _ = conn.long(|_| {
                    entered_tx.send(()).unwrap();
                    release.recv().unwrap();
                });
            });
            entered.recv_timeout(Duration::from_secs(5)).unwrap();
            let settling = s.spawn(|| {
                apply_settled(
                    conn,
                    Duration::from_millis(100),
                    &mut pending,
                    true,
                    "rollback",
                    "1.0.0",
                )
            });
            std::thread::sleep(Duration::from_millis(400));
            assert!(
                !settling.is_finished(),
                "the change gave up on a busy connection"
            );
            release_tx.send(()).unwrap();
            assert!(settling.join().unwrap().is_some());
        });
        assert!(pending.is_none());
        let outcome = conn.grab().versions().outcome.expect("an outcome");
        assert_eq!(
            (outcome.action, outcome.version.as_str()),
            ("rollback", "1.0.0")
        );
        assert_eq!(outcome.result, "failed");
        let _ = std::fs::remove_dir_all(dir);
    }

    #[test]
    fn a_change_is_given_up_only_when_the_app_is_quitting() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-settle-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        let conn = Shared::new(Connection::open(dirs, None));
        conn.stop_when_idle_within(Duration::from_millis(50));
        let mut pending = Some(CoreChange::Rollback("1.0.0".into()));
        let settled = apply_settled(
            &conn,
            Duration::from_millis(100),
            &mut pending,
            true,
            "rollback",
            "1.0.0",
        );
        assert!(settled.is_none());
        assert!(pending.is_some());
        let _ = std::fs::remove_dir_all(dir);
    }
}
