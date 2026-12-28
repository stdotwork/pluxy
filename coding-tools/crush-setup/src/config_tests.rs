use crate::config::{apply, base_url_of, parse, read_back, Checked, Settings};
use pluxy_secret::Secret;
use pluxy_transactions::Merge;
use serde_json::json;

fn s(model: &str) -> Settings {
    Settings {
        base_url: "http://127.0.0.1:41999/v1".into(),
        key: Secret::new("sk-1"),
        model: model.into(),
    }
}

fn text(bytes: Vec<u8>) -> String {
    String::from_utf8(bytes).unwrap()
}

const APPLIED_NEW: &str = r#"{
  "$schema": "https://charm.land/crush.json",
  "providers": {
    "pluxy": {
      "name": "pluxy",
      "type": "openai-compat",
      "base_url": "http://127.0.0.1:41999/v1",
      "api_key": "sk-1",
      "discover_models": true
    }
  },
  "models": {
    "large": {
      "model": "gpt-6.1-sol",
      "provider": "pluxy"
    },
    "small": {
      "model": "gpt-6.1-sol",
      "provider": "pluxy"
    }
  }
}
"#;

#[test]
fn apply_writes_the_provider_and_both_models_to_a_new_file() {
    assert_eq!(text(apply(None, &s("gpt-6.1-sol")).unwrap()), APPLIED_NEW);
}

#[test]
fn apply_keeps_the_persons_settings_and_the_files_indent() {
    let before = "{\n    \"options\": {\n        \"debug\": true\n    },\n    \"providers\": {\n        \"mine\": {\"type\": \"openai\"}\n    }\n}\n";
    let out = text(apply(Some(before.as_bytes()), &s("m")).unwrap());
    let v: serde_json::Value = serde_json::from_str(&out).unwrap();
    assert_eq!(v["options"]["debug"], true);
    assert_eq!(v["providers"]["mine"]["type"], "openai");
    assert_eq!(v["providers"]["pluxy"]["api_key"], "sk-1");
    assert_eq!(v["models"]["large"]["model"], "m");
    assert!(out.contains("\n        \"debug\": true"), "{out}");
}

#[test]
fn apply_keeps_the_models_a_person_listed_and_the_other_keys_of_a_pluxy_choice() {
    let before = r#"{"providers":{"pluxy":{"models":[{"id":"mine","name":"Mine"}],"extra_headers":{"x":"y"}}},"models":{"large":{"model":"old","provider":"pluxy","max_tokens":4096},"small":{"model":"o","provider":"other","max_tokens":1}}}"#;
    let out = text(apply(Some(before.as_bytes()), &s("m")).unwrap());
    let v: serde_json::Value = serde_json::from_str(&out).unwrap();
    assert_eq!(v["providers"]["pluxy"]["models"][0]["id"], "mine");
    assert_eq!(v["providers"]["pluxy"]["extra_headers"]["x"], "y");
    assert_eq!(
        v["models"]["large"],
        json!({"model": "m", "provider": "pluxy", "max_tokens": 4096})
    );
    assert_eq!(
        v["models"]["small"],
        json!({"model": "m", "provider": "pluxy"})
    );
}

#[test]
fn applying_twice_changes_nothing_the_second_time() {
    let once = apply(None, &s("m")).unwrap();
    assert_eq!(apply(Some(&once), &s("m")).unwrap(), once);
}

#[test]
fn a_file_crush_would_not_take_is_refused_not_overwritten() {
    for (before, why) in [
        ("[]", "not a JSON object"),
        ("{\"providers\": 3}", "providers is not an object"),
        (
            "{\"providers\": {\"pluxy\": []}}",
            "providers.pluxy is not an object",
        ),
        (
            "{\"models\": {\"large\": 1}}",
            "models.large is not an object",
        ),
        (
            "{\"$schema\": \"https://example.com/x.json\"}",
            "another schema",
        ),
        ("\u{feff}{}", "byte order mark"),
        ("{\"a\": 1,}", "not JSON"),
    ] {
        let e = apply(Some(before.as_bytes()), &s("m")).unwrap_err();
        assert!(e.message.contains(why), "{before:?}: {e}");
    }
    assert!(parse(Some(b"  \n")).unwrap().is_empty());
}

#[test]
fn the_state_is_read_from_the_provider_and_the_large_model() {
    let state = |file: Option<&str>, base: Option<&str>| {
        read_back(file.map(str::as_bytes), base).unwrap()["state"].clone()
    };
    assert_eq!(state(None, None), "not-configured");
    assert_eq!(state(Some("{\"options\":{}}"), None), "not-configured");
    assert_eq!(state(Some(APPLIED_NEW), None), "configured");
    assert_eq!(
        state(Some(APPLIED_NEW), Some("http://127.0.0.1:41999")),
        "configured"
    );
    assert_eq!(
        state(Some(APPLIED_NEW), Some("http://127.0.0.1:8317")),
        "needs-update"
    );
    let other_model = APPLIED_NEW.replace(
        "\"provider\": \"pluxy\"\n    },\n    \"small\"",
        "\"provider\": \"other\"\n    },\n    \"small\"",
    );
    assert_eq!(state(Some(&other_model), None), "needs-update");
    let v = read_back(Some(APPLIED_NEW.as_bytes()), None).unwrap();
    assert_eq!(v["model"], "gpt-6.1-sol");
    assert_eq!(v["key_set"], true);
    assert!(!v.to_string().contains("sk-1"));
}

#[test]
fn disabling_pluxy_blocks_connect_but_keeps_disconnect_available() {
    let off = APPLIED_NEW.replace("\"discover_models\": true", "\"disable\": true");
    let bytes = Some(off.as_bytes());
    let preview = crate::config_of(bytes, None);
    assert_eq!(preview["state"], "refused");
    let e = apply(bytes, &s("m")).unwrap_err();
    assert!(e.message.contains("providers.pluxy.disable"), "{e}");
    assert_eq!(preview["reason"], e.message);
    let original = br#"{"options":{"debug":true}}"#;
    let restored = Checked.merge(0, Some(original), bytes, bytes).unwrap();
    assert_eq!(restored.unwrap(), original);
    let on = off.replace("\"disable\": true", "\"disable\": false");
    let applied = apply(Some(on.as_bytes()), &s("m")).unwrap();
    assert_eq!(
        read_back(Some(&applied), None).unwrap()["state"],
        "configured"
    );
}

#[test]
fn the_address_gets_the_v1_the_openai_api_lives_under() {
    assert_eq!(base_url_of("http://127.0.0.1:1/"), "http://127.0.0.1:1/v1");
    assert_eq!(
        base_url_of("http://127.0.0.1:1/v1"),
        "http://127.0.0.1:1/v1"
    );
}

#[test]
fn clearing_gives_the_original_back_exactly_and_keeps_edits_made_since() {
    let original = "{\n  \"options\": {\n    \"debug\": true\n  }\n}\n";
    let applied = apply(Some(original.as_bytes()), &s("m")).unwrap();
    let back = Checked
        .merge(0, Some(original.as_bytes()), Some(&applied), Some(&applied))
        .unwrap();
    assert_eq!(back.unwrap(), original.as_bytes());
    let edited = text(applied.clone()).replace("\"debug\": true", "\"debug\": false");
    let merged = text(
        Checked
            .merge(
                0,
                Some(original.as_bytes()),
                Some(&applied),
                Some(edited.as_bytes()),
            )
            .unwrap()
            .unwrap(),
    );
    let v: serde_json::Value = serde_json::from_str(&merged).unwrap();
    assert_eq!(v, json!({"options": {"debug": false}}));
    let none = Checked
        .merge(0, None, Some(&applied), Some(&applied))
        .unwrap();
    assert_eq!(none, None);
}
