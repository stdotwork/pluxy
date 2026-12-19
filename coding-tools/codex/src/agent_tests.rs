use super::{add_server, apply, clear, file};
use crate::main_tests::{tmp_named, Mem};
use pluxy_setup::{AgentTools, Base};
use serde_json::json;
use std::path::{Path, PathBuf};

const PROGRAM: &str = if cfg!(windows) {
    "C:/opt/pluxy/pluxy"
} else {
    "/opt/pluxy/pluxy"
};

const CONFIG: &str = "# my settings\nmodel = \"gpt-5\"\nopenai_base_url = \"http://127.0.0.1:8400/v1\"\n\n[mcp_servers.docs]\ncommand = \"/bin/docs\" # keep\nargs = []\n";

fn home(name: &str) -> (PathBuf, PathBuf) {
    let home = tmp_named(&format!("-agent-{name}"));
    std::fs::create_dir_all(home.join(".codex")).unwrap();
    (home, tmp_named(&format!("-agent-{name}-data")))
}

fn base(home: &Path) -> Base {
    Base {
        home: Some(home.into()),
        folder: None,
    }
}

fn input() -> serde_json::Value {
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
fn the_server_table_has_the_command_and_approves_only_the_listed_tools() {
    let a = AgentTools::from_input(&input()).unwrap();
    let out = String::from_utf8(add_server(Some(CONFIG.as_bytes()), &a).unwrap()).unwrap();
    assert!(out.starts_with(CONFIG), "{out}");
    assert_eq!(
        &out[CONFIG.len()..],
        format!("\n[mcp_servers.pluxy]\ncommand = \"{PROGRAM}\"\nargs = [\"mcp\", \"--config\", \"/home/a/.config/pluxy/config.json\"]\ndefault_tools_approval_mode = \"prompt\"\n\n[mcp_servers.pluxy.tools.status]\napproval_mode = \"approve\"\n\n[mcp_servers.pluxy.tools.quota]\napproval_mode = \"approve\"\n")
    );
    let mine = "[mcp_servers.pluxy]\ncommand = \"/mine\"\nenv = { A = \"1\" }\n";
    let out = String::from_utf8(add_server(Some(mine.as_bytes()), &a).unwrap()).unwrap();
    assert!(!out.contains("/mine") && !out.contains("env"), "{out}");
    let e = add_server(Some(b"mcp_servers = 1\n"), &a).unwrap_err();
    assert_eq!(e.code, "invalid_request");
}

#[test]
fn clear_puts_config_toml_back_byte_for_byte_or_keeps_the_edits_made_since() {
    let (home, data) = home("roundtrip");
    let config = home.join(".codex/config.toml");
    std::fs::write(&config, CONFIG).unwrap();
    let vault = Mem::default();
    let out = apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    assert_eq!(out["outcome"], "applied", "{out}");
    assert_eq!(out["targets"], json!([shown(&config)]));
    let out = clear(&vault, data.clone(), base(&home)).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    assert_eq!(read(&config).as_deref(), Some(CONFIG));

    apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    let edited = read(&config).unwrap().replace("gpt-5", "gpt-5.5")
        + "\n[mcp_servers.more]\ncommand = \"/bin/more\"\n";
    std::fs::write(&config, &edited).unwrap();
    clear(&vault, data.clone(), base(&home)).unwrap();
    let now = read(&config).unwrap();
    assert!(!now.contains("pluxy") && !now.contains("approve"), "{now}");
    assert!(
        now.contains("gpt-5.5")
            && now.contains("[mcp_servers.more]")
            && now.contains("/bin/docs\" # keep"),
        "{now}"
    );
    let out = clear(&vault, data, base(&home)).unwrap();
    assert_eq!(out["outcome"], "unchanged", "{out}");
}

#[test]
fn a_config_toml_apply_made_goes_again_and_codex_home_moves_it() {
    let (home, data) = home("made");
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    let config = home.join(".codex/config.toml");
    assert!(read(&config).unwrap().contains("[mcp_servers.pluxy]"));
    clear(&vault, data, base(&home)).unwrap();
    assert_eq!(read(&config), None);

    let dir = home.join("elsewhere");
    std::fs::create_dir(&dir).unwrap();
    let moved = Base {
        home: Some(home.clone().into()),
        folder: Some(dir.clone().into()),
    };
    assert_eq!(file(&moved).unwrap(), dir.join("config.toml"));
    let e = file(&base(&home.join("nowhere"))).unwrap_err();
    assert!(e.message.contains("connect Codex first"), "{}", e.message);
}
