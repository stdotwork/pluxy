use crate::settings::{apply, auth_type, leaves, parse, Checked};
use pluxy_transactions::Merge;

fn text(bytes: Vec<u8>) -> String {
    String::from_utf8(bytes).unwrap()
}

#[test]
fn apply_selects_the_api_key_sign_in_in_a_new_file() {
    assert_eq!(
        text(apply(None).unwrap()),
        "{\n  \"security\": {\n    \"auth\": {\n      \"selectedType\": \"gemini-api-key\"\n    }\n  }\n}\n"
    );
}

#[test]
fn apply_keeps_comments_and_everything_else_and_replaces_the_sign_in_type() {
    let before = "{\n  // my theme\n  \"ui\": { \"theme\": \"Dracula\" }, /* x */\n  \"security\": {\n    \"auth\": { \"selectedType\": \"oauth-personal\" },\n    \"folderTrust\": { \"enabled\": true }\n  }\n}\n";
    let out = text(apply(Some(before.as_bytes())).unwrap());
    assert_eq!(out, before.replace("oauth-personal", "gemini-api-key"));
    assert_eq!(
        auth_type(Some(out.as_bytes())).unwrap().as_deref(),
        Some("gemini-api-key")
    );
}

#[test]
fn applying_twice_changes_nothing_the_second_time() {
    let once = apply(Some(b"{\n  \"a\": 1\n}\n")).unwrap();
    assert_eq!(apply(Some(&once)).unwrap(), once);
}

#[test]
fn a_file_gemini_cli_would_not_take_is_refused_not_overwritten() {
    for (bad, why) in [
        ("[]", "not a JSON object"),
        ("{\"a\": 1,}", "not JSON"),
        ("{'a': 1}", "not JSON"),
        ("{\"a\": 1, \"a\": 2}", "twice"),
        ("{\"security\": []}", "security is not an object"),
        (
            "{\"security\": {\"auth\": 3}}",
            "security.auth is not an object",
        ),
        (
            "{\"security\": {\"auth\": {\"selectedType\": 3}}}",
            "not text",
        ),
        ("\u{feff}{}", "byte order mark"),
    ] {
        let e = apply(Some(bad.as_bytes())).unwrap_err();
        assert!(e.message.contains(why), "{bad:?}: {e}");
    }
    assert!(parse(Some(b" \n")).is_ok());
}

#[test]
fn clearing_gives_the_original_back_exactly_and_keeps_edits_made_since() {
    let original = "{\n  // mine\n  \"security\": {\n    \"auth\": { \"selectedType\": \"oauth-personal\" }\n  }\n}\n";
    let after = apply(Some(original.as_bytes())).unwrap();
    let exact = Checked
        .merge(1, Some(original.as_bytes()), Some(&after), Some(&after))
        .unwrap();
    assert_eq!(exact.unwrap(), original.as_bytes());

    let edited = text(after.clone()).replace("{\n  // mine", "{\n  \"ui\": {\"x\": 1},\n  // mine");
    let merged = text(
        Checked
            .merge(
                1,
                Some(original.as_bytes()),
                Some(&after),
                Some(edited.as_bytes()),
            )
            .unwrap()
            .unwrap(),
    );
    assert!(merged.contains("\"oauth-personal\""), "{merged}");
    assert!(merged.contains("\"ui\""), "{merged}");
    assert!(merged.contains("// mine"), "{merged}");

    let none = Checked.merge(1, None, Some(&after), Some(&after)).unwrap();
    assert_eq!(none, None);
}

#[test]
fn a_backup_diff_reads_settings_by_name() {
    let l = leaves(b"{\"security\": {\"auth\": {\"selectedType\": \"x\"}}}").unwrap();
    let paths: Vec<Vec<String>> = l.into_iter().map(|(p, _)| p).collect();
    assert_eq!(
        paths,
        vec![vec![
            "security".to_string(),
            "auth".to_string(),
            "selectedType".to_string()
        ]]
    );
    assert!(leaves(b"{\"a\":").is_none());
    assert_eq!(leaves(b"  ").unwrap().len(), 0);
}
