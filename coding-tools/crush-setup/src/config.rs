use pluxy_program::Error;
use pluxy_secret::Secret;
use pluxy_transactions::{sha256_of, Json, Merge};
use serde_json::{json, Map, Value};

pub const SCHEMA: &str = "https://charm.land/crush.json";
pub const PROVIDER: &str = "pluxy";
pub const TYPE: &str = "openai-compat";
const ROLES: [&str; 2] = ["large", "small"];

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

fn not_crush(why: impl std::fmt::Display) -> Error {
    Error::invalid_request(format!("this is not a Crush config: {why}"))
}

fn object<'a>(
    root: &'a Map<String, Value>,
    path: &[&str],
) -> Result<Option<&'a Map<String, Value>>, Error> {
    let mut at = root;
    for (i, k) in path.iter().enumerate() {
        match at.get(*k) {
            None => return Ok(None),
            Some(Value::Object(o)) => at = o,
            Some(_) => {
                return Err(not_crush(format!(
                    "{} is not an object",
                    path[..=i].join(".")
                )))
            }
        }
    }
    Ok(Some(at))
}

pub fn parse(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    let Some(bytes) = bytes.filter(|b| !b.iter().all(u8::is_ascii_whitespace)) else {
        return Ok(Map::new());
    };
    if bytes.starts_with(b"\xEF\xBB\xBF") {
        return Err(not_crush(
            "the file starts with a byte order mark (BOM): save it without one",
        ));
    }
    let Value::Object(root) = Json::parse(bytes)? else {
        return Err(not_crush("the file is not a JSON object"));
    };
    match root.get("$schema") {
        None => {}
        Some(Value::String(s)) if s == SCHEMA => {}
        Some(other) => {
            return Err(not_crush(format!(
                "the file names another schema ({other}), not {SCHEMA}"
            )))
        }
    }
    object(&root, &["providers", PROVIDER])?;
    for role in ROLES {
        object(&root, &["models", role])?;
    }
    Ok(root)
}

fn connectable(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    let root = parse(bytes)?;
    if object(&root, &["providers", PROVIDER])?.and_then(|p| p.get("disable"))
        == Some(&Value::Bool(true))
    {
        return Err(Error::invalid_request(
            "Crush has pluxy disabled. Set providers.pluxy.disable to false in crush.json before connecting.",
        ));
    }
    Ok(root)
}

pub fn apply(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let mut root = connectable(before)?;
    if !root.contains_key("$schema") {
        let rest = std::mem::take(&mut root);
        root.insert("$schema".into(), json!(SCHEMA));
        root.extend(rest);
    }
    let providers = root
        .entry("providers")
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .expect("parse checked providers");
    let mut p = providers
        .get(PROVIDER)
        .and_then(Value::as_object)
        .cloned()
        .unwrap_or_default();
    p.insert("name".into(), json!(PROVIDER));
    p.insert("type".into(), json!(TYPE));
    p.insert("base_url".into(), json!(s.base_url));
    p.insert("api_key".into(), json!(s.key.expose()));
    p.insert("discover_models".into(), json!(true));
    providers.insert(PROVIDER.into(), Value::Object(p));
    let models = root
        .entry("models")
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .ok_or_else(|| not_crush("models is not an object"))?;
    for role in ROLES {
        let mut m = match models.get(role).and_then(Value::as_object) {
            Some(old) if old.get("provider") == Some(&json!(PROVIDER)) => old.clone(),
            _ => Map::new(),
        };
        m.insert("model".into(), json!(s.model));
        m.insert("provider".into(), json!(PROVIDER));
        models.insert(role.into(), Value::Object(m));
    }
    Json::render_like(&Value::Object(root), before)
}

pub fn read_back(bytes: Option<&[u8]>, base_url: Option<&str>) -> Result<Value, Error> {
    let root = connectable(bytes)?;
    let p = object(&root, &["providers", PROVIDER])?;
    let text = |k: &str| p.and_then(|p| p.get(k)).and_then(Value::as_str);
    let url = text("base_url");
    let key = text("api_key").filter(|k| !k.is_empty());
    let large = object(&root, &["models", "large"])?;
    let ours = large.filter(|l| l.get("provider") == Some(&json!(PROVIDER)));
    let model = ours
        .and_then(|l| l.get("model"))
        .and_then(Value::as_str)
        .filter(|m| !m.is_empty());
    let url_ok = match (url, base_url) {
        (Some(u), Some(want)) => u == base_url_of(want),
        (Some(u), None) => !u.is_empty(),
        _ => false,
    };
    let state = if p.is_none() {
        "not-configured"
    } else if url_ok && key.is_some() && text("type") == Some(TYPE) && model.is_some() {
        "configured"
    } else {
        "needs-update"
    };
    Ok(json!({
        "state": state,
        "base_url": url,
        "key_set": key.is_some(),
        "key_sha256": sha256_of(key.map(str::as_bytes)),
        "model": model,
    }))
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
        parse(current)?;
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let norm = |b: Option<&[u8]>| -> Option<Vec<u8>> {
            b.map(|s| {
                if s.iter().all(u8::is_ascii_whitespace) {
                    b"{}".to_vec()
                } else {
                    s.to_vec()
                }
            })
        };
        Json.merge(
            target,
            norm(original).as_deref(),
            norm(applied).as_deref(),
            norm(current).as_deref(),
        )
    }
}
