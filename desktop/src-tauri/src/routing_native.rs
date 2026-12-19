const REMEMBER: &str = "Remember this exact executable, argv and cwd";

use super::admission::{dialog, dialog_text, ok, press, require, settle, start};
use super::device::wait_for_nav_entry;
use super::{eval, log, wait_for};
use serde_json::{json, Value};
use std::path::PathBuf;
use std::sync::mpsc;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, Webview};

const TARGET: &str = "pluxy/target";
const RELAY: &str = "pluxy/relay";
const GUIDE: &str = "pluxy/guide";
const VIEWER: &str = "example/hub-viewer";

#[cfg(not(target_os = "linux"))]
pub(super) fn showing() -> bool {
    super::admission::shown()
}

#[cfg(target_os = "linux")]
pub(super) fn showing() -> bool {
    super::admission::x(&[
        "search",
        "--onlyvisible",
        "--name",
        &format!("^{}$", crate::confirmation::text::CONFIRM_TITLE),
    ])
    .is_ok_and(|s| !s.is_empty())
}

fn refused_unasked(main: &Webview, cmd: &str, args: Value, says: &str) -> Result<String, String> {
    let slot = start(main, cmd, args.clone())?;
    let deadline = Instant::now() + Duration::from_secs(20);
    loop {
        if let Some(r) = eval(
            main,
            &format!("window.__pluxyAdmission?.[{}] ?? null", json!(slot)),
        )
        .filter(|v| !v.is_null())
        {
            let error = r["error"].as_str().unwrap_or_default().to_string();
            require(
                r["ok"] == false && error.contains(says),
                format!("{cmd} {args} should be refused with {says:?}: {r}"),
            )?;
            return Ok(error);
        }
        if showing() {
            press("alt+c")?;
            let _ = settle(main, &slot);
            return Err(format!(
                "{cmd} {args} asked for a native confirmation; it should be refused with {says:?}"
            ));
        }
        if Instant::now() > deadline {
            return Err(format!("{cmd} {args}: no answer"));
        }
        std::thread::sleep(Duration::from_millis(200));
    }
}

fn asked(
    app: &AppHandle,
    main: &Webview,
    cmd: &str,
    args: Value,
) -> Result<(String, String), String> {
    let slot = start(main, cmd, args)?;
    let text = dialog_text(app)?;
    Ok((text, slot))
}

pub(super) fn enable(app: &AppHandle, main: &Webview, id: &str) -> Result<String, String> {
    let (text, slot) = asked(
        app,
        main,
        "device_enable",
        json!({"id": id, "enabled": true}),
    )?;
    press("alt+o")?;
    let r = settle(main, &slot)?;
    require(r["ok"] == true, format!("confirmed enable of {id}: {r}"))?;
    Ok(text)
}

pub(super) fn install(
    main: &Webview,
    registry: &str,
    id: &str,
    version: &str,
) -> Result<(), String> {
    ok(
        main,
        "device_install",
        json!({"registry": registry, "id": id, "version": version}),
    )
    .map(|_| ())
}

pub(super) fn call(main: &Webview, package: &str, op: &str, input: Value) -> Result<Value, String> {
    let slot = start(
        main,
        "program_call",
        json!({"package": package, "op": op, "input": input}),
    )?;
    settle(main, &slot)
}

fn relay(
    main: &Webview,
    package: &str,
    op: &str,
    input: Value,
    extra: Value,
) -> Result<Value, String> {
    let mut i = json!({"package": package, "op": op, "input": input});
    if let Some(m) = extra.as_object() {
        for (k, v) in m {
            i[k] = v.clone();
        }
    }
    let r = call(main, RELAY, "relay", i)?;
    require(r["ok"] == true, format!("relay's own call: {r}"))?;
    Ok(r["value"].clone())
}

fn package_view(main: &Webview, id: &str) -> Result<Value, String> {
    let list = ok(main, "device_list", json!({}))?;
    list["packages"]
        .as_array()
        .and_then(|a| a.iter().find(|p| p["id"] == id).cloned())
        .ok_or_else(|| format!("{id} is not listed: {list}"))
}

pub(super) struct Page {
    app: AppHandle,
    label: String,
    wv: Webview,
    next: u64,
}

impl Page {
    pub(super) fn open(app: &AppHandle, main: &Webview, id: &str) -> Result<Page, String> {
        let route = format!("device/{id}/page");
        wait_for_nav_entry(main, &route)?;
        main.eval(format!("location.hash = {}", json!(format!("#/{route}"))))
            .map_err(|e| e.to_string())?;
        let label = wait_for(&format!("a page webview showing {id}"), || {
            app.webviews().into_iter().find_map(|(label, w)| {
                (label != crate::MAIN
                    && eval(&w, "document.querySelector('iframe')?.src ?? null")
                        .and_then(|v| v.as_str().map(|s| s.contains(&format!("/{id}/"))))
                        == Some(true))
                .then_some(label)
            })
        })?;
        let wv = app
            .get_webview(&label)
            .ok_or_else(|| format!("no webview {label}"))?;
        wv.eval(
            "window.__route = {replies: {}, ready: false}; addEventListener('message', (e) => { \
             const d = e.data; if (d && d.routeReady) window.__route.ready = true; \
             if (d && d.routeReply && typeof d.routeReply.id === 'string') \
             window.__route.replies[d.routeReply.id] = d.routeReply; })",
        )
        .map_err(|e| e.to_string())?;
        wait_for("the page's channel", || {
            eval(&wv, "window.__route?.ready === true").filter(|v| v == true)
        })?;
        Ok(Page {
            app: app.clone(),
            label,
            wv,
            next: 0,
        })
    }

    pub(super) fn send(&mut self, package: &str, op: &str, input: Value) -> Result<String, String> {
        self.next += 1;
        let id = format!("r{}", self.next);
        self.wv
            .eval(format!(
                "document.querySelector('iframe').contentWindow.postMessage({{routeCall: {{id: {}, method: 'native.call', params: {}}}}}, '*')",
                json!(id),
                json!({"package": package, "op": op, "input": input}),
            ))
            .map_err(|e| e.to_string())?;
        Ok(id)
    }

    pub(super) fn reply(&self, id: &str) -> Result<Value, String> {
        wait_for(&format!("the page's reply {id}"), || self.replied(id))
    }

    pub(super) fn replied(&self, id: &str) -> Option<Value> {
        eval(
            &self.wv,
            &format!("window.__route.replies[{}] ?? null", json!(id)),
        )
        .filter(|v| !v.is_null())
    }

    pub(super) fn call(&mut self, package: &str, op: &str, input: Value) -> Result<Value, String> {
        let id = self.send(package, op, input)?;
        self.reply(&id)
    }

    pub(super) fn webview(&self) -> &Webview {
        &self.wv
    }

    pub(super) fn close(self, main: &Webview) -> Result<(), String> {
        main.eval("location.hash = '#/device'")
            .map_err(|e| e.to_string())?;
        wait_for(&format!("{} to close", self.label), || {
            self.app.get_webview(&self.label).is_none().then_some(())
        })
    }
}

pub(super) fn clicked(
    app: &AppHandle,
    package: &str,
    op: &str,
    input: Value,
) -> Result<mpsc::Receiver<Result<Value, crate::program::CallError>>, String> {
    let (tx, rx) = mpsc::channel();
    let (a, package, op) = (app.clone(), package.to_string(), op.to_string());
    crate::confirmation::native::click(app, "pluxy routing Start", move |gesture| {
        std::thread::spawn(move || {
            let r = a
                .state::<crate::App>()
                .programs
                .begin_call(None)
                .and_then(|call| {
                    crate::route::call_main(&a, call, &package, &op, input, Some(gesture))
                });
            let _ = tx.send(r);
        });
    })?;
    Ok(rx)
}

pub(super) fn answer(
    rx: &mpsc::Receiver<Result<Value, crate::program::CallError>>,
) -> Result<Result<Value, crate::program::CallError>, String> {
    rx.recv_timeout(Duration::from_secs(90))
        .map_err(|_| "no answer to the clicked call".to_string())
}

fn forbidden(r: &Value, what: &str) -> Result<(), String> {
    require(
        r["error"]["code"] == "forbidden" && r.get("result").is_none(),
        format!("{what} should be refused as forbidden: {r}"),
    )
}

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let expect: Value = serde_json::from_slice(
        &std::fs::read(fixtures.join("expect.json")).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let sha = |id: &str, version: &str| expect["sha256"][format!("{id} {version}")].clone();
    let items = expect["items"].clone();
    let summary_ok =
        |out: &Value| out["count"] == expect["count"] && out["longest"] == expect["longest"];
    let mut out = json!({});
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("{name}: {e}"));

    step(
        "deps",
        (|| {
            for id in [
                TARGET,
                RELAY,
                "pluxy/needs-v2",
                "pluxy/cycle-a",
                "pluxy/cycle-b",
            ] {
                install(main, "curated", id, "1.0.0")?;
            }
            refused_unasked(
                main,
                "device_enable",
                json!({"id": RELAY, "enabled": true}),
                TARGET,
            )?;
            enable(app, main, TARGET)?;
            refused_unasked(
                main,
                "device_enable",
                json!({"id": "pluxy/needs-v2", "enabled": true}),
                "contract",
            )?;
            let text = enable(app, main, RELAY)?;
            require(
                text.contains(TARGET) && text.contains("summary") && text.contains("launch"),
                format!("relay's confirmation does not list its imports: {text}"),
            )
        })(),
    )?;

    let mut calls = 0u64;
    step(
        "native-route",
        (|| {
            let a = relay(
                main,
                TARGET,
                "summary",
                json!({"items": items}),
                Value::Null,
            )?;
            let o = &a["answer"]["output"];
            require(summary_ok(o), format!("relay's answer: {a}"))?;
            require(
                a["chain"] == json!([{"kind": "main"}]),
                format!("relay's own chain: {a}"),
            )?;
            let admitted = app
                .state::<crate::App>()
                .device
                .lock()
                .unwrap()
                .admitted(RELAY, &crate::trust::TrustStore::current())?;
            let want = json!([{"kind": "main"},
            {"kind": "package", "id": RELAY, "sha256": sha(RELAY, "1.0.0"), "generation": admitted.installed_at()}]);
            require(
                o["chain"] == want,
                format!("the target saw chain {}, not {want}", o["chain"]),
            )?;
            calls = o["calls"].as_u64().unwrap_or_default();
            out["chain"] = o["chain"].clone();
            Ok(())
        })(),
    )?;

    let refused = |a: &Value, what: &str| {
        require(
            a["answer"]["error"]["code"] == "permission" && a["answer"].get("output").is_none(),
            format!("{what} should be refused: {a}"),
        )
    };
    step(
        "undeclared",
        (|| {
            let a = relay(main, TARGET, "store", json!({"value": "x"}), Value::Null)?;
            refused(&a, "relay calling target's store, which it does not import")?;
            let a = relay(main, "pluxy/cycle-a", "relay", json!({}), Value::Null)?;
            refused(&a, "relay calling a package it does not import")
        })(),
    )?;
    step(
        "forged",
        (|| {
            let a = relay(
                main,
                TARGET,
                "summary",
                json!({"items": items}),
                json!({"extra": {"chain": [{"kind": "page", "id": GUIDE}]}}),
            )?;
            refused(&a, "relay naming a chain")?;
            let a = relay(
                main,
                TARGET,
                "summary",
                json!({"items": items}),
                json!({"extra": {"caller": GUIDE}}),
            )?;
            refused(&a, "relay naming a caller")?;
            let a = relay(
                main,
                TARGET,
                "summary",
                json!({"items": items}),
                json!({"for": "c-1"}),
            )?;
            refused(&a, "relay naming a host call it does not serve")?;
            let a = relay(
                main,
                TARGET,
                "summary",
                json!({"items": items}),
                Value::Null,
            )?;
            require(
                summary_ok(&a["answer"]["output"]) && a["answer"]["output"]["calls"] == calls + 1,
                format!("the control after the refusals: {a} (the target had {calls} calls)"),
            )
        })(),
    )?;

    step(
        "cyclic",
        (|| {
            enable(app, main, "pluxy/cycle-a")?;
            refused_unasked(
                main,
                "device_enable",
                json!({"id": "pluxy/cycle-b", "enabled": true}),
                "cycle",
            )
            .map(|_| ())
        })(),
    )?;

    let mut guide: Option<Page> = None;
    step(
        "web",
        (|| {
            install(main, "curated", GUIDE, "1.0.0")?;
            install(main, "untrusted", VIEWER, "1.0.0")?;
            let g = package_view(main, GUIDE)?;
            require(
                g["trust"] == "verified" && g["enabled"] == true,
                format!("the guide: {g}"),
            )?;
            let v = package_view(main, VIEWER)?;
            require(v["trust"] == "unverified", format!("the viewer: {v}"))?;
            let mut page = Page::open(app, main, GUIDE)?;
            let r = page.call(TARGET, "summary", json!({"items": items}))?;
            forbidden(&r, "the guide's call before consent")?;
            let (text, slot) = asked(
                app,
                main,
                "device_imports",
                json!({"id": GUIDE, "allowed": true}),
            )?;
            let digest = sha(GUIDE, "1.0.0");
            let digest = digest.as_str().unwrap_or("?");
            for want in [GUIDE, digest, TARGET, "summary", "store", "write", "launch"] {
                require(
                    text.contains(want),
                    format!("the import confirmation lacks {want}: {text}"),
                )?;
            }
            press("alt+o")?;
            let r = settle(main, &slot)?;
            require(r["ok"] == true, format!("confirmed imports: {r}"))?;
            let r = page.call(TARGET, "summary", json!({"items": items}))?;
            require(
                summary_ok(&r["result"]),
                format!("the guide's summary: {r}"),
            )?;
            require(
                r["result"]["chain"]
                    == json!([{"kind": "page", "id": GUIDE, "sha256": sha(GUIDE, "1.0.0"), "page": "page"}]),
                format!("the target saw chain {}", r["result"]["chain"]),
            )?;
            let before = r["result"]["calls"].as_u64().unwrap_or_default();
            let id = page.send(TARGET, "store", json!({"value": "from the guide"}))?;
            let text = dialog_text(app)?;
            require(
                text.contains("store") && text.contains(GUIDE),
                format!("the store confirmation: {text}"),
            )?;
            std::thread::sleep(Duration::from_millis(1100));
            press("alt+c")?;
            forbidden(&page.reply(&id)?, "the cancelled store")?;
            let r = page.call(TARGET, "summary", json!({"items": items}))?;
            require(
                r["result"]["calls"] == before + 1,
                format!("the summary after the cancelled store: {r} (had {before})"),
            )?;
            std::thread::sleep(Duration::from_millis(1100));
            let id = page.send(TARGET, "store", json!({"value": "confirmed"}))?;
            let text = dialog_text(app)?;
            require(
                text.contains("store") && text.contains("confirmed"),
                format!("the second store confirmation: {text}"),
            )?;
            std::thread::sleep(Duration::from_millis(1100));
            press("alt+o")?;
            let r = page.reply(&id)?;
            require(
                r["result"]["stored"] == "confirmed" && r["result"]["calls"] == before + 2,
                format!("the confirmed store: {r} (had {before})"),
            )?;
            refused_unasked(
                main,
                "device_imports",
                json!({"id": VIEWER, "allowed": true}),
                "Unverified",
            )?;
            let mut viewer = Page::open(app, main, VIEWER)?;
            forbidden(
                &viewer.call(TARGET, "summary", json!({"items": items}))?,
                "the Unverified viewer's call",
            )?;
            viewer.close(main)?;
            let mut page = Page::open(app, main, GUIDE)?;
            let r = page.call(TARGET, "summary", json!({"items": items}))?;
            require(
                summary_ok(&r["result"]),
                format!("the control after the viewer: {r}"),
            )?;
            let calls = r["result"]["calls"].as_u64().unwrap_or_default();
            let slot = start(
                main,
                "program_call",
                json!({"package": TARGET, "op": "store", "input": {"value": "withdrawn"},
                    "ticket": "routing-withdrawn"}),
            )?;
            dialog_text(app)?;
            ok(
                main,
                "program_cancel",
                json!({"ticket": "routing-withdrawn"}),
            )?;
            let r = settle(main, &slot)?;
            require(
                r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("cancelled")),
                format!("the cancelled call with its confirmation open: {r}"),
            )?;
            wait_for("the withdrawn confirmation to close", || {
                app.state::<crate::App>()
                    .confirmations
                    .lock()
                    .unwrap()
                    .showing
                    .is_empty()
                    .then_some(())
            })?;
            let r = page.call(TARGET, "summary", json!({"items": items}))?;
            require(
                r["result"]["calls"] == calls + 1,
                format!("the target after the withdrawn write: {r} (had {calls})"),
            )?;
            let mut own = Page::open(app, main, TARGET)?;
            let r = own.call(TARGET, "summary", json!({"items": items}))?;
            require(
                summary_ok(&r["result"]),
                format!("the target's own page: {r}"),
            )?;
            own.close(main)?;
            guide = Some(Page::open(app, main, GUIDE)?);
            Ok(())
        })(),
    )?;
    let mut page = guide.ok_or("no guide page")?;

    step(
        "stale",
        (|| {
            let (text, slot) = asked(
                app,
                main,
                "device_install",
                json!({"registry": "curated", "id": TARGET, "version": "2.0.0"}),
            )?;
            require(
                text.contains(TARGET) && text.contains("2.0.0"),
                format!("the update's confirmation: {text}"),
            )?;
            press("alt+o")?;
            let r = settle(main, &slot)?;
            require(r["ok"] == true, format!("the confirmed update: {r}"))?;
            let t = package_view(main, TARGET)?;
            require(
                t["active"]["version"] == "2.0.0"
                    && t["enabled"] == true
                    && t["authorized"] == true,
                format!("the target after its update: {t}"),
            )?;
            let r = page.call(TARGET, "summary", json!({"items": items}))?;
            forbidden(&r, "the guide's call after the target changed")?;
            let a = relay(
                main,
                TARGET,
                "summary",
                json!({"items": items}),
                Value::Null,
            )?;
            require(
                summary_ok(&a["answer"]["output"]),
                format!("relay to the new target: {a}"),
            )?;
            let (_, slot) = asked(
                app,
                main,
                "device_imports",
                json!({"id": GUIDE, "allowed": true}),
            )?;
            press("alt+o")?;
            require(
                settle(main, &slot)?["ok"] == true,
                "consent for the new target",
            )?;
            let r = page.call(TARGET, "summary", json!({"items": items}))?;
            require(
                summary_ok(&r["result"]),
                format!("the guide's call after consent again: {r}"),
            )
        })(),
    )?;

    step(
        "revoke",
        (|| {
            let id = page.send(TARGET, "wait", json!({}))?;
            wait_for("the target to run the guide's wait", || {
                ok(main, "program_status", json!({"package": TARGET}))
                    .ok()
                    .filter(|s| s["state"] == "active")
            })?;
            ok(
                main,
                "device_imports",
                json!({"id": GUIDE, "allowed": false}),
            )?;
            let r = page.reply(&id)?;
            require(
                r.get("error").is_some() && r.get("result").is_none(),
                format!("the wait after revoke: {r}"),
            )?;
            forbidden(
                &page.call(TARGET, "summary", json!({"items": items}))?,
                "the guide's call after revoke",
            )?;
            let (_, slot) = asked(
                app,
                main,
                "device_imports",
                json!({"id": GUIDE, "allowed": true}),
            )?;
            press("alt+o")?;
            require(
                settle(main, &slot)?["ok"] == true,
                "consent again after revoke",
            )
        })(),
    )?;

    step(
        "launch",
        (|| {
            let launch = expect["launch"].clone();
            let argv = launch["argv"].clone();
            let executable = launch["executable"]
                .as_str()
                .unwrap_or_default()
                .to_string();
            let rx = clicked(app, TARGET, "launch", launch.clone())?;
            let text = dialog_text(app)?;
            require(
                text.contains(&executable)
                    && text.contains("main window")
                    && text.contains(REMEMBER),
                format!("the clicked launch's confirmation: {text}"),
            )?;
            press("alt+r")?;
            press("alt+o")?;
            let r = answer(&rx)?.map_err(|e| format!("the confirmed clicked launch: {e}"))?;
            require(r["launched"] == argv, format!("the clicked launch: {r}"))?;
            let rx = clicked(app, TARGET, "launch", launch.clone())?;
            let r = answer(&rx)?.map_err(|e| format!("the remembered launch: {e}"))?;
            require(
                r["launched"] == argv && !showing(),
                format!("the remembered launch ran without asking: {r}"),
            )?;
            for round in ["first", "second"] {
                let rx = clicked(
                    app,
                    RELAY,
                    "relay",
                    json!({"package": TARGET, "op": "launch", "input": launch}),
                )?;
                let text = dialog_text(app)?;
                require(
                    text.contains(RELAY) && !text.contains(REMEMBER),
                    format!("the {round} relayed launch's confirmation: {text}"),
                )?;
                std::thread::sleep(Duration::from_millis(1100));
                press("alt+o")?;
                let r = answer(&rx)?.map_err(|e| format!("relay's own call: {e}"))?;
                require(
                    r["answer"]["output"]["launched"] == argv,
                    format!("the {round} relayed launch, confirmed: {r}"),
                )?;
            }
            let slot = start(
                main,
                "program_call",
                json!({"package": TARGET, "op": "launch", "input": launch}),
            )?;
            let text = dialog_text(app)?;
            require(
                text.contains(&executable) && text.contains("--routing-check"),
                format!("the launch confirmation: {text}"),
            )?;
            press("alt+c")?;
            let r = settle(main, &slot)?;
            require(r["ok"] == false, format!("the cancelled launch: {r}"))?;
            let id = page.send(TARGET, "launch", launch.clone())?;
            let text = dialog_text(app)?;
            require(
                !text.contains(REMEMBER),
                format!("the guide's launch confirmation offers to remember: {text}"),
            )?;
            std::thread::sleep(Duration::from_millis(1100));
            press("alt+o")?;
            let r = page.reply(&id)?;
            require(
                r["result"]["launched"] == argv,
                format!("the guide's confirmed launch: {r}"),
            )?;
            std::thread::sleep(Duration::from_millis(1100));
            let id = page.send(TARGET, "launch", launch.clone())?;
            dialog()?;
            std::thread::sleep(Duration::from_millis(1100));
            press("alt+c")?;
            forbidden(&page.reply(&id)?, "the guide's second launch, cancelled")
        })(),
    )?;
    page.close(main)?;

    out["passed"] = json!(true);
    log("routing", out);
    Ok(())
}
