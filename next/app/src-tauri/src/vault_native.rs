#[cfg(target_os = "linux")]
use super::admission::x;
use super::admission::{dialog_text, ok, press, require, settle, start};
use super::key_entry_test::{clean_webview, watch};
use super::routing::{call, enable, install, showing, Page};
use super::{log, wait_for};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Webview};

const WRITER: &str = "pluxy/writer";
const EXEC: &str = "pluxy/exec";
const CONSUMER: &str = "pluxy/consumer";
const LABEL: &str = "fixture client key";
const REDACTED: &str = "[redacted]";

#[cfg(target_os = "linux")]
pub(super) fn type_key(title: &str, key: &str) -> Result<(), String> {
    let id = wait_for("the native secret entry", || {
        x(&["search", "--onlyvisible", "--name", &format!("^{title}$")])
            .ok()
            .and_then(|s| s.lines().last().map(String::from))
    })?;
    x(&["windowfocus", "--sync", &id])?;
    use std::io::Write;
    let mut child = std::process::Command::new("xdotool")
        .args(["type", "--clearmodifiers", "--file", "-"])
        .stdin(std::process::Stdio::piped())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .spawn()
        .map_err(|_| "could not start xdotool")?;
    child
        .stdin
        .take()
        .ok_or("no input pipe")?
        .write_all(key.as_bytes())
        .map_err(|_| "could not type the key")?;
    require(
        child.wait().map_err(|e| e.to_string())?.success(),
        "xdotool type failed",
    )?;
    x(&["key", "--clearmodifiers", "alt+o"]).map(|_| ())
}

#[cfg(not(target_os = "linux"))]
pub(super) fn type_key(title: &str, key: &str) -> Result<(), String> {
    use crate::key_entry::text;
    let app = super::admission::app()?;
    super::ui::wait_shown(app, title)?;
    super::ui::type_text(app, title, key)?;
    super::ui::press(app, title, super::key_entry_test::access(text::OK))
}

pub(super) fn dialog_with(app: &AppHandle, needles: &[&str]) -> Result<String, String> {
    let deadline = Instant::now() + Duration::from_secs(60);
    let mut last = String::new();
    while Instant::now() < deadline {
        if let Ok(t) = dialog_text(app) {
            if needles.iter().all(|n| t.contains(n)) {
                return Ok(t);
            }
            last = t;
        }
        std::thread::sleep(Duration::from_millis(200));
    }
    Err(format!(
        "no native confirmation naming {needles:?}; the last one said: {last}"
    ))
}

pub(super) fn settle_unasked(main: &Webview, slot: &str) -> Result<Value, String> {
    let deadline = Instant::now() + Duration::from_secs(60);
    loop {
        if let Some(r) = super::eval(
            main,
            &format!("window.__pluxyAdmission?.[{}] ?? null", json!(slot)),
        )
        .filter(|v| !v.is_null())
        {
            return Ok(r);
        }
        if showing() {
            press("alt+c")?;
            return Err("a native confirmation showed; the call should be refused first".into());
        }
        require(Instant::now() < deadline, "no answer")?;
        std::thread::sleep(Duration::from_millis(200));
    }
}

fn read(p: &Path) -> String {
    std::fs::read_to_string(p).unwrap_or_default()
}

fn apply(app: &AppHandle, main: &Webview, input: Value) -> Result<Value, String> {
    let slot = start(
        main,
        "program_call",
        json!({"package": WRITER, "op": "apply", "input": input}),
    )?;
    dialog_with(app, &["pluxy/writer apply", LABEL])?;
    press("alt+o")?;
    std::thread::sleep(Duration::from_millis(500));
    settle_unasked(main, &slot)
}

fn unasked<T>(f: impl FnOnce() -> T) -> (T, bool) {
    use std::sync::atomic::{AtomicBool, Ordering};
    use std::sync::Arc;
    let (stop, seen) = (
        Arc::new(AtomicBool::new(false)),
        Arc::new(AtomicBool::new(false)),
    );
    let watcher = {
        let (stop, seen) = (Arc::clone(&stop), Arc::clone(&seen));
        std::thread::spawn(move || {
            while !stop.load(Ordering::SeqCst) {
                if showing() {
                    seen.store(true, Ordering::SeqCst);
                    let _ = press("alt+c");
                }
                std::thread::sleep(Duration::from_millis(100));
            }
        })
    };
    let r = f();
    stop.store(true, Ordering::SeqCst);
    let _ = watcher.join();
    (r, seen.load(Ordering::SeqCst))
}

fn after_backoff(main: &Webview) -> Result<(), String> {
    let wait = wait_for("the writer's crash in its status", || {
        let status = ok(main, "program_status", json!({"package": WRITER})).ok()?;
        (status["state"] == "crashed").then(|| status["retry_in_ms"].as_u64().unwrap_or(0))
    })?;
    std::thread::sleep(Duration::from_millis(wait + 300));
    Ok(())
}

fn open_journals(main: &Webview) -> Result<Vec<Value>, String> {
    let status = ok(main, "program_status", json!({"package": WRITER}))?;
    Ok(status["journals"]
        .as_array()
        .map(|a| {
            a.iter()
                .filter(|j| j["outcome"].is_null())
                .cloned()
                .collect()
        })
        .unwrap_or_default())
}

fn forwarded(r: &Value) -> &Value {
    &r["value"]["answer"]
}

fn refused(r: &Value, says: &str, what: &str) -> Result<(), String> {
    let a = forwarded(r);
    require(
        r["ok"] == true
            && a["error"]["code"] == "permission"
            && a["error"]["message"]
                .as_str()
                .is_some_and(|m| m.contains(says))
            && a.get("output").is_none(),
        format!("{what} should be refused with {says:?}: {r}"),
    )
}

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let keys: Value = serde_json::from_slice(
        &std::fs::read(fixtures.join("keys.json")).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let key = keys["key"].as_str().ok_or("no key")?.to_string();
    let backup = keys["backup"]
        .as_str()
        .ok_or("no backup canary")?
        .to_string();
    let canaries = [key.as_str(), backup.as_str()];
    let work = fixtures.join("work");
    std::fs::create_dir_all(&work).map_err(|e| e.to_string())?;
    let at = |name: &str| work.join(name);
    let consumer = json!({"package": CONSUMER, "op": "deliver"});
    watch(main)?;
    let mut out = json!({});
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("{name}: {e}"));

    let mut secret = String::new();
    step(
        "secret",
        (|| {
            let before = ok(main, "vault_secrets", json!({}))?;
            require(
                before["secrets"] == json!([]),
                format!("the vault before: {before}"),
            )?;
            let slot = start(main, "vault_secret_add", json!({"label": LABEL}))?;
            type_key("pluxy secret", &key)?;
            let r = settle(main, &slot)?;
            require(r["ok"] == true, format!("vault_secret_add: {r}"))?;
            secret = r["value"]["id"].as_str().unwrap_or_default().to_string();
            require(secret.starts_with("s-"), format!("the new secret: {r}"))?;
            let list = ok(main, "vault_secrets", json!({}))?;
            require(
                list["secrets"].as_array().is_some_and(|a| a.len() == 1)
                    && list["secrets"][0]["id"] == secret
                    && list["secrets"][0]["label"] == LABEL
                    && !list.to_string().contains(&key),
                format!("the vault's list: {list}"),
            )
        })(),
    )?;

    step(
        "enable",
        (|| {
            for id in [CONSUMER, EXEC, WRITER] {
                install(main, "curated", id, "1.0.0")?;
            }
            for id in [CONSUMER, EXEC, WRITER] {
                enable(app, main, id)?;
            }
            Ok(())
        })(),
    )?;

    step(
        "deliver",
        (|| {
            let file = at("config");
            std::fs::write(&file, format!("original {backup}\n")).map_err(|e| e.to_string())?;
            let slot = start(
                main,
                "program_call",
                json!({"package": WRITER, "op": "apply", "input": {
                    "key": secret, "file": file,
                    "forward": {"package": EXEC, "op": "run", "input": {
                        "record": at("exec-record"), "out": at("consumer-out"),
                        "consumer": consumer}}}}),
            )?;
            let first = dialog_with(app, &["pluxy/writer apply", LABEL])?;
            press("alt+o")?;
            let second = dialog_with(app, &["pluxy/consumer deliver", EXEC, LABEL])?;
            std::thread::sleep(Duration::from_millis(1300));
            press("alt+o")?;
            let r = settle(main, &slot)?;
            let v = &r["value"];
            require(
                r["ok"] == true
                    && v["written"] == true
                    && v["echo"] == REDACTED
                    && v["answer"]["output"]["answer"]["output"]["received"] == true,
                format!("the writer's call: {r}"),
            )?;
            require(
                read(&file) == format!("key={key}\n"),
                "the writer did not write the key it was given",
            )?;
            require(
                read(&at("consumer-out")) == key,
                "the consumer did not get the key",
            )?;
            let record = read(&at("exec-record"));
            let lines: Vec<Value> = record
                .lines()
                .map(serde_json::from_str)
                .collect::<Result<_, _>>()
                .map_err(|e| format!("exec's record: {e}"))?;
            let (frame, answer) = match lines.as_slice() {
                [frame, answer] => (frame, answer),
                _ => {
                    return Err(format!(
                        "exec's record is not its frame and answer: {record}"
                    ))
                }
            };
            require(
                frame["input"]["key"]
                    .as_str()
                    .is_some_and(|r| r.starts_with("r-"))
                    && frame.get("secrets").is_none()
                    && answer["output"]["received"] == true
                    && !canaries.iter().any(|c| record.contains(c)),
                format!("exec received more than a reference: {record}"),
            )?;
            let status = ok(main, "program_status", json!({"package": WRITER}))?;
            let log = status["log"].to_string();
            require(
                log.contains(REDACTED) && !canaries.iter().any(|c| log.contains(c)),
                format!("the writer's log: {log}"),
            )?;
            out["confirmations"] = json!([first, second]);
            Ok(())
        })(),
    )?;

    let leaked = at("leaked-reference");
    step(
        "recipient",
        (|| {
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": at("config-2"), "leak": leaked,
                    "forward": {"package": EXEC, "op": "run", "input": {
                        "steal": leaked, "record": at("exec-record-2"),
                        "out": at("consumer-out-2"), "consumer": consumer}}}),
            )?;
            let inner = &forwarded(&r)["output"]["answer"];
            require(
                r["ok"] == true
                    && inner["error"]["code"] == "permission"
                    && inner["error"]["message"]
                        .as_str()
                        .is_some_and(|m| m.contains("given to pluxy/writer")),
                format!("exec passing on the writer's reference: {r}"),
            )?;
            require(
                !at("consumer-out-2").exists(),
                "the consumer got a key through the wrong recipient",
            )
        })(),
    )?;

    step(
        "call",
        (|| {
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": at("config-3"),
                    "forward": {"package": EXEC, "op": "run", "key_from": leaked, "input": {
                        "record": at("exec-record-3"), "out": at("consumer-out-3"),
                        "consumer": consumer}}}),
            )?;
            refused(&r, "another call", "a reference from an earlier call")?;
            require(
                !at("exec-record-3").exists(),
                "exec was called with a reference from an earlier call",
            )
        })(),
    )?;

    step(
        "undeclared",
        (|| {
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": at("config-4"),
                    "forward": {"package": EXEC, "op": "peek", "input": {}}}),
            )?;
            refused(
                &r,
                "does not allow secret references",
                "a reference to peek, which the import does not allow",
            )?;
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": at("config-5"),
                    "forward": {"package": EXEC, "op": "run", "raw": true, "input": {
                        "record": at("exec-record-5"), "out": at("consumer-out-5"),
                        "consumer": consumer}}}),
            )?;
            refused(
                &r,
                "not a reference the host gave",
                "passing the key's value",
            )?;
            require(
                !at("exec-record-5").exists(),
                "exec was called with the key's value",
            )
        })(),
    )?;

    step(
        "page",
        (|| {
            let mut page = Page::open(app, main, WRITER)?;
            watch(page.webview())?;
            let applied = apply(
                app,
                main,
                json!({"key": secret, "file": at("config-report")}),
            )?;
            require(
                applied["ok"] == true,
                format!("the apply the page reports on: {applied}"),
            )?;
            let r = page.call(WRITER, "report", json!({}))?;
            require(
                r["result"]["echo"] == REDACTED && r["result"]["calls"].is_u64(),
                format!(
                    "the writer's page reading its report: {r}; the writer: {}",
                    ok(main, "program_status", json!({"package": WRITER}))
                        .unwrap_or_else(|e| json!(e))
                ),
            )?;
            let (r, asked) = unasked(|| {
                page.call(
                    WRITER,
                    "apply",
                    json!({"key": secret, "file": at("config-page")}),
                )
            });
            let r = r?;
            require(!asked, "the page's secret asked a native confirmation")?;
            require(
                r["error"]["code"] == "forbidden"
                    && r["error"]["message"]
                        .as_str()
                        .is_some_and(|m| m.contains("a page cannot pass secrets"))
                    && !at("config-page").exists(),
                format!("the page passing a secret: {r}"),
            )?;
            clean_webview(page.webview(), &canaries)?;
            page.close(main)
        })(),
    )?;

    step(
        "generation",
        (|| {
            let slot = start(
                main,
                "device_install",
                json!({"registry": "curated", "id": WRITER, "version": "1.1.0"}),
            )?;
            dialog_with(app, &[WRITER, "1.1.0"])?;
            press("alt+o")?;
            require(
                settle(main, &slot)?["ok"] == true,
                "the writer's confirmed update",
            )?;
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": at("config-6"),
                    "forward": {"package": EXEC, "op": "run", "key_from": leaked, "input": {
                        "record": at("exec-record-6"), "out": at("consumer-out-6"),
                        "consumer": consumer}}}),
            )?;
            refused(&r, "release", "the old release's reference")?;
            require(
                !at("exec-record-6").exists(),
                "exec was called with the old release's reference",
            )
        })(),
    )?;

    step(
        "recovery",
        (|| {
            let file = at("config-crash");
            std::fs::write(&file, "before\n").map_err(|e| e.to_string())?;
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": file, "crash": true}),
            )?;
            require(
                r["ok"] == false
                    && r["error"]
                        .as_str()
                        .is_some_and(|e| e.contains("outcome is unknown")),
                format!("the crashed write: {r}"),
            )?;
            let status = ok(main, "program_status", json!({"package": WRITER}))?;
            let open: Vec<Value> = status["journals"]
                .as_array()
                .map(|a| {
                    a.iter()
                        .filter(|j| j["outcome"].is_null())
                        .cloned()
                        .collect()
                })
                .unwrap_or_default();
            require(
                open.len() == 1 && open[0]["op"] == "apply",
                format!("the open journal after the crash: {status}"),
            )?;
            let journal = open[0]["id"].clone();
            std::thread::sleep(Duration::from_millis(1500));
            let r = call(main, WRITER, "report", json!({}))?;
            require(
                r["ok"] == true
                    && r["value"]["reconciled"]
                        == json!([{"journal": journal, "outcome": "committed",
                            "reply": {"output": {"journal": journal, "outcome": "committed"}}}]),
                format!("the writer's reconciliation: {r}"),
            )?;
            require(
                read(&file) == format!("key={key}\n")
                    && read(&file.with_extension("writes")) == "1",
                "the crashed write was redone or lost",
            )?;
            let status = ok(main, "program_status", json!({"package": WRITER}))?;
            let j = status["journals"]
                .as_array()
                .and_then(|a| a.iter().find(|j| j["id"] == journal).cloned())
                .unwrap_or_default();
            require(
                j["outcome"] == "committed" && j["reconciled"] == true,
                format!("the reconciled journal in the window's status: {status}"),
            )?;
            out["journal"] = j;
            Ok(())
        })(),
    )?;

    step(
        "rolled back",
        (|| {
            let file = at("config-rollback");
            std::fs::write(&file, "before\n").map_err(|e| e.to_string())?;
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": file, "crash_before": true}),
            )?;
            require(r["ok"] == false, format!("the crashed write: {r}"))?;
            let open = open_journals(main)?;
            require(open.len() == 1, format!("the open journal: {open:?}"))?;
            let journal = open[0]["id"].clone();
            after_backoff(main)?;
            let r = call(main, WRITER, "report", json!({}))?;
            require(
                r["ok"] == true
                    && r["value"]["reconciled"]
                        == json!([{"journal": journal, "outcome": "rolled_back",
                            "reply": {"output": {"journal": journal, "outcome": "rolled_back"}}}]),
                format!("the writer's reconciliation: {r}"),
            )?;
            require(
                read(&file) == "before\n" && !file.with_extension("writes").exists(),
                "the rolled-back write was made",
            )?;
            require(
                open_journals(main)?.is_empty(),
                "the rolled-back journal is still open",
            )
        })(),
    )?;

    step(
        "left open",
        (|| {
            let r = apply(
                app,
                main,
                json!({"key": secret, "file": at("config-open"), "crash": true,
                    "leave_open": true}),
            )?;
            require(r["ok"] == false, format!("the crashed write: {r}"))?;
            after_backoff(main)?;
            let r = call(main, WRITER, "report", json!({}))?;
            require(
                r["ok"] == false
                    && r["error"]
                        .as_str()
                        .is_some_and(|e| e.contains("still open")),
                format!("the start with its journal left open: {r}"),
            )?;
            require(
                open_journals(main)?.len() == 1,
                "the journal left open is not open",
            )
        })(),
    )?;

    step(
        "remove",
        (|| {
            ok(main, "vault_secret_remove", json!({"id": secret}))?;
            let list = ok(main, "vault_secrets", json!({}))?;
            require(
                list["secrets"]
                    .as_array()
                    .is_some_and(|a| !a.iter().any(|s| s["id"] == secret.as_str())),
                format!("the vault's list after the removal: {list}"),
            )?;
            let file = at("config-removed");
            let (r, asked) = unasked(|| {
                let slot = start(
                    main,
                    "program_call",
                    json!({"package": WRITER, "op": "apply",
                        "input": {"key": secret, "file": file}}),
                )?;
                settle(main, &slot)
            });
            let r = r?;
            require(
                !asked,
                "a call naming a removed secret asked a native confirmation",
            )?;
            require(
                r["ok"] == false
                    && r["error"]
                        .as_str()
                        .is_some_and(|e| e.contains("names no secret in the vault")),
                format!("a call naming the removed secret: {r}"),
            )?;
            require(!file.exists(), "the writer wrote with a removed secret")
        })(),
    )?;

    step("audit", clean_webview(main, &canaries))?;

    out["passed"] = json!(true);
    log("vault", out);
    Ok(())
}
