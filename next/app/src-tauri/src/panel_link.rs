use std::net::IpAddr;

pub(crate) const CODES_PATH: &str = "/panel/codes";

pub(crate) fn sign_in_url(base: &str, code: &str) -> Result<String, String> {
    if !(16..=64).contains(&code.len()) || !code.bytes().all(|b| b.is_ascii_alphanumeric()) {
        return Err("pluxy gave a sign-in code the panel cannot take".into());
    }
    let base = base.trim_end_matches('/');
    let authority = base
        .strip_prefix("http://")
        .or_else(|| base.strip_prefix("https://"))
        .filter(|a| !a.is_empty() && !a.contains(['/', '?', '#', '@']))
        .ok_or("pluxy's address is not one the panel can be opened at")?;
    if !loopback(authority) {
        return Err(
            "the panel signs in by itself only at an address on this computer, such as 127.0.0.1"
                .into(),
        );
    }
    Ok(format!("{base}/panel/#sign-in={code}"))
}

fn loopback(authority: &str) -> bool {
    let host = match authority.strip_prefix('[') {
        Some(rest) => match rest.split_once(']') {
            Some((host, port)) if port.is_empty() || port.starts_with(':') => host,
            _ => return false,
        },
        None => authority.split(':').next().unwrap_or_default(),
    };
    host.eq_ignore_ascii_case("localhost") || host.parse::<IpAddr>().is_ok_and(|a| a.is_loopback())
}

#[cfg(test)]
mod tests {
    use super::*;

    const CODE: &str = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";

    #[test]
    fn the_link_carries_the_code_in_the_fragment_of_the_cores_own_panel() {
        assert_eq!(
            sign_in_url("http://127.0.0.1:7589", CODE).unwrap(),
            format!("http://127.0.0.1:7589/panel/#sign-in={CODE}")
        );
        assert_eq!(
            sign_in_url("http://[::1]:7589/", CODE).unwrap(),
            format!("http://[::1]:7589/panel/#sign-in={CODE}")
        );
        assert_eq!(
            sign_in_url("http://localhost:7589", CODE).unwrap(),
            format!("http://localhost:7589/panel/#sign-in={CODE}")
        );
    }

    #[test]
    fn an_address_off_this_computer_gets_no_link() {
        for base in [
            "http://192.168.1.20:7589",
            "http://box.example:7589",
            "http://127.0.0.1.example:7589",
            "http://[::1].example:7589",
            "http://user@127.0.0.1:7589",
            "ftp://127.0.0.1:7589",
            "127.0.0.1:7589",
            "http://",
        ] {
            assert!(sign_in_url(base, CODE).is_err(), "{base}");
        }
    }

    #[test]
    fn a_code_that_could_change_the_link_is_refused() {
        for code in [
            "",
            "short",
            "ABCDEFGHIJKLMNOP&x=1",
            "ABCDEFGHIJKLMNOP/../",
            &"A".repeat(65),
        ] {
            assert!(
                sign_in_url("http://127.0.0.1:7589", code).is_err(),
                "{code}"
            );
        }
    }
}
