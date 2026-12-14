use crate::{config_folder, config_in, config_of, recipe};
use pluxy_program::Error;
use pluxy_setup::pinned_read;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};
use std::cell::Cell;
use std::ffi::OsString;
use std::path::{Path, PathBuf};

fn read_of(pinned: &[u8], read: &[u8]) -> (Value, Option<Vec<u8>>) {
    (
        json!({"targets": [{"sha256": sha256_of(Some(pinned))}]}),
        Some(read.to_vec()),
    )
}

#[test]
fn the_config_read_back_is_the_pinned_files_or_the_read_is_refused() {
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
}

#[test]
fn configs_kilo_would_not_take_are_reported_not_failed() {
    let v = config_of(
        Some(b"{\"$schema\": \"https://example.invalid/x.json\"}"),
        None,
    );
    assert_eq!(v["state"], "refused");
    assert!(
        v["reason"].as_str().unwrap().contains("another schema"),
        "{v}"
    );
    let v = config_of(Some(b"{'theme': 'x'}"), None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("JSONC"), "{v}");
    assert_eq!(config_of(None, None)["state"], "not-configured");
}

fn env(vars: &[(&str, &Path)]) -> impl Fn(&str) -> Option<OsString> {
    let vars: Vec<(String, OsString)> = vars
        .iter()
        .map(|(k, v)| (k.to_string(), v.as_os_str().to_owned()))
        .collect();
    move |k| vars.iter().find(|(n, _)| n == k).map(|(_, v)| v.clone())
}

#[test]
fn the_folder_is_kilo_in_dot_config() {
    let home = if cfg!(windows) {
        Path::new(r"C:\h")
    } else {
        Path::new("/h")
    };
    assert_eq!(
        config_folder(&env(&[("HOME", home)])).unwrap(),
        home.join(".config").join("kilo")
    );
    assert!(config_folder(&env(&[])).is_err());
}

#[test]
fn xdg_config_home_holds_the_kilo_folder_as_kilo_reads_it() {
    let (home, xdg) = if cfg!(windows) {
        (Path::new(r"C:\h"), Path::new(r"C:\xdg"))
    } else {
        (Path::new("/h"), Path::new("/xdg"))
    };
    assert_eq!(
        config_folder(&env(&[("HOME", home), ("XDG_CONFIG_HOME", xdg)])).unwrap(),
        xdg.join("kilo")
    );
    let e = config_folder(&env(&[
        ("HOME", home),
        ("XDG_CONFIG_HOME", Path::new("rel")),
    ]))
    .unwrap_err();
    assert!(
        e.message
            .contains("XDG_CONFIG_HOME must be an absolute path"),
        "{e}"
    );
}

#[test]
fn the_file_is_kilo_jsonc_unless_only_kilo_json_exists() {
    let d: PathBuf = std::env::temp_dir().join(format!("kilo-main-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&d);
    std::fs::create_dir_all(&d).unwrap();
    assert_eq!(config_in(&d), d.join("kilo.jsonc"));
    std::fs::write(d.join("kilo.json"), "{}").unwrap();
    assert_eq!(config_in(&d), d.join("kilo.json"));
    std::fs::write(d.join("kilo.jsonc"), "{}").unwrap();
    assert_eq!(config_in(&d), d.join("kilo.jsonc"));
    std::fs::remove_dir_all(&d).unwrap();
}

#[test]
fn the_recipe_starts_kilo_in_a_terminal() {
    assert_eq!(
        recipe(),
        json!({"client": "Kilo CLI", "kind": "terminal", "program": "kilo", "args": []})
    );
}
