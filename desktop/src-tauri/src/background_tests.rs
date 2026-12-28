use super::*;
use crate::background::Ran;
use std::ffi::OsStr;
use std::fs::File;
use std::io::{Read, Write};
use std::net::TcpListener;
#[cfg(unix)]
use std::os::fd::AsRawFd;
use std::sync::atomic::AtomicBool;
use std::thread::JoinHandle;

struct FakeCore {
    stop: Arc<AtomicBool>,
    thread: Option<JoinHandle<()>>,
}

impl FakeCore {
    fn start(config: &Path) -> Result<FakeCore, String> {
        Self::start_writing(config, true)
    }

    fn start_writing(config: &Path, local_key: bool) -> Result<FakeCore, String> {
        let addr = crate::managed::listen_addr(config)?;
        let cfg: Value = serde_json::from_slice(&fs::read(config).map_err(|e| e.to_string())?)
            .map_err(|e| e.to_string())?;
        let stored = cfg["management_key"]
            .as_str()
            .unwrap_or_default()
            .to_string();
        let key = if crate::managed::is_key_hash(&stored) {
            let fresh = crate::managed::random_key();
            if local_key {
                let path = crate::managed::local_key_path(config);
                fs::create_dir_all(path.parent().unwrap()).map_err(|e| e.to_string())?;
                fs::write(&path, format!("{fresh}\n")).map_err(|e| e.to_string())?;
            }
            fresh
        } else {
            stored
        };
        let listener = TcpListener::bind(addr).map_err(|e| {
            format!(
                "{addr} is in use by another program, so the service could not listen there ({e})"
            )
        })?;
        listener.set_nonblocking(true).unwrap();
        let stop = Arc::new(AtomicBool::new(false));
        let stopping = Arc::clone(&stop);
        let thread = std::thread::spawn(move || {
            while !stopping.load(Ordering::SeqCst) {
                let Ok((mut stream, _)) = listener.accept() else {
                    std::thread::sleep(Duration::from_millis(5));
                    continue;
                };
                let _ = stream.set_nonblocking(false);
                let _ = stream.set_read_timeout(Some(Duration::from_secs(5)));
                let mut head = Vec::new();
                let mut byte = [0];
                while !head.ends_with(b"\r\n\r\n") && stream.read_exact(&mut byte).is_ok() {
                    head.push(byte[0]);
                }
                let head = String::from_utf8_lossy(&head);
                let keyed = head.lines().any(|l| {
                    l.to_ascii_lowercase().starts_with("authorization: bearer ")
                        && l.ends_with(key.as_str())
                });
                let (status, body) = if head.starts_with("GET /v0/management/status ") && keyed {
                    ("200 OK", r#"{"version":"test"}"#)
                } else {
                    (
                        "401 Unauthorized",
                        r#"{"error":{"code":"unauthorized","message":"invalid management key"}}"#,
                    )
                };
                let _ = stream.write_all(
                    format!(
                        "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                        body.len()
                    )
                    .as_bytes(),
                );
            }
            #[cfg(unix)]
            free_the_port_though_a_program_being_started_holds_a_copy(&listener);
        });
        Ok(FakeCore {
            stop,
            thread: Some(thread),
        })
    }
}

#[cfg(unix)]
fn free_the_port_though_a_program_being_started_holds_a_copy(listener: &TcpListener) {
    unsafe { libc::shutdown(listener.as_raw_fd(), libc::SHUT_RDWR) };
}

impl Drop for FakeCore {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::SeqCst);
        if let Some(t) = self.thread.take() {
            let _ = t.join();
        }
    }
}

#[derive(Default)]
struct Systemd {
    unit: Option<(PathBuf, PathBuf)>,
    core: Option<FakeCore>,
    calls: Vec<(String, PathBuf)>,
    refuse: Option<String>,
    restarts: u32,
    logs: Option<String>,
}

impl Systemd {
    fn status(&self) -> String {
        let (program, config) = match &self.unit {
            Some((p, c)) => (
                serde_json::json!(p.display().to_string()),
                serde_json::json!(c.display().to_string()),
            ),
            None => (Value::Null, Value::Null),
        };
        let mut out = serde_json::json!({
            "installed": self.unit.is_some(),
            "unit": "/home/someone/.config/systemd/user/pluxy.service",
            "program": program,
            "config": config,
            "state": if self.core.is_some() { "active" } else if self.unit.is_some() { "inactive" } else { "not-installed" },
            "pid": std::process::id(),
            "restarts": self.restarts,
            "enabled": self.unit.is_some(),
            "starts_at_boot": self.unit.is_some(),
            "answering": self.core.is_some(),
        });
        if let Some(logs) = &self.logs {
            out["logs"] = Value::String(logs.clone());
        }
        out.to_string()
    }

    fn reply(&self, code: i32) -> Ran {
        Ran {
            code: Some(code),
            stdout: self.status().into_bytes(),
            stderr: Vec::new(),
        }
    }

    fn other_config(&self, config: &Path) -> Option<Ran> {
        let (_, have) = self.unit.as_ref()?;
        (have != config).then(|| {
            failed(
                6,
                &format!(
                    "pluxy's service already runs the pluxy of {}",
                    have.display()
                ),
            )
        })
    }

    fn run(&mut self, name: &Path, args: &[&OsStr]) -> Ran {
        let args: Vec<String> = args
            .iter()
            .map(|a| a.to_string_lossy().into_owned())
            .collect();
        assert_eq!(
            (args[0].as_str(), args[2].as_str(), args[4].as_str()),
            ("service", "--config", "--json"),
            "{args:?}"
        );
        let config = PathBuf::from(&args[3]);
        self.calls.push((args[1].clone(), name.to_path_buf()));
        match args[1].as_str() {
            "status" => self.reply(match (&self.unit, &self.core) {
                (None, _) => 5,
                (Some(_), None) => 3,
                _ => 0,
            }),
            "install" => {
                if let Some(r) = self.other_config(&config) {
                    return r;
                }
                if let Some(why) = self.refuse.take() {
                    return failed(1, &why);
                }
                let moved = self.unit.as_ref().is_some_and(|(p, _)| p.as_path() != name);
                self.unit = Some((name.to_path_buf(), config.clone()));
                if moved {
                    self.core = None;
                    self.restarts += 1;
                }
                if self.core.is_none() {
                    match FakeCore::start(&config) {
                        Ok(c) => self.core = Some(c),
                        Err(e) => return failed(1, &e),
                    }
                }
                self.reply(0)
            }
            "stop" if self.unit.is_none() => {
                failed(5, "pluxy's background service is not installed")
            }
            "stop" => {
                self.core = None;
                self.reply(0)
            }
            "restart" => {
                let Some((_, cfg)) = self.unit.clone() else {
                    return failed(5, "pluxy's background service is not installed");
                };
                self.core = None;
                self.restarts += 1;
                self.core = Some(FakeCore::start(&cfg).unwrap());
                self.reply(0)
            }
            "remove" => {
                if let Some(r) = self.other_config(&config) {
                    return r;
                }
                self.core = None;
                self.unit = None;
                self.reply(0)
            }
            other => panic!("pluxy service {other}"),
        }
    }

    fn verbs(&self) -> Vec<&str> {
        self.calls.iter().map(|(v, _)| v.as_str()).collect()
    }
}

fn failed(code: i32, message: &str) -> Ran {
    Ran {
        code: Some(code),
        stdout: Vec::new(),
        stderr: serde_json::json!({"error": {"code": "failed", "message": message}})
            .to_string()
            .into_bytes(),
    }
}

type Fake = Arc<Mutex<Systemd>>;

fn fake(sd: &Fake) -> Runner {
    let sd = Arc::clone(sd);
    Arc::new(move |_: &File, name: &Path, args: &[&OsStr], _: Duration| {
        Ok(sd.lock().unwrap().run(name, args))
    })
}

struct Place {
    dir: PathBuf,
    dirs: Dirs,
    store: Store,
}

impl Drop for Place {
    fn drop(&mut self) {
        cores::remove_tree(&self.dir);
    }
}

fn unpooled_port() -> u16 {
    use std::sync::atomic::AtomicU32;
    use std::sync::OnceLock;
    static NEXT: OnceLock<AtomicU32> = OnceLock::new();
    let next = NEXT.get_or_init(|| {
        AtomicU32::new(u32::from_str_radix(&crate::managed::random_key()[..8], 16).unwrap())
    });
    loop {
        let port = 20000 + (next.fetch_add(1, Ordering::SeqCst) % 10000) as u16;
        if TcpListener::bind(("127.0.0.1", port)).is_ok() {
            return port;
        }
    }
}

fn place() -> Place {
    let dir = std::env::temp_dir().join(format!("pluxy-bg-{}", crate::managed::random_key()));
    let dirs = Dirs {
        config: dir.join("config"),
        core: dir.join("core"),
        cores: dir.join("cores"),
    };
    fs::create_dir_all(&dirs.config).unwrap();
    Settings {
        mode: Some(Mode::Managed),
        ..Settings::default()
    }
    .save(&dirs.settings())
    .unwrap();
    let config = crate::managed::ensure_config(&dirs.core).unwrap();
    let mut cfg: Value = serde_json::from_slice(&fs::read(&config).unwrap()).unwrap();
    cfg["listen"] = Value::String(format!("127.0.0.1:{}", unpooled_port()));
    fs::write(&config, serde_json::to_vec(&cfg).unwrap()).unwrap();
    let store = Store::open(&dirs.cores).unwrap();
    Place { dir, dirs, store }
}

impl Place {
    fn adopt(&self, program: &Path) -> String {
        let (sha, size) = Store::inspect(program).unwrap();
        self.store.adopt(program, &sha, size).unwrap().0
    }

    fn version(&self, n: u32) -> String {
        #[cfg(unix)]
        let p = {
            use std::os::unix::fs::PermissionsExt;
            let p = self.dir.join(format!("program-{n}"));
            fs::write(
                &p,
                format!("#!/bin/sh\necho 'version {n} only stands in' >&2\nexit 1\n"),
            )
            .unwrap();
            fs::set_permissions(&p, fs::Permissions::from_mode(0o755)).unwrap();
            p
        };
        #[cfg(windows)]
        let p = {
            let p = self.dir.join(format!("program-{n}.exe"));
            fs::write(&p, format!("MZ version {n} only stands in")).unwrap();
            p
        };
        self.adopt(&p)
    }

    fn select(&self, id: &str) {
        let mut st = self.store.state().unwrap();
        st.selected = Some(id.to_string());
        self.store.save_state(&st).unwrap();
    }

    fn program(&self, id: &str) -> PathBuf {
        self.store.folder(id).join(cores::PROGRAM)
    }

    fn config(&self) -> PathBuf {
        self.dirs.core.join("config.json")
    }

    fn hash_the_key(&self) {
        let mut cfg: Value = serde_json::from_slice(&fs::read(self.config()).unwrap()).unwrap();
        cfg["management_key"] = Value::String(format!("$2a$10${}", "h".repeat(53)));
        fs::write(self.config(), serde_json::to_vec(&cfg).unwrap()).unwrap();
    }

    fn local_key(&self) -> String {
        fs::read_to_string(crate::managed::local_key_path(&self.config()))
            .unwrap()
            .trim()
            .to_string()
    }

    fn open(&self, sd: &Fake, start: bool) -> Connection {
        Connection::open_with_service(self.dirs.clone(), None, start, None, fake(sd))
    }
}

fn answers(c: &Connection) -> u16 {
    c.caller().call("GET", "/status", None).status
}

fn core_of(c: &mut Connection) -> CoreView {
    c.view().core.expect("a managed view has a core")
}

#[test]
fn a_current_service_core_is_managed_with_the_local_key_it_writes_at_each_start() {
    let p = place();
    p.hash_the_key();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    let first = p.local_key();
    assert_eq!(
        c.key.as_ref().map(ManagementKey::current),
        Some(first.clone())
    );
    assert_eq!(answers(&c), 200);

    let before = c.caller();
    {
        let mut s = sd.lock().unwrap();
        s.core = None;
        s.core = Some(FakeCore::start(&p.config()).unwrap());
    }
    let second = p.local_key();
    assert_ne!(second, first);
    assert_eq!(before.call("GET", "/status", None).status, 200);
    assert_eq!(c.key.as_ref().map(ManagementKey::current), Some(second));
    assert_eq!(answers(&c), 200);
    let view = c.view();
    assert!(view.signed_in && view.local_key, "{view:?}");
}

#[test]
fn a_service_core_that_keeps_a_clear_key_is_managed_without_the_local_key() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    assert_eq!(answers(&c), 200);
    let view = c.view();
    assert!(view.signed_in && !view.local_key, "{view:?}");
}

#[test]
fn a_service_core_that_wrote_no_local_key_is_not_managed() {
    let p = place();
    p.hash_the_key();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    drop(c);
    {
        let mut s = sd.lock().unwrap();
        s.core = None;
        fs::remove_file(crate::managed::local_key_path(&p.config())).unwrap();
        s.core = Some(FakeCore::start_writing(&p.config(), false).unwrap());
    }
    let mut later = p.open(&sd, false);
    let view = later.view();
    let err = view.error.unwrap_or_default();
    assert!(err.contains("core did not write its local key"), "{err}");
    assert!(!view.signed_in);
}

#[test]
fn turning_it_on_runs_the_selected_version_as_the_service_and_quitting_leaves_it_running() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    assert_eq!(sd.lock().unwrap().verbs(), ["status"]);
    assert!(!core_of(&mut c).background);
    assert!(c.quit_stops_core());

    c.set_background(true).unwrap();
    {
        let s = sd.lock().unwrap();
        assert_eq!(s.verbs(), ["status", "install", "status", "install"]);
        assert!(s.calls.iter().all(|(_, name)| *name == p.program(&a)));
        assert_eq!(s.unit, Some((p.program(&a), p.config())));
        assert_eq!(s.restarts, 0);
    }
    let core = core_of(&mut c);
    assert_eq!(
        (
            core.state,
            core.background,
            core.version.as_deref(),
            core.pid
        ),
        ("running", true, Some(a.as_str()), None)
    );
    assert!(c.view().signed_in);
    assert_eq!(answers(&c), 200);
    assert!(!c.quit_stops_core());

    let shared = Shared::new(c);
    shared.stop_when_idle_within(Duration::from_secs(5));
    {
        let s = sd.lock().unwrap();
        assert_eq!(s.verbs().len(), 4, "quitting ran {:?}", s.verbs());
        assert!(s.core.is_some(), "quitting stopped the service");
    }
    drop(shared);

    let mut later = p.open(&sd, false);
    assert_eq!(sd.lock().unwrap().verbs()[4..], ["status"]);
    let core = core_of(&mut later);
    assert_eq!((core.state, core.background), ("running", true));
    assert_eq!(answers(&later), 200);
    drop(later);

    sd.lock().unwrap().core = None;
    let mut stopped = p.open(&sd, false);
    assert_eq!(sd.lock().unwrap().verbs()[5..], ["status"]);
    let core = core_of(&mut stopped);
    assert_eq!(
        (core.state, core.background, core.stop_reason),
        ("stopped", true, Some("not_started"))
    );
    assert!(sd.lock().unwrap().core.is_none(), "a launch started it");
    drop(stopped);

    let mut started = p.open(&sd, true);
    assert_eq!(sd.lock().unwrap().verbs()[6..], ["status", "install"]);
    let core = core_of(&mut started);
    assert_eq!(core.state, "running", "{core:?}");
    assert_eq!(answers(&started), 200);
}

#[test]
fn a_version_switch_while_on_moves_the_service_and_keeps_the_program_it_runs() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();

    let b = p.version(2);
    c.apply(CoreChange::Rollback(b.clone())).unwrap();
    {
        let s = sd.lock().unwrap();
        assert_eq!(
            s.calls.last(),
            Some(&("install".to_string(), p.program(&b)))
        );
        assert_eq!(s.unit, Some((p.program(&b), p.config())));
        assert_eq!(s.restarts, 1);
    }
    let st = p.store.state().unwrap();
    assert_eq!(
        (st.selected.as_deref(), st.previous.as_deref()),
        (Some(b.as_str()), Some(a.as_str()))
    );
    assert_eq!(core_of(&mut c).version.as_deref(), Some(b.as_str()));

    let d = p.version(3);
    c.apply(CoreChange::Rollback(d.clone())).unwrap();
    assert!(
        !p.store.installed(&a),
        "the version two switches back was kept"
    );
    let unit = sd.lock().unwrap().unit.clone().unwrap().0;
    assert_eq!(unit, p.program(&d));
    assert!(
        unit.is_file(),
        "pruning removed the program the service runs"
    );

    let e = p.version(4);
    sd.lock().unwrap().refuse = Some("pluxy's service is failed: core stopped".into());
    let err = c.apply(CoreChange::Rollback(e.clone())).unwrap_err();
    assert!(
        err.starts_with(&format!(
            "core {e} did not start: pluxy's service is failed: core stopped"
        )),
        "{err}"
    );
    assert!(err.ends_with(&format!("; core {d} runs again")), "{err}");
    let s = sd.lock().unwrap();
    assert_eq!(
        s.calls.last(),
        Some(&("install".to_string(), p.program(&d)))
    );
    assert_eq!(s.unit.as_ref().map(|u| u.0.clone()), Some(p.program(&d)));
    drop(s);
    assert!(p.program(&d).is_file());
    let core = core_of(&mut c);
    assert_eq!(
        (core.state, core.background, core.version.as_deref()),
        ("running", true, Some(d.as_str()))
    );
}

#[test]
fn a_switch_the_app_did_not_see_end_keeps_what_the_service_saved_since() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    let before = fs::read(p.config()).unwrap();
    let b = p.version(2);
    c.apply(CoreChange::Rollback(b.clone())).unwrap();
    drop(c);
    let mut cut = p.store.state().unwrap();
    (cut.selected, cut.previous, cut.candidate) = (Some(a.clone()), None, Some(b.clone()));
    p.store.save_state(&cut).unwrap();
    fs::write(p.config(), &before).unwrap();
    cores::ConfigSnapshot::take(&p.store, &p.config()).unwrap();
    let mut cfg: Value = serde_json::from_slice(&before).unwrap();
    cfg["client_keys"] = serde_json::json!(["added-while-the-app-was-closed"]);
    let since = serde_json::to_vec(&cfg).unwrap();
    fs::write(p.config(), &since).unwrap();

    let mut c = p.open(&sd, true);
    assert_eq!(fs::read(p.config()).unwrap(), since);
    assert_eq!(core_of(&mut c).version.as_deref(), Some(b.as_str()));
    let st = p.store.state().unwrap();
    assert_eq!(
        (st.selected, st.previous, st.candidate),
        (Some(b), Some(a), None)
    );
}

#[test]
fn the_tray_stops_starts_and_restarts_the_service_itself() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    let before = sd.lock().unwrap().calls.len();

    c.stop_by_user().unwrap();
    {
        let s = sd.lock().unwrap();
        assert_eq!(s.verbs()[before..], ["stop"]);
        assert!(s.core.is_none() && s.unit.is_some());
    }
    let core = core_of(&mut c);
    assert_eq!(
        (core.state, core.background, core.stop_reason),
        ("stopped", true, Some("stopped_by_user"))
    );

    c.resume_core().unwrap();
    assert_eq!(
        sd.lock().unwrap().verbs()[before + 1..],
        ["status", "install"]
    );
    assert_eq!(core_of(&mut c).state, "running");
    assert_eq!(answers(&c), 200);

    c.restart_core().unwrap();
    let s = sd.lock().unwrap();
    assert_eq!(s.verbs()[before + 3..], ["restart", "status", "install"]);
    assert_eq!(s.restarts, 1);
    drop(s);
    assert_eq!(core_of(&mut c).state, "running");
}

#[test]
fn leaving_the_apps_own_pluxy_while_on_removes_the_service() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    c.change(Change {
        mode: Some(Mode::Local),
        url: Some("http://127.0.0.1:1234".into()),
        ..Change::default()
    })
    .unwrap();
    let s = sd.lock().unwrap();
    assert_eq!(s.calls.last(), Some(&("remove".to_string(), p.program(&a))));
    assert!(s.unit.is_none() && s.core.is_none());
    drop(s);
    assert_eq!(c.mode(), Some(Mode::Local));
    assert!(!c.background);
    assert_eq!(
        c.background_query().background_row(),
        background::View::Hidden
    );

    let q = place();
    let b = q.version(1);
    q.select(&b);
    let sd = Fake::default();
    let mut c = q.open(&sd, false);
    c.set_background(true).unwrap();
    sd.lock().unwrap().unit.as_mut().unwrap().1 = PathBuf::from("/elsewhere/config.json");
    let err = c
        .change(Change {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1234".into()),
            ..Change::default()
        })
        .unwrap_err();
    assert_eq!(
        err,
        "pluxy's service already runs the pluxy of /elsewhere/config.json"
    );
    assert_eq!(c.mode(), Some(Mode::Managed));
    assert_eq!(
        Settings::load(&q.dirs.settings()).unwrap().mode,
        Some(Mode::Managed)
    );
}

#[test]
fn signing_in_to_another_pluxy_while_on_removes_the_service() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    let target = c
        .prepare_key(Some(Change {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1234".into()),
            ..Change::default()
        }))
        .unwrap();
    c.commit_key(target, ManagementKey::given("another-key".into()), false)
        .unwrap();
    let s = sd.lock().unwrap();
    assert_eq!(s.calls.last(), Some(&("remove".to_string(), p.program(&a))));
    assert!(s.unit.is_none() && s.core.is_none());
    drop(s);
    assert_eq!(c.mode(), Some(Mode::Local));
    assert!(!c.background);
}

#[test]
fn showing_the_home_leaves_the_apps_own_pluxy_and_its_service_running() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    let device = c.view().target.unwrap();
    let home = "http://127.0.0.1:1234";
    let target = c
        .prepare_home_key(home, "4f6d2c1a9b8e7d6c5b4a39281706f5e4", "server")
        .unwrap();
    c.commit_key(target, ManagementKey::given("the-home-key".into()), false)
        .unwrap();
    let s = sd.lock().unwrap();
    assert_ne!(
        s.calls.last().map(|(verb, _)| verb.as_str()),
        Some("remove")
    );
    assert!(s.unit.is_some() && s.core.is_some());
    drop(s);
    assert!(c.background);
    assert_eq!(c.mode(), Some(Mode::Managed));
    let view = c.view();
    assert_eq!(view.target.as_deref(), Some(home));
    assert_eq!(view.home.as_deref(), Some("server"));
    assert!(view.core.is_none() && !view.local_key && !view.quit_stops);
    assert_eq!(c.follow_listen(home, "127.0.0.1:1"), Ok(false));

    c.show_device().unwrap();
    assert_eq!(c.follow_listen(home, "127.0.0.1:1"), Ok(false));
    assert_eq!(c.view().target, Some(device));
    assert_eq!(answers(&c), 200);
    let core = core_of(&mut c);
    assert!(core.state == "running" && core.background, "{core:?}");
}

#[test]
fn a_port_change_answered_while_the_app_checks_the_home_is_followed_once_the_check_ends() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    c.set_background(true).unwrap();
    let device = c.view().target.unwrap();
    let shared = Shared::new(c);
    let (started, checking) = std::sync::mpsc::channel();
    let moved = std::thread::scope(|s| {
        s.spawn(|| {
            shared
                .long(|_| {
                    started.send(()).unwrap();
                    std::thread::sleep(Duration::from_millis(300));
                })
                .unwrap();
        });
        checking.recv().unwrap();
        shared.follow_listen_when_idle(&device, "127.0.0.1:1")
    });
    assert_eq!(
        moved.and_then(|v| v.target).as_deref(),
        Some("http://127.0.0.1:1")
    );
}

#[test]
fn while_the_home_is_shown_quitting_still_says_it_stops_the_apps_own_pluxy() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    let target = c
        .prepare_home_key(
            "http://127.0.0.1:1234",
            "4f6d2c1a9b8e7d6c5b4a39281706f5e4",
            "server",
        )
        .unwrap();
    c.commit_key(target, ManagementKey::given("the-home-key".into()), false)
        .unwrap();
    let view = c.view();
    assert_eq!(view.home.as_deref(), Some("server"));
    assert!(view.quit_stops && c.quit_stops_core(), "{view:?}");
    c.set_background(true).unwrap();
    assert!(!c.view().quit_stops);
}

#[test]
fn a_service_that_cannot_start_is_taken_out_again_and_pluxy_says_why() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    let why = "127.0.0.1:8400 is in use by another program, so the service could not listen there";
    sd.lock().unwrap().refuse = Some(why.into());
    assert_eq!(c.set_background(true).unwrap_err(), why);
    let s = sd.lock().unwrap();
    assert_eq!(s.verbs()[1..], ["install", "remove", "status"]);
    assert!(s.unit.is_none());
    drop(s);
    assert!(!c.background);
    assert_eq!(c.background_query().background_row(), background::View::Off);
}

#[test]
fn the_row_reads_systemd_for_the_apps_config() {
    let p = place();
    let sd = Fake::default();
    let c = p.open(&sd, false);
    assert_eq!(
        c.background_query().background_row(),
        background::View::Unavailable {
            reason: background::NOTHING_INSTALLED.into()
        }
    );
    let a = p.version(1);
    p.select(&a);
    assert_eq!(c.background_query().background_row(), background::View::Off);
    sd.lock().unwrap().unit = Some((p.program(&a), p.config()));
    assert_eq!(
        c.background_query().background_row(),
        background::View::On {
            logs: background::LOGS.into()
        }
    );
    sd.lock().unwrap().logs = Some(r"C:\Users\a\AppData\Local\pluxy\logs\service.log".into());
    assert_eq!(
        c.background_query().background_row(),
        background::View::On {
            logs: r"C:\Users\a\AppData\Local\pluxy\logs\service.log".into()
        }
    );
    sd.lock().unwrap().logs = None;
    sd.lock().unwrap().unit = Some((p.program(&a), "/home/someone/.pluxy/config.json".into()));
    assert_eq!(
        c.background_query().background_row(),
        background::View::Taken {
            config: Some("/home/someone/.pluxy/config.json".into()),
            asked: false
        }
    );

    let no_systemd: Runner = Arc::new(|_: &File, _: &Path, _: &[&OsStr], _: Duration| {
        Ok(failed(
            1,
            "there is no systemd user manager for someone to run pluxy's service",
        ))
    });
    let c = Connection::open_with_service(p.dirs.clone(), None, false, None, no_systemd);
    assert_eq!(
        c.background_query().background_row(),
        background::View::Unavailable {
            reason: "there is no systemd user manager for someone to run pluxy's service".into()
        }
    );
}

#[test]
fn another_pluxys_service_is_taken_out_from_the_app_and_the_row_goes_off() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    let elsewhere = p.dir.join("other.json");
    sd.lock().unwrap().unit = Some((p.program(&a), elsewhere.clone()));
    assert!(matches!(
        c.background_query().background_row(),
        background::View::Taken { .. }
    ));
    c.remove_taken_background(&elsewhere).unwrap();
    assert!(sd.lock().unwrap().unit.is_none());
    assert_eq!(c.background_query().background_row(), background::View::Off);
    c.remove_taken_background(&elsewhere).unwrap();
    sd.lock().unwrap().unit = Some((p.program(&a), p.config()));
    c.remove_taken_background(&elsewhere).unwrap();
    assert!(
        sd.lock().unwrap().unit.is_some(),
        "the app's own service is not taken out by this"
    );
}

#[test]
fn a_replacement_service_survives_a_stale_removal() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, false);
    let approved = p.dir.join("first.json");
    let replacement = p.dir.join("replacement.json");
    sd.lock().unwrap().unit = Some((p.program(&a), approved.clone()));
    assert_eq!(
        c.background_query().background_row(),
        background::View::Taken {
            config: Some(approved.display().to_string()),
            asked: false
        }
    );
    sd.lock().unwrap().unit = Some((p.program(&a), replacement.clone()));
    let result = c.remove_taken_background(&approved);
    let s = sd.lock().unwrap();
    assert_eq!(
        s.unit,
        Some((p.program(&a), replacement)),
        "{:?}",
        s.verbs()
    );
    assert!(result.unwrap_err().contains("service changed"));
    assert!(!s.verbs().contains(&"remove"));
}

#[test]
fn a_missing_config_never_turns_into_an_unqualified_removal() {
    let p = place();
    let a = p.version(1);
    p.select(&a);
    let mut c = p.open(&Fake::default(), false);
    c.service = Arc::new(|_: &File, _: &Path, args: &[&OsStr], _: Duration| {
        assert_eq!(args[1], "status");
        Ok(Ran {
            code: Some(3),
            stdout: br#"{"installed":true,"state":"inactive"}"#.to_vec(),
            stderr: vec![],
        })
    });
    assert!(c
        .remove_taken_background(&p.dir.join("other.json"))
        .is_err());
    assert!(c.remove_taken_background(Path::new("")).is_err());
}

#[test]
fn turning_it_on_lets_go_of_the_apps_socket_and_turning_it_off_runs_pluxy_in_the_app_again() {
    let p = place();
    let a = p.adopt(&crate::managed::real_core());
    p.select(&a);
    let sd = Fake::default();
    let mut c = p.open(&sd, true);
    let child = c.core_pid().expect("the app runs its pluxy");
    assert_eq!(sd.lock().unwrap().verbs(), ["status"]);

    c.set_background(true).unwrap();
    assert_eq!(c.core_pid(), None);
    #[cfg(target_os = "linux")]
    assert!(
        !std::path::Path::new(&format!("/proc/{child}")).exists(),
        "the app's pluxy still runs"
    );
    let _ = child;
    let core = core_of(&mut c);
    assert_eq!((core.state, core.background), ("running", true));
    assert_eq!(answers(&c), 200);

    c.set_background(false).unwrap();
    assert_eq!(sd.lock().unwrap().verbs()[4..], ["remove", "status"]);
    assert!(sd.lock().unwrap().unit.is_none());
    assert!(c.core_pid().is_some(), "{:?}", c.view().error);
    let core = core_of(&mut c);
    assert_eq!((core.state, core.background), ("running", false));
    assert_eq!(answers(&c), 200);
    assert!(c.quit_stops_core());
    c.stop_core();
}

#[test]
fn the_setups_background_choice_waits_while_another_pluxy_holds_the_slot_and_runs_once_it_is_removed(
) {
    let p = place();
    let a = p.adopt(&crate::managed::real_core());
    p.select(&a);
    let sd = Fake::default();
    let elsewhere = p.dir.join("other.json");
    sd.lock().unwrap().unit = Some((p.program(&a), elsewhere.clone()));
    let choices = p.dirs.config.join("install-choices.json");
    fs::write(&choices, br#"{"keep_running":true}"#).unwrap();
    let mut c = p.open(&sd, true);
    assert!(c.core_pid().is_some(), "the app runs its pluxy");

    let waiting = InstallChoicesApplied::Waiting {
        config: Some(elsewhere.display().to_string()),
        tell: true,
    };
    assert_eq!(c.apply_install_choices().unwrap(), waiting);
    let notices = c.take_notices();
    assert_eq!(notices.len(), 1, "the setup should explain why it waits");
    assert!(notices[0].contains(&elsewhere.display().to_string()));
    assert!(notices[0].contains("Remove it"));
    assert!(
        !sd.lock().unwrap().verbs().contains(&"install"),
        "{:?}",
        sd.lock().unwrap().verbs()
    );
    assert!(
        c.core_pid().is_some(),
        "the app's pluxy was stopped for nothing"
    );
    assert!(choices.exists(), "the setup's choice was dropped");
    assert_eq!(
        c.apply_install_choices().unwrap(),
        InstallChoicesApplied::Waiting {
            config: Some(elsewhere.display().to_string()),
            tell: false,
        },
        "the choice is told once"
    );
    assert!(c.take_notices().is_empty());
    assert_eq!(
        c.background_query().background_row(),
        background::View::Taken {
            config: Some(elsewhere.display().to_string()),
            asked: true
        }
    );

    c.remove_taken_background(&elsewhere).unwrap();
    assert_eq!(sd.lock().unwrap().unit, Some((p.program(&a), p.config())));
    assert!(!choices.exists());
    assert!(core_of(&mut c).background);
    assert!(matches!(
        c.background_query().background_row(),
        background::View::On { .. }
    ));
    c.set_background(false).unwrap();
    c.stop_core();
}

fn pluxy_of_its_own(p: &Place, folder: &str) -> PathBuf {
    let config = p.dir.join(folder).join("config.json");
    fs::create_dir_all(config.parent().unwrap()).unwrap();
    let cfg = serde_json::json!({
        "listen": format!("127.0.0.1:{}", unpooled_port()),
        "management_key": format!("$2a$10${}", "h".repeat(53)),
    });
    fs::write(&config, cfg.to_string()).unwrap();
    config
}

fn local_mode_at(p: &Place, config: &Path) {
    let addr = crate::managed::listen_addr(config).unwrap();
    Settings {
        mode: Some(Mode::Local),
        url: Some(format!("http://{addr}")),
        ..Settings::default()
    }
    .save(&p.dirs.settings())
    .unwrap();
}

fn opened_with_home(p: &Place, sd: &Fake, home: PathBuf) -> Connection {
    let mut c = p.open(sd, false);
    c.home_config = Some(home);
    c.connect();
    c
}

fn local_key_beside(config: &Path) -> String {
    fs::read_to_string(crate::managed::local_key_path(config))
        .unwrap()
        .trim()
        .to_string()
}

fn never_asked(_: String, _: bool) -> Result<Option<(String, bool)>, String> {
    panic!("the app asked for a key")
}

#[test]
fn local_mode_signs_in_with_the_local_key_of_the_pluxy_in_pluxys_home() {
    let p = place();
    let home = pluxy_of_its_own(&p, "home");
    let sd = Fake::default();
    let core = FakeCore::start(&home).unwrap();
    let first = local_key_beside(&home);
    local_mode_at(&p, &home);

    let c = opened_with_home(&p, &sd, home.clone());
    assert!(c.signed_in() && c.holds_local_key(), "{:?}", c.error);
    assert_eq!(answers(&c), 200);
    let saved = Settings::load(&p.dirs.settings()).unwrap();
    assert!(saved.key.is_none() && !saved.keyring, "{saved:?}");

    drop(core);
    let _core = FakeCore::start(&home).unwrap();
    assert_ne!(local_key_beside(&home), first);
    assert_eq!(
        answers(&c),
        200,
        "the key core wrote at its restart was not read"
    );
}

#[test]
fn local_mode_asks_for_a_key_when_the_pluxy_answering_is_not_the_one_of_the_config_found() {
    let p = place();
    let home = pluxy_of_its_own(&p, "home");
    let other = pluxy_of_its_own(&p, "other");
    fs::copy(&home, &other).unwrap();
    let sd = Fake::default();
    let _core = FakeCore::start(&other).unwrap();
    let stale = crate::managed::local_key_path(&home);
    fs::create_dir_all(stale.parent().unwrap()).unwrap();
    fs::write(&stale, "from-a-pluxy-that-stopped\n").unwrap();
    local_mode_at(&p, &home);

    let conn = Shared::new(opened_with_home(&p, &sd, home.clone()));
    assert!(!conn.grab().signed_in());
    let asked = std::cell::Cell::new(0);
    let typed = local_key_beside(&other);
    let (entry, view) = enter_key(&conn, &Held::default(), None, KeyTarget::route, |_, _| {
        asked.set(asked.get() + 1);
        Ok(Some((typed.clone(), false)))
    });
    assert_eq!(entry, Entry::SignedIn);
    assert_eq!(asked.get(), 1, "the key was not asked for");
    assert!(view.signed_in && !view.local_key, "{view:?}");
}

#[test]
fn local_mode_signs_in_with_the_local_key_of_the_config_the_background_service_runs() {
    let p = place();
    let v = p.version(1);
    p.select(&v);
    let config = pluxy_of_its_own(&p, "service");
    let sd = Fake::default();
    {
        let mut s = sd.lock().unwrap();
        s.unit = Some((p.program(&v), config.clone()));
        s.core = Some(FakeCore::start(&config).unwrap());
    }
    local_mode_at(&p, &config);

    let c = opened_with_home(&p, &sd, p.dir.join("no-home").join("config.json"));
    assert!(c.signed_in() && c.holds_local_key(), "{:?}", c.error);
    assert_eq!(answers(&c), 200);
    assert!(sd.lock().unwrap().verbs().contains(&"status"));

    let conn = Shared::new(c);
    conn.grab().sign_out().unwrap();
    assert!(!conn.grab().signed_in());
    let (entry, view) = enter_key(&conn, &Held::default(), None, KeyTarget::route, never_asked);
    assert_eq!(entry, Entry::SignedIn);
    assert!(view.signed_in && view.local_key, "{view:?}");

    sd.lock().unwrap().run(
        &p.program(&v),
        &[
            OsStr::new("service"),
            OsStr::new("restart"),
            OsStr::new("--config"),
            config.as_os_str(),
            OsStr::new("--json"),
        ],
    );
    assert_eq!(
        answers(&conn.grab()),
        200,
        "the key core wrote at its restart was not read"
    );
}

#[test]
fn local_mode_signs_in_to_a_real_pluxy_in_pluxys_home_and_follows_its_restart() {
    let p = place();
    let program = crate::managed::real_core();
    let home = p.dir.join("home");
    fs::create_dir_all(&home).unwrap();
    let config = crate::managed::first_config_on_a_free_port(&home);
    let start =
        || ManagedCore::start(File::open(&program).unwrap(), &program, &home, None).unwrap();
    let mut core = start();
    Settings {
        mode: Some(Mode::Local),
        url: Some(core.base().to_string()),
        ..Settings::default()
    }
    .save(&p.dirs.settings())
    .unwrap();
    let sd = Fake::default();

    let conn = Shared::new(opened_with_home(&p, &sd, config.clone()));
    assert!(
        conn.grab().holds_local_key(),
        "{:?}",
        conn.grab().view().error
    );
    assert_eq!(answers(&conn.grab()), 200);
    let first = local_key_beside(&config);

    core.stop();
    drop(core);
    let mut core = start();
    assert_ne!(local_key_beside(&config), first);
    assert_eq!(
        answers(&conn.grab()),
        200,
        "the key core wrote at its restart was not read"
    );

    conn.grab().sign_out().unwrap();
    let (entry, view) = enter_key(&conn, &Held::default(), None, KeyTarget::route, never_asked);
    assert_eq!(entry, Entry::SignedIn);
    assert!(view.signed_in && view.local_key, "{view:?}");
    core.stop();
}
