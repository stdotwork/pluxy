use pluxy_setup::shape::{self, Shape};
use serde_json::Value;

const MANIFEST: &str = include_str!("../pluxy-extension.json");

fn operation(id: &str) -> Value {
    shape::operation(&serde_json::from_str(MANIFEST).unwrap(), id)
}

#[test]
fn the_manifest_has_the_setup_tools_standard_shape() {
    shape::check(
        MANIFEST,
        &Shape {
            id: "pluxy/crush-setup",
            targets: 1,
            adopts: &[],
            writes: &["apply", "clear", "restore"],
            pinned: &["apply", "clear", "restore"],
            reads: &["preview", "status", "recipe"],
        },
    );
}

#[test]
fn folders_is_a_write_that_names_the_folder_it_makes() {
    let folders = operation("folders");
    assert_eq!(folders["effect"], "write");
    for op in [&folders, &operation("preview")] {
        let hint = op["description"].as_str().unwrap();
        assert!(hint.contains("~/.config/crush"));
        assert!(!hint.contains("local application data"));
    }
    assert!(folders["input_schema"]["properties"].is_null());
}
