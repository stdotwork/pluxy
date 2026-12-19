#[path = "support/releases.rs"]
mod releases;

use pluxy_app::client::{certificates, Client};
#[cfg(target_os = "linux")]
use pluxy_app::conn::CoreChange;
use pluxy_app::conn::{Change, Connection, Dirs, Kept, KeptIn, Mode, Settings};
use pluxy_app::kept_key::KeyringRefusal;
#[cfg(target_os = "linux")]
use pluxy_app::managed::OnExit;
use serde_json::Value;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::{Arc, Mutex};
use std::thread::JoinHandle;

fn repo_dir() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../..")
}

struct Temp(PathBuf);

impl std::ops::Deref for Temp {
    type Target = Path;
    fn deref(&self) -> &Path {
        &self.0
    }
}

impl Drop for Temp {
    fn drop(&mut self) {
        releases::remove_all(&self.0);
    }
}

fn temp(name: &str) -> Temp {
    let d = std::env::temp_dir().join(format!(
        "pluxy-app-{name}-{}",
        pluxy_app::managed::random_key()
    ));
    std::fs::create_dir_all(&d).unwrap();
    Temp(d)
}

fn dirs(root: &Path) -> Dirs {
    let d = Dirs {
        config: root.join("config"),
        core: root.join("core"),
        cores: root.join("cores"),
    };
    #[cfg(target_os = "linux")]
    releases::first_config_on_a_free_port(&d.core);
    d
}

fn echo_stderr(stderr: std::process::ChildStderr) -> (Arc<Mutex<Vec<String>>>, JoinHandle<()>) {
    let lines = Arc::new(Mutex::new(Vec::new()));
    let kept = Arc::clone(&lines);
    let reader = std::thread::spawn(move || {
        for line in BufReader::new(stderr).lines().map_while(Result::ok) {
            eprintln!("panelcore: {line}");
            kept.lock().unwrap().push(line);
        }
    });
    (lines, reader)
}

struct Core {
    child: Child,
    stdin: Option<ChildStdin>,
    base: String,
    key: String,
    ca: Option<String>,
    config: PathBuf,
}

impl Core {
    fn start(tls: bool) -> Core {
        let mut cmd = Command::new("go");
        cmd.args(["run", "./tests/e2e/panelcore"]);
        if tls {
            cmd.arg("-tls");
        }
        let mut child = cmd
            .current_dir(repo_dir())
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .spawn()
            .expect("go run ./tests/e2e/panelcore");
        let (stderr, reader) = echo_stderr(child.stderr.take().unwrap());
        let mut line = String::new();
        BufReader::new(child.stdout.take().unwrap())
            .read_line(&mut line)
            .unwrap();
        if line.is_empty() {
            let status = child.wait().unwrap();
            reader.join().unwrap();
            panic!(
                "panelcore ended with {status} before its first line; it said on stderr:\n{}",
                stderr.lock().unwrap().join("\n")
            );
        }
        let v: Value =
            serde_json::from_str(&line).unwrap_or_else(|e| panic!("panelcore said {line:?}: {e}"));
        Core {
            stdin: child.stdin.take(),
            child,
            base: v["base"].as_str().unwrap().into(),
            key: v["key"].as_str().unwrap().into(),
            ca: v["ca"].as_str().map(String::from),
            config: v["config"].as_str().unwrap().into(),
        }
    }

    fn client(&self) -> Client {
        let certs = self
            .ca
            .as_ref()
            .map(|f| certificates(&std::fs::read(f).unwrap()).unwrap());
        Client::new(&self.base, certs)
    }

    fn status(&self, key: &str) -> u16 {
        self.client().call(key, "GET", "/status", None).status
    }
}

fn rotate(c: &mut Connection) -> pluxy_app::conn::Rotation {
    c.rotate_key()
        .unwrap_or_else(|r| panic!("rotation failed: {r:?}"))
}

fn holds_only_a_hash_of(config: &Path, key: &str) -> bool {
    let cfg: Value = serde_json::from_slice(&std::fs::read(config).unwrap()).unwrap();
    let stored = cfg["management_key"].as_str().unwrap_or_default();
    stored.len() == 60 && stored.starts_with("$2") && stored != key
}

#[cfg(target_os = "linux")]
fn local_key(config: &Path) -> String {
    std::fs::read_to_string(pluxy_app::managed::local_key_path(config))
        .unwrap()
        .trim()
        .to_string()
}

impl Drop for Core {
    fn drop(&mut self) {
        if let Some(mut s) = self.stdin.take() {
            let _ = s.flush();
        }
        let _ = self.child.wait();
    }
}

fn page_extensions(c: &Connection) -> Vec<String> {
    let r = c.caller().call("GET", "/ui", None);
    assert_eq!(r.status, 200, "{r:?}");
    r.body.unwrap()["extensions"]
        .as_array()
        .unwrap()
        .iter()
        .filter(|e| !e["pages"].as_array().unwrap().is_empty())
        .map(|e| e["id"].as_str().unwrap().to_string())
        .collect()
}

#[cfg(target_os = "linux")]
fn alive(pid: u32) -> bool {
    std::fs::read_to_string(format!("/proc/{pid}/stat"))
        .map(|s| !s.rsplit(") ").next().unwrap_or("").starts_with('Z'))
        .unwrap_or(false)
}

#[test]
#[cfg(target_os = "linux")]
fn managed_runs_its_own_core_and_stops_it() {
    let root = temp("managed");
    let out = Command::new("go")
        .args(["run", "./tests/e2e/panelcore", "-prepare"])
        .arg(root.join("program"))
        .current_dir(repo_dir())
        .stderr(Stdio::inherit())
        .output()
        .unwrap();
    assert!(out.status.success());
    let program = root.join("program");
    releases::build_core(&program, "1.0.0");
    let source = root.join("source");
    std::fs::create_dir_all(&source).unwrap();
    let index = source.join("index.json");
    let keys = releases::Keys::new(&index);
    let release = releases::release(&source, &keys, "1.0.0", &releases::pack(&program), true);
    releases::write_index(&index, &[release]);

    let mut c = releases::open_conn(dirs(&root), None);
    assert_eq!(c.view().mode, None);
    c.change(Change {
        mode: Some(Mode::Managed),
        core_source: Some(index.display().to_string()),
        ..Change::default()
    })
    .unwrap();
    let staged = c
        .install_target()
        .and_then(|t| t.stage(&keys, "1.0.0"))
        .unwrap();
    c.apply(CoreChange::Install(staged)).unwrap();
    let v = c.view();
    assert!(v.signed_in, "{v:?}");
    let target = v.target.clone().unwrap();
    assert!(target.starts_with("http://127.0.0.1:"), "{target}");
    let pid = c.core_pid().unwrap();
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    assert!(page_extensions(&c).is_empty());
    let r = c.caller().call(
        "POST",
        "/packages",
        Some(&serde_json::json!({"id": "test/alpha", "registry": "bundled", "enable": true, "allow_unverified": true})),
    );
    assert_eq!(r.status, 200, "{r:?}");
    assert!(page_extensions(&c).contains(&"test/alpha".to_string()));
    c.sign_out().unwrap();
    assert!(c.view().signed_in);
    assert!(c.sign_in("wrong", false).is_err());

    c.stop_core();
    assert!(!alive(pid), "core {pid} still runs");
    drop(c);
    let mut c = releases::open_conn(dirs(&root), None);
    assert_eq!(c.view().target.as_deref(), Some(target.as_str()));
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    let pid = c.core_pid().unwrap();
    c.change(Change {
        mode: Some(Mode::Local),
        url: Some("http://127.0.0.1:9".into()),
        ..Change::default()
    })
    .unwrap();
    assert!(
        !alive(pid),
        "core {pid} still runs after switching to local mode"
    );
    drop(c);
}

#[test]
fn local_connects_to_a_running_core_and_leaves_it_running() {
    let core = Core::start(false);
    let root = temp("local");
    let mut c = releases::open_conn(dirs(&root), None);
    let refused = c.change(Change {
        mode: Some(Mode::Local),
        url: Some("http://192.0.2.1:8400".into()),
        ..Change::default()
    });
    assert!(refused.unwrap_err().contains("not on this computer"));
    c.change(Change {
        mode: Some(Mode::Local),
        url: Some(core.base.clone()),
        ..Change::default()
    })
    .unwrap();
    assert_eq!(
        c.sign_in(&pluxy_app::managed::random_key(), false)
            .unwrap_err(),
        "This management key was not accepted."
    );
    assert!(!c.view().signed_in);
    c.sign_in(&core.key, false).unwrap();
    let v = c.view();
    assert_eq!(
        (v.mode, v.target.as_deref(), v.signed_in),
        (Some(Mode::Local), Some(core.base.as_str()), true)
    );
    assert!(!v.remembered);
    assert!(page_extensions(&c).contains(&"test/alpha".to_string()));
    assert_eq!(c.core_pid(), None);

    drop(c);
    let mut c = releases::open_conn(dirs(&root), None);
    assert!(!c.view().signed_in);
    assert_eq!(c.caller().call("GET", "/status", None).status, 401);
    c.sign_in(&core.key, true).unwrap();
    drop(c);
    let mut c = releases::open_conn(dirs(&root), None);
    assert!(c.view().signed_in && c.view().remembered);
    c.sign_out().unwrap();
    assert!(!c.view().signed_in && !c.view().remembered);
    drop(c);

    let direct = pluxy_app::client::Client::new(&core.base, None);
    assert_eq!(direct.call(&core.key, "GET", "/status", None).status, 200);
}

#[test]
fn remote_needs_https_and_trusts_the_given_authority_only() {
    let core = Core::start(true);
    let ca = core.ca.clone().unwrap();
    assert!(core.base.starts_with("https://"));
    let root = temp("remote");
    let mut c = releases::open_conn(dirs(&root), None);

    let http = core.base.replacen("https://", "http://", 1);
    let refused = c.change(Change {
        mode: Some(Mode::Remote),
        url: Some(http),
        ..Change::default()
    });
    assert!(refused.unwrap_err().contains("https"));
    c.change(Change {
        mode: Some(Mode::Remote),
        url: Some(core.base.clone()),
        ..Change::default()
    })
    .unwrap();
    let error = c.sign_in(&core.key, false).unwrap_err();
    assert!(error.contains("TLS"), "{error}");
    assert!(!error.contains(&core.key));
    c.change(Change {
        mode: Some(Mode::Remote),
        url: Some(core.base.clone()),
        ca_file: Some(ca.clone()),
        ..Change::default()
    })
    .unwrap();
    c.sign_in(&core.key, true).unwrap();
    let v = c.view();
    assert_eq!(
        (v.mode, v.target.as_deref(), v.signed_in),
        (Some(Mode::Remote), Some(core.base.as_str()), true)
    );
    assert_eq!(v.ca_file.as_deref(), Some(ca.as_str()));
    assert!(page_extensions(&c).contains(&"test/alpha".to_string()));
    drop(c);
    let c = releases::open_conn(dirs(&root), None);
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    drop(c);
}

#[test]
fn local_rotation_keeps_the_new_key_as_the_old_one_was_kept() {
    let core = Core::start(false);
    let root = temp("rotate-local");
    let mut c = releases::open_conn(dirs(&root), None);
    c.change(Change {
        mode: Some(Mode::Local),
        url: Some(core.base.clone()),
        ..Change::default()
    })
    .unwrap();

    c.sign_in(&core.key, true).unwrap();
    let in_flight = c.caller();
    let first = rotate(&mut c);
    assert_eq!(
        first.kept,
        Kept::Device(KeptIn::File(
            dirs(&root).settings(),
            KeyringRefusal::Absent("this computer has no keyring the app can use".into())
        ))
    );
    assert!(holds_only_a_hash_of(&core.config, &first.key));
    assert_ne!(first.key, core.key);
    assert_eq!(core.status(&core.key), 401);
    assert_eq!(core.status(&first.key), 200);
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    let settings = dirs(&root).settings();
    assert_eq!(
        Settings::load(&settings).unwrap().key,
        Some(first.key.clone())
    );
    assert!(c.view().error.is_none());
    assert_eq!(in_flight.call("GET", "/status", None).status, 401);
    assert_eq!(
        in_flight
            .call_or_retry("GET", "/status", None, || c.caller())
            .status,
        200
    );
    drop(c);
    let mut c = releases::open_conn(dirs(&root), None);
    assert!(c.view().signed_in && c.view().remembered);
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);

    c.sign_out().unwrap();
    c.sign_in(&first.key, false).unwrap();
    let second = rotate(&mut c);
    assert_eq!(second.kept, Kept::Session);
    assert!(holds_only_a_hash_of(&core.config, &second.key));
    assert_eq!(core.status(&first.key), 401);
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    assert_eq!(Settings::load(&settings).unwrap().key, None);
    drop(c);
    let mut c = releases::open_conn(dirs(&root), None);
    assert!(!c.view().signed_in);
    assert_eq!(
        c.sign_in(&first.key, false).unwrap_err(),
        "This management key was not accepted."
    );
    c.sign_in(&second.key, false).unwrap();

    c.sign_in(&second.key, true).unwrap();
    #[cfg(unix)]
    let config = dirs(&root).config;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        std::fs::set_permissions(&config, std::fs::Permissions::from_mode(0o500)).unwrap();
        let third = c.rotate_key();
        std::fs::set_permissions(&config, std::fs::Permissions::from_mode(0o700)).unwrap();
        let third = third.unwrap_or_else(|r| panic!("rotation failed: {r:?}"));
        let Kept::NotSaved(why) = &third.kept else {
            panic!("a failed save was not reported: {:?}", third.kept)
        };
        assert!(why.contains("could not be kept on this device"), "{why}");
        assert!(!why.contains(&third.key));
        assert_eq!(c.view().error.as_deref(), Some(why.as_str()));
        assert_eq!(c.caller().call("GET", "/status", None).status, 200);
        assert_eq!(core.status(&second.key), 401);
        assert_eq!(
            Settings::load(&settings).unwrap().key,
            Some(second.key.clone())
        );
        drop(c);
        let mut c = releases::open_conn(dirs(&root), None);
        assert_eq!(c.caller().call("GET", "/status", None).status, 401);
        c.sign_in(&third.key, true).unwrap();
        assert!(c.view().error.is_none());
        drop(c);
        let c = releases::open_conn(dirs(&root), None);
        assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    }
}

#[test]
#[cfg(target_os = "linux")]
fn managed_rotation_survives_restarting_the_core() {
    let root = temp("rotate-managed");
    let out = Command::new("go")
        .args(["run", "./tests/e2e/panelcore", "-prepare"])
        .arg(root.join("program"))
        .current_dir(repo_dir())
        .stderr(Stdio::inherit())
        .output()
        .unwrap();
    assert!(out.status.success());
    let program: Value = serde_json::from_slice(&out.stdout).unwrap();
    let mut c = releases::open_conn(dirs(&root), None);
    adopt(&mut c, program["core"].as_str().unwrap());
    let config = dirs(&root).core.join("config.json");
    let local = local_key(&config);
    let base = c.view().target.unwrap();
    let rotated = rotate(&mut c);
    assert_eq!(rotated.kept, Kept::Core);
    assert!(holds_only_a_hash_of(&config, &rotated.key));
    assert_ne!(rotated.key, local);
    assert_eq!(
        local_key(&config),
        local,
        "a new management key changed the local key"
    );
    let direct = Client::new(&base, None);
    assert_eq!(
        direct.call(&rotated.key, "GET", "/status", None).status,
        200
    );
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    assert_eq!(Settings::load(&dirs(&root).settings()).unwrap().key, None);
    c.stop_core();
    drop(c);
    assert!(!pluxy_app::managed::local_key_path(&config).exists());
    let c = releases::open_conn(dirs(&root), None);
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    assert_eq!(direct.call(&local, "GET", "/status", None).status, 401);
    assert_eq!(
        direct.call(&rotated.key, "GET", "/status", None).status,
        200
    );
    drop(c);
}

#[cfg(target_os = "linux")]
fn adopt(c: &mut Connection, program: &str) {
    c.change(Change {
        mode: Some(Mode::Managed),
        core_path: Some(program.into()),
        ..Change::default()
    })
    .unwrap();
    let (path, sha256, size) = c.prepare_adopt().unwrap();
    c.apply(CoreChange::Adopt { path, sha256, size }).unwrap();
}

#[cfg(target_os = "linux")]
fn prepared_core(root: &Path) -> String {
    let out = Command::new("go")
        .args(["run", "./tests/e2e/panelcore", "-prepare"])
        .arg(root.join("program"))
        .current_dir(repo_dir())
        .stderr(Stdio::inherit())
        .output()
        .unwrap();
    assert!(out.status.success());
    let program: Value = serde_json::from_slice(&out.stdout).unwrap();
    program["core"].as_str().unwrap().to_string()
}

#[test]
#[cfg(target_os = "linux")]
fn start_leaves_a_live_core_alone_and_restart_replaces_it() {
    let root = temp("start");
    let program = prepared_core(&root);
    let mut c = releases::open_conn(dirs(&root), None);
    adopt(&mut c, &program);
    let first = c.core_pid().expect("the adopted core runs");
    c.resume_core().unwrap();
    assert_eq!(c.core_pid(), Some(first), "Start replaced a running core");
    c.restart_core().unwrap();
    let second = c.core_pid().expect("Restart runs a core");
    assert_ne!(second, first, "Restart kept the old core");
    c.stop_core();
    assert_eq!(c.core_pid(), None);
}

#[test]
#[cfg(target_os = "linux")]
fn a_core_that_exits_before_anyone_watches_is_recovered() {
    use std::time::{Duration, Instant};
    let root = temp("early");
    let program = prepared_core(&root);
    let (exited, exit) = std::sync::mpsc::channel();
    let on_exit: OnExit = std::sync::Arc::new(move || {
        let _ = exited.send(());
    });
    let mut c = releases::open_conn(dirs(&root), Some(on_exit));
    adopt(&mut c, &program);
    assert_eq!(c.view().error, None, "the adopted core started");
    let pid = c.core_pid().expect("the adopted core runs");
    assert!(kill_with_probes(pid));
    exit.recv_timeout(Duration::from_secs(10))
        .expect("the core exited");

    let asked = Instant::now();
    let (_, due) = c.core_exited().expect("the early exit is recovered");
    let core = c.view().core.expect("a managed core view");
    assert_eq!(core.state, "recovering");
    assert!(
        core.detail
            .as_deref()
            .is_some_and(|d| d.contains("signal: 9")),
        "{:?}",
        core.detail
    );
    let delay = due.duration_since(asked);
    assert!(
        delay >= Duration::from_millis(1900) && delay <= Duration::from_secs(3),
        "{delay:?}"
    );
    c.stop_core();
}

#[test]
fn remote_rotation_keeps_the_key_across_a_restart() {
    let core = Core::start(true);
    let root = temp("rotate-remote");
    let mut c = releases::open_conn(dirs(&root), None);
    c.change(Change {
        mode: Some(Mode::Remote),
        url: Some(core.base.clone()),
        ca_file: core.ca.clone(),
        ..Change::default()
    })
    .unwrap();
    c.sign_in(&core.key, true).unwrap();
    let rotated = rotate(&mut c);
    assert_eq!(
        rotated.kept,
        Kept::Device(KeptIn::File(
            dirs(&root).settings(),
            KeyringRefusal::Absent("this computer has no keyring the app can use".into())
        ))
    );
    assert!(holds_only_a_hash_of(&core.config, &rotated.key));
    assert_eq!(core.status(&core.key), 401);
    drop(c);
    let mut c = releases::open_conn(dirs(&root), None);
    assert!(c.view().signed_in && c.view().remembered);
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    assert_eq!(core.status(&rotated.key), 200);
}

#[test]
#[cfg(target_os = "linux")]
fn the_connection_answers_while_the_core_restarts() {
    use pluxy_app::conn::Shared;
    use std::time::{Duration, Instant};
    let root = temp("restart-reads");
    let program = prepared_core(&root);
    let mut c = releases::open_conn(dirs(&root), None);
    adopt(&mut c, &program);
    let first = c.core_pid().expect("the adopted core runs");
    let conn = Shared::new(c);
    let (mut slowest, mut seen_busy) = (Duration::ZERO, false);
    std::thread::scope(|s| {
        let restart = s.spawn(|| conn.long(|c| c.restart_core()));
        while !restart.is_finished() {
            let asked = Instant::now();
            let view = conn.grab().view();
            slowest = slowest.max(asked.elapsed());
            seen_busy |= view.core.is_some_and(|core| core.state == "recovering");
        }
        restart.join().unwrap().unwrap().0.unwrap();
    });
    assert!(seen_busy, "no read saw the restart under way");
    assert!(slowest < Duration::from_millis(500), "{slowest:?}");
    let second = conn.grab().core_pid().expect("Restart runs a core");
    assert_ne!(second, first);
    conn.grab().stop_core();
}

#[cfg(target_os = "linux")]
fn kill_with_probes(pid: u32) -> bool {
    let probes: Vec<i32> = std::fs::read_dir(format!("/proc/{pid}/task"))
        .into_iter()
        .flatten()
        .flatten()
        .filter_map(|task| std::fs::read_to_string(task.path().join("children")).ok())
        .flat_map(|ids| {
            ids.split_whitespace()
                .filter_map(|id| id.parse().ok())
                .collect::<Vec<i32>>()
        })
        .collect();
    let killed = unsafe { libc::kill(pid as i32, libc::SIGKILL) } == 0;
    for probe in probes {
        unsafe {
            libc::kill(-probe, libc::SIGKILL);
            libc::kill(probe, libc::SIGKILL);
        }
    }
    killed
}

#[cfg(target_os = "linux")]
fn gone(pid: u32) -> bool {
    let until = std::time::Instant::now() + std::time::Duration::from_secs(5);
    while std::time::Instant::now() < until {
        if !Path::new(&format!("/proc/{pid}")).exists() {
            return true;
        }
        std::thread::sleep(std::time::Duration::from_millis(20));
    }
    false
}

#[test]
#[cfg(target_os = "linux")]
fn a_quit_that_gives_up_waiting_still_stops_the_core_when_the_operation_ends() {
    use pluxy_app::conn::Shared;
    use std::time::Duration;
    let root = temp("quit-busy");
    let program = prepared_core(&root);
    let mut c = releases::open_conn(dirs(&root), None);
    adopt(&mut c, &program);
    let pid = c.core_pid().expect("the adopted core runs");
    let conn = Shared::new(c);
    let conn = &conn;
    let (entered_tx, entered) = std::sync::mpsc::channel();
    let (release_tx, release) = std::sync::mpsc::channel::<()>();
    std::thread::scope(|s| {
        let operation = s.spawn(move || {
            conn.long(|_| {
                entered_tx.send(()).unwrap();
                release.recv().unwrap();
            })
        });
        entered.recv_timeout(Duration::from_secs(5)).unwrap();
        conn.stop_when_idle_within(Duration::from_millis(100));
        let owned = Path::new(&format!("/proc/{pid}")).exists();
        let refused = conn.long(|_| ()).is_err();
        release_tx.send(()).unwrap();
        assert!(owned, "the quit stopped a core the operation still owned");
        assert!(refused, "a new operation started during the quit");
        operation.join().unwrap().unwrap();
    });
    assert_eq!(conn.grab().core_pid(), None, "the core outlived the quit");
    assert!(gone(pid), "the core {pid} still runs");
}

#[test]
#[cfg(target_os = "linux")]
fn the_view_of_a_long_operation_shows_a_core_exit_seen_during_it() {
    use pluxy_app::conn::Shared;
    use std::time::Duration;
    let root = temp("exit-during-view");
    let program = prepared_core(&root);
    let mut c = releases::open_conn(dirs(&root), None);
    adopt(&mut c, &program);
    let pid = c.core_pid().expect("the adopted core runs");
    let conn = Shared::new(c);
    let conn = &conn;
    let (entered_tx, entered) = std::sync::mpsc::channel();
    let (release_tx, release) = std::sync::mpsc::channel::<()>();
    let view = std::thread::scope(|s| {
        let operation = s.spawn(move || {
            conn.long_viewed(|_| {
                entered_tx.send(()).unwrap();
                release.recv().unwrap();
            })
        });
        entered.recv_timeout(Duration::from_secs(5)).unwrap();
        let killed = kill_with_probes(pid);
        let died = gone(pid);
        let seen = conn.grab().core_exited();
        release_tx.send(()).unwrap();
        assert!(killed);
        assert!(died);
        assert_eq!(seen, None);
        operation.join().unwrap().unwrap()
    });
    let (_, view, plan) = view;
    assert!(
        plan.is_some(),
        "the exit seen during the operation was not recovered"
    );
    let core = view.core.expect("a managed core view");
    assert_eq!(core.state, "recovering");
    conn.grab().stop_core();
}
