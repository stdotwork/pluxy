use super::admission::{ok, require, settle, start};
use super::program::processes;
use super::routing::{enable, install};
use super::tool_driver::{
    edit, mode, read_json, records_empty, set_mode, take_stand_in, Answer, Timing, Tool,
};
use super::transactions::{leftovers, link, read, snapshot};
use super::vault::type_key;
use super::{log, wait_for};
use serde_json::{json, Value};
use std::path::{Path, PathBuf};
use std::time::Duration;
use tauri::{AppHandle, Manager, Webview};

const PACKAGE: &str = "pluxy/grok-setup";
const EXECUTION: &str = "pluxy/execution";
const LABEL: &str = "fixture Grok Build key";
const CLIENT: &str = "Grok Build";
const SAME_INSTANT: &str = "an edit made in the same instant by another program may be lost";

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let x = read_json(&fixtures.join("expect.json"))?;
    let keys = read_json(&fixtures.join("keys.json"))?;
    let key = keys["key"].as_str().ok_or("no key")?.to_string();
    let s = |v: &Value| v.as_str().unwrap_or_default().to_string();
    let p = |v: &Value| PathBuf::from(s(v));
    let login = s(&x["login"]);
    let w = PACKAGE;
    let home = p(&x["home"]);
    let (config, auth) = (p(&x["config"]), p(&x["auth"]));
    let (stow_link, stow_text, stow_target, stow_folder) = (
        p(&x["stow"]["link"]),
        s(&x["stow"]["text"]),
        p(&x["stow"]["target"]),
        p(&x["stow"]["folder"]),
    );
    let (root_link, root_text, root_file) = (
        p(&x["root"]["link"]),
        s(&x["root"]["text"]),
        p(&x["root"]["file"]),
    );
    let refused: Vec<(PathBuf, String, String)> = x["refused"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|r| (p(&r["file"]), s(&r["bytes"]), s(&r["says"])))
        .collect();
    let records = p(&x["records"]);
    let canon = |q: PathBuf| std::fs::canonicalize(q).map_err(|e| e.to_string());
    let work = canon(p(&x["work"]))?;
    let (terminal, grok, override_grok) = (
        canon(p(&x["terminal"]))?,
        canon(p(&x["grok"]))?,
        canon(p(&x["override"]))?,
    );
    let bytes = |k: &str| s(&x["bytes"][k]).replace("@KEY@", &key);
    let pair = |k: &str| (s(&x["bytes"][k][0]), s(&x["bytes"][k][1]));
    let txt = |q: &Path| q.display().to_string();
    let hidden = [key.as_str(), login.as_str()];
    let tool = Tool::new(app, main, PACKAGE, Timing::Spaced, &hidden);
    let mut secret = String::new();
    let mut out = json!({"steps": []});
    let mut passed = |name: &str| out["steps"].as_array_mut().unwrap().push(json!(name));
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("{name}: {e}"));
    let file = |q: &Path| json!({"targets": [{"file": q}]});
    let pins = |v: &Value| json!({"targets": v["targets"]});
    let untouched = || -> Result<(), String> {
        require(
            read(&auth) == Some(bytes("auth")),
            "the login canary file changed",
        )
    };
    let refused_unchanged = || -> Result<(), String> {
        for (f, b, _) in &refused {
            require(
                read(f) == Some(bytes(b)),
                format!("the refused file {} changed", f.display()),
            )?;
        }
        Ok(())
    };

    step(
        "install",
        (|| {
            for id in [w, EXECUTION] {
                install(main, "curated", id, &s(&x["versions"][id]))?;
                let text = enable(app, main, id)?;
                require(
                    text.contains(crate::confirmation::text::RUNS_AS_PROGRAM),
                    format!("the enable confirmation of {id} does not say it runs as you: {text}"),
                )?;
            }
            Ok(())
        })(),
    )?;
    passed("install");
    let store = app
        .path()
        .app_data_dir()
        .map_err(|e| e.to_string())?
        .join("device-packages")
        .join("store");
    let tool_program = std::fs::read_dir(&store)
        .ok()
        .into_iter()
        .flatten()
        .flatten()
        .find_map(|e| {
            let dir = e.path();
            let manifest: Value =
                serde_json::from_slice(&std::fs::read(dir.join("pluxy-extension.json")).ok()?)
                    .ok()?;
            (manifest["id"] == w).then(|| dir.join("bin").join("tool"))
        })
        .ok_or("pluxy/grok-setup is not in the store")?;

    step(
        "key",
        (|| {
            let slot = start(main, "vault_secret_add", json!({"label": LABEL}))?;
            type_key("pluxy secret", &key)?;
            let r = settle(main, &slot)?;
            tool.record(r.to_string());
            require(r["ok"] == true, format!("vault_secret_add: {r}"))?;
            secret = s(&r["value"]["id"]);
            require(secret.starts_with("s-"), format!("the new secret: {r}"))
        })(),
    )?;
    passed("key");

    step(
        "unknown",
        (|| {
            require(!refused.is_empty(), "expect.json lists no refused file")?;
            for (f, _, says) in &refused {
                let v = tool.read_op("preview", file(f))?;
                let st = &v["settings"];
                require(
                    v["targets"][0]["target"] == json!(txt(f))
                        && st["state"] == "refused"
                        && st["reason"]
                            .as_str()
                            .is_some_and(|r| r.contains(says.as_str())),
                    format!("the preview of {} should report it refused: {v}", txt(f)),
                )?;
            }
            refused_unchanged()?;
            let v = tool.read_op("preview", json!({}))?;
            require(
                v["targets"][0]["selected"] == json!(txt(&config)) && v["applied"] == false,
                format!("the default preview: {v}"),
            )?;
            let st = &v["settings"];
            require(
                st == &x["read_original"],
                format!("the settings read back: {st}"),
            )?;
            require(
                read(&config) == Some(bytes("original")),
                "a preview changed the file",
            )
        })(),
    )?;
    passed("unknown");

    let apply_input = |preview: &Value| {
        let mut i = x["settings_input"].clone();
        i["targets"] = preview["targets"].clone();
        i["key"] = json!(secret);
        i
    };

    step(
        "apply",
        (|| {
            let v = tool.read_op("preview", file(&config))?;
            let o = tool.written(
                "apply",
                apply_input(&v),
                &[&txt(&config), LABEL, SAME_INSTANT],
            )?;
            require(o["outcome"] == "applied", format!("the apply: {o}"))?;
            require(
                read(&config) == Some(bytes("applied")),
                format!("the applied config: {:?}", read(&config)),
            )?;
            require(
                mode(&config) == 0o600,
                format!("the applied config's mode: {:o}", mode(&config)),
            )?;
            let v = tool.read_op("preview", file(&config))?;
            require(
                v["applied"] == true && v["settings"] == x["read_applied"],
                format!("the applied config read back: {v}"),
            )?;
            untouched()
        })(),
    )?;
    passed("apply");

    step(
        "restore",
        (|| {
            let (from, to) = pair("edited_own");
            edit(&config, &from, &to)?;
            set_mode(&config, 0o640)?;
            let v = tool.read_op("preview", file(&config))?;
            require(
                v["edited"] == json!([true]),
                format!("the edit is not seen: {v}"),
            )?;
            let o = tool.written("restore", pins(&v), &[&txt(&config)])?;
            require(o["outcome"] == "restored", format!("the restore: {o}"))?;
            require(
                read(&config) == Some(bytes("original")) && mode(&config) == 0o640,
                format!(
                    "the restored config ({:o}): {:?}",
                    mode(&config),
                    read(&config)
                ),
            )?;
            untouched()
        })(),
    )?;
    passed("restore");

    step(
        "clear",
        (|| {
            let v = tool.read_op("preview", file(&config))?;
            tool.written("apply", apply_input(&v), &[&txt(&config), LABEL])?;
            require(read(&config) == Some(bytes("applied")), "the second apply")?;
            require(
                mode(&config) == 0o600,
                format!("the second apply's mode: {:o}", mode(&config)),
            )?;
            for k in ["edited_own", "edited_written"] {
                let (from, to) = pair(k);
                edit(&config, &from, &to)?;
            }
            set_mode(&config, 0o644)?;
            let v = tool.read_op("preview", file(&config))?;
            let o = tool.written("clear", pins(&v), &[&txt(&config)])?;
            require(o["outcome"] == "cleared", format!("the clear: {o}"))?;
            require(
                read(&config) == Some(bytes("cleared")) && mode(&config) == 0o644,
                format!(
                    "the cleared config ({:o}): {:?}",
                    mode(&config),
                    read(&config)
                ),
            )?;
            untouched()
        })(),
    )?;
    passed("clear");

    step(
        "corrupt",
        (|| {
            let v = tool.read_op("preview", file(&config))?;
            tool.written("apply", apply_input(&v), &[&txt(&config), LABEL])?;
            let (from, to) = pair("corrupt");
            edit(&config, &from, &to)?;
            let corrupt = read(&config);
            let v = tool.read_op("preview", file(&config))?;
            let st = &v["settings"];
            require(
                v["applied"] == true
                    && st["state"] == "refused"
                    && st["reason"]
                        .as_str()
                        .is_some_and(|r| r.contains("not TOML")),
                format!("the corrupt file's preview: {v}"),
            )?;
            let r = tool.answered("clear", pins(&v), &[&txt(&config)], Answer::Confirm)?;
            require(
                r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("not TOML")),
                format!("a clear of the corrupt file should be refused: {r}"),
            )?;
            require(
                read(&config) == corrupt,
                "the refused clear changed the file",
            )?;
            let o = tool.written("restore", pins(&v), &[&txt(&config)])?;
            require(o["outcome"] == "restored", format!("the restore: {o}"))?;
            require(
                read(&config) == Some(bytes("cleared")),
                format!("the config restored: {:?}", read(&config)),
            )?;
            untouched()
        })(),
    )?;
    passed("corrupt");

    step(
        "stow",
        (|| {
            let (inode, _) = link(&stow_link)?;
            let v = tool.read_op("preview", file(&stow_link))?;
            require(
                v["targets"][0]["target"] == json!(txt(&stow_target))
                    && v["targets"][0]["link"] == json!(stow_text),
                format!("the stow preview: {v}"),
            )?;
            tool.written(
                "apply",
                apply_input(&v),
                &[&txt(&stow_link), &txt(&stow_target)],
            )?;
            require(
                read(&stow_target) == Some(bytes("stow_applied")) && mode(&stow_target) == 0o600,
                format!("the stow target after apply: {:?}", read(&stow_target)),
            )?;
            require(
                link(&stow_link)? == (inode, PathBuf::from(&stow_text)),
                "the stow link is not the same link with the same text",
            )?;
            require(
                read(&stow_folder.join("keep.toml")) == Some(bytes("keep")),
                "a file beside the stow target changed",
            )?;
            let v = tool.read_op("preview", file(&stow_link))?;
            let replaced = read(&stow_target).unwrap_or_default();
            let tmp = stow_folder.join("config.toml.new");
            std::fs::write(&tmp, &replaced).map_err(|e| e.to_string())?;
            std::fs::rename(&tmp, &stow_target).map_err(|e| e.to_string())?;
            let before = snapshot(&home.join("dotfiles"))?;
            let r = tool.answered("restore", pins(&v), &[&txt(&stow_link)], Answer::Confirm)?;
            require(
                r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("changed")),
                format!("a write to a replaced target should fail as changed: {r}"),
            )?;
            require(
                snapshot(&home.join("dotfiles"))? == before,
                "the refused write changed a file",
            )?;
            let v = tool.read_op("preview", file(&stow_link))?;
            tool.written("restore", pins(&v), &[&txt(&stow_link)])?;
            require(
                read(&stow_target) == Some(bytes("stow")),
                format!("the stow target after restore: {:?}", read(&stow_target)),
            )?;
            require(
                link(&stow_link)? == (inode, PathBuf::from(&stow_text)),
                "the stow link changed",
            )
        })(),
    )?;
    passed("stow");

    step(
        "root",
        (|| {
            let (inode, _) = link(&root_link)?;
            let sel = json!({"targets": [{"root": root_link, "path": "config.toml"}]});
            let v = tool.read_op("preview", sel.clone())?;
            tool.written(
                "apply",
                apply_input(&v),
                &[&txt(&root_link), &txt(&root_file)],
            )?;
            require(
                read(&root_file) == Some(bytes("root_applied")) && mode(&root_file) == 0o600,
                format!("the root's file after apply: {:?}", read(&root_file)),
            )?;
            let v = tool.read_op("preview", sel)?;
            tool.written("clear", pins(&v), &[&txt(&root_link)])?;
            require(!root_file.exists(), "clear left the file it created")?;
            require(
                link(&root_link)? == (inode, PathBuf::from(&root_text)),
                "the root link changed",
            )
        })(),
    )?;
    passed("root");

    step(
        "backups",
        (|| {
            let list = || -> Result<Vec<Value>, String> {
                Ok(tool.read_op("backup-list", json!({}))?["backups"]
                    .as_array()
                    .cloned()
                    .unwrap_or_default())
            };
            require(list()?.is_empty(), "a manual backup exists already")?;
            let v = tool.read_op("preview", file(&config))?;
            let r = tool.answered("backup-create", pins(&v), &[&txt(&config)], Answer::Cancel)?;
            require(
                r["ok"] == false,
                format!("a cancelled Create backup went ahead: {r}"),
            )?;
            require(list()?.is_empty(), "a cancelled Create backup kept one")?;
            let o = tool.written("backup-create", pins(&v), &[&txt(&config), "newest 10"])?;
            let id = s(&o["backup"]);
            let l = list()?;
            require(
                l.len() == 1
                    && l[0]["id"] == json!(id)
                    && l[0]["files"]
                        == json!([{"selected": txt(&config), "path": null, "target": txt(&config),
                            "exists": true, "size": bytes("cleared").len()}]),
                format!("the list after Create backup: {l:?}"),
            )?;
            let b = &x["backups"];
            for e in b["edits"].as_array().into_iter().flatten() {
                edit(&config, &s(&e[0]), &s(&e[1]))?;
            }
            let d = tool.read_op("backup-diff", json!({"backup": id}))?;
            require(
                d["same"] == false && d["files"][0]["changes"] == b["diff"],
                format!("the diff after the edits: {d}"),
            )?;
            for value in b["values"].as_array().into_iter().flatten() {
                require(!d.to_string().contains(&s(value)), "the diff shows a value")?;
            }
            let v = tool.read_op("preview", file(&config))?;
            let mut input = pins(&v);
            input["backup"] = json!(id);
            tool.written(
                "backup-restore",
                input,
                &[&txt(&config), "No automatic backup is created"],
            )?;
            require(
                read(&config) == Some(bytes("cleared")),
                "the restored backup's config",
            )?;
            tool.written("backup-delete", json!({"backup": id}), &[])?;
            require(list()?.is_empty(), "the deleted backup is still listed")
        })(),
    )?;
    passed("backups");

    step(
        "launch",
        (|| {
            let recipe = tool.read_op("recipe", json!({}))?;
            require(
                recipe
                    == json!({"client": CLIENT, "kind": "terminal", "program": "grok", "args": []}),
                format!("the recipe: {recipe}"),
            )?;
            let mut launch = recipe.clone();
            launch["cwd"] = json!(work);
            launch["terminal"] = json!("automatic");
            let needles = [
                EXECUTION,
                "launch",
                &txt(&terminal),
                &txt(&grok),
                &txt(&work),
            ];
            let r = tool.launch(&launch, json!({}), &needles, Answer::Cancel)?;
            require(
                r["ok"] == false,
                format!("a cancelled launch went ahead: {r}"),
            )?;
            std::thread::sleep(Duration::from_secs(1));
            require(
                records_empty(&records)?,
                "a cancelled launch started something",
            )?;
            let r = tool.launch(&launch, json!({}), &needles, Answer::Confirm)?;
            require(r["ok"] == true, format!("the confirmed launch: {r}"))?;
            let (argv, cwd, _) = take_stand_in(&records, "terminal")?;
            require(
                argv == vec!["-e".to_string(), txt(&grok)] && cwd == txt(&work),
                format!("the terminal ran with {argv:?} in {cwd}"),
            )?;
            let (argv, cwd, env) = take_stand_in(&records, "grok")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("grok ran with {argv:?} in {cwd}"),
            )?;
            require(
                !env.contains(&key) && !env.contains(&login),
                "grok's environment holds the key or the login canary",
            )?;
            let r = tool.launch(
                &launch,
                json!({"override": override_grok}),
                &[EXECUTION, "launch", &txt(&override_grok)],
                Answer::Confirm,
            )?;
            require(r["ok"] == true, format!("the override launch: {r}"))?;
            let _ = take_stand_in(&records, "terminal")?;
            let (argv, cwd, _) = take_stand_in(&records, "override")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("the override ran with {argv:?} in {cwd}"),
            )?;
            let installed = p(&x["installed"]["to"]);
            std::fs::create_dir_all(installed.parent().unwrap()).map_err(|e| e.to_string())?;
            std::fs::copy(p(&x["installed"]["from"]), &installed).map_err(|e| e.to_string())?;
            let recipe = tool.read_op("recipe", json!({}))?;
            require(
                recipe["program"] == json!(txt(&installed)),
                format!("the recipe with an installed copy: {recipe}"),
            )?;
            let mut launch = recipe.clone();
            launch["cwd"] = json!(work);
            launch["terminal"] = json!("automatic");
            let r = tool.launch(
                &launch,
                json!({}),
                &[EXECUTION, "launch", &txt(&installed)],
                Answer::Confirm,
            )?;
            require(r["ok"] == true, format!("the installed copy's launch: {r}"))?;
            let (argv, _, _) = take_stand_in(&records, "terminal")?;
            require(
                argv == vec!["-e".to_string(), txt(&installed)],
                format!("the terminal ran with {argv:?}"),
            )?;
            let (argv, cwd, env) = take_stand_in(&records, "installed")?;
            std::fs::remove_dir_all(installed.parent().unwrap()).map_err(|e| e.to_string())?;
            require(
                argv.is_empty() && cwd == txt(&work) && !env.contains(&key),
                format!("the installed copy ran with {argv:?} in {cwd}"),
            )
        })(),
    )?;
    passed("launch");

    step(
        "uninstall",
        (|| {
            let before = std::fs::read(&config).map_err(|e| e.to_string())?;
            tool.record(ok(main, "device_enable", json!({"id": w, "enabled": false}))?.to_string());
            tool.record(ok(main, "device_remove", json!({"id": w}))?.to_string());
            wait_for("no pluxy/grok-setup process once removed", || {
                processes(&tool_program).is_empty().then_some(())
            })?;
            require(
                std::fs::read(&config).map_err(|e| e.to_string())? == before,
                "removing the package changed the config",
            )
        })(),
    )?;
    passed("uninstall");

    step(
        "audit",
        (|| {
            tool.audit()?;
            let mut left = leftovers(&home.join(".grok"))?;
            left.extend(leftovers(&home.join("dotfiles"))?);
            left.extend(leftovers(&home.join(".local/share/chezmoi"))?);
            require(left.is_empty(), format!("temporary files left: {left:?}"))?;
            untouched()?;
            refused_unchanged()
        })(),
    )?;
    passed("audit");

    out["passed"] = json!(true);
    log("grok", out);
    Ok(())
}
