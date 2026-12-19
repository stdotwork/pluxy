use pluxy_program::Error;
use std::ffi::OsString;
use std::path::PathBuf;

#[derive(Clone, Debug, Default)]
pub struct Base {
    pub home: Option<OsString>,
    pub folder: Option<OsString>,
}

impl From<Option<OsString>> for Base {
    fn from(home: Option<OsString>) -> Base {
        Base { home, folder: None }
    }
}

impl Base {
    pub fn from_env(folder_var: &str) -> Base {
        Base {
            home: std::env::var_os("HOME"),
            folder: std::env::var_os(folder_var),
        }
    }

    pub fn home(&self) -> Result<PathBuf, Error> {
        self.home
            .as_ref()
            .filter(|h| !h.is_empty())
            .map(PathBuf::from)
            .ok_or_else(|| Error::unavailable("the app gave no home folder (HOME)"))
    }

    pub fn explicit(&self, folder_var: &str, tilde: bool) -> Result<Option<PathBuf>, Error> {
        let Some(f) = self.folder.as_ref().filter(|f| !f.is_empty()) else {
            return Ok(None);
        };
        if tilde {
            if let Some(text) = f.to_str() {
                if text == "~" {
                    return self.home().map(Some);
                }
                if let Some(rest) = text.strip_prefix("~/") {
                    return Ok(Some(self.home()?.join(rest)));
                }
            }
        }
        let folder = PathBuf::from(f);
        if folder.is_absolute() {
            Ok(Some(folder))
        } else {
            Err(Error::invalid_request(format!(
                "{folder_var} must be an absolute path, not {}",
                folder.display()
            )))
        }
    }

    pub fn folder(&self, folder_var: &str, in_home: &str) -> Result<PathBuf, Error> {
        match self.explicit(folder_var, false)? {
            Some(folder) => Ok(folder),
            None => Ok(self.home()?.join(in_home)),
        }
    }
}
