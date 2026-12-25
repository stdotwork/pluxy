use crate::{
    apply, auth, catalog, clear, default_selections, is_unmade, preview, restore, settings_of,
    Checked, Default, AUTH_SET, SET,
};
use pluxy_program::Error;
use pluxy_setup::{pinned_read, targets, Base};
use pluxy_transactions::{sha256_of, Merge, Pin, Selection, Transactions, Vault};
use serde_json::{json, Map, Value};
use std::cell::{Cell, RefCell};
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

fn tmp() -> PathBuf {
    tmp_named("")
}

pub(crate) fn tmp_named(name: &str) -> PathBuf {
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
        "model": "gpt-6.1-sol",
        "approval_model": "",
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
        (json!(false), json!([false, false, false]))
    );
    assert_eq!(v["create_folder"], json!(folder));
    let config = folder.join("config.toml");
    let cat = folder.join(catalog::FILE);
    let sign = folder.join(auth::FILE);
    let real = pluxy_files::canonicalize(&home).unwrap().join(".codex");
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
            {
                "selected": sign,
                "link": null,
                "target": real.join(auth::FILE),
                "identity": {"link": null, "parent": null, "file": null},
                "sha256": null,
            },
        ])
    );
    assert!(is_unmade(&json!({"targets": v["targets"]})));
    assert!(!folder.exists(), "a folder was made");
    std::fs::create_dir(&folder).unwrap();
    match default_selections(&Base::from(Some(home.clone().into()))).unwrap() {
        Default::Files(s) => assert_eq!(
            s,
            [
                Selection::File(config),
                Selection::File(cat),
                Selection::File(sign)
            ]
        ),
        Default::Unmade { .. } => panic!("the folder is there"),
    }
    let v = preview(&Mem::default(), data, &json!({}), Some(home.clone().into())).unwrap();
    assert!(v.get("create_folder").is_none(), "{v}");
    assert!(!is_unmade(&json!({"targets": v["targets"]})));
    assert!(default_selections(&Base::from(None)).is_err());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn connect_makes_codexs_folder_as_codex_would_and_writes_the_three_files() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".codex");
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let config = std::fs::read_to_string(folder.join("config.toml")).unwrap();
    assert!(
        config.contains("openai_base_url = \"http://127.0.0.1:41999/v1\""),
        "{config}"
    );
    assert!(
        !config.contains("k-test") && !config.contains("model_provider"),
        "{config}"
    );
    assert!(config.contains(catalog::FILE), "{config}");
    let sign: Value =
        serde_json::from_str(&std::fs::read_to_string(folder.join(auth::FILE)).unwrap()).unwrap();
    assert_eq!(
        sign,
        json!({"auth_mode": "apikey", "OPENAI_API_KEY": "k-test"})
    );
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
        assert_eq!(mode(&folder.join(auth::FILE)), 0o600);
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
    let mut moved_auth = input.clone();
    moved_auth["targets"][2]["target"] = json!(home.join("other").join(auth::FILE));
    for bad in [elsewhere, moved_config, moved_catalog, moved_auth] {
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
    std::fs::write(folder.join(auth::FILE), "{}\n").unwrap();
    let e = apply(&Mem::default(), data.clone(), &input, &secrets, h()).unwrap_err();
    assert!(e.message.contains("changed since it was read"), "{e}");
    assert_eq!(
        std::fs::read_to_string(folder.join(auth::FILE)).unwrap(),
        "{}\n"
    );
    std::fs::remove_file(folder.join(auth::FILE)).unwrap();
    apply(&Mem::default(), data, &input, &secrets, h()).unwrap();
    assert!(folder.join("config.toml").is_file());
    assert!(folder.join(catalog::FILE).is_file());
    assert!(folder.join(auth::FILE).is_file());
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
            b"cli_auth_credentials_store = \"keyring\"\n",
            catalog,
            "ignores auth.json",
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
    let v = settings_of(
        Some(b"model = \"gpt-6.1-sol\"\n"),
        Some(catalog),
        Some(b"[1]"),
        None,
    );
    assert_eq!(v["state"], "refused", "{v}");
    assert!(
        v["reason"].as_str().unwrap().contains("not a JSON object"),
        "{v}"
    );
    let v = settings_of(None, Some(catalog), None, None);
    assert_eq!(
        (v["state"].clone(), v["models"][0]["slug"].clone()),
        (json!("not-configured"), json!("gpt-6.1-sol"))
    );
}

const APPLIED_CATALOG: &[u8] = br#"{"models": [{"slug": "gpt-6.1-sol"}]}"#;

fn cleared(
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
    let out = cleared(1, Some(b""), APPLIED_CATALOG, current).unwrap();
    assert_eq!(
        serde_json::from_slice::<Value>(&out).unwrap(),
        json!({"models": [], "mine": 1})
    );
    assert!(catalog::parse(Some(&out)).is_ok());
    let reformatted =
        serde_json::to_vec_pretty(&serde_json::from_slice::<Value>(APPLIED_CATALOG).unwrap())
            .unwrap();
    assert_ne!(reformatted, APPLIED_CATALOG);
    assert_eq!(cleared(1, None, APPLIED_CATALOG, &reformatted), None);
}

#[test]
fn clear_of_a_file_the_person_emptied_removes_it() {
    assert_eq!(cleared(1, None, APPLIED_CATALOG, b"\n"), None);
    let original = b"model = \"gpt-6.1-sol\"\n";
    let applied = b"model = \"gpt-6.1-sol\"\nmodel_provider = \"pluxy\"\n";
    assert_eq!(cleared(0, Some(original), applied, b"  \n"), None);
    assert_eq!(
        cleared(0, Some(b" \n"), applied, applied),
        Some(b" \n".to_vec())
    );
}

#[test]
fn backup_leaves_follow_the_target_not_the_first_byte() {
    assert!(crate::leaves(0, b"{\"a\": 1}").is_none());
    assert_eq!(crate::leaves(1, b"[1]").unwrap().len(), 1);
    assert!(crate::leaves(1, b"model = \"x\"").is_none());
    assert_eq!(
        crate::leaves(2, b"{\"auth_mode\": \"chatgpt\"}")
            .unwrap()
            .len(),
        1
    );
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
        json!(pluxy_files::canonicalize(&moved)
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
    assert_eq!(v["targets"][2]["selected"], json!(folder.join(auth::FILE)));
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

const CHATGPT_AUTH: &str = r#"{
  "auth_mode": "chatgpt",
  "OPENAI_API_KEY": null,
  "tokens": {
    "id_token": "i",
    "access_token": "a",
    "refresh_token": "r",
    "account_id": "acct-1"
  },
  "last_refresh": "2026-12-13T00:00:00Z"
}
"#;

const MY_CONFIG: &str = "# mine\nmodel = \"gpt-6.1-sol\" # default\napproval_policy = \"on-request\"\n\n[features]\nfuture_flag = true\n";

fn pins_of(v: &Value) -> [Pin; 3] {
    targets::<_, 3>(&json!({"targets": v["targets"]}), "three", Pin::from_json).unwrap()
}

fn codex_folder(home: &Path) -> PathBuf {
    let folder = home.join(".codex");
    std::fs::create_dir_all(&folder).unwrap();
    std::fs::write(folder.join("config.toml"), MY_CONFIG).unwrap();
    std::fs::write(folder.join(auth::FILE), CHATGPT_AUTH).unwrap();
    folder
}

#[test]
fn connecting_keeps_the_chatgpt_sign_in_and_disconnecting_gives_every_file_back_exactly() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    assert_eq!(v["settings"]["state"], "not-configured", "{v}");
    assert_eq!(v["settings"]["key_set"], false, "{v}");
    let (input, secrets) = connect(&v);
    let out = apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    assert_eq!(out["outcome"], "applied");
    assert_eq!(out["changed"].as_array().unwrap().len(), 3, "{out}");
    let sign: Value =
        serde_json::from_str(&std::fs::read_to_string(folder.join(auth::FILE)).unwrap()).unwrap();
    assert_eq!(sign["auth_mode"], "apikey");
    assert_eq!(sign["OPENAI_API_KEY"], "k-test");
    assert_eq!(sign["tokens"]["refresh_token"], "r");
    let config = std::fs::read_to_string(folder.join("config.toml")).unwrap();
    assert!(
        !config.contains("model_provider") && config.contains("# mine"),
        "{config}"
    );
    let at = json!({"base_url": "http://127.0.0.1:41999"});
    let v = preview(&vault, data.clone(), &at, h()).unwrap();
    assert_eq!(v["settings"]["state"], "configured", "{v}");
    assert_eq!(v["applied"], true);
    assert_eq!(v["settings"]["provider"], Value::Null);
    assert!(!v.to_string().contains("k-test"), "{v}");
    let mut input = input;
    input["targets"] = v["targets"].clone();
    let again = apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    assert_eq!(again["outcome"], "unchanged", "{again}");
    let tx = Transactions::new(&vault, data.clone());
    let gone = clear(&tx, &pins_of(&v)).unwrap();
    assert_eq!(gone["changed"].as_array().unwrap().len(), 3, "{gone}");
    assert_eq!(
        std::fs::read_to_string(folder.join("config.toml")).unwrap(),
        MY_CONFIG
    );
    assert_eq!(
        std::fs::read_to_string(folder.join(auth::FILE)).unwrap(),
        CHATGPT_AUTH
    );
    assert!(!folder.join(catalog::FILE).exists());
    let v = preview(&vault, data, &at, h()).unwrap();
    assert_eq!(v["applied"], false, "{v}");
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn a_refused_clear_changes_neither_the_config_nor_the_sign_in() {
    for (file, broken, says) in [
        ("config.toml", "model = \n", "not TOML"),
        (auth::FILE, "[1]\n", "not a JSON object"),
    ] {
        let (home, data) = (tmp(), tmp_named("-data"));
        let folder = codex_folder(&home);
        let vault = Mem::default();
        let h = || Some(home.clone().into());
        let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
        let (input, secrets) = connect(&v);
        apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
        std::fs::write(folder.join(file), broken).unwrap();
        let before = [
            std::fs::read(folder.join("config.toml")).unwrap(),
            std::fs::read(folder.join(catalog::FILE)).unwrap(),
            std::fs::read(folder.join(auth::FILE)).unwrap(),
        ];
        let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
        let e = clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap_err();
        assert!(e.message.contains(says), "{file}: {e}");
        let after = [
            std::fs::read(folder.join("config.toml")).unwrap(),
            std::fs::read(folder.join(catalog::FILE)).unwrap(),
            std::fs::read(folder.join(auth::FILE)).unwrap(),
        ];
        assert!(after == before, "a clear refused for {file} changed a file");
        std::fs::remove_dir_all(home).unwrap();
    }
}

#[test]
fn restore_puts_the_original_sign_in_back_too() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let tx = Transactions::new(&vault, data);
    restore(&tx, &pins_of(&v)).unwrap();
    assert_eq!(
        std::fs::read_to_string(folder.join("config.toml")).unwrap(),
        MY_CONFIG
    );
    assert_eq!(
        std::fs::read_to_string(folder.join(auth::FILE)).unwrap(),
        CHATGPT_AUTH
    );
    assert!(!folder.join(catalog::FILE).exists());
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn a_sign_in_made_while_connected_stays_and_a_connection_made_without_one_leaves_no_file() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let relogin = CHATGPT_AUTH.replace("\"r\"", "\"renewed\"");
    std::fs::write(folder.join(auth::FILE), &relogin).unwrap();
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    assert_eq!(v["edited"], json!([false, false, true]), "{v}");
    clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
    assert_eq!(
        std::fs::read_to_string(folder.join(auth::FILE)).unwrap(),
        relogin
    );
    std::fs::remove_dir_all(&home).unwrap();

    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = home.join(".codex");
    std::fs::create_dir_all(&folder).unwrap();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    assert!(folder.join(auth::FILE).is_file());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
    assert!(!folder.join(auth::FILE).exists() && !folder.join("config.toml").exists());
    std::fs::remove_dir_all(home).unwrap();
}

const EARLIER_CONNECTED: &str = r#"model_provider = "pluxy"
model = "gpt-6.1-sol"
model_catalog_json = "pluxy-model-catalog.json"
# mine
approval_policy = "on-request"

[model_providers.pluxy]
name = "pluxy"
base_url = "http://127.0.0.1:41999/v1"
wire_api = "responses"
experimental_bearer_token = "k-earlier"

[features]
future_flag = true
"#;

#[test]
fn a_connection_the_two_file_add_on_made_is_taken_over_and_still_disconnects_to_the_original() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    let pins = pins_of(&v);
    let models = crate::listed_models(&input).unwrap();
    Transactions::new(&vault, data.clone())
        .apply(
            SET,
            &pins[..2],
            &|i, _, before| match i {
                0 => Ok(Some(EARLIER_CONNECTED.as_bytes().to_vec())),
                _ => catalog::apply(before, &models, "").map(Some),
            },
            &Checked,
            &mut |_| {},
        )
        .unwrap();
    let earlier = preview(
        &vault,
        data.clone(),
        &json!({"base_url": "http://127.0.0.1:41999"}),
        h(),
    )
    .unwrap();
    assert_eq!(earlier["applied"], true, "{earlier}");
    assert_eq!(earlier["settings"]["state"], "needs-update", "{earlier}");
    assert_eq!(earlier["settings"]["provider"], "pluxy");

    let mut input = input;
    input["targets"] = earlier["targets"].clone();
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let config = std::fs::read_to_string(folder.join("config.toml")).unwrap();
    assert!(
        !config.contains("pluxy]") && !config.contains("k-earlier"),
        "{config}"
    );
    assert!(!config.contains("model_provider"), "{config}");
    let v = preview(
        &vault,
        data.clone(),
        &json!({"base_url": "http://127.0.0.1:41999"}),
        h(),
    )
    .unwrap();
    assert_eq!(v["settings"]["state"], "configured", "{v}");
    clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
    assert_eq!(
        std::fs::read_to_string(folder.join("config.toml")).unwrap(),
        MY_CONFIG
    );
    assert_eq!(
        std::fs::read_to_string(folder.join(auth::FILE)).unwrap(),
        CHATGPT_AUTH
    );
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn disconnecting_a_connection_only_the_two_file_add_on_made_leaves_the_sign_in_alone() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, _) = connect(&v);
    let pins = pins_of(&v);
    let models = crate::listed_models(&input).unwrap();
    Transactions::new(&vault, data.clone())
        .apply(
            SET,
            &pins[..2],
            &|i, _, before| match i {
                0 => Ok(Some(EARLIER_CONNECTED.as_bytes().to_vec())),
                _ => catalog::apply(before, &models, "").map(Some),
            },
            &Checked,
            &mut |_| {},
        )
        .unwrap();
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let tx = Transactions::new(&vault, data.clone());
    let out = clear(&tx, &pins_of(&v)).unwrap();
    assert_eq!(out["changed"].as_array().unwrap().len(), 2, "{out}");
    assert_eq!(
        std::fs::read_to_string(folder.join("config.toml")).unwrap(),
        MY_CONFIG
    );
    assert_eq!(
        std::fs::read_to_string(folder.join(auth::FILE)).unwrap(),
        CHATGPT_AUTH
    );
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let e = clear(&tx, &pins_of(&v)).unwrap_err();
    assert!(e.message.contains("is not applied to these targets"), "{e}");
    assert!(AUTH_SET != SET);
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn a_model_pluxy_has_no_catalog_entry_for_is_chosen_without_a_catalog() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (mut input, secrets) = connect(&v);
    input["models"] = json!([]);
    input["model"] = json!("claude-opus-5-5");
    let out = apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    assert_eq!(out["changed"].as_array().unwrap().len(), 2, "{out}");
    let config = std::fs::read_to_string(folder.join("config.toml")).unwrap();
    assert!(config.contains("model = \"claude-opus-5-5\""), "{config}");
    assert!(!config.contains("model_catalog_json"), "{config}");
    assert!(!folder.join(catalog::FILE).exists());
    let at = json!({"base_url": "http://127.0.0.1:41999"});
    let v = preview(&vault, data.clone(), &at, h()).unwrap();
    assert_eq!(v["settings"]["state"], "configured", "{v}");
    clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
    assert_eq!(
        std::fs::read_to_string(folder.join("config.toml")).unwrap(),
        MY_CONFIG
    );
    assert_eq!(
        std::fs::read_to_string(folder.join(auth::FILE)).unwrap(),
        CHATGPT_AUTH
    );
    std::fs::remove_dir_all(home).unwrap();
}

struct Meanwhile<'a> {
    vault: &'a Mem,
    op: &'static str,
    change: RefCell<Option<Box<dyn FnOnce() + 'a>>>,
}

impl Vault for Meanwhile<'_> {
    fn vault(&self, op: &str, f: Map<String, Value>) -> Result<Value, Error> {
        if op == self.op {
            if let Some(change) = self.change.take() {
                change();
            }
        }
        self.vault.vault(op, f)
    }
}

fn other_account() -> String {
    CHATGPT_AUTH
        .replace("\"acct-1\"", "\"acct-2\"")
        .replace("\"r\"", "\"other\"")
}

fn files_in(folder: &Path) -> [Option<String>; 3] {
    crate::FILES.map(|name| std::fs::read_to_string(folder.join(name)).ok())
}

const BEFORE_ANY_WRITE: &str = "before any write";
const FILES_READ: &str = "backup.put";
const ABOUT_TO_WRITE: &str = "journal.begin";

#[test]
fn another_sign_in_during_a_connect_stays_and_no_file_points_at_pluxy() {
    for when in [BEFORE_ANY_WRITE, FILES_READ, ABOUT_TO_WRITE] {
        let (home, data) = (tmp(), tmp_named("-data"));
        let folder = codex_folder(&home);
        let vault = Mem::default();
        let h = || Some(home.clone().into());
        let at = json!({"base_url": "http://127.0.0.1:41999"});
        let v = preview(&vault, data.clone(), &at, h()).unwrap();
        let (mut input, secrets) = connect(&v);
        let sign_in = || std::fs::write(folder.join(auth::FILE), other_account()).unwrap();
        if when == BEFORE_ANY_WRITE {
            sign_in();
        }
        let during = Meanwhile {
            vault: &vault,
            op: when,
            change: RefCell::new(Some(Box::new(sign_in))),
        };
        let e = apply(&during, data.clone(), &input, &secrets, h()).unwrap_err();
        assert!(e.message.contains(auth::FILE), "{when}: {e}");
        assert_eq!(
            files_in(&folder),
            [Some(MY_CONFIG.into()), None, Some(other_account())],
            "{when}: {e}"
        );
        let v = preview(&vault, data.clone(), &at, h()).unwrap();
        assert_eq!(
            (&v["applied"], &v["settings"]["state"]),
            (&json!(false), &json!("not-configured")),
            "{when}: {v}"
        );

        input["targets"] = v["targets"].clone();
        apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
        let v = preview(&vault, data.clone(), &at, h()).unwrap();
        assert_eq!(v["settings"]["state"], "configured", "{when}: {v}");
        clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
        assert_eq!(
            files_in(&folder),
            [Some(MY_CONFIG.into()), None, Some(other_account())],
            "{when}: disconnecting after the second try"
        );
        std::fs::remove_dir_all(home).unwrap();
    }
}

#[test]
fn another_sign_in_while_connecting_again_leaves_the_connection_there_was() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (mut input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    let [config, catalog, _] = files_in(&folder);

    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    input["targets"] = v["targets"].clone();
    input["base_url"] = json!("http://127.0.0.1:42000");
    let during = Meanwhile {
        vault: &vault,
        op: ABOUT_TO_WRITE,
        change: RefCell::new(Some(Box::new(|| {
            std::fs::write(folder.join(auth::FILE), other_account()).unwrap();
        }))),
    };
    let e = apply(&during, data.clone(), &input, &secrets, h()).unwrap_err();
    assert_eq!(
        files_in(&folder),
        [config, catalog, Some(other_account())],
        "{e}"
    );

    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    assert_eq!(v["edited"], json!([false, false, true]), "{v}");
    clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
    assert_eq!(
        files_in(&folder),
        [Some(MY_CONFIG.into()), None, Some(other_account())]
    );
    std::fs::remove_dir_all(home).unwrap();
}

const MY_EDIT: &str = "\n[tui]\nnotifications = true\n";

fn failed_connect_with_an_edit(
    vault: &Mem,
    data: &Path,
    h: &dyn Fn() -> Option<std::ffi::OsString>,
    folder: &Path,
    base_url: &str,
) -> String {
    let v = preview(vault, data.into(), &json!({}), h()).unwrap();
    let (mut input, _) = connect(&v);
    input["base_url"] = json!(base_url);
    let pins = pins_of(&v);
    let sels = pins.clone().map(|p| p.selection);
    let c = crate::settings(&input, "k-test", &sels).unwrap();
    let e = crate::write(vault, data.into(), &pins, &c, &mut |i| {
        if i == 0 {
            let config = folder.join("config.toml");
            let now = std::fs::read_to_string(&config).unwrap();
            assert!(now.contains(base_url), "{now}");
            std::fs::write(&config, now + MY_EDIT).unwrap();
            std::fs::write(folder.join(auth::FILE), other_account()).unwrap();
        }
    })
    .unwrap_err();
    e.message
}

#[test]
fn an_edit_kept_by_a_rolled_back_connect_is_all_that_is_left_after_the_next_disconnect() {
    for connected_before in [false, true] {
        for restores in [false, true] {
            let (home, data) = (tmp(), tmp_named("-data"));
            let folder = codex_folder(&home);
            let vault = Mem::default();
            let h = || Some(home.clone().into());
            let at = json!({"base_url": "http://127.0.0.1:41999"});
            let again = || {
                let v = preview(&vault, data.clone(), &at, h()).unwrap();
                let (input, secrets) = connect(&v);
                apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
            };
            if connected_before {
                again();
            }
            let e =
                failed_connect_with_an_edit(&vault, &data, &h, &folder, "http://127.0.0.1:42000");
            assert!(
                e.contains("except") && e.ends_with("what pluxy had just written was taken out"),
                "{e}"
            );
            let [config, catalog, sign] = files_in(&folder);
            assert_eq!(sign, Some(other_account()));
            if connected_before {
                assert!(config.unwrap().contains("127.0.0.1:41999") && catalog.is_some());
            } else {
                assert_eq!(
                    (config, catalog),
                    (Some(format!("{MY_CONFIG}{MY_EDIT}")), None)
                );
            }

            let tx = Transactions::new(&vault, data.clone());
            if restores {
                let v = preview(&vault, data.clone(), &at, h()).unwrap();
                restore(&tx, &pins_of(&v)).unwrap();
                assert_eq!(files_in(&folder)[..2], [Some(MY_CONFIG.into()), None]);
            }
            again();
            let v = preview(&vault, data.clone(), &at, h()).unwrap();
            assert_eq!(v["settings"]["state"], "configured", "{v}");
            clear(&tx, &pins_of(&v)).unwrap();
            let edit = if restores { "" } else { MY_EDIT };
            let auth = files_in(&folder)[2].clone();
            assert_eq!(
                files_in(&folder)[..2],
                [Some(format!("{MY_CONFIG}{edit}")), None],
                "connected before: {connected_before}"
            );
            if !(connected_before && restores) {
                assert_eq!(auth, Some(other_account()));
            }
            assert_eq!(tx.status().unwrap()["sets"], json!({}));
            std::fs::remove_dir_all(home).unwrap();
        }
    }
}

#[test]
fn a_catalog_edited_while_pluxy_wrote_it_keeps_the_edit_and_codex_connects_again() {
    for connected in [false, true] {
        let (home, data) = (tmp(), tmp_named("-data"));
        let folder = codex_folder(&home);
        let file = folder.join(catalog::FILE);
        let vault = Mem::default();
        let h = || Some(home.clone().into());
        let read = || preview(&vault, data.clone(), &json!({}), h()).unwrap();
        let edit = || {
            let mut now: Value = serde_json::from_slice(&std::fs::read(&file).unwrap()).unwrap();
            now["mine"] = json!(1);
            std::fs::write(&file, now.to_string()).unwrap();
        };
        let connect_again = || {
            let v = read();
            let (input, secrets) = connect(&v);
            apply(&vault, data.clone(), &input, &secrets, h())
        };
        let disconnect = || clear(&Transactions::new(&vault, data.clone()), &pins_of(&read()));
        if connected {
            connect_again().unwrap();
            edit();
            disconnect().unwrap();
        } else {
            let v = read();
            let (input, _) = connect(&v);
            let pins = pins_of(&v);
            let sels = pins.clone().map(|p| p.selection);
            let c = crate::settings(&input, "k-test", &sels).unwrap();
            crate::write(&vault, data.clone(), &pins, &c, &mut |i| {
                if i == 1 {
                    edit()
                }
            })
            .unwrap_err();
        }
        let left = || -> Value { serde_json::from_slice(&std::fs::read(&file).unwrap()).unwrap() };
        assert_eq!(left(), json!({"models": [], "mine": 1}));
        assert_eq!(read()["settings"]["state"], "not-configured");
        connect_again().unwrap();
        assert_eq!(left()["models"][0]["slug"], "gpt-6.1-sol");
        assert_eq!(read()["settings"]["state"], "configured");
        disconnect().unwrap();
        assert_eq!(left(), json!({"models": [], "mine": 1}));
        std::fs::remove_dir_all(home).unwrap();
    }
}

#[test]
fn a_model_chosen_after_a_refused_connect_survives_connecting_and_disconnecting() {
    let (home, data) = (tmp(), tmp_named("-data"));
    let folder = codex_folder(&home);
    let config = folder.join("config.toml");
    std::fs::write(&config, "model = \"o3\"\n").unwrap();
    let vault = Mem::default();
    let h = || Some(home.clone().into());
    failed_connect_with_an_edit(&vault, &data, &h, &folder, "http://127.0.0.1:42000");
    assert_eq!(
        std::fs::read_to_string(&config).unwrap(),
        format!("model = \"o3\"\n{MY_EDIT}")
    );
    let chosen = format!("model = \"gpt-6.1-sol\"\n{MY_EDIT}");
    std::fs::write(&config, &chosen).unwrap();

    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    let (input, secrets) = connect(&v);
    apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
    assert!(std::fs::read_to_string(&config)
        .unwrap()
        .contains("127.0.0.1:41999"));
    let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
    clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
    assert_eq!(std::fs::read_to_string(&config).unwrap(), chosen);
    std::fs::remove_dir_all(home).unwrap();
}

#[test]
fn a_sign_in_that_replaced_the_one_pluxy_wrote_stays_byte_for_byte() {
    let own_key = "{\"auth_mode\": \"apikey\",\n \"OPENAI_API_KEY\": \"k-mine\"}\n";
    for (sign_in, connects_again) in [
        (own_key.to_string(), false),
        (own_key.to_string(), true),
        (other_account(), true),
    ] {
        let (home, data) = (tmp(), tmp_named("-data"));
        let folder = codex_folder(&home);
        let vault = Mem::default();
        let h = || Some(home.clone().into());
        let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
        let (mut input, secrets) = connect(&v);
        let replace = || std::fs::write(folder.join(auth::FILE), &sign_in).unwrap();
        if connects_again {
            let pins = pins_of(&v);
            let sels = pins.clone().map(|p| p.selection);
            let c = crate::settings(&input, "k-test", &sels).unwrap();
            crate::write(&vault, data.clone(), &pins, &c, &mut |i| {
                if i == 2 {
                    replace()
                }
            })
            .unwrap_err();
            let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
            input["targets"] = v["targets"].clone();
        }
        apply(&vault, data.clone(), &input, &secrets, h()).unwrap();
        if !connects_again {
            replace();
        }
        let v = preview(&vault, data.clone(), &json!({}), h()).unwrap();
        clear(&Transactions::new(&vault, data), &pins_of(&v)).unwrap();
        assert_eq!(
            files_in(&folder),
            [Some(MY_CONFIG.into()), None, Some(sign_in)],
            "connects again: {connects_again}"
        );
        std::fs::remove_dir_all(home).unwrap();
    }
}
