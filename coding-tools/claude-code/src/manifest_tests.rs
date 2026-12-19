use pluxy_setup::shape::{self, Shape};

const MANIFEST: &str = include_str!("../pluxy-extension.json");

#[test]
fn the_manifest_has_the_setup_tools_standard_shape() {
    shape::check(
        MANIFEST,
        &Shape {
            id: "pluxy/claude-code",
            targets: 1,
            adopts: &["adopt"],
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
