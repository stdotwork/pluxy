use pluxy_transactions::{backup_operations, pin_schema};
use serde_json::{json, Value};

const SAVING: &str =
    "Saving replaces the file; an edit made in the same instant by another program may be lost.";

pub struct Shape<'a> {
    pub id: &'a str,
    pub targets: usize,
    pub adopts: &'a [&'a str],
    pub writes: &'a [&'a str],
    pub pinned: &'a [&'a str],
    pub reads: &'a [&'a str],
}

pub fn operation(manifest: &Value, id: &str) -> Value {
    manifest["app"]["operations"]
        .as_array()
        .unwrap()
        .iter()
        .find(|o| o["id"] == id)
        .cloned()
        .unwrap_or_else(|| panic!("no operation {id}"))
}

pub fn check(manifest_json: &str, shape: &Shape) {
    let manifest: Value = serde_json::from_str(manifest_json).unwrap();
    assert_eq!(manifest["id"], shape.id);
    assert!(
        manifest["app"].get("exports").is_none(),
        "no other package may preview files or write the settings"
    );
    let operations = manifest["app"]["operations"].as_array().unwrap();
    for o in operations {
        let secrets = o.get("secrets").cloned().unwrap_or(Value::Null);
        if o["id"] == "apply" {
            assert_eq!(secrets, json!({"key": "value"}));
        } else {
            assert!(secrets.is_null(), "{} takes a secret", o["id"]);
        }
    }
    let renewals = |id: &str| {
        operation(&manifest, id)["input_schema"]["properties"]["renewal"]["enum"].clone()
    };
    assert_eq!(renewals("apply"), json!(["plan", "renew"]));
    assert_eq!(renewals("clear"), json!(["undo"]));
    for id in shape.writes {
        let o = operation(&manifest, id);
        assert_eq!(o["effect"], "write", "{id}");
        assert!(o["description"].as_str().unwrap().ends_with(SAVING), "{id}");
    }
    for id in shape.adopts {
        assert_eq!(operation(&manifest, id)["effect"], "write", "{id}");
    }
    for id in shape.reads {
        assert_eq!(operation(&manifest, id)["effect"], "read", "{id}");
    }
    for id in shape.pinned.iter().chain(shape.adopts) {
        let targets = &operation(&manifest, id)["input_schema"]["properties"]["targets"];
        assert_eq!(targets["items"], pin_schema(), "{id}");
        assert_eq!(
            (targets["minItems"].clone(), targets["maxItems"].clone()),
            (json!(shape.targets), json!(shape.targets)),
            "{id}"
        );
        assert_eq!(
            operation(&manifest, id)["input_schema"]["additionalProperties"],
            false,
            "{id}"
        );
    }
    let backups: Vec<Value> = operations
        .iter()
        .filter(|o| o["id"].as_str().unwrap().starts_with("backup-"))
        .cloned()
        .collect();
    assert_eq!(backups, backup_operations(shape.targets));
}
