#![cfg(target_os = "macos")]

use std::fs::File;
use std::os::unix::fs::PermissionsExt;
use std::os::unix::io::AsRawFd;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::sync::Mutex;
use std::time::{Duration, Instant};

const TERMINAL: &str = "/System/Applications/Utilities/Terminal.app";

fn helper() -> Command {
    Command::new(env!("CARGO_BIN_EXE_execution"))
}

fn given(program: File) -> Command {
    let mut c = helper();
    unsafe {
        c.pre_exec(move || {
            if libc::dup2(program.as_raw_fd(), 3) == -1 || libc::fcntl(3, libc::F_SETFD, 0) != 0 {
                return Err(std::io::Error::last_os_error());
            }
            Ok(())
        });
    }
    c
}

fn given_path(path: &str) -> Command {
    given(File::open(path).unwrap())
}

fn folder(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!("pluxy-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    std::fs::canonicalize(d).unwrap()
}

fn script(p: &Path, body: &str) {
    std::fs::write(p, format!("#!/bin/sh\n{body}\n")).unwrap();
    std::fs::set_permissions(p, std::fs::Permissions::from_mode(0o700)).unwrap();
}

fn wait_for(p: &Path) -> Option<String> {
    let end = Instant::now() + Duration::from_secs(30);
    while !p.exists() && Instant::now() < end {
        std::thread::sleep(Duration::from_millis(100));
    }
    std::fs::read_to_string(p).ok()
}

fn in_window(file: File, program: &Path, out: &Path) -> bool {
    let status = given(file)
        .args(["terminal", "--with", "terminal", "--app", TERMINAL, "--"])
        .arg(program)
        .arg(out)
        .status()
        .unwrap();
    status.success()
}

// parallel `open -a Terminal` calls on a Terminal that has not started yet can fail with
// LaunchServices error -1712.
static TERMINAL_WINDOW: Mutex<()> = Mutex::new(());

fn windows_allowed() -> bool {
    if std::env::var_os("GITHUB_ACTIONS").is_none() {
        println!("skipped: opens a Terminal window; runs on GitHub's runners only");
        return false;
    }
    true
}

#[test]
fn the_terminal_mode_hands_over_to_terminal_only_and_attach_takes_only_a_live_launch() {
    let out = given_path("/bin/echo")
        .args([
            "terminal",
            "--with",
            "terminal",
            "--app",
            "/System/Applications/Calculator.app",
        ])
        .args(["--", "/bin/echo"])
        .output()
        .unwrap();
    assert_eq!(out.status.code(), Some(1));
    assert!(String::from_utf8_lossy(&out.stderr).contains("is not Terminal"));
    let out = helper()
        .args(["attach", "/nonexistent/pluxy-launch/s"])
        .output()
        .unwrap();
    assert_eq!(out.status.code(), Some(1));
    assert!(String::from_utf8_lossy(&out.stderr).contains("launch expired or already taken"));
}

#[test]
fn the_terminal_mode_takes_no_launch_without_the_apps_program() {
    let out = helper()
        .args([
            "terminal",
            "--with",
            "terminal",
            "--app",
            TERMINAL,
            "--",
            "/bin/echo",
        ])
        .output()
        .unwrap();
    let stderr = String::from_utf8_lossy(&out.stderr);
    assert_eq!(out.status.code(), Some(1), "{stderr}");
    assert!(stderr.contains("the app gave no program"), "{stderr}");
}

#[test]
fn a_launch_too_large_to_hand_over_is_refused_before_terminal_opens() {
    let out = given_path("/bin/echo")
        .args([
            "terminal",
            "--with",
            "terminal",
            "--app",
            TERMINAL,
            "--",
            "/bin/echo",
        ])
        .arg("\u{1}".repeat(200_000))
        .output()
        .unwrap();
    let stderr = String::from_utf8_lossy(&out.stderr);
    assert_eq!(out.status.code(), Some(1), "{stderr}");
    assert!(stderr.contains("the launch is too large"), "{stderr}");
}

#[test]
fn a_terminal_launch_runs_the_program_in_a_terminal_window_in_its_folder_with_its_environment() {
    if !windows_allowed() {
        return;
    }
    let _window = TERMINAL_WINDOW.lock().unwrap_or_else(|e| e.into_inner());
    let d = std::env::temp_dir().join(format!("pluxy-terminal-{}", std::process::id()));
    std::fs::create_dir_all(&d).unwrap();
    let d = std::fs::canonicalize(d).unwrap();
    let out = d.join("out");
    let value = r#"a 'b' "c" $HOME `x`"#;
    let script =
        r#"pwd -P > "$1.part"; printf '%s' "$PLUXY_TEST_VALUE" >> "$1.part"; mv "$1.part" "$1""#;
    let status = given_path("/bin/sh")
        .args([
            "terminal", "--with", "terminal", "--app", TERMINAL, "--", "/bin/sh", "-c",
        ])
        .args([script, "sh"])
        .arg(&out)
        .current_dir(&d)
        .env("PLUXY_TEST_VALUE", value)
        .status()
        .unwrap();
    assert!(status.success(), "{status}");
    let end = Instant::now() + Duration::from_secs(30);
    while !out.exists() && Instant::now() < end {
        std::thread::sleep(Duration::from_millis(100));
    }
    assert_eq!(
        std::fs::read_to_string(&out).unwrap(),
        format!("{}\n{value}", d.display())
    );
    std::fs::remove_dir_all(d).unwrap();
}

#[test]
fn a_program_swapped_at_its_path_after_the_apps_check_never_runs_in_the_window() {
    if !windows_allowed() {
        return;
    }
    let _window = TERMINAL_WINDOW.lock().unwrap_or_else(|e| e.into_inner());
    let d = folder("swap");
    let program = d.join("agent");
    script(&program, r#"echo checked > "$1.part"; mv "$1.part" "$1""#);
    let checked = File::open(&program).unwrap();
    std::fs::rename(&program, d.join("aside")).unwrap();
    script(&program, r#"echo swapped > "$1.part"; mv "$1.part" "$1""#);
    let out = d.join("out");
    assert!(in_window(checked, &program, &out), "not handed over");
    let ran = wait_for(&out);
    std::fs::remove_dir_all(&d).unwrap();
    assert_eq!(ran.as_deref(), Some("checked\n"));
}

#[test]
fn a_program_below_a_folder_the_admin_group_may_write_runs_in_the_window() {
    if !windows_allowed() {
        return;
    }
    let _window = TERMINAL_WINDOW.lock().unwrap_or_else(|e| e.into_inner());
    let d = folder("admin");
    let bin = d.join("bin");
    std::fs::create_dir(&bin).unwrap();
    let chgrp = Command::new("/usr/bin/chgrp")
        .arg("admin")
        .arg(&bin)
        .output()
        .unwrap();
    assert!(
        chgrp.status.success(),
        "chgrp admin (the test's user must be in admin): {}",
        String::from_utf8_lossy(&chgrp.stderr)
    );
    std::fs::set_permissions(&bin, std::fs::Permissions::from_mode(0o775)).unwrap();
    let program = bin.join("agent");
    script(&program, r#"echo ran > "$1.part"; mv "$1.part" "$1""#);
    let out = d.join("out");
    assert!(
        in_window(File::open(&program).unwrap(), &program, &out),
        "not handed over"
    );
    let ran = wait_for(&out);
    std::fs::remove_dir_all(&d).unwrap();
    assert_eq!(ran.as_deref(), Some("ran\n"));
}

fn offer(d: &Path, spec: &serde_json::Value, program: File) -> std::thread::JoinHandle<()> {
    use std::io::Write;
    let listener = std::os::unix::net::UnixListener::bind(d.join("s")).unwrap();
    let bytes = serde_json::to_vec(spec).unwrap();
    std::thread::spawn(move || {
        let (mut s, _) = listener.accept().unwrap();
        let mut control = [0u64; 8];
        let mut iov = libc::iovec {
            iov_base: bytes.as_ptr() as *mut libc::c_void,
            iov_len: bytes.len(),
        };
        let sent = unsafe {
            let mut msg: libc::msghdr = std::mem::zeroed();
            msg.msg_iov = &mut iov;
            msg.msg_iovlen = 1;
            msg.msg_control = control.as_mut_ptr().cast();
            msg.msg_controllen = libc::CMSG_SPACE(4) as _;
            let c = libc::CMSG_FIRSTHDR(&msg);
            (*c).cmsg_level = libc::SOL_SOCKET;
            (*c).cmsg_type = libc::SCM_RIGHTS;
            (*c).cmsg_len = libc::CMSG_LEN(4) as _;
            std::ptr::write_unaligned(libc::CMSG_DATA(c).cast::<i32>(), program.as_raw_fd());
            libc::sendmsg(s.as_raw_fd(), &msg, 0)
        };
        assert!(sent > 0, "{}", std::io::Error::last_os_error());
        s.write_all(&bytes[sent as usize..]).unwrap();
        let _ = s.shutdown(std::net::Shutdown::Write);
    })
}

fn attach(d: &Path, program: &Path) -> (Option<i32>, String, Option<String>) {
    let out = d.join("out");
    let spec = serde_json::json!({"argv": [program, out], "cwd": d,
        "env": [["PATH", "/usr/bin:/bin"]]});
    let offered = offer(d, &spec, File::open(program).unwrap());
    let r = helper().arg("attach").arg(d.join("s")).output().unwrap();
    offered.join().unwrap();
    (
        r.status.code(),
        String::from_utf8_lossy(&r.stderr).into_owned(),
        std::fs::read_to_string(&out).ok(),
    )
}

#[test]
fn the_window_refuses_a_program_another_user_could_change() {
    let d = folder("attach");
    let own = d.join("own");
    std::fs::create_dir(&own).unwrap();
    std::fs::set_permissions(&own, std::fs::Permissions::from_mode(0o755)).unwrap();
    script(&own.join("agent"), r#"echo ran > "$1""#);
    let ran = attach(&own, &own.join("agent"));
    let open = d.join("open");
    std::fs::create_dir(&open).unwrap();
    std::fs::set_permissions(&open, std::fs::Permissions::from_mode(0o777)).unwrap();
    script(&open.join("agent"), r#"echo ran > "$1""#);
    let refused = attach(&open, &open.join("agent"));
    std::fs::remove_dir_all(&d).unwrap();
    assert_eq!(ran, (Some(0), String::new(), Some("ran\n".into())));
    assert_eq!(refused.0, Some(1), "{}", refused.1);
    assert!(
        refused
            .1
            .contains(&format!("{} may be changed by other users", open.display())),
        "{}",
        refused.1
    );
    assert_eq!(refused.2, None, "the program ran");
}
