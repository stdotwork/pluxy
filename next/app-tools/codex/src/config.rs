use crate::auth::Sign;
use pluxy_program::Error;
use pluxy_transactions::sha256_of;
use pluxy_transactions::toml::toml_edit::{DocumentMut, Item, Table};
use pluxy_transactions::toml::{self, set, table_mut};
use serde_json::{json, Value as Json};

const BUILT_IN: &str = "openai";
const EARLIER_PROVIDER: &str = "pluxy";
const KEYCHAIN: &str = "keyring";

#[derive(Debug, Clone, PartialEq)]
pub struct Agents {
    pub enabled: bool,
    pub max_threads: Option<u64>,
    pub model: String,
    pub effort: String,
    pub interrupt: bool,
}

impl Agents {
    pub fn codex_default() -> Agents {
        Agents {
            enabled: true,
            max_threads: None,
            model: String::new(),
            effort: String::new(),
            interrupt: true,
        }
    }
}

#[derive(Debug)]
pub struct Settings {
    pub base_url: String,
    pub model: String,
    pub catalog: Option<String>,
    pub agents: Agents,
}

const REFUSAL: &str = "these are not Codex settings: ";

fn refuse(why: impl std::fmt::Display) -> Error {
    toml::refuse(REFUSAL, why)
}

fn table_at<'a>(t: &'a Table, key: &str, name: &str) -> Result<Option<&'a Table>, Error> {
    toml::table_at(t, key, name, REFUSAL)
}

pub fn parse(bytes: Option<&[u8]>) -> Result<DocumentMut, Error> {
    let doc = toml::read(bytes, REFUSAL)?;
    let root = doc.as_table();
    table_at(root, "model_providers", "model_providers")?;
    table_at(root, "agents", "agents")?;
    if root
        .get("cli_auth_credentials_store")
        .and_then(Item::as_str)
        == Some(KEYCHAIN)
    {
        return Err(refuse(
            "cli_auth_credentials_store is \"keyring\", so Codex ignores auth.json, where pluxy puts its key: set it to \"file\"",
        ));
    }
    Ok(doc)
}

pub fn apply(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let mut doc = parse(before)?;
    let had_agents = doc.contains_key("agents");
    let root = doc.as_table_mut();
    match root.get("model_provider").and_then(Item::as_str) {
        Some(EARLIER_PROVIDER) => {
            root.remove("model_provider");
        }
        Some(p) if p != BUILT_IN => set(root, "model_provider", BUILT_IN),
        _ => {}
    }
    set(root, "model", s.model.as_str());
    if let Some(catalog) = &s.catalog {
        set(root, "model_catalog_json", catalog.as_str());
    }
    set(root, "openai_base_url", s.base_url.as_str());
    if let Some(providers) = root.get_mut("model_providers").and_then(Item::as_table_mut) {
        providers.remove(EARLIER_PROVIDER);
        if providers.is_empty() {
            root.remove("model_providers");
        }
    }
    if had_agents || s.agents != Agents::codex_default() {
        let a = table_mut(root, "agents", false);
        let g = &s.agents;
        set(a, "enabled", g.enabled);
        set(a, "interrupt_message", g.interrupt);
        // Codex also reads `max_threads` as this setting
        a.remove("max_threads");
        match g.max_threads {
            Some(n) => set(a, "max_concurrent_threads_per_session", n as i64),
            None => {
                a.remove("max_concurrent_threads_per_session");
            }
        }
        for (k, v) in [
            ("default_subagent_model", &g.model),
            ("default_subagent_reasoning_effort", &g.effort),
        ] {
            if v.is_empty() {
                a.remove(k);
            } else {
                set(a, k, v.as_str());
            }
        }
    }
    Ok(doc.to_string().into_bytes())
}

pub fn read_back(
    config: Option<&[u8]>,
    auth: &Sign,
    base_url: Option<&str>,
) -> Result<Json, Error> {
    let doc = parse(config)?;
    let root = doc.as_table();
    let s = |t: &Table, k: &str| t.get(k).and_then(Item::as_str).map(str::to_string);
    let earlier = root
        .get("model_providers")
        .and_then(Item::as_table)
        .and_then(|t| t.get(EARLIER_PROVIDER))
        .and_then(Item::as_table);
    let current = s(root, "model_provider");
    let pointed = s(root, "openai_base_url").or_else(|| earlier.and_then(|p| s(p, "base_url")));
    let want = base_url.map(base_url_of);
    let on_built_in = current.as_deref().is_none_or(|p| p == BUILT_IN);
    let state = match &pointed {
        None => "not-configured",
        Some(b)
            if root.contains_key("openai_base_url")
                && auth.key.is_some()
                && on_built_in
                && want.as_ref().is_none_or(|w| w == b) =>
        {
            "configured"
        }
        Some(_) => "needs-update",
    };
    let agents = root.get("agents").and_then(Item::as_table);
    let d = Agents::codex_default();
    let ab = |k: &str, def: bool| {
        agents
            .and_then(|a| a.get(k))
            .and_then(Item::as_bool)
            .unwrap_or(def)
    };
    let a_s = |k: &str| agents.and_then(|a| s(a, k)).unwrap_or_default();
    Ok(json!({
        "state": state,
        "base_url": pointed,
        "key_set": auth.key.is_some(),
        "key_sha256": sha256_of(auth.key.as_deref().map(str::as_bytes)),
        "provider": current,
        "model": s(root, "model"),
        "profile": s(root, "profile"),
        "catalog": s(root, "model_catalog_json"),
        "agents": {
            "enabled": ab("enabled", d.enabled),
            "max_threads": agents
                .and_then(|a| {
                    a.get("max_concurrent_threads_per_session")
                        .or_else(|| a.get("max_threads"))
                })
                .and_then(Item::as_integer),
            "model": a_s("default_subagent_model"),
            "effort": a_s("default_subagent_reasoning_effort"),
            "interrupt": ab("interrupt_message", d.interrupt),
        },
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

pub fn leaves(bytes: &[u8]) -> Option<Vec<(Vec<String>, Json)>> {
    toml::leaves(parse, bytes)
}
