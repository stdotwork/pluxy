use super::tests::{pins, Mem, Tmp};
use super::*;

struct Asks<'a>(&'a Mem, Renewal);

impl Vault for Asks<'_> {
    fn vault(&self, op: &str, f: Map<String, Value>) -> Result<Value, Error> {
        self.0.vault(op, f)
    }

    fn renewal(&self) -> Option<Renewal> {
        Some(self.1)
    }
}

struct Tool {
    mem: Mem,
    tmp: Tmp,
    file: PathBuf,
}

const MINE: &str = "{\n  \"theme\": \"dark\"\n}\n";

impl Tool {
    fn connected(recipe: Value) -> Tool {
        let tmp = Tmp::new();
        let file = tmp.put("settings.json", MINE);
        let tool = Tool {
            mem: Mem::default(),
            tmp,
            file,
        };
        tool.write(&tool.mem, &recipe).unwrap();
        tool
    }

    fn data(&self) -> PathBuf {
        self.tmp.at("data")
    }

    fn pins(&self) -> Vec<Pin> {
        let tx = Transactions::new(&self.mem, self.data());
        pins(&tx, "s", &[Selection::File(self.file.clone())])
    }

    fn write(&self, vault: &dyn Vault, recipe: &Value) -> Result<Value, Error> {
        Transactions::new(vault, self.data()).apply(
            "s",
            &self.pins(),
            &|_, _, before| {
                let mut v = before.map_or(Ok(json!({})), Json::parse)?;
                for (k, x) in recipe.as_object().unwrap() {
                    v[k] = x.clone();
                }
                Json::render(&v).map(Some)
            },
            &Json,
            &mut |_| {},
        )
    }

    fn ask(&self, renewal: Renewal, recipe: &Value) -> Result<Value, Error> {
        self.write(&Asks(&self.mem, renewal), recipe)
    }

    fn undo(&self) -> Result<Value, Error> {
        Transactions::new(&Asks(&self.mem, Renewal::Undo), self.data()).clear(
            "s",
            &self.pins(),
            &Json,
            &mut |_| {},
        )
    }

    fn clear(&self) {
        Transactions::new(&self.mem, self.data())
            .clear("s", &self.pins(), &Json, &mut |_| {})
            .unwrap();
    }

    fn text(&self) -> String {
        std::fs::read_to_string(&self.file).unwrap()
    }

    fn edit(&self, from: &str, to: &str) {
        let text = self.text();
        assert!(text.contains(from), "{text}");
        std::fs::write(&self.file, text.replace(from, to)).unwrap();
    }
}

#[test]
fn a_plan_names_each_change_and_writes_nothing() {
    let t = Tool::connected(json!({"window": 200, "gone": 1, "api_key": "k-one"}));
    let (file, state) = (
        t.text(),
        std::fs::read(t.data().join("transactions.json")).unwrap(),
    );
    let backups = t.mem.backups.borrow().len();
    let next = json!({"window": 1000, "gone": 1, "added": true, "api_key": "k-two"});
    let p = t.ask(Renewal::Plan, &next).unwrap();
    assert_eq!(
        (&p["known"], &p["safe"], &p["due"]),
        (&json!(true), &json!(true), &json!(true))
    );
    let changes = p["files"][0]["changes"].as_array().unwrap();
    assert!(changes.contains(&json!({"path": ["window"], "kind": "changes", "ours": true, "due": true, "from": 200, "to": 1000})));
    assert!(changes.contains(&json!({"path": ["added"], "kind": "adds", "ours": true, "due": true, "from": null, "to": true})));
    assert!(changes.contains(&json!({"path": ["api_key"], "kind": "changes", "ours": true, "due": true, "from": null, "to": null})));
    assert_eq!(changes.len(), 3);
    assert_eq!(t.text(), file);
    assert_eq!(
        std::fs::read(t.data().join("transactions.json")).unwrap(),
        state
    );
    assert_eq!(t.mem.backups.borrow().len(), backups);
}

#[test]
fn a_plan_knows_what_the_person_wrote() {
    let t = Tool::connected(json!({"window": 200, "model": "a"}));
    t.edit("\"a\"", "\"mine\"");
    let same = t
        .ask(Renewal::Plan, &json!({"window": 200, "model": "a"}))
        .unwrap();
    assert_eq!(
        (&same["safe"], &same["due"]),
        (&json!(false), &json!(false))
    );
    let newer = t
        .ask(Renewal::Plan, &json!({"window": 300, "model": "a"}))
        .unwrap();
    assert_eq!(
        (&newer["safe"], &newer["due"]),
        (&json!(false), &json!(true))
    );
    let theirs = t
        .ask(
            Renewal::Plan,
            &json!({"window": 200, "model": "mine", "theme": "light"}),
        )
        .unwrap();
    assert_eq!(theirs["safe"], json!(false), "{theirs}");
}

#[test]
fn a_file_pluxy_has_no_record_of_is_not_known() {
    let t = Tool::connected(json!({"window": 200}));
    t.clear();
    let p = t.ask(Renewal::Plan, &json!({"window": 300})).unwrap();
    assert_eq!((&p["known"], &p["safe"]), (&json!(false), &json!(false)));
}

#[test]
fn undoing_a_renewal_keeps_later_edits_and_clearing_still_puts_the_first_file_back() {
    let t = Tool::connected(json!({"window": 200}));
    let connected = t.text();
    t.ask(Renewal::Renew, &json!({"window": 1000, "added": true}))
        .unwrap();
    assert!(t.text().contains("1000"));
    t.undo().unwrap();
    assert_eq!(t.text(), connected);
    assert_eq!(t.undo().unwrap()["changed"], json!([]));

    t.ask(Renewal::Renew, &json!({"window": 1000, "added": true}))
        .unwrap();
    t.edit("\"dark\"", "\"light\"");
    t.undo().unwrap();
    assert_eq!(t.text(), connected.replace("dark", "light"));
    t.clear();
    assert_eq!(t.text(), MINE.replace("dark", "light"));

    let t = Tool::connected(json!({"window": 200}));
    t.ask(Renewal::Renew, &json!({"window": 1000})).unwrap();
    t.clear();
    assert_eq!(t.text(), MINE);
    assert!(t.mem.backups.borrow().is_empty());
}

#[test]
fn only_the_last_renewal_is_undone_and_a_connect_ends_it() {
    let t = Tool::connected(json!({"window": 1}));
    t.ask(Renewal::Renew, &json!({"window": 2})).unwrap();
    t.ask(Renewal::Renew, &json!({"window": 3})).unwrap();
    t.undo().unwrap();
    assert!(t.text().contains("\"window\": 2"));
    t.ask(Renewal::Renew, &json!({"window": 3})).unwrap();
    t.write(&t.mem, &json!({"window": 4})).unwrap();
    assert_eq!(t.undo().unwrap()["changed"], json!([]));
    assert!(t.text().contains("\"window\": 4"));
}

#[test]
fn a_renewal_the_vault_refuses_changes_nothing() {
    for left in 0..6 {
        let t = Tool::connected(json!({"window": 200}));
        let connected = t.text();
        let kept = t.mem.backups.borrow().len();
        t.mem.puts_left.set(Some(left));
        let r = t.ask(Renewal::Renew, &json!({"window": 1000}));
        t.mem.puts_left.set(None);
        if r.is_ok() {
            continue;
        }
        assert_eq!(t.text(), connected, "{left}");
        assert_eq!(t.mem.backups.borrow().len(), kept, "{left}");
        t.clear();
        assert_eq!(t.text(), MINE);
    }
}
