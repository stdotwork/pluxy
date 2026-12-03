use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
#[cfg(unix)]
use std::fs::OpenOptions;
use std::fs::{self, File};
use std::io::{Read, Write};
#[cfg(unix)]
use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt, PermissionsExt};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};
use tauri::Manager;

const PAGE_PENDING_LIMIT: usize = 16;
const TRUSTED_PENDING_LIMIT: usize = 64;
const SETTINGS_VERSION: u32 = 1;
const LIFETIME: Duration = Duration::from_secs(60);
pub(crate) const SHOWN_LIFETIME: Duration = Duration::from_secs(10 * 60);
pub(crate) const WAIT: Duration =
    Duration::from_secs(LIFETIME.as_secs() + SHOWN_LIFETIME.as_secs() + 15);
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Package {
    pub id: String,
    pub source: String,
    pub digest: String,
    pub signer: String,
    pub contract: String,
    pub generation: u64,
}
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct SecretUse {
    pub reference: String,
    pub recipient: String,
    pub purpose: String,
}
#[derive(Clone, Debug)]
pub struct Launch {
    pub executable: PathBuf,
    pub argv: Vec<String>,
    pub cwd: PathBuf,
    pub program: Option<PathBuf>,
    pub opens: Option<(PathBuf, PathBuf)>,
    pub terminal_adapter: Package,
    pub adapter_program: Option<PathBuf>,
    pub environment_revision: String,
    pub environment_review: Vec<(String, Option<String>)>,
    pub secret_uses: Vec<SecretUse>,
}
#[derive(Clone, Debug)]
pub struct Action {
    pub what: String,
    pub chain: Vec<Package>,
    pub executor: Package,
    pub native_tool: bool,
    pub files: Vec<PathBuf>,
    pub launch: Option<Launch>,
    pub environment: Option<String>,
}
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
struct Metadata {
    dev: u64,
    ino: u64,
    size: u64,
    mtime: (i64, i64),
    ctime: (i64, i64),
    mode: u32,
}
impl Metadata {
    #[cfg(unix)]
    fn read(f: &File) -> Result<Self, String> {
        let m = f.metadata().map_err(|e| e.to_string())?;
        Ok(Self {
            dev: m.dev(),
            ino: m.ino(),
            size: m.size(),
            mtime: (m.mtime(), m.mtime_nsec()),
            ctime: (m.ctime(), m.ctime_nsec()),
            mode: m.mode(),
        })
    }
    #[cfg(windows)]
    fn read(f: &File) -> Result<Self, String> {
        let i = windows_files::info(f)?;
        Ok(Self {
            dev: i.dev,
            ino: i.ino,
            size: i.size,
            mtime: (i.mtime, 0),
            ctime: (i.ctime, 0),
            mode: i.attributes,
        })
    }
}

fn runnable(path: &Path, m: &Metadata) -> bool {
    #[cfg(unix)]
    {
        let _ = path;
        m.mode & 0o111 != 0
    }
    #[cfg(windows)]
    {
        let _ = m;
        windows_files::executable(path)
    }
}

fn identity(path: &Path) -> Result<(u64, u64), String> {
    #[cfg(unix)]
    {
        let m = fs::metadata(path).map_err(|e| e.to_string())?;
        Ok((m.dev(), m.ino()))
    }
    #[cfg(windows)]
    {
        let m = Metadata::read(&windows_files::open_any(path).map_err(|e| e.to_string())?)?;
        Ok((m.dev, m.ino))
    }
}
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
struct Target {
    selected: PathBuf,
    canonical: PathBuf,
    dev: u64,
    ino: u64,
}
struct OpenTarget {
    identity: Target,
    file: File,
}

fn hash_file(f: &mut File, m: &Metadata) -> Result<String, String> {
    let mut hash = Sha256::new();
    let mut b = [0u8; 65536];
    loop {
        let n = f.read(&mut b).map_err(|e| e.to_string())?;
        if n == 0 {
            break;
        }
        hash.update(&b[..n]);
    }
    if Metadata::read(f)? != *m {
        return Err("executable changed while hashing".into());
    }
    Ok(crate::artifact::hex(&hash.finalize()))
}

pub struct Hashed(PathBuf, Metadata, String);

impl Hashed {
    pub fn of(executable: &Path) -> Result<Hashed, String> {
        let mut e = OpenTarget::open(executable)?;
        if !e.file.metadata().map_err(|e| e.to_string())?.is_file() {
            return Err("executable is not a regular file".into());
        }
        let m = Metadata::read(&e.file)?;
        if !runnable(&e.identity.canonical, &m) {
            return Err("file is not executable".into());
        }
        let h = hash_file(&mut e.file, &m)?;
        Ok(Hashed(e.identity.canonical, m, h))
    }
}
impl OpenTarget {
    fn open(path: &Path) -> Result<Self, String> {
        if !path.is_absolute() {
            return Err("review requires an absolute path".into());
        }
        if path.to_str().is_none() {
            return Err("review requires UTF-8 paths".into());
        }
        let canonical = fs::canonicalize(path).map_err(|e| e.to_string())?;
        if canonical.to_str().is_none() {
            return Err("resolved review target requires a UTF-8 path".into());
        }
        #[cfg(unix)]
        let file = OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_NONBLOCK | libc::O_NOCTTY)
            .open(&canonical)
            .map_err(|e| e.to_string())?;
        #[cfg(windows)]
        let file = windows_files::open_any(&canonical).map_err(|e| e.to_string())?;
        let kind = file.metadata().map_err(|e| e.to_string())?;
        if !kind.is_file() && !kind.is_dir() {
            return Err("review target must be a regular file or directory".into());
        }
        let m = Metadata::read(&file)?;
        let t = Self {
            identity: Target {
                selected: path.into(),
                canonical,
                dev: m.dev,
                ino: m.ino,
            },
            file,
        };
        t.check()?;
        Ok(t)
    }
    fn check(&self) -> Result<(), String> {
        let canonical = fs::canonicalize(&self.identity.selected).map_err(|e| e.to_string())?;
        let now = identity(&canonical)?;
        let held = Metadata::read(&self.file)?;
        if canonical != self.identity.canonical
            || now != (self.identity.dev, self.identity.ino)
            || (held.dev, held.ino) != now
        {
            return Err("selected target changed; prepare and review again".into());
        }
        Ok(())
    }
}
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
struct ExactProgram {
    file: Target,
    metadata: Metadata,
    sha256: String,
}
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
struct ExactOpen {
    file: Target,
    metadata: Metadata,
    content_type: String,
    within: Target,
}
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
struct ExactLaunch {
    executable: Target,
    metadata: Metadata,
    sha256: String,
    argv: Vec<String>,
    cwd: Target,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    program: Option<ExactProgram>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    opens: Option<ExactOpen>,
    terminal_adapter: Package,
    environment_revision: String,
    environment_review: Vec<(String, Option<String>)>,
    secret_uses: Vec<SecretUse>,
}
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
struct ExactAction {
    what: String,
    chain: Vec<Package>,
    executor: Package,
    native_tool: bool,
    files: Vec<Target>,
    launch: Option<ExactLaunch>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    environment: Option<String>,
}
fn same_launch_recipe(a: &ExactAction, b: &ExactAction) -> bool {
    a.chain == b.chain
        && a.executor == b.executor
        && match (&a.launch, &b.launch) {
            (Some(a), Some(b)) => {
                a.executable.selected == b.executable.selected
                    && a.executable.canonical == b.executable.canonical
                    && a.argv == b.argv
                    && a.cwd == b.cwd
            }
            _ => false,
        }
}
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
#[allow(dead_code)]
enum Origin {
    Main,
    Tray,
    NativeUi,
    Page,
    Import,
}
impl Origin {
    fn untrusted(self) -> bool {
        matches!(self, Self::Page | Self::Import)
    }
}

pub struct Prepared {
    origin: Origin,
    own: bool,
    plain: bool,
    exact: ExactAction,
    files: Vec<OpenTarget>,
    executable: Option<OpenTarget>,
    cwd: Option<OpenTarget>,
    program: Option<OpenTarget>,
    opens: Option<(OpenTarget, OpenTarget)>,
    windowless: bool,
    confirm: &'static str,
    words: Option<Words>,
}
impl Prepared {
    pub(crate) fn set_words(&mut self, words: Words) {
        self.words = Some(words);
    }
    fn check(&self) -> Result<(), String> {
        for f in &self.files {
            f.check()?;
        }
        if let (Some((file, within)), Some(x)) = (
            &self.opens,
            self.exact.launch.as_ref().and_then(|l| l.opens.as_ref()),
        ) {
            open_rules(file, within, x)?;
        }
        if let (Some(e), Some(l)) = (&self.executable, &self.exact.launch) {
            e.check()?;
            if Metadata::read(&e.file)? != l.metadata {
                return Err("executable metadata changed; review again".into());
            }
        }
        if let (Some(p), Some(x)) = (
            &self.program,
            self.exact.launch.as_ref().and_then(|l| l.program.as_ref()),
        ) {
            p.check()?;
            if Metadata::read(&p.file)? != x.metadata {
                return Err("program metadata changed; review again".into());
            }
        }
        if let Some(c) = &self.cwd {
            c.check()?;
        }
        Ok(())
    }
    pub fn argv(&self) -> Option<&[String]> {
        self.exact.launch.as_ref().map(|l| l.argv.as_slice())
    }
    pub(crate) fn remember_text(&self) -> String {
        let secrets: Vec<String> = self
            .exact
            .launch
            .iter()
            .flat_map(|l| &l.secret_uses)
            .map(|s| format!("{} for {}'s {}", s.reference, s.recipient, s.purpose))
            .collect();
        if secrets.is_empty() {
            return "_Remember this exact executable, argv and cwd".into();
        }
        format!(
            "_Remember this exact executable, argv, cwd and secrets: {}",
            escape_format_characters(&secrets.join("; ")).replace('_', "__")
        )
    }
    pub fn environment_revision(&self) -> Option<&str> {
        self.exact
            .launch
            .as_ref()
            .map(|l| l.environment_revision.as_str())
    }
    pub(crate) fn notice(&self) -> String {
        let what = match &self.words {
            Some(w) => format!(
                "{}\n{}: {}",
                escape_lines(&w.text()),
                text::DETAILS,
                escape_format_characters(&self.exact.what)
            ),
            None if self.own || self.plain => escape_lines(&self.exact.what),
            None => escape_format_characters(&self.exact.what),
        };
        format!(
            "{}: {}\n{}: {what}",
            text::ASKED_BY,
            escape_format_characters(&self.exact.chain[0].id),
            text::WHAT
        )
    }
    #[cfg(test)]
    pub(crate) fn shown_text(&self) -> String {
        let view = self.view();
        match view.details_text() {
            Some(details) => format!("{}\n\n{}\n{details}", view.words(), text::DETAILS),
            None => view.words(),
        }
    }
    pub(crate) fn view(&self) -> View {
        view::build(self)
    }
    #[cfg(test)]
    pub(crate) fn unshown_facts(&self) -> Vec<String> {
        let shown = self.shown_text();
        let rows =
            (!self.own && !self.plain).then(|| view::rows_of(&self.exact, self.words.as_ref()));
        let operation = self.words.as_ref().filter(|w| w.request.is_some());
        let exact_lines: Vec<&str> = rows
            .as_ref()
            .and_then(|r| r.rows.iter().find(|(label, _)| *label == text::ROW_EXACT))
            .map(|(_, v)| v.lines().collect())
            .unwrap_or_default();
        view::leaves(&serde_json::to_value(&self.exact).unwrap())
            .into_iter()
            .filter(|(at, value)| {
                let escaped = escape_format_characters(value);
                if let (Some(w), "what") = (operation, at.as_str()) {
                    return !view::operation_shown(w, value, &shown);
                }
                let Some(r) = &rows else {
                    return !shown.contains(&escaped);
                };
                match r.claims.iter().find(|(p, _)| p == at) {
                    Some((_, Some(row))) => !r.rows[*row].1.contains(&escaped),
                    Some((_, None)) => !shown.contains(&escaped),
                    None => !exact_lines
                        .contains(&escape_format_characters(&format!("{at}: {value}")).as_str()),
                }
            })
            .map(|(at, value)| format!("{at}: {value}"))
            .collect()
    }
}
#[cfg(target_os = "linux")]
const OPEN_TYPES: &[&str] = &[
    "text/plain",
    "application/json",
    "application/x-ndjson",
    "application/jsonl",
    "text/markdown",
    "text/x-log",
];
#[cfg(target_os = "linux")]
const OPENERS: &[(&str, &[&str])] = &[("xdg-open", &[]), ("gio", &["open"])];
#[cfg(target_os = "linux")]
const OPENER_FOLDERS: &[&str] = &[
    "/usr/local/bin",
    "/usr/bin",
    "/bin",
    "/run/current-system/sw/bin",
];
/// More than GIO reads (its sniff length is the longest shared-mime-info magic).
#[cfg(target_os = "linux")]
const SNIFF: usize = 65536;

#[cfg(target_os = "linux")]
fn content_type(f: &OpenTarget) -> Result<String, String> {
    use std::os::unix::fs::FileExt;
    let mut b = vec![0u8; SNIFF];
    let mut n = 0;
    while n < b.len() {
        match f.file.read_at(&mut b[n..], n as u64) {
            Ok(0) => break,
            Ok(k) => n += k,
            Err(e) => return Err(e.to_string()),
        }
    }
    let name = f.identity.canonical.file_name().map(PathBuf::from);
    Ok(gtk::gio::content_type_guess(name, &b[..n]).0.to_string())
}
#[cfg(target_os = "linux")]
fn own(m: &fs::Metadata, what: &str) -> Result<(), String> {
    if m.uid() != unsafe { libc::geteuid() } || m.mode() & 0o022 != 0 {
        return Err(format!("{what} must be your own, writable by no one else"));
    }
    Ok(())
}
#[cfg(target_os = "linux")]
fn folders_own(file: &Path, within: &Path) -> Result<(), String> {
    for d in file.ancestors().skip(1) {
        let m = fs::symlink_metadata(d).map_err(|e| format!("{}: {e}", d.display()))?;
        if !m.is_dir() {
            return Err(format!("{} is no longer a folder", d.display()));
        }
        own(
            &m,
            &format!("the folder {} of the file a launch opens", d.display()),
        )?;
        if d == within {
            return Ok(());
        }
    }
    Err("the file a launch opens must be inside its within folder".into())
}
#[cfg(target_os = "linux")]
fn open_file_rules(f: &OpenTarget, w: &OpenTarget) -> Result<String, String> {
    let m = f.file.metadata().map_err(|e| e.to_string())?;
    if !m.is_file() {
        return Err("the file a launch opens must be a regular file".into());
    }
    if m.mode() & 0o111 != 0 {
        return Err("the file a launch opens must not be executable".into());
    }
    if !f.identity.canonical.starts_with(&w.identity.canonical) {
        return Err("the file a launch opens must be inside its within folder".into());
    }
    let desktop = |p: &Path| {
        p.extension()
            .is_some_and(|e| e.eq_ignore_ascii_case("desktop"))
    };
    if desktop(&f.identity.selected) || desktop(&f.identity.canonical) {
        return Err("a launch never opens a .desktop file".into());
    }
    own(&m, "the file a launch opens")?;
    own(
        &w.file.metadata().map_err(|e| e.to_string())?,
        "a launch's within folder",
    )?;
    folders_own(&f.identity.canonical, &w.identity.canonical)?;
    let t = content_type(f)?;
    if !OPEN_TYPES.contains(&t.as_str()) {
        return Err(format!(
            "the file a launch opens must be plain text, not {t}"
        ));
    }
    Ok(t)
}
#[cfg(target_os = "linux")]
fn within_home_rule(within: &Path, home: Option<&Path>) -> Result<(), String> {
    let Some(home) = home else {
        return Err(
            "the home folder could not be found, so a launch's within folder cannot be checked against it"
                .into(),
        );
    };
    if within == Path::new("/") || home.starts_with(within) {
        return Err(
            "a launch's within folder cannot be /, the home folder or a folder above it".into(),
        );
    }
    Ok(())
}
#[cfg(target_os = "linux")]
fn open_within(file: &Path, within: &Path) -> Result<(OpenTarget, OpenTarget, String), String> {
    let w = OpenTarget::open(within)?;
    if !w.file.metadata().map_err(|e| e.to_string())?.is_dir() {
        return Err("a launch's within folder is not a folder".into());
    }
    let home = std::env::home_dir().and_then(|h| fs::canonicalize(h).ok());
    within_home_rule(&w.identity.canonical, home.as_deref())?;
    let f = OpenTarget::open(file)?;
    let t = open_file_rules(&f, &w)?;
    if f.identity.selected != f.identity.canonical || w.identity.selected != w.identity.canonical {
        return Err(
            "a launch names the file it opens and its within folder by their resolved paths".into(),
        );
    }
    Ok((f, w, t))
}
fn open_rules(f: &OpenTarget, w: &OpenTarget, x: &ExactOpen) -> Result<(), String> {
    f.check()?;
    w.check()?;
    // On Windows, setting a folder's access list through `SetNamedSecurityInfo`, as `icacls` does,
    // also goes through what is inside the folder, and moves a file's change time there even when
    // its own permissions stay the same.
    if Metadata::read(&f.file)? != x.metadata {
        return Err("the file to open changed since it was confirmed; review again".into());
    }
    #[cfg(target_os = "linux")]
    let t = open_file_rules(f, w)?;
    #[cfg(not(target_os = "linux"))]
    let t = open_os::file_rules(f, w)?;
    if t != x.content_type {
        return Err("the file to open changed its type since it was confirmed".into());
    }
    Ok(())
}
#[cfg(target_os = "linux")]
fn open_shape(
    folders: &[PathBuf],
    executable: &Path,
    argv: &[String],
    cwd: &Path,
    program: Option<&PathBuf>,
    file: &Path,
) -> Result<(), String> {
    let flags = folders
        .iter()
        .flat_map(|d| {
            OPENERS
                .iter()
                .map(move |(name, flags)| (d.join(name), *flags))
        })
        .find(|(p, _)| fs::canonicalize(p).is_ok_and(|p| p == executable))
        .map(|(_, flags)| flags)
        .ok_or_else(|| {
            format!(
                "a launch that opens a file runs xdg-open or gio from {}, not {}",
                OPENER_FOLDERS.join(", "),
                executable.display()
            )
        })?;
    let mut want: Vec<String> = flags.iter().map(|f| f.to_string()).collect();
    want.push(file.to_string_lossy().into_owned());
    if argv != want.as_slice() {
        return Err(format!(
            "an open launch runs exactly {} {}",
            executable.display(),
            serde_json::to_string(&want).unwrap_or_default()
        ));
    }
    if Some(cwd) != file.parent() {
        return Err("an open launch runs in the folder of the file it opens".into());
    }
    if program.is_some() {
        return Err("an open launch runs no terminal program".into());
    }
    Ok(())
}
fn format_character(ch: char) -> bool {
    #[cfg(target_os = "linux")]
    {
        use gtk::glib::Unichar;
        ch.unicode_type() == gtk::glib::UnicodeType::Format
    }
    #[cfg(not(target_os = "linux"))]
    {
        crate::format_chars::is_format(ch)
    }
}
pub(crate) fn escape_format_characters(text: &str) -> String {
    let mut out = String::new();
    for ch in text.chars() {
        if ch.is_control() || matches!(ch, '\u{2028}' | '\u{2029}') || format_character(ch) {
            for unit in ch.encode_utf16(&mut [0; 2]).iter() {
                out.push_str(&format!("\\u{unit:04x}"));
            }
        } else {
            out.push(ch);
        }
    }
    out
}
fn escape_lines(text: &str) -> String {
    text.split('\n')
        .map(escape_format_characters)
        .collect::<Vec<_>>()
        .join("\n")
}
pub struct Authorized {
    pub prepared: Prepared,
    pub approval: Option<String>,
}
impl Authorized {
    /// In the child, clear FD_CLOEXEC before fexecve for #! scripts (otherwise Linux returns
    /// ENOENT). The interpreter sees /dev/fd/N as the script path.
    pub fn executable(&self) -> Option<&File> {
        self.prepared.executable.as_ref().map(|e| &e.file)
    }
    pub fn cwd(&self) -> Option<&File> {
        self.prepared.cwd.as_ref().map(|e| &e.file)
    }
    #[cfg_attr(not(windows), allow(dead_code))]
    pub(crate) fn windowless(&self) -> bool {
        self.prepared.windowless
    }
    #[cfg_attr(not(native_stack), allow(dead_code))]
    pub fn program(&self) -> Option<(&File, &Path)> {
        self.prepared
            .program
            .as_ref()
            .map(|p| (&p.file, p.identity.selected.as_path()))
    }
    #[cfg_attr(not(native_stack), allow(dead_code))]
    pub(crate) fn recheck(&self) -> Result<(), String> {
        self.prepared.check()
    }
}
struct Pending {
    prepared: Prepared,
    created: Instant,
    shown: Option<Instant>,
    page: bool,
    reviewed: bool,
}
impl Pending {
    fn new(prepared: Prepared, page: bool, reviewed: bool) -> Self {
        Self {
            prepared,
            created: Instant::now(),
            shown: None,
            page,
            reviewed,
        }
    }
    fn live(&self, now: Instant) -> bool {
        match self.shown {
            Some(shown) => now < shown + SHOWN_LIFETIME,
            None => now < self.created + LIFETIME,
        }
    }
}
struct Issued {
    action: String,
    expires: Instant,
    approval: Option<String>,
}
#[derive(Clone, Serialize, Deserialize)]
struct Approval {
    id: String,
    exact: ExactAction,
}
pub struct Gesture {
    created: Instant,
    #[cfg_attr(not(native_stack), allow(dead_code))]
    origin: Origin,
}
impl Gesture {
    #[cfg_attr(not(native_stack), allow(dead_code))]
    pub(crate) fn tray() -> Gesture {
        Gesture {
            created: Instant::now(),
            origin: Origin::Tray,
        }
    }
    #[cfg_attr(not(native_stack), allow(dead_code))]
    pub(crate) fn main_window() -> Gesture {
        Gesture {
            created: Instant::now(),
            origin: Origin::Main,
        }
    }
}
#[derive(Serialize, Deserialize)]
struct SettingsFile {
    version: u32,
    approvals: Vec<Approval>,
}
#[cfg(unix)]
fn private_file(file: &File) -> Result<(), String> {
    let m = file.metadata().map_err(|e| e.to_string())?;
    if !m.is_file() || m.uid() != unsafe { libc::geteuid() } || m.mode() & 0o022 != 0 {
        return Err(
            "settings must be a regular file owned by this user and not group/world-writable"
                .into(),
        );
    }
    #[cfg(target_os = "macos")]
    if crate::private_macos::has_entries(file).map_err(|e| e.to_string())? {
        return Err("settings must have no extended access list".into());
    }
    Ok(())
}
#[cfg(windows)]
fn private_file(file: &File) -> Result<(), String> {
    let m = file.metadata().map_err(|e| e.to_string())?;
    if !m.is_file() {
        return Err("settings must be a regular file".into());
    }
    windows_files::private(file, "settings").map_err(|e| {
        format!("settings must be owned by this user and writable by no one else: {e}")
    })
}
fn open_settings(path: &Path) -> std::io::Result<File> {
    #[cfg(unix)]
    {
        OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_NOCTTY)
            .open(path)
    }
    #[cfg(windows)]
    {
        windows_files::open_no_follow(path)
    }
}
fn create_private(tmp: &Path) -> std::io::Result<File> {
    #[cfg(unix)]
    {
        OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(tmp)
    }
    #[cfg(windows)]
    {
        crate::private_windows::create_new_private(tmp)
    }
}
fn refuse_settings_symlink(path: &Path) -> Result<(), String> {
    match fs::symlink_metadata(path) {
        Ok(m) if m.is_symlink() => Err("symlinked settings refused".into()),
        Ok(_) => Ok(()),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(()),
        Err(e) => Err(e.to_string()),
    }
}
#[cfg(unix)]
fn secure_parent(path: &Path, create: bool) -> Result<(), String> {
    let dir = path.parent().ok_or("settings has no parent")?;
    if create {
        fs::DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(dir)
            .map_err(|e| e.to_string())?;
    }
    let f = match OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_NOCTTY)
        .open(dir)
    {
        Ok(f) => f,
        Err(e) if !create && e.kind() == std::io::ErrorKind::NotFound => return Ok(()),
        Err(e) => return Err(format!("settings folder refused: {e}")),
    };
    let m = f.metadata().map_err(|e| e.to_string())?;
    if m.uid() != unsafe { libc::geteuid() } {
        return Err("settings folder is not owned by this user".into());
    }
    if m.mode() & 0o022 != 0 {
        f.set_permissions(fs::Permissions::from_mode(0o700))
            .map_err(|e| e.to_string())?;
    }
    #[cfg(target_os = "macos")]
    crate::private_macos::clear_entries(&f).map_err(|e| format!("settings folder: {e}"))?;
    Ok(())
}
#[cfg(windows)]
fn secure_parent(path: &Path, create: bool) -> Result<(), String> {
    let dir = path.parent().ok_or("settings has no parent")?;
    let made = if create {
        crate::private_windows::create_private_dir_all(dir)
    } else {
        match crate::private_windows::make_private_dir(dir) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(()),
            r => r,
        }
    };
    made.map_err(|e| format!("settings folder refused: {e}"))
}
fn load_settings(path: &Path) -> Result<Vec<Approval>, String> {
    secure_parent(path, false)?;
    refuse_settings_symlink(path)?;
    let mut f = match open_settings(path) {
        Ok(f) => f,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(Vec::new()),
        Err(e) => return Err(e.to_string()),
    };
    private_file(&f)?;
    let mut b = Vec::new();
    f.read_to_end(&mut b).map_err(|e| e.to_string())?;
    let settings: SettingsFile =
        serde_json::from_slice(&b).map_err(|e| format!("damaged or unsupported settings: {e}"))?;
    if settings.version != SETTINGS_VERSION {
        return Err("unsupported settings version".into());
    }
    Ok(settings.approvals)
}

pub struct Confirmations {
    settings: PathBuf,
    saving_warnings: HashMap<String, String>,
    pub(crate) startup_warning: Option<String>,
    persistence_blocked: bool,
    approvals: Vec<Approval>,
    cache: HashMap<PathBuf, (Metadata, String)>,
    pending: HashMap<String, Pending>,
    issued: HashMap<String, Issued>,
    last_page: HashMap<String, Instant>,
    pub(crate) showing: std::collections::HashSet<String>,
    pub(crate) results: HashMap<String, Result<Option<String>, String>>,
    #[cfg(target_os = "linux")]
    opener_folders: Vec<PathBuf>,
    #[cfg(test)]
    hashes: usize,
}
#[cfg(target_os = "linux")]
fn opener_folders() -> Vec<PathBuf> {
    #[allow(unused_mut)]
    let mut f: Vec<PathBuf> = OPENER_FOLDERS.iter().map(PathBuf::from).collect();
    #[cfg(feature = "native-test")]
    if let Some(d) = std::env::var_os("PLUXY_APP_TEST_OPENERS") {
        f.push(d.into());
    }
    f
}
impl Confirmations {
    pub fn open(settings: PathBuf) -> Result<Self, String> {
        let mut warning = None;
        let mut persistence_blocked = false;
        let approvals = match load_settings(&settings) {
            Ok(a) => a,
            Err(e) => {
                let safe = secure_parent(&settings, false).is_ok()
                    && open_settings(&settings)
                        .ok()
                        .is_some_and(|f| private_file(&f).is_ok());
                let preservation = if safe {
                    let time = std::time::SystemTime::now()
                        .duration_since(std::time::UNIX_EPOCH)
                        .unwrap_or_default()
                        .as_nanos();
                    let backup = settings.with_file_name(format!(
                        "{}.corrupt-{time}",
                        settings.file_name().unwrap_or_default().to_string_lossy()
                    ));
                    match fs::rename(&settings, &backup) {
                        Ok(()) => format!("Moved aside to {}.", backup.display()),
                        Err(error) => {
                            persistence_blocked = true;
                            format!(
                                "Could not preserve settings: {error}. Remembering is disabled."
                            )
                        }
                    }
                } else {
                    persistence_blocked = true;
                    "Unsafe or unreadable settings refused. Remembering is disabled.".into()
                };
                let message = escape_format_characters(&format!("Remembered launches were not loaded: {e}. {preservation} No remembered approvals are active."));
                eprintln!("pluxy-app: {message}");
                warning = Some(message);
                Vec::new()
            }
        };
        Ok(Self {
            settings,
            startup_warning: warning,
            saving_warnings: HashMap::new(),
            persistence_blocked,
            approvals,
            cache: HashMap::new(),
            pending: HashMap::new(),
            issued: HashMap::new(),
            last_page: HashMap::new(),
            showing: Default::default(),
            results: HashMap::new(),
            #[cfg(target_os = "linux")]
            opener_folders: opener_folders(),
            #[cfg(test)]
            hashes: 0,
        })
    }
    fn save(&self, approvals: &[Approval]) -> Result<(), String> {
        if self.persistence_blocked {
            return Err("unsafe settings refused; remembering is disabled".into());
        }
        let dir = self.settings.parent().ok_or("settings has no parent")?;
        secure_parent(&self.settings, true)?;
        refuse_settings_symlink(&self.settings)?;
        match open_settings(&self.settings) {
            Ok(f) => private_file(&f)?,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
            Err(e) => return Err(format!("settings refused: {e}")),
        }
        let tmp = dir.join(format!(".confirmation-{}", crate::managed::random_key()));
        let result = (|| {
            let mut f = create_private(&tmp).map_err(|e| e.to_string())?;
            #[cfg(windows)]
            private_file(&f)?;
            f.write_all(
                &serde_json::to_vec_pretty(&SettingsFile {
                    version: SETTINGS_VERSION,
                    approvals: approvals.to_vec(),
                })
                .map_err(|e| e.to_string())?,
            )
            .map_err(|e| e.to_string())?;
            f.sync_all().map_err(|e| e.to_string())?;
            fs::rename(&tmp, &self.settings).map_err(|e| e.to_string())
        })();
        let _ = fs::remove_file(tmp);
        result
    }
    pub fn prepare_page(&mut self, action: Action) -> Result<Prepared, String> {
        self.prepare(action, Origin::Page)
    }
    pub fn prepare_import(&mut self, action: Action) -> Result<Prepared, String> {
        self.prepare(action, Origin::Import)
    }
    pub(crate) fn prepare_app(
        &mut self,
        what: String,
        generation: u64,
    ) -> Result<Prepared, String> {
        let app = Package {
            id: "pluxy app".into(),
            source: "the app's window".into(),
            digest: String::new(),
            signer: String::new(),
            contract: "management API v0".into(),
            generation,
        };
        let mut p = self.prepare(
            Action {
                what,
                chain: vec![app.clone()],
                executor: app,
                native_tool: false,
                files: vec![],
                launch: None,
                environment: None,
            },
            Origin::Main,
        )?;
        p.own = true;
        Ok(p)
    }

    pub(crate) fn prepare_main(&mut self, action: Action) -> Result<Prepared, String> {
        self.prepare(action, Origin::Main)
    }
    pub(crate) fn prepare_plain(&mut self, action: Action) -> Result<Prepared, String> {
        let mut p = self.prepare(action, Origin::Main)?;
        p.plain = true;
        Ok(p)
    }
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub(crate) fn prepare_gestured(
        &mut self,
        action: Action,
        gesture: &Gesture,
    ) -> Result<Prepared, String> {
        self.prepare(action, gesture.origin)
    }
    fn prepare(&mut self, action: Action, origin: Origin) -> Result<Prepared, String> {
        if action.chain.is_empty() {
            return Err("action needs the whole requester chain".into());
        }
        let files = action
            .files
            .iter()
            .map(|p| OpenTarget::open(p))
            .collect::<Result<Vec<_>, _>>()?;
        let mut executable = None;
        let mut cwd = None;
        let mut program = None;
        let mut opens = None;
        #[allow(unused_mut)]
        let mut windowless = false;
        let launch = if let Some(l) = action.launch {
            let mut e = OpenTarget::open(&l.executable)?;
            if !e.file.metadata().map_err(|e| e.to_string())?.is_file() {
                return Err("executable is not a regular file".into());
            }
            let m = Metadata::read(&e.file)?;
            if !runnable(&e.identity.canonical, &m) {
                return Err("file is not executable".into());
            }
            let hash = if let Some((_, h)) = self
                .cache
                .get(&e.identity.canonical)
                .filter(|(cached, _)| *cached == m)
            {
                h.clone()
            } else {
                let h = hash_file(&mut e.file, &m)?;
                self.cache
                    .insert(e.identity.canonical.clone(), (m.clone(), h.clone()));
                #[cfg(test)]
                {
                    self.hashes += 1;
                }
                h
            };
            let c = OpenTarget::open(&l.cwd)?;
            if !c.file.metadata().map_err(|e| e.to_string())?.is_dir() {
                return Err("cwd is not a directory".into());
            }
            let exact_program = match &l.program {
                Some(path) => {
                    let (p, x) = self.open_executable(path)?;
                    program = Some(p);
                    Some(x)
                }
                None => None,
            };
            let exact_opens = match &l.opens {
                #[cfg(not(target_os = "linux"))]
                Some((file, within)) => {
                    let (f, w, content_type) = open_os::within(file, within)?;
                    open_os::shape(
                        &e.identity,
                        l.adapter_program.as_deref(),
                        &l.terminal_adapter.id,
                        &l.argv,
                        &c.identity.canonical,
                        l.program.as_ref(),
                        &f.identity.canonical,
                    )?;
                    let x = ExactOpen {
                        file: f.identity.clone(),
                        metadata: Metadata::read(&f.file)?,
                        content_type,
                        within: w.identity.clone(),
                    };
                    opens = Some((f, w));
                    Some(x)
                }
                #[cfg(target_os = "linux")]
                Some((file, within)) => {
                    let (f, w, content_type) = open_within(file, within)?;
                    open_shape(
                        &self.opener_folders,
                        &e.identity.canonical,
                        &l.argv,
                        &c.identity.canonical,
                        l.program.as_ref(),
                        &f.identity.canonical,
                    )?;
                    let x = ExactOpen {
                        file: f.identity.clone(),
                        metadata: Metadata::read(&f.file)?,
                        content_type,
                        within: w.identity.clone(),
                    };
                    opens = Some((f, w));
                    Some(x)
                }
                None => None,
            };
            #[cfg(windows)]
            {
                windowless = open_os::windowless(
                    &e.identity,
                    l.adapter_program.as_deref(),
                    &l.terminal_adapter.id,
                    &l.argv,
                );
            }
            let exact = ExactLaunch {
                executable: e.identity.clone(),
                metadata: m,
                sha256: hash,
                argv: l.argv,
                cwd: c.identity.clone(),
                program: exact_program,
                opens: exact_opens,
                terminal_adapter: l.terminal_adapter,
                environment_revision: l.environment_revision,
                environment_review: l.environment_review,
                secret_uses: l.secret_uses,
            };
            executable = Some(e);
            cwd = Some(c);
            Some(exact)
        } else {
            None
        };
        let p = Prepared {
            origin,
            own: false,
            plain: false,
            confirm: text::CONFIRM,
            words: None,
            exact: ExactAction {
                what: action.what,
                chain: action.chain,
                executor: action.executor,
                native_tool: action.native_tool,
                files: files.iter().map(|f| f.identity.clone()).collect(),
                launch,
                environment: action.environment,
            },
            files,
            executable,
            cwd,
            program,
            opens,
            windowless,
        };
        p.check()?;
        Ok(p)
    }
    fn open_executable(&mut self, path: &Path) -> Result<(OpenTarget, ExactProgram), String> {
        let mut e = OpenTarget::open(path)?;
        if !e.file.metadata().map_err(|e| e.to_string())?.is_file() {
            return Err("program is not a regular file".into());
        }
        let m = Metadata::read(&e.file)?;
        if !runnable(&e.identity.canonical, &m) {
            return Err("program is not executable".into());
        }
        let hash = match self
            .cache
            .get(&e.identity.canonical)
            .filter(|(cached, _)| *cached == m)
        {
            Some((_, h)) => h.clone(),
            None => {
                let h = hash_file(&mut e.file, &m)?;
                self.cache
                    .insert(e.identity.canonical.clone(), (m.clone(), h.clone()));
                h
            }
        };
        let x = ExactProgram {
            file: e.identity.clone(),
            metadata: m,
            sha256: hash,
        };
        Ok((e, x))
    }
    fn prune(&mut self) {
        let now = Instant::now();
        self.pending.retain(|_, p| p.live(now));
        self.saving_warnings
            .retain(|id, _| self.pending.contains_key(id));
        self.issued.retain(|_, t| t.expires > now);
    }
    pub fn room(&mut self, page: bool, package: &str) -> Result<(), String> {
        self.prune();
        if page {
            if self
                .last_page
                .get(package)
                .is_some_and(|t| t.elapsed() < Duration::from_secs(1))
            {
                return Err("one launch confirmation attempt per second".into());
            }
            if self
                .pending
                .values()
                .any(|p| p.page && p.prepared.exact.chain[0].id == package)
            {
                return Err("a launch confirmation is already pending for this package".into());
            }
        }
        let limit = if page {
            PAGE_PENDING_LIMIT
        } else {
            TRUSTED_PENDING_LIMIT
        };
        if self.pending.values().filter(|p| p.page == page).count() >= limit {
            return Err("too many pending confirmations".into());
        }
        Ok(())
    }

    pub fn warm(&mut self, h: Hashed) {
        self.cache.insert(h.0, (h.1, h.2));
    }

    pub fn withdraw(&mut self, id: &str) {
        self.pending.remove(id);
        self.saving_warnings.remove(id);
    }

    pub fn queue(&mut self, prepared: Prepared) -> Result<String, String> {
        self.prune();
        prepared.check()?;
        let package = &prepared.exact.chain[0].id;
        let page = prepared.origin.untrusted();
        if page {
            if self
                .last_page
                .get(package)
                .is_some_and(|t| t.elapsed() < Duration::from_secs(1))
            {
                return Err("one launch confirmation attempt per second".into());
            }
            self.last_page
                .retain(|_, t| t.elapsed() < Duration::from_secs(1));
            self.last_page.insert(package.clone(), Instant::now());
            if self
                .pending
                .values()
                .any(|p| p.page && p.prepared.exact.chain[0].id == *package)
            {
                return Err("a launch confirmation is already pending for this package".into());
            }
        }
        let limit = if page {
            PAGE_PENDING_LIMIT
        } else {
            TRUSTED_PENDING_LIMIT
        };
        if self.pending.values().filter(|p| p.page == page).count() >= limit {
            return Err("too many pending confirmations".into());
        }
        let id = crate::managed::random_key();
        self.pending
            .insert(id.clone(), Pending::new(prepared, page, false));
        Ok(id)
    }
    pub(crate) fn shown(&mut self, id: &str) {
        if let Some(p) = self.pending.get_mut(id) {
            p.shown.get_or_insert_with(Instant::now);
        }
    }
    pub(crate) fn review(&mut self, id: &str) -> Result<(View, bool), String> {
        self.prune();
        let p = self.pending.get(id).ok_or("no fresh prepared action")?;
        if p.reviewed {
            return Err("action was already confirmed".into());
        }
        p.prepared.check()?;
        Ok((
            p.prepared.view(),
            p.prepared.exact.launch.is_some() && !self.persistence_blocked,
        ))
    }
    fn finish(
        &mut self,
        id: &str,
        confirmed: bool,
        remember: bool,
    ) -> Result<Option<String>, String> {
        self.prune();
        let mut p = self
            .pending
            .remove(id)
            .ok_or("confirmation expired or revoked")?;
        if p.reviewed {
            return Err("action was already confirmed".into());
        }
        if !confirmed {
            return Ok(None);
        }
        p.prepared.check()?;
        let approval = if remember && p.prepared.exact.launch.is_some() {
            let approval_id = crate::managed::random_key();
            let mut approvals: Vec<_> = self
                .approvals
                .iter()
                .filter(|a| !same_launch_recipe(&a.exact, &p.prepared.exact))
                .cloned()
                .collect();
            approvals.push(Approval {
                id: approval_id.clone(),
                exact: p.prepared.exact.clone(),
            });
            let saved = self.save(&approvals);
            if let Err(e) = saved {
                let warning = escape_format_characters(&format!(
                    "Confirmed for this use only. Could not remember launch: {e}"
                ));
                eprintln!("pluxy-app: {warning}");
                self.saving_warnings.insert(id.to_string(), warning);
                None
            } else {
                self.approvals = approvals;
                self.issued.retain(|_, t| {
                    t.approval
                        .as_ref()
                        .is_none_or(|id| self.approvals.iter().any(|a| &a.id == id))
                });
                Some(approval_id)
            }
        } else {
            None
        };
        p.reviewed = true;
        p.created = Instant::now();
        p.shown = None;
        self.pending.insert(id.into(), p);
        Ok(Some(self.issue(id, approval)))
    }
    pub(crate) fn saving_warning(&self, id: &str) -> Option<&str> {
        self.saving_warnings.get(id).map(String::as_str)
    }
    fn issue(&mut self, action: &str, approval: Option<String>) -> String {
        let token = crate::managed::random_key();
        self.issued.insert(
            token.clone(),
            Issued {
                action: action.into(),
                expires: Instant::now() + LIFETIME,
                approval,
            },
        );
        token
    }
    pub fn remembered(&mut self, p: Prepared, gesture: Gesture) -> Result<String, Box<Prepared>> {
        self.prune();
        if p.origin.untrusted()
            || gesture.created.elapsed() >= Duration::from_secs(5)
            || self.pending.values().filter(|p| !p.page).count() >= TRUSTED_PENDING_LIMIT
            || p.check().is_err()
        {
            return Err(Box::new(p));
        }
        let Some(approval) = self
            .approvals
            .iter()
            .find(|a| a.exact == p.exact)
            .map(|a| a.id.clone())
        else {
            return Err(Box::new(p));
        };
        let id = crate::managed::random_key();
        self.pending
            .insert(id.clone(), Pending::new(p, false, true));
        Ok(self.issue(&id, Some(approval)))
    }
    pub fn consume(&mut self, id: &str, token: &str) -> Result<Authorized, String> {
        self.prune();
        let t = self
            .issued
            .remove(token)
            .ok_or("no fresh single-use token")?;
        if t.action != id {
            return Err("token belongs to another action".into());
        }
        if t.approval
            .as_ref()
            .is_some_and(|id| !self.approvals.iter().any(|a| &a.id == id))
        {
            return Err("approval revoked".into());
        }
        let p = self.pending.remove(id).ok_or("action expired or revoked")?;
        p.prepared.check()?;
        Ok(Authorized {
            prepared: p.prepared,
            approval: t.approval,
        })
    }
    pub fn take_result(&mut self, id: &str) -> Option<Result<Option<String>, String>> {
        self.results.remove(id)
    }
    pub fn token_action(&self, token: &str) -> Option<&str> {
        self.issued.get(token).map(|t| t.action.as_str())
    }
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub(crate) fn has_approval(&self, id: &str) -> bool {
        self.approvals.iter().any(|a| a.id == id)
    }
    pub fn revoke(&mut self, approval: &str) -> Result<(), String> {
        let approvals: Vec<_> = self
            .approvals
            .iter()
            .filter(|a| a.id != approval)
            .cloned()
            .collect();
        self.save(&approvals)?;
        self.approvals = approvals;
        self.issued
            .retain(|_, t| t.approval.as_deref() != Some(approval));
        Ok(())
    }
    pub fn invalidate(&mut self) {
        self.pending.clear();
        self.issued.clear();
        self.results.clear();
        self.saving_warnings.clear();
    }
}
pub(crate) mod text {
    pub(crate) const CONFIRM_TITLE: &str = "pluxy needs your OK";
    pub(crate) const SETTINGS_TITLE: &str = "pluxy remembered launches";
    pub(crate) const NOTICE_TITLE: &str = "pluxy notice";
    pub(crate) const DETAILS: &str = "Details";
    pub(crate) const GO_AHEAD: &str = "If you go ahead, it:";
    pub(crate) const GO_AHEAD_TITLE: &str = "Go ahead with this?";
    pub(crate) const RUNS_AS_YOU: &str = "Runs as you, with full access to your user account.";
    pub(crate) const RUNS_AS_PROGRAM: &str = "Runs as a program on this computer, as you. It could read your files, including pluxy's keys and every account's sign-in.";
    pub(crate) const UNVERIFIED: &str = "No one pluxy trusts has checked this add-on.";
    pub(crate) const ROW_ADD_ON: &str = "Add-on";
    pub(crate) const ROW_REQUEST: &str = "Request";
    pub(crate) const ROW_FROM: &str = "Installed from";
    pub(crate) const ROW_CHECKSUM: &str = "Checksum (SHA-256)";
    pub(crate) const ROW_SIGNED: &str = "Signed by";
    pub(crate) const ROW_PROGRAM: &str = "Program";
    pub(crate) const ROW_FILES: &str = "Files";
    pub(crate) const ROW_ASKED_BY: &str = "Asked by";
    pub(crate) const ROW_CAN_DO: &str = "What it can do";
    pub(crate) const ROW_USES: &str = "Uses";
    pub(crate) const ROW_JOBS: &str = "Jobs";
    pub(crate) const ROW_STARTS: &str = "Starts";
    pub(crate) const ROW_ITS_CHECKSUM: &str = "Its checksum (SHA-256)";
    pub(crate) const ROW_COMES_WITH: &str = "Comes with";
    pub(crate) const THIS_COPY: &str = "this copy of pluxy";
    pub(crate) const BUNDLED_SIGNER: &str = "none: it comes with this copy of pluxy";
    pub(crate) const ROW_EXACT: &str = "Exact action";
    pub(crate) const OPENS_SHOWN: &str =
        "Opens the file shown under Details, with the program shown there.";
    pub(crate) const ROW_ARGUMENTS: &str = "Arguments";
    pub(crate) const ROW_FOLDER: &str = "Folder";
    pub(crate) const ROW_RUNS_IN_IT: &str = "Runs in it";
    pub(crate) const ROW_OPENS: &str = "Opens";
    pub(crate) const ROW_THROUGH: &str = "Through";
    pub(crate) const ROW_ENVIRONMENT: &str = "Environment";
    pub(crate) const ROW_SECRETS: &str = "Secrets";
    pub(crate) const ROW_LIFETIME: &str = "Lifetime";
    pub(crate) const ROW_INPUT: &str = "Input";
    pub(crate) const ASKED_BY: &str = "Asked by";
    pub(crate) const WHAT: &str = "What";
    pub(crate) const RESULT: &str = "Result";
    pub(crate) const CANCEL: &str = "_Cancel";
    pub(crate) const CONFIRM: &str = "C_onfirm";
    pub(crate) const REPLACE_KEY: &str = "_Replace key";
    pub(crate) const SETTINGS_CLOSE: &str = "Close";
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub(crate) const NOTICE_CLOSE: &str = "_Close";
    pub(crate) const NO_LAUNCHES: &str = "No remembered launches.";
    pub(crate) const REVOKE: &str = "_Revoke remembered launch";
    pub(crate) const REVOKED: &str = "Revoked";
    pub(crate) const COULD_NOT_REVOKE: &str = "Could not revoke: ";

    #[cfg_attr(target_os = "linux", allow(dead_code))]
    pub(crate) fn plain(label: &str) -> String {
        let mut out = String::new();
        let mut chars = label.chars().peekable();
        while let Some(c) = chars.next() {
            if c == '_' {
                if chars.peek() == Some(&'_') {
                    chars.next();
                    out.push('_');
                }
                continue;
            }
            out.push(c);
        }
        out
    }

    #[cfg_attr(not(any(test, windows, target_os = "macos")), allow(dead_code))]
    fn fitted(label: &str, min: f64, per_char: f64, pad: f64) -> f64 {
        (plain(label).chars().count() as f64 * per_char + pad)
            .max(min)
            .ceil()
    }

    #[cfg_attr(not(any(test, windows)), allow(dead_code))]
    pub(crate) fn button_width_win(label: &str) -> f64 {
        fitted(label, 50.0, 4.5, 12.0)
    }

    #[cfg_attr(not(any(test, target_os = "macos")), allow(dead_code))]
    pub(crate) fn button_width_mac(label: &str) -> f64 {
        fitted(label, 110.0, 7.0, 28.0)
    }

    #[cfg_attr(not(windows), allow(dead_code))]
    pub(crate) fn win32(label: &str) -> String {
        let mut out = String::new();
        let mut chars = label.chars().peekable();
        while let Some(c) = chars.next() {
            match c {
                '&' => out.push_str("&&"),
                '_' if chars.peek() == Some(&'_') => {
                    chars.next();
                    out.push('_');
                }
                '_' => out.push('&'),
                c => out.push(c),
            }
        }
        out
    }

    #[cfg_attr(not(any(test, feature = "native-test")), allow(dead_code))]
    pub(crate) fn access_key(label: &str) -> Option<char> {
        let mut chars = label.chars().peekable();
        while let Some(c) = chars.next() {
            if c == '_' {
                match chars.next() {
                    Some('_') => continue,
                    Some(k) => return k.to_lowercase().next(),
                    None => return None,
                }
            }
        }
        None
    }

    #[cfg(test)]
    mod tests {
        #[test]
        fn a_long_button_label_gets_a_wider_button() {
            let trust = crate::key_entry::text::TRUST_OK;
            let shown = super::plain(trust).chars().count() as f64;
            assert_eq!(shown, 30.0);
            assert!(super::button_width_win(trust) >= shown * 4.0 + 12.0);
            assert!(super::button_width_mac(trust) >= shown * 7.0 + 12.0);
            for short in [
                super::CANCEL,
                super::CONFIRM,
                super::SETTINGS_CLOSE,
                crate::key_entry::text::OK,
                crate::key_entry::text::COPY,
            ] {
                assert_eq!(super::button_width_win(short), 50.0, "{short}");
                assert_eq!(super::button_width_mac(short), 110.0, "{short}");
            }
        }

        #[test]
        fn labels_render_for_each_toolkit() {
            assert_eq!(super::plain("C_onfirm"), "Confirm");
            assert_eq!(super::win32("C_onfirm"), "C&onfirm");
            assert_eq!(super::access_key("C_onfirm"), Some('o'));
            assert_eq!(super::plain(super::REPLACE_KEY), "Replace key");
            assert_eq!(super::win32(super::REPLACE_KEY), "&Replace key");
            assert_eq!(super::access_key(super::REPLACE_KEY), Some('r'));
            let secrets = "_Remember this exact executable, argv, cwd and secrets: a__b & c";
            assert_eq!(
                super::plain(secrets),
                "Remember this exact executable, argv, cwd and secrets: a_b & c"
            );
            assert_eq!(
                super::win32(secrets),
                "&Remember this exact executable, argv, cwd and secrets: a_b && c"
            );
            assert_eq!(super::access_key(secrets), Some('r'));
            assert_eq!(super::access_key("Close"), None);
        }
    }
}

pub(crate) struct Review {
    pub view: View,
    pub remember: Option<String>,
    pub summary: String,
    pub page: bool,
    pub quiet: bool,
    pub confirm: &'static str,
}

pub(crate) fn begin(app: &tauri::AppHandle, id: &str) -> Result<Review, String> {
    let st = app.state::<crate::App>();
    let mut c = st.confirmations.lock().unwrap();
    let (view, launch) = c.review(id)?;
    if !c.showing.insert(id.to_string()) {
        return Err("confirmation already showing".into());
    }
    c.shown(id);
    let pending = c.pending.get(id).unwrap();
    Ok(Review {
        view,
        remember: (launch && !pending.page).then(|| pending.prepared.remember_text()),
        summary: pending.prepared.notice(),
        page: pending.page,
        quiet: pending.prepared.own || !pending.page,
        confirm: pending.prepared.confirm,
    })
}

pub(crate) fn respond(
    app: &tauri::AppHandle,
    id: &str,
    confirmed: bool,
    remember: bool,
    summary: &str,
    quiet: bool,
) {
    let st = app.state::<crate::App>();
    let mut c = st.confirmations.lock().unwrap();
    let result = c.finish(id, confirmed, remember);
    c.showing.remove(id);
    let outcome = match &result {
        Ok(Some(_)) => "confirmed",
        Ok(None) => "cancelled",
        Err(_) => "expired, changed or revoked",
    };
    let mut text = format!("{summary}\n{}: {outcome}", text::RESULT);
    let warning = c.saving_warning(id).map(String::from);
    if let Some(warning) = &warning {
        text.push_str(&format!("\n{warning}"));
    }
    if c.results.len() >= 64 {
        c.results.clear();
    }
    c.results.insert(id.to_string(), result);
    drop(c);
    if !quiet || warning.is_some() {
        notice(app, text);
    }
}

pub(crate) fn withdrawn(app: &tauri::AppHandle, id: &str) -> bool {
    !app.state::<crate::App>()
        .confirmations
        .lock()
        .unwrap()
        .pending
        .contains_key(id)
}

fn approval_text(a: &Approval) -> String {
    view::remembered(&a.exact)
}

#[cfg_attr(target_os = "linux", allow(dead_code))]
pub(crate) fn remembered_list(app: &tauri::AppHandle) -> Vec<(String, String)> {
    let approvals = app
        .state::<crate::App>()
        .confirmations
        .lock()
        .unwrap()
        .approvals
        .clone();
    approvals
        .iter()
        .rev()
        .map(|a| (a.id.clone(), approval_text(a)))
        .collect()
}

pub(crate) fn revoke_approval(app: &tauri::AppHandle, id: &str) -> Result<(), String> {
    app.state::<crate::App>()
        .confirmations
        .lock()
        .unwrap()
        .revoke(id)?;
    #[cfg(native_stack)]
    crate::launcher::refresh_tray(app);
    Ok(())
}

pub(crate) fn confirm_app(
    app: &tauri::AppHandle,
    what: String,
    generation: u64,
) -> Result<bool, String> {
    confirm_app_as(app, what, generation, text::CONFIRM)
}

pub(crate) fn confirm_app_as(
    app: &tauri::AppHandle,
    what: String,
    generation: u64,
    confirm: &'static str,
) -> Result<bool, String> {
    let id = {
        let st = app.state::<crate::App>();
        let mut c = st.confirmations.lock().unwrap();
        let mut prepared = c.prepare_app(what, generation)?;
        prepared.confirm = confirm;
        c.queue(prepared)?
    };
    let st = app.state::<crate::App>();
    if let Err(e) = request(app, id.clone()) {
        st.confirmations.lock().unwrap().withdraw(&id);
        return Err(e);
    }
    wait_app(&st.confirmations, &id, Instant::now() + WAIT)
}

fn wait_app(
    confirmations: &std::sync::Mutex<Confirmations>,
    id: &str,
    deadline: Instant,
) -> Result<bool, String> {
    loop {
        let mut c = confirmations.lock().unwrap();
        match c.take_result(id) {
            Some(Ok(Some(token))) => {
                c.consume(id, &token)?;
                return Ok(true);
            }
            Some(Ok(None)) => return Ok(false),
            Some(Err(e)) => return Err(e),
            None if Instant::now() > deadline => {
                c.withdraw(id);
                return Err("the confirmation did not finish".into());
            }
            None => {}
        }
        drop(c);
        std::thread::sleep(Duration::from_millis(50));
    }
}

pub fn page_start(app: &tauri::AppHandle, prepared: Prepared) -> Result<String, String> {
    if prepared.origin != Origin::Page {
        return Err("page Start requires a page-origin preparation".into());
    }
    let review = prepared.notice();
    let result = app
        .state::<crate::App>()
        .confirmations
        .lock()
        .unwrap()
        .queue(prepared);
    let outcome = match &result {
        Ok(_) => "waiting for you to confirm".to_string(),
        Err(e) => e.clone(),
    };
    notice(app, format!("{review}\n{}: {outcome}", text::RESULT));
    let id = result?;
    request(app, id.clone())?;
    Ok(id)
}

#[cfg(not(target_os = "linux"))]
#[path = "confirmation_open.rs"]
mod open_os;
#[cfg(windows)]
#[path = "confirmation_windows.rs"]
mod windows_files;

#[cfg(target_os = "linux")]
#[path = "confirmation_ui.rs"]
mod ui;
#[cfg(windows)]
#[path = "confirmation_ui_windows.rs"]
mod ui;
#[cfg(target_os = "macos")]
#[path = "confirmation_ui_macos.rs"]
mod ui;
pub(crate) use ui::{notice, notice as ui_notice, request, settings};

#[path = "confirmation_view.rs"]
mod view;
pub(crate) use view::{
    add_on_says, fits_in_words, input_lines, operation_what, Callout, Tone, View, Words,
};

#[cfg(test)]
#[path = "confirmation_tests.rs"]
mod tests;

#[cfg(feature = "native-test")]
#[path = "confirmation_native.rs"]
pub(crate) mod native;
