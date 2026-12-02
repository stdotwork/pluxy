use std::collections::HashMap;
use std::sync::{Arc, Mutex};

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum KeyringRefusal {
    Absent(String),
    Locked(String),
    Failed(String),
}

impl KeyringRefusal {
    pub fn reason(&self) -> &str {
        match self {
            KeyringRefusal::Absent(why)
            | KeyringRefusal::Locked(why)
            | KeyringRefusal::Failed(why) => why,
        }
    }
}

pub trait Keyring: Send + Sync {
    fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal>;
    fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal>;
    fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal>;
}

pub type Keys = Arc<dyn Keyring>;

pub struct NoKeyring;

const NO_KEYRING: &str = "this computer has no keyring the app can use";

impl Keyring for NoKeyring {
    fn store_key(&self, _: &str, _: &str) -> Result<(), KeyringRefusal> {
        Err(KeyringRefusal::Absent(NO_KEYRING.into()))
    }

    fn load_key(&self, _: &str) -> Result<Option<String>, KeyringRefusal> {
        Err(KeyringRefusal::Absent(NO_KEYRING.into()))
    }

    fn erase_key(&self, _: &str) -> Result<(), KeyringRefusal> {
        Err(KeyringRefusal::Absent(NO_KEYRING.into()))
    }
}

#[derive(Default)]
pub struct MemoryKeyring {
    entries: Mutex<HashMap<String, String>>,
    refusal: Mutex<Option<KeyringRefusal>>,
    erase_refusal: Mutex<Option<KeyringRefusal>>,
}

impl MemoryKeyring {
    pub fn shared() -> Arc<MemoryKeyring> {
        Arc::default()
    }

    pub fn refuse_with(&self, refusal: Option<KeyringRefusal>) {
        *self.refusal.lock().unwrap() = refusal;
    }

    pub fn refuse_erase_with(&self, refusal: Option<KeyringRefusal>) {
        *self.erase_refusal.lock().unwrap() = refusal;
    }

    pub fn entry_for(&self, account: &str) -> Option<String> {
        self.entries.lock().unwrap().get(account).cloned()
    }

    pub fn accounts(&self) -> Vec<String> {
        let mut all: Vec<String> = self.entries.lock().unwrap().keys().cloned().collect();
        all.sort();
        all
    }

    fn refused(&self) -> Result<(), KeyringRefusal> {
        self.refusal.lock().unwrap().clone().map_or(Ok(()), Err)
    }
}

impl Keyring for MemoryKeyring {
    fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal> {
        self.refused()?;
        self.entries
            .lock()
            .unwrap()
            .insert(account.to_owned(), key.to_owned());
        Ok(())
    }

    fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal> {
        self.refused()?;
        Ok(self.entry_for(account))
    }

    fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal> {
        self.refused()?;
        if let Some(refusal) = self.erase_refusal.lock().unwrap().clone() {
            return Err(refusal);
        }
        self.entries.lock().unwrap().remove(account);
        Ok(())
    }
}

#[cfg(any(target_os = "linux", windows, target_os = "macos"))]
mod system {
    use super::{Keyring, KeyringRefusal};

    pub(super) struct SystemKeyring {
        service: String,
    }

    impl SystemKeyring {
        pub(super) fn for_app(identifier: &str) -> SystemKeyring {
            SystemKeyring {
                service: identifier.to_owned(),
            }
        }

        pub(super) fn entry(&self, account: &str) -> Result<keyring::Entry, KeyringRefusal> {
            keyring::Entry::new(&self.service, account).map_err(refusal)
        }
    }

    pub(super) fn refusal(e: keyring::Error) -> KeyringRefusal {
        #[cfg(target_os = "linux")]
        if let Some(refusal) = secret_service_refusal(&e) {
            return refusal;
        }
        KeyringRefusal::Failed(e.to_string())
    }

    #[cfg(target_os = "linux")]
    const NO_SESSION_BUS: [&str; 3] = [
        "org.freedesktop.DBus.Error.NotSupported",
        "org.freedesktop.DBus.Error.NoServer",
        "org.freedesktop.DBus.Error.FileNotFound",
    ];

    #[cfg(target_os = "linux")]
    const NO_SECRET_SERVICE: &str = "org.freedesktop.DBus.Error.ServiceUnknown";

    #[cfg(target_os = "linux")]
    fn secret_service_refusal(e: &keyring::Error) -> Option<KeyringRefusal> {
        use dbus_secret_service::Error as Ss;
        let (keyring::Error::PlatformFailure(inner) | keyring::Error::NoStorageAccess(inner)) = e
        else {
            return None;
        };
        let refusal = match inner.downcast_ref::<Ss>()? {
            Ss::Dbus(d) => {
                let said = d.message().unwrap_or_default();
                match d.name() {
                    Some(name) if NO_SESSION_BUS.contains(&name) => {
                        KeyringRefusal::Absent(format!("no session bus is running ({said})"))
                    }
                    Some(NO_SECRET_SERVICE) => {
                        KeyringRefusal::Absent(format!("no Secret Service is running ({said})"))
                    }
                    _ => return None,
                }
            }
            Ss::Unavailable => {
                KeyringRefusal::Absent("no session bus or Secret Service is running".into())
            }
            Ss::NoResult => {
                KeyringRefusal::Absent("the Secret Service has no keyring to keep keys in".into())
            }
            Ss::Prompt => KeyringRefusal::Locked("the keyring's unlock prompt was closed".into()),
            Ss::Locked => KeyringRefusal::Locked("the keyring is locked".into()),
            _ => return None,
        };
        Some(refusal)
    }

    impl Keyring for SystemKeyring {
        fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal> {
            self.entry(account)?.set_password(key).map_err(refusal)
        }

        fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal> {
            match self.entry(account)?.get_password() {
                Ok(key) => Ok(Some(key)),
                Err(keyring::Error::NoEntry) => Ok(None),
                Err(e) => Err(refusal(e)),
            }
        }

        fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal> {
            match self.entry(account)?.delete_credential() {
                Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
                Err(e) => Err(refusal(e)),
            }
        }
    }
}

pub(crate) fn system_keyring(identifier: &str) -> Keys {
    if cfg!(any(test, feature = "native-test")) {
        return Arc::new(NoKeyring);
    }
    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
    return Arc::new(system::SystemKeyring::for_app(identifier));
    #[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
    {
        let _ = identifier;
        Arc::new(NoKeyring)
    }
}

#[cfg(all(test, target_os = "linux"))]
mod tests {
    use super::system::{refusal, SystemKeyring};
    use super::KeyringRefusal;
    use dbus_secret_service::Error as Ss;

    fn dbus(name: &str, message: &str) -> Ss {
        Ss::Dbus(dbus::Error::new_custom(name, message))
    }

    fn platform(e: Ss) -> keyring::Error {
        keyring::Error::PlatformFailure(Box::new(e))
    }

    fn access(e: Ss) -> keyring::Error {
        keyring::Error::NoStorageAccess(Box::new(e))
    }

    #[test]
    fn only_a_missing_bus_secret_service_or_keyring_leaves_the_key_in_the_file() {
        let absent = |why: &str| KeyringRefusal::Absent(why.into());
        let locked = |why: &str| KeyringRefusal::Locked(why.into());
        let failed = |why: &str| KeyringRefusal::Failed(why.into());
        let io = || Box::new(std::io::Error::other("an unexpected platform error"));
        let cases = [
            (
                platform(dbus(
                    "org.freedesktop.DBus.Error.NotSupported",
                    "Unable to autolaunch a dbus-daemon without a $DISPLAY for X11",
                )),
                absent("no session bus is running (Unable to autolaunch a dbus-daemon without a $DISPLAY for X11)"),
            ),
            (
                platform(dbus(
                    "org.freedesktop.DBus.Error.NoServer",
                    "Failed to connect to socket /run/user/1000/bus: Connection refused",
                )),
                absent("no session bus is running (Failed to connect to socket /run/user/1000/bus: Connection refused)"),
            ),
            (
                platform(dbus(
                    "org.freedesktop.DBus.Error.FileNotFound",
                    "Failed to connect to socket /run/user/1000/bus: No such file or directory",
                )),
                absent("no session bus is running (Failed to connect to socket /run/user/1000/bus: No such file or directory)"),
            ),
            (
                platform(dbus(
                    "org.freedesktop.DBus.Error.ServiceUnknown",
                    "The name org.freedesktop.secrets was not provided by any .service files",
                )),
                absent("no Secret Service is running (The name org.freedesktop.secrets was not provided by any .service files)"),
            ),
            (
                platform(Ss::Unavailable),
                absent("no session bus or Secret Service is running"),
            ),
            (
                access(Ss::NoResult),
                absent("the Secret Service has no keyring to keep keys in"),
            ),
            (
                access(Ss::Prompt),
                locked("the keyring's unlock prompt was closed"),
            ),
            (access(Ss::Locked), locked("the keyring is locked")),
            (
                platform(dbus(
                    "org.freedesktop.DBus.Error.AccessDenied",
                    "Rejected send message",
                )),
                failed("Platform secure storage failure: DBus error: Rejected send message"),
            ),
            (
                platform(dbus(
                    "org.freedesktop.Secret.Error.IsLocked",
                    "Cannot create an item in a locked collection",
                )),
                failed("Platform secure storage failure: DBus error: Cannot create an item in a locked collection"),
            ),
            (
                platform(dbus(
                    "org.freedesktop.DBus.Error.Timeout",
                    "Timed out after 2s waiting for the reply to Hello",
                )),
                failed("Platform secure storage failure: DBus error: Timed out after 2s waiting for the reply to Hello"),
            ),
            (
                platform(dbus(
                    "org.freedesktop.DBus.Error.Spawn.ChildExited",
                    "Process org.freedesktop.secrets exited with status 1",
                )),
                failed("Platform secure storage failure: DBus error: Process org.freedesktop.secrets exited with status 1"),
            ),
            (
                platform(Ss::Crypto(io())),
                failed("Platform secure storage failure: Crypto error: an unexpected platform error"),
            ),
            (
                platform(Ss::Parse),
                failed("Platform secure storage failure: Unexpected Error: Parse"),
            ),
            (
                platform(Ss::UnsupportedSecretFormat),
                failed("Platform secure storage failure: Secrets must have MIME type text/plain"),
            ),
            (
                keyring::Error::PlatformFailure(io()),
                failed("Platform secure storage failure: an unexpected platform error"),
            ),
            (
                keyring::Error::NoStorageAccess(io()),
                failed("Couldn't access platform secure storage: an unexpected platform error"),
            ),
            (
                keyring::Error::BadEncoding(vec![0xff]),
                failed("Data is not UTF-8 encoded"),
            ),
            (
                keyring::Error::Ambiguous(Vec::new()),
                failed("Entry is matched by 0 credentials: []"),
            ),
            (
                keyring::Error::Invalid("user".into(), "cannot be empty".into()),
                failed("Attribute user is invalid: cannot be empty"),
            ),
        ];
        let wrong: Vec<String> = cases
            .into_iter()
            .filter_map(|(error, expected)| {
                let seen = format!("{error:?}");
                let got = refusal(error);
                (got != expected).then(|| format!("{seen}\n  gave {got:?}\n  not  {expected:?}"))
            })
            .collect();
        assert!(wrong.is_empty(), "{}", wrong.join("\n"));
    }

    #[test]
    fn the_release_app_and_the_local_build_keep_their_keys_apart() {
        let services: Vec<String> = ["dev.pluxy.desktop", "dev.pluxy.desktop.local"]
            .into_iter()
            .map(|identifier| {
                let entry = SystemKeyring::for_app(identifier)
                    .entry("remote:https://pluxy.example")
                    .unwrap();
                let credential = entry
                    .get_credential()
                    .downcast_ref::<keyring::secret_service::SsCredential>()
                    .unwrap();
                credential.attributes["service"].clone()
            })
            .collect();
        assert_eq!(services, ["dev.pluxy.desktop", "dev.pluxy.desktop.local"]);
    }
}
