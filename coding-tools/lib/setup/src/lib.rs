mod agent;
mod base;
mod checks;
mod folder;
#[cfg(feature = "opencode")]
pub mod opencode;
mod pins;
mod sdk;
#[cfg(feature = "manifest-shape")]
pub mod shape;
#[cfg(feature = "test-vault")]
pub mod test_vault;
#[cfg(feature = "yaml")]
pub mod yaml;

#[cfg(test)]
mod tests;

pub use agent::{apply_agent_tools, clear_agent_tools, AgentTools, AGENT_TOOLS};
pub use base::Base;
pub use checks::{check_base_url, check_base_url_with, check_key, check_key_with};
pub use folder::{make_folder, require_folder, with_folder};
pub use pins::{one_target, pinned_read, targets, Images};
pub use sdk::set_model_sdk;
