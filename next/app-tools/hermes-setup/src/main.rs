mod hermes;
mod yaml;

use hermes::{yaml11_not_text, Settings};
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_transactions::{backup_call, data_dir, sha256_of, Pin, Selection, Target, Transactions};
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::PathBuf;
use yaml::Yamls;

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

fn one<T>(input: &Value, f: fn(&Value) -> Result<T, Error>) -> Result<[T; 1], Error> {
    match input["targets"].as_array().map(Vec::as_slice) {
        Some([t]) => Ok([f(t)?]),
        _ => Err(Error::invalid_request(
            "targets holds Hermes Agent's config file",
        )),
    }
}

fn profile_id(name: &str) -> bool {
    name.len() <= 64
        && name.starts_with(|c: char| c.is_ascii_lowercase() || c.is_ascii_digit())
        && name
            .chars()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '_' || c == '-')
}

fn default_home(os: &str, var: Var) -> Result<PathBuf, Error> {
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
        return one(input, Selection::from_json);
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
    Ok([Selection::File(
        default_home(std::env::consts::OS, &env)?.join(CONFIG),
    )])
}

type Read = (Value, Option<Vec<u8>>);

fn pinned_read(mut read: impl FnMut() -> Result<Read, Error>) -> Result<Read, Error> {
    for _ in 0..2 {
        let (v, bytes) = read()?;
        if v["targets"][0]["sha256"] == json!(sha256_of(bytes.as_deref())) {
            return Ok((v, bytes));
        }
    }
    Err(Error::unavailable(
        "the configuration file changed while it was read: read it again",
    ))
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
    let url_ok = (base.starts_with("http://") || base.starts_with("https://"))
        && base.len() <= 2048
        && !base.contains("${")
        && !base.chars().any(|c| c.is_whitespace() || c.is_control());
    if !url_ok {
        return Err(Error::invalid_request(
            "base_url is the core's http:// or https:// address",
        ));
    }
    if key.len() > 4096 || !plain(key) {
        return Err(Error::invalid_request(
            "the key is empty or not a usable key",
        ));
    }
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
            if let Some(r) = backup_call(call, &tx, SET, &|_, b| yaml::leaves(b)) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sel = selection(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, bytes) = pinned_read(|| {
                    let v = tx.preview(SET, &sel)?;
                    let (_, b) = Target::resolve(&sel[0])?.read_now()?;
                    Ok((v, b))
                })?;
                v["config"] = config_of(bytes.as_deref(), input["base_url"].as_str());
                Ok(v)
            }
            "apply" => {
                let pins = one(input, Pin::from_json)?;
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
                    &Yamls,
                    &mut |_| {},
                )
            }
            "clear" => {
                let pins = one(input, Pin::from_json)?;
                if let Ok((_, b)) = Target::place(&pins[0]).and_then(|t| t.read_now()) {
                    hermes::check(&yaml::parse(b.as_deref())?)?;
                }
                Transactions::new(call, data_dir()?).clear(SET, &pins, &Yamls, &mut |_| {})
            }
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &one(input, Pin::from_json)?,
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
