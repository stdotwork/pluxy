use super::*;
use crate::artifact::{self, PublisherKeys, Tier, VerifiedDescriptor};

pub trait Roots: PublisherKeys {
    fn configured(&self) -> bool;
    fn curated(&self, source: &str) -> bool;
    fn reserved(&self, publisher: &str) -> bool;
}

impl Roots for crate::trust::TrustStore {
    fn configured(&self) -> bool {
        self.require_native().is_ok()
    }
    fn curated(&self, source: &str) -> bool {
        self.curated_source(source)
    }
    fn reserved(&self, publisher: &str) -> bool {
        self.root_publisher(publisher)
    }
}

pub use crate::access::Signed;

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct OperationDecl {
    pub id: String,
    pub description: String,
    pub input_schema: Value,
    pub output_schema: Value,
    #[serde(default = "imports::write_effect")]
    pub effect: String,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub secrets: BTreeMap<String, String>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct StateDecl {
    pub version: i64,
    pub readable_versions: Vec<i64>,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Trust {
    Verified,
    Bundled,
    Unverified,
}

fn verified() -> Trust {
    Trust::Verified
}

#[derive(Clone, Debug, PartialEq)]
pub enum Basis {
    Verified(Signed),
    Bundled,
    Unverified,
}

impl Basis {
    pub fn trust(&self) -> Trust {
        match self {
            Basis::Verified(_) => Trust::Verified,
            Basis::Bundled => Trust::Bundled,
            Basis::Unverified => Trust::Unverified,
        }
    }

    pub fn signed(&self) -> Option<&Signed> {
        match self {
            Basis::Verified(s) => Some(s),
            _ => None,
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Admission {
    pub sha256: String,
    pub installed_at: u64,
    #[serde(default = "verified")]
    pub trust: Trust,
    pub source: String,
    pub publisher: String,
    pub key_id: String,
    pub public_key: String,
    pub host_contract: i64,
    pub confirmed_at: u64,
}

impl Admission {
    pub(super) fn of(a: &Admitted) -> Admission {
        let s = a.basis.signed();
        Admission {
            sha256: a.sha256.clone(),
            installed_at: a.installed_at,
            trust: a.basis.trust(),
            source: s.map_or_else(|| a.origin(), |s| s.source.clone()),
            publisher: s.map(|s| s.publisher.clone()).unwrap_or_default(),
            key_id: s.map(|s| s.key_id.clone()).unwrap_or_default(),
            public_key: a.public_key().into(),
            host_contract: a.host_contract,
            confirmed_at: super::now(),
        }
    }

    fn fits(&self, basis: &Basis) -> bool {
        let live = basis.trust();
        (self.trust != Trust::Bundled || live == Trust::Bundled)
            && (self.trust != Trust::Verified || live == Trust::Verified)
            && self.public_key == basis.signed().map_or("", |s| s.public_key.as_str())
    }

    fn names(&self, r: &Release) -> bool {
        self.sha256 == r.sha256
            && self.installed_at == r.installed_at
            && match (self.trust, &r.signed) {
                (Trust::Verified, Some(s)) => {
                    s.source == self.source
                        && s.publisher == self.publisher
                        && s.key_id == self.key_id
                }
                (Trust::Verified, None) => false,
                _ => true,
            }
    }
}

impl Package {
    pub(super) fn curated_signature(&self, id: &str, roots: &dyn Roots) -> Result<&Signed, String> {
        self.curated_signature_of(id, &self.active, roots)
    }

    pub(super) fn curated_signature_of<'a>(
        &self,
        id: &str,
        r: &'a Release,
        roots: &dyn Roots,
    ) -> Result<&'a Signed, String> {
        self.curated_signature_for(id, r, roots, &platform())
    }

    pub(super) fn curated_signature_for<'a>(
        &self,
        id: &str,
        r: &'a Release,
        roots: &dyn Roots,
        platform: &str,
    ) -> Result<&'a Signed, String> {
        let s = r
            .signed
            .as_ref()
            .ok_or_else(|| format!("{id} {} has no curated signature", r.version))?;
        if self.source.kind != "registry" || self.source.index.as_deref() != Some(s.source.as_str())
        {
            return Err(format!(
                "{id} is not installed from the curated source it was signed for"
            ));
        }
        let key = roots
            .publisher_key(&s.source, &s.key_id, &s.publisher)
            .map_err(|e| format!("{id}: {e}"))?;
        if hex(key.as_bytes()) != s.public_key {
            return Err(format!(
                "{id}: its root's key for {} is not the key it was signed with",
                s.key_id
            ));
        }
        let sig = artifact::decode_hex::<64>(&s.signature)?;
        let v = artifact::verify_descriptor(&key, s.descriptor.as_bytes(), &sig, platform)
            .map_err(|e| format!("{id}: {e}"))?;
        let d = v.descriptor();
        if d.id != id
            || d.version != r.version
            || d.tier != tier(&r.tier)
            || d.size != r.size
            || d.sha256 != r.sha256
        {
            return Err(format!(
                "{id}: its signed descriptor does not name the installed release"
            ));
        }
        Ok(s)
    }

    pub fn authorized(&self) -> bool {
        self.enabled
            && self
                .admission
                .as_ref()
                .is_some_and(|a| a.names(&self.active))
    }

    pub fn authorized_by(&self, basis: &Basis) -> bool {
        self.authorized()
            && (self.active.tier != "native"
                || self.admission.as_ref().is_some_and(|a| a.fits(basis)))
    }
}

#[derive(Clone, Debug, PartialEq)]
pub struct Admitted {
    pub(super) id: String,
    pub(super) version: String,
    pub(super) sha256: String,
    pub(super) size: u64,
    pub(super) installed_at: u64,
    pub(super) source: Source,
    pub(super) basis: Basis,
    pub(super) dir: PathBuf,
    pub(super) program: PathBuf,
    pub(super) program_sha256: String,
    pub(super) operations: Vec<OperationDecl>,
    pub(super) state: StateDecl,
    pub(super) app_version: i64,
    pub(super) host_contract: i64,
    pub(super) imports: Vec<ImportDecl>,
    pub(super) exports: Option<ExportDecl>,
    pub(super) produces: Vec<ProduceDecl>,
    pub(super) consumes: Vec<ConsumeDecl>,
    pub(super) title: String,
    pub(super) summary: String,
}

impl Admitted {
    pub fn name(&self) -> &str {
        if self.title.is_empty() {
            &self.id
        } else {
            &self.title
        }
    }
    pub fn id(&self) -> &str {
        &self.id
    }
    pub fn version(&self) -> &str {
        &self.version
    }
    pub fn sha256(&self) -> &str {
        &self.sha256
    }
    pub fn size(&self) -> u64 {
        self.size
    }
    pub fn installed_at(&self) -> u64 {
        self.installed_at
    }
    pub fn source(&self) -> &Source {
        &self.source
    }
    pub fn signed(&self) -> Option<&Signed> {
        self.basis.signed()
    }
    pub fn trust(&self) -> Trust {
        self.basis.trust()
    }
    pub fn public_key(&self) -> &str {
        self.basis.signed().map_or("", |s| s.public_key.as_str())
    }
    pub(super) fn origin(&self) -> String {
        self.source
            .index
            .clone()
            .unwrap_or_else(|| self.source.name.clone())
    }
    pub fn dir(&self) -> &Path {
        &self.dir
    }
    pub fn program(&self) -> &Path {
        &self.program
    }
    pub fn program_sha256(&self) -> &str {
        &self.program_sha256
    }
    pub fn operations(&self) -> &[OperationDecl] {
        &self.operations
    }
    pub fn state(&self) -> &StateDecl {
        &self.state
    }
    pub fn app_version(&self) -> i64 {
        self.app_version
    }
    pub fn host_contract(&self) -> i64 {
        self.host_contract
    }
    pub fn imports(&self) -> &[ImportDecl] {
        &self.imports
    }
    pub fn exports(&self) -> Option<&ExportDecl> {
        self.exports.as_ref()
    }
    #[cfg(native_stack)]
    pub fn package(&self) -> crate::confirmation::Package {
        crate::confirmation::Package {
            id: self.id.clone(),
            source: match (&self.basis, self.source.kind.as_str()) {
                (Basis::Verified(s), _) => format!("registry {} ({})", self.source.name, s.source),
                (_, "local") => format!("local file {}", self.source.name),
                _ => format!("registry {} ({})", self.source.name, self.origin()),
            },
            digest: self.sha256.clone(),
            signer: match &self.basis {
                Basis::Verified(s) => {
                    format!("{} key {} ({})", s.publisher, s.key_id, s.public_key)
                }
                Basis::Bundled => crate::confirmation::text::BUNDLED_SIGNER.into(),
                Basis::Unverified => "none: unverified".into(),
            },
            contract: format!(
                "app host {}; app {}; state {}, reads {:?}{}",
                self.host_contract,
                self.app_version,
                self.state.version,
                self.state.readable_versions,
                self.exports
                    .as_ref()
                    .map(|e| format!("; exports contract {}", e.contract))
                    .unwrap_or_default()
            ),
            generation: self.installed_at,
        }
    }
    #[cfg(native_stack)]
    pub fn confirmation(&self) -> crate::confirmation::Action {
        let package = self.package();
        let operations: Vec<String> = self
            .operations
            .iter()
            .map(|o| {
                format!(
                    "{} ({}, {})",
                    o.id,
                    o.description,
                    imports::effect_label(&o.effect)
                )
            })
            .collect();
        crate::confirmation::Action {
            what: format!(
                "Enable native tool {} {}. It has full access to your user account. Operations: {}.{}",
                self.id,
                self.version,
                operations.join(", "),
                imports::listing(&self.imports)
            ) + &jobs::listing(&self.produces, &self.consumes),
            chain: vec![main_window()],
            executor: package,
            native_tool: true,
            files: vec![self.program.clone()],
            launch: None,
            environment: None,
        }
    }
}

impl Admitted {
    #[cfg(native_stack)]
    pub(crate) fn enable_headline(&self) -> crate::confirmation::Words {
        self.turn_on_words(
            format!("Turn on the add-on \u{201c}{}\u{201d}?", self.name()),
            Vec::new(),
        )
    }

    #[cfg(native_stack)]
    pub(crate) fn update_headline(&self, from: &str) -> crate::confirmation::Words {
        self.turn_on_words(
            format!(
                "Update the add-on \u{201c}{}\u{201d} from {from} to {}?",
                self.name(),
                self.version
            ),
            vec![format!(
                "Keeps {from} working until {} is ready.",
                self.version
            )],
        )
    }

    #[cfg(native_stack)]
    pub(crate) fn facts(&self) -> Vec<String> {
        let from = if self.source.kind == "local" {
            format!("from the file {}", self.source.name)
        } else {
            format!("from the {} list", self.source.name)
        };
        vec![format!("version {}", self.version), from]
    }

    #[cfg(native_stack)]
    pub(crate) fn trust_callout(&self) -> Option<crate::confirmation::Callout> {
        use crate::confirmation::{Callout, Tone};
        match &self.basis {
            Basis::Verified(signed) => Some(Callout {
                tone: Tone::Muted,
                text: format!("Signed by {}.", signed.publisher),
            }),
            Basis::Bundled => None,
            Basis::Unverified => Some(Callout {
                tone: Tone::Warn,
                text: crate::confirmation::text::UNVERIFIED.into(),
            }),
        }
    }

    #[cfg(native_stack)]
    pub(crate) fn about(&self) -> String {
        if self.title.is_empty() {
            format!("{}, version {}", self.id, self.version)
        } else {
            format!("{} ({}), version {}", self.title, self.id, self.version)
        }
    }

    #[cfg(native_stack)]
    fn effect_lines(&self) -> Vec<String> {
        [
            (
                "write",
                "Changes files on this computer when you ask it to. Each change asks you first.",
            ),
            (
                "launch",
                "Starts programs when you ask it to. Each start asks you first.",
            ),
            (
                "disclose",
                "Reads content on this computer and shows it when you ask it to. Each time asks you first.",
            ),
            (
                "read",
                "Reads from this computer when you ask it to, without asking each time.",
            ),
        ]
        .into_iter()
        .filter(|(effect, _)| self.operations.iter().any(|o| o.effect == *effect))
        .map(|(_, line)| line.to_string())
        .collect()
    }

    #[cfg(native_stack)]
    fn turn_on_words(&self, title: String, first: Vec<String>) -> crate::confirmation::Words {
        let mut effects = first;
        effects.push(crate::confirmation::text::RUNS_AS_PROGRAM.into());
        effects.extend(self.effect_lines());
        if !self.imports.is_empty() {
            let uses: Vec<&str> = self.imports.iter().map(|i| i.package.as_str()).collect();
            effects.push(format!("Uses these add-ons: {}.", uses.join(", ")));
        }
        crate::confirmation::Words {
            title,
            facts: self.facts(),
            summary: crate::confirmation::add_on_says(&self.summary),
            callout: self.trust_callout(),
            effects,
            add_on: Some(self.about()),
            can_do: self
                .operations
                .iter()
                .map(|o| {
                    format!(
                        "{}: {} ({})",
                        o.id,
                        o.description,
                        imports::effect_label(&o.effect)
                    )
                })
                .collect(),
            uses: imports::uses_lines(&self.imports),
            jobs: self
                .produces
                .iter()
                .map(|p| {
                    format!(
                        "Makes {} jobs (schema {}) with {}",
                        p.kind, p.schema, p.operation
                    )
                })
                .chain(self.consumes.iter().map(|c| {
                    let schemas: Vec<String> = c.schema.iter().map(i64::to_string).collect();
                    format!(
                        "Takes {} jobs (schemas {}) into {}",
                        c.kind,
                        schemas.join(", "),
                        c.deliver
                    )
                }))
                .collect(),
            program_file: true,
            ..Default::default()
        }
    }
}

#[cfg(native_stack)]
pub fn main_window() -> crate::confirmation::Package {
    crate::confirmation::Package {
        id: "main window".into(),
        source: format!("pluxy app {}", env!("CARGO_PKG_VERSION")),
        digest: String::new(),
        signer: String::new(),
        contract: format!("app host {HOST_CONTRACT}"),
        generation: 0,
    }
}

pub struct Signing {
    pub verified: VerifiedDescriptor,
    pub signed: Signed,
}

pub(super) struct Listed<'a> {
    pub key_id: &'a str,
    pub public_key: &'a str,
    pub descriptor: &'a str,
    pub signature: &'a str,
}

fn root_key(
    roots: &dyn Roots,
    source: &str,
    l: &Listed,
    id: &str,
) -> Result<ed25519_dalek::VerifyingKey, String> {
    let publisher = id.split('/').next().unwrap_or_default();
    let key = roots
        .publisher_key(source, l.key_id, publisher)
        .map_err(|e| format!("{id}: {e}"))?;
    if hex(key.as_bytes()) != l.public_key {
        return Err(format!(
            "{id}: the index's public_key is not the key its root names for {}",
            l.key_id
        ));
    }
    Ok(key)
}

fn names(d: &artifact::Descriptor, id: &str, version: &str) -> Result<(), String> {
    if d.id != id || d.version != version {
        return Err(format!(
            "{id} {version}: its signed descriptor names {} {}",
            d.id, d.version
        ));
    }
    Ok(())
}

pub(super) fn check_listed(
    roots: &dyn Roots,
    source: &str,
    l: &Listed,
    platform: &str,
    (id, version): (&str, &str),
) -> Result<(), String> {
    let key = root_key(roots, source, l, id)?;
    let sig = artifact::decode_hex::<64>(l.signature)
        .map_err(|_| format!("{id} {version}: its signature is not 128 lower-case hex digits"))?;
    let v = artifact::verify_descriptor(&key, l.descriptor.as_bytes(), &sig, platform)
        .map_err(|e| format!("{id} {version}: {e}"))?;
    names(v.descriptor(), id, version)
}

fn tier(tier: &str) -> Tier {
    if tier == "native" {
        Tier::Native
    } else {
        Tier::Web
    }
}

pub(super) fn verify(
    roots: &dyn Roots,
    source: &str,
    l: &Listed,
    platform: &str,
    (id, version): (&str, &str),
    bytes: Vec<u8>,
) -> Result<(Signing, Vec<u8>), String> {
    let key = root_key(roots, source, l, id)?;
    let sig = artifact::decode_hex::<64>(l.signature)
        .map_err(|_| format!("{id} {version}: its signature is not 128 lower-case hex digits"))?;
    let checked = artifact::verify_archive(
        &key,
        l.descriptor.as_bytes(),
        &sig,
        platform,
        std::io::Cursor::new(bytes),
    )
    .map_err(|e| format!("{id} {version}: {e}"))?;
    names(checked.descriptor(), id, version)?;
    let (verified, archive) = checked.into_parts();
    Ok((
        Signing {
            verified,
            signed: Signed {
                publisher: id.split('/').next().unwrap_or_default().into(),
                key_id: l.key_id.into(),
                public_key: l.public_key.into(),
                source: source.into(),
                descriptor: l.descriptor.into(),
                signature: l.signature.into(),
            },
        },
        archive.into_inner(),
    ))
}

pub(super) fn native_release(
    r: &mut Release,
    app: &App,
    staged: &Path,
    signed: Option<Signed>,
    platform: &str,
    executables: &BTreeSet<String>,
) -> Result<(), String> {
    let program = app
        .programs
        .as_ref()
        .and_then(|p| p.get(platform))
        .ok_or_else(|| format!("{} has no program for {platform}", r.version))?;
    if !store_path(program) {
        return Err(format!(
            "program {program:?} must be a file inside the package"
        ));
    }
    r.tree = hash_files(staged, MAX_ENTRIES, MAX_UNPACKED, "the package")?;
    let meta = fs::symlink_metadata(staged.join(program));
    let foreign = platform != super::platform();
    let linux = platform.starts_with("linux/")
        && meta.as_ref().is_ok_and(|m| m.is_file())
        && executables.contains(program.as_str());
    #[cfg(unix)]
    let executable = !foreign
        && meta.is_ok_and(|m| {
            use std::os::unix::fs::PermissionsExt;
            m.is_file() && m.permissions().mode() & 0o111 != 0
        });
    #[cfg(windows)]
    let executable = !foreign && meta.is_ok_and(|m| m.is_file()) && {
        let path = staged.join(program);
        let f = fs::File::open(&path).map_err(|e| format!("program {program}: {e}"))?;
        crate::owned::windows::image(&f, &path)?;
        true
    };
    #[cfg(not(any(unix, windows)))]
    let executable = !foreign && meta.is_ok_and(|m| m.is_file());
    let executable = if foreign { linux } else { executable };
    if !r.tree.contains_key(program) || !executable {
        return Err(format!(
            "program {program} is not an executable file in the package"
        ));
    }
    r.tier = "native".into();
    r.signed = signed;
    r.program = Some(program.clone());
    r.operations = app
        .operations
        .iter()
        .flatten()
        .map(|o| OperationDecl {
            id: o.id.clone(),
            description: o.description.clone(),
            input_schema: o.input_schema.clone(),
            output_schema: o.output_schema.clone(),
            effect: o.effect.clone().unwrap_or_else(imports::write_effect),
            secrets: o.secrets.clone().unwrap_or_default(),
        })
        .collect();
    r.exports = app.exports.as_ref().map(|e| ExportDecl {
        contract: e.contract.unwrap_or_default(),
        operations: e.operations.clone(),
    });
    r.state = app.state.as_ref().map(|s| StateDecl {
        version: s.version,
        readable_versions: s.readable_versions.clone(),
    });
    r.environments = app.environments.clone().unwrap_or_default();
    Ok(())
}

pub(super) fn verify_tree(dir: &Path, want: &BTreeMap<String, String>) -> Result<(), String> {
    let got = hash_files(dir, MAX_ENTRIES, MAX_UNPACKED, "the installed package")?;
    if got != *want {
        return Err(format!(
            "the files in {} changed since they were installed",
            dir.display()
        ));
    }
    Ok(())
}

impl Catalog {
    fn native_record(&self, id: &str, roots: &dyn Roots) -> Result<(Admitted, Tree), String> {
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        self.release_record(id, p, &p.active, roots)
    }

    pub(super) fn release_record(
        &self,
        id: &str,
        p: &Package,
        r: &Release,
        roots: &dyn Roots,
    ) -> Result<(Admitted, Tree), String> {
        self.release_record_for(id, p, r, roots, &platform())
    }

    fn release_record_for(
        &self,
        id: &str,
        p: &Package,
        r: &Release,
        roots: &dyn Roots,
        platform: &str,
    ) -> Result<(Admitted, Tree), String> {
        if r.tier != "native" {
            return Err(format!("{id} is not a native tool"));
        }
        let basis = self.basis_for(id, p, r, roots, platform);
        if !r.host_versions.contains(&HOST_CONTRACT) {
            return Err(format!(
                "{id} {} needs app host contract {:?}; this app speaks host contract {HOST_CONTRACT}",
                r.version, r.host_versions
            ));
        }
        let state = r
            .state
            .clone()
            .ok_or_else(|| format!("{id} {} declares no state versions", r.version))?;
        let (program, program_sha256) = r
            .program
            .as_ref()
            .and_then(|x| r.tree.get(x).map(|h| (x, h.clone())))
            .ok_or_else(|| {
                if platform == super::platform() {
                    format!("{id} {} has no program for this computer", r.version)
                } else {
                    format!("{id} {} has no program for {platform}", r.version)
                }
            })?;
        let dir = self.dirs.store().join(&r.sha256);
        let a = Admitted {
            id: id.into(),
            version: r.version.clone(),
            sha256: r.sha256.clone(),
            size: r.size,
            installed_at: r.installed_at,
            source: p.source.clone(),
            basis,
            program: dir.join(program),
            program_sha256,
            dir,
            operations: r.operations.clone(),
            state,
            app_version: r.app_version,
            host_contract: HOST_CONTRACT,
            imports: r.imports.clone(),
            exports: r.exports.clone(),
            produces: r.produces.clone(),
            consumes: r.consumes.clone(),
            title: r.title.clone(),
            summary: r.summary.clone(),
        };
        Ok((a, r.tree.clone()))
    }

    pub(super) fn native_candidate_record(
        &self,
        id: &str,
        roots: &dyn Roots,
    ) -> Result<(Admitted, Tree), String> {
        if self.safe_mode {
            return Err("the app runs in safe mode: no native tool is enabled".into());
        }
        if self.packages.get(id).is_some_and(|p| p.enabled)
            && self.admitted_record(id, roots).is_ok()
        {
            return Err(format!("{id} is enabled already"));
        }
        let (a, tree) = self.native_record(id, roots)?;
        self.dependencies(id, &a.imports, roots)?;
        Ok((a, tree))
    }

    pub fn admit_checked(&mut self, a: &Admitted, roots: &dyn Roots) -> Result<(), String> {
        if self.safe_mode {
            return Err("the app runs in safe mode: no native tool is enabled".into());
        }
        let (now, _) = self.native_record(&a.id, roots)?;
        if now != *a {
            return Err(format!(
                "{} changed while it was being confirmed; enable it again",
                a.id
            ));
        }
        self.dependencies(&a.id, &a.imports, roots)?;
        let p = self
            .packages
            .get_mut(&a.id)
            .ok_or_else(|| format!("{} is not installed on this device", a.id))?;
        let was = (p.enabled, p.admission.take());
        p.enabled = true;
        p.admission = Some(Admission::of(a));
        if let Err(e) = self.save() {
            if let Some(p) = self.packages.get_mut(&a.id) {
                (p.enabled, p.admission) = was;
            }
            return Err(e);
        }
        Ok(())
    }

    pub fn admitted(&self, id: &str, roots: &dyn Roots) -> Result<Admitted, String> {
        let (a, tree) = self.admitted_record(id, roots)?;
        verify_tree(&a.dir, &tree)?;
        Ok(a)
    }

    pub(super) fn admitted_record(
        &self,
        id: &str,
        roots: &dyn Roots,
    ) -> Result<(Admitted, Tree), String> {
        if self.safe_mode {
            return Err("the app runs in safe mode: no native tool is admitted".into());
        }
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if !p.enabled {
            return Err(format!("{id} is disabled"));
        }
        let admission = p
            .admission
            .as_ref()
            .filter(|a| a.names(&p.active))
            .ok_or_else(|| {
                format!(
                    "{id} {} has no native confirmation for its active release",
                    p.active.version
                )
            })?;
        let (a, tree) = self.native_record(id, roots)?;
        if admission.trust == Trust::Bundled && a.trust() != Trust::Bundled {
            return Err(format!(
                "{id} {} no longer comes with this copy of pluxy; turn it on again",
                a.version
            ));
        }
        if admission.trust == Trust::Verified && a.trust() != Trust::Verified {
            p.curated_signature(id, roots)?;
        }
        if !admission.fits(&a.basis) || admission.host_contract != a.host_contract {
            return Err(format!(
                "{id}'s signing key or host contract changed since it was confirmed; enable it again"
            ));
        }
        Ok((a, tree))
    }
}

type Tree = BTreeMap<String, String>;

pub(super) fn checked_unlocked(
    catalog: &std::sync::Mutex<Catalog>,
    read: impl Fn(&Catalog) -> Result<(Admitted, Tree), String>,
) -> Result<Admitted, String> {
    let (a, tree) = read(&catalog.lock().unwrap())?;
    verify_tree(&a.dir, &tree)?;
    let (again, _) = read(&catalog.lock().unwrap())?;
    if again != a {
        return Err(format!(
            "{} changed while its files were checked; try again",
            a.id
        ));
    }
    Ok(a)
}

pub fn admitted_unlocked(
    catalog: &std::sync::Mutex<Catalog>,
    id: &str,
    roots: &dyn Roots,
) -> Result<Admitted, String> {
    checked_unlocked(catalog, |c| c.admitted_record(id, roots))
}

pub fn native_candidate_unlocked(
    catalog: &std::sync::Mutex<Catalog>,
    id: &str,
    roots: &dyn Roots,
) -> Result<Admitted, String> {
    checked_unlocked(catalog, |c| c.native_candidate_record(id, roots))
}

const WSL_PLATFORMS: &[&str] = &["linux/amd64", "linux/arm64"];

#[derive(Clone, Debug, PartialEq)]
pub struct LinuxTarget {
    id: String,
    platform: String,
    source: Source,
    active: Release,
    signed: Signed,
}

#[derive(Debug)]
pub struct LinuxCandidate {
    target: LinuxTarget,
    pub(super) candidate: Candidate,
}

impl LinuxCandidate {
    pub fn id(&self) -> &str {
        &self.target.id
    }
    pub fn platform(&self) -> &str {
        &self.target.platform
    }
    pub fn version(&self) -> &str {
        &self.candidate.release.version
    }
    pub fn sha256(&self) -> &str {
        &self.candidate.release.sha256
    }

    #[cfg(native_stack)]
    pub fn confirmation(&self) -> crate::confirmation::Action {
        let r = &self.candidate.release;
        let s = &self.target.signed;
        crate::confirmation::Action {
            what: format!(
                "Install the Linux build of {} {} ({}, SHA-256 {}) to run it in WSL",
                self.target.id, r.version, self.target.platform, r.sha256
            ),
            chain: vec![main_window()],
            executor: crate::confirmation::Package {
                id: self.target.id.clone(),
                source: format!("registry {} ({})", self.target.source.name, s.source),
                digest: r.sha256.clone(),
                signer: format!("{} key {} ({})", s.publisher, s.key_id, s.public_key),
                contract: format!("app host {HOST_CONTRACT}; app {}", r.app_version),
                generation: r.installed_at,
            },
            native_tool: true,
            files: vec![],
            launch: None,
            environment: None,
        }
    }

    #[cfg(native_stack)]
    pub(crate) fn words(&self) -> crate::confirmation::Words {
        use crate::confirmation::{Callout, Tone};
        let r = &self.candidate.release;
        let s = &self.target.signed;
        crate::confirmation::Words {
            title: format!("Install the Linux build of {} for WSL?", self.target.id),
            facts: vec![
                format!("version {}", r.version),
                format!("for {}", self.target.platform),
                format!("from the {} list", self.target.source.name),
            ],
            summary: crate::confirmation::add_on_says(&r.summary),
            callout: Some(Callout {
                tone: Tone::Muted,
                text: format!("Signed by {}.", s.publisher),
            }),
            effects: vec![
                format!(
                    "Installs its Linux build for {}, to run it in WSL.",
                    self.target.platform
                ),
                crate::confirmation::text::RUNS_AS_YOU.into(),
            ],
            add_on: Some(format!("{}, version {}", self.target.id, r.version)),
            ..Default::default()
        }
    }
}

fn same_declarations(a: &Release, b: &Release) -> bool {
    (
        a.app_version,
        &a.operations,
        &a.state,
        &a.imports,
        &a.exports,
        &a.produces,
        &a.consumes,
        &a.environments,
    ) == (
        b.app_version,
        &b.operations,
        &b.state,
        &b.imports,
        &b.exports,
        &b.produces,
        &b.consumes,
        &b.environments,
    )
}

fn same_signer(s: &Signed, t: &Signed) -> bool {
    (&s.publisher, &s.key_id, &s.source) == (&t.publisher, &t.key_id, &t.source)
}

pub fn stage_linux(
    dirs: &Dirs,
    roots: &dyn Roots,
    t: &LinuxTarget,
) -> Result<LinuxCandidate, String> {
    let (id, platform, version) = (&t.id, &t.platform, &t.active.version);
    let name = &t.source.name;
    let r = registries(dirs)?
        .into_iter()
        .find(|r| &r.name == name && t.source.index.as_deref() == Some(r.url.as_str()))
        .ok_or_else(|| {
            format!("registry {name} no longer has the index {id} was installed from")
        })?;
    let (index, base) = read_index(&r)?;
    let a = index
        .packages
        .get(id.as_str())
        .and_then(|p| p.releases.iter().find(|x| &x.version == version))
        .and_then(|x| x.artifacts.get(platform.as_str()))
        .ok_or_else(|| format!("registry {name} lists no {id} {version} for {platform}"))?;
    let l = to_verify(roots, &r, id, version, a)?.ok_or_else(|| {
        format!("{id} {version} for {platform}: registry {name} lists no curated signature for it")
    })?;
    let bytes = fetch_artifact(&base, a)?;
    let (signing, bytes) = verify(roots, &r.url, &l, platform, (id, version), bytes)?;
    if !same_signer(&signing.signed, &t.signed) {
        return Err(format!(
            "{id} {version} for {platform} is signed by {} key {}, not by the signer of the installed release",
            signing.signed.publisher, signing.signed.key_id
        ));
    }
    let c = stage_signed(
        dirs,
        &bytes,
        t.source.clone(),
        Some(&Expect {
            id: id.clone(),
            version: version.clone(),
            sha256: a.sha256.to_ascii_lowercase(),
            size: a.size,
        }),
        Some(signing),
        roots,
        platform,
    )?;
    let rel = &c.release;
    if rel.tier != "native" {
        return Err(format!(
            "{id} {version} for {platform} is not a native tool"
        ));
    }
    if !rel.environments.iter().any(|e| e == "wsl") {
        return Err(format!("{id} {version} for {platform} does not run in WSL"));
    }
    if !same_declarations(rel, &t.active) {
        return Err(format!(
            "{id} {version} for {platform} declares other operations, state, imports, exports, jobs or environments than the installed release"
        ));
    }
    Ok(LinuxCandidate {
        target: t.clone(),
        candidate: c,
    })
}

impl Catalog {
    pub fn runs_in_wsl(&self, id: &str) -> bool {
        self.packages
            .get(id)
            .is_some_and(|p| p.active.environments.iter().any(|e| e == "wsl"))
    }

    pub fn linux_target(
        &self,
        id: &str,
        platform: &str,
        roots: &dyn Roots,
    ) -> Result<LinuxTarget, String> {
        if !WSL_PLATFORMS.contains(&platform) {
            return Err(format!(
                "{platform} is not a platform WSL runs (linux/amd64 or linux/arm64)"
            ));
        }
        if self.safe_mode {
            return Err("the app runs in safe mode: no native tool is admitted".into());
        }
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if !self.runs_in_wsl(id) {
            return Err(format!("{id} does not run in WSL"));
        }
        let (a, _) = self.admitted_record(id, roots)?;
        let signed = a.basis.signed().cloned().ok_or_else(|| {
            format!(
                "{id} is not verified: its Linux build for WSL installs only for a verified add-on"
            )
        })?;
        Ok(LinuxTarget {
            id: id.into(),
            platform: platform.into(),
            source: p.source.clone(),
            active: p.active.clone(),
            signed,
        })
    }

    pub fn commit_linux(&mut self, c: LinuxCandidate, roots: &dyn Roots) -> Result<(), String> {
        let result = self.commit_linux_inner(&c, roots);
        if let Err(e) = remove_tree(&c.candidate.staged) {
            self.cleanup.push(format!("could not delete {e}"));
        }
        if result.is_err() {
            self.collect();
        }
        result
    }

    fn commit_linux_inner(&mut self, c: &LinuxCandidate, roots: &dyn Roots) -> Result<(), String> {
        let (id, platform) = (c.id(), c.platform());
        if self.linux_target(id, platform, roots)? != c.target {
            return Err(format!(
                "{id} changed while its Linux build was being confirmed; install it again"
            ));
        }
        verify_tree(&c.candidate.staged, &c.candidate.release.tree)?;
        self.place(&c.candidate)?;
        let p = self.packages.get_mut(id).unwrap();
        let was = p.linux.insert(platform.into(), c.candidate.release.clone());
        if let Err(e) = self.save() {
            let p = self.packages.get_mut(id).unwrap();
            match was {
                Some(r) => p.linux.insert(platform.into(), r),
                None => p.linux.remove(platform),
            };
            return Err(e);
        }
        self.collect();
        Ok(())
    }

    pub(super) fn admitted_linux_record(
        &self,
        id: &str,
        platform: &str,
        roots: &dyn Roots,
    ) -> Result<(Admitted, Tree), String> {
        if self.safe_mode {
            return Err("the app runs in safe mode: no native tool is admitted".into());
        }
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if !self.runs_in_wsl(id) {
            return Err(format!("{id} does not run in WSL"));
        }
        let (active, _) = self.admitted_record(id, roots)?;
        let r = p
            .linux
            .get(platform)
            .filter(|r| r.version == p.active.version)
            .ok_or_else(|| {
                format!("{id}'s Linux build for {platform} is not installed: install it for WSL")
            })?;
        p.curated_signature_for(id, r, roots, platform)?;
        let (a, tree) = self.release_record_for(id, p, r, roots, platform)?;
        let signers = a.basis.signed().zip(active.basis.signed());
        if !signers.is_some_and(|(a, b)| same_signer(a, b)) {
            return Err(format!(
                "{id}'s Linux build for {platform} is not signed by the signer of its active release: install it for WSL again"
            ));
        }
        Ok((a, tree))
    }
}

pub fn admitted_linux_unlocked(
    catalog: &std::sync::Mutex<Catalog>,
    id: &str,
    platform: &str,
    roots: &dyn Roots,
) -> Result<Admitted, String> {
    checked_unlocked(catalog, |c| c.admitted_linux_record(id, platform, roots))
}
