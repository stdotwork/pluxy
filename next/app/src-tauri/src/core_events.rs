use serde::Serialize;
use serde_json::Value;
use std::collections::BTreeMap;
use std::io::{BufRead, Read};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, Mutex, PoisonError};

const MAX_LINE: u64 = 1 << 20;
const MAX_TYPES: usize = 16;
const MAX_TYPE_LEN: usize = 64;

#[derive(Debug, PartialEq, Serialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum EventMessage {
    Event { event: Value },
    Ended { why: Option<String> },
}

pub type Stop = Arc<AtomicBool>;

static NEXT_STREAM: AtomicU64 = AtomicU64::new(1);
static OPEN_STREAMS: Mutex<BTreeMap<u64, Stop>> = Mutex::new(BTreeMap::new());

pub fn event_path(types: &[String]) -> Result<String, String> {
    if types.len() > MAX_TYPES {
        return Err("too many event types".into());
    }
    for t in types {
        let plain =
            |b: u8| b.is_ascii_lowercase() || b.is_ascii_digit() || matches!(b, b'.' | b'_' | b'-');
        if t.is_empty() || t.len() > MAX_TYPE_LEN || !t.bytes().all(plain) {
            return Err(format!("bad event type {t:?}"));
        }
    }
    Ok(if types.is_empty() {
        "/events".into()
    } else {
        format!("/events?types={}", types.join(","))
    })
}

pub fn register_event_stream() -> (u64, Stop) {
    let id = NEXT_STREAM.fetch_add(1, Ordering::SeqCst);
    let stop: Stop = Arc::default();
    let mut open = OPEN_STREAMS.lock().unwrap_or_else(PoisonError::into_inner);
    for older in open.values() {
        older.store(true, Ordering::SeqCst);
    }
    open.clear();
    open.insert(id, stop.clone());
    (id, stop)
}

pub fn stop_event_stream(id: u64) {
    let mut open = OPEN_STREAMS.lock().unwrap_or_else(PoisonError::into_inner);
    if let Some(stop) = open.remove(&id) {
        stop.store(true, Ordering::SeqCst);
    }
}

pub fn forget_event_stream(id: u64) {
    OPEN_STREAMS
        .lock()
        .unwrap_or_else(PoisonError::into_inner)
        .remove(&id);
}

pub fn ended_by_status(status: u16) -> String {
    match status {
        0 => "unreachable".into(),
        401 => "unauthorized".into(),
        404 => "unsupported".into(),
        n => format!("status {n}"),
    }
}

enum Line {
    Text(String),
    End,
    TooLong,
}

fn next_line(reader: &mut impl BufRead) -> std::io::Result<Line> {
    let mut raw = Vec::new();
    let n = reader.by_ref().take(MAX_LINE).read_until(b'\n', &mut raw)?;
    if n == 0 {
        return Ok(Line::End);
    }
    if raw.last() != Some(&b'\n') {
        return Ok(if n as u64 >= MAX_LINE {
            Line::TooLong
        } else {
            Line::End
        });
    }
    raw.pop();
    if raw.last() == Some(&b'\r') {
        raw.pop();
    }
    Ok(Line::Text(String::from_utf8_lossy(&raw).into_owned()))
}

pub fn pump_event_stream(
    source: impl Read,
    stopped: impl Fn() -> bool,
    mut send: impl FnMut(EventMessage) -> bool,
) -> Option<String> {
    let mut reader = std::io::BufReader::new(source);
    let mut data: Vec<String> = Vec::new();
    loop {
        let line = match next_line(&mut reader) {
            Ok(l) => l,
            Err(e) => return Some(e.to_string()),
        };
        if stopped() {
            return Some("stopped".into());
        }
        let text = match line {
            Line::End => return None,
            Line::TooLong => return Some("a line of the stream was too long".into()),
            Line::Text(t) => t,
        };
        if text.is_empty() {
            let joined = std::mem::take(&mut data).join("\n");
            if joined.is_empty() {
                continue;
            }
            let Ok(event) = serde_json::from_str::<Value>(&joined) else {
                continue;
            };
            if !send(EventMessage::Event { event }) {
                return Some("stopped".into());
            }
        } else if let Some(rest) = text.strip_prefix("data:") {
            data.push(rest.strip_prefix(' ').unwrap_or(rest).to_string());
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::Cursor;

    fn run(input: &[u8]) -> (Vec<Value>, Option<String>) {
        let mut got = Vec::new();
        let why = pump_event_stream(
            Cursor::new(input.to_vec()),
            || false,
            |m| {
                if let EventMessage::Event { event } = m {
                    got.push(event);
                }
                true
            },
        );
        (got, why)
    }

    #[test]
    fn frames_become_events_and_comments_and_other_fields_are_ignored() {
        let (got, why) = run(
            b"id: 0\nevent: ready\ndata: {\"id\":0,\"type\":\"ready\"}\n\n: keep-alive\n\n\
              id: 7\r\nevent: package.changed\r\ndata: {\"id\":7,\"type\":\"package.changed\"}\r\n\r\n",
        );
        assert_eq!(why, None);
        assert_eq!(
            got,
            vec![
                serde_json::json!({"id": 0, "type": "ready"}),
                serde_json::json!({"id": 7, "type": "package.changed"}),
            ]
        );
    }

    #[test]
    fn a_frame_without_json_or_without_its_blank_line_gives_nothing() {
        let (got, why) = run(b"data: nope\n\ndata: {\"id\":1}\n");
        assert_eq!(got, Vec::<Value>::new());
        assert_eq!(why, None);
    }

    #[test]
    fn several_data_lines_join_with_a_newline() {
        let (got, _) = run(b"data: {\"id\":\ndata: 1}\n\n");
        assert_eq!(got, vec![serde_json::json!({"id": 1})]);
    }

    #[test]
    fn a_stop_is_seen_between_frames_and_nothing_more_is_sent() {
        use std::cell::Cell;
        let stop = Cell::new(false);
        let mut got = 0;
        let why = pump_event_stream(
            Cursor::new(b"data: {\"id\":1}\n\ndata: {\"id\":2}\n\ndata: {\"id\":3}\n\n".to_vec()),
            || stop.get(),
            |_| {
                got += 1;
                stop.set(true);
                true
            },
        );
        assert_eq!(got, 1);
        assert_eq!(why.as_deref(), Some("stopped"));
    }

    #[test]
    fn a_channel_that_is_gone_ends_the_stream() {
        let mut sent = 0;
        let why = pump_event_stream(
            Cursor::new(b"data: {\"id\":1}\n\ndata: {\"id\":2}\n\n".to_vec()),
            || false,
            |_| {
                sent += 1;
                false
            },
        );
        assert_eq!(sent, 1);
        assert_eq!(why.as_deref(), Some("stopped"));
    }

    #[test]
    fn a_source_that_fails_ends_the_stream_with_its_reason() {
        struct Broken;
        impl Read for Broken {
            fn read(&mut self, _: &mut [u8]) -> std::io::Result<usize> {
                Err(std::io::Error::new(
                    std::io::ErrorKind::TimedOut,
                    "went quiet",
                ))
            }
        }
        let why = pump_event_stream(Broken, || false, |_| true);
        assert_eq!(why.as_deref(), Some("went quiet"));
    }

    #[test]
    fn a_line_without_an_end_is_refused_at_the_cap() {
        let long = vec![b'a'; MAX_LINE as usize + 10];
        let (got, why) = run(&long);
        assert_eq!(got, Vec::<Value>::new());
        assert_eq!(why.as_deref(), Some("a line of the stream was too long"));
    }

    #[test]
    fn types_are_checked_before_they_reach_the_path() {
        assert_eq!(event_path(&[]).unwrap(), "/events");
        assert_eq!(
            event_path(&["package.changed".into(), "x-y_1".into()]).unwrap(),
            "/events?types=package.changed,x-y_1"
        );
        for bad in ["", "a b", "A", "a&b", "a,b", "a/b", "é", &"a".repeat(65)] {
            assert!(event_path(&[bad.to_string()]).is_err(), "{bad:?}");
        }
        assert!(event_path(&vec!["a".to_string(); 17]).is_err());
    }

    #[test]
    fn a_new_stream_replaces_the_one_before_and_a_stop_ends_its_own() {
        let (first, first_stop) = register_event_stream();
        let (second, second_stop) = register_event_stream();
        assert!(first_stop.load(Ordering::SeqCst));
        assert!(!second_stop.load(Ordering::SeqCst));
        stop_event_stream(first);
        assert!(!second_stop.load(Ordering::SeqCst));
        stop_event_stream(second);
        assert!(second_stop.load(Ordering::SeqCst));
        forget_event_stream(second);
    }

    #[test]
    fn statuses_say_why_the_stream_did_not_open() {
        assert_eq!(ended_by_status(0), "unreachable");
        assert_eq!(ended_by_status(401), "unauthorized");
        assert_eq!(ended_by_status(404), "unsupported");
        assert_eq!(ended_by_status(502), "status 502");
    }

    #[test]
    fn messages_are_tagged_for_the_webview() {
        assert_eq!(
            serde_json::to_value(EventMessage::Event {
                event: serde_json::json!({"id": 1})
            })
            .unwrap(),
            serde_json::json!({"kind": "event", "event": {"id": 1}})
        );
        assert_eq!(
            serde_json::to_value(EventMessage::Ended { why: None }).unwrap(),
            serde_json::json!({"kind": "ended", "why": null})
        );
    }
}
