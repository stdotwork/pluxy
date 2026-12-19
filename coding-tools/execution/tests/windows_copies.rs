use std::fs;
use std::path::Path;

mod copies;

use copies::{closing, items, key, tokens};

const APP_SOURCES: &str = "../../desktop/src-tauri/src";

const PRIVATE_WINDOWS: &[&str] = &["crate", ":", ":", "private_windows", ":", ":"];

const SHARED: &[&str] = &[
    "struct TokenSid",
    "impl TokenSid",
    "struct System",
    "impl System",
    "struct Local",
    "impl Local",
    "fn owner_accepted",
    "fn private_acl",
    "fn acl_of",
    "fn ok",
    "fn handle",
    "fn win32",
    "const ACCESS_ALLOWED",
    "const ACCESS_DENIED",
    "const SD_REVISION",
];

fn windows_imp(files: &str) -> Vec<String> {
    let t = tokens(files);
    let cfg_windows = ["#", "[", "cfg", "(", "windows", ")", "]"];
    let open = (7..t.len().saturating_sub(2))
        .find(|&i| {
            t[i] == "mod"
                && t[i + 1] == "imp"
                && t[i + 2] == "{"
                && t[i - 7..i].iter().eq(cfg_windows.iter())
        })
        .expect("pluxy-files has no windows `mod imp`")
        + 2;
    t[open + 1..closing(&t, open)].to_vec()
}

fn drift(files: &str, private_windows: &str) -> Vec<String> {
    let ours = items(&windows_imp(files), PRIVATE_WINDOWS);
    let theirs = items(&tokens(private_windows), PRIVATE_WINDOWS);
    let find = |all: &[Vec<String>], wanted: &str| {
        all.iter()
            .find(|i| key(i).as_deref() == Some(wanted))
            .cloned()
    };
    let mut problems = Vec::new();
    for w in SHARED {
        match (find(&ours, w), find(&theirs, w)) {
            (Some(a), Some(b)) if a == b => {}
            (Some(_), Some(_)) => problems.push(format!("{w} differs from private_windows.rs")),
            (None, _) => problems.push(format!("{w} is not in lib/files/src/lib.rs")),
            (_, None) => problems.push(format!("{w} is not in private_windows.rs")),
        }
    }
    problems
}

fn read(path: &str) -> String {
    let at = Path::new(env!("CARGO_MANIFEST_DIR")).join(path);
    fs::read_to_string(&at)
        .unwrap_or_else(|e| panic!("{}: {e}", at.display()))
        .replace("\r\n", "\n")
}

fn sources() -> (String, String) {
    (
        read("../lib/files/src/lib.rs"),
        read(&format!("{APP_SOURCES}/private_windows.rs")),
    )
}

#[test]
fn the_windows_access_list_code_the_app_and_pluxy_files_share_has_not_drifted_apart() {
    let (files, private_windows) = sources();
    let problems = drift(&files, &private_windows);
    assert!(
        problems.is_empty(),
        "coding-tools/lib/files/src/lib.rs and desktop/src-tauri/src/private_windows.rs hold copies of one \
         set of Windows access-list code; change both together: {problems:#?}"
    );
}

#[test]
fn a_change_to_one_copy_is_reported() {
    let (files, private_windows) = sources();
    let one = |text: &str, from: &str, to: &str| {
        assert_eq!(text.matches(from).count(), 1, "{from}");
        text.replace(from, to)
    };
    let cases = [
        (
            one(
                &files,
                "EqualSid(owner, system.ptr()) != 0",
                "EqualSid(owner, system.ptr()) == 0",
            ),
            private_windows.clone(),
            "fn owner_accepted differs",
        ),
        (
            files.clone(),
            one(
                &private_windows,
                "unsafe { LocalFree(self.0.cast()) };",
                "unsafe { LocalFree(self.0.cast()) }; drop(0);",
            ),
            "impl Local differs",
        ),
        (
            files.clone(),
            one(
                &private_windows,
                "struct System([u64; SECURITY_MAX_SID_SIZE.div_ceil(8) as usize]);",
                "struct System([u64; SECURITY_MAX_SID_SIZE as usize]);",
            ),
            "struct System differs",
        ),
        (
            one(
                &files,
                "struct TokenSid(Vec<u64>);",
                "struct TokenSid(Vec<u32>);",
            ),
            private_windows.clone(),
            "struct TokenSid differs",
        ),
        (
            files.clone(),
            one(&private_windows, "fn owner_accepted", "fn owner_accept"),
            "fn owner_accepted is not in private_windows.rs",
        ),
    ];
    for (f, p, want) in cases {
        let problems = drift(&f, &p);
        assert!(!problems.is_empty(), "no change was reported: {want}");
        assert!(
            problems.iter().any(|p| p.contains(want)),
            "{want}: {problems:?}"
        );
    }
}
