use crate::client::Client;
use crate::conn::{is_loopback, Caller, Mode, View as Connection};
use crate::owned::Leader;
use crate::tailscale::{
    self, first_line, serve_address, Cli, Here, Next, Problem, Proc, State, Status,
    HTTP_SHARE_PORTS, SHARE_PORTS,
};
use crate::timed::{drain, Drained, Waiting, LEFTOVER_LIMIT};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::collections::{BTreeMap, BTreeSet};
use std::io::{BufRead, BufReader, Read};
use std::sync::mpsc::{self, Receiver};
use std::sync::{Arc, Condvar, Mutex, MutexGuard};
use std::time::{Duration, Instant};
use url::{Host, Url};

pub const DNS_SETTINGS: &str = "https://login.tailscale.com/admin/dns";
const SERVE_STATUS_LIMIT: Duration = Duration::from_secs(10);
const ANSWER_LIMIT: Duration = Duration::from_secs(5);
const STARTING_POLL: Duration = Duration::from_millis(50);
const RUNNING_POLL: Duration = Duration::from_millis(250);
const LINE_LIMIT: u64 = 4 << 10;
const LINES_KEPT: usize = 64;
const TAKEN: &str = "listener already exists for port";

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Tailnet {
    pub name: String,
    pub machine: String,
    pub devices: usize,
    pub people: Vec<String>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(tag = "state", rename_all = "snake_case")]
pub enum View {
    Elsewhere {
        wanted: bool,
    },
    NoCore {
        wanted: bool,
    },
    Unshareable {
        wanted: bool,
    },
    Tailscale {
        wanted: bool,
        tailscale: Status,
    },
    NoMagicDns {
        wanted: bool,
        tailnet: Tailnet,
        next: Next,
    },
    Off {
        tailnet: Tailnet,
        url: String,
        https: bool,
    },
    Starting {
        tailnet: Tailnet,
        url: String,
        https: bool,
    },
    On {
        tailnet: Tailnet,
        url: String,
        https: bool,
    },
    Trouble {
        tailnet: Tailnet,
        url: String,
        https: bool,
        problem: Problem,
        retrying: bool,
    },
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Core {
    None,
    Elsewhere,
    Unshareable,
    Here { target: String, owned: bool },
}

pub fn core_of(c: &Connection) -> Option<Core> {
    if c.working {
        return None;
    }
    let running = c.core.as_ref().is_some_and(|k| k.state == "running");
    let background = c.core.as_ref().is_some_and(|k| k.background);
    Some(match (c.mode, &c.target) {
        (None, _) => Core::None,
        (Some(Mode::Remote), _) => Core::Elsewhere,
        (Some(Mode::Managed), _) if !running => Core::None,
        (Some(_), None) => Core::None,
        (Some(mode), Some(t)) => match serve_target(t) {
            None => Core::Unshareable,
            Some(target) => Core::Here {
                target,
                owned: mode == Mode::Managed && !background,
            },
        },
    })
}

pub fn serve_target(origin: &str) -> Option<String> {
    let u = Url::parse(origin).ok()?;
    if u.scheme() != "http" {
        return None;
    }
    let port = u.port_or_known_default()?;
    let host = match u.host()? {
        Host::Ipv4(ip) if ip.is_unspecified() => "127.0.0.1".to_string(),
        Host::Ipv6(ip) if ip.is_unspecified() => "[::1]".to_string(),
        _ if !is_loopback(&u) => return None,
        Host::Ipv4(ip) => ip.to_string(),
        Host::Ipv6(ip) => match ip.to_ipv4_mapped() {
            Some(v4) => v4.to_string(),
            None => format!("[{ip}]"),
        },
        Host::Domain(_) => "localhost".to_string(),
    };
    Some(format!("http://{host}:{port}"))
}

pub fn answers_as_itself(caller: Option<&Caller>, target: &str) -> bool {
    let ours =
        |c: &&Caller| c.signed_in() && c.base().and_then(serve_target).as_deref() == Some(target);
    match caller.filter(ours) {
        Some(c) => c.call_within("GET", "/status", ANSWER_LIMIT).status == 200,
        None => tailscale::pluxy_answer(
            &Client::new(target, None)
                .reply_limit(tailscale::PROBE_REPLY_LIMIT)
                .call_within("", "GET", "/status", None, ANSWER_LIMIT),
        )
        .is_some(),
    }
}

pub fn tailnet_of(s: &Status) -> Tailnet {
    let peers = s.peers.iter().filter(|m| !m.mullvad);
    let people: BTreeSet<String> = s
        .this_machine
        .iter()
        .chain(peers.clone())
        .filter_map(|m| m.owner.clone())
        .collect();
    Tailnet {
        name: s.tailnet.clone().unwrap_or_default(),
        machine: s
            .this_machine
            .as_ref()
            .map(|m| m.name.clone())
            .unwrap_or_default(),
        devices: peers.count(),
        people: people.into_iter().collect(),
    }
}

#[derive(Deserialize, Default)]
struct RawServe {
    #[serde(rename = "TCP", default)]
    tcp: Option<BTreeMap<String, Value>>,
    #[serde(rename = "Foreground", default)]
    foreground: Option<BTreeMap<String, RawServe>>,
    #[serde(rename = "AllowFunnel", default)]
    allow_funnel: Option<BTreeMap<String, bool>>,
}

impl RawServe {
    fn parse(json: &[u8]) -> Option<RawServe> {
        serde_json::from_slice::<Option<RawServe>>(json)
            .ok()
            .map(Option::unwrap_or_default)
    }

    fn nested(&self) -> impl Iterator<Item = &RawServe> {
        self.foreground.iter().flat_map(|f| f.values())
    }

    fn funnel_ports(&self) -> impl Iterator<Item = u16> + '_ {
        self.allow_funnel
            .iter()
            .flatten()
            .filter(|(_, on)| **on)
            .filter_map(|(hp, _)| hp.rsplit_once(':')?.1.parse::<u16>().ok())
    }

    fn ports(&self, into: &mut BTreeSet<u16>) {
        into.extend(
            self.tcp
                .iter()
                .flatten()
                .filter_map(|(p, _)| p.parse::<u16>().ok()),
        );
        into.extend(self.funnel_ports());
        for nested in self.nested() {
            nested.ports(into);
        }
    }

    fn funnels(&self, port: u16) -> bool {
        self.funnel_ports().any(|p| p == port) || self.nested().any(|n| n.funnels(port))
    }
}

pub fn ports_in_use(json: &[u8]) -> BTreeSet<u16> {
    let mut used = BTreeSet::new();
    if let Some(raw) = RawServe::parse(json) {
        raw.ports(&mut used);
    }
    used
}

fn serve_status(cli: &Cli) -> Result<RawServe, Problem> {
    let args = ["serve", "status", "--json"].map(String::from);
    match cli.run(&args, SERVE_STATUS_LIMIT) {
        Ok(r) if r.ok => RawServe::parse(&r.stdout).ok_or_else(|| {
            Problem::new(
                "tailscale_refused",
                "Tailscale's list of what it shares could not be read.",
            )
        }),
        Ok(r) => Err(tailscale::refused(&r.stderr, "")),
        Err(_) => Err(Problem::no_answer()),
    }
}

fn ended() -> Problem {
    Problem::new(
        "ended",
        "Tailscale stopped sharing pluxy, for example because Tailscale restarted, signed out or another app changed what it shares.",
    )
}

fn funnel_on(port: u16) -> Problem {
    Problem::new(
        "funnel",
        format!(
            "Tailscale Funnel is on for port {port} of this computer, which would put pluxy on the internet. pluxy shares only on your tailnet."
        ),
    )
}

fn ports_taken(ports: [u16; 2]) -> Problem {
    Problem::new(
        "ports_taken",
        format!(
            "Tailscale already shares something else on ports {} and {} of this computer.",
            ports[0], ports[1]
        ),
    )
}

struct Plan {
    cli: Cli,
    tailnet: Tailnet,
    dns: String,
    https: bool,
    ports: [u16; 2],
    free: Vec<u16>,
    target: String,
    owned: bool,
    refused: Option<Problem>,
}

impl Plan {
    fn url(&self, port: u16) -> String {
        serve_address(self.https, &self.dns, port)
    }

    fn first(&self) -> String {
        self.url(self.free.first().copied().unwrap_or(self.ports[0]))
    }

    fn trouble(&self, url: String, problem: Problem, retrying: bool) -> Box<View> {
        Box::new(View::Trouble {
            tailnet: self.tailnet.clone(),
            url,
            https: self.https,
            problem,
            retrying,
        })
    }
}

pub struct Timing {
    pub first_retry: Duration,
    pub last_retry: Duration,
    pub start_limit: Duration,
    pub stop_limit: Duration,
    pub settle: Duration,
    pub recheck: Duration,
}

impl Timing {
    pub fn standard() -> Timing {
        Timing {
            first_retry: Duration::from_secs(5),
            last_retry: Duration::from_secs(60),
            start_limit: Duration::from_secs(20),
            stop_limit: Duration::from_secs(2),
            settle: Duration::from_secs(25),
            recheck: Duration::from_secs(5),
        }
    }
}

pub struct Hooks {
    pub find: Box<dyn Fn() -> Option<Cli> + Send + Sync>,
    pub here: Here,
    pub emit: Box<dyn Fn() + Send + Sync>,
    pub answers: Box<dyn Fn(&str) -> bool + Send + Sync>,
}

struct St {
    wanted: bool,
    core: Core,
    seen: u64,
    quitting: bool,
    era: u64,
    nudged: bool,
    view: Option<View>,
    shown_era: u64,
    running: bool,
}

struct Inner {
    st: Mutex<St>,
    changed: Condvar,
    hooks: Hooks,
    timing: Timing,
}

pub struct Share(Arc<Inner>);

impl Share {
    pub fn new(wanted: bool, hooks: Hooks, timing: Timing) -> Share {
        let share = Share(Arc::new(Inner {
            st: Mutex::new(St {
                wanted: false,
                core: Core::None,
                seen: 0,
                quitting: false,
                era: 0,
                nudged: false,
                view: None,
                shown_era: 0,
                running: false,
            }),
            changed: Condvar::new(),
            hooks,
            timing,
        }));
        if wanted {
            let mut st = share.0.lock();
            st.wanted = true;
            share.0.wake(&mut st);
        }
        share
    }

    pub fn follow(&self, c: &Connection) {
        let Some(core) = core_of(c) else { return };
        let mut st = self.0.lock();
        if c.version < st.seen {
            return;
        }
        st.seen = c.version;
        if st.core == core {
            return;
        }
        st.core = core;
        st.era += 1;
        self.0.changed.notify_all();
        let wanted = st.wanted;
        drop(st);
        if !wanted {
            (self.0.hooks.emit)();
        }
    }

    pub fn view(&self) -> View {
        let st = self.0.lock();
        let (core, wanted) = (st.core.clone(), st.wanted && !st.quitting);
        if wanted {
            if let Some(v) = &st.view {
                return v.clone();
            }
        }
        drop(st);
        match self.0.check(&core, wanted) {
            Err(v) => *v,
            Ok(plan) => {
                let (tailnet, url, https) = (plan.tailnet.clone(), plan.first(), plan.https);
                if wanted {
                    View::Starting {
                        tailnet,
                        url,
                        https,
                    }
                } else {
                    View::Off {
                        tailnet,
                        url,
                        https,
                    }
                }
            }
        }
    }

    pub fn set(&self, on: bool) -> View {
        let deadline = Instant::now() + self.0.timing.settle;
        let mut st = self.0.lock();
        if st.quitting {
            drop(st);
            return self.view();
        }
        if on && st.wanted {
            st.nudged = true;
            self.0.changed.notify_all();
            drop(st);
            return self.view();
        }
        st.wanted = on;
        st.era += 1;
        let era = st.era;
        self.0.wake(&mut st);
        let settled = |st: &St| !st.running || (on && st.shown_era >= era);
        while !settled(&st) {
            let left = deadline.saturating_duration_since(Instant::now());
            if left.is_zero() {
                break;
            }
            st = self
                .0
                .changed
                .wait_timeout(st, left)
                .unwrap_or_else(|e| e.into_inner())
                .0;
        }
        drop(st);
        self.view()
    }

    pub fn stop(&self) {
        let deadline = Instant::now() + self.0.timing.stop_limit + Duration::from_secs(1);
        let mut st = self.0.lock();
        st.quitting = true;
        st.era += 1;
        self.0.changed.notify_all();
        while st.running {
            let left = deadline.saturating_duration_since(Instant::now());
            if left.is_zero() {
                return;
            }
            st = self
                .0
                .changed
                .wait_timeout(st, left)
                .unwrap_or_else(|e| e.into_inner())
                .0;
        }
    }
}

enum Served {
    Changed,
    Failed(Box<View>, bool),
    Ended(String, Duration),
}

impl Inner {
    fn lock(&self) -> MutexGuard<'_, St> {
        self.st.lock().unwrap_or_else(|e| e.into_inner())
    }

    fn wake(self: &Arc<Self>, st: &mut St) {
        self.changed.notify_all();
        if st.wanted && !st.quitting && !st.running {
            st.running = true;
            let inner = Arc::clone(self);
            std::thread::spawn(move || inner.supervise());
        }
    }

    fn current(&self) -> Option<(u64, Core)> {
        let mut st = self.lock();
        if st.wanted && !st.quitting {
            st.nudged = false;
            return Some((st.era, st.core.clone()));
        }
        st.running = false;
        st.view = None;
        self.changed.notify_all();
        None
    }

    fn publish(&self, era: u64, v: View) {
        let mut st = self.lock();
        if st.era != era {
            return;
        }
        st.shown_era = era;
        let fresh = st.view.as_ref() != Some(&v);
        st.view = Some(v);
        self.changed.notify_all();
        drop(st);
        if fresh {
            (self.hooks.emit)();
        }
    }

    fn pause(&self, era: u64, limit: Option<Duration>) -> bool {
        let deadline = limit.map(|l| Instant::now() + l);
        let mut st = self.lock();
        loop {
            if st.era != era {
                return false;
            }
            if std::mem::take(&mut st.nudged) {
                return true;
            }
            st = match deadline {
                None => self.changed.wait(st).unwrap_or_else(|e| e.into_inner()),
                Some(d) => {
                    let left = d.saturating_duration_since(Instant::now());
                    if left.is_zero() {
                        return false;
                    }
                    self.changed
                        .wait_timeout(st, left)
                        .unwrap_or_else(|e| e.into_inner())
                        .0
                }
            };
        }
    }

    fn still(&self, era: u64) -> bool {
        self.lock().era == era
    }

    fn tick(&self, era: u64, every: Duration) -> bool {
        let st = self.lock();
        if st.era != era {
            return false;
        }
        let st = self
            .changed
            .wait_timeout(st, every)
            .unwrap_or_else(|e| e.into_inner())
            .0;
        st.era == era
    }

    fn supervise(self: Arc<Self>) {
        let first = self.timing.first_retry;
        let mut delay = first;
        let mut last = None;
        while let Some((era, core)) = self.current() {
            if last != Some(era) {
                delay = first;
                last = Some(era);
            }
            let (view, retrying) = match self.check(&core, true) {
                Err(v) => (v, matches!(core, Core::Here { .. })),
                Ok(plan) => match self.serve(era, &plan) {
                    Served::Changed => continue,
                    Served::Failed(v, retrying) => (v, retrying),
                    Served::Ended(url, lasted) => {
                        if lasted >= self.timing.last_retry {
                            delay = first;
                        }
                        (plan.trouble(url, ended(), true), true)
                    }
                },
            };
            self.publish(era, *view);
            if !retrying {
                self.pause(era, None);
            } else if self.pause(era, Some(delay)) {
                delay = first;
            } else {
                delay = (delay * 2).min(self.timing.last_retry);
            }
        }
        (self.hooks.emit)();
    }

    fn check(&self, core: &Core, wanted: bool) -> Result<Plan, Box<View>> {
        let (target, owned) = match core {
            Core::None => return Err(Box::new(View::NoCore { wanted })),
            Core::Elsewhere => return Err(Box::new(View::Elsewhere { wanted })),
            Core::Unshareable => return Err(Box::new(View::Unshareable { wanted })),
            Core::Here { target, owned } => (target.clone(), *owned),
        };
        if !owned && !(self.hooks.answers)(&target) {
            return Err(Box::new(View::NoCore { wanted }));
        }
        let cli = (self.hooks.find)();
        let status = tailscale::status_on(cli.as_ref(), &self.hooks.here);
        let Some(cli) = cli.filter(|_| status.state == State::Running) else {
            return Err(Box::new(View::Tailscale {
                wanted,
                tailscale: status,
            }));
        };
        let tailnet = tailnet_of(&status);
        let dns = status
            .this_machine
            .as_ref()
            .and_then(|m| m.dns_name.clone());
        let Some(dns) = dns.filter(|_| status.magic_dns) else {
            return Err(Box::new(View::NoMagicDns {
                wanted,
                tailnet,
                next: Next::link("Open DNS settings", DNS_SETTINGS),
            }));
        };
        let ports = if status.https {
            SHARE_PORTS
        } else {
            HTTP_SHARE_PORTS
        };
        let (free, refused) = match serve_status(&cli) {
            Ok(raw) => {
                let mut used = BTreeSet::new();
                raw.ports(&mut used);
                (
                    ports.into_iter().filter(|p| !used.contains(p)).collect(),
                    None,
                )
            }
            Err(p) => (ports.to_vec(), Some(p)),
        };
        Ok(Plan {
            cli,
            tailnet,
            dns,
            https: status.https,
            ports,
            free,
            target,
            owned,
            refused,
        })
    }

    fn unsafe_now(&self, plan: &Plan, port: u16, url: &str) -> Option<Served> {
        if !plan.owned && !(self.hooks.answers)(&plan.target) {
            return Some(Served::Failed(
                Box::new(View::NoCore { wanted: true }),
                true,
            ));
        }
        match serve_status(&plan.cli) {
            Ok(raw) if raw.funnels(port) => Some(Served::Failed(
                plan.trouble(url.to_string(), funnel_on(port), true),
                true,
            )),
            _ => None,
        }
    }

    fn serve(&self, era: u64, plan: &Plan) -> Served {
        if let Some(p) = &plan.refused {
            let retrying = p.code != "not_operator";
            return Served::Failed(plan.trouble(plan.first(), p.clone(), retrying), retrying);
        }
        if plan.free.is_empty() {
            return Served::Failed(
                plan.trouble(plan.first(), ports_taken(plan.ports), true),
                true,
            );
        }
        'ports: for (i, &port) in plan.free.iter().enumerate() {
            let url = plan.url(port);
            self.publish(
                era,
                View::Starting {
                    tailnet: plan.tailnet.clone(),
                    url: url.clone(),
                    https: plan.https,
                },
            );
            if !self.still(era) {
                return Served::Changed;
            }
            let said = [format!("{url}/"), url.clone()];
            let scheme = if plan.https { "https" } else { "http" };
            let args = [
                "serve".to_string(),
                format!("--{scheme}={port}"),
                plan.target.clone(),
            ];
            let mut held = match Held::start(&plan.cli, &args, &said, &self.timing) {
                Ok(h) => h,
                Err(e) => {
                    let p = Problem::new(
                        "tailscale_refused",
                        format!("starting {}: {e}", plan.cli.program().display()),
                    );
                    return Served::Failed(plan.trouble(url, p, true), true);
                }
            };
            let began = Instant::now();
            loop {
                if !self.tick(era, STARTING_POLL) {
                    return Served::Changed;
                }
                if held.printed() {
                    break;
                }
                if held.ended() {
                    let stderr = held.stderr();
                    if stderr.contains(TAKEN) && i + 1 < plan.free.len() {
                        continue 'ports;
                    }
                    let problem = if first_line(&stderr).is_empty() {
                        ended()
                    } else {
                        tailscale::refused(&stderr, "")
                    };
                    let retrying = problem.code != "not_operator";
                    return Served::Failed(plan.trouble(url, problem, retrying), retrying);
                }
                if began.elapsed() >= self.timing.start_limit {
                    return Served::Failed(plan.trouble(url, Problem::no_answer(), true), true);
                }
            }
            if let Some(stop) = self.unsafe_now(plan, port, &url) {
                return stop;
            }
            self.publish(
                era,
                View::On {
                    tailnet: plan.tailnet.clone(),
                    url: url.clone(),
                    https: plan.https,
                },
            );
            let on = Instant::now();
            let mut checked = Instant::now();
            loop {
                if !self.tick(era, RUNNING_POLL) {
                    return Served::Changed;
                }
                if held.ended() {
                    return Served::Ended(url, on.elapsed());
                }
                if checked.elapsed() >= self.timing.recheck {
                    if let Some(stop) = self.unsafe_now(plan, port, &url) {
                        return stop;
                    }
                    checked = Instant::now();
                }
            }
        }
        Served::Failed(
            plan.trouble(plan.first(), ports_taken(plan.ports), true),
            true,
        )
    }
}

struct Held {
    child: Option<Proc>,
    out: Receiver<String>,
    err: Drained,
    said: [String; 2],
    answered: bool,
    began: Instant,
    start_limit: Duration,
    stop_limit: Duration,
}

fn lines(from: Option<impl Read + Send + 'static>) -> Receiver<String> {
    let (tx, rx) = mpsc::sync_channel(LINES_KEPT);
    std::thread::spawn(move || {
        let Some(from) = from else { return };
        let mut r = BufReader::new(from);
        let mut line = Vec::new();
        loop {
            line.clear();
            match (&mut r).take(LINE_LIMIT).read_until(b'\n', &mut line) {
                Ok(0) | Err(_) => return,
                Ok(_) => {
                    let _ = tx.try_send(String::from_utf8_lossy(&line).trim().to_string());
                }
            }
        }
    });
    rx
}

#[cfg(unix)]
fn launch(cli: &Cli, args: &[String]) -> std::io::Result<Proc> {
    use std::os::unix::process::CommandExt;
    use std::process::{Command, Stdio};
    let mut cmd = Command::new(cli.program());
    cmd.args(args)
        .env("TAILSCALE_BE_CLI", "1")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .process_group(0);
    let parent = unsafe { libc::getpid() };
    unsafe {
        cmd.pre_exec(move || {
            #[cfg(target_os = "linux")]
            if libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM) != 0 {
                return Err(std::io::Error::last_os_error());
            }
            if libc::getppid() != parent {
                return Err(std::io::Error::from_raw_os_error(libc::ESRCH));
            }
            crate::owned::close_on_exec_from_3()?;
            crate::owned::end_with_parent(parent)
        });
    }
    crate::managed::start_when_free(crate::managed::BUSY_PAUSE, || cmd.spawn())
}

#[cfg(windows)]
fn launch(cli: &Cli, args: &[String]) -> std::io::Result<Proc> {
    tailscale::launch(cli.program(), args, true)
}

impl Held {
    fn start(
        cli: &Cli,
        args: &[String],
        said: &[String; 2],
        timing: &Timing,
    ) -> std::io::Result<Held> {
        let mut child = launch(cli, args)?;
        let out = lines(child.stdout.take());
        let err = drain(child.stderr.take());
        Ok(Held {
            child: Some(child),
            out,
            err,
            said: said.clone(),
            answered: false,
            began: Instant::now(),
            start_limit: timing.start_limit,
            stop_limit: timing.stop_limit,
        })
    }

    fn printed(&mut self) -> bool {
        if !self.answered {
            let said = &self.said;
            self.answered = self.out.try_iter().any(|l| said.contains(&l));
        }
        self.answered
    }

    fn ended(&self) -> bool {
        self.child
            .as_ref()
            .is_none_or(|c| c.state() != Leader::Running)
    }

    fn stderr(&self) -> String {
        let said = self
            .err
            .until(Instant::now() + LEFTOVER_LIMIT)
            .unwrap_or_default();
        String::from_utf8_lossy(&said).trim().to_string()
    }

    fn until_answered(&mut self) {
        let deadline = self.began + self.start_limit;
        while !self.printed() && !self.ended() && Instant::now() < deadline {
            std::thread::sleep(STARTING_POLL);
        }
    }
}

impl Drop for Held {
    fn drop(&mut self) {
        self.until_answered();
        let Some(mut child) = self.child.take() else {
            return;
        };
        if child.state() == Leader::Running && crate::owned::term_group(&child) {
            let deadline = Instant::now() + self.stop_limit;
            while child.state() == Leader::Running && Instant::now() < deadline {
                std::thread::sleep(Duration::from_millis(20));
            }
        }
        child.stop();
        let _ = child.reap();
    }
}

#[cfg(test)]
#[path = "share_tests.rs"]
mod tests;
