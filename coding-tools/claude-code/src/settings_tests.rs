use crate::settings::{apply, parse, read_back, split_one_m, Checked, Settings};
use pluxy_transactions::Merge;
use serde_json::{json, Value};

const ORIGINAL: &str = r#"{
  "$schema": "https://json.schemastore.org/claude-code-settings.json",
  "env": {
    "API_TIMEOUT_MS": "1200000",
    "ANTHROPIC_API_KEY": "own-key",
    "ANTHROPIC_MODEL": "their-model"
  },
  "model": "sonnet",
  "big": 12345678901234567890
}
"#;

fn input() -> Value {
    json!({
        "base_url": "http://127.0.0.1:41999",
        "opus": "claude-opus-5-5",
        "sonnet": "gpt-6.1-sol",
        "sonnet_1m": true,
        "haiku": "claude-haiku-5-5[1m]",
        "fable": "",
        "fable_1m": true,
        "startup_model": "opus",
        "subagent_model": "",
        "max_context_tokens": 272000,
        "auto_compact_pct": 75,
        "disable_auto_compact": true,
    })
}

fn settings(input: &Value) -> Settings {
    Settings::from_input(input, "the-key").unwrap()
}

fn applied() -> String {
    String::from_utf8(apply(Some(ORIGINAL.as_bytes()), &settings(&input())).unwrap()).unwrap()
}

#[test]
fn apply_writes_claude_codes_variables_and_keeps_everything_else() {
    let want = r#"{
  "$schema": "https://json.schemastore.org/claude-code-settings.json",
  "env": {
    "API_TIMEOUT_MS": "1200000",
    "ANTHROPIC_BASE_URL": "http://127.0.0.1:41999",
    "ANTHROPIC_AUTH_TOKEN": "the-key",
    "ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-opus-5-5",
    "ANTHROPIC_DEFAULT_SONNET_MODEL": "gpt-6.1-sol[1m]",
    "ANTHROPIC_DEFAULT_HAIKU_MODEL": "claude-haiku-5-5[1m]",
    "ANTHROPIC_DEFAULT_FABLE_MODEL": "gpt-6.1-sol[1m]",
    "ANTHROPIC_DEFAULT_OPUS_MODEL_NAME": "Opus · claude-opus-5-5",
    "ANTHROPIC_DEFAULT_OPUS_MODEL_DESCRIPTION": "Auto-compact window: 272K",
    "ANTHROPIC_DEFAULT_SONNET_MODEL_NAME": "Sonnet · gpt-6.1-sol[1m]",
    "ANTHROPIC_DEFAULT_SONNET_MODEL_DESCRIPTION": "1M enabled · Auto-compact window: 272K",
    "ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME": "Haiku · claude-haiku-5-5[1m]",
    "ANTHROPIC_DEFAULT_HAIKU_MODEL_DESCRIPTION": "1M enabled · Auto-compact window: 272K",
    "ANTHROPIC_DEFAULT_FABLE_MODEL_NAME": "Fable · gpt-6.1-sol[1m]",
    "ANTHROPIC_DEFAULT_FABLE_MODEL_DESCRIPTION": "1M enabled · Auto-compact window: 272K",
    "ANTHROPIC_CUSTOM_MODEL_OPTION": "gpt-6.1-sol[1m]",
    "ANTHROPIC_CUSTOM_MODEL_OPTION_NAME": "gpt-6.1-sol[1m]",
    "ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION": "1M enabled · Auto-compact window: 272K",
    "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1",
    "CLAUDE_CODE_AUTO_MODE_SERVER": "0",
    "CLAUDE_CODE_MAX_CONTEXT_TOKENS": "272000",
    "CLAUDE_CODE_AUTO_COMPACT_WINDOW": "272000",
    "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "75",
    "DISABLE_AUTO_COMPACT": "1"
  },
  "model": "opus",
  "big": 12345678901234567890,
  "autoCompactWindow": 272000,
  "autoCompactEnabled": false
}
"#;
    assert_eq!(applied(), want);
}

#[test]
fn apply_to_no_file_starts_from_an_empty_object_and_empty_choices_remove_their_keys() {
    let mut i = input();
    i["startup_model"] = json!("");
    i["subagent_model"] = json!("worker");
    let out = apply(None, &settings(&i)).unwrap();
    let v: Value = serde_json::from_slice(&out).unwrap();
    assert!(v.get("model").is_none());
    assert_eq!(v["env"]["CLAUDE_CODE_SUBAGENT_MODEL"], "worker");
    i["subagent_model"] = json!("");
    let again: Value = serde_json::from_slice(&apply(Some(&out), &settings(&i)).unwrap()).unwrap();
    assert!(again["env"].get("CLAUDE_CODE_SUBAGENT_MODEL").is_none());
    assert_eq!(
        apply(Some(b"  \n"), &settings(&i)).unwrap(),
        apply(None, &settings(&i)).unwrap()
    );
}

#[test]
fn clear_after_the_persons_edits_keeps_them_and_brings_back_what_apply_took() {
    let edited = applied()
        .replace(
            "\"API_TIMEOUT_MS\": \"1200000\"",
            "\"API_TIMEOUT_MS\": \"5\"",
        )
        .replace("\"model\": \"opus\"", "\"model\": \"fable\"");
    let cleared = Checked
        .merge(
            0,
            Some(ORIGINAL.as_bytes()),
            Some(applied().as_bytes()),
            Some(edited.as_bytes()),
        )
        .unwrap()
        .unwrap();
    let want = r#"{
  "$schema": "https://json.schemastore.org/claude-code-settings.json",
  "env": {
    "API_TIMEOUT_MS": "5",
    "ANTHROPIC_API_KEY": "own-key",
    "ANTHROPIC_MODEL": "their-model"
  },
  "model": "fable",
  "big": 12345678901234567890
}
"#;
    assert_eq!(String::from_utf8(cleared).unwrap(), want);
}

#[test]
fn clear_after_claude_code_turned_the_model_into_its_1m_form_brings_back_the_original() {
    let applied = applied();
    let mut rewritten: Value = serde_json::from_str(&applied).unwrap();
    let rest = rewritten
        .as_object_mut()
        .unwrap()
        .remove("$schema")
        .unwrap();
    rewritten["model"] = json!("opus[1m]");
    rewritten["$schema"] = rest;
    let rewritten = serde_json::to_vec_pretty(&rewritten).unwrap();
    let cleared = Checked
        .merge(
            0,
            Some(ORIGINAL.as_bytes()),
            Some(applied.as_bytes()),
            Some(&rewritten),
        )
        .unwrap()
        .unwrap();
    assert_eq!(String::from_utf8(cleared).unwrap(), ORIGINAL);

    let chosen = applied.replace("\"model\": \"opus\"", "\"model\": \"sonnet[1m]\"");
    let kept = Checked
        .merge(
            0,
            Some(ORIGINAL.as_bytes()),
            Some(applied.as_bytes()),
            Some(chosen.as_bytes()),
        )
        .unwrap()
        .unwrap();
    let kept: Value = serde_json::from_slice(&kept).unwrap();
    assert_eq!(kept["model"], "sonnet[1m]");
}

#[test]
fn settings_claude_code_would_not_take_are_refused() {
    for (bytes, says) in [
        (
            &b"{\"$schema\": \"https://example.invalid/x.json\"}"[..],
            "another schema",
        ),
        (b"{\"$schema\": 1}", "another schema"),
        (b"[1, 2]", "not a JSON object"),
        (b"{\"env\": {\"A\": {}}}", "env is not an object of strings"),
        (b"{\"env\": []}", "env is not an object of strings"),
        (b"{\n  // a comment\n}", "not JSON"),
    ] {
        let e = parse(Some(bytes)).unwrap_err().to_string();
        assert!(e.contains(says), "{e} should say {says}");
        assert!(apply(Some(bytes), &settings(&input())).is_err());
        assert!(read_back(Some(bytes), None).is_err());
        assert!(Checked.merge(0, None, None, Some(bytes)).is_err());
    }
    assert!(parse(Some(
        b"{\"$schema\": \"https://json.schemastore.org/claude-code-settings.json\"}"
    ))
    .is_ok());
    assert!(parse(None).unwrap().is_empty());
}

#[test]
fn settings_claude_code_takes_are_kept_as_written() {
    let schema = r#""$schema": "https://www.schemastore.org/claude-code-settings.json""#;
    let env = r#""MAX_THINKING_TOKENS": 8000,
    "OTEL_METRICS": true,
    "RATIO": 1.50"#;
    let original = format!("{{\n  {schema},\n  \"env\": {{\n    {env}\n  }}\n}}\n");
    let original = original.as_bytes();
    let applied = apply(Some(original), &settings(&input())).unwrap();
    let text = String::from_utf8(applied.clone()).unwrap();
    assert!(text.contains(schema) && text.contains(env), "{text}");
    let restored = Checked.merge(0, Some(original), Some(&applied), Some(&applied));
    assert_eq!(restored.unwrap().unwrap(), original);
    let edited = text.replace("8000", "9000");
    let kept = Checked
        .merge(0, Some(original), Some(&applied), Some(edited.as_bytes()))
        .unwrap()
        .unwrap();
    assert_eq!(
        String::from_utf8(kept).unwrap(),
        String::from_utf8_lossy(original).replace("8000", "9000")
    );
}

#[test]
fn read_back_reads_numbers_as_the_text_claude_code_makes_of_them() {
    let v = read_back(
        Some(
            br#"{"env": {
                "ANTHROPIC_BASE_URL": "http://127.0.0.1:41999",
                "ANTHROPIC_AUTH_TOKEN": "the-key",
                "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": 1,
                "CLAUDE_CODE_AUTO_MODE_SERVER": 0,
                "CLAUDE_CODE_AUTO_COMPACT_WINDOW": 272000,
                "DISABLE_AUTO_COMPACT": 1
            }}"#,
        ),
        Some("http://127.0.0.1:41999"),
    )
    .unwrap();
    assert_eq!(v["state"], "configured");
    assert_eq!(v["max_context_tokens"], 272000);
    assert_eq!(v["disable_auto_compact"], true);
}

#[test]
fn read_back_shows_the_applied_values_and_never_the_key() {
    let v = read_back(Some(applied().as_bytes()), Some("http://127.0.0.1:41999")).unwrap();
    assert_eq!(
        v,
        json!({
            "state": "configured",
            "base_url": "http://127.0.0.1:41999",
            "key_set": true,
            "key_sha256": "ad44dc8e51cfbfa55e81ddbb626b466241069045066846e7e4cd096131505290",
            "startup_model": "opus",
            "subagent_model": "",
            "max_context_tokens": 272000,
            "auto_compact_pct": 75,
            "disable_auto_compact": true,
            "opus": "claude-opus-5-5", "opus_1m": false,
            "sonnet": "gpt-6.1-sol", "sonnet_1m": true,
            "haiku": "claude-haiku-5-5", "haiku_1m": true,
            "fable": "gpt-6.1-sol", "fable_1m": true,
        })
    );
    assert!(!v.to_string().contains("the-key"));
    let other = read_back(Some(applied().as_bytes()), Some("http://127.0.0.1:1")).unwrap();
    assert_eq!(other["state"], "needs-update");
    let none = read_back(Some(ORIGINAL.as_bytes()), None).unwrap();
    assert_eq!(none["state"], "not-configured");
    assert_eq!(none["key_set"], false);
    assert_eq!(none["key_sha256"], Value::Null);
    assert_eq!(none["startup_model"], "sonnet");
}

#[test]
fn the_1m_suffix_is_split_in_any_case_and_repeated() {
    assert_eq!(split_one_m("m[1M]"), ("m".to_string(), true));
    assert_eq!(split_one_m(" m [1m][1m] "), ("m".to_string(), true));
    assert_eq!(split_one_m("m"), ("m".to_string(), false));
}

#[test]
fn unicode_models_round_trip_with_and_without_the_1m_suffix() {
    let mut i = input();
    i["opus"] = json!("éabc");
    i["haiku"] = json!("\u{3000}éabc\u{3000}[1M][1m]\u{3000}");
    let out = apply(None, &settings(&i)).unwrap();
    let written: Value = serde_json::from_slice(&out).unwrap();
    assert_eq!(written["env"]["ANTHROPIC_DEFAULT_HAIKU_MODEL"], "éabc[1m]");
    let read = read_back(Some(&out), None).unwrap();
    assert_eq!(read["opus"], "éabc");
    assert_eq!(read["opus_1m"], false);
    assert_eq!(read["haiku"], "éabc");
    assert_eq!(read["haiku_1m"], true);
}

#[test]
fn read_back_handles_unicode_in_existing_role_models() {
    let file = r#"{"env":{"ANTHROPIC_DEFAULT_OPUS_MODEL":"éabc"}}"#;
    let read = read_back(Some(file.as_bytes()), None).unwrap();
    assert_eq!(read["opus"], "éabc");
    assert_eq!(read["opus_1m"], false);
}

#[test]
fn only_fable_may_be_omitted_and_it_falls_back_to_sonnet() {
    let mut i = input();
    i.as_object_mut().unwrap().remove("fable");
    let out = apply(None, &settings(&i)).unwrap();
    assert_eq!(out, apply(None, &settings(&input())).unwrap());
    let read = read_back(Some(&out), None).unwrap();
    assert_eq!(read["fable"], "gpt-6.1-sol");
    assert_eq!(read["fable_1m"], true);

    for field in ["opus", "sonnet", "haiku", "startup_model", "subagent_model"] {
        let mut i = input();
        i.as_object_mut().unwrap().remove(field);
        assert!(Settings::from_input(&i, "the-key").is_err(), "{field}");
    }
}

#[test]
fn inputs_out_of_range_are_refused() {
    for (field, value) in [
        ("max_context_tokens", json!(99_999)),
        ("max_context_tokens", json!(1_000_001)),
        ("auto_compact_pct", json!(0)),
        ("auto_compact_pct", json!(101)),
        ("base_url", json!("ftp://core")),
        ("base_url", json!("http://a b")),
        ("opus", json!("")),
        ("sonnet", json!("x\ny")),
        ("haiku", json!("h".repeat(241))),
        ("opus", json!("[1m]")),
        ("fable", json!(" [1M] ")),
        ("fable", Value::Null),
        ("fable", json!(42)),
        ("startup_model", json!("[1m]")),
        ("subagent_model", json!("[1m][1m]")),
    ] {
        let mut i = input();
        i[field] = value.clone();
        assert!(
            Settings::from_input(&i, "the-key").is_err(),
            "{field} = {value} was taken"
        );
    }
    assert!(Settings::from_input(&input(), "").is_err());
    assert!(Settings::from_input(&input(), "a key").is_err());
}

#[test]
fn printing_the_settings_never_shows_the_key() {
    let shown = format!("{:?}", settings(&input()));
    assert!(!shown.contains("the-key"), "{shown}");
    assert!(shown.contains("[redacted]"), "{shown}");
}

#[test]
fn apply_writes_the_file_with_the_indent_it_had() {
    let tabs = "{\n\t\"theme\": \"dark\"\n}\n";
    let four = "{\n    \"theme\": \"dark\"\n}\n";
    for (before, unit) in [(tabs, "\t"), (four, "    ")] {
        let out = String::from_utf8(apply(Some(before.as_bytes()), &settings(&input())).unwrap())
            .unwrap();
        assert!(
            out.contains(&format!("\n{unit}\"theme\": \"dark\"")),
            "{out}"
        );
        assert!(out.contains(&format!("\n{unit}\"env\": {{")), "{out}");
        assert!(!out.contains("\n  \""), "{out}");
    }
    let fresh = String::from_utf8(apply(None, &settings(&input())).unwrap()).unwrap();
    assert!(fresh.contains("\n  \"env\": {"), "{fresh}");
}

#[test]
fn bom_is_accepted_on_read_and_kept_on_write_and_merge() {
    const BOM: &[u8] = b"\xEF\xBB\xBF";
    let mut with_bom = BOM.to_vec();
    with_bom.extend_from_slice(ORIGINAL.as_bytes());

    let read = read_back(Some(&with_bom), None).unwrap();
    assert_eq!(read["state"], "not-configured");
    assert_eq!(read["startup_model"], "sonnet");

    let out = apply(Some(&with_bom), &settings(&input())).unwrap();
    assert!(out.starts_with(BOM), "apply dropped the UTF-8 BOM");
    let body = out.strip_prefix(BOM).unwrap();
    assert_eq!(String::from_utf8(body.to_vec()).unwrap(), applied());

    let configured = read_back(Some(&out), Some("http://127.0.0.1:41999")).unwrap();
    assert_eq!(configured["state"], "configured");

    let bom_only = apply(Some(BOM), &settings(&input())).unwrap();
    assert!(bom_only.starts_with(BOM));
    let plain = apply(None, &settings(&input())).unwrap();
    assert!(!plain.starts_with(BOM));
    assert_eq!(bom_only.strip_prefix(BOM).unwrap(), plain.as_slice());

    let mut edited = BOM.to_vec();
    edited.extend_from_slice(
        applied()
            .replace("\"model\": \"opus\"", "\"model\": \"fable\"")
            .as_bytes(),
    );
    let merged = Checked
        .merge(0, Some(&with_bom), Some(&out), Some(&edited))
        .unwrap()
        .unwrap();
    assert!(merged.starts_with(BOM), "merge dropped the UTF-8 BOM");
    let parsed: Value = serde_json::from_slice(merged.strip_prefix(BOM).unwrap()).unwrap();
    assert_eq!(parsed["model"], "fable");
    assert_eq!(parsed["env"]["ANTHROPIC_API_KEY"], "own-key");
    assert!(parsed["env"].get("ANTHROPIC_BASE_URL").is_none());

    let restored = Checked
        .merge(0, Some(&with_bom), Some(&out), Some(&out))
        .unwrap()
        .unwrap();
    assert_eq!(restored, with_bom);
}

fn with_picker(rows: Value) -> Value {
    let mut i = input();
    i["picker"] = rows;
    i
}

fn picker_of(bytes: &[u8]) -> Value {
    serde_json::from_slice::<Value>(bytes).unwrap()["modelPicker"].clone()
}

#[test]
fn apply_lists_the_pools_other_models_in_the_picker() {
    let rows = json!([
        {"model": "gpt-6.2-sol", "label": "GPT-6.2 Sol", "provider": "ChatGPT (Codex)"},
        {"model": "grok-5", "label": "grok-5", "provider": "xAI"},
    ]);
    let out = apply(Some(ORIGINAL.as_bytes()), &settings(&with_picker(rows))).unwrap();
    assert_eq!(
        picker_of(&out),
        json!({"options": [
            {"model": "gpt-6.2-sol", "label": "GPT-6.2 Sol", "description": "ChatGPT (Codex) via pluxy"},
            {"model": "grok-5", "label": "grok-5", "description": "xAI via pluxy"},
        ]})
    );
}

#[test]
fn apply_keeps_the_persons_picker_rows_and_replaces_only_its_own() {
    let before = r#"{
  "modelPicker": {
    "replaceBuiltInOptions": false,
    "options": [
      {"model": "us.anthropic.claude-opus-4-8", "label": "Opus (production)"},
      {"model": "old-model", "label": "old-model", "description": "Gone via pluxy"},
      {"model": "grok-5", "label": "Mine"}
    ]
  }
}
"#;
    let rows = json!([
        {"model": "grok-5", "label": "grok-5", "provider": "xAI"},
        {"model": "gemini-4-neon", "label": "Gemini 4 Neon", "provider": "Gemini"},
    ]);
    let out = apply(Some(before.as_bytes()), &settings(&with_picker(rows))).unwrap();
    assert_eq!(
        picker_of(&out),
        json!({"replaceBuiltInOptions": false, "options": [
            {"model": "us.anthropic.claude-opus-4-8", "label": "Opus (production)"},
            {"model": "grok-5", "label": "Mine"},
            {"model": "gemini-4-neon", "label": "Gemini 4 Neon", "description": "Gemini via pluxy"},
        ]})
    );
}

#[test]
fn apply_removes_the_picker_it_made_when_the_pool_has_no_other_models() {
    let rows = json!([{"model": "grok-5", "label": "grok-5", "provider": "xAI"}]);
    let first = apply(Some(ORIGINAL.as_bytes()), &settings(&with_picker(rows))).unwrap();
    let again = apply(Some(&first), &settings(&with_picker(json!([])))).unwrap();
    assert_eq!(picker_of(&again), Value::Null);
}

#[test]
fn apply_leaves_the_picker_alone_without_rows_or_when_it_cannot_read_it() {
    let before = r#"{"modelPicker": {"options": [{"model": "x", "description": "a via pluxy"}]}}"#;
    let out = apply(Some(before.as_bytes()), &settings(&input())).unwrap();
    assert_eq!(picker_of(&out)["options"][0]["model"], "x");
    let odd = r#"{"modelPicker": "not an object"}"#;
    let rows = json!([{"model": "grok-5", "label": "grok-5", "provider": "xAI"}]);
    let out = apply(Some(odd.as_bytes()), &settings(&with_picker(rows))).unwrap();
    assert_eq!(picker_of(&out), json!("not an object"));
}

#[test]
fn picker_rows_are_checked() {
    for rows in [
        json!("grok-5"),
        json!([{"model": "", "label": "x", "provider": "xAI"}]),
        json!([{"model": "grok-5", "label": "", "provider": "xAI"}]),
        json!([{"model": "grok-5", "label": "x\n", "provider": "xAI"}]),
        json!([{"model": "grok-5", "label": "x"}]),
    ] {
        assert!(Settings::from_input(&with_picker(rows), "the-key").is_err());
    }
}

#[test]
fn disconnect_takes_the_picker_back_out() {
    let rows = json!([{"model": "grok-5", "label": "grok-5", "provider": "xAI"}]);
    let applied = apply(Some(ORIGINAL.as_bytes()), &settings(&with_picker(rows))).unwrap();
    let back = Checked
        .merge(0, Some(ORIGINAL.as_bytes()), Some(&applied), Some(&applied))
        .unwrap()
        .unwrap();
    assert_eq!(String::from_utf8(back).unwrap(), ORIGINAL);
}
