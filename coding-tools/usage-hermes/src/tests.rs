use super::db::{Cache, Out};
use super::{hash, roots_for, Hermes};
use pluxy_program::{
    read_frame, serve, write_frame, Call, Description, Error, Handler, Identity, MAX_INBOUND,
};
use pluxy_usage::{produce, Parser, Tokens, KIND};
use rusqlite::Connection;
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::{Path, PathBuf};
use std::sync::Arc;

const OCT29: i64 = 1_793_275_200;
const S1: &str = "20261029_120000_CANARY1";
const S2: &str = "20261029_150000_CANARY2";

fn folder(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!("pluxy-hermes-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    d
}

fn t(v: [u64; 7]) -> Tokens {
    Tokens::from_values(v)
}

const SESSIONS: &str = "CREATE TABLE sessions (
    id TEXT PRIMARY KEY, source TEXT NOT NULL, model TEXT, parent_session_id TEXT,
    started_at REAL NOT NULL, ended_at REAL, message_count INTEGER DEFAULT 0,
    input_tokens INTEGER DEFAULT 0, output_tokens INTEGER DEFAULT 0,
    cache_read_tokens INTEGER DEFAULT 0, cache_write_tokens INTEGER DEFAULT 0,
    reasoning_tokens INTEGER DEFAULT 0, estimated_cost_usd REAL, title TEXT,
    last_activity_at REAL, api_call_count INTEGER DEFAULT 0)";

const BY_MODEL: &str = "CREATE TABLE session_model_usage (
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, model TEXT NOT NULL,
    billing_provider TEXT NOT NULL DEFAULT '', billing_base_url TEXT NOT NULL DEFAULT '',
    billing_mode TEXT NOT NULL DEFAULT '', task TEXT NOT NULL DEFAULT '',
    api_call_count INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0, reasoning_tokens INTEGER NOT NULL DEFAULT 0,
    estimated_cost_usd REAL NOT NULL DEFAULT 0, actual_cost_usd REAL NOT NULL DEFAULT 0,
    first_seen REAL, last_seen REAL,
    PRIMARY KEY (session_id, model, billing_provider, billing_base_url, billing_mode, task))";

fn store(path: &Path, by_model: bool) -> Connection {
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    let c = Connection::open(path).unwrap();
    c.execute_batch(SESSIONS).unwrap();
    if by_model {
        c.execute_batch(BY_MODEL).unwrap();
    }
    c
}

fn session(c: &Connection, id: &str, model: &str, at: f64, last: f64, counts: [i64; 6]) {
    c.execute(
        "INSERT INTO sessions (id, source, model, started_at, last_activity_at, input_tokens,
         output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, api_call_count)
         VALUES (?1, 'cli', ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10)",
        rusqlite::params![
            id, model, at, last, counts[0], counts[1], counts[2], counts[3], counts[4], counts[5]
        ],
    )
    .unwrap();
}

fn by_model(c: &Connection, id: &str, model: &str, task: &str, last: f64, counts: [i64; 6]) {
    c.execute(
        "INSERT INTO session_model_usage (session_id, model, task, input_tokens, output_tokens,
         cache_read_tokens, cache_write_tokens, reasoning_tokens, api_call_count, first_seen, last_seen)
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?10)",
        rusqlite::params![
            id, model, task, counts[0], counts[1], counts[2], counts[3], counts[4], counts[5], last
        ],
    )
    .unwrap();
}

#[derive(Default)]
struct Got {
    revision: Option<(u64, i64)>,
    rows: Vec<(i64, String, Tokens)>,
}

impl Out for Got {
    fn row(&mut self, time: i64, model: &str, tokens: &Tokens) -> Result<(), Error> {
        self.rows
            .push((time.div_euclid(3600) * 3600, model.into(), *tokens));
        Ok(())
    }
    fn revise(&mut self, size: u64, mtime_ns: i64) -> Result<(), Error> {
        assert!(self.rows.is_empty(), "the revision comes before any row");
        self.revision = Some((size, mtime_ns));
        Ok(())
    }
}

fn read(path: &Path, session: &str) -> Got {
    let mut got = Got::default();
    Cache::default()
        .read_session(path, session, &mut got)
        .unwrap();
    got
}

fn files(dir: &Path) -> Vec<(String, Vec<u8>)> {
    let mut out = Vec::new();
    for e in std::fs::read_dir(dir).unwrap().flatten() {
        let p = e.path();
        if p.is_dir() {
            out.extend(files(&p));
        } else {
            out.push((p.display().to_string(), std::fs::read(&p).unwrap()));
        }
    }
    out.sort();
    out
}

#[test]
fn a_session_that_switched_models_counts_each_model_at_its_last_call_and_the_rest_on_the_sessions_model(
) {
    let d = folder("switch");
    let db = d.join("state.db");
    let c = store(&db, true);
    let at = OCT29 as f64 + 60.0;
    session(
        &c,
        S1,
        "anthropic/claude-sonnet-5-5",
        at,
        at + 7_300.0,
        [1_150, 420, 9_000, 600, 35, 8],
    );
    by_model(
        &c,
        S1,
        "anthropic/claude-sonnet-5-5",
        "",
        at + 100.0,
        [100, 40, 1_000, 500, 10, 2],
    );
    by_model(
        &c,
        S1,
        "openai/gpt-5.5",
        "",
        at + 3_700.0,
        [1_000, 300, 8_000, 0, 25, 4],
    );
    by_model(
        &c,
        S1,
        "google/gemini-3-flash",
        "title_generation",
        at + 5.0,
        [20, 5, 0, 0, 0, 1],
    );
    drop(c);
    let got = read(&db, S1);
    assert_eq!(
        got.rows,
        vec![
            (
                OCT29,
                "google/gemini-3-flash".into(),
                t([20, 5, 0, 0, 0, 25, 1])
            ),
            (
                OCT29,
                "anthropic/claude-sonnet-5-5".into(),
                t([100, 40, 1_000, 500, 10, 1_640, 2])
            ),
            (
                OCT29 + 3_600,
                "openai/gpt-5.5".into(),
                t([1_000, 300, 8_000, 0, 25, 9_300, 4])
            ),
            (
                OCT29 + 7_200,
                "anthropic/claude-sonnet-5-5".into(),
                t([30, 75, 0, 100, 0, 205, 1])
            ),
        ]
    );
    let (size, mtime) = got.revision.unwrap();
    assert_eq!(size, 11_213 + 11_007);
    assert_eq!(mtime, ((at + 7_300.0) * 1e9) as i64);
    std::fs::remove_dir_all(d).unwrap();
}

#[test]
fn last_seen_alone_dates_both_the_revision_and_the_model_usage() {
    let d = folder("last-seen");
    let db = d.join("state.db");
    let c = store(&db, true);
    let at = OCT29 as f64;
    session(&c, S1, "original", at, at, [10, 1, 0, 0, 0, 1]);
    by_model(&c, S1, "other", "", at + 3600.0, [10, 1, 0, 0, 0, 1]);
    c.execute_batch("ALTER TABLE session_model_usage DROP COLUMN first_seen")
        .unwrap();
    drop(c);
    let listed = Cache::default().sessions(&db).unwrap();
    assert_eq!(listed[0].mtime_ns, (OCT29 + 3600) * 1_000_000_000);
    let got = read(&db, S1);
    assert_eq!(got.revision, Some((listed[0].size, listed[0].mtime_ns)));
    assert_eq!(
        got.rows,
        vec![(OCT29 + 3600, "other".into(), t([10, 1, 0, 0, 0, 11, 1]))]
    );
    std::fs::remove_dir_all(d).unwrap();
}

#[test]
fn a_store_from_before_per_model_counts_gives_the_whole_session_to_its_model() {
    let d = folder("old");
    let db = d.join("state.db");
    let c = store(&db, false);
    let at = OCT29 as f64;
    session(
        &c,
        S1,
        "claude-opus-5-5",
        at,
        at + 10.0,
        [10, 20, 30, 40, 5, 3],
    );
    session(&c, S2, "idle-model", at, at, [0, 0, 0, 0, 0, 0]);
    drop(c);
    let got = read(&db, S1);
    assert_eq!(
        got.rows,
        vec![(
            OCT29,
            "claude-opus-5-5".into(),
            t([10, 20, 30, 40, 0, 100, 3])
        )]
    );
    let listed = Cache::default().sessions(&db).unwrap();
    assert_eq!(listed.len(), 1, "a session with no usage is not listed");
    assert_eq!(listed[0].id, S1);
    std::fs::remove_dir_all(d).unwrap();
}

#[test]
fn a_session_that_grows_gets_a_new_revision() {
    let d = folder("grows");
    let db = d.join("state.db");
    let c = store(&db, true);
    let at = OCT29 as f64;
    session(&c, S1, "m", at, at, [10, 1, 0, 0, 0, 1]);
    by_model(&c, S1, "m", "", at, [10, 1, 0, 0, 0, 1]);
    let before = Cache::default().sessions(&db).unwrap();
    c.execute_batch(
        "UPDATE sessions SET input_tokens = 30, output_tokens = 3, api_call_count = 2;
         UPDATE session_model_usage SET input_tokens = 30, output_tokens = 3, api_call_count = 2;",
    )
    .unwrap();
    let after = Cache::default().sessions(&db).unwrap();
    assert_ne!(before[0].size, after[0].size);
    drop(c);
    std::fs::remove_dir_all(d).unwrap();
}

#[test]
fn a_database_that_is_not_hermess_is_refused() {
    let d = folder("other");
    let db = d.join("state.db");
    Connection::open(&db)
        .unwrap()
        .execute_batch("CREATE TABLE kv (k TEXT, v TEXT)")
        .unwrap();
    let why = Cache::default().sessions(&db).unwrap_err();
    assert!(why.contains("not a Hermes Agent state database"), "{why}");
    std::fs::remove_dir_all(d).unwrap();
}

struct Producer;

impl Handler for Producer {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        produce(
            call,
            &Hermes {
                db: Cache::default(),
            },
        )
    }
}

fn job(input: Value) -> (Vec<Value>, Value) {
    let (in_r, mut in_w) = std::io::pipe().unwrap();
    let (mut out_r, out_w) = std::io::pipe().unwrap();
    let description =
        Description::from_manifest(include_bytes!("../pluxy-extension.json")).unwrap();
    let identity = Identity {
        id: "pluxy/usage-hermes".into(),
        sha256: "ab".repeat(32),
    };
    let served =
        std::thread::spawn(move || serve(in_r, out_w, &identity, description, Arc::new(Producer)));
    assert_eq!(read_frame(&mut out_r).unwrap().unwrap()["type"], "hello");
    let call = json!({"type": "call", "id": "c-1", "op": "scan", "input": input,
        "job": {"id": "j-1", "kind": KIND, "window": 4}});
    write_frame(&mut in_w, &call, MAX_INBOUND).unwrap();
    let mut batches = Vec::new();
    let end = loop {
        let f = read_frame(&mut out_r).unwrap().unwrap();
        if f["type"] != "progress" {
            break f;
        }
        batches.push(f["value"].clone());
        let ack = json!({"type": "ack", "id": "c-1", "seq": batches.len()});
        write_frame(&mut in_w, &ack, MAX_INBOUND).unwrap();
    };
    drop(in_w);
    served.join().unwrap().unwrap();
    (batches, end)
}

#[test]
fn a_job_lists_the_homes_and_profiles_sessions_and_reads_them_naming_no_raw_id() {
    let d = folder("job");
    let home = d.join(".hermes");
    let at = OCT29 as f64;
    let c = store(&home.join("state.db"), true);
    session(&c, S1, "m-a", at, at + 10.0, [100, 40, 500, 50, 10, 2]);
    by_model(&c, S1, "m-a", "", at + 10.0, [100, 40, 500, 50, 10, 2]);
    drop(c);
    let c = store(&home.join("profiles/work/state.db"), true);
    session(
        &c,
        S2,
        "m-b",
        at + 7_200.0,
        at + 7_200.0,
        [1, 2, 0, 0, 0, 1],
    );
    drop(c);
    for stray in [
        "profiles/.deleted/state.db",
        "hermes-agent/state.db",
        "hermes-agent/tests/fixtures/state.db",
    ] {
        let c = store(&home.join(stray), true);
        session(&c, "stray", "m-x", at, at, [9, 9, 9, 9, 9, 9]);
    }
    let before = files(&home);
    let (batches, end) = job(json!({"mode": "files", "roots": [home]}));
    let listed: Vec<Value> = batches
        .iter()
        .flat_map(|b| b["files"].as_array().unwrap().clone())
        .collect();
    let ids: Vec<&str> = listed.iter().map(|f| f["file"].as_str().unwrap()).collect();
    let s1 = format!("state.db#{}", hash(&[S1]));
    let s2 = format!("profiles/work/state.db#{}", hash(&[S2]));
    assert_eq!(ids, vec![s2.as_str(), s1.as_str()]);
    assert_eq!(end["output"]["count"], 2);
    let text = format!("{batches:?}{end}");
    for raw in [S1, S2, "CANARY"] {
        assert!(!text.contains(raw), "{raw} in the listing");
    }
    let stray = format!("hermes-agent/state.db#{}", hash(&["stray"]));
    let (batches, end) =
        job(json!({"mode": "read", "roots": [home], "files": [s1, s2, "state.db#nothing", stray]}));
    assert_eq!(end["output"], json!({"read": 2, "failed": 2}));
    let rows = |file: &str| -> Vec<Value> {
        batches
            .iter()
            .filter(|b| b["file"] == file)
            .flat_map(|b| b["rows"].as_array().cloned().unwrap_or_default())
            .collect()
    };
    assert_eq!(
        rows(&s1),
        vec![
            json!({"hour": OCT29, "model": "m-a", "input": 100, "output": 40,
            "cache_read": 500, "cache_write": 50, "reasoning": 10, "total": 690, "samples": 2})
        ]
    );
    assert_eq!(
        rows(&s2),
        vec![
            json!({"hour": OCT29 + 7_200, "model": "m-b", "input": 1, "output": 2,
            "cache_read": 0, "cache_write": 0, "reasoning": 0, "total": 3, "samples": 1})
        ]
    );
    let revision = |file: &str, from: &[Value]| {
        from.iter()
            .find(|f| f["file"] == file)
            .map(|f| (f["size"].clone(), f["mtime_ns"].clone()))
    };
    assert_eq!(revision(&s1, &batches), revision(&s1, &listed));
    let text = format!("{batches:?}{end}");
    for raw in [S1, S2, "CANARY"] {
        assert!(!text.contains(raw), "{raw} in a read");
    }
    assert_eq!(
        files(&home),
        before,
        "the store changed, or a file was made beside it"
    );
    std::fs::remove_dir_all(d).unwrap();
}

#[test]
fn the_roots_are_hermes_home_when_set_then_the_platforms_own_folder() {
    let home = Path::new("/home/u");
    let none = |_: &str| None;
    assert_eq!(roots_for(home, false, &none), vec![home.join(".hermes")]);
    let set = |name: &str| match name {
        "HERMES_HOME" => Some(OsString::from(" /srv/hermes/profiles/work \n")),
        _ => None,
    };
    assert_eq!(
        roots_for(home, false, &set),
        vec![
            PathBuf::from("/srv/hermes/profiles/work"),
            home.join(".hermes")
        ]
    );
    let same = |name: &str| (name == "HERMES_HOME").then(|| OsString::from("/home/u/.hermes"));
    assert_eq!(roots_for(home, false, &same), vec![home.join(".hermes")]);
    let relative = |name: &str| (name == "HERMES_HOME").then(|| OsString::from("hermes"));
    assert_eq!(
        roots_for(home, false, &relative),
        vec![home.join(".hermes")]
    );
    let tilde = |name: &str| (name == "HERMES_HOME").then(|| OsString::from("~/profiles/work"));
    assert_eq!(
        roots_for(home, false, &tilde),
        vec![home.join("profiles/work"), home.join(".hermes")]
    );
    let tilde_same = |name: &str| (name == "HERMES_HOME").then(|| OsString::from("~/.hermes"));
    assert_eq!(
        roots_for(home, false, &tilde_same),
        vec![home.join(".hermes")]
    );
    let suffix = |name: &str| (name == "HERMES_DATA_DIR_SUFFIX").then(|| OsString::from("-lab"));
    assert_eq!(
        roots_for(home, false, &suffix),
        vec![home.join(".hermes-lab")]
    );
    let bad = |name: &str| (name == "HERMES_DATA_DIR_SUFFIX").then(|| OsString::from("../x"));
    assert_eq!(roots_for(home, false, &bad), vec![home.join(".hermes")]);
    assert_eq!(
        roots_for(home, true, &none),
        vec![home.join("AppData").join("Local").join("hermes")]
    );
    if cfg!(windows) {
        let local = |name: &str| (name == "LOCALAPPDATA").then(|| OsString::from(r"D:\Local"));
        assert_eq!(
            roots_for(home, true, &local),
            vec![PathBuf::from(r"D:\Local\hermes")]
        );
    }
}

#[test]
fn only_the_homes_own_database_and_its_profiles_are_its_files() {
    let p = Hermes {
        db: Cache::default(),
    };
    let root = Path::new("/h");
    assert_eq!(
        p.file_id_under(root, &root.join("state.db")).as_deref(),
        Some("state.db")
    );
    assert_eq!(
        p.file_id_under(root, &root.join("profiles/a/state.db"))
            .as_deref(),
        Some("profiles/a/state.db")
    );
    assert_eq!(
        p.file_id_under(root, &root.join("profiles/work/state.db"))
            .as_deref(),
        Some("profiles/work/state.db")
    );
    for not in [
        "x/state.db",
        "profiles/.deleted/state.db",
        "profiles/default/state.db",
        "profiles/Work/state.db",
        "profiles/a.b/state.db",
        "profiles/state.db",
        "state.db-wal",
    ] {
        assert_eq!(p.file_id_under(root, &root.join(not)), None, "{not}");
    }
    assert_eq!(
        p.locate(&[root.to_path_buf()], "profiles/../state.db"),
        None
    );
    assert_eq!(p.max_depth(), 2);
}
