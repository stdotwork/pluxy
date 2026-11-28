use crate::private_windows::{is_private, make_private, owned, Private};
use std::fs::{self, File};
use std::io::{self, Read, Write};
use std::mem::{offset_of, size_of};
use std::os::windows::ffi::OsStrExt;
use std::os::windows::fs::{MetadataExt, OpenOptionsExt};
use std::os::windows::io::{AsRawHandle, FromRawHandle};
use std::path::Path;
use std::ptr::{null, null_mut};
use windows_sys::Wdk::Foundation::OBJECT_ATTRIBUTES;
use windows_sys::Wdk::Storage::FileSystem::{
    FileRenameInformation, FileRenameInformationEx, NtCreateFile, NtSetInformationFile,
    FILE_CREATE, FILE_DIRECTORY_FILE, FILE_NON_DIRECTORY_FILE, FILE_OPEN, FILE_OPEN_REPARSE_POINT,
    FILE_RENAME_INFORMATION, FILE_RENAME_POSIX_SEMANTICS, FILE_RENAME_REPLACE_IF_EXISTS,
    FILE_SYNCHRONOUS_IO_NONALERT,
};
use windows_sys::Win32::Foundation::{
    RtlNtStatusToDosError, ERROR_INVALID_PARAMETER, ERROR_NOT_SUPPORTED, ERROR_NO_MORE_FILES,
    HANDLE, NTSTATUS, OBJ_CASE_INSENSITIVE, STATUS_INVALID_INFO_CLASS, STATUS_INVALID_PARAMETER,
    STATUS_NOT_SUPPORTED, UNICODE_STRING,
};
use windows_sys::Win32::Security::SECURITY_ATTRIBUTES;
use windows_sys::Win32::Storage::FileSystem::{
    CreateDirectoryW, FileDispositionInfo, FileDispositionInfoEx, FileFullDirectoryInfo,
    FileFullDirectoryRestartInfo, GetFileInformationByHandleEx, SetFileInformationByHandle, DELETE,
    FILE_ADD_FILE, FILE_ADD_SUBDIRECTORY, FILE_ATTRIBUTE_NORMAL, FILE_ATTRIBUTE_REPARSE_POINT,
    FILE_DELETE_CHILD, FILE_DISPOSITION_FLAG_DELETE, FILE_DISPOSITION_FLAG_POSIX_SEMANTICS,
    FILE_DISPOSITION_INFO, FILE_DISPOSITION_INFO_EX, FILE_FLAG_BACKUP_SEMANTICS,
    FILE_FLAG_OPEN_REPARSE_POINT, FILE_FULL_DIR_INFO, FILE_GENERIC_READ, FILE_GENERIC_WRITE,
    FILE_LIST_DIRECTORY, FILE_READ_ATTRIBUTES, FILE_SHARE_DELETE, FILE_SHARE_READ,
    FILE_SHARE_WRITE, FILE_TRAVERSE, READ_CONTROL, SYNCHRONIZE, WRITE_DAC,
};
use windows_sys::Win32::System::IO::IO_STATUS_BLOCK;

const FOLDER_ACCESS: u32 = FILE_LIST_DIRECTORY
    | FILE_TRAVERSE
    | FILE_ADD_FILE
    | FILE_ADD_SUBDIRECTORY
    | FILE_DELETE_CHILD
    | FILE_READ_ATTRIBUTES
    | READ_CONTROL
    | WRITE_DAC
    | SYNCHRONIZE;

pub(super) struct Folder(File);

fn handle(f: &File) -> HANDLE {
    f.as_raw_handle() as HANDLE
}

fn wide(s: &std::ffi::OsStr) -> Vec<u16> {
    s.encode_wide().collect()
}

pub(crate) fn at(
    dir: &File,
    name: &str,
    access: u32,
    share: u32,
    folder: bool,
    create: Option<&Private>,
) -> io::Result<File> {
    let mut name = wide(name.as_ref());
    let bytes = u16::try_from(name.len() * 2)
        .map_err(|_| io::Error::new(io::ErrorKind::InvalidInput, "the name is too long"))?;
    let us = UNICODE_STRING {
        Length: bytes,
        MaximumLength: bytes,
        Buffer: name.as_mut_ptr(),
    };
    let attributes = OBJECT_ATTRIBUTES {
        Length: size_of::<OBJECT_ATTRIBUTES>() as u32,
        RootDirectory: handle(dir),
        ObjectName: &us,
        Attributes: OBJ_CASE_INSENSITIVE,
        SecurityDescriptor: create.map_or(null(), |p| p.descriptor().cast_const().cast()),
        SecurityQualityOfService: null(),
    };
    let mut h: HANDLE = null_mut();
    let mut io = IO_STATUS_BLOCK::default();
    let kind = if folder {
        FILE_DIRECTORY_FILE
    } else {
        FILE_NON_DIRECTORY_FILE
    };
    let status = unsafe {
        NtCreateFile(
            &mut h,
            access | SYNCHRONIZE,
            &attributes,
            &mut io,
            null(),
            FILE_ATTRIBUTE_NORMAL,
            share,
            if create.is_some() {
                FILE_CREATE
            } else {
                FILE_OPEN
            },
            kind | FILE_OPEN_REPARSE_POINT | FILE_SYNCHRONOUS_IO_NONALERT,
            null(),
            0,
        )
    };
    if status < 0 {
        return Err(nt_error(status));
    }
    Ok(unsafe { File::from_raw_handle(h as _) })
}

fn nt_error(status: NTSTATUS) -> io::Error {
    let code = unsafe { RtlNtStatusToDosError(status) };
    io::Error::from_raw_os_error(code as i32)
}

fn is_link(f: &File) -> io::Result<bool> {
    Ok(f.metadata()?.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0)
}

fn not_ours(what: &str) -> String {
    format!("{what} is not a folder of this user's")
}

pub(crate) fn delete(f: &File) -> io::Result<()> {
    let ex = FILE_DISPOSITION_INFO_EX {
        Flags: FILE_DISPOSITION_FLAG_DELETE | FILE_DISPOSITION_FLAG_POSIX_SEMANTICS,
    };
    if unsafe {
        SetFileInformationByHandle(
            handle(f),
            FileDispositionInfoEx,
            (&ex as *const FILE_DISPOSITION_INFO_EX).cast(),
            size_of::<FILE_DISPOSITION_INFO_EX>() as u32,
        )
    } != 0
    {
        return Ok(());
    }
    let e = io::Error::last_os_error();
    if !matches!(e.raw_os_error(), Some(c) if c == ERROR_INVALID_PARAMETER as i32 || c == ERROR_NOT_SUPPORTED as i32)
    {
        return Err(e);
    }
    let plain = FILE_DISPOSITION_INFO { DeleteFile: true };
    if unsafe {
        SetFileInformationByHandle(
            handle(f),
            FileDispositionInfo,
            (&plain as *const FILE_DISPOSITION_INFO).cast(),
            size_of::<FILE_DISPOSITION_INFO>() as u32,
        )
    } != 0
    {
        Ok(())
    } else {
        Err(io::Error::last_os_error())
    }
}

/// Through `NtSetInformationFile`: `SetFileInformationByHandle` makes the name a full path from
/// the current folder, which a rename relative to a folder's handle refuses.
fn rename(f: &File, dir: &File, name: &str) -> io::Result<()> {
    let name = wide(name.as_ref());
    let at = offset_of!(FILE_RENAME_INFORMATION, FileName);
    let size = (at + name.len() * 2).max(size_of::<FILE_RENAME_INFORMATION>());
    let mut buf = vec![0u64; size.div_ceil(8)];
    let info = buf.as_mut_ptr() as *mut FILE_RENAME_INFORMATION;
    let set = |class, flags: Option<u32>| -> NTSTATUS {
        let mut io = IO_STATUS_BLOCK::default();
        unsafe {
            match flags {
                Some(flags) => (*info).Anonymous.Flags = flags,
                None => {
                    (*info).Anonymous.Flags = 0;
                    (*info).Anonymous.ReplaceIfExists = true;
                }
            }
            (*info).RootDirectory = handle(dir);
            (*info).FileNameLength = (name.len() * 2) as u32;
            std::ptr::copy_nonoverlapping(
                name.as_ptr(),
                (info as *mut u8).add(at) as *mut u16,
                name.len(),
            );
            NtSetInformationFile(handle(f), &mut io, info.cast(), size as u32, class)
        }
    };
    let status = set(
        FileRenameInformationEx,
        Some(FILE_RENAME_REPLACE_IF_EXISTS | FILE_RENAME_POSIX_SEMANTICS),
    );
    if status >= 0 {
        return Ok(());
    }
    if !matches!(
        status,
        STATUS_INVALID_INFO_CLASS | STATUS_INVALID_PARAMETER | STATUS_NOT_SUPPORTED
    ) {
        return Err(nt_error(status));
    }
    match set(FileRenameInformation, None) {
        s if s >= 0 => Ok(()),
        s => Err(nt_error(s)),
    }
}

impl Folder {
    fn checked(f: File, what: &str) -> Result<Folder, String> {
        let m = f.metadata().map_err(|e| format!("{what}: {e}"))?;
        let owner_ok = owned(&f).map_err(|e| format!("{what}: {e}"))?;
        if m.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0 || !m.is_dir() || !owner_ok {
            return Err(not_ours(what));
        }
        if !is_private(&f).map_err(|e| format!("{what}: {e}"))? {
            make_private(&f, true).map_err(|e| format!("{what}: {e}"))?;
        }
        Ok(Folder(f))
    }

    pub(super) fn root(path: &Path, create: bool) -> Result<Option<Folder>, String> {
        let what = path.display().to_string();
        if create {
            if let Some(parent) = path.parent() {
                fs::create_dir_all(parent).map_err(|e| format!("{}: {e}", parent.display()))?;
            }
            let private = Private::new(true).map_err(|e| format!("{what}: {e}"))?;
            let sa = SECURITY_ATTRIBUTES {
                nLength: size_of::<SECURITY_ATTRIBUTES>() as u32,
                lpSecurityDescriptor: private.descriptor(),
                bInheritHandle: 0,
            };
            let mut name = wide(path.as_os_str());
            name.push(0);
            if unsafe { CreateDirectoryW(name.as_ptr(), &sa) } == 0 {
                let e = io::Error::last_os_error();
                if e.kind() != io::ErrorKind::AlreadyExists {
                    return Err(format!("{what}: {e}"));
                }
            }
        }
        match fs::OpenOptions::new()
            .access_mode(FOLDER_ACCESS)
            .share_mode(FILE_SHARE_READ | FILE_SHARE_WRITE)
            .custom_flags(FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT)
            .open(path)
        {
            Ok(f) => Folder::checked(f, &what).map(Some),
            Err(e) if e.kind() == io::ErrorKind::NotFound && !create => Ok(None),
            Err(e) => Err(format!("{what}: {e}")),
        }
    }

    pub(super) fn folder(&self, name: &str, create: bool) -> Result<Option<Folder>, String> {
        super::check_name(name)?;
        if create {
            let private = Private::new(true).map_err(|e| format!("{name}: {e}"))?;
            match at(&self.0, name, FILE_READ_ATTRIBUTES, 0, true, Some(&private)) {
                Err(e) if e.kind() != io::ErrorKind::AlreadyExists => {
                    return Err(format!("{name}: {e}"))
                }
                _ => {}
            }
        }
        match at(
            &self.0,
            name,
            FOLDER_ACCESS,
            FILE_SHARE_READ | FILE_SHARE_WRITE,
            true,
            None,
        ) {
            Ok(f) => Folder::checked(f, name).map(Some),
            Err(e) if e.kind() == io::ErrorKind::NotFound && !create => Ok(None),
            Err(e) => Err(format!("{name}: {e}")),
        }
    }

    pub(super) fn read(&self, name: &str) -> Result<Option<Vec<u8>>, String> {
        super::check_name(name)?;
        let mut f = match at(
            &self.0,
            name,
            FILE_GENERIC_READ,
            FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
            false,
            None,
        ) {
            Ok(f) => f,
            Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(None),
            Err(e) => return Err(format!("{name}: {e}")),
        };
        let m = f.metadata().map_err(|e| e.to_string())?;
        if is_link(&f).map_err(|e| e.to_string())?
            || !m.is_file()
            || !is_private(&f).map_err(|e| format!("{name}: {e}"))?
        {
            return Err(format!(
                "{name} must be a file of this user's that no one else may read"
            ));
        }
        let mut b = Vec::new();
        f.read_to_end(&mut b).map_err(|e| e.to_string())?;
        Ok(Some(b))
    }

    pub(super) fn write(&self, name: &str, b: &[u8]) -> Result<(), String> {
        super::check_name(name)?;
        let tmp = format!(".{name}.{}.tmp", &crate::managed::random_key()[..16]);
        super::check_name(&tmp)?;
        let private = Private::new(false).map_err(|e| format!("{name}: {e}"))?;
        let mut f = at(
            &self.0,
            &tmp,
            FILE_GENERIC_WRITE | DELETE,
            FILE_SHARE_READ,
            false,
            Some(&private),
        )
        .map_err(|e| format!("{name}: {e}"))?;
        let done = f
            .write_all(b)
            .and_then(|_| f.sync_all())
            .and_then(|_| rename(&f, &self.0, name))
            .map_err(|e| format!("{name}: {e}"));
        if done.is_err() {
            let _ = delete(&f);
        }
        done
    }

    pub(super) fn remove(&self, name: &str) -> Result<(), String> {
        super::check_name(name)?;
        let f = match at(
            &self.0,
            name,
            DELETE | FILE_READ_ATTRIBUTES,
            FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
            false,
            None,
        ) {
            Ok(f) => f,
            Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(()),
            Err(e) => return Err(format!("{name}: {e}")),
        };
        delete(&f).map_err(|e| format!("{name}: {e}"))
    }

    pub(super) fn names(&self) -> Result<Vec<String>, String> {
        entries(&self.0)
            .map(|v| v.into_iter().map(|(name, _)| name).collect())
            .map_err(|e| e.to_string())
    }
}

pub(crate) fn entries(dir: &File) -> io::Result<Vec<(String, u32)>> {
    let mut out = Vec::new();
    let mut buf = vec![0u64; 8192];
    let mut class = FileFullDirectoryRestartInfo;
    loop {
        let got = unsafe {
            GetFileInformationByHandleEx(
                handle(dir),
                class,
                buf.as_mut_ptr().cast(),
                (buf.len() * 8) as u32,
            )
        };
        if got == 0 {
            let e = io::Error::last_os_error();
            if e.raw_os_error() == Some(ERROR_NO_MORE_FILES as i32) {
                return Ok(out);
            }
            return Err(e);
        }
        class = FileFullDirectoryInfo;
        let base = buf.as_ptr() as *const u8;
        let mut offset = 0usize;
        loop {
            let entry = unsafe { &*(base.add(offset) as *const FILE_FULL_DIR_INFO) };
            let name = unsafe {
                std::slice::from_raw_parts(
                    base.add(offset + offset_of!(FILE_FULL_DIR_INFO, FileName)) as *const u16,
                    entry.FileNameLength as usize / 2,
                )
            };
            let name = String::from_utf16_lossy(name);
            if name != "." && name != ".." {
                out.push((name, entry.FileAttributes));
            }
            if entry.NextEntryOffset == 0 {
                break;
            }
            offset += entry.NextEntryOffset as usize;
        }
    }
}
