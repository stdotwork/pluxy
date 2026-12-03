use super::*;
use std::sync::{Arc, OnceLock};

pub const BUNDLED: &str = "pluxy";

const STAMP: &str = include_str!(concat!(env!("OUT_DIR"), "/bundled_app_tools.txt"));

type Listing = BTreeSet<(String, String, String, String)>;

#[derive(Clone, Debug)]
pub struct Bundled {
    index: PathBuf,
    digest: String,
    listed: Arc<OnceLock<Result<Listing, String>>>,
}

impl Bundled {
    pub fn new(index: PathBuf, digest: &str) -> Bundled {
        Bundled {
            index,
            digest: digest.trim().to_ascii_lowercase(),
            listed: Arc::default(),
        }
    }

    pub fn stamped(index: PathBuf) -> Bundled {
        Bundled::new(index, STAMP)
    }

    pub fn place(exe: &Path, product: &str) -> Option<PathBuf> {
        let dir = exe.parent()?;
        let tools = if cfg!(windows) {
            dir.join("app-tools")
        } else if cfg!(target_os = "macos") {
            dir.parent()?.join("Resources").join("app-tools")
        } else {
            dir.parent()?.join("lib").join(product).join("app-tools")
        };
        Some(tools.join("index.json"))
    }

    pub fn url(&self) -> String {
        self.index.to_string_lossy().into_owned()
    }

    pub(super) fn registry(&self) -> Option<Registry> {
        (self.index.is_absolute() && self.index.is_file()).then(|| Registry {
            name: BUNDLED.into(),
            url: self.url(),
        })
    }

    pub fn lists(&self, id: &str, version: &str, platform: &str, sha256: &str) -> bool {
        self.listed
            .get_or_init(|| self.read())
            .as_ref()
            .is_ok_and(|l| {
                l.contains(&(
                    id.into(),
                    version.into(),
                    platform.into(),
                    sha256.to_ascii_lowercase(),
                ))
            })
    }

    fn read(&self) -> Result<Listing, String> {
        if self.digest.is_empty() {
            return Err("this build of the app was made without a list of its own add-ons".into());
        }
        let bytes = read_bounded(&self.index, MAX_INDEX)?;
        if hex(&Sha256::digest(&bytes)) != self.digest {
            return Err(format!(
                "{} is not the add-on list this app was built with",
                self.index.display()
            ));
        }
        let index: Index =
            serde_json::from_slice(&bytes).map_err(|e| format!("{}: {e}", self.index.display()))?;
        let mut listed = Listing::new();
        for (id, p) in index.packages {
            for r in p.releases {
                for (platform, a) in r.artifacts {
                    listed.insert((
                        id.clone(),
                        r.version.clone(),
                        platform,
                        a.sha256.to_ascii_lowercase(),
                    ));
                }
            }
        }
        Ok(listed)
    }
}
