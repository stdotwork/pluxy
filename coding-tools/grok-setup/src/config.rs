use pluxy_program::Error;
use pluxy_secret::Secret;
use pluxy_transactions::sha256_of;
use pluxy_transactions::toml::toml_edit::{DocumentMut, Item, Table};
use pluxy_transactions::toml::{self, set, table_mut};
use serde_json::{json, Value as Json};

pub const PREFIX: &str = "pluxy/";
pub const LEGACY: &str = "cpa-gui/";
const BACKEND: &str = "responses";
#[derive(Debug, Clone, PartialEq)]
pub struct Model {
    pub model: String,
    pub name: String,
    pub context_window: u64,
    pub reasoning_efforts: Vec<String>,
}

#[derive(Debug)]
pub struct Settings {
    pub base_url: String,
    pub key: Secret,
    pub default: String,
    pub models: Vec<Model>,
    pub web_search: Option<String>,
    pub session_summary: Option<String>,
}

const REFUSAL: &str = "this is not a Grok Build config: ";

fn refuse(why: impl std::fmt::Display) -> Error {
    toml::refuse(REFUSAL, why)
}

pub fn alias(model: &str) -> String {
    format!("{PREFIX}{model}")
}

fn table_at<'a>(t: &'a Table, key: &str, name: &str) -> Result<Option<&'a Table>, Error> {
    toml::table_at(t, key, name, REFUSAL)
}

pub fn parse(bytes: Option<&[u8]>) -> Result<DocumentMut, Error> {
    let doc = toml::read(bytes, REFUSAL)?;
    let root = doc.as_table();
    if let Some(models) = table_at(root, "models", "models")? {
        match models.get("default") {
            None => {}
            Some(i) if i.as_str().is_some() => {}
            Some(_) => return Err(refuse("models.default is not a string")),
        }
    }
    if let Some(model) = table_at(root, "model", "model")? {
        for (k, i) in model.iter() {
            if k.starts_with(PREFIX) && !matches!(i, Item::Table(_)) {
                return Err(refuse(format!("model.\"{k}\" is not a table")));
            }
        }
    }
    Ok(doc)
}

pub fn apply(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let mut doc = parse(before)?;
    let root = doc.as_table_mut();
    set(
        table_mut(root, "models", false),
        "default",
        alias(&s.default),
    );
    let listed: Vec<String> = s.models.iter().map(|m| alias(&m.model)).collect();
    let roles = table_mut(root, "models", false);
    for (role, want) in [
        ("web_search", &s.web_search),
        ("session_summary", &s.session_summary),
    ] {
        point(roles, role, want.as_deref(), &listed);
    }
    let entries = table_mut(root, "model", true);
    let stale: Vec<String> = entries
        .iter()
        .map(|(k, _)| k.to_string())
        .filter(|k| k.starts_with(PREFIX) && !listed.contains(k))
        .collect();
    for k in stale {
        entries.remove(&k);
    }
    for (m, a) in s.models.iter().zip(&listed) {
        let e = table_mut(entries, a, false);
        set(e, "model", m.model.as_str());
        set(e, "base_url", s.base_url.as_str());
        set(e, "name", m.name.as_str());
        set(e, "api_key", s.key.expose());
        set(e, "api_backend", BACKEND);
        set(e, "context_window", m.context_window as i64);
        if m.reasoning_efforts.is_empty() {
            e.remove("reasoning_efforts");
        } else {
            set(
                e,
                "reasoning_efforts",
                m.reasoning_efforts
                    .iter()
                    .collect::<toml::toml_edit::Array>(),
            );
        }
    }
    Ok(doc.to_string().into_bytes())
}

fn point(models: &mut Table, role: &str, want: Option<&str>, listed: &[String]) {
    let gone = match models.get(role).map(Item::as_str) {
        None => true,
        Some(Some(now)) => now.starts_with(PREFIX) && !listed.iter().any(|l| l == now),
        Some(None) => false,
    };
    match want {
        _ if !gone => {}
        Some(model) => set(models, role, alias(model)),
        None => {
            models.remove(role);
        }
    }
}

pub fn read_back(bytes: Option<&[u8]>, base_url: Option<&str>) -> Result<Json, Error> {
    let doc = parse(bytes)?;
    let root = doc.as_table();
    let s = |t: &Table, k: &str| {
        t.get(k)
            .and_then(Item::as_str)
            .filter(|v| !v.is_empty())
            .map(str::to_string)
    };
    let default = root
        .get("models")
        .and_then(Item::as_table)
        .and_then(|m| s(m, "default"));
    let entries = root.get("model").and_then(Item::as_table);
    let ours: Vec<(&str, &Table)> = entries
        .into_iter()
        .flat_map(|t| t.iter())
        .filter(|(k, _)| k.starts_with(PREFIX))
        .filter_map(|(k, i)| Some((k, i.as_table()?)))
        .collect();
    let legacy = entries
        .into_iter()
        .flat_map(|t| t.iter())
        .filter(|(k, _)| k.starts_with(LEGACY))
        .count();
    let model_of =
        |k: &str, t: &Table| s(t, "model").unwrap_or_else(|| k[PREFIX.len()..].to_string());
    let chosen = default
        .as_deref()
        .and_then(|d| ours.iter().find(|(k, _)| *k == d));
    let pointed = chosen.and_then(|(_, t)| s(t, "base_url"));
    let key = chosen.and_then(|(_, t)| s(t, "api_key"));
    let whole = |t: &Table| {
        s(t, "model").is_some()
            && s(t, "api_backend").as_deref() == Some(BACKEND)
            && s(t, "api_key").is_some()
            && s(t, "base_url") == pointed
    };
    let want = base_url.map(base_url_of);
    let state = if ours.is_empty() {
        "not-configured"
    } else if pointed.is_some()
        && want.as_ref().is_none_or(|w| Some(w) == pointed.as_ref())
        && ours.iter().all(|(_, t)| whole(t))
    {
        "configured"
    } else {
        "needs-update"
    };
    Ok(json!({
        "state": state,
        "base_url": pointed,
        "key_set": key.is_some(),
        "key_sha256": sha256_of(key.as_deref().map(str::as_bytes)),
        "default": default,
        "model": chosen.map(|(k, t)| model_of(k, t)),
        "models": ours.iter().map(|(k, t)| json!({
            "model": model_of(k, t),
            "name": s(t, "name"),
            "context_window": t.get("context_window").and_then(Item::as_integer),
            "reasoning_efforts": t
                .get("reasoning_efforts")
                .and_then(Item::as_array)
                .map(|a| a.iter().filter_map(|v| v.as_str()).collect::<Vec<_>>())
                .unwrap_or_default(),
        })).collect::<Vec<_>>(),
        "legacy": legacy,
    }))
}

pub fn base_url_of(address: &str) -> String {
    let a = address.trim_end_matches('/');
    if a.ends_with("/v1") {
        a.to_string()
    } else {
        format!("{a}/v1")
    }
}

pub fn merge(
    original: Option<&[u8]>,
    applied: Option<&[u8]>,
    current: &[u8],
) -> Result<Option<Vec<u8>>, Error> {
    toml::merge(parse, original, applied, current)
}

pub struct Checked;

impl pluxy_transactions::Merge for Checked {
    fn leaves(&self, _target: usize, bytes: &[u8]) -> Option<Vec<(Vec<String>, Json)>> {
        leaves(bytes)
    }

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
        match current {
            None => Ok(None),
            Some(cur) => merge(original, applied, cur),
        }
    }
}

pub fn leaves(bytes: &[u8]) -> Option<Vec<(Vec<String>, Json)>> {
    toml::leaves(parse, bytes)
}
