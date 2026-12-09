use super::{check_owned, Pinned};
use std::ffi::OsString;
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use tauri::{AppHandle, Manager};

pub(super) const TARGET: &str = "linux-x86_64-appimage";
pub(super) const SUFFIX: &str = ".AppImage";
pub(super) const WHAT: &str = "AppImage";
pub(super) const DIGEST: &str = "SHA-256";

pub fn is_appimage(bytes: &[u8]) -> bool {
    bytes.len() >= 11 && bytes[..4] == *b"\x7fELF" && bytes[8..11] == *b"AI\x02"
}

pub(super) fn provenance(app: &AppHandle) -> Result<PathBuf, String> {
    use tauri::utils::config::BundleType;
    match tauri::utils::platform::bundle_type() {
        Some(BundleType::AppImage) => {}
        Some(BundleType::Deb) => {
            return Err("This copy of pluxy was installed from a .deb package. Update it with your \
                 package manager (for example `sudo apt install ./<new package>.deb`), not from here."
                .into())
        }
        Some(BundleType::Rpm) => {
            return Err("This copy of pluxy was installed from an .rpm package. Update it with your \
                 package manager (for example `sudo dnf upgrade` or `sudo rpm -U <new package>.rpm`), \
                 not from here."
                .into())
        }
        _ => {
            return Err("This copy of pluxy is not an AppImage, the only kind this updater can \
                 replace (its install format is unknown). Install the new version the way you \
                 installed this one."
                .into())
        }
    }
    let appimage = env_appimage(app)
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
        .ok_or("This AppImage does not say where it is (APPIMAGE is not set). Install the new version by hand.")?;
    check_owned(&appimage, false)?;
    let parent = appimage.parent().ok_or("The AppImage has no folder.")?;
    check_owned(parent, true)?;
    let mut head = [0u8; 16];
    fs::File::open(&appimage)
        .and_then(|mut f| f.read_exact(&mut head))
        .map_err(|e| format!("{}: {e}", appimage.display()))?;
    if !is_appimage(&head) {
        return Err(format!(
            "{} is not a type-2 AppImage; install the new version by hand.",
            appimage.display()
        ));
    }
    let inside = env_appdir(app)
        .map(PathBuf::from)
        .and_then(|d| d.canonicalize().ok())
        .zip(
            std::env::current_exe()
                .ok()
                .and_then(|e| e.canonicalize().ok()),
        )
        .is_some_and(|(d, exe)| exe.starts_with(d));
    if !inside {
        return Err(
            "This program is not running from its AppImage; install the new version by hand."
                .into(),
        );
    }
    Ok(appimage)
}

fn env_appimage(app: &AppHandle) -> Option<OsString> {
    app.env().appimage
}

fn env_appdir(app: &AppHandle) -> Option<OsString> {
    app.env().appdir
}

pub(super) fn here(app: &AppHandle) -> Option<PathBuf> {
    env_appimage(app).map(PathBuf::from)
}

fn read_head(f: &mut fs::File) -> std::io::Result<([u8; 11], usize)> {
    let mut head = [0u8; 11];
    let mut read = 0;
    while read < head.len() {
        let n = f.read(&mut head[read..])?;
        if n == 0 {
            break;
        }
        read += n;
    }
    Ok((head, read))
}

fn stream_sha256(f: &mut fs::File, head: &[u8]) -> std::io::Result<String> {
    let mut h = <sha2::Sha256 as sha2::Digest>::new();
    sha2::Digest::update(&mut h, head);
    let mut buf = vec![0u8; 1 << 16];
    loop {
        let n = f.read(&mut buf)?;
        if n == 0 {
            break;
        }
        sha2::Digest::update(&mut h, &buf[..n]);
    }
    Ok(crate::artifact::hex(&sha2::Digest::finalize(h)))
}

pub(super) fn digest(path: &Path) -> Result<String, String> {
    let mut f = fs::File::open(path).map_err(|e| format!("{}: {e}", path.display()))?;
    stream_sha256(&mut f, &[]).map_err(|e| format!("{}: {e}", path.display()))
}

pub(super) fn copy_new(from: &Path, to: &Path) -> Result<(), String> {
    let mut r = fs::File::open(from).map_err(|e| format!("{}: {e}", from.display()))?;
    crate::managed::write_private_from(to, &mut r).map_err(|e| format!("{}: {e}", to.display()))
}

pub(super) fn remove(path: &Path) {
    let _ = fs::remove_file(path);
}

pub(super) struct Staged {
    digest: String,
    path: PathBuf,
}

impl Staged {
    pub(super) fn digest(&self) -> &str {
        &self.digest
    }
}

pub(super) fn stage(
    _installed: &Path,
    downloaded: &Path,
    digest: &str,
    _version: &str,
    _dir: &Path,
) -> Result<Staged, String> {
    let mut f = fs::File::open(downloaded).map_err(|e| format!("{}: {e}", downloaded.display()))?;
    let (head, read) = read_head(&mut f).map_err(|e| format!("{}: {e}", downloaded.display()))?;
    if !is_appimage(&head[..read]) {
        return Err("The update is not a type-2 AppImage.".into());
    }
    Ok(Staged {
        digest: digest.to_string(),
        path: downloaded.to_path_buf(),
    })
}

pub(super) fn stage_kept(
    _installed: &Path,
    kept: &Path,
    pin: &Pinned,
    _dir: &Path,
) -> Result<Staged, String> {
    let mut f =
        fs::File::open(kept).map_err(|e| format!("the kept copy {}: {e}", kept.display()))?;
    let (head, read) =
        read_head(&mut f).map_err(|e| format!("the kept copy {}: {e}", kept.display()))?;
    if !is_appimage(&head[..read]) {
        return Err(format!("the kept copy {} changed", kept.display()));
    }
    let digest = stream_sha256(&mut f, &head[..read])
        .map_err(|e| format!("the kept copy {}: {e}", kept.display()))?;
    if digest != pin.sha256 {
        return Err(format!("the kept copy {} changed", kept.display()));
    }
    Ok(Staged {
        digest: pin.sha256.clone(),
        path: kept.to_path_buf(),
    })
}

pub(super) fn swap_in(installed: &Path, staged: Staged, _dir: &Path) -> Result<(), String> {
    replace(installed, &staged.path, &staged.digest)
}

pub(super) fn program(installed: &Path) -> PathBuf {
    installed.to_path_buf()
}

/// Run without FUSE (APPIMAGE_EXTRACT_AND_RUN) it would unpack into the folder this one's
/// runtime, its parent, deletes once this process ends.
pub(super) fn restart_after() -> i32 {
    let extracted = std::env::var_os("APPDIR")
        .map(PathBuf::from)
        .and_then(|d| {
            d.file_name()
                .map(|n| n.to_string_lossy().starts_with("appimage_extracted_"))
        })
        .unwrap_or(false);
    if extracted {
        unsafe { libc::getppid() }
    } else {
        std::process::id() as i32
    }
}

fn replace(appimage: &Path, source: &Path, expected: &str) -> Result<(), String> {
    use sha2::Digest;
    use std::os::unix::fs::{OpenOptionsExt, PermissionsExt};
    let parent = appimage.parent().ok_or("The AppImage has no folder.")?;
    let mode = fs::metadata(appimage).map_or(0o755, |m| m.permissions().mode() & 0o755);
    let mut src = fs::File::open(source).map_err(|e| format!("{}: {e}", source.display()))?;
    let mut nonce = [0u8; 8];
    getrandom::fill(&mut nonce).map_err(|e| e.to_string())?;
    let tmp = parent.join(format!(".pluxy-update-{}", crate::artifact::hex(&nonce)));
    let written: Result<(), String> = (|| {
        let mut f = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o700)
            .open(&tmp)
            .map_err(|e| format!("{}: {e}", appimage.display()))?;
        let mut out = crate::archive::HashingWriter {
            inner: &mut f,
            hash: sha2::Sha256::new(),
            size: 0,
        };
        std::io::copy(&mut src, &mut out).map_err(|e| format!("{}: {e}", appimage.display()))?;
        let crate::archive::HashingWriter { hash, .. } = out;
        let got = crate::artifact::hex(&hash.finalize());
        if got != expected {
            return Err(format!("{} changed while it was staged.", source.display()));
        }
        f.set_permissions(fs::Permissions::from_mode(mode | 0o700))
            .map_err(|e| format!("{}: {e}", appimage.display()))?;
        f.sync_all()
            .map_err(|e| format!("{}: {e}", appimage.display()))?;
        fs::rename(&tmp, appimage).map_err(|e| format!("{}: {e}", appimage.display()))
    })();
    if let Err(e) = written {
        let _ = fs::remove_file(&tmp);
        return Err(e);
    }
    let _ = fs::File::open(parent).and_then(|d| d.sync_all());
    Ok(())
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;

    pub(crate) fn fixture(tmp: &Path, v: &str) -> PathBuf {
        let image = tmp.join("app.AppImage");
        let mut b = b"\x7fELF\x02\x01\x01\x00AI\x02\x00\x00\x00\x00\x00".to_vec();
        b.extend_from_slice(v.as_bytes());
        fs::write(&image, b).unwrap();
        image
    }

    pub(crate) fn tamper(path: &Path) {
        let mut b = fs::read(path).unwrap();
        b.push(0);
        fs::write(path, b).unwrap();
    }

    #[test]
    fn only_a_type_2_appimage_header_counts() {
        assert!(is_appimage(
            b"\x7fELF\x02\x01\x01\x00AI\x02\x00\x00\x00\x00\x00"
        ));
        assert!(!is_appimage(
            b"\x7fELF\x02\x01\x01\x00AI\x01\x00\x00\x00\x00\x00"
        ));
        assert!(!is_appimage(
            b"\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00"
        ));
        assert!(!is_appimage(b"\x1f\x8b\x08\x00"));
    }

    #[test]
    fn replace_is_one_rename_with_the_old_permissions() {
        use std::os::unix::fs::PermissionsExt;
        let tmp = super::super::tests::temp("replace");
        let src_dir = super::super::tests::temp("replace-src");
        let src = src_dir.join("new.AppImage");
        fs::write(&src, b"new").unwrap();
        let image = tmp.join("app.AppImage");
        fs::write(&image, b"old").unwrap();
        fs::set_permissions(&image, fs::Permissions::from_mode(0o750)).unwrap();
        replace(&image, &src, &super::super::sha256(b"new")).unwrap();
        assert_eq!(fs::read(&image).unwrap(), b"new");
        assert_eq!(
            fs::metadata(&image).unwrap().permissions().mode() & 0o777,
            0o750
        );
        assert_eq!(fs::read_dir(&tmp).unwrap().count(), 1);
        let err = replace(&image, &src, &super::super::sha256(b"other")).unwrap_err();
        assert!(err.contains("changed while it was staged"), "{err}");
        assert_eq!(fs::read(&image).unwrap(), b"new");
        assert_eq!(fs::read_dir(&tmp).unwrap().count(), 1);
        fs::remove_dir_all(&tmp).unwrap();
        fs::remove_dir_all(&src_dir).unwrap();
    }
}
