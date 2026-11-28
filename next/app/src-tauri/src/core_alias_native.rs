use super::admission::{press, require, settle, start};
use super::routing::showing;
use super::vault::{dialog_with, settle_unasked};
use super::{eval, log, wait_for};
use crate::App;
use serde_json::{json, Value};
use std::time::Duration;
use tauri::{AppHandle, Manager, Webview};

const ACCOUNT: &str = "alias-login-1";
const MODEL: &str = "server-error";
const ALIAS: &str = "claude-opus-5-fake";
const ARMED: Duration = Duration::from_millis(1300);

pub(crate) fn run(app: &AppHandle, main: &Webview) -> Result<(), String> {
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("core alias {name}: {e}"));
    let caller = app.state::<App>().conn.lock().unwrap().caller();
    let served = |name: &str| -> Option<Vec<Value>> {
        caller.call("GET", "/models", None).body?["models"]
            .as_array()?
            .iter()
            .find(|m| m["id"] == name)
            .and_then(|m| m["accounts"].as_array().cloned())
    };
    let aliases = || -> Value {
        caller
            .call("GET", "/accounts", None)
            .body
            .and_then(|b| {
                b["accounts"]
                    .as_array()?
                    .iter()
                    .find(|a| a["id"] == ACCOUNT)
                    .map(|a| a["model_alias"].clone())
            })
            .unwrap_or(json!("no such account"))
    };
    let input = json!({"model": MODEL, "alias": ALIAS});
    let ask = |cancel: bool| -> Result<Value, String> {
        let slot = start(main, "core_alias_create", input.clone())?;
        wait_for("the alias's native confirmation", || {
            if showing() {
                return Some(Ok(()));
            }
            eval(
                main,
                &format!("window.__pluxyAdmission?.[{}] ?? null", json!(slot)),
            )
            .filter(|v| !v.is_null())
            .map(|r| Err(format!("core_alias_create answered without asking: {r}")))
        })??;
        dialog_with(app, &[ALIAS, MODEL, ACCOUNT, "Restore backup"])?;
        if cancel {
            press("alt+c")?;
        } else {
            std::thread::sleep(ARMED);
            press("alt+o")?;
        }
        settle(main, &slot)
    };
    let mut out = json!({});

    step(
        "account",
        (|| {
            let body = json!({"id": ACCOUNT, "extension": "test/alpha", "method": "api_key",
                "input": {"api_key": crate::managed::random_key()}});
            let r = caller.call("POST", "/accounts", Some(&body));
            require(
                r.status == 202,
                format!("core did not take the login account: {r:?}"),
            )?;
            wait_for("core serving the model on the login account", || {
                served(MODEL).filter(|a| a == &[json!(ACCOUNT)])
            })?;
            require(
                aliases().is_null() && served(ALIAS).is_none(),
                format!("the login account starts with an alias: {}", aliases()),
            )
        })(),
    )?;

    step(
        "cancel",
        (|| {
            let r = ask(true)?;
            require(
                r["ok"] == false && r["error"] == "cancelled",
                format!("a cancelled alias went ahead: {r}"),
            )?;
            require(
                aliases().is_null() && served(ALIAS).is_none(),
                "a cancelled alias changed core",
            )
        })(),
    )?;

    step(
        "confirm",
        (|| {
            let r = ask(false)?;
            require(
                r["ok"] == true
                    && r["value"]["accounts"] == json!([ACCOUNT])
                    && r["value"]["config_accounts"] == json!([]),
                format!("the confirmed alias: {r}"),
            )?;
            require(
                aliases() == json!([{"name": MODEL, "alias": ALIAS, "fork": true}]),
                format!("the account's model_alias: {}", aliases()),
            )?;
            require(
                served(ALIAS).is_some_and(|a| a.contains(&json!(ACCOUNT)))
                    && served(MODEL).is_some_and(|a| a.contains(&json!(ACCOUNT))),
                "core does not serve the alias and the model on the account",
            )?;
            out["confirmed"] = r["value"].clone();
            Ok(())
        })(),
    )?;

    step(
        "again",
        (|| {
            let slot = start(main, "core_alias_create", input.clone())?;
            let r = settle_unasked(main, &slot)?;
            require(
                r["ok"] == true && r["value"]["already"] == true,
                format!("an alias core already serves: {r}"),
            )
        })(),
    )?;

    out["passed"] = json!(true);
    log("core_alias", out);
    Ok(())
}
