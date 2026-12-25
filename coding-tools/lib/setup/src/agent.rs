use pluxy_program::Error;
use pluxy_transactions::{Image, Merge, Pin, Selection, Target, Transactions, Vault};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};

pub const AGENT_TOOLS: &str = "agent-tools";

const NAME_MAX: usize = 64;
const TEXT_MAX: usize = 4096;
const ARGS_MAX: usize = 16;
const TOOLS_MAX: usize = 64;

#[derive(Clone, Debug, PartialEq)]
pub struct AgentTools {
    pub server: String,
    pub command: String,
    pub args: Vec<String>,
    pub allow: Vec<String>,
}

fn name(s: &str) -> bool {
    (1..=NAME_MAX).contains(&s.len())
        && s.bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
}

fn text(s: &str) -> bool {
    !s.is_empty() && s.len() <= TEXT_MAX && !s.chars().any(char::is_control)
}

fn list(input: &Value, field: &str, max: usize, ok: fn(&str) -> bool) -> Option<Vec<String>> {
    let items = input[field].as_array().filter(|l| l.len() <= max)?;
    let out: Vec<String> = items
        .iter()
        .map(|v| v.as_str().filter(|s| ok(s)).map(String::from))
        .collect::<Option<_>>()?;
    let distinct = out.iter().enumerate().all(|(i, s)| !out[..i].contains(s));
    distinct.then_some(out)
}

impl AgentTools {
    pub fn from_input(input: &Value) -> Result<AgentTools, Error> {
        let server = input["server"]
            .as_str()
            .filter(|s| name(s))
            .ok_or_else(|| Error::invalid_request("server is 1 to 64 letters, digits, _ and -"))?;
        let command = input["command"]
            .as_str()
            .filter(|c| text(c) && Path::new(c).is_absolute())
            .ok_or_else(|| Error::invalid_request("command is the program's absolute path"))?;
        let args = list(input, "args", ARGS_MAX, text).ok_or_else(|| {
            Error::invalid_request(format!(
                "args lists at most {ARGS_MAX} arguments, with no control characters"
            ))
        })?;
        let allow = list(input, "allow", TOOLS_MAX, name).ok_or_else(|| {
            Error::invalid_request(format!(
                "allow lists at most {TOOLS_MAX} distinct tool names of letters, digits, _ and -"
            ))
        })?;
        Ok(AgentTools {
            server: server.to_string(),
            command: command.to_string(),
            args,
            allow,
        })
    }
}

fn pins(files: &[PathBuf]) -> Result<Vec<Pin>, Error> {
    files
        .iter()
        .map(|f| Target::resolve(&Selection::File(f.clone())).map(|t| t.pin))
        .collect()
}

fn reply(out: Value, pins: &[Pin], edited: Value) -> Value {
    let mut out = out;
    out["targets"] = json!(pins.iter().map(|p| &p.target).collect::<Vec<_>>());
    out["absent"] = json!(pins
        .iter()
        .filter(|p| p.sha256.is_none())
        .map(|p| &p.target)
        .collect::<Vec<_>>());
    out["edited"] = edited;
    out
}

pub fn apply_agent_tools(
    vault: &dyn Vault,
    data: PathBuf,
    files: &[PathBuf],
    image: &Image<'_>,
    merge: &dyn Merge,
) -> Result<Value, Error> {
    let pins = pins(files)?;
    let out =
        Transactions::new(vault, data).apply(AGENT_TOOLS, &pins, image, merge, &mut |_| {})?;
    Ok(reply(out, &pins, json!([])))
}

pub fn clear_agent_tools(
    vault: &dyn Vault,
    data: PathBuf,
    files: &[PathBuf],
    merge: &dyn Merge,
) -> Result<Value, Error> {
    let pins = pins(files)?;
    let tx = Transactions::new(vault, data);
    let sels: Vec<Selection> = pins.iter().map(|p| p.selection.clone()).collect();
    let preview = tx.preview(AGENT_TOOLS, &sels, merge)?;
    if preview["applied"] != json!(true) {
        return Ok(reply(
            json!({"outcome": "unchanged", "changed": []}),
            &pins,
            preview["edited"].clone(),
        ));
    }
    let out = tx.clear(AGENT_TOOLS, &pins, merge, &mut |_| {})?;
    Ok(reply(out, &pins, preview["edited"].clone()))
}
