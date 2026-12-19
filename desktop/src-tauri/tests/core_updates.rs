#![cfg(target_os = "linux")]

#[path = "support/releases.rs"]
mod releases;

use pluxy_app::conn::{Change, Connection, CoreChange, Dirs, Mode};
use pluxy_app::cores::{ConfigSnapshot, Store};
use releases::*;
use serde_json::Value;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::OnceLock;

fn prepare_install(
    conn: &Connection,
    keys: &impl pluxy_app::artifact::PublisherKeys,
    version: &str,
) -> Result<pluxy_app::cores::Staged, String> {
    conn.install_target()?.stage(keys, version)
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
        "pluxy-app-cores-{name}-{}",
        pluxy_app::managed::random_key()
    ));
    std::fs::create_dir_all(&d).unwrap();
    Temp(d)
}

fn built() -> &'static Path {
    static DIR: OnceLock<PathBuf> = OnceLock::new();
    DIR.get_or_init(|| {
        let d = Path::new(env!("CARGO_TARGET_TMPDIR"))
            .join(format!("core-updates-{}", pluxy_app::managed::random_key()));
        build_core(&d.join("1.0.0"), "1.0.0");
        build_core(&d.join("2.0.0"), "2.0.0");
        bad_core(&d.join("3.0.0"));
        script_core(
            &d.join("3.1.0"),
            "chmod 500 .\necho 'pluxy: candidate locked its config folder' >&2\nexit 3",
        );
        script_core(
            &d.join("3.2.0"),
            "chmod 500 ../cores\necho 'pluxy: candidate locked the store' >&2\nexit 3",
        );
        script_core(
            &d.join("1.0.0-locking"),
            &format!(
                "[ -e ../lock-now ] && chmod 500 ../cores\nexec '{}' \"$@\"",
                d.join("1.0.0/pluxy").display()
            ),
        );
        d
    })
}

struct Fixture {
    index: PathBuf,
    keys: Keys,
    conn: Connection,
    root: Temp,
}

fn dirs(root: &Path) -> Dirs {
    let d = Dirs {
        config: root.join("config"),
        core: root.join("core"),
        cores: root.join("cores"),
    };
    releases::first_config_on_a_free_port(&d.core);
    d
}

fn fixture(name: &str) -> Fixture {
    let root = temp(name);
    let src = root.join("source");
    std::fs::create_dir_all(&src).unwrap();
    let index = src.join("index.json");
    let keys = Keys::new(&index);
    let b = built();
    let releases = vec![
        release(&src, &keys, "1.0.0", &pack(&b.join("1.0.0")), true),
        release(&src, &keys, "2.0.0", &pack(&b.join("2.0.0")), true),
        release(&src, &keys, "3.0.0", &pack(&b.join("3.0.0")), true),
        release(&src, &keys, "2.1.0", &pack(&b.join("2.0.0")), false),
        release(&src, &keys, "2.5.0", &pack(&b.join("2.0.0")), true),
        release(&src, &keys, "3.1.0", &pack(&b.join("3.1.0")), true),
        release(&src, &keys, "3.2.0", &pack(&b.join("3.2.0")), true),
        release(
            &src,
            &keys,
            "custom-0123456789ab",
            &pack(&b.join("1.0.0")),
            true,
        ),
        release(&src, &keys, "1.0.0.json", &pack(&b.join("1.0.0")), true),
    ];
    write_index(&index, &releases);
    let mut conn = releases::open_conn(dirs(&root), None);
    conn.change(Change {
        mode: Some(Mode::Managed),
        core_source: Some(index.display().to_string()),
        ..Change::default()
    })
    .unwrap();
    Fixture {
        index,
        keys,
        conn,
        root,
    }
}

impl Fixture {
    fn install(&mut self, version: &str) -> Result<(), String> {
        let staged = prepare_install(&self.conn, &self.keys, version)?;
        self.conn.apply(CoreChange::Install(staged))
    }
    fn reported(&self) -> (u16, Option<String>) {
        let r = self.conn.caller().call("GET", "/status", None);
        let v = r
            .body
            .as_ref()
            .and_then(|b| b["version"].as_str())
            .map(String::from);
        (r.status, v)
    }
    fn config(&self) -> Vec<u8> {
        std::fs::read(self.root.join("core/config.json")).unwrap()
    }
    fn installed(&self) -> Vec<String> {
        self.conn
            .versions()
            .installed
            .into_iter()
            .map(|v| v.id)
            .collect()
    }
}

fn alive(pid: u32) -> bool {
    std::fs::read_to_string(format!("/proc/{pid}/stat"))
        .map(|s| !s.rsplit(") ").next().unwrap_or("").starts_with('Z'))
        .unwrap_or(false)
}

fn exe(pid: u32) -> PathBuf {
    std::fs::read_link(format!("/proc/{pid}/exe")).unwrap_or_default()
}

fn running(path: &Path) -> usize {
    let want = std::fs::canonicalize(path).unwrap();
    std::fs::read_dir("/proc")
        .unwrap()
        .flatten()
        .filter(|e| std::fs::read_link(e.path().join("exe")).ok().as_ref() == Some(&want))
        .count()
}

#[test]
fn a_missing_core_is_installed_before_connecting_then_updated() {
    let mut f = fixture("install");
    let v = f.conn.view();
    let core = v.core.clone().unwrap();
    assert_eq!(core.state, "missing", "{v:?}");
    assert!(
        v.target.is_none() && !v.signed_in,
        "connected with no core: {v:?}"
    );

    let staged = prepare_install(&f.conn, &f.keys, "1.0.0").unwrap();
    let _ = (f.conn.view(), f.conn.versions());
    assert!(
        staged.path().exists(),
        "reading the versions removed the checked copy"
    );
    f.conn.apply(CoreChange::Install(staged)).unwrap();
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    let v = f.conn.view();
    assert_eq!(v.core.as_ref().unwrap().version.as_deref(), Some("1.0.0"));
    let pid1 = f.conn.core_pid().unwrap();
    assert_eq!(exe(pid1), f.root.join("cores/versions/1.0.0/pluxy"));
    let config = f.config();

    f.install("2.0.0").unwrap();
    assert_eq!(f.reported(), (200, Some("2.0.0".into())));
    assert!(!alive(pid1), "core 1.0.0 still runs");
    assert_eq!(f.config(), config, "the update changed the config");
    assert_eq!(f.installed(), ["1.0.0", "2.0.0"]);

    f.conn.stop_core();
    let c = releases::open_conn(dirs(&f.root), None);
    let r = c.caller().call("GET", "/status", None);
    assert_eq!(r.body.unwrap()["version"], "2.0.0");
}

struct Sentinel {
    child: Child,
    dir: Temp,
}

impl Drop for Sentinel {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

fn sentinel() -> Sentinel {
    let dir = temp("sentinel");
    std::fs::copy(built().join("1.0.0/pluxy"), dir.join("pluxy")).unwrap();
    std::fs::write(
        dir.join("config.json"),
        serde_json::json!({"listen": "127.0.0.1:0", "client_keys": ["c"], "management_key": "sentinel-key",
            "credentials_dir": dir.join("credentials"), "packages": {"dir": dir.join("packages")}})
        .to_string(),
    )
    .unwrap();
    let child = Command::new(dir.join("pluxy"))
        .arg("-config")
        .arg(dir.join("config.json"))
        .current_dir(&*dir)
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .unwrap();
    let deadline = std::time::Instant::now() + std::time::Duration::from_secs(10);
    while stored_key(&dir.join("config.json")) == "sentinel-key" {
        assert!(
            std::time::Instant::now() < deadline,
            "the sentinel core did not hash its key"
        );
        std::thread::sleep(std::time::Duration::from_millis(20));
    }
    Sentinel { child, dir }
}

#[test]
fn a_bad_start_restores_the_config_and_runs_the_last_good_core() {
    let s = sentinel();
    let before = std::fs::read(s.dir.join("config.json")).unwrap();
    let mut f = fixture("bad-start");
    f.install("1.0.0").unwrap();
    let config = f.config();
    let pid1 = f.conn.core_pid().unwrap();

    let err = f.install("3.0.0").unwrap_err();
    assert!(err.contains("bad candidate broke its config"), "{err}");
    assert!(
        err.contains("put back") && err.contains("core 1.0.0 runs again"),
        "{err}"
    );
    assert_eq!(f.config(), config, "the config was not restored");
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    assert!(
        !alive(pid1),
        "the old core was never stopped for the candidate"
    );
    let v = f.conn.versions();
    assert_eq!(v.failed.unwrap().version, "3.0.0");
    assert_eq!(v.selected.as_deref(), Some("1.0.0"));
    assert_eq!(f.installed(), ["1.0.0"], "the failed candidate was kept");

    let err = f.install("2.5.0").unwrap_err();
    assert!(err.contains("reports version 2.0.0, not 2.5.0"), "{err}");
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    assert_eq!(f.config(), config);

    f.conn.stop_core();
    assert!(alive(s.child.id()), "the sentinel core was stopped");
    assert_eq!(std::fs::read(s.dir.join("config.json")).unwrap(), before);
}

#[test]
fn a_crash_while_a_candidate_starts_is_undone_at_the_next_start() {
    let mut f = fixture("crash");
    f.install("1.0.0").unwrap();
    let config = f.config();
    f.conn.stop_core();
    let store = Store::open(&f.root.join("cores")).unwrap();
    ConfigSnapshot::take(&store, &f.root.join("core/config.json")).unwrap();
    let mut st = store.state().unwrap();
    st.candidate = Some("2.0.0".into());
    store.save_state(&st).unwrap();
    std::fs::write(f.root.join("core/config.json"), b"broken").unwrap();

    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(
        std::fs::read(f.root.join("core/config.json")).unwrap(),
        config
    );
    let r = c.caller().call("GET", "/status", None);
    assert_eq!(r.body.unwrap()["version"], "1.0.0");
    let v = c.versions();
    assert_eq!(v.failed.unwrap().version, "2.0.0");
    assert!(store.state().unwrap().candidate.is_none());
}

fn crash_while_repairing(f: &Fixture, version: &str) -> Store {
    let store = Store::open(&f.root.join("cores")).unwrap();
    ConfigSnapshot::take(&store, &f.root.join("core/config.json")).unwrap();
    let mut st = store.state().unwrap();
    assert_eq!(st.selected.as_deref(), Some(version));
    st.candidate = Some(version.into());
    store.save_state(&st).unwrap();
    std::fs::write(f.root.join("core/config.json"), b"broken").unwrap();
    store
}

#[test]
fn a_crash_while_the_selected_version_is_repaired_runs_the_one_before() {
    let mut f = fixture("crash-repair");
    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    let config = f.config();
    f.conn.stop_core();
    let store = crash_while_repairing(&f, "2.0.0");
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(f.config(), config, "the config was not put back");
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0"
    );
    let st = store.state().unwrap();
    assert_eq!(st.selected.as_deref(), Some("1.0.0"));
    assert_eq!(st.previous.as_deref(), Some("2.0.0"));
    assert_eq!(st.failed.unwrap().version, "2.0.0");
    assert!(st.candidate.is_none());
    drop(c);
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0",
        "the version before did not stay selected"
    );
    drop(c);

    let mut f = fixture("crash-repair-only");
    f.install("1.0.0").unwrap();
    f.conn.stop_core();
    crash_while_repairing(&f, "1.0.0");
    let mut c = releases::open_conn(dirs(&f.root), None);
    assert!(c.core_pid().is_none(), "the unfinished repair ran again");
    let err = c.view().error.unwrap_or_default();
    assert!(
        err.contains("the app stopped while core 1.0.0 was starting"),
        "{err}"
    );
}

fn use_source(f: &mut Fixture, name: &str, releases: &[(&str, PathBuf)]) -> Keys {
    let src = f.root.join(name);
    std::fs::create_dir_all(&src).unwrap();
    let index = src.join("index.json");
    let keys = Keys::new(&index);
    let r: Vec<_> = releases
        .iter()
        .map(|(v, dir)| release(&src, &keys, v, &pack(dir), true))
        .collect();
    write_index(&index, &r);
    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_source: Some(index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    keys
}

#[test]
fn a_fallback_selects_only_an_installed_version_that_ran() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("fallback-ran");
    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    f.conn.stop_core();
    let program = f.root.join("cores/versions/1.0.0/pluxy");
    std::fs::set_permissions(&program, std::fs::Permissions::from_mode(0o700)).unwrap();
    let mut bytes = std::fs::read(&program).unwrap();
    bytes.push(0);
    std::fs::write(&program, bytes).unwrap();
    std::fs::set_permissions(&program, std::fs::Permissions::from_mode(0o500)).unwrap();
    let store = crash_while_repairing(&f, "2.0.0");
    let mut c = releases::open_conn(dirs(&f.root), None);
    assert!(c.core_pid().is_none());
    let st = store.state().unwrap();
    assert_eq!(
        st.selected.as_deref(),
        Some("2.0.0"),
        "the selection moved to a version that did not run"
    );
    assert_eq!(st.previous.as_deref(), Some("1.0.0"));
    assert_eq!(st.failed.unwrap().version, "2.0.0");
    assert!(st.candidate.is_none());
    let err = c.view().error.unwrap_or_default();
    assert!(err.contains("core 1.0.0 did not start either"), "{err}");
    drop(c);

    let mut f = fixture("fallback-removed");
    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    f.conn.stop_core();
    let store = crash_while_repairing(&f, "2.0.0");
    store.remove("1.0.0");
    let c = releases::open_conn(dirs(&f.root), None);
    assert!(c.core_pid().is_none());
    assert_eq!(store.state().unwrap().selected.as_deref(), Some("2.0.0"));
    drop(c);

    let mut f = fixture("fallback-fresh");
    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    let keys = use_source(&mut f, "bad-source", &[("2.0.0", built().join("3.0.0"))]);
    f.conn.stop_core();
    std::fs::remove_dir_all(f.root.join("cores/versions/2.0.0")).unwrap();
    let staged = prepare_install(&f.conn, &keys, "2.0.0").unwrap();
    let err = f.conn.apply(CoreChange::Install(staged)).unwrap_err();
    assert!(err.contains("core 1.0.0 runs again"), "{err}");
    let st = Store::open(&f.root.join("cores")).unwrap().state().unwrap();
    assert_eq!(st.selected.as_deref(), Some("1.0.0"));
    assert_eq!(
        st.previous, None,
        "a removed version is kept as the one before"
    );
}

#[test]
fn refusals_change_nothing_and_the_same_routes_work() {
    let mut f = fixture("refuse");
    let home = temp("home");
    let none = pluxy_app::trust::TrustStore::load(&home).unwrap();
    let err = prepare_install(&f.conn, &none, "1.0.0").err().unwrap();
    assert!(err.contains("trust not configured"), "{err}");
    let err = prepare_install(&f.conn, &f.keys, "2.1.0").err().unwrap();
    assert!(err.contains("signature"), "{err}");
    let other = Keys::new(&f.index);
    let err = prepare_install(&f.conn, &other, "1.0.0").err().unwrap();
    assert!(err.contains("unknown publisher key"), "{err}");
    let moved = f.root.join("source/moved.json");
    std::fs::copy(&f.index, &moved).unwrap();
    let other_root = temp("moved");
    let mut c2 = releases::open_conn(dirs(&other_root), None);
    c2.change(Change {
        mode: Some(Mode::Managed),
        core_source: Some(moved.display().to_string()),
        ..Change::default()
    })
    .unwrap();
    let err = prepare_install(&c2, &f.keys, "1.0.0").err().unwrap();
    assert!(err.contains("changed source"), "{err}");
    assert!(prepare_install(&f.conn, &f.keys, "9.9.9")
        .err()
        .unwrap()
        .contains("offers no core"));
    assert!(f.installed().is_empty());
    assert!(f.conn.view().target.is_none());

    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    let err = f.conn.prepare_rollback("9.9.9").unwrap_err();
    assert!(err.contains("not installed"), "{err}");
    let err = f.conn.prepare_rollback("../x").unwrap_err();
    assert!(err.contains("not installed"), "{err}");
    assert!(f
        .conn
        .prepare_rollback("2.0.0")
        .unwrap_err()
        .contains("already runs"));
    f.conn.prepare_rollback("1.0.0").unwrap();
    f.conn.apply(CoreChange::Rollback("1.0.0".into())).unwrap();
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    assert_eq!(f.conn.versions().previous.as_deref(), Some("2.0.0"));
}

#[test]
fn a_changed_installed_core_does_not_start() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("tamper");
    f.install("1.0.0").unwrap();
    f.conn.stop_core();
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(c.caller().call("GET", "/status", None).status, 200);
    drop(c);
    let p = f.root.join("cores/versions/1.0.0/pluxy");
    std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o700)).unwrap();
    let mut bytes = std::fs::read(&p).unwrap();
    bytes.push(0);
    std::fs::write(&p, bytes).unwrap();
    std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o500)).unwrap();
    let mut c = releases::open_conn(dirs(&f.root), None);
    let v = c.view();
    assert!(
        v.error
            .as_deref()
            .unwrap_or("")
            .contains("changed since it was installed"),
        "{v:?}"
    );
    assert!(c.core_pid().is_none());
    let staged = prepare_install(&c, &f.keys, "1.0.0").unwrap();
    c.apply(CoreChange::Install(staged)).unwrap();
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0"
    );
}

fn hostile(name: &[u8], kind: u8, data: &[u8]) -> Vec<u8> {
    let gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    let mut b = tar::Builder::new(gz);
    let prog = std::fs::read(built().join("1.0.0/pluxy")).unwrap();
    let mut h = tar::Header::new_ustar();
    h.set_path("pluxy").unwrap();
    h.set_size(prog.len() as u64);
    h.set_mode(0o755);
    h.set_cksum();
    b.append(&h, &prog[..]).unwrap();
    let mut h = tar::Header::new_ustar();
    h.as_old_mut().name[..name.len()].copy_from_slice(name);
    h.set_entry_type(tar::EntryType::new(kind));
    h.set_size(data.len() as u64);
    h.set_mode(0o644);
    if kind == b'2' {
        h.set_link_name("/etc/passwd").unwrap();
    }
    h.set_cksum();
    b.append(&h, data).unwrap();
    b.into_inner().unwrap().finish().unwrap()
}

#[test]
fn archives_with_links_or_escaping_names_are_refused() {
    let root = temp("hostile");
    let index = root.join("index.json");
    let keys = Keys::new(&index);
    let cases: [(&str, &[u8], u8); 4] = [
        ("1.0.1", b"../escape", b'0'),
        ("1.0.2", b"/abs", b'0'),
        ("1.0.3", b"link", b'2'),
        ("1.0.4", b"fifo", b'6'),
    ];
    let mut rel: Vec<Value> = cases
        .iter()
        .map(|(v, name, kind)| release(&root, &keys, v, &hostile(name, *kind, b"x"), true))
        .collect();
    rel.push(release(
        &root,
        &keys,
        "1.0.0",
        &hostile(b"bundled/x", b'0', b"x"),
        true,
    ));
    write_index(&index, &rel);
    let store = Store::open(&root.join("cores")).unwrap();
    let source = index.display().to_string();
    for (v, name, _) in cases {
        let staged = store.stage(&keys, &source, v).unwrap();
        let err = store.install(staged).unwrap_err();
        assert!(
            err.contains("not a plain relative path") || err.contains("another kind of entry"),
            "{}: {err}",
            String::from_utf8_lossy(name)
        );
    }
    assert!(!root.join("escape").exists());
    assert!(store.list().is_empty());
    let staged = store.stage(&keys, &source, "1.0.0").unwrap();
    assert_eq!(store.install(staged).unwrap(), "1.0.0");
    store.program("1.0.0").unwrap();
    assert!(std::fs::read_dir(root.join("cores/staging"))
        .unwrap()
        .next()
        .is_none());
}

#[test]
fn a_custom_program_runs_only_once_adopted() {
    let mut f = fixture("adopt");
    let custom = f.root.join("custom/pluxy");
    std::fs::create_dir_all(custom.parent().unwrap()).unwrap();
    std::fs::copy(built().join("2.0.0/pluxy"), &custom).unwrap();
    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(custom.display().to_string()),
            core_source: Some(f.index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    let v = f.conn.view();
    let core = v.core.unwrap();
    assert_eq!(core.adopt.as_deref(), Some(custom.to_str().unwrap()));
    assert_eq!(core.state, "missing");
    assert_eq!(
        running(&custom),
        0,
        "the custom program runs without adoption"
    );

    let (path, sha, size) = f.conn.prepare_adopt().unwrap();
    std::fs::copy(built().join("1.0.0/pluxy"), &custom).unwrap();
    let err = f
        .conn
        .apply(CoreChange::Adopt {
            path,
            sha256: sha,
            size,
        })
        .unwrap_err();
    assert!(err.contains("changed after you confirmed"), "{err}");
    assert!(f.installed().is_empty());

    let (path, sha, size) = f.conn.prepare_adopt().unwrap();
    f.conn
        .apply(CoreChange::Adopt {
            path,
            sha256: sha.clone(),
            size,
        })
        .unwrap();
    let id = format!("custom-{sha}");
    let v = f.conn.view();
    assert_eq!(
        v.core.as_ref().unwrap().version.as_deref(),
        Some(id.as_str())
    );
    assert!(v.core.unwrap().adopt.is_none());
    let pid = f.conn.core_pid().unwrap();
    assert_eq!(exe(pid), f.root.join(format!("cores/versions/{id}/pluxy")));
    assert_eq!(running(&custom), 0);
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));

    use std::os::unix::fs::PermissionsExt;
    f.conn.stop_core();
    let copy = f.root.join(format!("cores/versions/{id}/pluxy"));
    std::fs::set_permissions(&copy, std::fs::Permissions::from_mode(0o700)).unwrap();
    let mut bytes = std::fs::read(&copy).unwrap();
    bytes.push(0);
    std::fs::write(&copy, bytes).unwrap();
    std::fs::set_permissions(&copy, std::fs::Permissions::from_mode(0o500)).unwrap();
    let mut c = releases::open_conn(dirs(&f.root), None);
    let err = c.view().error.unwrap_or_default();
    assert!(err.contains("adopt it again"), "{err}");
    assert!(c.core_pid().is_none());
    let err = c
        .change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(custom.display().to_string()),
            core_source: Some(f.index.display().to_string()),
            ..Change::default()
        })
        .unwrap_err();
    assert!(err.contains("adopt it again"), "{err}");
    let (path, sha, size) = c.prepare_adopt().unwrap();
    c.apply(CoreChange::Adopt {
        path,
        sha256: sha,
        size,
    })
    .unwrap();
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0"
    );
}

#[test]
fn adopting_the_selected_program_again_falls_back_only_when_it_was_copied_in() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("adopt-again");
    f.install("2.0.0").unwrap();
    let custom = f.root.join("custom/pluxy");
    std::fs::create_dir_all(custom.parent().unwrap()).unwrap();
    std::fs::copy(built().join("1.0.0/pluxy"), &custom).unwrap();
    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(custom.display().to_string()),
            core_source: Some(f.index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    let adopt = |c: &mut Connection| {
        let (path, sha256, size) = c.prepare_adopt().unwrap();
        (
            c.apply(CoreChange::Adopt {
                path,
                sha256: sha256.clone(),
                size,
            }),
            format!("custom-{sha256}"),
        )
    };
    let (r, id) = adopt(&mut f.conn);
    r.unwrap();
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    std::fs::create_dir(f.root.join("cores/config-last-good.absent")).unwrap();
    let store = Store::open(&f.root.join("cores")).unwrap();

    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(custom.display().to_string()),
            core_source: Some(f.index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    let err = adopt(&mut f.conn).0.unwrap_err();
    assert!(err.contains("could not keep a copy of the config"), "{err}");
    assert_eq!(f.reported(), (200, Some("1.0.0".into())), "{err}");
    assert_eq!(
        store.state().unwrap().selected.as_deref(),
        Some(id.as_str())
    );

    f.conn.stop_core();
    let copy = f.root.join(format!("cores/versions/{id}/pluxy"));
    std::fs::set_permissions(&copy, std::fs::Permissions::from_mode(0o700)).unwrap();
    let mut bytes = std::fs::read(&copy).unwrap();
    bytes.push(0);
    std::fs::write(&copy, bytes).unwrap();
    std::fs::set_permissions(&copy, std::fs::Permissions::from_mode(0o500)).unwrap();
    let err = adopt(&mut f.conn).0.unwrap_err();
    assert!(err.contains("core 2.0.0 runs again"), "{err}");
    assert_eq!(f.reported(), (200, Some("2.0.0".into())));
    let st = store.state().unwrap();
    assert_eq!(st.selected.as_deref(), Some("2.0.0"));
    assert_eq!(st.previous.as_deref(), Some(id.as_str()));
}

fn stored_key(config: &Path) -> String {
    let cfg: Value = serde_json::from_slice(&std::fs::read(config).unwrap()).unwrap();
    cfg["management_key"].as_str().unwrap().to_string()
}

fn management_key(root: &Path) -> String {
    pluxy_app::managed::ManagementKey::of_core(&root.join("core/config.json"))
        .unwrap_or_else(|e| panic!("{e}"))
        .current()
}

fn impostor(listener: std::net::TcpListener) -> std::sync::Arc<std::sync::Mutex<Vec<u8>>> {
    use std::io::{Read, Write};
    let seen = std::sync::Arc::new(std::sync::Mutex::new(Vec::new()));
    let keep = seen.clone();
    std::thread::spawn(move || {
        for conn in listener.incoming() {
            let Ok(mut c) = conn else { return };
            let _ = c.set_read_timeout(Some(std::time::Duration::from_millis(500)));
            let mut buf = [0u8; 4096];
            if let Ok(n) = c.read(&mut buf) {
                keep.lock().unwrap().extend_from_slice(&buf[..n]);
            }
            let body = r#"{"version":"1.0.0"}"#;
            let _ = write!(
                c,
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
        }
    });
    seen
}

#[test]
fn readiness_never_sends_the_key_to_a_listener_the_core_does_not_own() {
    let mut f = fixture("impostor");
    f.install("1.0.0").unwrap();
    let key = pluxy_app::managed::random_key();
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let seen = impostor(listener);
    let custom = script_core(
        &f.root.join("liar"),
        &format!("mkdir -p state\nprintf '%s\\n' {key} > state/local-management-key\necho 'pluxy: listening on http://127.0.0.1:{port}' >&2\nexec sleep 30"),
    );
    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(custom.display().to_string()),
            core_source: Some(f.index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    let (path, sha, size) = f.conn.prepare_adopt().unwrap();
    let err = f
        .conn
        .apply(CoreChange::Adopt {
            path,
            sha256: sha,
            size,
        })
        .unwrap_err();
    assert!(err.contains("not listening"), "{err}");
    let sent = String::from_utf8_lossy(&seen.lock().unwrap()).into_owned();
    assert!(
        !sent.contains(&key),
        "the management key went to another listener: {sent}"
    );
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
}

#[test]
fn calls_stop_when_the_core_is_gone() {
    let mut f = fixture("gone");
    f.install("1.0.0").unwrap();
    assert_eq!(f.conn.caller().call("GET", "/status", None).status, 200);
    let pid = f.conn.core_pid().unwrap();
    let cfg: Value =
        serde_json::from_slice(&std::fs::read(f.root.join("core/config.json")).unwrap()).unwrap();
    let listen = cfg["listen"].as_str().unwrap().to_string();
    unsafe { libc::kill(pid as i32, libc::SIGKILL) };
    for _ in 0..100 {
        if f.conn.view().core.unwrap().state == "stopped" {
            break;
        }
        std::thread::sleep(std::time::Duration::from_millis(50));
    }
    assert_eq!(f.conn.view().core.unwrap().state, "stopped");
    let seen = std::net::TcpListener::bind(&listen).ok().map(impostor);
    let r = f.conn.caller().call("GET", "/status", None);
    assert_ne!(r.status, 200, "a call reached the new listener");
    std::thread::sleep(std::time::Duration::from_millis(200));
    assert!(
        seen.is_none(),
        "another listener took the stopped core's address"
    );
}

#[test]
fn calls_after_a_stop_go_nowhere() {
    let mut f = fixture("stopped");
    f.install("1.0.0").unwrap();
    let before = f.conn.caller();
    let cfg: Value =
        serde_json::from_slice(&std::fs::read(f.root.join("core/config.json")).unwrap()).unwrap();
    let listen = cfg["listen"].as_str().unwrap().to_string();
    f.conn.stop_core();
    assert!(
        std::net::TcpListener::bind(&listen).is_err(),
        "another listener took the address while a caller could still send there"
    );
    for c in [before, f.conn.caller()] {
        assert_ne!(c.call("GET", "/status", None).status, 200);
    }
    let seen = impostor(
        take_port(&listen, std::time::Duration::from_secs(2))
            .expect("the app kept the stopped core's address"),
    );
    assert_ne!(f.conn.caller().call("GET", "/status", None).status, 200);
    std::thread::sleep(std::time::Duration::from_millis(200));
    assert!(
        seen.lock().unwrap().is_empty(),
        "a call reached the new listener"
    );
}

fn listen(root: &Path) -> String {
    let cfg: Value =
        serde_json::from_slice(&std::fs::read(root.join("core/config.json")).unwrap()).unwrap();
    cfg["listen"].as_str().unwrap().to_string()
}

fn take_port(addr: &str, t: std::time::Duration) -> Option<std::net::TcpListener> {
    let deadline = std::time::Instant::now() + t;
    loop {
        if let Ok(l) = std::net::TcpListener::bind(addr) {
            return Some(l);
        }
        if std::time::Instant::now() > deadline {
            return None;
        }
        std::thread::sleep(std::time::Duration::from_millis(5));
    }
}

#[test]
fn after_a_crash_the_key_never_reaches_a_program_on_the_cores_port() {
    let mut f = fixture("crash-port");
    f.install("1.0.0").unwrap();
    let key = management_key(&f.root);
    let addr = listen(&f.root);
    let before = f.conn.caller();
    assert_eq!(before.call("GET", "/status", None).status, 200);
    let pid = f.conn.core_pid().unwrap();
    unsafe { libc::kill(pid as i32, libc::SIGKILL) };
    let seen = take_port(&addr, std::time::Duration::from_secs(2)).map(impostor);
    for c in [before, f.conn.caller()] {
        assert_ne!(c.call("GET", "/status", None).status, 200);
    }
    std::thread::sleep(std::time::Duration::from_millis(200));
    if let Some(seen) = &seen {
        let sent = String::from_utf8_lossy(&seen.lock().unwrap()).into_owned();
        assert!(
            !sent.contains(&key),
            "the management key went to another program on the core's port"
        );
    }
    assert!(
        seen.is_none(),
        "another program took the crashed core's port while the app could still send the key there"
    );
}

#[test]
fn after_an_outside_stop_the_key_never_reaches_a_program_on_the_cores_port() {
    use std::io::Write;
    let mut f = fixture("outside-stop");
    f.install("1.0.0").unwrap();
    let key = management_key(&f.root);
    let addr = listen(&f.root);
    let mut busy = std::net::TcpStream::connect(&addr).unwrap();
    busy.write_all(b"GET /v0/management/status HTTP/1.1\r\n")
        .unwrap();
    std::thread::sleep(std::time::Duration::from_millis(200));
    let pid = f.conn.core_pid().unwrap();
    unsafe { libc::kill(pid as i32, libc::SIGTERM) };
    std::thread::sleep(std::time::Duration::from_millis(300));
    assert!(alive(pid), "the core did not drain");
    let seen = take_port(&addr, std::time::Duration::from_secs(1)).map(impostor);
    let caller = f.conn.caller();
    let (tx, rx) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        let _ = tx.send(caller.call("GET", "/status", None).status);
    });
    std::thread::sleep(std::time::Duration::from_millis(500));
    drop(busy);
    let status = rx
        .recv_timeout(std::time::Duration::from_secs(20))
        .expect("a call during the drain never ended");
    std::thread::sleep(std::time::Duration::from_millis(200));
    if let Some(seen) = &seen {
        let sent = String::from_utf8_lossy(&seen.lock().unwrap()).into_owned();
        assert!(
            !sent.contains(&key),
            "the management key went to another program on the core's port"
        );
    }
    assert_ne!(status, 200, "a call during the drain was answered");
    assert!(
        seen.is_none(),
        "another program took the draining core's port while the app could still send the key there"
    );
}

#[test]
fn a_failed_repair_of_the_selected_version_runs_the_one_before() {
    let mut f = fixture("repair-fails");
    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    let src = f.root.join("bad-source");
    std::fs::create_dir_all(&src).unwrap();
    let index = src.join("index.json");
    let keys = Keys::new(&index);
    write_index(
        &index,
        &[release(
            &src,
            &keys,
            "2.0.0",
            &pack(&built().join("3.0.0")),
            true,
        )],
    );
    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_source: Some(index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    assert_eq!(f.reported(), (200, Some("2.0.0".into())));
    let config = f.config();
    let staged = prepare_install(&f.conn, &keys, "2.0.0").unwrap();
    let err = f.conn.apply(CoreChange::Install(staged)).unwrap_err();
    assert!(err.contains("core 1.0.0 runs again"), "{err}");
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    assert_eq!(f.config(), config);
    f.conn.stop_core();
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0"
    );
}

#[test]
fn a_switch_that_fails_before_the_candidate_runs_keeps_an_untried_selection() {
    let mut f = fixture("untried");
    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    f.conn.stop_core();
    std::fs::create_dir(f.root.join("cores/config-last-good.absent")).unwrap();
    let store = Store::open(&f.root.join("cores")).unwrap();
    let err = f
        .conn
        .apply(CoreChange::Rollback("2.0.0".into()))
        .unwrap_err();
    assert!(err.contains("could not keep a copy of the config"), "{err}");
    assert!(err.contains("core 2.0.0 runs again"), "{err}");
    assert_eq!(f.reported(), (200, Some("2.0.0".into())));
    assert_eq!(store.state().unwrap().selected.as_deref(), Some("2.0.0"));
    let err = f.install("2.0.0").unwrap_err();
    assert!(err.contains("core 1.0.0 runs again"), "{err}");
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    assert_eq!(store.state().unwrap().selected.as_deref(), Some("1.0.0"));
}

#[test]
fn a_fallback_that_cannot_be_recorded_says_so() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("unrecorded-fallback");
    f.install("1.0.0").unwrap();
    f.install("2.0.0").unwrap();
    let src = f.root.join("locking-source");
    std::fs::create_dir_all(&src).unwrap();
    let index = src.join("index.json");
    let keys = Keys::new(&index);
    write_index(
        &index,
        &[release(
            &src,
            &keys,
            "2.0.0",
            &pack(&built().join("3.2.0")),
            true,
        )],
    );
    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_source: Some(index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    let staged = prepare_install(&f.conn, &keys, "2.0.0").unwrap();
    let err = f.conn.apply(CoreChange::Install(staged)).unwrap_err();
    std::fs::set_permissions(f.root.join("cores"), std::fs::Permissions::from_mode(0o700)).unwrap();
    assert!(
        err.contains("core 1.0.0 runs again (the app could not record that"),
        "{err}"
    );
    assert_eq!(f.reported(), (200, Some("1.0.0".into())));
    f.conn.stop_core();
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0"
    );
}

#[test]
fn a_failed_repair_is_recorded_with_its_fallback_in_one_save() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("one-save");
    let b = built();
    let keys = use_source(
        &mut f,
        "locking-source",
        &[
            ("1.0.0", b.join("1.0.0-locking")),
            ("2.0.0", b.join("2.0.0")),
        ],
    );
    for v in ["1.0.0", "2.0.0"] {
        let staged = prepare_install(&f.conn, &keys, v).unwrap();
        f.conn.apply(CoreChange::Install(staged)).unwrap();
    }
    let bad = use_source(&mut f, "bad-source", &[("2.0.0", b.join("3.0.0"))]);
    std::fs::write(f.root.join("lock-now"), b"").unwrap();
    let staged = prepare_install(&f.conn, &bad, "2.0.0").unwrap();
    let err = f.conn.apply(CoreChange::Install(staged)).unwrap_err();
    std::fs::set_permissions(f.root.join("cores"), std::fs::Permissions::from_mode(0o700)).unwrap();
    std::fs::remove_file(f.root.join("lock-now")).unwrap();
    assert!(err.contains("core 1.0.0 runs again"), "{err}");
    f.conn.stop_core();
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(
        c.caller()
            .call("GET", "/status", None)
            .body
            .map(|b| b["version"].clone()),
        Some(Value::from("1.0.0")),
        "the next start did not fall back: {:?}",
        Store::open(&f.root.join("cores")).unwrap().state()
    );
}

#[test]
fn a_failed_config_restore_keeps_the_core_stopped_and_retries_at_start() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("restore-fails");
    f.install("1.0.0").unwrap();
    let config = f.config();
    let err = f.install("3.1.0").unwrap_err();
    let core = f.root.join("core");
    std::fs::set_permissions(&core, std::fs::Permissions::from_mode(0o700)).unwrap();
    assert!(err.contains("could not put the config back"), "{err}");
    assert!(
        f.conn.core_pid().is_none(),
        "a core runs on a config the app could not restore"
    );
    let store = Store::open(&f.root.join("cores")).unwrap();
    assert_eq!(store.state().unwrap().candidate.as_deref(), Some("3.1.0"));
    std::fs::write(core.join("config.json"), b"half written").unwrap();
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(std::fs::read(core.join("config.json")).unwrap(), config);
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0"
    );
}

#[test]
fn an_unrecordable_failure_still_runs_the_last_good_core() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("unrecordable");
    f.install("1.0.0").unwrap();
    let err = f.install("3.2.0").unwrap_err();
    std::fs::set_permissions(f.root.join("cores"), std::fs::Permissions::from_mode(0o700)).unwrap();
    assert!(err.contains("candidate locked the store"), "{err}");
    assert_eq!(f.reported(), (200, Some("1.0.0".into())), "{err}");
    let store = Store::open(&f.root.join("cores")).unwrap();
    assert_eq!(store.state().unwrap().candidate.as_deref(), Some("3.2.0"));
    let cfg: Value = serde_json::from_slice(&f.config()).unwrap();
    let edited = serde_json::to_vec(&cfg).unwrap();
    assert_ne!(edited, f.config());
    std::fs::write(f.root.join("core/config.json"), &edited).unwrap();
    f.conn.stop_core();
    let c = releases::open_conn(dirs(&f.root), None);
    assert_eq!(f.config(), edited, "the next start put the old config back");
    assert_eq!(
        c.caller().call("GET", "/status", None).body.unwrap()["version"],
        "1.0.0"
    );
    let st = store.state().unwrap();
    assert_eq!(st.candidate, None);
    assert_eq!(st.failed.unwrap().version, "3.2.0");
}

#[test]
fn an_unreadable_kept_config_never_deletes_the_config() {
    use std::os::unix::fs::PermissionsExt;
    let mut f = fixture("unreadable-copy");
    f.install("1.0.0").unwrap();
    let config = f.config();
    f.conn.stop_core();
    let store = Store::open(&f.root.join("cores")).unwrap();
    ConfigSnapshot::take(&store, &f.root.join("core/config.json")).unwrap();
    let mut st = store.state().unwrap();
    st.candidate = Some("2.0.0".into());
    store.save_state(&st).unwrap();
    let kept = f.root.join("cores/config-last-good.json");
    std::fs::set_permissions(&kept, std::fs::Permissions::from_mode(0o000)).unwrap();
    let mut c = releases::open_conn(dirs(&f.root), None);
    std::fs::set_permissions(&kept, std::fs::Permissions::from_mode(0o600)).unwrap();
    assert_eq!(f.config(), config, "the config was removed");
    assert!(c.core_pid().is_none());
    assert!(c.view().error.is_some());
}

#[test]
fn adopted_and_released_names_stay_apart() {
    let mut f = fixture("names");
    let err = f
        .conn
        .install_target()
        .and_then(|t| t.stage(&f.keys, "custom-0123456789ab"))
        .err()
        .unwrap();
    assert!(err.contains("reserved"), "{err}");
    let custom = f.root.join("mine/pluxy");
    std::fs::create_dir_all(custom.parent().unwrap()).unwrap();
    std::fs::copy(built().join("1.0.0/pluxy"), &custom).unwrap();
    f.conn
        .change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(custom.display().to_string()),
            core_source: Some(f.index.display().to_string()),
            ..Change::default()
        })
        .unwrap();
    let (path, sha, size) = f.conn.prepare_adopt().unwrap();
    f.conn
        .apply(CoreChange::Adopt {
            path,
            sha256: sha.clone(),
            size,
        })
        .unwrap();
    assert_eq!(f.installed(), [format!("custom-{sha}")]);
}

#[test]
fn a_fifo_is_not_a_core_program() {
    let root = temp("fifo");
    let fifo = root.join("pluxy");
    let c = std::ffi::CString::new(fifo.to_str().unwrap()).unwrap();
    assert_eq!(unsafe { libc::mkfifo(c.as_ptr(), 0o755) }, 0);
    let (tx, rx) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        let _ = tx.send(Store::inspect(&fifo));
    });
    let r = rx
        .recv_timeout(std::time::Duration::from_secs(5))
        .expect("inspecting a FIFO blocked");
    assert!(r.unwrap_err().contains("not a regular"));
}

#[test]
fn a_version_named_like_a_record_installs_beside_it() {
    let f = fixture("json-name");
    let store = Store::open(&f.root.join("cores")).unwrap();
    let source = f.index.display().to_string();
    for v in ["1.0.0", "1.0.0.json"] {
        let staged = store.stage(&f.keys, &source, v).unwrap();
        assert_eq!(store.install(staged).unwrap(), v);
    }
    store.program("1.0.0").unwrap();
    store.program("1.0.0.json").unwrap();
    assert_eq!(store.list().len(), 2);
}

#[test]
fn recorded_paths_that_leave_the_plain_layout_are_refused() {
    let root = temp("record-paths");
    let index = root.join("index.json");
    let keys = Keys::new(&index);
    let rel = release(
        &root,
        &keys,
        "1.0.0",
        &hostile(b"bundled/x", b'0', b"x"),
        true,
    );
    write_index(&index, &[rel]);
    let store = Store::open(&root.join("cores")).unwrap();
    let staged = store
        .stage(&keys, &index.display().to_string(), "1.0.0")
        .unwrap();
    store.install(staged).unwrap();
    store.program("1.0.0").unwrap();
    let record = root.join("cores/records/1.0.0.json");
    let text = std::fs::read_to_string(&record).unwrap();
    std::fs::write(
        &record,
        text.replace("\"bundled/x\"", "\"bundled/../bundled/x\""),
    )
    .unwrap();
    let err = store.program("1.0.0").unwrap_err();
    assert!(err.contains("not installed properly"), "{err}");
}
