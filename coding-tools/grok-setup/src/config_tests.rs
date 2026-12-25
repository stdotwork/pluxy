use crate::config::{apply, base_url_of, leaves, parse, read_back, Checked, Model, Settings};
use pluxy_transactions::Merge;
use serde_json::json;

const ORIGINAL: &str = r#"# Grok Build config, kept by hand
[models]
default = "grok-4.6" # my default

[model.my-local]
model = "qwen-coder"
base_url = "http://127.0.0.1:8080/v1"
api_backend = "responses"

[ui]
future_flag = true
"#;

fn model(id: &str, name: &str, window: u64) -> Model {
    Model {
        model: id.into(),
        name: name.into(),
        context_window: window,
        reasoning_efforts: Vec::new(),
    }
}

fn settings() -> Settings {
    Settings {
        base_url: base_url_of("http://127.0.0.1:41999/"),
        key: "the-key".into(),
        default: "gpt-6.1-sol".into(),
        models: vec![
            Model {
                reasoning_efforts: vec!["low".into(), "high".into()],
                ..model("gpt-6.1-sol", "GPT-6.1 Sol", 400000)
            },
            model("claude-opus-5-5", "claude-opus-5-5", 200000),
        ],
        web_search: Some("gpt-6.1-sol".into()),
        session_summary: Some("claude-opus-5-5".into()),
    }
}

const APPLIED: &str = r#"# Grok Build config, kept by hand
[models]
default = "pluxy/gpt-6.1-sol" # my default
web_search = "pluxy/gpt-6.1-sol"
session_summary = "pluxy/claude-opus-5-5"

[model.my-local]
model = "qwen-coder"
base_url = "http://127.0.0.1:8080/v1"
api_backend = "responses"

[model."pluxy/gpt-6.1-sol"]
model = "gpt-6.1-sol"
base_url = "http://127.0.0.1:41999/v1"
name = "GPT-6.1 Sol"
api_key = "the-key"
api_backend = "responses"
context_window = 400000
reasoning_efforts = ["low", "high"]

[model."pluxy/claude-opus-5-5"]
model = "claude-opus-5-5"
base_url = "http://127.0.0.1:41999/v1"
name = "claude-opus-5-5"
api_key = "the-key"
api_backend = "responses"
context_window = 200000

[ui]
future_flag = true
"#;

#[test]
fn apply_writes_pluxys_entries_and_keeps_comments_and_unknown_tables() {
    let out = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    assert_eq!(String::from_utf8(out).unwrap(), APPLIED);
}

#[test]
fn apply_into_no_file_makes_one() {
    let mut s = settings();
    s.models.truncate(1);
    s.session_summary = None;
    let out = apply(None, &s).unwrap();
    assert_eq!(
        String::from_utf8(out).unwrap(),
        "[models]\ndefault = \"pluxy/gpt-6.1-sol\"\nweb_search = \"pluxy/gpt-6.1-sol\"\n\n[model.\"pluxy/gpt-6.1-sol\"]\nmodel = \"gpt-6.1-sol\"\nbase_url = \"http://127.0.0.1:41999/v1\"\nname = \"GPT-6.1 Sol\"\napi_key = \"the-key\"\napi_backend = \"responses\"\ncontext_window = 400000\nreasoning_efforts = [\"low\", \"high\"]\n"
    );
}

#[test]
fn apply_again_is_unchanged_and_drops_entries_no_longer_listed_but_keeps_own_keys() {
    let once = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    assert_eq!(apply(Some(&once), &settings()).unwrap(), once);
    let edited = String::from_utf8(once).unwrap().replace(
        "context_window = 400000\n",
        "context_window = 400000\nreasoning = \"high\"\n",
    );
    let mut s = settings();
    s.models.truncate(1);
    s.session_summary = None;
    s.key = "new-key".into();
    let out = String::from_utf8(apply(Some(edited.as_bytes()), &s).unwrap()).unwrap();
    assert!(out.contains("reasoning = \"high\""), "{out}");
    assert!(out.contains("api_key = \"new-key\""), "{out}");
    assert!(!out.contains("claude-opus-5-5"), "{out}");
    assert!(out.contains("[model.my-local]"), "{out}");
}

#[test]
fn web_search_and_titles_follow_pluxys_models_but_not_over_the_persons_choice() {
    let roles = |config: &str, s: &Settings| {
        let out = String::from_utf8(apply(Some(config.as_bytes()), s).unwrap()).unwrap();
        let doc = out
            .parse::<pluxy_transactions::toml::toml_edit::DocumentMut>()
            .unwrap();
        ["web_search", "session_summary"].map(|k| {
            doc["models"]
                .get(k)
                .and_then(|v| v.as_str())
                .unwrap_or("-")
                .to_string()
        })
    };
    let s = settings();
    assert_eq!(
        roles("", &s),
        ["pluxy/gpt-6.1-sol", "pluxy/claude-opus-5-5"]
    );
    assert_eq!(
        roles(
            "[models]\nweb_search = \"grok-4.5\"\nsession_summary = \"pluxy/gpt-6.1-sol\"\n",
            &s
        ),
        ["grok-4.5", "pluxy/gpt-6.1-sol"]
    );
    let gone = "[models]\nweb_search = \"pluxy/old\"\nsession_summary = \"pluxy/old\"\n";
    assert_eq!(
        roles(gone, &s),
        ["pluxy/gpt-6.1-sol", "pluxy/claude-opus-5-5"]
    );
    let mut none = settings();
    none.web_search = None;
    assert_eq!(roles(gone, &none), ["-", "pluxy/claude-opus-5-5"]);
}

#[test]
fn an_older_apps_entries_are_left_and_counted() {
    let old = "[models]\ndefault = \"cpa-gui/a\"\n\n[model.\"cpa-gui/a\"]\nmodel = \"a\"\n";
    let out = String::from_utf8(apply(Some(old.as_bytes()), &settings()).unwrap()).unwrap();
    assert!(
        out.contains("[model.\"cpa-gui/a\"]\nmodel = \"a\"\n"),
        "{out}"
    );
    let r = read_back(Some(old.as_bytes()), None).unwrap();
    assert_eq!(r["legacy"], 1);
    assert_eq!(r["state"], "not-configured");
}

#[test]
fn read_back_shows_the_state_and_never_the_key() {
    let none = read_back(Some(ORIGINAL.as_bytes()), None).unwrap();
    assert_eq!(
        none,
        json!({"state": "not-configured", "base_url": null, "key_set": false, "key_sha256": null,
            "default": "grok-4.6", "model": null, "models": [], "legacy": 0})
    );
    let r = read_back(Some(APPLIED.as_bytes()), Some("http://127.0.0.1:41999")).unwrap();
    assert_eq!(
        r,
        json!({"state": "configured", "base_url": "http://127.0.0.1:41999/v1", "key_set": true,
            "key_sha256": "ad44dc8e51cfbfa55e81ddbb626b466241069045066846e7e4cd096131505290",
            "default": "pluxy/gpt-6.1-sol", "model": "gpt-6.1-sol",
            "models": [
                {"model": "gpt-6.1-sol", "name": "GPT-6.1 Sol", "context_window": 400000, "reasoning_efforts": ["low", "high"]},
                {"model": "claude-opus-5-5", "name": "claude-opus-5-5", "context_window": 200000, "reasoning_efforts": []}
            ],
            "legacy": 0})
    );
    assert!(!r.to_string().contains("the-key"));
    let other = read_back(Some(APPLIED.as_bytes()), Some("http://127.0.0.1:5000")).unwrap();
    assert_eq!(other["state"], "needs-update");
    let moved = APPLIED.replace("default = \"pluxy/gpt-6.1-sol\"", "default = \"grok-4.6\"");
    let r = read_back(Some(moved.as_bytes()), None).unwrap();
    assert_eq!(
        (r["state"].clone(), r["model"].clone()),
        (json!("needs-update"), json!(null))
    );
}

#[test]
fn entries_missing_a_model_or_on_another_api_need_repair_and_show_their_name() {
    let no_model = APPLIED.replace("model = \"claude-opus-5-5\"\n", "");
    let r = read_back(Some(no_model.as_bytes()), None).unwrap();
    assert_eq!(r["state"], "needs-update");
    assert_eq!(r["models"][1]["model"], "claude-opus-5-5");
    let other = APPLIED.replacen(
        "api_backend = \"responses\"\ncontext_window = 200000",
        "api_backend = \"chat_completions\"\ncontext_window = 200000",
        1,
    );
    assert_ne!(other, APPLIED);
    assert_eq!(
        read_back(Some(other.as_bytes()), None).unwrap()["state"],
        "needs-update"
    );
    let i = APPLIED.rfind("api_key = \"the-key\"\n").unwrap();
    let keyless = format!(
        "{}{}",
        &APPLIED[..i],
        &APPLIED[i + "api_key = \"the-key\"\n".len()..]
    );
    assert_eq!(
        read_back(Some(keyless.as_bytes()), None).unwrap()["state"],
        "needs-update"
    );
    let default_bare = APPLIED.replacen("model = \"gpt-6.1-sol\"\n", "", 1);
    let r = read_back(Some(default_bare.as_bytes()), None).unwrap();
    assert_eq!(
        (r["state"].clone(), r["model"].clone()),
        (json!("needs-update"), json!("gpt-6.1-sol"))
    );
}

#[test]
fn files_grok_build_would_not_take_are_refused() {
    for (bytes, says) in [
        ("[models\ndefault = \"x\"\n", "not TOML"),
        ("models = \"grok-4.6\"\n", "models is not a table"),
        ("[models]\ndefault = 4\n", "models.default is not a string"),
        ("model = []\n", "model is not a table"),
        ("model = { \"pluxy/a\" = \"x\" }\n", "is not a table"),
    ] {
        let e = parse(Some(bytes.as_bytes())).unwrap_err().to_string();
        assert!(e.contains(says), "{bytes:?}: {e}");
        assert!(apply(Some(bytes.as_bytes()), &settings()).is_err());
    }
    assert!(parse(Some(&[0xff, 0xfe])).is_err());
    assert!(parse(Some(b"  \n")).unwrap().as_table().is_empty());
    assert!(parse(Some(ORIGINAL.as_bytes())).is_ok());
}

#[test]
fn clear_takes_out_only_untouched_values() {
    let applied = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    assert_eq!(
        Checked
            .merge(0, Some(ORIGINAL.as_bytes()), Some(&applied), Some(&applied))
            .unwrap()
            .unwrap(),
        ORIGINAL.as_bytes()
    );
    let current = String::from_utf8(applied.clone())
        .unwrap()
        .replace("context_window = 400000", "context_window = 300000")
        .replace("model = \"qwen-coder\"", "model = \"qwen-coder-2\"");
    let out = Checked
        .merge(
            0,
            Some(ORIGINAL.as_bytes()),
            Some(&applied),
            Some(current.as_bytes()),
        )
        .unwrap()
        .unwrap();
    assert_eq!(
        String::from_utf8(out).unwrap(),
        r#"# Grok Build config, kept by hand
[models]
default = "grok-4.6" # my default

[model.my-local]
model = "qwen-coder-2"
base_url = "http://127.0.0.1:8080/v1"
api_backend = "responses"

[model."pluxy/gpt-6.1-sol"]
context_window = 300000

[ui]
future_flag = true
"#
    );
    let made = apply(None, &settings()).unwrap();
    assert_eq!(
        Checked.merge(0, None, Some(&made), Some(&made)).unwrap(),
        None
    );
    assert!(Checked
        .merge(
            0,
            Some(ORIGINAL.as_bytes()),
            Some(&applied),
            Some(b"[models")
        )
        .is_err());
}

#[test]
fn leaves_name_settings_by_path() {
    let l = leaves(ORIGINAL.as_bytes()).unwrap();
    let paths: Vec<Vec<String>> = l.into_iter().map(|(p, _)| p).collect();
    assert_eq!(
        paths,
        vec![
            vec!["models".to_string(), "default".into()],
            vec!["model".into(), "my-local".into(), "model".into()],
            vec!["model".into(), "my-local".into(), "base_url".into()],
            vec!["model".into(), "my-local".into(), "api_backend".into()],
            vec!["ui".into(), "future_flag".into()],
        ]
    );
    assert!(leaves(b"[models").is_none());
}

#[test]
fn the_input_is_checked() {
    let ok = json!({
        "base_url": "http://127.0.0.1:41999",
        "model": "a",
        "models": [{"model": "a", "name": "", "context_window": 1000}],
    });
    let s = crate::settings(&ok, "k").unwrap();
    assert_eq!(s.models[0].name, "a");
    assert_eq!(s.base_url, "http://127.0.0.1:41999/v1");
    for (field, bad) in [
        ("model", json!("b")),
        ("model", json!("a b")),
        ("models", json!([])),
        (
            "models",
            json!([{"model": "a", "name": "", "context_window": 1000},
                {"model": "a", "name": "", "context_window": 1000}]),
        ),
        (
            "models",
            json!([{"model": "a", "name": "", "context_window": 0}]),
        ),
        ("base_url", json!("ftp://x")),
    ] {
        let mut i = ok.clone();
        i[field] = bad.clone();
        assert!(crate::settings(&i, "k").is_err(), "{field} {bad}");
    }
    assert!(crate::settings(&ok, "").is_err());
    let e = crate::settings(&ok, "pluxy-$HOME-key").unwrap_err();
    assert!(e.message.contains("$"), "{e}");
    assert!(crate::settings(&ok, "a key").is_err());
}

#[test]
fn printing_the_settings_never_shows_the_key() {
    let shown = format!("{:?}", settings());
    assert!(!shown.contains("the-key"), "{shown}");
    assert!(shown.contains("[redacted]"), "{shown}");
}

#[test]
fn apply_removes_efforts_when_none_are_given() {
    let once = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    let mut s = settings();
    s.models[0].reasoning_efforts.clear();
    let out = String::from_utf8(apply(Some(&once), &s).unwrap()).unwrap();
    assert!(!out.contains("reasoning_efforts"), "{out}");
}

#[test]
fn read_back_returns_efforts_and_an_old_backend_needs_update() {
    let r = read_back(Some(APPLIED.as_bytes()), None).unwrap();
    assert_eq!(r["state"], "configured");
    assert_eq!(r["models"][0]["reasoning_efforts"], json!(["low", "high"]));
    assert_eq!(r["models"][1]["reasoning_efforts"], json!([]));
    let old = APPLIED.replacen(
        "api_backend = \"responses\"\ncontext_window = 400000",
        "api_backend = \"chat_completions\"\ncontext_window = 400000",
        1,
    );
    assert_ne!(old, APPLIED);
    assert_eq!(
        read_back(Some(old.as_bytes()), None).unwrap()["state"],
        "needs-update"
    );
}
