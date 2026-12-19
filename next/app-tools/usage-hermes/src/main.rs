mod db;
#[cfg(test)]
mod tests;

use pluxy_program::{run, Call, Error, Handler};
use pluxy_usage::{produce, Entry, Found, Listing, Parser, Sink};
use serde_json::Value;
use std::ffi::OsString;
use std::path::{Component, Path, PathBuf};

const DATABASE: &str = "state.db";

pub fn hash(parts: &[&str]) -> String {
    const OFFSET: u128 = 0x6c62_272e_07bb_0142_62b8_2175_6295_c58d;
    const PRIME: u128 = 0x0000_0000_0100_0000_0000_0000_0000_013b;
    let mut h = OFFSET;
    for (i, part) in parts.iter().enumerate() {
        let sep: &[u8] = if i > 0 { &[0xff] } else { &[] };
        for b in sep.iter().chain(part.as_bytes()) {
            h ^= u128::from(*b);
            h = h.wrapping_mul(PRIME);
        }
    }
    format!("{h:032x}")
}

fn is_hash(s: &str) -> bool {
    s.len() == 32 && s.bytes().all(|b| matches!(b, b'0'..=b'9' | b'a'..=b'f'))
}

fn is_profile(name: &str) -> bool {
    let mut chars = name.chars();
    let Some(first) = chars.next() else {
        return false;
    };
    name != "default"
        && name.len() <= 64
        && (first.is_ascii_lowercase() || first.is_ascii_digit())
        && chars.all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || c == '_' || c == '-')
}

fn is_database_at(parts: &[&str]) -> bool {
    match parts {
        [DATABASE] => true,
        ["profiles", name, DATABASE] => is_profile(name),
        _ => false,
    }
}

fn parts_below<'a>(root: &Path, path: &'a Path) -> Option<Vec<&'a str>> {
    path.strip_prefix(root)
        .ok()?
        .components()
        .map(|c| match c {
            Component::Normal(s) => s.to_str(),
            _ => None,
        })
        .collect()
}

fn var_text(var: &dyn Fn(&str) -> Option<OsString>, name: &str) -> Option<String> {
    var(name)
        .map(|v| v.to_string_lossy().trim().to_string())
        .filter(|s| !s.is_empty())
}

fn expand_tilde(text: &str, home: &Path) -> Option<PathBuf> {
    if text == "~" {
        return Some(home.to_path_buf());
    }
    let rest = text
        .strip_prefix("~/")
        .or_else(|| text.strip_prefix("~\\"))?;
    Some(if rest.is_empty() {
        home.to_path_buf()
    } else {
        home.join(rest)
    })
}

fn is_full(path: &Path, windows: bool) -> bool {
    if windows || !cfg!(windows) {
        path.is_absolute()
    } else {
        path.has_root()
    }
}

fn absolute_home(text: &str, home: &Path, windows: bool) -> Option<PathBuf> {
    let path = expand_tilde(text, home).unwrap_or_else(|| PathBuf::from(text));
    is_full(&path, windows).then_some(path)
}

fn data_suffix(var: &dyn Fn(&str) -> Option<OsString>) -> String {
    var_text(var, "HERMES_DATA_DIR_SUFFIX")
        .filter(|s| {
            s.len() <= 64
                && !s.contains("..")
                && s.chars()
                    .all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_' || c == '.')
        })
        .unwrap_or_default()
}

fn roots_for(home: &Path, windows: bool, var: &dyn Fn(&str) -> Option<OsString>) -> Vec<PathBuf> {
    let suffix = data_suffix(var);
    let default = if windows {
        var_text(var, "LOCALAPPDATA")
            .map(PathBuf::from)
            .filter(|d| is_full(d, true))
            .unwrap_or_else(|| home.join("AppData").join("Local"))
            .join(format!("hermes{suffix}"))
    } else {
        home.join(format!(".hermes{suffix}"))
    };
    let mut roots: Vec<PathBuf> = var_text(var, "HERMES_HOME")
        .and_then(|t| absolute_home(&t, home, windows))
        .into_iter()
        .collect();
    if !roots.contains(&default) {
        roots.push(default);
    }
    roots
}

struct Hermes {
    db: db::Cache,
}

impl Parser for Hermes {
    fn label(&self) -> &str {
        "Hermes Agent"
    }

    fn default_roots(&self, home: &Path) -> Vec<PathBuf> {
        roots_for(home, cfg!(windows), &|name| std::env::var_os(name))
    }

    fn max_depth(&self) -> usize {
        2
    }

    fn wanted(&self, path: &Path) -> bool {
        path.file_name().and_then(|n| n.to_str()) == Some(DATABASE)
    }

    fn file_id(&self, _path: &Path) -> Option<String> {
        None
    }

    fn file_id_under(&self, root: &Path, path: &Path) -> Option<String> {
        let parts = parts_below(root, path)?;
        is_database_at(&parts).then(|| parts.join("/"))
    }

    fn locate(&self, roots: &[PathBuf], id: &str) -> Option<PathBuf> {
        let parts: Vec<&str> = id.split('/').collect();
        if !is_database_at(&parts) {
            return None;
        }
        let wanted = |p: &Path| self.wanted(p);
        roots.iter().find_map(|root| {
            let path = parts.iter().fold(root.clone(), |p, part| p.join(part));
            pluxy_usage::locate(roots, path.to_str()?, &wanted)
        })
    }

    fn entries(&self, root: &Path, found: &Found) -> Listing {
        let Some(id) = self.file_id_under(root, &found.path) else {
            return Listing::Itself;
        };
        match self.db.sessions(&found.path) {
            Ok(sessions) => Listing::Parts(
                sessions
                    .into_iter()
                    .map(|s| Entry {
                        id: format!("{id}#{}", hash(&[&s.id])),
                        size: s.size,
                        mtime_ns: s.mtime_ns,
                    })
                    .collect(),
            ),
            Err(_) => Listing::Failed,
        }
    }

    fn read_entry(
        &self,
        roots: &[PathBuf],
        id: &str,
        sink: &mut Sink,
    ) -> Option<Result<(), Error>> {
        let (file, session) = id.rsplit_once('#').unwrap_or((id, ""));
        let not_ours = || Error::invalid_request("not one of this source's files");
        let parts: Vec<&str> = file.split('/').collect();
        if !is_database_at(&parts) {
            return Some(Err(not_ours()));
        }
        let wanted = |p: &Path| self.wanted(p);
        let databases = roots.iter().filter_map(|root| {
            let path = parts.iter().fold(root.clone(), |p, part| p.join(part));
            pluxy_usage::locate(roots, path.to_str()?, &wanted)
        });
        let mut newest: Option<(PathBuf, db::Session)> = None;
        let mut failed = None;
        for path in databases {
            if !is_hash(session) {
                failed = Some(match self.db.sessions(&path) {
                    Ok(_) => "the database was listed by its sessions".to_string(),
                    Err(e) => e,
                });
                continue;
            }
            match self.db.find(&path, session) {
                Ok(Some(s)) => {
                    if newest
                        .as_ref()
                        .is_none_or(|(_, n)| (s.mtime_ns, s.size) > (n.mtime_ns, n.size))
                    {
                        newest = Some((path, s));
                    }
                }
                Ok(None) => {}
                Err(e) => failed = Some(e),
            }
        }
        Some(match (newest, failed) {
            (Some((path, s)), _) => self.db.read_session(&path, &s.id, sink),
            (None, Some(why)) => Err(Error::internal(why)),
            (None, None) => Err(not_ours()),
        })
    }
}

struct Tool;

impl Handler for Tool {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        match call.op.as_str() {
            "scan" => produce(
                call,
                &Hermes {
                    db: db::Cache::default(),
                },
            ),
            op => Err(Error::unsupported(format!("no operation {op}"))),
        }
    }
}

fn main() -> std::io::Result<()> {
    run(Tool)
}
