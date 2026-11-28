use crate::client_keys::{connected, fresh};
use crate::conn::Caller;
use serde_json::{json, Value};
use std::time::{Duration, Instant};
use tauri::AppHandle;

const LISTED_WITHIN: Duration = Duration::from_secs(5);

#[derive(Debug, PartialEq)]
pub struct Plan {
    pub accounts: Vec<(String, Value)>,
    pub have: Vec<String>,
    pub config: Vec<String>,
}

impl Plan {
    fn ids(&self) -> Vec<String> {
        self.accounts.iter().map(|(id, _)| id.clone()).collect()
    }
}

fn name_ok(s: &str) -> bool {
    !s.is_empty() && s.len() <= 256 && s.bytes().all(|b| b.is_ascii_graphic())
}

fn serving(models: &Value, name: &str) -> Option<Vec<String>> {
    let m = models["models"]
        .as_array()?
        .iter()
        .find(|m| m["id"] == name)?;
    let mut ids: Vec<String> = vec![];
    for id in m["accounts"].as_array().into_iter().flatten() {
        if let Some(id) = id.as_str().filter(|id| !id.is_empty()) {
            if !ids.iter().any(|i| i == id) {
                ids.push(id.to_string());
            }
        }
    }
    Some(ids)
}

pub fn plan(model: &str, alias: &str, models: &Value, accounts: &Value) -> Result<Plan, String> {
    if !name_ok(model) || !name_ok(alias) {
        return Err("a model and its alias are names of 1 to 256 characters with no spaces".into());
    }
    if alias.eq_ignore_ascii_case(model) {
        return Err(format!(
            "{alias} is the model's own name: no alias is needed"
        ));
    }
    let serves =
        serving(models, model).ok_or_else(|| format!("core serves no model named {model}"))?;
    let views = accounts["accounts"].as_array().cloned().unwrap_or_default();
    let mut p = Plan {
        accounts: vec![],
        have: vec![],
        config: vec![],
    };
    for id in &serves {
        let Some(v) = views.iter().find(|a| a["id"] == id.as_str()) else {
            continue;
        };
        if v["source"] != "login" {
            p.config.push(id.clone());
            continue;
        }
        let rules = v["model_alias"].as_array().cloned().unwrap_or_default();
        let named = |r: &Value| {
            r["alias"]
                .as_str()
                .is_some_and(|a| a.eq_ignore_ascii_case(alias))
        };
        match rules.iter().find(|r| named(r)) {
            Some(r)
                if r["alias"] == alias
                    && r["name"]
                        .as_str()
                        .is_some_and(|n| n.eq_ignore_ascii_case(model)) =>
            {
                p.have.push(id.clone())
            }
            Some(r) => {
                return Err(format!(
                    "account {id} already has the alias {} for {}: choose another alias",
                    r["alias"].as_str().unwrap_or_default(),
                    r["name"].as_str().unwrap_or_default()
                ))
            }
            None => p.accounts.push((id.clone(), v["model_alias"].clone())),
        }
    }
    if p.accounts.is_empty() && p.have.is_empty() {
        if p.config.is_empty() {
            return Err(format!("core lists no account serving {model}"));
        }
        return Err(format!(
            "{model} is served only by accounts set in core's config ({}): add the alias to their model_alias there",
            p.config.join(", ")
        ));
    }
    if let Some(on) = serving(models, alias) {
        if on.iter().any(|a| !p.have.contains(a)) {
            return Err(format!(
                "core already serves {alias} (on {}): choose another alias",
                on.join(", ")
            ));
        }
    }
    Ok(p)
}

fn shown(ids: &[String]) -> String {
    ids.iter()
        .map(|id| crate::conn::shown_path(id))
        .collect::<Vec<_>>()
        .join(", ")
}

fn summary(origin: &str, model: &str, alias: &str, p: &Plan) -> String {
    let which = if p.accounts.len() == 1 {
        "its account"
    } else {
        "its accounts"
    };
    let list = shown(&p.ids());
    let mut s = format!(
        "Add the model alias {alias} on the pluxy at {origin}: requests for {alias} go to {model} on {which} {list}, added by login. {model} keeps its own name."
    );
    if !p.config.is_empty() {
        s.push_str(&format!(
            " The accounts set in pluxy's config file that serve {model} ({}) are not changed: add the alias there.",
            shown(&p.config)
        ));
    }
    s.push_str(" Clear and Restore backup leave this alias in pluxy; remove it in the account's settings on pluxy's Accounts page.");
    s
}

fn segment(id: &str) -> String {
    id.bytes()
        .map(|b| match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'.' | b'_' | b'~' => {
                (b as char).to_string()
            }
            _ => format!("%{b:02X}"),
        })
        .collect()
}

fn why(r: &crate::client::Reply) -> String {
    r.error
        .as_ref()
        .map(|e| e.message.clone())
        .unwrap_or_else(|| format!("core answered {}", r.status))
}

fn get(caller: &Caller, path: &str) -> Result<Value, String> {
    let r = caller.call("GET", path, None);
    match (r.status, r.body.as_ref()) {
        (200, Some(b)) => Ok(b.clone()),
        _ => Err(format!("core did not answer GET {path}: {}", why(&r))),
    }
}

fn lists(caller: &Caller) -> Result<(Value, Value), String> {
    Ok((get(caller, "/models")?, get(caller, "/accounts")?))
}

fn put_back(caller: &Caller, done: &[(String, Value)]) -> Vec<String> {
    done.iter()
        .filter(|(id, list)| {
            let body = json!({ "model_alias": list });
            let path = format!("/accounts/{}", segment(id));
            caller.call("PATCH", &path, Some(&body)).status != 200
        })
        .map(|(id, _)| id.clone())
        .collect()
}

fn view(model: &str, alias: &str, p: &Plan, already: bool) -> Value {
    let mut on = p.have.clone();
    on.extend(p.ids());
    json!({"model": model, "alias": alias, "accounts": on, "config_accounts": p.config, "already": already})
}

const AGAIN: &str = "Create the alias again.";

pub fn create(app: &AppHandle, model: &str, alias: &str) -> Result<Value, String> {
    let (model, alias) = (model.trim(), alias.trim());
    let (pin, target) = connected(app)?;
    let (models, accounts) = lists(&fresh(app, &pin, AGAIN)?)?;
    let asked = plan(model, alias, &models, &accounts)?;
    if asked.accounts.is_empty() {
        return Ok(view(model, alias, &asked, true));
    }
    let what = summary(&target.origin, model, alias, &asked);
    if !crate::confirmation::confirm_app(app, what, pin.revision)? {
        return Err("cancelled".into());
    }
    write(fresh(app, &pin, AGAIN), model, alias, &asked, LISTED_WITHIN)
}

fn write(
    caller: Result<Caller, String>,
    model: &str,
    alias: &str,
    asked: &Plan,
    wait: Duration,
) -> Result<Value, String> {
    let caller = caller?;
    let (models, accounts) = lists(&caller)?;
    let now = plan(model, alias, &models, &accounts)?;
    if now.ids() != asked.ids() || now.config != asked.config {
        return Err(format!(
            "core's accounts changed while you were asked. {AGAIN}"
        ));
    }
    let mut done: Vec<(String, Value)> = vec![];
    for (id, list) in &now.accounts {
        let mut rules = list.as_array().cloned().unwrap_or_default();
        rules.push(json!({"name": model, "alias": alias, "fork": true}));
        let path = format!("/accounts/{}", segment(id));
        let r = caller.call("PATCH", &path, Some(&json!({ "model_alias": rules })));
        if r.status != 200 {
            return Err(undone(
                &caller,
                &done,
                format!("core did not add the alias to {id}: {}", why(&r)),
            ));
        }
        done.push((id.clone(), list.clone()));
    }
    let deadline = Instant::now() + wait;
    loop {
        let models = match get(&caller, "/models") {
            Ok(m) => m,
            Err(e) => {
                return Err(undone(
                    &caller,
                    &done,
                    format!("whether core serves {alias} could not be read ({e})"),
                ))
            }
        };
        if serving(&models, alias).is_some_and(|on| now.ids().iter().all(|id| on.contains(id))) {
            return Ok(view(model, alias, &now, false));
        }
        if Instant::now() > deadline {
            return Err(undone(
                &caller,
                &done,
                format!("core does not serve {alias} on {} with the alias added (a prefix those accounts are asked with, or an exclusion, may stop it)", now.ids().join(", ")),
            ));
        }
        std::thread::sleep(Duration::from_millis(200));
    }
}

fn undone(caller: &Caller, done: &[(String, Value)], e: String) -> String {
    if done.is_empty() {
        return e;
    }
    match put_back(caller, done).as_slice() {
        [] => format!("{e}; the alias was taken out again"),
        left => format!(
            "{e}; taking it out again failed on {}: remove the alias from their model_alias on core",
            left.join(", ")
        ),
    }
}

#[cfg(test)]
#[path = "core_aliases_tests.rs"]
pub(crate) mod tests;
