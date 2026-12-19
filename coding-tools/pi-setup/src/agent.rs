use crate::{agent_dir, real_folder, Var};
use pluxy_program::Error;
use pluxy_setup::{apply_agent_tools, clear_agent_tools, AgentTools};
use pluxy_transactions::{merge_lists, Json, Merge, Pin, Vault};
use serde_json::{json, Map, Value};
use std::path::{Path, PathBuf};

const FILE: &str = "mcp.json";
const DIRECT: &str = "direct";

pub fn file(home: &Path, var: Var) -> Result<PathBuf, Error> {
    let agent = agent_dir(home, var)?;
    if !real_folder(&agent) {
        return Err(Error::invalid_request(
            "Pi's folder does not exist yet: connect Pi first",
        ));
    }
    Ok(agent.join(FILE))
}

fn parse(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    let Some(body) = bytes.filter(|b| !b.iter().all(u8::is_ascii_whitespace)) else {
        return Ok(Map::new());
    };
    if body.starts_with(b"\xef\xbb\xbf") {
        return Err(Error::invalid_request(
            "mcp.json starts with a byte order mark: save it as plain UTF-8 first",
        ));
    }
    match Json::parse(body)? {
        Value::Object(root) => Ok(root),
        _ => Err(Error::invalid_request(
            "this is not Pi's mcp.json: it is not a JSON object",
        )),
    }
}

pub fn add_server(before: Option<&[u8]>, a: &AgentTools) -> Result<Vec<u8>, Error> {
    let mut root = parse(before)?;
    root.entry("mcpServers")
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .ok_or_else(|| {
            Error::invalid_request("this is not Pi's mcp.json: mcpServers is not an object")
        })?
        .insert(
            a.server.clone(),
            json!({"command": a.command, "args": a.args, "exposure": DIRECT}),
        );
    Json::render_like(&Value::Object(root), before)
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
        parse(current)?;
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let Some(now) = current else {
            return Ok(None);
        };
        let value = |b: Option<&[u8]>| -> Result<Option<Value>, Error> {
            b.map(|b| parse(Some(b)).map(Value::Object)).transpose()
        };
        let (o, a, c) = (value(original)?, value(applied)?, value(current)?);
        let Some(merged) = merge_lists(o.as_ref(), a.as_ref(), c.as_ref()) else {
            return Ok(None);
        };
        Json::render_like(&merged, Some(now)).map(Some)
    }
}

pub fn apply(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    home: &Path,
    var: Var,
) -> Result<Value, Error> {
    let a = AgentTools::from_input(input)?;
    apply_agent_tools(
        vault,
        data,
        &[file(home, var)?],
        &|_, _: &Pin, before| add_server(before, &a).map(Some),
        &Lists,
    )
}

pub fn clear(vault: &dyn Vault, data: PathBuf, home: &Path, var: Var) -> Result<Value, Error> {
    clear_agent_tools(vault, data, &[file(home, var)?], &Lists)
}

#[cfg(test)]
#[path = "agent_tests.rs"]
mod agent_tests;
