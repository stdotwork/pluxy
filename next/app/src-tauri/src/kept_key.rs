use std::collections::HashMap;
use std::sync::{Arc, Mutex};

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum KeyringRefusal {
    Absent(String),
    Failed(String),
}

impl KeyringRefusal {
    pub fn reason(&self) -> &str {
        match self {
            KeyringRefusal::Absent(why) | KeyringRefusal::Failed(why) => why,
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
}

impl MemoryKeyring {
    pub fn shared() -> Arc<MemoryKeyring> {
        Arc::default()
    }

    pub fn refuse_with(&self, refusal: Option<KeyringRefusal>) {
        *self.refusal.lock().unwrap() = refusal;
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
        self.entries.lock().unwrap().remove(account);
        Ok(())
    }
}

#[cfg(any(target_os = "linux", windows, target_os = "macos"))]
mod system {
    use super::{Keyring, KeyringRefusal};

    const SERVICE: &str = "pluxy";

    pub(super) struct SystemKeyring;

    fn entry(account: &str) -> Result<keyring::Entry, KeyringRefusal> {
        keyring::Entry::new(SERVICE, account).map_err(refusal)
    }

    fn refusal(e: keyring::Error) -> KeyringRefusal {
        match e {
            keyring::Error::NoStorageAccess(inner) => {
                #[cfg(target_os = "linux")]
                if matches!(
                    inner.downcast_ref::<dbus_secret_service::Error>(),
                    Some(dbus_secret_service::Error::Prompt)
                ) {
                    return KeyringRefusal::Failed("the keyring's unlock prompt was closed".into());
                }
                KeyringRefusal::Absent(format!("the keyring cannot be used: {inner}"))
            }
            #[cfg(target_os = "linux")]
            keyring::Error::PlatformFailure(inner) => {
                KeyringRefusal::Absent(format!("no Secret Service answered: {inner}"))
            }
            other => KeyringRefusal::Failed(format!("the keyring refused it: {other}")),
        }
    }

    impl Keyring for SystemKeyring {
        fn store_key(&self, account: &str, key: &str) -> Result<(), KeyringRefusal> {
            entry(account)?.set_password(key).map_err(refusal)
        }

        fn load_key(&self, account: &str) -> Result<Option<String>, KeyringRefusal> {
            match entry(account)?.get_password() {
                Ok(key) => Ok(Some(key)),
                Err(keyring::Error::NoEntry) => Ok(None),
                Err(e) => Err(refusal(e)),
            }
        }

        fn erase_key(&self, account: &str) -> Result<(), KeyringRefusal> {
            match entry(account)?.delete_credential() {
                Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
                Err(e) => Err(refusal(e)),
            }
        }
    }
}

pub(crate) fn system_keyring() -> Keys {
    if cfg!(any(test, feature = "native-test")) {
        return Arc::new(NoKeyring);
    }
    #[cfg(any(target_os = "linux", windows, target_os = "macos"))]
    return Arc::new(system::SystemKeyring);
    #[cfg(not(any(target_os = "linux", windows, target_os = "macos")))]
    Arc::new(NoKeyring)
}
