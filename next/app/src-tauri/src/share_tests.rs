use super::*;
use crate::conn::CoreView;
use crate::tailscale::parse_status;
use serde_json::json;

const PEERS_AND_PEOPLE: &str = r#"{
  "BackendState": "Running",
  "Self": {
    "HostName": "",
    "DNSName": "desk.tail1234.ts.net.",
    "OS": "linux",
    "UserID": 1001,
    "TailscaleIPs": ["100.101.1.2"],
    "Online": true
  },
  "CurrentTailnet": {"Name": "example.com", "MagicDNSSuffix": "tail1234.ts.net", "MagicDNSEnabled": true},
  "Peer": {
    "a": {"HostName": "laptop", "DNSName": "laptop.tail1234.ts.net.", "UserID": 1001, "TailscaleIPs": ["100.90.1.3"], "Online": true},
    "b": {"HostName": "phone", "DNSName": "phone.tail1234.ts.net.", "UserID": 1002, "TailscaleIPs": ["100.90.1.4"], "Online": false},
    "c": {"HostName": "ci", "DNSName": "ci.tail1234.ts.net.", "UserID": 2147455555, "Tags": ["tag:ci"], "TailscaleIPs": ["100.90.1.5"], "Online": true},
    "d": {"HostName": "se-sto-wg-001", "DNSName": "se-sto-wg-001.mullvad.ts.net.", "UserID": 1003, "ExitNodeOption": true, "TailscaleIPs": ["100.65.1.1"], "Online": true},
    "e": {"HostName": "nas", "DNSName": "nas.tail1234.ts.net.", "UserID": 1004, "TailscaleIPs": ["100.90.1.6"], "Online": true}
  },
  "User": {
    "1001": {"ID": 1001, "LoginName": "someone@example.com", "DisplayName": "Someone"},
    "1002": {"ID": 1002, "LoginName": "ada@example.com", "DisplayName": "Ada Lovelace"},
    "1003": {"ID": 1003, "LoginName": "mullvad@example.com", "DisplayName": "Mullvad"},
    "1004": {"ID": 1004, "LoginName": "bo@example.com", "DisplayName": ""},
    "2147455555": {"ID": 2147455555, "LoginName": "tagged-devices", "DisplayName": "tagged-devices"}
  }
}"#;

#[test]
fn the_tailnet_counts_devices_and_names_the_people_who_own_them() {
    let t = tailnet_of(&parse_status(PEERS_AND_PEOPLE.as_bytes()));
    assert_eq!(
        t,
        Tailnet {
            name: "example.com".into(),
            machine: "desk".into(),
            devices: 4,
            people: vec![
                "Ada Lovelace".into(),
                "Someone".into(),
                "bo@example.com".into()
            ],
        }
    );
}

#[test]
fn only_a_core_on_this_computer_over_loopback_http_is_shared() {
    let running = |mode, target: &str| Connection {
        mode: Some(mode),
        target: Some(target.into()),
        core: (mode == Mode::Managed).then(|| core("running")),
        version: 1,
        ..Connection::default()
    };
    let owned = |t: &str| {
        Some(Core::Here {
            target: t.into(),
            owned: true,
        })
    };
    let checked = |t: &str| {
        Some(Core::Here {
            target: t.into(),
            owned: false,
        })
    };
    for (c, want) in [
        (
            running(Mode::Managed, "http://127.0.0.1:8400"),
            owned("http://127.0.0.1:8400"),
        ),
        (
            running(Mode::Managed, "http://0.0.0.0:8400"),
            owned("http://127.0.0.1:8400"),
        ),
        (
            running(Mode::Managed, "http://[::]:8400"),
            owned("http://[::1]:8400"),
        ),
        (
            Connection {
                core: Some(CoreView {
                    background: true,
                    ..core("running")
                }),
                ..running(Mode::Managed, "http://127.0.0.1:8400")
            },
            checked("http://127.0.0.1:8400"),
        ),
        (
            running(Mode::Local, "http://localhost:8317"),
            checked("http://localhost:8317"),
        ),
        (
            running(Mode::Local, "http://[::1]:9000"),
            checked("http://[::1]:9000"),
        ),
        (
            running(Mode::Local, "http://192.168.1.5:8317"),
            Some(Core::Unshareable),
        ),
        (
            running(Mode::Local, "https://127.0.0.1:8317"),
            Some(Core::Unshareable),
        ),
        (
            running(Mode::Managed, "https://127.0.0.1:8400"),
            Some(Core::Unshareable),
        ),
        (
            running(Mode::Remote, "https://desk.tail1234.ts.net"),
            Some(Core::Elsewhere),
        ),
        (
            Connection {
                core: Some(core("stopped")),
                ..running(Mode::Managed, "http://127.0.0.1:8400")
            },
            Some(Core::None),
        ),
        (
            Connection {
                target: None,
                ..running(Mode::Local, "http://localhost:8317")
            },
            Some(Core::None),
        ),
        (Connection::default(), Some(Core::None)),
        (
            Connection {
                working: true,
                ..running(Mode::Managed, "http://127.0.0.1:8400")
            },
            None,
        ),
    ] {
        assert_eq!(core_of(&c), want, "{c:?}");
    }
}

#[test]
fn ports_in_use_include_background_and_foreground_listeners() {
    assert!(ports_in_use(b"null").is_empty());
    assert!(ports_in_use(b"{}").is_empty());
    assert!(ports_in_use(b"not json").is_empty());
    let used = ports_in_use(
        json!({
            "TCP": {"80": {"HTTP": true}},
            "Web": {"desk.tail1234.ts.net:80": {"Handlers": {"/": {"Proxy": "http://127.0.0.1:3000"}}}},
            "Foreground": {
                "a1b2c3": {"TCP": {"443": {"HTTPS": true}}},
                "d4e5f6": {"TCP": {"10000": {"TCPForward": "127.0.0.1:22"}}}
            }
        })
        .to_string()
        .as_bytes(),
    );
    assert_eq!(used.into_iter().collect::<Vec<_>>(), [80, 443, 10000]);
}

#[test]
fn a_port_left_open_to_funnel_counts_as_in_use() {
    let used = |v: Value| ports_in_use(v.to_string().as_bytes());
    assert_eq!(
        used(json!({"AllowFunnel": {"desk.tail1234.ts.net:443": true}})),
        BTreeSet::from([443])
    );
    assert_eq!(
        used(json!({"Foreground": {"a1b2": {"AllowFunnel": {"desk.tail1234.ts.net:8443": true}}}})),
        BTreeSet::from([8443])
    );
    assert!(used(json!({"AllowFunnel": {"desk.tail1234.ts.net:443": false}})).is_empty());
}

#[test]
fn the_childs_output_is_kept_only_up_to_a_bound() {
    let many: String = (0..1000).map(|i| format!("line {i}\n")).collect();
    let rx = lines(Some(std::io::Cursor::new(many.into_bytes())));
    std::thread::sleep(Duration::from_millis(300));
    let kept = rx.try_iter().count();
    assert!((1..=LINES_KEPT).contains(&kept), "{kept} lines kept");
}

#[test]
fn the_view_has_the_shape_the_window_reads() {
    let tailnet = Tailnet {
        name: "example.com".into(),
        machine: "desk".into(),
        devices: 2,
        people: vec!["Someone".into()],
    };
    assert_eq!(
        serde_json::to_value(View::Trouble {
            tailnet: tailnet.clone(),
            url: "https://desk.tail1234.ts.net:8443".into(),
            https: true,
            problem: Problem::no_answer(),
            retrying: true,
        })
        .unwrap(),
        json!({
            "state": "trouble",
            "tailnet": {"name": "example.com", "machine": "desk", "devices": 2, "people": ["Someone"]},
            "url": "https://desk.tail1234.ts.net:8443",
            "https": true,
            "problem": {"code": "no_answer", "message": "Tailscale did not finish in time. Look at Tailscale, then try again."},
            "retrying": true
        })
    );
    assert_eq!(
        serde_json::to_value(View::NoMagicDns {
            wanted: false,
            tailnet,
            next: Next::link("Open DNS settings", DNS_SETTINGS),
        })
        .unwrap()["next"],
        json!({"kind": "link", "label": "Open DNS settings", "url": "https://login.tailscale.com/admin/dns"})
    );
    for (v, state) in [
        (View::Elsewhere { wanted: true }, "elsewhere"),
        (View::NoCore { wanted: false }, "no_core"),
        (View::Unshareable { wanted: true }, "unshareable"),
    ] {
        let wanted = !matches!(v, View::NoCore { .. });
        assert_eq!(
            serde_json::to_value(v).unwrap(),
            json!({ "state": state, "wanted": wanted })
        );
    }
}

#[test]
fn a_core_answers_as_itself_to_the_apps_key_or_else_as_pluxy() {
    use crate::tailscale::tests::{answer_once_each, start_core_with_key, NOT_PLUXY};
    let (mut core, dir, key) = start_core_with_key("share-answers");
    let base = core.base().to_string();
    let target = serve_target(&base).unwrap();
    assert!(answers_as_itself(
        Some(&Caller::for_test(&base, &key)),
        &target
    ));
    assert!(!answers_as_itself(
        Some(&Caller::for_test(&base, "not-this-core")),
        &target
    ));
    assert!(answers_as_itself(None, &target), "without a key, any pluxy");
    let (other, _t) = answer_once_each(NOT_PLUXY);
    assert!(!answers_as_itself(
        None,
        &format!("http://127.0.0.1:{other}")
    ));
    let closed = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let gone = closed.local_addr().unwrap().port();
    drop(closed);
    assert!(!answers_as_itself(
        None,
        &format!("http://127.0.0.1:{gone}")
    ));
    core.stop();
    assert!(!answers_as_itself(
        Some(&Caller::for_test(&base, &key)),
        &target
    ));
    let _ = std::fs::remove_dir_all(dir);
}

fn core(state: &'static str) -> CoreView {
    CoreView {
        state,
        pid: None,
        version: None,
        adopt: None,
        detail: None,
        stop_reason: None,
        background: false,
    }
}

#[cfg(unix)]
mod running {
    use super::*;
    use crate::tailscale::tests::{alive, Fake, HOST, LOGGED_IN};
    use std::fs;
    use std::sync::atomic::{AtomicUsize, Ordering};

    fn quick() -> Timing {
        Timing {
            first_retry: Duration::from_millis(150),
            last_retry: Duration::from_millis(600),
            start_limit: Duration::from_millis(1500),
            stop_limit: Duration::from_secs(1),
            settle: Duration::from_secs(10),
            recheck: Duration::from_millis(200),
        }
    }

    struct Rig {
        fake: Fake,
        share: Share,
        emitted: Arc<AtomicUsize>,
    }

    impl Drop for Rig {
        fn drop(&mut self) {
            self.share.stop();
        }
    }

    fn hooks(
        program: std::path::PathBuf,
        down: std::path::PathBuf,
        emit: impl Fn() + Send + Sync + 'static,
    ) -> Hooks {
        Hooks {
            find: Box::new(move || Some(Cli::at(program.clone()))),
            here: Here {
                os: crate::tailscale::Os::this(),
                app: None,
            },
            emit: Box::new(emit),
            answers: Box::new(move |_| !down.exists()),
        }
    }

    fn rig(name: &str, wanted: bool) -> Rig {
        let fake = Fake::new(&format!("share-{name}"));
        let program = fake.cli.program().to_path_buf();
        let emitted = Arc::new(AtomicUsize::new(0));
        let counted = Arc::clone(&emitted);
        let share = Share::new(
            wanted,
            hooks(program, fake.dir.join("core.down"), move || {
                counted.fetch_add(1, Ordering::SeqCst);
            }),
            quick(),
        );
        Rig {
            fake,
            share,
            emitted,
        }
    }

    fn managed(port: u16, version: u64) -> Connection {
        Connection {
            mode: Some(Mode::Managed),
            target: Some(format!("http://127.0.0.1:{port}")),
            core: Some(core("running")),
            version,
            ..Connection::default()
        }
    }

    fn local(port: u16, version: u64) -> Connection {
        Connection {
            mode: Some(Mode::Local),
            target: Some(format!("http://127.0.0.1:{port}")),
            version,
            ..Connection::default()
        }
    }

    fn trouble(v: View) -> (Problem, bool) {
        match v {
            View::Trouble {
                problem, retrying, ..
            } => (problem, retrying),
            other => panic!("not trouble: {other:?}"),
        }
    }

    fn desk() -> Tailnet {
        Tailnet {
            name: "someone@example.com".into(),
            machine: "desk".into(),
            devices: 3,
            people: vec!["Someone".into()],
        }
    }

    impl Rig {
        fn until(&self, what: &str, f: impl Fn(&View) -> bool) -> View {
            let deadline = Instant::now() + Duration::from_secs(10);
            loop {
                let v = self.share.view();
                if f(&v) {
                    return v;
                }
                assert!(Instant::now() < deadline, "waiting for {what}; last {v:?}");
                std::thread::sleep(Duration::from_millis(10));
            }
        }

        fn on(&self, url: &str) -> View {
            self.until(url, |v| matches!(v, View::On { url: u, .. } if u == url))
        }

        fn pids(&self) -> Vec<i32> {
            fs::read_to_string(self.fake.dir.join("serve.pids"))
                .unwrap_or_default()
                .lines()
                .map(|l| l.trim().parse().unwrap())
                .collect()
        }

        fn serves(&self) -> Vec<String> {
            self.fake
                .calls()
                .into_iter()
                .filter(|c| c.starts_with("serve --"))
                .collect()
        }

        fn touch(&self, name: &str) {
            self.fake.put(name, "");
        }

        fn clear(&self, name: &str) {
            fs::remove_file(self.fake.dir.join(name)).unwrap();
        }
    }

    fn status_with(change: impl FnOnce(&mut Value)) -> String {
        let mut v: Value = serde_json::from_str(LOGGED_IN).unwrap();
        change(&mut v);
        v.to_string()
    }

    #[test]
    fn sharing_over_https_runs_a_foreground_serve_until_it_is_turned_off() {
        let r = rig("https", false);
        r.share.follow(&managed(8400, 1));
        let url = format!("https://{HOST}");
        assert_eq!(
            r.share.view(),
            View::Off {
                tailnet: desk(),
                url: url.clone(),
                https: true
            }
        );
        assert!(r.serves().is_empty());
        let first = r.share.set(true);
        assert!(
            matches!(&first, View::Starting { url: u, .. } | View::On { url: u, .. } if *u == url),
            "{first:?}"
        );
        assert_eq!(
            r.on(&url),
            View::On {
                tailnet: desk(),
                url: url.clone(),
                https: true
            }
        );
        assert_eq!(r.serves(), ["serve --https=443 http://127.0.0.1:8400"]);
        let env = fs::read_to_string(r.fake.dir.join("env")).unwrap();
        assert!(env.lines().all(|l| l == "1"), "{env}");
        let pid = r.pids()[0];
        assert!(alive(pid));
        assert!(r.emitted.load(Ordering::SeqCst) >= 2);
        let off = r.share.set(false);
        assert!(matches!(off, View::Off { .. }), "{off:?}");
        assert!(!alive(pid), "turning sharing off ends tailscale serve");
        assert!(r
            .fake
            .calls()
            .iter()
            .all(|c| !c.contains("--bg") && !c.contains("funnel") && !c.contains("--yes")));
    }

    #[test]
    fn without_https_certificates_sharing_uses_http_on_port_80_then_8080() {
        let r = rig("http", false);
        r.fake.put(
            "status.json",
            &status_with(|v| {
                v["Self"]["Capabilities"] = json!(["funnel"]);
                v["Self"]["CapMap"] = json!({"funnel": null});
            }),
        );
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        let url = format!("http://{HOST}");
        assert_eq!(
            r.on(&url),
            View::On {
                tailnet: desk(),
                url,
                https: false
            }
        );
        assert_eq!(r.serves(), ["serve --http=80 http://127.0.0.1:8400"]);
        r.share.set(false);
        r.touch("serve.taken.80");
        r.share.set(true);
        r.on(&format!("http://{HOST}:8080"));
        assert_eq!(
            r.serves()[1..],
            [
                "serve --http=80 http://127.0.0.1:8400",
                "serve --http=8080 http://127.0.0.1:8400"
            ]
        );
    }

    #[test]
    fn a_port_another_serve_holds_is_skipped_or_given_up_for_the_next() {
        let r = rig("ports", false);
        r.fake.put(
            "serve-status.json",
            &json!({"Foreground": {"a1b2": {"TCP": {"443": {"HTTPS": true}}}}}).to_string(),
        );
        r.share.follow(&managed(8400, 1));
        let url = format!("https://{HOST}:8443");
        assert!(matches!(r.share.view(), View::Off { url: u, .. } if u == url));
        r.share.set(true);
        r.on(&url);
        assert_eq!(r.serves(), ["serve --https=8443 http://127.0.0.1:8400"]);
        r.share.set(false);

        r.fake.put("serve-status.json", "{}");
        r.touch("serve.taken.443");
        r.share.set(true);
        r.on(&url);
        assert_eq!(
            r.serves()[1..],
            [
                "serve --https=443 http://127.0.0.1:8400",
                "serve --https=8443 http://127.0.0.1:8400"
            ]
        );
        r.share.set(false);

        r.fake.put(
            "serve-status.json",
            &json!({"TCP": {"443": {"HTTPS": true}, "8443": {"HTTPS": true}}}).to_string(),
        );
        let before = r.serves().len();
        r.share.set(true);
        let v = r.until("trouble", |v| matches!(v, View::Trouble { .. }));
        let View::Trouble {
            problem, retrying, ..
        } = v
        else {
            unreachable!()
        };
        assert_eq!((problem.code, retrying), ("ports_taken", true));
        assert_eq!(r.serves().len(), before, "nothing was started");
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn without_operator_rights_sharing_says_so_and_waits_for_the_user() {
        let r = rig("denied", false);
        r.touch("serve.denied");
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        let v = r.until("trouble", |v| matches!(v, View::Trouble { .. }));
        let View::Trouble {
            problem, retrying, ..
        } = v
        else {
            unreachable!()
        };
        assert_eq!(problem.code, "not_operator");
        assert_eq!(
            problem.next,
            Some(Next::Command {
                label: "Copy the command".into(),
                command: crate::tailscale::OPERATOR_COMMAND.into()
            })
        );
        assert!(!retrying);
        std::thread::sleep(Duration::from_millis(900));
        assert_eq!(r.serves().len(), 1, "not tried again by itself");
        r.clear("serve.denied");
        r.share.set(true);
        r.on(&format!("https://{HOST}"));
        assert_eq!(r.serves().len(), 2, "turning it on again tries again");
    }

    #[test]
    fn a_serve_that_fails_or_never_answers_is_tried_again() {
        let r = rig("early", false);
        r.touch("serve.early");
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        let v = r.until("trouble", |v| matches!(v, View::Trouble { .. }));
        let View::Trouble {
            problem, retrying, ..
        } = v
        else {
            unreachable!()
        };
        assert_eq!(problem.code, "tailscale_refused");
        assert_eq!(
            problem.message,
            "Tailscale did not make the change: backend error: something broke"
        );
        assert!(retrying);
        r.until("two more tries", |_| r.serves().len() >= 3);
        r.clear("serve.early");
        r.touch("serve.silent");
        let silent = r.serves().len() + 1;
        r.until("a silent try", |_| r.serves().len() >= silent);
        let v = r.until(
            "no answer",
            |v| matches!(v, View::Trouble { problem, .. } if problem.code == "no_answer"),
        );
        assert!(matches!(v, View::Trouble { retrying: true, .. }));
        let pid = r.pids()[silent - 1];
        assert!(!alive(pid), "the silent serve was stopped");
        r.clear("serve.silent");
        r.on(&format!("https://{HOST}"));
    }

    #[test]
    fn a_serve_that_ends_on_its_own_shows_trouble_and_starts_again() {
        let r = rig("ends", false);
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        let url = format!("https://{HOST}");
        r.on(&url);
        let first = r.pids()[0];
        r.touch("serve.end");
        let v = r.until("trouble", |v| matches!(v, View::Trouble { .. }));
        let View::Trouble {
            problem, retrying, ..
        } = v
        else {
            unreachable!()
        };
        assert_eq!((problem.code, retrying), ("ended", true));
        r.until("a new serve", |_| r.pids().len() == 2);
        r.on(&url);
        let second = r.pids()[1];
        assert_ne!(first, second);
        assert!(alive(second));
    }

    #[test]
    fn the_share_follows_the_apps_core() {
        let r = rig("follow", false);
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        let url = format!("https://{HOST}");
        r.on(&url);
        let first = r.pids()[0];
        r.share.follow(&managed(8500, 2));
        r.until("the new core shared", |_| r.serves().len() == 2);
        r.on(&url);
        assert_eq!(r.serves()[1], "serve --https=443 http://127.0.0.1:8500");
        assert!(!alive(first), "the old share ended");
        r.share.follow(&managed(8400, 1));
        std::thread::sleep(Duration::from_millis(300));
        assert_eq!(r.serves().len(), 2, "an older view of the core is ignored");
        r.share.follow(&Connection {
            working: true,
            ..Connection::default()
        });
        r.share.follow(&Connection {
            mode: Some(Mode::Remote),
            target: Some("https://other.tail1234.ts.net".into()),
            version: 3,
            ..Connection::default()
        });
        r.until("elsewhere", |v| *v == View::Elsewhere { wanted: true });
        assert!(!alive(r.pids()[1]), "a remote core ends the share");
        r.share.follow(&Connection {
            core: Some(core("stopped")),
            ..managed(8500, 4)
        });
        r.until("no core", |v| *v == View::NoCore { wanted: true });
        r.share.follow(&managed(8500, 5));
        r.on(&url);
        assert_eq!(r.serves().len(), 3);
    }

    #[test]
    fn while_there_is_no_core_to_share_the_wish_shows_and_can_be_turned_off() {
        let r = rig("wish", false);
        r.share.follow(&Connection {
            mode: Some(Mode::Remote),
            target: Some("https://other.tail1234.ts.net".into()),
            version: 1,
            ..Connection::default()
        });
        assert_eq!(r.share.view(), View::Elsewhere { wanted: false });
        assert_eq!(r.share.set(true), View::Elsewhere { wanted: true });
        assert_eq!(r.share.set(false), View::Elsewhere { wanted: false });
        r.share.follow(&managed(8400, 2));
        std::thread::sleep(Duration::from_millis(300));
        assert!(matches!(r.share.view(), View::Off { .. }));
        assert!(r.serves().is_empty(), "a wish turned off stays off");
    }

    #[test]
    fn a_remembered_wish_shares_once_the_core_is_up_and_quitting_ends_it() {
        let r = rig("remembered", true);
        r.until("no core yet", |v| *v == View::NoCore { wanted: true });
        assert!(r.serves().is_empty());
        r.share.follow(&managed(8400, 1));
        r.on(&format!("https://{HOST}"));
        let pid = r.pids()[0];
        r.share.stop();
        assert!(!alive(pid), "quitting ends tailscale serve");
        r.share.set(true);
        std::thread::sleep(Duration::from_millis(300));
        assert_eq!(r.serves().len(), 1, "nothing starts while quitting");
    }

    #[test]
    fn until_tailscale_is_ready_the_share_says_why_and_checks_again() {
        let r = rig("magicdns", false);
        r.fake.put(
            "status.json",
            &status_with(|v| v["CurrentTailnet"]["MagicDNSEnabled"] = json!(false)),
        );
        r.share.follow(&managed(8400, 1));
        let next = Next::link("Open DNS settings", DNS_SETTINGS);
        assert_eq!(
            r.share.view(),
            View::NoMagicDns {
                wanted: false,
                tailnet: desk(),
                next: next.clone()
            }
        );
        assert_eq!(
            r.share.set(true),
            View::NoMagicDns {
                wanted: true,
                tailnet: desk(),
                next
            }
        );
        r.fake.put(
            "status.err",
            "failed to connect to local tailscaled; it doesn't appear to be running",
        );
        let v = r.until("tailscale", |v| matches!(v, View::Tailscale { .. }));
        let View::Tailscale { wanted, tailscale } = v else {
            unreachable!()
        };
        assert!(wanted);
        assert_eq!(tailscale.state, State::NotRunning);
        assert!(r.serves().is_empty());
        r.clear("status.err");
        r.fake.put("status.json", LOGGED_IN);
        r.on(&format!("https://{HOST}"));
    }

    #[test]
    fn a_port_tailscale_left_open_to_funnel_is_not_shared() {
        let r = rig("funnel", false);
        r.fake.put(
            "serve-status.json",
            &json!({"AllowFunnel": {format!("{HOST}:443"): true}}).to_string(),
        );
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        r.on(&format!("https://{HOST}:8443"));
        assert_eq!(r.serves(), ["serve --https=8443 http://127.0.0.1:8400"]);
        let pid = r.pids()[0];
        r.fake.put(
            "serve-status.json",
            &json!({
                "AllowFunnel": {format!("{HOST}:443"): true},
                "Foreground": {"a1b2": {"AllowFunnel": {format!("{HOST}:8443"): true}}}
            })
            .to_string(),
        );
        let (problem, retrying) = trouble(r.until(
            "funnel",
            |v| matches!(v, View::Trouble { problem, .. } if problem.code == "funnel"),
        ));
        assert!(retrying);
        assert!(problem.message.contains("8443"), "{}", problem.message);
        assert!(
            !alive(pid),
            "funnel turned on for the shared port ends the share"
        );
        r.until(
            "ports taken",
            |v| matches!(v, View::Trouble { problem, .. } if problem.code == "ports_taken"),
        );
        assert_eq!(r.serves().len(), 1, "no port open to funnel is shared");
    }

    #[test]
    fn when_what_tailscale_shares_cannot_be_read_nothing_is_shared() {
        let r = rig("unread", false);
        r.fake.put("serve-status.err", "backend error: busy");
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        let (problem, retrying) =
            trouble(r.until("trouble", |v| matches!(v, View::Trouble { .. })));
        assert_eq!(problem.code, "tailscale_refused");
        assert!(retrying);
        assert!(r.serves().is_empty());
        r.clear("serve-status.err");
        r.on(&format!("https://{HOST}"));
    }

    #[test]
    fn a_core_the_app_does_not_run_is_shared_only_while_it_answers() {
        let r = rig("answers", false);
        r.touch("core.down");
        r.share.follow(&local(8317, 1));
        assert_eq!(r.share.view(), View::NoCore { wanted: false });
        r.share.set(true);
        r.until("no core", |v| *v == View::NoCore { wanted: true });
        assert!(r.serves().is_empty());
        r.clear("core.down");
        let url = format!("https://{HOST}");
        r.on(&url);
        assert_eq!(r.serves(), ["serve --https=443 http://127.0.0.1:8317"]);
        let pid = r.pids()[0];
        r.touch("core.down");
        r.until("no core", |v| *v == View::NoCore { wanted: true });
        assert!(!alive(pid), "a core that stops answering ends the share");
        r.clear("core.down");
        r.on(&url);
        r.share.set(false);

        r.touch("core.down");
        r.share.follow(&managed(8400, 2));
        r.share.set(true);
        r.on(&url);
    }

    #[test]
    fn stopping_a_share_that_is_still_starting_waits_for_tailscale_to_answer() {
        let r = rig("slow", false);
        r.touch("serve.slow");
        r.share.follow(&managed(8400, 1));
        r.share.set(true);
        r.until("a serve", |_| r.pids().len() == 1);
        let off = r.share.set(false);
        assert!(matches!(off, View::Off { .. }), "{off:?}");
        assert!(
            !r.fake.dir.join("serve.early-term").exists(),
            "tailscale serve was stopped before it answered"
        );
        assert!(!alive(r.pids()[0]));
    }

    const APP_ROLE: &str = "PLUXY_SHARE_TEST_APP";

    struct Killed(std::process::Child);

    impl Drop for Killed {
        fn drop(&mut self) {
            let _ = self.0.kill();
            let _ = self.0.wait();
        }
    }

    #[test]
    fn the_share_ends_when_the_app_is_killed() {
        if let Some(dir) = std::env::var_os(APP_ROLE) {
            let dir = std::path::PathBuf::from(dir);
            let share = Share::new(
                true,
                hooks(dir.join("bin/tailscale"), dir.join("core.down"), || {}),
                quick(),
            );
            share.follow(&managed(8400, 1));
            let deadline = Instant::now() + Duration::from_secs(10);
            while !matches!(share.view(), View::On { .. }) && Instant::now() < deadline {
                std::thread::sleep(Duration::from_millis(10));
            }
            fs::write(dir.join("app.ready"), "").unwrap();
            loop {
                std::thread::sleep(Duration::from_secs(60));
            }
        }
        let fake = Fake::new("share-killed");
        let app = Killed(
            std::process::Command::new(std::env::current_exe().unwrap())
                .args([
                    "share::tests::running::the_share_ends_when_the_app_is_killed",
                    "--exact",
                    "--test-threads=1",
                ])
                .env(APP_ROLE, &fake.dir)
                .stdin(std::process::Stdio::null())
                .stdout(std::process::Stdio::null())
                .spawn()
                .unwrap(),
        );
        let deadline = Instant::now() + Duration::from_secs(30);
        while !fake.dir.join("app.ready").exists() {
            assert!(Instant::now() < deadline, "the app never shared");
            std::thread::sleep(Duration::from_millis(20));
        }
        let serve: i32 = fs::read_to_string(fake.dir.join("serve.pids"))
            .unwrap()
            .trim()
            .parse()
            .unwrap();
        assert!(alive(serve));
        drop(app);
        let deadline = Instant::now() + Duration::from_secs(5);
        while alive(serve) {
            assert!(
                Instant::now() < deadline,
                "tailscale serve outlived the app that started it"
            );
            std::thread::sleep(Duration::from_millis(20));
        }
    }
}
