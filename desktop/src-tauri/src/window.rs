use crate::managed::write_private;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use tauri::{AppHandle, Window};

pub const DEFAULT_SIZE: (f64, f64) = (1100.0, 760.0);
pub const MIN_SIZE: (f64, f64) = (640.0, 480.0);

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum Close {
    Ask,
    Exit,
    #[default]
    MinimizeToTray,
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
pub struct Geometry {
    pub width: f64,
    pub height: f64,
    pub x: i32,
    pub y: i32,
}

pub type Rgb = [u8; 3];

const DARK_PAGE: Rgb = [5, 5, 6];
const LIGHT_PAGE: Rgb = [252, 252, 252];

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Backdrop {
    pub dark: bool,
    pub follows_system: bool,
    pub page: Rgb,
}

pub fn first_colour(kept: Option<Backdrop>, system_dark: bool) -> Rgb {
    match kept {
        Some(b) if !b.follows_system || b.dark == system_dark => b.page,
        _ if system_dark => DARK_PAGE,
        _ => LIGHT_PAGE,
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Preferences {
    pub close_behavior: Close,
    pub geometry: Option<Geometry>,
    pub maximized: bool,
    pub backdrop: Option<Backdrop>,
    pub notifications: bool,
    pub ask_without_tray: bool,
}

impl Default for Preferences {
    fn default() -> Preferences {
        Preferences {
            close_behavior: Close::default(),
            geometry: None,
            maximized: false,
            backdrop: None,
            notifications: true,
            ask_without_tray: true,
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Closing {
    Quit,
    ToTray,
    Ask,
    AskWithoutTray,
    KeepOpen,
}

pub fn closing(prefs: &Preferences, tray: bool, managed: bool) -> Closing {
    match (tray, prefs.close_behavior) {
        (false, _) if managed && prefs.ask_without_tray => Closing::AskWithoutTray,
        (false, _) | (true, Close::Exit) => Closing::Quit,
        (true, Close::MinimizeToTray) => Closing::ToTray,
        (true, Close::Ask) => Closing::Ask,
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "kebab-case")]
pub enum Prompt {
    Ask,
    NoTray,
}

pub fn unanswered(asked: Closing) -> Closing {
    match asked {
        Closing::Ask => Closing::ToTray,
        _ => Closing::KeepOpen,
    }
}

pub fn check(
    kind: Prompt,
    action: Close,
    tray: impl FnOnce() -> Result<(), String>,
) -> Result<(), String> {
    match (kind, action) {
        (_, Close::Ask) => Err("choose Quit or Keep in the tray".into()),
        (Prompt::NoTray, Close::MinimizeToTray) => {
            Err("with no tray, the window either stays open or closes and stops pluxy".into())
        }
        (Prompt::Ask, Close::MinimizeToTray) => tray().map_err(|e| {
            format!("The system tray is unavailable ({e}); keep the window open or exit the app")
        }),
        (_, Close::Exit) => Ok(()),
    }
}

pub fn remember(prefs: &mut Preferences, kind: Prompt, action: Close) {
    match kind {
        Prompt::Ask => prefs.close_behavior = action,
        Prompt::NoTray => prefs.ask_without_tray = false,
    }
}

pub struct Store {
    file: PathBuf,
    pub prefs: Preferences,
}

impl Store {
    pub fn open(file: PathBuf) -> Store {
        let prefs = match fs::read(&file) {
            Ok(bytes) => serde_json::from_slice(&bytes).unwrap_or_else(|e| {
                keep_aside(&file, &e.to_string());
                Preferences::default()
            }),
            Err(e) => {
                if e.kind() != std::io::ErrorKind::NotFound {
                    eprintln!("pluxy-app: cannot read {}: {e}", file.display());
                }
                Preferences::default()
            }
        };
        Store { file, prefs }
    }

    pub fn note(&mut self, measured: Option<Measurement>) {
        if let Some(m) = measured {
            self.prefs.maximized = m.maximized;
            if let Some(g) = m.geometry {
                self.prefs.geometry = Some(g);
            }
        }
    }

    pub fn save(&self) -> Result<(), String> {
        if let Some(dir) = self.file.parent() {
            fs::create_dir_all(dir).map_err(|e| format!("saving window preferences: {e}"))?;
        }
        let bytes = serde_json::to_vec_pretty(&self.prefs).expect("window preferences are JSON");
        write_private(&self.file, &bytes).map_err(|e| format!("saving window preferences: {e}"))
    }
}

#[cfg(target_os = "linux")]
fn page_size(w: &Window) -> Option<(f64, f64)> {
    use gtk::prelude::GtkWindowExt;
    if !gtk::is_initialized_main_thread() {
        return None;
    }
    let (width, height) = w.gtk_window().ok()?.size();
    Some((f64::from(width), f64::from(height)))
}

#[cfg(not(target_os = "linux"))]
fn page_size(w: &Window) -> Option<(f64, f64)> {
    let size = w
        .inner_size()
        .ok()?
        .to_logical::<f64>(w.scale_factor().ok()?);
    Some((size.width.round(), size.height.round()))
}

pub struct Measurement {
    maximized: bool,
    geometry: Option<Geometry>,
}

pub fn measure(w: &Window) -> Option<Measurement> {
    if !w.is_visible().unwrap_or(false) || w.is_minimized().unwrap_or(true) {
        return None;
    }
    Some(Measurement {
        maximized: w.is_maximized().unwrap_or(false),
        geometry: current(w),
    })
}

fn current(w: &Window) -> Option<Geometry> {
    let normal = w.is_visible().unwrap_or(false)
        && !w.is_minimized().unwrap_or(true)
        && !w.is_maximized().unwrap_or(true)
        && !w.is_fullscreen().unwrap_or(true);
    if !normal {
        return None;
    }
    let (width, height) = page_size(w)?;
    let place = w.outer_position().ok()?;
    (width >= MIN_SIZE.0 && height >= MIN_SIZE.1).then_some(Geometry {
        width,
        height,
        x: place.x,
        y: place.y,
    })
}

fn keep_aside(file: &Path, why: &str) {
    let aside = file.with_file_name(format!(
        "window.damaged-{}.json",
        crate::managed::random_key()
    ));
    match fs::rename(file, &aside) {
        Ok(()) => eprintln!(
            "pluxy-app: damaged window preferences kept at {}: {why}",
            aside.display()
        ),
        Err(e) => eprintln!(
            "pluxy-app: damaged window preferences: {why}; keeping the file in place: {e}"
        ),
    }
}

#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Area {
    pub x: i32,
    pub y: i32,
    pub width: u32,
    pub height: u32,
    pub scale: f64,
}

pub fn fit(g: Geometry, area: Option<Area>) -> (f64, f64, Option<(i32, i32)>) {
    let width = g.width.max(MIN_SIZE.0);
    let height = g.height.max(MIN_SIZE.1);
    let Some(a) = area.filter(|a| a.scale.is_finite() && a.scale > 0.0) else {
        return (width, height, None);
    };
    let width = width.min((f64::from(a.width) / a.scale).floor().max(MIN_SIZE.0));
    let height = height.min((f64::from(a.height) / a.scale).floor().max(MIN_SIZE.1));
    let clamp = |at: i32, origin: i32, room: u32, length: f64| {
        let min = i64::from(origin);
        let max = (min + i64::from(room) - (length * a.scale).round() as i64).max(min);
        i64::from(at).clamp(min, max) as i32
    };
    let x = clamp(g.x, a.x, a.width, width);
    let y = clamp(g.y, a.y, a.height, height);
    (width, height, Some((x, y)))
}

pub fn opening(app: &AppHandle, saved: Option<Geometry>) -> (f64, f64, Option<(f64, f64)>) {
    let Some(g) = saved else {
        return (DEFAULT_SIZE.0, DEFAULT_SIZE.1, None);
    };
    let monitor = app
        .monitor_from_point(f64::from(g.x), f64::from(g.y))
        .ok()
        .flatten()
        .or_else(|| app.primary_monitor().ok().flatten());
    let area = monitor.map(|m| {
        let w = m.work_area();
        Area {
            x: w.position.x,
            y: w.position.y,
            width: w.size.width,
            height: w.size.height,
            scale: m.scale_factor(),
        }
    });
    let (width, height, place) = fit(g, area);
    let scale = area.map_or(1.0, |a| a.scale);
    (
        width,
        height,
        place.map(|(x, y)| (f64::from(x) / scale, f64::from(y) / scale)),
    )
}

#[cfg(target_os = "linux")]
pub fn tray_host() -> Result<(), String> {
    use gtk::gio::{self, DBusCallFlags};
    use gtk::glib::{ToVariant, Variant};
    let bus = gio::bus_get_sync(gio::BusType::Session, gio::Cancellable::NONE)
        .map_err(|e| e.to_string())?;
    let owner = bus
        .call_sync(
            Some("org.freedesktop.DBus"),
            "/org/freedesktop/DBus",
            "org.freedesktop.DBus",
            "NameHasOwner",
            Some(&("org.kde.StatusNotifierWatcher",).to_variant()),
            None,
            DBusCallFlags::NO_AUTO_START,
            500,
            gio::Cancellable::NONE,
        )
        .map_err(|e| e.to_string())?;
    if owner.get::<(bool,)>() != Some((true,)) {
        return Err("no StatusNotifierWatcher owns the session bus name".into());
    }
    let host = bus
        .call_sync(
            Some("org.kde.StatusNotifierWatcher"),
            "/StatusNotifierWatcher",
            "org.freedesktop.DBus.Properties",
            "Get",
            Some(
                &(
                    "org.kde.StatusNotifierWatcher",
                    "IsStatusNotifierHostRegistered",
                )
                    .to_variant(),
            ),
            None,
            DBusCallFlags::NO_AUTO_START,
            500,
            gio::Cancellable::NONE,
        )
        .map_err(|e| e.to_string())?;
    if host.get::<(Variant,)>().and_then(|(v,)| v.get::<bool>()) != Some(true) {
        return Err("StatusNotifierWatcher has no registered host".into());
    }
    Ok(())
}

#[cfg(not(target_os = "linux"))]
pub fn tray_host() -> Result<(), String> {
    Ok(())
}

#[derive(Serialize)]
pub struct View {
    pub close_behavior: Close,
    pub tray: bool,
    pub ask_without_tray: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub notifications: Option<bool>,
}

#[cfg(test)]
mod tests {
    use super::*;

    fn temp() -> PathBuf {
        let dir =
            std::env::temp_dir().join(format!("pluxy-window-{}", crate::managed::random_key()));
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn choices_use_the_old_apps_names_and_default_to_keep_in_the_tray() {
        assert_eq!(Preferences::default().close_behavior, Close::MinimizeToTray);
        assert_eq!(
            serde_json::from_str::<Preferences>("{}").unwrap(),
            Preferences::default()
        );
        for (c, name) in [
            (Close::Ask, "ask"),
            (Close::Exit, "exit"),
            (Close::MinimizeToTray, "minimize-to-tray"),
        ] {
            assert_eq!(serde_json::to_value(c).unwrap(), serde_json::json!(name));
        }
    }

    #[test]
    fn a_window_opens_in_the_colour_its_page_will_have() {
        let kept = |dark, follows_system| {
            Some(Backdrop {
                dark,
                follows_system,
                page: [1, 2, 3],
            })
        };
        assert_eq!(first_colour(None, true), DARK_PAGE);
        assert_eq!(first_colour(None, false), LIGHT_PAGE);
        assert_eq!(first_colour(kept(true, false), false), [1, 2, 3]);
        assert_eq!(first_colour(kept(true, true), true), [1, 2, 3]);
        assert_eq!(first_colour(kept(true, true), false), LIGHT_PAGE);
    }

    #[test]
    fn saved_preferences_are_private_and_read_back() {
        let dir = temp();
        let mut s = Store::open(dir.join("config").join("window.json"));
        assert_eq!(s.prefs, Preferences::default());
        s.prefs = Preferences {
            close_behavior: Close::Ask,
            geometry: Some(Geometry {
                width: 900.0,
                height: 640.0,
                x: -1200,
                y: 90,
            }),
            maximized: true,
            backdrop: Some(Backdrop {
                dark: true,
                follows_system: false,
                page: [1, 2, 3],
            }),
            notifications: false,
            ask_without_tray: false,
        };
        s.save().unwrap();
        assert_eq!(Store::open(s.file.clone()).prefs, s.prefs);
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(&s.file).unwrap().permissions().mode() & 0o777;
            assert_eq!(mode, 0o600);
        }
        fs::write(
            &s.file,
            br#"{"close_behavior":"exit","share":true,"later":1}"#,
        )
        .unwrap();
        let p = Store::open(s.file.clone()).prefs;
        assert_eq!(
            (p.close_behavior, p.geometry, p.ask_without_tray),
            (Close::Exit, None, true)
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn window_measurements_keep_later_choices_and_the_last_normal_bounds() {
        let dir = temp();
        let file = dir.join("window.json");
        let mut store = Store::open(file.clone());
        let bounds = Some(g(900., 600., 30, 20));
        let moved = Measurement {
            maximized: false,
            geometry: bounds,
        };
        store.prefs.notifications = false;
        store.prefs.close_behavior = Close::Exit;
        store.note(Some(moved));
        store.note(Some(Measurement {
            maximized: true,
            geometry: None,
        }));
        store.note(None);
        store.save().unwrap();
        assert_eq!(
            Store::open(file).prefs,
            Preferences {
                notifications: false,
                close_behavior: Close::Exit,
                geometry: bounds,
                maximized: true,
                ..Preferences::default()
            }
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn closing_with_no_tray_asks_only_when_it_would_stop_the_apps_own_pluxy() {
        let prefs = |close_behavior, ask_without_tray| Preferences {
            close_behavior,
            ask_without_tray,
            ..Preferences::default()
        };
        for managed in [true, false] {
            for (choice, want) in [
                (Close::MinimizeToTray, Closing::ToTray),
                (Close::Exit, Closing::Quit),
                (Close::Ask, Closing::Ask),
            ] {
                for ask in [true, false] {
                    assert_eq!(closing(&prefs(choice, ask), true, managed), want);
                }
            }
        }
        for choice in [Close::MinimizeToTray, Close::Exit, Close::Ask] {
            assert_eq!(
                closing(&prefs(choice, true), false, true),
                Closing::AskWithoutTray,
                "{choice:?}"
            );
            assert_eq!(closing(&prefs(choice, false), false, true), Closing::Quit);
            assert_eq!(closing(&prefs(choice, true), false, false), Closing::Quit);
        }
        assert_eq!(
            closing(&Preferences::default(), false, true),
            Closing::AskWithoutTray
        );
    }

    #[test]
    fn a_close_prompt_with_no_answer_keeps_the_window_unless_a_tray_holds_the_app() {
        assert_eq!(unanswered(Closing::AskWithoutTray), Closing::KeepOpen);
        assert_eq!(unanswered(Closing::Ask), Closing::ToTray);
    }

    #[test]
    fn dont_ask_again_without_a_tray_keeps_the_close_choice() {
        for choice in [Close::MinimizeToTray, Close::Ask, Close::Exit] {
            let mut p = Preferences {
                close_behavior: choice,
                ..Preferences::default()
            };
            remember(&mut p, Prompt::NoTray, Close::Exit);
            assert_eq!((p.close_behavior, p.ask_without_tray), (choice, false));
            assert_eq!(closing(&p, false, true), Closing::Quit);
            assert_eq!(
                closing(&p, true, true),
                closing(
                    &Preferences {
                        close_behavior: choice,
                        ..Preferences::default()
                    },
                    true,
                    true
                )
            );
        }
        let mut p = Preferences::default();
        remember(&mut p, Prompt::Ask, Close::Exit);
        assert_eq!((p.close_behavior, p.ask_without_tray), (Close::Exit, true));
    }

    #[test]
    fn a_no_tray_answer_is_kept_as_no_tray_even_when_a_tray_shows_by_then() {
        let tray_now = || Ok(());
        for choice in [Close::MinimizeToTray, Close::Ask, Close::Exit] {
            let mut p = Preferences {
                close_behavior: choice,
                ..Preferences::default()
            };
            assert_eq!(check(Prompt::NoTray, Close::Exit, tray_now), Ok(()));
            remember(&mut p, Prompt::NoTray, Close::Exit);
            assert_eq!(
                (p.close_behavior, p.ask_without_tray),
                (choice, false),
                "{choice:?}"
            );
            assert_eq!(
                closing(&p, true, true),
                closing(
                    &Preferences {
                        close_behavior: choice,
                        ..Preferences::default()
                    },
                    true,
                    true
                )
            );
        }
        assert!(check(Prompt::NoTray, Close::MinimizeToTray, tray_now).is_err());
        assert_eq!(check(Prompt::Ask, Close::MinimizeToTray, tray_now), Ok(()));
        let none = check(Prompt::Ask, Close::MinimizeToTray, || Err("no host".into()));
        assert!(none.is_err_and(|e| e.contains("no host")));
        assert!(check(Prompt::Ask, Close::Ask, tray_now).is_err());
        assert_eq!(
            serde_json::from_str::<Prompt>(r#""no-tray""#).unwrap(),
            Prompt::NoTray
        );
        assert_eq!(
            serde_json::from_str::<Prompt>(r#""ask""#).unwrap(),
            Prompt::Ask
        );
    }

    #[test]
    fn a_damaged_file_is_kept_aside_and_the_defaults_used() {
        let dir = temp();
        let file = dir.join("window.json");
        fs::write(&file, br#"{"close_behavior":"hide"}"#).unwrap();
        assert_eq!(Store::open(file.clone()).prefs, Preferences::default());
        assert!(!file.exists());
        let aside: Vec<_> = fs::read_dir(&dir).unwrap().flatten().collect();
        assert_eq!(aside.len(), 1);
        assert_eq!(
            fs::read(aside[0].path()).unwrap(),
            br#"{"close_behavior":"hide"}"#
        );
        fs::remove_dir_all(dir).unwrap();
    }

    const SCREEN: Area = Area {
        x: 0,
        y: 0,
        width: 1280,
        height: 800,
        scale: 1.0,
    };

    fn g(width: f64, height: f64, x: i32, y: i32) -> Geometry {
        Geometry {
            width,
            height,
            x,
            y,
        }
    }

    #[test]
    fn a_window_that_fits_opens_where_it_was() {
        assert_eq!(
            fit(g(900.0, 640.0, 130, 90), Some(SCREEN)),
            (900.0, 640.0, Some((130, 90)))
        );
    }

    #[test]
    fn a_window_off_its_monitor_is_moved_onto_it_and_shrunk_to_fit() {
        assert_eq!(
            fit(g(900.0, 640.0, 1000, 700), Some(SCREEN)),
            (900.0, 640.0, Some((380, 160)))
        );
        assert_eq!(
            fit(g(3000.0, 2000.0, -50, -50), Some(SCREEN)),
            (1280.0, 800.0, Some((0, 0)))
        );
        let left = Area {
            x: -2560,
            y: 0,
            width: 2560,
            height: 1600,
            scale: 2.0,
        };
        assert_eq!(
            fit(g(1000.0, 700.0, -100, 0), Some(left)),
            (1000.0, 700.0, Some((-2000, 0)))
        );
    }

    #[test]
    fn never_smaller_than_the_minimum() {
        assert_eq!(fit(g(100.0, 100.0, 5, 5), None), (640.0, 480.0, None));
        let tiny = Area {
            width: 500,
            height: 400,
            ..SCREEN
        };
        assert_eq!(
            fit(g(900.0, 640.0, 10, 10), Some(tiny)),
            (640.0, 480.0, Some((0, 0)))
        );
    }
}
