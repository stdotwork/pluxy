mod omp;

use omp::Settings;
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_setup::yaml::Product;
use pluxy_setup::{
    check_base_url, check_key_with, make_folder, pinned_read, require_folder, targets, Base,
};
use pluxy_transactions::{backup_call, data_dir, Pin, Selection, Target, Transactions};
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::{Path, PathBuf};

const YAML: Product = Product("Oh My Pi");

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

type Var<'a> = &'a dyn Fn(&str) -> Option<OsString>;

fn env(name: &str) -> Option<OsString> {
    std::env::var_os(name)
}

fn windows_device(name: &str) -> bool {
    let base = name
        .split('.')
        .next()
        .unwrap_or_default()
        .trim_end_matches(' ');
    let base = base.to_ascii_uppercase();
    let number = |rest: &str| {
        matches!(rest, "¹" | "²" | "³")
            || rest.len() == 1 && rest.starts_with(|c: char| c.is_ascii_digit())
    };
    match base.as_str() {
        "CON" | "PRN" | "AUX" | "NUL" | "CONIN$" | "CONOUT$" => true,
        b => b
            .strip_prefix("COM")
            .or_else(|| b.strip_prefix("LPT"))
            .is_some_and(number),
    }
}

fn config_dir_name(name: &str) -> bool {
    !name.is_empty()
        && !name.ends_with('.')
        && !name
            .chars()
            .any(|c| "/\\:<>\"|?*".contains(c) || c < ' ' || c == '\u{7f}')
        && !windows_device(name)
}

fn profile_name(name: &str) -> bool {
    name.len() <= 64
        && !name.ends_with('.')
        && !windows_device(name)
        && name.starts_with(|c: char| c.is_ascii_lowercase() || c.is_ascii_digit())
        && name.chars().all(|c| {
            c.is_ascii_lowercase() || c.is_ascii_digit() || c == '.' || c == '_' || c == '-'
        })
}

fn text(var: Var, name: &str) -> Option<String> {
    var(name).map(|v| v.to_string_lossy().trim().to_string())
}

fn agent_dir(var: Var) -> Result<PathBuf, Error> {
    let home = Base {
        home: var("HOME"),
        folder: None,
    }
    .home()?;
    let dir_name = text(var, "PI_CONFIG_DIR")
        .filter(|n| !n.is_empty())
        .unwrap_or_else(|| ".omp".to_string());
    let root = || {
        if config_dir_name(&dir_name) {
            Ok(home.join(&dir_name))
        } else {
            Err(Error::invalid_request(format!(
                "PI_CONFIG_DIR is {dir_name:?}, which is not a folder name inside the home folder"
            )))
        }
    };
    let (set, profile) = match text(var, "OMP_PROFILE") {
        Some(p) => ("OMP_PROFILE", p),
        None => ("PI_PROFILE", text(var, "PI_PROFILE").unwrap_or_default()),
    };
    if !profile.is_empty() && profile != "default" {
        if !profile_name(&profile) {
            return Err(Error::invalid_request(format!(
                "{set} is {profile:?}, which is not an Oh My Pi profile name"
            )));
        }
        return Ok(root()?.join("profiles").join(profile).join("agent"));
    }
    let base = Base {
        home: Some(home.clone().into_os_string()),
        folder: var("PI_CODING_AGENT_DIR"),
    };
    Ok(match base.explicit("PI_CODING_AGENT_DIR", false)? {
        Some(dir) => dir,
        None => root()?.join("agent"),
    })
}

fn pick(dir: &Path, names: [&str; 2]) -> String {
    names
        .iter()
        .find(|n| dir.join(n).exists())
        .unwrap_or(&names[0])
        .to_string()
}

const CHANGED: &str = "a configuration file";

const TARGETS: &str = "targets holds the models file and the settings file";

fn selections(input: &Value, var: Var) -> Result<[Selection; 2], Error> {
    if input.get("targets").is_some() {
        return targets::<_, 2>(input, TARGETS, Selection::from_json);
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
    let agent = agent_dir(var)?;
    require_folder(&agent, "Oh My Pi's agent folder")?;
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
    check_base_url(base)?;
    // Oh My Pi runs a key starting with `!` as a command.
    check_key_with(key, |k| !k.starts_with('!'))?;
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
            if let Some(r) = backup_call(call, &tx, SET, &|_, b| YAML.leaves(b)) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sels = selections(input, &env)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, [models, config]) = pinned_read(CHANGED, || {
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
            "folders" => {
                let folder = agent_dir(&env)?;
                let created = make_folder(&folder)
                    .map_err(|e| Error::unavailable(format!("{}: {e}", folder.display())))?;
                Ok(json!({"created": created, "folder": folder}))
            }
            "apply" => {
                let pins = targets::<_, 2>(input, TARGETS, Pin::from_json)?;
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
                    &YAML.merge(),
                    &mut |_| {},
                )
            }
            "clear" => {
                let pins = targets::<_, 2>(input, TARGETS, Pin::from_json)?;
                let now = |p: &Pin| Target::place(p).and_then(|t| t.read_now()).ok();
                if let (Some((_, m)), Some((_, c))) = (now(&pins[0]), now(&pins[1])) {
                    omp::check(m.as_deref(), c.as_deref())?;
                }
                Transactions::new(call, data_dir()?).clear(SET, &pins, &YAML.merge(), &mut |_| {})
            }
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &targets::<_, 2>(input, TARGETS, Pin::from_json)?,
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
