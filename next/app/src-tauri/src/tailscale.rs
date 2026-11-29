use crate::client::{Client, Reply, Route};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::collections::BTreeMap;
use std::ffi::OsStr;
use std::io::Read;
use std::net::{IpAddr, SocketAddr};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::Mutex;
use std::time::{Duration, Instant};

pub const DIRECT_PORT: u16 = 8317;
pub const SHARE_PORTS: [u16; 2] = [443, 8443];
pub const PROBE_LIMIT: Duration = Duration::from_secs(2);
pub const PROBES_AT_ONCE: usize = 16;
pub const ADMIN_DNS: &str = "https://login.tailscale.com/admin/dns";
const STATUS_LIMIT: Duration = Duration::from_secs(5);
const SERVE_LIMIT: Duration = Duration::from_secs(15);
const MAX_OUTPUT: u64 = 8 << 20;

static SHARING: Mutex<()> = Mutex::new(());

pub struct Cli {
    program: PathBuf,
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

fn known_places() -> Vec<PathBuf> {
    let fixed: &[&str] = if cfg!(target_os = "macos") {
        &[
            "/Applications/Tailscale.app/Contents/MacOS/Tailscale",
            "/opt/homebrew/bin/tailscale",
            "/usr/local/bin/tailscale",
        ]
    } else if cfg!(windows) {
        &[r"C:\Program Files\Tailscale\tailscale.exe"]
    } else {
        &[
            "/usr/bin/tailscale",
            "/usr/local/bin/tailscale",
            "/usr/sbin/tailscale",
        ]
    };
    let mut places: Vec<PathBuf> = Vec::new();
    if cfg!(windows) {
        if let Some(dir) = std::env::var_os("ProgramFiles") {
            places.push(Path::new(&dir).join("Tailscale").join(program_name()));
        }
    }
    places.extend(fixed.iter().map(PathBuf::from));
    places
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
    path.into_iter()
        .flat_map(std::env::split_paths)
        .filter(|dir| dir.is_absolute())
        .map(|dir| dir.join(program_name()))
        .chain(places.iter().cloned())
        .find(|p| runnable(p))
}

fn drain(from: Option<impl Read + Send + 'static>) -> std::thread::JoinHandle<Vec<u8>> {
    std::thread::spawn(move || {
        let mut out = Vec::new();
        if let Some(r) = from {
            let _ = r.take(MAX_OUTPUT).read_to_end(&mut out);
        }
        out
    })
}

impl Cli {
    pub fn find() -> Option<Cli> {
        locate(std::env::var_os("PATH").as_deref(), &known_places()).map(Cli::at)
    }

    pub fn at(program: PathBuf) -> Cli {
        Cli { program }
    }

    fn run(&self, args: &[String], limit: Duration) -> Result<Ran, String> {
        let mut cmd = Command::new(&self.program);
        cmd.args(args)
            .stdin(Stdio::null())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        #[cfg(windows)]
        let spawned = {
            use std::os::windows::process::CommandExt;
            cmd.creation_flags(windows_sys::Win32::System::Threading::CREATE_NO_WINDOW);
            crate::owned::windows::std_spawn(&mut cmd)
        };
        #[cfg(not(windows))]
        let spawned = crate::managed::start_when_free(crate::managed::BUSY_PAUSE, || cmd.spawn());
        let mut child = spawned.map_err(|e| format!("starting {}: {e}", self.program.display()))?;
        let out = drain(child.stdout.take());
        let err = drain(child.stderr.take());
        let deadline = Instant::now() + limit;
        let status = loop {
            match child.try_wait() {
                Ok(Some(s)) => break s,
                Ok(None) if Instant::now() < deadline => {
                    std::thread::sleep(Duration::from_millis(20))
                }
                Ok(None) => {
                    let _ = child.kill();
                    let _ = child.wait();
                    return Err(format!(
                        "Tailscale did not answer within {} seconds ({}).",
                        limit.as_secs(),
                        line(args)
                    ));
                }
                Err(e) => return Err(format!("waiting for {}: {e}", line(args))),
            }
        };
        Ok(Ran {
            ok: status.success(),
            stdout: out.join().unwrap_or_default(),
            stderr: String::from_utf8_lossy(&err.join().unwrap_or_default())
                .trim()
                .to_string(),
        })
    }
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

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Machine {
    pub name: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub dns_name: Option<String>,
    pub ips: Vec<String>,
    pub os: String,
    pub online: bool,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Status {
    pub state: State,
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub login_url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tailnet: Option<String>,
    pub magic_dns: bool,
    pub https: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub this_machine: Option<Machine>,
    pub peers: Vec<Machine>,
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
}

fn plain_status(state: State, message: String) -> Status {
    Status {
        state,
        message,
        login_url: None,
        tailnet: None,
        magic_dns: false,
        https: false,
        this_machine: None,
        peers: Vec::new(),
    }
}

pub fn status(cli: Option<&Cli>) -> Status {
    let Some(cli) = cli else {
        return plain_status(
            State::NotInstalled,
            "Tailscale is not installed on this computer.".into(),
        );
    };
    match cli.run(&["status".into(), "--json".into()], STATUS_LIMIT) {
        Err(e) => plain_status(State::Unknown, e),
        Ok(r) if !r.ok && not_running(&r.stderr) => plain_status(
            State::NotRunning,
            "Tailscale is installed but not running. Open Tailscale to start it.".into(),
        ),
        Ok(r) if !r.ok => plain_status(
            State::Unknown,
            format!(
                "Tailscale could not say how it is: {}",
                first_line(&r.stderr)
            ),
        ),
        Ok(r) => parse_status(&r.stdout),
    }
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
    let this_machine = raw.this.as_ref().map(RawPeer::machine);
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
    let message = match state {
        State::Running => format!(
            "On tailnet {} as {}.",
            tailnet.as_deref().unwrap_or("(unnamed)"),
            this_machine
                .as_ref()
                .map(|m| m.name.as_str())
                .unwrap_or("this computer")
        ),
        State::LoggedOut => "Tailscale is not signed in. Open Tailscale and sign in.".into(),
        State::NeedsApproval => {
            "This computer is waiting for your tailnet's admin to approve it.".into()
        }
        State::Stopped => "Tailscale is turned off. Open Tailscale and connect.".into(),
        State::Starting => "Tailscale is starting.".into(),
        State::NotRunning => {
            "Tailscale is installed but not running. Open Tailscale to start it.".into()
        }
        State::OtherUser => {
            "Tailscale on this computer is signed in for another user of this computer.".into()
        }
        State::NotInstalled | State::Unknown => format!(
            "Tailscale says it is {:?}, which pluxy does not know.",
            raw.backend_state
        ),
    };
    Status {
        state,
        message,
        login_url: (state == State::LoggedOut && !raw.auth_url.is_empty())
            .then(|| raw.auth_url.clone()),
        tailnet,
        magic_dns: raw.tailnet.as_ref().is_some_and(|t| t.magic_dns),
        https: raw.this.as_ref().is_some_and(|s| s.has("https")),
        this_machine,
        peers,
    }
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
    pub machines: Vec<Found>,
    pub checked: usize,
}

pub struct Probing {
    pub serve_ports: Vec<u16>,
    pub direct_ports: Vec<u16>,
    pub limit: Duration,
    pub at_once: usize,
    pub tailscale_only: bool,
}

impl Probing {
    pub fn standard() -> Probing {
        Probing {
            serve_ports: SHARE_PORTS.to_vec(),
            direct_ports: vec![DIRECT_PORT],
            limit: PROBE_LIMIT,
            at_once: PROBES_AT_ONCE,
            tailscale_only: true,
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

pub fn candidates(peers: &[Machine], p: &Probing) -> Vec<Candidate> {
    let mut out = Vec::new();
    for (i, m) in peers.iter().enumerate().filter(|(_, m)| m.online) {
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
    );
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
    if st.state != State::Running {
        return Discovery {
            state: st.state,
            message: st.message.clone(),
            machines: Vec::new(),
            checked: 0,
        };
    }
    let list = candidates(&st.peers, p);
    let answers = pool(&list, p.at_once, &check);
    let mut found: BTreeMap<usize, Vec<Way>> = BTreeMap::new();
    for (c, a) in list.iter().zip(answers) {
        if let Some(remote_management) = a {
            found.entry(c.peer).or_default().push(Way {
                url: c.url.clone(),
                reach: c.reach,
                remote_management,
            });
        }
    }
    let checked = list
        .iter()
        .map(|c| c.peer)
        .collect::<std::collections::BTreeSet<_>>()
        .len();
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
    let message = match machines.len() {
        0 => format!("None of the {checked} machines online on your tailnet runs pluxy that this computer can reach."),
        1 => "1 machine on your tailnet runs pluxy.".into(),
        n => format!("{n} machines on your tailnet run pluxy."),
    };
    Discovery {
        state: st.state,
        message,
        machines,
        checked,
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Problem {
    pub code: &'static str,
    pub message: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
}

impl Problem {
    fn new(code: &'static str, message: impl Into<String>) -> Problem {
        Problem {
            code,
            message: message.into(),
            url: None,
        }
    }

    pub fn refused(message: String) -> Problem {
        Problem::new("refused", message)
    }

    fn at(mut self, url: &str) -> Problem {
        self.url = Some(url.into());
        self
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Share {
    pub on: bool,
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
}

#[derive(Clone, Debug, PartialEq)]
pub struct OwnCore {
    pub managed: bool,
    pub base: Option<String>,
    pub remote_management: bool,
}

impl OwnCore {
    pub fn read(managed: bool, config: &Path) -> OwnCore {
        let base = crate::managed::listen_addr(config)
            .ok()
            .filter(|a| a.ip().is_loopback() && a.port() != 0)
            .map(|a| format!("http://{a}"));
        let remote_management = std::fs::read(config)
            .ok()
            .and_then(|b| serde_json::from_slice::<Value>(&b).ok())
            .and_then(|v| v.get("management_allow_remote").and_then(Value::as_bool))
            .unwrap_or(false);
        OwnCore {
            managed,
            base,
            remote_management,
        }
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

    fn ours(&self, host: &str, core: &str) -> Vec<u16> {
        let mut ports: Vec<u16> = self
            .web
            .iter()
            .flatten()
            .filter_map(|(hp, w)| {
                let (h, p) = port_of(hp)?;
                let root = w.handlers.as_ref()?.get("/")?;
                (h.eq_ignore_ascii_case(host) && root.proxy.trim_end_matches('/') == core)
                    .then_some(p)
            })
            .collect();
        ports.sort_unstable();
        ports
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

struct Look {
    status: Status,
    serve: Result<RawServe, String>,
    own: OwnCore,
}

fn look(cli: Option<&Cli>, own: &OwnCore) -> Look {
    let status = status(cli);
    let serve = match cli {
        Some(cli) if status.state == State::Running => {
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
            }
        }
        _ => Ok(RawServe::default()),
    };
    Look {
        status,
        serve,
        own: own.clone(),
    }
}

impl Look {
    fn host(&self) -> Option<&str> {
        self.status
            .this_machine
            .as_ref()
            .and_then(|m| m.dns_name.as_deref())
    }

    fn ours(&self) -> Vec<u16> {
        match (&self.serve, self.host(), &self.own.base) {
            (Ok(s), Some(h), Some(core)) => s.ours(h, core),
            _ => Vec::new(),
        }
    }

    fn not_ready(&self) -> Option<Problem> {
        if self.status.state != State::Running {
            let p = Problem::new(self.status.state.code(), self.status.message.clone());
            return Some(match &self.status.login_url {
                Some(u) => p.at(u),
                None => p,
            });
        }
        if let Err(e) = &self.serve {
            return Some(Problem::new("serve_unreadable", e.clone()));
        }
        None
    }

    fn share(&self) -> Share {
        let ours = self.ours();
        let host = self.host().unwrap_or_default();
        Share {
            on: !ours.is_empty(),
            address: ours.first().map(|p| https_address(host, *p)),
            core: self.own.base.clone(),
            remote_management: self.own.remote_management,
            on_internet: match &self.serve {
                Ok(s) => ours.iter().any(|p| s.public(host, *p)),
                Err(_) => false,
            },
            problem: if ours.is_empty() {
                self.on_blocked()
            } else {
                None
            },
        }
    }

    fn on_blocked(&self) -> Option<Problem> {
        if let Some(p) = self.not_ready() {
            return Some(p);
        }
        if !self.own.managed || self.own.base.is_none() {
            return Some(Problem::new(
                "no_own_core",
                "Sharing works for the pluxy this app runs itself, and this app is connected to a pluxy it does not run.",
            ));
        }
        if self.host().is_none() || !self.status.magic_dns {
            return Some(
                Problem::new(
                    "no_magic_dns",
                    "Turn on MagicDNS for your tailnet on the DNS page of Tailscale's admin console, then try again.",
                )
                .at(ADMIN_DNS),
            );
        }
        if !self.status.https {
            return Some(
                Problem::new(
                    "https_off",
                    "Turn on HTTPS certificates for your tailnet on the DNS page of Tailscale's admin console, then try again.",
                )
                .at(ADMIN_DNS),
            );
        }
        if self.free_port().is_none() {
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
        };
        let host = self.host().unwrap_or_default().to_string();
        let tailnet = self
            .status
            .tailnet
            .clone()
            .unwrap_or_else(|| "your tailnet".into());
        if on {
            if share.on {
                return plan;
            }
            if let Some(p) = self.on_blocked() {
                plan.problem = Some(p);
                return plan;
            }
            let (Some(port), Some(core)) = (self.free_port(), self.own.base.clone()) else {
                return plan;
            };
            let address = https_address(&host, port);
            plan.args = vec![vec![
                "serve".into(),
                "--bg".into(),
                format!("--https={port}"),
                core.clone(),
            ]];
            plan.steps = vec![
                format!("pluxy will ask Tailscale to share this pluxy with the devices on {tailnet}, at {address}."),
                if self.own.remote_management {
                    format!("Tailscale will pass their requests to this pluxy at {core}. They still need a client key to use it, and the management key to manage it.")
                } else {
                    format!("Tailscale will pass their requests to this pluxy at {core}. They still need a client key to use it, and can't manage it from there until remote management is on in Settings.")
                },
                "Nothing is shared outside your tailnet: Tailscale Funnel stays off.".into(),
                "Sharing stays on when pluxy or this computer restarts, until you turn it off here.".into(),
            ];
            plan.address = Some(address);
        } else {
            if let Some(p) = self.not_ready() {
                plan.problem = Some(p);
                return plan;
            }
            let ours = self.ours();
            if ours.is_empty() {
                return plan;
            }
            plan.args = ours
                .iter()
                .map(|p| {
                    vec![
                        "serve".into(),
                        format!("--https={p}"),
                        "--set-path=/".into(),
                        "off".into(),
                    ]
                })
                .collect();
            for p in &ours {
                plan.steps.push(format!(
                    "pluxy will ask Tailscale to stop sharing this pluxy at {}. Devices on {tailnet} that use that address lose access.",
                    https_address(&host, *p)
                ));
            }
        }
        if self.others() {
            plan.steps
                .push("Everything else Tailscale shares from this computer stays as it is.".into());
        }
        plan.commands = plan.args.iter().map(|a| line(a)).collect();
        plan.plan = Some(plan_id(on, &plan.commands, plan.address.as_deref()));
        plan
    }
}

fn plan_id(on: bool, commands: &[String], address: Option<&str>) -> String {
    let mut h = Sha256::new();
    h.update(serde_json::to_vec(&(on, commands, address)).expect("plan JSON"));
    h.finalize()[..16]
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect()
}

pub fn share(cli: Option<&Cli>, own: &OwnCore) -> Share {
    look(cli, own).share()
}

pub fn preview(cli: Option<&Cli>, own: &OwnCore, on: bool) -> Plan {
    look(cli, own).plan(on)
}

fn refused(stderr: &str, stdout: &str) -> Problem {
    let said = if stderr.is_empty() { stdout } else { stderr };
    if said.to_ascii_lowercase().contains("access denied") && cfg!(target_os = "linux") {
        return Problem::new(
            "not_operator",
            "Tailscale on this computer lets only an administrator change what it shares. Run sudo tailscale set --operator=$USER in a terminal once, then try again.",
        );
    }
    Problem::new(
        "tailscale_refused",
        format!("Tailscale did not make the change: {}", first_line(said)),
    )
}

pub fn apply(
    cli: Option<&Cli>,
    own: &OwnCore,
    on: bool,
    consented: &str,
) -> Result<Share, Problem> {
    let _one_at_a_time = SHARING.lock().unwrap_or_else(|e| e.into_inner());
    let plan = preview(cli, own, on);
    if let Some(p) = plan.problem {
        return Err(p);
    }
    let Some(id) = plan.plan else {
        return Ok(plan.share);
    };
    if id != consented {
        return Err(Problem::new(
            "changed",
            "Tailscale's settings changed since pluxy showed what it would do. Look at the new plan and try again.",
        ));
    }
    let cli = cli.ok_or_else(|| {
        Problem::new(
            "not_installed",
            "Tailscale is not installed on this computer.",
        )
    })?;
    for args in &plan.args {
        let r = cli
            .run(args, SERVE_LIMIT)
            .map_err(|e| Problem::new("tailscale_refused", e))?;
        if !r.ok {
            return Err(refused(&r.stderr, &String::from_utf8_lossy(&r.stdout)));
        }
    }
    let after = share(Some(cli), own);
    if after.on != on {
        return Err(Problem::new(
            "not_changed",
            if on {
                "Tailscale took the request but is not sharing this pluxy. Open Tailscale and check its sharing settings."
            } else {
                "Tailscale took the request but still shares this pluxy. Open Tailscale and check its sharing settings."
            },
        ));
    }
    Ok(after)
}

#[cfg(test)]
#[path = "tailscale_tests.rs"]
mod tests;
