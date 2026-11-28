use pluxy_files::Change;
use std::fs::{File, OpenOptions};
use std::os::windows::fs::{FileExt, MetadataExt, OpenOptionsExt};
use std::os::windows::io::AsRawHandle;
use std::path::{Path, PathBuf};
use windows_sys::Win32::Foundation::HANDLE;
use windows_sys::Win32::Storage::FileSystem::{
    GetFinalPathNameByHandleW, FILE_ATTRIBUTE_REPARSE_POINT, FILE_FLAG_BACKUP_SEMANTICS,
    FILE_FLAG_OPEN_REPARSE_POINT, FILE_NAME_NORMALIZED, FILE_SHARE_READ, FILE_SHARE_WRITE,
    VOLUME_NAME_DOS,
};

pub struct Held {
    pub path: PathBuf,
    _file: File,
    _folders: Vec<File>,
}

fn quoted(p: &Path) -> String {
    format!("\"{}\"", p.display())
}

pub fn hold(program: &str) -> Result<Held, String> {
    let path = Path::new(program);
    let refuse = |p: &Path, why: &str| Err(format!("{} {why}", quoted(p)));
    if !path.is_absolute() {
        return refuse(path, "is not a full path");
    }
    let file = OpenOptions::new()
        .read(true)
        .share_mode(FILE_SHARE_READ)
        .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT)
        .open(path)
        .map_err(|e| format!("{} could not be opened: {e}", quoted(path)))?;
    let m = file
        .metadata()
        .map_err(|e| format!("{}: {e}", quoted(path)))?;
    if m.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0 {
        return refuse(path, "is a link");
    }
    if !m.is_file() {
        return refuse(path, "is not a file");
    }
    image(&file, path)?;
    let mut folders = Vec::new();
    for d in path.ancestors().skip(1) {
        let f = OpenOptions::new()
            .read(true)
            .share_mode(FILE_SHARE_READ | FILE_SHARE_WRITE)
            .custom_flags(FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT)
            .open(d)
            .map_err(|e| format!("{} could not be opened: {e}", quoted(d)))?;
        let m = f.metadata().map_err(|e| format!("{}: {e}", quoted(d)))?;
        if m.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0 {
            return refuse(d, "is a link or a junction");
        }
        if !m.is_dir() {
            return refuse(d, "is not a folder");
        }
        folders.push((d, f));
    }
    if final_path(&file)? != program {
        return refuse(
            path,
            "is not the program's own path: a link, a junction or a short name is on the way, or it was moved",
        );
    }
    for (d, f) in &folders {
        if d.as_os_str() != final_path(f)?.as_str() {
            return refuse(d, "is no longer the folder on the program's path");
        }
    }
    let same = matches!(
        (pluxy_files::id_of(&file), pluxy_files::id_of_path(path)),
        (Ok(a), Ok(b)) if a == b
    );
    if !same {
        return refuse(path, "is no longer the file that was opened");
    }
    // std's `Command` runs `<program>.exe`, when there is one, in place of a program not named
    // `.exe` (a `.com`).
    if !program.to_ascii_lowercase().ends_with(".exe") {
        let twin = PathBuf::from(format!("{program}.exe"));
        match twin.symlink_metadata() {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
            Ok(_) => return refuse(&twin, "is there, and would run in place of the program"),
            Err(e) => return refuse(&twin, &format!("could not be checked: {e}")),
        }
    }
    let others =
        |f: &File, p: &Path, change: Change| match pluxy_files::others_may_change(f, change) {
            Ok(None) => Ok(()),
            Ok(Some(why)) => Err(format!(
                "{} may be changed by another account: it {why}",
                quoted(p)
            )),
            Err(e) => Err(format!(
                "{}: could not read who may change it ({e})",
                quoted(p)
            )),
        };
    others(&file, path, Change::Any)?;
    for (i, (d, f)) in folders.iter().enumerate() {
        others(f, d, if i == 0 { Change::Any } else { Change::Entries })?;
    }
    Ok(Held {
        path: path.to_path_buf(),
        _file: file,
        _folders: folders.into_iter().map(|(_, f)| f).collect(),
    })
}

/// what `CreateProcessW` runs itself, never a script it would hand to `cmd.exe`
fn image(f: &File, path: &Path) -> Result<(), String> {
    let named = path
        .extension()
        .and_then(|e| e.to_str())
        .is_some_and(|e| e.eq_ignore_ascii_case("exe") || e.eq_ignore_ascii_case("com"));
    let mut b = [0u8; 2];
    let mz = f.seek_read(&mut b, 0).ok() == Some(2) && &b == b"MZ";
    if !(named && mz) {
        return Err(format!(
            "{} is not a program image (an .exe or .com file starting MZ)",
            quoted(path)
        ));
    }
    Ok(())
}

fn final_path(f: &File) -> Result<String, String> {
    let mut buf = vec![0u16; 512];
    loop {
        let n = unsafe {
            GetFinalPathNameByHandleW(
                f.as_raw_handle() as HANDLE,
                buf.as_mut_ptr(),
                buf.len() as u32,
                FILE_NAME_NORMALIZED | VOLUME_NAME_DOS,
            )
        } as usize;
        if n == 0 {
            return Err(format!(
                "finding the program's path: {}",
                std::io::Error::last_os_error()
            ));
        }
        if n < buf.len() {
            buf.truncate(n);
            break;
        }
        buf.resize(n + 1, 0);
    }
    let full = String::from_utf16(&buf).map_err(|_| "the program's path is not valid Unicode")?;
    crate::winpath::plain(&full)
}
