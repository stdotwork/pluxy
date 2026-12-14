use std::ffi::OsString;
#[cfg(windows)]
use std::path::{Path, PathBuf};

pub const ADD: &str = "--add-to-path";
pub const REMOVE: &str = "--remove-from-path";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Action {
    Add,
    Remove,
}

pub fn parse_action(args: impl IntoIterator<Item = OsString>) -> Option<Action> {
    let args: Vec<OsString> = args.into_iter().skip(1).collect();
    if args.iter().any(|a| a == ADD) {
        Some(Action::Add)
    } else if args.iter().any(|a| a == REMOVE) {
        Some(Action::Remove)
    } else {
        None
    }
}

#[cfg(any(windows, test))]
fn normalize(entry: &str) -> String {
    let trimmed = entry.trim();
    let stripped = if trimmed.len() == 3
        && trimmed.as_bytes()[0].is_ascii_alphabetic()
        && trimmed.as_bytes()[1] == b':'
        && (trimmed.as_bytes()[2] == b'\\' || trimmed.as_bytes()[2] == b'/')
    {
        trimmed
    } else {
        trimmed.trim_end_matches(['\\', '/'])
    };
    stripped.to_lowercase()
}

#[cfg(any(windows, test))]
pub fn add_entry(current: &str, dir: &str) -> Option<String> {
    let want = normalize(dir);
    if want.is_empty() {
        return None;
    }
    if current
        .split(';')
        .any(|part| !part.trim().is_empty() && normalize(part) == want)
    {
        return None;
    }
    let dir = dir.trim();
    if current.trim().is_empty() || current.chars().all(|c| c == ';' || c.is_whitespace()) {
        Some(dir.to_string())
    } else if current.ends_with(';') {
        Some(format!("{current}{dir};"))
    } else {
        Some(format!("{current};{dir}"))
    }
}

#[cfg(any(windows, test))]
pub fn remove_entry(current: &str, dir: &str) -> Option<String> {
    let want = normalize(dir);
    if want.is_empty() {
        return None;
    }
    let present = current
        .split(';')
        .any(|part| !part.trim().is_empty() && normalize(part) == want);
    if !present {
        return None;
    }
    let trailing = current.ends_with(';');
    let kept: Vec<&str> = current
        .split(';')
        .filter(|part| !part.trim().is_empty() && normalize(part) != want)
        .collect();
    if kept.is_empty() {
        Some(String::new())
    } else if trailing {
        Some(format!("{};", kept.join(";")))
    } else {
        Some(kept.join(";"))
    }
}

#[cfg(windows)]
fn strip_verbatim(path: &Path) -> PathBuf {
    let s = path.to_string_lossy();
    if let Some(rest) = s.strip_prefix(r"\\?\UNC\") {
        PathBuf::from(format!(r"\\{rest}"))
    } else if let Some(rest) = s.strip_prefix(r"\\?\") {
        PathBuf::from(rest)
    } else {
        path.to_path_buf()
    }
}

#[cfg(windows)]
fn own_dir() -> Result<PathBuf, String> {
    let exe = std::env::current_exe().map_err(|e| format!("locating this program: {e}"))?;
    let parent = exe
        .parent()
        .ok_or_else(|| "this program has no parent folder".to_string())?;
    Ok(strip_verbatim(parent))
}

#[cfg(windows)]
mod win {
    use super::{add_entry, remove_entry};
    use crate::wide::str as wide;
    use std::path::Path;
    use std::ptr::{null, null_mut};
    use windows_sys::Win32::Foundation::{ERROR_FILE_NOT_FOUND, ERROR_MORE_DATA, ERROR_SUCCESS};
    use windows_sys::Win32::System::Registry::{
        RegCloseKey, RegCreateKeyExW, RegDeleteValueW, RegOpenKeyExW, RegQueryValueExW,
        RegSetValueExW, HKEY, HKEY_CURRENT_USER, KEY_QUERY_VALUE, KEY_SET_VALUE, REG_EXPAND_SZ,
        REG_OPTION_NON_VOLATILE, REG_SZ,
    };
    use windows_sys::Win32::UI::WindowsAndMessaging::{
        SendMessageTimeoutW, HWND_BROADCAST, SMTO_ABORTIFHUNG, WM_SETTINGCHANGE,
    };

    pub const ENV_KEY: &str = "Environment";
    pub const PATH_VALUE: &str = "Path";

    struct Key(HKEY);
    impl Drop for Key {
        fn drop(&mut self) {
            unsafe { RegCloseKey(self.0) };
        }
    }

    fn check(what: &str, code: u32) -> Result<(), String> {
        if code == ERROR_SUCCESS {
            Ok(())
        } else {
            Err(format!(
                "{what}: {}",
                std::io::Error::from_raw_os_error(code as i32)
            ))
        }
    }

    fn open(subkey: &str, access: u32) -> Result<Option<Key>, String> {
        let path = wide(subkey);
        let mut key: HKEY = null_mut();
        let code = unsafe { RegOpenKeyExW(HKEY_CURRENT_USER, path.as_ptr(), 0, access, &mut key) };
        if code == ERROR_FILE_NOT_FOUND {
            return Ok(None);
        }
        check("opening the Environment registry key", code)?;
        Ok(Some(Key(key)))
    }

    pub(super) fn read_path(subkey: &str) -> Result<Option<(u32, String)>, String> {
        let Some(key) = open(subkey, KEY_QUERY_VALUE)? else {
            return Ok(None);
        };
        let name = wide(PATH_VALUE);
        let (mut ty, mut len) = (0u32, 0u32);
        let code = unsafe {
            RegQueryValueExW(key.0, name.as_ptr(), null(), &mut ty, null_mut(), &mut len)
        };
        if code == ERROR_FILE_NOT_FOUND {
            return Ok(None);
        }
        check("reading user PATH", code)?;
        for _ in 0..4 {
            let mut buf = vec![0u8; len as usize + 2];
            let mut got = buf.len() as u32;
            let code = unsafe {
                RegQueryValueExW(
                    key.0,
                    name.as_ptr(),
                    null(),
                    &mut ty,
                    buf.as_mut_ptr(),
                    &mut got,
                )
            };
            if code == ERROR_FILE_NOT_FOUND {
                return Ok(None);
            }
            if code == ERROR_MORE_DATA {
                len = got;
                continue;
            }
            check("reading user PATH", code)?;
            buf.truncate(got as usize);
            if ty != REG_SZ && ty != REG_EXPAND_SZ {
                return Err(format!("user PATH has unexpected registry type {ty}"));
            }
            let units: Vec<u16> = buf
                .as_chunks::<2>()
                .0
                .iter()
                .map(|&c| u16::from_le_bytes(c))
                .collect();
            let end = units.iter().position(|&c| c == 0).unwrap_or(units.len());
            return Ok(Some((ty, String::from_utf16_lossy(&units[..end]))));
        }
        Err("user PATH kept changing while reading it".into())
    }

    fn write_path(subkey: &str, ty: u32, value: &str) -> Result<(), String> {
        let path = wide(subkey);
        let mut key: HKEY = null_mut();
        let code = unsafe {
            RegCreateKeyExW(
                HKEY_CURRENT_USER,
                path.as_ptr(),
                0,
                null(),
                REG_OPTION_NON_VOLATILE,
                KEY_SET_VALUE,
                null(),
                &mut key,
                null_mut(),
            )
        };
        check("opening the Environment registry key for writing", code)?;
        let key = Key(key);
        let name = wide(PATH_VALUE);
        let units = wide(value);
        let bytes: Vec<u8> = units.iter().flat_map(|u| u.to_le_bytes()).collect();
        let code = unsafe {
            RegSetValueExW(
                key.0,
                name.as_ptr(),
                0,
                ty,
                bytes.as_ptr(),
                bytes.len() as u32,
            )
        };
        check("writing user PATH", code)
    }

    fn delete_path(subkey: &str) -> Result<(), String> {
        let Some(key) = open(subkey, KEY_SET_VALUE)? else {
            return Ok(());
        };
        let name = wide(PATH_VALUE);
        let code = unsafe { RegDeleteValueW(key.0, name.as_ptr()) };
        if code == ERROR_FILE_NOT_FOUND {
            return Ok(());
        }
        check("deleting empty user PATH", code)
    }

    fn broadcast_environment() {
        let area = wide("Environment");
        let mut result: usize = 0;
        unsafe {
            SendMessageTimeoutW(
                HWND_BROADCAST,
                WM_SETTINGCHANGE,
                0,
                area.as_ptr() as isize,
                SMTO_ABORTIFHUNG,
                5000,
                &mut result,
            );
        }
    }

    pub(super) fn add_in_key(subkey: &str, dir: &Path, broadcast: bool) -> Result<bool, String> {
        let dir_str = dir.to_string_lossy();
        let existing = read_path(subkey)?;
        let (ty, current) = match existing {
            Some((t, s)) => (t, s),
            None => (REG_EXPAND_SZ, String::new()),
        };
        let Some(updated) = add_entry(&current, &dir_str) else {
            return Ok(false);
        };
        let write_ty = if ty == REG_EXPAND_SZ || updated.contains('%') {
            REG_EXPAND_SZ
        } else {
            REG_SZ
        };
        write_path(subkey, write_ty, &updated)?;
        if broadcast {
            broadcast_environment();
        }
        Ok(true)
    }

    pub(super) fn remove_in_key(subkey: &str, dir: &Path, broadcast: bool) -> Result<bool, String> {
        let dir_str = dir.to_string_lossy();
        let Some((ty, current)) = read_path(subkey)? else {
            return Ok(false);
        };
        let Some(updated) = remove_entry(&current, &dir_str) else {
            return Ok(false);
        };
        if updated.is_empty() {
            delete_path(subkey)?;
        } else {
            write_path(subkey, ty, &updated)?;
        }
        if broadcast {
            broadcast_environment();
        }
        Ok(true)
    }
}

#[cfg(windows)]
pub fn add_own() -> Result<bool, String> {
    let dir = own_dir()?;
    win::add_in_key(win::ENV_KEY, &dir, true)
}

#[cfg(windows)]
pub fn remove_own() -> Result<bool, String> {
    let dir = own_dir()?;
    win::remove_in_key(win::ENV_KEY, &dir, true)
}

pub fn run_cli(args: impl IntoIterator<Item = OsString>) -> Option<i32> {
    let action = parse_action(args)?;
    #[cfg(windows)]
    {
        let result = match action {
            Action::Add => add_own(),
            Action::Remove => remove_own(),
        };
        match result {
            Ok(_) => Some(0),
            Err(e) => {
                eprintln!("pluxy-app: {e}");
                Some(1)
            }
        }
    }
    #[cfg(not(windows))]
    {
        let _ = action;
        Some(0)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn args(list: &[&str]) -> Vec<OsString> {
        std::iter::once("pluxy-app")
            .chain(list.iter().copied())
            .map(OsString::from)
            .collect()
    }

    #[test]
    fn cli_flags_parse_add_and_remove() {
        assert_eq!(parse_action(args(&[])), None);
        assert_eq!(parse_action(args(&[ADD])), Some(Action::Add));
        assert_eq!(parse_action(args(&[REMOVE])), Some(Action::Remove));
        assert_eq!(parse_action(vec![OsString::from(ADD)]), None);
    }

    #[test]
    fn add_and_remove_handle_case_slashes_and_substrings() {
        let dir = r"C:\Users\Ada\AppData\Local\pluxy";
        assert_eq!(add_entry("", dir), Some(dir.to_string()));
        assert_eq!(add_entry(";", dir), Some(dir.to_string()));
        assert_eq!(
            add_entry(r"%USERPROFILE%\bin", dir),
            Some(format!(r"%USERPROFILE%\bin;{dir}"))
        );
        assert_eq!(
            add_entry(r"%USERPROFILE%\bin;", dir),
            Some(format!(r"%USERPROFILE%\bin;{dir};"))
        );
        assert_eq!(
            remove_entry(&format!(r"%USERPROFILE%\bin;{dir};"), dir),
            Some(r"%USERPROFILE%\bin;".to_string())
        );
        assert_eq!(
            add_entry(r"%USERPROFILE%\bin;c:\users\ada\appdata\local\pluxy\", dir),
            None
        );
        assert_eq!(
            add_entry(r"C:\Users\Ada\AppData\Local\pluxy Test", dir),
            Some(format!(r"C:\Users\Ada\AppData\Local\pluxy Test;{dir}"))
        );

        assert_eq!(
            remove_entry(r"C:\Users\Ada\AppData\Local\pluxy Test", dir),
            None
        );
        assert_eq!(
            remove_entry(
                r"%USERPROFILE%\bin;c:\users\ada\appdata\local\pluxy\;C:\Tools",
                dir
            ),
            Some(r"%USERPROFILE%\bin;C:\Tools".to_string())
        );
        assert_eq!(remove_entry(dir, dir), Some(String::new()));
    }

    #[cfg(windows)]
    #[test]
    fn registry_roundtrip_preserves_expand_sz_and_long_paths() {
        use crate::wide::str as wide;
        use windows_sys::Win32::System::Registry::{
            RegDeleteTreeW, HKEY_CURRENT_USER, REG_EXPAND_SZ,
        };

        let subkey = format!(
            r"Software\pluxy-user-path-test-{}",
            crate::managed::random_key()
        );
        struct Guard(String);
        impl Drop for Guard {
            fn drop(&mut self) {
                let path = wide(&self.0);
                unsafe { RegDeleteTreeW(HKEY_CURRENT_USER, path.as_ptr()) };
            }
        }
        let _guard = Guard(subkey.clone());

        let long_prefix: String = (0..40)
            .map(|i| format!(r"%USERPROFILE%\AppData\Local\LongToolDirectoryName{i:02}\bin"))
            .collect::<Vec<_>>()
            .join(";");
        assert!(long_prefix.len() > 2048);

        let initial = PathBuf::from(&long_prefix);
        assert_eq!(win::add_in_key(&subkey, &initial, false), Ok(true));
        let pluxy_dir = PathBuf::from(r"C:\Users\Ada\AppData\Local\pluxy Test");
        assert_eq!(win::add_in_key(&subkey, &pluxy_dir, false), Ok(true));
        assert_eq!(win::add_in_key(&subkey, &pluxy_dir, false), Ok(false));

        let (ty, val) = win::read_path(&subkey).unwrap().unwrap();
        assert_eq!(ty, REG_EXPAND_SZ);
        assert!(val.starts_with(r"%USERPROFILE%\AppData\Local\LongToolDirectoryName00\bin"));
        assert!(val.ends_with(r";C:\Users\Ada\AppData\Local\pluxy Test"));
        assert!(val.len() > 2048);

        assert_eq!(win::remove_in_key(&subkey, &pluxy_dir, false), Ok(true));
        assert_eq!(win::remove_in_key(&subkey, &pluxy_dir, false), Ok(false));
        let (ty2, val2) = win::read_path(&subkey).unwrap().unwrap();
        assert_eq!(ty2, REG_EXPAND_SZ);
        assert_eq!(val2, long_prefix);

        let subkey_empty = format!(
            r"Software\pluxy-user-path-empty-{}",
            crate::managed::random_key()
        );
        let _guard2 = Guard(subkey_empty.clone());
        assert_eq!(win::add_in_key(&subkey_empty, &pluxy_dir, false), Ok(true));
        assert_eq!(
            win::remove_in_key(&subkey_empty, &pluxy_dir, false),
            Ok(true)
        );
        assert_eq!(win::read_path(&subkey_empty).unwrap(), None);
    }
}
