use crate::{config_of, crush_folder, recipe};
use pluxy_program::Error;
use pluxy_setup::pinned_read;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};
use std::cell::Cell;
use std::ffi::OsString;
use std::path::Path;

fn read_of(pinned: &[u8], read: &[u8]) -> (Value, Option<Vec<u8>>) {
    (
        json!({"targets": [{"sha256": sha256_of(Some(pinned))}]}),
        Some(read.to_vec()),
    )
}

#[test]
fn the_values_read_back_are_the_pinned_file_or_the_read_is_refused() {
    let n = Cell::new(0);
    let (_, bytes) = pinned_read(crate::CHANGED, || {
        n.set(n.get() + 1);
        Ok::<_, Error>(if n.get() == 1 {
            read_of(b"{}", b"{\"a\":2}")
        } else {
            read_of(b"{\"a\":2}", b"{\"a\":2}")
        })
    })
    .unwrap();
    assert_eq!((n.get(), bytes.unwrap()), (2, b"{\"a\":2}".to_vec()));
    let e = pinned_read(crate::CHANGED, || Ok(read_of(b"{}", b"{\"a\":2}"))).unwrap_err();
    assert!(e.message.contains("changed while it was read"), "{e}");
}

#[test]
fn a_file_crush_would_not_take_is_reported_refused_not_failed() {
    let v = config_of(Some(b"{\"providers\": 3}"), None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("providers"), "{v}");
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
fn the_folder_is_dot_config_crush_and_on_windows_crush_in_the_local_application_data_folder() {
    let (home, local) = if cfg!(windows) {
        (Path::new(r"C:\h"), Path::new(r"C:\l"))
    } else {
        (Path::new("/h"), Path::new("/l"))
    };
    let plain = env(&[("HOME", home)]);
    assert_eq!(
        crush_folder("linux", &plain).unwrap(),
        home.join(".config").join("crush")
    );
    assert_eq!(
        crush_folder("macos", &plain).unwrap(),
        home.join(".config").join("crush")
    );
    assert_eq!(
        crush_folder("windows", &plain).unwrap(),
        home.join("AppData").join("Local").join("crush")
    );
    let with_local = env(&[("HOME", home), ("LOCALAPPDATA", local)]);
    assert_eq!(
        crush_folder("windows", &with_local).unwrap(),
        local.join("crush")
    );
    assert_eq!(
        crush_folder("linux", &with_local).unwrap(),
        home.join(".config").join("crush")
    );
    let relative = env(&[("HOME", home), ("LOCALAPPDATA", Path::new("rel"))]);
    assert_eq!(
        crush_folder("windows", &relative).unwrap(),
        home.join("AppData").join("Local").join("crush")
    );
    assert!(crush_folder("linux", &env(&[])).is_err());
}

#[test]
fn the_recipe_starts_crush_in_a_terminal() {
    assert_eq!(
        recipe(),
        json!({"client": "Crush", "kind": "terminal", "program": "crush", "args": []})
    );
}
