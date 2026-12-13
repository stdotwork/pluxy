use crate::config_of;
use pluxy_program::Error;
use pluxy_setup::pinned_read;
use pluxy_transactions::sha256_of;
use serde_json::{json, Value};
use std::cell::Cell;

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
            read_of(b"a: 1\n", b"a: 2\n")
        } else {
            read_of(b"a: 2\n", b"a: 2\n")
        })
    })
    .unwrap();
    assert_eq!((n.get(), bytes.unwrap()), (2, b"a: 2\n".to_vec()));
    let e = pinned_read(crate::CHANGED, || Ok(read_of(b"a: 1\n", b"a: 2\n"))).unwrap_err();
    assert!(e.message.contains("changed while it was read"), "{e}");
}

#[test]
fn a_file_aider_would_not_take_is_reported_refused_not_failed() {
    let v = config_of(Some(b"model: [a]\n"), None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("model"), "{v}");
    let v = config_of(Some(b"a:\n\tb: 1\n"), None);
    assert_eq!(v["state"], "refused");
    assert!(v["reason"].as_str().unwrap().contains("YAML"), "{v}");
    assert_eq!(config_of(None, None)["state"], "not-configured");
}

#[test]
fn the_recipe_starts_aider_in_a_terminal() {
    assert_eq!(
        crate::recipe(),
        json!({"client": "Aider", "kind": "terminal", "program": "aider", "args": []})
    );
}
