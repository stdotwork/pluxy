use pluxy_program::Error;
use pluxy_secret::Secret;
use pluxy_setup::{check_base_url, check_key};
use pluxy_transactions::{json_leaves, sha256_of, Json, Merge};
use serde_json::{json, Map, Value};

pub const SCHEMAS: [&str; 2] = [
    "https://json.schemastore.org/claude-code-settings.json",
    "https://www.schemastore.org/claude-code-settings.json",
];
const UTF8_BOM: &[u8] = b"\xEF\xBB\xBF";

pub(crate) fn strip_bom(bytes: &[u8]) -> &[u8] {
    bytes.strip_prefix(UTF8_BOM).unwrap_or(bytes)
}

fn prepend_bom(bytes: Vec<u8>) -> Vec<u8> {
    let mut out = Vec::with_capacity(UTF8_BOM.len() + bytes.len());
    out.extend_from_slice(UTF8_BOM);
    out.extend_from_slice(&bytes);
    out
}

const MODEL_MAX: usize = 240;
pub const WINDOW_MIN: u64 = 100_000;
pub const WINDOW_MAX: u64 = 1_000_000;
const ONE_M: &str = "[1m]";

pub const ROLES: [&str; 4] = ["opus", "sonnet", "haiku", "fable"];

const PICKER_MARK: &str = " via pluxy";
const LABEL_MAX: usize = 200;
const PICKER_MAX: usize = 256;

#[derive(Clone, Debug, PartialEq)]
pub struct PickerRow {
    pub model: String,
    pub label: String,
    pub provider: String,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Role {
    pub model: String,
    pub one_m: bool,
}

impl Role {
    fn setting(&self) -> String {
        if self.one_m {
            format!("{}{ONE_M}", self.model)
        } else {
            self.model.clone()
        }
    }
}

#[derive(Debug)]
pub struct Settings {
    pub base_url: String,
    pub key: Secret,
    pub roles: [Role; 4],
    pub startup_model: String,
    pub subagent_model: String,
    pub max_context_tokens: u64,
    pub auto_compact_pct: u64,
    pub disable_auto_compact: bool,
    pub picker: Option<Vec<PickerRow>>,
}

pub fn split_one_m(model: &str) -> (String, bool) {
    let mut m = model.trim();
    let mut one_m = false;
    while let Some(rest) = m.strip_suffix(ONE_M).or_else(|| m.strip_suffix("[1M]")) {
        m = rest.trim_end();
        one_m = true;
    }
    (m.to_string(), one_m)
}

fn text<'a>(input: &'a Value, field: &str) -> Result<&'a str, Error> {
    input[field]
        .as_str()
        .ok_or_else(|| Error::invalid_request(format!("{field} is a string")))
}

fn model(input: &Value, field: &str, may_be_empty: bool) -> Result<String, Error> {
    let m = text(input, field)?.trim();
    if m.is_empty() && !may_be_empty {
        return Err(Error::invalid_request(format!("{field} names a model")));
    }
    if m.chars().count() > MODEL_MAX || m.chars().any(char::is_control) {
        return Err(Error::invalid_request(format!(
            "{field} is at most {MODEL_MAX} characters, with no control characters"
        )));
    }
    if !m.is_empty() && split_one_m(m).0.is_empty() {
        return Err(Error::invalid_request(format!(
            "{field} names a model, not only {ONE_M}"
        )));
    }
    Ok(m.to_string())
}

fn short_text(row: &Value, field: &str) -> Result<String, Error> {
    let raw = text(row, field)?;
    let t = raw.trim();
    if t.is_empty() || t.chars().count() > LABEL_MAX || raw.chars().any(char::is_control) {
        return Err(Error::invalid_request(format!(
            "picker {field} is 1 to {LABEL_MAX} characters, with no control characters"
        )));
    }
    Ok(t.to_string())
}

fn picker(input: &Value) -> Result<Option<Vec<PickerRow>>, Error> {
    let Some(rows) = input.get("picker") else {
        return Ok(None);
    };
    let rows = rows
        .as_array()
        .filter(|r| r.len() <= PICKER_MAX)
        .ok_or_else(|| {
            Error::invalid_request(format!("picker is a list of at most {PICKER_MAX} rows"))
        })?;
    rows.iter()
        .map(|row| {
            Ok(PickerRow {
                model: model(row, "model", false)?,
                label: short_text(row, "label")?,
                provider: short_text(row, "provider")?,
            })
        })
        .collect::<Result<Vec<_>, Error>>()
        .map(Some)
}

fn number(input: &Value, field: &str, min: u64, max: u64) -> Result<u64, Error> {
    input[field]
        .as_u64()
        .filter(|n| (min..=max).contains(n))
        .ok_or_else(|| {
            Error::invalid_request(format!("{field} is a whole number from {min} to {max}"))
        })
}

impl Settings {
    pub fn from_input(input: &Value, key: &str) -> Result<Settings, Error> {
        let base_url = text(input, "base_url")?;
        check_base_url(base_url)?;
        check_key(key)?;
        let role = |name: &str| -> Result<Role, Error> {
            let optional = name == "fable";
            if optional && input.get(name).is_none() {
                return Ok(Role::default());
            }
            let (m, suffixed) = split_one_m(&model(input, name, optional)?);
            let flag = input[format!("{name}_1m")].as_bool().unwrap_or(false);
            Ok(Role {
                one_m: !m.is_empty() && (flag || suffixed),
                model: m,
            })
        };
        Ok(Settings {
            base_url: base_url.to_string(),
            key: Secret::new(key),
            roles: [
                role("opus")?,
                role("sonnet")?,
                role("haiku")?,
                role("fable")?,
            ],
            startup_model: model(input, "startup_model", true)?,
            subagent_model: model(input, "subagent_model", true)?,
            max_context_tokens: number(input, "max_context_tokens", WINDOW_MIN, WINDOW_MAX)?,
            auto_compact_pct: number(input, "auto_compact_pct", 1, 100)?,
            disable_auto_compact: input["disable_auto_compact"].as_bool().unwrap_or(false),
            picker: picker(input)?,
        })
    }

    fn role(&self, i: usize) -> &Role {
        if i == 3 && self.roles[3].model.is_empty() {
            &self.roles[1]
        } else {
            &self.roles[i]
        }
    }
}

fn window_label(w: u64) -> String {
    if w.is_multiple_of(1_000_000) {
        format!("{}M", w / 1_000_000)
    } else if w.is_multiple_of(1_000) {
        format!("{}K", w / 1_000)
    } else {
        w.to_string()
    }
}

fn presentation(role: Option<&str>, r: &Role, window: u64) -> (String, String) {
    let name = match role {
        Some(label) => format!("{label} · {}", r.setting()),
        None => r.setting(),
    };
    let w = window_label(window);
    let description = if r.one_m {
        format!("1M enabled · Auto-compact window: {w}")
    } else {
        format!("Auto-compact window: {w}")
    };
    (name, description)
}

pub fn parse(bytes: Option<&[u8]>) -> Result<Map<String, Value>, Error> {
    let Some(bytes) = bytes
        .map(strip_bom)
        .filter(|b| !b.iter().all(u8::is_ascii_whitespace))
    else {
        return Ok(Map::new());
    };
    let Value::Object(root) = Json::parse(bytes)? else {
        return Err(Error::invalid_request(
            "these are not Claude Code settings: the file is not a JSON object",
        ));
    };
    match root.get("$schema") {
        None => {}
        Some(Value::String(s)) if SCHEMAS.contains(&s.as_str()) => {}
        Some(other) => {
            let known = SCHEMAS[0];
            return Err(Error::invalid_request(format!(
                "these are not Claude Code settings: the file names another schema ({other}), not {known}"
            )));
        }
    }
    match root.get("env") {
        None => {}
        Some(Value::Object(env))
            if env
                .values()
                .all(|v| v.is_string() || v.is_number() || v.is_boolean()) => {}
        Some(_) => {
            return Err(Error::invalid_request(
                "these are not Claude Code settings: env is not an object of strings, numbers and booleans",
            ))
        }
    }
    Ok(root)
}

pub fn apply(before: Option<&[u8]>, s: &Settings) -> Result<Vec<u8>, Error> {
    let has_bom = before.is_some_and(|b| b.starts_with(UTF8_BOM));
    let mut root = parse(before)?;
    {
        let env = root
            .entry("env")
            .or_insert_with(|| json!({}))
            .as_object_mut()
            .expect("parse checked env");
        env.shift_remove("ANTHROPIC_API_KEY");
        env.shift_remove("ANTHROPIC_MODEL");
        let mut set = |k: &str, v: String| {
            env.insert(k.to_string(), Value::String(v));
        };
        set("ANTHROPIC_BASE_URL", s.base_url.clone());
        set("ANTHROPIC_AUTH_TOKEN", s.key.expose().to_string());
        let upper = ["OPUS", "SONNET", "HAIKU", "FABLE"];
        for (i, u) in upper.iter().enumerate() {
            set(&format!("ANTHROPIC_DEFAULT_{u}_MODEL"), s.role(i).setting());
        }
        let labels = ["Opus", "Sonnet", "Haiku", "Fable"];
        for (i, u) in upper.iter().enumerate() {
            let (name, description) =
                presentation(Some(labels[i]), s.role(i), s.max_context_tokens);
            set(&format!("ANTHROPIC_DEFAULT_{u}_MODEL_NAME"), name);
            set(
                &format!("ANTHROPIC_DEFAULT_{u}_MODEL_DESCRIPTION"),
                description,
            );
        }
        let (name, description) = presentation(None, s.role(1), s.max_context_tokens);
        set("ANTHROPIC_CUSTOM_MODEL_OPTION", s.role(1).setting());
        set("ANTHROPIC_CUSTOM_MODEL_OPTION_NAME", name);
        set("ANTHROPIC_CUSTOM_MODEL_OPTION_DESCRIPTION", description);
        if s.subagent_model.is_empty() {
            env.shift_remove("CLAUDE_CODE_SUBAGENT_MODEL");
        } else {
            env.insert(
                "CLAUDE_CODE_SUBAGENT_MODEL".into(),
                Value::String(s.subagent_model.clone()),
            );
        }
        let window = s.max_context_tokens.to_string();
        for (k, v) in [
            (
                "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY",
                "1".to_string(),
            ),
            ("CLAUDE_CODE_AUTO_MODE_SERVER", "0".to_string()),
            ("CLAUDE_CODE_MAX_CONTEXT_TOKENS", window.clone()),
            ("CLAUDE_CODE_AUTO_COMPACT_WINDOW", window),
            (
                "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE",
                s.auto_compact_pct.to_string(),
            ),
            (
                "DISABLE_AUTO_COMPACT",
                if s.disable_auto_compact { "1" } else { "0" }.to_string(),
            ),
        ] {
            env.insert(k.to_string(), Value::String(v));
        }
    }
    if s.startup_model.is_empty() {
        root.shift_remove("model");
    } else {
        root.insert("model".into(), Value::String(s.startup_model.clone()));
    }
    if let Some(rows) = &s.picker {
        apply_picker(&mut root, rows);
    }
    root.insert("autoCompactWindow".into(), json!(s.max_context_tokens));
    root.insert("autoCompactEnabled".into(), json!(!s.disable_auto_compact));
    let out = Json::render_like(&Value::Object(root), before.map(strip_bom))?;
    if has_bom {
        Ok(prepend_bom(out))
    } else {
        Ok(out)
    }
}

fn pluxys_row(row: &Value) -> bool {
    row.get("description")
        .and_then(Value::as_str)
        .is_some_and(|d| d.ends_with(PICKER_MARK))
}

fn apply_picker(root: &mut Map<String, Value>, rows: &[PickerRow]) {
    let mut picker = match root.get("modelPicker") {
        None => Map::new(),
        Some(Value::Object(p)) => p.clone(),
        Some(_) => return,
    };
    let mut options = match picker.get("options") {
        None => Vec::new(),
        Some(Value::Array(o)) => o.clone(),
        Some(_) => return,
    };
    options.retain(|row| !pluxys_row(row));
    let listed: Vec<String> = options
        .iter()
        .filter_map(|row| row.get("model").and_then(Value::as_str).map(str::to_owned))
        .collect();
    for r in rows {
        if listed.contains(&r.model) {
            continue;
        }
        options.push(json!({
            "model": r.model,
            "label": r.label,
            "description": format!("{}{PICKER_MARK}", r.provider),
        }));
    }
    if options.is_empty() {
        picker.shift_remove("options");
    } else {
        picker.insert("options".into(), Value::Array(options));
    }
    if picker.is_empty() {
        root.shift_remove("modelPicker");
    } else {
        root.insert("modelPicker".into(), Value::Object(picker));
    }
}

pub fn read_back(bytes: Option<&[u8]>, base_url: Option<&str>) -> Result<Value, Error> {
    let root = parse(bytes)?;
    let empty = Map::new();
    let env = root.get("env").and_then(Value::as_object).unwrap_or(&empty);
    let var = |k: &str| {
        env.get(k)
            .map(|v| v.as_str().map_or_else(|| v.to_string(), str::to_owned))
    };
    let key_set = var("ANTHROPIC_AUTH_TOKEN").is_some_and(|k| !k.is_empty());
    let state = match var("ANTHROPIC_BASE_URL") {
        None => "not-configured",
        Some(b)
            if key_set
                && var("CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY").as_deref() == Some("1")
                && var("CLAUDE_CODE_AUTO_MODE_SERVER").as_deref() == Some("0")
                && base_url.is_none_or(|want| want == b) =>
        {
            "configured"
        }
        Some(_) => "needs-update",
    };
    let mut out = json!({
        "state": state,
        "base_url": var("ANTHROPIC_BASE_URL"),
        "key_set": key_set,
        "key_sha256": sha256_of(var("ANTHROPIC_AUTH_TOKEN").filter(|k| !k.is_empty()).as_deref().map(str::as_bytes)),
        "startup_model": root.get("model").and_then(Value::as_str),
        "subagent_model": var("CLAUDE_CODE_SUBAGENT_MODEL").unwrap_or_default(),
        "max_context_tokens": var("CLAUDE_CODE_AUTO_COMPACT_WINDOW")
            .and_then(|w| w.parse::<u64>().ok())
            .or_else(|| root.get("autoCompactWindow").and_then(Value::as_u64)),
        "auto_compact_pct": var("CLAUDE_AUTOCOMPACT_PCT_OVERRIDE").and_then(|p| p.parse::<u64>().ok()),
        "disable_auto_compact": var("DISABLE_AUTO_COMPACT").as_deref() == Some("1")
            || root.get("autoCompactEnabled") == Some(&Value::Bool(false)),
    });
    for (role, upper) in ROLES.iter().zip(["OPUS", "SONNET", "HAIKU", "FABLE"]) {
        let (m, one_m) =
            split_one_m(&var(&format!("ANTHROPIC_DEFAULT_{upper}_MODEL")).unwrap_or_default());
        out[*role] = json!(m);
        out[format!("{role}_1m")] = json!(one_m);
    }
    Ok(out)
}

fn without_claude_codes_1m_rewrite(
    applied: Option<&[u8]>,
    current: Option<&[u8]>,
) -> Result<Option<Vec<u8>>, Error> {
    let (Some(applied), Some(current)) = (applied, current) else {
        return Ok(None);
    };
    let Some(written) = Json::parse(applied)?
        .get("model")
        .and_then(Value::as_str)
        .map(str::to_owned)
    else {
        return Ok(None);
    };
    let mut now = Json::parse(current)?;
    if now.get("model").and_then(Value::as_str) != Some(&format!("{written}{ONE_M}")) {
        return Ok(None);
    }
    now["model"] = Value::String(written);
    Json::render_like(&now, Some(current)).map(Some)
}

pub struct Checked;

impl Merge for Checked {
    fn leaves(&self, _target: usize, bytes: &[u8]) -> Option<Vec<(Vec<String>, Value)>> {
        json_leaves(strip_bom(bytes))
    }

    fn merge(
        &self,
        target: usize,
        original: Option<&[u8]>,
        applied: Option<&[u8]>,
        current: Option<&[u8]>,
    ) -> Result<Option<Vec<u8>>, Error> {
        parse(current)?;
        if current == applied {
            return Ok(original.map(<[u8]>::to_vec));
        }
        let has_bom = current.is_some_and(|b| b.starts_with(UTF8_BOM));
        fn norm(b: Option<&[u8]>) -> Option<&[u8]> {
            b.map(|s| {
                let body = strip_bom(s);
                if body.iter().all(u8::is_ascii_whitespace) {
                    b"{}".as_slice()
                } else {
                    body
                }
            })
        }
        let own_rewrite_undone = without_claude_codes_1m_rewrite(norm(applied), norm(current))?;
        let current_body = own_rewrite_undone.as_deref().or(norm(current));
        let Some(merged) = Json.merge(target, norm(original), norm(applied), current_body)? else {
            return Ok(None);
        };
        if has_bom && !merged.starts_with(UTF8_BOM) {
            Ok(Some(prepend_bom(merged)))
        } else {
            Ok(Some(merged))
        }
    }
}
