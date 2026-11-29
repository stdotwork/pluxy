mod settings;

use pluxy_program::{run, Call, Error, Handler};
use pluxy_transactions::{
    backup_call, data_dir, json_leaves, sha256_of, Pin, Selection, Target, Transactions, Vault,
};
use serde_json::{json, Map, Value};
use settings::{Checked, Settings};
use std::ffi::OsString;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};

const SET: &str = "claude-code";

struct ClaudeCode;

fn default_file(home: Option<OsString>) -> Result<(PathBuf, PathBuf), Error> {
    let home = home
        .filter(|h| !h.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))?;
    let folder = home.join(".claude");
    let file = folder.join("settings.json");
    Ok((folder, file))
}

fn absent(path: &Path) -> bool {
    std::fs::symlink_metadata(path).is_err_and(|e| e.kind() == ErrorKind::NotFound)
}

fn unmade(folder: &Path, file: &Path) -> Result<Value, Error> {
    let parent = folder.parent().unwrap_or(folder);
    let real = std::fs::canonicalize(parent)
        .map_err(|e| Error::unavailable(format!("{}: {e}", parent.display())))?;
    let target = real.join(".claude").join("settings.json");
    Ok(json!({
        "selected": file,
        "link": null,
        "target": target,
        "identity": {"link": null, "parent": null, "file": null},
        "sha256": null,
    }))
}

enum Default {
    File(Selection),
    Unmade { folder: PathBuf, target: Value },
}

fn default_selection(home: Option<OsString>) -> Result<Default, Error> {
    let (folder, file) = default_file(home)?;
    if absent(&folder) {
        let target = unmade(&folder, &file)?;
        return Ok(Default::Unmade { folder, target });
    }
    Ok(Default::File(Selection::File(file)))
}

fn make_folder(folder: &Path) -> Result<bool, Error> {
    match std::fs::create_dir(folder) {
        Ok(()) => Ok(true),
        Err(e) if e.kind() == ErrorKind::AlreadyExists => Ok(false),
        Err(e) => Err(Error::unavailable(format!("{}: {e}", folder.display()))),
    }
}

fn unmade_refusal(op: &str) -> Error {
    match op {
        "clear" | "restore" => Error::invalid_request(format!(
            "{SET} is not applied to these targets: Claude Code's folder does not exist yet"
        )),
        _ => Error::invalid_request(
            "Claude Code's folder does not exist yet, so there is no settings file to back up or restore; Connect makes it",
        ),
    }
}

fn is_unmade(input: &Value) -> bool {
    input["targets"][0]["identity"]
        .get("parent")
        .is_some_and(Value::is_null)
}

fn settings_of(bytes: Option<&[u8]>, base_url: Option<&str>) -> Value {
    settings::read_back(bytes, base_url)
        .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

fn pinned_read(
    mut read: impl FnMut() -> Result<(Value, Option<Vec<u8>>), Error>,
) -> Result<(Value, Option<Vec<u8>>), Error> {
    for _ in 0..2 {
        let (v, bytes) = read()?;
        if v["targets"][0]["sha256"] == json!(sha256_of(bytes.as_deref())) {
            return Ok((v, bytes));
        }
    }
    Err(Error::unavailable(
        "the settings file changed while it was read: read it again",
    ))
}

fn one<T>(input: &Value, f: fn(&Value) -> Result<T, Error>) -> Result<T, Error> {
    match input["targets"].as_array().map(Vec::as_slice) {
        Some([t]) => f(t),
        _ => Err(Error::invalid_request(
            "targets holds the one settings file",
        )),
    }
}

fn selection(input: &Value, home: Option<OsString>) -> Result<Default, Error> {
    match input.get("targets") {
        None => default_selection(home),
        Some(_) => one(input, Selection::from_json).map(Default::File),
    }
}

fn preview(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    home: Option<OsString>,
) -> Result<Value, Error> {
    let base_url = input["base_url"].as_str();
    let sel = match selection(input, home)? {
        Default::File(sel) => sel,
        Default::Unmade { folder, target } => {
            return Ok(json!({
                "set": SET,
                "targets": [target],
                "applied": false,
                "edited": [false],
                "settings": settings_of(None, base_url),
                "create_folder": folder,
            }))
        }
    };
    let tx = Transactions::new(vault, data);
    let (mut v, bytes) = pinned_read(|| {
        let v = tx.preview(SET, std::slice::from_ref(&sel))?;
        let (_, bytes) = Target::resolve(&sel)?.read_now()?;
        Ok((v, bytes))
    })?;
    v["settings"] = settings_of(bytes.as_deref(), base_url);
    Ok(v)
}

fn apply(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    secrets: &Map<String, Value>,
    home: Option<OsString>,
) -> Result<Value, Error> {
    let key = input["key"]
        .as_str()
        .and_then(|r| secrets.get(r))
        .and_then(Value::as_str)
        .ok_or_else(|| Error::invalid_request("key names no secret the app delivered"))?;
    let s = Settings::from_input(input, key)?;
    let Some(asked) = input.get("create_folder") else {
        let pin = one(input, Pin::from_json)?;
        return write(vault, data, pin, &s);
    };
    let (folder, file) = default_file(home)?;
    let target = unmade(&folder, &file)?;
    if *asked != json!(folder) || input["targets"] != json!([target]) {
        return Err(Error::invalid_request(
            "create_folder is Claude Code's folder in the home folder, and targets the preview's target in it",
        ));
    }
    let made = make_folder(&folder)?;
    let r = Target::resolve(&Selection::File(file)).and_then(|t| {
        let p = t.pin;
        if json!(p.target) != target["target"] || p.link.is_some() || p.sha256.is_some() {
            return Err(Error::invalid_request(format!(
                "{} changed since it was read: read the settings again",
                folder.display()
            )));
        }
        write(vault, data, p, &s)
    });
    if r.is_err() && made {
        let _ = std::fs::remove_dir(&folder);
    }
    r
}

fn write(vault: &dyn Vault, data: PathBuf, pin: Pin, s: &Settings) -> Result<Value, Error> {
    Transactions::new(vault, data).apply(
        SET,
        &[pin],
        &|_, _, before| settings::apply(before, s).map(Some),
        &Checked,
        &mut |_| {},
    )
}

impl Handler for ClaudeCode {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        let home = || std::env::var_os("HOME");
        if !matches!(call.op.as_str(), "preview" | "apply") && is_unmade(input) {
            return Err(unmade_refusal(&call.op));
        }
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &|_, b| json_leaves(b)) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => preview(call, data_dir()?, input, home()),
            "apply" => apply(call, data_dir()?, input, &call.secrets, home()),
            "clear" => Transactions::new(call, data_dir()?).clear(
                SET,
                &[one(input, Pin::from_json)?],
                &Checked,
                &mut |_| {},
            ),
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &[one(input, Pin::from_json)?],
                &mut |_| {},
            ),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => Ok(json!({
                "client": "Claude Code",
                "kind": "terminal",
                "program": "claude",
                "args": [],
            })),
            op => Err(Error::unsupported(format!("no operation {op}"))),
        }
    }

    fn reconcile(&self, call: &Call, _unknown: &[Value], journals: &[Value]) -> Result<(), Error> {
        Transactions::new(call, data_dir()?)
            .reconcile(journals)
            .map(|_| ())
    }
}

#[cfg(test)]
#[path = "settings_tests.rs"]
mod settings_tests;

#[cfg(test)]
#[path = "main_tests.rs"]
mod main_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(ClaudeCode) {
        eprintln!("claude-code: {e}");
        std::process::exit(1);
    }
}
