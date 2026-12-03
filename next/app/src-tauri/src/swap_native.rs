use super::admission::{dialog_text, ok, press, refused, require, settle, start};
use super::program::{alive, enable, processes, program_file, status, threads, ID};
use super::{log, wait_for};
use serde_json::{json, Value};
use std::collections::BTreeSet;
use std::path::PathBuf;
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, Webview};

const RUNS_AS_PROGRAM: &str = crate::confirmation::text::RUNS_AS_PROGRAM;
const SLOW_MS: u64 = 20_000;

fn call(main: &Webview, op: &str, input: Value) -> Result<Value, String> {
    ok(
        main,
        "program_call",
        json!({"package": ID, "op": op, "input": input}),
    )
}

fn summary(main: &Webview, items: &Value) -> Result<Value, String> {
    call(main, "summary", json!({"items": items}))
}

fn pid_of(v: &Value) -> Result<u64, String> {
    v["pid"].as_u64().ok_or(format!("no pid: {v}"))
}

fn package(main: &Webview) -> Result<Value, String> {
    super::admission::listed(main, ID)?.ok_or(format!("{ID} is not listed"))
}

fn install(app: &AppHandle, main: &Webview, version: &str, keys: &str) -> Result<Value, String> {
    let slot = start(
        main,
        "device_install",
        json!({"registry": "curated", "id": ID, "version": version}),
    )?;
    let text = dialog_text(app)?;
    require(
        text.contains(RUNS_AS_PROGRAM) && text.contains(ID) && text.contains(version),
        format!("the native confirmation for {version} shows: {text}"),
    )?;
    press(keys)?;
    settle(main, &slot)
}

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let expect: Value = serde_json::from_slice(
        &std::fs::read(fixtures.join("expect.json")).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let items = expect["items"].clone();
    let store = app
        .path()
        .app_data_dir()
        .map_err(|e| e.to_string())?
        .join("device-packages")
        .join("store");
    let sha = |v: &str| {
        expect["releases"][v]
            .as_str()
            .unwrap_or_default()
            .to_string()
    };
    let dir = |v: &str| store.join(sha(v));
    let program = |v: &str| program_file(&dir(v));
    let (p1, p2, p3) = (program("1.0.0"), program("1.1.0"), program("1.2.0"));
    let mut out = json!({});

    let first = summary(main, &items)?;
    let v1 = pid_of(&first)?;
    require(
        first["version"] == "1.0.0" && alive(v1),
        format!("1.0.0 before the swap: {first}"),
    )?;

    let slow = start(
        main,
        "program_call",
        json!({"package": ID, "op": "slow", "input": {"ms": SLOW_MS}}),
    )?;
    wait_for("the slow call to run", || {
        status(main).ok().filter(|s| s["state"] == "active")
    })?;
    let swapped_at = Instant::now();
    let r = install(app, main, "1.1.0", "alt+o")?;
    require(r["ok"] == true, format!("the swap to 1.1.0: {r}"))?;
    let s = status(main)?;
    let v2 = s["pid"].as_u64().unwrap_or_default();
    let draining: Vec<u64> = s["draining"]
        .as_array()
        .map(|a| a.iter().filter_map(|d| d["pid"].as_u64()).collect())
        .unwrap_or_default();
    require(
        v2 != 0 && v2 != v1 && alive(v2) && alive(v1) && draining == vec![v1],
        format!("just after the swap (1.0.0 is {v1}): {s}"),
    )?;
    require(
        processes(&p2).contains(&(v2 as u32)) && processes(&p1).contains(&(v1 as u32)),
        format!(
            "1.1.0's processes {:?}, 1.0.0's {:?}",
            processes(&p2),
            processes(&p1)
        ),
    )?;
    let p = package(main)?;
    require(
        p["active"]["version"] == "1.1.0"
            && p["last_good"]["version"] == "1.0.0"
            && p["enabled"] == true
            && p["authorized"] == true,
        format!("{ID} after the swap: {p}"),
    )?;
    let next = start(
        main,
        "program_call",
        json!({"package": ID, "op": "summary", "input": {"items": items}}),
    )?;
    let slow = settle(main, &slow)?;
    require(
        slow["ok"] == true && slow["value"]["version"] == "1.0.0" && slow["value"]["pid"] == v1,
        format!("the slow call: {slow}"),
    )?;
    let next = settle(main, &next)?;
    let n = &next["value"];
    require(
        next["ok"] == true
            && n["version"] == "1.1.0"
            && n["pid"] == v2
            && n["calls"] == 1
            && n["at"]
                .as_u64()
                .zip(slow["value"]["at"].as_u64())
                .is_some_and(|(next, slow)| next >= slow),
        format!("the call after the swap: {next}; the slow call: {slow}"),
    )?;
    require(
        swapped_at.elapsed() < Duration::from_millis(SLOW_MS) + Duration::from_secs(10),
        "the slow call took too long",
    )?;
    wait_for("1.0.0 to be reaped after its drain", || {
        let s = status(main).ok()?;
        (processes(&p1).is_empty() && s["draining"].as_array().is_some_and(|a| a.is_empty()))
            .then_some(())
    })?;
    let s = status(main)?;
    let names = threads();
    require(
        s["pid"] == v2
            && alive(v2)
            && s["draining"].as_array().is_some_and(|a| a.is_empty())
            && !names.iter().any(|t| t == "pluxy-prog-swap")
            && names.iter().filter(|t| *t == "pluxy-prog-sup").count() == 1,
        format!("after the drain: {s}; threads {names:?}"),
    )?;
    out["swap"] = json!({"from": v1, "to": v2, "slow": slow["value"], "next": n});

    let r = install(app, main, "1.2.0", "alt+c")?;
    require(
        r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("cancelled")),
        format!("the cancelled swap to 1.2.0: {r}"),
    )?;
    require(
        processes(&p3).is_empty() && !dir("1.2.0").exists(),
        "a cancelled swap left 1.2.0 running or installed",
    )?;
    out["cancelled"] = r["error"].clone();

    let r = install(app, main, "1.2.0", "alt+o")?;
    let e = r["error"].as_str().unwrap_or_default();
    require(
        r["ok"] == false && e.contains("incompatible") && e.contains("1.1.0"),
        format!("the swap to the incompatible 1.2.0: {r}"),
    )?;
    wait_for("1.2.0 to be reaped", || {
        processes(&p3).is_empty().then_some(())
    })?;
    require(
        !dir("1.2.0").exists(),
        "the refused 1.2.0 is still in the store",
    )?;
    let p = package(main)?;
    require(
        p["active"]["version"] == "1.1.0" && p["enabled"] == true && p["authorized"] == true,
        format!("{ID} after the refused swap: {p}"),
    )?;
    let again = summary(main, &items)?;
    require(
        again["pid"] == v2 && again["version"] == "1.1.0" && again["calls"] == 2,
        format!("1.1.0 after the refused swap: {again}"),
    )?;
    out["refused"] = json!(e);

    let mut backoffs = Vec::new();
    for n in 1..=5u64 {
        let r = super::admission::call(
            main,
            "program_call",
            json!({"package": ID, "op": "crash", "input": {}}),
        )?;
        let e = r["error"].as_str().unwrap_or_default().to_string();
        require(
            r["ok"] == false
                && e.contains("stopped before it answered crash")
                && e.contains("outcome is unknown")
                && !e.contains("extension_crashed"),
            format!("crash call {n}: {r}"),
        )?;
        let s = wait_for("the crash to be recorded", || {
            status(main)
                .ok()
                .filter(|s| s["state"] == "crashed" || s["state"] == "quarantined")
        })?;
        let unknown: Vec<&str> = s["unknown"]
            .as_array()
            .map(|a| a.iter().filter_map(|u| u["op"].as_str()).collect())
            .unwrap_or_default();
        require(
            s["crashes"] == n && unknown == ["crash"] && s["pid"].is_null(),
            format!("status after crash {n}: {s}"),
        )?;
        if n == 5 {
            require(
                s["state"] == "quarantined",
                format!("after five crashes: {s}"),
            )?;
            break;
        }
        let wait = s["retry_in_ms"].as_u64().unwrap_or_default();
        require(
            s["state"] == "crashed" && (1..=1000 << (n - 1)).contains(&wait),
            format!("the backoff after crash {n}: {s}"),
        )?;
        refused(
            main,
            "program_call",
            json!({"package": ID, "op": "summary", "input": {"items": items}}),
            "restart",
        )?;
        require(
            processes(&p2).is_empty(),
            "a call during the backoff started the tool",
        )?;
        std::thread::sleep(Duration::from_millis(wait + 200));
        let r = summary(main, &items)?;
        let pid = pid_of(&r)?;
        let reported: Vec<&str> = r["reported"]
            .as_array()
            .map(|a| a.iter().filter_map(|u| u["op"].as_str()).collect())
            .unwrap_or_default();
        require(
            r["calls"] == 1 && reported == ["crash"],
            format!("the first call after crash {n}: {r}"),
        )?;
        std::thread::sleep(Duration::from_secs(1));
        let names = threads();
        let s = status(main)?;
        require(
            alive(pid)
                && !names.iter().any(|t| t == "pluxy-prog-call")
                && names.iter().any(|t| t == "pluxy-prog-sup")
                && s["unknown"].as_array().is_some_and(|a| a.is_empty()),
            format!("after the restart: {s}; threads {names:?}"),
        )?;
        backoffs.push(wait);
    }
    let e = refused(
        main,
        "program_call",
        json!({"package": ID, "op": "summary", "input": {"items": items}}),
        "quarantined",
    )?;
    require(
        processes(&p2).is_empty(),
        "a call to a quarantined tool started it",
    )?;
    out["quarantine"] = json!({"backoff_ms": backoffs, "refused": e});
    ok(main, "device_enable", json!({"id": ID, "enabled": false}))?;
    enable(app, main)?;
    let r = summary(main, &items)?;
    let v2 = pid_of(&r)?;
    require(
        r["calls"] == 1 && r["version"] == "1.1.0",
        format!("the call after quarantine ended: {r}"),
    )?;
    let s = status(main)?;
    require(s["crashes"] == 0, format!("status after enable: {s}"))?;

    let slot = start(
        main,
        "program_call",
        json!({"package": ID, "op": "wait", "input": {}, "ticket": "swap-wait"}),
    )?;
    wait_for("the wait call to run", || {
        status(main).ok().filter(|s| s["state"] == "active")
    })?;
    ok(main, "program_cancel", json!({"ticket": "swap-wait"}))?;
    let r = settle(main, &slot)?;
    require(
        r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("cancelled")),
        format!("the cancelled call: {r}"),
    )?;
    let after = summary(main, &items)?;
    require(
        after["pid"] == v2 && after["calls"] == 3,
        format!("the call after the cancel: {after}"),
    )?;
    let idle = Instant::now();
    wait_for("1.1.0 to stop when idle", || {
        processes(&p2).is_empty().then_some(())
    })?;
    std::thread::sleep(Duration::from_millis(500));
    let names = threads();
    let s = status(main)?;
    require(
        idle.elapsed() >= Duration::from_secs(29)
            && !names.iter().any(|t| t.starts_with("pluxy-prog"))
            && s["state"] == "idle",
        format!(
            "the idle stop after {:?}: {s}; threads {names:?}",
            idle.elapsed()
        ),
    )?;

    let unchanged = |what: &str| -> Result<(), String> {
        let p = package(main)?;
        require(
            p["active"]["version"] == "1.1.0"
                && p["last_good"]["version"] == "1.0.0"
                && processes(&p1).is_empty(),
            format!("{ID} after {what}: {p}"),
        )
    };
    let slot = start(main, "device_rollback", json!({"id": ID}))?;
    dialog_text(app)?;
    press("alt+c")?;
    let r = settle(main, &slot)?;
    require(
        r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("cancelled")),
        format!("the cancelled rollback: {r}"),
    )?;
    unchanged("the cancelled rollback")?;
    require(
        package(main)?["authorized"] == true,
        "the cancelled rollback disabled 1.1.0",
    )?;
    out["rollback_cancelled"] = r["error"].clone();

    let slot = start(main, "device_rollback", json!({"id": ID}))?;
    dialog_text(app)?;
    ok(main, "device_enable", json!({"id": ID, "enabled": false}))?;
    press("alt+o")?;
    let r = settle(main, &slot)?;
    let e = r["error"].as_str().unwrap_or_default();
    require(
        r["ok"] == false && e.contains("not an enabled native tool"),
        format!("the rollback of a tool disabled meanwhile: {r}"),
    )?;
    unchanged("the refused rollback")?;
    require(
        package(main)?["enabled"] == false,
        "the refused rollback enabled 1.1.0",
    )?;
    out["rollback_refused"] = json!(e);
    enable(app, main)?;

    let slot = start(main, "device_rollback", json!({"id": ID}))?;
    let text = dialog_text(app)?;
    require(
        text.contains(RUNS_AS_PROGRAM) && text.contains("1.0.0"),
        format!("the rollback's native confirmation shows: {text}"),
    )?;
    press("alt+o")?;
    let r = settle(main, &slot)?;
    require(r["ok"] == true, format!("the rollback: {r}"))?;
    let p = package(main)?;
    require(
        p["active"]["version"] == "1.0.0"
            && p["last_good"]["version"] == "1.1.0"
            && p["authorized"] == true,
        format!("{ID} after the rollback: {p}"),
    )?;
    let last = summary(main, &items)?;
    let (pid, child) = (
        last["pid"].as_u64().unwrap_or_default(),
        last["child"].as_u64().unwrap_or_default(),
    );
    require(
        last["version"] == "1.0.0"
            && alive(pid)
            && alive(child)
            && processes(&p1) == BTreeSet::from([pid as u32, child as u32]),
        format!("1.0.0 after the rollback: {last}"),
    )?;
    out["program"] = json!(p1);
    out["quit_pids"] = json!([pid, child]);
    out["passed"] = json!(true);
    log("swap", out);
    Ok(())
}
