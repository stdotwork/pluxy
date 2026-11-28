#[cfg(test)]
mod tests;
mod transcript;

use pluxy_program::{run, Call, Error, Handler};
use pluxy_usage::{produce, LineReader, Parser, Sink};
use serde_json::Value;
use std::path::{Component, Path, PathBuf};

/// FNV-1a, 128 bits, of parts joined by the byte 0xff (never in UTF-8): a hash that stays the same
/// across Rust versions.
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

struct Claude;

impl Parser for Claude {
    fn label(&self) -> &str {
        "Claude Code"
    }

    fn default_roots(&self, home: &Path) -> Vec<PathBuf> {
        vec![home.join(".claude").join("projects")]
    }

    fn wanted(&self, path: &Path) -> bool {
        path.extension()
            .is_some_and(|e| e.eq_ignore_ascii_case("jsonl"))
    }

    fn file_id(&self, _path: &Path) -> Option<String> {
        None
    }

    fn file_id_under(&self, root: &Path, path: &Path) -> Option<String> {
        let parts: Vec<&str> = path
            .strip_prefix(root)
            .ok()?
            .components()
            .map(|c| match c {
                Component::Normal(s) => s.to_str(),
                _ => None,
            })
            .collect::<Option<_>>()?;
        match parts.as_slice() {
            [] => None,
            [name] => Some(name.to_string()),
            [folder, rest @ ..] => Some(format!("{}/{}", hash(&[folder]), rest.join("/"))),
        }
    }

    fn locate(&self, roots: &[PathBuf], id: &str) -> Option<PathBuf> {
        let parts: Vec<&str> = id.split('/').collect();
        let plain = |p: &&str| {
            let mut c = Path::new(p).components();
            matches!((c.next(), c.next()), (Some(std::path::Component::Normal(n)), None) if n == *p)
        };
        if !parts.iter().all(plain) {
            return None;
        }
        let wanted = |p: &Path| self.wanted(p);
        let found = |path: PathBuf| pluxy_usage::locate(roots, path.to_str()?, &wanted);
        match parts.as_slice() {
            [name] => roots.iter().find_map(|root| found(root.join(name))),
            [folder, rest @ ..] if is_hash(folder) => roots.iter().find_map(|root| {
                std::fs::read_dir(root).ok()?.flatten().find_map(|e| {
                    let name = e.file_name();
                    let name = name.to_str()?;
                    if hash(&[name]) != *folder {
                        return None;
                    }
                    let mut path = root.join(name);
                    path.extend(rest);
                    found(path)
                })
            }),
            _ => None,
        }
    }

    fn streamed(&self) -> bool {
        true
    }

    fn parse_lines(&self, lines: &mut LineReader, sink: &mut Sink) -> Result<(), Error> {
        transcript::parse(lines, sink)
    }
}

struct Tool;

impl Handler for Tool {
    fn call(&self, call: &Call) -> Result<Value, Error> {
        match call.op.as_str() {
            "scan" => produce(call, &Claude),
            op => Err(Error::unsupported(format!("no operation {op}"))),
        }
    }
}

fn main() -> std::io::Result<()> {
    run(Tool)
}
