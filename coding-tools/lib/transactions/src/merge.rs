use crate::json_leaves;
use pluxy_program::Error;
use serde::Serialize;
use serde_json::{Map, Value};

pub trait Merge {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error>;

    fn leaves(&self, _target: usize, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
        json_leaves(bytes)
    }
}

pub fn merge_value(
    original: Option<&Value>,
    applied: Option<&Value>,
    current: Option<&Value>,
) -> Option<Value> {
    if current == applied {
        return original.cloned();
    }
    match (
        applied.and_then(Value::as_object),
        current.and_then(Value::as_object),
    ) {
        (Some(a), Some(c)) => {
            let o = original.and_then(Value::as_object);
            let mut keys: Vec<&String> = Vec::new();
            for k in c
                .keys()
                .chain(o.into_iter().flat_map(Map::keys))
                .chain(a.keys())
            {
                if !keys.contains(&k) {
                    keys.push(k);
                }
            }
            let mut merged = Map::new();
            for k in keys {
                if let Some(v) = merge_value(o.and_then(|o| o.get(k)), a.get(k), c.get(k)) {
                    merged.insert(k.clone(), v);
                }
            }
            Some(Value::Object(merged))
        }
        _ => current.cloned(),
    }
}

pub fn merge_lists(
    original: Option<&Value>,
    applied: Option<&Value>,
    current: Option<&Value>,
) -> Option<Value> {
    if current == applied {
        return original.cloned();
    }
    match (applied, current) {
        (Some(Value::Object(a)), Some(Value::Object(c))) => {
            let o = original.and_then(Value::as_object);
            let mut keys: Vec<&String> = Vec::new();
            for k in c
                .keys()
                .chain(o.into_iter().flat_map(Map::keys))
                .chain(a.keys())
            {
                if !keys.contains(&k) {
                    keys.push(k);
                }
            }
            let mut merged = Map::new();
            for k in keys {
                let ov = o.and_then(|o| o.get(k));
                let Some(v) = merge_lists(ov, a.get(k), c.get(k)) else {
                    continue;
                };
                let emptied = match &v {
                    Value::Object(m) => m.is_empty(),
                    Value::Array(l) => l.is_empty(),
                    _ => false,
                };
                if emptied && ov.is_none() && a.contains_key(k) {
                    continue;
                }
                merged.insert(k.clone(), v);
            }
            Some(Value::Object(merged))
        }
        (Some(Value::Array(a)), Some(Value::Array(c))) => {
            let o = original.and_then(Value::as_array);
            let added: Vec<&Value> = a
                .iter()
                .filter(|x| !o.is_some_and(|o| o.contains(x)))
                .collect();
            Some(Value::Array(
                c.iter().filter(|x| !added.contains(x)).cloned().collect(),
            ))
        }
        _ => current.cloned(),
    }
}

pub struct Json;

fn indent_of(bytes: &[u8]) -> Vec<u8> {
    bytes
        .split(|b| *b == b'\n')
        .skip(1)
        .find_map(|line| {
            let n = line
                .iter()
                .take_while(|b| matches!(**b, b' ' | b'\t'))
                .count();
            (n > 0 && n < line.len() && line[n] != b'\r').then(|| line[..n].to_vec())
        })
        .unwrap_or_else(|| b"  ".to_vec())
}

pub fn uses_crlf(bytes: &[u8]) -> bool {
    let lines = bytes.iter().filter(|b| **b == b'\n').count();
    let crlf = bytes.windows(2).filter(|w| w == b"\r\n").count();
    crlf > 0 && crlf * 2 >= lines
}

pub fn keep_line_endings(text: Vec<u8>, like: Option<&[u8]>) -> Vec<u8> {
    if !like.is_some_and(uses_crlf) {
        return text;
    }
    let mut out = Vec::with_capacity(text.len() + text.len() / 16);
    let mut prev = 0u8;
    for b in text {
        if b == b'\n' && prev != b'\r' {
            out.push(b'\r');
        }
        out.push(b);
        prev = b;
    }
    out
}

impl Json {
    pub fn parse(bytes: &[u8]) -> Result<Value, Error> {
        serde_json::from_slice(bytes)
            .map_err(|e| Error::invalid_request(format!("the file is not JSON: {e}")))
    }

    pub fn render(v: &Value) -> Result<Vec<u8>, Error> {
        Json::render_like(v, None)
    }

    pub fn render_like(v: &Value, like: Option<&[u8]>) -> Result<Vec<u8>, Error> {
        let indent = like.map_or_else(|| b"  ".to_vec(), indent_of);
        let mut out = Vec::new();
        let fmt = serde_json::ser::PrettyFormatter::with_indent(&indent);
        v.serialize(&mut serde_json::Serializer::with_formatter(&mut out, fmt))
            .map_err(|e| Error::internal(format!("cannot write JSON: {e}")))?;
        out.push(b'\n');
        Ok(keep_line_endings(out, like))
    }
}

impl Merge for Json {
    fn merge(
        &self,
        _target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let Some(current) = current else {
            return Ok(None);
        };
        let parse = |b: Option<&[u8]>| b.map(Json::parse).transpose();
        let (o, a, c) = (parse(original)?, parse(applied)?, Json::parse(current)?);
        match merge_value(o.as_ref(), a.as_ref(), Some(&c)) {
            Some(v) if v == c => Ok(Some(current.to_vec())),
            merged => merged
                .map(|v| Json::render_like(&v, Some(current)))
                .transpose(),
        }
    }
}
