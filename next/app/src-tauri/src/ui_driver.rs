use serde_json::Value;
use std::sync::atomic::{AtomicUsize, Ordering};
use tauri::AppHandle;

#[cfg(target_os = "linux")]
#[path = "ui_driver_linux.rs"]
mod platform;
#[cfg(target_os = "macos")]
#[path = "ui_driver_macos.rs"]
mod platform;
#[cfg(windows)]
#[path = "ui_driver_windows.rs"]
mod platform;

#[cfg(not(target_os = "linux"))]
pub(crate) use platform::close_box;
pub(crate) use platform::{
    cancel_focused, clipboard, count, fixture_button, press, secret_hidden, texts, type_text,
};
#[cfg(windows)]
pub(crate) use platform::{post_click, uia_canary};

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Key {
    Access(char),
    Escape,
    Tab,
}

static WAYS: [(&str, AtomicUsize); 6] = [
    ("xtest", AtomicUsize::new(0)),
    ("sendinput", AtomicUsize::new(0)),
    ("posted", AtomicUsize::new(0)),
    ("application", AtomicUsize::new(0)),
    ("window", AtomicUsize::new(0)),
    ("performClick", AtomicUsize::new(0)),
];

static WAITED: AtomicUsize = AtomicUsize::new(0);

const ENABLED_WITHIN: std::time::Duration = std::time::Duration::from_secs(10);

fn until_enabled(
    title: &str,
    c: char,
    enabled: impl Fn() -> Result<Option<bool>, String>,
) -> Result<(), String> {
    let deadline = std::time::Instant::now() + ENABLED_WITHIN;
    let mut waited = false;
    loop {
        match enabled()? {
            Some(true) => break,
            Some(false) if std::time::Instant::now() < deadline => {
                waited = true;
                std::thread::sleep(std::time::Duration::from_millis(50));
            }
            Some(false) => {
                return Err(format!(
                    "the control with access key {c} in {title:?} stayed disabled for {} s",
                    ENABLED_WITHIN.as_secs()
                ))
            }
            None => return Err(format!("no control in {title:?} has the access key {c}")),
        }
    }
    if waited {
        WAITED.fetch_add(1, Ordering::SeqCst);
    }
    Ok(())
}

pub(crate) fn waited() -> usize {
    WAITED.load(Ordering::SeqCst)
}

fn went(way: &str) {
    if let Some((_, n)) = WAYS.iter().find(|(w, _)| *w == way) {
        n.fetch_add(1, Ordering::SeqCst);
    }
}

pub(crate) fn input_counts() -> Value {
    let mut m = serde_json::Map::new();
    for (way, n) in &WAYS {
        m.insert((*way).into(), n.load(Ordering::SeqCst).into());
    }
    m.insert("waited_for_enabled".into(), waited().into());
    m.insert("platform".into(), std::env::consts::OS.into());
    Value::Object(m)
}

pub(crate) fn shown(app: &AppHandle, title: &str) -> bool {
    count(app, title) > 0
}

pub(crate) fn wait_shown(app: &AppHandle, title: &str) -> Result<(), String> {
    super::wait_for(title, || shown(app, title).then_some(()))
}
