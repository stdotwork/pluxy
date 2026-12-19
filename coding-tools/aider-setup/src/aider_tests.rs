use crate::aider::{apply, base_url_of, check, read_back, Settings};
use crate::{settings, YAML};
use pluxy_secret::Secret;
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

#[test]
fn apply_writes_the_three_settings_to_a_new_file() {
    let out = text(apply(None, &s("gpt-6.1-sol")).unwrap());
    assert_eq!(
        out,
        "openai-api-base: http://127.0.0.1:41999/v1\nopenai-api-key: sk-1\nmodel: openai/gpt-6.1-sol\n"
    );
}

#[test]
fn apply_keeps_comments_order_and_everything_else_in_the_file() {
    let before = "# my aider\ndark-mode: true\nmodel: gpt-4o\n\nauto-commits: false # no\n";
    let out = text(apply(Some(before.as_bytes()), &s("gpt-6.1-sol")).unwrap());
    assert_eq!(
        out,
        "# my aider\ndark-mode: true\nmodel: openai/gpt-6.1-sol\n\nauto-commits: false # no\nopenai-api-base: http://127.0.0.1:41999/v1\nopenai-api-key: sk-1\n"
    );
}

#[test]
fn applying_twice_changes_nothing_the_second_time() {
    let once = apply(None, &s("m")).unwrap();
    assert_eq!(apply(Some(&once), &s("m")).unwrap(), once);
}

#[test]
fn a_value_that_is_not_text_is_refused_not_overwritten() {
    for before in [
        "model: [a, b]\n",
        "openai-api-base: 5\n",
        "openai-api-key: {a: 1}\n",
    ] {
        let e = apply(Some(before.as_bytes()), &s("m")).unwrap_err();
        assert!(e.message.contains("is not text"), "{before}: {e}");
    }
    assert!(check(&json!({"model": null})).is_ok());
    assert!(apply(Some(b"a:\n\tb: 1\n"), &s("m")).is_err());
    assert!(apply(Some(b"- a\n"), &s("m")).is_err());
}

#[test]
fn a_key_with_yaml_syntax_is_quoted_and_reads_back_as_itself() {
    let mut x = s("m");
    x.key = "k:#1".into();
    let out = apply(None, &x).unwrap();
    assert_eq!(YAML.parse(Some(&out)).unwrap()["openai-api-key"], "k:#1");
}

#[test]
fn the_state_is_read_from_the_three_settings() {
    let state = |file: Option<&str>, base: Option<&str>| {
        read_back(file.map(str::as_bytes), base).unwrap()["state"].clone()
    };
    assert_eq!(state(None, None), "not-configured");
    assert_eq!(state(Some("model: gpt-4o\n"), None), "not-configured");
    let applied = text(apply(None, &s("gpt-6.1-sol")).unwrap());
    assert_eq!(state(Some(&applied), None), "configured");
    assert_eq!(
        state(Some(&applied), Some("http://127.0.0.1:41999/")),
        "configured"
    );
    assert_eq!(
        state(Some(&applied), Some("http://127.0.0.1:8317")),
        "needs-update"
    );
    let other = applied.replace("openai/gpt-6.1-sol", "gpt-4o");
    assert_eq!(state(Some(&other), None), "needs-update");
    let no_key = applied.replace("openai-api-key: sk-1\n", "");
    assert_eq!(state(Some(&no_key), None), "needs-update");
    let v = read_back(Some(applied.as_bytes()), None).unwrap();
    assert_eq!(
        (
            v["model"].clone(),
            v["key_set"].clone(),
            v["base_url"].clone()
        ),
        (
            json!("gpt-6.1-sol"),
            json!(true),
            json!("http://127.0.0.1:41999/v1")
        )
    );
    assert!(!v.to_string().contains("sk-1"));
}

#[test]
fn the_address_gets_the_v1_the_openai_api_lives_under() {
    assert_eq!(base_url_of("http://127.0.0.1:1"), "http://127.0.0.1:1/v1");
    assert_eq!(base_url_of("http://127.0.0.1:1/"), "http://127.0.0.1:1/v1");
    assert_eq!(
        base_url_of("http://127.0.0.1:1/v1"),
        "http://127.0.0.1:1/v1"
    );
}

#[test]
fn the_input_is_checked_before_anything_is_written() {
    let input = |model: &str| json!({"base_url": "http://127.0.0.1:41999/", "model": model});
    let ok = settings(&input("gpt-6.1-sol"), "sk-abc").unwrap();
    assert_eq!(ok.base_url, "http://127.0.0.1:41999/v1");
    for bad_key in ["", "a b"] {
        assert!(settings(&input("gpt"), bad_key).is_err(), "{bad_key:?}");
    }
    for bad in ["", "x y", "a\nb"] {
        assert!(settings(&input(bad), "sk-abc").is_err(), "{bad:?}");
    }
    assert!(settings(&input(&"m".repeat(241)), "sk-abc").is_err());
    assert!(settings(&json!({"base_url": "ftp://x", "model": "m"}), "sk-abc").is_err());
}

#[test]
fn a_backup_diff_reads_settings_by_name() {
    let l = YAML.leaves(b"model: a\nopenai-api-key: k\n").unwrap();
    let paths: Vec<Vec<String>> = l.into_iter().map(|(p, _)| p).collect();
    assert_eq!(
        paths,
        vec![
            vec!["model".to_string()],
            vec!["openai-api-key".to_string()]
        ]
    );
    assert_eq!(YAML.leaves(b"a: [1\n"), None);
}
