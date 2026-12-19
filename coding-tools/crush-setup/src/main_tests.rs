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
fn the_folder_follows_crush_global_config_then_xdg_config_home_then_dot_config_on_every_system() {
    let (home, global, xdg) = if cfg!(windows) {
        (Path::new(r"C:\h"), Path::new(r"C:\g"), Path::new(r"C:\x"))
    } else {
        (Path::new("/h"), Path::new("/g"), Path::new("/x"))
    };
    assert_eq!(
        crush_folder(&env(&[("HOME", home)])).unwrap(),
        home.join(".config").join("crush")
    );
    assert_eq!(
        crush_folder(&env(&[("HOME", home), ("XDG_CONFIG_HOME", xdg)])).unwrap(),
        xdg.join("crush")
    );
    assert_eq!(
        crush_folder(&env(&[
            ("HOME", home),
            ("XDG_CONFIG_HOME", xdg),
            ("CRUSH_GLOBAL_CONFIG", global)
        ]))
        .unwrap(),
        global
    );
    for name in ["XDG_CONFIG_HOME", "CRUSH_GLOBAL_CONFIG"] {
        let e = crush_folder(&env(&[("HOME", home), (name, Path::new("rel"))])).unwrap_err();
        assert!(
            e.message
                .contains(&format!("{name} must be an absolute path")),
            "{e}"
        );
    }
    assert!(crush_folder(&env(&[])).is_err());
}

#[test]
fn the_recipe_starts_crush_in_a_terminal() {
    assert_eq!(
        recipe(),
        json!({"client": "Crush", "kind": "terminal", "program": "crush", "args": []})
    );
}
