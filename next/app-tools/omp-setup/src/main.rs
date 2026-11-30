mod omp;
mod yaml;

use omp::Settings;
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_transactions::{backup_call, data_dir, sha256_of, Pin, Selection, Target, Transactions};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use yaml::Yamls;

const SET: &str = "omp";

const MODELS: [&str; 2] = ["models.yml", "models.yaml"];
const CONFIG: [&str; 2] = ["config.yml", "config.yaml"];

struct Omp;

fn home() -> Result<PathBuf, Error> {
    std::env::var_os("HOME")
        .filter(|h| !h.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
}

fn pick(dir: &Path, names: [&str; 2]) -> String {
    names
        .iter()
        .find(|n| dir.join(n).exists())
        .unwrap_or(&names[0])
        .to_string()
}

fn two<T>(input: &Value, f: fn(&Value) -> Result<T, Error>) -> Result<[T; 2], Error> {
    match input["targets"].as_array().map(Vec::as_slice) {
        Some([m, c]) => Ok([f(m)?, f(c)?]),
        _ => Err(Error::invalid_request(
            "targets holds the models file and the settings file",
        )),
    }
}

fn selections(input: &Value) -> Result<[Selection; 2], Error> {
    if input.get("targets").is_some() {
        return two(input, Selection::from_json);
    }
    if let Some(folder) = input.get("folder") {
        let root = PathBuf::from(folder.as_str().unwrap_or_default());
        if !root.is_absolute() {
            return Err(Error::invalid_request("folder is a full path"));
        }
        return Ok([
            Selection::Root {
                path: pick(&root, MODELS),
                root: root.clone(),
            },
            Selection::Root {
                path: pick(&root, CONFIG),
                root,
            },
        ]);
    }
    let agent = home()?.join(".omp").join("agent");
    Ok([
        Selection::File(agent.join(pick(&agent, MODELS))),
        Selection::File(agent.join(pick(&agent, CONFIG))),
    ])
}

fn selected(s: &Selection) -> PathBuf {
    match s {
        Selection::File(f) => f.clone(),
        Selection::Root { root, path } => root.join(path),
    }
}

/// with neither YAML name in the folder, Oh My Pi moves a legacy `models.json` (or
/// `settings.json`) into a new YAML file when it next starts, which a file made here would stop.
fn unmigrated(sels: &[Selection; 2]) -> Result<(), Error> {
    for (s, names, legacy) in [
        (&sels[0], MODELS, "models.json"),
        (&sels[1], CONFIG, "settings.json"),
    ] {
        let Some(dir) = selected(s).parent().map(Path::to_path_buf) else {
            continue;
        };
        if names.iter().all(|n| !dir.join(n).exists()) && dir.join(legacy).exists() {
            return Err(Error::invalid_request(format!(
                "Oh My Pi has not moved {} to YAML yet: start omp once, then try again",
                dir.join(legacy).display()
            )));
        }
    }
    Ok(())
}

type Read = (Value, [Option<Vec<u8>>; 2]);

fn pinned_read(mut read: impl FnMut() -> Result<Read, Error>) -> Result<Read, Error> {
    for _ in 0..2 {
        let (v, bytes) = read()?;
        let same =
            (0..2).all(|i| v["targets"][i]["sha256"] == json!(sha256_of(bytes[i].as_deref())));
        if same {
            return Ok((v, bytes));
        }
    }
    Err(Error::unavailable(
        "a configuration file changed while it was read: read it again",
    ))
}

fn config_of(
    sels: &[Selection; 2],
    models: Option<&[u8]>,
    config: Option<&[u8]>,
    base_url: Option<&str>,
) -> Value {
    unmigrated(sels)
        .and_then(|_| omp::read_back(models, config, base_url))
        .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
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
    // Oh My Pi runs a key starting with `!` as a command.
    if key.is_empty()
        || key.len() > 4096
        || key.starts_with('!')
        || key.chars().any(|c| c.is_whitespace() || c.is_control())
    {
        return Err(Error::invalid_request(
            "the key is empty or not a usable key",
        ));
    }
    // A role's value is a selector: `,` separates fallbacks, `@` names a role, `*` the default.
    let model = input["model"].as_str().unwrap_or_default();
    if model.is_empty()
        || model.chars().count() > 240
        || model.starts_with(['@', '*'])
        || model
            .chars()
            .any(|c| c == ',' || c.is_whitespace() || c.is_control())
    {
        return Err(Error::invalid_request(
            "model is a model ID of at most 240 characters, without spaces or commas",
        ));
    }
    Ok(Settings {
        base_url: omp::base_url_of(base),
        key: Secret::new(key),
        model: model.to_string(),
    })
}

fn installed(os: &str, home: &Path, local: Option<&Path>) -> Vec<PathBuf> {
    if os != "windows" {
        return vec![home.join(".bun/bin/omp"), home.join(".local/bin/omp")];
    }
    let mut found = vec![home.join(".bun").join("bin").join("omp.exe")];
    found.extend(
        local
            .filter(|l| l.is_absolute())
            .map(|l| l.join("omp").join("omp.exe")),
    );
    found
}

fn recipe(os: &str, home: &Path, local: Option<&Path>) -> Value {
    let program = installed(os, home, local)
        .into_iter()
        .find(|p| pluxy_files::executable(p))
        .map(|p| p.to_string_lossy().into_owned())
        .unwrap_or_else(|| "omp".to_string());
    json!({"client": "Oh My Pi", "kind": "terminal", "program": program, "args": []})
}

impl Handler for Omp {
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
                let sels = selections(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, [models, config]) = pinned_read(|| {
                    let v = tx.preview(SET, &sels)?;
                    let (_, a) = Target::resolve(&sels[0])?.read_now()?;
                    let (_, b) = Target::resolve(&sels[1])?.read_now()?;
                    Ok((v, [a, b]))
                })?;
                v["config"] = config_of(
                    &sels,
                    models.as_deref(),
                    config.as_deref(),
                    input["base_url"].as_str(),
                );
                Ok(v)
            }
            "apply" => {
                let pins = two(input, Pin::from_json)?;
                unmigrated(&[pins[0].selection.clone(), pins[1].selection.clone()])?;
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
                    &|i, _, before| {
                        if i == 0 {
                            omp::apply_models(before, &s).map(Some)
                        } else {
                            omp::apply_config(before, &s).map(Some)
                        }
                    },
                    &Yamls,
                    &mut |_| {},
                )
            }
            "clear" => {
                let pins = two(input, Pin::from_json)?;
                let now = |p: &Pin| Target::place(p).and_then(|t| t.read_now()).ok();
                if let (Some((_, m)), Some((_, c))) = (now(&pins[0]), now(&pins[1])) {
                    omp::check(m.as_deref(), c.as_deref())?;
                }
                Transactions::new(call, data_dir()?).clear(SET, &pins, &Yamls, &mut |_| {})
            }
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &two(input, Pin::from_json)?,
                &mut |_| {},
            ),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => Ok(recipe(
                std::env::consts::OS,
                &home()?,
                std::env::var_os("LOCALAPPDATA")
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
#[path = "omp_tests.rs"]
mod omp_tests;

#[cfg(test)]
#[path = "main_tests.rs"]
mod main_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(Omp) {
        eprintln!("omp-setup: {e}");
        std::process::exit(1);
    }
}
