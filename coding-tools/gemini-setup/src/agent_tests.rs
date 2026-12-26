use super::{add_server, apply, clear, files, policy};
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

const SETTINGS: &str = "{\n  // my settings\n  \"security\": {\n    \"auth\": {\n      \"selectedType\": \"gemini-api-key\"\n    }\n  },\n  \"tools\": {\n    \"allowed\": [\n      \"run_shell_command(git)\"\n    ]\n  },\n  \"mcpServers\": {\n    \"docs\": {\n      \"command\": \"/bin/docs\"\n    }\n  }\n}\n";

fn tmp(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!(
        "gemini-agent-test-{name}-{}-{:?}",
        std::process::id(),
        std::thread::current().id()
    ));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    d
}

fn home(name: &str) -> (PathBuf, PathBuf) {
    let home = tmp(name);
    std::fs::create_dir_all(home.join(".gemini")).unwrap();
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

fn shown(p: &Path) -> PathBuf {
    pluxy_files::canonicalize(p.parent().unwrap())
        .unwrap()
        .join(p.file_name().unwrap())
}

#[test]
fn the_server_has_the_command_and_the_policy_allows_only_the_listed_tools() {
    let a = AgentTools::from_input(&input()).unwrap();
    let out = add_server(Some(SETTINGS.as_bytes()), &a).unwrap();
    let text = String::from_utf8(out.clone()).unwrap();
    assert!(text.contains("// my settings"), "{text}");
    let v = crate::settings::parse(Some(&out)).unwrap().value;
    assert_eq!(
        v["mcpServers"]["pluxy"],
        json!({"command": PROGRAM, "args": ["mcp", "--config", "/home/a/.config/pluxy/config.json"]})
    );
    assert_eq!(v["mcpServers"]["docs"], json!({"command": "/bin/docs"}));
    assert_eq!(v["tools"]["allowed"], json!(["run_shell_command(git)"]));
    assert!(v["mcpServers"]["pluxy"].get("trust").is_none());
    assert_eq!(add_server(Some(&out), &a).unwrap(), out);
    for bad in ["{\"mcpServers\": 1}", "[]"] {
        let e = add_server(Some(bad.as_bytes()), &a).unwrap_err();
        assert_eq!(e.code, "invalid_request", "{bad}");
    }
    assert_eq!(
        String::from_utf8(policy(&a)).unwrap(),
        "[[rule]]\nmcpName = \"pluxy\"\ntoolName = \"status\"\ndecision = \"allow\"\npriority = 100\n\n[[rule]]\nmcpName = \"pluxy\"\ntoolName = \"quota\"\ndecision = \"allow\"\npriority = 100\n"
    );
}

#[test]
fn clear_puts_the_files_back_byte_for_byte_or_keeps_the_edits_made_since() {
    let (home, data) = home("roundtrip");
    let settings = home.join(".gemini/settings.json");
    let policies = home.join(".gemini/policies");
    let rules = policies.join("pluxy-agent-tools.toml");
    std::fs::write(&settings, SETTINGS).unwrap();
    let vault = Mem::default();
    let out = apply(&vault, data.clone(), &input(), &var(&home)).unwrap();
    assert_eq!(out["outcome"], "applied", "{out}");
    assert_eq!(out["targets"], json!([shown(&settings), shown(&rules)]));
    assert!(read(&rules).unwrap().contains("toolName = \"quota\""));
    let out = clear(&vault, data.clone(), &var(&home)).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    assert_eq!(read(&settings).as_deref(), Some(SETTINGS));
    assert!(!policies.exists());

    apply(&vault, data.clone(), &input(), &var(&home)).unwrap();
    let edited = read(&settings)
        .unwrap()
        .replace("\"/bin/docs\"", "\"/bin/docs2\"");
    std::fs::write(&settings, &edited).unwrap();
    let mine = format!("{}\n# mine\n", read(&rules).unwrap());
    std::fs::write(&rules, &mine).unwrap();
    clear(&vault, data.clone(), &var(&home)).unwrap();
    let now = read(&settings).unwrap();
    assert!(!now.contains("pluxy"), "{now}");
    assert!(
        now.contains("/bin/docs2")
            && now.contains("run_shell_command(git)")
            && now.contains("// my settings"),
        "{now}"
    );
    assert_eq!(read(&rules).as_deref(), Some(mine.as_str()));
    let out = clear(&vault, data, &var(&home)).unwrap();
    assert_eq!(out["outcome"], "unchanged", "{out}");
}

#[test]
fn clear_with_the_policies_folder_gone_puts_the_settings_back_and_leaves_no_folder() {
    let (home, data) = home("policies-gone");
    let settings = home.join(".gemini/settings.json");
    let policies = home.join(".gemini/policies");
    std::fs::write(&settings, SETTINGS).unwrap();
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), &var(&home)).unwrap();
    std::fs::remove_dir_all(&policies).unwrap();
    let out = clear(&vault, data, &var(&home)).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    assert_eq!(read(&settings).as_deref(), Some(SETTINGS));
    assert!(!policies.exists());
}

#[test]
fn files_apply_made_go_again_and_the_folder_must_exist() {
    let (home, data) = home("made");
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), &var(&home)).unwrap();
    let settings = home.join(".gemini/settings.json");
    assert!(read(&settings).unwrap().contains("\"mcpServers\""));
    clear(&vault, data, &var(&home)).unwrap();
    assert_eq!(read(&settings), None);
    assert!(!home.join(".gemini/policies").exists());

    let e = files(&var(&tmp("nowhere"))).unwrap_err();
    assert!(
        e.message.contains("connect Gemini CLI first"),
        "{}",
        e.message
    );
}
