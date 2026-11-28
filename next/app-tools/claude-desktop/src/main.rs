mod files;

use files::{Checked, File, Settings, PROFILE_ID};
use pluxy_program::{run, Call, Error, Handler};
use pluxy_transactions::{
    backup_call, data_dir, json_leaves, sha256_of, Pin, Selection, Target, Transactions,
};
use serde_json::{json, Value};
use std::ffi::OsString;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};

const SET: &str = "claude-desktop";

struct ClaudeDesktop;

type Var<'a> = &'a dyn Fn(&str) -> Option<OsString>;

fn folder_of(var: Var, name: &str) -> Option<PathBuf> {
    var(name).filter(|v| !v.is_empty()).map(PathBuf::from)
}

fn home_of(var: Var) -> Result<PathBuf, Error> {
    folder_of(var, "HOME").ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
}

fn home() -> Result<PathBuf, Error> {
    home_of(&|k| std::env::var_os(k))
}

/// The Windows 10 package of Claude Desktop's MSIX installer keeps its local application data
/// here, under `%LOCALAPPDATA%` (Anthropic's data-storage page).
const MSIX_LOCAL: [&str; 4] = ["Packages", "Claude_pzs8sxrjxfjjc", "LocalCache", "Local"];

/// On Windows 10 the MSIX package keeps it in its own folder instead, which is taken when only
/// that one exists (after an upgrade to Windows 11 the old one can stay behind).
fn threep_in(os: &str, var: Var) -> Result<PathBuf, Error> {
    match os {
        "windows" => {
            let local = folder_of(var, "LOCALAPPDATA")
                .filter(|p| p.is_absolute())
                .ok_or_else(|| {
                    Error::unavailable(
                        "the app gave no local application data folder (LOCALAPPDATA)",
                    )
                })?;
            let plain = local.join("Claude-3p");
            let packaged = MSIX_LOCAL
                .iter()
                .fold(local, |p, part| p.join(part))
                .join("Claude-3p");
            let absent =
                std::fs::symlink_metadata(&plain).is_err_and(|e| e.kind() == ErrorKind::NotFound);
            Ok(if absent && packaged.is_dir() {
                packaged
            } else {
                plain
            })
        }
        "macos" => Ok(home_of(var)?
            .join("Library")
            .join("Application Support")
            .join("Claude-3p")),
        _ => Ok(home_of(var)?.join(".config").join("Claude-3p")),
    }
}

fn threep() -> Result<PathBuf, Error> {
    threep_in(std::env::consts::OS, &|k| std::env::var_os(k))
}

const MISSING_LIBRARY: &str = "Claude Desktop's configuration library does not exist yet";

fn paths() -> [String; 3] {
    [
        "claude_desktop_config.json".into(),
        format!("configLibrary/{PROFILE_ID}.json"),
        "configLibrary/_meta.json".into(),
    ]
}

fn three<T>(input: &Value, f: fn(&Value) -> Result<T, Error>) -> Result<[T; 3], Error> {
    match input["targets"].as_array().map(Vec::as_slice) {
        Some([d, p, m]) => Ok([f(d)?, f(p)?, f(m)?]),
        _ => Err(Error::invalid_request(
            "targets holds claude_desktop_config.json, the gateway profile and configLibrary/_meta.json",
        )),
    }
}

fn default_selections(os: &str, var: Var) -> Result<[Selection; 3], Error> {
    let dir = threep_in(os, var)?;
    let library = dir.join("configLibrary");
    let absent =
        |p: &Path| std::fs::symlink_metadata(p).is_err_and(|e| e.kind() == ErrorKind::NotFound);
    if absent(&library) && (absent(&dir) || dir.is_dir()) {
        return Err(Error::not_found(format!(
            "{MISSING_LIBRARY}: {}; create it here, or save a configuration in Claude Desktop (Developer → Configure Third-Party Inference…)",
            library.display()
        )));
    }
    Ok(paths().map(|p| Selection::File(dir.join(p))))
}

fn selections(input: &Value) -> Result<[Selection; 3], Error> {
    match input.get("targets") {
        None => default_selections(std::env::consts::OS, &|k| std::env::var_os(k)),
        Some(_) => three(input, Selection::from_json),
    }
}

fn settings_of(files: &[Option<Vec<u8>>; 3], base_url: Option<&str>) -> Value {
    files::read_back(
        files[0].as_deref(),
        files[1].as_deref(),
        files[2].as_deref(),
        base_url,
    )
    .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}))
}

type Read = (Value, [Option<Vec<u8>>; 3]);

fn pinned_read(mut read: impl FnMut() -> Result<Read, Error>) -> Result<Read, Error> {
    for _ in 0..2 {
        let (v, bytes) = read()?;
        let same =
            (0..3).all(|i| v["targets"][i]["sha256"] == json!(sha256_of(bytes[i].as_deref())));
        if same {
            return Ok((v, bytes));
        }
    }
    Err(Error::unavailable(
        "a configuration file changed while it was read: read it again",
    ))
}

fn make_library(library: &Path) -> std::io::Result<()> {
    if let Some(parent) = library.parent() {
        pluxy_files::create_private_dir_all(parent)?;
    }
    match pluxy_files::create_private_dir(library) {
        Err(e) if e.kind() == ErrorKind::AlreadyExists && library.is_dir() => Ok(()),
        r => r,
    }
}

/// On Windows Anthropic names no program or packaged-app ID for its installer, so there is none to
/// start.
fn recipe(os: &str, home: &Path, apps: &Path) -> Result<Value, Error> {
    let program = match os {
        "windows" => {
            return Err(Error::unsupported(
                "pluxy does not know how to start Claude Desktop on Windows yet: start it from the Start menu",
            ))
        }
        "macos" => {
            let bundles = [apps.join("Claude.app"), home.join("Applications").join("Claude.app")];
            bundles
                .iter()
                .find(|b| b.is_dir())
                .unwrap_or(&bundles[0])
                .clone()
        }
        _ => PathBuf::from("claude-desktop"),
    };
    Ok(json!({
        "client": "Claude Desktop",
        "kind": "direct",
        "program": program,
        "args": [],
        "cwd": home,
    }))
}

impl Handler for ClaudeDesktop {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &json_leaves) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => {
                let sels = selections(input)?;
                let tx = Transactions::new(call, data_dir()?);
                let (mut v, bytes) = pinned_read(|| {
                    let v = tx.preview(SET, &sels)?;
                    let mut bytes: [Option<Vec<u8>>; 3] = Default::default();
                    for (b, sel) in bytes.iter_mut().zip(&sels) {
                        *b = Target::resolve(sel)?.read_now()?.1;
                    }
                    Ok((v, bytes))
                })?;
                v["settings"] = settings_of(&bytes, input["base_url"].as_str());
                Ok(v)
            }
            "folders" => {
                let library = threep()?.join("configLibrary");
                if library.is_dir() {
                    return Ok(json!({"created": false, "folder": library}));
                }
                make_library(&library)
                    .map_err(|e| Error::unavailable(format!("{}: {e}", library.display())))?;
                Ok(json!({"created": true, "folder": library}))
            }
            "apply" => {
                let pins = three(input, Pin::from_json)?;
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
                    &pins,
                    &|i, _, before| files::apply(File::ALL[i], before, &s).map(Some),
                    &Checked,
                    &mut |_| {},
                )
            }
            "clear" => Transactions::new(call, data_dir()?).clear(
                SET,
                &three(input, Pin::from_json)?,
                &Checked,
                &mut |_| {},
            ),
            "restore" => Transactions::new(call, data_dir()?).restore(
                SET,
                &three(input, Pin::from_json)?,
                &mut |_| {},
            ),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => recipe(std::env::consts::OS, &home()?, Path::new("/Applications")),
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
#[path = "files_tests.rs"]
mod files_tests;

#[cfg(test)]
#[path = "main_tests.rs"]
mod main_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(ClaudeDesktop) {
        eprintln!("claude-desktop: {e}");
        std::process::exit(1);
    }
}
