use crate::catalog::{apply, import, parse, read_back, Model};
use serde_json::{json, Value};

fn template(slug: &str) -> Value {
    let all: Value =
        serde_json::from_str(include_str!("../../../extensions/codex/client_models.json")).unwrap();
    all["models"]
        .as_array()
        .unwrap()
        .iter()
        .find(|m| m["slug"] == slug)
        .unwrap()
        .clone()
}

fn model(slug: &str) -> Model {
    Model {
        slug: slug.into(),
        upstream: None,
        non_codex: false,
        display_name: "Sol through pluxy".into(),
        description: "".into(),
        context_window: Some(400000),
        max_context_window: Some(500000),
        percent: Some(90),
        compact: None,
        reasoning: vec!["low".into(), "medium".into(), "none".into()],
        default_reasoning: "medium".into(),
        modalities: vec!["text".into()],
        visible: true,
        tool_search: false,
        system_prompt: None,
        entry: None,
    }
}

#[test]
fn a_new_model_is_made_from_its_template_with_the_forms_settings() {
    let mut m = model("pluxy-sol");
    m.upstream = Some("gpt-6.1-sol".into());
    let out: Value = serde_json::from_slice(&apply(None, &[m], "gpt-6-luna").unwrap()).unwrap();
    let e = &out["models"][0];
    let t = template("gpt-6.1-sol");
    for (k, v) in t.as_object().unwrap() {
        assert!(
            e.get(k).is_some() || v.is_null() || k == "base_instructions",
            "{k}: {v}"
        );
    }
    assert!(t.get("effective_context_window_percent").is_none());
    assert_eq!(e["slug"], "pluxy-sol");
    assert_eq!(e["display_name"], "Sol through pluxy");
    assert_eq!(e["description"], Value::Null);
    assert_eq!(e["context_window"], 400000);
    assert_eq!(e["max_context_window"], 500000);
    assert_eq!(e["effective_context_window_percent"], 90);
    assert_eq!(e["priority"], 0);
    assert_eq!(e["visibility"], "list");
    assert_eq!(e["input_modalities"], json!(["text"]));
    assert_eq!(e["auto_review_model_override"], "gpt-6-luna");
    assert_eq!(
        e["supported_reasoning_levels"][0],
        t["supported_reasoning_levels"][0]
    );
    assert_eq!(
        e["supported_reasoning_levels"][2],
        json!({"effort": "none", "description": "No reasoning"})
    );
    for k in [
        "model_messages",
        "multi_agent_version",
        "use_responses_lite",
        "shell_type",
        "truncation_policy",
        "tool_mode",
        "experimental_supported_tools",
        "apply_patch_tool_type",
    ] {
        assert_eq!(e[k], t[k], "{k}");
    }
    assert!(e.get("base_instructions").is_none());
}

#[test]
fn a_model_of_another_provider_gets_the_cores_non_codex_values() {
    let mut m = model("claude-via-sol");
    m.upstream = Some("gpt-6.1-sol".into());
    m.non_codex = true;
    let out: Value = serde_json::from_slice(&apply(None, &[m], "").unwrap()).unwrap();
    let e = &out["models"][0];
    assert_eq!(e["apply_patch_tool_type"], "freeform");
    assert_eq!(e["tool_mode"], "direct");
    assert_eq!(e["supports_search_tool"], false);
    assert_eq!(e["supports_image_detail_original"], false);
    assert!(e.get("auto_review_model_override").is_none());
}

#[test]
fn an_existing_entry_keeps_its_unknown_fields_and_the_file_its_other_keys() {
    let before = r#"{
  "note": "mine",
  "models": [
    {
      "slug": "own",
      "display_name": "Own",
      "future_field": [1, 2.50],
      "base_instructions": "Be brief.",
      "supported_reasoning_levels": [{"effort": "low", "description": "my low"}],
      "auto_review_model_override": "old"
    },
    {"slug": "dropped", "display_name": "Dropped", "base_instructions": "x"}
  ]
}
"#;
    let mut m = model("own");
    m.reasoning = vec!["low".into()];
    m.default_reasoning = "".into();
    m.visible = false;
    m.description = "described".into();
    m.max_context_window = None;
    let out = String::from_utf8(apply(Some(before.as_bytes()), &[m], "").unwrap()).unwrap();
    assert_eq!(
        out,
        r#"{
  "note": "mine",
  "models": [
    {
      "slug": "own",
      "display_name": "Sol through pluxy",
      "future_field": [
        1,
        2.50
      ],
      "base_instructions": "Be brief.",
      "supported_reasoning_levels": [
        {
          "effort": "low",
          "description": "my low"
        }
      ],
      "description": "described",
      "context_window": 400000,
      "effective_context_window_percent": 90,
      "input_modalities": [
        "text"
      ],
      "visibility": "hide",
      "supports_search_tool": false,
      "priority": 0
    }
  ]
}
"#
    );
}

#[test]
fn a_new_system_prompt_replaces_the_legacy_one() {
    let before =
        r#"{"models": [{"slug": "own", "display_name": "Own", "base_instructions": "old"}]}"#;
    let mut m = model("own");
    m.system_prompt = Some("new prompt".into());
    let out: Value =
        serde_json::from_slice(&apply(Some(before.as_bytes()), &[m], "").unwrap()).unwrap();
    assert_eq!(
        out["models"][0]["model_messages"],
        json!({"instructions_template": "new prompt"})
    );
    assert!(out["models"][0].get("base_instructions").is_none());
}

#[test]
fn refusals() {
    for (bytes, says) in [
        ("[]", "not a JSON object"),
        ("{\"model\": []}", "no models list"),
        ("{\"models\": [{\"name\": \"x\"}]}", "no slug"),
        ("{models}", "not JSON"),
    ] {
        let e = parse(Some(bytes.as_bytes())).unwrap_err();
        assert!(e.message.contains(says), "{bytes}: {}", e.message);
    }
    let before = r#"{"models": [{"slug": "own", "display_name": "Own"}]}"#;
    let e = apply(Some(before.as_bytes()), &[model("own")], "").unwrap_err();
    assert!(e.message.contains("no system prompt"), "{}", e.message);
}

#[test]
fn a_catalog_over_the_file_limit_is_refused() {
    let many: Vec<Model> = (0..80)
        .map(|i| {
            let mut m = model(&format!("m{i}"));
            m.upstream = Some("gpt-6.1-sol".into());
            m
        })
        .collect();
    let e = apply(None, &many, "").unwrap_err();
    assert!(e.message.contains("list fewer models"), "{}", e.message);
    assert!(apply(None, &many[..30], "").is_ok());
}

#[test]
fn import_lists_every_served_model() {
    let v = import(&json!([
        {"slug": "gpt-6-luna", "upstream": "gpt-6-luna"},
        {"slug": "alias", "upstream": "gpt-6.1-sol", "display_name": "Alias", "non_codex": true},
        {"slug": "claude-x", "upstream": "claude-x"},
    ]))
    .unwrap();
    assert_eq!(v["missing"], json!([]));
    let models = v["models"].as_array().unwrap();
    assert_eq!(models.len(), 3);
    let t = template("gpt-6-luna");
    assert_eq!(models[0]["slug"], "gpt-6-luna");
    assert_eq!(models[0]["display_name"], t["display_name"]);
    assert_eq!(models[0]["context_window"], t["context_window"]);
    assert_eq!(models[0]["upstream"], "gpt-6-luna");
    assert!(models[0]["system_prompt_chars"].as_u64().unwrap() > 1000);
    assert_eq!(models[1]["display_name"], "Alias");
    assert_eq!(models[1]["non_codex"], true);
    assert_eq!(models[1]["tool_search"], false);
}

#[test]
fn read_back_shows_editable_settings_and_the_approval_model_never_a_prompt() {
    let mut m = model("pluxy-sol");
    m.upstream = Some("gpt-6.1-sol".into());
    let bytes = apply(None, &[m], "gpt-6-luna").unwrap();
    let v = read_back(Some(&bytes)).unwrap();
    assert_eq!(v["approval_model"], "gpt-6-luna");
    let r = &v["models"][0];
    assert_eq!(r["slug"], "pluxy-sol");
    assert_eq!(r["reasoning"], json!(["low", "medium", "none"]));
    assert_eq!(r["default_reasoning"], "medium");
    assert_eq!(r["visible"], true);
    assert!(!v.to_string().contains("instructions"));
    assert_eq!(
        read_back(None).unwrap(),
        json!({"models": [], "approval_model": ""})
    );
}

#[test]
fn model_input_is_checked() {
    let ok = json!({"slug": "a", "display_name": "A", "description": "", "context_window": 100,
        "max_context_window": 200, "effective_context_window_percent": 90,
        "auto_compact_token_limit": 50, "reasoning": ["low"], "default_reasoning": "low",
        "input_modalities": ["text"], "visible": true, "tool_search": true});
    assert!(Model::from_input(&ok).is_ok());
    for (k, v) in [
        ("max_context_window", json!(50)),
        ("effective_context_window_percent", json!(101)),
        ("auto_compact_token_limit", json!(500)),
        ("default_reasoning", json!("high")),
        ("input_modalities", json!([])),
        ("reasoning", json!(["low", "low"])),
        ("display_name", json!("")),
        ("context_window", json!(0)),
    ] {
        let mut bad = ok.clone();
        bad[k] = v;
        assert!(Model::from_input(&bad).is_err(), "{k}");
    }
}

#[test]
fn a_model_of_another_provider_with_no_template_gets_a_generic_entry_from_what_core_knows() {
    let v = import(&json!([{
        "slug": "claude-opus-5-5", "upstream": "claude-opus-5-5", "display_name": "Claude Opus 5.5",
        "non_codex": true, "description": "Anthropic's model", "context_window": 500000,
        "reasoning": ["low", "high"], "input_modalities": ["text", "image"],
    }]))
    .unwrap();
    assert_eq!(v["missing"], json!([]));
    let m = &v["models"][0];
    assert_eq!(m["display_name"], "Claude Opus 5.5");
    assert_eq!(m["context_window"], 500000);
    assert_eq!(m["reasoning"], json!(["low", "high"]));
    assert_eq!(m["default_reasoning"], "low");
    assert_eq!(m["input_modalities"], json!(["text", "image"]));
    assert_eq!(m["non_codex"], true);
    assert!(m["system_prompt_chars"].as_u64().unwrap() > 50);

    let listed = Model::from_input(m).unwrap();
    let bytes = apply(None, &[listed], "").unwrap();
    let file: Value = serde_json::from_slice(&bytes).unwrap();
    let e = &file["models"][0];
    assert_eq!(e["slug"], "claude-opus-5-5");
    assert_eq!(e["tool_mode"], "direct");
    assert_eq!(e["shell_type"], "shell_command");
    assert_eq!(e["supported_reasoning_levels"][1]["effort"], "high");
    assert_eq!(e["apply_patch_tool_type"], "freeform");
    assert!(e["model_messages"]["instructions_template"]
        .as_str()
        .unwrap()
        .contains("Codex"));
}

#[test]
fn a_promptless_account_entry_uses_the_same_fallback_on_import_and_apply() {
    for upstream in ["gpt-6.1-sol", "gpt-9-nova"] {
        let entry = json!({"slug": upstream, "display_name": "Incomplete"});
        let found = import(&json!([{
            "slug": "alias", "upstream": upstream, "entry": entry, "context_window": 750000,
        }]))
        .unwrap();
        let mut listed = found["models"][0].clone();
        listed["entry"] = entry;
        let model = Model::from_input(&listed).unwrap();
        let bytes = apply(None, std::slice::from_ref(&model), "").unwrap();
        let file: Value = serde_json::from_slice(&bytes).unwrap();
        let row = &file["models"][0];
        let prompt = row["model_messages"]["instructions_template"]
            .as_str()
            .unwrap();
        assert!(!prompt.is_empty());
        assert_eq!(listed["system_prompt_chars"], prompt.chars().count());
        if upstream == "gpt-6.1-sol" {
            assert_eq!(row["model_messages"], template(upstream)["model_messages"]);
        } else {
            assert_eq!(row["context_window"], 750000);
        }

        let before = br#"{"models":[{"slug":"alias","base_instructions":"Mine.","extra":true}]}"#;
        let updated = apply(Some(before), &[model], "").unwrap();
        let saved: Value = serde_json::from_slice(&updated).unwrap();
        assert_eq!(saved["models"][0]["base_instructions"], "Mine.");
        assert_eq!(saved["models"][0]["extra"], true);
    }
}

#[test]
fn an_accounts_own_entry_is_used_whole_and_read_back_as_unedited() {
    let entry = json!({
        "slug": "gpt-9-nova", "display_name": "GPT-9 Nova", "description": "Newest",
        "context_window": 900000, "max_context_window": 1000000, "priority": 7,
        "visibility": "list", "input_modalities": ["text", "image"],
        "supported_reasoning_levels": [{"effort": "high", "description": "theirs"}, {"effort": "persistent", "description": "new"}],
        "default_reasoning_level": "high", "supports_search_tool": true,
        "multi_agent_version": "v2", "use_responses_lite": true, "from_the_future": {"a": 1},
        "base_instructions": "the same again",
        "model_messages": {"instructions_template": "You are Nova.", "persistent_instructions": "more"},
        "upgrade": {"model": "gpt-10"},
    });
    let found = import(&json!([{"slug": "gpt-9-nova", "entry": entry}])).unwrap();
    let mut listed = found["models"][0].clone();
    assert_eq!(listed["context_window"], 900000);
    listed["entry"] = entry.clone();
    let write = |before: Option<&[u8]>, v: &Value| {
        apply(before, &[Model::from_input(v).unwrap()], "").unwrap()
    };
    let bytes = write(None, &listed);
    let file: Value = serde_json::from_slice(&bytes).unwrap();
    let mut want = entry.clone();
    want.as_object_mut()
        .unwrap()
        .shift_remove("base_instructions");
    want["priority"] = json!(0);
    want["upgrade"] = Value::Null;
    want["pluxy_edited"] = json!([]);
    assert_eq!(file["models"][0], want);
    let read = read_back(Some(&bytes)).unwrap();
    assert_eq!(read["models"][0]["edited"], json!([]));

    let mut form = read["models"][0].clone();
    form["context_window"] = json!(500000);
    form["system_prompt"] = json!("Mine.");
    let bytes = write(Some(&bytes), &form);
    let read = read_back(Some(&bytes)).unwrap();
    assert_eq!(
        read["models"][0]["edited"],
        json!(["context_window", "system_prompt"])
    );

    let mut newer = entry.clone();
    newer["multi_agent_version"] = json!("v3");
    newer["model_messages"]["instructions_template"] = json!("You are the newer Nova.");
    listed["entry"] = newer;
    listed["context_window"] = json!(500000);
    let bytes = write(Some(&bytes), &listed);
    let file: Value = serde_json::from_slice(&bytes).unwrap();
    let e = &file["models"][0];
    assert_eq!(e["multi_agent_version"], "v3");
    assert_eq!(e["context_window"], 500000);
    assert_eq!(e["model_messages"]["instructions_template"], "Mine.");
    assert_eq!(
        e["pluxy_edited"],
        json!(["context_window", "system_prompt"])
    );
}

#[test]
fn a_catalog_from_before_edits_were_marked_shows_only_real_edits() {
    let first: Value = serde_json::from_str(include_str!("first_catalog.json")).unwrap();
    let row = &first[0];
    let efforts: Vec<Value> = row["reasoning"]
        .as_array()
        .unwrap()
        .iter()
        .map(|r| json!({"effort": r, "description": ""}))
        .collect();
    let mut file = json!({"models": [{
        "slug": row["slug"], "display_name": row["display_name"], "description": row["description"],
        "context_window": row["context_window"], "max_context_window": row["max_context_window"],
        "supported_reasoning_levels": efforts, "default_reasoning_level": row["default_reasoning"],
        "input_modalities": row["input_modalities"], "visibility": "list",
        "supports_search_tool": row["tool_search"],
        "model_messages": {"instructions_template": "x".repeat(row["system_prompt_chars"].as_u64().unwrap() as usize)},
    }]});
    let edited = |file: &Value| {
        read_back(Some(file.to_string().as_bytes())).unwrap()["models"][0]["edited"].clone()
    };
    assert_eq!(edited(&file), json!([]));
    file["models"][0]["context_window"] = json!(100000);
    assert_eq!(edited(&file), json!(["context_window"]));
}
