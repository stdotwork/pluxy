use crate::{apply, default_selection, is_unmade, preview, settings_of, Default};
use pluxy_program::Error;
use pluxy_setup::{pinned_read, Base};
use pluxy_transactions::{sha256_of, Selection, Vault};
use serde_json::{json, Map, Value};
use std::cell::{Cell, RefCell};
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

fn tmp() -> PathBuf {
    tmp_named("")
}

pub(crate) fn tmp_named(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!(
        "claude-code-test{name}-{}-{:?}",
        std::process::id(),
        std::thread::current().id()
    ));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    d
}

#[derive(Default)]
pub(crate) struct Mem {
    backups: RefCell<BTreeMap<String, String>>,
    journals: RefCell<BTreeMap<String, Option<String>>>,
    next: Cell<u64>,
}

impl Vault for Mem {
    fn vault(&self, op: &str, f: Map<String, Value>) -> Result<Value, Error> {
        let s = |k: &str| f.get(k).and_then(Value::as_str).unwrap_or_default();
        let id = |p: &str| {
            self.next.set(self.next.get() + 1);
            format!("{p}-{}", self.next.get())
        };
        match op {
            "backup.put" => {
                let id = id("b");
                self.backups
                    .borrow_mut()
                    .insert(id.clone(), s("data").into());
                Ok(json!({"backup": id}))
            }
            "backup.get" => {
                let data = self.backups.borrow().get(s("backup")).cloned();
                let data = data.ok_or_else(|| Error::not_found("no backup"))?;
                Ok(json!({"backup": s("backup"), "label": "", "data": data}))
            }
            "journal.begin" => {
                let id = id("j");
                self.journals.borrow_mut().insert(id.clone(), None);
                Ok(json!({"journal": id}))
            }
            "journal.commit" | "journal.end" => {
                let outcome = if op == "journal.commit" {
                    "committed"
                } else {
                    s("outcome")
                };
                self.journals
                    .borrow_mut()
                    .insert(s("journal").into(), Some(outcome.into()));
                Ok(json!({"journal": s("journal"), "outcome": outcome}))
            }
            _ => Err(Error::unsupported(op.to_string())),
        }
    }
}

fn connect(preview: &Value) -> (Value, Map<String, Value>) {
    let mut input = json!({
        "targets": preview["targets"],
        "base_url": "http://127.0.0.1:41999",
        "key": "secret-1",
        "opus": "walk-model-1",
        "sonnet": "walk-model-2",
        "haiku": "walk-model-1",
        "fable": "",
        "startup_model": "opus",
        "subagent_model": "",
        "max_context_tokens": 200000,
        "auto_compact_pct": 90,
    });
    if let Some(f) = preview.get("create_folder") {
        input["create_folder"] = f.clone();
    }
    let mut secrets = Map::new();
    secrets.insert("secret-1".into(), json!("k-test"));
    (input, secrets)
}

#[cfg(unix)]
fn default_mode(home: &Path) -> u32 {
    use std::os::unix::fs::PermissionsExt;
    let probe = home.join("probe");
    std::fs::create_dir(&probe).unwrap();
    let m = std::fs::metadata(&probe).unwrap().permissions().mode() & 0o777;
    std::fs::remove_dir(probe).unwrap();
    m
}

#[test]
fn a_home_where_claude_code_never_ran_reads_as_not_set_up_and_nothing_is_made() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".claude");
    let v = preview(
        &Mem::default(),
        data.clone(),
        &json!({}),
        Some(home.clone().into()),
    )
    .unwrap();
    assert_eq!(v["settings"]["state"], "not-configured", "{v}");
    assert_eq!(
        (v["applied"].clone(), v["edited"].clone()),
        (json!(false), json!([false]))
    );
    assert_eq!(v["create_folder"], json!(folder));
    let file = folder.join("settings.json");
    let target = pluxy_files::canonicalize(&home)
        .unwrap()
        .join(".claude")
        .join("settings.json");
    assert_eq!(
        v["targets"],
        json!([{"selected": file, "link": null, "target": target,
            "identity": {"link": null, "parent": null, "file": null}, "sha256": null}])
    );
    assert!(is_unmade(&json!({"targets": v["targets"]})));
    assert!(!folder.exists(), "a folder was made");
    std::fs::create_dir(&folder).unwrap();
    match default_selection(&Base::from(Some(home.clone().into()))).unwrap() {
        Default::File(s) => assert_eq!(s, Selection::File(file)),
        Default::Unmade { .. } => panic!("the folder is there"),
    }
    let v = preview(&Mem::default(), data, &json!({}), Some(home.clone().into())).unwrap();
    assert!(v.get("create_folder").is_none(), "{v}");
    assert!(!is_unmade(&json!({"targets": v["targets"]})));
    assert!(default_selection(&Base::from(None)).is_err());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn connect_makes_claude_codes_folder_as_claude_code_would_and_writes_the_settings() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".claude");
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let written = std::fs::read_to_string(folder.join("settings.json")).unwrap();
    let w: Value = serde_json::from_str(&written).unwrap();
    assert_eq!(w["env"]["ANTHROPIC_BASE_URL"], "http://127.0.0.1:41999");
    assert_eq!(w["env"]["ANTHROPIC_AUTH_TOKEN"], "k-test");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mode = |p: &Path| std::fs::metadata(p).unwrap().permissions().mode() & 0o777;
        assert_eq!(mode(&folder), default_mode(&home));
        assert_eq!(mode(&folder.join("settings.json")), 0o600);
    }
    let v = preview(
        &vault,
        data,
        &json!({"base_url": "http://127.0.0.1:41999"}),
        h(),
    )
    .unwrap();
    assert_eq!(v["settings"]["state"], "configured", "{v}");
    assert_eq!(v["applied"], true);
    assert!(v.get("create_folder").is_none());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn connect_makes_only_claude_codes_own_folder_for_the_preview_it_names() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let h = || Some(home.clone().into());
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    let mut elsewhere = input.clone();
    elsewhere["create_folder"] = json!(home.join("other"));
    let mut moved = input.clone();
    moved["targets"][0]["target"] = json!(home.join("other").join("settings.json"));
    for bad in [elsewhere, moved] {
        let e = apply(&Mem::default(), data.clone(), &bad, &secrets, h()).unwrap_err();
        assert!(
            e.message.contains("create_folder is Claude Code's folder"),
            "{e}"
        );
    }
    let mut plain = input.clone();
    plain.as_object_mut().unwrap().remove("create_folder");
    assert!(apply(&Mem::default(), data.clone(), &plain, &secrets, h()).is_err());
    let mut no_key = input.clone();
    no_key["key"] = json!("secret-2");
    let mut no_model = input.clone();
    no_model["opus"] = json!("");
    for bad in [no_key, no_model] {
        assert!(apply(&Mem::default(), data.clone(), &bad, &secrets, h()).is_err());
    }
    let names: Vec<_> = std::fs::read_dir(&home).unwrap().collect();
    assert!(names.is_empty(), "made {names:?}");
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn a_folder_made_since_the_preview_is_written_in_but_a_settings_file_made_since_is_not() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".claude");
    let h = || Some(home.clone().into());
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    std::fs::create_dir(&folder).unwrap();
    std::fs::write(folder.join("settings.json"), "{\"model\": \"haiku\"}\n").unwrap();
    let e = apply(&Mem::default(), data.clone(), &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("changed since it was read"), "{e}");
    assert_eq!(
        std::fs::read_to_string(folder.join("settings.json")).unwrap(),
        "{\"model\": \"haiku\"}\n"
    );
    std::fs::remove_file(folder.join("settings.json")).unwrap();
    apply(&Mem::default(), data, &input, &secrets, h()).unwrap();
    assert!(folder.join("settings.json").is_file());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn a_connect_that_fails_takes_away_the_folder_it_made() {
    let home = tmp();
    let data = tmp_named("-data").join("file");
    std::fs::write(&data, "").unwrap();
    let h = || Some(home.clone().into());
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    assert!(apply(&Mem::default(), data, &input, &secrets, h()).is_err());
    assert!(!home.join(".claude").exists());
    std::fs::remove_dir_all(home).unwrap();
}

fn link_dir(target: &Path, at: &Path) {
    #[cfg(unix)]
    std::os::unix::fs::symlink(target, at).unwrap();
    #[cfg(windows)]
    {
        let out = std::process::Command::new("cmd")
            .args(["/C", "mklink", "/J"])
            .arg(at)
            .arg(target)
            .output()
            .unwrap();
        assert!(out.status.success(), "{out:?}");
    }
}

fn unlink_dir(at: &Path) {
    #[cfg(unix)]
    std::fs::remove_file(at).unwrap();
    #[cfg(windows)]
    std::fs::remove_dir(at).unwrap();
}

#[test]
fn a_link_at_claude_is_read_as_its_folder_and_connect_makes_nothing_through_it() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let elsewhere = tmp_named("-elsewhere");
    let h = || Some(home.clone().into());
    link_dir(&elsewhere, &home.join(".claude"));
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    assert!(v.get("create_folder").is_none(), "{v}");
    assert!(!is_unmade(&json!({"targets": v["targets"]})));
    unlink_dir(&home.join(".claude"));
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    link_dir(&elsewhere, &home.join(".claude"));
    let e = apply(&Mem::default(), data, &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("changed since it was read"), "{e}");
    let made: Vec<_> = std::fs::read_dir(&elsewhere).unwrap().collect();
    assert!(made.is_empty(), "made {made:?}");
    assert!(std::fs::symlink_metadata(home.join(".claude"))
        .unwrap()
        .file_type()
        .is_symlink());
    unlink_dir(&home.join(".claude"));
    std::fs::remove_dir_all(home).unwrap();
    std::fs::remove_dir_all(elsewhere).unwrap();
}

fn call_error(op: &str, input: Value) -> String {
    use pluxy_program::{read_frame, serve, write_frame, Description, Identity, MAX_INBOUND};
    let (in_r, mut in_w) = std::io::pipe().unwrap();
    let (mut out_r, out_w) = std::io::pipe().unwrap();
    let identity = Identity {
        id: "pluxy/claude-code".into(),
        sha256: "ab".repeat(32),
    };
    let description =
        Description::from_manifest(include_bytes!("../pluxy-extension.json")).unwrap();
    let served = std::thread::spawn(move || {
        serve(
            in_r,
            out_w,
            &identity,
            description,
            std::sync::Arc::new(crate::ClaudeCode),
        )
    });
    assert_eq!(read_frame(&mut out_r).unwrap().unwrap()["type"], "hello");
    let call = json!({"type": "call", "id": "c-1", "op": op, "input": input});
    write_frame(&mut in_w, &call, MAX_INBOUND).unwrap();
    let f = read_frame(&mut out_r).unwrap().expect("an answer");
    drop(in_w);
    served.join().unwrap().unwrap();
    assert_eq!(
        (f["type"].as_str(), f["id"].as_str()),
        (Some("error"), Some("c-1")),
        "{f}"
    );
    f["error"]["message"]
        .as_str()
        .unwrap_or_default()
        .to_string()
}

#[test]
fn other_writes_say_in_words_that_the_folder_does_not_exist_yet() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let v = preview(&Mem::default(), data, &json!({}), Some(home.clone().into())).unwrap();
    let input = json!({"targets": v["targets"]});
    for op in ["clear", "restore"] {
        let e = call_error(op, input.clone());
        assert!(e.contains("is not applied to these targets"), "{op}: {e}");
        assert!(
            e.contains("Claude Code's folder does not exist yet"),
            "{op}: {e}"
        );
    }
    for op in ["backup-create", "backup-restore"] {
        let e = call_error(op, input.clone());
        assert!(e.contains("Connect makes it"), "{op}: {e}");
    }
    std::fs::remove_dir_all(home).unwrap();
}

fn read_of(pinned: &[u8], read: &[u8]) -> (Value, Option<Vec<u8>>) {
    (
        json!({"targets": [{"sha256": sha256_of(Some(pinned))}]}),
        Some(read.to_vec()),
    )
}

#[test]
fn settings_read_back_are_the_pinned_files_or_the_read_is_refused() {
    let n = Cell::new(0);
    let (_, bytes) = pinned_read(crate::CHANGED, || {
        n.set(n.get() + 1);
        Ok::<_, Error>(if n.get() == 1 {
            read_of(b"{}", b"{\"x\": 1}")
        } else {
            read_of(b"{\"x\": 1}", b"{\"x\": 1}")
        })
    })
    .unwrap();
    assert_eq!((n.get(), bytes.unwrap()), (2, b"{\"x\": 1}".to_vec()));
    let e = pinned_read(crate::CHANGED, || Ok(read_of(b"{}", b"[]"))).unwrap_err();
    assert!(e.message.contains("changed while it was read"), "{e}");
    let (v, b) = pinned_read(crate::CHANGED, || {
        Ok((json!({"targets": [{"sha256": null}]}), None))
    })
    .unwrap();
    assert_eq!((v["targets"][0]["sha256"].clone(), b), (Value::Null, None));
}

#[test]
fn settings_claude_code_would_not_take_are_reported_not_failed() {
    let v = settings_of(
        Some(b"{\"$schema\": \"https://example.invalid/x.json\"}"),
        None,
    );
    assert_eq!(v["state"], "refused");
    assert!(
        v["reason"].as_str().unwrap().contains("another schema"),
        "{v}"
    );
    let v = settings_of(Some(b"{\n  // a comment\n}"), None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("not JSON"), "{v}");
    assert_eq!(settings_of(None, None)["state"], "not-configured");
}

fn relocated(home: &Path, folder: &Path) -> Base {
    Base {
        home: Some(home.into()),
        folder: Some(folder.into()),
    }
}

#[test]
fn claude_config_dir_moves_the_settings_and_the_folder_connect_makes() {
    let (home, data, moved) = (tmp(), tmp_named("-data"), tmp_named("-moved"));
    let folder = moved.join("elsewhere");
    let v = preview(
        &Mem::default(),
        data.clone(),
        &json!({}),
        relocated(&home, &folder),
    )
    .unwrap();
    assert_eq!(v["create_folder"], json!(folder));
    assert_eq!(
        v["targets"][0]["target"],
        json!(pluxy_files::canonicalize(&moved)
            .unwrap()
            .join("elsewhere")
            .join("settings.json"))
    );
    std::fs::create_dir(&folder).unwrap();
    std::fs::write(
        folder.join("settings.json"),
        "{\n  \"theme\": \"dark\"\n}\n",
    )
    .unwrap();
    let v = preview(&Mem::default(), data, &json!({}), relocated(&home, &folder)).unwrap();
    assert_eq!(
        v["targets"][0]["selected"],
        json!(folder.join("settings.json"))
    );
    assert!(!home.join(".claude").exists());
    let e = preview(
        &Mem::default(),
        tmp_named("-data2"),
        &json!({}),
        relocated(&home, Path::new("relative/dir")),
    )
    .unwrap_err();
    assert!(
        e.message
            .contains("CLAUDE_CONFIG_DIR must be an absolute path"),
        "{}",
        e.message
    );
}

#[test]
fn connect_and_disconnect_preserve_utf8_bom_in_settings_json() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".claude");
    std::fs::create_dir(&folder).unwrap();
    let file = folder.join("settings.json");
    let bom = b"\xEF\xBB\xBF";
    let mut seed = bom.to_vec();
    seed.extend_from_slice(b"{\n  \"model\": \"sonnet\"\n}\n");
    std::fs::write(&file, &seed).unwrap();

    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    assert_eq!(v["settings"]["state"], "not-configured", "{v}");
    assert_eq!(v["settings"]["startup_model"], "sonnet");

    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();

    let written = std::fs::read(&file).unwrap();
    assert!(written.starts_with(bom), "apply dropped UTF-8 BOM");
    let parsed: Value = serde_json::from_slice(written.strip_prefix(bom).unwrap()).unwrap();
    assert_eq!(
        parsed["env"]["ANTHROPIC_BASE_URL"],
        "http://127.0.0.1:41999"
    );

    let after = preview(
        &vault,
        data.clone(),
        &json!({"base_url": "http://127.0.0.1:41999"}),
        h(),
    )
    .unwrap();
    assert_eq!(after["settings"]["state"], "configured", "{after}");
    assert_eq!(after["applied"], true);

    let pin = pluxy_transactions::Pin::from_json(&after["targets"][0]).unwrap();
    let tx = pluxy_transactions::Transactions::new(&vault, data.clone());
    let bk = tx
        .backup_create(crate::SET, std::slice::from_ref(&pin))
        .unwrap();
    let bk_id = bk["backup"].as_str().unwrap();

    let mut edited = bom.to_vec();
    edited.extend_from_slice(
        String::from_utf8(written.strip_prefix(bom).unwrap().to_vec())
            .unwrap()
            .replace("\"model\": \"opus\"", "\"model\": \"fable\"")
            .as_bytes(),
    );
    std::fs::write(&file, &edited).unwrap();

    let diff = tx
        .backup_diff(crate::SET, bk_id, &|_, b| {
            pluxy_transactions::json_leaves(crate::settings::strip_bom(b))
        })
        .unwrap();
    assert_eq!(diff["same"], false, "{diff}");
    assert_eq!(diff["files"][0]["readable"], true, "{diff}");
    assert_eq!(
        diff["files"][0]["changes"],
        json!([{"path": ["model"], "restore": "changes"}])
    );

    let after_edit = preview(
        &vault,
        data.clone(),
        &json!({"base_url": "http://127.0.0.1:41999"}),
        h(),
    )
    .unwrap();
    let edited_pin = pluxy_transactions::Pin::from_json(&after_edit["targets"][0]).unwrap();
    tx.clear(
        crate::SET,
        &[edited_pin],
        &crate::settings::Checked,
        &mut |_| {},
    )
    .unwrap();
    let cleared = std::fs::read(&file).unwrap();
    assert!(cleared.starts_with(bom), "clear dropped UTF-8 BOM");
    let cleared_json: Value = serde_json::from_slice(cleared.strip_prefix(bom).unwrap()).unwrap();
    assert_eq!(cleared_json["model"], "fable");
    assert!(cleared_json.get("env").is_none());

    let _ = std::fs::remove_dir_all(home);
    let _ = std::fs::remove_dir_all(data);
}
