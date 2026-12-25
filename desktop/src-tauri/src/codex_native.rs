use super::admission::{ok, press, require, settle, start};
use super::claude_code::{edit, mode};
use super::program::processes;
use super::routing::{call, enable, install};
use super::transactions::{leftovers, link, read, snapshot, unasked};
use super::vault::{dialog_with, type_key};
use super::{log, wait_for};
use serde_json::{json, Value};
use std::cell::RefCell;
use std::path::{Path, PathBuf};
use std::time::Duration;
use tauri::{AppHandle, Manager, Webview};

const PACKAGE: &str = "pluxy/codex-setup";
const EXECUTION: &str = "pluxy/execution";
const LABEL: &str = "fixture Codex key";
const SAME_INSTANT: &str = "an edit made in the same instant by another program may be lost";
const ARMED: Duration = Duration::from_millis(1300);
const SPACED: Duration = Duration::from_millis(1100);

#[derive(Default)]
struct Seen(RefCell<Vec<String>>);

impl Seen {
    fn add(&self, s: impl Into<String>) {
        self.0.borrow_mut().push(s.into());
    }
}

fn read_op(main: &Webview, seen: &Seen, op: &str, input: Value) -> Result<Value, String> {
    let (r, asked) = unasked(|| call(main, PACKAGE, op, input.clone()));
    let r = r?;
    seen.add(r.to_string());
    require(!asked, format!("{op} asked a native confirmation"))?;
    require(r["ok"] == true, format!("{op} {input}: {r}"))?;
    Ok(r["value"].clone())
}

fn read_refused(
    main: &Webview,
    seen: &Seen,
    op: &str,
    input: Value,
    says: &str,
) -> Result<(), String> {
    let (r, asked) = unasked(|| call(main, PACKAGE, op, input.clone()));
    let r = r?;
    seen.add(r.to_string());
    require(!asked, format!("{op} {input} asked a native confirmation"))?;
    require(
        r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains(says)),
        format!("{op} {input} should be refused with {says:?}: {r}"),
    )
}

#[allow(clippy::too_many_arguments)]
fn answered(
    app: &AppHandle,
    main: &Webview,
    seen: &Seen,
    op: &str,
    input: Value,
    needles: &[&str],
    hidden: &[&str],
    cancel: bool,
) -> Result<Value, String> {
    std::thread::sleep(SPACED);
    let slot = start(
        main,
        "program_call",
        json!({"package": PACKAGE, "op": op, "input": input}),
    )?;
    let what = format!("{PACKAGE} {op}");
    let mut all = vec![what.as_str()];
    all.extend_from_slice(needles);
    let text = dialog_with(app, &all)?;
    seen.add(text.clone());
    if cancel || hidden.iter().any(|h| text.contains(h)) {
        press("alt+c")?;
        if !cancel {
            return Err(format!("the {op} confirmation shows a value it must not"));
        }
    } else {
        std::thread::sleep(ARMED);
        press("alt+o")?;
    }
    std::thread::sleep(Duration::from_millis(500));
    let (r, asked) = unasked(|| settle(main, &slot));
    let r = r?;
    seen.add(r.to_string());
    require(!asked, format!("{op} asked a second native confirmation"))?;
    Ok(r)
}

fn written(
    app: &AppHandle,
    main: &Webview,
    seen: &Seen,
    op: &str,
    input: Value,
    needles: &[&str],
    hidden: &[&str],
) -> Result<Value, String> {
    let r = answered(app, main, seen, op, input, needles, hidden, false)?;
    require(r["ok"] == true, format!("{op}: {r}"))?;
    Ok(r["value"].clone())
}

fn stand_in(records: &Path, name: &str) -> Result<(Vec<String>, String, String), String> {
    wait_for(&format!("the {name} stand-in's record"), || {
        records.join(format!("{name}.done")).exists().then_some(())
    })?;
    let r = |x: &str| read(&records.join(format!("{name}.{x}"))).unwrap_or_default();
    let argv = r("argv").lines().map(String::from).collect();
    let out = (argv, r("cwd").trim_end().to_string(), r("env"));
    for x in ["argv", "cwd", "env", "done"] {
        let _ = std::fs::remove_file(records.join(format!("{name}.{x}")));
    }
    Ok(out)
}

fn empty(records: &Path) -> Result<bool, String> {
    Ok(std::fs::read_dir(records)
        .map_err(|e| e.to_string())?
        .next()
        .is_none())
}

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let x: Value = serde_json::from_slice(
        &std::fs::read(fixtures.join("expect.json")).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let keys: Value = serde_json::from_slice(
        &std::fs::read(fixtures.join("keys.json")).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    let key = keys["key"].as_str().ok_or("no key")?.to_string();
    let s = |v: &Value| v.as_str().unwrap_or_default().to_string();
    let p = |v: &Value| PathBuf::from(s(v));
    let login = s(&x["login"]);
    let w = PACKAGE;
    let home = p(&x["home"]);
    let (config, catalog, auth) = (p(&x["config"]), p(&x["catalog"]), p(&x["auth"]));
    let (stow_link, stow_text, stow_target, stow_folder, stow_catalog, stow_auth) = (
        p(&x["stow"]["link"]),
        s(&x["stow"]["text"]),
        p(&x["stow"]["target"]),
        p(&x["stow"]["folder"]),
        p(&x["stow"]["catalog"]),
        p(&x["stow"]["auth"]),
    );
    let (root_link, root_text, root_config, root_catalog, root_auth) = (
        p(&x["root"]["link"]),
        s(&x["root"]["text"]),
        p(&x["root"]["config"]),
        p(&x["root"]["catalog"]),
        p(&x["root"]["auth"]),
    );
    let (broken, keyring, badcat) = (p(&x["broken"]), p(&x["keyring"]), p(&x["badcat"]));
    let records = p(&x["records"]);
    let canon = |q: PathBuf| std::fs::canonicalize(q).map_err(|e| e.to_string());
    let work = canon(p(&x["work"]))?;
    let (terminal, codex, override_codex, codex_app) = (
        canon(p(&x["terminal"]))?,
        canon(p(&x["codex"]))?,
        canon(p(&x["override"]))?,
        canon(p(&x["app"]))?,
    );
    let bytes = |k: &str| s(&x["bytes"][k]).replace("@KEY@", &key);
    let pair = |k: &str| (s(&x["bytes"][k][0]), s(&x["bytes"][k][1]));
    let txt = |q: &Path| q.display().to_string();
    let hidden = [key.as_str(), login.as_str()];
    let seen = Seen::default();
    let mut secret = String::new();
    let mut models = Value::Null;
    let mut out = json!({"steps": []});
    let mut passed = |name: &str| out["steps"].as_array_mut().unwrap().push(json!(name));
    let step = |name: &str, r: Result<(), String>| r.map_err(|e| format!("{name}: {e}"));
    let files =
        |a: &Path, b: &Path, c: &Path| json!({"targets": [{"file": a}, {"file": b}, {"file": c}]});
    let pins = |v: &Value| json!({"targets": v["targets"]});
    let untouched = || -> Result<(), String> {
        require(
            read(&auth) == Some(bytes("auth")),
            "Codex's sign-in file is not as the person had it",
        )
    };
    let signed_in = || -> Result<(), String> {
        require(
            read(&auth) == Some(bytes("applied_auth")) && mode(&auth) == 0o600,
            format!(
                "Codex's sign-in file is not in API-key mode with its ChatGPT sign-in kept: {:?}",
                read(&auth).map(|a| a.replace(&key, "@KEY@").replace(&login, "@LOGIN@"))
            ),
        )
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
        .ok_or("pluxy/codex-setup is not in the store")?;

    step(
        "key",
        (|| {
            let slot = start(main, "vault_secret_add", json!({"label": LABEL}))?;
            type_key("pluxy secret", &key)?;
            let r = settle(main, &slot)?;
            seen.add(r.to_string());
            require(r["ok"] == true, format!("vault_secret_add: {r}"))?;
            secret = s(&r["value"]["id"]);
            require(secret.starts_with("s-"), format!("the new secret: {r}"))
        })(),
    )?;
    passed("key");

    step(
        "unknown",
        (|| {
            let cat_of = |q: &Path| q.parent().unwrap().join("pluxy-model-catalog.json");
            let auth_of = |q: &Path| q.parent().unwrap().join("auth.json");
            let bad_config = badcat.join("config.toml");
            for (q, says) in [
                (&broken, "not TOML"),
                (&keyring, "keyring"),
                (&bad_config, "no models list"),
            ] {
                let v = read_op(main, &seen, "preview", files(q, &cat_of(q), &auth_of(q)))?;
                let st = &v["settings"];
                require(
                    v["targets"][0]["target"] == json!(txt(q))
                        && v["targets"][1]["target"] == json!(txt(&cat_of(q)))
                        && v["targets"][2]["target"] == json!(txt(&auth_of(q)))
                        && st["state"] == "refused"
                        && st["reason"].as_str().is_some_and(|r| r.contains(says)),
                    format!("the preview of {} should report it refused: {v}", txt(q)),
                )?;
            }
            require(
                read(&broken) == Some(bytes("broken"))
                    && read(&keyring) == Some(bytes("keyring"))
                    && read(&badcat.join("pluxy-model-catalog.json"))
                        == Some(bytes("badcat_catalog")),
                "a refused file changed",
            )?;
            let v = read_op(main, &seen, "preview", json!({}))?;
            require(
                v["targets"][0]["selected"] == json!(txt(&config))
                    && v["targets"][1]["selected"] == json!(txt(&catalog))
                    && v["targets"][2]["selected"] == json!(txt(&auth))
                    && v["applied"] == false,
                format!("the default preview: {v}"),
            )?;
            let st = &v["settings"];
            require(
                st["state"] == "not-configured"
                    && st["key_set"] == false
                    && st["model"] == "gpt-5.5"
                    && st["provider"] == "openai"
                    && st["models"] == json!([]),
                format!("the settings read back: {st}"),
            )?;
            require(
                read(&config) == Some(bytes("original")) && !catalog.exists(),
                "a preview changed the files",
            )?;
            untouched()
        })(),
    )?;
    passed("unknown");

    step(
        "import",
        (|| {
            let before = snapshot(&home.join(".codex"))?;
            let v = read_op(main, &seen, "import", json!({"models": x["served"]}))?;
            require(
                v["missing"] == json!([]),
                format!("the import's missing models: {v}"),
            )?;
            let list = v["models"].as_array().cloned().unwrap_or_default();
            require(
                list.len() == 2
                    && list[0]["slug"] == "gpt-6-luna"
                    && list[0]["upstream"] == "gpt-6-luna",
                format!("the imported models: {v}"),
            )?;
            for (k, want) in x["imported_without_template"]
                .as_object()
                .into_iter()
                .flatten()
            {
                require(
                    &list[1][k] == want,
                    format!(
                        "{k} of the model without a template: {}, want {want}",
                        list[1]
                    ),
                )?;
            }
            require(
                list[1]["system_prompt_chars"]
                    .as_u64()
                    .is_some_and(|n| n > 0),
                format!("the model without a template has no prompt: {}", list[1]),
            )?;
            let mut m = list[0].clone();
            for (k, e) in x["edits"].as_object().into_iter().flatten() {
                m[k] = e.clone();
            }
            m.as_object_mut().unwrap().remove("system_prompt_chars");
            models = json!([m]);
            require(
                snapshot(&home.join(".codex"))? == before,
                "the import wrote a file",
            )
        })(),
    )?;
    passed("import");
    let apply_input = |preview: &Value| {
        let mut i = x["settings_input"].clone();
        i["targets"] = preview["targets"].clone();
        i["key"] = json!(secret);
        i["models"] = models.clone();
        i
    };

    step(
        "apply",
        (|| {
            let v = read_op(main, &seen, "preview", files(&config, &catalog, &auth))?;
            let o = written(
                app,
                main,
                &seen,
                "apply",
                apply_input(&v),
                &[&txt(&config), &txt(&catalog), LABEL, SAME_INSTANT],
                &hidden,
            )?;
            require(o["outcome"] == "applied", format!("the apply: {o}"))?;
            require(
                read(&config) == Some(bytes("applied")),
                format!("the applied config: {:?}", read(&config)),
            )?;
            require(
                read(&catalog) == Some(bytes("catalog")),
                "the applied catalog differs",
            )?;
            require(
                mode(&config) == 0o600 && mode(&catalog) == 0o600,
                format!(
                    "the applied files' modes: {:o} {:o}",
                    mode(&config),
                    mode(&catalog)
                ),
            )?;
            let v = read_op(main, &seen, "preview", files(&config, &catalog, &auth))?;
            let st = &v["settings"];
            require(
                v["applied"] == true
                    && st["state"] == "configured"
                    && st["key_set"] == true
                    && st["provider"] == "openai"
                    && st["model"] == "gpt-6-luna"
                    && st["base_url"] == "http://127.0.0.1:41999/v1"
                    && st["approval_model"] == "gpt-6-luna"
                    && st["agents"]["max_threads"] == 3
                    && st["agents"]["effort"] == "low"
                    && st["models"][0]["display_name"] == "Luna via pluxy"
                    && st["models"][0]["context_window"] == 200000,
                format!("the applied settings read back: {v}"),
            )?;
            signed_in()
        })(),
    )?;
    passed("apply");

    step(
        "restore",
        (|| {
            let (from, to) = pair("edited_policy");
            edit(&config, &from, &to)?;
            let v = read_op(main, &seen, "preview", files(&config, &catalog, &auth))?;
            require(
                v["edited"] == json!([true, false, false]),
                format!("the edit is not seen: {v}"),
            )?;
            let o = written(
                app,
                main,
                &seen,
                "restore",
                pins(&v),
                &[&txt(&config), &txt(&catalog)],
                &hidden,
            )?;
            require(o["outcome"] == "restored", format!("the restore: {o}"))?;
            require(
                read(&config) == Some(bytes("original")) && mode(&config) == 0o644,
                format!("the restored config: {:?}", read(&config)),
            )?;
            require(!catalog.exists(), "restore left the catalog Apply made")?;
            untouched()
        })(),
    )?;
    passed("restore");

    step(
        "clear",
        (|| {
            let v = read_op(main, &seen, "preview", files(&config, &catalog, &auth))?;
            written(
                app,
                main,
                &seen,
                "apply",
                apply_input(&v),
                &[&txt(&config), LABEL],
                &hidden,
            )?;
            require(read(&config) == Some(bytes("applied")), "the second apply")?;
            signed_in()?;
            for k in ["edited_model", "edited_own"] {
                let (from, to) = pair(k);
                edit(&config, &from, &to)?;
            }
            let v = read_op(main, &seen, "preview", files(&config, &catalog, &auth))?;
            let o = written(
                app,
                main,
                &seen,
                "clear",
                pins(&v),
                &[&txt(&config)],
                &hidden,
            )?;
            require(o["outcome"] == "cleared", format!("the clear: {o}"))?;
            require(
                read(&config) == Some(bytes("cleared")),
                format!("the cleared config: {:?}", read(&config)),
            )?;
            require(!catalog.exists(), "clear left the untouched catalog")?;
            untouched()
        })(),
    )?;
    passed("clear");

    step(
        "corrupt",
        (|| {
            let v = read_op(main, &seen, "preview", files(&config, &catalog, &auth))?;
            written(
                app,
                main,
                &seen,
                "apply",
                apply_input(&v),
                &[&txt(&config), LABEL],
                &hidden,
            )?;
            let (from, to) = pair("corrupt");
            edit(&config, &from, &to)?;
            let corrupt = read(&config);
            let v = read_op(main, &seen, "preview", files(&config, &catalog, &auth))?;
            let st = &v["settings"];
            require(
                v["applied"] == true
                    && st["state"] == "refused"
                    && st["reason"]
                        .as_str()
                        .is_some_and(|r| r.contains("not TOML")),
                format!("the corrupt config's preview: {v}"),
            )?;
            let r = answered(
                app,
                main,
                &seen,
                "clear",
                pins(&v),
                &[&txt(&config)],
                &hidden,
                false,
            )?;
            require(
                r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("not TOML")),
                format!("a clear of the corrupt config should be refused: {r}"),
            )?;
            require(
                read(&config) == corrupt && read(&catalog) == Some(bytes("catalog")),
                "the refused clear changed a file",
            )?;
            signed_in()?;
            let o = written(
                app,
                main,
                &seen,
                "restore",
                pins(&v),
                &[&txt(&config), &txt(&catalog)],
                &hidden,
            )?;
            require(o["outcome"] == "restored", format!("the restore: {o}"))?;
            require(
                read(&config) == Some(bytes("cleared")),
                format!("the config restored: {:?}", read(&config)),
            )?;
            require(!catalog.exists(), "restore left the catalog Apply made")?;
            untouched()
        })(),
    )?;
    passed("corrupt");

    step(
        "stow",
        (|| {
            let (inode, _) = link(&stow_link)?;
            let sel = files(&stow_link, &stow_catalog, &stow_auth);
            let v = read_op(main, &seen, "preview", sel.clone())?;
            require(
                v["targets"][0]["target"] == json!(txt(&stow_target))
                    && v["targets"][0]["link"] == json!(stow_text),
                format!("the stow preview: {v}"),
            )?;
            written(
                app,
                main,
                &seen,
                "apply",
                apply_input(&v),
                &[&txt(&stow_link), &txt(&stow_target)],
                &hidden,
            )?;
            require(
                read(&stow_target) == Some(bytes("stow_applied")) && mode(&stow_target) == 0o600,
                format!("the stow target after apply: {:?}", read(&stow_target)),
            )?;
            require(
                read(&stow_catalog) == Some(bytes("catalog")),
                "the stow catalog differs",
            )?;
            require(
                read(&stow_auth) == Some(bytes("new_auth")),
                "the stow sign-in file is not the key alone",
            )?;
            require(
                link(&stow_link)? == (inode, PathBuf::from(&stow_text)),
                "the stow link is not the same link with the same text",
            )?;
            require(
                read(&stow_folder.join("keep.toml")) == Some(bytes("keep")),
                "a file beside the stow target changed",
            )?;
            let v = read_op(main, &seen, "preview", sel.clone())?;
            let replaced = read(&stow_target).unwrap_or_default();
            let tmp = stow_folder.join("config.toml.new");
            std::fs::write(&tmp, &replaced).map_err(|e| e.to_string())?;
            std::fs::rename(&tmp, &stow_target).map_err(|e| e.to_string())?;
            let before = snapshot(&home.join("dotfiles"))?;
            let r = answered(
                app,
                main,
                &seen,
                "restore",
                pins(&v),
                &[&txt(&stow_link)],
                &hidden,
                false,
            )?;
            require(
                r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("changed")),
                format!("a write to a replaced target should fail as changed: {r}"),
            )?;
            require(
                snapshot(&home.join("dotfiles"))? == before,
                "the refused write changed a file",
            )?;
            let v = read_op(main, &seen, "preview", sel)?;
            written(
                app,
                main,
                &seen,
                "restore",
                pins(&v),
                &[&txt(&stow_link)],
                &hidden,
            )?;
            require(
                read(&stow_target) == Some(bytes("stow"))
                    && !stow_catalog.exists()
                    && !stow_auth.exists(),
                format!("the stow files after restore: {:?}", read(&stow_target)),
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
            let sel = json!({"targets": [{"root": root_link, "path": "config.toml"},
                {"root": root_link, "path": "pluxy-model-catalog.json"},
                {"root": root_link, "path": "auth.json"}]});
            let v = read_op(main, &seen, "preview", sel.clone())?;
            written(
                app,
                main,
                &seen,
                "apply",
                apply_input(&v),
                &[&txt(&root_link), &txt(&root_config)],
                &hidden,
            )?;
            require(
                read(&root_config) == Some(bytes("root_applied")) && mode(&root_config) == 0o600,
                format!("the root's config after apply: {:?}", read(&root_config)),
            )?;
            require(
                read(&root_catalog) == Some(bytes("catalog")),
                "the root's catalog differs",
            )?;
            require(
                read(&root_auth) == Some(bytes("new_auth")),
                "the root's sign-in file is not the key alone",
            )?;
            let v = read_op(main, &seen, "preview", sel)?;
            written(
                app,
                main,
                &seen,
                "clear",
                pins(&v),
                &[&txt(&root_link)],
                &hidden,
            )?;
            require(
                !root_config.exists() && !root_catalog.exists() && !root_auth.exists(),
                "clear left the files it created",
            )?;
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
            let sel = files(&config, &catalog, &auth);
            let list = || -> Result<Vec<Value>, String> {
                Ok(read_op(main, &seen, "backup-list", json!({}))?["backups"]
                    .as_array()
                    .cloned()
                    .unwrap_or_default())
            };
            require(list()?.is_empty(), "a manual backup exists already")?;
            let v = read_op(main, &seen, "preview", sel.clone())?;
            let r = answered(
                app,
                main,
                &seen,
                "backup-create",
                pins(&v),
                &[&txt(&config)],
                &hidden,
                true,
            )?;
            require(
                r["ok"] == false,
                format!("a cancelled Create backup went ahead: {r}"),
            )?;
            require(list()?.is_empty(), "a cancelled Create backup kept one")?;
            let o = written(
                app,
                main,
                &seen,
                "backup-create",
                pins(&v),
                &[&txt(&config), "newest 10"],
                &hidden,
            )?;
            let id = s(&o["backup"]);
            let l = list()?;
            require(
                l.len() == 1
                    && l[0]["id"] == json!(id)
                    && l[0]["files"]
                        == json!([
                            {"selected": txt(&config), "path": null, "target": txt(&config),
                                "exists": true, "size": bytes("cleared").len()},
                            {"selected": txt(&catalog), "path": null, "target": txt(&catalog),
                                "exists": false, "size": 0},
                            {"selected": txt(&auth), "path": null, "target": txt(&auth),
                                "exists": true, "size": bytes("auth").len()}
                        ]),
                format!("the list after Create backup: {l:?}"),
            )?;
            let b = &x["backups"];
            edit(&config, &s(&b["edit"][0]), &s(&b["edit"][1]))?;
            let d = read_op(main, &seen, "backup-diff", json!({"backup": id}))?;
            require(
                d["same"] == false
                    && d["files"][0]["changes"] == b["diff"]
                    && d["files"][1]["same"] == true
                    && d["files"][2]["same"] == true,
                format!("the diff after the edit: {d}"),
            )?;
            for value in b["values"].as_array().into_iter().flatten() {
                require(!d.to_string().contains(&s(value)), "the diff shows a value")?;
            }
            let v = read_op(main, &seen, "preview", sel.clone())?;
            let mut input = pins(&v);
            input["backup"] = json!(id);
            written(
                app,
                main,
                &seen,
                "backup-restore",
                input,
                &[&txt(&config), "No automatic backup is created"],
                &hidden,
            )?;
            require(
                read(&config) == Some(bytes("cleared")),
                "the restored backup's config",
            )?;
            written(
                app,
                main,
                &seen,
                "backup-delete",
                json!({"backup": id}),
                &[],
                &hidden,
            )?;
            require(list()?.is_empty(), "the deleted backup is still listed")
        })(),
    )?;
    passed("backups");

    let launch =
        |recipe: &Value, extra: Value, needles: &[&str], cancel: bool| -> Result<Value, String> {
            let mut l = recipe.clone();
            if l.get("cwd").is_none() {
                l["cwd"] = json!(work);
            }
            for (k, v) in extra.as_object().into_iter().flatten() {
                l[k] = v.clone();
            }
            std::thread::sleep(SPACED);
            let slot = start(main, "launcher_launch", json!({ "launch": l }))?;
            let text = dialog_with(app, needles)?;
            seen.add(text);
            if cancel {
                press("alt+c")?;
            } else {
                std::thread::sleep(ARMED);
                press("alt+o")?;
            }
            let r = settle(main, &slot)?;
            seen.add(r.to_string());
            Ok(r)
        };

    step(
        "cli",
        (|| {
            let recipe = read_op(main, &seen, "recipe", json!({"target": "cli"}))?;
            require(
                recipe
                    == json!({"client": "Codex", "kind": "terminal", "program": "codex", "args": []}),
                format!("the CLI recipe: {recipe}"),
            )?;
            let auto = json!({"terminal": "automatic"});
            let needles = [
                EXECUTION,
                "launch",
                &txt(&terminal),
                &txt(&codex),
                &txt(&work),
            ];
            let r = launch(&recipe, auto.clone(), &needles, true)?;
            require(
                r["ok"] == false,
                format!("a cancelled launch went ahead: {r}"),
            )?;
            std::thread::sleep(Duration::from_secs(1));
            require(empty(&records)?, "a cancelled launch started something")?;
            let r = launch(&recipe, auto.clone(), &needles, false)?;
            require(r["ok"] == true, format!("the confirmed launch: {r}"))?;
            let (argv, cwd, _) = stand_in(&records, "terminal")?;
            require(
                argv == vec!["-e".to_string(), txt(&codex)] && cwd == txt(&work),
                format!("the terminal ran with {argv:?} in {cwd}"),
            )?;
            let (argv, cwd, env) = stand_in(&records, "codex")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("codex ran with {argv:?} in {cwd}"),
            )?;
            require(
                !env.contains(&key) && !env.contains(&login),
                "codex's environment holds the key or the login canary",
            )?;
            let mut o = auto;
            o["override"] = json!(override_codex);
            let r = launch(
                &recipe,
                o,
                &[EXECUTION, "launch", &txt(&override_codex)],
                false,
            )?;
            require(r["ok"] == true, format!("the override launch: {r}"))?;
            let _ = stand_in(&records, "terminal")?;
            let (argv, cwd, _) = stand_in(&records, "override")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("the override ran with {argv:?} in {cwd}"),
            )
        })(),
    )?;
    passed("cli");

    step(
        "app",
        (|| {
            read_refused(main, &seen, "recipe", json!({"target": "app"}), "full path")?;
            let recipe = read_op(
                main,
                &seen,
                "recipe",
                json!({"target": "app", "program": codex_app}),
            )?;
            require(
                recipe["kind"] == "direct"
                    && recipe["program"] == json!(txt(&codex_app))
                    && recipe["args"] == json!([]),
                format!("the App recipe: {recipe}"),
            )?;
            let r = launch(
                &recipe,
                json!({}),
                &[EXECUTION, "launch", &txt(&codex_app), &txt(&work)],
                false,
            )?;
            require(r["ok"] == true, format!("the App launch: {r}"))?;
            let (argv, cwd, env) = stand_in(&records, "app")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("the App ran with {argv:?} in {cwd}"),
            )?;
            require(!env.contains(&key), "the App's environment holds the key")
        })(),
    )?;
    passed("app");

    step(
        "service",
        (|| {
            let mut task = std::process::Command::new("sleep")
                .arg("600")
                .spawn()
                .map_err(|e| format!("the unrelated task: {e}"))?;
            let result = (|| {
                let recipe = read_op(main, &seen, "recipe", json!({"target": "service"}))?;
                let home_now = canon(home.clone())?;
                require(
                    recipe["kind"] == "direct"
                        && recipe["program"] == "codex"
                        && recipe["args"] == json!(["app-server", "daemon", "restart"]),
                    format!("the service recipe: {recipe}"),
                )?;
                let needles = [EXECUTION, "launch", &txt(&codex), "app-server"];
                let r = launch(&recipe, json!({}), &needles, true)?;
                require(
                    r["ok"] == false,
                    format!("a cancelled restart went ahead: {r}"),
                )?;
                std::thread::sleep(Duration::from_secs(1));
                require(empty(&records)?, "a cancelled restart started something")?;
                let r = launch(&recipe, json!({}), &needles, false)?;
                require(r["ok"] == true, format!("the confirmed restart: {r}"))?;
                let (argv, cwd, env) = stand_in(&records, "codex")?;
                require(
                    argv == ["app-server", "daemon", "restart"] && cwd == txt(&home_now),
                    format!("codex ran with {argv:?} in {cwd}"),
                )?;
                require(
                    !env.contains(&key),
                    "the restart's environment holds the key",
                )?;
                require(
                    task.try_wait().map_err(|e| e.to_string())?.is_none(),
                    "the unrelated task stopped",
                )
            })();
            let _ = task.kill();
            let _ = task.wait();
            result
        })(),
    )?;
    passed("service");

    step(
        "uninstall",
        (|| {
            let before = std::fs::read(&config).map_err(|e| e.to_string())?;
            seen.add(ok(main, "device_enable", json!({"id": w, "enabled": false}))?.to_string());
            seen.add(ok(main, "device_remove", json!({"id": w}))?.to_string());
            wait_for("no pluxy/codex-setup process once removed", || {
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
            let seen = seen.0.borrow();
            require(!seen.is_empty(), "the check saw no answer")?;
            require(
                !seen.iter().any(|t| hidden.iter().any(|h| t.contains(h))),
                "the key or the login canary reached the window or a confirmation",
            )?;
            let mut left = leftovers(&home.join(".codex"))?;
            left.extend(leftovers(&home.join("dotfiles"))?);
            left.extend(leftovers(&home.join(".config/codex-stow"))?);
            left.extend(leftovers(&home.join(".local/share/chezmoi"))?);
            require(left.is_empty(), format!("temporary files left: {left:?}"))?;
            untouched()?;
            require(
                read(&broken) == Some(bytes("broken"))
                    && read(&keyring) == Some(bytes("keyring"))
                    && read(&badcat.join("config.toml")) == Some(bytes("badcat_config")),
                "a refused file changed",
            )
        })(),
    )?;
    passed("audit");

    out["passed"] = json!(true);
    log("codex", out);
    Ok(())
}
