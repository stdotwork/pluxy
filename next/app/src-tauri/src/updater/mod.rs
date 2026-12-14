use crate::owned::Successor;
use crate::release::{self, Product, Release, UpdateArtifact};
use crate::{trusted, App, MAIN};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::ffi::OsString;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Emitter, EventTarget, Manager, Webview};

#[cfg(any(target_os = "macos", all(test, unix)))]
mod acl;
#[cfg(any(target_os = "macos", all(test, unix)))]
mod app;
#[cfg(target_os = "linux")]
mod appimage;
#[cfg(any(target_os = "macos", all(test, unix)))]
mod applications;
#[cfg(any(target_os = "macos", all(test, unix)))]
mod bundle;
#[cfg(windows)]
mod exe;
#[cfg(any(not(target_os = "linux"), test))]
mod leftovers;
mod set;
mod signature;
#[cfg(any(windows, test))]
mod uninstall_entry;
#[cfg(target_os = "macos")]
use app as format;
#[cfg(target_os = "linux")]
use appimage as format;
#[cfg(windows)]
use exe as format;

use format::TARGET;
const ACCEPT_WITHIN: Duration = Duration::from_secs(90);
const KEEP: usize = 1;
#[cfg_attr(target_os = "linux", allow(dead_code))]
const MAX_ENTRIES: usize = 4096;
#[cfg_attr(target_os = "linux", allow(dead_code))]
const MAX_BYTES: u64 = 1 << 30;
const EVENT: &str = "pluxy-app-update";

#[derive(Clone, Debug, Default, Serialize)]
pub struct Task {
    pub phase: &'static str,
    pub version: Option<String>,
    pub downloaded: u64,
    pub total: Option<u64>,
    pub error: Option<String>,
}

impl Task {
    fn running(&self) -> bool {
        matches!(
            self.phase,
            "confirming" | "downloading" | "verifying" | "installing" | "restarting"
        )
    }
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Pinned {
    pub version: String,
    pub sha256: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct Pending {
    format: u32,
    kind: String,
    from: Pinned,
    to: Pinned,
    #[serde(rename = "appimage")]
    installed: PathBuf,
    nonce: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    moves: Option<set::Moves>,
}

#[derive(Serialize, Deserialize)]
struct Accepted {
    nonce: String,
    version: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct Last {
    pub result: String,
    pub detail: String,
}

#[derive(Default, Serialize, Deserialize)]
struct History {
    kept: Vec<Pinned>,
}

pub struct Restart {
    dir: PathBuf,
    pending: Pending,
}

pub struct State {
    gate: Result<(), String>,
    task: Mutex<Task>,
    cancel: AtomicBool,
    started_from: std::sync::OnceLock<Result<String, String>>,
}

impl State {
    pub fn new(gate: Result<(), String>) -> State {
        State {
            gate,
            task: Mutex::new(Task {
                phase: "idle",
                ..Task::default()
            }),
            cancel: AtomicBool::new(false),
            started_from: std::sync::OnceLock::new(),
        }
    }
}

#[derive(Clone, Serialize)]
pub struct View {
    pub available: bool,
    pub reason: Option<String>,
    pub version: Option<String>,
    pub task: Task,
    pub last: Option<Last>,
    pub rollback: Vec<Pinned>,
}

fn sha256(bytes: &[u8]) -> String {
    crate::artifact::hex(&Sha256::digest(bytes))
}

fn dir(app: &AppHandle) -> Result<PathBuf, String> {
    #[cfg(windows)]
    let data = app.path().app_local_data_dir();
    #[cfg(not(windows))]
    let data = app.path().app_data_dir();
    let dir = data.map(|d| d.join("updates")).map_err(|e| e.to_string())?;
    #[cfg(windows)]
    exe::local_fixed(&dir)?;
    Ok(dir)
}

#[cfg_attr(not(feature = "native-test"), allow(dead_code))]
pub(crate) fn updates_dir(app: &AppHandle) -> Result<PathBuf, String> {
    dir(app)
}

pub(crate) fn kept_path(dir: &Path, p: &Pinned) -> PathBuf {
    dir.join("kept")
        .join(format!("{}-{}{}", p.version, p.sha256, format::SUFFIX))
}

#[cfg_attr(not(feature = "native-test"), allow(dead_code))]
pub(crate) fn installed_here(app: &AppHandle) -> Option<PathBuf> {
    format::here(app)
}

#[cfg_attr(not(any(windows, feature = "native-test")), allow(dead_code))]
pub(crate) fn digest(path: &Path) -> Result<String, String> {
    format::digest(path)
}

fn read_json<T: for<'a> Deserialize<'a>>(path: &Path) -> Option<T> {
    let bytes = crate::trust::read_bounded(path).ok()?;
    serde_json::from_slice(&bytes).ok()
}

fn write_json<T: Serialize>(path: &Path, v: &T) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        private_dir(parent)?;
    }
    crate::managed::write_private(path, &serde_json::to_vec(v).map_err(|e| e.to_string())?)
        .map_err(|e| format!("{}: {e}", path.display()))
}

#[cfg(unix)]
fn private_dir(path: &Path) -> Result<(), String> {
    use std::os::unix::fs::DirBuilderExt;
    fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(path)
        .map_err(|e| format!("{}: {e}", path.display()))
}

#[cfg(windows)]
fn private_dir(path: &Path) -> Result<(), String> {
    crate::private_windows::create_private_dir_all(path)
        .map_err(|e| format!("{}: {e}", path.display()))
}

#[cfg(unix)]
fn check_owned(path: &Path, folder: bool) -> Result<(), String> {
    let m = fs::symlink_metadata(path).map_err(|e| format!("{}: {e}", path.display()))?;
    owned_as(&m, path, folder)
}

#[cfg(unix)]
fn owned_as(m: &fs::Metadata, path: &Path, folder: bool) -> Result<(), String> {
    use std::os::unix::fs::MetadataExt;
    let kind_ok = if folder { m.is_dir() } else { m.is_file() };
    let me = unsafe { libc::geteuid() };
    if !kind_ok || m.uid() != me || m.mode() & 0o022 != 0 {
        return Err(format!(
            "{} is not a {} of yours that only you can change (a package manager or another \
             user may keep it); update it the way it was installed.",
            path.display(),
            if folder { "folder" } else { "file" }
        ));
    }
    Ok(())
}

fn gate(app: &AppHandle) -> Result<String, String> {
    let not = |e: String| format!("The updater is not configured: {e}");
    app.state::<App>().updater.gate.clone().map_err(not)?;
    let home = std::env::var_os("HOME").unwrap_or_default();
    crate::trust::updater_gate(app.config(), Path::new(&home)).map_err(not)
}

pub fn provenance(app: &AppHandle) -> Result<PathBuf, String> {
    format::provenance(app)
}

fn offered(app: &AppHandle) -> Result<Option<(Release, UpdateArtifact)>, String> {
    let latest = app
        .state::<App>()
        .releases
        .lock()
        .unwrap()
        .latest(Product::App)
        .cloned();
    let Some(latest) = latest else {
        return Ok(None);
    };
    let version = semver::Version::parse(&latest.version).map_err(|e| e.to_string())?;
    if version.cmp_precedence(&app.package_info().version) != std::cmp::Ordering::Greater {
        return Ok(None);
    }
    let artifact = latest.update.get(TARGET).cloned().ok_or_else(|| {
        format!(
            "Version {} has no update for this system ({TARGET}) in the feed.",
            latest.version
        )
    })?;
    Ok(Some((latest, artifact)))
}

fn history(dir: &Path) -> History {
    read_json(&dir.join("history.json")).unwrap_or_default()
}

pub fn view(app: &AppHandle) -> View {
    let task = app.state::<App>().updater.task.lock().unwrap().clone();
    let (mut available, mut reason, mut version) = (false, None, None);
    match gate(app)
        .and_then(|_| provenance(app))
        .and_then(|_| offered(app))
    {
        Ok(Some((r, _))) => {
            available = !task.running();
            version = Some(r.version);
        }
        Ok(None) => {}
        Err(e) => reason = Some(e),
    }
    let running = app.package_info().version.to_string();
    let (last, rollback) = match dir(app) {
        Ok(d) => (
            read_json(&d.join("last.json")),
            history(&d)
                .kept
                .into_iter()
                .filter(|p| p.version != running)
                .collect(),
        ),
        Err(_) => (None, vec![]),
    };
    View {
        available,
        reason,
        version,
        task,
        last,
        rollback,
    }
}

fn idle() -> Task {
    Task {
        phase: "idle",
        ..Task::default()
    }
}

fn emit_task(app: &AppHandle) {
    let task = app.state::<App>().updater.task.lock().unwrap().clone();
    let _ = app.emit_to(
        EventTarget::webview(MAIN),
        EVENT,
        serde_json::json!({ "task": task }),
    );
}

fn set_task(app: &AppHandle, f: impl FnOnce(&mut Task)) {
    f(&mut app.state::<App>().updater.task.lock().unwrap());
    emit_task(app);
}

fn claim(task: &Mutex<Task>, cancel: &AtomicBool, t: Task) -> Result<(), String> {
    let mut current = task.lock().unwrap();
    if current.running() {
        return Err("An update is already running.".into());
    }
    cancel.store(false, Ordering::SeqCst);
    *current = t;
    Ok(())
}

pub fn record_started_from(app: &AppHandle) {
    let app = app.clone();
    std::thread::spawn(move || {
        let digest = match format::here(&app) {
            Some(p) => format::digest(&p),
            None => Err(format!("this program is not an {}", format::WHAT)),
        };
        let _ = app.state::<App>().updater.started_from.set(digest);
    });
}

fn started_from(app: &AppHandle) -> Result<String, String> {
    let st = app.state::<App>();
    let deadline = Instant::now() + Duration::from_secs(120);
    loop {
        if let Some(d) = st.updater.started_from.get() {
            return d.clone();
        }
        if Instant::now() > deadline {
            return Err(format!(
                "the {} this version started from is not hashed yet",
                format::WHAT
            ));
        }
        std::thread::sleep(Duration::from_millis(100));
    }
}

#[tauri::command]
pub fn app_update_get(webview: Webview) -> Result<View, String> {
    trusted(&webview)?;
    Ok(view(webview.app_handle()))
}

#[tauri::command]
pub fn app_update_start(webview: Webview) -> Result<(), String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    gate(&app)?;
    let installed = provenance(&app)?;
    let (release, artifact) =
        offered(&app)?.ok_or("There is no newer version of the app on this channel.")?;
    let st = app.state::<App>();
    claim(
        &st.updater.task,
        &st.updater.cancel,
        Task {
            phase: "downloading",
            version: Some(release.version.clone()),
            downloaded: 0,
            total: Some(artifact.size),
            error: None,
        },
    )?;
    emit_task(&app);
    std::thread::spawn(
        move || match install(&app, &installed, &release, &artifact) {
            Ok(restart) => restart_into(&app, restart),
            Err(e) if e == "cancelled" => set_task(&app, |t| {
                t.phase = "cancelled";
                t.error = None;
            }),
            Err(e) => set_task(&app, |t| {
                t.phase = "failed";
                t.error = Some(e);
            }),
        },
    );
    Ok(())
}

#[tauri::command]
pub fn app_update_cancel(webview: Webview) -> Result<(), String> {
    trusted(&webview)?;
    let app = webview.app_handle();
    let st = app.state::<App>();
    let task = st.updater.task.lock().unwrap();
    if task.phase != "downloading" {
        return Err("No download is running.".into());
    }
    st.updater.cancel.store(true, Ordering::SeqCst);
    Ok(())
}

struct TempFile(PathBuf);

impl Drop for TempFile {
    fn drop(&mut self) {
        let _ = fs::remove_file(&self.0);
    }
}

fn is_download_temp(name: &str) -> bool {
    name.starts_with("download-") && name.ends_with(".tmp")
}

fn sweep_downloads(dir: &Path) {
    let Ok(entries) = fs::read_dir(dir) else {
        return;
    };
    for entry in entries.flatten() {
        let name = entry.file_name();
        let Some(name) = name.to_str() else {
            continue;
        };
        if !is_download_temp(name) {
            continue;
        }
        let path = entry.path();
        if fs::symlink_metadata(&path).is_ok_and(|m| m.is_file()) {
            let _ = fs::remove_file(&path);
        }
    }
}

#[cfg_attr(target_os = "linux", allow(dead_code))]
pub(super) struct HashingReader<R> {
    inner: R,
    hash: Sha256,
}

#[cfg_attr(target_os = "linux", allow(dead_code))]
impl<R: std::io::Read> HashingReader<R> {
    pub(super) fn new(inner: R) -> HashingReader<R> {
        HashingReader {
            inner,
            hash: Sha256::new(),
        }
    }

    pub(super) fn finish(mut self, path: &Path, expected: &str) -> Result<(), String> {
        let mut buf = vec![0u8; 64 << 10];
        loop {
            let n = self
                .inner
                .read(&mut buf)
                .map_err(|e| format!("{}: {e}", path.display()))?;
            if n == 0 {
                break;
            }
            self.hash.update(&buf[..n]);
        }
        let got = crate::artifact::hex(&self.hash.finalize());
        if got != expected {
            return Err(format!("{} changed while it was staged.", path.display()));
        }
        Ok(())
    }
}

#[cfg_attr(target_os = "linux", allow(dead_code))]
impl<R: std::io::Read> std::io::Read for HashingReader<R> {
    fn read(&mut self, buf: &mut [u8]) -> std::io::Result<usize> {
        let n = self.inner.read(buf)?;
        self.hash.update(&buf[..n]);
        Ok(n)
    }
}

struct VerifyWriter<'w, 's, W> {
    inner: &'w mut W,
    hash: Sha256,
    sig: signature::Stream<'s>,
}

impl<W: std::io::Write> std::io::Write for VerifyWriter<'_, '_, W> {
    fn write(&mut self, buf: &[u8]) -> std::io::Result<usize> {
        let n = self.inner.write(buf)?;
        self.hash.update(&buf[..n]);
        self.sig.update(&buf[..n]);
        Ok(n)
    }

    fn flush(&mut self) -> std::io::Result<()> {
        self.inner.flush()
    }
}

fn install(
    app: &AppHandle,
    installed: &Path,
    release: &Release,
    artifact: &UpdateArtifact,
) -> Result<Restart, String> {
    let st = app.state::<App>();
    if st.releases.lock().unwrap().settings().source.is_none() {
        return Err("No release feed is set.".into());
    }
    let pubkey = gate(app)?;
    let version = semver::Version::parse(&release.version).map_err(|e| e.to_string())?;
    if version.cmp_precedence(&app.package_info().version) != std::cmp::Ordering::Greater {
        return Err(format!(
            "Version {} is not newer than this one.",
            release.version
        ));
    }
    let prepared = signature::Prepared::new(&pubkey, &artifact.signature)
        .map_err(|e| format!("The update failed its signature check: {e}"))?;
    let stream = prepared
        .stream()
        .map_err(|e| format!("The update failed its signature check: {e}"))?;
    let dir = dir(app)?;
    private_dir(&dir)?;
    sweep_downloads(&dir);
    let (download_path, file) = crate::managed::create_private_temp(&dir, "download")
        .map_err(|e| format!("{}: {e}", dir.display()))?;
    let _download = TempFile(download_path.clone());
    let mut file = file;
    let mut writer = VerifyWriter {
        inner: &mut file,
        hash: Sha256::new(),
        sig: stream,
    };
    let mut shown = Instant::now();
    release::download(
        &artifact.url,
        &crate::updates::roots(),
        artifact.size,
        &mut writer,
        &st.updater.cancel,
        |n| {
            if shown.elapsed() >= Duration::from_millis(100) || n == artifact.size {
                shown = Instant::now();
                set_task(app, |t| t.downloaded = n);
            }
        },
    )?;
    let VerifyWriter { hash, sig, .. } = writer;
    set_task(app, |t| {
        t.downloaded = artifact.size;
        t.phase = "verifying";
    });
    sig.finish(&release.version)
        .map_err(|e| format!("The update failed its signature check: {e}"))?;
    let digest = crate::artifact::hex(&hash.finalize());
    file.sync_all()
        .map_err(|e| format!("{}: {e}", download_path.display()))?;
    drop(file);
    if st.updater.cancel.load(Ordering::SeqCst) {
        return Err("cancelled".into());
    }
    let staged = format::stage(installed, &download_path, &digest, &release.version, &dir)?;
    if st.updater.cancel.load(Ordering::SeqCst) {
        return Err("cancelled".into());
    }
    set_task(app, |t| t.phase = "installing");
    let running = app.package_info().version.to_string();
    let from = keep(&dir, installed, &running, &started_from(app)?)?;
    let to = Pinned {
        version: release.version.clone(),
        sha256: staged.digest().to_string(),
    };
    provenance(app)?;
    let pending = pending(&dir, "update", from, to.clone(), installed, moves(&staged))?;
    if let Err(e) = format::swap_in(installed, staged, &dir) {
        failed(&dir, &pending);
        return Err(format!("The update could not be installed: {e}"));
    }
    evict(&dir);
    Ok(Restart { dir, pending })
}

#[cfg(windows)]
fn moves(staged: &format::Staged) -> Option<set::Moves> {
    Some(staged.moves())
}

#[cfg(not(windows))]
fn moves(_: &format::Staged) -> Option<set::Moves> {
    None
}

fn pending(
    dir: &Path,
    kind: &str,
    from: Pinned,
    to: Pinned,
    installed: &Path,
    moves: Option<set::Moves>,
) -> Result<Pending, String> {
    #[cfg(windows)]
    open_record(dir, installed)?;
    let p = Pending {
        format: 1,
        kind: kind.into(),
        from,
        to,
        installed: installed.to_path_buf(),
        nonce: nonce()?,
        moves,
    };
    write_json(&dir.join("pending.json"), &p)?;
    Ok(p)
}

#[cfg_attr(not(windows), allow(dead_code))]
fn open_record(dir: &Path, installed: &Path) -> Result<(), String> {
    let Some(p) = read_json::<Pending>(&dir.join("pending.json")) else {
        return Ok(());
    };
    if p.installed != installed {
        return Err(format!(
            "Another copy of pluxy ({}) has an update or rollback that is not finished, and it \
             shares this app's update records. Start that copy once to finish it, or, if it is \
             gone, delete {}.",
            p.installed.display(),
            dir.join("pending.json").display()
        ));
    }
    if p.moves
        .as_ref()
        .is_none_or(|m| set::unresolved(installed, m))
    {
        return Err(format!(
            "An earlier update or rollback left parts of {} aside, and they were not put back \
             (see {}); the app's README says how to put them back by hand.",
            installed.display(),
            dir.join("pending.json").display()
        ));
    }
    Ok(())
}

fn failed(dir: &Path, p: &Pending) {
    if p.moves
        .as_ref()
        .is_some_and(|m| set::unresolved(&p.installed, m))
    {
        return;
    }
    let _ = fs::remove_file(dir.join("pending.json"));
}

fn nonce() -> Result<String, String> {
    let mut nonce = [0u8; 16];
    getrandom::fill(&mut nonce).map_err(|e| e.to_string())?;
    Ok(crate::artifact::hex(&nonce))
}

fn keep(dir: &Path, installed: &Path, version: &str, started: &str) -> Result<Pinned, String> {
    let pin = Pinned {
        version: version.into(),
        sha256: format::digest(installed)?,
    };
    if pin.sha256 != started {
        return Err(format!(
            "{} is not the {} this version ({version}) started from; restart the app before updating.",
            installed.display(),
            format::WHAT
        ));
    }
    let path = kept_path(dir, &pin);
    private_dir(&dir.join("kept"))?;
    if format::digest(&path).ok().as_deref() != Some(pin.sha256.as_str()) {
        format::remove(&path);
        format::copy_new(installed, &path)?;
        if format::digest(&path).ok().as_deref() != Some(pin.sha256.as_str()) {
            format::remove(&path);
            return Err(format!(
                "{} changed while it was kept; restart the app before updating.",
                installed.display()
            ));
        }
    }
    let mut h = history(dir);
    h.kept.retain(|p| p != &pin);
    h.kept.insert(0, pin.clone());
    write_json(&dir.join("history.json"), &h)?;
    Ok(pin)
}

fn evict(dir: &Path) {
    let mut h = history(dir);
    let old = h.kept.split_off(KEEP.min(h.kept.len()));
    if old.is_empty() {
        return;
    }
    if write_json(&dir.join("history.json"), &h).is_ok() {
        for p in old {
            format::remove(&kept_path(dir, &p));
        }
    }
}

fn evict_when_settled(dir: &Path) {
    if !dir.join("pending.json").exists() {
        evict(dir);
    }
}

fn restore(dir: &Path, p: &Pending) -> Result<(), String> {
    let kept = kept_path(dir, &p.from);
    let mut put_back = None;
    let outcome = format::stage_kept(&p.installed, &kept, &p.from, dir).and_then(|s| {
        if let Some(m) = moves(&s) {
            let _ = fs::remove_file(dir.join("pending.json"));
            let r = pending(
                dir,
                "put-back",
                p.to.clone(),
                p.from.clone(),
                &p.installed,
                Some(m),
            )?;
            put_back = Some(r);
        }
        format::swap_in(&p.installed, s, dir)
    });
    match (&outcome, &put_back) {
        (Err(_), Some(r)) => failed(dir, r),
        _ => {
            let _ = fs::remove_file(dir.join("pending.json"));
        }
    }
    outcome
}

fn restart_into(app: &AppHandle, restart: Restart) {
    set_task(app, |t| t.phase = "restarting");
    let app = app.clone();
    std::thread::spawn(move || {
        let st = app.state::<App>();
        st.quitting.store(true, Ordering::SeqCst);
        crate::remember_window(&app);
        st.confirmations.lock().unwrap().invalidate();
        crate::stop_owned(&st);
        // Hidden, not closed: closing the last window would end the app before the wait does.
        if let Some(w) = app.get_window(crate::WINDOW) {
            let _ = w.hide();
        }
        if let Some(i) = app.try_state::<crate::instance::Instance>() {
            i.release();
        }
        supervise(&app, &restart);
        app.exit(0);
    });
}

fn start_successor(
    app: &AppHandle,
    installed: &Path,
    nonce: &str,
    digest: &str,
    after: bool,
) -> std::io::Result<Successor> {
    let args: Vec<OsString> = std::env::args_os().skip(1).collect();
    let program = format::program(installed);
    #[cfg(unix)]
    {
        let _ = (nonce, digest);
        let lock = app
            .try_state::<crate::instance::Instance>()
            .and_then(|i| i.lock_fd());
        Successor::start(
            &program,
            &args,
            lock.map(|fd| (fd, crate::instance::LOCK_FD_ENV)),
            after.then(format::restart_after),
        )
    }
    #[cfg(windows)]
    {
        let _ = after;
        let i = app
            .try_state::<crate::instance::Instance>()
            .ok_or_else(|| std::io::Error::other("the app holds no profile"))?;
        i.name_successor(nonce, &program, digest)?;
        let mut env: Vec<(OsString, OsString)> = std::env::vars_os()
            .filter(|(k, _)| {
                !k.to_string_lossy()
                    .eq_ignore_ascii_case(crate::instance::SUCCESSOR_ENV)
            })
            .collect();
        env.push((crate::instance::SUCCESSOR_ENV.into(), nonce.into()));
        Successor::start(&program, &args, &env)
    }
}

fn await_acceptance(
    mut next: Successor,
    deadline: Instant,
    accepted: impl Fn() -> bool,
) -> Result<(), String> {
    loop {
        if accepted() {
            next.release();
            return Ok(());
        }
        if let Ok(Some(status)) = next.try_wait() {
            return if accepted() {
                next.release();
                Ok(())
            } else {
                Err(format!("it ended ({status}) before accepting the update"))
            };
        }
        if Instant::now() > deadline {
            if accepted() {
                next.release();
                return Ok(());
            }
            next.end();
            return Err(format!(
                "it did not accept the update within {} seconds",
                ACCEPT_WITHIN.as_secs()
            ));
        }
        std::thread::sleep(Duration::from_millis(100));
    }
}

fn supervise(app: &AppHandle, r: &Restart) {
    let receipt = r.dir.join("accepted.json");
    let _ = fs::remove_file(&receipt);
    let p = &r.pending;
    let accepted = || {
        read_json::<Accepted>(&receipt)
            .is_some_and(|a| a.nonce == p.nonce && a.version == p.to.version)
    };
    let outcome = match start_successor(app, &p.installed, &p.nonce, &p.to.sha256, false) {
        Ok(next) => await_acceptance(next, Instant::now() + ACCEPT_WITHIN, accepted),
        Err(e) => Err(format!("it could not be started: {e}")),
    };
    let _ = fs::remove_file(&receipt);
    let Err(why) = outcome else {
        return;
    };
    eprintln!("pluxy-app: {} did not start: {why}", p.to.version);
    let (detail, restored) = match restore(&r.dir, p) {
        Ok(()) => (
            format!(
                "{} did not start ({why}); {} was put back.",
                p.to.version, p.from.version
            ),
            true,
        ),
        Err(e) => {
            let kept = kept_path(&r.dir, &p.from);
            #[cfg(windows)]
            let how = format!(
                "copy {} from {} into {}",
                set::parts_in(&kept, &exe::program_name()).join(", "),
                kept.display(),
                p.installed.display()
            );
            #[cfg(not(windows))]
            let how = format!("copy {} to {}", kept.display(), p.installed.display());
            (
                format!(
                    "{} did not start ({why}), and {} could not be put back: {e}. Nothing was \
                     started: {how} to run {} again.",
                    p.to.version, p.from.version, p.from.version
                ),
                false,
            )
        }
    };
    let _ = write_json(
        &r.dir.join("last.json"),
        &Last {
            result: "failed".into(),
            detail,
        },
    );
    if !restored {
        return;
    }
    if let Ok(n) = nonce() {
        if let Ok(next) = start_successor(app, &p.installed, &n, &p.from.sha256, true) {
            next.release();
        }
    }
}

#[must_use = "pass it to `accepted` after the app's state is managed"]
pub struct Accepting {
    #[cfg(windows)]
    not_started: Option<String>,
}

pub fn accept(app: &AppHandle) -> Accepting {
    #[cfg(windows)]
    let accepting = Accepting {
        not_started: recover(app),
    };
    #[cfg(not(windows))]
    let accepting = Accepting {};
    accept_pending(app);
    accepting
}

pub fn accepted(app: &AppHandle, accepting: Accepting) {
    if let Ok(dir) = dir(app) {
        sweep_downloads(&dir);
        evict_when_settled(&dir);
    }
    #[cfg(windows)]
    if let Some(why) = accepting.not_started {
        let _ = app.state::<App>().updater.started_from.set(Err(why));
    }
    #[cfg(not(windows))]
    let Accepting {} = accepting;
    #[cfg(not(target_os = "linux"))]
    if gate(app).is_ok() && format::here(app).is_some() {
        if let Ok(dir) = dir(app) {
            let app = app.clone();
            std::thread::spawn(move || {
                earlier_ended(&app);
                format::cleanup(&dir);
            });
        }
    }
}

fn accept_pending(app: &AppHandle) {
    let Ok(dir) = dir(app) else { return };
    let Some(p) = read_json::<Pending>(&dir.join("pending.json")) else {
        return;
    };
    let running = app.package_info().version.to_string();
    if p.kind == "put-back"
        || running != p.to.version
        || format::here(app).as_deref() != Some(p.installed.as_path())
        || format::digest(&p.installed).ok().as_deref() != Some(p.to.sha256.as_str())
    {
        return;
    }
    #[cfg(feature = "native-test")]
    if let Some(hook) = std::env::var_os("PLUXY_APP_TEST_UPDATE")
        .map(|d| PathBuf::from(d).join("refuse-accept"))
        .filter(|h| h.exists())
    {
        let _ = fs::remove_file(hook);
        eprintln!("native-test: update_not_accepting {{}}");
        std::process::exit(3);
    }
    #[cfg(windows)]
    let product = app.package_info().name.clone();
    let finish = move || {
        #[cfg(windows)]
        if let Err(e) = uninstall_entry::record(&product, &p.installed, &running) {
            eprintln!("pluxy-app: the uninstall entry's version was not updated: {e}");
        }
        let (result, detail) = if p.kind == "rollback" {
            (
                "rolled-back",
                format!("Rolled back from {} to {}.", p.from.version, p.to.version),
            )
        } else {
            (
                "installed",
                format!("Updated from {} to {}.", p.from.version, p.to.version),
            )
        };
        let _ = write_json(
            &dir.join("last.json"),
            &Last {
                result: result.into(),
                detail,
            },
        );
        let _ = fs::remove_file(dir.join("pending.json"));
        let _ = write_json(
            &dir.join("accepted.json"),
            &Accepted {
                nonce: p.nonce,
                version: running,
            },
        );
    };
    #[cfg(feature = "native-test")]
    if let Some(d) = std::env::var_os("PLUXY_APP_TEST_UPDATE")
        .map(PathBuf::from)
        .filter(|d| d.join("hold-gap").exists())
    {
        std::thread::spawn(move || {
            let _ = fs::write(d.join("gap"), std::process::id().to_string());
            eprintln!(
                "native-test: update_gap {{\"pid\":{},\"run\":\"{}\"}}",
                std::process::id(),
                crate::update_native::run_id()
            );
            let until = Instant::now() + Duration::from_secs(60);
            while d.join("hold-gap").exists() && Instant::now() < until {
                std::thread::sleep(Duration::from_millis(100));
            }
            finish();
        });
        return;
    }
    finish();
}

#[cfg(windows)]
fn recover(app: &AppHandle) -> Option<String> {
    let (Ok(dir), Some(here)) = (dir(app), format::here(app)) else {
        return None;
    };
    let p = read_json::<Pending>(&dir.join("pending.json"))?;
    let exe = exe::program_name();
    let running = app.package_info().version.to_string();
    let r = set::recover(
        &exe::Moving::new(&dir),
        &dir,
        &p,
        &here,
        &exe,
        &running,
        &here.join(&exe),
    );
    if let set::Recovery::Undone | set::Recovery::Left(_) = &r {
        eprintln!(
            "pluxy-app: the {} to {} stopped part way and {}",
            p.kind,
            p.to.version,
            match &r {
                set::Recovery::Left(why) => format!("is left as it is: {why}"),
                _ => "was undone".into(),
            }
        );
    }
    let (last, not_started) = recovered(&r, &p, &running, &here);
    if let Some(detail) = last {
        let _ = write_json(
            &dir.join("last.json"),
            &Last {
                result: "failed".into(),
                detail,
            },
        );
    }
    not_started
}

#[cfg_attr(not(windows), allow(dead_code))]
fn recovered(
    r: &set::Recovery,
    p: &Pending,
    running: &str,
    here: &Path,
) -> (Option<String>, Option<String>) {
    match r {
        set::Recovery::Nothing | set::Recovery::Undone => (None, None),
        set::Recovery::PutBack => (
            Some(format!(
                "{} did not start, and {} was put back.",
                p.from.version, p.to.version
            )),
            (running != p.to.version).then(|| {
                format!(
                    "version {} was put back in place of this one ({running}); restart the app \
                     to run it",
                    p.to.version
                )
            }),
        ),
        set::Recovery::Left(why) => (
            Some(format!(
                "The {} to {} stopped part way and could not be finished: {why}. Its parts are \
                 still aside in {}; the app's README says how to put them back.",
                p.kind,
                p.to.version,
                here.display()
            )),
            Some(format!(
                "an earlier {} stopped part way and is not finished ({why})",
                p.kind
            )),
        ),
    }
}

#[cfg(not(target_os = "linux"))]
fn earlier_ended(app: &AppHandle) {
    let deadline = Instant::now() + Duration::from_secs(120);
    #[cfg(windows)]
    while !app
        .try_state::<crate::instance::Instance>()
        .is_some_and(|i| i.holds_lock())
        && Instant::now() < deadline
    {
        std::thread::sleep(Duration::from_millis(200));
    }
    #[cfg(target_os = "macos")]
    {
        let _ = app;
        let started_by = std::env::var_os(crate::instance::LOCK_FD_ENV).is_some();
        let parent = unsafe { libc::getppid() };
        while still_its_child(started_by, parent, unsafe { libc::getppid() })
            && Instant::now() < deadline
        {
            std::thread::sleep(Duration::from_millis(200));
        }
    }
}

/// macOS has no subreapers, so a process whose parent has ended is launchd's.
#[cfg(any(target_os = "macos", test))]
fn still_its_child(started_by: bool, first: i32, now: i32) -> bool {
    started_by && now != 1 && now == first
}

#[tauri::command]
pub fn app_update_rollback(
    webview: Webview,
    version: String,
    sha256: String,
) -> Result<(), String> {
    trusted(&webview)?;
    let app = webview.app_handle().clone();
    gate(&app)?;
    let installed = provenance(&app)?;
    let dir = dir(&app)?;
    let target = Pinned { version, sha256 };
    if !history(&dir).kept.contains(&target) {
        return Err(format!(
            "Version {} with that digest was never kept here; the app rolls back only to a version that ran here.",
            target.version
        ));
    }
    let running = app.package_info().version.to_string();
    if target.version == running {
        return Err("That is the version running now.".into());
    }
    if format::digest(&kept_path(&dir, &target)).ok().as_deref() != Some(target.sha256.as_str()) {
        return Err(format!(
            "The kept copy of {} no longer has its pinned digest; it is not used.",
            target.version
        ));
    }
    let st = app.state::<App>();
    claim(
        &st.updater.task,
        &st.updater.cancel,
        Task {
            phase: "confirming",
            version: Some(target.version.clone()),
            ..Task::default()
        },
    )?;
    emit_task(&app);
    let asked = confirm_rollback(app.clone(), installed, dir, running, target);
    if asked.is_err() {
        set_task(&app, |t| *t = idle());
    }
    asked
}

fn confirm_rollback(
    app: AppHandle,
    installed: PathBuf,
    dir: PathBuf,
    running: String,
    target: Pinned,
) -> Result<(), String> {
    use crate::confirmation::{self, Action, Package};
    let st = app.state::<App>();
    let package = Package {
        id: "pluxy app".into(),
        source: "the app's window".into(),
        digest: target.sha256.clone(),
        signer: String::new(),
        contract: "app rollback".into(),
        generation: 0,
    };
    let action = Action {
        what: format!(
            "Roll the app back from {running} to {}, the version that ran here before.\n\
             It replaces {} with the kept copy of {} ({} {}), then restarts the app.",
            target.version,
            installed.display(),
            target.version,
            format::DIGEST,
            target.sha256
        ),
        chain: vec![package.clone()],
        executor: package,
        native_tool: false,
        files: vec![],
        launch: None,
        environment: None,
    };
    let id = {
        let mut c = st.confirmations.lock().unwrap();
        let p = c.prepare_main(action)?;
        c.queue(p)?
    };
    confirmation::request(&app, id.clone())?;
    std::thread::spawn(move || {
        let st = app.state::<App>();
        let deadline = Instant::now() + Duration::from_secs(75);
        let result = loop {
            if let Some(r) = st.confirmations.lock().unwrap().take_result(&id) {
                break Some(r);
            }
            if Instant::now() > deadline {
                break None;
            }
            std::thread::sleep(Duration::from_millis(100));
        };
        let authorized = match result {
            Some(Ok(Some(token))) => st
                .confirmations
                .lock()
                .unwrap()
                .consume(&id, &token)
                .is_ok(),
            _ => false,
        };
        if !authorized {
            set_task(&app, |t| *t = idle());
            return;
        }
        match roll_back(&app, &installed, &dir, &running, &target) {
            Ok(restart) => restart_into(&app, restart),
            Err(e) => set_task(&app, |t| {
                t.phase = "failed";
                t.error = Some(e);
            }),
        }
    });
    Ok(())
}

fn roll_back(
    app: &AppHandle,
    installed: &Path,
    dir: &Path,
    running: &str,
    target: &Pinned,
) -> Result<Restart, String> {
    if app.state::<App>().updater.task.lock().unwrap().phase != "confirming" {
        return Err("The rollback is no longer waiting for its confirmation.".into());
    }
    gate(app)?;
    provenance(app)?;
    let staged =
        format::stage_kept(installed, &kept_path(dir, target), target, dir).map_err(|_| {
            format!(
                "The kept copy of {} no longer has its pinned digest; it is not used.",
                target.version
            )
        })?;
    set_task(app, |t| {
        t.phase = "installing";
        t.error = None;
    });
    let from = keep(dir, installed, running, &started_from(app)?)?;
    let pending = pending(
        dir,
        "rollback",
        from,
        target.clone(),
        installed,
        moves(&staged),
    )?;
    if let Err(e) = format::swap_in(installed, staged, dir) {
        failed(dir, &pending);
        return Err(format!("The rollback could not be installed: {e}"));
    }
    evict(dir);
    Ok(Restart {
        dir: dir.to_path_buf(),
        pending,
    })
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;

    pub(crate) fn temp(name: &str) -> PathBuf {
        let tmp = std::env::temp_dir().join(format!("pluxy-updater-{name}-{}", std::process::id()));
        let _ = fs::remove_dir_all(&tmp);
        fs::create_dir_all(&tmp).unwrap();
        tmp
    }

    pub(crate) fn installed(tmp: &Path, v: &str) -> PathBuf {
        format::tests::fixture(tmp, v)
    }

    #[test]
    fn keeping_pins_the_running_copy_and_keeps_one() {
        let tmp = temp("keep");
        let mut pins = vec![];
        let mut last = PathBuf::new();
        for v in ["0.1.0", "0.2.0", "0.3.0", "0.4.0"] {
            let image = installed(&tmp, v);
            let d = format::digest(&image).unwrap();
            pins.push(keep(&tmp.join("updates"), &image, v, &d).unwrap());
            evict(&tmp.join("updates"));
            last = image;
        }
        let h = history(&tmp.join("updates"));
        assert_eq!(h.kept, vec![pins[3].clone()]);
        for gone in &pins[..3] {
            assert!(!kept_path(&tmp.join("updates"), gone).exists());
        }
        let newest = &pins[3];
        assert_eq!(newest.sha256, format::digest(&last).unwrap());
        assert_eq!(
            format::digest(&kept_path(&tmp.join("updates"), newest)).unwrap(),
            newest.sha256
        );
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn keeping_refuses_a_copy_this_version_did_not_start_from() {
        let tmp = temp("keep-other");
        let image = installed(&tmp, "replaced since");
        let e = keep(
            &tmp.join("updates"),
            &image,
            "0.1.0",
            &sha256(b"started from"),
        )
        .unwrap_err();
        assert!(
            e.contains(&format!("not the {} this version", format::WHAT)),
            "{e}"
        );
        assert!(history(&tmp.join("updates")).kept.is_empty());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn restore_puts_back_only_a_copy_with_its_pinned_digest() {
        let tmp = temp("restore");
        #[cfg(target_os = "macos")]
        format::tests::home_at(&tmp);
        let dir = tmp.join("updates");
        let image = installed(&tmp, "old");
        let old = format::digest(&image).unwrap();
        let from = keep(&dir, &image, "0.1.0", &old).unwrap();
        let to = Pinned {
            version: "0.2.0".into(),
            sha256: "new".into(),
        };
        let p = pending(&dir, "update", from.clone(), to.clone(), &image, None).unwrap();
        installed(&tmp, "new");
        restore(&dir, &p).unwrap();
        assert_eq!(format::digest(&image).unwrap(), old);
        assert!(!dir.join("pending.json").exists());
        let new = format::digest(&installed(&tmp, "new")).unwrap();
        format::tests::tamper(&kept_path(&dir, &from));
        let e = restore(&dir, &p).unwrap_err();
        assert!(
            e.contains(&kept_path(&dir, &from).display().to_string()),
            "{e}"
        );
        assert_eq!(format::digest(&image).unwrap(), new);
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_waiting_rollback_holds_the_task() {
        let task = Mutex::new(idle());
        let cancel = AtomicBool::new(false);
        claim(
            &task,
            &cancel,
            Task {
                phase: "confirming",
                ..Task::default()
            },
        )
        .unwrap();
        for phase in ["downloading", "confirming"] {
            let e = claim(
                &task,
                &cancel,
                Task {
                    phase,
                    ..Task::default()
                },
            )
            .unwrap_err();
            assert!(e.contains("already running"), "{e}");
        }
        *task.lock().unwrap() = idle();
        claim(
            &task,
            &cancel,
            Task {
                phase: "downloading",
                ..Task::default()
            },
        )
        .unwrap();
    }

    #[test]
    fn a_claim_clears_the_cancel_only_when_it_takes_the_task() {
        let task = Mutex::new(idle());
        let cancel = AtomicBool::new(true);
        let download = || Task {
            phase: "downloading",
            ..Task::default()
        };
        claim(&task, &cancel, download()).unwrap();
        assert!(!cancel.load(Ordering::SeqCst), "the old cancel was cleared");
        cancel.store(true, Ordering::SeqCst);
        claim(&task, &cancel, download()).unwrap_err();
        assert!(
            cancel.load(Ordering::SeqCst),
            "a refused claim keeps the cancel"
        );
    }

    #[test]
    fn keeping_deletes_nothing_until_the_replace_has_worked() {
        let tmp = temp("keep-evict");
        let dir = tmp.join("updates");
        let mut pins = vec![];
        for v in ["0.1.0", "0.2.0", "0.3.0", "0.4.0"] {
            let image = installed(&tmp, v);
            let d = format::digest(&image).unwrap();
            pins.push(keep(&dir, &image, v, &d).unwrap());
        }
        assert_eq!(history(&dir).kept.len(), 4);
        assert!(pins.iter().all(|p| kept_path(&dir, p).exists()));
        evict(&dir);
        assert_eq!(history(&dir).kept.len(), KEEP);
        assert!(!kept_path(&dir, &pins[0]).exists());
        assert!(!kept_path(&dir, &pins[2]).exists());
        assert!(kept_path(&dir, &pins[3]).exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn builds_kept_by_an_earlier_app_are_pruned_at_start_unless_an_update_is_unfinished() {
        let tmp = temp("keep-start");
        let dir = tmp.join("updates");
        let mut pins = vec![];
        for v in ["0.1.0", "0.2.0", "0.3.0"] {
            let image = installed(&tmp, v);
            let d = format::digest(&image).unwrap();
            pins.push(keep(&dir, &image, v, &d).unwrap());
        }
        write_json(&dir.join("pending.json"), &"unfinished").unwrap();
        evict_when_settled(&dir);
        assert!(pins.iter().all(|p| kept_path(&dir, p).exists()));
        fs::remove_file(dir.join("pending.json")).unwrap();
        evict_when_settled(&dir);
        assert_eq!(history(&dir).kept, vec![pins[2].clone()]);
        assert!(!kept_path(&dir, &pins[0]).exists() && !kept_path(&dir, &pins[1]).exists());
        assert!(kept_path(&dir, &pins[2]).exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    fn sleeper(name: &str) -> (Successor, PathBuf) {
        #[cfg(unix)]
        {
            let _ = name;
            let s = Successor::start(Path::new("/bin/sleep"), &["30".into()], None, None).unwrap();
            (s, PathBuf::new())
        }
        #[cfg(windows)]
        {
            let tmp = temp(&format!("sleeper-{name}"));
            let exe = tmp.join("ping.exe");
            fs::copy(r"C:\Windows\System32\PING.EXE", &exe).unwrap();
            let env: Vec<(OsString, OsString)> = std::env::vars_os().collect();
            let s = Successor::start(&exe, &["-n".into(), "30".into(), "127.0.0.1".into()], &env)
                .unwrap();
            (s, tmp)
        }
    }

    #[test]
    fn a_receipt_at_the_deadline_is_accepted_and_the_successor_not_ended() {
        let (next, _tmp) = sleeper("receipt");
        let calls = std::cell::Cell::new(0);
        let accepted = || {
            calls.set(calls.get() + 1);
            calls.get() >= 2
        };
        let past = Instant::now() - Duration::from_secs(1);
        let r = await_acceptance(next, past, accepted);
        assert_eq!(r, Ok(()));
        assert_eq!(calls.get(), 2, "it was let go at the deadline's last look");
    }

    #[test]
    fn a_successor_whose_parent_is_already_launchd_does_not_wait() {
        assert!(still_its_child(true, 4242, 4242), "its parent still runs");
        assert!(!still_its_child(true, 4242, 1), "its parent ended");
        assert!(
            !still_its_child(false, 4242, 4242),
            "not started by an update"
        );
        assert!(
            !still_its_child(true, 1, 1),
            "orphaned before it first looked"
        );
    }

    #[test]
    fn a_version_that_never_accepts_is_ended_at_the_deadline() {
        let (next, _tmp) = sleeper("never");
        let past = Instant::now() - Duration::from_secs(1);
        let started = Instant::now();
        let r = await_acceptance(next, past, || false);
        assert!(r.unwrap_err().contains("did not accept"));
        assert!(started.elapsed() < Duration::from_secs(20));
    }

    #[test]
    fn sweep_downloads_removes_only_stale_download_temp_files() {
        let tmp = temp("sweep-downloads");
        let stale_a = tmp.join("download-0123456789abcdef.tmp");
        let stale_b = tmp.join("download-fedcba9876543210.tmp");
        let keep_json = tmp.join("history.json");
        let keep_other = tmp.join("other.tmp");
        let keep_dir = tmp.join("download-folder.tmp");
        fs::write(&stale_a, b"partial").unwrap();
        fs::write(&stale_b, b"stale").unwrap();
        fs::write(&keep_json, b"{}").unwrap();
        fs::write(&keep_other, b"keep").unwrap();
        fs::create_dir(&keep_dir).unwrap();

        sweep_downloads(&tmp);

        assert!(!stale_a.exists());
        assert!(!stale_b.exists());
        assert!(keep_json.exists());
        assert!(keep_other.exists());
        assert!(keep_dir.is_dir());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn hashing_reader_drains_trailing_bytes_and_checks_digest() {
        use std::io::Read;
        let data = b"prefix-bytes-and-unread-tail";
        let mut r = HashingReader::new(&data[..]);
        let mut head = [0u8; 6];
        r.read_exact(&mut head).unwrap();
        r.finish(Path::new("update.tar.gz"), &sha256(data)).unwrap();

        let mut r = HashingReader::new(&data[..]);
        r.read_exact(&mut head).unwrap();
        let err = r
            .finish(Path::new("update.tar.gz"), &sha256(b"other"))
            .unwrap_err();
        assert!(err.contains("changed while it was staged"), "{err}");
    }
}
