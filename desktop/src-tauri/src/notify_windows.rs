use crate::alerts::Alert;
use crate::{open_window_at, startup, DISPLAY_NAME, WINDOW};
use crate::{tray::Source, Destination};
use std::cell::RefCell;
use std::collections::HashMap;
use tauri::{AppHandle, Manager};
use windows::core::{IInspectable, HSTRING};
use windows::Data::Xml::Dom::XmlDocument;
use windows::Foundation::{DateTime, TypedEventHandler};
use windows::Globalization::DateTimeFormatting::DateTimeFormatter;
use windows::UI::Notifications::{ToastNotification, ToastNotificationManager};

thread_local! {
    static SHOWN: RefCell<HashMap<&'static str, ToastNotification>> = RefCell::default();
}

pub(crate) fn clock(at: i64) -> String {
    let Some(ticks) = at
        .checked_add(11_644_473_600)
        .and_then(|t| t.checked_mul(10_000_000))
    else {
        return String::new();
    };
    DateTimeFormatter::CreateDateTimeFormatter(&HSTRING::from("shortdate shorttime"))
        .and_then(|f| {
            f.Format(DateTime {
                UniversalTime: ticks,
            })
        })
        .map(|s| s.to_string_lossy())
        .unwrap_or_default()
}

// Called on the main thread after the tray has checked the poll's source.
pub(crate) fn tell(handle: &AppHandle, source: &Source, alerts: Vec<Alert>) {
    if handle
        .get_window(WINDOW)
        .is_some_and(|w| w.is_focused().unwrap_or(false))
    {
        return;
    }
    let id = &handle.config().identifier;
    let key = format!(r"Software\Classes\AppUserModelId\{id}");
    if let Err(e) = startup::set_text(&key, "DisplayName", DISPLAY_NAME) {
        eprintln!("pluxy-app: cannot register notifications: {e}");
        return;
    }
    for alert in alerts {
        let destination = source.destination(alert.page);
        if let Err(e) = send(handle, id, alert, destination) {
            eprintln!("pluxy-app: a notification was not shown: {e}");
        }
    }
}

fn send(
    app: &AppHandle,
    id: &str,
    alert: Alert,
    destination: Destination,
) -> windows::core::Result<()> {
    let doc = XmlDocument::new()?;
    doc.LoadXml(&HSTRING::from(r#"<toast><visual><binding template="ToastGeneric"><text/><text/></binding></visual></toast>"#))?;
    let lines = doc.GetElementsByTagName(&HSTRING::from("text"))?;
    lines.Item(0)?.SetInnerText(&HSTRING::from(alert.title))?;
    lines.Item(1)?.SetInnerText(&HSTRING::from(alert.body))?;
    let toast = ToastNotification::CreateToastNotification(&doc)?;
    toast.SetTag(&HSTRING::from(alert.kind))?;
    let app = app.clone();
    toast.Activated(&TypedEventHandler::<ToastNotification, IInspectable>::new(
        move |_, _| {
            let handle = app.clone();
            let destination = destination.clone();
            let _ = app.run_on_main_thread(move || {
                let _ = open_window_at(&handle, destination);
            });
            Ok(())
        },
    ))?;
    ToastNotificationManager::CreateToastNotifierWithId(&HSTRING::from(id))?.Show(&toast)?;
    SHOWN.with_borrow_mut(|shown| shown.insert(alert.kind, toast));
    Ok(())
}
