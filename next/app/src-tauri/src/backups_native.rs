use super::admission::{press, require, settle, start};
use super::claude_code::{confirmed, edit, mode, read_op, read_refused, written, Seen};
use super::transactions::{link, read};
use super::vault::dialog_with;
use serde_json::{json, Value};
use sha2::{Digest, Sha256};
use std::os::unix::fs::PermissionsExt;
use std::path::{Path, PathBuf};
use tauri::{AppHandle, Manager, Webview};

const PACKAGE: &str = "pluxy/claude-code";
const KEEP: usize = 10;
const NO_AUTOMATIC: &str = "No automatic backup is created";

pub(super) struct Ctx<'a> {
    pub app: &'a AppHandle,
    pub main: &'a Webview,
    pub seen: &'a Seen,
    pub hidden: &'a [&'a str],
    pub x: &'a Value,
    pub key: &'a str,
    pub secret: &'a str,
}

fn vault_backups(app: &AppHandle) -> Result<Vec<(String, String)>, String> {
    let name: String = Sha256::digest(PACKAGE.as_bytes())
        .iter()
        .map(|b| format!("{b:02x}"))
        .collect();
    let index = app
        .path()
        .app_data_dir()
        .map_err(|e| e.to_string())?
        .join("vault")
        .join("packages")
        .join(name)
        .join("index.json");
    let v: Value = serde_json::from_slice(&std::fs::read(&index).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())?;
    Ok(v["backups"]
        .as_array()
        .into_iter()
        .flatten()
        .map(|b| {
            (
                b["id"].as_str().unwrap_or_default().to_string(),
                b["label"].as_str().unwrap_or_default().to_string(),
            )
        })
        .collect())
}

fn in_vault(app: &AppHandle, id: &str) -> Result<bool, String> {
    Ok(vault_backups(app)?.iter().any(|(b, _)| b == id))
}

fn files(dir: &Path) -> Vec<(PathBuf, Vec<u8>)> {
    let mut out = Vec::new();
    let mut todo = vec![dir.to_path_buf()];
    while let Some(d) = todo.pop() {
        for e in std::fs::read_dir(&d).into_iter().flatten().flatten() {
            let p = e.path();
            match e.file_type() {
                Ok(t) if t.is_dir() => todo.push(p),
                Ok(t) if t.is_file() => {
                    out.push((p.clone(), std::fs::read(&p).unwrap_or_default()))
                }
                _ => {}
            }
        }
    }
    out
}

pub(super) fn run(c: &Ctx) -> Result<(), String> {
    let (app, main, seen, x) = (c.app, c.main, c.seen, c.x);
    let s = |v: &Value| v.as_str().unwrap_or_default().to_string();
    let p = |v: &Value| PathBuf::from(s(v));
    let txt = |q: &Path| q.display().to_string();
    let bytes = |k: &str| s(&x["bytes"][k]).replace("@KEY@", c.key);
    let settings = p(&x["settings"]);
    let (root_link, root_text, root_file) = (
        p(&x["root"]["link"]),
        s(&x["root"]["text"]),
        p(&x["root"]["file"]),
    );
    let (root_inode, _) = link(&root_link)?;
    let b = &x["backups"];
    let values: Vec<String> = b["values"]
        .as_array()
        .into_iter()
        .flatten()
        .map(s)
        .chain(c.hidden.iter().map(|h| h.to_string()))
        .collect();
    let mut answers: Vec<String> = Vec::new();
    let mut note = |v: &Value| answers.push(v.to_string());
    let file = |q: &Path| json!({"targets": [{"file": q}]});
    let root_sel = json!({"targets": [{"root": root_link, "path": "settings.json"}]});
    let preview = |sel: &Value| read_op(main, seen, "preview", sel.clone());
    let list = |note: &mut dyn FnMut(&Value)| -> Result<Vec<Value>, String> {
        let v = read_op(main, seen, "backup-list", json!({}))?;
        note(&v);
        require(v["keep"] == KEEP, format!("the list's keep: {v}"))?;
        Ok(v["backups"].as_array().cloned().unwrap_or_default())
    };
    let ids = |l: &[Value]| l.iter().map(|e| s(&e["id"])).collect::<Vec<_>>();
    let diff = |id: &str, note: &mut dyn FnMut(&Value)| -> Result<Value, String> {
        let v = read_op(main, seen, "backup-diff", json!({"backup": id}))?;
        note(&v);
        Ok(v)
    };
    let create = |sel: &Value, at: &Path, note: &mut dyn FnMut(&Value)| -> Result<Value, String> {
        let v = preview(sel)?;
        let o = written(
            app,
            main,
            seen,
            "backup-create",
            json!({"targets": v["targets"]}),
            &[&txt(at), "newest 10"],
            c.hidden,
        )?;
        note(&o);
        require(
            o["backup"].as_str().is_some_and(|i| i.starts_with("b-")),
            format!("the new backup: {o}"),
        )?;
        Ok(o)
    };
    let cancelled = |op: &str, input: Value, needles: &[&str]| -> Result<Value, String> {
        let slot = start(
            main,
            "program_call",
            json!({"package": PACKAGE, "op": op, "input": input}),
        )?;
        let what = format!("{PACKAGE} {op}");
        let mut all = vec![what.as_str()];
        all.extend_from_slice(needles);
        let text = dialog_with(app, &all)?;
        seen.add(text);
        press("alt+c")?;
        let r = settle(main, &slot)?;
        seen.add(r.to_string());
        require(
            r["ok"] == false,
            format!("a cancelled {op} went ahead: {r}"),
        )?;
        Ok(r)
    };

    require(
        list(&mut note)?.is_empty(),
        "a manual backup exists already",
    )?;
    require(
        read(&settings) == Some(bytes("cleared")),
        "the settings do not hold the cleared bytes",
    )?;

    let v = preview(&file(&settings))?;
    cancelled(
        "backup-create",
        json!({"targets": v["targets"]}),
        &[&txt(&settings)],
    )?;
    require(
        list(&mut note)?.is_empty(),
        "a cancelled Create backup kept one",
    )?;
    let backed_up_mode = mode(&settings);
    let first = s(&create(&file(&settings), &settings, &mut note)?["backup"]);
    let l = list(&mut note)?;
    require(
        l.len() == 1
            && l[0]["id"] == json!(first)
            && l[0]["files"]
                == json!([{"selected": txt(&settings), "path": null, "target": txt(&settings),
                    "exists": true, "size": bytes("cleared").len()}]),
        format!("the list after Create backup: {l:?}"),
    )?;
    require(in_vault(app, &first)?, "the backup is not in the vault")?;

    let d = diff(&first, &mut note)?;
    require(
        d["same"] == true && d["files"][0]["changes"] == json!([]),
        format!("the diff of an unchanged file: {d}"),
    )?;
    for e in b["edits"].as_array().into_iter().flatten() {
        edit(&settings, &s(&e[0]), &s(&e[1]))?;
    }
    let chosen_mode = if backed_up_mode == 0o640 {
        0o604
    } else {
        0o640
    };
    std::fs::set_permissions(&settings, std::fs::Permissions::from_mode(chosen_mode))
        .map_err(|e| e.to_string())?;
    let edited = read(&settings).unwrap_or_default();
    let d = diff(&first, &mut note)?;
    require(
        d["same"] == false
            && d["files"].as_array().map(Vec::len) == Some(1)
            && d["files"][0]["target"] == json!(txt(&settings))
            && d["files"][0]["exists"] == true
            && d["files"][0]["now_exists"] == true
            && d["files"][0]["readable"] == true
            && d["files"][0]["changes"] == b["diff"]
            && d["files"][0]["more"] == 0,
        format!("the diff after the person's edits: {d}"),
    )?;

    let v = preview(&file(&settings))?;
    let input = json!({"backup": first, "targets": v["targets"]});
    cancelled(
        "backup-restore",
        input.clone(),
        &[&txt(&settings), &first, NO_AUTOMATIC],
    )?;
    require(
        read(&settings) == Some(edited.clone()),
        "a cancelled restore changed the settings",
    )?;
    let o = written(
        app,
        main,
        seen,
        "backup-restore",
        input,
        &[&txt(&settings), &first, NO_AUTOMATIC],
        c.hidden,
    )?;
    note(&o);
    require(
        read(&settings) == Some(bytes("cleared")) && mode(&settings) == chosen_mode,
        format!(
            "the settings after the restore: {:?}, mode {:o}",
            read(&settings),
            mode(&settings)
        ),
    )?;
    require(
        diff(&first, &mut note)?["same"] == true,
        "the restored file differs from its backup",
    )?;

    std::fs::write(&settings, b"{\n  // broken by hand\n}\n").map_err(|e| e.to_string())?;
    let v = preview(&file(&settings))?;
    require(
        v["settings"]["state"] == "refused",
        format!("the preview of a broken file: {v}"),
    )?;
    let d = diff(&first, &mut note)?;
    require(
        d["same"] == false && d["files"][0]["readable"] == false,
        format!("the diff against a broken file: {d}"),
    )?;
    let o = written(
        app,
        main,
        seen,
        "backup-restore",
        json!({"backup": first, "targets": v["targets"]}),
        &[&txt(&settings), &first],
        c.hidden,
    )?;
    note(&o);
    require(
        read(&settings) == Some(bytes("cleared")) && mode(&settings) == chosen_mode,
        format!(
            "the broken file after the restore: {:?}, mode {:o}",
            read(&settings),
            mode(&settings)
        ),
    )?;

    let stranger = format!("b-{}", "0123456789abcdef".repeat(2));
    read_refused(
        main,
        seen,
        "backup-diff",
        json!({"backup": stranger}),
        "no manual backup",
    )?;
    let v = preview(&root_sel)?;
    let r = confirmed(
        app,
        main,
        seen,
        "backup-restore",
        json!({"backup": first, "targets": v["targets"]}),
        &[&first],
        c.hidden,
    )?;
    require(
        r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains("backup of")),
        format!("a backup restored onto another file should be refused: {r}"),
    )?;
    require(!root_file.exists(), "the refused restore created a file")?;

    let absent = s(&create(&root_sel, &root_file, &mut note)?["backup"]);
    let l = list(&mut note)?;
    require(
        ids(&l) == vec![absent.clone(), first.clone()]
            && l[0]["files"][0]["exists"] == false
            && l[0]["files"][0]["size"] == 0
            && l[0]["files"][0]["selected"] == json!(txt(&root_link))
            && l[0]["files"][0]["target"] == json!(txt(&root_file)),
        format!("the list with an absent file's backup: {l:?}"),
    )?;
    let v = preview(&root_sel)?;
    let mut input = x["settings_input"].clone();
    input["targets"] = v["targets"].clone();
    input["key"] = json!(c.secret);
    written(
        app,
        main,
        seen,
        "apply",
        input,
        &[&txt(&root_link)],
        c.hidden,
    )?;
    require(
        read(&root_file) == Some(bytes("root_applied")),
        "the root's file after apply",
    )?;
    let library: Vec<String> = vault_backups(app)?
        .into_iter()
        .filter(|(_, label)| label.starts_with("tx "))
        .map(|(id, _)| id)
        .collect();
    require(
        !library.is_empty(),
        "the applied set's record names no backup in the vault",
    )?;
    let theirs = &library[0];
    read_refused(
        main,
        seen,
        "backup-diff",
        json!({"backup": theirs}),
        "no manual backup",
    )?;
    let r = confirmed(
        app,
        main,
        seen,
        "backup-delete",
        json!({"backup": theirs}),
        &[theirs],
        c.hidden,
    )?;
    require(
        r["ok"] == false
            && r["error"]
                .as_str()
                .is_some_and(|e| e.contains("no manual backup")),
        format!("deleting the library's backup should be refused: {r}"),
    )?;
    require(
        in_vault(app, theirs)?,
        "the library's backup left the vault",
    )?;

    for _ in 0..KEEP - 2 {
        create(&file(&settings), &settings, &mut note)?;
    }
    let l = list(&mut note)?;
    require(
        l.len() == KEEP && ids(&l).last() == Some(&first),
        format!("the list with ten backups: {:?}", ids(&l)),
    )?;
    let o = create(&file(&settings), &settings, &mut note)?;
    require(
        o["deleted"] == json!([first]),
        format!("the eleventh Create backup: {o}"),
    )?;
    let l = list(&mut note)?;
    require(
        l.len() == KEEP && !ids(&l).contains(&first) && ids(&l).contains(&absent),
        format!("the list after retention: {:?}", ids(&l)),
    )?;
    require(
        !in_vault(app, &first)?,
        "the oldest backup is still in the vault",
    )?;
    for id in &library {
        require(
            in_vault(app, id)?,
            "retention deleted a backup the applied set's record names",
        )?;
    }

    let d = diff(&absent, &mut note)?;
    require(
        d["same"] == false
            && d["files"][0]["exists"] == false
            && d["files"][0]["now_exists"] == true,
        format!("the diff of an absent file's backup: {d}"),
    )?;
    let v = preview(&root_sel)?;
    written(
        app,
        main,
        seen,
        "backup-restore",
        json!({"backup": absent, "targets": v["targets"]}),
        &[&txt(&root_file), &absent],
        c.hidden,
    )?;
    require(
        !root_file.exists(),
        "restoring an absent file's backup left it",
    )?;
    require(
        link(&root_link)? == (root_inode, PathBuf::from(&root_text)),
        "the root link changed",
    )?;
    let v = preview(&root_sel)?;
    written(
        app,
        main,
        seen,
        "restore",
        json!({"targets": v["targets"]}),
        &[&txt(&root_link)],
        c.hidden,
    )?;
    require(!root_file.exists(), "the original's restore made a file")?;

    cancelled("backup-delete", json!({"backup": absent}), &[&absent])?;
    require(
        ids(&list(&mut note)?).contains(&absent),
        "a cancelled delete removed the backup",
    )?;
    let o = written(
        app,
        main,
        seen,
        "backup-delete",
        json!({"backup": absent}),
        &[&absent],
        c.hidden,
    )?;
    note(&o);
    require(
        !ids(&list(&mut note)?).contains(&absent) && !in_vault(app, &absent)?,
        "the deleted backup is still kept",
    )?;

    require(!answers.is_empty(), "the step saw no answer")?;
    for a in &answers {
        if let Some(v) = values.iter().find(|v| a.contains(v.as_str())) {
            return Err(format!("an answer carries a file's value {v:?}: {a}"));
        }
    }
    let own = app
        .path()
        .app_data_dir()
        .map_err(|e| e.to_string())?
        .join("tools")
        .join("pluxy")
        .join("claude-code");
    let own_files = files(&own);
    require(!own_files.is_empty(), "the tool keeps no data at all")?;
    for (f, data) in own_files {
        let text = String::from_utf8_lossy(&data);
        if let Some(v) = values.iter().find(|v| text.contains(v.as_str())) {
            return Err(format!("{} holds a file's value {v:?}", f.display()));
        }
    }
    Ok(())
}
