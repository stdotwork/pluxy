use crate::artifact;
use sha2::{Digest, Sha256};
use std::cell::Cell;
use std::collections::HashMap;
#[cfg(unix)]
use std::ffi::CString;
#[cfg(windows)]
use std::fs::OpenOptions;
use std::fs::{self, File};
use std::io::{self, Read, Write};
#[cfg(unix)]
use std::os::fd::{AsRawFd, FromRawFd, OwnedFd};
#[cfg(unix)]
use std::os::unix::ffi::OsStrExt;
#[cfg(unix)]
use std::os::unix::fs::PermissionsExt;
use std::path::{Component, Path};
use std::rc::Rc;

#[cfg(unix)]
fn c_string(bytes: &[u8]) -> io::Result<CString> {
    CString::new(bytes).map_err(|_| io::Error::new(io::ErrorKind::InvalidInput, "a name holds NUL"))
}

#[cfg(unix)]
fn owned(fd: libc::c_int) -> io::Result<OwnedFd> {
    if fd < 0 {
        Err(io::Error::last_os_error())
    } else {
        Ok(unsafe { OwnedFd::from_raw_fd(fd) })
    }
}

#[cfg(unix)]
pub(crate) struct Dir(OwnedFd);

#[cfg(windows)]
pub(crate) struct Dir(File);

#[cfg(unix)]
impl Dir {
    pub(crate) fn open(path: &Path) -> io::Result<Dir> {
        let c = c_string(path.as_os_str().as_bytes())?;
        owned(unsafe {
            libc::open(
                c.as_ptr(),
                libc::O_RDONLY | libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC,
            )
        })
        .map(Dir)
    }

    pub(crate) fn try_clone(&self) -> io::Result<Dir> {
        self.0.try_clone().map(Dir)
    }

    pub(crate) fn open_read(path: &Path) -> io::Result<Dir> {
        Dir::open(path)
    }

    pub(crate) fn sub_read(&self, name: &str) -> io::Result<Dir> {
        self.sub(name)
    }

    fn at(&self, name: &str, flags: libc::c_int, mode: u32) -> io::Result<OwnedFd> {
        let c = c_string(name.as_bytes())?;
        owned(unsafe {
            libc::openat(
                self.0.as_raw_fd(),
                c.as_ptr(),
                flags | libc::O_NOFOLLOW | libc::O_CLOEXEC,
                mode as libc::c_uint,
            )
        })
    }

    pub(crate) fn sub(&self, name: &str) -> io::Result<Dir> {
        self.at(name, libc::O_RDONLY | libc::O_DIRECTORY, 0)
            .map(Dir)
    }

    pub(crate) fn make(&self, name: &str) -> io::Result<()> {
        let c = c_string(name.as_bytes())?;
        if unsafe { libc::mkdirat(self.0.as_raw_fd(), c.as_ptr(), 0o700) } != 0 {
            let e = io::Error::last_os_error();
            if e.kind() != io::ErrorKind::AlreadyExists {
                return Err(e);
            }
        }
        Ok(())
    }

    pub(crate) fn create(&self, name: &str, executable: bool) -> io::Result<File> {
        self.at(
            name,
            libc::O_WRONLY | libc::O_CREAT | libc::O_EXCL,
            if executable { 0o700 } else { 0o600 },
        )
        .map(File::from)
    }

    pub(crate) fn read(&self, name: &str) -> io::Result<File> {
        self.at(name, libc::O_RDONLY | libc::O_NONBLOCK, 0)
            .map(File::from)
    }
}

#[cfg(windows)]
pub(crate) mod win {
    pub use windows_sys::Win32::Storage::FileSystem::{
        FILE_ADD_FILE, FILE_ADD_SUBDIRECTORY, FILE_ATTRIBUTE_REPARSE_POINT,
        FILE_FLAG_BACKUP_SEMANTICS, FILE_FLAG_OPEN_REPARSE_POINT, FILE_GENERIC_READ,
        FILE_GENERIC_WRITE, FILE_LIST_DIRECTORY, FILE_READ_ATTRIBUTES, FILE_SHARE_READ,
        FILE_SHARE_WRITE, FILE_TRAVERSE,
    };
    pub const FOLDER: u32 = FILE_LIST_DIRECTORY
        | FILE_TRAVERSE
        | FILE_ADD_FILE
        | FILE_ADD_SUBDIRECTORY
        | FILE_READ_ATTRIBUTES;
    pub const READ_FOLDER: u32 = FILE_LIST_DIRECTORY | FILE_TRAVERSE | FILE_READ_ATTRIBUTES;
    pub const SHARE: u32 = FILE_SHARE_READ | FILE_SHARE_WRITE;
}

#[cfg(windows)]
impl Dir {
    pub(crate) fn open(path: &Path) -> io::Result<Dir> {
        use std::os::windows::fs::OpenOptionsExt;
        OpenOptions::new()
            .access_mode(win::FOLDER)
            .share_mode(win::SHARE)
            .custom_flags(win::FILE_FLAG_BACKUP_SEMANTICS | win::FILE_FLAG_OPEN_REPARSE_POINT)
            .open(path)
            .and_then(Dir::checked)
    }

    pub(crate) fn open_read(path: &Path) -> io::Result<Dir> {
        use std::os::windows::fs::OpenOptionsExt;
        OpenOptions::new()
            .access_mode(win::READ_FOLDER)
            .share_mode(win::SHARE)
            .custom_flags(win::FILE_FLAG_BACKUP_SEMANTICS | win::FILE_FLAG_OPEN_REPARSE_POINT)
            .open(path)
            .and_then(Dir::checked)
    }

    pub(crate) fn sub_read(&self, name: &str) -> io::Result<Dir> {
        crate::vault::at(&self.0, name, win::READ_FOLDER, win::SHARE, true, None)
            .and_then(Dir::checked)
    }

    fn checked(f: File) -> io::Result<Dir> {
        let m = f.metadata()?;
        if is_link(&m) || !m.is_dir() {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                "not a folder: a link or other reparse point",
            ));
        }
        Ok(Dir(f))
    }

    pub(crate) fn try_clone(&self) -> io::Result<Dir> {
        self.0.try_clone().map(Dir)
    }

    pub(crate) fn sub(&self, name: &str) -> io::Result<Dir> {
        crate::vault::at(&self.0, name, win::FOLDER, win::SHARE, true, None).and_then(Dir::checked)
    }

    pub(crate) fn make_new(&self, name: &str) -> io::Result<()> {
        let private = crate::private_windows::Private::new(true)?;
        crate::vault::at(
            &self.0,
            name,
            win::FILE_READ_ATTRIBUTES,
            win::SHARE,
            true,
            Some(&private),
        )
        .map(drop)
    }

    pub(crate) fn make(&self, name: &str) -> io::Result<()> {
        match self.make_new(name) {
            Err(e) if e.kind() == io::ErrorKind::AlreadyExists => Ok(()),
            r => r,
        }
    }

    pub(crate) fn create(&self, name: &str, _executable: bool) -> io::Result<File> {
        let private = crate::private_windows::Private::new(false)?;
        crate::vault::at(
            &self.0,
            name,
            win::FILE_GENERIC_WRITE,
            0,
            false,
            Some(&private),
        )
    }

    pub(crate) fn read(&self, name: &str) -> io::Result<File> {
        let f = crate::vault::at(
            &self.0,
            name,
            win::FILE_GENERIC_READ,
            win::FILE_SHARE_READ,
            false,
            None,
        )?;
        if is_link(&f.metadata()?) {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                "a link or other reparse point",
            ));
        }
        Ok(f)
    }
}

#[cfg(windows)]
pub(crate) fn is_link(m: &fs::Metadata) -> bool {
    use std::os::windows::fs::MetadataExt;
    m.file_attributes() & win::FILE_ATTRIBUTE_REPARSE_POINT != 0
}

pub(crate) fn parent_beneath(root: &Dir, rel: &str, create: bool) -> io::Result<(Dir, String)> {
    let parts: Vec<&str> = rel.split('/').collect();
    let (last, folders) = parts.split_last().expect("split gives one part");
    let mut cur = root.try_clone()?;
    for f in folders {
        if create {
            cur.make(f)?;
        }
        cur = cur.sub(f)?;
    }
    Ok((cur, last.to_string()))
}

pub(crate) fn parent_beneath_read(root: &Dir, rel: &str) -> io::Result<(Dir, String)> {
    let parts: Vec<&str> = rel.split('/').collect();
    let (last, folders) = parts.split_last().expect("split gives one part");
    let mut cur = root.try_clone()?;
    for f in folders {
        cur = cur.sub_read(f)?;
    }
    Ok((cur, last.to_string()))
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Modes {
    Private,
    ReadOnly,
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    FromArchive,
}

#[derive(Clone, Copy)]
pub(crate) struct Policy {
    pub subject: &'static str,
    pub max_entries: usize,
    pub max_stream: u64,
    pub max_file_bytes: u64,
    pub windows_names: bool,
    pub modes: Modes,
}

#[derive(Debug)]
pub(crate) struct Unpacked {
    pub path: String,
    pub size: u64,
    pub executable: bool,
    pub sha256: String,
}

pub(crate) fn windows_name_key(name: &str) -> String {
    name.chars()
        .map(|c| {
            let mut upper = c.to_uppercase();
            match (upper.next(), upper.next()) {
                (Some(u), None) => u,
                _ => c,
            }
        })
        .collect()
}

fn short_alias(name: &str) -> bool {
    let (stem, ext) = name.rsplit_once('.').unwrap_or((name, ""));
    stem.chars().count() <= 8
        && ext.chars().count() <= 3
        && stem.rsplit_once('~').is_some_and(|(head, n)| {
            !head.is_empty() && !n.is_empty() && n.bytes().all(|b| b.is_ascii_digit())
        })
}

struct Bounded<R> {
    inner: R,
    count: u64,
    limit: u64,
    over: Rc<Cell<bool>>,
}

impl<R: Read> Read for Bounded<R> {
    fn read(&mut self, buf: &mut [u8]) -> io::Result<usize> {
        let n = self.inner.read(buf)?;
        self.count += n as u64;
        if self.count > self.limit {
            self.over.set(true);
            return Err(io::Error::other("the archive is too large"));
        }
        Ok(n)
    }
}

pub(crate) struct HashingWriter<'a, W> {
    pub(crate) inner: &'a mut W,
    pub(crate) hash: Sha256,
    pub(crate) size: u64,
}

impl<W: Write> Write for HashingWriter<'_, W> {
    fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
        let n = self.inner.write(buf)?;
        self.hash.update(&buf[..n]);
        self.size += n as u64;
        Ok(n)
    }
    fn flush(&mut self) -> io::Result<()> {
        self.inner.flush()
    }
}

fn mib(bytes: u64) -> String {
    format!("{} MiB", bytes >> 20)
}

pub(crate) fn unpack(
    archive: impl Read,
    dest: &Path,
    policy: &Policy,
    mut layout: impl FnMut(&[String], bool) -> Result<(), String>,
) -> Result<Vec<Unpacked>, String> {
    let refuse = |what: String| format!("{} is refused: {what}", policy.subject);
    let over = Rc::new(Cell::new(false));
    let too_large = |limit: u64| {
        format!(
            "{} is refused: it unpacks to more than {}",
            policy.subject,
            mib(limit)
        )
    };
    let unreadable = |e: io::Error| {
        if over.get() {
            too_large(policy.max_stream)
        } else {
            format!("{} cannot be read: {e}", policy.subject)
        }
    };
    let bounded = Bounded {
        inner: flate2::read::GzDecoder::new(archive),
        count: 0,
        limit: policy.max_stream,
        over: over.clone(),
    };
    let root = Dir::open(dest).map_err(|e| format!("{}: {e}", dest.display()))?;
    let mut tar = tar::Archive::new(bounded);
    let entries = tar.entries().map_err(unreadable)?;
    let mut files = Vec::new();
    let mut spelled: HashMap<String, String> = HashMap::new();
    let mut file_bytes = 0u64;
    for (n, entry) in entries.enumerate() {
        if n >= policy.max_entries {
            return Err(refuse(format!(
                "it holds more than {} entries",
                policy.max_entries
            )));
        }
        let mut entry = entry.map_err(unreadable)?;
        let kind = entry.header().entry_type();
        if kind.is_pax_global_extensions() {
            continue;
        }
        let raw = entry.path_bytes().into_owned();
        if raw.contains(&b'\\') {
            return Err(refuse(format!(
                "{} has a backslash in it",
                String::from_utf8_lossy(&raw)
            )));
        }
        let path = entry.path().map_err(unreadable)?.into_owned();
        let mut names: Vec<String> = Vec::new();
        for c in path.components() {
            match c {
                Component::Normal(s) => match s.to_str() {
                    Some(s) => names.push(s.to_string()),
                    None => return Err(refuse(format!("{} is not a UTF-8 name", path.display()))),
                },
                Component::CurDir => {}
                _ => {
                    return Err(refuse(format!(
                        "{} is not a plain relative path",
                        path.display()
                    )))
                }
            }
        }
        if names.is_empty() {
            if kind.is_dir() {
                continue;
            }
            return Err(refuse(format!(
                "{} is not a plain relative path",
                path.display()
            )));
        }
        let shown = names.join("/");
        if policy.windows_names {
            for name in &names {
                if short_alias(name) {
                    return Err(refuse(format!(
                        "{name:?} has the form of a Windows short (8.3) name, which may be another entry's"
                    )));
                }
                if crate::vault::windows_refuses(name) {
                    return Err(refuse(format!("{shown} has a name Windows cannot hold")));
                }
            }
            let mut prefix = String::new();
            for name in &names {
                if !prefix.is_empty() {
                    prefix.push('/');
                }
                prefix.push_str(name);
                let first = spelled
                    .entry(windows_name_key(&prefix))
                    .or_insert_with(|| prefix.clone());
                if *first != prefix {
                    return Err(refuse(format!(
                        "{shown} differs only in case from {first}, the same name on Windows"
                    )));
                }
            }
        }
        layout(&names, kind.is_dir()).map_err(refuse)?;
        if !kind.is_dir() && !kind.is_file() {
            return Err(refuse(format!(
                "{shown} is a link, a device or another kind of entry, not a folder or a plain file"
            )));
        }
        let mode = entry.header().mode().map_err(unreadable)?;
        if mode & 0o7000 != 0 {
            return Err(refuse(format!(
                "{shown} has a setuid, setgid or sticky bit"
            )));
        }
        let (parent, name) =
            parent_beneath(&root, &shown, true).map_err(|e| format!("unpacking {shown}: {e}"))?;
        if kind.is_dir() {
            parent
                .make(&name)
                .and_then(|()| parent.sub(&name))
                .map_err(|e| format!("unpacking {shown}: {e}"))?;
            continue;
        }
        let size = entry.size();
        file_bytes = file_bytes.saturating_add(size);
        if file_bytes > policy.max_file_bytes {
            return Err(too_large(policy.max_file_bytes));
        }
        let executable = mode & 0o111 != 0;
        let mut out = parent.create(&name, executable).map_err(|e| {
            if e.kind() == io::ErrorKind::AlreadyExists {
                format!("{} is refused: {shown} is there twice", policy.subject)
            } else {
                format!("unpacking {shown}: {e}")
            }
        })?;
        let mut h = HashingWriter {
            inner: &mut out,
            hash: Sha256::new(),
            size: 0,
        };
        io::copy(&mut (&mut entry).take(size), &mut h).map_err(|e| {
            if over.get() {
                too_large(policy.max_stream)
            } else {
                format!("unpacking {shown}: {e}")
            }
        })?;
        let (sha256, copied) = (artifact::hex(&h.hash.finalize()), h.size);
        if copied != size {
            return Err(refuse(format!("{shown} is cut short")));
        }
        out.flush().map_err(|e| format!("unpacking {shown}: {e}"))?;
        #[cfg(not(unix))]
        let _ = policy.modes;
        #[cfg(unix)]
        match policy.modes {
            Modes::Private => {}
            Modes::ReadOnly => out
                .set_permissions(fs::Permissions::from_mode(if executable {
                    0o555
                } else {
                    0o444
                }))
                .map_err(|e| format!("unpacking {shown}: {e}"))?,
            Modes::FromArchive => out
                .set_permissions(fs::Permissions::from_mode((mode & 0o755) | 0o600))
                .map_err(|e| format!("unpacking {shown}: {e}"))?,
        }
        out.sync_all()
            .map_err(|e| format!("unpacking {shown}: {e}"))?;
        files.push(Unpacked {
            path: shown,
            size,
            executable,
            sha256,
        });
    }
    if over.get() {
        return Err(too_large(policy.max_stream));
    }
    Ok(files)
}

#[cfg(test)]
mod tests {
    use super::*;

    type Entry<'a> = (&'a [u8], u8, u32, &'a [u8], &'a str);

    fn targz(entries: &[Entry]) -> Vec<u8> {
        let mut out = Vec::new();
        {
            let gz = flate2::write::GzEncoder::new(&mut out, flate2::Compression::fast());
            let mut b = tar::Builder::new(gz);
            for (path, kind, mode, data, link) in entries {
                let mut h = tar::Header::new_ustar();
                h.as_old_mut().name[..path.len()].copy_from_slice(path);
                h.set_entry_type(tar::EntryType::new(*kind));
                h.set_mode(*mode);
                h.set_size(data.len() as u64);
                if !link.is_empty() {
                    h.set_link_name(link).unwrap();
                }
                h.set_cksum();
                b.append(&h, *data).unwrap();
            }
            b.into_inner().unwrap().finish().unwrap();
        }
        out
    }

    fn temp(name: &str) -> std::path::PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "pluxy-archive-{name}-{}",
            crate::managed::random_key()
        ));
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    fn strict(modes: Modes) -> Policy {
        Policy {
            subject: "the archive",
            max_entries: 100,
            max_stream: 1 << 20,
            max_file_bytes: 1 << 20,
            windows_names: true,
            modes,
        }
    }

    fn refused(entries: &[Entry], policy: &Policy) -> String {
        let dest = temp("refused");
        let e = unpack(&targz(entries)[..], &dest, policy, |_, _| Ok(())).unwrap_err();
        fs::remove_dir_all(&dest).unwrap();
        e
    }

    fn unpacked_names(names: &[&str], policy: &Policy) -> Result<usize, String> {
        let paths: Vec<String> = names.iter().map(|n| format!("d/{n}")).collect();
        let entries: Vec<Entry> = paths
            .iter()
            .map(|p| (p.as_bytes(), b'0', 0o644, &b"x"[..], ""))
            .collect();
        let dest = temp("names");
        let r = unpack(&targz(&entries)[..], &dest, policy, |_, _| Ok(())).map(|f| f.len());
        fs::remove_dir_all(&dest).unwrap();
        r
    }

    #[test]
    fn names_that_differ_only_in_case_are_one_name_on_windows() {
        let policy = strict(Modes::Private);
        for (a, b) in [
            ("\u{3c3}", "\u{3c2}"),
            ("s", "\u{17f}"),
            ("i", "\u{131}"),
            ("\u{3bc}", "\u{b5}"),
            ("a.txt", "A.TXT"),
        ] {
            let e = unpacked_names(&[a, b], &policy).unwrap_err();
            assert!(e.contains("differs only in case"), "{a} {b}: {e}");
        }
        let elsewhere = Policy {
            windows_names: false,
            ..policy
        };
        if cfg!(target_os = "linux") {
            assert_eq!(unpacked_names(&["\u{df}", "ss"], &policy), Ok(2));
            assert_eq!(unpacked_names(&["a.txt", "A.TXT"], &elsewhere), Ok(2));
        }
    }

    #[test]
    fn only_a_name_in_the_form_of_a_short_name_is_refused() {
        let policy = strict(Modes::Private);
        for name in ["PACKAG~1", "packa~12.tar", "A~1", "AB~123.GZ", "x~0"] {
            let e = unpacked_names(&[name], &policy).unwrap_err();
            assert!(e.contains("short (8.3) name"), "{name}: {e}");
        }
        for name in [
            "packages-long",
            "~1",
            "notes~",
            "a~b1",
            "longer-name~1",
            "PACKAG~1.long",
            "v~1.2.3-long",
            "index.json",
            "packag~12.tar",
        ] {
            assert_eq!(unpacked_names(&[name], &policy), Ok(1), "{name}");
        }
    }

    #[test]
    fn every_rule_holds_whatever_the_modes() {
        let cases: Vec<(&str, Vec<Entry>, &str)> = vec![
            (
                "a link",
                vec![(b"l", b'2', 0o777, b"", "/etc/passwd")],
                "link",
            ),
            (
                "a hard link",
                vec![(b"a", b'0', 0o644, b"1", ""), (b"h", b'1', 0o644, b"", "a")],
                "link",
            ),
            ("a device", vec![(b"d", b'3', 0o644, b"", "")], "link"),
            ("setuid", vec![(b"p", b'0', 0o4755, b"e", "")], "setuid"),
            ("setgid", vec![(b"p", b'0', 0o2755, b"e", "")], "setuid"),
            ("sticky", vec![(b"s/", b'5', 0o1755, b"", "")], "sticky"),
            (
                "dot-dot",
                vec![(b"x/../../evil", b'0', 0o644, b"e", "")],
                "plain relative",
            ),
            (
                "absolute",
                vec![(b"/tmp/evil", b'0', 0o644, b"e", "")],
                "plain relative",
            ),
            (
                "a backslash",
                vec![(b"a\\b", b'0', 0o644, b"e", "")],
                "backslash",
            ),
            (
                "an 8.3 name",
                vec![(b"d/PACKAG~1/x", b'0', 0o644, b"e", "")],
                "short (8.3) name",
            ),
            (
                "a device name",
                vec![(b"d/CON.txt", b'0', 0o644, b"e", "")],
                "Windows cannot hold",
            ),
            (
                "a stream",
                vec![(b"d/a:b", b'0', 0o644, b"e", "")],
                "Windows cannot hold",
            ),
            (
                "a trailing dot",
                vec![(b"d/a.html.", b'0', 0o644, b"e", "")],
                "Windows cannot hold",
            ),
            (
                "a trailing space",
                vec![(b"d/a.html ", b'0', 0o644, b"e", "")],
                "Windows cannot hold",
            ),
            (
                "an angle bracket",
                vec![(b"d/a<b.js", b'0', 0o644, b"e", "")],
                "Windows cannot hold",
            ),
            (
                "case twins",
                vec![
                    (b"d/a.txt", b'0', 0o644, b"1", ""),
                    (b"d/A.txt", b'0', 0o644, b"2", ""),
                ],
                "differs only in case",
            ),
            (
                "case twins on the way",
                vec![
                    (b"x/a", b'0', 0o644, b"1", ""),
                    (b"X/b", b'0', 0o644, b"2", ""),
                ],
                "differs only in case",
            ),
            (
                "twice",
                vec![(b"a", b'0', 0o644, b"1", ""), (b"a", b'0', 0o644, b"2", "")],
                "there twice",
            ),
        ];
        for modes in [Modes::Private, Modes::ReadOnly, Modes::FromArchive] {
            for (what, entries, want) in &cases {
                let e = refused(entries, &strict(modes));
                assert!(e.contains(want), "{modes:?} {what}: {e}");
            }
        }
    }

    #[cfg(unix)]
    #[test]
    fn the_windows_name_rules_are_the_policys() {
        let entries: [Entry; 3] = [
            (b"d/a.html.", b'0', 0o644, b"1", ""),
            (b"d/a<b.js", b'0', 0o644, b"1", ""),
            (b"d/PACKAG~1", b'0', 0o644, b"1", ""),
        ];
        for entry in entries {
            let dest = temp("windows-names");
            let policy = Policy {
                windows_names: false,
                ..strict(Modes::Private)
            };
            let files = unpack(&targz(&[entry])[..], &dest, &policy, |_, _| Ok(())).unwrap();
            assert_eq!(files.len(), 1);
            fs::remove_dir_all(&dest).unwrap();
        }
    }

    #[cfg(unix)]
    #[test]
    fn a_folder_that_is_a_link_is_never_followed() {
        for modes in [Modes::Private, Modes::ReadOnly, Modes::FromArchive] {
            let base = temp("beneath");
            let (dest, outside) = (base.join("dest"), base.join("outside"));
            fs::create_dir_all(&dest).unwrap();
            fs::create_dir_all(&outside).unwrap();
            std::os::unix::fs::symlink(&outside, dest.join("ui")).unwrap();
            for entries in [
                vec![(&b"ui/x"[..], b'0', 0o644, &b"e"[..], "")],
                vec![
                    (&b"ui/sub/"[..], b'5', 0o755, &b""[..], ""),
                    (&b"ui/sub/x"[..], b'0', 0o644, &b"e"[..], ""),
                ],
            ] {
                let r = unpack(&targz(&entries)[..], &dest, &strict(modes), |_, _| Ok(()));
                assert!(r.is_err(), "{modes:?}");
                assert_eq!(fs::read_dir(&outside).unwrap().count(), 0, "{modes:?}");
            }
            fs::remove_dir_all(&base).unwrap();
        }
    }

    #[cfg(unix)]
    #[test]
    fn the_modes_say_what_a_file_ends_up_as() {
        use std::os::unix::fs::PermissionsExt;
        let entries: [Entry; 2] = [
            (b"run", b'0', 0o775, b"x", ""),
            (b"read", b'0', 0o664, b"x", ""),
        ];
        for (modes, run, read) in [
            (Modes::Private, 0o700, 0o600),
            (Modes::ReadOnly, 0o555, 0o444),
            (Modes::FromArchive, 0o755, 0o664 & 0o755 | 0o600),
        ] {
            let dest = temp("modes");
            let files = unpack(&targz(&entries)[..], &dest, &strict(modes), |_, _| Ok(())).unwrap();
            assert_eq!(
                files
                    .iter()
                    .map(|f| (f.path.as_str(), f.executable))
                    .collect::<Vec<_>>(),
                [("run", true), ("read", false)]
            );
            let mode = |n: &str| fs::metadata(dest.join(n)).unwrap().permissions().mode() & 0o7777;
            assert_eq!((mode("run"), mode("read")), (run, read), "{modes:?}");
            fs::remove_dir_all(&dest).unwrap();
        }
    }

    #[test]
    fn the_layout_decides_where_entries_may_go() {
        let dest = temp("layout");
        let entries: [Entry; 2] = [
            (b"ok/a", b'0', 0o644, b"1", ""),
            (b"other/b", b'0', 0o644, b"2", ""),
        ];
        let e = unpack(
            &targz(&entries)[..],
            &dest,
            &strict(Modes::Private),
            |names, _| {
                if names[0] == "ok" {
                    Ok(())
                } else {
                    Err(format!("{} is not in ok", names.join("/")))
                }
            },
        )
        .unwrap_err();
        assert_eq!(e, "the archive is refused: other/b is not in ok");
        fs::remove_dir_all(&dest).unwrap();
    }

    #[test]
    fn the_counts_and_sizes_are_limits_on_the_whole_archive() {
        let one: Entry = (b"a", b'0', 0o644, b"x", "");
        let policy = Policy {
            max_entries: 2,
            ..strict(Modes::Private)
        };
        let e = refused(
            &[
                one,
                (b"b", b'0', 0o644, b"x", ""),
                (b"c", b'0', 0o644, b"x", ""),
            ],
            &policy,
        );
        assert!(e.contains("more than 2 entries"), "{e}");
        let policy = Policy {
            max_stream: 1 << 20,
            max_file_bytes: 1 << 10,
            ..strict(Modes::Private)
        };
        let two_kib = vec![0u8; 2 << 10];
        let e = refused(&[(b"a", b'0', 0o644, &two_kib, "")], &policy);
        assert!(e.contains("unpacks to more than"), "{e}");
        let half = vec![0u8; 600];
        let e = refused(
            &[
                (b"a", b'0', 0o644, &half, ""),
                (b"b", b'0', 0o644, &half, ""),
            ],
            &policy,
        );
        assert!(e.contains("unpacks to more than"), "{e}");
        let policy = Policy {
            max_stream: 1 << 20,
            max_file_bytes: 1 << 30,
            ..strict(Modes::Private)
        };
        let big = vec![0u8; 2 << 20];
        let e = refused(&[(b"d/", b'5', 0o755, &big, "")], &policy);
        assert!(e.contains("unpacks to more than 1 MiB"), "{e}");
    }

    fn pax_sized(header_size: u64, pax_size: &str, data: &[u8]) -> Vec<u8> {
        let mut b = tar::Builder::new(Vec::new());
        b.append_pax_extensions([("size", pax_size.as_bytes())])
            .unwrap();
        let mut h = tar::Header::new_ustar();
        h.set_path("big").unwrap();
        h.set_entry_type(tar::EntryType::Regular);
        h.set_mode(0o644);
        h.set_size(header_size);
        h.set_cksum();
        b.append(&h, data).unwrap();
        let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
        gz.write_all(&b.into_inner().unwrap()).unwrap();
        gz.finish().unwrap()
    }

    #[test]
    fn a_pax_size_is_the_size_of_the_file_for_the_copy_and_the_caps() {
        let data = vec![7u8; 3000];
        let archive = pax_sized(5, "3000", &data);
        let dest = temp("pax");
        let files = unpack(&archive[..], &dest, &strict(Modes::Private), |_, _| Ok(())).unwrap();
        assert_eq!(files[0].size, 3000);
        assert_eq!(fs::read(dest.join("big")).unwrap(), data);
        fs::remove_dir_all(&dest).unwrap();
        let small = Policy {
            max_file_bytes: 1000,
            ..strict(Modes::Private)
        };
        let dest = temp("pax-capped");
        let e = unpack(&archive[..], &dest, &small, |_, _| Ok(())).unwrap_err();
        assert!(e.contains("unpacks to more than"), "{e}");
        fs::remove_dir_all(&dest).unwrap();
    }
}
