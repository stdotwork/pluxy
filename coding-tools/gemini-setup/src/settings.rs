use pluxy_program::Error;
pub use pluxy_transactions::jsonc::Doc;
use pluxy_transactions::{
    jsonc::{self, Format},
    merge_value, Merge,
};
use serde_json::{json, Map, Value};

pub const AUTH_TYPE: &str = "gemini-api-key";

const FORMAT: Format = Format {
    file: "a Gemini CLI settings file",
    syntax: "JSON with comments, which Gemini CLI reads",
    allow_trailing_commas: false,
};

pub fn parse(bytes: Option<&[u8]>) -> Result<Doc, Error> {
    let doc = FORMAT.read(bytes)?;
    let value = &doc.value;
    if let Some(auth) = FORMAT.object_at(value, &["security", "auth"])? {
        if auth.get("selectedType").is_some_and(|t| !t.is_string()) {
            return Err(FORMAT.invalid("security.auth.selectedType is not text"));
        }
    }
    Ok(doc)
}

#[derive(Debug, Default, PartialEq)]
pub struct Helpers {
    pub bases: Vec<String>,
    pub rows: Vec<(String, String)>,
}

fn own_override(entry: &Value, bases: &[String]) -> bool {
    let Some(o) = entry.as_object() else {
        return false;
    };
    let only_model = |v: Option<&Value>| {
        v.and_then(Value::as_object)
            .filter(|m| m.len() == 1)
            .and_then(|m| m.get("model"))
            .and_then(Value::as_str)
            .map(str::to_owned)
    };
    o.len() == 2
        && only_model(o.get("modelConfig")).is_some()
        && only_model(o.get("match")).is_some_and(|m| bases.contains(&m))
}

fn matched_model(entry: &Value) -> Option<&str> {
    entry.get("match")?.get("model")?.as_str()
}

fn apply_helpers(want: &mut Map<String, Value>, h: &Helpers) {
    let mut configs = match want.get("modelConfigs") {
        None => Map::new(),
        Some(Value::Object(c)) => c.clone(),
        Some(_) => return,
    };
    let mut overrides = match configs.get("customOverrides") {
        None => Vec::new(),
        Some(Value::Array(o)) => o.clone(),
        Some(_) => return,
    };
    overrides.retain(|e| !own_override(e, &h.bases));
    for (base, model) in &h.rows {
        if overrides
            .iter()
            .any(|e| matched_model(e) == Some(base.as_str()))
        {
            continue;
        }
        overrides.push(json!({"match": {"model": base}, "modelConfig": {"model": model}}));
    }
    if overrides.is_empty() {
        configs.shift_remove("customOverrides");
    } else {
        configs.insert("customOverrides".into(), Value::Array(overrides));
    }
    if configs.is_empty() {
        want.shift_remove("modelConfigs");
    } else {
        want.insert("modelConfigs".into(), Value::Object(configs));
    }
}

pub fn apply(before: Option<&[u8]>, helpers: Option<&Helpers>) -> Result<Vec<u8>, Error> {
    let doc = parse(before)?;
    let mut want = doc.value.clone();
    if let Some(h) = helpers {
        apply_helpers(&mut want, h);
    }
    let security = want
        .entry("security")
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .expect("parse checked security");
    let auth = security
        .entry("auth")
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .expect("parse checked security.auth");
    auth.insert("selectedType".into(), json!(AUTH_TYPE));
    Ok(doc.edit(&want))
}

pub fn auth_type(bytes: Option<&[u8]>) -> Result<Option<String>, Error> {
    let root = parse(bytes)?.value;
    Ok(FORMAT
        .object_at(&root, &["security", "auth"])?
        .and_then(|a| a.get("selectedType"))
        .and_then(Value::as_str)
        .map(String::from))
}

pub fn leaves(bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
    jsonc::leaves(parse, bytes)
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
        jsonc::merge(
            parse,
            merge_value,
            "the merged settings are not an object",
            original,
            applied,
            current,
        )
    }
}
