use crate::target::{
    changed, dir_id, io, open_dir, open_root, random_hex, sha256, sync_dir, Id, Pin, Selection,
    Target, MAX_FILE,
};
use crate::{check_set, fields, Transactions, KIND};
use cap_std::fs::Dir;
use pluxy_program::Error;
use serde_json::{json, Value};
use std::io::{ErrorKind, Read, Write};
use std::path::{Path, PathBuf};

const PUT: &str = "put-folder";
const REMOVE: &str = "remove-folder";
const ROLLED_BACK: &str = "rolled_back";
const COMMITTED: &str = "committed";

#[derive(Clone, Debug, PartialEq, Eq)]
struct Owned {
    folder: Id,
    marker: Id,
    sha256: String,
}

impl Owned {
    fn to_json(&self) -> Value {
        json!({"folder": self.folder.to_json(), "marker": self.marker.to_json(), "sha256": self.sha256})
    }

    fn from_json(v: &Value) -> Result<Option<Owned>, Error> {
        if v.is_null() {
            return Ok(None);
        }
        let bad =
            || Error::internal("a folder journal names an old copy this library did not write");
        Ok(Some(Owned {
            folder: Id::from_json(&v["folder"])?.ok_or_else(bad)?,
            marker: Id::from_json(&v["marker"])?.ok_or_else(bad)?,
            sha256: v["sha256"].as_str().ok_or_else(bad)?.to_string(),
        }))
    }
}

#[derive(Debug)]
pub struct Folder {
    dir: Dir,
    root: PathBuf,
    root_id: Id,
    name: String,
    marker: String,
    old: Option<Owned>,
}

fn plain(name: &str) -> Result<(), Error> {
    let ok = !name.is_empty()
        && name != "."
        && name != ".."
        && !name.contains(['/', '\\', '\0'])
        && (cfg!(not(windows)) || pluxy_files::windows_name_problem(name).is_none());
    if ok {
        Ok(())
    } else {
        Err(Error::invalid_request(format!(
            "{name:?} is not one plain name in a folder"
        )))
    }
}

fn entry(d: &Dir, name: &str) -> Result<Option<(bool, Id)>, Error> {
    match d.symlink_metadata(name) {
        Ok(m) => Ok(Some((
            m.is_dir() && !m.file_type().is_symlink(),
            Id::of(&m)?,
        ))),
        Err(e) if e.kind() == ErrorKind::NotFound => Ok(None),
        Err(e) => Err(io(name, e)),
    }
}

fn read_marker(d: &Dir, marker: &str) -> Result<Option<(Id, Vec<u8>)>, Error> {
    let m = match d.symlink_metadata(marker) {
        Ok(m) => m,
        Err(e) if e.kind() == ErrorKind::NotFound => return Ok(None),
        Err(e) => return Err(io(marker, e)),
    };
    if m.file_type().is_symlink() || !m.is_file() {
        return Ok(None);
    }
    let mut f = d.open(marker).map_err(|e| io(marker, e))?;
    let fm = f.metadata().map_err(|e| io(marker, e))?;
    if Id::of(&fm)? != Id::of(&m)? {
        return Ok(None);
    }
    let mut bytes = Vec::new();
    (&mut f)
        .take(MAX_FILE as u64 + 1)
        .read_to_end(&mut bytes)
        .map_err(|e| io(marker, e))?;
    Ok(Some((Id::of(&m)?, bytes)))
}

impl Folder {
    pub fn pinned(pin: &Pin) -> Result<Folder, Error> {
        let bad = || {
            Error::invalid_request(
                "a folder's pin selects its marker file, <folder>/<marker>, inside a root folder",
            )
        };
        let Selection::Root { path, .. } = &pin.selection else {
            return Err(bad());
        };
        let Some((name, marker)) = path.split_once('/') else {
            return Err(bad());
        };
        plain(name)?;
        plain(marker)?;
        let (Some(root), Some(root_id), Some(marker_id), Some(sha)) =
            (&pin.root, pin.root_id, pin.file_id, &pin.sha256)
        else {
            return Err(bad());
        };
        drop(Target::open(pin)?);
        let dir = open_dir(root)?;
        if dir_id(&dir, root)? != root_id {
            return Err(changed(&pin.target, "the root folder was replaced"));
        }
        let f = Folder {
            dir,
            root: root.clone(),
            root_id,
            name: name.to_string(),
            marker: marker.to_string(),
            old: Some(Owned {
                folder: pin.parent_id,
                marker: marker_id,
                sha256: sha.clone(),
            }),
        };
        f.check_place()?;
        Ok(f)
    }

    pub fn empty(root: &Path, name: &str, marker: &str) -> Result<Folder, Error> {
        plain(name)?;
        plain(marker)?;
        let (_, croot, dir, root_id) = open_root(root)?;
        let f = Folder {
            dir,
            root: croot,
            root_id,
            name: name.to_string(),
            marker: marker.to_string(),
            old: None,
        };
        f.check_place()?;
        Ok(f)
    }

    pub fn path(&self, name: &str) -> PathBuf {
        self.root.join(name)
    }

    pub fn name(&self) -> &str {
        &self.name
    }

    fn open_folder(&self, name: &str, id: Id) -> Result<Option<Dir>, Error> {
        match entry(&self.dir, name)? {
            Some((true, now)) if now == id => {}
            _ => return Ok(None),
        }
        let at = self.path(name);
        let d = self
            .dir
            .open_dir(name)
            .map_err(|e| io(&at.display().to_string(), e))?;
        Ok((dir_id(&d, &at)? == id).then_some(d))
    }

    fn holds_old(&self, name: &str) -> Result<bool, Error> {
        let Some(old) = &self.old else {
            return Ok(false);
        };
        let Some(d) = self.open_folder(name, old.folder)? else {
            return Ok(false);
        };
        Ok(read_marker(&d, &self.marker)?
            .is_some_and(|(id, bytes)| id == old.marker && sha256(&bytes) == old.sha256))
    }

    fn id_at(&self, name: &str) -> Option<Id> {
        entry(&self.dir, name).ok().flatten().map(|(_, id)| id)
    }

    fn check_place(&self) -> Result<(), Error> {
        let at = self.path(&self.name);
        match &self.old {
            Some(_) if self.holds_old(&self.name)? => Ok(()),
            Some(_) => Err(changed(
                &at,
                "another folder, or another copy, is there now",
            )),
            None => match entry(&self.dir, &self.name)? {
                None => Ok(()),
                Some(_) => Err(Error::invalid_request(format!(
                    "{} is there already",
                    at.display()
                ))),
            },
        }
    }

    fn rename(&self, from: &str, to: &str, id: Option<Id>) -> Result<(), Error> {
        let at = self.path(from);
        let fail = |e| io(&format!("renaming {} to {to}", at.display()), e);
        #[cfg(unix)]
        {
            if let Some(id) = id {
                if self.id_at(from) != Some(id) {
                    return Err(changed(&at, "another folder is there now"));
                }
            }
            self.dir.rename(from, &self.dir, to).map_err(fail)
        }
        #[cfg(windows)]
        {
            use cap_std::fs::OpenOptionsExt;
            use windows_sys::Win32::Storage::FileSystem::{
                DELETE, FILE_FLAG_BACKUP_SEMANTICS, FILE_FLAG_OPEN_REPARSE_POINT,
                FILE_READ_ATTRIBUTES, SYNCHRONIZE,
            };
            let mut options = cap_std::fs::OpenOptions::new();
            options
                .access_mode(DELETE | FILE_READ_ATTRIBUTES | SYNCHRONIZE)
                .custom_flags(FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT);
            let f = self.dir.open_with(from, &options).map_err(fail)?;
            if let Some(id) = id {
                let m = f.metadata().map_err(fail)?;
                if Id::of(&m)? != id {
                    return Err(changed(&at, "another folder is there now"));
                }
            }
            pluxy_files::rename_open(
                &f.into_std(),
                &crate::target::borrowed(&self.dir),
                std::ffi::OsStr::new(to),
            )
            .map_err(fail)
        }
    }

    fn put_back(&self, aside: &str, id: Id) -> Result<(), Error> {
        match entry(&self.dir, &self.name)? {
            None => self.rename(aside, &self.name, Some(id)),
            Some(_) => Err(Error::invalid_request(format!(
                "something else is under {} now",
                self.path(&self.name).display()
            ))),
        }
    }

    fn remove_tree(&self, name: &str, id: Id) -> Result<(), Error> {
        let at = self.path(name);
        let d = self
            .open_folder(name, id)?
            .ok_or_else(|| other_there(&at))?;
        d.remove_open_dir_all()
            .map_err(|e| io(&format!("removing {}", at.display()), e))
    }

    fn make_new(&self, new: &str) -> Result<Id, Error> {
        let at = self.path(new);
        #[cfg_attr(not(unix), allow(unused_mut))]
        let mut builder = cap_std::fs::DirBuilder::new();
        #[cfg(unix)]
        {
            use cap_std::fs::DirBuilderExt;
            builder.mode(0o755);
        }
        self.dir
            .create_dir_with(new, &builder)
            .map_err(|e| io(&format!("writing {}", at.display()), e))?;
        match entry(&self.dir, new)? {
            Some((true, id)) => Ok(id),
            _ => Err(changed(&at, "it was replaced while it was made")),
        }
    }

    fn fill_new(&self, new: &str, id: Id, files: &[(&str, &[u8])], sha: &str) -> Result<Id, Error> {
        let at = self.path(new);
        let fail = |e| io(&format!("writing {}", at.display()), e);
        let made = || changed(&at, "it was replaced while it was made");
        let d = self.open_folder(new, id)?.ok_or_else(made)?;
        let mut builder = cap_std::fs::DirBuilder::new();
        #[cfg(unix)]
        {
            use cap_std::fs::DirBuilderExt;
            builder.mode(0o755);
        }
        builder.recursive(true);
        let mut folders: Vec<PathBuf> = Vec::new();
        for (name, bytes) in files {
            let rel: PathBuf = name.split('/').collect();
            if let Some(parent) = rel.parent().filter(|p| !p.as_os_str().is_empty()) {
                d.create_dir_with(parent, &builder).map_err(fail)?;
                if !folders.iter().any(|f| f == parent) {
                    folders.push(parent.to_path_buf());
                }
            }
            let mut options = cap_std::fs::OpenOptions::new();
            options.write(true).create_new(true);
            #[cfg(unix)]
            {
                use cap_std::fs::OpenOptionsExt;
                options.mode(0o644);
            }
            let mut f = d.open_with(&rel, &options).map_err(fail)?;
            f.write_all(bytes)
                .and_then(|_| f.sync_all())
                .map_err(fail)?;
        }
        for folder in &folders {
            d.open_dir(folder)
                .and_then(|f| sync_dir(&f))
                .map_err(fail)?;
        }
        sync_dir(&d).map_err(fail)?;
        match read_marker(&d, &self.marker)? {
            Some((marker, bytes)) if sha256(&bytes) == sha => Ok(marker),
            _ => Err(made()),
        }
    }

    fn intent(&self, op: &str, set: &str, aside: &str, new: Option<(&str, Id)>) -> Value {
        json!({"kind": KIND, "op": op, "set": set, "folder": {
            "root": self.root,
            "root_id": self.root_id.to_json(),
            "name": self.name,
            "marker": self.marker,
            "old": self.old.as_ref().map(Owned::to_json),
            "aside": aside,
            "new": new.map(|n| n.0),
            "new_id": new.map(|n| n.1.to_json()),
        }})
    }
}

enum Moved {
    Back(Error),
    Stuck(Error),
    Stopped(Error),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Step {
    Checked,
    Moved,
    Written,
    Placed,
    Unmarked,
}

#[cfg(any(test, feature = "test-hooks"))]
type Hook = Box<dyn FnMut(Step) -> bool>;

#[cfg(any(test, feature = "test-hooks"))]
thread_local! {
    static HOOK: std::cell::RefCell<Option<Hook>> = const { std::cell::RefCell::new(None) };
}

#[cfg(any(test, feature = "test-hooks"))]
pub fn hook(hook: Option<Hook>) {
    HOOK.with(|h| *h.borrow_mut() = hook);
}

#[cfg(any(test, feature = "test-hooks"))]
fn stop(step: Step) -> bool {
    HOOK.with(|h| h.borrow_mut().as_mut().is_some_and(|f| f(step)))
}

#[cfg(not(any(test, feature = "test-hooks")))]
fn stop(_: Step) -> bool {
    false
}

fn stopped(step: Step) -> Error {
    Error::internal(format!("stopped at {step:?}"))
}

impl Transactions<'_> {
    pub fn put_folder(
        &self,
        set: &str,
        f: &Folder,
        files: &[(&str, &[u8])],
    ) -> Result<Folder, Error> {
        check_set(set)?;
        let marker_sha = files
            .iter()
            .find(|(n, _)| *n == f.marker)
            .map(|(_, b)| sha256(b))
            .ok_or_else(|| Error::internal("the new copy has no marker file"))?;
        let hex = random_hex()?;
        let aside = format!(".{}.pluxy-{hex}.old", f.name);
        let new = format!(".{}.pluxy-{hex}.new", f.name);
        f.check_place()?;
        let new_id = f.make_new(&new)?;
        let journal = match self.begin_folder(f.intent(PUT, set, &aside, Some((&new, new_id)))) {
            Ok(j) => j,
            Err(e) => {
                return Err(match f.remove_tree(&new, new_id) {
                    Ok(()) => e,
                    Err(c) => Error::new(
                        &e.code,
                        format!(
                            "{}; the empty folder made for the new copy, {}, could not be removed ({})",
                            e.message,
                            f.path(&new).display(),
                            c.message
                        ),
                    ),
                });
            }
        };
        let new_marker = match f.fill_new(&new, new_id, files, &marker_sha) {
            Ok(m) => m,
            Err(e) => return Err(self.undo_put(&journal, f, &new, new_id, None, e)),
        };
        if stop(Step::Written) {
            return Err(stopped(Step::Written));
        }
        if f.old.is_some() {
            if let Err(m) = self.move_aside(f, &aside) {
                return Err(match m {
                    Moved::Stopped(e) => e,
                    Moved::Back(e) => self.undo_put(&journal, f, &new, new_id, None, e),
                    Moved::Stuck(e) => match clean_new(f, &new, new_id) {
                        Ok(()) => e,
                        Err(c) => Error::new(&e.code, format!("{}; {}", e.message, c.message)),
                    },
                });
            }
        } else if stop(Step::Checked) {
            return Err(stopped(Step::Checked));
        }
        let placed = match entry(&f.dir, &f.name) {
            Ok(None) => f.rename(&new, &f.name, Some(new_id)),
            Ok(Some(_)) => Err(changed(
                &f.path(&f.name),
                "something was put under its name meanwhile",
            )),
            Err(e) => Err(e),
        };
        if let Err(e) = placed {
            let aside = f.old.as_ref().map(|_| aside.as_str());
            return Err(self.undo_put(&journal, f, &new, new_id, aside, e));
        }
        let _ = sync_dir(&f.dir);
        if stop(Step::Placed) {
            return Err(stopped(Step::Placed));
        }
        let at = f.path(&f.name);
        if f.open_folder(&f.name, new_id)?.is_none() {
            let e = changed(
                &at,
                "another folder was put under its name after the new copy was renamed in; it is left as it is",
            );
            if f.old.is_none() {
                self.end_folder(&journal, ROLLED_BACK);
                return Err(e);
            }
            return Err(Error::new(
                &e.code,
                format!(
                    "{}; the old copy stays at {}, and the tool's next start puts it back once nothing is under {}, or else names it in its report",
                    e.message,
                    f.path(&aside).display(),
                    at.display()
                ),
            ));
        }
        if let Some(old) = &f.old {
            let gone = match f.holds_old(&aside) {
                Ok(true) => f.remove_tree(&aside, old.folder),
                Ok(false) => Err(changed(
                    &f.path(&aside),
                    "it is not the old copy pinned now; it is left as it is",
                )),
                Err(e) => Err(e),
            };
            if let Err(e) = gone {
                return Err(Error::unavailable(format!(
                    "the new {} is in place, but its old copy, moved aside to {}, was not removed ({}); the tool's next start removes it if it is still the old copy pinned, or else names it in its report",
                    f.name,
                    f.path(&aside).display(),
                    e.message
                )));
            }
            let _ = sync_dir(&f.dir);
        }
        let dir = f
            .dir
            .try_clone()
            .map_err(|e| io(&f.root.display().to_string(), e))?;
        self.commit_folder(&journal);
        Ok(Folder {
            dir,
            root: f.root.clone(),
            root_id: f.root_id,
            name: f.name.clone(),
            marker: f.marker.clone(),
            old: Some(Owned {
                folder: new_id,
                marker: new_marker,
                sha256: marker_sha,
            }),
        })
    }

    fn undo_put(
        &self,
        journal: &Value,
        f: &Folder,
        new: &str,
        new_id: Id,
        aside: Option<&str>,
        e: Error,
    ) -> Error {
        let cleaned = clean_new(f, new, new_id);
        let back = match (aside, &f.old) {
            (Some(a), Some(old)) => f.put_back(a, old.folder).map_err(|b| (a, b)),
            _ => Ok(()),
        };
        let mut message = e.message.clone();
        if let Err(c) = &cleaned {
            message = format!("{message}; {}", c.message);
        }
        if let Err((a, b)) = &back {
            message = stuck(f, a, &Error::new(&e.code, message), b).message;
        }
        if cleaned.is_ok() && back.is_ok() {
            self.end_folder(journal, ROLLED_BACK);
            return e;
        }
        Error::new(&e.code, message)
    }

    pub fn remove_folder(&self, set: &str, f: &Folder) -> Result<(), Error> {
        check_set(set)?;
        let old = f
            .old
            .as_ref()
            .ok_or_else(|| Error::internal("only a pinned folder is removed"))?;
        let aside = format!(".{}.pluxy-{}.old", f.name, random_hex()?);
        f.check_place()?;
        let journal = self.begin_folder(f.intent(REMOVE, set, &aside, None))?;
        if let Err(m) = self.move_aside(f, &aside) {
            return Err(self.after_move(&journal, m));
        }
        let _ = sync_dir(&f.dir);
        let at = f.path(&aside);
        let unmarked = f.open_folder(&aside, old.folder).and_then(|d| {
            let d = d.ok_or_else(|| other_there(&at))?;
            match read_marker(&d, &f.marker)? {
                Some((id, bytes)) if id == old.marker && sha256(&bytes) == old.sha256 => {}
                _ => return Err(changed(&at, "its marker changed")),
            }
            d.remove_file(&f.marker)
                .map_err(|e| io(&format!("removing {}'s marker", at.display()), e))
        });
        if let Err(e) = unmarked {
            return Err(match f.put_back(&aside, old.folder) {
                Ok(()) => {
                    self.end_folder(&journal, ROLLED_BACK);
                    e
                }
                Err(b) => stuck(f, &aside, &e, &b),
            });
        }
        let _ = sync_dir(&f.dir);
        if stop(Step::Unmarked) {
            return Err(stopped(Step::Unmarked));
        }
        if let Err(e) = f.remove_tree(&aside, old.folder) {
            return Err(Error::unavailable(format!(
                "{} is no longer in use (its marker is gone), but its files, moved aside to {}, were not removed ({}); the tool's next start removes them if they are still that folder, or else names it in its report",
                f.path(&f.name).display(),
                at.display(),
                e.message
            )));
        }
        let _ = sync_dir(&f.dir);
        self.commit_folder(&journal);
        Ok(())
    }

    fn move_aside(&self, f: &Folder, aside: &str) -> Result<(), Moved> {
        let old = f.old.as_ref().expect("a pinned folder");
        if stop(Step::Checked) {
            return Err(Moved::Stopped(stopped(Step::Checked)));
        }
        f.rename(&f.name, aside, Some(old.folder))
            .map_err(Moved::Back)?;
        let moved = f.id_at(aside);
        if stop(Step::Moved) {
            return Err(Moved::Stopped(stopped(Step::Moved)));
        }
        if moved == Some(old.folder) && f.holds_old(aside).unwrap_or(false) {
            return Ok(());
        }
        let at = f.path(&f.name);
        let back = match moved {
            Some(id) => f.put_back(aside, id),
            None => Err(Error::unavailable(format!(
                "nothing is at {} now",
                f.path(aside).display()
            ))),
        };
        match back {
            Ok(()) => Err(Moved::Back(changed(
                &at,
                "another folder, or another copy, was there when it was moved; it is left as it was",
            ))),
            Err(b) => Err(Moved::Stuck(stuck(
                f,
                aside,
                &changed(&at, "another folder, or another copy, was there when it was moved"),
                &b,
            ))),
        }
    }

    fn after_move(&self, journal: &Value, m: Moved) -> Error {
        match m {
            Moved::Back(e) => {
                self.end_folder(journal, ROLLED_BACK);
                e
            }
            Moved::Stuck(e) | Moved::Stopped(e) => e,
        }
    }

    fn begin_folder(&self, intent: Value) -> Result<Value, Error> {
        if intent.to_string().len() > 16 << 10 {
            return Err(Error::invalid_request(
                "the operation names too much for one journal",
            ));
        }
        Ok(self
            .vault
            .vault("journal.begin", fields(json!({"intent": intent})))?["journal"]
            .clone())
    }

    fn end_folder(&self, journal: &Value, outcome: &str) {
        let _ = self.vault.vault(
            "journal.end",
            fields(json!({"journal": journal, "outcome": outcome})),
        );
    }

    fn commit_folder(&self, journal: &Value) {
        let _ = self
            .vault
            .vault("journal.commit", fields(json!({"journal": journal})));
    }

    pub(crate) fn reconcile_folder(
        &self,
        intent: &Value,
    ) -> Result<(&'static str, Vec<Value>, Vec<Value>), Error> {
        let fo = &intent["folder"];
        let s = |k: &str| {
            fo[k]
                .as_str()
                .map(String::from)
                .ok_or_else(|| Error::internal(format!("a folder journal without {k}")))
        };
        let root = PathBuf::from(s("root")?);
        let root_id = Id::from_json(&fo["root_id"])?
            .ok_or_else(|| Error::internal("a folder journal without root_id"))?;
        let (name, marker, aside) = (s("name")?, s("marker")?, s("aside")?);
        let new = fo["new"].as_str().map(String::from);
        let new_id = Id::from_json(&fo["new_id"])?;
        if new.is_some() != new_id.is_some() {
            return Err(Error::internal(
                "a folder journal names a new copy without its identity",
            ));
        }
        for n in [&name, &marker, &aside].into_iter().chain(new.as_ref()) {
            plain(n)?;
        }
        let old = Owned::from_json(&fo["old"])?;
        let at = |n: &str| json!(root.join(n));
        let opened = open_dir(&root).and_then(|d| {
            if dir_id(&d, &root)? == root_id {
                Ok(d)
            } else {
                Err(changed(&root, "the root folder was replaced"))
            }
        });
        let Ok(dir) = opened else {
            let left = std::iter::once(&aside).chain(new.as_ref());
            return Ok((ROLLED_BACK, Vec::new(), left.map(|n| at(n)).collect()));
        };
        let f = Folder {
            dir,
            root: root.clone(),
            root_id,
            name,
            marker,
            old,
        };
        let (mut restored, mut conflicts) = (Vec::new(), Vec::new());
        let old_id = f.old.as_ref().map(|o| o.folder);
        let back = |restored: &mut Vec<Value>, conflicts: &mut Vec<Value>| match f.id_at(&aside) {
            None => {}
            Some(id) if Some(id) == old_id => match f.put_back(&aside, id) {
                Ok(()) => restored.push(at(&f.name)),
                Err(_) => conflicts.push(at(&aside)),
            },
            Some(_) => conflicts.push(at(&aside)),
        };
        let outcome = if intent["op"] == PUT {
            let placed = new_id.is_some() && f.id_at(&f.name) == new_id;
            if let (Some(n), Some(id)) = (&new, new_id) {
                match f.id_at(n) {
                    None => {}
                    Some(now) if now == id && !placed => {
                        if f.remove_tree(n, id).is_err() {
                            conflicts.push(at(n));
                        }
                    }
                    Some(_) => conflicts.push(at(n)),
                }
            }
            if placed {
                if let Some(old_id) = old_id {
                    match f.id_at(&aside) {
                        None => {}
                        Some(_) if f.holds_old(&aside).unwrap_or(false) => {
                            if f.remove_tree(&aside, old_id).is_err() {
                                conflicts.push(at(&aside));
                            }
                        }
                        Some(_) => conflicts.push(at(&aside)),
                    }
                }
                COMMITTED
            } else {
                back(&mut restored, &mut conflicts);
                ROLLED_BACK
            }
        } else {
            match f.id_at(&aside) {
                Some(id) if Some(id) == old_id => {
                    let unmarked = f
                        .open_folder(&aside, id)
                        .ok()
                        .flatten()
                        .is_some_and(|d| matches!(read_marker(&d, &f.marker), Ok(None)));
                    if unmarked {
                        if f.remove_tree(&aside, id).is_err() {
                            conflicts.push(at(&aside));
                        }
                        COMMITTED
                    } else {
                        back(&mut restored, &mut conflicts);
                        ROLLED_BACK
                    }
                }
                Some(_) => {
                    conflicts.push(at(&aside));
                    ROLLED_BACK
                }
                None if old_id.is_some() && f.id_at(&f.name) == old_id => ROLLED_BACK,
                None => COMMITTED,
            }
        };
        let _ = sync_dir(&f.dir);
        Ok((outcome, restored, conflicts))
    }
}

fn clean_new(f: &Folder, new: &str, new_id: Id) -> Result<(), Error> {
    if f.id_at(new).is_none() {
        return Ok(());
    }
    f.remove_tree(new, new_id).map_err(|c| {
        Error::unavailable(format!(
            "the new copy written at {} was not removed ({}); the tool's next start removes it if it is still that copy, or else names it in its report",
            f.path(new).display(),
            c.message
        ))
    })
}

fn other_there(at: &Path) -> Error {
    Error::invalid_request(format!(
        "{} is not the folder this operation made or moved (another folder is there now); it is left as it is",
        at.display()
    ))
}

fn stuck(f: &Folder, aside: &str, e: &Error, back: &Error) -> Error {
    Error::new(
        &e.code,
        format!(
            "{}; what was moved aside could not be put back under {} ({}): it was moved to {}, and the tool's next start puts it back once nothing is under {} and it is still the folder moved, or else names it in its report",
            e.message,
            f.path(&f.name).display(),
            back.message,
            f.path(aside).display(),
            f.path(&f.name).display()
        ),
    )
}
