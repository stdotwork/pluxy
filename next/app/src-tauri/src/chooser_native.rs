use super::device::{require, x};
use super::{on_main, wait_for};
use std::sync::mpsc;
use tauri::AppHandle;

/// Typed a key at a time, the entry completes each folder it reaches inline; if the entry loses
/// focus at that moment, GTK keeps the completion and moves the cursor after it
/// (gtkentrycompletion.c `accept_completion_callback`), and the keys still to come repeat it.
pub(super) fn enter(app: &AppHandle, id: &str, select: &str, text: String) -> Result<(), String> {
    let asked = offer(app, text)?;
    x(&["windowfocus", "--sync", id])?;
    x(&["key", "--clearmodifiers", select])?;
    std::thread::sleep(std::time::Duration::from_millis(300));
    x(&["key", "--clearmodifiers", "ctrl+v"])?;
    wait_for("the chooser to ask for the pasted text", || {
        asked.try_recv().ok()
    })?;
    on_main(app, || {
        if let Some(d) = gtk::gdk::Display::default() {
            d.sync();
        }
    })
    .ok_or("the main thread did not answer")?;
    // Return straight after the paste left the device session's chooser open with the whole path
    // in its entry.
    std::thread::sleep(std::time::Duration::from_millis(300));
    x(&["key", "--clearmodifiers", "Return"])?;
    Ok(())
}

fn offer(app: &AppHandle, text: String) -> Result<mpsc::Receiver<()>, String> {
    let (tx, rx) = mpsc::channel();
    let set = on_main(app, move || {
        let targets: Vec<gtk::TargetEntry> = [
            "UTF8_STRING",
            "text/plain;charset=utf-8",
            "STRING",
            "TEXT",
            "text/plain",
        ]
        .iter()
        .map(|t| gtk::TargetEntry::new(t, gtk::TargetFlags::empty(), 0))
        .collect();
        gtk::Clipboard::get(&gtk::gdk::SELECTION_CLIPBOARD).set_with_data(
            &targets,
            move |_, data, _| {
                data.set_text(&text);
                let _ = tx.send(());
            },
        )
    });
    require(set == Some(true), "the clipboard was not set")?;
    Ok(rx)
}
