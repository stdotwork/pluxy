mod agent;
mod auth;
mod catalog;
mod config;

use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_setup::{check_base_url, check_key, pinned_read, targets, Base};
use pluxy_transactions::{
    backup_call, data_dir, json_leaves, Json, Merge, Pin, Selection, Target, Transactions, Vault,
};
use serde_json::{json, Map, Value};
use std::io::ErrorKind;
use std::path::{Path, PathBuf};

const SET: &str = "codex";
const AUTH_SET: &str = "codex-auth";

const CATALOG: usize = 1;
const AUTH: usize = 2;

const FILES: [&str; 3] = ["config.toml", catalog::FILE, auth::FILE];

struct Codex;

const FOLDER_VAR: &str = "CODEX_HOME";

fn default_files(base: &Base) -> Result<(PathBuf, [PathBuf; 3]), Error> {
    let folder = base.folder(FOLDER_VAR, ".codex")?;
    let files = FILES.map(|name| folder.join(name));
    Ok((folder, files))
}

fn absent(path: &Path) -> bool {
    std::fs::symlink_metadata(path).is_err_and(|e| e.kind() == ErrorKind::NotFound)
}

fn unmade(folder: &Path, files: &[PathBuf; 3]) -> Result<Value, Error> {
    let parent = folder.parent().unwrap_or(folder);
    let real = std::fs::canonicalize(parent)
        .map_err(|e| Error::unavailable(format!("{}: {e}", parent.display())))?;
    let dir = real.join(folder.file_name().unwrap_or_default());
    Ok(Value::Array(
        FILES
            .iter()
            .zip(files)
            .map(|(name, file)| {
                json!({
                    "selected": file,
                    "link": null,
                    "target": dir.join(name),
                    "identity": {"link": null, "parent": null, "file": null},
                    "sha256": null,
                })
            })
            .collect(),
    ))
}

enum Default {
    Files([Selection; 3]),
    Unmade { folder: PathBuf, targets: Value },
}

fn default_selections(base: &Base) -> Result<Default, Error> {
    let (folder, files) = default_files(base)?;
    if absent(&folder) {
        let targets = unmade(&folder, &files)?;
        return Ok(Default::Unmade { folder, targets });
    }
    Ok(Default::Files(files.map(Selection::File)))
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
            "{SET} is not applied to these targets: Codex's folder does not exist yet"
        )),
        _ => Error::invalid_request(
            "Codex's folder does not exist yet, so there are no configuration files to back up or restore; Connect makes it",
        ),
    }
}

fn is_unmade(input: &Value) -> bool {
    input["targets"].as_array().is_some_and(|ts| {
        ts.iter()
            .any(|t| t["identity"].get("parent").is_some_and(Value::is_null))
    })
}

const CHANGED: &str = "a configuration file";

const TARGETS: &str = "targets holds config.toml, the model catalog and auth.json";

fn selections(input: &Value, base: &Base) -> Result<Default, Error> {
    match input.get("targets") {
        None => default_selections(base),
        Some(_) => targets::<_, 3>(input, TARGETS, Selection::from_json).map(Default::Files),
    }
}

fn selected(s: &Selection) -> PathBuf {
    match s {
        Selection::File(f) => f.clone(),
        Selection::Root { root, path } => root.join(path),
    }
}

/// `model_catalog_json`: the catalog's file name when it is in config.toml's folder (Codex reads
/// it from there), else its full path.
fn catalog_setting(config: &Selection, catalog: &Selection) -> String {
    let (c, m) = (selected(config), selected(catalog));
    if c.parent() == m.parent() {
        if let Some(name) = m.file_name() {
            return name.to_string_lossy().into_owned();
        }
    }
    m.to_string_lossy().into_owned()
}

fn present(image: Option<&[u8]>) -> Option<&[u8]> {
    image.filter(|b| !b.iter().all(u8::is_ascii_whitespace))
}

pub(crate) struct Checked;

impl Merge for Checked {
    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let catalog = target == CATALOG;
        let (original, current) = (present(original), present(current));
        let Some(cur) = current else {
            return Ok(None);
        };
        if catalog {
            catalog::parse(current)?;
            Json.merge(target, original, applied, current)
        } else {
            config::merge(original, applied, cur)
        }
    }
}

fn settings_of(
    config: Option<&[u8]>,
    catalog: Option<&[u8]>,
    auth: Option<&[u8]>,
    base_url: Option<&str>,
) -> Value {
    let read = || -> Result<Value, Error> {
        let sign = auth::read(auth)?;
        let mut read = config::read_back(config, &sign, base_url)?;
        let cat = catalog::read_back(catalog)?;
        read["models"] = cat["models"].clone();
        read["approval_model"] = cat["approval_model"].clone();
        Ok(read)
    };
    read().unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

fn leaves(target: usize, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
    if target == CATALOG || target == AUTH {
        json_leaves(bytes)
    } else {
        config::leaves(bytes)
    }
}

fn listed_models(input: &Value) -> Result<Vec<catalog::Model>, Error> {
    let list = input["models"]
        .as_array()
        .filter(|l| l.len() <= catalog::MODELS_MAX)
        .ok_or_else(|| {
            Error::invalid_request(format!(
                "models lists at most {} catalog models",
                catalog::MODELS_MAX
            ))
        })?;
    let models = list
        .iter()
        .map(catalog::Model::from_input)
        .collect::<Result<Vec<_>, _>>()?;
    for (i, m) in models.iter().enumerate() {
        if models[..i].iter().any(|x| x.slug == m.slug) {
            return Err(Error::invalid_request(format!(
                "{} is listed twice",
                m.slug
            )));
        }
    }
    Ok(models)
}

struct Connection {
    settings: config::Settings,
    key: Secret,
    models: Vec<catalog::Model>,
    approval: String,
}

fn settings(input: &Value, key: &str, sels: &[Selection; 3]) -> Result<Connection, Error> {
    let base = input["base_url"].as_str().unwrap_or_default();
    check_base_url(base)?;
    check_key(key)?;
    let short = |field: &str, may_be_empty: bool| -> Result<String, Error> {
        let s = input[field].as_str().unwrap_or_default().trim().to_string();
        if (s.is_empty() && !may_be_empty)
            || s.chars().count() > 240
            || s.chars().any(char::is_control)
        {
            return Err(Error::invalid_request(format!(
                "{field} is a model name of at most 240 characters"
            )));
        }
        Ok(s)
    };
    let model = short("model", false)?;
    let approval = short("approval_model", true)?;
    let models = listed_models(input)?;
    let a = &input["agents"];
    let agents = config::Agents {
        enabled: a["enabled"].as_bool().unwrap_or(true),
        max_threads: match &a["max_threads"] {
            Value::Null => None,
            n => Some(
                n.as_u64()
                    .filter(|n| (1..=1024).contains(n))
                    .ok_or_else(|| {
                        Error::invalid_request("max_threads is a whole number from 1 to 1024")
                    })?,
            ),
        },
        model: {
            let s = a["model"].as_str().unwrap_or_default().trim().to_string();
            if s.chars().count() > 240 || s.chars().any(char::is_control) {
                return Err(Error::invalid_request(
                    "the subagent model is at most 240 characters",
                ));
            }
            s
        },
        effort: {
            let s = a["effort"].as_str().unwrap_or_default().to_string();
            let ok = [
                "", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra",
            ];
            if !ok.contains(&s.as_str()) {
                return Err(Error::invalid_request(format!("no reasoning effort {s:?}")));
            }
            s
        },
        interrupt: a["interrupt"].as_bool().unwrap_or(true),
    };
    Ok(Connection {
        settings: config::Settings {
            base_url: config::base_url_of(base),
            model,
            catalog: (!models.is_empty()).then(|| catalog_setting(&sels[0], &sels[1])),
            agents,
        },
        key: Secret::new(key),
        models,
        approval,
    })
}

fn applied_in(tx: &Transactions, set: &str, pins: &[Pin]) -> Result<bool, Error> {
    let sels: Vec<Selection> = pins.iter().map(|p| p.selection.clone()).collect();
    Ok(tx.preview(set, &sels)?["applied"].as_bool() == Some(true))
}

fn joined(first: Value, second: Value, field: &str) -> Value {
    let mut all = first[field].as_array().cloned().unwrap_or_default();
    all.extend(second[field].as_array().cloned().unwrap_or_default());
    Value::Array(all)
}

fn preview_sets(tx: &Transactions, sels: &[Selection; 3]) -> Result<Value, Error> {
    let mut v = tx.preview(SET, &sels[..AUTH])?;
    let auth = tx.preview(AUTH_SET, &sels[AUTH..])?;
    v["targets"] = joined(v.clone(), auth.clone(), "targets");
    v["edited"] = joined(v.clone(), auth, "edited");
    Ok(v)
}

fn preview(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    base: impl Into<Base>,
) -> Result<Value, Error> {
    let base_url = input["base_url"].as_str();
    let sels = match selections(input, &base.into())? {
        Default::Files(sels) => sels,
        Default::Unmade { folder, targets } => {
            return Ok(json!({
                "set": SET,
                "targets": targets,
                "applied": false,
                "edited": [false, false, false],
                "settings": settings_of(None, None, None, base_url),
                "create_folder": folder,
            }))
        }
    };
    let tx = Transactions::new(vault, data);
    let (mut v, [config, catalog, auth]) = pinned_read(CHANGED, || {
        let v = preview_sets(&tx, &sels)?;
        let mut images = [None, None, None];
        for (image, sel) in images.iter_mut().zip(&sels) {
            *image = Target::resolve(sel)?.read_now()?.1;
        }
        Ok((v, images))
    })?;
    v["settings"] = settings_of(
        config.as_deref(),
        catalog.as_deref(),
        auth.as_deref(),
        base_url,
    );
    Ok(v)
}

fn apply(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    secrets: &Map<String, Value>,
    base: impl Into<Base>,
) -> Result<Value, Error> {
    let key = input["key"]
        .as_str()
        .and_then(|r| secrets.get(r))
        .and_then(Value::as_str)
        .ok_or_else(|| Error::invalid_request("key names no secret the app delivered"))?;
    let Some(asked) = input.get("create_folder") else {
        let pins = targets::<_, 3>(input, TARGETS, Pin::from_json)?;
        let sels = [
            pins[0].selection.clone(),
            pins[1].selection.clone(),
            pins[2].selection.clone(),
        ];
        let c = settings(input, key, &sels)?;
        return write(vault, data, &pins, &c);
    };
    let (folder, files) = default_files(&base.into())?;
    let sels = files.clone().map(Selection::File);
    let c = settings(input, key, &sels)?;
    let expected = unmade(&folder, &files)?;
    if *asked != json!(folder) || input["targets"] != expected {
        return Err(Error::invalid_request(
            "create_folder is Codex's folder in the home folder, and targets the preview's targets in it",
        ));
    }
    let made = make_folder(&folder)?;
    let r = (|| {
        let mut pins = Vec::with_capacity(3);
        for (i, sel) in sels.iter().enumerate() {
            let p = Target::resolve(sel)?.pin;
            if json!(p.target) != expected[i]["target"] || p.link.is_some() || p.sha256.is_some() {
                return Err(Error::invalid_request(format!(
                    "{} changed since it was read: read the settings again",
                    folder.display()
                )));
            }
            pins.push(p);
        }
        let pins: [Pin; 3] = pins.try_into().expect("three files");
        write(vault, data, &pins, &c)
    })();
    if r.is_err() && made {
        let _ = std::fs::remove_dir(&folder);
    }
    r
}

fn write(
    vault: &dyn Vault,
    data: PathBuf,
    pins: &[Pin; 3],
    c: &Connection,
) -> Result<Value, Error> {
    let tx = Transactions::new(vault, data);
    let files = tx.apply(
        SET,
        &pins[..AUTH],
        &|i, _, before| match i {
            0 => config::apply(before, &c.settings).map(Some),
            _ if c.models.is_empty() => Ok(before.map(<[u8]>::to_vec)),
            _ => catalog::apply(before, &c.models, &c.approval).map(Some),
        },
        &Checked,
        &mut |_| {},
    )?;
    let sign = tx.apply(
        AUTH_SET,
        &pins[AUTH..],
        &|_, _, before| auth::apply(before, &c.key).map(Some),
        &auth::Checked,
        &mut |_| {},
    )?;
    Ok(json!({
        "outcome": if files["outcome"] == "applied" || sign["outcome"] == "applied" {
            "applied"
        } else {
            "unchanged"
        },
        "changed": joined(files, sign, "changed"),
    }))
}

fn undo(
    tx: &Transactions,
    pins: &[Pin; 3],
    check_sign: impl Fn(&Pin) -> Result<(), Error>,
    run: impl Fn(&str, &[Pin], &dyn Merge) -> Result<Value, Error>,
) -> Result<Value, Error> {
    let sign = applied_in(tx, AUTH_SET, &pins[AUTH..])?;
    let files = applied_in(tx, SET, &pins[..AUTH])?;
    if sign {
        check_sign(&pins[AUTH])?;
    }
    let first = if files || !sign {
        Some(run(SET, &pins[..AUTH], &Checked)?)
    } else {
        None
    };
    let mut out = json!({"changed": []});
    if sign {
        out = run(AUTH_SET, &pins[AUTH..], &auth::Checked)?;
    }
    if let Some(r) = first {
        out["changed"] = joined(out.clone(), r.clone(), "changed");
        out["outcome"] = r["outcome"].clone();
    }
    Ok(out)
}

fn sign_in_readable(pin: &Pin) -> Result<(), Error> {
    let (_, now) = Target::pinned(pin)?.read_now()?;
    auth::parse(now.as_deref()).map(|_| ())
}

fn adopt(tx: &Transactions, input: &Value) -> Result<Value, Error> {
    targets::<_, 3>(input, TARGETS, Pin::from_json)?;
    let first = |key: &str| {
        input[key]
            .as_array()
            .map(|all| Value::from(all.iter().take(AUTH).cloned().collect::<Vec<_>>()))
            .unwrap_or(Value::Null)
    };
    tx.adopt(
        SET,
        &json!({"targets": first("targets"), "carried": first("carried")}),
    )
}

fn clear(tx: &Transactions, pins: &[Pin; 3]) -> Result<Value, Error> {
    undo(tx, pins, sign_in_readable, |set, pins, merge| {
        tx.clear(set, pins, merge, &mut |_| {})
    })
}

fn restore(tx: &Transactions, pins: &[Pin; 3]) -> Result<Value, Error> {
    undo(
        tx,
        pins,
        |_| Ok(()),
        |set, pins, _| tx.restore(set, pins, &mut |_| {}),
    )
}

fn recipe(target: &str, program: Option<&str>) -> Result<Value, Error> {
    let home = Base::from_env(FOLDER_VAR).home()?;
    let home = home.as_path();
    match target {
        "cli" => Ok(json!({"client": "Codex", "kind": "terminal", "program": "codex", "args": []})),
        "app" => match program.filter(|p| p.starts_with('/')) {
            Some(p) => {
                Ok(json!({"client": "Codex App", "kind": "direct", "program": p, "args": []}))
            }
            None => Err(Error::invalid_request(
                "Codex has no Linux app: program names the full path of the program to start",
            )),
        },
        "service" => Ok(
            json!({"client": "Codex CLI service", "kind": "direct", "program": "codex",
            "args": ["app-server", "daemon", "restart"], "cwd": home}),
        ),
        t => Err(Error::invalid_request(format!(
            "target is cli, app or service, not {t:?}"
        ))),
    }
}

impl Handler for Codex {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        let base = || Base::from_env(FOLDER_VAR);
        if !matches!(call.op.as_str(), "preview" | "apply") && is_unmade(input) {
            return Err(unmade_refusal(&call.op));
        }
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &leaves) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => preview(call, data_dir()?, input, base()),
            "import" => catalog::import(&input["models"]),
            "apply" => apply(call, data_dir()?, input, &call.secrets, base()),
            "clear" => clear(
                &Transactions::new(call, data_dir()?),
                &targets::<_, 3>(input, TARGETS, Pin::from_json)?,
            ),
            "restore" => restore(
                &Transactions::new(call, data_dir()?),
                &targets::<_, 3>(input, TARGETS, Pin::from_json)?,
            ),
            "agent-tools-apply" => agent::apply(call, data_dir()?, input, base()),
            "agent-tools-clear" => agent::clear(call, data_dir()?, base()),
            "adopt" => adopt(&Transactions::new(call, data_dir()?), input),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => recipe(
                input["target"].as_str().unwrap_or("cli"),
                input["program"].as_str(),
            ),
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
#[path = "catalog_tests.rs"]
mod catalog_tests;

#[cfg(test)]
#[path = "main_tests.rs"]
mod main_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(Codex) {
        eprintln!("codex-setup: {e}");
        std::process::exit(1);
    }
}
