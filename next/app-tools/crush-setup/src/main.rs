mod config;

use config::{Checked, Settings};
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_setup::{
    check_base_url, check_key, make_folder, one_target, pinned_read, require_folder,
};
use pluxy_transactions::{
    backup_call, data_dir, json_leaves, Pin, Selection, Target, Transactions,
};
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::PathBuf;

const SET: &str = "crush";
const CONFIG: &str = "crush.json";
const CHANGED: &str = "the config file";
const TARGETS: &str = "targets holds the one config file";
const MODEL_MAX: usize = 240;

struct Crush;

type Var<'a> = &'a dyn Fn(&str) -> Option<OsString>;

fn env(name: &str) -> Option<OsString> {
    std::env::var_os(name)
}

fn absolute(var: Var, name: &str) -> Option<PathBuf> {
    var(name)
        .filter(|v| !v.is_empty())
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
}

fn home_of(var: Var) -> Result<PathBuf, Error> {
    var("HOME")
        .filter(|h| !h.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
}

fn crush_folder(os: &str, var: Var) -> Result<PathBuf, Error> {
    if os == "windows" {
        let local = match absolute(var, "LOCALAPPDATA") {
            Some(l) => l,
            None => home_of(var)?.join("AppData").join("Local"),
        };
        return Ok(local.join("crush"));
    }
    Ok(home_of(var)?.join(".config").join("crush"))
}

fn selection(input: &Value) -> Result<Selection, Error> {
    match input.get("targets") {
        None => {
            let folder = crush_folder(std::env::consts::OS, &env)?;
            require_folder(&folder, "Crush's config folder")?;
            Ok(Selection::File(folder.join(CONFIG)))
        }
        Some(_) => one_target(input, TARGETS, Selection::from_json),
    }
}

fn config_of(bytes: Option<&[u8]>, base_url: Option<&str>) -> Value {
    config::read_back(bytes, base_url)
        .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

fn settings(input: &Value, key: &str) -> Result<Settings, Error> {
    let base = input["base_url"].as_str().unwrap_or_default();
    check_base_url(base)?;
    check_key(key)?;
    let model = input["model"].as_str().unwrap_or_default();
    if model.is_empty() || model.chars().count() > MODEL_MAX || model.chars().any(char::is_control)
    {
        return Err(Error::invalid_request(format!(
            "model is a model ID of 1 to {MODEL_MAX} characters, with no control characters"
        )));
    }
    Ok(Settings {
        base_url: config::base_url_of(base),
        key: Secret::new(key),
        model: model.to_string(),
    })
}

fn recipe() -> Value {
    json!({"client": "Crush", "kind": "terminal", "program": "crush", "args": []})
}

impl Handler for Crush {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &|_, b| json_leaves(b)) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sel = selection(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, bytes) = pinned_read(CHANGED, || {
                    let v = tx.preview(SET, std::slice::from_ref(&sel))?;
                    let (_, b) = Target::resolve(&sel)?.read_now()?;
                    Ok((v, b))
                })?;
                v["config"] = config_of(bytes.as_deref(), input["base_url"].as_str());
                Ok(v)
            }
            "folders" => {
                let folder = crush_folder(std::env::consts::OS, &env)?;
                let created = make_folder(&folder)
                    .map_err(|e| Error::unavailable(format!("{}: {e}", folder.display())))?;
                Ok(json!({"created": created, "folder": folder}))
            }
            "apply" => {
                let pin = one_target(input, TARGETS, Pin::from_json)?;
                let key = input["key"]
                    .as_str()
                    .and_then(|r| call.secrets.get(r))
                    .and_then(Value::as_str)
                    .ok_or_else(|| {
                        Error::invalid_request("key names no secret the app delivered")
                    })?;
                let s = settings(input, key)?;
                Transactions::new(call, data_dir()?).apply(
                    SET,
                    &[pin],
                    &|_, _, before| config::apply(before, &s).map(Some),
                    &Checked,
                    &mut |_| {},
                )
            }
            "clear" => Transactions::new(call, data_dir()?).clear(
                SET,
                &[one_target(input, TARGETS, Pin::from_json)?],
                &Checked,
                &mut |_| {},
            ),
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &[one_target(input, TARGETS, Pin::from_json)?],
                &mut |_| {},
            ),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => Ok(recipe()),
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
#[path = "config_tests.rs"]
mod config_tests;

#[cfg(test)]
#[path = "main_tests.rs"]
mod main_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(Crush) {
        eprintln!("crush-setup: {e}");
        std::process::exit(1);
    }
}
