mod base;
mod checks;
mod folder;
mod pins;
#[cfg(feature = "manifest-shape")]
pub mod shape;
#[cfg(feature = "yaml")]
pub mod yaml;

#[cfg(test)]
mod tests;

pub use base::Base;
pub use checks::{check_base_url, check_base_url_with, check_key, check_key_with};
pub use folder::{make_folder, require_folder};
pub use pins::{one_target, pinned_read, targets, Images};
