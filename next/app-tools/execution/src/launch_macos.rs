use crate::handover::{self, Spec};
use std::fs::File;
use std::io::Write;
use std::os::unix::fs::{MetadataExt, OpenOptionsExt};
use std::os::unix::io::FromRawFd;
use std::os::unix::net::UnixListener;
use std::os::unix::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::Command;
use std::time::{Duration, Instant};

/// `open` does not return while macOS holds a file back (a quarantined one, or a permission
/// prompt).
const OPEN_WAIT: Duration = Duration::from_secs(20);
const ATTACH_WAIT: Duration = Duration::from_secs(60);

pub fn main(args: &[String]) -> i32 {
    let args: Vec<&str> = args.iter().map(String::as_str).collect();
    let r = match args.as_slice() {
        ["terminal", "--with", "terminal", "--app", app, "--", program, rest @ ..] => {
            terminal(app, program, rest)
        }
        ["attach", socket] => attach(Path::new(socket)),
        _ => Err("execution: not a launch this program makes".into()),
    };
    match r {
        Ok(()) => 0,
        Err(e) => {
            eprintln!("pluxy: {e}");
            1
        }
    }
}

fn temporary() -> Result<PathBuf, String> {
    let t = PathBuf::from(std::env::var_os("TMPDIR").ok_or("no TMPDIR")?);
    let m = std::fs::metadata(&t).map_err(|e| format!("TMPDIR {}: {e}", t.display()))?;
    if !t.is_absolute()
        || !m.is_dir()
        || m.uid() != unsafe { libc::geteuid() }
        || m.mode() & 0o022 != 0
    {
        return Err(format!(
            "TMPDIR {} is not a folder that is yours alone",
            t.display()
        ));
    }
    Ok(t)
}

fn random() -> Result<String, String> {
    use std::io::Read;
    let mut b = [0u8; 8];
    std::fs::File::open("/dev/urandom")
        .and_then(|mut f| f.read_exact(&mut b))
        .map_err(|e| e.to_string())?;
    Ok(b.iter().map(|x| format!("{x:02x}")).collect())
}

fn given_program() -> Result<File, String> {
    const NONE: &str = "the app gave no program: a terminal launch runs only the file the app \
                        checked, as descriptor 3";
    if unsafe { libc::fcntl(3, libc::F_SETFD, libc::FD_CLOEXEC) } != 0 {
        return Err(NONE.into());
    }
    let f = unsafe { File::from_raw_fd(3) };
    if !f.metadata().is_ok_and(|m| m.is_file()) {
        return Err(NONE.into());
    }
    Ok(f)
}

fn terminal(app: &str, program: &str, args: &[&str]) -> Result<(), String> {
    let file = given_program()?;
    if !crate::recipe::os::terminal_bundle(app) {
        return Err(format!("{app} is not Terminal"));
    }
    let env = std::env::vars_os()
        .map(|(k, v)| match (k.into_string(), v.into_string()) {
            (Ok(k), Ok(v)) => Ok((k, v)),
            _ => Err("the launch's environment is not UTF-8".to_string()),
        })
        .collect::<Result<Vec<_>, _>>()?;
    let cwd = std::env::current_dir()
        .map_err(|e| e.to_string())?
        .into_os_string()
        .into_string()
        .map_err(|_| "the working folder is not UTF-8".to_string())?;
    let mut argv = vec![program.to_string()];
    argv.extend(args.iter().map(|a| a.to_string()));
    let spec = Spec { argv, cwd, env }.encode()?;
    let helper = std::env::current_exe()
        .and_then(std::fs::canonicalize)
        .map_err(|e| e.to_string())?;
    let helper = helper
        .to_str()
        .ok_or("the execution program's path is not UTF-8")?;

    let dir = temporary()?.join(format!("pluxy-launch-{}", random()?));
    // Terminal types the file's path into its shell: keep it to letters, digits and `/._-`.
    let plain = dir.to_str().is_some_and(|d| {
        d.chars()
            .all(|c| c.is_ascii_alphanumeric() || "/._-".contains(c))
    });
    if !plain {
        return Err(format!(
            "the temporary folder {} has a name Terminal could misread",
            dir.display()
        ));
    }
    pluxy_files::create_private_dir(&dir).map_err(|e| format!("{}: {e}", dir.display()))?;
    let r = hand_over(&dir, app, helper, &spec, &file);
    let _ = std::fs::remove_dir_all(&dir);
    r
}

fn hand_over(
    dir: &Path,
    app: &str,
    helper: &str,
    spec: &[u8],
    program: &File,
) -> Result<(), String> {
    let socket = dir.join("s");
    if socket.as_os_str().len() > 103 {
        return Err("the temporary folder's path is too long for a socket".into());
    }
    let listener = UnixListener::bind(&socket).map_err(|e| e.to_string())?;
    let file = dir.join("launch.command");
    std::fs::OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(0o700)
        .open(&file)
        .and_then(|mut f| f.write_all(handover::script(&file, helper, &socket).as_bytes()))
        .map_err(|e| format!("{}: {e}", file.display()))?;
    unquarantine(&file);
    let mut open = Command::new("/usr/bin/open")
        .arg("-a")
        .arg(app)
        .arg(&file)
        .spawn()
        .map_err(|e| format!("/usr/bin/open: {e}"))?;
    let end = Instant::now() + OPEN_WAIT;
    loop {
        match open.try_wait().map_err(|e| e.to_string())? {
            Some(s) if s.success() => break,
            Some(s) => return Err(format!("Terminal did not open the launch (open: {s})")),
            None if Instant::now() >= end => {
                return Err(
                    "launch blocked: macOS did not open Terminal (a quarantine or permission \
                     prompt?)"
                        .into(),
                )
            }
            None => std::thread::sleep(Duration::from_millis(50)),
        }
    }
    handover::serve(&listener, spec, program, ATTACH_WAIT)
}

/// macOS would hold a quarantined `.command` back.
fn unquarantine(file: &Path) {
    use std::os::unix::ffi::OsStrExt;
    if let Ok(c) = std::ffi::CString::new(file.as_os_str().as_bytes()) {
        unsafe {
            libc::removexattr(
                c.as_ptr(),
                c"com.apple.quarantine".as_ptr(),
                libc::XATTR_NOFOLLOW,
            )
        };
    }
}

fn attach(socket: &Path) -> Result<(), String> {
    let (spec, program) = handover::receive(socket)?;
    let own: Vec<(String, String)> = std::env::vars_os()
        .filter_map(|(k, v)| Some((k.into_string().ok()?, v.into_string().ok()?)))
        .collect();
    let env = handover::environment(&spec, &own);
    let path = crate::checked::exec_target(&program)?;
    let e = Command::new(&path)
        .arg0(&spec.argv[0])
        .args(&spec.argv[1..])
        .env_clear()
        .envs(env)
        .current_dir(&spec.cwd)
        .exec();
    Err(format!("could not start {}: {e}", path.display()))
}
