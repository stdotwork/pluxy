#![cfg(debug_assertions)]
use pluxy_app::release_config::{validate, validate_with_trust, ReleaseInputs};
use serde_json::{json, Value};
use std::{fs, path::PathBuf};

#[path = "../build_config.rs"]
mod build_config;

struct Fixture {
    dir: PathBuf,
    inputs: ReleaseInputs,
}
impl Fixture {
    fn new() -> Self {
        let mut random = [0; 12];
        getrandom::fill(&mut random).unwrap();
        let dir = std::env::temp_dir()
            .join(format!("ci-test-{}", pluxy_app::artifact::hex(&random)))
            .join(".private");
        fs::create_dir_all(&dir).unwrap();
        let inputs = ReleaseInputs {
            tauri_config: dir.join("app-tauri-config.json"),
            compiled_trust: dir.join("compiled.json"),
            packaged_trust: dir.join("packaged.json"),
            features: dir.join("features.json"),
            bundled_trust: dir.join("trust"),
            artifacts: vec![dir.join("pluxy-app")],
        };
        fs::create_dir(&inputs.bundled_trust).unwrap();
        let f = Self { dir, inputs };
        f.clean();
        f
    }
    fn clean(&self) {
        fs::write(
            &self.inputs.tauri_config,
            include_bytes!(concat!(env!("OUT_DIR"), "/app-tauri-config.json")),
        )
        .unwrap();
        fs::write(
            &self.inputs.compiled_trust,
            include_bytes!("../trust/production.json"),
        )
        .unwrap();
        fs::write(
            &self.inputs.packaged_trust,
            include_bytes!("../trust/production.json"),
        )
        .unwrap();
        fs::write(
            &self.inputs.features,
            include_bytes!(concat!(env!("OUT_DIR"), "/app-cargo-features.json")),
        )
        .unwrap();
        fs::write(
            &self.inputs.artifacts[0],
            elf(env!("PLUXY_BUILD_RECEIPT").as_bytes()),
        )
        .unwrap();
        for entry in fs::read_dir(&self.inputs.bundled_trust).unwrap() {
            fs::remove_file(entry.unwrap().path()).unwrap();
        }
    }
    fn config(&self, edit: impl FnOnce(&mut Value)) {
        let mut value =
            serde_json::from_slice(&fs::read(&self.inputs.tauri_config).unwrap()).unwrap();
        edit(&mut value);
        fs::write(
            &self.inputs.tauri_config,
            serde_json::to_vec(&value).unwrap(),
        )
        .unwrap();
    }
    fn refused(&self, reason: &str) {
        let error = validate(&self.inputs).unwrap_err();
        assert!(error.contains(reason), "expected {reason}, got {error}");
        self.clean();
        validate(&self.inputs).unwrap();
    }
}
impl Drop for Fixture {
    fn drop(&mut self) {
        fs::remove_dir_all(self.dir.parent().unwrap()).unwrap();
    }
}

#[test]
fn release_config_clean_and_contamination_controls() {
    let f = Fixture::new();
    if cfg!(feature = "artifact-test-trust") || cfg!(feature = "native-test") {
        assert!(validate(&f.inputs)
            .unwrap_err()
            .contains("compiled with a test feature"));
        return;
    }
    validate(&f.inputs).unwrap();
    let mut seed = [0; 32];
    getrandom::fill(&mut seed).unwrap();
    let public = ed25519_dalek::SigningKey::from_bytes(&seed).verifying_key();
    let root = json!({"roots":[{"kind":"test","publisher":"example","source":"fixture","key_id":"runtime","public_key":pluxy_app::artifact::hex(public.as_bytes())}],"updater":null});
    for path in [&f.inputs.compiled_trust, &f.inputs.packaged_trust] {
        fs::write(path, serde_json::to_vec(&root).unwrap()).unwrap();
        f.refused("test root");
        fs::write(path, serde_json::to_vec(&json!({"roots":[],"updater":{"kind":"test","public_key":pluxy_app::artifact::hex(public.as_bytes())}})).unwrap()).unwrap();
        f.refused("test root");
        fs::write(
            path,
            serde_json::to_vec(
                &json!({"roots":[],"updater":null,"private_key":pluxy_app::artifact::hex(&seed)}),
            )
            .unwrap(),
        )
        .unwrap();
        f.refused("private/unknown fields");
    }
    f.config(|v| {
        v["plugins"] = json!({"updater":{"pubkey":pluxy_app::artifact::hex(public.as_bytes())}})
    });
    f.refused(pluxy_app::release_config::UPDATER_PLUGIN_MUST_BE_EMPTY);
    f.config(|v| v["bundle"]["createUpdaterArtifacts"] = json!(true));
    f.refused(pluxy_app::release_config::UPDATER_ARTIFACTS_MUST_BE_OFF);
    for feature in ["native-test", "artifact-test-trust", "local-build"] {
        fs::write(
            &f.inputs.features,
            serde_json::to_vec(&vec![feature]).unwrap(),
        )
        .unwrap();
        f.refused("test cargo feature");
    }
    fs::write(&f.inputs.features, br#"["custom-protocol"]"#).unwrap();
    f.refused("feature snapshot mismatch");
    for (bytes, reason) in [
        (serde_json::to_vec(&root).unwrap(), "test root"),
        (
            serde_json::to_vec(
                &json!({"roots":[],"updater":null,"private_key":pluxy_app::artifact::hex(&seed)}),
            )
            .unwrap(),
            "private/unknown fields",
        ),
        (seed.to_vec(), "invalid trust JSON"),
    ] {
        fs::write(f.dir.join("resource.json"), bytes).unwrap();
        f.config(|v| v["bundle"]["resources"] = json!([f.dir.join("resource.json")]));
        f.refused(reason);
    }
    fs::write(
        f.inputs.bundled_trust.join("roots.json"),
        serde_json::to_vec(&root).unwrap(),
    )
    .unwrap();
    f.refused("test root");
    fs::write(
        f.inputs
            .bundled_trust
            .join(".pluxy-test-trust-profile.json"),
        b"{}",
    )
    .unwrap();
    f.refused("test/private");
    f.config(|v| v["identifier"] = json!("dev.pluxy.desktop.test"));
    f.refused("identifier/product");
    f.config(|v| v["productName"] = json!("pluxy Test"));
    f.refused("identifier/product");
    f.config(|v| v["identifier"] = json!("dev.pluxy.desktop.local"));
    f.refused("identifier/product");
    f.config(|v| v["productName"] = json!("pluxy Local"));
    f.refused("identifier/product");
    f.config(|v| v["version"] = json!("0.1.1"));
    f.refused("compiled merged config");
    fs::remove_file(&f.inputs.artifacts[0]).unwrap();
    f.refused("artifact missing");
    for marker in [
        "PLUXY_TEST_BUILD_DO_NOT_RELEASE",
        "dev.pluxy.desktop.test",
        "pluxy Test",
    ] {
        let mut bytes = vec![0; 65530];
        bytes.extend_from_slice(marker.as_bytes());
        fs::write(&f.inputs.artifacts[0], elf(&bytes)).unwrap();
        f.refused("test build marker/identity");
    }
    fs::write(&f.inputs.artifacts[0], elf(b"stale-build-receipt")).unwrap();
    f.refused("matching build receipt");
    let mut bad = f.inputs.clone();
    bad.artifacts = vec![f.dir.join("pluxy-test.AppImage")];
    fs::write(&bad.artifacts[0], env!("PLUXY_BUILD_RECEIPT")).unwrap();
    assert!(validate(&bad).unwrap_err().contains("test/private"));
    validate(&f.inputs).unwrap();
}

#[test]
fn merged_tauri_config_matches_build_order() {
    let f = Fixture::new();
    fs::write(f.dir.join("tauri.conf.json"), br#"{"identifier":"dev.pluxy.desktop","productName":"pluxy","plugins":{"updater":{"pubkey":"base"}}}"#).unwrap();
    fs::write(
        f.dir.join("tauri.linux.conf.json"),
        br#"{"plugins":{"updater":{"pubkey":"platform"}}}"#,
    )
    .unwrap();
    let (config, files) = build_config::merged(&f.dir, "x86_64-unknown-linux-gnu", None).unwrap();
    assert_eq!(
        files,
        [
            f.dir.join("tauri.conf.json"),
            f.dir.join("tauri.linux.conf.json")
        ]
    );
    assert_eq!(
        config.pointer("/plugins/updater/pubkey").unwrap(),
        "platform"
    );
    let config = build_config::merged(
        &f.dir,
        "x86_64-unknown-linux-gnu",
        Some(r#"{"plugins":{"updater":{"pubkey":"environment"}}}"#),
    )
    .unwrap()
    .0;
    assert_eq!(
        config.pointer("/plugins/updater/pubkey").unwrap(),
        "environment"
    );
    assert_eq!(config["identifier"], "dev.pluxy.desktop");
}

#[test]
fn merged_lists_only_config_files_that_exist() {
    for target in [
        "x86_64-unknown-linux-gnu",
        "aarch64-apple-darwin",
        "x86_64-pc-windows-msvc",
    ] {
        let f = Fixture::new();
        fs::write(
            f.dir.join("tauri.conf.json"),
            br#"{"identifier":"dev.pluxy.desktop"}"#,
        )
        .unwrap();
        let (_, files) = build_config::merged(&f.dir, target, None).unwrap();
        assert_eq!(files, [f.dir.join("tauri.conf.json")], "{target}");
    }
}

#[test]
fn the_app_keeps_a_platform_config_file_for_each_desktop_system() {
    let root = std::path::Path::new(env!("CARGO_MANIFEST_DIR"));
    for (target, file) in [
        ("x86_64-unknown-linux-gnu", "tauri.linux.conf.json"),
        ("aarch64-apple-darwin", "tauri.macos.conf.json"),
        ("x86_64-pc-windows-msvc", "tauri.windows.conf.json"),
    ] {
        let (_, files) = build_config::merged(root, target, None).unwrap();
        assert_eq!(
            files,
            [root.join("tauri.conf.json"), root.join(file)],
            "{target}"
        );
    }
}

#[test]
fn source_config_that_differs_from_the_snapshot_is_refused() {
    let snapshot: Value = serde_json::from_str(include_str!(concat!(
        env!("OUT_DIR"),
        "/app-tauri-config.json"
    )))
    .unwrap();
    let host = if cfg!(target_os = "macos") {
        "apple-darwin"
    } else if cfg!(target_os = "windows") {
        "pc-windows"
    } else {
        "unknown-linux"
    };
    build_config::check_current(
        &snapshot,
        std::path::Path::new(env!("CARGO_MANIFEST_DIR")),
        host,
        std::env::var("TAURI_CONFIG").ok().as_deref(),
    )
    .unwrap();

    let f = Fixture::new();
    let target = "x86_64-unknown-linux-gnu";
    fs::write(
        f.dir.join("tauri.conf.json"),
        br#"{"identifier":"dev.pluxy.desktop","productName":"pluxy"}"#,
    )
    .unwrap();
    let (snapshot, _) = build_config::merged(&f.dir, target, None).unwrap();
    build_config::check_current(&snapshot, &f.dir, target, None).unwrap();
    let overlay = r#"{"identifier":"dev.pluxy.other"}"#;
    let error = build_config::check_current(&snapshot, &f.dir, target, Some(overlay)).unwrap_err();
    assert!(error.contains("the build is stale"), "{error}");
    fs::write(f.dir.join("tauri.linux.conf.json"), overlay).unwrap();
    let error = build_config::check_current(&snapshot, &f.dir, target, None).unwrap_err();
    assert!(error.contains("the build is stale"), "{error}");
}

#[derive(Clone, Copy)]
#[cfg(target_os = "linux")]
enum Entry<'a> {
    File(&'a [u8]),
    Link(&'a str),
    Sparse(u64),
    Locked,
}

fn elf(body: &[u8]) -> Vec<u8> {
    let mut bytes = vec![0u8; 64 + 56];
    bytes[..4].copy_from_slice(b"\x7fELF");
    bytes[4] = 2;
    bytes[5] = 1;
    bytes[6] = 1;
    bytes[0x10] = 3;
    bytes[0x12] = 62;
    bytes[0x14] = 1;
    bytes[0x20] = 64;
    bytes[0x34] = 64;
    bytes[0x36] = 56;
    bytes[0x38] = 1;
    bytes.extend_from_slice(body);
    bytes
}

#[cfg(target_os = "linux")]
fn fabricated_elf(body: &[u8]) -> Vec<u8> {
    let mut bytes = vec![0u8; 20];
    bytes[..4].copy_from_slice(b"\x7fELF");
    bytes[4] = 2;
    bytes[5] = 1;
    bytes[6] = 1;
    bytes[0x10] = 3;
    bytes.extend_from_slice(body);
    bytes
}

#[cfg(target_os = "linux")]
fn zlib(bytes: &[u8]) -> Vec<u8> {
    let gz = gzip(bytes);
    let (mut a, mut b) = (1u32, 0u32);
    for byte in bytes {
        a = (a + u32::from(*byte)) % 65521;
        b = (b + a) % 65521;
    }
    let mut out = vec![0x78, 0x9c];
    out.extend_from_slice(&gz[10..gz.len() - 8]);
    out.extend_from_slice(&((b << 16) | a).to_be_bytes());
    out
}

#[cfg(target_os = "linux")]
fn gzip(bytes: &[u8]) -> Vec<u8> {
    use std::io::Write;
    let mut child = std::process::Command::new("gzip")
        .args(["-c", "-n"])
        .stdin(std::process::Stdio::piped())
        .stdout(std::process::Stdio::piped())
        .spawn()
        .unwrap();
    child.stdin.take().unwrap().write_all(bytes).unwrap();
    let out = child.wait_with_output().unwrap();
    assert!(out.status.success());
    out.stdout
}

#[cfg(target_os = "linux")]
fn appimage(path: &std::path::Path, kind: u8, runtime: &[u8], files: &[(&str, Entry)]) {
    use std::os::unix::fs::PermissionsExt;
    let dir = path.with_extension("AppDir");
    let mut locked = Vec::new();
    for (name, entry) in files {
        let file = dir.join(name);
        fs::create_dir_all(file.parent().unwrap()).unwrap();
        match entry {
            Entry::File(bytes) => fs::write(&file, bytes).unwrap(),
            Entry::Link(target) => std::os::unix::fs::symlink(target, &file).unwrap(),
            Entry::Sparse(len) => fs::File::create(&file).unwrap().set_len(*len).unwrap(),
            Entry::Locked => {
                fs::create_dir_all(&file).unwrap();
                locked.push(file);
            }
        }
    }
    for folder in &locked {
        fs::set_permissions(folder, fs::Permissions::from_mode(0o555)).unwrap();
    }
    let image = path.with_extension("squashfs");
    let made = std::process::Command::new("mksquashfs")
        .arg(&dir)
        .arg(&image)
        .args([
            "-noappend",
            "-no-progress",
            "-quiet",
            "-root-owned",
            "-comp",
            "gzip",
        ])
        .status()
        .expect("mksquashfs (package squashfs-tools) builds the fixture AppImages");
    assert!(made.success());
    let mut header = vec![0u8; 64];
    header[..4].copy_from_slice(b"\x7fELF");
    header[4] = 2;
    header[5] = 1;
    header[6] = 1;
    header[8..11].copy_from_slice(&[b'A', b'I', kind]);
    let end = (64 + runtime.len()) as u64;
    header[0x28..0x30].copy_from_slice(&end.to_le_bytes());
    let mut bytes = header;
    bytes.extend_from_slice(runtime);
    bytes.extend_from_slice(&fs::read(&image).unwrap());
    fs::write(path, bytes).unwrap();
    for folder in &locked {
        fs::set_permissions(folder, fs::Permissions::from_mode(0o755)).unwrap();
    }
    fs::remove_dir_all(&dir).unwrap();
    fs::remove_file(&image).unwrap();
}

#[cfg(target_os = "linux")]
fn expect(wrong: &mut Vec<String>, case: &str, result: Result<(), String>, reason: Option<&str>) {
    match (result, reason) {
        (Ok(()), None) => {}
        (Err(error), Some(reason)) if error.contains(reason) => {}
        (got, want) => wrong.push(format!("{case}: expected {want:?}, got {got:?}")),
    }
}

#[cfg(target_os = "linux")]
struct Images {
    f: Fixture,
    image: PathBuf,
    app: Vec<u8>,
}
#[cfg(target_os = "linux")]
impl Images {
    fn new() -> Option<Self> {
        let f = Fixture::new();
        if cfg!(feature = "artifact-test-trust") || cfg!(feature = "native-test") {
            return None;
        }
        Some(Self {
            image: f.dir.join("pluxy.AppImage"),
            app: elf(env!("PLUXY_BUILD_RECEIPT").as_bytes()),
            f,
        })
    }
    fn clean(&self) -> Vec<(&str, Entry<'_>)> {
        vec![
            ("AppRun", Entry::File(b"#!/bin/sh\n")),
            ("usr/bin/pluxy-app", Entry::File(&self.app)),
            ("usr/lib/libsecret-1.so.0", Entry::File(b"library")),
            ("usr/lib/libsecret-1.so", Entry::Link("libsecret-1.so.0")),
            (
                "usr/share/trust/app-package-trust.json",
                Entry::File(br#"{"roots":[],"updater":null}"#),
            ),
            (
                "usr/share/metainfo.json",
                Entry::File(br#"{"name":"pluxy"}"#),
            ),
            (
                "usr/share/applications/pluxy.desktop",
                Entry::File(b"[Desktop Entry]\nName=pluxy\n"),
            ),
            (
                "pluxy.desktop",
                Entry::Link("usr/share/applications/pluxy.desktop"),
            ),
        ]
    }
    fn check(&self, extra: &[(&str, Entry)], runtime: &[u8], kind: u8) -> Result<(), String> {
        let mut files = self.clean();
        files.extend_from_slice(extra);
        appimage(&self.image, kind, runtime, &files);
        self.validate(&[&self.image])
    }
    fn validate(&self, artifacts: &[&std::path::Path]) -> Result<(), String> {
        let mut inputs = self.f.inputs.clone();
        inputs.artifacts = artifacts.iter().map(|p| p.to_path_buf()).collect();
        validate(&inputs)
    }
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_checks_inside_appimages() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    let mut case = |name: &str, extra: &[(&str, Entry)], runtime: &[u8], kind: u8, reason| {
        let result = t.check(extra, runtime, kind);
        expect(&mut wrong, name, result, reason);
        expect(
            &mut wrong,
            "the clean AppImage",
            t.check(&[], b"runtime", 2),
            None,
        );
    };
    let marker = b"..PLUXY_TEST_BUILD_DO_NOT_RELEASE..";
    let root = serde_json::to_vec(&json!({"roots":[{"kind":"test","publisher":"example","source":"fixture","key_id":"runtime","public_key":"00".repeat(32)}],"updater":null})).unwrap();
    case(
        "a marker in a file",
        &[("usr/lib/libmarked.so", Entry::File(marker))],
        b"runtime",
        2,
        Some("pluxy.AppImage!usr/lib/libmarked.so: test build marker/identity"),
    );
    case(
        "the test product name",
        &[(
            "usr/share/applications/pluxy.desktop",
            Entry::File(b"Name=pluxy Test\n"),
        )],
        b"runtime",
        2,
        Some("test build marker/identity"),
    );
    case(
        "an updater key",
        &[(
            "usr/share/key.pub",
            Entry::File(b"dW50cnVzdGVkIGNvbW1lbnQ6IG1pbmlzaWdu"),
        )],
        b"runtime",
        2,
        Some("updater key or signature"),
    );
    case(
        "a test file name",
        &[("usr/bin/pluxy-app-test", Entry::File(b"x"))],
        b"runtime",
        2,
        Some("test file name in package"),
    );
    case(
        "a link to a test name",
        &[("icon", Entry::Link("pluxy Test.png"))],
        b"runtime",
        2,
        Some("link to a test file name"),
    );
    case(
        "trust JSON with a test root",
        &[("usr/share/roots.json", Entry::File(&root))],
        b"runtime",
        2,
        Some("test root"),
    );
    case(
        "a marker in the runtime",
        &[],
        marker,
        2,
        Some("pluxy.AppImage: test build marker/identity"),
    );
    case(
        "type 1",
        &[],
        b"runtime",
        1,
        Some("AppImage type 1 cannot be checked"),
    );
    t.check(&[], b"runtime", 2).unwrap();
    let mut bytes = fs::read(&t.image).unwrap();
    bytes[0x28] += 1;
    fs::write(&t.image, bytes).unwrap();
    expect(
        &mut wrong,
        "a wrong header",
        t.validate(&[&t.image]),
        Some("no squashfs image where its runtime ends"),
    );
    appimage(
        &t.image,
        2,
        b"runtime",
        &[("AppRun", Entry::File(b"#!/bin/sh\n"))],
    );
    expect(
        &mut wrong,
        "no receipt",
        t.validate(&[&t.image]),
        Some("matching build receipt"),
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[cfg(target_os = "linux")]
fn package(files: &[(&str, &[u8])]) -> Vec<u8> {
    let mut tar = tar::Builder::new(Vec::new());
    for (name, bytes) in files {
        let mut header = tar::Header::new_gnu();
        header.set_size(bytes.len() as u64);
        header.set_mode(0o644);
        tar.append_data(&mut header, name, *bytes).unwrap();
    }
    tar.into_inner().unwrap()
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_checks_inside_the_packages_an_appimage_carries() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    let mut case = |name: &str, path: &str, bytes: &[u8], reason| {
        let result = t.check(&[(path, Entry::File(bytes))], b"runtime", 2);
        expect(&mut wrong, name, result, reason);
    };
    let tool = "usr/lib/pluxy/app-tools/pluxy-a-1.0.0-linux-amd64.tar.gz";
    let provider = "usr/lib/pluxy/core/bundled/pluxy-b-1.0.0-linux-amd64.tar.gz";
    let clean = package(&[("pluxy-extension.json", b"{}"), ("bin/tool", b"program")]);
    case("a clean tool", tool, &gzip(&clean), None);
    case("a clean provider", provider, &gzip(&clean), None);
    let declares = |kind: &str| {
        let manifest = json!({"app": {"operations": [{"secrets": {"key": kind}}]}});
        gzip(&package(&[(
            "pluxy-extension.json",
            manifest.to_string().as_bytes(),
        )]))
    };
    case("a tool that asks for a key", tool, &declares("value"), None);
    case(
        "a manifest that holds a secret",
        tool,
        &declares("hunter2"),
        Some("test/private/key input"),
    );
    let index = "usr/lib/pluxy/core/bundled/index.json";
    case(
        "a list naming Secret guard",
        index,
        br#"{"packages":{"pluxy/secret-guard":{"title":"Secret guard"}}}"#,
        None,
    );
    case(
        "a list naming a test package",
        index,
        br#"{"packages":{"test/probe":{}}}"#,
        Some("test/private/key input"),
    );
    case(
        "a list holding a private key",
        index,
        br#"{"packages":{"pluxy/a":{"private_key":"x"}}}"#,
        Some("test/private/key input"),
    );
    let marked = package(&[("bin/tool", b"..PLUXY_TEST_BUILD_DO_NOT_RELEASE..")]);
    case(
        "a marked program",
        tool,
        &gzip(&marked),
        Some("app-tools/pluxy-a-1.0.0-linux-amd64.tar.gz!bin/tool: test build marker/identity"),
    );
    let nested = package(&[("inner.tar.gz", &gzip(&marked))]);
    case(
        "an archive in a package",
        provider,
        &gzip(&nested),
        Some("inner.tar.gz: compressed or archive file (gzip) cannot be checked"),
    );
    let mut trailing = clean.clone();
    trailing.extend_from_slice(b"..PLUXY_TEST_BUILD_DO_NOT_RELEASE..");
    case(
        "data after the files",
        tool,
        &gzip(&trailing),
        Some("data after its files"),
    );
    case(
        "a package anywhere else",
        "usr/lib/other/pluxy-a-1.0.0-linux-amd64.tar.gz",
        &gzip(&clean),
        Some("cannot be checked"),
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_refuses_unsupported_artifact_formats() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    let exe = t.f.dir.join("pluxy-app");
    fs::write(&exe, &t.app).unwrap();
    expect(&mut wrong, "the app executable", t.validate(&[&exe]), None);
    let gz = t.f.dir.join("pluxy.AppImage");
    fs::write(&gz, gzip(&elf(b"PLUXY_TEST_BUILD_DO_NOT_RELEASE"))).unwrap();
    expect(
        &mut wrong,
        "a gzip file holding a test executable, beside the app executable",
        t.validate(&[&exe, &gz]),
        Some("cannot be checked"),
    );
    let text = t.f.dir.join("notes.txt");
    fs::write(&text, env!("PLUXY_BUILD_RECEIPT")).unwrap();
    expect(
        &mut wrong,
        "a text file with the receipt",
        t.validate(&[&text]),
        Some("cannot be checked"),
    );
    expect(
        &mut wrong,
        "the app executable again",
        t.validate(&[&exe]),
        None,
    );
    let fabricated = t.f.dir.join("pluxy-app-fabricated");
    fs::write(
        &fabricated,
        fabricated_elf(env!("PLUXY_BUILD_RECEIPT").as_bytes()),
    )
    .unwrap();
    expect(
        &mut wrong,
        "a fabricated ELF header with the receipt",
        t.validate(&[&fabricated]),
        Some("cannot be checked"),
    );
    expect(
        &mut wrong,
        "the app executable once more",
        t.validate(&[&exe]),
        None,
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_refuses_containers_inside_appimages() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    let payload = gzip(&elf(b"PLUXY_TEST_BUILD_DO_NOT_RELEASE"));
    let mut nested = [0u8; 64];
    nested[..4].copy_from_slice(b"\x7fELF");
    nested[8..11].copy_from_slice(b"AI\x02");
    for (name, file) in [
        ("usr/share/payload.gz", &payload[..]),
        ("usr/share/inner.AppImage", &nested[..]),
        ("usr/share/archive", b"PK\x03\x04archive"),
    ] {
        expect(
            &mut wrong,
            name,
            t.check(&[(name, Entry::File(file))], b"runtime", 2),
            Some("compressed or archive file"),
        );
        expect(
            &mut wrong,
            "the clean AppImage",
            t.check(&[], b"runtime", 2),
            None,
        );
    }
    let deflated = zlib(&elf(b"PLUXY_TEST_BUILD_DO_NOT_RELEASE"));
    expect(
        &mut wrong,
        "a zlib stream",
        t.check(
            &[("usr/share/payload.z", Entry::File(&deflated))],
            b"runtime",
            2,
        ),
        Some("compressed or archive file"),
    );
    expect(
        &mut wrong,
        "the clean AppImage",
        t.check(&[], b"runtime", 2),
        None,
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_checks_json_inside_appimages() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    let root = serde_json::to_vec(&json!({"roots":[{"kind":"test","publisher":"example","source":"fixture","key_id":"runtime","public_key":"00".repeat(32)}],"updater":null})).unwrap();
    let mut padded = root.clone();
    padded.extend(vec![b' '; 70 * 1024]);
    let mut huge = vec![b' '; 2 << 20];
    huge.extend_from_slice(b"{}");
    for (name, file, reason) in [
        (
            "usr/share/a.json",
            &br#"{"name":"pluxy \u0054est"}"#[..],
            "test/private",
        ),
        (
            "usr/share/b.json",
            &br#"{"\u0070rivate_key":"x"}"#[..],
            "test/private",
        ),
        ("usr/share/roots.dat", &root[..], "test root"),
        (
            "usr/share/roots.json",
            &br#"{"roots":[],"updater":null,"extra":1}"#[..],
            "invalid trust schema",
        ),
        ("usr/share/padded.json", &padded[..], "test root"),
        ("usr/share/huge.json", &huge[..], "too large"),
        ("usr/share/bad.json", &b"{not json"[..], "invalid JSON"),
    ] {
        expect(
            &mut wrong,
            name,
            t.check(&[(name, Entry::File(file))], b"runtime", 2),
            Some(reason),
        );
        expect(
            &mut wrong,
            "the clean AppImage",
            t.check(&[], b"runtime", 2),
            None,
        );
    }
    let mut spaced = vec![b' '; 600];
    spaced.extend_from_slice(&root);
    let truncated = &root[..root.len() - 3];
    for (name, file, reason) in [
        ("usr/share/spaced.dat", &spaced[..], "test root"),
        ("usr/share/truncated.dat", truncated, "trust"),
    ] {
        expect(
            &mut wrong,
            name,
            t.check(&[(name, Entry::File(file))], b"runtime", 2),
            Some(reason),
        );
        expect(
            &mut wrong,
            "the clean AppImage",
            t.check(&[], b"runtime", 2),
            None,
        );
    }
    for (name, file) in [
        ("usr/share/notes.dat", &b"{ not json"[..]),
        (
            "usr/share/escaped.dat",
            &br#"{"\u0072oots":[{"kind":"test""#[..],
        ),
    ] {
        expect(
            &mut wrong,
            name,
            t.check(&[(name, Entry::File(file))], b"runtime", 2),
            Some("JSON that does not parse"),
        );
        expect(
            &mut wrong,
            "the clean AppImage",
            t.check(&[], b"runtime", 2),
            None,
        );
    }
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_refuses_data_after_the_squashfs_image() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    for (name, tail) in [
        ("a marker", &b"PLUXY_TEST_BUILD_DO_NOT_RELEASE"[..]),
        ("zeros past the padding", &[0u8; 5000][..]),
    ] {
        t.check(&[], b"runtime", 2).unwrap();
        let mut bytes = fs::read(&t.image).unwrap();
        bytes.extend_from_slice(tail);
        fs::write(&t.image, bytes).unwrap();
        expect(
            &mut wrong,
            name,
            t.validate(&[&t.image]),
            Some("after its squashfs image"),
        );
        expect(
            &mut wrong,
            "the clean AppImage",
            t.check(&[], b"runtime", 2),
            None,
        );
    }
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_refuses_escaping_or_missing_links() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    for (name, target, reason) in [
        ("usr/lib/host", "/etc/hostname", "absolute"),
        ("usr/lib/up", "../../../outside", "outside the package"),
        ("usr/lib/missing", "nothing-here", "missing"),
    ] {
        expect(
            &mut wrong,
            name,
            t.check(&[(name, Entry::Link(target))], b"runtime", 2),
            Some(reason),
        );
        expect(
            &mut wrong,
            "the clean AppImage",
            t.check(&[], b"runtime", 2),
            None,
        );
    }
    expect(
        &mut wrong,
        "a link to a link inside",
        t.check(
            &[("usr/lib/libsecret.so", Entry::Link("libsecret-1.so"))],
            b"runtime",
            2,
        ),
        None,
    );
    expect(
        &mut wrong,
        "a/../errors through a link to .",
        t.check(
            &[
                ("a", Entry::Link(".")),
                ("errors", Entry::File(b"x")),
                ("leak", Entry::Link("a/../errors")),
            ],
            b"runtime",
            2,
        ),
        Some("outside the package"),
    );
    expect(
        &mut wrong,
        "the clean AppImage",
        t.check(&[], b"runtime", 2),
        None,
    );
    expect(
        &mut wrong,
        "AppRun/../pluxy.desktop through a regular file",
        t.check(
            &[("through", Entry::Link("AppRun/../pluxy.desktop"))],
            b"runtime",
            2,
        ),
        Some("through a file"),
    );
    for (what, links) in [
        ("AppRun/", &[("slash", "AppRun/")][..]),
        ("AppRun/.", &[("dot", "AppRun/.")][..]),
        (
            "slash/ to AppRun/",
            &[("slash", "AppRun/"), ("chain", "slash/")][..],
        ),
    ] {
        let entries: Vec<_> = links.iter().map(|(n, t)| (*n, Entry::Link(t))).collect();
        expect(
            &mut wrong,
            what,
            t.check(&entries, b"runtime", 2),
            Some("through a file"),
        );
    }
    for target in ["usr/", "usr/."] {
        expect(
            &mut wrong,
            &format!("{target} to a folder"),
            t.check(&[("folder", Entry::Link(target))], b"runtime", 2),
            None,
        );
    }
    expect(
        &mut wrong,
        "the clean AppImage",
        t.check(&[], b"runtime", 2),
        None,
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_bounds_unpacking() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    let deep = format!("{}file", "d/".repeat(70));
    expect(
        &mut wrong,
        "70 folders deep",
        t.check(&[(&deep, Entry::File(b"x"))], b"runtime", 2),
        Some("too deep"),
    );
    expect(
        &mut wrong,
        "the clean AppImage",
        t.check(&[], b"runtime", 2),
        None,
    );
    expect(
        &mut wrong,
        "a 3 GiB sparse file",
        t.check(&[("usr/share/big", Entry::Sparse(3 << 30))], b"runtime", 2),
        Some("too large to unpack"),
    );
    expect(
        &mut wrong,
        "the clean AppImage",
        t.check(&[], b"runtime", 2),
        None,
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_needs_the_receipt_in_every_artifact() {
    let Some(t) = Images::new() else { return };
    let mut wrong = Vec::new();
    let exe = t.f.dir.join("pluxy-app");
    fs::write(&exe, &t.app).unwrap();
    let stale = elf(b"stale");
    appimage(
        &t.image,
        2,
        b"runtime",
        &[("usr/bin/pluxy-app", Entry::File(&stale))],
    );
    expect(
        &mut wrong,
        "an AppImage without the receipt, beside the app executable",
        t.validate(&[&exe, &t.image]),
        Some("matching build receipt"),
    );
    appimage(
        &t.image,
        2,
        b"runtime",
        &[
            ("usr/bin/pluxy-app", Entry::File(&stale)),
            (
                "usr/share/receipt.txt",
                Entry::File(env!("PLUXY_BUILD_RECEIPT").as_bytes()),
            ),
        ],
    );
    expect(
        &mut wrong,
        "the receipt only in a text file",
        t.validate(&[&t.image]),
        Some("matching build receipt"),
    );
    t.check(&[], b"runtime", 2).unwrap();
    expect(
        &mut wrong,
        "the clean AppImage beside the app executable",
        t.validate(&[&exe, &t.image]),
        None,
    );
    appimage(
        &t.image,
        2,
        b"runtime",
        &[
            ("usr/bin/pluxy-app", Entry::File(&stale)),
            ("usr/lib/libother.so", Entry::File(&t.app)),
        ],
    );
    expect(
        &mut wrong,
        "a stale app beside another ELF with the receipt",
        t.validate(&[&t.image]),
        Some("matching build receipt"),
    );
    expect(
        &mut wrong,
        "the clean AppImage",
        t.check(&[], b"runtime", 2),
        None,
    );
    let fabricated = fabricated_elf(env!("PLUXY_BUILD_RECEIPT").as_bytes());
    appimage(
        &t.image,
        2,
        b"runtime",
        &[("usr/bin/pluxy-app", Entry::File(&fabricated))],
    );
    expect(
        &mut wrong,
        "a fabricated ELF header with the receipt as the app",
        t.validate(&[&t.image]),
        Some("matching build receipt"),
    );
    expect(
        &mut wrong,
        "the clean AppImage",
        t.check(&[], b"runtime", 2),
        None,
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
#[cfg(target_os = "linux")]
fn release_config_removes_its_unpacked_folder() {
    const NAME: &str = "release_config_removes_its_unpacked_folder";
    if cfg!(feature = "artifact-test-trust") || cfg!(feature = "native-test") {
        return;
    }
    if std::env::var("PLUXY_RELEASE_TEST_CHILD").as_deref() != Ok(NAME) {
        let mut random = [0; 12];
        getrandom::fill(&mut random).unwrap();
        let tmp = std::env::temp_dir().join(format!(
            "pluxy-release-cleanup-{}",
            pluxy_app::artifact::hex(&random)
        ));
        fs::create_dir(&tmp).unwrap();
        let status = std::process::Command::new(std::env::current_exe().unwrap())
            .args(["--exact", NAME, "--nocapture"])
            .env("TMPDIR", &tmp)
            .env("PLUXY_RELEASE_TEST_CHILD", NAME)
            .status()
            .unwrap();
        let left: Vec<_> = fs::read_dir(&tmp)
            .unwrap()
            .map(|e| e.unwrap().file_name())
            .collect();
        let _ = std::process::Command::new("chmod")
            .arg("-R")
            .arg("u+rwx")
            .arg(&tmp)
            .status();
        fs::remove_dir_all(&tmp).unwrap();
        assert!(status.success(), "the child failed");
        assert!(left.is_empty(), "left in TMPDIR: {left:?}");
        return;
    }
    let t = Images::new().unwrap();
    t.check(
        &[
            ("usr/share/locked", Entry::Locked),
            ("usr/share/locked/file", Entry::File(b"x")),
        ],
        b"runtime",
        2,
    )
    .unwrap();
}

fn pe(body: &[u8]) -> Vec<u8> {
    let mut bytes = vec![0u8; 0x80 + 24 + 0xF0];
    bytes[..2].copy_from_slice(b"MZ");
    bytes[0x3c] = 0x80;
    bytes[0x80..0x84].copy_from_slice(b"PE\0\0");
    bytes[0x84..0x86].copy_from_slice(&0x8664u16.to_le_bytes());
    bytes[0x86] = 1;
    bytes[0x94..0x96].copy_from_slice(&0xF0u16.to_le_bytes());
    bytes[0x96..0x98].copy_from_slice(&0x0022u16.to_le_bytes());
    bytes[0x98..0x9a].copy_from_slice(&0x20bu16.to_le_bytes());
    bytes.extend_from_slice(body);
    bytes
}

fn macho(body: &[u8]) -> Vec<u8> {
    let mut bytes = vec![0u8; 32 + 16];
    bytes[..4].copy_from_slice(&0xfeed_facfu32.to_le_bytes());
    bytes[4..8].copy_from_slice(&0x0100_000cu32.to_le_bytes());
    bytes[12..16].copy_from_slice(&2u32.to_le_bytes());
    bytes[16..20].copy_from_slice(&1u32.to_le_bytes());
    bytes[20..24].copy_from_slice(&16u32.to_le_bytes());
    bytes[32..36].copy_from_slice(&0x19u32.to_le_bytes());
    bytes[36..40].copy_from_slice(&16u32.to_le_bytes());
    bytes.extend_from_slice(body);
    bytes
}

fn fat(thin: &[u8]) -> Vec<u8> {
    let mut bytes = vec![0u8; 0x1000];
    bytes[..4].copy_from_slice(&0xcafe_babeu32.to_be_bytes());
    bytes[4..8].copy_from_slice(&1u32.to_be_bytes());
    bytes[8..12].copy_from_slice(&0x0100_000cu32.to_be_bytes());
    bytes[16..20].copy_from_slice(&0x1000u32.to_be_bytes());
    bytes[20..24].copy_from_slice(&(thin.len() as u32).to_be_bytes());
    bytes[24..28].copy_from_slice(&12u32.to_be_bytes());
    bytes.extend_from_slice(thin);
    bytes
}

const PLIST: &str = r#"<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleExecutable</key><string>pluxy-app</string>
<key>CFBundleIdentifier</key><string>dev.pluxy.desktop</string>
<key>CFBundleName</key><string>pluxy</string>
</dict></plist>
"#;

fn tree(root: &std::path::Path, files: &[(&str, &[u8])]) {
    let _ = fs::remove_dir_all(root);
    for (name, bytes) in files {
        let path = root.join(name);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        fs::write(path, bytes).unwrap();
    }
}

fn validate_alone(f: &Fixture, artifacts: &[&std::path::Path]) -> Result<(), String> {
    let mut inputs = f.inputs.clone();
    inputs.artifacts = artifacts.iter().map(|p| p.to_path_buf()).collect();
    validate(&inputs)
}

fn expect_on(
    wrong: &mut Vec<String>,
    case: &str,
    result: Result<(), String>,
    reason: Option<&str>,
) {
    match (result, reason) {
        (Ok(()), None) => {}
        (Err(error), Some(reason)) if error.contains(reason) => {}
        (got, want) => wrong.push(format!("{case}: expected {want:?}, got {got:?}")),
    }
}

#[test]
fn release_config_checks_windows_and_macos_forms() {
    let f = Fixture::new();
    if cfg!(feature = "artifact-test-trust") || cfg!(feature = "native-test") {
        return;
    }
    let receipt = env!("PLUXY_BUILD_RECEIPT").as_bytes();
    let mut wrong = Vec::new();

    let exe = f.dir.join("pluxy-app.exe");
    fs::write(&exe, pe(receipt)).unwrap();
    expect_on(
        &mut wrong,
        "a PE app executable",
        validate_alone(&f, &[&exe]),
        None,
    );
    let mut marked = receipt.to_vec();
    marked.extend_from_slice(b"PLUXY_TEST_BUILD_DO_NOT_RELEASE");
    fs::write(&exe, pe(&marked)).unwrap();
    expect_on(
        &mut wrong,
        "a PE executable with the test marker",
        validate_alone(&f, &[&exe]),
        Some("test build marker/identity"),
    );
    let mut fabricated = b"MZ".to_vec();
    fabricated.extend_from_slice(receipt);
    fs::write(&exe, fabricated).unwrap();
    expect_on(
        &mut wrong,
        "an MZ signature alone with the receipt",
        validate_alone(&f, &[&exe]),
        Some("cannot be checked"),
    );

    let bin = f.dir.join("pluxy-app-macos");
    for (case, bytes) in [
        ("a thin Mach-O", macho(receipt)),
        ("a universal Mach-O", fat(&macho(receipt))),
    ] {
        fs::write(&bin, bytes).unwrap();
        expect_on(&mut wrong, case, validate_alone(&f, &[&bin]), None);
    }
    let mut header = macho(receipt);
    header.truncate(8);
    header.extend_from_slice(receipt);
    fs::write(&bin, header).unwrap();
    expect_on(
        &mut wrong,
        "a Mach-O magic alone with the receipt",
        validate_alone(&f, &[&bin]),
        Some("cannot be checked"),
    );

    let folder = f.dir.join("pluxy");
    let clean_exe = pe(receipt);
    tree(&folder, &[("pluxy-app.exe", &clean_exe)]);
    expect_on(
        &mut wrong,
        "a clean folder bundle",
        validate_alone(&f, &[&folder]),
        None,
    );
    let marked_exe = pe(&marked);
    tree(&folder, &[("pluxy-app.exe", &marked_exe)]);
    expect_on(
        &mut wrong,
        "a folder bundle holding a test-marked exe",
        validate_alone(&f, &[&folder]),
        Some("pluxy-app.exe: test build marker/identity"),
    );
    let stale = pe(b"stale");
    tree(
        &folder,
        &[("pluxy-app.exe", &stale), ("other.dll", &clean_exe)],
    );
    expect_on(
        &mut wrong,
        "a folder bundle whose exe lacks the receipt",
        validate_alone(&f, &[&folder]),
        Some("matching build receipt"),
    );
    let elf_app = elf(receipt);
    tree(&folder, &[("pluxy-app.exe", &elf_app)]);
    expect_on(
        &mut wrong,
        "a folder bundle whose exe is not a PE file",
        validate_alone(&f, &[&folder]),
        Some("matching build receipt"),
    );
    tree(
        &folder,
        &[("pluxy-app.exe", &clean_exe), ("pluxy-app-test.exe", b"x")],
    );
    expect_on(
        &mut wrong,
        "a folder bundle with a test file name",
        validate_alone(&f, &[&folder]),
        Some("test file name in package"),
    );
    tree(
        &folder,
        &[
            ("bundled/alpha.tar.gz", b"\x1f\x8b\x08\x00"),
            ("bundled/beta.tar.gz", b"\x1f\x8b\x08\x00"),
            ("bundled/index.json", b"{}"),
            ("a/archive.tar.gz", b"\x1f\x8b\x08\x00"),
            ("pluxy.exe", b"core"),
            ("pluxy-app-test.exe", &clean_exe),
        ],
    );
    expect_on(
        &mut wrong,
        "a folder bundle holding a test program and archives",
        validate_alone(&f, &[&folder]),
        Some("pluxy!pluxy-app-test.exe: test file name in package"),
    );
    tree(&folder, &[("pluxy-app.exe", &clean_exe)]);
    expect_on(
        &mut wrong,
        "the clean folder bundle again",
        validate_alone(&f, &[&folder]),
        None,
    );

    let bundle = f.dir.join("pluxy.app");
    let clean_bin = macho(receipt);
    let clean = |bundle: &std::path::Path| {
        tree(
            bundle,
            &[
                ("Contents/Info.plist", PLIST.as_bytes()),
                ("Contents/MacOS/pluxy-app", &clean_bin),
                ("Contents/Resources/icon.icns", b"icon"),
            ],
        )
    };
    clean(&bundle);
    expect_on(
        &mut wrong,
        "a clean app bundle",
        validate_alone(&f, &[&bundle]),
        None,
    );
    let test_plist = PLIST.replace("dev.pluxy.desktop<", "dev.pluxy.desktop.test<");
    tree(
        &bundle,
        &[
            ("Contents/Info.plist", test_plist.as_bytes()),
            ("Contents/MacOS/pluxy-app", &clean_bin),
        ],
    );
    expect_on(
        &mut wrong,
        "an app bundle whose Info.plist names the test identifier",
        validate_alone(&f, &[&bundle]),
        Some("Info.plist: test build marker/identity"),
    );
    let marked_bin = macho(&marked);
    tree(
        &bundle,
        &[
            ("Contents/Info.plist", PLIST.as_bytes()),
            ("Contents/MacOS/pluxy-app", &marked_bin),
        ],
    );
    expect_on(
        &mut wrong,
        "an app bundle holding a test-marked program",
        validate_alone(&f, &[&bundle]),
        Some("test build marker/identity"),
    );
    tree(
        &bundle,
        &[
            ("Contents/Info.plist", PLIST.as_bytes()),
            ("Contents/MacOS/pluxy-app", &stale),
            ("Contents/Frameworks/other", &clean_bin),
        ],
    );
    expect_on(
        &mut wrong,
        "an app bundle whose program lacks the receipt",
        validate_alone(&f, &[&bundle]),
        Some("matching build receipt"),
    );
    let gz = gzip_bytes();
    tree(
        &bundle,
        &[
            ("Contents/Info.plist", PLIST.as_bytes()),
            ("Contents/MacOS/pluxy-app", &clean_bin),
            ("Contents/Resources/payload.gz", &gz),
        ],
    );
    expect_on(
        &mut wrong,
        "an app bundle holding an archive",
        validate_alone(&f, &[&bundle]),
        Some("cannot be checked"),
    );
    clean(&bundle);
    expect_on(
        &mut wrong,
        "the clean app bundle beside the clean folder bundle",
        validate_alone(&f, &[&bundle, &folder]),
        None,
    );
    let other = f.dir.join("other");
    tree(&other, &[("pluxy-app", &clean_bin)]);
    expect_on(
        &mut wrong,
        "a folder without pluxy-app.exe",
        validate_alone(&f, &[&other]),
        Some("matching build receipt"),
    );
    let tarball = f.dir.join("pluxy.app.tar.gz");
    fs::write(&tarball, &gz).unwrap();
    expect_on(
        &mut wrong,
        "an app bundle archive",
        validate_alone(&f, &[&tarball]),
        Some("cannot be checked"),
    );
    assert!(wrong.is_empty(), "{wrong:#?}");
}

fn gzip_bytes() -> Vec<u8> {
    b"\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03".to_vec()
}

fn fat_with(entries: &[(u32, u32, u32)], data: &[u8]) -> Vec<u8> {
    let mut bytes = vec![0u8; 0x1000];
    bytes[..4].copy_from_slice(&0xcafe_babeu32.to_be_bytes());
    bytes[4..8].copy_from_slice(&(entries.len() as u32).to_be_bytes());
    for (i, (cpu, offset, size)) in entries.iter().enumerate() {
        let at = 8 + 20 * i;
        bytes[at..at + 4].copy_from_slice(&cpu.to_be_bytes());
        bytes[at + 8..at + 12].copy_from_slice(&offset.to_be_bytes());
        bytes[at + 12..at + 16].copy_from_slice(&size.to_be_bytes());
        bytes[at + 16..at + 20].copy_from_slice(&12u32.to_be_bytes());
    }
    bytes.extend_from_slice(data);
    bytes
}

#[test]
fn release_config_checks_executable_headers() {
    let f = Fixture::new();
    if cfg!(feature = "artifact-test-trust") || cfg!(feature = "native-test") {
        return;
    }
    let receipt = env!("PLUXY_BUILD_RECEIPT").as_bytes();
    let mut wrong = Vec::new();
    let file = f.dir.join("pluxy-app-headers");
    let mut case = |what: &str, bytes: Vec<u8>, ok: bool| {
        fs::write(&file, bytes).unwrap();
        expect_on(
            &mut wrong,
            what,
            validate_alone(&f, &[&file]),
            if ok { None } else { Some("cannot be checked") },
        );
    };
    let thin = macho(receipt);
    let size = thin.len() as u32;
    case(
        "a universal file",
        fat_with(&[(0x0100_000c, 0x1000, size)], &thin),
        true,
    );
    case(
        "a part starting inside the universal header",
        fat_with(&[(0x0100_000c, 8, size)], &thin),
        false,
    );
    case(
        "two parts at the same place",
        fat_with(
            &[(0x0100_000c, 0x1000, size), (0x0100_0007, 0x1000, size)],
            &thin,
        ),
        false,
    );
    case(
        "a part that is not a Mach-O file",
        fat_with(
            &[(0x0100_000c, 0x1000, pe(receipt).len() as u32)],
            &pe(receipt),
        ),
        false,
    );
    case(
        "a part of another CPU type than its entry names",
        fat_with(&[(0x0100_0007, 0x1000, size)], &thin),
        false,
    );
    case(
        "a part too short for its load commands",
        fat_with(&[(0x0100_000c, 0x1000, 40)], &thin),
        false,
    );
    case("a thin file", thin.clone(), true);
    let mut short = thin.clone();
    short[16..20].copy_from_slice(&4u32.to_le_bytes());
    case("load commands shorter than 8 bytes each", short, false);
    case("a PE image", pe(receipt), true);
    let mut inside = pe(receipt);
    let header: Vec<u8> = inside[0x80..0x80 + 26].to_vec();
    inside[0x08..0x08 + 26].copy_from_slice(&header);
    inside[0x3c..0x40].copy_from_slice(&8u32.to_le_bytes());
    case("a PE header inside the MZ header", inside, false);
    let mut small = pe(receipt);
    small[0x94..0x96].copy_from_slice(&2u16.to_le_bytes());
    case("an optional header too short for its fields", small, false);
    assert!(wrong.is_empty(), "{wrong:#?}");
}

#[test]
fn release_config_checks_app_bundle_info_plist() {
    let f = Fixture::new();
    if cfg!(feature = "artifact-test-trust") || cfg!(feature = "native-test") {
        return;
    }
    let program = macho(env!("PLUXY_BUILD_RECEIPT").as_bytes());
    let bundle = f.dir.join("pluxy.app");
    let mut wrong = Vec::new();
    let mut case = |what: &str, plist: Option<&[u8]>, reason: Option<&str>| {
        let mut files: Vec<(&str, &[u8])> = vec![("Contents/MacOS/pluxy-app", &program)];
        if let Some(plist) = plist {
            files.push(("Contents/Info.plist", plist));
        }
        tree(&bundle, &files);
        expect_on(&mut wrong, what, validate_alone(&f, &[&bundle]), reason);
    };
    case("the clean bundle", Some(PLIST.as_bytes()), None);
    case("no Info.plist", None, Some("Contents/Info.plist: missing"));
    case(
        "an Info.plist that is not a property list",
        Some(b"not a property list"),
        Some("Info.plist: not a property list"),
    );
    let entity = PLIST.replace(
        "<string>dev.pluxy.desktop</string>",
        "<string>dev.pluxy.desktop&#46;test</string>",
    );
    case(
        "the test identifier behind an XML entity",
        Some(entity.as_bytes()),
        Some("Info.plist: test build marker/identity"),
    );
    let other = PLIST.replace("dev.pluxy.desktop<", "dev.pluxy.other<");
    case(
        "another identifier",
        Some(other.as_bytes()),
        Some("CFBundleIdentifier is not dev.pluxy.desktop"),
    );
    let exe = PLIST.replace("<string>pluxy-app</string>", "<string>pluxy-other</string>");
    case(
        "another executable",
        Some(exe.as_bytes()),
        Some("CFBundleExecutable is not pluxy-app"),
    );
    let mut dict = plist::Dictionary::new();
    dict.insert("CFBundleExecutable".into(), "pluxy-app".into());
    dict.insert("CFBundleIdentifier".into(), "dev.pluxy.desktop".into());
    dict.insert("CFBundleName".into(), "pluxy Test \u{2713}".into());
    let mut binary = Vec::new();
    plist::Value::Dictionary(dict)
        .to_writer_binary(&mut binary)
        .unwrap();
    case(
        "a binary Info.plist naming the test product in UTF-16",
        Some(&binary),
        Some("Info.plist: test build marker/identity"),
    );
    case("the clean bundle again", Some(PLIST.as_bytes()), None);
    assert!(wrong.is_empty(), "{wrong:#?}");
}

fn minisign_public_key(public: &[u8; 32]) -> String {
    use base64::Engine;
    let mut key_id = [0u8; 8];
    getrandom::fill(&mut key_id).unwrap();
    let mut id_rev = key_id;
    id_rev.reverse();
    let id = pluxy_app::artifact::hex(&id_rev).to_ascii_uppercase();
    let mut raw = Vec::with_capacity(42);
    raw.extend_from_slice(b"Ed");
    raw.extend_from_slice(&key_id);
    raw.extend_from_slice(public);
    let blob = base64::engine::general_purpose::STANDARD.encode(raw);
    let text = format!("untrusted comment: minisign public key: {id}\n{blob}\n");
    base64::engine::general_purpose::STANDARD.encode(text)
}

#[test]
fn release_config_accepts_production_updater_key_and_refuses_bad_ones() {
    let f = Fixture::new();
    if cfg!(feature = "artifact-test-trust") || cfg!(feature = "native-test") {
        return;
    }
    let mut seed = [0u8; 32];
    getrandom::fill(&mut seed).unwrap();
    let public = ed25519_dalek::SigningKey::from_bytes(&seed).verifying_key();
    let key = minisign_public_key(public.as_bytes());
    getrandom::fill(&mut seed).unwrap();
    let other_public = ed25519_dalek::SigningKey::from_bytes(&seed).verifying_key();
    let other_key = minisign_public_key(other_public.as_bytes());

    let prod_trust = serde_json::to_vec(
        &json!({"roots": [], "updater": {"kind": "production", "public_key": key}}),
    )
    .unwrap();
    let other_prod_trust = serde_json::to_vec(
        &json!({"roots": [], "updater": {"kind": "production", "public_key": other_key}}),
    )
    .unwrap();
    let empty_trust = br#"{"roots":[],"updater":null}"#;
    let receipt = env!("PLUXY_BUILD_RECEIPT").as_bytes();
    let mut app_body = receipt.to_vec();
    app_body.resize(65530, 0);
    app_body.extend_from_slice(&prod_trust);

    let reset = || {
        f.clean();
        fs::write(&f.inputs.compiled_trust, &prod_trust).unwrap();
        fs::write(&f.inputs.packaged_trust, &prod_trust).unwrap();
        fs::write(f.inputs.bundled_trust.join("production.json"), &prod_trust).unwrap();
        fs::write(&f.inputs.artifacts[0], elf(&app_body)).unwrap();
    };
    reset();
    validate_with_trust(&f.inputs, &prod_trust).unwrap();

    let mut wrong = Vec::new();
    f.clean();
    fs::write(&f.inputs.packaged_trust, &prod_trust).unwrap();
    expect_on(
        &mut wrong,
        "compiled null with packaged holding a key",
        validate(&f.inputs),
        Some("differs from compiled trust"),
    );
    f.clean();
    fs::write(f.inputs.bundled_trust.join("production.json"), &prod_trust).unwrap();
    expect_on(
        &mut wrong,
        "compiled null with bundled holding a key",
        validate(&f.inputs),
        Some("differs from compiled trust"),
    );
    f.clean();
    fs::write(&f.inputs.compiled_trust, &prod_trust).unwrap();
    expect_on(
        &mut wrong,
        "compiled null with compiled snapshot holding a key",
        validate(&f.inputs),
        Some("differs from compiled trust"),
    );
    f.clean();
    fs::write(
        &f.inputs.compiled_trust,
        br#"{ "roots": [], "updater": null }"#,
    )
    .unwrap();
    expect_on(
        &mut wrong,
        "compiled trust byte mismatch",
        validate(&f.inputs),
        Some("compiled trust snapshot mismatch"),
    );
    reset();

    for (case, bytes) in [
        ("different production updater key", &other_prod_trust[..]),
        ("empty updater when key is compiled", &empty_trust[..]),
    ] {
        for path in [&f.inputs.compiled_trust, &f.inputs.packaged_trust] {
            fs::write(path, bytes).unwrap();
            expect_on(
                &mut wrong,
                case,
                validate_with_trust(&f.inputs, &prod_trust),
                Some("differs from compiled trust"),
            );
            reset();
        }
        fs::write(f.inputs.bundled_trust.join("production.json"), bytes).unwrap();
        expect_on(
            &mut wrong,
            case,
            validate_with_trust(&f.inputs, &prod_trust),
            Some("differs from compiled trust"),
        );
        reset();
    }

    let mut eof_body = receipt.to_vec();
    eof_body.resize(65530, 0);
    eof_body.push(b'"');
    eof_body.extend_from_slice(key.as_bytes());
    fs::write(&f.inputs.artifacts[0], elf(&eof_body)).unwrap();
    expect_on(
        &mut wrong,
        "allowed key at EOF",
        validate_with_trust(&f.inputs, &prod_trust),
        None,
    );
    reset();

    let mut extended_body = receipt.to_vec();
    extended_body.resize(65530, 0);
    extended_body.extend_from_slice(key.as_bytes());
    extended_body.extend_from_slice(b"AAAA");
    fs::write(&f.inputs.artifacts[0], elf(&extended_body)).unwrap();
    expect_on(
        &mut wrong,
        "allowed key followed by AAAA",
        validate_with_trust(&f.inputs, &prod_trust),
        Some("updater key or signature"),
    );
    reset();

    let folder = f.dir.join("pluxy");
    let exe = pe(&app_body);
    tree(
        &folder,
        &[
            ("pluxy-app.exe", &exe),
            ("trust/app-package-trust.json", &prod_trust),
        ],
    );
    let mut folder_inputs = f.inputs.clone();
    folder_inputs.artifacts = vec![folder.clone()];
    validate_with_trust(&folder_inputs, &prod_trust).unwrap();

    let mut other_body = receipt.to_vec();
    other_body.resize(65530, 0);
    other_body.extend_from_slice(other_key.as_bytes());
    fs::write(&f.inputs.artifacts[0], elf(&other_body)).unwrap();
    expect_on(
        &mut wrong,
        "a different minisign key in the executable",
        validate_with_trust(&f.inputs, &prod_trust),
        Some("updater key or signature"),
    );
    reset();

    let escaped_other = format!(
        r#"{{"roots":[],"updater":{{"kind":"production","public_key":"\u0064{}"}}}}"#,
        other_key.strip_prefix('d').unwrap()
    );
    tree(
        &folder,
        &[
            ("pluxy-app.exe", &exe),
            ("trust/other.json", escaped_other.as_bytes()),
        ],
    );
    expect_on(
        &mut wrong,
        "an escaped different minisign key in a bundle trust JSON",
        validate_with_trust(&folder_inputs, &prod_trust),
        Some("updater key or signature"),
    );

    let test_updater =
        serde_json::to_vec(&json!({"roots": [], "updater": {"kind": "test", "public_key": key}}))
            .unwrap();
    let garbage_updater = serde_json::to_vec(
        &json!({"roots": [], "updater": {"kind": "production", "public_key": "garbage"}}),
    )
    .unwrap();
    let prod_root = serde_json::to_vec(&json!({
        "roots": [{
            "kind": "production",
            "publisher": "pluxy",
            "source": "https://example.invalid/index.json",
            "key_id": "prod",
            "public_key": pluxy_app::artifact::hex(public.as_bytes())
        }],
        "updater": null
    }))
    .unwrap();
    for (case, bytes, reason) in [
        ("test updater kind", &test_updater, "test root"),
        (
            "garbage production updater key",
            &garbage_updater,
            pluxy_app::trust::INVALID_PRODUCTION_TRUST,
        ),
        (
            "non-empty production roots",
            &prod_root,
            pluxy_app::trust::INVALID_PRODUCTION_TRUST,
        ),
    ] {
        for path in [&f.inputs.compiled_trust, &f.inputs.packaged_trust] {
            fs::write(path, bytes).unwrap();
            expect_on(
                &mut wrong,
                case,
                validate_with_trust(&f.inputs, &prod_trust),
                Some(reason),
            );
            reset();
        }
    }
    fs::write(
        f.inputs.bundled_trust.join("production.json"),
        &test_updater,
    )
    .unwrap();
    expect_on(
        &mut wrong,
        "bundled trust with test updater kind",
        validate_with_trust(&f.inputs, &prod_trust),
        Some("test root"),
    );
    reset();

    f.config(|v| v["plugins"] = json!({"updater": {"pubkey": key}}));
    expect_on(
        &mut wrong,
        "plugins.updater still refused with production updater key",
        validate_with_trust(&f.inputs, &prod_trust),
        Some(pluxy_app::release_config::UPDATER_PLUGIN_MUST_BE_EMPTY),
    );
    reset();

    f.config(|v| v["bundle"]["createUpdaterArtifacts"] = json!(true));
    expect_on(
        &mut wrong,
        "bundle.createUpdaterArtifacts still refused with production updater key",
        validate_with_trust(&f.inputs, &prod_trust),
        Some(pluxy_app::release_config::UPDATER_ARTIFACTS_MUST_BE_OFF),
    );
    reset();
    validate_with_trust(&f.inputs, &prod_trust).unwrap();
    assert!(wrong.is_empty(), "{wrong:#?}");
}
