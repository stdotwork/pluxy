use pluxy_program::Error;
use pluxy_transactions::Vault;
use serde_json::{json, Map, Value};
use std::cell::{Cell, RefCell};
use std::collections::BTreeMap;

#[derive(Default)]
pub struct Mem {
    backups: RefCell<BTreeMap<String, String>>,
    journals: RefCell<BTreeMap<String, Option<String>>>,
    next: Cell<u64>,
}

impl Vault for Mem {
    fn vault(&self, op: &str, f: Map<String, Value>) -> Result<Value, Error> {
        let s = |k: &str| f.get(k).and_then(Value::as_str).unwrap_or_default();
        let id = |p: &str| {
            self.next.set(self.next.get() + 1);
            format!("{p}-{}", self.next.get())
        };
        match op {
            "backup.put" => {
                let id = id("b");
                self.backups
                    .borrow_mut()
                    .insert(id.clone(), s("data").into());
                Ok(json!({"backup": id}))
            }
            "backup.get" => {
                let data = self.backups.borrow().get(s("backup")).cloned();
                let data = data.ok_or_else(|| Error::not_found("no backup"))?;
                Ok(json!({"backup": s("backup"), "label": "", "data": data}))
            }
            "journal.begin" => {
                let id = id("j");
                self.journals.borrow_mut().insert(id.clone(), None);
                Ok(json!({"journal": id}))
            }
            "journal.commit" | "journal.end" => {
                let outcome = if op == "journal.commit" {
                    "committed"
                } else {
                    s("outcome")
                };
                self.journals
                    .borrow_mut()
                    .insert(s("journal").into(), Some(outcome.into()));
                Ok(json!({"journal": s("journal"), "outcome": outcome}))
            }
            _ => Err(Error::unsupported(op.to_string())),
        }
    }
}
