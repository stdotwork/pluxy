use crate::environments::{Environment, Instance, Record};
use crate::managed::{start_when_free, BUSY_PAUSE};
use crate::owned::{
    kill_group, leader, read_some, Child, ChildStderr, ChildStdin, ChildStdout, Leader,
};
use serde::Serialize;
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::collections::{HashMap, VecDeque};
use std::io::{self, Read, Write};
#[cfg(unix)]
use std::os::unix::process::CommandExt;
use std::path::PathBuf;
#[cfg(unix)]
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, AtomicU64, AtomicUsize, Ordering};
use std::sync::mpsc::{self, RecvTimeoutError, Sender};
use std::sync::{Arc, Condvar, Mutex, MutexGuard, OnceLock};
use std::time::{Duration, Instant};

pub const CONTRACT: i64 = 0;
const MAX_FRAME: usize = 1 << 20;
const MAX_INPUT: usize = 64 << 10;
const MAX_PENDING: usize = 8;
const MAX_QUEUED: usize = 64;
const MAX_LOG_LINE: usize = 8 << 10;
const TAIL: usize = 20;
const MAX_TICKET: usize = 64;
const LOG_RATE: usize = 50;
const TICK: Duration = Duration::from_millis(100);
const READERS: Duration = Duration::from_secs(1);

#[derive(Clone, Copy, Debug)]
pub struct Limits {
    pub idle: Duration,
    pub startup: Duration,
    pub stop: Duration,
    pub cancel: Duration,
    pub backoff: Duration,
    pub backoff_max: Duration,
    pub quarantine_after: u32,
    pub stable: Duration,
    pub drain: Duration,
    pub wsl_retry: Duration,
}

impl Default for Limits {
    fn default() -> Self {
        Limits {
            idle: Duration::from_secs(30),
            startup: Duration::from_secs(10),
            stop: Duration::from_secs(5),
            cancel: Duration::from_secs(5),
            backoff: Duration::from_secs(1),
            backoff_max: Duration::from_secs(60),
            quarantine_after: 5,
            stable: Duration::from_secs(600),
            drain: Duration::from_secs(600),
            wsl_retry: crate::environments::WSL_RETRY_PAUSE,
        }
    }
}

#[derive(Clone, Debug)]
pub struct Operation {
    id: String,
    input_schema: Value,
    output_schema: Value,
}

#[derive(Clone, Debug)]
pub struct Spec {
    id: String,
    sha256: String,
    generation: u64,
    program: PathBuf,
    program_sha256: String,
    dir: PathBuf,
    operations: Vec<Operation>,
    state_version: i64,
    environment: Environment,
    wsl: Option<Record>,
}

impl Spec {
    pub fn in_wsl(a: &crate::device::Admitted, record: Record) -> Spec {
        Spec {
            environment: record.environment(),
            wsl: Some(record),
            ..Spec::from(a)
        }
    }

    fn instance(&self) -> Instance {
        Instance {
            package: self.id.clone(),
            environment: self.environment.clone(),
        }
    }

    fn key(&self) -> String {
        self.instance().key()
    }

    fn name(&self) -> String {
        self.instance().name()
    }
}

impl From<&crate::device::Admitted> for Spec {
    fn from(a: &crate::device::Admitted) -> Self {
        Spec {
            id: a.id().into(),
            sha256: a.sha256().into(),
            generation: a.installed_at(),
            program: a.program().into(),
            program_sha256: a.program_sha256().into(),
            dir: a.dir().into(),
            operations: a
                .operations()
                .iter()
                .map(|o| Operation {
                    id: o.id.clone(),
                    input_schema: o.input_schema.clone(),
                    output_schema: o.output_schema.clone(),
                })
                .collect(),
            state_version: a.state().version,
            environment: Environment::Local,
            wsl: None,
        }
    }
}

#[derive(Clone, Debug)]
pub struct ToolEnv {
    pub home: PathBuf,
    pub tools: PathBuf,
    pub system: Vec<(&'static str, PathBuf)>,
}

impl ToolEnv {
    /// `SystemRoot` (parts of Windows refuse to load without it).
    pub fn system() -> Vec<(&'static str, PathBuf)> {
        if !cfg!(windows) {
            return Vec::new();
        }
        ["SystemRoot", "APPDATA", "LOCALAPPDATA"]
            .into_iter()
            .filter_map(|k| {
                let v = PathBuf::from(std::env::var_os(k)?);
                v.is_absolute().then_some((k, v))
            })
            .collect()
    }
}

fn tool_env(inner: &Inner, spec: &Spec) -> Result<Vec<(&'static str, PathBuf)>, String> {
    let Some(env) = inner.env.get() else {
        return Ok(Vec::new());
    };
    if spec.wsl.is_some() {
        return Ok(Vec::new());
    }
    let data = crate::vault::tool_data_dir(&env.tools, &spec.id)
        .map_err(|e| format!("{}: its data folder: {e}", spec.id))?;
    let mut vars = vec![("HOME", env.home.clone()), ("PLUXY_TOOL_DATA_DIR", data)];
    vars.extend(env.system.iter().cloned());
    Ok(vars)
}

pub type Resolve = Box<dyn Fn(&Instance) -> Result<Spec, String> + Send + Sync>;

type Records = Resolve;

const IDENTITY_FIELDS: &[&str] = &["chain", "caller", "requester", "from", "origin", "context"];

#[derive(Clone, Debug, PartialEq, Eq, Serialize)]
#[serde(tag = "kind", rename_all = "lowercase")]
pub enum Hop {
    Main,
    Page {
        id: String,
        sha256: String,
        page: String,
    },
    Package {
        id: String,
        sha256: String,
        generation: u64,
    },
}

impl Hop {
    pub fn package(&self) -> Option<&str> {
        match self {
            Hop::Main => None,
            Hop::Page { id, .. } | Hop::Package { id, .. } => Some(id),
        }
    }
}

pub struct Context {
    pub chain: Vec<Hop>,
    pub expect: Option<(String, u64)>,
    pub extra: Box<dyn std::any::Any + Send + Sync>,
    pub feed: Option<Arc<dyn Feed>>,
    pub turn_bounded: bool,
    pub secrets: Vec<(String, String)>,
}

pub trait Feed: Send + Sync {
    fn job(&self) -> Value;
    fn batch(&self, frame: &Value);
    fn attach(&self, ack: Option<Box<dyn Fn(u64) + Send + Sync>>);
}

impl Context {
    #[cfg(test)]
    pub fn main() -> Context {
        Context {
            chain: vec![Hop::Main],
            expect: None,
            extra: Box::new(()),
            feed: None,
            turn_bounded: false,
            secrets: Vec::new(),
        }
    }
}

#[derive(Clone, Default)]
pub struct Cancel(Vec<Arc<AtomicBool>>);

impl Cancel {
    pub fn with(&self, flag: &Arc<AtomicBool>) -> Cancel {
        let mut c = self.clone();
        c.0.push(Arc::clone(flag));
        c
    }
    pub fn is_set(&self) -> bool {
        self.0.iter().any(|f| f.load(Ordering::SeqCst))
    }
}

pub struct Outbound {
    pub caller: Hop,
    pub context: Arc<Context>,
    pub package: String,
    pub op: String,
    pub input: Value,
    pub cancel: Cancel,
    pub jobs: bool,
}

pub type Route = Arc<dyn Fn(Outbound) -> Result<Value, CallError> + Send + Sync>;

pub type Spawner =
    Arc<dyn Fn(&Hop, &Arc<Context>, &Value, &Cancel) -> Result<Value, CallError> + Send + Sync>;

pub type Saver = Spawner;

pub trait Private: Send + Sync {
    fn journals(&self, instance: &Instance) -> Result<Vec<Value>, String>;
    fn frame(
        &self,
        tool: &Hop,
        instance: &Instance,
        op: &str,
        describing: Option<&[String]>,
        request: &Value,
    ) -> Result<Value, CallError>;
    fn redact(&self, text: &str) -> String;
    #[cfg(feature = "native-test")]
    fn test_carries(&self, text: &str) -> (bool, bool);
}

#[cfg(feature = "native-test")]
static TEST_FRAMES: Mutex<std::collections::BTreeMap<String, (u64, u64)>> =
    Mutex::new(std::collections::BTreeMap::new());

#[cfg(feature = "native-test")]
pub fn test_frames(package: &str) -> Value {
    let (references, values) = TEST_FRAMES
        .lock()
        .unwrap()
        .get(package)
        .copied()
        .unwrap_or_default();
    serde_json::json!({"references": references, "values": values})
}

fn redact_value(p: &dyn Private, v: Value) -> Value {
    match v {
        Value::String(s) => Value::String(p.redact(&s)),
        Value::Array(a) => Value::Array(a.into_iter().map(|x| redact_value(p, x)).collect()),
        Value::Object(m) => Value::Object(
            m.into_iter()
                .map(|(k, x)| (p.redact(&k), redact_value(p, x)))
                .collect(),
        ),
        other => other,
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct CallError {
    pub code: String,
    pub message: String,
    pub unknown: bool,
}

impl std::fmt::Display for CallError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}: {}", self.code, self.message)
    }
}

fn is_protocol_code(s: &str) -> bool {
    matches!(
        s.to_ascii_lowercase().as_str(),
        "invalid_request"
            | "auth"
            | "permission"
            | "account_closed"
            | "not_found"
            | "rate_limit"
            | "quota"
            | "unsupported"
            | "upstream"
            | "unavailable"
            | "cancelled"
            | "internal"
            | "extension_crashed"
            | "extension_protocol"
            | "extension_unavailable"
            | "extension_timeout"
            | "incompatible"
    )
}

fn plain_code_message(code: &str) -> &'static str {
    match code.to_ascii_lowercase().as_str() {
        "invalid_request" => "The add-on rejected the request.",
        "auth" => "The sign-in was not accepted.",
        "permission" => "The add-on does not have permission to do that.",
        "account_closed" => "The account is closed.",
        "not_found" => "What the add-on looked for could not be found.",
        "rate_limit" => "Too many requests. Try again in a moment.",
        "quota" => "The usage limit has been reached.",
        "unsupported" => "This add-on does not support that.",
        "upstream" => "The service returned an error.",
        "unavailable" => "The add-on is not available right now.",
        "cancelled" => "The action was cancelled.",
        "internal" => "The add-on ran into an unexpected problem.",
        "extension_crashed" => "The add-on stopped unexpectedly.",
        "extension_protocol" => "The add-on sent an unexpected reply.",
        "extension_unavailable" => "The add-on is not available.",
        "extension_timeout" => "The add-on took too long to answer.",
        "incompatible" => "This add-on is not compatible with this version of pluxy.",
        _ => "The add-on could not finish the request.",
    }
}

impl CallError {
    pub fn user_message(&self) -> String {
        let code = self.code.trim();
        let mut msg = self.message.trim();
        if let Some((prefix, rest)) = msg.split_once(':') {
            let p = prefix.trim();
            if (!code.is_empty() && p.eq_ignore_ascii_case(code)) || is_protocol_code(p) {
                msg = rest.trim();
            }
        }
        let body = if !msg.is_empty()
            && !msg.eq_ignore_ascii_case(code)
            && !is_protocol_code(msg)
            && msg.chars().any(char::is_alphanumeric)
        {
            msg
        } else {
            plain_code_message(code)
        };
        if code.eq_ignore_ascii_case("cancelled") {
            format!("cancelled: {body}")
        } else {
            body.to_string()
        }
    }
}

fn fail(code: &str, message: impl Into<String>) -> CallError {
    CallError {
        code: code.into(),
        message: message.into(),
        unknown: false,
    }
}

#[derive(Clone, Debug, Serialize, PartialEq)]
pub struct Unknown {
    pub call: String,
    pub op: String,
    pub generation: u64,
    pub why: String,
}

#[derive(Clone, Debug, Serialize, PartialEq)]
pub struct Draining {
    pub generation: u64,
    pub pid: Option<u32>,
    pub leases: usize,
}

fn escape(text: &str) -> String {
    #[cfg(target_os = "linux")]
    return crate::confirmation::escape_format_characters(text);
    #[cfg(not(target_os = "linux"))]
    escape_format(text)
}

#[cfg(not(target_os = "linux"))]
fn escape_format(text: &str) -> String {
    const FORMAT: &[(u32, u32)] = &[
        (0x00AD, 0x00AD),
        (0x0600, 0x0605),
        (0x061C, 0x061C),
        (0x06DD, 0x06DD),
        (0x070F, 0x070F),
        (0x0890, 0x0891),
        (0x08E2, 0x08E2),
        (0x180E, 0x180E),
        (0x200B, 0x200F),
        (0x202A, 0x202E),
        (0x2060, 0x2064),
        (0x2066, 0x206F),
        (0xFEFF, 0xFEFF),
        (0xFFF9, 0xFFFB),
        (0x110BD, 0x110BD),
        (0x110CD, 0x110CD),
        (0x13430, 0x1343F),
        (0x1BCA0, 0x1BCA3),
        (0x1D173, 0x1D17A),
        (0xE0001, 0xE0001),
        (0xE0020, 0xE007F),
    ];
    let mut out = String::new();
    for ch in text.chars() {
        let c = ch as u32;
        if ch.is_control()
            || matches!(ch, '\u{2028}' | '\u{2029}')
            || FORMAT.iter().any(|(a, b)| (*a..=*b).contains(&c))
        {
            for unit in ch.encode_utf16(&mut [0; 2]).iter() {
                out.push_str(&format!("\\u{unit:04x}"));
            }
        } else {
            out.push(ch);
        }
    }
    out
}

fn clean(private: Option<&Arc<dyn Private>>, text: &str) -> String {
    match private {
        Some(p) => escape(&p.redact(text)),
        None => escape(text),
    }
}

#[derive(Clone, Debug, Serialize, PartialEq)]
pub struct Status {
    pub id: String,
    pub state: &'static str,
    pub pid: Option<u32>,
    pub leases: usize,
    pub generation: Option<u64>,
    pub last: Option<String>,
    pub log: Vec<String>,
    pub crashes: u32,
    pub retry_in_ms: Option<u64>,
    pub unknown: Vec<Unknown>,
    pub draining: Vec<Draining>,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
enum Phase {
    #[default]
    Idle,
    Starting,
    Ready,
    Draining,
    Stopped,
    Crashed,
    Quarantined,
    Incompatible,
}

#[derive(Default)]
struct Gate {
    turn: Mutex<(bool, usize)>,
    turned: Condvar,
}

struct Old {
    run: Arc<Run>,
    leases: usize,
    deadline: Instant,
}

#[derive(Default)]
struct Slot {
    phase: Phase,
    run: Option<Arc<Run>>,
    leases: usize,
    idle_since: Option<Instant>,
    last: Option<String>,
    log: Vec<String>,
    stop_asked: bool,
    gate: Arc<Gate>,
    candidate: Option<Arc<Run>>,
    old: Vec<Old>,
    crashes: u32,
    retry_at: Option<Instant>,
    unknown: Vec<Unknown>,
    stops: u64,
    starting: bool,
    starts: u64,
    failed: Option<(u64, CallError)>,
    waiting: usize,
}

enum StartError {
    Refused(CallError),
    Failed(CallError),
    WslRefused(CallError),
}

#[derive(Clone, Debug)]
enum End {
    Idle,
    Stopped,
    Replaced(String),
    Incompatible(String),
    Failed(String),
}

enum Reply {
    Result(Value),
    Error(CallError),
}

type Serving = (Arc<Context>, Cancel, String);

struct Run {
    spec: Spec,
    pid: AtomicU64,
    tx: Mutex<Option<Sender<Vec<u8>>>>,
    queued: Arc<AtomicUsize>,
    hello: Mutex<Option<Sender<Value>>>,
    pending: Mutex<HashMap<String, Sender<Reply>>>,
    sent: Mutex<HashMap<String, String>>,
    gate: Arc<Gate>,
    started: Instant,
    end: Mutex<Option<End>>,
    kill: AtomicBool,
    closed: AtomicBool,
    reaped: AtomicBool,
    tail: Mutex<VecDeque<String>>,
    serving: Mutex<HashMap<String, Serving>>,
    outbound: Mutex<HashMap<String, Arc<AtomicBool>>>,
    route: Option<Route>,
    private: Option<Arc<dyn Private>>,
    spawner: Option<Spawner>,
    saver: Option<Saver>,
    describing: Mutex<Option<(String, Vec<String>)>>,
    last_line: Mutex<Option<String>>,
    greeted: AtomicBool,
    early_err: Mutex<Vec<u8>>,
}

const WSL_TEXT: usize = 4096;

impl Run {
    fn in_wsl(&self) -> bool {
        !self.spec.environment.is_local()
    }

    fn wsl_refusal(&self) -> Option<String> {
        if !self.in_wsl() || self.greeted.load(Ordering::SeqCst) {
            return None;
        }
        if let Some(End::Failed(w)) = self.end.lock().unwrap().as_ref() {
            if crate::environments::wsl_refused_start(w) {
                return Some(w.clone());
            }
        }
        let said = crate::environments::wsl_said(&self.early_err.lock().unwrap());
        crate::environments::wsl_refused_start(&said)
            .then(|| format!("did not start: wsl.exe said {said}"))
    }

    fn pid(&self) -> Option<u32> {
        match self.pid.load(Ordering::SeqCst) {
            0 => None,
            p => Some(p as u32),
        }
    }

    fn send(&self, v: &Value) -> Result<(), CallError> {
        let body = serde_json::to_vec(v).expect("a JSON value");
        #[cfg(feature = "native-test")]
        if let Some(p) = &self.private {
            let (reference, value) = p.test_carries(&String::from_utf8_lossy(&body));
            let mut counts = TEST_FRAMES.lock().unwrap();
            let c = counts.entry(self.spec.id.clone()).or_default();
            c.0 += u64::from(reference);
            c.1 += u64::from(value);
        }
        let mut frame = (body.len() as u32).to_be_bytes().to_vec();
        frame.extend(body);
        self.queued.fetch_add(1, Ordering::SeqCst);
        match self.tx.lock().unwrap().as_ref() {
            Some(tx) if tx.send(frame).is_ok() => Ok(()),
            _ => {
                self.queued.fetch_sub(1, Ordering::SeqCst);
                Err(fail(
                    "extension_unavailable",
                    format!("{} is stopping", self.spec.id),
                ))
            }
        }
    }

    fn finish(&self, why: End, kill: bool) {
        let mut end = self.end.lock().unwrap();
        if end.is_none() {
            *end = Some(why);
        }
        if kill {
            self.kill.store(true, Ordering::SeqCst);
        }
    }

    fn ending(&self) -> bool {
        self.end.lock().unwrap().is_some()
    }

    fn violation(&self, why: String) {
        eprintln!(
            "program {}: {}",
            self.spec.id,
            clean(self.private.as_ref(), &why)
        );
        self.finish(End::Failed(why), true);
        self.pending.lock().unwrap().clear();
        self.hello.lock().unwrap().take();
    }

    fn log(&self, line: &str, shown: bool) -> String {
        let line = clean(self.private.as_ref(), line);
        if shown {
            eprintln!("program {}: {line}", self.spec.id);
        }
        let mut t = self.tail.lock().unwrap();
        if t.len() == TAIL {
            t.pop_front();
        }
        t.push_back(line.clone());
        line
    }

    fn tail(&self) -> Vec<String> {
        self.tail.lock().unwrap().iter().cloned().collect()
    }
}

struct Inner {
    resolve: Records,
    limits: Limits,
    slots: Mutex<HashMap<String, Slot>>,
    changed: Condvar,
    tickets: Mutex<HashMap<String, Arc<AtomicBool>>>,
    route: OnceLock<Route>,
    private: OnceLock<Arc<dyn Private>>,
    spawner: OnceLock<Spawner>,
    saver: OnceLock<Saver>,
    env: OnceLock<ToolEnv>,
    calls: Mutex<HashMap<u64, Arc<AtomicBool>>>,
    closing: AtomicBool,
}

impl Inner {
    fn slots(&self) -> MutexGuard<'_, HashMap<String, Slot>> {
        self.slots.lock().unwrap()
    }

    fn escaped(&self, e: CallError) -> CallError {
        let p = self.private.get();
        CallError {
            code: clean(p, &e.code),
            message: clean(p, &e.message),
            unknown: e.unknown,
        }
    }
}

pub struct Host(Arc<Inner>);

pub struct Lease {
    inner: Arc<Inner>,
    run: Arc<Run>,
}

impl Drop for Lease {
    fn drop(&mut self) {
        let mut slots = self.inner.slots();
        if let Some(slot) = slots.get_mut(&self.run.spec.key()) {
            if slot.run.as_ref().is_some_and(|r| Arc::ptr_eq(r, &self.run)) {
                slot.leases -= 1;
                if slot.leases == 0 {
                    slot.idle_since = Some(Instant::now());
                }
            } else if let Some(o) = slot.old.iter_mut().find(|o| Arc::ptr_eq(&o.run, &self.run)) {
                o.leases -= 1;
            }
            self.inner.changed.notify_all();
        }
    }
}

pub struct Prepared {
    inner: Arc<Inner>,
    run: Arc<Run>,
}

impl Drop for Prepared {
    fn drop(&mut self) {
        let mut slots = self.inner.slots();
        if let Some(slot) = slots.get_mut(&self.run.spec.key()) {
            if slot
                .candidate
                .as_ref()
                .is_some_and(|r| Arc::ptr_eq(r, &self.run))
            {
                self.run.finish(End::Stopped, true);
                self.inner.changed.notify_all();
            }
        }
    }
}

fn backoff(limits: &Limits, crashes: u32) -> Duration {
    let mut b = limits.backoff;
    for _ in 1..crashes {
        if b >= limits.backoff_max {
            break;
        }
        b *= 2;
    }
    b.min(limits.backoff_max)
}

static CALL_IDS: AtomicU64 = AtomicU64::new(1);

fn call_id() -> String {
    format!("c-{}", CALL_IDS.fetch_add(1, Ordering::SeqCst))
}

fn valid_ticket(t: &str) -> bool {
    !t.is_empty()
        && t.len() <= MAX_TICKET
        && t.bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_' || b == b'.')
}

impl Host {
    pub fn new(resolve: Resolve, limits: Limits) -> Host {
        Host::with(resolve, limits)
    }

    #[cfg(test)]
    fn for_tests(records: Records, limits: Limits) -> Host {
        Host::with(records, limits)
    }

    fn with(resolve: Records, limits: Limits) -> Host {
        Host(Arc::new(Inner {
            resolve,
            limits,
            slots: Mutex::new(HashMap::new()),
            changed: Condvar::new(),
            tickets: Mutex::new(HashMap::new()),
            route: OnceLock::new(),
            private: OnceLock::new(),
            spawner: OnceLock::new(),
            saver: OnceLock::new(),
            env: OnceLock::new(),
            calls: Mutex::new(HashMap::new()),
            closing: AtomicBool::new(false),
        }))
    }

    pub fn set_route(&self, route: Route) {
        let _ = self.0.route.set(route);
    }

    pub fn set_private(&self, private: Arc<dyn Private>) {
        let _ = self.0.private.set(private);
    }

    pub fn set_spawner(&self, spawner: Spawner) {
        let _ = self.0.spawner.set(spawner);
    }

    pub fn set_saver(&self, saver: Saver) {
        let _ = self.0.saver.set(saver);
    }

    pub fn set_tool_env(&self, env: ToolEnv) {
        let _ = self.0.env.set(env);
    }

    pub fn lease(&self, id: &str) -> Result<Lease, CallError> {
        self.lease_for(&Instance::local(id), &|_| Ok(()), &Cancel::default())
            .map_err(|e| self.0.escaped(e))
    }

    fn lease_for(
        &self,
        instance: &Instance,
        check: &dyn Fn(&Spec) -> Result<(), CallError>,
        cancel: &Cancel,
    ) -> Result<Lease, CallError> {
        let inner = &self.0;
        let (key, id) = (instance.key(), instance.name());
        let mut slots = inner.slots();
        let mut waited_on: Option<u64> = None;
        let mut retried = 0;
        loop {
            if inner.closing.load(Ordering::SeqCst) {
                return Err(fail("extension_unavailable", "the app is quitting"));
            }
            if cancel.is_set() {
                return Err(fail("cancelled", "the call was cancelled"));
            }
            let slot = slots.entry(key.clone()).or_default();
            if let (Some(n), Some((m, e))) = (waited_on, &slot.failed) {
                if n == *m {
                    return Err(e.clone());
                }
            }
            if slot.starting {
                waited_on = Some(slot.starts);
            } else {
                match slot.phase {
                    Phase::Ready if slot.run.as_ref().is_some_and(|r| r.ending()) => {}
                    Phase::Ready => {
                        let run = slot.run.clone().expect("a ready tool runs");
                        check(&run.spec)?;
                        slot.leases += 1;
                        slot.idle_since = None;
                        return Ok(Lease {
                            inner: Arc::clone(inner),
                            run,
                        });
                    }
                    Phase::Starting | Phase::Draining => {}
                    Phase::Crashed
                        if slot.retry_at.is_some_and(|t| t > Instant::now()) =>
                    {
                        let left = slot.retry_at.unwrap() - Instant::now();
                        return Err(fail(
                            "extension_unavailable",
                            format!(
                                "{id} crashed ({}); a call may restart it in {} ms",
                                slot.last.clone().unwrap_or_default(),
                                left.as_millis() + 1
                            ),
                        ));
                    }
                    Phase::Quarantined => {
                        return Err(fail(
                            "extension_unavailable",
                            format!(
                                "{id} is quarantined after {} crashes in a row (last: {}); disable and enable it again, or update it",
                                slot.crashes,
                                slot.last.clone().unwrap_or_default()
                            ),
                        ))
                    }
                    Phase::Incompatible => {
                        return Err(fail(
                            "extension_unavailable",
                            slot.last
                                .clone()
                                .unwrap_or_else(|| format!("{id} is incompatible")),
                        ))
                    }
                    Phase::Idle | Phase::Stopped | Phase::Crashed => {
                        slot.phase = Phase::Starting;
                        slot.starting = true;
                        slot.stop_asked = false;
                        slot.starts += 1;
                        let n = slot.starts;
                        drop(slots);
                        let started = start(inner, instance, check);
                        slots = inner.slots();
                        let slot = slots.entry(key.clone()).or_default();
                        slot.starting = false;
                        inner.changed.notify_all();
                        if let Err(e) = started {
                            if slot.phase == Phase::Ready
                                && slot.run.as_ref().is_some_and(|r| !r.ending())
                            {
                                continue;
                            }
                            if slot.phase == Phase::Starting {
                                slot.phase = Phase::Idle;
                            }
                            let (e, refused) = match e {
                                StartError::Refused(e) => (e, None),
                                StartError::Failed(e) => (e, Some(false)),
                                StartError::WslRefused(e) => (e, Some(true)),
                            };
                            if refused == Some(true) && retried < crate::environments::WSL_RETRIES
                            {
                                slot.last = Some(e.message.clone());
                                inner.changed.notify_all();
                                retried += 1;
                                drop(slots);
                                std::thread::sleep(inner.limits.wsl_retry);
                                slots = inner.slots();
                                continue;
                            }
                            if let Some(wsl) = refused {
                                slot.last = Some(e.message.clone());
                                slot.failed = Some((n, e.clone()));
                                if wsl {
                                    slot.phase = count_crash(slot, &inner.limits);
                                }
                            }
                            inner.changed.notify_all();
                            return Err(e);
                        }
                        continue;
                    }
                }
            }
            if slot.waiting >= MAX_PENDING {
                return Err(fail(
                    "unavailable",
                    format!("{MAX_PENDING} calls wait for {id} already"),
                ));
            }
            slot.waiting += 1;
            slots = inner.changed.wait_timeout(slots, TICK).unwrap().0;
            slots.get_mut(&key).expect("its slot").waiting -= 1;
        }
    }

    #[cfg(test)]
    pub fn call(
        &self,
        id: &str,
        op: &str,
        input: Value,
        ticket: Option<&str>,
    ) -> Result<Value, CallError> {
        let call = self.begin_call(ticket)?;
        self.run_call(call, id, op, input)
    }

    pub fn begin_call(&self, ticket: Option<&str>) -> Result<Call, CallError> {
        let cancel = Arc::new(AtomicBool::new(false));
        if let Some(t) = ticket {
            if !valid_ticket(t) {
                return Err(fail(
                    "invalid_request",
                    "a ticket is 1 to 64 letters, digits, '-', '_' or '.'",
                ));
            }
            let mut tickets = self.0.tickets.lock().unwrap();
            if tickets.contains_key(t) {
                return Err(fail("invalid_request", format!("ticket {t} is in use")));
            }
            tickets.insert(t.to_string(), Arc::clone(&cancel));
        }
        let n = CALL_IDS.fetch_add(1, Ordering::SeqCst);
        self.0.calls.lock().unwrap().insert(n, Arc::clone(&cancel));
        Ok(Call {
            inner: Arc::clone(&self.0),
            n,
            ticket: ticket.map(String::from),
            cancel,
        })
    }

    #[cfg(test)]
    pub fn run_call(
        &self,
        call: Call,
        id: &str,
        op: &str,
        input: Value,
    ) -> Result<Value, CallError> {
        self.run_call_with(
            call,
            &Instance::local(id),
            op,
            input,
            Arc::new(Context::main()),
            Cancel::default(),
        )
    }

    pub fn run_call_with(
        &self,
        call: Call,
        instance: &Instance,
        op: &str,
        input: Value,
        context: Arc<Context>,
        also: Cancel,
    ) -> Result<Value, CallError> {
        self.call_inner(instance, op, input, &also.with(&call.cancel), context)
            .map_err(|e| self.0.escaped(e))
    }

    pub fn cancel_all(&self) {
        for c in self.0.calls.lock().unwrap().values() {
            c.store(true, Ordering::SeqCst);
        }
    }

    pub fn cancel(&self, ticket: &str) -> Result<(), String> {
        match self.0.tickets.lock().unwrap().get(ticket) {
            Some(c) => {
                c.store(true, Ordering::SeqCst);
                Ok(())
            }
            None => Err(format!("no call has ticket {ticket}")),
        }
    }

    fn call_inner(
        &self,
        instance: &Instance,
        op: &str,
        input: Value,
        cancel: &Cancel,
        context: Arc<Context>,
    ) -> Result<Value, CallError> {
        let id = instance.name();
        if serde_json::to_vec(&input).map_or(usize::MAX, |b| b.len()) > MAX_INPUT {
            return Err(fail(
                "invalid_request",
                format!("the input is larger than {MAX_INPUT} bytes"),
            ));
        }
        let lease = self.lease_for(
            instance,
            &|spec| {
                if let Some((sha256, generation)) = &context.expect {
                    if spec.sha256 != *sha256 || spec.generation != *generation {
                        return Err(fail(
                            "extension_unavailable",
                            format!(
                                "{id} runs another release than the one this call was allowed for"
                            ),
                        ));
                    }
                }
                schema::check(&declared(spec, op)?.input_schema, &input, "input")
                    .map_err(|e| fail("invalid_request", e))
            },
            cancel,
        )?;
        let run = &lease.run;
        let decl = declared(&run.spec, op)?;
        {
            let gate = &run.gate;
            let mut turn = gate.turn.lock().unwrap();
            if usize::from(turn.0) + turn.1 >= MAX_PENDING {
                return Err(fail(
                    "unavailable",
                    format!("{id} has {MAX_PENDING} calls already"),
                ));
            }
            turn.1 += 1;
            let waiting = Instant::now();
            while turn.0 {
                let (t, _) = gate.turned.wait_timeout(turn, TICK).unwrap();
                turn = t;
                if context.turn_bounded && waiting.elapsed() >= self.0.limits.startup {
                    turn.1 -= 1;
                    return Err(fail(
                        "unavailable",
                        format!(
                            "{id} stayed busy with another call for {} s",
                            self.0.limits.startup.as_secs()
                        ),
                    ));
                }
                if cancel.is_set() || run.ending() {
                    turn.1 -= 1;
                    return Err(if run.ending() {
                        fail("extension_unavailable", format!("{id} is stopping"))
                    } else {
                        fail("cancelled", "the call was cancelled")
                    });
                }
            }
            turn.1 -= 1;
            turn.0 = true;
        }
        let _turn = Turn(run);
        if cancel.is_set() {
            return Err(fail("cancelled", "the call was cancelled"));
        }
        let cid = call_id();
        let (tx, rx) = mpsc::channel();
        run.pending.lock().unwrap().insert(cid.clone(), tx);
        let ended = Arc::new(AtomicBool::new(false));
        run.serving.lock().unwrap().insert(
            cid.clone(),
            (Arc::clone(&context), cancel.with(&ended), op.to_string()),
        );
        let unknown = |why: String, code: &str| CallError {
            code: code.into(),
            message: format!("{why}; its outcome is unknown, and it is not sent again"),
            unknown: true,
        };
        if let Some(f) = &context.feed {
            let (r, c) = (Arc::downgrade(run), cid.clone());
            f.attach(Some(Box::new(move |seq| {
                if let Some(r) = r.upgrade() {
                    let _ = r.send(&json!({"type": "ack", "id": c, "seq": seq}));
                }
            })));
        }
        let result = (|| {
            let mut frame = json!({"type": "call", "id": cid, "op": op, "input": input,
                "chain": context.chain});
            if let Some(f) = &context.feed {
                frame["job"] = f.job();
            }
            if !context.secrets.is_empty() {
                frame["secrets"] = context
                    .secrets
                    .iter()
                    .map(|(r, v)| (r.clone(), Value::String(v.clone())))
                    .collect::<serde_json::Map<_, _>>()
                    .into();
            }
            run.sent.lock().unwrap().insert(cid.clone(), op.to_string());
            run.send(&frame)?;
            let mut cancelled: Option<Instant> = None;
            loop {
                match rx.recv_timeout(TICK) {
                    Ok(Reply::Result(frame)) => {
                        let out = frame["output"].clone();
                        return schema::check(&decl.output_schema, &out, "output")
                            .map(|_| match self.0.private.get() {
                                Some(p) => redact_value(p.as_ref(), out),
                                None => out,
                            })
                            .map_err(|e| {
                                fail("extension_protocol", format!("{id} answered {op}: {e}"))
                            });
                    }
                    Ok(Reply::Error(e)) => return Err(e),
                    Err(RecvTimeoutError::Disconnected) => {
                        return Err(unknown(
                            format!("{id} stopped before it answered {op}"),
                            "extension_crashed",
                        ))
                    }
                    Err(RecvTimeoutError::Timeout) => match cancelled {
                        None if cancel.is_set() => {
                            let _ = run.send(&json!({"type": "cancel", "id": cid}));
                            cancelled = Some(Instant::now());
                        }
                        Some(at) if at.elapsed() >= self.0.limits.cancel => {
                            run.finish(End::Failed(format!("{id} did not answer a cancel")), true);
                            return Err(unknown(
                                format!("{id} did not answer the cancel, so it was stopped"),
                                "cancelled",
                            ));
                        }
                        _ => {}
                    },
                }
            }
        })();
        run.pending.lock().unwrap().remove(&cid);
        run.serving.lock().unwrap().remove(&cid);
        ended.store(true, Ordering::SeqCst);
        if let Some(f) = &context.feed {
            f.attach(None);
        }
        {
            let mut slots = self.0.slots();
            let kept = run.sent.lock().unwrap().remove(&cid).is_some();
            let slot = slots.entry(instance.key()).or_default();
            match &result {
                Err(e) if e.unknown && kept => slot.unknown.push(Unknown {
                    call: cid,
                    op: op.into(),
                    generation: run.spec.generation,
                    why: e.message.clone(),
                }),
                Err(e) if !e.unknown && !kept => slot.unknown.retain(|u| u.call != cid),
                _ => {}
            }
        }
        result
    }

    pub fn stop(&self, id: &str) {
        self.stop_key(id);
        self.stop_wsl(id);
    }

    pub fn stop_wsl(&self, id: &str) {
        let keys: Vec<String> = {
            let slots = self.0.slots();
            let wsl = format!("{id}@");
            slots
                .keys()
                .filter(|k| k.starts_with(&wsl))
                .cloned()
                .collect()
        };
        for k in &keys {
            self.stop_key(k);
        }
    }

    pub fn stop_in(&self, environment: &Environment) {
        let suffix = Instance {
            package: String::new(),
            environment: environment.clone(),
        }
        .vault_suffix();
        if suffix.is_empty() {
            return;
        }
        let keys: Vec<String> = self
            .0
            .slots()
            .keys()
            .filter(|k| k.ends_with(&suffix))
            .cloned()
            .collect();
        for k in &keys {
            self.stop_key(k);
        }
    }

    fn stop_key(&self, id: &str) {
        let mut slots = self.0.slots();
        slots.entry(id.to_string()).or_default().stops += 1;
        if let Some(slot) = slots.get_mut(id) {
            for r in slot.candidate.iter().chain(slot.old.iter().map(|o| &o.run)) {
                r.finish(End::Stopped, false);
            }
            slot.crashes = 0;
            slot.retry_at = None;
            if let Some(run) = &slot.run {
                run.finish(End::Stopped, false);
                if slot.phase == Phase::Ready {
                    slot.phase = Phase::Draining;
                }
            } else if slot.phase == Phase::Starting {
                slot.stop_asked = true;
            } else if matches!(
                slot.phase,
                Phase::Incompatible | Phase::Quarantined | Phase::Crashed
            ) {
                slot.phase = Phase::Idle;
            }
            self.0.changed.notify_all();
        }
    }

    pub fn stop_all(&self) {
        let ids: Vec<String> = {
            let slots = self.0.slots();
            self.0.closing.store(true, Ordering::SeqCst);
            self.0.changed.notify_all();
            slots.keys().cloned().collect()
        };
        for id in &ids {
            self.stop_key(id);
        }
        let deadline = Instant::now() + self.0.limits.stop + Duration::from_secs(2);
        let mut slots = self.0.slots();
        while slots
            .values()
            .any(|s| s.run.is_some() || s.candidate.is_some() || !s.old.is_empty())
            && Instant::now() < deadline
        {
            slots = self.0.changed.wait_timeout(slots, TICK).unwrap().0;
        }
    }

    pub fn status(&self, id: &str) -> Status {
        self.status_in(&Instance::local(id))
    }

    pub fn status_in(&self, instance: &Instance) -> Status {
        let id = &instance.package;
        let slots = self.0.slots();
        let slot = slots.get(&instance.key());
        let phase = slot.map_or(Phase::Idle, |s| s.phase);
        let leases = slot.map_or(0, |s| s.leases);
        let run = slot.and_then(|s| s.run.as_ref());
        Status {
            id: id.into(),
            state: match phase {
                Phase::Idle => "idle",
                Phase::Starting => "starting",
                Phase::Ready if leases > 0 => "active",
                Phase::Ready => "ready",
                Phase::Draining => "draining",
                Phase::Stopped => "stopped",
                Phase::Crashed => "crashed",
                Phase::Quarantined => "quarantined",
                Phase::Incompatible => "incompatible",
            },
            pid: run.and_then(|r| r.pid()),
            leases,
            generation: run.map(|r| r.spec.generation),
            last: slot.and_then(|s| s.last.as_deref().map(|l| clean(self.0.private.get(), l))),
            log: run.map_or_else(
                || slot.map(|s| s.log.clone()).unwrap_or_default(),
                |r| r.tail(),
            ),
            crashes: slot.map_or(0, |s| s.crashes),
            retry_in_ms: slot
                .filter(|s| s.phase == Phase::Crashed)
                .and_then(|s| s.retry_at)
                .and_then(|t| t.checked_duration_since(Instant::now()))
                .map(|d| d.as_millis() as u64 + 1),
            unknown: slot
                .map(|s| {
                    s.unknown
                        .iter()
                        .map(|u| Unknown {
                            op: clean(self.0.private.get(), &u.op),
                            why: clean(self.0.private.get(), &u.why),
                            ..u.clone()
                        })
                        .collect()
                })
                .unwrap_or_default(),
            draining: slot
                .map(|s| {
                    s.old
                        .iter()
                        .map(|o| Draining {
                            generation: o.run.spec.generation,
                            pid: o.run.pid(),
                            leases: o.leases,
                        })
                        .collect()
                })
                .unwrap_or_default(),
        }
    }

    pub fn prepare(
        &self,
        admitted: &crate::device::Admitted,
        stops: u64,
    ) -> Result<Prepared, CallError> {
        self.prepare_spec(Spec::from(admitted), stops)
    }

    fn prepare_spec(&self, spec: Spec, stops: u64) -> Result<Prepared, CallError> {
        self.prepare_inner(spec, stops)
            .map_err(|e| self.0.escaped(e))
    }

    pub fn stops(&self, id: &str) -> u64 {
        self.0.slots().get(id).map_or(0, |s| s.stops)
    }

    fn prepare_inner(&self, spec: Spec, stops: u64) -> Result<Prepared, CallError> {
        let inner = &self.0;
        let id = spec.id.clone();
        let unavailable = |e: String| fail("extension_unavailable", e);
        compatible(&spec).map_err(unavailable)?;
        let program = open_program(&spec).map_err(unavailable)?;
        let env = tool_env(inner, &spec).map_err(unavailable)?;
        let (run, hello_rx, cmd) = new_run(inner, spec, &program, &env).map_err(unavailable)?;
        {
            let mut slots = inner.slots();
            if inner.closing.load(Ordering::SeqCst) {
                return Err(unavailable("the app is quitting".into()));
            }
            let slot = slots.entry(id.clone()).or_default();
            if slot.stops != stops {
                return Err(unavailable(format!(
                    "{id} changed since the swap was staged"
                )));
            }
            if slot.candidate.is_some() {
                return Err(unavailable(format!("a swap of {id} is under way already")));
            }
            slot.candidate = Some(Arc::clone(&run));
        }
        if let Err(e) = spawn_supervisor(inner, &run, cmd, program) {
            let mut slots = inner.slots();
            if let Some(slot) = slots.get_mut(&id) {
                slot.candidate = None;
            }
            return Err(unavailable(format!("starting {id}: {e}")));
        }
        match handshake(inner, &run, hello_rx, false) {
            Ok(_) if !run.ending() => Ok(Prepared {
                inner: Arc::clone(inner),
                run: Arc::clone(&run),
            }),
            Ok(_) => {
                wait_reaped(inner, &run);
                Err(unavailable(format!("{id} was stopped while it started")))
            }
            Err(e) => {
                run.finish(
                    if e.code == "incompatible" {
                        End::Incompatible(e.message.clone())
                    } else {
                        End::Failed(e.message.clone())
                    },
                    true,
                );
                wait_reaped(inner, &run);
                Err(unavailable(e.message))
            }
        }
    }

    pub fn switch(&self, p: Prepared) -> Result<(), CallError> {
        let id = p.run.spec.id.clone();
        self.switch_local(p)?;
        self.stop_wsl(&id);
        Ok(())
    }

    fn switch_local(&self, p: Prepared) -> Result<(), CallError> {
        let id = p.run.spec.id.clone();
        let mut slots = self.0.slots();
        let slot = slots.entry(id.clone()).or_default();
        let current = slot
            .candidate
            .as_ref()
            .is_some_and(|r| Arc::ptr_eq(r, &p.run));
        if !current || p.run.ending() {
            return Err(fail(
                "extension_unavailable",
                format!(
                    "{id} {} stopped before it could serve",
                    p.run.spec.generation
                ),
            ));
        }
        let now = Instant::now();
        if let Some(old) = slot.run.take() {
            slot.old.push(Old {
                run: old,
                leases: slot.leases,
                deadline: now + self.0.limits.drain,
            });
        }
        slot.candidate = None;
        slot.run = Some(Arc::clone(&p.run));
        slot.phase = Phase::Ready;
        slot.leases = 0;
        slot.idle_since = Some(now);
        slot.stop_asked = false;
        slot.crashes = 0;
        slot.retry_at = None;
        slot.last = None;
        self.0.changed.notify_all();
        Ok(())
    }
}

fn declared<'a>(spec: &'a Spec, op: &str) -> Result<&'a Operation, CallError> {
    spec.operations.iter().find(|o| o.id == op).ok_or_else(|| {
        fail(
            "unsupported",
            format!("{} declares no operation {op}", spec.id),
        )
    })
}

pub struct Call {
    inner: Arc<Inner>,
    n: u64,
    ticket: Option<String>,
    cancel: Arc<AtomicBool>,
}

impl Call {
    pub fn cancelled_by(&self, also: &Cancel) -> Cancel {
        also.with(&self.cancel)
    }
}

impl Drop for Call {
    fn drop(&mut self) {
        self.inner.calls.lock().unwrap().remove(&self.n);
        if let Some(t) = &self.ticket {
            self.inner.tickets.lock().unwrap().remove(t);
        }
    }
}

struct Turn<'a>(&'a Run);

fn take_turn(run: &Run, within: Duration) -> Option<Turn<'_>> {
    let until = Instant::now() + within;
    let mut turn = run.gate.turn.lock().unwrap();
    while turn.0 {
        let left = until.saturating_duration_since(Instant::now());
        if left.is_zero() || run.ending() {
            return None;
        }
        turn = run
            .gate
            .turned
            .wait_timeout(turn, left.min(TICK))
            .unwrap()
            .0;
    }
    turn.0 = true;
    Some(Turn(run))
}

impl Drop for Turn<'_> {
    fn drop(&mut self) {
        self.0.gate.turn.lock().unwrap().0 = false;
        self.0.gate.turned.notify_all();
    }
}

fn open_program(spec: &Spec) -> Result<std::fs::File, String> {
    if !spec.dir.is_absolute()
        || !spec.program.is_absolute()
        || !spec.program.starts_with(&spec.dir)
    {
        return Err(format!(
            "{}: its program must be a full path inside its package folder",
            spec.id
        ));
    }
    #[cfg(windows)]
    let mut f = crate::owned::windows::open_pinned(&spec.program)
        .map_err(|e| format!("{}: {e}", spec.program.display()))?;
    #[cfg(not(windows))]
    let mut f = std::fs::File::open(&spec.program)
        .map_err(|e| format!("{}: {e}", spec.program.display()))?;
    let mut h = Sha256::new();
    let mut buf = vec![0u8; 64 << 10];
    loop {
        let n = f.read(&mut buf).map_err(|e| e.to_string())?;
        if n == 0 {
            break;
        }
        h.update(&buf[..n]);
    }
    let got: String = h.finalize().iter().map(|b| format!("{b:02x}")).collect();
    if got != spec.program_sha256 {
        return Err(format!(
            "{}: its program {} changed since it was installed",
            spec.id,
            spec.program.display()
        ));
    }
    Ok(f)
}

#[cfg(unix)]
fn command(spec: &Spec, f: &std::fs::File) -> Result<Command, String> {
    if spec.wsl.is_some() {
        return Err(format!("{}: WSL runs on Windows only", spec.name()));
    }
    let mut cmd = Command::new(crate::owned::exec_target(f, crate::owned::Writers::Nobody)?);
    // On Linux its short name (`comm`) stays the descriptor's number.
    cmd.arg0(&spec.program)
        .env_clear()
        .env("PLUXY_APP_CONTRACT_VERSIONS", CONTRACT.to_string())
        .env("PLUXY_EXTENSION_ID", &spec.id)
        .env("PLUXY_APP_ARTIFACT_SHA256", &spec.sha256)
        .current_dir(&spec.dir)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .process_group(0);
    let parent = unsafe { libc::getpid() };
    unsafe {
        cmd.pre_exec(move || {
            #[cfg(target_os = "linux")]
            if libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM) != 0 {
                return Err(io::Error::last_os_error());
            }
            if libc::getppid() != parent {
                return Err(io::Error::from_raw_os_error(libc::ESRCH));
            }
            crate::owned::close_on_exec_from_3()
        });
    }
    Ok(cmd)
}

#[cfg(windows)]
fn command(spec: &Spec, f: &std::fs::File) -> Result<crate::owned::windows::Command, String> {
    use crate::owned::windows::{self as w, Io, Kind};
    if let Some(r) = &spec.wsl {
        return wsl_command(spec, r, f);
    }
    let pinned = w::pin_file(f)?;
    let mut cmd = w::Command::new(pinned, Kind::Tool);
    cmd.arg0(&spec.program)
        .env("PLUXY_APP_CONTRACT_VERSIONS", CONTRACT.to_string())
        .env("PLUXY_EXTENSION_ID", &spec.id)
        .env("PLUXY_APP_ARTIFACT_SHA256", &spec.sha256)
        .current_dir(&spec.dir)
        .stdin(Io::Piped)
        .stdout(Io::Piped)
        .stderr(Io::Piped)
        .secrets(true);
    Ok(cmd)
}

/// `wsl.exe` does not run the program image itself: the distribution reads it by its path.
#[cfg(windows)]
fn wsl_command(
    spec: &Spec,
    r: &Record,
    f: &std::fs::File,
) -> Result<crate::owned::windows::Command, String> {
    use crate::owned::windows::{self as w, Io, Kind};
    let root = ToolEnv::system()
        .into_iter()
        .find(|(k, _)| *k == "SystemRoot")
        .map(|(_, v)| v)
        .ok_or("the app has no SystemRoot, which wsl.exe needs")?;
    let system32 = root.join("System32");
    let exe = system32.join("wsl.exe");
    let held = w::open_pinned(&exe).map_err(|e| format!("{}: {e}", exe.display()))?;
    let pinned = w::pin_file(&held)?;
    let program = w::pin_other(f)?;
    let linux = r.linux_path(&program.path)?;
    let dir = r.linux_path(&spec.dir)?;
    let mut cmd = w::Command::new(pinned, Kind::Tool);
    cmd.arg0("wsl.exe")
        .args(r.tool_args(&linux, &dir))
        .envs(r.tool_env(&spec.id, &spec.sha256, &CONTRACT.to_string(), Some(&root))?)
        .current_dir(&system32)
        .stdin(Io::Piped)
        .stdout(Io::Piped)
        .stderr(Io::Piped)
        .secrets(true)
        .keep(program);
    Ok(cmd)
}

#[cfg(unix)]
type ToolCommand = Command;
#[cfg(windows)]
type ToolCommand = crate::owned::windows::Command;

fn new_run(
    inner: &Inner,
    spec: Spec,
    program: &std::fs::File,
    env: &[(&str, PathBuf)],
) -> Result<(Arc<Run>, mpsc::Receiver<Value>, ToolCommand), String> {
    let mut cmd = command(&spec, program)?;
    cmd.envs(env.iter().map(|(k, v)| (k, v)));
    let (hello_tx, hello_rx) = mpsc::channel();
    let gate = Arc::clone(&inner.slots().entry(spec.key()).or_default().gate);
    let run = Arc::new(Run {
        spec,
        pid: AtomicU64::new(0),
        tx: Mutex::new(None),
        queued: Arc::new(AtomicUsize::new(0)),
        hello: Mutex::new(Some(hello_tx)),
        pending: Mutex::new(HashMap::new()),
        sent: Mutex::new(HashMap::new()),
        gate,
        started: Instant::now(),
        end: Mutex::new(None),
        kill: AtomicBool::new(false),
        closed: AtomicBool::new(false),
        reaped: AtomicBool::new(false),
        tail: Mutex::new(VecDeque::new()),
        serving: Mutex::new(HashMap::new()),
        outbound: Mutex::new(HashMap::new()),
        route: inner.route.get().cloned(),
        private: inner.private.get().cloned(),
        spawner: inner.spawner.get().cloned(),
        saver: inner.saver.get().cloned(),
        describing: Mutex::new(None),
        last_line: Mutex::new(None),
        greeted: AtomicBool::new(false),
        early_err: Mutex::new(Vec::new()),
    });
    Ok((run, hello_rx, cmd))
}

fn spawn_supervisor(
    inner: &Arc<Inner>,
    run: &Arc<Run>,
    cmd: ToolCommand,
    program: std::fs::File,
) -> Result<(), String> {
    let (spawned_tx, spawned_rx) = mpsc::channel();
    let (i, r) = (Arc::clone(inner), Arc::clone(run));
    match std::thread::Builder::new()
        .name("pluxy-prog-sup".into())
        .spawn(move || supervise(i, r, cmd, program, spawned_tx))
    {
        Ok(_) => spawned_rx
            .recv()
            .unwrap_or_else(|_| Err("its supervisor stopped".into())),
        Err(e) => Err(e.to_string()),
    }
}

fn start(
    inner: &Arc<Inner>,
    instance: &Instance,
    check: &dyn Fn(&Spec) -> Result<(), CallError>,
) -> Result<(), StartError> {
    let failed = |e: String| StartError::Failed(fail("extension_unavailable", e));
    let (key, id) = (instance.key(), instance.name());
    let spec = (inner.resolve)(instance).map_err(failed)?;
    if spec.instance() != *instance {
        return Err(failed(format!("the record for {id} names {}", spec.name())));
    }
    if let Err(e) = compatible(&spec) {
        set_incompatible(inner, &key, &e);
        return Err(failed(e));
    }
    check(&spec).map_err(StartError::Refused)?;
    let program = open_program(&spec).map_err(failed)?;
    let env = tool_env(inner, &spec).map_err(failed)?;
    let (run, hello_rx, cmd) = new_run(inner, spec, &program, &env).map_err(failed)?;
    {
        let mut slots = inner.slots();
        let slot = slots.entry(key.clone()).or_default();
        if slot.stop_asked || inner.closing.load(Ordering::SeqCst) {
            slot.stop_asked = false;
            slot.phase = Phase::Stopped;
            return Err(failed(format!("{id} was stopped while it started")));
        }
        if slot.phase != Phase::Starting || slot.run.is_some() {
            return Err(failed(format!("{id} was replaced while it started")));
        }
        slot.run = Some(Arc::clone(&run));
        slot.leases = 0;
    }
    if let Err(e) = spawn_supervisor(inner, &run, cmd, program) {
        let mut slots = inner.slots();
        if let Some(slot) = slots.get_mut(&key) {
            if slot.run.as_ref().is_some_and(|r| Arc::ptr_eq(r, &run)) {
                slot.run = None;
            }
        }
        return Err(failed(format!("starting {id}: {e}")));
    }
    match handshake(inner, &run, hello_rx, true) {
        Ok(reported) => {
            let mut slots = inner.slots();
            let slot = slots.entry(key.clone()).or_default();
            if slot.run.as_ref().is_some_and(|r| Arc::ptr_eq(r, &run)) && !run.ending() {
                slot.phase = Phase::Ready;
                slot.idle_since = Some(Instant::now());
                slot.last = None;
                slot.unknown.retain(|u| !reported.contains(&u.call));
                inner.changed.notify_all();
                return Ok(());
            }
            drop(slots);
            run.finish(End::Stopped, true);
            wait_reaped(inner, &run);
            Err(failed(format!("{id} was stopped while it started")))
        }
        Err(e) => {
            let incompatible = e.code == "incompatible";
            run.finish(
                if incompatible {
                    End::Incompatible(e.message.clone())
                } else {
                    End::Failed(e.message.clone())
                },
                true,
            );
            wait_reaped(inner, &run);
            if let Some(why) = run.wsl_refusal() {
                return Err(StartError::WslRefused(fail(
                    "extension_unavailable",
                    format!("{id} {why}"),
                )));
            }
            Err(failed(e.message))
        }
    }
}

fn set_incompatible(inner: &Inner, id: &str, why: &str) {
    let mut slots = inner.slots();
    let slot = slots.entry(id.to_string()).or_default();
    slot.phase = Phase::Incompatible;
    slot.last = Some(why.to_string());
    inner.changed.notify_all();
}

fn wait_reaped(inner: &Inner, run: &Run) {
    let mut slots = inner.slots();
    while !run.reaped.load(Ordering::SeqCst) {
        slots = inner.changed.wait_timeout(slots, TICK).unwrap().0;
    }
}

fn compatible(spec: &Spec) -> Result<(), String> {
    for o in &spec.operations {
        if o.id == "describe" {
            return Err(format!(
                "{}: describe is the host's call, not an operation it may declare",
                spec.id
            ));
        }
        for (what, s) in [("input", &o.input_schema), ("output", &o.output_schema)] {
            schema::supported(s).map_err(|e| {
                format!(
                    "{}: operation {}'s {what} schema {e}, which app host contract {CONTRACT} does not support",
                    spec.id, o.id
                )
            })?;
        }
    }
    Ok(())
}

fn handshake(
    inner: &Inner,
    run: &Run,
    hello: mpsc::Receiver<Value>,
    unknown: bool,
) -> Result<Vec<String>, CallError> {
    let spec = &run.spec;
    let (id, key, instance) = (spec.name(), spec.key(), spec.instance());
    let startup = if spec.wsl.is_some() {
        inner.limits.startup.max(crate::environments::WSL_STARTUP)
    } else {
        inner.limits.startup
    };
    let deadline = Instant::now() + startup;
    let left = || deadline.saturating_duration_since(Instant::now());
    let timeout = || {
        fail(
            "extension_unavailable",
            format!(
                "{id} did not say hello and describe itself within {}s",
                startup.as_secs()
            ),
        )
    };
    let exited = || match run.end.lock().unwrap().clone() {
        Some(End::Failed(why)) => fail("extension_crashed", format!("{id} {why}")),
        _ => fail("extension_crashed", format!("{id} exited as it started")),
    };
    let incompatible = |why: String| fail("incompatible", format!("{id} is incompatible: {why}"));
    let h = match hello.recv_timeout(left()) {
        Ok(h) => h,
        Err(RecvTimeoutError::Timeout) => return Err(timeout()),
        Err(RecvTimeoutError::Disconnected) => return Err(exited()),
    };
    if h["contract"] != "app" {
        return Err(incompatible(format!(
            "its hello names contract {}",
            h["contract"]
        )));
    }
    if !h["versions"]
        .as_array()
        .is_some_and(|v| v.iter().any(|x| *x == CONTRACT))
    {
        return Err(incompatible(format!(
            "it speaks app contract {}; this host speaks {CONTRACT}",
            h["versions"]
        )));
    }
    if h["id"] != spec.id.as_str() || h["sha256"] != spec.sha256.as_str() {
        return Err(incompatible(format!(
            "its hello names {} {}, not {} {}",
            h["id"], h["sha256"], spec.id, spec.sha256
        )));
    }
    let pending = |inner: &Inner| -> Vec<Unknown> {
        inner
            .slots()
            .get(&key)
            .map(|s| s.unknown.clone())
            .unwrap_or_default()
    };
    let journals = || match (&run.private, unknown) {
        (Some(p), true) => p
            .journals(&instance)
            .map_err(|e| fail("unavailable", format!("reading {id}'s vault journals: {e}"))),
        _ => Ok(Vec::new()),
    };
    let describe = left();
    let open = journals()?.len();
    let turn = (unknown && (!pending(inner).is_empty() || open > 0))
        .then(|| take_turn(run, inner.limits.startup))
        .flatten();
    if turn.is_none() && open > 0 {
        return Err(fail(
            "extension_unavailable",
            format!(
                "{id} could not take its turn to reconcile {open} journal{} within the startup limit",
                if open == 1 { "" } else { "s" }
            ),
        ));
    }
    let (unknown, journals) = if turn.is_some() {
        (pending(inner), journals()?)
    } else {
        (Vec::new(), Vec::new())
    };
    let cid = call_id();
    let (tx, rx) = mpsc::channel();
    run.pending.lock().unwrap().insert(cid.clone(), tx);
    if turn.is_some() {
        let told = journals
            .iter()
            .filter_map(|j| j["id"].as_str().map(String::from))
            .collect();
        *run.describing.lock().unwrap() = Some((cid.clone(), told));
    }
    let sent = run.send(&json!({"type": "call", "id": cid, "op": "describe", "contract_version": CONTRACT,
        "unknown": unknown.iter().map(|u| json!({"id": u.call, "op": u.op, "generation": u.generation})).collect::<Vec<_>>(),
        "journals": journals}));
    let reply = sent.map(|_| rx.recv_timeout(describe));
    run.describing.lock().unwrap().take();
    let d = match reply? {
        Ok(Reply::Result(d)) => d,
        Ok(Reply::Error(e)) => {
            return Err(incompatible(format!(
                "describe failed: {}",
                e.user_message()
            )))
        }
        Err(RecvTimeoutError::Timeout) => return Err(timeout()),
        Err(RecvTimeoutError::Disconnected) => return Err(exited()),
    };
    run.pending.lock().unwrap().remove(&cid);
    if let (Some(p), false) = (&run.private, journals.is_empty()) {
        let open = p
            .journals(&instance)
            .map_err(|e| fail("unavailable", format!("reading {id}'s vault journals: {e}")))?;
        if let Some(j) = journals
            .iter()
            .find(|j| open.iter().any(|o| o["id"] == j["id"]))
        {
            return Err(fail(
                "extension_protocol",
                format!(
                    "{id} answered describe with journal {} still open: it must reconcile it first",
                    j["id"].as_str().unwrap_or_default()
                ),
            ));
        }
    }
    let mut described: Vec<&str> = d["operations"]
        .as_array()
        .map(|a| a.iter().filter_map(|o| o["id"].as_str()).collect())
        .unwrap_or_default();
    described.sort_unstable();
    let mut declared: Vec<&str> = spec.operations.iter().map(|o| o.id.as_str()).collect();
    declared.sort_unstable();
    if described != declared {
        return Err(incompatible(format!(
            "it describes operations {described:?}; its manifest declares {declared:?}"
        )));
    }
    if d["state"]["version"] != spec.state_version {
        return Err(incompatible(format!(
            "it describes state version {}; its manifest declares {}",
            d["state"]["version"], spec.state_version
        )));
    }
    Ok(unknown.into_iter().map(|u| u.call).collect())
}

fn supervise(
    inner: Arc<Inner>,
    run: Arc<Run>,
    mut cmd: ToolCommand,
    program: std::fs::File,
    spawned: Sender<Result<(), String>>,
) {
    let child = start_when_free(BUSY_PAUSE, || cmd.spawn());
    drop(program);
    let mut child: Child = match child {
        Ok(c) => c,
        Err(e) => {
            let _ = spawned.send(Err(e.to_string()));
            return;
        }
    };
    let pid = child.id();
    run.pid.store(u64::from(pid), Ordering::SeqCst);
    let (stdin, stdout, stderr) = (
        child.stdin.take().expect("piped stdin"),
        child.stdout.take().expect("piped stdout"),
        child.stderr.take().expect("piped stderr"),
    );
    let (tx, rx) = mpsc::channel::<Vec<u8>>();
    *run.tx.lock().unwrap() = Some(tx);
    let threads = [
        spawn_named("pluxy-prog-in", {
            let queued = Arc::clone(&run.queued);
            move || write_frames(stdin, rx, &queued)
        }),
        spawn_named("pluxy-prog-out", {
            let r = Arc::clone(&run);
            move || read_frames(&r, stdout)
        }),
        spawn_named("pluxy-prog-err", {
            let r = Arc::clone(&run);
            move || read_log(&r, stderr)
        }),
    ];
    if let Some(e) = threads.iter().find_map(|t| t.as_ref().err()) {
        run.finish(End::Failed(format!("its pipe threads: {e}")), true);
    }
    let [_, frame_reader, log_reader] = threads;
    let _ = spawned.send(Ok(()));
    let mut stopping: Option<Instant> = None;
    loop {
        if leader(&child) != Leader::Running {
            break;
        }
        {
            let mut slots = inner.slots();
            if let Some(slot) = slots
                .get_mut(&run.spec.key())
                .filter(|s| s.run.as_ref().is_some_and(|r| Arc::ptr_eq(r, &run)))
            {
                if slot.phase == Phase::Ready
                    && slot.leases == 0
                    && slot
                        .idle_since
                        .is_some_and(|t| t.elapsed() >= inner.limits.idle)
                {
                    run.finish(End::Idle, false);
                }
                if run.ending() && slot.phase == Phase::Ready {
                    slot.phase = Phase::Draining;
                    inner.changed.notify_all();
                }
            } else if let Some(o) = slots
                .get(&run.spec.key())
                .and_then(|s| s.old.iter().find(|o| Arc::ptr_eq(&o.run, &run)))
            {
                if o.leases == 0 {
                    run.finish(End::Replaced("replaced; its calls ended".into()), false);
                } else if Instant::now() >= o.deadline {
                    run.finish(
                        End::Replaced("replaced; the drain limit was reached".into()),
                        true,
                    );
                }
            }
        }
        if run.ending() && stopping.is_none() {
            run.tx.lock().unwrap().take();
            stopping = Some(Instant::now());
        }
        let grace_over = stopping.is_some_and(|t| t.elapsed() >= inner.limits.stop);
        if run.kill.load(Ordering::SeqCst) || grace_over {
            break;
        }
        std::thread::sleep(TICK);
    }
    kill_group(&mut child);
    let status = child.wait();
    run.tx.lock().unwrap().take();
    let readers: Vec<_> = [frame_reader, log_reader].into_iter().flatten().collect();
    let until = Instant::now() + READERS;
    while readers.iter().any(|t| !t.is_finished()) && Instant::now() < until {
        std::thread::sleep(Duration::from_millis(10));
    }
    run.closed.store(true, Ordering::SeqCst);
    for t in readers {
        let _ = t.join();
    }
    run.pending.lock().unwrap().clear();
    run.hello.lock().unwrap().take();
    let end = run.end.lock().unwrap().clone();
    let status = match status {
        Ok(s) => s.to_string(),
        Err(e) => e.to_string(),
    };
    let last_line = run.last_line.lock().unwrap().clone();
    let refused = run.wsl_refusal();
    let mut slots = inner.slots();
    if let Some(slot) = slots.get_mut(&run.spec.key()) {
        let unanswered: Vec<(String, String)> = run.sent.lock().unwrap().drain().collect();
        for (call, op) in unanswered {
            slot.unknown.push(Unknown {
                why: format!(
                    "{} stopped before it answered {op}; its outcome is unknown, and it is not sent again",
                    run.spec.name()
                ),
                call,
                op,
                generation: run.spec.generation,
            });
        }
        slot.old.retain(|o| !Arc::ptr_eq(&o.run, &run));
        if slot
            .candidate
            .as_ref()
            .is_some_and(|r| Arc::ptr_eq(r, &run))
        {
            slot.candidate = None;
        }
        if slot.run.as_ref().is_some_and(|r| Arc::ptr_eq(r, &run)) {
            slot.run = None;
            slot.leases = 0;
            slot.idle_since = None;
            slot.log = run.tail();
            let (phase, why) = match end {
                Some(End::Idle) => (Phase::Idle, format!("stopped when idle ({status})")),
                Some(End::Stopped) => (Phase::Stopped, format!("stopped ({status})")),
                Some(End::Replaced(w)) => (Phase::Stopped, format!("{w} ({status})")),
                Some(End::Incompatible(w)) => (Phase::Incompatible, w),
                Some(End::Failed(w)) => (Phase::Crashed, format!("{w} ({status})")),
                None => (
                    Phase::Crashed,
                    format!(
                        "exited ({status}){}",
                        last_line.map(|l| format!(": {l}")).unwrap_or_default()
                    ),
                ),
            };
            slot.phase = if refused.is_some() {
                Phase::Idle
            } else if phase == Phase::Crashed {
                if run.started.elapsed() >= inner.limits.stable {
                    slot.crashes = 0;
                }
                count_crash(slot, &inner.limits)
            } else {
                if matches!(phase, Phase::Idle | Phase::Stopped) {
                    slot.crashes = 0;
                    slot.retry_at = None;
                }
                phase
            };
            slot.last = Some(why);
        }
    }
    run.reaped.store(true, Ordering::SeqCst);
    inner.changed.notify_all();
}

fn count_crash(slot: &mut Slot, limits: &Limits) -> Phase {
    slot.crashes += 1;
    if slot.crashes >= limits.quarantine_after.max(1) {
        slot.retry_at = None;
        Phase::Quarantined
    } else {
        slot.retry_at = Some(Instant::now() + backoff(limits, slot.crashes));
        Phase::Crashed
    }
}

fn spawn_named(
    name: &str,
    f: impl FnOnce() + Send + 'static,
) -> io::Result<std::thread::JoinHandle<()>> {
    std::thread::Builder::new().name(name.into()).spawn(f)
}

fn write_frames(mut stdin: ChildStdin, rx: mpsc::Receiver<Vec<u8>>, queued: &AtomicUsize) {
    for frame in rx {
        let written = stdin.write_all(&frame).and_then(|_| stdin.flush());
        queued.fetch_sub(1, Ordering::SeqCst);
        if written.is_err() {
            break;
        }
    }
}

fn read_frames(run: &Arc<Run>, mut stdout: ChildStdout) {
    let mut buf = Vec::new();
    let mut chunk = vec![0u8; 64 << 10];
    let mut said_hello = false;
    'read: while let Some(n) = read_some(&run.closed, &mut stdout, &mut chunk) {
        buf.extend_from_slice(&chunk[..n]);
        while buf.len() >= 4 {
            let len = u32::from_be_bytes([buf[0], buf[1], buf[2], buf[3]]) as usize;
            if len > MAX_FRAME {
                if run.in_wsl() && !said_hello {
                    while buf.len() < WSL_TEXT {
                        match read_some(&run.closed, &mut stdout, &mut chunk) {
                            Some(n) => buf.extend_from_slice(&chunk[..n]),
                            None => break,
                        }
                    }
                    buf.truncate(WSL_TEXT);
                    run.violation(format!(
                        "did not start: wsl.exe said {}",
                        crate::environments::wsl_said(&buf)
                    ));
                    break 'read;
                }
                run.violation(format!(
                    "sent a frame of {len} bytes; the limit is {MAX_FRAME}"
                ));
                break 'read;
            }
            if buf.len() < 4 + len {
                break;
            }
            let frame: Vec<u8> = buf.drain(..4 + len).skip(4).collect();
            if let Err(why) = deliver(run, &frame, &mut said_hello) {
                run.violation(why);
                break 'read;
            }
            if said_hello {
                run.greeted.store(true, Ordering::SeqCst);
            }
        }
    }
    run.pending.lock().unwrap().clear();
    run.hello.lock().unwrap().take();
}

fn deliver(run: &Arc<Run>, frame: &[u8], said_hello: &mut bool) -> Result<(), String> {
    let v: Value = serde_json::from_slice(frame).map_err(|e| format!("sent a bad frame: {e}"))?;
    let kind = v["type"].as_str().unwrap_or_default().to_string();
    if !*said_hello {
        if kind != "hello" {
            return Err(format!("sent {kind:?} before hello"));
        }
        *said_hello = true;
        if let Some(h) = run.hello.lock().unwrap().take() {
            let _ = h.send(v);
        }
        return Ok(());
    }
    let id = v["id"]
        .as_str()
        .ok_or_else(|| format!("sent a {kind:?} frame with no call ID"))?;
    let reply = match kind.as_str() {
        "progress" => {
            let feed = run
                .serving
                .lock()
                .unwrap()
                .get(id)
                .and_then(|s| s.0.feed.clone());
            if let Some(f) = feed {
                f.batch(&v);
            }
            return Ok(());
        }
        "call" | "jobs" => {
            outbound(run, id, &v);
            return Ok(());
        }
        "vault" => {
            vault(run, id, &v);
            return Ok(());
        }
        "spawn" | "runtime" | "files" => {
            spawn(run, id, &v);
            return Ok(());
        }
        "cancel" => {
            if let Some(f) = run.outbound.lock().unwrap().get(id) {
                f.store(true, Ordering::SeqCst);
            }
            return Ok(());
        }
        "result" => Reply::Result(v.clone()),
        "error" => Reply::Error(fail(
            v["error"]["code"].as_str().unwrap_or("internal"),
            v["error"]["message"].as_str().unwrap_or_default(),
        )),
        _ => return Err(format!("sent a frame of unknown type {kind:?}")),
    };
    if let Some(tx) = run.pending.lock().unwrap().remove(id) {
        let _ = tx.send(reply);
    }
    run.sent.lock().unwrap().remove(id);
    Ok(())
}

fn outbound(run: &Arc<Run>, id: &str, v: &Value) {
    let refuse = |code: &str, message: String| {
        if run.ending() {
            return;
        }
        if run.queued.load(Ordering::SeqCst) >= MAX_QUEUED {
            return run.violation(format!(
                "sent calls faster than it read the answers ({MAX_QUEUED} frames waited for its stdin)"
            ));
        }
        let _ = run.send(&json!({"type": "error", "id": id,
            "error": {"code": code, "message": message}}));
    };
    if !valid_ticket(id) {
        return refuse(
            "invalid_request",
            "a call ID is 1 to 64 letters, digits, '-', '_' or '.'".into(),
        );
    }
    if run.spec.wsl.is_some() {
        return refuse(
            "unsupported",
            "a tool in WSL cannot call other packages or the job service yet".into(),
        );
    }
    if let Some(f) = IDENTITY_FIELDS.iter().find(|f| v.get(**f).is_some()) {
        return refuse(
            "permission",
            format!("a call may not name its {f}: the host sets a call's caller and chain"),
        );
    }
    let jobs = v["type"] == "jobs";
    let (Some(package), Some(op), Some(serves)) = (
        v["package"].as_str().or(jobs.then_some("")),
        v["op"].as_str(),
        v["for"].as_str(),
    ) else {
        return refuse(
            "invalid_request",
            "a call names the package, op and the host call it is for".into(),
        );
    };
    let Some((context, cancel, _)) = run.serving.lock().unwrap().get(serves).cloned() else {
        return refuse(
            "permission",
            format!("{serves} is not a call {} is serving", run.spec.id),
        );
    };
    let Some(route) = run.route.clone() else {
        return refuse(
            "unsupported",
            "this host routes no calls between packages".into(),
        );
    };
    let flag = Arc::new(AtomicBool::new(false));
    {
        let mut out = run.outbound.lock().unwrap();
        if out.contains_key(id) {
            return refuse("invalid_request", format!("call ID {id} is in use"));
        }
        if out.len() >= MAX_PENDING {
            return refuse(
                "unavailable",
                format!("{} has {MAX_PENDING} calls of its own already", run.spec.id),
            );
        }
        out.insert(id.to_string(), Arc::clone(&flag));
    }
    let o = Outbound {
        caller: Hop::Package {
            id: run.spec.id.clone(),
            sha256: run.spec.sha256.clone(),
            generation: run.spec.generation,
        },
        context,
        package: package.into(),
        op: op.into(),
        input: v["input"].clone(),
        cancel: cancel.with(&flag),
        jobs,
    };
    let (r, rid) = (Arc::clone(run), id.to_string());
    let spawned = spawn_named("pluxy-prog-route", move || {
        let answer = match route(o) {
            Ok(output) => json!({"type": "result", "id": rid, "output": output}),
            Err(e) => json!({"type": "error", "id": rid,
                "error": {"code": e.code, "message": e.message}}),
        };
        r.outbound.lock().unwrap().remove(&rid);
        let _ = r.send(&answer);
    });
    if let Err(e) = spawned {
        run.outbound.lock().unwrap().remove(id);
        refuse("unavailable", format!("starting the call: {e}"));
    }
}

fn spawn(run: &Arc<Run>, id: &str, v: &Value) {
    let refuse = |code: &str, message: String| {
        if run.ending() {
            return;
        }
        if run.queued.load(Ordering::SeqCst) >= MAX_QUEUED {
            return run.violation(format!(
                "sent requests faster than it read the answers ({MAX_QUEUED} frames waited for its stdin)"
            ));
        }
        let _ = run.send(&json!({"type": "error", "id": id,
            "error": {"code": code, "message": message}}));
    };
    if run.ending() {
        return;
    }
    if !valid_ticket(id) {
        return refuse(
            "invalid_request",
            "a request ID is 1 to 64 letters, digits, '-', '_' or '.'".into(),
        );
    }
    if run.spec.wsl.is_some() {
        return refuse(
            "unsupported",
            "a tool in WSL cannot start launches or save files yet".into(),
        );
    }
    let Some(serves) = v["for"].as_str() else {
        return refuse(
            "invalid_request",
            "a spawn, runtime or files request names the host call it is for".into(),
        );
    };
    let Some((context, cancel, _)) = run.serving.lock().unwrap().get(serves).cloned() else {
        return refuse(
            "permission",
            format!("{serves} is not a call {} is serving", run.spec.id),
        );
    };
    let service = if v["type"] == "files" {
        run.saver.clone().ok_or("this host saves no files")
    } else {
        run.spawner.clone().ok_or("this host spawns nothing")
    };
    let spawner = match service {
        Ok(s) => s,
        Err(why) => return refuse("unsupported", why.into()),
    };
    let flag = Arc::new(AtomicBool::new(false));
    {
        let mut out = run.outbound.lock().unwrap();
        if out.contains_key(id) {
            return refuse("invalid_request", format!("request ID {id} is in use"));
        }
        if out.len() >= MAX_PENDING {
            return refuse(
                "unavailable",
                format!("{} has {MAX_PENDING} calls of its own already", run.spec.id),
            );
        }
        out.insert(id.to_string(), Arc::clone(&flag));
    }
    let cancel = cancel.with(&flag);
    let tool = Hop::Package {
        id: run.spec.id.clone(),
        sha256: run.spec.sha256.clone(),
        generation: run.spec.generation,
    };
    let (r, rid, frame) = (Arc::clone(run), id.to_string(), v.clone());
    let spawned = spawn_named("pluxy-prog-spawn", move || {
        let answer = match spawner(&tool, &context, &frame, &cancel) {
            Ok(output) => json!({"type": "result", "id": rid, "output": output}),
            Err(e) => json!({"type": "error", "id": rid,
                "error": {"code": e.code, "message": e.message}}),
        };
        r.outbound.lock().unwrap().remove(&rid);
        let _ = r.send(&answer);
    });
    if let Err(e) = spawned {
        run.outbound.lock().unwrap().remove(id);
        refuse("unavailable", format!("starting the request: {e}"));
    }
}

fn vault(run: &Arc<Run>, id: &str, v: &Value) {
    let answer = (|| {
        if !valid_ticket(id) {
            return Err(fail(
                "invalid_request",
                "a request ID is 1 to 64 letters, digits, '-', '_' or '.'",
            ));
        }
        let private = run
            .private
            .as_ref()
            .ok_or_else(|| fail("unsupported", "this host keeps no vault"))?;
        let serves = v["for"].as_str().ok_or_else(|| {
            fail(
                "invalid_request",
                "a vault request names the host call it is for",
            )
        })?;
        let told = run
            .describing
            .lock()
            .unwrap()
            .as_ref()
            .filter(|(c, _)| c == serves)
            .map(|(_, told)| told.clone());
        let op = if told.is_some() {
            String::new()
        } else {
            run.serving
                .lock()
                .unwrap()
                .get(serves)
                .map(|(_, _, op)| op.clone())
                .ok_or_else(|| {
                    fail(
                        "permission",
                        format!("{serves} is not a call {} is serving", run.spec.id),
                    )
                })?
        };
        let tool = Hop::Package {
            id: run.spec.id.clone(),
            sha256: run.spec.sha256.clone(),
            generation: run.spec.generation,
        };
        private.frame(&tool, &run.spec.instance(), &op, told.as_deref(), v)
    })();
    if run.ending() {
        return;
    }
    if run.queued.load(Ordering::SeqCst) >= MAX_QUEUED {
        return run.violation(format!(
            "sent vault requests faster than it read the answers ({MAX_QUEUED} frames waited for its stdin)"
        ));
    }
    let _ = run.send(&match answer {
        Ok(output) => json!({"type": "result", "id": id, "output": output}),
        Err(e) => json!({"type": "error", "id": id,
            "error": {"code": e.code, "message": e.message}}),
    });
}

struct Rate<'a> {
    run: &'a Run,
    since: Instant,
    lines: usize,
    left_out: usize,
}

impl Rate<'_> {
    fn log(&mut self, line: &str) {
        if self.since.elapsed() >= Duration::from_secs(1) {
            self.flush();
            self.since = Instant::now();
            self.lines = 0;
        }
        let shown = self.lines < LOG_RATE;
        if shown {
            self.lines += 1;
        } else {
            self.left_out += 1;
        }
        let kept = self.run.log(line, shown);
        *self.run.last_line.lock().unwrap() = Some(kept);
    }

    fn flush(&mut self) {
        if self.left_out > 0 {
            self.run.log(
                &format!(
                    "({} lines left out: more than {LOG_RATE} a second)",
                    self.left_out
                ),
                true,
            );
            self.left_out = 0;
        }
    }
}

fn read_log(run: &Run, mut stderr: ChildStderr) {
    let mut line: Vec<u8> = Vec::new();
    let mut skipping = false;
    let mut chunk = vec![0u8; 8 << 10];
    let mut rate = Rate {
        run,
        since: Instant::now(),
        lines: 0,
        left_out: 0,
    };
    while let Some(n) = read_some(&run.closed, &mut stderr, &mut chunk) {
        if run.in_wsl() && !run.greeted.load(Ordering::SeqCst) {
            let mut early = run.early_err.lock().unwrap();
            let room = WSL_TEXT.saturating_sub(early.len()).min(n);
            early.extend_from_slice(&chunk[..room]);
        }
        for &b in &chunk[..n] {
            if b == b'\n' {
                if !skipping {
                    rate.log(&String::from_utf8_lossy(&line));
                }
                line.clear();
                skipping = false;
            } else if !skipping {
                line.push(b);
                if line.len() > MAX_LOG_LINE {
                    rate.log(&format!(
                        "(a line longer than {MAX_LOG_LINE} bytes, not logged)"
                    ));
                    line.clear();
                    skipping = true;
                }
            }
        }
    }
    if !line.is_empty() && !skipping {
        rate.log(&String::from_utf8_lossy(&line));
    }
    rate.flush();
}

pub mod schema {
    use serde_json::Value;

    const KEYWORDS: &[&str] = &[
        "type",
        "properties",
        "required",
        "additionalProperties",
        "items",
        "enum",
        "const",
        "minimum",
        "maximum",
        "minLength",
        "maxLength",
        "minItems",
        "maxItems",
        "title",
        "description",
        "default",
        "examples",
        "$comment",
    ];
    const TYPES: &[&str] = &[
        "object", "array", "string", "integer", "number", "boolean", "null",
    ];
    const MAX_DEPTH: usize = 32;

    pub fn supported(s: &Value) -> Result<(), String> {
        supported_at(s, 0)
    }

    fn supported_at(s: &Value, depth: usize) -> Result<(), String> {
        if depth > MAX_DEPTH {
            return Err(format!("nests deeper than {MAX_DEPTH}"));
        }
        let o = s.as_object().ok_or("is not a JSON object")?;
        for (k, v) in o {
            if !KEYWORDS.contains(&k.as_str()) {
                return Err(format!("uses {k}"));
            }
            match k.as_str() {
                "type" => {
                    let names: Vec<&Value> = match v {
                        Value::Array(a) => a.iter().collect(),
                        v => vec![v],
                    };
                    if names
                        .iter()
                        .any(|n| !n.as_str().is_some_and(|n| TYPES.contains(&n)))
                    {
                        return Err(format!("has type {v}"));
                    }
                }
                "properties" => {
                    for p in v
                        .as_object()
                        .ok_or("has properties that are not an object")?
                        .values()
                    {
                        supported_at(p, depth + 1)?;
                    }
                }
                "items" => supported_at(v, depth + 1)?,
                "additionalProperties" if !v.is_boolean() => supported_at(v, depth + 1)?,
                "required" if !v.as_array().is_some_and(|a| a.iter().all(Value::is_string)) => {
                    return Err("has required that is not a list of names".into())
                }
                "enum" if !v.is_array() => return Err("has enum that is not a list".into()),
                "minimum" | "maximum" if !v.is_number() => {
                    return Err(format!("has {k} that is not a number"))
                }
                "minLength" | "maxLength" | "minItems" | "maxItems" if !v.is_u64() => {
                    return Err(format!("has {k} that is not a count"))
                }
                _ => {}
            }
        }
        Ok(())
    }

    fn is_type(v: &Value, t: &str) -> bool {
        match t {
            "object" => v.is_object(),
            "array" => v.is_array(),
            "string" => v.is_string(),
            "integer" => v.is_i64() || v.is_u64() || v.as_f64().is_some_and(|f| f.fract() == 0.0),
            "number" => v.is_number(),
            "boolean" => v.is_boolean(),
            "null" => v.is_null(),
            _ => false,
        }
    }

    pub fn check(s: &Value, v: &Value, at: &str) -> Result<(), String> {
        supported(s)?;
        check_at(s, v, at)
    }

    fn check_at(s: &Value, v: &Value, at: &str) -> Result<(), String> {
        let bad = |why: String| Err(format!("{at} {why}"));
        if let Some(t) = s.get("type") {
            let ok = match t {
                Value::Array(a) => a.iter().any(|t| is_type(v, t.as_str().unwrap_or(""))),
                t => is_type(v, t.as_str().unwrap_or("")),
            };
            if !ok {
                return bad(format!("is not of type {t}"));
            }
        }
        if let Some(e) = s.get("enum").and_then(Value::as_array) {
            if !e.contains(v) {
                return bad("is not one of the allowed values".into());
            }
        }
        if let Some(c) = s.get("const") {
            if c != v {
                return bad(format!("is not {c}"));
            }
        }
        let count = |k: &str| s.get(k).and_then(Value::as_u64);
        if let Some(n) = v.as_f64() {
            if s.get("minimum")
                .and_then(Value::as_f64)
                .is_some_and(|m| n < m)
            {
                return bad(format!("is below {}", s["minimum"]));
            }
            if s.get("maximum")
                .and_then(Value::as_f64)
                .is_some_and(|m| n > m)
            {
                return bad(format!("is above {}", s["maximum"]));
            }
        }
        if let Some(text) = v.as_str() {
            let n = text.chars().count() as u64;
            if count("minLength").is_some_and(|m| n < m)
                || count("maxLength").is_some_and(|m| n > m)
            {
                return bad("has a length out of bounds".into());
            }
        }
        if let Some(a) = v.as_array() {
            let n = a.len() as u64;
            if count("minItems").is_some_and(|m| n < m) || count("maxItems").is_some_and(|m| n > m)
            {
                return bad("has a number of items out of bounds".into());
            }
            if let Some(items) = s.get("items") {
                for (i, x) in a.iter().enumerate() {
                    check_at(items, x, &format!("{at}[{i}]"))?;
                }
            }
        }
        if let Some(o) = v.as_object() {
            for r in s
                .get("required")
                .and_then(Value::as_array)
                .into_iter()
                .flatten()
            {
                if let Some(r) = r.as_str() {
                    if !o.contains_key(r) {
                        return bad(format!("has no {r}"));
                    }
                }
            }
            let props = s.get("properties").and_then(Value::as_object);
            for (k, x) in o {
                let at = format!("{at}.{k}");
                match (props.and_then(|p| p.get(k)), s.get("additionalProperties")) {
                    (Some(p), _) => check_at(p, x, &at)?,
                    (None, Some(Value::Bool(false))) => return Err(format!("{at} is not allowed")),
                    (None, Some(extra)) if extra.is_object() => check_at(extra, x, &at)?,
                    _ => {}
                }
            }
        }
        Ok(())
    }
}

#[cfg(test)]
#[path = "program_tests.rs"]
mod tests;
