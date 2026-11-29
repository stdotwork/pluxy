use super::*;
use std::fs;
use std::io::{BufRead, BufReader, Write};
use std::net::{TcpListener, TcpStream};
use std::sync::atomic::AtomicUsize;

const LOGGED_IN: &str = r#"{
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

const NOT_RUNNING: &str = "failed to connect to local tailscaled; it doesn't appear to be running (sudo systemctl start tailscaled ?)";

const CORE: &str = "http://127.0.0.1:18400";
const HOST: &str = "desk.tail1234.ts.net";

fn temp(name: &str) -> PathBuf {
    let d = std::env::temp_dir().join(format!(
        "pluxy-app-tailscale-{name}-{}",
        crate::managed::random_key()
    ));
    fs::create_dir_all(&d).unwrap();
    d
}

fn own(managed: bool, remote_management: bool) -> OwnCore {
    OwnCore {
        managed,
        base: Some(CORE.into()),
        remote_management,
    }
}

fn web(port: u16, handlers: &[(&str, &str)]) -> String {
    let h: serde_json::Map<String, Value> = handlers
        .iter()
        .map(|(mount, proxy)| (mount.to_string(), serde_json::json!({ "Proxy": proxy })))
        .collect();
    serde_json::json!({
        "TCP": { port.to_string(): { "HTTPS": true } },
        "Web": { format!("{HOST}:{port}"): { "Handlers": h } },
    })
    .to_string()
}

fn merged(parts: &[String]) -> String {
    let mut out = serde_json::json!({ "TCP": {}, "Web": {} });
    for p in parts {
        let v: Value = serde_json::from_str(p).unwrap();
        for k in ["TCP", "Web", "AllowFunnel"] {
            if let Some(m) = v.get(k).and_then(Value::as_object) {
                let into = out
                    .as_object_mut()
                    .unwrap()
                    .entry(k)
                    .or_insert_with(|| serde_json::json!({}));
                for (key, val) in m {
                    into.as_object_mut()
                        .unwrap()
                        .insert(key.clone(), val.clone());
                }
            }
        }
    }
    out.to_string()
}

#[test]
fn a_logged_in_status_names_the_tailnet_this_machine_and_its_peers() {
    let s = parse_status(LOGGED_IN.as_bytes());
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
    let s = parse_status(LOGGED_OUT.as_bytes());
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
        let s = parse_status(format!(r#"{{"BackendState":"{backend}"}}"#).as_bytes());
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
    let p = preview(None, &own(true, false), true);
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
            ("http://100.90.1.5:8317", None, Reach::Direct),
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
            ("http://100.90.1.3:8317", None, Reach::Direct),
        ]
    );
    let v6 = Machine {
        name: "v6".into(),
        dns_name: None,
        ips: vec!["fd7a:115c:a1e0::9".into()],
        os: "linux".into(),
        online: true,
    };
    let list = candidates(&[v6], &Probing::standard());
    assert_eq!(list.len(), 1);
    assert_eq!(list[0].url, "http://[fd7a:115c:a1e0::9]:8317");
    assert!(Probing::standard().tailscale_only);
}

#[test]
fn the_pool_keeps_order_and_never_runs_more_than_its_cap() {
    let items: Vec<u64> = (0..23).collect();
    let now = AtomicUsize::new(0);
    let most = AtomicUsize::new(0);
    let out = pool(&items, 4, |i| {
        let n = now.fetch_add(1, Ordering::SeqCst) + 1;
        most.fetch_max(n, Ordering::SeqCst);
        std::thread::sleep(Duration::from_millis(15));
        now.fetch_sub(1, Ordering::SeqCst);
        i * 2
    });
    assert_eq!(out, (0..23).map(|i| i * 2).collect::<Vec<_>>());
    assert_eq!(most.load(Ordering::SeqCst), 4);
    assert!(pool(&Vec::<u8>::new(), 4, |_| 1).is_empty());
}

fn answer_once_each(reply: &'static str) -> (u16, std::thread::JoinHandle<()>) {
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

const NOT_PLUXY: &str = "HTTP/1.1 401 Unauthorized\r\nContent-Type: application/json\r\nContent-Length: 50\r\nConnection: close\r\n\r\n{\"error\":{\"code\":\"unauthorized\",\"message\":\"nope\"}}";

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
            direct_ports: vec![port],
            limit,
            at_once: 4,
            tailscale_only: false,
        },
    )
}

fn start_core(name: &str) -> (crate::managed::ManagedCore, PathBuf) {
    let program = crate::managed::real_core();
    let dir = temp(name);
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
            error: None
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
        },
        Machine {
            name: "asleep".into(),
            dns_name: None,
            ips: vec!["127.0.0.1".into()],
            os: "linux".into(),
            online: false,
        },
    ];
    let p = Probing {
        serve_ports: Vec::new(),
        direct_ports: vec![other, port, silent.local_addr().unwrap().port()],
        limit: Duration::from_millis(500),
        at_once: 3,
        tailscale_only: false,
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
        "http://100.90.1.3:8317" => Some(true),
        "https://laptop.tail1234.ts.net:8443" => Some(true),
        _ => None,
    });
    assert_eq!(d.checked, 2);
    assert_eq!(d.machines.len(), 1);
    let urls: Vec<&str> = d.machines[0].ways.iter().map(|w| w.url.as_str()).collect();
    assert_eq!(
        urls,
        [
            "https://laptop.tail1234.ts.net:8443",
            "http://100.90.1.3:8317",
            "https://laptop.tail1234.ts.net"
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
    let (mut core, dir) = start_core("serve-headers");
    let base = core.base().to_string();
    let key = core.key().to_string();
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
    assert_eq!(
        OwnCore::read(true, &config),
        OwnCore {
            managed: true,
            base: Some(base.clone()),
            remote_management: true
        }
    );
    core.stop();
    fs::remove_dir_all(dir).unwrap();
}

#[test]
fn the_own_core_is_shared_only_on_a_loopback_address() {
    let dir = temp("own");
    let config = dir.join("config.json");
    fs::write(&config, r#"{"listen": "127.0.0.1:18400"}"#).unwrap();
    assert_eq!(
        OwnCore::read(false, &config),
        OwnCore {
            managed: false,
            base: Some(CORE.into()),
            remote_management: false
        }
    );
    fs::write(
        &config,
        r#"{"listen": "0.0.0.0:8317", "management_allow_remote": true}"#,
    )
    .unwrap();
    assert_eq!(OwnCore::read(true, &config).base, None);
    assert_eq!(OwnCore::read(true, &dir.join("none.json")).base, None);
    fs::remove_dir_all(dir).unwrap();
}

#[cfg(unix)]
struct Fake {
    dir: PathBuf,
    cli: Cli,
}

#[cfg(unix)]
impl Fake {
    fn new(name: &str) -> Fake {
        use std::os::unix::fs::PermissionsExt;
        let dir = temp(name);
        let bin = dir.join("bin");
        fs::create_dir_all(&bin).unwrap();
        let d = dir.display();
        let script = format!(
            r#"#!/bin/sh
printf '%s\n' "$*" >> '{d}/args'
case "$*" in
  "status --json")
    if [ -f '{d}/status.err' ]; then cat '{d}/status.err' >&2; exit 1; fi
    cat '{d}/status.json' ;;
  "serve status --json") cat '{d}/serve.json' ;;
  serve\ *)
    if [ -f '{d}/serve.err' ]; then cat '{d}/serve.err' >&2; exit 1; fi
    if [ -f '{d}/serve.next' ]; then cp '{d}/serve.next' '{d}/serve.json'; fi ;;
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
        f.put("serve.json", "{}\n");
        f
    }

    fn put(&self, name: &str, text: &str) {
        fs::write(self.dir.join(name), text).unwrap();
    }

    fn calls(&self) -> Vec<String> {
        fs::read_to_string(self.dir.join("args"))
            .unwrap_or_default()
            .lines()
            .map(String::from)
            .collect()
    }

    fn changes(&self) -> Vec<String> {
        self.calls()
            .into_iter()
            .filter(|c| c.starts_with("serve ") && c != "serve status --json")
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
    let s = status(Some(&f.cli));
    assert_eq!(s.state, State::Running);
    assert_eq!(s.peers.len(), 3);
    f.put("status.json", LOGGED_OUT);
    assert_eq!(status(Some(&f.cli)).state, State::LoggedOut);
    f.put("status.err", NOT_RUNNING);
    let s = status(Some(&f.cli));
    assert_eq!(s.state, State::NotRunning);
    assert_eq!(
        s.message,
        "Tailscale is installed but not running. Open Tailscale to start it."
    );
    f.put("status.err", "something else broke");
    let s = status(Some(&f.cli));
    assert_eq!(s.state, State::Unknown);
    assert!(s.message.contains("something else broke"), "{}", s.message);
    assert_eq!(f.calls(), ["status --json"; 4]);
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
#[test]
fn sharing_turns_on_only_after_consent_to_the_exact_plan() {
    let f = Fake::new("share-on");
    let own = own(true, false);
    let before = share(Some(&f.cli), &own);
    assert!(!before.on);
    assert_eq!(before.problem, None);
    assert_eq!(before.core.as_deref(), Some(CORE));

    let plan = preview(Some(&f.cli), &own, true);
    assert_eq!(plan.problem, None);
    assert_eq!(
        plan.address.as_deref(),
        Some("https://desk.tail1234.ts.net")
    );
    assert_eq!(
        plan.commands,
        ["tailscale serve --bg --https=443 http://127.0.0.1:18400"]
    );
    assert_eq!(
        plan.steps[0],
        "pluxy will ask Tailscale to share this pluxy with the devices on someone@example.com, at https://desk.tail1234.ts.net."
    );
    assert!(plan.steps[1].contains("until remote management is on in Settings"));
    assert!(plan.steps.iter().any(|s| s.contains("Funnel stays off")));
    let id = plan.plan.clone().unwrap();
    assert_eq!(preview(Some(&f.cli), &own, true).plan, Some(id.clone()));

    let e = apply(Some(&f.cli), &own, true, "not-the-plan").unwrap_err();
    assert_eq!(e.code, "changed");
    assert!(f.changes().is_empty(), "{:?}", f.changes());

    f.put("serve.next", &web(443, &[("/", CORE)]));
    let after = apply(Some(&f.cli), &own, true, &id).unwrap();
    assert_eq!(
        f.changes(),
        ["serve --bg --https=443 http://127.0.0.1:18400"]
    );
    assert!(after.on);
    assert_eq!(
        after.address.as_deref(),
        Some("https://desk.tail1234.ts.net")
    );
    assert!(!after.on_internet);

    let again = preview(Some(&f.cli), &own, true);
    assert_eq!(again.plan, None, "already on: nothing to do");
    assert!(again.share.on);
    assert_eq!(apply(Some(&f.cli), &own, true, &id).unwrap(), after);
    assert_eq!(f.changes().len(), 1);
}

#[cfg(unix)]
#[test]
fn sharing_uses_another_port_when_443_serves_something_else() {
    let f = Fake::new("share-8443");
    let own = own(true, true);
    f.put("serve.json", &web(443, &[("/", "http://127.0.0.1:3000")]));
    let plan = preview(Some(&f.cli), &own, true);
    assert_eq!(
        plan.commands,
        ["tailscale serve --bg --https=8443 http://127.0.0.1:18400"]
    );
    assert_eq!(
        plan.address.as_deref(),
        Some("https://desk.tail1234.ts.net:8443")
    );
    assert!(plan.steps[1].contains("and the management key to manage it"));
    assert_eq!(
        plan.steps.last().unwrap(),
        "Everything else Tailscale shares from this computer stays as it is."
    );

    f.put(
        "serve.json",
        &merged(&[
            web(443, &[("/", "http://127.0.0.1:3000")]),
            web(8443, &[("/x", "http://127.0.0.1:4000")]),
        ]),
    );
    let plan = preview(Some(&f.cli), &own, true);
    assert_eq!(plan.plan, None);
    assert_eq!(plan.problem.unwrap().code, "ports_taken");
    assert_eq!(
        apply(Some(&f.cli), &own, true, "anything")
            .unwrap_err()
            .code,
        "ports_taken"
    );
    assert!(f.changes().is_empty());
}

#[cfg(unix)]
#[test]
fn a_foreground_serve_keeps_its_port() {
    let f = Fake::new("share-foreground");
    f.put(
        "serve.json",
        &serde_json::json!({ "Foreground": { "abc123": serde_json::from_str::<Value>(&web(443, &[("/", "http://127.0.0.1:3000")])).unwrap() } }).to_string(),
    );
    let plan = preview(Some(&f.cli), &own(true, false), true);
    assert_eq!(
        plan.commands,
        ["tailscale serve --bg --https=8443 http://127.0.0.1:18400"]
    );
}

#[cfg(unix)]
#[test]
fn turning_off_removes_only_what_points_at_this_pluxy() {
    let f = Fake::new("share-off");
    let own = own(true, false);
    let mut cfg: Value = serde_json::from_str(&merged(&[
        web(443, &[("/", CORE), ("/grafana", "http://127.0.0.1:3000")]),
        web(8443, &[("/", "http://127.0.0.1:4000")]),
    ]))
    .unwrap();
    cfg["AllowFunnel"] = serde_json::json!({ format!("{HOST}:443"): true });
    f.put("serve.json", &cfg.to_string());
    let now = share(Some(&f.cli), &own);
    assert!(now.on);
    assert!(now.on_internet, "Funnel was turned on for this address");

    let plan = preview(Some(&f.cli), &own, false);
    assert_eq!(
        plan.commands,
        ["tailscale serve --https=443 --set-path=/ off"]
    );
    assert!(plan.steps[0].starts_with(
        "pluxy will ask Tailscale to stop sharing this pluxy at https://desk.tail1234.ts.net."
    ));
    assert_eq!(
        plan.steps.last().unwrap(),
        "Everything else Tailscale shares from this computer stays as it is."
    );
    f.put(
        "serve.next",
        &merged(&[
            web(443, &[("/grafana", "http://127.0.0.1:3000")]),
            web(8443, &[("/", "http://127.0.0.1:4000")]),
        ]),
    );
    let after = apply(Some(&f.cli), &own, false, plan.plan.as_deref().unwrap()).unwrap();
    assert!(!after.on);
    assert_eq!(f.changes(), ["serve --https=443 --set-path=/ off"]);

    let nothing = preview(Some(&f.cli), &own, false);
    assert_eq!(nothing.plan, None);
    assert!(nothing.commands.is_empty());
}

#[cfg(unix)]
#[test]
fn a_root_that_points_elsewhere_is_not_this_pluxy() {
    let f = Fake::new("share-elsewhere");
    f.put("serve.json", &web(443, &[("/", "http://127.0.0.1:18401")]));
    let own = own(true, false);
    assert!(!share(Some(&f.cli), &own).on);
    assert_eq!(preview(Some(&f.cli), &own, false).plan, None);
    f.put(
        "serve.json",
        &web(443, &[("/", CORE)]).replace(HOST, "other.tail1234.ts.net"),
    );
    assert!(!share(Some(&f.cli), &own).on, "another host name");
}

#[cfg(unix)]
#[test]
fn sharing_says_what_stands_in_its_way() {
    let f = Fake::new("share-blocked");
    let mut no_https: Value = serde_json::from_str(LOGGED_IN).unwrap();
    no_https["Self"]["CapMap"] = serde_json::json!({ "funnel": null });
    no_https["Self"]["Capabilities"] = serde_json::json!([]);
    f.put("status.json", &no_https.to_string());
    let p = preview(Some(&f.cli), &own(true, false), true)
        .problem
        .unwrap();
    assert_eq!(p.code, "https_off");
    assert_eq!(p.url.as_deref(), Some(ADMIN_DNS));

    let mut no_dns: Value = serde_json::from_str(LOGGED_IN).unwrap();
    no_dns["CurrentTailnet"]["MagicDNSEnabled"] = Value::Bool(false);
    f.put("status.json", &no_dns.to_string());
    assert_eq!(
        preview(Some(&f.cli), &own(true, false), true)
            .problem
            .unwrap()
            .code,
        "no_magic_dns"
    );

    f.put("status.json", LOGGED_IN);
    assert_eq!(
        preview(Some(&f.cli), &own(false, false), true)
            .problem
            .unwrap()
            .code,
        "no_own_core"
    );

    f.put("status.json", LOGGED_OUT);
    let p = preview(Some(&f.cli), &own(true, false), true)
        .problem
        .unwrap();
    assert_eq!(p.code, "logged_out");
    assert_eq!(
        p.url.as_deref(),
        Some("https://login.tailscale.com/a/1a2b3c4d5e6f")
    );

    f.put("status.err", NOT_RUNNING);
    assert_eq!(
        share(Some(&f.cli), &own(true, false)).problem.unwrap().code,
        "not_running"
    );
    let off = preview(Some(&f.cli), &own(true, false), false);
    assert_eq!(off.plan, None);
    assert_eq!(off.problem.unwrap().code, "not_running");
    assert!(f.changes().is_empty(), "{:?}", f.changes());
}

#[cfg(unix)]
#[test]
fn tailscale_refusing_the_change_is_reported() {
    let f = Fake::new("share-refused");
    let own = own(true, false);
    let id = preview(Some(&f.cli), &own, true).plan.unwrap();
    f.put(
        "serve.err",
        "Access denied: serve config denied\n\nUse 'sudo tailscale serve --bg --https=443 http://127.0.0.1:18400'.\nTo not require root, use 'sudo tailscale set --operator=$USER' once.",
    );
    let e = apply(Some(&f.cli), &own, true, &id).unwrap_err();
    if cfg!(target_os = "linux") {
        assert_eq!(e.code, "not_operator");
        assert!(e.message.contains("sudo tailscale set --operator=$USER"));
    } else {
        assert_eq!(e.code, "tailscale_refused");
    }
    fs::remove_file(f.dir.join("serve.err")).unwrap();
    let e = apply(Some(&f.cli), &own, true, &id).unwrap_err();
    assert_eq!(e.code, "not_changed", "the fake changed nothing: {e:?}");
}
