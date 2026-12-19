use crate::{config, Checked, FOLDER_VAR};
use pluxy_program::Error;
use pluxy_setup::{apply_agent_tools, clear_agent_tools, AgentTools, Base};
use pluxy_transactions::toml::toml_edit::{Array, Item, Table};
use pluxy_transactions::toml::{set, table_mut};
use pluxy_transactions::{Pin, Vault};
use serde_json::Value;
use std::io::ErrorKind;
use std::path::PathBuf;

const APPROVE: &str = "approve";
const ASK: &str = "prompt";

pub fn file(base: &Base) -> Result<PathBuf, Error> {
    let folder = base.folder(FOLDER_VAR, ".codex")?;
    if std::fs::symlink_metadata(&folder).is_err_and(|e| e.kind() == ErrorKind::NotFound) {
        return Err(Error::invalid_request(
            "Codex's folder does not exist yet: connect Codex first",
        ));
    }
    Ok(folder.join("config.toml"))
}

pub fn add_server(before: Option<&[u8]>, a: &AgentTools) -> Result<Vec<u8>, Error> {
    let mut doc = config::parse(before)?;
    let root = doc.as_table_mut();
    if root.get("mcp_servers").is_some_and(|i| !i.is_table()) {
        return Err(Error::invalid_request(
            "these are not Codex settings: mcp_servers is not a table",
        ));
    }
    let servers = table_mut(root, "mcp_servers", true);
    let mut server = Table::new();
    set(&mut server, "command", a.command.as_str());
    set(
        &mut server,
        "args",
        a.args.iter().map(String::as_str).collect::<Array>(),
    );
    set(&mut server, "default_tools_approval_mode", ASK);
    if !a.allow.is_empty() {
        let tools = table_mut(&mut server, "tools", true);
        for tool in &a.allow {
            set(table_mut(tools, tool, false), "approval_mode", APPROVE);
        }
    }
    servers.insert(&a.server, Item::Table(server));
    Ok(doc.to_string().into_bytes())
}

pub fn apply(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    base: impl Into<Base>,
) -> Result<Value, Error> {
    let a = AgentTools::from_input(input)?;
    let file = file(&base.into())?;
    apply_agent_tools(
        vault,
        data,
        &[file],
        &|_, _: &Pin, before| add_server(before, &a).map(Some),
        &Checked,
    )
}

pub fn clear(vault: &dyn Vault, data: PathBuf, base: impl Into<Base>) -> Result<Value, Error> {
    let file = file(&base.into())?;
    clear_agent_tools(vault, data, &[file], &Checked)
}

#[cfg(test)]
#[path = "agent_tests.rs"]
mod agent_tests;
