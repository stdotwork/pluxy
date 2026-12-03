use super::*;

const MAX_IMPORTS: usize = 16;
const EFFECTS: &[&str] = &["read", "write", "launch", "disclose"];

pub fn effect_label(effect: &str) -> &str {
    match effect {
        "disclose" => "shows content",
        e => e,
    }
}

pub fn asks_each_call(effect: &str) -> bool {
    effect != "read"
}

pub fn may_remember(effect: &str) -> bool {
    effect == "launch"
}
pub const LAUNCH_FIELDS: &[&str] = &["executable", "argv", "cwd"];
const MAX_SECRET_FIELDS: usize = 4;

pub(super) fn write_effect() -> String {
    "write".into()
}

#[derive(Deserialize, Default, Clone)]
#[serde(default)]
pub(super) struct ImportSpec {
    package: String,
    contract: Vec<i64>,
    operations: Vec<String>,
    required: Option<bool>,
    secrets: Vec<String>,
}

#[derive(Deserialize, Default, Clone)]
#[serde(default)]
pub(super) struct ExportSpec {
    pub contract: Option<i64>,
    pub operations: Vec<String>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct ImportDecl {
    pub package: String,
    pub contract: Vec<i64>,
    pub operations: Vec<String>,
    pub required: bool,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub secrets: Vec<String>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct ExportDecl {
    pub contract: i64,
    pub operations: Vec<String>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Consent {
    pub sha256: String,
    pub installed_at: u64,
    pub source: String,
    pub publisher: String,
    pub key_id: String,
    pub targets: Vec<ConsentTarget>,
    pub confirmed_at: u64,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct ConsentTarget {
    pub id: String,
    pub sha256: String,
    pub installed_at: u64,
    pub contract: i64,
    pub operations: Vec<String>,
}

impl Consent {
    fn names(&self, p: &Package, s: &Signed) -> bool {
        self.sha256 == p.active.sha256
            && self.installed_at == p.active.installed_at
            && self.source == s.source
            && self.publisher == s.publisher
            && self.key_id == s.key_id
    }
}

#[derive(Clone, Debug)]
pub struct Grant {
    pub target: Admitted,
    pub op: OperationDecl,
    pub passes_secrets: bool,
}

impl Grant {
    #[cfg(native_stack)]
    pub(crate) fn headline(
        &self,
        secrets: &[(&str, bool)],
        chain: &[crate::confirmation::Package],
        program: Option<(&std::path::Path, Option<&std::path::Path>)>,
    ) -> crate::confirmation::Words {
        let name = self.target.name();
        let named = program.filter(|(executable, runs)| {
            crate::confirmation::fits_in_words(executable)
                && runs.is_none_or(crate::confirmation::fits_in_words)
        });
        let (what, does) = match (self.op.effect.as_str(), named) {
            ("launch", Some((executable, Some(runs)))) => {
                let place = format!(
                    "{} on this computer, in {}",
                    runs.display(),
                    executable.display()
                );
                (format!("start {place}"), format!("Starts {place}."))
            }
            ("launch", Some((executable, None))) => {
                let place = format!("{} on this computer", executable.display());
                (format!("start {place}"), format!("Starts {place}."))
            }
            ("launch", None) if program.is_some() => (
                "start a program on this computer".into(),
                "Starts the program shown under Details.".into(),
            ),
            ("launch", None) => (
                "start a program on this computer".into(),
                "Starts a program on this computer.".into(),
            ),
            ("disclose", _) => (
                "read content on this computer and show it".into(),
                "Reads content on this computer and shows it.".into(),
            ),
            ("read", _) => (
                "read from this computer".into(),
                "Reads from this computer.".into(),
            ),
            _ => (
                "make changes on this computer".into(),
                "Makes changes on this computer.".into(),
            ),
        };
        let mut effects = vec![does];
        for (label, value) in secrets {
            effects.push(format!(
                "Gets \u{201c}{label}\u{201d} from this device's vault{}.",
                if *value {
                    ""
                } else {
                    ", as a reference it can pass on only in this call"
                }
            ));
        }
        if self.op.effect == "launch" {
            effects.push("Runs with the arguments and in the folder shown under Details.".into());
        }
        effects.push(crate::confirmation::text::RUNS_AS_YOU.into());
        let mut facts = self.target.facts();
        if chain.first().map(|p| p.id.as_str()) != Some(super::admission::main_window().id.as_str())
        {
            let ids: Vec<&str> = chain.iter().map(|p| p.id.as_str()).collect();
            facts.push(format!("asked by {}", ids.join(" → ")));
        }
        crate::confirmation::Words {
            title: format!("Let the add-on \u{201c}{name}\u{201d} {what}?"),
            facts,
            summary: crate::confirmation::add_on_says(&self.op.description),
            callout: self.target.trust_callout(),
            effects,
            add_on: Some(self.target.about()),
            ..Default::default()
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Refused {
    pub code: &'static str,
    pub message: String,
}

fn forbidden(message: String) -> Refused {
    Refused {
        code: "permission",
        message,
    }
}

fn unavailable(message: String) -> Refused {
    Refused {
        code: "extension_unavailable",
        message,
    }
}

pub(super) fn validate_imports(imports: Option<&[ImportSpec]>, web: bool) -> Result<(), String> {
    let Some(imports) = imports else {
        return Ok(());
    };
    if imports.len() > MAX_IMPORTS {
        return Err(format!(
            "app.imports lists more than {MAX_IMPORTS} packages"
        ));
    }
    let mut packages = BTreeSet::new();
    for i in imports {
        let mut ops = BTreeSet::new();
        if !valid_id(&i.package)
            || !packages.insert(i.package.as_str())
            || i.contract.is_empty()
            || i.contract.iter().any(|c| *c < 0)
            || i.operations.is_empty()
            || i.operations
                .iter()
                .any(|o| !valid_page_id(o) || !ops.insert(o.as_str()))
        {
            return Err(
                "app.imports require unique package IDs, nonnegative contracts and unique operation IDs"
                    .into(),
            );
        }
        let mut seen = BTreeSet::new();
        if i.secrets
            .iter()
            .any(|o| !ops.contains(o.as_str()) || !seen.insert(o.as_str()))
        {
            return Err(
                "app.imports secrets must name operations the import lists, once each".into(),
            );
        }
        if web && !i.secrets.is_empty() {
            return Err("a web package's imports cannot pass secrets".into());
        }
    }
    Ok(())
}

pub(super) fn validate_secrets(op: &Operation) -> Result<(), String> {
    let Some(secrets) = &op.secrets else {
        return Ok(());
    };
    if secrets.len() > MAX_SECRET_FIELDS {
        return Err(format!(
            "app.operations {}: at most {MAX_SECRET_FIELDS} secret fields",
            op.id
        ));
    }
    for (field, how) in secrets {
        if how != "value" && how != "reference" {
            return Err(format!(
                "app.operations {}: secret field {field} is value or reference",
                op.id
            ));
        }
        if how == "value" && op.effect.as_deref() == Some("launch") {
            return Err(format!(
                "app.operations {}: a launch's secret field {field} is a reference, not a value",
                op.id
            ));
        }
        if op.input_schema["type"] != "object"
            || op.input_schema["properties"][field.as_str()]["type"] != "string"
        {
            return Err(format!(
                "app.operations {}: secret field {field} must be a string property of its input",
                op.id
            ));
        }
    }
    Ok(())
}

pub(super) fn validate_effect(op: &Operation) -> Result<(), String> {
    let effect = op.effect.as_deref().unwrap_or("write");
    if !EFFECTS.contains(&effect) {
        return Err(format!(
            "app.operations {}: effect must be read, write, launch or disclose",
            op.id
        ));
    }
    if effect == "launch" {
        let required: Vec<&str> = op.input_schema["required"]
            .as_array()
            .map(|r| r.iter().filter_map(Value::as_str).collect())
            .unwrap_or_default();
        if op.input_schema["type"] != "object"
            || LAUNCH_FIELDS.iter().any(|f| !required.contains(f))
        {
            return Err(format!(
                "app.operations {}: a launch operation's input must require executable, argv and cwd",
                op.id
            ));
        }
    }
    Ok(())
}

pub(super) fn validate_exports(e: Option<&ExportSpec>, ops: &[Operation]) -> Result<(), String> {
    let Some(e) = e else {
        return Ok(());
    };
    let mut seen = BTreeSet::new();
    if e.contract.is_none_or(|c| c < 0)
        || e.operations.is_empty()
        || e.operations
            .iter()
            .any(|o| !seen.insert(o.as_str()) || !ops.iter().any(|d| d.id == *o))
    {
        return Err(
            "app.exports require a nonnegative contract and unique declared operation IDs".into(),
        );
    }
    Ok(())
}

pub(super) fn import_decls(id: &str, app: &App) -> Result<Vec<ImportDecl>, String> {
    let imports: Vec<ImportDecl> = app
        .imports
        .iter()
        .flatten()
        .map(|i| ImportDecl {
            package: i.package.clone(),
            contract: i.contract.clone(),
            operations: i.operations.clone(),
            required: i.required.unwrap_or(true),
            secrets: i.secrets.clone(),
        })
        .collect();
    if imports.iter().any(|i| i.package == id) {
        return Err(format!("{id} imports itself"));
    }
    Ok(imports)
}

#[cfg_attr(not(native_stack), allow(dead_code))]
#[cfg(native_stack)]
pub(super) fn uses_lines(imports: &[ImportDecl]) -> Vec<String> {
    imports
        .iter()
        .map(|i| {
            let mut line = format!("{}: {}", i.package, i.operations.join(", "));
            if !i.required {
                line.push_str(" (optional)");
            }
            if !i.secrets.is_empty() {
                line.push_str(&format!(
                    ", passing secret references to {}",
                    i.secrets.join(", ")
                ));
            }
            line
        })
        .collect()
}

pub(super) fn listing(imports: &[ImportDecl]) -> String {
    if imports.is_empty() {
        return String::new();
    }
    let each: Vec<String> = imports
        .iter()
        .map(|i| {
            format!(
                "{} (export contract {:?}, {}): {}{}",
                i.package,
                i.contract,
                if i.required { "required" } else { "optional" },
                i.operations.join(", "),
                if i.secrets.is_empty() {
                    String::new()
                } else {
                    format!(", passing secret references to {}", i.secrets.join(", "))
                }
            )
        })
        .collect();
    format!(" Imports: {}.", each.join("; "))
}

impl Catalog {
    fn importable(&self, i: &ImportDecl, roots: &dyn Roots) -> Result<Admitted, Refused> {
        let (a, _) = self
            .admitted_record(&i.package, roots)
            .map_err(unavailable)?;
        let e = a
            .exports
            .as_ref()
            .ok_or_else(|| forbidden(format!("{} exports no operations", i.package)))?;
        if !i.contract.contains(&e.contract) {
            return Err(forbidden(format!(
                "{} exports contract {}, not one of {:?}",
                i.package, e.contract, i.contract
            )));
        }
        if let Some(op) = i.operations.iter().find(|o| !e.operations.contains(o)) {
            return Err(forbidden(format!("{} does not export {op}", i.package)));
        }
        Ok(a)
    }

    fn cycle(&self, id: &str, imports: &[ImportDecl]) -> Option<Vec<String>> {
        let mut seen = BTreeSet::new();
        let mut stack: Vec<Vec<String>> = imports
            .iter()
            .map(|i| vec![id.to_string(), i.package.clone()])
            .collect();
        while let Some(path) = stack.pop() {
            let last = path.last().expect("a path has its start").clone();
            if last == id {
                return Some(path);
            }
            if !seen.insert(last.clone()) {
                continue;
            }
            if let Some(p) = self.packages.get(&last).filter(|p| p.enabled) {
                for i in &p.active.imports {
                    let mut next = path.clone();
                    next.push(i.package.clone());
                    stack.push(next);
                }
            }
        }
        None
    }

    pub(super) fn dependencies(
        &self,
        id: &str,
        imports: &[ImportDecl],
        roots: &dyn Roots,
    ) -> Result<Vec<(ImportDecl, Option<Admitted>)>, String> {
        if let Some(path) = self.cycle(id, imports) {
            return Err(format!(
                "{id}'s imports make a cycle: {}",
                path.join(" imports ")
            ));
        }
        let mut out = Vec::new();
        for i in imports {
            match self.importable(i, roots) {
                Ok(a) => out.push((i.clone(), Some(a))),
                Err(e) if i.required => {
                    return Err(format!(
                        "{id} requires {}'s {}: {}",
                        i.package,
                        i.operations.join(", "),
                        e.message
                    ))
                }
                Err(_) => out.push((i.clone(), None)),
            }
        }
        Ok(out)
    }

    pub fn consent_candidate(&self, id: &str, roots: &dyn Roots) -> Result<Consent, String> {
        if self.safe_mode {
            return Err("the app runs in safe mode: no native import is allowed".into());
        }
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if p.active.tier != "web" {
            return Err(format!(
                "{id} is a native tool: its own enable confirmation covers its imports"
            ));
        }
        if !p.enabled {
            return Err(format!("{id} is disabled"));
        }
        let s = p.curated_signature(id, roots).map_err(|_| {
            format!(
                "{id} is Unverified: only curated first-party web packages may use native imports"
            )
        })?;
        if p.active.imports.is_empty() {
            return Err(format!("{id} declares no native imports"));
        }
        let targets = self
            .dependencies(id, &p.active.imports, roots)?
            .into_iter()
            .filter_map(|(i, a)| {
                let a = a?;
                Some(ConsentTarget {
                    id: a.id.clone(),
                    sha256: a.sha256.clone(),
                    installed_at: a.installed_at,
                    contract: a.exports.as_ref().map_or(0, |e| e.contract),
                    operations: i.operations,
                })
            })
            .collect();
        Ok(Consent {
            sha256: p.active.sha256.clone(),
            installed_at: p.active.installed_at,
            source: s.source.clone(),
            publisher: s.publisher.clone(),
            key_id: s.key_id.clone(),
            targets,
            confirmed_at: 0,
        })
    }

    #[cfg(native_stack)]
    pub fn consent_confirmation(
        &self,
        id: &str,
        c: &Consent,
        roots: &dyn Roots,
    ) -> Result<crate::confirmation::Action, String> {
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        let mut lines = Vec::new();
        for t in &c.targets {
            let (a, _) = self.admitted_record(&t.id, roots)?;
            for op in &t.operations {
                let d = a.operations.iter().find(|o| o.id == *op);
                lines.push(format!(
                    "{} {} {op}: {} ({})",
                    t.id,
                    a.version,
                    d.map_or("", |d| d.description.as_str()),
                    effect_label(d.map_or("write", |d| d.effect.as_str()))
                ));
            }
        }
        Ok(crate::confirmation::Action {
            what: format!(
                "Allow web package {id} {} to call these operations of native tools, which have full access to your user account. Each read is answered without asking again; each write, launch and call that shows content asks. Operations: {}",
                p.active.version,
                lines.join("; ")
            ),
            chain: vec![admission::main_window()],
            executor: crate::confirmation::Package {
                id: id.into(),
                source: format!("registry {} ({})", p.source.name, c.source),
                digest: c.sha256.clone(),
                signer: format!(
                    "{} key {}",
                    c.publisher, c.key_id
                ),
                contract: format!("app host {HOST_CONTRACT}; app {}", p.active.app_version),
                generation: c.installed_at,
            },
            native_tool: false,
            files: vec![],
            launch: None,
            environment: None,
        })
    }

    #[cfg(native_stack)]
    pub(crate) fn consent_words(
        &self,
        id: &str,
        c: &Consent,
        roots: &dyn Roots,
    ) -> Result<crate::confirmation::Words, String> {
        use crate::confirmation::{Callout, Tone};
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        let mut can_do = Vec::new();
        let mut uses = Vec::new();
        for t in &c.targets {
            let (a, _) = self.admitted_record(&t.id, roots)?;
            uses.push(a.about());
            for op in &t.operations {
                let d = a.operations.iter().find(|o| o.id == *op);
                can_do.push(format!(
                    "{} {} {op}: {} ({})",
                    t.id,
                    a.version,
                    d.map_or("", |d| d.description.as_str()),
                    effect_label(d.map_or("write", |d| d.effect.as_str()))
                ));
            }
        }
        let name = if p.active.title.is_empty() {
            id
        } else {
            p.active.title.as_str()
        };
        Ok(crate::confirmation::Words {
            title: format!("Let the add-on \u{201c}{name}\u{201d} use other add-ons?"),
            facts: vec![
                format!("version {}", p.active.version),
                format!("from the {} list", p.source.name),
            ],
            summary: crate::confirmation::add_on_says(&p.active.summary),
            callout: Some(Callout {
                tone: Tone::Muted,
                text: format!("Signed by {}.", c.publisher),
            }),
            effects: vec![
                "Calls the operations listed under Details, of add-ons that run as you, with full access to your user account.".into(),
                "Gets each read answered without asking you again.".into(),
                "Asks you first for each change, each start and each call that shows content.".into(),
            ],
            add_on: Some(if name == id {
                format!("{id}, version {}", p.active.version)
            } else {
                format!("{name} ({id}), version {}", p.active.version)
            }),
            can_do,
            uses,
            ..Default::default()
        })
    }

    pub fn allow_imports(
        &mut self,
        id: &str,
        c: &Consent,
        roots: &dyn Roots,
    ) -> Result<(), String> {
        if self.consent_candidate(id, roots)? != *c {
            return Err(format!(
                "{id} or a package it imports changed while it was being confirmed; allow its imports again"
            ));
        }
        let p = self.packages.get_mut(id).expect("a candidate is installed");
        let was = p.consent.replace(Consent {
            confirmed_at: now(),
            ..c.clone()
        });
        if let Err(e) = self.save() {
            if let Some(p) = self.packages.get_mut(id) {
                p.consent = was;
            }
            return Err(e);
        }
        Ok(())
    }

    pub fn revoke_imports(&mut self, id: &str) -> Result<(), String> {
        let p = self
            .packages
            .get_mut(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        let was = p.consent.take();
        if let Err(e) = self.save() {
            if let Some(p) = self.packages.get_mut(id) {
                p.consent = was;
            }
            return Err(e);
        }
        Ok(())
    }

    pub(super) fn drop_consents_naming(&mut self, target: &str) {
        for p in self.packages.values_mut() {
            if p.consent
                .as_ref()
                .is_some_and(|c| c.targets.iter().any(|t| t.id == target))
            {
                p.consent = None;
            }
        }
    }

    pub fn imports_allowed(&self, id: &str, roots: &dyn Roots) -> bool {
        self.packages.get(id).is_some_and(|p| {
            p.consent
                .as_ref()
                .is_some_and(|c| p.curated_signature(id, roots).is_ok_and(|s| c.names(p, s)))
        })
    }

    pub fn main_grant(&self, target: &str, op: &str, roots: &dyn Roots) -> Result<Grant, Refused> {
        let (a, _) = self.admitted_record(target, roots).map_err(unavailable)?;
        jobs::host_only(&a, op)?;
        let op = a
            .operations
            .iter()
            .find(|o| o.id == op)
            .cloned()
            .ok_or_else(|| forbidden(format!("{target} declares no operation {op}")))?;
        Ok(Grant {
            target: a,
            op,
            passes_secrets: false,
        })
    }

    pub fn native_grant(
        &self,
        (caller, sha256, generation): (&str, &str, u64),
        target: &str,
        op: &str,
        roots: &dyn Roots,
    ) -> Result<(Grant, Admitted), Refused> {
        let (c, _) = self.admitted_record(caller, roots).map_err(forbidden)?;
        if c.sha256 != sha256 || c.installed_at != generation {
            return Err(forbidden(format!(
                "{caller} changed since this run of it started: its calls are refused"
            )));
        }
        let i = c
            .imports
            .iter()
            .find(|i| i.package == target && i.operations.iter().any(|o| o == op))
            .ok_or_else(|| forbidden(format!("{caller} does not import {target}'s {op}")))?;
        let a = self.importable(i, roots)?;
        jobs::host_only(&a, op)?;
        let op = a
            .operations
            .iter()
            .find(|o| o.id == op)
            .cloned()
            .ok_or_else(|| forbidden(format!("{target} declares no operation {op}")))?;
        let passes_secrets = i.secrets.contains(&op.id);
        Ok((
            Grant {
                target: a,
                op,
                passes_secrets,
            },
            c,
        ))
    }

    pub fn current_run(
        &self,
        (caller, sha256, generation): (&str, &str, u64),
        roots: &dyn Roots,
    ) -> Result<(), Refused> {
        let (c, _) = self.admitted_record(caller, roots).map_err(forbidden)?;
        if c.sha256 != sha256 || c.installed_at != generation {
            return Err(forbidden(format!(
                "{caller} changed since this run of it started: its requests are refused"
            )));
        }
        Ok(())
    }

    #[cfg(native_stack)]
    pub fn requester(&self, id: &str, roots: &dyn Roots) -> Option<crate::confirmation::Package> {
        let p = self.packages.get(id)?;
        if p.active.tier == "native" {
            return self
                .admitted_record(id, roots)
                .ok()
                .map(|(a, _)| a.package());
        }
        let signer = p.curated_signature(id, roots).map_or_else(
            |_| "Unverified".to_string(),
            |s| format!("{} key {} ({})", s.publisher, s.key_id, s.public_key),
        );
        Some(crate::confirmation::Package {
            id: id.into(),
            source: match &p.source.index {
                Some(index) => format!("registry {} ({index})", p.source.name),
                None => format!("local file {}", p.source.name),
            },
            digest: p.active.sha256.clone(),
            signer,
            contract: format!("app host {HOST_CONTRACT}; app {}", p.active.app_version),
            generation: p.active.installed_at,
        })
    }

    pub fn page_grant(
        &self,
        (caller, sha256): (&str, &str),
        target: &str,
        op: &str,
        roots: &dyn Roots,
    ) -> Result<Grant, Refused> {
        if self.safe_mode {
            return Err(unavailable("the app runs in safe mode".into()));
        }
        let p = self
            .packages
            .get(caller)
            .filter(|p| p.enabled)
            .ok_or_else(|| forbidden(format!("{caller} is not enabled")))?;
        if p.active.sha256 != sha256 {
            return Err(forbidden(format!(
                "this page belongs to a release of {caller} that is no longer active"
            )));
        }
        if p.active.tier == "native" {
            if target != caller {
                return Err(forbidden(format!(
                    "a native tool's page calls only its own tool's operations, not {target}'s"
                )));
            }
            return self.main_grant(target, op, roots);
        }
        let s = p.curated_signature(caller, roots).map_err(|_| {
            forbidden(format!(
                "{caller} is Unverified: only curated first-party web packages may use native imports"
            ))
        })?;
        let i = p
            .active
            .imports
            .iter()
            .find(|i| i.package == target && i.operations.iter().any(|o| o == op))
            .ok_or_else(|| forbidden(format!("{caller} does not import {target}'s {op}")))?;
        let t = p
            .consent
            .as_ref()
            .filter(|c| c.names(p, s))
            .and_then(|c| {
                c.targets
                    .iter()
                    .find(|t| t.id == target && t.operations.iter().any(|o| o == op))
            })
            .ok_or_else(|| {
                forbidden(format!(
                    "{caller}'s native imports are not allowed; allow them on the Add-ons page"
                ))
            })?;
        let a = self.importable(i, roots)?;
        if a.sha256 != t.sha256 || a.installed_at != t.installed_at {
            return Err(forbidden(format!(
                "{target} changed since {caller}'s imports were allowed; allow them again"
            )));
        }
        let op = a
            .operations
            .iter()
            .find(|o| o.id == op)
            .cloned()
            .ok_or_else(|| forbidden(format!("{target} declares no operation {op}")))?;
        Ok(Grant {
            target: a,
            op,
            passes_secrets: false,
        })
    }
}
