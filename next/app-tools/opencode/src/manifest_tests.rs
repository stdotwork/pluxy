use pluxy_setup::shape::{self, Shape};
use serde_json::{json, Value};

const MANIFEST: &str = include_str!("../pluxy-extension.json");

fn manifest() -> Value {
    serde_json::from_str(MANIFEST).unwrap()
}

fn operation(id: &str) -> Value {
    shape::operation(&manifest(), id)
}

#[test]
fn apply_takes_at_most_the_models_the_tool_writes() {
    let models = &operation("apply")["input_schema"]["properties"]["models"];
    assert_eq!(models["maxItems"], json!(crate::config::MODELS_MAX));
}

#[test]
fn the_manifest_has_the_setup_tools_standard_shape() {
    shape::check(
        MANIFEST,
        &Shape {
            id: "pluxy/opencode",
            targets: 1,
            writes: &["apply", "clear", "restore"],
            pinned: &["apply", "clear", "restore"],
            reads: &["preview", "status", "recipe"],
        },
    );
}
