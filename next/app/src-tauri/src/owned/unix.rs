use super::Leader;
use std::fs::File;
use std::io::{self, Read};
use std::os::fd::AsRawFd;
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

pub(crate) use std::process::{Child, ChildStderr, ChildStdin, ChildStdout};

const TICK: Duration = Duration::from_millis(100);

pub(crate) fn leader(child: &Child) -> Leader {
    let mut info: libc::siginfo_t = unsafe { std::mem::zeroed() };
    let r = unsafe {
        libc::waitid(
            libc::P_PID,
            child.id() as libc::id_t,
            &mut info,
            libc::WEXITED | libc::WNOHANG | libc::WNOWAIT,
        )
    };
    match (r, unsafe { info.si_pid() }) {
        (0, 0) => Leader::Running,
        (0, _) => Leader::Exited,
        _ => Leader::Gone,
    }
}

pub(crate) fn term_group(child: &Child) -> bool {
    if leader(child) == Leader::Running {
        unsafe { libc::killpg(child.id() as libc::pid_t, libc::SIGTERM) };
    }
    true
}

pub(crate) fn term_process(child: &Child) -> bool {
    if leader(child) == Leader::Running {
        unsafe { libc::kill(child.id() as libc::pid_t, libc::SIGTERM) };
    }
    true
}

pub(crate) fn kill_group(child: &mut Child) {
    if leader(child) != Leader::Gone {
        unsafe { libc::killpg(child.id() as libc::pid_t, libc::SIGKILL) };
        let _ = child.kill();
    }
}

pub(crate) fn read_some(
    closed: &AtomicBool,
    r: &mut (impl Read + AsRawFd),
    buf: &mut [u8],
) -> Option<usize> {
    let fd = r.as_raw_fd();
    loop {
        if closed.load(Ordering::SeqCst) {
            return None;
        }
        let mut p = libc::pollfd {
            fd,
            events: libc::POLLIN,
            revents: 0,
        };
        let n = unsafe { libc::poll(&mut p, 1, TICK.as_millis() as i32) };
        if n < 0 && io::Error::last_os_error().kind() != io::ErrorKind::Interrupted {
            return None;
        }
        if n > 0 {
            return match r.read(buf) {
                Ok(0) | Err(_) => None,
                Ok(n) => Some(n),
            };
        }
    }
}

/// In a child between fork and exec. Nothing in it may allocate.
pub(crate) unsafe fn close_on_exec_from_3() -> io::Result<()> {
    #[cfg(target_os = "linux")]
    {
        if libc::syscall(
            libc::SYS_close_range,
            3u32,
            u32::MAX,
            libc::CLOSE_RANGE_CLOEXEC,
        ) != 0
        {
            return Err(io::Error::last_os_error());
        }
    }
    #[cfg(target_os = "macos")]
    {
        let max = libc::getdtablesize();
        let mut fd = 3;
        while fd < max {
            libc::fcntl(fd, libc::F_SETFD, libc::FD_CLOEXEC);
            fd += 1;
        }
    }
    Ok(())
}

pub(crate) unsafe fn end_with_parent(parent: libc::pid_t) -> io::Result<()> {
    let watcher = libc::getpid();
    match libc::fork() {
        -1 => Err(io::Error::last_os_error()),
        0 => {
            #[cfg(target_os = "linux")]
            if libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM) != 0 {
                return Err(io::Error::last_os_error());
            }
            if libc::getppid() != watcher {
                return Err(io::Error::from_raw_os_error(libc::ESRCH));
            }
            Ok(())
        }
        child => watch_for(parent, child),
    }
}

const GRACE_TICKS: u32 = 20;

unsafe fn watch_for(parent: libc::pid_t, child: libc::pid_t) -> ! {
    close_all();
    loop {
        if let Some(code) = ended(child) {
            libc::_exit(code);
        }
        if libc::getppid() != parent {
            libc::kill(child, libc::SIGTERM);
            for _ in 0..GRACE_TICKS {
                pause();
                if let Some(code) = ended(child) {
                    libc::_exit(code);
                }
            }
            libc::kill(child, libc::SIGKILL);
            let mut status = 0;
            libc::waitpid(child, &mut status, 0);
            libc::_exit(code_of(status));
        }
        pause();
    }
}

unsafe fn ended(child: libc::pid_t) -> Option<i32> {
    let mut status = 0;
    match libc::waitpid(child, &mut status, libc::WNOHANG) {
        0 => None,
        -1 if io::Error::last_os_error().raw_os_error() == Some(libc::EINTR) => None,
        -1 => Some(1),
        _ => Some(code_of(status)),
    }
}

fn code_of(status: libc::c_int) -> i32 {
    if libc::WIFEXITED(status) {
        libc::WEXITSTATUS(status)
    } else if libc::WIFSIGNALED(status) {
        128 + libc::WTERMSIG(status)
    } else {
        1
    }
}

unsafe fn pause() {
    let t = libc::timespec {
        tv_sec: 0,
        tv_nsec: TICK.as_nanos() as libc::c_long,
    };
    libc::nanosleep(&t, std::ptr::null_mut());
}

unsafe fn close_all() {
    #[cfg(target_os = "linux")]
    libc::syscall(libc::SYS_close_range, 0u32, u32::MAX, 0u32);
    #[cfg(not(target_os = "linux"))]
    for fd in 0..libc::getdtablesize() {
        libc::close(fd);
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Writers {
    Nobody,
    /// macOS makes `/Applications` root:admin 0775, and Homebrew makes the folders of its prefix
    /// the installing user's, group admin, 0775 when that user is an admin.
    Admins,
}

#[cfg(target_os = "linux")]
pub(crate) fn exec_target(f: &File, _: Writers) -> Result<PathBuf, String> {
    Ok(PathBuf::from(format!("/proc/self/fd/{}", f.as_raw_fd())))
}

/// Homebrew on Linux makes its folders the user's, in the user's group, group-writable, and a
/// umask of 002 (Debian's and Ubuntu's default for a user whose group is named as they are) makes
/// `~/.local/bin` and what npm or pipx install there 0775.
#[cfg(target_os = "linux")]
pub(crate) fn path_target(f: &File, path: &std::path::Path) -> Result<(), String> {
    path_target_by(f, path, &private_group)
}

#[cfg(target_os = "linux")]
pub(crate) fn path_target_by(
    f: &File,
    path: &std::path::Path,
    private: &dyn Fn(u32) -> bool,
) -> Result<(), String> {
    use std::ffi::OsString;
    use std::os::unix::fs::MetadataExt;
    use std::path::{Component, Path};
    const MAX_LINKS: usize = 40;
    const PROC_SUPER_MAGIC: libc::c_long = 0x9fa0;
    let me = unsafe { libc::geteuid() };
    let read = |p: &Path| std::fs::symlink_metadata(p).map_err(|e| format!("{}: {e}", p.display()));
    let refuse = |p: &Path, why: &str| {
        Err(format!(
            "{} {why}: a terminal runs a launch's program by its path, so no other user may be able to change it",
            p.display()
        ))
    };
    let writable = |p: &Path, why: &str, owner: u32| {
        Err(format!(
            "{} {why}: a terminal runs a launch's program by its path, so no other user may be able to change it ({})",
            p.display(),
            chmod_hint(p, owner == 0)
        ))
    };
    let others_write = |m: &std::fs::Metadata| {
        m.mode() & 0o002 != 0 || (m.mode() & 0o020 != 0 && !private(m.gid()))
    };
    let in_proc = |p: &Path| {
        let Ok(c) = std::ffi::CString::new(p.as_os_str().as_encoded_bytes()) else {
            return true;
        };
        let mut s: libc::statfs = unsafe { std::mem::zeroed() };
        unsafe {
            libc::statfs(c.as_ptr(), &mut s) != 0 || s.f_type as libc::c_long == PROC_SUPER_MAGIC
        }
    };
    if !path.is_absolute() {
        return refuse(path, "is not a full path");
    }
    let names = |p: &Path| -> Vec<OsString> {
        p.components()
            .rev()
            .filter_map(|c| match c {
                Component::Normal(n) => Some(n.to_os_string()),
                Component::ParentDir => Some("..".into()),
                _ => None,
            })
            .collect()
    };
    let mut todo = names(path);
    let mut at = PathBuf::from("/");
    let mut links = 0;
    loop {
        let m = read(&at)?;
        if m.uid() != 0 && m.uid() != me {
            return refuse(&at, "belongs to another user");
        }
        let Some(name) = todo.pop() else {
            if !m.file_type().is_file() {
                return refuse(&at, "is not a file");
            }
            if others_write(&m) {
                return writable(&at, "may be written by other users", m.uid());
            }
            let opened = f.metadata().map_err(|e| e.to_string())?;
            if !same(&m, &opened) {
                return Err(format!(
                    "{} is no longer the file that was confirmed",
                    path.display()
                ));
            }
            return Ok(());
        };
        if !m.is_dir() {
            return refuse(&at, "is not a folder");
        }
        if in_proc(&at) {
            return Err(format!(
                "{} is in the process file system, where a path leads elsewhere for the terminal \
                 than for the app: name the program by its own path",
                at.display()
            ));
        }
        if name == ".." {
            at.pop();
            continue;
        }
        if others_write(&m) && m.mode() & 0o1000 == 0 {
            return writable(&at, "may be changed by other users", m.uid());
        }
        let next = at.join(&name);
        let n = read(&next)?;
        if n.file_type().is_symlink() {
            if n.uid() != 0 && n.uid() != me {
                return refuse(&next, "belongs to another user");
            }
            links += 1;
            if links > MAX_LINKS {
                return refuse(path, "goes through too many links");
            }
            let target =
                std::fs::read_link(&next).map_err(|e| format!("{}: {e}", next.display()))?;
            if target.is_absolute() {
                at = PathBuf::from("/");
            }
            todo.extend(names(&target));
            continue;
        }
        at = next;
    }
}

#[cfg(target_os = "linux")]
pub(crate) fn chmod_hint(p: &std::path::Path, root: bool) -> String {
    let quoted = p.to_string_lossy().replace('\'', r"'\''");
    if root {
        format!("as root, `chmod g-w,o-w '{quoted}'` makes it root's alone")
    } else {
        format!("`chmod g-w,o-w '{quoted}'` makes it yours alone")
    }
}

#[cfg(target_os = "linux")]
pub(crate) struct Group<'a> {
    pub user: &'a str,
    pub primary: u32,
    pub name: &'a str,
    pub gid: u32,
    pub members: &'a [String],
    pub others_primary: &'a [u32],
    pub other_lines: &'a [u32],
}

/// `USERGROUPS_ENAB` and `pam_umask` make no promise about who else is in it.
#[cfg(target_os = "linux")]
pub(crate) fn private(g: &Group) -> bool {
    g.gid == g.primary
        && g.name == g.user
        && g.members.iter().all(|m| m == g.user)
        && !g.others_primary.contains(&g.gid)
        && !g.other_lines.contains(&g.gid)
}

/// `getpwent` and `getgrent` keep process-wide state, unsafe in the app's threads.
#[cfg(target_os = "linux")]
pub(crate) fn private_group(gid: u32) -> bool {
    use std::ffi::CStr;
    let me = unsafe { libc::geteuid() };
    let mut size = 16 << 10;
    let (user, primary, name, members) = loop {
        let mut pw: libc::passwd = unsafe { std::mem::zeroed() };
        let mut gr: libc::group = unsafe { std::mem::zeroed() };
        let mut pbuf = vec![0 as libc::c_char; size];
        let mut gbuf = vec![0 as libc::c_char; size];
        let mut pfound: *mut libc::passwd = std::ptr::null_mut();
        let mut gfound: *mut libc::group = std::ptr::null_mut();
        let (rp, rg) = unsafe {
            (
                libc::getpwuid_r(me, &mut pw, pbuf.as_mut_ptr(), pbuf.len(), &mut pfound),
                libc::getgrgid_r(gid, &mut gr, gbuf.as_mut_ptr(), gbuf.len(), &mut gfound),
            )
        };
        if (rp == libc::ERANGE || rg == libc::ERANGE) && size < 1 << 20 {
            size *= 2;
            continue;
        }
        if rp != 0 || rg != 0 || pfound.is_null() || gfound.is_null() {
            return false;
        }
        unsafe {
            let text = |p: *const libc::c_char| CStr::from_ptr(p).to_string_lossy().into_owned();
            let mut members = Vec::new();
            let mut m = gr.gr_mem;
            while !m.is_null() && !(*m).is_null() {
                members.push(text(*m));
                m = m.add(1);
            }
            break (text(pw.pw_name), pw.pw_gid, text(gr.gr_name), members);
        }
    };
    let entries = |file: &str, number: usize| -> Option<Vec<(String, u32)>> {
        let text = std::fs::read_to_string(file).ok()?;
        text.lines()
            .map(str::trim)
            .filter(|l| !l.is_empty() && !l.starts_with('#') && !l.starts_with(['+', '-']))
            .map(|l| {
                let f: Vec<&str> = l.split(':').collect();
                Some((f.first()?.to_string(), f.get(number)?.parse().ok()?))
            })
            .collect()
    };
    let (Some(users), Some(mut lines)) = (entries("/etc/passwd", 3), entries("/etc/group", 2))
    else {
        return false;
    };
    let others_primary: Vec<u32> = users
        .iter()
        .filter(|(u, _)| *u != user)
        .map(|(_, g)| *g)
        .collect();
    if let Some(i) = lines.iter().position(|(n, g)| *n == name && *g == gid) {
        lines.remove(i);
    }
    let other_lines: Vec<u32> = lines.iter().map(|(_, g)| *g).collect();
    private(&Group {
        user: &user,
        primary,
        name: &name,
        gid,
        members: &members,
        others_primary: &others_primary,
        other_lines: &other_lines,
    })
}

/// macOS cannot execute a descriptor, so the path f has now (`F_GETPATH`, links resolved).
#[cfg(target_os = "macos")]
pub(crate) fn exec_target(f: &File, writers: Writers) -> Result<PathBuf, String> {
    use std::os::unix::ffi::OsStrExt;
    let mut buf = vec![0u8; libc::MAXPATHLEN as usize];
    if unsafe { libc::fcntl(f.as_raw_fd(), libc::F_GETPATH, buf.as_mut_ptr()) } != 0 {
        return Err(format!(
            "finding the opened file's path: {}",
            io::Error::last_os_error()
        ));
    }
    let len = buf.iter().position(|b| *b == 0).unwrap_or(buf.len());
    let path = PathBuf::from(std::ffi::OsStr::from_bytes(&buf[..len]));
    secure(&path, writers)?;
    let now = std::fs::symlink_metadata(&path).map_err(|e| format!("{}: {e}", path.display()))?;
    let opened = f.metadata().map_err(|e| e.to_string())?;
    if !same(&now, &opened) {
        return Err(format!(
            "{} is no longer the file that was opened",
            path.display()
        ));
    }
    Ok(path)
}

fn same(a: &std::fs::Metadata, b: &std::fs::Metadata) -> bool {
    use std::os::unix::fs::MetadataExt;
    a.dev() == b.dev()
        && a.ino() == b.ino()
        && a.size() == b.size()
        && a.mode() == b.mode()
        && (a.mtime(), a.mtime_nsec()) == (b.mtime(), b.mtime_nsec())
        && (a.ctime(), a.ctime_nsec()) == (b.ctime(), b.ctime_nsec())
}

#[cfg(target_os = "macos")]
const BY_PATH: &str =
    "on macOS the app runs a program by its path, so no other user may be able to change it";

#[cfg(target_os = "macos")]
pub(crate) fn secure(path: &std::path::Path, writers: Writers) -> Result<(), String> {
    use std::os::unix::fs::MetadataExt;
    let me = unsafe { libc::geteuid() };
    let admin = match writers {
        Writers::Nobody => None,
        Writers::Admins => admin_gid(),
    };
    let trusted_owner = |uid: u32| uid == 0 || uid == me;
    let others_write = |sb: &libc::stat| sb.st_mode & 0o022 != 0;
    let admins_write =
        |sb: &libc::stat| sb.st_mode & 0o002 == 0 && admin.is_some_and(|g| sb.st_gid == g);
    let refuse = |p: &std::path::Path, why: &str| Err(format!("{} {why}: {BY_PATH}", p.display()));
    if !path.is_absolute() {
        return refuse(path, "is not a full path");
    }
    let mut parts: Vec<&std::path::Path> = path.ancestors().collect();
    parts.reverse();
    let file = parts.len() - 1;
    for (i, p) in parts.iter().enumerate() {
        let (sb, entries) =
            crate::private_macos::status(p).map_err(|e| format!("{}: {e}", p.display()))?;
        let kind = sb.st_mode & libc::S_IFMT;
        if kind == libc::S_IFLNK {
            return refuse(p, "is a link");
        }
        if let Some(volume) = ownership_ignored(p).map_err(|e| format!("{}: {e}", p.display()))? {
            return Err(ownership_refusal(p, &volume, BY_PATH));
        }
        if !trusted_owner(sb.st_uid) {
            return refuse(p, "belongs to another user");
        }
        let folder = i != file;
        if !folder {
            if kind != libc::S_IFREG {
                return refuse(p, "is not a file");
            }
            if others_write(&sb) {
                return refuse(p, "may be written by other users");
            }
        } else {
            if kind != libc::S_IFDIR {
                return refuse(p, "is not a folder");
            }
            if others_write(&sb) && !admins_write(&sb) {
                let sticky = sb.st_mode & 0o1000 != 0;
                let below = std::fs::symlink_metadata(parts[i + 1])
                    .map_err(|e| format!("{}: {e}", parts[i + 1].display()))?;
                if !(sticky && trusted_owner(below.uid())) {
                    return refuse(p, "may be changed by other users");
                }
            }
        }
        let group = if folder { admin } else { None };
        if let Some(e) = acl_refusal(p, &entries, folder, me, group) {
            return Err(e);
        }
    }
    Ok(())
}

/// `MNT_IGNORE_OWNERSHIP` in `statfs`'s `f_flags`, which Finder's "Ignore ownership on this
/// volume" sets (on by default for many external drives) and `hdiutil attach -owners off` too.
/// There macOS shows each file as owned by the volume's owner, or, when it has none, by user 99
/// (`_unknown`), which it reports to whoever asks as their own number, and lets them change the
/// file as its owner (xnu's `vnode_attr_handle_uid_and_gid`).
#[cfg(target_os = "macos")]
fn ownership_ignored(path: &std::path::Path) -> io::Result<Option<PathBuf>> {
    use std::os::unix::ffi::{OsStrExt, OsStringExt};
    let c = std::ffi::CString::new(path.as_os_str().as_bytes())
        .map_err(|_| io::Error::from(io::ErrorKind::InvalidInput))?;
    let mut s: libc::statfs = unsafe { std::mem::zeroed() };
    if unsafe { libc::statfs(c.as_ptr(), &mut s) } != 0 {
        return Err(io::Error::last_os_error());
    }
    if s.f_flags & libc::MNT_IGNORE_OWNERSHIP as u32 == 0 {
        return Ok(None);
    }
    let on: Vec<u8> = s
        .f_mntonname
        .iter()
        .take_while(|c| **c != 0)
        .map(|c| *c as u8)
        .collect();
    Ok(Some(PathBuf::from(std::ffi::OsString::from_vec(on))))
}

#[cfg(target_os = "macos")]
fn ownership_refusal(part: &std::path::Path, volume: &std::path::Path, why: &str) -> String {
    let v = shell_quoted(volume);
    format!(
        "{} is on the volume at {v}, which ignores ownership, so any user may change it: {why}; turn ownership on for that volume (in Finder, Get Info on it and clear \"Ignore ownership on this volume\", or run `sudo diskutil enableOwnership {v}`), or move the program to a volume that keeps ownership",
        shell_quoted(part)
    )
}

pub(crate) struct Successor {
    child: Child,
    reaped: bool,
}

impl Successor {
    pub(crate) fn start(
        program: &std::path::Path,
        args: &[std::ffi::OsString],
        lock: Option<(std::os::fd::RawFd, &str)>,
        after: Option<i32>,
    ) -> io::Result<Successor> {
        use std::os::unix::process::CommandExt;
        let mut c = match after {
            Some(pid) => {
                let mut c = std::process::Command::new("/bin/sh");
                c.arg("-c")
                    .arg(r#"p=$1; a=$2; shift 2; while kill -0 "$p" 2>/dev/null; do sleep 0.2; done; exec "$a" "$@""#)
                    .arg("sh")
                    .arg(pid.to_string())
                    .arg(program)
                    .args(args);
                c
            }
            None => {
                let mut c = std::process::Command::new(program);
                c.args(args);
                c
            }
        };
        c.process_group(0);
        match lock {
            Some((fd, env)) => {
                c.env(env, fd.to_string());
                unsafe {
                    c.pre_exec(move || {
                        let flags = libc::fcntl(fd, libc::F_GETFD);
                        if flags < 0
                            || libc::fcntl(fd, libc::F_SETFD, flags & !libc::FD_CLOEXEC) < 0
                        {
                            return Err(io::Error::last_os_error());
                        }
                        Ok(())
                    });
                }
            }
            None => {
                c.env_remove(crate::instance::LOCK_FD_ENV);
            }
        }
        Ok(Successor {
            child: c.spawn()?,
            reaped: false,
        })
    }

    pub(crate) fn try_wait(&mut self) -> io::Result<Option<std::process::ExitStatus>> {
        let r = self.child.try_wait();
        if matches!(r, Ok(Some(_))) {
            self.reaped = true;
        }
        r
    }

    pub(crate) fn end(mut self) {
        if !self.reaped {
            kill_group(&mut self.child);
            let _ = self.child.wait();
        }
    }

    pub(crate) fn release(self) {
        drop(self.child);
    }
}

/// A home folder carries `group:everyone deny delete`. An `OWNER@` entry (from a network volume)
/// fails too: its UUID reads as a group (number 10), not as the file's owner.
#[cfg(target_os = "macos")]
fn acl_refusal(
    path: &std::path::Path,
    entries: &[crate::private_macos::Entry],
    folder: bool,
    me: u32,
    admin: Option<u32>,
) -> Option<String> {
    use crate::private_macos::{Subject, FILE_CHANGES, FOLDER_CHANGES, READ_ONLY};
    let names = if folder { FOLDER_CHANGES } else { FILE_CHANGES };
    entries.iter().find_map(|e| {
        if !e.allow || e.only_inherit {
            return None;
        }
        let trusted = match e.subject {
            Subject::User(uid) => uid == 0 || uid == me,
            Subject::Group(gid) => admin == Some(gid),
            Subject::Unknown(_) => false,
        };
        let changes = e.rights & !READ_ONLY;
        if trusted || changes == 0 {
            return None;
        }
        let named = names.iter().fold(0, |all, (bit, _)| all | bit);
        let rights: Vec<String> = names
            .iter()
            .filter(|(bit, _)| changes & bit != 0)
            .map(|(_, name)| name.to_string())
            .chain(
                (0..64)
                    .filter(|n| changes & !named & (1u64 << n) != 0)
                    .map(|n| format!("bit {n}")),
            )
            .collect();
        let p = shell_quoted(path);
        Some(format!(
            "{} has an access list entry, #{i}, that lets {who} change it ({rights}): {BY_PATH}; remove that entry with `chmod -a# {i} {p}`, or every entry with `chmod -N {p}`",
            path.display(),
            i = e.index,
            who = e.subject,
            rights = rights.join(","),
        ))
    })
}

#[cfg(any(target_os = "macos", test))]
pub(crate) fn shell_quoted(path: &std::path::Path) -> String {
    format!("'{}'", path.display().to_string().replace('\'', r"'\''"))
}

#[cfg(target_os = "macos")]
fn admin_gid() -> Option<u32> {
    let mut size = 16 << 10;
    loop {
        let mut g: libc::group = unsafe { std::mem::zeroed() };
        let mut buf = vec![0 as libc::c_char; size];
        let mut found: *mut libc::group = std::ptr::null_mut();
        let r = unsafe {
            libc::getgrnam_r(
                c"admin".as_ptr(),
                &mut g,
                buf.as_mut_ptr(),
                buf.len(),
                &mut found,
            )
        };
        if r == libc::ERANGE && size < 1 << 20 {
            size *= 2;
            continue;
        }
        return (r == 0 && !found.is_null()).then_some(g.gr_gid);
    }
}
