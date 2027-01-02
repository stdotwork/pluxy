use crate::{conn::Caller, open_window_at, tray::Source};
use gtk::prelude::*;
use serde_json::Value;
use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::time::Duration;
use tauri::AppHandle;

#[derive(PartialEq)]
struct Account {
    id: String,
    name: String,
    state: String,
    remaining: Option<(u8, String)>,
    off: bool,
    needs_login: bool,
    changeable: bool,
}

#[derive(PartialEq)]
struct Snapshot {
    source: Source,
    activity: String,
    accounts: Vec<Account>,
}

fn remaining(limit: &Value) -> Option<(u8, String)> {
    if limit["feature"] == true || limit["paid"] == true || limit["unlimited"] == true {
        return None;
    }
    let left = limit["used_percent"]
        .as_f64()
        .map(|v| 100. - v)
        .or_else(|| {
            let total = limit["limit"].as_f64().filter(|v| *v > 0.)?;
            let left = limit["remaining"]
                .as_f64()
                .or_else(|| Some(total - limit["used"].as_f64()?))?;
            Some(100. * left / total)
        })?;
    let label = limit["label"].as_str().unwrap_or("limit");
    Some((left.clamp(0., 100.).round() as u8, label.to_string()))
}

fn account(a: &Value, glance: &Value, hidden: bool) -> Option<Account> {
    let id = a["id"].as_str()?;
    if matches!(id, "" | "." | "..") {
        return None;
    }
    let label = a["label"]
        .as_str()
        .filter(|n| !n.is_empty())
        .or_else(|| a["name"].as_str())
        .unwrap_or(id);
    let name = crate::alerts::account_name(a, label, hidden);
    let service =
        crate::alerts::provider_name(glance, a["extension"].as_str().unwrap_or("Account"));
    let off = a["disabled"] == true;
    let state = match a["health"]["state"].as_str() {
        _ if off => "Off",
        Some("needs_login") => "Sign in again",
        Some("exhausted") => "Out of quota",
        Some("ok") if a["quota_only"] == true => "Quota only",
        Some("ok") => "Ready",
        _ => "Check account",
    };
    let remaining = a["quota"]["quota"]["limits"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(remaining)
        .min_by_key(|(n, _)| *n);
    Some(Account {
        id: id.into(),
        name,
        state: format!("{service} · {state}"),
        remaining,
        off,
        needs_login: !off && a["health"]["state"] == "needs_login",
        changeable: a["source"] != "home" && a["moving"].is_null() && a["edit_in_file"].is_null(),
    })
}

fn snapshot(
    app: &AppHandle,
    source: Source,
    caller: Caller,
    change: Option<(Source, String, bool)>,
) -> Result<Snapshot, String> {
    if let Some((from, id, off)) = change {
        let mut path = url::Url::parse("http://localhost/accounts").unwrap();
        path.path_segments_mut().unwrap().push(&id);
        if source != from || !source.current(app) {
            return Err("Connection changed. Refresh and try again.".into());
        }
        let r = caller.call(
            "PATCH",
            path.path(),
            Some(&serde_json::json!({"disabled":off})),
        );
        if r.status != 200 {
            return Err("Could not change the account. Check Accounts for details.".into());
        }
        crate::tray::refresh_live(app);
    }
    let get = |path| {
        let r = caller.call_within("GET", path, Duration::from_secs(5));
        (r.status == 200).then_some(r.body).flatten()
    };
    let hidden = source.hidden;
    let list = get("/accounts").ok_or("Can't reach pluxy. Check the connection and refresh.")?;
    let glance = get("/glance").unwrap_or_default();
    let mut accounts: Vec<_> = list["accounts"]
        .as_array()
        .ok_or("Couldn't read accounts.")?
        .iter()
        .filter_map(|a| account(a, &glance, hidden))
        .collect();
    accounts.sort_by_key(|a| !a.needs_login);
    let requests = get("/requests");
    let activity = match requests
        .as_ref()
        .and_then(|r| r["requests"].as_array())
        .map(Vec::as_slice)
    {
        None => "Could not read requests".into(),
        Some([]) => "No requests running".into(),
        Some(r) => {
            let count = if r.len() == 1 {
                "1 request running".into()
            } else {
                format!("{} requests running", r.len())
            };
            match r[0]["model"].as_str().filter(|_| !hidden) {
                Some(model) => format!("{count} · {model}"),
                None => count,
            }
        }
    };
    Ok(Snapshot {
        source,
        activity,
        accounts,
    })
}

fn label(text: &str) -> gtk::Label {
    let l = gtk::Label::new(Some(text));
    l.set_ellipsize(gtk::pango::EllipsizeMode::End);
    l.set_xalign(0.);
    l.set_single_line_mode(true);
    l
}

struct View {
    window: gtk::Window,
    list: gtk::Box,
    computer: gtk::Label,
    activity: gtk::Label,
    navigation: gtk::Box,
    refresh: gtk::Button,
    busy: Cell<bool>,
    shown: RefCell<Option<Snapshot>>,
    app: AppHandle,
}

impl View {
    fn clear(&self, message: &str) {
        self.shown.take();
        self.computer.set_text("");
        self.computer.set_tooltip_text(None);
        self.activity.set_text(message);
        self.activity.set_tooltip_text(Some(message));
        self.navigation.set_sensitive(false);
        for child in self.list.children() {
            self.list.remove(&child);
        }
    }

    fn load(self: &Rc<Self>, change: Option<(Source, String, bool)>) {
        if self.busy.get() {
            return;
        }
        let (Some(source), caller) = Source::start(&self.app) else {
            self.clear("Connect to pluxy to see accounts.");
            return;
        };
        if self
            .shown
            .borrow()
            .as_ref()
            .is_some_and(|old| old.source != source)
        {
            self.clear("Checking pluxy…");
        }
        self.busy.set(true);
        self.refresh.set_sensitive(false);
        self.list.set_sensitive(false);
        self.navigation.set_sensitive(false);
        let app = self.app.clone();
        let weak = Rc::downgrade(self);
        gtk::glib::MainContext::default().spawn_local(async move {
            let expected = source.clone();
            let result = tauri::async_runtime::spawn_blocking(move || {
                snapshot(&app, source, caller, change)
            })
            .await;
            let Some(view) = weak.upgrade() else { return };
            view.busy.set(false);
            view.refresh.set_sensitive(true);
            if !expected.current(&view.app) {
                view.clear(CHANGED);
                return;
            }
            match result.unwrap_or_else(|_| Err("Could not refresh.".into())) {
                Ok(data) => {
                    view.show(data);
                    view.list.set_sensitive(true);
                    view.navigation.set_sensitive(true);
                }
                Err(message) => view.clear(&message),
            }
        });
    }

    fn show(self: &Rc<Self>, data: Snapshot) {
        self.computer.set_text(&data.source.computer);
        self.computer.set_tooltip_text(Some(&data.source.computer));
        self.activity.set_text(&data.activity);
        self.activity.set_tooltip_text(Some(&data.activity));
        let mut old = self.shown.borrow_mut();
        if old
            .as_ref()
            .is_some_and(|o| o.source == data.source && o.accounts == data.accounts)
        {
            return;
        }
        for child in self.list.children() {
            self.list.remove(&child);
        }
        if data.accounts.is_empty() {
            self.list.add(&label("No accounts yet"));
        }
        for a in &data.accounts {
            let row = gtk::Box::new(gtk::Orientation::Horizontal, 12);
            let names = gtk::Box::new(gtk::Orientation::Vertical, 2);
            let name = label(&a.name);
            name.set_tooltip_text(Some(&a.name));
            names.add(&name);
            let state = label(&a.state);
            state.style_context().add_class(if a.needs_login {
                "warning"
            } else {
                "dim-label"
            });
            names.add(&state);
            row.pack_start(&names, true, true, 0);
            let quota = gtk::Box::new(gtk::Orientation::Vertical, 4);
            quota.set_size_request(120, -1);
            quota.set_valign(gtk::Align::Center);
            if let Some((left, title)) = &a.remaining {
                let window = title.strip_suffix(" limit").unwrap_or(title);
                let l = label(&format!("{left}% left · {window}"));
                l.set_max_width_chars(16);
                l.set_tooltip_text(Some(title));
                quota.add(&l);
                let bar = gtk::ProgressBar::new();
                bar.set_fraction(f64::from(*left) / 100.);
                bar.set_tooltip_text(Some(title));
                quota.add(&bar);
            } else {
                quota.add(&label(if a.off { "—" } else { "No reading" }));
            }
            row.pack_start(&quota, false, false, 0);
            let toggle = gtk::Button::with_label(if a.off { "Turn on" } else { "Turn off" });
            toggle.set_valign(gtk::Align::Center);
            toggle.set_sensitive(a.changeable);
            if !a.changeable {
                toggle.set_tooltip_text(Some("Manage this account at its source."));
            }
            let weak = Rc::downgrade(self);
            let action = (data.source.clone(), a.id.clone(), !a.off);
            toggle.connect_clicked(move |_| {
                if let Some(view) = weak.upgrade() {
                    view.load(Some(action.clone()))
                }
            });
            row.pack_start(&toggle, false, false, 0);
            self.list.add(&row);
        }
        self.list.show_all();
        *old = Some(data);
    }
}

thread_local! { static OPEN: RefCell<Option<Rc<View>>> = const { RefCell::new(None) }; }

const CHANGED: &str = "Connection changed. Refresh to see accounts.";

pub(crate) fn changed(source: Option<&Source>) {
    OPEN.with_borrow(|slot| {
        if let Some(view) = slot {
            if view
                .shown
                .borrow()
                .as_ref()
                .is_some_and(|old| Some(&old.source) != source)
            {
                view.clear(CHANGED);
            }
        }
    });
}

pub(crate) fn open(app: &AppHandle) {
    if OPEN.with_borrow(|slot| {
        if let Some(view) = slot {
            view.window.present();
            view.load(None);
            true
        } else {
            false
        }
    }) {
        return;
    }
    let window = gtk::Window::new(gtk::WindowType::Toplevel);
    window.set_title("pluxy · Quick view");
    window.set_default_size(460, 490);
    window.set_position(gtk::WindowPosition::Center);
    window.connect_key_press_event(|w, e| {
        if e.keyval() == gtk::gdk::keys::constants::Escape {
            w.close();
            gtk::glib::Propagation::Stop
        } else {
            gtk::glib::Propagation::Proceed
        }
    });
    window.connect_focus_out_event(|w, _| {
        w.close();
        gtk::glib::Propagation::Proceed
    });
    window.connect_delete_event(|_, _| {
        OPEN.take();
        gtk::glib::Propagation::Proceed
    });
    let body = gtk::Box::new(gtk::Orientation::Vertical, 12);
    body.set_border_width(16);
    let top = gtk::Box::new(gtk::Orientation::Horizontal, 8);
    let summary = gtk::Box::new(gtk::Orientation::Vertical, 2);
    let computer = label("");
    let activity = label("Checking pluxy…");
    summary.add(&computer);
    summary.add(&activity);
    top.pack_start(&summary, true, true, 0);
    let refresh = gtk::Button::with_label("Refresh");
    top.add(&refresh);
    body.add(&top);
    let list = gtk::Box::new(gtk::Orientation::Vertical, 12);
    list.set_margin_end(8);
    let scroll = gtk::ScrolledWindow::new(None::<&gtk::Adjustment>, None::<&gtk::Adjustment>);
    scroll.set_policy(gtk::PolicyType::Never, gtk::PolicyType::Automatic);
    scroll.add(&list);
    body.pack_start(&scroll, true, true, 0);
    let bottom = gtk::Box::new(gtk::Orientation::Horizontal, 8);
    bottom.set_sensitive(false);
    body.add(&bottom);
    window.add(&body);
    let view = Rc::new(View {
        window,
        list,
        computer,
        activity,
        navigation: bottom,
        refresh,
        busy: Cell::new(false),
        shown: RefCell::new(None),
        app: app.clone(),
    });
    for (title, page) in [
        ("Accounts", "#/accounts"),
        ("Needs you", "#/accounts?show=needs"),
        ("Requests", "#/requests"),
    ] {
        let button = gtk::Button::with_label(title);
        let weak = Rc::downgrade(&view);
        button.connect_clicked(move |_| {
            let Some(view) = weak.upgrade() else { return };
            if view.busy.get() {
                return;
            }
            let destination = view
                .shown
                .borrow()
                .as_ref()
                .map(|data| data.source.destination(page));
            if let Some(destination) = destination {
                if open_window_at(&view.app, destination).is_ok() {
                    view.window.close();
                }
            }
        });
        view.navigation.pack_start(&button, true, true, 0);
    }
    let weak = Rc::downgrade(&view);
    view.refresh.connect_clicked(move |_| {
        if let Some(v) = weak.upgrade() {
            v.load(None)
        }
    });
    let weak = Rc::downgrade(&view);
    gtk::glib::timeout_add_seconds_local(5, move || {
        let Some(v) = weak.upgrade() else {
            return gtk::glib::ControlFlow::Break;
        };
        if v.window.is_active() {
            v.load(None);
        }
        gtk::glib::ControlFlow::Continue
    });
    view.window.show_all();
    view.window.present();
    view.load(None);
    OPEN.set(Some(view));
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn the_tightest_included_limit_is_shown_without_revealing_the_name() {
        let row=account(&json!({"id":"work","label":"Studio account","extension":"pluxy/claude","health":{"state":"needs_login"},"quota":{"quota":{"limits":[
            {"label":"Week","used_percent": 41},
            {"label":"Session","remaining": 12,"limit": 50},
            {"label":"Extras","paid": true,"used_percent":99}
        ]}}}),&Value::Null,true).unwrap();
        assert_eq!(row.remaining, Some((24, "Session".into())));
        assert_eq!(row.name, "St***nt");
        assert!(row.needs_login);
    }

    #[test]
    fn a_home_account_is_read_only_and_a_missing_limit_is_not_zero() {
        let row = account(
            &json!({"id":"other","source":"home","disabled":true}),
            &Value::Null,
            false,
        )
        .unwrap();
        assert_eq!(row.name, "other (from home)");
        assert!(!row.changeable);
        assert!(row.off);
        assert_eq!(row.remaining, None);
    }
}
