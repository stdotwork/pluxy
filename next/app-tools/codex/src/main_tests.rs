use crate::{
    apply, catalog, default_selections, is_unmade, preview, settings_of, Checked, Default,
};
use pluxy_program::Error;
use pluxy_setup::{pinned_read, Base};
use pluxy_transactions::{sha256_of, Merge, Selection, Vault};
use serde_json::{json, Map, Value};
use std::cell::{Cell, RefCell};
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

fn tmp() -> PathBuf {
    tmp_named("")
}

fn tmp_named(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!(
        "codex-setup-test{name}-{}-{:?}",
        std::process::id(),
        std::thread::current().id()
    ));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    d
}

#[derive(Default)]
struct Mem {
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
        "model": "gpt-6.1-sol",
        "approval_model": "",
        "remote_compaction": false,
        "agents": {
            "enabled": true,
            "max_threads": null,
            "model": "",
            "effort": "",
            "interrupt": true,
        },
        "models": [{
            "slug": "gpt-6.1-sol",
            "upstream": "gpt-6.1-sol",
            "non_codex": false,
            "display_name": "GPT 6.1 Sol",
            "description": "",
            "context_window": 400000,
            "max_context_window": 500000,
            "effective_context_window_percent": 90,
            "auto_compact_token_limit": null,
            "reasoning": ["low", "medium"],
            "default_reasoning": "medium",
            "input_modalities": ["text"],
            "visible": true,
            "tool_search": false,
        }],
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
fn a_home_where_codex_never_ran_reads_as_not_set_up_and_nothing_is_made() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".codex");
    let v = preview(
        &Mem::default(),
        data.clone(),
        &json!({}),
        Some(home.clone().into()),
    )
    .unwrap();
    assert_eq!(v["settings"]["state"], "not-configured", "{v}");
    assert_eq!(v["settings"]["models"], json!([]));
    assert_eq!(
        (v["applied"].clone(), v["edited"].clone()),
        (json!(false), json!([false, false]))
    );
    assert_eq!(v["create_folder"], json!(folder));
    let config = folder.join("config.toml");
    let cat = folder.join(catalog::FILE);
    let real = std::fs::canonicalize(&home).unwrap().join(".codex");
    assert_eq!(
        v["targets"],
        json!([
            {
                "selected": config,
                "link": null,
                "target": real.join("config.toml"),
                "identity": {"link": null, "parent": null, "file": null},
                "sha256": null,
            },
            {
                "selected": cat,
                "link": null,
                "target": real.join(catalog::FILE),
                "identity": {"link": null, "parent": null, "file": null},
                "sha256": null,
            },
        ])
    );
    assert!(is_unmade(&json!({"targets": v["targets"]})));
    assert!(!folder.exists(), "a folder was made");
    std::fs::create_dir(&folder).unwrap();
    match default_selections(&Base::from(Some(home.clone().into()))).unwrap() {
        Default::Files(s) => assert_eq!(s, [Selection::File(config), Selection::File(cat)]),
        Default::Unmade { .. } => panic!("the folder is there"),
    }
    let v = preview(&Mem::default(), data, &json!({}), Some(home.clone().into())).unwrap();
    assert!(v.get("create_folder").is_none(), "{v}");
    assert!(!is_unmade(&json!({"targets": v["targets"]})));
    assert!(default_selections(&Base::from(None)).is_err());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn connect_makes_codexs_folder_as_codex_would_and_writes_both_files() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".codex");
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let config = std::fs::read_to_string(folder.join("config.toml")).unwrap();
    assert!(config.contains("http://127.0.0.1:41999/v1"), "{config}");
    assert!(config.contains("k-test"), "{config}");
    assert!(config.contains(catalog::FILE), "{config}");
    let cat: Value =
        serde_json::from_str(&std::fs::read_to_string(folder.join(catalog::FILE)).unwrap())
            .unwrap();
    assert_eq!(cat["models"][0]["slug"], "gpt-6.1-sol");
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mode = |p: &Path| std::fs::metadata(p).unwrap().permissions().mode() & 0o777;
        assert_eq!(mode(&folder), default_mode(&home));
        assert_eq!(mode(&folder.join("config.toml")), 0o600);
        assert_eq!(mode(&folder.join(catalog::FILE)), 0o600);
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

fn connect_by_url(preview: &Value) -> (Value, Map<String, Value>) {
    let (mut input, secrets) = connect(preview);
    let o = input.as_object_mut().unwrap();
    o.remove("models");
    o.insert("catalog".into(), json!("url"));
    (input, secrets)
}

#[test]
fn connect_by_url_writes_the_cores_catalog_url_and_leaves_the_catalog_file_as_it_is() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".codex");
    std::fs::create_dir_all(&folder).unwrap();
    let cat = folder.join(catalog::FILE);
    let earlier = br#"{"models": [{"slug": "gpt-6.1-sol"}]}"#;
    std::fs::write(&cat, earlier).unwrap();
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let ask = json!({"base_url": "http://127.0.0.1:41999", "codex_version": "0.170.0"});
    let v = preview(&vault, data.clone(), &ask, h()).unwrap();
    assert_eq!(v["settings"]["catalog_by"], "url", "{v}");
    let (input, secrets) = connect_by_url(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let config = std::fs::read_to_string(folder.join("config.toml")).unwrap();
    assert!(
        config.contains("model_catalog_url = \"http://127.0.0.1:41999/v1/models\""),
        "{config}"
    );
    assert!(!config.contains("model_catalog_json"), "{config}");
    assert_eq!(std::fs::read(&cat).unwrap(), earlier);
    let v = preview(&vault, data, &ask, h()).unwrap();
    assert_eq!(v["settings"]["state"], "configured", "{v}");
    assert_eq!(v["applied"], true);
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn connect_by_url_makes_codexs_folder_and_no_catalog_file() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect_by_url(&v);
    apply(&vault, data, &input, &secrets, h()).unwrap();
    let folder = home.join(".codex");
    assert!(folder.join("config.toml").is_file());
    assert!(!folder.join(catalog::FILE).exists());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn connect_by_url_refuses_what_only_the_catalog_file_can_hold() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (mut input, secrets) = connect_by_url(&v);
    input["approval_model"] = json!("gpt-6.1-sol");
    let e = apply(&vault, data.clone(), &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("approval_model"), "{e}");
    input["approval_model"] = json!("");
    input["catalog"] = json!("both");
    let e = apply(&vault, data.clone(), &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("file or url"), "{e}");
    input["catalog"] = json!("url");
    input["model"] = json!("");
    assert!(apply(&vault, data, &input, &secrets, h()).is_err());
    assert!(!home.join(".codex").exists());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn connect_makes_only_codexs_own_folder_for_the_preview_it_names() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let h = || Some(home.clone().into());
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    let mut elsewhere = input.clone();
    elsewhere["create_folder"] = json!(home.join("other"));
    let mut moved_config = input.clone();
    moved_config["targets"][0]["target"] = json!(home.join("other").join("config.toml"));
    let mut moved_catalog = input.clone();
    moved_catalog["targets"][1]["target"] = json!(home.join("other").join(catalog::FILE));
    for bad in [elsewhere, moved_config, moved_catalog] {
        let e = apply(&Mem::default(), data.clone(), &bad, &secrets, h()).unwrap_err();
        assert!(e.message.contains("create_folder is Codex's folder"), "{e}");
    }
    let mut plain = input.clone();
    plain.as_object_mut().unwrap().remove("create_folder");
    assert!(apply(&Mem::default(), data.clone(), &plain, &secrets, h()).is_err());
    let mut no_key = input.clone();
    no_key["key"] = json!("secret-2");
    let mut no_model = input.clone();
    no_model["model"] = json!("");
    for bad in [no_key, no_model] {
        assert!(apply(&Mem::default(), data.clone(), &bad, &secrets, h()).is_err());
    }
    let names: Vec<_> = std::fs::read_dir(&home).unwrap().collect();
    assert!(names.is_empty(), "made {names:?}");
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn a_folder_made_since_the_preview_is_written_in_but_a_file_made_since_is_not() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".codex");
    let h = || Some(home.clone().into());
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    std::fs::create_dir(&folder).unwrap();
    std::fs::write(folder.join("config.toml"), "model = \"mine\"\n").unwrap();
    let e = apply(&Mem::default(), data.clone(), &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("changed since it was read"), "{e}");
    assert_eq!(
        std::fs::read_to_string(folder.join("config.toml")).unwrap(),
        "model = \"mine\"\n"
    );
    std::fs::remove_file(folder.join("config.toml")).unwrap();
    std::fs::write(folder.join(catalog::FILE), "{\"models\": []}\n").unwrap();
    let e = apply(&Mem::default(), data.clone(), &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("changed since it was read"), "{e}");
    assert_eq!(
        std::fs::read_to_string(folder.join(catalog::FILE)).unwrap(),
        "{\"models\": []}\n"
    );
    std::fs::remove_file(folder.join(catalog::FILE)).unwrap();
    apply(&Mem::default(), data, &input, &secrets, h()).unwrap();
    assert!(folder.join("config.toml").is_file());
    assert!(folder.join(catalog::FILE).is_file());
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
    assert!(!home.join(".codex").exists());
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
fn a_link_at_codex_is_read_as_its_folder_and_connect_makes_nothing_through_it() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let elsewhere = tmp_named("-elsewhere");
    let h = || Some(home.clone().into());
    link_dir(&elsewhere, &home.join(".codex"));
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    assert!(v.get("create_folder").is_none(), "{v}");
    assert!(!is_unmade(&json!({"targets": v["targets"]})));
    unlink_dir(&home.join(".codex"));
    let v = preview(&Mem::default(), data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    link_dir(&elsewhere, &home.join(".codex"));
    let e = apply(&Mem::default(), data, &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("changed since it was read"), "{e}");
    let made: Vec<_> = std::fs::read_dir(&elsewhere).unwrap().collect();
    assert!(made.is_empty(), "made {made:?}");
    assert!(std::fs::symlink_metadata(home.join(".codex"))
        .unwrap()
        .file_type()
        .is_symlink());
    unlink_dir(&home.join(".codex"));
    std::fs::remove_dir_all(home).unwrap();
    std::fs::remove_dir_all(elsewhere).unwrap();
}

fn call_error(op: &str, input: Value) -> String {
    use pluxy_program::{read_frame, serve, write_frame, Description, Identity, MAX_INBOUND};
    let (in_r, mut in_w) = std::io::pipe().unwrap();
    let (mut out_r, out_w) = std::io::pipe().unwrap();
    let identity = Identity {
        id: "pluxy/codex-setup".into(),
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
            std::sync::Arc::new(crate::Codex),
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
        assert!(e.contains("Codex's folder does not exist yet"), "{op}: {e}");
    }
    for op in ["backup-create", "backup-restore"] {
        let e = call_error(op, input.clone());
        assert!(e.contains("Connect makes it"), "{op}: {e}");
    }
    std::fs::remove_dir_all(home).unwrap();
}

fn read_of(pinned: [&[u8]; 2], read: [&[u8]; 2]) -> (Value, [Option<Vec<u8>>; 2]) {
    (
        json!({"targets": [
            {"sha256": sha256_of(Some(pinned[0]))},
            {"sha256": sha256_of(Some(pinned[1]))},
        ]}),
        [Some(read[0].to_vec()), Some(read[1].to_vec())],
    )
}

#[test]
fn settings_read_back_are_the_pinned_files_or_the_read_is_refused() {
    let n = Cell::new(0);
    let (_, [config, catalog]) = pinned_read(crate::CHANGED, || {
        n.set(n.get() + 1);
        Ok::<_, Error>(if n.get() == 1 {
            read_of([b"a = 1", b"{}"], [b"a = 1", b"{\"x\": 1}"])
        } else {
            read_of([b"a = 1", b"{\"x\": 1}"], [b"a = 1", b"{\"x\": 1}"])
        })
    })
    .unwrap();
    assert_eq!(
        (n.get(), config.unwrap(), catalog.unwrap()),
        (2, b"a = 1".to_vec(), b"{\"x\": 1}".to_vec())
    );
    let e = pinned_read(crate::CHANGED, || {
        Ok(read_of([b"a = 1", b"{}"], [b"a = 2", b"{}"]))
    })
    .unwrap_err();
    assert!(e.message.contains("changed while it was read"), "{e}");
    let (v, b) = pinned_read(crate::CHANGED, || {
        Ok((
            json!({"targets": [{"sha256": null}, {"sha256": null}]}),
            [None, None],
        ))
    })
    .unwrap();
    assert_eq!(
        (v["targets"][1]["sha256"].clone(), b),
        (Value::Null, [None, None])
    );
}

#[test]
fn files_codex_would_not_take_are_reported_not_failed() {
    let catalog = br#"{"models": [{"slug": "gpt-6.1-sol"}]}"#;
    for (config, catalog, says) in [
        (&b"model = \n"[..], &catalog[..], "not TOML"),
        (
            b"[model_providers.pluxy]\nwire_api = \"chat\"\n",
            catalog,
            "wire_api",
        ),
        (
            b"model = \"gpt-6.1-sol\"\n",
            b"{\"x\": 1}",
            "no models list",
        ),
    ] {
        let v = settings_of(Some(config), Some(catalog), None, None);
        assert_eq!(v["state"], "refused", "{v}");
        assert!(v["reason"].as_str().unwrap().contains(says), "{v}");
    }
    let v = settings_of(None, Some(catalog), None, None);
    assert_eq!(
        (v["state"].clone(), v["models"][0]["slug"].clone()),
        (json!("not-configured"), json!("gpt-6.1-sol"))
    );
}

const APPLIED_CATALOG: &[u8] = br#"{"models": [{"slug": "gpt-6.1-sol"}]}"#;

fn clear(
    target: usize,
    original: Option<&[u8]>,
    applied: &[u8],
    current: &[u8],
) -> Option<Vec<u8>> {
    Checked
        .merge(target, original, Some(applied), Some(current))
        .unwrap_or_else(|e| panic!("{e}"))
}

#[test]
fn clear_of_a_catalog_that_was_empty_keeps_the_persons_keys() {
    let current = br#"{"models": [{"slug": "gpt-6.1-sol"}], "mine": 1}"#;
    let out = clear(1, Some(b""), APPLIED_CATALOG, current).unwrap();
    assert_eq!(
        serde_json::from_slice::<Value>(&out).unwrap(),
        json!({"mine": 1})
    );
}

#[test]
fn clear_of_a_file_the_person_emptied_removes_it() {
    assert_eq!(clear(1, None, APPLIED_CATALOG, b"\n"), None);
    let original = b"model = \"gpt-6.1-sol\"\n";
    let applied = b"model = \"gpt-6.1-sol\"\nmodel_provider = \"pluxy\"\n";
    assert_eq!(clear(0, Some(original), applied, b"  \n"), None);
    assert_eq!(
        clear(0, Some(b" \n"), applied, applied),
        Some(b" \n".to_vec())
    );
}

#[test]
fn backup_leaves_follow_the_target_not_the_first_byte() {
    assert!(crate::leaves(0, b"{\"a\": 1}").is_none());
    assert_eq!(crate::leaves(1, b"[1]").unwrap().len(), 1);
    assert!(crate::leaves(1, b"model = \"x\"").is_none());
    assert_eq!(
        crate::leaves(0, b"model = \"x\"").unwrap(),
        vec![(vec!["model".to_string()], json!("x"))]
    );
}

fn relocated(home: &Path, folder: &Path) -> Base {
    Base {
        home: Some(home.into()),
        folder: Some(folder.into()),
    }
}

#[test]
fn codex_home_moves_both_files_and_connect_makes_the_folder_it_names() {
    let (home, data, moved) = (tmp(), tmp_named("-data"), tmp_named("-moved"));
    let folder = moved.join("codex");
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
        json!(std::fs::canonicalize(&moved)
            .unwrap()
            .join("codex")
            .join("config.toml"))
    );
    assert!(!folder.exists(), "a folder was made");
    std::fs::create_dir(&folder).unwrap();
    let v = preview(&Mem::default(), data, &json!({}), relocated(&home, &folder)).unwrap();
    assert_eq!(
        v["targets"][0]["selected"],
        json!(folder.join("config.toml"))
    );
    assert_eq!(
        v["targets"][1]["selected"],
        json!(folder.join(catalog::FILE))
    );
    assert!(v.get("create_folder").is_none(), "{v}");
    assert!(!home.join(".codex").exists());
    let e = preview(
        &Mem::default(),
        tmp_named("-data2"),
        &json!({}),
        relocated(&home, Path::new("relative/dir")),
    )
    .unwrap_err();
    assert!(
        e.message.contains("CODEX_HOME must be an absolute path"),
        "{}",
        e.message
    );
}
