use std::fs::{self, File, Metadata};
use std::io;
use std::path::Path;
use std::time::UNIX_EPOCH;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Id {
    volume: u64,
    file: u128,
}

pub fn mtime_ns(m: &Metadata) -> i64 {
    let Ok(t) = m.modified() else {
        return 0;
    };
    let ns = |d: std::time::Duration| i64::try_from(d.as_nanos()).unwrap_or(i64::MAX);
    match t.duration_since(UNIX_EPOCH) {
        Ok(d) => ns(d),
        Err(e) => ns(e.duration()).saturating_neg(),
    }
}

fn another_owner() -> io::Error {
    io::Error::new(io::ErrorKind::PermissionDenied, "owned by another account")
}

fn not_regular() -> io::Error {
    io::Error::new(io::ErrorKind::InvalidInput, "not a regular file")
}

pub fn open_regular(path: &Path) -> io::Result<File> {
    let file = imp::open_nofollow(path)?;
    if imp::regular(&file)? {
        Ok(file)
    } else {
        Err(not_regular())
    }
}

pub fn id_of(file: &File) -> io::Result<Id> {
    imp::id_of(file)
}

pub fn id_of_path(path: &Path) -> io::Result<Id> {
    imp::id_of_path(path)
}

pub fn create_private_dir(path: &Path) -> io::Result<()> {
    imp::create_private_dir(path)
}

/// Makes the folder and the parents it lacks, with mode 0700 on Unix. On Windows they take up their
/// parent's access list: nothing makes them private to the account.
pub fn create_dir_all_private_on_unix(path: &Path) -> io::Result<()> {
    imp::create_dir_all_private_on_unix(path)
}

/// On Windows, in a folder whose inherited entries deny OWNER RIGHTS the right to change an access
/// list, this (and `create_private_dir`) is refused with `PermissionDenied`
pub fn create_new_private(path: &Path) -> io::Result<File> {
    imp::create_new_private(path)
}

pub fn make_private(path: &Path) -> io::Result<()> {
    imp::make_private(path)
}

pub fn is_private(path: &Path) -> io::Result<bool> {
    imp::is_private(path)
}

pub fn make_private_open(file: &File) -> io::Result<()> {
    imp::make_private_open(file)
}

/// in the system's text form (SDDL), with whether it is protected (`D:P(…)`) or takes up its
/// folder's (`D:AI(…)`, inherited entries marked `ID`).
#[cfg(windows)]
pub fn access_list(file: &File) -> io::Result<String> {
    imp::access_list(file)
}

/// protected if it says so; else it takes up its folder's inheritable entries besides its own.
#[cfg(windows)]
pub fn set_access_list(file: &File, sddl: &str) -> io::Result<()> {
    imp::set_access_list(file, sddl)
}

#[cfg(windows)]
pub fn create_private_in(folder: &File, name: &std::ffi::OsStr) -> io::Result<File> {
    imp::create_private_in(folder, name)
}

#[cfg(windows)]
pub fn rename_open(file: &File, folder: &File, name: &std::ffi::OsStr) -> io::Result<()> {
    imp::rename_open(file, folder, name)
}

// https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file
pub fn windows_device_name(name: &str) -> bool {
    let stem = name
        .split('.')
        .next()
        .unwrap_or("")
        .trim_end_matches(' ')
        .to_ascii_uppercase();
    let numbered = |prefix: &str| {
        stem.strip_prefix(prefix).is_some_and(|n| {
            let mut c = n.chars();
            matches!(
                (c.next(), c.next()),
                (Some('1'..='9' | '¹' | '²' | '³'), None)
            )
        })
    };
    matches!(
        stem.as_str(),
        "CON" | "PRN" | "AUX" | "NUL" | "CONIN$" | "CONOUT$"
    ) || numbered("COM")
        || numbered("LPT")
}

pub fn windows_name_problem(name: &str) -> Option<&'static str> {
    if name.ends_with(['.', ' ']) {
        return Some("it ends in a dot or a blank, which Windows drops");
    }
    if name
        .chars()
        .any(|c| c.is_control() || matches!(c, ':' | '/' | '*' | '?' | '"' | '<' | '>' | '|'))
    {
        return Some("it holds a character Windows reserves (a colon names a stream of a file)");
    }
    if windows_device_name(name) {
        return Some("it is a device name");
    }
    None
}

#[cfg(windows)]
pub fn others_may_write(path: &Path) -> io::Result<bool> {
    imp::others_may_write(path)
}

#[cfg(windows)]
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Change {
    Any,
    /// Adding to it does not count, which Windows lets every account do in `C:\` and
    /// `C:\ProgramData`.
    Entries,
}

#[cfg(windows)]
pub fn others_may_change(file: &File, change: Change) -> io::Result<Option<String>> {
    imp::others_may_change(file, change)
}

#[cfg(any(windows, target_os = "macos"))]
pub struct Lock {
    _file: File,
    #[cfg(unix)]
    path: std::path::PathBuf,
}

#[cfg(target_os = "macos")]
impl Drop for Lock {
    fn drop(&mut self) {
        // Removed while still held, so no process can take it between the two.
        let _ = fs::remove_file(&self.path);
    }
}

#[cfg(any(windows, target_os = "macos"))]
pub fn create_locked(path: &Path) -> io::Result<Lock> {
    imp::create_locked(path)
}

#[cfg(any(windows, target_os = "macos"))]
pub fn take_lock(path: &Path) -> io::Result<Option<Lock>> {
    imp::take_lock(path)
}

#[cfg(all(unix, not(target_os = "macos")))]
pub struct DirLock {
    _folder: File,
}

/// Locks the folder itself: `Ok(None)` when another holder has it, when another user owns it, or
/// when `path` no longer names the folder that was opened, so the lock is never on a folder that
/// was removed or swapped.
#[cfg(all(unix, not(target_os = "macos")))]
pub fn lock_dir(path: &Path) -> io::Result<Option<DirLock>> {
    imp::lock_dir(path)
}

pub fn executable(path: &Path) -> bool {
    let Ok(m) = fs::metadata(path) else {
        return false;
    };
    if !m.is_file() {
        return false;
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        m.permissions().mode() & 0o111 != 0
    }
    #[cfg(windows)]
    {
        use std::io::Read;
        let named = path
            .extension()
            .and_then(|e| e.to_str())
            .is_some_and(|e| e.eq_ignore_ascii_case("exe") || e.eq_ignore_ascii_case("com"));
        let mut magic = [0u8; 2];
        named
            && File::open(path).is_ok_and(|mut f| f.read_exact(&mut magic).is_ok())
            && magic == *b"MZ"
    }
}

/// On Windows this does nothing: the file system logs a folder's entries itself, and a folder
/// cannot be flushed through a handle opened to read it.
pub fn sync_dir(path: &Path) -> io::Result<()> {
    #[cfg(unix)]
    return File::open(path).and_then(|d| d.sync_all());
    #[cfg(windows)]
    {
        let _ = path;
        Ok(())
    }
}

#[cfg(unix)]
mod imp {
    use super::*;
    use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt, PermissionsExt};

    pub fn open_nofollow(path: &Path) -> io::Result<File> {
        fs::OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK)
            .open(path)
    }

    pub fn regular(file: &File) -> io::Result<bool> {
        Ok(file.metadata()?.is_file())
    }

    fn id(m: &Metadata) -> Id {
        Id {
            volume: m.dev(),
            file: u128::from(m.ino()),
        }
    }

    pub fn id_of(file: &File) -> io::Result<Id> {
        Ok(id(&file.metadata()?))
    }

    pub fn id_of_path(path: &Path) -> io::Result<Id> {
        Ok(id(&fs::symlink_metadata(path)?))
    }

    pub fn create_private_dir(path: &Path) -> io::Result<()> {
        fs::DirBuilder::new().mode(0o700).create(path)
    }

    pub fn create_dir_all_private_on_unix(path: &Path) -> io::Result<()> {
        fs::DirBuilder::new()
            .recursive(true)
            .mode(0o700)
            .create(path)
    }

    pub fn create_new_private(path: &Path) -> io::Result<File> {
        fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(path)
    }

    fn a_link(e: io::Error) -> io::Error {
        if e.raw_os_error() == Some(libc::ELOOP) {
            io::Error::new(io::ErrorKind::InvalidInput, "a link")
        } else {
            e
        }
    }

    pub fn make_private(path: &Path) -> io::Result<()> {
        let f = open_nofollow(path).map_err(a_link)?;
        let m = f.metadata()?;
        if m.uid() != unsafe { libc::geteuid() } {
            return Err(another_owner());
        }
        let mode = if m.is_dir() {
            0o700
        } else if m.is_file() {
            0o600
        } else {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                "not a file or folder",
            ));
        };
        f.set_permissions(fs::Permissions::from_mode(mode))
    }

    pub fn make_private_open(f: &File) -> io::Result<()> {
        let m = f.metadata()?;
        if m.uid() != unsafe { libc::geteuid() } {
            return Err(another_owner());
        }
        let mode = if m.is_dir() {
            0o700
        } else if m.is_file() {
            0o600
        } else {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                "not a file or folder",
            ));
        };
        f.set_permissions(fs::Permissions::from_mode(mode))
    }

    pub fn is_private(path: &Path) -> io::Result<bool> {
        let m = fs::symlink_metadata(path)?;
        Ok(m.uid() == unsafe { libc::geteuid() } && m.permissions().mode() & 0o077 == 0)
    }

    #[cfg(not(target_os = "macos"))]
    pub fn lock_dir(path: &Path) -> io::Result<Option<DirLock>> {
        use std::os::fd::AsRawFd;
        let folder = match fs::OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_DIRECTORY | libc::O_NOFOLLOW)
            .open(path)
        {
            Ok(f) => f,
            Err(e)
                if matches!(
                    e.raw_os_error(),
                    Some(libc::ENOENT | libc::ENOTDIR | libc::ELOOP)
                ) =>
            {
                return Ok(None)
            }
            Err(e) => return Err(e),
        };
        if unsafe { libc::flock(folder.as_raw_fd(), libc::LOCK_EX | libc::LOCK_NB) } != 0 {
            let e = io::Error::last_os_error();
            return if e.raw_os_error() == Some(libc::EWOULDBLOCK) {
                Ok(None)
            } else {
                Err(e)
            };
        }
        let held = folder.metadata()?;
        match fs::symlink_metadata(path) {
            Ok(named)
                if named.dev() == held.dev()
                    && named.ino() == held.ino()
                    && held.uid() == unsafe { libc::geteuid() } =>
            {
                Ok(Some(DirLock { _folder: folder }))
            }
            _ => Ok(None),
        }
    }

    #[cfg(target_os = "macos")]
    pub fn create_locked(path: &Path) -> io::Result<Lock> {
        let file = fs::OpenOptions::new()
            .read(true)
            .write(true)
            .create_new(true)
            .mode(0o600)
            .custom_flags(libc::O_EXLOCK | libc::O_NONBLOCK | libc::O_NOFOLLOW)
            .open(path)?;
        Ok(Lock {
            _file: file,
            path: path.to_owned(),
        })
    }

    #[cfg(target_os = "macos")]
    pub fn take_lock(path: &Path) -> io::Result<Option<Lock>> {
        match fs::OpenOptions::new()
            .read(true)
            .custom_flags(libc::O_EXLOCK | libc::O_NONBLOCK | libc::O_NOFOLLOW)
            .open(path)
        {
            Ok(file) => Ok(Some(Lock {
                _file: file,
                path: path.to_owned(),
            })),
            Err(e) if e.raw_os_error() == Some(libc::EWOULDBLOCK) => Ok(None),
            Err(e) => Err(a_link(e)),
        }
    }
}

#[cfg(windows)]
mod imp {
    use super::*;
    use std::os::windows::ffi::OsStrExt;
    use std::os::windows::fs::{MetadataExt, OpenOptionsExt};
    use std::os::windows::io::{AsRawHandle, FromRawHandle};
    use std::ptr::{null, null_mut};
    use windows_sys::Wdk::Foundation::OBJECT_ATTRIBUTES;
    use windows_sys::Wdk::Storage::FileSystem::{
        FileRenameInformation, FileRenameInformationEx, NtCreateFile, NtSetInformationFile,
        FILE_CREATE, FILE_NON_DIRECTORY_FILE, FILE_OPEN_REPARSE_POINT, FILE_RENAME_INFORMATION,
        FILE_RENAME_POSIX_SEMANTICS, FILE_RENAME_REPLACE_IF_EXISTS, FILE_SYNCHRONOUS_IO_NONALERT,
    };
    use windows_sys::Win32::Foundation::{
        CloseHandle, LocalFree, RtlNtStatusToDosError, ERROR_ACCESS_DENIED,
        ERROR_SHARING_VIOLATION, ERROR_SUCCESS, GENERIC_READ, GENERIC_WRITE, HANDLE,
        INVALID_HANDLE_VALUE, NTSTATUS, OBJ_CASE_INSENSITIVE, STATUS_INVALID_INFO_CLASS,
        STATUS_INVALID_PARAMETER, STATUS_NOT_IMPLEMENTED, STATUS_NOT_SUPPORTED, UNICODE_STRING,
    };
    use windows_sys::Win32::Security::Authorization::{
        ConvertSecurityDescriptorToStringSecurityDescriptorW, ConvertSidToStringSidW,
        ConvertStringSecurityDescriptorToSecurityDescriptorW, ConvertStringSidToSidW,
        GetSecurityInfo, SetEntriesInAclW, SetSecurityInfo, EXPLICIT_ACCESS_W, NO_MULTIPLE_TRUSTEE,
        SDDL_REVISION_1, SET_ACCESS, SE_FILE_OBJECT, TRUSTEE_IS_SID, TRUSTEE_IS_USER,
        TRUSTEE_IS_WELL_KNOWN_GROUP, TRUSTEE_W,
    };
    use windows_sys::Win32::Security::{
        CreateWellKnownSid, EqualSid, GetAce, GetSecurityDescriptorControl,
        GetSecurityDescriptorDacl, GetTokenInformation, InitializeSecurityDescriptor,
        LookupAccountSidW, SetSecurityDescriptorControl, SetSecurityDescriptorDacl, TokenOwner,
        TokenUser, WinBuiltinAdministratorsSid, WinLocalSystemSid, ACCESS_ALLOWED_ACE, ACE_HEADER,
        ACL, DACL_SECURITY_INFORMATION, NO_INHERITANCE, OWNER_SECURITY_INFORMATION,
        PROTECTED_DACL_SECURITY_INFORMATION, PSECURITY_DESCRIPTOR, PSID, SECURITY_ATTRIBUTES,
        SECURITY_DESCRIPTOR, SECURITY_MAX_SID_SIZE, SE_DACL_PROTECTED,
        SUB_CONTAINERS_AND_OBJECTS_INHERIT, TOKEN_INFORMATION_CLASS, TOKEN_QUERY,
        UNPROTECTED_DACL_SECURITY_INFORMATION,
    };
    use windows_sys::Win32::Storage::FileSystem::{
        CreateDirectoryW, CreateFileW, FileIdInfo, GetFileInformationByHandle,
        GetFileInformationByHandleEx, GetFileType, BY_HANDLE_FILE_INFORMATION, CREATE_NEW, DELETE,
        FILE_ALL_ACCESS, FILE_ATTRIBUTE_NORMAL, FILE_ATTRIBUTE_REPARSE_POINT,
        FILE_FLAG_BACKUP_SEMANTICS, FILE_FLAG_DELETE_ON_CLOSE, FILE_FLAG_OPEN_REPARSE_POINT,
        FILE_ID_INFO, FILE_READ_ATTRIBUTES, FILE_SHARE_DELETE, FILE_SHARE_READ, FILE_SHARE_WRITE,
        FILE_TYPE_DISK, OPEN_EXISTING, READ_CONTROL, SYNCHRONIZE, WRITE_DAC,
    };
    use windows_sys::Win32::System::Threading::{GetCurrentProcess, OpenProcessToken};
    use windows_sys::Win32::System::IO::IO_STATUS_BLOCK;

    const ACCESS_ALLOWED: u8 = 0;
    const ACCESS_DENIED: u8 = 1;
    const SD_REVISION: u32 = 1;

    fn handle(f: &File) -> HANDLE {
        f.as_raw_handle() as HANDLE
    }

    fn win32(code: u32) -> io::Result<()> {
        if code == ERROR_SUCCESS {
            Ok(())
        } else {
            Err(io::Error::from_raw_os_error(code as i32))
        }
    }

    fn ok(b: windows_sys::core::BOOL) -> io::Result<()> {
        if b == 0 {
            Err(io::Error::last_os_error())
        } else {
            Ok(())
        }
    }

    fn refuse_link(m: &Metadata) -> io::Result<()> {
        if m.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0 {
            Err(io::Error::new(io::ErrorKind::InvalidInput, "a link"))
        } else {
            Ok(())
        }
    }

    fn wide(path: &Path) -> io::Result<Vec<u16>> {
        let w: Vec<u16> = path.as_os_str().encode_wide().collect();
        if w.contains(&0) {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                "a NUL in the path",
            ));
        }
        Ok(w.into_iter().chain([0]).collect())
    }

    fn created(h: HANDLE) -> io::Result<File> {
        if h == INVALID_HANDLE_VALUE {
            Err(io::Error::last_os_error())
        } else {
            Ok(unsafe { File::from_raw_handle(h as _) })
        }
    }

    pub fn open_nofollow(path: &Path) -> io::Result<File> {
        fs::OpenOptions::new()
            .read(true)
            .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT)
            .open(path)
    }

    pub fn regular(file: &File) -> io::Result<bool> {
        let m = file.metadata()?;
        Ok(m.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT == 0
            && m.is_file()
            && unsafe { GetFileType(handle(file)) } == FILE_TYPE_DISK)
    }

    pub fn id_of(file: &File) -> io::Result<Id> {
        let mut info = FILE_ID_INFO::default();
        let got = unsafe {
            GetFileInformationByHandleEx(
                handle(file),
                FileIdInfo,
                (&mut info as *mut FILE_ID_INFO).cast(),
                std::mem::size_of::<FILE_ID_INFO>() as u32,
            )
        };
        if got != 0 {
            return Ok(Id {
                volume: info.VolumeSerialNumber,
                file: u128::from_le_bytes(info.FileId.Identifier),
            });
        }
        // A file system with no 128-bit IDs (FAT32, exFAT): its 64-bit index
        let mut info = BY_HANDLE_FILE_INFORMATION::default();
        ok(unsafe { GetFileInformationByHandle(handle(file), &mut info) })?;
        Ok(Id {
            volume: u64::from(info.dwVolumeSerialNumber),
            file: u128::from(info.nFileIndexHigh) << 32 | u128::from(info.nFileIndexLow),
        })
    }

    fn open_itself(path: &Path, access: u32) -> io::Result<File> {
        fs::OpenOptions::new()
            .access_mode(access)
            .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT | FILE_FLAG_BACKUP_SEMANTICS)
            .open(path)
    }

    pub fn id_of_path(path: &Path) -> io::Result<Id> {
        id_of(&open_itself(path, FILE_READ_ATTRIBUTES)?)
    }

    pub fn create_private_dir(path: &Path) -> io::Result<()> {
        let name = wide(path)?;
        with_private(true, |sa| {
            ok(unsafe { CreateDirectoryW(name.as_ptr(), sa) })
        })
    }

    /// On Windows a new folder inherits its parent's access list
    pub fn create_dir_all_private_on_unix(path: &Path) -> io::Result<()> {
        fs::create_dir_all(path)
    }

    pub fn create_new_private(path: &Path) -> io::Result<File> {
        let name = wide(path)?;
        with_private(false, |sa| {
            created(unsafe {
                CreateFileW(
                    name.as_ptr(),
                    GENERIC_WRITE,
                    FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
                    sa,
                    CREATE_NEW,
                    FILE_ATTRIBUTE_NORMAL,
                    null_mut(),
                )
            })
        })
    }

    pub fn create_locked(path: &Path) -> io::Result<Lock> {
        let name = wide(path)?;
        let file = with_private(false, |sa| {
            created(unsafe {
                CreateFileW(
                    name.as_ptr(),
                    GENERIC_READ | GENERIC_WRITE | DELETE,
                    0,
                    sa,
                    CREATE_NEW,
                    FILE_ATTRIBUTE_NORMAL | FILE_FLAG_DELETE_ON_CLOSE,
                    null_mut(),
                )
            })
        })?;
        Ok(Lock { _file: file })
    }

    pub fn take_lock(path: &Path) -> io::Result<Option<Lock>> {
        let name = wide(path)?;
        let opened = created(unsafe {
            CreateFileW(
                name.as_ptr(),
                GENERIC_READ | DELETE,
                0,
                null(),
                OPEN_EXISTING,
                FILE_FLAG_DELETE_ON_CLOSE | FILE_FLAG_OPEN_REPARSE_POINT,
                null_mut(),
            )
        });
        match opened {
            Ok(file) => Ok(Some(Lock { _file: file })),
            // Held; or being removed by the process that held it (denied while removal is pending).
            Err(e)
                if e.raw_os_error() == Some(ERROR_SHARING_VIOLATION as i32)
                    || e.raw_os_error() == Some(ERROR_ACCESS_DENIED as i32) =>
            {
                Ok(None)
            }
            Err(e) => Err(e),
        }
    }

    pub fn make_private(path: &Path) -> io::Result<()> {
        let f = open_itself(path, FILE_READ_ATTRIBUTES | READ_CONTROL | WRITE_DAC)?;
        refuse_link(&f.metadata()?)?;
        make_private_open(&f)
    }

    pub fn make_private_open(f: &File) -> io::Result<()> {
        let m = f.metadata()?;
        refuse_link(&m)?;
        if !(m.is_dir() || m.is_file()) || unsafe { GetFileType(handle(f)) } != FILE_TYPE_DISK {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                "not a file or folder",
            ));
        }
        let user = TokenSid::user()?;
        let default_owner = TokenSid::default_owner()?;
        let system = System::sid()?;
        let (owner, _sd) = owner_of(f)?;
        if !owner_accepted(owner, &user, &default_owner, &system) {
            return Err(another_owner());
        }
        let acl = private_acl(&user, &system, m.is_dir())?;
        win32(unsafe {
            SetSecurityInfo(
                handle(f),
                SE_FILE_OBJECT,
                DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION,
                null_mut(),
                null_mut(),
                acl.0,
                null(),
            )
        })
    }

    pub fn access_list(f: &File) -> io::Result<String> {
        let mut sd: PSECURITY_DESCRIPTOR = null_mut();
        win32(unsafe {
            GetSecurityInfo(
                handle(f),
                SE_FILE_OBJECT,
                DACL_SECURITY_INFORMATION,
                null_mut(),
                null_mut(),
                null_mut(),
                null_mut(),
                &mut sd,
            )
        })?;
        let sd = Local(sd);
        let mut text: *mut u16 = null_mut();
        let mut len = 0u32;
        ok(unsafe {
            ConvertSecurityDescriptorToStringSecurityDescriptorW(
                sd.0,
                SDDL_REVISION_1,
                DACL_SECURITY_INFORMATION,
                &mut text,
                &mut len,
            )
        })?;
        let text = Local(text);
        let wide = unsafe { std::slice::from_raw_parts(text.0, len as usize) };
        // The text ends at its first NUL: the length the system gives may count more after it.
        let wide = &wide[..wide.iter().position(|&c| c == 0).unwrap_or(wide.len())];
        String::from_utf16(wide)
            .map_err(|_| io::Error::new(io::ErrorKind::InvalidData, "an access list not in UTF-16"))
    }

    pub fn set_access_list(f: &File, sddl: &str) -> io::Result<()> {
        let bad = || io::Error::new(io::ErrorKind::InvalidInput, "not an access list");
        let text: Vec<u16> = sddl.encode_utf16().chain([0]).collect();
        if text[..text.len() - 1].contains(&0) {
            return Err(bad());
        }
        let mut sd: PSECURITY_DESCRIPTOR = null_mut();
        ok(unsafe {
            ConvertStringSecurityDescriptorToSecurityDescriptorW(
                text.as_ptr(),
                SDDL_REVISION_1,
                &mut sd,
                null_mut(),
            )
        })?;
        let sd = Local(sd);
        let (mut present, mut defaulted) = (0, 0);
        let mut dacl: *mut ACL = null_mut();
        ok(unsafe { GetSecurityDescriptorDacl(sd.0, &mut present, &mut dacl, &mut defaulted) })?;
        // No list, or a NULL one (which allows everyone).
        if present == 0 || dacl.is_null() {
            return Err(bad());
        }
        let mut control = 0u16;
        let mut revision = 0u32;
        ok(unsafe { GetSecurityDescriptorControl(sd.0, &mut control, &mut revision) })?;
        let protection = if control & SE_DACL_PROTECTED != 0 {
            PROTECTED_DACL_SECURITY_INFORMATION
        } else {
            UNPROTECTED_DACL_SECURITY_INFORMATION
        };
        win32(unsafe {
            SetSecurityInfo(
                handle(f),
                SE_FILE_OBJECT,
                DACL_SECURITY_INFORMATION | protection,
                null_mut(),
                null_mut(),
                dacl,
                null(),
            )
        })
    }

    fn nt(status: NTSTATUS) -> io::Result<()> {
        if status >= 0 {
            Ok(())
        } else {
            Err(io::Error::from_raw_os_error(
                unsafe { RtlNtStatusToDosError(status) } as i32,
            ))
        }
    }

    fn single_name(name: &std::ffi::OsStr) -> io::Result<Vec<u16>> {
        let wide: Vec<u16> = name.encode_wide().collect();
        if wide.is_empty()
            || wide.contains(&0)
            || wide.iter().any(|c| *c == b'\\' as u16 || *c == b'/' as u16)
            || name == "."
            || name == ".."
        {
            return Err(io::Error::new(
                io::ErrorKind::InvalidInput,
                "not a file name",
            ));
        }
        Ok(wide)
    }

    pub fn create_private_in(folder: &File, name: &std::ffi::OsStr) -> io::Result<File> {
        let name = single_name(name)?;
        let len = u16::try_from(name.len() * 2)
            .map_err(|_| io::Error::new(io::ErrorKind::InvalidInput, "a name too long"))?;
        let object = UNICODE_STRING {
            Length: len,
            MaximumLength: len,
            Buffer: name.as_ptr() as *mut u16,
        };
        with_private(false, |sa| {
            let attributes = OBJECT_ATTRIBUTES {
                Length: std::mem::size_of::<OBJECT_ATTRIBUTES>() as u32,
                RootDirectory: handle(folder),
                ObjectName: &object,
                Attributes: OBJ_CASE_INSENSITIVE,
                SecurityDescriptor: unsafe { (*sa).lpSecurityDescriptor } as *const _,
                SecurityQualityOfService: null(),
            };
            let mut h: HANDLE = null_mut();
            let mut status = IO_STATUS_BLOCK::default();
            nt(unsafe {
                NtCreateFile(
                    &mut h,
                    GENERIC_READ | GENERIC_WRITE | DELETE | WRITE_DAC | SYNCHRONIZE,
                    &attributes,
                    &mut status,
                    null(),
                    FILE_ATTRIBUTE_NORMAL,
                    0,
                    FILE_CREATE,
                    FILE_NON_DIRECTORY_FILE
                        | FILE_SYNCHRONOUS_IO_NONALERT
                        | FILE_OPEN_REPARSE_POINT,
                    null(),
                    0,
                )
            })?;
            Ok(unsafe { File::from_raw_handle(h as _) })
        })
    }

    pub fn rename_open(f: &File, folder: &File, name: &std::ffi::OsStr) -> io::Result<()> {
        let name = single_name(name)?;
        // The native call: the Win32 one takes no folder handle (RootDirectory must be null).
        let head = std::mem::offset_of!(FILE_RENAME_INFORMATION, FileName);
        let bytes = (head + name.len() * 2).max(std::mem::size_of::<FILE_RENAME_INFORMATION>());
        // u64s keep the structure's handle field aligned.
        let mut buf = vec![0u64; bytes.div_ceil(8)];
        let info = buf.as_mut_ptr() as *mut FILE_RENAME_INFORMATION;
        let rename = |class, posix: bool| unsafe {
            if posix {
                (*info).Anonymous.Flags =
                    FILE_RENAME_REPLACE_IF_EXISTS | FILE_RENAME_POSIX_SEMANTICS;
            } else {
                (*info).Anonymous.Flags = 0;
                (*info).Anonymous.ReplaceIfExists = true;
            }
            (*info).RootDirectory = handle(folder);
            (*info).FileNameLength = (name.len() * 2) as u32;
            std::ptr::copy_nonoverlapping(
                name.as_ptr(),
                std::ptr::addr_of_mut!((*info).FileName) as *mut u16,
                name.len(),
            );
            let mut status = IO_STATUS_BLOCK::default();
            NtSetInformationFile(
                handle(f),
                &mut status,
                info as *const core::ffi::c_void,
                bytes as u32,
                class,
            )
        };
        // POSIX semantics (the name is replaced even while another program has the old file
        // open) where the file system has them; else the classic rename, which replaces too.
        let status = rename(FileRenameInformationEx, true);
        if [
            STATUS_INVALID_PARAMETER,
            STATUS_INVALID_INFO_CLASS,
            STATUS_NOT_SUPPORTED,
            STATUS_NOT_IMPLEMENTED,
        ]
        .contains(&status)
        {
            return nt(rename(FileRenameInformation, false));
        }
        nt(status)
    }

    struct TokenSid(Vec<u64>);

    impl TokenSid {
        fn user() -> io::Result<TokenSid> {
            TokenSid::query(TokenUser)
        }

        fn default_owner() -> io::Result<TokenSid> {
            TokenSid::query(TokenOwner)
        }

        fn query(class: TOKEN_INFORMATION_CLASS) -> io::Result<TokenSid> {
            let mut token: HANDLE = null_mut();
            if unsafe { OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &mut token) } == 0 {
                return Err(io::Error::last_os_error());
            }
            let mut len = 0u32;
            unsafe { GetTokenInformation(token, class, null_mut(), 0, &mut len) };
            // u64s keep the structure's pointer field aligned.
            let mut buf = vec![0u64; (len as usize).div_ceil(8).max(1)];
            let got = unsafe {
                GetTokenInformation(token, class, buf.as_mut_ptr().cast(), len, &mut len)
            };
            let err = io::Error::last_os_error();
            unsafe { CloseHandle(token) };
            if got == 0 {
                return Err(err);
            }
            Ok(TokenSid(buf))
        }

        /// TOKEN_USER and TOKEN_OWNER both start with the SID's pointer.
        fn sid(&self) -> PSID {
            unsafe { *(self.0.as_ptr() as *const PSID) }
        }
    }

    fn owner_accepted(
        owner: PSID,
        user: &TokenSid,
        default_owner: &TokenSid,
        system: &System,
    ) -> bool {
        !owner.is_null()
            && unsafe {
                EqualSid(owner, user.sid()) != 0
                    || EqualSid(owner, default_owner.sid()) != 0
                    || EqualSid(owner, system.ptr()) != 0
            }
    }

    struct System([u64; SECURITY_MAX_SID_SIZE.div_ceil(8) as usize]);

    impl System {
        fn sid() -> io::Result<System> {
            let mut s = System([0; SECURITY_MAX_SID_SIZE.div_ceil(8) as usize]);
            let mut len = SECURITY_MAX_SID_SIZE;
            ok(unsafe {
                CreateWellKnownSid(
                    WinLocalSystemSid,
                    null_mut(),
                    s.0.as_mut_ptr().cast(),
                    &mut len,
                )
            })?;
            Ok(s)
        }

        fn ptr(&self) -> PSID {
            self.0.as_ptr() as PSID
        }
    }

    struct Local<T>(*mut T);

    impl<T> Drop for Local<T> {
        fn drop(&mut self) {
            unsafe { LocalFree(self.0.cast()) };
        }
    }

    fn private_acl(user: &TokenSid, system: &System, folder: bool) -> io::Result<Local<ACL>> {
        acl_of(user, system, folder, FILE_ALL_ACCESS)
    }

    fn acl_of(
        user: &TokenSid,
        system: &System,
        folder: bool,
        access: u32,
    ) -> io::Result<Local<ACL>> {
        let inheritance = if folder {
            SUB_CONTAINERS_AND_OBJECTS_INHERIT
        } else {
            NO_INHERITANCE
        };
        let entry = |sid: PSID, kind| EXPLICIT_ACCESS_W {
            grfAccessPermissions: access,
            grfAccessMode: SET_ACCESS,
            grfInheritance: inheritance,
            Trustee: TRUSTEE_W {
                pMultipleTrustee: null_mut(),
                MultipleTrusteeOperation: NO_MULTIPLE_TRUSTEE,
                TrusteeForm: TRUSTEE_IS_SID,
                TrusteeType: kind,
                ptstrName: sid.cast(),
            },
        };
        let entries = [
            entry(user.sid(), TRUSTEE_IS_USER),
            entry(system.ptr(), TRUSTEE_IS_WELL_KNOWN_GROUP),
        ];
        let mut acl: *mut ACL = null_mut();
        win32(unsafe { SetEntriesInAclW(2, entries.as_ptr(), null(), &mut acl) })?;
        Ok(Local(acl))
    }

    fn with_private<T>(
        folder: bool,
        make: impl FnOnce(*const SECURITY_ATTRIBUTES) -> io::Result<T>,
    ) -> io::Result<T> {
        let user = TokenSid::user()?;
        let system = System::sid()?;
        let acl = private_acl(&user, &system, folder)?;
        let mut sd = SECURITY_DESCRIPTOR::default();
        let psd: PSECURITY_DESCRIPTOR = (&mut sd as *mut SECURITY_DESCRIPTOR).cast();
        ok(unsafe { InitializeSecurityDescriptor(psd, SD_REVISION) })?;
        ok(unsafe { SetSecurityDescriptorDacl(psd, 1, acl.0, 0) })?;
        ok(unsafe { SetSecurityDescriptorControl(psd, SE_DACL_PROTECTED, SE_DACL_PROTECTED) })?;
        let sa = SECURITY_ATTRIBUTES {
            nLength: std::mem::size_of::<SECURITY_ATTRIBUTES>() as u32,
            lpSecurityDescriptor: psd,
            bInheritHandle: 0,
        };
        make(&sa)
    }

    fn owner_of(f: &File) -> io::Result<(PSID, Local<core::ffi::c_void>)> {
        let mut owner: PSID = null_mut();
        let mut sd: PSECURITY_DESCRIPTOR = null_mut();
        win32(unsafe {
            GetSecurityInfo(
                handle(f),
                SE_FILE_OBJECT,
                OWNER_SECURITY_INFORMATION,
                &mut owner,
                null_mut(),
                null_mut(),
                null_mut(),
                &mut sd,
            )
        })?;
        Ok((owner, Local(sd)))
    }

    const INHERIT_ONLY: u8 = 0x08;
    /// `FILE_WRITE_DATA`, `FILE_APPEND_DATA`, `FILE_DELETE_CHILD`, `DELETE`, `WRITE_DAC`,
    /// `WRITE_OWNER`, `GENERIC_ALL`, `GENERIC_WRITE`.
    const WRITE_RIGHTS: u32 =
        0x2 | 0x4 | 0x40 | 0x1_0000 | 0x4_0000 | 0x8_0000 | 0x1000_0000 | 0x4000_0000;

    /// `FILE_DELETE_CHILD`, `DELETE`, `WRITE_DAC`, `WRITE_OWNER`, `GENERIC_ALL`.
    const ENTRY_RIGHTS: u32 = 0x40 | 0x1_0000 | 0x4_0000 | 0x8_0000 | 0x1000_0000;

    fn administrators() -> io::Result<System> {
        let mut s = System([0; SECURITY_MAX_SID_SIZE.div_ceil(8) as usize]);
        let mut len = SECURITY_MAX_SID_SIZE;
        ok(unsafe {
            CreateWellKnownSid(
                WinBuiltinAdministratorsSid,
                null_mut(),
                s.0.as_mut_ptr().cast(),
                &mut len,
            )
        })?;
        Ok(s)
    }

    /// the service SID of `NT SERVICE\TrustedInstaller`, which owns and may change Windows' own
    /// files and folders, `C:\` and `C:\Program Files` among them.
    const TRUSTED_INSTALLER: &str =
        "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464";

    fn trusted_installer() -> io::Result<Local<core::ffi::c_void>> {
        let name: Vec<u16> = TRUSTED_INSTALLER.encode_utf16().chain([0]).collect();
        let mut sid: PSID = null_mut();
        ok(unsafe { ConvertStringSidToSidW(name.as_ptr(), &mut sid) })?;
        Ok(Local(sid))
    }

    fn shown(sid: PSID) -> String {
        let mut text: windows_sys::core::PWSTR = null_mut();
        let id = if unsafe { ConvertSidToStringSidW(sid, &mut text) } != 0 {
            let _text = Local(text);
            let len = (0..).take_while(|&i| unsafe { *text.add(i) } != 0).count();
            String::from_utf16_lossy(unsafe { std::slice::from_raw_parts(text, len) })
        } else {
            "an unreadable SID".to_string()
        };
        let (mut name, mut domain) = ([0u16; 256], [0u16; 256]);
        let (mut name_len, mut domain_len) = (name.len() as u32, domain.len() as u32);
        let mut kind = 0;
        let found = unsafe {
            LookupAccountSidW(
                null(),
                sid,
                name.as_mut_ptr(),
                &mut name_len,
                domain.as_mut_ptr(),
                &mut domain_len,
                &mut kind,
            )
        } != 0;
        if !found {
            return id;
        }
        let name = String::from_utf16_lossy(&name[..name_len as usize]);
        let domain = String::from_utf16_lossy(&domain[..domain_len as usize]);
        if domain.is_empty() {
            format!("{name} ({id})")
        } else {
            format!(r"{domain}\{name} ({id})")
        }
    }

    pub fn others_may_write(path: &Path) -> io::Result<bool> {
        let f = open_itself(path, FILE_READ_ATTRIBUTES | READ_CONTROL)?;
        Ok(others(&f, WRITE_RIGHTS, false)?.is_some())
    }

    pub fn others_may_change(f: &File, change: Change) -> io::Result<Option<String>> {
        let rights = match change {
            Change::Any => WRITE_RIGHTS,
            Change::Entries => ENTRY_RIGHTS,
        };
        others(f, rights, true)
    }

    fn others(f: &File, rights: u32, installer: bool) -> io::Result<Option<String>> {
        let user = TokenSid::user()?;
        let default_owner = TokenSid::default_owner()?;
        let system = System::sid()?;
        let admins = administrators()?;
        let installer = if installer {
            Some(trusted_installer()?)
        } else {
            None
        };
        let mut owner: PSID = null_mut();
        let mut dacl: *mut ACL = null_mut();
        let mut sd: PSECURITY_DESCRIPTOR = null_mut();
        win32(unsafe {
            GetSecurityInfo(
                handle(f),
                SE_FILE_OBJECT,
                OWNER_SECURITY_INFORMATION | DACL_SECURITY_INFORMATION,
                &mut owner,
                null_mut(),
                &mut dacl,
                null_mut(),
                &mut sd,
            )
        })?;
        let _sd = Local(sd);
        let installed = |sid: PSID| {
            installer
                .as_ref()
                .is_some_and(|i| unsafe { EqualSid(sid, i.0) } != 0)
        };
        let trusted = |sid: PSID| unsafe {
            EqualSid(sid, user.sid()) != 0
                || EqualSid(sid, system.ptr()) != 0
                || EqualSid(sid, admins.ptr()) != 0
        } || installed(sid);
        if owner.is_null() {
            return Ok(Some("has no owner".into()));
        }
        if !(owner_accepted(owner, &user, &default_owner, &system)
            || unsafe { EqualSid(owner, admins.ptr()) } != 0
            || installed(owner))
        {
            return Ok(Some(format!("is owned by {}", shown(owner))));
        }
        if dacl.is_null() {
            return Ok(Some(
                "has no access list, which lets everyone change it".into(),
            ));
        }
        for i in 0..u32::from(unsafe { (*dacl).AceCount }) {
            let mut ace: *mut core::ffi::c_void = null_mut();
            if unsafe { GetAce(dacl, i, &mut ace) } == 0 {
                return Ok(Some(format!(
                    "has an access list entry ({i}) that cannot be read"
                )));
            }
            let header = unsafe { &*(ace as *const ACE_HEADER) };
            if header.AceFlags & INHERIT_ONLY != 0 || header.AceType == ACCESS_DENIED {
                continue;
            }
            if header.AceType != ACCESS_ALLOWED {
                return Ok(Some(format!(
                    "has an access list entry of a kind pluxy does not read (type {})",
                    header.AceType
                )));
            }
            let allowed = unsafe { &*(ace as *const ACCESS_ALLOWED_ACE) };
            let sid = unsafe { std::ptr::addr_of!((*(ace as *const ACCESS_ALLOWED_ACE)).SidStart) }
                as PSID;
            if allowed.Mask & rights != 0 && !trusted(sid) {
                return Ok(Some(format!(
                    "has an access list entry that lets {} change it (rights {:#x})",
                    shown(sid),
                    allowed.Mask
                )));
            }
        }
        Ok(None)
    }

    pub fn is_private(path: &Path) -> io::Result<bool> {
        let f = open_itself(path, FILE_READ_ATTRIBUTES | READ_CONTROL)?;
        let user = TokenSid::user()?;
        let default_owner = TokenSid::default_owner()?;
        let system = System::sid()?;
        let mut owner: PSID = null_mut();
        let mut dacl: *mut ACL = null_mut();
        let mut sd: PSECURITY_DESCRIPTOR = null_mut();
        win32(unsafe {
            GetSecurityInfo(
                handle(&f),
                SE_FILE_OBJECT,
                OWNER_SECURITY_INFORMATION | DACL_SECURITY_INFORMATION,
                &mut owner,
                null_mut(),
                &mut dacl,
                null_mut(),
                &mut sd,
            )
        })?;
        let sd = Local(sd);
        let ours = |sid: PSID| unsafe {
            EqualSid(sid, user.sid()) != 0 || EqualSid(sid, system.ptr()) != 0
        };
        let mut control = 0u16;
        let mut revision = 0u32;
        ok(unsafe { GetSecurityDescriptorControl(sd.0, &mut control, &mut revision) })?;
        if !owner_accepted(owner, &user, &default_owner, &system)
            || control & SE_DACL_PROTECTED == 0
            || dacl.is_null()
        {
            return Ok(false);
        }
        for i in 0..u32::from(unsafe { (*dacl).AceCount }) {
            let mut ace: *mut core::ffi::c_void = null_mut();
            if unsafe { GetAce(dacl, i, &mut ace) } == 0 {
                return Ok(false);
            }
            let header = unsafe { &*(ace as *const ACE_HEADER) };
            if header.AceType == ACCESS_ALLOWED {
                let sid =
                    unsafe { std::ptr::addr_of!((*(ace as *const ACCESS_ALLOWED_ACE)).SidStart) }
                        as PSID;
                if !ours(sid) {
                    return Ok(false);
                }
            } else if header.AceType != ACCESS_DENIED {
                return Ok(false);
            }
        }
        Ok(true)
    }
}

#[cfg(test)]
mod tests;
