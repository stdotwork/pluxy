use crate::background::Uninstalled;
use crate::{instance, App};
use serde::Serialize;
use std::ffi::OsString;
use std::io;
use std::path::{Path, PathBuf};
use std::time::Duration;
use tauri::{AppHandle, Manager};

pub const REMOVE: &str = "--remove-pluxy";
pub const KEEP_SIGN_INS: &str = "--keep-sign-ins";
pub const DATA_ONLY: &str = "--data-only";
pub const QUIT: &str = "--quit-running";

const QUIT_WAIT: Duration = Duration::from_secs(60);
const CLOSES_AFTER: Duration = Duration::from_secs(5);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Request {
    Quit,
    Remove {
        keep_sign_ins: bool,
        data_only: bool,
    },
}

pub fn request(args: impl IntoIterator<Item = OsString>) -> Option<Request> {
    let args: Vec<OsString> = args.into_iter().skip(1).collect();
    let has = |flag: &str| args.iter().any(|a| a == flag);
    if has(REMOVE) {
        Some(Request::Remove {
            keep_sign_ins: has(KEEP_SIGN_INS),
            data_only: has(DATA_ONLY),
        })
    } else if has(QUIT) {
        Some(Request::Quit)
    } else {
        None
    }
}

pub fn start_instance(request: Option<Request>, dir: &Path) -> Result<instance::Start, String> {
    if request.is_none() {
        return instance::start(dir, instance::WAIT);
    }
    instance::ask_to_quit(dir).map_err(|e| format!("asking the running app to quit: {e}"))?;
    match instance::start(dir, QUIT_WAIT) {
        Ok(instance::Start::Raised) => {
            if !instance::wait_until_gone(dir, QUIT_WAIT) {
                instance::withdraw_quit_request(dir);
                return Err("the running app did not quit".into());
            }
            instance::start(dir, instance::WAIT)
        }
        other => {
            instance::withdraw_quit_request(dir);
            other
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum Outcome {
    Done,
    Nothing,
    Failed,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub struct Step {
    pub what: &'static str,
    pub outcome: Outcome,
    pub detail: String,
}

fn step(what: &'static str, outcome: Outcome, detail: impl Into<String>) -> Step {
    Step {
        what,
        outcome,
        detail: detail.into(),
    }
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize)]
pub struct Report {
    pub steps: Vec<Step>,
}

impl Report {
    pub fn failed(&self) -> bool {
        self.steps.iter().any(|s| s.outcome == Outcome::Failed)
    }

    pub fn text(&self) -> String {
        self.steps
            .iter()
            .map(|s| format!("{} ({:?}): {}", s.what, s.outcome, s.detail))
            .collect::<Vec<_>>()
            .join("\n")
    }
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
pub struct Plan {
    pub program: ProgramRemoval,
    pub store: &'static str,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum ProgramRemoval {
    Uninstaller,
    ByHand,
}

pub fn plan() -> Plan {
    Plan {
        program: if uninstaller().is_some() {
            ProgramRemoval::Uninstaller
        } else {
            ProgramRemoval::ByHand
        },
        store: if cfg!(windows) {
            "Credential Manager"
        } else if cfg!(target_os = "macos") {
            "Keychain"
        } else {
            "keyring"
        },
    }
}

#[cfg(windows)]
fn uninstaller() -> Option<PathBuf> {
    let program = std::env::current_exe().ok()?;
    let found = program.parent()?.join("uninstall.exe");
    found.is_file().then_some(found)
}

#[cfg(not(windows))]
fn uninstaller() -> Option<PathBuf> {
    None
}

pub fn integrations(app: &AppHandle) -> Report {
    let steps = vec![
        take_out_of_pluxy(app),
        erase_keys(app),
        remove_sign_in_entry(app),
    ];
    #[cfg(windows)]
    let steps = {
        let mut steps = steps;
        steps.push(remove_path_entry());
        steps
    };
    Report { steps }
}

fn take_out_of_pluxy(app: &AppHandle) -> Step {
    let st = app.state::<App>();
    core_step(match st.conn.long(|c| c.uninstall_core()) {
        Ok((result, _)) => result,
        Err(e) => Err(e),
    })
}

fn core_step(result: Result<Option<Uninstalled>, String>) -> Step {
    match result {
        Err(e) => step("core", Outcome::Failed, e),
        Ok(None) => step(
            "core",
            Outcome::Nothing,
            "The app runs no pluxy of its own here, so it leaves the coding tools and any background service as they are.",
        ),
        Ok(Some(r)) if r.done.is_empty() && r.failed.is_empty() => step(
            "core",
            Outcome::Nothing,
            "No coding tool was connected, and no background service or extension was left.",
        ),
        Ok(Some(r)) if r.failed.is_empty() => step("core", Outcome::Done, r.done.join(" ")),
        Ok(Some(r)) => {
            let failed: Vec<String> = r
                .failed
                .iter()
                .map(|f| format!("{}: {}", f.what, f.error))
                .collect();
            let said = if r.done.is_empty() {
                String::new()
            } else {
                format!("{} ", r.done.join(" "))
            };
            step(
                "core",
                Outcome::Failed,
                format!("{said}Not done: {}", failed.join("; ")),
            )
        }
    }
}

fn erase_keys(app: &AppHandle) -> Step {
    let st = app.state::<App>();
    let store = plan().store;
    match st.conn.long(|c| c.erase_kept_keys()) {
        Ok((Ok(0), _)) => step(
            "key",
            Outcome::Nothing,
            format!("The app kept no key in the {store}."),
        ),
        Ok((Ok(n), _)) => step(
            "key",
            Outcome::Done,
            format!(
                "Removed {n} kept key{} from the {store}.",
                if n == 1 { "" } else { "s" }
            ),
        ),
        Ok((Err(e), _)) | Err(e) => step(
            "key",
            Outcome::Failed,
            format!("A kept key could not be removed from the {store}: {e}"),
        ),
    }
}

fn remove_sign_in_entry(app: &AppHandle) -> Step {
    let st = app.state::<App>();
    let startup = st.startup.lock().unwrap_or_else(|e| e.into_inner());
    match startup.0.remove_registration() {
        Ok(true) => step(
            "autostart",
            Outcome::Done,
            "The open-at-sign-in entry is removed.",
        ),
        Ok(false) => step(
            "autostart",
            Outcome::Nothing,
            "The app was not set to open at sign-in.",
        ),
        Err(e) => step("autostart", Outcome::Failed, e),
    }
}

#[cfg(windows)]
fn remove_path_entry() -> Step {
    match crate::user_path::remove_own() {
        Ok(true) => step("path", Outcome::Done, "Removed pluxy from your PATH."),
        Ok(false) => step("path", Outcome::Nothing, "pluxy was not on your PATH."),
        Err(e) => step("path", Outcome::Failed, e),
    }
}

struct Places {
    roots: Vec<PathBuf>,
    keep: Vec<PathBuf>,
}

fn places(app: &AppHandle, keep_sign_ins: bool) -> Result<Places, String> {
    let path = app.path();
    let mut roots = vec![
        path.app_config_dir()
            .map_err(|e| format!("config folder: {e}"))?,
        path.app_data_dir()
            .map_err(|e| format!("data folder: {e}"))?,
        path.app_local_data_dir()
            .map_err(|e| format!("local data folder: {e}"))?,
        path.app_cache_dir()
            .map_err(|e| format!("cache folder: {e}"))?,
    ];
    for dir in instance::socket_dirs() {
        if cfg!(unix) {
            roots.push(dir);
        }
    }
    if cfg!(target_os = "macos") {
        let home = path.home_dir().map_err(|e| format!("home folder: {e}"))?;
        roots.extend(webkit_folders(true, Some(&home), &app.config().identifier));
    }
    let keep = if keep_sign_ins {
        let st = app.state::<App>();
        let c = st.conn.grab();
        vec![c.dirs().core.clone(), c.dirs().settings()]
    } else {
        Vec::new()
    };
    let roots = outermost(roots);
    Ok(Places { roots, keep })
}

fn webkit_folders(macos: bool, home: Option<&Path>, identifier: &str) -> Vec<PathBuf> {
    let named_once = !identifier.is_empty()
        && identifier != "."
        && identifier != ".."
        && !identifier.contains(['/', '\\']);
    match home {
        Some(home) if macos && named_once && home.is_absolute() => {
            vec![home.join("Library").join("WebKit").join(identifier)]
        }
        _ => Vec::new(),
    }
}

fn outermost(mut roots: Vec<PathBuf>) -> Vec<PathBuf> {
    roots.sort_by_key(|p| norm(p).len());
    let mut kept: Vec<PathBuf> = Vec::new();
    for root in roots {
        if !kept.iter().any(|k| same(k, &root) || inside(&root, k)) {
            kept.push(root);
        }
    }
    kept
}

fn norm(path: &Path) -> String {
    let resolved = std::fs::canonicalize(path).unwrap_or_else(|_| path.to_path_buf());
    let text = resolved.to_string_lossy().into_owned();
    #[cfg(windows)]
    let text = text.strip_prefix(r"\\?\").unwrap_or(&text).to_lowercase();
    text.trim_end_matches(['\\', '/']).to_owned()
}

fn same(a: &Path, b: &Path) -> bool {
    norm(a) == norm(b)
}

fn inside(path: &Path, dir: &Path) -> bool {
    let (p, d) = (norm(path), norm(dir));
    p.len() > d.len() && p.starts_with(&d) && matches!(p.as_bytes()[d.len()], b'\\' | b'/')
}

pub type Left = (PathBuf, String);

#[derive(Default)]
struct Removal {
    found: bool,
    left: Vec<Left>,
    retry: Vec<PathBuf>,
}

#[cfg(test)]
pub fn remove_tree(root: &Path, keep: &[PathBuf]) -> Vec<Left> {
    let mut removal = Removal::default();
    removal.remove_entry(root, keep, std::fs::symlink_metadata(root));
    removal.left
}

impl Removal {
    fn remove_entry(
        &mut self,
        path: &Path,
        keep: &[PathBuf],
        metadata: io::Result<std::fs::Metadata>,
    ) {
        let meta = match metadata {
            Ok(meta) => meta,
            Err(e) if e.kind() == io::ErrorKind::NotFound => return,
            Err(e) => {
                self.left
                    .push((path.to_owned(), format!("could not inspect: {e}")));
                return;
            }
        };
        self.found = true;
        let directory = meta.is_dir() && !meta.file_type().is_symlink();
        if !directory && keep.iter().any(|k| k != path && k.starts_with(path)) {
            self.left.push((
                path.to_owned(),
                "expected a folder containing sign-ins or settings, found a link or file".into(),
            ));
            return;
        }
        if keep.iter().any(|k| k == path || same(k, path)) {
            return;
        }
        if directory && keep.iter().any(|k| k.starts_with(path) || inside(k, path)) {
            self.remove_contents(path, keep, std::fs::read_dir(path));
            return;
        }
        if let Err(e) = remove_with_retries(path, &meta) {
            self.deletion_failed(path, &meta, e);
        }
    }

    fn deletion_failed(&mut self, path: &Path, meta: &std::fs::Metadata, error: io::Error) {
        if meta.is_dir() {
            if let Err(problem) = inspect_remaining(path) {
                self.left.push(problem);
                return;
            }
        } else if meta.is_file() {
            self.retry.push(path.to_owned());
        }
        self.left.push((path.to_owned(), error.to_string()));
    }

    fn remove_contents(
        &mut self,
        path: &Path,
        keep: &[PathBuf],
        entries: io::Result<impl Iterator<Item = io::Result<std::fs::DirEntry>>>,
    ) {
        let entries = match entries {
            Ok(entries) => entries,
            Err(e) => {
                self.left
                    .push((path.to_owned(), format!("could not open folder: {e}")));
                return;
            }
        };
        for entry in entries {
            match entry {
                Ok(entry) => {
                    let child = entry.path();
                    self.remove_entry(&child, keep, std::fs::symlink_metadata(&child));
                }
                Err(e) => {
                    self.left
                        .push((path.to_owned(), format!("could not list folder: {e}")));
                    break;
                }
            }
        }
    }
}

fn inspect_remaining(root: &Path) -> Result<(), Left> {
    let mut pending = vec![root.to_owned()];
    while let Some(path) = pending.pop() {
        let problem = |e: io::Error| (path.clone(), format!("could not inspect: {e}"));
        let meta = std::fs::symlink_metadata(&path).map_err(problem)?;
        if meta.is_dir() && !meta.file_type().is_symlink() {
            for entry in std::fs::read_dir(&path).map_err(problem)? {
                pending.push(entry.map_err(problem)?.path());
            }
        }
    }
    Ok(())
}

fn remove_with_retries(path: &Path, meta: &std::fs::Metadata) -> io::Result<()> {
    let mut remaining = 4;
    loop {
        let Err(e) = remove_one(path, meta) else {
            return Ok(());
        };
        if e.kind() == io::ErrorKind::NotFound
            && (!meta.is_dir()
                || std::fs::symlink_metadata(path)
                    .is_err_and(|check| check.kind() == io::ErrorKind::NotFound))
        {
            return Ok(());
        }
        if remaining == 0 {
            return Err(e);
        }
        remaining -= 1;
        std::thread::sleep(Duration::from_millis(200));
    }
}

fn remove_one(path: &Path, meta: &std::fs::Metadata) -> std::io::Result<()> {
    if meta.file_type().is_symlink() {
        return std::fs::remove_file(path).or_else(|_| std::fs::remove_dir(path));
    }
    if meta.is_dir() {
        return std::fs::remove_dir_all(path);
    }
    match std::fs::remove_file(path) {
        #[cfg(windows)]
        Err(e) if e.kind() == std::io::ErrorKind::PermissionDenied => {
            clear_read_only(path);
            std::fs::remove_file(path)
        }
        r => r,
    }
}

#[cfg(windows)]
pub(crate) fn clear_read_only(path: &Path) {
    use windows_sys::Win32::Storage::FileSystem::{SetFileAttributesW, FILE_ATTRIBUTE_NORMAL};
    let wide = crate::wide::os(path.as_os_str());
    unsafe { SetFileAttributesW(wide.as_ptr(), FILE_ATTRIBUTE_NORMAL) };
}

fn stop_and_delete(app: &AppHandle, keep_sign_ins: bool) -> Vec<Step> {
    let st = app.state::<App>();
    crate::stop_owned(&st);
    let places = match places(app, keep_sign_ins) {
        Ok(places) => places,
        Err(e) => {
            return vec![step(
                "data",
                Outcome::Failed,
                format!("Could not locate the app's {e}"),
            )]
        }
    };
    if let Some(i) = app.try_state::<instance::Instance>() {
        i.give_up();
    }
    let mut removal = Removal::default();
    for root in &places.roots {
        removal.remove_entry(root, &places.keep, std::fs::symlink_metadata(root));
    }
    vec![removal.data_step(keep_sign_ins, delete_after_exit)]
}

impl Removal {
    fn data_step(
        self,
        keep_sign_ins: bool,
        defer: impl FnOnce(&[PathBuf]) -> Result<(), String>,
    ) -> Step {
        if !self.left.is_empty() {
            let list = self
                .left
                .iter()
                .map(|(p, why)| format!("{} ({why})", p.display()))
                .collect::<Vec<_>>()
                .join("; ");
            let mut detail =
                format!("Could not finish removal. Check these paths and try again: {list}.");
            if !self.retry.is_empty() {
                match defer(&self.retry) {
                    Ok(()) => detail.push_str(
                        " Scheduled another attempt for individual files after the app closes.",
                    ),
                    Err(e) => detail.push_str(&format!(" {e}")),
                }
            }
            return step("data", Outcome::Failed, detail);
        }
        if !self.found {
            step(
                "data",
                Outcome::Nothing,
                "The app had no data on this computer.",
            )
        } else if keep_sign_ins {
            step(
                "data",
                Outcome::Done,
                "Removed the app's data, except the sign-ins and settings you chose to keep.",
            )
        } else {
            step("data", Outcome::Done, "Removed the app's data and caches.")
        }
    }
}

#[cfg(windows)]
fn detached(mut command: std::process::Command) -> std::io::Result<()> {
    use std::os::windows::process::CommandExt;
    use std::process::Stdio;
    const CREATE_NEW_PROCESS_GROUP: u32 = 0x200;
    const CREATE_NO_WINDOW: u32 = 0x0800_0000;
    const CREATE_BREAKAWAY_FROM_JOB: u32 = 0x0100_0000;
    command
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    let base = CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW;
    command.creation_flags(base | CREATE_BREAKAWAY_FROM_JOB);
    if command.spawn().is_ok() {
        return Ok(());
    }
    command.creation_flags(base);
    command.spawn().map(|_| ())
}

#[cfg(windows)]
fn delete_after_exit(paths: &[PathBuf]) -> Result<(), String> {
    use std::os::windows::process::CommandExt;
    let mut script = String::new();
    for path in paths {
        let text = path.to_string_lossy();
        if text.contains(['"', '%']) {
            return Err(format!("{text} cannot be deleted after the app closes"));
        }
        for _ in 0..3 {
            script.push_str(&format!("ping -n 3 127.0.0.1 >nul & if not exist \"{text}\\.\" del /f /q \"{text}\" 2>nul & "));
        }
    }
    script.push_str("exit /b 0");
    let mut command = std::process::Command::new("cmd.exe");
    command.raw_arg(format!("/D /S /C \"{script}\""));
    detached(command).map_err(|e| format!("starting the clean-up: {e}"))
}

#[cfg(not(windows))]
fn delete_after_exit(paths: &[PathBuf]) -> Result<(), String> {
    let _ = paths;
    Err("Try removing them again after the app closes.".into())
}

#[cfg(windows)]
fn launch_uninstaller(uninstaller: &Path, keep_sign_ins: bool) -> Result<(), String> {
    let mut command = std::process::Command::new(uninstaller);
    command.arg("/S").arg("/APPREMOVED");
    if keep_sign_ins {
        command.arg("/KEEPDATA");
    }
    detached(command).map_err(|e| format!("starting the uninstaller: {e}"))
}

#[cfg(not(windows))]
fn launch_uninstaller(_: &Path, _: bool) -> Result<(), String> {
    Err("there is no uninstaller".into())
}

pub fn finish(app: &AppHandle, keep_sign_ins: bool) -> Result<Report, String> {
    let st = app.state::<App>();
    if st.quitting.swap(true, std::sync::atomic::Ordering::SeqCst) {
        return Err("the app is already closing".into());
    }
    let steps = match uninstaller() {
        Some(u) => {
            crate::stop_owned(&st);
            match launch_uninstaller(&u, keep_sign_ins) {
                Ok(()) => vec![step("program", Outcome::Done, "Started the uninstaller.")],
                Err(why) => {
                    let mut steps = stop_and_delete(app, keep_sign_ins);
                    steps.push(step("program", Outcome::Failed, why));
                    steps
                }
            }
        }
        None => stop_and_delete(app, keep_sign_ins),
    };
    let exiting = app.clone();
    std::thread::spawn(move || {
        std::thread::sleep(CLOSES_AFTER);
        exiting.exit(0);
    });
    Ok(Report { steps })
}

pub fn run_headless(app: AppHandle, keep_sign_ins: bool, data_only: bool) {
    std::thread::spawn(move || {
        let mut report = Report::default();
        if !data_only {
            report.steps.extend(integrations(&app).steps);
        }
        report.steps.extend(stop_and_delete(&app, keep_sign_ins));
        let code = if report.failed() { 1 } else { 0 };
        if code != 0 {
            let name = format!("{}-removal.txt", app.config().identifier);
            let _ = std::fs::write(std::env::temp_dir().join(name), report.text());
        }
        eprintln!("pluxy-app: removal {}", report.text());
        app.exit(code);
    });
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::test_dir::TestDir;
    use std::fs;

    fn args(list: &[&str]) -> Vec<OsString> {
        std::iter::once("pluxy-app")
            .chain(list.iter().copied())
            .map(OsString::from)
            .collect()
    }

    fn undone(what: &str, error: &str) -> crate::background::Undone {
        crate::background::Undone {
            what: what.into(),
            error: error.into(),
        }
    }

    #[test]
    fn what_pluxy_uninstall_did_is_told_in_one_step() {
        let nothing = core_step(Ok(None));
        assert_eq!(nothing.outcome, Outcome::Nothing);
        let empty = core_step(Ok(Some(Uninstalled::default())));
        assert_eq!(empty.outcome, Outcome::Nothing);

        let done = core_step(Ok(Some(Uninstalled {
            done: vec![
                "Put back Claude Code.".into(),
                "Stopped the service.".into(),
            ],
            failed: vec![],
        })));
        assert_eq!(done.outcome, Outcome::Done);
        assert_eq!(done.detail, "Put back Claude Code. Stopped the service.");

        let half = core_step(Ok(Some(Uninstalled {
            done: vec!["Put back Claude Code.".into()],
            failed: vec![undone("the service", "access denied")],
        })));
        assert_eq!(half.outcome, Outcome::Failed);
        assert_eq!(
            half.detail,
            "Put back Claude Code. Not done: the service: access denied"
        );

        let refused = core_step(Err("no answer".into()));
        assert_eq!(
            (refused.outcome, refused.detail.as_str()),
            (Outcome::Failed, "no answer")
        );
    }

    #[test]
    fn the_flags_say_what_to_do() {
        assert_eq!(request(args(&[])), None);
        assert_eq!(request(args(&["--autostart"])), None);
        assert_eq!(request(args(&[QUIT])), Some(Request::Quit));
        assert_eq!(
            request(args(&[REMOVE])),
            Some(Request::Remove {
                keep_sign_ins: false,
                data_only: false
            })
        );
        assert_eq!(
            request(args(&[REMOVE, KEEP_SIGN_INS, DATA_ONLY])),
            Some(Request::Remove {
                keep_sign_ins: true,
                data_only: true
            })
        );
        assert_eq!(
            request(args(&[KEEP_SIGN_INS])),
            None,
            "a flag that only qualifies a removal starts none"
        );
        assert_eq!(
            request(vec![OsString::from(REMOVE)]),
            None,
            "the first argument is the program"
        );
    }

    fn layout() -> TestDir {
        let dir = TestDir::new("removal");
        for file in [
            "core/config.json",
            "core/accounts/a.json",
            "cores/versions/1/pluxy.exe",
            "EBWebView/Default/data",
            "connection.json",
            "startup.json",
            "window.json",
        ] {
            let path = dir.join(file);
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(path, "x").unwrap();
        }
        dir
    }

    #[test]
    fn everything_goes_when_nothing_is_kept() {
        let dir = layout();
        let left = remove_tree(&dir, &[]);
        assert!(left.is_empty(), "{left:?}");
        assert!(!dir.exists());
    }

    #[test]
    fn what_is_kept_stays_with_its_folders_and_the_rest_goes() {
        let dir = layout();
        let keep = vec![dir.join("core"), dir.join("connection.json")];
        let left = remove_tree(&dir, &keep);
        assert!(left.is_empty(), "{left:?}");
        let mut names: Vec<String> = fs::read_dir(&*dir)
            .unwrap()
            .map(|e| e.unwrap().file_name().to_string_lossy().into_owned())
            .collect();
        names.sort();
        assert_eq!(names, ["connection.json", "core"]);
        assert!(dir.join("core/accounts/a.json").is_file());
    }

    #[test]
    fn a_kept_file_deep_down_keeps_only_the_folders_on_its_way() {
        let dir = layout();
        let keep = vec![dir.join("core/accounts/a.json")];
        assert!(remove_tree(&dir, &keep).is_empty());
        assert!(dir.join("core/accounts/a.json").is_file());
        assert!(!dir.join("core/config.json").exists());
        assert!(!dir.join("cores").exists());
        assert!(!dir.join("connection.json").exists());
    }

    #[test]
    fn a_missing_folder_is_not_a_failure() {
        let dir = TestDir::new("removal-missing");
        let missing = dir.join("nothing");
        let mut removal = Removal::default();
        removal.remove_entry(&missing, &[], fs::symlink_metadata(&missing));
        assert_eq!(
            removal
                .data_step(false, |_| panic!("nothing to retry"))
                .outcome,
            Outcome::Nothing
        );
    }

    fn check_inspection_failure(removal: Removal, path: &Path) {
        let report = Report {
            steps: vec![
                removal.data_step(true, |_| panic!("must not schedule an uninspected path"))
            ],
        };
        assert!(report.failed(), "{report:?}");
        let text = report.text();
        assert!(text.contains(&path.display().to_string()), "{text}");
        assert!(text.contains("inspection denied"), "{text}");
    }

    fn denied() -> io::Error {
        io::Error::new(io::ErrorKind::PermissionDenied, "inspection denied")
    }

    #[test]
    fn unreadable_metadata_is_not_absence() {
        let dir = layout();
        for path in [&*dir, &dir.join("window.json")] {
            let mut removal = Removal::default();
            removal.remove_entry(path, &[], Err(denied()));
            check_inspection_failure(removal, path);
        }
        assert!(dir.join("window.json").is_file());
    }

    #[test]
    fn a_folder_we_cannot_open_or_finish_listing_is_never_scheduled_for_deletion() {
        let dir = layout();
        let keep = [dir.join("core")];
        let mut removal = Removal::default();
        removal.remove_contents(&dir, &keep, Err::<fs::ReadDir, _>(denied()));
        check_inspection_failure(removal, &dir);

        let known = fs::read_dir(&*dir)
            .unwrap()
            .map(Result::unwrap)
            .find(|entry| entry.file_name() == "window.json")
            .unwrap();
        let mut removal = Removal::default();
        removal.remove_contents(&dir, &keep, Ok([Ok(known), Err(denied())].into_iter()));
        check_inspection_failure(removal, &dir);
        assert!(!dir.join("window.json").exists());
        assert!(dir.join("core/accounts/a.json").is_file());
        assert!(dir.join("startup.json").is_file());
    }

    #[test]
    fn a_failed_recursive_delete_is_not_retried_by_the_shell() {
        let dir = layout();
        let mut removal = Removal::default();
        removal.deletion_failed(&dir, &fs::symlink_metadata(&dir).unwrap(), denied());
        check_inspection_failure(removal, &dir);
        assert!(dir.join("core/accounts/a.json").is_file());
    }

    #[test]
    fn scheduling_a_known_file_cannot_hide_an_inspection_failure() {
        let dir = layout();
        let file = dir.join("window.json");
        let mut removal = Removal::default();
        removal.deletion_failed(
            &file,
            &fs::symlink_metadata(&file).unwrap(),
            io::Error::other("in use"),
        );
        removal.remove_entry(&dir, &[dir.join("core")], Err(denied()));
        let mut sent = Vec::new();
        let result = removal.data_step(true, |paths| {
            sent.extend_from_slice(paths);
            Ok(())
        });
        assert_eq!(sent, [file]);
        assert_eq!(result.outcome, Outcome::Failed);
        assert!(result.detail.contains("inspection denied"));
        assert!(dir.join("core/accounts/a.json").is_file());
    }

    #[test]
    fn a_folder_inside_another_root_is_not_listed_twice() {
        let dir = TestDir::new("removal-roots");
        let outer = dir.join("a");
        let inner = outer.join("b");
        fs::create_dir_all(&inner).unwrap();
        let roots = outermost(vec![
            inner.clone(),
            outer.clone(),
            outer.clone(),
            dir.join("c"),
        ]);
        assert_eq!(roots.len(), 2);
        assert!(roots.iter().any(|r| same(r, &outer)));
        assert!(roots.iter().any(|r| same(r, &dir.join("c"))));
    }

    #[test]
    fn a_folder_is_not_inside_one_with_a_longer_name() {
        let dir = TestDir::new("removal-inside");
        assert!(inside(&dir.join("app/x.exe"), &dir.join("app")));
        assert!(!inside(&dir.join("app2/x.exe"), &dir.join("app")));
        assert!(!inside(&dir.join("app"), &dir.join("app")));
    }

    #[test]
    fn a_file_where_a_kept_folder_should_be_is_left_for_inspection() {
        let dir = TestDir::new("removal-file");
        let root = dir.join("data");
        fs::write(&root, "unexpected").unwrap();
        let left = remove_tree(&root, &[root.join("core")]);
        assert_eq!(fs::read(&root).unwrap(), b"unexpected");
        assert_eq!(left.len(), 1);
        assert_eq!(left[0].0, root);
    }

    #[cfg(unix)]
    #[test]
    fn a_link_above_kept_data_stays_even_when_its_target_is_offline() {
        let dir = TestDir::new("removal-link");
        let root = dir.join("data");
        let target = dir.join("storage");
        std::os::unix::fs::symlink(&target, &root).unwrap();
        let keep = [root.join("core")];
        for online in [false, true] {
            if online {
                fs::create_dir_all(target.join("core")).unwrap();
                fs::write(target.join("window.json"), "do not follow").unwrap();
            }
            let left = remove_tree(&root, &keep);
            assert_eq!(fs::read_link(&root).unwrap(), target);
            assert_eq!(left.len(), 1);
            assert_eq!(left[0].0, root);
        }
        assert!(target.join("window.json").is_file());
    }

    #[cfg(unix)]
    #[test]
    fn a_link_is_removed_and_what_it_points_to_is_not_followed() {
        let dir = TestDir::new("removal-link");
        let outside = TestDir::new("removal-outside");
        fs::write(outside.join("keep.txt"), "not the app's").unwrap();
        let root = dir.join("data");
        fs::create_dir_all(&root).unwrap();
        std::os::unix::fs::symlink(&*outside, root.join("link")).unwrap();
        assert!(remove_tree(&root, &[]).is_empty());
        assert!(!root.exists());
        assert!(outside.join("keep.txt").is_file());
    }

    #[cfg(windows)]
    #[test]
    fn a_junction_is_removed_and_what_it_points_to_is_not_followed() {
        let dir = TestDir::new("removal-junction");
        let outside = TestDir::new("removal-outside");
        fs::write(outside.join("keep.txt"), "not the app's").unwrap();
        let root = dir.join("data");
        fs::create_dir_all(&root).unwrap();
        let made = std::process::Command::new("cmd.exe")
            .args(["/d", "/c", "mklink", "/J"])
            .arg(root.join("link"))
            .arg(&*outside)
            .output()
            .unwrap();
        assert!(made.status.success(), "{made:?}");
        assert!(remove_tree(&root, &[]).is_empty());
        assert!(!root.exists());
        assert!(outside.join("keep.txt").is_file());
    }

    #[test]
    fn a_read_only_file_is_removed_too() {
        let dir = TestDir::new("removal-readonly");
        let file = dir.join("locked.txt");
        fs::write(&file, "x").unwrap();
        let mut permissions = fs::metadata(&file).unwrap().permissions();
        permissions.set_readonly(true);
        fs::set_permissions(&file, permissions).unwrap();
        assert!(remove_tree(&file, &[]).is_empty());
        assert!(!file.exists());
    }

    #[test]
    fn the_webkit_folder_of_this_app_goes_and_its_neighbours_stay() {
        let home = TestDir::new("webkit-home");
        for file in [
            "Library/WebKit/dev.pluxy.desktop/WebsiteData/LocalStorage/x",
            "Library/WebKit/dev.pluxy.desktop/WebsiteDataStore/id/y",
            "Library/WebKit/dev.pluxy.desktop.other/WebsiteData/z",
            "Library/WebKit/com.example.app/WebsiteData/z",
        ] {
            let path = home.join(file);
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(path, "x").unwrap();
        }
        let roots = webkit_folders(true, Some(&*home), "dev.pluxy.desktop");
        assert_eq!(roots, vec![home.join("Library/WebKit/dev.pluxy.desktop")]);
        for root in &roots {
            assert!(remove_tree(root, &[]).is_empty());
        }
        assert!(!home.join("Library/WebKit/dev.pluxy.desktop").exists());
        assert!(home
            .join("Library/WebKit/dev.pluxy.desktop.other/WebsiteData/z")
            .exists());
        assert!(home
            .join("Library/WebKit/com.example.app/WebsiteData/z")
            .exists());
    }

    #[test]
    fn webkit_folders_are_only_named_on_macos_for_a_plain_identifier() {
        let dir = TestDir::new("webkit-names");
        let home: &Path = &dir;
        assert!(webkit_folders(false, Some(home), "dev.pluxy.desktop").is_empty());
        assert!(webkit_folders(true, None, "dev.pluxy.desktop").is_empty());
        assert!(webkit_folders(true, Some(Path::new("Library")), "dev.pluxy.desktop").is_empty());
        for identifier in ["", ".", "..", "../x", "a/b", r"a\b"] {
            assert!(
                webkit_folders(true, Some(home), identifier).is_empty(),
                "{identifier:?}"
            );
        }
    }

    #[test]
    fn the_plan_names_the_store_of_this_system() {
        let p = plan();
        if cfg!(windows) {
            assert_eq!(p.store, "Credential Manager");
        }
        assert_eq!(
            p.program,
            ProgramRemoval::ByHand,
            "a test binary has no uninstaller"
        );
    }
}
