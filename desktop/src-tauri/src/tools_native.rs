use super::admission::{press, require};
use super::claude_code::Seen;
use super::routing::install;
use super::transactions::read;
use super::vault::dialog_with;
use super::{eval, wait_for};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use std::time::Duration;
use tauri::{AppHandle, Webview};

const PACKAGE: &str = "pluxy/claude-code";
const EXECUTION: &str = "pluxy/execution";
const LABEL: &str = "fixture Claude Code key";
const CONNECT: &str = "Connect Claude Code";
const RUNS_AS_PROGRAM: &str = crate::confirmation::text::RUNS_AS_PROGRAM;
const TURN_ON: &str = "Turn on";
const TURN_OFF: &str = "Turn off";
const OWN_PAGE: &str = "[data-part=tool-page][data-tool=claude-code]";
const PAGE: &str = ".tool-page[data-tool=claude-code]:not([data-part])";
const ADD_ON: &str = ".addon-detail[aria-label='pluxy/claude-code']";
const SETTLE: Duration = Duration::from_millis(1300);

pub(super) struct Ctx<'a> {
    pub app: &'a AppHandle,
    pub main: &'a Webview,
    pub seen: &'a Seen,
    pub hidden: &'a [&'a str],
    pub x: &'a Value,
    pub key: &'a str,
    pub secret: &'a str,
}

fn js(main: &Webview, f: &str) -> Option<Value> {
    eval(main, &format!("(() => {{ {f} }})()"))
}

fn until(main: &Webview, what: &str, f: &str) -> Result<(), String> {
    wait_for(what, || (js(main, f) == Some(json!(true))).then_some(()))
}

fn within(selector: &str) -> String {
    format!("document.querySelector({})", json!(selector))
}

fn click(main: &Webview, selector: &str, text: &str) -> Result<(), String> {
    until(
        main,
        &format!("an enabled {text:?} button in {selector}"),
        &format!(
            "const s = {}; const b = [...(s?.querySelectorAll('button') ?? [])].find((b) => b.textContent.trim() === {}); if (!b || b.disabled) return false; b.click(); return true;",
            within(selector),
            json!(text)
        ),
    )
}

fn fill(main: &Webview, selector: &str, label: &str, value: &str) -> Result<(), String> {
    until(
        main,
        &format!("the field {label:?} in {selector}"),
        &format!(
            "const s = {0}; const l = [...(s?.querySelectorAll('label') ?? [])].find((l) => l.querySelector('.label')?.textContent.trim() === {1}); \
             const i = l?.querySelector('input') ?? [...(s?.querySelectorAll('input[aria-label]') ?? [])].find((i) => i.getAttribute('aria-label') === {1}); \
             if (!i || i.disabled) return false; \
             Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(i, {2}); \
             i.dispatchEvent(new Event('input', {{ bubbles: true }})); return true;",
            within(selector),
            json!(label),
            json!(value)
        ),
    )
}

fn choose(main: &Webview, selector: &str, value: &str) -> Result<(), String> {
    until(
        main,
        &format!("the choice {value:?} in {selector}"),
        &format!(
            "const s = {}; const r = [...(s?.querySelectorAll('input[type=radio]') ?? [])].find((r) => r.value === {}); if (!r) return false; r.click(); return r.checked;",
            within(selector),
            json!(value)
        ),
    )
}

fn text(main: &Webview, selector: &str) -> Option<String> {
    js(
        main,
        &format!("return {}?.textContent ?? null;", within(selector)),
    )
    .and_then(|v| v.as_str().map(String::from))
}

fn offers(main: &Webview, selector: &str, label: &str) -> Option<bool> {
    js(
        main,
        &format!(
            "const b = [...({}?.querySelectorAll('button') ?? [])].find((b) => b.textContent.trim() === {}); return b ? !b.disabled : null;",
            within(selector),
            json!(label)
        ),
    )
    .and_then(|v| v.as_bool())
}

const ROW: &str = "[...document.querySelectorAll('[data-part=tool-row]')].find((r) => r.querySelector('.tool-name')?.textContent.trim() === 'Claude Code')";

fn row_controls(main: &Webview) -> Option<Value> {
    js(
        main,
        &format!(
            "const r = {ROW}; if (!r) return null; return {{ buttons: [...r.querySelectorAll('button')].map((b) => b.textContent.trim()), links: [...r.querySelectorAll('a:not(.tools-row-link)')].map((a) => [a.textContent.trim(), a.getAttribute('href')]) }};"
        ),
    )
    .filter(|v| !v.is_null())
}

fn wait_row(main: &Webview, buttons: &[&str], links: &[(&str, &str)]) -> Result<(), String> {
    let want = json!({ "buttons": buttons, "links": links.iter().map(|(t, h)| json!([t, h])).collect::<Vec<_>>() });
    wait_for(&format!("Claude Code's row to read {want}"), || {
        (row_controls(main).as_ref() == Some(&want)).then_some(())
    })
    .map_err(|e| format!("{e} (it reads {:?})", row_controls(main)))
}

fn ok(main: &Webview, cmd: &str, args: Value) -> Result<Value, String> {
    super::admission::ok(main, cmd, args)
}

fn package(main: &Webview, id: &str) -> Result<Value, String> {
    let c = ok(main, "device_list", json!({}))?;
    Ok(c["packages"]
        .as_array()
        .and_then(|a| a.iter().find(|p| p["id"] == id).cloned())
        .unwrap_or(Value::Null))
}

fn own_page(main: &Webview) -> Result<(), String> {
    main.eval("location.hash = '#/tools'")
        .map_err(|e| e.to_string())?;
    until(
        main,
        "Tools to open",
        &format!("return {} === null;", within(OWN_PAGE)),
    )?;
    main.eval("location.hash = '#/tools/claude-code'")
        .map_err(|e| e.to_string())?;
    until(
        main,
        "pluxy's own page for a Claude Code that is not connected",
        &format!(
            "return {} === null && [...({}?.querySelectorAll('button') ?? [])].some((b) => b.textContent.trim() === 'Connect' && !b.disabled);",
            within(PAGE),
            within(OWN_PAGE)
        ),
    )
}

fn stand_in(records: &Path, name: &str) -> Result<(Vec<String>, String), String> {
    wait_for(&format!("{name} to run"), || {
        records.join(format!("{name}.done")).exists().then_some(())
    })?;
    let r =
        |x: &str| std::fs::read_to_string(records.join(format!("{name}.{x}"))).unwrap_or_default();
    Ok((
        r("argv").lines().map(String::from).collect(),
        r("cwd").trim().to_string(),
    ))
}

fn confirmation(c: &Ctx, needles: &[&str]) -> Result<String, String> {
    let t = dialog_with(c.app, needles)?;
    c.seen.add(t.clone());
    if c.hidden.iter().any(|h| t.contains(h)) {
        std::thread::sleep(SETTLE);
        press("alt+c")?;
        return Err(format!(
            "a confirmation shows the key or the login canary: {t}"
        ));
    }
    Ok(t)
}

pub(super) fn run(c: &Ctx) -> Result<(), String> {
    let main = c.main;
    let s = |v: &Value| v.as_str().unwrap_or_default().to_string();
    let p = |v: &Value| PathBuf::from(s(v));
    let settings = p(&c.x["tools"]["settings"]);
    let original = s(&c.x["bytes"]["tools"]);
    let own_settings = p(&c.x["settings"]);
    let records = p(&c.x["records"]);
    let work = std::fs::canonicalize(p(&c.x["work"])).map_err(|e| e.to_string())?;
    let terminal = std::fs::canonicalize(p(&c.x["terminal"])).map_err(|e| e.to_string())?;
    let claude = std::fs::canonicalize(p(&c.x["claude"])).map_err(|e| e.to_string())?;
    let txt = |q: &Path| q.display().to_string();
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("{name}: {e}"));
    require(
        read(&settings).as_deref() == Some(original.as_str()),
        "the tools check's settings file is not as the fixture wrote it",
    )?;
    require(
        package(main, PACKAGE)?.is_null(),
        "pluxy/claude-code is still installed before the Tools check",
    )?;

    step(
        "open",
        (|| {
            main.eval("location.hash = '#/tools'")
                .map_err(|e| e.to_string())?;
            until(
                main,
                "Claude Code's row on Tools",
                &format!("return {ROW} !== undefined;"),
            )?;
            let old = js(
                main,
                "return [...document.querySelectorAll('a, option')].some((a) => ['#/easy-mode', '#/clients'].includes(a.getAttribute('href') ?? a.value)) || /Beginner Mode|Manage Clients/.test(document.body.textContent);",
            );
            require(
                old == Some(json!(false)),
                "Tools still names Beginner Mode or Manage Clients",
            )?;
            wait_row(main, &["Connect"], &[])
        })(),
    )?;

    step(
        "clients",
        (|| {
            own_page(main)?;
            install(main, "curated", PACKAGE, &s(&c.x["versions"][PACKAGE]))?;
            own_page(main)?;
            main.eval("location.hash = '#/device'")
                .map_err(|e| e.to_string())?;
            until(
                main,
                "Claude Code's add-on on the Add-ons page",
                &format!(
                    "const b = [...document.querySelectorAll('button.item-name')].find((b) => b.textContent === {}); b?.click(); return b !== undefined;",
                    json!(PACKAGE)
                ),
            )?;
            let p = package(main, PACKAGE)?;
            require(
                p["enabled"] == false && p["source"]["name"] == "curated",
                format!("installed from the registry: {p}"),
            )?;
            click(main, ADD_ON, TURN_ON)?;
            let t = confirmation(c, &[PACKAGE, RUNS_AS_PROGRAM])?;
            require(
                t.starts_with("Turn on the "),
                format!("the confirmation Turn on opened: {t}"),
            )?;
            require(
                offers(main, ADD_ON, TURN_ON) == Some(false),
                "Turn on is enabled while the confirmation shows",
            )?;
            std::thread::sleep(Duration::from_millis(1500));
            require(
                package(main, PACKAGE)?["enabled"] == false,
                "the package is on while the confirmation is open",
            )?;
            let still = dialog_with(c.app, &[PACKAGE, RUNS_AS_PROGRAM])?;
            require(!still.is_empty(), "the confirmation closed by itself")?;
            press("alt+c")?;
            wait_for("the page to offer Turn on again", || {
                (offers(main, ADD_ON, TURN_ON) == Some(true)).then_some(())
            })?;
            let said = js(
                main,
                &format!(
                    "return {}?.textContent.includes('Could not') ?? null;",
                    within(ADD_ON)
                ),
            );
            require(
                said == Some(json!(false))
                    && package(main, PACKAGE)?["enabled"] == false
                    && js(main, "return location.hash;") == Some(json!("#/device")),
                format!("a cancelled turn-on turned the add-on on, said it failed or left the page ({said:?})"),
            )
        })(),
    )?;

    step(
        "native",
        (|| {
            click(main, ADD_ON, TURN_ON)?;
            let t = confirmation(c, &[PACKAGE, RUNS_AS_PROGRAM])?;
            require(
                t.starts_with("Turn on the "),
                format!("the turn-on confirmation: {t}"),
            )?;
            std::thread::sleep(SETTLE);
            press("alt+o")?;
            wait_for("the page to offer Turn off", || {
                (offers(main, ADD_ON, TURN_OFF) == Some(true)).then_some(())
            })?;
            own_page(main)?;
            let target = s(&ok(main, "connection_get", json!({}))?["target"]);
            let by_hand = json!({"env": {
                "ANTHROPIC_BASE_URL": target.trim_end_matches('/'),
                "ANTHROPIC_AUTH_TOKEN": c.key,
                "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1",
                "CLAUDE_CODE_AUTO_MODE_SERVER": "0"
            }});
            std::fs::write(&own_settings, by_hand.to_string()).map_err(|e| e.to_string())?;
            main.eval("location.hash = '#/tools'")
                .map_err(|e| e.to_string())?;
            wait_row(main, &["Test", "Disconnect"], &[])?;
            main.eval("location.hash = '#/tools/claude-code'")
                .map_err(|e| e.to_string())?;
            until(
                main,
                "the add-on's page for a Claude Code set up outside pluxy",
                &format!(
                    "return location.hash === '#/tools/claude-code' && document.querySelector('[data-part=page-title]')?.textContent === 'Claude Code' && document.querySelector({}) === null && {}?.textContent === 'Connected';",
                    json!(OWN_PAGE),
                    within(&format!("{PAGE} [data-part=state-chip]"))
                ),
            )?;
            let back = js(
                main,
                "return document.querySelector('[data-part=setup-return]') !== null;",
            );
            require(
                back == Some(json!(false)),
                "a page opened from Tools shows the way back to setup",
            )?;
            let p = package(main, PACKAGE)?;
            require(
                p["enabled"] == true && p["authorized"] == true,
                format!("confirmed turn-on: {p}"),
            )
        })(),
    )?;

    let page = PAGE;
    step(
        "apply",
        (|| {
            choose(main, page, "file")?;
            fill(main, page, "File", &txt(&settings))?;
            click(main, page, "Read this file")?;
            wait_for("the page to read the file", || {
                text(main, &format!("{page} .tool-facts")).filter(|t| t.contains(&txt(&settings)))
            })
            .map_err(|e| format!("{e}: {:?}", text(main, page)))?;
            choose(main, page, c.secret)?;
            let needles = [PACKAGE, "apply", &txt(&settings), LABEL];
            click(main, page, CONNECT)?;
            confirmation(c, &needles)?;
            std::thread::sleep(SETTLE);
            press("alt+c")?;
            wait_for("the page to settle the cancelled apply", || {
                js(
                    main,
                    &format!(
                        "return [...({}?.querySelectorAll('button') ?? [])].some((b) => b.textContent.trim() === {} && !b.disabled);",
                        within(page),
                        json!(CONNECT)
                    ),
                )
                .filter(|v| v == true)
            })?;
            std::thread::sleep(Duration::from_millis(500));
            require(
                read(&settings).as_deref() == Some(original.as_str()),
                "a cancelled apply from the page changed the file",
            )?;
            click(main, page, CONNECT)?;
            confirmation(c, &needles)?;
            std::thread::sleep(SETTLE);
            press("alt+o")?;
            wait_for("the page to show Claude Code connected", || {
                text(main, &format!("{page} [data-part=state-chip]")).filter(|t| t == "Connected")
            })
            .map_err(|e| format!("{e}: {:?}", text(main, page)))?;
            let target = s(&ok(main, "connection_get", json!({}))?["target"]);
            let served = ok(
                main,
                "core_call",
                json!({"method": "GET", "path": "/models", "core": ok(main, "connection_get", json!({}))?["connection"]}),
            )?["body"]["models"]
                .as_array()
                .map(|m| m.len());
            require(
                served == Some(0),
                format!("the check's core serves {served:?} models; it was written for none"),
            )?;
            let v: Value = serde_json::from_str(&read(&settings).unwrap_or_default())
                .map_err(|e| format!("the applied file is not JSON: {e}"))?;
            let env = &v["env"];
            require(
                !target.is_empty()
                    && env["ANTHROPIC_BASE_URL"] == target.trim_end_matches('/')
                    && env["ANTHROPIC_AUTH_TOKEN"] == c.key
                    && env["API_TIMEOUT_MS"] == "1"
                    && env["ANTHROPIC_DEFAULT_OPUS_MODEL"] == "claude-opus-5-5"
                    && env["ANTHROPIC_DEFAULT_SONNET_MODEL"] == "claude-sonnet-5-5"
                    && env["ANTHROPIC_DEFAULT_HAIKU_MODEL"] == "claude-haiku-5-5"
                    && v["model"] == "opus",
                format!(
                    "the file after the page's apply (core {target}) holds env {} and model {}",
                    redact(env, c.key),
                    v["model"]
                ),
            )
        })(),
    )?;

    step(
        "launch",
        (|| {
            for name in ["terminal", "claude"] {
                for x in ["argv", "cwd", "env", "done"] {
                    let _ = std::fs::remove_file(records.join(format!("{name}.{x}")));
                }
            }
            fill(main, page, "Folder", &txt(&work))?;
            click(main, page, "Start Claude Code")?;
            confirmation(
                c,
                &[
                    EXECUTION,
                    "launch",
                    &txt(&terminal),
                    &txt(&claude),
                    &txt(&work),
                ],
            )?;
            std::thread::sleep(SETTLE);
            press("alt+o")?;
            let (argv, cwd) = stand_in(&records, "terminal")?;
            require(
                argv == vec!["-e".to_string(), txt(&claude)] && cwd == txt(&work),
                format!("the terminal ran with {argv:?} in {cwd}"),
            )?;
            let (argv, cwd) = stand_in(&records, "claude")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("claude ran with {argv:?} in {cwd}"),
            )
        })(),
    )?;

    step(
        "leave",
        (|| {
            let before = read(&settings);
            main.eval("location.hash = '#/tools'")
                .map_err(|e| e.to_string())?;
            until(
                main,
                "Claude Code's page to close",
                &format!("return {} === null;", within(page)),
            )?;
            main.eval("location.hash = '#/tools/claude-code'")
                .map_err(|e| e.to_string())?;
            until(
                main,
                "Claude Code's page to open again",
                &format!("return {} !== null;", within(page)),
            )?;
            std::thread::sleep(Duration::from_millis(500));
            require(
                read(&settings) == before,
                "leaving and opening the page changed the file",
            )
        })(),
    )
}

fn redact(env: &Value, key: &str) -> String {
    env.to_string().replace(key, "<key>")
}
