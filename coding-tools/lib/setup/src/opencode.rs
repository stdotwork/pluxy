use crate::{check_base_url, check_key, set_model_sdk};
use pluxy_program::Error;
use pluxy_secret::Secret;
use serde_json::{json, Map, Value};

pub const PROVIDER: &str = "pluxy";
pub const NPM: &str = "@ai-sdk/openai-compatible";
const TEXT_MAX: usize = 240;
pub const MODELS_MAX: usize = 256;

#[derive(Clone, Debug, PartialEq)]
pub struct Model {
    pub id: String,
    pub name: String,
    pub attachment: bool,
    pub limit: Option<(u64, u64)>,
    pub reasoning: Option<bool>,
    pub efforts: Vec<String>,
}

#[derive(Debug)]
pub struct Settings {
    pub base_url: String,
    pub key: Secret,
    pub model: String,
    pub models: Vec<Model>,
}

fn text<'a>(v: &'a Value, field: &str) -> Result<&'a str, Error> {
    v[field]
        .as_str()
        .ok_or_else(|| Error::invalid_request(format!("{field} is a string")))
}

fn model_id(v: &Value, field: &str) -> Result<String, Error> {
    let m = text(v, field)?.trim();
    if m.is_empty() || m.chars().count() > TEXT_MAX || m.chars().any(|c| c.is_control() || c == '#')
    {
        return Err(Error::invalid_request(format!(
            "{field} is a model ID of 1 to {TEXT_MAX} characters, with no control characters or #"
        )));
    }
    Ok(m.to_string())
}

const LIMIT_MAX: u64 = 100_000_000;
const EFFORTS: [&str; 6] = ["minimal", "low", "medium", "high", "xhigh", "max"];

fn limit(m: &Value) -> Result<Option<(u64, u64)>, Error> {
    let l = &m["limit"];
    if l.is_null() {
        return Ok(None);
    }
    let size = |k: &str| l[k].as_u64().filter(|n| (1..=LIMIT_MAX).contains(n));
    match (size("context"), size("output")) {
        (Some(context), Some(output)) => Ok(Some((context, output))),
        _ => Err(Error::invalid_request(format!(
            "a model's limit gives context and output as whole numbers of tokens from 1 to {LIMIT_MAX}"
        ))),
    }
}

fn efforts(m: &Value) -> Result<Vec<String>, Error> {
    let v = &m["efforts"];
    if v.is_null() {
        return Ok(Vec::new());
    }
    let refused = || {
        Error::invalid_request(format!(
            "a model's efforts list reasoning efforts out of {}",
            EFFORTS.join(", ")
        ))
    };
    let mut out: Vec<String> = Vec::new();
    for e in v.as_array().ok_or_else(refused)? {
        let e = e
            .as_str()
            .filter(|e| EFFORTS.contains(e))
            .ok_or_else(refused)?;
        if !out.iter().any(|x| x == e) {
            out.push(e.to_string());
        }
    }
    Ok(out)
}

impl Settings {
    pub fn from_input(input: &Value, key: &str) -> Result<Settings, Error> {
        let base_url = text(input, "base_url")?;
        check_base_url(base_url)?;
        check_key(key)?;
        let list = input["models"]
            .as_array()
            .filter(|l| (1..=MODELS_MAX).contains(&l.len()))
            .ok_or_else(|| {
                Error::invalid_request(format!("models lists 1 to {MODELS_MAX} models"))
            })?;
        let mut models: Vec<Model> = Vec::new();
        for m in list {
            let id = model_id(m, "id")?;
            if models.iter().any(|x| x.id == id) {
                return Err(Error::invalid_request(format!("models lists {id} twice")));
            }
            let name = m["name"].as_str().unwrap_or_default().trim();
            if name.chars().count() > TEXT_MAX || name.chars().any(char::is_control) {
                return Err(Error::invalid_request(format!(
                    "a model's name is at most {TEXT_MAX} characters, with no control characters"
                )));
            }
            models.push(Model {
                name: if name.is_empty() {
                    id.clone()
                } else {
                    name.into()
                },
                id,
                attachment: m["attachment"].as_bool().unwrap_or(false),
                limit: limit(m)?,
                reasoning: m["reasoning"].as_bool(),
                efforts: efforts(m)?,
            });
        }
        let model = model_id(input, "model")?;
        if !models.iter().any(|m| m.id == model) {
            return Err(Error::invalid_request(format!(
                "model {model} is not one of the models listed"
            )));
        }
        Ok(Settings {
            base_url: base_url.to_string(),
            key: Secret::new(key),
            model,
            models,
        })
    }
}

pub fn provider_url(base_url: &str) -> String {
    format!("{}/v1", base_url.trim_end_matches('/'))
}

pub fn applied(now: &Map<String, Value>, s: &Settings, schema: &str) -> Map<String, Value> {
    let mut root = Map::new();
    if !now.contains_key("$schema") {
        root.insert("$schema".into(), json!(schema));
    }
    root.extend(now.clone());
    let providers = root
        .entry("provider")
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .expect("parse checked provider");
    let old = providers
        .get(PROVIDER)
        .and_then(Value::as_object)
        .cloned()
        .unwrap_or_default();
    let mut p = old.clone();
    p.insert("npm".into(), json!(NPM));
    p.insert("name".into(), json!(PROVIDER));
    let mut options = old
        .get("options")
        .and_then(Value::as_object)
        .cloned()
        .unwrap_or_default();
    options.insert("baseURL".into(), json!(provider_url(&s.base_url)));
    options.insert("apiKey".into(), json!(s.key.expose()));
    p.insert("options".into(), Value::Object(options));
    let empty = Map::new();
    let old_models = old
        .get("models")
        .and_then(Value::as_object)
        .unwrap_or(&empty);
    let mut models = Map::new();
    for m in &s.models {
        let mut e = old_models
            .get(&m.id)
            .and_then(Value::as_object)
            .cloned()
            .unwrap_or_default();
        e.insert("name".into(), json!(m.name));
        let modalities = if m.attachment {
            e.insert("attachment".into(), json!(true));
            json!({"input": ["text", "image", "pdf"], "output": ["text"]})
        } else {
            e.shift_remove("attachment");
            json!({"input": ["text"], "output": ["text"]})
        };
        e.insert("modalities".into(), modalities);
        if let Some((context, output)) = m.limit {
            let mut l = e
                .get("limit")
                .and_then(Value::as_object)
                .cloned()
                .unwrap_or_default();
            l.insert("context".into(), json!(context));
            l.insert("output".into(), json!(output));
            e.insert("limit".into(), Value::Object(l));
        }
        if let Some(r) = m.reasoning {
            e.insert("reasoning".into(), json!(r));
        }
        set_model_sdk(&mut e, &m.id, &m.efforts);
        models.insert(m.id.clone(), Value::Object(e));
    }
    p.insert("models".into(), Value::Object(models));
    providers.insert(PROVIDER.into(), Value::Object(p));
    root.insert("model".into(), json!(format!("{PROVIDER}/{}", s.model)));
    root
}
