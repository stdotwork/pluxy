use crate::auth::{self, Sign};
use crate::config::{apply, base_url_of, leaves, merge, parse, read_back, Agents, Settings};
use crate::Checked;
use pluxy_transactions::Merge;
use serde_json::json;

const ORIGINAL: &str = r#"# Codex config, kept by hand
model = "gpt-6.1-sol" # my default
approval_policy = "on-request"

[model_providers.openai-proxy]
name = "My proxy"
base_url = "https://example.invalid/v1"

[features]
future_flag = true
"#;

fn settings() -> Settings {
    Settings {
        base_url: base_url_of("http://127.0.0.1:41999/"),
        model: "gpt-6.1-terra".into(),
        catalog: Some("pluxy-model-catalog.json".into()),
        agents: Agents::codex_default(),
    }
}

fn signed_in() -> Sign {
    Sign {
        key: Some("the-key".into()),
    }
}

const APPLIED: &str = r#"# Codex config, kept by hand
model = "gpt-6.1-terra" # my default
approval_policy = "on-request"
model_catalog_json = "pluxy-model-catalog.json"
openai_base_url = "http://127.0.0.1:41999/v1"

[model_providers.openai-proxy]
name = "My proxy"
base_url = "https://example.invalid/v1"

[features]
future_flag = true
"#;

#[test]
fn apply_keeps_the_built_in_provider_and_comments_and_unknown_tables() {
    let out = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    assert_eq!(String::from_utf8(out).unwrap(), APPLIED);
}

#[test]
fn apply_into_no_file_makes_one_without_a_provider() {
    let out = String::from_utf8(apply(None, &settings()).unwrap()).unwrap();
    assert_eq!(
        out,
        "model = \"gpt-6.1-terra\"\nmodel_catalog_json = \"pluxy-model-catalog.json\"\nopenai_base_url = \"http://127.0.0.1:41999/v1\"\n"
    );
    assert!(!out.contains("model_provider ="), "{out}");
}

#[test]
fn apply_again_is_unchanged() {
    let once = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    assert_eq!(apply(Some(&once), &settings()).unwrap(), once);
}

#[test]
fn a_provider_the_person_chose_gives_way_to_the_built_in_one_and_the_key_stays_out_of_the_file() {
    let before = "model_provider = \"ollama\"\n[model_providers.own]\nname = \"own\"\n";
    let out = String::from_utf8(apply(Some(before.as_bytes()), &settings()).unwrap()).unwrap();
    assert!(out.contains("model_provider = \"openai\""), "{out}");
    assert!(out.contains("[model_providers.own]"), "{out}");
    assert!(!out.contains("the-key") && !out.contains("experimental_bearer_token"));
    let kept = "model_provider = \"openai\"\n";
    let out = String::from_utf8(apply(Some(kept.as_bytes()), &settings()).unwrap()).unwrap();
    assert!(out.starts_with("model_provider = \"openai\"\n"), "{out}");
}

#[test]
fn the_provider_an_earlier_pluxy_wrote_is_taken_out_with_its_pointer() {
    let earlier = r#"model_provider = "pluxy"
model = "gpt-6.1-sol"
model_catalog_json = "pluxy-model-catalog.json"

[model_providers.pluxy]
name = "pluxy"
base_url = "http://127.0.0.1:41999/v1"
wire_api = "responses"
experimental_bearer_token = "the-key"

[model_providers.pluxy.capabilities]
remote_compaction = "v2"

[model_providers.mine]
name = "mine"
"#;
    let before = read_back(Some(earlier.as_bytes()), &signed_in(), None).unwrap();
    assert_eq!(before["state"], "needs-update");
    assert_eq!(before["base_url"], "http://127.0.0.1:41999/v1");
    assert_eq!(before["provider"], "pluxy");
    let out = String::from_utf8(apply(Some(earlier.as_bytes()), &settings()).unwrap()).unwrap();
    assert!(!out.contains("model_provider ="), "{out}");
    assert!(
        !out.contains("pluxy]") && !out.contains("remote_compaction"),
        "{out}"
    );
    assert!(out.contains("[model_providers.mine]"), "{out}");
    let after = read_back(
        Some(out.as_bytes()),
        &signed_in(),
        Some("http://127.0.0.1:41999"),
    )
    .unwrap();
    assert_eq!(after["state"], "configured");
    let alone = "model_provider = \"pluxy\"\n[model_providers.pluxy]\nbase_url = \"x\"\n";
    let out = String::from_utf8(apply(Some(alone.as_bytes()), &settings()).unwrap()).unwrap();
    assert!(!out.contains("model_providers"), "{out}");
}

#[test]
fn agents_are_written_only_when_they_differ_from_codex_defaults_or_the_file_has_them() {
    let out = String::from_utf8(apply(None, &settings()).unwrap()).unwrap();
    assert!(!out.contains("[agents]"));
    let mut s = settings();
    s.agents = Agents {
        enabled: true,
        max_threads: Some(4),
        model: "gpt-6-luna".into(),
        effort: "low".into(),
        interrupt: false,
    };
    let out = String::from_utf8(apply(None, &s).unwrap()).unwrap();
    assert!(out.ends_with(
        "\n[agents]\nenabled = true\ninterrupt_message = false\nmax_concurrent_threads_per_session = 4\ndefault_subagent_model = \"gpt-6-luna\"\ndefault_subagent_reasoning_effort = \"low\"\n"
    ), "{out}");
    let back = String::from_utf8(apply(Some(out.as_bytes()), &settings()).unwrap()).unwrap();
    assert!(
        back.ends_with("\n[agents]\nenabled = true\ninterrupt_message = true\n"),
        "{back}"
    );
}

#[test]
fn codexs_max_threads_alias_is_read_and_replaced_by_the_one_setting_written() {
    let file = "[agents]\nmax_threads = 6\n";
    let read = read_back(Some(file.as_bytes()), &Sign::default(), None).unwrap();
    assert_eq!(read["agents"]["max_threads"], 6);
    let mut s = settings();
    s.agents.max_threads = Some(6);
    let out = String::from_utf8(apply(Some(file.as_bytes()), &s).unwrap()).unwrap();
    assert!(
        out.starts_with(
            "model = \"gpt-6.1-terra\"\nmodel_catalog_json = \"pluxy-model-catalog.json\"\nopenai_base_url = \"http://127.0.0.1:41999/v1\"\n[agents]\nenabled = true\ninterrupt_message = true\nmax_concurrent_threads_per_session = 6\n"
        ),
        "{out}"
    );
    assert!(!out.contains("max_threads ="), "{out}");
}

#[test]
fn clear_keeps_the_persons_edits_and_comments() {
    let applied = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    let edited = String::from_utf8(applied.clone())
        .unwrap()
        .replace("model = \"gpt-6.1-terra\"", "model = \"their-model\"")
        .replace("[features]\n", "[features]\n# mine\nmy_flag = 2\n");
    let cleared = Checked
        .merge(
            0,
            Some(ORIGINAL.as_bytes()),
            Some(&applied),
            Some(edited.as_bytes()),
        )
        .unwrap()
        .unwrap();
    assert_eq!(
        String::from_utf8(cleared).unwrap(),
        r#"# Codex config, kept by hand
model = "their-model" # my default
approval_policy = "on-request"

[model_providers.openai-proxy]
name = "My proxy"
base_url = "https://example.invalid/v1"

[features]
# mine
my_flag = 2
future_flag = true
"#
    );
}

#[test]
fn clear_of_an_untouched_apply_gives_the_original_bytes_and_of_a_made_file_removes_it() {
    let applied = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    let back = merge(Some(ORIGINAL.as_bytes()), Some(&applied), &applied).unwrap();
    assert_eq!(String::from_utf8(back.unwrap()).unwrap(), ORIGINAL);
    let made = apply(None, &settings()).unwrap();
    assert_eq!(merge(None, Some(&made), &made).unwrap(), None);
}

#[test]
fn files_codex_would_not_take_are_refused() {
    for (bytes, says) in [
        ("model = \n", "not TOML"),
        ("agents = true\n", "agents is not a table"),
        ("model_providers = 1\n", "model_providers is not a table"),
        (
            "cli_auth_credentials_store = \"keyring\"\n",
            "ignores auth.json",
        ),
    ] {
        let e = parse(Some(bytes.as_bytes())).unwrap_err();
        assert!(e.message.contains(says), "{bytes}: {}", e.message);
        assert!(apply(Some(bytes.as_bytes()), &settings()).is_err());
    }
    assert!(parse(Some(b"   \n")).unwrap().is_empty());
    for store in ["file", "auto"] {
        let ok = format!("cli_auth_credentials_store = \"{store}\"\n");
        assert!(parse(Some(ok.as_bytes())).is_ok(), "{store}");
    }
}

#[test]
fn read_back_shows_the_state_never_the_key() {
    let none = read_back(Some(ORIGINAL.as_bytes()), &Sign::default(), None).unwrap();
    assert_eq!(none["state"], "not-configured");
    assert_eq!(none["model"], "gpt-6.1-sol");
    assert_eq!(
        none["agents"],
        json!({"enabled": true, "max_threads": null, "model": "", "effort": "", "interrupt": true})
    );
    let applied = apply(Some(ORIGINAL.as_bytes()), &settings()).unwrap();
    let at = Some("http://127.0.0.1:41999");
    let v = read_back(Some(&applied), &signed_in(), at).unwrap();
    assert_eq!(v["state"], "configured");
    assert_eq!(v["key_set"], true);
    assert_eq!(
        v["key_sha256"],
        "ad44dc8e51cfbfa55e81ddbb626b466241069045066846e7e4cd096131505290"
    );
    assert_eq!(none["key_sha256"], serde_json::Value::Null);
    assert_eq!(v["provider"], serde_json::Value::Null);
    assert!(!v.to_string().contains("the-key"));
    let other = read_back(Some(&applied), &signed_in(), Some("http://127.0.0.1:1")).unwrap();
    assert_eq!(other["state"], "needs-update");
    let no_key = read_back(Some(&applied), &Sign::default(), at).unwrap();
    assert_eq!(no_key["state"], "needs-update");
    assert_eq!(no_key["key_set"], false);
    let elsewhere = String::from_utf8(applied.clone()).unwrap().replace(
        "approval_policy",
        "model_provider = \"ollama\"\napproval_policy",
    );
    let off = read_back(Some(elsewhere.as_bytes()), &signed_in(), at).unwrap();
    assert_eq!(off["state"], "needs-update");
    let unlisted = String::from_utf8(applied)
        .unwrap()
        .replace("model_catalog_json = \"pluxy-model-catalog.json\"\n", "");
    let v = read_back(Some(unlisted.as_bytes()), &signed_in(), at).unwrap();
    assert_eq!(v["state"], "configured");
}

#[test]
fn the_key_goes_into_auth_json_beside_the_chatgpt_sign_in_and_comes_back_out() {
    let chatgpt = br#"{
  "auth_mode": "chatgpt",
  "OPENAI_API_KEY": null,
  "tokens": {
    "id_token": "i",
    "access_token": "a",
    "refresh_token": "r",
    "account_id": "acct-1"
  },
  "last_refresh": "2026-12-13T00:00:00Z"
}
"#;
    let applied = auth::apply(Some(chatgpt), &"the-key".into()).unwrap();
    let v: serde_json::Value = serde_json::from_slice(&applied).unwrap();
    assert_eq!(v["auth_mode"], "apikey");
    assert_eq!(v["OPENAI_API_KEY"], "the-key");
    assert_eq!(v["tokens"]["refresh_token"], "r");
    assert_eq!(v["last_refresh"], "2026-12-13T00:00:00Z");
    assert_eq!(
        auth::read(Some(&applied)).unwrap().key.as_deref(),
        Some("the-key")
    );
    assert_eq!(auth::read(Some(chatgpt)).unwrap().key, None);
    assert_eq!(
        auth::apply(Some(&applied), &"the-key".into()).unwrap(),
        applied
    );
    let back = auth::Checked
        .merge(0, Some(chatgpt), Some(&applied), Some(&applied))
        .unwrap();
    assert_eq!(back.as_deref(), Some(&chatgpt[..]));
    let made = auth::apply(None, &"the-key".into()).unwrap();
    assert_eq!(
        serde_json::from_slice::<serde_json::Value>(&made).unwrap(),
        json!({"auth_mode": "apikey", "OPENAI_API_KEY": "the-key"})
    );
    assert_eq!(
        auth::Checked
            .merge(0, None, Some(&made), Some(&made))
            .unwrap(),
        None
    );
}

#[test]
fn a_sign_in_made_while_connected_survives_the_disconnect() {
    let chatgpt =
        br#"{"auth_mode": "chatgpt", "OPENAI_API_KEY": null, "tokens": {"refresh_token": "old"}}"#;
    let applied = auth::apply(Some(chatgpt), &"the-key".into()).unwrap();
    let relogin =
        br#"{"auth_mode": "chatgpt", "OPENAI_API_KEY": null, "tokens": {"refresh_token": "new"}}"#;
    let back = auth::Checked
        .merge(0, Some(chatgpt), Some(&applied), Some(relogin))
        .unwrap()
        .unwrap();
    let v: serde_json::Value = serde_json::from_slice(&back).unwrap();
    assert_eq!(v["tokens"]["refresh_token"], "new");
    assert_eq!(v["auth_mode"], "chatgpt");
    assert_eq!(v["OPENAI_API_KEY"], serde_json::Value::Null);
    assert_eq!(
        auth::Checked
            .merge(0, Some(chatgpt), Some(&applied), Some(b"  \n"))
            .unwrap(),
        None
    );
}

#[test]
fn an_auth_file_that_is_not_an_object_is_refused() {
    for bytes in ["[1]", "\"x\"", "nope"] {
        assert!(auth::parse(Some(bytes.as_bytes())).is_err(), "{bytes}");
        assert!(auth::apply(Some(bytes.as_bytes()), &"k".into()).is_err());
    }
    assert!(auth::parse(Some(b" \n")).unwrap().is_empty());
    assert_eq!(
        auth::read(Some(br#"{"auth_mode":"chatgpt","OPENAI_API_KEY":"stale"}"#))
            .unwrap()
            .key,
        None
    );
    assert_eq!(
        auth::read(Some(br#"{"OPENAI_API_KEY":"k"}"#))
            .unwrap()
            .key
            .as_deref(),
        Some("k")
    );
}

#[test]
fn leaves_name_settings_by_path() {
    let l = leaves(APPLIED.as_bytes()).unwrap();
    let paths: Vec<String> = l.iter().map(|(p, _)| p.join(".")).collect();
    assert_eq!(
        paths,
        [
            "model",
            "approval_policy",
            "model_catalog_json",
            "openai_base_url",
            "model_providers.openai-proxy.name",
            "model_providers.openai-proxy.base_url",
            "features.future_flag",
        ]
    );
    assert!(leaves(b"= nope").is_none());
}

#[test]
fn printing_the_settings_never_shows_the_key() {
    let shown = format!("{:?}", signed_in_secret());
    assert!(!shown.contains("the-key"), "{shown}");
    assert!(shown.contains("[redacted]"), "{shown}");
}

fn signed_in_secret() -> pluxy_secret::Secret {
    "the-key".into()
}
