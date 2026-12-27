use super::rollout::{self, Out};
use super::Codex;
use pluxy_program::Error;
use pluxy_usage::{LineReader, Parser, Tokens};
use serde_json::{json, Value};
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

const OCT29: i64 = 1_793_275_200;
const OCT30: i64 = OCT29 + 86_400;

#[derive(Default)]
struct Rows {
    rows: BTreeMap<(i64, String), Tokens>,
    cancel: bool,
}

impl Out for Rows {
    fn row(&mut self, time: i64, model: &str, tokens: &Tokens) -> Result<(), Error> {
        let key = (time.div_euclid(3600) * 3600, model.to_string());
        self.rows.entry(key).or_default().add(tokens);
        Ok(())
    }

    fn cancelled(&self) -> bool {
        self.cancel
    }
}

fn parse(lines: &[Value]) -> Rows {
    let text: String = lines.iter().map(|l| format!("{l}\n")).collect();
    let mut rows = Rows::default();
    rollout::parse(&mut LineReader::new(text.as_bytes()), &mut rows).unwrap();
    rows
}

fn t(v: [u64; 7]) -> Tokens {
    Tokens::from_values(v)
}

fn at(seconds: i64) -> String {
    let day = seconds.div_euclid(86_400) - 20_755;
    let (h, m, s) = (
        seconds.rem_euclid(86_400) / 3600,
        seconds.rem_euclid(3600) / 60,
        seconds.rem_euclid(60),
    );
    let date = match day {
        0 => "2026-10-29",
        1 => "2026-10-30",
        _ => panic!("no date for day {day}"),
    };
    format!("{date}T{h:02}:{m:02}:{s:02}Z")
}

fn context(model: &str) -> Value {
    json!({"type": "turn_context", "payload": {"model": model, "cwd": "/private"}})
}

fn count(time: i64, total: Value) -> Value {
    json!({"timestamp": at(time), "type": "event_msg", "payload": {"type": "token_count",
        "info": {"total_token_usage": total, "last_token_usage": {"input_tokens": 9999}}}})
}

#[test]
fn counts_cumulative_deltas_once_on_the_correct_day() {
    let rows = parse(&[
        context("gpt-test"),
        count(
            OCT29,
            json!({"input_tokens": 100, "cached_input_tokens": 20, "output_tokens": 30}),
        ),
        count(
            OCT29,
            json!({"input_tokens": 100, "cached_input_tokens": 20, "output_tokens": 30}),
        ),
        count(
            OCT30,
            json!({"input_tokens": 160, "cached_input_tokens": 30, "output_tokens": 50}),
        ),
    ]);
    assert_eq!(
        rows.rows,
        BTreeMap::from([
            (
                (OCT29, "gpt-test".to_string()),
                t([80, 30, 20, 0, 0, 130, 2])
            ),
            (
                (OCT30, "gpt-test".to_string()),
                t([50, 20, 10, 0, 0, 80, 1])
            ),
        ])
    );
}

#[test]
fn counts_a_token_count_without_a_cumulative_counter_as_it_is_and_keeps_nothing_private() {
    let line = json!({"timestamp": at(OCT29), "payload": {"type": "token_count", "info": {
        "last_token_usage": {"input_tokens": 90, "cached_input_tokens": 10, "output_tokens": 50,
            "reasoning_output_tokens": 5, "total_tokens": 155, "model": "gpt-5",
            "cwd": "C:\\private"}}}});
    let rows = parse(&[line.clone(), line]);
    assert_eq!(
        rows.rows,
        BTreeMap::from([(
            (OCT29, "gpt-5".to_string()),
            t([160, 100, 20, 0, 10, 310, 2])
        )])
    );
    assert!(!format!("{:?}", rows.rows).contains("private"));
}

#[test]
fn invalid_totals_neither_count_nor_reset_the_cumulative_counter() {
    let rows = parse(&[
        count(OCT29, json!({"totalTokens": 0})),
        count(OCT29, json!({"total_tokens": 10})),
        count(OCT29, json!({"total_tokens": null})),
        count(OCT29, json!({"totalTokens": -1})),
        count(OCT29, json!({"total_tokens": null, "output_tokens": 15})),
    ]);
    assert_eq!(
        rows.rows,
        BTreeMap::from([((OCT29, String::new()), t([0, 15, 0, 0, 0, 15, 3]))])
    );
}

#[test]
fn a_counter_that_falls_starts_again_from_the_lower_value() {
    let c = |input| json!({"input_tokens": input, "output_tokens": 0, "total_tokens": input});
    let rows = parse(&[
        context("m"),
        count(OCT29, c(1000)),
        count(OCT29 + 60, c(400)),
        count(OCT29 + 120, c(700)),
    ]);
    assert_eq!(
        rows.rows,
        BTreeMap::from([((OCT29, "m".to_string()), t([1300, 0, 0, 0, 0, 1300, 3]))])
    );
}

#[test]
fn takes_the_model_from_the_latest_turn_context_and_a_usage_model_wins() {
    let rows = parse(&[
        count(OCT29, json!({"input_tokens": 1, "total_tokens": 1})),
        context("First"),
        count(OCT29 + 60, json!({"input_tokens": 3, "total_tokens": 3})),
        context("Second\u{7}Model"),
        count(OCT29 + 120, json!({"input_tokens": 6, "total_tokens": 6})),
        json!({"timestamp": at(OCT29 + 180), "payload": {"type": "token_count", "info": {
            "last_token_usage": {"input_tokens": 10, "total_tokens": 10, "model": {"id": "Own"}}}}}),
    ]);
    assert_eq!(
        rows.rows,
        BTreeMap::from([
            ((OCT29, String::new()), t([1, 0, 0, 0, 0, 1, 1])),
            ((OCT29, "First".to_string()), t([2, 0, 0, 0, 0, 2, 1])),
            ((OCT29, "SecondModel".to_string()), t([3, 0, 0, 0, 0, 3, 1])),
            ((OCT29, "Own".to_string()), t([10, 0, 0, 0, 0, 10, 1])),
        ])
    );
}

#[test]
fn skips_what_is_not_a_usage_event() {
    let ok = |time| count(time, json!({"input_tokens": 5, "total_tokens": 5}));
    let mut text = String::new();
    for line in [
        json!({"timestamp": at(OCT29), "type": "event_msg", "payload": {"type": "token_count",
            "info": null}}),
        json!({"timestamp": at(OCT29), "payload": {"type": "token_count", "info": {
            "last_token_usage": {"nothing": 1}}}}),
        json!({"timestamp": at(OCT29), "type": "response_item", "payload": {"type": "message",
            "content": [{"text": "input_tokens 77"}]}}),
        json!({"payload": {"type": "token_count", "info": {"last_token_usage":
            {"input_tokens": 9, "total_tokens": 9}}}}),
        ok(OCT29),
    ] {
        text.push_str(&format!("{line}\n"));
        text.push_str("not json\n\n");
    }
    let mut rows = Rows::default();
    rollout::parse(&mut LineReader::new(text.as_bytes()), &mut rows).unwrap();
    assert_eq!(
        rows.rows,
        BTreeMap::from([((OCT29, String::new()), t([5, 0, 0, 0, 0, 5, 1]))])
    );
}

#[test]
fn reads_the_times_codex_and_other_writers_give() {
    let one = |stamp: Value| {
        let line = json!({"timestamp": stamp, "payload": {"type": "token_count", "info": {
            "last_token_usage": {"input_tokens": 1, "total_tokens": 1}}}});
        parse(&[line]).rows.keys().next().map(|k| k.0)
    };
    assert_eq!(one(json!("2026-10-29T12:34:56.789Z")), Some(OCT29));
    assert_eq!(one(json!("2026-10-29T14:34:56+02:00")), Some(OCT29));
    assert_eq!(one(json!("2026-10-29T09:04:56-03:30")), Some(OCT29));
    assert_eq!(one(json!(OCT29 + 30)), Some(OCT29));
    assert_eq!(one(json!((OCT29 + 30) * 1000)), Some(OCT29));
    assert_eq!(one(json!({"created": OCT29 + 30})), Some(OCT29));
    assert_eq!(one(json!("2026-10-29")), Some(OCT29 - 12 * 3600));
    assert_eq!(one(json!("2026-13-29T12:00:00Z")), None);
    assert_eq!(one(json!("2026-10-29T12:00:00")), None);
    assert_eq!(one(json!("yesterday")), None);
    let line = json!({"payload": {"type": "token_count", "timestamp": at(OCT29), "info": {
        "last_token_usage": {"input_tokens": 1, "total_tokens": 1}}}});
    assert_eq!(parse(&[line]).rows.keys().next().map(|k| k.0), Some(OCT29));
}

#[test]
fn stops_when_the_job_is_cancelled() {
    let mut rows = Rows {
        cancel: true,
        ..Rows::default()
    };
    let err = rollout::parse(&mut LineReader::new(&b"{}\n"[..]), &mut rows).unwrap_err();
    assert_eq!(err.code, "cancelled");
}

fn folder(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("usage-codex-{name}-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&dir);
    std::fs::create_dir_all(&dir).unwrap();
    dir
}

fn write(path: &Path, text: &str) {
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    std::fs::write(path, text).unwrap();
}

const NAME: &str = "rollout-2026-10-29T12-00-00-0198a000-0000-7000-8000-00000000000a.jsonl";

#[test]
fn reads_from_the_codex_home_and_names_a_file_by_its_name() {
    let codex = Codex::default();
    let home = Path::new("/home/someone");
    assert_eq!(
        codex.default_roots(home),
        [
            home.join(".codex/sessions"),
            home.join(".codex/archived_sessions")
        ]
    );
    assert!(codex.wanted(Path::new("/a/b/x.jsonl")) && codex.wanted(Path::new("X.JSONL")));
    assert!(!codex.wanted(Path::new("/a/b/x.json")) && !codex.wanted(Path::new("/a/jsonl")));
    let active = home.join(".codex/sessions/2026/10/29").join(NAME);
    let archived = home.join(".codex/archived_sessions").join(NAME);
    assert_eq!(codex.file_id(&active).as_deref(), Some(NAME));
    assert_eq!(codex.file_id(&archived), codex.file_id(&active));
}

#[test]
fn finds_a_file_by_name_where_codex_puts_it_and_elsewhere() {
    let codex = Codex::default();
    if !links_allowed() {
        return;
    }
    let dir = folder("locate");
    let roots = [dir.join("sessions"), dir.join("archived_sessions")];
    let dated = roots[0].join("2026/10/29").join(NAME);
    let other = roots[0].join("odd/place/deep.jsonl");
    let flat = roots[1].join("flat.jsonl");
    for p in [&dated, &other, &flat] {
        write(p, "{}\n");
    }
    assert_eq!(codex.locate(&roots, NAME), Some(dated.clone()));
    assert_eq!(codex.locate(&roots, "deep.jsonl"), Some(other));
    assert_eq!(codex.locate(&roots, "flat.jsonl"), Some(flat));
    assert_eq!(codex.locate(&roots, "missing.jsonl"), None);
    for bad in [
        "../sessions/2026/10/29/x.jsonl",
        "/etc/passwd",
        "a/b.jsonl",
        "..",
        "",
    ] {
        assert_eq!(codex.locate(&roots, bad), None, "{bad:?}");
    }
    let link = roots[1].join("link.jsonl");
    make_link(&dated, &link).unwrap();
    assert_eq!(codex.locate(&roots, "link.jsonl"), None);
    let _ = std::fs::remove_dir_all(dir);
}

#[test]
fn a_session_in_multiple_folders_uses_the_newest_surviving_copy() {
    let dir = folder("copy");
    let roots = [dir.join("sessions"), dir.join("archived_sessions")];
    for (older, newer, remove_newest) in [
        ("sessions/2026/10/29", "archived_sessions", false),
        ("archived_sessions", "sessions/import/laptop", false),
        ("sessions/import/tower", "sessions/import/laptop", true),
    ] {
        let codex = Codex::default();
        let old = dir.join(older).join(NAME);
        let new = dir.join(newer).join(NAME);
        for (path, tokens, time) in [(&old, 7, OCT29), (&new, 301, OCT29 + 100)] {
            let line = count(OCT29, json!({"total_tokens": tokens}));
            write(path, &format!("{line}\n"));
            std::fs::File::options()
                .write(true)
                .open(path)
                .unwrap()
                .set_modified(std::time::UNIX_EPOCH + std::time::Duration::from_secs(time as u64))
                .unwrap();
        }
        let (found, _) = pluxy_usage::scan(&roots, &|p| codex.wanted(p), &|| false).unwrap();
        assert_eq!(found[0].path, new);
        assert_eq!(found[1].path, old);
        for file in &found {
            let root = roots.iter().find(|r| file.path.starts_with(r)).unwrap();
            codex.entries(root, file);
        }
        let (expected, tokens) = if remove_newest {
            std::fs::remove_file(new).unwrap();
            (&found[1], 7)
        } else {
            (&found[0], 301)
        };
        for reader in [codex, Codex::default()] {
            let path = reader.locate(&roots, NAME).unwrap();
            let (bytes, size, mtime) = pluxy_usage::read_file(&path).unwrap();
            assert_eq!(path, expected.path);
            assert_eq!((size, mtime), (expected.size, expected.mtime_ns));
            let rows = parse(&[serde_json::from_slice(&bytes).unwrap()]);
            assert_eq!(rows.rows[&(OCT29, String::new())].total, tokens);
        }
        std::fs::remove_dir_all(&dir).unwrap();
    }
}

fn make_link(target: impl AsRef<Path>, link: impl AsRef<Path>) -> std::io::Result<()> {
    #[cfg(unix)]
    return std::os::unix::fs::symlink(target, link);
    #[cfg(windows)]
    return if target.as_ref().is_dir() {
        std::os::windows::fs::symlink_dir(target, link)
    } else {
        std::os::windows::fs::symlink_file(target, link)
    };
}

fn links_allowed() -> bool {
    #[cfg(unix)]
    return true;
    #[cfg(windows)]
    {
        static ALLOWED: std::sync::OnceLock<bool> = std::sync::OnceLock::new();
        let allowed = *ALLOWED.get_or_init(|| {
            let probe = std::env::temp_dir().join(format!("links-allowed-{}", std::process::id()));
            let _ = std::fs::remove_file(&probe);
            let made = std::os::windows::fs::symlink_file("target", &probe).is_ok();
            let _ = std::fs::remove_file(&probe);
            made
        });
        if !allowed {
            eprintln!("skipped: this account cannot make a symbolic link");
        }
        allowed
    }
}
