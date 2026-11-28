use crate::environments::Instance;
use base64::Engine;
use serde::{Deserialize, Serialize};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::{HashMap, VecDeque};
#[cfg(unix)]
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::{Mutex, MutexGuard};

const VERSION: u32 = 1;
const MAX_SECRETS: usize = 64;
const MAX_LABEL: usize = 64;
const MIN_VALUE: usize = 8;
const MAX_VALUE: usize = 4096;
const MAX_IMAGE: usize = 512 << 10;
const MAX_BACKUPS: usize = 256;
const MAX_INTENT: usize = 16 << 10;
const KEEP_ENDED: usize = 32;
const KEEP_REFS: usize = 256;
pub const REDACTED: &str = "[redacted]";

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Refused {
    pub code: &'static str,
    pub message: String,
}

fn refused(code: &'static str, message: impl Into<String>) -> Refused {
    Refused {
        code,
        message: message.into(),
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Holder {
    pub id: String,
    pub sha256: String,
    pub generation: u64,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct CoreTarget {
    pub mode: crate::conn::Mode,
    pub origin: String,
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct ClientKey {
    pub core: CoreTarget,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub key_id: Option<String>,
    pub masked: String,
    pub client: String,
}

#[derive(Clone, Serialize, Deserialize)]
struct Secret {
    id: String,
    label: String,
    created: u64,
    value: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    client_key: Option<ClientKey>,
}

#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
pub struct SecretView {
    pub id: String,
    pub label: String,
    pub created: u64,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub client_key: Option<ClientKey>,
}

#[derive(Serialize, Deserialize)]
struct SecretsFile {
    version: u32,
    secrets: Vec<Secret>,
}

struct Reference {
    secret: String,
    holder: Holder,
    call: u64,
    live: bool,
}

#[derive(Clone, Serialize, Deserialize)]
struct Backup {
    id: String,
    label: String,
    size: u64,
    created: u64,
}

#[derive(Clone, Serialize, Deserialize)]
struct Journal {
    id: String,
    op: String,
    generation: u64,
    began: u64,
    intent: Value,
    outcome: Option<String>,
    ended: Option<u64>,
    reconciled: bool,
}

#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
pub struct JournalView {
    pub id: String,
    pub op: String,
    pub generation: u64,
    pub began: u64,
    pub outcome: Option<String>,
    pub ended: Option<u64>,
    pub reconciled: bool,
}

#[derive(Default, Serialize, Deserialize)]
struct PackageFile {
    version: u32,
    id: String,
    backups: Vec<Backup>,
    journals: Vec<Journal>,
}

#[derive(Default)]
struct State {
    secrets: Vec<Secret>,
    refs: HashMap<String, Reference>,
    ended: VecDeque<String>,
    removed: Vec<String>,
    calls: u64,
}

pub struct Vault {
    dir: PathBuf,
    state: Mutex<State>,
    broken: Option<String>,
}

fn now() -> u64 {
    std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .map(|d| d.as_millis() as u64)
        .unwrap_or(0)
}

fn opaque(prefix: &str) -> String {
    format!("{prefix}-{}", &crate::managed::random_key()[..32])
}

fn is_opaque(prefix: &str, id: &str) -> bool {
    id.strip_prefix(prefix)
        .and_then(|r| r.strip_prefix('-'))
        .is_some_and(|h| h.len() == 32 && h.bytes().all(|b| b.is_ascii_hexdigit()))
}

fn printable(s: &str) -> bool {
    !s.chars().any(char::is_control)
}

#[cfg_attr(not(native_stack), allow(dead_code))]
pub fn folder<R: tauri::Runtime>(app: &impl tauri::Manager<R>) -> tauri::Result<PathBuf> {
    #[cfg(windows)]
    let dir = app.path().app_local_data_dir()?;
    #[cfg(not(windows))]
    let dir = app.path().app_data_dir()?;
    Ok(dir.join("vault"))
}

fn check_name(name: &str) -> Result<(), String> {
    let refused = name.is_empty()
        || name.contains(['/', '\0'])
        || name == "."
        || name == ".."
        || (cfg!(windows) && windows_refuses(name));
    if refused {
        return Err(format!("{name:?} is not a vault file name"));
    }
    Ok(())
}

pub(crate) fn windows_refuses(name: &str) -> bool {
    windows_device(name)
        || name.ends_with(['.', ' '])
        || name
            .chars()
            .any(|c| c < ' ' || matches!(c, '\\' | ':' | '<' | '>' | '"' | '|' | '?' | '*'))
}

/// A device's name on Windows, where a path naming it opens the device, in any folder: `CON`,
/// `PRN`, `AUX`, `NUL`, `COM1` to `COM9` and `LPT1` to `LPT9` (the digit also `¹`, `²` or `³`),
/// in any case, alone or followed by an extension (`NUL.txt` is `NUL`). Windows drops trailing
/// spaces as it reads a path.
pub(crate) fn windows_device(name: &str) -> bool {
    let stem = name
        .split('.')
        .next()
        .unwrap_or("")
        .trim_end_matches(' ')
        .to_ascii_uppercase();
    if matches!(stem.as_str(), "CON" | "PRN" | "AUX" | "NUL") {
        return true;
    }
    let Some(digit) = stem
        .strip_prefix("COM")
        .or_else(|| stem.strip_prefix("LPT"))
    else {
        return false;
    };
    let mut digit = digit.chars();
    matches!(
        (digit.next(), digit.next()),
        (Some('1'..='9' | '¹' | '²' | '³'), None)
    )
}

#[cfg(windows)]
#[path = "vault_windows.rs"]
mod folder_windows;
#[cfg(windows)]
use folder_windows::Folder;
#[cfg(windows)]
pub(crate) use folder_windows::{at, delete, entries};

#[cfg(unix)]
struct Folder(fs::File);

#[cfg(unix)]
fn os_err(what: &str) -> String {
    format!("{what}: {}", std::io::Error::last_os_error())
}

#[cfg(unix)]
fn c_name(name: &str) -> Result<std::ffi::CString, String> {
    check_name(name)?;
    std::ffi::CString::new(name).map_err(|e| e.to_string())
}

/// macOS's full flush (`F_FULLFSYNC`, what `sync_all` asks for there) fails on a file system
/// without it; there it falls back to `fsync`, as SQLite does.
#[cfg(unix)]
pub(crate) fn sync_folder(f: &fs::File) -> std::io::Result<()> {
    let done = f.sync_all();
    #[cfg(target_os = "macos")]
    if done.is_err() {
        use std::os::fd::AsRawFd;
        if unsafe { libc::fsync(f.as_raw_fd()) } == 0 {
            return Ok(());
        }
    }
    done
}

#[cfg(unix)]
fn clear_errno() {
    #[cfg(target_os = "linux")]
    unsafe {
        *libc::__errno_location() = 0
    };
    #[cfg(target_os = "macos")]
    unsafe {
        *libc::__error() = 0
    };
}

#[cfg_attr(not(native_stack), allow(dead_code))]
pub(crate) fn tool_data_dir(root: &Path, id: &str) -> Result<PathBuf, String> {
    let part = |s: &str| {
        !s.is_empty()
            && !s.starts_with('.')
            && s.bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b"-_.".contains(&b))
    };
    let (publisher, name) = id
        .split_once('/')
        .filter(|(p, n)| part(p) && part(n))
        .ok_or_else(|| format!("{id:?} is not a package ID"))?;
    let missing = || format!("{}: could not be made", root.display());
    let tools = Folder::root(root, true)?.ok_or_else(missing)?;
    let publisher_dir = tools.folder(publisher, true)?.ok_or_else(missing)?;
    publisher_dir.folder(name, true)?.ok_or_else(missing)?;
    Ok(root.join(publisher).join(name))
}

#[cfg(unix)]
impl Folder {
    fn checked(f: fs::File, what: &str) -> Result<Folder, String> {
        use std::os::unix::fs::{MetadataExt, PermissionsExt};
        let m = f.metadata().map_err(|e| format!("{what}: {e}"))?;
        if !m.is_dir() || m.uid() != unsafe { libc::geteuid() } {
            return Err(format!("{what} is not a folder of this user's"));
        }
        if m.mode() & 0o077 != 0 {
            f.set_permissions(fs::Permissions::from_mode(0o700))
                .map_err(|e| format!("{what}: {e}"))?;
        }
        #[cfg(target_os = "macos")]
        crate::private_macos::clear_entries(&f).map_err(|e| format!("{what}: {e}"))?;
        Ok(Folder(f))
    }

    fn root(path: &Path, create: bool) -> Result<Option<Folder>, String> {
        use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt};
        let what = path.display().to_string();
        if create {
            if let Some(parent) = path.parent() {
                fs::create_dir_all(parent).map_err(|e| format!("{}: {e}", parent.display()))?;
            }
            match fs::DirBuilder::new().mode(0o700).create(path) {
                Err(e) if e.kind() != std::io::ErrorKind::AlreadyExists => {
                    return Err(format!("{what}: {e}"))
                }
                _ => {}
            }
        }
        match fs::OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC)
            .open(path)
        {
            Ok(f) => Folder::checked(f, &what).map(Some),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound && !create => Ok(None),
            Err(e) => Err(format!("{what}: {e}")),
        }
    }

    fn fd(&self) -> i32 {
        use std::os::fd::AsRawFd;
        self.0.as_raw_fd()
    }

    fn folder(&self, name: &str, create: bool) -> Result<Option<Folder>, String> {
        use std::os::fd::FromRawFd;
        let c = c_name(name)?;
        if create && unsafe { libc::mkdirat(self.fd(), c.as_ptr(), 0o700) } != 0 {
            let e = std::io::Error::last_os_error();
            if e.kind() != std::io::ErrorKind::AlreadyExists {
                return Err(format!("{name}: {e}"));
            }
        }
        let fd = unsafe {
            libc::openat(
                self.fd(),
                c.as_ptr(),
                libc::O_RDONLY | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC,
            )
        };
        if fd < 0 {
            let e = std::io::Error::last_os_error();
            if e.kind() == std::io::ErrorKind::NotFound && !create {
                return Ok(None);
            }
            return Err(format!("{name}: {e}"));
        }
        Folder::checked(unsafe { fs::File::from_raw_fd(fd) }, name).map(Some)
    }

    fn read(&self, name: &str) -> Result<Option<Vec<u8>>, String> {
        use std::io::Read;
        use std::os::fd::FromRawFd;
        use std::os::unix::fs::MetadataExt;
        let c = c_name(name)?;
        let fd = unsafe {
            libc::openat(
                self.fd(),
                c.as_ptr(),
                libc::O_RDONLY
                    | libc::O_NOFOLLOW
                    | libc::O_NONBLOCK
                    | libc::O_NOCTTY
                    | libc::O_CLOEXEC,
            )
        };
        if fd < 0 {
            let e = std::io::Error::last_os_error();
            if e.kind() == std::io::ErrorKind::NotFound {
                return Ok(None);
            }
            return Err(format!("{name}: {e}"));
        }
        let mut f = unsafe { fs::File::from_raw_fd(fd) };
        let m = f.metadata().map_err(|e| e.to_string())?;
        #[cfg(target_os = "macos")]
        let listed = crate::private_macos::has_entries(&f).map_err(|e| format!("{name}: {e}"))?;
        #[cfg(not(target_os = "macos"))]
        let listed = false;
        if !m.is_file() || m.uid() != unsafe { libc::geteuid() } || m.mode() & 0o077 != 0 || listed
        {
            return Err(format!(
                "{name} must be a file of this user's that no one else may read"
            ));
        }
        let mut b = Vec::new();
        f.read_to_end(&mut b).map_err(|e| e.to_string())?;
        Ok(Some(b))
    }

    fn write(&self, name: &str, b: &[u8]) -> Result<(), String> {
        use std::io::Write;
        use std::os::fd::FromRawFd;
        let c = c_name(name)?;
        let tmp = c_name(&format!(
            ".{name}.{}.tmp",
            &crate::managed::random_key()[..16]
        ))?;
        let fd = unsafe {
            libc::openat(
                self.fd(),
                tmp.as_ptr(),
                libc::O_WRONLY | libc::O_CREAT | libc::O_EXCL | libc::O_NOFOLLOW | libc::O_CLOEXEC,
                0o600 as libc::c_uint,
            )
        };
        if fd < 0 {
            return Err(os_err(name));
        }
        let mut f = unsafe { fs::File::from_raw_fd(fd) };
        let done = f
            .write_all(b)
            .and_then(|_| f.sync_all())
            .map_err(|e| format!("{name}: {e}"))
            .and_then(|_| {
                if unsafe { libc::renameat(self.fd(), tmp.as_ptr(), self.fd(), c.as_ptr()) } != 0 {
                    return Err(os_err(name));
                }
                sync_folder(&self.0).map_err(|e| format!("{name}: {e}"))
            });
        if done.is_err() {
            unsafe { libc::unlinkat(self.fd(), tmp.as_ptr(), 0) };
        }
        done
    }

    fn remove(&self, name: &str) -> Result<(), String> {
        let c = c_name(name)?;
        if unsafe { libc::unlinkat(self.fd(), c.as_ptr(), 0) } != 0 {
            let e = std::io::Error::last_os_error();
            if e.kind() != std::io::ErrorKind::NotFound {
                return Err(format!("{name}: {e}"));
            }
        }
        Ok(())
    }

    fn names(&self) -> Result<Vec<String>, String> {
        let fd = unsafe { libc::fcntl(self.fd(), libc::F_DUPFD_CLOEXEC, 0) };
        if fd < 0 {
            return Err(os_err("the vault folder"));
        }
        let dir = unsafe { libc::fdopendir(fd) };
        if dir.is_null() {
            let e = os_err("the vault folder");
            unsafe { libc::close(fd) };
            return Err(e);
        }
        // The copy shares the folder's read position: list from the start.
        unsafe { libc::rewinddir(dir) };
        let mut out = Vec::new();
        let done = loop {
            clear_errno();
            let e = unsafe { libc::readdir(dir) };
            if e.is_null() {
                let err = std::io::Error::last_os_error();
                break match err.raw_os_error() {
                    Some(0) | None => Ok(out),
                    _ => Err(format!("the vault folder: {err}")),
                };
            }
            let name = unsafe { std::ffi::CStr::from_ptr((*e).d_name.as_ptr()) };
            if let Ok(n) = name.to_str() {
                if n != "." && n != ".." {
                    out.push(n.to_string());
                }
            }
        };
        unsafe { libc::closedir(dir) };
        done
    }
}

impl Vault {
    pub fn open(dir: PathBuf) -> Vault {
        let read = || -> Result<Vec<Secret>, String> {
            let Some(root) = Folder::root(&dir, false)? else {
                return Ok(Vec::new());
            };
            match root.read("secrets.json")? {
                None => Ok(Vec::new()),
                Some(b) => {
                    let f: SecretsFile = serde_json::from_slice(&b)
                        .map_err(|e| format!("the vault's secrets are damaged: {e}"))?;
                    if f.version != VERSION {
                        return Err(format!("the vault's secrets have version {}", f.version));
                    }
                    Ok(f.secrets)
                }
            }
        };
        let (secrets, broken) = match read() {
            Ok(s) => (s, None),
            Err(e) => (Vec::new(), Some(e)),
        };
        Vault {
            dir,
            state: Mutex::new(State {
                secrets,
                ..Default::default()
            }),
            broken,
        }
    }

    pub fn broken(&self) -> Option<&str> {
        self.broken.as_deref()
    }

    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap()
    }

    fn save_secrets(&self, secrets: &[Secret]) -> Result<(), String> {
        if let Some(why) = &self.broken {
            return Err(why.clone());
        }
        let root = Folder::root(&self.dir, true)?.expect("a vault folder made");
        let b = serde_json::to_vec(&json!({"version": VERSION, "secrets": secrets}))
            .map_err(|e| e.to_string())?;
        root.write("secrets.json", &b)
    }

    pub fn check_label(label: &str) -> Result<(), String> {
        if label.trim().is_empty() || label.chars().count() > MAX_LABEL || !printable(label) {
            return Err(format!(
                "a secret's label is 1 to {MAX_LABEL} printable characters"
            ));
        }
        Ok(())
    }

    pub fn can_add(&self) -> Result<(), String> {
        if let Some(why) = &self.broken {
            return Err(why.clone());
        }
        if self.lock().secrets.len() >= MAX_SECRETS {
            return Err(format!("the vault keeps at most {MAX_SECRETS} secrets"));
        }
        Ok(())
    }

    pub fn add_secret(&self, label: &str, value: &str) -> Result<String, String> {
        self.add(label, value, None)
    }

    pub fn add_client_key(
        &self,
        label: &str,
        value: &str,
        client_key: ClientKey,
    ) -> Result<String, String> {
        self.add(label, value, Some(client_key))
    }

    fn add(
        &self,
        label: &str,
        value: &str,
        client_key: Option<ClientKey>,
    ) -> Result<String, String> {
        Vault::check_label(label)?;
        if value.len() < MIN_VALUE || value.len() > MAX_VALUE || !printable(value) {
            return Err(format!(
                "a secret is {MIN_VALUE} to {MAX_VALUE} bytes of printable characters"
            ));
        }
        let mut st = self.lock();
        if st.secrets.len() >= MAX_SECRETS {
            return Err(format!("the vault keeps at most {MAX_SECRETS} secrets"));
        }
        let mut secrets = st.secrets.clone();
        let id = opaque("s");
        secrets.push(Secret {
            id: id.clone(),
            label: label.into(),
            created: now(),
            value: value.into(),
            client_key,
        });
        self.save_secrets(&secrets)?;
        st.secrets = secrets;
        Ok(id)
    }

    pub fn remove_secret(&self, id: &str) -> Result<(), String> {
        let mut st = self.lock();
        let secrets: Vec<Secret> = st.secrets.iter().filter(|s| s.id != id).cloned().collect();
        if secrets.len() == st.secrets.len() {
            return Err(format!("the vault has no secret {id}"));
        }
        self.save_secrets(&secrets)?;
        let gone = st
            .secrets
            .iter()
            .find(|s| s.id == id)
            .map(|s| s.value.clone());
        st.removed.extend(gone);
        st.secrets = secrets;
        Ok(())
    }

    pub fn secrets(&self) -> Vec<SecretView> {
        self.lock()
            .secrets
            .iter()
            .map(|s| SecretView {
                id: s.id.clone(),
                label: s.label.clone(),
                created: s.created,
                client_key: s.client_key.clone(),
            })
            .collect()
    }

    pub fn secret(&self, id: &str) -> Option<SecretView> {
        self.secrets().into_iter().find(|s| s.id == id)
    }

    pub fn value(&self, id: &str) -> Option<String> {
        self.lock()
            .secrets
            .iter()
            .find(|s| s.id == id)
            .map(|s| s.value.clone())
    }

    pub fn begin_call(&self) -> u64 {
        let mut st = self.lock();
        st.calls += 1;
        st.calls
    }

    pub fn end_call(&self, call: u64) {
        let mut st = self.lock();
        let ended: Vec<String> = st
            .refs
            .iter()
            .filter(|(_, r)| r.call == call && r.live)
            .map(|(id, _)| id.clone())
            .collect();
        for id in ended {
            if let Some(r) = st.refs.get_mut(&id) {
                r.live = false;
            }
            st.ended.push_back(id);
        }
        while st.ended.len() > KEEP_REFS {
            if let Some(old) = st.ended.pop_front() {
                st.refs.remove(&old);
            }
        }
    }

    pub fn mint(&self, secret: &str, holder: &Holder, call: u64) -> Option<String> {
        let mut st = self.lock();
        if !st.secrets.iter().any(|s| s.id == secret) {
            return None;
        }
        let id = opaque("r");
        st.refs.insert(
            id.clone(),
            Reference {
                secret: secret.into(),
                holder: holder.clone(),
                call,
                live: true,
            },
        );
        Some(id)
    }

    pub fn present(&self, reference: &str, caller: &Holder, call: u64) -> Result<String, String> {
        let st = self.lock();
        let r = st
            .refs
            .get(reference)
            .ok_or_else(|| "it is not a reference the host gave".to_string())?;
        if r.holder.id != caller.id {
            return Err(format!(
                "the reference was given to {}, not {}",
                r.holder.id, caller.id
            ));
        }
        if r.holder.sha256 != caller.sha256 || r.holder.generation != caller.generation {
            return Err(format!(
                "the reference was given to another release of {} (generation {}), not the one running now",
                r.holder.id, r.holder.generation
            ));
        }
        if r.call != call || !r.live {
            return Err(format!(
                "the reference belongs to another call of {}",
                r.holder.id
            ));
        }
        if !st.secrets.iter().any(|s| s.id == r.secret) {
            return Err("its secret was removed from the vault".into());
        }
        Ok(r.secret.clone())
    }

    fn needles<'a>(st: &'a State, text: &str) -> Vec<&'a str> {
        let mut n: Vec<&str> = st
            .secrets
            .iter()
            .map(|s| s.value.as_str())
            .chain(st.removed.iter().map(String::as_str))
            .collect();
        if text.contains("r-") {
            n.extend(st.refs.keys().map(String::as_str));
        }
        n
    }

    pub fn carries(&self, text: &str) -> bool {
        Vault::carries_in(&self.lock(), text)
    }

    fn carries_in(st: &State, text: &str) -> bool {
        Vault::needles(st, text).iter().any(|n| text.contains(n))
    }

    fn holds_secret(st: &State, v: &Value) -> bool {
        match v {
            Value::String(s) => Vault::carries_in(st, s),
            Value::Number(n) => Vault::carries_in(st, &n.to_string()),
            Value::Array(a) => a.iter().any(|x| Vault::holds_secret(st, x)),
            Value::Object(o) => o
                .iter()
                .any(|(k, x)| Vault::carries_in(st, k) || Vault::holds_secret(st, x)),
            Value::Null | Value::Bool(_) => false,
        }
    }

    pub fn redact(&self, text: &str) -> String {
        let st = self.lock();
        let mut spans: Vec<(usize, usize)> = Vec::new();
        for n in Vault::needles(&st, text) {
            spans.extend(text.match_indices(n).map(|(at, m)| (at, at + m.len())));
        }
        if spans.is_empty() {
            return text.to_string();
        }
        spans.sort_unstable();
        let mut out = String::with_capacity(text.len());
        let mut at = 0;
        let mut i = 0;
        while i < spans.len() {
            let (start, mut end) = spans[i];
            while i + 1 < spans.len() && spans[i + 1].0 <= end {
                i += 1;
                end = end.max(spans[i].1);
            }
            out.push_str(&text[at..start]);
            out.push_str(REDACTED);
            at = end;
            i += 1;
        }
        out.push_str(&text[at..]);
        out
    }

    fn package_name(id: &str, suffix: &str) -> String {
        let hex: String = Sha256::digest(id.as_bytes())
            .iter()
            .map(|b| format!("{b:02x}"))
            .collect();
        format!("{hex}{suffix}")
    }

    fn package(&self, id: &str, suffix: &str, create: bool) -> Result<Option<Folder>, String> {
        let Some(root) = Folder::root(&self.dir, create)? else {
            return Ok(None);
        };
        let Some(packages) = root.folder("packages", create)? else {
            return Ok(None);
        };
        packages.folder(&Vault::package_name(id, suffix), create)
    }

    fn load(&self, id: &str, suffix: &str) -> Result<(Option<Folder>, PackageFile), String> {
        let empty = || PackageFile {
            version: VERSION,
            id: id.into(),
            ..Default::default()
        };
        let Some(dir) = self.package(id, suffix, false)? else {
            return Ok((None, empty()));
        };
        let f = match dir.read("index.json")? {
            None => empty(),
            Some(b) => {
                let f: PackageFile = serde_json::from_slice(&b)
                    .map_err(|e| format!("{id}'s vault records are damaged: {e}"))?;
                if f.version != VERSION || f.id != id {
                    return Err(format!("{id}'s vault records are not its own"));
                }
                f
            }
        };
        for name in dir.names()? {
            if name != "index.json" && !f.backups.iter().any(|b| b.id == name) {
                dir.remove(&name)?;
            }
        }
        Ok((Some(dir), f))
    }

    fn save(&self, dir: &Folder, f: &PackageFile) -> Result<(), String> {
        dir.write(
            "index.json",
            &serde_json::to_vec(f).map_err(|e| e.to_string())?,
        )
    }

    pub fn open_journals(&self, instance: &Instance) -> Result<Vec<Value>, String> {
        let _st = self.lock();
        let (_, f) = self.load(&instance.package, &instance.vault_suffix())?;
        Ok(f.journals
            .iter()
            .filter(|j| j.outcome.is_none())
            .map(|j| {
                json!({"id": j.id, "op": j.op, "generation": j.generation,
                    "began": j.began, "intent": j.intent})
            })
            .collect())
    }

    pub fn journals(&self, id: &str) -> Result<Vec<JournalView>, String> {
        self.journals_in(&Instance::local(id))
    }

    pub fn journals_in(&self, instance: &Instance) -> Result<Vec<JournalView>, String> {
        let _st = self.lock();
        let (_, f) = self.load(&instance.package, &instance.vault_suffix())?;
        Ok(f.journals
            .iter()
            .map(|j| JournalView {
                id: j.id.clone(),
                op: j.op.clone(),
                generation: j.generation,
                began: j.began,
                outcome: j.outcome.clone(),
                ended: j.ended,
                reconciled: j.reconciled,
            })
            .collect())
    }

    pub fn request(
        &self,
        tool: &Holder,
        op: &str,
        describing: Option<&[String]>,
        req: &Value,
    ) -> Result<Value, Refused> {
        self.request_in(tool, "", op, describing, req)
    }

    pub fn request_in(
        &self,
        tool: &Holder,
        suffix: &str,
        op: &str,
        describing: Option<&[String]>,
        req: &Value,
    ) -> Result<Value, Refused> {
        let bad = |m: &str| refused("invalid_request", m);
        let id_of = |prefix: &str, field: &str| -> Result<String, Refused> {
            req[field]
                .as_str()
                .filter(|v| is_opaque(prefix, v))
                .map(String::from)
                .ok_or_else(|| bad(&format!("{field} is not a {prefix}- ID")))
        };
        let unavailable = |e: String| refused("unavailable", e);
        if let Some(why) = &self.broken {
            return Err(unavailable(why.clone()));
        }
        let st = self.lock();
        let holds_secret = |v: &Value| Vault::holds_secret(&st, v);
        let (dir, mut f) = self.load(&tool.id, suffix).map_err(unavailable)?;
        let kind = req["op"].as_str().unwrap_or_default();
        if describing.is_some()
            && !matches!(
                kind,
                "backup.get" | "backup.list" | "journal.end" | "journal.commit"
            )
        {
            return Err(refused(
                "permission",
                "in describe a tool reads its backups and ends the journals it was told of, nothing else",
            ));
        }
        let made = || -> Result<Folder, Refused> {
            self.package(&tool.id, suffix, true)
                .map_err(unavailable)?
                .ok_or_else(|| unavailable(format!("{}'s vault folder", tool.id)))
        };
        let no_journal = || refused("not_found", format!("{} has no such open journal", tool.id));
        let out = match kind {
            "backup.put" => {
                let label = req["label"].as_str().unwrap_or_default();
                if label.chars().count() > MAX_LABEL || !printable(label) {
                    return Err(bad(&format!(
                        "a backup's label is at most {MAX_LABEL} printable characters"
                    )));
                }
                if holds_secret(&req["label"]) {
                    return Err(bad("a backup's label must not hold a secret or reference"));
                }
                let data = base64::engine::general_purpose::STANDARD
                    .decode(req["data"].as_str().unwrap_or_default())
                    .map_err(|_| bad("data is not base64"))?;
                if data.len() > MAX_IMAGE {
                    return Err(bad(&format!("a backup is at most {MAX_IMAGE} bytes")));
                }
                if f.backups.len() >= MAX_BACKUPS {
                    return Err(refused(
                        "unavailable",
                        format!("{} keeps {MAX_BACKUPS} backups already", tool.id),
                    ));
                }
                let b = Backup {
                    id: opaque("b"),
                    label: label.into(),
                    size: data.len() as u64,
                    created: now(),
                };
                let dir = made()?;
                dir.write(&b.id, &data).map_err(unavailable)?;
                f.backups.push(b.clone());
                if let Err(e) = self.save(&dir, &f) {
                    let _ = dir.remove(&b.id);
                    return Err(unavailable(e));
                }
                json!({"backup": b.id})
            }
            "backup.get" => {
                let id = id_of("b", "backup")?;
                let b = f.backups.iter().find(|b| b.id == id).ok_or_else(|| {
                    refused("not_found", format!("{} has no such backup", tool.id))
                })?;
                let data = dir
                    .as_ref()
                    .map(|d| d.read(&b.id))
                    .transpose()
                    .map_err(unavailable)?
                    .flatten()
                    .ok_or_else(|| refused("not_found", "that backup's data is gone"))?;
                json!({"backup": b.id, "label": b.label, "size": b.size, "created": b.created,
                    "data": base64::engine::general_purpose::STANDARD.encode(data)})
            }
            "backup.list" => json!({"backups": f.backups.iter().map(|b| json!({
                "backup": b.id, "label": b.label, "size": b.size, "created": b.created}))
                .collect::<Vec<_>>()}),
            "backup.delete" => {
                let id = id_of("b", "backup")?;
                if !f.backups.iter().any(|b| b.id == id) {
                    return Err(refused(
                        "not_found",
                        format!("{} has no such backup", tool.id),
                    ));
                }
                f.backups.retain(|b| b.id != id);
                let dir = made()?;
                self.save(&dir, &f).map_err(unavailable)?;
                let _ = dir.remove(&id);
                json!({})
            }
            "journal.begin" => {
                if !req["intent"].is_object()
                    || serde_json::to_vec(&req["intent"]).map_or(usize::MAX, |b| b.len())
                        > MAX_INTENT
                {
                    return Err(bad(&format!(
                        "intent is a JSON object of at most {MAX_INTENT} bytes"
                    )));
                }
                if holds_secret(&req["intent"]) {
                    return Err(bad("intent must not hold a secret or reference"));
                }
                if f.journals.iter().any(|j| j.outcome.is_none()) {
                    return Err(refused(
                        "unavailable",
                        format!("{} has a journal still open: end it first", tool.id),
                    ));
                }
                let j = Journal {
                    id: opaque("j"),
                    op: op.into(),
                    generation: tool.generation,
                    began: now(),
                    intent: req["intent"].clone(),
                    outcome: None,
                    ended: None,
                    reconciled: false,
                };
                let id = j.id.clone();
                f.journals.push(j);
                self.save(&made()?, &f).map_err(unavailable)?;
                json!({"journal": id})
            }
            kind @ ("journal.commit" | "journal.end") => {
                let id = id_of("j", "journal")?;
                let outcome = if kind == "journal.commit" {
                    "committed"
                } else {
                    match req["outcome"].as_str() {
                        Some(o @ ("committed" | "rolled_back")) => o,
                        _ => return Err(bad("outcome is committed or rolled_back")),
                    }
                };
                let j = f
                    .journals
                    .iter_mut()
                    .find(|j| {
                        j.id == id
                            && match describing {
                                Some(told) => told.contains(&id),
                                None => j.generation == tool.generation,
                            }
                    })
                    .ok_or_else(no_journal)?;
                match j.outcome.as_deref() {
                    Some(o) if o == outcome => {
                        return Ok(json!({"journal": id, "outcome": outcome, "again": true}))
                    }
                    Some(o) => {
                        return Err(refused(
                            "invalid_request",
                            format!("that journal ended as {o} already"),
                        ))
                    }
                    None => {}
                }
                j.outcome = Some(outcome.into());
                j.ended = Some(now());
                j.reconciled = describing.is_some();
                let ended: Vec<usize> = (0..f.journals.len())
                    .filter(|i| f.journals[*i].outcome.is_some())
                    .collect();
                if ended.len() > KEEP_ENDED {
                    let drop = ended.len() - KEEP_ENDED;
                    let gone: Vec<String> = ended[..drop]
                        .iter()
                        .map(|i| f.journals[*i].id.clone())
                        .collect();
                    f.journals.retain(|j| !gone.contains(&j.id));
                }
                self.save(&made()?, &f).map_err(unavailable)?;
                json!({"journal": id, "outcome": outcome})
            }
            other => {
                return Err(refused(
                    "unsupported",
                    format!("the vault has no operation {other:?}"),
                ))
            }
        };
        Ok(out)
    }
}

#[cfg(native_stack)]
impl crate::program::Private for Vault {
    fn journals(&self, instance: &Instance) -> Result<Vec<Value>, String> {
        self.open_journals(instance)
    }

    #[cfg(feature = "native-test")]
    fn test_carries(&self, text: &str) -> (bool, bool) {
        let st = self.lock();
        (
            st.refs.keys().any(|r| text.contains(r.as_str())),
            st.secrets.iter().any(|s| text.contains(s.value.as_str())),
        )
    }

    fn frame(
        &self,
        tool: &crate::program::Hop,
        instance: &Instance,
        op: &str,
        describing: Option<&[String]>,
        request: &Value,
    ) -> Result<Value, crate::program::CallError> {
        let crate::program::Hop::Package {
            id,
            sha256,
            generation,
        } = tool
        else {
            return Err(crate::program::CallError {
                code: "permission".into(),
                message: "only a tool has a vault".into(),
                unknown: false,
            });
        };
        let holder = Holder {
            id: id.clone(),
            sha256: sha256.clone(),
            generation: *generation,
        };
        if instance.package != *id {
            return Err(crate::program::CallError {
                code: "permission".into(),
                message: format!("{id}'s vault is its own, not {}'s", instance.package),
                unknown: false,
            });
        }
        self.request_in(&holder, &instance.vault_suffix(), op, describing, request)
            .map_err(|e| crate::program::CallError {
                code: e.code.into(),
                message: e.message,
                unknown: false,
            })
    }

    fn redact(&self, text: &str) -> String {
        Vault::redact(self, text)
    }
}

#[cfg(test)]
#[path = "vault_tests.rs"]
mod tests;
