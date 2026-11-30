//! A WAL database whose `-shm` is missing (no process has it open) cannot be opened in place
//! without SQLite making that file; SQLite opens a `-journal` to check for a hot one, and a FIFO
//! there would hang it; one with no `-shm` and a `-wal` is never opened in place, whatever its
//! header says: SQLite would delete a `-wal` that holds bytes beside a database of 0 bytes, or
//! create a `-shm` beside one whose header is not WAL's.

use rusqlite::{Connection, OpenFlags};
use std::fmt;
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::time::Duration;

const BUSY_TIMEOUT: Duration = Duration::from_secs(5);

#[derive(Debug)]
pub enum Error {
    NotRegular,
    SidecarNotRegular(&'static str),
    Copy(std::io::Error),
    Open(String),
    Timeout(String),
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Error::NotRegular => f.write_str("the database is not a regular file"),
            Error::SidecarNotRegular(name) => {
                write!(f, "the database's {name} is not a regular file")
            }
            Error::Copy(e) => write!(f, "could not copy the database to read its -wal: {e}"),
            Error::Open(e) => write!(f, "could not open the database: {e}"),
            Error::Timeout(e) => write!(f, "could not set the database's timeout: {e}"),
        }
    }
}

impl std::error::Error for Error {}

pub struct Db {
    connection: Connection,
    _copy: Option<Copy>,
}

impl std::ops::Deref for Db {
    type Target = Connection;
    fn deref(&self) -> &Connection {
        &self.connection
    }
}

#[cfg(any(windows, target_os = "macos"))]
type Held = pluxy_files::Lock;

#[cfg(not(any(windows, target_os = "macos")))]
type Held = pluxy_files::DirLock;

struct Copy {
    dir: PathBuf,
    _lock: Held,
}

impl Drop for Copy {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.dir);
    }
}

#[cfg(any(windows, target_os = "macos"))]
fn lock_path(root: &Path, name: &str) -> PathBuf {
    root.join(format!("{name}.lock"))
}

struct CopyRoot {
    dir: PathBuf,
    unpruned: Option<PathBuf>,
}

pub fn open_read_only(path: &Path) -> Result<Db, Error> {
    open(path, &copy_root())
}

fn open(path: &Path, root: &CopyRoot) -> Result<Db, Error> {
    if !is_regular(path) {
        return Err(Error::NotRegular);
    }
    let wal = sidecar(path, "-wal");
    let shm = sidecar(path, "-shm");
    let journal = sidecar(path, "-journal");
    for (side, name) in [(&wal, "-wal"), (&shm, "-shm"), (&journal, "-journal")] {
        if fs::symlink_metadata(side).is_ok_and(|m| !m.is_file()) {
            return Err(Error::SidecarNotRegular(name));
        }
    }
    let in_place = |immutable| {
        Ok(Db {
            connection: connect(path, immutable)?,
            _copy: None,
        })
    };
    if fs::symlink_metadata(&shm).is_ok() {
        return in_place(false);
    }
    match fs::symlink_metadata(&wal).map(|m| m.len()) {
        Ok(0) => in_place(true),
        Ok(_) => {
            let copy = private_copy(path, &wal, root).map_err(Error::Copy)?;
            Ok(Db {
                connection: connect(&copy.dir.join("db"), false)?,
                _copy: Some(copy),
            })
        }
        Err(_) if is_wal(path) => in_place(true),
        Err(_) => in_place(false),
    }
}

fn copy_root() -> CopyRoot {
    match std::env::var_os("PLUXY_TOOL_DATA_DIR").filter(|d| !d.is_empty()) {
        Some(d) => CopyRoot {
            dir: PathBuf::from(d).join("tmp"),
            unpruned: None,
        },
        None => CopyRoot {
            dir: std::env::temp_dir().join(temp_folder_name()),
            unpruned: Some(std::env::temp_dir()),
        },
    }
}

#[cfg(unix)]
fn temp_folder_name() -> String {
    format!("pluxy-sqlite-ro-{}", unsafe { libc::geteuid() })
}

#[cfg(not(unix))]
fn temp_folder_name() -> String {
    "pluxy-sqlite-ro".into()
}

fn private_copy(db: &Path, wal: &Path, root: &CopyRoot) -> std::io::Result<Copy> {
    let mut db_source = open_regular(db)?;
    let mut wal_source = open_regular(wal)?;
    let copy = match (prepare_root(root), &root.unpruned) {
        (Ok(()), _) => new_copy(&root.dir)?,
        (Err(_), Some(shared)) => new_copy(shared)?,
        (Err(e), None) => return Err(e),
    };
    for (source, name) in [(&mut db_source, "db"), (&mut wal_source, "db-wal")] {
        let mut dest = pluxy_files::create_new_private(&copy.dir.join(name))?;
        std::io::copy(source, &mut dest)?;
    }
    Ok(copy)
}

fn next_name() -> String {
    use std::sync::atomic::{AtomicU64, Ordering};
    static N: AtomicU64 = AtomicU64::new(0);
    format!(
        "wal-{}-{}",
        std::process::id(),
        N.fetch_add(1, Ordering::SeqCst)
    )
}

#[cfg(not(any(windows, target_os = "macos")))]
fn new_copy(root: &Path) -> std::io::Result<Copy> {
    use std::io::ErrorKind::AlreadyExists;
    loop {
        let dir = root.join(next_name());
        match pluxy_files::create_private_dir(&dir) {
            Ok(()) => {}
            Err(e) if e.kind() == AlreadyExists => continue,
            Err(e) => return Err(e),
        }
        if let Some(lock) = pluxy_files::lock_dir(&dir)? {
            return Ok(Copy { dir, _lock: lock });
        }
    }
}

#[cfg(any(windows, target_os = "macos"))]
fn new_copy(root: &Path) -> std::io::Result<Copy> {
    use std::io::ErrorKind::AlreadyExists;
    loop {
        let name = next_name();
        let lock = match pluxy_files::create_locked(&lock_path(root, &name)) {
            Ok(lock) => lock,
            Err(e) if e.kind() == AlreadyExists => continue,
            Err(e) => return Err(e),
        };
        let dir = root.join(&name);
        match pluxy_files::create_private_dir(&dir) {
            Ok(()) => return Ok(Copy { dir, _lock: lock }),
            Err(e) if e.kind() == AlreadyExists => continue,
            Err(e) => return Err(e),
        }
    }
}

fn prepare_root(root: &CopyRoot) -> std::io::Result<()> {
    use std::io::{Error as IoError, ErrorKind};
    let dir: PathBuf = root.dir.components().collect();
    let check = || -> std::io::Result<fs::Metadata> {
        let m = fs::symlink_metadata(&dir)?;
        if m.file_type().is_symlink() {
            return Err(IoError::new(
                ErrorKind::InvalidInput,
                "the copy folder is a link",
            ));
        }
        if !m.is_dir() {
            return Err(IoError::new(
                ErrorKind::InvalidInput,
                "the copy folder is not a folder",
            ));
        }
        Ok(m)
    };
    match check() {
        Err(e) if e.kind() == ErrorKind::NotFound => {
            pluxy_files::create_dir_all_private_on_unix(&dir)?;
            check()?
        }
        other => other?,
    };
    if !pluxy_files::is_private(&dir)? {
        pluxy_files::make_private(&dir)?;
    }
    prune(&dir);
    Ok(())
}

#[cfg(not(any(windows, target_os = "macos")))]
fn prune(root: &Path) {
    let Ok(entries) = fs::read_dir(root) else {
        return;
    };
    for e in entries.flatten() {
        let named_like_a_copy = e.file_name().to_str().is_some_and(is_copy_name);
        if named_like_a_copy && e.file_type().is_ok_and(|t| t.is_dir()) {
            if let Ok(Some(held)) = pluxy_files::lock_dir(&e.path()) {
                let _ = fs::remove_dir_all(e.path());
                drop(held);
            }
        }
    }
}

#[cfg(any(windows, target_os = "macos"))]
fn prune(root: &Path) {
    use std::io::ErrorKind::AlreadyExists;
    let Ok(entries) = fs::read_dir(root) else {
        return;
    };
    for e in entries.flatten() {
        let Ok(file_name) = e.file_name().into_string() else {
            continue;
        };
        let Ok(kind) = e.file_type() else {
            continue;
        };
        let name = match file_name.strip_suffix(".lock") {
            Some(name) if kind.is_file() => name,
            None if kind.is_dir() => &file_name,
            _ => continue,
        };
        if !is_copy_name(name) {
            continue;
        }
        let lock = lock_path(root, name);
        let held = match pluxy_files::create_locked(&lock) {
            Ok(held) => Some(held),
            Err(e) if e.kind() == AlreadyExists => pluxy_files::take_lock(&lock).ok().flatten(),
            Err(_) => None,
        };
        if let Some(held) = held {
            let dir = root.join(name);
            if fs::symlink_metadata(&dir).is_ok_and(|m| m.is_dir()) {
                let _ = fs::remove_dir_all(&dir);
            }
            drop(held);
        }
    }
}

fn is_copy_name(name: &str) -> bool {
    let Some((pid, n)) = name.strip_prefix("wal-").and_then(|s| s.split_once('-')) else {
        return false;
    };
    let digits = |s: &str| !s.is_empty() && s.bytes().all(|b| b.is_ascii_digit());
    digits(pid) && digits(n) && pid.parse::<u32>().is_ok_and(|p| p > 0)
}

/// On Windows the path must be a full one (SQLite would read any other against its own idea of the
/// current folder); it is given in its long form (`\\?\C:\…`, `\\?\UNC\server\share\…`), which
/// SQLite passes to Windows as it is, so a path past Windows' old 260-character limit opens.
#[cfg(windows)]
fn uri_path(path: &Path) -> Result<Vec<u8>, Error> {
    use std::path::{Component, Prefix};
    let not_full = || Error::Open("the database path is not a full path".into());
    if !path.is_absolute() {
        return Err(not_full());
    }
    let Some(Component::Prefix(prefix)) = path.components().next() else {
        return Err(not_full());
    };
    let long = match prefix.kind() {
        Prefix::Verbatim(_) | Prefix::VerbatimUNC(..) | Prefix::VerbatimDisk(_) => path.to_owned(),
        // `.` and `..` resolved, `/` turned to `\\`, which the long form leaves as they are.
        Prefix::Disk(_) | Prefix::UNC(..) => {
            let full = std::path::absolute(path).map_err(|_| not_full())?;
            let s = full.as_os_str().to_str().ok_or_else(not_unicode)?;
            match s.strip_prefix(r"\\") {
                Some(share) => PathBuf::from(format!(r"\\?\UNC\{share}")),
                None => PathBuf::from(format!(r"\\?\{s}")),
            }
        }
        Prefix::DeviceNS(_) => return Err(not_full()),
    };
    Ok(long.to_str().ok_or_else(not_unicode)?.as_bytes().to_vec())
}

#[cfg(windows)]
fn not_unicode() -> Error {
    Error::Open("the database path is not valid Unicode".into())
}

#[cfg(not(windows))]
fn uri_path(path: &Path) -> Result<Vec<u8>, Error> {
    Ok(path.as_os_str().as_encoded_bytes().to_vec())
}

fn connect(path: &Path, immutable: bool) -> Result<Connection, Error> {
    let mut uri = String::from("file:");
    for b in &uri_path(path)? {
        match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'.' | b'_' | b'~' | b'/' => {
                uri.push(*b as char)
            }
            _ => uri.push_str(&format!("%{b:02X}")),
        }
    }
    uri.push_str("?mode=ro");
    if immutable {
        uri.push_str("&immutable=1");
    }
    if cfg!(windows) {
        uri.push_str("&vfs=win32-longpath");
    }
    let connection = Connection::open_with_flags(
        &uri,
        OpenFlags::SQLITE_OPEN_READ_ONLY
            | OpenFlags::SQLITE_OPEN_NO_MUTEX
            | OpenFlags::SQLITE_OPEN_URI,
    )
    .map_err(|e| Error::Open(describe(&e)))?;
    connection
        .busy_timeout(BUSY_TIMEOUT)
        .map_err(|e| Error::Timeout(describe(&e)))?;
    Ok(connection)
}

/// Its messages can name the file.
fn describe(e: &rusqlite::Error) -> String {
    match e {
        rusqlite::Error::SqliteFailure(failure, _) => failure.to_string(),
        _ => "unexpected error".to_string(),
    }
}

fn is_regular(path: &Path) -> bool {
    fs::symlink_metadata(path).is_ok_and(|m| m.is_file())
}

fn sidecar(path: &Path, suffix: &str) -> PathBuf {
    let mut s = path.as_os_str().to_os_string();
    s.push(suffix);
    PathBuf::from(s)
}

use pluxy_files::open_regular;

fn is_wal(path: &Path) -> bool {
    let mut header = [0u8; 20];
    open_regular(path)
        .and_then(|mut f| f.read_exact(&mut header))
        .is_ok_and(|_| &header[..16] == b"SQLite format 3\0" && header[18] == 2)
}

#[cfg(test)]
mod tests;
