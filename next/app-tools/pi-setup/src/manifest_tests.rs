use pluxy_setup::shape::{self, Shape};
use pluxy_transactions::pin_schema;
use serde_json::{json, Value};

const MANIFEST: &str = include_str!("../pluxy-extension.json");

fn manifest() -> Value {
    serde_json::from_str(MANIFEST).unwrap()
}

fn operation(id: &str) -> Value {
    shape::operation(&manifest(), id)
}

#[test]
fn update_writes_only_the_plugin_folder_and_asks() {
    let o = operation("update");
    assert_eq!(o["effect"], "write");
    assert_eq!(o["input_schema"]["required"], json!(["targets", "plugin"]));
}

#[test]
fn update_and_uninstall_carry_the_plugins_pin() {
    assert_eq!(
        operation("update")["input_schema"]["properties"]["plugin"],
        pin_schema()
    );
    let mut nullable = pin_schema();
    nullable["type"] = json!(["object", "null"]);
    let o = operation("uninstall");
    assert_eq!(o["input_schema"]["properties"]["plugin"], nullable);
    assert_eq!(o["input_schema"]["required"], json!(["targets", "plugin"]));
}

#[test]
fn the_manifest_has_the_setup_tools_standard_shape() {
    shape::check(
        MANIFEST,
        &Shape {
            id: "pluxy/pi-setup",
            targets: 3,
            adopts: &[],
            writes: &[
                "apply",
                "uninstall",
                "clear",
                "restore",
                "agent-tools-apply",
                "agent-tools-clear",
            ],
            pinned: &["apply", "update", "uninstall", "clear", "restore"],
            reads: &["preview", "status", "recipe"],
        },
    );
}
