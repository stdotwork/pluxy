use crate::{gemini_folder, leaves, recipe, settings_of};
use pluxy_program::Error;
use pluxy_setup::pinned_read;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};
use std::cell::Cell;
use std::ffi::OsString;
use std::path::Path;

fn read_of(pinned: [&[u8]; 2], read: [&[u8]; 2]) -> (Value, [Option<Vec<u8>>; 2]) {
    (
        json!({"targets": [{"sha256": sha256_of(Some(pinned[0]))}, {"sha256": sha256_of(Some(pinned[1]))}]}),
        [Some(read[0].to_vec()), Some(read[1].to_vec())],
    )
}

#[test]
fn the_values_read_back_are_the_pinned_files_or_the_read_is_refused() {
    let n = Cell::new(0);
    let (_, [env, settings]) = pinned_read(crate::CHANGED, || {
        n.set(n.get() + 1);
        Ok::<_, Error>(if n.get() == 1 {
            read_of([b"A=1", b"{}"], [b"A=2", b"{}"])
        } else {
            read_of([b"A=2", b"{}"], [b"A=2", b"{}"])
        })
    })
    .unwrap();
    assert_eq!(
        (n.get(), env.unwrap(), settings.unwrap()),
        (2, b"A=2".to_vec(), b"{}".to_vec())
    );
    let e = pinned_read(crate::CHANGED, || {
        Ok(read_of([b"A=1", b"{}"], [b"A=2", b"{}"]))
    })
    .unwrap_err();
    assert!(e.message.contains("changed while it was read"), "{e}");
}

const CONNECTED_ENV: &[u8] = b"GEMINI_API_KEY=sk-1\nGOOGLE_GEMINI_BASE_URL=http://127.0.0.1:41999\nGEMINI_MODEL=gpt-6.1-sol\n";
const CONNECTED_SETTINGS: &[u8] =
    b"{\"security\":{\"auth\":{\"selectedType\":\"gemini-api-key\"}}}";

#[test]
fn the_state_needs_the_address_the_key_a_model_and_the_api_key_sign_in() {
    let state = |env: Option<&[u8]>, settings: Option<&[u8]>, base: Option<&str>| {
        settings_of(env, settings, base)["state"].clone()
    };
    assert_eq!(state(None, None, None), "not-configured");
    assert_eq!(state(Some(b"FOO=1\n"), Some(b"{}"), None), "not-configured");
    assert_eq!(
        state(Some(CONNECTED_ENV), Some(CONNECTED_SETTINGS), None),
        "configured"
    );
    assert_eq!(
        state(
            Some(CONNECTED_ENV),
            Some(CONNECTED_SETTINGS),
            Some("http://127.0.0.1:41999/")
        ),
        "configured"
    );
    assert_eq!(
        state(
            Some(CONNECTED_ENV),
            Some(CONNECTED_SETTINGS),
            Some("http://127.0.0.1:8317")
        ),
        "needs-update"
    );
    assert_eq!(state(Some(CONNECTED_ENV), None, None), "needs-update");
    assert_eq!(
        state(
            Some(CONNECTED_ENV),
            Some(b"{\"security\":{\"auth\":{\"selectedType\":\"oauth-personal\"}}}"),
            None
        ),
        "needs-update"
    );
    let no_key = b"GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:41999\nGEMINI_MODEL=m\n";
    assert_eq!(
        state(Some(no_key), Some(CONNECTED_SETTINGS), None),
        "needs-update"
    );
    let v = settings_of(Some(CONNECTED_ENV), Some(CONNECTED_SETTINGS), None);
    assert_eq!(
        (v["model"].clone(), v["key_set"].clone()),
        (json!("gpt-6.1-sol"), json!(true))
    );
    assert!(!v.to_string().contains("sk-1"));
}

#[test]
fn files_gemini_cli_would_not_take_are_reported_refused_not_failed() {
    let v = settings_of(Some(b"A=\"x\ny\"\n"), None, None);
    assert_eq!(v["state"], "refused");
    assert!(
        v["reason"].as_str().unwrap().contains("several lines"),
        "{v}"
    );
    let v = settings_of(None, Some(b"[1]"), None);
    assert_eq!(v["state"], "refused");
}

fn env(vars: &[(&str, &Path)]) -> impl Fn(&str) -> Option<OsString> {
    let vars: Vec<(String, OsString)> = vars
        .iter()
        .map(|(k, v)| (k.to_string(), v.as_os_str().to_owned()))
        .collect();
    move |k| vars.iter().find(|(n, _)| n == k).map(|(_, v)| v.clone())
}

#[test]
fn the_folder_is_dot_gemini_in_the_home_folder() {
    let home = if cfg!(windows) {
        Path::new(r"C:\h")
    } else {
        Path::new("/h")
    };
    assert_eq!(
        gemini_folder(&env(&[("HOME", home)])).unwrap(),
        home.join(".gemini")
    );
    assert!(gemini_folder(&env(&[])).is_err());
}

#[test]
fn gemini_cli_home_holds_the_dot_gemini_folder_as_gemini_cli_reads_it() {
    let (home, moved) = if cfg!(windows) {
        (Path::new(r"C:\h"), Path::new(r"C:\moved"))
    } else {
        (Path::new("/h"), Path::new("/moved"))
    };
    assert_eq!(
        gemini_folder(&env(&[("HOME", home), ("GEMINI_CLI_HOME", moved)])).unwrap(),
        moved.join(".gemini")
    );
    let e = gemini_folder(&env(&[
        ("HOME", home),
        ("GEMINI_CLI_HOME", Path::new("rel")),
    ]))
    .unwrap_err();
    assert!(
        e.message
            .contains("GEMINI_CLI_HOME must be an absolute path"),
        "{e}"
    );
}

#[test]
fn a_backup_diff_reads_both_files_by_name() {
    let env_names: Vec<String> = leaves(0, b"A=1\nB=2\n")
        .unwrap()
        .into_iter()
        .map(|(p, _)| p[0].clone())
        .collect();
    assert_eq!(env_names, ["A", "B"]);
    assert!(leaves(0, b"A=\"x\ny\"\n").is_none());
    assert_eq!(leaves(1, b"{\"a\": 1}").unwrap().len(), 1);
}

#[test]
fn the_recipe_starts_gemini_cli_in_a_terminal() {
    assert_eq!(
        recipe(),
        json!({"client": "Gemini CLI", "kind": "terminal", "program": "gemini", "args": []})
    );
}
