use crate::log_lines::LineSplitter;
use crate::owned::Child;
use serde_json::Value;
use std::collections::VecDeque;
use std::fs::{self, File};
use std::io::{self, Read, Write};
use std::net::{SocketAddr, TcpListener};
use std::path::{Path, PathBuf};
use std::process::ExitStatus;
#[cfg(unix)]
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc;
use std::sync::{Arc, Mutex, Weak};
use std::time::{Duration, Instant};

const START_TIMEOUT: Duration = Duration::from_secs(30);
const STOP_TIMEOUT: Duration = Duration::from_secs(10);
const TAIL: usize = 20;

const BUSY_TRIES: u32 = 10;
pub(crate) const BUSY_PAUSE: Duration = Duration::from_millis(20);

fn is_busy(e: &io::Error) -> bool {
    #[cfg(unix)]
    return e.raw_os_error() == Some(libc::ETXTBSY);
    #[cfg(not(unix))]
    {
        let _ = e;
        false
    }
}

pub(crate) fn start_when_free<T>(
    pause: Duration,
    mut start: impl FnMut() -> io::Result<T>,
) -> io::Result<T> {
    let mut tried = 1;
    loop {
        match start() {
            Err(e) if is_busy(&e) && tried < BUSY_TRIES => {
                std::thread::sleep(pause * tried);
                tried += 1;
            }
            r => return r,
        }
    }
}

pub fn random_key() -> String {
    let mut b = [0u8; 32];
    getrandom::fill(&mut b).expect("the system's random source");
    b.iter().map(|x| format!("{x:02x}")).collect()
}

pub fn write_private(path: &Path, data: &[u8]) -> io::Result<()> {
    write_private_with_nonce(path, data, random_key)
}

#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
pub(crate) fn write_private_from(path: &Path, reader: &mut impl Read) -> io::Result<()> {
    write_private_inner(path, |f| io::copy(reader, f).map(drop), random_key)
}

fn write_private_with_nonce(
    path: &Path,
    data: &[u8],
    nonce: impl FnMut() -> String,
) -> io::Result<()> {
    write_private_inner(path, |f| f.write_all(data), nonce)
}

fn create_unique_private(
    dir: &Path,
    #[cfg(unix)] folder: &fs::File,
    mut next_name: impl FnMut() -> std::ffi::OsString,
) -> io::Result<(PathBuf, File)> {
    loop {
        let tmp = dir.join(next_name());
        #[cfg(unix)]
        let made = create_temp(folder, &tmp);
        #[cfg(windows)]
        let made = create_temp(&tmp);
        match made {
            Ok(f) => {
                #[cfg(unix)]
                {
                    use std::os::unix::fs::PermissionsExt;
                    if let Err(e) = f.set_permissions(fs::Permissions::from_mode(0o600)) {
                        drop(f);
                        let _ = fs::remove_file(&tmp);
                        return Err(e);
                    }
                }
                return Ok((tmp, f));
            }
            Err(e) if e.kind() == io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(e),
        }
    }
}

fn write_private_inner(
    path: &Path,
    write: impl FnOnce(&mut File) -> io::Result<()>,
    mut nonce: impl FnMut() -> String,
) -> io::Result<()> {
    let parent = path
        .parent()
        .filter(|p| !p.as_os_str().is_empty())
        .unwrap_or(Path::new("."));
    let name = path
        .file_name()
        .ok_or_else(|| io::Error::new(io::ErrorKind::InvalidInput, "no file name"))?;
    #[cfg(unix)]
    let folder = fs::File::open(parent)?;
    let (tmp, mut f) = create_unique_private(
        parent,
        #[cfg(unix)]
        &folder,
        || {
            let mut n = name.to_os_string();
            n.push(format!(".{}.tmp", nonce()));
            n
        },
    )?;
    let result = (|| {
        write(&mut f)?;
        f.sync_all()?;
        drop(f);
        #[cfg(unix)]
        fs::rename(&tmp, path)?;
        #[cfg(windows)]
        replace(&tmp, path)?;
        #[cfg(unix)]
        let _ = folder.sync_all();
        Ok(())
    })();
    if result.is_err() {
        let _ = fs::remove_file(&tmp);
    }
    result
}

pub(crate) fn create_private_temp(dir: &Path, prefix: &str) -> io::Result<(PathBuf, File)> {
    #[cfg(unix)]
    let folder = fs::File::open(dir)?;
    create_unique_private(
        dir,
        #[cfg(unix)]
        &folder,
        || format!("{prefix}-{}.tmp", random_key()).into(),
    )
}

#[cfg(windows)]
fn replace(tmp: &Path, path: &Path) -> io::Result<()> {
    use windows_sys::Win32::Foundation::ERROR_ACCESS_DENIED;
    use windows_sys::Win32::Storage::FileSystem::{
        MoveFileExW, MOVEFILE_REPLACE_EXISTING, MOVEFILE_WRITE_THROUGH,
    };
    let from = crate::private_windows::verbatim(tmp)?;
    let to = crate::private_windows::verbatim(path)?;
    let moved = unsafe {
        MoveFileExW(
            from.as_ptr(),
            to.as_ptr(),
            MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH,
        )
    };
    if moved != 0 {
        return Ok(());
    }
    let e = io::Error::last_os_error();
    if e.raw_os_error() == Some(ERROR_ACCESS_DENIED as i32) {
        return fs::rename(tmp, path);
    }
    Err(e)
}

#[cfg(target_os = "macos")]
fn create_temp(folder: &fs::File, tmp: &Path) -> io::Result<fs::File> {
    crate::private_macos::create_new_in(folder, tmp, 0o600)
}
#[cfg(all(unix, not(target_os = "macos")))]
fn create_temp(_folder: &fs::File, tmp: &Path) -> io::Result<fs::File> {
    use std::os::unix::fs::OpenOptionsExt;
    fs::OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(0o600)
        .custom_flags(libc::O_NOFOLLOW)
        .open(tmp)
}
#[cfg(windows)]
fn create_temp(tmp: &Path) -> io::Result<fs::File> {
    crate::private_windows::create_new_private(tmp)
}

fn prepare_config(
    dir: &Path,
    init: impl FnOnce(&Path) -> Result<(), String>,
) -> Result<PathBuf, String> {
    let path = dir.join("config.json");
    #[cfg(target_os = "macos")]
    core_folder(dir, false)
        .and_then(|_| clear_core_folder(dir))
        .map_err(|e| format!("{}: {e}", dir.display()))?;
    if path.exists() {
        return Ok(path);
    }
    core_folder(dir, true).map_err(|e| format!("creating {}: {e}", dir.display()))?;
    init(&path)?;
    if !path.exists() {
        return Err(format!("the core wrote no config at {}", path.display()));
    }
    Ok(path)
}

#[cfg(test)]
pub fn ensure_config(dir: &Path) -> Result<PathBuf, String> {
    prepare_config(dir, |path| {
        let port = TcpListener::bind("127.0.0.1:0")
            .and_then(|l| l.local_addr())
            .map_err(|e| format!("finding a free port: {e}"))?
            .port();
        let cfg = serde_json::json!({
            "listen": format!("127.0.0.1:{port}"),
            "client_keys": [random_key()],
            "management_key": random_key(),
        });
        let text = serde_json::to_vec_pretty(&cfg).expect("a JSON value");
        write_private(path, &text).map_err(|e| format!("writing {}: {e}", path.display()))
    })
}

#[cfg(test)]
pub fn first_config_on_a_free_port(dir: &Path) -> PathBuf {
    prepare_config(dir, |path| {
        let out = std::process::Command::new(tests::real_core())
            .args(["init", "-config"])
            .arg(path)
            .args(["-port", "0"])
            .output()
            .map_err(|e| e.to_string())?;
        if out.status.success() {
            Ok(())
        } else {
            Err(String::from_utf8_lossy(&out.stderr).into_owned())
        }
    })
    .unwrap()
}

#[cfg(unix)]
fn core_command(program: &File, name: &Path) -> Result<Command, String> {
    use std::os::unix::process::CommandExt;
    let mut cmd = Command::new(crate::owned::exec_target(
        program,
        crate::owned::Writers::Nobody,
    )?);
    cmd.arg0(name);
    #[cfg(target_os = "linux")]
    unsafe {
        use std::os::fd::AsRawFd;
        let fd = program.as_raw_fd();
        cmd.pre_exec(move || {
            if libc::fcntl(fd, libc::F_SETFD, 0) != 0 {
                return Err(io::Error::last_os_error());
            }
            Ok(())
        });
    }
    Ok(cmd)
}
#[cfg(windows)]
fn core_command(program: &File, name: &Path) -> Result<crate::owned::windows::Command, String> {
    use crate::owned::windows::{self as w, Io, Kind};
    let mut c = w::Command::new(w::pin_file(program)?, Kind::Managed);
    c.arg0(name)
        .envs(std::env::vars_os())
        .stdin(Io::Null)
        .stdout(Io::Null)
        .stderr(Io::Piped);
    Ok(c)
}

pub fn core_config(program: &File, name: &Path, dir: &Path) -> Result<PathBuf, String> {
    prepare_config(dir, |path| init_config(program, name, path))
}

#[cfg(any(unix, windows))]
pub fn run_core(
    program: &File,
    name: &Path,
    args: &[&std::ffi::OsStr],
    limit: Duration,
) -> Result<crate::background::Ran, crate::background::Stopped> {
    use crate::background::{Ran, Stopped};
    use crate::timed::{drain, wait, Waited};
    let mut cmd = core_command(program, name)?;
    cmd.args(args);
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        cmd.stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .process_group(0);
    }
    #[cfg(windows)]
    {
        use crate::owned::windows::Io;
        cmd.stdin(Io::Null).stdout(Io::Piped).stderr(Io::Piped);
    }
    let mut child = start_when_free(BUSY_PAUSE, || cmd.spawn())
        .map_err(|e| format!("starting {}: {e}", name.display()))?;
    let out = drain(child.stdout.take());
    let err = drain(child.stderr.take());
    match wait(&mut child, &out, &err, limit)
        .map_err(|e| format!("waiting for {}: {e}", name.display()))?
    {
        Waited::Done(done) => Ok(Ran {
            code: done.status.code(),
            stdout: done.stdout,
            stderr: done.stderr,
        }),
        Waited::TimedOut => Err(Stopped::TimedOut),
        Waited::Lost => Err(Stopped::Failed(format!(
            "waiting for {}: its process could not be found",
            name.display()
        ))),
    }
}

fn init_config(program: &File, name: &Path, path: &Path) -> Result<(), String> {
    let mut cmd = core_command(program, name)?;
    cmd.args(["init", "-config"].map(std::ffi::OsStr::new))
        .args([path.as_os_str()]);
    #[cfg(unix)]
    let (status, said) = {
        cmd.stdin(Stdio::null()).stdout(Stdio::null());
        let out = start_when_free(BUSY_PAUSE, || cmd.output())
            .map_err(|e| format!("starting {}: {e}", name.display()))?;
        (
            out.status,
            String::from_utf8_lossy(&out.stderr).into_owned(),
        )
    };
    #[cfg(windows)]
    let (status, said) = {
        use std::io::Read;
        let mut child = start_when_free(BUSY_PAUSE, || cmd.spawn())
            .map_err(|e| format!("starting {}: {e}", name.display()))?;
        let mut said = String::new();
        if let Some(mut e) = child.stderr.take() {
            let _ = e.read_to_string(&mut said);
        }
        (child.wait().map_err(|e| e.to_string())?, said)
    };
    if status.success() {
        return Ok(());
    }
    let said = said.trim();
    Err(if said.is_empty() {
        format!("{} init: {status}", name.display())
    } else {
        said.to_string()
    })
}

#[cfg(target_os = "macos")]
fn clear_core_folder(dir: &Path) -> io::Result<()> {
    use crate::private_macos::{clear_entries, open_beneath};
    let root = fs::File::open(dir)?;
    clear_entries(&root)?;
    if let Some(f) = open_beneath(&root, "config.json", false)? {
        clear_entries(&f)?;
    }
    if let Some(d) = open_beneath(&root, "packages", true)? {
        clear_entries(&d)?;
    }
    if let Some(d) = open_beneath(&root, "credentials", true)? {
        clear_entries(&d)?;
        for e in fs::read_dir(dir.join("credentials"))? {
            if let Some(f) = open_beneath(&d, e?.file_name(), false)? {
                clear_entries(&f)?;
            }
        }
    }
    Ok(())
}

#[cfg(unix)]
fn core_folder(dir: &Path, private: bool) -> io::Result<()> {
    use std::os::unix::fs::{DirBuilderExt, MetadataExt, OpenOptionsExt, PermissionsExt};
    if let Some(parent) = dir.parent() {
        fs::create_dir_all(parent)?;
    }
    match fs::DirBuilder::new().mode(0o700).create(dir) {
        Err(e) if e.kind() != io::ErrorKind::AlreadyExists => return Err(e),
        _ => {}
    }
    if !private {
        return Ok(());
    }
    let f = match fs::OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_DIRECTORY | libc::O_NOFOLLOW | libc::O_CLOEXEC)
        .open(dir)
    {
        Err(e) if e.raw_os_error() == Some(libc::ELOOP) => return Ok(()),
        f => f?,
    };
    let m = f.metadata()?;
    if m.uid() == unsafe { libc::geteuid() } && m.mode() & 0o077 != 0 {
        f.set_permissions(fs::Permissions::from_mode(0o700))?;
    }
    Ok(())
}

#[cfg(not(unix))]
fn core_folder(dir: &Path, _private: bool) -> io::Result<()> {
    fs::create_dir_all(dir)
}

pub fn listen_addr(path: &Path) -> Result<SocketAddr, String> {
    let text = fs::read(path).map_err(|e| format!("reading {}: {e}", path.display()))?;
    let cfg: Value = serde_json::from_slice(&text)
        .map_err(|e| format!("{} is not JSON: {e}", path.display()))?;
    let listen = cfg.get("listen").and_then(Value::as_str).unwrap_or("");
    if let Ok(a) = listen.parse() {
        return Ok(a);
    }
    match listen.strip_prefix("localhost:").map(str::parse::<u16>) {
        Some(Ok(port)) => Ok(SocketAddr::from(([127, 0, 0, 1], port))),
        _ => Err(format!(
            "{}: listen {listen:?} is not an IP address and port (such as 127.0.0.1:8400), which the app needs to hold its core's port",
            path.display()
        )),
    }
}

#[cfg(unix)]
fn bind(addr: SocketAddr) -> Result<TcpListener, String> {
    let deadline = Instant::now() + Duration::from_secs(2);
    loop {
        match TcpListener::bind(addr) {
            Ok(l) => return Ok(l),
            Err(e) if e.kind() == io::ErrorKind::AddrInUse && Instant::now() < deadline => {
                std::thread::sleep(Duration::from_millis(50))
            }
            Err(e) => return Err(format!("listening on {addr} for the app's core: {e}")),
        }
    }
}

pub fn local_key_path(config: &Path) -> PathBuf {
    config.with_file_name("state").join("local-management-key")
}

pub(crate) fn is_key_hash(stored: &str) -> bool {
    stored.starts_with("$2")
}

fn read_local_key(path: &Path) -> Result<String, String> {
    let text = fs::read_to_string(path).map_err(|e| match e.kind() {
        io::ErrorKind::NotFound => "there is no such file".to_string(),
        _ => e.to_string(),
    })?;
    match text.trim() {
        "" => Err("the file is empty".into()),
        key => Ok(key.to_string()),
    }
}

#[derive(Clone)]
pub struct ManagementKey {
    current: Arc<Mutex<String>>,
    local_file: Option<PathBuf>,
}

impl ManagementKey {
    pub fn given(key: String) -> ManagementKey {
        ManagementKey {
            current: Arc::new(Mutex::new(key)),
            local_file: None,
        }
    }

    pub fn of_core(config: &Path) -> Result<ManagementKey, String> {
        let text = fs::read(config).map_err(|e| format!("reading {}: {e}", config.display()))?;
        let cfg: Value = serde_json::from_slice(&text)
            .map_err(|e| format!("{} is not JSON: {e}", config.display()))?;
        let stored = match cfg.get("management_key").and_then(Value::as_str) {
            Some(k) if !k.is_empty() => k,
            _ => {
                return Err(format!(
                    "{} sets no management_key, so the app cannot manage this core",
                    config.display()
                ))
            }
        };
        if !is_key_hash(stored) {
            return Ok(ManagementKey::given(stored.to_string()));
        }
        let path = local_key_path(config);
        let key = read_local_key(&path).map_err(|why| {
            format!(
                "core did not write its local key to {} ({why}), and {} keeps only a hash of the management key, so the app cannot manage this core",
                path.display(),
                config.display()
            )
        })?;
        Ok(ManagementKey {
            current: Arc::new(Mutex::new(key)),
            local_file: Some(path),
        })
    }

    pub fn current(&self) -> String {
        self.current
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .clone()
    }

    pub fn is_local(&self) -> bool {
        self.local_file.is_some()
    }

    fn reread(&self, refused: &str) -> Option<String> {
        let fresh = read_local_key(self.local_file.as_deref()?).ok()?;
        if fresh == refused {
            return None;
        }
        *self.current.lock().unwrap_or_else(|e| e.into_inner()) = fresh.clone();
        Some(fresh)
    }

    pub fn send<T>(&self, call: impl Fn(&str) -> T, refused: impl Fn(&T) -> bool) -> T {
        let key = self.current();
        let first = call(&key);
        if !refused(&first) {
            return first;
        }
        match self.reread(&key) {
            Some(fresh) => call(&fresh),
            None => first,
        }
    }
}

impl PartialEq for ManagementKey {
    fn eq(&self, other: &ManagementKey) -> bool {
        match (self.is_local(), other.is_local()) {
            (false, false) => self.current() == other.current(),
            (true, true) => Arc::ptr_eq(&self.current, &other.current),
            _ => false,
        }
    }
}

pub fn core_program(chosen: Option<&str>) -> Result<PathBuf, String> {
    if let Some(p) = chosen.filter(|p| !p.is_empty()) {
        let p = PathBuf::from(p);
        if !p.is_absolute() {
            return Err("the core program must be given as a full path".into());
        }
        return Ok(p);
    }
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    let name = if cfg!(windows) { "pluxy.exe" } else { "pluxy" };
    let beside = exe.with_file_name(name);
    if beside.is_file() {
        Ok(beside)
    } else {
        Err(format!(
            "no core program at {}: choose one on the Connection page",
            beside.display()
        ))
    }
}

pub type OnExit = Arc<dyn Fn() + Send + Sync>;

pub type Gone = Arc<AtomicBool>;

pub type Hold = Arc<TcpListener>;

pub struct ManagedCore {
    child: Arc<Mutex<Child>>,
    pid: u32,
    base: String,
    tail: Arc<Mutex<VecDeque<String>>>,
    status: Arc<Mutex<Option<ExitStatus>>>,
    gone: Gone,
    hold: Option<Hold>,
}

impl ManagedCore {
    pub fn start(
        program: File,
        name: &Path,
        dir: &Path,
        on_exit: Option<OnExit>,
    ) -> Result<ManagedCore, String> {
        let cfg = prepare_config(dir, |path| init_config(&program, name, path))?;
        #[cfg(unix)]
        let hold: Option<Hold> = Some(Arc::new(bind(listen_addr(&cfg)?)?));
        #[cfg(not(unix))]
        let hold: Option<Hold> = None;
        let mut cmd = core_command(&program, name)?;
        cmd.args([std::ffi::OsStr::new("-config"), cfg.as_os_str()]);
        #[cfg(unix)]
        if let Some(l) = &hold {
            use std::os::fd::AsRawFd;
            use std::os::unix::process::CommandExt;
            let lfd = l.as_raw_fd();
            cmd.arg("-listen-fd").arg(lfd.to_string());
            unsafe {
                cmd.pre_exec(move || {
                    if libc::fcntl(lfd, libc::F_SETFD, 0) != 0 {
                        return Err(io::Error::last_os_error());
                    }
                    Ok(())
                });
            }
        }
        cmd.current_dir(dir);
        #[cfg(unix)]
        cmd.stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::piped());
        #[cfg(target_os = "linux")]
        {
            use std::os::unix::process::CommandExt;
            unsafe {
                cmd.pre_exec(|| {
                    if libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM) != 0 {
                        return Err(io::Error::last_os_error());
                    }
                    Ok(())
                });
            }
        }
        let status: Arc<Mutex<Option<ExitStatus>>> = Arc::new(Mutex::new(None));
        let gone: Gone = Arc::new(AtomicBool::new(false));
        let (started_tx, started_rx) = mpsc::channel();
        let st = Arc::clone(&status);
        let g = Arc::clone(&gone);
        let waiting = hold.as_ref().map(Arc::downgrade);
        let name = name.display().to_string();
        std::thread::spawn(move || {
            let spawned = start_when_free(BUSY_PAUSE, || cmd.spawn());
            drop(program);
            let mut child = match spawned {
                Ok(c) => c,
                Err(e) => {
                    let _ = started_tx.send(Err(format!("starting {name}: {e}")));
                    return;
                }
            };
            #[cfg(target_os = "linux")]
            let mut exit_fd = pidfd(child.id());
            let stderr = child.stderr.take().expect("piped stderr");
            let child = Arc::new(Mutex::new(child));
            let _ = started_tx.send(Ok((Arc::clone(&child), stderr)));
            loop {
                #[cfg(target_os = "linux")]
                if let Some(fd) = &exit_fd {
                    if exited_fd(fd) {
                        g.store(true, Ordering::SeqCst);
                    } else {
                        exit_fd = None;
                    }
                }
                let done = child.lock().unwrap().try_wait();
                match done {
                    Ok(None) => std::thread::sleep(Duration::from_millis(100)),
                    Ok(Some(s)) => {
                        g.store(true, Ordering::SeqCst);
                        *st.lock().unwrap() = Some(s);
                        break;
                    }
                    Err(_) => {
                        g.store(true, Ordering::SeqCst);
                        break;
                    }
                }
            }
            if let Some(f) = on_exit {
                f();
            }
            if let Some(w) = waiting {
                refuse_waiting(w);
            }
        });
        let (child, stderr) = started_rx.recv().map_err(|e| e.to_string())??;
        let pid = child.lock().unwrap().id();
        let tail = Arc::new(Mutex::new(VecDeque::with_capacity(TAIL)));
        let (tx, rx) = mpsc::channel::<String>();
        let lines = Arc::clone(&tail);
        std::thread::spawn(move || pump_stderr(stderr, &lines, tx));
        let mut core = ManagedCore {
            child,
            pid,
            base: String::new(),
            tail,
            status,
            gone,
            hold,
        };
        let deadline = Instant::now() + START_TIMEOUT;
        let mut gone: Option<Instant> = None;
        loop {
            match rx.recv_timeout(Duration::from_millis(100)) {
                Ok(addr) => {
                    if let Some(l) = &core.hold {
                        let given = l.local_addr().map_err(|e| e.to_string())?;
                        let said = addr
                            .split_once("://")
                            .and_then(|(_, a)| a.parse::<SocketAddr>().ok());
                        if said != Some(given) {
                            core.kill();
                            return Err(format!(
                                "the started core is not listening on the socket the app gave it ({given}): it said {addr}"
                            ));
                        }
                    }
                    core.base = addr;
                    return Ok(core);
                }
                Err(mpsc::RecvTimeoutError::Timeout) if Instant::now() < deadline => {
                    if core.exited().is_some() {
                        let since = *gone.get_or_insert_with(Instant::now);
                        if since.elapsed() > Duration::from_secs(1) {
                            return Err(core.exited().unwrap_or_default());
                        }
                    }
                }
                Err(_) => {
                    let timed_out = Instant::now() >= deadline;
                    if !timed_out {
                        core.wait(Duration::from_secs(2));
                    }
                    core.kill();
                    let why = core.exited().unwrap_or_default();
                    return Err(if timed_out {
                        format!(
                            "core did not say where it listens within {}s ({why})",
                            START_TIMEOUT.as_secs()
                        )
                    } else {
                        why
                    });
                }
            }
        }
    }

    pub fn base(&self) -> &str {
        &self.base
    }

    pub fn set_base(&mut self, base: String) {
        self.base = base;
    }

    pub fn pid(&self) -> u32 {
        self.pid
    }

    #[cfg(windows)]
    pub(crate) fn pin(&self) -> Result<crate::owned::Pin, String> {
        self.child
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .pin()
            .map_err(|e| format!("holding the core's process: {e}"))
    }

    pub fn gone(&self) -> Gone {
        Arc::clone(&self.gone)
    }

    pub fn hold(&self) -> Option<Hold> {
        self.hold.clone()
    }

    pub fn exited(&self) -> Option<String> {
        let status = (*self.status.lock().unwrap())?;
        let last = self
            .tail
            .lock()
            .unwrap()
            .back()
            .cloned()
            .unwrap_or_default();
        Some(format!("core exited ({status}): {last}"))
    }

    fn wait(&self, t: Duration) -> bool {
        let deadline = Instant::now() + t;
        while Instant::now() < deadline {
            if self.status.lock().unwrap().is_some() {
                return true;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
        self.status.lock().unwrap().is_some()
    }

    fn kill(&self) {
        self.gone.store(true, Ordering::SeqCst);
        {
            let mut c = self.child.lock().unwrap();
            if !matches!(c.try_wait(), Ok(None)) {
                return;
            }
            let _ = c.kill();
        }
        self.wait(STOP_TIMEOUT);
    }

    pub fn stop(&mut self) {
        self.gone.store(true, Ordering::SeqCst);
        {
            let mut c = self.child.lock().unwrap();
            if !matches!(c.try_wait(), Ok(None)) {
                drop(c);
                self.wait(Duration::from_secs(1));
                return;
            }
            if !crate::owned::term_process(&c) {
                let _ = c.kill();
            }
        }
        if !self.wait(STOP_TIMEOUT) {
            self.kill();
        }
    }
}

fn pump_stderr(
    mut stderr: impl Read,
    tail: &Mutex<VecDeque<String>>,
    listening: mpsc::Sender<String>,
) {
    let mut tx = Some(listening);
    let mut lines = LineSplitter::new();
    let mut chunk = vec![0u8; 8 << 10];
    let mut on_line = |line: &str| {
        let line = line.strip_suffix('\r').unwrap_or(line);
        eprintln!("core: {line}");
        if let Some(addr) = line.strip_prefix("pluxy: listening on ") {
            if let Some(tx) = tx.take() {
                let _ = tx.send(addr.to_string());
            }
        }
        let mut t = tail.lock().unwrap();
        if t.len() == TAIL {
            t.pop_front();
        }
        t.push_back(line.to_string());
    };
    loop {
        match stderr.read(&mut chunk) {
            Ok(0) | Err(_) => break,
            Ok(n) => lines.push(&chunk[..n], &mut on_line),
        }
    }
    lines.finish(&mut on_line);
}

fn refuse_waiting(socket: Weak<TcpListener>) {
    while let Some(l) = socket.upgrade() {
        let _ = l.set_nonblocking(true);
        while let Ok((c, _)) = l.accept() {
            drop(c);
        }
        #[cfg(unix)]
        {
            use std::os::fd::AsRawFd;
            let mut p = libc::pollfd {
                fd: l.as_raw_fd(),
                events: libc::POLLIN,
                revents: 0,
            };
            unsafe { libc::poll(&mut p, 1, 100) };
        }
        #[cfg(not(unix))]
        std::thread::sleep(Duration::from_millis(100));
    }
}

#[cfg(target_os = "linux")]
fn pidfd(pid: u32) -> Option<std::os::fd::OwnedFd> {
    use std::os::fd::FromRawFd;
    let fd = unsafe { libc::syscall(libc::SYS_pidfd_open, pid as libc::pid_t, 0) };
    (fd >= 0).then(|| unsafe { std::os::fd::OwnedFd::from_raw_fd(fd as libc::c_int) })
}

#[cfg(target_os = "linux")]
fn exited_fd(fd: &std::os::fd::OwnedFd) -> bool {
    use std::os::fd::AsRawFd;
    let mut p = libc::pollfd {
        fd: fd.as_raw_fd(),
        events: libc::POLLIN,
        revents: 0,
    };
    loop {
        match unsafe { libc::poll(&mut p, 1, -1) } {
            1.. => return p.revents & libc::POLLIN != 0,
            _ if io::Error::last_os_error().kind() == io::ErrorKind::Interrupted => continue,
            _ => return false,
        }
    }
}

#[cfg(target_os = "linux")]
pub fn owns_listener(core: &ManagedCore, base: &str) -> Result<(), String> {
    if !listens_alone(core.pid(), base)? || core.exited().is_some() {
        return Err(format!(
            "the started core is not listening on {base} itself"
        ));
    }
    Ok(())
}

#[cfg(target_os = "linux")]
pub fn listens_alone(pid: u32, base: &str) -> Result<bool, String> {
    let Some(at) = socket_of(base) else {
        return Ok(false);
    };
    let listening =
        listening_inodes(at).map_err(|e| format!("reading this computer's sockets: {e}"))?;
    let own = socket_inodes(pid).map_err(|e| format!("reading the core's open files: {e}"))?;
    Ok(!listening.is_empty() && listening.iter().all(|i| own.contains(i)))
}

#[cfg(any(target_os = "linux", windows))]
fn socket_of(base: &str) -> Option<SocketAddr> {
    let u = url::Url::parse(base).ok()?;
    let ip: std::net::IpAddr = match u.host()? {
        url::Host::Ipv4(a) => a.into(),
        url::Host::Ipv6(a) => a.into(),
        url::Host::Domain("localhost") => std::net::Ipv4Addr::LOCALHOST.into(),
        url::Host::Domain(_) => return None,
    };
    Some(SocketAddr::new(ip, u.port_or_known_default()?))
}

#[cfg(target_os = "linux")]
fn proc_net_socket(local: &str) -> Option<SocketAddr> {
    let (ip, port) = local.rsplit_once(':')?;
    let port = u16::from_str_radix(port, 16).ok()?;
    let mut bytes = Vec::with_capacity(16);
    for word in 0..ip.len() / 8 {
        let word = u32::from_str_radix(ip.get(word * 8..word * 8 + 8)?, 16).ok()?;
        bytes.extend(word.to_ne_bytes());
    }
    let ip: std::net::IpAddr = match bytes.len() {
        4 => <[u8; 4]>::try_from(bytes).ok()?.into(),
        16 => <[u8; 16]>::try_from(bytes).ok()?.into(),
        _ => return None,
    };
    Some(SocketAddr::new(ip.to_canonical(), port))
}

#[cfg(any(target_os = "linux", windows))]
fn answers_at(listener: SocketAddr, at: SocketAddr) -> bool {
    listener.port() == at.port()
        && (listener.ip() == at.ip().to_canonical()
            || listener.ip().is_unspecified()
            || at.ip().is_unspecified())
}

#[cfg(windows)]
pub fn owns_listener(core: &ManagedCore, base: &str) -> Result<(), String> {
    let not = || format!("the started core is not listening on {base} itself");
    let at = socket_of(base).ok_or_else(not)?;
    let owners =
        listener_owners(at).map_err(|e| format!("reading this computer's listeners: {e}"))?;
    if core.exited().is_some() || owners.is_empty() || owners.iter().any(|p| *p != core.pid()) {
        return Err(not());
    }
    Ok(())
}

#[cfg(windows)]
fn listener_owners(at: SocketAddr) -> io::Result<Vec<u32>> {
    use windows_sys::Win32::NetworkManagement::IpHelper::TCP_TABLE_OWNER_PID_LISTENER;
    Ok(tcp_table(TCP_TABLE_OWNER_PID_LISTENER)?
        .into_iter()
        .filter(|r| answers_at(r.local, at))
        .map(|r| r.pid)
        .collect())
}

#[cfg(windows)]
struct TcpRow {
    local: std::net::SocketAddr,
    remote: std::net::SocketAddr,
    state: u32,
    pid: u32,
}

#[cfg(windows)]
fn tcp_table(class: i32) -> io::Result<Vec<TcpRow>> {
    use std::net::{Ipv4Addr, Ipv6Addr, SocketAddr, SocketAddrV6};
    use windows_sys::Win32::Foundation::{ERROR_INSUFFICIENT_BUFFER, NO_ERROR};
    use windows_sys::Win32::NetworkManagement::IpHelper::{
        GetExtendedTcpTable, MIB_TCP6TABLE_OWNER_PID, MIB_TCPTABLE_OWNER_PID,
    };
    use windows_sys::Win32::Networking::WinSock::{AF_INET, AF_INET6};
    let port = |p: u32| u16::from_be(p as u16);
    let v4 = |a: u32, p: u32| SocketAddr::from((Ipv4Addr::from(a.to_ne_bytes()), port(p)));
    let v6 =
        |a: [u8; 16], p: u32| SocketAddr::V6(SocketAddrV6::new(Ipv6Addr::from(a), port(p), 0, 0));
    let mut rows = Vec::new();
    for family in [AF_INET, AF_INET6] {
        let mut buf: Vec<u64> = Vec::new();
        let mut size = 0u32;
        loop {
            let r = unsafe {
                GetExtendedTcpTable(
                    buf.as_mut_ptr().cast(),
                    &mut size,
                    0,
                    u32::from(family),
                    class,
                    0,
                )
            };
            match r {
                NO_ERROR => break,
                ERROR_INSUFFICIENT_BUFFER => buf = vec![0; (size as usize).div_ceil(8) + 1],
                e => return Err(io::Error::from_raw_os_error(e as i32)),
            }
        }
        if buf.is_empty() {
            continue;
        }
        unsafe {
            if family == AF_INET {
                let t = &*(buf.as_ptr() as *const MIB_TCPTABLE_OWNER_PID);
                let t = std::slice::from_raw_parts(t.table.as_ptr(), t.dwNumEntries as usize);
                rows.extend(t.iter().map(|r| TcpRow {
                    local: v4(r.dwLocalAddr, r.dwLocalPort),
                    remote: v4(r.dwRemoteAddr, r.dwRemotePort),
                    state: r.dwState,
                    pid: r.dwOwningPid,
                }));
            } else {
                let t = &*(buf.as_ptr() as *const MIB_TCP6TABLE_OWNER_PID);
                let t = std::slice::from_raw_parts(t.table.as_ptr(), t.dwNumEntries as usize);
                rows.extend(t.iter().map(|r| TcpRow {
                    local: v6(r.ucLocalAddr, r.dwLocalPort),
                    remote: v6(r.ucRemoteAddr, r.dwRemotePort),
                    state: r.dwState,
                    pid: r.dwOwningPid,
                }));
            }
        }
    }
    Ok(rows)
}

#[cfg(windows)]
pub(crate) fn accepted_by(
    pid: u32,
    local: std::net::SocketAddr,
    peer: std::net::SocketAddr,
) -> Result<(), String> {
    use windows_sys::Win32::NetworkManagement::IpHelper::TCP_TABLE_OWNER_PID_CONNECTIONS;
    const SYN_RCVD: u32 = 4;
    const ESTABLISHED: u32 = 5;
    let same = |a: &std::net::SocketAddr, b: &std::net::SocketAddr| {
        a.ip().to_canonical() == b.ip().to_canonical() && a.port() == b.port()
    };
    let mut why = format!("the other end of {local} -> {peer} is not in this computer's table");
    for _ in 0..100 {
        let rows = tcp_table(TCP_TABLE_OWNER_PID_CONNECTIONS)
            .map_err(|e| format!("reading this computer's connections: {e}"))?;
        let other = rows.iter().find(|r| {
            same(&r.local, &peer)
                && same(&r.remote, &local)
                && matches!(r.state, SYN_RCVD | ESTABLISHED)
        });
        match other {
            Some(r) if r.pid == pid => return Ok(()),
            Some(r) => {
                let by = r.pid;
                why =
                    format!("{local} -> {peer} was accepted by process {by}, not the core ({pid})");
            }
            None => {}
        }
        std::thread::sleep(std::time::Duration::from_millis(10));
    }
    Err(why)
}

#[cfg(target_os = "macos")]
pub fn owns_listener(core: &ManagedCore, base: &str) -> Result<(), String> {
    let not = || format!("the started core is not listening on {base} itself");
    let u = url::Url::parse(base).map_err(|_| not())?;
    let port = u.port_or_known_default().ok_or_else(not)?;
    let ip: std::net::IpAddr = match u.host() {
        Some(url::Host::Ipv4(a)) => a.into(),
        Some(url::Host::Ipv6(a)) => a.into(),
        _ => return Err(not()),
    };
    let held = core.hold.as_ref().and_then(|l| l.local_addr().ok());
    if core.exited().is_some() || held != Some(SocketAddr::new(ip, port)) {
        return Err(not());
    }
    Ok(())
}

#[cfg(target_os = "linux")]
fn listening_inodes(at: SocketAddr) -> io::Result<Vec<u64>> {
    let mut found = Vec::new();
    for table in ["/proc/net/tcp", "/proc/net/tcp6"] {
        let text = match fs::read_to_string(table) {
            Ok(t) => t,
            Err(e) if e.kind() == io::ErrorKind::NotFound => continue,
            Err(e) => return Err(e),
        };
        for line in text.lines().skip(1) {
            let f: Vec<&str> = line.split_whitespace().collect();
            let (Some(local), Some(st), Some(inode)) = (f.get(1), f.get(3), f.get(9)) else {
                continue;
            };
            if *st == "0A" && proc_net_socket(local).is_some_and(|l| answers_at(l, at)) {
                if let Ok(i) = inode.parse() {
                    found.push(i);
                }
            }
        }
    }
    Ok(found)
}

#[cfg(target_os = "linux")]
fn socket_inodes(pid: u32) -> io::Result<std::collections::HashSet<u64>> {
    let mut own = std::collections::HashSet::new();
    for e in fs::read_dir(format!("/proc/{pid}/fd"))? {
        let Ok(link) = fs::read_link(e?.path()) else {
            continue;
        };
        let link = link.to_string_lossy();
        if let Some(i) = link
            .strip_prefix("socket:[")
            .and_then(|r| r.strip_suffix(']'))
            .and_then(|i| i.parse().ok())
        {
            own.insert(i);
        }
    }
    Ok(own)
}

impl Drop for ManagedCore {
    fn drop(&mut self) {
        self.stop();
    }
}

#[cfg(test)]
pub(crate) use tests::real_core;

#[cfg(test)]
mod tests {
    #[cfg(unix)]
    #[test]
    fn private_write_refuses_planted_temp_symlinks() {
        use std::os::unix::{
            ffi::OsStrExt,
            fs::{symlink, PermissionsExt},
        };
        let dir = std::env::temp_dir().join(format!("pluxy-private-{}", super::random_key()));
        std::fs::create_dir(&dir).unwrap();
        let path = dir.join("connection.json");
        let victim = dir.join("victim");
        std::fs::write(&victim, b"untouched").unwrap();
        let planted = dir.join("connection.json.planted.tmp");
        symlink(&victim, &planted).unwrap();
        let old_temp = path.with_extension("tmp");
        symlink(&victim, &old_temp).unwrap();
        let mut nonces = ["planted".to_string(), super::random_key()].into_iter();
        let key = super::random_key();
        super::write_private_with_nonce(&path, key.as_bytes(), || nonces.next().unwrap()).unwrap();
        assert_eq!(std::fs::read(&victim).unwrap(), b"untouched");
        assert_eq!(std::fs::read(&path).unwrap(), key.as_bytes());
        assert_eq!(
            std::fs::metadata(&path).unwrap().permissions().mode() & 0o777,
            0o600
        );
        assert_eq!(
            std::fs::read_link(&planted).unwrap().as_os_str().as_bytes(),
            victim.as_os_str().as_bytes()
        );
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 4);
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[cfg(windows)]
    #[test]
    fn private_write_is_private_on_windows() {
        use crate::private_windows::tests::private;
        let dir = std::env::temp_dir().join(format!("pluxy-private-{}", super::random_key()));
        std::fs::create_dir(&dir).unwrap();
        let path = dir.join("connection.json");
        std::fs::write(&path, b"{}").unwrap();
        assert!(!private(&path));
        let key = super::random_key();
        super::write_private(&path, key.as_bytes()).unwrap();
        assert_eq!(std::fs::read(&path).unwrap(), key.as_bytes());
        assert!(private(&path));
        assert_eq!(std::fs::read_dir(&dir).unwrap().count(), 1);
        let deep = dir.join("d".repeat(200));
        std::fs::create_dir(&deep).unwrap();
        let long = deep.join("index.json");
        assert!(long.as_os_str().len() > 260, "{}", long.display());
        super::write_private(&long, key.as_bytes()).unwrap();
        assert_eq!(std::fs::read(&long).unwrap(), key.as_bytes());
        assert!(private(&long));
        let held = std::fs::File::open(&path).unwrap();
        let again = super::random_key();
        super::write_private(&path, again.as_bytes()).unwrap();
        drop(held);
        assert_eq!(std::fs::read(&path).unwrap(), again.as_bytes());
        assert!(private(&path));
        std::fs::remove_dir_all(dir).unwrap();
    }

    use super::*;

    #[cfg(target_os = "macos")]
    #[test]
    fn private_write_has_no_access_list_on_macos() {
        let dir = temp("acl");
        crate::private_macos::add_entry(&dir, "everyone allow list,file_inherit");
        let has =
            |p: &Path| crate::private_macos::has_entries(&fs::File::open(p).unwrap()).unwrap();
        let plain = dir.join("plain.json");
        fs::write(&plain, b"{}").unwrap();
        assert!(has(&plain));
        let folder = fs::File::open(&dir).unwrap();
        let made = create_temp(&folder, &dir.join("connection.json.tmp")).unwrap();
        assert!(!crate::private_macos::has_entries(&made).unwrap());
        let path = dir.join("connection.json");
        write_private(&path, b"{}").unwrap();
        assert!(!has(&path));
        fs::remove_dir_all(dir).unwrap();
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn the_core_folder_keeps_no_access_list() {
        use crate::private_macos::add_entry;
        let base = temp("core-acl");
        let dir = base.join("core");
        ensure_config(&dir).unwrap();
        let creds = dir.join("credentials");
        let packages = dir.join("packages");
        fs::create_dir_all(&creds).unwrap();
        fs::create_dir_all(&packages).unwrap();
        let cred = creds.join("account.json");
        fs::write(&cred, b"{}").unwrap();
        let outside = base.join("outside.json");
        fs::write(&outside, b"{}").unwrap();
        add_entry(&outside, "everyone allow read");
        std::os::unix::fs::symlink(&outside, creds.join("link.json")).unwrap();
        let inherit = "everyone allow list,file_inherit,directory_inherit";
        add_entry(&dir, inherit);
        add_entry(&dir.join("config.json"), "everyone allow write");
        add_entry(&creds, inherit);
        add_entry(&packages, inherit);
        add_entry(&cred, "everyone allow read");
        let has =
            |p: &Path| crate::private_macos::has_entries(&fs::File::open(p).unwrap()).unwrap();
        let all = [&dir, &dir.join("config.json"), &creds, &packages, &cred];
        for p in all {
            assert!(has(p), "{}", p.display());
        }
        ensure_config(&dir).unwrap();
        for p in all {
            assert!(!has(p), "{}", p.display());
        }
        assert!(has(&outside));
        fs::remove_dir_all(base).unwrap();
    }

    #[cfg(unix)]
    #[test]
    fn init_finds_the_core_folder_private() {
        use std::os::unix::fs::PermissionsExt;
        let mode = |p: &Path| fs::metadata(p).unwrap().permissions().mode() & 0o777;
        let base = temp("core-mode");
        let made = base.join("data").join("core");
        let earlier = base.join("earlier");
        fs::create_dir(&earlier).unwrap();
        fs::set_permissions(&earlier, fs::Permissions::from_mode(0o775)).unwrap();
        for dir in [&made, &earlier] {
            let mut seen = None;
            prepare_config(dir, |path| {
                seen = Some(mode(path.parent().unwrap()));
                write_private(path, b"{}").map_err(|e| e.to_string())
            })
            .unwrap();
            assert_eq!(seen, Some(0o700), "{}", dir.display());
        }
        fs::remove_dir_all(base).unwrap();
    }

    fn temp(name: &str) -> PathBuf {
        let d = std::env::temp_dir().join(format!("pluxy-app-{name}-{}", random_key()));
        fs::create_dir_all(&d).unwrap();
        d
    }

    #[cfg(unix)]
    #[test]
    fn the_core_writes_the_first_config_once() {
        let dir = temp("config");
        let args = dir.join("args");
        let core = script(
            &dir,
            &format!(
                "echo \"$@\" >> '{}'\n[ \"$1\" = init ] || exit 2\nprintf '{{\"listen\":\"127.0.0.1:1\",\"management_key\":\"from-init\"}}' > \"$3\"",
                args.display()
            ),
        );
        let program = File::open(&core).unwrap();
        let init = |path: &Path| init_config(&program, Path::new("pluxy"), path);
        let path = prepare_config(&dir.join("core"), init).unwrap();
        assert_eq!(
            ManagementKey::of_core(&path).unwrap().current(),
            "from-init"
        );
        assert_eq!(
            fs::read_to_string(&args).unwrap(),
            format!("init -config {}\n", path.display())
        );
        fs::write(
            &path,
            br#"{"listen":"127.0.0.1:1","management_key":"mine"}"#,
        )
        .unwrap();
        prepare_config(&dir.join("core"), init).unwrap();
        assert_eq!(ManagementKey::of_core(&path).unwrap().current(), "mine");
        assert_eq!(fs::read_to_string(&args).unwrap().lines().count(), 1);
        fs::write(&path, br#"{"listen":"127.0.0.1:1"}"#).unwrap();
        assert!(ManagementKey::of_core(&path)
            .err()
            .unwrap()
            .contains("no management_key"));
        let other = temp("config-fails");
        let failing = script(&other, "echo 'pluxy: cannot write there' >&2\nexit 1");
        let program = File::open(&failing).unwrap();
        let err = prepare_config(&other.join("core"), |path| {
            init_config(&program, Path::new("pluxy"), path)
        })
        .unwrap_err();
        assert_eq!(err, "pluxy: cannot write there");
        fs::remove_dir_all(dir).unwrap();
        fs::remove_dir_all(other).unwrap();
    }

    fn hashed_config(dir: &Path) -> PathBuf {
        let config = dir.join("config.json");
        let cfg = serde_json::json!({
            "listen": "127.0.0.1:1",
            "management_key": format!("$2a$10${}", "x".repeat(53)),
        });
        fs::write(&config, cfg.to_string()).unwrap();
        config
    }

    fn write_local_key(config: &Path, key: &str) {
        let path = local_key_path(config);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, format!("{key}\n")).unwrap();
    }

    #[test]
    fn a_clear_key_in_the_config_is_sent_while_it_stays_clear() {
        let dir = temp("clear-key");
        let config = dir.join("config.json");
        fs::write(
            &config,
            br#"{"listen":"127.0.0.1:1","management_key":"still-clear"}"#,
        )
        .unwrap();
        write_local_key(&config, "from-core");
        let key = ManagementKey::of_core(&config).unwrap();
        assert_eq!(key.current(), "still-clear");
        assert!(!key.is_local());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_hashed_config_sends_the_local_key_core_wrote() {
        let dir = temp("local-key");
        let config = hashed_config(&dir);
        assert_eq!(
            local_key_path(&config),
            dir.join("state").join("local-management-key")
        );
        write_local_key(&config, "from-core");
        let key = ManagementKey::of_core(&config).unwrap();
        assert_eq!(key.current(), "from-core");
        assert!(key.is_local());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_bcrypt_lookalike_is_never_sent_as_the_key() {
        let dir = temp("lookalike");
        let config = dir.join("config.json");
        write_local_key(&config, "from-core");
        let salt = "x".repeat(53);
        for stored in [
            format!("$2x$10${salt}"),
            format!("$2$10${salt}"),
            format!("$2a$10${}", &salt[..52]),
            format!("$2a$10${salt}A"),
            format!("$2b$10${salt}"),
            format!("$2y$10${salt}"),
        ] {
            let cfg = serde_json::json!({"listen": "127.0.0.1:1", "management_key": stored});
            fs::write(&config, cfg.to_string()).unwrap();
            let key = ManagementKey::of_core(&config).unwrap();
            assert_eq!(key.current(), "from-core", "{stored}");
            assert!(key.is_local(), "{stored}");
        }
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_hashed_config_without_a_local_key_says_core_did_not_write_it() {
        let dir = temp("no-local-key");
        let config = hashed_config(&dir);
        let err = ManagementKey::of_core(&config).err().unwrap();
        assert!(
            err.contains("core did not write its local key")
                && err.contains("there is no such file"),
            "{err}"
        );
        write_local_key(&config, "");
        let err = ManagementKey::of_core(&config).err().unwrap();
        assert!(err.contains("the file is empty"), "{err}");
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_refused_local_key_is_read_again_once_and_shared() {
        let dir = temp("reread");
        let config = hashed_config(&dir);
        write_local_key(&config, "before-restart");
        let key = ManagementKey::of_core(&config).unwrap();
        let elsewhere = key.clone();
        write_local_key(&config, "after-restart");
        let sent = std::cell::RefCell::new(Vec::new());
        let status = key.send(
            |k| {
                sent.borrow_mut().push(k.to_string());
                if k == "after-restart" {
                    200
                } else {
                    401
                }
            },
            |s| *s == 401,
        );
        assert_eq!(status, 200);
        assert_eq!(*sent.borrow(), ["before-restart", "after-restart"]);
        assert_eq!(elsewhere.current(), "after-restart");
        assert!(key == elsewhere);
        sent.borrow_mut().clear();
        let status = elsewhere.send(
            |k| {
                sent.borrow_mut().push(k.to_string());
                401
            },
            |s| *s == 401,
        );
        assert_eq!(status, 401);
        assert_eq!(*sent.borrow(), ["after-restart"]);
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_refused_clear_key_is_not_read_again() {
        let key = ManagementKey::given("typed".into());
        let sent = std::cell::Cell::new(0);
        let status = key.send(
            |_| {
                sent.set(sent.get() + 1);
                401
            },
            |s| *s == 401,
        );
        assert_eq!((status, sent.get()), (401, 1));
        assert!(key == ManagementKey::given("typed".into()));
    }

    #[test]
    fn the_real_core_is_managed_with_the_local_key_it_writes_at_start() {
        let program = real_core();
        let dir = temp("real-local-key");
        let config = first_config_on_a_free_port(&dir);
        write_local_key(&config, "stale-from-an-earlier-run");
        let mut core =
            ManagedCore::start(File::open(&program).unwrap(), &program, &dir, None).unwrap();
        let key = ManagementKey::of_core(&config).unwrap();
        assert!(key.is_local());
        assert_ne!(key.current(), "stale-from-an-earlier-run");
        let client = crate::client::Client::for_core(core.base(), &core).unwrap();
        let r = client.call(&key.current(), "GET", "/status", None);
        assert_eq!(r.status, 200, "{r:?}");
        let r = client.call("stale-from-an-earlier-run", "GET", "/status", None);
        assert_eq!(r.status, 401, "{r:?}");
        core.stop();
        // https://learn.microsoft.com/en-us/windows/console/attachconsole
        #[cfg(unix)]
        assert!(!local_key_path(&config).exists());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn the_core_program_is_never_looked_up_on_path() {
        assert!(core_program(Some("pluxy"))
            .unwrap_err()
            .contains("full path"));
        #[cfg(windows)]
        let full = r"C:\opt\pluxy\pluxy";
        #[cfg(not(windows))]
        let full = "/opt/pluxy/pluxy";
        assert_eq!(core_program(Some(full)).unwrap(), PathBuf::from(full));
        assert!(core_program(None).unwrap_err().contains("no core program"));
    }

    #[cfg(unix)]
    fn listening(dir: &Path) -> String {
        let addr = listen_addr(&ensure_config(dir).unwrap()).unwrap();
        format!("echo 'pluxy: listening on http://{addr}' >&2")
    }

    #[cfg(unix)]
    fn script(dir: &Path, body: &str) -> PathBuf {
        let script = dir.join("core.sh");
        fs::write(&script, format!("#!/bin/sh\n{body}\n")).unwrap();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(&script, fs::Permissions::from_mode(0o755)).unwrap();
        }
        script
    }

    #[cfg(unix)]
    fn still_running(pid: &str) -> bool {
        let out = std::process::Command::new("ps")
            .args(["-o", "stat=", "-p", pid])
            .output()
            .unwrap();
        let stat = String::from_utf8_lossy(&out.stdout);
        let stat = stat.trim();
        !stat.is_empty() && !stat.starts_with('Z')
    }

    #[test]
    #[cfg(unix)]
    fn a_run_past_its_limit_ends_the_whole_process_group() {
        let dir = temp("limit");
        let pids = dir.join("grandchild");
        let program = script(
            &dir,
            &format!("sleep 60 &\necho $! > '{}'\nsleep 60", pids.display()),
        );
        let started = Instant::now();
        let outcome = run_core(
            &File::open(&program).unwrap(),
            &program,
            &[],
            Duration::from_secs(1),
        );
        let took = started.elapsed();
        assert!(
            matches!(outcome, Err(crate::background::Stopped::TimedOut)),
            "{:?}",
            outcome.map(|r| r.code)
        );
        assert!(took < Duration::from_secs(8), "took {took:?}");
        let grandchild = fs::read_to_string(&pids).unwrap().trim().to_string();
        let deadline = Instant::now() + Duration::from_secs(3);
        while still_running(&grandchild) && Instant::now() < deadline {
            std::thread::sleep(Duration::from_millis(20));
        }
        assert!(
            !still_running(&grandchild),
            "the grandchild {grandchild} still runs"
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    #[cfg(unix)]
    fn a_run_within_its_limit_returns_its_exit_code_and_both_streams() {
        let dir = temp("within");
        let program = script(&dir, "echo said\necho complained >&2\nexit 3");
        let ran = run_core(
            &File::open(&program).unwrap(),
            &program,
            &[],
            Duration::from_secs(30),
        )
        .unwrap();
        assert_eq!(ran.code, Some(3));
        assert_eq!(ran.stdout, b"said\n");
        assert_eq!(ran.stderr, b"complained\n");
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    #[cfg(windows)]
    fn a_windows_run_within_its_limit_returns_its_exit_code_and_both_streams() {
        use std::ffi::OsStr;
        let root = std::env::var_os("SystemRoot").expect("SystemRoot");
        let cmd = Path::new(&root).join("System32").join("cmd.exe");
        let ran = run_core(
            &File::open(&cmd).unwrap(),
            &cmd,
            &[
                OsStr::new("/d"),
                OsStr::new("/c"),
                OsStr::new("(echo said)& (echo complained 1>&2)& exit /b 3"),
            ],
            Duration::from_secs(30),
        )
        .unwrap();
        assert_eq!(ran.code, Some(3));
        assert_eq!(String::from_utf8_lossy(&ran.stdout).trim(), "said");
        assert_eq!(String::from_utf8_lossy(&ran.stderr).trim(), "complained");
    }

    #[test]
    #[cfg(windows)]
    fn a_windows_run_past_its_limit_times_out() {
        use std::ffi::OsStr;
        let root = std::env::var_os("SystemRoot").expect("SystemRoot");
        let cmd = Path::new(&root).join("System32").join("cmd.exe");
        let started = Instant::now();
        let outcome = run_core(
            &File::open(&cmd).unwrap(),
            &cmd,
            &[
                OsStr::new("/d"),
                OsStr::new("/c"),
                OsStr::new("ping -n 30 127.0.0.1 >nul"),
            ],
            Duration::from_millis(500),
        );
        let took = started.elapsed();
        assert!(
            matches!(outcome, Err(crate::background::Stopped::TimedOut)),
            "{:?}",
            outcome.map(|r| r.code)
        );
        assert!(took < Duration::from_secs(8), "took {took:?}");
    }

    #[test]
    #[cfg(unix)]
    fn the_core_outlives_the_thread_that_started_it() {
        let dir = temp("thread");
        let program = script(&dir, &format!("{}\nexec sleep 30", listening(&dir)));
        let d = dir.clone();
        let mut core = std::thread::spawn(move || {
            ManagedCore::start(File::open(&program).unwrap(), &program, &d, None).unwrap()
        })
        .join()
        .unwrap();
        std::thread::sleep(Duration::from_millis(500));
        assert_eq!(
            core.exited(),
            None,
            "the core stopped when its thread ended"
        );
        core.stop();
        assert!(core.exited().is_some());
        fs::remove_dir_all(dir).unwrap();
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_core_exit_is_seen_before_it_is_reaped() {
        let dir = temp("pidfd");
        let program = script(&dir, &format!("{}\nexec sleep 30", listening(&dir)));
        let core = ManagedCore::start(File::open(&program).unwrap(), &program, &dir, None).unwrap();
        let gone = core.gone();
        let (killed, seen, reaped) = {
            let _held = core.child.lock().unwrap();
            let killed = unsafe { libc::kill(core.pid() as libc::pid_t, libc::SIGKILL) } == 0;
            let deadline = Instant::now() + Duration::from_secs(2);
            while !gone.load(Ordering::SeqCst) && Instant::now() < deadline {
                std::thread::sleep(Duration::from_millis(10));
            }
            let reaped = core.status.lock().unwrap().is_some();
            (killed, gone.load(Ordering::SeqCst), reaped)
        };
        assert!(killed, "the core could not be killed");
        assert!(seen, "the core's exit was not seen while it was unreaped");
        assert!(!reaped, "the core was reaped while its lock was held");
        assert!(
            core.wait(Duration::from_secs(2)),
            "the core was never reaped"
        );
        fs::remove_dir_all(dir).unwrap();
    }

    pub(crate) fn real_core() -> PathBuf {
        static BUILT: std::sync::OnceLock<PathBuf> = std::sync::OnceLock::new();
        BUILT
            .get_or_init(|| {
                let dir = temp("real-core");
                #[cfg(unix)]
                {
                    static BUILT_IN: std::sync::OnceLock<PathBuf> = std::sync::OnceLock::new();
                    extern "C" fn remove_built() {
                        if let Some(dir) = BUILT_IN.get() {
                            let _ = fs::remove_dir_all(dir);
                        }
                    }
                    BUILT_IN.set(dir.clone()).unwrap();
                    unsafe { libc::atexit(remove_built) };
                }
                let program = dir.join(if cfg!(windows) { "pluxy.exe" } else { "pluxy" });
                let mut go = std::process::Command::new("go");
                go.args(["build", "-o"])
                    .arg(&program)
                    .arg("./cmd/pluxy")
                    .current_dir(Path::new(env!("CARGO_MANIFEST_DIR")).join("../.."));
                #[cfg(windows)]
                let built = crate::owned::windows::std_spawn(&mut go);
                #[cfg(not(windows))]
                let built = go.spawn();
                let status = built
                    .and_then(|mut c| c.wait())
                    .expect("go, to build the core");
                assert!(status.success(), "go build ./cmd/pluxy: {status}");
                program
            })
            .clone()
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_listener_on_the_same_port_of_another_address_is_not_the_cores() {
        let core = socket_of("http://127.0.0.1:7589").unwrap();
        let at = |ip: u128, v6: bool| {
            let bytes = ip.to_be_bytes();
            let words = if v6 { &bytes[..] } else { &bytes[12..] };
            let hex: String = words
                .chunks(4)
                .map(|w| format!("{:08X}", u32::from_ne_bytes(w.try_into().unwrap())))
                .collect();
            answers_at(proc_net_socket(&format!("{hex}:1DA5")).unwrap(), core)
        };
        assert!(at(0x7f00_0001, false), "127.0.0.1");
        assert!(at(0, false), "0.0.0.0");
        assert!(at(0, true), "::");
        assert!(at(0xffff_7f00_0001, true), "::ffff:127.0.0.1");
        assert!(!at(0xc0a8_0114, false), "192.168.1.20");
        assert!(!at(1, true), "::1");
        assert!(!answers_at(proc_net_socket("0100007F:1DA6").unwrap(), core));
    }

    #[test]
    fn the_real_core_starts_owns_its_port_and_stops() {
        let program = real_core();
        let dir = temp("real");
        first_config_on_a_free_port(&dir);
        let mut core =
            ManagedCore::start(File::open(&program).unwrap(), &program, &dir, None).unwrap();
        let base = core.base().to_string();
        owns_listener(&core, &base).unwrap();
        let port = url::Url::parse(&base).unwrap().port().unwrap();
        #[cfg(not(target_os = "macos"))]
        {
            let other = TcpListener::bind(("127.0.0.2", port)).unwrap();
            owns_listener(&core, &base).unwrap();
            assert!(owns_listener(&core, &format!("http://127.0.0.2:{port}")).is_err());
            drop(other);
        }
        #[cfg(target_os = "macos")]
        {
            let elsewhere = format!("http://127.0.0.1:{}", if port == 1 { 2 } else { port - 1 });
            assert!(owns_listener(&core, &elsewhere).is_err());
            assert!(owns_listener(&core, &format!("http://[::1]:{port}")).is_err());
        }
        #[cfg(windows)]
        {
            use crate::client::Client;
            let key = ManagementKey::of_core(&dir.join("config.json"))
                .unwrap()
                .current();
            let r = Client::for_core(&base, &core)
                .unwrap()
                .call(&key, "GET", "/status", None);
            assert_eq!(r.status, 200, "{r:?}");
            let this = crate::owned::Pin::this_process_as(std::process::id());
            let r = Client::with_pin(&base, this).call(&key, "GET", "/status", None);
            assert_eq!(r.status, 0, "{r:?}");
        }
        core.stop();
        let why = core.exited().expect("the core stopped");
        assert!(cfg!(windows) || why.contains("exit status: 0"), "{why}");
        assert!(
            owns_listener(&core, &base).is_err(),
            "a stopped core still owns {base}"
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[cfg(windows)]
    #[test]
    fn a_core_client_sends_nothing_to_a_listener_beside_the_core_once_it_ends() {
        use std::io::Read;
        if std::env::var_os("CI").is_none() {
            eprintln!(
                "skipped: a listener on every address raises a Windows Firewall prompt outside CI"
            );
            return;
        }
        let program = real_core();
        let dir = temp("beside");
        first_config_on_a_free_port(&dir);
        let mut core =
            ManagedCore::start(File::open(&program).unwrap(), &program, &dir, None).unwrap();
        let base = core.base().to_string();
        let port = url::Url::parse(&base).unwrap().port().unwrap();
        let key = ManagementKey::of_core(&dir.join("config.json"))
            .unwrap()
            .current();
        let client = crate::client::Client::for_core(&base, &core).unwrap();
        let r = client.call(&key, "GET", "/status", None);
        assert_eq!(r.status, 200, "{r:?}");
        let other = TcpListener::bind(("0.0.0.0", port))
            .expect("another listener on the wildcard address beside the core's");
        let r = client.call(&key, "GET", "/status", None);
        assert_eq!(
            r.status, 200,
            "with the wildcard listening beside the core: {r:?}"
        );
        let fresh = crate::client::Client::for_core(&base, &core).unwrap();
        let r = fresh.call(&key, "GET", "/status", None);
        assert_eq!(
            r.status, 200,
            "a new connection with the wildcard listening beside the core: {r:?}"
        );
        drop(fresh);
        core.stop();
        assert!(core.exited().is_some(), "the core stopped");
        drop(core);
        other.set_nonblocking(true).unwrap();
        let server = std::thread::spawn(move || {
            let deadline = Instant::now() + Duration::from_secs(15);
            let mut s = loop {
                match other.accept() {
                    Ok((s, _)) => break s,
                    Err(e)
                        if e.kind() == io::ErrorKind::WouldBlock && Instant::now() < deadline =>
                    {
                        std::thread::sleep(Duration::from_millis(20));
                    }
                    Err(e) => return Err(format!("no connection reached the wildcard: {e}")),
                }
            };
            s.set_nonblocking(false).unwrap();
            s.set_read_timeout(Some(Duration::from_secs(5))).unwrap();
            let mut got = Vec::new();
            let _ = s.read_to_end(&mut got);
            Ok(got.len())
        });
        let r = client.call(&key, "GET", "/status", None);
        let got = server.join().unwrap();
        assert_eq!(
            got,
            Ok(0),
            "what the other program read, the call answered {r:?}"
        );
        assert_eq!(r.status, 0, "{r:?}");
        let why = r.error.unwrap().message;
        assert!(
            why.starts_with("nothing sent to the app's core: ")
                && why.contains(&format!("was accepted by process {}", std::process::id())),
            "{why}"
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    #[cfg(unix)]
    fn a_core_that_exits_at_start_says_why() {
        let dir = temp("exit");
        let script = dir.join("core.sh");
        fs::write(
            &script,
            "#!/bin/sh\necho 'pluxy: config: listen is required' >&2\nexit 3\n",
        )
        .unwrap();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(&script, fs::Permissions::from_mode(0o755)).unwrap();
        }
        let err = ManagedCore::start(File::open(&script).unwrap(), &script, &dir, None)
            .err()
            .unwrap();
        assert!(err.contains("listen is required"), "{err}");
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    #[cfg(target_os = "macos")]
    fn on_macos_a_core_below_a_folder_the_admin_group_may_write_is_refused() {
        use std::os::unix::fs::PermissionsExt;
        let dir = temp("admin");
        let bin = dir.join("bin");
        fs::create_dir(&bin).unwrap();
        let out = std::process::Command::new("/usr/bin/chgrp")
            .arg("admin")
            .arg(&bin)
            .output()
            .unwrap();
        assert!(
            out.status.success(),
            "chgrp admin (the test's user must be in admin): {}",
            String::from_utf8_lossy(&out.stderr)
        );
        fs::set_permissions(&bin, fs::Permissions::from_mode(0o775)).unwrap();
        let script = bin.join("core.sh");
        fs::write(
            &script,
            "#!/bin/sh\necho 'pluxy: config: listen is required' >&2\nexit 3\n",
        )
        .unwrap();
        fs::set_permissions(&script, fs::Permissions::from_mode(0o755)).unwrap();
        let err = ManagedCore::start(File::open(&script).unwrap(), &script, &dir, None)
            .err()
            .unwrap();
        fs::remove_dir_all(dir).unwrap();
        assert!(err.contains("may be changed by other users"), "{err}");
    }

    #[cfg(unix)]
    fn busy() -> io::Error {
        io::Error::from_raw_os_error(libc::ETXTBSY)
    }

    #[test]
    #[cfg(unix)]
    fn a_start_that_finds_the_file_busy_is_tried_again() {
        let mut calls = 0;
        let r = start_when_free(Duration::ZERO, || {
            calls += 1;
            if calls < 3 {
                Err(busy())
            } else {
                Ok(calls)
            }
        });
        assert_eq!(r.unwrap(), 3);
        assert_eq!(calls, 3);
    }

    #[test]
    #[cfg(unix)]
    fn a_start_that_fails_any_other_way_is_not_tried_again() {
        let mut calls = 0;
        let r: io::Result<()> = start_when_free(Duration::ZERO, || {
            calls += 1;
            Err(io::Error::from_raw_os_error(libc::ENOENT))
        });
        assert_eq!(r.unwrap_err().raw_os_error(), Some(libc::ENOENT));
        assert_eq!(calls, 1);
    }

    #[test]
    #[cfg(unix)]
    fn a_file_that_stays_busy_fails_with_its_last_error_after_the_tries() {
        let mut calls = 0;
        let r: io::Result<()> = start_when_free(Duration::ZERO, || {
            calls += 1;
            Err(busy())
        });
        assert_eq!(r.unwrap_err().raw_os_error(), Some(libc::ETXTBSY));
        assert_eq!(calls, BUSY_TRIES);
    }

    #[test]
    #[cfg(target_os = "linux")]
    fn a_core_still_open_for_writing_starts_once_it_is_closed() {
        let dir = temp("busy");
        let program = script(&dir, &format!("{}\nexec sleep 30", listening(&dir)));
        let writer = fs::OpenOptions::new().append(true).open(&program).unwrap();
        let closer = std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(200));
            drop(writer);
        });
        let mut core =
            ManagedCore::start(File::open(&program).unwrap(), &program, &dir, None).unwrap();
        closer.join().unwrap();
        core.stop();
        assert!(core.exited().is_some());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_core_that_prints_a_huge_line_cannot_make_the_app_hold_it() {
        let mut stderr = vec![b'x'; 8 << 20];
        stderr.extend_from_slice(b"\npluxy: listening on http://127.0.0.1:1\n");
        let tail = Mutex::new(VecDeque::new());
        let (tx, rx) = mpsc::channel();
        pump_stderr(io::Cursor::new(stderr), &tail, tx);
        assert_eq!(rx.recv().unwrap(), "http://127.0.0.1:1");
        let tail = tail.lock().unwrap();
        assert_eq!(tail.len(), 2);
        assert!(tail.iter().all(|l| l.len() < 1 << 14), "{}", tail[0].len());
        assert_eq!(tail[1], "pluxy: listening on http://127.0.0.1:1");
    }

    #[test]
    fn a_listening_line_ending_in_crlf_is_still_the_address() {
        let tail = Mutex::new(VecDeque::new());
        let (tx, rx) = mpsc::channel();
        pump_stderr(
            io::Cursor::new(&b"starting\r\npluxy: listening on http://127.0.0.1:2\r\n"[..]),
            &tail,
            tx,
        );
        assert_eq!(rx.recv().unwrap(), "http://127.0.0.1:2");
        assert_eq!(
            tail.lock().unwrap().iter().collect::<Vec<_>>(),
            ["starting", "pluxy: listening on http://127.0.0.1:2"]
        );
    }
}
