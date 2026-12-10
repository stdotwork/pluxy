#![cfg(debug_assertions)]
use ed25519_dalek::{Signer, SigningKey};
use pluxy_app::{
    artifact,
    trust::{self, TrustStore},
};
use serde_json::json;

use std::{fs, io::Cursor, path::PathBuf};

const PROFILE: bool = cfg!(all(
    feature = "artifact-test-trust",
    feature = "native-test"
));

fn isolated(test: &str) -> bool {
    if std::env::var("PLUXY_TRUST_TEST_CHILD").as_deref() == Ok(test) {
        return false;
    }
    let mut random = [0; 12];
    getrandom::fill(&mut random).unwrap();
    let home = std::env::temp_dir().join(format!("pluxy-signature-{}", artifact::hex(&random)));
    let status = std::process::Command::new(std::env::current_exe().unwrap())
        .args(["--exact", test, "--nocapture"])
        .env("HOME", &home)
        .env("PLUXY_TRUST_TEST_CHILD", test)
        .status()
        .unwrap();
    let _ = fs::remove_dir_all(home);
    assert!(status.success(), "isolated trust test failed");
    true
}

struct Fixture {
    dir: PathBuf,
    key: SigningKey,
    descriptor: Vec<u8>,
    archive: Vec<u8>,
}
impl Fixture {
    fn new() -> Self {
        let mut seed = [0; 32];
        getrandom::fill(&mut seed).unwrap();
        let dir = PathBuf::from(std::env::var_os("HOME").unwrap());
        fs::create_dir(&dir).unwrap();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(&dir, fs::Permissions::from_mode(0o700)).unwrap();
        }
        #[cfg(windows)]
        {
            let user = std::process::Command::new("whoami").output().unwrap();
            let user = String::from_utf8_lossy(&user.stdout).trim().to_string();
            assert!(std::process::Command::new("icacls")
                .arg(&dir)
                .args(["/inheritance:r", "/grant:r"])
                .arg(format!("{user}:(OI)(CI)F"))
                .args(["*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F"])
                .status()
                .unwrap()
                .success());
        }
        fs::write(dir.join("signing-key"), seed).unwrap();
        let key = SigningKey::from_bytes(&seed);
        let package = dir.join("package");
        fs::create_dir(&package).unwrap();
        fs::write(package.join("pluxy-extension.json"), br#"{"manifest_version":1,"id":"example/notes","version":"0.1.0","app":{"version":0,"tier":"native","host_versions":[0],"programs":{"linux/amd64":"tool"},"operations":[{"id":"inspect","description":"Inspect fixture","input_schema":{},"output_schema":{}}],"state":{"version":0,"readable_versions":[0]}}}"#).unwrap();
        fs::write(package.join("tool"), b"#!/bin/sh\nexit 0\n").unwrap();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(package.join("tool"), fs::Permissions::from_mode(0o755)).unwrap();
        }
        assert!(std::process::Command::new("tar")
            .arg("-czf")
            .arg(dir.join("package.tar.gz"))
            .arg("-C")
            .arg(&package)
            .args(["pluxy-extension.json", "tool"])
            .status()
            .unwrap()
            .success());
        let archive = fs::read(dir.join("package.tar.gz")).unwrap();
        let descriptor = serde_json::to_vec(&json!({"id":"example/notes", "version":"0.1.0", "tier":"native", "platform":"linux/amd64", "size":archive.len(), "sha256":String::from_utf8(std::process::Command::new("sha256sum").current_dir(&dir).arg("package.tar.gz").output().unwrap().stdout).unwrap().split_whitespace().next().unwrap()})).unwrap();
        Self {
            dir,
            key,
            descriptor,
            archive,
        }
    }
    fn profile(&self) {
        let mut updater_seed = [0; 32];
        getrandom::fill(&mut updater_seed).unwrap();
        fs::write(self.dir.join("updater-signing-key"), updater_seed).unwrap();
        let updater_key = SigningKey::from_bytes(&updater_seed).verifying_key();
        let roots = json!({"roots":[{"kind":"test", "publisher":"example", "source":"https://example.invalid/index.json", "key_id":"fixture", "public_key":artifact::hex(self.key.verifying_key().as_bytes())}],"updater":{"kind":"test","public_key":artifact::hex(updater_key.as_bytes())}});
        fs::write(
            self.dir.join(trust::PROFILE_FILE),
            serde_json::to_vec(&roots).unwrap(),
        )
        .unwrap();
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(
                self.dir.join(trust::PROFILE_FILE),
                fs::Permissions::from_mode(0o600),
            )
            .unwrap();
        }
        let _ = fs::remove_file(self.dir.join(trust::MARKER_FILE));
        let nonce = trust::write_test_marker(&self.dir).unwrap();
        std::env::set_var("PLUXY_TEST_TRUST_NONCE", nonce);
    }
    fn signature(&self, descriptor: &[u8]) -> Vec<u8> {
        self.key.sign(descriptor).to_bytes().to_vec()
    }
    fn verify(
        &self,
        store: &impl artifact::PublisherKeys,
        descriptor: &[u8],
        signature: &[u8],
        archive: &[u8],
        source: &str,
        platform: &str,
    ) -> Result<artifact::VerifiedArchive<Cursor<Vec<u8>>>, String> {
        artifact::verify_trusted_archive(
            store,
            source,
            "fixture",
            descriptor,
            signature,
            platform,
            Cursor::new(archive.to_vec()),
        )
    }
}
impl Drop for Fixture {
    fn drop(&mut self) {
        fs::remove_dir_all(&self.dir).unwrap();
    }
}

#[cfg(all(feature = "artifact-test-trust", not(feature = "native-test")))]
#[test]
fn a_test_trust_build_other_than_native_test_refuses_the_profile() {
    if isolated("a_test_trust_build_other_than_native_test_refuses_the_profile") {
        return;
    }
    let f = Fixture::new();
    f.profile();
    let error = TrustStore::load(&f.dir).err().expect("the profile loaded");
    assert!(error.contains("loads no test trust profile"), "{error}");
    let store = TrustStore::current();
    assert!(store
        .require_native()
        .unwrap_err()
        .contains("not configured"));
    assert!(store.updater_key().is_err());
    let refused = f
        .verify(
            &store,
            &f.descriptor,
            &f.signature(&f.descriptor),
            &f.archive,
            "https://example.invalid/index.json",
            "linux/amd64",
        )
        .err()
        .expect("an archive signed with the profile's key was accepted");
    assert!(
        refused.contains("native-tier trust not configured"),
        "{refused}"
    );
}

#[test]
fn artifact_trust_feature_and_marker_are_both_required() {
    if isolated("artifact_trust_feature_and_marker_are_both_required") {
        return;
    }
    let f = Fixture::new();
    let empty = TrustStore::load(&f.dir).unwrap();
    assert!(empty
        .require_native()
        .unwrap_err()
        .contains("not configured"));
    assert!(empty.updater_key().unwrap_err().contains("not configured"));
    assert!(f
        .verify(
            &empty,
            &f.descriptor,
            &f.signature(&f.descriptor),
            &f.archive,
            "https://example.invalid/index.json",
            "linux/amd64"
        )
        .err()
        .unwrap()
        .contains("native-tier trust not configured"));
    f.profile();
    if !PROFILE && cfg!(feature = "artifact-test-trust") {
        let error = TrustStore::load(&f.dir).err().unwrap();
        assert!(error.contains("loads no test trust profile"), "{error}");
    }
    let store = TrustStore::current();
    if PROFILE {
        store.require_native().unwrap();
        assert!(!store.updater_key().unwrap().is_empty());
        f.verify(
            &store,
            &f.descriptor,
            &f.signature(&f.descriptor),
            &f.archive,
            "https://example.invalid/index.json",
            "linux/amd64",
        )
        .unwrap();
    } else {
        assert!(store
            .require_native()
            .unwrap_err()
            .contains("not configured"));
        assert!(store.updater_key().unwrap_err().contains("not configured"));
        assert!(f
            .verify(
                &store,
                &f.descriptor,
                &f.signature(&f.descriptor),
                &f.archive,
                "https://example.invalid/index.json",
                "linux/amd64"
            )
            .err()
            .unwrap()
            .contains("native-tier trust not configured"));
    }
    fs::remove_file(f.dir.join(trust::MARKER_FILE)).unwrap();
    let without_marker = TrustStore::load(&f.dir).unwrap();
    assert!(without_marker
        .require_native()
        .err()
        .unwrap()
        .contains("native-tier trust not configured"));
    assert!(without_marker
        .updater_key()
        .err()
        .unwrap()
        .contains("updater trust not configured"));
}

#[test]
fn artifact_trust_signed_package_and_denial_controls() {
    if isolated("artifact_trust_signed_package_and_denial_controls") {
        return;
    }
    let f = Fixture::new();
    let store = Approved(f.key.verifying_key());
    let source = "https://example.invalid/index.json";
    let verify = |d: &[u8], s: &[u8], a: &[u8], src: &str, platform: &str| {
        f.verify(&store, d, s, a, src, platform)
    };
    let signature = f.signature(&f.descriptor);
    let positive = || verify(&f.descriptor, &signature, &f.archive, source, "linux/amd64").unwrap();
    let valid = positive();
    assert_eq!(valid.descriptor_bytes(), f.descriptor);
    assert_eq!(valid.signature_bytes(), signature);
    let extracted = std::process::Command::new("tar")
        .arg("-xOf")
        .arg(f.dir.join("package.tar.gz"))
        .arg("pluxy-extension.json")
        .output()
        .unwrap();
    assert!(extracted.status.success());
    let manifest = extracted.stdout;
    let retained = positive().into_archive();
    assert_eq!(retained.position(), 0);
    assert_eq!(retained.into_inner(), f.archive.as_slice());
    valid.check_manifest(&manifest).unwrap();
    let mut changed = f.descriptor.clone();
    changed.push(b' ');
    assert!(
        verify(&changed, &signature, &f.archive, source, "linux/amd64")
            .err()
            .unwrap()
            .contains("invalid descriptor signature")
    );
    positive();
    let mut changed = f.archive.clone();
    changed[0] ^= 1;
    assert!(
        verify(&f.descriptor, &signature, &changed, source, "linux/amd64")
            .err()
            .unwrap()
            .contains("archive SHA-256 differs from signed descriptor")
    );
    positive();
    let mut value: serde_json::Value = serde_json::from_slice(&f.descriptor).unwrap();
    value["size"] = json!(f.archive.len() + 1);
    let wrong_size = serde_json::to_vec(&value).unwrap();
    assert!(verify(
        &wrong_size,
        &f.signature(&wrong_size),
        &f.archive,
        source,
        "linux/amd64"
    )
    .err()
    .unwrap()
    .contains("archive size differs from signed descriptor"));
    positive();
    assert!(
        verify(&f.descriptor, &signature, &f.archive, source, "linux/arm64")
            .err()
            .unwrap()
            .contains("descriptor platform does not match selected artifact")
    );
    positive();
    assert!(verify(
        &f.descriptor,
        &signature,
        &f.archive,
        "https://other.invalid/index.json",
        "linux/amd64"
    )
    .err()
    .unwrap()
    .contains("unknown publisher key or changed source"));
    positive();
    for (field, value) in [
        ("id", json!("example/other")),
        ("version", json!("0.2.0")),
        ("tier", json!("web")),
    ] {
        let mut wrong: serde_json::Value = serde_json::from_slice(&manifest).unwrap();
        if field == "tier" {
            wrong["app"][field] = value;
        } else {
            wrong[field] = value;
        }
        assert!(valid
            .check_manifest(&serde_json::to_vec(&wrong).unwrap())
            .err()
            .unwrap()
            .contains("manifest identity differs from signed descriptor"));
        valid.check_manifest(&manifest).unwrap();
    }
    let mut seed = [0; 32];
    getrandom::fill(&mut seed).unwrap();
    let unknown = SigningKey::from_bytes(&seed).sign(&f.descriptor).to_bytes();
    assert!(
        verify(&f.descriptor, &unknown, &f.archive, source, "linux/amd64")
            .err()
            .unwrap()
            .contains("invalid descriptor signature")
    );
    positive();
    assert!(artifact::verify_trusted_archive(
        &store,
        source,
        "unknown",
        &f.descriptor,
        &signature,
        "linux/amd64",
        Cursor::new(&f.archive)
    )
    .err()
    .unwrap()
    .contains("unknown publisher key or changed source"));
    positive();
    let mut noncanonical = signature.clone();
    noncanonical[63] |= 0x80;
    assert!(verify(
        &f.descriptor,
        &noncanonical,
        &f.archive,
        source,
        "linux/amd64"
    )
    .err()
    .unwrap()
    .contains("invalid descriptor signature"));
    positive();
    // Add the group order L to a valid S. Its top bits remain clear; bit masking alone fails.
    let mut plus_l = signature.clone();
    let order = artifact::decode_hex::<32>(
        "edd3f55c1a631258d69cf7a2def9de1400000000000000000000000000000010",
    )
    .unwrap();
    let mut carry = 0u16;
    for i in 0..32 {
        let sum = plus_l[32 + i] as u16 + order[i] as u16 + carry;
        plus_l[32 + i] = sum as u8;
        carry = sum >> 8;
    }
    assert_eq!(plus_l[63] & 0xe0, 0);
    assert!(
        verify(&f.descriptor, &plus_l, &f.archive, source, "linux/amd64")
            .unwrap_err()
            .contains("signature")
    );
    positive();
    let mut spaced = f.descriptor.clone();
    spaced.push(10);
    assert_eq!(
        verify(
            &spaced,
            &f.signature(&spaced),
            &f.archive,
            source,
            "linux/amd64"
        )
        .unwrap()
        .descriptor_bytes(),
        spaced
    );
    for malformed in [
        b"not JSON".to_vec(),
        vec![0xff],
        f.descriptor
            .iter()
            .copied()
            .chain(b" trailing".iter().copied())
            .collect(),
    ] {
        assert!(verify(
            &malformed,
            &f.signature(&malformed),
            &f.archive,
            source,
            "linux/amd64"
        )
        .err()
        .unwrap()
        .contains("invalid UTF-8 descriptor JSON"));
        positive();
    }
    for (field, value) in [
        ("id", json!("../notes")),
        ("version", json!("../0.1")),
        ("tier", json!("unknown")),
        ("sha256", json!("AA".repeat(32))),
    ] {
        let mut malformed: serde_json::Value = serde_json::from_slice(&f.descriptor).unwrap();
        malformed[field] = value;
        let malformed = serde_json::to_vec(&malformed).unwrap();
        assert!(verify(
            &malformed,
            &f.signature(&malformed),
            &f.archive,
            source,
            "linux/amd64"
        )
        .err()
        .unwrap()
        .contains(match field {
            "id" => "unknown publisher key or changed source",
            "tier" => "invalid UTF-8 descriptor JSON",
            _ => "invalid descriptor identity, platform or SHA-256",
        }));
        positive();
    }
}

#[cfg(all(feature = "artifact-test-trust", feature = "native-test"))]
#[test]
fn artifact_trust_marker_mismatch_and_weak_key_refuse() {
    if isolated("artifact_trust_marker_mismatch_and_weak_key_refuse") {
        return;
    }
    let f = Fixture::new();
    f.profile();
    TrustStore::load(&f.dir).unwrap().require_native().unwrap();
    let nonce = std::env::var("PLUXY_TEST_TRUST_NONCE").unwrap();
    std::env::set_var("TMPDIR", f.dir.parent().unwrap());
    std::env::remove_var("PLUXY_TEST_TRUST_NONCE");
    assert!(TrustStore::load(&f.dir)
        .err()
        .unwrap()
        .contains("marker mismatch"));
    std::env::set_var("PLUXY_TEST_TRUST_NONCE", "wrong");
    assert!(TrustStore::load(&f.dir)
        .err()
        .unwrap()
        .contains("marker mismatch"));
    std::env::set_var("PLUXY_TEST_TRUST_NONCE", nonce);
    TrustStore::load(&f.dir).unwrap().require_native().unwrap();
    fs::write(
        f.dir.join(trust::MARKER_FILE),
        br#"{"format":1,"home":"/other","purpose":"pluxy-artifact-test-trust","nonce":"invalid"}"#,
    )
    .unwrap();
    assert!(TrustStore::load(&f.dir)
        .err()
        .unwrap()
        .contains("test trust profile marker mismatch"));
    f.profile();
    TrustStore::load(&f.dir).unwrap().require_native().unwrap();
    let path = f.dir.join(trust::PROFILE_FILE);
    let mut roots: serde_json::Value = serde_json::from_slice(&fs::read(&path).unwrap()).unwrap();
    let mut identity = [0u8; 32];
    identity[0] = 1;
    roots["roots"][0]["public_key"] = json!(artifact::hex(&identity));
    fs::write(path, serde_json::to_vec(&roots).unwrap()).unwrap();
    assert!(TrustStore::load(&f.dir)
        .err()
        .unwrap()
        .contains("weak publisher public key"));
    f.profile();
    TrustStore::load(&f.dir).unwrap().require_native().unwrap();
}

struct Approved(ed25519_dalek::VerifyingKey);
impl artifact::PublisherKeys for Approved {
    fn publisher_key(
        &self,
        source: &str,
        key_id: &str,
        publisher: &str,
    ) -> Result<ed25519_dalek::VerifyingKey, String> {
        if source != "https://example.invalid/index.json"
            || key_id != "fixture"
            || publisher != "example"
        {
            return Err("unknown publisher key or changed source".into());
        }
        Ok(self.0)
    }
}

#[test]
fn independent_archive_digest() {
    let mut seed = [0; 32];
    getrandom::fill(&mut seed).unwrap();
    let key = SigningKey::from_bytes(&seed);
    let bytes = br#"{"id":"example/notes","version":"1","tier":"web","platform":"linux/amd64","size":3,"sha256":"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}"#;
    let signature = key.sign(bytes).to_bytes();
    let valid = artifact::verify_archive(
        &key.verifying_key(),
        bytes,
        &signature,
        "linux/amd64",
        Cursor::new(b"abc"),
    )
    .unwrap();
    assert_eq!(valid.into_archive().into_inner(), b"abc");
    assert!(artifact::verify_archive(
        &key.verifying_key(),
        bytes,
        &signature,
        "linux/amd64",
        Cursor::new(b"abd")
    )
    .unwrap_err()
    .contains("SHA-256"));
}

#[test]
fn rfc8032_public_known_answers() {
    // RFC 8032 section 7.1 tests 1 and 2, public inputs only.
    for (public, message, signature) in [
        ("d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a", "", "e5564300c360ac729086e2cc806e828a84877f1eb8e5d974d873e065224901555fb8821590a33bacc61e39701cf9b46bd25bf5f0595bbe24655141438e7a100b"),
        ("3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c", "72", "92a009a9f0d4cab8720e820b5f642540a2b27b5416503f8fb3762223ebdb69da085ac1e43e15996e458f3613d0f11d8c387b2eaeb4302aeeb00d291612bb0c00")
    ] {
        let key = ed25519_dalek::VerifyingKey::from_bytes(&artifact::decode_hex::<32>(public).unwrap()).unwrap();
        let signature = artifact::decode_hex::<64>(signature).unwrap();
        let message: Vec<u8> = message.as_bytes().chunks(2).map(|c| u8::from_str_radix(std::str::from_utf8(c).unwrap(),16).unwrap()).collect();
        artifact::verify_signature(&key, &message, &signature).unwrap();
        let mut bad = signature; bad[0] ^= 1;
        assert!(artifact::verify_signature(&key, &message, &bad).unwrap_err().contains("signature"));
        artifact::verify_signature(&key, &message, &signature).unwrap();
    }
}

#[test]
fn strict_signature_rejects_small_order_forgery() {
    use ed25519_dalek::{Signature, Verifier, VerifyingKey};
    // A = identity (small order), R = identity, S = 0. Lax verification accepts this
    // forged signature for every message; strict verification must reject it directly.
    let mut identity = [0u8; 32];
    identity[0] = 1;
    let key = VerifyingKey::from_bytes(&identity).unwrap();
    let mut forged = [0u8; 64];
    forged[0] = 1;
    let message = b"small-order forgery control";
    key.verify(message, &Signature::from_bytes(&forged))
        .unwrap();
    assert_eq!(
        artifact::verify_signature(&key, message, &forged).unwrap_err(),
        "invalid descriptor signature"
    );
    let mut seed = [0; 32];
    getrandom::fill(&mut seed).unwrap();
    let legitimate = SigningKey::from_bytes(&seed);
    artifact::verify_signature(
        &legitimate.verifying_key(),
        message,
        &legitimate.sign(message).to_bytes(),
    )
    .unwrap();
}

#[cfg(all(feature = "artifact-test-trust", feature = "native-test"))]
#[test]
fn real_trust_store_lookup_controls() {
    use artifact::PublisherKeys;
    if isolated("real_trust_store_lookup_controls") {
        return;
    }
    let f = Fixture::new();
    f.profile();
    let source = "https://example.invalid/index.json";
    let positive = |store: &TrustStore| {
        assert_eq!(
            store.publisher_key(source, "fixture", "example").unwrap(),
            f.key.verifying_key()
        );
        f.verify(
            store,
            &f.descriptor,
            &f.signature(&f.descriptor),
            &f.archive,
            source,
            "linux/amd64",
        )
        .unwrap();
    };
    let store = TrustStore::load(&f.dir).unwrap();
    positive(&store);
    for (src, key, publisher) in [
        ("https://other.invalid/index.json", "fixture", "example"),
        (source, "unknown", "example"),
        (source, "fixture", "other"),
    ] {
        assert_eq!(
            store.publisher_key(src, key, publisher).unwrap_err(),
            "unknown publisher key or changed source"
        );
        positive(&store);
    }
    let path = f.dir.join(trust::PROFILE_FILE);
    let mut roots: serde_json::Value = serde_json::from_slice(&fs::read(&path).unwrap()).unwrap();
    let duplicate = roots["roots"][0].clone();
    roots["roots"].as_array_mut().unwrap().push(duplicate);
    fs::write(path, serde_json::to_vec(&roots).unwrap()).unwrap();
    let ambiguous = TrustStore::load(&f.dir).unwrap();
    assert_eq!(
        ambiguous
            .publisher_key(source, "fixture", "example")
            .unwrap_err(),
        "ambiguous publisher key"
    );
    assert_eq!(
        f.verify(
            &ambiguous,
            &f.descriptor,
            &f.signature(&f.descriptor),
            &f.archive,
            source,
            "linux/amd64"
        )
        .unwrap_err(),
        "ambiguous publisher key"
    );
    f.profile();
    positive(&TrustStore::load(&f.dir).unwrap());
}

#[test]
fn updater_gate_passes_only_the_test_package() {
    if isolated("updater_gate_passes_only_the_test_package") {
        return;
    }
    let f = Fixture::new();
    let config = |identifier: &str, product: &str, pubkey: &str| -> tauri::Config {
        serde_json::from_value(json!({
            "identifier": identifier,
            "productName": product,
            "plugins": {"updater": {"pubkey": pubkey}},
        }))
        .unwrap()
    };
    let test_id = "dev.pluxy.desktop.test";
    let test_product = "pluxy Test";
    let error = trust::updater_gate(&config(test_id, test_product, "k"), &f.dir).unwrap_err();
    assert!(error.contains("updater trust not configured"), "{error}");
    f.profile();
    let profile: serde_json::Value =
        serde_json::from_slice(&fs::read(f.dir.join(trust::PROFILE_FILE)).unwrap()).unwrap();
    let key = profile["updater"]["public_key"]
        .as_str()
        .unwrap()
        .to_string();
    let package = config(test_id, test_product, &key);
    if !PROFILE {
        let test_trust = cfg!(feature = "artifact-test-trust");
        for (c, reason) in [
            (
                &package,
                if test_trust {
                    "loads no test trust profile"
                } else {
                    "updater trust not configured"
                },
            ),
            (
                &config("dev.pluxy.desktop", "pluxy", &key),
                if test_trust {
                    "test identifier"
                } else {
                    "updater trust not configured"
                },
            ),
        ] {
            let error = trust::updater_gate(c, &f.dir).unwrap_err();
            assert!(error.contains(reason), "expected {reason}, got {error}");
        }
        return;
    }
    assert_eq!(trust::updater_gate(&package, &f.dir).unwrap(), key);
    for (c, reason) in [
        (
            config("dev.pluxy.desktop", test_product, &key),
            "identifier",
        ),
        (config(test_id, "pluxy", &key), "product name"),
        (
            config(test_id, test_product, "another key"),
            "not the one compiled",
        ),
    ] {
        let error = trust::updater_gate(&c, &f.dir).unwrap_err();
        assert!(error.contains(reason), "expected {reason}, got {error}");
        assert_eq!(trust::updater_gate(&package, &f.dir).unwrap(), key);
    }
    fs::remove_file(f.dir.join(trust::MARKER_FILE)).unwrap();
    let error = trust::updater_gate(&package, &f.dir).unwrap_err();
    assert!(error.contains("updater trust not configured"), "{error}");
}

#[cfg(target_os = "linux")]
#[test]
fn a_local_builds_add_ons_come_with_pluxy_and_a_flipped_byte_is_refused() {
    use pluxy_app::device::{self, Bundled, Trust, BUNDLED};
    use sha2::{Digest, Sha256};
    let mut random = [0; 12];
    getrandom::fill(&mut random).unwrap();
    let base = std::env::temp_dir().join(format!("pluxy-bundled-{}", artifact::hex(&random)));
    let build = base.join("build");
    let tools = build.join("lib").join("pluxy Local").join("app-tools");
    fs::create_dir_all(&tools).unwrap();
    match std::env::var_os("PLUXY_LOCAL_BUILD").map(PathBuf::from) {
        Some(r) => {
            for e in fs::read_dir(r.join("lib").join("pluxy Local").join("app-tools")).unwrap() {
                let e = e.unwrap();
                fs::copy(e.path(), tools.join(e.file_name())).unwrap();
            }
        }
        None => listed_like_package_ts(&base, &tools),
    }
    let place = Bundled::place(&build.join("bin").join("pluxy-app-local"), "pluxy Local").unwrap();
    assert_eq!(place, tools.join("index.json"));
    let raw = fs::read(&place).unwrap();
    let index: serde_json::Value = serde_json::from_slice(&raw).unwrap();
    let ids: Vec<String> = index["packages"]
        .as_object()
        .unwrap()
        .keys()
        .cloned()
        .collect();
    assert!(!ids.is_empty());
    let dirs = |stamp: &str| device::Dirs {
        root: base.join("data").join("device-packages"),
        registries: base.join("config").join("device-registries.json"),
        bundled: Some(Bundled::new(place.clone(), stamp)),
    };
    let stamped = dirs(&artifact::hex(&Sha256::digest(&raw)));
    let none = TrustStore::current();
    let offered = device::offers(&stamped, &none).unwrap();
    assert_eq!(offered.len(), 1);
    assert_eq!(offered[0].name, BUNDLED);
    for o in &offered[0].packages {
        assert_eq!((o.trust, &o.refused), (Trust::Bundled, &None), "{}", o.id);
    }
    assert!(device::offers(&dirs(""), &none).unwrap().is_empty());
    for id in &ids {
        device::stage_from_registry(&stamped, &none, BUNDLED, id, None)
            .unwrap_or_else(|e| panic!("{id} from this build was refused: {e}"));
    }
    for id in &ids {
        let release = &index["packages"][id]["releases"][0];
        let url = release["artifacts"]["linux/amd64"]["url"].as_str().unwrap();
        let path = tools.join(url);
        let mut bytes = fs::read(&path).unwrap();
        let at = bytes.len() / 2;
        bytes[at] ^= 1;
        fs::write(&path, &bytes).unwrap();
        let refused = device::stage_from_registry(&stamped, &none, BUNDLED, id, None)
            .err()
            .unwrap_or_else(|| panic!("{id} was installed with one byte of {url} flipped"));
        assert!(refused.contains("SHA-256"), "{id}: {refused}");
    }
    let _ = fs::remove_dir_all(&base);
}

fn minisign_public_key(public: &[u8; 32]) -> String {
    use base64::Engine;
    let mut key_id = [0u8; 8];
    getrandom::fill(&mut key_id).unwrap();
    let mut id_rev = key_id;
    id_rev.reverse();
    let id = artifact::hex(&id_rev).to_ascii_uppercase();
    let mut raw = Vec::with_capacity(42);
    raw.extend_from_slice(b"Ed");
    raw.extend_from_slice(&key_id);
    raw.extend_from_slice(public);
    let blob = base64::engine::general_purpose::STANDARD.encode(raw);
    let text = format!("untrusted comment: minisign public key: {id}\n{blob}\n");
    base64::engine::general_purpose::STANDARD.encode(text)
}

#[test]
fn production_trust_accepts_minisign_updater_key_and_refuses_invalid() {
    use base64::Engine;
    if isolated("production_trust_accepts_minisign_updater_key_and_refuses_invalid") {
        return;
    }
    let f = Fixture::new();
    let mut seed = [0u8; 32];
    getrandom::fill(&mut seed).unwrap();
    let public = SigningKey::from_bytes(&seed).verifying_key();
    let key = minisign_public_key(public.as_bytes());
    let valid = serde_json::to_string(
        &json!({"roots": [], "updater": {"kind": "production", "public_key": key}}),
    )
    .unwrap();
    let store = TrustStore::load_from(&valid, &f.dir).unwrap();
    assert_eq!(store.updater_key().unwrap(), key);
    assert!(store
        .require_native()
        .unwrap_err()
        .contains("native-tier trust not configured"));
    let (gate_id, gate_product) = if cfg!(feature = "artifact-test-trust") {
        ("dev.pluxy.desktop.test", "pluxy Test")
    } else {
        ("dev.pluxy.desktop", "pluxy")
    };
    let gate_config: tauri::Config = serde_json::from_value(json!({
        "identifier": gate_id,
        "productName": gate_product,
    }))
    .unwrap();
    assert_eq!(
        trust::updater_gate_with(&gate_config, &f.dir, &valid).unwrap_err(),
        "updater trust not configured"
    );

    let mut identity = [0u8; 32];
    identity[0] = 1;
    let weak_minisign = minisign_public_key(&identity);
    let valid_text = String::from_utf8(
        base64::engine::general_purpose::STANDARD
            .decode(&key)
            .unwrap(),
    )
    .unwrap();
    let blob_line = valid_text.lines().nth(1).unwrap();
    let bad_prefix =
        base64::engine::general_purpose::STANDARD.encode(format!("wrong comment\n{blob_line}\n"));
    let extra_line =
        base64::engine::general_purpose::STANDARD.encode(format!("{valid_text}extra line\n"));
    let bad_blob = base64::engine::general_purpose::STANDARD
        .encode("untrusted comment: minisign public key: 0000000000000000\nnot-a-key\n");

    for (case, doc, reason) in [
        (
            "test updater kind",
            json!({"roots": [], "updater": {"kind": "test", "public_key": key}}),
            "test root",
        ),
        (
            "empty updater key",
            json!({"roots": [], "updater": {"kind": "production", "public_key": ""}}),
            trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "non-base64 updater key",
            json!({"roots": [], "updater": {"kind": "production", "public_key": "not-base64!"}}),
            trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "undecodable minisign body",
            json!({"roots": [], "updater": {"kind": "production", "public_key": bad_blob}}),
            trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "missing untrusted comment prefix",
            json!({"roots": [], "updater": {"kind": "production", "public_key": bad_prefix}}),
            trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "extra trailing line",
            json!({"roots": [], "updater": {"kind": "production", "public_key": extra_line}}),
            trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "weak ed25519 updater key",
            json!({"roots": [], "updater": {"kind": "production", "public_key": weak_minisign}}),
            trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "non-empty production roots",
            json!({"roots": [{"kind": "production", "publisher": "pluxy", "source": "https://example.invalid/index.json", "key_id": "prod", "public_key": artifact::hex(public.as_bytes())}], "updater": null}),
            trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "test publisher root",
            json!({"roots": [{"kind": "test", "publisher": "pluxy", "source": "https://example.invalid/index.json", "key_id": "test", "public_key": artifact::hex(public.as_bytes())}], "updater": null}),
            "test root",
        ),
        (
            "unknown field on updater",
            json!({"roots": [], "updater": {"kind": "production", "public_key": key, "extra": 1}}),
            "private/unknown fields",
        ),
        (
            "unknown field on top level",
            json!({"roots": [], "updater": null, "extra": 1}),
            "private/unknown fields",
        ),
    ] {
        let text = serde_json::to_string(&doc).unwrap();
        let error = TrustStore::load_from(&text, &f.dir)
            .err()
            .unwrap_or_else(|| panic!("{case} was accepted"));
        assert!(
            error.contains(reason),
            "{case}: expected {reason}, got {error}"
        );
    }

    if PROFILE {
        f.profile();
        let profile: serde_json::Value =
            serde_json::from_slice(&fs::read(f.dir.join(trust::PROFILE_FILE)).unwrap()).unwrap();
        let test_key = profile["updater"]["public_key"].as_str().unwrap();
        let overridden = TrustStore::load_from(&valid, &f.dir).unwrap();
        assert_eq!(overridden.updater_key().unwrap(), test_key);
        overridden.require_native().unwrap();
    }
}

#[cfg(target_os = "linux")]
fn listed_like_package_ts(base: &std::path::Path, tools: &std::path::Path) {
    use sha2::{Digest, Sha256};
    let package = base.join("package");
    fs::create_dir(&package).unwrap();
    fs::write(package.join("pluxy-extension.json"), br#"{"manifest_version":1,"id":"pluxy/notes","version":"0.1.0","app":{"version":0,"tier":"native","host_versions":[0],"programs":{"linux/amd64":"tool"},"operations":[{"id":"inspect","description":"Inspect fixture","input_schema":{},"output_schema":{}}],"state":{"version":0,"readable_versions":[0]}}}"#).unwrap();
    fs::write(package.join("tool"), b"#!/bin/sh\nexit 0\n").unwrap();
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(package.join("tool"), fs::Permissions::from_mode(0o755)).unwrap();
    }
    let url = "pluxy-notes-0.1.0-linux-amd64.tar.gz";
    assert!(std::process::Command::new("tar")
        .arg("-czf")
        .arg(tools.join(url))
        .arg("-C")
        .arg(&package)
        .args(["pluxy-extension.json", "tool"])
        .status()
        .unwrap()
        .success());
    let archive = fs::read(tools.join(url)).unwrap();
    let sha256 = artifact::hex(&Sha256::digest(&archive));
    let index = json!({"registry_version": 0, "packages": {"pluxy/notes": {"tier": "pick", "releases": [{"version": "0.1.0", "artifacts": {"linux/amd64": {"url": url, "sha256": sha256, "size": archive.len()}}}]}}});
    fs::write(
        tools.join("index.json"),
        serde_json::to_vec_pretty(&index).unwrap(),
    )
    .unwrap();
}
