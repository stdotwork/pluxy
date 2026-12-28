mod b64;
mod backups;
mod folder;
#[cfg(feature = "jsonc")]
pub mod jsonc;
mod merge;
mod renew;
mod target;
#[cfg(feature = "toml")]
pub mod toml;
#[cfg(feature = "yaml")]
pub mod yaml;

#[cfg(test)]
mod renew_tests;
#[cfg(test)]
mod tests;
#[cfg(all(test, feature = "toml"))]
mod toml_tests;
#[cfg(all(test, feature = "yaml"))]
mod yaml_tests;

pub use backups::{backup_call, backup_operations, json_leaves};
pub use folder::Folder;
#[cfg(any(test, feature = "test-hooks"))]
pub use folder::{hook, Step};
pub use merge::{merge_lists, merge_value, Json, Merge};
pub use renew::Renewal;
pub use target::{pin_schema, sha256_of, Id, Pin, Selection, Target, MAX_FILE};
use target::{Mode, WriteMode};

use cap_std::ambient_authority;
use cap_std::fs::Dir;
use pluxy_program::{Call, Error};
use serde_json::{json, Map, Value};
use std::io::{ErrorKind, Read};
use std::path::{Path, PathBuf};

pub const KIND: &str = "pluxy-transactions";

pub const MAX_TARGETS: usize = 8;

const STATE: &str = "transactions.json";

const LABEL: &str = "tx ";

const RESTORE_BACKUP: &str = "restore-backup";

const TAKE_OUT: &str = "take-out";

const CONFLICT: &str = "conflict";

const TAKEN_OUT: &str = "; that change was kept and what pluxy had just written was taken out";
const CONNECT_AGAIN: &str = " and is left as it is; to keep that change and take out what pluxy wrote, connect again and then disconnect";
const TRY_AGAIN: &str = " and is left as it is; try again";

const KEEP: usize = 32;

const MAX_PIECE: usize = 512 << 10;

pub type Image<'a> = dyn Fn(usize, &Pin, Option<&[u8]>) -> Result<Option<Vec<u8>>, Error> + 'a;

pub trait Vault {
    fn vault(&self, op: &str, fields: Map<String, Value>) -> Result<Value, Error>;

    fn renewal(&self) -> Option<Renewal> {
        None
    }
}

impl Vault for Call {
    fn vault(&self, op: &str, fields: Map<String, Value>) -> Result<Value, Error> {
        Call::vault(self, op, fields)
    }

    fn renewal(&self) -> Option<Renewal> {
        Renewal::asked(&self.input)
    }
}

fn fields(v: Value) -> Map<String, Value> {
    match v {
        Value::Object(m) => m,
        _ => Map::new(),
    }
}

pub fn data_dir() -> Result<PathBuf, Error> {
    std::env::var_os("PLUXY_TOOL_DATA_DIR")
        .filter(|d| !d.is_empty())
        .map(PathBuf::from)
        .ok_or_else(|| Error::unavailable("the app gave no data folder (PLUXY_TOOL_DATA_DIR)"))
}

fn check_set(set: &str) -> Result<(), Error> {
    let ok = (1..=32).contains(&set.len())
        && set
            .bytes()
            .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-');
    if ok {
        Ok(())
    } else {
        Err(Error::invalid_request(
            "a set is 1 to 32 lower-case letters, digits and hyphens",
        ))
    }
}

pub struct Part<'a> {
    pub set: &'a str,
    pub pins: &'a [Pin],
    pub image: &'a Image<'a>,
    pub merge: &'a dyn Merge,
}

type Bytes = Option<Vec<u8>>;

type Imaged = (Bytes, Option<Mode>, Change);

struct Failure {
    error: Error,
    kept_at: Vec<String>,
}

impl From<Error> for Failure {
    fn from(error: Error) -> Failure {
        Failure {
            error,
            kept_at: Vec::new(),
        }
    }
}

impl Failure {
    fn told(self, then: &str) -> Error {
        if self.kept_at.is_empty() {
            return self.error;
        }
        let msg = format!(
            "{}, except {}, which another program changed meanwhile{then}",
            self.error.message,
            self.kept_at.join(", ")
        );
        Error::new(&self.error.code, msg)
    }
}

struct Change {
    set: String,
    target: Target,
    before: Option<Vec<u8>>,
    mode: Option<Mode>,
    after: Option<Vec<u8>>,
    after_mode: Option<Mode>,
}

impl Change {
    fn merged(
        &self,
        merge: &dyn Merge,
        i: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        now: Option<&[u8]>,
    ) -> Result<Bytes, Error> {
        merge.merge(i, original, applied, now).map_err(|e| {
            let at = self.target.pin.target.display();
            Error::new(&e.code, format!("{at}: {}", e.message))
        })
    }
}

fn place(pin: &Pin) -> Value {
    let (selected, path) = match &pin.selection {
        Selection::File(f) => (f.clone(), None),
        Selection::Root { root, path } => (root.clone(), Some(path.clone())),
    };
    json!({"selected": selected, "path": path, "target": pin.target})
}

fn record(
    pin: &Pin,
    original: Option<String>,
    original_mode: Option<&Mode>,
    applied: Option<String>,
    applied_sha: Option<String>,
) -> Value {
    let mut r = place(pin);
    r["original"] = json!(original);
    r["original_mode"] = json!(original_mode.map(Mode::to_json));
    r["applied"] = json!(applied);
    r["applied_sha256"] = json!(applied_sha);
    r
}

fn simplify_targets(v: &mut Value) {
    match v {
        Value::Object(o) => {
            for (k, x) in o.iter_mut() {
                match x {
                    Value::String(s) if k == "target" || k == "root" || k == "selected" => {
                        let plain = pluxy_files::simplified(PathBuf::from(s.as_str()));
                        if let Some(p) = plain.to_str() {
                            *s = p.to_string();
                        }
                    }
                    _ => simplify_targets(x),
                }
            }
        }
        Value::Array(a) => a.iter_mut().for_each(simplify_targets),
        _ => {}
    }
}

fn matches(rec: &Value, pins: &[Pin]) -> bool {
    let targets = rec["targets"]
        .as_array()
        .map(Vec::as_slice)
        .unwrap_or_default();
    targets.len() == pins.len()
        && targets
            .iter()
            .zip(pins)
            .all(|(t, p)| t["target"] == json!(p.target))
}

fn stale(rec: &Value) -> bool {
    rec["targets"].as_array().into_iter().flatten().all(|t| {
        let Some(selection) = backups::selection_of(t) else {
            return true;
        };
        Target::resolve(&selection).map_or(true, |now| {
            now.pin.sha256.is_none() || json!(now.pin.target) != t["target"]
        })
    })
}

fn kept_at<'s>(
    state: &'s Value,
    set: &'s str,
    pin: &Pin,
) -> impl DoubleEndedIterator<Item = &'s Value> {
    let target = json!(pin.target);
    state["kept"]
        .as_array()
        .map(Vec::as_slice)
        .unwrap_or_default()
        .iter()
        .filter(move |k| k["set"] == set && k["target"] == target)
}

fn writes_left_at<'s>(
    state: &'s Value,
    set: &'s str,
    pin: &Pin,
) -> impl DoubleEndedIterator<Item = &'s Value> {
    kept_at(state, set, pin).filter(|k| k["taken_out"] != true)
}

fn kept(
    set: &str,
    at: &Value,
    original: &Value,
    mode: &Value,
    written: &Value,
    why: &str,
) -> Value {
    json!({"set": set, "selected": at["selected"], "path": at["path"], "target": at["target"],
        "original": original, "original_mode": mode, "written": written, "why": why})
}

pub struct Transactions<'a> {
    vault: &'a dyn Vault,
    data: PathBuf,
    migration_merge: Option<&'a dyn Merge>,
}

impl<'a> Transactions<'a> {
    pub fn new(vault: &'a dyn Vault, data: impl Into<PathBuf>) -> Transactions<'a> {
        let data: PathBuf = data.into().components().collect();
        Transactions {
            vault,
            data,
            migration_merge: None,
        }
    }

    pub fn with_migration_merge(mut self, merge: &'a dyn Merge) -> Self {
        self.migration_merge = Some(merge);
        self
    }

    fn data_folder(&self, make: bool) -> Result<Option<Dir>, Error> {
        let bad = |e: &dyn std::fmt::Display| Error::unavailable(format!("the data folder: {e}"));
        let m = match std::fs::symlink_metadata(&self.data) {
            Ok(m) => m,
            Err(e) if e.kind() == ErrorKind::NotFound && !make => return Ok(None),
            Err(e) if e.kind() == ErrorKind::NotFound => {
                make_data_folder(&self.data).map_err(|e| bad(&e))?;
                std::fs::symlink_metadata(&self.data).map_err(|e| bad(&e))?
            }
            Err(e) => return Err(bad(&e)),
        };
        if !m.is_dir() || m.file_type().is_symlink() || !users_own(&self.data, &m) {
            return Err(Error::unavailable(format!(
                "the data folder {} is not a folder of this user's (a link, or another's)",
                self.data.display()
            )));
        }
        let before = data_folder_id(&self.data, &m).map_err(|e| bad(&e))?;
        let d = Dir::open_ambient_dir(&self.data, ambient_authority()).map_err(|e| bad(&e))?;
        if opened_id(&d).map_err(|e| bad(&e))? != before {
            return Err(bad(&"it was replaced while it was opened"));
        }
        Ok(Some(d))
    }

    fn load(&self) -> Result<Value, Error> {
        let empty = || json!({"version": 1, "sets": {}, "committed": [], "recovered": []});
        let Some(d) = self.data_folder(false)? else {
            return Ok(empty());
        };
        let mut bytes = Vec::new();
        match d.open(STATE) {
            Ok(f) => f
                .into_std()
                .read_to_end(&mut bytes)
                .map_err(|e| Error::unavailable(format!("the state file: {e}")))?,
            Err(e) if e.kind() == ErrorKind::NotFound => return Ok(empty()),
            Err(e) => return Err(Error::unavailable(format!("the state file: {e}"))),
        };
        let mut v: Value = serde_json::from_slice(&bytes)
            .map_err(|e| Error::unavailable(format!("the state file is broken: {e}")))?;
        if v["version"] != 1 || !v["sets"].is_object() {
            return Err(Error::unavailable(
                "the state file is not one this tool writes",
            ));
        }
        simplify_targets(&mut v);
        Ok(v)
    }

    fn save(&self, state: &Value) -> Result<(), Error> {
        let d = self
            .data_folder(true)?
            .ok_or_else(|| Error::internal("the data folder was not made"))?;
        let tmp = format!(".{STATE}.{}.tmp", target::random_hex()?);
        let bytes = serde_json::to_vec(state).map_err(|e| Error::internal(e.to_string()))?;
        let r = (|| -> std::io::Result<()> {
            let f = target::write_private_temp(&d, Path::new(&tmp), &bytes)?;
            target::rename_temp(&f, &d, Path::new(&tmp), Path::new(STATE))?;
            target::sync_dir(&d)
        })();
        r.map_err(|e| {
            let _ = d.remove_file(&tmp);
            Error::unavailable(format!("saving the state file: {e}"))
        })
    }

    fn put(&self, label: &str, bytes: &[u8]) -> Result<String, Error> {
        self.put_pieces(&format!("{LABEL}{label}"), bytes, &mut Vec::new())
    }

    fn put_pieces(
        &self,
        label: &str,
        bytes: &[u8],
        ids: &mut Vec<String>,
    ) -> Result<String, Error> {
        let start = ids.len();
        let (first, rest) = bytes.split_at(bytes.len().min(MAX_PIECE));
        ids.push(self.put_piece(label, first)?);
        for piece in rest.chunks(MAX_PIECE) {
            ids.push(self.put_piece(label, piece)?);
        }
        Ok(ids[start..].join(" "))
    }

    fn put_piece(&self, label: &str, bytes: &[u8]) -> Result<String, Error> {
        let v = self.vault.vault(
            "backup.put",
            fields(json!({"label": label, "data": pluxy_program::base64(bytes)})),
        )?;
        v["backup"]
            .as_str()
            .map(String::from)
            .ok_or_else(|| Error::internal("the vault gave no backup ID"))
    }

    fn put_image(&self, label: &str, image: Option<&[u8]>) -> Result<Option<String>, Error> {
        image.map(|b| self.put(label, b)).transpose()
    }

    fn get(&self, backup: &Value) -> Result<Option<Vec<u8>>, Error> {
        let Some(ids) = backup.as_str() else {
            return Ok(None);
        };
        let pieces: Vec<Vec<u8>> = ids
            .split(' ')
            .map(|id| self.get_piece(id))
            .collect::<Result<_, _>>()?;
        Ok(Some(pieces.concat()))
    }

    fn get_piece(&self, id: &str) -> Result<Vec<u8>, Error> {
        let v = self
            .vault
            .vault("backup.get", fields(json!({"backup": id})))?;
        let data = v["data"]
            .as_str()
            .ok_or_else(|| Error::internal("the vault gave a backup without its bytes"))?;
        b64::decode(data)
            .ok_or_else(|| Error::internal("the vault gave a backup that is not base64"))
    }

    fn sweep(&self, state: &Value) {
        let mut keep = Vec::new();
        for rec in state["sets"].as_object().into_iter().flat_map(Map::values) {
            for t in rec["targets"].as_array().into_iter().flatten() {
                keep.extend([t["original"].clone(), t["applied"].clone()]);
            }
            keep.extend(renew::prior_backups(rec));
        }
        for k in state["kept"].as_array().into_iter().flatten() {
            keep.extend([k["original"].clone(), k["written"].clone()]);
        }
        for j in state["open"].as_array().into_iter().flatten() {
            keep.extend(j["backups"].as_array().into_iter().flatten().cloned());
        }
        for b in state["backups"].as_array().into_iter().flatten() {
            for f in b["files"].as_array().into_iter().flatten() {
                keep.push(f["backup"].clone());
            }
        }
        let keep: Vec<&str> = keep
            .iter()
            .filter_map(Value::as_str)
            .flat_map(|ids| ids.split(' '))
            .collect();
        let Ok(list) = self.vault.vault("backup.list", Map::new()) else {
            return;
        };
        for b in list["backups"].as_array().into_iter().flatten() {
            let ours = b["label"]
                .as_str()
                .is_some_and(|l| l.starts_with(LABEL) || l.starts_with(backups::MANUAL));
            if ours && !b["backup"].as_str().is_some_and(|id| keep.contains(&id)) {
                let _ = self
                    .vault
                    .vault("backup.delete", fields(json!({"backup": b["backup"]})));
            }
        }
    }

    pub fn preview(
        &self,
        set: &str,
        selections: &[Selection],
        merge: &dyn Merge,
    ) -> Result<Value, Error> {
        check_set(set)?;
        if selections.is_empty() || selections.len() > MAX_TARGETS {
            return Err(Error::invalid_request(format!(
                "an operation has 1 to {MAX_TARGETS} targets"
            )));
        }
        let pins = selections
            .iter()
            .map(|s| Target::resolve(s).map(|t| t.pin))
            .collect::<Result<Vec<_>, _>>()?;
        distinct(&pins)?;
        let state = self.load()?;
        let rec = &state["sets"][set];
        let applied = !rec.is_null() && matches(rec, &pins);
        let edited: Vec<bool> = pins
            .iter()
            .enumerate()
            .map(|(i, p)| applied && json!(p.sha256) != rec["targets"][i]["applied_sha256"])
            .collect();
        Ok(json!({
            "set": set,
            "targets": pins.iter().map(Pin::to_json).collect::<Vec<_>>(),
            "applied": applied,
            "can_undo": leaves_writes(&state, set, &pins),
            "settings_left": !applied && self.settings_left(&state, set, &pins, merge)?,
            "edited": edited,
        }))
    }

    fn settings_left(
        &self,
        state: &Value,
        set: &str,
        pins: &[Pin],
        merge: &dyn Merge,
    ) -> Result<bool, Error> {
        for (i, pin) in pins.iter().enumerate() {
            if writes_left_at(state, set, pin).next().is_none() {
                continue;
            }
            for c in self.open(set, std::slice::from_ref(pin))? {
                let without = self.without_kept_writes(state, merge, i, &c);
                if without.map_or(true, |(now, _)| now != c.before) {
                    return Ok(true);
                }
            }
        }
        Ok(false)
    }

    pub fn apply(
        &self,
        set: &str,
        pins: &[Pin],
        image: &Image<'_>,
        merge: &dyn Merge,
        written: &mut dyn FnMut(usize),
    ) -> Result<Value, Error> {
        let part = Part {
            set,
            pins,
            image,
            merge,
        };
        self.apply_all(&[part], written)
    }

    pub fn apply_all(
        &self,
        parts: &[Part<'_>],
        written: &mut dyn FnMut(usize),
    ) -> Result<Value, Error> {
        let mut state = self.load()?;
        let pins: Vec<Pin> = parts.iter().flat_map(|p| p.pins).cloned().collect();
        check_pins(&pins)?;
        let opened = parts
            .iter()
            .map(|p| self.open(p.set, p.pins))
            .collect::<Result<Vec<_>, _>>()?;
        if self.vault.renewal() == Some(Renewal::Plan) {
            return self.plan(&state, parts, opened);
        }
        let renewing = self.vault.renewal() == Some(Renewal::Renew);
        let mut images = Vec::new();
        for (part, changes) in parts.iter().zip(opened) {
            images.push((part.set, self.images(&mut state, part, changes)?));
        }
        let (mut records, mut changes, mut settled) = (Vec::new(), Vec::new(), Vec::new());
        for (set, images) in images {
            let changed = images.iter().any(|(_, _, c)| c.after != c.before);
            let owed = images
                .iter()
                .any(|(_, _, c)| kept_at(&state, set, &c.target.pin).next().is_some());
            let rec = &state["sets"][set];
            if !changed && !owed {
                if renewing && !rec["prior"].is_null() {
                    records.push((set, Some(renew::without_prior(rec))));
                }
                settled.extend(images.into_iter().map(|(_, _, c)| c));
                continue;
            }
            let prior = if renewing {
                match self.prior(rec, &images) {
                    Ok(p) => p,
                    Err(e) => {
                        self.sweep(&state);
                        return Err(e);
                    }
                }
            } else {
                Value::Null
            };
            let mut targets = Vec::new();
            for (original, mode, c) in images {
                targets.push(self.store_target(&state, &c, original.as_deref(), mode.as_ref())?);
                if c.after != c.before {
                    changes.push(c);
                } else {
                    settled.push(c);
                }
            }
            let mut rec = json!({"targets": targets});
            if !prior.is_null() {
                rec["prior"] = prior;
            }
            records.push((set, Some(rec)));
        }
        let changed = match records.first() {
            Some((set, _)) => self
                .run("apply", set, changes, &settled, &records, written)
                .map_err(|f| {
                    let taken_out = !f.kept_at.is_empty() && self.take_out(parts).is_ok();
                    f.told(if taken_out { TAKEN_OUT } else { CONNECT_AGAIN })
                })?,
            None => Vec::new(),
        };
        let outcome = if changed.is_empty() {
            "unchanged"
        } else {
            "applied"
        };
        Ok(json!({"outcome": outcome, "changed": changed}))
    }

    fn store_target(
        &self,
        state: &Value,
        c: &Change,
        original: Option<&[u8]>,
        mode: Option<&Mode>,
    ) -> Result<Value, Error> {
        let put = || {
            Ok(record(
                &c.target.pin,
                self.put_image("original", original)?,
                mode,
                self.put_image("applied", c.after.as_deref())?,
                sha256_of(c.after.as_deref()),
            ))
        };
        put().inspect_err(|_| self.sweep(state))
    }

    pub fn migrate(
        &self,
        old: &[Pin],
        next: &Part<'_>,
        written: &mut dyn FnMut(usize),
    ) -> Result<Value, Error> {
        let Part {
            set,
            pins,
            image,
            merge,
        } = *next;
        let state = self.load()?;
        let rec = &state["sets"][set];
        if !matches(rec, old) {
            return Err(Error::invalid_request(format!(
                "{set} is not applied to these targets"
            )));
        }
        let mut combined = old.to_vec();
        combined.extend(pins.iter().filter(|p| !old.contains(p)).cloned());
        check_pins(&combined)?;
        let mut retired = self.open(set, old)?;
        self.prepare_undo(&state, rec, &mut retired, Some(merge))?;
        let mut images = Vec::new();
        for (i, mut c) in self.open(set, pins)?.into_iter().enumerate() {
            let (original, mode) = match retired.iter().position(|r| r.target.pin == c.target.pin) {
                Some(at) => {
                    let shared = retired.remove(at);
                    (shared.after, shared.after_mode)
                }
                None => self.without_kept_writes(&state, merge, i, &c)?,
            };
            c.after = image(i, &c.target.pin, original.as_deref())?;
            images.push((original, mode, c));
        }
        let mut targets = Vec::new();
        let mut changes = Vec::new();
        for (original, mode, c) in images {
            targets.push(self.store_target(&state, &c, original.as_deref(), mode.as_ref())?);
            changes.push(c);
        }
        changes.extend(retired);
        let mut record = json!({"targets": targets});
        if self.vault.renewal() == Some(Renewal::Renew) {
            let files: Vec<_> = targets
                .iter()
                .map(|t| json!({"before": t["original"], "mode": t["original_mode"]}))
                .collect();
            record["prior"] = json!({"record": null, "files": files});
        }
        let (changes, settled): (Vec<_>, Vec<_>) =
            changes.into_iter().partition(|c| c.after != c.before);
        let changed = self
            .run(
                "migrate",
                set,
                changes,
                &settled,
                &[(set, Some(record))],
                written,
            )
            .map_err(|f| f.told(TRY_AGAIN))?;
        Ok(json!({"outcome": "applied", "changed": changed}))
    }

    fn take_out(&self, parts: &[Part<'_>]) -> Result<(), Error> {
        let state = self.load()?;
        for part in parts {
            let mut changes = Vec::new();
            for (i, pin) in part.pins.iter().enumerate() {
                if !writes_left_at(&state, part.set, pin).any(|k| k["why"] == CONFLICT) {
                    continue;
                }
                let now = Target::place(pin)?.pin;
                for mut c in self.open(part.set, &[now])? {
                    (c.after, c.after_mode) =
                        self.without_kept_writes(&state, part.merge, i, &c)?;
                    changes.push(c);
                }
            }
            self.run(TAKE_OUT, part.set, changes, &[], &[], &mut |_| {})
                .map_err(|f| f.error)?;
        }
        Ok(())
    }

    fn without_kept_writes(
        &self,
        state: &Value,
        merge: &dyn Merge,
        i: usize,
        c: &Change,
    ) -> Result<(Bytes, Option<Mode>), Error> {
        let (mut image, mut mode) = (c.before.clone(), c.mode.clone());
        for k in writes_left_at(state, &c.set, &c.target.pin).rev() {
            let backups = self
                .get(&k["original"])
                .and_then(|o| Ok((o, self.get(&k["written"])?)));
            let (original, written) = match backups {
                Ok(b) => b,
                Err(e) if e.code == "not_found" => continue,
                Err(e) => return Err(e),
            };
            image = c.merged(
                merge,
                i,
                original.as_deref(),
                written.as_deref(),
                image.as_deref(),
            )?;
            mode = Mode::from_json(&k["original_mode"]);
        }
        Ok((image, mode))
    }

    fn images(
        &self,
        state: &mut Value,
        part: &Part<'_>,
        changes: Vec<Change>,
    ) -> Result<Vec<Imaged>, Error> {
        let Part {
            set,
            pins,
            image,
            merge,
        } = *part;
        let mut rec = state["sets"][set].clone();
        if !rec.is_null() && !matches(&rec, pins) {
            if !stale(&rec) {
                return Err(Error::invalid_request(format!(
                    "{set} is applied to other targets; clear or restore it first"
                )));
            }
            for t in rec["targets"].as_array().into_iter().flatten() {
                let k = kept(
                    set,
                    t,
                    &t["original"],
                    &t["original_mode"],
                    &t["applied"],
                    "retargeted",
                );
                remember_kept(state, k);
            }
            set_record(state, set, None);
            self.save(state)?;
            rec = Value::Null;
        }
        let mut out = Vec::new();
        for (i, c) in changes.into_iter().enumerate() {
            let after = image(i, &c.target.pin, c.before.as_deref())?;
            let (now, mode) = self.without_kept_writes(state, merge, i, &c)?;
            let (original, original_mode) = if rec.is_null() {
                (now, mode)
            } else {
                let t = &rec["targets"][i];
                let o = merge.merge(
                    i,
                    self.get(&t["original"])?.as_deref(),
                    self.get(&t["applied"])?.as_deref(),
                    now.as_deref(),
                )?;
                (o, Mode::from_json(&t["original_mode"]))
            };
            out.push((original, original_mode, Change { after, ..c }));
        }
        Ok(out)
    }

    pub fn adopt(&self, set: &str, input: &Value) -> Result<Value, Error> {
        let bad = |what: &str| Error::invalid_request(format!("adopt: {what}"));
        let pins = input["targets"]
            .as_array()
            .ok_or_else(|| bad("targets is a list of previewed targets"))?
            .iter()
            .map(Pin::from_json)
            .collect::<Result<Vec<_>, _>>()?;
        let carried = input["carried"]
            .as_array()
            .filter(|c| c.len() == pins.len())
            .ok_or_else(|| bad("carried holds one entry for each target"))?;
        let decode = |v: &Value| -> Result<Option<Vec<u8>>, Error> {
            match v.as_str() {
                None if v.is_null() => Ok(None),
                None => Err(bad("a file's bytes are base64 text or null")),
                Some(s) => b64::decode(s)
                    .map(Some)
                    .ok_or_else(|| bad("a file's bytes are not base64")),
            }
        };
        let mut changes = self.open(set, &pins)?;
        let mut state = self.load()?;
        let rec = &state["sets"][set];
        if !rec.is_null() {
            return if matches(rec, &pins) {
                Ok(json!({"outcome": "kept"}))
            } else {
                Err(bad(&format!("{set} is applied to other targets")))
            };
        }
        for (c, kept) in changes.iter_mut().zip(carried) {
            if !kept.is_null() {
                c.before = decode(&kept["original"])?;
                c.mode = Mode::from_json(&kept["original_mode"]);
                c.after = decode(&kept["applied"])?;
            }
        }
        let mut targets = Vec::new();
        for c in changes {
            targets.push(self.store_target(&state, &c, c.before.as_deref(), c.mode.as_ref())?);
        }
        set_record(&mut state, set, Some(json!({"targets": targets})));
        if let Err(e) = self.save(&state) {
            if let Ok(before) = self.load() {
                self.sweep(&before);
            }
            return Err(e);
        }
        self.sweep(&state);
        Ok(json!({"outcome": "adopted"}))
    }

    pub fn clear(
        &self,
        set: &str,
        pins: &[Pin],
        merge: &dyn Merge,
        written: &mut dyn FnMut(usize),
    ) -> Result<Value, Error> {
        self.undo("clear", set, pins, Some(merge), written)
            .map(|changed| json!({"outcome": "cleared", "changed": changed}))
    }

    pub fn restore(
        &self,
        set: &str,
        pins: &[Pin],
        written: &mut dyn FnMut(usize),
    ) -> Result<Value, Error> {
        self.undo("restore", set, pins, None, written)
            .map(|changed| json!({"outcome": "restored", "changed": changed}))
    }

    pub fn can_undo(&self, set: &str, pins: &[Pin]) -> Result<bool, Error> {
        Ok(leaves_writes(&self.load()?, set, pins))
    }

    fn prepare_undo(
        &self,
        state: &Value,
        rec: &Value,
        changes: &mut [Change],
        merge: Option<&dyn Merge>,
    ) -> Result<(), Error> {
        for (i, c) in changes.iter_mut().enumerate() {
            let t = &rec["targets"][i];
            let original = self.get(&t["original"])?;
            c.after_mode = Mode::from_json(&t["original_mode"]);
            c.after = match merge {
                Some(m) => c.merged(
                    m,
                    i,
                    original.as_deref(),
                    self.get(&t["applied"])?.as_deref(),
                    self.without_kept_writes(state, m, i, c)?.0.as_deref(),
                )?,
                None => original,
            };
        }
        Ok(())
    }

    fn undo(
        &self,
        op: &str,
        set: &str,
        pins: &[Pin],
        merge: Option<&dyn Merge>,
        written: &mut dyn FnMut(usize),
    ) -> Result<Vec<Value>, Error> {
        let state = self.load()?;
        let rec = state["sets"][set].clone();
        let mut changes = self.open(set, pins)?;
        if self.vault.renewal() == Some(Renewal::Undo) {
            return match merge {
                Some(m) if matches(&rec, pins) => self.undo_renewal(set, &rec, changes, m, written),
                _ => Ok(Vec::new()),
            };
        }
        if !rec.is_null() && matches(&rec, pins) {
            self.prepare_undo(&state, &rec, &mut changes, merge)?;
            return self
                .run(op, set, changes, &[], &[(set, None)], written)
                .map_err(|f| f.told(TRY_AGAIN));
        }
        if !leaves_writes(&state, set, pins) {
            return Err(Error::invalid_request(format!(
                "{set} is not applied to these targets"
            )));
        }
        for (i, c) in changes.iter_mut().enumerate() {
            let Some(k) = kept_at(&state, set, &c.target.pin).next() else {
                continue;
            };
            (c.after, c.after_mode) = match merge {
                Some(m) => self.without_kept_writes(&state, m, i, c)?,
                None => (
                    self.get(&k["original"])?,
                    Mode::from_json(&k["original_mode"]),
                ),
            };
        }
        self.run(op, set, changes, &[], &[], written)
            .map_err(|f| f.told(TRY_AGAIN))
    }

    fn open(&self, set: &str, pins: &[Pin]) -> Result<Vec<Change>, Error> {
        check_set(set)?;
        check_pins(pins)?;
        pins.iter()
            .map(|p| {
                let target = Target::open(p)?;
                let (_, before) = target.read_now()?;
                let mode = target.mode_now()?;
                Ok(Change {
                    set: set.to_string(),
                    target,
                    before: before.clone(),
                    mode,
                    after: before,
                    after_mode: None,
                })
            })
            .collect()
    }

    fn run(
        &self,
        op: &str,
        set: &str,
        changes: Vec<Change>,
        settled: &[Change],
        records: &[(&str, Option<Value>)],
        written: &mut dyn FnMut(usize),
    ) -> Result<Vec<Value>, Failure> {
        let covered: Vec<Value> = changes.iter().map(|c| json!(c.target.pin.target)).collect();
        let changes: Vec<Change> = changes
            .into_iter()
            .filter(|c| c.after != c.before)
            .collect();
        let changed: Vec<Value> = changes.iter().map(|c| json!(c.target.pin.target)).collect();
        let mut state = self.load()?;
        if changes.is_empty() {
            for (set, rec) in records {
                record_set(&mut state, set, rec.clone());
            }
            settle_kept(&mut state, op, set, &covered);
            self.save(&state)?;
            self.sweep(&state);
            return Ok(changed);
        }
        let begun = self.begin(op, set, &changes, settled, records);
        let (intent, journal) = match begun {
            Ok(b) => b,
            Err(e) => {
                self.sweep(&state);
                return Err(e.into());
            }
        };
        let mut done: Vec<(usize, Option<Id>)> = Vec::new();
        let mut failure = None;
        for (i, c) in changes.iter().enumerate() {
            let from = sha256_of(c.before.as_deref());
            match c.target.replace(
                Some(c.target.pin.file_id),
                &from,
                c.after.as_deref(),
                c.after_mode.as_ref(),
                match op {
                    "migrate" if c.after_mode.is_some() => WriteMode::Restore,
                    "apply" | "migrate" => WriteMode::OwnerOnly,
                    "clear" | "restore" => WriteMode::Restore,
                    TAKE_OUT => WriteMode::TakeOut,
                    _ => WriteMode::Keep,
                },
            ) {
                Ok(id) => {
                    done.push((i, id));
                    written(i);
                }
                Err(f) => {
                    if let Some(id) = f.written {
                        done.push((i, id));
                    }
                    failure = Some((c.target.pin.target.clone(), f.error));
                    break;
                }
            }
        }
        if failure.is_none() {
            let wrote = done.iter().map(|(i, id)| (&changes[*i], *id));
            let kept = settled.iter().map(|c| (c, c.target.pin.file_id));
            for (c, id) in wrote.chain(kept) {
                let ok = c.target.check_place().is_ok()
                    && c.target.read_now().is_ok_and(|(now, b)| {
                        now == id && sha256_of(b.as_deref()) == sha256_of(c.after.as_deref())
                    });
                if !ok {
                    failure = Some((
                        c.target.pin.target.clone(),
                        Error::invalid_request(
                            "another program changed it before the operation ended",
                        ),
                    ));
                    break;
                }
            }
        }
        if failure.is_none() {
            finish(&mut state, &intent, &journal);
            settle_kept(&mut state, op, set, &covered);
            if let Err(e) = self.save(&state) {
                failure = Some((self.data.join(STATE), e));
            }
        }
        if let Some((at, e)) = failure {
            return Err(self.roll_back(&journal, &intent, &changes, &done, &at, e));
        }
        let _ = self
            .vault
            .vault("journal.commit", fields(json!({"journal": journal})));
        self.sweep(&state);
        Ok(changed)
    }

    fn begin(
        &self,
        op: &str,
        set: &str,
        changes: &[Change],
        settled: &[Change],
        records: &[(&str, Option<Value>)],
    ) -> Result<(Value, Value), Error> {
        let mut files = Vec::new();
        for c in changes {
            let mut file = json!({
                "pin": c.target.pin.to_json(),
                "before": sha256_of(c.before.as_deref()),
                "after": sha256_of(c.after.as_deref()),
                "mode": c.mode.as_ref().map(Mode::to_json),
                "backup": self.put_image("before", c.before.as_deref())?,
                "intended": self.put_image("intended", c.after.as_deref())?,
            });
            if c.set != set {
                file["set"] = json!(c.set);
            }
            files.push(file);
        }
        let mut intent = json!({"kind": KIND, "op": op, "set": set, "files": files});
        if !settled.is_empty() {
            intent["settled"] = settled.iter().map(|c| c.target.pin.to_json()).collect();
        }
        for (of, rec) in records {
            if *of == set {
                intent["record"] = json!(rec);
            } else {
                remember_all(&mut intent, "also", json!({"set": of, "record": rec}));
            }
        }
        if intent.to_string().len() > 16 << 10 {
            return Err(Error::invalid_request(
                "the operation names too much for one journal",
            ));
        }
        let journal = self
            .vault
            .vault("journal.begin", fields(json!({"intent": intent})))?["journal"]
            .clone();
        Ok((intent, journal))
    }

    fn undo_migration_edit(&self, intent: &Value, file: &Value, target: &Target) -> Option<()> {
        if intent["op"] != "migrate" || file["intended"].is_null() {
            return None;
        }
        let merge = self.migration_merge?;
        let index = intent["record"]["targets"]
            .as_array()?
            .iter()
            .position(|t| t["target"] == file["pin"]["target"])?;
        target.check_place().ok()?;
        let (id, now) = target.read_now().ok()?;
        let before = self.get(&file["backup"]).ok()?;
        let written = self.get(&file["intended"]).ok()?;
        let merged = merge
            .merge(index, before.as_deref(), written.as_deref(), now.as_deref())
            .ok()?;
        if merged != now {
            target
                .replace(
                    Some(id),
                    &sha256_of(now.as_deref()),
                    merged.as_deref(),
                    Mode::from_json(&file["mode"]).as_ref(),
                    WriteMode::TakeOut,
                )
                .ok()?;
        }
        Some(())
    }

    fn roll_back(
        &self,
        journal: &Value,
        intent: &Value,
        changes: &[Change],
        done: &[(usize, Option<Id>)],
        at: &Path,
        e: Error,
    ) -> Failure {
        let (mut kept_at, mut failed) = (Vec::new(), Vec::new());
        let mut state = self.load().ok();
        for (i, id) in done.iter().rev() {
            let c = &changes[*i];
            let f = &intent["files"][*i];
            let after = sha256_of(c.after.as_deref());
            let ours = c.target.check_place().is_ok()
                && c.target
                    .read_now()
                    .is_ok_and(|(now, b)| now == *id && sha256_of(b.as_deref()) == after);
            if !ours {
                if self.undo_migration_edit(intent, f, &c.target).is_some() {
                    continue;
                }
                kept_at.push(c.target.pin.target.display().to_string());
                if let Some(state) = state.as_mut() {
                    let k = kept(
                        &c.set,
                        &place(&c.target.pin),
                        &f["backup"],
                        &f["mode"],
                        &f["intended"],
                        CONFLICT,
                    );
                    remember_kept(state, k);
                }
            } else if let Err(f) = c.target.replace(
                Some(*id),
                &after,
                c.before.as_deref(),
                c.mode.as_ref(),
                WriteMode::Exact,
            ) {
                failed.push(format!(
                    "{}: {}",
                    c.target.pin.target.display(),
                    f.error.message
                ));
            }
        }
        if !failed.is_empty() {
            if let Some(state) = state.as_mut() {
                let backups: Vec<Value> = intent["files"]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .flat_map(|f| [f["backup"].clone(), f["intended"].clone()])
                    .collect();
                remember_all(
                    state,
                    "open",
                    json!({"journal": journal, "backups": backups}),
                );
            }
        }
        if let Some(state) = &state {
            let _ = self.save(state);
        }
        let mut msg = format!("writing {} failed ({}); ", at.display(), e.message);
        if failed.is_empty() {
            let _ = self.vault.vault(
                "journal.end",
                fields(json!({"journal": journal, "outcome": "rolled_back"})),
            );
            msg.push_str("this change was rolled back");
        } else {
            msg.push_str(&format!(
                "putting back what was written failed too ({}); the tool's next start reconciles it",
                failed.join("; ")
            ));
            kept_at.clear();
        }
        if let Some(state) = &state {
            self.sweep(state);
        }
        Failure {
            error: Error::new(&e.code, msg),
            kept_at,
        }
    }

    pub fn reconcile(&self, journals: &[Value]) -> Result<Vec<Value>, Error> {
        let mut reports = Vec::new();
        for j in journals {
            let id = j["id"].clone();
            let mut intent = j["intent"].clone();
            simplify_targets(&mut intent);
            let intent = &intent;
            if intent["kind"] != KIND {
                return Err(Error::internal(format!(
                    "journal {id} is not one this tool began"
                )));
            }
            let set = intent["set"].as_str().unwrap_or_default();
            let mut state = self.load()?;
            if intent.get("folder").is_some() {
                let (outcome, restored, conflicts) = self.reconcile_folder(intent)?;
                let report = json!({"journal": id, "op": intent["op"], "set": set,
                    "outcome": outcome, "restored": restored, "conflicts": conflicts});
                self.end_reconciled(&mut state, &id, outcome, report.clone())?;
                reports.push(report);
                continue;
            }
            let (mut restored, mut conflicts) = (Vec::new(), Vec::new());
            let committed = state["committed"]
                .as_array()
                .is_some_and(|a| a.contains(&id));
            let files = intent["files"]
                .as_array()
                .map(Vec::as_slice)
                .unwrap_or_default();
            let mut now = Vec::new();
            for f in files {
                let pin = Pin::from_json(&f["pin"])?;
                let t = Target::pinned(&pin).ok();
                let _ = match &t {
                    Some(t) => t.remove_temps(),
                    None => Target::remove_temps_of(&pin),
                };
                now.push((pin, t));
            }
            let as_read = |p: &Value| {
                Pin::from_json(p)
                    .and_then(|pin| Ok(Target::pinned(&pin)?.pin.sha256 == pin.sha256))
                    .unwrap_or(false)
            };
            let settled = intent["settled"]
                .as_array()
                .map(Vec::as_slice)
                .unwrap_or_default();
            let finished = committed
                || now.iter().zip(files).all(|((_, t), f)| {
                    t.as_ref()
                        .is_some_and(|t| json!(t.pin.sha256) == f["after"])
                }) && settled.iter().all(as_read)
                    && unpinned_targets_match(intent, files, settled);
            let outcome = if finished {
                if !committed {
                    finish(&mut state, intent, &id);
                }
                "committed"
            } else {
                for ((pin, t), f) in now.iter().zip(files) {
                    let at = json!(pin.target);
                    let mut keep = || {
                        let k = kept(
                            set_of(f, intent),
                            &place(pin),
                            &f["backup"],
                            &f["mode"],
                            &f["intended"],
                            CONFLICT,
                        );
                        remember_kept(&mut state, k);
                        conflicts.push(at.clone());
                    };
                    let Some(t) = t else {
                        keep();
                        continue;
                    };
                    let sha = json!(t.pin.sha256);
                    let not_replaced = intent["op"] == "migrate" && pin.file_id == t.pin.file_id;
                    if sha == f["before"] || not_replaced {
                        continue;
                    }
                    if sha != f["after"] {
                        if self.undo_migration_edit(intent, f, t).is_some() {
                            restored.push(at);
                        } else {
                            keep();
                        }
                        continue;
                    }
                    let before = match self.get(&f["backup"]) {
                        Ok(b) => b,
                        Err(e) if e.code == "not_found" => {
                            keep();
                            continue;
                        }
                        Err(e) => return Err(e),
                    };
                    let mode = Mode::from_json(&f["mode"]);
                    t.replace(
                        None,
                        &t.pin.sha256,
                        before.as_deref(),
                        mode.as_ref(),
                        WriteMode::Exact,
                    )
                    .map_err(|f| f.error)?;
                    restored.push(at);
                }
                "rolled_back"
            };
            let report = json!({"journal": id, "op": intent["op"], "set": set,
                "outcome": outcome, "restored": restored, "conflicts": conflicts});
            self.end_reconciled(&mut state, &id, outcome, report.clone())?;
            reports.push(report);
        }
        Ok(reports)
    }

    fn end_reconciled(
        &self,
        state: &mut Value,
        id: &Value,
        outcome: &str,
        report: Value,
    ) -> Result<(), Error> {
        for key in ["recovered", "open"] {
            if let Some(a) = state[key].as_array_mut() {
                a.retain(|r| r["journal"] != *id);
            }
        }
        remember(state, "recovered", report);
        self.save(state)?;
        self.vault.vault(
            "journal.end",
            fields(json!({"journal": id, "outcome": outcome})),
        )?;
        Ok(())
    }

    pub fn status(&self) -> Result<Value, Error> {
        let state = self.load()?;
        let mut sets = Map::new();
        for (name, rec) in state["sets"].as_object().into_iter().flatten() {
            let targets: Vec<Value> = rec["targets"]
                .as_array()
                .into_iter()
                .flatten()
                .map(|t| json!({"selected": t["selected"], "path": t["path"], "target": t["target"]}))
                .collect();
            sets.insert(name.clone(), json!({"targets": targets}));
        }
        let kept: Vec<Value> = state["kept"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|k| json!({"set": k["set"], "target": k["target"], "why": k["why"]}))
            .collect();
        Ok(json!({"sets": sets, "kept": kept, "recovered": state["recovered"]}))
    }
}

fn check_pins(pins: &[Pin]) -> Result<(), Error> {
    if pins.is_empty() || pins.len() > MAX_TARGETS {
        return Err(Error::invalid_request(format!(
            "an operation has 1 to {MAX_TARGETS} targets"
        )));
    }
    distinct(pins)
}

fn distinct(pins: &[Pin]) -> Result<(), Error> {
    let name = |p: &Pin| {
        p.target
            .file_name()
            .map(|n| n.to_string_lossy().to_lowercase())
    };
    let same = |p: &Pin, q: &Pin| {
        p.target == q.target
            || (p.file_id.is_some() && p.file_id == q.file_id)
            || (cfg!(not(target_os = "linux")) && p.parent_id == q.parent_id && name(p) == name(q))
    };
    for (i, p) in pins.iter().enumerate() {
        if pins[..i].iter().any(|q| same(p, q)) {
            return Err(Error::invalid_request(format!(
                "{} is named twice",
                p.target.display()
            )));
        }
    }
    Ok(())
}

fn set_of<'a>(file: &'a Value, intent: &'a Value) -> &'a str {
    file["set"]
        .as_str()
        .or(intent["set"].as_str())
        .unwrap_or_default()
}

fn recorded_sets(intent: &Value) -> impl Iterator<Item = &Value> {
    std::iter::once(intent).chain(intent["also"].as_array().into_iter().flatten())
}

fn unpinned_targets_match(intent: &Value, files: &[Value], settled: &[Value]) -> bool {
    if intent["op"] != "apply" {
        return true;
    }
    let pins = files.iter().map(|f| &f["pin"]).chain(settled);
    recorded_sets(intent)
        .flat_map(|r| r["record"]["targets"].as_array().into_iter().flatten())
        .filter(|t| !pins.clone().any(|p| p["target"] == t["target"]))
        .all(|t| {
            let Some(path) = t["target"].as_str() else {
                return false;
            };
            Target::resolve(&Selection::File(path.into())).is_ok_and(|now| {
                now.pin.target == Path::new(path) && json!(now.pin.sha256) == t["applied_sha256"]
            })
        })
}

fn finish(state: &mut Value, intent: &Value, journal: &Value) {
    for of in recorded_sets(intent) {
        if let Some(rec) = of.get("record") {
            let set = of["set"].as_str().unwrap_or_default();
            record_set(state, set, (!rec.is_null()).then(|| rec.clone()));
        }
    }
    let op = intent["op"].as_str().unwrap_or_default();
    for f in intent["files"].as_array().into_iter().flatten() {
        let target = f["pin"]["target"].clone();
        settle_kept(state, op, set_of(f, intent), &[target]);
    }
    remember(state, "committed", journal.clone());
}

fn leaves_writes(state: &Value, set: &str, pins: &[Pin]) -> bool {
    let rec = &state["sets"][set];
    !rec.is_null() && matches(rec, pins)
        || pins.iter().any(|p| kept_at(state, set, p).next().is_some())
}

fn record_set(state: &mut Value, set: &str, rec: Option<Value>) {
    if let Some(targets) = rec.as_ref().and_then(|r| r["targets"].as_array()) {
        let targets: Vec<Value> = targets.iter().map(|t| t["target"].clone()).collect();
        drop_kept(state, set, &targets);
    }
    set_record(state, set, rec);
}

fn settle_kept(state: &mut Value, op: &str, set: &str, targets: &[Value]) {
    match op {
        RESTORE_BACKUP => {}
        TAKE_OUT => mark_taken_out(state, set, targets),
        _ => drop_kept(state, set, targets),
    }
}

fn mark_taken_out(state: &mut Value, set: &str, targets: &[Value]) {
    for k in state["kept"].as_array_mut().into_iter().flatten() {
        if k["set"] == set && targets.contains(&k["target"]) {
            k["taken_out"] = json!(true);
        }
    }
}

fn drop_kept(state: &mut Value, set: &str, targets: &[Value]) {
    if let Some(a) = state["kept"].as_array_mut() {
        a.retain(|k| !(k["set"] == set && targets.contains(&k["target"])));
    }
}

fn remember_kept(state: &mut Value, k: Value) {
    if !state["kept"].as_array().is_some_and(|a| a.contains(&k)) {
        remember_all(state, "kept", k);
    }
}

fn set_record(state: &mut Value, set: &str, rec: Option<Value>) {
    let sets = state["sets"].as_object_mut();
    if let Some(sets) = sets {
        match rec {
            Some(r) => {
                sets.insert(set.to_string(), r);
            }
            None => {
                sets.remove(set);
            }
        }
    }
}

fn remember(state: &mut Value, key: &str, v: Value) {
    remember_all(state, key, v);
    let a = state[key].as_array_mut().expect("an array");
    let over = a.len().saturating_sub(KEEP);
    a.drain(..over);
}

fn remember_all(state: &mut Value, key: &str, v: Value) {
    if !state[key].is_array() {
        state[key] = json!([]);
    }
    state[key].as_array_mut().expect("an array").push(v);
}

#[cfg(unix)]
fn make_data_folder(data: &Path) -> std::io::Result<()> {
    use std::os::unix::fs::DirBuilderExt;
    std::fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(data)
}

#[cfg(windows)]
fn make_data_folder(data: &Path) -> std::io::Result<()> {
    if let Some(above) = data.parent() {
        std::fs::create_dir_all(above)?;
    }
    match pluxy_files::create_private_dir(data) {
        Err(e) if e.kind() == ErrorKind::AlreadyExists => Ok(()),
        r => r,
    }
}

#[cfg(unix)]
fn users_own(_data: &Path, m: &std::fs::Metadata) -> bool {
    use std::os::unix::fs::MetadataExt;
    m.uid() == unsafe { libc::geteuid() }
}

#[cfg(windows)]
fn users_own(data: &Path, _m: &std::fs::Metadata) -> bool {
    pluxy_files::others_may_write(data).is_ok_and(|others| !others)
}

#[cfg(unix)]
fn data_folder_id(_data: &Path, m: &std::fs::Metadata) -> std::io::Result<(u64, u64)> {
    use std::os::unix::fs::MetadataExt;
    Ok((m.dev(), m.ino()))
}

#[cfg(unix)]
fn opened_id(d: &Dir) -> std::io::Result<(u64, u64)> {
    use cap_std::fs::MetadataExt;
    let m = d.dir_metadata()?;
    Ok((m.dev(), m.ino()))
}

#[cfg(windows)]
fn data_folder_id(data: &Path, _m: &std::fs::Metadata) -> std::io::Result<pluxy_files::Id> {
    pluxy_files::id_of_path(data)
}

#[cfg(windows)]
fn opened_id(d: &Dir) -> std::io::Result<pluxy_files::Id> {
    pluxy_files::id_of(&d.try_clone()?.into_std_file())
}
