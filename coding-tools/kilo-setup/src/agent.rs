use crate::config::{self, Doc};
use crate::{config_folder, config_in, Var};
use pluxy_program::Error;
use pluxy_setup::{apply_agent_tools, clear_agent_tools, require_folder, AgentTools};
use pluxy_transactions::{merge_lists, Merge, Pin, Vault};
use serde_json::{json, Map, Value};
use std::path::PathBuf;

const ASK: &str = "ask";
const ALLOW: &str = "allow";

pub fn file(var: Var) -> Result<PathBuf, Error> {
    let folder = config_folder(var)?;
    require_folder(&folder, "Kilo's config folder").map_err(|_| {
        Error::invalid_request("Kilo's config folder does not exist yet: connect Kilo first")
    })?;
    Ok(config_in(&folder))
}

fn rules(a: &AgentTools) -> Vec<(String, &'static str)> {
    std::iter::once((format!("{}_*", a.server), ASK))
        .chain(
            a.allow
                .iter()
                .map(|tool| (format!("{}_{tool}", a.server), ALLOW)),
        )
        .collect()
}

fn object<'a>(
    root: &'a mut Map<String, Value>,
    key: &str,
) -> Result<&'a mut Map<String, Value>, Error> {
    root.entry(key)
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .ok_or_else(|| {
            Error::invalid_request(format!("this is not a Kilo config: {key} is not an object"))
        })
}

fn ours(key: &str, a: &AgentTools) -> bool {
    rules(a).iter().any(|(k, _)| k == key)
}

fn without_our_rules(doc: Doc, a: &AgentTools) -> Result<Doc, Error> {
    let mut want = doc.value.clone();
    let Some(permission) = want.get_mut("permission").and_then(Value::as_object_mut) else {
        return Ok(doc);
    };
    if !permission.keys().any(|k| ours(k, a)) {
        return Ok(doc);
    }
    permission.retain(|k, _| !ours(k, a));
    let stripped = doc.edit(&want);
    config::parse(Some(&stripped))
}

pub fn add_server(before: Option<&[u8]>, a: &AgentTools) -> Result<Vec<u8>, Error> {
    let doc = without_our_rules(config::parse(before)?, a)?;
    let mut want = doc.value.clone();
    let mut command = vec![Value::String(a.command.clone())];
    command.extend(a.args.iter().cloned().map(Value::String));
    let mcp = object(&mut want, "mcp")?;
    mcp.insert(
        a.server.clone(),
        json!({"type": "local", "command": command, "enabled": true}),
    );
    if !matches!(want.get("permission"), Some(Value::String(_))) {
        let permission = object(&mut want, "permission")?;
        for (key, effect) in rules(a) {
            permission.insert(key, json!(effect));
        }
    }
    Ok(doc.edit(&want))
}

struct Lists;

impl Merge for Lists {
    fn merge(
        &self,
        _target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        let doc = current.map(|c| config::parse(Some(c))).transpose()?;
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let Some(doc) = doc else {
            return Ok(None);
        };
        let value = |b: Option<&[u8]>| -> Result<Option<Value>, Error> {
            b.map(|b| config::parse(Some(b)).map(|d| Value::Object(d.value)))
                .transpose()
        };
        let (o, a) = (value(original)?, value(applied)?);
        let c = Value::Object(doc.value.clone());
        match merge_lists(o.as_ref(), a.as_ref(), Some(&c)) {
            None => Ok(None),
            Some(Value::Object(want)) => Ok(Some(doc.edit(&want))),
            Some(_) => Err(Error::internal("the merged config is not an object")),
        }
    }
}

pub fn apply(vault: &dyn Vault, data: PathBuf, input: &Value, var: Var) -> Result<Value, Error> {
    let a = AgentTools::from_input(input)?;
    apply_agent_tools(
        vault,
        data,
        &[file(var)?],
        &|_, _: &Pin, before| add_server(before, &a).map(Some),
        &Lists,
    )
}

pub fn clear(vault: &dyn Vault, data: PathBuf, var: Var) -> Result<Value, Error> {
    clear_agent_tools(vault, data, &[file(var)?], &Lists)
}

#[cfg(test)]
#[path = "agent_tests.rs"]
mod agent_tests;
