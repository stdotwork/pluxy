use std::io::{Read, Write};
use std::net::TcpListener;
use std::sync::mpsc;
use std::time::Duration;

fn listen(tx: mpsc::Sender<String>) -> String {
    let l = TcpListener::bind("127.0.0.1:0").unwrap();
    let addr = l.local_addr().unwrap().to_string();
    std::thread::spawn(move || {
        for s in l.incoming() {
            let Ok(mut s) = s else { break };
            let mut buf = [0u8; 4096];
            let n = s.read(&mut buf).unwrap_or(0);
            let _ = tx.send(String::from_utf8_lossy(&buf[..n]).into_owned());
            let _ =
                s.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}");
        }
    });
    addr
}

static PROXY_ENV: std::sync::Mutex<()> = std::sync::Mutex::new(());

fn proxy_everything(proxy: &str) -> std::sync::MutexGuard<'static, ()> {
    let held = PROXY_ENV.lock().unwrap_or_else(|e| e.into_inner());
    for var in [
        "ALL_PROXY",
        "all_proxy",
        "HTTP_PROXY",
        "http_proxy",
        "HTTPS_PROXY",
        "https_proxy",
    ] {
        std::env::set_var(var, format!("http://{proxy}"));
    }
    std::env::remove_var("NO_PROXY");
    std::env::remove_var("no_proxy");
    held
}

#[test]
fn a_loopback_core_is_reached_directly() {
    let (core_tx, core_rx) = mpsc::channel();
    let (proxy_tx, proxy_rx) = mpsc::channel();
    let core = listen(core_tx);
    let proxy = listen(proxy_tx);
    let _env = proxy_everything(&proxy);

    let client = pluxy_app::client::Client::new(&format!("http://{core}"), None);
    let r = client.call("secret-key-for-the-test", "GET", "/status", None);
    assert_eq!(r.status, 200, "{r:?}");
    let got = core_rx
        .recv_timeout(Duration::from_secs(5))
        .expect("core got nothing");
    assert!(got.contains("secret-key-for-the-test"), "{got}");
    assert!(
        proxy_rx.recv_timeout(Duration::from_millis(500)).is_err(),
        "the proxy got the request"
    );
}

#[test]
fn a_pinned_address_goes_through_the_proxy_unless_it_is_on_the_tailnet() {
    let (proxy_tx, proxy_rx) = mpsc::channel();
    let proxy = listen(proxy_tx);
    let _env = proxy_everything(&proxy);
    let on =
        |base: &str, pin: &str| pluxy_app::client::uses_proxy(base, Some(pin.parse().unwrap()));
    assert!(!on("https://laptop.tail1234.ts.net", "100.101.102.103:443"));
    assert!(!on(
        "https://laptop.tail1234.ts.net",
        "[fd7a:115c:a1e0::1]:443"
    ));
    assert!(on("https://core.example.com", "93.184.216.34:443"));

    let client = pluxy_app::client::Client::routed(
        "https://core.example.com",
        None,
        pluxy_app::client::Route {
            pin: Some("93.184.216.34:443".parse().unwrap()),
            tailscale_only: false,
        },
    );
    let _ = client.call("", "GET", "/status", None);
    let got = proxy_rx
        .recv_timeout(Duration::from_secs(5))
        .expect("the proxy got nothing");
    assert!(got.starts_with("CONNECT"), "{got}");
}
