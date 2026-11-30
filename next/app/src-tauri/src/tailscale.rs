use crate::client::{Client, Reply, Route};
use crate::owned::Leader;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, BTreeSet};
use std::ffi::OsStr;
use std::io::Read;
use std::net::{IpAddr, SocketAddr};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, ExitStatus, Stdio};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{mpsc, Mutex, MutexGuard};
use std::time::{Duration, Instant};

pub const DIRECT_PORT: u16 = 8317;
pub const SHARE_PORTS: [u16; 2] = [443, 8443];
pub const PROBE_LIMIT: Duration = Duration::from_secs(2);
pub const PROBES_AT_ONCE: usize = 16;
pub const PEERS_AT_MOST: usize = 100;
pub const DISCOVERY_LIMIT: Duration = Duration::from_secs(15);
pub const PROBE_REPLY_LIMIT: u64 = 4 << 10;
pub const ADMIN_DNS: &str = "https://login.tailscale.com/admin/dns";
pub const ADMIN_MACHINES: &str = "https://login.tailscale.com/admin/machines";
pub const RECORD_FILE: &str = "tailscale-share.json";
pub const OPERATOR_COMMAND: &str = "sudo tailscale set --operator=$USER";
pub const START_SERVICE_COMMAND: &str = "sudo systemctl enable --now tailscaled";
const DAEMON_SOCKET: &str = "/var/run/tailscale/tailscaled.sock";
const MULLVAD_SUFFIX: &str = ".mullvad.ts.net";
const STATUS_LIMIT: Duration = Duration::from_secs(5);
const SERVE_LIMIT: Duration = Duration::from_secs(15);
const ACTION_LIMIT: Duration = Duration::from_secs(20);
const WATCH_EVERY: Duration = Duration::from_millis(250);
const LEFTOVER_LIMIT: Duration = Duration::from_millis(500);
const MAX_OUTPUT: u64 = 8 << 20;

static CHANGING: Mutex<()> = Mutex::new(());

fn one_change_at_a_time() -> MutexGuard<'static, ()> {
    CHANGING.lock().unwrap_or_else(|e| e.into_inner())
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Os {
    Linux,
    Mac,
    Windows,
}

impl Os {
    pub fn this() -> Os {
        if cfg!(target_os = "macos") {
            Os::Mac
        } else if cfg!(windows) {
            Os::Windows
        } else {
            Os::Linux
        }
    }

    pub fn download(self) -> &'static str {
        match self {
            Os::Linux => "https://tailscale.com/download/linux",
            Os::Mac => "https://tailscale.com/download/mac",
            Os::Windows => "https://tailscale.com/download/windows",
        }
    }
}

#[derive(Clone, Debug, PartialEq)]
pub struct Here {
    pub os: Os,
    pub app: Option<PathBuf>,
}

impl Here {
    pub fn this() -> Here {
        let os = Os::this();
        let app = match os {
            Os::Mac => Some(PathBuf::from("/Applications/Tailscale.app")),
            Os::Windows => std::env::var_os("ProgramFiles")
                .map(|d| Path::new(&d).join("Tailscale").join("tailscale-ipn.exe")),
            Os::Linux => None,
        }
        .filter(|p| p.exists());
        Here { os, app }
    }
}

pub struct Cli {
    program: PathBuf,
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    socket: Option<PathBuf>,
}

struct Ran {
    ok: bool,
    stdout: Vec<u8>,
    stderr: String,
}

fn program_name() -> &'static str {
    if cfg!(windows) {
        "tailscale.exe"
    } else {
        "tailscale"
    }
}

pub fn known_places(os: Os, program_files: Option<&OsStr>) -> Vec<PathBuf> {
    match os {
        Os::Mac => [
            "/usr/local/bin/tailscale",
            "/opt/homebrew/bin/tailscale",
            "/Applications/Tailscale.app/Contents/MacOS/Tailscale",
        ]
        .map(PathBuf::from)
        .to_vec(),
        Os::Windows => program_files
            .map(|d| Path::new(d).join("Tailscale").join("tailscale.exe"))
            .into_iter()
            .chain([PathBuf::from(r"C:\Program Files\Tailscale\tailscale.exe")])
            .collect(),
        Os::Linux => [
            "/usr/bin/tailscale",
            "/usr/local/bin/tailscale",
            "/usr/sbin/tailscale",
        ]
        .map(PathBuf::from)
        .to_vec(),
    }
}

fn runnable(p: &Path) -> bool {
    let Ok(meta) = std::fs::metadata(p) else {
        return false;
    };
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        meta.is_file() && meta.permissions().mode() & 0o111 != 0
    }
    #[cfg(not(unix))]
    {
        meta.is_file()
    }
}

pub fn locate(path: Option<&OsStr>, places: &[PathBuf]) -> Option<PathBuf> {
    places
        .iter()
        .cloned()
        .chain(
            path.into_iter()
                .flat_map(std::env::split_paths)
                .filter(|dir| dir.is_absolute())
                .map(|dir| dir.join(program_name())),
        )
        .find(|p| runnable(p))
}

struct Drained(mpsc::Receiver<Vec<u8>>);

fn drain(from: Option<impl Read + Send + 'static>) -> Drained {
    let (tx, rx) = mpsc::channel();
    std::thread::spawn(move || {
        let mut out = Vec::new();
        if let Some(r) = from {
            let _ = r.take(MAX_OUTPUT).read_to_end(&mut out);
        }
        let _ = tx.send(out);
    });
    Drained(rx)
}

impl Drained {
    fn until(&self, deadline: Instant) -> Option<Vec<u8>> {
        self.0
            .recv_timeout(deadline.saturating_duration_since(Instant::now()))
            .ok()
    }
}

fn text(bytes: &[u8]) -> String {
    String::from_utf8_lossy(bytes).trim().to_string()
}

#[cfg(unix)]
type Proc = Child;
#[cfg(windows)]
type Proc = crate::owned::windows::Child;

trait Waiting {
    fn state(&self) -> Leader;
    fn stop(&mut self);
    fn reap(&mut self) -> std::io::Result<ExitStatus>;
}

impl Waiting for Proc {
    fn state(&self) -> Leader {
        crate::owned::leader(self)
    }

    fn stop(&mut self) {
        crate::owned::kill_group(self);
    }

    fn reap(&mut self) -> std::io::Result<ExitStatus> {
        self.wait()
    }
}

struct Finished {
    status: ExitStatus,
    stdout: Vec<u8>,
    stderr: Vec<u8>,
}

fn finish(
    child: &mut impl Waiting,
    out: &Drained,
    err: &Drained,
    limit: Duration,
    args: &[String],
) -> Result<Finished, String> {
    let deadline = Instant::now() + limit;
    loop {
        match child.state() {
            Leader::Exited => break,
            Leader::Running if Instant::now() < deadline => {
                std::thread::sleep(Duration::from_millis(20))
            }
            Leader::Running => {
                child.stop();
                let _ = child.reap();
                return Err(format!(
                    "Tailscale did not answer within {} seconds ({}).",
                    limit.as_secs(),
                    line(args)
                ));
            }
            Leader::Gone => {
                child.stop();
                let _ = child.reap();
                return Err(format!(
                    "waiting for {}: its process could not be found",
                    line(args)
                ));
            }
        }
    }
    let mut stdout = out.until(deadline);
    let mut stderr = err.until(deadline);
    if stdout.is_none() || stderr.is_none() {
        child.stop();
        let after = Instant::now() + LEFTOVER_LIMIT;
        stdout = stdout.or_else(|| out.until(after));
        stderr = stderr.or_else(|| err.until(after));
    }
    let status = child
        .reap()
        .map_err(|e| format!("waiting for {}: {e}", line(args)))?;
    Ok(Finished {
        status,
        stdout: stdout.unwrap_or_default(),
        stderr: stderr.unwrap_or_default(),
    })
}

#[cfg(unix)]
fn launch(program: &Path, args: &[String], stdout: bool) -> std::io::Result<Proc> {
    use std::os::unix::process::CommandExt;
    let mut cmd = Command::new(program);
    cmd.args(args)
        .env("TAILSCALE_BE_CLI", "1")
        .stdin(Stdio::null())
        .stdout(if stdout {
            Stdio::piped()
        } else {
            Stdio::null()
        })
        .stderr(Stdio::piped())
        .process_group(0);
    crate::managed::start_when_free(crate::managed::BUSY_PAUSE, || cmd.spawn())
}

#[cfg(windows)]
fn launch(program: &Path, args: &[String], stdout: bool) -> std::io::Result<Proc> {
    use crate::owned::windows::{self as w, Io, Kind};
    let held = std::fs::File::open(program)?;
    let pinned = w::pin_file(&held).map_err(std::io::Error::other)?;
    let mut cmd = w::Command::new(pinned, Kind::Tool);
    cmd.args(args)
        .env("TAILSCALE_BE_CLI", "1")
        .stdin(Io::Null)
        .stdout(if stdout { Io::Piped } else { Io::Null })
        .stderr(Io::Piped)
        .windowless(true);
    cmd.spawn()
}

fn spawn(cmd: &mut Command) -> std::io::Result<Child> {
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        cmd.creation_flags(windows_sys::Win32::System::Threading::CREATE_NO_WINDOW);
        crate::owned::windows::std_spawn(cmd)
    }
    #[cfg(not(windows))]
    crate::managed::start_when_free(crate::managed::BUSY_PAUSE, || cmd.spawn())
}

impl Cli {
    pub fn find() -> Option<Cli> {
        let places = known_places(Os::this(), std::env::var_os("ProgramFiles").as_deref());
        locate(std::env::var_os("PATH").as_deref(), &places).map(|program| Cli {
            program,
            socket: cfg!(target_os = "linux").then(|| PathBuf::from(DAEMON_SOCKET)),
        })
    }

    pub fn at(program: PathBuf) -> Cli {
        Cli {
            program,
            socket: None,
        }
    }

    fn identity(&self) -> String {
        let meta = std::fs::metadata(&self.program).ok();
        let modified = meta
            .as_ref()
            .and_then(|m| m.modified().ok())
            .and_then(|t| t.duration_since(std::time::UNIX_EPOCH).ok())
            .map(|d| d.as_nanos());
        format!(
            "{} {:?} {:?}",
            self.program.display(),
            meta.map(|m| m.len()),
            modified
        )
    }

    fn start(&self, args: &[String], stdout: bool) -> Result<Proc, String> {
        launch(&self.program, args, stdout)
            .map_err(|e| format!("starting {}: {e}", self.program.display()))
    }

    fn run(&self, args: &[String], limit: Duration) -> Result<Ran, String> {
        let mut child = self.start(args, true)?;
        let out = drain(child.stdout.take());
        let err = drain(child.stderr.take());
        let done = finish(&mut child, &out, &err, limit, args)?;
        Ok(Ran {
            ok: done.status.success(),
            stdout: done.stdout,
            stderr: text(&done.stderr),
        })
    }

    fn watch(
        &self,
        args: &[String],
        here: &Here,
        limit: Duration,
        done: impl Fn(&Status) -> bool,
    ) -> Result<Status, Problem> {
        let mut child = self
            .start(args, false)
            .map_err(|e| Problem::new("tailscale_refused", e))?;
        let err = drain(child.stderr.take());
        let deadline = Instant::now() + limit;
        loop {
            match child.state() {
                Leader::Exited => {
                    let said = err
                        .until(Instant::now() + LEFTOVER_LIMIT)
                        .unwrap_or_default();
                    child.stop();
                    let ok = child.reap().is_ok_and(|s| s.success());
                    return if ok {
                        Ok(status_on(Some(self), here))
                    } else {
                        Err(refused(&text(&said), ""))
                    };
                }
                Leader::Gone => {
                    child.stop();
                    let _ = child.reap();
                    return Err(Problem::new(
                        "tailscale_refused",
                        format!("waiting for {}: its process could not be found", line(args)),
                    ));
                }
                Leader::Running => {}
            }
            let now = status_on(Some(self), here);
            if done(&now) {
                child.stop();
                let _ = child.reap();
                return Ok(now);
            }
            if Instant::now() >= deadline {
                child.stop();
                let _ = child.reap();
                return Err(Problem::new(
                    "no_answer",
                    "Tailscale did not finish in time. Look at Tailscale, then try again.",
                ));
            }
            std::thread::sleep(WATCH_EVERY);
        }
    }

    #[cfg(target_os = "linux")]
    fn may_change(&self) -> bool {
        use std::os::unix::fs::MetadataExt;
        let me = unsafe { libc::geteuid() };
        if me == 0 {
            return true;
        }
        if let Some(socket) = &self.socket {
            if std::fs::metadata(socket).is_ok_and(|m| m.uid() == me) {
                return true;
            }
        }
        let Ok(r) = self.run(&["debug".into(), "prefs".into()], STATUS_LIMIT) else {
            return true;
        };
        if !r.ok {
            return true;
        }
        let Ok(prefs) = serde_json::from_slice::<Value>(&r.stdout) else {
            return true;
        };
        prefs
            .get("OperatorUser")
            .and_then(Value::as_str)
            .and_then(uid_of)
            .is_some_and(|uid| uid == me)
    }

    #[cfg(not(target_os = "linux"))]
    fn may_change(&self) -> bool {
        true
    }
}

#[cfg(target_os = "linux")]
fn uid_of(name: &str) -> Option<u32> {
    let name = std::ffi::CString::new(name).ok()?;
    let mut entry: libc::passwd = unsafe { std::mem::zeroed() };
    let mut buf = vec![0 as libc::c_char; 16 << 10];
    let mut found: *mut libc::passwd = std::ptr::null_mut();
    let rc = unsafe {
        libc::getpwnam_r(
            name.as_ptr(),
            &mut entry,
            buf.as_mut_ptr(),
            buf.len(),
            &mut found,
        )
    };
    (rc == 0 && !found.is_null()).then_some(entry.pw_uid)
}

fn line(args: &[String]) -> String {
    std::iter::once("tailscale")
        .chain(args.iter().map(String::as_str))
        .collect::<Vec<_>>()
        .join(" ")
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum State {
    NotInstalled,
    NotRunning,
    LoggedOut,
    NeedsApproval,
    Stopped,
    Starting,
    Running,
    OtherUser,
    Unknown,
}

impl State {
    fn code(self) -> &'static str {
        match self {
            State::NotInstalled => "not_installed",
            State::NotRunning => "not_running",
            State::LoggedOut => "logged_out",
            State::NeedsApproval => "needs_approval",
            State::Stopped => "stopped",
            State::Starting => "starting",
            State::Running => "running",
            State::OtherUser => "other_user",
            State::Unknown => "unknown",
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Action {
    SignIn,
    Reconnect,
    OpenTailscale,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum Next {
    Link {
        label: String,
        url: String,
    },
    Action {
        label: String,
        action: Action,
        consent: bool,
    },
    Command {
        label: String,
        command: String,
    },
    Refresh {
        label: String,
    },
}

impl Next {
    fn link(label: &str, url: &str) -> Next {
        Next::Link {
            label: label.into(),
            url: url.into(),
        }
    }

    fn action(label: &str, action: Action) -> Next {
        Next::Action {
            label: label.into(),
            action,
            consent: action != Action::OpenTailscale,
        }
    }

    fn command(command: &str) -> Next {
        Next::Command {
            label: "Copy the command".into(),
            command: command.into(),
        }
    }

    fn refresh() -> Next {
        Next::Refresh {
            label: "Check again".into(),
        }
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Machine {
    pub name: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub dns_name: Option<String>,
    pub ips: Vec<String>,
    pub os: String,
    pub online: bool,
    #[serde(skip)]
    pub mullvad: bool,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Status {
    pub state: State,
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub next: Option<Next>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub login_url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tailnet: Option<String>,
    pub magic_dns: bool,
    pub https: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub this_machine: Option<Machine>,
    pub peers: Vec<Machine>,
    #[serde(skip)]
    pub may_change: bool,
}

#[derive(Deserialize, Default)]
struct RawStatus {
    #[serde(rename = "BackendState", default)]
    backend_state: String,
    #[serde(rename = "AuthURL", default)]
    auth_url: String,
    #[serde(rename = "Self", default)]
    this: Option<RawPeer>,
    #[serde(rename = "CurrentTailnet", default)]
    tailnet: Option<RawTailnet>,
    #[serde(rename = "Peer", default)]
    peers: Option<BTreeMap<String, RawPeer>>,
}

#[derive(Deserialize, Default)]
struct RawTailnet {
    #[serde(rename = "Name", default)]
    name: String,
    #[serde(rename = "MagicDNSEnabled", default)]
    magic_dns: bool,
}

#[derive(Deserialize, Default)]
struct RawPeer {
    #[serde(rename = "HostName", default)]
    host_name: String,
    #[serde(rename = "DNSName", default)]
    dns_name: String,
    #[serde(rename = "OS", default)]
    os: String,
    #[serde(rename = "TailscaleIPs", default)]
    ips: Option<Vec<String>>,
    #[serde(rename = "Online", default)]
    online: bool,
    #[serde(rename = "ExitNodeOption", default)]
    exit_node_option: bool,
    #[serde(rename = "Capabilities", default)]
    capabilities: Option<Vec<String>>,
    #[serde(rename = "CapMap", default)]
    cap_map: Option<BTreeMap<String, Value>>,
}

impl RawPeer {
    fn machine(&self) -> Machine {
        let dns = self.dns_name.trim().trim_end_matches('.');
        let name = if self.host_name.trim().is_empty() {
            dns.split('.').next().unwrap_or_default().to_string()
        } else {
            self.host_name.trim().to_string()
        };
        Machine {
            name,
            dns_name: (!dns.is_empty()).then(|| dns.to_string()),
            ips: self.ips.clone().unwrap_or_default(),
            os: self.os.clone(),
            online: self.online,
            mullvad: self.exit_node_option && dns.ends_with(MULLVAD_SUFFIX),
        }
    }

    fn has(&self, cap: &str) -> bool {
        self.cap_map.as_ref().is_some_and(|m| m.contains_key(cap))
            || self
                .capabilities
                .as_ref()
                .is_some_and(|c| c.iter().any(|x| x == cap))
    }
}

fn not_running(stderr: &str) -> bool {
    let s = stderr.to_ascii_lowercase();
    s.contains("failed to connect to local tailscale")
        || s.contains("doesn't appear to be running")
        || s.contains("is tailscale running")
        || s.contains("is the tailscale service running")
}

fn plain_status(state: State, message: String) -> Status {
    Status {
        state,
        message,
        next: None,
        login_url: None,
        tailnet: None,
        magic_dns: false,
        https: false,
        this_machine: None,
        peers: Vec::new(),
        may_change: true,
    }
}

pub fn status(cli: Option<&Cli>) -> Status {
    status_on(cli, &Here::this())
}

pub fn status_on(cli: Option<&Cli>, here: &Here) -> Status {
    let Some(cli) = cli else {
        return guide(plain_status(State::NotInstalled, String::new()), here);
    };
    let mut s = match cli.run(&["status".into(), "--json".into()], STATUS_LIMIT) {
        Err(e) => plain_status(State::Unknown, e),
        Ok(r) if !r.ok && not_running(&r.stderr) => plain_status(State::NotRunning, String::new()),
        Ok(r) if !r.ok => plain_status(
            State::Unknown,
            format!(
                "Tailscale could not say how it is: {}",
                first_line(&r.stderr)
            ),
        ),
        Ok(r) => parse_status(&r.stdout),
    };
    if matches!(s.state, State::LoggedOut | State::Stopped | State::Running) {
        s.may_change = cli.may_change();
    }
    guide(s, here)
}

fn first_line(s: &str) -> String {
    let l = s
        .lines()
        .find(|l| !l.trim().is_empty())
        .unwrap_or("")
        .trim();
    l.chars().take(300).collect()
}

pub fn parse_status(json: &[u8]) -> Status {
    let raw: RawStatus = match serde_json::from_slice(json) {
        Ok(r) => r,
        Err(e) => {
            return plain_status(
                State::Unknown,
                format!("Tailscale's status is not in a form pluxy understands: {e}"),
            )
        }
    };
    let state = match raw.backend_state.as_str() {
        "Running" => State::Running,
        "NeedsLogin" => State::LoggedOut,
        "NeedsMachineAuth" => State::NeedsApproval,
        "Stopped" => State::Stopped,
        "Starting" => State::Starting,
        "NoState" => State::NotRunning,
        "InUseOtherUser" => State::OtherUser,
        _ => State::Unknown,
    };
    let tailnet = raw
        .tailnet
        .as_ref()
        .map(|t| t.name.trim().to_string())
        .filter(|n| !n.is_empty());
    let mut peers: Vec<Machine> = raw
        .peers
        .iter()
        .flat_map(|m| m.values())
        .map(RawPeer::machine)
        .collect();
    peers.sort_by(|a, b| {
        b.online
            .cmp(&a.online)
            .then_with(|| a.name.to_lowercase().cmp(&b.name.to_lowercase()))
    });
    Status {
        state,
        message: format!(
            "Tailscale says it is {:?}, which pluxy does not know.",
            raw.backend_state
        ),
        next: None,
        login_url: (state == State::LoggedOut && !raw.auth_url.is_empty())
            .then(|| raw.auth_url.clone()),
        tailnet,
        magic_dns: raw.tailnet.as_ref().is_some_and(|t| t.magic_dns),
        https: raw.this.as_ref().is_some_and(|s| s.has("https")),
        this_machine: raw.this.as_ref().map(RawPeer::machine),
        peers,
        may_change: true,
    }
}

pub fn guide(mut s: Status, here: &Here) -> Status {
    let open = here
        .app
        .as_ref()
        .map(|_| Next::action("Open Tailscale", Action::OpenTailscale));
    let (message, next): (String, Option<Next>) = match s.state {
        State::NotInstalled => (
            "Tailscale is not installed on this computer.".into(),
            Some(Next::link("Get Tailscale", here.os.download())),
        ),
        State::NotRunning if here.os == Os::Linux => (
            "Tailscale is installed, but its service is not running. Run this command in a terminal to start it.".into(),
            Some(Next::command(START_SERVICE_COMMAND)),
        ),
        State::NotRunning => match open {
            Some(n) => (
                "Tailscale is installed but not running. Open Tailscale to start it.".into(),
                Some(n),
            ),
            None => (
                "Tailscale is not running, and pluxy can't find the Tailscale app. Install Tailscale again.".into(),
                Some(Next::link("Get Tailscale", here.os.download())),
            ),
        },
        State::LoggedOut => match &s.login_url {
            Some(url) => (
                "Tailscale is not signed in. Sign in on Tailscale's page to add this computer to your tailnet.".into(),
                Some(Next::link("Sign in", url)),
            ),
            None if !s.may_change => (
                "Tailscale is not signed in, and only an administrator may change it on this computer. Run this command in a terminal once, then sign in here.".into(),
                Some(Next::command(OPERATOR_COMMAND)),
            ),
            None => (
                "Tailscale is not signed in.".into(),
                Some(Next::action("Sign in", Action::SignIn)),
            ),
        },
        State::NeedsApproval => (
            "This computer is waiting for your tailnet's admin to approve it in Tailscale's admin console.".into(),
            Some(Next::link("Open the admin console", ADMIN_MACHINES)),
        ),
        State::Stopped if !s.may_change => (
            "Tailscale is turned off, and only an administrator may change it on this computer. Run this command in a terminal once, then turn it on here.".into(),
            Some(Next::command(OPERATOR_COMMAND)),
        ),
        State::Stopped => (
            "Tailscale is turned off.".into(),
            Some(Next::action("Turn on Tailscale", Action::Reconnect)),
        ),
        State::Starting => ("Tailscale is starting.".into(), Some(Next::refresh())),
        State::Running => (
            format!(
                "On tailnet {} as {}.",
                s.tailnet.as_deref().unwrap_or("(unnamed)"),
                s.this_machine
                    .as_ref()
                    .map(|m| m.name.as_str())
                    .unwrap_or("this computer")
            ),
            None,
        ),
        State::OtherUser => (
            "Tailscale on this computer is in use by another user of this computer.".into(),
            open.or(Some(Next::refresh())),
        ),
        State::Unknown => (s.message.clone(), Some(Next::refresh())),
    };
    s.message = message;
    s.next = next;
    s
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum Reach {
    Serve,
    Direct,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Way {
    pub url: String,
    pub reach: Reach,
    pub remote_management: bool,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Found {
    pub name: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub dns_name: Option<String>,
    pub os: String,
    pub ways: Vec<Way>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Discovery {
    pub state: State,
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub next: Option<Next>,
    pub machines: Vec<Found>,
    pub checked: usize,
    pub online: usize,
    pub complete: bool,
}

pub struct Probing {
    pub serve_ports: Vec<u16>,
    pub direct_ports: Vec<u16>,
    pub limit: Duration,
    pub at_once: usize,
    pub tailscale_only: bool,
    pub peers_at_most: usize,
    pub overall: Duration,
}

impl Probing {
    pub fn standard() -> Probing {
        Probing {
            serve_ports: SHARE_PORTS.to_vec(),
            direct_ports: vec![DIRECT_PORT],
            limit: PROBE_LIMIT,
            at_once: PROBES_AT_ONCE,
            tailscale_only: true,
            peers_at_most: PEERS_AT_MOST,
            overall: DISCOVERY_LIMIT,
        }
    }
}

#[derive(Clone, Debug, PartialEq)]
pub struct Candidate {
    pub peer: usize,
    pub url: String,
    pub pin: Option<SocketAddr>,
    pub reach: Reach,
}

fn https_address(host: &str, port: u16) -> String {
    if port == 443 {
        format!("https://{host}")
    } else {
        format!("https://{host}:{port}")
    }
}

fn probeable(m: &Machine) -> bool {
    m.online && !m.mullvad && m.ips.iter().any(|s| s.parse::<IpAddr>().is_ok())
}

pub fn candidates(peers: &[Machine], p: &Probing) -> Vec<Candidate> {
    let mut out = Vec::new();
    for (i, m) in peers
        .iter()
        .enumerate()
        .filter(|(_, m)| probeable(m))
        .take(p.peers_at_most)
    {
        let ips: Vec<IpAddr> = m.ips.iter().filter_map(|s| s.parse().ok()).collect();
        let Some(ip) = ips.iter().find(|ip| ip.is_ipv4()).or(ips.first()).copied() else {
            continue;
        };
        if let Some(dns) = &m.dns_name {
            for &port in &p.serve_ports {
                out.push(Candidate {
                    peer: i,
                    url: https_address(dns, port),
                    pin: Some(SocketAddr::new(ip, port)),
                    reach: Reach::Serve,
                });
            }
        }
        for &port in &p.direct_ports {
            out.push(Candidate {
                peer: i,
                url: format!("http://{}", SocketAddr::new(ip, port)),
                pin: None,
                reach: Reach::Direct,
            });
        }
    }
    out
}

pub fn pluxy_answer(r: &Reply) -> Option<bool> {
    let e = r.error.as_ref()?;
    match (r.status, e.code.as_str()) {
        (401, "unauthorized") if e.message.starts_with("missing management key") => Some(true),
        (403, "remote_disabled") if e.message.starts_with("remote management is off") => {
            Some(false)
        }
        _ => None,
    }
}

pub fn probe(c: &Candidate, p: &Probing) -> Option<bool> {
    let client = Client::routed(
        &c.url,
        None,
        Route {
            pin: c.pin,
            tailscale_only: p.tailscale_only,
        },
    )
    .reply_limit(PROBE_REPLY_LIMIT);
    pluxy_answer(&client.call_within("", "GET", "/status", None, p.limit))
}

pub fn pool<T: Sync, R: Send>(items: &[T], at_once: usize, f: impl Fn(&T) -> R + Sync) -> Vec<R> {
    let next = AtomicUsize::new(0);
    let results: Mutex<Vec<Option<R>>> = Mutex::new((0..items.len()).map(|_| None).collect());
    std::thread::scope(|s| {
        for _ in 0..at_once.max(1).min(items.len()) {
            s.spawn(|| loop {
                let i = next.fetch_add(1, Ordering::SeqCst);
                let Some(item) = items.get(i) else { break };
                let r = f(item);
                results.lock().unwrap()[i] = Some(r);
            });
        }
    });
    results
        .into_inner()
        .unwrap()
        .into_iter()
        .map(|r| r.expect("every item was probed"))
        .collect()
}

pub fn discover(st: &Status, p: &Probing) -> Discovery {
    discover_with(st, p, |c| probe(c, p))
}

pub fn discover_with(
    st: &Status,
    p: &Probing,
    check: impl Fn(&Candidate) -> Option<bool> + Sync,
) -> Discovery {
    let online = st.peers.iter().filter(|m| probeable(m)).count();
    if st.state != State::Running {
        return Discovery {
            state: st.state,
            message: st.message.clone(),
            next: st.next.clone(),
            machines: Vec::new(),
            checked: 0,
            online: 0,
            complete: true,
        };
    }
    let list = candidates(&st.peers, p);
    let began = Instant::now();
    let answers = pool(&list, p.at_once, |c| {
        (began.elapsed() < p.overall).then(|| check(c))
    });
    let mut found: BTreeMap<usize, Vec<Way>> = BTreeMap::new();
    let mut skipped: BTreeSet<usize> = BTreeSet::new();
    for (c, a) in list.iter().zip(answers) {
        match a {
            Some(Some(remote_management)) => found.entry(c.peer).or_default().push(Way {
                url: c.url.clone(),
                reach: c.reach,
                remote_management,
            }),
            Some(None) => {}
            None => {
                skipped.insert(c.peer);
            }
        }
    }
    let checked = list
        .iter()
        .map(|c| c.peer)
        .filter(|i| !skipped.contains(i))
        .collect::<BTreeSet<_>>()
        .len();
    let complete = checked == online;
    let machines: Vec<Found> = found
        .into_iter()
        .map(|(i, mut ways)| {
            ways.sort_by_key(|w| (!w.remote_management, w.reach == Reach::Direct));
            let m = &st.peers[i];
            Found {
                name: m.name.clone(),
                dns_name: m.dns_name.clone(),
                os: m.os.clone(),
                ways,
            }
        })
        .collect();
    let mut message = match machines.len() {
        0 => format!("None of the {checked} machines online on your tailnet runs pluxy that this computer can reach."),
        1 => "1 machine on your tailnet runs pluxy.".into(),
        n => format!("{n} machines on your tailnet run pluxy."),
    };
    if !complete {
        message.push_str(&format!(
            " pluxy looked at {checked} of the {online} machines online and stopped there. To reach another one, type its address."
        ));
    }
    Discovery {
        state: st.state,
        message,
        next: None,
        machines,
        checked,
        online,
        complete,
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Problem {
    pub code: &'static str,
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub next: Option<Next>,
}

impl Problem {
    fn new(code: &'static str, message: impl Into<String>) -> Problem {
        Problem {
            code,
            message: message.into(),
            next: None,
        }
    }

    pub fn refused(message: String) -> Problem {
        Problem::new("refused", message)
    }

    fn then(mut self, next: Next) -> Problem {
        self.next = Some(next);
        self
    }

    fn of(status: &Status) -> Problem {
        Problem {
            code: status.state.code(),
            message: status.message.clone(),
            next: status.next.clone(),
        }
    }

    fn not_operator() -> Problem {
        Problem::new(
            "not_operator",
            "Tailscale on this computer lets only an administrator change it. Run this command in a terminal once, then try again.",
        )
        .then(Next::command(OPERATOR_COMMAND))
    }

    fn changed() -> Problem {
        Problem::new(
            "changed",
            "Tailscale's settings changed since pluxy showed what it would do. Look at the new plan and try again.",
        )
    }

    fn not_installed() -> Problem {
        Problem::new(
            "not_installed",
            "Tailscale is not installed on this computer.",
        )
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Share {
    pub on: bool,
    pub stale: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub address: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub core: Option<String>,
    pub remote_management: bool,
    pub on_internet: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub problem: Option<Problem>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Plan {
    pub on: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub plan: Option<String>,
    pub steps: Vec<String>,
    pub commands: Vec<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub address: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub problem: Option<Problem>,
    pub share: Share,
    #[serde(skip)]
    args: Vec<Vec<String>>,
    #[serde(skip)]
    port: Option<u16>,
    #[serde(skip)]
    ports: Vec<u16>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct OwnCore {
    pub managed: bool,
    pub base: Option<String>,
    pub running: bool,
    pub remote_management: bool,
    pub record: Option<PathBuf>,
}

fn loopback(a: &SocketAddr) -> Option<String> {
    (a.ip().is_loopback() && a.port() != 0).then(|| format!("http://{a}"))
}

impl OwnCore {
    pub fn read(
        managed: bool,
        config: &Path,
        live: Option<&str>,
        record: Option<PathBuf>,
    ) -> OwnCore {
        let live = live
            .and_then(|b| b.trim_end_matches('/').strip_prefix("http://"))
            .and_then(|a| a.parse::<SocketAddr>().ok())
            .and_then(|a| loopback(&a));
        let configured = crate::managed::listen_addr(config)
            .ok()
            .and_then(|a| loopback(&a));
        let remote_management = std::fs::read(config)
            .ok()
            .and_then(|b| serde_json::from_slice::<Value>(&b).ok())
            .and_then(|v| v.get("management_allow_remote").and_then(Value::as_bool))
            .unwrap_or(false);
        OwnCore {
            managed,
            running: live.is_some(),
            base: live.or(configured),
            remote_management,
            record,
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Record {
    pub host: String,
    pub port: u16,
    pub target: String,
}

pub fn read_record(path: &Path) -> Option<Record> {
    serde_json::from_slice(&std::fs::read(path).ok()?).ok()
}

fn write_record(path: &Path, r: &Record) {
    let written = path
        .parent()
        .map_or(Ok(()), std::fs::create_dir_all)
        .and_then(|_| {
            crate::managed::write_private(path, &serde_json::to_vec(r).expect("record JSON"))
        });
    if let Err(e) = written {
        eprintln!(
            "pluxy-app: cannot save what pluxy shares on Tailscale to {}: {e}",
            path.display()
        );
    }
}

fn forget_record(path: &Path) {
    match std::fs::remove_file(path) {
        Ok(()) => {}
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {}
        Err(e) => eprintln!("pluxy-app: cannot remove {}: {e}", path.display()),
    }
}

#[derive(Deserialize, Default)]
struct RawServe {
    #[serde(rename = "TCP", default)]
    tcp: Option<BTreeMap<String, Value>>,
    #[serde(rename = "Web", default)]
    web: Option<BTreeMap<String, RawWeb>>,
    #[serde(rename = "AllowFunnel", default)]
    funnel: Option<BTreeMap<String, bool>>,
    #[serde(rename = "Foreground", default)]
    foreground: Option<BTreeMap<String, RawServe>>,
}

#[derive(Deserialize, Default)]
struct RawWeb {
    #[serde(rename = "Handlers", default)]
    handlers: Option<BTreeMap<String, RawHandler>>,
}

#[derive(Deserialize, Default)]
struct RawHandler {
    #[serde(rename = "Proxy", default)]
    proxy: String,
    #[serde(rename = "Path", default)]
    path: String,
    #[serde(rename = "Text", default)]
    text: String,
}

fn parse_serve(json: &[u8]) -> Result<RawServe, String> {
    let text = String::from_utf8_lossy(json);
    if text.trim().is_empty() || text.trim() == "null" {
        return Ok(RawServe::default());
    }
    serde_json::from_slice(json).map_err(|e| {
        format!("Tailscale's sharing settings are not in a form pluxy understands: {e}")
    })
}

fn port_of(host_port: &str) -> Option<(&str, u16)> {
    let (host, port) = host_port.rsplit_once(':')?;
    Some((host, port.parse().ok()?))
}

impl RawServe {
    fn uses(&self, port: u16) -> bool {
        self.tcp
            .as_ref()
            .is_some_and(|t| t.contains_key(&port.to_string()))
            || self
                .web
                .iter()
                .flatten()
                .any(|(hp, _)| port_of(hp).is_some_and(|(_, p)| p == port))
            || self.foreground.iter().flatten().any(|(_, f)| f.uses(port))
    }

    fn roots<'a>(&'a self, host: &'a str) -> impl Iterator<Item = (u16, &'a str)> + 'a {
        self.web.iter().flatten().filter_map(move |(hp, w)| {
            let (h, p) = port_of(hp)?;
            let root = w.handlers.as_ref()?.get("/")?;
            h.eq_ignore_ascii_case(host)
                .then_some((p, root.proxy.trim_end_matches('/')))
        })
    }

    fn root<'a>(&'a self, host: &'a str, port: u16) -> Option<&'a str> {
        self.roots(host).find(|(p, _)| *p == port).map(|(_, t)| t)
    }

    fn ours(&self, host: &str, core: &str) -> Vec<u16> {
        let mut ports: Vec<u16> = self
            .roots(host)
            .filter(|(_, t)| *t == core)
            .map(|(p, _)| p)
            .collect();
        ports.sort_unstable();
        ports
    }

    fn handlers(&self) -> BTreeSet<(String, String, String)> {
        self.web
            .iter()
            .flatten()
            .flat_map(|(hp, w)| {
                w.handlers.iter().flatten().map(move |(mount, h)| {
                    (
                        hp.to_ascii_lowercase(),
                        mount.clone(),
                        format!("{}|{}|{}", h.proxy.trim_end_matches('/'), h.path, h.text),
                    )
                })
            })
            .collect()
    }

    fn anything(&self) -> bool {
        self.tcp.as_ref().is_some_and(|t| !t.is_empty())
            || self.web.as_ref().is_some_and(|w| !w.is_empty())
            || self.foreground.as_ref().is_some_and(|f| !f.is_empty())
    }

    fn public(&self, host: &str, port: u16) -> bool {
        self.funnel.iter().flatten().any(|(hp, on)| {
            *on && port_of(hp).is_some_and(|(h, p)| p == port && h.eq_ignore_ascii_case(host))
        })
    }
}

#[derive(Clone, Debug, PartialEq)]
struct Entry {
    port: u16,
    target: String,
}

struct Look {
    status: Status,
    serve: Result<RawServe, String>,
    own: OwnCore,
    record: Option<Record>,
    program: Option<String>,
}

fn look(cli: Option<&Cli>, own: &OwnCore, here: &Here) -> Look {
    let status = status_on(cli, here);
    let read = match cli {
        Some(cli) if status.state == State::Running => Some(
            match cli.run(
                &["serve".into(), "status".into(), "--json".into()],
                STATUS_LIMIT,
            ) {
                Ok(r) if r.ok => parse_serve(&r.stdout),
                Ok(r) => Err(format!(
                    "Tailscale did not show its sharing settings: {}",
                    first_line(&r.stderr)
                )),
                Err(e) => Err(e),
            },
        ),
        _ => None,
    };
    let mut record = own.record.as_deref().and_then(read_record);
    if let (Some(Ok(serve)), Some(r), Some(path)) = (&read, &record, &own.record) {
        if serve.root(&r.host, r.port) != Some(r.target.as_str()) {
            forget_record(path);
            record = None;
        }
    }
    Look {
        status,
        serve: read.unwrap_or_else(|| Ok(RawServe::default())),
        own: own.clone(),
        record,
        program: cli.map(Cli::identity),
    }
}

impl Look {
    fn host(&self) -> Option<&str> {
        self.status
            .this_machine
            .as_ref()
            .and_then(|m| m.dns_name.as_deref())
    }

    fn entries(&self) -> Vec<Entry> {
        let (Ok(serve), Some(host)) = (&self.serve, self.host()) else {
            return Vec::new();
        };
        let mut out: Vec<Entry> = match &self.own.base {
            Some(core) => serve
                .ours(host, core)
                .into_iter()
                .map(|port| Entry {
                    port,
                    target: core.clone(),
                })
                .collect(),
            None => Vec::new(),
        };
        if let Some(r) = &self.record {
            if r.host.eq_ignore_ascii_case(host)
                && !out.iter().any(|e| e.port == r.port)
                && serve.root(host, r.port) == Some(r.target.as_str())
            {
                out.push(Entry {
                    port: r.port,
                    target: r.target.clone(),
                });
            }
        }
        out.sort_by_key(|e| (self.stale(e), e.port));
        out
    }

    fn stale(&self, e: &Entry) -> bool {
        self.own.base.as_deref() != Some(e.target.as_str())
    }

    fn not_ready(&self) -> Option<Problem> {
        if self.status.state != State::Running {
            return Some(Problem::of(&self.status));
        }
        if let Err(e) = &self.serve {
            return Some(Problem::new("serve_unreadable", e.clone()));
        }
        if !self.status.may_change {
            return Some(Problem::not_operator());
        }
        None
    }

    fn share(&self) -> Share {
        let entries = self.entries();
        let host = self.host().unwrap_or_default();
        let stale = entries.iter().any(|e| self.stale(e));
        Share {
            on: !entries.is_empty(),
            stale,
            address: entries.first().map(|e| https_address(host, e.port)),
            core: self.own.base.clone(),
            remote_management: self.own.remote_management,
            on_internet: match &self.serve {
                Ok(s) => entries.iter().any(|e| s.public(host, e.port)),
                Err(_) => false,
            },
            problem: if entries.is_empty() {
                self.blocked(None)
            } else if stale {
                Some(Problem::new(
                    "stale",
                    "Sharing still points at an address this pluxy no longer uses, so devices on your tailnet can't reach it. Turn sharing on again to fix it.",
                ))
            } else {
                None
            },
        }
    }

    fn blocked(&self, port: Option<u16>) -> Option<Problem> {
        if let Some(p) = self.not_ready() {
            return Some(p);
        }
        if !self.own.managed || self.own.base.is_none() {
            return Some(Problem::new(
                "no_own_core",
                "Sharing works for the pluxy this app runs itself, and this app is connected to a pluxy it does not run.",
            ));
        }
        if !self.own.running {
            return Some(Problem::new(
                "core_stopped",
                "This pluxy is stopped. Start it first: Tailscale passes requests to it, so it has to be running.",
            ));
        }
        if self.host().is_none() || !self.status.magic_dns {
            return Some(
                Problem::new(
                    "no_magic_dns",
                    "Turn on MagicDNS for your tailnet on the DNS page of Tailscale's admin console, then try again.",
                )
                .then(Next::link("Open DNS settings", ADMIN_DNS)),
            );
        }
        if !self.status.https {
            return Some(
                Problem::new(
                    "https_off",
                    "Turn on HTTPS certificates for your tailnet on the DNS page of Tailscale's admin console, then try again.",
                )
                .then(Next::link("Open DNS settings", ADMIN_DNS)),
            );
        }
        if port.or_else(|| self.free_port()).is_none() {
            return Some(Problem::new(
                "ports_taken",
                format!(
                    "Tailscale on this computer already shares something else on ports {}. pluxy leaves those alone.",
                    SHARE_PORTS.map(|p| p.to_string()).join(" and ")
                ),
            ));
        }
        None
    }

    fn free_port(&self) -> Option<u16> {
        let serve = self.serve.as_ref().ok()?;
        SHARE_PORTS.into_iter().find(|p| !serve.uses(*p))
    }

    fn others(&self) -> bool {
        self.serve.as_ref().is_ok_and(RawServe::anything)
    }

    fn plan(&self, on: bool) -> Plan {
        let share = self.share();
        let mut plan = Plan {
            on,
            plan: None,
            steps: Vec::new(),
            commands: Vec::new(),
            address: share.address.clone(),
            problem: None,
            share: share.clone(),
            args: Vec::new(),
            port: None,
            ports: Vec::new(),
        };
        let host = self.host().unwrap_or_default().to_string();
        let tailnet = self
            .status
            .tailnet
            .clone()
            .unwrap_or_else(|| "your tailnet".into());
        if on {
            if share.on && !share.stale {
                return plan;
            }
            let replacing = self.entries().into_iter().find(|e| self.stale(e));
            if let Some(p) = self.blocked(replacing.as_ref().map(|e| e.port)) {
                plan.problem = Some(p);
                return plan;
            }
            let port = replacing.as_ref().map(|e| e.port).or(self.free_port());
            let (Some(port), Some(core)) = (port, self.own.base.clone()) else {
                return plan;
            };
            let address = https_address(&host, port);
            plan.args = vec![vec![
                "serve".into(),
                "--bg".into(),
                format!("--https={port}"),
                core.clone(),
            ]];
            plan.steps.push(match &replacing {
                Some(old) => format!("pluxy will ask Tailscale to point the sharing at {address} back at this pluxy. It now points at {}, an address this pluxy no longer uses.", old.target),
                None => format!("pluxy will ask Tailscale to share this pluxy with the devices on {tailnet}, at {address}."),
            });
            plan.steps.push(if self.own.remote_management {
                format!("Tailscale will pass their requests to this pluxy at {core}. They still need a client key to use it, and the management key to manage it.")
            } else {
                format!("Tailscale will pass their requests to this pluxy at {core}. They still need a client key to use it, and can't manage it from there until remote management is on in Settings.")
            });
            plan.steps.push(if share.on_internet {
                "Tailscale Funnel is on for this address, so it stays reachable from the internet. Turn Funnel off in Tailscale to keep it inside your tailnet.".into()
            } else {
                "Nothing is shared outside your tailnet: Tailscale Funnel stays off.".into()
            });
            plan.steps.push(
                "Sharing stays on when pluxy or this computer restarts, until you turn it off here."
                    .into(),
            );
            plan.address = Some(address);
            plan.port = Some(port);
            plan.ports = vec![port];
        } else {
            if let Some(p) = self.not_ready() {
                plan.problem = Some(p);
                return plan;
            }
            let entries = self.entries();
            if entries.is_empty() {
                return plan;
            }
            plan.ports = entries.iter().map(|e| e.port).collect();
            plan.args = entries
                .iter()
                .map(|e| {
                    vec![
                        "serve".into(),
                        format!("--https={}", e.port),
                        "--set-path=/".into(),
                        "off".into(),
                    ]
                })
                .collect();
            for e in &entries {
                plan.steps.push(format!(
                    "pluxy will ask Tailscale to stop sharing this pluxy at {}. Devices on {tailnet} that use that address lose access.",
                    https_address(&host, e.port)
                ));
            }
        }
        if self.others() {
            plan.steps
                .push("Everything else Tailscale shares from this computer stays as it is.".into());
        }
        plan.commands = plan.args.iter().map(|a| line(a)).collect();
        plan.plan = Some(plan_id(&(
            on,
            &plan.steps,
            &plan.commands,
            &plan.address,
            &plan.problem,
            &plan.share,
            &self.program,
        )));
        plan
    }
}

fn plan_id(shown: &impl Serialize) -> String {
    let mut h = Sha256::new();
    h.update(serde_json::to_vec(shown).expect("plan JSON"));
    h.finalize()[..16]
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect()
}

pub fn share(cli: Option<&Cli>, own: &OwnCore, here: &Here) -> Share {
    let _one = one_change_at_a_time();
    look(cli, own, here).share()
}

pub fn preview(cli: Option<&Cli>, own: &OwnCore, here: &Here, on: bool) -> Plan {
    let _one = one_change_at_a_time();
    look(cli, own, here).plan(on)
}

fn refused(stderr: &str, stdout: &str) -> Problem {
    let said = if stderr.is_empty() { stdout } else { stderr };
    if said.to_ascii_lowercase().contains("access denied") && cfg!(target_os = "linux") {
        return Problem::not_operator();
    }
    Problem::new(
        "tailscale_refused",
        format!("Tailscale did not make the change: {}", first_line(said)),
    )
}

pub fn apply(
    cli: Option<&Cli>,
    own: &OwnCore,
    here: &Here,
    on: bool,
    consented: &str,
) -> Result<Share, Problem> {
    let _one = one_change_at_a_time();
    let before = look(cli, own, here);
    let plan = before.plan(on);
    if let Some(p) = plan.problem {
        return Err(p);
    }
    let Some(id) = plan.plan else {
        return Ok(plan.share);
    };
    if id != consented {
        return Err(Problem::changed());
    }
    let cli = cli.ok_or_else(Problem::not_installed)?;
    for args in &plan.args {
        let r = cli
            .run(args, SERVE_LIMIT)
            .map_err(|e| Problem::new("tailscale_refused", e))?;
        if !r.ok {
            return Err(refused(&r.stderr, &String::from_utf8_lossy(&r.stdout)));
        }
    }
    if let Some(path) = &own.record {
        match (on, before.host(), &own.base, plan.port) {
            (true, Some(host), Some(core), Some(port)) => write_record(
                path,
                &Record {
                    host: host.to_string(),
                    port,
                    target: core.clone(),
                },
            ),
            (false, ..) => forget_record(path),
            _ => {}
        }
    }
    let seen = look(Some(cli), own, here);
    let after = seen.share();
    if after.on != on || after.stale {
        return Err(Problem::new(
            "not_changed",
            if on {
                "Tailscale took the request but is not sharing this pluxy. Open Tailscale and check its sharing settings."
            } else {
                "Tailscale took the request but still shares this pluxy. Open Tailscale and check its sharing settings."
            },
        ));
    }
    if let (Ok(was), Ok(now), Some(host)) = (&before.serve, &seen.serve, before.host()) {
        let host = host.to_ascii_lowercase();
        let ours = |hp: &str, mount: &str| {
            mount == "/" && plan.ports.iter().any(|p| hp == format!("{host}:{p}"))
        };
        let mut expected: BTreeSet<(String, String, String)> = was
            .handlers()
            .into_iter()
            .filter(|(hp, mount, _)| !ours(hp, mount))
            .collect();
        if let (true, Some(core), Some(port)) = (on, &own.base, plan.port) {
            expected.insert((format!("{host}:{port}"), "/".into(), format!("{core}||")));
        }
        if now.handlers() != expected {
            return Err(Problem::new(
                "changed_elsewhere",
                "pluxy made its change, but something else in what Tailscale shares from this computer changed at the same time. Check Tailscale's sharing settings.",
            ));
        }
    }
    Ok(after)
}

#[derive(Clone, Debug, PartialEq)]
enum Run {
    Tailscale(Vec<String>),
    Program(Vec<String>),
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct ActionPlan {
    pub action: Action,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub plan: Option<String>,
    pub steps: Vec<String>,
    pub commands: Vec<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub problem: Option<Problem>,
    pub status: Status,
    #[serde(skip)]
    run: Option<Run>,
}

fn open_app(os: Os, app: &Path) -> Vec<String> {
    let app = app.display().to_string();
    match os {
        Os::Mac => vec!["open".into(), "-a".into(), app],
        Os::Windows | Os::Linux => vec![app],
    }
}

fn plan_action(status: Status, here: &Here, action: Action, program: Option<String>) -> ActionPlan {
    let mut p = ActionPlan {
        action,
        plan: None,
        steps: Vec::new(),
        commands: Vec::new(),
        problem: None,
        status,
        run: None,
    };
    let (run, steps): (Run, Vec<String>) = match action {
        Action::OpenTailscale => {
            let Some(app) = &here.app else {
                p.problem = Some(
                    Problem::new(
                        "no_app",
                        "pluxy can't find the Tailscale app on this computer.",
                    )
                    .then(Next::link("Get Tailscale", here.os.download())),
                );
                return p;
            };
            (
                Run::Program(open_app(here.os, app)),
                vec!["pluxy will open the Tailscale app.".into()],
            )
        }
        Action::SignIn | Action::Reconnect => {
            let wanted = if action == Action::SignIn {
                State::LoggedOut
            } else {
                State::Stopped
            };
            if p.status.state == State::Running {
                return p;
            }
            if p.status.state != wanted {
                p.problem = Some(Problem::of(&p.status));
                return p;
            }
            if !p.status.may_change {
                p.problem = Some(Problem::not_operator());
                return p;
            }
            let steps = if action == Action::SignIn {
                vec![
                    "pluxy will ask Tailscale to start signing this computer in.".into(),
                    "Tailscale then gives a sign-in page to open in your browser. Sign in there to add this computer to your tailnet.".into(),
                ]
            } else {
                vec!["pluxy will ask Tailscale to connect this computer to your tailnet again, with the settings it had before.".into()]
            };
            (Run::Tailscale(vec!["up".into()]), steps)
        }
    };
    p.commands = vec![match &run {
        Run::Tailscale(args) => line(args),
        Run::Program(argv) => argv.join(" "),
    }];
    p.steps = steps;
    p.run = Some(run);
    p.plan = Some(plan_id(&(action, &p.steps, &p.commands, &program)));
    p
}

pub fn action_preview(cli: Option<&Cli>, here: &Here, action: Action) -> ActionPlan {
    plan_action(status_on(cli, here), here, action, cli.map(Cli::identity))
}

fn start_program(argv: &[String]) -> Result<(), Problem> {
    let (program, args) = argv
        .split_first()
        .ok_or_else(|| Problem::new("refused", "nothing to open"))?;
    let mut cmd = Command::new(program);
    cmd.args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    let mut child = spawn(&mut cmd)
        .map_err(|e| Problem::new("tailscale_refused", format!("opening Tailscale: {e}")))?;
    std::thread::spawn(move || {
        let _ = child.wait();
    });
    Ok(())
}

pub fn action_run(
    cli: Option<&Cli>,
    here: &Here,
    action: Action,
    consented: &str,
) -> Result<Status, Problem> {
    let _one = one_change_at_a_time();
    let p = action_preview(cli, here, action);
    if let Some(problem) = p.problem {
        return Err(problem);
    }
    let (Some(id), Some(run)) = (p.plan, p.run) else {
        return Ok(p.status);
    };
    if id != consented {
        return Err(Problem::changed());
    }
    match run {
        Run::Program(argv) => {
            start_program(&argv)?;
            Ok(status_on(cli, here))
        }
        Run::Tailscale(args) => {
            let cli = cli.ok_or_else(Problem::not_installed)?;
            match action {
                Action::SignIn => cli.watch(&args, here, ACTION_LIMIT, |s| {
                    s.login_url.is_some() || !matches!(s.state, State::LoggedOut | State::Starting)
                }),
                Action::Reconnect | Action::OpenTailscale => {
                    cli.watch(&args, here, ACTION_LIMIT, |s| {
                        !matches!(s.state, State::Stopped | State::Starting)
                    })
                }
            }
        }
    }
}

#[cfg(test)]
#[path = "tailscale_tests.rs"]
mod tests;
