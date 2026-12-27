use crate::env::{apply, check, get, names, plain, Checked, API_KEY, BASE_URL, MODEL};
use pluxy_transactions::Merge;

const VALUES: [(&str, &str); 3] = [
    (API_KEY, "sk-1"),
    (BASE_URL, "http://127.0.0.1:41999"),
    (MODEL, "gpt-6.1-sol"),
];

fn applied(before: Option<&str>) -> String {
    String::from_utf8(apply(before.map(str::as_bytes), &VALUES).unwrap()).unwrap()
}

#[test]
fn apply_writes_the_three_variables_to_a_new_file() {
    assert_eq!(
        applied(None),
        "GEMINI_API_KEY=sk-1\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:41999\nGEMINI_MODEL=gpt-6.1-sol\n"
    );
}

#[test]
fn apply_keeps_comments_and_other_variables_and_replaces_the_ones_it_manages() {
    let before = "# mine\nFOO=bar\nexport GEMINI_API_KEY=old # kept for work\n\nGEMINI_MODEL=\"gemini-2.5-pro\"\n";
    assert_eq!(
        applied(Some(before)),
        "# mine\nFOO=bar\nexport GEMINI_API_KEY=sk-1\n\nGEMINI_MODEL=gpt-6.1-sol\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:41999\n"
    );
}

#[test]
fn a_file_without_a_final_newline_and_with_windows_line_endings_keeps_its_style() {
    assert_eq!(
        applied(Some("FOO=bar")),
        "FOO=bar\nGEMINI_API_KEY=sk-1\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:41999\nGEMINI_MODEL=gpt-6.1-sol\n"
    );
    assert_eq!(
        applied(Some("FOO=bar\r\nGEMINI_MODEL=x\r\n")),
        "FOO=bar\r\nGEMINI_MODEL=gpt-6.1-sol\r\nGEMINI_API_KEY=sk-1\r\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:41999\r\n"
    );
}

#[test]
fn values_are_read_as_dotenv_reads_them() {
    let file =
        b"A=1\nB=\"two words\" # c\nC='x#y'\nD=plain # note\nE=#comment\nexport F = spaced \nA=3\n";
    assert_eq!(get(Some(file), "A").unwrap().as_deref(), Some("3"));
    assert_eq!(get(Some(file), "B").unwrap().as_deref(), Some("two words"));
    assert_eq!(get(Some(file), "C").unwrap().as_deref(), Some("x#y"));
    assert_eq!(get(Some(file), "D").unwrap().as_deref(), Some("plain"));
    assert_eq!(get(Some(file), "E").unwrap().as_deref(), Some(""));
    assert_eq!(get(Some(file), "F").unwrap().as_deref(), Some("spaced"));
    assert_eq!(get(Some(file), "G").unwrap(), None);
    assert_eq!(get(None, "A").unwrap(), None);
    assert_eq!(
        names("a=1\nb=2\na=3\n"),
        vec![
            ("a".to_string(), "3".to_string()),
            ("b".to_string(), "2".to_string())
        ]
    );
}

#[test]
fn a_file_gemini_cli_would_read_differently_is_refused() {
    for bad in ["A=\"one\ntwo\"\n", "A='open\n", "A=`x\n"] {
        let e = check(Some(bad.as_bytes())).unwrap_err();
        assert!(e.message.contains("several lines"), "{bad:?}: {e}");
        assert!(apply(Some(bad.as_bytes()), &VALUES).is_err());
    }
    assert!(check(Some(b"\xEF\xBB\xBFA=1\n"))
        .unwrap_err()
        .message
        .contains("byte order mark"));
    assert!(check(Some(b"\xFFA=1\n"))
        .unwrap_err()
        .message
        .contains("UTF-8"));
    assert!(check(None).is_ok());
}

#[test]
fn only_plain_values_are_written() {
    for good in [
        "sk-1",
        "gpt-6.1-sol",
        "anthropic/claude-opus-5-5",
        "qwen3:8b",
        "a=b",
    ] {
        assert!(plain(good), "{good}");
    }
    for bad in [
        "", "a b", "a#b", "a\"b", "a'b", "a`b", "a\\b", "a$b", "a\nb",
    ] {
        assert!(!plain(bad), "{bad:?}");
    }
}

#[test]
fn clearing_gives_the_original_back_exactly_and_keeps_edits_made_since() {
    let original = "# mine\nFOO=bar\nGEMINI_MODEL=\"gemini-2.5-pro\"\n";
    let after = apply(Some(original.as_bytes()), &VALUES).unwrap();
    let exact = Checked
        .merge(0, Some(original.as_bytes()), Some(&after), Some(&after))
        .unwrap();
    assert_eq!(exact.unwrap(), original.as_bytes());

    let edited = String::from_utf8(after.clone())
        .unwrap()
        .replace("FOO=bar", "FOO=baz\nNEW=1");
    let merged = String::from_utf8(
        Checked
            .merge(
                0,
                Some(original.as_bytes()),
                Some(&after),
                Some(edited.as_bytes()),
            )
            .unwrap()
            .unwrap(),
    )
    .unwrap();
    assert_eq!(
        merged,
        "# mine\nFOO=baz\nNEW=1\nGEMINI_MODEL=\"gemini-2.5-pro\"\n"
    );

    let changed = String::from_utf8(after.clone())
        .unwrap()
        .replace("gpt-6.1-sol", "mine");
    let kept = String::from_utf8(
        Checked
            .merge(
                0,
                Some(original.as_bytes()),
                Some(&after),
                Some(changed.as_bytes()),
            )
            .unwrap()
            .unwrap(),
    )
    .unwrap();
    assert!(kept.contains("GEMINI_MODEL=mine\n"), "{kept}");
    assert!(!kept.contains("GEMINI_API_KEY"), "{kept}");
}

#[test]
fn clearing_a_file_apply_made_removes_it_unless_the_person_added_to_it() {
    let after = apply(None, &VALUES).unwrap();
    assert_eq!(
        Checked.merge(0, None, Some(&after), Some(&after)).unwrap(),
        None
    );
    let added = format!("{}EXTRA=1\n", String::from_utf8(after.clone()).unwrap());
    let kept = Checked
        .merge(0, None, Some(&after), Some(added.as_bytes()))
        .unwrap()
        .unwrap();
    assert_eq!(kept, b"EXTRA=1\n");
    assert_eq!(Checked.merge(0, None, Some(&after), None).unwrap(), None);
}

#[test]
fn clearing_after_an_unrelated_edit_preserves_quoted_values() {
    for quote in ['"', '\'', '`'] {
        let original = format!("export GEMINI_MODEL={quote}a # b{quote} # mine\r\nOTHER=1\r\n");
        let after = applied(Some(&original));
        let edited = after.replace("OTHER=1", "OTHER=2");
        let restored = Checked
            .merge(
                0,
                Some(original.as_bytes()),
                Some(after.as_bytes()),
                Some(edited.as_bytes()),
            )
            .unwrap()
            .unwrap();
        assert_eq!(
            get(Some(&restored), MODEL).unwrap().as_deref(),
            Some("a # b")
        );
        assert_eq!(restored, original.replace("OTHER=1", "OTHER=2").as_bytes());
    }
}
