mod agent;
mod config;

use config::{Checked, Settings};
use pluxy_program::{run, Call, Error, Handler};
use pluxy_setup::{make_folder, one_target, pinned_read, require_folder, Base};
use pluxy_transactions::{backup_call, data_dir, Pin, Selection, Target, Transactions};
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::{Path, PathBuf};

const SET: &str = "opencode";

const DESKTOP_DIR: &str = "/opt/OpenCode";

struct OpenCode;

fn home() -> Result<PathBuf, Error> {
    std::env::var_os("HOME")
        .filter(|h| !h.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
}

/// OpenCode reads both, `opencode.jsonc` last, so its values win.
pub fn config_in(folder: &Path) -> PathBuf {
    let (jsonc, json) = (folder.join("opencode.jsonc"), folder.join("opencode.json"));
    let exists = |p: &Path| p.symlink_metadata().is_ok();
    if !exists(&jsonc) && exists(&json) {
        json
    } else {
        jsonc
    }
}

type Var<'a> = &'a dyn Fn(&str) -> Option<OsString>;

fn env(name: &str) -> Option<OsString> {
    std::env::var_os(name)
}

pub fn config_folder(var: Var) -> Result<PathBuf, Error> {
    let base = Base {
        home: var("HOME"),
        folder: var("XDG_CONFIG_HOME"),
    };
    Ok(base.folder("XDG_CONFIG_HOME", ".config")?.join("opencode"))
}

fn default_file() -> Result<PathBuf, Error> {
    Ok(config_in(&config_folder(&env)?))
}

/// `ai.opencode` (2.x), else `ai.opencode.desktop` (1.x) when only that exists.
pub fn desktop_in(folder: &Path) -> PathBuf {
    let (now, older) = (
        folder.join("ai.opencode"),
        folder.join("ai.opencode.desktop"),
    );
    if !now.exists() && older.exists() {
        older
    } else {
        now
    }
}

fn config_of(bytes: Option<&[u8]>, base_url: Option<&str>) -> Value {
    config::read_back(bytes, base_url)
        .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

const CHANGED: &str = "the config file";

const TARGETS: &str = "targets holds the one config file";

fn selection(input: &Value) -> Result<Selection, Error> {
    match input.get("targets") {
        None => {
            let file = default_file()?;
            if let Some(folder) = file.parent() {
                require_folder(folder, "OpenCode's config folder")?;
            }
            Ok(Selection::File(file))
        }
        Some(_) => one_target(input, TARGETS, Selection::from_json),
    }
}

fn cli(os: &str, home: &Path) -> String {
    let name = if os == "windows" {
        "opencode.exe"
    } else {
        "opencode"
    };
    let installed = home.join(".opencode").join("bin").join(name);
    if pluxy_files::executable(&installed) {
        installed.to_string_lossy().into_owned()
    } else {
        "opencode".into()
    }
}

fn app(os: &str, home: &Path, apps: &Path, local: Option<PathBuf>) -> Result<PathBuf, Error> {
    match os {
        "windows" => local
            .filter(|l| l.is_absolute())
            .map(|l| {
                l.join("Programs")
                    .join("ai.opencode.desktop")
                    .join("OpenCode.exe")
            })
            .ok_or_else(|| {
                Error::unavailable("the app gave no local application data folder (LOCALAPPDATA)")
            }),
        "macos" => {
            let bundles = [
                apps.join("OpenCode.app"),
                home.join("Applications").join("OpenCode.app"),
            ];
            Ok(bundles
                .iter()
                .find(|b| b.is_dir())
                .unwrap_or(&bundles[0])
                .clone())
        }
        _ => Ok(desktop_in(Path::new(DESKTOP_DIR))),
    }
}

impl Handler for OpenCode {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &|_, b| config::leaves(b)) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sel = selection(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, bytes) = pinned_read(CHANGED, || {
                    let v = tx.preview(SET, std::slice::from_ref(&sel))?;
                    let (_, bytes) = Target::resolve(&sel)?.read_now()?;
                    Ok((v, bytes))
                })?;
                v["config"] = config_of(bytes.as_deref(), input["base_url"].as_str());
                Ok(v)
            }
            "folders" => {
                let folder = config_folder(&env)?;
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
                let s = Settings::from_input(input, key)?;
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
            "agent-tools-apply" => agent::apply(call, data_dir()?, input, &env),
            "agent-tools-clear" => agent::clear(call, data_dir()?, &env),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => match input["target"].as_str().unwrap_or("cli") {
                "cli" => Ok(json!({
                    "client": "OpenCode",
                    "kind": "terminal",
                    "program": cli(std::env::consts::OS, &home()?),
                    "args": [],
                })),
                "app" => Ok(json!({
                    "client": "OpenCode Desktop",
                    "kind": "direct",
                    "program": app(
                        std::env::consts::OS,
                        &home()?,
                        Path::new("/Applications"),
                        std::env::var_os("LOCALAPPDATA")
                            .filter(|v| !v.is_empty())
                            .map(PathBuf::from),
                    )?,
                    "args": [],
                    "cwd": home()?,
                })),
                t => Err(Error::invalid_request(format!(
                    "target is cli or app, not {t}"
                ))),
            },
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
    if let Err(e) = run(OpenCode) {
        eprintln!("opencode: {e}");
        std::process::exit(1);
    }
}
