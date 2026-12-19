use std::fs;
use std::path::Path;

mod copies;

use copies::{closing, item_end, items, key, normalized, tokens};

const APP_SOURCES: &str = "../../desktop/src-tauri/src";

const PRIVATE_MACOS: &[&str] = &["crate", ":", ":", "private_macos", ":", ":"];

const FROM_PRIVATE_MACOS: &[&str] = &[
    "const ACL_FIRST_ENTRY",
    "const ACL_NEXT_ENTRY",
    "const ACL_EXTENDED_ALLOW",
    "const ACL_ENTRY_ONLY_INHERIT",
    "const ID_TYPE_UID",
    "const ID_TYPE_GID",
    "const FILESEC_ACL",
    "const READ_ONLY",
    "const FILE_CHANGES",
    "const FOLDER_CHANGES",
    "enum Subject",
    "impl Subject",
    "struct Entry",
    "fn name",
    "fn status",
    "fn read_entries",
];

const FROM_OWNED_UNIX: &[&str] = &[
    "fn same",
    "fn ownership_ignored",
    "fn acl_refusal",
    "fn shell_quoted",
    "fn admin_gid",
];

fn extern_declarations(t: &[String]) -> Vec<(String, Vec<String>)> {
    let Some(open) = t
        .windows(2)
        .position(|w| w[0] == "extern" && w[1].starts_with('"'))
        .map(|i| i + 2)
    else {
        return Vec::new();
    };
    let end = closing(t, open);
    let mut out = Vec::new();
    let mut i = open + 1;
    while i < end {
        let stop = item_end(&t[..end], i);
        let decl = normalized(&t[i..=stop], PRIVATE_MACOS);
        let name = decl
            .iter()
            .position(|x| x == "fn")
            .and_then(|f| decl.get(f + 1))
            .cloned()
            .unwrap_or_default();
        out.push((name, decl));
        i = stop + 1;
    }
    out
}

fn drift(checked: &str, private_macos: &str, owned_unix: &str) -> Vec<String> {
    let checked_tokens = tokens(checked);
    let ours = items(&checked_tokens, PRIVATE_MACOS);
    let mut problems = Vec::new();
    let find = |all: &[Vec<String>], wanted: &str| -> Option<Vec<String>> {
        all.iter()
            .find(|i| key(i).as_deref() == Some(wanted))
            .cloned()
    };
    for (source, label, wanted) in [
        (private_macos, "private_macos.rs", FROM_PRIVATE_MACOS),
        (owned_unix, "owned/unix.rs", FROM_OWNED_UNIX),
    ] {
        let theirs = items(&tokens(source), PRIVATE_MACOS);
        for w in wanted {
            match (find(&ours, w), find(&theirs, w)) {
                (Some(a), Some(b)) if a == b => {}
                (Some(_), Some(_)) => problems.push(format!("{w} differs from {label}")),
                (None, _) => problems.push(format!("{w} is not in checked.rs")),
                (_, None) => problems.push(format!("{w} is not in {label}")),
            }
        }
    }
    let theirs = extern_declarations(&tokens(private_macos));
    let declared = extern_declarations(&checked_tokens);
    if declared.is_empty() {
        problems.push("checked.rs declares no extern functions".to_string());
    }
    for (name, decl) in declared {
        match theirs.iter().find(|(n, _)| *n == name) {
            Some((_, other)) if *other == decl => {}
            Some(_) => problems.push(format!("extern fn {name} differs from private_macos.rs")),
            None => problems.push(format!("extern fn {name} is not in private_macos.rs")),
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

fn sources() -> (String, String, String) {
    (
        read("src/checked.rs"),
        read(&format!("{APP_SOURCES}/private_macos.rs")),
        read(&format!("{APP_SOURCES}/owned/unix.rs")),
    )
}

#[test]
fn the_macos_checks_the_app_and_this_tool_share_have_not_drifted_apart() {
    let (checked, private_macos, owned_unix) = sources();
    let problems = drift(&checked, &private_macos, &owned_unix);
    assert!(
        problems.is_empty(),
        "coding-tools/execution/src/checked.rs and desktop/src-tauri/src/{{private_macos,owned/unix}}.rs hold \
         copies of one set of macOS checks; change both together: {problems:#?}"
    );
}

#[test]
fn a_change_to_one_copy_is_reported() {
    let (checked, private_macos, owned_unix) = sources();
    let one = |text: &str, from: &str, to: &str| {
        assert_eq!(text.matches(from).count(), 1, "{from}");
        text.replace(from, to)
    };
    let cases = [
        (
            one(&checked, "(1 << 12, \"writesecurity\"),\n    (1 << 13, \"chown\"),\n    (1 << 4, \"delete\"),\n    (1 << 6, \"delete_child\"),", "(1 << 13, \"chown\"),\n    (1 << 4, \"delete\"),\n    (1 << 6, \"delete_child\"),"),
            private_macos.clone(),
            owned_unix.clone(),
            "const FILE_CHANGES differs",
        ),
        (
            checked.clone(),
            one(&private_macos, "sb: *mut libc::stat,", "sb: *mut libc::stat, extra: c_int,"),
            owned_unix.clone(),
            "extern fn lstatx_np differs",
        ),
        (
            checked.clone(),
            private_macos.clone(),
            one(&owned_unix, ".then_some(g.gr_gid)", ".then_some(g.gr_gid + 1)"),
            "fn admin_gid differs from owned/unix.rs",
        ),
        (
            one(&checked, "fn shell_quoted", "fn shell_quote"),
            private_macos.clone(),
            owned_unix.clone(),
            "fn shell_quoted is not in checked.rs",
        ),
    ];
    for (c, p, o, want) in cases {
        let problems = drift(&c, &p, &o);
        assert!(!problems.is_empty(), "no change was reported: {want}");
        assert!(
            want.is_empty() || problems.iter().any(|p| p.contains(want)),
            "{want}: {problems:?}"
        );
    }
}
