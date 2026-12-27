use crate::settings::{self, strip_bom};
use crate::FOLDER_VAR;
use pluxy_program::Error;
use pluxy_setup::{apply_agent_tools, clear_agent_tools, with_folder, AgentTools, Base};
use pluxy_transactions::{merge_lists, Json, Merge, Pin, Vault};
use serde_json::{json, Map, Value};
use std::io::ErrorKind;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

const USER_FILE: &str = ".claude.json";
const LEGACY_USER_FILE: &str = ".config.json";
const SETTINGS: usize = 0;
const UTF8_BOM: &[u8] = b"\xEF\xBB\xBF";

const PROPER_LOCKFILE_STALE: Duration = Duration::from_secs(10);
const WAIT_FOR_CLAUDE_CODE: Duration = Duration::from_secs(10);
const LOCK_RETRY_EVERY: Duration = Duration::from_millis(50);

pub fn files(base: &Base) -> Result<[PathBuf; 2], Error> {
    let folder = base.folder(FOLDER_VAR, ".claude")?;
    if std::fs::symlink_metadata(&folder).is_err_and(|e| e.kind() == ErrorKind::NotFound) {
        return Err(Error::invalid_request(
            "Claude Code's folder does not exist yet: connect Claude Code first",
        ));
    }
    let legacy = folder.join(LEGACY_USER_FILE);
    let user = if std::fs::symlink_metadata(&legacy).is_ok() {
        legacy
    } else {
        match base.explicit(FOLDER_VAR, false)? {
            Some(dir) => dir.join(USER_FILE),
            None => base.home()?.join(USER_FILE),
        }
    };
    Ok([folder.join("settings.json"), user])
}

pub fn tool_name(server: &str, tool: &str) -> String {
    format!("mcp__{server}__{tool}")
}

fn object<'a>(
    root: &'a mut Map<String, Value>,
    key: &str,
    what: &str,
) -> Result<&'a mut Map<String, Value>, Error> {
    root.entry(key)
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .ok_or_else(|| Error::invalid_request(format!("{what}: {key} is not an object")))
}

fn with_bom_of(before: Option<&[u8]>, out: Vec<u8>) -> Vec<u8> {
    if before.is_some_and(|b| b.starts_with(UTF8_BOM)) {
        [UTF8_BOM, &out].concat()
    } else {
        out
    }
}

pub fn allow(before: Option<&[u8]>, a: &AgentTools) -> Result<Vec<u8>, Error> {
    const WHAT: &str = "these are not Claude Code settings";
    let mut root = settings::parse(before)?;
    let permissions = object(&mut root, "permissions", WHAT)?;
    let list = permissions
        .entry("allow")
        .or_insert_with(|| json!([]))
        .as_array_mut()
        .ok_or_else(|| {
            Error::invalid_request(format!("{WHAT}: permissions.allow is not a list"))
        })?;
    for tool in &a.allow {
        let entry = Value::String(tool_name(&a.server, tool));
        if !list.contains(&entry) {
            list.push(entry);
        }
    }
    let out = Json::render_like(&Value::Object(root), before.map(strip_bom))?;
    Ok(with_bom_of(before, out))
}

fn parse_user(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    let Some(body) = bytes
        .map(strip_bom)
        .filter(|b| !b.iter().all(u8::is_ascii_whitespace))
    else {
        return Ok(Map::new());
    };
    match Json::parse(body)? {
        Value::Object(root) => Ok(root),
        _ => Err(Error::invalid_request(
            "this is not Claude Code's user file: it is not a JSON object",
        )),
    }
}

pub fn add_server(before: Option<&[u8]>, a: &AgentTools) -> Result<Vec<u8>, Error> {
    let mut root = parse_user(before)?;
    let servers = object(
        &mut root,
        "mcpServers",
        "this is not Claude Code's user file",
    )?;
    servers.insert(
        a.server.clone(),
        json!({"type": "stdio", "command": a.command, "args": a.args}),
    );
    let out = Json::render_like(&Value::Object(root), before.map(strip_bom))?;
    Ok(with_bom_of(before, out))
}

pub struct Lists;

impl Merge for Lists {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        if target == SETTINGS {
            settings::parse(current)?;
        }
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let Some(now) = current else {
            return Ok(None);
        };
        let value = |b: Option<&[u8]>| -> Result<Option<Value>, Error> {
            b.map(|b| parse_user(Some(b)).map(Value::Object))
                .transpose()
        };
        let (o, a, c) = (value(original)?, value(applied)?, value(current)?);
        let Some(merged) = merge_lists(o.as_ref(), a.as_ref(), c.as_ref()) else {
            return Ok(None);
        };
        let out = Json::render_like(&merged, Some(strip_bom(now)))?;
        Ok(Some(with_bom_of(current, out)))
    }
}

struct ClaudeCodesLockFolder(PathBuf);

impl ClaudeCodesLockFolder {
    fn take(file: &Path) -> Result<ClaudeCodesLockFolder, Error> {
        let real = pluxy_files::canonicalize(file).unwrap_or_else(|_| file.to_path_buf());
        let mut name = real.clone().into_os_string();
        name.push(".lock");
        let path = PathBuf::from(name);
        let unavailable = |e| Error::unavailable(format!("{}: {e}", path.display()));
        let start = Instant::now();
        loop {
            match std::fs::create_dir(&path) {
                Ok(()) => return Ok(ClaudeCodesLockFolder(path)),
                Err(e) if e.kind() == ErrorKind::AlreadyExists => {
                    if start.elapsed() > WAIT_FOR_CLAUDE_CODE {
                        return Err(Error::unavailable(format!(
                            "Claude Code is writing {}: try again once it is done",
                            real.display()
                        )));
                    }
                    let stale = std::fs::metadata(&path)
                        .and_then(|m| m.modified())
                        .is_ok_and(|t| t.elapsed().unwrap_or_default() > PROPER_LOCKFILE_STALE);
                    if stale {
                        match std::fs::remove_dir(&path) {
                            Ok(()) => continue,
                            Err(e) if e.kind() == ErrorKind::NotFound => {}
                            Err(e) => return Err(unavailable(e)),
                        }
                    }
                    std::thread::sleep(LOCK_RETRY_EVERY);
                }
                Err(e) => return Err(unavailable(e)),
            }
        }
    }
}

impl Drop for ClaudeCodesLockFolder {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir(&self.0);
    }
}

pub fn apply(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    base: impl Into<Base>,
) -> Result<Value, Error> {
    let a = AgentTools::from_input(input)?;
    let files = files(&base.into())?;
    let _lock = ClaudeCodesLockFolder::take(&files[1])?;
    apply_agent_tools(
        vault,
        data,
        &files,
        &|i, _: &Pin, before| match i {
            SETTINGS => allow(before, &a).map(Some),
            _ => add_server(before, &a).map(Some),
        },
        &Lists,
    )
}

pub fn clear(vault: &dyn Vault, data: PathBuf, base: impl Into<Base>) -> Result<Value, Error> {
    let base = base.into();
    with_folder(&base.folder(FOLDER_VAR, ".claude")?, || {
        let files = files(&base)?;
        let _lock = ClaudeCodesLockFolder::take(&files[1])?;
        clear_agent_tools(vault, data, &files, &Lists)
    })
}

#[cfg(test)]
#[path = "agent_tests.rs"]
mod agent_tests;
