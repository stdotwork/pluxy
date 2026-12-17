use super::*;
use std::fs;
use std::io::{BufRead, BufReader, Read, Write};
use std::net::{TcpListener, TcpStream};
use std::process::ExitStatus;
use std::sync::atomic::AtomicUsize;

pub(crate) const LOGGED_IN: &str = r#"{
  "Version": "1.90.6-t0123456789-gabcdef012",
  "TUN": true,
  "BackendState": "Running",
  "HaveNodeKey": true,
  "AuthURL": "",
  "TailscaleIPs": ["100.101.1.2", "fd7a:115c:a1e0::2"],
  "Self": {
    "ID": "nSELF11CNTRL",
    "PublicKey": "nodekey:1111111111111111111111111111111111111111111111111111111111111111",
    "HostName": "desk",
    "DNSName": "desk.tail1234.ts.net.",
    "OS": "linux",
    "UserID": 1001,
    "TailscaleIPs": ["100.101.1.2", "fd7a:115c:a1e0::2"],
    "Addrs": ["192.168.1.5:41641"],
    "CurAddr": "",
    "Relay": "fra",
    "Online": true,
    "ExitNode": false,
    "ExitNodeOption": false,
    "Active": false,
    "PeerAPIURL": ["http://100.101.1.2:46261"],
    "Capabilities": ["https", "funnel", "https://tailscale.com/cap/is-admin"],
    "CapMap": {"funnel": null, "https": null, "https://tailscale.com/cap/is-admin": null},
    "InNetworkMap": true,
    "InMagicSock": false,
    "InEngine": false
  },
  "Health": [],
  "MagicDNSSuffix": "tail1234.ts.net",
  "CurrentTailnet": {
    "Name": "someone@example.com",
    "StableID": "T1234CNTRL",
    "MagicDNSSuffix": "tail1234.ts.net",
    "MagicDNSEnabled": true
  },
  "CertDomains": ["desk.tail1234.ts.net"],
  "Peer": {
    "nodekey:2222222222222222222222222222222222222222222222222222222222222222": {
      "ID": "nLAPTOPCNTRL",
      "HostName": "laptop",
      "DNSName": "laptop.tail1234.ts.net.",
      "OS": "macOS",
      "UserID": 1001,
      "TailscaleIPs": ["fd7a:115c:a1e0::3", "100.90.1.3"],
      "Online": true,
      "Active": true,
      "LastSeen": "0001-01-01T00:00:00Z",
      "InNetworkMap": true
    },
    "nodekey:3333333333333333333333333333333333333333333333333333333333333333": {
      "ID": "nPHONECNTRL",
      "HostName": "phone",
      "DNSName": "phone.tail1234.ts.net.",
      "OS": "iOS",
      "UserID": 1001,
      "TailscaleIPs": ["100.90.1.4"],
      "Online": false,
      "LastSeen": "2026-11-20T08:00:00Z",
      "InNetworkMap": true
    },
    "nodekey:4444444444444444444444444444444444444444444444444444444444444444": {
      "ID": "nBUILDCNTRL",
      "HostName": "Build-Box",
      "DNSName": "build-box.tail1234.ts.net.",
      "OS": "windows",
      "UserID": 1001,
      "TailscaleIPs": ["100.90.1.5"],
      "Online": true,
      "InNetworkMap": true
    }
  },
  "User": {"1001": {"ID": 1001, "LoginName": "someone@example.com", "DisplayName": "Someone"}},
  "ClientVersion": null
}"#;

const LOGGED_OUT: &str = r#"{
  "Version": "1.90.6-t0123456789-gabcdef012",
  "TUN": false,
  "BackendState": "NeedsLogin",
  "AuthURL": "https://login.tailscale.com/a/1a2b3c4d5e6f",
  "TailscaleIPs": null,
  "Self": {
    "ID": "",
    "PublicKey": "nodekey:0000000000000000000000000000000000000000000000000000000000000000",
    "HostName": "desk",
    "DNSName": "",
    "OS": "",
    "UserID": 0,
    "TailscaleIPs": null,
    "Online": false
  },
  "Health": ["You are logged out. The last login error was: none"],
  "MagicDNSSuffix": "",
  "CurrentTailnet": null,
  "CertDomains": null,
  "Peer": null,
  "User": null,
  "ClientVersion": null
}"#;

#[cfg(unix)]
const NOT_RUNNING: &str = "failed to connect to local tailscaled; it doesn't appear to be running (sudo systemctl start tailscaled ?)";

pub(crate) const HOST: &str = "desk.tail1234.ts.net";

pub(crate) fn temp(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!(
        "pluxy-app-tailscale-{name}-{}",
        crate::managed::random_key()
    ));
    fs::create_dir_all(&d).unwrap();
    d
}

fn here() -> Here {
    Here {
        os: Os::this(),
        app: None,
    }
}

fn on(os: Os) -> Here {
    Here { os, app: None }
}

#[test]
fn a_logged_in_status_names_the_tailnet_this_machine_and_its_peers() {
    let s = guide(parse_status(LOGGED_IN.as_bytes()), &here());
    assert_eq!(s.state, State::Running);
    assert_eq!(s.tailnet.as_deref(), Some("someone@example.com"));
    assert_eq!(s.message, "On tailnet someone@example.com as desk.");
    assert!(s.magic_dns);
    assert!(s.https);
    assert_eq!(s.login_url, None);
    let me = s.this_machine.unwrap();
    assert_eq!(me.name, "desk");
    assert_eq!(me.dns_name.as_deref(), Some(HOST));
    assert_eq!(me.ips, ["100.101.1.2", "fd7a:115c:a1e0::2"]);
    let names: Vec<(&str, bool, &str)> = s
        .peers
        .iter()
        .map(|p| (p.name.as_str(), p.online, p.os.as_str()))
        .collect();
    assert_eq!(
        names,
        [
            ("Build-Box", true, "windows"),
            ("laptop", true, "macOS"),
            ("phone", false, "iOS")
        ]
    );
    assert_eq!(
        s.peers[1].dns_name.as_deref(),
        Some("laptop.tail1234.ts.net")
    );
}

#[test]
fn a_logged_out_status_gives_the_sign_in_address_and_no_machines() {
    let s = guide(parse_status(LOGGED_OUT.as_bytes()), &here());
    assert_eq!(s.state, State::LoggedOut);
    assert_eq!(
        s.login_url.as_deref(),
        Some("https://login.tailscale.com/a/1a2b3c4d5e6f")
    );
    assert!(s.message.contains("not signed in"), "{}", s.message);
    assert!(!s.https && !s.magic_dns);
    assert_eq!(s.tailnet, None);
    assert!(s.peers.is_empty());
    assert_eq!(s.this_machine.unwrap().dns_name, None);
}

#[test]
fn every_backend_state_has_its_own_answer() {
    for (backend, want) in [
        ("NoState", State::NotRunning),
        ("InUseOtherUser", State::OtherUser),
        ("NeedsLogin", State::LoggedOut),
        ("NeedsMachineAuth", State::NeedsApproval),
        ("Stopped", State::Stopped),
        ("Starting", State::Starting),
        ("Running", State::Running),
        ("Exploded", State::Unknown),
    ] {
        let s = guide(
            parse_status(format!(r#"{{"BackendState":"{backend}"}}"#).as_bytes()),
            &here(),
        );
        assert_eq!(s.state, want, "{backend}");
        assert!(!s.message.is_empty(), "{backend}");
    }
    assert_eq!(parse_status(b"not json").state, State::Unknown);
}

#[test]
fn without_the_program_tailscale_is_not_installed() {
    let s = status(None);
    assert_eq!(s.state, State::NotInstalled);
    assert_eq!(s.message, "Tailscale is not installed on this computer.");
    let empty = temp("empty");
    assert_eq!(locate(Some(empty.as_os_str()), &[]), None);
    let d = discover(&s, &Probing::standard());
    assert_eq!(d.state, State::NotInstalled);
    assert!(d.machines.is_empty());
    let p = action_preview(None, &here(), Action::SignIn);
    assert_eq!(p.plan, None);
    assert_eq!(p.problem.unwrap().code, "not_installed");
    fs::remove_dir_all(empty).unwrap();
}

#[test]
fn candidates_are_online_peers_by_serve_name_then_address() {
    let s = parse_status(LOGGED_IN.as_bytes());
    let list = candidates(&s.peers, &Probing::standard());
    let got: Vec<(&str, Option<SocketAddr>, Reach)> = list
        .iter()
        .map(|c| (c.url.as_str(), c.pin, c.reach))
        .collect();
    let pin = |s: &str| Some(s.parse::<SocketAddr>().unwrap());
    assert_eq!(
        got,
        [
            (
                "https://build-box.tail1234.ts.net",
                pin("100.90.1.5:443"),
                Reach::Serve
            ),
            (
                "https://build-box.tail1234.ts.net:8443",
                pin("100.90.1.5:8443"),
                Reach::Serve
            ),
            (
                "http://build-box.tail1234.ts.net",
                pin("100.90.1.5:80"),
                Reach::Serve
            ),
            (
                "http://build-box.tail1234.ts.net:8080",
                pin("100.90.1.5:8080"),
                Reach::Serve
            ),
            ("http://100.90.1.5:7589", None, Reach::Direct),
            (
                "https://laptop.tail1234.ts.net",
                pin("100.90.1.3:443"),
                Reach::Serve
            ),
            (
                "https://laptop.tail1234.ts.net:8443",
                pin("100.90.1.3:8443"),
                Reach::Serve
            ),
            (
                "http://laptop.tail1234.ts.net",
                pin("100.90.1.3:80"),
                Reach::Serve
            ),
            (
                "http://laptop.tail1234.ts.net:8080",
                pin("100.90.1.3:8080"),
                Reach::Serve
            ),
            ("http://100.90.1.3:7589", None, Reach::Direct),
        ]
    );
    let v6 = Machine {
        name: "v6".into(),
        dns_name: None,
        ips: vec!["fd7a:115c:a1e0::9".into()],
        os: "linux".into(),
        online: true,
        mullvad: false,
        owner: None,
    };
    let list = candidates(&[v6], &Probing::standard());
    assert_eq!(list.len(), 1);
    assert_eq!(list[0].url, "http://[fd7a:115c:a1e0::9]:7589");
    assert!(Probing::standard().tailscale_only);
}

#[test]
fn the_pool_keeps_order_and_never_runs_more_than_its_cap() {
    const CAP: usize = 4;
    let items: Vec<u64> = (0..23).collect();
    let now = AtomicUsize::new(0);
    let most = AtomicUsize::new(0);
    let inside = (std::sync::Mutex::new(0usize), std::sync::Condvar::new());
    let met = AtomicUsize::new(0);
    let workers = std::sync::Mutex::new(BTreeSet::new());
    let out = pool(&items, CAP, |i| {
        workers
            .lock()
            .unwrap()
            .insert(format!("{:?}", std::thread::current().id()));
        let n = now.fetch_add(1, Ordering::SeqCst) + 1;
        most.fetch_max(n, Ordering::SeqCst);
        if (*i as usize) < CAP {
            let (count, all_in) = &inside;
            let mut c = count.lock().unwrap();
            *c += 1;
            all_in.notify_all();
            let (c, waited) = all_in
                .wait_timeout_while(c, Duration::from_secs(10), |c| *c < CAP)
                .unwrap();
            if !waited.timed_out() && *c >= CAP {
                met.fetch_add(1, Ordering::SeqCst);
            }
        }
        now.fetch_sub(1, Ordering::SeqCst);
        i * 2
    });
    assert_eq!(out, (0..23).map(|i| i * 2).collect::<Vec<_>>());
    assert_eq!(
        met.load(Ordering::SeqCst),
        CAP,
        "the first {CAP} items were all running at once"
    );
    assert!(
        most.load(Ordering::SeqCst) <= CAP,
        "{} ran at once",
        most.load(Ordering::SeqCst)
    );
    assert_eq!(workers.lock().unwrap().len(), CAP, "threads that ran items");
    assert!(pool(&Vec::<u8>::new(), CAP, |_| 1).is_empty());
}

pub(crate) fn answer_once_each(reply: &'static str) -> (u16, std::thread::JoinHandle<()>) {
    let l = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = l.local_addr().unwrap().port();
    let t = std::thread::spawn(move || {
        for s in l.incoming().take(4) {
            let Ok(mut s) = s else { return };
            let mut r = BufReader::new(s.try_clone().unwrap());
            let mut line = String::new();
            while r.read_line(&mut line).is_ok_and(|n| n > 2) {
                line.clear();
            }
            let _ = s.write_all(reply.as_bytes());
        }
    });
    (port, t)
}

pub(crate) const NOT_PLUXY: &str = "HTTP/1.1 401 Unauthorized\r\nContent-Type: application/json\r\nContent-Length: 50\r\nConnection: close\r\n\r\n{\"error\":{\"code\":\"unauthorized\",\"message\":\"nope\"}}";

fn direct(port: u16, limit: Duration) -> (Candidate, Probing) {
    (
        Candidate {
            peer: 0,
            url: format!("http://127.0.0.1:{port}"),
            pin: None,
            reach: Reach::Direct,
        },
        Probing {
            serve_ports: Vec::new(),
            http_serve_ports: Vec::new(),
            direct_ports: vec![port],
            limit,
            at_once: 4,
            tailscale_only: false,
            peers_at_most: PEERS_AT_MOST,
            overall: DISCOVERY_LIMIT,
        },
    )
}

pub(crate) fn start_core_with_key(name: &str) -> (crate::managed::ManagedCore, PathBuf, String) {
    let program = crate::managed::real_core();
    let dir = temp(name);
    let config = crate::managed::ensure_config(&dir).unwrap();
    let key = crate::managed::ManagementKey::of_core(&config)
        .unwrap()
        .current();
    let core = crate::managed::ManagedCore::start(
        std::fs::File::open(&program).unwrap(),
        &program,
        &dir,
        None,
    )
    .unwrap();
    (core, dir, key)
}

fn start_core(name: &str) -> (crate::managed::ManagedCore, PathBuf) {
    let program = crate::managed::real_core();
    let dir = temp(name);
    crate::managed::first_config_on_a_free_port(&dir);
    let core = crate::managed::ManagedCore::start(
        std::fs::File::open(&program).unwrap(),
        &program,
        &dir,
        None,
    )
    .unwrap();
    (core, dir)
}

fn port_of_base(base: &str) -> u16 {
    url::Url::parse(base).unwrap().port().unwrap()
}

#[test]
fn a_probe_tells_a_pluxy_core_from_another_server() {
    let (mut core, dir) = start_core("probe");
    let port = port_of_base(core.base());
    let (c, p) = direct(port, Duration::from_secs(5));
    assert_eq!(probe(&c, &p), Some(true), "the real core");

    let (other, t) = answer_once_each(NOT_PLUXY);
    let (c, p) = direct(other, Duration::from_secs(5));
    assert_eq!(probe(&c, &p), None, "a server that is not pluxy");

    let silent = TcpListener::bind("127.0.0.1:0").unwrap();
    let (c, p) = direct(
        silent.local_addr().unwrap().port(),
        Duration::from_millis(300),
    );
    let began = Instant::now();
    assert_eq!(probe(&c, &p), None, "a server that never answers");
    assert!(
        began.elapsed() < Duration::from_secs(2),
        "{:?}",
        began.elapsed()
    );

    let closed = TcpListener::bind("127.0.0.1:0").unwrap();
    let gone = closed.local_addr().unwrap().port();
    drop(closed);
    let (c, p) = direct(gone, Duration::from_secs(1));
    assert_eq!(probe(&c, &p), None, "nothing listening");

    let mut routed = direct(port, Duration::from_secs(1));
    routed.1.tailscale_only = true;
    assert_eq!(
        probe(&routed.0, &routed.1),
        None,
        "a tailnet-only probe never reaches an address Tailscale does not carry"
    );

    core.stop();
    drop(t);
    fs::remove_dir_all(dir).unwrap();
}

#[test]
fn the_probe_reads_both_answers_a_core_gives_without_a_key() {
    let reply = |status: u16, code: &str, message: &str| Reply {
        status,
        body: None,
        error: Some(crate::client::ApiError {
            code: code.into(),
            message: message.into(),
        }),
        details: None,
        etag: None,
    };
    assert_eq!(
        pluxy_answer(&reply(401, "unauthorized", "missing management key")),
        Some(true)
    );
    assert_eq!(
        pluxy_answer(&reply(403, "remote_disabled", "remote management is off: the management API answers only this machine (management_allow_remote turns on other machines)")),
        Some(false)
    );
    assert_eq!(pluxy_answer(&reply(401, "unauthorized", "nope")), None);
    assert_eq!(
        pluxy_answer(&reply(403, "unauthorized", "missing management key")),
        None
    );
    assert_eq!(
        pluxy_answer(&Reply {
            status: 200,
            body: None,
            error: None,
            details: None,
            etag: None
        }),
        None
    );
}

#[test]
fn discovery_finds_the_pluxy_among_the_tailnet_machines() {
    let (mut core, dir) = start_core("discover");
    let port = port_of_base(core.base());
    let (other, t) = answer_once_each(NOT_PLUXY);
    let silent = TcpListener::bind("127.0.0.1:0").unwrap();
    let mut s = parse_status(LOGGED_IN.as_bytes());
    s.peers = vec![
        Machine {
            name: "box".into(),
            dns_name: None,
            ips: vec!["127.0.0.1".into()],
            os: "linux".into(),
            online: true,
            mullvad: false,
            owner: None,
        },
        Machine {
            name: "asleep".into(),
            dns_name: None,
            ips: vec!["127.0.0.1".into()],
            os: "linux".into(),
            online: false,
            mullvad: false,
            owner: None,
        },
    ];
    let p = Probing {
        serve_ports: Vec::new(),
        http_serve_ports: Vec::new(),
        direct_ports: vec![other, port, silent.local_addr().unwrap().port()],
        limit: Duration::from_millis(500),
        at_once: 3,
        tailscale_only: false,
        peers_at_most: PEERS_AT_MOST,
        overall: DISCOVERY_LIMIT,
    };
    let began = Instant::now();
    let d = discover(&s, &p);
    assert!(
        began.elapsed() < Duration::from_secs(3),
        "{:?}",
        began.elapsed()
    );
    assert_eq!(d.state, State::Running);
    assert_eq!(d.checked, 1, "the offline machine is not probed");
    assert_eq!(
        d.machines,
        [Found {
            name: "box".into(),
            dns_name: None,
            os: "linux".into(),
            ways: vec![Way {
                url: format!("http://127.0.0.1:{port}"),
                reach: Reach::Direct,
                remote_management: true,
            }],
        }]
    );
    assert_eq!(d.message, "1 machine on your tailnet runs pluxy.");
    core.stop();
    drop(t);
    fs::remove_dir_all(dir).unwrap();
}

#[test]
fn ways_put_the_ones_that_can_be_managed_and_serve_first() {
    let s = parse_status(LOGGED_IN.as_bytes());
    let p = Probing::standard();
    let d = discover_with(&s, &p, |c| match c.url.as_str() {
        "https://laptop.tail1234.ts.net" => Some(false),
        "http://100.90.1.3:7589" => Some(true),
        "https://laptop.tail1234.ts.net:8443" => Some(true),
        "http://laptop.tail1234.ts.net:8080" => Some(false),
        "http://build-box.tail1234.ts.net" => Some(true),
        _ => None,
    });
    assert_eq!(d.checked, 2);
    assert_eq!(d.machines.len(), 2);
    let urls =
        |i: usize| -> Vec<&str> { d.machines[i].ways.iter().map(|w| w.url.as_str()).collect() };
    assert_eq!(urls(0), ["http://build-box.tail1234.ts.net"]);
    assert_eq!(d.machines[0].ways[0].reach, Reach::Serve);
    assert_eq!(
        urls(1),
        [
            "https://laptop.tail1234.ts.net:8443",
            "http://100.90.1.3:7589",
            "https://laptop.tail1234.ts.net",
            "http://laptop.tail1234.ts.net:8080"
        ]
    );
}

fn raw_get(base: &str, path: &str, headers: &[(&str, &str)]) -> (u16, String) {
    let addr = base.strip_prefix("http://").unwrap();
    let mut s = TcpStream::connect(addr).unwrap();
    s.set_read_timeout(Some(Duration::from_secs(10))).unwrap();
    let mut req = format!("GET {path} HTTP/1.1\r\nHost: {HOST}\r\nConnection: close\r\n");
    for (k, v) in headers {
        req.push_str(&format!("{k}: {v}\r\n"));
    }
    req.push_str("\r\n");
    s.write_all(req.as_bytes()).unwrap();
    let mut out = String::new();
    s.read_to_string(&mut out).unwrap();
    let status = out
        .split(' ')
        .nth(1)
        .and_then(|c| c.parse().ok())
        .unwrap_or(0);
    let body = out
        .split_once("\r\n\r\n")
        .map(|(_, b)| b.to_string())
        .unwrap_or_default();
    (status, body)
}

#[test]
fn core_treats_a_request_tailscale_serve_forwards_as_remote() {
    let (mut core, dir, key) = start_core_with_key("serve-headers");
    let base = core.base().to_string();
    let bearer = format!("Bearer {key}");
    let serve = [
        ("X-Forwarded-Host", HOST),
        ("X-Forwarded-Proto", "https"),
        ("X-Forwarded-For", "100.90.1.3"),
        ("Tailscale-User-Login", "someone@example.com"),
        ("Tailscale-User-Name", "Someone"),
        ("Tailscale-User-Profile-Pic", ""),
        (
            "Tailscale-Headers-Info",
            "https://tailscale.com/s/serve-headers",
        ),
    ];
    let with_key: Vec<(&str, &str)> = serve
        .iter()
        .copied()
        .chain([("Authorization", bearer.as_str())])
        .collect();

    let (status, _) = raw_get(&base, "/v0/management/status", &[]);
    assert_eq!(status, 401, "this computer without a key");
    let (status, _) = raw_get(
        &base,
        "/v0/management/status",
        &[("Authorization", &bearer)],
    );
    assert_eq!(status, 200, "this computer with the key");

    let (status, body) = raw_get(&base, "/v0/management/status", &serve);
    assert_eq!(status, 403, "{body}");
    assert!(body.contains("remote_disabled"), "{body}");
    let (status, body) = raw_get(&base, "/v0/management/status", &with_key);
    assert_eq!(
        status, 403,
        "the key alone does not let a forwarded request manage a core that answers only this computer: {body}"
    );
    let (status, body) = raw_get(&base, "/v1/models", &serve);
    assert_eq!(status, 401, "the client API wants a client key: {body}");

    let config = dir.join("config.json");
    let mut cfg: Value = serde_json::from_slice(&fs::read(&config).unwrap()).unwrap();
    cfg["management_allow_remote"] = Value::Bool(true);
    fs::write(&config, serde_json::to_vec_pretty(&cfg).unwrap()).unwrap();
    let deadline = Instant::now() + Duration::from_secs(10);
    let mut seen = 0;
    while Instant::now() < deadline {
        seen = raw_get(&base, "/v0/management/status", &serve).0;
        if seen == 401 {
            break;
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    assert_eq!(
        seen, 401,
        "with remote management on, a forwarded request still needs the key"
    );
    let (status, _) = raw_get(&base, "/v0/management/status", &with_key);
    assert_eq!(status, 200, "and the key lets it in");
    core.stop();
    fs::remove_dir_all(dir).unwrap();
}

#[cfg(unix)]
pub(crate) struct Fake {
    pub(crate) dir: PathBuf,
    pub(crate) cli: Cli,
}

#[cfg(unix)]
impl Fake {
    pub(crate) fn new(name: &str) -> Fake {
        use std::os::unix::fs::PermissionsExt;
        let dir = temp(name);
        let bin = dir.join("bin");
        fs::create_dir_all(&bin).unwrap();
        let d = dir.display();
        let host = HOST;
        let script = format!(
            r#"#!/bin/sh
printf '%s\n' "$*" >> '{d}/args'
printf '%s\n' "${{TAILSCALE_BE_CLI:-unset}}" >> '{d}/env'
case "$*" in
  "status --json")
    if [ -f '{d}/status.err' ]; then cat '{d}/status.err' >&2; exit 1; fi
    cat '{d}/status.json' ;;
  "debug prefs") cat '{d}/prefs.json' ;;
  "serve status --json")
    if [ -f '{d}/serve-status.err' ]; then cat '{d}/serve-status.err' >&2; exit 1; fi
    if [ -f '{d}/serve-status.json' ]; then cat '{d}/serve-status.json'; else echo '{{}}'; fi ;;
  "serve --https="*|"serve --http="*)
    echo $$ >> '{d}/serve.pids'
    flag=${{2%%=*}}; port=${{2#*=}}; scheme=${{flag#--}}
    if [ -f "{d}/serve.taken.$port" ]; then echo "500 Internal Server Error: listener already exists for port $port" >&2; exit 1; fi
    if [ -f '{d}/serve.denied' ]; then echo 'Access denied: serve config denied' >&2; exit 1; fi
    if [ -f '{d}/serve.early' ]; then echo 'backend error: something broke' >&2; exit 1; fi
    if [ -f '{d}/serve.silent' ]; then exec sleep 600; fi
    if [ -f '{d}/serve.slow' ]; then trap "echo early >> '{d}/serve.early-term'; exit 143" TERM; sleep 1; trap - TERM; fi
    part=":$port"
    if [ "$scheme:$port" = https:443 ] || [ "$scheme:$port" = http:80 ]; then part=; fi
    printf 'Available within your tailnet:\n\n%s://{host}%s/\n|-- proxy %s\n\nPress Ctrl+C to exit.\n' "$scheme" "$part" "$3"
    while [ ! -f '{d}/serve.end' ]; do sleep 0.05; done
    rm -f '{d}/serve.end' ;;
  "debug localapi POST login-interactive")
    echo '# doing request POST /localapi/v0/login-interactive' >&2
    if [ -f '{d}/login.err' ]; then cat '{d}/login.err'; echo '# Response status 403 Forbidden' >&2; echo '403 Forbidden' >&2; exit 1; fi
    if [ -f '{d}/login.next' ]; then (sleep 0.3; cp '{d}/login.next' '{d}/status.tmp'; mv '{d}/status.tmp' '{d}/status.json') >/dev/null 2>&1 </dev/null & fi ;;
  up)
    echo $$ > '{d}/up.pid'
    if [ -f '{d}/prefs.default' ] && grep -q '"BackendState": *"NeedsLogin"' '{d}/status.json'; then cp '{d}/prefs.default' '{d}/prefs.json'; fi
    if [ -f '{d}/up.err' ]; then cat '{d}/up.err' >&2; exit 1; fi
    if [ -f '{d}/up.next' ]; then cp '{d}/up.next' '{d}/status.tmp'; mv '{d}/status.tmp' '{d}/status.json'; fi
    if [ -f '{d}/up.wait' ]; then exec sleep 30; fi ;;
  *) echo "unexpected: $*" >&2; exit 2 ;;
esac
"#
        );
        let program = bin.join("tailscale");
        fs::write(&program, script).unwrap();
        fs::set_permissions(&program, fs::Permissions::from_mode(0o755)).unwrap();
        let f = Fake {
            cli: Cli::at(program),
            dir,
        };
        f.put("status.json", LOGGED_IN);
        f.put(
            "prefs.json",
            &serde_json::json!({ "OperatorUser": me() }).to_string(),
        );
        f
    }

    pub(crate) fn put(&self, name: &str, text: &str) {
        fs::write(self.dir.join(name), text).unwrap();
    }

    pub(crate) fn calls(&self) -> Vec<String> {
        fs::read_to_string(self.dir.join("args"))
            .unwrap_or_default()
            .lines()
            .map(String::from)
            .collect()
    }
}

#[cfg(unix)]
impl Drop for Fake {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.dir);
    }
}

#[cfg(unix)]
#[test]
fn the_program_is_found_on_path_and_must_be_runnable() {
    use std::os::unix::fs::PermissionsExt;
    let f = Fake::new("locate");
    let empty = f.dir.join("empty");
    let blocked = f.dir.join("blocked");
    fs::create_dir_all(&empty).unwrap();
    fs::create_dir_all(&blocked).unwrap();
    fs::write(blocked.join("tailscale"), "not a program").unwrap();
    fs::set_permissions(blocked.join("tailscale"), fs::Permissions::from_mode(0o644)).unwrap();
    let path = std::env::join_paths([
        PathBuf::from("relative"),
        empty.clone(),
        blocked.clone(),
        f.dir.join("bin"),
    ])
    .unwrap();
    assert_eq!(
        locate(Some(path.as_os_str()), &[]),
        Some(f.dir.join("bin").join("tailscale"))
    );
    let only_empty = std::env::join_paths([empty.clone()]).unwrap();
    assert_eq!(
        locate(
            Some(only_empty.as_os_str()),
            &[f.dir.join("bin").join("tailscale")]
        ),
        Some(f.dir.join("bin").join("tailscale")),
        "a known install place when PATH has none"
    );
    assert_eq!(
        locate(Some(only_empty.as_os_str()), &[blocked.join("tailscale")]),
        None
    );
}

#[cfg(unix)]
#[test]
fn status_comes_from_the_tailscale_program() {
    let f = Fake::new("status");
    let linux = on(Os::Linux);
    let s = status_on(Some(&f.cli), &linux);
    assert_eq!(s.state, State::Running);
    assert_eq!(s.peers.len(), 3);
    assert_eq!(s.next, None);
    f.put("status.json", LOGGED_OUT);
    assert_eq!(status_on(Some(&f.cli), &linux).state, State::LoggedOut);
    f.put("status.err", NOT_RUNNING);
    let s = status_on(Some(&f.cli), &linux);
    assert_eq!(s.state, State::NotRunning);
    assert_eq!(s.next, Some(Next::command(START_SERVICE_COMMAND)));
    f.put("status.err", "something else broke");
    let s = status_on(Some(&f.cli), &linux);
    assert_eq!(s.state, State::Unknown);
    assert!(s.message.contains("something else broke"), "{}", s.message);
    assert_eq!(s.next, Some(Next::refresh()));
    let reads: Vec<String> = f
        .calls()
        .into_iter()
        .filter(|c| c == "status --json")
        .collect();
    assert_eq!(reads, ["status --json"; 4]);
}

#[cfg(unix)]
#[test]
fn a_daemon_that_is_not_running_is_reported_after_the_cli_gives_up_on_it() {
    let (dir, cli) = script(
        "slow-not-running",
        "sleep 5.5\necho 'failed to connect to local tailscaled; it doesn'\\''t appear to be running (sudo systemctl start tailscaled ?)' >&2\nexit 1\n",
    );
    let s = status_on(Some(&cli), &on(Os::Linux));
    assert_eq!(s.state, State::NotRunning, "{}", s.message);
    fs::remove_dir_all(dir).unwrap();
}

#[cfg(unix)]
#[test]
fn a_sign_in_that_never_answers_says_so() {
    let (dir, cli) = script("sign-in-hangs", "exec sleep 30\n");
    let args: Vec<String> = SIGN_IN.map(String::from).to_vec();
    let e = cli
        .ask(&args, &here(), Duration::from_millis(300), |_| true)
        .unwrap_err();
    assert_eq!(e.code, "no_answer", "{}", e.message);
    fs::remove_dir_all(dir).unwrap();
}

#[cfg(unix)]
#[test]
fn a_program_that_hangs_is_stopped() {
    use std::os::unix::fs::PermissionsExt;
    let dir = temp("hang");
    let program = dir.join("tailscale");
    fs::write(&program, "#!/bin/sh\nexec sleep 30\n").unwrap();
    fs::set_permissions(&program, fs::Permissions::from_mode(0o755)).unwrap();
    let began = Instant::now();
    let r = Cli::at(program).run(&["status".into()], Duration::from_millis(300));
    assert!(
        began.elapsed() < Duration::from_secs(5),
        "{:?}",
        began.elapsed()
    );
    let e = r.err().expect("a timeout");
    assert!(e.contains("did not answer"), "{e}");
    fs::remove_dir_all(dir).unwrap();
}

#[cfg(unix)]
pub(crate) fn me() -> String {
    let mut entry: libc::passwd = unsafe { std::mem::zeroed() };
    let mut buf = vec![0 as libc::c_char; 16 << 10];
    let mut found: *mut libc::passwd = std::ptr::null_mut();
    let rc = unsafe {
        libc::getpwuid_r(
            libc::geteuid(),
            &mut entry,
            buf.as_mut_ptr(),
            buf.len(),
            &mut found,
        )
    };
    assert!(rc == 0 && !found.is_null(), "this user has no name");
    unsafe { std::ffi::CStr::from_ptr(entry.pw_name) }
        .to_string_lossy()
        .into_owned()
}

#[cfg(unix)]
pub(crate) fn gone(pid_file: &Path) -> bool {
    let pid: i32 = fs::read_to_string(pid_file)
        .unwrap()
        .trim()
        .parse()
        .unwrap();
    !alive(pid)
}

#[cfg(unix)]
pub(crate) fn alive(pid: i32) -> bool {
    unsafe { libc::kill(pid, 0) == 0 }
}

#[test]
fn on_a_mac_the_cli_comes_before_the_app_that_may_open_a_window() {
    let places = known_places(Os::Mac, None);
    let at = |p: &str| places.iter().position(|x| x == Path::new(p)).unwrap();
    let app = at("/Applications/Tailscale.app/Contents/MacOS/Tailscale");
    assert!(at("/usr/local/bin/tailscale") < app, "{places:?}");
    assert!(at("/opt/homebrew/bin/tailscale") < app, "{places:?}");
    let windows = known_places(Os::Windows, Some(OsStr::new(r"D:\Apps")));
    assert_eq!(
        windows[0],
        Path::new(r"D:\Apps")
            .join("Tailscale")
            .join("tailscale.exe")
    );
}

#[cfg(unix)]
#[test]
fn every_run_asks_for_the_cli_and_never_the_app() {
    let f = Fake::new("be-cli");
    status_on(Some(&f.cli), &here());
    action_preview(Some(&f.cli), &here(), Action::Reconnect);
    let env = fs::read_to_string(f.dir.join("env")).unwrap();
    assert!(!env.is_empty());
    assert!(env.lines().all(|l| l == "1"), "{env}");
}

struct Unwaitable {
    stopped: usize,
    reaped: usize,
}

impl Waiting for Unwaitable {
    fn state(&self) -> Leader {
        Leader::Gone
    }

    fn stop(&mut self) {
        self.stopped += 1;
    }

    fn reap(&mut self) -> std::io::Result<ExitStatus> {
        self.reaped += 1;
        Err(std::io::Error::other("no such child"))
    }
}

#[test]
fn a_child_that_cannot_be_waited_on_is_still_stopped_and_reaped() {
    let mut child = Unwaitable {
        stopped: 0,
        reaped: 0,
    };
    let none = || drain(None::<std::io::Empty>);
    let Err(e) = finish(
        &mut child,
        &none(),
        &none(),
        Duration::from_secs(5),
        &["status".into()],
    ) else {
        panic!("a child that cannot be found finished");
    };
    assert!(e.contains("waiting for tailscale status"), "{e}");
    assert_eq!((child.stopped, child.reaped), (1, 1));
}

#[test]
fn mullvad_exit_nodes_are_never_probed() {
    let mut raw: Value = serde_json::from_str(LOGGED_IN).unwrap();
    raw["Peer"]["nodekey:5555"] = serde_json::json!({
        "HostName": "se-sto-wg-001",
        "DNSName": "se-sto-wg-001.mullvad.ts.net.",
        "OS": "linux",
        "TailscaleIPs": ["100.65.1.1"],
        "Online": true,
        "ExitNodeOption": true,
        "Location": {"Country": "Sweden", "CountryCode": "SE", "City": "Stockholm", "CityCode": "STO", "Priority": 100}
    });
    raw["Peer"]["nodekey:6666"] = serde_json::json!({
        "HostName": "gateway",
        "DNSName": "gateway.tail1234.ts.net.",
        "OS": "linux",
        "TailscaleIPs": ["100.90.1.6"],
        "Online": true,
        "ExitNodeOption": true
    });
    let s = parse_status(raw.to_string().as_bytes());
    let probed: BTreeSet<String> = candidates(&s.peers, &Probing::standard())
        .into_iter()
        .map(|c| s.peers[c.peer].name.clone())
        .collect();
    assert_eq!(
        probed,
        ["Build-Box", "gateway", "laptop"]
            .map(String::from)
            .into_iter()
            .collect::<BTreeSet<_>>()
    );
    let d = discover_with(&s, &Probing::standard(), |_| None);
    assert_eq!(d.checked, 3);
}

#[test]
fn every_state_gives_a_next_step_for_this_os() {
    let with_app = |os| Here {
        os,
        app: Some(PathBuf::from("/Applications/Tailscale.app")),
    };
    let st = |state: State, login: Option<&str>, may_change: bool| Status {
        login_url: login.map(String::from),
        may_change,
        ..plain_status(state, "from tailscale".into())
    };
    let next = |s: Status, h: &Here| guide(s, h).next;
    let sign_in = Some(Next::action("Sign in", Action::SignIn));
    let operator = Some(Next::command(OPERATOR_COMMAND));
    for os in [Os::Linux, Os::Mac, Os::Windows] {
        assert_eq!(
            next(st(State::NotInstalled, None, true), &on(os)),
            Some(Next::link("Get Tailscale", os.download()))
        );
        assert_eq!(next(st(State::LoggedOut, None, true), &on(os)), sign_in);
        assert_eq!(
            next(
                st(
                    State::LoggedOut,
                    Some("https://login.tailscale.com/a/1"),
                    true
                ),
                &on(os)
            ),
            Some(Next::link("Sign in", "https://login.tailscale.com/a/1"))
        );
        assert_eq!(
            next(st(State::NeedsApproval, None, true), &on(os)),
            Some(Next::link("Open the admin console", ADMIN_MACHINES))
        );
        assert_eq!(
            next(st(State::Stopped, None, true), &on(os)),
            Some(Next::action("Turn on Tailscale", Action::Reconnect))
        );
        assert_eq!(
            next(st(State::Starting, None, true), &on(os)),
            Some(Next::refresh())
        );
        assert_eq!(next(st(State::Running, None, true), &on(os)), None);
        let unknown = guide(st(State::Unknown, None, true), &on(os));
        assert_eq!(unknown.message, "from tailscale");
        assert_eq!(unknown.next, Some(Next::refresh()));
    }
    assert_eq!(
        next(st(State::NotRunning, None, true), &with_app(Os::Linux)),
        Some(Next::command(START_SERVICE_COMMAND))
    );
    for os in [Os::Mac, Os::Windows] {
        assert_eq!(
            next(st(State::NotRunning, None, true), &with_app(os)),
            Some(Next::action("Open Tailscale", Action::OpenTailscale))
        );
        assert_eq!(
            next(st(State::NotRunning, None, true), &on(os)),
            Some(Next::link("Get Tailscale", os.download()))
        );
        assert_eq!(
            next(st(State::OtherUser, None, true), &with_app(os)),
            Some(Next::action("Open Tailscale", Action::OpenTailscale))
        );
    }
    assert_eq!(
        next(st(State::LoggedOut, None, false), &on(Os::Linux)),
        operator
    );
    assert_eq!(
        next(st(State::Stopped, None, false), &on(Os::Linux)),
        operator
    );
    for state in [
        State::NotInstalled,
        State::NotRunning,
        State::LoggedOut,
        State::NeedsApproval,
        State::Stopped,
        State::Starting,
        State::OtherUser,
    ] {
        let s = guide(st(state, None, true), &on(Os::Linux));
        assert!(
            !s.message.contains("Open Tailscale"),
            "{state:?}: {}",
            s.message
        );
        assert!(s.next.is_some(), "{state:?}");
    }
    let json = serde_json::to_value(Next::action("Sign in", Action::SignIn)).unwrap();
    assert_eq!(
        json,
        serde_json::json!({"kind": "action", "label": "Sign in", "action": "sign_in", "consent": true})
    );
}

#[cfg(unix)]
#[test]
fn signing_in_asks_for_a_login_and_never_runs_tailscale_up() {
    let f = Fake::new("sign-in");
    let mut out: Value = serde_json::from_str(LOGGED_OUT).unwrap();
    out["AuthURL"] = Value::String(String::new());
    f.put("status.json", &out.to_string());
    let prefs = serde_json::json!({
        "OperatorUser": me(),
        "ExitNodeID": "nExitNode1",
        "AdvertiseRoutes": ["192.168.1.0/24"],
        "RunSSH": true
    })
    .to_string();
    f.put("prefs.json", &prefs);
    f.put(
        "prefs.default",
        &serde_json::json!({ "OperatorUser": me() }).to_string(),
    );
    let s = status_on(Some(&f.cli), &here());
    assert_eq!(s.login_url, None);
    assert_eq!(s.next, Some(Next::action("Sign in", Action::SignIn)));

    let plan = action_preview(Some(&f.cli), &here(), Action::SignIn);
    assert_eq!(plan.problem, None);
    assert_eq!(
        plan.commands,
        ["tailscale debug localapi POST login-interactive"]
    );
    let id = plan.plan.clone().unwrap();
    assert_eq!(
        action_run(Some(&f.cli), &here(), Action::SignIn, "not-the-plan")
            .unwrap_err()
            .code,
        "changed"
    );
    assert!(!f.calls().iter().any(|c| c.contains("login-interactive")));

    f.put("login.next", LOGGED_OUT);
    let after = action_run(Some(&f.cli), &here(), Action::SignIn, &id).unwrap();
    assert_eq!(
        fs::read_to_string(f.dir.join("prefs.json")).unwrap(),
        prefs,
        "signing in changed Tailscale's settings"
    );
    assert_eq!(
        after.next,
        Some(Next::link(
            "Sign in",
            "https://login.tailscale.com/a/1a2b3c4d5e6f"
        ))
    );
    assert!(
        !f.calls().iter().any(|c| c == "up" || c.starts_with("up ")),
        "{:?}",
        f.calls()
    );
}

#[cfg(unix)]
#[test]
fn a_sign_in_tailscale_refuses_says_why() {
    let f = Fake::new("sign-in-refused");
    let mut out: Value = serde_json::from_str(LOGGED_OUT).unwrap();
    out["AuthURL"] = Value::String(String::new());
    f.put("status.json", &out.to_string());
    let id = action_preview(Some(&f.cli), &here(), Action::SignIn)
        .plan
        .unwrap();
    f.put("login.err", "login access denied\n");
    let e = action_run(Some(&f.cli), &here(), Action::SignIn, &id).unwrap_err();
    if cfg!(target_os = "linux") {
        assert_eq!(e.code, "not_operator");
    } else {
        assert_eq!(e.code, "tailscale_refused");
    }
    f.put("login.err", "backend not ready\n");
    let e = action_run(Some(&f.cli), &here(), Action::SignIn, &id).unwrap_err();
    assert_eq!(e.code, "tailscale_refused");
    assert_eq!(
        e.message,
        "Tailscale did not make the change: backend not ready"
    );
}

#[cfg(unix)]
#[test]
fn the_peer_addresses_are_the_other_machines_of_a_running_tailnet() {
    let f = Fake::new("peer-addresses");
    let ip = |s: &str| s.parse::<IpAddr>().unwrap();
    let mut got = peer_addresses(Some(&f.cli));
    got.sort();
    let mut want = [
        "fd7a:115c:a1e0::3",
        "100.90.1.3",
        "100.90.1.4",
        "100.90.1.5",
    ]
    .map(ip);
    want.sort();
    assert_eq!(got, want);
    assert!(!got.contains(&ip("100.101.1.2")), "this computer");
    assert!(!got.contains(&ip("100.64.9.9")));

    let mut stopped: Value = serde_json::from_str(LOGGED_IN).unwrap();
    stopped["BackendState"] = Value::String("Stopped".into());
    f.put("status.json", &stopped.to_string());
    assert!(
        peer_addresses(Some(&f.cli)).is_empty(),
        "a stopped Tailscale"
    );
    f.put("status.json", LOGGED_IN);
    f.put("status.err", NOT_RUNNING);
    assert!(
        peer_addresses(Some(&f.cli)).is_empty(),
        "Tailscale not answering"
    );
    assert!(peer_addresses(None).is_empty(), "Tailscale not installed");
}

#[cfg(unix)]
#[test]
fn turning_tailscale_back_on_runs_a_bare_up_after_consent() {
    let f = Fake::new("reconnect");
    let mut stopped: Value = serde_json::from_str(LOGGED_IN).unwrap();
    stopped["BackendState"] = Value::String("Stopped".into());
    f.put("status.json", &stopped.to_string());
    let plan = action_preview(Some(&f.cli), &here(), Action::Reconnect);
    assert_eq!(plan.commands, ["tailscale up"]);
    assert!(plan.steps[0].contains("with the settings it had before"));
    f.put("up.next", LOGGED_IN);
    let after = action_run(
        Some(&f.cli),
        &here(),
        Action::Reconnect,
        plan.plan.as_deref().unwrap(),
    )
    .unwrap();
    assert_eq!(after.state, State::Running);
    assert_eq!(f.calls().iter().filter(|c| *c == "up").count(), 1);

    let nothing = action_preview(Some(&f.cli), &here(), Action::Reconnect);
    assert_eq!(nothing.plan, None, "already running");
    assert_eq!(nothing.problem, None);
    let signed_in = action_preview(Some(&f.cli), &here(), Action::SignIn);
    assert_eq!(signed_in.plan, None);

    f.put("status.json", LOGGED_OUT);
    let wrong = action_preview(Some(&f.cli), &here(), Action::Reconnect);
    assert_eq!(wrong.plan, None);
    assert_eq!(wrong.problem.unwrap().code, "logged_out");
}

#[cfg(target_os = "linux")]
#[test]
fn without_operator_rights_linux_says_so_before_asking_for_consent() {
    if unsafe { libc::geteuid() } == 0 {
        eprintln!("skipped: root may always change Tailscale");
        return;
    }
    let f = Fake::new("operator");
    f.put("prefs.json", "{}");
    f.put("status.json", LOGGED_OUT);
    let s = status_on(Some(&f.cli), &here());
    assert_eq!(
        s.next,
        Some(Next::link(
            "Sign in",
            "https://login.tailscale.com/a/1a2b3c4d5e6f"
        ))
    );
    let mut out: Value = serde_json::from_str(LOGGED_OUT).unwrap();
    out["AuthURL"] = Value::String(String::new());
    f.put("status.json", &out.to_string());
    let s = status_on(Some(&f.cli), &here());
    assert_eq!(s.next, Some(Next::command(OPERATOR_COMMAND)));
    let plan = action_preview(Some(&f.cli), &here(), Action::SignIn);
    assert_eq!(plan.plan, None);
    assert_eq!(plan.problem.unwrap().code, "not_operator");
    assert!(!f.calls().contains(&"up".to_string()));

    f.put(
        "prefs.json",
        &serde_json::json!({ "OperatorUser": me() }).to_string(),
    );
    assert!(action_preview(Some(&f.cli), &here(), Action::SignIn)
        .plan
        .is_some());
}

#[cfg(unix)]
#[test]
fn a_known_install_place_wins_over_path() {
    let f = Fake::new("place-first");
    let other = Fake::new("place-first-path");
    let path = std::env::join_paths([other.dir.join("bin")]).unwrap();
    assert_eq!(
        locate(
            Some(path.as_os_str()),
            &[f.dir.join("bin").join("tailscale")]
        ),
        Some(f.dir.join("bin").join("tailscale"))
    );
}

#[cfg(unix)]
#[test]
fn the_consent_names_the_program_that_will_run() {
    use std::os::unix::fs::PermissionsExt;
    let f = Fake::new("program");
    let mut stopped: Value = serde_json::from_str(LOGGED_IN).unwrap();
    stopped["BackendState"] = Value::String("Stopped".into());
    f.put("status.json", &stopped.to_string());
    let id = action_preview(Some(&f.cli), &here(), Action::Reconnect)
        .plan
        .unwrap();
    let copy = f.dir.join("bin").join("tailscale-copy");
    fs::copy(f.dir.join("bin").join("tailscale"), &copy).unwrap();
    fs::set_permissions(&copy, fs::Permissions::from_mode(0o755)).unwrap();
    let elsewhere = Cli::at(copy);
    assert_eq!(
        action_run(Some(&elsewhere), &here(), Action::Reconnect, &id)
            .unwrap_err()
            .code,
        "changed"
    );
    let script = f.dir.join("bin").join("tailscale");
    let mut text = fs::read_to_string(&script).unwrap();
    text.push_str("\n# replaced\n");
    fs::write(&script, text).unwrap();
    assert_eq!(
        action_run(Some(&f.cli), &here(), Action::Reconnect, &id)
            .unwrap_err()
            .code,
        "changed"
    );
    assert!(
        !f.calls().iter().any(|c| c.starts_with("up")),
        "{:?}",
        f.calls()
    );
    let action = action_preview(Some(&f.cli), &here(), Action::OpenTailscale);
    assert_eq!(action.problem.unwrap().code, "no_app");
}

#[cfg(unix)]
#[test]
fn tailscale_refusing_an_action_is_reported() {
    let f = Fake::new("action-refused");
    let mut stopped: Value = serde_json::from_str(LOGGED_IN).unwrap();
    stopped["BackendState"] = Value::String("Stopped".into());
    f.put("status.json", &stopped.to_string());
    let id = action_preview(Some(&f.cli), &here(), Action::Reconnect)
        .plan
        .unwrap();
    f.put(
        "up.err",
        "Access denied: prefs write access denied\n\nUse 'sudo tailscale up'.\nTo not require root, use 'sudo tailscale set --operator=$USER' once.",
    );
    let e = action_run(Some(&f.cli), &here(), Action::Reconnect, &id).unwrap_err();
    if cfg!(target_os = "linux") {
        assert_eq!(e.code, "not_operator");
        assert_eq!(e.next, Some(Next::command(OPERATOR_COMMAND)));
    } else {
        assert_eq!(e.code, "tailscale_refused");
    }
    f.put("up.err", "backend error: something broke\nmore detail");
    let e = action_run(Some(&f.cli), &here(), Action::Reconnect, &id).unwrap_err();
    assert_eq!(e.code, "tailscale_refused");
    assert_eq!(
        e.message,
        "Tailscale did not make the change: backend error: something broke"
    );
}

#[cfg(unix)]
fn script(name: &str, body: &str) -> (PathBuf, Cli) {
    use std::os::unix::fs::PermissionsExt;
    let dir = temp(name);
    let program = dir.join("tailscale");
    fs::write(&program, format!("#!/bin/sh\n{body}")).unwrap();
    fs::set_permissions(&program, fs::Permissions::from_mode(0o755)).unwrap();
    (dir, Cli::at(program))
}

#[cfg(unix)]
fn ends_soon(pid_file: &Path) -> bool {
    let deadline = Instant::now() + Duration::from_secs(3);
    while Instant::now() < deadline {
        if gone(pid_file) {
            return true;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    false
}

#[cfg(unix)]
#[test]
fn a_program_that_leaves_a_child_holding_its_output_still_answers_in_time() {
    let (dir, cli) = script("descendant", "sleep 3 &\necho $! > \"$0.pid\"\necho done\n");
    let began = Instant::now();
    let r = cli
        .run(&["status".into()], Duration::from_millis(300))
        .unwrap();
    assert!(
        began.elapsed() < Duration::from_millis(1500),
        "{:?}",
        began.elapsed()
    );
    assert!(r.ok);
    assert_eq!(String::from_utf8_lossy(&r.stdout).trim(), "done");
    assert!(
        ends_soon(&dir.join("tailscale.pid")),
        "the left-behind child was stopped"
    );
    fs::remove_dir_all(dir).unwrap();
}

#[cfg(unix)]
#[test]
fn a_timeout_stops_the_program_and_what_it_started() {
    let (dir, cli) = script(
        "hang-group",
        "sleep 30 &\necho $! > \"$0.pid\"\nexec sleep 30\n",
    );
    let began = Instant::now();
    let e = cli
        .run(&["status".into()], Duration::from_millis(300))
        .err()
        .expect("a timeout");
    assert!(e.contains("did not answer"), "{e}");
    assert!(
        began.elapsed() < Duration::from_secs(2),
        "{:?}",
        began.elapsed()
    );
    assert!(
        ends_soon(&dir.join("tailscale.pid")),
        "the background child was stopped"
    );
    fs::remove_dir_all(dir).unwrap();
}

fn peers(n: usize) -> Vec<Machine> {
    (0..n)
        .map(|i| Machine {
            name: format!("m{i:04}"),
            dns_name: Some(format!("m{i:04}.tail1234.ts.net")),
            ips: vec![format!("100.70.{}.{}", i / 250, i % 250 + 1)],
            os: "linux".into(),
            online: true,
            mullvad: false,
            owner: None,
        })
        .collect()
}

#[test]
fn discovery_probes_at_most_its_share_of_a_big_tailnet() {
    let mut s = parse_status(LOGGED_IN.as_bytes());
    s.peers = peers(1000);
    let probed = AtomicUsize::new(0);
    let d = discover_with(&s, &Probing::standard(), |_| {
        probed.fetch_add(1, Ordering::SeqCst);
        None
    });
    assert_eq!(d.online, 1000);
    assert_eq!(d.checked, PEERS_AT_MOST);
    assert_eq!(probed.load(Ordering::SeqCst), PEERS_AT_MOST * 5);
    assert!(!d.complete);
    assert!(
        d.message.contains("looked at 100 of the 1000"),
        "{}",
        d.message
    );
    let small = discover_with(
        &parse_status(LOGGED_IN.as_bytes()),
        &Probing::standard(),
        |_| None,
    );
    assert!(small.complete);
    assert_eq!((small.checked, small.online), (2, 2));
}

#[test]
fn discovery_stops_at_its_overall_limit() {
    let mut s = parse_status(LOGGED_IN.as_bytes());
    s.peers = peers(40);
    let p = Probing {
        at_once: 2,
        overall: Duration::from_millis(300),
        ..Probing::standard()
    };
    let began = Instant::now();
    let d = discover_with(&s, &p, |_| {
        std::thread::sleep(Duration::from_millis(50));
        None
    });
    assert!(
        began.elapsed() < Duration::from_secs(2),
        "{:?}",
        began.elapsed()
    );
    assert!(!d.complete);
    assert!(d.checked < 40, "{}", d.checked);
}

#[test]
fn a_probe_reads_only_a_small_reply() {
    let padding = " ".repeat(64 << 10);
    let body = format!(
        "{{\"error\":{{\"code\":\"unauthorized\",\"message\":\"missing management key\"}}}}{padding}"
    );
    let reply: &'static str = Box::leak(
        format!(
            "HTTP/1.1 401 Unauthorized\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
            body.len()
        )
        .into_boxed_str(),
    );
    let (big, t) = answer_once_each(reply);
    let (c, p) = direct(big, Duration::from_secs(5));
    assert_eq!(probe(&c, &p), None);
    let small: &'static str = "HTTP/1.1 401 Unauthorized\r\nContent-Type: application/json\r\nContent-Length: 68\r\nConnection: close\r\n\r\n{\"error\":{\"code\":\"unauthorized\",\"message\":\"missing management key\"}}";
    let (port, t2) = answer_once_each(small);
    let (c, p) = direct(port, Duration::from_secs(5));
    assert_eq!(probe(&c, &p), Some(true));
    drop((t, t2));
}
