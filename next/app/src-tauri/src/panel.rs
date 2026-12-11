#[derive(Clone, Copy, PartialEq, Eq, Debug, Default, serde::Serialize)]
#[serde(rename_all = "lowercase")]
pub(crate) enum Panel {
    #[default]
    Dark,
    Light,
}

#[cfg(windows)]
pub(crate) fn watch(on_change: impl Fn(Panel) + Send + 'static) -> Panel {
    windows::watch(on_change)
}

#[cfg(target_os = "linux")]
pub(crate) fn watch(on_change: impl Fn(Panel) + 'static) -> Panel {
    linux::watch(on_change)
}

#[cfg(not(any(windows, target_os = "linux")))]
pub(crate) fn watch(_on_change: impl Fn(Panel) + 'static) -> Panel {
    Panel::Light
}

#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
fn from_color_scheme(scheme: u32) -> Panel {
    if scheme == 2 {
        Panel::Light
    } else {
        Panel::Dark
    }
}

#[cfg(windows)]
mod windows {
    use super::Panel;
    use crate::wide::str as wide;
    use std::ptr::null_mut;
    use windows_sys::Win32::Foundation::{ERROR_SUCCESS, FALSE};
    use windows_sys::Win32::System::Registry::{
        RegCloseKey, RegGetValueW, RegNotifyChangeKeyValue, RegOpenKeyExW, HKEY, HKEY_CURRENT_USER,
        KEY_NOTIFY, REG_NOTIFY_CHANGE_LAST_SET, RRF_RT_REG_DWORD,
    };

    const PERSONALIZE: &str = r"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize";

    pub(super) fn current() -> Panel {
        let (key, value) = (wide(PERSONALIZE), wide("SystemUsesLightTheme"));
        let mut light = 0u32;
        let mut size = std::mem::size_of::<u32>() as u32;
        let code = unsafe {
            RegGetValueW(
                HKEY_CURRENT_USER,
                key.as_ptr(),
                value.as_ptr(),
                RRF_RT_REG_DWORD,
                null_mut(),
                (&mut light as *mut u32).cast(),
                &mut size,
            )
        };
        if code == ERROR_SUCCESS && light != 0 {
            Panel::Light
        } else {
            Panel::Dark
        }
    }

    pub(super) fn watch(on_change: impl Fn(Panel) + Send + 'static) -> Panel {
        let first = current();
        let _ = std::thread::Builder::new()
            .name("panel-theme".into())
            .spawn(move || {
                let path = wide(PERSONALIZE);
                let mut key: HKEY = null_mut();
                if unsafe {
                    RegOpenKeyExW(HKEY_CURRENT_USER, path.as_ptr(), 0, KEY_NOTIFY, &mut key)
                } != ERROR_SUCCESS
                {
                    return;
                }
                let mut shown = first;
                while unsafe {
                    RegNotifyChangeKeyValue(
                        key,
                        FALSE,
                        REG_NOTIFY_CHANGE_LAST_SET,
                        null_mut(),
                        FALSE,
                    )
                } == ERROR_SUCCESS
                {
                    let now = current();
                    if now != shown {
                        shown = now;
                        on_change(now);
                    }
                }
                unsafe { RegCloseKey(key) };
            });
        first
    }
}

#[cfg(target_os = "linux")]
mod linux {
    use super::{from_color_scheme, Panel};
    use gtk::gio::{self, DBusCallFlags, DBusConnection, DBusSignalFlags};
    use gtk::glib::{ToVariant, Variant};
    use std::cell::Cell;
    use std::rc::Rc;

    const PORTAL: &str = "org.freedesktop.portal.Desktop";
    const PORTAL_PATH: &str = "/org/freedesktop/portal/desktop";
    const SETTINGS: &str = "org.freedesktop.portal.Settings";
    const APPEARANCE: &str = "org.freedesktop.appearance";
    const COLOR_SCHEME: &str = "color-scheme";
    const READ_MS: i32 = 10_000;

    pub(super) fn innermost(mut v: Variant) -> Variant {
        while let Some(inner) = v.is::<Variant>().then(|| v.as_variant()).flatten() {
            v = inner;
        }
        v
    }

    fn read(bus: &DBusConnection, method: &'static str, follow: Rc<dyn Fn(u32)>) {
        let again = bus.clone();
        bus.call(
            Some(PORTAL),
            PORTAL_PATH,
            SETTINGS,
            method,
            Some(&(APPEARANCE, COLOR_SCHEME).to_variant()),
            None,
            DBusCallFlags::NONE,
            READ_MS,
            gio::Cancellable::NONE,
            move |reply| match reply {
                Ok(reply) => {
                    if let Some(scheme) = innermost(reply.child_value(0)).get::<u32>() {
                        follow(scheme);
                    }
                }
                Err(e) if method == "ReadOne" && !e.matches(gio::IOErrorEnum::TimedOut) => {
                    read(&again, "Read", follow)
                }
                Err(_) => {}
            },
        );
    }

    pub(super) fn watch(on_change: impl Fn(Panel) + 'static) -> Panel {
        let Ok(bus) = gio::bus_get_sync(gio::BusType::Session, gio::Cancellable::NONE) else {
            return Panel::Dark;
        };
        let shown = Cell::new(Panel::Dark);
        let follow: Rc<dyn Fn(u32)> = Rc::new(move |scheme| {
            let now = from_color_scheme(scheme);
            if now != shown.replace(now) {
                on_change(now);
            }
        });
        let changed = Rc::clone(&follow);
        bus.signal_subscribe(
            None,
            Some(SETTINGS),
            Some("SettingChanged"),
            Some(PORTAL_PATH),
            Some(APPEARANCE),
            DBusSignalFlags::NONE,
            move |_, _, _, _, _, params| {
                if let Some((_, key, value)) = params.get::<(String, String, Variant)>() {
                    if let Some(scheme) = (key == COLOR_SCHEME)
                        .then(|| innermost(value).get::<u32>())
                        .flatten()
                    {
                        changed(scheme);
                    }
                }
            },
        );
        read(&bus, "ReadOne", follow);
        Panel::Dark
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_a_light_preference_means_a_light_panel() {
        assert_eq!(from_color_scheme(0), Panel::Dark);
        assert_eq!(from_color_scheme(1), Panel::Dark);
        assert_eq!(from_color_scheme(2), Panel::Light);
        assert_eq!(from_color_scheme(7), Panel::Dark);
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_color_scheme_read_logs_no_glib_criticals() {
        use gtk::glib::{self, LogLevels, ToVariant};
        use std::sync::atomic::{AtomicUsize, Ordering};
        use std::sync::Arc;
        let criticals = Arc::new(AtomicUsize::new(0));
        let seen = Arc::clone(&criticals);
        let handler = glib::log_set_handler(
            Some("GLib"),
            LogLevels::LEVEL_CRITICAL,
            false,
            false,
            move |_, _, _| {
                seen.fetch_add(1, Ordering::SeqCst);
            },
        );
        let reply = 2u32.to_variant().to_variant().to_variant();
        let scheme = linux::innermost(reply).get::<u32>();
        glib::log_remove_handler(Some("GLib"), handler);
        assert_eq!(scheme, Some(2));
        assert_eq!(criticals.load(Ordering::SeqCst), 0);
    }
}
