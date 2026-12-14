use pluxy_setup::shape::{self, Shape};
use serde_json::json;

const MANIFEST: &str = include_str!("../pluxy-extension.json");

#[test]
fn recipes_are_the_launchers_fields_only() {
    for t in ["cli", "app", "service"] {
        let r = crate::recipe(t, Some("/opt/codex-app")).unwrap();
        for k in r.as_object().unwrap().keys() {
            assert!(
                ["client", "kind", "program", "args", "cwd"].contains(&k.as_str()),
                "{t}: {k}"
            );
        }
    }
    let s = crate::recipe("service", None).unwrap();
    assert_eq!(s["program"], "codex");
    assert_eq!(s["args"], json!(["app-server", "daemon", "restart"]));
    assert_eq!(crate::recipe("cli", None).unwrap()["kind"], "terminal");
    assert_eq!(
        crate::recipe("app", Some("/opt/codex-app")).unwrap()["program"],
        "/opt/codex-app"
    );
    assert!(crate::recipe("app", None).is_err());
    assert!(crate::recipe("app", Some("codex-app")).is_err());
    assert!(crate::recipe("other", None).is_err());
}

#[test]
fn the_manifest_has_the_setup_tools_standard_shape() {
    shape::check(
        MANIFEST,
        &Shape {
            id: "pluxy/codex-setup",
            targets: 3,
            adopts: &["adopt"],
            writes: &[
                "apply",
                "clear",
                "restore",
                "agent-tools-apply",
                "agent-tools-clear",
            ],
            pinned: &["apply", "clear", "restore"],
            reads: &["preview", "import", "status", "recipe"],
        },
    );
}
