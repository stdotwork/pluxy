use crate::YAML;
use pluxy_program::Error;
use pluxy_secret::Secret;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};

pub const BASE: &str = "openai-api-base";
pub const KEY: &str = "openai-api-key";
pub const MODEL: &str = "model";
pub const PREFIX: &str = "openai/";

pub struct Settings {
    pub base_url: String,
    pub key: Secret,
    pub model: String,
}

pub fn base_url_of(core: &str) -> String {
    let core = core.trim_end_matches('/');
    if core.ends_with("/v1") {
        core.to_string()
    } else {
        format!("{core}/v1")
    }
}

pub fn check(cfg: &Value) -> Result<(), Error> {
    for k in [BASE, KEY, MODEL] {
        match cfg.get(k) {
            None | Some(Value::Null) | Some(Value::String(_)) => {}
            Some(_) => {
                return Err(Error::invalid_request(format!(
                    "the file's {k} is not text"
                )))
            }
        }
    }
    Ok(())
}

pub fn apply(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let cur = YAML.parse(before)?;
    check(&cur)?;
    let mut want = cur.clone();
    let root = want.as_object_mut().expect("a parsed file is a mapping");
    root.insert(BASE.into(), json!(s.base_url));
    root.insert(KEY.into(), json!(s.key.expose()));
    root.insert(MODEL.into(), json!(format!("{PREFIX}{}", s.model)));
    YAML.edit(before, &cur, &want)
}

pub fn read_back(bytes: Option<&[u8]>, base_url: Option<&str>) -> Result<Value, Error> {
    let cfg = YAML.parse(bytes)?;
    check(&cfg)?;
    let text = |k: &str| cfg.get(k).and_then(Value::as_str);
    let base = text(BASE);
    let key = text(KEY).filter(|k| !k.is_empty());
    let model = text(MODEL)
        .and_then(|m| m.strip_prefix(PREFIX))
        .filter(|m| !m.is_empty());
    let base_ok = match (base, base_url) {
        (Some(a), Some(want)) => a == base_url_of(want),
        (Some(a), None) => !a.is_empty(),
        _ => false,
    };
    let state = if base.is_none() {
        "not-configured"
    } else if base_ok && key.is_some() && model.is_some() {
        "configured"
    } else {
        "needs-update"
    };
    Ok(json!({
        "state": state,
        "base_url": base,
        "key_set": key.is_some(),
        "key_sha256": sha256_of(key.map(str::as_bytes)),
        "model": model,
    }))
}
