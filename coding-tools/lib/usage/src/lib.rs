use pluxy_program::{Call, Error};
use serde_json::{json, Map, Value};
use std::collections::{BTreeMap, HashSet};
use std::io::{BufRead, Read};
use std::path::{Component, Path, PathBuf};

pub mod fields;

pub const KIND: &str = "pluxy/agent-usage/usage";
pub const SCHEMA: u64 = 1;
pub const SCHEMA_KEYED: u64 = 2;
pub const MAX_KEY: usize = 128;
pub const MAX_FILES: usize = 20_000;
pub const MAX_DEPTH: usize = 8;
pub const MAX_DOCUMENT: u64 = 16 << 20;
pub const MAX_LINE: u64 = 16 << 20;
pub const MAX_ROOTS: usize = 16;
pub const MAX_PATH: usize = 4096;
pub const MAX_MODEL: usize = 256;
pub const MAX_READ: usize = 2000;
pub const MAX_COUNT: u64 = (1 << 53) - 1;
const MAX_VISITS: usize = 200_000;
const PART_BUDGET: usize = 40 << 10;

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Tokens {
    pub input: u64,
    pub output: u64,
    pub cache_read: u64,
    pub cache_write: u64,
    pub reasoning: u64,
    pub total: u64,
    pub samples: u64,
}

pub const FIELDS: [&str; 7] = [
    "input",
    "output",
    "cache_read",
    "cache_write",
    "reasoning",
    "total",
    "samples",
];

impl Tokens {
    pub fn values(&self) -> [u64; 7] {
        [
            self.input,
            self.output,
            self.cache_read,
            self.cache_write,
            self.reasoning,
            self.total,
            self.samples,
        ]
    }

    pub fn from_values(v: [u64; 7]) -> Tokens {
        Tokens {
            input: v[0],
            output: v[1],
            cache_read: v[2],
            cache_write: v[3],
            reasoning: v[4],
            total: v[5],
            samples: v[6],
        }
    }

    pub fn add(&mut self, other: &Tokens) {
        let (a, b) = (self.values(), other.values());
        *self = Tokens::from_values(std::array::from_fn(|i| {
            a[i].saturating_add(b[i]).min(MAX_COUNT)
        }));
    }

    pub fn put(&self, o: &mut Map<String, Value>) {
        for (k, v) in FIELDS.iter().zip(self.values()) {
            o.insert((*k).into(), json!(v));
        }
    }

    pub fn to_json(&self) -> Value {
        let mut o = Map::new();
        self.put(&mut o);
        Value::Object(o)
    }

    pub fn from_json(v: &Value) -> Result<Tokens, String> {
        let mut out = [0u64; 7];
        for (i, k) in FIELDS.iter().enumerate() {
            out[i] = v[*k]
                .as_u64()
                .filter(|n| *n <= MAX_COUNT)
                .ok_or_else(|| format!("{k} is not a count"))?;
        }
        Ok(Tokens::from_values(out))
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Row {
    pub hour: i64,
    pub model: String,
    pub tokens: Tokens,
    pub key: Option<String>,
}

pub const MAX_HOUR: i64 = 32_503_680_000;

impl Row {
    pub fn to_json(&self) -> Value {
        let mut o = Map::new();
        o.insert("hour".into(), json!(self.hour));
        o.insert("model".into(), json!(self.model));
        self.tokens.put(&mut o);
        if let Some(key) = &self.key {
            o.insert("key".into(), json!(key));
        }
        Value::Object(o)
    }

    pub fn from_json(v: &Value) -> Result<Row, String> {
        let hour = v["hour"]
            .as_i64()
            .filter(|h| (0..=MAX_HOUR).contains(h) && h % 3600 == 0)
            .ok_or("hour is not the start of an hour")?;
        let model = v["model"]
            .as_str()
            .filter(|m| m.chars().count() <= MAX_MODEL)
            .ok_or("model is not a short string")?
            .to_string();
        let key = match v.get("key") {
            None => None,
            Some(k) => Some(
                k.as_str()
                    .filter(|k| !k.is_empty() && k.len() <= MAX_KEY)
                    .ok_or("key is not a short string")?
                    .to_string(),
            ),
        };
        Ok(Row {
            hour,
            model,
            tokens: Tokens::from_json(v)?,
            key,
        })
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Found {
    pub path: PathBuf,
    pub size: u64,
    pub mtime_ns: i64,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Entry {
    pub id: String,
    pub size: u64,
    pub mtime_ns: i64,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Listing {
    Itself,
    Parts(Vec<Entry>),
    Failed,
}

use pluxy_files::mtime_ns;

pub fn scan(
    roots: &[PathBuf],
    wanted: &dyn Fn(&Path) -> bool,
    cancelled: &dyn Fn() -> bool,
) -> Result<(Vec<Found>, bool), Error> {
    scan_within(roots, MAX_DEPTH, wanted, cancelled)
}

pub fn scan_within(
    roots: &[PathBuf],
    max_depth: usize,
    wanted: &dyn Fn(&Path) -> bool,
    cancelled: &dyn Fn() -> bool,
) -> Result<(Vec<Found>, bool), Error> {
    let mut found = Vec::new();
    let mut seen = HashSet::new();
    let mut visits = 0usize;
    let mut truncated = false;
    'roots: for root in roots {
        let mut stack = vec![(root.clone(), 0usize)];
        while let Some((dir, depth)) = stack.pop() {
            if cancelled() {
                return Err(Error::cancelled());
            }
            let Ok(entries) = std::fs::read_dir(&dir) else {
                continue;
            };
            for e in entries.flatten() {
                visits += 1;
                if visits > MAX_VISITS {
                    truncated = true;
                    break 'roots;
                }
                let path = e.path();
                let Ok(m) = std::fs::symlink_metadata(&path) else {
                    continue;
                };
                if m.is_dir() && depth < max_depth.min(MAX_DEPTH) {
                    stack.push((path, depth + 1));
                } else if m.is_file() && wanted(&path) && seen.insert(path.clone()) {
                    found.push(Found {
                        path,
                        size: m.len(),
                        mtime_ns: mtime_ns(&m),
                    });
                }
            }
        }
    }
    found.sort_by(|a, b| b.mtime_ns.cmp(&a.mtime_ns).then(a.path.cmp(&b.path)));
    if found.len() > MAX_FILES {
        found.truncate(MAX_FILES);
        truncated = true;
    }
    Ok((found, truncated))
}

pub fn locate(roots: &[PathBuf], id: &str, wanted: &dyn Fn(&Path) -> bool) -> Option<PathBuf> {
    let path = Path::new(id);
    if !path.is_absolute()
        || id.len() > MAX_PATH
        || path
            .components()
            .any(|c| matches!(c, Component::ParentDir | Component::CurDir))
    {
        return None;
    }
    let root = roots.iter().find(|r| path.starts_with(r))?;
    let rest: Vec<_> = path.strip_prefix(root).ok()?.components().collect();
    if rest.is_empty() || rest.len() > MAX_DEPTH + 1 {
        return None;
    }
    let mut at = root.clone();
    for (i, c) in rest.iter().enumerate() {
        at.push(c);
        let m = std::fs::symlink_metadata(&at).ok()?;
        let last = i + 1 == rest.len();
        if m.file_type().is_symlink() || (last && !m.is_file()) || (!last && !m.is_dir()) {
            return None;
        }
    }
    wanted(&at).then_some(at)
}

pub fn open_file(path: &Path) -> Result<(std::fs::File, u64, i64), String> {
    let f = pluxy_files::open_regular(path).map_err(|e| {
        if std::fs::symlink_metadata(path).is_ok_and(|m| !m.is_file()) {
            "not a regular file".to_string()
        } else {
            e.to_string()
        }
    })?;
    let m = f.metadata().map_err(|e| e.to_string())?;
    Ok((f, m.len(), mtime_ns(&m)))
}

pub fn read_file(path: &Path) -> Result<(Vec<u8>, u64, i64), String> {
    let (f, size, mtime) = open_file(path)?;
    if size > MAX_DOCUMENT {
        return Err(format!("larger than {MAX_DOCUMENT} bytes"));
    }
    let mut bytes = Vec::with_capacity(size as usize);
    f.take(MAX_DOCUMENT + 1)
        .read_to_end(&mut bytes)
        .map_err(|e| e.to_string())?;
    if bytes.len() as u64 > MAX_DOCUMENT {
        return Err(format!("larger than {MAX_DOCUMENT} bytes"));
    }
    Ok((bytes, size, mtime))
}

pub struct LineReader<'a> {
    reader: Box<dyn BufRead + 'a>,
    line: Vec<u8>,
    skipped: u64,
}

impl<'a> LineReader<'a> {
    pub fn new(reader: impl BufRead + 'a) -> LineReader<'a> {
        LineReader {
            reader: Box::new(reader),
            line: Vec::new(),
            skipped: 0,
        }
    }

    pub fn next_line(&mut self) -> Result<Option<&[u8]>, Error> {
        let io = |e: std::io::Error| Error::internal(e.to_string());
        loop {
            self.line.clear();
            let n = (&mut self.reader)
                .take(MAX_LINE + 1)
                .read_until(b'\n', &mut self.line)
                .map_err(io)?;
            if n == 0 {
                return Ok(None);
            }
            if self.line.last() == Some(&b'\n') {
                self.line.pop();
                return Ok(Some(&self.line));
            }
            if self.line.len() as u64 <= MAX_LINE {
                return Ok(Some(&self.line));
            }
            loop {
                let chunk = self.reader.fill_buf().map_err(io)?;
                let end = chunk.iter().position(|b| *b == b'\n');
                let used = end.map_or(chunk.len(), |i| i + 1);
                self.reader.consume(used);
                if end.is_some() || used == 0 {
                    break;
                }
            }
            self.skipped += 1;
        }
    }

    pub fn skipped(&self) -> u64 {
        self.skipped
    }
}

pub trait Parser: Send + Sync {
    fn label(&self) -> &str;
    fn default_roots(&self, home: &Path) -> Vec<PathBuf>;
    fn max_depth(&self) -> usize {
        MAX_DEPTH
    }
    fn wanted(&self, path: &Path) -> bool;
    fn file_id(&self, path: &Path) -> Option<String> {
        path.to_str().map(String::from)
    }
    fn file_id_under(&self, _root: &Path, path: &Path) -> Option<String> {
        self.file_id(path)
    }
    fn locate(&self, roots: &[PathBuf], id: &str) -> Option<PathBuf> {
        locate(roots, id, &|p| self.wanted(p))
    }
    fn entries(&self, _root: &Path, _found: &Found) -> Listing {
        Listing::Itself
    }
    fn read_entry(
        &self,
        _roots: &[PathBuf],
        _id: &str,
        _sink: &mut Sink,
    ) -> Option<Result<(), Error>> {
        None
    }
    fn parse(&self, bytes: &[u8], sink: &mut Sink) -> Result<(), Error> {
        self.parse_lines(&mut LineReader::new(bytes), sink)
    }
    fn streamed(&self) -> bool {
        false
    }
    fn parse_lines(&self, _lines: &mut LineReader, _sink: &mut Sink) -> Result<(), Error> {
        Err(Error::unsupported("the parser reads no lines"))
    }
}

pub struct Sink<'a> {
    call: &'a Call,
    file: &'a str,
    size: u64,
    mtime_ns: i64,
    part: u64,
    rows: BTreeMap<(i64, String), Tokens>,
    events: Vec<Row>,
    bytes: usize,
}

const ROW_SIZE: usize = 220;

impl<'a> Sink<'a> {
    pub fn new(call: &'a Call, file: &'a str, size: u64, mtime_ns: i64) -> Sink<'a> {
        Sink {
            call,
            file,
            size,
            mtime_ns,
            part: 0,
            rows: BTreeMap::new(),
            events: Vec::new(),
            bytes: 0,
        }
    }

    pub fn row(&mut self, time: i64, model: &str, tokens: &Tokens) -> Result<(), Error> {
        let hour = time.div_euclid(3600) * 3600;
        if !(0..=MAX_HOUR).contains(&hour) {
            return Ok(());
        }
        let model: String = model.chars().take(MAX_MODEL).collect();
        let key = (hour, model);
        if !self.rows.contains_key(&key) {
            self.bytes += ROW_SIZE + json!(key.1).to_string().len();
        }
        self.rows.entry(key).or_default().add(tokens);
        if self.bytes >= PART_BUDGET {
            self.send(false)?;
        }
        Ok(())
    }

    pub fn event(
        &mut self,
        time: i64,
        model: &str,
        key: &str,
        tokens: &Tokens,
    ) -> Result<(), Error> {
        let hour = time.div_euclid(3600) * 3600;
        if !(0..=MAX_HOUR).contains(&hour) {
            return Ok(());
        }
        if key.is_empty() || key.len() > MAX_KEY {
            return Err(Error::internal("an event's key is empty or too long"));
        }
        let model: String = model.chars().take(MAX_MODEL).collect();
        self.bytes += ROW_SIZE + json!(model).to_string().len() + json!(key).to_string().len();
        self.events.push(Row {
            hour,
            model,
            tokens: *tokens,
            key: Some(key.to_string()),
        });
        if self.bytes >= PART_BUDGET {
            self.send(false)?;
        }
        Ok(())
    }

    pub fn revise(&mut self, size: u64, mtime_ns: i64) -> Result<(), Error> {
        if self.part > 0 {
            return Err(Error::internal("a revision set after a part was sent"));
        }
        self.size = size;
        self.mtime_ns = mtime_ns;
        Ok(())
    }

    pub fn end_part(&mut self) -> Result<(), Error> {
        if self.rows.is_empty() && self.events.is_empty() {
            return Ok(());
        }
        self.send(false)
    }

    pub fn cancelled(&self) -> bool {
        self.call.cancelled()
    }

    pub fn parts(&self) -> u64 {
        self.part
    }

    fn send(&mut self, last: bool) -> Result<(), Error> {
        self.call.check()?;
        let rows: Vec<Value> = std::mem::take(&mut self.rows)
            .into_iter()
            .map(|((hour, model), tokens)| Row {
                hour,
                model,
                tokens,
                key: None,
            })
            .chain(std::mem::take(&mut self.events))
            .map(|row| row.to_json())
            .collect();
        self.bytes = 0;
        let batch = json!({"file": self.file, "size": self.size, "mtime_ns": self.mtime_ns,
            "part": self.part, "last": last, "rows": rows});
        self.call.batch(batch)?;
        self.part += 1;
        Ok(())
    }

    fn finish(mut self) -> Result<(), Error> {
        self.send(true)
    }
}

fn roots(input: &Value, parser: &dyn Parser) -> Result<Vec<PathBuf>, Error> {
    match input.get("roots") {
        None | Some(Value::Null) => Ok(std::env::var_os("HOME")
            .map(|h| parser.default_roots(Path::new(&h)))
            .unwrap_or_default()),
        Some(Value::Array(a)) if a.len() <= MAX_ROOTS => a
            .iter()
            .map(|r| {
                r.as_str()
                    .filter(|s| s.len() <= MAX_PATH && Path::new(s).is_absolute())
                    .map(PathBuf::from)
                    .ok_or_else(|| Error::invalid_request("a root is not a full path"))
            })
            .collect(),
        _ => Err(Error::invalid_request("roots is not a short list of paths")),
    }
}

fn chunked(call: &Call, key: &str, items: Vec<Value>) -> Result<(), Error> {
    let mut chunk = Vec::new();
    let mut bytes = 0;
    for item in items {
        let n = item.to_string().len() + 1;
        if !chunk.is_empty() && bytes + n > PART_BUDGET {
            call.batch(json!({key: std::mem::take(&mut chunk)}))?;
            bytes = 0;
        }
        bytes += n;
        chunk.push(item);
    }
    if !chunk.is_empty() {
        call.batch(json!({key: chunk}))?;
    }
    Ok(())
}

fn finished(parsed: Result<(), Error>, sink: Sink) -> Result<Result<(), String>, Error> {
    match parsed {
        Ok(()) => Ok(sink.finish().map_err(|e| e.message)),
        Err(e) if e.code == "cancelled" => Err(e),
        Err(e) => Ok(Err(e.message)),
    }
}

pub fn produce(call: &Call, parser: &dyn Parser) -> Result<Value, Error> {
    if call.job.is_none() {
        return Err(Error::invalid_request("this operation runs only as a job"));
    }
    let input = &call.input;
    let roots = roots(input, parser)?;
    let shown: Vec<String> = roots
        .iter()
        .map(|r| r.to_string_lossy().into_owned())
        .collect();
    match input["mode"].as_str() {
        Some("files") => {
            let wanted = |p: &Path| parser.wanted(p);
            let (found, mut truncated) =
                scan_within(&roots, parser.max_depth(), &wanted, &|| call.cancelled())?;
            let mut entries = Vec::new();
            let mut parts: BTreeMap<String, Entry> = BTreeMap::new();
            for f in &found {
                if call.cancelled() {
                    return Err(Error::cancelled());
                }
                let Some(root) = roots.iter().find(|r| f.path.starts_with(r)) else {
                    continue;
                };
                let listing = parser.entries(root, f);
                if listing == Listing::Failed {
                    truncated = true;
                }
                match listing {
                    Listing::Itself | Listing::Failed => {
                        entries.extend(parser.file_id_under(root, &f.path).map(|id| Entry {
                            id,
                            size: f.size,
                            mtime_ns: f.mtime_ns,
                        }))
                    }
                    Listing::Parts(list) => {
                        for e in list {
                            if e.id.is_empty() || e.id.len() > MAX_PATH {
                                truncated = true;
                                continue;
                            }
                            match parts.get(&e.id) {
                                Some(o) if (o.mtime_ns, o.size) >= (e.mtime_ns, e.size) => {}
                                _ => {
                                    parts.insert(e.id.clone(), e);
                                }
                            }
                        }
                    }
                }
            }
            entries.extend(parts.into_values());
            entries.sort_by_key(|e| std::cmp::Reverse(e.mtime_ns));
            if entries.len() > MAX_FILES {
                entries.truncate(MAX_FILES);
                truncated = true;
            }
            let items: Vec<Value> = entries
                .into_iter()
                .map(|e| json!({"file": e.id, "size": e.size, "mtime_ns": e.mtime_ns}))
                .collect();
            let count = items.len();
            chunked(call, "files", items)?;
            Ok(
                json!({"label": parser.label(), "roots": shown, "count": count,
                "truncated": truncated}),
            )
        }
        Some("read") => {
            let files = input["files"]
                .as_array()
                .filter(|a| a.len() <= MAX_READ)
                .ok_or_else(|| Error::invalid_request("files is not a list of file IDs"))?;
            let (mut read, mut failed) = (0u64, 0u64);
            let mut done = HashSet::new();
            for id in files {
                call.check()?;
                let id = id
                    .as_str()
                    .filter(|s| !s.is_empty() && s.len() <= MAX_PATH)
                    .ok_or_else(|| Error::invalid_request("a file ID is not a short string"))?;
                if !done.insert(id) {
                    continue;
                }
                let mut entry = Sink::new(call, id, 0, 0);
                let outcome = match parser.read_entry(&roots, id, &mut entry) {
                    Some(parsed) => finished(parsed, entry)?,
                    None => match parser.locate(&roots, id) {
                        None => Err("not one of this source's files".to_string()),
                        Some(path) if parser.streamed() => match open_file(&path) {
                            Ok((file, size, mtime)) => {
                                let mut sink = Sink::new(call, id, size, mtime);
                                let reader = std::io::BufReader::new(file.take(size));
                                let parsed =
                                    parser.parse_lines(&mut LineReader::new(reader), &mut sink);
                                finished(parsed, sink)?
                            }
                            Err(e) => Err(e),
                        },
                        Some(path) => match read_file(&path) {
                            Ok((bytes, size, mtime)) => {
                                let mut sink = Sink::new(call, id, size, mtime);
                                let parsed = parser.parse(&bytes, &mut sink);
                                finished(parsed, sink)?
                            }
                            Err(e) => Err(e),
                        },
                    },
                };
                call.check()?;
                match outcome {
                    Ok(()) => read += 1,
                    Err(e) => {
                        failed += 1;
                        let e: String = e.chars().take(512).collect();
                        call.batch(json!({"file": id, "error": e}))?;
                    }
                }
            }
            Ok(json!({"read": read, "failed": failed}))
        }
        _ => Err(Error::invalid_request(
            "mode is neither \"files\" nor \"read\"",
        )),
    }
}

#[cfg(test)]
mod tests;
