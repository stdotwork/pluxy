#![allow(dead_code)]

use ed25519_dalek::{Signer, SigningKey, VerifyingKey};
use pluxy_app::artifact::{hex, PublisherKeys};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};

const NOT_INSTALLED: &[u8] = br#"{"installed":false,"unit":"","state":"not-installed","restarts":0,"enabled":false,"starts_at_boot":false,"answering":false}"#;

pub fn no_service() -> pluxy_app::background::Runner {
    std::sync::Arc::new(
        |_: &std::fs::File, _: &Path, _: &[&std::ffi::OsStr], _: std::time::Duration| {
            Ok(pluxy_app::background::Ran {
                code: Some(5),
                stdout: NOT_INSTALLED.to_vec(),
                stderr: Vec::new(),
            })
        },
    )
}

pub fn open_conn(
    dirs: pluxy_app::conn::Dirs,
    on_exit: Option<pluxy_app::managed::OnExit>,
) -> pluxy_app::conn::Connection {
    pluxy_app::conn::Connection::open_with_service(dirs, on_exit, true, None, no_service())
}

pub fn open_conn_bundled(
    dirs: pluxy_app::conn::Dirs,
    bundled: pluxy_app::bundled_core::Bundled,
) -> pluxy_app::conn::Connection {
    pluxy_app::conn::Connection::open_with_service(dirs, None, true, Some(bundled), no_service())
}

#[cfg(unix)]
fn make_writable(p: &Path) {
    use std::os::unix::fs::PermissionsExt;
    if let Ok(m) = std::fs::symlink_metadata(p) {
        if m.is_dir() {
            let _ = std::fs::set_permissions(p, std::fs::Permissions::from_mode(0o700));
            for e in std::fs::read_dir(p).into_iter().flatten().flatten() {
                make_writable(&e.path());
            }
        }
    }
}

pub fn remove_all(dir: &Path) {
    for _ in 0..50 {
        #[cfg(unix)]
        make_writable(dir);
        match std::fs::remove_dir_all(dir) {
            Ok(()) => return,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => return,
            Err(_) => std::thread::sleep(std::time::Duration::from_millis(100)),
        }
    }
}

pub fn next_dir() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("../..")
}

pub struct Keys {
    pub key: SigningKey,
    pub key_id: String,
    pub source: String,
}

impl Keys {
    pub fn new(source: &Path) -> Keys {
        let mut seed = [0u8; 32];
        getrandom::fill(&mut seed).unwrap();
        Keys {
            key: SigningKey::from_bytes(&seed),
            key_id: format!("test-{}", hex(&seed[..4])),
            source: source.display().to_string(),
        }
    }
}

impl PublisherKeys for Keys {
    fn publisher_key(
        &self,
        source: &str,
        key_id: &str,
        publisher: &str,
    ) -> Result<VerifyingKey, String> {
        if source == self.source && key_id == self.key_id && publisher == "pluxy" {
            Ok(self.key.verifying_key())
        } else {
            Err("unknown publisher key or changed source".into())
        }
    }
}

#[cfg(unix)]
pub fn first_config_on_a_free_port(core: &Path) {
    use std::os::unix::fs::DirBuilderExt;
    static PROGRAM: std::sync::OnceLock<PathBuf> = std::sync::OnceLock::new();
    let program = PROGRAM.get_or_init(|| {
        let dir = Path::new(env!("CARGO_TARGET_TMPDIR"))
            .join(format!("init-core-{}", pluxy_app::managed::random_key()));
        build_core(&dir, "1.0.0");
        dir.join("pluxy")
    });
    let config = core.join("config.json");
    if config.exists() {
        return;
    }
    std::fs::DirBuilder::new()
        .recursive(true)
        .mode(0o700)
        .create(core)
        .unwrap();
    let ok = Command::new(program)
        .args(["init", "-config"])
        .arg(&config)
        .args(["-port", "0"])
        .stdout(Stdio::null())
        .status()
        .unwrap()
        .success();
    assert!(ok, "pluxy init -config {} -port 0", config.display());
}

pub fn build_core(dir: &Path, version: &str) {
    std::fs::create_dir_all(dir).unwrap();
    let ok = Command::new("go")
        .args(["build", "-buildvcs=false", "-ldflags"])
        .arg(format!(
            "-X github.com/stdotwork/pluxy/next/internal/buildinfo.Version={version}"
        ))
        .arg("-o")
        .arg(dir.join("pluxy"))
        .arg("./cmd/pluxy")
        .current_dir(next_dir())
        .stderr(Stdio::inherit())
        .status()
        .unwrap()
        .success();
    assert!(ok, "building core {version}");
}

#[cfg(unix)]
pub fn bad_core(dir: &Path) {
    use std::os::unix::fs::PermissionsExt;
    std::fs::create_dir_all(dir).unwrap();
    let p = dir.join("pluxy");
    std::fs::write(
        &p,
        "#!/bin/sh\nset -e\nprintf 'not json' > \"$2\"\necho 'pluxy: bad candidate broke its config' >&2\nexit 3\n",
    )
    .unwrap();
    std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o755)).unwrap();
}

#[cfg(unix)]
pub fn script_core(dir: &Path, body: &str) -> PathBuf {
    use std::os::unix::fs::PermissionsExt;
    std::fs::create_dir_all(dir).unwrap();
    let p = dir.join("pluxy");
    std::fs::write(&p, format!("#!/bin/sh\n{body}\n")).unwrap();
    std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o755)).unwrap();
    p
}

pub fn pack(folder: &Path) -> Vec<u8> {
    let gz = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::fast());
    let mut b = tar::Builder::new(gz);
    b.append_dir_all(".", folder).unwrap();
    b.into_inner().unwrap().finish().unwrap()
}

pub fn platform() -> String {
    pluxy_app::cores::platform()
}

pub fn release(dir: &Path, keys: &Keys, version: &str, archive: &[u8], good: bool) -> Value {
    let name = format!("pluxy-core-{version}.tar.gz");
    std::fs::write(dir.join(&name), archive).unwrap();
    let descriptor = json!({
        "id": "pluxy/core",
        "version": version,
        "tier": "native",
        "platform": platform(),
        "size": archive.len(),
        "sha256": hex(&Sha256::digest(archive)),
    })
    .to_string();
    let mut sig = keys.key.sign(descriptor.as_bytes()).to_bytes();
    if !good {
        sig[0] ^= 0xff;
    }
    json!({
        "product": "core",
        "version": version,
        "channel": "stable",
        "published": "2026-11-01T00:00:00Z",
        "artifacts": [{
            "platform": platform(),
            "url": name,
            "descriptor": descriptor,
            "signature": hex(&sig),
            "key_id": keys.key_id,
        }],
    })
}

pub fn write_index(path: &Path, releases: &[Value]) {
    std::fs::write(
        path,
        serde_json::to_vec_pretty(&json!({"format": 1, "releases": releases})).unwrap(),
    )
    .unwrap();
}
