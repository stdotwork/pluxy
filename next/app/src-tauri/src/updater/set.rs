#![cfg_attr(not(windows), allow(dead_code))]
use super::{sha256, Pending, MAX_BYTES, MAX_ENTRIES};
use serde::{Deserialize, Serialize};
use std::fs;
use std::io::{self, Read};
use std::path::Path;

pub(super) const APP_TOOLS: &str = "app-tools";
pub(super) const CORE: &str = "pluxy.exe";
pub(super) const BUNDLED: &str = "bundled";
pub(super) const UNINSTALLER: &str = "uninstall.exe";
const STAGING: &str = ".pluxy-update-";
const ASIDE: &str = ".pluxy-old-";

fn is_dir_part(name: &str) -> bool {
    name == BUNDLED || name == APP_TOOLS
}

pub(super) fn has_uninstaller(folder: &Path) -> bool {
    there(&folder.join(UNINSTALLER))
}

pub(super) fn base_parts(exe: &str) -> [&str; 4] {
    [BUNDLED, APP_TOOLS, CORE, exe]
}

pub(super) fn nsis_parts(exe: &str) -> [&str; 5] {
    [BUNDLED, APP_TOOLS, CORE, UNINSTALLER, exe]
}

pub(super) fn parts(exe: &str, with_uninstaller: bool) -> Vec<&str> {
    if with_uninstaller {
        nsis_parts(exe).to_vec()
    } else {
        base_parts(exe).to_vec()
    }
}

pub(super) fn parts_in<'a>(folder: &Path, exe: &'a str) -> Vec<&'a str> {
    parts(exe, has_uninstaller(folder))
}

fn part_lines(path: &Path, name: &str, out: &mut Vec<(Vec<u8>, String)>) -> Result<(), String> {
    let m = plain(path)?;
    if is_dir_part(name) != m.is_dir() {
        return Err(format!(
            "{} is not a {}",
            path.display(),
            if is_dir_part(name) { "folder" } else { "file" }
        ));
    }
    lines(path, name, out)
}

fn plain(path: &Path) -> Result<fs::Metadata, String> {
    let m = fs::symlink_metadata(path).map_err(|e| format!("{}: {e}", path.display()))?;
    #[cfg(windows)]
    let reparse = {
        use std::os::windows::fs::MetadataExt;
        m.file_attributes() & 0x400 != 0 // FILE_ATTRIBUTE_REPARSE_POINT
    };
    #[cfg(not(windows))]
    let reparse = false;
    if reparse || !(m.is_dir() || m.is_file()) {
        return Err(format!(
            "{} is a link or another kind of file, which a program set may not hold",
            path.display()
        ));
    }
    Ok(m)
}

fn lines(path: &Path, rel: &str, out: &mut Vec<(Vec<u8>, String)>) -> Result<(), String> {
    let m = plain(path)?;
    if m.is_dir() {
        out.push((rel.as_bytes().to_vec(), format!("d {rel}\n")));
        for e in fs::read_dir(path).map_err(|e| format!("{}: {e}", path.display()))? {
            let e = e.map_err(|e| e.to_string())?;
            let name = e.file_name();
            let name = name
                .to_str()
                .ok_or_else(|| format!("{} has a name that is not UTF-8", e.path().display()))?;
            lines(&e.path(), &format!("{rel}/{name}"), out)?;
        }
    } else {
        let mut f = fs::File::open(path).map_err(|e| format!("{}: {e}", path.display()))?;
        let mut h = <sha2::Sha256 as sha2::Digest>::new();
        let mut buf = vec![0u8; 1 << 16];
        let mut size = 0u64;
        loop {
            let n = f
                .read(&mut buf)
                .map_err(|e| format!("{}: {e}", path.display()))?;
            if n == 0 {
                break;
            }
            size += n as u64;
            sha2::Digest::update(&mut h, &buf[..n]);
        }
        let digest = crate::artifact::hex(&sha2::Digest::finalize(h));
        out.push((
            rel.as_bytes().to_vec(),
            format!("f {size} {digest} {rel}\n"),
        ));
    }
    Ok(())
}

fn hashed(head: &str, mut lines: Vec<(Vec<u8>, String)>) -> String {
    lines.sort_by(|a, b| a.0.cmp(&b.0));
    let mut text = String::from(head);
    for (_, line) in lines {
        text.push_str(&line);
    }
    sha256(text.as_bytes())
}

pub(super) fn digest(folder: &Path, exe: &str) -> Result<String, String> {
    let mut out = Vec::new();
    for part in parts_in(folder, exe) {
        part_lines(&folder.join(part), part, &mut out)?;
    }
    Ok(hashed("pluxy-set-v1\n", out))
}

pub(super) fn part_digest(path: &Path, name: &str) -> Result<String, String> {
    let mut out = Vec::new();
    part_lines(path, name, &mut out)?;
    Ok(hashed("pluxy-part-v1\n", out))
}

pub(super) fn copy(from: &Path, to: &Path, exe: &str) -> Result<(), String> {
    fn tree(from: &Path, to: &Path) -> Result<(), String> {
        let m = plain(from)?;
        if m.is_dir() {
            fs::create_dir(to).map_err(|e| format!("{}: {e}", to.display()))?;
            for e in fs::read_dir(from).map_err(|e| format!("{}: {e}", from.display()))? {
                let e = e.map_err(|e| e.to_string())?;
                tree(&e.path(), &to.join(e.file_name()))?;
            }
            return Ok(());
        }
        let mut r = fs::File::open(from).map_err(|e| format!("{}: {e}", from.display()))?;
        let mut w = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(to)
            .map_err(|e| format!("{}: {e}", to.display()))?;
        io::copy(&mut r, &mut w).map_err(|e| format!("{}: {e}", to.display()))?;
        w.sync_all().map_err(|e| format!("{}: {e}", to.display()))
    }
    for part in parts_in(from, exe) {
        let m = plain(&from.join(part))?;
        if is_dir_part(part) != m.is_dir() {
            return Err(format!(
                "{} is not a part of a set",
                from.join(part).display()
            ));
        }
        tree(&from.join(part), &to.join(part))?;
    }
    Ok(())
}

pub(super) fn unpack(
    gz: impl Read,
    into: &Path,
    exe: &str,
    require_uninstaller: bool,
) -> Result<(), String> {
    let policy = crate::archive::Policy {
        subject: "the update's archive",
        max_entries: MAX_ENTRIES,
        max_stream: MAX_BYTES,
        max_file_bytes: MAX_BYTES,
        windows_names: true,
        modes: crate::archive::Modes::Private,
    };
    crate::archive::unpack(gz, into, &policy, |names, dir| {
        let at_top = names.len() == 1;
        let allowed = match names[0].as_str() {
            BUNDLED | APP_TOOLS => dir || !at_top,
            t if t == CORE || t == exe || t == UNINSTALLER => at_top && !dir,
            _ => false,
        };
        if allowed {
            Ok(())
        } else {
            Err(format!(
                "{} is not part of a program set ({exe}, {CORE}, {UNINSTALLER}, and the folders {BUNDLED} and {APP_TOOLS})",
                names.join("/")
            ))
        }
    })?;
    for part in parts(exe, require_uninstaller) {
        if fs::symlink_metadata(into.join(part)).is_err() {
            return Err(format!(
                "the update's archive is refused: it holds no {part}"
            ));
        }
    }
    Ok(())
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Moves {
    pub(super) staging: String,
    pub(super) parts: Vec<String>,
}

impl Moves {
    pub(super) fn new(staging: &str, exe: &str, with_uninstaller: bool) -> Moves {
        Moves {
            staging: staging.into(),
            parts: parts(exe, with_uninstaller)
                .into_iter()
                .map(|p| p.to_string())
                .collect(),
        }
    }

    pub(super) fn check(&self, exe: &str) -> Result<(), String> {
        let hex = self.staging.strip_prefix(STAGING).unwrap_or_default();
        let staging_ok = hex.len() == 16
            && hex
                .bytes()
                .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b));
        if !staging_ok {
            return Err(format!(
                "its staging folder {:?} is not one an update makes",
                self.staging
            ));
        }
        let base = base_parts(exe);
        let nsis = nsis_parts(exe);
        if self.parts.as_slice() != base && self.parts.as_slice() != nsis {
            return Err(format!(
                "its parts {:?} are not this program set's ({BUNDLED}, {APP_TOOLS}, {CORE}, optional {UNINSTALLER}, {exe})",
                self.parts
            ));
        }
        Ok(())
    }

    pub(super) fn aside(&self, part: &str) -> String {
        format!(
            "{ASIDE}{}-{part}",
            self.staging.strip_prefix(STAGING).unwrap_or_default()
        )
    }
}

pub(super) trait Ops {
    fn rename(&self, from: &Path, to: &Path) -> io::Result<()>;
    fn record(&self, part: &Path, aside: &Path) -> Result<(), String>;
    fn between(&self, _part: &str) {}
}

fn there(p: &Path) -> bool {
    fs::symlink_metadata(p).is_ok()
}

fn renamed(ops: &dyn Ops, from: &Path, to: &Path) -> Result<(), String> {
    ops.rename(from, to)
        .map_err(|e| format!("renaming {} to {}: {e}", from.display(), to.display()))
}

fn move_in(ops: &dyn Ops, folder: &Path, m: &Moves, part: &str) -> Result<(), String> {
    let (at, aside) = (folder.join(part), folder.join(m.aside(part)));
    if there(&at) {
        if there(&aside) {
            return Err(format!(
                "{} and {} are both there",
                at.display(),
                aside.display()
            ));
        }
        ops.record(&at, &aside)?;
        renamed(ops, &at, &aside)?;
    }
    renamed(ops, &folder.join(&m.staging).join(part), &at)
}

pub(super) fn apply(
    ops: &dyn Ops,
    folder: &Path,
    m: &Moves,
    undo_from: Option<&Path>,
) -> Result<(), String> {
    for (i, part) in m.parts.iter().enumerate() {
        if let Err(e) = move_in(ops, folder, m, part) {
            let Some(kept) = undo_from else {
                return Err(e);
            };
            return Err(match undo(ops, folder, m, kept) {
                Ok(()) => e,
                Err(u) => format!("{e}; and what was already moved could not all be put back: {u}"),
            });
        }
        if i + 1 < m.parts.len() {
            ops.between(part);
        }
    }
    Ok(())
}

pub(super) fn undo(ops: &dyn Ops, folder: &Path, m: &Moves, kept: &Path) -> Result<(), String> {
    for part in m.parts.iter().rev() {
        let (at, aside) = (folder.join(part), folder.join(m.aside(part)));
        if !there(&aside) {
            continue;
        }
        if part_digest(&aside, part)? != part_digest(&kept.join(part), part)? {
            return Err(format!(
                "{} is not the kept copy's {part}; it was not put back",
                aside.display()
            ));
        }
        if there(&at) {
            renamed(ops, &at, &folder.join(&m.staging).join(part))?;
        }
        renamed(ops, &aside, &at)?;
    }
    Ok(())
}

pub(super) fn complete(ops: &dyn Ops, folder: &Path, m: &Moves, kept: &Path) -> Result<(), String> {
    for part in &m.parts {
        let want = part_digest(&kept.join(part), part)?;
        let new = folder.join(&m.staging).join(part);
        if there(&new) {
            if part_digest(&new, part)? != want {
                return Err(format!("{} is not the kept copy's {part}", new.display()));
            }
            move_in(ops, folder, m, part)?;
        } else if part_digest(&folder.join(part), part)? != want {
            return Err(format!(
                "{} is not the kept copy's {part}",
                folder.join(part).display()
            ));
        }
    }
    Ok(())
}

pub(super) fn unresolved(folder: &Path, m: &Moves) -> bool {
    m.parts.iter().any(|p| there(&folder.join(m.aside(p))))
}

#[derive(Debug, PartialEq, Eq)]
pub(super) enum Recovery {
    Nothing,
    Undone,
    PutBack,
    Left(String),
}

pub(super) fn recover(
    ops: &dyn Ops,
    dir: &Path,
    p: &Pending,
    here: &Path,
    exe: &str,
    running: &str,
    program: &Path,
) -> Recovery {
    if p.installed != here {
        return Recovery::Nothing;
    }
    let Some(m) = &p.moves else {
        return Recovery::Left("it has no move list".into());
    };
    if let Err(e) = m.check(exe) {
        return Recovery::Left(e);
    }
    let kept_set = |pin: &super::Pinned| {
        let kept = super::kept_path(dir, pin);
        match digest(&kept, exe) {
            Ok(d) if d == pin.sha256 => Ok(kept),
            _ => Err(format!(
                "the kept copy {} does not have its pinned digest",
                kept.display()
            )),
        }
    };
    let outcome = match p.kind.as_str() {
        "update" | "rollback" => {
            if running != p.from.version {
                return Recovery::Nothing;
            }
            let kept = match kept_set(&p.from) {
                Ok(k) => k,
                Err(e) => return Recovery::Left(e),
            };
            let same =
                part_digest(program, exe).and_then(|d| Ok(d == part_digest(&kept.join(exe), exe)?));
            if same != Ok(true) {
                return Recovery::Left(format!(
                    "this program is not the one version {} was kept as",
                    p.from.version
                ));
            }
            undo(ops, here, m, &kept).map(|()| Recovery::Undone)
        }
        "put-back" => {
            if running != p.from.version && running != p.to.version {
                return Recovery::Nothing;
            }
            kept_set(&p.to)
                .and_then(|kept| complete(ops, here, m, &kept))
                .map(|()| Recovery::PutBack)
        }
        k => Err(format!("its kind {k:?} is not one this version knows")),
    };
    match outcome {
        Ok(r) => {
            let _ = fs::remove_file(dir.join("pending.json"));
            r
        }
        Err(e) => Recovery::Left(e),
    }
}

pub(super) fn in_use(p: &Pending) -> Vec<std::path::PathBuf> {
    let Some(m) = &p.moves else {
        return vec![];
    };
    let mut v = vec![p.installed.join(&m.staging)];
    v.extend(m.parts.iter().map(|part| p.installed.join(m.aside(part))));
    v
}

#[cfg(test)]
pub(super) mod tests {
    use super::super::{tests::temp, Pinned};
    use super::*;
    use std::cell::Cell;
    use std::path::PathBuf;

    pub(crate) const EXE: &str = "pluxy-app-test.exe";

    pub(crate) fn write_set_with_uninstaller(
        folder: &Path,
        v: &str,
        program: &[u8],
        uninstaller: Option<&[u8]>,
    ) {
        for part in nsis_parts(EXE) {
            let p = folder.join(part);
            match fs::symlink_metadata(&p) {
                Ok(m) if m.is_dir() => fs::remove_dir_all(&p).unwrap(),
                Ok(_) => fs::remove_file(&p).unwrap(),
                Err(_) => {}
            }
        }
        fs::create_dir_all(folder.join("bundled/packages")).unwrap();
        fs::create_dir_all(folder.join("app-tools")).unwrap();
        fs::write(folder.join(EXE), program).unwrap();
        fs::write(folder.join(CORE), format!("core {v}")).unwrap();
        fs::write(folder.join("bundled/index.json"), format!("index {v}")).unwrap();
        fs::write(folder.join(format!("bundled/packages/p-{v}.tar.gz")), v).unwrap();
        fs::write(folder.join("app-tools/index.json"), format!("tools {v}")).unwrap();
        fs::write(folder.join(format!("app-tools/t-{v}.tar.gz")), v).unwrap();
        if let Some(u) = uninstaller {
            fs::write(folder.join(UNINSTALLER), u).unwrap();
        }
    }

    pub(crate) fn write_set(folder: &Path, v: &str, program: &[u8]) {
        write_set_with_uninstaller(folder, v, program, None);
    }

    fn set(folder: &Path, v: &str) {
        write_set(folder, v, format!("program {v}").as_bytes());
    }

    type Entry<'a> = (&'a [u8], u8, u32, &'a [u8], &'a str);

    pub(crate) fn targz(entries: &[Entry]) -> Vec<u8> {
        let mut out = Vec::new();
        {
            let gz = flate2::write::GzEncoder::new(&mut out, flate2::Compression::fast());
            let mut b = tar::Builder::new(gz);
            for (path, kind, mode, data, link) in entries {
                let mut h = tar::Header::new_ustar();
                h.as_old_mut().name[..path.len()].copy_from_slice(path);
                h.set_entry_type(tar::EntryType::new(*kind));
                h.set_mode(*mode);
                h.set_size(data.len() as u64);
                if !link.is_empty() {
                    h.set_link_name(link).unwrap();
                }
                h.set_cksum();
                b.append(&h, *data).unwrap();
            }
            b.into_inner().unwrap().finish().unwrap();
        }
        out
    }

    pub(crate) fn payload_with_uninstaller(program: &[u8], uninstaller: Option<&[u8]>) -> Vec<u8> {
        let mut entries: Vec<Entry> = vec![
            (EXE.as_bytes(), b'0', 0o755, program, ""),
            (b"pluxy.exe", b'0', 0o755, b"core 0.2.0", ""),
            (b"bundled/", b'5', 0o755, b"", ""),
            (b"bundled/index.json", b'0', 0o644, b"index 0.2.0", ""),
            (b"app-tools/", b'5', 0o755, b"", ""),
            (b"app-tools/index.json", b'0', 0o644, b"tools 0.2.0", ""),
        ];
        if let Some(u) = uninstaller {
            entries.push((UNINSTALLER.as_bytes(), b'0', 0o755, u, ""));
        }
        targz(&entries)
    }

    pub(crate) fn payload(program: &[u8]) -> Vec<u8> {
        payload_with_uninstaller(program, None)
    }

    #[test]
    fn the_set_digest_is_its_definition() {
        let tmp = temp("set-digest");
        set(&tmp, "0.1.0");
        let file = |rel: &str| {
            let b = fs::read(tmp.join(rel)).unwrap();
            format!("f {} {} {rel}\n", b.len(), sha256(&b))
        };
        let text = format!(
            "pluxy-set-v1\nd app-tools\n{}{}d bundled\n{}d bundled/packages\n{}{}{}",
            file("app-tools/index.json"),
            file("app-tools/t-0.1.0.tar.gz"),
            file("bundled/index.json"),
            file("bundled/packages/p-0.1.0.tar.gz"),
            file(EXE),
            file(CORE),
        );
        let d = digest(&tmp, EXE).unwrap();
        assert_eq!(d, sha256(text.as_bytes()));
        fs::write(tmp.join("notes.txt"), b"x").unwrap();
        fs::create_dir(tmp.join(".pluxy-update-0123456789abcdef")).unwrap();
        assert_eq!(digest(&tmp, EXE).unwrap(), d);
        fs::write(tmp.join(UNINSTALLER), b"uninst").unwrap();
        let with_uninst = digest(&tmp, EXE).unwrap();
        assert_ne!(with_uninst, d);
        assert_eq!(
            with_uninst,
            sha256(format!("{text}{}", file(UNINSTALLER)).as_bytes())
        );
        fs::remove_file(tmp.join(UNINSTALLER)).unwrap();
        let part = format!("pluxy-part-v1\n{}", file(CORE));
        assert_eq!(
            part_digest(&tmp.join(CORE), CORE).unwrap(),
            sha256(part.as_bytes())
        );
        fs::write(tmp.join("app-tools/new"), b"").unwrap();
        assert_ne!(digest(&tmp, EXE).unwrap(), d);
        fs::remove_file(tmp.join("app-tools/new")).unwrap();
        fs::write(tmp.join("bundled/new"), b"").unwrap();
        assert_ne!(digest(&tmp, EXE).unwrap(), d);
        fs::remove_file(tmp.join(CORE)).unwrap();
        assert!(digest(&tmp, EXE).is_err());
        fs::create_dir(tmp.join(CORE)).unwrap();
        assert!(digest(&tmp, EXE).is_err());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[cfg(unix)]
    #[test]
    fn a_link_in_a_set_has_no_digest() {
        let tmp = temp("set-link");
        set(&tmp, "0.1.0");
        std::os::unix::fs::symlink("/etc/passwd", tmp.join("bundled/l")).unwrap();
        assert!(digest(&tmp, EXE).is_err());
        fs::create_dir(tmp.join("x")).unwrap();
        let e = copy(&tmp, &tmp.join("x"), EXE).unwrap_err();
        assert!(e.contains("a link"), "{e}");
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[cfg(windows)]
    #[test]
    fn a_reparse_point_in_a_set_has_no_digest() {
        use std::os::windows::fs::OpenOptionsExt;
        use std::os::windows::io::AsRawHandle;
        use windows_sys::Win32::Storage::FileSystem::FILE_FLAG_OPEN_REPARSE_POINT;
        use windows_sys::Win32::System::IO::DeviceIoControl;
        const FSCTL_SET_REPARSE_POINT: u32 = 0x0009_00a4;
        const FSCTL_DELETE_REPARSE_POINT: u32 = 0x0009_00ac;
        let tmp = temp("set-reparse");
        set(&tmp, "0.1.0");
        let file = tmp.join("bundled/index.json");
        // A REPARSE_GUID_DATA_BUFFER without data: tag 0x1234 (not Microsoft's, not a name
        // surrogate), its length, a reserved field, then a GUID.
        let mut buf = [0u8; 24];
        buf[..4].copy_from_slice(&0x1234u32.to_le_bytes());
        buf[8..].copy_from_slice(b"pluxy-reparse-te");
        let control = |code: u32| {
            let f = fs::OpenOptions::new()
                .write(true)
                .custom_flags(FILE_FLAG_OPEN_REPARSE_POINT)
                .open(&file)
                .unwrap();
            let mut returned = 0u32;
            let ok = unsafe {
                DeviceIoControl(
                    f.as_raw_handle(),
                    code,
                    buf.as_ptr().cast(),
                    buf.len() as u32,
                    std::ptr::null_mut(),
                    0,
                    &mut returned,
                    std::ptr::null_mut(),
                )
            };
            assert_ne!(ok, 0, "{code:#x}: {}", io::Error::last_os_error());
        };
        control(FSCTL_SET_REPARSE_POINT);
        let e = digest(&tmp, EXE).unwrap_err();
        assert!(e.contains("a link or another kind of file"), "{e}");
        control(FSCTL_DELETE_REPARSE_POINT);
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_copied_set_has_the_same_digest() {
        let tmp = temp("set-copy");
        set(&tmp.join("a"), "0.1.0");
        fs::create_dir(tmp.join("b")).unwrap();
        copy(&tmp.join("a"), &tmp.join("b"), EXE).unwrap();
        assert_eq!(
            digest(&tmp.join("a"), EXE).unwrap(),
            digest(&tmp.join("b"), EXE).unwrap()
        );
        assert!(
            copy(&tmp.join("a"), &tmp.join("b"), EXE).is_err(),
            "nothing is copied over"
        );
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn an_archive_of_the_set_unpacks() {
        let tmp = temp("set-unpack");
        unpack(&payload(b"new program")[..], &tmp, EXE, false).unwrap();
        assert_eq!(fs::read(tmp.join(EXE)).unwrap(), b"new program");
        assert_eq!(
            fs::read(tmp.join("bundled/index.json")).unwrap(),
            b"index 0.2.0"
        );
        assert_eq!(
            fs::read(tmp.join("app-tools/index.json")).unwrap(),
            b"tools 0.2.0"
        );
        digest(&tmp, EXE).unwrap();
        fs::remove_dir_all(&tmp).unwrap();

        let tmp = temp("set-unpack-uninst");
        unpack(
            &payload_with_uninstaller(b"new program", Some(b"new uninst"))[..],
            &tmp,
            EXE,
            true,
        )
        .unwrap();
        assert_eq!(fs::read(tmp.join(UNINSTALLER)).unwrap(), b"new uninst");
        digest(&tmp, EXE).unwrap();
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn an_archive_breaking_a_rule_is_refused() {
        let program: Entry<'static> = (EXE.as_bytes(), b'0', 0o755, b"p", "");
        let core: Entry<'static> = (b"pluxy.exe", b'0', 0o755, b"c", "");
        let bundled: Entry<'static> = (b"bundled/", b'5', 0o755, b"", "");
        let tools: Entry<'static> = (b"app-tools/", b'5', 0o755, b"", "");
        let set = [program, core, bundled, tools];
        let with = |more: &[Entry<'static>]| -> Vec<Entry<'static>> {
            set.iter().chain(more).cloned().collect()
        };
        let cases: Vec<(&str, Vec<Entry<'static>>, bool, &str)> = vec![
            (
                "no core",
                vec![program, bundled, tools],
                false,
                "holds no pluxy.exe",
            ),
            (
                "no program",
                vec![core, bundled, tools],
                false,
                "holds no pluxy-app-test.exe",
            ),
            (
                "no bundled",
                vec![program, core, tools],
                false,
                "holds no bundled",
            ),
            (
                "no app-tools",
                vec![program, core, bundled],
                false,
                "holds no app-tools",
            ),
            (
                "no uninstaller when required",
                set.to_vec(),
                true,
                "holds no uninstall.exe",
            ),
            (
                "another program",
                with(&[(b"other.exe", b'0', 0o755, b"o", "")]),
                false,
                "not part of a program set",
            ),
            (
                "uninstaller as a folder",
                with(&[(b"uninstall.exe/", b'5', 0o755, b"", "")]),
                false,
                "not part of a program set",
            ),
            (
                "a top folder",
                vec![(b"pluxy Test/pluxy.exe", b'0', 0o755, b"c", "")],
                false,
                "not part of a program set",
            ),
            (
                "the core as a folder",
                vec![
                    program,
                    (b"pluxy.exe/", b'5', 0o755, b"", ""),
                    bundled,
                    tools,
                ],
                false,
                "not part of a program set",
            ),
            (
                "bundled as a file",
                vec![program, core, (b"bundled", b'0', 0o644, b"x", ""), tools],
                false,
                "not part of a program set",
            ),
            (
                "app-tools as a file",
                vec![
                    program,
                    core,
                    bundled,
                    (b"app-tools", b'0', 0o644, b"x", ""),
                ],
                false,
                "not part of a program set",
            ),
            (
                "a link",
                with(&[(b"bundled/l", b'2', 0o777, b"", "/etc/passwd")]),
                false,
                "a link",
            ),
            (
                "a hard link",
                with(&[(b"bundled/h", b'1', 0o644, b"", "pluxy.exe")]),
                false,
                "a link",
            ),
            (
                "a device",
                with(&[(b"bundled/d", b'3', 0o644, b"", "")]),
                false,
                "a link",
            ),
            (
                "dot-dot",
                with(&[(b"bundled/../../evil", b'0', 0o644, b"e", "")]),
                false,
                "plain relative path",
            ),
            (
                "absolute",
                vec![(b"/tmp/evil", b'0', 0o644, b"e", "")],
                false,
                "plain relative path",
            ),
            (
                "setuid",
                with(&[(b"bundled/s", b'0', 0o4755, b"e", "")]),
                false,
                "setuid",
            ),
            (
                "setgid",
                with(&[(b"bundled/s", b'0', 0o2755, b"e", "")]),
                false,
                "setgid",
            ),
            (
                "sticky",
                with(&[(b"bundled/s/", b'5', 0o1755, b"", "")]),
                false,
                "sticky",
            ),
            (
                "an 8.3 name",
                with(&[(b"bundled/PACKAG~1/x", b'0', 0o644, b"e", "")]),
                false,
                "short (8.3) name",
            ),
            (
                "a device name",
                with(&[(b"bundled/CON.txt", b'0', 0o644, b"e", "")]),
                false,
                "Windows cannot hold",
            ),
            (
                "a stream",
                with(&[(b"bundled/a:b", b'0', 0o644, b"e", "")]),
                false,
                "Windows cannot hold",
            ),
            (
                "a trailing dot",
                with(&[(b"bundled/a.", b'0', 0o644, b"e", "")]),
                false,
                "Windows cannot hold",
            ),
            (
                "a backslash",
                with(&[(b"bundled/a\\b", b'0', 0o644, b"e", "")]),
                false,
                "backslash",
            ),
            (
                "case twins",
                with(&[
                    (b"bundled/a.txt", b'0', 0o644, b"1", ""),
                    (b"bundled/A.txt", b'0', 0o644, b"2", ""),
                ]),
                false,
                "differs only in case",
            ),
            (
                "case twins on the way",
                with(&[
                    (b"bundled/x/a", b'0', 0o644, b"1", ""),
                    (b"bundled/X/b", b'0', 0o644, b"2", ""),
                ]),
                false,
                "differs only in case",
            ),
            (
                "sigma twins",
                with(&[
                    ("bundled/\u{3c3}".as_bytes(), b'0', 0o644, b"1", ""),
                    ("bundled/\u{3c2}".as_bytes(), b'0', 0o644, b"2", ""),
                ]),
                false,
                "differs only in case",
            ),
            ("twice", with(&[core]), false, "there twice"),
            ("empty", vec![], false, "holds no"),
        ];
        for (what, entries, req_uninst, want) in cases {
            let tmp = temp(&format!("set-refuse-{}", what.replace(' ', "-")));
            let e = unpack(&targz(&entries)[..], &tmp, EXE, req_uninst).unwrap_err();
            assert!(e.contains(want), "{what}: {e}");
            assert!(!Path::new("/tmp/evil").exists(), "{what}");
            assert!(!tmp.parent().unwrap().join("evil").exists(), "{what}");
            fs::remove_dir_all(&tmp).unwrap();
        }
        let tmp = temp("set-refuse-many");
        let many: Vec<Entry> = (0..MAX_ENTRIES).map(|_| bundled).chain(set).collect();
        assert!(unpack(&targz(&many)[..], &tmp, EXE, false)
            .unwrap_err()
            .contains("more than"));
        assert!(unpack(&b"not gzip"[..], &tmp, EXE, false).is_err());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[cfg(unix)]
    #[test]
    fn a_link_in_the_staging_folder_is_not_followed() {
        let tmp = temp("set-beneath");
        let outside = temp("set-beneath-outside");
        fs::create_dir_all(&outside).unwrap();
        std::os::unix::fs::symlink(&outside, tmp.join("bundled")).unwrap();
        let gz = targz(&[
            (EXE.as_bytes(), b'0', 0o755, b"program", ""),
            (b"pluxy.exe", b'0', 0o755, b"core", ""),
            (b"bundled/index.json", b'0', 0o644, b"index", ""),
            (b"app-tools/index.json", b'0', 0o644, b"tools", ""),
        ]);
        assert!(unpack(&gz[..], &tmp, EXE, false).is_err());
        assert_eq!(fs::read_dir(&outside).unwrap().count(), 0);
        fs::remove_dir_all(&tmp).unwrap();
        fs::remove_dir_all(&outside).unwrap();
    }

    #[test]
    fn a_move_list_naming_anything_but_the_set_is_refused() {
        let ok = Moves::new(".pluxy-update-0123456789abcdef", EXE, false);
        ok.check(EXE).unwrap();
        let ok_nsis = Moves::new(".pluxy-update-0123456789abcdef", EXE, true);
        ok_nsis.check(EXE).unwrap();
        assert_eq!(ok.aside(CORE), ".pluxy-old-0123456789abcdef-pluxy.exe");
        let bad = [
            Moves {
                parts: vec![
                    BUNDLED.into(),
                    APP_TOOLS.into(),
                    CORE.into(),
                    "other.exe".into(),
                ],
                ..ok.clone()
            },
            Moves {
                parts: vec![
                    BUNDLED.into(),
                    APP_TOOLS.into(),
                    CORE.into(),
                    "..\\..\\x".into(),
                ],
                ..ok.clone()
            },
            Moves {
                parts: vec![EXE.into(), CORE.into(), APP_TOOLS.into(), BUNDLED.into()],
                ..ok.clone()
            },
            Moves {
                parts: vec![BUNDLED.into(), CORE.into(), EXE.into()],
                ..ok.clone()
            },
            Moves {
                staging: "..".into(),
                ..ok.clone()
            },
            Moves {
                staging: ".pluxy-update-0123456789ABCDEF".into(),
                ..ok.clone()
            },
            Moves {
                staging: ".pluxy-update-0123456789abcdef\\..".into(),
                ..ok.clone()
            },
        ];
        for m in bad {
            assert!(m.check(EXE).is_err(), "{m:?}");
        }
        assert!(ok.check("other.exe").is_err(), "another program's set");
    }

    pub(crate) struct Stop {
        left: Cell<Option<usize>>,
        fail_at: Option<usize>,
        done: Cell<usize>,
        pub(crate) recorded: std::cell::RefCell<Vec<PathBuf>>,
    }

    impl Stop {
        pub(crate) fn after(n: usize) -> Stop {
            Stop {
                left: Cell::new(Some(n)),
                fail_at: None,
                done: Cell::new(0),
                recorded: Default::default(),
            }
        }
        pub(crate) fn never() -> Stop {
            Stop {
                left: Cell::new(None),
                fail_at: None,
                done: Cell::new(0),
                recorded: Default::default(),
            }
        }
        fn failing(n: usize) -> Stop {
            Stop {
                fail_at: Some(n),
                ..Stop::never()
            }
        }
    }

    impl Ops for Stop {
        fn rename(&self, from: &Path, to: &Path) -> io::Result<()> {
            if self.left.get() == Some(0) {
                return Err(io::Error::other("stopped"));
            }
            let n = self.done.get();
            self.done.set(n + 1);
            if self.fail_at == Some(n) {
                return Err(io::Error::other("in use"));
            }
            self.left.set(self.left.get().map(|l| l - 1));
            real_rename(from, to)
        }
        fn record(&self, _part: &Path, aside: &Path) -> Result<(), String> {
            if self.left.get() == Some(0) {
                return Err("stopped".into());
            }
            self.recorded.borrow_mut().push(aside.to_path_buf());
            Ok(())
        }
    }

    fn real_rename(from: &Path, to: &Path) -> io::Result<()> {
        #[cfg(windows)]
        return super::super::exe::rename(from, to);
        #[cfg(not(windows))]
        {
            if there(to) {
                return Err(io::ErrorKind::AlreadyExists.into());
            }
            fs::rename(from, to)
        }
    }

    fn staged(tmp: &Path, kind: &str) -> (PathBuf, PathBuf, Pending) {
        let (folder, dir) = (tmp.join("app"), tmp.join("updates"));
        set(&folder, "old");
        let from = Pinned {
            version: "0.1.0".into(),
            sha256: digest(&folder, EXE).unwrap(),
        };
        let kept = super::super::kept_path(&dir, &from);
        fs::create_dir_all(&kept).unwrap();
        copy(&folder, &kept, EXE).unwrap();
        let m = Moves::new(".pluxy-update-00112233aabbccdd", EXE, false);
        set(&folder.join(&m.staging), "new");
        let to = Pinned {
            version: "0.2.0".into(),
            sha256: digest(&folder.join(&m.staging), EXE).unwrap(),
        };
        let p = Pending {
            format: 1,
            kind: kind.into(),
            from,
            to,
            installed: folder.clone(),
            nonce: "n".into(),
            moves: Some(m),
        };
        super::super::write_json(&dir.join("pending.json"), &p).unwrap();
        (folder, dir, p)
    }

    fn putting_back(tmp: &Path, hex: &str) -> (PathBuf, PathBuf, Pending, Pending) {
        let (folder, dir, update) = staged(tmp, "update");
        apply(
            &Stop::never(),
            &folder,
            update.moves.as_ref().unwrap(),
            None,
        )
        .unwrap();
        let m = Moves::new(&format!("{STAGING}{hex}"), EXE, false);
        let kept = super::super::kept_path(&dir, &update.from);
        fs::create_dir(folder.join(&m.staging)).unwrap();
        copy(&kept, &folder.join(&m.staging), EXE).unwrap();
        let p = Pending {
            kind: "put-back".into(),
            from: update.to.clone(),
            to: update.from.clone(),
            moves: Some(m),
            ..update.clone()
        };
        super::super::write_json(&dir.join("pending.json"), &p).unwrap();
        (folder, dir, update, p)
    }

    fn names(folder: &Path) -> Vec<String> {
        let mut v: Vec<String> = fs::read_dir(folder)
            .unwrap()
            .map(|e| e.unwrap().file_name().to_string_lossy().into_owned())
            .collect();
        v.sort();
        v
    }

    #[test]
    fn a_replace_moves_each_part_aside_and_the_new_one_in() {
        let tmp = temp("set-apply");
        let (folder, _, p) = staged(&tmp, "update");
        let m = p.moves.as_ref().unwrap();
        let ops = Stop::never();
        apply(&ops, &folder, m, None).unwrap();
        assert_eq!(digest(&folder, EXE).unwrap(), p.to.sha256);
        let asides: Vec<PathBuf> = base_parts(EXE)
            .iter()
            .map(|x| folder.join(m.aside(x)))
            .collect();
        assert_eq!(*ops.recorded.borrow(), asides);
        assert!(names(&folder.join(&m.staging)).is_empty());
        assert!(unresolved(&folder, m));
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_crash_part_way_is_undone_at_the_next_start() {
        for n in 0..=6 {
            let tmp = temp(&format!("set-crash-{n}"));
            let (folder, dir, p) = staged(&tmp, "update");
            let m = p.moves.as_ref().unwrap();
            let e = apply(
                &Stop::after(n),
                &folder,
                m,
                Some(&super::super::kept_path(&dir, &p.from)),
            );
            assert!(e.is_err(), "{n}");
            let r = recover(
                &Stop::never(),
                &dir,
                &p,
                &folder,
                EXE,
                "0.1.0",
                &folder.join(EXE),
            );
            assert_eq!(r, Recovery::Undone, "{n}");
            assert_eq!(digest(&folder, EXE).unwrap(), p.from.sha256, "{n}");
            assert!(!dir.join("pending.json").exists(), "{n}");
            assert!(!unresolved(&folder, m), "{n}");
            assert_eq!(
                digest(&folder.join(&m.staging), EXE).unwrap(),
                p.to.sha256,
                "{n}"
            );
            fs::remove_dir_all(&tmp).unwrap();
        }
    }

    #[test]
    fn a_crash_while_undoing_is_undone_at_the_start_after() {
        for n in 0..=5 {
            let tmp = temp(&format!("set-crash-undo-{n}"));
            let (folder, dir, p) = staged(&tmp, "update");
            let m = p.moves.as_ref().unwrap();
            let _ = apply(&Stop::after(6), &folder, m, None);
            let r = recover(
                &Stop::after(n),
                &dir,
                &p,
                &folder,
                EXE,
                "0.1.0",
                &folder.join(EXE),
            );
            assert!(matches!(r, Recovery::Left(_)), "{n}: {r:?}");
            assert!(dir.join("pending.json").exists(), "{n}");
            let r = recover(
                &Stop::never(),
                &dir,
                &p,
                &folder,
                EXE,
                "0.1.0",
                &folder.join(EXE),
            );
            assert_eq!(r, Recovery::Undone, "{n}");
            assert_eq!(digest(&folder, EXE).unwrap(), p.from.sha256, "{n}");
            fs::remove_dir_all(&tmp).unwrap();
        }
    }

    #[test]
    fn a_part_that_cannot_be_moved_undoes_the_others() {
        for n in 0..=7 {
            let tmp = temp(&format!("set-busy-{n}"));
            let (folder, dir, p) = staged(&tmp, "update");
            let m = p.moves.as_ref().unwrap();
            let kept = super::super::kept_path(&dir, &p.from);
            assert!(
                apply(&Stop::failing(n), &folder, m, Some(&kept)).is_err(),
                "{n}"
            );
            assert_eq!(digest(&folder, EXE).unwrap(), p.from.sha256, "{n}");
            assert!(!unresolved(&folder, m), "{n}");
            fs::remove_dir_all(&tmp).unwrap();
        }
    }

    #[test]
    fn only_the_earlier_versions_own_program_undoes() {
        let tmp = temp("set-crash-who");
        let (folder, dir, p) = staged(&tmp, "update");
        let m = p.moves.as_ref().unwrap();
        let _ = apply(&Stop::after(2), &folder, m, None);
        let mixed = digest(&folder, EXE).unwrap();
        let r = recover(
            &Stop::never(),
            &dir,
            &p,
            &folder,
            EXE,
            "0.2.0",
            &folder.join(EXE),
        );
        assert_eq!(r, Recovery::Nothing);
        let other = tmp.join("other.exe");
        fs::write(&other, b"program 0.1.0, another build").unwrap();
        let r = recover(&Stop::never(), &dir, &p, &folder, EXE, "0.1.0", &other);
        assert!(matches!(r, Recovery::Left(_)), "{r:?}");
        assert_eq!(digest(&folder, EXE).unwrap(), mixed, "nothing moved");
        assert!(dir.join("pending.json").exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_changed_aside_is_not_put_back() {
        let tmp = temp("set-crash-changed");
        let (folder, dir, p) = staged(&tmp, "update");
        let m = p.moves.as_ref().unwrap();
        let _ = apply(&Stop::after(6), &folder, m, None);
        let aside = folder.join(m.aside(CORE));
        fs::write(&aside, b"someone else's").unwrap();
        let r = recover(
            &Stop::never(),
            &dir,
            &p,
            &folder,
            EXE,
            "0.1.0",
            &folder.join(EXE),
        );
        assert!(
            matches!(&r, Recovery::Left(e) if e.contains("not the kept copy")),
            "{r:?}"
        );
        assert_eq!(fs::read(&aside).unwrap(), b"someone else's");
        assert_eq!(fs::read(folder.join(CORE)).unwrap(), b"core new");
        assert!(dir.join("pending.json").exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn another_installs_record_or_a_bad_one_is_left_alone() {
        let tmp = temp("set-other");
        let (folder, dir, p) = staged(&tmp, "update");
        let m = p.moves.clone().unwrap();
        let _ = apply(&Stop::after(2), &folder, &m, None);
        let mixed = digest(&folder, EXE).unwrap();
        let elsewhere = tmp.join("elsewhere");
        fs::create_dir(&elsewhere).unwrap();
        let r = recover(
            &Stop::never(),
            &dir,
            &p,
            &elsewhere,
            EXE,
            "0.1.0",
            &folder.join(EXE),
        );
        assert_eq!(r, Recovery::Nothing);
        for bad in [
            Moves {
                parts: vec![
                    BUNDLED.into(),
                    APP_TOOLS.into(),
                    CORE.into(),
                    "other.exe".into(),
                ],
                ..m.clone()
            },
            Moves {
                staging: "..".into(),
                ..m.clone()
            },
        ] {
            let q = Pending {
                moves: Some(bad),
                ..p.clone()
            };
            let r = recover(
                &Stop::never(),
                &dir,
                &q,
                &folder,
                EXE,
                "0.1.0",
                &folder.join(EXE),
            );
            assert!(matches!(r, Recovery::Left(_)), "{r:?}");
        }
        let q = Pending {
            kind: "something".into(),
            ..p.clone()
        };
        assert!(matches!(
            recover(
                &Stop::never(),
                &dir,
                &q,
                &folder,
                EXE,
                "0.1.0",
                &folder.join(EXE)
            ),
            Recovery::Left(_)
        ));
        assert_eq!(digest(&folder, EXE).unwrap(), mixed);
        assert!(unresolved(&folder, &m));
        assert!(dir.join("pending.json").exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_put_back_that_stops_part_way_is_finished() {
        for n in 0..=8 {
            let tmp = temp(&format!("set-putback-{n}"));
            let (folder, dir, update, p) = putting_back(&tmp, "44556677eeff0011");
            let m = p.moves.clone().unwrap();
            let r = apply(&Stop::after(n), &folder, &m, None);
            assert_eq!(r.is_ok(), n == 8, "{n}");
            if n == 7 {
                assert!(!folder.join(EXE).exists());
                fs::remove_dir_all(&tmp).unwrap();
                continue;
            }
            let running = if n < 7 { "0.2.0" } else { "0.1.0" };
            let r = recover(
                &Stop::never(),
                &dir,
                &p,
                &folder,
                EXE,
                running,
                &folder.join(EXE),
            );
            assert_eq!(r, Recovery::PutBack, "{n}");
            assert_eq!(digest(&folder, EXE).unwrap(), update.from.sha256, "{n}");
            assert!(!dir.join("pending.json").exists(), "{n}");
            fs::remove_dir_all(&tmp).unwrap();
        }
    }

    #[test]
    fn a_put_back_part_that_is_not_the_kept_ones_is_not_moved_in() {
        let tmp = temp("set-putback-changed");
        let (folder, dir, _, p) = putting_back(&tmp, "8899aabbccddeeff");
        let m = p.moves.clone().unwrap();
        fs::write(folder.join(&m.staging).join(CORE), b"someone else's").unwrap();
        let r = recover(
            &Stop::never(),
            &dir,
            &p,
            &folder,
            EXE,
            "0.2.0",
            &folder.join(EXE),
        );
        assert!(
            matches!(&r, Recovery::Left(e) if e.contains("not the kept copy")),
            "{r:?}"
        );
        assert_eq!(fs::read(folder.join(CORE)).unwrap(), b"core new");
        assert!(dir.join("pending.json").exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn an_unresolved_record_keeps_its_staging_and_asides() {
        let tmp = temp("set-in-use");
        let (folder, _, p) = staged(&tmp, "update");
        let m = p.moves.as_ref().unwrap();
        let v = in_use(&p);
        assert_eq!(v[0], folder.join(&m.staging));
        for part in base_parts(EXE) {
            assert!(v.contains(&folder.join(m.aside(part))), "{part}");
        }
        fs::remove_dir_all(&tmp).unwrap();
    }
    #[test]
    fn a_put_back_part_already_in_place_that_changed_stops_it() {
        let tmp = temp("set-putback-in-place");
        let (folder, dir, _, p) = putting_back(&tmp, "0011223344556677");
        let m = p.moves.clone().unwrap();
        assert!(apply(&Stop::after(2), &folder, &m, None).is_err());
        fs::write(folder.join("bundled/index.json"), b"changed").unwrap();
        let r = recover(
            &Stop::never(),
            &dir,
            &p,
            &folder,
            EXE,
            "0.2.0",
            &folder.join(EXE),
        );
        assert!(
            matches!(&r, Recovery::Left(e) if e.contains("not the kept copy's bundled")),
            "{r:?}"
        );
        assert_eq!(fs::read(folder.join(CORE)).unwrap(), b"core new");
        assert!(dir.join("pending.json").exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_put_back_is_left_to_its_own_versions() {
        let tmp = temp("set-putback-other");
        let (folder, dir, _, p) = putting_back(&tmp, "8877665544332211");
        let m = p.moves.clone().unwrap();
        assert!(apply(&Stop::after(2), &folder, &m, None).is_err());
        let mixed = digest(&folder, EXE).unwrap();
        let r = recover(
            &Stop::never(),
            &dir,
            &p,
            &folder,
            EXE,
            "0.3.0",
            &folder.join(EXE),
        );
        assert_eq!(r, Recovery::Nothing);
        assert_eq!(digest(&folder, EXE).unwrap(), mixed, "nothing moved");
        assert!(dir.join("pending.json").exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_kept_set_that_changed_undoes_nothing() {
        let tmp = temp("set-kept-changed");
        let (folder, dir, p) = staged(&tmp, "update");
        let m = p.moves.as_ref().unwrap();
        let _ = apply(&Stop::after(2), &folder, m, None);
        let mixed = digest(&folder, EXE).unwrap();
        let kept = super::super::kept_path(&dir, &p.from);
        fs::write(kept.join(CORE), b"core changed").unwrap();
        let r = recover(
            &Stop::never(),
            &dir,
            &p,
            &folder,
            EXE,
            "0.1.0",
            &folder.join(EXE),
        );
        assert!(
            matches!(&r, Recovery::Left(e) if e.contains("pinned digest")),
            "{r:?}"
        );
        assert_eq!(digest(&folder, EXE).unwrap(), mixed, "nothing moved");
        assert!(dir.join("pending.json").exists());
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn an_unfinished_record_refuses_a_new_one() {
        let tmp = temp("set-open-record");
        let (folder, dir, p) = staged(&tmp, "update");
        let m = p.moves.clone().unwrap();
        let open = || super::super::open_record(&dir, &folder);
        open().unwrap();
        let elsewhere = Pending {
            installed: tmp.join("elsewhere"),
            ..p.clone()
        };
        super::super::write_json(&dir.join("pending.json"), &elsewhere).unwrap();
        assert!(open().unwrap_err().contains("Another copy of pluxy"));
        let no_list = Pending {
            moves: None,
            ..p.clone()
        };
        super::super::write_json(&dir.join("pending.json"), &no_list).unwrap();
        assert!(open().unwrap_err().contains("left parts"));
        super::super::write_json(&dir.join("pending.json"), &p).unwrap();
        let _ = apply(&Stop::after(2), &folder, &m, None);
        assert!(open().unwrap_err().contains("left parts"));
        fs::remove_file(dir.join("pending.json")).unwrap();
        open().unwrap();
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_failed_replace_keeps_its_record_only_while_parts_are_aside() {
        let tmp = temp("set-failed");
        let (folder, dir, p) = staged(&tmp, "update");
        let m = p.moves.clone().unwrap();
        let record = dir.join("pending.json");
        super::super::failed(&dir, &p);
        assert!(!record.exists(), "nothing aside");
        super::super::write_json(&record, &p).unwrap();
        let _ = apply(&Stop::after(2), &folder, &m, None);
        super::super::failed(&dir, &p);
        assert!(record.exists(), "a part aside");
        let no_list = Pending {
            moves: None,
            ..p.clone()
        };
        super::super::failed(&dir, &no_list);
        assert!(!record.exists(), "no move list (Linux, macOS)");
        fs::remove_dir_all(&tmp).unwrap();
    }

    #[test]
    fn a_start_says_what_its_recovery_left() {
        let tmp = temp("set-recovered");
        let (folder, _, update) = staged(&tmp, "update");
        let say = |r: &Recovery, p: &Pending, running: &str| {
            super::super::recovered(r, p, running, &folder)
        };
        assert_eq!(say(&Recovery::Nothing, &update, "0.1.0"), (None, None));
        assert_eq!(say(&Recovery::Undone, &update, "0.1.0"), (None, None));
        let (last, held) = say(&Recovery::Left("a part changed".into()), &update, "0.1.0");
        let last = last.unwrap();
        assert!(
            last.contains("a part changed") && last.contains("still aside"),
            "{last}"
        );
        assert!(held.unwrap().contains("a part changed"));
        let put_back = Pending {
            kind: "put-back".into(),
            from: update.to.clone(),
            to: update.from.clone(),
            ..update.clone()
        };
        let (last, held) = say(&Recovery::PutBack, &put_back, "0.1.0");
        assert!(last.unwrap().contains("0.1.0 was put back"));
        assert_eq!(held, None);
        let (last, held) = say(&Recovery::PutBack, &put_back, "0.2.0");
        assert!(last.is_some());
        assert!(held.unwrap().contains("restart the app"));
        fs::remove_dir_all(&tmp).unwrap();
    }
}
