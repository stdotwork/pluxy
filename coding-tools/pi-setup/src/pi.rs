use pluxy_program::Error;
use pluxy_secret::Secret;
use pluxy_transactions::{merge_value, sha256_of, Json, Merge};
use serde_json::{json, Map, Value};

pub const FOLDER: &str = "pluxy-provider";
pub const ENTRY: &str = "./pluxy-provider";

pub const OLD_FOLDER: &str = "pluxy-cliproxyapi-provider";

const LEGACY: &str = "npm:@router-for-me/pi-cliproxyapi-provider";

pub const PROVIDER: &str = "pluxy";

pub struct Settings {
    pub base_url: String,
    pub key: Secret,
    pub model: String,
}

fn object(bytes: Option<&[u8]>, name: &str) -> Result<Map<String, Value>, Error> {
    let Some(b) = bytes else {
        return Ok(Map::new());
    };
    if b.starts_with(b"\xef\xbb\xbf") {
        return Err(Error::invalid_request(format!(
            "{name} starts with a byte order mark: save it as plain UTF-8 first"
        )));
    }
    match Json::parse(b).map_err(|e| Error::invalid_request(format!("{name}: {}", e.message)))? {
        Value::Object(m) => Ok(m),
        _ => Err(Error::invalid_request(format!(
            "{name} does not hold a JSON object"
        ))),
    }
}

fn string_or_absent(m: &Map<String, Value>, key: &str, name: &str) -> Result<(), Error> {
    match m.get(key) {
        None | Some(Value::String(_)) => Ok(()),
        Some(_) => Err(Error::invalid_request(format!(
            "{name}: {key} is not a string"
        ))),
    }
}

fn source(entry: &Value) -> Option<&str> {
    match entry {
        Value::String(s) => Some(s),
        Value::Object(o) => o.get("source").and_then(Value::as_str),
        _ => None,
    }
}

fn names(entry: &Value, folder: &str) -> bool {
    source(entry).is_some_and(|s| {
        let s = s.trim().trim_end_matches('/');
        s.strip_prefix("./").unwrap_or(s) == folder
    })
}

pub fn is_ours(entry: &Value) -> bool {
    names(entry, FOLDER) || names(entry, OLD_FOLDER)
}

pub fn is_legacy(entry: &Value) -> bool {
    source(entry).is_some_and(|s| {
        let s = s.trim();
        s == LEGACY || s.strip_prefix(LEGACY).is_some_and(|v| v.starts_with('@'))
    })
}

fn settings_object(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    const NAME: &str = "settings.json";
    let m = object(bytes, NAME)?;
    match m.get("packages") {
        None => {}
        Some(Value::Array(a)) if a.iter().all(|e| source(e).is_some()) => {}
        Some(_) => {
            return Err(Error::invalid_request(
                "settings.json: packages is not a list of package sources",
            ))
        }
    }
    for k in ["defaultProvider", "defaultModel"] {
        string_or_absent(&m, k, NAME)?;
    }
    Ok(m)
}

pub const CONFIG: &str = "pluxy.json";
pub const OLD_CONFIG: &str = "cliproxyapi.json";

fn named_config(bytes: Option<&[u8]>, name: &str) -> Result<Map<String, Value>, Error> {
    let m = object(bytes, name)?;
    for k in ["baseUrl", "apiKey", "providerId"] {
        string_or_absent(&m, k, name)?;
    }
    Ok(m)
}

fn config_object(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    named_config(bytes, CONFIG)
}

pub fn check_files(
    config: Option<&[u8]>,
    settings: Option<&[u8]>,
    name: &str,
) -> Result<(), Error> {
    named_config(config, name)?;
    settings_object(settings).map(|_| ())
}

pub fn provider_of(config: Option<&[u8]>) -> Result<String, Error> {
    config_object(config).map(|m| provider_in(&m))
}

fn provider_in(m: &Map<String, Value>) -> String {
    m.get("providerId")
        .and_then(Value::as_str)
        .map(str::trim)
        .filter(|p| !p.is_empty())
        .unwrap_or(PROVIDER)
        .to_string()
}

pub fn base_url_of(base: &str) -> String {
    let b = base.trim_end_matches('/');
    b.strip_suffix("/v1").unwrap_or(b).to_string()
}

pub fn apply_config(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let mut m = config_object(before)?;
    m.insert("baseUrl".into(), json!(s.base_url));
    m.insert("apiKey".into(), json!(s.key.expose()));
    Json::render(&Value::Object(m))
}

pub fn apply_settings(
    before: Option<&[u8]>,
    s: &Settings,
    provider: &str,
) -> Result<Vec<u8>, Error> {
    let mut m = settings_object(before)?;
    let mut packages: Vec<Value> = m
        .get("packages")
        .and_then(Value::as_array)
        .cloned()
        .unwrap_or_default()
        .into_iter()
        .filter(|e| !is_legacy(e) && !names(e, OLD_FOLDER))
        .collect();
    if !packages.iter().any(|e| names(e, FOLDER)) {
        packages.push(json!(ENTRY));
    }
    m.insert("packages".into(), Value::Array(packages));
    m.insert("defaultProvider".into(), json!(provider));
    m.insert("defaultModel".into(), json!(s.model));
    Json::render(&Value::Object(m))
}

pub fn uninstall_settings(before: Option<&[u8]>) -> Result<Option<Vec<u8>>, Error> {
    let mut m = settings_object(before)?;
    let Some(Value::Array(packages)) = m.get_mut("packages") else {
        return Ok(before.map(<[u8]>::to_vec));
    };
    if !packages.iter().any(is_ours) {
        return Ok(before.map(<[u8]>::to_vec));
    }
    packages.retain(|e| !is_ours(e));
    Json::render(&Value::Object(m)).map(Some)
}

pub fn registered(settings: Option<&[u8]>, folder: &str) -> Result<bool, Error> {
    Ok(settings_object(settings)?
        .get("packages")
        .and_then(Value::as_array)
        .is_some_and(|p| p.iter().any(|e| names(e, folder))))
}

pub fn read_back(
    config: Option<&[u8]>,
    settings: Option<&[u8]>,
    base_url: Option<&str>,
    adapter_ready: bool,
    name: &str,
) -> Result<Value, Error> {
    let c = named_config(config, name)?;
    let st = settings_object(settings)?;
    let provider = provider_in(&c);
    let packages = st.get("packages").and_then(Value::as_array);
    let registered = packages.is_some_and(|p| p.iter().any(|e| names(e, FOLDER)));
    let old_names = packages.is_some_and(|p| p.iter().any(|e| names(e, OLD_FOLDER)));
    let legacy = packages.is_some_and(|p| p.iter().any(is_legacy));
    let file_url = c.get("baseUrl").and_then(Value::as_str);
    let key = c
        .get("apiKey")
        .and_then(Value::as_str)
        .filter(|k| !k.is_empty());
    let default_provider = st.get("defaultProvider").and_then(Value::as_str);
    let model = st.get("defaultModel").and_then(Value::as_str);
    let url_ok = match (file_url, base_url) {
        (Some(f), Some(b)) => base_url_of(f) == base_url_of(b),
        (Some(_), None) => true,
        _ => false,
    };
    let state = if !registered && old_names {
        "needs-update"
    } else if !registered {
        "not-configured"
    } else if adapter_ready
        && url_ok
        && key.is_some()
        && default_provider == Some(provider.as_str())
        && model.is_some_and(|m| !m.is_empty())
    {
        "configured"
    } else {
        "needs-update"
    };
    Ok(json!({
        "state": state,
        "base_url": file_url,
        "key_set": key.is_some(),
        "key_sha256": sha256_of(key.map(str::as_bytes)),
        "provider": provider,
        "default_provider": default_provider,
        "model": model,
        "registered": registered,
        "legacy": legacy,
    }))
}

pub struct PiMerge;

impl Merge for PiMerge {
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
        if applied.is_none() {
            return Ok(if original.is_none() {
                None
            } else {
                current.map(<[u8]>::to_vec)
            });
        }
        let Some(current) = current else {
            return Ok(None);
        };
        let parse = |b: Option<&[u8]>| b.map(Json::parse).transpose();
        let (o, a, c) = (parse(original)?, parse(applied)?, Json::parse(current)?);
        let Some(mut merged) = merge_value(o.as_ref(), a.as_ref(), Some(&c)) else {
            return Ok(None);
        };
        let entries = |v: Option<&Value>| -> Vec<Value> {
            v.and_then(|v| v["packages"].as_array())
                .cloned()
                .unwrap_or_default()
        };
        let (from_original, from_applied) = (entries(o.as_ref()), entries(a.as_ref()));
        if let Some(packages) = merged.get_mut("packages").and_then(Value::as_array_mut) {
            packages.retain(|e| !is_ours(e));
            for e in from_original {
                if !is_ours(&e) && !from_applied.contains(&e) && !packages.contains(&e) {
                    packages.push(e);
                }
            }
        }
        Json::render(&merged).map(Some)
    }
}

pub struct UndoMigration;

impl Merge for UndoMigration {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        if target != 1 || current.is_none() {
            return Json.merge(target, original, applied, current);
        }
        let before = Value::Object(settings_object(original)?);
        let written = Value::Object(settings_object(applied)?);
        let now = Value::Object(settings_object(current)?);
        let Some(mut merged) = merge_value(Some(&before), Some(&written), Some(&now)) else {
            return Ok(None);
        };
        if let Some(packages) = merged
            .get_mut("packages")
            .and_then(Value::as_array_mut)
            .filter(|packages| packages.iter().any(|entry| names(entry, FOLDER)))
        {
            let old = before["packages"]
                .as_array()
                .map(Vec::as_slice)
                .unwrap_or_default();
            let new = written["packages"]
                .as_array()
                .map(Vec::as_slice)
                .unwrap_or_default();
            packages.retain(|e| !new.contains(e) || old.contains(e));
            for e in old {
                if !new.contains(e) && !packages.contains(e) {
                    packages.push(e.clone());
                }
            }
        }
        if merged == now {
            return Ok(current.map(<[u8]>::to_vec));
        }
        Json::render_like(&merged, current).map(Some)
    }
}
