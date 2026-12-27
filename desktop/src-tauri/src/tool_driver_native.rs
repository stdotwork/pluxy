use super::admission::{press, require, settle, start};
use super::routing::call;
use super::transactions::{read, unasked};
use super::vault::dialog_with;
use super::wait_for;
use serde_json::{json, Value};
use std::cell::RefCell;
use std::os::unix::fs::PermissionsExt;
use std::path::Path;
use std::time::Duration;
use tauri::{AppHandle, Webview};

pub(super) const ARMED: Duration = Duration::from_millis(1300);
const SPACED: Duration = Duration::from_millis(1100);

pub(super) enum Timing {
    Immediate,
    Armed,
    Spaced,
}

pub(super) enum Answer {
    Confirm,
    Cancel,
}

pub(super) struct Tool<'a> {
    pub app: &'a AppHandle,
    pub main: &'a Webview,
    pub hidden: &'a [&'a str],
    package: &'a str,
    timing: Timing,
    seen: RefCell<Vec<String>>,
}

impl<'a> Tool<'a> {
    pub(super) fn new(
        app: &'a AppHandle,
        main: &'a Webview,
        package: &'a str,
        timing: Timing,
        hidden: &'a [&'a str],
    ) -> Self {
        Self {
            app,
            main,
            package,
            timing,
            hidden,
            seen: RefCell::default(),
        }
    }

    pub(super) fn record(&self, s: impl Into<String>) {
        self.seen.borrow_mut().push(s.into());
    }

    pub(super) fn contains(&self, value: &str) -> bool {
        self.seen.borrow().iter().any(|t| t.contains(value))
    }

    pub(super) fn audit(&self) -> Result<(), String> {
        require(!self.seen.borrow().is_empty(), "the check saw no answer")?;
        require(
            !self.hidden.iter().any(|h| self.contains(h)),
            "the key or the login canary reached the window or a confirmation",
        )
    }

    fn read_reply(&self, op: &str, input: &Value) -> Result<(Value, bool), String> {
        let (r, asked) = unasked(|| call(self.main, self.package, op, input.clone()));
        let r = r?;
        self.record(r.to_string());
        Ok((r, asked))
    }

    pub(super) fn read_op(&self, op: &str, input: Value) -> Result<Value, String> {
        let (r, asked) = self.read_reply(op, &input)?;
        require(!asked, format!("{op} asked a native confirmation"))?;
        require(r["ok"] == true, format!("{op} {input}: {r}"))?;
        Ok(r["value"].clone())
    }

    pub(super) fn read_refused(&self, op: &str, input: Value, says: &str) -> Result<(), String> {
        let (r, asked) = self.read_reply(op, &input)?;
        require(!asked, format!("{op} {input} asked a native confirmation"))?;
        require(
            r["ok"] == false && r["error"].as_str().is_some_and(|e| e.contains(says)),
            format!("{op} {input} should be refused with {says:?}: {r}"),
        )
    }

    fn prompt(&self, cmd: &str, args: Value, needles: &[&str]) -> Result<(String, String), String> {
        if matches!(self.timing, Timing::Spaced) {
            std::thread::sleep(SPACED);
        }
        let slot = start(self.main, cmd, args)?;
        let text = dialog_with(self.app, needles)?;
        self.record(text.clone());
        Ok((slot, text))
    }

    fn respond(&self, answer: Answer) -> Result<(), String> {
        match answer {
            Answer::Cancel => press("alt+c"),
            Answer::Confirm => {
                if !matches!(self.timing, Timing::Immediate) {
                    std::thread::sleep(ARMED);
                }
                press("alt+o")
            }
        }
    }

    pub(super) fn launch(
        &self,
        recipe: &Value,
        extra: Value,
        needles: &[&str],
        answer: Answer,
    ) -> Result<Value, String> {
        let mut launch = recipe.clone();
        for (k, v) in extra.as_object().into_iter().flatten() {
            launch[k] = v.clone();
        }
        let (slot, _) = self.prompt("launcher_launch", json!({"launch": launch}), needles)?;
        self.respond(answer)?;
        let r = settle(self.main, &slot)?;
        self.record(r.to_string());
        Ok(r)
    }

    pub(super) fn answered(
        &self,
        op: &str,
        input: Value,
        needles: &[&str],
        answer: Answer,
    ) -> Result<Value, String> {
        let what = format!("{} {op}", self.package);
        let mut all = vec![what.as_str()];
        all.extend_from_slice(needles);
        let (slot, text) = self.prompt(
            "program_call",
            json!({"package": self.package, "op": op, "input": input}),
            &all,
        )?;
        if matches!(answer, Answer::Confirm) && self.hidden.iter().any(|h| text.contains(h)) {
            press("alt+c")?;
            return Err(format!("the {op} confirmation shows a value it must not"));
        }
        self.respond(answer)?;
        std::thread::sleep(Duration::from_millis(500));
        let (r, asked) = unasked(|| settle(self.main, &slot));
        let r = r?;
        self.record(r.to_string());
        require(!asked, format!("{op} asked a second native confirmation"))?;
        Ok(r)
    }

    pub(super) fn written(
        &self,
        op: &str,
        input: Value,
        needles: &[&str],
    ) -> Result<Value, String> {
        let r = self.answered(op, input, needles, Answer::Confirm)?;
        require(r["ok"] == true, format!("{op}: {r}"))?;
        Ok(r["value"].clone())
    }
}

pub(super) fn read_json(path: &Path) -> Result<Value, String> {
    serde_json::from_slice(&std::fs::read(path).map_err(|e| e.to_string())?)
        .map_err(|e| e.to_string())
}

pub(super) fn stand_in(
    records: &Path,
    name: &str,
) -> Result<(Vec<String>, String, String), String> {
    wait_for(&format!("the {name} stand-in's record"), || {
        records.join(format!("{name}.done")).exists().then_some(())
    })?;
    let r = |x: &str| read(&records.join(format!("{name}.{x}"))).unwrap_or_default();
    let argv = r("argv").lines().map(String::from).collect();
    Ok((argv, r("cwd").trim_end().to_string(), r("env")))
}

pub(super) fn take_stand_in(
    records: &Path,
    name: &str,
) -> Result<(Vec<String>, String, String), String> {
    let out = stand_in(records, name)?;
    for x in ["argv", "cwd", "env", "done"] {
        let _ = std::fs::remove_file(records.join(format!("{name}.{x}")));
    }
    Ok(out)
}

pub(super) fn records_empty(records: &Path) -> Result<bool, String> {
    Ok(std::fs::read_dir(records)
        .map_err(|e| e.to_string())?
        .next()
        .is_none())
}

pub(super) fn clear_records(records: &Path) -> Result<(), String> {
    for e in std::fs::read_dir(records).map_err(|e| e.to_string())? {
        std::fs::remove_file(e.map_err(|e| e.to_string())?.path()).map_err(|e| e.to_string())?;
    }
    Ok(())
}

pub(super) fn place(from: &Path, to: &Path) -> Result<(), String> {
    std::fs::create_dir_all(to.parent().ok_or("no folder")?).map_err(|e| e.to_string())?;
    std::fs::copy(from, to)
        .map(|_| ())
        .map_err(|e| e.to_string())
}

pub(super) fn set_mode(path: &Path, mode: u32) -> Result<(), String> {
    std::fs::set_permissions(path, std::fs::Permissions::from_mode(mode)).map_err(|e| e.to_string())
}

pub(super) fn mode(p: &Path) -> u32 {
    std::fs::metadata(p)
        .map(|m| m.permissions().mode() & 0o777)
        .unwrap_or(0)
}

pub(super) fn edit(p: &Path, from: &str, to: &str) -> Result<(), String> {
    let now = read(p).ok_or_else(|| format!("{} cannot be read", p.display()))?;
    require(now.contains(from), format!("{} has no {from}", p.display()))?;
    std::fs::write(p, now.replacen(from, to, 1)).map_err(|e| e.to_string())
}
