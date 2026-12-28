use super::admission::{ok, require, settle, start};
use super::program::processes;
use super::routing::{enable, install};
use super::tool_driver::{
    clear_records, edit, mode, place, read_json, records_empty, stand_in, Answer, Timing, Tool,
};
use super::transactions::{leftovers, link, read, snapshot};
use super::vault::type_key;
use super::{log, wait_for};
use serde_json::{json, Value};
use std::collections::BTreeMap;
use std::path::{Path, PathBuf};
use std::time::Duration;
use tauri::{AppHandle, Manager, Webview};

const PACKAGE: &str = "pluxy/pi-setup";
const EXECUTION: &str = "pluxy/execution";
const LABEL: &str = "fixture Pi key";
const CLIENT: &str = "Pi";
const SAME_INSTANT: &str = "an edit made in the same instant by another program may be lost";
const ADAPTER: &str = "pluxy-provider";
const MARKER: &str = ".pluxy-adapter.json";

fn tree(dir: &Path) -> Result<BTreeMap<String, String>, String> {
    fn walk(base: &Path, dir: &Path, out: &mut BTreeMap<String, String>) -> Result<(), String> {
        for e in std::fs::read_dir(dir).map_err(|e| format!("{}: {e}", dir.display()))? {
            let path = e.map_err(|e| e.to_string())?.path();
            let m = std::fs::symlink_metadata(&path).map_err(|e| e.to_string())?;
            if m.is_dir() {
                walk(base, &path, out)?;
            } else {
                require(m.is_file(), format!("{} is not a file", path.display()))?;
                let text = read(&path).ok_or_else(|| format!("{} is not text", path.display()))?;
                let rel = path.strip_prefix(base).map_err(|e| e.to_string())?;
                out.insert(rel.display().to_string(), text);
            }
        }
        Ok(())
    }
    let mut out = BTreeMap::new();
    if dir.exists() {
        walk(dir, dir, &mut out)?;
    }
    Ok(out)
}

fn bundled(x: &Value, marker: &str) -> Result<BTreeMap<String, String>, String> {
    let mut files: BTreeMap<String, String> =
        serde_json::from_value(x["adapter_files"].clone()).map_err(|e| e.to_string())?;
    files.insert(MARKER.to_string(), marker.to_string());
    Ok(files)
}

fn adapter_is(dir: &Path, expect: &BTreeMap<String, String>) -> Result<(), String> {
    let got = tree(dir)?;
    require(
        got == *expect,
        format!(
            "the adapter folder {} holds {:?}",
            dir.display(),
            got.keys().collect::<Vec<_>>()
        ),
    )?;
    for name in expect.keys() {
        require(
            mode(&dir.join(name)) == 0o644,
            format!("{name} in the adapter folder is not mode 0644"),
        )?;
    }
    Ok(())
}

pub(crate) fn run(app: &AppHandle, main: &Webview, fixtures: PathBuf) -> Result<(), String> {
    let x = read_json(&fixtures.join("expect.json"))?;
    let keys = read_json(&fixtures.join("keys.json"))?;
    let key = keys["key"].as_str().ok_or("no key")?.to_string();
    let s = |v: &Value| v.as_str().unwrap_or_default().to_string();
    let p = |v: &Value| PathBuf::from(s(v));
    let login = s(&x["login"]);
    let w = PACKAGE;
    let home = p(&x["home"]);
    let (agent, settings, config, cache, auth) = (
        p(&x["agent"]),
        p(&x["settings"]),
        p(&x["config"]),
        p(&x["cache"]),
        p(&x["auth"]),
    );
    let adapter = p(&x["adapter"]);
    let marker = s(&x["bytes"]["marker"]);
    let records = p(&x["records"]);
    let canon = |v: &Value| std::fs::canonicalize(p(v)).map_err(|e| e.to_string());
    let work = canon(&x["work"])?;
    let (terminal, pi_bin, installed) = (
        canon(&x["terminal"])?,
        canon(&x["pi"])?,
        canon(&x["installed"])?,
    );
    let (local_bin, agent_bin) = (p(&x["local_bin"]), p(&x["agent_bin"]));
    let (unknown, broken, foreign) = (
        p(&x["unknown"]),
        p(&x["broken"]),
        p(&x["foreign"]["folder"]),
    );
    let (foreign_settings, foreign_config, foreign_package) = (
        p(&x["foreign"]["settings"]),
        p(&x["foreign"]["config"]),
        p(&x["foreign"]["package"]),
    );
    let (stow, stow_settings, stow_config) = (
        p(&x["stow"]["folder"]),
        p(&x["stow"]["settings"]),
        p(&x["stow"]["config"]),
    );
    let (stow_settings_text, stow_config_text) =
        (s(&x["stow"]["settings_text"]), s(&x["stow"]["config_text"]));
    let (stow_target_settings, stow_target_config, dotfiles) = (
        p(&x["stow"]["target_settings"]),
        p(&x["stow"]["target_config"]),
        p(&x["stow"]["target_folder"]),
    );
    let (root_link, root_folder) = (p(&x["root"]["link"]), p(&x["root"]["folder"]));
    let fill = |v: &Value| s(v).replace("@KEY@", &key);
    let bytes = |k: &str| fill(&x["bytes"][k]);
    let edit_pair = |k: &str| (s(&x["edits"][k][0]), s(&x["edits"][k][1]));
    let txt = |q: &Path| q.display().to_string();
    let hidden = [key.as_str(), login.as_str()];
    let tool = Tool::new(app, main, PACKAGE, Timing::Armed, &hidden);
    let mut secret = String::new();
    let mut out = json!({"steps": []});
    let mut passed = |name: &str| out["steps"].as_array_mut().unwrap().push(json!(name));
    let untouched = || -> Result<(), String> {
        require(read(&auth) == Some(bytes("auth")), "auth.json changed")
    };
    let step = |name: &str, r: Result<(), String>| {
        r.and_then(|()| untouched())
            .map_err(|e| format!("{name}: {e}"))
    };
    let apply_input = |preview: &Value, secret: &str| {
        let mut i = x["settings_input"].clone();
        i["targets"] = preview["targets"].clone();
        i["key"] = json!(secret);
        i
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
    let tool_program = || -> Option<PathBuf> {
        std::fs::read_dir(&store).ok()?.find_map(|e| {
            let dir = e.ok()?.path();
            let manifest: Value =
                serde_json::from_slice(&std::fs::read(dir.join("pluxy-extension.json")).ok()?)
                    .ok()?;
            (manifest["id"] == w).then(|| dir.join("bin").join("tool"))
        })
    };
    let tool_program = tool_program().ok_or("pluxy/pi-setup is not in the store")?;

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
            for (q, says) in [(&unknown, "packages"), (&broken, "JSON")] {
                let v = tool.read_op("preview", json!({"folder": txt(q)}))?;
                let c = &v["pi"];
                require(
                    v["targets"][1]["target"] == json!(txt(&q.join("settings.json")))
                        && c["state"] == "refused"
                        && c["reason"].as_str().is_some_and(|r| r.contains(says)),
                    format!("the preview of {} should report it refused: {v}", txt(q)),
                )?;
            }
            let fv = tool.read_op("preview", json!({"folder": txt(&foreign)}))?;
            require(
                fv["pi"]["adapter"]["foreign"] == true,
                format!("the foreign preview: {fv}"),
            )?;
            let before = snapshot(&foreign)?;
            let r = tool.answered(
                "apply",
                apply_input(&fv, &secret),
                &[&txt(&foreign_config), &txt(&foreign_settings), LABEL],
                Answer::Confirm,
            )?;
            require(
                r["ok"] == false
                    && r["error"]
                        .as_str()
                        .is_some_and(|e| e.contains("not pluxy's")),
                format!("a confirmed apply to a foreign folder should be refused: {r}"),
            )?;
            require(
                snapshot(&foreign)? == before,
                "the refused apply to a foreign folder changed a file",
            )?;
            require(
                read(&foreign_settings) == Some(bytes("foreign_settings"))
                    && read(&foreign_package) == Some(bytes("foreign_package")),
                "a foreign folder's file changed",
            )?;
            let v = tool.read_op("preview", json!({}))?;
            let c = &v["pi"];
            require(
                v["applied"] == false
                    && v["targets"][0]["selected"] == json!(txt(&config))
                    && v["targets"][1]["selected"] == json!(txt(&settings))
                    && v["targets"][2]["selected"] == json!(txt(&cache))
                    && c["state"] == "not-configured"
                    && c["key_set"] == false
                    && c["base_url"] == "http://127.0.0.1:8317"
                    && c["model"] == "claude-sonnet-5-5"
                    && c["default_provider"] == "anthropic"
                    && c["provider"] == "pluxy"
                    && c["registered"] == false
                    && c["legacy"] == true
                    && c["adapter"]["installed"] == false
                    && c["adapter"]["version"].is_null()
                    && c["adapter"]["bundled"] == "1.4.25-pluxy.3",
                format!("the default preview: {v}"),
            )?;
            require(
                read(&settings) == Some(bytes("settings_original"))
                    && read(&config) == Some(bytes("config_original"))
                    && read(&cache) == Some(bytes("cache_original")),
                "a preview changed the files",
            )?;
            require(
                read(&unknown.join("settings.json")) == Some(bytes("unknown"))
                    && read(&broken.join("settings.json")) == Some(bytes("broken")),
                "a refused folder changed",
            )?;
            Ok(())
        })(),
    )?;
    passed("unknown");

    step(
        "apply",
        (|| {
            let v = tool.read_op("preview", json!({}))?;
            let o = tool.written(
                "apply",
                apply_input(&v, &secret),
                &[
                    &txt(&config),
                    &txt(&settings),
                    &txt(&cache),
                    LABEL,
                    SAME_INSTANT,
                ],
            )?;
            require(o["outcome"] == "applied", format!("the apply: {o}"))?;
            require(
                read(&config) == Some(bytes("config_applied"))
                    && mode(&config) == 0o600
                    && read(&settings) == Some(bytes("settings_applied"))
                    && mode(&settings) == 0o600
                    && !cache.exists(),
                format!(
                    "the applied files: {:?} {:?} cache present: {}",
                    read(&config),
                    read(&settings),
                    cache.exists()
                ),
            )?;
            adapter_is(&adapter, &bundled(&x, &marker)?)?;
            let v = tool.read_op(
                "preview",
                json!({"base_url": x["settings_input"]["base_url"]}),
            )?;
            let c = &v["pi"];
            require(
                v["applied"] == true
                    && c["state"] == "configured"
                    && c["key_set"] == true
                    && c["base_url"] == "http://127.0.0.1:41999"
                    && c["model"] == "gpt-6.1-sol"
                    && c["default_provider"] == "pluxy"
                    && c["registered"] == true
                    && c["legacy"] == false
                    && c["adapter"]["installed"] == true
                    && c["adapter"]["version"] == "1.4.25-pluxy.3"
                    && c["adapter"]["update"] == false,
                format!("the applied config read back: {v}"),
            )?;
            Ok(())
        })(),
    )?;
    passed("apply");

    step(
        "plugin_update",
        (|| {
            std::fs::write(adapter.join(MARKER), bytes("marker_stale"))
                .map_err(|e| e.to_string())?;
            std::fs::write(adapter.join("extensions").join("old.ts"), bytes("stale"))
                .map_err(|e| e.to_string())?;
            let v = tool.read_op("preview", json!({}))?;
            require(
                v["pi"]["adapter"]["version"] == "1.4.24-pluxy.1"
                    && v["pi"]["adapter"]["update"] == true,
                format!("the stale adapter's preview: {v}"),
            )?;
            tool.written(
                "update",
                json!({"targets": v["targets"], "plugin": v["pi"]["adapter"]["pin"]}),
                &[&txt(&agent)],
            )?;
            adapter_is(&adapter, &bundled(&x, &marker)?)?;
            let stray = std::fs::read_dir(&agent)
                .map_err(|e| e.to_string())?
                .filter_map(Result::ok)
                .any(|e| {
                    e.file_name()
                        .to_string_lossy()
                        .starts_with(".pluxy-provider")
                });
            require(
                !stray,
                "the update left a .pluxy-provider entry in the agent folder",
            )?;
            require(
                read(&settings) == Some(bytes("settings_applied"))
                    && read(&config) == Some(bytes("config_applied"))
                    && !cache.exists(),
                "the update changed a config file",
            )?;
            Ok(())
        })(),
    )?;
    passed("plugin_update");

    step(
        "plugin_uninstall",
        (|| {
            let v = tool.read_op("preview", json!({}))?;
            tool.written(
                "uninstall",
                json!({"targets": v["targets"], "plugin": v["pi"]["adapter"]["pin"]}),
                &[],
            )?;
            require(
                read(&settings) == Some(bytes("settings_uninstalled"))
                    && read(&config) == Some(bytes("config_applied"))
                    && !adapter.exists(),
                format!(
                    "the uninstalled files: {:?} adapter present: {}",
                    read(&settings),
                    adapter.exists()
                ),
            )?;
            let v = tool.read_op("preview", json!({}))?;
            require(
                v["pi"]["registered"] == false
                    && v["pi"]["adapter"]["installed"] == false
                    && v["pi"]["state"] == "not-configured",
                format!("the preview after uninstall: {v}"),
            )?;
            Ok(())
        })(),
    )?;
    passed("plugin_uninstall");

    step(
        "restore",
        (|| {
            let v = tool.read_op("preview", json!({}))?;
            tool.written(
                "apply",
                apply_input(&v, &secret),
                &[&txt(&config), &txt(&settings), &txt(&cache), LABEL],
            )?;
            require(
                read(&settings) == Some(bytes("settings_applied"))
                    && read(&config) == Some(bytes("config_applied"))
                    && !cache.exists(),
                "the apply again",
            )?;
            adapter_is(&adapter, &bundled(&x, &marker)?)?;
            let (from, to) = edit_pair("theme");
            edit(&settings, &from, &to)?;
            let v = tool.read_op("preview", json!({}))?;
            require(
                v["edited"] == json!([false, true, false]),
                format!("the edit is not seen: {v}"),
            )?;
            let o = tool.written(
                "restore",
                json!({"targets": v["targets"]}),
                &[&txt(&config), &txt(&settings), &txt(&cache)],
            )?;
            require(o["outcome"] == "restored", format!("the restore: {o}"))?;
            require(
                read(&settings) == Some(bytes("settings_original"))
                    && read(&config) == Some(bytes("config_original"))
                    && read(&cache) == Some(bytes("cache_original"))
                    && mode(&config) == 0o600
                    && mode(&settings) == 0o644
                    && !adapter.exists(),
                format!(
                    "the restored files: {:?} {:?} {:?}",
                    read(&settings),
                    read(&config),
                    read(&cache)
                ),
            )?;
            Ok(())
        })(),
    )?;
    passed("restore");

    step(
        "clear",
        (|| {
            let v = tool.read_op("preview", json!({}))?;
            tool.written(
                "apply",
                apply_input(&v, &secret),
                &[&txt(&config), &txt(&settings), &txt(&cache), LABEL],
            )?;
            require(
                read(&settings) == Some(bytes("settings_applied"))
                    && read(&config) == Some(bytes("config_applied"))
                    && !cache.exists(),
                "the second apply",
            )?;
            adapter_is(&adapter, &bundled(&x, &marker)?)?;
            let (from, to) = edit_pair("quiet");
            edit(&settings, &from, &to)?;
            let (from, to) = edit_pair("mcp");
            edit(&settings, &from, &to)?;
            let v = tool.read_op("preview", json!({}))?;
            let o = tool.written(
                "clear",
                json!({"targets": v["targets"]}),
                &[&txt(&config), &txt(&settings), &txt(&cache)],
            )?;
            require(o["outcome"] == "cleared", format!("the clear: {o}"))?;
            require(
                read(&settings) == Some(bytes("settings_cleared"))
                    && read(&config) == Some(bytes("config_original"))
                    && read(&cache) == Some(bytes("cache_original"))
                    && !adapter.exists(),
                format!(
                    "the cleared files: {:?} {:?} {:?}",
                    read(&settings),
                    read(&config),
                    read(&cache)
                ),
            )?;
            Ok(())
        })(),
    )?;
    passed("clear");

    step(
        "corrupt",
        (|| {
            for (file, pair, says) in [
                (&settings, "corrupt", "JSON"),
                (&settings, "model_shape", "defaultModel"),
                (&config, "provider_shape", "providerId"),
            ] {
                let v = tool.read_op("preview", json!({}))?;
                tool.written(
                    "apply",
                    apply_input(&v, &secret),
                    &[&txt(&config), &txt(&settings), &txt(&cache), LABEL],
                )?;
                adapter_is(&adapter, &bundled(&x, &marker)?)?;
                let (from, to) = edit_pair(pair);
                edit(file, &from, &to)?;
                let before = (read(&settings), read(&config));
                let v = tool.read_op("preview", json!({}))?;
                let c = &v["pi"];
                require(
                    v["applied"] == true
                        && c["state"] == "refused"
                        && c["reason"].as_str().is_some_and(|r| r.contains(says))
                        && c["adapter"]["installed"] == true,
                    format!("the {pair} preview: {v}"),
                )?;
                for op in ["clear", "uninstall"] {
                    let mut input = json!({"targets": v["targets"]});
                    if op == "uninstall" {
                        input["plugin"] = c["adapter"]["pin"].clone();
                    }
                    let r = tool.answered(op, input, &[&txt(file)], Answer::Confirm)?;
                    require(
                        r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains(says)),
                        format!("a {op} of the {pair} files should be refused: {r}"),
                    )?;
                    require(
                        (read(&settings), read(&config)) == before && adapter.exists(),
                        format!("the refused {op} of the {pair} files changed them"),
                    )?;
                }
                let o = tool.written("restore", json!({"targets": v["targets"]}), &[&txt(file)])?;
                require(o["outcome"] == "restored", format!("the restore: {o}"))?;
                require(
                    read(&settings) == Some(bytes("settings_cleared"))
                        && read(&config) == Some(bytes("config_original"))
                        && read(&cache) == Some(bytes("cache_original"))
                        && !adapter.exists(),
                    format!(
                        "the {pair} files restored: {:?} {:?} {:?}",
                        read(&settings),
                        read(&config),
                        read(&cache)
                    ),
                )?;
            }
            Ok(())
        })(),
    )?;
    passed("corrupt");

    step(
        "backups",
        (|| {
            let v = tool.read_op("preview", json!({}))?;
            let b = tool.written(
                "backup-create",
                json!({"targets": v["targets"]}),
                &[&txt(&config), &txt(&settings), &txt(&cache)],
            )?;
            let id = s(&b["backup"]);
            let list = tool.read_op("backup-list", json!({}))?;
            require(
                list["backups"].as_array().map(Vec::len) == Some(1)
                    && list["backups"][0]["id"] == json!(id),
                format!("the backup list: {list}"),
            )?;
            let (from, to) = edit_pair("backup");
            edit(&settings, &from, &to)?;
            let d = tool.read_op("backup-diff", json!({"backup": id}))?;
            require(
                d["files"][1]["changes"] == x["backups"]["diff"]
                    && d["files"][0]["changes"] == json!([])
                    && d["files"][2]["changes"] == json!([]),
                format!("the backup diff: {d}"),
            )?;
            for value in x["backups"]["values"].as_array().into_iter().flatten() {
                require(
                    !d.to_string().contains(&s(value)) && !list.to_string().contains(&s(value)),
                    "a backup answer holds a file's value",
                )?;
            }
            let v = tool.read_op("preview", json!({}))?;
            tool.written(
                "backup-restore",
                json!({"backup": id, "targets": v["targets"]}),
                &[&txt(&config), &txt(&settings), &txt(&cache)],
            )?;
            require(
                read(&settings) == Some(bytes("settings_cleared"))
                    && read(&config) == Some(bytes("config_original"))
                    && read(&cache) == Some(bytes("cache_original")),
                format!(
                    "the restored backup: {:?} {:?} {:?}",
                    read(&settings),
                    read(&config),
                    read(&cache)
                ),
            )?;
            tool.written("backup-delete", json!({"backup": id}), &[])?;
            let list = tool.read_op("backup-list", json!({}))?;
            require(
                list["backups"] == json!([]),
                format!("the deleted backup is still listed: {list}"),
            )?;
            Ok(())
        })(),
    )?;
    passed("backups");

    step(
        "stow",
        (|| {
            let stow_sel = json!({"targets": [
                {"file": txt(&stow_config)},
                {"file": txt(&stow_settings)},
                {"file": txt(&stow.join("pluxy-models.json"))},
            ]});
            let (ino_settings, _) = link(&stow_settings)?;
            let (ino_config, _) = link(&stow_config)?;
            let v = tool.read_op("preview", stow_sel.clone())?;
            require(
                v["targets"][0]["target"] == json!(txt(&stow_target_config))
                    && v["targets"][0]["link"] == json!(stow_config_text)
                    && v["targets"][1]["target"] == json!(txt(&stow_target_settings))
                    && v["targets"][1]["link"] == json!(stow_settings_text),
                format!("the stow preview: {v}"),
            )?;
            tool.written(
                "apply",
                apply_input(&v, &secret),
                &[&txt(&stow_settings), &txt(&stow_target_settings)],
            )?;
            require(
                read(&stow_target_settings) == Some(bytes("stow_settings_applied"))
                    && mode(&stow_target_settings) == 0o600
                    && read(&stow_target_config) == Some(bytes("stow_config_applied")),
                format!(
                    "the stow targets after apply: {:?} {:?}",
                    read(&stow_target_settings),
                    read(&stow_target_config)
                ),
            )?;
            require(
                link(&stow_settings)? == (ino_settings, PathBuf::from(&stow_settings_text))
                    && link(&stow_config)? == (ino_config, PathBuf::from(&stow_config_text)),
                "a stow link is not the same link with the same text",
            )?;
            require(
                read(&dotfiles.join("keep.json")) == Some(bytes("keep")),
                "a file beside the stow targets changed",
            )?;
            adapter_is(&stow.join(ADAPTER), &bundled(&x, &marker)?)?;
            require(
                !dotfiles.join(ADAPTER).exists(),
                "the stow apply put an adapter folder among the targets",
            )?;
            let v = tool.read_op("preview", stow_sel.clone())?;
            let replaced = read(&stow_target_settings).unwrap_or_default();
            let tmp = dotfiles.join("settings.json.new");
            std::fs::write(&tmp, &replaced).map_err(|e| e.to_string())?;
            std::fs::rename(&tmp, &stow_target_settings).map_err(|e| e.to_string())?;
            let before = snapshot(&home.join("dotfiles"))?;
            let r = tool.answered(
                "restore",
                json!({"targets": v["targets"]}),
                &[&txt(&stow_settings)],
                Answer::Confirm,
            )?;
            require(
                r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("changed")),
                format!("a write to a replaced target should fail as changed: {r}"),
            )?;
            require(
                snapshot(&home.join("dotfiles"))? == before,
                "the refused write changed a file",
            )?;
            let v = tool.read_op("preview", stow_sel.clone())?;
            tool.written(
                "restore",
                json!({"targets": v["targets"]}),
                &[&txt(&stow_settings)],
            )?;
            require(
                read(&stow_target_settings) == Some(bytes("stow_settings"))
                    && read(&stow_target_config) == Some(bytes("stow_config"))
                    && !stow.join(ADAPTER).exists(),
                format!(
                    "the stow targets after restore: {:?} {:?}",
                    read(&stow_target_settings),
                    read(&stow_target_config)
                ),
            )?;
            require(
                link(&stow_settings)? == (ino_settings, PathBuf::from(&stow_settings_text))
                    && link(&stow_config)? == (ino_config, PathBuf::from(&stow_config_text)),
                "a stow link changed",
            )?;
            Ok(())
        })(),
    )?;
    passed("stow");

    step(
        "root",
        (|| {
            let (inode, _) = link(&root_link)?;
            let sel = json!({"folder": txt(&root_link)});
            let v = tool.read_op("preview", sel.clone())?;
            tool.written(
                "apply",
                apply_input(&v, &secret),
                &[&txt(&root_link), &txt(&root_folder.join("settings.json"))],
            )?;
            require(
                read(&root_folder.join("settings.json")) == Some(bytes("root_settings"))
                    && read(&root_folder.join("pluxy.json")) == Some(bytes("root_config"))
                    && !root_folder.join("pluxy-models.json").exists(),
                format!(
                    "the root's files after apply: {:?} {:?}",
                    read(&root_folder.join("settings.json")),
                    read(&root_folder.join("pluxy.json"))
                ),
            )?;
            adapter_is(&root_folder.join(ADAPTER), &bundled(&x, &marker)?)?;
            let v = tool.read_op("preview", sel)?;
            tool.written(
                "clear",
                json!({"targets": v["targets"]}),
                &[&txt(&root_link)],
            )?;
            require(
                std::fs::read_dir(&root_folder)
                    .map_err(|e| e.to_string())?
                    .next()
                    .is_none(),
                "clear left a file in the root folder",
            )?;
            require(
                link(&root_link)? == (inode, root_folder.clone()),
                "the root link changed",
            )?;
            Ok(())
        })(),
    )?;
    passed("root");

    step(
        "launch",
        (|| {
            let clean = |env: &str, who: &str| {
                require(
                    !env.contains(&key) && !env.contains(&login),
                    format!("{who}'s environment holds the key or the login canary"),
                )
            };
            let in_work = json!({"cwd": work, "terminal": "automatic"});
            let recipe = tool.read_op("recipe", json!({}))?;
            require(
                recipe
                    == json!({"client": CLIENT, "kind": "terminal", "program": "pi",
                        "args": []}),
                format!("the recipe: {recipe}"),
            )?;
            let needles = [
                EXECUTION,
                "launch",
                &txt(&terminal),
                &txt(&pi_bin),
                &txt(&work),
            ];
            let r = tool.launch(&recipe, in_work.clone(), &needles, Answer::Cancel)?;
            require(
                r["ok"] == false,
                format!("a cancelled launch went ahead: {r}"),
            )?;
            std::thread::sleep(Duration::from_secs(1));
            require(
                records_empty(&records)?,
                "a cancelled launch started something",
            )?;
            let r = tool.launch(&recipe, in_work.clone(), &needles, Answer::Confirm)?;
            require(r["ok"] == true, format!("the confirmed launch: {r}"))?;
            let (argv, cwd, _) = stand_in(&records, "terminal")?;
            require(
                argv == vec!["-e".to_string(), txt(&pi_bin)] && cwd == txt(&work),
                format!("the terminal ran with {argv:?} in {cwd}"),
            )?;
            let (argv, cwd, env) = stand_in(&records, "pi")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("pi ran with {argv:?} in {cwd}"),
            )?;
            clean(&env, "pi")?;
            clear_records(&records)?;
            place(&installed, &local_bin)?;
            let recipe = tool.read_op("recipe", json!({}))?;
            require(
                recipe["program"] == json!(txt(&local_bin)),
                format!("the recipe with pi in ~/.local/bin: {recipe}"),
            )?;
            let r = tool.launch(
                &recipe,
                in_work.clone(),
                &[EXECUTION, "launch", &txt(&local_bin)],
                Answer::Confirm,
            )?;
            require(r["ok"] == true, format!("the installed pi's launch: {r}"))?;
            let (argv, cwd, env) = stand_in(&records, "installed")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("the installed pi ran with {argv:?} in {cwd}"),
            )?;
            clean(&env, "the installed pi")?;
            place(&installed, &agent_bin)?;
            let recipe = tool.read_op("recipe", json!({}))?;
            require(
                recipe["program"] == json!(txt(&agent_bin)),
                format!("the recipe with pi in the agent folder's bin: {recipe}"),
            )?;
            clear_records(&records)?;
            let r = tool.launch(
                &recipe,
                in_work.clone(),
                &[EXECUTION, "launch", &txt(&agent_bin)],
                Answer::Confirm,
            )?;
            require(
                r["ok"] == true,
                format!("the agent folder's pi's launch: {r}"),
            )?;
            let (argv, cwd, env) = stand_in(&records, "installed")?;
            require(
                argv.is_empty() && cwd == txt(&work),
                format!("the agent folder's pi ran with {argv:?} in {cwd}"),
            )?;
            clean(&env, "the agent folder's pi")?;
            Ok(())
        })(),
    )?;
    passed("launch");

    step(
        "uninstall",
        (|| {
            let before = (read(&settings), read(&config), read(&cache));
            tool.record(ok(main, "device_enable", json!({"id": w, "enabled": false}))?.to_string());
            tool.record(ok(main, "device_remove", json!({"id": w}))?.to_string());
            wait_for("no pluxy/pi-setup process once removed", || {
                processes(&tool_program).is_empty().then_some(())
            })?;
            require(
                (read(&settings), read(&config), read(&cache)) == before,
                "removing the package changed a file",
            )?;
            Ok(())
        })(),
    )?;
    passed("uninstall");

    step(
        "audit",
        (|| {
            tool.audit()?;
            let mut left = leftovers(&agent)?;
            left.extend(leftovers(&home.join("dotfiles"))?);
            left.extend(leftovers(&home.join(".local/share/chezmoi"))?);
            left.retain(|p| !p.ends_with(&format!("/{ADAPTER}/{MARKER}")));
            require(left.is_empty(), format!("temporary files left: {left:?}"))?;
            require(
                read(&unknown.join("settings.json")) == Some(bytes("unknown"))
                    && read(&broken.join("settings.json")) == Some(bytes("broken"))
                    && read(&foreign_settings) == Some(bytes("foreign_settings"))
                    && read(&foreign_package) == Some(bytes("foreign_package")),
                "a refused folder changed",
            )?;
            Ok(())
        })(),
    )?;
    passed("audit");

    out["passed"] = json!(true);
    log("pi", out);
    Ok(())
}
