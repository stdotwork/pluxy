use pluxy_program::Error;
use serde_json::{Map, Value};

pub trait Merge {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error>;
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

pub struct Json;

impl Json {
    pub fn parse(bytes: &[u8]) -> Result<Value, Error> {
        serde_json::from_slice(bytes)
            .map_err(|e| Error::invalid_request(format!("the file is not JSON: {e}")))
    }

    pub fn render(v: &Value) -> Result<Vec<u8>, Error> {
        let mut s = serde_json::to_string_pretty(v)
            .map_err(|e| Error::internal(format!("cannot write JSON: {e}")))?;
        s.push('\n');
        Ok(s.into_bytes())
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
        merge_value(o.as_ref(), a.as_ref(), Some(&c))
            .map(|v| Json::render(&v))
            .transpose()
    }
}
