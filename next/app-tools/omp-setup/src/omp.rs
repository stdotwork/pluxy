use crate::YAML;
use pluxy_program::Error;
use pluxy_secret::Secret;
use serde_json::{json, Map, Value};

pub const PROVIDER: &str = "pluxy";
pub const LEGACY_PROVIDER: &str = "easy-cliproxyapi";
pub const API: &str = "openai-responses";
pub const DISCOVERY: &str = "openai-models-list";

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

fn mapping<'a>(v: &'a Value, k: &str, what: &str) -> Result<Option<&'a Map<String, Value>>, Error> {
    match v.get(k) {
        None | Some(Value::Null) => Ok(None),
        Some(Value::Object(m)) => Ok(Some(m)),
        Some(_) => Err(Error::invalid_request(format!("{what} is not a mapping"))),
    }
}

fn provider(models: &Value) -> Result<Option<&Map<String, Value>>, Error> {
    let Some(providers) = mapping(models, "providers", "the models file's providers")? else {
        return Ok(None);
    };
    let Some(p) = providers.get(PROVIDER).filter(|p| !p.is_null()) else {
        return Ok(None);
    };
    let p = p.as_object().ok_or_else(|| {
        Error::invalid_request("the models file's pluxy provider is not a mapping")
    })?;
    mapping(
        &Value::Object(p.clone()),
        "discovery",
        "the pluxy provider's discovery",
    )?;
    Ok(Some(p))
}

/// Oh My Pi also takes a list of selectors (fallbacks in order), as Oh My Pi's text form writes
/// them.
fn default_role(config: &Value) -> Result<Option<(String, bool)>, Error> {
    let Some(roles) = mapping(config, "modelRoles", "the settings file's modelRoles")? else {
        return Ok(None);
    };
    let not_text = || {
        Error::invalid_request(
            "the settings file's default model role is not text or a list of text",
        )
    };
    match roles.get("default") {
        None | Some(Value::Null) => Ok(None),
        Some(Value::String(s)) => Ok(Some((s.clone(), true))),
        Some(Value::Array(list)) => {
            let items = list
                .iter()
                .map(|v| v.as_str().ok_or_else(not_text))
                .collect::<Result<Vec<_>, _>>()?;
            Ok(Some((items.join(", "), false)))
        }
        Some(_) => Err(not_text()),
    }
}

fn child<'a>(v: &'a mut Value, k: &str) -> &'a mut Value {
    if v.is_null() {
        *v = json!({});
    }
    let slot = &mut v[k];
    if slot.is_null() {
        *slot = json!({});
    }
    slot
}

pub fn apply_models(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let cur = YAML.parse(before)?;
    provider(&cur)?;
    let mut want = cur.clone();
    let p = child(child(&mut want, "providers"), PROVIDER);
    p["baseUrl"] = json!(s.base_url);
    p["apiKey"] = json!(s.key.expose());
    p["api"] = json!(API);
    child(p, "discovery")["type"] = json!(DISCOVERY);
    YAML.edit(before, &cur, &want)
}

pub fn apply_config(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let cur = YAML.parse(before)?;
    default_role(&cur)?;
    let mut want = cur.clone();
    child(&mut want, "modelRoles")["default"] = json!(format!("{PROVIDER}/{}", s.model));
    YAML.edit(before, &cur, &want)
}

pub fn check(models: Option<&[u8]>, config: Option<&[u8]>) -> Result<(), Error> {
    provider(&YAML.parse(models)?)?;
    default_role(&YAML.parse(config)?)?;
    Ok(())
}

pub fn read_back(
    models: Option<&[u8]>,
    config: Option<&[u8]>,
    base_url: Option<&str>,
) -> Result<Value, Error> {
    let (m, c) = (YAML.parse(models)?, YAML.parse(config)?);
    let p = provider(&m)?;
    let role = default_role(&c)?;
    let legacy = mapping(&m, "providers", "the models file's providers")?
        .is_some_and(|ps| ps.contains_key(LEGACY_PROVIDER));
    let s = |k: &str| p.and_then(|p| p.get(k)).and_then(Value::as_str);
    let base = s("baseUrl");
    let key_set = s("apiKey").is_some_and(|k| !k.is_empty());
    let model = role
        .as_ref()
        .filter(|(_, one)| *one)
        .and_then(|(r, _)| r.strip_prefix(&format!("{PROVIDER}/")))
        .filter(|m| !m.is_empty());
    let discovery = p
        .and_then(|p| p.get("discovery"))
        .and_then(|d| d.get("type"))
        .and_then(Value::as_str);
    let base_ok = match (base, base_url) {
        (Some(b), Some(want)) => b == base_url_of(want),
        (Some(b), None) => !b.is_empty(),
        _ => false,
    };
    let state = if p.is_none() && model.is_none() {
        "not-configured"
    } else if base_ok
        && key_set
        && matches!(s("api"), Some("openai-responses" | "openai-completions"))
        && discovery == Some(DISCOVERY)
        && model.is_some()
    {
        "configured"
    } else {
        "needs-update"
    };
    Ok(json!({
        "state": state,
        "base_url": base,
        "key_set": key_set,
        "model": model,
        "default_role": role.as_ref().map(|(r, _)| r),
        "legacy": legacy,
    }))
}
