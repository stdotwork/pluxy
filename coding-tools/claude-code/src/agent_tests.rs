use super::{apply, clear, files};
use crate::main_tests::{tmp_named, Mem};
use pluxy_setup::Base;
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

const PROGRAM: &str = if cfg!(windows) {
    "C:/opt/pluxy/pluxy"
} else {
    "/opt/pluxy/pluxy"
};

const SETTINGS: &str = "{\n    \"permissions\": {\n        \"allow\": [\n            \"Bash(ls)\"\n        ]\n    },\n    \"theme\": \"dark\"\n}\n";
const USER: &str = "{\n  \"numStartups\": 3,\n  \"mcpServers\": {\n    \"other\": {\n      \"type\": \"stdio\",\n      \"command\": \"/bin/other\",\n      \"args\": []\n    }\n  }\n}";

fn home(name: &str) -> (PathBuf, PathBuf) {
    let home = tmp_named(&format!("-agent-{name}"));
    std::fs::create_dir_all(home.join(".claude")).unwrap();
    (home, tmp_named(&format!("-agent-{name}-data")))
}

fn base(home: &Path) -> Base {
    Base {
        home: Some(home.into()),
        folder: None,
    }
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

fn json_of(p: &Path) -> Value {
    serde_json::from_str(&read(p).unwrap()).unwrap()
}

#[test]
fn apply_adds_the_server_and_allows_only_the_listed_tools_and_clear_puts_both_files_back() {
    let (home, data) = home("roundtrip");
    let (settings, user) = (
        home.join(".claude/settings.json"),
        home.join(".claude.json"),
    );
    std::fs::write(&settings, SETTINGS).unwrap();
    std::fs::write(&user, USER).unwrap();
    let vault = Mem::default();

    let out = apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    assert_eq!(out["outcome"], "applied", "{out}");
    assert_eq!(out["changed"].as_array().unwrap().len(), 2, "{out}");
    let s = json_of(&settings);
    assert_eq!(
        s["permissions"]["allow"],
        json!(["Bash(ls)", "mcp__pluxy__status", "mcp__pluxy__quota"])
    );
    assert_eq!(s["theme"], "dark");
    assert!(read(&settings).unwrap().contains("\n    \"theme\""));
    let u = json_of(&user);
    assert_eq!(
        u["mcpServers"]["pluxy"],
        json!({"type": "stdio", "command": PROGRAM, "args": ["mcp", "--config", "/home/a/.config/pluxy/config.json"]})
    );
    assert_eq!(u["mcpServers"]["other"]["command"], "/bin/other");
    assert_eq!(u["numStartups"], 3);

    let again = apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    assert_eq!(again["outcome"], "unchanged", "{again}");

    let out = clear(&vault, data.clone(), base(&home)).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    assert_eq!(read(&settings).as_deref(), Some(SETTINGS));
    assert_eq!(read(&user).as_deref(), Some(USER));
    let out = clear(&vault, data, base(&home)).unwrap();
    assert_eq!(out["outcome"], "unchanged", "{out}");
}

#[test]
fn clear_takes_out_only_what_apply_added_and_keeps_later_edits() {
    let (home, data) = home("edits");
    let (settings, user) = (
        home.join(".claude/settings.json"),
        home.join(".claude.json"),
    );
    std::fs::write(&settings, SETTINGS).unwrap();
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), base(&home)).unwrap();

    let mut s = json_of(&settings);
    s["permissions"]["allow"]
        .as_array_mut()
        .unwrap()
        .push(json!("Read"));
    std::fs::write(&settings, serde_json::to_string_pretty(&s).unwrap()).unwrap();
    let mut u = json_of(&user);
    u["numStartups"] = json!(1);
    std::fs::write(&user, serde_json::to_string_pretty(&u).unwrap()).unwrap();

    let out = clear(&vault, data, base(&home)).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    let s = json_of(&settings);
    assert_eq!(s["permissions"]["allow"], json!(["Bash(ls)", "Read"]));
    assert_eq!(json_of(&user), json!({"numStartups": 1}));
}

#[test]
fn a_user_file_apply_made_goes_again_and_a_server_of_the_same_name_comes_back() {
    let (home, data) = home("made");
    let user = home.join(".claude.json");
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    assert!(json_of(&home.join(".claude/settings.json"))["permissions"]["allow"].is_array());
    assert_eq!(json_of(&user)["mcpServers"]["pluxy"]["type"], "stdio");
    clear(&vault, data.clone(), base(&home)).unwrap();
    assert_eq!(read(&user), None);
    assert_eq!(read(&home.join(".claude/settings.json")), None);

    let mine = "{\"mcpServers\":{\"pluxy\":{\"command\":\"/mine\",\"args\":[]}}}";
    std::fs::write(&user, mine).unwrap();
    apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    assert_eq!(json_of(&user)["mcpServers"]["pluxy"]["command"], PROGRAM);
    clear(&vault, data, base(&home)).unwrap();
    assert_eq!(read(&user).as_deref(), Some(mine));
}

#[test]
fn clear_with_claude_codes_folder_gone_puts_the_user_file_back_and_leaves_no_folder() {
    let (home, data) = home("folder-gone");
    let (folder, user) = (home.join(".claude"), home.join(".claude.json"));
    std::fs::write(folder.join("settings.json"), SETTINGS).unwrap();
    std::fs::write(&user, USER).unwrap();
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    std::fs::remove_dir_all(&folder).unwrap();
    let out = clear(&vault, data.clone(), base(&home)).unwrap();
    assert_eq!(out["outcome"], "cleared", "{out}");
    assert_eq!(read(&user).as_deref(), Some(USER));
    assert!(!folder.exists());
    let out = clear(&vault, data, base(&home)).unwrap();
    assert_eq!(out["outcome"], "unchanged", "{out}");
    assert!(!folder.exists());
}

#[test]
fn the_user_file_is_where_claude_code_reads_it() {
    let (home, _) = home("where");
    let [settings, user] = files(&base(&home)).unwrap();
    assert_eq!(
        (settings, user),
        (
            home.join(".claude/settings.json"),
            home.join(".claude.json")
        )
    );
    let dir = home.join("cfg");
    std::fs::create_dir(&dir).unwrap();
    let moved = Base {
        home: Some(home.clone().into()),
        folder: Some(dir.clone().into()),
    };
    assert_eq!(
        files(&moved).unwrap(),
        [dir.join("settings.json"), dir.join(".claude.json")]
    );
    std::fs::write(home.join(".claude/.config.json"), "{}").unwrap();
    assert_eq!(
        files(&base(&home)).unwrap()[1],
        home.join(".claude/.config.json")
    );
    let e = files(&base(&home.join("nowhere"))).unwrap_err();
    assert!(
        e.message.contains("connect Claude Code first"),
        "{}",
        e.message
    );
}

#[test]
fn apply_waits_for_claude_codes_lock_and_takes_over_one_left_behind() {
    let (home, data) = home("lock");
    let user = home.join(".claude.json");
    std::fs::write(&user, USER).unwrap();
    let lock = home.join(".claude.json.lock");
    std::fs::create_dir(&lock).unwrap();
    let held = lock.clone();
    let release = std::thread::spawn(move || {
        std::thread::sleep(Duration::from_millis(300));
        std::fs::write(home_user(&held), "{\"numStartups\": 4}").unwrap();
        std::fs::remove_dir(&held).unwrap();
    });
    let vault = Mem::default();
    apply(&vault, data.clone(), &input(), base(&home)).unwrap();
    release.join().unwrap();
    let u = json_of(&user);
    assert_eq!(u["numStartups"], 4, "{u}");
    assert_eq!(u["mcpServers"]["pluxy"]["command"], PROGRAM);
    assert!(!lock.exists());

    std::fs::create_dir(&lock).unwrap();
    age(&lock);
    clear(&vault, data, base(&home)).unwrap();
    assert_eq!(json_of(&user), json!({"numStartups": 4}));
    assert!(!lock.exists());
}

#[test]
fn apply_refuses_a_stale_nonempty_lock_without_touching_the_user_files() {
    let (home, data) = home("nonempty-lock");
    let user = home.join(".claude.json");
    std::fs::write(&user, USER).unwrap();
    let lock = home.join(".claude.json.lock");
    std::fs::create_dir(&lock).unwrap();
    let contents = lock.join("owner");
    std::fs::write(&contents, "still here").unwrap();
    age(&lock);
    let user_home = base(&home);
    let (send, receive) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        let result = apply(&Mem::default(), data, &input(), user_home);
        send.send(result).unwrap();
    });
    let err = receive
        .recv_timeout(Duration::from_secs(2))
        .unwrap()
        .unwrap_err();
    assert_eq!(err.code, "unavailable");
    assert_eq!(read(&contents).as_deref(), Some("still here"));
    assert_eq!(read(&user).as_deref(), Some(USER));
    assert!(!home.join(".claude/settings.json").exists());
}

fn age(dir: &Path) {
    let mut open = std::fs::OpenOptions::new();
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        const FILE_FLAG_BACKUP_SEMANTICS: u32 = 0x0200_0000;
        open.write(true).custom_flags(FILE_FLAG_BACKUP_SEMANTICS);
    }
    #[cfg(not(windows))]
    open.read(true);
    open.open(dir)
        .unwrap()
        .set_modified(SystemTime::now() - Duration::from_secs(60))
        .unwrap();
}

fn home_user(lock: &Path) -> PathBuf {
    lock.with_file_name(".claude.json")
}

#[test]
fn an_entry_that_is_not_a_plain_command_is_refused() {
    let (home, data) = home("refused");
    for bad in [
        json!({"server": "pluxy", "command": "pluxy", "args": [], "allow": []}),
        json!({"server": "plu xy", "command": "/p", "args": [], "allow": []}),
        json!({"server": "pluxy", "command": "/p", "args": ["a\nb"], "allow": []}),
        json!({"server": "pluxy", "command": "/p", "args": [], "allow": ["status", "status"]}),
        json!({"server": "pluxy", "command": "/p", "args": [], "allow": ["no such"]}),
    ] {
        let e = apply(&Mem::default(), data.clone(), &bad, base(&home)).unwrap_err();
        assert_eq!(e.code, "invalid_request", "{bad}: {}", e.message);
    }
    assert_eq!(read(&home.join(".claude.json")), None);
}
