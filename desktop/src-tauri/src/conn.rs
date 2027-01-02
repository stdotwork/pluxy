use crate::artifact::PublisherKeys;
use crate::background::{self, Runner, Verb};
use crate::bundled_core::Bundled;
use crate::client::{certificates, Client, Payload, Reply, Route, ROTATE};
use crate::core_identity::OTHER_CORE;
use crate::cores::{self, Chooser, ConfigSnapshot, Store};
use crate::kept_key::{KeyringRefusal, Keys, NoKeyring};
use crate::managed::{core_program, write_private, Gone, Hold, ManagedCore, ManagementKey, OnExit};
use crate::recovery::Recovery;
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::fs;
use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, LockResult, Mutex, MutexGuard, PoisonError, TryLockResult};
use std::time::{Duration, Instant};
use url::{Host, Url};

const READY_TIMEOUT: Duration = Duration::from_secs(10);

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Mode {
    Managed,
    Local,
    Remote,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct Settings {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub mode: Option<Mode>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub key: Option<String>,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub keyring: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub ca_file: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub core_path: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub core_source: Option<String>,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub trust_network: bool,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub core_id: Option<String>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub keyring_removals: Vec<KeyringRemoval>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub home: Option<HomeSettings>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct HomeSettings {
    pub url: String,
    #[serde(default)]
    pub id: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub key: Option<String>,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub keyring: bool,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    pub trust_network: bool,
}

impl HomeSettings {
    fn account(&self) -> String {
        home_account(&self.url)
    }

    fn keeps_key(&self) -> bool {
        self.keyring || self.key.is_some()
    }
}

fn home_account(url: &str) -> String {
    format!("home:{url}")
}

#[derive(Clone)]
struct Home {
    mode: Mode,
    id: String,
    name: String,
    client: Client,
    key: ManagementKey,
}

fn home_id(id: &str) -> Result<String, String> {
    let id = id.trim();
    if id.is_empty() {
        return Err("The link names no home.".into());
    }
    Ok(id.to_owned())
}

fn home_origin(address: &str) -> Result<(Mode, String), String> {
    let address = address.trim();
    let address = if address.contains("://") {
        address.to_owned()
    } else {
        format!("http://{address}")
    };
    match local_origin(&address) {
        Ok(origin) => Ok((Mode::Local, origin)),
        Err(_) => remote_origin(&address).map(|origin| (Mode::Remote, origin)),
    }
}

pub(crate) struct KeptHome {
    mode: Mode,
    id: String,
    client: Client,
    key: ManagementKey,
    revision: u64,
}

#[derive(Clone)]
pub(crate) struct HomeTarget {
    id: String,
    name: String,
}

pub(crate) const NOT_KEPT: &str = "The key was not kept";

pub(crate) const CORE_CHANGED: &str =
    "the app switched to another pluxy, so nothing was sent; this page was for the one before";

const CHANGED: &str = "The connection changed. Open key entry again.";

const ANOTHER_HOME: &str = "Another pluxy answers at your home's address, so the app sent it no key. Check your home's address on this device's Devices page.";

fn same_home(client: &Client, id: &str) -> Result<(), String> {
    match client.core_id() {
        Ok(found) if found == id => Ok(()),
        Ok(_) => Err(ANOTHER_HOME.into()),
        Err(why) if why == OTHER_CORE => Err(ANOTHER_HOME.into()),
        Err(why) => Err(format!(
            "The app could not check that your home answers at its address ({why}), so it sent no key."
        )),
    }
}

fn same_core(a: &Settings, b: &Settings) -> bool {
    a.mode == b.mode && a.url == b.url
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(from = "RemovalRecord")]
pub struct KeyringRemoval {
    pub account: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub sha256: Option<String>,
}

#[derive(Deserialize)]
#[serde(untagged)]
enum RemovalRecord {
    AccountOnly(String),
    Digested {
        account: String,
        #[serde(default)]
        sha256: Option<String>,
    },
}

impl From<RemovalRecord> for KeyringRemoval {
    fn from(record: RemovalRecord) -> KeyringRemoval {
        match record {
            RemovalRecord::AccountOnly(account) => KeyringRemoval {
                account,
                sha256: None,
            },
            RemovalRecord::Digested { account, sha256 } => KeyringRemoval { account, sha256 },
        }
    }
}

fn key_digest(key: &str) -> String {
    crate::artifact::hex(&Sha256::digest(key.as_bytes()))
}

impl Settings {
    pub fn load(path: &Path) -> Result<Settings, String> {
        match fs::read(path) {
            Ok(b) => serde_json::from_slice(&b).map_err(|e| format!("{}: {e}", path.display())),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(Settings::default()),
            Err(e) => Err(format!("{}: {e}", path.display())),
        }
    }

    pub fn remove_stale_temps(path: &Path) {
        let (Some(dir), Some(name)) = (path.parent(), path.file_name().and_then(|n| n.to_str()))
        else {
            return;
        };
        let Ok(entries) = fs::read_dir(dir) else {
            return;
        };
        for entry in entries.flatten() {
            let file = entry.file_name();
            let Some(nonce) = file
                .to_str()
                .and_then(|f| f.strip_prefix(name))
                .and_then(|f| f.strip_prefix('.'))
                .and_then(|f| f.strip_suffix(".tmp"))
            else {
                continue;
            };
            let is_nonce = nonce.len() == 64
                && nonce
                    .bytes()
                    .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b));
            let is_file = fs::symlink_metadata(entry.path()).is_ok_and(|m| m.file_type().is_file());
            if is_nonce && is_file {
                let _ = fs::remove_file(entry.path());
            }
        }
    }

    pub fn save(&self, path: &Path) -> Result<(), String> {
        if let Some(dir) = path.parent() {
            fs::create_dir_all(dir).map_err(|e| e.to_string())?;
        }
        let text = serde_json::to_vec_pretty(self).expect("settings are JSON");
        write_private(path, &text).map_err(|e| format!("saving {}: {e}", path.display()))
    }

    pub fn keeps_key(&self) -> bool {
        self.keyring || self.key.is_some()
    }

    fn active_entries(&self) -> impl Iterator<Item = String> {
        self.keyring_account()
            .filter(|_| self.keyring)
            .into_iter()
            .chain(
                self.home
                    .as_ref()
                    .filter(|h| h.keyring)
                    .map(HomeSettings::account),
            )
    }

    fn file_entries(&self) -> impl Iterator<Item = KeyringRemoval> + '_ {
        let own = self.keyring_account().zip(self.key.as_deref());
        let home = self
            .home
            .as_ref()
            .and_then(|h| Some((h.account(), h.key.as_deref()?)));
        own.into_iter()
            .chain(home)
            .map(|(account, key)| KeyringRemoval {
                account,
                sha256: Some(key_digest(key)),
            })
    }

    fn protect_active_entries(&mut self) {
        if !self.keyring_removals.is_empty() {
            let active: Vec<_> = self.active_entries().collect();
            self.keyring_removals
                .retain(|r| !active.contains(&r.account));
        }
    }

    pub fn keyring_account(&self) -> Option<String> {
        let mode = match self.mode? {
            Mode::Local => "local",
            Mode::Remote => "remote",
            Mode::Managed => return None,
        };
        Some(format!("{mode}:{}", self.url.as_deref()?))
    }
}

#[derive(Clone, Debug, Default, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Change {
    pub mode: Option<Mode>,
    pub url: Option<String>,
    pub ca_file: Option<String>,
    pub core_path: Option<String>,
    pub core_source: Option<String>,
}

#[derive(Clone, Debug, Default, Serialize)]
pub struct View {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mode: Option<Mode>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub target: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub connection: Option<String>,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub other_core: bool,
    pub signed_in: bool,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub local_key: bool,
    pub remembered: bool,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub keyring_pending: bool,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub starting: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub key_file: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub key_refused: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub key_save_failed: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub ca_file: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub core_path: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub core_source: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub core: Option<CoreView>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub error: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub link: Option<Link>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub home: Option<String>,
    pub quit_stops: bool,
    #[serde(skip)]
    pub version: u64,
    #[serde(skip)]
    pub revision: u64,
    #[serde(skip)]
    pub working: bool,
}

impl PartialEq for View {
    fn eq(&self, other: &Self) -> bool {
        let View {
            mode,
            target,
            connection,
            other_core,
            signed_in,
            local_key,
            remembered,
            keyring_pending,
            starting,
            key_file,
            key_refused,
            key_save_failed,
            url,
            ca_file,
            core_path,
            core_source,
            core,
            error,
            link,
            home,
            quit_stops,
            version: _,
            revision: _,
            working: _,
        } = self;
        (
            mode,
            target,
            (
                signed_in,
                local_key,
                remembered,
                keyring_pending,
                starting,
                key_file,
                key_refused,
                key_save_failed,
            ),
            url,
            ca_file,
            core_path,
            core_source,
            core,
            error,
            (link, home, quit_stops, connection, other_core),
        ) == (
            &other.mode,
            &other.target,
            (
                &other.signed_in,
                &other.local_key,
                &other.remembered,
                &other.keyring_pending,
                &other.starting,
                &other.key_file,
                &other.key_refused,
                &other.key_save_failed,
            ),
            &other.url,
            &other.ca_file,
            &other.core_path,
            &other.core_source,
            &other.core,
            &other.error,
            (
                &other.link,
                &other.home,
                &other.quit_stops,
                &other.connection,
                &other.other_core,
            ),
        )
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct CoreView {
    pub state: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub pid: Option<u32>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub version: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub adopt: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub detail: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stop_reason: Option<&'static str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub repair: Option<&'static str>,
    pub background: bool,
}

fn repair_for(config: &Path, detail: &str) -> Option<&'static str> {
    let kept = config.with_file_name("state").join("config-last-good.json");
    let damaged = std::fs::read(config)
        .is_ok_and(|b| serde_json::from_slice::<serde_json::Value>(&b).is_err());
    if kept.is_file() && (damaged || detail.contains("the last settings that worked")) {
        Some("settings")
    } else if detail.contains(crate::managed::PORT_TAKEN) {
        Some("address")
    } else {
        None
    }
}

#[derive(Clone, Debug, Default, Serialize)]
pub struct Versions {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub source: Option<String>,
    pub available: Vec<cores::Available>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub source_error: Option<String>,
    pub installed: Vec<cores::Installed>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub selected: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub previous: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub failed: Option<cores::Failed>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub outcome: Option<Outcome>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub bundled: Option<BundledView>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct BundledView {
    pub version: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub problem: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Outcome {
    pub seq: u64,
    pub action: &'static str,
    pub version: String,
    pub result: &'static str,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub detail: Option<String>,
}

pub enum CoreChange {
    Install(cores::Staged),
    Rollback(String),
    Adopt {
        path: PathBuf,
        sha256: String,
        size: u64,
    },
}

const INSTALL_CHOICES: &str = "install-choices.json";

#[derive(Default, Deserialize, Serialize)]
struct InstallChoices {
    #[serde(default)]
    keep_running: bool,
    #[serde(default, skip_serializing_if = "std::ops::Not::not")]
    told: bool,
}

#[derive(Debug, PartialEq)]
pub enum InstallChoicesApplied {
    Nothing,
    KeptRunning,
    Waiting { config: Option<String>, tell: bool },
}

fn background_waits(config: Option<&str>) -> String {
    let reason =
        "Setup asked to keep pluxy running in the background, but another pluxy already runs there";
    match config.filter(|path| !path.trim().is_empty()) {
        Some(path) => format!(
            "{reason} with the config {path}. To replace it with this pluxy, open Settings › Where pluxy runs and press Remove it."
        ),
        None => format!(
            "{reason}. The app could not identify the other service's config, so it will leave that service alone."
        ),
    }
}

const MISSING: &str =
    "No core is installed yet: install one from the core source, or adopt a core program.";

fn parse_origin(s: &str) -> Result<Url, String> {
    let u = Url::parse(s.trim()).map_err(|e| format!("{s:?} is not an address: {e}"))?;
    if u.scheme() != "http" && u.scheme() != "https" {
        return Err(format!("{s:?} is not an http or https address"));
    }
    if u.host().is_none() {
        return Err(format!("{s:?} names no host"));
    }
    if !u.username().is_empty() || u.password().is_some() {
        return Err("the address must not hold a user name or password".into());
    }
    if (u.path() != "/" && !u.path().is_empty()) || u.query().is_some() || u.fragment().is_some() {
        return Err(format!(
            "{s:?} must be only a scheme, host and port, such as http://127.0.0.1:8400"
        ));
    }
    Ok(u)
}

fn origin_of(u: &Url) -> String {
    u.origin().ascii_serialization()
}

pub fn is_loopback(u: &Url) -> bool {
    match u.host() {
        Some(Host::Ipv4(ip)) => ip.is_loopback(),
        Some(Host::Ipv6(ip)) => {
            ip.is_loopback() || ip.to_ipv4_mapped().is_some_and(|v4| v4.is_loopback())
        }
        Some(Host::Domain(d)) => d
            .strip_suffix('.')
            .unwrap_or(d)
            .eq_ignore_ascii_case("localhost"),
        None => false,
    }
}

pub fn local_origin(s: &str) -> Result<String, String> {
    let u = parse_origin(s)?;
    if !is_loopback(&u) {
        return Err(format!(
            "{} is not on this computer: use remote mode for another computer",
            origin_of(&u)
        ));
    }
    Ok(origin_of(&u))
}

pub fn remote_origin(s: &str) -> Result<String, String> {
    let u = parse_origin(s)?;
    if u.scheme() == "http" && is_loopback(&u) {
        return Err(format!(
            "{} is on this computer: remote mode reaches it over https only; use local mode for http",
            origin_of(&u)
        ));
    }
    Ok(origin_of(&u))
}

fn plain_elsewhere(u: &Url) -> bool {
    u.scheme() == "http" && !is_loopback(u)
}

fn unresolved_route(base: &str, trusted: bool) -> Route {
    Route {
        pin: None,
        tailscale_only: Url::parse(base).is_ok_and(|u| plain_elsewhere(&u)) && !trusted,
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum Link {
    Https,
    Here,
    Tailscale,
    TailscaleOff,
    Plain,
}

impl Link {
    fn of(client: &Client) -> Option<Link> {
        let reading = if client.tailscale_only() {
            crate::tailnet::Reading::now()
        } else {
            crate::tailnet::Reading::default()
        };
        Link::of_with(client, &reading)
    }

    fn of_with(client: &Client, reading: &crate::tailnet::Reading) -> Option<Link> {
        let u = Url::parse(client.base()).ok()?;
        Some(if is_loopback(&u) {
            Link::Here
        } else if u.scheme() == "https" {
            Link::Https
        } else if client.tailscale_only() {
            if client.peer().is_some_and(|ip| reading.carries(ip)) {
                Link::Tailscale
            } else {
                Link::TailscaleOff
            }
        } else {
            Link::Plain
        })
    }
}

fn peer_of(base: &str) -> Option<SocketAddr> {
    use std::net::ToSocketAddrs;
    let u = Url::parse(base).ok()?;
    let host = match u.host()? {
        Host::Domain(d) => d.to_string(),
        Host::Ipv4(ip) => ip.to_string(),
        Host::Ipv6(ip) => ip.to_string(),
    };
    let found: Vec<SocketAddr> = (host.as_str(), u.port_or_known_default()?)
        .to_socket_addrs()
        .ok()?
        .collect();
    found
        .iter()
        .find(|a| std::net::TcpStream::connect_timeout(a, Duration::from_secs(5)).is_ok())
        .or(found.first())
        .copied()
}

#[derive(Clone, Debug)]
pub struct Dirs {
    pub config: PathBuf,
    pub core: PathBuf,
    pub cores: PathBuf,
}

impl Dirs {
    pub fn settings(&self) -> PathBuf {
        self.config.join("connection.json")
    }
}

pub struct Connection {
    dirs: Dirs,
    revision: u64,
    epoch: u64,
    settings: Settings,
    client: Option<Client>,
    key: Option<ManagementKey>,
    managed: Option<ManagedCore>,
    running: Option<String>,
    gone: Option<Gone>,
    on_core_exit: Option<OnExit>,
    recovery: Recovery,
    error: Option<String>,
    outcome: Option<Outcome>,
    views: u64,
    bundled: Option<Bundled>,
    bundled_refusal: Option<cores::BundledRefusal>,
    stopped_by_user: bool,
    working: bool,
    exit_during_work: bool,
    service: Runner,
    background: bool,
    keyring: Keys,
    notices: Vec<String>,
    file_key_reason: Option<FileKeyReason>,
    keyring_pending: bool,
    starting: bool,
    home_config: Option<PathBuf>,
    home: Option<Home>,
    shows_home: bool,
    home_left: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
enum FileKeyReason {
    Refused(KeyringRefusal),
    NotSaved(String),
}

pub struct BackgroundQuery {
    service: Runner,
    cores: PathBuf,
    config: PathBuf,
    managed: bool,
    asked: bool,
}

impl BackgroundQuery {
    pub fn background_row(&self) -> background::View {
        if !background::SUPPORTED || !self.managed {
            return background::View::Hidden;
        }
        let status = Store::open(&self.cores)
            .and_then(|store| service_status(&self.service, &store, &self.config))
            .map(|(_, s)| s);
        background::view_of(status, &self.config, self.asked)
    }
}

pub struct InstallTarget {
    source: String,
    store: Store,
}

impl InstallTarget {
    pub fn stage(&self, keys: &impl PublisherKeys, version: &str) -> Result<cores::Staged, String> {
        self.store.stage(keys, &self.source, version)
    }

    pub fn store(&self) -> &Store {
        &self.store
    }
}

pub struct Shared(pub(crate) Mutex<Connection>, AtomicBool);

pub type RecoveryPlan = Option<(u64, Instant)>;

const BUSY: &str = "The app is starting or changing its core. Try again in a moment.";
const LOST: &str = "A core operation ended unexpectedly. Quit and open the app again.";
const QUITTING: &str = "The app is quitting.";

impl Shared {
    pub fn new(conn: Connection) -> Shared {
        Shared(Mutex::new(conn), AtomicBool::new(false))
    }

    pub fn grab(&self) -> MutexGuard<'_, Connection> {
        self.0.lock().unwrap_or_else(PoisonError::into_inner)
    }

    pub(crate) fn follow_listen_when_idle(&self, from: &str, listen: &str) -> Option<View> {
        let mut c = self.when_idle().ok()?;
        matches!(c.follow_listen(from, listen), Ok(true)).then(|| c.view())
    }

    pub(crate) fn when_idle(&self) -> Result<MutexGuard<'_, Connection>, String> {
        let deadline = Instant::now() + Duration::from_secs(60);
        loop {
            let c = self.grab();
            if !c.working {
                return Ok(c);
            }
            drop(c);
            if self.stopping() {
                return Err(QUITTING.into());
            }
            if Instant::now() >= deadline {
                return Err(BUSY.into());
            }
            std::thread::sleep(Duration::from_millis(20));
        }
    }

    pub(crate) fn try_action_view(&self) -> Option<View> {
        let conn = match self.try_lock() {
            Ok(conn) => conn,
            Err(std::sync::TryLockError::Poisoned(e)) => e.into_inner(),
            Err(std::sync::TryLockError::WouldBlock) => return None,
        };
        Some(conn.action_view())
    }

    pub fn read(&self) -> View {
        self.grab().view()
    }

    pub fn lock(&self) -> LockResult<MutexGuard<'_, Connection>> {
        self.0.lock()
    }

    pub fn try_lock(&self) -> TryLockResult<MutexGuard<'_, Connection>> {
        self.0.try_lock()
    }

    pub(crate) fn stopping(&self) -> bool {
        self.1.load(Ordering::SeqCst)
    }

    fn begin(&self) -> Result<Connection, String> {
        let mut c = self.grab();
        if self.stopping() {
            return Err(QUITTING.into());
        }
        c.detach()
    }

    pub fn long<R>(
        &self,
        f: impl FnOnce(&mut Connection) -> R,
    ) -> Result<(R, RecoveryPlan), String> {
        let real = self.begin()?;
        let (result, (), plan) = self.run_detached(real, f, |_| ());
        Ok((result, plan))
    }

    pub fn long_viewed<R>(
        &self,
        f: impl FnOnce(&mut Connection) -> R,
    ) -> Result<(R, View, RecoveryPlan), String> {
        let real = self.begin()?;
        Ok(self.run_detached(real, f, Connection::view))
    }

    pub(crate) fn long_viewed_waiting<R>(
        &self,
        wait: Duration,
        f: impl FnOnce(&mut Connection) -> R,
    ) -> Result<(R, View, RecoveryPlan), String> {
        let deadline = Instant::now() + wait;
        loop {
            match self.begin() {
                Ok(real) => return Ok(self.run_detached(real, f, Connection::view)),
                Err(e) if self.stopping() || Instant::now() >= deadline => return Err(e),
                Err(_) => std::thread::sleep(Duration::from_millis(50)),
            }
        }
    }

    fn run_detached<R, V>(
        &self,
        mut real: Connection,
        f: impl FnOnce(&mut Connection) -> R,
        then: impl FnOnce(&mut Connection) -> V,
    ) -> (R, V, RecoveryPlan) {
        let unwinding = Unwinding(self);
        let result = f(&mut real);
        std::mem::forget(unwinding);
        if self.stopping() {
            real.stop_core();
        }
        let mut c = self.grab();
        let stopping = self.stopping();
        if stopping {
            real.stop_core();
        }
        real.views = real.views.max(c.views);
        let exited = c.exit_during_work && !stopping;
        *c = real;
        let plan = if exited { c.core_exited() } else { None };
        let seen = then(&mut c);
        (result, seen, plan)
    }

    pub(crate) fn stop_when_idle(&self) {
        self.stop_when_idle_within(Duration::from_secs(60));
    }

    pub fn stop_when_idle_within(&self, wait: Duration) {
        let deadline = Instant::now() + wait;
        loop {
            {
                let mut c = self.grab();
                self.1.store(true, Ordering::SeqCst);
                if !c.working {
                    c.stop_core();
                    return;
                }
            }
            if Instant::now() >= deadline {
                return;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
    }
}

struct Unwinding<'a>(&'a Shared);

impl Drop for Unwinding<'_> {
    fn drop(&mut self) {
        let mut c = self.0.grab();
        c.working = false;
        c.error = Some(LOST.into());
    }
}

pub(crate) struct KeyTarget {
    settings: Settings,
    client: Client,
    revision: u64,
    certs: Option<Vec<ureq::tls::Certificate<'static>>>,
    previous: Option<String>,
    link: Option<Link>,
    tailscale_shaped: bool,
    home: Option<HomeTarget>,
    names_hidden: bool,
}

impl KeyTarget {
    pub(crate) fn route_with_names_hidden(self) -> Result<KeyTarget, String> {
        let mut target = self.route()?;
        target.names_hidden = true;
        Ok(target)
    }

    pub(crate) fn route(self) -> Result<KeyTarget, String> {
        let base = self.base().to_owned();
        if crate::client::proxied(&base) {
            return Ok(self.route_at(None, &crate::tailnet::Reading::default()));
        }
        let peer = peer_of(&base).ok_or("The host name could not be resolved.")?;
        Ok(self.route_at(Some(peer), &crate::tailnet::Reading::now()))
    }

    fn route_at(
        mut self,
        peer: Option<SocketAddr>,
        reading: &crate::tailnet::Reading,
    ) -> KeyTarget {
        let base = self.base().to_owned();
        let plain = Url::parse(&base).is_ok_and(|u| plain_elsewhere(&u));
        let tailscale = plain && peer.is_some_and(|p| reading.carries(p.ip()));
        self.tailscale_shaped =
            plain && !tailscale && peer.is_some_and(|p| crate::tailnet::in_range(p.ip()));
        self.client = Client::routed(
            &base,
            self.certs.clone(),
            Route {
                pin: peer,
                tailscale_only: tailscale,
            },
        )
        .checked(self.home.as_ref().map(|h| h.id.clone()));
        self.link = Link::of_with(&self.client, reading);
        self
    }

    fn base(&self) -> &str {
        self.client.base()
    }

    pub(crate) fn asks_trust(&self) -> bool {
        self.link == Some(Link::Plain) && !self.settings.trust_network
    }

    pub(crate) fn summary(&self) -> String {
        let base = self.base();
        let mut summary = format!("Key for {base}");
        if let Some(ca) = &self.settings.ca_file {
            summary.push_str(&format!("\nCertificate authority: {}", shown_path(ca)));
        }
        match self.link {
            Some(Link::Tailscale) => {
                summary.push_str("\nOver Tailscale, which encrypts the connection.")
            }
            Some(Link::Plain) => {
                if self.tailscale_shaped {
                    summary.push_str("\nTailscale does not carry the connection to this address from this computer, so it goes over plain http.");
                }
                summary.push_str("\nOver plain http: anyone on this network can read the key and what the app sends.");
                if self.asks_trust() {
                    summary.push_str("\nGo on only if you trust this network, such as your local network. Otherwise cancel, and use its https address, or its Tailscale address with Tailscale on here.");
                }
            }
            _ => {}
        }
        if let Some(home) = &self.home {
            let name = if self.names_hidden {
                crate::privacy::mask(&home.name)
            } else {
                home.name.clone()
            };
            summary.push_str(&format!(
                "\nShows your home, {}, in this app. This device's pluxy keeps running.",
                shown_path(&name)
            ));
        } else if self.previous.as_deref() != Some(base) {
            summary.push_str(&match &self.previous {
                Some(p) => format!("\nSwitches from {p} to {base}"),
                None => format!("\nConnects this app to {base}"),
            });
        }
        summary
    }
}

pub(crate) struct RotationTarget {
    revision: u64,
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub summary: String,
}

impl RotationTarget {
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub(crate) fn revision(&self) -> u64 {
        self.revision
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum KeptIn {
    Keyring,
    File(PathBuf, KeyringRefusal),
}

fn kept_in_file_because(refusal: &KeyringRefusal) -> String {
    match refusal {
        KeyringRefusal::Absent(_) => "because this computer has no keyring the app can use".into(),
        KeyringRefusal::Locked(why) | KeyringRefusal::Failed(why) => {
            format!("because the keyring refused it ({why})")
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Kept {
    Device(KeptIn),
    Session,
    Core,
    LocalCore,
    OlderCore,
    NotSaved(String),
}

impl Kept {
    pub fn name(&self) -> &'static str {
        match self {
            Kept::Device(_) => "device",
            Kept::Session => "session",
            Kept::Core | Kept::LocalCore | Kept::OlderCore => "core",
            Kept::NotSaved(_) => "not_saved",
        }
    }

    pub fn notice(&self) -> String {
        let shown = "It is shown only here, once.";
        match self {
            Kept::Device(KeptIn::Keyring) => format!("The app now uses this management key and keeps it in this computer's keyring. Programs and browser panels that used the old key need this one. {shown}"),
            Kept::Device(KeptIn::File(file, refusal)) => format!("The app now uses this management key and keeps it in {}, a file only you can read, {}. Programs and browser panels that used the old key need this one. {shown}", shown_path(&file.display().to_string()), kept_in_file_because(refusal)),
            Kept::Session => format!("The app now uses this management key until it quits. It is not kept on this device: copy it now, because you need it to sign in again. {shown}"),
            Kept::Core => format!("Core keeps only a hash of this management key, and the app goes on managing its core with core's local key. Programs and browser panels that used the old key, on this computer or others, need this one. {shown}"),
            Kept::LocalCore => format!("Core keeps only a hash of this management key, and the app goes on signing in to this pluxy with core's local key. Programs and browser panels that used the old key, on this computer or others, need this one. {shown}"),
            Kept::OlderCore => format!("The app's core saved this management key in its config file, and the app uses it. Programs and browser panels that used the old key need this one. {shown}"),
            Kept::NotSaved(why) => format!("{why} {shown}"),
        }
    }
}

pub struct Rotation {
    pub key: String,
    pub kept: Kept,
}

const ROTATION_TIMEOUT: Duration = Duration::from_secs(30);

fn usable_key(k: &str) -> bool {
    !k.is_empty() && k.len() <= 1024 && k.bytes().all(|b| b.is_ascii_graphic())
}

#[derive(Clone)]
pub struct Caller {
    client: Option<Client>,
    key: Option<ManagementKey>,
    connection: Option<String>,
    gone: Option<Gone>,
    _hold: Option<Hold>,
}

impl Caller {
    pub fn call(&self, method: &str, path: &str, body: Option<&Value>) -> Reply {
        self.send(method, path, Payload::from(body), None)
    }

    pub fn call_if(
        &self,
        method: &str,
        path: &str,
        body: Option<&Value>,
        if_match: Option<&str>,
    ) -> Reply {
        self.send_if(method, path, Payload::from(body), None, if_match)
    }

    pub fn upload(&self, path: &str, data: &[u8]) -> Reply {
        self.send("POST", path, Payload::Gzip(data), None)
    }

    pub fn call_within(&self, method: &str, path: &str, limit: Duration) -> Reply {
        self.send(method, path, Payload::from(None::<&Value>), Some(limit))
    }

    pub fn base(&self) -> Option<&str> {
        self.client.as_ref().map(Client::base)
    }

    pub fn for_page(self, connection: Option<&str>) -> Result<Caller, Reply> {
        if self.connection.as_deref() == connection {
            return Ok(self);
        }
        Err(Reply::failed(409, "core_changed", CORE_CHANGED))
    }

    fn follows(&self, before: &Caller) -> bool {
        self.connection == before.connection && self.key.is_some() && self.key != before.key
    }

    pub fn signed_in(&self) -> bool {
        self.key.is_some()
    }

    fn send(&self, method: &str, path: &str, payload: Payload, limit: Option<Duration>) -> Reply {
        self.send_if(method, path, payload, limit, None)
    }

    fn send_if(
        &self,
        method: &str,
        path: &str,
        payload: Payload,
        limit: Option<Duration>,
        if_match: Option<&str>,
    ) -> Reply {
        if self
            .gone
            .as_ref()
            .is_some_and(|g| g.load(std::sync::atomic::Ordering::SeqCst))
        {
            return Reply::failed(0, "unavailable", "the app's core has stopped");
        }
        let refused = |r: &Reply| r.status == 401;
        match (&self.client, &self.key, limit) {
            (Some(c), Some(k), None) => k.send(
                |k| c.send_if(k, method, path, payload, None, if_match),
                refused,
            ),
            (Some(c), Some(k), Some(l)) => k.send(
                |k| c.send_if(k, method, path, payload, Some(l), if_match),
                refused,
            ),
            (None, _, _) => Reply::failed(0, "unavailable", "the app is not connected to a core"),
            (_, None, _) => Reply::failed(401, "unauthorized", "not signed in"),
        }
    }

    pub fn client_key_status(&self, key: &str) -> Result<u16, String> {
        if self
            .gone
            .as_ref()
            .is_some_and(|g| g.load(std::sync::atomic::Ordering::SeqCst))
        {
            return Err("the app's core has stopped".into());
        }
        let c = self
            .client
            .as_ref()
            .ok_or("the app is not connected to a core")?;
        c.client_key_status(key)
            .map_err(|kind| format!("core could not be asked ({kind})"))
    }

    #[cfg(all(test, native_stack))]
    pub(crate) fn for_test(base: &str, key: &str) -> Caller {
        Caller {
            client: Some(Client::new(base, None)),
            key: Some(ManagementKey::given(key.to_string())),
            connection: Some(base.to_string()),
            gone: None,
            _hold: None,
        }
    }

    pub fn event_identity(&self) -> Option<(String, Option<ManagementKey>)> {
        Some((self.connection.clone()?, self.key.clone()))
    }

    pub fn open_event_stream(&self, path: &str) -> Result<ureq::Body, Reply> {
        if self
            .gone
            .as_ref()
            .is_some_and(|g| g.load(std::sync::atomic::Ordering::SeqCst))
        {
            return Err(Reply::failed(
                0,
                "unavailable",
                "the app's core has stopped",
            ));
        }
        match (&self.client, &self.key) {
            (Some(c), Some(k)) => k.send(
                |k| c.open_event_stream(k, path),
                |r| r.as_ref().is_err_and(|e| e.status == 401),
            ),
            (None, _) => Err(Reply::failed(
                0,
                "unavailable",
                "the app is not connected to a core",
            )),
            (_, None) => Err(Reply::failed(401, "unauthorized", "not signed in")),
        }
    }

    pub fn open_event_stream_or_retry(
        mut self,
        path: &str,
        current: impl FnOnce() -> Caller,
    ) -> Result<ureq::Body, Reply> {
        let r = match self.open_event_stream(path) {
            Err(r) if r.status == 401 => r,
            other => return other,
        };
        self._hold.take();
        let now = current();
        if now.client.is_none() {
            return Err(Reply::failed(
                0,
                "unavailable",
                "the app's connection is changing",
            ));
        }
        if !now.follows(&self) {
            return Err(r);
        }
        now.open_event_stream(path)
    }

    pub fn upload_or_retry(
        mut self,
        path: &str,
        data: &[u8],
        current: impl FnOnce() -> Caller,
    ) -> Reply {
        let r = self.upload(path, data);
        if r.status != 401 {
            return r;
        }
        self._hold.take();
        let now = current();
        if !now.follows(&self) {
            return r;
        }
        now.upload(path, data)
    }

    pub fn call_or_retry(
        self,
        method: &str,
        path: &str,
        body: Option<&Value>,
        current: impl FnOnce() -> Caller,
    ) -> Reply {
        self.call_if_or_retry(method, path, body, None, current)
    }

    pub fn call_if_or_retry(
        mut self,
        method: &str,
        path: &str,
        body: Option<&Value>,
        if_match: Option<&str>,
        current: impl FnOnce() -> Caller,
    ) -> Reply {
        let r = self.call_if(method, path, body, if_match);
        if r.status != 401 {
            return r;
        }
        self._hold.take();
        let now = current();
        if !now.follows(&self) {
            return r;
        }
        now.call_if(method, path, body, if_match)
    }
}

impl Connection {
    pub fn open(dirs: Dirs, on_core_exit: Option<OnExit>) -> Connection {
        Self::open_at_startup(dirs, on_core_exit, true)
    }

    pub fn open_at_startup(
        dirs: Dirs,
        on_core_exit: Option<OnExit>,
        start_core: bool,
    ) -> Connection {
        Self::open_with_bundled(dirs, on_core_exit, start_core, None)
    }

    pub fn open_with_bundled(
        dirs: Dirs,
        on_core_exit: Option<OnExit>,
        start_core: bool,
        bundled: Option<Bundled>,
    ) -> Connection {
        Self::open_with_service(
            dirs,
            on_core_exit,
            start_core,
            bundled,
            background::runner(),
        )
    }

    pub fn open_with_service(
        dirs: Dirs,
        on_core_exit: Option<OnExit>,
        start_core: bool,
        bundled: Option<Bundled>,
        service: Runner,
    ) -> Connection {
        Self::open_with_keyring(
            dirs,
            on_core_exit,
            start_core,
            bundled,
            service,
            Arc::new(NoKeyring),
        )
    }

    pub fn open_with_keyring(
        dirs: Dirs,
        on_core_exit: Option<OnExit>,
        start_core: bool,
        bundled: Option<Bundled>,
        service: Runner,
        keyring: Keys,
    ) -> Connection {
        let mut c = Self::open_unsettled(dirs, on_core_exit, start_core, bundled, service, keyring);
        c.settle_at_start();
        c
    }

    pub fn open_unsettled(
        dirs: Dirs,
        on_core_exit: Option<OnExit>,
        start_core: bool,
        bundled: Option<Bundled>,
        service: Runner,
        keyring: Keys,
    ) -> Connection {
        Settings::remove_stale_temps(&dirs.settings());
        let (settings, error) = match Settings::load(&dirs.settings()) {
            Ok(s) => (s, None),
            Err(e) => (Settings::default(), Some(e)),
        };
        let mut c = Connection {
            dirs,
            revision: 0,
            epoch: 0,
            settings,
            client: None,
            key: None,
            managed: None,
            running: None,
            gone: None,
            on_core_exit,
            recovery: Recovery::default(),
            error,
            outcome: None,
            views: 0,
            bundled,
            bundled_refusal: None,
            stopped_by_user: false,
            working: false,
            exit_during_work: false,
            service,
            background: false,
            keyring,
            notices: Vec::new(),
            file_key_reason: None,
            keyring_pending: false,
            starting: false,
            #[cfg(not(test))]
            home_config: crate::local_core::home_config(std::env::consts::OS, |name| {
                std::env::var(name).ok()
            }),
            #[cfg(test)]
            home_config: None,
            home: None,
            shows_home: false,
            home_left: false,
        };
        if let Ok(store) = c.store() {
            store.clear_staging();
        }
        if c.error.is_none() {
            c.keyring_pending = c.kept_key_waits() || !c.settings.keyring_removals.is_empty();
            if c.kept_key_waits() {
                return c;
            }
            match (c.settings.mode, start_core) {
                (Some(Mode::Managed), true) => c.starting = true,
                (Some(Mode::Managed), false) => c.join_background(),
                _ => c.connect(),
            }
        }
        c
    }

    fn kept_key_waits(&self) -> bool {
        self.settings.keyring_account().is_some() && self.settings.keeps_key()
    }

    pub fn settle_at_start(&mut self) {
        let keyring = std::mem::take(&mut self.keyring_pending);
        let starting = std::mem::take(&mut self.starting);
        if keyring && self.kept_key_waits() && self.key.is_none() {
            self.move_file_key_to_keyring();
            self.connect();
            return;
        }
        if keyring {
            self.retry_keyring_removals();
        }
        if starting {
            self.connect();
        }
    }

    pub fn unsettled(&self) -> bool {
        self.keyring_pending || self.starting
    }

    fn join_background(&mut self) {
        let Ok(store) = self.store() else {
            return;
        };
        let Some((id, status)) = self.probe(&store) else {
            return;
        };
        self.background = true;
        if status.answering {
            if let Err(e) = self.attach_service(&store, &id, &status) {
                self.error = Some(e);
            }
        }
    }

    fn probe(&self, store: &Store) -> Option<(String, background::Status)> {
        if !background::SUPPORTED || self.settings.mode != Some(Mode::Managed) {
            return None;
        }
        match service_status(&self.service, store, &self.config_path()) {
            Ok((id, s)) if s.runs(&self.config_path()) => Some((id, s)),
            Ok(_) => None,
            Err(e) => {
                eprintln!("pluxy-app: reading pluxy's background service: {e}");
                None
            }
        }
    }

    fn store_recorded(&mut self, account: &str, key: &str) -> Result<(), FileKeyReason> {
        let path = self.dirs.settings();
        let existed = path.exists();
        let mut pending = self.settings.clone();
        let entry = KeyringRemoval {
            account: account.into(),
            sha256: Some(key_digest(key)),
        };
        if !pending.keyring_removals.contains(&entry) {
            pending.keyring_removals.push(entry);
        }
        pending.save(&path).map_err(FileKeyReason::NotSaved)?;
        let stored = self.keyring.store_key(account, key);
        if matches!(
            stored,
            Err(KeyringRefusal::Absent(_) | KeyringRefusal::Locked(_))
        ) {
            let restored = if existed {
                self.settings.save(&path)
            } else {
                fs::remove_file(&path).map_err(|e| e.to_string())
            };
            if let Err(e) = restored {
                eprintln!("pluxy-app: {e}");
                self.settings = pending;
            }
        } else {
            self.settings = pending;
        }
        stored.map_err(FileKeyReason::Refused)
    }

    fn move_file_key_to_keyring(&mut self) {
        let (Some(key), Some(account)) =
            (self.settings.key.clone(), self.settings.keyring_account())
        else {
            return;
        };
        let stored = match self.keyring.load_key(&account) {
            Ok(Some(entry)) if !self.removal_is_for(&account, &entry) => Ok(false),
            Ok(_) => self.store_recorded(&account, &key).map(|()| true),
            Err(refusal) => Err(FileKeyReason::Refused(refusal)),
        };
        let stored = match stored {
            Ok(stored) => stored,
            Err(reason) => {
                if let FileKeyReason::Refused(
                    KeyringRefusal::Locked(why) | KeyringRefusal::Failed(why),
                )
                | FileKeyReason::NotSaved(why) = &reason
                {
                    eprintln!("pluxy-app: the kept management key stays in its file: {why}");
                }
                self.file_key_reason = Some(reason);
                return;
            }
        };
        let mut next = Settings {
            key: None,
            keyring: true,
            ..self.settings.clone()
        };
        match self.save_next(&mut next) {
            Ok(()) => self.settings = next,
            Err(e) if stored => {
                eprintln!("pluxy-app: the kept management key stays in its file: {e}");
                if !self.settings.keyring {
                    self.forget_entry(account, Some(key));
                }
                self.file_key_reason = Some(FileKeyReason::NotSaved(e));
            }
            Err(e) => {
                eprintln!("pluxy-app: the app uses the keyring's newer management key, but {e}");
                self.settings = next;
            }
        }
        self.retry_keyring_removals();
    }

    fn removal_is_for(&self, account: &str, entry: &str) -> bool {
        let digest = key_digest(entry);
        self.settings
            .keyring_removals
            .iter()
            .any(|r| r.account == account && r.sha256.as_deref() == Some(digest.as_str()))
    }

    fn file_key_reason(&self) -> Option<&FileKeyReason> {
        self.settings
            .key
            .as_ref()
            .and(self.file_key_reason.as_ref())
    }

    fn held_key(&self) -> Option<String> {
        self.key.as_ref().map(ManagementKey::current)
    }

    fn read_kept_key(&mut self) -> Result<Option<ManagementKey>, String> {
        if !self.settings.keyring {
            return Ok(self.settings.key.clone().map(ManagementKey::given));
        }
        let Some(account) = self.settings.keyring_account() else {
            return Ok(None);
        };
        let kept = match self.keyring.load_key(&account) {
            Ok(Some(key)) => Some(ManagementKey::given(key)),
            Ok(None) => {
                self.settings.keyring = false;
                if let Err(e) = self.settings.save(&self.dirs.settings()) {
                    eprintln!("pluxy-app: {e}");
                }
                None
            }
            Err(KeyringRefusal::Absent(why)) => return Err(format!("The kept management key is in this computer's keyring, which the app cannot use now ({why}). Sign in again, or restart the app once the keyring is back.")),
            Err(KeyringRefusal::Locked(why) | KeyringRefusal::Failed(why)) => return Err(format!("The kept management key could not be read from the keyring ({why}). Sign in again, or restart the app to try again.")),
        };
        self.retry_keyring_removals();
        Ok(kept)
    }

    fn keep_key(&mut self, next: &mut Settings, key: &str) -> Result<KeptIn, String> {
        let account = next
            .keyring_account()
            .ok_or("the app keeps a key only for a local or remote core")?;
        let kept = self.keep_at(&account, key)?;
        match &kept {
            KeptIn::Keyring => {
                next.key = None;
                next.keyring = true;
            }
            KeptIn::File(..) => {
                next.key = Some(key.to_owned());
                next.keyring = false;
            }
        }
        Ok(kept)
    }

    fn keep_at(&mut self, account: &str, key: &str) -> Result<KeptIn, String> {
        match self.store_recorded(account, key) {
            Ok(()) => Ok(KeptIn::Keyring),
            Err(FileKeyReason::Refused(reason @ KeyringRefusal::Absent(_))) => {
                eprintln!(
                    "pluxy-app: the management key is kept in its file: {}",
                    reason.reason()
                );
                Ok(KeptIn::File(self.dirs.settings(), reason))
            }
            Err(FileKeyReason::Refused(reason)) => Err(reason.reason().into()),
            Err(FileKeyReason::NotSaved(why)) => {
                Err(format!("{why}. Nothing was written to the keyring"))
            }
        }
    }

    fn save_next(&self, next: &mut Settings) -> Result<(), String> {
        next.keyring_removals = self.settings.keyring_removals.clone();
        next.protect_active_entries();
        next.save(&self.dirs.settings())
    }

    fn undo_keep(&mut self, next: &Settings, key: &str) {
        let was = &self.settings;
        if next.keyring && !(was.keyring && was.keyring_account() == next.keyring_account()) {
            if let Some(account) = next.keyring_account() {
                self.forget_entry(account, Some(key.to_owned()));
            }
        }
    }

    fn stale_entry(was: &Settings, now: &Settings) -> Option<String> {
        if !was.keyring || (now.keyring && now.keyring_account() == was.keyring_account()) {
            return None;
        }
        was.keyring_account()
    }

    fn forget_entry(&mut self, account: String, key: Option<String>) {
        match self.keyring.erase_key(&account) {
            Ok(()) => self.retry_keyring_removals(),
            Err(refusal) => {
                let sha256 = key.as_deref().map(key_digest);
                self.keep_for_removal(KeyringRemoval { account, sha256 }, &refusal)
            }
        }
    }

    fn note_removal(&mut self, account: &str, refusal: &KeyringRefusal) {
        let why = refusal.reason();
        eprintln!(
            "pluxy-app: the key kept for {account} could not be removed from the keyring: {why}"
        );
        let core = account.split_once(':').map_or(account, |(_, at)| at);
        self.notices.push(format!("The app could not remove the management key it kept for {core} from this computer's keyring ({why}). It tries again the next time it can use the keyring."));
    }

    fn keep_for_removal(&mut self, removal: KeyringRemoval, refusal: &KeyringRefusal) {
        self.note_removal(&removal.account, refusal);
        self.settings
            .keyring_removals
            .retain(|r| r.account != removal.account);
        self.settings.keyring_removals.push(removal);
        if let Err(e) = self.settings.save(&self.dirs.settings()) {
            eprintln!("pluxy-app: {e}");
        }
    }

    fn erase_recorded(&self, removal: &KeyringRemoval) -> Result<bool, KeyringRefusal> {
        if let Some(expected) = &removal.sha256 {
            let Some(key) = self.keyring.load_key(&removal.account)? else {
                return Ok(false);
            };
            if key_digest(&key) != *expected {
                return Ok(false);
            }
        }
        self.keyring.erase_key(&removal.account)?;
        Ok(true)
    }

    fn retry_keyring_removals(&mut self) {
        let before = self.settings.keyring_removals.len();
        if before == 0 {
            return;
        }
        self.settings.protect_active_entries();
        let pending = std::mem::take(&mut self.settings.keyring_removals);
        let mut pending = pending.into_iter();
        let mut left = Vec::new();
        for removal in pending.by_ref() {
            match self.erase_recorded(&removal) {
                Ok(_) => {}
                Err(KeyringRefusal::Locked(_)) => {
                    left.push(removal);
                    break;
                }
                Err(_) => left.push(removal),
            }
        }
        left.extend(pending);
        let erased = left.len() < before;
        self.settings.keyring_removals = left;
        if erased {
            if let Err(e) = self.settings.save(&self.dirs.settings()) {
                eprintln!("pluxy-app: {e}");
            }
        }
    }

    fn connect(&mut self) {
        self.stop_core();
        self.gone = None;
        self.client = None;
        self.key = None;
        self.error = None;
        let s = self.settings.clone();
        let result = match s.mode {
            None => Ok(()),
            Some(Mode::Managed) => self.start_core(),
            Some(Mode::Local) => s
                .url
                .as_deref()
                .ok_or_else(|| "no address set".to_string())
                .and_then(local_origin)
                .and_then(|base| {
                    let kept = self.read_kept_key()?;
                    let client = Client::new(&base, None)
                        .checked(s.core_id.clone().filter(|_| kept.is_some()));
                    let key = match kept {
                        Some(key) => Ok(Some(key)),
                        None => self.local_cores().sign_in(&client),
                    };
                    self.client = Some(client);
                    self.key = key?;
                    Ok(())
                }),
            Some(Mode::Remote) => s
                .url
                .as_deref()
                .ok_or_else(|| "no address set".to_string())
                .and_then(remote_origin)
                .and_then(|base| {
                    let certs = match &s.ca_file {
                        Some(f) => Some(
                            fs::read(f)
                                .map_err(|e| format!("{f}: {e}"))
                                .and_then(|pem| certificates(&pem))?,
                        ),
                        None => None,
                    };
                    let route = unresolved_route(&base, s.trust_network);
                    self.client =
                        Some(Client::routed(&base, certs, route).checked(s.core_id.clone()));
                    self.key = self.read_kept_key()?;
                    Ok(())
                }),
        };
        if let Err(e) = result {
            self.error = Some(e);
        }
    }

    pub(crate) fn ensure_idle(&self) -> Result<(), String> {
        if self.working {
            return Err(BUSY.into());
        }
        Ok(())
    }

    fn detach(&mut self) -> Result<Connection, String> {
        self.ensure_idle()?;
        let placeholder = Connection {
            dirs: self.dirs.clone(),
            revision: self.revision,
            epoch: self.epoch,
            settings: self.settings.clone(),
            client: None,
            key: None,
            managed: None,
            running: self.running.clone(),
            gone: None,
            on_core_exit: None,
            recovery: Recovery::default(),
            error: None,
            outcome: self.outcome.clone(),
            views: self.views,
            bundled: self.bundled.clone(),
            bundled_refusal: None,
            stopped_by_user: false,
            working: true,
            exit_during_work: false,
            service: self.service.clone(),
            background: self.background,
            keyring: self.keyring.clone(),
            notices: Vec::new(),
            file_key_reason: self.file_key_reason.clone(),
            keyring_pending: self.keyring_pending,
            starting: self.starting,
            home_config: self.home_config.clone(),
            home: self.home.clone(),
            shows_home: self.shows_home,
            home_left: self.home_left,
        };
        Ok(std::mem::replace(self, placeholder))
    }

    fn config_path(&self) -> PathBuf {
        self.dirs.core.join("config.json")
    }

    pub fn store(&self) -> Result<Store, String> {
        Store::open(&self.dirs.cores)
    }

    fn start_core(&mut self) -> Result<(), String> {
        self.stopped_by_user = false;
        let store = self.store()?;
        let mut copied = false;
        let bundled = self.bundled.clone().filter(|b| {
            match store.install_bundled(&b.manifest, &b.place, &b.app_version) {
                Ok(now) => {
                    copied = now;
                    self.bundled_refusal = None;
                    true
                }
                Err(r) => {
                    eprintln!("pluxy-app: {}", r.message());
                    self.bundled_refusal = Some(r);
                    false
                }
            }
        });
        let st = store.state()?;
        let service = self.probe(&store).map(|(_, status)| status);
        self.background = service.is_some();
        if let Some(c) = st.candidate.clone() {
            let runs = service.filter(|s| {
                let program = store.folder(&c).join(cores::PROGRAM);
                s.answering && s.program.as_deref().is_some_and(|p| p == program)
            });
            if runs.is_some_and(|s| self.attach_service(&store, &c, &s).is_ok()) {
                let mut done = ended(&store, &st, None, Some(&c));
                done.chosen_by = st.chosen_by;
                done.failed = None;
                return store.save_state(&done);
            }
            if let Some(kept) = ConfigSnapshot::kept(&store, &self.config_path())? {
                kept.restore()?;
            }
            let reason = format!("the app stopped while core {c} was starting");
            let failed = Some(cores::Failed {
                version: c.clone(),
                reason: reason.clone(),
            });
            let Some(last) = last_good(&store, &st, &c, true) else {
                store.save_state(&ended(&store, &st, failed, None))?;
                return match st.selected {
                    Some(_) => Err(reason),
                    None => Ok(()),
                };
            };
            let ran = self
                .run_version(&store, &last)
                .map_err(|e| format!("{reason}; core {last} did not start either: {e}"));
            let saved = store.save_state(&ended(
                &store,
                &st,
                failed,
                ran.is_ok().then_some(last.as_str()),
            ));
            ran?;
            return saved.map_err(|e| {
                format!("{reason}; core {last} runs, but the app could not record that: {e}")
            });
        }
        if let Some(b) = bundled {
            let step = bundled_move(&st, b.version(), &b.app_version);
            if step != BundledMove::Stay {
                let switch = step == BundledMove::Switch;
                let mut marked = st.clone();
                marked.bundled_for = Some(b.app_version.clone());
                if switch {
                    marked.chosen_by = Some(Chooser::App);
                }
                match store.save_state(&marked) {
                    Ok(()) if switch => {
                        return match self.switch(&store, b.version(), false, copied, Chooser::App) {
                            Ok(()) => Ok(()),
                            Err(_) if self.managed.is_some() => Ok(()),
                            Err(e) => Err(e),
                        };
                    }
                    Ok(()) => {}
                    Err(e) => eprintln!("pluxy-app: not moving to the bundled core: {e}"),
                }
            }
        }
        let Some(id) = st.selected else {
            return match &self.bundled_refusal {
                Some(r) => Err(r.message().to_string()),
                None => Ok(()),
            };
        };
        self.run_version(&store, &id)
    }

    fn run_version(&mut self, store: &Store, id: &str) -> Result<(), String> {
        if self.background {
            return self.run_background(store, id);
        }
        let program = store.program(id)?;
        let expected = store.version(id)?;
        let name = store.folder(id).join(cores::PROGRAM);
        let core = ManagedCore::start(program, &name, &self.dirs.core, self.on_core_exit.clone())?;
        let key = ready(&core, &self.config_path(), expected.as_deref())?;
        self.gone = Some(core.gone());
        self.client = Some(Client::for_core(core.base(), &core)?.checked(None));
        self.key = Some(key);
        self.managed = Some(core);
        self.running = Some(id.to_string());
        self.recovery.running();
        self.error = None;
        Ok(())
    }

    fn run_background(&mut self, store: &Store, id: &str) -> Result<(), String> {
        let program = store.program(id)?;
        let name = store.folder(id).join(cores::PROGRAM);
        let cfg = crate::managed::core_config(&program, &name, &self.dirs.core)?;
        let status = background::service_call(&self.service, &program, &name, Verb::Install, &cfg)
            .map_err(|f| f.message)?;
        self.attach_service(store, id, &status)
    }

    fn attach_service(
        &mut self,
        store: &Store,
        id: &str,
        status: &background::Status,
    ) -> Result<(), String> {
        let expected = store.version(id)?;
        let cfg = self.config_path();
        let base = format!("http://{}", crate::managed::listen_addr(&cfg)?);
        let (client, key) = ready_background(&base, &cfg, status.pid, expected.as_deref())?;
        self.gone = None;
        self.client = Some(client);
        self.key = Some(key);
        self.running = Some(id.to_string());
        self.recovery.running();
        self.error = None;
        Ok(())
    }

    fn control(&self, verb: Verb) -> Result<background::Status, String> {
        let store = self.store()?;
        let id = match &self.running {
            Some(id) => id.clone(),
            None => store.state()?.selected.ok_or(MISSING)?,
        };
        let program = store.program(&id)?;
        let name = store.folder(&id).join(cores::PROGRAM);
        background::service_call(&self.service, &program, &name, verb, &self.config_path())
            .map_err(|f| f.message)
    }

    fn runs_core(&self) -> bool {
        self.managed.is_some() || (self.background && self.client.is_some())
    }

    pub fn quit_stops_core(&self) -> bool {
        self.settings.mode == Some(Mode::Managed) && !self.background
    }

    pub(crate) fn local_cores(&self) -> LocalCores {
        LocalCores {
            home: self.home_config.clone(),
            service: self.service.clone(),
            cores: self.dirs.cores.clone(),
            config: self.config_path(),
        }
    }

    pub fn background_query(&self) -> BackgroundQuery {
        BackgroundQuery {
            service: self.service.clone(),
            cores: self.dirs.cores.clone(),
            config: self.config_path(),
            managed: self.settings.mode == Some(Mode::Managed),
            asked: self.install_choices().keep_running,
        }
    }

    fn install_choices(&self) -> InstallChoices {
        fs::read(self.dirs.config.join(INSTALL_CHOICES))
            .ok()
            .and_then(|b| serde_json::from_slice(&b).ok())
            .unwrap_or_default()
    }

    pub fn remove_taken_background(&mut self, approved: &Path) -> Result<(), String> {
        self.ensure_idle()?;
        self.require_managed()?;
        if !background::SUPPORTED {
            return Err(background::UNSUPPORTED.into());
        }
        let store = self.store()?;
        let ours = self.config_path();
        let (id, status) = service_status(&self.service, &store, &ours)?;
        if !status.installed || status.runs(&ours) {
            return Ok(());
        }
        if !approved.is_absolute()
            || status.config.as_deref().map(Path::as_os_str) != Some(approved.as_os_str())
        {
            return Err("The background service changed. Check the config and try again.".into());
        }
        let program = store.program(&id)?;
        let name = store.folder(&id).join(cores::PROGRAM);
        background::service_call(&self.service, &program, &name, Verb::Remove, approved)
            .map_err(|f| f.message)?;
        self.apply_install_choices().map(|_| ())
    }

    fn taken_by_another(&self) -> Result<Option<Option<String>>, String> {
        let store = self.store()?;
        let ours = self.config_path();
        let (_, status) = service_status(&self.service, &store, &ours)?;
        Ok((status.installed && !status.runs(&ours))
            .then(|| status.config.map(|c| c.display().to_string())))
    }

    pub fn set_background(&mut self, on: bool) -> Result<(), String> {
        self.ensure_idle()?;
        self.require_managed()?;
        if !background::SUPPORTED {
            return Err(background::UNSUPPORTED.into());
        }
        self.revision += 1;
        if !on {
            self.control(Verb::Remove)?;
            self.background = false;
            self.connect();
            return self.error.clone().map_or(Ok(()), Err);
        }
        let store = self.store()?;
        let id = store
            .state()?
            .selected
            .ok_or(background::NOTHING_INSTALLED)?;
        let held = self
            .managed
            .as_ref()
            .and_then(ManagedCore::hold)
            .map(|h| Arc::downgrade(&h));
        self.stop_core();
        released(held);
        let program = store.program(&id)?;
        let name = store.folder(&id).join(cores::PROGRAM);
        let cfg = crate::managed::core_config(&program, &name, &self.dirs.core)?;
        if let Err(f) =
            background::service_call(&self.service, &program, &name, Verb::Install, &cfg)
        {
            let _ = background::service_call(&self.service, &program, &name, Verb::Remove, &cfg);
            self.background = false;
            self.connect();
            return Err(f.message);
        }
        self.background = true;
        self.connect();
        self.error.clone().map_or(Ok(()), Err)
    }

    pub fn dirs(&self) -> &Dirs {
        &self.dirs
    }

    pub fn apply_install_choices(&mut self) -> Result<InstallChoicesApplied, String> {
        let path = self.dirs.config.join(INSTALL_CHOICES);
        let Ok(bytes) = fs::read(&path) else {
            return Ok(InstallChoicesApplied::Nothing);
        };
        let mut choices: InstallChoices = serde_json::from_slice(&bytes).unwrap_or_default();
        if !choices.keep_running {
            let _ = fs::remove_file(&path);
            return Ok(InstallChoicesApplied::Nothing);
        }
        if self.settings.mode != Some(Mode::Managed) || !self.runs_core() {
            return Ok(InstallChoicesApplied::Nothing);
        }
        if let Some(config) = self.taken_by_another()? {
            let tell = !choices.told;
            if tell {
                choices.told = true;
                let bytes = serde_json::to_vec(&choices).map_err(|e| e.to_string())?;
                write_private(&path, &bytes).map_err(|e| e.to_string())?;
                let text = background_waits(config.as_deref());
                eprintln!("pluxy-app: {text}");
                self.notices.push(text);
            }
            return Ok(InstallChoicesApplied::Waiting { config, tell });
        }
        let applied = self.set_background(true);
        if applied.as_ref().err().map(String::as_str) != Some(BUSY) {
            let _ = fs::remove_file(&path);
        }
        applied.map(|()| InstallChoicesApplied::KeptRunning)
    }

    pub fn uninstall_core(&mut self) -> Result<Option<background::Uninstalled>, String> {
        self.ensure_idle()?;
        if self.settings.mode != Some(Mode::Managed) || !self.dirs.core.exists() {
            return Ok(None);
        }
        let store = self.store()?;
        let Some(id) = store.state()?.selected else {
            return Ok(None);
        };
        let program = store.program(&id)?;
        let name = store.folder(&id).join(cores::PROGRAM);
        let held = self
            .managed
            .as_ref()
            .and_then(ManagedCore::hold)
            .map(|h| Arc::downgrade(&h));
        self.stop_core();
        released(held);
        let report =
            background::uninstall_call(&self.service, &program, &name, &self.config_path())
                .map_err(|f| f.message)?;
        self.background = false;
        self.client = None;
        self.key = None;
        Ok(Some(report))
    }

    pub fn erase_kept_keys(&mut self) -> Result<usize, String> {
        self.ensure_idle()?;
        let active = self
            .settings
            .active_entries()
            .map(|account| KeyringRemoval {
                account,
                sha256: None,
            });
        let mut erased = Vec::new();
        let mut failed = Vec::new();
        let recorded = active.chain(self.settings.keyring_removals.iter().cloned());
        let files = self.settings.file_entries().filter(|file| {
            !self
                .settings
                .keyring_removals
                .iter()
                .any(|r| r.account == file.account)
        });
        for (entry, known) in recorded.map(|e| (e, true)).chain(files.map(|e| (e, false))) {
            if erased.contains(&entry.account) {
                continue;
            }
            match self.erase_recorded(&entry) {
                Ok(true) => erased.push(entry.account),
                Ok(false) => {}
                Err(KeyringRefusal::Absent(_)) if !known => {}
                Err(refusal) => failed.push(format!("{}: {}", entry.account, refusal.reason())),
            }
        }
        if failed.is_empty() {
            Ok(erased.len())
        } else {
            Err(failed.join("; "))
        }
    }

    pub fn stop_core(&mut self) {
        self.stopped_by_user = false;
        self.recovery.cancel();
        if self.settings.mode == Some(Mode::Managed) {
            self.client = None;
            self.key = None;
            self.error = None;
        }
        if let Some(mut core) = self.managed.take() {
            core.stop();
            self.client = None;
            self.key = None;
        }
        self.running = None;
    }

    pub fn stop_by_user(&mut self) -> Result<(), String> {
        self.ensure_idle()?;
        if self.settings.mode != Some(Mode::Managed) {
            return Err(
                "the app stops only the pluxy it runs itself, and it runs none here".into(),
            );
        }
        if self.background {
            self.control(Verb::Stop)?;
        }
        self.stop_core();
        self.stopped_by_user = true;
        Ok(())
    }

    fn require_managed(&self) -> Result<(), String> {
        if self.settings.mode != Some(Mode::Managed) {
            return Err("the app runs no core of its own in this mode".into());
        }
        Ok(())
    }

    pub fn core_source(&self) -> Result<String, String> {
        self.require_managed()?;
        self.settings
            .core_source
            .clone()
            .ok_or_else(|| "set a core source first".into())
    }

    pub fn install_target(&self) -> Result<InstallTarget, String> {
        Ok(InstallTarget {
            source: self.core_source()?,
            store: self.store()?,
        })
    }

    pub fn prepare_rollback(&self, id: &str) -> Result<(), String> {
        self.require_managed()?;
        let store = self.store()?;
        if !store.installed(id) {
            return Err(format!(
                "core {id} is not installed: there is nothing to roll back to"
            ));
        }
        if self.running.as_deref() == Some(id)
            && self.managed.as_ref().is_some_and(|m| m.exited().is_none())
        {
            return Err(format!("core {id} already runs"));
        }
        store.program(id).map(|_| ())
    }

    pub fn prepare_adopt(&self) -> Result<(PathBuf, String, u64), String> {
        self.require_managed()?;
        let path = core_program(self.settings.core_path.as_deref())?;
        self.refuse_bundled(&path)?;
        let (sha, size) = Store::inspect(&path)?;
        Ok((path, sha, size))
    }

    fn refuse_bundled(&self, path: &Path) -> Result<(), String> {
        if self.settings.core_path.as_deref().is_none_or(str::is_empty) {
            if let Some(b) = self.bundled.as_ref().filter(|b| b.is_program(path)) {
                return Err(format!(
                    "{} is the core that came with the app, which the app installs itself as core {}",
                    path.display(),
                    b.version()
                ));
            }
        }
        Ok(())
    }

    pub fn apply(&mut self, change: CoreChange) -> Result<(), String> {
        self.ensure_idle()?;
        self.require_managed()?;
        let store = self.store()?;
        match change {
            CoreChange::Install(staged) => {
                let fresh = !store.installed(staged.version());
                let version = staged.version().to_string();
                let id = self.replacing(&store, &version, || store.install(staged))?;
                self.switch(&store, &id, fresh, true, Chooser::Person)
            }
            CoreChange::Rollback(id) => {
                if !store.installed(&id) {
                    return Err(format!(
                        "core {id} is not installed: there is nothing to roll back to"
                    ));
                }
                self.switch(&store, &id, false, false, Chooser::Person)
            }
            CoreChange::Adopt { path, sha256, size } => {
                let adopted = Store::adopted_id(&sha256);
                let fresh = !store.installed(&adopted);
                let (id, copied) =
                    self.replacing(&store, &adopted, || store.adopt(&path, &sha256, size))?;
                let pending = self.settings.core_path.take();
                if let Err(e) = self.settings.save(&self.dirs.settings()) {
                    self.settings.core_path = pending;
                    if fresh {
                        store.remove(&id);
                    }
                    return Err(e);
                }
                let r = self.switch(&store, &id, fresh, copied, Chooser::Person);
                if r.is_err() {
                    self.settings.core_path = pending;
                    let _ = self.settings.save(&self.dirs.settings());
                }
                r
            }
        }
    }

    pub(crate) fn replacing<T>(
        &mut self,
        store: &Store,
        id: &str,
        put: impl FnOnce() -> Result<T, String>,
    ) -> Result<T, String> {
        let stopped = cfg!(windows) && self.running.as_deref() == Some(id);
        if stopped {
            self.revision += 1;
            self.stop_core();
        }
        put().map_err(|e| {
            if !stopped {
                return e;
            }
            let again = match self.run_version(store, id) {
                Ok(()) => return format!("{e}; core {id} runs again"),
                Err(again) => again,
            };
            let msg = format!("{e}; core {id} did not start again: {again}");
            match store.state() {
                Ok(st) => {
                    let failed = cores::Failed {
                        version: id.to_string(),
                        reason: again,
                    };
                    self.back(store, &st, id, msg, true, Some(failed))
                }
                Err(why) => {
                    let msg =
                        format!("{msg}; the app could not read which version ran before: {why}");
                    self.error = Some(msg.clone());
                    msg
                }
            }
        })
    }

    fn back(
        &mut self,
        store: &Store,
        st: &cores::State,
        id: &str,
        mut msg: String,
        tried: bool,
        failed: Option<cores::Failed>,
    ) -> String {
        let last = last_good(store, st, id, tried);
        let mut runs = None;
        if let Some(last) = &last {
            match self.run_version(store, last) {
                Ok(()) => {
                    msg.push_str(&format!("; core {last} runs again"));
                    runs = Some(last.as_str());
                }
                Err(e) => msg.push_str(&format!("; core {last} did not start either: {e}")),
            }
        }
        if failed.is_some() || runs.is_some_and(|r| st.selected.as_deref() != Some(r)) {
            if let Err(e) = store.save_state(&ended(store, st, failed, runs)) {
                msg.push_str(&format!(" (the app could not record that: {e})"));
            }
        }
        if runs.is_none() {
            self.error = Some(msg.clone());
        }
        msg
    }

    fn switch(
        &mut self,
        store: &Store,
        id: &str,
        fresh: bool,
        replaced: bool,
        who: Chooser,
    ) -> Result<(), String> {
        self.revision += 1;
        let st = store.state()?;
        self.stop_core();
        self.client = None;
        self.key = None;
        self.error = None;
        let snapshot = match ConfigSnapshot::take(store, &self.config_path()) {
            Ok(s) => s,
            Err(e) => {
                return Err(self.back(
                    store,
                    &st,
                    id,
                    format!("the app could not keep a copy of the config: {e}"),
                    replaced,
                    None,
                ))
            }
        };
        let mut marked = st.clone();
        marked.candidate = Some(id.to_string());
        if let Err(e) = store.save_state(&marked) {
            return Err(self.back(
                store,
                &st,
                id,
                format!("the app could not record the switch: {e}"),
                replaced,
                None,
            ));
        }
        let started = self.run_version(store, id).and_then(|()| {
            let mut done = st.clone();
            if done.selected.as_deref() != Some(id) {
                done.previous = done.selected.take();
            }
            done.selected = Some(id.to_string());
            done.chosen_by = Some(who);
            done.candidate = None;
            done.failed = None;
            store
                .save_state(&done)
                .map(|()| done)
                .map_err(|e| format!("the app could not record the switch: {e}"))
        });
        let why = match started {
            Ok(done) => {
                let bundled = self.bundled.as_ref().map(|b| b.version());
                let keep: Vec<&str> = [done.selected.as_deref(), done.previous.as_deref(), bundled]
                    .into_iter()
                    .flatten()
                    .collect();
                store.prune(&keep);
                return Ok(());
            }
            Err(why) => why,
        };
        self.stop_core();
        let mut msg = format!("core {id} did not start: {why}");
        if let Err(e) = snapshot.restore() {
            msg.push_str(&format!(
                "; the app could not put the config back ({e}), so no core runs. What to put back is kept in {}; the app tries again at its next start",
                snapshot.kept_at(store).display()
            ));
            self.error = Some(msg.clone());
            return Err(msg);
        }
        msg.push_str("; its config was put back as it was");
        if fresh {
            store.remove(id);
        }
        let failed = cores::Failed {
            version: id.to_string(),
            reason: why,
        };
        Err(self.back(store, &st, id, msg, true, Some(failed)))
    }

    pub fn record_outcome(
        &mut self,
        action: &'static str,
        version: &str,
        result: &'static str,
        detail: Option<String>,
    ) {
        let seq = self.outcome.as_ref().map_or(0, |o| o.seq) + 1;
        self.outcome = Some(Outcome {
            seq,
            action,
            version: version.to_string(),
            result,
            detail,
        });
    }

    pub fn versions(&self) -> Versions {
        let mut v = Versions {
            source: self.settings.core_source.clone(),
            outcome: self.outcome.clone(),
            ..Versions::default()
        };
        v.bundled = self.bundled.as_ref().map(|b| BundledView {
            version: b.version().to_string(),
            problem: self
                .bundled_refusal
                .as_ref()
                .map(|r| r.message().to_string()),
        });
        match self.store() {
            Ok(store) => {
                v.installed = store.list();
                if let Ok(st) = store.state() {
                    v.selected = st.selected;
                    v.previous = st.previous;
                    v.failed = st.failed;
                }
            }
            Err(e) => v.source_error = Some(e),
        }
        if let Some(src) = &self.settings.core_source {
            match cores::available(src) {
                Ok(a) => v.available = a,
                Err(e) => v.source_error = Some(e),
            }
        }
        v
    }

    pub fn resume_core(&mut self) -> Result<(), String> {
        self.ensure_idle()?;
        if self.settings.mode != Some(Mode::Managed) {
            return Err("the app runs no core of its own in this mode".into());
        }
        if self.managed.as_ref().is_some_and(|m| m.exited().is_none())
            || (self.background && self.client.is_some())
        {
            return Ok(());
        }
        self.stop_core();
        let result = self.start_core();
        if let Err(e) = &result {
            self.error = Some(e.clone());
        }
        result?;
        if !self.runs_core() {
            return Err(MISSING.into());
        }
        Ok(())
    }

    pub fn repair_core(&mut self) -> Result<(), String> {
        self.ensure_idle()?;
        self.require_managed()?;
        let store = self.store()?;
        let Some(id) = store.state()?.selected else {
            return self.resume_core();
        };
        let name = store.folder(&id).join(cores::PROGRAM);
        let config = self.config_path();
        let done = background::repair(&self.service, &store.program(&id)?, &name, &config)
            .inspect_err(|e| self.error = Some(e.clone()))?;
        self.resume_core()?;
        if done.listen_from.is_some() {
            if let Err(e) =
                background::point_tools_here(&self.service, &store.program(&id)?, &name, &config)
            {
                eprintln!("pluxy-app: pointing the coding tools at the new address: {e}");
            }
        }
        Ok(())
    }

    pub fn core_exited(&mut self) -> Option<(u64, Instant)> {
        if self.working {
            self.exit_during_work = true;
            return None;
        }
        if self.settings.mode != Some(Mode::Managed) || !self.recovery.armed() {
            return None;
        }
        let why = self.managed.as_ref().and_then(ManagedCore::exited)?;
        if self.recovery.plan().is_none() {
            self.client = None;
            self.key = None;
            self.recovery.schedule(Instant::now(), why);
        }
        self.recovery.plan()
    }

    pub fn recover_core(&mut self, generation: u64) -> Option<(u64, Instant)> {
        if self.working
            || self.settings.mode != Some(Mode::Managed)
            || !self.recovery.begin(generation, Instant::now())
        {
            return None;
        }
        #[cfg(feature = "native-test")]
        eprintln!("native-test: recovery-attempt {{\"generation\":{generation}}}");
        self.managed.take();
        self.running = None;
        if let Err(e) = self.start_core() {
            self.error = Some(e.clone());
            self.recovery.schedule(Instant::now(), e);
            return self.recovery.plan();
        }
        self.core_exited()
    }

    pub fn restart_core(&mut self) -> Result<(), String> {
        self.ensure_idle()?;
        self.revision += 1;
        self.require_managed()?;
        if self.background {
            if let Err(e) = self.control(Verb::Restart) {
                self.stop_core();
                self.error = Some(e.clone());
                return Err(e);
            }
        }
        self.connect();
        if self.error.is_none() && !self.runs_core() {
            return Err(MISSING.into());
        }
        self.error.clone().map_or(Ok(()), Err)
    }

    pub fn follow_listen(&mut self, from: &str, listen: &str) -> Result<bool, String> {
        if self.working
            || self.settings.mode != Some(Mode::Managed)
            || self.client.as_ref().map(Client::base) != Some(from)
        {
            return Ok(false);
        }
        let next_addr: SocketAddr = if let Ok(a) = listen.parse() {
            a
        } else if let Some(Ok(port)) = listen.strip_prefix("localhost:").map(str::parse::<u16>) {
            SocketAddr::from(([127, 0, 0, 1], port))
        } else {
            return Ok(false);
        };
        let connect_addr = if next_addr.ip().is_unspecified() {
            match next_addr {
                SocketAddr::V4(v4) => SocketAddr::from(([127, 0, 0, 1], v4.port())),
                SocketAddr::V6(v6) => SocketAddr::from(([0, 0, 0, 0, 0, 0, 0, 1], v6.port())),
            }
        } else {
            next_addr
        };
        let next_base = format!("http://{connect_addr}");
        if self.client.as_ref().map(Client::base) == Some(next_base.as_str()) {
            return Ok(false);
        }
        if let Some(core) = self.managed.as_mut() {
            let known = self.client.as_ref().and_then(Client::known_core);
            let client = Client::for_core(&next_base, core)?.checked(known);
            core.set_base(next_base);
            self.client = Some(client);
            self.revision += 1;
            return Ok(true);
        }
        if self.background && self.client.is_some() {
            let known = self.client.as_ref().and_then(Client::known_core);
            self.client = Some(Client::new(&next_base, None).checked(known));
            self.revision += 1;
            return Ok(true);
        }
        Ok(false)
    }

    pub(crate) fn prepare_key(&self, change: Option<Change>) -> Result<KeyTarget, String> {
        if let (None, Some(home)) = (&change, self.shown_home()) {
            return self.prepare_home_key(home.client.base(), &home.id, &home.name);
        }
        let ch = change.unwrap_or_else(|| Change {
            mode: self.settings.mode,
            url: self.settings.url.clone(),
            ca_file: self.settings.ca_file.clone(),
            core_path: None,
            core_source: None,
        });
        let mode = ch.mode.ok_or("choose a local or remote core")?;
        let url = ch.url.as_deref().unwrap_or("");
        let base = match mode {
            Mode::Local => local_origin(url)?,
            Mode::Remote => remote_origin(url)?,
            Mode::Managed => return Err("the app signs in to its own core by itself".into()),
        };
        let trust_network = self.trusts(mode, &base);
        let ca_file = ch.ca_file.filter(|f| !f.is_empty() && mode == Mode::Remote);
        let certs = match &ca_file {
            Some(f) => Some(certificates(
                &fs::read(f).map_err(|e| format!("certificate authority {f}: {e}"))?,
            )?),
            None => None,
        };
        let previous = match (self.shown_home(), self.settings.mode) {
            (Some(home), _) => Some(home.client.base().to_owned()),
            (None, Some(Mode::Local | Mode::Remote)) => self.settings.url.clone(),
            (None, Some(Mode::Managed)) => Some("the pluxy this app runs".into()),
            (None, None) => None,
        };
        let client = Client::routed(&base, certs.clone(), unresolved_route(&base, trust_network))
            .checked(None);
        Ok(KeyTarget {
            link: Link::of(&client).filter(|l| *l != Link::TailscaleOff),
            client,
            revision: self.revision,
            certs,
            previous,
            tailscale_shaped: false,
            home: None,
            names_hidden: false,
            settings: Settings {
                mode: Some(mode),
                url: Some(base),
                ca_file,
                trust_network,
                ..Settings::default()
            },
        })
    }

    pub(crate) fn prepare_home_key(
        &self,
        address: &str,
        id: &str,
        name: &str,
    ) -> Result<KeyTarget, String> {
        let (mode, base) = home_origin(address)?;
        let id = home_id(id)?;
        let trust_network = self.trusts_home(&base);
        let client = Client::routed(&base, None, unresolved_route(&base, trust_network))
            .checked(Some(id.clone()));
        Ok(KeyTarget {
            link: Link::of(&client).filter(|l| *l != Link::TailscaleOff),
            client,
            revision: self.revision,
            certs: None,
            previous: None,
            tailscale_shaped: false,
            home: Some(HomeTarget {
                id,
                name: name.to_owned(),
            }),
            names_hidden: false,
            settings: Settings {
                mode: Some(mode),
                url: Some(base),
                trust_network,
                ..Settings::default()
            },
        })
    }

    fn trusts_home(&self, base: &str) -> bool {
        self.settings
            .home
            .as_ref()
            .is_some_and(|h| h.url == base && h.trust_network)
            && Url::parse(base).is_ok_and(|u| plain_elsewhere(&u))
    }

    fn trusts(&self, mode: Mode, base: &str) -> bool {
        mode == Mode::Remote
            && self.settings.mode == Some(Mode::Remote)
            && self.settings.url.as_deref() == Some(base)
            && self.settings.trust_network
            && Url::parse(base).is_ok_and(|u| plain_elsewhere(&u))
    }

    fn ensure_current(&self, target: &KeyTarget) -> Result<(), String> {
        self.ensure_idle()?;
        if self.revision != target.revision {
            return Err(CHANGED.into());
        }
        Ok(())
    }

    pub(crate) fn finish_key(
        &mut self,
        target: KeyTarget,
        key: &str,
        remember: bool,
    ) -> Result<(), String> {
        self.ensure_current(&target)?;
        check_key(&target.client, key)?;
        self.commit_key(target, ManagementKey::given(key.to_owned()), remember)
    }

    fn commit_key(
        &mut self,
        mut target: KeyTarget,
        management_key: ManagementKey,
        remember: bool,
    ) -> Result<(), String> {
        self.ensure_current(&target)?;
        let key = &management_key.current();
        if let Some(home) = target.home.take() {
            return self.commit_home(target, home, key, remember);
        }
        let same = same_core(&self.settings, &target.settings);
        target.settings.core_id = target.client.known_core();
        let known = self
            .client
            .as_ref()
            .and_then(Client::known_core)
            .or_else(|| self.settings.core_id.clone());
        let same_core_as_before = same && known.is_some() && known == target.settings.core_id;
        if same {
            target.settings.home = self.settings.home.clone();
        }
        let kept = if remember {
            Some(self.keep_key(&mut target.settings, key)
                .map_err(|why| format!("{NOT_KEPT}: {why}. Sign in again and allow the keyring, or leave \"Keep the key on this device\" unticked to use the key until the app quits."))?)
        } else {
            None
        };
        let removed = self.background;
        if removed {
            if let Err(e) = self.control(Verb::Remove) {
                self.undo_keep(&target.settings, key);
                return Err(e);
            }
            self.background = false;
        }
        if let Err(e) = self.save_next(&mut target.settings) {
            self.undo_keep(&target.settings, key);
            if removed {
                self.connect();
            }
            return Err(e);
        }
        let stale = Self::stale_entry(&self.settings, &target.settings);
        let stale_key = self.held_key();
        let was_home = self.settings.home.clone();
        self.stop_core();
        self.gone = None;
        self.revision += 1;
        if !same_core_as_before {
            self.epoch += 1;
        }
        self.settings = target.settings;
        if matches!(kept, Some(KeptIn::Keyring)) {
            self.retry_keyring_removals();
        }
        self.client = Some(target.client);
        self.key = Some(management_key);
        self.error = None;
        self.shows_home = false;
        if let Some(KeptIn::File(file, refusal)) = kept {
            self.notices.push(format!(
                "The app keeps this management key in {}, a file only you can read, {}.",
                shown_path(&file.display().to_string()),
                kept_in_file_because(&refusal)
            ));
            self.file_key_reason = Some(FileKeyReason::Refused(refusal));
        }
        if let Some(account) = stale {
            self.forget_entry(account, stale_key);
        }
        if !same {
            self.forget_home_entry(was_home);
        }
        Ok(())
    }

    fn commit_home(
        &mut self,
        target: KeyTarget,
        home: HomeTarget,
        key: &str,
        remember: bool,
    ) -> Result<(), String> {
        let mode = target.settings.mode.ok_or("your home has no mode")?;
        let mut next = HomeSettings {
            url: target
                .settings
                .url
                .clone()
                .ok_or("your home has no address")?,
            id: home.id.clone(),
            trust_network: target.settings.trust_network,
            ..HomeSettings::default()
        };
        let kept = if remember {
            Some(self.keep_at(&next.account(), key)
                .map_err(|why| format!("{NOT_KEPT}: {why}. Switch to your home again and allow the keyring, or leave \"Keep the key on this device\" unticked to use the key until the app quits."))?)
        } else {
            None
        };
        match &kept {
            Some(KeptIn::Keyring) => next.keyring = true,
            Some(KeptIn::File(..)) => next.key = Some(key.to_owned()),
            None => {}
        }
        let was = self.settings.home.clone();
        let mut settings = self.settings.clone();
        settings.home = Some(next.clone());
        if let Err(e) = self.save_next(&mut settings) {
            if next.keyring && !was.as_ref().is_some_and(|w| w.keyring && w.url == next.url) {
                self.forget_entry(next.account(), Some(key.to_owned()));
            }
            return Err(e);
        }
        let stale = was
            .filter(|w| w.keyring && !(next.keyring && w.url == next.url))
            .map(|w| w.account());
        let stale_key = self.home.as_ref().map(|h| h.key.current());
        self.settings = settings;
        if next.keyring {
            self.retry_keyring_removals();
        }
        self.home = Some(Home {
            mode,
            id: home.id,
            name: home.name,
            client: target.client,
            key: ManagementKey::given(key.to_owned()),
        });
        self.home_left = false;
        self.shows_home = true;
        self.revision += 1;
        if let Some(KeptIn::File(file, refusal)) = kept {
            self.notices.push(format!(
                "The app keeps your home's management key in {}, a file only you can read, {}.",
                shown_path(&file.display().to_string()),
                kept_in_file_because(&refusal)
            ));
        }
        if let Some(account) = stale {
            self.forget_entry(account, stale_key);
        }
        Ok(())
    }

    fn shown_home(&self) -> Option<&Home> {
        self.home.as_ref().filter(|_| self.shows_home)
    }

    pub fn show_device(&mut self) -> Result<(), String> {
        self.ensure_idle()?;
        if std::mem::take(&mut self.shows_home) {
            self.revision += 1;
        }
        Ok(())
    }

    pub(crate) fn kept_home(
        &mut self,
        address: &str,
        id: &str,
    ) -> Result<Option<KeptHome>, String> {
        self.ensure_idle()?;
        let (mode, base) = home_origin(address)?;
        let id = home_id(id)?;
        let elsewhere = self
            .settings
            .home
            .as_ref()
            .is_some_and(|h| h.url != base || h.id != id)
            || self
                .home
                .as_ref()
                .is_some_and(|h| h.client.base() != base || h.id != id);
        if elsewhere {
            self.forget_home()?;
        }
        let revision = self.revision;
        let kept = match &self.home {
            Some(home) => KeptHome {
                mode: home.mode,
                id,
                client: home.client.clone(),
                key: home.key.clone(),
                revision,
            },
            None => {
                let Some(key) = self.read_home_key() else {
                    return Ok(None);
                };
                let trust = self.trusts_home(&base);
                KeptHome {
                    mode,
                    client: Client::routed(&base, None, unresolved_route(&base, trust))
                        .checked(Some(id.clone())),
                    id,
                    key,
                    revision,
                }
            }
        };
        Ok(Some(kept))
    }

    pub(crate) fn show_kept_home(
        &mut self,
        held: &Held,
        address: &str,
        id: &str,
        name: &str,
    ) -> Result<bool, String> {
        let Some(kept) = self.kept_home(address, id)? else {
            return Ok(false);
        };
        same_home(&kept.client, &kept.id)?;
        match check_key_within(&kept.client, &kept.key.current(), Some(HOME_WAIT)) {
            Ok(()) => self.show_kept(kept, name).map(|()| true),
            Err(why) if why == KEY_REFUSED => {
                held.drop_key();
                self.refuse_kept(&kept).map(|()| false)
            }
            Err(why) => Err(why),
        }
    }

    pub(crate) fn show_kept(&mut self, kept: KeptHome, name: &str) -> Result<(), String> {
        self.ensure_idle()?;
        if self.revision != kept.revision {
            return Err(CHANGED.into());
        }
        self.home = Some(Home {
            mode: kept.mode,
            id: kept.id,
            name: name.to_owned(),
            client: kept.client,
            key: kept.key,
        });
        self.shows_home = true;
        self.revision += 1;
        Ok(())
    }

    pub(crate) fn refuse_kept(&mut self, kept: &KeptHome) -> Result<(), String> {
        self.ensure_idle()?;
        if self.revision != kept.revision {
            return Err(CHANGED.into());
        }
        let removed = self.forget_home_key();
        if removed.is_err() {
            self.leave_home_key(&kept.key.current());
        }
        removed
    }

    fn leave_home_key(&mut self, key: &str) {
        let Some(home) = self.settings.home.as_mut() else {
            return;
        };
        let keyring = std::mem::take(&mut home.keyring);
        home.key = None;
        let account = home.account();
        if keyring {
            self.settings
                .keyring_removals
                .retain(|r| r.account != account);
            self.settings.keyring_removals.push(KeyringRemoval {
                account,
                sha256: Some(key_digest(key)),
            });
        }
        self.home_left = true;
    }

    fn settle_left_home_key(&mut self) -> Result<(), String> {
        if !self.home_left {
            return Ok(());
        }
        self.retry_keyring_removals();
        self.settings
            .save(&self.dirs.settings())
            .map_err(|e| format!("your home's kept key could not be removed: {e}"))?;
        self.home_left = false;
        Ok(())
    }

    fn read_home_key(&mut self) -> Option<ManagementKey> {
        let home = self.settings.home.clone()?;
        if !home.keyring {
            return home.key.map(ManagementKey::given);
        }
        match self.keyring.load_key(&home.account()) {
            Ok(Some(key)) => Some(ManagementKey::given(key)),
            Ok(None) => {
                if let Some(h) = self.settings.home.as_mut() {
                    h.keyring = false;
                }
                if let Err(e) = self.settings.save(&self.dirs.settings()) {
                    eprintln!("pluxy-app: {e}");
                }
                None
            }
            Err(refusal) => {
                eprintln!(
                    "pluxy-app: your home's kept management key could not be read from the keyring: {}",
                    refusal.reason()
                );
                None
            }
        }
    }

    fn forget_home(&mut self) -> Result<(), String> {
        let held = self.home.take().map(|h| h.key.current());
        self.shows_home = false;
        let Some(was) = self.settings.home.clone() else {
            return Ok(());
        };
        let mut next = self.settings.clone();
        next.home = None;
        self.drop_home_key(next, &was, held)
    }

    fn forget_home_entry(&mut self, was: Option<HomeSettings>) {
        let held = self.home.take().map(|h| h.key.current());
        self.shows_home = false;
        if let Some(home) = was.filter(|h| h.keyring) {
            self.forget_entry(home.account(), held);
        }
    }

    fn forget_home_key(&mut self) -> Result<(), String> {
        let held = self.home.take().map(|h| h.key.current());
        self.shows_home = false;
        let Some(was) = self.settings.home.clone().filter(HomeSettings::keeps_key) else {
            return self.settle_left_home_key();
        };
        let mut next = self.settings.clone();
        next.home = Some(HomeSettings {
            key: None,
            keyring: false,
            ..was.clone()
        });
        self.drop_home_key(next, &was, held)
    }

    fn drop_home_key(
        &mut self,
        mut next: Settings,
        was: &HomeSettings,
        held: Option<String>,
    ) -> Result<(), String> {
        let mut refused = None;
        if was.keyring {
            let account = was.account();
            if let Err(refusal) = self.keyring.erase_key(&account) {
                next.keyring_removals.retain(|r| r.account != account);
                next.keyring_removals.push(KeyringRemoval {
                    account: account.clone(),
                    sha256: held.as_deref().map(key_digest),
                });
                refused = Some((account, refusal));
            }
        }
        if let Err(e) = next.save(&self.dirs.settings()) {
            if was.key.is_some() || refused.is_some() || self.home_left {
                return Err(format!("your home's kept key could not be removed: {e}"));
            }
            eprintln!("pluxy-app: your home's key is out of the keyring, but {e}");
        }
        self.settings = next;
        self.home_left = false;
        if let Some((account, refusal)) = refused {
            self.note_removal(&account, &refusal);
        }
        Ok(())
    }

    #[cfg(test)]
    pub(crate) fn enter_key(
        &mut self,
        ch: Option<Change>,
        key: &str,
        remember: bool,
    ) -> Result<(), String> {
        let target = self.prepare_key(ch)?;
        self.finish_key(target, key, remember)
    }

    pub fn change(&mut self, ch: Change) -> Result<(), String> {
        self.ensure_idle()?;
        let mode = ch.mode.ok_or("choose a mode")?;
        let mut next = Settings {
            mode: Some(mode),
            ..Settings::default()
        };
        match mode {
            Mode::Managed => {
                next.core_path = ch.core_path.filter(|p| !p.is_empty());
                if next
                    .core_path
                    .as_deref()
                    .is_some_and(|p| !Path::new(p).is_absolute())
                {
                    return Err("the core program must be given as a full path".into());
                }
                next.core_source = ch.core_source.filter(|p| !p.is_empty());
                if let Some(src) = &next.core_source {
                    cores::source_path(src)?;
                }
            }
            Mode::Local | Mode::Remote => {
                let url = ch.url.as_deref().unwrap_or("");
                let base = if mode == Mode::Local {
                    local_origin(url)?
                } else {
                    remote_origin(url)?
                };
                next.trust_network = self.trusts(mode, &base);
                next.ca_file = ch.ca_file.filter(|f| !f.is_empty() && mode == Mode::Remote);
                let certs = match &next.ca_file {
                    Some(f) => Some(certificates(
                        &fs::read(f).map_err(|e| format!("{f}: {e}"))?,
                    )?),
                    None => None,
                };
                next.url = Some(base.clone());
                let same = self.settings.mode == Some(mode)
                    && self.settings.url == next.url
                    && self.settings.ca_file == next.ca_file;
                let known = self
                    .client
                    .as_ref()
                    .and_then(Client::known_core)
                    .or_else(|| self.settings.core_id.clone())
                    .filter(|_| same);
                next.core_id = known.clone();
                let client =
                    Client::routed(&base, certs, unresolved_route(&base, next.trust_network))
                        .checked(known);
                let session = if same { self.key.clone() } else { None };
                let same_address = same_core(&self.settings, &next);
                if same_address {
                    next.home = self.settings.home.clone();
                }
                next.keyring = same && self.settings.keyring;
                next.key = if same {
                    self.settings.key.as_ref().map(|kept| {
                        self.key
                            .as_ref()
                            .map_or_else(|| kept.clone(), ManagementKey::current)
                    })
                } else {
                    None
                };
                let removed = self.background;
                if removed {
                    self.control(Verb::Remove)?;
                    self.background = false;
                }
                if let Err(e) = self.save_next(&mut next) {
                    if removed {
                        self.connect();
                    }
                    return Err(e);
                }
                let stale = Self::stale_entry(&self.settings, &next);
                let stale_key = self.held_key();
                let was_home = self.settings.home.clone();
                self.stop_core();
                self.gone = None;
                self.revision += 1;
                if !same {
                    self.epoch += 1;
                }
                self.settings = next;
                self.client = Some(client);
                self.key = session;
                self.error = None;
                self.shows_home = false;
                if let Some(account) = stale {
                    self.forget_entry(account, stale_key);
                }
                if !same_address {
                    self.forget_home_entry(was_home);
                }
                return Ok(());
            }
        }
        let same = self.settings.mode == Some(Mode::Managed);
        if same {
            next.home = self.settings.home.clone();
        }
        self.save_next(&mut next)?;
        let stale = Self::stale_entry(&self.settings, &next);
        let was_home = self.settings.home.clone();
        self.revision += 1;
        if !same {
            self.epoch += 1;
        }
        self.settings = next;
        self.shows_home = false;
        if let Some(account) = stale {
            self.forget_entry(account, self.held_key());
        }
        if !same {
            self.forget_home_entry(was_home);
        }
        self.connect();
        self.error.clone().map_or(Ok(()), Err)
    }

    pub fn sign_in(&mut self, key: &str, remember: bool) -> Result<(), String> {
        let target = self.prepare_key(None)?;
        self.finish_key(target, key, remember)
    }

    pub(crate) fn prepare_rotation(&self) -> Result<RotationTarget, Reply> {
        let base = self
            .shown_client()
            .map(|c| c.base().to_string())
            .ok_or_else(|| Reply::failed(0, "unavailable", "the app is not connected to a core"))?;
        if self.shown_key().is_none() {
            return Err(Reply::failed(401, "unauthorized", "not signed in"));
        }
        let local = self.holds_local_key();
        let kept = match self.shown_mode() {
            Some(Mode::Managed) if local => "Core keeps only a hash of the new key, and the app goes on managing its core with core's local key.",
            _ if local => "Core keeps only a hash of the new key, and the app goes on signing in to this pluxy with core's local key.",
            Some(Mode::Managed) => "The app's core saves the new key in its config file.",
            _ if self.shown_keeps_key() => {
                "The app keeps the new key on this device, as it kept the old one."
            }
            _ => "The app uses the new key until it quits; like the old one, it is not kept on this device.",
        };
        Ok(RotationTarget {
            revision: self.revision,
            summary: format!(
                "Replace the management key for {base}. Core replaces it with a new random key at once, and the old key stops working for this app and for every other program that uses it. {kept} The app shows the new key once in a window of its own."
            ),
        })
    }

    pub(crate) fn finish_rotation(&mut self, target: RotationTarget) -> Result<Rotation, Reply> {
        if self.working {
            return Err(Reply::failed(409, "busy", BUSY));
        }
        if self.revision != target.revision {
            return Err(Reply::failed(
                409,
                "conflict",
                "The connection changed. Press Replace key again.",
            ));
        }
        let reply = self
            .caller()
            .send("POST", ROTATE, Payload::Empty, Some(ROTATION_TIMEOUT));
        let local = self.holds_local_key();
        let lost = || {
            let recover = match self.shown_mode() {
                Some(Mode::Managed) if local => "The app goes on managing its core with core's local key. To get a key for other programs, run pluxy key rotate-management --show-key on this computer: it makes a new key and shows it once.",
                _ if local => "The app goes on signing in to this pluxy with core's local key. To get a key for other programs, run pluxy key rotate-management --show-key on this computer: it makes a new key and shows it once.",
                Some(Mode::Managed) => "Restart the core on the Connection page: the app then reads the current key from its config file.",
                _ => "Run pluxy key rotate-management --show-key on the computer pluxy runs on: it makes a new key and shows it once. Sign in with that key before rotating again.",
            };
            Reply::failed(
                0,
                "unknown",
                format!("Core's reply to the rotation was lost, so the management key may have changed. {recover}"),
            )
        };
        match reply.status {
            200 => {}
            0 => return Err(lost()),
            status => {
                return Err(Reply {
                    status,
                    body: None,
                    error: reply.error,
                    details: None,
                    etag: None,
                })
            }
        }
        let key = reply
            .body
            .as_ref()
            .and_then(|b| b.get("value"))
            .and_then(Value::as_str)
            .filter(|k| usable_key(k))
            .map(str::to_owned)
            .ok_or_else(lost)?;
        if self.shows_home {
            let kept = self.rotated_home(&key);
            return Ok(Rotation { key, kept });
        }
        self.revision += 1;
        let stale_key = self.held_key();
        if !local {
            self.key = Some(ManagementKey::given(key.clone()));
        }
        let kept = if self.settings.mode == Some(Mode::Managed) {
            if local {
                Kept::Core
            } else {
                Kept::OlderCore
            }
        } else if local {
            Kept::LocalCore
        } else if self.settings.keeps_key() {
            let mut next = self.settings.clone();
            let kept = match self.keep_key(&mut next, &key) {
                Ok(place) if next == self.settings => Ok(place),
                Ok(place) => match self.save_next(&mut next) {
                    Ok(()) => Ok(place),
                    Err(e) => {
                        self.undo_keep(&next, &key);
                        Err(e)
                    }
                },
                Err(e) => Err(e),
            };
            match kept {
                Ok(place) => {
                    let stale = Self::stale_entry(&self.settings, &next);
                    self.settings = next;
                    if self.settings.keyring {
                        self.retry_keyring_removals();
                    }
                    if let KeptIn::File(_, refusal) = &place {
                        self.file_key_reason = Some(FileKeyReason::Refused(refusal.clone()));
                    }
                    if let Some(account) = stale {
                        self.forget_entry(account, stale_key);
                    }
                    Kept::Device(place)
                }
                Err(e) => Kept::NotSaved(format!(
                    "The management key was rotated, but the new key could not be kept on this device ({e}). The app uses it until it quits; the kept key no longer works. Copy the new key now, fix the problem, then enter the new key again with \"Keep the key on this device\"."
                )),
            }
        } else {
            Kept::Session
        };
        self.error = match &kept {
            Kept::NotSaved(why) => Some(why.clone()),
            _ => None,
        };
        Ok(Rotation { key, kept })
    }

    fn rotated_home(&mut self, key: &str) -> Kept {
        self.revision += 1;
        let old = self
            .home
            .as_mut()
            .map(|h| std::mem::replace(&mut h.key, ManagementKey::given(key.to_owned())).current());
        let Some(was) = self.settings.home.clone().filter(HomeSettings::keeps_key) else {
            return Kept::Session;
        };
        let mut next = HomeSettings {
            key: None,
            keyring: false,
            ..was.clone()
        };
        let kept = self.keep_at(&next.account(), key).and_then(|place| {
            match &place {
                KeptIn::Keyring => next.keyring = true,
                KeptIn::File(..) => next.key = Some(key.to_owned()),
            }
            let mut settings = self.settings.clone();
            settings.home = Some(next.clone());
            match self.save_next(&mut settings) {
                Ok(()) => {
                    self.settings = settings;
                    if next.keyring {
                        self.retry_keyring_removals();
                    }
                    Ok(place)
                }
                Err(e) => {
                    if next.keyring && !was.keyring {
                        self.forget_entry(next.account(), Some(key.to_owned()));
                    }
                    Err(e)
                }
            }
        });
        match kept {
            Ok(place) => {
                if was.keyring && !next.keyring {
                    self.forget_entry(was.account(), old);
                }
                Kept::Device(place)
            }
            Err(e) => Kept::NotSaved(format!(
                "The management key was rotated, but the new key could not be kept on this device ({e}). The app uses it until it quits; the kept key no longer works. Copy the new key now, fix the problem, then enter the new key again with \"Keep the key on this device\"."
            )),
        }
    }

    pub fn rotate_key(&mut self) -> Result<Rotation, Reply> {
        let target = self.prepare_rotation()?;
        self.finish_rotation(target)
    }

    pub fn sign_out(&mut self) -> Result<(), String> {
        self.sign_out_of(None).map(|_| ())
    }

    pub fn shows_core(&self, core: Option<&str>) -> bool {
        core.is_none_or(|c| self.connection_id().as_deref() == Some(c))
    }

    fn connection_id(&self) -> Option<String> {
        if let Some(home) = self.shown_home() {
            return Some(format!("home {} {}", home.id, home.client.base()));
        }
        let base = self.client.as_ref()?.base();
        Some(format!("{} {base}", self.epoch))
    }

    fn note_core(&mut self) {
        let kept = self.settings.core_id.is_none() && self.settings.keeps_key();
        let elsewhere = matches!(self.settings.mode, Some(Mode::Local | Mode::Remote));
        if !kept || !elsewhere || self.holds_own_local_key() {
            return;
        }
        let Some(id) = self.client.as_ref().and_then(Client::known_core) else {
            return;
        };
        self.settings.core_id = Some(id);
        if let Err(e) = self.settings.save(&self.dirs.settings()) {
            eprintln!("pluxy-app: {e}");
        }
    }

    fn holds_own_local_key(&self) -> bool {
        self.key.as_ref().is_some_and(ManagementKey::is_local)
    }

    pub fn sign_out_of(&mut self, core: Option<&str>) -> Result<bool, String> {
        self.ensure_idle()?;
        if !self.shows_core(core) {
            return Ok(false);
        }
        self.revision += 1;
        if self.shows_home {
            return self.forget_home_key().map(|()| true);
        }
        if self.settings.mode == Some(Mode::Managed) {
            return self.forget_home_key().map(|()| true);
        }
        self.key = None;
        self.forget_home_key()?;
        if self.settings.keyring {
            if let Some(account) = self.settings.keyring_account() {
                self.keyring.erase_key(&account).map_err(|r| {
                    format!(
                        "the kept key could not be removed from the keyring: {}",
                        r.reason()
                    )
                })?;
            }
            self.settings.keyring = false;
            self.retry_keyring_removals();
            if let Err(e) = self.settings.save(&self.dirs.settings()) {
                eprintln!("pluxy-app: the kept key is out of the keyring, but {e}");
            }
        }
        if let Some(kept) = self.settings.key.take() {
            if let Err(e) = self.settings.save(&self.dirs.settings()) {
                self.settings.key = Some(kept);
                return Err(format!("the kept key could not be removed: {e}"));
            }
        }
        Ok(true)
    }

    #[cfg_attr(not(native_stack), allow(dead_code))]
    pub(crate) fn revision(&self) -> u64 {
        self.revision
    }

    pub fn signed_in(&self) -> bool {
        self.shown_key().is_some()
    }

    pub fn holds_local_key(&self) -> bool {
        self.shown_key().is_some_and(ManagementKey::is_local)
    }

    #[cfg(native_stack)]
    pub fn target(&self) -> Option<crate::vault::CoreTarget> {
        Some(crate::vault::CoreTarget {
            mode: self.shown_mode()?,
            origin: self.shown_client()?.base().to_string(),
        })
    }

    pub fn serves_events_of(&self, was: &(String, Option<ManagementKey>)) -> bool {
        self.working
            || (self.connection_id().as_ref() == Some(&was.0) && self.shown_key() == was.1.as_ref())
    }

    fn shown_client(&self) -> Option<&Client> {
        match self.shown_home() {
            Some(home) => Some(&home.client),
            None => self.client.as_ref(),
        }
    }

    fn shown_key(&self) -> Option<&ManagementKey> {
        match self.shown_home() {
            Some(home) => Some(&home.key),
            None => self.key.as_ref(),
        }
    }

    fn shown_mode(&self) -> Option<Mode> {
        match self.shown_home() {
            Some(home) => Some(home.mode),
            None => self.settings.mode,
        }
    }

    fn shown_keeps_key(&self) -> bool {
        match self.shown_home() {
            Some(_) => self
                .settings
                .home
                .as_ref()
                .is_some_and(HomeSettings::keeps_key),
            None => self.settings.keeps_key(),
        }
    }

    pub fn caller(&self) -> Caller {
        if let Some(home) = self.shown_home() {
            return Caller {
                client: Some(home.client.clone()),
                key: Some(home.key.clone()),
                connection: self.connection_id(),
                gone: None,
                _hold: None,
            };
        }
        Caller {
            client: self.client.clone(),
            key: self.key.clone(),
            connection: self.connection_id(),
            gone: self.gone.clone(),
            _hold: self.managed.as_ref().and_then(ManagedCore::hold),
        }
    }

    #[cfg(feature = "native-test")]
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    pub(crate) fn test_settings_path(&self) -> PathBuf {
        self.dirs.settings()
    }

    fn first_start_failed(&self) -> bool {
        self.bundled.is_some() && self.bundled_refusal.is_none() && self.error.is_some()
    }

    pub fn mode(&self) -> Option<Mode> {
        self.settings.mode
    }

    pub(crate) fn take_notices(&mut self) -> Vec<String> {
        std::mem::take(&mut self.notices)
    }

    pub fn core_pid(&self) -> Option<u32> {
        self.managed
            .as_ref()
            .filter(|m| m.exited().is_none())
            .map(ManagedCore::pid)
    }

    pub(crate) fn action_view(&self) -> View {
        let client = self.shown_client();
        View {
            mode: self.shown_mode(),
            target: client.map(|c| c.base().to_owned()),
            connection: self.connection_id(),
            other_core: client.is_some_and(Client::met_other_core),
            signed_in: self.signed_in(),
            home: self.shown_home().map(|h| h.name.clone()),
            revision: self.revision,
            ..View::default()
        }
    }

    pub fn view(&mut self) -> View {
        self.note_core();
        if let Some(home) = self.shown_home().cloned() {
            return self.home_view(home);
        }
        let mut core = if self.settings.mode == Some(Mode::Managed) && self.working {
            Some(CoreView {
                state: "recovering",
                pid: None,
                version: self.running.clone(),
                adopt: self.settings.core_path.clone(),
                detail: Some(BUSY.into()),
                repair: None,
                stop_reason: None,
                background: self.background,
            })
        } else if self.settings.mode == Some(Mode::Managed) {
            let selected = Store::state_in(&self.dirs.cores)
                .ok()
                .and_then(|s| s.selected);
            let adopt = self.settings.core_path.clone();
            Some(if let Some((state, detail)) = self.recovery.status() {
                CoreView {
                    state,
                    pid: None,
                    version: self.running.clone().or(selected),
                    adopt,
                    detail: Some(detail),
                    repair: None,
                    stop_reason: None,
                    background: self.background,
                }
            } else {
                match self.managed.as_ref() {
                    Some(m) => match m.exited() {
                        None => CoreView {
                            state: "running",
                            pid: Some(m.pid()),
                            version: self.running.clone(),
                            adopt,
                            detail: None,
                            repair: None,
                            stop_reason: None,
                            background: false,
                        },
                        Some(why) => CoreView {
                            state: "stopped",
                            pid: None,
                            version: self.running.clone(),
                            adopt,
                            detail: Some(why),
                            repair: None,
                            stop_reason: None,
                            background: false,
                        },
                    },
                    None if self.background && self.client.is_some() => CoreView {
                        state: "running",
                        pid: None,
                        version: self.running.clone(),
                        adopt,
                        detail: None,
                        repair: None,
                        stop_reason: None,
                        background: true,
                    },
                    None if selected.is_none() && !self.first_start_failed() => CoreView {
                        state: "missing",
                        pid: None,
                        version: None,
                        adopt,
                        detail: Some(self.error.clone().unwrap_or_else(|| MISSING.into())),
                        repair: None,
                        stop_reason: None,
                        background: self.background,
                    },
                    None => CoreView {
                        state: "stopped",
                        pid: None,
                        version: selected,
                        adopt,
                        detail: self.error.clone(),
                        repair: None,
                        stop_reason: self.error.is_none().then_some(if self.stopped_by_user {
                            "stopped_by_user"
                        } else {
                            "not_started"
                        }),
                        background: self.background,
                    },
                }
            })
        } else {
            None
        };
        if let Some(core) = core
            .as_mut()
            .filter(|c| c.state != "running" && !self.working)
        {
            core.repair = repair_for(&self.config_path(), core.detail.as_deref().unwrap_or(""));
        }
        View {
            local_key: self.holds_local_key(),
            remembered: self.settings.keeps_key(),
            keyring_pending: self.keyring_pending,
            starting: self.starting,
            key_file: self
                .settings
                .key
                .as_ref()
                .map(|_| self.dirs.settings().display().to_string()),
            key_refused: self.file_key_reason().and_then(|reason| match reason {
                FileKeyReason::Refused(
                    KeyringRefusal::Locked(why) | KeyringRefusal::Failed(why),
                ) => Some(why.clone()),
                FileKeyReason::Refused(KeyringRefusal::Absent(_)) | FileKeyReason::NotSaved(_) => {
                    None
                }
            }),
            key_save_failed: self.file_key_reason().and_then(|reason| match reason {
                FileKeyReason::NotSaved(why) => Some(why.clone()),
                FileKeyReason::Refused(_) => None,
            }),
            url: self.settings.url.clone(),
            ca_file: self.settings.ca_file.clone(),
            core_path: self.settings.core_path.clone(),
            core_source: self.settings.core_source.clone(),
            core,
            error: self.error.clone(),
            link: self.client.as_ref().and_then(Link::of),
            quit_stops: self.quit_stops_core(),
            version: {
                self.views += 1;
                self.views
            },
            working: self.working,
            ..self.action_view()
        }
    }

    fn home_view(&mut self, home: Home) -> View {
        let kept = self.settings.home.as_ref();
        View {
            local_key: false,
            remembered: kept.is_some_and(HomeSettings::keeps_key),
            keyring_pending: self.keyring_pending,
            starting: self.starting,
            key_file: kept
                .and_then(|h| h.key.as_ref())
                .map(|_| self.dirs.settings().display().to_string()),
            key_refused: None,
            key_save_failed: None,
            url: Some(home.client.base().to_owned()),
            ca_file: None,
            core_path: None,
            core_source: None,
            core: None,
            error: None,
            link: Link::of(&home.client),
            quit_stops: self.quit_stops_core(),
            version: {
                self.views += 1;
                self.views
            },
            working: self.working,
            ..self.action_view()
        }
    }
}

pub(crate) fn finish_key_unlocked(
    conn: &Shared,
    target: KeyTarget,
    key: &str,
    remember: bool,
) -> (Result<(), String>, View, RecoveryPlan) {
    let limit = target.home.as_ref().map(|_| HOME_WAIT);
    let checked = check_key_within(&target.client, key, limit);
    settle_key(conn, |c| {
        c.ensure_current(&target)
            .and(checked)
            .and_then(|()| c.commit_key(target, ManagementKey::given(key.to_owned()), remember))
    })
}

fn commit_local_key_unlocked(
    conn: &Shared,
    target: KeyTarget,
    key: ManagementKey,
) -> (Result<(), String>, View, RecoveryPlan) {
    settle_key(conn, |c| c.commit_key(target, key, false))
}

fn settle_key(
    conn: &Shared,
    commit: impl FnOnce(&mut Connection) -> Result<(), String>,
) -> (Result<(), String>, View, RecoveryPlan) {
    match conn.long_viewed(commit) {
        Ok(done) => done,
        Err(busy) => (Err(busy), conn.read(), None),
    }
}

pub(crate) const KEY_REFUSED: &str = "This management key was not accepted.";

const HOLD_FOR: Duration = Duration::from_secs(10 * 60);

pub(crate) struct Secret(String);

impl Drop for Secret {
    fn drop(&mut self) {
        unsafe { self.0.as_bytes_mut() }.fill(0);
    }
}

struct HeldKey {
    id: u64,
    origin: String,
    ca_file: Option<String>,
    home: Option<String>,
    key: Secret,
    remember: bool,
    trusted: bool,
    until: Instant,
}

pub(crate) struct Held {
    slot: Arc<Mutex<Option<HeldKey>>>,
    hold_for: Duration,
    holds: AtomicU64,
    dropped: AtomicU64,
}

impl Default for Held {
    fn default() -> Self {
        Held::lasting(HOLD_FOR)
    }
}

impl Held {
    fn lasting(hold_for: Duration) -> Held {
        Held {
            slot: Arc::default(),
            hold_for,
            holds: AtomicU64::new(0),
            dropped: AtomicU64::new(0),
        }
    }

    pub(crate) fn drop_key(&self) {
        let mut slot = self.slot.lock().unwrap();
        self.dropped.fetch_add(1, Ordering::SeqCst);
        slot.take();
    }

    fn ticket(&self) -> u64 {
        let _slot = self.slot.lock().unwrap();
        self.dropped.load(Ordering::SeqCst)
    }

    fn keep_only(&self, origin: &str, ca_file: Option<&str>, home: Option<&str>) {
        let mut slot = self.slot.lock().unwrap();
        if slot.as_ref().is_some_and(|k| {
            k.origin != origin || k.ca_file.as_deref() != ca_file || k.home.as_deref() != home
        }) {
            *slot = None;
        }
    }

    fn take(
        &self,
        origin: &str,
        ca_file: Option<&str>,
        home: Option<&str>,
        asks_trust: bool,
    ) -> Option<HeldKey> {
        let mut slot = self.slot.lock().unwrap();
        let usable = slot.as_ref().is_some_and(|k| {
            k.origin == origin
                && k.ca_file.as_deref() == ca_file
                && k.home.as_deref() == home
                && Instant::now() < k.until
                && (k.trusted || !asks_trust)
        });
        if usable {
            slot.take()
        } else {
            None
        }
    }

    fn hold(&self, mut k: HeldKey, ticket: u64) {
        let mut held = self.slot.lock().unwrap();
        if self.dropped.load(Ordering::SeqCst) != ticket {
            return;
        }
        let id = self.holds.fetch_add(1, Ordering::SeqCst) + 1;
        k.id = id;
        let wait = k.until.saturating_duration_since(Instant::now());
        *held = Some(k);
        drop(held);
        let slot = Arc::clone(&self.slot);
        std::thread::spawn(move || {
            std::thread::sleep(wait);
            let mut slot = slot.lock().unwrap();
            if slot.as_ref().is_some_and(|k| k.id == id) {
                *slot = None;
            }
        });
    }

    #[cfg(test)]
    fn holds_for(&self, origin: &str) -> bool {
        self.slot
            .lock()
            .unwrap()
            .as_ref()
            .is_some_and(|k| k.origin == origin)
    }
}

#[derive(Debug, PartialEq, Eq)]
pub(crate) enum Entry {
    SignedIn,
    WrongKey(String),
    Cancelled,
    Failed(String),
}

#[cfg(test)]
pub(crate) fn enter_key<K: AsRef<str>>(
    conn: &Shared,
    held: &Held,
    change: Option<Change>,
    route: impl FnOnce(KeyTarget) -> Result<KeyTarget, String>,
    ask: impl FnOnce(String, bool) -> Result<Option<(K, bool)>, String>,
) -> (Entry, View) {
    let (entry, view, _) = enter_key_planned(conn, held, change, route, ask);
    (entry, view)
}

pub(crate) fn enter_key_planned<K: AsRef<str>>(
    conn: &Shared,
    held: &Held,
    change: Option<Change>,
    route: impl FnOnce(KeyTarget) -> Result<KeyTarget, String>,
    ask: impl FnOnce(String, bool) -> Result<Option<(K, bool)>, String>,
) -> (Entry, View, RecoveryPlan) {
    enter_key_for(conn, held, |c| c.prepare_key(change), route, ask)
}

pub(crate) fn show_home_planned<K: AsRef<str>>(
    conn: &Shared,
    held: &Held,
    (address, id, name): (&str, &str, &str),
    route: impl FnOnce(KeyTarget) -> Result<KeyTarget, String>,
    recover: impl FnOnce(RecoveryPlan),
    ask: impl FnOnce(String, bool) -> Result<Option<(K, bool)>, String>,
) -> (Entry, View, RecoveryPlan) {
    let shown = conn.long_viewed_waiting(Duration::from_secs(60), |c| {
        c.show_kept_home(held, address, id, name)
    });
    match shown {
        Ok((Ok(true), view, plan)) => return (Entry::SignedIn, view, plan),
        Ok((Ok(false), _, plan)) => recover(plan),
        Ok((Err(why), view, plan)) => return (Entry::Failed(why), view, plan),
        Err(busy) => return (Entry::Failed(busy), conn.read(), None),
    }
    enter_key_for(
        conn,
        held,
        |c| c.prepare_home_key(address, id, name),
        route,
        ask,
    )
}

fn enter_key_for<K: AsRef<str>>(
    conn: &Shared,
    held: &Held,
    prepare: impl FnOnce(&Connection) -> Result<KeyTarget, String>,
    route: impl FnOnce(KeyTarget) -> Result<KeyTarget, String>,
    ask: impl FnOnce(String, bool) -> Result<Option<(K, bool)>, String>,
) -> (Entry, View, RecoveryPlan) {
    let ticket = held.ticket();
    let prepared = conn
        .when_idle()
        .and_then(|c| Ok((prepare(&c)?, c.local_cores())));
    let (target, local_cores) = match prepared {
        Ok(t) => t,
        Err(why) => {
            held.drop_key();
            return (Entry::Failed(why), conn.read(), None);
        }
    };
    let origin = target.settings.url.clone().unwrap_or_default();
    let ca_file = target.settings.ca_file.clone();
    let home = target.home.as_ref().map(|h| h.id.clone());
    held.keep_only(&origin, ca_file.as_deref(), home.as_deref());
    let mut target = match route(target) {
        Ok(t) => t,
        Err(why) => return (Entry::Failed(why), conn.read(), None),
    };
    if let Err(why) = reach(&target.client, home.as_ref().map(|_| HOME_WAIT)) {
        if home.is_some() && why == ANOTHER_PLUXY {
            held.drop_key();
            return (Entry::Failed(ANOTHER_HOME.into()), conn.read(), None);
        }
        return (Entry::Failed(why), conn.read(), None);
    }
    if let Some(id) = &home {
        if let Err(why) = same_home(&target.client, id) {
            held.drop_key();
            return (Entry::Failed(why), conn.read(), None);
        }
    }
    let asks_trust = target.asks_trust();
    let held_key = held.take(&origin, ca_file.as_deref(), home.as_deref(), asks_trust);
    if held_key.is_none() && home.is_none() && target.settings.mode == Some(Mode::Local) {
        if let Ok(Some(key)) = local_cores.sign_in(&target.client) {
            let (result, view, plan) = commit_local_key_unlocked(conn, target, key);
            let entry = match result {
                Ok(()) => Entry::SignedIn,
                Err(why) => Entry::Failed(why),
            };
            return (entry, view, plan);
        }
    }
    let (key, remember, until) = match held_key {
        Some(mut k) => (
            std::mem::replace(&mut k.key, Secret(String::new())),
            k.remember,
            k.until,
        ),
        None => match ask(target.summary(), asks_trust) {
            Ok(Some((key, remember))) => (
                Secret(key.as_ref().to_owned()),
                remember,
                Instant::now() + held.hold_for,
            ),
            Ok(None) => return (Entry::Cancelled, conn.read(), None),
            Err(why) => return (Entry::Failed(why), conn.read(), None),
        },
    };
    target.settings.trust_network |= asks_trust;
    let trusted = target.settings.trust_network;
    let (result, view, plan) = finish_key_unlocked(conn, target, &key.0, remember);
    let entry = match result {
        Ok(()) => {
            held.drop_key();
            Entry::SignedIn
        }
        Err(why) if why == KEY_REFUSED => {
            held.drop_key();
            Entry::WrongKey(why)
        }
        Err(why) if why.starts_with(NOT_KEPT) || why == CHANGED => {
            held.drop_key();
            Entry::Failed(why)
        }
        Err(why) => {
            held.hold(
                HeldKey {
                    id: 0,
                    origin,
                    ca_file,
                    home,
                    key,
                    remember,
                    trusted,
                    until,
                },
                ticket,
            );
            Entry::Failed(why)
        }
    };
    (entry, view, plan)
}

fn last_good(store: &Store, st: &cores::State, id: &str, tried: bool) -> Option<String> {
    [
        st.selected.as_deref().filter(|s| !(tried && *s == id)),
        st.previous.as_deref(),
    ]
    .into_iter()
    .flatten()
    .find(|v| store.installed(v))
    .map(String::from)
}

fn ended(
    store: &Store,
    st: &cores::State,
    failed: Option<cores::Failed>,
    ran: Option<&str>,
) -> cores::State {
    let mut s = st.clone();
    s.candidate = None;
    if failed.is_some() {
        s.failed = failed;
    }
    if let Some(ran) = ran {
        if s.selected.as_deref() != Some(ran) {
            s.previous = s.selected.take().filter(|v| store.installed(v));
            s.selected = Some(ran.to_string());
            s.chosen_by = None;
        }
    }
    s
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum BundledMove {
    Stay,
    Record,
    Switch,
}

pub fn bundled_move(st: &cores::State, bundled: &str, app_version: &str) -> BundledMove {
    if st.bundled_for.as_deref() == Some(app_version) {
        return BundledMove::Stay;
    }
    match (st.selected.as_deref(), st.chosen_by) {
        (None, _) => BundledMove::Switch,
        (Some(s), Some(Chooser::App)) if s != bundled => BundledMove::Switch,
        _ => BundledMove::Record,
    }
}

fn ready(
    core: &ManagedCore,
    config: &Path,
    expected: Option<&str>,
) -> Result<ManagementKey, String> {
    let base = local_origin(core.base())
        .map_err(|e| format!("core said it listens on {}: {e}", core.base()))?;
    crate::managed::owns_listener(core, &base)?;
    let client = Client::for_core(&base, core)?;
    let key = ManagementKey::of_core(config)?;
    reports(&client, &key, expected, || core.exited())?;
    Ok(key)
}

fn ready_background(
    base: &str,
    config: &Path,
    pid: Option<u32>,
    expected: Option<&str>,
) -> Result<(Client, ManagementKey), String> {
    let base =
        local_origin(base).map_err(|e| format!("the core's config listens on {base}: {e}"))?;
    #[cfg(target_os = "linux")]
    {
        let pid = pid.ok_or("pluxy's background service has no process running")?;
        if !crate::managed::listens_alone(pid, &base)? {
            return Err(format!(
                "pluxy's background service is not the one listening on {base}"
            ));
        }
    }
    #[cfg(not(target_os = "linux"))]
    let _ = pid;
    let client = Client::new(&base, None).checked(None);
    wait_until_answering(&client)?;
    let key = ManagementKey::of_core(config)?;
    reports(&client, &key, expected, || None)?;
    Ok((client, key))
}

fn wait_until_answering(client: &Client) -> Result<(), String> {
    let deadline = Instant::now() + READY_TIMEOUT;
    while client.call("", "GET", "/status", None).status == 0 {
        if Instant::now() >= deadline {
            return Err("it did not answer its management API".into());
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    Ok(())
}

pub(crate) struct LocalCores {
    home: Option<PathBuf>,
    service: Runner,
    cores: PathBuf,
    config: PathBuf,
}

impl LocalCores {
    fn sign_in(&self, client: &Client) -> Result<Option<ManagementKey>, String> {
        let Some(config) = self.config_for(client.base()) else {
            return Ok(None);
        };
        let Ok(key) = ManagementKey::of_core(&config) else {
            reach(client, Some(Duration::from_secs(2)))?;
            return Ok(None);
        };
        key.send(
            |k| check_key(client, k),
            |r| r.as_ref().is_err_and(|why| why == KEY_REFUSED),
        )?;
        Ok(Some(key))
    }

    fn config_for(&self, base: &str) -> Option<PathBuf> {
        if let Some(home) = self
            .home
            .as_ref()
            .filter(|h| crate::local_core::serves(h, base))
        {
            return Some(home.clone());
        }
        self.service_config()
            .filter(|config| crate::local_core::serves(config, base))
    }

    fn service_config(&self) -> Option<PathBuf> {
        if !background::SUPPORTED {
            return None;
        }
        let store = Store::open(&self.cores).ok()?;
        let (_, status) = service_status(&self.service, &store, &self.config).ok()?;
        status.config.filter(|_| status.installed)
    }
}

fn service_status(
    service: &Runner,
    store: &Store,
    config: &Path,
) -> Result<(String, background::Status), String> {
    let st = store.state()?;
    let id = [st.selected, st.previous]
        .into_iter()
        .flatten()
        .find(|v| store.installed(v))
        .ok_or(background::NOTHING_INSTALLED)?;
    let program = store.program(&id)?;
    let name = store.folder(&id).join(cores::PROGRAM);
    background::service_call(service, &program, &name, Verb::Status, config)
        .map(|s| (id, s))
        .map_err(|f| f.message)
}

fn released(held: Option<std::sync::Weak<std::net::TcpListener>>) {
    let Some(held) = held else {
        return;
    };
    let deadline = Instant::now() + Duration::from_secs(5);
    while held.strong_count() > 0 && Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(20));
    }
}

fn reports(
    client: &Client,
    key: &ManagementKey,
    expected: Option<&str>,
    exited: impl Fn() -> Option<String>,
) -> Result<(), String> {
    let deadline = Instant::now() + READY_TIMEOUT;
    loop {
        if let Some(why) = exited() {
            return Err(why);
        }
        let r = key.send(
            |k| client.call(k, "GET", "/status", None),
            |r| r.status == 401,
        );
        match r.status {
            200 => {
                let got = r.body.as_ref().and_then(|b| b["version"].as_str());
                return match expected {
                    Some(want) if got != Some(want) => Err(format!(
                        "it reports version {}, not {want}",
                        got.unwrap_or("none")
                    )),
                    _ => Ok(()),
                };
            }
            0 if Instant::now() < deadline => std::thread::sleep(Duration::from_millis(100)),
            0 => return Err("it did not answer its management API".into()),
            401 => return Err("it refused the app's management key".into()),
            s => return Err(format!("its management API answered {s}")),
        }
    }
}

const HOME_WAIT: Duration = Duration::from_secs(10);

fn check_key(client: &Client, key: &str) -> Result<(), String> {
    check_key_within(client, key, None)
}

fn check_key_within(client: &Client, key: &str, limit: Option<Duration>) -> Result<(), String> {
    answered(client.send(key, "GET", "/status", Payload::Empty, limit))
}

fn reach(client: &Client, limit: Option<Duration>) -> Result<(), String> {
    let r = client.send("", "GET", "/status", Payload::Empty, limit);
    if r.status == 401 {
        return Ok(());
    }
    answered(r)
}

fn answered(r: Reply) -> Result<(), String> {
    match r.status {
        200 => Ok(()),
        401 => Err(KEY_REFUSED.into()),
        404 => Err("No pluxy answered at this address.".into()),
        0 => Err(match r.error.as_ref().map(|e| e.code.as_str()) {
            Some("tls") => "TLS verification or handshake failed; check the certificate authority",
            Some("timeout") => "The connection to pluxy timed out.",
            Some("dns") => "The host name could not be resolved.",
            Some("io") => "The connection to pluxy failed (I/O).",
            Some("protocol") => "The reply from pluxy was not a valid HTTP response.",
            Some("tailscale") => TAILSCALE_OFF,
            Some("other_core") => ANOTHER_PLUXY,
            _ => "Could not reach pluxy, or could not read its reply.",
        }
        .into()),
        403 if r
            .error
            .as_ref()
            .is_some_and(|e| e.code == "remote_disabled") =>
        {
            Err(REMOTE_MANAGEMENT_OFF.into())
        }
        s => Err(match r.error.as_ref().filter(|e| !e.message.is_empty()) {
            Some(e) => format!("The reply from pluxy was {s}: {}", e.message),
            None => format!("The reply from pluxy was {s}."),
        }),
    }
}

const ANOTHER_PLUXY: &str = "Another pluxy answers at this address, so the app sent it no key.";

const TAILSCALE_OFF: &str = "Tailscale does not carry the connection to this address from this computer, so nothing was sent. Turn Tailscale on here, or connect again to say you trust the network.";

const REMOTE_MANAGEMENT_OFF: &str = "This pluxy answers only the computer it runs on. On that computer, open pluxy's panel and turn on Settings › Access › Let other computers manage pluxy, or set \"management_allow_remote\": true in pluxy's config.json (run pluxy help there to see where the file is). pluxy picks the change up by itself, so then just sign in again.";

#[cfg(test)]
mod tests {
    use super::*;
    use crate::kept_key::Keyring;

    fn answer_once(reply: &'static str) -> String {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        std::thread::spawn(move || {
            let (mut stream, _) = listener.accept().unwrap();
            let mut head = Vec::new();
            let mut byte = [0];
            while !head.ends_with(b"\r\n\r\n") {
                stream.read_exact(&mut byte).unwrap();
                head.push(byte[0]);
            }
            stream.write_all(reply.as_bytes()).unwrap();
        });
        base
    }

    fn accept_unnamed(listener: &std::net::TcpListener) -> std::net::TcpStream {
        accept_named(listener, None)
    }

    fn accept_named(listener: &std::net::TcpListener, id: Option<&str>) -> std::net::TcpStream {
        use std::io::{Read, Write};
        let (mut stream, _) = listener.accept().unwrap();
        let mut head = Vec::new();
        let mut byte = [0];
        while !head.ends_with(b"\r\n\r\n") {
            stream.read_exact(&mut byte).unwrap();
            head.push(byte[0]);
        }
        assert!(head.starts_with(b"GET /.well-known/pluxy HTTP/1.1\r\n"));
        assert!(!head
            .to_ascii_lowercase()
            .windows(13)
            .any(|w| w == b"authorization"));
        let reply = match id {
            Some(id) => {
                let body = format!(r#"{{"core_id":"{id}"}}"#);
                format!(
                    "HTTP/1.1 200 OK\r\nContent-Length: {}\r\n\r\n{body}",
                    body.len()
                )
            }
            None => "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n".into(),
        };
        stream.write_all(reply.as_bytes()).unwrap();
        stream
    }

    #[test]
    fn a_stopped_core_offers_the_repair_its_reason_calls_for() {
        let dir = std::env::temp_dir().join(format!("pluxy-repair-{}", std::process::id()));
        std::fs::create_dir_all(dir.join("state")).unwrap();
        let config = dir.join("config.json");
        let taken = "127.0.0.1:7589 is in use by another program, so pluxy could not listen there";
        std::fs::write(&config, "{}").unwrap();
        assert_eq!(repair_for(&config, "exit status 1"), None);
        assert_eq!(repair_for(&config, taken), Some("address"));
        std::fs::write(&config, "{ \"listen\": \"127").unwrap();
        assert_eq!(repair_for(&config, "is not JSON"), None);
        std::fs::write(dir.join("state/config-last-good.json"), "{}").unwrap();
        assert_eq!(repair_for(&config, "is not JSON"), Some("settings"));
        std::fs::write(&config, "{}").unwrap();
        assert_eq!(
            repair_for(
                &config,
                "bad timeout. To put back the last settings that worked: pluxy repair"
            ),
            Some("settings")
        );
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn check_key_says_why_core_refused() {
        let json = |status: &str, body: &str| -> &'static str {
            Box::leak(
                format!(
                    "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                )
                .into_boxed_str(),
            )
        };
        let asked = |reply: &'static str| {
            check_key(&Client::new(&answer_once(reply), None), "a-key").unwrap_err()
        };
        let off = asked(json(
            "403 Forbidden",
            r#"{"error":{"code":"remote_disabled","message":"remote management is off: the management API answers only this machine (management_allow_remote turns on other machines)"}}"#,
        ));
        assert_eq!(off, REMOTE_MANAGEMENT_OFF);
        assert!(
            off.contains("\"management_allow_remote\": true in pluxy's config.json"),
            "{off}"
        );
        assert_eq!(
            asked(json("403 Forbidden", r#"{"error":{"code":"blocked","message":"too many failed management keys from this address; try again in 29m58s"}}"#)),
            "The reply from pluxy was 403: too many failed management keys from this address; try again in 29m58s"
        );
        assert_eq!(
            asked(json(
                "500 Internal Server Error",
                r#"{"error":{"code":"internal","message":"could not finish"}}"#
            )),
            "The reply from pluxy was 500: could not finish"
        );
        assert_eq!(
            asked("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"),
            "The reply from pluxy was 502."
        );
        assert_eq!(
            asked(json(
                "401 Unauthorized",
                r#"{"error":{"code":"unauthorized","message":"invalid management key"}}"#
            )),
            "This management key was not accepted."
        );
        assert_eq!(
            asked(json(
                "404 Not Found",
                r#"{"error":{"code":"not_found","message":"x"}}"#
            )),
            "No pluxy answered at this address."
        );
    }

    fn status_pluxy(
        remote: std::sync::Arc<std::sync::atomic::AtomicBool>,
        keyed: impl Fn(&str) -> &'static str + Send + 'static,
    ) -> (String, std::sync::Arc<Mutex<Vec<Option<String>>>>) {
        status_pluxy_as(remote, Arc::new(Mutex::new(String::new())), keyed)
    }

    fn status_pluxy_as(
        remote: std::sync::Arc<std::sync::atomic::AtomicBool>,
        core_id: Arc<Mutex<String>>,
        keyed: impl Fn(&str) -> &'static str + Send + 'static,
    ) -> (String, std::sync::Arc<Mutex<Vec<Option<String>>>>) {
        use std::io::{Read, Write};
        use std::sync::atomic::Ordering;
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let seen = std::sync::Arc::new(Mutex::new(Vec::new()));
        let log = seen.clone();
        std::thread::spawn(move || {
            for stream in listener.incoming() {
                let Ok(mut stream) = stream else { return };
                let mut head = Vec::new();
                let mut byte = [0];
                if stream.peek(&mut byte).is_ok() && byte[0] == 0x16 {
                    let _ = stream.write_all(b"HTTP/1.1 400 Bad Request\r\n\r\n");
                    continue;
                }
                while !head.ends_with(b"\r\n\r\n") {
                    if stream.read_exact(&mut byte).is_err() {
                        break;
                    }
                    head.push(byte[0]);
                }
                let head = String::from_utf8_lossy(&head).to_string();
                let auth = head.lines().find_map(|l| {
                    l.strip_prefix("Authorization: ")
                        .or_else(|| l.strip_prefix("authorization: "))
                        .map(str::to_owned)
                });
                log.lock().unwrap().push(auth.clone());
                let id = core_id.lock().unwrap().clone();
                if head.starts_with("GET /.well-known/pluxy ") && !id.is_empty() {
                    let body = format!(r#"{{"core_id":"{id}","version":"test"}}"#);
                    let _ = stream.write_all(
                        format!(
                            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                            body.len()
                        )
                        .as_bytes(),
                    );
                    continue;
                }
                let (status, body) = if !remote.load(Ordering::SeqCst) {
                    (
                        "403 Forbidden",
                        r#"{"error":{"code":"remote_disabled","message":"remote management is off: the management API answers only this machine (management_allow_remote turns on other machines)"}}"#,
                    )
                } else {
                    match auth.as_deref().and_then(|a| a.strip_prefix("Bearer ")) {
                        None | Some("") => (
                            "401 Unauthorized",
                            r#"{"error":{"code":"unauthorized","message":"missing management key"}}"#,
                        ),
                        Some(key) => match keyed(key) {
                            "ok" => ("200 OK", r#"{"version":"test"}"#),
                            "wrong" => (
                                "401 Unauthorized",
                                r#"{"error":{"code":"unauthorized","message":"invalid management key"}}"#,
                            ),
                            _ => (
                                "500 Internal Server Error",
                                r#"{"error":{"code":"internal","message":"could not finish"}}"#,
                            ),
                        },
                    }
                };
                let _ = stream.write_all(
                    format!(
                        "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                        body.len()
                    )
                    .as_bytes(),
                );
            }
        });
        (base, seen)
    }

    fn keyed(seen: &Mutex<Vec<Option<String>>>) -> Vec<String> {
        seen.lock().unwrap().iter().flatten().cloned().collect()
    }

    #[test]
    fn a_kept_key_is_not_sent_to_another_pluxy_at_the_address_now_or_after_a_restart() {
        let key = crate::managed::random_key();
        let answers_as = Arc::new(Mutex::new("a".repeat(32)));
        let (base, seen) =
            status_pluxy_as(Arc::new(AtomicBool::new(true)), answers_as.clone(), |_| {
                "ok"
            });
        let (dir, dirs, mut c) = confirmed_local(&base, Mode::Local);
        c.enter_key(None, &key, true).unwrap();
        assert_eq!(c.caller().call("GET", "/status", None).status, 200);
        c.view();
        assert_eq!(
            Settings::load(&dirs.settings()).unwrap().core_id,
            Some("a".repeat(32))
        );
        let sent = keyed(&seen).len();

        *answers_as.lock().unwrap() = "b".repeat(32);
        for _ in 0..2 {
            let r = c.caller().call("GET", "/status", None);
            assert_eq!(r.error.unwrap().code, "other_core");
            assert!(c.caller().open_event_stream("/events").is_err());
            assert_eq!(c.caller().upload("/packages/upload", b"x").status, 0);
            assert!(c.view().other_core);
            c = Connection::open(dirs.clone(), None);
        }
        assert_eq!(keyed(&seen).len(), sent, "the other pluxy was sent the key");

        c.enter_key(None, &key, true).unwrap();
        assert!(!c.view().other_core);
        assert_eq!(c.caller().call("GET", "/status", None).status, 200);
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_page_made_for_one_pluxy_is_refused_once_the_app_signs_in_to_another_at_its_address() {
        let answers_as = Arc::new(Mutex::new("a".repeat(32)));
        let (base, _) =
            status_pluxy_as(Arc::new(AtomicBool::new(true)), answers_as.clone(), |_| {
                "ok"
            });
        let (dir, _, mut c) = confirmed_local(&base, Mode::Local);
        c.enter_key(None, "one", false).unwrap();
        let page = c.view().connection;
        c.enter_key(None, "two", false).unwrap();
        assert_eq!(
            c.view().connection,
            page,
            "the same pluxy got a new connection"
        );
        *answers_as.lock().unwrap() = "b".repeat(32);
        c.enter_key(None, "three", false).unwrap();
        let now = c.view().connection;
        assert_ne!(now, page);
        let refused = c.caller().for_page(page.as_deref()).err().unwrap();
        assert_eq!(refused.error.unwrap().code, "core_changed");
        assert!(c.caller().for_page(None).is_err());
        assert!(c.caller().for_page(now.as_deref()).is_ok());
        assert_eq!(c.sign_out_of(page.as_deref()), Ok(false));
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_key_kept_before_the_app_noted_core_ids_is_tied_to_the_pluxy_that_takes_it() {
        let answers_as = Arc::new(Mutex::new("a".repeat(32)));
        let (base, seen) =
            status_pluxy_as(Arc::new(AtomicBool::new(true)), answers_as.clone(), |_| {
                "ok"
            });
        let (dir, dirs, mut c) = kept_local(&base, "an-older-kept-key");
        assert_eq!(c.caller().call("GET", "/status", None).status, 200);
        c.view();
        assert_eq!(
            Settings::load(&dirs.settings()).unwrap().core_id,
            Some("a".repeat(32))
        );
        let sent = keyed(&seen).len();
        *answers_as.lock().unwrap() = "b".repeat(32);
        let c = Connection::open(dirs, None);
        assert_eq!(c.caller().call("GET", "/status", None).status, 0);
        assert_eq!(keyed(&seen).len(), sent);
        fs::remove_dir_all(dir).unwrap();
    }

    fn unchosen() -> (PathBuf, Shared) {
        let dir =
            std::env::temp_dir().join(format!("pluxy-entry-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        (dir, Shared::new(Connection::open(dirs, None)))
    }

    fn lan() -> crate::tailnet::Reading {
        crate::tailnet::Reading::of(
            ["127.0.0.1", "192.168.1.5", "::1"]
                .map(|a| a.parse().unwrap())
                .to_vec(),
            Vec::new(),
        )
    }
    fn tailnet() -> crate::tailnet::Reading {
        crate::tailnet::Reading::of(
            ["127.0.0.1", "192.168.1.5", "100.101.1.2", "::1"]
                .map(|a| a.parse().unwrap())
                .to_vec(),
            ["100.92.228.112", "fd7a:115c:a1e0::9"]
                .map(|a| a.parse().unwrap())
                .to_vec(),
        )
    }

    fn to_stand_in(
        base: &str,
        reading: crate::tailnet::Reading,
    ) -> impl FnOnce(KeyTarget) -> Result<KeyTarget, String> {
        let addr: SocketAddr = base.trim_start_matches("http://").parse().unwrap();
        move |t: KeyTarget| Ok(t.route_at(Some(addr), &reading))
    }

    #[test]
    fn a_key_entry_started_during_a_sign_out_waits_for_it_and_is_not_refused_as_stale() {
        use std::sync::atomic::AtomicBool;
        let key = crate::managed::random_key();
        let right = key.clone();
        let (base, _) = status_pluxy(std::sync::Arc::new(AtomicBool::new(true)), move |k| {
            if k == right {
                "ok"
            } else {
                "wrong"
            }
        });
        let (dir, conn) = unchosen();
        let conn = &conn;
        let held = Held::default();
        let change = Some(Change {
            mode: Some(Mode::Local),
            url: Some(base),
            ..Change::default()
        });
        let (entered_tx, entered) = std::sync::mpsc::channel();
        let (release_tx, release) = std::sync::mpsc::channel::<()>();
        let entry = std::thread::scope(|s| {
            s.spawn(move || {
                let _ = conn.long(|c| {
                    let _ = c.sign_out();
                    entered_tx.send(()).unwrap();
                    release.recv().unwrap();
                });
            });
            entered.recv_timeout(Duration::from_secs(5)).unwrap();
            let entering = s.spawn(|| {
                enter_key(conn, &held, change, KeyTarget::route, |_, _| {
                    Ok(Some((key.clone(), false)))
                })
            });
            std::thread::sleep(Duration::from_millis(300));
            let early = entering.is_finished();
            release_tx.send(()).unwrap();
            assert!(
                !early,
                "the key entry took its snapshot of a busy connection"
            );
            entering.join().unwrap()
        });
        assert_eq!(entry.0, Entry::SignedIn);
        assert!(entry.1.signed_in);
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn the_key_is_asked_for_only_once_the_address_answers() {
        use std::sync::atomic::AtomicBool;
        let remote = std::sync::Arc::new(AtomicBool::new(false));
        let key = crate::managed::random_key();
        let right = key.clone();
        let (base, seen) = status_pluxy(
            remote.clone(),
            move |k| if k == right { "ok" } else { "wrong" },
        );
        let (dir, conn) = unchosen();
        let held = Held::default();
        let asked = std::cell::Cell::new(0);
        let ask = |key: &str| {
            let key = key.to_owned();
            let asked = &asked;
            move |_: String, _: bool| -> Result<Option<(String, bool)>, String> {
                asked.set(asked.get() + 1);
                Ok(Some((key, false)))
            }
        };
        let to = |url: &str| {
            Some(Change {
                mode: Some(Mode::Local),
                url: Some(url.into()),
                ..Change::default()
            })
        };
        let closed = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let nowhere = format!("http://{}", closed.local_addr().unwrap());
        drop(closed);
        let (entry, _) = enter_key(&conn, &held, to(&nowhere), KeyTarget::route, ask(&key));
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        let (entry, _) = enter_key(
            &conn,
            &held,
            to(&base.replace("http:", "https:")),
            KeyTarget::route,
            ask(&key),
        );
        assert_eq!(
            entry,
            Entry::Failed(
                "TLS verification or handshake failed; check the certificate authority".into()
            )
        );
        let (entry, view) = enter_key(&conn, &held, to(&base), KeyTarget::route, ask(&key));
        assert_eq!(entry, Entry::Failed(REMOTE_MANAGEMENT_OFF.into()));
        assert!(!view.signed_in);
        assert_eq!(
            asked.get(),
            0,
            "a key was asked for before the address answered"
        );
        assert!(
            seen.lock().unwrap().iter().all(Option::is_none),
            "a key was sent: {seen:?}",
            seen = seen.lock().unwrap()
        );
        remote.store(true, Ordering::SeqCst);
        let (entry, view) = enter_key(&conn, &held, to(&base), KeyTarget::route, ask(&key));
        assert_eq!(entry, Entry::SignedIn);
        assert!(view.signed_in);
        assert_eq!(asked.get(), 1);
        assert_eq!(
            seen.lock().unwrap().iter().flatten().collect::<Vec<_>>(),
            [&format!("Bearer {key}")]
        );
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn a_typed_key_is_used_again_at_its_address_until_that_pluxy_refuses_it() {
        use std::sync::atomic::{AtomicBool, AtomicUsize};
        let remote = std::sync::Arc::new(AtomicBool::new(true));
        let key = crate::managed::random_key();
        let right = key.clone();
        let calls = std::sync::Arc::new(AtomicUsize::new(0));
        let n = calls.clone();
        let (base, seen) = status_pluxy(remote.clone(), move |k| {
            if n.fetch_add(1, Ordering::SeqCst) == 0 {
                "fail"
            } else if k == right {
                "ok"
            } else {
                "wrong"
            }
        });
        let (other, _) = status_pluxy(remote, |_| "fail");
        let (dir, conn) = unchosen();
        let held = Held::default();
        let asked = std::cell::RefCell::new(Vec::<String>::new());
        let typing = |key: &str| {
            let key = key.to_owned();
            let asked = &asked;
            move |summary: String, _: bool| -> Result<Option<(String, bool)>, String> {
                asked.borrow_mut().push(summary);
                Ok(Some((key, false)))
            }
        };
        let to = |url: &str| {
            Some(Change {
                mode: Some(Mode::Local),
                url: Some(url.into()),
                ..Change::default()
            })
        };
        let route = KeyTarget::route;
        let (entry, _) = enter_key(&conn, &held, to(&base), route, typing(&key));
        assert_eq!(
            entry,
            Entry::Failed("The reply from pluxy was 500: could not finish".into())
        );
        let (entry, view) = enter_key(&conn, &held, to(&base), route, typing("never typed"));
        assert_eq!(entry, Entry::SignedIn);
        assert!(view.signed_in);
        assert_eq!(asked.borrow().len(), 1, "the key was asked for again");
        let keyed: Vec<String> = seen.lock().unwrap().iter().flatten().cloned().collect();
        assert_eq!(keyed, [format!("Bearer {key}"), format!("Bearer {key}")]);
        let (entry, _) = enter_key(&conn, &held, to(&base), route, typing("a wrong key"));
        assert_eq!(entry, Entry::WrongKey(KEY_REFUSED.into()));
        assert_eq!(asked.borrow().len(), 2);
        let (entry, _) = enter_key(&conn, &held, to(&base), route, typing(&key));
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(asked.borrow().len(), 3);
        let (entry, _) = enter_key(&conn, &held, to(&other), route, typing("typed for other"));
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(held.holds_for(&other));
        let before = seen.lock().unwrap().len();
        let (entry, _) = enter_key(&conn, &held, to(&base), route, typing(&key));
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(
            asked.borrow().len(),
            5,
            "the key held for another address was used"
        );
        assert!(
            !seen.lock().unwrap()[before..].contains(&Some("Bearer typed for other".into())),
            "a key went to an address it was not typed for"
        );
        let (entry, _) = enter_key(&conn, &held, to(&other), route, |_, _| {
            Ok(None::<(String, bool)>)
        });
        assert_eq!(entry, Entry::Cancelled);
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn a_held_key_goes_when_its_time_ends_or_the_address_changes() {
        use std::sync::atomic::AtomicBool;
        let remote = std::sync::Arc::new(AtomicBool::new(true));
        let (base, _) = status_pluxy(remote, |_| "fail");
        let (dir, conn) = unchosen();
        let held = Held::default();
        let to = |url: &str| {
            Some(Change {
                mode: Some(Mode::Local),
                url: Some(url.into()),
                ..Change::default()
            })
        };
        let typed = |_: String, _: bool| Ok(Some(("typed".to_string(), false)));
        let (entry, _) = enter_key(&conn, &held, to(&base), KeyTarget::route, typed);
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(held.holds_for(&base));
        let closed = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let nowhere = format!("http://{}", closed.local_addr().unwrap());
        drop(closed);
        let (entry, _) = enter_key(&conn, &held, to(&nowhere), KeyTarget::route, typed);
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(!held.holds_for(&base), "kept after the address changed");
        enter_key(&conn, &held, to(&base), KeyTarget::route, typed);
        assert!(held.holds_for(&base));
        let (entry, _) = enter_key(&conn, &held, to("not an address"), KeyTarget::route, typed);
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(!held.holds_for(&base), "kept after a bad address");
        let key = |ca: Option<&str>| HeldKey {
            id: 0,
            origin: "https://pluxy.example".into(),
            ca_file: ca.map(str::to_owned),
            home: None,
            key: Secret("typed".into()),
            remember: false,
            trusted: false,
            until: Instant::now() + HOLD_FOR,
        };
        held.hold(key(Some("/home/me/ca.pem")), held.ticket());
        assert!(held
            .take(
                "https://pluxy.example",
                Some("/home/me/other.pem"),
                None,
                false
            )
            .is_none());
        assert!(held
            .take("https://pluxy.example", None, None, false)
            .is_none());
        held.keep_only("https://pluxy.example", Some("/home/me/other.pem"), None);
        assert!(!held.holds_for("https://pluxy.example"));
        let brief = Held::lasting(Duration::from_millis(50));
        brief.hold(
            HeldKey {
                until: Instant::now() + brief.hold_for,
                ..key(None)
            },
            brief.ticket(),
        );
        assert!(brief.holds_for("https://pluxy.example"));
        std::thread::sleep(Duration::from_millis(400));
        assert!(
            !brief.holds_for("https://pluxy.example"),
            "still held after its time ended"
        );
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn a_tailscale_address_is_over_tailscale_only_when_tailscale_carries_it() {
        let (dir, conn) = unchosen();
        let target = |url: &str| {
            conn.lock()
                .unwrap()
                .prepare_key(Some(Change {
                    mode: Some(Mode::Remote),
                    url: Some(url.into()),
                    ..Change::default()
                }))
                .unwrap()
        };
        let peer: SocketAddr = "100.92.228.112:8317".parse().unwrap();
        let ts = "http://100.92.228.112:8317";
        let without = target(ts).route_at(Some(peer), &lan());
        assert_eq!(without.link, Some(Link::Plain));
        assert!(without.asks_trust());
        assert!(!without.client.tailscale_only());
        assert_eq!(
            without.summary(),
            "Key for http://100.92.228.112:8317\nTailscale does not carry the connection to this address from this computer, so it goes over plain http.\nOver plain http: anyone on this network can read the key and what the app sends.\nGo on only if you trust this network, such as your local network. Otherwise cancel, and use its https address, or its Tailscale address with Tailscale on here.\nConnects this app to http://100.92.228.112:8317"
        );
        let with = target(ts).route_at(Some(peer), &tailnet());
        assert_eq!(with.link, Some(Link::Tailscale));
        assert!(!with.asks_trust());
        assert!(with.client.tailscale_only());
        assert_eq!(
            with.summary(),
            "Key for http://100.92.228.112:8317\nOver Tailscale, which encrypts the connection.\nConnects this app to http://100.92.228.112:8317"
        );
        let own: SocketAddr = "100.101.1.2:8317".parse().unwrap();
        let mine = target("http://100.101.1.2:8317").route_at(Some(own), &tailnet());
        assert_eq!(mine.link, Some(Link::Plain));
        for stranger in ["100.64.9.9:8317", "[fd7a:115c:a1e0::8]:8317"] {
            let addr: SocketAddr = stranger.parse().unwrap();
            let no_peer = target(&format!("http://{stranger}")).route_at(Some(addr), &tailnet());
            assert_eq!(no_peer.link, Some(Link::Plain), "{stranger}");
            assert!(no_peer.asks_trust(), "{stranger}");
            assert!(!no_peer.client.tailscale_only(), "{stranger}");
        }
        let v6: SocketAddr = "[fd7a:115c:a1e0::9]:8317".parse().unwrap();
        let v6_peer = target("http://[fd7a:115c:a1e0::9]:8317").route_at(Some(v6), &tailnet());
        assert_eq!(v6_peer.link, Some(Link::Tailscale));
        let unchecked = target(ts);
        assert_eq!(unchecked.link, None);
        assert!(!unchecked.summary().contains("Tailscale"));
        assert!(target("http://.ts.net:8317").route().is_err());
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn the_status_line_says_over_tailscale_only_when_the_interfaces_say_it_is() {
        let peer: SocketAddr = "100.92.228.112:8317".parse().unwrap();
        let client = Client::routed(
            "http://100.92.228.112:8317",
            None,
            Route {
                pin: Some(peer),
                tailscale_only: true,
            },
        );
        assert_eq!(Link::of_with(&client, &tailnet()), Some(Link::Tailscale));
        assert_eq!(Link::of_with(&client, &lan()), Some(Link::TailscaleOff));
        assert_eq!(
            Link::of_with(&client, &crate::tailnet::Reading::default()),
            Some(Link::TailscaleOff)
        );
        let (dir, conn) = unchosen();
        let dirs = conn.grab().dirs.clone();
        Settings {
            mode: Some(Mode::Remote),
            url: Some("http://100.92.228.112:8317".into()),
            key: Some(crate::managed::random_key()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut reopened = Connection::open(dirs, None);
        assert!(reopened.client.as_ref().unwrap().tailscale_only());
        assert_eq!(reopened.view().link, Some(Link::TailscaleOff));
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn a_client_keeps_the_address_its_name_resolved_to() {
        use std::sync::atomic::AtomicBool;
        let (base, _) = status_pluxy(std::sync::Arc::new(AtomicBool::new(true)), |_| "ok");
        let port = base.rsplit(':').next().unwrap();
        let client = Client::routed(
            &format!("http://localhost:{port}"),
            None,
            Route {
                pin: None,
                tailscale_only: true,
            },
        );
        assert_eq!(client.peer(), None);
        client.call("a key", "GET", "/status", None);
        assert!(
            client.peer().is_some_and(|ip| ip.is_loopback()),
            "no address kept: {:?}",
            client.peer()
        );
    }

    #[test]
    fn a_tailscale_only_client_sends_nothing_off_tailscale() {
        use std::sync::atomic::AtomicBool;
        let (base, seen) = status_pluxy(std::sync::Arc::new(AtomicBool::new(true)), |_| "ok");
        let addr: SocketAddr = base.trim_start_matches("http://").parse().unwrap();
        let client = Client::routed(
            "http://100.92.228.112:8317",
            None,
            Route {
                pin: Some(addr),
                tailscale_only: true,
            },
        );
        let r = client.call("a key", "GET", "/status", None);
        assert_eq!(r.status, 0);
        assert_eq!(r.error.as_ref().map(|e| e.code.as_str()), Some("tailscale"));
        assert_eq!(answered(r), Err(TAILSCALE_OFF.into()));
        std::thread::sleep(Duration::from_millis(100));
        assert!(seen.lock().unwrap().is_empty(), "something was sent");
    }

    #[test]
    fn the_check_and_the_key_go_to_the_address_resolved_once() {
        use std::sync::atomic::AtomicBool;
        let remote = std::sync::Arc::new(AtomicBool::new(true));
        let key = crate::managed::random_key();
        let right = key.clone();
        let (pinned, at_pinned) =
            status_pluxy(
                remote.clone(),
                move |k| if k == right { "ok" } else { "wrong" },
            );
        let (elsewhere, at_elsewhere) = status_pluxy(remote, |_| "ok");
        let port = elsewhere.rsplit(':').next().unwrap();
        let (dir, conn) = unchosen();
        let held = Held::default();
        let (entry, view) = enter_key(
            &conn,
            &held,
            Some(Change {
                mode: Some(Mode::Local),
                url: Some(format!("http://localhost:{port}")),
                ..Change::default()
            }),
            to_stand_in(&pinned, lan()),
            |_, _| Ok(Some((key.clone(), false))),
        );
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(view.target, Some(format!("http://localhost:{port}")));
        assert_eq!(
            keyed(&at_pinned),
            [format!("Bearer {key}")],
            "the check and the key did not both reach the address resolved"
        );
        assert!(at_elsewhere.lock().unwrap().is_empty());
        fs::remove_dir_all(dir).ok();
        let key = crate::managed::random_key();
        let right = key.clone();
        let remote = std::sync::Arc::new(AtomicBool::new(true));
        let (stand_in, at_stand_in) =
            status_pluxy(remote, move |k| if k == right { "ok" } else { "wrong" });
        let addr: SocketAddr = stand_in.trim_start_matches("http://").parse().unwrap();
        let (dir, conn) = unchosen();
        let held = Held::default();
        let pinned_to = std::cell::Cell::new(None);
        let (entry, _) = enter_key(
            &conn,
            &held,
            Some(Change {
                mode: Some(Mode::Local),
                url: Some(format!("http://localhost:{}", addr.port())),
                ..Change::default()
            }),
            |t| {
                let t = t.route()?;
                pinned_to.set(t.client.peer());
                Ok(t)
            },
            |_, _| Ok(Some((key.clone(), false))),
        );
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(
            pinned_to.get(),
            Some(addr.ip()),
            "the route did not pin the address its name resolved to"
        );
        assert_eq!(keyed(&at_stand_in), [format!("Bearer {key}")]);
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn trust_in_a_network_comes_from_the_key_window_and_stays_with_its_address() {
        use std::sync::atomic::AtomicBool;
        assert!(serde_json::from_str::<Change>(
            r#"{"mode":"remote","url":"http://10.0.0.2:37575","trust_network":true}"#
        )
        .is_err());
        let remote = std::sync::Arc::new(AtomicBool::new(true));
        let key = crate::managed::random_key();
        let right = key.clone();
        let (pluxy, seen) = status_pluxy(remote, move |k| if k == right { "ok" } else { "wrong" });
        let (dir, conn) = unchosen();
        let held = Held::default();
        let to = |url: &str| {
            Some(Change {
                mode: Some(Mode::Remote),
                url: Some(url.into()),
                ..Change::default()
            })
        };
        let asked = std::cell::RefCell::new(Vec::<bool>::new());
        let answer = |reply: Option<&str>| {
            let reply = reply.map(str::to_owned);
            let asked = &asked;
            move |_: String, trust: bool| -> Result<Option<(String, bool)>, String> {
                asked.borrow_mut().push(trust);
                Ok(reply.map(|k| (k, false)))
            }
        };
        let home = "http://pluxy-home.test:8317";
        let (entry, _) = enter_key(
            &conn,
            &held,
            to(home),
            to_stand_in(&pluxy, lan()),
            answer(None),
        );
        assert_eq!(entry, Entry::Cancelled);
        assert!(seen.lock().unwrap().iter().all(Option::is_none));
        let (entry, view) = enter_key(
            &conn,
            &held,
            to(home),
            to_stand_in(&pluxy, lan()),
            answer(Some(&key)),
        );
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(view.link, Some(Link::Plain));
        assert_eq!(*asked.borrow(), [true, true]);
        let path = conn.grab().dirs.settings();
        assert!(Settings::load(&path).unwrap().trust_network);
        let (entry, _) = enter_key(
            &conn,
            &held,
            to(home),
            to_stand_in(&pluxy, lan()),
            answer(Some(&key)),
        );
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(asked.borrow().last(), Some(&false));
        let (entry, _) = enter_key(
            &conn,
            &held,
            to("http://pluxy-cafe.test:8317"),
            to_stand_in(&pluxy, lan()),
            answer(Some(&key)),
        );
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(asked.borrow().last(), Some(&true));
        let mut c = conn.grab();
        c.change(Change {
            mode: Some(Mode::Remote),
            url: Some("http://pluxy-office.test:8317".into()),
            ..Change::default()
        })
        .unwrap();
        assert!(!Settings::load(&path).unwrap().trust_network);
        assert_eq!(c.view().link, Some(Link::TailscaleOff));
        drop(c);
        enter_key(
            &conn,
            &held,
            to(home),
            to_stand_in(&pluxy, lan()),
            answer(Some(&key)),
        );
        let dirs = conn.grab().dirs.clone();
        assert_eq!(Connection::open(dirs, None).view().link, Some(Link::Plain));
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn the_key_window_says_how_the_key_travels() {
        let (dir, conn) = unchosen();
        let summary = |url: &str, peer: &str| {
            let t = conn
                .lock()
                .unwrap()
                .prepare_key(Some(Change {
                    mode: Some(Mode::Remote),
                    url: Some(url.into()),
                    ..Change::default()
                }))
                .unwrap();
            t.route_at(Some(peer.parse().unwrap()), &lan()).summary()
        };
        conn.grab().settings = Settings {
            mode: Some(Mode::Remote),
            url: Some("http://10.0.0.2:37575".into()),
            trust_network: true,
            ..Settings::default()
        };
        assert_eq!(
            summary("http://10.0.0.2:37575", "10.0.0.2:37575"),
            "Key for http://10.0.0.2:37575\nOver plain http: anyone on this network can read the key and what the app sends."
        );
        assert_eq!(
            summary("https://pluxy.example", "192.0.2.10:443"),
            "Key for https://pluxy.example\nSwitches from http://10.0.0.2:37575 to https://pluxy.example"
        );
        conn.grab().settings.mode = Some(Mode::Managed);
        let managed = summary("https://pluxy.example", "192.0.2.10:443");
        assert_eq!(
            managed,
            "Key for https://pluxy.example\nSwitches from the pluxy this app runs to https://pluxy.example"
        );
        assert!(!managed.contains("core"));
        fs::remove_dir_all(dir).ok();
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn a_caller_refuses_once_its_core_is_being_stopped() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-stopping-{}", crate::managed::random_key()));
        fs::create_dir_all(&dir).unwrap();
        let addr =
            crate::managed::listen_addr(&crate::managed::ensure_config(&dir).unwrap()).unwrap();
        let program = dir.join("core.sh");
        fs::write(
            &program,
            format!("#!/bin/sh\necho 'pluxy: listening on http://{addr}' >&2\ntrap 'sleep 2; exit 0' TERM\nwhile :; do sleep 0.1; done\n"),
        )
        .unwrap();
        {
            use std::os::unix::fs::PermissionsExt;
            fs::set_permissions(&program, fs::Permissions::from_mode(0o755)).unwrap();
        }
        let mut core =
            ManagedCore::start(fs::File::open(&program).unwrap(), &program, &dir, None).unwrap();
        let caller = Caller {
            client: Some(Client::new(core.base(), None)),
            key: Some(ManagementKey::of_core(&dir.join("config.json")).unwrap()),
            connection: None,
            gone: Some(core.gone()),
            _hold: core.hold(),
        };
        let stopping = std::thread::spawn(move || core.stop());
        std::thread::sleep(std::time::Duration::from_millis(500));
        let r = caller.call("GET", "/status", None);
        assert_eq!(
            r.error.as_ref().map(|e| e.message.as_str()),
            Some("the app's core has stopped"),
            "a call went out while the core was stopping"
        );
        stopping.join().unwrap();
        assert!(
            std::net::TcpListener::bind(addr).is_err(),
            "another program could listen on the core's address while a caller held it"
        );
        drop(caller);
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_retrying_call_lets_go_of_the_socket_before_it_asks_for_the_connection() {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let hold = std::sync::Arc::new(listener);
        let probe = std::sync::Arc::downgrade(&hold);
        let caller = Caller {
            client: Some(Client::new("http://127.0.0.1:1", None)),
            key: None,
            connection: None,
            gone: None,
            _hold: Some(hold),
        };
        let asked = std::cell::Cell::new(false);
        let r = caller.call_or_retry("GET", "/status", None, || {
            asked.set(true);
            assert!(
                probe.upgrade().is_none(),
                "the socket was still held while the current connection was asked for"
            );
            Caller {
                client: None,
                key: None,
                connection: None,
                gone: None,
                _hold: None,
            }
        });
        assert!(asked.get());
        assert_eq!(r.status, 401);
    }

    #[test]
    fn a_call_from_a_page_made_for_one_core_never_reaches_the_core_the_app_switched_to() {
        let reached = std::sync::Arc::new(std::sync::atomic::AtomicUsize::new(0));
        let switched_to = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let switched_base = format!("http://{}", switched_to.local_addr().unwrap());
        let seen = reached.clone();
        std::thread::spawn(move || {
            use std::io::{Read, Write};
            for stream in switched_to.incoming() {
                let mut stream = stream.unwrap();
                seen.fetch_add(1, std::sync::atomic::Ordering::SeqCst);
                let mut head = Vec::new();
                let mut byte = [0];
                while !head.ends_with(b"\r\n\r\n") && stream.read_exact(&mut byte).is_ok() {
                    head.push(byte[0]);
                }
                let _ = stream.write_all(
                    b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}",
                );
            }
        });
        let started_on = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let page_core = format!("http://{}", started_on.local_addr().unwrap());
        let current = || Caller {
            client: Some(Client::new(&switched_base, None)),
            key: Some(ManagementKey::given("k".into())),
            connection: Some("2 here".into()),
            gone: None,
            _hold: None,
        };
        let body = serde_json::json!({"records": []});
        let sent = match current().for_page(Some(&page_core)) {
            Ok(caller) => caller.call_or_retry("POST", "/usage/import", Some(&body), current),
            Err(refused) => refused,
        };
        assert_eq!(sent.status, 409);
        assert_eq!(
            sent.error.as_ref().map(|e| e.code.as_str()),
            Some("core_changed")
        );
        let uploaded = match current().for_page(Some(&page_core)) {
            Ok(caller) => caller.upload_or_retry("/packages/upload", b"pkg", current),
            Err(refused) => refused,
        };
        assert_eq!(uploaded.status, 409);
        assert_eq!(
            reached.load(std::sync::atomic::Ordering::SeqCst),
            0,
            "the core the app switched to was sent a call meant for the core the page was made for"
        );
        assert!(current().for_page(Some("2 here")).is_ok());
        assert!(current().for_page(Some("1 here")).is_err());
        assert!(current().for_page(None).is_err());
    }

    #[test]
    fn an_event_stream_refused_while_the_connection_changes_can_be_opened_again() {
        let signed_out = || Caller {
            client: Some(Client::new("http://127.0.0.1:1", None)),
            key: None,
            connection: None,
            gone: None,
            _hold: None,
        };
        let changing = signed_out().open_event_stream_or_retry("/events", || Caller {
            client: None,
            key: None,
            connection: None,
            gone: None,
            _hold: None,
        });
        assert_eq!(changing.err().map(|r| r.status), Some(0));
        let still_signed_out = signed_out().open_event_stream_or_retry("/events", signed_out);
        assert_eq!(still_signed_out.err().map(|r| r.status), Some(401));
    }

    #[test]
    fn a_failed_sign_in_save_preserves_the_old_connection() {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let server = std::thread::spawn(move || {
            let mut stream = accept_unnamed(&listener);
            let mut head = Vec::new();
            let mut byte = [0];
            while !head.ends_with(b"\r\n\r\n") {
                stream.read_exact(&mut byte).unwrap();
                head.push(byte[0]);
            }
            assert!(head.starts_with(b"GET /v0/management/status HTTP/1.1\r\n"));
            stream
                .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
                .unwrap();
        });
        let dir =
            std::env::temp_dir().join(format!("pluxy-entry-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        let old = crate::managed::random_key();
        Settings {
            mode: Some(Mode::Local),
            url: Some(base),
            key: Some(old.clone()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open(dirs.clone(), None);
        let before = c.view();
        std::fs::remove_file(dirs.settings()).unwrap();
        std::fs::create_dir(dirs.settings()).unwrap();
        assert!(c.sign_in(&crate::managed::random_key(), false).is_err());
        assert_eq!(
            c.view(),
            before,
            "failed persistence changed the connection"
        );
        assert_eq!(
            c.key.as_ref().map(ManagementKey::current),
            Some(old.clone())
        );
        server.join().unwrap();
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn native_entry_authenticates_before_switching_and_only_keeps_on_request() {
        use std::io::{Read, Write};
        let key = crate::managed::random_key();
        let refused = crate::managed::random_key();
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let accepted = key.clone();
        let server = std::thread::spawn(move || {
            for status in [401, 200, 200] {
                let mut stream = accept_unnamed(&listener);
                stream
                    .set_read_timeout(Some(std::time::Duration::from_secs(5)))
                    .unwrap();
                let mut head = Vec::new();
                let mut byte = [0];
                while !head.ends_with(b"\r\n\r\n") {
                    stream.read_exact(&mut byte).unwrap();
                    head.push(byte[0]);
                }
                let head = String::from_utf8(head).unwrap();
                assert!(head.starts_with("GET /v0/management/status HTTP/1.1\r\n"));
                assert_eq!(head.contains(&format!("Bearer {accepted}")), status == 200);
                let response = format!("HTTP/1.1 {status} response\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{{}}");
                stream.write_all(response.as_bytes()).unwrap();
            }
        });
        let dir =
            std::env::temp_dir().join(format!("pluxy-entry-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1".into()),
            key: Some(crate::managed::random_key()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open(dirs.clone(), None);
        let before = c.view();
        let saved = std::fs::read(dirs.settings()).unwrap();
        let change = || Change {
            mode: Some(Mode::Local),
            url: Some(base.clone()),
            ..Change::default()
        };
        assert_eq!(
            c.enter_key(Some(change()), &refused, true).unwrap_err(),
            "This management key was not accepted."
        );
        assert_eq!(c.view(), before);
        assert_eq!(std::fs::read(dirs.settings()).unwrap(), saved);
        c.enter_key(Some(change()), &key, false).unwrap();
        assert!(c.view().signed_in && !c.view().remembered);
        assert_eq!(Settings::load(&dirs.settings()).unwrap().key, None);
        c.enter_key(None, &key, true).unwrap();
        assert!(c.view().signed_in && c.view().remembered);
        assert_eq!(
            Settings::load(&dirs.settings()).unwrap().key.as_deref(),
            Some(key.as_str())
        );
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(
                std::fs::metadata(dirs.settings())
                    .unwrap()
                    .permissions()
                    .mode()
                    & 0o777,
                0o600
            );
        }
        assert!(!serde_json::to_string(&c.view()).unwrap().contains(&key));
        server.join().unwrap();
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_rotation_reply_without_a_usable_key_changes_nothing() {
        use std::io::{Read, Write};
        let bodies = [
            r#"{}"#,
            r#"{"value":""}"#,
            r#"{"value":"two words"}"#,
            r#"{"value":"line\nbreak"}"#,
            r#"{"value":7}"#,
        ];
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let server = std::thread::spawn(move || {
            for body in bodies {
                let mut stream = accept_unnamed(&listener);
                let mut head = Vec::new();
                let mut byte = [0];
                while !head.ends_with(b"\r\n\r\n") {
                    stream.read_exact(&mut byte).unwrap();
                    head.push(byte[0]);
                }
                assert!(head.starts_with(b"POST /v0/management/management-key/rotate HTTP/1.1\r\n"));
                let response = format!("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}", body.len());
                stream.write_all(response.as_bytes()).unwrap();
            }
        });
        let dir =
            std::env::temp_dir().join(format!("pluxy-rotate-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        let old = crate::managed::random_key();
        Settings {
            mode: Some(Mode::Local),
            url: Some(base),
            key: Some(old.clone()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open(dirs.clone(), None);
        let before = c.view();
        let saved = fs::read(dirs.settings()).unwrap();
        for _ in bodies {
            let r = c.rotate_key().err().expect("an unusable key was adopted");
            assert_eq!(r.status, 0);
            assert!(r.error.unwrap().message.contains("may have changed"));
            assert_eq!(c.view(), before);
            assert_eq!(
                c.key.as_ref().map(ManagementKey::current),
                Some(old.clone())
            );
            assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
        }
        server.join().unwrap();
        let target = c.prepare_rotation().ok().unwrap();
        c.sign_out().unwrap();
        assert_eq!(
            c.finish_rotation(target).err().unwrap().status,
            409,
            "a rotation confirmed for an older connection ran"
        );
        fs::remove_dir_all(dir).unwrap();
    }

    fn one_rotation(
        body: Option<String>,
    ) -> (
        String,
        std::sync::mpsc::Sender<()>,
        std::thread::JoinHandle<()>,
    ) {
        one_rotation_by(None, body)
    }

    fn one_rotation_by(
        id: Option<&'static str>,
        body: Option<String>,
    ) -> (
        String,
        std::sync::mpsc::Sender<()>,
        std::thread::JoinHandle<()>,
    ) {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let (done, held) = std::sync::mpsc::channel::<()>();
        let server = std::thread::spawn(move || {
            let mut stream = accept_named(&listener, id);
            let mut head = Vec::new();
            let mut byte = [0];
            while !head.ends_with(b"\r\n\r\n") {
                stream.read_exact(&mut byte).unwrap();
                head.push(byte[0]);
            }
            assert!(head.starts_with(b"POST /v0/management/management-key/rotate HTTP/1.1\r\n"));
            match body {
                Some(body) => {
                    let response = format!("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}", body.len());
                    stream.write_all(response.as_bytes()).unwrap();
                }
                None => {
                    let _ = held.recv_timeout(std::time::Duration::from_secs(120));
                }
            }
        });
        (base, done, server)
    }

    fn kept_local(base: &str, old: &str) -> (PathBuf, Dirs, Connection) {
        let dir =
            std::env::temp_dir().join(format!("pluxy-rotate-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        Settings {
            mode: Some(Mode::Local),
            url: Some(base.to_string()),
            key: Some(old.to_string()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let c = Connection::open(dirs.clone(), None);
        (dir, dirs, c)
    }

    #[test]
    fn a_rotation_core_never_answers_gives_up_early_and_changes_nothing() {
        let (base, done, server) = one_rotation(None);
        let old = crate::managed::random_key();
        let (dir, dirs, mut c) = kept_local(&base, &old);
        let saved = fs::read(dirs.settings()).unwrap();
        let started = std::time::Instant::now();
        let r = c
            .rotate_key()
            .err()
            .expect("a rotation without a reply succeeded");
        let waited = started.elapsed();
        assert!(
            waited < std::time::Duration::from_secs(60),
            "waited {waited:?} for a core that never answered"
        );
        assert_eq!(r.status, 0);
        assert!(r.error.unwrap().message.contains("may have changed"));
        assert_eq!(
            c.key.as_ref().map(ManagementKey::current),
            Some(old.clone())
        );
        assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
        drop(done);
        server.join().unwrap();
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    #[cfg(unix)]
    fn saving_the_connection_after_a_failed_save_keeps_the_rotated_key() {
        use std::os::unix::fs::PermissionsExt;
        let new = crate::managed::random_key();
        let (base, _done, server) = one_rotation(Some(format!(r#"{{"value":"{new}"}}"#)));
        let old = crate::managed::random_key();
        let (dir, dirs, mut c) = kept_local(&base, &old);
        let folder = dirs.settings().parent().unwrap().to_path_buf();
        fs::set_permissions(&folder, fs::Permissions::from_mode(0o500)).unwrap();
        let kept = c.rotate_key().map(|r| r.kept);
        fs::set_permissions(&folder, fs::Permissions::from_mode(0o700)).unwrap();
        server.join().unwrap();
        assert!(
            matches!(kept, Ok(Kept::NotSaved(_))),
            "the rotated key was saved in a read-only folder"
        );
        assert_eq!(
            Settings::load(&dirs.settings()).unwrap().key.as_deref(),
            Some(old.as_str())
        );
        c.change(Change {
            mode: Some(Mode::Local),
            url: Some(base),
            ..Change::default()
        })
        .unwrap();
        assert_eq!(
            Settings::load(&dirs.settings()).unwrap().key.as_deref(),
            Some(new.as_str()),
            "saving the connection again kept the key core no longer accepts"
        );
        assert_eq!(
            c.key.as_ref().map(ManagementKey::current),
            Some(new.clone())
        );
        assert!(c.view().remembered && c.view().error.is_none());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn key_preparation_validates_and_describes_the_destination_without_changing_state() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-prepare-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1234".into()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open(dirs.clone(), None);
        let before = c.view();
        let saved = fs::read(dirs.settings()).unwrap();
        let prepared = c
            .prepare_key(Some(Change {
                mode: Some(Mode::Remote),
                url: Some("https://example.com:9443".into()),
                ..Change::default()
            }))
            .unwrap();
        assert_eq!(prepared.summary(), "Key for https://example.com:9443\nSwitches from http://127.0.0.1:1234 to https://example.com:9443");
        assert_eq!(c.view(), before);
        assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
        for (mode, url, ca) in [
            (Mode::Managed, "", None),
            (Mode::Local, "http://example.com", None),
            (Mode::Remote, "http://127.0.0.1:1234", None),
            (Mode::Remote, "https://example.com/path", None),
            (
                Mode::Remote,
                "https://example.com",
                Some(dir.join("missing.pem").to_string_lossy().into_owned()),
            ),
        ] {
            assert!(c
                .prepare_key(Some(Change {
                    mode: Some(mode),
                    url: Some(url.into()),
                    ca_file: ca,
                    ..Change::default()
                }))
                .is_err());
        }
        let plain = c
            .prepare_key(Some(Change {
                mode: Some(Mode::Remote),
                url: Some("http://example.com".into()),
                ..Change::default()
            }))
            .unwrap();
        assert!(plain.client.tailscale_only() && !plain.settings.trust_network);
        let prepared = c.prepare_key(None).unwrap();
        c.sign_out().unwrap();
        assert_eq!(
            c.finish_key(prepared, &crate::managed::random_key(), false)
                .unwrap_err(),
            "The connection changed. Open key entry again."
        );
        fs::remove_dir_all(dir).unwrap();
    }

    fn confirmed_local(url: &str, mode: Mode) -> (PathBuf, Dirs, Connection) {
        let dir =
            std::env::temp_dir().join(format!("pluxy-confirmed-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        Settings {
            mode: Some(mode),
            url: Some(url.into()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let c = Connection::open(dirs.clone(), None);
        (dir, dirs, c)
    }

    #[test]
    fn reopening_with_a_local_config_reports_a_stopped_server_before_asking_for_a_key() {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let listen = listener.local_addr().unwrap();
        let base = format!("http://{listen}");
        let (dir, _, mut c) = confirmed_local(&base, Mode::Local);
        let config = dir.join("config.json");
        c.home_config = Some(config.clone());
        drop(listener);
        for key in [
            format!("$2{}", crate::managed::random_key()),
            crate::managed::random_key(),
        ] {
            fs::write(
                &config,
                serde_json::json!({"listen": listen.to_string(), "management_key": key})
                    .to_string(),
            )
            .unwrap();
            c.connect();
            let view = c.view();
            assert_eq!(view.target.as_deref(), Some(base.as_str()));
            assert!(!view.signed_in);
            let error = view.error.as_deref();
            assert!(
                error == Some("The connection to pluxy failed (I/O).")
                    || (cfg!(windows) && error == Some("The connection to pluxy timed out.")),
                "expected a connection failure before key entry, got {error:?}"
            );
        }
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn the_confirmation_names_the_last_confirmed_target_not_the_client() {
        let (dir, _dirs, c) = confirmed_local("http://example.com", Mode::Local);
        assert!(c.client.is_none(), "the saved address is not a local one");
        let to_local = |c: &Connection, url: &str| {
            c.prepare_key(Some(Change {
                mode: Some(Mode::Local),
                url: Some(url.into()),
                ..Change::default()
            }))
            .unwrap()
            .summary()
        };
        assert_eq!(
            to_local(&c, "http://127.0.0.1:1234"),
            "Key for http://127.0.0.1:1234\nSwitches from http://example.com to http://127.0.0.1:1234"
        );
        let (dir2, _dirs2, c2) = confirmed_local("https://example.com:9443", Mode::Remote);
        let kept = Change {
            mode: Some(Mode::Remote),
            url: Some("https://example.com:9443".into()),
            ..Change::default()
        };
        assert_eq!(
            c2.prepare_key(Some(kept)).unwrap().summary(),
            "Key for https://example.com:9443",
            "the saved target itself is no switch"
        );
        fs::remove_dir_all(dir).unwrap();
        fs::remove_dir_all(dir2).unwrap();
    }

    #[test]
    fn writing_the_running_version_again_restarts_or_falls_back() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-replacing-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        crate::managed::first_config_on_a_free_port(&dirs.core);
        let real = crate::managed::real_core();
        let name = real.file_name().unwrap().to_owned();
        let (a, b) = (dir.join("a").join(&name), dir.join("b").join(&name));
        for p in [&a, &b] {
            fs::create_dir_all(p.parent().unwrap()).unwrap();
            fs::copy(&real, p).unwrap();
        }
        {
            use std::io::Write;
            fs::OpenOptions::new()
                .append(true)
                .open(&b)
                .unwrap()
                .write_all(b"\0")
                .unwrap();
        }
        let mut c = Connection::open(dirs.clone(), None);
        let adopt = |c: &mut Connection, p: &Path| {
            c.change(Change {
                mode: Some(Mode::Managed),
                core_path: Some(p.display().to_string()),
                ..Change::default()
            })
            .unwrap();
            let (path, sha256, size) = c.prepare_adopt().unwrap();
            let id = Store::adopted_id(&sha256);
            c.apply(CoreChange::Adopt { path, sha256, size }).unwrap();
            id
        };
        let id_a = adopt(&mut c, &a);
        let id_b = adopt(&mut c, &b);
        let store = c.store().unwrap();
        let pid = c.core_pid().unwrap();

        let err = c
            .replacing(&store, &id_b, || {
                Err::<(), _>("the write failed".to_string())
            })
            .unwrap_err();
        let again = c.core_pid().unwrap();
        assert_eq!(c.running.as_deref(), Some(id_b.as_str()));
        if cfg!(windows) {
            assert_eq!(err, format!("the write failed; core {id_b} runs again"));
            assert_ne!(again, pid, "the core was not stopped first");
        } else {
            assert_eq!(err, "the write failed");
            assert_eq!(again, pid, "the core was stopped");
        }

        let program = store.folder(&id_b).join(cores::PROGRAM);
        let err = c
            .replacing(&store, &id_b, || {
                if cfg!(windows) {
                    change_installed(&program);
                }
                Err::<(), _>("the write failed".to_string())
            })
            .unwrap_err();
        if cfg!(windows) {
            assert!(
                err.starts_with(&format!(
                    "the write failed; core {id_b} did not start again: "
                )),
                "{err}"
            );
            assert!(err.ends_with(&format!("; core {id_a} runs again")), "{err}");
            assert_eq!(c.running.as_deref(), Some(id_a.as_str()));
            let st = store.state().unwrap();
            assert_eq!(st.selected.as_deref(), Some(id_a.as_str()));
            assert_eq!(st.failed.map(|f| f.version), Some(id_b.clone()));
            assert!(c.error.is_none(), "{:?}", c.error);
        } else {
            assert_eq!(err, "the write failed");
            assert_eq!(c.running.as_deref(), Some(id_b.as_str()));
        }
        c.stop_core();
        drop(c);
        cores::remove_tree(&dir);
    }

    #[cfg(windows)]
    fn change_installed(path: &Path) {
        use std::io::Write;
        let f = crate::private_windows::open_for_access_list(path, false).unwrap();
        crate::private_windows::make_private(&f, false).unwrap();
        drop(f);
        fs::OpenOptions::new()
            .append(true)
            .open(path)
            .unwrap()
            .write_all(b"\0")
            .unwrap();
    }

    #[cfg(not(windows))]
    fn change_installed(_: &Path) {}

    #[test]
    fn the_confirmation_names_an_unset_or_managed_source() {
        let dir = crate::test_dir::TestDir::new("confirmed");
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        let mut c = Connection::open_at_startup(dirs.clone(), None, false);
        let change = || Change {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1234".into()),
            ..Change::default()
        };
        assert!(c
            .prepare_key(Some(change()))
            .unwrap()
            .summary()
            .ends_with("Connects this app to http://127.0.0.1:1234"));
        c.settings.mode = Some(Mode::Managed);
        assert!(c
            .prepare_key(Some(change()))
            .unwrap()
            .summary()
            .ends_with("Switches from the pluxy this app runs to http://127.0.0.1:1234"));
    }

    #[cfg(unix)]
    #[test]
    fn a_stale_settings_temporary_file_is_removed_at_startup() {
        use std::os::unix::fs::symlink;
        let (dir, dirs, c) = confirmed_local("http://127.0.0.1:1", Mode::Local);
        drop(c);
        let stale = dirs.config.join(format!(
            "connection.json.{}.tmp",
            crate::managed::random_key()
        ));
        fs::write(&stale, b"{\"key\":\"half written").unwrap();
        let other_names = [
            "connection.json.planted.tmp".to_string(),
            "window.json.tmp".to_string(),
            format!("window.json.{}.tmp", crate::managed::random_key()),
            format!("connection.json.{}.bak", crate::managed::random_key()),
            format!(
                "connection.json.{}.tmp",
                crate::managed::random_key().to_uppercase()
            ),
        ];
        for name in &other_names {
            fs::write(dirs.config.join(name), b"x").unwrap();
        }
        let a_folder = dirs.config.join(format!(
            "connection.json.{}.tmp",
            crate::managed::random_key()
        ));
        fs::create_dir(&a_folder).unwrap();
        let victim = dirs.config.join("victim");
        fs::write(&victim, b"untouched").unwrap();
        let a_link = dirs.config.join(format!(
            "connection.json.{}.tmp",
            crate::managed::random_key()
        ));
        symlink(&victim, &a_link).unwrap();
        let saved = fs::read(dirs.settings()).unwrap();
        let mut c = Connection::open(dirs.clone(), None);
        assert!(!stale.exists(), "the stale temporary file is still there");
        for name in &other_names {
            assert!(dirs.config.join(name).exists(), "{name} was removed");
        }
        assert!(a_folder.is_dir());
        assert!(fs::symlink_metadata(&a_link).unwrap().is_symlink());
        assert_eq!(fs::read(&victim).unwrap(), b"untouched");
        assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
        assert!(c.view().error.is_none());
        fs::remove_dir_all(dir).unwrap();
    }

    fn held_status_core(
        key: String,
    ) -> (
        String,
        std::sync::mpsc::Receiver<()>,
        std::sync::mpsc::Sender<()>,
        std::thread::JoinHandle<()>,
    ) {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        let (arrived, reached) = std::sync::mpsc::channel::<()>();
        let (release, held) = std::sync::mpsc::channel::<()>();
        let server = std::thread::spawn(move || {
            let mut stream = accept_unnamed(&listener);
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
            assert!(head.starts_with("GET /v0/management/status HTTP/1.1\r\n"));
            assert!(head.contains(&format!("Bearer {key}")));
            arrived.send(()).unwrap();
            let _ = held.recv_timeout(Duration::from_secs(30));
            stream
                .write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
                .unwrap();
        });
        (base, reached, release, server)
    }

    fn lock_is_free(conn: &Shared) -> bool {
        let until = Instant::now() + Duration::from_secs(2);
        while Instant::now() < until {
            if let Ok(g) = conn.try_lock() {
                drop(g);
                return true;
            }
            std::thread::sleep(Duration::from_millis(10));
        }
        false
    }

    #[test]
    fn reads_are_answered_while_a_long_operation_runs_and_changes_are_refused() {
        let (dir, conn) = unchosen();
        conn.grab().settings.mode = Some(Mode::Managed);
        let (entered_tx, entered) = std::sync::mpsc::channel();
        let (release_tx, release) = std::sync::mpsc::channel::<()>();
        let conn = &conn;
        std::thread::scope(|s| {
            let work = s.spawn(move || {
                conn.long(|_| {
                    entered_tx.send(()).unwrap();
                    release.recv().unwrap();
                })
            });
            entered.recv_timeout(Duration::from_secs(5)).unwrap();
            let (read_tx, read) = std::sync::mpsc::channel();
            s.spawn(move || {
                let _ = read_tx.send(conn.grab().view());
            });
            let answered = read.recv_timeout(Duration::from_secs(2));
            if answered.is_err() {
                release_tx.send(()).unwrap();
            }
            let view = answered.expect("a read waited for the long operation");
            let core = view.core.unwrap();
            assert_eq!(
                (core.state, core.detail.as_deref()),
                ("recovering", Some(BUSY))
            );
            assert_eq!(conn.grab().mode(), Some(Mode::Managed));
            assert_eq!(conn.grab().core_pid(), None);
            assert_eq!(conn.long(|_| ()).unwrap_err(), BUSY);
            assert_eq!(conn.grab().sign_out().unwrap_err(), BUSY);
            assert_eq!(conn.grab().restart_core().unwrap_err(), BUSY);
            release_tx.send(()).unwrap();
            work.join().unwrap().unwrap();
        });
        conn.grab().sign_out().unwrap();
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_waiting_operation_runs_at_once_when_idle_and_after_the_running_one_otherwise() {
        let (dir, conn) = unchosen();
        let conn = &conn;
        let (done_tx, done) = std::sync::mpsc::channel();
        let (entered_tx, entered) = std::sync::mpsc::channel();
        let (release_tx, release) = std::sync::mpsc::channel::<()>();
        std::thread::scope(|s| {
            let idle_tx = done_tx.clone();
            s.spawn(move || {
                let ran = conn
                    .long_viewed_waiting(Duration::from_secs(60), |_| 1)
                    .map(|(n, _, _)| n);
                let _ = idle_tx.send(ran);
            });
            assert_eq!(done.recv_timeout(Duration::from_secs(5)), Ok(Ok(1)));
            s.spawn(move || {
                let _ = conn.long(|_| {
                    entered_tx.send(()).unwrap();
                    release.recv().unwrap();
                });
            });
            entered.recv_timeout(Duration::from_secs(5)).unwrap();
            s.spawn(move || {
                let ran = conn
                    .long_viewed_waiting(Duration::from_secs(60), |_| 2)
                    .map(|(n, _, _)| n);
                let _ = done_tx.send(ran);
            });
            assert!(done.recv_timeout(Duration::from_millis(300)).is_err());
            release_tx.send(()).unwrap();
            assert_eq!(done.recv_timeout(Duration::from_secs(5)), Ok(Ok(2)));
        });
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn native_actions_check_the_current_computer_without_reading_status_or_waiting() {
        let (dir, conn) = unchosen();
        let _dir = crate::test_dir::TestDir::own(dir);
        let mut c = conn.grab();
        c.home = Some(Home {
            mode: Mode::Remote,
            id: HOME_ID.into(),
            name: "Studio".into(),
            client: Client::new("https://studio.example", None),
            key: ManagementKey::given(crate::managed::random_key()),
        });
        c.shows_home = true;
        let home = c.view();
        assert!(conn.try_action_view().is_none());
        drop(c);

        let action = conn.try_action_view().unwrap();
        assert!(action.signed_in);
        assert_eq!(action.home.as_deref(), Some("Studio"));
        assert_eq!(action.connection, home.connection);
        assert_eq!(action.revision, home.revision);
        assert_eq!(action.link, None);
        conn.grab().show_device().unwrap();
        let device = conn.try_action_view().unwrap();
        assert!(!device.signed_in);
        assert_ne!(device.connection, action.connection);
        assert_ne!(device.revision, action.revision);
        assert_eq!(conn.read().version, home.version + 1);
    }

    #[test]
    fn reading_the_view_does_not_open_the_store() {
        let (dir, conn) = unchosen();
        conn.grab().settings.mode = Some(Mode::Managed);
        let cores = conn.grab().dirs.cores.clone();
        fs::remove_dir_all(&cores).unwrap();
        let core = conn.grab().view().core.unwrap();
        assert_eq!(core.state, "missing");
        assert!(!cores.exists());
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_panic_while_the_lock_was_held_does_not_fail_every_command() {
        let (dir, conn) = unchosen();
        let held = std::thread::scope(|s| {
            s.spawn(|| {
                let _guard = conn.grab();
                panic!("a holder panics");
            })
            .join()
        });
        assert!(held.is_err());
        assert!(conn.lock().is_err());
        assert_eq!(conn.grab().view().mode, None);
        conn.long(|c| c.sign_out()).unwrap().0.unwrap();
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_panic_inside_a_long_operation_ends_the_busy_state() {
        let (dir, conn) = unchosen();
        let panicked = std::thread::scope(|s| {
            s.spawn(|| conn.long(|_| panic!("a core operation panics")))
                .join()
        });
        assert!(panicked.is_err());
        assert_eq!(conn.grab().view().error.as_deref(), Some(LOST));
        conn.grab().sign_out().unwrap();
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn the_connection_read_is_answered_while_a_long_operation_runs() {
        let (dir, conn) = unchosen();
        conn.grab().settings.mode = Some(Mode::Managed);
        let (entered_tx, entered) = std::sync::mpsc::channel();
        let (release_tx, release) = std::sync::mpsc::channel::<()>();
        let conn = &conn;
        std::thread::scope(|s| {
            let work = s.spawn(move || {
                conn.long(|_| {
                    entered_tx.send(()).unwrap();
                    release.recv().unwrap();
                })
            });
            entered.recv_timeout(Duration::from_secs(5)).unwrap();
            let (read_tx, read) = std::sync::mpsc::channel();
            s.spawn(move || {
                let _ = read_tx.send(conn.read());
            });
            let answered = read.recv_timeout(Duration::from_secs(2));
            release_tx.send(()).unwrap();
            let view = answered.expect("the read waited for the long operation");
            assert_eq!(view.core.unwrap().detail.as_deref(), Some(BUSY));
            work.join().unwrap().unwrap();
        });
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    #[cfg(unix)]
    fn the_view_does_not_follow_a_linked_state_file() {
        let (dir, conn) = unchosen();
        conn.grab().settings.mode = Some(Mode::Managed);
        let cores = conn.grab().dirs.cores.clone();
        let store = Store::open(&cores).unwrap();
        let real = dir.join("elsewhere.json");
        fs::write(&real, br#"{"selected":"1.0.0"}"#).unwrap();
        std::os::unix::fs::symlink(&real, cores.join("state.json")).unwrap();
        let core = conn.read().core.unwrap();
        assert_eq!((core.state, core.version), ("missing", None));
        fs::remove_file(cores.join("state.json")).unwrap();
        fs::copy(&real, cores.join("state.json")).unwrap();
        let core = conn.read().core.unwrap();
        assert_eq!(
            (core.state, core.version.as_deref()),
            ("stopped", Some("1.0.0"))
        );
        drop(store);
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn nothing_starts_once_the_app_is_quitting() {
        let (dir, conn) = unchosen();
        conn.stop_when_idle_within(Duration::from_millis(100));
        assert_eq!(conn.long(|_| ()).unwrap_err(), QUITTING);
        assert_eq!(
            conn.long_viewed_waiting(Duration::from_secs(60), |_| ())
                .unwrap_err(),
            QUITTING
        );
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    fn a_waiting_operation_that_ran_out_of_time_keeps_what_it_was_given() {
        let (dir, conn) = unchosen();
        let conn = &conn;
        let (entered_tx, entered) = std::sync::mpsc::channel();
        let (release_tx, release) = std::sync::mpsc::channel::<()>();
        std::thread::scope(|s| {
            s.spawn(move || {
                let _ = conn.long(|_| {
                    entered_tx.send(()).unwrap();
                    release.recv().unwrap();
                });
            });
            entered.recv_timeout(Duration::from_secs(5)).unwrap();
            let mut given = Some("authorised change");
            let refused = conn.long_viewed_waiting(Duration::from_millis(100), |_| given.take());
            assert_eq!(refused.unwrap_err(), BUSY);
            assert_eq!(given, Some("authorised change"));
            release_tx.send(()).unwrap();
            let (taken, _, _) = loop {
                if let Ok(done) =
                    conn.long_viewed_waiting(Duration::from_millis(100), |_| given.take())
                {
                    break done;
                }
            };
            assert_eq!(taken, Some("authorised change"));
        });
        let _ = fs::remove_dir_all(dir);
    }

    #[test]
    #[cfg(target_os = "linux")]
    fn a_core_exit_seen_while_a_key_is_committed_shows_in_the_result_and_is_recovered() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-key-exit-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        crate::managed::first_config_on_a_free_port(&dirs.core);
        let real = crate::managed::real_core();
        let program = dir.join("program").join(real.file_name().unwrap());
        fs::create_dir_all(program.parent().unwrap()).unwrap();
        fs::copy(&real, &program).unwrap();
        let mut c = Connection::open(dirs, None);
        c.change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(program.display().to_string()),
            ..Change::default()
        })
        .unwrap();
        let (path, sha256, size) = c.prepare_adopt().unwrap();
        c.apply(CoreChange::Adopt { path, sha256, size }).unwrap();
        assert!(c.core_pid().is_some(), "the adopted core runs");
        let conn = Shared::new(c);
        let conn = &conn;
        let (entered_tx, entered) = std::sync::mpsc::channel();
        let (release_tx, release) = std::sync::mpsc::channel::<()>();
        let (result, view, plan) = std::thread::scope(|s| {
            let commit = s.spawn(move || {
                settle_key(conn, |c| {
                    entered_tx.send(()).unwrap();
                    release.recv().unwrap();
                    c.managed.as_mut().expect("the core runs").stop();
                    Err("the key was not saved".to_string())
                })
            });
            entered.recv_timeout(Duration::from_secs(5)).unwrap();
            assert_eq!(conn.grab().core_exited(), None);
            release_tx.send(()).unwrap();
            commit.join().unwrap()
        });
        assert_eq!(result.unwrap_err(), "the key was not saved");
        assert!(plan.is_some(), "no recovery was planned for the core exit");
        assert_eq!(view.core.unwrap().state, "recovering");
        conn.grab().stop_core();
        cores::remove_tree(&dir);
    }

    #[test]
    fn the_key_check_does_not_hold_the_connection_lock() {
        let key = crate::managed::random_key();
        let (base, reached, release, server) = held_status_core(key.clone());
        let (dir, dirs, c) = confirmed_local("http://127.0.0.1:1", Mode::Local);
        let conn = Shared::new(c);
        let target = conn
            .lock()
            .unwrap()
            .prepare_key(Some(Change {
                mode: Some(Mode::Local),
                url: Some(base),
                ..Change::default()
            }))
            .unwrap();
        let before = fs::read(dirs.settings()).unwrap();
        std::thread::scope(|s| {
            let entry = s.spawn(|| finish_key_unlocked(&conn, target, &key, true));
            reached.recv_timeout(Duration::from_secs(10)).unwrap();
            let free = lock_is_free(&conn);
            assert_eq!(
                fs::read(dirs.settings()).unwrap(),
                before,
                "the key was saved before the check passed"
            );
            release.send(()).unwrap();
            let (result, view, _) = entry.join().unwrap();
            assert!(free, "the connection lock was held during the key check");
            result.unwrap();
            assert!(view.signed_in && view.remembered);
        });
        server.join().unwrap();
        assert_eq!(
            Settings::load(&dirs.settings()).unwrap().key.as_deref(),
            Some(key.as_str())
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_connection_changed_during_the_key_check_refuses_the_key() {
        let key = crate::managed::random_key();
        let (base, reached, release, server) = held_status_core(key.clone());
        let (dir, dirs, c) = confirmed_local("http://127.0.0.1:1", Mode::Local);
        let conn = Shared::new(c);
        let target = conn
            .lock()
            .unwrap()
            .prepare_key(Some(Change {
                mode: Some(Mode::Local),
                url: Some(base),
                ..Change::default()
            }))
            .unwrap();
        let before = fs::read(dirs.settings()).unwrap();
        std::thread::scope(|s| {
            let entry = s.spawn(|| finish_key_unlocked(&conn, target, &key, true));
            reached.recv_timeout(Duration::from_secs(10)).unwrap();
            assert!(lock_is_free(&conn), "the connection lock was held");
            conn.grab().sign_out().unwrap();
            release.send(()).unwrap();
            let (result, view, _) = entry.join().unwrap();
            assert_eq!(
                result.unwrap_err(),
                "The connection changed. Open key entry again."
            );
            assert!(!view.signed_in);
        });
        server.join().unwrap();
        assert_eq!(fs::read(dirs.settings()).unwrap(), before);
        assert_eq!(
            conn.grab().settings.url.as_deref(),
            Some("http://127.0.0.1:1")
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn window_changes_cannot_supply_a_key() {
        let change = serde_json::json!({"mode": "local", "key": crate::managed::random_key()});
        assert!(
            serde_json::from_value::<Change>(change).is_err(),
            "connection_set still accepts a key from a webview"
        );
    }

    #[test]
    fn local_means_this_computer() {
        assert_eq!(
            local_origin("http://127.0.0.1:8400").unwrap(),
            "http://127.0.0.1:8400"
        );
        assert_eq!(
            local_origin("http://localhost:8400/").unwrap(),
            "http://localhost:8400"
        );
        assert_eq!(
            local_origin("http://[::1]:8400").unwrap(),
            "http://[::1]:8400"
        );
        assert_eq!(
            local_origin("http://127.1.2.3:1").unwrap(),
            "http://127.1.2.3:1"
        );
        for bad in [
            "http://10.0.0.2:8400",
            "http://example.com",
            "ftp://127.0.0.1",
            "http://127.0.0.1:8400/panel/",
            "http://u:p@127.0.0.1:8400",
            "http://127.0.0.1:8400?x",
            "127.0.0.1:8400",
            "",
        ] {
            assert!(local_origin(bad).is_err(), "{bad:?} was allowed");
        }
    }

    #[test]
    fn is_loopback_answers_the_shared_table() {
        #[derive(Deserialize)]
        struct Hosts {
            loopback: Vec<String>,
            other: Vec<String>,
        }
        let hosts: Hosts = serde_json::from_str(include_str!(
            "../../../internal/thismachine/testdata/hosts.json"
        ))
        .unwrap();
        assert!(!hosts.loopback.is_empty() && !hosts.other.is_empty());
        for h in hosts.loopback {
            let u = Url::parse(&format!("http://{h}:8317/"))
                .unwrap_or_else(|e| panic!("failed to parse loopback host {h:?}: {e}"));
            assert!(is_loopback(&u), "is_loopback({h:?}) = false");
        }
        for h in hosts.other {
            let u = Url::parse(&format!("http://{h}:8317/"))
                .unwrap_or_else(|e| panic!("failed to parse other host {h:?}: {e}"));
            assert!(!is_loopback(&u), "is_loopback({h:?}) = true");
        }
    }

    #[test]
    fn startup_core_off_keeps_saved_managed_mode_without_starting_a_program() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-startup-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        Settings {
            mode: Some(Mode::Managed),
            core_path: Some("/missing/startup-test-core".into()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open_at_startup(dirs, None, false);
        assert_eq!(c.mode(), Some(Mode::Managed));
        assert!(c.core_pid().is_none());
        assert!(
            c.view().error.is_none(),
            "a disabled startup must not try the missing program"
        );
        assert!(
            c.restart_core().is_err(),
            "explicit Start still tries the chosen program"
        );
        std::fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn the_stop_reason_tells_a_stop_by_the_person_from_one_never_started() {
        let dir = std::env::temp_dir().join(format!(
            "pluxy-stop-reason-{}",
            crate::managed::random_key()
        ));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        crate::managed::first_config_on_a_free_port(&dirs.core);
        let real = crate::managed::real_core();
        let program = dir.join("program").join(real.file_name().unwrap());
        fs::create_dir_all(program.parent().unwrap()).unwrap();
        fs::copy(&real, &program).unwrap();
        let mut c = Connection::open(dirs.clone(), None);
        c.change(Change {
            mode: Some(Mode::Managed),
            core_path: Some(program.display().to_string()),
            ..Change::default()
        })
        .unwrap();
        let (path, sha256, size) = c.prepare_adopt().unwrap();
        c.apply(CoreChange::Adopt { path, sha256, size }).unwrap();
        let pid = c.core_pid().expect("the adopted core runs");
        let reason = |c: &mut Connection| {
            let core = c.view().core.unwrap();
            (core.state, core.detail, core.stop_reason)
        };
        assert_eq!(reason(&mut c), ("running", None, None));

        c.stop_by_user().unwrap();
        assert_eq!(c.core_pid(), None);
        assert_eq!(reason(&mut c), ("stopped", None, Some("stopped_by_user")));
        let json = serde_json::to_value(c.view()).unwrap();
        assert_eq!(json["core"]["stop_reason"], "stopped_by_user");
        #[cfg(target_os = "linux")]
        assert!(
            !std::path::Path::new(&format!("/proc/{pid}")).exists(),
            "the stopped core {pid} still runs"
        );
        let _ = pid;

        c.resume_core().unwrap();
        assert_eq!(reason(&mut c), ("running", None, None));
        c.stop_core();
        drop(c);

        let mut c = Connection::open_at_startup(dirs.clone(), None, false);
        assert_eq!(c.core_pid(), None);
        assert_eq!(reason(&mut c), ("stopped", None, Some("not_started")));
        c.stop_by_user().unwrap();
        assert_eq!(reason(&mut c), ("stopped", None, Some("stopped_by_user")));
        c.restart_core().unwrap();
        assert_eq!(reason(&mut c), ("running", None, None));
        c.stop_core();
        drop(c);
        cores::remove_tree(&dir);
    }

    #[test]
    fn stopping_is_refused_for_a_pluxy_the_app_does_not_run() {
        for (mode, url) in [
            (Mode::Local, "http://127.0.0.1:1"),
            (Mode::Remote, "https://pluxy.example"),
        ] {
            let dir = std::env::temp_dir().join(format!(
                "pluxy-stop-foreign-{}",
                crate::managed::random_key()
            ));
            let dirs = Dirs {
                config: dir.join("config"),
                core: dir.join("core"),
                cores: dir.join("cores"),
            };
            Settings {
                mode: Some(mode),
                url: Some(url.into()),
                key: Some(crate::managed::random_key()),
                ..Settings::default()
            }
            .save(&dirs.settings())
            .unwrap();
            let mut c = Connection::open(dirs, None);
            let before = c.view();
            assert!(before.signed_in && before.target.is_some(), "{before:?}");
            let e = c.stop_by_user().unwrap_err();
            assert!(!e.contains("core"), "{e}");
            assert_eq!(c.view(), before, "{mode:?}");
            assert!(c.signed_in());
            fs::remove_dir_all(dir).unwrap();
        }
    }

    #[test]
    fn remote_means_another_computer() {
        assert_eq!(
            remote_origin("https://pluxy.example").unwrap(),
            "https://pluxy.example"
        );
        assert_eq!(
            remote_origin("https://127.0.0.1:9443/").unwrap(),
            "https://127.0.0.1:9443"
        );
        assert!(remote_origin("https://pluxy.example/sub").is_err());
        for here in [
            "http://127.0.0.1:8317",
            "http://localhost:8317",
            "http://localhost.:8317",
            "http://[::1]:8317",
        ] {
            assert!(remote_origin(here).unwrap_err().contains("https"), "{here}");
            assert!(local_origin(here).is_ok(), "{here}");
        }
        for elsewhere in [
            "http://pluxy.example",
            "http://10.0.0.2:37575",
            "http://100.101.102.103:8317",
            "http://home-server.tail1234.ts.net:8317",
            "http://localhost.example:8317",
            "http://LOCALHOST..:8317",
        ] {
            assert!(remote_origin(elsewhere).is_ok(), "{elsewhere}");
            assert!(local_origin(elsewhere).is_err(), "{elsewhere}");
        }
    }

    #[test]
    #[cfg(unix)]
    fn a_failed_sign_out_keeps_the_kept_key() {
        use std::os::unix::fs::PermissionsExt;
        let dir = std::env::temp_dir().join(format!(
            "pluxy-app-signout-{}",
            crate::managed::random_key()
        ));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1".into()),
            key: Some("kept-key".into()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open(dirs.clone(), None);
        fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let r = c.sign_out();
        fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        assert!(r.is_err());
        assert!(
            c.view().remembered,
            "the key is still on disk, and the view must say so"
        );
        c.sign_out().unwrap();
        assert!(!c.view().remembered);
        assert_eq!(Settings::load(&dirs.settings()).unwrap().key, None);
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn the_view_never_holds_the_key() {
        let dir =
            std::env::temp_dir().join(format!("pluxy-app-view-{}", crate::managed::random_key()));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1".into()),
            key: Some("secret-key-123".into()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open(dirs, None);
        let v = c.view();
        assert!(v.signed_in && v.remembered);
        assert!(c.view().version > v.version);
        assert!(!serde_json::to_string(&v)
            .unwrap()
            .contains("secret-key-123"));
        fs::remove_dir_all(dir).unwrap();
    }

    fn keyring_dirs(name: &str) -> (PathBuf, Dirs) {
        let dir = std::env::temp_dir().join(format!(
            "pluxy-keyring-{name}-{}",
            crate::managed::random_key()
        ));
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        (dir, dirs)
    }

    fn open_keyring(dirs: &Dirs, keyring: &Arc<crate::kept_key::MemoryKeyring>) -> Connection {
        Connection::open_with_keyring(
            dirs.clone(),
            None,
            true,
            None,
            background::runner(),
            keyring.clone(),
        )
    }

    fn accepting(key: &str) -> String {
        let accepted = key.to_owned();
        status_pluxy(Arc::new(AtomicBool::new(true)), move |k| {
            if k == accepted {
                "ok"
            } else {
                "wrong"
            }
        })
        .0
    }

    fn local(base: &str) -> Change {
        Change {
            mode: Some(Mode::Local),
            url: Some(base.to_owned()),
            ..Change::default()
        }
    }

    struct GatedKeyring {
        kept: Arc<crate::kept_key::MemoryKeyring>,
        loads: AtomicU64,
        gate: Mutex<std::sync::mpsc::Receiver<()>>,
    }

    impl Keyring for GatedKeyring {
        fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal> {
            self.kept.store_key(account, key)
        }

        fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal> {
            self.loads.fetch_add(1, Ordering::SeqCst);
            let _ = self
                .gate
                .lock()
                .unwrap()
                .recv_timeout(Duration::from_secs(10));
            self.kept.load_key(account)
        }

        fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal> {
            self.kept.erase_key(account)
        }
    }

    #[test]
    fn the_app_opens_before_the_keyring_answers_and_shows_that_it_waits() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("waits");
        Settings {
            mode: Some(Mode::Local),
            url: Some(base.clone()),
            keyring: true,
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let kept = crate::kept_key::MemoryKeyring::shared();
        kept.store_key(&format!("local:{base}"), &key).unwrap();
        let (answer, gate) = std::sync::mpsc::channel();
        let keyring = Arc::new(GatedKeyring {
            kept,
            loads: AtomicU64::new(0),
            gate: Mutex::new(gate),
        });
        let c = Connection::open_unsettled(
            dirs.clone(),
            None,
            true,
            None,
            background::runner(),
            keyring.clone(),
        );
        assert_eq!(keyring.loads.load(Ordering::SeqCst), 0);
        let shared = Arc::new(Shared::new(c));
        let waiting = shared.read();
        assert!(
            waiting.keyring_pending && !waiting.signed_in && waiting.error.is_none(),
            "{waiting:?}"
        );
        let settling = {
            let shared = Arc::clone(&shared);
            std::thread::spawn(move || shared.long(Connection::settle_at_start).map(|_| ()))
        };
        for _ in 0..500 {
            if keyring.loads.load(Ordering::SeqCst) > 0 {
                break;
            }
            std::thread::sleep(Duration::from_millis(10));
        }
        assert_eq!(keyring.loads.load(Ordering::SeqCst), 1);
        let still = shared.read();
        assert!(still.keyring_pending && !still.signed_in, "{still:?}");
        answer.send(()).unwrap();
        settling.join().unwrap().unwrap();
        let done = shared.read();
        assert!(
            !done.keyring_pending && done.signed_in && done.error.is_none(),
            "{done:?}"
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_change_to_the_same_core_while_the_app_waits_still_reads_the_kept_key() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("wait-change");
        Settings {
            mode: Some(Mode::Local),
            url: Some(base.clone()),
            keyring: true,
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.store_key(&format!("local:{base}"), &key).unwrap();
        let mut c = Connection::open_unsettled(
            dirs.clone(),
            None,
            true,
            None,
            background::runner(),
            keyring.clone(),
        );
        assert!(c.view().keyring_pending);
        c.change(local(&base)).unwrap();
        c.settle_at_start();
        let v = c.view();
        assert!(
            !v.keyring_pending && v.signed_in && v.remembered && v.error.is_none(),
            "{v:?}"
        );
        assert_eq!(c.key.as_ref().map(ManagementKey::current), Some(key));
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_kept_key_the_keyring_will_not_give_ends_the_wait_with_the_reason() {
        let (dir, dirs) = keyring_dirs("wait-refused");
        Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1".into()),
            keyring: true,
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring
            .store_key("local:http://127.0.0.1:1", "kept-key")
            .unwrap();
        keyring.refuse_with(Some(KeyringRefusal::Locked(
            "the keyring's unlock prompt was closed".into(),
        )));
        let mut c = Connection::open_unsettled(
            dirs.clone(),
            None,
            true,
            None,
            background::runner(),
            keyring.clone(),
        );
        assert!(c.view().keyring_pending);
        c.settle_at_start();
        let v = c.view();
        assert!(!v.keyring_pending && !v.signed_in && v.remembered, "{v:?}");
        assert_eq!(
            v.error.as_deref(),
            Some("The kept management key could not be read from the keyring (the keyring's unlock prompt was closed). Sign in again, or restart the app to try again.")
        );
        fs::remove_dir_all(dir).unwrap();

        let (dir, dirs) = keyring_dirs("no-wait");
        Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1".into()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open_unsettled(
            dirs.clone(),
            None,
            true,
            None,
            background::runner(),
            keyring,
        );
        let v = c.view();
        assert!(!v.keyring_pending && v.target.is_some(), "{v:?}");
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_pluxy_the_app_runs_is_started_only_once_the_window_can_open() {
        let (dir, dirs) = keyring_dirs("starts-after-window");
        Settings {
            mode: Some(Mode::Managed),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let mut c = Connection::open_unsettled(
            dirs.clone(),
            None,
            true,
            None,
            background::runner(),
            Arc::new(crate::kept_key::MemoryKeyring::default()),
        );
        let v = c.view();
        assert!(v.starting && v.error.is_none() && c.unsettled(), "{v:?}");
        c.settle_at_start();
        let v = c.view();
        assert!(!v.starting && !c.unsettled(), "{v:?}");
        fs::remove_dir_all(dir).unwrap();
    }

    #[cfg(unix)]
    #[test]
    fn failed_first_save_never_leaves_an_unrecorded_key() {
        use std::os::unix::fs::PermissionsExt;
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("first-save");
        let ring = crate::kept_key::MemoryKeyring::shared();
        ring.refuse_erase_with(Some(KeyringRefusal::Locked("locked".into())));
        let mut c = open_keyring(&dirs, &ring);
        fs::create_dir_all(&dirs.config).unwrap();
        fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let why = c.enter_key(Some(local(&base)), &key, true).unwrap_err();
        fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        assert!(
            why.contains("saving") && why.contains("connection.json"),
            "{why}"
        );
        drop(c);
        assert!(why.contains("Nothing was written to the keyring"));
        assert!(ring.accounts().is_empty());
        assert!(removals(&dirs).is_empty());
        ring.refuse_erase_with(None);
        let mut reopened = open_keyring(&dirs, &ring);
        assert_eq!(reopened.erase_kept_keys(), Ok(0));
        assert!(
            ring.accounts().is_empty(),
            "Remove pluxy missed an unrecorded key after restart"
        );
        fs::remove_dir_all(dir).unwrap();
    }

    struct BlockFinalSave {
        ring: Arc<crate::kept_key::MemoryKeyring>,
        path: PathBuf,
    }

    impl BlockFinalSave {
        fn install(c: &mut Connection, ring: &Arc<crate::kept_key::MemoryKeyring>) {
            ring.refuse_erase_with(Some(KeyringRefusal::Locked("locked".into())));
            c.keyring = Arc::new(Self {
                ring: ring.clone(),
                path: c.dirs.settings(),
            });
        }

        fn restore(dirs: &Dirs, account: &str, key: &str) -> Settings {
            let path = dirs.settings();
            fs::remove_dir(&path).unwrap();
            let original = path.with_extension("before");
            if original.exists() {
                fs::rename(original, &path).unwrap();
            }
            let saved = Settings::load(&path).unwrap();
            assert!(
                saved
                    .keyring_removals
                    .iter()
                    .any(|r| r.account == account && r.sha256.as_ref() == Some(&key_digest(key))),
                "no pending removal on disk before the keyring write"
            );
            assert!(!fs::read_to_string(&path).unwrap().contains(key));
            saved
        }
    }

    impl Keyring for BlockFinalSave {
        fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal> {
            if self.path.exists() {
                fs::rename(&self.path, self.path.with_extension("before")).unwrap();
            }
            fs::create_dir_all(&self.path).unwrap();
            self.ring.store_key(account, key)
        }

        fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal> {
            self.ring.load_key(account)
        }

        fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal> {
            self.ring.erase_key(account)
        }
    }

    #[test]
    fn failed_final_save_retries_the_new_entry_after_restart() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("last-save");
        let ring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &ring);
        BlockFinalSave::install(&mut c, &ring);
        assert!(c.enter_key(Some(local(&base)), &key, true).is_err());
        drop(c);
        let account = format!("local:{base}");
        let saved = BlockFinalSave::restore(&dirs, &account, &key);
        assert_eq!(saved.mode, None);
        assert!(ring.entry_for(&account).is_some());
        ring.refuse_erase_with(None);
        let _c = open_keyring(&dirs, &ring);
        assert!(ring.accounts().is_empty());
        assert!(removals(&dirs).is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn failed_final_save_of_a_home_key_is_visible_to_remove_pluxy() {
        let l = Linked::signed_in("home-last-save", true);
        BlockFinalSave::install(&mut l.conn.grab(), &l.keyring);
        assert!(matches!(
            l.show_home(typed(&l.home_key, true)).0,
            Entry::Failed(_)
        ));
        let saved = BlockFinalSave::restore(&l.dirs, &home_account(&l.home), &l.home_key);
        assert!(saved.home.is_none() && saved.keyring);
        let mut reopened = open_keyring(&l.dirs, &l.keyring);
        assert!(l.device_entry().is_some() && l.home_entry().is_some());
        l.keyring.refuse_erase_with(None);
        assert_eq!(reopened.erase_kept_keys(), Ok(2));
        assert!(l.keyring.accounts().is_empty());
    }

    #[test]
    fn failed_final_save_of_a_rotated_file_key_keeps_the_removal_on_disk() {
        let new = crate::managed::random_key();
        let (base, _done, server) = one_rotation(Some(format!(r#"{{"value":"{new}"}}"#)));
        let old = crate::managed::random_key();
        let (dir, dirs, mut c) = kept_local(&base, &old);
        let ring = crate::kept_key::MemoryKeyring::shared();
        BlockFinalSave::install(&mut c, &ring);
        let rotated = c.rotate_key().unwrap();
        server.join().unwrap();
        assert!(matches!(rotated.kept, Kept::NotSaved(_)));
        assert!(c.held_key().as_deref() == Some(new.as_str()));
        let saved = BlockFinalSave::restore(&dirs, &format!("local:{base}"), &new);
        assert!(saved.key.as_deref() == Some(old.as_str()));
        ring.refuse_erase_with(None);
        assert_eq!(c.erase_kept_keys(), Ok(1));
        assert!(ring.accounts().is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_pending_digest_never_removes_a_different_entry() {
        for restart in [true, false] {
            let (dir, dirs) = keyring_dirs("different");
            let ring = crate::kept_key::MemoryKeyring::shared();
            let account = "local:http://127.0.0.1:1";
            let replacement = crate::managed::random_key();
            ring.store_key(account, &replacement).unwrap();
            Settings {
                keyring_removals: vec![KeyringRemoval {
                    account: account.into(),
                    sha256: Some(key_digest(&crate::managed::random_key())),
                }],
                ..Settings::default()
            }
            .save(&dirs.settings())
            .unwrap();
            let mut c = Connection::open_unsettled(
                dirs.clone(),
                None,
                true,
                None,
                background::runner(),
                ring.clone(),
            );
            if restart {
                c.settle_at_start();
                assert!(removals(&dirs).is_empty());
            } else {
                assert_eq!(c.erase_kept_keys(), Ok(0));
            }
            assert!(ring.entry_for(account).as_deref() == Some(replacement.as_str()));
            fs::remove_dir_all(dir).unwrap();
        }
    }

    #[test]
    fn a_file_key_from_an_older_app_identifies_only_an_exact_keyring_copy() {
        let (dir, dirs) = keyring_dirs("older-copy");
        let ring = crate::kept_key::MemoryKeyring::shared();
        let key = crate::managed::random_key();
        let base = "http://127.0.0.1:1";
        let local = format!("local:{base}");
        let home = home_account(base);
        Settings {
            mode: Some(Mode::Local),
            url: Some(base.into()),
            key: Some(key.clone()),
            home: Some(HomeSettings {
                url: base.into(),
                key: Some(key.clone()),
                ..HomeSettings::default()
            }),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        ring.store_key(&local, &key).unwrap();
        ring.store_key(&home, &crate::managed::random_key())
            .unwrap();
        let mut c = Connection::open_unsettled(
            dirs.clone(),
            None,
            true,
            None,
            background::runner(),
            ring.clone(),
        );
        assert_eq!(c.erase_kept_keys(), Ok(1));
        assert_eq!(ring.accounts(), std::slice::from_ref(&home));
        ring.store_key(&home, &key).unwrap();
        assert_eq!(c.erase_kept_keys(), Ok(1));
        assert!(ring.accounts().is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn failed_final_save_of_a_rotated_home_key_is_retried_after_restart() {
        let new = crate::managed::random_key();
        let (home, _done, server) =
            one_rotation_by(Some(HOME_ID), Some(format!(r#"{{"value":"{new}"}}"#)));
        let (dir, dirs) = keyring_dirs("home-rotate-save");
        let ring = crate::kept_key::MemoryKeyring::shared();
        let mut c = Connection::open(dirs.clone(), None);
        let target = c.prepare_home_key(&home, HOME_ID, "server").unwrap();
        let old = crate::managed::random_key();
        c.commit_key(target, ManagementKey::given(old.clone()), true)
            .unwrap();
        BlockFinalSave::install(&mut c, &ring);
        let rotated = c.rotate_key().unwrap();
        server.join().unwrap();
        assert!(matches!(rotated.kept, Kept::NotSaved(_)));
        assert!(c.home.as_ref().unwrap().key.current() == new);
        drop(c);
        let saved = BlockFinalSave::restore(&dirs, &home_account(&home), &new);
        assert!(saved.home.unwrap().key.as_deref() == Some(old.as_str()));
        ring.refuse_erase_with(None);
        let _reopened = open_keyring(&dirs, &ring);
        assert!(ring.accounts().is_empty());
        assert!(removals(&dirs).is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_store_with_an_unknown_outcome_can_be_cleaned_up() {
        struct LostReply(Arc<crate::kept_key::MemoryKeyring>);
        impl Keyring for LostReply {
            fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal> {
                self.0.store_key(account, key)?;
                Err(KeyringRefusal::Failed("keyring stopped answering".into()))
            }
            fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal> {
                self.0.load_key(account)
            }
            fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal> {
                self.0.erase_key(account)
            }
        }
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("unknown");
        let ring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &ring);
        c.keyring = Arc::new(LostReply(ring.clone()));
        let why = c.enter_key(Some(local(&base)), &key, true).unwrap_err();
        assert!(why.contains("keyring stopped answering"));
        assert_eq!(removals(&dirs), [format!("local:{base}")]);
        assert!(!c.view().signed_in);
        drop(c);
        let _reopened = open_keyring(&dirs, &ring);
        assert!(ring.accounts().is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_kept_key_goes_to_the_keyring_and_never_into_the_file() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("kept");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);
        c.enter_key(Some(local(&base)), &key, true).unwrap();
        assert_eq!(
            keyring.entry_for(&format!("local:{base}")),
            Some(key.clone())
        );
        let text = fs::read_to_string(dirs.settings()).unwrap();
        assert!(!text.contains(&key), "{text}");
        let saved = Settings::load(&dirs.settings()).unwrap();
        assert!(saved.keyring && saved.key.is_none(), "{text}");
        assert!(saved.keyring_removals.is_empty());
        let v = c.view();
        assert!(v.signed_in && v.remembered && v.key_file.is_none());
        assert!(c.take_notices().is_empty());
        drop(c);
        let c = open_keyring(&dirs, &keyring);
        assert_eq!(c.key.as_ref().map(ManagementKey::current), Some(key));
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn with_no_keyring_the_key_stays_in_a_private_file_and_the_app_says_so() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("none");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        let mut c = open_keyring(&dirs, &keyring);
        c.enter_key(Some(local(&base)), &key, true).unwrap();
        let saved = Settings::load(&dirs.settings()).unwrap();
        assert_eq!(saved.key.as_deref(), Some(key.as_str()));
        assert!(!saved.keyring);
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(dirs.settings()).unwrap().permissions().mode();
            assert_eq!(mode & 0o777, 0o600);
        }
        let v = c.view();
        assert!(v.signed_in && v.remembered);
        assert_eq!(v.key_file, Some(dirs.settings().display().to_string()));
        assert_eq!(v.key_refused, None);
        assert_eq!(
            c.take_notices(),
            [format!(
                "The app keeps this management key in {}, a file only you can read, because this computer has no keyring the app can use.",
                dirs.settings().display()
            )]
        );
        let notice = Kept::Device(KeptIn::File(
            dirs.settings(),
            KeyringRefusal::Absent("no Secret Service".into()),
        ))
        .notice();
        assert!(
            notice.contains(&format!(
                "keeps it in {}, a file only you can read, because this computer has no keyring",
                dirs.settings().display()
            )),
            "{notice}"
        );
        let refused = Kept::Device(KeptIn::File(
            dirs.settings(),
            KeyringRefusal::Locked("the keyring's unlock prompt was closed".into()),
        ))
        .notice();
        assert!(
            refused.contains(&format!(
                "keeps it in {}, a file only you can read, because the keyring refused it (the keyring's unlock prompt was closed).",
                dirs.settings().display()
            )),
            "{refused}"
        );
        assert!(!refused.contains("no keyring"), "{refused}");
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_keyring_that_refuses_keeps_no_key_and_says_why() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("refused");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);
        let before = c.view();
        keyring.refuse_with(Some(KeyringRefusal::Locked(
            "the keyring's unlock prompt was closed".into(),
        )));
        let why = c.enter_key(Some(local(&base)), &key, true).unwrap_err();
        assert!(
            why.starts_with("The key was not kept: the keyring's unlock prompt was closed."),
            "{why}"
        );
        assert_eq!(c.view(), before);
        assert!(!dirs.settings().exists());
        assert!(keyring.accounts().is_empty());
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn a_key_kept_in_an_older_file_moves_into_the_keyring_on_load() {
        let key = crate::managed::random_key();
        let (dir, dirs) = keyring_dirs("move");
        Settings {
            mode: Some(Mode::Remote),
            url: Some("https://pluxy.example:8317".into()),
            key: Some(key.clone()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);
        assert_eq!(
            keyring.entry_for("remote:https://pluxy.example:8317"),
            Some(key.clone())
        );
        let text = fs::read_to_string(dirs.settings()).unwrap();
        assert!(!text.contains(&key), "{text}");
        assert!(Settings::load(&dirs.settings()).unwrap().keyring);
        assert_eq!(c.key.as_ref().map(ManagementKey::current), Some(key));
        let v = c.view();
        assert!(v.signed_in && v.remembered && v.key_file.is_none());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn an_older_file_key_never_overwrites_a_newer_keyring_entry() {
        let older = crate::managed::random_key();
        let newer = crate::managed::random_key();
        let account = "remote:https://pluxy.example:8317";
        let (dir, dirs) = keyring_dirs("newer");
        Settings {
            mode: Some(Mode::Remote),
            url: Some("https://pluxy.example:8317".into()),
            key: Some(older.clone()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.store_key(account, &newer).unwrap();
        let c = open_keyring(&dirs, &keyring);
        assert_eq!(keyring.entry_for(account), Some(newer.clone()));
        let text = fs::read_to_string(dirs.settings()).unwrap();
        assert!(!text.contains(&older), "{text}");
        let saved = Settings::load(&dirs.settings()).unwrap();
        assert!(saved.keyring && saved.key.is_none(), "{text}");
        assert_eq!(c.key.as_ref().map(ManagementKey::current), Some(newer));
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_key_that_cannot_move_into_the_keyring_leaves_the_older_file_as_it_was() {
        let key = crate::managed::random_key();
        let older = Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1".into()),
            key: Some(key.clone()),
            ..Settings::default()
        };
        for (refusal, said) in [
            (KeyringRefusal::Absent("no Secret Service".into()), None),
            (
                KeyringRefusal::Locked("the keyring's unlock prompt was closed".into()),
                Some("the keyring's unlock prompt was closed"),
            ),
            (
                KeyringRefusal::Failed("access denied".into()),
                Some("access denied"),
            ),
        ] {
            let (dir, dirs) = keyring_dirs("stay");
            older.save(&dirs.settings()).unwrap();
            let saved = fs::read(dirs.settings()).unwrap();
            let keyring = crate::kept_key::MemoryKeyring::shared();
            keyring.refuse_with(Some(refusal));
            let mut c = open_keyring(&dirs, &keyring);
            assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
            assert_eq!(
                c.key.as_ref().map(ManagementKey::current),
                Some(key.clone())
            );
            let v = c.view();
            assert_eq!(v.key_file, Some(dirs.settings().display().to_string()));
            assert_eq!(v.key_refused.as_deref(), said);
            fs::remove_dir_all(dir).unwrap();
        }
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let (dir, dirs) = keyring_dirs("stay-read-only");
            older.save(&dirs.settings()).unwrap();
            let saved = fs::read(dirs.settings()).unwrap();
            let keyring = crate::kept_key::MemoryKeyring::shared();
            fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
            let mut c = open_keyring(&dirs, &keyring);
            fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
            assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
            assert!(keyring.accounts().is_empty(), "{:?}", keyring.accounts());
            assert_eq!(
                c.key.as_ref().map(ManagementKey::current),
                Some(key.clone())
            );
            let v = c.view();
            assert_eq!(v.key_file, Some(dirs.settings().display().to_string()));
            assert_eq!(v.key_refused, None);
            let unsaved = v.key_save_failed.unwrap_or_default();
            assert!(
                unsaved.starts_with(&format!("saving {}", dirs.settings().display()))
                    && unsaved.contains("Permission denied"),
                "{unsaved:?}"
            );
            fs::remove_dir_all(dir).unwrap();
        }
    }

    #[cfg(unix)]
    #[test]
    fn a_newer_keyring_entry_is_used_even_when_the_file_cannot_drop_the_older_key() {
        use std::os::unix::fs::PermissionsExt;
        let older = crate::managed::random_key();
        let newer = crate::managed::random_key();
        let account = "remote:https://pluxy.example:8317";
        let (dir, dirs) = keyring_dirs("newer-read-only");
        Settings {
            mode: Some(Mode::Remote),
            url: Some("https://pluxy.example:8317".into()),
            key: Some(older.clone()),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let saved = fs::read(dirs.settings()).unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.store_key(account, &newer).unwrap();
        fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let mut c = open_keyring(&dirs, &keyring);
        fs::set_permissions(&dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
        assert_eq!(keyring.entry_for(account), Some(newer.clone()));
        assert_eq!(c.key.as_ref().map(ManagementKey::current), Some(newer));
        let v = c.view();
        assert!(v.signed_in && v.remembered && v.key_file.is_none(), "{v:?}");
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_kept_key_the_keyring_cannot_give_back_is_not_used_and_the_app_says_why() {
        let (dir, dirs) = keyring_dirs("unreadable");
        Settings {
            mode: Some(Mode::Local),
            url: Some("http://127.0.0.1:1".into()),
            keyring: true,
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let saved = fs::read(dirs.settings()).unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring
            .store_key("local:http://127.0.0.1:1", "kept-key")
            .unwrap();
        keyring.refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        let mut c = open_keyring(&dirs, &keyring);
        let v = c.view();
        assert!(!v.signed_in && v.remembered);
        assert!(
            v.error.as_deref().is_some_and(|e| e.starts_with(
                "The kept management key is in this computer's keyring, which the app cannot use now (no Secret Service)."
            )),
            "{:?}",
            v.error
        );
        assert_eq!(fs::read(dirs.settings()).unwrap(), saved);
        fs::remove_dir_all(dir).unwrap();
    }

    fn removals(dirs: &Dirs) -> Vec<String> {
        Settings::load(&dirs.settings())
            .unwrap()
            .keyring_removals
            .into_iter()
            .map(|r| r.account)
            .collect()
    }

    #[test]
    fn an_entry_the_keyring_would_not_erase_is_kept_for_removal_and_said_once() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let other = accepting(&key);
        let account = format!("local:{base}");
        let (dir, dirs) = keyring_dirs("unerased");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);
        c.enter_key(Some(local(&base)), &key, true).unwrap();
        keyring.refuse_erase_with(Some(KeyringRefusal::Locked("the keyring is locked".into())));
        c.change(local(&other)).unwrap();
        assert_eq!(keyring.entry_for(&account), Some(key.clone()));
        assert_eq!(removals(&dirs), std::slice::from_ref(&account));
        let notices = c.take_notices();
        assert_eq!(
            notices,
            [format!("The app could not remove the management key it kept for {base} from this computer's keyring (the keyring is locked). It tries again the next time it can use the keyring.")]
        );
        assert!(c.take_notices().is_empty());

        c.enter_key(Some(local(&other)), &key, true).unwrap();
        assert_eq!(removals(&dirs), std::slice::from_ref(&account));
        assert!(c.take_notices().is_empty());

        keyring.refuse_erase_with(None);
        c.enter_key(Some(local(&other)), &key, true).unwrap();
        assert_eq!(keyring.accounts(), [format!("local:{other}")]);
        assert!(removals(&dirs).is_empty());
        assert!(c.take_notices().is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_sign_in_elsewhere_that_could_not_erase_the_old_entry_still_signs_in() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let other = accepting(&key);
        let account = format!("local:{base}");
        let (dir, dirs) = keyring_dirs("unerased-sign-in");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);
        c.enter_key(Some(local(&base)), &key, true).unwrap();
        keyring.refuse_erase_with(Some(KeyringRefusal::Failed("access denied".into())));
        c.enter_key(Some(local(&other)), &key, false).unwrap();
        assert!(c.view().signed_in);
        assert_eq!(keyring.entry_for(&account), Some(key.clone()));
        assert_eq!(removals(&dirs), std::slice::from_ref(&account));
        assert_eq!(c.take_notices().len(), 1);
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_rotation_that_moved_the_key_to_the_file_keeps_the_old_entry_for_removal() {
        let new = crate::managed::random_key();
        let (base, _done, server) = one_rotation(Some(format!(r#"{{"value":"{new}"}}"#)));
        let old = crate::managed::random_key();
        let account = format!("local:{base}");
        let (dir, dirs) = keyring_dirs("rotated-away");
        Settings {
            mode: Some(Mode::Local),
            url: Some(base.clone()),
            keyring: true,
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.store_key(&account, &old).unwrap();
        let mut c = open_keyring(&dirs, &keyring);
        keyring.refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        let rotated = c.rotate_key().map(|r| r.kept);
        server.join().unwrap();
        assert!(matches!(rotated, Ok(Kept::Device(_))), "{rotated:?}");
        assert_eq!(keyring.entry_for(&account), Some(old));
        let saved = Settings::load(&dirs.settings()).unwrap();
        assert_eq!(saved.key.as_deref(), Some(new.as_str()));
        assert_eq!(removals(&dirs), std::slice::from_ref(&account));
        assert_eq!(c.take_notices().len(), 1);
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_file_key_replaces_only_the_entry_value_its_pending_removal_names() {
        let account = "remote:https://pluxy.example:8317";
        let removal = |names: &str| {
            format!(
                r#"{{"mode":"remote","url":"https://pluxy.example:8317","key":"from-file","keyring_removals":[{names}]}}"#
            )
        };
        for (names, wins) in [
            (
                format!(
                    r#"{{"account":"{account}","sha256":"a03f2386ae06b21109577020844df367857b72c2fcce384c1896fed98a89c82b"}}"#
                ),
                "from-file",
            ),
            (
                format!(r#"{{"account":"{account}","sha256":"{}"}}"#, "0".repeat(64)),
                "stale",
            ),
            (format!(r#"{{"account":"{account}"}}"#), "stale"),
            (format!(r#""{account}""#), "stale"),
        ] {
            let (dir, dirs) = keyring_dirs("stale-entry");
            fs::create_dir_all(&dirs.config).unwrap();
            fs::write(dirs.settings(), removal(&names)).unwrap();
            let keyring = crate::kept_key::MemoryKeyring::shared();
            keyring.store_key(account, "stale").unwrap();
            let c = open_keyring(&dirs, &keyring);
            assert_eq!(keyring.entry_for(account).as_deref(), Some(wins), "{names}");
            assert_eq!(
                c.key.as_ref().map(ManagementKey::current).as_deref(),
                Some(wins),
                "{names}"
            );
            let text = fs::read_to_string(dirs.settings()).unwrap();
            assert!(
                !text.contains("from-file") && !text.contains("keyring_removals"),
                "{text}"
            );
            fs::remove_dir_all(dir).unwrap();
        }
    }

    #[test]
    fn a_crash_after_a_second_rotation_keeps_its_key_over_the_first_rotations_file_key() {
        let k1 = crate::managed::random_key();
        let k2 = crate::managed::random_key();
        let k3 = crate::managed::random_key();
        let (base, _done, server) = one_rotation(Some(format!(r#"{{"value":"{k2}"}}"#)));
        let account = format!("local:{base}");
        let (dir, dirs) = keyring_dirs("rotated-twice");
        Settings {
            mode: Some(Mode::Local),
            url: Some(base.clone()),
            keyring: true,
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.store_key(&account, &k1).unwrap();
        let mut c = open_keyring(&dirs, &keyring);
        keyring.refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        let rotated = c.rotate_key().map(|r| r.kept);
        server.join().unwrap();
        assert!(
            matches!(rotated, Ok(Kept::Device(KeptIn::File(..)))),
            "{rotated:?}"
        );
        let saved = Settings::load(&dirs.settings()).unwrap();
        assert_eq!(saved.key.as_deref(), Some(k2.as_str()));
        let k1_digest: String = Sha256::digest(k1.as_bytes())
            .iter()
            .map(|b| format!("{b:02x}"))
            .collect();
        assert_eq!(
            saved.keyring_removals,
            [KeyringRemoval {
                account: account.clone(),
                sha256: Some(k1_digest),
            }]
        );
        assert!(!fs::read_to_string(dirs.settings()).unwrap().contains(&k1));

        keyring.refuse_with(None);
        keyring.store_key(&account, &k3).unwrap();
        drop(c);

        let c = open_keyring(&dirs, &keyring);
        assert_eq!(keyring.entry_for(&account), Some(k3.clone()));
        assert_eq!(c.key.as_ref().map(ManagementKey::current), Some(k3));
        let saved = Settings::load(&dirs.settings()).unwrap();
        assert!(saved.keyring && saved.key.is_none(), "{saved:?}");
        assert!(saved.keyring_removals.is_empty(), "{saved:?}");
        fs::remove_dir_all(dir).unwrap();
    }

    struct StuckEntry {
        kept: Arc<crate::kept_key::MemoryKeyring>,
        stuck: String,
        refusal: KeyringRefusal,
        erases: AtomicU64,
    }

    impl Keyring for StuckEntry {
        fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal> {
            self.kept.store_key(account, key)
        }

        fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal> {
            self.kept.load_key(account)
        }

        fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal> {
            self.erases.fetch_add(1, Ordering::SeqCst);
            if account == self.stuck {
                return Err(self.refusal.clone());
            }
            self.kept.erase_key(account)
        }
    }

    #[test]
    fn a_removal_that_keeps_failing_does_not_hold_back_the_others_unless_the_keyring_is_locked() {
        let stuck = "remote:https://a.example";
        let other = "remote:https://b.example";
        for (refusal, erases, left) in [
            (
                KeyringRefusal::Failed("access denied".into()),
                2,
                vec![stuck.to_owned()],
            ),
            (
                KeyringRefusal::Locked("the keyring's unlock prompt was closed".into()),
                1,
                vec![stuck.to_owned(), other.to_owned()],
            ),
        ] {
            let (dir, dirs) = keyring_dirs("stuck");
            Settings {
                keyring_removals: [stuck, other]
                    .map(|account| KeyringRemoval {
                        account: account.into(),
                        sha256: None,
                    })
                    .into(),
                ..Settings::default()
            }
            .save(&dirs.settings())
            .unwrap();
            let kept = crate::kept_key::MemoryKeyring::shared();
            kept.store_key(stuck, "stale").unwrap();
            kept.store_key(other, "stale").unwrap();
            let keyring = Arc::new(StuckEntry {
                kept: kept.clone(),
                stuck: stuck.into(),
                refusal: refusal.clone(),
                erases: AtomicU64::new(0),
            });
            let _c = Connection::open_with_keyring(
                dirs.clone(),
                None,
                true,
                None,
                background::runner(),
                keyring.clone(),
            );
            assert_eq!(keyring.erases.load(Ordering::SeqCst), erases, "{refusal:?}");
            assert_eq!(kept.accounts(), left, "{refusal:?}");
            assert_eq!(removals(&dirs), left, "{refusal:?}");
            fs::remove_dir_all(dir).unwrap();
        }
    }

    #[test]
    fn pending_removals_are_retried_at_start_and_dropped_once_gone() {
        let (dir, dirs) = keyring_dirs("retried");
        Settings {
            keyring_removals: ["remote:https://a.example", "remote:https://b.example"]
                .map(|account| KeyringRemoval {
                    account: account.into(),
                    sha256: None,
                })
                .into(),
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring
            .store_key("remote:https://a.example", "stale")
            .unwrap();
        keyring.refuse_erase_with(Some(KeyringRefusal::Locked("the keyring is locked".into())));
        let mut c = open_keyring(&dirs, &keyring);
        assert_eq!(removals(&dirs).len(), 2);
        assert!(c.take_notices().is_empty());
        drop(c);
        keyring.refuse_erase_with(None);
        let _c = open_keyring(&dirs, &keyring);
        assert!(keyring.accounts().is_empty());
        assert!(removals(&dirs).is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_pending_removal_never_erases_the_entry_the_connection_uses() {
        let account = "remote:https://in-use.example";
        let (dir, dirs) = keyring_dirs("in-use");
        Settings {
            mode: Some(Mode::Remote),
            url: Some("https://in-use.example".into()),
            keyring: true,
            keyring_removals: vec![KeyringRemoval {
                account: account.into(),
                sha256: Some(key_digest("older")),
            }],
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.store_key(account, "newer").unwrap();
        let mut c = open_keyring(&dirs, &keyring);
        c.settle_at_start();
        drop(c);
        assert_eq!(keyring.entry_for(account), Some("newer".into()));
        assert!(removals(&dirs).is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn signing_out_and_changing_the_core_remove_the_keyring_entry() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let other = accepting(&key);
        let account = format!("local:{base}");
        let (dir, dirs) = keyring_dirs("removed");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);

        c.enter_key(Some(local(&base)), &key, true).unwrap();
        c.change(local(&base)).unwrap();
        assert_eq!(keyring.entry_for(&account), Some(key.clone()));
        assert!(c.view().signed_in && c.view().remembered);
        c.sign_out().unwrap();
        assert!(keyring.accounts().is_empty());
        assert!(!Settings::load(&dirs.settings()).unwrap().keeps_key());
        assert!(!c.view().remembered);

        c.enter_key(Some(local(&base)), &key, true).unwrap();
        c.change(local(&other)).unwrap();
        assert!(keyring.accounts().is_empty(), "{:?}", keyring.accounts());

        c.enter_key(Some(local(&base)), &key, true).unwrap();
        c.enter_key(Some(local(&other)), &key, true).unwrap();
        assert_eq!(keyring.accounts(), [format!("local:{other}")]);

        c.enter_key(Some(local(&base)), &key, false).unwrap();
        assert!(keyring.accounts().is_empty(), "{:?}", keyring.accounts());
        assert!(c.take_notices().is_empty());

        c.enter_key(Some(local(&base)), &key, true).unwrap();
        let _ = c.change(Change {
            mode: Some(Mode::Managed),
            ..Change::default()
        });
        assert_eq!(c.mode(), Some(Mode::Managed));
        assert!(keyring.accounts().is_empty(), "{:?}", keyring.accounts());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_failed_keyring_sign_out_keeps_the_entry_and_says_so() {
        let key = crate::managed::random_key();
        let base = accepting(&key);
        let (dir, dirs) = keyring_dirs("sign-out");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);
        c.enter_key(Some(local(&base)), &key, true).unwrap();
        keyring.refuse_with(Some(KeyringRefusal::Locked(
            "the keyring's unlock prompt was closed".into(),
        )));
        assert_eq!(
            c.sign_out().unwrap_err(),
            "the kept key could not be removed from the keyring: the keyring's unlock prompt was closed"
        );
        assert!(c.view().remembered);
        assert!(Settings::load(&dirs.settings()).unwrap().keyring);
        keyring.refuse_with(None);
        c.sign_out().unwrap();
        assert!(keyring.accounts().is_empty());
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_rotation_replaces_the_keyring_entry() {
        let new = crate::managed::random_key();
        let (base, _done, server) = one_rotation(Some(format!(r#"{{"value":"{new}"}}"#)));
        let old = crate::managed::random_key();
        let account = format!("local:{base}");
        let (dir, dirs) = keyring_dirs("rotated");
        Settings {
            mode: Some(Mode::Local),
            url: Some(base.clone()),
            keyring: true,
            ..Settings::default()
        }
        .save(&dirs.settings())
        .unwrap();
        let keyring = crate::kept_key::MemoryKeyring::shared();
        keyring.store_key(&account, &old).unwrap();
        let mut c = open_keyring(&dirs, &keyring);
        let rotated = c.rotate_key().map(|r| r.kept);
        server.join().unwrap();
        assert_eq!(rotated, Ok(Kept::Device(KeptIn::Keyring)));
        assert_eq!(keyring.entry_for(&account), Some(new.clone()));
        let text = fs::read_to_string(dirs.settings()).unwrap();
        assert!(!text.contains(&new) && !text.contains(&old), "{text}");
        assert!(Settings::load(&dirs.settings()).unwrap().keyring);
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn a_rotation_with_no_keyring_keeps_the_new_key_in_the_file_and_says_so() {
        let new = crate::managed::random_key();
        let (base, _done, server) = one_rotation(Some(format!(r#"{{"value":"{new}"}}"#)));
        let old = crate::managed::random_key();
        let (dir, dirs, mut c) = kept_local(&base, &old);
        let rotated = c.rotate_key().map(|r| r.kept);
        server.join().unwrap();
        assert_eq!(
            rotated,
            Ok(Kept::Device(KeptIn::File(
                dirs.settings(),
                KeyringRefusal::Absent("this computer has no keyring the app can use".into())
            )))
        );
        assert_eq!(
            Settings::load(&dirs.settings()).unwrap().key.as_deref(),
            Some(new.as_str())
        );
        fs::remove_dir_all(dir).unwrap();
    }

    #[test]
    fn adopt_refuses_the_bundled_core_beside_the_app_only() {
        use crate::bundled_core::Place;
        use crate::bundled_manifest::{Entry, Manifest};
        let dir = std::env::temp_dir().join(format!(
            "pluxy-adopt-bundled-{}",
            crate::managed::random_key()
        ));
        fs::create_dir_all(&dir).unwrap();
        let program = dir.join(cores::PROGRAM);
        fs::copy(crate::managed::real_core(), &program).unwrap();
        let (sha256, size) = Store::inspect(&program).unwrap();
        let bundled = Bundled {
            manifest: Manifest {
                version: "1.2.3".into(),
                descriptor_sha256: "a".repeat(64),
                files: vec![Entry {
                    path: cores::PROGRAM.into(),
                    size,
                    sha256,
                    executable: true,
                }],
            },
            place: Place {
                program: program.clone(),
                bundled: dir.join("bundled"),
            },
            app_version: "0.1.0".into(),
        };
        let dirs = Dirs {
            config: dir.join("config"),
            core: dir.join("core"),
            cores: dir.join("cores"),
        };
        let mut c = Connection::open_with_bundled(dirs, None, false, Some(bundled));
        let e = c.refuse_bundled(&program).unwrap_err();
        assert!(
            e.contains("is the core that came with the app") && e.contains("core 1.2.3"),
            "{e}"
        );
        let other = dir.join("other").join(cores::PROGRAM);
        fs::create_dir_all(other.parent().unwrap()).unwrap();
        fs::copy(&program, &other).unwrap();
        {
            use std::io::Write;
            fs::OpenOptions::new()
                .append(true)
                .open(&other)
                .unwrap()
                .write_all(b"\0")
                .unwrap();
        }
        c.refuse_bundled(&other).unwrap();
        c.settings.core_path = Some(program.display().to_string());
        c.refuse_bundled(&program).unwrap();
        c.settings.core_path = None;
        c.bundled = None;
        c.refuse_bundled(&program).unwrap();
        let _ = fs::remove_dir_all(&dir);
    }

    fn seeing_home(
        accepted: Arc<Mutex<String>>,
        core_id: Arc<Mutex<String>>,
    ) -> (String, Arc<Mutex<Vec<Option<String>>>>) {
        status_pluxy_as(Arc::new(AtomicBool::new(true)), core_id, move |k| {
            let accepted = accepted.lock().unwrap();
            if accepted.as_str() == "!fail" {
                "fail"
            } else if k == accepted.as_str() {
                "ok"
            } else {
                "wrong"
            }
        })
    }

    fn seeing(key: &str) -> (String, Arc<Mutex<Vec<Option<String>>>>) {
        let accepted = key.to_owned();
        status_pluxy(Arc::new(AtomicBool::new(true)), move |k| {
            if k == accepted {
                "ok"
            } else {
                "wrong"
            }
        })
    }

    fn last_key(seen: &Mutex<Vec<Option<String>>>) -> Option<String> {
        seen.lock().unwrap().last().cloned().flatten()
    }

    type Typed = Result<Option<(String, bool)>, String>;

    fn typed(key: &str, keep: bool) -> impl FnOnce(String, bool) -> Typed {
        let key = key.to_owned();
        move |_, _| Ok(Some((key, keep)))
    }

    fn never_asked(_: String, _: bool) -> Typed {
        Err("the key was asked for again".into())
    }

    const HOME_ID: &str = "4f6d2c1a9b8e7d6c5b4a39281706f5e4";

    struct Linked {
        dir: PathBuf,
        dirs: Dirs,
        keyring: Arc<crate::kept_key::MemoryKeyring>,
        conn: Shared,
        held: Held,
        device: String,
        device_key: String,
        device_seen: Arc<Mutex<Vec<Option<String>>>>,
        home: String,
        home_key: String,
        home_seen: Arc<Mutex<Vec<Option<String>>>>,
        home_accepts: Arc<Mutex<String>>,
        home_answers_as: Arc<Mutex<String>>,
    }

    impl Linked {
        fn signed_in(name: &str, keep_device: bool) -> Linked {
            let device_key = crate::managed::random_key();
            let home_key = crate::managed::random_key();
            let (device, device_seen) = seeing(&device_key);
            let home_accepts = Arc::new(Mutex::new(home_key.clone()));
            let home_answers_as = Arc::new(Mutex::new(HOME_ID.to_owned()));
            let (home, home_seen) = seeing_home(home_accepts.clone(), home_answers_as.clone());
            let (dir, dirs) = keyring_dirs(name);
            let keyring = crate::kept_key::MemoryKeyring::shared();
            let conn = Shared::new(open_keyring(&dirs, &keyring));
            let held = Held::default();
            let (entry, _) = enter_key(
                &conn,
                &held,
                Some(local(&device)),
                KeyTarget::route,
                typed(&device_key, keep_device),
            );
            assert_eq!(entry, Entry::SignedIn);
            Linked {
                dir,
                dirs,
                keyring,
                conn,
                held,
                device,
                device_key,
                device_seen,
                home,
                home_key,
                home_seen,
                home_accepts,
                home_answers_as,
            }
        }

        fn show_home(&self, ask: impl FnOnce(String, bool) -> Typed) -> (Entry, View) {
            self.show_home_as(HOME_ID, ask)
        }

        fn show_home_as(&self, id: &str, ask: impl FnOnce(String, bool) -> Typed) -> (Entry, View) {
            let (entry, view, _) = show_home_planned(
                &self.conn,
                &self.held,
                (&self.home, id, "server"),
                KeyTarget::route,
                |_| {},
                ask,
            );
            (entry, view)
        }

        fn show_device(&self) -> View {
            let (shown, view, _) = self.conn.long_viewed(|c| c.show_device()).unwrap();
            shown.unwrap();
            view
        }

        fn sign_out(&self) -> View {
            let (out, view, _) = self.conn.long_viewed(|c| c.sign_out()).unwrap();
            out.unwrap();
            view
        }

        fn home_entry(&self) -> Option<String> {
            self.keyring.entry_for(&format!("home:{}", self.home))
        }

        fn device_entry(&self) -> Option<String> {
            self.keyring.entry_for(&format!("local:{}", self.device))
        }

        fn saved(&self) -> Settings {
            Settings::load(&self.dirs.settings()).unwrap()
        }

        fn answers_with(&self) -> (Option<String>, Option<String>) {
            let status = self
                .conn
                .grab()
                .caller()
                .call("GET", "/status", None)
                .status;
            assert_eq!(status, 200);
            (last_key(&self.device_seen), last_key(&self.home_seen))
        }
    }

    impl Drop for Linked {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.dir);
        }
    }

    #[test]
    fn the_home_is_shown_beside_the_device_and_each_key_is_asked_for_once() {
        let l = Linked::signed_in("home-both", true);
        let asked = std::cell::RefCell::new(Vec::new());
        let home_key = l.home_key.clone();
        let (entry, view) = l.show_home(|summary, _| {
            asked.borrow_mut().push(summary);
            Ok(Some((home_key, true)))
        });
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(view.target.as_deref(), Some(l.home.as_str()));
        assert_eq!(view.home.as_deref(), Some("server"));
        assert_eq!(view.mode, Some(Mode::Local));
        assert!(view.signed_in && view.remembered && view.core.is_none());
        let summary = asked.borrow().join("\n");
        assert!(
            summary.contains(&format!("Key for {}", l.home))
                && summary.contains(
                    "Shows your home, server, in this app. This device's pluxy keeps running."
                )
                && !summary.contains("Switches from"),
            "{summary}"
        );
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
        assert_eq!(l.device_entry(), Some(l.device_key.clone()));
        let text = fs::read_to_string(l.dirs.settings()).unwrap();
        assert!(
            !text.contains(&l.home_key) && !text.contains(&l.device_key),
            "{text}"
        );
        let saved = l.saved();
        assert_eq!(saved.mode, Some(Mode::Local));
        assert_eq!(saved.url.as_deref(), Some(l.device.as_str()));
        assert_eq!(
            saved.home,
            Some(HomeSettings {
                url: l.home.clone(),
                id: HOME_ID.into(),
                keyring: true,
                ..HomeSettings::default()
            })
        );
        let home_bearer = Some(format!("Bearer {}", l.home_key));
        let device_bearer = Some(format!("Bearer {}", l.device_key));
        assert_eq!(l.answers_with().1, home_bearer);

        let view = l.show_device();
        assert_eq!(view.target.as_deref(), Some(l.device.as_str()));
        assert!(view.signed_in && view.home.is_none());
        let before = l.home_seen.lock().unwrap().len();
        assert_eq!(l.answers_with().0, device_bearer);
        assert_eq!(l.home_seen.lock().unwrap().len(), before);

        let (entry, view) = l.show_home(never_asked);
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(view.target.as_deref(), Some(l.home.as_str()));
        assert_eq!(asked.borrow().len(), 1);

        *l.conn.grab() = open_keyring(&l.dirs, &l.keyring);
        assert_eq!(l.conn.read().target.as_deref(), Some(l.device.as_str()));
        assert_eq!(l.conn.read().home, None);
        let (entry, view) = l.show_home(never_asked);
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(view.home.as_deref(), Some("server"));
        assert_eq!(l.answers_with().1, home_bearer);

        assert_eq!(l.conn.grab().erase_kept_keys(), Ok(2));
        assert!(l.keyring.accounts().is_empty());
    }

    #[test]
    fn signing_out_of_the_home_removes_its_key_and_signing_out_of_the_device_removes_both() {
        let l = Linked::signed_in("home-out", true);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        let view = l.sign_out();
        assert_eq!(view.target.as_deref(), Some(l.device.as_str()));
        assert!(view.signed_in && view.home.is_none());
        assert_eq!(l.home_entry(), None);
        assert_eq!(l.device_entry(), Some(l.device_key.clone()));
        assert!(!l.saved().home.unwrap().keeps_key());
        assert!(matches!(l.show_home(never_asked).0, Entry::Failed(_)));
        assert_eq!(l.conn.read().target.as_deref(), Some(l.device.as_str()));

        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        let view = l.sign_out();
        assert!(!view.signed_in && view.home.is_none());
        assert!(
            l.keyring.accounts().is_empty(),
            "{:?}",
            l.keyring.accounts()
        );
        let saved = l.saved();
        assert!(!saved.keeps_key() && !saved.home.unwrap().keeps_key());
        assert!(l.conn.grab().home.is_none());
    }

    #[test]
    fn a_home_key_the_keyring_will_not_erase_at_sign_out_is_kept_for_removal() {
        let l = Linked::signed_in("home-erase", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        l.keyring
            .refuse_erase_with(Some(KeyringRefusal::Locked("the keyring is locked".into())));
        l.sign_out();
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
        assert_eq!(removals(&l.dirs), [format!("home:{}", l.home)]);
        assert_eq!(
            l.conn.grab().take_notices(),
            [format!("The app could not remove the management key it kept for {} from this computer's keyring (the keyring is locked). It tries again the next time it can use the keyring.", l.home)]
        );
        l.keyring.refuse_erase_with(None);
        assert_eq!(l.conn.grab().erase_kept_keys(), Ok(1));
        assert!(l.keyring.accounts().is_empty());
    }

    #[test]
    fn connecting_the_app_to_another_core_forgets_the_home_and_its_kept_key() {
        let forgotten = |l: &Linked, view: &View, other: &str| {
            assert_eq!(view.target.as_deref(), Some(other));
            assert!(view.home.is_none());
            assert_eq!(l.home_entry(), None);
            assert_eq!(l.device_entry(), None);
            assert_eq!(l.saved().home, None);
            assert!(l.conn.grab().home.is_none());
        };

        let l = Linked::signed_in("home-change", true);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        let (changed, view, _) = l.conn.long_viewed(|c| c.change(local(&l.device))).unwrap();
        changed.unwrap();
        assert_eq!(view.target.as_deref(), Some(l.device.as_str()));
        assert!(view.home.is_none());
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
        assert_eq!(l.show_home(never_asked).0, Entry::SignedIn);
        let other = accepting(&crate::managed::random_key());
        let (changed, view, _) = l.conn.long_viewed(|c| c.change(local(&other))).unwrap();
        changed.unwrap();
        forgotten(&l, &view, &other);

        let l = Linked::signed_in("home-enter", true);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        let other_key = crate::managed::random_key();
        let other = accepting(&other_key);
        let (entry, view) = enter_key(
            &l.conn,
            &l.held,
            Some(local(&other)),
            KeyTarget::route,
            typed(&other_key, true),
        );
        assert_eq!(entry, Entry::SignedIn);
        forgotten(&l, &view, &other);
    }

    #[test]
    fn with_no_keyring_the_home_key_stays_in_the_private_file() {
        let l = Linked::signed_in("home-file", false);
        l.keyring
            .refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        let (entry, view) = l.show_home(typed(&l.home_key, true));
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(view.key_file, Some(l.dirs.settings().display().to_string()));
        assert!(view.remembered);
        let saved = l.saved();
        assert_eq!(
            saved.home.as_ref().unwrap().key.as_deref(),
            Some(l.home_key.as_str())
        );
        assert!(!saved.home.unwrap().keyring && saved.key.is_none());
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mode = fs::metadata(l.dirs.settings())
                .unwrap()
                .permissions()
                .mode();
            assert_eq!(mode & 0o777, 0o600);
        }
        assert_eq!(
            l.conn.grab().take_notices(),
            [format!(
                "The app keeps your home's management key in {}, a file only you can read, because this computer has no keyring the app can use.",
                l.dirs.settings().display()
            )]
        );
        l.show_device();
        assert_eq!(l.show_home(never_asked).0, Entry::SignedIn);
        l.sign_out();
        let text = fs::read_to_string(l.dirs.settings()).unwrap();
        assert!(!text.contains(&l.home_key), "{text}");
    }

    #[test]
    fn a_home_key_the_keyring_refuses_or_the_home_refuses_changes_nothing() {
        let l = Linked::signed_in("home-refused", false);
        let before = l.conn.read();
        l.keyring.refuse_with(Some(KeyringRefusal::Locked(
            "the unlock prompt was closed".into(),
        )));
        let (entry, view) = l.show_home(typed(&l.home_key, true));
        let Entry::Failed(why) = entry else {
            panic!("{entry:?}")
        };
        assert!(
            why.starts_with(
                "The key was not kept: the unlock prompt was closed. Switch to your home again"
            ),
            "{why}"
        );
        assert_eq!(view, before);
        assert!(l.keyring.accounts().is_empty());
        assert_eq!(l.saved().home, None);

        l.keyring.refuse_with(None);
        let asked = std::cell::Cell::new(false);
        let (entry, view) = l.show_home(|_, _| {
            asked.set(true);
            Ok(Some(("not your home's key".to_owned(), true)))
        });
        assert!(
            asked.get(),
            "the refused attempt's key was used again without asking"
        );
        assert_eq!(entry, Entry::WrongKey(KEY_REFUSED.into()));
        assert_eq!(view, before);
        assert!(l.keyring.accounts().is_empty());
        assert_eq!(l.saved().home, None);
    }

    #[test]
    fn another_home_at_the_same_address_gets_no_key_kept_for_the_one_before() {
        let other = "0123456789abcdef0123456789abcdef";
        let l = Linked::signed_in("home-replaced", false);
        let sent_since = |l: &Linked, before: usize| {
            l.home_seen.lock().unwrap()[before..].contains(&Some(format!("Bearer {}", l.home_key)))
        };
        let asks_for_other = |l: &Linked| {
            *l.home_answers_as.lock().unwrap() = other.to_owned();
            let before = l.home_seen.lock().unwrap().len();
            let asked = std::cell::Cell::new(false);
            let (entry, view) = l.show_home_as(other, |_, _| {
                asked.set(true);
                Ok(None)
            });
            assert_eq!(entry, Entry::Cancelled);
            assert!(
                asked.get(),
                "the earlier home's key was used for another home"
            );
            assert!(view.home.is_none());
            assert_eq!(l.home_entry(), None);
            assert_eq!(l.saved().home, None);
            assert!(!sent_since(l, before), "the earlier home's key was sent");
            *l.home_answers_as.lock().unwrap() = HOME_ID.to_owned();
        };

        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        asks_for_other(&l);

        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        *l.conn.grab() = open_keyring(&l.dirs, &l.keyring);
        asks_for_other(&l);

        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        *l.home_answers_as.lock().unwrap() = other.to_owned();
        let before = l.home_seen.lock().unwrap().len();
        let (entry, view) = l.show_home(never_asked);
        assert_eq!(entry, Entry::Failed(ANOTHER_HOME.into()));
        assert!(view.home.is_none());
        assert!(
            !sent_since(&l, before),
            "the kept key went to another pluxy"
        );
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
        *l.conn.grab() = open_keyring(&l.dirs, &l.keyring);
        let (entry, _) = l.show_home(never_asked);
        assert_eq!(entry, Entry::Failed(ANOTHER_HOME.into()));
        assert!(
            !sent_since(&l, before),
            "the kept key went to another pluxy"
        );
        l.keyring.refuse_with(None);
        let (entry, _) = l.show_home_as(HOME_ID, never_asked);
        assert_eq!(entry, Entry::Failed(ANOTHER_HOME.into()));
    }

    #[test]
    #[cfg(unix)]
    fn a_device_sign_out_that_cannot_remove_the_homes_kept_key_fails_and_keeps_it() {
        use std::os::unix::fs::PermissionsExt;
        let l = Linked::signed_in("home-ro", false);
        l.keyring
            .refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let (out, view, _) = l.conn.long_viewed(|c| c.sign_out()).unwrap();
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        let why = out.unwrap_err();
        assert!(
            why.starts_with("your home's kept key could not be removed"),
            "{why}"
        );
        assert_eq!(l.saved().home.and_then(|h| h.key), Some(l.home_key.clone()));
        assert!(
            !view.signed_in,
            "the device went on using the key it signed out of"
        );
        l.sign_out();
        assert_eq!(l.saved().home.and_then(|h| h.key), None);
    }

    #[test]
    #[cfg(unix)]
    fn a_home_sign_out_that_can_neither_erase_nor_note_the_key_says_so() {
        use std::os::unix::fs::PermissionsExt;
        let l = Linked::signed_in("home-ro-locked", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.keyring
            .refuse_erase_with(Some(KeyringRefusal::Locked("the keyring is locked".into())));
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let (out, view, _) = l.conn.long_viewed(|c| c.sign_out()).unwrap();
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        let why = out.unwrap_err();
        assert!(
            why.starts_with("your home's kept key could not be removed"),
            "{why}"
        );
        assert!(
            view.home.is_none(),
            "your home view went on after its sign-out"
        );
        assert!(l.conn.grab().take_notices().is_empty());
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
        assert!(l.saved().home.unwrap().keyring);
        l.keyring.refuse_erase_with(None);
        l.sign_out();
        assert_eq!(l.home_entry(), None);
    }

    #[test]
    fn signing_out_of_the_home_when_the_keyring_will_not_erase_still_ends_it() {
        let l = Linked::signed_in("home-locked", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.keyring
            .refuse_erase_with(Some(KeyringRefusal::Locked("the keyring is locked".into())));
        let view = l.sign_out();
        assert_eq!(view.target.as_deref(), Some(l.device.as_str()));
        assert!(view.home.is_none() && view.signed_in);
        assert!(l.conn.grab().home.is_none());
        assert_eq!(removals(&l.dirs), [format!("home:{}", l.home)]);
        assert_eq!(l.conn.grab().take_notices().len(), 1);
        assert!(!l.saved().home.unwrap().keeps_key());
    }

    #[test]
    fn a_sign_out_made_for_the_home_or_device_shown_before_changes_nothing() {
        let l = Linked::signed_in("home-stale", true);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        let shown_home = l.conn.read();
        l.show_device();
        let device = l.conn.read();
        let (out, view, _) = l
            .conn
            .long_viewed(|c| c.sign_out_of(Some(&l.home)))
            .unwrap();
        out.unwrap();
        assert_eq!(view, device);
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
        assert_eq!(l.device_entry(), Some(l.device_key.clone()));
        assert_eq!(l.show_home(never_asked).1, shown_home);
        let (out, view, _) = l
            .conn
            .long_viewed(|c| c.sign_out_of(Some(&l.device)))
            .unwrap();
        out.unwrap();
        assert_eq!(view, shown_home);
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
    }

    #[test]
    fn a_key_typed_for_the_home_is_never_used_to_connect_the_app_there_or_to_another_home() {
        let other = "0123456789abcdef0123456789abcdef";
        let l = Linked::signed_in("home-held", false);
        let (entry, _) = l.show_home(|_, _| Ok(Some(("a-typo".to_owned(), false))));
        assert_eq!(entry, Entry::WrongKey(KEY_REFUSED.into()));
        assert!(!l.held.holds_for(&l.home));
        let answers_as = Arc::new(Mutex::new(HOME_ID.to_owned()));
        let (failing, _) =
            status_pluxy_as(Arc::new(AtomicBool::new(true)), answers_as.clone(), |_| {
                "fail"
            });
        let (entry, _, _) = show_home_planned(
            &l.conn,
            &l.held,
            (&failing, HOME_ID, "server"),
            KeyTarget::route,
            |_| {},
            typed("typed-for-the-home", false),
        );
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(l.held.holds_for(&failing));
        let asked = std::cell::Cell::new(0);
        let cancel = |_: String, _: bool| -> Typed {
            asked.set(asked.get() + 1);
            Ok(None)
        };
        *answers_as.lock().unwrap() = other.to_owned();
        let (entry, _, _) = show_home_planned(
            &l.conn,
            &l.held,
            (&failing, other, "server"),
            KeyTarget::route,
            |_| {},
            cancel,
        );
        assert_eq!(entry, Entry::Cancelled);
        assert_eq!(
            asked.get(),
            1,
            "the key typed for one home was used for another"
        );
        let (entry, _, _) = show_home_planned(
            &l.conn,
            &l.held,
            (&failing, HOME_ID, "server"),
            KeyTarget::route,
            |_| {},
            typed("typed-for-the-home", false),
        );
        assert_eq!(entry, Entry::Failed(ANOTHER_HOME.into()));
        *answers_as.lock().unwrap() = HOME_ID.to_owned();
        let (entry, _, _) = show_home_planned(
            &l.conn,
            &l.held,
            (&failing, HOME_ID, "server"),
            KeyTarget::route,
            |_| {},
            typed("typed-for-the-home", false),
        );
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(l.held.holds_for(&failing));
        let (entry, _) = enter_key(
            &l.conn,
            &l.held,
            Some(local(&failing)),
            KeyTarget::route,
            cancel,
        );
        assert_eq!(entry, Entry::Cancelled);
        assert_eq!(
            asked.get(),
            2,
            "the key typed for your home was used to connect the app"
        );
    }

    #[test]
    fn a_home_key_entry_overtaken_by_a_change_holds_no_key() {
        let l = Linked::signed_in("home-overtaken", false);
        let (entry, _) = l.show_home(|_, _| {
            l.conn.grab().revision += 1;
            Ok(Some((l.home_key.clone(), false)))
        });
        assert_eq!(entry, Entry::Failed(CHANGED.into()));
        assert!(
            !l.held.holds_for(&l.home),
            "a key typed before the change was held"
        );
    }

    #[test]
    fn a_call_made_for_one_home_is_not_sent_again_to_another_at_its_address() {
        let other = "0123456789abcdef0123456789abcdef";
        let l = Linked::signed_in("home-retry", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        let made_for_first = l.conn.grab().caller();
        l.show_device();
        let second_key = crate::managed::random_key();
        *l.home_answers_as.lock().unwrap() = other.to_owned();
        *l.home_accepts.lock().unwrap() = second_key.clone();
        assert_eq!(
            l.show_home_as(other, typed(&second_key, false)).0,
            Entry::SignedIn
        );
        let before = l.home_seen.lock().unwrap().len();
        let r = made_for_first.call_or_retry("PATCH", "/settings", None, || l.conn.grab().caller());
        assert_eq!(r.error.map(|e| e.code).as_deref(), Some("other_core"));
        assert!(
            l.home_seen.lock().unwrap()[before..]
                .iter()
                .all(Option::is_none),
            "a call made for the first home reached the second with a key"
        );
    }

    #[test]
    fn a_sign_out_while_a_home_key_entry_settles_leaves_no_key_held() {
        let l = Linked::signed_in("home-settling", false);
        let (entry, _) = l.show_home(|_, _| {
            l.held.drop_key();
            l.conn.grab().working = true;
            Ok(Some((l.home_key.clone(), false)))
        });
        l.conn.grab().working = false;
        assert_eq!(entry, Entry::Failed(BUSY.into()));
        assert!(!l.held.holds_for(&l.home), "the key outlived the sign-out");
        assert!(
            matches!(l.show_home(never_asked).0, Entry::Failed(why) if why == "the key was asked for again")
        );
    }

    #[test]
    fn a_remembered_home_key_the_home_now_refuses_is_asked_for_again() {
        let l = Linked::signed_in("home-revoked", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        let fresh = crate::managed::random_key();
        *l.home_accepts.lock().unwrap() = fresh.clone();
        let asked = std::cell::Cell::new(false);
        let (entry, view) = l.show_home(|_, _| {
            asked.set(true);
            Ok(Some((fresh.clone(), true)))
        });
        assert_eq!(entry, Entry::SignedIn);
        assert!(
            asked.get(),
            "the switch was reported done with a refused key"
        );
        assert_eq!(view.home.as_deref(), Some("server"));
        assert_eq!(l.home_entry(), Some(fresh.clone()));

        l.show_device();
        *l.home_accepts.lock().unwrap() = "!fail".into();
        let (entry, view) = l.show_home(never_asked);
        let Entry::Failed(why) = entry else {
            panic!("{entry:?}")
        };
        assert!(why.contains("500"), "{why}");
        assert!(view.home.is_none());
        assert_eq!(
            l.home_entry(),
            Some(fresh),
            "a passing failure removed the kept key"
        );
    }

    #[test]
    fn a_home_that_never_answers_ends_the_switch_within_seconds() {
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let base = format!("http://{}", listener.local_addr().unwrap());
        std::thread::spawn(move || {
            let mut open = Vec::new();
            for stream in listener.incoming().flatten() {
                open.push(stream);
            }
        });
        let (dir, conn) = unchosen();
        let held = Held::default();
        let started = Instant::now();
        let (entry, _, _) = show_home_planned(
            &conn,
            &held,
            (&base, HOME_ID, "server"),
            KeyTarget::route,
            |_| {},
            never_asked,
        );
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(
            started.elapsed() < HOME_WAIT * 3,
            "the switch waited {:?}",
            started.elapsed()
        );
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    #[cfg(unix)]
    fn a_refused_home_key_that_cannot_be_removed_is_not_sent_again() {
        use std::os::unix::fs::PermissionsExt;
        let l = Linked::signed_in("home-refused-ro", false);
        l.keyring
            .refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        *l.home_accepts.lock().unwrap() = crate::managed::random_key();
        let refused = Some(format!("Bearer {}", l.home_key));
        let before = l.home_seen.lock().unwrap().len();
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let (entry, _) = l.show_home(never_asked);
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        let Entry::Failed(why) = entry else {
            panic!("{entry:?}")
        };
        assert!(
            why.starts_with("your home's kept key could not be removed"),
            "{why}"
        );
        let asked = std::cell::Cell::new(false);
        let (entry, _) = l.show_home(|_, _| {
            asked.set(true);
            Ok(None)
        });
        assert_eq!(entry, Entry::Cancelled);
        assert!(asked.get());
        let sent = l.home_seen.lock().unwrap()[before..]
            .iter()
            .filter(|a| **a == refused)
            .count();
        assert_eq!(sent, 1, "the refused key was sent again");
        assert_eq!(
            l.saved().home.and_then(|h| h.key),
            Some(l.home_key.clone()),
            "the key the app could not remove is still on disk, so its record must stay"
        );
        l.sign_out();
        assert_eq!(
            l.saved().home.and_then(|h| h.key),
            None,
            "sign-out left your home's key"
        );
    }

    #[test]
    #[cfg(unix)]
    fn a_refused_home_key_that_could_not_be_erased_or_noted_is_removed_at_the_next_sign_out() {
        use std::os::unix::fs::PermissionsExt;
        let l = Linked::signed_in("home-refused-locked", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        *l.home_accepts.lock().unwrap() = crate::managed::random_key();
        let refused = Some(format!("Bearer {}", l.home_key));
        let before = l.home_seen.lock().unwrap().len();
        l.keyring
            .refuse_erase_with(Some(KeyringRefusal::Locked("the keyring is locked".into())));
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let (entry, _) = l.show_home(never_asked);
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        l.keyring.refuse_erase_with(None);
        let Entry::Failed(why) = entry else {
            panic!("{entry:?}")
        };
        assert!(
            why.starts_with("your home's kept key could not be removed"),
            "{why}"
        );
        assert_eq!(l.home_entry(), Some(l.home_key.clone()));
        let asked = std::cell::Cell::new(false);
        let (entry, _) = l.show_home(|_, _| {
            asked.set(true);
            Ok(None)
        });
        assert_eq!(entry, Entry::Cancelled);
        assert!(asked.get());
        let sent = l.home_seen.lock().unwrap()[before..]
            .iter()
            .filter(|a| **a == refused)
            .count();
        assert_eq!(sent, 1, "the refused key was sent again");
        l.sign_out();
        assert_eq!(
            l.home_entry(),
            None,
            "sign-out left your home's key in the keyring"
        );
        assert!(!l.saved().home.unwrap().keeps_key());
    }

    #[test]
    #[cfg(unix)]
    fn a_refused_home_key_left_on_disk_is_not_saved_again_or_sent_after_a_restart() {
        use std::os::unix::fs::PermissionsExt;
        let l = Linked::signed_in("home-refused-saved", false);
        l.keyring
            .refuse_with(Some(KeyringRefusal::Absent("no Secret Service".into())));
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        *l.home_accepts.lock().unwrap() = crate::managed::random_key();
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o500)).unwrap();
        let (entry, _) = l.show_home(never_asked);
        fs::set_permissions(&l.dirs.config, fs::Permissions::from_mode(0o700)).unwrap();
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        let (entry, _) = enter_key(
            &l.conn,
            &l.held,
            None,
            KeyTarget::route,
            typed(&l.device_key, true),
        );
        assert_eq!(entry, Entry::SignedIn);
        assert_eq!(
            l.saved().home.and_then(|h| h.key),
            None,
            "a later save wrote the refused key back"
        );

        let refused = Some(format!("Bearer {}", l.home_key));
        let before = l.home_seen.lock().unwrap().len();
        let reopened = Shared::new(open_keyring(&l.dirs, &l.keyring));
        let asked = std::cell::Cell::new(false);
        let (entry, _, _) = show_home_planned(
            &reopened,
            &Held::default(),
            (&l.home, HOME_ID, "server"),
            KeyTarget::route,
            |_| {},
            |_, _| -> Typed {
                asked.set(true);
                Ok(None)
            },
        );
        assert_eq!(entry, Entry::Cancelled);
        assert!(asked.get());
        let sent = l.home_seen.lock().unwrap()[before..]
            .iter()
            .filter(|a| **a == refused)
            .count();
        assert_eq!(sent, 0, "the reopened app sent the refused key");
    }

    #[test]
    fn a_key_held_for_a_retry_is_not_sent_after_the_home_refuses_the_same_kept_key() {
        let l = Linked::signed_in("home-held-refused", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        *l.home_accepts.lock().unwrap() = "!fail".into();
        let (entry, _) = enter_key(
            &l.conn,
            &l.held,
            None,
            KeyTarget::route,
            typed(&l.home_key, true),
        );
        assert!(matches!(entry, Entry::Failed(_)), "{entry:?}");
        assert!(l.held.holds_for(&l.home));
        l.show_device();
        *l.home_accepts.lock().unwrap() = crate::managed::random_key();
        let refused = Some(format!("Bearer {}", l.home_key));
        let before = l.home_seen.lock().unwrap().len();
        let asked = std::cell::Cell::new(false);
        let (entry, _) = l.show_home(|_, _| {
            asked.set(true);
            Ok(None)
        });
        assert_eq!(entry, Entry::Cancelled);
        assert!(asked.get(), "the held key was sent instead of asking");
        let sent = l.home_seen.lock().unwrap()[before..]
            .iter()
            .filter(|a| **a == refused)
            .count();
        assert_eq!(sent, 1, "the refused key was sent again");
    }

    #[test]
    fn the_recovery_plan_is_handed_over_before_the_home_key_is_asked_for() {
        let l = Linked::signed_in("home-recover-first", false);
        assert_eq!(l.show_home(typed(&l.home_key, true)).0, Entry::SignedIn);
        l.show_device();
        *l.home_accepts.lock().unwrap() = crate::managed::random_key();
        let order = std::cell::RefCell::new(Vec::new());
        let (entry, _, _) = show_home_planned(
            &l.conn,
            &l.held,
            (&l.home, HOME_ID, "server"),
            KeyTarget::route,
            |_| order.borrow_mut().push("recover"),
            |_, _| -> Typed {
                order.borrow_mut().push("ask");
                Ok(None)
            },
        );
        assert_eq!(entry, Entry::Cancelled);
        assert_eq!(*order.borrow(), ["recover", "ask"]);
    }

    #[test]
    fn a_rotation_while_the_home_is_shown_replaces_the_homes_kept_key() {
        let new = crate::managed::random_key();
        let (home, _done, server) =
            one_rotation_by(Some(HOME_ID), Some(format!(r#"{{"value":"{new}"}}"#)));
        let (dir, dirs) = keyring_dirs("home-rotate");
        let keyring = crate::kept_key::MemoryKeyring::shared();
        let mut c = open_keyring(&dirs, &keyring);
        let target = c.prepare_home_key(&home, HOME_ID, "server").unwrap();
        c.commit_key(
            target,
            ManagementKey::given("the-old-home-key".into()),
            true,
        )
        .unwrap();
        let rotation = c.rotate_key().unwrap();
        server.join().unwrap();
        assert_eq!(rotation.key, new);
        assert_eq!(rotation.kept, Kept::Device(KeptIn::Keyring));
        assert_eq!(
            keyring.entry_for(&format!("home:{home}")),
            Some(new.clone())
        );
        assert_eq!(c.home.as_ref().map(|h| h.key.current()), Some(new));
        assert_eq!(c.view().home.as_deref(), Some("server"));
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn the_key_window_masks_the_homes_name_while_names_are_hidden() {
        let l = Linked::signed_in("home-key-privacy", false);
        let (entry, view, _) = show_home_planned(
            &l.conn,
            &l.held,
            (&l.home, HOME_ID, "server"),
            KeyTarget::route_with_names_hidden,
            |_| {},
            |summary, _| -> Typed {
                assert!(summary.contains(&format!("Key for {}", l.home)));
                assert!(
                    summary.contains("Shows your home, s***r, in this app."),
                    "{summary}"
                );
                assert!(!summary.contains("server"));
                Ok(None)
            },
        );
        assert_eq!(entry, Entry::Cancelled);
        assert_eq!(view.target.as_deref(), Some(l.device.as_str()));
    }

    #[test]
    fn a_homes_name_cannot_add_lines_to_the_key_window() {
        let (dir, conn) = unchosen();
        let target = conn
            .grab()
            .prepare_home_key(
                "http://127.0.0.1:7589",
                HOME_ID,
                "server\nKey for https://elsewhere",
            )
            .unwrap();
        let summary = target.summary();
        assert_eq!(
            summary.lines().collect::<Vec<_>>(),
            [
                "Key for http://127.0.0.1:7589",
                "Shows your home, server\\u{a}Key for https://elsewhere, in this app. This device's pluxy keeps running.",
            ]
        );
        fs::remove_dir_all(dir).ok();
    }

    #[test]
    fn a_home_address_is_on_this_computer_or_another() {
        assert_eq!(
            home_origin("127.0.0.1:7589").unwrap(),
            (Mode::Local, "http://127.0.0.1:7589".into())
        );
        assert_eq!(
            home_origin("http://100.101.102.103:7589/").unwrap(),
            (Mode::Remote, "http://100.101.102.103:7589".into())
        );
        assert_eq!(
            home_origin("https://home.example").unwrap(),
            (Mode::Remote, "https://home.example".into())
        );
        assert!(home_origin("http://100.101.102.103:7589/panel/").is_err());
    }
}

pub(crate) fn shown_path(path: &str) -> String {
    path.chars()
        .map(|c| {
            if c.is_control() {
                c.escape_unicode().to_string()
            } else {
                c.to_string()
            }
        })
        .collect()
}

#[cfg(test)]
mod shown_path_tests {
    #[test]
    fn control_characters_cannot_add_dialog_lines() {
        assert_eq!(super::shown_path("/etc/ca.pem"), "/etc/ca.pem");
        assert_eq!(
            super::shown_path("/tmp/a\nKey for https://x"),
            "/tmp/a\\u{a}Key for https://x"
        );
    }
}

#[cfg(all(test, any(target_os = "linux", target_os = "macos", windows)))]
#[path = "background_tests.rs"]
mod background_tests;
