use serde::{Deserialize, Serialize};
use std::ffi::OsStr;
use std::fs::File;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

pub const SUPPORTED: bool = cfg!(any(target_os = "linux", target_os = "macos", windows));

pub const LOGS: &str = "journalctl --user -u pluxy.service";

pub const UNSUPPORTED: &str =
    "Keeping pluxy running with the app closed works on Linux, macOS and Windows for now.";

pub const NOTHING_INSTALLED: &str = "Install a version of pluxy first.";

pub struct Ran {
    pub code: Option<i32>,
    pub stdout: Vec<u8>,
    pub stderr: Vec<u8>,
}

#[derive(Debug, PartialEq)]
pub enum Stopped {
    Failed(String),
    TimedOut,
}

impl From<String> for Stopped {
    fn from(message: String) -> Self {
        Stopped::Failed(message)
    }
}

impl From<&str> for Stopped {
    fn from(message: &str) -> Self {
        Stopped::Failed(message.into())
    }
}

pub type Runner =
    Arc<dyn Fn(&File, &Path, &[&OsStr], Duration) -> Result<Ran, Stopped> + Send + Sync>;

const STATUS_LIMIT: Duration = Duration::from_secs(15);
const CHANGE_LIMIT: Duration = Duration::from_secs(90);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Verb {
    Status,
    Install,
    Stop,
    Restart,
    Remove,
}

impl Verb {
    pub fn word(self) -> &'static str {
        match self {
            Verb::Status => "status",
            Verb::Install => "install",
            Verb::Stop => "stop",
            Verb::Restart => "restart",
            Verb::Remove => "remove",
        }
    }

    pub fn limit(self) -> Duration {
        match self {
            Verb::Status => STATUS_LIMIT,
            Verb::Install | Verb::Stop | Verb::Restart | Verb::Remove => CHANGE_LIMIT,
        }
    }
}

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
pub struct Status {
    pub installed: bool,
    #[serde(default)]
    pub config: Option<PathBuf>,
    #[serde(default)]
    pub program: Option<PathBuf>,
    #[serde(default)]
    pub state: String,
    #[serde(default)]
    pub pid: Option<u32>,
    #[serde(default)]
    pub answering: bool,
    #[serde(default)]
    pub logs: Option<String>,
}

impl Status {
    pub fn runs(&self, config: &Path) -> bool {
        self.installed && self.config.as_deref().is_some_and(|c| same_file(c, config))
    }
}

fn same_file(a: &Path, b: &Path) -> bool {
    a == b
        || matches!(
            (std::fs::canonicalize(a), std::fs::canonicalize(b)),
            (Ok(x), Ok(y)) if x == y
        )
}

#[derive(Clone, Debug, PartialEq)]
pub struct Failure {
    pub code: Option<i32>,
    pub message: String,
}

pub fn service_call(
    run: &Runner,
    program: &File,
    name: &Path,
    verb: Verb,
    config: &Path,
) -> Result<Status, Failure> {
    let args = [
        OsStr::new("service"),
        OsStr::new(verb.word()),
        OsStr::new("--config"),
        config.as_os_str(),
        OsStr::new("--json"),
    ];
    let ran = run(program, name, &args, verb.limit()).map_err(|stopped| Failure {
        code: None,
        message: match stopped {
            Stopped::Failed(message) => message,
            Stopped::TimedOut => no_answer(verb),
        },
    })?;
    service_reply(verb, ran)
}

fn no_answer(verb: Verb) -> String {
    let seconds = verb.limit().as_secs();
    let word = verb.word();
    match verb {
        Verb::Status => format!(
            "pluxy service status did not answer within {seconds} seconds, so the app stopped waiting. The service manager may be busy: run pluxy service status in a terminal to see what it is waiting on, then try again."
        ),
        _ => format!(
            "pluxy service {word} did not finish within {seconds} seconds, so the app stopped waiting. It may still be working: run pluxy service status in a terminal to see where it is and where its log is."
        ),
    }
}

pub fn service_reply(verb: Verb, ran: Ran) -> Result<Status, Failure> {
    let status = serde_json::from_slice::<Status>(&ran.stdout).ok();
    match (ran.code, status) {
        (Some(0), Some(s)) => Ok(s),
        (Some(3 | 5), Some(s)) if verb == Verb::Status => Ok(s),
        (code, _) => Err(Failure {
            code,
            message: said(verb, code, &ran.stderr),
        }),
    }
}

const REPAIR_LIMIT: Duration = Duration::from_secs(30);

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
pub struct Repaired {
    #[serde(default)]
    pub listen_from: Option<String>,
}

pub fn repair(
    run: &Runner,
    program: &File,
    name: &Path,
    config: &Path,
) -> Result<Repaired, String> {
    let args = ["repair", "--json", "--config"].map(OsStr::new);
    let ran = run_told(
        run,
        program,
        name,
        &[&args[..], &[config.as_os_str()]].concat(),
    )?;
    serde_json::from_slice(&ran.stdout).map_err(|e| format!("reading what the repair did: {e}"))
}

pub fn point_tools_here(
    run: &Runner,
    program: &File,
    name: &Path,
    config: &Path,
) -> Result<(), String> {
    let args = ["tool", "connect", "--all", "--config"].map(OsStr::new);
    run_told(
        run,
        program,
        name,
        &[&args[..], &[config.as_os_str()]].concat(),
    )
    .map(drop)
}

fn run_told(run: &Runner, program: &File, name: &Path, args: &[&OsStr]) -> Result<Ran, String> {
    let ran = run(program, name, args, REPAIR_LIMIT).map_err(|s| match s {
        Stopped::TimedOut => format!("it took longer than {}s", REPAIR_LIMIT.as_secs()),
        Stopped::Failed(why) => why,
    })?;
    if ran.code == Some(0) {
        return Ok(ran);
    }
    let said = String::from_utf8_lossy(&ran.stderr);
    let said = said.trim().trim_start_matches("pluxy: ");
    Err(if said.is_empty() {
        format!("it ended with {:?}", ran.code)
    } else {
        said.to_string()
    })
}

const UNINSTALL_LIMIT: Duration = Duration::from_secs(300);

#[derive(Clone, Debug, Default, Deserialize, PartialEq)]
pub struct Uninstalled {
    #[serde(default)]
    pub done: Vec<String>,
    #[serde(default)]
    pub failed: Vec<Undone>,
}

#[derive(Clone, Debug, Deserialize, PartialEq)]
pub struct Undone {
    pub what: String,
    pub error: String,
}

pub fn uninstall_call(
    run: &Runner,
    program: &File,
    name: &Path,
    config: &Path,
) -> Result<Uninstalled, Failure> {
    let args = [
        OsStr::new("uninstall"),
        OsStr::new("--yes"),
        OsStr::new("--keep-data"),
        OsStr::new("--config"),
        config.as_os_str(),
        OsStr::new("--json"),
    ];
    let ran = run(program, name, &args, UNINSTALL_LIMIT).map_err(|stopped| Failure {
        code: None,
        message: match stopped {
            Stopped::Failed(message) => message,
            Stopped::TimedOut => format!(
                "pluxy uninstall did not finish within {} seconds, so the app stopped waiting. It may still be working: run pluxy uninstall in a terminal to see where it is.",
                UNINSTALL_LIMIT.as_secs()
            ),
        },
    })?;
    uninstall_reply(ran)
}

pub fn uninstall_reply(ran: Ran) -> Result<Uninstalled, Failure> {
    let report = serde_json::from_slice::<Uninstalled>(&ran.stdout).ok();
    match (ran.code, report) {
        (Some(0), Some(r)) => Ok(r),
        (_, Some(r)) if !r.failed.is_empty() => Ok(r),
        (code, _) => {
            let text = String::from_utf8_lossy(&ran.stderr);
            let text = text.trim();
            let first = text.lines().next().unwrap_or("").trim();
            let first = first.strip_prefix("pluxy: ").unwrap_or(first);
            let message = if let Some(m) = json_error(&ran.stderr) {
                m
            } else if code == Some(2) && text.contains("unknown command") {
                "This version of pluxy cannot take itself off the computer: switch to a newer one first.".into()
            } else if !first.is_empty() {
                first.to_string()
            } else {
                match code {
                    Some(c) => format!("pluxy uninstall ended with exit code {c}"),
                    None => "pluxy uninstall was stopped by a signal".into(),
                }
            };
            Err(Failure { code, message })
        }
    }
}

fn json_error(stderr: &[u8]) -> Option<String> {
    #[derive(Deserialize)]
    struct Said {
        error: Message,
    }
    #[derive(Deserialize)]
    struct Message {
        message: String,
    }
    serde_json::from_slice::<Said>(stderr)
        .ok()
        .map(|s| s.error.message)
}

fn said(verb: Verb, code: Option<i32>, stderr: &[u8]) -> String {
    if let Some(message) = json_error(stderr) {
        return message;
    }
    let text = String::from_utf8_lossy(stderr);
    let text = text.trim();
    if code == Some(2) && text.contains("unknown command") {
        return "This version of pluxy cannot run in the background: switch to a newer one first."
            .into();
    }
    let first = text.lines().next().unwrap_or("").trim();
    let first = first.strip_prefix("pluxy: ").unwrap_or(first);
    if !first.is_empty() {
        return first.to_string();
    }
    match code {
        Some(c) => format!("pluxy service {} ended with exit code {c}", verb.word()),
        None => format!("pluxy service {} was stopped by a signal", verb.word()),
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(tag = "state", rename_all = "snake_case")]
pub enum View {
    Hidden,
    Unavailable { reason: String },
    Taken { config: Option<String>, asked: bool },
    Off,
    On { logs: String },
}

pub fn view_of(status: Result<Status, String>, config: &Path, asked: bool) -> View {
    match status {
        Ok(s) if s.runs(config) => View::On {
            logs: s
                .logs
                .filter(|l| !l.is_empty())
                .unwrap_or_else(|| LOGS.into()),
        },
        Ok(Status {
            installed: true,
            config: other,
            ..
        }) => View::Taken {
            config: other.map(|c| c.display().to_string()),
            asked,
        },
        Ok(_) => View::Off,
        Err(reason) => View::Unavailable { reason },
    }
}

#[cfg(test)]
pub fn runner() -> Runner {
    Arc::new(|_, _, _, _| {
        Ok(Ran {
            code: Some(5),
            stdout: br#"{"installed":false,"unit":"","state":"not-installed","restarts":0,"enabled":false,"starts_at_boot":false,"answering":false}"#.to_vec(),
            stderr: Vec::new(),
        })
    })
}

#[cfg(all(not(test), any(unix, windows)))]
pub fn runner() -> Runner {
    Arc::new(crate::managed::run_core)
}

#[cfg(all(not(test), not(any(unix, windows))))]
pub fn runner() -> Runner {
    Arc::new(|_, _, _, _| Err(UNSUPPORTED.into()))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn ran(code: i32, stdout: &str, stderr: &str) -> Ran {
        Ran {
            code: Some(code),
            stdout: stdout.as_bytes().to_vec(),
            stderr: stderr.as_bytes().to_vec(),
        }
    }

    const RUNNING: &str = r#"{"installed":true,"unit":"/home/a/.config/systemd/user/pluxy.service","program":"/home/a/.local/share/pluxy/cores/versions/0.4.0/pluxy","config":"/home/a/.config/pluxy/core/config.json","state":"active","detail":"running","pid":4321,"since":"2026-11-30T10:00:00.123456789+01:00","restarts":2,"enabled":true,"starts_at_boot":true,"url":"http://127.0.0.1:8400","answering":true,"logs":"journalctl --user -u pluxy.service"}
"#;

    #[test]
    fn what_pluxy_uninstall_prints_is_read_even_when_a_step_failed() {
        let good = r#"{"config":"c","done":["Put back the settings of Claude Code: s restored"],"program":"p"}"#;
        let r = uninstall_reply(ran(0, good, "")).unwrap();
        assert_eq!(r.done, ["Put back the settings of Claude Code: s restored"]);
        assert!(r.failed.is_empty());

        let partial = r#"{"config":"c","done":["a"],"failed":[{"what":"the background service","error":"denied"}]}"#;
        let r = uninstall_reply(ran(1, partial, "")).unwrap();
        assert_eq!(r.done, ["a"]);
        assert_eq!(r.failed[0].what, "the background service");
        assert_eq!(r.failed[0].error, "denied");
    }

    #[test]
    fn a_pluxy_uninstall_that_printed_nothing_usable_is_a_failure_with_its_reason() {
        let said = r#"{"error":{"message":"pluxy could not put back the settings of Codex"}}"#;
        let f = uninstall_reply(ran(1, "", said)).unwrap_err();
        assert_eq!(f.message, "pluxy could not put back the settings of Codex");
        let f = uninstall_reply(ran(2, "", "pluxy: unknown command \"uninstall\"\n")).unwrap_err();
        assert!(f.message.contains("switch to a newer one"), "{}", f.message);
        let f = uninstall_reply(ran(3, "", "")).unwrap_err();
        assert_eq!(f.message, "pluxy uninstall ended with exit code 3");
        let f = uninstall_reply(ran(1, "not json", "pluxy: it broke\n")).unwrap_err();
        assert_eq!(f.message, "it broke");
    }

    #[test]
    fn the_status_object_pluxy_prints_is_read() {
        let s = service_reply(Verb::Status, ran(0, RUNNING, "")).unwrap();
        assert_eq!(
            s,
            Status {
                installed: true,
                config: Some("/home/a/.config/pluxy/core/config.json".into()),
                program: Some("/home/a/.local/share/pluxy/cores/versions/0.4.0/pluxy".into()),
                state: "active".into(),
                pid: Some(4321),
                answering: true,
                logs: Some(LOGS.into()),
            }
        );
        assert!(s.runs(Path::new("/home/a/.config/pluxy/core/config.json")));
        assert!(!s.runs(Path::new("/home/a/.pluxy/config.json")));
        let none = service_reply(
            Verb::Status,
            ran(
                5,
                r#"{"installed":false,"unit":"/u","state":"not-installed","restarts":0,"enabled":false,"starts_at_boot":false,"answering":false}"#,
                r#"{"error":{"code":"not_found","message":"pluxy's background service is not installed"}}"#,
            ),
        )
        .unwrap();
        assert!(!none.installed);
        assert!(!none.runs(Path::new("/u")));
        let down = service_reply(
            Verb::Status,
            ran(
                3,
                &RUNNING.replace("\"answering\":true", "\"answering\":false"),
                "{\"error\":{\"code\":\"failed\",\"message\":\"down\"}}",
            ),
        )
        .unwrap();
        assert!(down.installed && !down.answering);
    }

    #[test]
    fn a_failed_command_says_what_pluxy_said() {
        let refused = service_reply(
            Verb::Install,
            ran(
                1,
                "",
                "{\"error\":{\"code\":\"failed\",\"message\":\"127.0.0.1:8400 is in use by another program\"}}\n",
            ),
        )
        .unwrap_err();
        assert_eq!(
            refused,
            Failure {
                code: Some(1),
                message: "127.0.0.1:8400 is in use by another program".into()
            }
        );
        let down = service_reply(Verb::Install, ran(3, RUNNING, "{\"error\":{\"code\":\"failed\",\"message\":\"pluxy's service is failed: core stopped\"}}")).unwrap_err();
        assert_eq!(down.message, "pluxy's service is failed: core stopped");
        let not_installed = service_reply(Verb::Stop, ran(5, "", "{\"error\":{\"code\":\"not_found\",\"message\":\"pluxy's background service is not installed (pluxy service install sets it up)\"}}")).unwrap_err();
        assert_eq!(not_installed.code, Some(5));
        let old = service_reply(
            Verb::Status,
            ran(
                2,
                "",
                "pluxy: unknown command \"service\"\nusage: pluxy [command]\n  serve ...\n",
            ),
        )
        .unwrap_err();
        assert_eq!(
            old.message,
            "This version of pluxy cannot run in the background: switch to a newer one first."
        );
        assert_eq!(
            service_reply(Verb::Remove, ran(1, "", "pluxy: something broke\nmore\n"))
                .unwrap_err()
                .message,
            "something broke"
        );
        assert_eq!(
            service_reply(Verb::Restart, ran(7, "", ""))
                .unwrap_err()
                .message,
            "pluxy service restart ended with exit code 7"
        );
        assert_eq!(
            service_reply(Verb::Install, ran(0, "not json", ""))
                .unwrap_err()
                .message,
            "pluxy service install ended with exit code 0"
        );
    }

    fn stalled(asked: &Arc<std::sync::Mutex<Vec<(String, Duration)>>>) -> Runner {
        let asked = Arc::clone(asked);
        Arc::new(move |_, _, args, limit| {
            asked
                .lock()
                .unwrap()
                .push((args[1].to_string_lossy().into_owned(), limit));
            Err(Stopped::TimedOut)
        })
    }

    #[test]
    fn a_call_that_runs_past_its_limit_says_so_and_how_to_look() {
        let program = File::open(std::env::current_exe().unwrap()).unwrap();
        let config = Path::new("/home/a/.config/pluxy/core/config.json");
        let asked = Arc::default();
        let run = stalled(&asked);
        let call =
            |verb| service_call(&run, &program, Path::new("pluxy"), verb, config).unwrap_err();

        assert_eq!(
            call(Verb::Status),
            Failure {
                code: None,
                message: "pluxy service status did not answer within 15 seconds, so the app stopped waiting. The service manager may be busy: run pluxy service status in a terminal to see what it is waiting on, then try again.".into()
            }
        );
        assert_eq!(
            call(Verb::Restart).message,
            "pluxy service restart did not finish within 90 seconds, so the app stopped waiting. It may still be working: run pluxy service status in a terminal to see where it is and where its log is."
        );
        for verb in [Verb::Install, Verb::Stop, Verb::Remove] {
            let message = call(verb).message;
            assert!(
                message.starts_with(&format!(
                    "pluxy service {} did not finish within 90 seconds, so the app stopped waiting.",
                    verb.word()
                )),
                "{message}"
            );
        }
        let second = |s| Duration::from_secs(s);
        assert_eq!(
            *asked.lock().unwrap(),
            [
                ("status".to_string(), second(15)),
                ("restart".to_string(), second(90)),
                ("install".to_string(), second(90)),
                ("stop".to_string(), second(90)),
                ("remove".to_string(), second(90)),
            ]
        );
    }

    #[test]
    fn a_runner_that_could_not_start_says_why_without_the_limit_text() {
        let program = File::open(std::env::current_exe().unwrap()).unwrap();
        let run: Runner = Arc::new(|_, _, _, _| Err("starting pluxy: no such file".into()));
        let failure = service_call(
            &run,
            &program,
            Path::new("pluxy"),
            Verb::Status,
            Path::new("/c.json"),
        )
        .unwrap_err();
        assert_eq!(
            failure,
            Failure {
                code: None,
                message: "starting pluxy: no such file".into()
            }
        );
    }

    #[test]
    fn the_row_follows_what_the_service_says_about_the_apps_config() {
        let ours = Path::new("/home/a/.config/pluxy/core/config.json");
        let running = service_reply(Verb::Status, ran(0, RUNNING, "")).unwrap();
        assert_eq!(
            view_of(Ok(running.clone()), ours, false),
            View::On { logs: LOGS.into() }
        );
        let elsewhere = view_of(Ok(running), Path::new("/home/a/.pluxy/config.json"), true);
        assert_eq!(
            elsewhere,
            View::Taken {
                config: Some("/home/a/.config/pluxy/core/config.json".into()),
                asked: true
            }
        );
        assert_eq!(
            serde_json::to_value(&elsewhere).unwrap(),
            serde_json::json!({"state": "taken", "config": "/home/a/.config/pluxy/core/config.json", "asked": true})
        );
        assert_eq!(view_of(Ok(Status::default()), ours, true), View::Off);
        assert_eq!(
            view_of(Err("no service manager".into()), ours, false),
            View::Unavailable {
                reason: "no service manager".into()
            }
        );
        assert_eq!(
            serde_json::to_value(View::On { logs: LOGS.into() }).unwrap(),
            serde_json::json!({"state": "on", "logs": "journalctl --user -u pluxy.service"})
        );
        assert_eq!(
            serde_json::to_value(View::Hidden).unwrap(),
            serde_json::json!({"state": "hidden"})
        );
    }

    #[test]
    fn the_row_takes_the_log_location_from_status_or_falls_back_when_absent() {
        let windows_json = r#"{"installed":true,"unit":"pluxy-S-1-5-21","program":"C:\\Users\\a\\AppData\\Local\\pluxy\\cores\\versions\\0.4.0\\pluxy.exe","config":"C:\\Users\\a\\AppData\\Local\\pluxy\\core\\config.json","state":"active","detail":"running","pid":4321,"restarts":0,"enabled":true,"starts_at_boot":false,"url":"http://127.0.0.1:8400","answering":true,"logs":"C:\\Users\\a\\AppData\\Local\\pluxy\\logs\\service.log"}"#;
        let win_status = service_reply(Verb::Status, ran(0, windows_json, "")).unwrap();
        let win_cfg = Path::new(r"C:\Users\a\AppData\Local\pluxy\core\config.json");
        let win_view = view_of(Ok(win_status), win_cfg, false);
        assert_eq!(
            win_view,
            View::On {
                logs: r"C:\Users\a\AppData\Local\pluxy\logs\service.log".into()
            }
        );
        assert_eq!(
            serde_json::to_value(win_view).unwrap(),
            serde_json::json!({"state": "on", "logs": r"C:\Users\a\AppData\Local\pluxy\logs\service.log"})
        );

        let without_logs = r#"{"installed":true,"config":"/home/a/.config/pluxy/core/config.json","state":"active","answering":true}"#;
        let older = service_reply(Verb::Status, ran(0, without_logs, "")).unwrap();
        assert_eq!(older.logs, None);
        assert_eq!(
            view_of(
                Ok(older),
                Path::new("/home/a/.config/pluxy/core/config.json"),
                false
            ),
            View::On { logs: LOGS.into() }
        );

        let empty_logs = r#"{"installed":true,"config":"/home/a/.config/pluxy/core/config.json","state":"active","answering":true,"logs":""}"#;
        let empty = service_reply(Verb::Status, ran(0, empty_logs, "")).unwrap();
        assert_eq!(
            view_of(
                Ok(empty),
                Path::new("/home/a/.config/pluxy/core/config.json"),
                false
            ),
            View::On { logs: LOGS.into() }
        );
    }

    #[test]
    fn linux_macos_and_windows_are_supported() {
        assert_eq!(
            SUPPORTED,
            cfg!(any(target_os = "linux", target_os = "macos", windows))
        );
        assert!(UNSUPPORTED.contains("Linux"));
        assert!(UNSUPPORTED.contains("macOS"));
        assert!(UNSUPPORTED.contains("Windows"));
    }
}
