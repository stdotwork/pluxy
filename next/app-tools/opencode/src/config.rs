use jsonc_parser::cst::{CstInputValue, CstNode, CstObject, CstRootNode};
use jsonc_parser::ParseOptions;
use pluxy_program::Error;
use pluxy_secret::Secret;
use pluxy_setup::{check_base_url, check_key};
use pluxy_transactions::{json_leaves, merge_value, Merge};
use serde_json::{json, Map, Value};
use std::collections::HashSet;

pub const SCHEMA: &str = "https://opencode.ai/config.json";
pub const PROVIDER: &str = "pluxy";
pub const OLD_PROVIDER: &str = "cpa-gui";
const NPM: &str = "@ai-sdk/openai-compatible";
const TEXT_MAX: usize = 240;
pub const MODELS_MAX: usize = 256;

/// OpenCode's parser rules: JSON with comments and trailing commas (jsonc-parser with
/// `allowTrailingComma`), nothing looser.
fn rules() -> ParseOptions {
    ParseOptions {
        allow_comments: true,
        allow_loose_object_property_names: false,
        allow_trailing_commas: true,
        allow_missing_commas: false,
        allow_single_quoted_strings: false,
        allow_hexadecimal_numbers: false,
        allow_unary_plus_numbers: false,
        allow_bare_decimal_point_numbers: false,
        allow_non_finite_numbers: false,
        allow_extended_string_escapes: false,
    }
}

fn not_opencode(why: impl std::fmt::Display) -> Error {
    Error::invalid_request(format!("this is not an OpenCode config: {why}"))
}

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

/// no `#` (OpenCode's variant mark).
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

    pub fn provider_url(&self) -> String {
        provider_url(&self.base_url)
    }
}

pub fn provider_url(base_url: &str) -> String {
    format!("{}/v1", base_url.trim_end_matches('/'))
}

pub struct Doc {
    root: CstRootNode,
    trailing_newline: bool,
    pub value: Map<String, Value>,
}

fn no_duplicates(node: &CstNode) -> Result<(), Error> {
    if let Some(o) = node.as_object() {
        let mut seen = HashSet::new();
        for p in o.properties() {
            let name = p.decoded_name().unwrap_or_default();
            if !seen.insert(name.clone()) {
                return Err(not_opencode(format!("it names {name:?} twice")));
            }
            if let Some(v) = p.value() {
                no_duplicates(&v)?;
            }
        }
    } else if let Some(a) = node.as_array() {
        for e in a.elements() {
            no_duplicates(&e)?;
        }
    }
    Ok(())
}

/// `providers.pluxy`, OpenCode 2's own form of the provider, which OpenCode would use instead of
/// `provider.pluxy`.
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

fn object_at<'a>(
    root: &'a Map<String, Value>,
    path: &[&str],
) -> Result<Option<&'a Map<String, Value>>, Error> {
    let mut at = root;
    for (i, k) in path.iter().enumerate() {
        match at.get(*k) {
            None => return Ok(None),
            Some(Value::Object(o)) => at = o,
            Some(_) => {
                return Err(not_opencode(format!(
                    "{} is not an object",
                    path[..=i].join(".")
                )))
            }
        }
    }
    Ok(Some(at))
}

pub fn parse(bytes: Option<&[u8]>) -> Result<Doc, Error> {
    let blank = bytes.is_none_or(|b| b.iter().all(u8::is_ascii_whitespace));
    if bytes.is_some_and(|b| b.starts_with(b"\xEF\xBB\xBF")) {
        return Err(not_opencode(
            "the file starts with a byte order mark (BOM): save it without one",
        ));
    }
    let text = if blank {
        "{}"
    } else {
        std::str::from_utf8(bytes.unwrap_or_default())
            .map_err(|_| not_opencode("the file is not UTF-8 text"))?
    };
    let root = CstRootNode::parse(text, &rules())
        .map_err(|e| not_opencode(format!("the file is not JSON or JSONC OpenCode reads: {e}")))?;
    let Some(node) = root.value().filter(|v| v.as_object().is_some()) else {
        return Err(not_opencode("the file is not a JSON object"));
    };
    no_duplicates(&node)?;
    let Some(Value::Object(value)) = root.to_serde_value() else {
        return Err(not_opencode("the file is not a JSON object"));
    };
    match value.get("$schema") {
        None => {}
        Some(Value::String(s)) if s == SCHEMA => {}
        Some(other) => {
            return Err(not_opencode(format!(
                "the file names another schema ({other}), not {SCHEMA}"
            )))
        }
    }
    object_at(&value, &["provider", PROVIDER, "options"])?;
    if let Some(models) = object_at(&value, &["provider", PROVIDER, "models"])? {
        for (id, m) in models {
            if !m.is_object() {
                return Err(not_opencode(format!(
                    "provider.{PROVIDER}.models.{id} is not an object"
                )));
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
            return Err(not_opencode(
                "model is neither provider/model text nor {providerID, model}",
            ))
        }
    }
    Ok(Doc {
        root,
        trailing_newline: blank || text.ends_with('\n'),
        value,
    })
}

fn input(v: &Value) -> CstInputValue {
    match v {
        Value::Null => CstInputValue::Null,
        Value::Bool(b) => CstInputValue::Bool(*b),
        Value::Number(n) => CstInputValue::Number(n.to_string()),
        Value::String(s) => CstInputValue::String(s.clone()),
        Value::Array(a) => CstInputValue::Array(a.iter().map(input).collect()),
        Value::Object(m) => {
            CstInputValue::Object(m.iter().map(|(k, v)| (k.clone(), input(v))).collect())
        }
    }
}

fn patch(obj: &CstObject, now: &Map<String, Value>, want: &Map<String, Value>) {
    for prop in obj.properties() {
        let Some(name) = prop.decoded_name() else {
            continue;
        };
        match (want.get(&name), now.get(&name)) {
            (None, _) => prop.remove(),
            (Some(w), Some(n)) if w == n => {}
            (Some(Value::Object(w)), Some(Value::Object(n))) => match prop.object_value() {
                Some(inner) => patch(&inner, n, w),
                None => prop.set_value(input(&Value::Object(w.clone()))),
            },
            (Some(w), _) => prop.set_value(input(w)),
        }
    }
    let keys: Vec<&String> = want.keys().collect();
    for (i, k) in keys.iter().enumerate() {
        if now.contains_key(*k) {
            continue;
        }
        let names: Vec<String> = obj
            .properties()
            .iter()
            .filter_map(|p| p.decoded_name())
            .collect();
        let at = keys[..i]
            .iter()
            .rev()
            .find_map(|p| names.iter().position(|n| n == *p))
            .map_or(0, |j| j + 1);
        obj.insert(at, k, input(&want[*k]));
    }
}

impl Doc {
    pub fn edit(self, want: &Map<String, Value>) -> Vec<u8> {
        let obj = self.root.object_value_or_set();
        patch(&obj, &self.value, want);
        let mut out = self.root.to_string();
        if self.trailing_newline && !out.ends_with('\n') {
            out.push('\n');
        }
        out.into_bytes()
    }
}

pub fn applied(now: &Map<String, Value>, s: &Settings) -> Map<String, Value> {
    let mut root = Map::new();
    if !now.contains_key("$schema") {
        root.insert("$schema".into(), json!(SCHEMA));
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
    options.insert("baseURL".into(), json!(s.provider_url()));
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
        if !m.efforts.is_empty() {
            let mut variants = e
                .get("variants")
                .and_then(Value::as_object)
                .cloned()
                .unwrap_or_default();
            for effort in &m.efforts {
                variants.insert(effort.clone(), json!({"reasoningEffort": effort}));
            }
            e.insert("variants".into(), Value::Object(variants));
        }
        models.insert(m.id.clone(), Value::Object(e));
    }
    p.insert("models".into(), Value::Object(models));
    providers.insert(PROVIDER.into(), Value::Object(p));
    root.insert("model".into(), json!(format!("{PROVIDER}/{}", s.model)));
    root
}

pub fn apply(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let doc = parse(before)?;
    if has_v2_provider(&doc.value) {
        return Err(Error::invalid_request(format!(
            "providers.{PROVIDER} (OpenCode 2's own form of the provider) is in this file, and OpenCode would use it instead of what Apply writes: remove it from the file first"
        )));
    }
    let want = applied(&doc.value, s);
    Ok(doc.edit(&want))
}

pub fn read_back(bytes: Option<&[u8]>, base_url: Option<&str>) -> Result<Value, Error> {
    let root = parse(bytes)?.value;
    let p = object_at(&root, &["provider", PROVIDER])?;
    let empty = Map::new();
    let options = object_at(&root, &["provider", PROVIDER, "options"])?.unwrap_or(&empty);
    let url = options.get("baseURL").and_then(Value::as_str);
    let key_set = options
        .get("apiKey")
        .and_then(Value::as_str)
        .is_some_and(|k| !k.is_empty());
    let models: Vec<Value> = object_at(&root, &["provider", PROVIDER, "models"])?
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
            if key_set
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
        "key_set": key_set,
        "model": ours,
        "default_model": default,
        "v2_provider": v2,
        "models": models,
        "old_provider": object_at(&root, &["provider", OLD_PROVIDER])?.is_some(),
    }))
}

pub fn leaves(bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
    if bytes.iter().all(u8::is_ascii_whitespace) {
        return Some(Vec::new());
    }
    let value = parse(Some(bytes)).ok()?.value;
    json_leaves(&serde_json::to_vec(&Value::Object(value)).ok()?)
}

pub struct Checked;

impl Merge for Checked {
    fn merge(
        &self,
        _target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        let doc = current.map(|c| parse(Some(c))).transpose()?;
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let Some(doc) = doc else {
            return Ok(None);
        };
        let value = |b: Option<&[u8]>| -> Result<Option<Value>, Error> {
            b.map(|b| parse(Some(b)).map(|d| Value::Object(d.value)))
                .transpose()
        };
        let (o, a) = (value(original)?, value(applied)?);
        let c = Value::Object(doc.value.clone());
        match merge_value(o.as_ref(), a.as_ref(), Some(&c)) {
            None => Ok(None),
            Some(Value::Object(want)) => Ok(Some(doc.edit(&want))),
            Some(_) => Err(Error::internal("the merged config is not an object")),
        }
    }
}
