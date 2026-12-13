mod hermes;

use hermes::{yaml11_not_text, Settings};
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_setup::yaml::Product;
use pluxy_setup::{
    check_base_url_with, check_key_with, make_folder, pinned_read, require_folder, targets, Base,
};
use pluxy_transactions::{backup_call, data_dir, Pin, Selection, Target, Transactions};
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::PathBuf;

const YAML: Product = Product("Hermes Agent");

const SET: &str = "hermes";
const CONFIG: &str = "config.yaml";

struct Hermes;

type Var<'a> = &'a dyn Fn(&str) -> Option<OsString>;

fn env(name: &str) -> Option<OsString> {
    std::env::var_os(name)
}

fn home_of(var: Var) -> Result<PathBuf, Error> {
    var("HOME")
        .filter(|h| !h.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
}

fn hermes_root(os: &str, var: Var) -> Result<PathBuf, Error> {
    if os != "windows" {
        return Ok(home_of(var)?.join(".hermes"));
    }
    // Stripped of blanks as Hermes strips it.
    let local = var("LOCALAPPDATA")
        .map(|v| match v.to_str() {
            Some(t) => PathBuf::from(t.trim()),
            None => PathBuf::from(v),
        })
        .filter(|p| p.is_absolute());
    let local = match local {
        Some(l) => l,
        None => home_of(var)?.join("AppData").join("Local"),
    };
    Ok(local.join("hermes"))
}

const CHANGED: &str = "the configuration file";

const TARGETS: &str = "targets holds Hermes Agent's config file";

fn profile_id(name: &str) -> bool {
    name.len() <= 64
        && name.starts_with(|c: char| c.is_ascii_lowercase() || c.is_ascii_digit())
        && name
            .chars()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '_' || c == '-')
}

fn default_home(os: &str, var: Var) -> Result<PathBuf, Error> {
    let moved = Base {
        home: var("HOME"),
        folder: var("HERMES_HOME").map(|v| OsString::from(v.to_string_lossy().trim())),
    };
    if let Some(home) = moved.explicit("HERMES_HOME", true)? {
        return Ok(home);
    }
    let root = hermes_root(os, var)?;
    let name = match std::fs::read(root.join("active_profile")) {
        Ok(b) => String::from_utf8_lossy(&b)
            .trim_start_matches('\u{feff}')
            .trim()
            .to_string(),
        Err(_) => return Ok(root),
    };
    if name.is_empty() || name.eq_ignore_ascii_case("default") {
        return Ok(root);
    }
    let id = name.to_lowercase();
    let dir = root.join("profiles").join(&id);
    if profile_id(&id) && dir.is_dir() {
        return Ok(dir);
    }
    Err(Error::invalid_request(format!(
        "Hermes Agent's active profile ({}) is not a folder under {}: select the folder to set up",
        name.chars().take(64).collect::<String>(),
        root.join("profiles").display()
    )))
}

fn selection(input: &Value) -> Result<[Selection; 1], Error> {
    if input.get("targets").is_some() {
        return targets::<_, 1>(input, TARGETS, Selection::from_json);
    }
    if let Some(folder) = input.get("folder") {
        let root = PathBuf::from(folder.as_str().unwrap_or_default());
        if !root.is_absolute() {
            return Err(Error::invalid_request("folder is a full path"));
        }
        return Ok([Selection::Root {
            path: CONFIG.to_string(),
            root,
        }]);
    }
    let home = default_home(std::env::consts::OS, &env)?;
    require_folder(&home, "Hermes Agent's home folder")?;
    Ok([Selection::File(home.join(CONFIG))])
}

fn config_of(bytes: Option<&[u8]>, base_url: Option<&str>) -> Value {
    hermes::read_back(bytes, base_url)
        .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

/// Hermes would expand it (`${`)
fn plain(s: &str) -> bool {
    !yaml11_not_text(s)
        && !s.contains("${")
        && !s.chars().any(|c| c.is_whitespace() || c.is_control())
}

fn settings(input: &Value, key: &str) -> Result<Settings, Error> {
    let base = input["base_url"].as_str().unwrap_or_default();
    check_base_url_with(base, |b| !b.contains("${"))?;
    check_key_with(key, plain)?;
    let model = input["model"].as_str().unwrap_or_default();
    if model.chars().count() > 240 || !plain(model) {
        return Err(Error::invalid_request(
            "model is a model ID of at most 240 characters, without spaces, `${` or a value YAML reads as a number, date or yes/no",
        ));
    }
    Ok(Settings {
        base_url: hermes::base_url_of(base),
        key: Secret::new(key),
        model: model.to_string(),
    })
}

fn recipe(os: &str, var: Var) -> Result<Value, Error> {
    let installed = match os {
        "windows" => hermes_root(os, var)?.join("bin").join("hermes.exe"),
        _ => home_of(var)?.join(".local/bin/hermes"),
    };
    let program = if pluxy_files::executable(&installed) {
        installed.to_string_lossy().into_owned()
    } else {
        "hermes".to_string()
    };
    Ok(json!({"client": "Hermes Agent", "kind": "terminal", "program": program, "args": []}))
}

impl Handler for Hermes {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &|_, b| YAML.leaves(b)) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sel = selection(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, bytes) = pinned_read(CHANGED, || {
                    let v = tx.preview(SET, &sel)?;
                    let (_, b) = Target::resolve(&sel[0])?.read_now()?;
                    Ok((v, b))
                })?;
                v["config"] = config_of(bytes.as_deref(), input["base_url"].as_str());
                Ok(v)
            }
            "folders" => {
                let folder = default_home(std::env::consts::OS, &env)?;
                let created = make_folder(&folder)
                    .map_err(|e| Error::unavailable(format!("{}: {e}", folder.display())))?;
                Ok(json!({"created": created, "folder": folder}))
            }
            "apply" => {
                let pins = targets::<_, 1>(input, TARGETS, Pin::from_json)?;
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
                    &pins,
                    &|_, _, before| hermes::apply(before, &s).map(Some),
                    &YAML.merge(),
                    &mut |_| {},
                )
            }
            "clear" => {
                let pins = targets::<_, 1>(input, TARGETS, Pin::from_json)?;
                if let Ok((_, b)) = Target::place(&pins[0]).and_then(|t| t.read_now()) {
                    hermes::check(&YAML.parse(b.as_deref())?)?;
                }
                Transactions::new(call, data_dir()?).clear(SET, &pins, &YAML.merge(), &mut |_| {})
            }
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &targets::<_, 1>(input, TARGETS, Pin::from_json)?,
                &mut |_| {},
            ),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => recipe(std::env::consts::OS, &env),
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
#[path = "hermes_tests.rs"]
mod hermes_tests;

#[cfg(test)]
#[path = "main_tests.rs"]
mod main_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(Hermes) {
        eprintln!("hermes-setup: {e}");
        std::process::exit(1);
    }
}
