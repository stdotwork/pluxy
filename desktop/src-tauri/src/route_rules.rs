use crate::program::{CallError, Cancel, Hop};
use serde_json::Value;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

pub const MAX_CHAIN: usize = 5;

fn fail(code: &str, message: impl Into<String>) -> CallError {
    CallError {
        code: code.into(),
        message: message.into(),
        unknown: false,
    }
}

pub fn extend(chain: &[Hop], caller: &Hop, target: &str) -> Result<Vec<Hop>, CallError> {
    let id = caller.package().unwrap_or("main window");
    let mut chain = chain.to_vec();
    chain.push(caller.clone());
    if chain.iter().any(|h| h.package() == Some(target)) {
        let path: Vec<&str> = chain
            .iter()
            .map(|h| h.package().unwrap_or("main window"))
            .collect();
        return Err(fail(
            "permission",
            format!(
                "{id}'s call of {target} would go back into its own chain ({})",
                path.join(", ")
            ),
        ));
    }
    if chain.len() >= MAX_CHAIN {
        return Err(fail(
            "permission",
            format!("{id}'s call of {target} would make a chain longer than {MAX_CHAIN}"),
        ));
    }
    Ok(chain)
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Preparation {
    Page,
    Import,
    Main,
}

pub fn preparation(chain: &[Hop]) -> Preparation {
    match chain.first() {
        Some(Hop::Page { .. }) => Preparation::Page,
        _ if chain.iter().any(|h| matches!(h, Hop::Package { .. })) => Preparation::Import,
        _ => Preparation::Main,
    }
}

pub fn wait<T>(
    mut take: impl FnMut() -> Option<T>,
    cancel: &Cancel,
    within: Duration,
    withdraw: impl FnOnce(),
) -> Result<T, String> {
    let deadline = Instant::now() + within;
    loop {
        if let Some(r) = take() {
            return Ok(r);
        }
        if cancel.is_set() {
            withdraw();
            return Err("the call was cancelled while its native confirmation was open".into());
        }
        if Instant::now() > deadline {
            return Err("the native confirmation expired".into());
        }
        std::thread::sleep(Duration::from_millis(100));
    }
}

struct Inflight {
    caller: String,
    label: String,
    flag: Arc<AtomicBool>,
}

#[derive(Default)]
pub struct Routes {
    inflight: Mutex<Vec<Inflight>>,
    pub jobs: super::jobs::Jobs,
}

impl Routes {
    pub fn revoked(&self, caller: &str) {
        for i in self.inflight.lock().unwrap().iter() {
            if i.caller == caller {
                i.flag.store(true, Ordering::SeqCst);
            }
        }
    }

    pub fn page_closed(&self, label: &str) {
        for i in self.inflight.lock().unwrap().iter() {
            if i.label == label {
                i.flag.store(true, Ordering::SeqCst);
            }
        }
    }

    fn register(&self, caller: &str, label: &str) -> Arc<AtomicBool> {
        let flag = Arc::new(AtomicBool::new(false));
        self.inflight.lock().unwrap().push(Inflight {
            caller: caller.into(),
            label: label.into(),
            flag: Arc::clone(&flag),
        });
        flag
    }

    fn unregister(&self, flag: &Arc<AtomicBool>) {
        self.inflight
            .lock()
            .unwrap()
            .retain(|i| !Arc::ptr_eq(&i.flag, flag));
    }
}

pub fn page_call<G, R>(
    routes: &Routes,
    caller: &str,
    label: &str,
    target: &str,
    grant: impl FnOnce() -> Result<G, CallError>,
    run: impl FnOnce(G, Cancel) -> Result<R, CallError>,
) -> Result<R, CallError> {
    let flag = routes.register(caller, label);
    let r = grant().and_then(|g| {
        if flag.load(Ordering::SeqCst) {
            return Err(fail(
                "permission",
                format!("{caller}'s call of {target} was revoked"),
            ));
        }
        run(g, Cancel::default().with(&flag))
    });
    routes.unregister(&flag);
    if flag.load(Ordering::SeqCst) {
        return Err(fail(
            "permission",
            format!("{caller}'s call of {target} was revoked while it ran"),
        ));
    }
    r
}

pub fn stray_secret(
    input: &Value,
    secret_fields: &dyn Fn(&str) -> bool,
    carries: &dyn Fn(&str) -> bool,
) -> bool {
    fn walk(v: &Value, carries: &dyn Fn(&str) -> bool) -> bool {
        match v {
            Value::String(s) => carries(s),
            Value::Number(n) => carries(&n.to_string()),
            Value::Array(a) => a.iter().any(|x| walk(x, carries)),
            Value::Object(o) => o.iter().any(|(k, x)| carries(k) || walk(x, carries)),
            Value::Null | Value::Bool(_) => false,
        }
    }
    match input.as_object() {
        Some(o) => o
            .iter()
            .any(|(k, x)| carries(k) || (!secret_fields(k) && walk(x, carries))),
        None => walk(input, carries),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn a_secret_anywhere_but_its_secret_fields_is_found() {
        let secret = "sk-\"quoted\\-canary-42";
        let carries = |s: &str| s.contains(secret) || s.contains("12345678");
        let fields = |k: &str| k == "key";
        let found = |v: Value| stray_secret(&v, &fields, &carries);
        assert!(!found(json!({"key": secret, "note": "plain"})));
        assert!(found(json!({"note": secret})));
        assert!(found(
            json!({"a": {"b": [1, {"c": format!("x{secret}y")}]}})
        ));
        assert!(found(json!({"a": {secret: 1}})));
        assert!(found(json!({secret: "plain"})));
        assert!(found(json!([secret])));
        assert!(found(json!(secret)));
        assert!(found(json!({"n": 12345678})));
        assert!(found(json!({"a": {"key": secret}})));
        assert!(!found(
            json!({"a": {"key": "plain"}, "b": [true, null, 1.5]})
        ));
    }

    fn tool(id: &str) -> Hop {
        Hop::Package {
            id: id.into(),
            sha256: "ab".repeat(32),
            generation: 1,
        }
    }

    #[test]
    fn a_call_back_into_its_chain_or_past_the_longest_chain_is_refused() {
        let main = vec![Hop::Main];
        let c = extend(&main, &tool("pluxy/relay"), "pluxy/target").unwrap();
        assert_eq!(c, vec![Hop::Main, tool("pluxy/relay")]);
        let e = extend(&main, &tool("pluxy/relay"), "pluxy/relay").unwrap_err();
        assert!(
            e.code == "permission" && e.message.contains("own chain"),
            "{e}"
        );
        let deep = vec![Hop::Main, tool("pluxy/a"), tool("pluxy/b")];
        let e = extend(&deep, &tool("pluxy/c"), "pluxy/a").unwrap_err();
        assert!(e.message.contains("pluxy/a, pluxy/b, pluxy/c"), "{e}");
        let page = vec![Hop::Page {
            id: "pluxy/guide".into(),
            sha256: "cd".repeat(32),
            page: "page".into(),
        }];
        assert!(extend(&page, &tool("pluxy/relay"), "pluxy/guide").is_err());
        let three = vec![Hop::Main, tool("pluxy/a"), tool("pluxy/b")];
        assert_eq!(
            extend(&three, &tool("pluxy/c"), "pluxy/d").unwrap().len(),
            4
        );
        let four = vec![Hop::Main, tool("pluxy/a"), tool("pluxy/b"), tool("pluxy/c")];
        let e = extend(&four, &tool("pluxy/d"), "pluxy/e").unwrap_err();
        assert!(e.message.contains("longer than 5"), "{e}");
    }

    #[test]
    fn only_the_windows_own_call_may_use_a_remembered_approval() {
        let page = Hop::Page {
            id: "pluxy/guide".into(),
            sha256: "cd".repeat(32),
            page: "page".into(),
        };
        assert_eq!(preparation(&[Hop::Main]), Preparation::Main);
        assert_eq!(preparation(std::slice::from_ref(&page)), Preparation::Page);
        assert_eq!(preparation(&[page, tool("pluxy/relay")]), Preparation::Page);
        assert_eq!(
            preparation(&[Hop::Main, tool("pluxy/relay")]),
            Preparation::Import
        );
        assert_eq!(
            preparation(&[Hop::Main, tool("pluxy/a"), tool("pluxy/b")]),
            Preparation::Import
        );
    }

    #[test]
    fn a_cancel_ends_the_wait_and_withdraws_the_confirmation() {
        let mut polls = 0;
        let r = wait(
            || {
                polls += 1;
                (polls == 3).then_some(7)
            },
            &Cancel::default(),
            Duration::from_secs(5),
            || panic!("withdrawn without a cancel"),
        );
        assert_eq!(r, Ok(7));
        let flag = Arc::new(AtomicBool::new(false));
        let cancel = Cancel::default().with(&flag);
        let set = Arc::clone(&flag);
        std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(150));
            set.store(true, Ordering::SeqCst);
        });
        let withdrawn = AtomicBool::new(false);
        let started = Instant::now();
        let r: Result<(), String> = wait(
            || None,
            &cancel,
            Duration::from_secs(5),
            || withdrawn.store(true, Ordering::SeqCst),
        );
        assert!(started.elapsed() < Duration::from_secs(2), "{r:?}");
        assert!(r.unwrap_err().contains("cancelled"));
        assert!(withdrawn.load(Ordering::SeqCst));
    }

    #[test]
    fn a_revocation_right_after_the_grant_stops_the_page_call() {
        let routes = Routes::default();
        let r = page_call(
            &routes,
            "pluxy/guide",
            "page-1",
            "pluxy/target",
            || Ok(()),
            |_, _| Ok("answer"),
        );
        assert_eq!(r.unwrap(), "answer");
        let ran = AtomicBool::new(false);
        let r = page_call(
            &routes,
            "pluxy/guide",
            "page-1",
            "pluxy/target",
            || {
                routes.revoked("pluxy/guide");
                Ok(())
            },
            |_, _| {
                ran.store(true, Ordering::SeqCst);
                Ok("answer")
            },
        );
        assert_eq!(r.unwrap_err().code, "permission");
        assert!(!ran.load(Ordering::SeqCst), "the revoked call ran");
        let r = page_call(
            &routes,
            "pluxy/guide",
            "page-1",
            "pluxy/target",
            || Ok(()),
            |_, cancel| {
                routes.revoked("pluxy/guide");
                assert!(cancel.is_set());
                Ok("answer")
            },
        );
        assert_eq!(r.unwrap_err().code, "permission");
        let r = page_call(
            &routes,
            "pluxy/guide",
            "page-1",
            "pluxy/target",
            || Ok(()),
            |_, _| {
                routes.revoked("pluxy/other");
                Ok("answer")
            },
        );
        assert_eq!(r.unwrap(), "answer");
    }
}
