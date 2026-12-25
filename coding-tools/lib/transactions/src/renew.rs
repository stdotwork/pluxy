use crate::{kept_at, matches, Change, Imaged, Merge, Part, Transactions};
use pluxy_program::Error;
use serde_json::{json, Value};
use std::collections::HashMap;

const PLAN_MAX: usize = 60;

const SHOWN_MAX: usize = 120;

#[derive(Clone, Copy, PartialEq, Eq)]
pub enum Renewal {
    Plan,
    Renew,
    Undo,
}

impl Renewal {
    pub fn asked(input: &Value) -> Option<Renewal> {
        match input["renewal"].as_str()? {
            "plan" => Some(Renewal::Plan),
            "renew" => Some(Renewal::Renew),
            "undo" => Some(Renewal::Undo),
            _ => None,
        }
    }
}

type Leaf = (Vec<String>, Value);

struct Images {
    original: Option<Vec<u8>>,
    applied: Option<Vec<u8>>,
    known: bool,
}

struct Readings<'a> {
    original: HashMap<&'a [String], &'a Value>,
    applied: HashMap<&'a [String], &'a Value>,
    known: bool,
}

impl Readings<'_> {
    fn is_ours(&self, path: &[String], now: Option<&Value>) -> bool {
        self.known
            && self.applied.get(path).copied() == now
            && (now.is_none() || self.original.get(path).copied() != now)
    }

    fn is_due(&self, path: &[String], next: Option<&Value>) -> bool {
        !self.known || self.applied.get(path).copied() != next
    }
}

fn by_path(leaves: &[Leaf]) -> HashMap<&[String], &Value> {
    leaves.iter().map(|(p, v)| (p.as_slice(), v)).collect()
}

fn names_a_secret(path: &[String]) -> bool {
    const SECRET: [&str; 6] = ["key", "token", "secret", "auth", "password", "header"];
    path.iter().any(|p| {
        let p = p.to_lowercase();
        SECRET.iter().any(|s| p.contains(s)) && !p.contains("tokens")
    })
}

fn shown(path: &[String], v: Option<&Value>) -> Value {
    match v {
        _ if names_a_secret(path) => Value::Null,
        Some(v @ (Value::Bool(_) | Value::Number(_))) => v.clone(),
        Some(Value::String(s)) if s.chars().count() <= SHOWN_MAX => json!(s),
        _ => Value::Null,
    }
}

fn replaced_by_its_parts(path: &[String], v: &Value, after: &[Leaf]) -> bool {
    let empty = v.as_object().is_some_and(serde_json::Map::is_empty);
    empty
        && after
            .iter()
            .any(|(p, _)| p.len() > path.len() && p.starts_with(path))
}

fn planned(before: &[Leaf], after: &[Leaf], was: &Readings<'_>) -> Vec<Value> {
    let (now, next) = (by_path(before), by_path(after));
    let mut out = Vec::new();
    for (path, to) in after {
        let from = now.get(path.as_slice()).copied();
        if from != Some(to) {
            out.push(json!({
                "path": path,
                "kind": if from.is_some() { "changes" } else { "adds" },
                "ours": was.is_ours(path, from),
                "due": was.is_due(path, Some(to)),
                "from": shown(path, from),
                "to": shown(path, Some(to)),
            }));
        }
    }
    for (path, from) in before {
        if !next.contains_key(path.as_slice()) && !replaced_by_its_parts(path, from, after) {
            out.push(json!({
                "path": path,
                "kind": "removes",
                "ours": was.is_ours(path, Some(from)),
                "due": was.is_due(path, None),
                "from": shown(path, Some(from)),
                "to": null,
            }));
        }
    }
    out
}

fn leaves_of(merge: &dyn Merge, i: usize, image: Option<&[u8]>) -> Option<Vec<Leaf>> {
    image.map_or_else(|| Some(Vec::new()), |b| merge.leaves(i, b))
}

impl Transactions<'_> {
    pub(crate) fn plan(
        &self,
        state: &Value,
        parts: &[Part<'_>],
        opened: Vec<Vec<Change>>,
    ) -> Result<Value, Error> {
        let mut files = Vec::new();
        let (mut known, mut safe, mut due, mut more) = (false, true, false, 0);
        for (part, changes) in parts.iter().zip(opened) {
            let rec = &state["sets"][part.set];
            let recorded = !rec.is_null() && matches(rec, part.pins);
            known |= recorded;
            for (i, c) in changes.into_iter().enumerate() {
                let after = (part.image)(i, &c.target.pin, c.before.as_deref())?;
                let was = if recorded {
                    self.recorded(&rec["targets"][i])?
                } else {
                    Images {
                        original: None,
                        applied: None,
                        known: false,
                    }
                };
                let read = |image: Option<&[u8]>| leaves_of(part.merge, i, image);
                let changes = match (
                    read(c.before.as_deref()),
                    read(after.as_deref()),
                    read(was.original.as_deref()),
                    read(was.applied.as_deref()),
                ) {
                    (Some(before), Some(after), Some(original), Some(applied)) => planned(
                        &before,
                        &after,
                        &Readings {
                            original: by_path(&original),
                            applied: by_path(&applied),
                            known: was.known,
                        },
                    ),
                    _ if after == c.before => Vec::new(),
                    _ => vec![
                        json!({"path": [], "kind": "changes", "ours": false, "due": true,
                        "from": null, "to": null}),
                    ],
                };
                if changes.is_empty() {
                    continue;
                }
                safe &= changes.iter().all(|c| c["ours"] == true)
                    && kept_at(state, part.set, &c.target.pin).next().is_none();
                due |= changes.iter().any(|c| c["due"] == true);
                more += changes.len().saturating_sub(PLAN_MAX);
                files.push(json!({
                    "target": c.target.pin.target,
                    "removed": after.is_none(),
                    "changes": changes.into_iter().take(PLAN_MAX).collect::<Vec<_>>(),
                }));
            }
        }
        Ok(
            json!({"outcome": "planned", "changed": [], "known": known, "safe": known && safe, "due": due,
            "files": files, "more": more}),
        )
    }

    fn recorded(&self, target: &Value) -> Result<Images, Error> {
        let both = self
            .get(&target["original"])
            .and_then(|o| Ok((o, self.get(&target["applied"])?)));
        match both {
            Ok((original, applied)) => Ok(Images {
                original,
                applied,
                known: true,
            }),
            Err(e) if e.code == "not_found" => Ok(Images {
                original: None,
                applied: None,
                known: false,
            }),
            Err(e) => Err(e),
        }
    }

    pub(crate) fn prior(&self, rec: &Value, images: &[Imaged]) -> Result<Value, Error> {
        let files = images
            .iter()
            .map(|(_, _, c)| {
                Ok(json!({
                    "before": self.put_image("renewed", c.before.as_deref())?,
                    "mode": c.mode.as_ref().map(crate::Mode::to_json),
                }))
            })
            .collect::<Result<Vec<_>, Error>>()?;
        Ok(json!({"record": without_prior(rec), "files": files}))
    }

    pub(crate) fn undo_renewal(
        &self,
        set: &str,
        rec: &Value,
        mut changes: Vec<Change>,
        merge: &dyn Merge,
        written: &mut dyn FnMut(usize),
    ) -> Result<Vec<Value>, Error> {
        let prior = &rec["prior"];
        if prior.is_null() {
            return Ok(Vec::new());
        }
        for (i, c) in changes.iter_mut().enumerate() {
            let file = &prior["files"][i];
            let before = self.get(&file["before"])?;
            let applied = self.get(&rec["targets"][i]["applied"])?;
            c.after_mode = crate::Mode::from_json(&file["mode"]);
            c.after = c.merged(
                merge,
                i,
                before.as_deref(),
                applied.as_deref(),
                c.before.as_deref(),
            )?;
        }
        self.run(
            "clear",
            set,
            changes,
            &[],
            &[(set, Some(prior["record"].clone()))],
            written,
        )
        .map_err(|f| f.told(crate::TRY_AGAIN))
    }
}

pub(crate) fn without_prior(rec: &Value) -> Value {
    let mut rec = rec.clone();
    if let Some(m) = rec.as_object_mut() {
        m.remove("prior");
    }
    rec
}

pub(crate) fn prior_backups(rec: &Value) -> Vec<Value> {
    let prior = &rec["prior"];
    let files = prior["files"].as_array().into_iter().flatten();
    let targets = prior["record"]["targets"].as_array().into_iter().flatten();
    files
        .map(|f| f["before"].clone())
        .chain(targets.flat_map(|t| [t["original"].clone(), t["applied"].clone()]))
        .collect()
}
