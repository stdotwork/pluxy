use crate::trust::{parse_production_trust, read_bounded, COMPILED_TEST_TRUST, PRODUCTION_TRUST};
use serde_json::Value;
use std::io::{Read, Seek, SeekFrom};
use std::{
    fs,
    path::{Path, PathBuf},
};

pub const UPDATER_PLUGIN_MUST_BE_EMPTY: &str =
    "the release configuration takes no updater settings: plugins.updater must be empty";
pub const UPDATER_ARTIFACTS_MUST_BE_OFF: &str =
    "the release configuration builds no updater artifacts: bundle.createUpdaterArtifacts must be false";

#[derive(Clone)]
pub struct ReleaseInputs {
    pub tauri_config: PathBuf,
    pub compiled_trust: PathBuf,
    pub packaged_trust: PathBuf,
    pub features: PathBuf,
    pub bundled_trust: PathBuf,
    pub artifacts: Vec<PathBuf>,
}
pub fn validate(inputs: &ReleaseInputs) -> Result<(), String> {
    validate_with_trust(inputs, PRODUCTION_TRUST.as_bytes())
}

pub fn validate_with_trust(inputs: &ReleaseInputs, compiled_trust: &[u8]) -> Result<(), String> {
    if COMPILED_TEST_TRUST || cfg!(feature = "native-test") {
        return Err("release validator was compiled with a test feature".into());
    }
    let compiled = parse_production_trust(compiled_trust)?;
    let expected_updater = compiled.updater.as_ref().map(|u| u.public_key.as_bytes());
    if inputs.artifacts.is_empty() {
        return Err("release validation requires every artifact output path".into());
    }
    for path in [
        &inputs.tauri_config,
        &inputs.compiled_trust,
        &inputs.packaged_trust,
        &inputs.features,
    ] {
        reject_test_path(path)?;
    }
    for path in &inputs.artifacts {
        reject_test_path(path)?;
    }
    let config = json_file(&inputs.tauri_config)?;
    let _: tauri::Config = serde_json::from_slice(&read_bounded(&inputs.tauri_config)?)
        .map_err(|_| "invalid final Tauri configuration")?;
    if config.get("identifier").and_then(Value::as_str) != Some(RELEASE_IDENTIFIER)
        || config.get("productName").and_then(Value::as_str) != Some("pluxy")
    {
        return Err("release identifier/product must be dev.pluxy.desktop/pluxy".into());
    }
    if let Some(updater) = config.pointer("/plugins/updater") {
        if updater != &Value::Null && updater != &serde_json::json!({}) {
            return Err(UPDATER_PLUGIN_MUST_BE_EMPTY.into());
        }
    }
    if config
        .pointer("/bundle/createUpdaterArtifacts")
        .is_some_and(|v| v != &Value::Bool(false))
    {
        return Err(UPDATER_ARTIFACTS_MUST_BE_OFF.into());
    }
    reject_test(&config)?;
    if let Some(name) = config.get("mainBinaryName").and_then(Value::as_str) {
        reject_test_path(Path::new(name))?;
    }
    if let Some(resources) = config.pointer("/bundle/resources") {
        let names: Vec<&str> = if let Some(a) = resources.as_array() {
            a.iter()
                .map(|v| v.as_str().ok_or("resource path must be a string"))
                .collect::<Result<_, _>>()?
        } else if let Some(o) = resources.as_object() {
            let (carried, trust): (Vec<_>, Vec<_>) = o
                .iter()
                .partition(|(_, to)| to.as_str().is_some_and(|to| CARRIED.contains(&to)));
            for (from, _) in carried {
                scan_carried(&Path::new(env!("CARGO_MANIFEST_DIR")).join(from))?;
            }
            trust.into_iter().map(|(from, _)| from.as_str()).collect()
        } else {
            return Err("invalid bundle resources".into());
        };
        for name in names {
            if name.contains(['*', '?', '[']) {
                return Err("release trust validation requires expanded resource paths".into());
            }
            let path = Path::new(env!("CARGO_MANIFEST_DIR")).join(name);
            scan_trust(&path, expected_updater)?;
        }
    }
    check_release_trust(&read_bounded(&inputs.compiled_trust)?, expected_updater)?;
    check_release_trust(&read_bounded(&inputs.packaged_trust)?, expected_updater)?;
    let features = json_file(&inputs.features)?;
    let features = features.as_array().ok_or("features must be a JSON array")?;
    for feature in features {
        let feature = feature.as_str().ok_or("feature must be a string")?;
        if feature.to_ascii_lowercase().contains("test")
            || feature == "local-build"
            || !feature
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b"_-".contains(&b))
        {
            return Err("test cargo feature in release".into());
        }
    }
    scan_trust(&inputs.bundled_trust, expected_updater)?;
    if config
        != serde_json::from_str::<Value>(include_str!(concat!(
            env!("OUT_DIR"),
            "/app-tauri-config.json"
        )))
        .unwrap()
    {
        return Err("Tauri config differs from compiled merged config".into());
    }
    if read_bounded(&inputs.compiled_trust)? != compiled_trust {
        return Err("compiled trust snapshot mismatch".into());
    }
    if features
        != serde_json::from_str::<Value>(include_str!(concat!(
            env!("OUT_DIR"),
            "/app-cargo-features.json"
        )))
        .unwrap()
        .as_array()
        .unwrap()
    {
        return Err("cargo feature snapshot mismatch".into());
    }
    let name = config
        .get("mainBinaryName")
        .and_then(Value::as_str)
        .unwrap_or("pluxy-app");
    for artifact in &inputs.artifacts {
        scan_artifact(artifact, name, expected_updater)?;
    }
    Ok(())
}
const RELEASE_IDENTIFIER: &str = "dev.pluxy.desktop";

fn json_file(path: &Path) -> Result<Value, String> {
    serde_json::from_slice(&read_bounded(path)?)
        .map_err(|_| format!("{}: invalid JSON release input", path.display()))
}
fn reject_test(v: &Value) -> Result<(), String> {
    match v {
        Value::String(s) => {
            let s = s.to_ascii_lowercase();
            if s.contains("private key")
                || s.contains("private_key")
                || s.contains("secret key")
                || s.contains("secret_key")
                || s.contains("pluxy test")
                || s.contains("dev.pluxy.desktop.test")
                || s.contains("test-trust")
                || s == "test"
            {
                return Err("test/private material in release config".into());
            }
        }
        Value::Array(a) => {
            for v in a {
                reject_test(v)?;
            }
        }
        Value::Object(o) => {
            for (key, value) in o {
                let k = key.to_ascii_lowercase().replace(['_', '-'], "");
                if k.contains("private")
                    || k.contains("secret")
                    || k.contains("test")
                    || k == "pubkey"
                    || k == "publickey"
                {
                    return Err("test/private/key input is not configured for release".into());
                }
                reject_test(value)?;
            }
        }
        _ => {}
    }
    Ok(())
}
fn reject_test_path(path: &Path) -> Result<(), String> {
    let name = path
        .file_name()
        .unwrap_or_default()
        .to_string_lossy()
        .to_ascii_lowercase();
    if name.contains("-test")
        || name.contains("pluxy test")
        || name.contains(".test")
        || name.contains("test-trust")
        || name.contains("private")
        || name.contains("secret")
    {
        return Err("test/private release input or artifact path".into());
    }
    Ok(())
}
fn check_release_trust(bytes: &[u8], expected_updater: Option<&[u8]>) -> Result<(), String> {
    let trust = parse_production_trust(bytes)?;
    if trust.updater.as_ref().map(|u| u.public_key.as_bytes()) != expected_updater {
        return Err("release trust updater key differs from compiled trust".into());
    }
    Ok(())
}

const CARRIED: [&str; 2] = ["core/bundled", "app-tools"];

fn scan_carried(path: &Path) -> Result<(), String> {
    let name = path.file_name().unwrap_or_default().to_string_lossy();
    if name.contains("-test") || name.contains(".test") {
        return Err("a test package in what the app carries".into());
    }
    let meta = fs::symlink_metadata(path).map_err(|e| e.to_string())?;
    if meta.is_dir() {
        for entry in fs::read_dir(path).map_err(|e| e.to_string())? {
            scan_carried(&entry.map_err(|e| e.to_string())?.path())?;
        }
        Ok(())
    } else if meta.is_file() {
        Ok(())
    } else {
        Err("the packages an app carries may be only files and folders".into())
    }
}

fn scan_trust(path: &Path, expected_updater: Option<&[u8]>) -> Result<(), String> {
    reject_test_path(path)?;
    let meta = fs::symlink_metadata(path).map_err(|e| e.to_string())?;
    if meta.is_dir() {
        for entry in fs::read_dir(path).map_err(|e| e.to_string())? {
            scan_trust(&entry.map_err(|e| e.to_string())?.path(), expected_updater)?;
        }
    } else if meta.is_file() && path.extension().is_some_and(|e| e == "json") {
        check_release_trust(&read_bounded(path)?, expected_updater)?;
    } else {
        return Err("bundled trust may contain only regular production trust JSON files".into());
    }
    Ok(())
}

const UPDATER_KEY_PREFIX: &[u8] = b"dW50cnVzdGVkIGNvbW1lbnQ6";

const FORBIDDEN: [(&[u8], &str); 4] = [
    (
        b"PLUXY_TEST_BUILD_DO_NOT_RELEASE",
        "test build marker/identity in artifact",
    ),
    (
        b"dev.pluxy.desktop.test",
        "test build marker/identity in artifact",
    ),
    (b"pluxy Test", "test build marker/identity in artifact"),
    (UPDATER_KEY_PREFIX, "updater key or signature in artifact"),
];

fn scan_artifact(
    path: &Path,
    name: &str,
    allowed_updater_key: Option<&[u8]>,
) -> Result<(), String> {
    let meta =
        fs::symlink_metadata(path).map_err(|e| format!("artifact missing/unreadable: {e}"))?;
    let what = path.display().to_string();
    let receipt = if meta.is_dir() {
        scan_bundle(path, name, &what, allowed_updater_key)?
    } else if meta.is_file() {
        let open = || fs::File::open(path).map_err(|e| format!("{what}: {e}"));
        match format(path)? {
            Format::Executable => scan_stream(open()?, &what, allowed_updater_key)?,
            Format::AppImage(offset) => {
                let app = Path::new("usr/bin").join(name);
                let inside = scan_appimage(path, offset, &app, allowed_updater_key)?;
                scan_stream(open()?, &what, allowed_updater_key)?;
                inside
            }
        }
    } else {
        return Err("artifact must be a regular file or a bundle folder".into());
    };
    if !receipt {
        return Err(format!(
            "{what}: lacks the matching build receipt; include the actual app executable"
        ));
    }
    Ok(())
}

enum Format {
    Executable,
    AppImage(u64),
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum Exec {
    Elf,
    Pe,
    MachO,
}

const HEAD: u64 = 512;

fn format(path: &Path) -> Result<Format, String> {
    let what = path.display();
    let mut file = fs::File::open(path).map_err(|e| format!("{what}: {e}"))?;
    let mut header = Vec::new();
    file.by_ref()
        .take(HEAD)
        .read_to_end(&mut header)
        .map_err(|e| format!("{what}: {e}"))?;
    let unsupported = || {
        format!("{what}: not an app executable (ELF, PE or Mach-O) or a type-2 AppImage, so it cannot be checked")
    };
    let len = file.metadata().map_err(|e| format!("{what}: {e}"))?.len();
    if matches!(
        executable(&mut file, &header, len),
        Some(Exec::Pe | Exec::MachO)
    ) {
        return Ok(Format::Executable);
    }
    if header.len() < 20 || header[..4] != *b"\x7fELF" || !matches!(header[5], 1 | 2) {
        return Err(unsupported());
    }
    let field = |at: usize, len: usize| -> Result<u64, String> {
        let bytes = header
            .get(at..at + len)
            .ok_or_else(|| format!("{what}: short ELF header"))?;
        let mut value = 0u64;
        for (i, b) in bytes.iter().enumerate() {
            let shift = if header[5] == 1 { i } else { len - 1 - i };
            value |= u64::from(*b) << (8 * shift);
        }
        Ok(value)
    };
    if header[8..10] != *b"AI" {
        return if well_formed_elf(&header, len) {
            Ok(Format::Executable)
        } else {
            Err(unsupported())
        };
    }
    if header[10] != 2 {
        return Err(format!(
            "{what}: AppImage type {} cannot be checked, only type 2",
            header[10]
        ));
    }
    let (shoff, shentsize, shnum) = match header[4] {
        1 => (field(0x20, 4)?, field(0x2e, 2)?, field(0x30, 2)?),
        2 => (field(0x28, 8)?, field(0x3a, 2)?, field(0x3c, 2)?),
        _ => return Err(format!("{what}: unknown ELF class")),
    };
    let offset = shentsize
        .checked_mul(shnum)
        .and_then(|n| n.checked_add(shoff))
        .ok_or_else(|| format!("{what}: ELF header out of range"))?;
    let mut superblock = [0; 48];
    file.seek(SeekFrom::Start(offset))
        .and_then(|_| file.read_exact(&mut superblock))
        .map_err(|_| format!("{what}: no squashfs image where its runtime ends"))?;
    if superblock[..4] != *b"hsqs" {
        return Err(format!("{what}: no squashfs image where its runtime ends"));
    }
    let inodes = u32::from_le_bytes(superblock[4..8].try_into().unwrap());
    if u64::from(inodes) > UNPACKED_ENTRIES_MAX {
        return Err(format!("{what}: too many entries to unpack ({inodes})"));
    }
    let used = u64::from_le_bytes(superblock[40..48].try_into().unwrap());
    let end = offset
        .checked_add(used)
        .filter(|end| *end <= len)
        .ok_or_else(|| format!("{what}: its squashfs image is cut short"))?;
    let mut tail = Vec::new();
    file.seek(SeekFrom::Start(end))
        .and_then(|_| file.by_ref().take(4096).read_to_end(&mut tail))
        .map_err(|e| format!("{what}: {e}"))?;
    if len - end >= 4096 || tail.iter().any(|b| *b != 0) {
        return Err(format!(
            "{what}: data after its squashfs image (only zero padding may follow it)"
        ));
    }
    Ok(Format::AppImage(offset))
}

fn well_formed_elf(header: &[u8], len: u64) -> bool {
    if header.len() < 20 || header[..4] != *b"\x7fELF" || !matches!(header[5], 1 | 2) {
        return false;
    }
    let field = |at: usize, size: usize| -> Option<u64> {
        let bytes = header.get(at..at + size)?;
        let mut value = 0u64;
        for (i, b) in bytes.iter().enumerate() {
            let shift = if header[5] == 1 { i } else { size - 1 - i };
            value |= u64::from(*b) << (8 * shift);
        }
        Some(value)
    };
    let (ehsize, phentsize, phoff, sizes) = match header[4] {
        1 => (52, 32, field(0x1c, 4), 0x28),
        2 => (64, 56, field(0x20, 8), 0x34),
        _ => return false,
    };
    let check = || -> Option<bool> {
        let (phoff, phnum) = (phoff?, field(sizes + 4, 2)?);
        Some(
            matches!(field(0x10, 2)?, 2 | 3)
                && field(0x12, 2)? != 0
                && field(sizes, 2)? == ehsize
                && field(sizes + 2, 2)? == phentsize
                && phnum >= 1
                && phoff >= ehsize
                && phoff
                    .checked_add(phentsize * phnum)
                    .is_some_and(|end| end <= len),
        )
    };
    check() == Some(true)
}

fn executable(file: &mut (impl Read + Seek), header: &[u8], len: u64) -> Option<Exec> {
    if well_formed_elf(header, len) {
        Some(Exec::Elf)
    } else if well_formed_pe(header, len) {
        Some(Exec::Pe)
    } else if well_formed_macho(file, header, len) {
        Some(Exec::MachO)
    } else {
        None
    }
}

fn well_formed_pe(header: &[u8], len: u64) -> bool {
    let u16_at = |at: usize| -> Option<u16> {
        let b = header.get(at..at.checked_add(2)?)?;
        Some(u16::from_le_bytes([b[0], b[1]]))
    };
    let check = || -> Option<bool> {
        if !header.starts_with(b"MZ") {
            return Some(false);
        }
        let pe = u32::from_le_bytes(header.get(0x3c..0x40)?.try_into().ok()?) as usize;
        if pe < 0x40 || header.get(pe..pe.checked_add(4)?)? != b"PE\0\0" {
            return Some(false);
        }
        let machine = u16_at(pe.checked_add(4)?)?;
        let sections = u16_at(pe.checked_add(6)?)?;
        let optional = usize::from(u16_at(pe.checked_add(20)?)?);
        let characteristics = u16_at(pe.checked_add(22)?)?;
        let magic = u16_at(pe.checked_add(24)?)?;
        let least = match magic {
            0x10b => 96,
            0x20b => 112,
            _ => return Some(false),
        };
        let end = pe.checked_add(24)?.checked_add(optional)?;
        Some(
            matches!(machine, 0x14c | 0x8664 | 0xaa64)
                && sections >= 1
                && characteristics & 0x0002 != 0
                && optional >= least
                && end as u64 <= len,
        )
    };
    check() == Some(true)
}

const MACHO_CPUS: [u32; 2] = [0x0100_0007, 0x0100_000c];

fn thin_macho(h: &[u8], room: u64) -> Option<u32> {
    let le = |at: usize| -> Option<u32> {
        Some(u32::from_le_bytes(h.get(at..at + 4)?.try_into().ok()?))
    };
    let (magic, cpu, kind, commands, size) = (le(0)?, le(4)?, le(12)?, le(16)?, le(20)?);
    (magic == 0xfeed_facf
        && MACHO_CPUS.contains(&cpu)
        && matches!(kind, 2 | 6 | 8)
        && commands >= 1
        && u64::from(size) >= 8 * u64::from(commands)
        && 32 + u64::from(size) <= room)
        .then_some(cpu)
}

fn well_formed_macho(file: &mut (impl Read + Seek), header: &[u8], len: u64) -> bool {
    let be = |at: usize| -> Option<u32> {
        Some(u32::from_be_bytes(header.get(at..at + 4)?.try_into().ok()?))
    };
    let mut check = || -> Option<bool> {
        if header.get(..4)? == 0xfeed_facfu32.to_le_bytes() {
            return Some(thin_macho(header, len).is_some());
        }
        if be(0)? != 0xcafe_babe {
            return Some(false);
        }
        let parts = be(4)? as usize;
        if !(1..=8).contains(&parts) {
            return Some(false);
        }
        let start = 8 + 20 * parts as u64;
        let mut slices = Vec::with_capacity(parts);
        for i in 0..parts {
            let at = 8 + 20 * i;
            let (cpu, offset, size) = (be(at)?, u64::from(be(at + 8)?), u64::from(be(at + 12)?));
            if offset < start || offset.checked_add(size)? > len {
                return Some(false);
            }
            slices.push((offset, size, cpu));
        }
        slices.sort_unstable();
        if slices.windows(2).any(|w| w[0].0 + w[0].1 > w[1].0) {
            return Some(false);
        }
        for (offset, size, cpu) in slices {
            let mut thin = [0u8; 32];
            file.seek(SeekFrom::Start(offset)).ok()?;
            file.read_exact(&mut thin).ok()?;
            if thin_macho(&thin, size) != Some(cpu) {
                return Some(false);
            }
        }
        Some(true)
    };
    check() == Some(true)
}

fn scan_bundle(
    path: &Path,
    name: &str,
    what: &str,
    allowed_updater_key: Option<&[u8]>,
) -> Result<bool, String> {
    let (app, kind) = if path.extension().is_some_and(|e| e == "app") {
        check_info_plist(path, name, what)?;
        (Path::new("Contents/MacOS").join(name), Exec::MachO)
    } else {
        let mut top: Vec<String> = fs::read_dir(path)
            .map_err(|e| format!("{what}: {e}"))?
            .map(|e| e.map(|e| e.file_name().to_string_lossy().into_owned()))
            .collect::<Result<_, _>>()
            .map_err(|e| format!("{what}: {e}"))?;
        top.sort();
        for n in top {
            let lower = n.to_ascii_lowercase();
            if lower.contains("pluxy") && lower.contains("test") {
                return Err(format!("{what}!{n}: test file name in package"));
            }
        }
        (PathBuf::from(format!("{name}.exe")), Exec::Pe)
    };
    let mut budget = Budget::default();
    let mut receipt = false;
    scan_tree(
        path,
        path,
        (&app, kind),
        what,
        0,
        &mut budget,
        &mut receipt,
        allowed_updater_key,
    )?;
    Ok(receipt)
}

fn check_info_plist(bundle: &Path, name: &str, what: &str) -> Result<(), String> {
    let path = bundle.join("Contents").join("Info.plist");
    let what = format!("{what}!Contents/Info.plist");
    let meta = fs::symlink_metadata(&path).map_err(|_| format!("{what}: missing"))?;
    if !meta.is_file() {
        return Err(format!("{what}: not a regular file"));
    }
    if meta.len() > JSON_MAX {
        return Err(format!("{what}: too large to check"));
    }
    let bytes = fs::read(&path).map_err(|e| format!("{what}: {e}"))?;
    let value = plist::Value::from_reader(std::io::Cursor::new(bytes))
        .map_err(|_| format!("{what}: not a property list"))?;
    fn marked(v: &plist::Value) -> Option<&'static str> {
        let hit = |b: &[u8]| {
            FORBIDDEN
                .iter()
                .find(|(m, _)| b.windows(m.len()).any(|w| w == *m))
                .map(|(_, why)| *why)
        };
        match v {
            plist::Value::String(s) => hit(s.as_bytes()),
            plist::Value::Data(d) => hit(d),
            plist::Value::Array(a) => a.iter().find_map(marked),
            plist::Value::Dictionary(d) => d
                .iter()
                .find_map(|(k, v)| hit(k.as_bytes()).or_else(|| marked(v))),
            _ => None,
        }
    }
    if let Some(why) = marked(&value) {
        return Err(format!("{what}: {why}"));
    }
    let dict = value
        .as_dictionary()
        .ok_or_else(|| format!("{what}: not a dictionary"))?;
    let string = |key: &str| dict.get(key).and_then(plist::Value::as_string);
    if string("CFBundleIdentifier") != Some(RELEASE_IDENTIFIER) {
        return Err(format!(
            "{what}: CFBundleIdentifier is not {RELEASE_IDENTIFIER}"
        ));
    }
    if string("CFBundleExecutable") != Some(name) {
        return Err(format!("{what}: CFBundleExecutable is not {name}"));
    }
    Ok(())
}

fn scan_stream(
    mut reader: impl Read,
    what: &str,
    allowed_updater_key: Option<&[u8]>,
) -> Result<bool, String> {
    let receipt = env!("PLUXY_BUILD_RECEIPT").as_bytes();
    let forbidden: Vec<&[u8]> = FORBIDDEN.iter().map(|(m, _)| *m).collect();
    let max_match = FORBIDDEN
        .iter()
        .map(|(m, _)| m.len())
        .chain([receipt.len()])
        .chain(allowed_updater_key.map(|k| k.len() + 1))
        .max()
        .unwrap();
    let overlap = max_match - 1;
    let mut buffer = vec![0; (64 * 1024).max(max_match) + overlap];
    let mut kept = 0;
    let mut found = false;
    loop {
        let n = reader
            .read(&mut buffer[kept..])
            .map_err(|e| format!("{what}: {e}"))?;
        let eof = n == 0;
        let window = &buffer[..kept + n];
        if !window.is_empty() {
            let check_end = if eof {
                window.len()
            } else {
                window.len().saturating_sub(overlap)
            };
            if let Some(i) = first_forbidden(window, check_end, &forbidden, allowed_updater_key) {
                return Err(format!("{what}: {}", FORBIDDEN[i].1));
            }
            found = found || first_of(window, &[receipt]).is_some();
        }
        if eof {
            break;
        }
        kept = overlap.min(window.len());
        let end = window.len();
        buffer.copy_within(end - kept..end, 0);
    }
    Ok(found)
}

fn is_base64_byte(b: u8) -> bool {
    b.is_ascii_alphanumeric() || matches!(b, b'+' | b'/' | b'=')
}

fn first_forbidden(
    hay: &[u8],
    limit: usize,
    needles: &[&[u8]],
    allowed_updater_key: Option<&[u8]>,
) -> Option<usize> {
    let mut starts = [false; 256];
    for needle in needles {
        starts[needle[0] as usize] = true;
    }
    for (i, b) in hay[..limit].iter().enumerate() {
        if starts[*b as usize] {
            if let Some(k) = needles.iter().position(|n| hay[i..].starts_with(n)) {
                if needles[k] == UPDATER_KEY_PREFIX
                    && allowed_updater_key.is_some_and(|key| {
                        hay[i..].starts_with(key)
                            && !hay
                                .get(i + key.len())
                                .is_some_and(|next| is_base64_byte(*next))
                    })
                {
                    continue;
                }
                return Some(k);
            }
        }
    }
    None
}

fn first_of(hay: &[u8], needles: &[&[u8]]) -> Option<usize> {
    let mut starts = [false; 256];
    for needle in needles {
        starts[needle[0] as usize] = true;
    }
    for (i, b) in hay.iter().enumerate() {
        if starts[*b as usize] {
            if let Some(k) = needles.iter().position(|n| hay[i..].starts_with(n)) {
                return Some(k);
            }
        }
    }
    None
}

const UNPACKED_BYTES_MAX: u64 = 2 << 30;
const UNPACKED_ENTRIES_MAX: u64 = 100_000;
const UNPACKED_DEPTH_MAX: usize = 32;
const UNPACK_SECONDS: u64 = 600;
const JSON_MAX: u64 = 1 << 20;
const LISTING_MAX: u64 = 64 << 20;
const OUTPUT_MAX: u64 = 1 << 20;

fn scan_appimage(
    path: &Path,
    offset: u64,
    app: &Path,
    allowed_updater_key: Option<&[u8]>,
) -> Result<bool, String> {
    let what = path.display().to_string();
    let mut random = [0; 12];
    getrandom::fill(&mut random).map_err(|e| e.to_string())?;
    let dir = std::env::temp_dir().join(format!(
        "pluxy-release-scan-{}",
        crate::artifact::hex(&random)
    ));
    #[cfg_attr(not(unix), allow(unused_mut))]
    let mut builder = fs::DirBuilder::new();
    #[cfg(unix)]
    std::os::unix::fs::DirBuilderExt::mode(&mut builder, 0o700);
    builder
        .create(&dir)
        .map_err(|e| format!("{}: {e}", dir.display()))?;
    let result = unpack_and_scan(path, offset, app, &dir, &what, allowed_updater_key);
    let removed = remove_unpacked(&dir)
        .map_err(|e| format!("{what}: could not remove {}: {e}", dir.display()));
    match (result, removed) {
        (Ok(receipt), Ok(())) => Ok(receipt),
        (Err(e), Ok(())) | (Ok(_), Err(e)) => Err(e),
        (Err(e), Err(r)) => Err(format!("{e}; {r}")),
    }
}

fn remove_unpacked(dir: &Path) -> std::io::Result<()> {
    let mut folders = vec![dir.to_path_buf()];
    while let Some(folder) = folders.pop() {
        #[cfg(unix)]
        fs::set_permissions(&folder, std::os::unix::fs::PermissionsExt::from_mode(0o700))?;
        for entry in fs::read_dir(&folder)? {
            let entry = entry?;
            if entry.file_type()?.is_dir() {
                folders.push(entry.path());
            }
        }
    }
    fs::remove_dir_all(dir)
}

fn unpack_and_scan(
    path: &Path,
    offset: u64,
    app: &Path,
    dir: &Path,
    what: &str,
    allowed_updater_key: Option<&[u8]>,
) -> Result<bool, String> {
    let offset = offset.to_string();
    let errors = dir.join("errors");
    let listing = dir.join("listing");
    run_bounded(
        std::process::Command::new("unsquashfs")
            .args(["-lls", "-offset", &offset])
            .arg(path),
        (&listing, LISTING_MAX),
        &errors,
        what,
    )?;
    let mut bytes = Vec::new();
    fs::File::open(&listing)
        .and_then(|f| f.take(LISTING_MAX + 1).read_to_end(&mut bytes))
        .map_err(|e| format!("{what}: {e}"))?;
    if bytes.len() as u64 > LISTING_MAX {
        return Err(format!(
            "{what}: unsquashfs listed more than {LISTING_MAX} bytes"
        ));
    }
    let listing = bytes;
    check_listing(&String::from_utf8_lossy(&listing), what)?;
    let root = dir.join("root");
    run_bounded(
        std::process::Command::new("unsquashfs")
            .args(["-no-progress", "-no-xattrs", "-offset", &offset, "-dest"])
            .arg(&root)
            .arg(path),
        (&dir.join("output"), OUTPUT_MAX),
        &errors,
        what,
    )?;
    let mut budget = Budget::default();
    let mut receipt = false;
    scan_tree(
        &root,
        &root,
        (app, Exec::Elf),
        what,
        0,
        &mut budget,
        &mut receipt,
        allowed_updater_key,
    )?;
    Ok(receipt)
}

fn run_bounded(
    command: &mut std::process::Command,
    (out, out_max): (&Path, u64),
    errors: &Path,
    what: &str,
) -> Result<(), String> {
    let over = || {
        [(out, out_max), (errors, OUTPUT_MAX)]
            .into_iter()
            .find(|(p, max)| fs::metadata(p).is_ok_and(|m| m.len() > *max))
            .map(|(p, max)| {
                format!(
                    "{what}: unsquashfs wrote more than {max} bytes to {}",
                    p.display()
                )
            })
    };
    let file = |p: &Path| fs::File::create(p).map_err(|e| format!("{}: {e}", p.display()));
    command
        .stdin(std::process::Stdio::null())
        .stdout(file(out)?)
        .stderr(file(errors)?);
    #[cfg(windows)]
    let spawned = crate::owned::windows::std_spawn(command);
    #[cfg(not(windows))]
    let spawned = command.spawn();
    let mut child = spawned.map_err(|e| {
        format!("{what}: unsquashfs (package squashfs-tools) checks AppImages: {e}")
    })?;
    let deadline = std::time::Instant::now() + std::time::Duration::from_secs(UNPACK_SECONDS);
    let status = loop {
        if let Some(status) = child.try_wait().map_err(|e| format!("{what}: {e}"))? {
            break status;
        }
        if std::time::Instant::now() > deadline {
            let _ = child.kill();
            let _ = child.wait();
            return Err(format!("{what}: unsquashfs took over {UNPACK_SECONDS}s"));
        }
        if let Some(problem) = over() {
            let _ = child.kill();
            let _ = child.wait();
            return Err(problem);
        }
        std::thread::sleep(std::time::Duration::from_millis(20));
    };
    if let Some(problem) = over() {
        return Err(problem);
    }
    if !status.success() {
        let mut said = Vec::new();
        let _ = fs::File::open(errors).and_then(|f| f.take(4096).read_to_end(&mut said));
        return Err(format!(
            "{what}: unsquashfs could not unpack it: {}",
            String::from_utf8_lossy(&said).trim()
        ));
    }
    Ok(())
}

fn check_listing(listing: &str, what: &str) -> Result<(), String> {
    let (mut entries, mut bytes) = (0u64, 0u64);
    for line in listing.lines() {
        let mut fields = line.split_whitespace();
        let mode = fields.next().unwrap_or_default();
        if mode.len() != 10 || !mode[1..].bytes().all(|b| b"rwxsStT-".contains(&b)) {
            continue;
        }
        entries += 1;
        match mode.as_bytes()[0] {
            b'd' | b'l' => {}
            b'-' => {
                let size = fields.nth(1).and_then(|s| s.parse::<u64>().ok());
                bytes = bytes.saturating_add(
                    size.ok_or_else(|| format!("{what}: unreadable listing line: {line}"))?,
                );
            }
            _ => return Err(format!("{what}: holds a device, pipe or socket: {line}")),
        }
        let path = line
            .find(" squashfs-root")
            .map(|i| &line[i + 1..])
            .ok_or_else(|| format!("{what}: unreadable listing line: {line}"))?;
        let path = path.split(" -> ").next().unwrap_or(path);
        if path.matches('/').count() > UNPACKED_DEPTH_MAX {
            return Err(format!("{what}: too deep to unpack: {path}"));
        }
    }
    if entries == 0 {
        return Err(format!("{what}: unsquashfs listed nothing"));
    }
    if entries > UNPACKED_ENTRIES_MAX {
        return Err(format!("{what}: too many entries to unpack ({entries})"));
    }
    if bytes > UNPACKED_BYTES_MAX {
        return Err(format!("{what}: too large to unpack ({bytes} bytes)"));
    }
    Ok(())
}

#[derive(Default)]
struct Budget {
    entries: u64,
    bytes: u64,
}

fn carried_package(root: &Path, path: &Path) -> bool {
    path.to_string_lossy().ends_with(".tar.gz") && in_carried(root, path)
}

fn in_carried(root: &Path, path: &Path) -> bool {
    path.parent()
        .and_then(|p| p.strip_prefix(root.join("usr/lib/pluxy")).ok())
        .is_some_and(|p| CARRIED.iter().any(|c| p == Path::new(c)))
}

fn unpack_package(
    root: &Path,
    path: &Path,
    what: &str,
    budget: &Budget,
) -> Result<PathBuf, String> {
    let failed = |e: std::io::Error| format!("{what}: {e}");
    let unpacked = root
        .with_file_name("packages")
        .join(budget.entries.to_string());
    fs::create_dir_all(&unpacked).map_err(failed)?;
    let packed = fs::File::open(path).map_err(failed)?;
    let left = UNPACKED_BYTES_MAX - budget.bytes;
    let mut archive =
        tar::Archive::new(flate2::read::MultiGzDecoder::new(packed).take(left.saturating_add(1)));
    let mut entries = budget.entries;
    for entry in archive.entries().map_err(failed)? {
        let mut entry = entry.map_err(failed)?;
        entries += 1;
        if entries > UNPACKED_ENTRIES_MAX {
            return Err(format!("{what}: too many entries to unpack"));
        }
        let kind = entry.header().entry_type();
        if !(kind.is_file() || kind.is_dir()) {
            return Err(format!("{what}: holds more than files and folders"));
        }
        if !entry.unpack_in(&unpacked).map_err(failed)? {
            return Err(format!("{what}: a path outside the package"));
        }
    }
    let mut rest = archive.into_inner();
    let mut buffer = [0; 8192];
    loop {
        let n = rest.read(&mut buffer).map_err(failed)?;
        if n == 0 {
            break;
        }
        if buffer[..n].iter().any(|b| *b != 0) {
            return Err(format!("{what}: data after its files"));
        }
    }
    if rest.limit() == 0 {
        return Err(format!("{what}: too large to unpack"));
    }
    Ok(unpacked)
}

#[allow(clippy::too_many_arguments)]
fn scan_tree(
    root: &Path,
    dir: &Path,
    app: (&Path, Exec),
    appimage: &str,
    depth: usize,
    budget: &mut Budget,
    receipt: &mut bool,
    allowed_updater_key: Option<&[u8]>,
) -> Result<(), String> {
    if depth > UNPACKED_DEPTH_MAX {
        return Err(format!("{appimage}!{}: too deep", dir.display()));
    }
    for entry in fs::read_dir(dir).map_err(|e| format!("{appimage}: {e}"))? {
        let path = entry.map_err(|e| format!("{appimage}: {e}"))?.path();
        let what = format!(
            "{appimage}!{}",
            path.strip_prefix(root).unwrap_or(&path).display()
        );
        budget.entries += 1;
        if budget.entries > UNPACKED_ENTRIES_MAX {
            return Err(format!("{appimage}: too many entries to unpack"));
        }
        let name = path
            .file_name()
            .unwrap_or_default()
            .to_string_lossy()
            .to_ascii_lowercase();
        if name.contains("pluxy") && name.contains("test") {
            return Err(format!("{what}: test file name in package"));
        }
        let meta = fs::symlink_metadata(&path).map_err(|e| format!("{what}: {e}"))?;
        if meta.is_dir() {
            scan_tree(
                root,
                &path,
                app,
                appimage,
                depth + 1,
                budget,
                receipt,
                allowed_updater_key,
            )?;
        } else if meta.is_symlink() {
            let target = fs::read_link(&path).map_err(|e| format!("{what}: {e}"))?;
            let target = target.to_string_lossy().to_ascii_lowercase();
            if target.contains("pluxy") && target.contains("test") {
                return Err(format!("{what}: link to a test file name in package"));
            }
            check_link(root, &path, &what)?;
        } else if meta.is_file() {
            budget.bytes += meta.len();
            if budget.bytes > UNPACKED_BYTES_MAX {
                return Err(format!("{appimage}: too large to unpack"));
            }
            let mut file = fs::File::open(&path).map_err(|e| format!("{what}: {e}"))?;
            let mut head = Vec::new();
            file.by_ref()
                .take(HEAD)
                .read_to_end(&mut head)
                .map_err(|e| format!("{what}: {e}"))?;
            let kind = container(&head);
            if kind == Some("gzip") && carried_package(root, &path) {
                let unpacked = unpack_package(root, &path, &what, budget)?;
                scan_tree(
                    &unpacked,
                    &unpacked,
                    (Path::new(""), app.1),
                    &what,
                    depth + 1,
                    budget,
                    receipt,
                    allowed_updater_key,
                )?;
                continue;
            }
            if let Some(kind) = kind {
                return Err(format!(
                    "{what}: compressed or archive file ({kind}) cannot be checked"
                ));
            }
            let first = first_byte(&head, &mut file).map_err(|e| format!("{what}: {e}"))?;
            file.seek(SeekFrom::Start(0))
                .map_err(|e| format!("{what}: {e}"))?;
            let has = scan_stream(&mut file, &what, allowed_updater_key)?;
            if path.strip_prefix(root).is_ok_and(|p| p == app.0) {
                *receipt = has && executable(&mut file, &head, meta.len()) == Some(app.1);
            }
            check_json(
                &path,
                if app.0 == Path::new("") && path == root.join(MANIFEST) {
                    Json::Manifest
                } else if name == "index.json" && in_carried(root, &path) {
                    Json::Index
                } else if name.ends_with(".json") {
                    Json::Named
                } else {
                    Json::Unnamed
                },
                first,
                meta.len(),
                &what,
                allowed_updater_key,
            )?;
        } else {
            return Err(format!("{what}: not a regular file, folder or link"));
        }
    }
    Ok(())
}

fn first_byte(head: &[u8], rest: &mut impl Read) -> std::io::Result<Option<u8>> {
    if let Some(b) = head.iter().find(|b| !b.is_ascii_whitespace()) {
        return Ok(Some(*b));
    }
    let mut buffer = vec![0; 64 * 1024];
    loop {
        let n = rest.read(&mut buffer)?;
        if n == 0 {
            return Ok(None);
        }
        if let Some(b) = buffer[..n].iter().find(|b| !b.is_ascii_whitespace()) {
            return Ok(Some(*b));
        }
    }
}

fn check_link(root: &Path, link: &Path, what: &str) -> Result<(), String> {
    use std::collections::VecDeque;
    use std::ffi::OsString;
    use std::path::Component;
    enum Part {
        Name(OsString),
        Parent,
        Folder,
    }
    fn parts(target: &Path, what: &str) -> Result<Vec<Part>, String> {
        let mut out = Vec::new();
        for part in target.components() {
            match part {
                Component::Normal(p) => out.push(Part::Name(p.to_os_string())),
                Component::CurDir => {}
                Component::ParentDir => out.push(Part::Parent),
                Component::RootDir | Component::Prefix(_) => {
                    return Err(format!("{what}: link to an absolute path"));
                }
            }
        }
        let text = target.to_string_lossy();
        if text.ends_with('/') || text.ends_with("/.") {
            out.push(Part::Folder);
        }
        Ok(out)
    }
    let mut here: Vec<OsString> = link
        .parent()
        .and_then(|p| p.strip_prefix(root).ok())
        .ok_or_else(|| format!("{what}: link outside the package"))?
        .iter()
        .map(|c| c.to_os_string())
        .collect();
    let read = |path: &Path| fs::read_link(path).map_err(|e| format!("{what}: {e}"));
    let mut todo: VecDeque<_> = parts(&read(link)?, what)?.into();
    let mut expanded = 1;
    while let Some(part) = todo.pop_front() {
        let name = match part {
            Part::Name(name) => name,
            Part::Parent => {
                if here.pop().is_none() {
                    return Err(format!("{what}: link leads outside the package"));
                }
                continue;
            }
            Part::Folder => continue,
        };
        let next = here
            .iter()
            .chain([&name])
            .fold(root.to_path_buf(), |p, c| p.join(c));
        let meta =
            fs::symlink_metadata(&next).map_err(|_| format!("{what}: link to a missing file"))?;
        if meta.is_symlink() {
            expanded += 1;
            if expanded > 40 {
                return Err(format!("{what}: too many links in a row"));
            }
            for part in parts(&read(&next)?, what)?.into_iter().rev() {
                todo.push_front(part);
            }
        } else if !meta.is_dir() && !todo.is_empty() {
            return Err(format!("{what}: link goes through a file"));
        } else {
            here.push(name);
        }
    }
    Ok(())
}

fn container(head: &[u8]) -> Option<&'static str> {
    const MAGIC: [(&[u8], &str); 22] = [
        (b"\x1f\x8b", "gzip"),
        (b"BZh", "bzip2"),
        (b"\xfd7zXZ\x00", "xz"),
        (b"\x28\xb5\x2f\xfd", "zstd"),
        (b"\x04\x22\x4d\x18", "lz4"),
        (b"PK\x03\x04", "zip"),
        (b"PK\x05\x06", "zip"),
        (b"7z\xbc\xaf\x27\x1c", "7z"),
        (b"Rar!\x1a\x07", "rar"),
        (b"hsqs", "squashfs"),
        (b"070701", "cpio"),
        (b"070702", "cpio"),
        (b"070707", "cpio"),
        (b"!<arch>\n", "ar"),
        (b"\x78\x01", "zlib"),
        (b"\x78\x5e", "zlib"),
        (b"\x78\x9c", "zlib"),
        (b"\x78\xda", "zlib"),
        (b"\x5d\x00\x00", "lzma"),
        (b"LZIP", "lzip"),
        (b"\x89LZO\x00", "lzop"),
        (b"\x1f\x9d", "compress"),
    ];
    if let Some((_, kind)) = MAGIC.iter().find(|(m, _)| head.starts_with(m)) {
        return Some(kind);
    }
    if head.get(257..262) == Some(b"ustar") {
        return Some("tar");
    }
    if head.len() >= 11 && head[..4] == *b"\x7fELF" && head[8..10] == *b"AI" {
        return Some("AppImage");
    }
    None
}

const MANIFEST: &str = "pluxy-extension.json";

#[derive(Clone, Copy, PartialEq)]
enum Json {
    Manifest,
    Index,
    Named,
    Unnamed,
}

fn names_to_values(index: &mut Value) {
    if let Some(Value::Object(packages)) = index.get_mut("packages").map(Value::take) {
        index["packages"] = packages
            .into_iter()
            .map(|(name, package)| {
                if name.to_ascii_lowercase().contains("test") {
                    serde_json::json!({ name: package })
                } else {
                    package
                }
            })
            .collect();
    }
}

fn drop_declared_secrets(manifest: &mut Value) {
    let operations = manifest
        .pointer_mut("/app/operations")
        .and_then(Value::as_array_mut);
    for operation in operations.into_iter().flatten() {
        let declared = operation
            .get("secrets")
            .and_then(Value::as_object)
            .is_some_and(|s| s.values().all(|v| v == "value" || v == "reference"));
        if let (true, Some(o)) = (declared, operation.as_object_mut()) {
            o.remove("secrets");
        }
    }
}

fn check_json(
    path: &Path,
    kind: Json,
    first: Option<u8>,
    len: u64,
    what: &str,
    allowed_updater_key: Option<&[u8]>,
) -> Result<(), String> {
    let named = kind != Json::Unnamed;
    if !named && first != Some(b'{') {
        return Ok(());
    }
    if len > JSON_MAX {
        return Err(format!("{what}: JSON too large to check"));
    }
    let bytes = fs::read(path).map_err(|e| format!("{what}: {e}"))?;
    let mut value: Value = match serde_json::from_slice(&bytes) {
        Ok(value) => value,
        Err(_) if named => return Err(format!("{what}: invalid JSON")),
        Err(_) => {
            return Err(format!(
                "{what}: JSON that does not parse, so its trust fields cannot be checked"
            ))
        }
    };
    if value.get("roots").is_some() || value.get("updater").is_some() {
        let trust = parse_production_trust(&bytes).map_err(|e| format!("{what}: {e}"))?;
        if trust.updater.as_ref().map(|u| u.public_key.as_bytes()) != allowed_updater_key {
            return Err(format!("{what}: updater key or signature in artifact"));
        }
        return Ok(());
    }
    match kind {
        Json::Manifest => drop_declared_secrets(&mut value),
        Json::Index => names_to_values(&mut value),
        Json::Named | Json::Unnamed => {}
    }
    reject_test(&value).map_err(|e| format!("{what}: {e}"))
}

#[cfg(test)]
mod tests {
    use super::*;
    use base64::Engine;
    use ed25519_dalek::SigningKey;

    struct Chunked<'a> {
        bytes: &'a [u8],
        pos: usize,
        sizes: &'a [usize],
        turn: usize,
    }

    impl<'a> Chunked<'a> {
        fn new(bytes: &'a [u8], sizes: &'a [usize]) -> Self {
            Self {
                bytes,
                pos: 0,
                sizes,
                turn: 0,
            }
        }
    }

    impl Read for Chunked<'_> {
        fn read(&mut self, buf: &mut [u8]) -> std::io::Result<usize> {
            let step = self.sizes[self.turn % self.sizes.len()];
            self.turn += 1;
            let take = buf.len().min(step).min(self.bytes.len() - self.pos);
            buf[..take].copy_from_slice(&self.bytes[self.pos..self.pos + take]);
            self.pos += take;
            Ok(take)
        }
    }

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
    fn scan_stream_handles_small_reads_boundaries_and_whole_key_tokens() {
        let key = throwaway_minisign_key();
        let key_bytes = key.as_bytes();
        let receipt = env!("PLUXY_BUILD_RECEIPT").as_bytes();
        let schedules: &[&[usize]] = &[
            &[1],
            &[2],
            &[3],
            &[4],
            &[5],
            &[6],
            &[7],
            &[1, 3, 2, 7, 5, 4, 6],
        ];
        let offsets = [
            0,
            1,
            2,
            3,
            5,
            7,
            13,
            24,
            64,
            key_bytes.len() - 1,
            key_bytes.len(),
            key_bytes.len() + 1,
        ];

        for sizes in schedules {
            for offset in offsets {
                let mut whole_with_delim = vec![b'.'; offset];
                whole_with_delim.extend_from_slice(key_bytes);
                whole_with_delim.push(b'"');
                whole_with_delim.extend_from_slice(receipt);
                assert!(scan_stream(
                    Chunked::new(&whole_with_delim, sizes),
                    "mem",
                    Some(key_bytes)
                )
                .unwrap());

                let mut whole_at_eof = vec![b'.'; offset];
                whole_at_eof.extend_from_slice(receipt);
                whole_at_eof.push(b'"');
                whole_at_eof.extend_from_slice(key_bytes);
                assert!(
                    scan_stream(Chunked::new(&whole_at_eof, sizes), "mem", Some(key_bytes))
                        .unwrap()
                );

                for trailing in [b"AAAA".as_slice(), b"z", b"0", b"+", b"/", b"="] {
                    let mut extended = vec![b'.'; offset];
                    extended.extend_from_slice(key_bytes);
                    extended.extend_from_slice(trailing);
                    let err = scan_stream(Chunked::new(&extended, sizes), "mem", Some(key_bytes))
                        .unwrap_err();
                    assert!(err.contains("updater key or signature"), "{err}");
                }

                let mut truncated_key = vec![b'.'; offset];
                truncated_key.extend_from_slice(&key_bytes[..key_bytes.len() - 1]);
                let err = scan_stream(Chunked::new(&truncated_key, sizes), "mem", Some(key_bytes))
                    .unwrap_err();
                assert!(err.contains("updater key or signature"), "{err}");

                let mut bare_prefix = vec![b'.'; offset];
                bare_prefix.extend_from_slice(UPDATER_KEY_PREFIX);
                for allowed in [None, Some(key_bytes)] {
                    let err =
                        scan_stream(Chunked::new(&bare_prefix, sizes), "mem", allowed).unwrap_err();
                    assert!(err.contains("updater key or signature"), "{err}");
                }

                let mut short_prefix = vec![b'.'; offset];
                short_prefix.extend_from_slice(&UPDATER_KEY_PREFIX[..UPDATER_KEY_PREFIX.len() - 1]);
                assert!(
                    !scan_stream(Chunked::new(&short_prefix, sizes), "mem", Some(key_bytes))
                        .unwrap()
                );

                let mut marker = vec![b'.'; offset];
                marker.extend_from_slice(b"PLUXY_TEST_BUILD_DO_NOT_RELEASE");
                let err =
                    scan_stream(Chunked::new(&marker, sizes), "mem", Some(key_bytes)).unwrap_err();
                assert!(err.contains("test build marker/identity"), "{err}");
            }
        }
    }

    #[test]
    fn the_packages_an_app_carries_are_plain_files_and_no_test_ones() {
        let dir = std::env::temp_dir().join(format!("carried-{}", std::process::id()));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(dir.join("packs")).unwrap();
        fs::write(dir.join("packs/pluxy-secret-guard-0.1.0.tar.gz"), "x").unwrap();
        assert_eq!(scan_carried(&dir), Ok(()));
        fs::write(dir.join("packs/thing-test.tar.gz"), "x").unwrap();
        assert!(scan_carried(&dir).is_err());
        fs::remove_dir_all(&dir).unwrap();
    }
}
