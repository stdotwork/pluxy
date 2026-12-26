use crate::settings::{self, Doc};
use crate::{gemini_folder, Var};
use pluxy_program::Error;
use pluxy_setup::{
    apply_agent_tools, clear_agent_tools, make_folder, require_folder, with_folder, AgentTools,
};
use pluxy_transactions::{merge_lists, Merge, Pin, Vault};
use serde_json::{json, Map, Value};
use std::path::{Path, PathBuf};

const SETTINGS: usize = 0;
const POLICIES: &str = "policies";
const POLICY_FILE: &str = "pluxy-agent-tools.toml";
const PRIORITY: u32 = 100;

pub fn files(var: Var) -> Result<[PathBuf; 2], Error> {
    let folder = gemini_folder(var)?;
    require_folder(&folder, "Gemini CLI's folder").map_err(|_| {
        Error::invalid_request("Gemini CLI's folder does not exist yet: connect Gemini CLI first")
    })?;
    Ok([
        folder.join("settings.json"),
        folder.join(POLICIES).join(POLICY_FILE),
    ])
}

pub fn policy(a: &AgentTools) -> Vec<u8> {
    a.allow
        .iter()
        .map(|tool| {
            format!(
                "[[rule]]\nmcpName = \"{}\"\ntoolName = \"{tool}\"\ndecision = \"allow\"\npriority = {PRIORITY}\n",
                a.server
            )
        })
        .collect::<Vec<_>>()
        .join("\n")
        .into_bytes()
}

fn object<'a>(
    root: &'a mut Map<String, Value>,
    key: &str,
) -> Result<&'a mut Map<String, Value>, Error> {
    root.entry(key)
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .ok_or_else(|| {
            Error::invalid_request(format!(
                "this is not a Gemini CLI settings file: {key} is not an object"
            ))
        })
}

pub fn add_server(before: Option<&[u8]>, a: &AgentTools) -> Result<Vec<u8>, Error> {
    let doc: Doc = settings::parse(before)?;
    let mut want = doc.value.clone();
    object(&mut want, "mcpServers")?.insert(
        a.server.clone(),
        json!({"command": a.command, "args": a.args}),
    );
    Ok(doc.edit(&want))
}

struct Lists;

impl Merge for Lists {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        if target != SETTINGS {
            return Ok(if current == applied {
                original.map(<[u8]>::to_vec)
            } else {
                current.map(<[u8]>::to_vec)
            });
        }
        let doc = current.map(|c| settings::parse(Some(c))).transpose()?;
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let Some(doc) = doc else {
            return Ok(None);
        };
        let value = |b: Option<&[u8]>| -> Result<Option<Value>, Error> {
            b.map(|b| settings::parse(Some(b)).map(|d| Value::Object(d.value)))
                .transpose()
        };
        let (o, a) = (value(original)?, value(applied)?);
        let c = Value::Object(doc.value.clone());
        match merge_lists(o.as_ref(), a.as_ref(), Some(&c)) {
            None => Ok(None),
            Some(Value::Object(want)) => Ok(Some(doc.edit(&want))),
            Some(_) => Err(Error::internal("the merged settings are not an object")),
        }
    }
}

pub fn apply(vault: &dyn Vault, data: PathBuf, input: &Value, var: Var) -> Result<Value, Error> {
    let a = AgentTools::from_input(input)?;
    let files = files(var)?;
    if let Some(folder) = files[1].parent() {
        make_folder(folder)
            .map_err(|e| Error::unavailable(format!("{}: {e}", folder.display())))?;
    }
    let out = apply_agent_tools(
        vault,
        data,
        &files,
        &|i, _: &Pin, before| match i {
            SETTINGS => add_server(before, &a).map(Some),
            _ => Ok(Some(policy(&a))),
        },
        &Lists,
    );
    if out.is_err() {
        if let Some(folder) = files[1].parent() {
            remove_if_empty(folder);
        }
    }
    out
}

pub fn clear(vault: &dyn Vault, data: PathBuf, var: Var) -> Result<Value, Error> {
    let files = files(var)?;
    let policies = gemini_folder(var)?.join(POLICIES);
    let out = with_folder(&policies, || clear_agent_tools(vault, data, &files, &Lists))?;
    remove_if_empty(&policies);
    Ok(out)
}

fn remove_if_empty(folder: &Path) {
    let _ = std::fs::remove_dir(folder);
}

#[cfg(test)]
#[path = "agent_tests.rs"]
mod agent_tests;
