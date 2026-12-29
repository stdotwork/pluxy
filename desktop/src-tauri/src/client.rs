use crate::core_identity::{not_this_core, Checked, Identity};
use crate::kept_connection::{Keep, MAX_IDLE, MAX_IDLE_AGE};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};
use std::time::Duration;
use ureq::tls::{Certificate, RootCerts, TlsConfig};

pub const MANAGEMENT: &str = "/v0/management";

const MAX_REPLY: u64 = 16 << 20;
const EVENT_STREAM_STALL: Duration = Duration::from_secs(75);
pub const MAX_BODY: usize = 4 << 20;
pub const MAX_UPLOAD: usize = 512 << 20;

#[derive(Clone, Copy)]
pub enum Payload<'a> {
    Empty,
    Json(&'a Value),
    Gzip(&'a [u8]),
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct ApiError {
    pub code: String,
    pub message: String,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Reply {
    pub status: u16,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub body: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<ApiError>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub details: Option<Box<Value>>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub etag: Option<String>,
}

impl Reply {
    pub fn failed(status: u16, code: &str, message: impl Into<String>) -> Reply {
        Reply {
            status,
            body: None,
            error: Some(ApiError {
                code: code.into(),
                message: message.into(),
            }),
            details: None,
            etag: None,
        }
    }
}

#[derive(Clone)]
pub struct Client {
    base: String,
    agent: ureq::Agent,
    tailscale_only: bool,
    pin: Option<std::net::SocketAddr>,
    seen: Arc<Mutex<Option<std::net::IpAddr>>>,
    tls_done: Arc<AtomicUsize>,
    identity: Identity,
    reply_limit: u64,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Route {
    pub pin: Option<std::net::SocketAddr>,
    pub tailscale_only: bool,
}

#[derive(Debug)]
pub struct NotOverTailscale;

impl std::fmt::Display for NotOverTailscale {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str("Tailscale does not carry the connection to this address")
    }
}

impl std::error::Error for NotOverTailscale {}

#[derive(Debug)]
struct Routed(Route, Arc<Mutex<Option<std::net::IpAddr>>>);

impl ureq::unversioned::resolver::Resolver for Routed {
    fn resolve(
        &self,
        uri: &ureq::http::Uri,
        config: &ureq::config::Config,
        timeout: ureq::unversioned::transport::NextTimeout,
    ) -> Result<ureq::unversioned::resolver::ResolvedSocketAddrs, ureq::Error> {
        use ureq::unversioned::resolver::DefaultResolver;
        let found = match self.0.pin {
            Some(addr) => {
                let mut one = self.empty();
                one.push(addr);
                one
            }
            None => DefaultResolver::default().resolve(uri, config, timeout)?,
        };
        if !self.0.tailscale_only {
            return Ok(found);
        }
        let reading = crate::tailnet::Reading::now();
        let mut carried = self.empty();
        for addr in found.iter() {
            if reading.carries(addr.ip()) {
                carried.push(*addr);
            }
        }
        if let Ok(mut seen) = self.1.lock() {
            *seen = carried.iter().chain(found.iter()).next().map(|a| a.ip());
        }
        if carried.is_empty() {
            return Err(ureq::Error::Io(std::io::Error::other(NotOverTailscale)));
        }
        Ok(carried)
    }
}

pub fn uses_proxy(base: &str, pin: Option<std::net::SocketAddr>) -> bool {
    proxied(base) && !pin.is_some_and(|p| crate::tailnet::in_range(p.ip()))
}

pub fn proxied(base: &str) -> bool {
    let direct =
        url::Url::parse(base).is_ok_and(|u| crate::conn::is_loopback(&u) || u.scheme() == "http");
    !direct && ureq::Proxy::try_from_env().is_some()
}

fn put_allowed(path: &str) -> bool {
    fn part(s: &str) -> bool {
        (1..=64).contains(&s.len())
            && s.bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
    }
    if matches!(
        path,
        "/config"
            | "/theme"
            | "/devices/group"
            | "/alerts"
            | "/spending"
            | "/start-with-computer"
            | "/link/updates"
    ) {
        return true;
    }
    if let Some(provider) = path.strip_prefix("/outages/") {
        return provider
            .strip_suffix("/stand-in")
            .is_some_and(crate::device::valid_id);
    }
    if let Some(name) = path.strip_prefix("/chains/") {
        return !name.is_empty() && !name.contains(['/', '?', '#']);
    }
    let mut parts = path.strip_prefix("/themes/").unwrap_or("").split('/');
    matches!(
        (parts.next(), parts.next(), parts.next()),
        (Some(publisher), Some(name), None) if part(publisher) && part(name)
    )
}

pub fn path_problem(path: &str) -> Option<String> {
    let bad = || Some(format!("bad management path {path}"));
    if !path.starts_with('/') || path.starts_with("//") {
        return bad();
    }
    let bare = path.split('?').next().unwrap_or("");
    if percent_decoded(bare)
        .split(|&b| b == b'/' || b == b'\\')
        .any(|s| s == b"." || s == b"..")
    {
        return bad();
    }
    if !path
        .bytes()
        .all(|b| b.is_ascii_graphic() && b != b'#' && b != b'\\')
    {
        return bad();
    }
    None
}

pub const ROTATE: &str = "/management-key/rotate";

pub fn native_only(path: &str) -> bool {
    let bare = path.split(['?', '#']).next().unwrap_or("");
    percent_decoded(bare)
        .split(|&b| b == b'/')
        .find(|s| !s.is_empty() && *s != b".")
        .is_some_and(|s| s.eq_ignore_ascii_case(b"management-key"))
}

fn percent_decoded(bare: &str) -> Vec<u8> {
    let bytes = bare.as_bytes();
    let mut decoded = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        let hex = |b: u8| (b as char).to_digit(16);
        match (
            bytes[i],
            bytes.get(i + 1).copied().and_then(hex),
            bytes.get(i + 2).copied().and_then(hex),
        ) {
            (b'%', Some(hi), Some(lo)) => {
                decoded.push((hi * 16 + lo) as u8);
                i += 3;
            }
            (b, _, _) => {
                decoded.push(b);
                i += 1;
            }
        }
    }
    decoded
}

pub fn certificates(pem: &[u8]) -> Result<Vec<Certificate<'static>>, String> {
    let mut certs = Vec::new();
    for item in ureq::tls::parse_pem(pem) {
        match item {
            Ok(ureq::tls::PemItem::Certificate(c)) => certs.push(c),
            Ok(_) => {}
            Err(e) => return Err(format!("the certificate file is not PEM: {e}")),
        }
    }
    if certs.is_empty() {
        return Err("the certificate file holds no certificate".into());
    }
    Ok(certs)
}

fn transport_message(error: &ureq::Error) -> String {
    #[cfg(windows)]
    if let ureq::Error::Io(e) = error {
        if let Some(why) = e
            .get_ref()
            .and_then(|e| e.downcast_ref::<core_tcp::NotTheCore>())
        {
            return format!("nothing sent to the app's core: {why}");
        }
    }
    if not_over_tailscale(error) {
        return format!("nothing sent: {NotOverTailscale}");
    }
    if let Some(why) = not_this_core(error) {
        return why.into();
    }
    "core transport failed".into()
}

fn not_over_tailscale(error: &ureq::Error) -> bool {
    matches!(error, ureq::Error::Io(e) if e.get_ref().is_some_and(|e| e.is::<NotOverTailscale>()))
}

#[derive(Debug)]
struct TlsDone(Arc<AtomicUsize>);

impl ureq::unversioned::transport::Connector<Box<dyn ureq::unversioned::transport::Transport>>
    for TlsDone
{
    type Out = Box<dyn ureq::unversioned::transport::Transport>;

    fn connect(
        &self,
        _: &ureq::unversioned::transport::ConnectionDetails,
        chained: Option<Self::Out>,
    ) -> Result<Option<Self::Out>, ureq::Error> {
        if chained.as_ref().is_some_and(|t| t.is_tls()) {
            self.0.fetch_add(1, Ordering::SeqCst);
        }
        Ok(chained)
    }
}

fn connection_cut(e: &std::io::Error) -> bool {
    use std::io::ErrorKind::{ConnectionAborted, ConnectionReset, UnexpectedEof};
    matches!(
        e.kind(),
        ConnectionReset | ConnectionAborted | UnexpectedEof
    )
}

fn transport_kind(error: &ureq::Error, handshaking: bool) -> &'static str {
    if not_over_tailscale(error) {
        return "tailscale";
    }
    if not_this_core(error).is_some() {
        return "other_core";
    }
    match error {
        ureq::Error::Tls(_) | ureq::Error::Rustls(_) | ureq::Error::TlsRequired => "tls",
        ureq::Error::Timeout(_) => "timeout",
        ureq::Error::HostNotFound => "dns",
        ureq::Error::Io(e) => {
            if let Some(inner) = e.get_ref().and_then(|e| e.downcast_ref::<ureq::Error>()) {
                return transport_kind(inner, handshaking);
            }
            if e.kind() == std::io::ErrorKind::InvalidData || (handshaking && connection_cut(e)) {
                "tls"
            } else {
                "io"
            }
        }
        ureq::Error::Protocol(_) => "protocol",
        _ => "unavailable",
    }
}

#[cfg(windows)]
mod core_tcp {
    use std::io::{self, Read, Write};
    use std::net::TcpStream;
    use std::sync::{Arc, Weak};
    use ureq::unversioned::transport::{
        Buffers, ConnectionDetails, Connector, LazyBuffers, NextTimeout, ShutdownHandle, Transport,
    };

    #[derive(Debug)]
    pub(super) struct CoreConnector(pub(super) Arc<crate::owned::Pin>);

    fn refused(why: String) -> ureq::Error {
        ureq::Error::Io(io::Error::new(io::ErrorKind::PermissionDenied, why))
    }

    #[derive(Debug)]
    pub(super) struct NotTheCore(pub(super) String);

    impl std::fmt::Display for NotTheCore {
        fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
            f.write_str(&self.0)
        }
    }

    impl std::error::Error for NotTheCore {}

    fn timed_out(e: io::Error, reason: ureq::Timeout) -> ureq::Error {
        match e.kind() {
            io::ErrorKind::TimedOut | io::ErrorKind::WouldBlock => ureq::Error::Timeout(reason),
            _ => ureq::Error::Io(e),
        }
    }

    impl Connector for CoreConnector {
        type Out = Box<dyn Transport>;

        fn connect(
            &self,
            details: &ConnectionDetails,
            _chained: Option<()>,
        ) -> Result<Option<Self::Out>, ureq::Error> {
            if details.uri.scheme_str() != Some("http") {
                return Err(refused(
                    "the app's core is reached over plain http on this computer only".into(),
                ));
            }
            let wait = details.timeout.not_zero().map(|t| *t);
            let mut last = None;
            let mut stream = None;
            for addr in details.addrs.iter() {
                let tried = match wait {
                    Some(t) => TcpStream::connect_timeout(addr, t),
                    None => TcpStream::connect(addr),
                };
                match tried {
                    Ok(s) => {
                        stream = Some(s);
                        break;
                    }
                    Err(e) => last = Some(e),
                }
            }
            let stream = match (stream, last) {
                (Some(s), _) => s,
                (None, Some(e)) => return Err(timed_out(e, ureq::Timeout::Connect)),
                (None, None) => {
                    return Err(refused("the core's address resolved to nothing".into()))
                }
            };
            if details.config.no_delay() {
                stream.set_nodelay(true)?;
            }
            let (local, peer) = (stream.local_addr()?, stream.peer_addr()?);
            if let Err(why) = crate::managed::accepted_by(self.0.id(), local, peer) {
                eprintln!("pluxy-app: nothing sent to the app's core: {why}");
                return Err(ureq::Error::Io(io::Error::new(
                    io::ErrorKind::PermissionDenied,
                    NotTheCore(why),
                )));
            }
            let stream = Arc::new(stream);
            (details.register_shutdown)(Arc::downgrade(&stream) as Weak<dyn ShutdownHandle>)?;
            Ok(Some(Box::new(CoreStream {
                stream,
                buffers: LazyBuffers::new(
                    details.config.input_buffer_size(),
                    details.config.output_buffer_size(),
                ),
            })))
        }
    }

    struct CoreStream {
        stream: Arc<TcpStream>,
        buffers: LazyBuffers,
    }

    impl std::fmt::Debug for CoreStream {
        fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
            f.debug_struct("CoreStream")
                .field("peer", &self.stream.peer_addr().ok())
                .finish()
        }
    }

    fn left(t: NextTimeout) -> Result<Option<std::time::Duration>, ureq::Error> {
        if t.after.is_zero() {
            return Err(ureq::Error::Timeout(t.reason));
        }
        Ok(t.not_zero().map(|d| *d))
    }

    impl Transport for CoreStream {
        fn buffers(&mut self) -> &mut dyn Buffers {
            &mut self.buffers
        }

        fn transmit_output(
            &mut self,
            amount: usize,
            timeout: NextTimeout,
        ) -> Result<(), ureq::Error> {
            let timeout = timeout.for_write();
            self.stream.set_write_timeout(left(timeout)?)?;
            let output = &self.buffers.output()[..amount];
            (&*self.stream)
                .write_all(output)
                .map_err(|e| timed_out(e, timeout.reason))
        }

        fn await_input(&mut self, timeout: NextTimeout) -> Result<bool, ureq::Error> {
            let timeout = timeout.for_read();
            self.stream.set_read_timeout(left(timeout)?)?;
            let input = self.buffers.input_append_buf();
            let amount = loop {
                match (&*self.stream).read(input) {
                    Ok(n) => break n,
                    Err(e) if e.kind() == io::ErrorKind::Interrupted => continue,
                    Err(e) => return Err(timed_out(e, timeout.reason)),
                }
            };
            self.buffers.input_appended(amount);
            Ok(amount > 0)
        }

        fn is_open(&mut self) -> bool {
            let mut s = &*self.stream;
            if s.set_nonblocking(true).is_err() {
                return false;
            }
            let open =
                matches!(s.read(&mut [0u8]), Err(e) if e.kind() == io::ErrorKind::WouldBlock);
            s.set_nonblocking(false).is_ok() && open
        }
    }
}

impl Client {
    pub fn new(base: &str, certs: Option<Vec<Certificate<'static>>>) -> Client {
        Client::build(base, certs)
    }

    pub fn for_core(base: &str, core: &crate::managed::ManagedCore) -> Result<Client, String> {
        #[cfg(windows)]
        {
            Ok(Client::with_pin(base, core.pin()?))
        }
        #[cfg(not(windows))]
        {
            let _ = core;
            Ok(Client::build(base, None))
        }
    }

    #[cfg(windows)]
    pub(crate) fn with_pin(base: &str, pin: crate::owned::Pin) -> Client {
        use ureq::unversioned::resolver::DefaultResolver;
        Client {
            base: base.trim_end_matches('/').to_string(),
            agent: ureq::Agent::with_parts(
                Client::config(None, proxied(base)),
                core_tcp::CoreConnector(Arc::new(pin)),
                DefaultResolver::default(),
            ),
            tailscale_only: false,
            pin: None,
            seen: Arc::default(),
            tls_done: Arc::default(),
            identity: Identity::default(),
            reply_limit: MAX_REPLY,
        }
    }

    pub fn routed(
        base: &str,
        certs: Option<Vec<Certificate<'static>>>,
        mut route: Route,
    ) -> Client {
        if route == Route::default() {
            return Client::build(base, certs);
        }
        let through_proxy = uses_proxy(base, route.pin);
        if through_proxy {
            route.pin = None;
        }
        let seen = Arc::new(Mutex::new(None));
        let tls_done = Arc::<AtomicUsize>::default();
        let identity = Identity::default();
        Client {
            base: base.trim_end_matches('/').to_string(),
            agent: ureq::Agent::with_parts(
                Client::config(certs, through_proxy),
                Client::connector(&tls_done, &identity),
                Routed(route, seen.clone()),
            ),
            tailscale_only: route.tailscale_only,
            pin: route.pin,
            seen,
            tls_done,
            identity,
            reply_limit: MAX_REPLY,
        }
    }

    fn build(base: &str, certs: Option<Vec<Certificate<'static>>>) -> Client {
        let tls_done = Arc::<AtomicUsize>::default();
        let identity = Identity::default();
        Client {
            base: base.trim_end_matches('/').to_string(),
            agent: ureq::Agent::with_parts(
                Client::config(certs, proxied(base)),
                Client::connector(&tls_done, &identity),
                ureq::unversioned::resolver::DefaultResolver::default(),
            ),
            tailscale_only: false,
            pin: None,
            seen: Arc::default(),
            tls_done,
            identity,
            reply_limit: MAX_REPLY,
        }
    }

    fn connector(
        tls_done: &Arc<AtomicUsize>,
        identity: &Identity,
    ) -> impl ureq::unversioned::transport::Connector {
        use ureq::unversioned::transport::{Connector, DefaultConnector};
        Checked(
            DefaultConnector::default()
                .chain(TlsDone(tls_done.clone()))
                .chain(Keep),
            identity.clone(),
        )
    }

    pub fn checked(self, core_id: Option<String>) -> Client {
        self.identity.check(core_id.filter(|id| !id.is_empty()));
        self
    }

    pub fn known_core(&self) -> Option<String> {
        self.identity.known()
    }

    pub fn met_other_core(&self) -> bool {
        self.identity.refused()
    }

    fn kind(&self, error: &ureq::Error, before: usize) -> &'static str {
        let handshaking =
            self.base.starts_with("https:") && self.tls_done.load(Ordering::SeqCst) == before;
        transport_kind(error, handshaking)
    }

    fn config(
        certs: Option<Vec<Certificate<'static>>>,
        through_proxy: bool,
    ) -> ureq::config::Config {
        let roots = match certs {
            Some(c) => RootCerts::Specific(Arc::new(c)),
            None => RootCerts::WebPki,
        };
        let proxy = if through_proxy {
            ureq::Proxy::try_from_env()
        } else {
            None
        };
        ureq::Agent::config_builder()
            .proxy(proxy)
            .http_status_as_error(false)
            .max_redirects(0)
            .timeout_connect(Some(Duration::from_secs(5)))
            .timeout_global(Some(Duration::from_secs(300)))
            .max_idle_connections(MAX_IDLE)
            .max_idle_connections_per_host(MAX_IDLE)
            .max_idle_age(MAX_IDLE_AGE)
            .user_agent("pluxy-app")
            .tls_config(TlsConfig::builder().root_certs(roots).build())
            .build()
    }

    pub fn reply_limit(mut self, bytes: u64) -> Client {
        self.reply_limit = bytes.min(MAX_REPLY);
        self
    }

    pub fn base(&self) -> &str {
        &self.base
    }

    pub fn tailscale_only(&self) -> bool {
        self.tailscale_only
    }

    pub fn peer(&self) -> Option<std::net::IpAddr> {
        self.pin
            .map(|p| p.ip())
            .or_else(|| self.seen.lock().ok().and_then(|s| *s))
    }

    pub fn call(&self, key: &str, method: &str, path: &str, body: Option<&Value>) -> Reply {
        self.send(key, method, path, Payload::from(body), None)
    }

    pub fn upload(&self, key: &str, path: &str, data: &[u8]) -> Reply {
        self.send(key, "POST", path, Payload::Gzip(data), None)
    }

    pub fn client_key_status(&self, key: &str) -> Result<u16, &'static str> {
        let before = self.tls_done.load(Ordering::SeqCst);
        self.agent
            .get(&format!("{}/v1/models", self.base))
            .config()
            .timeout_global(Some(Duration::from_secs(30)))
            .build()
            .header("Authorization", &format!("Bearer {key}"))
            .call()
            .map(|r| r.status().as_u16())
            .map_err(|e| self.kind(&e, before))
    }

    pub fn core_id(&self) -> Result<String, String> {
        let mut resp = self
            .agent
            .get(&format!("{}/.well-known/pluxy", self.base))
            .config()
            .timeout_global(Some(Duration::from_secs(10)))
            .build()
            .call()
            .map_err(|e| transport_message(&e))?;
        let status = resp.status().as_u16();
        if status != 200 {
            return Err(format!("it answered {status}"));
        }
        let bytes = resp
            .body_mut()
            .with_config()
            .limit(64 * 1024)
            .read_to_vec()
            .map_err(|e| e.to_string())?;
        serde_json::from_slice::<Value>(&bytes)
            .ok()
            .and_then(|v| v.get("core_id")?.as_str().map(str::to_owned))
            .filter(|id| !id.is_empty())
            .ok_or_else(|| "it named no core ID".to_string())
    }

    pub fn call_within(
        &self,
        key: &str,
        method: &str,
        path: &str,
        body: Option<&Value>,
        limit: Duration,
    ) -> Reply {
        self.send(key, method, path, Payload::from(body), Some(limit))
    }

    pub fn open_event_stream(&self, key: &str, path: &str) -> Result<ureq::Body, Reply> {
        self.open_event_stream_within(key, path, EVENT_STREAM_STALL)
    }

    fn open_event_stream_within(
        &self,
        key: &str,
        path: &str,
        stall: Duration,
    ) -> Result<ureq::Body, Reply> {
        if let Some(p) = path_problem(path) {
            return Err(Reply::failed(400, "invalid_request", p));
        }
        let before = self.tls_done.load(Ordering::SeqCst);
        let request = self
            .agent
            .get(&format!("{}{MANAGEMENT}{path}", self.base))
            .config()
            .timeout_global(None)
            .timeout_recv_response(Some(Duration::from_secs(30)))
            .timeout_per_read(Some(stall))
            .build()
            .header("Authorization", &format!("Bearer {key}"))
            .header("Accept", "text/event-stream")
            .header("Accept-Encoding", "identity");
        let mut resp = request
            .call()
            .map_err(|e| Reply::failed(0, self.kind(&e, before), transport_message(&e)))?;
        let status = resp.status().as_u16();
        self.identity.answered(status);
        if (200..300).contains(&status) {
            return Ok(resp.into_body());
        }
        let bytes = resp
            .body_mut()
            .with_config()
            .limit(MAX_REPLY)
            .read_to_vec()
            .unwrap_or_default();
        let error = serde_json::from_slice::<Value>(&bytes)
            .ok()
            .and_then(|j| j.get("error").cloned())
            .and_then(|e| serde_json::from_value::<ApiError>(e).ok());
        Err(Reply {
            status,
            body: None,
            error,
            details: None,
            etag: None,
        })
    }

    pub fn send(
        &self,
        key: &str,
        method: &str,
        path: &str,
        payload: Payload,
        limit: Option<Duration>,
    ) -> Reply {
        self.send_if(key, method, path, payload, limit, None)
    }

    pub fn call_if(
        &self,
        key: &str,
        method: &str,
        path: &str,
        body: Option<&Value>,
        if_match: Option<&str>,
    ) -> Reply {
        self.send_if(key, method, path, Payload::from(body), None, if_match)
    }

    pub fn send_if(
        &self,
        key: &str,
        method: &str,
        path: &str,
        payload: Payload,
        limit: Option<Duration>,
        if_match: Option<&str>,
    ) -> Reply {
        fn within<B>(
            r: ureq::RequestBuilder<B>,
            limit: Option<Duration>,
            key: &str,
            if_match: Option<&str>,
        ) -> ureq::RequestBuilder<B> {
            let r = match limit {
                Some(l) => r.config().timeout_global(Some(l)).build(),
                None => r,
            };
            let r = match if_match {
                Some(tag) => r.header("If-Match", tag),
                None => r,
            };
            let r = r.header("X-Pluxy-Client", "app");
            if key.is_empty() {
                r
            } else {
                r.header("Authorization", &format!("Bearer {key}"))
            }
        }
        if let Some(p) = path_problem(path) {
            return Reply::failed(400, "invalid_request", p);
        }
        if if_match.is_some_and(|tag| !valid_if_match(tag)) {
            return Reply::failed(400, "invalid_request", "bad If-Match value");
        }
        let url = format!("{}{MANAGEMENT}{path}", self.base);
        let before = self.tls_done.load(Ordering::SeqCst);
        let encoded: Option<(std::borrow::Cow<[u8]>, &str)> = match payload {
            Payload::Json(b) => match serde_json::to_vec(b) {
                Ok(v) if v.len() <= MAX_BODY => Some((v.into(), "application/json")),
                Ok(_) => return Reply::failed(413, "too_large", "the request is too large"),
                Err(e) => return Reply::failed(400, "invalid_request", e.to_string()),
            },
            Payload::Gzip(d) if d.len() <= MAX_UPLOAD => Some((d.into(), "application/gzip")),
            Payload::Gzip(_) => return Reply::failed(413, "too_large", "the file is too large"),
            Payload::Empty => None,
        };
        let result = match method {
            "GET" => within(self.agent.get(&url), limit, key, if_match).call(),
            "DELETE" => within(self.agent.delete(&url), limit, key, if_match).call(),
            "POST" | "PATCH" | "PUT" => {
                if method == "PUT" && !put_allowed(path) {
                    return Reply::failed(
                        400,
                        "invalid_request",
                        "The desktop app does not support PUT for this path.",
                    );
                }
                let req = within(
                    if method == "POST" {
                        self.agent.post(&url)
                    } else if method == "PUT" {
                        self.agent.put(&url)
                    } else {
                        self.agent.patch(&url)
                    },
                    limit,
                    key,
                    if_match,
                );
                match encoded {
                    Some((b, content_type)) => {
                        req.header("Content-Type", content_type).send(&b[..])
                    }
                    None => req.send_empty(),
                }
            }
            _ => return Reply::failed(400, "invalid_request", format!("bad method {method}")),
        };
        let mut resp = match result {
            Ok(r) => r,
            Err(e) => return Reply::failed(0, self.kind(&e, before), transport_message(&e)),
        };
        let status = resp.status().as_u16();
        if !key.is_empty() {
            self.identity.answered(status);
        }
        let etag = resp
            .headers()
            .get("etag")
            .and_then(|v| v.to_str().ok())
            .map(str::to_string);
        let bytes = match resp
            .body_mut()
            .with_config()
            .limit(self.reply_limit)
            .read_to_vec()
        {
            Ok(b) => b,
            Err(e) => return Reply::failed(0, "unavailable", format!("reading core's reply: {e}")),
        };
        let json: Option<Value> = if bytes.is_empty() {
            None
        } else {
            serde_json::from_slice(&bytes).ok()
        };
        if (200..300).contains(&status) {
            return Reply {
                status,
                body: json,
                error: None,
                details: None,
                etag,
            };
        }
        let error = json
            .as_ref()
            .and_then(|j| j.get("error"))
            .and_then(|e| serde_json::from_value::<ApiError>(e.clone()).ok());
        Reply {
            status,
            body: None,
            error,
            details: json.map(Box::new),
            etag,
        }
    }
}

fn valid_if_match(tag: &str) -> bool {
    !tag.is_empty() && tag.len() <= 1024 && tag.bytes().all(|b| b == b' ' || b.is_ascii_graphic())
}

impl<'a> From<Option<&'a Value>> for Payload<'a> {
    fn from(body: Option<&'a Value>) -> Self {
        body.map_or(Payload::Empty, Payload::Json)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn paths_stay_under_the_management_api() {
        assert_eq!(path_problem("/status"), None);
        assert_eq!(path_problem("/accounts/a%2Fb?x=1"), None);
        assert_eq!(path_problem("/accounts/a..b%2F...c"), None);
        assert_eq!(path_problem("/logs?q=..%2f"), None);
        for bad in [
            "status",
            "//evil.example/x",
            "/../panel",
            "/a/../../x",
            "/%2e%2e/%2E%2e/public",
            "/a/.%2e/x",
            "/a/%2e/x",
            "/a/./x",
            "/a/..%2fb",
            "/a/..%2Fb",
            "/a/%2e%2e%2fb",
            "/a%2f..%2fb",
            "/a/..%5cb",
            "/a/.%2f/x",
            "/a#frag",
            "/a\\b",
            "/a b",
            "/a\n",
            "",
        ] {
            assert!(path_problem(bad).is_some(), "{bad:?} was allowed");
        }
    }

    #[test]
    fn the_management_key_routes_are_native_only_however_spelled() {
        for path in [
            ROTATE,
            "/management-key/rotate/stage",
            "/management-key/rotate/commit",
            "/management-key/%72otate",
            "/%6Danagement-key/rotate",
            "/%6danagement%2Dkey%2frotate",
            "/Management-Key/rotate/",
            "/management-key/rotate?x=1",
            "//management-key/rotate",
            "/./management-key/rotate",
            "/management-key",
            "/management-key#x",
        ] {
            assert!(native_only(path), "{path:?} was allowed");
        }
        for path in [
            "/status",
            "/client-keys",
            "/config",
            "/management-keys",
            "/x/management-key/rotate",
            "/status?next=/management-key/rotate",
            "/management-key%",
            "",
        ] {
            assert!(!native_only(path), "{path:?} was refused");
        }
    }

    #[test]
    fn a_core_that_cannot_be_reached_is_status_0() {
        let r = Client::new("http://127.0.0.1:1", None).call("k", "GET", "/status", None);
        assert_eq!(r.status, 0);
        assert_eq!(r.error.unwrap().code, "io");
    }

    #[test]
    fn a_cut_connection_is_a_handshake_failure_only_before_the_handshake_completed() {
        use std::io::{Error, ErrorKind};
        let io = |kind: ErrorKind| ureq::Error::Io(Error::from(kind));
        for kind in [
            ErrorKind::ConnectionReset,
            ErrorKind::ConnectionAborted,
            ErrorKind::UnexpectedEof,
        ] {
            assert_eq!(transport_kind(&io(kind), true), "tls", "{kind:?}");
            assert_eq!(transport_kind(&io(kind), false), "io", "{kind:?}");
        }
        for kind in [
            ErrorKind::ConnectionRefused,
            ErrorKind::BrokenPipe,
            ErrorKind::PermissionDenied,
            ErrorKind::NotConnected,
        ] {
            assert_eq!(transport_kind(&io(kind), true), "io", "{kind:?}");
        }
        assert_eq!(transport_kind(&io(ErrorKind::InvalidData), false), "tls");
    }

    #[test]
    fn an_event_stream_that_goes_quiet_ends_instead_of_blocking_the_reader() {
        use std::io::Write;
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let (release, held) = std::sync::mpsc::channel::<()>();
        let server = std::thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            stream
                .write_all(
                    b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\
                      Transfer-Encoding: chunked\r\n\r\n",
                )
                .unwrap();
            let frame = b"data: {\"id\":0}\n\n";
            write!(stream, "{:x}\r\n", frame.len()).unwrap();
            stream.write_all(frame).unwrap();
            stream.write_all(b"\r\n").unwrap();
            let _ = held.recv();
        });
        let body = Client::new(&format!("http://{addr}"), None)
            .open_event_stream_within("k", "/events", Duration::from_millis(300))
            .unwrap();
        let started = std::time::Instant::now();
        let mut seen = 0;
        let why = crate::core_events::pump_event_stream(
            body.into_reader(),
            || false,
            |_| {
                seen += 1;
                true
            },
        );
        let waited = started.elapsed();
        drop(release);
        server.join().unwrap();
        assert_eq!(seen, 1);
        assert!(why.is_some_and(|w| w != "stopped"));
        assert!(waited >= Duration::from_millis(250), "{waited:?}");
        assert!(waited < Duration::from_secs(5), "{waited:?}");
    }

    #[test]
    fn https_to_a_server_that_resets_the_handshake_is_a_tls_failure() {
        fn resetter() -> String {
            let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
            let addr = listener.local_addr().unwrap();
            std::thread::spawn(move || {
                let (stream, _) = listener.accept().unwrap();
                let mut byte = [0];
                while matches!(stream.peek(&mut byte), Ok(0)) {}
                drop(stream);
            });
            addr.to_string()
        }
        let r =
            Client::new(&format!("https://{}", resetter()), None).call("", "GET", "/status", None);
        assert_eq!(r.status, 0);
        assert_eq!(r.error.unwrap().code, "tls");
        let r =
            Client::new(&format!("http://{}", resetter()), None).call("", "GET", "/status", None);
        assert_eq!(r.status, 0);
        assert_eq!(r.error.unwrap().code, "io");
    }

    #[cfg(windows)]
    #[test]
    fn a_core_client_sends_only_on_connections_the_core_accepted() {
        use std::io::{Read, Write};
        for bind in ["127.0.0.1:0", "[::1]:0"] {
            let listener = std::net::TcpListener::bind(bind).unwrap();
            let addr = listener.local_addr().unwrap();
            let server = std::thread::spawn(move || {
                let mut got = Vec::new();
                for _ in 0..2 {
                    let (mut s, _) = listener.accept().unwrap();
                    s.set_read_timeout(Some(Duration::from_secs(5))).unwrap();
                    let mut head = Vec::new();
                    let mut buf = [0u8; 4096];
                    while let Ok(n @ 1..) = s.read(&mut buf) {
                        head.extend_from_slice(&buf[..n]);
                        if head.windows(4).any(|w| w == b"\r\n\r\n") {
                            s.write_all(b"HTTP/1.1 200 OK\r\ncontent-length: 2\r\nconnection: close\r\n\r\n{}")
                                .unwrap();
                            break;
                        }
                    }
                    got.push(head.len());
                }
                got
            });
            let base = format!("http://{addr}");
            let other = crate::owned::Pin::this_process_as(4);
            let refused = Client::with_pin(&base, other).call("k", "GET", "/status", None);
            let this = crate::owned::Pin::this_process_as(std::process::id());
            let taken = Client::with_pin(&base, this).call("k", "GET", "/status", None);
            let got = server.join().unwrap();
            assert_eq!(refused.status, 0, "{bind}: {refused:?}");
            let error = refused.error.unwrap();
            assert_eq!(error.code, "io", "{bind}");
            assert!(
                error
                    .message
                    .starts_with("nothing sent to the app's core: ")
                    && error.message.contains(&format!(
                        "was accepted by process {}, not the core (4)",
                        std::process::id()
                    )),
                "{bind}: {}",
                error.message
            );
            assert_eq!(
                got[0], 0,
                "{bind}: the request went to a listener not the core's"
            );
            assert_eq!(taken.status, 200, "{bind}: {taken:?}");
            assert!(got[1] > 0, "{bind}");
        }
    }

    fn answer_once(
        status_line: &'static str,
        reply: &'static str,
    ) -> (String, std::thread::JoinHandle<(String, Vec<u8>)>) {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let server = std::thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            stream
                .set_read_timeout(Some(Duration::from_secs(5)))
                .unwrap();
            let mut got = Vec::new();
            let mut buf = [0u8; 4096];
            let split = loop {
                if let Some(at) = got.windows(4).position(|w| w == b"\r\n\r\n") {
                    break at + 4;
                }
                let n = stream.read(&mut buf).unwrap();
                assert!(n > 0, "the request ended before its head did");
                got.extend_from_slice(&buf[..n]);
            };
            let head = String::from_utf8(got[..split].to_vec()).unwrap();
            let length: usize = head
                .lines()
                .find_map(|l| {
                    l.to_ascii_lowercase()
                        .strip_prefix("content-length: ")?
                        .parse()
                        .ok()
                })
                .unwrap_or(0);
            while got.len() < split + length {
                let n = stream.read(&mut buf).unwrap();
                assert!(n > 0, "the request ended before its body did");
                got.extend_from_slice(&buf[..n]);
            }
            write!(
                stream,
                "HTTP/1.1 {status_line}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{reply}",
                reply.len()
            )
            .unwrap();
            (head, got[split..split + length].to_vec())
        });
        (base, server)
    }

    #[test]
    fn a_failed_reply_keeps_the_whole_json_body_as_details() {
        let reply = r#"{"error":{"code":"unverified","message":"not verified"},"gate":{"kinds":["provider"]}}"#;
        let (base, server) = answer_once("409 Conflict", reply);
        let r = Client::new(&base, None).call("k", "POST", "/packages/install", None);
        server.join().unwrap();
        assert_eq!(r.status, 409);
        assert_eq!(r.body, None);
        assert_eq!(r.error.unwrap().code, "unverified");
        assert_eq!(
            r.details.map(|d| *d),
            Some(serde_json::json!({
                "error": {"code": "unverified", "message": "not verified"},
                "gate": {"kinds": ["provider"]},
            }))
        );
        let serialized = serde_json::to_value(Reply::failed(400, "x", "y")).unwrap();
        assert!(serialized.get("details").is_none());
    }

    #[test]
    fn a_successful_reply_has_no_details() {
        let (base, server) = answer_once("200 OK", r#"{"ok":true}"#);
        let r = Client::new(&base, None).call("k", "GET", "/status", None);
        server.join().unwrap();
        assert_eq!(r.body, Some(serde_json::json!({"ok": true})));
        assert_eq!(r.details, None);
    }

    #[test]
    fn an_upload_sends_the_bytes_as_gzip() {
        let data: Vec<u8> = (0..=255u8).cycle().take(100_000).collect();
        let (base, server) = answer_once("200 OK", r#"{"id":"p"}"#);
        let r = Client::new(&base, None).upload("k", "/packages/upload?enable=true", &data);
        let (head, body) = server.join().unwrap();
        assert!(
            head.starts_with("POST /v0/management/packages/upload?enable=true HTTP/1.1\r\n"),
            "{head}"
        );
        let head = head.to_ascii_lowercase();
        assert!(
            head.contains("content-type: application/gzip\r\n"),
            "{head}"
        );
        assert!(head.contains("authorization: bearer k\r\n"), "{head}");
        assert_eq!(body, data);
        assert_eq!(r.status, 200);
        assert_eq!(r.body, Some(serde_json::json!({"id": "p"})));
    }

    #[test]
    fn a_refused_upload_keeps_details_and_a_bad_path_sends_nothing() {
        let (base, server) = answer_once(
            "409 Conflict",
            r#"{"error":{"code":"unverified","message":"m"},"gate":{}}"#,
        );
        let c = Client::new(&base, None);
        let r = c.upload("k", "/packages/upload", b"x");
        server.join().unwrap();
        assert_eq!(r.status, 409);
        assert!(r.details.is_some_and(|d| d.get("gate").is_some()));
        let refused = Client::new("http://127.0.0.1:1", None).upload("k", "/../panel", b"x");
        assert_eq!(refused.status, 400);
    }

    #[test]
    fn settings_and_stand_in_puts_reach_the_core() {
        use serde_json::json;

        for (path, body) in [
            ("/alerts", json!({"revision": 0, "rules": {"low": 20}})),
            ("/spending", json!({"revision": 1, "limits": []})),
            ("/start-with-computer", json!({"on": true})),
            ("/link/updates", json!({"home_id": "home", "allow": false})),
            (
                "/outages/example.org/model-1/stand-in",
                json!({"model": "fake-model"}),
            ),
        ] {
            let (base, server) = answer_once("200 OK", "{}");
            let reply = Client::new(&base, None).call("k", "PUT", path, Some(&body));
            assert_eq!(reply.status, 200, "{path}: {reply:?}");
            let (head, bytes) = server.join().unwrap();
            assert!(
                head.starts_with(&format!("PUT /v0/management{path} HTTP/1.1\r\n")),
                "{head}"
            );
            assert_eq!(serde_json::from_slice::<Value>(&bytes).unwrap(), body);
        }
    }

    #[test]
    fn bad_methods_and_pem_are_refused() {
        let c = Client::new("http://127.0.0.1:1", None);
        assert_eq!(c.call("k", "PUT", "/status", None).status, 400);
        for path in [
            "/themes",
            "/themes/t3",
            "/themes/t3/a/b",
            "/themes/T3/night",
            "/themes/t3/",
            "/themes//night",
            "/themes/t3/..",
            "/themes/t3/a.b",
            "/themes/t3/a_b",
            "/themes/t3/a%2fb",
            "/themes/t3/%2e%2e",
            "/themes/t3/night?x=1",
            "/themes/t3/n\u{e9}",
            "/theme/x",
            "/theme?x=1",
            "/config?x=1",
            "/devices",
            "/devices/group/member",
            "/devices/group?x=1",
            "/chains/",
            "/chains",
            "/chains/a/b",
            "/chains/a?x=1",
            "/alerts/test",
            "/spending?x=1",
            "/start-with-computer/",
            "/link/updates/now",
            "/outages/test/alpha",
            "/outages/test/stand-in",
            "/outages/test/alpha/beta/stand-in",
            "/outages//alpha/stand-in",
            "/outages/test//stand-in",
            "/outages/Test/alpha/stand-in",
            "/outages/test/-alpha/stand-in",
            "/outages/test/alpha%2Fbeta/stand-in",
            "/outages/test/alpha/stand-in?x=1",
        ] {
            assert!(!put_allowed(path), "{path}");
            assert_eq!(c.call("k", "PUT", path, None).status, 400, "{path}");
        }
        let long = "a".repeat(65);
        assert!(!put_allowed(&format!("/themes/{long}/night")));
        assert!(!put_allowed(&format!("/themes/t3/{long}")));
        assert!(put_allowed(&format!("/themes/t3/{}", "a".repeat(64))));
        assert_eq!(c.call("k", "PUT", "/theme", None).status, 0);
        assert_eq!(c.call("k", "PUT", "/themes/t3/nightfall", None).status, 0);
        for path in [
            "/config",
            "/devices/group",
            "/theme",
            "/themes/t3/nightfall",
            "/themes/a-1/b-2",
            "/chains/claude-sonnet-5-5",
            "/chains/openai%2Fgpt-6",
        ] {
            assert!(put_allowed(path), "{path}");
        }
        assert_eq!(c.call("k", "TRACE", "/config", None).status, 400);
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let server = std::thread::spawn(move || {
            use std::io::{Read, Write};
            let (mut stream, _) = listener.accept().unwrap();
            stream
                .set_read_timeout(Some(Duration::from_secs(5)))
                .unwrap();
            let mut head = Vec::new();
            let mut byte = [0];
            while !head.ends_with(b"\r\n\r\n") {
                stream.read_exact(&mut byte).unwrap();
                head.push(byte[0]);
            }
            assert!(head.starts_with(b"PUT /v0/management/config HTTP/1.1\r\n"));
            stream.write_all(b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}").unwrap();
        });
        let put = Client::new(&format!("http://{addr}"), None).call("k", "PUT", "/config", None);
        assert_eq!(put.status, 200);
        server.join().unwrap();
        assert!(certificates(b"not a pem").is_err());
    }

    #[test]
    fn a_call_sends_if_match_and_reads_the_etag_of_any_reply() {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let server = std::thread::spawn(move || {
            let mut heads = Vec::new();
            for _ in 0..3 {
                let (mut stream, _) = listener.accept().unwrap();
                stream
                    .set_read_timeout(Some(Duration::from_secs(5)))
                    .unwrap();
                let mut head = Vec::new();
                let mut byte = [0];
                while !head.ends_with(b"\r\n\r\n") {
                    stream.read_exact(&mut byte).unwrap();
                    head.push(byte[0]);
                }
                let head = String::from_utf8(head).unwrap();
                let stale =
                    head.contains("if-match: \"old\"") || head.contains("If-Match: \"old\"");
                heads.push(head);
                let reply: &[u8] = if stale {
                    b"HTTP/1.1 412 Precondition Failed\r\nETag: \"new\"\r\nContent-Type: application/json\r\nContent-Length: 52\r\nConnection: close\r\n\r\n{\"error\":{\"code\":\"conflict\",\"message\":\"it changed\"}}"
                } else {
                    b"HTTP/1.1 200 OK\r\nETag: \"v1\"\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}"
                };
                stream.write_all(reply).unwrap();
            }
            heads
        });
        let c = Client::new(&format!("http://{addr}"), None);
        let read = c.call_if("k", "GET", "/chains", None, None);
        assert_eq!((read.status, read.etag.as_deref()), (200, Some("\"v1\"")));
        let stale = c.call_if("k", "PUT", "/config", None, Some("\"old\""));
        assert_eq!(stale.status, 412);
        assert_eq!(stale.error.map(|e| e.code), Some("conflict".to_string()));
        assert_eq!(stale.etag.as_deref(), Some("\"new\""));
        let kept = c.call_if("k", "DELETE", "/client-keys/a", None, Some("\"v1\""));
        assert_eq!(kept.status, 200);
        let heads = server.join().unwrap();
        let has = |head: &str| head.to_ascii_lowercase().contains("if-match:");
        assert!(!has(&heads[0]), "{}", heads[0]);
        assert!(
            heads[1]
                .to_ascii_lowercase()
                .contains("if-match: \"old\"\r\n"),
            "{}",
            heads[1]
        );
        assert!(
            heads[2]
                .to_ascii_lowercase()
                .contains("if-match: \"v1\"\r\n"),
            "{}",
            heads[2]
        );
    }

    #[test]
    fn an_if_match_that_is_not_a_header_value_is_refused_before_anything_is_sent() {
        let c = Client::new("http://127.0.0.1:1", None);
        for bad in ["", "a\r\nX: y", "\"é\""] {
            let r = c.call_if("k", "DELETE", "/chains/a", None, Some(bad));
            assert_eq!(
                (r.status, r.error.map(|e| e.code)),
                (400, Some("invalid_request".to_string())),
                "{bad:?}"
            );
        }
    }

    #[test]
    fn a_reply_with_no_etag_serializes_without_one() {
        let serialized = serde_json::to_value(Reply::failed(400, "x", "y")).unwrap();
        assert!(serialized.get("etag").is_none());
        let tagged = Reply {
            etag: Some("\"v\"".into()),
            ..Reply::failed(412, "x", "y")
        };
        assert_eq!(serde_json::to_value(tagged).unwrap()["etag"], "\"v\"");
    }

    type Answer = Arc<dyn Fn(&str) -> Vec<u8> + Send + Sync>;

    fn bind_once_free(at: &str) -> std::net::TcpListener {
        let deadline = std::time::Instant::now() + Duration::from_secs(10);
        loop {
            match std::net::TcpListener::bind(at) {
                Err(e)
                    if e.kind() == std::io::ErrorKind::AddrInUse
                        && std::time::Instant::now() < deadline =>
                {
                    std::thread::sleep(Duration::from_millis(5))
                }
                bound => return bound.unwrap(),
            }
        }
    }

    struct CountingCore {
        addr: std::net::SocketAddr,
        opened: Arc<AtomicUsize>,
        requests: Arc<AtomicUsize>,
        open: Arc<Mutex<Vec<std::net::TcpStream>>>,
        stop: Arc<std::sync::atomic::AtomicBool>,
        accepting: std::thread::JoinHandle<()>,
    }

    impl CountingCore {
        fn start(at: &str, answer: Answer) -> CountingCore {
            use std::io::{Read, Write};
            let listener = bind_once_free(at);
            let addr = listener.local_addr().unwrap();
            let opened = Arc::<AtomicUsize>::default();
            let requests = Arc::<AtomicUsize>::default();
            let open = Arc::<Mutex<Vec<std::net::TcpStream>>>::default();
            let stop = Arc::<std::sync::atomic::AtomicBool>::default();
            let accepting = {
                let (opened, requests) = (opened.clone(), requests.clone());
                let (open, stop) = (open.clone(), stop.clone());
                std::thread::spawn(move || {
                    for stream in listener.incoming() {
                        if stop.load(Ordering::SeqCst) {
                            break;
                        }
                        let mut stream = stream.unwrap();
                        opened.fetch_add(1, Ordering::SeqCst);
                        open.lock().unwrap().push(stream.try_clone().unwrap());
                        let (requests, answer) = (requests.clone(), answer.clone());
                        std::thread::spawn(move || {
                            let mut head = Vec::new();
                            let mut byte = [0];
                            while matches!(stream.read(&mut byte), Ok(1)) {
                                head.push(byte[0]);
                                if head.ends_with(b"\r\n\r\n") {
                                    requests.fetch_add(1, Ordering::SeqCst);
                                    let reply = answer(&String::from_utf8_lossy(&head));
                                    head.clear();
                                    if reply.is_empty() || stream.write_all(&reply).is_err() {
                                        let _ = stream.shutdown(std::net::Shutdown::Both);
                                        break;
                                    }
                                }
                            }
                        });
                    }
                })
            };
            CountingCore {
                addr,
                opened,
                requests,
                open,
                stop,
                accepting,
            }
        }

        fn client(&self) -> Client {
            Client::new(&format!("http://{}", self.addr), None)
        }

        fn opened(&self) -> usize {
            self.opened.load(Ordering::SeqCst)
        }

        fn stop(self) -> std::net::SocketAddr {
            self.stop.store(true, Ordering::SeqCst);
            for stream in self.open.lock().unwrap().drain(..) {
                let _ = stream.shutdown(std::net::Shutdown::Both);
            }
            let _ = std::net::TcpStream::connect(self.addr);
            self.accepting.join().unwrap();
            self.addr
        }
    }

    fn json_reply(headers: &str, body: &[u8]) -> Vec<u8> {
        let mut reply = format!(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n{headers}Content-Length: {}\r\n\r\n",
            body.len()
        )
        .into_bytes();
        reply.extend_from_slice(body);
        reply
    }

    fn gzip(data: &[u8]) -> Vec<u8> {
        use std::io::Write;
        let mut z = flate2::write::GzEncoder::new(Vec::new(), flate2::Compression::default());
        z.write_all(data).unwrap();
        z.finish().unwrap()
    }

    const PAGE: usize = 9;

    fn answer_a_page_at_once() -> Answer {
        let together = std::sync::Barrier::new(PAGE);
        Arc::new(move |_| {
            together.wait();
            json_reply("", b"{}")
        })
    }

    fn load_page(client: &Client) {
        std::thread::scope(|s| {
            for _ in 0..PAGE {
                s.spawn(|| {
                    let r = client.call("k", "GET", "/status", None);
                    assert_eq!(r.status, 200, "{r:?}");
                });
            }
        });
    }

    #[test]
    fn a_second_page_opens_no_new_connection() {
        let core = CountingCore::start("127.0.0.1:0", answer_a_page_at_once());
        let client = core.client();
        load_page(&client);
        assert_eq!(core.opened(), PAGE);
        load_page(&client);
        assert_eq!(core.opened(), PAGE);
    }

    #[test]
    fn a_page_loads_after_core_restarted_on_the_same_address() {
        let core = CountingCore::start("127.0.0.1:0", answer_a_page_at_once());
        let client = core.client();
        load_page(&client);
        let addr = core.stop().to_string();
        let restarted = CountingCore::start(&addr, answer_a_page_at_once());
        load_page(&client);
        assert_eq!(restarted.opened(), PAGE);
    }

    #[test]
    fn a_request_cut_on_a_kept_connection_is_not_sent_again() {
        let core = CountingCore::start(
            "127.0.0.1:0",
            Arc::new(|head| {
                if head.starts_with("POST") {
                    Vec::new()
                } else {
                    json_reply("", b"{}")
                }
            }),
        );
        let client = core.client();
        assert_eq!(client.call("k", "GET", "/status", None).status, 200);
        assert_eq!(client.call("k", "POST", "/reload", None).status, 0);
        assert_eq!(core.requests.load(Ordering::SeqCst), 2);
        assert_eq!(core.opened(), 1);
    }

    #[test]
    fn a_gzip_reply_is_asked_for_and_decoded_and_its_connection_kept() {
        let core = CountingCore::start(
            "127.0.0.1:0",
            Arc::new(|head| {
                assert!(
                    head.to_ascii_lowercase()
                        .contains("accept-encoding: gzip\r\n"),
                    "{head}"
                );
                json_reply(
                    "Content-Encoding: gzip\r\nETag: \"v1\"\r\n",
                    &gzip(br#"{"ok":true}"#),
                )
            }),
        );
        let client = core.client();
        for _ in 0..2 {
            let r = client.call("k", "GET", "/accounts", None);
            assert_eq!(r.body, Some(serde_json::json!({"ok": true})), "{r:?}");
            assert_eq!(r.etag.as_deref(), Some("\"v1\""));
        }
        assert_eq!(core.opened(), 1);
    }

    #[test]
    fn the_reply_limit_counts_decoded_bytes() {
        fn quoted(size: u64) -> Vec<u8> {
            let mut text = vec![b'a'; size as usize];
            text[0] = b'"';
            text[size as usize - 1] = b'"';
            text
        }
        fn reply_of(size: u64, limit: Option<u64>) -> Reply {
            let packed = gzip(&quoted(size));
            assert!((packed.len() as u64) < size / 100, "{}", packed.len());
            let core = CountingCore::start(
                "127.0.0.1:0",
                Arc::new(move |_| json_reply("Content-Encoding: gzip\r\n", &packed)),
            );
            let client = match limit {
                Some(l) => core.client().reply_limit(l),
                None => core.client(),
            };
            client.call("k", "GET", "/status", None)
        }
        for limit in [None, Some(64 << 10)] {
            let most = limit.unwrap_or(MAX_REPLY);
            assert_eq!(reply_of(most, limit).status, 200, "{limit:?}");
            let over = reply_of(most + 1, limit);
            assert_eq!(over.status, 0, "{limit:?}");
            assert_eq!(over.error.unwrap().code, "unavailable", "{limit:?}");
        }
    }

    #[test]
    fn events_are_asked_for_uncompressed_and_read_as_they_come() {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        let (read, was_read) = std::sync::mpsc::channel::<()>();
        let server = std::thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            let mut head = Vec::new();
            let mut byte = [0];
            while !head.ends_with(b"\r\n\r\n") {
                stream.read_exact(&mut byte).unwrap();
                head.push(byte[0]);
            }
            stream
                .write_all(
                    b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\
                      Transfer-Encoding: chunked\r\n\r\n",
                )
                .unwrap();
            for id in 0..3 {
                let frame = format!("data: {{\"id\":{id}}}\n\n");
                write!(stream, "{:x}\r\n{frame}\r\n", frame.len()).unwrap();
                was_read
                    .recv_timeout(Duration::from_secs(5))
                    .expect("the event was not read before the next one was sent");
            }
            stream.write_all(b"0\r\n\r\n").unwrap();
            String::from_utf8(head).unwrap().to_ascii_lowercase()
        });
        let body = Client::new(&format!("http://{addr}"), None)
            .open_event_stream("k", "/events")
            .unwrap();
        let ended = crate::core_events::pump_event_stream(
            body.into_reader(),
            || false,
            |_| read.send(()).is_ok(),
        );
        assert_eq!(ended, None);
        let head = server.join().unwrap();
        assert!(head.contains("accept-encoding: identity\r\n"), "{head}");
        assert!(!head.contains("gzip"), "{head}");
    }

    #[cfg(target_os = "linux")]
    fn refuse_silently(listener: &std::net::TcpListener) -> Vec<std::net::TcpStream> {
        use std::os::fd::AsRawFd;
        assert_eq!(unsafe { libc::listen(listener.as_raw_fd(), 0) }, 0);
        let addr = listener.local_addr().unwrap();
        let mut waiting = Vec::new();
        while let Ok(s) = std::net::TcpStream::connect_timeout(&addr, Duration::from_millis(300)) {
            waiting.push(s);
            assert!(waiting.len() < 10, "the listener still takes connections");
        }
        waiting
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_core_gone_silent_since_the_last_page_fails_within_the_connect_limit() {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let client = Client::new(&format!("http://{}", listener.local_addr().unwrap()), None);
        let answered = std::thread::scope(|s| {
            let call = s.spawn(|| client.call("k", "GET", "/status", None).status);
            let (mut stream, _) = listener.accept().unwrap();
            let mut head = Vec::new();
            let mut byte = [0];
            while !head.ends_with(b"\r\n\r\n") {
                stream.read_exact(&mut byte).unwrap();
                head.push(byte[0]);
            }
            stream.write_all(&json_reply("", b"{}")).unwrap();
            assert_eq!(call.join().unwrap(), 200);
            stream
        });
        let waiting = refuse_silently(&listener);
        std::thread::sleep(Duration::from_secs(17));
        let started = std::time::Instant::now();
        let r = client.call_within("k", "GET", "/status", None, Duration::from_secs(30));
        let waited = started.elapsed();
        drop((answered, waiting));
        assert_eq!(r.status, 0, "{r:?}");
        assert_eq!(r.error.unwrap().code, "timeout");
        assert!(waited < Duration::from_secs(8), "{waited:?}");
    }

    #[test]
    fn a_core_whose_name_moved_since_the_last_page_is_followed() {
        use ureq::unversioned::resolver::{ResolvedSocketAddrs, Resolver};
        #[derive(Debug)]
        struct Named(Arc<Mutex<std::net::SocketAddr>>);
        impl Resolver for Named {
            fn resolve(
                &self,
                _: &ureq::http::Uri,
                _: &ureq::config::Config,
                _: ureq::unversioned::transport::NextTimeout,
            ) -> Result<ResolvedSocketAddrs, ureq::Error> {
                let mut found = self.empty();
                found.push(*self.0.lock().unwrap());
                Ok(found)
            }
        }
        let answer = || CountingCore::start("127.0.0.1:0", Arc::new(|_| json_reply("", b"{}")));
        let (before, after) = (answer(), answer());
        let name = Arc::new(Mutex::new(before.addr));
        let mut client = Client::new("http://core.test:8317", None);
        client.agent = ureq::Agent::with_parts(
            Client::config(None, false),
            Client::connector(&client.tls_done, &client.identity),
            Named(name.clone()),
        );
        assert_eq!(client.call("k", "GET", "/status", None).status, 200);
        *name.lock().unwrap() = after.addr;
        std::thread::sleep(Duration::from_secs(17));
        assert_eq!(client.call("k", "GET", "/status", None).status, 200);
        assert_eq!(before.requests.load(Ordering::SeqCst), 1);
        assert_eq!(after.requests.load(Ordering::SeqCst), 1);
    }
}
