use crate::json_leaves;
use jsonc_parser::cst::{CstInputValue, CstNode, CstObject, CstRootNode};
use jsonc_parser::ParseOptions;
use pluxy_program::Error;
use serde_json::{Map, Value};
use std::collections::HashSet;

pub type Parse = fn(Option<&[u8]>) -> Result<Doc, Error>;
pub type Combine = fn(Option<&Value>, Option<&Value>, Option<&Value>) -> Option<Value>;

pub struct Format {
    pub file: &'static str,
    pub syntax: &'static str,
    pub allow_trailing_commas: bool,
}

pub struct Doc {
    root: CstRootNode,
    trailing_newline: bool,
    pub value: Map<String, Value>,
}

impl Format {
    pub fn invalid(&self, why: impl std::fmt::Display) -> Error {
        Error::invalid_request(format!("this is not {}: {why}", self.file))
    }

    fn rules(&self) -> ParseOptions {
        ParseOptions {
            allow_comments: true,
            allow_loose_object_property_names: false,
            allow_trailing_commas: self.allow_trailing_commas,
            allow_missing_commas: false,
            allow_single_quoted_strings: false,
            allow_hexadecimal_numbers: false,
            allow_unary_plus_numbers: false,
            allow_bare_decimal_point_numbers: false,
            allow_non_finite_numbers: false,
            allow_extended_string_escapes: false,
        }
    }

    fn no_duplicates(&self, node: &CstNode) -> Result<(), Error> {
        if let Some(o) = node.as_object() {
            let mut seen = HashSet::new();
            for p in o.properties() {
                let name = p.decoded_name().unwrap_or_default();
                if !seen.insert(name.clone()) {
                    return Err(self.invalid(format!("it names {name:?} twice")));
                }
                if let Some(v) = p.value() {
                    self.no_duplicates(&v)?;
                }
            }
        } else if let Some(a) = node.as_array() {
            for e in a.elements() {
                self.no_duplicates(&e)?;
            }
        }
        Ok(())
    }

    pub fn read(&self, bytes: Option<&[u8]>) -> Result<Doc, Error> {
        let blank = bytes.is_none_or(|b| b.iter().all(u8::is_ascii_whitespace));
        if bytes.is_some_and(|b| b.starts_with(b"\xEF\xBB\xBF")) {
            return Err(
                self.invalid("the file starts with a byte order mark (BOM): save it without one")
            );
        }
        let text = if blank {
            "{}"
        } else {
            std::str::from_utf8(bytes.unwrap_or_default())
                .map_err(|_| self.invalid("the file is not UTF-8 text"))?
        };
        let root = CstRootNode::parse(text, &self.rules())
            .map_err(|e| self.invalid(format!("the file is not {}: {e}", self.syntax)))?;
        let Some(node) = root.value().filter(|v| v.as_object().is_some()) else {
            return Err(self.invalid("the file is not a JSON object"));
        };
        self.no_duplicates(&node)?;
        let Some(Value::Object(value)) = root.to_serde_value() else {
            return Err(self.invalid("the file is not a JSON object"));
        };
        Ok(Doc {
            root,
            trailing_newline: blank || text.ends_with('\n'),
            value,
        })
    }

    pub fn object_at<'a>(
        &self,
        root: &'a Map<String, Value>,
        path: &[&str],
    ) -> Result<Option<&'a Map<String, Value>>, Error> {
        let mut at = root;
        for (i, k) in path.iter().enumerate() {
            match at.get(*k) {
                None => return Ok(None),
                Some(Value::Object(o)) => at = o,
                Some(_) => {
                    return Err(self.invalid(format!("{} is not an object", path[..=i].join("."))))
                }
            }
        }
        Ok(Some(at))
    }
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

pub fn leaves(parse: Parse, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
    if bytes.iter().all(u8::is_ascii_whitespace) {
        return Some(Vec::new());
    }
    let value = parse(Some(bytes)).ok()?.value;
    json_leaves(&serde_json::to_vec(&Value::Object(value)).ok()?)
}

pub fn merge(
    parse: Parse,
    combine: Combine,
    not_object: &str,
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
    match combine(o.as_ref(), a.as_ref(), Some(&c)) {
        None => Ok(None),
        Some(Value::Object(want)) => Ok(Some(doc.edit(&want))),
        Some(_) => Err(Error::internal(not_object)),
    }
}
