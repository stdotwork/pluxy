use jsonc_parser::cst::{CstInputValue, CstNode, CstObject, CstRootNode};
use jsonc_parser::ParseOptions;
use pluxy_program::Error;
use pluxy_transactions::{json_leaves, merge_value, Merge};
use serde_json::{json, Map, Value};
use std::collections::HashSet;

pub const AUTH_TYPE: &str = "gemini-api-key";

fn rules() -> ParseOptions {
    ParseOptions {
        allow_comments: true,
        allow_loose_object_property_names: false,
        allow_trailing_commas: false,
        allow_missing_commas: false,
        allow_single_quoted_strings: false,
        allow_hexadecimal_numbers: false,
        allow_unary_plus_numbers: false,
        allow_bare_decimal_point_numbers: false,
        allow_non_finite_numbers: false,
        allow_extended_string_escapes: false,
    }
}

fn not_gemini(why: impl std::fmt::Display) -> Error {
    Error::invalid_request(format!("this is not a Gemini CLI settings file: {why}"))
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
                return Err(not_gemini(format!("it names {name:?} twice")));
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
                return Err(not_gemini(format!(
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
        return Err(not_gemini(
            "the file starts with a byte order mark (BOM): save it without one",
        ));
    }
    let text = if blank {
        "{}"
    } else {
        std::str::from_utf8(bytes.unwrap_or_default())
            .map_err(|_| not_gemini("the file is not UTF-8 text"))?
    };
    let root = CstRootNode::parse(text, &rules()).map_err(|e| {
        not_gemini(format!(
            "the file is not JSON with comments, which Gemini CLI reads: {e}"
        ))
    })?;
    let Some(node) = root.value().filter(|v| v.as_object().is_some()) else {
        return Err(not_gemini("the file is not a JSON object"));
    };
    no_duplicates(&node)?;
    let Some(Value::Object(value)) = root.to_serde_value() else {
        return Err(not_gemini("the file is not a JSON object"));
    };
    if let Some(auth) = object_at(&value, &["security", "auth"])? {
        if auth.get("selectedType").is_some_and(|t| !t.is_string()) {
            return Err(not_gemini("security.auth.selectedType is not text"));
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
    Ok(object_at(&root, &["security", "auth"])?
        .and_then(|a| a.get("selectedType"))
        .and_then(Value::as_str)
        .map(String::from))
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
            Some(_) => Err(Error::internal("the merged settings are not an object")),
        }
    }
}
