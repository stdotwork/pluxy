use pluxy_program::Error;
use std::io;
use std::path::Path;

pub fn make_folder(folder: &Path) -> io::Result<bool> {
    if folder.is_dir() {
        return Ok(false);
    }
    if let Some(parent) = folder.parent() {
        pluxy_files::create_dir_all_private_on_unix(parent)?;
    }
    match pluxy_files::create_private_dir(folder) {
        Err(e) if e.kind() == io::ErrorKind::AlreadyExists && folder.is_dir() => Ok(false),
        made => made.map(|()| true),
    }
}

pub fn require_folder(folder: &Path, what: &str) -> Result<(), Error> {
    match std::fs::symlink_metadata(folder) {
        Err(e) if e.kind() == io::ErrorKind::NotFound => Err(Error::not_found(format!(
            "{what} does not exist yet: {}; make it with the folders operation",
            folder.display()
        ))),
        _ => Ok(()),
    }
}
