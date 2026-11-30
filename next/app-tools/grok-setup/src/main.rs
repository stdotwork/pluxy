mod config;

use config::{Checked, Model, Settings};
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_transactions::{backup_call, data_dir, sha256_of, Pin, Selection, Target, Transactions};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};

const SET: &str = "grok";
pub const MODELS_MAX: usize = 256;
const TEXT_MAX: usize = 240;

struct Grok;

fn default_file() -> Result<PathBuf, Error> {
    std::env::var_os("HOME")
        .filter(|h| !h.is_empty())
        .map(|h| PathBuf::from(h).join(".grok").join("config.toml"))
        .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
}

fn one<T>(input: &Value, f: fn(&Value) -> Result<T, Error>) -> Result<T, Error> {
    match input["targets"].as_array().map(Vec::as_slice) {
        Some([t]) => f(t),
        _ => Err(Error::invalid_request("targets holds the one config file")),
    }
}

fn selection(input: &Value) -> Result<Selection, Error> {
    match input.get("targets") {
        None => Ok(Selection::File(default_file()?)),
        Some(_) => one(input, Selection::from_json),
    }
}

fn settings_of(bytes: Option<&[u8]>, base_url: Option<&str>) -> Value {
    config::read_back(bytes, base_url)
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
        "the config changed while it was read: read it again",
    ))
}

fn text(v: &Value, field: &str, may_be_empty: bool, bare: bool) -> Result<String, Error> {
    let s = v[field].as_str().unwrap_or_default().trim().to_string();
    let bad = (s.is_empty() && !may_be_empty)
        || s.chars().count() > TEXT_MAX
        || s.chars().any(char::is_control)
        || (bare && s.chars().any(char::is_whitespace));
    if bad {
        return Err(Error::invalid_request(format!(
            "{field} is at most {TEXT_MAX} characters, with no control characters{}",
            if bare { " or spaces" } else { "" }
        )));
    }
    Ok(s)
}

fn settings(input: &Value, key: &str) -> Result<Settings, Error> {
    let base = input["base_url"].as_str().unwrap_or_default();
    let url_ok = (base.starts_with("http://") || base.starts_with("https://"))
        && base.len() <= 2048
        && !base.chars().any(|c| c.is_whitespace() || c.is_control());
    if !url_ok {
        return Err(Error::invalid_request(
            "base_url is the core's http:// or https:// address",
        ));
    }
    if key.is_empty()
        || key.len() > 4096
        || key.chars().any(|c| c.is_whitespace() || c.is_control())
    {
        return Err(Error::invalid_request(
            "the key is empty or not a usable key",
        ));
    }
    if key.contains('$') {
        return Err(Error::invalid_request(
            "the key holds a $, which Grok Build would read as a variable: use a key without one",
        ));
    }
    let list = input["models"]
        .as_array()
        .filter(|l| (1..=MODELS_MAX).contains(&l.len()))
        .ok_or_else(|| {
            Error::invalid_request(format!(
                "models lists 1 to {MODELS_MAX} of the core's models"
            ))
        })?;
    let mut models: Vec<Model> = Vec::with_capacity(list.len());
    for m in list {
        let model = text(m, "model", false, true)?;
        let name = text(m, "name", true, false)?;
        let context_window = m["context_window"]
            .as_u64()
            .filter(|n| (1..=100_000_000).contains(n))
            .ok_or_else(|| {
                Error::invalid_request("context_window is a whole number from 1 to 100000000")
            })?;
        if models.iter().any(|x| x.model == model) {
            return Err(Error::invalid_request(format!("{model} is listed twice")));
        }
        models.push(Model {
            name: if name.is_empty() { model.clone() } else { name },
            model,
            context_window,
        });
    }
    let default = text(input, "model", false, true)?;
    if !models.iter().any(|m| m.model == default) {
        return Err(Error::invalid_request(format!(
            "the model {default} is not among the listed models"
        )));
    }
    Ok(Settings {
        base_url: config::base_url_of(base),
        key: Secret::new(key),
        default,
        models,
    })
}

fn recipe(os: &str, home: Option<&Path>) -> Value {
    let name = if os == "windows" { "grok.exe" } else { "grok" };
    let installed = home.map(|h| h.join(".grok").join("bin").join(name));
    let program = match installed {
        Some(p) if pluxy_files::executable(&p) => p.to_string_lossy().into_owned(),
        _ => "grok".to_string(),
    };
    json!({"client": "Grok Build", "kind": "terminal", "program": program, "args": []})
}

impl Handler for Grok {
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
                let (mut v, bytes) = pinned_read(|| {
                    let v = tx.preview(SET, std::slice::from_ref(&sel))?;
                    let (_, bytes) = Target::resolve(&sel)?.read_now()?;
                    Ok((v, bytes))
                })?;
                v["settings"] = settings_of(bytes.as_deref(), input["base_url"].as_str());
                Ok(v)
            }
            "apply" => {
                let pin = one(input, Pin::from_json)?;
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
            "recipe" => Ok(recipe(
                std::env::consts::OS,
                std::env::var_os("HOME")
                    .filter(|h| !h.is_empty())
                    .map(PathBuf::from)
                    .as_deref(),
            )),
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
    if let Err(e) = run(Grok) {
        eprintln!("grok-setup: {e}");
        std::process::exit(1);
    }
}
