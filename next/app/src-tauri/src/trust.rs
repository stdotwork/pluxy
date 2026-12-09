use crate::artifact::decode_hex;
#[cfg(feature = "artifact-test-trust")]
use crate::artifact::valid_publisher;
use ed25519_dalek::VerifyingKey;
use serde::Deserialize;
use std::{fs, path::Path};

pub const MARKER_FILE: &str = ".pluxy-test-trust-profile.json";
pub const PROFILE_FILE: &str = ".pluxy-test-trust-roots.json";
pub const COMPILED_TEST_TRUST: bool = cfg!(feature = "artifact-test-trust");
pub const PROFILE_TRUST: bool = cfg!(all(
    feature = "artifact-test-trust",
    feature = "native-test"
));
pub const NO_PROFILE: &str =
    "this build loads no test trust profile: only a native-test build does";
pub const INVALID_PRODUCTION_TRUST: &str =
    "invalid production trust: publisher roots must stay empty, and any updater key must be a production minisign public key";
pub const PRODUCTION_TRUST: &str = include_str!("../trust/production.json");

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct TrustConfig {
    pub roots: Vec<Root>,
    pub updater: Option<UpdaterRoot>,
}
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct Root {
    pub kind: String,
    pub publisher: String,
    pub source: String,
    pub key_id: String,
    pub public_key: String,
}
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct UpdaterRoot {
    pub kind: String,
    pub public_key: String,
}

pub(crate) fn parse_production_trust(bytes: &[u8]) -> Result<TrustConfig, String> {
    let _: serde_json::Value = serde_json::from_slice(bytes).map_err(|_| "invalid trust JSON")?;
    let config: TrustConfig = serde_json::from_slice(bytes)
        .map_err(|_| "invalid trust schema or private/unknown fields")?;
    if config.roots.iter().any(|r| r.kind != "production")
        || config
            .updater
            .as_ref()
            .is_some_and(|r| r.kind != "production")
    {
        return Err("test root in release trust".into());
    }
    if !config.roots.is_empty() {
        return Err(INVALID_PRODUCTION_TRUST.into());
    }
    if let Some(updater) = &config.updater {
        check_minisign_public_key(&updater.public_key)?;
    }
    Ok(config)
}

fn check_minisign_public_key(encoded: &str) -> Result<(), String> {
    use base64::Engine;
    let decoded = base64::engine::general_purpose::STANDARD
        .decode(encoded)
        .map_err(|_| INVALID_PRODUCTION_TRUST.to_string())?;
    let text = std::str::from_utf8(&decoded).map_err(|_| INVALID_PRODUCTION_TRUST.to_string())?;
    if !text.starts_with("untrusted comment:") {
        return Err(INVALID_PRODUCTION_TRUST.into());
    }
    let mut lines = text.trim_end_matches(['\r', '\n']).lines();
    let _comment = lines
        .next()
        .ok_or_else(|| INVALID_PRODUCTION_TRUST.to_string())?;
    let key_b64 = lines
        .next()
        .ok_or_else(|| INVALID_PRODUCTION_TRUST.to_string())?;
    if lines.next().is_some() {
        return Err(INVALID_PRODUCTION_TRUST.into());
    }
    minisign_verify::PublicKey::decode(text).map_err(|_| INVALID_PRODUCTION_TRUST.to_string())?;
    let raw = base64::engine::general_purpose::STANDARD
        .decode(key_b64)
        .map_err(|_| INVALID_PRODUCTION_TRUST.to_string())?;
    let key_bytes: [u8; 32] = raw
        .get(10..42)
        .and_then(|s| s.try_into().ok())
        .ok_or_else(|| INVALID_PRODUCTION_TRUST.to_string())?;
    let key =
        VerifyingKey::from_bytes(&key_bytes).map_err(|_| INVALID_PRODUCTION_TRUST.to_string())?;
    if key.is_weak() {
        return Err(INVALID_PRODUCTION_TRUST.into());
    }
    Ok(())
}

pub struct TrustStore {
    config: TrustConfig,
}
impl TrustStore {
    pub fn load(home: &Path) -> Result<Self, String> {
        Self::load_from(PRODUCTION_TRUST, home)
    }
    pub fn load_from(production_trust: &str, home: &Path) -> Result<Self, String> {
        #[allow(unused_mut)]
        let mut config = parse_production_trust(production_trust.as_bytes())?;
        #[cfg(feature = "artifact-test-trust")]
        if home.join(MARKER_FILE).exists() {
            if !PROFILE_TRUST {
                return Err(NO_PROFILE.into());
            }
            check_profile(home)?;
            let bytes = read_bounded(&home.join(PROFILE_FILE))?;
            config = serde_json::from_slice(&bytes).map_err(|e| e.to_string())?;
            for root in &config.roots {
                if root.kind != "test"
                    || !valid_publisher(&root.publisher)
                    || root.source.is_empty()
                    || root.key_id.is_empty()
                {
                    return Err("invalid test publisher root".into());
                }
                let key = VerifyingKey::from_bytes(&decode_hex::<32>(&root.public_key)?)
                    .map_err(|_| "invalid publisher public key")?;
                if key.is_weak() {
                    return Err("weak publisher public key".into());
                }
            }
            if let Some(updater) = &config.updater {
                if updater.kind != "test" || updater.public_key.is_empty() {
                    return Err("invalid test updater root".into());
                }
            }
        }
        #[cfg(not(feature = "artifact-test-trust"))]
        let _ = home;
        Ok(Self { config })
    }
    pub fn current() -> Self {
        let home = std::env::var_os("HOME")
            .map(std::path::PathBuf::from)
            .unwrap_or_default();
        Self::load(&home).unwrap_or_else(|e| {
            eprintln!("pluxy-app: native-tier trust is not configured: {e}");
            Self {
                config: TrustConfig {
                    roots: vec![],
                    updater: None,
                },
            }
        })
    }
    pub fn curated_source(&self, source: &str) -> bool {
        self.config.roots.iter().any(|r| r.source == source)
    }
    pub fn root_publisher(&self, publisher: &str) -> bool {
        self.config.roots.iter().any(|r| r.publisher == publisher)
    }
    pub fn require_native(&self) -> Result<(), String> {
        if self.config.roots.is_empty() {
            Err("native-tier trust not configured".into())
        } else {
            Ok(())
        }
    }
    pub fn updater_key(&self) -> Result<&str, String> {
        self.config
            .updater
            .as_ref()
            .map(|u| u.public_key.as_str())
            .ok_or_else(|| "updater trust not configured".into())
    }
}

#[cfg(feature = "artifact-test-trust")]
const TEST_IDENTIFIER: &str = "dev.pluxy.desktop.test";
#[cfg(feature = "artifact-test-trust")]
const TEST_PRODUCT: &str = "pluxy Test";

pub fn updater_gate(config: &tauri::Config, home: &Path) -> Result<String, String> {
    updater_gate_with(config, home, PRODUCTION_TRUST)
}

pub fn updater_gate_with(
    config: &tauri::Config,
    home: &Path,
    production_trust: &str,
) -> Result<String, String> {
    #[cfg(feature = "artifact-test-trust")]
    {
        if config.identifier != TEST_IDENTIFIER {
            return Err(format!(
                "test updater trust needs the test identifier {TEST_IDENTIFIER}, not {}",
                config.identifier
            ));
        }
        if config.product_name.as_deref() != Some(TEST_PRODUCT) {
            return Err(format!(
                "test updater trust needs the test product name {TEST_PRODUCT}, not {:?}",
                config.product_name
            ));
        }
    }
    let store = TrustStore::load_from(production_trust, home)?;
    let updater = store
        .config
        .updater
        .as_ref()
        .ok_or_else(|| "updater trust not configured".to_string())?;
    if updater.kind == "production"
        && cfg!(any(
            debug_assertions,
            feature = "local-build",
            feature = "native-test",
            feature = "artifact-test-trust"
        ))
    {
        return Err("updater trust not configured".into());
    }
    let key = updater.public_key.as_str();
    #[cfg(feature = "artifact-test-trust")]
    {
        let compiled = config
            .plugins
            .0
            .get("updater")
            .and_then(|u| u.get("pubkey"))
            .and_then(serde_json::Value::as_str);
        if compiled != Some(key) {
            return Err(
                "the test profile's updater key is not the one compiled into this app".into(),
            );
        }
    }
    #[cfg(not(feature = "artifact-test-trust"))]
    let _ = config;
    Ok(key.to_string())
}

impl crate::artifact::PublisherKeys for TrustStore {
    fn publisher_key(
        &self,
        source: &str,
        key_id: &str,
        publisher: &str,
    ) -> Result<VerifyingKey, String> {
        self.require_native()?;
        let mut matches = self
            .config
            .roots
            .iter()
            .filter(|r| r.source == source && r.key_id == key_id && r.publisher == publisher);
        let root = matches
            .next()
            .ok_or("unknown publisher key or changed source")?;
        if matches.next().is_some() {
            return Err("ambiguous publisher key".into());
        }
        VerifyingKey::from_bytes(&decode_hex::<32>(&root.public_key)?)
            .map_err(|_| "invalid publisher public key".into())
    }
}

#[cfg(any(debug_assertions, feature = "artifact-test-trust"))]
#[derive(Deserialize, serde::Serialize)]
#[serde(deny_unknown_fields)]
struct Marker {
    format: u32,
    home: String,
    purpose: String,
    nonce: String,
}

#[cfg(debug_assertions)]
pub fn write_test_marker(home: &Path) -> Result<String, String> {
    use std::io::Write;
    #[cfg(unix)]
    use std::os::unix::fs::OpenOptionsExt;
    let home = home.canonicalize().map_err(|e| e.to_string())?;
    let mut random = [0; 32];
    getrandom::fill(&mut random).map_err(|e| e.to_string())?;
    let nonce = crate::artifact::hex(&random);
    let marker = Marker {
        nonce: nonce.clone(),
        format: 1,
        home: shown(&home),
        purpose: "pluxy-artifact-test-trust".into(),
    };
    let mut options = fs::OpenOptions::new();
    options.write(true).create_new(true);
    #[cfg(unix)]
    options.mode(0o600);
    let mut file = options
        .open(home.join(MARKER_FILE))
        .map_err(|e| e.to_string())?;
    file.write_all(&serde_json::to_vec(&marker).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())?;
    Ok(nonce)
}
#[cfg(feature = "artifact-test-trust")]
fn check_profile(home: &Path) -> Result<(), String> {
    let real = home.canonicalize().map_err(|e| e.to_string())?;
    let process_home = std::env::var_os("HOME").ok_or("test trust requires HOME")?;
    if std::path::PathBuf::from(process_home)
        .canonicalize()
        .map_err(|e| e.to_string())?
        != real
    {
        return Err("test trust profile must be the process HOME".into());
    }
    private_profile(home)?;
    let marker: Marker = serde_json::from_slice(&read_bounded(&home.join(MARKER_FILE))?)
        .map_err(|e| e.to_string())?;
    if marker.format != 1
        || marker.home != shown(&real)
        || marker.purpose != "pluxy-artifact-test-trust"
        || crate::artifact::decode_hex::<32>(&marker.nonce).is_err()
        || std::env::var("PLUXY_TEST_TRUST_NONCE").as_deref() != Ok(marker.nonce.as_str())
    {
        return Err("test trust profile marker mismatch".into());
    }
    Ok(())
}
#[cfg(all(feature = "artifact-test-trust", unix))]
fn private_profile(home: &Path) -> Result<(), String> {
    use std::os::unix::fs::MetadataExt;
    let meta = fs::symlink_metadata(home).map_err(|e| e.to_string())?;
    if !meta.is_dir() || meta.uid() != unsafe { libc::geteuid() } || meta.mode() & 0o077 != 0 {
        return Err("test HOME must be a private owned directory".into());
    }
    for name in [MARKER_FILE, PROFILE_FILE] {
        let m = fs::symlink_metadata(home.join(name)).map_err(|e| e.to_string())?;
        if !m.is_file() || m.uid() != meta.uid() || m.mode() & 0o022 != 0 {
            return Err(
                "test trust files must be owned regular files, not writable by others".into(),
            );
        }
    }
    Ok(())
}
#[cfg(all(feature = "artifact-test-trust", windows))]
fn private_profile(home: &Path) -> Result<(), String> {
    use crate::win_acl::{check, Others};
    check(home, true, Others::None)
        .map_err(|e| format!("test HOME must be a private owned directory ({e})"))?;
    for name in [MARKER_FILE, PROFILE_FILE] {
        check(&home.join(name), false, Others::Read).map_err(|e| {
            format!("test trust files must be owned regular files, not writable by others ({e})")
        })?;
    }
    Ok(())
}
#[cfg(any(debug_assertions, feature = "artifact-test-trust"))]
fn shown(real: &Path) -> String {
    let text = real.to_string_lossy();
    match text.strip_prefix(r"\\?\") {
        Some(rest) if rest.as_bytes().get(1) == Some(&b':') => rest.to_string(),
        _ => text.into_owned(),
    }
}
pub(crate) fn read_bounded(path: &Path) -> Result<Vec<u8>, String> {
    use std::io::Read;
    let mut file = fs::File::open(path).map_err(|e| format!("{}: {e}", path.display()))?;
    let mut bytes = Vec::new();
    file.by_ref()
        .take(64 * 1024 + 1)
        .read_to_end(&mut bytes)
        .map_err(|e| e.to_string())?;
    if bytes.len() > 64 * 1024 {
        return Err("trust input exceeds 64 KiB".into());
    }
    Ok(bytes)
}

#[cfg(test)]
mod tests {
    use super::*;
    use base64::Engine;
    use ed25519_dalek::SigningKey;
    use serde_json::json;

    fn throwaway_minisign_key() -> String {
        let mut seed = [0u8; 32];
        getrandom::fill(&mut seed).unwrap();
        let public = SigningKey::from_bytes(&seed).verifying_key();
        let mut key_id = [0u8; 8];
        getrandom::fill(&mut key_id).unwrap();
        let mut id_rev = key_id;
        id_rev.reverse();
        let id = crate::artifact::hex(&id_rev).to_ascii_uppercase();
        let mut raw = Vec::with_capacity(42);
        raw.extend_from_slice(b"Ed");
        raw.extend_from_slice(&key_id);
        raw.extend_from_slice(public.as_bytes());
        let blob = base64::engine::general_purpose::STANDARD.encode(raw);
        let text = format!("untrusted comment: minisign public key: {id}\n{blob}\n");
        base64::engine::general_purpose::STANDARD.encode(text)
    }

    #[test]
    fn updater_gate_refuses_production_key_in_non_release_build() {
        let mut random = [0u8; 12];
        getrandom::fill(&mut random).unwrap();
        let home = std::env::temp_dir().join(format!(
            "pluxy-trust-unit-{}",
            crate::artifact::hex(&random)
        ));
        fs::create_dir(&home).unwrap();
        let key = throwaway_minisign_key();
        let trust_json = serde_json::to_string(
            &json!({"roots": [], "updater": {"kind": "production", "public_key": key}}),
        )
        .unwrap();
        let store = TrustStore::load_from(&trust_json, &home).unwrap();
        assert_eq!(store.updater_key().unwrap(), key);
        let (identifier, product) = if cfg!(feature = "artifact-test-trust") {
            ("dev.pluxy.desktop.test", "pluxy Test")
        } else {
            ("dev.pluxy.desktop", "pluxy")
        };
        let config: tauri::Config = serde_json::from_value(json!({
            "identifier": identifier,
            "productName": product,
        }))
        .unwrap();
        let error = updater_gate_with(&config, &home, &trust_json).unwrap_err();
        assert_eq!(error, "updater trust not configured");
        fs::remove_dir_all(&home).unwrap();
    }
}
