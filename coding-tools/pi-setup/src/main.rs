mod adapter;
mod agent;
mod pi;

use pi::{PiMerge, Settings};
use pluxy_program::{run, Call, Error, Handler};
use pluxy_secret::Secret;
use pluxy_setup::{check_base_url, check_key, pinned_read, targets, Base};
use pluxy_transactions::{
    backup_call, data_dir, Folder, Id, Pin, Renewal, Selection, Target, Transactions, Vault,
};
use serde_json::{json, Map, Value};
use std::ffi::OsString;
use std::path::{Path, PathBuf};

const SET: &str = "pi";
const FILES: [&str; 3] = [pi::CONFIG, "settings.json", "pluxy-models.json"];
const OLD_FILES: [&str; 3] = [pi::OLD_CONFIG, "settings.json", "cliproxyapi-models.json"];

struct Pi;

fn home() -> Result<PathBuf, Error> {
    std::env::var_os("HOME")
        .filter(|h| !h.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
}

type Home<'a> = &'a dyn Fn() -> Result<PathBuf, Error>;

type Var<'a> = &'a dyn Fn(&str) -> Option<OsString>;

const AGENT_VAR: &str = "PI_CODING_AGENT_DIR";

fn env(name: &str) -> Option<OsString> {
    std::env::var_os(name)
}

fn agent_dir(home: &Path, var: Var) -> Result<PathBuf, Error> {
    let base = Base {
        home: Some(home.as_os_str().to_owned()),
        folder: var(AGENT_VAR),
    };
    Ok(base
        .explicit(AGENT_VAR, true)?
        .unwrap_or_else(|| home.join(".pi").join("agent")))
}

enum Selected {
    Files([Selection; 3]),
    Unmade(Unmade),
}

struct Unmade {
    pi: PathBuf,
    agent: PathBuf,
    targets: Value,
}

fn absent(path: &Path) -> bool {
    std::fs::symlink_metadata(path).is_err_and(|e| e.kind() == std::io::ErrorKind::NotFound)
}

fn real_folder(path: &Path) -> bool {
    std::fs::symlink_metadata(path).is_ok_and(|m| m.is_dir())
}

fn unmade(home: &Path, var: Var) -> Result<Option<Unmade>, Error> {
    let agent = agent_dir(home, var)?;
    let default = home.join(".pi").join("agent");
    let pi = agent.parent().map(Path::to_path_buf).unwrap_or_default();
    if !absent(&agent) {
        return Ok(None);
    }
    if agent != default && absent(&pi) {
        return Err(Error::invalid_request(format!(
            "{AGENT_VAR} is {}, which does not exist, and neither does {}: make {} first, or run Pi once",
            agent.display(),
            pi.display(),
            pi.display()
        )));
    }
    if !absent(&pi) && !real_folder(&pi) {
        let link = std::fs::symlink_metadata(&pi).is_ok_and(|m| m.file_type().is_symlink());
        return Err(Error::invalid_request(if link {
            format!(
                "{} does not exist yet, and {} is a link to another place, so pluxy does not make it: run Pi once (it makes the folder), then read the settings again",
                agent.display(),
                pi.display()
            )
        } else {
            format!(
                "{} does not exist yet, and {} is not a folder, so pluxy cannot make it: move {} away, then read the settings again",
                agent.display(),
                pi.display(),
                pi.display()
            )
        }));
    }
    let name = agent
        .file_name()
        .unwrap_or_default()
        .to_string_lossy()
        .into_owned();
    let (above, rest): (&Path, Vec<&str>) = if absent(&pi) {
        (home, vec![".pi", "agent"])
    } else {
        (&pi, vec![name.as_str()])
    };
    let real = pluxy_files::canonicalize(above)
        .map_err(|e| Error::unavailable(format!("{}: {e}", above.display())))?;
    let real = rest.iter().fold(real, |p, part| p.join(part));
    let targets = FILES
        .iter()
        .map(|name| {
            json!({
                "selected": agent.join(name),
                "link": null,
                "target": real.join(name),
                "identity": {"link": null, "parent": null, "file": null},
                "sha256": null,
            })
        })
        .collect();
    Ok(Some(Unmade {
        pi,
        agent,
        targets: Value::Array(targets),
    }))
}

fn selections(input: &Value, home: Home, var: Var) -> Result<Selected, Error> {
    if let Some(targets) = input.get("targets") {
        return match targets.as_array().map(Vec::as_slice) {
            Some([a, b, c]) => Ok(Selected::Files([
                Selection::from_json(a)?,
                Selection::from_json(b)?,
                Selection::from_json(c)?,
            ])),
            _ => Err(Error::invalid_request(
                "targets holds pluxy.json, settings.json and pluxy-models.json",
            )),
        };
    }
    if let Some(folder) = input.get("folder") {
        let root = PathBuf::from(folder.as_str().unwrap_or_default());
        if !root.is_absolute() {
            return Err(Error::invalid_request("folder is a full path"));
        }
        return Ok(Selected::Files(FILES.map(|name| Selection::Root {
            root: root.clone(),
            path: name.to_string(),
        })));
    }
    let home = home()?;
    if let Some(u) = unmade(&home, var)? {
        return Ok(Selected::Unmade(u));
    }
    let agent = agent_dir(&home, var)?;
    Ok(Selected::Files(
        FILES.map(|name| Selection::File(agent.join(name))),
    ))
}

fn make_folder(folder: &Path) -> Result<bool, Error> {
    match std::fs::create_dir(folder) {
        Ok(()) => Ok(true),
        Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => Ok(false),
        Err(e) => Err(Error::unavailable(format!("{}: {e}", folder.display()))),
    }
}

fn is_unmade(input: &Value) -> bool {
    input["targets"][0]["identity"]
        .get("parent")
        .is_some_and(Value::is_null)
}

fn unmade_refusal(op: &str) -> Error {
    match op {
        "clear" | "restore" => Error::invalid_request(format!(
            "{SET} is not applied to these targets: Pi's agent folder does not exist yet"
        )),
        _ => Error::invalid_request(
            "Pi's agent folder does not exist yet, so there is nothing there to change; Connect makes it",
        ),
    }
}

const CHANGED: &str = "a configuration file";

fn place(s: &Selection) -> (PathBuf, String) {
    match s {
        Selection::File(f) => (
            f.parent().map(Path::to_path_buf).unwrap_or_default(),
            f.file_name()
                .map(|n| n.to_string_lossy().into_owned())
                .unwrap_or_default(),
        ),
        Selection::Root { root, path } => (root.clone(), path.clone()),
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Names {
    Now,
    Old,
}

impl Names {
    fn files(self) -> [&'static str; 3] {
        match self {
            Names::Now => FILES,
            Names::Old => OLD_FILES,
        }
    }
}

fn agent_of(sels: &[&Selection; 3]) -> Result<(PathBuf, Names), Error> {
    let places = sels.map(place);
    let agent = places[0].0.clone();
    let named = |names: Names| {
        places
            .iter()
            .zip(names.files())
            .all(|((a, n), want)| *a == agent && n == want)
    };
    let names = [Names::Now, Names::Old].into_iter().find(|n| named(*n));
    match names {
        Some(n) if agent.is_absolute() && agent.parent().is_some() => Ok((agent, n)),
        _ => Err(Error::invalid_request(
            "targets are pluxy.json, settings.json and pluxy-models.json in one agent folder",
        )),
    }
}

fn renamed(s: &Selection, name: &str) -> Selection {
    match s {
        Selection::File(f) => Selection::File(f.with_file_name(name)),
        Selection::Root { root, .. } => Selection::Root {
            root: root.clone(),
            path: name.to_string(),
        },
    }
}

fn named(sels: &[Selection; 3], names: Names) -> [Selection; 3] {
    let files = names.files();
    [0, 1, 2].map(|i| renamed(&sels[i], files[i]))
}

fn checked(pins: &[Pin; 3], names: Names) -> Result<(), Error> {
    let (_, config) = Target::open(&pins[0])?.read_now()?;
    let (_, settings) = Target::open(&pins[1])?.read_now()?;
    pi::check_files(config.as_deref(), settings.as_deref(), names.files()[0])
}

fn pins(input: &Value) -> Result<([Pin; 3], PathBuf, Names), Error> {
    let p: [Pin; 3] = targets(
        input,
        "targets holds the three pinned files of the agent folder",
        Pin::from_json,
    )?;
    let (agent, names) = agent_of(&[&p[0].selection, &p[1].selection, &p[2].selection])?;
    Ok((p, agent, names))
}

fn plugin_pin(input: &Value, agent: &Path) -> Result<Option<Pin>, Error> {
    let v = &input["plugin"];
    if v.is_null() {
        return Ok(None);
    }
    let pin = Pin::from_json(v)?;
    if pin.selection != adapter::selection(agent) {
        return Err(Error::invalid_request(
            "plugin is the preview's pin of pluxy's Pi plugin in the targets' agent folder",
        ));
    }
    Ok(Some(pin))
}

fn plugin_folder(agent: &Path, plugin: Option<&Pin>) -> Result<Option<Folder>, Error> {
    match plugin {
        Some(p) => adapter::pinned(agent, p).map(Some),
        None if matches!(adapter::state(agent), adapter::State::Installed(_)) => Err(
            adapter::changed(agent, "pluxy's copy is there now; the preview found none"),
        ),
        None => Ok(None),
    }
}

fn settings(input: &Value, key: &str) -> Result<Settings, Error> {
    let base = input["base_url"].as_str().unwrap_or_default();
    check_base_url(base)?;
    check_key(key)?;
    let model = input["model"].as_str().unwrap_or_default();
    if model.is_empty()
        || model.chars().count() > 240
        || model.chars().any(|c| c.is_whitespace() || c.is_control())
    {
        return Err(Error::invalid_request(
            "model is a model ID of at most 240 characters, without spaces",
        ));
    }
    Ok(Settings {
        base_url: pi::base_url_of(base),
        key: Secret::new(key),
        model: model.to_string(),
    })
}

fn pinned_agent(pins: &[Pin; 3]) -> Option<(PathBuf, Id)> {
    let mut named = pins
        .iter()
        .filter(|p| matches!(p.selection, Selection::Root { .. }) || p.link.is_none())
        .map(|p| (p.target.parent().map(Path::to_path_buf), p.parent_id));
    let (folder, id) = named.next()?;
    let folder = folder?;
    named
        .all(|(f, i)| f.as_deref() == Some(folder.as_path()) && i == id)
        .then_some((folder, id))
}

fn tidy(tx: &Transactions, pins: &[Pin; 3], plugin: Option<&Folder>) -> Result<bool, Error> {
    let (_, bytes) = Target::pinned(&pins[1])?.read_now()?;
    let registered = |folder| pi::registered(bytes.as_deref(), folder).unwrap_or(true);
    let agent = pinned_agent(pins);
    let old = match &agent {
        Some((root, id)) if !registered(pi::OLD_FOLDER) => adapter::remove_old(tx, root, *id)?,
        _ => false,
    };
    if registered(pi::FOLDER) {
        return Ok(old);
    }
    let now = match (plugin, &agent) {
        (Some(f), _) => adapter::remove(tx, f).map(|_| true)?,
        (None, Some((root, id))) => adapter::remove_in(tx, root, *id)?,
        (None, None) => false,
    };
    Ok(old || now)
}

#[cfg(test)]
thread_local! {
    static AFTER_FILES: std::cell::RefCell<Option<Box<dyn FnMut()>>> =
        const { std::cell::RefCell::new(None) };
}

#[cfg(test)]
fn after_files() {
    AFTER_FILES.with(|h| {
        if let Some(f) = h.borrow_mut().as_mut() {
            f()
        }
    });
}

#[cfg(not(test))]
fn after_files() {}

#[cfg(test)]
type MadeHook = Box<dyn FnMut(&Path)>;

#[cfg(test)]
thread_local! {
    static AFTER_MAKE: std::cell::RefCell<Option<MadeHook>> =
        const { std::cell::RefCell::new(None) };
}

#[cfg(test)]
fn after_make(folder: &Path) {
    AFTER_MAKE.with(|h| {
        if let Some(f) = h.borrow_mut().as_mut() {
            f(folder)
        }
    });
}

#[cfg(not(test))]
fn after_make(_: &Path) {}

fn installed(os: &str, home: &Path) -> Vec<PathBuf> {
    match os {
        "windows" => Vec::new(),
        _ => vec![home.join(".pi/agent/bin/pi"), home.join(".local/bin/pi")],
    }
}

fn recipe(os: &str, home: &Path) -> Value {
    let program = installed(os, home)
        .into_iter()
        .find(|p| pluxy_files::executable(p))
        .map(|p| p.to_string_lossy().into_owned())
        .unwrap_or_else(|| "pi".to_string());
    json!({"client": "Pi", "kind": "terminal", "program": program, "args": []})
}

fn preview(vault: &dyn Vault, data: PathBuf, input: &Value) -> Result<Value, Error> {
    preview_in(vault, data, input, &home, &env)
}

fn preview_in(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    home: Home,
    var: Var,
) -> Result<Value, Error> {
    let sels = match selections(input, home, var)? {
        Selected::Files(sels) => sels,
        Selected::Unmade(u) => {
            let mut read =
                pi::read_back(None, None, input["base_url"].as_str(), false, pi::CONFIG)?;
            read["adapter"] = adapter::State::Absent.to_json();
            read["adapter"]["pin"] = Value::Null;
            return Ok(json!({
                "set": SET,
                "targets": u.targets,
                "applied": false,
                "edited": [false, false, false],
                "pi": read,
                "create_folder": u.agent,
            }));
        }
    };
    let (agent, names) = agent_of(&[&sels[0], &sels[1], &sels[2]])?;
    let tx = Transactions::new(vault, data);
    let old = named(&sels, Names::Old);
    let names = if names == Names::Now && applied_to(&tx, &old) {
        Names::Old
    } else {
        names
    };
    let sels = named(&sels, names);
    let (mut v, [config, settings]) = pinned_read(CHANGED, || {
        let v = tx.preview(SET, &sels, &PiMerge)?;
        let (_, a) = Target::resolve(&sels[0])?.read_now()?;
        let (_, b) = Target::resolve(&sels[1])?.read_now()?;
        Ok((v, [a, b]))
    })?;
    let state = adapter::state(&agent);
    let mut read = pi::read_back(
        config.as_deref(),
        settings.as_deref(),
        input["base_url"].as_str(),
        matches!(state, adapter::State::Installed(_)),
        names.files()[0],
    )
    .unwrap_or_else(|e| json!({"state": "refused", "reason": e.message}));
    if names == Names::Old && read["state"] != "refused" {
        read["state"] = json!("needs-update");
        read["migrate"] = json!(true);
    }
    read["adapter"] = state.to_json();
    read["adapter"]["pin"] = match state {
        adapter::State::Installed(_) => Target::resolve(&adapter::selection(&agent))?.pin.to_json(),
        _ => Value::Null,
    };
    v["pi"] = read;
    Ok(v)
}

fn applied_to(tx: &Transactions, sels: &[Selection; 3]) -> bool {
    tx.preview(SET, sels, &PiMerge)
        .is_ok_and(|v| v["applied"] == json!(true))
}

fn update(vault: &dyn Vault, data: PathBuf, input: &Value) -> Result<Value, Error> {
    let (pins, agent, _) = pins(input)?;
    let plugin = plugin_pin(input, &agent)?.ok_or_else(|| {
        Error::invalid_request(
            "plugin is the preview's pin of pluxy's Pi plugin, which update replaces",
        )
    })?;
    for p in &pins {
        Target::place(p)?;
    }
    let folder = adapter::pinned(&agent, &plugin)?;
    adapter::update(&Transactions::new(vault, data), &folder)?;
    Ok(json!({"outcome": "updated", "version": adapter::VERSION}))
}

fn uninstall(vault: &dyn Vault, data: PathBuf, input: &Value) -> Result<Value, Error> {
    let (pins, agent, names) = pins(input)?;
    let plugin = plugin_pin(input, &agent)?;
    checked(&pins, names)?;
    let folder = plugin_folder(&agent, plugin.as_ref())?;
    let tx = Transactions::new(vault, data);
    let mut v = tx.apply(
        SET,
        &pins,
        &|i, _, before| match i {
            1 => pi::uninstall_settings(before),
            _ => Ok(before.map(<[u8]>::to_vec)),
        },
        &PiMerge,
        &mut |_| {},
    )?;
    after_files();
    v["adapter_removed"] = json!(tidy(&tx, &pins, folder.as_ref())?);
    Ok(v)
}

fn apply(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    secrets: &Map<String, Value>,
) -> Result<Value, Error> {
    apply_in(vault, data, input, secrets, &home, &env)
}

fn apply_in(
    vault: &dyn Vault,
    data: PathBuf,
    input: &Value,
    secrets: &Map<String, Value>,
    home: Home,
    var: Var,
) -> Result<Value, Error> {
    let key = |input: &Value| {
        input["key"]
            .as_str()
            .and_then(|r| secrets.get(r))
            .and_then(Value::as_str)
            .ok_or_else(|| Error::invalid_request("key names no secret the app delivered"))
            .map(str::to_string)
    };
    let Some(asked) = input.get("create_folder") else {
        let (pins, agent, names) = pins(input)?;
        let s = settings(input, &key(input)?)?;
        return match names {
            Names::Now => connect(vault, data, pins, &agent, &s),
            Names::Old if vault.renewal() == Some(Renewal::Plan) => {
                Ok(json!({"outcome": "planned", "known": false}))
            }
            Names::Old => move_connection(vault, data, pins, &agent, &s),
        };
    };
    let s = settings(input, &key(input)?)?;
    let refused = || {
        Error::invalid_request(
            "create_folder is Pi's agent folder in the home folder, and targets the preview's targets in it",
        )
    };
    let u = unmade(&home()?, var)?.ok_or_else(|| {
        Error::invalid_request(
            "Pi's agent folder is there now: read the settings again, then connect",
        )
    })?;
    if *asked != json!(u.agent) || input["targets"] != u.targets {
        return Err(refused());
    }
    let changed = || {
        Error::invalid_request(format!(
            "{} changed since it was read: read the settings again",
            u.agent.display()
        ))
    };
    let made_pi = make_folder(&u.pi)?;
    after_make(&u.pi);
    let mut made = false;
    let r = real_folder(&u.pi)
        .then_some(())
        .ok_or_else(changed)
        .and_then(|()| make_folder(&u.agent))
        .and_then(|m| {
            made = m;
            after_make(&u.agent);
            if !real_folder(&u.agent) {
                return Err(changed());
            }
            let mut pins = Vec::new();
            for (i, name) in FILES.iter().enumerate() {
                let p = Target::resolve(&Selection::File(u.agent.join(name)))?.pin;
                if json!(p.target) != u.targets[i]["target"]
                    || p.link.is_some()
                    || p.sha256.is_some()
                {
                    return Err(changed());
                }
                pins.push(p);
            }
            let pins: [Pin; 3] = pins.try_into().expect("three files");
            connect(vault, data, pins, &u.agent, &s)
        });
    if r.is_err() {
        if made && real_folder(&u.agent) {
            let _ = std::fs::remove_dir(&u.agent);
        }
        if made_pi && real_folder(&u.pi) {
            let _ = std::fs::remove_dir(&u.pi);
        }
    }
    r
}

fn connect(
    vault: &dyn Vault,
    data: PathBuf,
    pins: [Pin; 3],
    agent: &Path,
    s: &Settings,
) -> Result<Value, Error> {
    let (_, config) = Target::open(&pins[0])?.read_now()?;
    let provider = pi::provider_of(config.as_deref())?;
    let tx = Transactions::new(vault, data);
    let planning = vault.renewal() == Some(Renewal::Plan);
    let installed = if planning {
        None
    } else {
        adapter::ensure(&tx, agent)?
    };
    let r = tx.apply(
        SET,
        &pins,
        &|i, _, before| match i {
            0 => pi::apply_config(before, s).map(Some),
            1 => pi::apply_settings(before, s, &provider).map(Some),
            _ => Ok(None),
        },
        &PiMerge,
        &mut |_| {},
    );
    after_files();
    match r {
        Ok(mut v) => {
            v["adapter"] = json!(if installed.is_some() {
                "installed"
            } else {
                "kept"
            });
            Ok(v)
        }
        Err(e) => {
            if let Some(f) = &installed {
                let _ = adapter::remove(&tx, f);
            }
            Err(e)
        }
    }
}

fn move_connection(
    vault: &dyn Vault,
    data: PathBuf,
    old: [Pin; 3],
    agent: &Path,
    s: &Settings,
) -> Result<Value, Error> {
    checked(&old, Names::Old)?;
    if adapter::state(agent) == adapter::State::Foreign {
        return Err(adapter::foreign(agent));
    }
    let tx = Transactions::new(vault, data.clone());
    let cleared = tx.clear(SET, &old, &PiMerge, &mut |_| {})?;
    after_files();
    tidy(&tx, &old, None)?;
    let sels = old.each_ref().map(|p| p.selection.clone());
    let mut pins = Vec::new();
    for sel in named(&sels, Names::Now) {
        pins.push(Target::resolve(&sel)?.pin);
    }
    let pins: [Pin; 3] = pins.try_into().expect("three files");
    let mut v = connect(vault, data, pins.clone(), agent, s)?;
    let mut changed: Vec<Value> = cleared["changed"].as_array().cloned().unwrap_or_default();
    for c in v["changed"].as_array().into_iter().flatten() {
        if !changed.contains(c) {
            changed.push(c.clone());
        }
    }
    v["outcome"] = json!("applied");
    v["changed"] = Value::Array(changed);
    v["targets"] = json!(pins.iter().map(Pin::to_json).collect::<Vec<_>>());
    Ok(v)
}

fn clear(vault: &dyn Vault, data: PathBuf, input: &Value) -> Result<Value, Error> {
    let (pins, _, names) = pins(input)?;
    checked(&pins, names)?;
    let tx = Transactions::new(vault, data);
    let mut v = tx.clear(SET, &pins, &PiMerge, &mut |_| {})?;
    after_files();
    v["adapter_removed"] = json!(tidy(&tx, &pins, None)?);
    Ok(v)
}

fn restore(vault: &dyn Vault, data: PathBuf, input: &Value) -> Result<Value, Error> {
    let (pins, _, _) = pins(input)?;
    let tx = Transactions::new(vault, data);
    let mut v = tx.restore(SET, &pins, &mut |_| {})?;
    after_files();
    v["adapter_removed"] = json!(tidy(&tx, &pins, None)?);
    Ok(v)
}

impl Handler for Pi {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        let input = &call.input;
        if !matches!(call.op.as_str(), "preview" | "apply") && is_unmade(input) {
            return Err(unmade_refusal(&call.op));
        }
        if call.op.starts_with("backup-") {
            let tx = Transactions::new(call, data_dir()?);
            if let Some(r) = backup_call(call, &tx, SET, &PiMerge) {
                return r;
            }
        }
        match call.op.as_str() {
            "preview" => preview(call, data_dir()?, input),
            "apply" => apply(call, data_dir()?, input, &call.secrets),
            "update" => update(call, data_dir()?, input),
            "uninstall" => uninstall(call, data_dir()?, input),
            "clear" => clear(call, data_dir()?, input),
            "restore" => restore(call, data_dir()?, input),
            "agent-tools-apply" => agent::apply(call, data_dir()?, input, &home()?, &env),
            "agent-tools-clear" => agent::clear(call, data_dir()?, &home()?, &env),
            "status" => Transactions::new(call, data_dir()?).status(),
            "recipe" => Ok(recipe(std::env::consts::OS, &home()?)),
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
#[path = "pi_tests.rs"]
mod pi_tests;

#[cfg(test)]
#[path = "manifest_tests.rs"]
mod manifest_tests;

fn main() {
    if let Err(e) = run(Pi) {
        eprintln!("pi-setup: {e}");
        std::process::exit(1);
    }
}
