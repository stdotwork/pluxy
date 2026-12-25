use pluxy_program::Error;
use pluxy_transactions::Json as JsonFile;
use serde_json::{json, Map, Value};
use std::sync::OnceLock;

pub const FILE: &str = "pluxy-model-catalog.json";

pub const NO_MODELS: &[u8] = br#"{"models": []}"#;

const MAX_CATALOG: usize = 3 << 20;

const TEMPLATES: &str = include_str!("../../../extensions/codex/client_models.json");

const FIRST_CATALOG: &str = include_str!("first_catalog.json");

const FROM_TEMPLATE: [&str; 24] = [
    "slug",
    "display_name",
    "description",
    "default_reasoning_level",
    "supported_reasoning_levels",
    "shell_type",
    "visibility",
    "supported_in_api",
    "priority",
    "support_verbosity",
    "default_verbosity",
    "apply_patch_tool_type",
    "web_search_tool_type",
    "truncation_policy",
    "supports_image_detail_original",
    "context_window",
    "max_context_window",
    "auto_compact_token_limit",
    "effective_context_window_percent",
    "experimental_supported_tools",
    "input_modalities",
    "supports_search_tool",
    "tool_mode",
    "default_reasoning_summary",
];

fn non_codex() -> [(&'static str, Value); 3] {
    [
        ("tool_mode", json!("direct")),
        ("supports_search_tool", json!(false)),
        ("supports_image_detail_original", json!(false)),
    ]
}

const EFFORTS: [(&str, &str); 8] = [
    ("none", "No reasoning"),
    ("minimal", "Minimal reasoning effort"),
    ("low", "Low reasoning effort"),
    ("medium", "Medium reasoning effort"),
    ("high", "High reasoning effort"),
    ("xhigh", "Extra high reasoning effort"),
    ("max", "Maximum reasoning effort"),
    ("ultra", "Ultra reasoning effort"),
];
const MODALITIES: [&str; 3] = ["text", "image", "audio"];
const TEXT_MAX: usize = 4000;
const PROMPT_MAX: usize = 32 << 10;
pub const MODELS_MAX: usize = 256;

const EDITED: &str = "pluxy_edited";
const PROMPT: &str = "system_prompt";
const EDITABLE: [&str; 11] = [
    "display_name",
    "description",
    "context_window",
    "max_context_window",
    "effective_context_window_percent",
    "auto_compact_token_limit",
    "reasoning",
    "default_reasoning",
    "input_modalities",
    "visible",
    "tool_search",
];

fn templates() -> &'static Map<String, Value> {
    static T: OnceLock<Map<String, Value>> = OnceLock::new();
    T.get_or_init(|| {
        let v: Value = serde_json::from_str(TEMPLATES).expect("the embedded templates are JSON");
        v["models"]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|m| Some((m["slug"].as_str()?.to_string(), m.clone())))
            .collect()
    })
}

fn refuse(why: impl std::fmt::Display) -> Error {
    Error::invalid_request(format!("this is not a Codex model catalog: {why}"))
}

pub fn parse(bytes: Option<&[u8]>) -> Result<Option<Map<String, Value>>, Error> {
    let Some(bytes) = bytes.filter(|b| !b.iter().all(u8::is_ascii_whitespace)) else {
        return Ok(None);
    };
    let Value::Object(root) = JsonFile::parse(bytes)? else {
        return Err(refuse("the file is not a JSON object"));
    };
    let models = root
        .get("models")
        .and_then(Value::as_array)
        .ok_or_else(|| refuse("it has no models list"))?;
    if !models.iter().all(|m| m["slug"].is_string()) {
        return Err(refuse("a model has no slug"));
    }
    Ok(Some(root))
}

#[derive(Debug, Clone, PartialEq)]
pub struct Model {
    pub slug: String,
    pub upstream: Option<String>,
    pub non_codex: bool,
    pub display_name: String,
    pub description: String,
    pub context_window: Option<i64>,
    pub max_context_window: Option<i64>,
    pub percent: Option<i64>,
    pub compact: Option<i64>,
    pub reasoning: Vec<String>,
    pub default_reasoning: String,
    pub modalities: Vec<String>,
    pub visible: bool,
    pub tool_search: bool,
    pub system_prompt: Option<String>,
    pub entry: Option<Map<String, Value>>,
}

fn text(v: &Value, field: &str, max: usize, may_be_empty: bool) -> Result<String, Error> {
    let s = v[field]
        .as_str()
        .ok_or_else(|| Error::invalid_request(format!("{field} is a string")))?
        .trim();
    if (s.is_empty() && !may_be_empty) || s.chars().count() > max {
        return Err(Error::invalid_request(format!(
            "{field} is {}at most {max} characters",
            if may_be_empty { "" } else { "1 to " }
        )));
    }
    Ok(s.to_string())
}

fn tokens(v: &Value, field: &str) -> Result<Option<i64>, Error> {
    match &v[field] {
        Value::Null => Ok(None),
        n => n
            .as_i64()
            .filter(|n| *n > 0 && *n <= 1 << 53)
            .map(Some)
            .ok_or_else(|| Error::invalid_request(format!("{field} is a positive whole number"))),
    }
}

fn names(v: &Value, field: &str) -> Result<Vec<String>, Error> {
    let list: Vec<String> = v[field]
        .as_array()
        .into_iter()
        .flatten()
        .map(|x| x.as_str().unwrap_or_default().to_string())
        .collect();
    let mut seen = Vec::new();
    for n in &list {
        let named = (1..=32).contains(&n.len())
            && n.bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b"_-".contains(&b));
        if !named || seen.contains(&n) {
            return Err(Error::invalid_request(format!(
                "{field} lists names of at most 32 lowercase letters, digits, _ and -, each once"
            )));
        }
        seen.push(n);
    }
    Ok(list)
}

impl Model {
    pub fn from_input(v: &Value) -> Result<Model, Error> {
        let slug = text(v, "slug", 240, false)?;
        if slug.chars().any(char::is_control) {
            return Err(Error::invalid_request("slug has control characters"));
        }
        let m = Model {
            upstream: match &v["upstream"] {
                Value::Null => None,
                _ => Some(text(v, "upstream", 240, false)?),
            },
            non_codex: v["non_codex"].as_bool().unwrap_or(false),
            display_name: text(v, "display_name", TEXT_MAX, false)?,
            description: text(v, "description", TEXT_MAX, true)?,
            context_window: tokens(v, "context_window")?,
            max_context_window: tokens(v, "max_context_window")?,
            percent: tokens(v, "effective_context_window_percent")?,
            compact: tokens(v, "auto_compact_token_limit")?,
            reasoning: names(v, "reasoning")?,
            default_reasoning: v["default_reasoning"]
                .as_str()
                .unwrap_or_default()
                .to_string(),
            modalities: names(v, "input_modalities")?,
            visible: v["visible"].as_bool().unwrap_or(true),
            tool_search: v["tool_search"].as_bool().unwrap_or(false),
            system_prompt: match &v["system_prompt"] {
                Value::Null => None,
                _ => Some(text(v, "system_prompt", PROMPT_MAX, false)?),
            },
            entry: v["entry"].as_object().cloned(),
            slug,
        };
        let bad = |why: &str| Err(Error::invalid_request(format!("{}: {why}", m.slug)));
        if let (Some(c), Some(x)) = (m.context_window, m.max_context_window) {
            if x < c {
                return bad("the maximum context must be at least the context window");
            }
        }
        if m.percent.is_some_and(|p| p > 100) {
            return bad("the effective context is a whole number from 1 to 100");
        }
        if let (Some(t), Some(c)) = (m.compact, m.context_window) {
            if t > c {
                return bad("the compaction threshold is no greater than the context window");
            }
        }
        if !m.default_reasoning.is_empty() && !m.reasoning.contains(&m.default_reasoning) {
            return bad("the default reasoning level is one of the selected levels");
        }
        if m.modalities.is_empty() {
            return bad("select at least one input type");
        }
        Ok(m)
    }

    fn as_editable(&self) -> Value {
        json!({
            "display_name": self.display_name,
            "description": self.description,
            "context_window": self.context_window,
            "max_context_window": self.max_context_window,
            "effective_context_window_percent": self.percent,
            "auto_compact_token_limit": self.compact,
            "reasoning": self.reasoning,
            "default_reasoning": self.default_reasoning,
            "input_modalities": self.modalities,
            "visible": self.visible,
            "tool_search": self.tool_search,
        })
    }
}

const GENERIC_PROMPT: &str = "You are Codex, a coding agent running in the Codex CLI on the user's computer. You work in the user's workspace: read files, run commands and edit code with the tools you are given, prefer apply_patch for edits, and say plainly what you did and what you found.";

fn generic(slug: &str) -> Map<String, Value> {
    let Value::Object(m) = json!({
        "slug": slug,
        "display_name": slug,
        "description": "",
        "supported_reasoning_levels": [],
        "shell_type": "shell_command",
        "visibility": "list",
        "supported_in_api": true,
        "priority": 0,
        "support_verbosity": false,
        "apply_patch_tool_type": "freeform",
        "truncation_policy": {"mode": "tokens", "limit": 10000},
        "context_window": 200000,
        "input_modalities": ["text"],
        "experimental_supported_tools": [],
        "supports_parallel_tool_calls": true,
        "tool_mode": "direct",
        "supports_search_tool": false,
        "model_messages": {"instructions_template": GENERIC_PROMPT},
    }) else {
        unreachable!()
    };
    m
}

fn overlay(e: &mut Map<String, Value>, served: &Value) {
    if let Some(d) = served["description"]
        .as_str()
        .filter(|d| !d.trim().is_empty())
    {
        e.insert("description".into(), json!(d.trim()));
    }
    if let Some(n) = served["context_window"]
        .as_i64()
        .filter(|n| *n > 0 && *n <= 1 << 53)
    {
        e.insert("context_window".into(), json!(n));
    }
    let known = |v: &&str| EFFORTS.iter().any(|(e, _)| e == v) && !matches!(*v, "max" | "ultra");
    let levels: Vec<&str> = served["reasoning"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(Value::as_str)
        .filter(known)
        .collect();
    if !levels.is_empty() {
        let list: Vec<Value> = levels
            .iter()
            .map(|r| {
                let d = EFFORTS.iter().find(|(x, _)| x == r).map_or("", |(_, d)| *d);
                json!({"effort": r, "description": d})
            })
            .collect();
        e.insert("supported_reasoning_levels".into(), Value::Array(list));
        let default = if levels.contains(&"medium") {
            "medium"
        } else {
            levels[0]
        };
        e.insert("default_reasoning_level".into(), json!(default));
    }
    let modalities: Vec<&str> = served["input_modalities"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(Value::as_str)
        .filter(|m| MODALITIES.contains(m))
        .collect();
    if !modalities.is_empty() {
        e.insert("input_modalities".into(), json!(modalities));
    }
}

fn from_template(slug: &str, upstream: &str, non_codex_model: bool) -> Map<String, Value> {
    match templates().get(upstream).and_then(Value::as_object) {
        None => generic(slug),
        Some(t) if !non_codex_model => from_entry(slug, t),
        Some(t) => {
            let mut m: Map<String, Value> = FROM_TEMPLATE
                .iter()
                .filter_map(|k| Some((k.to_string(), t.get(*k)?.clone())))
                .collect();
            m.insert("slug".into(), json!(slug));
            for (k, v) in non_codex() {
                if m.contains_key(k) || k == "tool_mode" {
                    m.insert(k.into(), v);
                }
            }
            let prompt = t["model_messages"]["instructions_template"]
                .as_str()
                .or_else(|| t["base_instructions"].as_str())
                .unwrap_or(GENERIC_PROMPT);
            m.insert(
                "model_messages".into(),
                json!({ "instructions_template": prompt }),
            );
            m
        }
    }
}

fn from_entry(slug: &str, entry: &Map<String, Value>) -> Map<String, Value> {
    let mut m = entry.clone();
    m.shift_remove("cpa_capabilities");
    m.insert("slug".into(), json!(slug));
    if m.get("model_messages")
        .is_some_and(|x| x["instructions_template"].is_string())
    {
        m.shift_remove("base_instructions");
    }
    m
}

fn fresh(slug: &str, upstream: &str, non_codex: bool, entry: Option<&Value>) -> Map<String, Value> {
    match entry.and_then(Value::as_object) {
        Some(e) if prompt(e).is_some() => from_entry(slug, e),
        _ => from_template(slug, upstream, non_codex),
    }
}

fn prompt(e: &Map<String, Value>) -> Option<&str> {
    e.get("model_messages")
        .and_then(|m| m["instructions_template"].as_str())
        .or_else(|| e.get("base_instructions").and_then(Value::as_str))
        .filter(|p| !p.is_empty())
}

fn differing(a: &Value, b: &Value) -> Vec<&'static str> {
    EDITABLE.into_iter().filter(|k| a[k] != b[k]).collect()
}

fn edited(e: &Map<String, Value>) -> Vec<&'static str> {
    if let Some(list) = e.get(EDITED).and_then(Value::as_array) {
        return EDITABLE
            .into_iter()
            .chain([PROMPT])
            .filter(|k| list.iter().any(|x| x == k))
            .collect();
    }
    let now = editable(e);
    let Some(first) = first_entry(e) else {
        return EDITABLE.into_iter().chain([PROMPT]).collect();
    };
    let mut fields = differing(&now, first);
    if now["system_prompt_chars"] != first["system_prompt_chars"] {
        fields.push(PROMPT);
    }
    fields
}

fn first_entry(e: &Map<String, Value>) -> Option<&'static Value> {
    static T: OnceLock<Vec<Value>> = OnceLock::new();
    T.get_or_init(|| serde_json::from_str(FIRST_CATALOG).expect("the embedded catalog is JSON"))
        .iter()
        .find(|t| t["slug"] == e["slug"])
}

fn editable(e: &Map<String, Value>) -> Value {
    json!({
        "slug": e["slug"],
        "display_name": e.get("display_name").cloned().unwrap_or(Value::Null),
        "description": e.get("description").and_then(Value::as_str).unwrap_or_default(),
        "context_window": e.get("context_window").cloned().unwrap_or(Value::Null),
        "max_context_window": e.get("max_context_window").cloned().unwrap_or(Value::Null),
        "effective_context_window_percent": e.get("effective_context_window_percent").cloned().unwrap_or(Value::Null),
        "auto_compact_token_limit": e.get("auto_compact_token_limit").cloned().unwrap_or(Value::Null),
        "reasoning": e.get("supported_reasoning_levels").and_then(Value::as_array).into_iter().flatten()
            .filter_map(|l| l["effort"].as_str()).collect::<Vec<_>>(),
        "default_reasoning": e.get("default_reasoning_level").and_then(Value::as_str).unwrap_or_default(),
        "input_modalities": e.get("input_modalities").cloned().unwrap_or_else(|| json!(["text", "image"])),
        "visible": e.get("visibility").and_then(Value::as_str).is_none_or(|v| v == "list"),
        "tool_search": e.get("supports_search_tool").and_then(Value::as_bool).unwrap_or(false),
        "system_prompt_chars": prompt(e).map_or(0, |p| p.chars().count()),
    })
}

pub fn read_back(bytes: Option<&[u8]>) -> Result<Value, Error> {
    let root = parse(bytes)?.unwrap_or_default();
    let models: Vec<&Map<String, Value>> = root
        .get("models")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(Value::as_object)
        .collect();
    Ok(json!({
        "models": models.iter().map(|e| {
            let mut m = editable(e);
            m["edited"] = json!(edited(e));
            m
        }).collect::<Vec<_>>(),
        "approval_model": models.first()
            .and_then(|e| e.get("auto_review_model_override"))
            .and_then(Value::as_str)
            .unwrap_or_default(),
    }))
}

pub fn import(served: &Value) -> Result<Value, Error> {
    let list = served
        .as_array()
        .filter(|l| l.len() <= 1024)
        .ok_or_else(|| Error::invalid_request("models lists at most 1024 served models"))?;
    let mut models = Vec::new();
    for s in list {
        let slug = text(s, "slug", 240, false)?;
        let upstream = s["upstream"].as_str().unwrap_or(&slug).to_string();
        let non_codex = s["non_codex"].as_bool().unwrap_or(false);
        let mut e = fresh(&slug, &upstream, non_codex, s.get("entry"));
        if !s["entry"].is_object() && !templates().contains_key(&upstream) {
            overlay(&mut e, s);
        }
        if let Some(d) = s["display_name"].as_str().filter(|d| !d.trim().is_empty()) {
            e.insert("display_name".into(), json!(d.trim()));
        }
        let mut v = editable(&e);
        v["upstream"] = json!(upstream);
        v["non_codex"] = json!(non_codex);
        models.push(v);
    }
    Ok(json!({"models": models, "missing": []}))
}

pub fn apply(before: Option<&[u8]>, models: &[Model], approval: &str) -> Result<Vec<u8>, Error> {
    let mut root = parse(before)?.unwrap_or_default();
    let old: Vec<Map<String, Value>> = root
        .get("models")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(|m| m.as_object().cloned())
        .collect();
    let mut out = Vec::new();
    for (i, m) in models.iter().enumerate() {
        let before = old.iter().find(|e| e["slug"] == json!(m.slug));
        let up = m.upstream.as_deref().unwrap_or(&m.slug);
        let live = m.entry.as_ref().map(|e| from_entry(&m.slug, e));
        let renewed = live.is_some();
        let mut e = live
            .or_else(|| before.cloned())
            .unwrap_or_else(|| from_template(&m.slug, up, m.non_codex));
        let was = before.map(edited).unwrap_or_default();
        let mut marks = differing(&m.as_editable(), &editable(&e));
        if !renewed {
            marks.extend(
                was.iter()
                    .filter(|k| !marks.contains(k))
                    .copied()
                    .collect::<Vec<_>>(),
            );
        }
        let own_prompt = m.system_prompt.clone().or_else(|| {
            let kept = renewed && was.contains(&PROMPT);
            before.filter(|_| kept).and_then(prompt).map(str::to_string)
        });
        if own_prompt.is_some() && !marks.contains(&PROMPT) {
            marks.push(PROMPT);
        }
        let mut put = |k: &str, v: Option<Value>| match v {
            Some(v) => {
                e.insert(k.into(), v);
            }
            None => {
                e.shift_remove(k);
            }
        };
        put("display_name", Some(json!(m.display_name)));
        let description = if m.description.is_empty() {
            Value::Null
        } else {
            json!(m.description)
        };
        put("description", Some(description));
        put("context_window", m.context_window.map(|n| json!(n)));
        put("max_context_window", m.max_context_window.map(|n| json!(n)));
        put(
            "effective_context_window_percent",
            m.percent.map(|n| json!(n)),
        );
        put("auto_compact_token_limit", m.compact.map(|n| json!(n)));
        put(
            "default_reasoning_level",
            (!m.default_reasoning.is_empty()).then(|| json!(m.default_reasoning)),
        );
        put("input_modalities", Some(json!(m.modalities)));
        put(
            "visibility",
            Some(json!(if m.visible { "list" } else { "hide" })),
        );
        put("supports_search_tool", Some(json!(m.tool_search)));
        put("priority", Some(json!(i)));
        put(
            "auto_review_model_override",
            (!approval.is_empty()).then(|| json!(approval)),
        );
        let levels: Vec<Value> = m
            .reasoning
            .iter()
            .map(|r| {
                e.get("supported_reasoning_levels")
                    .and_then(Value::as_array)
                    .into_iter()
                    .flatten()
                    .find(|l| l["effort"] == json!(r))
                    .cloned()
                    .unwrap_or_else(|| {
                        let d = EFFORTS.iter().find(|(x, _)| x == r).map_or("", |(_, d)| *d);
                        json!({"effort": r, "description": d})
                    })
            })
            .collect();
        e.insert("supported_reasoning_levels".into(), Value::Array(levels));
        if let Some(p) = &own_prompt {
            let mm = e.entry("model_messages").or_insert_with(|| json!({}));
            if !mm.is_object() {
                *mm = json!({});
            }
            mm["instructions_template"] = json!(p);
            e.shift_remove("base_instructions");
        }
        let tracked = |b: &Map<String, Value>| b.contains_key(EDITED) || first_entry(b).is_some();
        if renewed || before.is_none_or(tracked) {
            e.insert(EDITED.into(), json!(marks));
        }
        if prompt(&e).is_none() {
            return Err(Error::invalid_request(format!(
                "{}: the model has no system prompt, which Codex needs",
                m.slug
            )));
        }
        out.push(Value::Object(e));
    }
    for e in &mut out {
        let gone = e["upgrade"]["model"]
            .as_str()
            .is_some_and(|to| !models.iter().any(|m| m.slug == to));
        if gone {
            e["upgrade"] = Value::Null;
        }
    }
    root.insert("models".into(), Value::Array(out));
    let bytes = JsonFile::render(&Value::Object(root))?;
    if bytes.len() > MAX_CATALOG {
        return Err(Error::invalid_request(format!(
            "the catalog would be {} KiB, more than the {} KiB it may be: list fewer models",
            bytes.len() >> 10,
            MAX_CATALOG >> 10
        )));
    }
    Ok(bytes)
}
