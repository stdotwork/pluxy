use std::fs;
use std::path::Path;

const APP_SOURCES: &str = "../../app/src-tauri/src";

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

fn tokens(src: &str) -> Vec<String> {
    let c: Vec<char> = src.chars().collect();
    let mut out = Vec::new();
    let mut i = 0;
    let word = |ch: char| ch.is_alphanumeric() || ch == '_' || ch == '$';
    while i < c.len() {
        let ch = c[i];
        if ch.is_whitespace() {
            i += 1;
        } else if ch == '/' && c.get(i + 1) == Some(&'/') {
            while i < c.len() && c[i] != '\n' {
                i += 1;
            }
        } else if ch == '/' && c.get(i + 1) == Some(&'*') {
            let mut depth = 0;
            while i < c.len() {
                if c[i] == '/' && c.get(i + 1) == Some(&'*') {
                    depth += 1;
                    i += 2;
                } else if c[i] == '*' && c.get(i + 1) == Some(&'/') {
                    depth -= 1;
                    i += 2;
                    if depth == 0 {
                        break;
                    }
                } else {
                    i += 1;
                }
            }
        } else if word(ch) {
            let start = i;
            while i < c.len() && word(c[i]) {
                i += 1;
            }
            let ident: String = c[start..i].iter().collect();
            let prefix = matches!(ident.as_str(), "r" | "b" | "c" | "br" | "cr");
            let hashes = c[i..].iter().take_while(|x| **x == '#').count();
            if prefix && c.get(i + hashes) == Some(&'"') {
                let raw = ident.contains('r');
                let open = i + hashes + 1;
                i = open;
                loop {
                    match c.get(i) {
                        None => break,
                        Some('\\') if !raw => i += 2,
                        Some('"')
                            if c[i + 1..].iter().take_while(|x| **x == '#').count() >= hashes =>
                        {
                            i += 1 + hashes;
                            break;
                        }
                        Some(_) => i += 1,
                    }
                }
                out.push(c[start..i.min(c.len())].iter().collect());
            } else {
                out.push(ident);
            }
        } else if ch == '"' {
            let start = i;
            i += 1;
            while i < c.len() && c[i] != '"' {
                i += if c[i] == '\\' { 2 } else { 1 };
            }
            i += 1;
            out.push(c[start..i.min(c.len())].iter().collect());
        } else if ch == '\'' {
            let start = i;
            if c.get(i + 1) == Some(&'\\') {
                i += 3;
                while i < c.len() && c[i] != '\'' {
                    i += 1;
                }
                i += 1;
                out.push(c[start..i.min(c.len())].iter().collect());
            } else if c.get(i + 2) == Some(&'\'') {
                i += 3;
                out.push(c[start..i].iter().collect());
            } else {
                i += 1;
                while i < c.len() && word(c[i]) {
                    i += 1;
                }
                out.push(c[start..i].iter().collect());
            }
        } else {
            out.push(ch.to_string());
            i += 1;
        }
    }
    out
}

fn closing(t: &[String], open: usize) -> usize {
    let mut depth = 0;
    for (i, x) in t.iter().enumerate().skip(open) {
        match x.as_str() {
            "(" | "[" | "{" => depth += 1,
            ")" | "]" | "}" => {
                depth -= 1;
                if depth == 0 {
                    return i;
                }
            }
            _ => {}
        }
    }
    t.len() - 1
}

fn item_end(t: &[String], from: usize) -> usize {
    let mut i = from;
    while i < t.len() {
        match t[i].as_str() {
            ";" => return i,
            "(" | "[" => i = closing(t, i),
            "{" => {
                let end = closing(t, i);
                return if t.get(end + 1).map(String::as_str) == Some(";") {
                    end + 1
                } else {
                    end
                };
            }
            _ => {}
        }
        i += 1;
    }
    t.len() - 1
}

fn items(t: &[String]) -> Vec<Vec<String>> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < t.len() {
        let mut kept = Vec::new();
        while t[i] == "#" && t.get(i + 1).map(String::as_str) == Some("[") {
            let end = closing(t, i + 1);
            if t.get(i + 2).map(String::as_str) == Some("derive") {
                kept.extend_from_slice(&t[i..=end]);
            }
            i = end + 1;
        }
        let end = item_end(t, i);
        kept.extend_from_slice(&t[i..=end]);
        out.push(normalized(&kept));
        i = end + 1;
    }
    out
}

fn without(t: &[String], pattern: &[&str]) -> Vec<String> {
    let mut out = Vec::new();
    let mut i = 0;
    while i < t.len() {
        if t.len() - i >= pattern.len() && t[i..i + pattern.len()].iter().eq(pattern.iter()) {
            i += pattern.len();
        } else {
            out.push(t[i].clone());
            i += 1;
        }
    }
    out
}

fn normalized(t: &[String]) -> Vec<String> {
    let mut v: Vec<String> = Vec::new();
    let mut i = 0;
    while i < t.len() {
        let x = t[i].as_str();
        let starts_statement = v
            .last()
            .is_none_or(|p| matches!(p.as_str(), "{" | "}" | ";"));
        if x == "pub" {
            i += 1;
            if t.get(i).map(String::as_str) == Some("(") {
                i = closing(t, i) + 1;
            }
        } else if x == "use" && starts_statement && !v.is_empty() {
            while t[i] != ";" {
                i += 1;
            }
            i += 1;
        } else {
            v.push(t[i].clone());
            i += 1;
        }
    }
    let v = without(&v, &["crate", ":", ":", "private_macos", ":", ":"]);
    let mut out = Vec::new();
    let path = ["std", ":", ":", "path", ":", ":", "Path"];
    let mut i = 0;
    while i < v.len() {
        if v.len() - i >= path.len() && v[i..i + path.len()].iter().eq(path.iter()) {
            out.push("Path".to_string());
            i += path.len();
        } else {
            out.push(v[i].clone());
            i += 1;
        }
    }
    out
}

fn key(item: &[String]) -> Option<String> {
    let mut at = 0;
    while item.get(at).map(String::as_str) == Some("#") {
        at = closing(item, at + 1) + 1;
    }
    let rest = &item[at..];
    match rest.first()?.as_str() {
        "fn" | "const" | "enum" | "struct" => Some(format!("{} {}", rest[0], rest.get(1)?)),
        "impl" => {
            let f = rest.iter().position(|x| x == "for")?;
            Some(format!("impl {}", rest.get(f + 1)?))
        }
        _ => None,
    }
}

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
        let decl = normalized(&t[i..=stop]);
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
    let ours = items(&checked_tokens);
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
        let theirs = items(&tokens(source));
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
        "execution/src/checked.rs and next/app/src-tauri/src/{{private_macos,owned/unix}}.rs hold \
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
