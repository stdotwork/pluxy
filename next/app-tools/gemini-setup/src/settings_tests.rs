use crate::settings::{apply, auth_type, leaves, parse, Checked, Helpers};
use pluxy_transactions::Merge;

fn text(bytes: Vec<u8>) -> String {
    String::from_utf8(bytes).unwrap()
}

#[test]
fn apply_selects_the_api_key_sign_in_in_a_new_file() {
    assert_eq!(
        text(apply(None, None).unwrap()),
        "{\n  \"security\": {\n    \"auth\": {\n      \"selectedType\": \"gemini-api-key\"\n    }\n  }\n}\n"
    );
}

#[test]
fn apply_keeps_comments_and_everything_else_and_replaces_the_sign_in_type() {
    let before = "{\n  // my theme\n  \"ui\": { \"theme\": \"Dracula\" }, /* x */\n  \"security\": {\n    \"auth\": { \"selectedType\": \"oauth-personal\" },\n    \"folderTrust\": { \"enabled\": true }\n  }\n}\n";
    let out = text(apply(Some(before.as_bytes()), None).unwrap());
    assert_eq!(out, before.replace("oauth-personal", "gemini-api-key"));
    assert_eq!(
        auth_type(Some(out.as_bytes())).unwrap().as_deref(),
        Some("gemini-api-key")
    );
}

#[test]
fn applying_twice_changes_nothing_the_second_time() {
    let once = apply(Some(b"{\n  \"a\": 1\n}\n"), None).unwrap();
    assert_eq!(apply(Some(&once), None).unwrap(), once);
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
        let e = apply(Some(bad.as_bytes()), None).unwrap_err();
        assert!(e.message.contains(why), "{bad:?}: {e}");
    }
    assert!(parse(Some(b" \n")).is_ok());
}

#[test]
fn clearing_gives_the_original_back_exactly_and_keeps_edits_made_since() {
    let original = "{\n  // mine\n  \"security\": {\n    \"auth\": { \"selectedType\": \"oauth-personal\" }\n  }\n}\n";
    let after = apply(Some(original.as_bytes()), None).unwrap();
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

fn helpers(rows: &[(&str, &str)]) -> Helpers {
    Helpers {
        bases: [
            "flash-lite",
            "gemini-3-flash-preview",
            "gemini-3-pro-preview",
        ]
        .map(String::from)
        .to_vec(),
        rows: rows
            .iter()
            .map(|(b, m)| (b.to_string(), m.to_string()))
            .collect(),
    }
}

fn overrides(bytes: &[u8]) -> serde_json::Value {
    parse(Some(bytes)).unwrap().value["modelConfigs"]["customOverrides"].clone()
}

#[test]
fn apply_points_gemini_clis_helper_models_at_a_served_model() {
    let h = helpers(&[
        ("flash-lite", "gpt-6-mini"),
        ("gemini-3-flash-preview", "gpt-6-mini"),
    ]);
    let out = apply(None, Some(&h)).unwrap();
    assert_eq!(
        overrides(&out),
        serde_json::json!([
            {"match": {"model": "flash-lite"}, "modelConfig": {"model": "gpt-6-mini"}},
            {"match": {"model": "gemini-3-flash-preview"}, "modelConfig": {"model": "gpt-6-mini"}},
        ])
    );
}

#[test]
fn apply_keeps_the_persons_overrides_and_replaces_only_its_own() {
    let before = r#"{
  "modelConfigs": {
    "customAliases": {"mine": {"modelConfig": {"model": "x"}}},
    "customOverrides": [
      {"match": {"model": "gemini-3-pro-preview"}, "modelConfig": {"model": "my-pro", "generateContentConfig": {"temperature": 0}}},
      {"match": {"model": "flash-lite"}, "modelConfig": {"model": "old-served"}},
      {"match": {"model": "something-else"}, "modelConfig": {"model": "kept"}}
    ]
  }
}
"#;
    let h = helpers(&[
        ("flash-lite", "new-served"),
        ("gemini-3-pro-preview", "new-served"),
    ]);
    let out = apply(Some(before.as_bytes()), Some(&h)).unwrap();
    assert_eq!(
        overrides(&out),
        serde_json::json!([
            {"match": {"model": "gemini-3-pro-preview"}, "modelConfig": {"model": "my-pro", "generateContentConfig": {"temperature": 0}}},
            {"match": {"model": "something-else"}, "modelConfig": {"model": "kept"}},
            {"match": {"model": "flash-lite"}, "modelConfig": {"model": "new-served"}},
        ])
    );
    let v = parse(Some(&out)).unwrap().value;
    assert_eq!(
        v["modelConfigs"]["customAliases"]["mine"]["modelConfig"]["model"],
        "x"
    );
}

#[test]
fn apply_removes_what_it_wrote_once_the_pool_serves_the_helpers() {
    let first = apply(None, Some(&helpers(&[("flash-lite", "m")]))).unwrap();
    let again = apply(Some(&first), Some(&helpers(&[]))).unwrap();
    assert!(parse(Some(&again))
        .unwrap()
        .value
        .get("modelConfigs")
        .is_none());
    let untouched = apply(Some(&first), None).unwrap();
    assert_eq!(overrides(&untouched), overrides(&first));
}

#[test]
fn disconnect_takes_the_helper_overrides_back_out() {
    let original = "{\n  // mine\n  \"ui\": {\"theme\": \"Dracula\"}\n}\n";
    let after = apply(
        Some(original.as_bytes()),
        Some(&helpers(&[("flash-lite", "m")])),
    )
    .unwrap();
    let back = Checked
        .merge(1, Some(original.as_bytes()), Some(&after), Some(&after))
        .unwrap();
    assert_eq!(back.unwrap(), original.as_bytes());
}
