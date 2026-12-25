use std::sync::{Arc, Mutex, MutexGuard, PoisonError};
use std::time::{Duration, Instant};
use ureq::unversioned::transport::{ConnectionDetails, Connector, NextTimeout, Transport};

const ASK_WITHIN: Duration = Duration::from_secs(5);
const MAX_ANSWER: usize = 64 * 1024;

pub const OTHER_CORE: &str =
    "another pluxy answers at this address, so the app sent it no management key";
pub const NOT_NAMED: &str =
    "what answers at this address does not say it is your pluxy, so the app sent it no management key";

#[derive(Debug, Default)]
struct State {
    checks: bool,
    id: Option<String>,
    accepted_key: bool,
    refused: bool,
}

#[derive(Clone, Debug, Default)]
pub struct Identity(Arc<Mutex<State>>);

#[derive(Debug)]
pub struct NotThisCore(pub &'static str);

impl std::fmt::Display for NotThisCore {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.0)
    }
}

impl std::error::Error for NotThisCore {}

pub fn not_this_core(error: &ureq::Error) -> Option<&'static str> {
    match error {
        ureq::Error::Io(e) => e.get_ref()?.downcast_ref::<NotThisCore>().map(|n| n.0),
        _ => None,
    }
}

impl Identity {
    fn state(&self) -> MutexGuard<'_, State> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub fn check(&self, expected: Option<String>) {
        *self.state() = State {
            checks: true,
            accepted_key: expected.is_some(),
            id: expected,
            refused: false,
        };
    }

    pub fn known(&self) -> Option<String> {
        let s = self.state();
        s.id.clone().filter(|_| s.accepted_key)
    }

    pub fn refused(&self) -> bool {
        self.state().refused
    }

    pub fn answered(&self, status: u16) {
        let mut s = self.state();
        match status {
            200..=299 => s.accepted_key = s.id.is_some(),
            401 if !s.accepted_key => s.id = None,
            _ => {}
        }
    }

    fn settle(&self, found: Option<String>) -> Result<(), ureq::Error> {
        let mut s = self.state();
        let why = match (&s.id, found) {
            (None, found) => {
                s.id = found;
                None
            }
            (Some(id), Some(found)) if *id == found => None,
            (Some(_), Some(_)) => Some(OTHER_CORE),
            (Some(_), None) => Some(NOT_NAMED),
        };
        s.refused = why.is_some();
        match why {
            None => Ok(()),
            Some(why) => {
                if !s.accepted_key {
                    s.id = None;
                }
                Err(ureq::Error::Io(std::io::Error::new(
                    std::io::ErrorKind::PermissionDenied,
                    NotThisCore(why),
                )))
            }
        }
    }
}

#[derive(Debug)]
pub struct Checked<C>(pub C, pub Identity);

impl<C: Connector<(), Out = Box<dyn Transport>>> Connector<()> for Checked<C> {
    type Out = Box<dyn Transport>;

    fn connect(
        &self,
        details: &ConnectionDetails,
        chained: Option<()>,
    ) -> Result<Option<Self::Out>, ureq::Error> {
        let Some(mut opened) = self.0.connect(details, chained)? else {
            return Ok(None);
        };
        if !self.1.state().checks {
            return Ok(Some(opened));
        }
        let host = details.uri.authority().map_or("", |a| a.as_str());
        let answer = ask(&mut opened, host)?;
        self.1.settle(answer.core_id())?;
        if answer.keeps_open {
            return Ok(Some(opened));
        }
        drop(opened);
        self.0.connect(details, chained)
    }
}

struct Answer {
    status: u16,
    body: Vec<u8>,
    keeps_open: bool,
}

impl Answer {
    fn core_id(&self) -> Option<String> {
        if self.status != 200 {
            return None;
        }
        serde_json::from_slice::<serde_json::Value>(&self.body)
            .ok()
            .and_then(|v| v.get("core_id")?.as_str().map(str::to_owned))
            .filter(|id| !id.is_empty())
    }
}

fn ask(on: &mut Box<dyn Transport>, host: &str) -> Result<Answer, ureq::Error> {
    let deadline = Instant::now() + ASK_WITHIN;
    let left = || {
        let left = deadline.saturating_duration_since(Instant::now());
        if left.is_zero() {
            return Err(ureq::Error::Timeout(ureq::Timeout::Connect));
        }
        Ok(NextTimeout {
            after: left.into(),
            reason: ureq::Timeout::Connect,
            ..NextTimeout::default()
        })
    };
    let request = format!(
        "GET /.well-known/pluxy HTTP/1.1\r\nHost: {host}\r\nUser-Agent: pluxy-app\r\nAccept: application/json\r\nAccept-Encoding: identity\r\n\r\n"
    );
    let output = on.buffers().output();
    let Some(room) = output.get_mut(..request.len()) else {
        return Err(bad_answer("the address is too long"));
    };
    room.copy_from_slice(request.as_bytes());
    on.transmit_output(request.len(), left()?)?;
    let mut got = Vec::new();
    loop {
        let more = on.await_input(left()?)?;
        let input = on.buffers().input();
        let len = input.len();
        got.extend_from_slice(input);
        on.buffers().input_consume(len);
        if let Some(answer) = read(&got, !more || len == 0)? {
            return Ok(answer);
        }
        if !more || len == 0 {
            return Err(ureq::Error::Io(std::io::ErrorKind::UnexpectedEof.into()));
        }
        if got.len() > MAX_ANSWER {
            return Err(bad_answer("the reply is too large"));
        }
    }
}

fn bad_answer(why: &'static str) -> ureq::Error {
    ureq::Error::Io(std::io::Error::other(why))
}

fn read(got: &[u8], ended: bool) -> Result<Option<Answer>, ureq::Error> {
    let Some(at) = got.windows(4).position(|w| w == b"\r\n\r\n") else {
        return Ok(None);
    };
    let head = String::from_utf8_lossy(&got[..at]);
    let mut lines = head.split("\r\n");
    let first = lines.next().unwrap_or("");
    let status = first
        .strip_prefix("HTTP/1.")
        .and_then(|l| l.split(' ').nth(1))
        .and_then(|s| s.parse().ok())
        .ok_or_else(|| bad_answer("the reply is not HTTP"))?;
    let header = |name: &str| {
        head.split("\r\n").skip(1).find_map(|l| {
            let (n, v) = l.split_once(':')?;
            n.trim().eq_ignore_ascii_case(name).then(|| v.trim())
        })
    };
    let keeps_open = first.starts_with("HTTP/1.1")
        && !header("connection").is_some_and(|v| v.to_ascii_lowercase().contains("close"));
    let rest = &got[at + 4..];
    let answer = |body: Vec<u8>, keeps_open| {
        Ok(Some(Answer {
            status,
            body,
            keeps_open,
        }))
    };
    if header("transfer-encoding").is_some_and(|v| v.to_ascii_lowercase().contains("chunked")) {
        return match chunks(rest) {
            Some((body, used)) => answer(body, keeps_open && used == rest.len()),
            None if ended => answer(Vec::new(), false),
            None => Ok(None),
        };
    }
    match header("content-length").map(str::parse::<usize>) {
        Some(Ok(n)) if rest.len() >= n => answer(rest[..n].to_vec(), keeps_open && rest.len() == n),
        Some(Err(_)) => Err(bad_answer("the reply has a bad length")),
        None if status == 204 || status == 304 => answer(Vec::new(), keeps_open),
        _ if ended => answer(rest.to_vec(), false),
        _ => Ok(None),
    }
}

fn chunks(mut rest: &[u8]) -> Option<(Vec<u8>, usize)> {
    let whole = rest.len();
    let mut body = Vec::new();
    loop {
        let line = rest.windows(2).position(|w| w == b"\r\n")?;
        let size = std::str::from_utf8(&rest[..line]).ok()?;
        let size = usize::from_str_radix(size.split(';').next()?.trim(), 16).ok()?;
        rest = &rest[line + 2..];
        if size == 0 {
            let end = rest.windows(2).position(|w| w == b"\r\n")?;
            return (end == 0).then_some((body, whole - rest.len() + 2));
        }
        if size > MAX_ANSWER || rest.len() < size + 2 {
            return None;
        }
        body.extend_from_slice(&rest[..size]);
        rest = &rest[size + 2..];
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn answer(got: &str, ended: bool) -> Option<(u16, Option<String>, bool)> {
        read(got.as_bytes(), ended)
            .unwrap()
            .map(|a| (a.status, a.core_id(), a.keeps_open))
    }

    #[test]
    fn an_answer_is_read_by_length_by_chunks_or_to_the_end() {
        let body = r#"{"core_id":"a"}"#;
        let id = Some("a".to_string());
        let sized = format!("HTTP/1.1 200 OK\r\ncontent-length: 15\r\n\r\n{body}");
        assert_eq!(answer(&sized, false), Some((200, id.clone(), true)));
        assert_eq!(answer(&sized[..sized.len() - 1], false), None);
        let chunked = format!(
            "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nf\r\n{body}\r\n0\r\n\r\n"
        );
        assert_eq!(answer(&chunked, false), Some((200, id.clone(), true)));
        assert_eq!(answer(&chunked[..chunked.len() - 2], false), None);
        let closing = format!("HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n{body}");
        assert_eq!(answer(&closing, false), None);
        assert_eq!(answer(&closing, true), Some((200, id, false)));
        assert_eq!(
            answer("HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n", false),
            Some((404, None, true))
        );
        assert!(read(b"SSH-2.0-x\r\n\r\n", false).is_err());
    }

    #[test]
    fn an_identity_is_kept_once_a_key_was_accepted_and_not_before() {
        let id = Identity::default();
        id.check(None);
        id.settle(Some("a".into())).unwrap();
        assert_eq!(id.known(), None);
        id.answered(401);
        id.settle(Some("b".into())).unwrap();
        id.answered(200);
        assert_eq!(id.known().as_deref(), Some("b"));
        id.answered(401);
        assert_eq!(
            id.settle(Some("a".into()))
                .err()
                .and_then(|e| not_this_core(&e)),
            Some(OTHER_CORE)
        );
        assert!(id.refused());
        assert_eq!(
            id.settle(None).err().and_then(|e| not_this_core(&e)),
            Some(NOT_NAMED)
        );
        id.settle(Some("b".into())).unwrap();
        assert!(!id.refused());
    }

    #[test]
    fn a_pluxy_that_names_no_core_is_used_as_before() {
        let id = Identity::default();
        id.check(None);
        id.settle(None).unwrap();
        id.answered(200);
        id.settle(None).unwrap();
        assert_eq!(id.known(), None);
    }
}
