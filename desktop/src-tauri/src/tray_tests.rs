use super::*;
use crate::conn::CoreView;
use crate::display_name;

fn managed(state: &'static str, version: u64) -> View {
    View {
        mode: Some(Mode::Managed),
        core: Some(CoreView {
            state,
            pid: None,
            version: None,
            adopt: None,
            detail: None,
            repair: None,
            stop_reason: None,
            background: false,
        }),
        quit_stops: true,
        version,
        ..View::default()
    }
}

fn in_background(state: &'static str) -> View {
    let mut v = managed(state, 1);
    v.target = Some("http://127.0.0.1:8317".into());
    v.quit_stops = false;
    if let Some(c) = v.core.as_mut() {
        c.background = true;
    }
    v
}

#[test]
fn tray_actions_follow_the_core_state() {
    for (state, want) in [
        ("running", [false, true, true]),
        ("stopped", [true, false, false]),
        ("recovering", [true, true, false]),
        ("paused", [true, false, false]),
    ] {
        assert_eq!(
            presentation(&managed(state, 1), false, false).1,
            want,
            "{state}"
        );
        assert_eq!(
            presentation(&managed(state, 1), true, false),
            ("pluxy: Working…".to_string(), [false; 3]),
            "{state} while busy"
        );
    }
    for mode in [Mode::Local, Mode::Remote] {
        let v = View {
            mode: Some(mode),
            ..View::default()
        };
        assert_eq!(presentation(&v, false, false).1, [false; 3]);
        assert_eq!(presentation(&v, true, false).1, [false; 3]);
    }
}

#[test]
fn the_tray_says_pluxy_in_each_mode() {
    let at = |mode, target: Option<&str>, signed_in| View {
        mode,
        target: target.map(String::from),
        signed_in,
        ..View::default()
    };
    let mut running = managed("running", 1);
    running.target = Some("http://127.0.0.1:8317".into());
    let managed_quit = "Quit (stops pluxy)";
    let mut words = vec![];
    for (v, status, quit) in [
        (running, "pluxy: Running (127.0.0.1:8317)", managed_quit),
        (managed("stopped", 1), "pluxy: Stopped", managed_quit),
        (managed("recovering", 1), "pluxy: Restarting", managed_quit),
        (
            managed("paused", 1),
            "pluxy: Stopped restarting",
            managed_quit,
        ),
        (managed("missing", 1), "pluxy: Not installed", managed_quit),
        (
            in_background("running"),
            "pluxy: Running (127.0.0.1:8317)",
            "Quit",
        ),
        (in_background("stopped"), "pluxy: Stopped", "Quit"),
        (
            at(Some(Mode::Local), Some("http://127.0.0.1:8317"), true),
            "pluxy: Signed in to 127.0.0.1:8317",
            "Quit",
        ),
        (
            at(Some(Mode::Remote), Some("https://pluxy.example"), true),
            "pluxy: Signed in to pluxy.example",
            "Quit",
        ),
        (
            at(Some(Mode::Remote), Some("https://[::1]:9443"), true),
            "pluxy: Signed in to [::1]:9443",
            "Quit",
        ),
        (
            at(Some(Mode::Local), Some("http://127.0.0.1:8317"), false),
            "pluxy: Not connected",
            "Quit",
        ),
        (
            at(Some(Mode::Remote), Some("https://pluxy.example"), false),
            "pluxy: Not connected",
            "Quit",
        ),
        (
            at(Some(Mode::Remote), None, false),
            "pluxy: Not connected",
            "Quit",
        ),
        (at(None, None, false), "pluxy: Not connected", "Quit"),
        (
            View {
                keyring_pending: true,
                ..at(Some(Mode::Remote), None, false)
            },
            "pluxy: Waiting for the keyring",
            "Quit",
        ),
        (
            View {
                home: Some("server".into()),
                quit_stops: true,
                ..at(Some(Mode::Remote), Some("http://100.64.0.2:7589"), true)
            },
            "pluxy: Signed in to 100.64.0.2:7589",
            managed_quit,
        ),
    ] {
        assert_eq!(presentation(&v, false, false).0, status, "{v:?}");
        assert_eq!(quit_text(&v), quit, "{v:?}");
        words.extend([status.to_string(), quit.to_string()]);
    }
    assert_eq!(
        presentation(&managed("running", 1), true, false).0,
        "pluxy: Working…"
    );
    assert_eq!(
        CORE_ACTION_TEXT,
        ["Start pluxy", "Stop pluxy", "Restart pluxy"]
    );
    assert_eq!(format!("Open {}", display_name(false)), "Open pluxy");
    words.extend(CORE_ACTION_TEXT.map(String::from));
    for w in words {
        assert!(!w.to_lowercase().contains("core"), "{w}");
    }
}

#[test]
fn a_quitting_app_ignores_tray_open_quit_and_launches() {
    for id in [
        "open", "quick", "refresh", "needs", "asking", "needs:1", "asking:1", "quit",
    ] {
        assert!(item_acts(id, false), "{id}");
        assert!(!item_acts(id, true), "{id} while quitting");
    }
    assert!(item_acts("core-start", true));
    assert!(!item_acts("launch:x", true));
    assert!(item_acts("launch:x", false));
}

#[test]
fn the_tray_drops_a_view_older_than_the_one_it_shows() {
    let mut shown = Shown::default();
    assert!(shown.offer(managed("running", 2), false));
    assert!(!shown.offer(managed("stopped", 1), false));
    assert_eq!(
        shown.view.as_ref().unwrap().core.as_ref().unwrap().state,
        "running"
    );
    assert!(shown.offer(managed("stopped", 3), false));
    assert_eq!(
        shown.view.as_ref().unwrap().core.as_ref().unwrap().state,
        "stopped"
    );
}

fn connected(id: &str, revision: u64) -> View {
    View {
        connection: Some(id.into()),
        signed_in: true,
        target: Some("https://studio.example:7589".into()),
        mode: Some(Mode::Remote),
        revision,
        version: revision,
        ..View::default()
    }
}

#[test]
fn switching_clears_the_tray_and_rejects_late_readings_even_after_switching_back() {
    let mut shown = Shown::default();
    shown.offer(connected("a", 1), false);
    let a = shown.source.clone().unwrap();
    let live = Live {
        needs_you: Some(2),
        pools: vec!["Claude: 11% left (Weekly)".into()],
        ..Live::default()
    };
    assert_eq!(shown.accept(&a, live.clone()), Some(true));
    shown.offer(connected("a", 1), false);
    assert_eq!(shown.live, live);
    shown.offer(connected("b", 2), false);
    assert!(shown.live.lines().is_empty());
    assert_eq!(shown.accept(&a, live.clone()), None);
    assert!(shown.live.lines().is_empty());
    shown.offer(connected("a", 3), false);
    assert_eq!(shown.accept(&a, live), None);
    assert!(shown.live.lines().is_empty());
}

#[test]
fn an_action_stays_with_its_computer_even_at_the_same_address() {
    let a = connected("a", 1);
    let b = connected("b", 2);
    let first = Source::from_view(&a, false).unwrap();
    let second = Source::from_view(&b, false).unwrap();
    for (item, page) in [
        ("needs:1", "#/accounts?show=needs"),
        ("asking:1", "#/devices"),
    ] {
        assert_eq!(first.menu_destination(item).unwrap().page, page);
        assert!(second.menu_destination(item).is_none());
    }
    for page in [
        "#/accounts?show=needs",
        "#/devices",
        "#/requests",
        "#/accounts",
        "#/",
    ] {
        let action = first.destination(page);
        assert!(action.selected(&a));
        assert!(!action.selected(&b));
        assert!(!action.selected(&View {
            signed_in: false,
            ..a.clone()
        }));
        assert!(!action.selected(&View {
            other_core: true,
            ..a.clone()
        }));
    }
}

#[test]
fn the_computer_and_link_requests_follow_hide_names() {
    let mut view = connected("a", 1);
    let source = |v: &View, hidden| Source::from_view(v, hidden).unwrap().computer;
    assert_eq!(source(&view, false), "studio.example:7589");
    assert_eq!(source(&view, true), "st***le:7589");
    assert_eq!(status_text(&view, true), "pluxy: Signed in to st***le:7589");
    view.home = Some("Studio".into());
    assert_eq!(source(&view, false), "Your home, Studio");
    assert_eq!(source(&view, true), "Your home, S***o");
    let glance = serde_json::json!({"link_requests":[{"name":"Studio"}]});
    let mut shown = Shown::default();
    shown.offer(view.clone(), false);
    let before = shown.source.clone().unwrap();
    let live = Live::read(Some(&glance), None, false);
    assert_eq!(live.lines(), ["Studio wants to link"]);
    shown.accept(&before, live.clone());
    shown.offer(view, true);
    assert_eq!(shown.accept(&before, live), None);
    assert!(shown.live.lines().is_empty());
    assert_eq!(
        Live::read(Some(&glance), None, true).lines(),
        ["A computer wants to link"]
    );
}
