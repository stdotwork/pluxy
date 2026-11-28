/// Docker Desktop's own distributions: no user homes, nothing to set up in them.
pub const HIDDEN: [&str; 2] = ["docker-desktop", "docker-desktop-data"];

pub const MAX_DISTRO: usize = 64;

pub const MAX_USER: usize = 32;

/// UTF-16LE when it starts with `FF FE` or holds a NUL (what `wsl.exe` writes to a pipe unless
/// `WSL_UTF8` is honoured), else UTF-8.
pub fn decode(bytes: &[u8]) -> String {
    if bytes.starts_with(&[0xFF, 0xFE]) || bytes.contains(&0) {
        let body = bytes.strip_prefix(&[0xFF, 0xFE]).unwrap_or(bytes);
        let words: Vec<u16> = body
            .as_chunks::<2>()
            .0
            .iter()
            .map(|p| u16::from_le_bytes(*p))
            .collect();
        String::from_utf16_lossy(&words)
            .trim_start_matches('\u{feff}')
            .to_string()
    } else {
        let body = bytes.strip_prefix(&[0xEF, 0xBB, 0xBF]).unwrap_or(bytes);
        String::from_utf8_lossy(body)
            .trim_start_matches('\u{feff}')
            .to_string()
    }
}

pub fn distro_ok(name: &str) -> bool {
    !name.is_empty()
        && name != "."
        && name != ".."
        && !name.ends_with(['.', ' '])
        && !name.starts_with('-')
        && !name.contains(['\\', '/', ':', '*', '?', '"', '<', '>', '|'])
        && !name.chars().any(char::is_control)
        && name.chars().count() <= MAX_DISTRO
}

pub fn user_ok(name: &str) -> bool {
    let b = name.as_bytes();
    let body = b.strip_suffix(b"$").unwrap_or(b);
    !body.is_empty()
        && b.len() <= MAX_USER
        && (body[0].is_ascii_lowercase() || body[0] == b'_')
        && body
            .iter()
            .all(|c| c.is_ascii_lowercase() || c.is_ascii_digit() || *c == b'_' || *c == b'-')
}

pub fn names(output: &[u8]) -> Vec<String> {
    let mut out: Vec<String> = Vec::new();
    for line in decode(output).lines() {
        let name = line.trim_matches(|c: char| c.is_whitespace() || c == '\u{feff}' || c == '\0');
        if distro_ok(name) && !HIDDEN.contains(&name) && !out.iter().any(|n| n == name) {
            out.push(name.to_string());
        }
    }
    out
}

/// The error codes `wsl.exe --list` gives when nothing is installed: no distribution, or WSL
/// itself not enabled (System32's `wsl.exe` is then a stub). Never translated, unlike the sentence
/// before them.
const NOT_INSTALLED: [&str; 2] = [
    "WSL_E_DEFAULT_DISTRO_NOT_FOUND",
    "WSL_E_WSL_OPTIONAL_COMPONENT_REQUIRED",
];

/// the `wsl.exe` on GitHub's windows-latest exits 0 with no name when there is no distribution.
/// The output of a listing that failed is never read as names: its text may be a translated
/// sentence.
pub fn listing(
    code: i32,
    stdout: &[u8],
    stderr: &[u8],
) -> Result<Option<Vec<String>>, pluxy_program::Error> {
    if code == 0 {
        let n = names(stdout);
        return Ok((!n.is_empty()).then_some(n));
    }
    let said = |b: &[u8]| {
        let text = decode(b);
        NOT_INSTALLED.iter().any(|c| text.contains(c))
    };
    if code == -1 && (said(stdout) || said(stderr)) {
        return Ok(None);
    }
    Err(pluxy_program::Error::unavailable(format!(
        "wsl.exe --list failed (exit {code}): {} {}",
        decode(stdout).trim(),
        decode(stderr).trim()
    )))
}

/// `LXSS_DISTRO_FLAGS_VM_MODE`.
const VM_MODE: u32 = 0x8;

/// It is the `Flags` value's WSL 2 bit, as `wsl.exe --list --verbose` reports it; `Version` is the
/// registration's format (2 for every new one), not this.
pub fn wsl_version(value: impl Fn(&str) -> Option<u32>) -> Option<u32> {
    value("Flags").map(|f| if f & VM_MODE != 0 { 2 } else { 1 })
}

#[cfg(test)]
#[path = "list_tests.rs"]
mod tests;
