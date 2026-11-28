use pluxy_program::Error;
use std::io::Read;
use std::os::windows::process::CommandExt;
use std::path::PathBuf;
use std::process::{Command, Stdio};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

const CREATE_NO_WINDOW: u32 = 0x0800_0000;

/// The error WSL 1 sometimes gives a launch right after it starts; nothing ran.
const LAUNCH_ERROR: &str = "0xd0000225";

const TRIES: u32 = 3;

pub struct Output {
    pub code: i32,
    pub stdout: Vec<u8>,
    pub stderr: Vec<u8>,
}

impl Output {
    pub fn text(&self) -> String {
        let mut t = crate::list::decode(&self.stdout).trim().to_string();
        let e = crate::list::decode(&self.stderr);
        if !e.trim().is_empty() {
            if !t.is_empty() {
                t.push(' ');
            }
            t.push_str(e.trim());
        }
        t.chars().take(2000).collect()
    }
}

fn system32() -> Option<PathBuf> {
    use windows_sys::Win32::System::SystemInformation::GetSystemDirectoryW;
    let mut buf = [0u16; 261];
    let n = unsafe { GetSystemDirectoryW(buf.as_mut_ptr(), buf.len() as u32) } as usize;
    if n == 0 || n >= buf.len() {
        return None;
    }
    let d = PathBuf::from(String::from_utf16(&buf[..n]).ok()?);
    (d.is_absolute() && d.is_dir()).then_some(d)
}

pub fn wsl_exe() -> Option<PathBuf> {
    system32()
        .map(|d| d.join("wsl.exe"))
        .filter(|p| p.is_file())
}

#[cfg(test)]
#[path = "exec_tests.rs"]
mod tests;

pub fn keep_own_handles() {
    use windows_sys::Win32::Foundation::{SetHandleInformation, HANDLE_FLAG_INHERIT};
    use windows_sys::Win32::System::Console::{
        GetStdHandle, STD_ERROR_HANDLE, STD_INPUT_HANDLE, STD_OUTPUT_HANDLE,
    };
    for which in [STD_INPUT_HANDLE, STD_OUTPUT_HANDLE, STD_ERROR_HANDLE] {
        unsafe {
            let h = GetStdHandle(which);
            if !h.is_null() {
                SetHandleInformation(h, HANDLE_FLAG_INHERIT, 0);
            }
        }
    }
}

type Kept = Arc<Mutex<(Vec<u8>, bool)>>;

fn reader(mut r: impl Read + Send + 'static, limit: usize) -> (Kept, std::thread::JoinHandle<()>) {
    let buf = Arc::new(Mutex::new((Vec::new(), false)));
    let b = Arc::clone(&buf);
    let h = std::thread::spawn(move || {
        let mut chunk = [0u8; 8192];
        loop {
            match r.read(&mut chunk) {
                Ok(0) | Err(_) => break,
                Ok(n) => {
                    let mut g = b.lock().unwrap();
                    let room = limit.saturating_sub(g.0.len());
                    g.0.extend_from_slice(&chunk[..n.min(room)]);
                    if n > room {
                        g.1 = true;
                    }
                }
            }
        }
    });
    (buf, h)
}

fn once(
    exe: &PathBuf,
    args: &[String],
    limit: usize,
    deadline: Instant,
    cancelled: &dyn Fn() -> bool,
) -> Result<Output, Error> {
    let windows = exe
        .parent()
        .and_then(|d| d.parent())
        .ok_or_else(|| Error::unavailable("Windows' folder is unknown"))?;
    let mut child = Command::new(exe)
        .args(args)
        // System32, not wherever the app started this tool: `--exec` without `--cd` starts the
        // Linux side there.
        .current_dir(exe.parent().unwrap_or(windows))
        .env_clear()
        .env("SystemRoot", windows)
        .env("WINDIR", windows)
        .env("WSL_UTF8", "1")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .creation_flags(CREATE_NO_WINDOW)
        .spawn()
        .map_err(|e| Error::unavailable(format!("could not start wsl.exe: {e}")))?;
    let (out, out_h) = reader(child.stdout.take().unwrap(), limit);
    let (err, err_h) = reader(child.stderr.take().unwrap(), limit);
    let over = |b: &Kept| b.lock().unwrap().1;
    let stop = |child: &mut std::process::Child, e: Error| {
        let _ = child.kill();
        let _ = child.wait();
        Err(e)
    };
    let status = loop {
        match child.try_wait() {
            Ok(Some(s)) => break s,
            Ok(None) => {}
            Err(e) => return stop(&mut child, Error::unavailable(format!("wsl.exe: {e}"))),
        }
        if cancelled() {
            return stop(&mut child, Error::cancelled());
        }
        if over(&out) || over(&err) {
            return stop(
                &mut child,
                Error::unavailable("wsl.exe wrote more than expected"),
            );
        }
        if Instant::now() >= deadline {
            return stop(
                &mut child,
                Error::unavailable("WSL did not answer in time; try again"),
            );
        }
        std::thread::sleep(Duration::from_millis(20));
    };
    // The pipes close when wsl.exe and whatever it handed them to have ended; a reader still
    // waiting a moment later is left to end with them.
    let until = Instant::now() + Duration::from_secs(2);
    while !(out_h.is_finished() && err_h.is_finished()) && Instant::now() < until {
        std::thread::sleep(Duration::from_millis(10));
    }
    if over(&out) || over(&err) {
        return Err(Error::unavailable("wsl.exe wrote more than expected"));
    }
    let take = |b: &Kept| std::mem::take(&mut b.lock().unwrap().0);
    Ok(Output {
        code: status.code().unwrap_or(-1),
        stdout: take(&out),
        stderr: take(&err),
    })
}

pub fn wsl(
    args: &[String],
    limit: usize,
    timeout: Duration,
    cancelled: &dyn Fn() -> bool,
) -> Result<Output, Error> {
    let exe = wsl_exe().ok_or_else(|| Error::unavailable("WSL is not installed"))?;
    let deadline = Instant::now() + timeout;
    let mut tried = 1;
    loop {
        let out = once(&exe, args, limit, deadline, cancelled)?;
        let refused = out.code == -1 && out.text().contains(LAUNCH_ERROR);
        let later = Instant::now() + Duration::from_secs(3);
        if !refused || tried >= TRIES || later >= deadline {
            return Ok(out);
        }
        tried += 1;
        let wait = Instant::now() + Duration::from_secs(2);
        while Instant::now() < wait {
            if cancelled() {
                return Err(Error::cancelled());
            }
            std::thread::sleep(Duration::from_millis(50));
        }
    }
}

pub fn registry() -> (Vec<(String, Option<u32>)>, Option<String>) {
    use windows_sys::Win32::System::Registry::{
        RegCloseKey, RegEnumKeyExW, RegGetValueW, RegOpenKeyExW, HKEY, HKEY_CURRENT_USER, KEY_READ,
        RRF_RT_REG_DWORD, RRF_RT_REG_SZ,
    };
    let wide = |s: &str| s.encode_utf16().chain([0]).collect::<Vec<u16>>();
    let string = |key: HKEY, sub: &[u16], value: &str| -> Option<String> {
        let mut buf = [0u16; 512];
        let mut len = (buf.len() * 2) as u32;
        let r = unsafe {
            RegGetValueW(
                key,
                sub.as_ptr(),
                wide(value).as_ptr(),
                RRF_RT_REG_SZ,
                std::ptr::null_mut(),
                buf.as_mut_ptr().cast(),
                &mut len,
            )
        };
        let n = (len as usize / 2).min(buf.len());
        (r == 0).then(|| {
            String::from_utf16_lossy(&buf[..n])
                .trim_end_matches('\0')
                .to_string()
        })
    };
    let dword = |key: HKEY, sub: &[u16], value: &str| -> Option<u32> {
        let mut v = 0u32;
        let mut len = 4u32;
        let r = unsafe {
            RegGetValueW(
                key,
                sub.as_ptr(),
                wide(value).as_ptr(),
                RRF_RT_REG_DWORD,
                std::ptr::null_mut(),
                (&mut v as *mut u32).cast(),
                &mut len,
            )
        };
        (r == 0).then_some(v)
    };
    let mut key: HKEY = std::ptr::null_mut();
    let path = wide(r"Software\Microsoft\Windows\CurrentVersion\Lxss");
    if unsafe { RegOpenKeyExW(HKEY_CURRENT_USER, path.as_ptr(), 0, KEY_READ, &mut key) } != 0 {
        return (Vec::new(), None);
    }
    let here = wide("");
    let default_guid = string(key, &here, "DefaultDistribution");
    let mut found = Vec::new();
    let mut default = None;
    for i in 0..256u32 {
        let mut name = [0u16; 256];
        let mut len = name.len() as u32;
        let r = unsafe {
            RegEnumKeyExW(
                key,
                i,
                name.as_mut_ptr(),
                &mut len,
                std::ptr::null(),
                std::ptr::null_mut(),
                std::ptr::null_mut(),
                std::ptr::null_mut(),
            )
        };
        if r != 0 {
            break;
        }
        let guid = String::from_utf16_lossy(&name[..len as usize]);
        let sub = wide(&guid);
        let Some(distro) = string(key, &sub, "DistributionName") else {
            continue;
        };
        if default_guid.as_deref() == Some(guid.as_str()) {
            default = Some(distro.clone());
        }
        found.push((
            distro,
            crate::list::wsl_version(|name| dword(key, &sub, name)),
        ));
    }
    unsafe { RegCloseKey(key) };
    (found, default)
}
