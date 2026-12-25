use crate::alerts::Alert;
use crate::{open_window_at, WINDOW};
use gtk::gio::{self, DBusCallFlags, DBusConnection, DBusSignalFlags};
use gtk::glib::{self, ToVariant, Variant};
use gtk::prelude::GtkWindowExt;
use std::cell::RefCell;
use std::collections::HashMap;
use tauri::{AppHandle, Manager};

const SERVICE: &str = "org.freedesktop.Notifications";
const PATH: &str = "/org/freedesktop/Notifications";
const DAY: i64 = 24 * 60 * 60;

#[derive(Default)]
struct Shown {
    listening: bool,
    by_kind: HashMap<&'static str, (u32, &'static str)>,
    token: Option<(u32, String)>,
}

thread_local! {
    static SHOWN: RefCell<Shown> = RefCell::default();
}

pub(crate) fn clock(at: i64) -> String {
    let soon = glib::DateTime::now_local().is_ok_and(|now| at - now.to_unix() < DAY);
    glib::DateTime::from_unix_local(at)
        .and_then(|t| t.format(if soon { "at %H:%M" } else { "%A" }))
        .map(String::from)
        .unwrap_or_default()
}

pub(crate) fn tell(app: &AppHandle, alerts: Vec<Alert>) {
    let handle = app.clone();
    let _ = app.run_on_main_thread(move || {
        let seen = handle
            .get_window(WINDOW)
            .is_some_and(|w| w.is_focused().unwrap_or(false));
        if seen {
            return;
        }
        let Ok(bus) = gio::bus_get_sync(gio::BusType::Session, gio::Cancellable::NONE) else {
            return;
        };
        listen(&handle, &bus);
        for alert in alerts {
            send(&bus, alert);
        }
    });
}

fn send(bus: &DBusConnection, alert: Alert) {
    let replaces = SHOWN.with_borrow(|s| s.by_kind.get(alert.kind).map_or(0, |(id, _)| *id));
    let hints: HashMap<&str, Variant> = HashMap::from([("desktop-entry", "pluxy".to_variant())]);
    let call = (
        "pluxy",
        replaces,
        "pluxy-app",
        alert.title.as_str(),
        glib::markup_escape_text(&alert.body).as_str(),
        vec!["default", "Open pluxy"],
        hints,
        -1i32,
    )
        .to_variant();
    bus.call(
        Some(SERVICE),
        PATH,
        SERVICE,
        "Notify",
        Some(&call),
        None,
        DBusCallFlags::NONE,
        5_000,
        gio::Cancellable::NONE,
        move |reply| match reply.map(|r| r.get::<(u32,)>()) {
            Ok(Some((id,))) => SHOWN.with_borrow_mut(|s| {
                s.by_kind.insert(alert.kind, (id, alert.page));
            }),
            Ok(None) => {}
            Err(e) => eprintln!("pluxy-app: a notification was not shown: {e}"),
        },
    );
}

fn listen(app: &AppHandle, bus: &DBusConnection) {
    if SHOWN.with_borrow_mut(|s| std::mem::replace(&mut s.listening, true)) {
        return;
    }
    let on = |signal, then: Box<dyn Fn(&Variant)>| {
        bus.signal_subscribe(
            Some(SERVICE),
            Some(SERVICE),
            Some(signal),
            Some(PATH),
            None,
            DBusSignalFlags::NONE,
            move |_, _, _, _, _, args| then(args),
        );
    };
    on(
        "ActivationToken",
        Box::new(|args| SHOWN.with_borrow_mut(|s| s.token = args.get::<(u32, String)>())),
    );
    let app = app.clone();
    on(
        "ActionInvoked",
        Box::new(move |args| {
            let Some((id, _)) = args.get::<(u32, String)>() else {
                return;
            };
            let (page, token) = SHOWN.with_borrow_mut(|s| {
                let page = s.by_kind.values().find(|(i, _)| *i == id).map(|(_, p)| *p);
                (page, s.token.take().filter(|(i, _)| *i == id))
            });
            let Some(page) = page else {
                return;
            };
            let token = token.map(|(_, token)| token);
            let was_open = app.get_window(WINDOW).is_some();
            if was_open {
                bring_forward(&app, token.as_deref());
            }
            let _ = open_window_at(&app, page);
            if !was_open {
                bring_forward(&app, token.as_deref());
            }
        }),
    );
}

fn bring_forward(app: &AppHandle, token: Option<&str>) {
    let window = app.get_window(WINDOW).and_then(|w| w.gtk_window().ok());
    if let (Some(w), Some(token)) = (window, token) {
        w.set_startup_id(token);
    }
}
