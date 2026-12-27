mod rollout;
#[cfg(test)]
mod tests;

use pluxy_program::{run, Call, Error, Handler};
use pluxy_usage::{produce, scan, Found, LineReader, Listing, Parser, Sink};
use serde_json::Value;
use std::collections::HashMap;
use std::path::{Component, Path, PathBuf};
use std::sync::{Arc, Mutex};

type ListedPaths = HashMap<String, Vec<PathBuf>>;

#[derive(Default)]
struct Codex {
    paths: Mutex<Option<ListedPaths>>,
}

impl Codex {
    fn remember(&self, paths: &mut ListedPaths, file: &Found) {
        if let Some(id) = self.file_id(&file.path) {
            paths.entry(id).or_default().push(file.path.clone());
        }
    }

    fn listed_paths(&self, roots: &[PathBuf], id: &str) -> Vec<PathBuf> {
        let mut paths = self.paths.lock().unwrap_or_else(|e| e.into_inner());
        let paths = paths.get_or_insert_with(|| {
            let mut index = HashMap::new();
            if let Ok((files, _)) = scan(roots, &|p| self.wanted(p), &|| false) {
                for file in &files {
                    self.remember(&mut index, file);
                }
            }
            index
        });
        paths.get(id).cloned().unwrap_or_default()
    }
}

impl Parser for Codex {
    fn label(&self) -> &str {
        "Codex"
    }

    fn default_roots(&self, home: &Path) -> Vec<PathBuf> {
        vec![
            home.join(".codex").join("sessions"),
            home.join(".codex").join("archived_sessions"),
        ]
    }

    fn wanted(&self, path: &Path) -> bool {
        path.extension()
            .is_some_and(|e| e.eq_ignore_ascii_case("jsonl"))
    }

    fn file_id(&self, path: &Path) -> Option<String> {
        path.file_name()?.to_str().map(String::from)
    }

    fn entries(&self, _root: &Path, file: &Found) -> Listing {
        let mut paths = self.paths.lock().unwrap_or_else(|e| e.into_inner());
        self.remember(paths.get_or_insert_with(HashMap::new), file);
        Listing::Itself
    }

    fn locate(&self, roots: &[PathBuf], id: &str) -> Option<PathBuf> {
        let mut parts = Path::new(id).components();
        let (Some(Component::Normal(_)), None) = (parts.next(), parts.next()) else {
            return None;
        };
        let wanted = |p: &Path| self.wanted(p);
        if let Some(path) = self
            .listed_paths(roots, id)
            .iter()
            .find_map(|p| pluxy_usage::locate(roots, p.to_str()?, &wanted))
        {
            return Some(path);
        }
        let dated = id
            .strip_prefix("rollout-")
            .and_then(|r| r.get(..10))
            .map(|d| d.replace('-', "/"));
        let mut found: Vec<(i64, PathBuf)> = roots
            .iter()
            .flat_map(|root| {
                std::iter::once(root.join(id))
                    .chain(dated.iter().map(move |d| root.join(d).join(id)))
            })
            .filter_map(|path| {
                let path = pluxy_usage::locate(roots, path.to_str()?, &wanted)?;
                Some((std::fs::symlink_metadata(&path).ok()?, path))
            })
            .map(|(m, path)| (pluxy_files::mtime_ns(&m), path))
            .collect();
        found.sort_by(|a, b| b.0.cmp(&a.0).then(a.1.cmp(&b.1)));
        found.into_iter().next().map(|f| f.1)
    }

    fn streamed(&self) -> bool {
        true
    }

    fn parse_lines(&self, lines: &mut LineReader, sink: &mut Sink) -> Result<(), Error> {
        rollout::parse(lines, sink)
    }
}

#[derive(Default)]
struct Tool {
    listing: Mutex<Option<(Value, Arc<Codex>)>>,
}

impl Handler for Tool {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        if call.op != "scan" {
            return Err(Error::unsupported(format!("no operation {}", call.op)));
        }
        let roots = &call.input["roots"];
        let listing = || self.listing.lock().unwrap_or_else(|e| e.into_inner());
        if call.input["mode"] == "files" {
            let parser = Arc::new(Codex::default());
            let output = produce(call, &*parser)?;
            *listing() = Some((roots.clone(), parser));
            return Ok(output);
        }
        let parser = listing()
            .as_ref()
            .filter(|(listed, _)| listed == roots)
            .map(|(_, parser)| Arc::clone(parser))
            .unwrap_or_default();
        produce(call, &*parser)
    }
}

fn main() -> std::io::Result<()> {
    run(Tool::default())
}
