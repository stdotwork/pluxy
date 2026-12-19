use serde::{Deserialize, Serialize};

#[cfg(unix)]
#[path = "access_broker.rs"]
mod broker;
#[cfg(unix)]
pub use broker::*;

pub fn supported(kind: &str, op: &str) -> bool {
    matches!((kind, op), ("file", "read") | ("subtree", "list" | "read"))
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Declared {
    pub id: String,
    pub kind: String,
    pub operations: Vec<String>,
}

#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub struct Signed {
    pub publisher: String,
    pub key_id: String,
    pub public_key: String,
    pub source: String,
    pub descriptor: String,
    pub signature: String,
}

#[derive(Clone, Debug)]
pub struct Facts {
    pub id: String,
    pub enabled: bool,
    pub source: Option<String>,
    pub sha256: String,
    pub signed: Option<Signed>,
    pub declared: Vec<Declared>,
}

#[cfg(target_os = "linux")]
pub fn confirmation(
    f: &Facts,
    what: String,
    files: Vec<std::path::PathBuf>,
) -> crate::confirmation::Action {
    let package = crate::confirmation::Package {
        id: f.id.clone(),
        source: f.source.clone().unwrap_or_else(|| "a local file".into()),
        digest: f.sha256.clone(),
        signer: f
            .signed
            .as_ref()
            .map(|s| {
                format!(
                    "{} key {} (Ed25519 public key {})",
                    s.publisher, s.key_id, s.public_key
                )
            })
            .unwrap_or_else(|| "unsigned".into()),
        contract: format!("app host {}, web tier", crate::device::HOST_CONTRACT),
        generation: 0,
    };
    crate::confirmation::Action {
        what,
        chain: vec![crate::device::main_window()],
        executor: package,
        native_tool: false,
        files,
        launch: None,
        environment: None,
    }
}
