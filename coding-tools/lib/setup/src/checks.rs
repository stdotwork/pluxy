use pluxy_program::Error;

const URL_MAX: usize = 2048;

const KEY_MAX: usize = 4096;

fn has_http_host(base: &str) -> bool {
    let Some((scheme, rest)) = base.split_once("://") else {
        return false;
    };
    let authority = rest.split(['/', '?', '#', '\\']).next().unwrap_or_default();
    let host = authority.rsplit('@').next().unwrap_or_default();
    (scheme.eq_ignore_ascii_case("http") || scheme.eq_ignore_ascii_case("https"))
        && !host.is_empty()
        && !host.starts_with(':')
}

fn plain(text: &str) -> bool {
    !text.chars().any(|c| c.is_whitespace() || c.is_control())
}

pub fn check_base_url(base: &str) -> Result<(), Error> {
    check_base_url_with(base, |_| true)
}

pub fn check_base_url_with(base: &str, also: impl Fn(&str) -> bool) -> Result<(), Error> {
    if base.len() <= URL_MAX && has_http_host(base) && plain(base) && also(base) {
        Ok(())
    } else {
        Err(Error::invalid_request(
            "base_url is the core's http:// or https:// address",
        ))
    }
}

pub fn check_key(key: &str) -> Result<(), Error> {
    check_key_with(key, |_| true)
}

pub fn check_key_with(key: &str, also: impl Fn(&str) -> bool) -> Result<(), Error> {
    if !key.is_empty() && key.len() <= KEY_MAX && plain(key) && also(key) {
        Ok(())
    } else {
        Err(Error::invalid_request(
            "the key is empty or not a usable key",
        ))
    }
}
