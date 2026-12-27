use pluxy_program::Error;
use pluxy_setup::opencode::{applied, provider_url, Settings, NPM, PROVIDER};
pub use pluxy_transactions::jsonc::Doc;
use pluxy_transactions::{
    jsonc::{self, Format},
    merge_value, sha256_of, Merge,
};
use serde_json::{json, Map, Value};

pub const SCHEMA: &str = "https://opencode.ai/config.json";
pub const OLD_PROVIDER: &str = "cpa-gui";

const FORMAT: Format = Format {
    file: "an OpenCode config",
    syntax: "JSON or JSONC OpenCode reads",
    allow_trailing_commas: true,
};

pub fn has_v2_provider(value: &Map<String, Value>) -> bool {
    value
        .get("providers")
        .and_then(Value::as_object)
        .is_some_and(|p| p.contains_key(PROVIDER))
}

fn default_model(m: Option<&Value>) -> (Option<String>, Option<String>) {
    match m {
        Some(Value::String(s)) => (
            Some(s.clone()),
            s.strip_prefix(&format!("{PROVIDER}/")).map(String::from),
        ),
        Some(Value::Object(o)) => {
            let text = |k: &str| o.get(k).and_then(Value::as_str);
            let (p, m) = (text("providerID"), text("model"));
            (
                p.zip(m).map(|(p, m)| format!("{p}/{m}")),
                m.filter(|_| p == Some(PROVIDER)).map(String::from),
            )
        }
        _ => (None, None),
    }
}

pub fn parse(bytes: Option<&[u8]>) -> Result<Doc, Error> {
    let doc = FORMAT.read(bytes)?;
    let value = &doc.value;
    match value.get("$schema") {
        None => {}
        Some(Value::String(s)) if s == SCHEMA => {}
        Some(other) => {
            return Err(FORMAT.invalid(format!(
                "the file names another schema ({other}), not {SCHEMA}"
            )))
        }
    }
    FORMAT.object_at(value, &["provider", PROVIDER, "options"])?;
    if let Some(models) = FORMAT.object_at(value, &["provider", PROVIDER, "models"])? {
        for (id, m) in models {
            if !m.is_object() {
                return Err(
                    FORMAT.invalid(format!("provider.{PROVIDER}.models.{id} is not an object"))
                );
            }
        }
    }
    match value.get("model") {
        None | Some(Value::String(_)) => {}
        Some(Value::Object(m))
            if ["providerID", "model"]
                .iter()
                .all(|k| m.get(*k).is_some_and(Value::is_string)) => {}
        Some(_) => {
            return Err(
                FORMAT.invalid("model is neither provider/model text nor {providerID, model}")
            )
        }
    }
    Ok(doc)
}

pub fn apply(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let doc = parse(before)?;
    if has_v2_provider(&doc.value) {
        return Err(Error::invalid_request(format!(
            "providers.{PROVIDER} (OpenCode 2's own form of the provider) is in this file, and OpenCode would use it instead of what Apply writes: remove it from the file first"
        )));
    }
    let want = applied(&doc.value, s, SCHEMA);
    Ok(doc.edit(&want))
}

pub fn read_back(bytes: Option<&[u8]>, base_url: Option<&str>) -> Result<Value, Error> {
    let root = parse(bytes)?.value;
    let p = FORMAT.object_at(&root, &["provider", PROVIDER])?;
    let empty = Map::new();
    let options = FORMAT
        .object_at(&root, &["provider", PROVIDER, "options"])?
        .unwrap_or(&empty);
    let url = options.get("baseURL").and_then(Value::as_str);
    let key = options
        .get("apiKey")
        .and_then(Value::as_str)
        .filter(|k| !k.is_empty());
    let models: Vec<Value> = FORMAT
        .object_at(&root, &["provider", PROVIDER, "models"])?
        .unwrap_or(&empty)
        .iter()
        .map(|(id, m)| {
            json!({
                "id": id,
                "name": m["name"].as_str().unwrap_or(id),
                "attachment": m["attachment"] == true,
            })
        })
        .collect();
    let (default, ours) = default_model(root.get("model"));
    let v2 = has_v2_provider(&root);
    let state = match p {
        None if !v2 => "not-configured",
        Some(p)
            if key.is_some()
                && !v2
                && p.get("npm") == Some(&json!(NPM))
                && ours
                    .as_deref()
                    .is_some_and(|m| models.iter().any(|x| x["id"] == m))
                && url.is_some()
                && base_url.is_none_or(|b| url == Some(provider_url(b).as_str())) =>
        {
            "configured"
        }
        _ => "needs-update",
    };
    Ok(json!({
        "state": state,
        "base_url": url,
        "key_set": key.is_some(),
        "key_sha256": sha256_of(key.map(str::as_bytes)),
        "model": ours,
        "default_model": default,
        "v2_provider": v2,
        "models": models,
        "old_provider": FORMAT.object_at(&root, &["provider", OLD_PROVIDER])?.is_some(),
    }))
}

pub fn leaves(bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
    jsonc::leaves(parse, bytes)
}

pub struct Checked;

impl Merge for Checked {
    fn leaves(&self, _target: usize, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
        leaves(bytes)
    }

    fn merge(
        &self,
        _target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        jsonc::merge(
            parse,
            merge_value,
            "the merged config is not an object",
            original,
            applied,
            current,
        )
    }
}
