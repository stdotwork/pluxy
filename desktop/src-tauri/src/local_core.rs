use serde_json::Value;
use std::net::IpAddr;
use std::path::{Path, PathBuf};
use url::Url;

const MAX_CONFIG: u64 = 16 << 20;

pub fn home_config(os: &str, getenv: impl Fn(&str) -> Option<String>) -> Option<PathBuf> {
    let absolute = |name: &str| getenv(name).map(PathBuf::from).filter(|p| p.is_absolute());
    let home = match getenv("PLUXY_HOME").filter(|d| !d.is_empty()) {
        Some(d) => Some(PathBuf::from(d)).filter(|p| p.is_absolute())?,
        None => {
            let data = match os {
                "windows" => absolute("LOCALAPPDATA")?,
                "macos" | "ios" => absolute("HOME")?
                    .join("Library")
                    .join("Application Support"),
                _ => absolute("XDG_DATA_HOME")
                    .or_else(|| absolute("HOME").map(|h| h.join(".local").join("share")))?,
            };
            data.join("pluxy")
        }
    };
    Some(home.join("config.json"))
}

pub fn serves(config: &Path, base: &str) -> bool {
    let Ok(base) = Url::parse(base) else {
        return false;
    };
    if !crate::conn::is_loopback(&base) {
        return false;
    }
    let Some(text) = std::fs::File::open(config).ok().and_then(|f| {
        use std::io::Read;
        let mut text = Vec::new();
        f.take(MAX_CONFIG).read_to_end(&mut text).ok()?;
        Some(text)
    }) else {
        return false;
    };
    let Ok(cfg) = serde_json::from_slice::<Value>(&text) else {
        return false;
    };
    let tls = cfg
        .pointer("/tls/enable")
        .and_then(Value::as_bool)
        .unwrap_or(false);
    let scheme = if tls { "https" } else { "http" };
    let Some((host, port)) = cfg
        .get("listen")
        .and_then(Value::as_str)
        .and_then(|l| l.rsplit_once(':'))
    else {
        return false;
    };
    let host = host
        .strip_prefix('[')
        .and_then(|h| h.strip_suffix(']'))
        .unwrap_or(host);
    let on_this_computer = host.is_empty()
        || host.eq_ignore_ascii_case("localhost")
        || host
            .parse::<IpAddr>()
            .is_ok_and(|ip| ip.is_loopback() || ip.is_unspecified());
    on_this_computer
        && base.scheme() == scheme
        && port.parse::<u16>().ok().filter(|p| *p != 0) == base.port_or_known_default()
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::HashMap;

    fn env(pairs: &[(&str, &str)]) -> impl Fn(&str) -> Option<String> {
        let map: HashMap<String, String> = pairs
            .iter()
            .map(|(k, v)| (k.to_string(), v.to_string()))
            .collect();
        move |k| map.get(k).cloned()
    }

    #[cfg(unix)]
    type Env<'a> = &'a [(&'a str, &'a str)];

    #[cfg(unix)]
    #[test]
    fn pluxy_home_is_found_where_the_pluxy_command_looks() {
        let cases: &[(&str, Env, Option<&str>)] = &[
            (
                "linux",
                &[("HOME", "/home/a")],
                Some("/home/a/.local/share/pluxy/config.json"),
            ),
            (
                "linux",
                &[("HOME", "/home/a"), ("XDG_DATA_HOME", "/data")],
                Some("/data/pluxy/config.json"),
            ),
            (
                "linux",
                &[("HOME", "/home/a"), ("XDG_DATA_HOME", "data")],
                Some("/home/a/.local/share/pluxy/config.json"),
            ),
            (
                "linux",
                &[("HOME", "/home/a"), ("PLUXY_HOME", "/srv/pluxy")],
                Some("/srv/pluxy/config.json"),
            ),
            (
                "linux",
                &[("HOME", "/home/a"), ("PLUXY_HOME", "relative")],
                None,
            ),
            ("linux", &[], None),
            (
                "macos",
                &[("HOME", "/Users/a")],
                Some("/Users/a/Library/Application Support/pluxy/config.json"),
            ),
            ("windows", &[("HOME", "/home/a")], None),
        ];
        for (os, pairs, want) in cases {
            assert_eq!(
                home_config(os, env(pairs)),
                want.map(PathBuf::from),
                "{os} {pairs:?}"
            );
        }
    }

    #[cfg(windows)]
    #[test]
    fn pluxy_home_on_windows_is_in_local_app_data() {
        assert_eq!(
            home_config(
                "windows",
                env(&[("LOCALAPPDATA", r"C:\Users\a\AppData\Local")])
            ),
            Some(PathBuf::from(r"C:\Users\a\AppData\Local\pluxy\config.json"))
        );
    }

    #[test]
    fn a_config_serves_the_loopback_address_of_its_listen_port_and_scheme() {
        let dir = crate::test_dir::TestDir::new("local-core-serves");
        let config = dir.join("config.json");
        let cases: &[(&str, &str, bool)] = &[
            (
                r#"{"listen":"127.0.0.1:7589"}"#,
                "http://127.0.0.1:7589",
                true,
            ),
            (
                r#"{"listen":"127.0.0.1:7589"}"#,
                "http://localhost:7589",
                true,
            ),
            (
                r#"{"listen":"0.0.0.0:7589"}"#,
                "http://127.0.0.1:7589",
                true,
            ),
            (r#"{"listen":":7589"}"#, "http://127.0.0.1:7589", true),
            (r#"{"listen":"[::1]:7589"}"#, "http://[::1]:7589", true),
            (
                r#"{"listen":"localhost:7589"}"#,
                "http://127.0.0.1:7589",
                true,
            ),
            (
                r#"{"listen":"127.0.0.1:7589","tls":{"enable":true}}"#,
                "https://127.0.0.1:7589",
                true,
            ),
            (
                r#"{"listen":"127.0.0.1:7589","tls":{"enable":true}}"#,
                "http://127.0.0.1:7589",
                false,
            ),
            (
                r#"{"listen":"127.0.0.1:7589"}"#,
                "https://127.0.0.1:7589",
                false,
            ),
            (
                r#"{"listen":"127.0.0.1:7589"}"#,
                "http://127.0.0.1:7590",
                false,
            ),
            (r#"{"listen":"127.0.0.1:80"}"#, "http://127.0.0.1", true),
            (
                r#"{"listen":"127.0.0.1:07589"}"#,
                "http://127.0.0.1:7589",
                true,
            ),
            (r#"{"listen":"127.0.0.1:0"}"#, "http://127.0.0.1:0", false),
            (
                r#"{"listen":"192.168.1.5:7589"}"#,
                "http://127.0.0.1:7589",
                false,
            ),
            (
                r#"{"listen":"127.0.0.1:7589"}"#,
                "http://192.168.1.5:7589",
                false,
            ),
            (r#"{"listen":7589}"#, "http://127.0.0.1:7589", false),
            ("not json", "http://127.0.0.1:7589", false),
        ];
        for (text, base, want) in cases {
            std::fs::write(&config, text).unwrap();
            assert_eq!(serves(&config, base), *want, "{text} at {base}");
        }
        assert!(!serves(&dir.join("missing.json"), "http://127.0.0.1:7589"));
    }
}
