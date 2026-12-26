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
            id: "pluxy/gemini-setup",
            targets: 2,
            adopts: &[],
            writes: &[
                "apply",
                "clear",
                "restore",
                "agent-tools-apply",
                "agent-tools-clear",
            ],
            pinned: &["apply", "clear", "restore"],
            reads: &["preview", "status", "recipe"],
        },
    );
}

#[test]
fn folders_is_a_write_that_names_the_folder_it_makes() {
    let folders = operation("folders");
    assert_eq!(folders["effect"], "write");
    assert!(folders["description"]
        .as_str()
        .unwrap()
        .contains("~/.gemini"));
    assert!(folders["input_schema"]["properties"].is_null());
}

#[test]
fn preview_returns_the_fields_its_manifest_requires() {
    let dir = std::env::temp_dir().join(format!("gemini-preview-{}", std::process::id()));
    std::fs::create_dir(&dir).unwrap();
    let vault = pluxy_setup::test_vault::Mem::default();
    let tx = pluxy_transactions::Transactions::new(&vault, dir.join("data"));
    let targets = crate::FILES.map(|name| serde_json::json!({"file": dir.join(name)}));
    let preview = crate::preview(&tx, &serde_json::json!({"targets": targets})).unwrap();
    std::fs::remove_dir_all(dir).unwrap();
    let op = operation("preview");
    let required = op["output_schema"]["required"].as_array().unwrap();
    for key in required {
        assert!(
            preview.get(key.as_str().unwrap()).is_some(),
            "missing {key}"
        );
    }
    assert!(required.contains(&serde_json::json!("settings")));
    assert_eq!(preview["settings"]["state"], "not-configured");
}
