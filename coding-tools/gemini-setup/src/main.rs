mod agent;
mod env;
mod settings;

use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_setup::{
    check_base_url, check_key_with, make_folder, pinned_read, require_folder, targets, Base,
};
use pluxy_transactions::{
    backup_call, data_dir, sha256_of, Merge, Pin, Selection, Target, Transactions,
};
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::PathBuf;

const SET: &str = "gemini";
const ENV: usize = 0;
const FILES: [&str; 2] = [".env", "settings.json"];
const CHANGED: &str = "a configuration file";
const TARGETS: &str = "targets holds the .env file and settings.json";
const MODEL_MAX: usize = 240;
const HELPERS_MAX: usize = 64;

struct Gemini;

type Var<'a> = &'a dyn Fn(&str) -> Option<OsString>;

fn env(name: &str) -> Option<OsString> {
    std::env::var_os(name)
}

fn gemini_folder(var: Var) -> Result<PathBuf, Error> {
    let base = Base {
        home: var("HOME"),
        folder: var("GEMINI_CLI_HOME"),
    };
    let root = match base.explicit("GEMINI_CLI_HOME", false)? {
        Some(root) => root,
        None => base.home()?,
    };
    Ok(root.join(".gemini"))
}

fn selections(input: &Value) -> Result<[Selection; 2], Error> {
    if input.get("targets").is_some() {
        return targets::<_, 2>(input, TARGETS, Selection::from_json);
    }
    let folder = gemini_folder(&env)?;
    require_folder(&folder, "Gemini CLI's folder")?;
    Ok(FILES.map(|name| Selection::File(folder.join(name))))
}

struct Checked;

impl Merge for Checked {
    fn leaves(&self, target: usize, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
        leaves(target, bytes)
    }

    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        if target == ENV {
            env::Checked.merge(target, original, applied, current)
        } else {
            settings::Checked.merge(target, original, applied, current)
        }
    }
}

fn settings_of(
    env_file: Option<&[u8]>,
    settings_file: Option<&[u8]>,
    base_url: Option<&str>,
) -> Value {
    let read = || -> Result<Value, Error> {
        env::check(env_file)?;
        let url = env::get(env_file, env::BASE_URL)?;
        let key = env::get(env_file, env::API_KEY)?.filter(|k| !k.is_empty());
        let model = env::get(env_file, env::MODEL)?.filter(|m| !m.is_empty());
        let auth = settings::auth_type(settings_file)?;
        let url_ok = match (url.as_deref(), base_url) {
            (Some(u), Some(want)) => u == want.trim_end_matches('/'),
            (Some(u), None) => !u.is_empty(),
            _ => false,
        };
        let state = if url.is_none() {
            "not-configured"
        } else if url_ok
            && key.is_some()
            && model.is_some()
            && auth.as_deref() == Some(settings::AUTH_TYPE)
        {
            "configured"
        } else {
            "needs-update"
        };
        Ok(json!({
            "state": state,
            "base_url": url,
            "key_set": key.is_some(),
            "key_sha256": sha256_of(key.as_deref().map(str::as_bytes)),
            "model": model,
            "auth_type": auth,
        }))
    };
    read().unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

fn leaves(target: usize, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
    if target == ENV {
        let text = std::str::from_utf8(bytes).ok()?;
        env::check(Some(bytes)).ok()?;
        Some(
            env::names(text)
                .into_iter()
                .map(|(k, v)| (vec![k], Value::String(v)))
                .collect(),
        )
    } else {
        settings::leaves(bytes)
    }
}

struct Connection {
    base_url: String,
    key: Secret,
    model: String,
    helpers: Option<settings::Helpers>,
}

fn plain_model(v: &Value, what: &str) -> Result<String, Error> {
    let m = v.as_str().unwrap_or_default();
    if m.is_empty() || m.chars().count() > MODEL_MAX || !env::plain(m) {
        return Err(Error::invalid_request(format!(
            "{what} is a model ID of 1 to {MODEL_MAX} characters, without spaces, quotes, # or $"
        )));
    }
    Ok(m.to_string())
}

fn helpers(input: &Value) -> Result<Option<settings::Helpers>, Error> {
    let (Some(bases), Some(rows)) = (input.get("helper_bases"), input.get("helpers")) else {
        return Ok(None);
    };
    let list = |v: &Value, what: &str| -> Result<Vec<Value>, Error> {
        v.as_array()
            .filter(|a| a.len() <= HELPERS_MAX)
            .cloned()
            .ok_or_else(|| {
                Error::invalid_request(format!("{what} is a list of at most {HELPERS_MAX}"))
            })
    };
    let bases = list(bases, "helper_bases")?
        .iter()
        .map(|b| plain_model(b, "a helper base"))
        .collect::<Result<Vec<_>, _>>()?;
    let rows = list(rows, "helpers")?
        .iter()
        .map(|r| {
            let base = plain_model(&r["model"], "a helper's model")?;
            if !bases.contains(&base) {
                return Err(Error::invalid_request(
                    "a helper's model is one of helper_bases",
                ));
            }
            Ok((base, plain_model(&r["use"], "a helper's use")?))
        })
        .collect::<Result<Vec<_>, _>>()?;
    Ok(Some(settings::Helpers { bases, rows }))
}

fn connection(input: &Value, key: &str) -> Result<Connection, Error> {
    let base = input["base_url"].as_str().unwrap_or_default();
    check_base_url(base)?;
    check_key_with(key, env::plain)?;
    let model = input["model"].as_str().unwrap_or_default();
    if model.chars().count() > MODEL_MAX || !env::plain(model) {
        return Err(Error::invalid_request(format!(
            "model is a model ID of 1 to {MODEL_MAX} characters, without spaces, quotes, # or $"
        )));
    }
    Ok(Connection {
        base_url: base.trim_end_matches('/').to_string(),
        key: Secret::new(key),
        model: model.to_string(),
        helpers: helpers(input)?,
    })
}

fn recipe() -> Value {
    json!({"client": "Gemini CLI", "kind": "terminal", "program": "gemini", "args": []})
}

impl Handler for Gemini {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &Checked) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sels = selections(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, [env_file, settings_file]) = pinned_read(CHANGED, || {
                    let v = tx.preview(SET, &sels, &Checked)?;
                    let mut images = [None, None];
                    for (image, sel) in images.iter_mut().zip(&sels) {
                        *image = Target::resolve(sel)?.read_now()?.1;
                    }
                    Ok((v, images))
                })?;
                v["settings"] = settings_of(
                    env_file.as_deref(),
                    settings_file.as_deref(),
                    input["base_url"].as_str(),
                );
                Ok(v)
            }
            "folders" => {
                let folder = gemini_folder(&env)?;
                let created = make_folder(&folder)
                    .map_err(|e| Error::unavailable(format!("{}: {e}", folder.display())))?;
                Ok(json!({"created": created, "folder": folder}))
            }
            "apply" => {
                let pins = targets::<_, 2>(input, TARGETS, Pin::from_json)?;
                let key = input["key"]
                    .as_str()
                    .and_then(|r| call.secrets.get(r))
                    .and_then(Value::as_str)
                    .ok_or_else(|| {
                        Error::invalid_request("key names no secret the app delivered")
                    })?;
                let c = connection(input, key)?;
                Transactions::new(call, data_dir()?).apply(
                    SET,
                    &pins,
                    &|i, _, before| match i {
                        ENV => env::apply(
                            before,
                            &[
                                (env::API_KEY, c.key.expose()),
                                (env::BASE_URL, &c.base_url),
                                (env::MODEL, &c.model),
                            ],
                        )
                        .map(Some),
                        _ => settings::apply(before, c.helpers.as_ref()).map(Some),
                    },
                    &Checked,
                    &mut |_| {},
                )
            }
            "clear" => Transactions::new(call, data_dir()?).clear(
                SET,
                &targets::<_, 2>(input, TARGETS, Pin::from_json)?,
                &Checked,
                &mut |_| {},
            ),
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &targets::<_, 2>(input, TARGETS, Pin::from_json)?,
                &mut |_| {},
            ),
            "agent-tools-apply" => agent::apply(call, data_dir()?, input, &env),
            "agent-tools-clear" => agent::clear(call, data_dir()?, &env),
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
#[path = "env_tests.rs"]
mod env_tests;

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
    if let Err(e) = run(Gemini) {
        eprintln!("gemini-setup: {e}");
        std::process::exit(1);
    }
}
