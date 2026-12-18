use super::admission::{dialog_text, ok, press, require};
use super::device::wait_for_nav_entry;
use super::program::processes;
use super::routing::{call, enable, install, showing, Page};
use super::{eval, log, wait_for};
use serde_json::{json, Value};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, Webview};

fn unasked(page: &mut Page, id: &str, op: &str, input: Value) -> Result<Value, String> {
    let call = page.send(id, op, input.clone())?;
    let deadline = Instant::now() + Duration::from_secs(60);
    loop {
        if let Some(r) = eval(
            page.webview(),
            &format!("window.__route.replies[{}] ?? null", json!(call)),
        )
        .filter(|v| !v.is_null())
        {
            require(
                r.get("result").is_some(),
                format!("the page's {op} {input}: {r}"),
            )?;
            return Ok(r["result"].clone());
        }
        if showing() {
            press("alt+c")?;
            return Err(format!(
                "the page's {op} {input} asked a native confirmation"
            ));
        }
        if Instant::now() > deadline {
            return Err(format!("the page's {op} {input}: no answer"));
        }
        std::thread::sleep(Duration::from_millis(200));
    }
}

fn forbidden(r: &Value, what: &str) -> Result<(), String> {
    require(
        r["error"]["code"] == "forbidden" && r.get("result").is_none(),
        format!("{what} should be refused as forbidden: {r}"),
    )
}

fn synced(page: &mut Page, hub: &str, now: bool) -> Result<Value, String> {
    let mut r = unasked(page, hub, "sync", json!({"now": now}))?;
    let deadline = Instant::now() + Duration::from_secs(120);
    while r["running"] == true {
        if Instant::now() > deadline {
            return Err(format!("the sync did not end: {r}"));
        }
        std::thread::sleep(Duration::from_millis(300));
        r = unasked(page, hub, "sync", json!({}))?;
    }
    Ok(r)
}

fn counts(status: &Value, source: &str) -> Value {
    status["sources"]
        .as_array()
        .and_then(|a| a.iter().find(|s| s["id"] == source))
        .map(|s| {
            json!({"listed": s["listed"], "changed": s["changed"], "read": s["read"],
                "failed": s["failed"]})
        })
        .unwrap_or(Value::Null)
}

fn matches(got: &Value, want: &Value, what: &str) -> Result<(), String> {
    let mut rest = got.clone();
    let mut wanted = want.clone();
    for o in [&mut rest, &mut wanted] {
        if let Some(m) = o.as_object_mut() {
            for k in ["calendar", "hours", "sync"] {
                m.remove(k);
            }
        }
    }
    require(
        rest == wanted,
        format!("{what}: the report\n  {rest}\nis not the expected\n  {wanted}"),
    )?;
    let cal = &got["calendar"];
    let want_cal = &want["calendar"];
    let totals = cal["totals"].as_array().cloned().unwrap_or_default();
    require(
        cal["start"] == want_cal["start"] && Some(totals.len() as u64) == want_cal["days"].as_u64(),
        format!(
            "{what}: the calendar should start {} and hold {} days: {cal}",
            want_cal["start"], want_cal["days"]
        ),
    )?;
    let start = want_cal["start"].as_str().unwrap_or_default();
    let nonzero = want_cal["nonzero"].as_object().cloned().unwrap_or_default();
    let mut found = 0;
    for (i, v) in totals.iter().enumerate() {
        let date = day_after(start, i as i64);
        let expected = nonzero.get(&date).cloned().unwrap_or(json!(0));
        require(
            *v == expected,
            format!("{what}: the calendar's {date} is {v}, not {expected}"),
        )?;
        if expected != 0 {
            found += 1;
        }
    }
    require(
        found == nonzero.len(),
        format!("{what}: the calendar misses some of {nonzero:?}"),
    )?;
    let hours = got["hours"].as_array().cloned().unwrap_or_default();
    require(
        hours.len() == 7
            && hours
                .iter()
                .all(|r| r.as_array().is_some_and(|r| r.len() == 24)),
        format!("{what}: the hours should be 7 rows of 24: {}", got["hours"]),
    )?;
    for (d, row) in hours.iter().enumerate() {
        for (h, v) in row.as_array().into_iter().flatten().enumerate() {
            let expected = want["hours"][format!("{d}:{h}")].clone();
            let expected = if expected.is_null() {
                json!(0)
            } else {
                expected
            };
            require(
                *v == expected,
                format!("{what}: hours {d}:{h} is {v}, not {expected}"),
            )?;
        }
    }
    Ok(())
}

fn day_after(date: &str, n: i64) -> String {
    let p: Vec<i64> = date.split('-').filter_map(|x| x.parse().ok()).collect();
    let (mut y, mut m, mut d) = (p[0], p[1], p[2]);
    for _ in 0..n {
        let leap = (y % 4 == 0 && y % 100 != 0) || y % 400 == 0;
        let len = match m {
            4 | 6 | 9 | 11 => 30,
            2 if leap => 29,
            2 => 28,
            _ => 31,
        };
        d += 1;
        if d > len {
            d = 1;
            m += 1;
            if m > 12 {
                m = 1;
                y += 1;
            }
        }
    }
    format!("{y:04}-{m:02}-{d:02}")
}

fn reports(page: &mut Page, hub: &str, cases: &Value, what: &str) -> Result<usize, String> {
    let mut n = 0;
    for case in cases.as_array().into_iter().flatten() {
        let got = unasked(page, hub, "report", case["input"].clone())?;
        matches(&got, &case["output"], &format!("{what} {}", case["input"]))?;
        n += 1;
    }
    Ok(n)
}

fn write_lines(spec: &Value) -> Result<(), String> {
    let path = Path::new(spec["path"].as_str().unwrap_or_default());
    std::fs::create_dir_all(path.parent().ok_or("no folder")?).map_err(|e| e.to_string())?;
    let mut f = std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(path)
        .map_err(|e| format!("{}: {e}", path.display()))?;
    for line in spec["lines"].as_array().into_iter().flatten() {
        writeln!(f, "{}", line.as_str().unwrap_or_default()).map_err(|e| e.to_string())?;
    }
    Ok(())
}

fn keep_lines(spec: &Value) -> Result<(), String> {
    let path = Path::new(spec["path"].as_str().unwrap_or_default());
    let text = std::fs::read_to_string(path).map_err(|e| format!("{}: {e}", path.display()))?;
    let keep = spec["keep"].as_u64().unwrap_or(0) as usize;
    let kept: String = text.split_inclusive('\n').take(keep).collect();
    std::fs::write(path, kept).map_err(|e| format!("{}: {e}", path.display()))
}

fn no_canary(canaries: &[String], text: &str, what: &str) -> Result<(), String> {
    match canaries.iter().find(|c| text.contains(c.as_str())) {
        Some(c) => Err(format!("{what} holds the canary {c}")),
        None => Ok(()),
    }
}

fn folder_text(dir: &Path) -> Result<String, String> {
    let mut text = String::new();
    let mut files = 0;
    for entry in std::fs::read_dir(dir).map_err(|e| format!("{}: {e}", dir.display()))? {
        let path = entry.map_err(|e| e.to_string())?.path();
        if path.is_file() {
            text.push_str(&String::from_utf8_lossy(
                &std::fs::read(&path).map_err(|e| format!("{}: {e}", path.display()))?,
            ));
            files += 1;
        }
    }
    require(files > 0, format!("{} holds no file", dir.display()))?;
    Ok(text)
}

fn session_source(
    app: &AppHandle,
    main: &Webview,
    expect: &Value,
    spec: &Value,
    hub: &str,
    program: &dyn Fn(&str) -> PathBuf,
) -> Result<(), String> {
    let id = spec["id"].as_str().unwrap_or_default().to_string();
    let canaries: Vec<String> = spec["canaries"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|c| c.as_str().map(String::from))
        .collect();
    let mut page = Page::open(app, main, hub)?;
    install(
        main,
        "curated",
        &id,
        expect["versions"][&id].as_str().unwrap_or_default(),
    )?;
    require(
        program(&id).is_file(),
        format!("{} is not installed", program(&id).display()),
    )?;
    enable(app, main, &id)?;
    let mut seen = String::new();
    let mut check =
        |page: &mut Page, sync: &str, cases: &Value, what: &str| -> Result<(), String> {
            let s = synced(page, hub, true)?;
            require(
                counts(&s, &id) == spec["syncs"][sync],
                format!("the {what} sync of {id}: {s}"),
            )?;
            for case in cases.as_array().into_iter().flatten() {
                let got = unasked(page, hub, "report", case["input"].clone())?;
                seen.push_str(&got.to_string());
                matches(&got, &case["output"], &format!("{id} {what}"))?;
            }
            Ok(())
        };
    check(&mut page, "first", &spec["reports"]["first"], "first")?;
    check(&mut page, "repeat", &spec["reports"]["first"], "repeated")?;
    write_lines(&spec["writes"]["append"])?;
    check(&mut page, "after", &spec["reports"]["after"], "appended")?;
    check(&mut page, "repeat", &spec["reports"]["after"], "last")?;
    no_canary(&canaries, &seen, "a report")?;
    let data = app
        .path()
        .app_data_dir()
        .map_err(|e| e.to_string())?
        .join("tools")
        .join(hub);
    let stored = folder_text(&data)?;
    let model = spec["model"].as_str().unwrap_or_default();
    require(
        stored.contains(model) && seen.contains(model),
        format!("the store and the reports should hold the model {model}: the canary search reads nothing"),
    )?;
    no_canary(&canaries, &stored, "the hub's store")?;
    wait_for(&format!("{id} to stop when idle"), || {
        processes(&program(&id)).is_empty().then_some(())
    })?;
    ok(main, "device_enable", json!({"id": id, "enabled": false}))?;
    write_lines(&spec["writes"]["add"])?;
    let s = synced(&mut page, hub, true)?;
    require(
        counts(&s, &id).is_null(),
        format!("a sync with {id} disabled should schedule nothing for it: {s}"),
    )?;
    let mut later = String::new();
    for case in spec["reports"]["disabled"].as_array().into_iter().flatten() {
        let got = unasked(&mut page, hub, "report", case["input"].clone())?;
        later.push_str(&got.to_string());
        matches(&got, &case["output"], &format!("{id} disabled"))?;
    }
    no_canary(&canaries, &later, "a report of the disabled source")?;
    no_canary(
        &canaries,
        &folder_text(&data)?,
        "the hub's store after the disable",
    )?;
    require(
        processes(&program(&id)).is_empty(),
        format!("the disabled {id} was started"),
    )?;
    page.close(main)
}

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let expect: Value = serde_json::from_slice(
        &std::fs::read(fixtures.join("expect.json")).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let hub = expect["hub"].as_str().unwrap_or_default().to_string();
    let parser = expect["parser"].as_str().unwrap_or_default().to_string();
    let peer = expect["peer"].as_str().unwrap_or_default().to_string();
    let store = app
        .path()
        .app_data_dir()
        .map_err(|e| e.to_string())?
        .join("device-packages")
        .join("store");
    let program = |id: &str| {
        store
            .join(expect["sha256"][id].as_str().unwrap_or_default())
            .join(expect["bin"][id].as_str().unwrap_or_default())
    };
    let mut out = json!({});
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("usage {name}: {e}"));

    step(
        "install",
        (|| {
            for id in [&peer, &parser, &hub] {
                install(
                    main,
                    "curated",
                    id,
                    expect["versions"][id].as_str().unwrap_or_default(),
                )?;
                require(
                    program(id).is_file(),
                    format!("{} is not installed", program(id).display()),
                )?;
            }
            let text = enable(app, main, &hub)?;
            require(
                text.contains(expect["kind"].as_str().unwrap_or_default()),
                format!("the hub's confirmation should name the kind it consumes: {text}"),
            )?;
            enable(app, main, &peer)?;
            enable(app, main, &parser)?;
            Ok(())
        })(),
    )?;

    let mut page = Page::open(app, main, &hub)?;
    step(
        "ingest",
        (|| {
            let r = call(main, &hub, "ingest", json!({}))?;
            require(
                r["ok"] == false && r["error"].as_str().unwrap_or_default().contains("host"),
                format!("the window calling the hub's ingest should be refused: {r}"),
            )?;
            let r = call(main, &hub, "sources", json!({}))?;
            require(r["ok"] == true, format!("the window's sources: {r}"))?;
            forbidden(
                &page.call(&hub, "ingest", json!({}))?,
                "the hub's page calling ingest",
            )?;
            let s = unasked(&mut page, &hub, "sources", json!({}))?;
            require(
                s["sources"]
                    .as_array()
                    .is_some_and(|a| a.iter().any(|x| x["id"] == parser.as_str())),
                format!("the hub's sources should list the parser: {s}"),
            )?;
            let want = &expect["peer_call"];
            let r = call(
                main,
                &parser,
                "relay",
                json!({"package": peer, "op": "summary", "input": {"items": want["items"]}}),
            )?;
            require(
                r["ok"] == true
                    && r["value"]["output"]["count"] == want["count"]
                    && r["value"]["output"]["longest"] == want["longest"],
                format!("the parser's relay of the peer's summary should succeed: {r}"),
            )?;
            let r = call(
                main,
                &parser,
                "relay",
                json!({"package": hub, "op": "ingest", "input": {}}),
            )?;
            require(
                r["ok"] == true && r["value"]["error"]["code"] == "permission",
                format!("the parser calling the hub's ingest should be refused: {r}"),
            )
        })(),
    )?;

    step(
        "roots",
        (|| {
            let root = expect["root"].as_str().unwrap_or_default();
            let call = page.send(&hub, "roots", json!({"source": parser, "roots": [root]}))?;
            let text = dialog_text(app)?;
            std::thread::sleep(Duration::from_millis(1100));
            press("alt+o")?;
            let r = page.reply(&call)?;
            std::thread::sleep(Duration::from_millis(1100));
            require(
                text.contains(&format!("{hub} roots")) && text.contains(root),
                format!("the roots confirmation should name the hub's roots and {root}: {text}"),
            )?;
            require(
                r["result"]["roots"] == json!([root]),
                format!("the confirmed roots: {r}"),
            )?;
            let r = unasked(&mut page, &hub, "settings", json!({"interval_minutes": 15}))?;
            require(
                r["interval_minutes"] == 15,
                format!("the interval set: {r}"),
            )
        })(),
    )?;

    step(
        "sync",
        (|| {
            let s = synced(&mut page, &hub, true)?;
            require(
                counts(&s, &parser) == expect["syncs"]["first"] && s["interval_minutes"] == 15,
                format!("the first sync: {s}"),
            )?;
            reports(&mut page, &hub, &expect["reports"]["first"], "first")?;
            let s = synced(&mut page, &hub, true)?;
            require(
                counts(&s, &parser) == expect["syncs"]["repeat"],
                format!("a repeated sync should read nothing: {s}"),
            )?;
            reports(&mut page, &hub, &expect["reports"]["first"], "repeated")?;
            write_lines(&expect["writes"]["append"])?;
            write_lines(&expect["writes"]["add"])?;
            let s = synced(&mut page, &hub, true)?;
            require(
                counts(&s, &parser) == expect["syncs"]["append"],
                format!("the sync after the append: {s}"),
            )?;
            let n = reports(&mut page, &hub, &expect["reports"]["second"], "appended")?;
            out["reports"] = json!(n + 2);
            Ok(())
        })(),
    )?;
    page.close(main)?;

    step(
        "rights",
        (|| {
            let mut other = Page::open(app, main, &parser)?;
            forbidden(
                &other.call(
                    &hub,
                    "report",
                    expect["reports"]["first"][0]["input"].clone(),
                )?,
                "the parser's page calling the hub's report",
            )?;
            forbidden(
                &other.call(&hub, "ingest", json!({}))?,
                "the parser's page calling the hub's ingest",
            )?;
            other.close(main)
        })(),
    )?;

    let mut page = Page::open(app, main, &hub)?;
    step(
        "cancel",
        (|| {
            write_lines(&expect["writes"]["pause"])?;
            let mut s = unasked(&mut page, &hub, "sync", json!({"now": true}))?;
            let staged = |s: &Value| {
                s["sources"]
                    .as_array()
                    .and_then(|a| a.iter().find(|x| x["id"] == parser.as_str()))
                    .and_then(|x| x["staged"].as_u64())
                    .unwrap_or(0)
            };
            let deadline = Instant::now() + Duration::from_secs(60);
            while staged(&s) == 0 {
                require(
                    s["running"] == true && Instant::now() < deadline,
                    format!("the sync should stage a part of the paused file: {s}"),
                )?;
                std::thread::sleep(Duration::from_millis(300));
                s = unasked(&mut page, &hub, "sync", json!({}))?;
            }
            out["staged"] = json!(staged(&s));
            ok(
                main,
                "device_enable",
                json!({"id": parser, "enabled": false}),
            )?;
            let s = synced(&mut page, &hub, false)?;
            require(
                counts(&s, &parser)["read"] == 0,
                format!("the cancelled sync read no file: {s}"),
            )?;
            reports(
                &mut page,
                &hub,
                &expect["reports"]["cancelled"],
                "cancelled",
            )?;
            let s = synced(&mut page, &hub, true)?;
            require(
                s["sources"] == json!([]),
                format!("a sync with the parser disabled schedules nothing: {s}"),
            )?;
            require(
                processes(&program(&parser)).is_empty(),
                "a disabled parser was started",
            )
        })(),
    )?;
    page.close(main)?;

    let codex = expect["codex"]["id"]
        .as_str()
        .unwrap_or_default()
        .to_string();
    let canaries: Vec<String> = expect["codex"]["canaries"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|c| c.as_str().map(String::from))
        .collect();
    let mut page = Page::open(app, main, &hub)?;
    step(
        "codex",
        (|| {
            install(
                main,
                "curated",
                &codex,
                expect["versions"][&codex].as_str().unwrap_or_default(),
            )?;
            require(
                program(&codex).is_file(),
                format!("{} is not installed", program(&codex).display()),
            )?;
            enable(app, main, &codex)?;
            let mut seen = String::new();
            let mut check =
                |page: &mut Page, sync: &str, cases: &Value, what: &str| -> Result<(), String> {
                    let s = synced(page, &hub, true)?;
                    require(
                        counts(&s, &codex) == expect["codex"]["syncs"][sync],
                        format!("the {what} sync of the Codex source: {s}"),
                    )?;
                    for case in cases.as_array().into_iter().flatten() {
                        let got = unasked(page, &hub, "report", case["input"].clone())?;
                        seen.push_str(&got.to_string());
                        matches(&got, &case["output"], &format!("codex {what}"))?;
                    }
                    Ok(())
                };
            check(
                &mut page,
                "first",
                &expect["codex"]["reports"]["first"],
                "first",
            )?;
            check(
                &mut page,
                "repeat",
                &expect["codex"]["reports"]["first"],
                "repeated",
            )?;
            write_lines(&expect["codex"]["writes"]["append"])?;
            keep_lines(&expect["codex"]["writes"]["rewind"])?;
            check(
                &mut page,
                "after",
                &expect["codex"]["reports"]["after"],
                "appended and rewound",
            )?;
            check(
                &mut page,
                "repeat",
                &expect["codex"]["reports"]["after"],
                "last",
            )?;
            no_canary(&canaries, &seen, "a report")?;
            let data = app
                .path()
                .app_data_dir()
                .map_err(|e| e.to_string())?
                .join("tools")
                .join(&hub);
            let stored = folder_text(&data)?;
            require(
                stored.contains("gpt-5.5-mini") && seen.contains("gpt-5.5-mini"),
                "the store and the reports should hold the Codex models: the canary search reads nothing",
            )?;
            no_canary(&canaries, &stored, "the hub's store")?;
            wait_for("the Codex parser to stop when idle", || {
                processes(&program(&codex)).is_empty().then_some(())
            })?;
            Ok(())
        })(),
    )?;
    page.close(main)?;

    let claude = expect["claude"]["id"]
        .as_str()
        .unwrap_or_default()
        .to_string();
    let canaries: Vec<String> = expect["claude"]["canaries"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|c| c.as_str().map(String::from))
        .collect();
    let mut page = Page::open(app, main, &hub)?;
    step(
        "claude",
        (|| {
            install(
                main,
                "curated",
                &claude,
                expect["versions"][&claude].as_str().unwrap_or_default(),
            )?;
            require(
                program(&claude).is_file(),
                format!("{} is not installed", program(&claude).display()),
            )?;
            enable(app, main, &claude)?;
            let mut seen = String::new();
            let mut check = |page: &mut Page, sync: &str, cases: &str| -> Result<(), String> {
                let s = synced(page, &hub, true)?;
                require(
                    counts(&s, &claude) == expect["claude"]["syncs"][sync],
                    format!("the {sync} sync of the Claude Code source: {s}"),
                )?;
                require(
                    counts(&s, &codex) == expect["claude"]["syncs"]["codex"],
                    format!("the {sync} sync of the Codex source beside Claude Code: {s}"),
                )?;
                for case in expect["claude"]["reports"][cases]
                    .as_array()
                    .into_iter()
                    .flatten()
                {
                    let got = unasked(page, &hub, "report", case["input"].clone())?;
                    seen.push_str(&got.to_string());
                    let what = format!("claude {sync} ({})", case["name"]);
                    matches(&got, &case["output"], &what)?;
                }
                Ok(())
            };
            check(&mut page, "first", "first")?;
            check(&mut page, "repeat", "first")?;
            write_lines(&expect["claude"]["writes"]["append"])?;
            check(&mut page, "after", "after")?;
            no_canary(&canaries, &seen, "a report")?;
            let data = app
                .path()
                .app_data_dir()
                .map_err(|e| e.to_string())?
                .join("tools")
                .join(&hub);
            let stored = folder_text(&data)?;
            require(
                stored.contains("claude-sonnet-4-5") && seen.contains("claude-sonnet-4-5"),
                "the store and the reports should hold the Claude models: the canary search reads nothing",
            )?;
            no_canary(&canaries, &stored, "the hub's store")?;
            wait_for("the Claude Code parser to stop when idle", || {
                processes(&program(&claude)).is_empty().then_some(())
            })?;
            Ok(())
        })(),
    )?;
    page.close(main)?;
    step(
        "omp",
        session_source(app, main, &expect, &expect["omp"], &hub, &program),
    )?;

    step(
        "pi",
        session_source(app, main, &expect, &expect["pi"], &hub, &program),
    )?;

    let opencode = expect["opencode"]["id"]
        .as_str()
        .unwrap_or_default()
        .to_string();
    let canaries: Vec<String> = expect["opencode"]["canaries"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|c| c.as_str().map(String::from))
        .collect();
    let files = &expect["opencode"]["files"];
    let path = |k: &str| PathBuf::from(files[k].as_str().unwrap_or_default());
    let untouched = |want: &str, what: &str| -> Result<(), String> {
        let db = std::fs::read(path("db")).map_err(|e| e.to_string())?;
        let copy = std::fs::read(path(want)).map_err(|e| e.to_string())?;
        require(db == copy, format!("{what}: the OpenCode database changed"))?;
        let mut names: Vec<String> = std::fs::read_dir(path("folder"))
            .map_err(|e| e.to_string())?
            .filter_map(|e| e.ok().and_then(|e| e.file_name().into_string().ok()))
            .collect();
        names.sort();
        require(
            json!(names) == files["entries"],
            format!("{what}: the OpenCode database's folder holds {names:?}"),
        )
    };
    let mut page = Page::open(app, main, &hub)?;
    step(
        "opencode",
        (|| {
            install(
                main,
                "curated",
                &opencode,
                expect["versions"][&opencode].as_str().unwrap_or_default(),
            )?;
            require(
                program(&opencode).is_file(),
                format!("{} is not installed", program(&opencode).display()),
            )?;
            enable(app, main, &opencode)?;
            let mut seen = String::new();
            let mut check = |page: &mut Page, sync: &str, cases: &str| -> Result<(), String> {
                let s = synced(page, &hub, true)?;
                require(
                    counts(&s, &opencode) == expect["opencode"]["syncs"][sync],
                    format!("the {sync} sync of the OpenCode source: {s}"),
                )?;
                for other in [&codex, &claude] {
                    let name = if *other == codex { "codex" } else { "claude" };
                    require(
                        counts(&s, other) == expect["opencode"]["syncs"][name],
                        format!("the {sync} sync of the {name} source beside OpenCode: {s}"),
                    )?;
                }
                for case in expect["opencode"]["reports"][cases]
                    .as_array()
                    .into_iter()
                    .flatten()
                {
                    let got = unasked(page, &hub, "report", case["input"].clone())?;
                    seen.push_str(&got.to_string());
                    let what = format!("opencode {sync} ({})", case["name"]);
                    matches(&got, &case["output"], &what)?;
                }
                Ok(())
            };
            check(&mut page, "first", "first")?;
            untouched("before", "after the first sync")?;
            check(&mut page, "repeat", "first")?;
            untouched("before", "after the repeated sync")?;
            std::fs::copy(path("after"), path("db")).map_err(|e| e.to_string())?;
            check(&mut page, "after", "after")?;
            untouched("after", "after the third sync")?;
            no_canary(&canaries, &seen, "a report")?;
            let data = app
                .path()
                .app_data_dir()
                .map_err(|e| e.to_string())?
                .join("tools")
                .join(&hub);
            let stored = folder_text(&data)?;
            require(
                stored.contains("gpt-5.5-mini") && seen.contains("gpt-5.5-mini"),
                "the store and the reports should hold the OpenCode models: the canary search reads nothing",
            )?;
            no_canary(&canaries, &stored, "the hub's store")?;
            wait_for("the OpenCode parser to stop when idle", || {
                processes(&program(&opencode)).is_empty().then_some(())
            })?;
            ok(
                main,
                "device_enable",
                json!({"id": opencode, "enabled": false}),
            )?;
            let s = synced(&mut page, &hub, true)?;
            require(
                counts(&s, &opencode).is_null(),
                format!("a sync with the OpenCode parser disabled schedules it: {s}"),
            )?;
            require(
                processes(&program(&opencode)).is_empty(),
                "a disabled OpenCode parser was started",
            )?;
            untouched("after", "after the sync with the parser disabled")
        })(),
    )?;
    page.close(main)?;

    let hermes = expect["hermes"]["id"]
        .as_str()
        .unwrap_or_default()
        .to_string();
    let canaries: Vec<String> = expect["hermes"]["canaries"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|c| c.as_str().map(String::from))
        .collect();
    let files = &expect["hermes"]["files"];
    let path = |k: &str| PathBuf::from(files[k].as_str().unwrap_or_default());
    let untouched = |want: &str, what: &str| -> Result<(), String> {
        let db = std::fs::read(path("db")).map_err(|e| e.to_string())?;
        let copy = std::fs::read(path(want)).map_err(|e| e.to_string())?;
        require(db == copy, format!("{what}: the Hermes database changed"))?;
        let mut names: Vec<String> = std::fs::read_dir(path("folder"))
            .map_err(|e| e.to_string())?
            .filter_map(|e| e.ok().and_then(|e| e.file_name().into_string().ok()))
            .collect();
        names.sort();
        require(
            json!(names) == files["entries"],
            format!("{what}: Hermes's home holds {names:?}"),
        )
    };
    let mut page = Page::open(app, main, &hub)?;
    step(
        "hermes",
        (|| {
            install(
                main,
                "curated",
                &hermes,
                expect["versions"][&hermes].as_str().unwrap_or_default(),
            )?;
            require(
                program(&hermes).is_file(),
                format!("{} is not installed", program(&hermes).display()),
            )?;
            enable(app, main, &hermes)?;
            let mut seen = String::new();
            let mut check = |page: &mut Page, sync: &str, cases: &str| -> Result<(), String> {
                let s = synced(page, &hub, true)?;
                require(
                    counts(&s, &hermes) == expect["hermes"]["syncs"][sync],
                    format!("the {sync} sync of the Hermes Agent source: {s}"),
                )?;
                for case in expect["hermes"]["reports"][cases]
                    .as_array()
                    .into_iter()
                    .flatten()
                {
                    let got = unasked(page, &hub, "report", case["input"].clone())?;
                    seen.push_str(&got.to_string());
                    let what = format!("hermes {sync} ({})", case["name"]);
                    matches(&got, &case["output"], &what)?;
                }
                Ok(())
            };
            check(&mut page, "first", "first")?;
            untouched("before", "after the first sync")?;
            check(&mut page, "repeat", "first")?;
            untouched("before", "after the repeated sync")?;
            std::fs::copy(path("after"), path("db")).map_err(|e| e.to_string())?;
            check(&mut page, "after", "after")?;
            untouched("after", "after the third sync")?;
            no_canary(&canaries, &seen, "a report")?;
            let data = app
                .path()
                .app_data_dir()
                .map_err(|e| e.to_string())?
                .join("tools")
                .join(&hub);
            let stored = folder_text(&data)?;
            require(
                stored.contains("gemini-3-flash") && seen.contains("gemini-3-flash"),
                "the store and the reports should hold the Hermes models: the canary search reads nothing",
            )?;
            no_canary(&canaries, &stored, "the hub's store")?;
            wait_for("the Hermes Agent parser to stop when idle", || {
                processes(&program(&hermes)).is_empty().then_some(())
            })?;
            ok(
                main,
                "device_enable",
                json!({"id": hermes, "enabled": false}),
            )?;
            let s = synced(&mut page, &hub, true)?;
            require(
                counts(&s, &hermes).is_null(),
                format!("a sync with the Hermes Agent parser disabled schedules it: {s}"),
            )?;
            require(
                processes(&program(&hermes)).is_empty(),
                "a disabled Hermes Agent parser was started",
            )?;
            untouched("after", "after the sync with the parser disabled")
        })(),
    )?;
    page.close(main)?;

    step(
        "page",
        (|| {
            let t = Instant::now();
            wait_for("the hub to stop when idle", || {
                processes(&program(&hub)).is_empty().then_some(())
            })?;
            out["idle_stop_secs"] = json!(t.elapsed().as_secs_f64());
            let route = format!("device/{hub}/usage");
            wait_for_nav_entry(main, &route)?;
            main.eval(format!("location.hash = {}", json!(format!("#/{route}"))))
                .map_err(|e| e.to_string())?;
            let label = wait_for(&format!("a page webview showing {hub}"), || {
                app.webviews().into_iter().find_map(|(label, w)| {
                    (label != crate::MAIN
                        && eval(&w, "document.querySelector('iframe')?.src ?? null")
                            .and_then(|v| v.as_str().map(|s| s.contains(&format!("/{hub}/"))))
                            == Some(true))
                    .then_some(label)
                })
            })?;
            wait_for("the hub's own page to start it", || {
                (!processes(&program(&hub)).is_empty()).then_some(())
            })?;
            std::thread::sleep(Duration::from_secs(2));
            main.eval("location.hash = '#/device'")
                .map_err(|e| e.to_string())?;
            wait_for(&format!("{label} to close"), || {
                app.get_webview(&label).is_none().then_some(())
            })?;
            Ok(())
        })(),
    )?;

    step(
        "idle",
        (|| {
            wait_for("the hub to stop when idle", || {
                processes(&program(&hub)).is_empty().then_some(())
            })?;
            wait_for("the peer to stop when idle", || {
                processes(&program(&peer)).is_empty().then_some(())
            })?;
            require(
                processes(&program(&parser)).is_empty(),
                "a parser process is left",
            )
        })(),
    )?;

    out["passed"] = json!(true);
    log("usage", out);
    Ok(())
}
