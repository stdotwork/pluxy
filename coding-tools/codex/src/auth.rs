use pluxy_program::Error;
use pluxy_secret::Secret;
use pluxy_transactions::{Json, Merge};
use serde_json::{Map, Value};

pub const FILE: &str = "auth.json";
const REFUSAL: &str = "this is not a Codex sign-in file: ";
const KEY: &str = "OPENAI_API_KEY";
const API_KEY_MODE: &str = "apikey";

#[derive(Default)]
pub struct Sign {
    pub key: Option<String>,
}

fn present(image: Option<&[u8]>) -> Option<&[u8]> {
    image.filter(|b| !b.iter().all(u8::is_ascii_whitespace))
}

pub fn parse(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    let Some(bytes) = present(bytes) else {
        return Ok(Map::new());
    };
    match Json::parse(bytes)? {
        Value::Object(root) => Ok(root),
        _ => Err(Error::invalid_request(format!(
            "{REFUSAL}the file is not a JSON object"
        ))),
    }
}

pub fn apply(before: Option<&[u8]>, key: &Secret) -> Result<Vec<u8>, Error> {
    let mut root = parse(before)?;
    root.insert("auth_mode".into(), Value::String(API_KEY_MODE.into()));
    root.insert(KEY.into(), Value::String(key.expose().to_string()));
    Json::render_like(&Value::Object(root), before)
}

pub fn read(bytes: Option<&[u8]>) -> Result<Sign, Error> {
    let root = parse(bytes)?;
    let key = root
        .get(KEY)
        .and_then(Value::as_str)
        .filter(|k| !k.is_empty())
        .filter(|_| {
            root.get("auth_mode")
                .and_then(Value::as_str)
                .is_none_or(|m| m == API_KEY_MODE)
        })
        .map(str::to_string);
    Ok(Sign { key })
}

pub struct Checked;

impl Merge for Checked {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let now = parse(current)?;
        let Some(cur) = present(current) else {
            return Ok(None);
        };
        if now.get(KEY) != parse(applied)?.get(KEY) {
            return Ok(Some(cur.to_vec()));
        }
        Json.merge(target, present(original), present(applied), Some(cur))
    }
}
