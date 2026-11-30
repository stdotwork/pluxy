#[cfg(windows)]
use crate::archive::win;
use crate::archive::{self, parent_beneath, parent_beneath_read, Dir, HashingWriter};
use crate::artifact::{self, PublisherKeys, Tier, VerifiedArchive};
use crate::managed::{random_key, write_private};
use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::fs::{self, File, OpenOptions};
use std::io::{self, Read, Seek, SeekFrom};
#[cfg(unix)]
use std::os::unix::fs::{DirBuilderExt, OpenOptionsExt, PermissionsExt};
use std::path::{Component, Path, PathBuf};

pub const CORE_ID: &str = "pluxy/core";
pub const PROGRAM: &str = if cfg!(windows) { "pluxy.exe" } else { "pluxy" };
const FORMAT: u32 = 1;
const MAX_INDEX: u64 = 1024 * 1024;
const MAX_ARCHIVE: u64 = 512 * 1024 * 1024;
const MAX_UNPACKED: u64 = 512 * 1024 * 1024;
const MAX_ENTRIES: usize = 10_000;

pub fn platform() -> String {
    crate::device::platform()
}

#[derive(Deserialize)]
struct Index {
    format: u32,
    releases: Vec<IndexRelease>,
}

#[derive(Deserialize)]
struct IndexRelease {
    product: String,
    version: String,
    #[serde(default)]
    artifacts: Vec<IndexArtifact>,
}

#[derive(Deserialize)]
struct IndexArtifact {
    platform: String,
    url: String,
    descriptor: String,
    signature: String,
    key_id: String,
}

#[derive(Clone, Debug, Serialize, PartialEq)]
pub struct Available {
    pub version: String,
}

fn read_index(source: &str) -> Result<Index, String> {
    let path = source_path(source)?;
    let f = File::open(&path).map_err(|e| format!("reading the core source {source}: {e}"))?;
    let mut bytes = Vec::new();
    f.take(MAX_INDEX + 1)
        .read_to_end(&mut bytes)
        .map_err(|e| format!("reading the core source {source}: {e}"))?;
    if bytes.len() as u64 > MAX_INDEX {
        return Err("the core source's index is larger than 1 MiB".into());
    }
    let index: Index = serde_json::from_slice(&bytes)
        .map_err(|e| format!("the core source's index is not valid: {e}"))?;
    if index.format != 1 {
        return Err(format!(
            "the core source's index has format {}, which this app does not read",
            index.format
        ));
    }
    Ok(index)
}

pub fn source_path(source: &str) -> Result<PathBuf, String> {
    if source.starts_with("https://") || source.starts_with("http://") {
        return Err("the core source must be an index file on this computer for now".into());
    }
    let p = PathBuf::from(source);
    if !p.is_absolute() {
        return Err("the core source must be given as a full path".into());
    }
    Ok(p)
}

pub fn available(source: &str) -> Result<Vec<Available>, String> {
    let platform = platform();
    Ok(read_index(source)?
        .releases
        .into_iter()
        .filter(|r| r.product == "core" && r.artifacts.iter().any(|a| a.platform == platform))
        .map(|r| Available { version: r.version })
        .collect())
}

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq)]
pub struct FileRecord {
    pub path: String,
    pub size: u64,
    pub executable: bool,
    pub sha256: String,
}

#[derive(Clone, Copy, Debug, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
pub enum Kind {
    Signed,
    Adopted,
    Bundled,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
struct Record {
    format: u32,
    id: String,
    kind: Kind,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    version: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    source: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    key_id: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    descriptor: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    signature: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    adopted_from: Option<String>,
    files: Vec<FileRecord>,
}

#[derive(Clone, Debug, Serialize, PartialEq)]
pub struct Installed {
    pub id: String,
    pub kind: Kind,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub adopted_from: Option<String>,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize, PartialEq)]
pub struct Failed {
    pub version: String,
    pub reason: String,
}

#[derive(Clone, Copy, Debug, Serialize, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
pub enum Chooser {
    App,
    Person,
}

#[derive(Clone, Debug, Default, Serialize, Deserialize, PartialEq)]
pub struct State {
    #[serde(default)]
    pub format: u32,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub selected: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub chosen_by: Option<Chooser>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub previous: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub candidate: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub failed: Option<Failed>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub bundled_for: Option<String>,
}

#[derive(Clone, Debug)]
pub struct Store {
    dir: PathBuf,
}

#[cfg(unix)]
fn private_dir(path: &Path) -> io::Result<()> {
    fs::create_dir_all(path)?;
    fs::set_permissions(path, fs::Permissions::from_mode(0o700))?;
    no_entries(path)
}

#[cfg(unix)]
fn no_entries(path: &Path) -> io::Result<()> {
    #[cfg(target_os = "macos")]
    crate::private_macos::clear_entries(&fs::File::open(path)?)?;
    let _ = path;
    Ok(())
}

#[cfg(windows)]
fn private_dir(path: &Path) -> io::Result<()> {
    crate::private_windows::create_private_dir_all(path)
}

const LINKED: &str = "a link or other reparse point, not a file";

#[cfg(unix)]
fn read_without_following(path: &Path) -> io::Result<Vec<u8>> {
    let mut f = OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK | libc::O_CLOEXEC)
        .open(path)
        .map_err(|e| match e.raw_os_error() {
            Some(libc::ELOOP) => io::Error::new(io::ErrorKind::InvalidData, LINKED),
            _ => e,
        })?;
    if !f.metadata()?.is_file() {
        return Err(io::Error::new(io::ErrorKind::InvalidData, LINKED));
    }
    let mut bytes = Vec::new();
    f.read_to_end(&mut bytes)?;
    Ok(bytes)
}

#[cfg(windows)]
fn read_without_following(path: &Path) -> io::Result<Vec<u8>> {
    use std::os::windows::fs::{MetadataExt, OpenOptionsExt};
    use windows_sys::Win32::Storage::FileSystem::{
        FILE_ATTRIBUTE_REPARSE_POINT, FILE_FLAG_OPEN_REPARSE_POINT,
    };
    let mut f = OpenOptions::new()
        .read(true)
        .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT)
        .open(path)?;
    let m = f.metadata()?;
    if m.file_attributes() & FILE_ATTRIBUTE_REPARSE_POINT != 0 || !m.is_file() {
        return Err(io::Error::new(io::ErrorKind::InvalidData, LINKED));
    }
    let mut bytes = Vec::new();
    f.read_to_end(&mut bytes)?;
    Ok(bytes)
}

#[cfg(unix)]
fn exclusive_dir(path: &Path) -> io::Result<()> {
    fs::DirBuilder::new().mode(0o700).create(path)
}

#[cfg(windows)]
fn exclusive_dir(path: &Path) -> io::Result<()> {
    let (Some(parent), Some(name)) = (path.parent(), path.file_name().and_then(|n| n.to_str()))
    else {
        return Err(io::ErrorKind::InvalidInput.into());
    };
    Dir::open(parent)?.make_new(name)
}

#[cfg(windows)]
fn local_fixed(path: &Path) -> Result<(), String> {
    use std::os::windows::ffi::OsStrExt;
    use std::os::windows::fs::OpenOptionsExt;
    use std::path::Prefix;
    use windows_sys::Win32::Storage::FileSystem::{
        GetDriveTypeW, GetVolumePathNameW, FILE_FLAG_BACKUP_SEMANTICS, FILE_READ_ATTRIBUTES,
        FILE_SHARE_DELETE,
    };
    const DRIVE_FIXED: u32 = 3;
    let refused = || {
        format!(
            "{} is not on a local drive of this computer; the app keeps its core versions only there",
            path.display()
        )
    };
    match path.components().next() {
        Some(Component::Prefix(p))
            if matches!(p.kind(), Prefix::Disk(_) | Prefix::VerbatimDisk(_)) => {}
        _ => return Err(refused()),
    }
    let mut at = path;
    let f = loop {
        match OpenOptions::new()
            .access_mode(FILE_READ_ATTRIBUTES)
            .share_mode(win::SHARE | FILE_SHARE_DELETE)
            .custom_flags(FILE_FLAG_BACKUP_SEMANTICS)
            .open(at)
        {
            Ok(f) => break f,
            Err(e) if e.kind() == io::ErrorKind::NotFound => {
                at = at.parent().ok_or_else(refused)?
            }
            Err(e) => return Err(format!("{}: {e}", at.display())),
        }
    };
    let real = crate::owned::windows::final_path(&f)?;
    let wide: Vec<u16> = real.as_os_str().encode_wide().chain([0]).collect();
    // The volume's root can be one character longer than the path it holds (a trailing backslash,
    // as for `C:` itself).
    let mut root = vec![0u16; wide.len() + 1];
    if unsafe { GetVolumePathNameW(wide.as_ptr(), root.as_mut_ptr(), root.len() as u32) } == 0 {
        return Err(refused());
    }
    if unsafe { GetDriveTypeW(root.as_ptr()) } != DRIVE_FIXED {
        return Err(refused());
    }
    Ok(())
}

fn plain_relative(path: &str) -> bool {
    entry_path(Path::new(path)).ok().flatten().as_deref() == Some(path)
}

const ADOPTED: &str = "custom-";

fn valid_id(id: &str) -> bool {
    !id.is_empty()
        && id.len() <= 80
        && id.as_bytes()[0].is_ascii_alphanumeric()
        && id
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b".+_-".contains(&b))
}

#[cfg(unix)]
pub(crate) fn remove_tree(path: &Path) {
    let _ = fs::remove_dir_all(path);
}

#[cfg(windows)]
pub(crate) fn remove_tree(path: &Path) {
    if fs::remove_dir_all(path).is_ok() {
        return;
    }
    unlock(path);
    let _ = fs::remove_dir_all(path);
}

#[cfg(windows)]
fn unlock(path: &Path) {
    let Ok(m) = fs::symlink_metadata(path) else {
        return;
    };
    if m.is_dir() {
        for e in fs::read_dir(path).into_iter().flatten().flatten() {
            unlock(&e.path());
        }
    } else if m.is_file() {
        if let Ok(f) = crate::private_windows::open_for_access_list(path, false) {
            let _ = crate::private_windows::make_private(&f, false);
        }
    }
}

#[cfg(unix)]
fn lock(path: &Path) -> io::Result<()> {
    let m = fs::symlink_metadata(path)?;
    if m.is_dir() {
        for e in fs::read_dir(path)? {
            lock(&e?.path())?;
        }
        Ok(())
    } else {
        let mode = if m.permissions().mode() & 0o100 != 0 {
            0o500
        } else {
            0o400
        };
        fs::set_permissions(path, fs::Permissions::from_mode(mode))
    }
}

#[cfg(windows)]
fn lock(path: &Path) -> io::Result<()> {
    let m = fs::symlink_metadata(path)?;
    if m.is_dir() {
        for e in fs::read_dir(path)? {
            lock(&e?.path())?;
        }
        Ok(())
    } else {
        let f = crate::private_windows::open_for_access_list(path, false)?;
        crate::private_windows::make_read_only(&f, false)
    }
}

#[cfg(unix)]
fn locked(f: &File, m: &fs::Metadata, executable: bool) -> bool {
    #[cfg(target_os = "macos")]
    if crate::private_macos::has_entries(f).unwrap_or(true) {
        return false;
    }
    let _ = f;
    let mode = m.permissions().mode();
    (mode & 0o100 != 0) == executable && mode & 0o222 == 0
}

#[cfg(windows)]
fn locked(f: &File, _m: &fs::Metadata, _executable: bool) -> bool {
    crate::private_windows::is_read_only(f).unwrap_or(false)
}

fn sha256_of(mut r: impl Read) -> io::Result<(String, u64)> {
    let mut h = Sha256::new();
    let mut buf = [0u8; 64 * 1024];
    let mut n = 0u64;
    loop {
        let k = r.read(&mut buf)?;
        if k == 0 {
            break;
        }
        n += k as u64;
        h.update(&buf[..k]);
    }
    Ok((artifact::hex(&h.finalize()), n))
}

struct Offered {
    a: IndexArtifact,
    signature: [u8; 64],
    d: artifact::Descriptor,
    archive: PathBuf,
}

fn offered(source: &str, version: &str) -> Result<Offered, String> {
    if version.starts_with(ADOPTED) {
        return Err(format!(
            "core versions named {ADOPTED}… are reserved for adopted core programs"
        ));
    }
    let platform = platform();
    let index = read_index(source)?;
    let release = index
        .releases
        .into_iter()
        .find(|r| r.product == "core" && r.version == version)
        .ok_or_else(|| format!("the core source offers no core {version}"))?;
    let a = release
        .artifacts
        .into_iter()
        .find(|a| a.platform == platform)
        .ok_or_else(|| format!("the core source offers no core {version} for {platform}"))?;
    let name = Path::new(&a.url);
    if a.url.is_empty()
        || name.components().count() != 1
        || !matches!(name.components().next(), Some(Component::Normal(_)))
    {
        return Err("a core archive must be a file name beside the source's index".into());
    }
    let signature = artifact::decode_hex::<64>(&a.signature)
        .map_err(|_| "the core release's signature is not 128 hex digits")?;
    let d: artifact::Descriptor = serde_json::from_str(&a.descriptor)
        .map_err(|_| "the core release's descriptor is not valid")?;
    if d.id != CORE_ID || d.tier != Tier::Native || d.version != version {
        return Err(format!(
            "the core source's descriptor names {} {}, not {CORE_ID} {version}",
            d.id, d.version
        ));
    }
    if d.size > MAX_ARCHIVE {
        return Err("the core archive is larger than 512 MiB".into());
    }
    let archive = source_path(source)?
        .parent()
        .ok_or("the core source has no folder")?
        .join(name);
    Ok(Offered {
        a,
        signature,
        d,
        archive,
    })
}

pub fn unpack_release(
    keys: &impl PublisherKeys,
    source: &str,
    version: &str,
    dir: &Path,
) -> Result<(String, Vec<FileRecord>), String> {
    let Offered {
        a,
        signature,
        d: _,
        archive,
    } = offered(source, version)?;
    keys.publisher_key(source, &a.key_id, "pluxy")?;
    let file = File::open(&archive).map_err(|e| format!("{}: {e}", archive.display()))?;
    let verified = artifact::verify_trusted_archive(
        keys,
        source,
        &a.key_id,
        a.descriptor.as_bytes(),
        &signature,
        &platform(),
        file,
    )?;
    let descriptor = artifact::hex(&Sha256::digest(verified.descriptor_bytes()));
    exclusive_dir(dir).map_err(|e| format!("{}: {e}", dir.display()))?;
    let files = unpack(verified.into_archive(), dir, MAX_UNPACKED)?;
    let program = files
        .iter()
        .find(|f| f.path == PROGRAM)
        .ok_or_else(|| format!("the core archive has no {PROGRAM} program at its top"))?;
    if cfg!(unix) && !program.executable {
        return Err(format!("{PROGRAM} in the core archive is not executable"));
    }
    Ok((descriptor, files))
}

impl Store {
    pub fn open(dir: &Path) -> Result<Store, String> {
        #[cfg(windows)]
        local_fixed(dir)?;
        let s = Store { dir: dir.into() };
        private_dir(&s.versions()).map_err(|e| format!("{}: {e}", dir.display()))?;
        private_dir(&s.records()).map_err(|e| format!("{}: {e}", dir.display()))?;
        private_dir(&s.staging()).map_err(|e| format!("{}: {e}", dir.display()))?;
        #[cfg(unix)]
        fs::set_permissions(dir, fs::Permissions::from_mode(0o700))
            .and_then(|_| no_entries(dir))
            .map_err(|e| format!("{}: {e}", dir.display()))?;
        #[cfg(windows)]
        crate::private_windows::make_private_dir(dir)
            .map_err(|e| format!("{}: {e}", dir.display()))?;
        Ok(s)
    }

    pub fn clear_staging(&self) {
        remove_tree(&self.staging());
        let _ = private_dir(&self.staging());
    }

    fn versions(&self) -> PathBuf {
        self.dir.join("versions")
    }

    fn staging(&self) -> PathBuf {
        self.dir.join("staging")
    }

    fn records(&self) -> PathBuf {
        self.dir.join("records")
    }

    fn record_path(&self, id: &str) -> PathBuf {
        self.records().join(format!("{id}.json"))
    }

    pub fn folder(&self, id: &str) -> PathBuf {
        self.versions().join(id)
    }

    pub fn state(&self) -> Result<State, String> {
        Store::state_in(&self.dir)
    }

    pub fn state_in(dir: &Path) -> Result<State, String> {
        let path = dir.join("state.json");
        match read_without_following(&path) {
            Ok(b) => serde_json::from_slice(&b).map_err(|e| format!("{}: {e}", path.display())),
            Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(State::default()),
            Err(e) => Err(format!("{}: {e}", path.display())),
        }
    }

    pub fn save_state(&self, s: &State) -> Result<(), String> {
        let mut s = s.clone();
        s.format = FORMAT;
        let path = self.dir.join("state.json");
        write_private(&path, &serde_json::to_vec_pretty(&s).expect("JSON"))
            .map_err(|e| format!("saving {}: {e}", path.display()))
    }

    fn record(&self, id: &str) -> Result<Record, String> {
        if !valid_id(id) {
            return Err(format!("core {id} is not installed"));
        }
        let path = self.record_path(id);
        let bytes = match fs::read(&path) {
            Ok(b) => b,
            Err(e) if e.kind() == io::ErrorKind::NotFound => {
                return Err(format!("core {id} is not installed"))
            }
            Err(e) => return Err(format!("{}: {e}", path.display())),
        };
        let r: Record =
            serde_json::from_slice(&bytes).map_err(|e| format!("{}: {e}", path.display()))?;
        let folder = fs::symlink_metadata(self.folder(id)).is_ok_and(|m| m.is_dir());
        let mut paths = std::collections::HashSet::new();
        if r.format != FORMAT
            || r.id != id
            || !folder
            || !r
                .files
                .iter()
                .all(|f| plain_relative(&f.path) && paths.insert(f.path.as_str()))
        {
            return Err(format!(
                "core {id} is not installed properly: install it again"
            ));
        }
        Ok(r)
    }

    pub fn list(&self) -> Vec<Installed> {
        let mut ids: Vec<String> = fs::read_dir(self.records())
            .into_iter()
            .flatten()
            .flatten()
            .filter_map(|e| {
                let name = e.file_name().into_string().ok()?;
                name.strip_suffix(".json").map(String::from)
            })
            .collect();
        ids.sort();
        ids.into_iter()
            .filter_map(|id| self.record(&id).ok())
            .map(|r| Installed {
                id: r.id,
                kind: r.kind,
                version: r.version,
                adopted_from: r.adopted_from,
            })
            .collect()
    }

    pub fn installed(&self, id: &str) -> bool {
        self.record(id).is_ok()
    }

    pub fn version(&self, id: &str) -> Result<Option<String>, String> {
        Ok(self.record(id)?.version)
    }

    pub fn program(&self, id: &str) -> Result<File, String> {
        let r = self.record(id)?;
        let again = match r.kind {
            Kind::Signed => "install it again",
            Kind::Adopted => "adopt it again",
            Kind::Bundled => "the app copies it in again at its next start",
        };
        let folder = self.folder(id);
        let root = Dir::open(&folder).map_err(|e| format!("core {id}: {e}"))?;
        let mut seen = 0usize;
        let mut program = None;
        for f in &r.files {
            let changed = || {
                format!(
                    "core {id} changed since it was installed ({}): {again}",
                    f.path
                )
            };
            let (dir, name) = parent_beneath(&root, &f.path, false).map_err(|_| changed())?;
            let file = dir.read(&name).map_err(|_| changed())?;
            let m = file.metadata().map_err(|e| e.to_string())?;
            if !m.is_file() || m.len() != f.size || !locked(&file, &m, f.executable) {
                return Err(changed());
            }
            let (sha, size) =
                sha256_of((&file).take(f.size + 1)).map_err(|e| format!("core {id}: {e}"))?;
            if sha != f.sha256 || size != f.size {
                return Err(changed());
            }
            seen += 1;
            if f.path == PROGRAM {
                program = Some(file);
            }
        }
        if count_files(&folder) != seen {
            return Err(format!(
                "core {id} changed since it was installed (files were added): {again}"
            ));
        }
        let mut program = program.ok_or_else(|| format!("core {id} has no {PROGRAM} program"))?;
        program
            .seek(SeekFrom::Start(0))
            .map_err(|e| e.to_string())?;
        Ok(program)
    }

    pub fn remove(&self, id: &str) {
        if !valid_id(id) {
            return;
        }
        remove_tree(&self.folder(id));
        let _ = fs::remove_file(self.record_path(id));
    }

    pub fn prune(&self, keep: &[&str]) {
        for v in self.list() {
            if !keep.contains(&v.id.as_str()) {
                self.remove(&v.id);
            }
        }
    }

    pub fn stage(
        &self,
        keys: &impl PublisherKeys,
        source: &str,
        version: &str,
    ) -> Result<Staged, String> {
        let Offered {
            a,
            signature,
            d,
            archive: from,
        } = offered(source, version)?;
        let platform = platform();
        keys.publisher_key(source, &a.key_id, "pluxy")?;
        let staged = self.staging().join(format!("{}.tar.gz", random_key()));
        let copied = (|| -> Result<File, String> {
            let src = File::open(&from).map_err(|e| format!("{}: {e}", from.display()))?;
            #[cfg(unix)]
            let mut dst = OpenOptions::new()
                .read(true)
                .write(true)
                .create_new(true)
                .mode(0o600)
                .open(&staged)
                .map_err(|e| e.to_string())?;
            #[cfg(windows)]
            let mut dst =
                crate::private_windows::create_new_private(&staged).map_err(|e| e.to_string())?;
            let n = io::copy(&mut src.take(d.size + 1), &mut dst).map_err(|e| e.to_string())?;
            if n != d.size {
                return Err("archive size differs from signed descriptor".into());
            }
            dst.sync_all().map_err(|e| e.to_string())?;
            #[cfg(windows)]
            let dst = {
                use std::os::windows::fs::OpenOptionsExt;
                drop(dst);
                OpenOptions::new()
                    .read(true)
                    .share_mode(windows_sys::Win32::Storage::FileSystem::FILE_SHARE_READ)
                    .open(&staged)
                    .map_err(|e| e.to_string())?
            };
            Ok(dst)
        })();
        let file = match copied {
            Ok(f) => f,
            Err(e) => {
                let _ = fs::remove_file(&staged);
                return Err(e);
            }
        };
        match artifact::verify_trusted_archive(
            keys,
            source,
            &a.key_id,
            a.descriptor.as_bytes(),
            &signature,
            &platform,
            file,
        ) {
            Ok(verified) => Ok(Staged {
                verified: Some(verified),
                path: staged,
                source: source.into(),
                key_id: a.key_id,
            }),
            Err(e) => {
                let _ = fs::remove_file(&staged);
                Err(e)
            }
        }
    }

    pub fn install(&self, mut staged: Staged) -> Result<String, String> {
        let verified = staged.verified.take().ok_or("already installed")?;
        let d = verified.descriptor().clone();
        let descriptor = String::from_utf8(verified.descriptor_bytes().to_vec())
            .map_err(|_| "descriptor is not UTF-8")?;
        let signature = artifact::hex(verified.signature_bytes());
        let id = d.version.clone();
        if !valid_id(&id) || id.starts_with(ADOPTED) {
            return Err(format!("core {id} cannot be installed under that name"));
        }
        let tmp = self.staging().join(random_key());
        let result = (|| {
            exclusive_dir(&tmp).map_err(|e| e.to_string())?;
            let files = unpack(verified.into_archive(), &tmp, MAX_UNPACKED)?;
            let program = files
                .iter()
                .find(|f| f.path == PROGRAM)
                .ok_or_else(|| format!("the core archive has no {PROGRAM} program at its top"))?;
            if cfg!(unix) && !program.executable {
                return Err(format!("{PROGRAM} in the core archive is not executable"));
            }
            self.finish(
                &tmp,
                Record {
                    format: FORMAT,
                    id: id.clone(),
                    kind: Kind::Signed,
                    version: Some(d.version.clone()),
                    source: Some(staged.source.clone()),
                    key_id: Some(staged.key_id.clone()),
                    descriptor: Some(descriptor),
                    signature: Some(signature),
                    adopted_from: None,
                    files,
                },
            )
        })();
        if result.is_err() {
            remove_tree(&tmp);
        }
        result.map(|()| id)
    }

    fn finish(&self, tmp: &Path, r: Record) -> Result<(), String> {
        let fail = |e: String| format!("installing core {}: {e}", r.id);
        lock(tmp).map_err(|e| fail(e.to_string()))?;
        let folder = self.folder(&r.id);
        let old = match fs::symlink_metadata(&folder) {
            Ok(_) => {
                let aside = self.staging().join(random_key());
                fs::rename(&folder, &aside).map_err(|e| fail(e.to_string()))?;
                Some(aside)
            }
            Err(_) => None,
        };
        let bytes = serde_json::to_vec_pretty(&r).expect("JSON");
        let done = fs::rename(tmp, &folder)
            .map_err(|e| e.to_string())
            .and_then(|()| {
                write_private(&self.record_path(&r.id), &bytes).map_err(|e| e.to_string())
            });
        match (done, old) {
            (Ok(()), old) => {
                if let Some(old) = old {
                    remove_tree(&old);
                }
                Ok(())
            }
            (Err(e), old) => {
                if fs::symlink_metadata(tmp).is_err() {
                    remove_tree(&folder);
                }
                if let Some(old) = old {
                    let _ = fs::rename(&old, &folder);
                }
                Err(fail(e))
            }
        }
    }

    pub fn inspect(path: &Path) -> Result<(String, u64), String> {
        if !path.is_absolute() {
            return Err("the core program must be given as a full path".into());
        }
        let f = open_program(path)?;
        let size = f.metadata().map_err(|e| e.to_string())?.len();
        let (sha, n) = sha256_of((&f).take(size + 1)).map_err(|e| e.to_string())?;
        if n != size {
            return Err(format!("{} changed while it was read", path.display()));
        }
        Ok((sha, size))
    }

    pub fn adopted_id(sha256: &str) -> String {
        format!("{ADOPTED}{sha256}")
    }

    pub fn adopt(&self, path: &Path, sha256: &str, size: u64) -> Result<(String, bool), String> {
        artifact::decode_hex::<32>(sha256).map_err(|_| "not a SHA-256")?;
        let id = Self::adopted_id(sha256);
        if let Ok(r) = self.record(&id) {
            match r.files.as_slice() {
                [f] if r.kind == Kind::Adopted && f.sha256 == sha256 => {
                    if self.program(&id).is_ok() {
                        return Ok((id, false));
                    }
                }
                _ => return Err(format!("core {id} is installed, but not as this program")),
            }
        }
        let changed = || {
            format!(
                "{} changed after you confirmed it: adopt it again",
                path.display()
            )
        };
        let tmp = self.staging().join(random_key());
        let result = (|| {
            exclusive_dir(&tmp).map_err(|e| e.to_string())?;
            let src = open_program(path).map_err(|_| changed())?;
            if src.metadata().map_err(|e| e.to_string())?.len() != size {
                return Err(changed());
            }
            let mut src = src.take(size + 1);
            let mut dst = Dir::open(&tmp)
                .and_then(|d| d.create(PROGRAM, true))
                .map_err(|e| e.to_string())?;
            let mut h = HashingWriter {
                inner: &mut dst,
                hash: Sha256::new(),
                size: 0,
            };
            io::copy(&mut src, &mut h).map_err(|e| e.to_string())?;
            let (got, copied) = (artifact::hex(&h.hash.finalize()), h.size);
            dst.sync_all().map_err(|e| e.to_string())?;
            // Closed before the copy is moved into place and run: a file open for writing cannot
            // be run (ETXTBSY).
            drop(dst);
            if got != sha256 || copied != size {
                return Err(changed());
            }
            self.finish(
                &tmp,
                Record {
                    format: FORMAT,
                    id: id.clone(),
                    kind: Kind::Adopted,
                    version: None,
                    source: None,
                    key_id: None,
                    descriptor: None,
                    signature: None,
                    adopted_from: Some(path.display().to_string()),
                    files: vec![FileRecord {
                        path: PROGRAM.into(),
                        size,
                        executable: true,
                        sha256: got,
                    }],
                },
            )
        })();
        if result.is_err() {
            remove_tree(&tmp);
        }
        result.map(|()| (id, true))
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum BundledRefusal {
    Damaged(String),
    Conflict(String),
    Store(String),
}

impl BundledRefusal {
    pub fn message(&self) -> &str {
        match self {
            BundledRefusal::Damaged(m) | BundledRefusal::Conflict(m) | BundledRefusal::Store(m) => {
                m
            }
        }
    }
}

impl Store {
    pub fn install_bundled(
        &self,
        manifest: &crate::bundled_manifest::Manifest,
        place: &crate::bundled_core::Place,
        app_version: &str,
    ) -> Result<bool, BundledRefusal> {
        let id = manifest.version.as_str();
        let damaged = |why: String| {
            BundledRefusal::Damaged(format!(
                "The core that came with the app (core {id}) is damaged ({why}): reinstall or update the app."
            ))
        };
        if !valid_id(id) || id.starts_with(ADOPTED) {
            return Err(damaged(format!("{id} is not a core version")));
        }
        let wanted: Vec<FileRecord> = manifest
            .files
            .iter()
            .map(|f| FileRecord {
                path: f.path.clone(),
                size: f.size,
                executable: f.executable,
                sha256: f.sha256.clone(),
            })
            .collect();
        if let Ok(r) = self.record(id) {
            let key = |f: &FileRecord| (f.path.clone(), f.size, f.executable, f.sha256.clone());
            let mut have: Vec<_> = r.files.iter().map(key).collect();
            let mut want: Vec<_> = wanted.iter().map(key).collect();
            have.sort();
            want.sort();
            if have != want {
                return Err(BundledRefusal::Conflict(format!(
                    "The app's own cores hold a core {id} with other files than the core {id} that came with the app, so the app did not install its own. The one installed stays as it is."
                )));
            }
            if self.program(id).is_ok() {
                return Ok(false);
            }
        }
        let tmp = self.staging().join(random_key());
        let result = (|| {
            exclusive_dir(&tmp)
                .map_err(|e| BundledRefusal::Store(format!("{}: {e}", tmp.display())))?;
            let root = Dir::open(&tmp).map_err(|e| BundledRefusal::Store(e.to_string()))?;
            let open_source =
                |p: &Path| Dir::open_read(p).map_err(|e| damaged(format!("{}: {e}", p.display())));
            let program_name = place
                .program
                .file_name()
                .and_then(|n| n.to_str())
                .ok_or_else(|| damaged("the core program has no name".into()))?;
            let programs = open_source(place.program.parent().unwrap_or(Path::new("")))?;
            let mut bundled = None;
            for f in &wanted {
                let (from, rel) = if f.path == PROGRAM {
                    (&programs, program_name)
                } else {
                    let rel = f
                        .path
                        .strip_prefix("bundled/")
                        .ok_or_else(|| damaged(format!("{} is not under bundled/", f.path)))?;
                    if bundled.is_none() {
                        bundled = Some(open_source(&place.bundled)?);
                    }
                    (bundled.as_ref().expect("opened above"), rel)
                };
                let missing = |e: io::Error| damaged(format!("{}: {e}", f.path));
                let (parent, name) = parent_beneath_read(from, rel).map_err(missing)?;
                let src = parent.read(&name).map_err(missing)?;
                let m = src.metadata().map_err(missing)?;
                if !m.is_file() {
                    return Err(damaged(format!("{} is not a regular file", f.path)));
                }
                if m.len() != f.size {
                    return Err(damaged(format!(
                        "{} is {} bytes, not {}",
                        f.path,
                        m.len(),
                        f.size
                    )));
                }
                let (dir, dname) = parent_beneath(&root, &f.path, true)
                    .map_err(|e| BundledRefusal::Store(format!("{}: {e}", f.path)))?;
                let mut out = dir
                    .create(&dname, f.executable)
                    .map_err(|e| BundledRefusal::Store(format!("{}: {e}", f.path)))?;
                let mut h = HashingWriter {
                    inner: &mut out,
                    hash: Sha256::new(),
                    size: 0,
                };
                io::copy(&mut (&src).take(f.size + 1), &mut h).map_err(missing)?;
                let (got, copied) = (artifact::hex(&h.hash.finalize()), h.size);
                if got != f.sha256 || copied != f.size {
                    return Err(damaged(format!(
                        "{} differs from what the app lists",
                        f.path
                    )));
                }
                out.sync_all()
                    .map_err(|e| BundledRefusal::Store(format!("{}: {e}", f.path)))?;
            }
            drop((programs, bundled, root));
            self.finish(
                &tmp,
                Record {
                    format: FORMAT,
                    id: id.to_string(),
                    kind: Kind::Bundled,
                    version: Some(id.to_string()),
                    source: Some(format!("bundled with app {app_version}")),
                    key_id: None,
                    descriptor: None,
                    signature: None,
                    adopted_from: None,
                    files: wanted.clone(),
                },
            )
            .map_err(BundledRefusal::Store)
        })();
        if result.is_err() {
            remove_tree(&tmp);
        }
        result.map(|()| true)
    }
}

#[cfg(unix)]
fn open_program(path: &Path) -> Result<File, String> {
    let f = OpenOptions::new()
        .read(true)
        .custom_flags(libc::O_NONBLOCK | libc::O_NOCTTY)
        .open(path)
        .map_err(|e| format!("{}: {e}", path.display()))?;
    let m = f.metadata().map_err(|e| e.to_string())?;
    if !m.is_file() {
        return Err(format!("{} is not a regular file", path.display()));
    }
    if m.permissions().mode() & 0o111 == 0 {
        return Err(format!("{} is not executable", path.display()));
    }
    if m.len() > MAX_ARCHIVE {
        return Err(format!("{} is larger than 512 MiB", path.display()));
    }
    Ok(f)
}

#[cfg(windows)]
fn open_program(path: &Path) -> Result<File, String> {
    let f = File::open(path).map_err(|e| format!("{}: {e}", path.display()))?;
    let m = f.metadata().map_err(|e| e.to_string())?;
    if !m.is_file() {
        return Err(format!("{} is not a regular file", path.display()));
    }
    crate::owned::windows::image(&f, path)?;
    if m.len() > MAX_ARCHIVE {
        return Err(format!("{} is larger than 512 MiB", path.display()));
    }
    // Reading its first bytes moved the file's position (Windows' positional reads do).
    (&f).seek(SeekFrom::Start(0)).map_err(|e| e.to_string())?;
    Ok(f)
}

fn count_files(dir: &Path) -> usize {
    let mut n = 0;
    for e in fs::read_dir(dir).into_iter().flatten().flatten() {
        match e.file_type() {
            Ok(t) if t.is_dir() => n += count_files(&e.path()),
            _ => n += 1,
        }
    }
    n
}

pub struct Staged {
    verified: Option<VerifiedArchive<File>>,
    path: PathBuf,
    source: String,
    key_id: String,
}

impl Staged {
    pub fn version(&self) -> &str {
        self.verified
            .as_ref()
            .map_or("", |v| v.descriptor().version.as_str())
    }
    pub fn sha256(&self) -> &str {
        self.verified
            .as_ref()
            .map_or("", |v| v.descriptor().sha256.as_str())
    }
    pub fn key_id(&self) -> &str {
        &self.key_id
    }
    pub fn source(&self) -> &str {
        &self.source
    }
    pub fn path(&self) -> &Path {
        &self.path
    }
}

impl Drop for Staged {
    fn drop(&mut self) {
        // Closed first: Windows removes no file the store still holds open.
        drop(self.verified.take());
        let _ = fs::remove_file(&self.path);
    }
}

fn entry_path(raw: &Path) -> Result<Option<String>, String> {
    let mut parts = Vec::new();
    for c in raw.components() {
        match c {
            Component::CurDir => {}
            Component::Normal(p) => {
                let p = p.to_str().ok_or("an archive entry's name is not UTF-8")?;
                #[cfg(windows)]
                if crate::vault::windows_refuses(p) {
                    return Err(format!(
                        "archive entry {} has a name Windows cannot hold",
                        raw.display()
                    ));
                }
                parts.push(p.to_string());
            }
            _ => return Err(format!("archive entry {} leaves its folder", raw.display())),
        }
    }
    Ok((!parts.is_empty()).then(|| parts.join("/")))
}

fn unpack(archive: impl Read, dir: &Path, limit: u64) -> Result<Vec<FileRecord>, String> {
    let policy = archive::Policy {
        subject: "the core archive",
        max_entries: MAX_ENTRIES,
        max_stream: limit,
        max_file_bytes: limit,
        windows_names: cfg!(windows),
        modes: archive::Modes::Private,
    };
    let files = archive::unpack(archive, dir, &policy, |_, _| Ok(()))?;
    Ok(files
        .into_iter()
        .map(|f| FileRecord {
            path: f.path,
            size: f.size,
            executable: f.executable,
            sha256: f.sha256,
        })
        .collect())
}

pub struct ConfigSnapshot {
    path: PathBuf,
    bytes: Option<Vec<u8>>,
}

impl ConfigSnapshot {
    fn kept_path(store: &Store) -> PathBuf {
        store.dir.join("config-last-good.json")
    }

    fn absent_path(store: &Store) -> PathBuf {
        store.dir.join("config-last-good.absent")
    }

    fn restored_path(path: &Path) -> PathBuf {
        path.with_extension("restored")
    }

    pub fn take(store: &Store, path: &Path) -> Result<ConfigSnapshot, String> {
        let bytes = match fs::read(path) {
            Ok(b) => Some(b),
            Err(e) if e.kind() == io::ErrorKind::NotFound => None,
            Err(e) => return Err(format!("{}: {e}", path.display())),
        };
        let (keep, drop) = match bytes {
            Some(_) => (Self::kept_path(store), Self::absent_path(store)),
            None => (Self::absent_path(store), Self::kept_path(store)),
        };
        for drop in [Self::restored_path(path), drop] {
            match fs::remove_file(&drop) {
                Err(e) if e.kind() != io::ErrorKind::NotFound => {
                    return Err(format!("{}: {e}", drop.display()))
                }
                _ => {}
            }
        }
        write_private(&keep, bytes.as_deref().unwrap_or_default())
            .map_err(|e| format!("{}: {e}", keep.display()))?;
        Ok(ConfigSnapshot {
            path: path.into(),
            bytes,
        })
    }

    pub fn kept(store: &Store, path: &Path) -> Result<Option<ConfigSnapshot>, String> {
        if fs::symlink_metadata(Self::restored_path(path)).is_ok() {
            return Ok(None);
        }
        let kept = Self::kept_path(store);
        let bytes = match fs::read(&kept) {
            Ok(b) => Some(b),
            Err(e) if e.kind() == io::ErrorKind::NotFound => {
                let absent = Self::absent_path(store);
                match fs::symlink_metadata(&absent) {
                    Ok(_) => None,
                    Err(e) => {
                        return Err(format!(
                            "the app was switching cores, and its copy of the config is missing ({}: {e}); check {} and remove the candidate from {}",
                            kept.display(),
                            path.display(),
                            store.dir.join("state.json").display()
                        ))
                    }
                }
            }
            Err(e) => return Err(format!("reading {}: {e}", kept.display())),
        };
        Ok(Some(ConfigSnapshot {
            path: path.into(),
            bytes,
        }))
    }

    pub fn kept_at(&self, store: &Store) -> PathBuf {
        match self.bytes {
            Some(_) => Self::kept_path(store),
            None => Self::absent_path(store),
        }
    }

    pub fn restore(&self) -> Result<(), String> {
        match &self.bytes {
            Some(b) => write_private(&self.path, b),
            None => match fs::remove_file(&self.path) {
                Err(e) if e.kind() != io::ErrorKind::NotFound => Err(e),
                _ => Ok(()),
            },
        }
        .map_err(|e| format!("restoring {}: {e}", self.path.display()))?;
        let _ = write_private(&Self::restored_path(&self.path), b"");
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_local_builds_version_is_a_core_id() {
        assert!(valid_id("0.1.0+local.0123456789ab"));
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn the_store_passes_no_access_list_on() {
        let dir = std::env::temp_dir().join(format!("pluxy-cores-acl-{}", random_key()));
        let cores = dir.join("cores");
        fs::create_dir_all(cores.join("versions")).unwrap();
        for d in [&cores, &cores.join("versions")] {
            crate::private_macos::add_entry(
                d,
                "everyone allow list,file_inherit,directory_inherit",
            );
        }
        let store = Store::open(&cores).unwrap();
        let has =
            |p: &Path| crate::private_macos::has_entries(&fs::File::open(p).unwrap()).unwrap();
        for d in [
            &cores,
            &store.versions(),
            &store.records(),
            &store.staging(),
        ] {
            assert!(!has(d), "{}", d.display());
        }
        fs::remove_dir_all(dir).unwrap();
    }

    #[cfg(target_os = "macos")]
    #[test]
    fn a_program_with_an_access_list_entry_is_not_run() {
        let dir = std::env::temp_dir().join(format!("pluxy-cores-acl-{}", random_key()));
        fs::create_dir_all(&dir).unwrap();
        let src = dir.join("pluxy");
        fs::write(&src, b"#!/bin/sh\nexit 0\n").unwrap();
        fs::set_permissions(&src, fs::Permissions::from_mode(0o755)).unwrap();
        let (sha, size) = sha256_of(File::open(&src).unwrap()).unwrap();
        let store = Store::open(&dir.join("cores")).unwrap();
        let (id, _) = store.adopt(&src, &sha, size).unwrap();
        store.program(&id).unwrap();
        crate::private_macos::add_entry(&store.folder(&id).join(PROGRAM), "everyone allow write");
        let e = store.program(&id).unwrap_err();
        assert!(e.contains("changed since it was installed"), "{e}");
        let _ = std::process::Command::new("/bin/chmod")
            .args(["-R", "u+w"])
            .arg(&dir)
            .status();
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn the_kept_record_named_is_the_one_kept() {
        let dir = std::env::temp_dir().join(format!("pluxy-kept-{}", random_key()));
        let store = Store::open(&dir.join("cores")).unwrap();
        let config = dir.join("config.json");
        let none = ConfigSnapshot::take(&store, &config).unwrap();
        assert_eq!(
            none.kept_at(&store),
            dir.join("cores/config-last-good.absent")
        );
        assert!(none.kept_at(&store).exists());
        fs::write(&config, b"{}").unwrap();
        let some = ConfigSnapshot::take(&store, &config).unwrap();
        assert_eq!(
            some.kept_at(&store),
            dir.join("cores/config-last-good.json")
        );
        assert!(some.kept_at(&store).exists());
        fs::remove_dir_all(dir).unwrap();
    }

    fn gz_tar(entries: &[(&str, tar::EntryType, Vec<u8>)]) -> Vec<u8> {
        let gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
        let mut b = tar::Builder::new(gz);
        for (name, kind, data) in entries {
            let mut h = tar::Header::new_ustar();
            h.as_old_mut().name[..name.len()].copy_from_slice(name.as_bytes());
            h.set_entry_type(*kind);
            h.set_size(data.len() as u64);
            h.set_mode(0o755);
            h.set_cksum();
            b.append(&h, &data[..]).unwrap();
        }
        b.into_inner().unwrap().finish().unwrap()
    }

    #[test]
    fn every_decompressed_byte_counts_toward_the_limit() {
        let limit = 1 << 20;
        for (name, kind) in [
            (".", tar::EntryType::Directory),
            ("dir", tar::EntryType::Directory),
        ] {
            let dir = std::env::temp_dir().join(format!("pluxy-unpack-{}", random_key()));
            fs::create_dir_all(&dir).unwrap();
            let archive = gz_tar(&[
                (name, kind, vec![0u8; 2 << 20]),
                ("pluxy", tar::EntryType::Regular, b"x".to_vec()),
            ]);
            let r = unpack(&archive[..], &dir, limit);
            fs::remove_dir_all(&dir).unwrap();
            assert!(r.unwrap_err().contains("more than 1 MiB"), "{name}");
        }
        let dir = std::env::temp_dir().join(format!("pluxy-unpack-{}", random_key()));
        fs::create_dir_all(&dir).unwrap();
        let archive = gz_tar(&[
            (".", tar::EntryType::Directory, Vec::new()),
            ("pluxy", tar::EntryType::Regular, b"x".to_vec()),
        ]);
        let files = unpack(&archive[..], &dir, limit).unwrap();
        fs::remove_dir_all(&dir).unwrap();
        assert_eq!(files.len(), 1);
    }

    fn temp(name: &str) -> PathBuf {
        std::env::temp_dir().join(format!("pluxy-cores-{name}-{}", random_key()))
    }

    fn layout() -> Vec<(&'static str, tar::EntryType, Vec<u8>)> {
        vec![
            (PROGRAM, tar::EntryType::Regular, b"MZ program".to_vec()),
            ("bundled", tar::EntryType::Directory, Vec::new()),
            (
                "bundled/index.json",
                tar::EntryType::Regular,
                b"{}".to_vec(),
            ),
        ]
    }

    fn install(store: &Store, id: &str, entries: &[(&str, tar::EntryType, Vec<u8>)]) {
        let tmp = store.staging().join(random_key());
        exclusive_dir(&tmp).unwrap();
        let files = unpack(&gz_tar(entries)[..], &tmp, MAX_UNPACKED).unwrap();
        store
            .finish(
                &tmp,
                Record {
                    format: FORMAT,
                    id: id.into(),
                    kind: Kind::Signed,
                    version: Some(id.into()),
                    source: None,
                    key_id: None,
                    descriptor: None,
                    signature: None,
                    adopted_from: None,
                    files,
                },
            )
            .unwrap();
    }

    fn writable(path: &Path) {
        #[cfg(unix)]
        {
            let mode = fs::metadata(path).unwrap().permissions().mode();
            fs::set_permissions(path, fs::Permissions::from_mode(mode | 0o200)).unwrap();
        }
        #[cfg(windows)]
        {
            let f = crate::private_windows::open_for_access_list(path, false).unwrap();
            crate::private_windows::make_private(&f, false).unwrap();
        }
    }

    fn link_folder(target: &Path, link: &Path) {
        #[cfg(unix)]
        std::os::unix::fs::symlink(target, link).unwrap();
        #[cfg(windows)]
        crate::private_windows::tests::junction(target, link);
    }

    #[test]
    #[cfg(unix)]
    fn a_state_file_that_is_a_link_is_not_read() {
        let dir = temp("state-link");
        let store = Store::open(&dir).unwrap();
        store
            .save_state(&State {
                selected: Some("1.0.0".into()),
                ..State::default()
            })
            .unwrap();
        assert_eq!(
            Store::state_in(&dir).unwrap().selected.as_deref(),
            Some("1.0.0")
        );
        let elsewhere = temp("state-link-target");
        fs::create_dir_all(&elsewhere).unwrap();
        fs::write(elsewhere.join("state.json"), br#"{"selected":"9.9.9"}"#).unwrap();
        fs::remove_file(dir.join("state.json")).unwrap();
        std::os::unix::fs::symlink(elsewhere.join("state.json"), dir.join("state.json")).unwrap();
        let e = Store::state_in(&dir).unwrap_err();
        assert!(e.contains("a link"), "{e}");
        assert_eq!(
            fs::read(elsewhere.join("state.json")).unwrap(),
            br#"{"selected":"9.9.9"}"#
        );
        remove_tree(&dir);
        remove_tree(&elsewhere);
    }

    #[test]
    #[cfg(unix)]
    fn a_state_file_that_is_a_pipe_does_not_block_the_read() {
        let dir = temp("state-pipe");
        fs::create_dir_all(&dir).unwrap();
        let path = dir.join("state.json");
        let made = std::process::Command::new("mkfifo")
            .arg(&path)
            .status()
            .unwrap();
        assert!(made.success());
        let e = Store::state_in(&dir).unwrap_err();
        assert!(e.contains("not a file"), "{e}");
        remove_tree(&dir);
    }

    #[test]
    fn an_installed_version_starts_only_as_installed() {
        let dir = temp("check");
        let store = Store::open(&dir).unwrap();
        for v in ["1.0.0", "2.0.0", "3.0.0", "4.0.0"] {
            install(&store, v, &layout());
        }
        let mut program = store.program("1.0.0").unwrap();
        let mut bytes = Vec::new();
        program.read_to_end(&mut bytes).unwrap();
        assert_eq!(bytes, b"MZ program");
        drop(program);
        let index = |v: &str| store.folder(v).join("bundled").join("index.json");
        assert!(
            OpenOptions::new()
                .append(true)
                .open(index("1.0.0"))
                .is_err(),
            "an installed file can be written to"
        );
        let changed = |v: &str| {
            let e = store.program(v).unwrap_err();
            assert!(e.contains("changed since it was installed"), "{v}: {e}");
        };

        writable(&index("1.0.0"));
        changed("1.0.0");
        writable(&index("2.0.0"));
        fs::write(index("2.0.0"), b"{ }").unwrap();
        lock(&index("2.0.0")).unwrap();
        changed("2.0.0");
        fs::write(store.folder("3.0.0").join("extra"), b"x").unwrap();
        changed("3.0.0");
        let copy = dir.join("copy");
        fs::create_dir(&copy).unwrap();
        fs::write(copy.join("index.json"), b"{}").unwrap();
        #[cfg(unix)]
        fs::set_permissions(copy.join("index.json"), fs::Permissions::from_mode(0o755)).unwrap();
        lock(&copy).unwrap();
        let bundled = store.folder("4.0.0").join("bundled");
        fs::rename(&bundled, dir.join("aside")).unwrap();
        link_folder(&copy, &bundled);
        changed("4.0.0");

        for v in ["1.0.0", "2.0.0", "3.0.0", "4.0.0"] {
            store.remove(v);
            assert!(!store.folder(v).exists(), "{v} was not removed");
        }
        remove_tree(&dir);
    }

    #[test]
    fn an_adopted_program_is_copied_in_and_checked() {
        let dir = temp("adopt");
        let store = Store::open(&dir.join("cores")).unwrap();
        let program = dir.join(if cfg!(windows) {
            "custom.exe"
        } else {
            "custom"
        });
        fs::write(&program, b"MZ custom program").unwrap();
        #[cfg(unix)]
        fs::set_permissions(&program, fs::Permissions::from_mode(0o755)).unwrap();
        let (sha, size) = Store::inspect(&program).unwrap();
        assert_eq!(size, 17);
        let (id, copied) = store.adopt(&program, &sha, size).unwrap();
        assert!(copied);
        assert_eq!(id, Store::adopted_id(&sha));
        let mut bytes = Vec::new();
        store.program(&id).unwrap().read_to_end(&mut bytes).unwrap();
        assert_eq!(bytes, b"MZ custom program");
        fs::write(&program, b"MZ other program!").unwrap();
        store.remove(&id);
        assert!(store
            .adopt(&program, &sha, size)
            .unwrap_err()
            .contains("changed after you confirmed it"));
        let text = dir.join(if cfg!(windows) { "text.exe" } else { "text" });
        fs::write(&text, b"just some text").unwrap();
        assert!(Store::inspect(&text).is_err());
        remove_tree(&dir);
    }

    #[cfg(windows)]
    #[test]
    fn the_store_is_private_and_its_files_read_only_on_windows() {
        use crate::private_windows::{is_private, is_read_only, open_for_access_list};
        let dir = temp("private");
        fs::create_dir_all(&dir).unwrap();
        let f = open_for_access_list(&dir, true).unwrap();
        assert!(
            !is_private(&f).unwrap(),
            "a new temporary folder is private already"
        );
        drop(f);
        let store = Store::open(&dir).unwrap();
        install(&store, "1.0.0", &layout());
        let version = store.folder("1.0.0");
        for d in [
            dir.clone(),
            store.versions(),
            store.records(),
            store.staging(),
            version.clone(),
            version.join("bundled"),
        ] {
            let f = open_for_access_list(&d, true).unwrap();
            assert!(is_private(&f).unwrap(), "{} is not private", d.display());
        }
        for file in [
            version.join(PROGRAM),
            version.join("bundled").join("index.json"),
        ] {
            let f = open_for_access_list(&file, false).unwrap();
            assert!(
                is_read_only(&f).unwrap(),
                "{} is not read-only",
                file.display()
            );
        }
        let record = store.record_path("1.0.0");
        let f = open_for_access_list(&record, false).unwrap();
        assert!(is_private(&f).unwrap() && !is_read_only(&f).unwrap());
        drop(f);
        remove_tree(&dir);
    }

    #[cfg(windows)]
    #[test]
    fn names_windows_cannot_hold_are_refused() {
        // Not `a:stream`: a one-letter name before `:` is a drive on Windows.
        for name in [
            "ab:stream",
            "CON",
            "nul.txt",
            "NUL .txt",
            "COM\u{b9}",
            "dot.",
            "space ",
        ] {
            let dir = temp("names");
            fs::create_dir_all(&dir).unwrap();
            let archive = gz_tar(&[
                (PROGRAM, tar::EntryType::Regular, b"MZ".to_vec()),
                (name, tar::EntryType::Regular, b"x".to_vec()),
            ]);
            let e = unpack(&archive[..], &dir, MAX_UNPACKED).unwrap_err();
            assert!(e.contains("Windows cannot hold"), "{name}: {e}");
            remove_tree(&dir);
        }
    }

    #[test]
    fn names_differing_only_in_case_are_refused() {
        let twins: [&[(&str, tar::EntryType, Vec<u8>)]; 3] = [
            &[
                ("a.txt", tar::EntryType::Regular, b"one".to_vec()),
                ("A.txt", tar::EntryType::Regular, b"two".to_vec()),
            ],
            &[
                ("bundled/a", tar::EntryType::Regular, b"one".to_vec()),
                ("Bundled/b", tar::EntryType::Regular, b"two".to_vec()),
            ],
            &[
                ("\u{3c3}.txt", tar::EntryType::Regular, b"one".to_vec()),
                ("\u{3c2}.txt", tar::EntryType::Regular, b"two".to_vec()),
            ],
        ];
        for entries in twins {
            let dir = temp("case");
            fs::create_dir_all(&dir).unwrap();
            let r = unpack(&gz_tar(entries)[..], &dir, MAX_UNPACKED);
            if cfg!(windows) {
                let e = r.unwrap_err();
                assert!(e.contains("differs only in case"), "{e}");
            } else if cfg!(target_os = "linux") {
                assert_eq!(r.unwrap().len(), 2);
            } else if let Err(e) = r {
                assert!(!e.contains("differs only in case"), "{e}");
            }
            remove_tree(&dir);
        }
        let dir = temp("case");
        fs::create_dir_all(&dir).unwrap();
        let entries = [
            ("bundled/a", tar::EntryType::Regular, b"one".to_vec()),
            ("bundled/b", tar::EntryType::Regular, b"two".to_vec()),
        ];
        assert_eq!(
            unpack(&gz_tar(&entries)[..], &dir, MAX_UNPACKED)
                .unwrap()
                .len(),
            2
        );
        remove_tree(&dir);
    }

    #[test]
    fn a_file_with_a_setuid_setgid_or_sticky_bit_is_refused() {
        for mode in [0o4755, 0o2755, 0o1755] {
            let mut b = tar::Builder::new(Vec::new());
            let mut h = tar::Header::new_gnu();
            h.set_path(PROGRAM).unwrap();
            h.set_size(1);
            h.set_mode(mode);
            h.set_cksum();
            b.append(&h, &b"x"[..]).unwrap();
            let mut gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
            io::Write::write_all(&mut gz, &b.into_inner().unwrap()).unwrap();
            let dir = temp("special-bits");
            fs::create_dir_all(&dir).unwrap();
            let e = unpack(&gz.finish().unwrap()[..], &dir, MAX_UNPACKED).unwrap_err();
            assert!(e.contains("setuid, setgid or sticky"), "{mode:o}: {e}");
            remove_tree(&dir);
        }
    }

    #[cfg(windows)]
    #[test]
    fn a_store_off_a_fixed_local_drive_is_refused() {
        let e = Store::open(Path::new(r"\\pluxy-test-host\share\cores")).unwrap_err();
        assert!(e.contains("not on a local drive"), "{e}");
        let dir = temp("fixed");
        Store::open(&dir).unwrap();
        let text = dir.to_string_lossy().into_owned();
        let (drive, rest) = text.split_once(":\\").expect("a drive path");
        let share = PathBuf::from(format!(r"\\localhost\{drive}$\{rest}"));
        assert!(
            fs::metadata(&share).is_ok(),
            "{} is not reachable",
            share.display()
        );
        let link = temp("fixed-link");
        std::os::windows::fs::symlink_dir(&share, &link).unwrap();
        let e = Store::open(&link.join("cores")).unwrap_err();
        assert!(e.contains("not on a local drive"), "{e}");
        fs::remove_dir(&link).unwrap();
        remove_tree(&dir);
    }
}
