use crate::managed::write_private;
use semver::Version;
use serde::{Deserialize, Serialize};
use std::cmp::Ordering;
use std::collections::BTreeMap;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use url::Url;

pub const FORMAT: u64 = 1;
pub const MAX_FEED: u64 = 1 << 20;
pub const MAX_RELEASES: usize = 256;
pub const MAX_NOTES: usize = 64 << 10;
pub const MAX_URL: usize = 2048;
const MAX_VERSION: usize = 64;
pub const MAX_UPDATE: u64 = 1 << 30;
const MAX_SIGNATURE: usize = 4096;
const MAX_TARGET: usize = 64;
const MAX_SETTINGS: u64 = 64 << 10;
const MAX_CACHE: u64 = 2 * MAX_FEED;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Product {
    App,
    Core,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Channel {
    #[default]
    Stable,
    Preview,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Release {
    pub product: Product,
    pub version: String,
    pub channel: Channel,
    pub published: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub notes: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub notes_url: Option<String>,
    #[serde(default, skip_serializing_if = "BTreeMap::is_empty")]
    pub update: BTreeMap<String, UpdateArtifact>,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct UpdateArtifact {
    pub url: String,
    pub signature: String,
    pub size: u64,
}

#[derive(Clone, Serialize, Deserialize)]
struct RawFeed {
    format: u64,
    releases: Vec<Release>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Feed {
    releases: Vec<(Version, Release)>,
}

pub fn https_url(s: &str) -> Result<String, String> {
    if s.len() > MAX_URL {
        return Err(format!("the address is longer than {MAX_URL} characters"));
    }
    let u = Url::parse(s.trim()).map_err(|e| format!("not an address: {e}"))?;
    if u.scheme() != "https" {
        return Err("the address must start with https://".into());
    }
    if u.host_str().is_none_or(str::is_empty) {
        return Err("the address has no host".into());
    }
    if !u.username().is_empty() || u.password().is_some() {
        return Err("the address may not hold a user name or password".into());
    }
    let u = u.to_string();
    if u.len() > MAX_URL {
        return Err(format!("the address is longer than {MAX_URL} characters"));
    }
    Ok(u)
}

fn utc_time(s: &str) -> bool {
    let b = s.as_bytes();
    let digits =
        |r: std::ops::Range<usize>| b.get(r).is_some_and(|d| d.iter().all(u8::is_ascii_digit));
    if b.len() < 20 || b.len() > 35 || b[b.len() - 1] != b'Z' {
        return false;
    }
    let shape = digits(0..4)
        && b[4] == b'-'
        && digits(5..7)
        && b[7] == b'-'
        && digits(8..10)
        && b[10] == b'T'
        && digits(11..13)
        && b[13] == b':'
        && digits(14..16)
        && b[16] == b':'
        && digits(17..19);
    let rest = &b[19..b.len() - 1];
    let fraction = rest.is_empty()
        || (rest.len() >= 2 && rest[0] == b'.' && rest[1..].iter().all(u8::is_ascii_digit));
    if !shape || !fraction {
        return false;
    }
    let n = |r: std::ops::Range<usize>| s[r].parse::<u32>().unwrap_or(99);
    let (year, month) = (n(0..4), n(5..7));
    let leap = year % 4 == 0 && (year % 100 != 0 || year % 400 == 0);
    let days = match month {
        1 | 3 | 5 | 7 | 8 | 10 | 12 => 31,
        4 | 6 | 9 | 11 => 30,
        2 if leap => 29,
        2 => 28,
        _ => return false,
    };
    (1..=days).contains(&n(8..10)) && n(11..13) < 24 && n(14..16) < 60 && n(17..19) < 60
}

pub fn parse_feed(bytes: &[u8]) -> Result<Feed, String> {
    check_feed(network_feed(bytes)?)
}

fn network_feed(bytes: &[u8]) -> Result<RawFeed, String> {
    if bytes.len() as u64 > MAX_FEED {
        return Err("the feed is larger than 1 MiB".into());
    }
    serde_json::from_slice(bytes).map_err(|e| format!("the feed is not valid: {e}"))
}

fn check_feed(raw: RawFeed) -> Result<Feed, String> {
    if raw.format != FORMAT {
        return Err(format!(
            "the feed has format {}; this app reads format {FORMAT}",
            raw.format
        ));
    }
    if raw.releases.len() > MAX_RELEASES {
        return Err(format!("the feed lists more than {MAX_RELEASES} releases"));
    }
    let mut releases: Vec<(Version, Release)> = Vec::with_capacity(raw.releases.len());
    for mut r in raw.releases {
        let bad = |why: String| Err(format!("release {:?} {:?}: {why}", r.product, r.version));
        if r.version.len() > MAX_VERSION {
            return bad(format!(
                "the version is longer than {MAX_VERSION} characters"
            ));
        }
        let v = match Version::parse(&r.version) {
            Ok(v) => v,
            Err(e) => return bad(format!("not a semantic version: {e}")),
        };
        if r.channel == Channel::Stable && !v.pre.is_empty() {
            return bad("a stable release cannot have a pre-release version".into());
        }
        if !utc_time(&r.published) {
            return bad("published must be a UTC time such as 2026-11-01T12:00:00Z".into());
        }
        if r.notes.len() > MAX_NOTES {
            return bad("the notes are larger than 64 KiB".into());
        }
        if let Some(u) = &r.notes_url {
            match https_url(u) {
                Ok(u) => r.notes_url = Some(u),
                Err(e) => return bad(format!("notes_url: {e}")),
            }
        }
        if !r.update.is_empty() && r.product != Product::App {
            return bad("only an app release can have update artifacts".into());
        }
        for (target, a) in r.update.iter_mut() {
            if target.is_empty() || target.len() > MAX_TARGET {
                return bad(format!(
                    "update target names are 1 to {MAX_TARGET} characters"
                ));
            }
            match https_url(&a.url) {
                Ok(u) => a.url = u,
                Err(e) => return bad(format!("update {target}: url: {e}")),
            }
            let base64 = |c: char| c.is_ascii_alphanumeric() || c == '+' || c == '/' || c == '=';
            if a.signature.is_empty()
                || a.signature.len() > MAX_SIGNATURE
                || !a.signature.chars().all(base64)
            {
                return bad(format!(
                    "update {target}: the signature must be base64, at most {MAX_SIGNATURE} characters"
                ));
            }
            if a.size == 0 || a.size > MAX_UPDATE {
                return bad(format!("update {target}: the size must be 1 byte to 1 GiB"));
            }
        }
        if releases
            .iter()
            .any(|(w, o)| o.product == r.product && w.cmp_precedence(&v) == Ordering::Equal)
        {
            return bad("the feed lists this version twice".into());
        }
        releases.push((v, r));
    }
    Ok(Feed { releases })
}

impl Feed {
    pub fn latest(&self, product: Product, channel: Channel) -> Option<&Release> {
        self.releases
            .iter()
            .filter(|(_, r)| {
                r.product == product
                    && (channel == Channel::Preview || r.channel == Channel::Stable)
            })
            .max_by(|(a, _), (b, _)| a.cmp_precedence(b))
            .map(|(_, r)| r)
    }
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Settings {
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub source: Option<String>,
    #[serde(default)]
    pub channel: Channel,
}

#[derive(Serialize, Deserialize)]
struct CacheFile {
    source: String,
    checked_at: u64,
    feed: RawFeed,
}

struct Cached {
    source: String,
    checked_at: u64,
    feed: Feed,
}

pub type Roots = Option<Arc<Vec<ureq::tls::Certificate<'static>>>>;

fn root_certs(roots: &Roots) -> ureq::tls::RootCerts {
    match roots {
        Some(c) => ureq::tls::RootCerts::Specific(c.clone()),
        None => ureq::tls::RootCerts::PlatformVerifier,
    }
}

fn tls(roots: &Roots) -> ureq::tls::TlsConfig {
    ureq::tls::TlsConfig::builder()
        .root_certs(root_certs(roots))
        .build()
}

pub fn fetch(source: &str, roots: &Roots) -> Result<Vec<u8>, Problem> {
    let agent: ureq::Agent = ureq::Agent::config_builder()
        .proxy(ureq::Proxy::try_from_env())
        .http_status_as_error(false)
        .https_only(true)
        .max_redirects(0)
        .timeout_connect(Some(Duration::from_secs(10)))
        .timeout_global(Some(Duration::from_secs(30)))
        .user_agent("pluxy-app")
        .tls_config(tls(roots))
        .build()
        .into();
    let mut resp = agent.get(source).call().map_err(|e| Problem {
        offline: true,
        message: format!("Could not reach the release feed: {e}"),
    })?;
    let status = resp.status().as_u16();
    if status != 200 {
        return Err(Problem {
            offline: false,
            message: format!("The release feed answered {status}."),
        });
    }
    resp.body_mut()
        .with_config()
        .limit(MAX_FEED + 1)
        .read_to_vec()
        .map_err(body_problem)
}

pub const UPDATE_WAIT: Duration = Duration::from_secs(30);
pub const UPDATE_TOTAL: Duration = Duration::from_secs(60 * 60);

pub fn download(
    url: &str,
    roots: &Roots,
    size: u64,
    out: &mut impl std::io::Write,
    cancel: &std::sync::atomic::AtomicBool,
    progress: impl FnMut(u64),
) -> Result<(), String> {
    download_with(
        &update_agent(roots, true, UPDATE_WAIT, UPDATE_TOTAL),
        url,
        size,
        out,
        cancel,
        progress,
    )
}

fn update_agent(roots: &Roots, https_only: bool, wait: Duration, total: Duration) -> ureq::Agent {
    ureq::Agent::config_builder()
        .proxy(ureq::Proxy::try_from_env())
        .http_status_as_error(false)
        .https_only(https_only)
        .max_redirects(0)
        .timeout_connect(Some(Duration::from_secs(10)))
        .timeout_send_request(Some(wait))
        .timeout_recv_response(Some(wait))
        .timeout_per_read(Some(wait))
        .timeout_global(Some(total))
        .user_agent("pluxy-app")
        .tls_config(tls(roots))
        .build()
        .into()
}

fn past_deadline(e: &std::io::Error) -> bool {
    e.get_ref()
        .and_then(|inner| inner.downcast_ref::<ureq::Error>())
        .is_some_and(|inner| matches!(inner, ureq::Error::Timeout(ureq::Timeout::Global)))
}

fn download_with(
    agent: &ureq::Agent,
    url: &str,
    size: u64,
    out: &mut impl std::io::Write,
    cancel: &std::sync::atomic::AtomicBool,
    mut progress: impl FnMut(u64),
) -> Result<(), String> {
    use std::io::Read;
    use std::sync::atomic::Ordering as Atomic;
    let cancelled = || cancel.load(Atomic::SeqCst);
    let mut resp = agent.get(url).call().map_err(|e| {
        if cancelled() {
            "cancelled".to_string()
        } else {
            format!("Could not reach the update: {e}")
        }
    })?;
    let status = resp.status().as_u16();
    if status != 200 {
        return Err(format!("The update's address answered {status}."));
    }
    let announced = resp
        .headers()
        .get("content-length")
        .and_then(|v| v.to_str().ok())
        .and_then(|v| v.trim().parse::<u64>().ok());
    if let Some(n) = announced.filter(|n| *n != size) {
        return Err(format!(
            "The update has {n} bytes, not the {size} the feed says."
        ));
    }
    let mut reader = resp.body_mut().with_config().limit(size + 1).reader();
    let mut written = 0u64;
    let mut chunk = vec![0; 64 << 10];
    loop {
        if cancelled() {
            return Err("cancelled".into());
        }
        let n = match reader.read(&mut chunk) {
            Ok(n) => n,
            Err(_) if cancelled() => return Err("cancelled".into()),
            Err(_) if written >= size => {
                return Err(format!(
                    "The update is larger than the feed says ({size} bytes)."
                ))
            }
            Err(e) if past_deadline(&e) => {
                return Err(
                    "The update took too long to download and was stopped. Try again on a faster connection."
                        .into(),
                )
            }
            Err(e) => return Err(format!("Could not read the update: {e}")),
        };
        if n == 0 {
            break;
        }
        let next = written.saturating_add(n as u64);
        if next > size {
            return Err(format!(
                "The update is larger than the feed says ({size} bytes)."
            ));
        }
        out.write_all(&chunk[..n])
            .map_err(|e| format!("Could not write the update: {e}"))?;
        written = next;
        progress(written);
    }
    if written != size {
        return Err(format!(
            "The update has {written} bytes, not the {size} the feed says."
        ));
    }
    out.flush()
        .map_err(|e| format!("Could not write the update: {e}"))?;
    Ok(())
}

fn body_problem(e: ureq::Error) -> Problem {
    match e {
        ureq::Error::BodyExceedsLimit(_) => Problem {
            offline: false,
            message: "The release feed is larger than 1 MiB.".into(),
        },
        e => Problem {
            offline: true,
            message: format!("Could not read the release feed: {e}"),
        },
    }
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Problem {
    pub offline: bool,
    pub message: String,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct ProductView {
    pub installed: Option<String>,
    pub latest: Option<LatestView>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct LatestView {
    pub version: String,
    pub channel: Channel,
    pub published: String,
    pub has_notes: bool,
    pub has_notes_url: bool,
    pub newer: Option<bool>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct View {
    pub source: Option<String>,
    pub channel: Channel,
    pub app: ProductView,
    pub core: ProductView,
    pub checked_at: Option<u64>,
    pub problem: Option<Problem>,
    pub changing_source: bool,
}

pub struct SourceChange {
    pub action: String,
    pub source: Option<String>,
    pub revision: u64,
}

pub struct Releases {
    settings_path: PathBuf,
    cache_path: PathBuf,
    settings: Settings,
    broken: Option<String>,
    cached: Option<Cached>,
    problem: Option<Problem>,
    pub change: Option<SourceChange>,
    revision: u64,
    source_revision: u64,
    checks: u64,
}

pub struct Check {
    pub source: String,
    source_revision: u64,
    check: u64,
}

fn read_limited(path: &Path, limit: u64) -> std::io::Result<Vec<u8>> {
    use std::io::Read;
    let mut b = Vec::new();
    fs::File::open(path)?.take(limit + 1).read_to_end(&mut b)?;
    if b.len() as u64 > limit {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidData,
            format!("larger than {limit} bytes"),
        ));
    }
    Ok(b)
}

fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_secs())
}

impl Releases {
    pub fn open(settings_path: PathBuf, cache_path: PathBuf) -> Releases {
        let loaded = match read_limited(&settings_path, MAX_SETTINGS) {
            Ok(b) => serde_json::from_slice::<Settings>(&b)
                .map_err(|e| e.to_string())
                .and_then(|mut s| {
                    if let Some(src) = &s.source {
                        s.source = Some(https_url(src).map_err(|e| format!("source: {e}"))?);
                    }
                    Ok(s)
                }),
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(Settings::default()),
            Err(e) => Err(e.to_string()),
        };
        let (settings, broken) = match loaded {
            Ok(s) => (s, None),
            Err(e) => (
                Settings::default(),
                Some(format!("{}: {e}", settings_path.display())),
            ),
        };
        let mut r = Releases {
            settings_path,
            cache_path,
            settings,
            broken,
            cached: None,
            problem: None,
            change: None,
            revision: 0,
            source_revision: 0,
            checks: 0,
        };
        r.cached = r.load_cache();
        r
    }

    fn load_cache(&self) -> Option<Cached> {
        let source = self.settings.source.as_ref()?;
        let bytes = read_limited(&self.cache_path, MAX_CACHE).ok()?;
        let c: CacheFile = serde_json::from_slice(&bytes).ok()?;
        if &c.source != source {
            return None;
        }
        let feed = check_feed(c.feed).ok()?;
        Some(Cached {
            source: c.source,
            checked_at: c.checked_at,
            feed,
        })
    }

    pub fn settings(&self) -> &Settings {
        &self.settings
    }

    pub fn revision(&self) -> u64 {
        self.revision
    }

    fn save(&mut self, s: Settings) -> Result<(), String> {
        if let Some(b) = &self.broken {
            return Err(format!(
                "the release settings could not be read, so they are not changed: {b}"
            ));
        }
        if let Some(dir) = self.settings_path.parent() {
            fs::create_dir_all(dir).map_err(|e| e.to_string())?;
        }
        let text = serde_json::to_vec_pretty(&s).expect("settings are JSON");
        write_private(&self.settings_path, &text)
            .map_err(|e| format!("saving {}: {e}", self.settings_path.display()))?;
        self.settings = s;
        self.revision += 1;
        Ok(())
    }

    pub fn set_channel(&mut self, channel: Channel) -> Result<(), String> {
        let s = Settings {
            channel,
            ..self.settings.clone()
        };
        self.save(s)
    }

    pub fn check_source(&self, source: Option<&str>) -> Result<Option<String>, String> {
        if let Some(b) = &self.broken {
            return Err(format!("the release settings could not be read: {b}"));
        }
        if self.change.is_some() {
            return Err("a feed change is already waiting for confirmation".into());
        }
        let source = source.map(https_url).transpose()?;
        if source == self.settings.source {
            return Err("that is already the release feed".into());
        }
        Ok(source)
    }

    pub fn apply_source(&mut self, source: Option<String>, revision: u64) -> Result<(), String> {
        if revision != self.revision {
            return Err("the release settings changed while the feed change waited".into());
        }
        let s = Settings {
            source,
            ..self.settings.clone()
        };
        self.save(s)?;
        self.source_revision += 1;
        self.cached = None;
        self.problem = None;
        let _ = fs::remove_file(&self.cache_path);
        Ok(())
    }

    pub fn begin_check(&mut self) -> Option<Check> {
        let source = self.settings.source.clone()?;
        self.checks += 1;
        Some(Check {
            source,
            source_revision: self.source_revision,
            check: self.checks,
        })
    }

    pub fn checked(&mut self, check: &Check, read: Result<Vec<u8>, Problem>) {
        let source = check.source.as_str();
        if check.check != self.checks
            || check.source_revision != self.source_revision
            || self.settings.source.as_deref() != Some(source)
        {
            return;
        }
        let feed = read.and_then(|b| {
            network_feed(&b)
                .and_then(|raw| check_feed(raw.clone()).map(|feed| (raw, feed)))
                .map_err(|e| Problem {
                    offline: false,
                    message: format!("The release feed was refused: {e}"),
                })
        });
        match feed {
            Ok((raw, feed)) => {
                let checked_at = now();
                let file = CacheFile {
                    source: source.to_string(),
                    checked_at,
                    feed: raw,
                };
                if let Some(dir) = self.cache_path.parent() {
                    let _ = fs::create_dir_all(dir);
                }
                let saved = serde_json::to_vec(&file)
                    .map_err(|e| e.to_string())
                    .and_then(|b| write_private(&self.cache_path, &b).map_err(|e| e.to_string()));
                if let Err(e) = saved {
                    eprintln!("pluxy-app: could not keep the release feed: {e}");
                }
                self.cached = Some(Cached {
                    source: source.to_string(),
                    checked_at,
                    feed,
                });
                self.problem = None;
            }
            Err(p) => self.problem = Some(p),
        }
    }

    pub fn latest(&self, product: Product) -> Option<&Release> {
        let c = self.cached.as_ref()?;
        if Some(&c.source) != self.settings.source.as_ref() {
            return None;
        }
        c.feed.latest(product, self.settings.channel)
    }

    pub fn view(&self, app_version: &str, core_version: Option<String>) -> View {
        let product = |p: Product, installed: Option<String>| {
            let latest = self.latest(p).map(|r| LatestView {
                version: r.version.clone(),
                channel: r.channel,
                published: r.published.clone(),
                has_notes: !r.notes.trim().is_empty(),
                has_notes_url: r.notes_url.is_some(),
                newer: installed
                    .as_deref()
                    .and_then(|i| Version::parse(i.trim_start_matches('v')).ok())
                    .and_then(|i| {
                        Version::parse(&r.version)
                            .ok()
                            .map(|l| l.cmp_precedence(&i) == Ordering::Greater)
                    }),
            });
            ProductView { installed, latest }
        };
        View {
            source: self.settings.source.clone(),
            channel: self.settings.channel,
            app: product(Product::App, Some(app_version.to_string())),
            core: product(Product::Core, core_version),
            checked_at: self.cached.as_ref().map(|c| c.checked_at),
            problem: self.problem.clone().or_else(|| {
                self.broken.as_ref().map(|b| Problem {
                    offline: false,
                    message: format!(
                        "The release settings could not be read: {b}. Fix or delete that file, \
                         then restart the app; until then no feed is used and nothing is saved."
                    ),
                })
            }),
            changing_source: self.change.is_some(),
        }
    }
}

pub fn core_version(status: Option<&serde_json::Value>) -> Option<String> {
    let v = status?.get("version")?.as_str()?;
    (!v.is_empty() && v.len() <= MAX_VERSION && v.bytes().all(|b| b.is_ascii_graphic()))
        .then(|| v.to_string())
}

pub fn settings_path(config: &Path) -> PathBuf {
    config.join("release.json")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn feed(releases: serde_json::Value) -> Result<Feed, String> {
        parse_feed(
            &serde_json::to_vec(&serde_json::json!({"format": 1, "releases": releases})).unwrap(),
        )
    }

    fn rel(product: &str, version: &str, channel: &str) -> serde_json::Value {
        serde_json::json!({"product": product, "version": version, "channel": channel, "published": "2026-11-01T12:00:00Z"})
    }

    #[test]
    fn each_channel_offers_its_highest_version() {
        let f = feed(serde_json::json!([
            rel("app", "0.9.0", "stable"),
            rel("app", "0.10.0", "stable"),
            rel("app", "0.11.0-preview.2", "preview"),
            rel("app", "0.11.0-preview.10", "preview"),
            rel("core", "1.2.3", "stable"),
        ]))
        .unwrap();
        assert_eq!(
            f.latest(Product::App, Channel::Stable).unwrap().version,
            "0.10.0"
        );
        assert_eq!(
            f.latest(Product::App, Channel::Preview).unwrap().version,
            "0.11.0-preview.10"
        );
        assert_eq!(
            f.latest(Product::Core, Channel::Preview).unwrap().version,
            "1.2.3"
        );
        let only_preview = feed(serde_json::json!([rel("app", "1.0.0-rc.1", "preview")])).unwrap();
        assert!(only_preview.latest(Product::App, Channel::Stable).is_none());
    }

    fn serve(head: &'static str, body: &'static [u8], stall: Duration) -> String {
        use std::io::{Read, Write};
        let l = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = l.local_addr().unwrap();
        std::thread::spawn(move || {
            let (mut c, _) = l.accept().unwrap();
            let mut req = [0u8; 4096];
            let _ = c.read(&mut req);
            let _ = c.write_all(head.as_bytes());
            let _ = c.write_all(body);
            let _ = c.flush();
            std::thread::sleep(stall);
        });
        format!("http://{addr}/update")
    }

    fn get(
        url: &str,
        size: u64,
        wait: Duration,
        cancel: &std::sync::atomic::AtomicBool,
    ) -> Result<Vec<u8>, String> {
        get_within(url, size, wait, Duration::from_secs(60), cancel)
    }

    fn get_within(
        url: &str,
        size: u64,
        wait: Duration,
        total: Duration,
        cancel: &std::sync::atomic::AtomicBool,
    ) -> Result<Vec<u8>, String> {
        let mut out = Vec::new();
        download_with(
            &update_agent(&None, false, wait, total),
            url,
            size,
            &mut out,
            cancel,
            |_| {},
        )?;
        Ok(out)
    }

    #[test]
    fn an_update_download_streams_chunks_to_a_file() {
        use sha2::{Digest, Sha256};
        use std::io::{Read, Write};
        let payload: Vec<u8> = (0..(3 * (1 << 20) + 12345))
            .map(|i| (i % 251) as u8)
            .collect();
        let expected_sha = crate::artifact::hex(&Sha256::digest(&payload));
        let expected_len = payload.len() as u64;
        let l = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = l.local_addr().unwrap();
        let body = payload.clone();
        std::thread::spawn(move || {
            let (mut c, _) = l.accept().unwrap();
            let mut req = [0u8; 4096];
            let _ = c.read(&mut req);
            let head = format!("HTTP/1.1 200 OK\r\nContent-Length: {}\r\n\r\n", body.len());
            let _ = c.write_all(head.as_bytes());
            let _ = c.write_all(&body);
            let _ = c.flush();
        });
        let d = dir();
        let path = d.join("update.bin");
        let no = std::sync::atomic::AtomicBool::new(false);
        let mut seen = Vec::new();
        {
            let mut f = fs::File::create(&path).unwrap();
            download_with(
                &update_agent(
                    &None,
                    false,
                    Duration::from_secs(5),
                    Duration::from_secs(30),
                ),
                &format!("http://{addr}/update"),
                expected_len,
                &mut f,
                &no,
                |n| seen.push(n),
            )
            .unwrap();
        }
        assert!(seen.len() > 1, "expected multiple chunks, got {seen:?}");
        assert_eq!(seen.last().copied(), Some(expected_len));
        let mut f = fs::File::open(&path).unwrap();
        let mut h = Sha256::new();
        let mut buf = vec![0u8; 64 << 10];
        let mut total = 0u64;
        loop {
            let n = f.read(&mut buf).unwrap();
            if n == 0 {
                break;
            }
            total += n as u64;
            h.update(&buf[..n]);
        }
        assert_eq!(total, expected_len);
        assert_eq!(crate::artifact::hex(&h.finalize()), expected_sha);
        fs::remove_dir_all(d).unwrap();
    }

    fn trickle(bytes: usize, every: Duration) -> String {
        use std::io::{Read, Write};
        let l = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = l.local_addr().unwrap();
        std::thread::spawn(move || {
            let (mut c, _) = l.accept().unwrap();
            let mut req = [0u8; 4096];
            let _ = c.read(&mut req);
            let _ = c.write_all(
                format!("HTTP/1.1 200 OK\r\nContent-Length: {bytes}\r\n\r\n").as_bytes(),
            );
            for _ in 0..bytes {
                if c.write_all(b"x").and_then(|()| c.flush()).is_err() {
                    return;
                }
                std::thread::sleep(every);
            }
        });
        format!("http://{addr}/update")
    }

    #[test]
    fn a_download_that_keeps_trickling_ends_at_the_total_deadline() {
        use std::time::Instant;
        let no = std::sync::atomic::AtomicBool::new(false);
        let started = Instant::now();
        let e = get_within(
            &trickle(100, Duration::from_millis(100)),
            100,
            Duration::from_secs(5),
            Duration::from_secs(1),
            &no,
        )
        .unwrap_err();
        assert!(e.contains("took too long to download"), "{e}");
        assert!(
            started.elapsed() < Duration::from_secs(5),
            "waited {:?}",
            started.elapsed()
        );
    }

    #[test]
    fn an_update_download_takes_exactly_the_announced_bytes() {
        let no = std::sync::atomic::AtomicBool::new(false);
        let s = Duration::from_secs(1);
        let ok = serve(
            "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\n",
            b"hello",
            Duration::ZERO,
        );
        assert_eq!(get(&ok, 5, s, &no).unwrap(), b"hello");
        let other = serve(
            "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\n",
            b"hello",
            Duration::ZERO,
        );
        assert!(get(&other, 10, s, &no)
            .unwrap_err()
            .contains("5 bytes, not the 10"));
        let short = serve(
            "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n",
            b"hello",
            Duration::ZERO,
        );
        assert!(get(&short, 10, s, &no)
            .unwrap_err()
            .contains("5 bytes, not the 10"));
        let long = serve(
            "HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n",
            b"hello, world",
            Duration::ZERO,
        );
        assert!(get(&long, 5, s, &no)
            .unwrap_err()
            .contains("larger than the feed says"));
    }

    #[test]
    fn a_stalled_update_download_times_out_and_can_be_cancelled() {
        use std::sync::atomic::{AtomicBool, Ordering};
        use std::time::Instant;
        let head = "HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n";
        let no = AtomicBool::new(false);
        let started = Instant::now();
        let e = get(
            &serve(head, b"he", Duration::from_secs(10)),
            10,
            Duration::from_secs(1),
            &no,
        )
        .unwrap_err();
        assert!(
            started.elapsed() < Duration::from_secs(5),
            "waited {:?}",
            started.elapsed()
        );
        assert!(e.contains("Could not read the update"), "{e}");
        let cancel = std::sync::Arc::new(AtomicBool::new(false));
        let c = cancel.clone();
        std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(200));
            c.store(true, Ordering::SeqCst);
        });
        let started = Instant::now();
        let e = get(
            &serve(head, b"he", Duration::from_secs(10)),
            10,
            Duration::from_secs(1),
            &cancel,
        )
        .unwrap_err();
        assert_eq!(e, "cancelled");
        assert!(
            started.elapsed() < Duration::from_secs(5),
            "waited {:?}",
            started.elapsed()
        );
        let silent = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}/update", silent.local_addr().unwrap());
        let started = Instant::now();
        assert!(get(&url, 10, Duration::from_secs(1), &no)
            .unwrap_err()
            .contains("Could not reach"));
        assert!(
            started.elapsed() < Duration::from_secs(5),
            "waited {:?}",
            started.elapsed()
        );
        drop(silent);
    }

    #[test]
    fn an_app_release_keeps_its_update_artifacts() {
        let f = parse_feed(
            serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "0.2.0",
                "channel": "stable", "published": "2026-11-01T12:00:00Z",
                "update": {"linux-x86_64-appimage": {"url": "https://example.com/a b",
                    "signature": "c2ln", "size": 7, "later": true}}}]})
            .to_string()
            .as_bytes(),
        )
        .unwrap();
        let r = f.latest(Product::App, Channel::Stable).unwrap();
        assert_eq!(
            r.update["linux-x86_64-appimage"],
            UpdateArtifact {
                url: "https://example.com/a%20b".into(),
                signature: "c2ln".into(),
                size: 7
            }
        );
    }

    #[test]
    fn a_feed_with_any_bad_release_is_refused() {
        let cases = [
            (serde_json::json!({"format": 2, "releases": []}), "format 2"),
            (
                serde_json::json!({"format": 1, "releases": [rel("app", "v1.0.0", "stable")]}),
                "semantic version",
            ),
            (
                serde_json::json!({"format": 1, "releases": [rel("app", "1.0.0-rc.1", "stable")]}),
                "pre-release",
            ),
            (
                serde_json::json!({"format": 1, "releases": [rel("app", "1.0.0", "beta")]}),
                "not valid",
            ),
            (
                serde_json::json!({"format": 1, "releases": [rel("tool", "1.0.0", "stable")]}),
                "not valid",
            ),
            (
                serde_json::json!({"format": 1, "releases": [rel("app", "1.0.0", "stable"), rel("app", "1.0.0+b", "stable")]}),
                "twice",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "yesterday"}]}),
                "UTC time",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "notes_url": "http://example.com/"}]}),
                "https://",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "notes_url": "https://u:p@example.com/"}]}),
                "user name",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "notes": "x".repeat(MAX_NOTES + 1)}]}),
                "64 KiB",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "core", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "update": {"linux-x86_64-appimage": {"url": "https://example.com/a", "signature": "c2ln", "size": 1}}}]}),
                "only an app release",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "update": {"linux-x86_64-appimage": {"url": "http://example.com/a", "signature": "c2ln", "size": 1}}}]}),
                "https://",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "update": {"linux-x86_64-appimage": {"url": "https://example.com/a", "signature": "not base64!", "size": 1}}}]}),
                "base64",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "update": {"linux-x86_64-appimage": {"url": "https://example.com/a", "signature": "c2ln", "size": 0}}}]}),
                "1 byte to 1 GiB",
            ),
            (
                serde_json::json!({"format": 1, "releases": [{"product": "app", "version": "1.0.0", "channel": "stable", "published": "2026-11-01T12:00:00Z", "update": {"linux-x86_64-appimage": {"url": "https://example.com/a", "signature": "c2ln", "size": MAX_UPDATE + 1}}}]}),
                "1 byte to 1 GiB",
            ),
        ];
        for (json, why) in cases {
            let e = parse_feed(&serde_json::to_vec(&json).unwrap()).unwrap_err();
            assert!(e.contains(why), "{json}: {e}");
        }
        assert!(parse_feed(&vec![b' '; MAX_FEED as usize + 1])
            .unwrap_err()
            .contains("1 MiB"));
        let mut extra = rel("app", "1.0.0", "stable");
        extra["artifacts"] = serde_json::json!({"linux-x86_64": {}});
        assert!(feed(serde_json::json!([extra])).is_ok());
    }

    #[test]
    fn addresses_keep_the_length_limit_after_normalising() {
        let long = format!("https://example.com/{}", "é".repeat(1000));
        assert!(long.len() <= MAX_URL);
        assert!(https_url(&long).unwrap_err().contains("longer"));
        let ok = format!("https://example.com/{}", "é".repeat(300));
        let normal = https_url(&ok).unwrap();
        assert_eq!(https_url(&normal).unwrap(), normal);
    }

    #[test]
    fn only_https_addresses_reach_the_browser() {
        assert_eq!(
            https_url("https://example.com/notes").unwrap(),
            "https://example.com/notes"
        );
        for refused in [
            "http://example.com/",
            "file:///etc/passwd",
            "javascript:alert(1)",
            "ms-settings:defaultapps",
            "https://user:secret@example.com/",
            "notes.example.com",
        ] {
            assert!(https_url(refused).is_err(), "{refused}");
        }
    }

    #[test]
    fn feeds_and_updates_trust_the_system_certificates_unless_a_test_authority_is_set() {
        assert!(matches!(
            root_certs(&None),
            ureq::tls::RootCerts::PlatformVerifier
        ));
        let test = Some(Arc::new(Vec::new()));
        assert!(matches!(
            root_certs(&test),
            ureq::tls::RootCerts::Specific(_)
        ));
    }

    #[test]
    fn an_oversized_feed_is_not_called_offline() {
        let p = body_problem(ureq::Error::BodyExceedsLimit(MAX_FEED + 1));
        assert!(!p.offline, "{p:?}");
        assert!(p.message.contains("larger than 1 MiB"), "{p:?}");
        let cut = std::io::Error::new(std::io::ErrorKind::UnexpectedEof, "Peer disconnected");
        let p = body_problem(ureq::Error::Io(cut));
        assert!(p.offline, "{p:?}");
        assert!(
            p.message.starts_with("Could not read the release feed"),
            "{p:?}"
        );
    }

    #[test]
    fn utc_times() {
        for ok in [
            "2026-11-01T12:00:00Z",
            "2026-02-28T23:59:59.123Z",
            "2024-02-29T00:00:00Z",
            "2000-02-29T00:00:00Z",
            "2026-04-30T00:00:00Z",
        ] {
            assert!(utc_time(ok), "{ok}");
        }
        for bad in [
            "2026-02-29T00:00:00Z",
            "1900-02-29T00:00:00Z",
            "2026-04-31T00:00:00Z",
            "2026-02-31T00:00:00Z",
            "2026-12-31T23:59:60Z",
            "2026-11-01T12:00:00+01:00",
            "2026-13-01T12:00:00Z",
            "2026-11-01 12:00:00Z",
            "2026-11-01T12:00:00.Z",
            "",
        ] {
            assert!(!utc_time(bad), "{bad}");
        }
    }

    fn dir() -> PathBuf {
        let d = std::env::temp_dir().join(format!(
            "pluxy-release-test-{}",
            crate::managed::random_key()
        ));
        fs::create_dir_all(&d).unwrap();
        d
    }

    const FEED: &str = r#"{"format":1,"releases":[{"product":"app","version":"0.2.0","channel":"stable","published":"2026-11-01T12:00:00Z","notes":"Hi"},{"product":"app","version":"0.3.0-preview.1","channel":"preview","published":"2026-11-02T12:00:00Z"}]}"#;

    #[test]
    fn the_last_good_feed_survives_a_failed_check_and_a_restart() {
        let d = dir();
        let open = || {
            Releases::open(
                d.join("release.json"),
                d.join("cache").join("release-feed.json"),
            )
        };
        let mut r = open();
        assert_eq!(r.view("0.1.0", None).source, None);
        let src = r
            .check_source(Some("https://feed.example/feed.json"))
            .unwrap();
        r.apply_source(src.clone(), r.revision()).unwrap();
        let src = r.begin_check().unwrap();
        r.checked(&src, Ok(FEED.as_bytes().to_vec()));
        let v = r.view("0.1.0", Some("dev".into()));
        assert_eq!(v.app.latest.as_ref().unwrap().version, "0.2.0");
        assert_eq!(v.app.latest.as_ref().unwrap().newer, Some(true));
        assert_eq!(v.core.latest, None);
        assert_eq!(v.core.installed.as_deref(), Some("dev"));
        let at = v.checked_at.unwrap();
        let src = r.begin_check().unwrap();
        r.checked(
            &src,
            Err(Problem {
                offline: true,
                message: "offline".into(),
            }),
        );
        let v = r.view("0.1.0", None);
        assert_eq!(v.checked_at, Some(at));
        assert!(v.problem.unwrap().offline);
        assert_eq!(v.app.latest.unwrap().version, "0.2.0");
        let src = r.begin_check().unwrap();
        r.checked(&src, Ok(b"{\"format\":1,\"releases\":[{}]}".to_vec()));
        assert_eq!(r.view("0.1.0", None).app.latest.unwrap().version, "0.2.0");
        r.set_channel(Channel::Preview).unwrap();
        let r2 = open();
        let v = r2.view("0.3.0", None);
        assert_eq!(v.channel, Channel::Preview);
        assert_eq!(v.checked_at, Some(at));
        assert_eq!(v.app.latest.as_ref().unwrap().version, "0.3.0-preview.1");
        assert_eq!(v.app.latest.unwrap().newer, Some(false));
        let mut r3 = open();
        let other = r3
            .check_source(Some("https://other.example/f.json"))
            .unwrap();
        r3.apply_source(other, r3.revision()).unwrap();
        assert_eq!(r3.view("0.1.0", None).checked_at, None);
        assert_eq!(open().view("0.1.0", None).checked_at, None);
        fs::remove_dir_all(d).unwrap();
    }

    #[test]
    fn a_kept_feed_reloads_when_normalising_made_it_larger_than_a_network_feed() {
        let url = format!("https://example.com/{}", "é".repeat(338));
        let release = |i: usize, notes: &str| {
            serde_json::json!({"product": "app", "version": format!("1.0.{i}"), "channel": "stable",
                "published": "2026-11-01T12:00:00Z", "notes": notes, "notes_url": url})
        };
        let feed = |notes: &str| {
            serde_json::to_vec(&serde_json::json!({"format": 1,
                "releases": (0..MAX_RELEASES).map(|i| release(i, notes)).collect::<Vec<_>>()}))
            .unwrap()
        };
        let room = (MAX_FEED as usize - feed("").len()) / MAX_RELEASES - 8;
        let raw = feed(&"n".repeat(room));
        assert!(raw.len() as u64 <= MAX_FEED && raw.len() as u64 > MAX_FEED - 4096);
        let d = dir();
        let open = || Releases::open(d.join("release.json"), d.join("release-feed.json"));
        let mut r = open();
        let src = r
            .check_source(Some("https://feed.example/feed.json"))
            .unwrap();
        r.apply_source(src, r.revision()).unwrap();
        let check = r.begin_check().unwrap();
        r.checked(&check, Ok(raw));
        assert_eq!(r.view("0.1.0", None).problem, None);
        let cache = d.join("release-feed.json");
        let mut legacy: serde_json::Value =
            serde_json::from_slice(&fs::read(&cache).unwrap()).unwrap();
        let escaped = https_url(&url).unwrap();
        for release in legacy["feed"]["releases"].as_array_mut().unwrap() {
            release["notes_url"] = escaped.clone().into();
        }
        fs::write(&cache, serde_json::to_vec(&legacy).unwrap()).unwrap();
        let kept = fs::metadata(&cache).unwrap().len();
        assert!(kept > MAX_FEED && kept <= MAX_CACHE, "{kept}");
        let v = open().view("0.1.0", None);
        assert!(v.checked_at.is_some(), "the kept feed did not reload");
        assert_eq!(v.app.latest.unwrap().version, "1.0.255");
        fs::remove_dir_all(d).unwrap();
    }

    #[test]
    fn a_feed_with_many_escaped_update_urls_survives_a_restart() {
        let url = format!("https://example.com/{}", "é".repeat(338));
        let artifact = serde_json::json!({"url": url, "signature": "c2ln", "size": 7});
        let releases = (0..MAX_RELEASES)
            .map(|i| {
                let mut r = rel("app", &format!("1.0.{i}"), "stable");
                r["update"] = serde_json::json!({
                    "linux-x86_64-appimage": artifact, "windows-x86_64": artifact,
                    "darwin-x86_64": artifact, "darwin-aarch64": artifact,
                });
                r
            })
            .collect::<Vec<_>>();
        let raw =
            serde_json::to_vec(&serde_json::json!({"format": 1, "releases": releases})).unwrap();
        assert!(raw.len() as u64 <= MAX_FEED);
        let d = dir();
        let cache = d.join("release-feed.json");
        let open = || Releases::open(d.join("release.json"), cache.clone());
        let mut r = open();
        let src = r
            .check_source(Some("https://feed.example/feed.json"))
            .unwrap();
        r.apply_source(src, r.revision()).unwrap();
        let check = r.begin_check().unwrap();
        r.checked(&check, Ok(raw));
        let latest = r.latest(Product::App).unwrap();
        assert_eq!(
            latest.update["linux-x86_64-appimage"].url,
            https_url(&url).unwrap()
        );
        let kept = fs::metadata(&cache).unwrap().len();
        assert!(kept <= MAX_CACHE, "{kept}");
        assert_eq!(open().latest(Product::App), Some(latest));
        fs::remove_dir_all(d).unwrap();
    }

    #[test]
    fn only_the_latest_check_of_the_current_feed_counts() {
        let d = dir();
        let mut r = Releases::open(d.join("release.json"), d.join("release-feed.json"));
        let a = r.check_source(Some("https://a.example/feed.json")).unwrap();
        r.apply_source(a.clone(), r.revision()).unwrap();
        let earlier = r.begin_check().unwrap();
        let later = r.begin_check().unwrap();
        r.checked(&later, Ok(FEED.as_bytes().to_vec()));
        let offline = || {
            Err(Problem {
                offline: true,
                message: "offline".into(),
            })
        };
        r.checked(&earlier, offline());
        let v = r.view("0.1.0", None);
        assert_eq!(v.problem, None);
        assert_eq!(v.app.latest.unwrap().version, "0.2.0");
        let stale = r.begin_check().unwrap();
        let b = r.check_source(Some("https://b.example/feed.json")).unwrap();
        r.apply_source(b, r.revision()).unwrap();
        r.apply_source(a, r.revision()).unwrap();
        r.checked(&stale, Ok(FEED.as_bytes().to_vec()));
        let v = r.view("0.1.0", None);
        assert_eq!(v.checked_at, None);
        assert_eq!(v.app.latest, None);
        let now = r.begin_check().unwrap();
        r.checked(&now, Ok(FEED.as_bytes().to_vec()));
        assert_eq!(r.view("0.1.0", None).app.latest.unwrap().version, "0.2.0");
        fs::remove_dir_all(d).unwrap();
    }

    #[test]
    fn feed_changes_are_checked() {
        let d = dir();
        let mut r = Releases::open(d.join("release.json"), d.join("release-feed.json"));
        assert!(r.check_source(Some("http://feed.example/")).is_err());
        assert!(r.check_source(None).unwrap_err().contains("already"));
        let s = r.check_source(Some("https://feed.example/")).unwrap();
        let rev = r.revision();
        r.set_channel(Channel::Preview).unwrap();
        assert!(r.apply_source(s, rev).unwrap_err().contains("changed"));
        fs::write(d.join("release.json"), b"{broken").unwrap();
        let mut b = Releases::open(d.join("release.json"), d.join("release-feed.json"));
        assert!(b.set_channel(Channel::Stable).is_err());
        assert_eq!(fs::read(d.join("release.json")).unwrap(), b"{broken");
        assert!(b.view("0.1.0", None).problem.is_some());
        fs::remove_dir_all(d).unwrap();
    }

    #[test]
    fn settings_that_cannot_be_used_are_kept_and_shown() {
        let d = dir();
        let path = d.join("release.json");
        let padded = format!(
            "{{\"channel\": \"stable\"{}}}",
            " ".repeat(MAX_SETTINGS as usize)
        );
        for (bytes, why) in [
            (padded.into_bytes(), "larger than"),
            (
                br#"{"source": "http://feed.example/feed.json"}"#.to_vec(),
                "https://",
            ),
            (
                br#"{"source": "https://u:p@feed.example/"}"#.to_vec(),
                "user name",
            ),
        ] {
            fs::write(&path, &bytes).unwrap();
            let mut r = Releases::open(path.clone(), d.join("release-feed.json"));
            assert_eq!(r.settings().source, None);
            assert!(r.set_channel(Channel::Preview).is_err());
            assert_eq!(fs::read(&path).unwrap(), bytes);
            let p = r.view("0.1.0", None).problem.unwrap();
            assert!(p.message.contains(why), "{}", p.message);
            assert!(p.message.contains("Fix or delete"), "{}", p.message);
        }
        fs::write(&path, br#"{"source": "https://feed.example/feed.json"}"#).unwrap();
        let cache = d.join("release-feed.json");
        fs::write(&cache, vec![b' '; MAX_CACHE as usize + 1]).unwrap();
        let r = Releases::open(path.clone(), cache);
        assert_eq!(
            r.settings().source.as_deref(),
            Some("https://feed.example/feed.json")
        );
        assert_eq!(r.view("0.1.0", None).checked_at, None);
        fs::remove_dir_all(d).unwrap();
    }

    #[test]
    fn core_version_is_short_printable_text() {
        assert_eq!(
            core_version(Some(&serde_json::json!({"version": "1.2.3"}))).as_deref(),
            Some("1.2.3")
        );
        assert_eq!(
            core_version(Some(&serde_json::json!({"version": "<b>\n"}))),
            None
        );
        assert_eq!(core_version(Some(&serde_json::json!({"version": 3}))), None);
        assert_eq!(core_version(None), None);
    }
}
