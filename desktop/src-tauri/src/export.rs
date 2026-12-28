use std::fs::OpenOptions;
use std::io::{self, Write};
use std::path::{Path, PathBuf};

pub const MAX_BYTES: usize = 64 << 20;
const MAX_TRIES: u32 = 1000;
const MAX_NAME: usize = 200;

pub fn file_name(name: &str) -> String {
    let trim = |c: char| c == '.' || c.is_whitespace();
    let mut out: String = name
        .chars()
        .map(|c| {
            let special = matches!(c, '/' | '\\' | ':' | '*' | '?' | '"' | '<' | '>' | '|')
                || c.is_control()
                || matches!(c, '\u{2028}' | '\u{2029}')
                || crate::format_chars::is_format(c);
            if special {
                '_'
            } else {
                c
            }
        })
        .skip_while(|&c| trim(c))
        .take(MAX_NAME)
        .collect();
    let shorten = |s: &mut String| {
        while s.len() > MAX_NAME {
            s.pop();
        }
        s.truncate(s.trim_end_matches(trim).len());
    };
    shorten(&mut out);
    if out.is_empty() {
        return "file".into();
    }
    if crate::windows_names::windows_device(&out) {
        out.insert(0, '_');
        shorten(&mut out);
    }
    out
}

fn numbered(name: &str, n: u32) -> String {
    if n == 0 {
        return name.into();
    }
    match name.rfind('.') {
        Some(dot) if dot > 0 => format!("{} ({n}){}", &name[..dot], &name[dot..]),
        _ => format!("{name} ({n})"),
    }
}

pub fn save(folder: &Path, name: &str, bytes: &[u8]) -> Result<PathBuf, String> {
    if bytes.len() > MAX_BYTES {
        return Err(format!(
            "the file is over {} MiB",
            MAX_BYTES / (1024 * 1024)
        ));
    }
    std::fs::create_dir_all(folder).map_err(|e| format!("{}: {e}", folder.display()))?;
    let name = file_name(name);
    for n in 0..MAX_TRIES {
        let path = folder.join(numbered(&name, n));
        let mut file = match OpenOptions::new().write(true).create_new(true).open(&path) {
            Ok(file) => file,
            Err(e) if e.kind() == io::ErrorKind::AlreadyExists => continue,
            Err(e) => return Err(format!("{}: {e}", path.display())),
        };
        if let Err(e) = file.write_all(bytes).and_then(|()| file.sync_all()) {
            drop(file);
            let _ = std::fs::remove_file(&path);
            return Err(format!("{}: {e}", path.display()));
        }
        return Ok(path);
    }
    Err(format!(
        "{} already holds {MAX_TRIES} files named like {name}",
        folder.display()
    ))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn temp() -> PathBuf {
        let mut rnd = [0u8; 8];
        getrandom::fill(&mut rnd).unwrap();
        let name: String = rnd.iter().map(|b| format!("{b:02x}")).collect();
        std::env::temp_dir().join(format!("pluxy-export-{name}"))
    }

    #[test]
    fn a_name_is_never_a_path_or_a_special_file() {
        assert_eq!(file_name("nightfall.json"), "nightfall.json");
        assert_eq!(file_name("../../etc/passwd"), "_.._etc_passwd");
        assert_eq!(file_name("..\\a:b*?.txt"), "_a_b__.txt");
        assert_eq!(file_name(" .hidden "), "hidden");
        assert_eq!(file_name("a\u{202e}b\n.json"), "a_b_.json");
        assert_eq!(file_name("log. . "), "log");
        assert_eq!(file_name(".."), "file");
        assert_eq!(file_name(""), "file");
        assert_eq!(file_name("nul.json"), "_nul.json");
        assert_eq!(file_name("COM1"), "_COM1");
        assert_eq!(file_name("COM¹"), "_COM¹");
        assert_eq!(file_name("conout$.txt"), "_conout$.txt");
        assert_eq!(file_name("com0.txt"), "com0.txt");
        assert_eq!(file_name("common.json"), "common.json");
        assert!(file_name(&"x".repeat(500)).len() <= 200);
    }

    #[test]
    fn shortening_a_name_does_not_leave_a_trailing_dot_or_space() {
        let stem = "x".repeat(199);
        for suffix in [".json", " report"] {
            assert_eq!(file_name(&format!("{stem}{suffix}")), stem);
        }
        let stem = "é".repeat(98);
        assert_eq!(file_name(&format!("{stem}. .界")), stem);
        let stem = format!("NUL.{}", "x".repeat(194));
        assert_eq!(file_name(&format!("{stem}.ax")), format!("_{stem}"));
    }

    #[test]
    fn a_save_never_replaces_a_file_and_makes_its_folder() {
        let folder = temp().join("Downloads");
        let first = save(&folder, "nightfall.json", b"{\"a\":1}\n").unwrap();
        assert_eq!(first, folder.join("nightfall.json"));
        let second = save(&folder, "nightfall.json", b"second").unwrap();
        assert_eq!(second, folder.join("nightfall (1).json"));
        let third = save(&folder, "nightfall.json", b"third").unwrap();
        assert_eq!(third, folder.join("nightfall (2).json"));
        assert_eq!(std::fs::read(&first).unwrap(), b"{\"a\":1}\n");
        assert_eq!(std::fs::read(&second).unwrap(), b"second");
        assert_eq!(save(&folder, "notes", b"").unwrap(), folder.join("notes"));
        assert_eq!(
            save(&folder, "notes", b"").unwrap(),
            folder.join("notes (1)")
        );
        let inside = save(&folder, "../outside.json", b"x").unwrap();
        assert_eq!(inside.parent(), Some(folder.as_path()));
        assert!(!folder.parent().unwrap().join("outside.json").exists());
        std::fs::remove_dir_all(folder.parent().unwrap()).unwrap();
    }

    #[test]
    fn a_save_that_cannot_be_made_says_where() {
        let root = temp();
        std::fs::create_dir_all(&root).unwrap();
        let blocked = root.join("Downloads");
        std::fs::write(&blocked, b"").unwrap();
        let e = save(&blocked, "a.json", b"x").unwrap_err();
        assert!(e.contains("Downloads"), "{e}");
        std::fs::remove_dir_all(&root).unwrap();
    }
}
