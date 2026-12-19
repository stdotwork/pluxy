use super::{add_server, apply, clear, file};
use pluxy_setup::test_vault::Mem;
use pluxy_setup::AgentTools;
use serde_json::{json, Value};
use std::ffi::OsString;
use std::path::{Path, PathBuf};

const PROGRAM: &str = if cfg!(windows) {
    "C:/opt/pluxy/pluxy"
} else {
    "/opt/pluxy/pluxy"
};

const CONFIG: &str = "{\n  // my config\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"model\": \"pluxy/gpt-5\",\n  \"permission\": {\n    \"bash\": \"ask\"\n  }\n}\n";

fn tmp(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!(
        "opencode-agent-test-{name}-{}-{:?}",
        std::process::id(),
        std::thread::current().id()
    ));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    d
}

fn home(name: &str) -> (PathBuf, PathBuf) {
    let home = tmp(name);
    std::fs::create_dir_all(home.join(".config/opencode")).unwrap();
    (home, tmp(&format!("{name}-data")))
}

fn var(home: &Path) -> impl Fn(&str) -> Option<OsString> {
    let home = home.as_os_str().to_owned();
    move |k| (k == "HOME").then(|| home.clone())
}

fn input() -> Value {
    json!({
        "server": "pluxy",
        "command": PROGRAM,
        "args": ["mcp", "--config", "/home/a/.config/pluxy/config.json"],
        "allow": ["status", "quota"],
    })
}

fn read(p: &Path) -> Option<String> {
    std::fs::read_to_string(p).ok()
}

fn added(before: &str) -> Value {
    let a = AgentTools::from_input(&input()).unwrap();
    let out = add_server(Some(before.as_bytes()), &a).unwrap();
    Value::Object(crate::config::parse(Some(&out)).unwrap().value)
}

fn shown(p: &Path) -> PathBuf {
    pluxy_files::canonicalize(p.parent().unwrap())
        .unwrap()
        .join(p.file_name().unwrap())
}

#[test]
fn the_server_goes_under_mcp_and_only_the_listed_tools_run_without_asking() {
    let out = added(CONFIG);
    assert_eq!(
        out["mcp"],
        json!({"pluxy": {
            "type": "local",
            "command": [PROGRAM, "mcp", "--config", "/home/a/.config/pluxy/config.json"],
            "enabled": true,
            "codemode": false,
        }})
    );
    let keys: Vec<&String> = out["permission"].as_object().unwrap().keys().collect();
    assert_eq!(keys, ["bash", "pluxy_*", "pluxy_status", "pluxy_quota"]);
    assert_eq!(out["permission"]["pluxy_*"], "ask");
    assert_eq!(out["permission"]["pluxy_quota"], "allow");
    let a = AgentTools::from_input(&input()).unwrap();
    let text = String::from_utf8(add_server(Some(CONFIG.as_bytes()), &a).unwrap()).unwrap();
    assert!(text.contains("// my config"), "{text}");
}

#[test]
fn a_file_in_opencode_2s_own_form_gets_the_entry_and_rules_in_that_form() {
    let before = json!({
        "mcp": {"servers": {"docs": {"type": "local", "command": ["/bin/docs"]}}},
        "permissions": [{"action": "bash", "resource": "*", "effect": "ask"}],
    })
    .to_string();
    let out = added(&before);
    assert_eq!(
        out["mcp"]["servers"]["pluxy"],
        json!({"type": "local", "command": [PROGRAM, "mcp", "--config", "/home/a/.config/pluxy/config.json"], "codemode": false})
    );
    assert!(out["mcp"].get("pluxy").is_none(), "{out}");
    assert_eq!(
        out["permissions"],
        json!([
            {"action": "bash", "resource": "*", "effect": "ask"},
            {"action": "pluxy_*", "resource": "*", "effect": "ask"},
            {"action": "pluxy_status", "resource": "*", "effect": "allow"},
            {"action": "pluxy_quota", "resource": "*", "effect": "allow"},
        ])
    );
    assert!(out.get("permission").is_none(), "{out}");

    let legacy_server_named_servers =
        json!({"mcp": {"servers": {"type": "remote", "url": "https://x"}}}).to_string();
    let out = added(&legacy_server_named_servers);
    assert!(out["mcp"]["pluxy"].is_object(), "{out}");
}

#[test]
fn a_permission_setting_that_is_one_word_is_left_alone() {
    for word in ["allow", "ask", "deny"] {
        let out = added(&json!({"permission": word}).to_string());
        assert_eq!(out["permission"], word);
        assert!(out["mcp"]["pluxy"].is_object());
    }
}

#[test]
fn rules_of_the_servers_own_that_are_already_there_move_after_the_wildcard() {
    let before = json!({"permission": {"pluxy_status": "deny", "bash": "ask", "pluxy_*": "allow"}})
        .to_string();
    let out = added(&before);
    let keys: Vec<&String> = out["permission"].as_object().unwrap().keys().collect();
    assert_eq!(keys, ["bash", "pluxy_*", "pluxy_status", "pluxy_quota"]);
    assert_eq!(out["permission"]["pluxy_status"], "allow");
    assert_eq!(out["permission"]["pluxy_*"], "ask");
}

#[test]
fn files_that_are_not_an_opencode_config_are_refused() {
    let a = AgentTools::from_input(&input()).unwrap();
    for bad in [
        "{\"mcp\": 1}",
        "{\"permission\": 1}",
        "[]",
        "{\"$schema\": \"https://x\"}",
    ] {
        let e = add_server(Some(bad.as_bytes()), &a).unwrap_err();
        assert_eq!(e.code, "invalid_request", "{bad}");
    }
}

#[test]
fn clear_puts_the_config_back_byte_for_byte_or_keeps_the_edits_made_since() {
    let (home, data) = home("roundtrip");
    let config = home.join(".config/opencode/opencode.json");
    std::fs::write(&config, CONFIG).unwrap();
    let vault = Mem::default();
    let out = apply(&vault, data.clone(), &input(), &var(&home)).unwrap();
    assert_eq!(out["outcome"], "applied", "{out}");
    assert_eq!(out["targets"], json!([shown(&config)]));
    assert!(read(&config).unwrap().contains("pluxy_status"));
    let out = clear(&vault, data.clone(), &var(&home)).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    assert_eq!(read(&config).as_deref(), Some(CONFIG));

    apply(&vault, data.clone(), &input(), &var(&home)).unwrap();
    let edited = read(&config)
        .unwrap()
        .replace(
            "\"bash\": \"ask\"",
            "\"bash\": \"deny\", \"pluxy_route\": \"deny\"",
        )
        .replace("pluxy/gpt-5", "pluxy/gpt-5.5");
    std::fs::write(&config, &edited).unwrap();
    clear(&vault, data.clone(), &var(&home)).unwrap();
    let now = read(&config).unwrap();
    assert!(
        !now.contains("\"mcp\"") && !now.contains("pluxy_status") && !now.contains("pluxy_*"),
        "{now}"
    );
    assert!(now.contains("\"pluxy_route\": \"deny\""), "{now}");
    assert!(
        now.contains("gpt-5.5")
            && now.contains("\"bash\": \"deny\"")
            && now.contains("// my config"),
        "{now}"
    );
    let out = clear(&vault, data, &var(&home)).unwrap();
    assert_eq!(out["outcome"], "unchanged", "{out}");
}

#[test]
fn a_config_apply_made_goes_again_and_the_folder_must_exist() {
    let (home, data) = home("made");
    let vault = Mem::default();
    let out = apply(&vault, data.clone(), &input(), &var(&home)).unwrap();
    assert_eq!(
        out["absent"],
        json!([shown(&home.join(".config/opencode/opencode.jsonc"))])
    );
    let config = home.join(".config/opencode/opencode.jsonc");
    assert!(read(&config).unwrap().contains("\"mcp\""));
    clear(&vault, data, &var(&home)).unwrap();
    assert_eq!(read(&config), None);

    let e = file(&var(&tmp("nowhere"))).unwrap_err();
    assert!(
        e.message.contains("connect OpenCode first"),
        "{}",
        e.message
    );
}
