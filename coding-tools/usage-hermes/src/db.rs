use crate::hash;
use pluxy_program::Error;
use pluxy_sqlite_ro::{open_read_only, Db};
use pluxy_usage::fields::clean_model;
use pluxy_usage::{Sink, Tokens, MAX_COUNT};
use rusqlite::Connection;
use std::collections::{BTreeMap, HashMap};
use std::path::{Path, PathBuf};
use std::sync::Mutex;

const COUNTERS: [&str; 6] = [
    "input_tokens",
    "output_tokens",
    "cache_read_tokens",
    "cache_write_tokens",
    "reasoning_tokens",
    "api_call_count",
];
const SESSION_TIMES: [&str; 3] = ["last_activity_at", "ended_at", "started_at"];

pub trait Out {
    fn row(&mut self, time: i64, model: &str, tokens: &Tokens) -> Result<(), Error>;
    fn revise(&mut self, size: u64, mtime_ns: i64) -> Result<(), Error>;
}

impl Out for Sink<'_> {
    fn row(&mut self, time: i64, model: &str, tokens: &Tokens) -> Result<(), Error> {
        Sink::row(self, time, model, tokens)
    }

    fn revise(&mut self, size: u64, mtime_ns: i64) -> Result<(), Error> {
        Sink::revise(self, size, mtime_ns)
    }
}

#[derive(Debug, PartialEq, Eq)]
pub struct Session {
    pub id: String,
    pub size: u64,
    pub mtime_ns: i64,
}

struct Open {
    db: Db,
    by_hash: Option<HashMap<String, String>>,
}

#[derive(Default)]
pub struct Cache(Mutex<HashMap<PathBuf, Open>>);

impl Cache {
    fn with<T>(&self, path: &Path, f: impl FnOnce(&mut Open) -> T) -> Result<T, String> {
        let mut open = self.0.lock().unwrap_or_else(|e| e.into_inner());
        if !open.contains_key(path) {
            let db = open_read_only(path).map_err(|e| e.to_string())?;
            open.insert(path.to_path_buf(), Open { db, by_hash: None });
        }
        let o = open.get_mut(path).ok_or("no database")?;
        Ok(f(o))
    }

    pub fn sessions(&self, path: &Path) -> Result<Vec<Session>, String> {
        self.with(path, |o| sessions(&o.db, None))?
    }

    pub fn find(&self, path: &Path, wanted: &str) -> Result<Option<Session>, String> {
        self.with(path, |o| {
            if o.by_hash.is_none() {
                o.by_hash = Some(session_ids(&o.db)?);
            }
            let Some(id) = o.by_hash.as_ref().and_then(|m| m.get(wanted)) else {
                return Ok(None);
            };
            Ok(sessions(&o.db, Some(id))?.into_iter().next())
        })?
    }

    pub fn read_session(&self, path: &Path, session: &str, out: &mut dyn Out) -> Result<(), Error> {
        self.with(path, |o| read_session(&o.db, session, out))
            .map_err(Error::internal)?
    }
}

struct Schema {
    sessions: Vec<String>,
    by_model: Vec<String>,
}

impl Schema {
    fn read(c: &Connection) -> Result<Schema, String> {
        let columns = |table: &str| -> Result<Vec<String>, String> {
            let mut st = c
                .prepare("SELECT name FROM pragma_table_info(?1)")
                .map_err(|e| e.to_string())?;
            let names = st
                .query_map([table], |r| r.get::<_, String>(0))
                .map_err(|e| e.to_string())?;
            names.collect::<Result<_, _>>().map_err(|e| e.to_string())
        };
        let schema = Schema {
            sessions: columns("sessions")?,
            by_model: columns("session_model_usage")?,
        };
        if !["id", "started_at"]
            .iter()
            .all(|c| schema.sessions.iter().any(|s| s == c))
        {
            return Err("not a Hermes Agent state database".into());
        }
        Ok(schema)
    }

    fn has_by_model(&self) -> bool {
        ["session_id", "model", "last_seen"]
            .iter()
            .all(|c| self.by_model.iter().any(|s| s == c))
    }

    fn of(columns: &[String], alias: &str, name: &str) -> String {
        if columns.iter().any(|c| c == name) {
            format!("coalesce({alias}.{name}, 0)")
        } else {
            "0".into()
        }
    }

    fn session(&self, name: &str) -> String {
        Schema::of(&self.sessions, "s", name)
    }

    fn model_row(&self, name: &str) -> String {
        Schema::of(&self.by_model, "u", name)
    }

    fn counters(&self, of: impl Fn(&str) -> String) -> String {
        COUNTERS.map(of).join(", ")
    }

    fn session_time(&self) -> String {
        let times: Vec<String> = SESSION_TIMES.iter().map(|t| self.session(t)).collect();
        format!("max({})", times.join(", "))
    }

    fn model_time(&self) -> String {
        format!("coalesce(u.last_seen, {})", self.model_row("first_seen"))
    }
}

fn session_ids(c: &Connection) -> Result<HashMap<String, String>, String> {
    Schema::read(c)?;
    let mut st = c
        .prepare("SELECT id FROM sessions")
        .map_err(|e| e.to_string())?;
    let rows = st
        .query_map([], |r| r.get::<_, String>(0))
        .map_err(|e| e.to_string())?;
    let mut by_hash = HashMap::new();
    for id in rows {
        let id = id.map_err(|e| e.to_string())?;
        by_hash.insert(hash(&[&id]), id);
    }
    Ok(by_hash)
}

fn count(v: i64) -> u64 {
    (v.max(0) as u64).min(MAX_COUNT)
}

fn seconds_ns(t: f64) -> i64 {
    if t.is_finite() && t > 0.0 {
        (t * 1e9).min(i64::MAX as f64) as i64
    } else {
        0
    }
}

fn sessions(c: &Connection, only: Option<&str>) -> Result<Vec<Session>, String> {
    let s = Schema::read(c)?;
    let filter = if only.is_some() {
        "s.id = ?1"
    } else {
        "?1 IS NULL"
    };
    let session_sum = COUNTERS.map(|n| s.session(n)).join(" + ");
    let (model_sum, model_time) = if s.has_by_model() {
        let sum = COUNTERS.map(|n| s.model_row(n)).join(" + ");
        (
            format!("coalesce((SELECT sum({sum}) FROM session_model_usage u WHERE u.session_id = s.id), 0)"),
            format!("coalesce((SELECT max({}) FROM session_model_usage u WHERE u.session_id = s.id), 0)", s.model_time()),
        )
    } else {
        ("0".to_string(), "0".to_string())
    };
    let q = format!(
        "SELECT s.id, {session_sum} + {model_sum}, max({}, {model_time})
         FROM sessions s WHERE {filter} AND typeof(s.id) = 'text'",
        s.session_time()
    );
    let mut st = c.prepare(&q).map_err(|e| e.to_string())?;
    let rows = st
        .query_map([only], |r| {
            Ok((
                r.get::<_, String>(0)?,
                r.get::<_, i64>(1)?,
                r.get::<_, f64>(2)?,
            ))
        })
        .map_err(|e| e.to_string())?;
    let mut out = Vec::new();
    for row in rows {
        let (id, size, time) = row.map_err(|e| e.to_string())?;
        if size > 0 {
            out.push(Session {
                id,
                size: count(size),
                mtime_ns: seconds_ns(time),
            });
        }
    }
    Ok(out)
}

fn tokens(v: [u64; 6]) -> Tokens {
    let [input, output, cache_read, cache_write, reasoning, calls] = v;
    let total = [input, output, cache_read, cache_write]
        .iter()
        .fold(0u64, |a, b| a.saturating_add(*b))
        .min(MAX_COUNT);
    Tokens {
        input,
        output,
        cache_read,
        cache_write,
        reasoning,
        total,
        samples: calls,
    }
}

fn read_session(c: &Connection, session: &str, out: &mut dyn Out) -> Result<(), Error> {
    let internal = |e: rusqlite::Error| Error::internal(e.to_string());
    let tx = c.unchecked_transaction().map_err(internal)?;
    let s = Schema::read(&tx).map_err(Error::internal)?;
    let revision = sessions(&tx, Some(session)).map_err(Error::internal)?;
    let (size, mtime_ns) = revision.first().map_or((0, 0), |s| (s.size, s.mtime_ns));
    out.revise(size, mtime_ns)?;
    let model = if s.sessions.iter().any(|c| c == "model") {
        "coalesce(s.model, '')"
    } else {
        "''"
    };
    let q = format!(
        "SELECT {model}, {}, {} FROM sessions s WHERE s.id = ?1",
        s.counters(|n| s.session(n)),
        s.session_time()
    );
    let mut st = tx.prepare(&q).map_err(internal)?;
    let mut rows = st.query([session]).map_err(internal)?;
    let Some(r) = rows.next().map_err(internal)? else {
        return Ok(());
    };
    let session_model: String = r.get(0).map_err(internal)?;
    let mut left = [0i64; 6];
    for (i, v) in left.iter_mut().enumerate() {
        *v = r.get(i + 1).map_err(internal)?;
    }
    let session_time = seconds_ns(r.get(7).map_err(internal)?).div_euclid(1_000_000_000);
    drop(rows);
    drop(st);
    let mut by_model: BTreeMap<(i64, String), [u64; 6]> = BTreeMap::new();
    if s.has_by_model() {
        let q = format!(
            "SELECT coalesce(u.model, ''), {}, {}
             FROM session_model_usage u WHERE u.session_id = ?1",
            s.counters(|n| s.model_row(n)),
            s.model_time()
        );
        let mut st = tx.prepare(&q).map_err(internal)?;
        let mut rows = st.query([session]).map_err(internal)?;
        while let Some(r) = rows.next().map_err(internal)? {
            let model: String = r.get(0).map_err(internal)?;
            let mut v = [0u64; 6];
            for (i, slot) in v.iter_mut().enumerate() {
                let n: i64 = r.get(i + 1).map_err(internal)?;
                *slot = count(n);
                left[i] = left[i].saturating_sub(n.max(0));
            }
            let seen = seconds_ns(r.get(7).map_err(internal)?).div_euclid(1_000_000_000);
            let time = if seen > 0 { seen } else { session_time };
            let e = by_model.entry((time, model)).or_default();
            for (a, b) in e.iter_mut().zip(v) {
                *a = a.saturating_add(b).min(MAX_COUNT);
            }
        }
    }
    left[4] = 0;
    let residual = left.map(count);
    if residual.iter().any(|n| *n > 0) {
        let e = by_model.entry((session_time, session_model)).or_default();
        for (a, b) in e.iter_mut().zip(residual) {
            *a = a.saturating_add(b).min(MAX_COUNT);
        }
    }
    for ((time, model), v) in by_model {
        out.row(time, &clean_model(&model), &tokens(v))?;
    }
    tx.commit().map_err(internal)?;
    Ok(())
}
