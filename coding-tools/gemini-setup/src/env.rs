use pluxy_program::Error;
use pluxy_transactions::Merge;

pub const API_KEY: &str = "GEMINI_API_KEY";
pub const BASE_URL: &str = "GOOGLE_GEMINI_BASE_URL";
pub const MODEL: &str = "GEMINI_MODEL";
const KEYS: [&str; 3] = [API_KEY, BASE_URL, MODEL];

fn not_env(why: impl std::fmt::Display) -> Error {
    Error::invalid_request(format!("this is not an .env file Gemini CLI reads: {why}"))
}

fn text(bytes: Option<&[u8]>) -> Result<&str, Error> {
    match bytes {
        None => Ok(""),
        Some(b) => {
            if b.starts_with(b"\xEF\xBB\xBF") {
                return Err(not_env(
                    "the file starts with a byte order mark (BOM): save it without one",
                ));
            }
            std::str::from_utf8(b).map_err(|_| not_env("the file is not UTF-8 text"))
        }
    }
}

struct Assignment<'a> {
    prefix: &'a str,
    key: &'a str,
    raw: &'a str,
}

fn assignment(line: &str) -> Option<Assignment<'_>> {
    let line = line.strip_suffix('\r').unwrap_or(line);
    let indent = line.len() - line.trim_start().len();
    let body = &line[indent..];
    let (export, rest) = match body.strip_prefix("export") {
        Some(r) if r.starts_with([' ', '\t']) => (true, r.trim_start()),
        _ => (false, body),
    };
    let (key, raw) = rest.split_once('=')?;
    let key = key.trim_end();
    let valid = !key.is_empty()
        && key
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '.' | '-'));
    let prefix_len = indent + if export { body.len() - rest.len() } else { 0 };
    valid.then_some(Assignment {
        prefix: &line[..prefix_len],
        key,
        raw,
    })
}

fn value_of(raw: &str) -> Result<String, Error> {
    let r = raw.trim();
    for quote in ['"', '\'', '`'] {
        if let Some(rest) = r.strip_prefix(quote) {
            return match rest.find(quote) {
                Some(end) => Ok(rest[..end].to_string()),
                None => Err(not_env("a value runs over several lines")),
            };
        }
    }
    let end = r
        .match_indices('#')
        .find(|(i, _)| *i == 0 || r[..*i].ends_with([' ', '\t']))
        .map_or(r.len(), |(i, _)| i);
    Ok(r[..end].trim_end().to_string())
}

pub fn check(bytes: Option<&[u8]>) -> Result<(), Error> {
    for line in text(bytes)?.lines() {
        if let Some(a) = assignment(line) {
            value_of(a.raw)?;
        }
    }
    Ok(())
}

fn lookup<'a>(bytes: Option<&'a [u8]>, key: &str) -> Result<Option<(&'a str, String)>, Error> {
    let mut found = None;
    for line in text(bytes)?.lines() {
        if let Some(a) = assignment(line).filter(|a| a.key == key) {
            found = Some((a.raw, value_of(a.raw)?));
        }
    }
    Ok(found)
}

pub fn get(bytes: Option<&[u8]>, key: &str) -> Result<Option<String>, Error> {
    Ok(lookup(bytes, key)?.map(|(_, value)| value))
}

fn eol(source: &str) -> &'static str {
    let lines = source.matches('\n').count();
    if source.matches("\r\n").count() * 2 > lines {
        "\r\n"
    } else {
        "\n"
    }
}

fn rewrite(source: &str, key: &str, value: Option<&str>) -> String {
    let nl = eol(source);
    let mut out = String::with_capacity(source.len() + 64);
    let mut seen = false;
    for piece in source.split_inclusive('\n') {
        let line = piece.trim_end_matches(['\n', '\r']);
        let ending = &piece[line.len()..];
        match assignment(line).filter(|a| a.key == key) {
            Some(a) => {
                if let Some(v) = value {
                    out.push_str(&format!("{}{key}={v}{ending}", a.prefix));
                }
                seen = true;
            }
            None => out.push_str(piece),
        }
    }
    if let (false, Some(v)) = (seen, value) {
        if !out.is_empty() && !out.ends_with('\n') {
            out.push_str(nl);
        }
        out.push_str(&format!("{key}={v}{nl}"));
    }
    out
}

pub fn plain(value: &str) -> bool {
    !value.is_empty()
        && !value.chars().any(|c| {
            c.is_whitespace() || c.is_control() || matches!(c, '"' | '\'' | '`' | '#' | '\\' | '$')
        })
}

pub fn apply(before: Option<&[u8]>, values: &[(&str, &str); 3]) -> Result<Vec<u8>, Error> {
    check(before)?;
    let mut out = text(before)?.to_string();
    for (key, value) in values {
        out = rewrite(&out, key, Some(value));
    }
    Ok(out.into_bytes())
}

pub struct Checked;

impl Merge for Checked {
    fn merge(
        &self,
        _target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        check(current)?;
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let Some(current) = current else {
            return Ok(None);
        };
        let mut out = text(Some(current))?.to_string();
        for key in KEYS {
            let untouched = get(Some(out.as_bytes()), key)? == get(applied, key)?;
            if untouched {
                let before = lookup(original, key)?.map(|(raw, _)| raw);
                out = rewrite(&out, key, before);
            }
        }
        if original.is_none() && out.trim().is_empty() {
            return Ok(None);
        }
        Ok(Some(out.into_bytes()))
    }
}

pub fn names(source: &str) -> Vec<(String, String)> {
    let mut out: Vec<(String, String)> = Vec::new();
    for line in source.lines() {
        if let Some(a) = assignment(line) {
            if let Ok(v) = value_of(a.raw) {
                match out.iter_mut().find(|(k, _)| k == a.key) {
                    Some(slot) => slot.1 = v,
                    None => out.push((a.key.to_string(), v)),
                }
            }
        }
    }
    out
}
