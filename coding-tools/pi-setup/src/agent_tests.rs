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

const MCP: &str = "{\n    \"$schema\": \"https://pi.dev/schemas/mcp.schema.json\",\n    \"mcpServers\": {\n        \"docs\": {\n            \"url\": \"https://example.com/mcp\"\n        }\n    }\n}\n";

fn tmp(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!(
        "pi-agent-test-{name}-{}-{:?}",
        std::process::id(),
        std::thread::current().id()
    ));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    d
}

fn home(name: &str) -> (PathBuf, PathBuf) {
    let home = tmp(name);
    std::fs::create_dir_all(home.join(".pi/agent")).unwrap();
    (home, tmp(&format!("{name}-data")))
}

fn no_vars(_: &str) -> Option<OsString> {
    None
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
fn the_server_is_declared_to_the_model_and_the_other_servers_stay() {
    let a = AgentTools::from_input(&input()).unwrap();
    let out = String::from_utf8(add_server(Some(MCP.as_bytes()), &a).unwrap()).unwrap();
    let v: Value = serde_json::from_str(&out).unwrap();
    assert_eq!(
        v["mcpServers"]["pluxy"],
        json!({
            "command": PROGRAM,
            "args": ["mcp", "--config", "/home/a/.config/pluxy/config.json"],
            "exposure": "direct",
        })
    );
    assert_eq!(
        v["mcpServers"]["docs"],
        json!({"url": "https://example.com/mcp"})
    );
    assert!(out.starts_with("{\n    \"$schema\""), "{out}");

    let fresh = String::from_utf8(add_server(None, &a).unwrap()).unwrap();
    assert!(
        fresh.starts_with("{\n  \"mcpServers\": {\n    \"pluxy\""),
        "{fresh}"
    );

    for bad in ["{\"mcpServers\": []}", "[]", "{\"a\":"] {
        let e = add_server(Some(bad.as_bytes()), &a).unwrap_err();
        assert_eq!(e.code, "invalid_request", "{bad}");
    }
}

#[test]
fn clear_puts_mcp_json_back_byte_for_byte_or_keeps_the_edits_made_since() {
    let (home, data) = home("roundtrip");
    let mcp = home.join(".pi/agent/mcp.json");
    std::fs::write(&mcp, MCP).unwrap();
    let vault = Mem::default();
    let out = apply(&vault, data.clone(), &input(), &home, &no_vars).unwrap();
    assert_eq!(out["outcome"], "applied", "{out}");
    assert_eq!(out["targets"], json!([shown(&mcp)]));
    let out = clear(&vault, data.clone(), &home, &no_vars).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    assert_eq!(read(&mcp).as_deref(), Some(MCP));

    apply(&vault, data.clone(), &input(), &home, &no_vars).unwrap();
    let edited = read(&mcp)
        .unwrap()
        .replace("https://example.com/mcp", "https://example.com/v2");
    std::fs::write(&mcp, &edited).unwrap();
    clear(&vault, data.clone(), &home, &no_vars).unwrap();
    let now = read(&mcp).unwrap();
    assert!(!now.contains("pluxy"), "{now}");
    assert!(
        now.contains("https://example.com/v2") && now.contains("$schema"),
        "{now}"
    );
    let out = clear(&vault, data, &home, &no_vars).unwrap();
    assert_eq!(out["outcome"], "unchanged", "{out}");
}

#[test]
fn an_mcp_json_apply_made_goes_again_and_pi_agent_dir_moves_it() {
    let (home, data) = home("made");
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), &home, &no_vars).unwrap();
    let mcp = home.join(".pi/agent/mcp.json");
    assert!(read(&mcp).unwrap().contains("\"exposure\": \"direct\""));
    clear(&vault, data, &home, &no_vars).unwrap();
    assert_eq!(read(&mcp), None);

    let moved = tmp("moved-agent");
    let var = |k: &str| (k == "PI_CODING_AGENT_DIR").then(|| moved.as_os_str().to_owned());
    assert_eq!(file(&home, &var).unwrap(), moved.join("mcp.json"));
    let e = file(&tmp("nowhere"), &no_vars).unwrap_err();
    assert!(e.message.contains("connect Pi first"), "{}", e.message);
}
