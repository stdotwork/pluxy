#[cfg(windows)]
use super::identity;
use super::{OpenTarget, Target};
use std::fs;
use std::path::{Path, PathBuf};

const TYPES: &[(&str, &str)] = &[
    ("txt", "text/plain"),
    ("json", "application/json"),
    ("jsonl", "application/jsonl"),
    ("ndjson", "application/x-ndjson"),
    ("md", "text/markdown"),
    ("log", "text/x-log"),
];

#[cfg(target_os = "macos")]
const OPEN: &str = "/usr/bin/open";

/// The extended attributes that can choose another app for a file on macOS: Finder's type and
/// creator codes, the old resource fork and "Open with".
#[cfg(target_os = "macos")]
const CHOOSERS: &[&str] = &[
    "com.apple.FinderInfo",
    "com.apple.ResourceFork",
    "com.apple.LaunchServices.OpenWith",
];

fn type_of(path: &Path) -> Option<&'static str> {
    let e = path.extension()?.to_str()?.to_ascii_lowercase();
    TYPES.iter().find(|(x, _)| *x == e).map(|(_, t)| *t)
}

pub(super) fn plain(p: &Path) -> Option<String> {
    let s = p.to_str()?;
    #[cfg(windows)]
    {
        let rest = s.strip_prefix(r"\\?\").unwrap_or(s);
        let b = rest.as_bytes();
        if !(b.len() >= 3 && b[0].is_ascii_alphabetic() && b[1] == b':' && b[2] == b'\\') {
            return None;
        }
        if rest != s && fs::canonicalize(rest).ok()?.as_path() != p {
            return None;
        }
        Some(rest.to_string())
    }
    #[cfg(not(windows))]
    Some(s.to_string())
}

fn shown(p: &Path) -> String {
    plain(p).unwrap_or_else(|| p.display().to_string())
}

#[cfg(windows)]
fn own(path: &Path, folder: bool, what: &str, _held: Option<&fs::File>) -> Result<(), String> {
    crate::win_acl::check(path, folder, crate::win_acl::Others::Read)
        .map_err(|e| format!("{what} must be your own, writable by no one else: {e}"))
}

#[cfg(target_os = "macos")]
fn own(path: &Path, folder: bool, what: &str, held: Option<&fs::File>) -> Result<(), String> {
    use std::os::unix::fs::MetadataExt;
    let m = fs::symlink_metadata(path).map_err(|e| format!("{}: {e}", path.display()))?;
    if m.file_type().is_symlink() || m.is_dir() != folder || (!folder && !m.is_file()) {
        return Err(format!(
            "{what} is no longer a {}",
            if folder { "folder" } else { "regular file" }
        ));
    }
    if m.uid() != unsafe { libc::geteuid() } || m.mode() & 0o022 != 0 {
        return Err(format!("{what} must be your own, writable by no one else"));
    }
    let acl = match held {
        Some(f) => has_acl_held(f),
        None => has_acl(path),
    }
    .map_err(|e| format!("{}: {e}", path.display()))?;
    if acl {
        return Err(format!(
            "{what} has an access list, which may let others write it: remove it (chmod -N)"
        ));
    }
    Ok(())
}

#[cfg(target_os = "macos")]
mod acl {
    use std::ffi::{c_int, c_void};
    pub const ACL_TYPE_EXTENDED: c_int = 0x0000_0100;
    const ACL_FIRST_ENTRY: c_int = 0;
    extern "C" {
        pub fn acl_get_link_np(path: *const libc::c_char, kind: c_int) -> *mut c_void;
        pub fn acl_get_fd_np(fd: c_int, kind: c_int) -> *mut c_void;
        fn acl_get_entry(acl: *mut c_void, id: c_int, entry: *mut *mut c_void) -> c_int;
        fn acl_free(object: *mut c_void) -> c_int;
    }

    /// Clears `errno`, so that a call returning no list without setting it does not read a
    /// leftover `ENOENT` as "no list".
    pub fn clear_errno() {
        unsafe { *libc::__error() = 0 };
    }

    pub fn any(list: *mut c_void) -> Result<bool, String> {
        if list.is_null() {
            let e = std::io::Error::last_os_error();
            if e.raw_os_error() == Some(libc::ENOENT) {
                return Ok(false);
            }
            return Err(e.to_string());
        }
        let mut entry = std::ptr::null_mut();
        let any = unsafe { acl_get_entry(list, ACL_FIRST_ENTRY, &mut entry) } == 0;
        unsafe { acl_free(list) };
        Ok(any)
    }
}

#[cfg(target_os = "macos")]
fn has_acl(path: &Path) -> Result<bool, String> {
    use std::ffi::CString;
    use std::os::unix::ffi::OsStrExt;
    let c = CString::new(path.as_os_str().as_bytes()).map_err(|e| e.to_string())?;
    acl::clear_errno();
    acl::any(unsafe { acl::acl_get_link_np(c.as_ptr(), acl::ACL_TYPE_EXTENDED) })
}

#[cfg(target_os = "macos")]
fn has_acl_held(f: &fs::File) -> Result<bool, String> {
    use std::os::fd::AsRawFd;
    acl::clear_errno();
    acl::any(unsafe { acl::acl_get_fd_np(f.as_raw_fd(), acl::ACL_TYPE_EXTENDED) })
}

#[cfg(target_os = "macos")]
fn no_choosers(f: &fs::File) -> Result<(), String> {
    use std::os::fd::AsRawFd;
    let fd = f.as_raw_fd();
    let n = unsafe { libc::flistxattr(fd, std::ptr::null_mut(), 0, 0) };
    if n < 0 {
        return Err(std::io::Error::last_os_error().to_string());
    }
    let mut names = vec![0u8; n as usize];
    let n = unsafe { libc::flistxattr(fd, names.as_mut_ptr().cast(), names.len(), 0) };
    if n < 0 {
        return Err(std::io::Error::last_os_error().to_string());
    }
    for name in names[..n as usize].split(|b| *b == 0) {
        if let Some(c) = CHOOSERS.iter().find(|c| c.as_bytes() == name) {
            return Err(format!(
                "the file a launch opens carries {c}, which can choose another app for it"
            ));
        }
    }
    Ok(())
}

pub(super) fn file_rules(f: &OpenTarget, w: &OpenTarget) -> Result<String, String> {
    let m = f.file.metadata().map_err(|e| e.to_string())?;
    if !m.is_file() {
        return Err("the file a launch opens must be a regular file".into());
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        if m.permissions().mode() & 0o111 != 0 {
            return Err("the file a launch opens must not be executable".into());
        }
    }
    let (file, within) = (&f.identity.canonical, &w.identity.canonical);
    if !file.starts_with(within) || file == within {
        return Err("the file a launch opens must be inside its within folder".into());
    }
    let t = type_of(file).ok_or_else(|| {
        let names: Vec<String> = TYPES.iter().map(|(x, _)| format!(".{x}")).collect();
        let (last, rest) = names.split_last().expect("TYPES names at least one type");
        format!(
            "the file a launch opens must be {} or {last}",
            rest.join(", ")
        )
    })?;
    #[cfg(windows)]
    {
        let p = plain(file).ok_or(
            "the file a launch opens must be on a local drive, named by a path Windows reads the same without \\\\?\\",
        )?;
        if p[2..].contains(':') {
            return Err("the file a launch opens must not name an alternate data stream".into());
        }
        // MAX_PATH counts UTF-16 units.
        if p.encode_utf16().count() >= 260 {
            return Err(
                "the file a launch opens must have a path shorter than 260 characters".into(),
            );
        }
    }
    #[cfg(target_os = "macos")]
    no_choosers(&f.file)?;
    own(file, false, "the file a launch opens", Some(&f.file))?;
    for d in file.ancestors().skip(1) {
        if d == within {
            break;
        }
        own(
            d,
            true,
            &format!("the folder {} of the file a launch opens", shown(d)),
            None,
        )?;
    }
    own(within, true, "a launch's within folder", None)?;
    Ok(t.to_string())
}

pub(super) fn within(
    file: &Path,
    within: &Path,
) -> Result<(OpenTarget, OpenTarget, String), String> {
    let w = OpenTarget::open(within)?;
    if !w.file.metadata().map_err(|e| e.to_string())?.is_dir() {
        return Err("a launch's within folder is not a folder".into());
    }
    let home = std::env::home_dir().and_then(|h| fs::canonicalize(h).ok());
    root_or_home(&w.identity.canonical, home.as_deref())?;
    let f = OpenTarget::open(file)?;
    let t = file_rules(&f, &w)?;
    let named = |t: &Target| plain(&t.canonical).is_some_and(|p| Path::new(&p) == t.selected);
    if !named(&f.identity) || !named(&w.identity) {
        return Err(
            "a launch names the file it opens and its within folder by their resolved paths".into(),
        );
    }
    Ok((f, w, t))
}

pub(super) fn root_or_home(within: &Path, home: Option<&Path>) -> Result<(), String> {
    let home = home.ok_or(
        "the home folder could not be resolved, so a launch's within folder cannot be checked against it",
    )?;
    if within.parent().is_none() || home.starts_with(within) {
        return Err(
            "a launch's within folder cannot be a root, the home folder or a folder above it"
                .into(),
        );
    }
    Ok(())
}

#[cfg(windows)]
fn executions_own(executable: &Target, adapter: Option<&Path>, package: &str) -> bool {
    package == crate::launcher::PACKAGE
        && adapter
            .and_then(|a| identity(a).ok())
            .is_some_and(|i| i == (executable.dev, executable.ino))
}

pub(super) fn shape(
    executable: &Target,
    adapter: Option<&Path>,
    package: &str,
    argv: &[String],
    cwd: &Path,
    program: Option<&PathBuf>,
    file: &Path,
) -> Result<(), String> {
    let path = plain(file).ok_or("the file a launch opens has no plain path")?;
    #[cfg(windows)]
    let want = {
        if !executions_own(executable, adapter, package) {
            return Err(format!(
                "a launch that opens a file runs {}'s own program in its open mode, not {} of {package}",
                crate::launcher::PACKAGE,
                shown(&executable.canonical)
            ));
        }
        vec!["open".to_string(), "--".into(), path]
    };
    #[cfg(target_os = "macos")]
    let want = {
        let _ = (adapter, package);
        if executable.canonical != Path::new(OPEN) {
            return Err(format!(
                "a launch that opens a file runs {OPEN}, not {}",
                executable.canonical.display()
            ));
        }
        vec![path]
    };
    if argv != want.as_slice() {
        return Err(format!(
            "an open launch runs exactly {} {}",
            shown(&executable.canonical),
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

pub(super) fn review_line(file: &Path, kind: &str, within: &Path, executable: &Path) -> String {
    let ext = file
        .extension()
        .map(|e| e.to_string_lossy().to_ascii_lowercase())
        .unwrap_or_default();
    let system = if cfg!(windows) { "Windows" } else { "macOS" };
    format!(
        "Opens the file {} ({kind}, inside {}) with the app {system} opens .{ext} files with, through {}.",
        shown(file),
        shown(within),
        shown(executable)
    )
}

#[cfg(windows)]
pub(super) fn windowless(
    executable: &Target,
    adapter: Option<&Path>,
    package: &str,
    argv: &[String],
) -> bool {
    matches!(argv, [mode, dash, _] if (mode == "open" || mode == "app") && dash == "--")
        && executions_own(executable, adapter, package)
}
