#![cfg(unix)]

use pluxy_app::instance::{start, Start};
use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::Duration;

struct Temp(PathBuf);

impl Drop for Temp {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

fn temp_base() -> PathBuf {
    #[cfg(target_os = "macos")]
    return PathBuf::from("/private/tmp");
    #[cfg(not(target_os = "macos"))]
    std::env::temp_dir()
}

fn temp() -> Temp {
    let d = temp_base().join(format!(
        "pluxy-app-inst-{}",
        &pluxy_app::managed::random_key()[..12]
    ));
    std::fs::create_dir_all(&d).unwrap();
    use std::os::unix::fs::PermissionsExt;
    std::fs::set_permissions(&d, std::fs::Permissions::from_mode(0o700)).unwrap();
    Temp(d)
}

#[test]
fn holder() {
    let Ok(dir) = std::env::var("PLUXY_TEST_HOLD") else {
        return;
    };
    let Start::First(held) = start(Path::new(&dir), Duration::from_secs(1)).unwrap() else {
        panic!("the holder is not the first");
    };
    held.listen(&[Path::new(&dir).parent().unwrap().join("run")], || {
        println!("activated");
        true
    })
    .unwrap();
    #[allow(clippy::zombie_processes)]
    let child = Command::new("sleep").arg("120").spawn().unwrap();
    println!("held {}", child.id());
    std::thread::sleep(Duration::from_secs(120));
}

struct Holder(Child);

impl Drop for Holder {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

fn spawn_holder(dir: &Path) -> (Holder, BufReader<std::process::ChildStdout>, u32) {
    let mut holder = Holder(
        Command::new(std::env::current_exe().unwrap())
            .args(["holder", "--exact", "--nocapture", "--test-threads=1"])
            .env("PLUXY_TEST_HOLD", dir)
            .stdout(Stdio::piped())
            .spawn()
            .unwrap(),
    );
    let mut out = BufReader::new(holder.0.stdout.take().unwrap());
    loop {
        let mut line = String::new();
        assert!(out.read_line(&mut line).unwrap() > 0, "the holder ended");
        if let Some((_, pid)) = line.trim().rsplit_once("held ") {
            let pid = pid.parse().unwrap();
            return (holder, out, pid);
        }
    }
}

fn alive(pid: u32) -> bool {
    unsafe { libc::kill(pid as libc::pid_t, 0) == 0 }
}

#[test]
fn a_launch_raises_the_holder_and_a_killed_holders_lock_is_recovered() {
    let t = temp();
    let dir = t.0.join("instance");
    let (mut holder, mut out, sleeper) = spawn_holder(&dir);

    assert!(matches!(
        start(&dir, Duration::from_secs(5)).unwrap(),
        Start::Raised
    ));
    let mut line = String::new();
    out.read_line(&mut line).unwrap();
    assert_eq!(line.trim(), "activated");

    holder.0.kill().unwrap();
    holder.0.wait().unwrap();
    assert!(alive(sleeper), "the holder's child should outlive it");
    let socket = std::fs::read(dir.join("address")).unwrap();
    let socket = Path::new(std::str::from_utf8(&socket).unwrap());
    assert!(socket.exists(), "a stale socket stays");

    let Start::First(taken) = start(&dir, Duration::from_secs(1)).unwrap() else {
        panic!("a dead holder's lock was not recovered");
    };
    taken.listen(&[t.0.join("run")], || true).unwrap();
    assert!(matches!(
        start(&dir, Duration::from_secs(5)).unwrap(),
        Start::Raised
    ));
    unsafe { libc::kill(sleeper as libc::pid_t, libc::SIGKILL) };
}
