use crate::pi::{FOLDER, OLD_FOLDER};
use pluxy_program::Error;
use pluxy_transactions::{sha256_of, Folder, Id, Pin, Selection, Target, Transactions};
use serde_json::Value;
use std::fs;
use std::path::{Path, PathBuf};

pub const VERSION: &str = "1.4.25-pluxy.3";

pub const MARKER: &str = ".pluxy-adapter.json";
const PACKAGE: &str = "pluxy/pi-setup";
const ADAPTER: &str = "pluxy-pi-provider";

const FILES: &[(&str, &[u8])] = &[
    ("LICENSE", include_bytes!("../adapter/LICENSE")),
    ("package.json", include_bytes!("../adapter/package.json")),
    (
        "extensions/auto-compact.ts",
        include_bytes!("../adapter/extensions/auto-compact.ts"),
    ),
    (
        "extensions/codex-stream.ts",
        include_bytes!("../adapter/extensions/codex-stream.ts"),
    ),
    (
        "extensions/fast-footer.ts",
        include_bytes!("../adapter/extensions/fast-footer.ts"),
    ),
    (
        "extensions/fast.ts",
        include_bytes!("../adapter/extensions/fast.ts"),
    ),
    (
        "extensions/index.ts",
        include_bytes!("../adapter/extensions/index.ts"),
    ),
    (
        "extensions/lib.ts",
        include_bytes!("../adapter/extensions/lib.ts"),
    ),
    (
        "extensions/pause.ts",
        include_bytes!("../adapter/extensions/pause.ts"),
    ),
    (
        "extensions/retry.ts",
        include_bytes!("../adapter/extensions/retry.ts"),
    ),
    (
        "extensions/tps.ts",
        include_bytes!("../adapter/extensions/tps.ts"),
    ),
];

pub fn marker(version: &str) -> String {
    format!(
        "{{\n  \"package\": \"{PACKAGE}\",\n  \"adapter\": \"{ADAPTER}\",\n  \"version\": \"{version}\"\n}}\n"
    )
}

#[derive(Debug, PartialEq, Eq)]
pub enum State {
    Absent,
    Installed(Option<String>),
    Incomplete(Option<String>, &'static str),
    Foreign,
}

impl State {
    pub fn owned(&self) -> bool {
        matches!(self, State::Installed(_) | State::Incomplete(..))
    }

    pub fn to_json(&self) -> Value {
        let (installed, version, foreign) = match self {
            State::Absent => (false, None, false),
            State::Installed(v) => (true, v.clone(), false),
            State::Incomplete(v, _) => (false, v.clone(), false),
            State::Foreign => (false, None, true),
        };
        serde_json::json!({
            "installed": installed,
            "version": version,
            "bundled": VERSION,
            "update": matches!(self, State::Incomplete(..)) || installed && version.as_deref() != Some(VERSION),
            "foreign": foreign,
        })
    }
}

pub fn folder(agent: &Path) -> PathBuf {
    agent.join(FOLDER)
}

pub fn state(agent: &Path) -> State {
    let state = state_of(agent, FOLDER);
    let State::Installed(version) = state else {
        return state;
    };
    let dir = folder(agent);
    let bundled = version.as_deref() == Some(VERSION);
    for &(name, _) in FILES {
        let required = matches!(name, "package.json" | "extensions/index.ts")
            || bundled && name.ends_with(".ts");
        if required
            && !fs::symlink_metadata(dir.join(name)).is_ok_and(|m| m.is_file() && m.len() > 0)
        {
            return State::Incomplete(version, name);
        }
    }
    State::Installed(version)
}

fn state_of(agent: &Path, name: &str) -> State {
    let dir = agent.join(name);
    match fs::symlink_metadata(&dir) {
        Err(_) => return State::Absent,
        Ok(m) if !m.is_dir() => return State::Foreign,
        Ok(_) => {}
    }
    of_marker(fs::read(dir.join(MARKER)).ok().as_deref())
}

fn of_marker(bytes: Option<&[u8]>) -> State {
    let marker: Option<Value> = bytes.and_then(|b| serde_json::from_slice(b).ok());
    match marker {
        Some(m) if m["package"] == PACKAGE => {
            State::Installed(m["version"].as_str().map(String::from))
        }
        _ => State::Foreign,
    }
}

pub fn foreign(agent: &Path) -> Error {
    Error::invalid_request(format!(
        "{} is not pluxy's: move it away to install pluxy's Pi plugin",
        folder(agent).display()
    ))
}

pub fn changed(agent: &Path, why: &str) -> Error {
    Error::invalid_request(format!(
        "the Pi plugin's folder changed since the preview ({why}): {}; preview it again",
        folder(agent).display()
    ))
}

pub fn selection(agent: &Path) -> Selection {
    selection_of(agent, FOLDER)
}

fn selection_of(agent: &Path, name: &str) -> Selection {
    Selection::Root {
        root: agent.to_path_buf(),
        path: format!("{name}/{MARKER}"),
    }
}

pub fn pinned(agent: &Path, pin: &Pin) -> Result<Folder, Error> {
    Folder::pinned(pin).map_err(|e| {
        if e.message.contains("preview it again") {
            e
        } else {
            changed(agent, &e.message)
        }
    })
}

fn put(tx: &Transactions, folder: &Folder) -> Result<Folder, Error> {
    let marker = marker(VERSION);
    let mut files: Vec<(&str, &[u8])> = FILES.to_vec();
    files.push((MARKER, marker.as_bytes()));
    tx.put_folder(crate::SET, folder, &files)
}

pub fn ensure(tx: &Transactions, agent: &Path) -> Result<Option<Folder>, Error> {
    match state(agent) {
        State::Installed(_) => Ok(None),
        State::Incomplete(_, missing) => Err(Error::invalid_request(format!(
            "Pi's plugin is incomplete (missing or unusable {missing}): move {} aside and connect again",
            folder(agent).display()
        ))),
        State::Foreign => Err(foreign(agent)),
        State::Absent => put(tx, &Folder::empty(agent, FOLDER, MARKER)?).map(Some),
    }
}

pub fn update(tx: &Transactions, pinned: &Folder) -> Result<(), Error> {
    put(tx, pinned).map(|_| ())
}

pub fn remove(tx: &Transactions, pinned: &Folder) -> Result<(), Error> {
    tx.remove_folder(crate::SET, pinned)
}

pub fn remove_old(tx: &Transactions, root: &Path, id: Id) -> Result<bool, Error> {
    remove_named(tx, root, id, OLD_FOLDER)
}

pub fn remove_in(tx: &Transactions, root: &Path, id: Id) -> Result<bool, Error> {
    remove_named(tx, root, id, FOLDER)
}

fn remove_named(tx: &Transactions, root: &Path, id: Id, name: &str) -> Result<bool, Error> {
    if !matches!(state_of(root, name), State::Installed(_)) {
        return Ok(false);
    }
    let t = Target::resolve(&selection_of(root, name))?;
    if t.pin.root_id != Some(id) {
        return Ok(false);
    }
    let (_, bytes) = t.read_now()?;
    if sha256_of(bytes.as_deref()) != t.pin.sha256
        || !matches!(of_marker(bytes.as_deref()), State::Installed(_))
    {
        return Ok(false);
    }
    let pin = t.pin.clone();
    drop(t);
    tx.remove_folder(crate::SET, &Folder::pinned(&pin)?)?;
    Ok(true)
}

#[cfg(test)]
pub fn files() -> &'static [(&'static str, &'static [u8])] {
    FILES
}
