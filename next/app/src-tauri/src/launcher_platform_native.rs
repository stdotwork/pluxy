use super::admission::{dialog_text, ok, press, require, settle, start};
use super::procs::{alive, processes};
use super::routing::{enable, install, showing};
use super::vault::type_key;
use super::{eval, log, ui, wait_for};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Webview};

const EXECUTION: &str = "pluxy/execution";
const AGENT: &str = "pluxy-fixture-agent";
const CLIENT: &str = "Fixture agent";
const TERMINAL_CLIENT: &str = "Fixture terminal";
const NOTICE: &str = crate::confirmation::text::NOTICE_TITLE;
const LABEL: &str = "fixture launcher key";
const SECRET_NAME: &str = "FIXTURE_LAUNCH_KEY";
const ASKED: (&str, &str) = ("FIXTURE_LAUNCH_VALUE", "set-by-the-launch");
const CANARY: &str = "PLUXY_TEST_LAUNCHER_CANARY";
#[cfg(windows)]
const KINDS: &[&str] = &["console", "cmd", "powershell"];
#[cfg(target_os = "macos")]
const KINDS: &[&str] = &["terminal"];
#[cfg(target_os = "macos")]
const WINDOW_NAMES: &[&str] = &[
    "TERM",
    "COLORTERM",
    "TERM_PROGRAM",
    "TERM_PROGRAM_VERSION",
    "TERM_SESSION_ID",
    "TERMINFO",
    "LC_TERMINAL",
    "LC_TERMINAL_VERSION",
    "PATH",
];
#[cfg(windows)]
const WINDOW_NAMES: &[&str] = &[];
#[cfg(target_os = "macos")]
const CLIENT_FOLDERS: &[&str] = &[
    "~/.local/bin",
    "~/.npm-global/bin",
    "~/.bun/bin",
    "~/.cargo/bin",
    "~/.volta/bin",
    "~/Library/pnpm",
    "~/bin",
    "/opt/homebrew/bin",
    "/usr/local/bin",
];

fn plain(path: PathBuf) -> PathBuf {
    #[cfg(windows)]
    if let Some(rest) = path.to_str().and_then(|s| s.strip_prefix(r"\\?\")) {
        if rest.as_bytes().get(1) == Some(&b':') {
            return PathBuf::from(rest);
        }
    }
    path
}

fn canonical(path: &Path) -> Result<PathBuf, String> {
    std::fs::canonicalize(path)
        .map(plain)
        .map_err(|e| format!("{}: {e}", path.display()))
}

fn same_file(a: &str, b: &Path) -> bool {
    match (canonical(Path::new(a.trim())), canonical(b)) {
        (Ok(x), Ok(y)) => x == y,
        _ => false,
    }
}

fn shown(s: &str) -> String {
    let j = json!(s).to_string();
    j[1..j.len() - 1].to_string()
}

fn dialog_with(app: &AppHandle, needles: &[&str]) -> Result<String, String> {
    let mut last = String::new();
    wait_for(&format!("a native confirmation naming {needles:?}"), || {
        let t = dialog_text(app).ok()?;
        last.clone_from(&t);
        needles.iter().all(|n| t.contains(n)).then_some(t)
    })
    .map_err(|e| format!("{e}; it said: {last}"))
}

fn unasked(main: &Webview, slot: &str) -> Result<Value, String> {
    let deadline = Instant::now() + Duration::from_secs(60);
    loop {
        if let Some(r) = eval(
            main,
            &format!("window.__pluxyAdmission?.[{}] ?? null", json!(slot)),
        )
        .filter(|v| !v.is_null())
        {
            return Ok(r);
        }
        if showing() {
            press("alt+c")?;
            return Err("a native confirmation showed for a remembered launch".into());
        }
        require(Instant::now() < deadline, "no answer")?;
        std::thread::sleep(Duration::from_millis(100));
    }
}

fn refused_unasked(main: &Webview, input: Value, says: &str) -> Result<String, String> {
    let r = unasked(
        main,
        &start(main, "launcher_launch", json!({ "launch": input.clone() }))?,
    )?;
    let error = r["error"].as_str().unwrap_or_default().to_string();
    require(
        r["ok"] == false && error.contains(says),
        format!("the launch {input} should be refused with {says:?}: {r}"),
    )?;
    Ok(error)
}

fn launch_new(
    app: &AppHandle,
    main: &Webview,
    input: Value,
    needles: &[&str],
    hidden: &[&str],
    remember: bool,
) -> Result<Value, String> {
    let slot = start(main, "launcher_launch", json!({ "launch": input }))?;
    let text = dialog_with(app, needles)?;
    if let Some(h) = hidden.iter().find(|h| text.contains(**h)) {
        press("alt+c")?;
        return Err(format!(
            "the launch's confirmation shows a value it must not ({} characters)",
            h.len()
        ));
    }
    if remember {
        press("alt+r")?;
    }
    press("alt+o")?;
    let r = settle(main, &slot)?;
    require(r["ok"] == true, format!("the confirmed launch: {r}"))?;
    Ok(r["value"].clone())
}

fn record(path: &Path, not: u64) -> Result<Value, String> {
    wait_for(&format!("the agent's record {}", path.display()), || {
        std::fs::read(path)
            .ok()
            .and_then(|b| serde_json::from_slice::<Value>(&b).ok())
            .filter(|r| r["pid"].as_u64().is_some_and(|p| p != not))
    })
}

fn stop(dir: &Path) -> Result<(), String> {
    std::fs::write(dir.join("stop"), "").map_err(|e| format!("{}: {e}", dir.display()))
}

fn notice(app: &AppHandle, needles: &[&str]) -> Result<String, String> {
    let mut last = String::new();
    wait_for(&format!("a launch notice naming {needles:?}"), || {
        let t = ui::texts(app, NOTICE).ok()?.join("\n");
        last.clone_from(&t);
        needles.iter().all(|n| t.contains(n)).then_some(t)
    })
    .map_err(|e| format!("{e}; the notice said: {last}"))
}

fn same_name(a: &str, b: &str) -> bool {
    if cfg!(windows) {
        a.eq_ignore_ascii_case(b)
    } else {
        a == b
    }
}

fn launch_path() -> Option<String> {
    let path = std::env::var_os("PATH")?;
    #[cfg(target_os = "macos")]
    let path = {
        let home = std::env::var_os("HOME")
            .map(PathBuf::from)
            .filter(|h| h.is_absolute());
        let mut entries: Vec<PathBuf> = std::env::split_paths(&path).collect();
        for f in CLIENT_FOLDERS {
            let d = match (f.strip_prefix("~/"), &home) {
                (Some(rest), Some(h)) => h.join(rest),
                (Some(_), None) => continue,
                (None, _) => PathBuf::from(f),
            };
            if d.is_dir() && !entries.contains(&d) {
                entries.push(d);
            }
        }
        std::env::join_paths(entries).ok()?
    };
    Some(path.to_string_lossy().into_owned())
}

/// On macOS CoreFoundation, which the agent links, sets `__CF_USER_TEXT_ENCODING` in its own
/// environment as it starts.
fn check_environment(env: &Value, set: &[(&str, &str)], window: bool) -> Result<(), String> {
    let own = |name: &str| cfg!(target_os = "macos") && name == "__CF_USER_TEXT_ENCODING";
    let from_window = |name: &str| window && WINDOW_NAMES.iter().any(|w| same_name(w, name));
    let base = |name: &str| {
        crate::spawn::BASE.iter().any(|b| same_name(b, name)) || name.starts_with("LC_")
    };
    let map = env
        .as_object()
        .ok_or(format!("no environment in the record: {env}"))?;
    for name in map.keys() {
        require(
            base(name) || from_window(name) || set.iter().any(|(k, _)| same_name(k, name)),
            format!("the agent got {name}, which nothing selected or asked for"),
        )?;
    }
    for (k, v) in std::env::vars_os() {
        let k = k.to_string_lossy();
        if !base(&k) || own(&k) || from_window(&k) {
            continue;
        }
        let want = if same_name(&k, "PATH") {
            launch_path()
        } else {
            Some(v.to_string_lossy().into_owned())
        };
        let got = map.iter().find(|(n, _)| same_name(n, &k)).map(|(_, v)| v);
        require(
            got.and_then(Value::as_str) == want.as_deref(),
            format!("the agent's {k} is not the launch's: {got:?}, expected {want:?}"),
        )?;
    }
    for (k, v) in set {
        require(
            map.iter()
                .any(|(n, got)| same_name(n, k) && got.as_str() == Some(v)),
            format!("the agent did not get the {k} the launch set"),
        )?;
    }
    require(
        map.keys().any(|k| same_name(k, "PATH")),
        "the agent has no PATH",
    )?;
    let canary = std::env::var(CANARY).map_err(|_| format!("the app has no {CANARY}"))?;
    require(
        !map.keys().any(|k| same_name(k, CANARY)) && !env.to_string().contains(&canary),
        format!("the agent got the app's {CANARY}"),
    )
}

#[cfg(windows)]
fn tray_click(app: &AppHandle, label: &str) -> Result<(), String> {
    use tauri::menu::ContextMenu;
    use windows::Win32::Foundation::{HWND, LPARAM, WPARAM};
    use windows::Win32::UI::WindowsAndMessaging::{
        GetMenuItemCount, GetMenuItemID, GetMenuStringW, PostMessageW, HMENU, MF_BYPOSITION,
        WM_COMMAND,
    };
    let menu = crate::launcher::start_menu().ok_or("no Start… menu")?;
    let hmenu = HMENU(menu.hpopupmenu().map_err(|e| e.to_string())? as _);
    let tray = app.tray_by_id("pluxy").ok_or("no tray icon")?;
    let hwnd = tray
        .with_inner_tray_icon(|t| t.window_handle() as isize)
        .map_err(|e| e.to_string())?;
    let n = unsafe { GetMenuItemCount(Some(hmenu)) };
    let mut found = Vec::new();
    for i in 0..n.max(0) {
        let mut buf = [0u16; 512];
        let len = unsafe { GetMenuStringW(hmenu, i as u32, Some(&mut buf), MF_BYPOSITION) };
        let text = String::from_utf16_lossy(&buf[..len.max(0) as usize]);
        if text == label {
            let id = unsafe { GetMenuItemID(hmenu, i) };
            return unsafe {
                PostMessageW(
                    Some(HWND(hwnd as _)),
                    WM_COMMAND,
                    WPARAM(id as usize),
                    LPARAM(0),
                )
            }
            .map_err(|e| format!("posting the item's command: {e}"));
        }
        found.push(text);
    }
    Err(format!("no Start… item {label:?}: {found:?}"))
}

fn tray_start(
    app: &AppHandle,
    items: &[(String, String, bool)],
    label: &str,
) -> Result<(), String> {
    #[cfg(windows)]
    {
        let _ = items;
        tray_click(app, label)
    }
    #[cfg(not(windows))]
    {
        let id = items
            .iter()
            .find(|(_, text, _)| text == label)
            .map(|(id, _, _)| id.clone())
            .ok_or(format!("no Start… item {label:?}: {items:?}"))?;
        let handle = app.clone();
        app.run_on_main_thread(move || crate::tray_menu_event(&handle, &id))
            .map_err(|e| e.to_string())
    }
}

fn tray_items(
    what: &str,
    want: impl Fn(&[(String, String, bool)]) -> bool,
) -> Result<Vec<(String, String, bool)>, String> {
    let mut last = None;
    wait_for(what, || {
        let items = crate::launcher::tray_items();
        last.clone_from(&items);
        items.filter(|i| want(i))
    })
    .map_err(|e| format!("{e}; the Start… menu had {last:?}"))
}

fn entries(main: &Webview) -> Result<Vec<Value>, String> {
    let s = ok(main, "launcher_state", json!({}))?;
    Ok(s["entries"].as_array().cloned().unwrap_or_default())
}

fn enabled(main: &Webview) -> Result<bool, String> {
    let list = ok(main, "device_list", json!({}))?;
    Ok(list["packages"]
        .as_array()
        .and_then(|a| a.iter().find(|p| p["id"] == EXECUTION).cloned())
        .is_some_and(|p| p["enabled"] == true))
}

fn pids(r: &Value) -> Vec<u64> {
    [&r["pid"], &r["child"]]
        .iter()
        .filter_map(|p| p.as_u64())
        .collect()
}

#[cfg(windows)]
fn in_helpers_console(r: &Value, helper: &Path) -> Result<Vec<u64>, String> {
    let c = &r["console"];
    let attached: Vec<u64> = c["processes"]
        .as_array()
        .map(|a| a.iter().filter_map(Value::as_u64).collect())
        .unwrap_or_default();
    require(
        c["window"] == true && attached.contains(&r["pid"].as_u64().unwrap_or(0)),
        format!("the agent has no console window of its own: {c}"),
    )?;
    let helpers = processes(helper);
    require(
        attached.iter().any(|p| helpers.contains(&(*p as u32))),
        format!(
            "no process on the agent's console runs {}: {c}, those running it are {helpers:?}",
            helper.display()
        ),
    )?;
    require(
        r["in_job"] == false,
        format!("the agent runs in a job: {}", r["in_job"]),
    )?;
    Ok(attached)
}

#[cfg(windows)]
fn after_exit(kind: &str, dir: &Path, attached: &[u64]) -> Result<String, String> {
    let file = dir.join("pluxy-after-exit");
    require(
        !file.exists(),
        format!("the {kind} window ran its after-exit step while its agent ran"),
    )?;
    stop(dir)?;
    let text = wait_for(&format!("the {kind} window's after-exit step"), || {
        let t = std::fs::read_to_string(&file).ok()?;
        (t == "held" || t.ends_with('\n')).then_some(t)
    })?;
    if kind == "console" {
        require(
            text == "held",
            format!("the console window's after-exit step wrote {text:?}, not held"),
        )?;
    } else {
        require(
            same_file(&text, dir),
            format!(
                "the {kind} window's after-exit step wrote {text:?}, not its folder {}",
                dir.display()
            ),
        )?;
    }
    wait_for(&format!("the {kind} window's processes to end"), || {
        attached.iter().all(|p| !alive(*p)).then_some(())
    })?;
    Ok(text)
}

#[cfg(target_os = "macos")]
fn in_terminal(r: &Value) -> Result<(), String> {
    require(
        r["env"]["TERM_PROGRAM"] == "Apple_Terminal",
        format!(
            "the agent's TERM_PROGRAM is {}, not Terminal's",
            r["env"]["TERM_PROGRAM"]
        ),
    )?;
    require(
        r["tty"].as_str().is_some_and(|t| t.starts_with("/dev/tty")),
        format!("the agent has no terminal on its input: {}", r["tty"]),
    )?;
    let (sid, me) = unsafe { (libc::getsid(0), libc::getpid()) };
    require(
        r["sid"].as_i64() != Some(i64::from(sid)) && r["ppid"].as_i64() != Some(i64::from(me)),
        format!(
            "the agent runs in the app's session or as its child: {} {}",
            r["sid"], r["ppid"]
        ),
    )
}

#[cfg(windows)]
fn first_node() -> Result<PathBuf, String> {
    let path = std::env::var_os("PATH").ok_or("the app has no PATH")?;
    let found = std::env::split_paths(&path)
        .filter(|d| d.is_absolute())
        .map(|d| d.join("node.exe"))
        .find(|p| p.is_file())
        .ok_or("no node.exe on the app's PATH")?;
    canonical(&found)
}

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let keys: Value = serde_json::from_slice(
        &std::fs::read(fixtures.join("keys.json")).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let key = keys["key"].as_str().ok_or("no key")?.to_string();
    let execution_version =
        std::fs::read_to_string(fixtures.join("execution-version")).unwrap_or_default();
    let bin = fixtures.join("bin");
    let named = bin.join(if cfg!(windows) {
        "pluxy-agent.exe"
    } else {
        "pluxy-agent"
    });
    let agent = canonical(&named)?;
    let work = fixtures.join("work");
    std::fs::create_dir_all(&work).map_err(|e| e.to_string())?;
    let work = canonical(&work)?;
    let s = |p: &Path| p.to_string_lossy().into_owned();
    let folder = |name: &str| -> Result<PathBuf, String> {
        let d = work.join(name);
        std::fs::create_dir_all(&d).map_err(|e| format!("{}: {e}", d.display()))?;
        canonical(&d)
    };
    let mut out = json!({"platform": std::env::consts::OS});
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("{name}: {e}"));
    let running = |r: &Value| {
        let now = processes(&agent);
        pids(r).iter().all(|p| now.contains(&(*p as u32))) && pids(r).len() == 2
    };

    #[cfg(windows)]
    step("outside", {
        let b = crate::owned::windows::breakaway();
        out["breakaway"] = json!(format!("{b:?}"));
        require(
            b.is_ok(),
            format!(
                "the app runs in a job no detached launch may leave ({b:?}); the session must start it outside the runner's job"
            ),
        )
    })?;

    step(
        "state",
        (|| {
            let st = ok(main, "launcher_state", json!({}))?;
            require(
                st["available"] == false && st["entries"] == json!([]),
                format!("the launcher before the execution program is enabled: {st}"),
            )
        })(),
    )?;

    let mut secret = String::new();
    step(
        "secret",
        (|| {
            let slot = start(main, "vault_secret_add", json!({"label": LABEL}))?;
            type_key("pluxy secret", &key)?;
            let r = settle(main, &slot)?;
            require(r["ok"] == true, format!("vault_secret_add: {r}"))?;
            secret = r["value"]["id"].as_str().unwrap_or_default().to_string();
            require(secret.starts_with("s-"), format!("the new secret: {r}"))
        })(),
    )?;

    step(
        "enable",
        (|| {
            install(main, "curated", EXECUTION, execution_version.trim())?;
            enable(app, main, EXECUTION)?;
            let st = ok(main, "launcher_state", json!({}))?;
            require(
                st["available"] == true,
                format!("the launcher once enabled: {st}"),
            )
        })(),
    )?;

    step(
        "terminals",
        (|| {
            let t = ok(main, "launcher_terminals", json!({}))?;
            let list = t["terminals"].as_array().cloned().unwrap_or_default();
            out["terminals"] = json!(list.len());
            let ids: Vec<&str> = list.iter().filter_map(|a| a["id"].as_str()).collect();
            let labels: Vec<&str> = list.iter().filter_map(|a| a["label"].as_str()).collect();
            #[cfg(windows)]
            let (want_ids, want_labels, paths) = {
                let system = PathBuf::from(
                    std::env::var_os("SystemRoot").ok_or("the app has no SystemRoot")?,
                )
                .join("System32");
                (
                    ["automatic", "powershell", "cmd", "console"],
                    [
                        "Automatic",
                        "PowerShell",
                        "Command Prompt",
                        "Console window",
                    ],
                    vec![
                        (
                            "powershell",
                            system.join(r"WindowsPowerShell\v1.0\powershell.exe"),
                        ),
                        ("cmd", system.join("cmd.exe")),
                    ],
                )
            };
            #[cfg(target_os = "macos")]
            let (want_ids, want_labels, paths) = {
                let terminal = [
                    "/System/Applications/Utilities/Terminal.app",
                    "/Applications/Utilities/Terminal.app",
                ]
                .into_iter()
                .find(|p| Path::new(p).is_dir())
                .ok_or("this Mac has no Terminal")?;
                (
                    ["automatic", "terminal"],
                    ["Automatic", "Terminal"],
                    vec![("terminal", PathBuf::from(terminal))],
                )
            };
            require(
                ids == want_ids && labels == want_labels,
                format!("the terminals: {t}, expected {want_ids:?} {want_labels:?}"),
            )?;
            for (id, path) in paths {
                let got = list
                    .iter()
                    .find(|a| a["id"] == id)
                    .and_then(|a| a["path"].as_str())
                    .unwrap_or_default();
                require(
                    same_file(got, &path),
                    format!("the terminal {id} is at {got:?}, not {}", path.display()),
                )?;
            }
            Ok(())
        })(),
    )?;

    let mut entry = String::new();
    let mut first = Value::Null;
    let managed = folder("managed")?;
    let rec = managed.join("agent");
    step(
        "launch",
        (|| {
            let v = launch_new(
                app,
                main,
                json!({
                    "client": CLIENT, "kind": "direct", "program": "pluxy-agent",
                    "args": [AGENT, rec], "cwd": managed, "lifetime": "managed",
                    "environment": {"set": {ASKED.0: ASKED.1}},
                }),
                &[EXECUTION, "launch", &shown(&s(&named)), "Lifetime: managed"],
                &[],
                true,
            )?;
            entry = v["entry"].as_str().unwrap_or_default().to_string();
            require(
                !entry.is_empty() && v["output"]["runtime"].as_str().is_some(),
                format!("no launcher entry or runtime for a remembered managed launch: {v}"),
            )?;
            first = record(&rec, 0)?;
            let cwd = first["cwd"]
                .as_str()
                .and_then(|c| canonical(Path::new(c)).ok());
            require(
                first["argv"] == json!([s(&named), AGENT, rec]) && cwd.as_ref() == Some(&managed),
                format!(
                    "the agent's argv and cwd: {} {}, expected [{}, {AGENT}, {}] and {}",
                    first["argv"],
                    first["cwd"],
                    named.display(),
                    rec.display(),
                    managed.display()
                ),
            )?;
            check_environment(&first["env"], &[ASKED], false)?;
            require(
                running(&first),
                format!(
                    "the agent's processes {}, {} are not running {}: {:?}",
                    first["pid"],
                    first["child"],
                    agent.display(),
                    processes(&agent)
                ),
            )?;
            #[cfg(windows)]
            require(
                first["in_job"] == true,
                format!("the managed agent is in no job: {}", first["in_job"]),
            )?;
            let e = entries(main)?
                .into_iter()
                .find(|e| e["id"] == entry.as_str())
                .unwrap_or_default();
            require(
                e["client"] == CLIENT
                    && e["executable"] == json!(s(&named))
                    && e["argv"] == json!([AGENT, rec])
                    && e["cwd"] == json!(managed)
                    && e["source"]["package"] == EXECUTION,
                format!("the launcher's entry: {e}"),
            )?;
            let st = ok(main, "launcher_state", json!({}))?;
            require(
                st["history"][CLIENT]
                    .as_array()
                    .is_some_and(|h| h.first() == Some(&json!(managed))),
                format!("the launcher's recent folders: {}", st["history"]),
            )?;
            let label = format!("{CLIENT} in {}", s(&managed));
            let items = tray_items("the Start… menu to list the launch", |i| {
                i.iter()
                    .any(|(id, text, on)| *id == format!("launch:{entry}") && *text == label && *on)
            })?;
            out["tray_after_launch"] = json!(items.len());
            Ok(())
        })(),
    )?;
    let pid1 = first["pid"].as_u64().unwrap_or(0);

    let mut again = Value::Null;
    step(
        "one-click",
        (|| {
            let slot = start(main, "launcher_start", json!({"id": entry}))?;
            let r = unasked(main, &slot)?;
            require(r["ok"] == true, format!("the one-click start: {r}"))?;
            again = record(&rec, pid1)?;
            require(
                running(&again),
                format!("the one-click start's agent: {again}"),
            )?;
            notice(app, &[CLIENT, "Started"])?;
            let r = unasked(main, &start(main, "launcher_start", json!({"id": entry}))?)?;
            require(
                r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("second")),
                format!("a second start at once: {r}"),
            )
        })(),
    )?;
    let managed_pids: Vec<u64> = pids(&first).into_iter().chain(pids(&again)).collect();

    let mut tentry = String::new();
    let mut helper = PathBuf::new();
    let mut kinds = json!({});
    let terminal_input = |kind: &str, dir: &Path| {
        json!({
            "client": TERMINAL_CLIENT, "kind": "terminal", "program": "pluxy-agent",
            "args": [AGENT, dir.join("agent")], "cwd": dir, "terminal": kind,
            "environment": {"set": {ASKED.0: ASKED.1}},
        })
    };
    let kind_needles = |kind: &str| -> Vec<String> {
        let mut n = vec![
            EXECUTION.to_string(),
            "\"terminal\"".into(),
            "\"--with\"".into(),
            format!("\"{kind}\""),
            "Lifetime: detached".into(),
        ];
        if cfg!(target_os = "macos") {
            n.push("\"--app\"".into());
        }
        n
    };
    for (i, kind) in KINDS.iter().enumerate() {
        let dir = folder(kind)?;
        let rec = dir.join("agent");
        step(
            &format!("terminal {kind}"),
            (|| {
                let mut needles = kind_needles(kind);
                needles.extend([shown(&s(&named)), shown(&s(&dir))]);
                let needles: Vec<&str> = needles.iter().map(String::as_str).collect();
                let v = launch_new(app, main, terminal_input(kind, &dir), &needles, &[], i == 0)?;
                if i == 0 {
                    tentry = v["entry"].as_str().unwrap_or_default().to_string();
                    let e = entries(main)?
                        .into_iter()
                        .find(|e| e["id"] == tentry.as_str())
                        .unwrap_or_default();
                    require(
                        e["client"] == TERMINAL_CLIENT
                            && e["program"] == json!(s(&named))
                            && e["argv"][1] == "--with"
                            && e["argv"][2] == *kind
                            && e["cwd"] == json!(dir)
                            && e["lifetime"] == "detached",
                        format!("the launcher's entry for the {kind} launch: {e}"),
                    )?;
                    helper = PathBuf::from(e["executable"].as_str().unwrap_or_default());
                    let st = ok(main, "program_status", json!({"package": EXECUTION}))?;
                    let tool = st["pid"].as_u64().unwrap_or(0);
                    require(
                        processes(&helper).contains(&(tool as u32)),
                        format!(
                            "the terminal launch's executable {} is not the execution program ({st})",
                            helper.display()
                        ),
                    )?;
                }
                let r = record(&rec, 0)?;
                require(
                    r["argv"][0].as_str().is_some_and(|a| same_file(a, &named))
                        && r["argv"].as_array().and_then(|a| a.get(1..))
                            == Some(&[json!(AGENT), json!(rec)][..])
                        && r["cwd"].as_str().is_some_and(|c| same_file(c, &dir)),
                    format!(
                        "the {kind} agent's argv and cwd: {} {}",
                        r["argv"], r["cwd"]
                    ),
                )?;
                check_environment(&r["env"], &[ASKED], true)?;
                let mut seen = json!({"pid": r["pid"]});
                #[cfg(windows)]
                {
                    let mut attached = in_helpers_console(&r, &helper)?;
                    seen["console"] = r["console"].clone();
                    if i == 0 {
                        std::thread::sleep(Duration::from_millis(1100));
                        let label = format!("{TERMINAL_CLIENT} in {}", s(&dir));
                        let items = tray_items("the Start… menu's item for the launch", |i| {
                            i.iter().any(|(_, text, on)| *text == label && *on)
                        })?;
                        tray_start(app, &items, &label)?;
                        let t = record(&rec, r["pid"].as_u64().unwrap_or(0))?;
                        require(!showing(), "the tray's start asked a native confirmation")?;
                        attached.extend(in_helpers_console(&t, &helper)?);
                        seen["tray"] = t["pid"].clone();
                    }
                    seen["after_exit"] = json!(after_exit(kind, &dir, &attached)?);
                }
                #[cfg(target_os = "macos")]
                {
                    in_terminal(&r)?;
                    let mut ended = pids(&r);
                    if i == 0 {
                        std::thread::sleep(Duration::from_millis(1100));
                        let label = format!("{TERMINAL_CLIENT} in {}", s(&dir));
                        let items = tray_items("the Start… menu's item for the launch", |i| {
                            i.iter().any(|(_, text, on)| *text == label && *on)
                        })?;
                        tray_start(app, &items, &label)?;
                        let t = record(&rec, r["pid"].as_u64().unwrap_or(0))?;
                        require(!showing(), "the tray's start asked a native confirmation")?;
                        in_terminal(&t)?;
                        ended.extend(pids(&t));
                        seen["tray"] = t["pid"].clone();
                    }
                    seen["tty"] = r["tty"].clone();
                    stop(&dir)?;
                    wait_for(&format!("the {kind} agents to end"), || {
                        ended.iter().all(|p| !alive(*p)).then_some(())
                    })?;
                }
                kinds[*kind] = seen;
                Ok(())
            })(),
        )?;
    }
    out["kinds"] = kinds;

    #[cfg(windows)]
    step(
        "npm shim",
        (|| {
            let dir = folder("node")?;
            let rec = dir.join("record");
            let node = first_node()?;
            let script = canonical(&bin.join("pluxy-node-agent.js"))?;
            launch_new(
                app,
                main,
                json!({
                    "client": "Fixture Node agent", "kind": "terminal",
                    "program": "pluxy-node-agent", "args": [rec], "cwd": dir,
                    "terminal": "automatic",
                }),
                &[
                    EXECUTION,
                    "\"powershell\"",
                    &shown(&s(&node)),
                    &shown(&s(&script)),
                    &shown(&s(&dir)),
                ],
                &[],
                false,
            )?;
            let r = record(&rec, 0)?;
            let argv = r["argv"].as_array().cloned().unwrap_or_default();
            let at = |i: usize, p: &Path| {
                argv.get(i)
                    .and_then(Value::as_str)
                    .is_some_and(|a| same_file(a, p))
            };
            require(
                r["bun"].is_null(),
                format!("Bun ran the script as node.exe: {}", r["bun"]),
            )?;
            require(
                r["exec_path"].as_str().is_some_and(|e| same_file(e, &node))
                    && at(0, &node)
                    && at(1, &script)
                    && argv.get(2..) == Some(&[json!(rec)][..]),
                format!(
                    "Node's program and argv: {} {}, expected {} with {} and [{}]",
                    r["exec_path"],
                    r["argv"],
                    node.display(),
                    script.display(),
                    rec.display()
                ),
            )?;
            require(
                r["cwd"].as_str().is_some_and(|c| same_file(c, &dir)) && r["tty"] == true,
                format!("Node's folder and console: {} {}", r["cwd"], r["tty"]),
            )?;
            let file = dir.join("pluxy-after-exit");
            let text = wait_for("PowerShell after Node", || {
                std::fs::read_to_string(&file)
                    .ok()
                    .filter(|t| t.ends_with('\n'))
            })?;
            require(
                same_file(&text, &dir),
                format!("PowerShell after Node wrote {text:?}"),
            )?;
            out["node"] = json!({"exec_path": r["exec_path"], "after_exit": text});
            Ok(())
        })(),
    )?;

    let direct = folder("direct")?;
    let rec = direct.join("agent");
    let mut detached_pids: Vec<u64> = Vec::new();
    step(
        "direct",
        (|| {
            launch_new(
                app,
                main,
                json!({
                    "client": "Fixture direct", "kind": "direct", "program": agent,
                    "args": [AGENT, rec], "cwd": direct, "key": secret,
                    "environment": {"set": {ASKED.0: ASKED.1}, "secrets": {SECRET_NAME: "key"}},
                }),
                &[
                    EXECUTION,
                    &shown(&s(&agent)),
                    ASKED.0,
                    SECRET_NAME,
                    LABEL,
                    "Lifetime: detached",
                ],
                &[&key],
                false,
            )?;
            let r = record(&rec, 0)?;
            detached_pids.extend(pids(&r));
            require(
                r["argv"] == json!([s(&agent), AGENT, rec])
                    && r["cwd"].as_str().is_some_and(|c| same_file(c, &direct)),
                format!(
                    "the direct agent's argv and cwd: {} {}",
                    r["argv"], r["cwd"]
                ),
            )?;
            check_environment(&r["env"], &[ASKED, (SECRET_NAME, &key)], false)?;
            #[cfg(windows)]
            require(
                r["in_job"] == false,
                format!("the detached agent runs in a job: {}", r["in_job"]),
            )?;
            #[cfg(unix)]
            {
                let pid = r["pid"].as_u64().unwrap_or(0);
                require(
                    r["sid"].as_u64() == Some(pid)
                        && r["ppid"].as_u64() != Some(u64::from(std::process::id())),
                    format!("the agent is not detached in a session of its own: {r}"),
                )?;
            }
            Ok(())
        })(),
    )?;

    let piped = folder("stdin")?;
    let rec = piped.join("agent");
    step(
        "stdin",
        (|| {
            launch_new(
                app,
                main,
                json!({
                    "client": "Fixture stdin", "kind": "direct", "program": agent,
                    "args": [AGENT, rec], "cwd": piped, "key": secret, "stdin": "key",
                    "environment": {"set": {"FIXTURE_READ_STDIN": "1"}},
                }),
                &[EXECUTION, &shown(&s(&agent)), "stdin", LABEL],
                &[&key],
                false,
            )?;
            let r = record(&rec, 0)?;
            detached_pids.extend(pids(&r));
            require(
                r["stdin"] == key.as_str(),
                "the agent did not get the key on its stdin",
            )?;
            require(
                !r["env"].to_string().contains(&key),
                "the agent got the key in its environment too",
            )?;
            check_environment(&r["env"], &[("FIXTURE_READ_STDIN", "1")], false)?;
            let dir = folder("stdin-terminal")?;
            let mut input = terminal_input(KINDS[0], &dir);
            input["key"] = json!(secret);
            input["stdin"] = json!("key");
            let slot = start(main, "launcher_launch", json!({ "launch": input }))?;
            let text = dialog_with(app, &[EXECUTION, "stdin", LABEL, &shown(&s(&dir))])?;
            if text.contains(&key) {
                press("alt+c")?;
                return Err("the terminal launch's confirmation shows the key".into());
            }
            press("alt+o")?;
            let r = settle(main, &slot)?;
            require(
                r["ok"] == false
                    && r["error"]
                        .as_str()
                        .is_some_and(|e| e.contains("takes no standard input")),
                format!("a terminal launch with stdin: {r}"),
            )?;
            require(
                !dir.join("agent").exists(),
                "the refused terminal launch ran the agent",
            )
        })(),
    )?;

    step(
        "managed terminal",
        (|| {
            let dir = folder("managed-terminal")?;
            let mut input = terminal_input(KINDS[0], &dir);
            input["lifetime"] = json!("managed");
            let e = refused_unasked(main, input, "detached only")?;
            out["managed_terminal"] = json!(e);
            Ok(())
        })(),
    )?;

    #[cfg(windows)]
    step(
        "programs",
        (|| {
            let dir = folder("programs")?;
            let input = |program: &str, args: &[&str]| {
                json!({
                    "client": "Fixture program", "kind": "direct", "program": program,
                    "args": args, "cwd": dir,
                })
            };
            refused_unasked(main, input("pluxy-batch", &[]), "is a batch file")?;
            refused_unasked(
                main,
                input(&s(&bin.join("pluxy-not-a-program.exe")), &[]),
                "is not an executable file",
            )?;
            refused_unasked(
                main,
                input("cmd.exe", &["/c", "echo"]),
                "reads its command line its own way",
            )?;
            let slot = start(
                main,
                "launcher_launch",
                json!({ "launch": input("cmd.exe", &[]) }),
            )?;
            dialog_with(app, &[EXECUTION, "cmd.exe", &shown(&s(&dir))])?;
            press("alt+c")?;
            let r = settle(main, &slot)?;
            require(r["ok"] == false, format!("cmd.exe, cancelled: {r}"))
        })(),
    )?;

    step(
        "forget",
        (|| {
            for id in [&entry, &tentry] {
                ok(main, "launcher_forget", json!({"id": id}))?;
            }
            require(
                !entries(main)?
                    .iter()
                    .any(|e| e["id"] == entry.as_str() || e["id"] == tentry.as_str()),
                "a forgotten launch is still listed",
            )?;
            let items = tray_items("the Start… menu without the launches", |i| {
                i.len() == 1
                    && i[0].0 == "launch-none"
                    && i[0].1 == "No remembered launches"
                    && !i[0].2
            })?;
            out["tray_after_forget"] = json!(items.len());
            Ok(())
        })(),
    )?;

    step(
        "disable",
        (|| {
            let all = |p: &[u64]| p.iter().all(|p| alive(*p));
            require(
                all(&managed_pids) && all(&detached_pids),
                format!(
                    "the managed {managed_pids:?} and detached {detached_pids:?} agents do not all run"
                ),
            )?;
            let slot = start(
                main,
                "device_enable",
                json!({"id": EXECUTION, "enabled": false}),
            )?;
            dialog_with(app, &[EXECUTION, "runtime"])?;
            press("alt+c")?;
            let r = settle(main, &slot)?;
            require(
                r["ok"] == false,
                format!("a cancelled disable went ahead: {r}"),
            )?;
            require(
                enabled(main)? && all(&managed_pids),
                "a cancelled disable stopped something",
            )?;
            let slot = start(
                main,
                "device_enable",
                json!({"id": EXECUTION, "enabled": false}),
            )?;
            dialog_with(app, &[EXECUTION, "runtime"])?;
            press("alt+o")?;
            let r = settle(main, &slot)?;
            require(r["ok"] == true, format!("the confirmed disable: {r}"))?;
            require(!enabled(main)?, "the execution program is still enabled")?;
            let t = Instant::now();
            wait_for("the managed agents' processes to end", || {
                managed_pids.iter().all(|p| !alive(*p)).then_some(())
            })?;
            require(
                all(&detached_pids),
                format!("a detached agent ended with the disable: {detached_pids:?}"),
            )?;
            out["stopped"] =
                json!({"processes": managed_pids.len(), "secs": t.elapsed().as_secs_f64()});
            Ok(())
        })(),
    )?;

    out["passed"] = json!(true);
    log("launcher", out);
    Ok(())
}
