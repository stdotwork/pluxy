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
fn the_apply_schema_matches_what_the_tool_accepts() {
    let i = &operation("apply")["input_schema"];
    assert_eq!(
        i["properties"]["models"]["maxItems"],
        json!(crate::MODELS_MAX)
    );
    assert_eq!(
        i["properties"]["models"]["items"]["additionalProperties"],
        false
    );
}

#[test]
fn the_recipe_starts_the_installed_grok_or_the_one_on_path() {
    let want = |program: &str| json!({"client": "Grok Build", "kind": "terminal", "program": program, "args": []});
    for os in ["linux", "macos", "windows"] {
        assert_eq!(crate::recipe(os, None), want("grok"), "{os}");
    }
    let home = std::env::temp_dir().join(format!("grok-setup-recipe-{}", std::process::id()));
    let bin = home.join(".grok").join("bin");
    std::fs::create_dir_all(&bin).unwrap();
    assert_eq!(crate::recipe("linux", Some(&home)), want("grok"));
    let (grok, exe) = (bin.join("grok"), bin.join("grok.exe"));
    std::fs::write(&grok, "#!/bin/sh\n").unwrap();
    std::fs::write(&exe, "MZ").unwrap();
    #[cfg(unix)]
    {
        assert_eq!(crate::recipe("linux", Some(&home)), want("grok"));
        use std::os::unix::fs::PermissionsExt;
        for p in [&grok, &exe] {
            std::fs::set_permissions(p, std::fs::Permissions::from_mode(0o755)).unwrap();
        }
    }
    let unix = if cfg!(unix) {
        grok.to_str().unwrap()
    } else {
        "grok"
    };
    assert_eq!(crate::recipe("linux", Some(&home)), want(unix));
    assert_eq!(crate::recipe("macos", Some(&home)), want(unix));
    assert_eq!(
        crate::recipe("windows", Some(&home)),
        want(exe.to_str().unwrap())
    );
    std::fs::remove_dir_all(&home).unwrap();
}

#[test]
fn the_manifest_has_the_setup_tools_standard_shape() {
    shape::check(
        MANIFEST,
        &Shape {
            id: "pluxy/grok-setup",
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
    assert!(folders["description"].as_str().unwrap().contains("~/.grok"));
    assert!(folders["input_schema"]["properties"].is_null());
}
