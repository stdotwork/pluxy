use crate::artifact::hex;
#[cfg(native_stack)]
pub use admission::main_window;
pub use admission::{
    admitted_linux_unlocked, admitted_unlocked, native_candidate_unlocked, stage_linux, Admission,
    Admitted, Basis, LinuxCandidate, LinuxTarget, OperationDecl, Roots, Signed, StateDecl, Trust,
};
pub use bundled::{Bundled, BUNDLED};
pub use imports::{Consent, ConsentTarget, ExportDecl, Grant, ImportDecl, Refused, LAUNCH_FIELDS};
pub use jobs::{ConsumeDecl, JobGrant, ProduceDecl, Registration};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::collections::{BTreeMap, BTreeSet};
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime, UNIX_EPOCH};
pub use swap::Swap;

pub const ASSET_SCHEME: &str = "pluxy-app";
pub const HOST_CONTRACT: i64 = 0;
const RESERVED: &[&str] = &["pluxy"];
const MAX_UNPACKED: u64 = 512 << 20;
const MAX_ENTRIES: usize = 10_000;
const MAX_ARCHIVE: u64 = 512 << 20;
const MAX_INDEX: u64 = 8 << 20;
const MAX_MANIFEST: u64 = 1 << 20;
const MAX_UI_FILES: usize = 1000;
const MAX_UI_BYTES: u64 = 32 << 20;
const MAX_PAGES: usize = 20;
const MANIFEST: &str = "pluxy-extension.json";
const ASIDE: &str = "catalog.json.corrupt-";

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Source {
    pub kind: String,
    pub name: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub index: Option<String>,
}

impl Source {
    fn same(&self, other: &Source) -> bool {
        self.kind == other.kind
            && (self.kind == "local"
                || match (&self.index, &other.index) {
                    (Some(a), Some(b)) => a == b,
                    (None, None) => self.name == other.name,
                    _ => false,
                })
    }
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Page {
    pub id: String,
    pub title: String,
    pub short: String,
    pub path: String,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Release {
    pub version: String,
    pub sha256: String,
    pub size: u64,
    pub installed_at: u64,
    pub manifest_version: i64,
    pub app_version: i64,
    pub host_versions: Vec<i64>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ui_version: Option<i64>,
    #[serde(default)]
    pub ui_dir: String,
    #[serde(default)]
    pub pages: Vec<Page>,
    #[serde(default)]
    pub files: BTreeMap<String, String>,
    #[serde(default)]
    pub resources: Vec<String>,
    #[serde(default)]
    pub declared: Vec<crate::access::Declared>,
    #[serde(default)]
    pub settings: bool,
    #[serde(default = "web")]
    pub tier: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub signed: Option<Signed>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub program: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub operations: Vec<OperationDecl>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub state: Option<StateDecl>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub tree: BTreeMap<String, String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub imports: Vec<ImportDecl>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub exports: Option<ExportDecl>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub produces: Vec<ProduceDecl>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub consumes: Vec<ConsumeDecl>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub environments: Vec<String>,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub title: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub summary: String,
}

fn web() -> String {
    "web".into()
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Package {
    pub enabled: bool,
    pub source: Source,
    pub active: Release,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub last_good: Option<Release>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub admission: Option<Admission>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub consent: Option<Consent>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub linux: BTreeMap<String, Release>,
}

const NATIVE_CATALOG: u32 = 1;

#[derive(Default, Serialize, Deserialize)]
struct Saved {
    version: u32,
    packages: BTreeMap<String, Package>,
}

impl Saved {
    fn drop_consents_naming(&mut self, target: &str) {
        for p in self.packages.values_mut() {
            if p.consent
                .as_ref()
                .is_some_and(|c| c.targets.iter().any(|t| t.id == target))
            {
                p.consent = None;
            }
        }
    }
}

#[derive(Clone, Debug)]
pub struct Dirs {
    pub root: PathBuf,
    pub registries: PathBuf,
    pub bundled: Option<Bundled>,
}

impl Dirs {
    fn store(&self) -> PathBuf {
        self.root.join("store")
    }
    fn staging(&self) -> PathBuf {
        self.root.join("staging")
    }
    fn catalog(&self) -> PathBuf {
        self.root.join("catalog.json")
    }

    fn move_catalog_aside(&self, at: u64) -> std::io::Result<PathBuf> {
        let catalog = self.catalog();
        let directory = fs::symlink_metadata(&catalog)?.is_dir();
        let mut aside = self.root.join(format!("{ASIDE}{at}"));
        let mut n = 0;
        loop {
            let reserved = if directory {
                fs::create_dir(&aside)
            } else {
                fs::File::create_new(&aside).map(drop)
            };
            match reserved {
                Ok(()) => break,
                Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => {
                    n += 1;
                    aside = self.root.join(format!("{ASIDE}{at}-{n}"));
                }
                Err(e) => return Err(e),
            }
        }
        let dest = if directory {
            aside.join("catalog.json")
        } else {
            aside.clone()
        };
        if let Err(e) = fs::rename(catalog, &dest) {
            let _ = if directory {
                fs::remove_dir(aside)
            } else {
                fs::remove_file(aside)
            };
            return Err(e);
        }
        Ok(aside)
    }
}

pub struct Catalog {
    pub dirs: Dirs,
    pub safe_mode: bool,
    packages: BTreeMap<String, Package>,
    pub warning: Option<String>,
    keep_store: bool,
    locked: Option<String>,
    cleanup: Vec<String>,
    holding: BTreeMap<String, String>,
}

#[derive(Clone, Debug, Serialize)]
pub struct PageView {
    pub id: String,
    pub title: String,
    pub short: String,
    pub url: String,
}

#[derive(Clone, Debug, Serialize)]
pub struct ReleaseView {
    pub version: String,
    pub sha256: String,
    pub size: u64,
    pub installed_at: u64,
    pub manifest_version: i64,
    pub app_version: i64,
    pub host_versions: Vec<i64>,
    pub ui_version: Option<i64>,
    pub pages: Vec<PageView>,
    pub resources: Vec<String>,
    pub declared: Vec<crate::access::Declared>,
    pub settings: bool,
    pub tier: String,
    pub operations: Vec<(String, String, String)>,
    pub imports: Vec<ImportDecl>,
    pub exports: Option<ExportDecl>,
    pub signer: Option<SignerView>,
}

#[derive(Clone, Debug, Serialize)]
pub struct SignerView {
    pub publisher: String,
    pub key_id: String,
    pub public_key: String,
    pub source: String,
    pub approved: bool,
    pub access: bool,
}

#[derive(Clone, Debug, Serialize)]
pub struct PackageView {
    pub id: String,
    pub enabled: bool,
    pub trust: Trust,
    pub tier: String,
    pub authorized: bool,
    pub imports_allowed: bool,
    pub source: Source,
    pub active: ReleaseView,
    pub last_good: Option<ReleaseView>,
}

#[derive(Clone, Debug, Serialize)]
pub struct View {
    pub safe_mode: bool,
    pub packages: Vec<PackageView>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub warning: Option<String>,
}

pub fn asset_url(id: &str, digest: &str, file: &str) -> String {
    let mut u = url::Url::parse(&asset_base()).expect("the asset scheme's root");
    u.path_segments_mut()
        .expect("the asset scheme's root has a path")
        .pop_if_empty()
        .extend(id.split('/'))
        .push(digest)
        .extend(file.split('/'));
    u.into()
}

fn decode_part(s: &str) -> Option<String> {
    let b = s.as_bytes();
    let mut out = Vec::with_capacity(b.len());
    let mut i = 0;
    while i < b.len() {
        if b[i] == b'%' {
            let h = s.get(i + 1..i + 3)?;
            if !h.bytes().all(|c| c.is_ascii_hexdigit()) {
                return None;
            }
            out.push(u8::from_str_radix(h, 16).ok()?);
            i += 3;
        } else {
            out.push(b[i]);
            i += 1;
        }
    }
    let s = String::from_utf8(out).ok()?;
    (!s.contains(['/', '\\', '\0'])).then_some(s)
}

pub fn asset_request(folder: &str, request_path: &str) -> Option<(String, String, String)> {
    let folder = url::Url::parse(folder).ok()?.path().to_string();
    let file = request_path.strip_prefix(&folder)?;
    let mut parts = folder.trim_matches('/').splitn(3, '/');
    let id = format!("{}/{}", parts.next()?, parts.next()?);
    let digest = parts.next()?.to_string();
    let file = file
        .split('/')
        .map(decode_part)
        .collect::<Option<Vec<_>>>()?
        .join("/");
    Some((id, digest, file))
}

pub fn asset_base() -> String {
    #[cfg(any(windows, target_os = "android"))]
    return format!("http://{ASSET_SCHEME}.localhost/");
    #[cfg(not(any(windows, target_os = "android")))]
    format!("{ASSET_SCHEME}://localhost/")
}

fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0)
}

fn for_access<'a>(id: &str, r: &'a Release, roots: &dyn Roots) -> Option<&'a Signed> {
    r.signed
        .as_ref()
        .filter(|_| r.tier == "web" && reserved(id, roots).is_none())
}

fn release_view(
    id: &str,
    r: &Release,
    roots: &dyn Roots,
    approved: &dyn Fn(&Signed) -> bool,
) -> ReleaseView {
    ReleaseView {
        version: r.version.clone(),
        sha256: r.sha256.clone(),
        size: r.size,
        installed_at: r.installed_at,
        manifest_version: r.manifest_version,
        app_version: r.app_version,
        host_versions: r.host_versions.clone(),
        ui_version: r.ui_version,
        pages: r
            .pages
            .iter()
            .map(|p| PageView {
                id: p.id.clone(),
                title: p.title.clone(),
                short: p.short.clone(),
                url: asset_url(id, &r.sha256, &p.path),
            })
            .collect(),
        resources: r.resources.clone(),
        declared: r.declared.clone(),
        settings: r.settings,
        tier: r.tier.clone(),
        operations: r
            .operations
            .iter()
            .map(|o| {
                (
                    o.id.clone(),
                    o.description.clone(),
                    imports::effect_label(&o.effect).to_string(),
                )
            })
            .collect(),
        signer: r.signed.as_ref().map(|s| SignerView {
            publisher: s.publisher.clone(),
            key_id: s.key_id.clone(),
            public_key: s.public_key.clone(),
            source: s.source.clone(),
            approved: approved(s),
            access: for_access(id, r, roots).is_some(),
        }),
        imports: r.imports.clone(),
        exports: r.exports.clone(),
    }
}

#[cfg(unix)]
fn private_dir(p: &Path) -> Result<(), String> {
    use std::os::unix::fs::{DirBuilderExt, PermissionsExt};
    fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(p)
        .map_err(|e| format!("{}: {e}", p.display()))?;
    fs::set_permissions(p, fs::Permissions::from_mode(0o700))
        .map_err(|e| format!("{}: {e}", p.display()))?;
    #[cfg(target_os = "macos")]
    fs::File::open(p)
        .and_then(|d| crate::private_macos::clear_entries(&d))
        .map_err(|e| format!("{}: {e}", p.display()))?;
    Ok(())
}
#[cfg(windows)]
fn private_dir(p: &Path) -> Result<(), String> {
    crate::private_windows::create_private_dir_all(p).map_err(|e| format!("{}: {e}", p.display()))
}

fn remove_tree(p: &Path) -> Result<(), String> {
    #[cfg(windows)]
    {
        use crate::private_windows::{make_private, open_for_access_list};
        fn writable(p: &Path, folder: bool) {
            if let Ok(f) = open_for_access_list(p, folder) {
                let _ = make_private(&f, folder);
            }
            if folder {
                if let Ok(entries) = fs::read_dir(p) {
                    for e in entries.flatten() {
                        if let Ok(t) = e.file_type() {
                            if !t.is_symlink() {
                                writable(&e.path(), t.is_dir());
                            }
                        }
                    }
                }
            }
        }
        writable(p, true);
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fn writable(p: &Path) {
            if let Ok(m) = fs::symlink_metadata(p) {
                if m.is_dir() {
                    let _ = fs::set_permissions(p, fs::Permissions::from_mode(0o700));
                    if let Ok(entries) = fs::read_dir(p) {
                        for e in entries.flatten() {
                            writable(&e.path());
                        }
                    }
                }
            }
        }
        writable(p);
    }
    match fs::remove_dir_all(p) {
        Err(e) if e.kind() != std::io::ErrorKind::NotFound => Err(format!("{}: {e}", p.display())),
        _ => Ok(()),
    }
}

fn freeze(dir: &Path, root: bool) -> Result<(), String> {
    for e in fs::read_dir(dir).map_err(|e| format!("{}: {e}", dir.display()))? {
        let e = e.map_err(|e| format!("{}: {e}", dir.display()))?;
        if e.file_type().map_err(|e| e.to_string())?.is_dir() {
            freeze(&e.path(), true)?;
        } else {
            #[cfg(windows)]
            crate::private_windows::open_for_access_list(&e.path(), false)
                .and_then(|f| crate::private_windows::make_read_only(&f, false))
                .map_err(|err| format!("{}: {err}", e.path().display()))?;
        }
    }
    #[cfg(windows)]
    if root {
        crate::private_windows::open_for_access_list(dir, true)
            .and_then(|f| crate::private_windows::make_read_only(&f, true))
            .map_err(|e| format!("{}: {e}", dir.display()))?;
    }
    #[cfg(unix)]
    if root {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(dir, fs::Permissions::from_mode(0o500))
            .map_err(|e| format!("{}: {e}", dir.display()))?;
    }
    #[cfg(not(any(unix, windows)))]
    let _ = root;
    sync_dir(dir)
}

fn sync_dir(dir: &Path) -> Result<(), String> {
    #[cfg(unix)]
    fs::File::open(dir)
        .and_then(|f| crate::vault::sync_folder(&f))
        .map_err(|e| format!("{}: {e}", dir.display()))?;
    #[cfg(not(unix))]
    let _ = dir;
    Ok(())
}

fn write_private(path: &Path, bytes: &[u8]) -> Result<Option<String>, String> {
    crate::managed::write_private(path, bytes).map_err(|e| format!("{}: {e}", path.display()))?;
    Ok(sync_dir(path.parent().unwrap_or(Path::new(".")))
        .err()
        .map(|e| format!("{} was saved, but not flushed to disk: {e}", path.display())))
}

impl Catalog {
    pub fn open(dirs: Dirs, safe_mode: bool, roots: &dyn Roots) -> Catalog {
        let mut warning = None;
        let mut locked = None;
        let read = match fs::read(dirs.catalog()) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(BTreeMap::new()),
            Err(e) => Err(e.to_string()),
            Ok(b) => match serde_json::from_slice::<Saved>(&b) {
                Ok(s) if s.version == 0 || s.version == NATIVE_CATALOG => Ok(s.packages),
                Ok(s) => Err(format!("version {} is not supported", s.version)),
                Err(e) => Err(e.to_string()),
            },
        };
        let failed = read.is_err();
        let packages = read.unwrap_or_else(|why| {
            warning = Some(match dirs.move_catalog_aside(now()) {
                Ok(aside) => format!(
                    "this device's extension catalog could not be read ({why}); it was moved to {}",
                    aside.display()
                ),
                Err(e) => {
                    let w = format!(
                        "this device's extension catalog could not be read ({why}) or moved aside ({e}); nothing on this device can be changed until {} is fixed or removed",
                        dirs.catalog().display()
                    );
                    locked = Some(w.clone());
                    w
                }
            });
            BTreeMap::new()
        });
        let aside = match fs::read_dir(&dirs.root) {
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
            Err(e) => Err(e.to_string()),
            Ok(entries) => entries
                .map(|e| e.map(|e| e.path()))
                .find(|e| {
                    e.as_ref().map_or(true, |p| {
                        p.file_name()
                            .is_some_and(|n| n.to_string_lossy().starts_with(ASIDE))
                    })
                })
                .transpose()
                .map_err(|e| e.to_string()),
        };
        let keep_store = failed || !matches!(aside, Ok(None));
        if warning.is_none() {
            match &aside {
                Ok(Some(a)) => warning = Some(format!(
                    "a damaged catalog of this device's extensions is kept at {}; the releases it may name are kept until it is removed",
                    a.display()
                )),
                Err(e) => warning = Some(format!(
                    "{} could not be listed ({e}); no release is deleted until it can be",
                    dirs.root.display()
                )),
                Ok(None) => {}
            }
        }
        let mut c = Catalog {
            dirs,
            safe_mode,
            packages,
            warning,
            keep_store,
            holding: BTreeMap::new(),
            locked,
            cleanup: vec![],
        };
        let held: Vec<String> = c
            .packages
            .iter_mut()
            .filter_map(|(id, p)| {
                let why = held(id, p, roots).filter(|_| p.enabled)?;
                p.enabled = false;
                Some(why)
            })
            .collect();
        if !held.is_empty() {
            let held = held.join("; ");
            c.warning = Some(match c.warning.take() {
                Some(w) => format!("{w}; {held}"),
                None => held,
            });
        }
        if let Err(e) = remove_tree(&c.dirs.staging()) {
            c.cleanup.push(format!("could not delete {e}"));
        }
        c.collect();
        if let Some(left) = c.take_cleanup() {
            c.warning = Some(match c.warning.take() {
                Some(w) => format!("{w}; {left}"),
                None => left,
            });
        }
        c
    }

    pub fn take_cleanup(&mut self) -> Option<String> {
        (!self.cleanup.is_empty()).then(|| std::mem::take(&mut self.cleanup).join("; "))
    }

    pub fn view(&self, roots: &dyn Roots) -> View {
        self.view_with(roots, &|_| false)
    }

    pub fn view_with(&self, roots: &dyn Roots, approved: &dyn Fn(&Signed) -> bool) -> View {
        View {
            safe_mode: self.safe_mode,
            warning: self.warning.clone(),
            packages: self
                .packages
                .iter()
                .map(|(id, p)| {
                    let basis = self.basis_for(id, p, &p.active, roots, &platform());
                    PackageView {
                        id: id.clone(),
                        enabled: p.enabled,
                        trust: basis.trust(),
                        tier: p.active.tier.clone(),
                        authorized: p.authorized_by(&basis),
                        imports_allowed: self.imports_allowed(id, roots),
                        source: p.source.clone(),
                        active: release_view(id, &p.active, roots, approved),
                        last_good: p
                            .last_good
                            .as_ref()
                            .map(|r| release_view(id, r, roots, approved)),
                    }
                })
                .collect(),
        }
    }

    pub(super) fn basis_for(
        &self,
        id: &str,
        p: &Package,
        r: &Release,
        roots: &dyn Roots,
        platform: &str,
    ) -> Basis {
        if let Ok(s) = p.curated_signature_for(id, r, roots, platform) {
            Basis::Verified(s.clone())
        } else if self.bundled_lists(id, r, platform) {
            Basis::Bundled
        } else {
            Basis::Unverified
        }
    }

    fn bundled_lists(&self, id: &str, r: &Release, platform: &str) -> bool {
        self.dirs
            .bundled
            .as_ref()
            .is_some_and(|b| b.lists(id, &r.version, platform, &r.sha256))
    }

    pub fn facts(&self, id: &str, roots: &dyn Roots) -> Option<crate::access::Facts> {
        let p = self.packages.get(id)?;
        Some(crate::access::Facts {
            id: id.into(),
            enabled: p.enabled,
            source: p
                .source
                .index
                .clone()
                .filter(|_| p.source.kind == "registry"),
            sha256: p.active.sha256.clone(),
            signed: for_access(id, &p.active, roots).cloned(),
            declared: p.active.declared.clone(),
        })
    }

    pub fn get(&self, id: &str) -> Option<&Package> {
        self.packages.get(id)
    }

    fn save(&mut self) -> Result<(), String> {
        self.save_invalidating(None)
    }

    fn save_invalidating(&mut self, target: Option<&str>) -> Result<(), String> {
        if let Some(why) = &self.locked {
            return Err(why.clone());
        }
        private_dir(&self.dirs.root)?;
        let native = self.packages.values().any(|p| {
            std::iter::once(&p.active)
                .chain(p.last_good.as_ref())
                .any(|r| r.tier == "native")
        });
        let mut saved = Saved {
            version: if native { NATIVE_CATALOG } else { 0 },
            packages: self.packages.clone(),
        };
        if let Some(id) = target {
            saved.drop_consents_naming(id);
        }
        let bytes = serde_json::to_vec_pretty(&saved).map_err(|e| e.to_string())?;
        let flushed = write_private(&self.dirs.catalog(), &bytes)?;
        self.packages = saved.packages;
        self.cleanup.extend(flushed);
        Ok(())
    }

    fn collect(&mut self) {
        if self.keep_store {
            return;
        }
        let keep: BTreeSet<String> = self
            .packages
            .values()
            .flat_map(|p| {
                std::iter::once(&p.active)
                    .chain(p.last_good.as_ref())
                    .chain(p.linux.values())
            })
            .map(|r| r.sha256.clone())
            .chain(self.holding.values().cloned())
            .collect();
        let store = self.dirs.store();
        let entries = match fs::read_dir(&store) {
            Ok(entries) => entries,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => return,
            Err(e) => {
                let e = format!("could not list {}: {e}", store.display());
                return self.cleanup.push(e);
            }
        };
        for e in entries {
            let e = match e {
                Ok(e) => e,
                Err(e) => {
                    self.cleanup
                        .push(format!("could not list {}: {e}", store.display()));
                    continue;
                }
            };
            if !keep.contains(e.file_name().to_string_lossy().as_ref()) {
                if let Err(e) = remove_tree(&e.path()) {
                    self.cleanup.push(format!("could not delete {e}"));
                }
            }
        }
    }

    pub fn commit(&mut self, c: Candidate) -> Result<(), String> {
        let result = self.commit_inner(&c);
        if let Err(e) = remove_tree(&c.staged) {
            self.cleanup.push(format!("could not delete {e}"));
        }
        if result.is_err() {
            self.collect();
        }
        result
    }

    fn commit_inner(&mut self, c: &Candidate) -> Result<(), String> {
        let id = &c.id;
        let previous = self.packages.get(id).cloned();
        if let Some(p) = &previous {
            if !p.source.same(&c.source) {
                return Err(format!(
                    "{id} is installed from {} {}; remove it first to install it from {} {}",
                    p.source.kind, p.source.name, c.source.kind, c.source.name
                ));
            }
            if p.active.sha256 == c.release.sha256 {
                return Err(format!("{id} {} is already installed", c.release.version));
            }
        }
        if let Some(p) = &previous {
            swap::state_readable(id, &p.active, &c.release)?;
        }
        self.place(c)?;
        let native = c.release.tier == "native";
        let package = match previous.clone() {
            Some(p) => Package {
                enabled: p.enabled && !native && p.active.tier != "native",
                source: c.source.clone(),
                last_good: Some(p.active),
                active: c.release.clone(),
                admission: None,
                consent: None,
                linux: BTreeMap::new(),
            },
            None => Package {
                enabled: !native,
                source: c.source.clone(),
                active: c.release.clone(),
                last_good: None,
                admission: None,
                consent: None,
                linux: BTreeMap::new(),
            },
        };
        self.packages.insert(id.clone(), package);
        let replaced = previous.is_some().then_some(id.as_str());
        if let Err(e) = self.save_invalidating(replaced) {
            match previous {
                Some(p) => self.packages.insert(id.clone(), p),
                None => self.packages.remove(id),
            };
            return Err(e);
        }
        self.collect();
        Ok(())
    }

    fn place(&mut self, c: &Candidate) -> Result<(), String> {
        let store = self.dirs.store();
        private_dir(&store)?;
        let dest = store.join(&c.release.sha256);
        if !dest.exists()
            || verify(&dest, &c.release).is_err()
            || (c.release.tier == "native"
                && admission::verify_tree(&dest, &c.release.tree).is_err())
        {
            if dest.exists() {
                remove_tree(&dest)?;
            }
            fs::rename(&c.staged, &dest).map_err(|e| format!("{}: {e}", dest.display()))?;
            sync_dir(&store)?;
        }
        freeze(&dest, true)
    }

    pub fn set_enabled(
        &mut self,
        id: &str,
        enabled: bool,
        roots: &dyn Roots,
    ) -> Result<(), String> {
        let p = self
            .packages
            .get_mut(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if enabled && p.active.tier == "native" {
            return Err(format!(
                "{id} is a native tool: enabling it needs a native confirmation"
            ));
        }
        if let Some(why) = held(id, p, roots).filter(|_| enabled) {
            return Err(why);
        }
        let was = (p.enabled, p.admission.take(), p.consent.take());
        p.enabled = enabled;
        if let Err(e) = self.save_invalidating(Some(id)) {
            if let Some(p) = self.packages.get_mut(id) {
                (p.enabled, p.admission, p.consent) = was;
            }
            return Err(e);
        }
        Ok(())
    }

    pub fn remove(&mut self, id: &str) -> Result<(), String> {
        let p = self
            .packages
            .remove(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if let Err(e) = self.save_invalidating(Some(id)) {
            self.packages.insert(id.into(), p);
            return Err(e);
        }
        self.collect();
        Ok(())
    }

    pub fn rollback(&mut self, id: &str) -> Result<(), String> {
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        let last = p
            .last_good
            .clone()
            .ok_or_else(|| format!("{id} has no earlier release to roll back to"))?;
        verify(&self.dirs.store().join(&last.sha256), &last)?;
        if last.tier == "native" {
            admission::verify_tree(&self.dirs.store().join(&last.sha256), &last.tree)?;
        }
        swap::state_readable(id, &p.active, &last)?;
        let p = self.packages.get_mut(id).unwrap();
        let active = std::mem::replace(&mut p.active, last);
        p.last_good = Some(active);
        let was = (p.enabled, p.admission.take(), p.consent.take());
        let linux = std::mem::take(&mut p.linux);
        if p.active.tier == "native" || p.last_good.as_ref().is_some_and(|r| r.tier == "native") {
            p.enabled = false;
        }
        if let Err(e) = self.save_invalidating(Some(id)) {
            let p = self.packages.get_mut(id).unwrap();
            let last = std::mem::replace(&mut p.active, p.last_good.take().unwrap());
            p.last_good = Some(last);
            (p.enabled, p.admission, p.consent) = was;
            p.linux = linux;
            return Err(e);
        }
        self.collect();
        Ok(())
    }

    pub fn page(&self, id: &str, page: &str) -> Result<(String, String, String), String> {
        if self.safe_mode {
            return Err("the app runs in safe mode: pages from this device are not loaded".into());
        }
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if !p.enabled {
            return Err(format!("{id} is disabled"));
        }
        let pg = p
            .active
            .pages
            .iter()
            .find(|x| x.id == page)
            .ok_or_else(|| format!("{id} has no page {page}"))?;
        Ok((
            asset_url(id, &p.active.sha256, &pg.path),
            asset_url(id, &p.active.sha256, ""),
            pg.title.clone(),
        ))
    }

    pub fn asset_file(&self, id: &str, digest: &str, file: &str) -> Option<Asset> {
        if self.safe_mode {
            return None;
        }
        let p = self.packages.get(id)?;
        if !p.enabled || p.active.sha256 != digest {
            return None;
        }
        let sha256 = p.active.files.get(file)?.clone();
        let kind = content_type(file)?;
        let path = self
            .dirs
            .store()
            .join(digest)
            .join(&p.active.ui_dir)
            .join(file);
        Some(Asset { path, sha256, kind })
    }

    #[cfg(test)]
    fn asset(&self, id: &str, digest: &str, file: &str) -> Option<(Vec<u8>, &'static str)> {
        let a = self.asset_file(id, digest, file)?;
        Some((a.read()?, a.kind))
    }
}

pub struct Asset {
    path: PathBuf,
    sha256: String,
    pub kind: &'static str,
}

impl Asset {
    pub fn read(&self) -> Option<Vec<u8>> {
        let body = read_bounded(&self.path, MAX_UI_BYTES).ok()?;
        (hex(&Sha256::digest(&body)) == self.sha256).then_some(body)
    }
}

fn content_type(file: &str) -> Option<&'static str> {
    let ext = file.rsplit_once('.')?.1.to_ascii_lowercase();
    Some(match ext.as_str() {
        "html" => "text/html; charset=utf-8",
        "js" | "mjs" => "text/javascript; charset=utf-8",
        "css" => "text/css; charset=utf-8",
        "json" => "application/json",
        "svg" => "image/svg+xml",
        "png" => "image/png",
        "jpg" | "jpeg" => "image/jpeg",
        "gif" => "image/gif",
        "webp" => "image/webp",
        "ico" => "image/x-icon",
        "woff" => "font/woff",
        "woff2" => "font/woff2",
        "txt" => "text/plain; charset=utf-8",
        _ => return None,
    })
}

fn regular(f: &fs::File) -> bool {
    #[cfg(windows)]
    {
        use std::os::windows::io::AsRawHandle;
        use windows_sys::Win32::Storage::FileSystem::{GetFileType, FILE_TYPE_DISK};
        if unsafe { GetFileType(f.as_raw_handle() as _) } != FILE_TYPE_DISK {
            return false;
        }
    }
    f.metadata().is_ok_and(|m| m.is_file())
}

fn read_bounded(path: &Path, max: u64) -> Result<Vec<u8>, String> {
    let mut o = fs::OpenOptions::new();
    o.read(true);
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::custom_flags(&mut o, libc::O_NONBLOCK);
    let f = o
        .open(path)
        .map_err(|e| format!("{}: {e}", path.display()))?;
    read_open(f, path, max)
}

fn hash_file(path: &Path, max: u64) -> Result<(String, u64), String> {
    let mut o = fs::OpenOptions::new();
    o.read(true);
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::custom_flags(&mut o, libc::O_NONBLOCK);
    let mut f = o
        .open(path)
        .map_err(|e| format!("{}: {e}", path.display()))?;
    if !regular(&f) {
        return Err(format!("{} is not a regular file", path.display()));
    }
    let mut h = Sha256::new();
    let mut len = 0u64;
    let mut buf = vec![0u8; 64 * 1024];
    loop {
        let n = f
            .read(&mut buf)
            .map_err(|e| format!("{}: {e}", path.display()))?;
        if n == 0 {
            break;
        }
        len += n as u64;
        if len > max {
            return Err(format!("{} is larger than {max} bytes", path.display()));
        }
        h.update(&buf[..n]);
    }
    Ok((hex(&h.finalize()), len))
}

fn read_open(f: fs::File, path: &Path, max: u64) -> Result<Vec<u8>, String> {
    if !regular(&f) {
        return Err(format!("{} is not a regular file", path.display()));
    }
    let mut b = Vec::new();
    f.take(max + 1)
        .read_to_end(&mut b)
        .map_err(|e| format!("{}: {e}", path.display()))?;
    if b.len() as u64 > max {
        return Err(format!("{} is larger than {max} bytes", path.display()));
    }
    Ok(b)
}

fn verify(dir: &Path, r: &Release) -> Result<(), String> {
    for (file, want) in &r.files {
        let b = read_bounded(&dir.join(&r.ui_dir).join(file), MAX_UI_BYTES)?;
        if hex(&Sha256::digest(&b)) != *want {
            return Err(format!(
                "{file} of release {} changed since it was installed",
                r.version
            ));
        }
    }
    Ok(())
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct Manifest {
    manifest_version: i64,
    id: String,
    version: String,
    #[serde(default)]
    title: String,
    #[serde(default)]
    summary: String,
    protocol: Vec<i64>,
    programs: BTreeMap<String, String>,
    ui: Option<Ui>,
    config: Option<Config>,
    app: Option<Value>,
}

#[derive(Deserialize, Default, Clone)]
#[serde(default)]
struct Ui {
    version: i64,
    dir: String,
    permissions: Vec<String>,
    pages: Vec<Page>,
}

#[derive(Deserialize, Default, Clone)]
#[serde(default)]
struct Config {
    version: i64,
    schema: Value,
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct App {
    version: i64,
    tier: String,
    host_versions: Vec<i64>,
    ui: Option<Ui>,
    config: Option<Config>,
    resources: Option<Vec<Resource>>,
    programs: Option<BTreeMap<String, String>>,
    operations: Option<Vec<Operation>>,
    state: Option<State>,
    imports: Option<Vec<imports::ImportSpec>>,
    exports: Option<imports::ExportSpec>,
    produces: Option<Vec<jobs::ProduceSpec>>,
    consumes: Option<Vec<jobs::ConsumeSpec>>,
    environments: Option<Vec<String>>,
}

const ENVIRONMENTS: &[&str] = &["wsl"];

#[derive(Deserialize, Default)]
#[serde(default)]
struct Resource {
    id: String,
    kind: String,
    operations: Vec<String>,
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct Operation {
    id: String,
    description: String,
    input_schema: Value,
    output_schema: Value,
    effect: Option<String>,
    secrets: Option<BTreeMap<String, String>>,
}

#[derive(Deserialize, Default)]
#[serde(default)]
struct State {
    version: i64,
    readable_versions: Vec<i64>,
}

fn name_part(s: &str) -> bool {
    let b = s.as_bytes();
    !b.is_empty()
        && (b[0].is_ascii_lowercase() || b[0].is_ascii_digit())
        && b.iter()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'.' || *c == b'-')
}

pub fn valid_id(id: &str) -> bool {
    id.split_once('/')
        .is_some_and(|(p, n)| name_part(p) && name_part(n))
}

fn valid_version(v: &str) -> bool {
    let b = v.as_bytes();
    (1..=64).contains(&b.len())
        && b[0].is_ascii_alphanumeric()
        && b.iter()
            .all(|c| c.is_ascii_alphanumeric() || b".+_-".contains(c))
}

fn valid_page_id(id: &str) -> bool {
    let b = id.as_bytes();
    (1..=32).contains(&b.len())
        && (b[0].is_ascii_lowercase() || b[0].is_ascii_digit())
        && b.iter()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'-')
}

fn local_path(p: &str) -> bool {
    !p.is_empty()
        && !p.contains('\\')
        && !p.contains('\0')
        && p.split('/').all(|s| !s.is_empty() && s != "." && s != "..")
}

fn store_path(p: &str) -> bool {
    local_path(p) && !p.split('/').any(crate::vault::windows_refuses)
}

impl Ui {
    fn validate(&self) -> Result<(), String> {
        if self.version != 0 {
            return Err(format!(
                "ui.version {} is not supported (this app serves 0)",
                self.version
            ));
        }
        if !local_path(&self.dir) {
            return Err("ui.dir must be a folder inside the package folder".into());
        }
        for p in &self.permissions {
            if p != "config.read" && p != "config.write" {
                return Err(format!("ui.permissions: {p:?} is not a permission"));
            }
        }
        if self.pages.is_empty() || self.pages.len() > MAX_PAGES {
            return Err(format!("ui.pages must list 1 to {MAX_PAGES} pages"));
        }
        let mut seen = BTreeSet::new();
        for (i, p) in self.pages.iter().enumerate() {
            if !valid_page_id(&p.id) {
                return Err(format!(
                    "ui.pages[{i}].id {:?} is not 1 to 32 lower-case letters, digits and '-'",
                    p.id
                ));
            }
            if !seen.insert(p.id.as_str()) {
                return Err(format!("ui.pages[{i}].id {:?} is used twice", p.id));
            }
            if p.title.is_empty() || p.title.chars().count() > 60 {
                return Err(format!("ui.pages[{i}].title must be 1 to 60 characters"));
            }
            if p.short.is_empty() || p.short.chars().count() > 8 {
                return Err(format!("ui.pages[{i}].short must be 1 to 8 characters"));
            }
            if !p.path.ends_with(".html") || !local_path(&p.path) {
                return Err(format!(
                    "ui.pages[{i}].path must be an .html file inside ui.dir"
                ));
            }
        }
        Ok(())
    }
}

impl Config {
    fn validate(&self) -> Result<(), String> {
        if self.version != 0 {
            return Err(format!("config.version {} is not supported", self.version));
        }
        let ok = self.schema["type"] == "object"
            && self.schema["properties"].as_object().is_some_and(|props| {
                props.values().all(|f| {
                    f["type"]
                        .as_str()
                        .is_some_and(|t| ["string", "integer", "number", "boolean"].contains(&t))
                })
            });
        if ok {
            Ok(())
        } else {
            Err(
                "config: schema must be an object of string, integer, number and boolean fields"
                    .into(),
            )
        }
    }
}

impl App {
    fn validate(&self) -> Result<(), String> {
        if self.version != 0 {
            return Err(format!("app.version {} is not supported", self.version));
        }
        if self.tier != "web" && self.tier != "native" {
            return Err("app.tier must be web or native".into());
        }
        if self.host_versions.is_empty() {
            return Err("app.host_versions must list compatible host contracts".into());
        }
        if self.host_versions.iter().any(|v| *v < 0) {
            return Err("app.host_versions must be nonnegative".into());
        }
        if let Some(ui) = &self.ui {
            ui.validate().map_err(|e| format!("app: {e}"))?;
        }
        if let Some(c) = &self.config {
            c.validate().map_err(|e| format!("app: {e}"))?;
        }
        imports::validate_imports(self.imports.as_deref(), self.tier == "web")?;
        if self.tier == "web" && self.environments.is_some() {
            return Err("web app cannot declare environments".into());
        }
        let mut seen = BTreeSet::new();
        for e in self.environments.iter().flatten() {
            if !ENVIRONMENTS.contains(&e.as_str()) {
                return Err(format!(
                    "app.environments names {e}, which this app does not know"
                ));
            }
            if !seen.insert(e.as_str()) {
                return Err(format!("app.environments names {e} twice"));
            }
        }
        if self.tier == "web" {
            if self.programs.is_some()
                || self.operations.is_some()
                || self.state.is_some()
                || self.exports.is_some()
                || self.produces.is_some()
                || self.consumes.is_some()
            {
                return Err(
                    "web app cannot declare programs, operations, exports, jobs or state".into(),
                );
            }
            let mut seen = BTreeSet::new();
            for r in self.resources.iter().flatten() {
                if !valid_page_id(&r.id)
                    || !seen.insert(r.id.as_str())
                    || (r.kind != "file" && r.kind != "subtree")
                    || r.operations.is_empty()
                    || r.operations.iter().any(|o| o.trim().is_empty())
                {
                    return Err(
                        "app.resources require unique IDs, file or subtree kind and operations"
                            .into(),
                    );
                }
            }
            return Ok(());
        }
        if self.resources.is_some() {
            return Err("native app cannot declare resources".into());
        }
        let programs = self
            .programs
            .as_ref()
            .filter(|p| !p.is_empty())
            .ok_or("native app programs must list at least one platform".to_string())?;
        for (platform, prog) in programs {
            if !local_path(prog) {
                return Err(format!(
                    "app program for {platform} must be a path inside the package folder"
                ));
            }
        }
        let ops = self
            .operations
            .as_ref()
            .filter(|o| !o.is_empty())
            .ok_or("native app operations must list at least one operation".to_string())?;
        let mut seen = BTreeSet::new();
        for op in ops {
            if !valid_page_id(&op.id)
                || !seen.insert(op.id.as_str())
                || op.description.trim().is_empty()
            {
                return Err("app.operations require unique IDs and descriptions".into());
            }
            one_line_within(
                &op.description,
                &format!("app.operations {} description", op.id),
                MAX_DESCRIPTION,
            )?;
            if !op.input_schema.is_object() || !op.output_schema.is_object() {
                return Err("app.operations schemas must be JSON objects".into());
            }
            imports::validate_effect(op)?;
            imports::validate_secrets(op)?;
        }
        imports::validate_exports(self.exports.as_ref(), ops)?;
        jobs::validate(
            self.produces.as_deref(),
            self.consumes.as_deref(),
            ops,
            self.exports.as_ref(),
        )?;
        match &self.state {
            Some(s) if s.version >= 0 && !s.readable_versions.is_empty() => {
                if s.readable_versions.iter().any(|v| *v < 0) {
                    return Err("app.state.readable_versions must be nonnegative".into());
                }
                Ok(())
            }
            _ => Err("native app state requires version and readable_versions".into()),
        }
    }
}

const MAX_TITLE: usize = 80;
const MAX_SUMMARY: usize = 300;
const MAX_DESCRIPTION: usize = 800;

fn one_line_within(value: &str, name: &str, max: usize) -> Result<(), String> {
    if value.chars().count() > max
        || value
            .chars()
            .any(|c| c.is_control() || c == '\u{2028}' || c == '\u{2029}')
    {
        return Err(format!(
            "{name} must be one line of at most {max} characters"
        ));
    }
    Ok(())
}

fn validate(m: &Manifest) -> Result<Option<App>, String> {
    if m.manifest_version != 0 && m.manifest_version != 1 {
        return Err(format!(
            "manifest_version {} is not supported",
            m.manifest_version
        ));
    }
    if !valid_id(&m.id) {
        return Err(format!("id {:?} is not of the form publisher/name", m.id));
    }
    if !valid_version(&m.version) {
        return Err(format!("version {:?} is not a package version", m.version));
    }
    one_line_within(&m.title, "title", MAX_TITLE)?;
    one_line_within(&m.summary, "summary", MAX_SUMMARY)?;
    let app = match &m.app {
        Some(v) if m.manifest_version == 1 && !v.is_null() => {
            let app: App = serde_json::from_value(v.clone()).map_err(|e| format!("app: {e}"))?;
            app.validate()?;
            Some(app)
        }
        _ => None,
    };
    let provider = !m.protocol.is_empty() || !m.programs.is_empty();
    if app.is_some() && !provider {
        return Ok(app);
    }
    if app.is_some() && m.programs.is_empty() {
        return Err("provider programs must be declared separately from app.programs".into());
    }
    if m.protocol.is_empty() {
        return Err("protocol must list at least one version".into());
    }
    for (platform, prog) in &m.programs {
        if !local_path(prog) {
            return Err(format!(
                "program for {platform} must be a path inside the package folder"
            ));
        }
    }
    if let Some(ui) = &m.ui {
        ui.validate()?;
    }
    if let Some(c) = &m.config {
        c.validate()?;
    }
    Ok(app)
}

fn held(id: &str, p: &Package, roots: &dyn Roots) -> Option<String> {
    if p.active.tier == "native" && p.active.signed.is_none() {
        return None;
    }
    reserved(id, roots)?;
    p.curated_signature(id, roots).is_err().then(|| {
        format!(
            "{id} is disabled: its publisher is reserved for a curated source, and its release has no curated signature this app can verify; remove it"
        )
    })
}

fn reserved(id: &str, roots: &dyn Roots) -> Option<String> {
    let publisher = id.split('/').next().unwrap_or_default();
    (RESERVED.contains(&publisher) || roots.reserved(publisher)).then(|| {
        if roots.configured() {
            format!(
                "{id}: the publisher {publisher} is reserved for pluxy's curated index, and this source is not curated"
            )
        } else {
            format!(
                "{id}: the publisher {publisher} is reserved for pluxy's curated index, and native-tier trust is not configured in this build, so no source is curated"
            )
        }
    })
}

fn archive_policy() -> crate::archive::Policy {
    crate::archive::Policy {
        subject: "the package archive",
        max_entries: MAX_ENTRIES,
        max_stream: MAX_UNPACKED + (MAX_ENTRIES as u64 + 16) * 1536,
        max_file_bytes: MAX_UNPACKED,
        windows_names: true,
        modes: crate::archive::Modes::ReadOnly,
    }
}

fn unpack(archive: &[u8], dest: &Path) -> Result<BTreeSet<String>, String> {
    private_dir(dest)?;
    let files = crate::archive::unpack(archive, dest, &archive_policy(), |_, _| Ok(()))?;
    freeze(dest, false)?;
    Ok(files
        .into_iter()
        .filter(|f| f.executable)
        .map(|f| f.path)
        .collect())
}

fn hash_tree(dir: &Path) -> Result<BTreeMap<String, String>, String> {
    hash_files(dir, MAX_UI_FILES, MAX_UI_BYTES, "the ui folder")
}

fn hash_files(
    dir: &Path,
    max_files: usize,
    max_bytes: u64,
    what: &str,
) -> Result<BTreeMap<String, String>, String> {
    let mut out = BTreeMap::new();
    let mut total = 0u64;
    let mut todo = vec![(dir.to_path_buf(), String::new())];
    while let Some((d, prefix)) = todo.pop() {
        for e in fs::read_dir(&d).map_err(|e| format!("{}: {e}", d.display()))? {
            let e = e.map_err(|e| e.to_string())?;
            let name = e
                .file_name()
                .into_string()
                .map_err(|_| "a file name is not UTF-8")?;
            let rel = format!("{prefix}{name}");
            let t = e.file_type().map_err(|e| e.to_string())?;
            if t.is_dir() {
                todo.push((e.path(), format!("{rel}/")));
            } else if t.is_file() {
                let (digest, len) = hash_file(&e.path(), max_bytes)?;
                total += len;
                out.insert(rel, digest);
                if out.len() > max_files || total > max_bytes {
                    return Err(format!(
                        "{what} holds more than {max_files} files or {} MiB",
                        max_bytes >> 20
                    ));
                }
            } else {
                return Err(format!("{rel} in {what} is not a regular file"));
            }
        }
    }
    Ok(out)
}

#[derive(Clone, Debug)]
pub struct Expect {
    pub id: String,
    pub version: String,
    pub sha256: String,
    pub size: u64,
}

#[derive(Debug)]
pub struct Candidate {
    pub id: String,
    pub source: Source,
    pub release: Release,
    staged: PathBuf,
}

impl Drop for Candidate {
    fn drop(&mut self) {
        let _ = remove_tree(&self.staged);
    }
}

pub fn stage(
    dirs: &Dirs,
    archive: &[u8],
    source: Source,
    expect: Option<&Expect>,
    roots: &dyn Roots,
) -> Result<Candidate, String> {
    stage_signed(dirs, archive, source, expect, None, roots, &platform())
}

fn stage_signed(
    dirs: &Dirs,
    archive: &[u8],
    source: Source,
    expect: Option<&Expect>,
    signing: Option<Signing>,
    roots: &dyn Roots,
    platform: &str,
) -> Result<Candidate, String> {
    let sha256 = hex(&Sha256::digest(archive));
    if let Some(x) = expect {
        if archive.len() as u64 != x.size || sha256 != x.sha256 {
            return Err(format!(
                "{} {}: the archive is not the one the registry lists (size or SHA-256 differs)",
                x.id, x.version
            ));
        }
    }
    private_dir(&dirs.staging())?;
    let mut rnd = [0u8; 8];
    getrandom::fill(&mut rnd).map_err(|e| e.to_string())?;
    let staged = dirs.staging().join(hex(&rnd));
    let mut c = Candidate {
        id: String::new(),
        source,
        release: Release {
            version: String::new(),
            sha256: sha256.clone(),
            size: archive.len() as u64,
            installed_at: now(),
            manifest_version: 0,
            app_version: 0,
            host_versions: vec![],
            ui_version: None,
            ui_dir: String::new(),
            pages: vec![],
            files: BTreeMap::new(),
            resources: vec![],
            declared: vec![],
            settings: false,
            tier: web(),
            signed: None,
            program: None,
            operations: vec![],
            state: None,
            tree: BTreeMap::new(),
            imports: vec![],
            exports: None,
            produces: vec![],
            consumes: vec![],
            environments: vec![],
            title: String::new(),
            summary: String::new(),
        },
        staged: staged.clone(),
    };
    let executables = unpack(archive, &staged)?;
    let bytes = read_bounded(&staged.join(MANIFEST), MAX_MANIFEST)
        .map_err(|_| format!("the archive has no {MANIFEST} at its top"))?;
    let m: Manifest = serde_json::from_slice(&bytes).map_err(|e| format!("{MANIFEST}: {e}"))?;
    let app = validate(&m)?;
    match &signing {
        Some(s) => s.verified.check_manifest(&bytes)?,
        None if app.as_ref().is_some_and(|a| a.tier == "native") => {}
        None => {
            if let Some(why) = reserved(&m.id, roots) {
                return Err(why);
            }
        }
    }
    if let Some(x) = expect {
        if m.id != x.id || m.version != x.version {
            return Err(format!(
                "the archive holds {} {}, not {} {} as the registry lists",
                m.id, m.version, x.id, x.version
            ));
        }
    }
    let app = app.ok_or_else(|| {
        format!(
            "{} {} has no app contribution: install it in core instead",
            m.id, m.version
        )
    })?;
    if !app.host_versions.contains(&HOST_CONTRACT) {
        return Err(format!(
            "{} {} needs app host contract {:?}; this app speaks host contract {HOST_CONTRACT}",
            m.id, m.version, app.host_versions
        ));
    }
    let r = &mut c.release;
    r.version = m.version.clone();
    r.title = m.title.clone();
    r.summary = m.summary.clone();
    r.manifest_version = m.manifest_version;
    r.app_version = app.version;
    r.host_versions = app.host_versions.clone();
    r.resources = app
        .resources
        .iter()
        .flatten()
        .map(|x| x.id.clone())
        .collect();
    r.declared = app
        .resources
        .iter()
        .flatten()
        .map(|x| crate::access::Declared {
            id: x.id.clone(),
            kind: x.kind.clone(),
            operations: x.operations.clone(),
        })
        .collect();
    r.settings = app.config.is_some();
    r.imports = imports::import_decls(&m.id, &app)?;
    (r.produces, r.consumes) = jobs::decls(&m.id, &app)?;
    match signing {
        s if app.tier == "native" => {
            admission::native_release(
                r,
                &app,
                &staged,
                s.map(|s| s.signed),
                platform,
                &executables,
            )?;
        }
        Some(s) => r.signed = Some(s.signed),
        None => {}
    }
    if let Some(ui) = &app.ui {
        if !store_path(&ui.dir) {
            return Err(format!(
                "ui.dir {:?} must be a folder inside the package",
                ui.dir
            ));
        }
        let dir = staged.join(&ui.dir);
        if !fs::symlink_metadata(&dir).is_ok_and(|m| m.is_dir()) {
            return Err(format!("ui.dir {} is not a folder in the archive", ui.dir));
        }
        r.files = hash_tree(&dir)?;
        for p in &ui.pages {
            if !r.files.contains_key(&p.path) {
                return Err(format!("page {}: {} is not in the ui folder", p.id, p.path));
            }
        }
        r.ui_version = Some(ui.version);
        r.ui_dir = ui.dir.clone();
        r.pages = ui.pages.clone();
    }
    c.id = m.id;
    Ok(c)
}

pub fn read_archive(path: &Path) -> Result<Vec<u8>, String> {
    read_bounded(path, MAX_ARCHIVE)
}

#[derive(Clone, Debug, Serialize, Deserialize)]
pub struct Registry {
    pub name: String,
    pub url: String,
}

#[derive(Deserialize)]
struct RegistriesFile {
    #[serde(default)]
    version: u32,
    #[serde(default)]
    registries: Vec<Registry>,
}

pub fn registries(dirs: &Dirs) -> Result<Vec<Registry>, String> {
    let bundled = dirs.bundled.as_ref().and_then(Bundled::registry);
    let mut out: Vec<Registry> = bundled.iter().cloned().collect();
    out.extend(configured(dirs)?.into_iter().filter(|r| {
        bundled
            .as_ref()
            .is_none_or(|b| r.name != b.name && r.url != b.url)
    }));
    Ok(out)
}

fn configured(dirs: &Dirs) -> Result<Vec<Registry>, String> {
    let b = match fs::read(&dirs.registries) {
        Ok(b) => b,
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => return Ok(vec![]),
        Err(e) => return Err(format!("{}: {e}", dirs.registries.display())),
    };
    let f: RegistriesFile =
        serde_json::from_slice(&b).map_err(|e| format!("{}: {e}", dirs.registries.display()))?;
    if f.version != 0 {
        return Err(format!(
            "{}: version {} is not supported",
            dirs.registries.display(),
            f.version
        ));
    }
    Ok(f.registries)
}

#[derive(Deserialize)]
struct Index {
    registry_version: u32,
    #[serde(default)]
    packages: BTreeMap<String, IndexPackage>,
}

#[derive(Deserialize)]
struct IndexPackage {
    #[serde(default)]
    releases: Vec<IndexRelease>,
}

#[derive(Deserialize)]
struct IndexRelease {
    version: String,
    #[serde(default)]
    artifacts: BTreeMap<String, Artifact>,
}

#[derive(Deserialize, Clone)]
struct Artifact {
    url: String,
    sha256: String,
    size: u64,
    #[serde(default)]
    key_id: Option<String>,
    #[serde(default)]
    public_key: Option<String>,
    #[serde(default)]
    descriptor: Option<String>,
    #[serde(default)]
    signature: Option<String>,
}

fn unvouched(
    index: &str,
    id: &str,
    version: &str,
    a: &Artifact,
    archive: &[u8],
) -> Result<Option<Signed>, String> {
    use crate::artifact::{decode_hex, verify_archive, Tier};
    let Some(l) = listed(id, version, a)? else {
        return Ok(None);
    };
    let bad = |e: String| format!("{id} {version}: the registry's signature does not hold: {e}");
    let key =
        ed25519_dalek::VerifyingKey::from_bytes(&decode_hex::<32>(l.public_key).map_err(bad)?)
            .map_err(|_| bad("public_key is not an Ed25519 key".into()))?;
    let sig = decode_hex::<64>(l.signature).map_err(bad)?;
    let verified = verify_archive(
        &key,
        l.descriptor.as_bytes(),
        &sig,
        &platform(),
        std::io::Cursor::new(archive),
    )
    .map_err(bad)?;
    let d = verified.descriptor();
    if d.tier == Tier::Native {
        return Ok(None);
    }
    if d.id != id || d.version != version || d.tier != Tier::Web {
        return Err(bad(
            "the signed descriptor names another package, version or tier".into(),
        ));
    }
    if d.size != a.size || d.sha256 != a.sha256.to_ascii_lowercase() {
        return Err(bad(
            "the signed descriptor names another archive than the index".into(),
        ));
    }
    Ok(Some(Signed {
        publisher: id.split('/').next().unwrap_or_default().into(),
        key_id: l.key_id.into(),
        public_key: l.public_key.into(),
        source: index.into(),
        descriptor: l.descriptor.into(),
        signature: l.signature.into(),
    }))
}

pub fn platform() -> String {
    go_platform(std::env::consts::OS, std::env::consts::ARCH)
}

fn go_platform(os: &str, arch: &str) -> String {
    let os = if os == "macos" { "darwin" } else { os };
    let arch = match arch {
        "x86_64" => "amd64",
        "aarch64" => "arm64",
        "x86" => "386",
        a => a,
    };
    format!("{os}/{arch}")
}

fn agent() -> ureq::Agent {
    ureq::Agent::config_builder()
        .proxy(ureq::Proxy::try_from_env())
        .http_status_as_error(false)
        .max_redirects(0)
        .https_only(true)
        .timeout_connect(Some(Duration::from_secs(10)))
        .timeout_global(Some(Duration::from_secs(300)))
        .user_agent("pluxy-app")
        .build()
        .into()
}

fn https_get(url: &url::Url, max: u64) -> Result<Vec<u8>, String> {
    if url.scheme() != "https" {
        return Err(format!("{url}: only https is used"));
    }
    let mut resp = agent()
        .get(url.as_str())
        .call()
        .map_err(|e| format!("{url}: {e}"))?;
    if resp.status() != 200 {
        return Err(format!("{url}: the server answered {}", resp.status()));
    }
    let b = resp
        .body_mut()
        .with_config()
        .limit(max + 1)
        .read_to_vec()
        .map_err(|e| format!("{url}: {e}"))?;
    if b.len() as u64 > max {
        return Err(format!("{url} is larger than {max} bytes"));
    }
    Ok(b)
}

enum Base {
    Local(PathBuf),
    Https(url::Url),
}

fn read_index(r: &Registry) -> Result<(Index, Base), String> {
    let (bytes, base) = if r.url.starts_with("https://") {
        let u = url::Url::parse(&r.url).map_err(|e| format!("{}: {e}", r.url))?;
        (https_get(&u, MAX_INDEX)?, Base::Https(u))
    } else {
        let p = PathBuf::from(&r.url);
        if !p.is_absolute() {
            return Err(format!(
                "registry {}: its index must be an https URL or an absolute path",
                r.name
            ));
        }
        let dir = p.parent().map(Path::to_path_buf).unwrap_or_default();
        (read_bounded(&p, MAX_INDEX)?, Base::Local(dir))
    };
    let index: Index = serde_json::from_slice(&bytes)
        .map_err(|e| format!("registry {}: its index: {e}", r.name))?;
    if index.registry_version != 0 {
        return Err(format!(
            "registry {}: index version {} is not supported",
            r.name, index.registry_version
        ));
    }
    Ok((index, base))
}

fn fetch_artifact(base: &Base, a: &Artifact) -> Result<Vec<u8>, String> {
    if a.size > MAX_ARCHIVE {
        return Err(format!("{} is larger than {MAX_ARCHIVE} bytes", a.url));
    }
    match base {
        Base::Https(index) => {
            let u = index.join(&a.url).map_err(|e| format!("{}: {e}", a.url))?;
            https_get(&u, a.size)
        }
        Base::Local(dir) => {
            if a.url.starts_with("https://") {
                let u = url::Url::parse(&a.url).map_err(|e| format!("{}: {e}", a.url))?;
                return https_get(&u, a.size);
            }
            let outside = || format!("{}: not a file inside the index's folder", a.url);
            if !store_path(&a.url) {
                return Err(outside());
            }
            #[cfg(any(unix, windows))]
            {
                let f = open_beneath(dir, &a.url).map_err(|e| format!("{}: {e}", outside()))?;
                read_open(f, &dir.join(&a.url), a.size)
            }
            #[cfg(not(any(unix, windows)))]
            {
                let inside = fs::canonicalize(dir)
                    .ok()
                    .zip(fs::canonicalize(dir.join(&a.url)).ok());
                match inside {
                    Some((d, p)) if p.starts_with(&d) => read_bounded(&p, a.size),
                    _ => Err(outside()),
                }
            }
        }
    }
}

#[cfg(unix)]
fn open_beneath(dir: &Path, rel: &str) -> Result<fs::File, String> {
    use std::os::fd::{AsRawFd, FromRawFd};
    let mut cur = fs::File::open(dir).map_err(|e| format!("{}: {e}", dir.display()))?;
    let parts: Vec<&str> = rel.split('/').collect();
    for (i, part) in parts.iter().enumerate() {
        let name = std::ffi::CString::new(*part).map_err(|e| e.to_string())?;
        let kind = if i + 1 == parts.len() {
            libc::O_NONBLOCK
        } else {
            libc::O_DIRECTORY
        };
        let flags = libc::O_RDONLY | libc::O_NOFOLLOW | libc::O_CLOEXEC | kind;
        let fd = unsafe { libc::openat(cur.as_raw_fd(), name.as_ptr(), flags) };
        if fd < 0 {
            return Err(format!("{part}: {}", std::io::Error::last_os_error()));
        }
        cur = unsafe { fs::File::from_raw_fd(fd) };
    }
    Ok(cur)
}

#[cfg(windows)]
fn open_beneath(dir: &Path, rel: &str) -> Result<fs::File, String> {
    use std::os::windows::fs::{MetadataExt, OpenOptionsExt};
    use windows_sys::Win32::Storage::FileSystem::{
        FILE_ATTRIBUTE_REPARSE_POINT, FILE_FLAG_BACKUP_SEMANTICS, FILE_GENERIC_READ,
        FILE_READ_ATTRIBUTES, FILE_SHARE_DELETE, FILE_SHARE_READ, FILE_SHARE_WRITE, FILE_TRAVERSE,
    };
    let mut cur = fs::OpenOptions::new()
        .read(true)
        .custom_flags(FILE_FLAG_BACKUP_SEMANTICS)
        .open(dir)
        .map_err(|e| format!("{}: {e}", dir.display()))?;
    let parts: Vec<&str> = rel.split('/').collect();
    for (i, part) in parts.iter().enumerate() {
        let last = i + 1 == parts.len();
        let access = if last {
            FILE_GENERIC_READ
        } else {
            FILE_TRAVERSE | FILE_READ_ATTRIBUTES
        };
        let share = FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE;
        let f = crate::vault::at(&cur, part, access, share, !last, None)
            .map_err(|e| format!("{part}: {e}"))?;
        let m = f.metadata().map_err(|e| format!("{part}: {e}"))?;
        if m.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0 {
            return Err(format!("{part}: a link"));
        }
        cur = f;
    }
    Ok(cur)
}

fn ranked<'a>(releases: &'a [IndexRelease], platform: &str) -> Vec<&'a IndexRelease> {
    let mut v: Vec<(semver::Version, &IndexRelease)> = releases
        .iter()
        .filter(|x| x.artifacts.contains_key(platform))
        .filter_map(|x| Some((semver::Version::parse(&x.version).ok()?, x)))
        .collect();
    v.sort_by(|(a, _), (b, _)| {
        (!a.pre.is_empty())
            .cmp(&!b.pre.is_empty())
            .then_with(|| b.cmp_precedence(a))
    });
    v.into_iter().map(|(_, x)| x).collect()
}

#[derive(Clone, Debug, Serialize)]
pub struct Offer {
    pub id: String,
    pub versions: Vec<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub bundled_sha256: Option<String>,
    pub trust: Trust,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub refused: Option<String>,
}

#[derive(Clone, Debug, Serialize)]
pub struct RegistryView {
    pub name: String,
    pub url: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    pub packages: Vec<Offer>,
}

pub fn offers(dirs: &Dirs, roots: &dyn Roots) -> Result<Vec<RegistryView>, String> {
    let platform = platform();
    Ok(registries(dirs)?
        .into_iter()
        .map(|r| match read_index(&r) {
            Ok((index, _)) => RegistryView {
                packages: index
                    .packages
                    .into_iter()
                    .filter(|(id, _)| valid_id(id))
                    .map(|(id, p)| {
                        let releases = ranked(&p.releases, &platform);
                        let checked = releases.first().map(|x| {
                            let a = &x.artifacts[&platform];
                            let verified =
                                to_verify(roots, &r, &id, &x.version, a).and_then(|l| match l {
                                    Some(l) => admission::check_listed(
                                        roots,
                                        &r.url,
                                        &l,
                                        &platform,
                                        (&id, &x.version),
                                    )
                                    .map(|()| true),
                                    None => Ok(false),
                                });
                            let bundled = dirs
                                .bundled
                                .as_ref()
                                .is_some_and(|b| b.lists(&id, &x.version, &platform, &a.sha256));
                            match verified {
                                Ok(true) => (Trust::Verified, None),
                                Ok(false) if bundled => (Trust::Bundled, None),
                                Ok(false) => (Trust::Unverified, None),
                                Err(e) => (Trust::Unverified, Some(e)),
                            }
                        });
                        let (trust, refused) = checked.unwrap_or((Trust::Unverified, None));
                        let bundled_sha256 = releases
                            .first()
                            .filter(|_| {
                                trust == Trust::Bundled
                                    && dirs.bundled.as_ref().is_some_and(|b| b.url() == r.url)
                            })
                            .map(|x| x.artifacts[&platform].sha256.to_ascii_lowercase())
                            .filter(|sha| crate::artifact::decode_hex::<32>(sha).is_ok());
                        Offer {
                            bundled_sha256,
                            refused,
                            trust,
                            versions: releases.iter().map(|x| x.version.clone()).collect(),
                            id,
                        }
                    })
                    .filter(|o| !o.versions.is_empty())
                    .collect(),
                name: r.name,
                url: r.url,
                error: None,
            },
            Err(e) => RegistryView {
                name: r.name,
                url: r.url,
                error: Some(e),
                packages: vec![],
            },
        })
        .collect())
}

fn listed<'a>(
    id: &str,
    version: &str,
    a: &'a Artifact,
) -> Result<Option<admission::Listed<'a>>, String> {
    let (key_id, public_key, descriptor, signature) =
        match (&a.key_id, &a.public_key, &a.descriptor, &a.signature) {
            (None, None, None, None) => return Ok(None),
            (Some(k), Some(p), Some(d), Some(s)) => (k, p, d, s),
            _ => {
                return Err(format!(
                    "{id} {version}: the registry lists part of a signature (key_id, public_key, descriptor and signature go together)"
                ))
            }
        };
    if key_id.is_empty()
        || key_id.len() > 64
        || !key_id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
    {
        return Err(format!(
            "{id} {version}: the signature's key_id is not valid"
        ));
    }
    Ok(Some(admission::Listed {
        key_id,
        public_key,
        descriptor,
        signature,
    }))
}

fn to_verify<'a>(
    roots: &dyn Roots,
    r: &Registry,
    id: &str,
    version: &str,
    a: &'a Artifact,
) -> Result<Option<admission::Listed<'a>>, String> {
    let l = listed(id, version, a)?;
    if !roots.curated(&r.url) {
        return Ok(None);
    }
    if l.is_some() || reserved(id, roots).is_none() {
        return Ok(l);
    }
    l.map(Some).ok_or_else(|| {
        format!(
            "{id}: a reserved publisher's package needs a curated first-party signature, and registry {} lists none for {id} {version}",
            r.name
        )
    })
}

pub fn stage_from_registry(
    dirs: &Dirs,
    roots: &dyn Roots,
    name: &str,
    id: &str,
    version: Option<&str>,
) -> Result<Candidate, String> {
    let r = registries(dirs)?
        .into_iter()
        .find(|r| r.name == name)
        .ok_or_else(|| format!("no registry {name} in {}", dirs.registries.display()))?;
    let (index, base) = read_index(&r)?;
    let platform = platform();
    let p = index
        .packages
        .get(id)
        .ok_or_else(|| format!("registry {name} does not list {id}"))?;
    let release = match version {
        Some(v) => p
            .releases
            .iter()
            .find(|x| x.version == v && x.artifacts.contains_key(&platform)),
        None => ranked(&p.releases, &platform).into_iter().next(),
    }
    .ok_or_else(|| {
        format!(
            "registry {name} lists no {id}{} for {platform}",
            version.map(|v| format!(" {v}")).unwrap_or_default()
        )
    })?;
    let a = &release.artifacts[&platform];
    let listed = to_verify(roots, &r, id, &release.version, a)?;
    let mut bytes = fetch_artifact(&base, a)?;
    let mut unvouched_signature = None;
    let signing = match listed {
        Some(l) => {
            let (s, archive) =
                admission::verify(roots, &r.url, &l, &platform, (id, &release.version), bytes)?;
            bytes = archive;
            Some(s)
        }
        None => {
            unvouched_signature = unvouched(&r.url, id, &release.version, a, &bytes)?;
            None
        }
    };
    let mut c = stage_signed(
        dirs,
        &bytes,
        Source {
            kind: "registry".into(),
            name: r.name.clone(),
            index: Some(r.url.clone()),
        },
        Some(&Expect {
            id: id.into(),
            version: release.version.clone(),
            sha256: a.sha256.to_ascii_lowercase(),
            size: a.size,
        }),
        signing,
        roots,
        &platform,
    )?;
    if unvouched_signature.is_some() {
        if c.release.tier != "web" {
            let _ = remove_tree(&c.staged);
            return Err(format!(
                "{id} {}: registry {name} signs it as a web package, but it is a native tool",
                release.version
            ));
        }
        c.release.signed = unvouched_signature;
    }
    Ok(c)
}

#[path = "device_admission.rs"]
mod admission;
#[path = "device_bundled.rs"]
mod bundled;
#[path = "device_imports.rs"]
mod imports;
pub use imports::{asks_each_call, effect_label, may_remember};
#[path = "device_jobs.rs"]
mod jobs;
#[path = "device_swap.rs"]
mod swap;
use admission::Signing;

#[cfg(test)]
#[path = "device_tests.rs"]
mod tests;
