use super::*;
use std::fs;
use std::os::windows::fs::OpenOptionsExt;
use std::path::{Path, PathBuf};
use std::process::Command;
use windows_sys::Win32::Storage::FileSystem::{
    FILE_FLAG_BACKUP_SEMANTICS, FILE_FLAG_OPEN_REPARSE_POINT, FILE_READ_ATTRIBUTES, READ_CONTROL,
    WRITE_DAC,
};

pub(crate) struct Temp(pub(crate) PathBuf);

impl Drop for Temp {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

pub(crate) fn temp() -> Temp {
    let d = std::env::temp_dir().join(format!("pluxy-private-{}", crate::managed::random_key()));
    fs::create_dir(&d).unwrap();
    Temp(d)
}

pub(crate) fn open(p: &Path) -> File {
    fs::OpenOptions::new()
        .access_mode(FILE_READ_ATTRIBUTES | READ_CONTROL | WRITE_DAC)
        .custom_flags(FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT)
        .open(p)
        .unwrap_or_else(|e| panic!("{}: {e}", p.display()))
}

pub(crate) fn private(p: &Path) -> bool {
    is_private(&open(p)).unwrap()
}

pub(crate) fn icacls(p: &Path, args: &[&str]) -> bool {
    let out = Command::new("icacls").arg(p).args(args).output().unwrap();
    if !out.status.success() {
        eprintln!(
            "icacls {} {args:?}: {}{}",
            p.display(),
            String::from_utf8_lossy(&out.stdout),
            String::from_utf8_lossy(&out.stderr)
        );
    }
    out.status.success()
}

pub(crate) fn readable_by_everyone(p: &Path) {
    assert!(icacls(p, &["/grant", "*S-1-1-0:(R)"]));
}

pub(crate) fn junction(target: &Path, link: &Path) {
    let out = Command::new("cmd")
        .args(["/C", "mklink", "/J"])
        .arg(link)
        .arg(target)
        .output()
        .unwrap();
    assert!(
        out.status.success(),
        "mklink /J: {}{}",
        String::from_utf8_lossy(&out.stdout),
        String::from_utf8_lossy(&out.stderr)
    );
}

#[test]
fn a_folder_and_a_file_made_private_follow_the_rule() {
    let t = temp();
    let dir = t.0.join("dir");
    fs::create_dir(&dir).unwrap();
    assert!(!private(&dir));
    make_private_dir(&dir).unwrap();
    assert!(private(&dir));
    let file = dir.join("f");
    fs::write(&file, b"x").unwrap();
    assert!(!private(&file));
    make_private(&open(&file), false).unwrap();
    assert!(private(&file));
    assert!(owned(&open(&file)).unwrap());
}

#[test]
fn what_is_made_with_the_private_descriptor_is_private_from_the_start() {
    use windows_sys::Win32::Security::SECURITY_ATTRIBUTES;
    use windows_sys::Win32::Storage::FileSystem::CreateDirectoryW;
    let t = temp();
    let dir = t.0.join("made");
    let p = Private::new(true).unwrap();
    let sa = SECURITY_ATTRIBUTES {
        nLength: std::mem::size_of::<SECURITY_ATTRIBUTES>() as u32,
        lpSecurityDescriptor: p.descriptor(),
        bInheritHandle: 0,
    };
    let name: Vec<u16> = std::os::windows::ffi::OsStrExt::encode_wide(dir.as_os_str())
        .chain([0])
        .collect();
    assert_ne!(unsafe { CreateDirectoryW(name.as_ptr(), &sa) }, 0);
    assert!(private(&dir));
}

#[test]
fn an_allow_entry_for_anyone_else_is_not_private_inherit_only_included() {
    let t = temp();
    for (name, grant) in [
        ("plain", "*S-1-1-0:(R)"),
        ("inherit-only", "*S-1-1-0:(OI)(CI)(IO)(R)"),
        ("users", "*S-1-5-32-545:(RX)"),
    ] {
        let dir = t.0.join(name);
        fs::create_dir(&dir).unwrap();
        make_private_dir(&dir).unwrap();
        assert!(private(&dir), "{name}");
        assert!(icacls(&dir, &["/grant", grant]), "{name}");
        assert!(!private(&dir), "{name}");
        make_private_dir(&dir).unwrap();
        assert!(private(&dir), "{name}");
    }
}

#[test]
fn deny_entries_are_ignored() {
    let t = temp();
    let dir = t.0.join("dir");
    fs::create_dir(&dir).unwrap();
    make_private_dir(&dir).unwrap();
    let held = open(&dir);
    assert!(icacls(&dir, &["/deny", "*S-1-1-0:(W)"]));
    assert!(is_private(&held).unwrap());
}

#[test]
fn a_list_that_takes_its_folders_entries_is_not_private() {
    let t = temp();
    let dir = t.0.join("dir");
    fs::create_dir(&dir).unwrap();
    make_private_dir(&dir).unwrap();
    assert!(icacls(&dir, &["/inheritance:e"]));
    assert!(!private(&dir));
}

#[test]
fn a_link_is_refused_and_what_it_names_left_alone() {
    let t = temp();
    let target = t.0.join("target");
    fs::create_dir(&target).unwrap();
    let link = t.0.join("link");
    junction(&target, &link);
    let e = make_private_dir(&link).unwrap_err();
    assert_eq!(e.kind(), io::ErrorKind::InvalidInput, "{e}");
    assert!(!private(&target));
    let file = t.0.join("file");
    fs::write(&file, b"x").unwrap();
    assert!(make_private_dir(&file).is_err());
}

#[test]
fn another_owner_is_refused_never_taken_over() {
    let t = temp();
    let dir = t.0.join("dir");
    fs::create_dir(&dir).unwrap();
    make_private_dir(&dir).unwrap();
    if !icacls(&dir, &["/setowner", "*S-1-5-19"]) {
        eprintln!("SKIPPED: this account cannot give a folder to another owner");
        return;
    }
    assert!(!owned(&open(&dir)).unwrap());
    assert!(!private(&dir));
    let e = make_private(&open(&dir), true).unwrap_err();
    assert_eq!(e.kind(), io::ErrorKind::PermissionDenied, "{e}");
    assert!(make_private_dir(&dir).is_err());
    assert!(!owned(&open(&dir)).unwrap());
}

#[test]
fn a_folder_that_forbids_setting_access_lists_refuses_private_folders() {
    let t = temp();
    assert!(icacls(&t.0, &["/deny", "*S-1-3-4:(OI)(CI)(IO)(WDAC)"]));
    let e = create_private_dir_all(&t.0.join("x").join("y")).unwrap_err();
    assert_eq!(e.kind(), io::ErrorKind::PermissionDenied, "{e}");
    assert!(fs::symlink_metadata(t.0.join("x")).is_err());
    let open = temp();
    create_private_dir_all(&open.0.join("x").join("y")).unwrap();
    assert!(private(&open.0.join("x")) && private(&open.0.join("x").join("y")));
}

#[test]
fn a_folder_made_by_someone_else_meanwhile_is_checked_before_use() {
    let t = temp();
    let elsewhere = t.0.join("elsewhere");
    fs::create_dir(&elsewhere).unwrap();
    let raced = t.0.join("x");
    let set = |f: Box<dyn FnMut(&Path)>| BEFORE_CREATE.with(|h| *h.borrow_mut() = Some(f));
    let (r, e) = (raced.clone(), elsewhere.clone());
    set(Box::new(move |dir| {
        if dir == r {
            junction(&e, &r);
        }
    }));
    let err = create_private_dir_all(&raced.join("y")).unwrap_err();
    assert_eq!(err.kind(), io::ErrorKind::InvalidInput, "{err}");
    assert!(fs::read_dir(&elsewhere).unwrap().next().is_none());
    assert!(!private(&elsewhere));
    fs::remove_dir(&raced).unwrap();
    let r = raced.clone();
    set(Box::new(move |dir| {
        if dir == r {
            fs::create_dir(&r).unwrap();
        }
    }));
    create_private_dir_all(&raced.join("y")).unwrap();
    BEFORE_CREATE.with(|h| *h.borrow_mut() = None);
    assert!(private(&raced) && private(&raced.join("y")));
}

#[test]
fn a_new_private_file_is_private_as_made_at_any_path_length() {
    let t = temp();
    let plain = t.0.join("plain");
    fs::write(&plain, b"").unwrap();
    assert!(!private(&plain));
    let file = t.0.join("file");
    drop(create_new_private(&file).unwrap());
    assert!(private(&file));
    assert_eq!(
        create_new_private(&file).unwrap_err().kind(),
        io::ErrorKind::AlreadyExists
    );
    let deep = t.0.join("d".repeat(200));
    let long = deep.join("e".repeat(60));
    create_private_dir_all(&long).unwrap();
    assert!(private(&deep) && private(&long));
    let inside = long.join("file");
    assert!(inside.as_os_str().len() > 260, "{}", inside.display());
    drop(create_new_private(&inside).unwrap());
    assert!(private(&inside));
}
