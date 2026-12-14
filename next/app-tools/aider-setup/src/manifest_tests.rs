use pluxy_setup::shape::{self, Shape};

const MANIFEST: &str = include_str!("../pluxy-extension.json");

#[test]
fn the_manifest_has_the_setup_tools_standard_shape() {
    shape::check(
        MANIFEST,
        &Shape {
            id: "pluxy/aider-setup",
            targets: 1,
            adopts: &[],
            writes: &["apply", "clear", "restore"],
            pinned: &["apply", "clear", "restore"],
            reads: &["preview", "status", "recipe"],
        },
    );
}
