use serde_json::{json, Map, Value};
use std::collections::HashMap;
use std::io::{self, Read, Write};
use std::path::Path;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{mpsc, Arc, Condvar, Mutex};
use std::thread::JoinHandle;
use std::time::Duration;

pub mod environment;

pub const CONTRACT: i64 = 0;
pub const MAX_FRAME: usize = 1 << 20;
pub const MAX_INBOUND: usize = 64 << 20;
pub const MAX_BATCH: usize = 48 << 10;
pub const APPEND_BYTES: usize = 783_000;

fn invalid(message: impl Into<String>) -> io::Error {
    io::Error::new(io::ErrorKind::InvalidData, message.into())
}

pub fn read_frame(r: &mut impl Read) -> io::Result<Option<Value>> {
    let mut len = [0u8; 4];
    let mut got = 0;
    while got < len.len() {
        match r.read(&mut len[got..]) {
            Ok(0) if got == 0 => return Ok(None),
            Ok(0) => return Err(invalid("the input ended inside a frame's length")),
            Ok(n) => got += n,
            Err(e) if e.kind() == io::ErrorKind::Interrupted => {}
            Err(e) => return Err(e),
        }
    }
    let n = u32::from_be_bytes(len) as usize;
    if n > MAX_INBOUND {
        return Err(invalid(format!(
            "a frame of {n} bytes is larger than 64 MiB"
        )));
    }
    let mut buf = vec![0; n];
    r.read_exact(&mut buf)?;
    serde_json::from_slice(&buf)
        .map(Some)
        .map_err(|e| invalid(format!("a frame is not JSON: {e}")))
}

pub fn write_frame(w: &mut impl Write, v: &Value, max: usize) -> io::Result<()> {
    let bytes = serde_json::to_vec(v).map_err(|e| invalid(e.to_string()))?;
    if bytes.len() > max {
        return Err(io::Error::new(
            io::ErrorKind::InvalidInput,
            format!("a frame of {} bytes is larger than {max}", bytes.len()),
        ));
    }
    let mut frame = Vec::with_capacity(4 + bytes.len());
    frame.extend_from_slice(&(bytes.len() as u32).to_be_bytes());
    frame.extend_from_slice(&bytes);
    w.write_all(&frame)?;
    w.flush()
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Error {
    pub code: String,
    pub message: String,
}

impl Error {
    pub fn new(code: &str, message: impl Into<String>) -> Error {
        Error {
            code: code.into(),
            message: message.into(),
        }
    }
    pub fn invalid_request(message: impl Into<String>) -> Error {
        Error::new("invalid_request", message)
    }
    pub fn unsupported(message: impl Into<String>) -> Error {
        Error::new("unsupported", message)
    }
    pub fn not_found(message: impl Into<String>) -> Error {
        Error::new("not_found", message)
    }
    pub fn unavailable(message: impl Into<String>) -> Error {
        Error::new("unavailable", message)
    }
    pub fn internal(message: impl Into<String>) -> Error {
        Error::new("internal", message)
    }
    pub fn cancelled() -> Error {
        Error::new("cancelled", "the call was cancelled")
    }

    fn to_json(&self) -> Value {
        json!({"code": self.code, "message": self.message})
    }

    fn from_json(v: &Value) -> Error {
        Error::new(
            v["code"].as_str().unwrap_or("internal"),
            v["message"].as_str().unwrap_or_default(),
        )
    }
}

impl std::fmt::Display for Error {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}: {}", self.code, self.message)
    }
}

impl std::error::Error for Error {}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Identity {
    pub id: String,
    pub sha256: String,
}

impl Identity {
    pub fn from_env() -> Result<Identity, String> {
        let var = |name: &str| {
            std::env::var(name)
                .ok()
                .filter(|v| !v.is_empty())
                .ok_or_else(|| format!("{name} is not set: start this program from pluxy's app"))
        };
        let versions = var("PLUXY_APP_CONTRACT_VERSIONS")?;
        if !versions
            .split(',')
            .any(|v| v.trim().parse::<i64>() == Ok(CONTRACT))
        {
            return Err(format!(
                "the app speaks contract versions {versions}, this program {CONTRACT}"
            ));
        }
        if let Some(env) = std::env::var_os("PLUXY_ENVIRONMENT").filter(|v| !v.is_empty()) {
            let env = env
                .to_str()
                .ok_or("PLUXY_ENVIRONMENT is not UTF-8: start this program from pluxy's app")?;
            let account = std::env::var_os("PLUXY_ENVIRONMENT_ACCOUNT")
                .filter(|v| !v.is_empty())
                .ok_or(
                    "PLUXY_ENVIRONMENT_ACCOUNT is not set: start this program from pluxy's app",
                )?;
            let account = account.to_str().ok_or(
                "PLUXY_ENVIRONMENT_ACCOUNT is not UTF-8: start this program from pluxy's app",
            )?;
            environment::check(env, account)?;
        }
        Ok(Identity {
            id: var("PLUXY_EXTENSION_ID")?,
            sha256: var("PLUXY_APP_ARTIFACT_SHA256")?,
        })
    }
}

#[derive(Clone, Debug, PartialEq)]
pub struct Description {
    pub operations: Vec<Value>,
    pub state: Value,
}

impl Description {
    pub fn from_manifest(bytes: &[u8]) -> Result<Description, String> {
        let m: Value =
            serde_json::from_slice(bytes).map_err(|e| format!("the manifest is not JSON: {e}"))?;
        let operations = m["app"]["operations"]
            .as_array()
            .ok_or("the manifest declares no app operations")?
            .iter()
            .map(|o| json!({"id": o["id"], "description": o["description"]}))
            .collect();
        let state = m["app"]["state"].clone();
        if !state.is_object() {
            return Err("the manifest declares no app state".into());
        }
        Ok(Description { operations, state })
    }

    pub fn from_package() -> Result<Description, String> {
        let path = Path::new("pluxy-extension.json");
        let bytes = std::fs::read(path).map_err(|e| format!("{}: {e}", path.display()))?;
        Description::from_manifest(&bytes)
    }
}

pub trait Handler: Send + Sync + 'static {
    fn call(&self, call: &Call) -> Result<Value, Error>;

    fn reconcile(
        &self,
        _call: &Call,
        _unknown: &[Value],
        _journals: &[Value],
    ) -> Result<(), Error> {
        Ok(())
    }
}

struct Shared {
    out: Mutex<Box<dyn Write + Send>>,
    waiting: Mutex<HashMap<String, mpsc::Sender<Result<Value, Error>>>>,
    next: AtomicU64,
}

impl Shared {
    fn send(&self, v: &Value) -> io::Result<()> {
        write_frame(&mut *self.out.lock().unwrap(), v, MAX_FRAME)
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Job {
    pub id: String,
    pub kind: String,
    pub window: u64,
}

impl Job {
    fn from_frame(v: &Value) -> Option<Job> {
        Some(Job {
            id: v["id"].as_str()?.to_string(),
            kind: v["kind"].as_str()?.to_string(),
            window: v["window"].as_u64()?,
        })
    }
}

#[derive(Default)]
struct Acks {
    acked: Mutex<u64>,
    changed: Condvar,
}

impl Acks {
    fn ack(&self, seq: u64) {
        let mut a = self.acked.lock().unwrap();
        if seq > *a {
            *a = seq;
        }
        self.changed.notify_all();
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SaveOutcome {
    Saved { size: u64 },
    Cancelled,
}

pub fn base64(bytes: &[u8]) -> String {
    const ALPHABET: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity(bytes.len().div_ceil(3) * 4);
    for group in bytes.chunks(3) {
        let n = group
            .iter()
            .enumerate()
            .fold(0u32, |n, (i, b)| n | (*b as u32) << (16 - 8 * i));
        for i in 0..4 {
            out.push(if i <= group.len() {
                ALPHABET[(n >> (18 - 6 * i) & 63) as usize] as char
            } else {
                '='
            });
        }
    }
    out
}

pub struct Call {
    pub id: String,
    pub op: String,
    pub input: Value,
    pub chain: Vec<Value>,
    pub secrets: Map<String, Value>,
    pub job: Option<Job>,
    cancelled: Arc<AtomicBool>,
    shared: Arc<Shared>,
    acks: Arc<Acks>,
    sent: AtomicU64,
}

impl Call {
    pub fn cancelled(&self) -> bool {
        self.cancelled.load(Ordering::SeqCst)
    }

    pub fn check(&self) -> Result<(), Error> {
        if self.cancelled() {
            Err(Error::cancelled())
        } else {
            Ok(())
        }
    }

    pub fn progress(&self, value: Value) -> io::Result<()> {
        self.shared
            .send(&json!({"type": "progress", "id": self.id, "value": value}))
    }

    pub fn call(&self, package: &str, op: &str, input: Value) -> Result<Value, Error> {
        self.check()?;
        let id = format!("o-{}", self.shared.next.fetch_add(1, Ordering::SeqCst));
        let frame = json!({"type": "call", "id": id, "for": self.id, "package": package, "op": op, "input": input});
        self.ask(id, frame, true)
    }

    pub fn jobs(&self, op: &str, input: Value) -> Result<Value, Error> {
        self.check()?;
        let id = format!("q-{}", self.shared.next.fetch_add(1, Ordering::SeqCst));
        let frame = json!({"type": "jobs", "id": id, "for": self.id, "op": op, "input": input});
        self.ask(id, frame, false)
    }

    pub fn batch(&self, value: Value) -> Result<u64, Error> {
        let job = self
            .job
            .as_ref()
            .ok_or_else(|| Error::invalid_request("this call runs no job"))?;
        let size = serde_json::to_vec(&value).map_or(usize::MAX, |b| b.len());
        if size > MAX_BATCH {
            return Err(Error::invalid_request(format!(
                "a batch of {size} bytes is larger than {MAX_BATCH}"
            )));
        }
        let seq = self.sent.load(Ordering::SeqCst) + 1;
        let mut acked = self.acks.acked.lock().unwrap();
        while (seq - 1).saturating_sub(*acked) >= job.window {
            self.check()?;
            acked = self
                .acks
                .changed
                .wait_timeout(acked, Duration::from_millis(100))
                .unwrap()
                .0;
        }
        drop(acked);
        self.check()?;
        self.shared
            .send(&json!({"type": "progress", "id": self.id, "value": value}))
            .map_err(|e| Error::unavailable(format!("could not send a batch: {e}")))?;
        self.sent.store(seq, Ordering::SeqCst);
        Ok(seq)
    }

    pub fn acked(&self) -> u64 {
        *self.acks.acked.lock().unwrap()
    }

    pub fn save_file(&self, name: &str, bytes: &[u8]) -> Result<SaveOutcome, Error> {
        let mut offset = 0usize;
        for part in bytes.chunks(APPEND_BYTES) {
            let answer = self.files("append", json!({"offset": offset, "data": base64(part)}))?;
            offset += part.len();
            if answer["size"].as_u64() != Some(offset as u64) {
                return Err(Error::internal(
                    "the host's count of the bytes so far is not what was sent",
                ));
            }
        }
        let answer = self.files("save", json!({"name": name}))?;
        match (answer["outcome"].as_str(), answer["size"].as_u64()) {
            (Some("saved"), Some(size)) => Ok(SaveOutcome::Saved { size }),
            (Some("cancelled"), _) => Ok(SaveOutcome::Cancelled),
            _ => Err(Error::internal(
                "the host's answer to a save is not an outcome",
            )),
        }
    }

    fn files(&self, op: &str, input: Value) -> Result<Value, Error> {
        self.check()?;
        let id = format!("f-{}", self.shared.next.fetch_add(1, Ordering::SeqCst));
        let frame = json!({"type": "files", "id": id, "for": self.id, "op": op, "input": input});
        self.ask(id, frame, true)
    }

    pub fn vault(&self, op: &str, fields: Map<String, Value>) -> Result<Value, Error> {
        let id = format!("v-{}", self.shared.next.fetch_add(1, Ordering::SeqCst));
        let mut frame = fields;
        frame.insert("type".into(), json!("vault"));
        frame.insert("id".into(), json!(id));
        frame.insert("for".into(), json!(self.id));
        frame.insert("op".into(), json!(op));
        self.ask(id, Value::Object(frame), false)
    }

    pub fn spawn(&self) -> Result<Value, Error> {
        self.check()?;
        let id = format!("s-{}", self.shared.next.fetch_add(1, Ordering::SeqCst));
        let frame = json!({"type": "spawn", "id": id, "for": self.id});
        self.ask(id, frame, true)
    }

    pub fn runtime(&self, op: &str, runtime: Option<&str>) -> Result<Value, Error> {
        let id = format!("u-{}", self.shared.next.fetch_add(1, Ordering::SeqCst));
        let mut frame = json!({"type": "runtime", "id": id, "for": self.id, "op": op});
        if let Some(r) = runtime {
            frame["runtime"] = json!(r);
        }
        self.ask(id, frame, false)
    }

    fn ask(&self, id: String, frame: Value, cancellable: bool) -> Result<Value, Error> {
        let (tx, rx) = mpsc::channel();
        self.shared.waiting.lock().unwrap().insert(id.clone(), tx);
        if let Err(e) = self.shared.send(&frame) {
            self.shared.waiting.lock().unwrap().remove(&id);
            return Err(Error::unavailable(format!("could not ask the host: {e}")));
        }
        let mut told = false;
        loop {
            match rx.recv_timeout(Duration::from_millis(100)) {
                Ok(answer) => return answer,
                Err(mpsc::RecvTimeoutError::Disconnected) => {
                    return Err(Error::unavailable("the host went away"))
                }
                Err(mpsc::RecvTimeoutError::Timeout) => {
                    if cancellable && !told && self.cancelled() {
                        told = true;
                        let _ = self.shared.send(&json!({"type": "cancel", "id": id}));
                    }
                }
            }
        }
    }
}

pub fn run(handler: impl Handler) -> io::Result<()> {
    let identity = Identity::from_env().map_err(invalid)?;
    let description = Description::from_package().map_err(invalid)?;
    serve(
        io::stdin().lock(),
        io::stdout(),
        &identity,
        description,
        Arc::new(handler),
    )
}

pub fn serve(
    mut input: impl Read,
    output: impl Write + Send + 'static,
    identity: &Identity,
    description: Description,
    handler: Arc<dyn Handler>,
) -> io::Result<()> {
    let shared = Arc::new(Shared {
        out: Mutex::new(Box::new(output)),
        waiting: Mutex::new(HashMap::new()),
        next: AtomicU64::new(1),
    });
    shared.send(&json!({
        "type": "hello", "contract": "app", "versions": [CONTRACT],
        "id": identity.id, "sha256": identity.sha256,
    }))?;
    let description = Arc::new(description);
    type Running = (Arc<AtomicBool>, Arc<Acks>, JoinHandle<()>);
    let mut calls: HashMap<String, Running> = HashMap::new();
    let result = loop {
        let done: Vec<String> = calls
            .iter()
            .filter(|(_, (_, _, h))| h.is_finished())
            .map(|(id, _)| id.clone())
            .collect();
        for id in done {
            if let Some((_, _, h)) = calls.remove(&id) {
                let _ = h.join();
            }
        }
        let frame = match read_frame(&mut input) {
            Ok(Some(f)) => f,
            Ok(None) => break Ok(()),
            Err(e) => break Err(e),
        };
        let id = frame["id"].as_str().unwrap_or_default().to_string();
        match frame["type"].as_str() {
            Some("call") if !id.is_empty() && !calls.contains_key(&id) => {
                let flag = Arc::new(AtomicBool::new(false));
                let acks = Arc::new(Acks::default());
                let call = Call {
                    id: id.clone(),
                    op: frame["op"].as_str().unwrap_or_default().to_string(),
                    input: frame["input"].clone(),
                    chain: frame["chain"].as_array().cloned().unwrap_or_default(),
                    secrets: frame["secrets"].as_object().cloned().unwrap_or_default(),
                    job: Job::from_frame(&frame["job"]),
                    cancelled: Arc::clone(&flag),
                    shared: Arc::clone(&shared),
                    acks: Arc::clone(&acks),
                    sent: AtomicU64::new(0),
                };
                let (handler, description) = (Arc::clone(&handler), Arc::clone(&description));
                let spawned = std::thread::Builder::new()
                    .name(format!("call {id}"))
                    .spawn(move || answer(&*handler, &description, call, &frame));
                match spawned {
                    Ok(h) => calls.insert(id, (flag, acks, h)),
                    Err(e) => break Err(e),
                };
            }
            Some("cancel") => {
                if let Some((flag, acks, _)) = calls.get(&id) {
                    flag.store(true, Ordering::SeqCst);
                    acks.changed.notify_all();
                }
            }
            Some("ack") => {
                if let (Some((_, acks, _)), Some(seq)) = (calls.get(&id), frame["seq"].as_u64()) {
                    acks.ack(seq);
                }
            }
            Some("result") | Some("error") => {
                if let Some(tx) = shared.waiting.lock().unwrap().remove(&id) {
                    let _ = tx.send(if frame["type"] == "result" {
                        Ok(frame["output"].clone())
                    } else {
                        Err(Error::from_json(&frame["error"]))
                    });
                }
            }
            _ => {}
        }
    };
    for (flag, acks, _) in calls.values() {
        flag.store(true, Ordering::SeqCst);
        acks.changed.notify_all();
    }
    shared.waiting.lock().unwrap().clear();
    for (_, (_, _, h)) in calls {
        let _ = h.join();
    }
    result
}

fn answer(handler: &dyn Handler, description: &Description, call: Call, frame: &Value) {
    let reply = if call.op == "describe" {
        let none = Vec::new();
        let unknown = frame["unknown"].as_array().unwrap_or(&none);
        let journals = frame["journals"].as_array().unwrap_or(&none);
        handler
            .reconcile(&call, unknown, journals)
            .map(|_| json!({"type": "result", "id": call.id, "operations": description.operations, "state": description.state}))
    } else {
        handler
            .call(&call)
            .map(|output| json!({"type": "result", "id": call.id, "output": output}))
    };
    let reply =
        reply.unwrap_or_else(|e| json!({"type": "error", "id": call.id, "error": e.to_json()}));
    if let Err(e) = call.shared.send(&reply) {
        if e.kind() == io::ErrorKind::InvalidInput {
            let e = Error::internal("the answer is larger than a frame may be (1 MiB)");
            let _ = call
                .shared
                .send(&json!({"type": "error", "id": call.id, "error": e.to_json()}));
        }
    }
}

#[cfg(test)]
mod tests;
