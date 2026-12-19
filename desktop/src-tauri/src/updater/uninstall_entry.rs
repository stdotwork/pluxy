#![cfg_attr(not(windows), allow(dead_code))]

pub(super) fn key(product: &str) -> String {
    format!(r"Software\Microsoft\Windows\CurrentVersion\Uninstall\{product}")
}

pub(super) fn names_folder(location: &str, folder: &str) -> bool {
    let unquoted = match location.strip_prefix('"') {
        Some(rest) => match rest.strip_suffix('"') {
            Some(inner) => inner,
            None => return false,
        },
        None => location,
    };
    let plain = |p: &str| p.strip_prefix(r"\\?\").unwrap_or(p).to_lowercase();
    let (location, folder) = (plain(unquoted), plain(folder));
    !folder.is_empty() && !location.contains('"') && location == folder
}

#[cfg(windows)]
pub(super) fn record(
    product: &str,
    folder: &std::path::Path,
    version: &str,
) -> Result<bool, String> {
    let key = key(product);
    let Some(folder) = folder.to_str() else {
        return Ok(false);
    };
    let Some(location) = crate::startup::text_value(&key, "InstallLocation")? else {
        return Ok(false);
    };
    if !names_folder(&location, folder) {
        return Ok(false);
    }
    crate::startup::set_text(&key, "DisplayVersion", version)?;
    Ok(true)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_entry_of_the_programs_own_folder_is_recognised() {
        let folder = r"C:\Users\someone\AppData\Local\pluxy Test";
        assert!(names_folder(
            r#""C:\Users\someone\AppData\Local\pluxy Test""#,
            folder
        ));
        assert!(names_folder(
            r"c:\users\SOMEONE\appdata\local\PLUXY TEST",
            folder
        ));
        assert!(names_folder(
            r#""\\?\C:\Users\someone\AppData\Local\pluxy Test""#,
            folder
        ));
        assert!(names_folder(
            r#""C:\Users\someone\AppData\Local\pluxy Test""#,
            r"\\?\C:\Users\someone\AppData\Local\pluxy Test"
        ));
    }

    #[test]
    fn another_folders_entry_is_left_alone() {
        let folder = r"C:\Users\someone\AppData\Local\pluxy Test";
        for other in [
            r#""C:\Users\someone\AppData\Local\pluxy""#,
            r#""C:\Users\someone\AppData\Local\pluxy Test\sub""#,
            r#""C:\Users\other\AppData\Local\pluxy Test""#,
            r#""D:\pluxy Test""#,
            r#""C:\Users\someone\AppData\Local\pluxy Test"#,
            r#"C:\Users\someone\AppData\Local\pluxy Test""#,
            r#""C:\Users\someone\AppData\Local\"pluxy Test""#,
            "",
            r#""""#,
        ] {
            assert!(!names_folder(other, folder), "{other} named {folder}");
        }
        assert!(!names_folder("", ""));
        assert!(!names_folder(r#""""#, ""));
    }

    #[test]
    fn the_key_is_the_products_own() {
        assert_eq!(
            key("pluxy Test"),
            r"Software\Microsoft\Windows\CurrentVersion\Uninstall\pluxy Test"
        );
    }
}
