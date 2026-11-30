use std::fmt;
use zeroize::{ZeroizeOnDrop, Zeroizing};

const MASK: &str = "[redacted]";

/// A key, token or password. `Debug` and `Display` show `MASK`, also as a field of a struct printed
/// whole; the value is zeroised when dropped; `expose` is the one way to read it. There is no
/// `Clone`, comparison or serialisation: store `expose()` where the secret is meant to be written.
pub struct Secret(Zeroizing<String>);

impl ZeroizeOnDrop for Secret {}

impl Secret {
    pub fn new(value: impl Into<String>) -> Secret {
        Secret(Zeroizing::new(value.into()))
    }

    pub fn expose(&self) -> &str {
        &self.0
    }
}

impl From<&str> for Secret {
    fn from(value: &str) -> Secret {
        Secret::new(value)
    }
}

impl fmt::Display for Secret {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(MASK)
    }
}

impl fmt::Debug for Secret {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "Secret({MASK})")
    }
}

#[cfg(test)]
mod tests;
