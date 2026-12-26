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
        assert_eq!(presentation(&managed(state, 1), false).1, want, "{state}");
        assert_eq!(
            presentation(&managed(state, 1), true),
            ("pluxy: Working…".to_string(), [false; 3]),
            "{state} while busy"
        );
    }
    for mode in [Mode::Local, Mode::Remote] {
        let v = View {
            mode: Some(mode),
            ..View::default()
        };
        assert_eq!(presentation(&v, false).1, [false; 3]);
        assert_eq!(presentation(&v, true).1, [false; 3]);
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
            "pluxy: Connected to 127.0.0.1:8317",
            "Quit",
        ),
        (
            at(Some(Mode::Remote), Some("https://pluxy.example"), true),
            "pluxy: Connected to pluxy.example",
            "Quit",
        ),
        (
            at(Some(Mode::Remote), Some("https://[::1]:9443"), true),
            "pluxy: Connected to [::1]:9443",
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
            "pluxy: Connected to 100.64.0.2:7589",
            managed_quit,
        ),
    ] {
        assert_eq!(presentation(&v, false).0, status, "{v:?}");
        assert_eq!(quit_text(&v), quit, "{v:?}");
        words.extend([status.to_string(), quit.to_string()]);
    }
    assert_eq!(
        presentation(&managed("running", 1), true).0,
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
    for id in ["open", "quick", "refresh", "needs", "asking", "quit"] {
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
    assert!(shown.offer(managed("running", 2)));
    assert!(!shown.offer(managed("stopped", 1)));
    assert_eq!(
        shown.view.as_ref().unwrap().core.as_ref().unwrap().state,
        "running"
    );
    assert!(shown.offer(managed("stopped", 3)));
    assert_eq!(
        shown.view.as_ref().unwrap().core.as_ref().unwrap().state,
        "stopped"
    );
}
