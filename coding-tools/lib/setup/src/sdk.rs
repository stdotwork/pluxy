use serde_json::{json, Map, Value};

const ANTHROPIC: &str = "@ai-sdk/anthropic";
const OPENAI: &str = "@ai-sdk/openai";

fn native_sdk(id: &str) -> Option<&'static str> {
    let id = id.to_lowercase();
    let name = id.rsplit('/').next().unwrap_or(&id);
    if name.contains("claude-") {
        Some(ANTHROPIC)
    } else if name.starts_with("gpt-") && !name.starts_with("gpt-oss") {
        Some(OPENAI)
    } else {
        None
    }
}

fn chat_variant(effort: &str) -> Value {
    json!({"reasoningEffort": effort})
}

fn responses_variant(effort: &str) -> Value {
    json!({
        "reasoningEffort": effort,
        "reasoningSummary": "auto",
        "include": ["reasoning.encrypted_content"],
    })
}

fn object(entry: &Map<String, Value>, field: &str) -> Map<String, Value> {
    entry
        .get(field)
        .and_then(Value::as_object)
        .cloned()
        .unwrap_or_default()
}

pub fn set_model_sdk(entry: &mut Map<String, Value>, id: &str, efforts: &[String]) {
    let mut provider = object(entry, "provider");
    if !provider.contains_key("npm") {
        if let Some(npm) = native_sdk(id) {
            provider.insert("npm".into(), json!(npm));
            entry.insert("provider".into(), Value::Object(provider.clone()));
        }
    }
    let sdk = provider.get("npm").and_then(Value::as_str);
    let mut variants = object(entry, "variants");
    if sdk == Some(ANTHROPIC) {
        variants.retain(|effort, v| *v != chat_variant(effort));
    } else {
        for effort in efforts {
            let v = if sdk == Some(OPENAI) {
                responses_variant(effort)
            } else {
                chat_variant(effort)
            };
            variants.insert(effort.clone(), v);
        }
    }
    if variants.is_empty() {
        entry.shift_remove("variants");
    } else {
        entry.insert("variants".into(), Value::Object(variants));
    }
}
